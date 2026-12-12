package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
)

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
	Settings ObstacleSettings                 `json:"settings"`
	Floors   map[string]portableObstacleFloor `json:"floors"`
}

type portableObstacleFloor struct {
	Name     string            `json:"name"`
	Order    int               `json:"order"`
	Geometry *ObstacleGeometry `json:"geometry,omitempty"`
}

func snapshotPortableObstacles(ss *Session) portableObstacleGeometry {
	result := portableObstacleGeometry{Version: 1, Scenes: map[string]portableObstacleScene{}}
	for id, scene := range ss.Scenes {
		hasObstacles := scene.ObstacleSettings != (ObstacleSettings{})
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
	for i, id := range sortedDefinitionIDs(geometry.Scenes) {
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
		if validateID(id) != nil || validateText("scene", scene.Name, maxWebSocketMessageBytes, false) != nil ||
			!validSceneBounds(scene.Bounds) || len(scene.Floors) == 0 || len(scene.Floors) > maxSceneFloors {
			return geometry, fmt.Errorf("invalid obstacle scene %q", id)
		}
		for id, floor := range scene.Floors {
			if validateID(id) != nil || validateText("floor", floor.Name, maxWebSocketMessageBytes, false) != nil {
				return geometry, fmt.Errorf("invalid obstacle floor %q", id)
			}
			if err := validateObstacleGeometry(floor.Geometry); err != nil {
				return geometry, fmt.Errorf("obstacle floor %q: %w", id, err)
			}
		}
	}
	return geometry, nil
}

type portableObstacleChange struct {
	id        string
	scene     *Scene
	floors    map[string]Floor
	settings  ObstacleSettings
	newFloors []string
	changed   bool
}

func planPortableObstacles(ss *Session, archive portableObstacleGeometry, rules RulesetSnapshot) ([]portableObstacleChange, error) {
	if err := validateCampaignObstacleReferences(ss.Scenes, rules); err != nil {
		return nil, err
	}
	changes := make([]portableObstacleChange, 0, len(archive.Scenes))
	for _, id := range sortedDefinitionIDs(archive.Scenes) {
		source := archive.Scenes[id]
		existing := ss.Scenes[id]
		settings := source.Settings
		if existing == nil || existing.MapTools.Calibration.MetersPerUnit <= 0 {
			settings.FieldOfView, settings.SpatialActions = false, false
		}
		change := portableObstacleChange{id: id, scene: existing, settings: settings}
		if existing == nil {
			change.floors = make(map[string]Floor, len(source.Floors))
			change.changed = true
		} else {
			change.floors = maps.Clone(existing.Floors)
			if existing.ObstacleSettings != settings && settings != (ObstacleSettings{}) {
				if existing.ObstacleSettings != (ObstacleSettings{}) {
					return nil, fmt.Errorf("Настройки препятствий сцены %q уже заданы", existing.Name)
				}
				change.changed = true
			} else {
				change.settings = existing.ObstacleSettings
			}
		}
		for _, floorID := range sortedDefinitionIDs(source.Floors) {
			incoming := source.Floors[floorID]
			floor, exists := change.floors[floorID]
			if !exists {
				floor = Floor{ID: floorID, Name: incoming.Name, Order: incoming.Order, Opacity: 1,
					WalkableMode: walkableModeUnrestricted, WalkableComponents: []WalkableComponent{}}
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
		if len(change.floors) > maxSceneFloors {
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
			scene = &Scene{ID: change.id, Name: source.Name, Bounds: source.Bounds, ModelVersion: sceneModelVersion,
				Tokens: map[string]Token{}, Elements: map[string]SceneElement{}, Transitions: map[string]Transition{}}
			ss.Scenes[change.id] = scene
			undo = append(undo, func() { delete(ss.Scenes, change.id) })
			added = true
		} else {
			oldFloors, oldLayers, oldSettings := scene.Floors, scene.Layers, scene.ObstacleSettings
			revision, settingsRevision := scene.Revision, scene.ObstacleSettingsRevision
			undo = append(undo, func() {
				scene.Floors, scene.Layers, scene.ObstacleSettings = oldFloors, oldLayers, oldSettings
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
				s.publishSceneSnapshot(ss, change.id)
			}
		}
}
