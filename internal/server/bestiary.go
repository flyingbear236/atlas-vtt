package server

import (
	"errors"
	"net/http"
	"sort"
)

// A catalogue entry is deliberately independent of the character projection:
// no inventory, stat evaluation or actions are serialized here.
type bestiaryEntry struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Folder         string   `json:"folder,omitempty"`
	Preset         bool     `json:"preset,omitempty"`
	Persistent     bool     `json:"persistent,omitempty"`
	TokenID        string   `json:"tokenId,omitempty"`
	OwnerIDs       []string `json:"ownerIds,omitempty"`
	AvatarAssetID  string   `json:"avatarAssetId,omitempty"`
	ArtworkAssetID string   `json:"artworkAssetId,omitempty"`
}

func bestiaryEntries(session *Session, sceneID string, registry EffectiveRegistry) []bestiaryEntry {
	entries := make([]bestiaryEntry, 0, len(registry.Presets)+len(session.CharacterInstances))
	for _, preset := range registry.Presets {
		asset := resolvePresetArtwork(&preset, session.Ruleset, session.Assets).AssetID
		entries = append(entries, bestiaryEntry{ID: preset.ID, Name: preset.Name, Preset: true, Folder: session.Bestiary.path("p:"+preset.ID, preset), AvatarAssetID: asset, ArtworkAssetID: asset})
	}
	for _, c := range session.CharacterInstances {
		entry := bestiaryEntry{ID: c.ID, Name: c.Name, Persistent: c.Persistent, Folder: session.Bestiary.Items["c:"+c.ID].Path}
		owners := map[string]bool{}
		refs := session.characterReferences[c.ID]
		for ref := range refs {
			scene := session.Scenes[ref.SceneID]
			if scene == nil {
				continue
			}
			token, exists := scene.Tokens[ref.TokenID]
			if !exists {
				continue
			}
			if ref.SceneID == sceneID && (entry.TokenID == "" || token.ID < entry.TokenID) {
				entry.TokenID = token.ID
			}
			for _, owner := range token.OwnerIDs {
				owners[owner] = true
			}
		}
		if len(refs) == 0 {
			for _, owner := range c.UnplacedOwnerIDs {
				owners[owner] = true
			}
		}
		for owner := range owners {
			if m := session.Members[owner]; m != nil && !m.Revoked && !memberIsGM(m) {
				entry.OwnerIDs = append(entry.OwnerIDs, owner)
			}
		}
		if entry.TokenID == "" && !entry.Persistent && len(entry.OwnerIDs) == 0 {
			continue
		}
		sort.Strings(entry.OwnerIDs)
		entry.AvatarAssetID = effectiveCharacterAvatar(session, c, registry)
		entry.ArtworkAssetID = characterPortraitAsset(session, c)
		if entry.ArtworkAssetID == "" {
			entry.ArtworkAssetID = entry.AvatarAssetID
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Preset != entries[j].Preset {
			return !entries[i].Preset
		}
		return entries[i].ID < entries[j].ID
	})
	return entries
}

func (s *Server) readBestiary(w http.ResponseWriter, session *Session, sceneID string) {
	if session.Scenes[sceneID] == nil {
		fail(w, http.StatusBadRequest, "Сцена не найдена")
		return
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		fail(w, http.StatusInternalServerError, "Registry повреждён")
		return
	}
	reply(w, map[string]any{"entries": bestiaryEntries(session, sceneID, registry), "directories": session.Bestiary.directories(), "revision": session.Bestiary.Revision, "registry": session.RegistryRevision})
}

// Invalidate only on catalogue metadata changes; resource ticks and movement
// must not cause a full catalogue read.
func (s *Server) publishBestiaryChanged(session *Session) {
	for p := range s.peers {
		if p.session == session.ID && memberIsGM(p.member) && !p.playerPreview {
			s.send(p, map[string]string{"type": "bestiaryChanged"})
		}
	}
}

func bestiaryCharacterMetadataChanged(m *characterMutation) bool {
	for id, before := range m.instances {
		after, ok := m.session.CharacterInstances[id]
		if before.existed != ok || before.instance.Name != after.Name || before.instance.Persistent != after.Persistent || before.instance.PresetID != after.PresetID || before.instance.ArtworkPath != after.ArtworkPath || before.instance.PortraitAssetID != after.PortraitAssetID || before.instance.PortraitPath != after.PortraitPath {
			return true
		}
		a, b := before.instance.AvatarAssetID, after.AvatarAssetID
		if (a == nil) != (b == nil) || a != nil && b != nil && *a != *b {
			return true
		}
	}
	return m.token != nil
}

// Reset only the requested configuration block. Runtime state and identity
// are retained; the caller preserves current resources and validates the result.
func resetCharacterInheritance(c CharacterInstance, registry EffectiveRegistry, block string) (CharacterInstance, error) {
	if _, ok := registry.Presets[c.PresetID]; c.PresetID == "" || !ok {
		return c, errors.New("character has no available preset")
	}
	switch block {
	case "mechanics", "inventory", "effects", "fields", "all":
	default:
		return c, errors.New("unknown inheritance block")
	}
	if block == "mechanics" || block == "all" {
		c.Materialized = nil
		c.StatFieldOverrides = nil
	}
	if block == "inventory" || block == "all" {
		c.Inventory = nil
		c.InheritInventory = true
	}
	if block == "effects" || block == "all" {
		c.EffectIDs = nil
		c.InheritEffects = true
	}
	if block == "fields" || block == "all" {
		c.V04 = nil
		c.InheritFields = true
	}
	return c, nil
}
