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
	return openServer(root, false, rulesetDefaults...)
}
func openServer(root string, service bool, rulesetDefaults ...RulesetSnapshot) (*Server, error) {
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
	store, err := openCampaignStorage(root)
	if err != nil {
		jobCancel()
		return nil, err
	}
	s.store = store
	s.database, _ = store.(*sqliteStore)
	ready := false
	defer func() {
		if !ready {
			jobCancel()
			if s.database != nil {
				s.database.db.Close()
			}
		}
	}()
	var file campaignFile
	var upgrades map[string]*Session
	if service && s.database != nil {
		s.cold = map[string]*campaignSlot{}
		upgrades = map[string]*Session{}
		fogIDs := map[string]bool{}
		file, err = s.database.loadValidated(func(ss *Session) (*Session, error) {
			check := Server{database: s.database, sessions: map[string]*Session{ss.ID: ss}}
			changed, err := check.initializeWithFog(fogIDs)
			if err != nil {
				return nil, err
			}
			if changed {
				upgrades[ss.ID] = ss
				return ss, nil
			}
			if needsSimulation(ss) {
				return ss, nil
			}
			slot := newCampaignSlot(ss)
			s.cold[ss.ID] = slot
			return slot.head.Load(), nil
		})
	} else {
		file, err = store.Load()
	}
	if err != nil {
		return nil, err
	}
	s.installCampaignFile(file)
	if s.sessions == nil {
		return nil, fmt.Errorf("invalid saved sessions: null root")
	}
	if err := s.initPlayerAuth(); err != nil {
		return nil, fmt.Errorf("invalid saved player accounts: %w", err)
	}
	if s.cold == nil {
		migrated, err := s.initializeSessions()
		if err != nil {
			return nil, err
		}
		if s.database == nil {
			if err := s.migrateDatabase(); err != nil {
				return nil, fmt.Errorf("initialize Atlas database: %w", err)
			}
		} else if migrated {
			s.dirty = true
			if err := s.saveLocked(); err != nil {
				return nil, fmt.Errorf("save migrated sessions: %w", err)
			}
		}
	} else if len(upgrades) > 0 {
		s.dirty = true
		if err := s.persistLocked(campaignWrite{Full: upgrades}); err != nil {
			return nil, fmt.Errorf("save migrated sessions: %w", err)
		}
	}
	if err := ensureActiveMarker(root); err != nil {
		return nil, err
	}
	ready = true
	return s, nil
}

