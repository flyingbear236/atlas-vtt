package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// A field patch preserves untouched TOML values (including int64 values which
// cannot round-trip through a JavaScript number). Paths are definition-relative.
type mechanicFieldEdit struct {
	Path  []string `json:"path"`
	Value *string  `json:"value"` // nil removes the field
}

type mechanicDefinitionEdit struct {
	Kind   string              `json:"kind"`
	ID     string              `json:"id"`
	Fields []mechanicFieldEdit `json:"fields"`
}

type mechanicSaveRequest struct {
	ExpectedRevision uint64                   `json:"expectedRevision"`
	Definitions      []mechanicDefinitionEdit `json:"definitions"`
}

type mechanicFieldView struct {
	Path         []string             `json:"path"`
	Raw          string               `json:"raw"`
	Text         string               `json:"text"`
	Type         string               `json:"type"`
	ApplyEntries []mechanicApplyEntry `json:"applyEntries,omitempty"`
}

type mechanicApplyEntry struct {
	Path    string `json:"path"`
	Formula string `json:"formula"`
}

type mechanicChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func mechanicDefinition(s RulesetSnapshot, kind, id string) *defs.RulesetFields {
	switch kind {
	case "stat":
		return s.Registry.Stats[id].V04
	case "action":
		return s.Registry.Actions[id].V04
	case "effect":
		return s.Registry.Effects[id]
	}
	return nil
}

func mechanicFieldsView(fields map[string]any, prefix []string) ([]mechanicFieldView, error) {
	var out []mechanicFieldView
	for _, key := range defs.SortedIDs(fields) {
		path := append(append([]string(nil), prefix...), key)
		value := fields[key]
		raw, err := rulesource.ObjectTOMLValue(value)
		if err != nil {
			return nil, err
		}
		row := mechanicFieldView{Path: path, Raw: raw, Text: raw, Type: "toml"}
		switch v := value.(type) {
		case string:
			row.Text, row.Type = v, "string"
		case int64:
			row.Text, row.Type = strconv.FormatInt(v, 10), "integer"
		case float64:
			row.Type = "number"
		case bool:
			row.Type = "boolean"
		case map[string]any:
			row.Type = "table"
		}
		if key == "apply" {
			if tables, err := actionApplyTables(value); err == nil {
				for _, table := range tables {
					path, p := table["path"].(string)
					formula, f := table["formula"].(string)
					if p && f {
						row.ApplyEntries = append(row.ApplyEntries, mechanicApplyEntry{path, formula})
					}
				}
			}
		}
		out = append(out, row)
		if children, ok := value.(map[string]any); ok && len(path) < 8 {
			nested, err := mechanicFieldsView(children, path)
			if err != nil {
				return nil, err
			}
			out = append(out, nested...)
		}
	}
	return out, nil
}

func (s *Server) readMechanicEditor(w http.ResponseWriter, r *http.Request) {
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		kind, id := r.URL.Query().Get("kind"), r.URL.Query().Get("id")
		if kind == "resources" {
			registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
			if err != nil {
				fail(w, http.StatusConflict, err.Error())
				return
			}
			reply(w, resourceOverlayDefinitions(registry, ss.ResourceOverlays, true))
			return
		}
		if kind == "vision" {
			// Project only editable range sources. The client never parses TOML.
			stats := ss.Ruleset.Registry.Stats
			choices := make([]map[string]any, 0)
			for _, key := range defs.SortedIDs(stats) {
				d := stats[key]
				if d.V04 == nil || (d.Type != defs.StatTypeNumber && d.Type != defs.StatTypeInteger) {
					continue
				}
				values := d.V04.Values()
				if values["vision"] == "angle" {
					continue
				}
				unit, _ := values["vision_unit"].(string)
				if unit == "" {
					unit = "m"
				}
				choices = append(choices, map[string]any{"id": key, "name": d.Name, "type": d.Type, "default": d.Default, "active": values["vision"] == "range", "unit": unit})
			}
			reply(w, map[string]any{"stats": choices, "registryRevision": ss.RegistryRevision})
			return
		}
		fields := mechanicDefinition(ss.Ruleset, kind, id)
		if fields == nil {
			fail(w, http.StatusNotFound, "Определение не найдено в TOML рулсета")
			return
		}
		owner, err := definitionFileOwner(ss.Ruleset, kind, id)
		if err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		rows, err := mechanicFieldsView(fields.Values(), nil)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		result := map[string]any{"kind": kind, "id": id, "owner": owner, "registryRevision": ss.RegistryRevision, "fields": rows}
		// The catalog is only needed on the first opening, never on a scene update.
		if r.URL.Query().Get("catalog") != "0" {
			effects := make([]mechanicChoice, 0, len(ss.Ruleset.Registry.Effects))
			for _, eid := range defs.SortedIDs(ss.Ruleset.Registry.Effects) {
				name, _ := ss.Ruleset.Registry.Effects[eid].Values()["name"].(string)
				if name == "" {
					name = eid
				}
				effects = append(effects, mechanicChoice{"effect." + eid, name})
			}
			stats := make([]mechanicChoice, 0, len(ss.Ruleset.Registry.Stats))
			for _, sid := range defs.SortedIDs(ss.Ruleset.Registry.Stats) {
				stat := ss.Ruleset.Registry.Stats[sid]
				path := "target.stat." + sid
				if stat.IsResource() {
					path += ".current"
				} else if stat.Default != nil {
					path += ".base"
				} else {
					continue
				}
				stats = append(stats, mechanicChoice{path, stat.Name})
			}
			result["effects"], result["stats"] = effects, stats
		}
		reply(w, result)
	})
}

