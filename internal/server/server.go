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
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"planar/internal/diagnostics"
	"planar/web"
)

type Server struct {
	hub             *campaignHub
	cold            map[string]*campaignSlot
	actor           *campaignActor
	diag            *diagnostics.Log
	mu              sync.Mutex
	fog             fogQueue
	npcEvents       npcEventHeap
	npcDecisions    npcEventHeap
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
	looksPreview         appearancePreview
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/appearance", serveAppearance)
	mux.HandleFunc("GET /api/campaign/appearance", s.routeCampaign((*Server).readCampaignAppearance))
	mux.HandleFunc("GET /api/lobby/cover", s.lobbyCoverImage)
	mux.HandleFunc("POST /api/lobby/cover", s.routeCampaign((*Server).uploadLobbyCover))
	mux.HandleFunc("POST /api/lobby/campaign", s.routeCampaign((*Server).updateCampaignCard))
	mux.HandleFunc("GET /api/lobby/appearance", s.routeCampaign((*Server).campaignLooks))
	mux.HandleFunc("POST /api/lobby/appearance", s.routeCampaign((*Server).campaignLooks))
	mux.HandleFunc("POST /api/lobby/appearance/validate", s.validateLooks)
	mux.HandleFunc("POST /api/sessions", s.create)
	mux.HandleFunc("GET /api/campaign/export", s.exportSnapshotHTTP)
	mux.HandleFunc("POST /api/campaign/import/preview", s.importSnapshotHTTP)
	mux.HandleFunc("POST /api/campaign/import/apply", s.importSnapshotHTTP)
	mux.HandleFunc("POST /api/join", s.join)
	s.registerPlayerRoutes(mux)
	mux.HandleFunc("POST /api/upload", s.routeCampaign((*Server).uploadAsset))
	mux.HandleFunc("GET /api/scene/object", s.routeCampaign((*Server).readSceneObject))
	mux.HandleFunc("GET /api/scene/object-presets", s.routeCampaign((*Server).readSceneObjectPresets))
	mux.HandleFunc("GET /api/scene/object-preset", s.routeCampaign((*Server).readSceneObjectPreset))
	mux.HandleFunc("POST /api/scene/object-preset", s.routeCampaign((*Server).saveSceneObjectPreset))
	mux.HandleFunc("POST /api/scene/object-preset/prepare", s.routeCampaign((*Server).prepareSceneObjectPreset))
	mux.HandleFunc("POST /api/scene/object", s.routeCampaign((*Server).saveSceneObject))
	mux.HandleFunc("POST /api/scene/object/glow", s.routeCampaign((*Server).setObjectGlow))
	mux.HandleFunc("POST /api/campaign/vision-visual", s.routeCampaign((*Server).setVisionVisual))
	mux.HandleFunc("GET /api/definitions", s.routeCampaign((*Server).readDefinitions))
	mux.HandleFunc("GET /api/definitions/file", s.routeCampaign((*Server).readCurrentRulesetFile))
	mux.HandleFunc("GET /api/definitions/file/download", s.routeCampaign((*Server).downloadCurrentDefinitionFile))
	mux.HandleFunc("GET /api/definitions/package/export", s.routeCampaign((*Server).exportPortablePackage))
	mux.HandleFunc("POST /api/definitions/obstacle-preset", s.routeCampaign((*Server).saveObstaclePreset))
	mux.HandleFunc("POST /api/definitions/package/preview", s.routeCampaign((*Server).previewPortableImport))
	mux.HandleFunc("POST /api/definitions/package/inventory", s.routeCampaign((*Server).inventoryPortableImport))
	mux.HandleFunc("POST /api/definitions/package/apply", s.routeCampaign((*Server).applyPortableImport))
	mux.HandleFunc("GET /api/definitions/preset", s.routeCampaign((*Server).readPresetEditor))
	mux.HandleFunc("POST /api/definitions/preset", s.routeCampaign((*Server).savePresetEditor))
	mux.HandleFunc("GET /api/definitions/mechanic", s.routeCampaign((*Server).readMechanicEditor))
	mux.HandleFunc("POST /api/definitions/mechanic", s.routeCampaign((*Server).saveMechanicEditor))
	mux.HandleFunc("GET /api/definitions/ruleset/export", s.routeCampaign((*Server).exportRulesetDefinitions))
	mux.HandleFunc("GET /api/definitions/ruleset/media/assets", s.routeCampaign((*Server).listRulesetMediaAssets))
	mux.HandleFunc("GET /api/definitions/ruleset/media/asset/{id}", s.routeCampaign((*Server).readRulesetMediaImage))
	mux.HandleFunc("GET /api/definitions/ruleset/media/path", s.routeCampaign((*Server).suggestRulesetMediaPath))
	mux.HandleFunc("POST /api/definitions/ruleset/media/upload", s.routeCampaign((*Server).uploadRulesetMedia))
	mux.HandleFunc("POST /api/definitions/ruleset/media/attach", s.routeCampaign((*Server).attachRulesetMedia))
	mux.HandleFunc("GET /api/characters", s.routeCampaign((*Server).readCharacterCatalog))
	mux.HandleFunc("GET /api/library", s.routeCampaign((*Server).readLibrary))
	mux.HandleFunc("POST /api/bestiary/folders", s.routeCampaign((*Server).editBestiaryFolders))
	mux.HandleFunc("GET /api/media-library", s.routeCampaign((*Server).readCampaignMedia))
	mux.HandleFunc("GET /api/media-library/available", s.routeCampaign((*Server).playerMediaCatalog))
	mux.HandleFunc("GET /api/media-library/image", s.routeCampaign((*Server).readCampaignMediaImage))
	mux.HandleFunc("POST /api/media-library/operation", s.routeCampaign((*Server).operateCampaignMedia))
	mux.HandleFunc("POST /api/media-library/import", s.routeCampaign((*Server).importCampaignMedia))
	mux.HandleFunc("POST /api/media-library/place", s.routeCampaign((*Server).placeCampaignMedia))
	mux.HandleFunc("POST /api/media-library/prepare", s.routeCampaign((*Server).prepareCampaignMediaUse))
	mux.HandleFunc("POST /api/media-library/sheet-artwork", s.routeCampaign((*Server).setSheetArtwork))
	mux.HandleFunc("POST /api/media-library/character-artwork", s.routeCampaign((*Server).setCharacterPortrait))
	mux.HandleFunc("GET /api/library/file/download", s.routeCampaign((*Server).downloadLibraryFile))
	mux.HandleFunc("GET /api/library/inspect", s.routeCampaign((*Server).inspectLibraryFile))
	mux.HandleFunc("POST /api/library/operation", s.routeCampaign((*Server).libraryOperation))
	mux.HandleFunc("POST /api/library/toml", s.routeCampaign((*Server).importUnknownTOML))
	mux.HandleFunc("POST /api/definitions/ruleset/preview", s.routeCampaign((*Server).previewRulesetInstall))
	mux.HandleFunc("POST /api/definitions/ruleset/apply", s.routeCampaign((*Server).applyRulesetInstall))
	mux.HandleFunc("GET /api/asset/", s.routeCampaign((*Server).asset))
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
		out := s.diagnosticHTTP(w, r)
		if s.hub != nil && (r.URL.Path == "/api/sessions" || r.URL.Path == "/api/join" || strings.HasPrefix(r.URL.Path, "/api/auth/")) {
			s.hub.controlHTTP(out, r, mux)
			return
		}
		mux.ServeHTTP(out, r)
	})
}

// Main starts ATLAS with the command-line flags supplied by the host.
func Main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	root := flag.String("data", "data", "persistent storage directory")
	logLevel := flag.String("log-level", "info", "diagnostic level: off, error, warn, info, debug, trace")
	rulesetPath := flag.String("ruleset", "", "default ruleset TOML for new sessions")
	flag.Parse()
	appearanceDirectory = filepath.Join(*root, "appearance")
	if _, err := loadAppearance(); err != nil {
		log.Fatal(err)
	}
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
	s, err := openServer(*root, true, defaultRuleset)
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
