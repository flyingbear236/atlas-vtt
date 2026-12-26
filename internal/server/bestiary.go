package server

import (
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
)

// A catalogue entry is deliberately independent of the character projection:
// no inventory, stat evaluation or actions are serialized here.
type bestiaryToken struct {
	ID    string `json:"id"`
	Floor string `json:"floor"`
}
type bestiaryEntry struct {
	PresetName     string            `json:"presetName,omitempty"`
	BrushName      string            `json:"brushName,omitempty"`
	Tags           map[string]string `json:"tags,omitempty"`
	Appearance     *appearanceRecord `json:"appearance,omitempty"`
	Tokens         []bestiaryToken   `json:"tokens,omitempty"`
	References     int               `json:"references,omitempty"`
	Mode           string            `json:"mode"`
	Key            string            `json:"key"`
	Source         string            `json:"source,omitempty"`
	SourceName     string            `json:"sourceName,omitempty"`
	Individual     uint8             `json:"individual,omitempty"`
	Description    string            `json:"description,omitempty"`
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Folder         string            `json:"folder,omitempty"`
	Preset         bool              `json:"preset,omitempty"`
	Persistent     bool              `json:"persistent,omitempty"`
	TokenID        string            `json:"tokenId,omitempty"`
	OwnerIDs       []string          `json:"ownerIds,omitempty"`
	AvatarAssetID  string            `json:"avatarAssetId,omitempty"`
	ArtworkAssetID string            `json:"artworkAssetId,omitempty"`
}