func (s *Server) initializeSessions() (bool, error) {
	return s.initializeWithFog(map[string]bool{})
}
func (s *Server) initializeWithFog(fogIDs map[string]bool) (bool, error) {
	migrated := false
	for sessionID, ss := range s.sessions {
		if sessionID == "" || ss == nil || ss.ID != sessionID || ss.Invite == "" || len(ss.Members) == 0 || ss.Keys == nil || ss.Assets == nil || ss.Scenes == nil || ss.CampaignRevision == 0 {
			return false, fmt.Errorf("invalid session %s", sessionID)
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
				return false, fmt.Errorf("invalid asset in session %s", sessionID)
			}
			if asset.RetentionPolicy == "" {
				asset.RetentionPolicy = raster.AssetReclaimable
				migrated = true
			}
			if asset.RetentionPolicy != raster.AssetKeep && asset.RetentionPolicy != raster.AssetReclaimable {
				return false, fmt.Errorf("invalid asset retention in session %s", sessionID)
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
				return false, fmt.Errorf("invalid derived asset in session %s", sessionID)
			}
		}
		for sceneID, scene := range ss.Scenes {
			if scene == nil || scene.ID != sceneID || scene.Name == "" {
				return false, fmt.Errorf("invalid scene in session %s", sessionID)
			}
		}
		if migrateLegacyTokenCharacters(ss) {
			migrated = true
		}
		for sceneID, scene := range ss.Scenes {
			if scene.ModelVersion != geom.SceneModelVersion {
				return false, fmt.Errorf("unsupported scene model version %d in scene %s (expected %d); remove or recreate the development data", scene.ModelVersion, sceneID, geom.SceneModelVersion)
			}
			if grid := scene.Fog; grid != nil {
				if !identity.ValidHex(grid.ID, 16) || fogIDs[grid.ID] || !(grid.Step >= 1 && grid.Step <= maxVisionWorldRadius) {
					return false, fmt.Errorf("invalid fog grid in scene %s", sceneID)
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
				return false, fmt.Errorf("invalid scene %s in session %s", sceneID, sessionID)
			}
			if err := validateSceneObstacleReferences(scene, ss.Ruleset); err != nil {
				return false, fmt.Errorf("invalid scene %s in session %s: %w", sceneID, sessionID, err)
			}
			if ensureSceneStructure(scene) {
				migrated = true
				if !validateSceneStructure(scene, ss.Assets, ss.Members) {
					return false, fmt.Errorf("invalid scene %s in session %s after structure repair", sceneID, sessionID)
				}
			}
			scene.rebuildRuntime()
		}
		for memberID, m := range ss.Members {
			if m == nil || m.ID != memberID || (m.Role != "gm" && m.Role != "player") {
				return false, fmt.Errorf("invalid member in session %s", sessionID)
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
				return false, fmt.Errorf("invalid member key in session %s", sessionID)
			}
		}
		if err := validateCampaignMedia(ss); err != nil {
			return false, fmt.Errorf("invalid media library in session %s: %w", sessionID, err)
		}
		if s.database == nil {
			if err := syncLibraryCharacterPaths(ss); err != nil {
				return false, fmt.Errorf("migrate library in session %s: %w", sessionID, err)
			}
		}
		if err := validateLibrary(ss); err != nil {
			return false, fmt.Errorf("invalid library in session %s: %w", sessionID, err)
		}
		if err := ss.compileAppearancePacks(); err != nil {
			return false, fmt.Errorf("invalid appearance packs in session %s: %w", sessionID, err)
		}
		// Older saves contain gameplay journals without reversible values.
		// An existing encounter starts at the loaded state, including any prompt.
		if h := ss.battle; h != nil && h.Scene != ss.CombatSceneID {
			sc := ss.Scenes[ss.CombatSceneID]
			if h.Scene != "" || sc == nil || sc.Maneuver == nil || sc.Maneuver.Phase != "contact" || len(h.Order) != 0 || h.Open != "" {
				return false, fmt.Errorf("invalid combat history in session %s", sessionID)
			}
			ss.battle = ss.transitionHistory(time.UnixMilli(sc.GameMS))
			migrated = true
		}
		if sc := ss.Scenes[ss.CombatSceneID]; sc != nil && ss.battle == nil {
			h := newCombatHistory(sc.ID)
			h.Boundary = "Состояние при обновлении сервера"
			if sc.Maneuver != nil {
				h.Open, h.Entrance, h.Deadline = sc.Maneuver.ID, true, time.UnixMilli(sc.GameMS).Add(actionStepLifetime)
			}
			for _, pending := range ss.PendingActions {
				if pending != nil && pending.SceneID == sc.ID && h.Open == "" {
					h.Open, h.Entrance, h.Deadline = pending.ID, true, pending.Deadline
				}
			}
			ss.battle = h
			migrated = true
		}
		if h := ss.battle; h != nil {
			total := 0
			for _, key := range h.Order {
				e := h.Steps[key]
				if e == nil || e.Size < 1 || e.Size > maxChangeBytes {
					return false, fmt.Errorf("missing or invalid combat step in session %s", sessionID)
				}
				total += e.Size
			}
			if total != h.Bytes || total > maxChangeBytes || len(h.Order) != len(h.Steps) {
				return false, fmt.Errorf("invalid combat history in session %s", sessionID)
			}
		}
		// Records are immutable and writes are validated at generation or import.
		// Check restored pins once here, outside the per-command save path.
		catalog, err := activeAppearance(ss.Ruleset.Registry.appearance)
		if err != nil {
			return false, err
		}
		for characterID, instance := range ss.CharacterInstances {
			if err := catalog.ValidateStored(instance.AutoAppearance); err != nil {
				return false, fmt.Errorf("session %s character %q: %w", sessionID, characterID, err)
			}
			if err := catalog.ValidateStored(instance.OriginalAppearance); err != nil {
				return false, fmt.Errorf("session %s character %q: %w", sessionID, characterID, err)
			}
			if err := catalog.ValidateStored(instance.Appearance); err != nil {
				return false, fmt.Errorf("session %s character %q: %w", sessionID, characterID, err)
			}
		}
		if changed, err := ss.refreshAppearances(); err != nil {
			return false, err
		} else if changed {
			migrated = true
		}
		if err := validateSessionCharacterState(ss); err != nil {
			return false, fmt.Errorf("invalid character state in session %s: %w", sessionID, err)
		}
		if err := validateSessionDiceState(ss); err != nil {
			return false, fmt.Errorf("invalid dice state in session %s: %w", sessionID, err)
		}
		// Legacy scene deletion left unanswerable prompts. Keep the journal
		// and all committed costs, release only the obsolete wait.
		for id, p := range ss.PendingActions {
			if ss.Scenes[p.SceneID] == nil {
				delete(ss.PendingActions, id)
				migrated = true
			}
		}
		ss.rebuildTimedRecipients(time.Now())
		rebuildCharacterReferences(ss)
		if refreshAssetOrphans(ss, time.Now()) {
			migrated = true
		}
	}
	return migrated, nil
}

