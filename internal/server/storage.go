package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"planar/internal/diagnostics"
	geom "planar/internal/geometry"
	"planar/internal/identity"
	"planar/internal/raster"
)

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
	s.npcWake = make(chan struct{}, 1)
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
	fogIDs := map[string]bool{}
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
				if raster.IsSceneRasterKind(asset.Kind) && asset.Levels > 0 {
					asset.RenderMode = raster.RenderModeTiled
				} else {
					asset.RenderMode = raster.RenderModeBitmap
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
			if asset.ID != assetID || asset.Width <= 0 || asset.Height <= 0 || (!raster.IsSceneRasterKind(asset.Kind) && asset.Kind != raster.AssetKindToken && asset.Kind != raster.AssetKindAvatar) || (asset.RenderMode != raster.RenderModeBitmap && asset.RenderMode != raster.RenderModeTiled) || (asset.RenderMode == raster.RenderModeTiled && (!raster.IsSceneRasterKind(asset.Kind) || asset.Levels < 1)) || !raster.ValidTilePresence(asset) {
				return nil, fmt.Errorf("invalid asset in session %s", sessionID)
			}
			if asset.RetentionPolicy == "" {
				asset.RetentionPolicy = raster.AssetReclaimable
				migrated = true
			}
			if asset.RetentionPolicy != raster.AssetKeep && asset.RetentionPolicy != raster.AssetReclaimable {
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
			if scene.ModelVersion != geom.SceneModelVersion {
				return nil, fmt.Errorf("unsupported scene model version %d in scene %s (expected %d); remove or recreate the development data", scene.ModelVersion, sceneID, geom.SceneModelVersion)
			}
			if grid := scene.Fog; grid != nil {
				if !identity.ValidHex(grid.ID, 16) || fogIDs[grid.ID] || !(grid.Step >= 1 && grid.Step <= maxVisionWorldRadius) {
					return nil, fmt.Errorf("invalid fog grid in scene %s", sceneID)
				}
				fogIDs[grid.ID] = true
			} else if scene.ObstacleSettings.FogOfWar {
				scene.Fog = newFogGrid(scene)
				migrated = true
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
			s.diagnostic(slog.LevelError, "storage.save.failed", "stage", stage, "duration_ms", duration.Milliseconds(), "error_type", fmt.Sprintf("%T", saveErr), "reason", diagnostics.Reason(saveErr.Error()), "permission_denied", errors.Is(saveErr, os.ErrPermission), "disk_full", errors.Is(saveErr, syscall.ENOSPC))
		} else if duration >= 500*time.Millisecond {
			s.diagnostic(slog.LevelWarn, "storage.save.slow", "duration_ms", duration.Milliseconds())
		} else if s.diag.Enabled(slog.LevelDebug) {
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
