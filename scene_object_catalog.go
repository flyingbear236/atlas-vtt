package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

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
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, m := s.auth(r)
	if ss == nil || !memberIsGM(m) {
		fail(w, 403, "Нужны права ведущего")
		return
	}
	entries := []sceneObjectCatalogEntry{}
	for _, id := range sortedDefinitionIDs(ss.Ruleset.SceneObjects) {
		fields := ss.Ruleset.SceneObjects[id]
		p, err := decodeSceneObjectPresetData(id, fields)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		desc, _ := fields.values["description"].(string)
		assetID := ss.Ruleset.Media[p.Artwork]
		if !isSceneRasterKind(ss.Assets[assetID].Kind) {
			assetID = ""
		}
		entries = append(entries, sceneObjectCatalogEntry{id, p.Name, desc, assetID, objectActionIDs(p.Interaction)})
	}
	actions := sceneObjectActionOptions(ss.Ruleset)
	for i := range actions {
		actions[i].Outcomes = nil
	}
	reply(w, map[string]any{"entries": entries, "actions": actions})
}

func (s *Server) readSceneObjectPreset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.mu.Lock()
	defer s.mu.Unlock()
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
	assets := map[string]Asset{}
	if a, ok := ss.Assets[e.AssetID]; ok {
		assets[a.ID] = publicAsset(a)
	}
	reply(w, map[string]any{"element": e, "actions": sceneObjectActionOptions(ss.Ruleset), "assets": assets})
}

type sceneObjectPresetEdit struct {
	Name        string             `json:"name"`
	AssetID     string             `json:"assetId"`
	Interaction *ObjectInteraction `json:"interaction"`
}

func compileSceneObjectPresetEdit(r RulesetSnapshot, key string, req sceneObjectPresetEdit, asset Asset) (RulesetSnapshot, error) {
	if req.Interaction == nil || req.Interaction.Disabled || len(objectMediaIDs(req.Interaction)) != 0 {
		return RulesetSnapshot{}, fmt.Errorf("Пресет поддерживает текстовые реакции и формулы")
	}
	name := strings.TrimSpace(req.Name)
	if err := validateText("name", name, 120, false); err != nil {
		return RulesetSnapshot{}, err
	}
	fields := map[string]any{"name": name}
	if old := r.SceneObjects[key]; old != nil {
		fields = maps.Clone(old.values)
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
		if asset.ID != req.AssetID || !isCharacterArtworkAsset(asset) || !isSceneRasterKind(asset.Kind) {
			return RulesetSnapshot{}, fmt.Errorf("Выберите изображение из медиатеки")
		}
		artwork, _ := fields["artwork"].(string)
		if media[artwork] != asset.ID {
			artwork = ""
			for _, p := range sortedDefinitionIDs(media) {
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
	nextFields, err := newRulesetFields(fields)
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
		files[file] = strings.TrimRight(files[file], "\r\n") + "\n\n[scene_object." + key + "]\n" + nextFields.toml + "\n"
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
	s.mu.Lock()
	defer s.mu.Unlock()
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
	if err = s.saveLocked(); err != nil {
		ss.Ruleset, ss.Assets, ss.RegistryRevision, s.dirty = old, assets, rev, dirty
		fail(w, 500, "Ошибка сохранения пресета")
		return
	}
	s.publishRegistryChanged(ss)
	s.refreshCharacterWatches(ss, nil, true)
	reply(w, map[string]any{"id": key})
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
	if a.ID == "" || !isSceneRasterKind(a.Kind) {
		fail(w, 400, "У пресета нет изображения для сцены")
		return
	}
	if universalMedia(a) {
		if err := s.ensureUniversalPart(r.Context(), a, "scene"); err != nil {
			fail(w, 400, err.Error())
			return
		}
	}
	reply(w, publicAsset(a))
}