func (s *Server) save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Server) saveLocked() error {
	return s.persistLocked(campaignWrite{All: true})
}

func (s *Server) saveCampaignLocked(ss *Session) error {
	return s.persistLocked(campaignWrite{Full: map[string]*Session{ss.ID: ss}})
}

// Account changes may span several campaigns. Include only the affected
// memberships and the account directory in the same commit.
func (s *Server) saveAccessLocked(campaigns ...*Session) error {
	w := campaignWrite{Global: true, Full: make(map[string]*Session, len(campaigns))}
	for _, ss := range campaigns {
		if s.sessions[ss.ID] == nil {
			// Campaign deletion also revokes all account memberships.
			w.Deleted = ss.ID
		} else {
			w.Full[ss.ID] = ss
		}
	}
	return s.persistLocked(w)
}

func (s *Server) campaignStore() campaignStore {
	if s.store != nil {
		return s.store
	}
	return s.database
}

func (s *Server) persistLocked(write campaignWrite) (saveErr error) {
	// A ChangeSet is an explicit commit, including history traversal and
	// receipt-only rejections. Neither requires a pending background flush.
	if !s.dirty && write.ChangeSet == nil {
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
	write.All = write.All || s.posesOverflow || (len(write.Full) == 0 && write.ChangeSet == nil && len(write.Clocks) == 0 &&
		len(s.dirtyPoses) == 0 && len(s.pending.full) == 0 && len(s.pending.receipts) == 0 && len(s.pending.content) == 0 && !s.pending.global && !write.Global)
	if write.All && s.hub != nil && s.actor == nil {
		return errors.New("cannot persist campaign catalog as game data")
	}
	if write.All {
		write.Full = s.sessions
		if s.actor != nil {
			write.All = false
		}
	} else {
		if write.Full == nil {
			write.Full = map[string]*Session{}
		}
		for cid := range s.pending.full {
			if ss := s.sessions[cid]; ss != nil {
				write.Full[cid] = ss
			}
		}
		// A partial update must never be the first record of a campaign.
		includeNew := func(cid string) {
			if s.database != nil && s.database.lookup(cid) == nil && s.sessions[cid] != nil {
				write.Full[cid] = s.sessions[cid]
			}
		}
		for key := range s.dirtyPoses {
			includeNew(key.CampaignID)
		}
		for key := range s.pending.receipts {
			includeNew(key.campaign)
		}
		for key := range s.pending.content {
			includeNew(key.campaign)
		}
		for _, clock := range write.Clocks {
			includeNew(clock.ss.ID)
		}
		if c := write.ChangeSet; c != nil {
			includeNew(c.CampaignID)
			if ss := s.sessions[c.CampaignID]; ss == nil {
				return errors.New("unknown campaign in change set")
			} else if write.Full[c.CampaignID] == nil && (c.After.Action != c.Before.Action || c.After.Roll != c.Before.Roll) {
				if err := validateSessionDiceState(ss); err != nil {
					return err
				}
			}
		}
	}
	for sessionID, session := range write.Full {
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
	stage = "commit"
	write.Snapshot = s.currentFile()
	write.Pending = s.pending
	write.PoseKeys = s.dirtyPoses
	if s.store == nil && s.database == nil {
		return errors.New("campaign store is not open")
	}
	if err := s.campaignStore().Commit(write); err != nil {
		return err
	}
	// GC and imports may remove recipients while combat has paused the scheduler.
	// Prune only after commit so rollback keeps the original index.
	for _, ss := range write.Full {
		for id := range ss.timedRecipients {
			if len(ss.CharacterInstances[id].TimedEffects) == 0 {
				delete(ss.timedRecipients, id)
				ss.indexEffectLinks(id)
				if ss.sim != nil {
					ss.sim.stopTimer(id)
					ss.indexEffects(id)
				}
			}
		}
	}
	s.dirty = false
	s.pending = pendingWrites{}
	s.dirtyPoses, s.posesOverflow = nil, false
	s.writes++
	if s.actor != nil && write.Full[s.actor.id] != nil {
		s.actor.publishCatalog()
	}
	return nil
}