func bestiaryEntries(session *Session, sceneID string, registry EffectiveRegistry) []bestiaryEntry {
	entries := make([]bestiaryEntry, 0, len(registry.Presets)+len(session.CharacterInstances))
	roots := session.collectionRoots()
	for _, preset := range registry.Presets {
		if roots[preset.ID] != "" || session.Bestiary.Hidden[preset.ID] || preset.brushOnly() {
			continue
		}
		asset := resolvePresetArtwork(&preset, session.Ruleset, session.Assets).AssetID
		artwork := ""
		if preset.Artwork != "" {
			artwork = asset
		}
		entries = append(entries, bestiaryEntry{ID: preset.ID, Name: preset.Name, Key: "p:" + preset.ID, Mode: "copy", Description: characterDescription(CharacterInstance{V04: preset.V04}), Preset: true, Folder: session.Bestiary.path("p:"+preset.ID, preset), AvatarAssetID: asset, ArtworkAssetID: artwork, Appearance: registry.previewAppearance(&preset)})
	}
	// Cache ancestry during this catalogue read, including missing sources.
	folders := map[string]string{}
	folderFor := func(c CharacterInstance) string {
		var chain []string
		path := ""
		for c.ID != "" {
			if cached, ok := folders[c.ID]; ok {
				path = cached
				break
			}
			folders[c.ID] = ""
			chain = append(chain, c.ID)
			if c.CollectionRoot {
				path = session.Bestiary.path(c.collectionKey(), registry.Presets[c.PresetID])
				break
			}
			if c.Persistent {
				path = session.Bestiary.Items[c.collectionKey()].Path
				break
			}
			if c.CopySource == "" {
				if c.PresetID != "" {
					path = session.Bestiary.path("p:"+c.PresetID, registry.Presets[c.PresetID])
				}
				break
			}
			c = session.CharacterInstances[c.CopySource]
		}
		for _, id := range chain {
			folders[id] = path
		}
		return path
	}
	for _, c := range session.CharacterInstances {
		entry := bestiaryEntry{ID: c.ID, Name: c.Name, Persistent: c.Persistent, Key: c.collectionKey(), Source: c.sourceKey(), Individual: c.individualBlocks(), Mode: c.PlacementMode}
		switch {
		case !c.Persistent:
			entry.Mode = "copy"
		case entry.Mode == "":
			entry.Mode = "copy"
		}
		entry.OwnerIDs = session.collectionOwners(c)
		refs := session.characterReferences[c.ID]
		entry.References = len(refs)
		for ref := range refs {
			if ref.SceneID == sceneID && session.Scenes[sceneID] != nil {
				if t, ok := session.Scenes[sceneID].Tokens[ref.TokenID]; ok {
					entry.Tokens = append(entry.Tokens, bestiaryToken{t.ID, t.FloorID})
					if entry.TokenID == "" || t.ID < entry.TokenID {
						entry.TokenID = t.ID
					}
				}
			}
		}
		if entry.TokenID == "" && !entry.Persistent && len(entry.OwnerIDs) == 0 {
			continue
		}
		if c.CopySource != "" {
			entry.Source = ""
			if src, ok := session.CharacterInstances[c.CopySource]; ok {
				entry.Source = src.collectionKey()
				if !src.Persistent && len(src.UnplacedOwnerIDs) == 0 {
					entry.SourceName = src.Name
				}
			}
		}
		entry.Folder = folderFor(c)
		if preset := registry.Presets[c.PresetID]; !preset.brushOnly() {
			entry.PresetName = preset.Name
		}
		entry.BrushName = c.BrushName
		if c.Generation != nil {
			entry.Tags = c.Generation.Tags
		}
		entry.Description = characterDescription(effectiveCharacterConfig(c, registry))
		entry.AvatarAssetID = effectiveCharacterAvatar(session, c, registry)
		entry.Appearance = displayedAppearance(c, entry.AvatarAssetID)
		entry.ArtworkAssetID = characterPortraitAsset(session, c)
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

func (s *Server) readBestiary(w http.ResponseWriter, session *Session, request *http.Request) {
	query := request.URL.Query()
	sceneID := query.Get("scene")
	if session.Scenes[sceneID] == nil {
		fail(w, http.StatusBadRequest, "Сцена не найдена")
		return
	}
	if characterID := query.Get("ownership"); characterID != "" {
		if session.CharacterInstances[characterID].ID == "" {
			fail(w, http.StatusNotFound, "Персонаж недоступен")
			return
		}
		type placement struct {
			SceneID  string   `json:"sceneId"`
			TokenID  string   `json:"tokenId"`
			OwnerIDs []string `json:"ownerIds,omitempty"`
		}
		placements := make([]placement, 0, len(session.characterReferences[characterID]))
		for ref := range session.characterReferences[characterID] {
			if scene := session.Scenes[ref.SceneID]; scene != nil {
				if token, ok := scene.Tokens[ref.TokenID]; ok {
					placements = append(placements, placement{scene.ID, token.ID, token.OwnerIDs})
				}
			}
		}
		reply(w, map[string]any{"placements": placements})
		return
	}
	if key := query.Get("impact"); key != "" {
		mask, err := strconv.ParseUint(query.Get("mask"), 10, 8)
		if err != nil || mask == 0 || mask > uint64(allCharacterBlocks) || len(key) < 3 {
			fail(w, 400, "Некорректный блок")
			return
		}
		var src CharacterInstance
		switch key[:2] {
		case "c:":
			src = session.CharacterInstances[key[2:]]
			if src.ID == "" {
				fail(w, 404, "Персонаж недоступен")
				return
			}
		case "p:":
			src = CharacterInstance{CollectionRoot: true, PresetID: key[2:]}
			if id := session.collectionRoots()[src.PresetID]; id != "" {
				src = session.CharacterInstances[id]
			}
		default:
			fail(w, 400, "Неизвестный персонаж")
			return
		}
		impact, err := session.walkCollection(src, uint8(mask), nil)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, impact)
		return
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		fail(w, http.StatusInternalServerError, "Registry повреждён")
		return
	}
	brushes := make([]any, 0, len(session.Brushes))
	for id, b := range session.Brushes {
		names := make([]string, 0, len(b.Recipe.Entries))
		seen := map[string]bool{}
		for _, row := range b.Recipe.Entries {
			name := row.Part
			if p := registry.Presets[row.PresetID]; name == "" && !p.brushOnly() {
				name = p.Name
			}
			if name != "" && !seen[name] {
				names = append(names, name)
				seen[name] = true
			}
		}
		brushes = append(brushes, map[string]any{"id": id, "name": b.Name, "revision": b.Revision, "maximum": b.Recipe.maximum(), "templates": names, "folder": session.Bestiary.Items["b:"+id].Path})
	}
	reply(w, map[string]any{"entries": bestiaryEntries(session, sceneID, registry), "brushes": brushes, "directories": session.Bestiary.directories(), "revision": session.Bestiary.Revision, "registry": session.RegistryRevision})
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
		prev := before.instance
		if before.existed != ok || prev.PlacementMode != after.PlacementMode || prev.CopySource != after.CopySource ||
			prev.individualBlocks() != after.individualBlocks() || prev.Name != after.Name || prev.Persistent != after.Persistent ||
			prev.PresetID != after.PresetID || prev.ArtworkPath != after.ArtworkPath || prev.PortraitAssetID != after.PortraitAssetID ||
			prev.PortraitPath != after.PortraitPath || !slices.Equal(prev.UnplacedOwnerIDs, after.UnplacedOwnerIDs) ||
			characterDescription(prev) != characterDescription(after) {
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
