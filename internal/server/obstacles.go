package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/rulesource"
)

func obstaclePresetProjection(rules RulesetSnapshot) map[string]board.ObstaclePreset {
	if rules.obstaclePlan == nil {
		return nil
	}
	return rules.obstaclePlan.Values
}

// Categories are identifiers, not separately named definitions. Expose their
// actual IDs and the names of effects accepted by obstacle policies.
func obstacleEditorOptions(r RulesetSnapshot) map[string]map[string]string {
	actions, areas, effects := map[string]string{"default": "По умолчанию"}, map[string]string{}, map[string]string{}
	crossing := map[string]string{board.StandardLedgeEffectID: "Спуск с высокого уступа"}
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
			scan(a.V04.Values())
		}
	}
	for id, e := range r.Registry.Effects {
		if e == nil {
			continue
		}
		scan(e.Values())
		if e.Values()["scope"] == "source" {
			continue
		}
		name, _ := e.Values()["name"].(string)
		if name == "" {
			name = id
		}
		crossing[id] = name
		if e.Values()["kind"] != "periodic" {
			effects[id] = name
		}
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
	return map[string]map[string]string{"actions": actions, "areas": areas, "effects": effects, "crossingEffects": crossing}
}

func (s *Server) saveObstaclePreset(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID       string               `json:"id"`
		Revision *uint64              `json:"registryRevision"`
		Preset   board.ObstaclePreset `json:"preset"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, geom.MaxGeometryCommandBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(&request); err != nil || d.Decode(new(any)) != io.EOF || request.Revision == nil {
		fail(w, http.StatusBadRequest, "Некорректный пресет препятствия")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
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
		now := time.Now()
		if err := s.settleNPCEvents(now); err != nil {
			fail(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		s.checkpointSessionNPCs(ss, now)
		old, oldRevision, oldDirty := ss.Ruleset, ss.RegistryRevision, s.dirty
		oldCharacterRevision := ss.CharacterRevision
		ss.Ruleset = next
		ss.RegistryRevision++
		s.dirty = true
		clock := effectClockBatch{ss: ss, clockTime: now}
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
		if err := s.saveCampaignLocked(ss); err != nil {
			restore()
			fail(w, http.StatusInternalServerError, "Не удалось сохранить пресет")
			return
		}
		s.replanSessionNPCs(ss, now)
		if clock.hasChanges() {
			clock.publish(s, clock.clockTime)
		}
		s.publishRegistryChanged(ss)
		s.refreshCharacterWatches(ss, nil, true)
		reply(w, map[string]any{"id": key, "preset": next.obstaclePlan.Values[key], "registryRevision": ss.RegistryRevision})
	})
}

const portableObstacleFile = "scene-obstacles.json"

const maxPortableObstacleBytes = 16 << 20

const maxPortableObstacleScenes = 128

type portableObstacleGeometry struct {
	Version int                              `json:"version"`
	Scenes  map[string]portableObstacleScene `json:"scenes"`
}

type portableObstacleScene struct {
	Name     string                           `json:"name"`
	Bounds   SceneBounds                      `json:"bounds"`
	Settings board.ObstacleSettings           `json:"settings"`
	Floors   map[string]portableObstacleFloor `json:"floors"`
}

type portableObstacleFloor struct {
	Name     string                  `json:"name"`
	Order    int                     `json:"order"`
	Geometry *board.ObstacleGeometry `json:"geometry,omitempty"`
}

// An untouched scene must not add an empty map to a portable package or
// prevent importing obstacle settings into that scene.
func hasCustomObstacleSettings(scene *Scene) bool {
	return scene.ObstacleSettings != (board.ObstacleSettings{}) &&
		(scene.ObstacleSettingsRevision != 0 || scene.ObstacleSettings != defaultObstacleSettings())
}

func snapshotPortableObstacles(ss *Session) portableObstacleGeometry {
	result := portableObstacleGeometry{Version: 1, Scenes: map[string]portableObstacleScene{}}
	for id, scene := range ss.Scenes {
		hasObstacles := hasCustomObstacleSettings(scene)
		for _, floor := range scene.Floors {
			hasObstacles = hasObstacles || floor.Obstacles != nil
		}
		if !hasObstacles {
			continue
		}
		floors := make(map[string]portableObstacleFloor, len(scene.Floors))
		for id, floor := range scene.Floors {
			floors[id] = portableObstacleFloor{floor.Name, floor.Order, floor.Obstacles}
		}
		result.Scenes[id] = portableObstacleScene{scene.Name, scene.Bounds, scene.ObstacleSettings, floors}
		if len(result.Scenes) > maxPortableObstacleScenes {
			break
		}
	}
	return result
}

func encodePortableObstacles(geometry portableObstacleGeometry) ([]byte, error) {
	if len(geometry.Scenes) > maxPortableObstacleScenes {
		return nil, fmt.Errorf("too many scenes with obstacle geometry")
	}
	var data bytes.Buffer
	data.WriteString(`{"version":1,"scenes":{`)
	for i, id := range defs.SortedIDs(geometry.Scenes) {
		scene, err := json.Marshal(geometry.Scenes[id])
		if err != nil {
			return nil, err
		}
		key, _ := json.Marshal(id)
		if data.Len()+len(scene)+len(key)+4 > maxPortableObstacleBytes {
			return nil, fmt.Errorf("obstacle archive exceeds %d bytes", maxPortableObstacleBytes)
		}
		if i > 0 {
			data.WriteByte(',')
		}
		data.Write(key)
		data.WriteByte(':')
		data.Write(scene)
	}
	data.WriteString("}}")
	return data.Bytes(), nil
}

func readPortableObstacles(data []byte) (portableObstacleGeometry, error) {
	var geometry portableObstacleGeometry
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&geometry); err != nil {
		return geometry, err
	}
	if decoder.Decode(new(any)) != io.EOF || geometry.Version != 1 || len(geometry.Scenes) > maxPortableObstacleScenes {
		return geometry, fmt.Errorf("invalid obstacle archive")
	}
	for id, scene := range geometry.Scenes {
		if defs.ValidateID(id) != nil || defs.ValidateText("scene", scene.Name, maxWebSocketMessageBytes, false) != nil ||
			!validSceneBounds(scene.Bounds) || len(scene.Floors) == 0 || len(scene.Floors) > geom.MaxSceneFloors {
			return geometry, fmt.Errorf("invalid obstacle scene %q", id)
		}
		for id, floor := range scene.Floors {
			if defs.ValidateID(id) != nil || defs.ValidateText("floor", floor.Name, maxWebSocketMessageBytes, false) != nil {
				return geometry, fmt.Errorf("invalid obstacle floor %q", id)
			}
			if err := board.ValidateObstacleGeometry(floor.Geometry); err != nil {
				return geometry, fmt.Errorf("obstacle floor %q: %w", id, err)
			}
		}
	}
	return geometry, nil
}

type portableObstacleChange struct {
	id        string
	scene     *Scene
	floors    map[string]board.Floor
	settings  board.ObstacleSettings
	newFloors []string
	changed   bool
}

func planPortableObstacles(ss *Session, archive portableObstacleGeometry, rules RulesetSnapshot) ([]portableObstacleChange, error) {
	if err := validateCampaignObstacleReferences(ss.Scenes, rules); err != nil {
		return nil, err
	}
	changes := make([]portableObstacleChange, 0, len(archive.Scenes))
	for _, id := range defs.SortedIDs(archive.Scenes) {
		source := archive.Scenes[id]
		existing := ss.Scenes[id]
		settings := source.Settings
		if existing == nil || existing.MapTools.Calibration.MetersPerUnit <= 0 {
			settings.FieldOfView, settings.SpatialActions = false, false
		}
		change := portableObstacleChange{id: id, scene: existing, settings: settings}
		if existing == nil {
			change.floors = make(map[string]board.Floor, len(source.Floors))
			change.changed = true
		} else {
			change.floors = maps.Clone(existing.Floors)
			if existing.ObstacleSettings != settings && settings != (board.ObstacleSettings{}) {
				if hasCustomObstacleSettings(existing) {
					return nil, fmt.Errorf("Настройки препятствий сцены %q уже заданы", existing.Name)
				}
				change.changed = true
			} else {
				change.settings = existing.ObstacleSettings
			}
		}
		for _, floorID := range defs.SortedIDs(source.Floors) {
			incoming := source.Floors[floorID]
			floor, exists := change.floors[floorID]
			if !exists {
				floor = board.Floor{ID: floorID, Name: incoming.Name, Order: incoming.Order, Opacity: 1,
					WalkableMode: board.WalkableModeExclude, WalkableComponents: []geom.WalkableComponent{}}
				change.newFloors = append(change.newFloors, floorID)
				change.changed = true
			}
			if incoming.Geometry != nil && !reflect.DeepEqual(floor.Obstacles, incoming.Geometry) {
				if floor.Obstacles != nil {
					return nil, fmt.Errorf("Сцена %q, этаж %q: уже есть другая геометрия препятствий", source.Name, floor.Name)
				}
				floor.Obstacles = incoming.Geometry
				floor.GeometryRevision++
				change.changed = true
			}
			change.floors[floorID] = floor
		}
		if len(change.floors) > geom.MaxSceneFloors {
			return nil, fmt.Errorf("Сцена %q: превышен лимит этажей", source.Name)
		}
		if err := validateSceneObstacleReferences(&Scene{Name: source.Name, Floors: change.floors}, rules); err != nil {
			return nil, err
		}
		if change.changed {
			changes = append(changes, change)
		}
	}
	return changes, nil
}

func stagePortableObstacles(ss *Session, archive portableObstacleGeometry, changes []portableObstacleChange) (func(), func(*Server)) {
	var undo []func()
	oldCampaignRevision := ss.CampaignRevision
	if ss.Scenes == nil && len(changes) > 0 {
		ss.Scenes = map[string]*Scene{}
		undo = append(undo, func() { ss.Scenes = nil })
	}
	added := false
	for _, change := range changes {
		scene := change.scene
		if scene == nil {
			source := archive.Scenes[change.id]
			scene = &Scene{ID: change.id, Name: source.Name, Bounds: source.Bounds, ModelVersion: geom.SceneModelVersion,
				Tokens: map[string]Token{}, Elements: map[string]SceneElement{}, Transitions: map[string]Transition{}}
			ss.Scenes[change.id] = scene
			undo = append(undo, func() { delete(ss.Scenes, change.id) })
			added = true
		} else {
			oldFloors, oldLayers, oldSettings := scene.Floors, scene.Layers, scene.ObstacleSettings
			oldFog := scene.Fog
			revision, settingsRevision := scene.Revision, scene.ObstacleSettingsRevision
			undo = append(undo, func() {
				scene.Floors, scene.Layers, scene.ObstacleSettings = oldFloors, oldLayers, oldSettings
				scene.Fog = oldFog
				scene.Revision, scene.ObstacleSettingsRevision = revision, settingsRevision
			})
		}
		if len(change.newFloors) > 0 {
			layers := make(map[string]Layer, len(scene.Layers)+2*len(change.newFloors))
			maps.Copy(layers, scene.Layers)
			scene.Layers = layers
		}
		scene.Floors = change.floors
		for _, floorID := range change.newFloors {
			addFloorLayers(scene, floorID)
		}
		if scene.MapTools.Calibration.MetersPerUnit <= 0 {
			change.settings.FieldOfView, change.settings.SpatialActions = false, false
		}
		if scene.ObstacleSettings != change.settings {
			scene.ObstacleSettings = change.settings
			scene.ObstacleSettingsRevision++
		}
		if scene.ObstacleSettings.FogOfWar && scene.Fog == nil {
			scene.Fog = newFogGrid(scene)
		}
		scene.Revision++
	}
	if added {
		ss.CampaignRevision++
	}
	return func() {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			ss.CampaignRevision = oldCampaignRevision
		}, func(s *Server) {
			if added {
				s.publishCampaign(ss)
			}
			for _, change := range changes {
				if ss.Scenes[change.id].Fog != nil {
					s.fog.cleanup = true
				}
				s.publishSceneSnapshot(ss, change.id)
			}
		}
}

func validateObstacleReferences(segment board.ObstacleSegment, rules RulesetSnapshot) error {
	if segment.PresetID != "" && rules.ObstaclePresets[segment.PresetID] == nil {
		return fmt.Errorf("unknown obstacle preset %q", segment.PresetID)
	}
	return board.ValidateObstacleProperties(segment.Overrides, rules.Registry.Effects, true)
}

func patchObstacles(old *board.ObstacleGeometry, patch *board.ObstaclePatch, rules RulesetSnapshot) (*board.ObstacleGeometry, error) {
	return applyWallPatch(old, patch, rules, board.MaxObstaclePatchEntries)
}
func applyWallPatch(old *board.ObstacleGeometry, patch *board.ObstaclePatch, rules RulesetSnapshot, limit int) (*board.ObstacleGeometry, error) {
	if patch == nil || len(patch.Nodes)+len(patch.Segments)+len(patch.Remove) == 0 {
		return nil, geom.ErrInvalidGeometry
	}
	if len(patch.Nodes)+len(patch.Segments)+len(patch.Remove) > limit {
		return nil, geom.ErrGeometryLimitExceeded
	}
	next := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	if old != nil {
		maps.Copy(next.Nodes, old.Nodes)
		maps.Copy(next.Segments, old.Segments)
	}
	for _, key := range patch.Remove {
		if _, exists := next.Segments[key]; !exists {
			return nil, geom.ErrInvalidGeometry
		}
		delete(next.Segments, key)
	}
	for key, point := range patch.Nodes {
		normalized, err := geom.QuantizePoint(point)
		if err != nil || defs.ValidateID(key) != nil {
			return nil, geom.ErrInvalidGeometry
		}
		next.Nodes[key] = normalized
	}
	for key, segment := range patch.Segments {
		if err := validateObstacleReferences(segment, rules); err != nil {
			return nil, err
		}
		next.Segments[key] = segment
	}
	used := make(map[string]bool, len(next.Nodes))
	for _, segment := range next.Segments {
		used[segment.A], used[segment.B] = true, true
	}
	maps.DeleteFunc(next.Nodes, func(key string, _ geom.ScenePoint) bool { return !used[key] })
	if err := board.ValidateObstacleGeometry(next); err != nil {
		return nil, err
	}
	if len(next.Segments) == 0 {
		return nil, nil
	}
	return next, nil
}

func validateSceneObstacleReferences(scene *Scene, rules RulesetSnapshot) error {
	for _, floor := range scene.Floors {
		if floor.Obstacles == nil {
			continue
		}
		for _, segment := range floor.Obstacles.Segments {
			if err := validateObstacleReferences(segment, rules); err != nil {
				return fmt.Errorf("%s / %s: %w", scene.Name, floor.Name, err)
			}
		}
	}
	return nil
}

func validateCampaignObstacleReferences(scenes map[string]*Scene, rules RulesetSnapshot) error {
	for _, scene := range scenes {
		if err := validateSceneObstacleReferences(scene, rules); err != nil {
			return err
		}
	}
	return nil
}

func compileObstaclePresets(s RulesetSnapshot) (*board.CompiledObstaclePresets, error) {
	if len(s.ObstaclePresets) == 0 {
		return nil, nil
	}
	if len(s.ObstaclePresets) > board.MaxObstaclePresets {
		return nil, geom.ErrGeometryLimitExceeded
	}
	compiled := &board.CompiledObstaclePresets{Values: make(map[string]board.ObstaclePreset, len(s.ObstaclePresets))}
	var movement strings.Builder
	for _, key := range defs.SortedIDs(s.ObstaclePresets) {
		if err := defs.ValidateID(key); err != nil {
			return nil, fmt.Errorf("obstacle.%s: %w", key, err)
		}
		preset, err := board.DecodeObstaclePreset(s.ObstaclePresets[key])
		if err == nil {
			err = board.ValidateObstacleProperties(preset.Properties, s.Registry.Effects, true)
		}
		if err != nil {
			return nil, fmt.Errorf("obstacle.%s: %w", key, err)
		}
		compiled.Values[key] = preset
		p := preset.Properties
		// Include inherited sides even when blocking is overridden on an edge.
		if p.BlocksMovement != nil && *p.BlocksMovement || board.Side(p.MovementSide) != 0 {
			fmt.Fprintf(&movement, "%q:%t:%d;", key, p.BlocksMovement != nil && *p.BlocksMovement, board.Side(p.MovementSide))
		}
	}
	compiled.Movement = movement.String()
	return compiled, nil
}

func compileObstaclePresetEdit(r RulesetSnapshot, key string, p board.ObstaclePreset) (RulesetSnapshot, error) {
	if !r.usesV04() && rulesetSnapshotHasContent(r) {
		return RulesetSnapshot{}, fmt.Errorf("Пресеты препятствий требуют рулсет v0.4")
	}
	p.Name = strings.TrimSpace(p.Name)
	if defs.ValidateID(key) != nil || defs.ValidateText("name", p.Name, 120, false) != nil || !board.ValidObstacleKind(p.Kind) {
		return RulesetSnapshot{}, fmt.Errorf("Некорректный идентификатор, название или тип пресета")
	}
	if err := board.ValidateObstacleProperties(p.Properties, r.Registry.Effects, true); err != nil {
		return RulesetSnapshot{}, err
	}
	if p.LineWidth != 0 && !board.ValidObstacleLineWidth(p.LineWidth) || p.VisionSide < -1 || p.VisionSide > 1 || p.Color != "" && !board.ValidWallColor(p.Color) {
		return RulesetSnapshot{}, geom.ErrInvalidGeometry
	}
	fields := map[string]any{"name": p.Name, "kind": p.Kind}
	if p.Color != "" {
		fields["color"] = p.Color
	}
	if p.LineWidth != 0 {
		fields["line_width"] = p.LineWidth
	}
	if p.VisionSide != 0 {
		fields["vision_side"] = int64(p.VisionSide)
	}
	if p.HideTokens {
		fields["hide_tokens"] = true
	}
	o := p.Properties
	if o.MovementSide != nil {
		fields["movement_side"] = int64(*o.MovementSide)
	}
	if o.ActionSide != nil {
		fields["action_side"] = int64(*o.ActionSide)
	}
	if o.EffectSide != nil {
		fields["effect_side"] = int64(*o.EffectSide)
	}
	if o.MovementEffectSide != nil {
		fields["movement_effect_side"] = int64(*o.MovementEffectSide)
	}
	if o.CrossingEffects != nil {
		rows := make([]any, 0, len(*o.CrossingEffects))
		for _, r := range *o.CrossingEffects {
			m := map[string]any{"event": r.Event, "effect": r.Effect}
			if r.Category != "" {
				m["category"] = r.Category
			}
			if r.Duration != nil {
				m["duration"] = *r.Duration
			}
			if r.PreviewText != "" {
				m["preview_text"] = r.PreviewText
			}
			rows = append(rows, m)
		}
		fields["crossing_effects"] = rows
	}

	if o.PublicPreview != nil {
		fields["public_preview"] = *o.PublicPreview
	}
	if o.BlocksMovement != nil {
		fields["blocks_movement"] = *o.BlocksMovement
	}
	if o.BlocksVision != nil {
		fields["blocks_vision"] = *o.BlocksVision
	}
	if o.Actions != nil {
		fields["actions"] = *o.Actions
	}
	if o.Areas != nil {
		fields["areas"] = *o.Areas
	}
	if o.ActorEffects != nil {
		fields["actor_effects"] = *o.ActorEffects
	}
	if o.TargetEffects != nil {
		fields["target_effects"] = *o.TargetEffects
	}
	next, err := defs.NewRulesetFields(fields)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	files := make(map[string]string, len(r.Files)+1)
	for name, file := range r.Files {
		files[name] = file.Source
	}
	if r.ObstaclePresets[key] != nil {
		owner, err := definitionFileOwner(r, "obstacle", key)
		if err != nil {
			return RulesetSnapshot{}, err
		}
		files[owner], err = rewriteMechanicSource(owner, files[owner], "obstacle", key, next)
		if err != nil {
			return RulesetSnapshot{}, err
		}
	} else {
		file := "obstacle-presets.toml"
		for i := 2; ; i++ {
			if manifest, exists := r.Files[file]; !exists || strings.HasPrefix(manifest.Source, "# ATLAS obstacle presets\n") {
				break
			}
			file = fmt.Sprintf("obstacle-presets-%d.toml", i)
		}
		if files[file] == "" {
			files[file] = "# ATLAS obstacle presets\n"
		}
		files[file] = strings.TrimRight(files[file], "\r\n") + "\n\n[" + rulesource.Path(append([]string{"obstacle"}, strings.Split(key, ".")...)) + "]\n" + next.TOML()
	}
	return r.compilePackage(rulesetPackage{Files: files, Media: r.Media})
}