func patchMechanicField(fields map[string]any, path []string, value any) error {
	if len(path) == 0 || len(path) > 8 || len(path[0]) == 0 {
		return fmt.Errorf("invalid field path")
	}
	for _, key := range path {
		if key == "" || len(key) > 256 {
			return fmt.Errorf("invalid field path")
		}
	}
	key := path[0]
	if len(path) == 1 {
		if value == nil {
			delete(fields, key)
		} else {
			fields[key] = value
		}
		return nil
	}
	existing, exists := fields[key]
	child, ok := existing.(map[string]any)
	if exists && !ok {
		return fmt.Errorf("%s is not a table", key)
	}
	if !exists && value == nil {
		return nil
	}
	child = maps.Clone(child)
	if child == nil {
		child = map[string]any{}
	}
	if err := patchMechanicField(child, path[1:], value); err != nil {
		return err
	}
	if len(child) == 0 {
		delete(fields, key)
	} else {
		fields[key] = child
	}
	return nil
}

func editedMechanicFields(original *defs.RulesetFields, edits []mechanicFieldEdit) (*defs.RulesetFields, error) {
	fields := maps.Clone(original.Values())
	for _, edit := range edits {
		var value any
		if edit.Value != nil {
			var parsed map[string]any
			if err := toml.Unmarshal([]byte("v = "+*edit.Value), &parsed); err != nil {
				return nil, fmt.Errorf("%s: %w", strings.Join(edit.Path, "."), err)
			}
			var ok bool
			if value, ok = parsed["v"]; !ok || len(parsed) != 1 {
				return nil, fmt.Errorf("one TOML value expected")
			}
		}
		if err := patchMechanicField(fields, edit.Path, value); err != nil {
			return nil, err
		}
	}
	return defs.NewRulesetFields(fields)
}

// Reuse the parser-backed source index. Verify the entire file's definition
// graph afterwards: inline/shared declarations which cannot be safely edited
// are refused, never silently rewritten or removed.
func rewriteMechanicSource(name, source, kind, id string, next *defs.RulesetFields) (string, error) {
	doc, v04, err := rulesource.V04Source([]byte(source))
	if err != nil || !v04 || doc[kind][id] == nil {
		return "", fmt.Errorf("definition source unavailable: %s.%s", kind, id)
	}
	if rulesource.EqualRulesetFields(doc[kind][id], next) {
		return source, nil
	}
	index, err := indexRulesetDraftSource(name, source)
	if err != nil {
		return "", err
	}
	text, err := index.removeBlocks(map[string]bool{kind + "." + id: true})
	if err != nil {
		return "", err
	}
	text = strings.TrimRight(text, "\r\n") + "\n\n[" + kind + "." + id + "]\n" + next.TOML() + "\n"
	doc[kind][id] = next
	parsed, ok, err := rulesource.V04Source([]byte(text))
	if err != nil || !ok || !rulesource.EqualV04Documents(parsed, doc) {
		return "", fmt.Errorf("Не удалось безопасно изменить %s.%s. Используйте редактор исходного TOML", kind, id)
	}
	return text, nil
}

// The settings dialog may change only the two rule families it exposes.
// Validate decoded TOML values and the resulting role, including removals.
func validateStatSettingsEdit(stat defs.StatDefinition, edits []mechanicFieldEdit, next map[string]any) error {
	old := stat.V04.Values()
	for _, e := range edits {
		if len(e.Path) != 1 {
			return fmt.Errorf("Недопустимый путь настройки характеристики")
		}
		switch key := e.Path[0]; key {
		case "turn_cost_percent", "turn_cost_enabled":
			if !stat.Movement || old["turn_cost_percent"] == nil || e.Value == nil {
				return fmt.Errorf("Стоимость поворота должна быть задана в рулсете")
			}
		case "vision", "vision_unit", "default":
			if old["vision"] == "angle" || (stat.Type != defs.StatTypeNumber && stat.Type != defs.StatTypeInteger) || next["vision"] != nil && next["vision"] != "range" {
				return fmt.Errorf("Выберите числовую характеристику дальности")
			}
			if next["vision"] == nil && (old["vision"] != "range" || key == "default" || next["vision_unit"] != nil) {
				return fmt.Errorf("Характеристика не задаёт дальность зрения")
			}
			if key == "default" {
				if n, ok := turnCostPercent(next[key]); !ok || n > 100000 {
					return fmt.Errorf("Дальность должна быть от 0 до 100000")
				}
			}
		default:
			return fmt.Errorf("Недопустимое изменение характеристики")
		}
	}
	return nil
}

