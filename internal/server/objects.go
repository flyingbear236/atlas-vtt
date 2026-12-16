package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/raster"
	"planar/internal/rulesource"
)

type catalogItemChoice struct {
	PrimaryTag     string   `json:"primaryTag,omitempty"`
	ArtworkAssetID string   `json:"artworkAssetId,omitempty"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Application    []string `json:"application,omitempty"`
}

type catalogObjectEntry struct {
	PrimaryTag     string                  `json:"primaryTag,omitempty"`
	ID             string                  `json:"id"`
	Name           string                  `json:"name"`
	Description    string                  `json:"description,omitempty"`
	Actions        []string                `json:"actions,omitempty"`
	Effects        []string                `json:"effects,omitempty"`
	Properties     []catalogObjectProperty `json:"properties,omitempty"`
	ArtworkAssetID string                  `json:"artworkAssetId,omitempty"`
}

type catalogObjectProperty struct {
	inventorySheetField
	Editable bool `json:"editable,omitempty"`
}

type objectCatalog struct {
	Objects []catalogObjectEntry `json:"objects"`
	Actions []catalogItemChoice  `json:"actions"`
	Effects []catalogItemChoice  `json:"effects"`
}

func objectCatalogForEditor(registry EffectiveRegistry, artwork, effectArtwork map[string]string) objectCatalog {
	catalog := objectCatalog{Objects: []catalogObjectEntry{}, Actions: []catalogItemChoice{}, Effects: []catalogItemChoice{}}
	for _, id := range defs.SortedIDs(registry.Actions) {
		def := registry.Actions[id]
		if def.V04 != nil {
			catalog.Actions = append(catalog.Actions, catalogItemChoice{ID: id, Name: def.Name})
		}
	}
	for _, id := range defs.SortedIDs(registry.Effects) {
		def := registry.Effects[id]
		name, _ := def.Values()["name"].(string)
		if name == "" {
			name = id
		}
		modes, _ := rulesource.Strings(def.Values()["application"], "application", false)
		catalog.Effects = append(catalog.Effects, catalogItemChoice{ID: id, Name: name, Application: modes, PrimaryTag: primaryTag(def), ArtworkAssetID: effectArtwork[id]})
	}
	for _, id := range defs.SortedIDs(registry.Objects) {
		def := registry.Objects[id]
		name, _ := def.Values()["name"].(string)
		if name == "" {
			name = id
		}
		desc, _ := def.Values()["description"].(string)
		entry := catalogObjectEntry{ID: id, Name: name, Description: desc, ArtworkAssetID: artwork[id], PrimaryTag: primaryTag(def)}
		if registry.mechanics != nil {
			entry.Actions = append([]string(nil), registry.mechanics.objects[id].actions...)
			entry.Effects = append([]string(nil), registry.mechanics.objects[id].effects...)
		}
		for _, key := range defs.SortedIDs(def.Values()) {
			switch key {
			case "name", "description", "tags", "primary_tag", "actions", "effects", "resource_fields":
				continue
			}
			value := def.Values()[key]
			entry.Properties = append(entry.Properties, catalogObjectProperty{
				inventorySheetField: inventorySheetField{Path: []string{key}, Value: fmt.Sprint(value)},
				Editable:            rulesource.EditableObjectProperty(key, value),
			})
		}
		catalog.Objects = append(catalog.Objects, entry)
	}
	return catalog
}

type sceneObjectActionOption struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	Outcomes []objectOutcomeOption `json:"outcomes,omitempty"`
}

func sceneObjectActionOptions(r RulesetSnapshot) []sceneObjectActionOption {
	out := []sceneObjectActionOption{}
	for id, plan := range r.actionPlans {
		if plan.selector != "select(object)" || plan.callOnly {
			continue
		}
		name := r.Registry.Actions[id].Name
		if name == "" {
			name = id
		}
		out = append(out, sceneObjectActionOption{id, name, plan.objectOutcomeOptions()})
	}
	slices.SortFunc(out, func(a, b sceneObjectActionOption) int {
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Only the list of configured action IDs is public. Conditions, attributes,
// text and media stay server-side until an authorized reaction is resolved.
func objectActionIDs(i *ObjectInteraction) []string {
	if i == nil || i.Disabled {
		return nil
	}
	var ids []string
	for id, r := range i.Reactions {
		configured := nonemptyObjectMessage(r.Any) || len(r.Conditions) > 0
		for _, m := range r.Outcomes {
			if nonemptyObjectMessage(m) {
				configured = true
				break
			}
		}
		if configured {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

type sceneObjectCatalogEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	AssetID     string   `json:"assetId,omitempty"`
	ActionIDs   []string `json:"actionIds,omitempty"`
}

func (s *Server) readSceneObjectPresets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		entries := []sceneObjectCatalogEntry{}
		for _, id := range defs.SortedIDs(ss.Ruleset.SceneObjects) {
			fields := ss.Ruleset.SceneObjects[id]
			p, err := decodeSceneObjectPresetData(id, fields)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			desc, _ := fields.Values()["description"].(string)
			assetID := ss.Ruleset.Media[p.Artwork]
			if !raster.IsSceneRasterKind(ss.Assets[assetID].Kind) {
				assetID = ""
			}
			entries = append(entries, sceneObjectCatalogEntry{id, p.Name, desc, assetID, objectActionIDs(p.Interaction)})
		}
		actions := sceneObjectActionOptions(ss.Ruleset)
		for i := range actions {
			actions[i].Outcomes = nil
		}
		reply(w, map[string]any{"entries": entries, "actions": actions})
	})
}

func (s *Server) readSceneObjectPreset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		key := r.URL.Query().Get("id")
		e := SceneElement{ID: key, Name: "Новый объект", Interaction: &ObjectInteraction{}}
		if key != "" {
			p, err := ss.Ruleset.decodeSceneObjectPreset(key, ss.Ruleset.SceneObjects[key])
			if err != nil {
				fail(w, 404, err.Error())
				return
			}
			e.Name, e.AssetID, e.Interaction = p.Name, ss.Ruleset.Media[p.Artwork], p.Interaction
		}
		assets := map[string]raster.Asset{}
		if a, ok := ss.Assets[e.AssetID]; ok {
			assets[a.ID] = raster.PublicAsset(a)
		}
		reply(w, map[string]any{"element": e, "actions": sceneObjectActionOptions(ss.Ruleset), "assets": assets})
	})
}

type sceneObjectPresetEdit struct {
	Name        string             `json:"name"`
	AssetID     string             `json:"assetId"`
	Interaction *ObjectInteraction `json:"interaction"`
}

func compileSceneObjectPresetEdit(r RulesetSnapshot, key string, req sceneObjectPresetEdit, asset raster.Asset) (RulesetSnapshot, error) {
	if req.Interaction == nil || req.Interaction.Disabled || len(objectMediaIDs(req.Interaction)) != 0 {
		return RulesetSnapshot{}, fmt.Errorf("Пресет поддерживает текстовые реакции и формулы")
	}
	name := strings.TrimSpace(req.Name)
	if err := defs.ValidateText("name", name, 120, false); err != nil {
		return RulesetSnapshot{}, err
	}
	fields := map[string]any{"name": name}
	if old := r.SceneObjects[key]; old != nil {
		fields = maps.Clone(old.Values())
		fields["name"] = name
	}
	for _, k := range []string{"attributes", "hover", "reactions"} {
		delete(fields, k)
	}
	raw, err := json.Marshal(req.Interaction)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	var interaction map[string]any
	if err = json.Unmarshal(raw, &interaction); err != nil {
		return RulesetSnapshot{}, err
	}
	for _, k := range []string{"attributes", "hover", "reactions"} {
		if v, ok := interaction[k]; ok {
			fields[k] = v
		}
	}
	media := maps.Clone(r.Media)
	if media == nil {
		media = map[string]string{}
	}
	if req.AssetID != "" {
		if asset.ID != req.AssetID || !raster.IsCharacterArtworkAsset(asset) || !raster.IsSceneRasterKind(asset.Kind) {
			return RulesetSnapshot{}, fmt.Errorf("Выберите изображение из медиатеки")
		}
		artwork, _ := fields["artwork"].(string)
		if media[artwork] != asset.ID {
			artwork = ""
			for _, p := range defs.SortedIDs(media) {
				if media[p] == asset.ID {
					artwork = p
					break
				}
			}
			if artwork == "" {
				artwork = suggestMediaPath(asset.Filename, media)
				media[artwork] = asset.ID
			}
		}
		fields["artwork"] = artwork
	} else if artwork, _ := fields["artwork"].(string); media[artwork] != "" {
		delete(fields, "artwork")
	}
	nextFields, err := defs.NewRulesetFields(fields)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	files := make(map[string]string, len(r.Files)+1)
	for n, f := range r.Files {
		files[n] = f.Source
	}
	if r.SceneObjects[key] != nil {
		owner, err := definitionFileOwner(r, "scene_object", key)
		if err != nil {
			return RulesetSnapshot{}, err
		}
		files[owner], err = rewriteMechanicSource(owner, files[owner], "scene_object", key, nextFields)
		if err != nil {
			return RulesetSnapshot{}, err
		}
	} else {
		const file = "scene-object-presets.toml"
		files[file] = strings.TrimRight(files[file], "\r\n") + "\n\n[scene_object." + key + "]\n" + nextFields.TOML() + "\n"
	}
	return compileRulesetPackage(rulesetPackage{Files: files, Media: media})
}

func (s *Server) saveSceneObjectPreset(w http.ResponseWriter, r *http.Request) {
	var req sceneObjectPresetEdit
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "Некорректный пресет")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		if s.stopping {
			fail(w, 503, "Сервер останавливается")
			return
		}
		key := r.URL.Query().Get("id")
		if key == "" {
			key = "object_" + id()
		} else if ss.Ruleset.SceneObjects[key] == nil {
			fail(w, 404, "Пресет не найден")
			return
		}
		next, err := compileSceneObjectPresetEdit(ss.Ruleset, key, req, ss.Assets[req.AssetID])
		if err == nil {
			err = validateRulesetMediaAssets(ss, next)
		}
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		old, assets, rev, dirty := ss.Ruleset, cloneAssetRegistry(ss.Assets), ss.RegistryRevision, s.dirty
		ss.Ruleset = next
		ss.RegistryRevision++
		refreshAssetOrphans(ss, time.Now())
		s.dirty = true
		if err = s.saveCampaignLocked(ss); err != nil {
			ss.Ruleset, ss.Assets, ss.RegistryRevision, s.dirty = old, assets, rev, dirty
			fail(w, 500, "Ошибка сохранения пресета")
			return
		}
		s.publishRegistryChanged(ss)
		s.refreshCharacterWatches(ss, nil, true)
		reply(w, map[string]any{"id": key})
	})
}

// Imported artwork may not have a scene representation yet. Do expensive
// media preparation outside the session lock, then the reliable create
// command checks the current preset and asset again.
func (s *Server) prepareSceneObjectPreset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ss, m := s.auth(r)
	if ss == nil || !memberIsGM(m) {
		s.mu.Unlock()
		fail(w, 403, "Нужны права ведущего")
		return
	}
	key := r.URL.Query().Get("id")
	p, err := ss.Ruleset.decodeSceneObjectPreset(key, ss.Ruleset.SceneObjects[key])
	if err != nil {
		s.mu.Unlock()
		fail(w, 404, err.Error())
		return
	}
	a := ss.Assets[ss.Ruleset.Media[p.Artwork]]
	s.mu.Unlock()
	if a.ID == "" || !raster.IsSceneRasterKind(a.Kind) {
		fail(w, 400, "У пресета нет изображения для сцены")
		return
	}
	if raster.UniversalMedia(a) {
		if err := s.ensureUniversalPart(r.Context(), a, "scene"); err != nil {
			fail(w, 400, err.Error())
			return
		}
	}
	reply(w, raster.PublicAsset(a))
}

// A scene-object preset is a source-owned prototype, separate from inventory
// objects and character templates. A placement must copy it, never inherit it.
type sceneObjectPreset struct {
	Name, Artwork string
	Interaction   *ObjectInteraction
}

func decodeSceneObjectPresetData(id string, fields *defs.RulesetFields) (sceneObjectPreset, error) {
	var p sceneObjectPreset
	if fields == nil {
		return p, fmt.Errorf("unknown scene object preset %q", id)
	}
	f := fields.Values()
	if err := defs.CheckStepFields(f, "name description artwork attributes hover reactions"); err != nil {
		return p, err
	}
	var err error
	p.Name, err = rulesource.String(f, "name", true)
	if err != nil {
		return p, err
	}
	if err = defs.ValidateText("name", p.Name, 120, false); err != nil {
		return p, err
	}
	p.Artwork, err = rulesource.String(f, "artwork", false)
	if err != nil {
		return p, err
	}
	if p.Artwork != "" {
		if err = validateRulesetMediaPath(p.Artwork); err != nil {
			return p, err
		}
	}
	// Decode the independent interaction payload on each placement. The source
	// map is immutable, and no live object stores the preset ID or aliases it.
	raw := map[string]any{}
	for _, key := range []string{"attributes", "hover", "reactions"} {
		if v, ok := f[key]; ok {
			raw[key] = v
		}
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return p, err
	}
	p.Interaction = &ObjectInteraction{}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(p.Interaction); err != nil {
		return p, err
	}
	// Presets store textual reactions. Scene media IDs are campaign-local; the
	// future placement UI resolves the artwork path and assigns the actual asset.
	if len(objectMediaIDs(p.Interaction)) != 0 {
		return p, fmt.Errorf("scene object preset reactions cannot contain campaign-local image asset IDs")
	}
	return p, nil
}

func (s RulesetSnapshot) decodeSceneObjectPreset(id string, fields *defs.RulesetFields) (sceneObjectPreset, error) {
	p, err := decodeSceneObjectPresetData(id, fields)
	if err != nil {
		return p, err
	}
	if err = validateObjectInteraction(&Session{Ruleset: s}, p.Interaction); err != nil {
		return p, err
	}

	if s.actionPlans != nil {
		for action, reaction := range p.Interaction.Reactions {
			plan, ok := s.actionPlans[action]
			if !ok || plan.selector != "select(object)" {
				return p, fmt.Errorf("unknown scene-object action %q", action)
			}
			options := map[string]bool{}
			for _, o := range plan.objectOutcomeOptions() {
				options[outcomeKey(o.StepID, o.ID)] = true
			}
			for key := range reaction.Outcomes {
				if !options[key] {
					return p, fmt.Errorf("unknown scene-object outcome %q for %q", key, action)
				}
			}
		}
	}
	return p, nil
}

// instantiateSceneObjectPreset populates a newly allocated scene element. The
// caller owns geometry, layer, identity and the final raster asset selection.
// This helper intentionally performs no placement or persistence side effects.
func (s RulesetSnapshot) instantiateSceneObjectPreset(id string, e SceneElement) (SceneElement, error) {
	p, err := s.decodeSceneObjectPreset(id, s.SceneObjects[id])
	if err != nil {
		return e, err
	}
	if e.AssetID == "" && p.Artwork != "" {
		e.AssetID = s.Media[p.Artwork]
	}
	e.Name = p.Name
	e.Interaction = p.Interaction
	return e, nil
}
