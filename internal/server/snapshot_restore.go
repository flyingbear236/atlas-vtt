package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"planar/internal/identity"
	"planar/internal/raster"
)

func (a *snapshotReader) addMedia(path string) error {
	body, err := a.take(path)
	var asset raster.Asset
	if err != nil || json.Unmarshal(body, &asset) != nil || !identity.ValidHex(asset.ID, sha256.Size) || path != "media/"+snapshotID(asset.ID)+"/asset.json" {
		return errInvalidSnapshot
	}
	base := strings.TrimSuffix(path, "asset.json")
	name := base + "original"
	switch asset.Kind {
	case raster.AssetKindAvatar:
		name = base + "avatar.png"
	case raster.AssetKindToken:
		if a.files[name] == nil && asset.RepresentationVersion == "legacy" {
			name = base + "token.png"
		}
	default:
		if !raster.IsSceneRasterKind(asset.Kind) {
			return errInvalidSnapshot
		}
	}
	if f := a.files[name]; f == nil || f.UncompressedSize64 == 0 {
		return errInvalidSnapshot
	}
	a.media[asset.ID] = asset
	a.payload[asset.ID] = a.files[name]
	delete(a.files, name)
	return nil
}

// Regenerate representations through the normal raster pipeline. Only typed
// media references change when a legacy image gets a new content ID.
func (a *snapshotReader) prepareMedia(s *Server, ss *Session, prepared map[string]bool) error {
	assets := map[string]raster.Asset{}
	ids := map[string]string{}
	for old, meta := range a.media {
		f := a.payload[old]
		r, err := f.Open()
		if err != nil {
			return err
		}
		asset, err := raster.PrepareSnapshotReader(a.ctx, s.root, r, meta.Kind, raster.UniversalMedia(meta))
		r.Close()
		if err != nil {
			return fmt.Errorf("prepare image: %w", err)
		}
		prepared[asset.ID] = true
		if strings.HasSuffix(f.Name, "/original") && identity.ValidHex(meta.SourceID, sha256.Size) && asset.SourceID != meta.SourceID {
			return errInvalidSnapshot
		}
		asset.Filename, asset.RetentionPolicy, asset.Provenance = meta.Filename, meta.RetentionPolicy, meta.Provenance
		ids[old] = asset.ID
		assets[asset.ID] = asset
	}
	remap := func(v string) string {
		if x := ids[v]; x != "" {
			return x
		}
		return v
	}
	for _, asset := range assets {
		if p := asset.Provenance; p != nil {
			p.SourceAssetID = remap(p.SourceAssetID)
		}
	}
	ss.Assets = assets
	for k, file := range ss.MediaLibrary.Files {
		file.AssetID = remap(file.AssetID)
		ss.MediaLibrary.Files[k] = file
	}
	for _, m := range []map[string]string{ss.ItemArtwork, ss.EffectArtwork, ss.Ruleset.Media} {
		for k, v := range m {
			m[k] = remap(v)
		}
	}
	for _, m := range ss.MemberMedia {
		for k, v := range m {
			if dest := remap(k); dest != k {
				delete(m, k)
				m[dest] = v
			}
		}
	}
	for k, v := range ss.Ruleset.Registry.Presets {
		v.AvatarAssetID = remap(v.AvatarAssetID)
		ss.Ruleset.Registry.Presets[k] = v
	}
	for k, v := range ss.CharacterInstances {
		if v.AvatarAssetID != nil {
			*v.AvatarAssetID = remap(*v.AvatarAssetID)
		}
		v.PortraitAssetID = remap(v.PortraitAssetID)
		ss.CharacterInstances[k] = v
	}
	for _, sc := range ss.Scenes {
		for k, v := range sc.Tokens {
			v.Asset = remap(v.Asset)
			sc.Tokens[k] = v
		}
		for k, e := range sc.Elements {
			e.AssetID = remap(e.AssetID)
			if i := e.Interaction; i != nil {
				i.Hover.ImageAssetID = remap(i.Hover.ImageAssetID)
				for name, r := range i.Reactions {
					r.Any.ImageAssetID = remap(r.Any.ImageAssetID)
					for key, m := range r.Outcomes {
						m.ImageAssetID = remap(m.ImageAssetID)
						r.Outcomes[key] = m
					}
					i.Reactions[name] = r
				}
			}
			sc.Elements[k] = e
		}
	}
	return nil
}

