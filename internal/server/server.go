package server

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"planar/internal/diagnostics"
	"planar/web"
)

type Server struct {
	diag            *diagnostics.Log
	mu              sync.Mutex
	fog             fogQueue
	npcEvents       npcEventHeap
	npcAdminDirty   map[*Scene]map[string]bool
	npcRandom       func() float64
	npcPlansDirty   map[*Scene]map[string]*npcRoute
	npcSightDirty   map[*Scene]*Session
	npcWake         chan struct{}
	sessions        map[string]*Session
	players         playerAuth
	peers           map[*peer]bool
	root            string
	store           campaignStore
	database        *sqliteStore
	pending         pendingWrites
	dirtyPoses      map[tokenPoseKey]struct{}
	posesOverflow   bool
	dirty           bool
	writes          uint64
	flushInterval   time.Duration
	imageJobs       chan struct{}
	mediaWaiters    chan struct{}
	jobContext      context.Context
	jobCancel       context.CancelFunc
	jobWG           sync.WaitGroup
	peerWG          sync.WaitGroup
	rotationJobs    map[string]*rotationJob
	previewPeers    map[string]*peer
	rollService     *RollService
	stopping        bool
	storageDegraded bool
	defaultRuleset  RulesetSnapshot

	pendingAssetRemovals map[string]bool
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", s.create)
	mux.HandleFunc("POST /api/join", s.join)
	s.registerPlayerRoutes(mux)
	mux.HandleFunc("POST /api/upload", s.uploadAsset)
	mux.HandleFunc("GET /api/scene/object", s.readSceneObject)
	mux.HandleFunc("GET /api/scene/object-presets", s.readSceneObjectPresets)
	mux.HandleFunc("GET /api/scene/object-preset", s.readSceneObjectPreset)
	mux.HandleFunc("POST /api/scene/object-preset", s.saveSceneObjectPreset)
	mux.HandleFunc("POST /api/scene/object-preset/prepare", s.prepareSceneObjectPreset)
	mux.HandleFunc("POST /api/scene/object", s.saveSceneObject)
	mux.HandleFunc("POST /api/scene/object/glow", s.setObjectGlow)
	mux.HandleFunc("POST /api/campaign/vision-visual", s.setVisionVisual)
	mux.HandleFunc("GET /api/definitions", s.readDefinitions)
	mux.HandleFunc("GET /api/definitions/file", s.readCurrentRulesetFile)
	mux.HandleFunc("GET /api/definitions/file/download", s.downloadCurrentDefinitionFile)
	mux.HandleFunc("GET /api/definitions/package/export", s.exportPortablePackage)
	mux.HandleFunc("POST /api/definitions/obstacle-preset", s.saveObstaclePreset)
	mux.HandleFunc("POST /api/definitions/package/preview", s.previewPortableImport)
	mux.HandleFunc("POST /api/definitions/package/inventory", s.inventoryPortableImport)
	mux.HandleFunc("POST /api/definitions/package/apply", s.applyPortableImport)
	mux.HandleFunc("GET /api/definitions/preset", s.readPresetEditor)
	mux.HandleFunc("POST /api/definitions/preset", s.savePresetEditor)
	mux.HandleFunc("GET /api/definitions/mechanic", s.readMechanicEditor)
	mux.HandleFunc("POST /api/definitions/mechanic", s.saveMechanicEditor)
	mux.HandleFunc("GET /api/definitions/ruleset/export", s.exportRulesetDefinitions)
	mux.HandleFunc("GET /api/definitions/ruleset/media/assets", s.listRulesetMediaAssets)
	mux.HandleFunc("GET /api/definitions/ruleset/media/asset/{id}", s.readRulesetMediaImage)
	mux.HandleFunc("GET /api/definitions/ruleset/media/path", s.suggestRulesetMediaPath)
	mux.HandleFunc("POST /api/definitions/ruleset/media/upload", s.uploadRulesetMedia)
	mux.HandleFunc("POST /api/definitions/ruleset/media/attach", s.attachRulesetMedia)
	mux.HandleFunc("GET /api/characters", s.readCharacterCatalog)
	mux.HandleFunc("GET /api/library", s.readLibrary)
	mux.HandleFunc("GET /api/media-library", s.readCampaignMedia)
	mux.HandleFunc("GET /api/media-library/available", s.playerMediaCatalog)
	mux.HandleFunc("GET /api/media-library/image", s.readCampaignMediaImage)
	mux.HandleFunc("POST /api/media-library/operation", s.operateCampaignMedia)
	mux.HandleFunc("POST /api/media-library/import", s.importCampaignMedia)
	mux.HandleFunc("POST /api/media-library/place", s.placeCampaignMedia)
	mux.HandleFunc("POST /api/media-library/prepare", s.prepareCampaignMediaUse)
	mux.HandleFunc("POST /api/media-library/sheet-artwork", s.setSheetArtwork)
	mux.HandleFunc("POST /api/media-library/character-artwork", s.setCharacterPortrait)
	mux.HandleFunc("GET /api/library/file/download", s.downloadLibraryFile)
	mux.HandleFunc("GET /api/library/inspect", s.inspectLibraryFile)
	mux.HandleFunc("POST /api/library/operation", s.libraryOperation)
	mux.HandleFunc("POST /api/library/toml", s.importUnknownTOML)
	mux.HandleFunc("POST /api/definitions/ruleset/preview", s.previewRulesetInstall)
	mux.HandleFunc("POST /api/definitions/ruleset/apply", s.applyRulesetInstall)
	mux.HandleFunc("GET /api/asset/", s.asset)
	mux.HandleFunc("GET /ws", s.ws)
	mux.Handle("/", http.FileServer(http.FS(web.Files)))
	// During portable upgrades the deployer removes this gate only after
	// verifying the running executable and the migrated database.
	gate := filepath.Join(s.root, deployGate)
	var gated atomic.Bool
	_, gateErr := os.Stat(gate)
	gated.Store(!os.IsNotExist(gateErr))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gated.Load() {
			if _, err := os.Stat(gate); os.IsNotExist(err) {
				gated.Store(false)
			} else if r.Method == http.MethodGet && r.URL.Path == "/_atlas/ready" {
				w.WriteHeader(http.StatusNoContent)
				return
			} else {
				http.Error(w, "Atlas is starting", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(s.diagnosticHTTP(w, r), r)
	})
}

// Main starts ATLAS with the command-line flags supplied by the host.
func Main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	root := flag.String("data", "data", "persistent storage directory")
	logLevel := flag.String("log-level", "info", "diagnostic level: off, error, warn, info, debug, trace")
	rulesetPath := flag.String("ruleset", "", "default ruleset TOML for new sessions")
	flag.Parse()
	level, ok := diagnostics.ParseLevel(*logLevel)
	if !ok {
		log.Fatal("Invalid -log-level")
	}
	defaultRuleset := RulesetSnapshot{Registry: emptyRulesetRegistry()}
	var err error
	if *rulesetPath != "" {
		defaultRuleset, err = loadRulesetSnapshotFile(*rulesetPath)
		if err != nil {
			log.Fatal(err)
		}
	}
	s, err := newServer(*root, defaultRuleset)
	if err != nil {
		log.Fatal(err)
	}
	s.diag, err = diagnostics.New(filepath.Join(*root, "logs"), level)
	if err != nil {
		log.Print("ATLAS: diagnostic log unavailable; continuing without file logging")
	}
	defer s.diag.Close()
	if s.diag.Enabled(slog.LevelInfo) {
		revision := "unknown"
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					revision = diagnosticDefinitionID(setting.Value)
					break
				}
			}
		}
		s.diagnostic(slog.LevelInfo, "server.started", "go", runtime.Version(), "os", runtime.GOOS, "arch", runtime.GOARCH, "build_revision", revision, "diagnostic_schema", 2, "campaigns", len(s.sessions))
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("VTT: http://%s", *addr)
	if s.players.setupCode != "" {
		log.Printf("ATLAS: код настройки первого администратора: %s", s.players.setupCode)
	}
	if err = s.serve(ctx, listener); err != nil {
		s.diagnostic(slog.LevelError, "server.stopped_with_error", "error_type", fmt.Sprintf("%T", err))
		s.diag.Close()
		log.Fatal(err)
	}
	s.diagnostic(slog.LevelInfo, "server.stopped")
}
