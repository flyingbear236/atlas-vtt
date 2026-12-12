package main

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

func obstaclePresetProjection(rules RulesetSnapshot) map[string]ObstaclePreset {
	if rules.obstaclePlan == nil {
		return nil
	}
	return rules.obstaclePlan.values
}

// Categories are identifiers, not separately named definitions. Expose their
// actual IDs and the names of effects accepted by obstacle policies.
func obstacleEditorOptions(r RulesetSnapshot) map[string]map[string]string {
	actions, areas, effects := map[string]string{"default": "По умолчанию"}, map[string]string{}, map[string]string{}
	var scan func(any)
	scan = func(raw any) {
		switch v := raw.(type) {
		case map[string]any:
			if id, ok := v["spatial_category"].(string); ok && id != "" {
				actions[id] = id
			}
			if id, ok := v["category"].(string); ok && id != "" {
				areas[id] = id
			}
			for _, key := range []string{"area", "area_defaults", "modes", "steps"} {
				if x, ok := v[key]; ok {
					scan(x)
					if m, ok := x.(map[string]any); ok && (key == "modes" || key == "steps") {
						for _, item := range m {
							scan(item)
						}
					}
				}
			}
		case []any:
			for _, item := range v {
				scan(item)
			}
		}
	}
	for _, a := range r.Registry.Actions {
		if a.V04 != nil {
			scan(a.V04.values)
		}
	}
	for id, e := range r.Registry.Effects {
		if e == nil {
			continue
		}
		scan(e.values)
		if e.values["kind"] == "periodic" || e.values["scope"] == "source" {
			continue
		}
		name, _ := e.values["name"].(string)
		if name == "" {
			name = id
		}
		effects[id] = name
	}
	for _, p := range obstaclePresetProjection(r) {
		if p.Properties.Actions != nil {
			for id := range *p.Properties.Actions {
				if _, ok := actions[id]; !ok {
					actions[id] = id
				}
			}
		}
		if p.Properties.Areas != nil {
			for id := range *p.Properties.Areas {
				areas[id] = id
			}
		}
	}
	return map[string]map[string]string{"actions": actions, "areas": areas, "effects": effects}
}

func (s *Server) saveObstaclePreset(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID       string         `json:"id"`
		Revision *uint64        `json:"registryRevision"`
		Preset   ObstaclePreset `json:"preset"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxGeometryCommandBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(&request); err != nil || d.Decode(new(any)) != io.EOF || request.Revision == nil {
		fail(w, http.StatusBadRequest, "Некорректный пресет препятствия")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, member := s.auth(r)
	if ss == nil || !memberIsGM(member) {
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return
	}
	if s.stopping {
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return
	}
	if *request.Revision != ss.RegistryRevision {
		fail(w, http.StatusConflict, "Рулсет уже изменён. Откройте пресет заново")
		return
	}
	key := request.ID
	if key == "" {
		key = "obstacle_" + id()
	} else if ss.Ruleset.ObstaclePresets[key] == nil {
		fail(w, http.StatusNotFound, "Пресет не найден")
		return
	}
	next, err := compileObstaclePresetEdit(ss.Ruleset, key, request.Preset)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	old, oldRevision, oldDirty := ss.Ruleset, ss.RegistryRevision, s.dirty
	oldCharacterRevision := ss.CharacterRevision
	ss.Ruleset = next
	ss.RegistryRevision++
	s.dirty = true
	clock := effectClockBatch{ss: ss, clockTime: time.Now()}
	restore := func() {
		clock.rollback()
		ss.Ruleset, ss.RegistryRevision, ss.CharacterRevision, s.dirty = old, oldRevision, oldCharacterRevision, oldDirty
	}
	for _, scene := range ss.Scenes {
		if !ss.sceneHasAreaModifiers(scene) {
			continue
		}
		if err := clock.reconcileAreaModifiers(true); err != nil {
			restore()
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		break
	}
	if len(clock.changed) > 0 {
		ss.CharacterRevision++
	}
	if err := s.saveLocked(); err != nil {
		restore()
		fail(w, http.StatusInternalServerError, "Не удалось сохранить пресет")
		return
	}
	if clock.hasChanges() {
		clock.publish(s, clock.clockTime)
	}
	s.publishRegistryChanged(ss)
	s.refreshCharacterWatches(ss, nil, true)
	reply(w, map[string]any{"id": key, "preset": next.obstaclePlan.values[key], "registryRevision": ss.RegistryRevision})
}