func compileMechanicEdits(ruleset RulesetSnapshot, edits []mechanicDefinitionEdit) (RulesetSnapshot, error) {
	if len(edits) == 0 || len(edits) > 16 {
		return RulesetSnapshot{}, fmt.Errorf("Укажите от 1 до 16 определений")
	}
	sources := make(map[string]string, len(ruleset.Files))
	for name, file := range ruleset.Files {
		sources[name] = file.Source
	}
	seen := map[string]bool{}
	for _, edit := range edits {
		key := edit.Kind + "." + edit.ID
		original := mechanicDefinition(ruleset, edit.Kind, edit.ID)
		if original == nil || seen[key] || len(edit.Fields) == 0 || len(edit.Fields) > 128 {
			return RulesetSnapshot{}, fmt.Errorf("Некорректное изменение %s", key)
		}
		seen[key] = true
		fields, err := editedMechanicFields(original, edit.Fields)
		if err != nil {
			return RulesetSnapshot{}, fmt.Errorf("%s: %w", key, err)
		}
		if edit.Kind == "stat" {
			if err := validateStatSettingsEdit(ruleset.Registry.Stats[edit.ID], edit.Fields, fields.Values()); err != nil {
				return RulesetSnapshot{}, err
			}
		}
		owner, err := definitionFileOwner(ruleset, edit.Kind, edit.ID)
		if err != nil {
			return RulesetSnapshot{}, err
		}
		sources[owner], err = rewriteMechanicSource(owner, sources[owner], edit.Kind, edit.ID, fields)
		if err != nil {
			return RulesetSnapshot{}, err
		}
	}
	return ruleset.compilePackage(rulesetPackage{Files: sources, Media: ruleset.Media})
}

func (s *Server) saveMechanicEditor(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var req mechanicSaveRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "Некорректный черновик механики")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		if s.stopping {
			fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
			return
		}
		if req.ExpectedRevision != ss.RegistryRevision {
			fail(w, http.StatusConflict, "Рулсет изменился. Откройте актуальный редактор и повторите изменения")
			return
		}
		if ss.CombatSceneID != "" {
			for _, edit := range req.Definitions {
				if edit.Kind == "stat" {
					fail(w, http.StatusConflict, "Параметры характеристик можно изменять только вне боя")
					return
				}
			}
		}
		next, err := compileMechanicEdits(ss.Ruleset, req.Definitions)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		// Existing area and timed-effect instances contain captured source values and
		// phase progress. Never reinterpret them silently after a mechanic edit.
		for _, c := range ss.CharacterInstances {
			for _, e := range c.TimedEffects {
				if !equalAreaEffectMechanics(ss.Ruleset.Registry.Effects[e.EffectID], next.Registry.Effects[e.EffectID]) {
					fail(w, http.StatusConflict, fmt.Sprintf("Сначала снимите активные экземпляры эффекта %s", e.EffectID))
					return
				}
			}
		}
		updates, err := prepareDefinitionCharacters(ss, next, emptyCampaignRegistry())
		if err == nil {
			var registry EffectiveRegistry
			registry, err = MergeDefinitionRegistries(DefinitionRegistries{Ruleset: next.Registry})
			if err == nil {
				err = validateCombatSettingsRegistry(next, ss.CombatSettings, registry)
			}
		}
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		// Same atomic storage and registry publication contract as the preset editor.
		oldRuleset, oldCharacters, oldAssets := ss.Ruleset, ss.CharacterInstances, cloneAssetRegistry(ss.Assets)
		oldRegistry, oldCharacter, oldDirty := ss.RegistryRevision, ss.CharacterRevision, s.dirty
		ss.Ruleset = next
		ss.CharacterInstances = maps.Clone(oldCharacters)
		for id, c := range updates {
			ss.CharacterInstances[id] = c
		}
		ss.RegistryRevision++
		ss.CharacterRevision++
		refreshAssetOrphans(ss, time.Now())
		s.dirty = true
		if err = s.saveCampaignLocked(ss); err != nil {
			ss.Ruleset, ss.CharacterInstances, ss.Assets = oldRuleset, oldCharacters, oldAssets
			ss.RegistryRevision, ss.CharacterRevision, s.dirty = oldRegistry, oldCharacter, oldDirty
			fail(w, http.StatusInternalServerError, "Ошибка сохранения рулсета: "+err.Error())
			return
		}
		// No clock reset: existing area and effect instances were not changed.
		for id := range updates {
			ss.trackTimedCharacter(id, time.Now())
		}
		s.publishRegistryChanged(ss)
		// Refresh existing area descriptions immediately after a definition save.
		for _, scene := range ss.Scenes {
			if len(scene.Areas) > 0 {
				s.publishAreaState(ss, scene)
			}
		}
		s.refreshCharacterWatches(ss, nil, true)
		reply(w, map[string]any{"registryRevision": ss.RegistryRevision})
	})
}
