package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web/*
var web embed.FS

const (
	assetKindScene     = "scene"
	assetKindLegacyMap = "map"
	assetKindToken     = "token"
	assetKindAvatar    = "avatar"
	renderModeBitmap   = "bitmap"
	renderModeTiled    = "tiled"
)

func canonicalAssetKind(kind string) (string, bool) {
	switch kind {
	case assetKindScene, assetKindLegacyMap:
		return assetKindScene, true
	case assetKindToken:
		return assetKindToken, true
	case assetKindAvatar:
		return assetKindAvatar, true
	default:
		return "", false
	}
}

func isSceneRasterKind(kind string) bool {
	return kind == assetKindScene || kind == assetKindLegacyMap
}

type Asset struct {
	ID                    string           `json:"id"`
	SourceID              string           `json:"sourceId"`
	RepresentationVersion string           `json:"representationVersion"`
	Filename              string           `json:"filename,omitempty"`
	MimeType              string           `json:"mimeType,omitempty"`
	Width                 int              `json:"width"`
	Height                int              `json:"height"`
	Size                  int64            `json:"size,omitempty"`
	Levels                int              `json:"levels"`
	Kind                  string           `json:"kind"`
	RenderMode            string           `json:"renderMode"`
	TilePresence          string           `json:"tilePresence,omitempty"`
	Provenance            *AssetProvenance `json:"provenance,omitempty"`
	RetentionPolicy       string           `json:"retentionPolicy"`
	CreatedAt             int64            `json:"createdAt,omitempty"`
	OrphanSince           *int64           `json:"orphanSince,omitempty"`
}
type Token struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	FloorID             string   `json:"floorId"`
	LayerID             string   `json:"layerId"`
	X                   float64  `json:"x"`
	Y                   float64  `json:"y"`
	Size                float64  `json:"size"`
	Rotation            float64  `json:"rotation"`
	LookAngle           float64  `json:"lookAngle"`
	Color               string   `json:"color"`
	Opacity             float64  `json:"opacity"`
	OwnerIDs            []string `json:"ownerIds"`
	Hidden              bool     `json:"hidden"`
	Asset               string   `json:"asset"`
	CharacterInstanceID string   `json:"characterInstanceId,omitempty"`

	legacyOwnerField bool
	legacyOpacity    bool
}
type Member struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	GM      bool   `json:"gm"`
	Revoked bool   `json:"revoked,omitempty"`
	Secret  string `json:"-"`
}

func memberIsGM(member *Member) bool {
	return member != nil && !member.Revoked && (member.GM || member.Role == "gm")
}

type Session struct {
	ID                   string                                `json:"id"`
	Name                 string                                `json:"name"`
	Invite               string                                `json:"invite"`
	PlayerInvitations    map[string]playerInvitation           `json:"playerInvitations,omitempty"`
	Members              map[string]*Member                    `json:"members"`
	Assets               map[string]Asset                      `json:"assets"`
	Keys                 map[string]string                     `json:"keys"`
	Receipts             map[string]Receipt                    `json:"receipts,omitempty"`
	CampaignRevision     uint64                                `json:"campaignRevision"`
	LibraryRevision      uint64                                `json:"libraryRevision,omitempty"`
	RegistryRevision     uint64                                `json:"registryRevision"`
	CharacterRevision    uint64                                `json:"characterRevision"`
	RollRevision         uint64                                `json:"rollRevision,omitempty"`
	DefinitionOperations map[string]DefinitionOperationReceipt `json:"definitionOperations,omitempty"`
	RollHistory          []RollEvent                           `json:"rollHistory,omitempty"`
	ActionHistory        []actionJournalEntry                  `json:"actionHistory,omitempty"`
	ActionRevision       uint64                                `json:"actionRevision,omitempty"`
	ActionGeneration     uint64                                `json:"actionGeneration,omitempty"`
	ActionStreams        map[string]uint64                     `json:"actionStreams,omitempty"`
	PendingActions       map[string]*actionProgress            `json:"pendingActions,omitempty"`
	Scenes               map[string]*Scene                     `json:"scenes"`
	Ruleset              RulesetSnapshot                       `json:"rulesetSnapshot"`
	CampaignDefinitions  CampaignRegistry                      `json:"-"`
	CharacterInstances   map[string]CharacterInstance          `json:"characterInstances"`
	CharacterSources     map[string]CharacterTOMLSource        `json:"characterSources,omitempty"`
	MemberMedia          map[string]map[string]bool            `json:"memberMedia,omitempty"`
	ItemArtwork          map[string]string                     `json:"itemArtwork,omitempty"`
	EffectArtwork        map[string]string                     `json:"effectArtwork,omitempty"`
	MediaLibrary         CampaignMedia                         `json:"mediaLibrary,omitempty"`
	LibraryDirectories   []string                              `json:"libraryDirectories,omitempty"`
	UnknownTOML          map[string]string                     `json:"unknownToml,omitempty"`
	VisionVisual         *VisionVisualSettings                 `json:"visionVisual,omitempty"`
	ObjectGlow           ObjectGlowSettings                    `json:"objectGlow,omitempty"`
	ResourceOverlays     []ResourceOverlayConfig               `json:"resourceOverlays,omitempty"`

	CombatSettings       CombatSettings `json:"combatSettings,omitempty"`
	combatBlockCacheKey  combatBlockCacheKey
	combatBlockCache     map[string]bool
	MovementPolicy       MovementPolicy `json:"movementPolicy,omitempty"`
	EffectTimeDisabled   bool           `json:"effectTimeDisabled,omitempty"`
	RealIntervalMS       int64          `json:"realIntervalMs,omitempty"`
	CombatSceneID        string         `json:"combatSceneId,omitempty"`
	timedRecipients      map[string]bool
	areaModifiersDirty   bool
	sheetArtworkRevision uint64
	characterReferences  map[string]map[CharacterTokenReference]struct{} `json:"-"`
}
type peer struct {
	conn                         *websocket.Conn
	member                       *Member
	session                      string
	out                          chan any
	sceneID                      string
	floorID                      string
	activeTokenID                string
	region                       *SceneRegion
	delivery                     uint64
	playerPreview                bool
	playerDetails                bool
	previewRevision              uint64
	previewAssetKey              string
	visionMode                   string
	visionAssetKey               string
	previewChoicesSent           bool
	vision                       *peerVision
	visionSent                   *peerVision
	predictionGeometrySent       *visionPredictionGeometry
	predictionGeometryPublicSent bool
	visionTokens                 map[string]Token
	visionElements               map[string]SceneElement
	areaContours                 map[string]*ScenePoint
	characterID                  string
	characterWatch               uint64
	characterDelta               bool
	characterBaseline            *characterSnapshot
	mapEventAt                   time.Time
	mapSyncAt                    time.Time
	mapEventBudget               float64
	mapSender                    string
}
type Server struct {
	diag            *diagnosticLog
	mu              sync.Mutex
	sessions        map[string]*Session
	players         playerAuth
	peers           map[*peer]bool
	root            string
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

func id() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func newServer(root string, rulesetDefaults ...RulesetSnapshot) (*Server, error) {
	if len(rulesetDefaults) > 1 {
		return nil, errors.New("only one default ruleset may be configured")
	}
	defaultRuleset := RulesetSnapshot{Registry: emptyRulesetRegistry()}
	if len(rulesetDefaults) == 1 {
		defaultRuleset = cloneRulesetSnapshot(rulesetDefaults[0])
	}
	if err := ValidateRulesetSnapshot(defaultRuleset); err != nil {
		return nil, fmt.Errorf("invalid default ruleset: %w", err)
	}
	jobContext, jobCancel := context.WithCancel(context.Background())
	s := &Server{sessions: map[string]*Session{}, peers: map[*peer]bool{}, root: root, flushInterval: persistenceFlushInterval, imageJobs: make(chan struct{}, 1), mediaWaiters: make(chan struct{}, 16), jobContext: jobContext, jobCancel: jobCancel, rotationJobs: map[string]*rotationJob{}, previewPeers: map[string]*peer{}, rollService: NewRollService(nil), defaultRuleset: defaultRuleset}
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0755); err != nil {
		return nil, fmt.Errorf("storage directory: %w", err)
	}
	b, err := os.ReadFile(filepath.Join(root, "sessions.json"))
	if err == nil {
		if err = rejectDuplicateJSONKeys(b); err != nil {
			return nil, fmt.Errorf("invalid saved sessions: %w", err)
		}
		if err = s.readCampaigns(b); err != nil {
			return nil, fmt.Errorf("invalid saved sessions: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read sessions: %w", err)
	} else if _, tmpErr := os.Stat(filepath.Join(root, "sessions.json.tmp")); tmpErr == nil {
		return nil, fmt.Errorf("sessions.json is missing but a temporary save exists; restore it explicitly before starting")
	}
	if s.sessions == nil {
		return nil, fmt.Errorf("invalid saved sessions: null root")
	}
	if err := s.initPlayerAuth(); err != nil {
		return nil, fmt.Errorf("invalid saved player accounts: %w", err)
	}
	migrated := false
	for sessionID, ss := range s.sessions {
		if ss == nil || ss.ID != sessionID || ss.Invite == "" || len(ss.Members) == 0 || ss.Keys == nil || ss.Assets == nil || ss.Scenes == nil || ss.CampaignRevision == 0 {
			return nil, fmt.Errorf("invalid session %s", sessionID)
		}
		if ss.Receipts == nil {
			ss.Receipts = map[string]Receipt{}
		}
		if initializeSessionCharacterCollections(ss) {
			migrated = true
		}
		if initializeSessionDiceState(ss) {
			migrated = true
		}
		for assetID, asset := range ss.Assets {
			if asset.RenderMode == "" {
				if isSceneRasterKind(asset.Kind) && asset.Levels > 0 {
					asset.RenderMode = renderModeTiled
				} else {
					asset.RenderMode = renderModeBitmap
				}
				migrated = true
			}
			if asset.SourceID == "" {
				asset.SourceID = asset.ID
				migrated = true
			}
			if asset.RepresentationVersion == "" {
				asset.RepresentationVersion = "legacy"
				migrated = true
			}
			if asset.ID != assetID || asset.Width <= 0 || asset.Height <= 0 || (!isSceneRasterKind(asset.Kind) && asset.Kind != assetKindToken && asset.Kind != assetKindAvatar) || (asset.RenderMode != renderModeBitmap && asset.RenderMode != renderModeTiled) || (asset.RenderMode == renderModeTiled && (!isSceneRasterKind(asset.Kind) || asset.Levels < 1)) || !validTilePresence(asset) {
				return nil, fmt.Errorf("invalid asset in session %s", sessionID)
			}
			if asset.RetentionPolicy == "" {
				asset.RetentionPolicy = assetReclaimable
				migrated = true
			}
			if asset.RetentionPolicy != assetKeep && asset.RetentionPolicy != assetReclaimable {
				return nil, fmt.Errorf("invalid asset retention in session %s", sessionID)
			}
			if asset.MimeType == "" {
				asset.MimeType = "image/png"
				migrated = true
			}
			if asset.Filename == "" {
				asset.Filename = "image.png"
				migrated = true
			}
			ss.Assets[assetID] = asset
		}
		for assetID, asset := range ss.Assets {
			if provenance := asset.Provenance; provenance != nil && (provenance.Operation != "fixRotation" || provenance.SourceAssetID == "" || provenance.SourceAssetID == assetID || ss.Assets[provenance.SourceAssetID].ID == "" || provenance.RecipeHash == "" || provenance.RecipeVersion == "") {
				return nil, fmt.Errorf("invalid derived asset in session %s", sessionID)
			}
		}
		if migrateLegacyTokenCharacters(ss) {
			migrated = true
		}
		for sceneID, scene := range ss.Scenes {
			if scene == nil || scene.ID != sceneID || scene.Name == "" {
				return nil, fmt.Errorf("invalid scene in session %s", sessionID)
			}
			if scene.ModelVersion != sceneModelVersion {
				return nil, fmt.Errorf("unsupported scene model version %d in scene %s (expected %d); remove or recreate the development data", scene.ModelVersion, sceneID, sceneModelVersion)
			}
			if removeLegacyWalkableLayers(scene) {
				migrated = true
			}
			if migrateTokens(scene) {
				migrated = true
			}
			if !validateSceneStructure(scene, ss.Assets, ss.Members) {
				return nil, fmt.Errorf("invalid scene %s in session %s", sceneID, sessionID)
			}
			if err := validateSceneObstacleReferences(scene, ss.Ruleset); err != nil {
				return nil, fmt.Errorf("invalid scene %s in session %s: %w", sceneID, sessionID, err)
			}
			if ensureSceneStructure(scene) {
				migrated = true
				if !validateSceneStructure(scene, ss.Assets, ss.Members) {
					return nil, fmt.Errorf("invalid scene %s in session %s after structure repair", sceneID, sessionID)
				}
			}
			scene.rebuildRuntime()
		}
		for memberID, m := range ss.Members {
			if m == nil || m.ID != memberID || (m.Role != "gm" && m.Role != "player") {
				return nil, fmt.Errorf("invalid member in session %s", sessionID)
			}
			if m.Role == "gm" && !m.GM {
				m.GM = true
				migrated = true
			}
			if m.GM && m.Role != "gm" {
				m.Role = "gm"
				migrated = true
			}
		}
		for k, v := range ss.Keys {
			if m := ss.Members[v]; m != nil {
				m.Secret = k
			} else {
				return nil, fmt.Errorf("invalid member key in session %s", sessionID)
			}
		}
		if err := validateCampaignMedia(ss); err != nil {
			return nil, fmt.Errorf("invalid media library in session %s: %w", sessionID, err)
		}
		if err := validateLibrary(ss); err != nil {
			return nil, fmt.Errorf("invalid library in session %s: %w", sessionID, err)
		}
		if err := validateSessionCharacterState(ss); err != nil {
			return nil, fmt.Errorf("invalid character state in session %s: %w", sessionID, err)
		}
		if err := validateSessionDiceState(ss); err != nil {
			return nil, fmt.Errorf("invalid dice state in session %s: %w", sessionID, err)
		}
		ss.rebuildTimedRecipients(time.Now())
		rebuildCharacterReferences(ss)
		if refreshAssetOrphans(ss, time.Now()) {
			migrated = true
		}
	}
	if migrated {
		s.dirty = true
		if err := s.saveLocked(); err != nil {
			return nil, fmt.Errorf("save migrated sessions: %w", err)
		}
	}
	return s, nil
}
func (s *Server) save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}
func (s *Server) saveLocked() (saveErr error) {
	if !s.dirty {
		return nil
	}
	started := time.Now()
	stage := "validate"
	defer func() {
		duration := time.Since(started)
		if saveErr != nil {
			s.diagnostic(slog.LevelError, "storage.save.failed", "stage", stage, "duration_ms", duration.Milliseconds(), "error_type", fmt.Sprintf("%T", saveErr), "reason", diagnosticReason(saveErr.Error()), "permission_denied", errors.Is(saveErr, os.ErrPermission), "disk_full", errors.Is(saveErr, syscall.ENOSPC))
		} else if duration >= 500*time.Millisecond {
			s.diagnostic(slog.LevelWarn, "storage.save.slow", "duration_ms", duration.Milliseconds())
		} else if s.diag.enabled(slog.LevelDebug) {
			s.diagnostic(slog.LevelDebug, "storage.save.completed", "duration_ms", duration.Milliseconds())
		}
	}()
	sourcesBefore := map[*Session]map[string]CharacterTOMLSource{}
	defer func() {
		if saveErr != nil {
			for ss, original := range sourcesBefore {
				ss.CharacterSources = original
			}
		}
	}()
	for sessionID, session := range s.sessions {
		sourcesBefore[session] = session.CharacterSources
		session.CharacterSources = maps.Clone(session.CharacterSources)
		initializeSessionCharacterCollections(session)
		initializeSessionDiceState(session)
		if err := syncLibraryCharacterPaths(session); err != nil {
			return err
		}
		if err := validateLibrary(session); err != nil {
			return err
		}
		if err := validateSessionCharacterState(session); err != nil {
			return fmt.Errorf("refuse to save invalid character state in session %s: %w", sessionID, err)
		}
		if err := validateSessionDiceState(session); err != nil {
			return fmt.Errorf("refuse to save invalid dice state in session %s: %w", sessionID, err)
		}
	}
	stage = "serialize"
	b, e := s.marshalCampaigns()
	if e != nil {
		return e
	}
	path := filepath.Join(s.root, "sessions.json")
	stage = "open"
	f, e := os.OpenFile(path+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if e != nil {
		return e
	}
	stage = "write"
	if _, e = f.Write(b); e == nil {
		stage = "sync"
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		stage = "close"
		return closeErr
	}
	stage = "rename"
	if e = os.Rename(path+".tmp", path); e != nil {
		return e
	}
	// GC and imports may remove recipients while combat has paused the scheduler.
	// Prune only after the atomic rename so rollback keeps the original index.
	for _, ss := range s.sessions {
		for id := range ss.timedRecipients {
			if len(ss.CharacterInstances[id].TimedEffects) == 0 {
				delete(ss.timedRecipients, id)
			}
		}
	}
	s.dirty = false
	s.writes++
	return nil
}
func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	if d, ok := w.(*diagnosticHTTPWriter); ok {
		d.failureReason = msg
	}
	http.Error(w, msg, code)
}
func (s *Server) auth(r *http.Request) (*Session, *Member) {
	ss := s.sessions[r.URL.Query().Get("session")]
	if ss == nil {
		return nil, nil
	}
	authorization := r.Header.Get("Authorization")
	if memberID, ok := strings.CutPrefix(authorization, "Atlas-Member "); ok {
		if m := s.playerMember(r, ss, memberID); m != nil {
			return ss, m
		}
		return nil, nil
	}
	if key := strings.TrimPrefix(authorization, "Bearer "); key != "" {
		if m := ss.Members[ss.Keys[key]]; m != nil && !m.Revoked {
			return ss, m
		}
	}
	return nil, nil
}
func (s *Server) send(p *peer, v any) {
	v = diagnosticWire(v)
	select {
	case p.out <- v:
		s.diagnosticOutgoing(p, v)
	default:
		s.diagnostic(slog.LevelError, "websocket.queue_full", "campaign", p.session)
		p.conn.Close()
	}
}

func (s *Server) publishPresence(ss *Session, changed *Member, online bool, except *peer) {
	for p := range s.peers {
		if p == except || p.session != ss.ID {
			continue
		}
		s.send(p, map[string]any{"type": "presence", "member": *changed, "online": online})
	}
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
	sub, _ := fs.Sub(web, "web")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(s.diagnosticHTTP(w, r), r)
	})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if json.NewDecoder(r.Body).Decode(v) != nil {
		fail(w, 400, "Некорректный запрос")
		return false
	}
	return true
}
func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string
		UseAccount bool
	}
	if !decode(w, r, &req) {
		return
	}
	if req.UseAccount && !allowPlayerRequest(w, r) {
		return
	}
	if len(req.Name) > 120 {
		fail(w, 400, "Слишком длинное название")
		return
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		fail(w, 503, "Сервер останавливается")
		return
	}
	var owner *playerAccount
	m := &Member{ID: id(), Name: "Ведущий", Role: "gm", GM: true}
	keys := make(map[string]string)
	if req.UseAccount {
		owner = s.playerFromCookie(r)
		if owner == nil {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, "Войдите снова, чтобы создать кампанию")
			return
		}
		if !owner.canCreateCampaigns() {
			s.mu.Unlock()
			fail(w, http.StatusForbidden, "Вашему аккаунту не разрешено создавать кампании")
			return
		}
		m.Name = owner.Name
	} else {
		if len(s.players.Accounts) != 0 {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, "Войдите, чтобы создать кампанию")
			return
		}
		m.Secret = id()
		keys[m.Secret] = m.ID
	}
	sceneID := id()
	scene := newScene(sceneID, "Сцена 1")
	scene.Published = true
	ss := &Session{
		ID: id(), Name: req.Name, Invite: id(), Members: map[string]*Member{m.ID: m}, Keys: keys,
		Assets: map[string]Asset{}, CampaignRevision: 1, RegistryRevision: 1, CharacterRevision: 1, LibraryRevision: 1, DefinitionOperations: map[string]DefinitionOperationReceipt{}, Scenes: map[string]*Scene{sceneID: scene},
		Ruleset:            cloneRulesetSnapshot(s.defaultRuleset),
		CharacterInstances: map[string]CharacterInstance{}, characterReferences: map[string]map[CharacterTokenReference]struct{}{},
	}
	if len(ss.Ruleset.Characters) != 0 {
		registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
		if err == nil {
			ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, ss.Ruleset, registry)
		}
		if err != nil {
			s.mu.Unlock()
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if ss.Name == "" {
		ss.Name = "Новая история"
	}
	oldDirty := s.dirty
	s.sessions[ss.ID] = ss
	if owner != nil {
		owner.Members[ss.ID] = m.ID
	}
	s.dirty = true
	if s.saveLocked() != nil {
		delete(s.sessions, ss.ID)
		if owner != nil {
			delete(owner.Members, ss.ID)
		}
		s.dirty = oldDirty
		s.mu.Unlock()
		fail(w, 500, "Ошибка сохранения")
		return
	}
	s.mu.Unlock()
	s.diagnostic(slog.LevelInfo, "campaign.created", "campaign", ss.ID, "scenes", 1)
	w.Header().Set("Cache-Control", "no-store")
	if owner != nil {
		reply(w, campaignAccess{Session: ss.ID, Name: ss.Name, Member: m.ID, CanDelete: true})
		return
	}
	reply(w, map[string]any{"session": ss.ID, "key": m.Secret, "invite": ss.Invite})
}
func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	var req struct{ Session, Invite, Name string }
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		fail(w, 503, "Сервер останавливается")
		return
	}
	ss := s.sessions[req.Session]
	if ss == nil || ss.Invite != req.Invite {
		s.mu.Unlock()
		fail(w, 403, "Приглашение недействительно")
		return
	}
	if len(req.Name) > 80 || strings.TrimSpace(req.Name) == "" {
		s.mu.Unlock()
		fail(w, 400, "Укажите имя до 80 символов")
		return
	}
	m := &Member{ID: id(), Name: req.Name, Role: "player", Secret: id()}
	oldRevision, oldDirty := ss.CampaignRevision, s.dirty
	ss.Members[m.ID] = m
	ss.Keys[m.Secret] = m.ID
	ss.CampaignRevision++
	s.dirty = true
	if s.saveLocked() != nil {
		delete(ss.Members, m.ID)
		delete(ss.Keys, m.Secret)
		ss.CampaignRevision, s.dirty = oldRevision, oldDirty
		s.mu.Unlock()
		fail(w, 500, "Ошибка сохранения")
		return
	}
	s.mu.Unlock()
	reply(w, map[string]string{"session": ss.ID, "key": m.Secret})
}

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: webSocketOriginAllowed}

const maxWebSocketMessageBytes = 16 << 10

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	c, e := upgrader.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer c.Close()
	c.SetReadLimit(maxWebSocketMessageBytes)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello struct {
		Session string
		Key     string
		Member  string
	}
	if c.ReadJSON(&hello) != nil {
		s.diagnostic(slog.LevelWarn, "websocket.handshake_failed")
		return
	}
	s.mu.Lock()
	ss := s.sessions[hello.Session]
	if ss == nil {
		s.diagnostic(slog.LevelWarn, "websocket.unknown_campaign")
		s.mu.Unlock()
		c.WriteJSON(map[string]string{"type": "fatal", "message": "Сессия удалена или не существует"})
		return
	}
	var m *Member
	var player *playerAccount
	var playerVersion string
	var playerExpiry int64
	if hello.Key != "" {
		m = ss.Members[ss.Keys[hello.Key]]
	} else if hello.Member != "" {
		player, _, playerExpiry = s.playerSession(r)
		m = player.member(ss, hello.Member)
		if m != nil {
			playerVersion = player.Version
		}
	}
	if m == nil || m.Revoked {
		s.diagnostic(slog.LevelWarn, "websocket.auth_failed")
		s.mu.Unlock()
		c.WriteJSON(map[string]string{"type": "fatal", "message": "Нет доступа к кампании. Вернитесь к списку кампаний и войдите снова"})
		return
	}
	if s.stopping {
		s.mu.Unlock()
		return
	}
	s.peerWG.Add(1)
	defer s.peerWG.Done()
	p := &peer{
		conn:            c,
		member:          m,
		session:         ss.ID,
		out:             make(chan any, 128),
		previewRevision: 1,
	}
	s.peers[p] = true
	s.diagnostic(slog.LevelInfo, "websocket.connected", "campaign", p.session)
	s.send(p, s.snapshotCampaign(ss, p.member))
	if s.storageDegraded {
		s.send(p, map[string]string{"type": "storageError", "message": storageDegradedMessage})
	}
	s.publishPresence(ss, m, true, p)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.previewPeers, p.previewAssetKey)
		delete(s.peers, p)
		s.diagnostic(slog.LevelInfo, "websocket.disconnected", "campaign", p.session)
		if s.sessions[ss.ID] != ss {
			s.mu.Unlock()
			return
		}
		stillOnline := false
		for other := range s.peers {
			if other.session == ss.ID && other.member.ID == m.ID {
				stillOnline = true
				break
			}
		}
		s.publishPresence(ss, m, stillOnline, nil)
		s.mu.Unlock()
	}()
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case v := <-p.out:
				c.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if c.WriteJSON(v) != nil {
					s.diagnostic(slog.LevelWarn, "websocket.write_failed", "campaign", p.session)
					c.Close()
					return
				}
				if s.diag.enabled(slog.LevelDebug) {
					if snapshot, ok := v.(map[string]any); ok && snapshot["type"] == "campaignSnapshot" {
						s.diagnostic(slog.LevelDebug, "campaign.snapshot.sent", "campaign", p.session, "revision", snapshot["campaignRevision"], "scenes", diagnosticSceneCount(snapshot["scenes"]))
					}
				}
			case <-ticker.C:
				if playerExpiry != 0 && time.Now().Unix() >= playerExpiry {
					c.Close()
					return
				}
				if c.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)) != nil {
					c.Close()
					return
				}
			case <-done:
				return
			}
		}
	}()
	c.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.SetPongHandler(func(string) error { return c.SetReadDeadline(time.Now().Add(60 * time.Second)) })
	for {
		var msg Command
		if err := c.ReadJSON(&msg); err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				s.diagnostic(slog.LevelWarn, "websocket.read_failed", "campaign", p.session, "error_type", fmt.Sprintf("%T", err))
			}
			return
		}
		var receivedAt time.Time
		if msg.Seq > 0 && s.diag.enabled(slog.LevelWarn) {
			receivedAt = time.Now()
		}
		s.mu.Lock()
		if s.stopping || m.Revoked || (player != nil && (player.Version != playerVersion || time.Now().Unix() >= playerExpiry)) {
			s.mu.Unlock()
			return
		}
		if msg.Type == "diagnosticPing" {
			s.send(p, map[string]any{"type": "diagnosticPong", "diagnosticNonce": msg.DiagnosticNonce})
		} else if msg.Type == "mapEvent" || msg.Type == "mapSync" {
			s.mapEventCommand(ss, p, msg)
		} else if msg.Type == "sync" {
			if s.diag.enabled(slog.LevelDebug) {
				s.diagnostic(slog.LevelDebug, "sync.requested", "campaign", p.session, "scene", diagnosticID(p.sceneID))
			}
			p.previewChoicesSent = false
			s.send(p, s.snapshotSceneForPeer(ss, p))
			s.sendRollHistory(ss, p)
		} else if msg.Type == "view" {
			if p.sceneID == "" || msg.SceneID != p.sceneID || msg.Region == nil || !msg.Region.valid() {
				s.send(p, map[string]string{"type": "error", "message": "Некорректная область сцены"})
			} else {
				scene := ss.Scenes[p.sceneID]
				if !sceneVisible(scene, m) || p.playerPreview && !scene.Published {
					s.send(p, map[string]string{"type": "error", "message": "Сцена недоступна"})
					s.mu.Unlock()
					continue
				}
				previousFloor, previousActive, previousRegion := p.floorID, p.activeTokenID, p.region
				if memberIsGM(m) && !p.playerPreview && msg.ViewFloorID != "" {
					if scene.Floors[msg.ViewFloorID].ID == "" {
						s.send(p, map[string]string{"type": "error", "message": "Этаж не найден"})
						s.mu.Unlock()
						continue
					}
					p.floorID = msg.ViewFloorID
				}
				p.floorID = currentFloorForPeer(p, scene)
				region := *msg.Region
				p.region = &region
				if previousRegion == nil || previousFloor != p.floorID || previousActive != p.activeTokenID {
					s.send(p, s.snapshotSceneForPeer(ss, p))
				} else {
					s.refreshSceneProjection(ss, scene, p, "", true, true, previousRegion)
				}
			}
		} else if msg.Type == "visionMode" {
			s.setVisionMode(ss, p, msg)
		} else if msg.Type == "visionAngle" {
			s.sendVisionAngle(ss, p, msg)
		} else if msg.Type == "playerPreview" {
			if !memberIsGM(m) || msg.PreviewEnabled == nil {
				s.send(p, map[string]string{"type": "error", "operation": "playerPreview", "message": "Player View доступен только ведущему"})
			} else if p.sceneID == "" || (msg.SceneID != "" && msg.SceneID != p.sceneID) {
				s.send(p, map[string]string{"type": "error", "operation": "playerPreview", "message": "Сначала откройте сцену"})
			} else {
				changed := p.playerPreview != *msg.PreviewEnabled
				s.setPeerPlayerPreview(p, *msg.PreviewEnabled)
				if msg.ActiveTokenID != "" {
					if token, ok := activeTokenForPeer(p, ss.Scenes[p.sceneID], msg.ActiveTokenID); ok {
						p.activeTokenID = token.ID
					}
				}
				if changed {
					s.diagnostic(slog.LevelInfo, "scene.preview_changed", "campaign", p.session, "scene", diagnosticID(p.sceneID), "preview", p.playerPreview)
					p.region = nil
				}
				scene := ss.Scenes[p.sceneID]
				if token, ok := activeTokenForPeer(p, scene, p.activeTokenID); ok {
					p.floorID = tokenFloorID(scene, token)
				}
				s.send(p, s.snapshotSceneForPeer(ss, p))
				if changed {
					s.refreshCharacterWatchForSelection(ss, p)
					s.sendRollHistory(ss, p)
				}
			}
		} else if msg.Type == "activeToken" {
			if scene := ss.Scenes[p.sceneID]; !sceneVisible(scene, m) || msg.SceneID != p.sceneID {
				s.send(p, map[string]string{"type": "error", "operation": "activeToken", "message": "Токен нельзя сделать активным"})
			} else if !previewContextMatches(p, msg) {
				s.send(p, map[string]any{"type": "error", "operation": "activeToken", "errorCode": previewContextChangedErrorCode, "message": previewContextChangedIssue, "previewRevision": p.previewRevision})
				s.send(p, s.snapshotSceneForPeer(ss, p))
			} else if token, ok := activeTokenForPeer(p, scene, msg.ActiveTokenID); !ok && !(memberIsGM(m) && msg.ActiveTokenID == "") {
				s.send(p, map[string]string{"type": "error", "operation": "activeToken", "message": "Токен не принадлежит игроку"})
			} else if msg.Region != nil && !msg.Region.valid() {
				s.send(p, map[string]string{"type": "error", "operation": "activeToken", "message": "Некорректная область сцены"})
			} else {
				previousID, previousFloor := p.activeTokenID, p.floorID
				p.activeTokenID = token.ID
				if token.ID != "" {
					p.floorID = tokenFloorID(scene, token)
				}
				if msg.Region != nil {
					region := *msg.Region
					if msg.Focus && token.ID != "" {
						width, height := region.Right-region.Left, region.Bottom-region.Top
						region = SceneRegion{Left: token.X - width/2, Top: token.Y - height/2, Right: token.X + width/2, Bottom: token.Y + height/2}
					}
					p.region = &region
				}
				if memberIsGM(m) && !p.playerPreview && previousFloor == p.floorID && msg.Region == nil {
					s.send(p, map[string]any{"type": "activeToken", "sceneId": scene.ID, "activeTokenId": token.ID})
					if previousID != token.ID {
						s.refreshVisionProjection(ss, scene, p, "", true)
					}
				} else {
					s.send(p, s.snapshotSceneForPeer(ss, p))
				}
				if p.playerPreview && previousID != p.activeTokenID {
					s.refreshCharacterWatchForSelection(ss, p)
					s.send(p, map[string]any{"type": "actionProgressSync", "sceneId": scene.ID, "pendingActions": pendingActionViews(ss, p)})
				}
			}
		} else if msg.Type == "subscribe" {
			if msg.SceneID == "" {
				if p.sceneID != "" {
					s.diagnostic(slog.LevelInfo, "scene.closed", "campaign", p.session, "scene", diagnosticID(p.sceneID))
				}
				p.sceneID = ""
				p.floorID = ""
				p.activeTokenID = ""
				p.region = nil
				p.delivery = 0
				p.visionMode, p.previewChoicesSent = "", false
				p.vision, p.visionSent, p.visionTokens, p.visionElements = nil, nil, nil, nil
				p.predictionGeometrySent, p.predictionGeometryPublicSent = nil, false
				s.send(p, s.snapshotCampaign(ss, m))
			} else if msg.PreviewEnabled != nil && *msg.PreviewEnabled && !memberIsGM(m) {
				s.send(p, map[string]string{"type": "error", "operation": "playerPreview", "message": "Player View доступен только ведущему"})
			} else if scene := ss.Scenes[msg.SceneID]; scene == nil || (!memberIsGM(m) && !scene.Published) {
				s.send(p, map[string]string{"type": "error", "message": "Сцена недоступна"})
			} else {
				if p.sceneID != msg.SceneID {
					p.visionMode, p.previewChoicesSent = "", false
					p.vision, p.visionSent, p.visionTokens, p.visionElements = nil, nil, nil, nil
					p.predictionGeometrySent, p.predictionGeometryPublicSent = nil, false
				}
				if msg.PreviewEnabled != nil {
					s.setPeerPlayerPreview(p, *msg.PreviewEnabled)
				}
				if !memberIsGM(m) {
					p.playerDetails = msg.PlayerDetails
				}
				p.sceneID = msg.SceneID
				s.diagnostic(slog.LevelInfo, "scene.opened", "campaign", p.session, "scene", diagnosticID(p.sceneID), "preview", p.playerPreview)
				p.activeTokenID = msg.ActiveTokenID
				if tok, ok := activeTokenForPeer(p, scene, p.activeTokenID); ok && memberIsGM(m) && !p.playerPreview && msg.ViewFloorID == "" {
					p.floorID = tokenFloorID(scene, tok)
				}
				if memberIsGM(m) && !p.playerPreview && scene.Floors[msg.ViewFloorID].ID != "" {
					p.floorID = msg.ViewFloorID
				}
				p.floorID = currentFloorForPeer(p, scene)
				p.region = nil
				p.delivery = 0
				s.send(p, s.snapshotSceneForPeer(ss, p))
				s.sendRollHistory(ss, p)
			}
		} else if msg.Type == "playerDetails" {
			if !memberIsGM(m) && p.sceneID != "" && msg.SceneID == p.sceneID && p.playerDetails != msg.PlayerDetails {
				p.playerDetails = msg.PlayerDetails
				if p.playerDetails {
					s.sendActionTraceHistory(ss, p)
				}
			}
		} else if msg.Type == "actionHistoryPage" {
			if msg.SceneID == p.sceneID && p.sceneID != "" {
				s.sendActionHistoryPage(ss, p, msg.BeforeActionRevision)
			}
		} else if msg.Type == "characterHover" {
			s.sendCharacterHover(ss, p, msg)
		} else if msg.Type == "objectHover" {
			s.sendObjectHover(ss, p, msg)
		} else if msg.Type == "actionTargets" {
			s.sendActionTargets(ss, p, msg)
		} else if msg.Type == "characterWatch" {
			if !memberIsGM(m) {
				p.playerDetails = msg.PlayerDetails
			}
			s.watchCharacter(ss, p, msg.CharacterID, msg.CharacterWatch, msg.CharacterDelta)
		} else if msg.Type == "characterStatTrace" {
			s.sendCharacterStatTrace(ss, p, msg)
		} else if msg.Type == "characterUnwatch" {
			s.unwatchCharacter(p, msg.CharacterID, msg.CharacterWatch)
		} else {
			var startedAt time.Time
			if !receivedAt.IsZero() {
				startedAt = time.Now()
			}
			if s.diag.enabled(slog.LevelDebug) && commandPersistence(msg.Type) != persistenceRealtime {
				s.diagnostic(slog.LevelDebug, "command.received", "campaign", p.session, "operation", diagnosticCommand(msg.Type), "client", diagnosticID(msg.Client), "seq", msg.Seq, "scene", diagnosticID(msg.SceneID))
			}
			s.command(ss, p, msg)
			if !startedAt.IsZero() {
				wait, elapsed := startedAt.Sub(receivedAt), time.Since(startedAt)
				if wait >= 500*time.Millisecond || elapsed >= 500*time.Millisecond {
					s.diagnostic(slog.LevelWarn, "command.slow", "campaign", p.session, "operation", diagnosticCommand(msg.Type), "client", diagnosticID(msg.Client), "seq", msg.Seq, "lock_wait_ms", wait.Milliseconds(), "duration_ms", elapsed.Milliseconds())
				}
			}
		}
		s.mu.Unlock()
	}
}

func validNumber(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= 1000000
}
func (s *Server) uploadAsset(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("kind") == assetKindAvatar {
		s.uploadAvatar(w, r)
		return
	}
	s.mu.Lock()
	ss, m := s.auth(r)
	sceneID := r.URL.Query().Get("scene")
	scene := ssScene(ss, sceneID)
	allowed := memberIsGM(m) && scene != nil
	s.mu.Unlock()
	if !allowed {
		fail(w, 403, "Нужны права ведущего")
		return
	}
	select {
	case s.imageJobs <- struct{}{}:
		defer func() { <-s.imageJobs }()
	default:
		fail(w, 429, "Другая карта уже обрабатывается")
		return
	}
	kind, validKind := canonicalAssetKind(r.URL.Query().Get("kind"))
	if !validKind {
		fail(w, 400, "Неизвестный тип")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, uploadLimit)
	a, e := prepareCampaignMediaReader(r.Context(), s.root, r.Body)
	if e == nil {
		variant := "scene"
		if kind == assetKindToken {
			variant = "avatar.png"
		} else if r.URL.Query().Get("objectMedia") == "1" {
			variant = "artwork.png"
		}
		e = ensureUniversalPartLocked(r.Context(), s.root, a, variant)
	}
	if e != nil {
		s.mu.Lock()
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		status := http.StatusBadRequest
		var maxBytes *http.MaxBytesError
		if errors.Is(e, errUploadSize) || errors.As(e, &maxBytes) {
			status = http.StatusRequestEntityTooLarge
		}
		if errors.Is(e, errVipsMissing) {
			status = http.StatusServiceUnavailable
		}
		fail(w, status, e.Error())
		return
	}
	if r.Context().Err() != nil {
		s.mu.Lock()
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		return
	}
	a.Filename = mediaUploadFilename(r.URL.Query().Get("name"), a.Filename)
	s.mu.Lock()
	if s.stopping {
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		fail(w, 503, "Сервер останавливается")
		return
	}
	if r.Context().Err() != nil {
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		return
	}
	currentSession, currentMember := s.auth(r)
	if currentSession != ss || !memberIsGM(currentMember) || ss.Scenes[sceneID] != scene {
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		fail(w, http.StatusConflict, "Сцена была закрыта во время загрузки")
		return
	}
	oldAsset, hadAsset := ss.Assets[a.ID]
	oldMedia := ss.MediaLibrary
	oldAssets := cloneAssetRegistry(ss.Assets)
	oldRevision, oldDirty := scene.Revision, s.dirty
	oldElements := make(map[string]SceneElement, len(scene.Elements))
	for elementID, element := range scene.Elements {
		oldElements[elementID] = element
	}
	oldFloors := make(map[string]Floor, len(scene.Floors))
	for floorID, floor := range scene.Floors {
		oldFloors[floorID] = floor
	}
	if hadAsset {
		a.RetentionPolicy = oldAsset.RetentionPolicy
		a.CreatedAt = oldAsset.CreatedAt
		a.OrphanSince = oldAsset.OrphanSince
	}
	ss.Assets[a.ID] = a
	if err := addUnsortedMedia(ss, a, a.Filename); err != nil {
		ss.Assets = oldAssets
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		fail(w, 400, err.Error())
		return
	}
	if kind == assetKindScene && r.URL.Query().Get("objectMedia") != "1" {
		floorID := r.URL.Query().Get("floor")
		layerID := r.URL.Query().Get("layer")
		if scene.Floors[floorID].ID == "" {
			floorID = firstFloorID(scene)
		}
		if layer := scene.Layers[layerID]; layer.ID == "" || layer.Kind != layerKindVisual || layer.FloorID != floorID {
			layerID = firstLayerID(scene, floorID)
		}
		elementID := id()
		name := strings.TrimSuffix(a.Filename, filepath.Ext(a.Filename))
		if name == "" {
			name = "Изображение"
		}
		transform := Transform{Width: float64(a.Width), Height: float64(a.Height)}
		if sx, sy := r.URL.Query().Get("x"), r.URL.Query().Get("y"); sx != "" && sy != "" {
			x, xerr := strconv.ParseFloat(sx, 64)
			y, yerr := strconv.ParseFloat(sy, 64)
			if xerr == nil && yerr == nil && validNumber(x) && validNumber(y) {
				transform.X, transform.Y = x-transform.Width/2, y-transform.Height/2
			}
		}
		scene.Elements[elementID] = SceneElement{ID: elementID, FloorID: floorID, LayerID: layerID, AssetID: a.ID, Name: name, Transform: transform, Visible: true, Opacity: 1}
		scene.Revision++
		scene.rebuildRuntime()
	}
	refreshAssetOrphans(ss, time.Now())
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		ss.Assets, ss.MediaLibrary = oldAssets, oldMedia
		s.discardPreparedAssetLocked(a.ID)
		scene.Elements, scene.Revision, s.dirty = oldElements, oldRevision, oldDirty
		scene.Floors = oldFloors
		scene.rebuildRuntime()
		s.mu.Unlock()
		fail(w, 500, "Ошибка сохранения")
		return
	}
	if kind == assetKindScene && r.URL.Query().Get("objectMedia") != "1" {
		s.publishSceneSnapshot(ss, sceneID)
	}
	if ss.MediaLibrary.Revision != oldMedia.Revision {
		s.publishMediaRevision(ss)
	}
	s.mu.Unlock()
	reply(w, a)
}
func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Authorization, Cookie")
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/asset/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	ss, m := s.auth(r)
	allowed := false
	if ss != nil && m != nil {
		previewKey := r.URL.Query().Get("previewKey")
		viewKey := r.URL.Query().Get("visionKey")
		if viewKey != "" {
			for p := range s.peers {
				if p.visionAssetKey == viewKey && p.session == ss.ID && p.member.ID == m.ID &&
					p.sceneID == r.URL.Query().Get("scene") && peerUsesPlayerProjection(p) {
					allowed = rasterVisibleToPeer(ss, p, parts[0], !universalMedia(ss.Assets[parts[0]]) || mediaPartSide(parts[1]) > 0 || parts[1] == "token.png")
					break
				}
			}
		} else if previewKey == "" {
			a := ss.Assets[parts[0]]
			if universalMedia(a) && mediaPartSide(parts[1]) == 0 && parts[1] != "token.png" {
				allowed = sceneRasterVisibleToAtToken(ss, m, r.URL.Query().Get("scene"), parts[0], r.URL.Query().Get("activeTokenId"))
			} else {
				allowed = assetVisibleToAtToken(ss, m, r.URL.Query().Get("scene"), parts[0], r.URL.Query().Get("activeTokenId"))
				if !allowed && (parts[1] == "media-thumb.png" || parts[1] == "artwork.png") {
					allowed = sheetArtworkVisibleTo(ss, m, parts[0])
				}
			}
		} else {
			peer := s.previewPeers[previewKey]
			if peer != nil && peer.session == ss.ID && peer.member.ID == m.ID && peer.sceneID == r.URL.Query().Get("scene") && peer.playerPreview {
				allowed = rasterVisibleToPeer(ss, peer, parts[0], !universalMedia(ss.Assets[parts[0]]) || mediaPartSide(parts[1]) > 0 || parts[1] == "token.png")
			}
		}
	}
	if ss != nil && m != nil {
		if r.URL.Query().Get("objectEditor") == "1" && memberIsGM(m) {
			allowed = true
		}
		if !universalMedia(ss.Assets[parts[0]]) || mediaPartSide(parts[1]) > 0 {
			grant := r.URL.Query().Get("objectGrant")
			if validObjectMediaGrant(ss, m, parts[0], grant) || s.validVisionHoverMedia(ss, m, r.URL.Query().Get("scene"), parts[0], grant) {
				allowed = true
			}
		}
	}
	asset := Asset{}
	if ss != nil {
		asset = ss.Assets[parts[0]]
	}
	s.mu.Unlock()
	if !allowed || asset.ID == "" {
		fail(w, 403, "Ассет недоступен")
		return
	}
	name := parts[1]
	if strings.ContainsAny(name, "/\\:") || (!strings.HasSuffix(name, ".png")) {
		http.NotFound(w, r)
		return
	}
	if universalMedia(asset) {
		requested := name
		name = universalPartName(asset, name)
		if requested == "image.png" {
			// Only the scene placement path may build a scene representation.
			if !mediaReady(s.root, asset, "scene") {
				fail(w, 404, "Представление сцены не подготовлено")
				return
			}
		} else if mediaPartSide(name) > 0 {
			if err := s.ensureUniversalPart(r.Context(), asset, name); err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
	}
	if name == "avatar.png" && asset.Kind == assetKindToken {
		name = "token.png"
	} else if name == "token.png" && asset.Kind == assetKindAvatar {
		name = "avatar.png"
	}
	if r.URL.Query().Get("objectGrant") != "" || r.URL.Query().Get("objectEditor") != "" || r.URL.Query().Get("visionKey") != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	http.ServeFile(w, r, filepath.Join(s.root, "assets", parts[0], name))
}
func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	root := flag.String("data", "data", "persistent storage directory")
	logLevel := flag.String("log-level", "info", "diagnostic level: off, error, warn, info, debug, trace")
	rulesetPath := flag.String("ruleset", "", "default ruleset TOML for new sessions")
	flag.Parse()
	level, ok := diagnosticLevel(*logLevel)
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
	s.diag, err = newDiagnosticLog(filepath.Join(*root, "logs"), level)
	if err != nil {
		log.Print("ATLAS: diagnostic log unavailable; continuing without file logging")
	}
	defer s.diag.close()
	if s.diag.enabled(slog.LevelInfo) {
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
		s.diag.close()
		log.Fatal(err)
	}
	s.diagnostic(slog.LevelInfo, "server.stopped")
}