func (a *snapshotReader) restoreFog(ss *Session, stage *fogStore) ([]string, error) {
	var keys []string
	var tiles, details int
	for _, sc := range ss.Scenes {
		if sc.Fog == nil {
			continue
		}
		name := "fog/" + snapshotID(sc.Fog.ID) + ".jsonl"
		f := a.files[name]
		if f == nil {
			return nil, errInvalidSnapshot
		}
		delete(a.files, name)
		sc.Fog.ID = id()
		key := sc.Fog.ID
		m := fogManifest{*sc.Fog, ss.ID, map[string]bool{}}
		for floor := range sc.Floors {
			m.floors[floor] = true
		}
		d := &fogData{sheets: map[fogAudience]fogSheet{}}
		err := func() error {
			r, err := f.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			dec := json.NewDecoder(raster.NewContextReader(a.ctx, r))
			left := fogSceneDetailLimit
			for {
				var rec fogRecord
				err := dec.Decode(&rec)
				if err == io.EOF {
					return nil
				}
				if err != nil || !m.floors[rec.Floor] {
					return errInvalidSnapshot
				}
				tiles++
				details += len(rec.Tile.Detail)
				if tiles > fogCampaignLimit || details > fogCampaignDetailLimit || d.count >= fogSceneLimit {
					return errSnapshotLimit
				}
				if err := stage.addRecord(d, key, m, rec, &left); err != nil {
					return err
				}
			}
		}()
		if err != nil {
			return nil, err
		}
		if stage.dir != "" && d.count > 0 {
			if err := stage.write(key, d); err != nil {
				return nil, err
			}
			keys = append(keys, key)
		}
	}
	if len(a.files) != 0 {
		return nil, errInvalidSnapshot
	}
	return keys, nil
}

func (a *snapshotReader) initialize(ss *Session, gm string) error {
	ss.ID, ss.Invite = id(), id()
	ss.Members[gm] = &Member{ID: gm, Name: "GM", GM: true, Role: "gm"}
	ss.CampaignRevision = max(1, ss.CampaignRevision)
	ss.LibraryRevision = max(1, ss.LibraryRevision)
	ss.RegistryRevision = max(1, ss.RegistryRevision)
	ss.CharacterRevision = max(1, ss.CharacterRevision)
	if a.m.Mode != SnapshotArchive {
		ss.ActionRevision, ss.RollRevision = 0, 0
	}
	if a.m.Mode == SnapshotTemplate && len(ss.Ruleset.Characters) > 0 {
		reg, err := MergeDefinitionRegistries(sessionRegistries(ss))
		if err != nil {
			return err
		}
		ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, ss.Ruleset, reg)
		if err != nil {
			return err
		}
	}
	for _, sc := range ss.Scenes {
		for i := range sc.Preparations {
			sc.Preparations[i].Owner = gm
		}
		if m := sc.Maneuver; m != nil {
			m.Author = gm
			if m.Wait != nil && m.Wait.Responder != "" {
				m.Wait.Responder = gm
			}
		}
	}
	// A member can own only one pending prompt. With multiple owners retain
	// their attribution and warn the importer before disconnected prompts expire.
	for _, p := range ss.PendingActions {
		for depth := 0; p != nil; depth++ {
			if depth > maxActionCalls {
				return errInvalidSnapshot
			}
			p.CampaignID = ss.ID
			if len(ss.PendingActions) == 1 {
				p.OwnerID = gm
			}
			sc := ss.Scenes[p.SceneID]
			if sc == nil {
				return errInvalidSnapshot
			}
			if p.Deadline.IsZero() {
				p.Deadline = time.UnixMilli(sc.GameMS).Add(actionStepLifetime)
			}
			if p.Call == nil {
				break
			}
			p = p.Call.Child
		}
	}
	if err := validateRulesetMediaAssets(ss, ss.Ruleset); err != nil {
		return err
	}
	detached := &Server{sessions: map[string]*Session{ss.ID: ss}}
	_, err := detached.initializeSessions()
	if ss.battle != nil {
		ss.battle.Boundary = "Импорт кампании"
	}
	return err
}

// Called by the coordinator. Keep new grids invisible to reconciliation
// between installation and publication of the committed catalog.
func (s *Server) publishSnapshot(ss *Session, gm string, owner *playerAccount, stage *fogStore, keys []string, history map[string]json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[ss.ID] != nil {
		return errInvalidSnapshot
	}
	ss.Members[gm].Name = owner.Name
	if len(keys) > 0 {
		s.hub.fogInstall.Lock()
		defer s.hub.fogInstall.Unlock()
		target := fogStore{dir: filepath.Join(s.root, "fog")}
		if err := os.MkdirAll(target.dir, 0700); err != nil {
			return err
		}
		var installed []string
		defer func() {
			if s.sessions[ss.ID] == nil && !s.database.uncertain.Load() {
				for _, name := range installed {
					os.Remove(name)
				}
			}
		}()
		for _, key := range keys {
			if err := os.Link(stage.path(key), target.path(key)); err != nil {
				return err
			}
			installed = append(installed, target.path(key))
		}
	}
	dirty := s.dirty
	s.sessions[ss.ID] = ss
	owner.Members[ss.ID] = gm
	s.dirty = true
	err := s.persistLocked(campaignWrite{Global: true, Full: map[string]*Session{ss.ID: ss}, ImportHistory: map[string]map[string]json.RawMessage{ss.ID: history}})
	if err != nil {
		delete(s.sessions, ss.ID)
		delete(owner.Members, ss.ID)
		s.dirty = dirty
		return err
	}
	s.publishAccounts()
	s.sessions[ss.ID] = s.hub.register(ss).head.Load()
	return nil
}
