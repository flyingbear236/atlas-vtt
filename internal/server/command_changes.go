package server

import (
	"encoding/json"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func (b *changeBuilder) character(before, after CharacterInstance) {
	key := changeKey{Entity: "character", ID: before.ID}
	if before.ID == "" || after.ID == "" {
		if key.ID == "" {
			key.ID = after.ID
		}
		b.record(key, before, before.ID != "", after, after.ID != "")
		return
	}
	b.resources(key.ID, before, after)
	before.ResourceCurrent, after.ResourceCurrent = nil, nil
	// Consuming the original item may upgrade an old shortcut to an object
	// binding. Replaying gameplay must keep current interface assignments.
	before.Hotkeys, after.Hotkeys = nil, nil
	before.ReactionPolicies, after.ReactionPolicies = nil, nil
	b.recordObjectFields(key, before, after)
}

func (b *changeBuilder) resources(id string, before, after CharacterInstance) {
	key := changeKey{Entity: "character", ID: id, Component: "resourceCurrent"}
	for stat, old := range before.ResourceCurrent {
		next, ok := after.ResourceCurrent[stat]
		if !ok || old != next {
			key.Subkey = stat
			b.record(key, old, true, next, ok)
		}
	}
	for stat, value := range after.ResourceCurrent {
		if _, ok := before.ResourceCurrent[stat]; !ok {
			key.Subkey = stat
			b.record(key, nil, false, value, true)
		}
	}
}

func (b *changeBuilder) recordObjectFields(key changeKey, before, after any) {
	old, next := b.objectFields(before), b.objectFields(after)
	if key.Entity == "obstacleSegment" {
		// Overrides are independent editor controls, including inherited values.
		var left, right map[string]json.RawMessage
		if b.err == nil {
			b.err = json.Unmarshal(old["overrides"], &left)
		}
		if b.err == nil {
			b.err = json.Unmarshal(next["overrides"], &right)
		}
		delete(old, "overrides")
		delete(next, "overrides")
		sub := key
		sub.Component = "overrides"
		for k, v := range left {
			sub.Subkey = k
			b.recordRaw(sub, v, right[k])
		}
		for k, v := range right {
			if _, present := left[k]; !present {
				sub.Subkey = k
				b.recordRaw(sub, nil, v)
			}
		}
	}
	for field, value := range old {
		key.Component = field
		b.recordRaw(key, value, next[field])
	}
	for field, value := range next {
		if _, present := old[field]; !present {
			key.Component = field
			b.recordRaw(key, nil, value)
		}
	}
}

func (b *changeBuilder) objectFields(value any) map[string]json.RawMessage {
	raw := b.encode(value, true)
	var object map[string]json.RawMessage
	if b.err == nil {
		b.err = json.Unmarshal(raw, &object)
	}
	return object
}

// These backups already exist for command rollback. Use the first backup
// across checkpoints and compare it with the final state exactly once.
type actionChangeBefore struct {
	objects      []SceneElement
	turn         *actionCommit
	characters   map[string]CharacterInstance
	areas        map[*Scene][]AreaEffect
	preparations map[*Scene][]preparedAction
	doors        map[changeKey]board.ObstacleSegment
	geometry     map[changeKey]uint64
}

func newActionChangeBefore() actionChangeBefore {
	return actionChangeBefore{
		characters: map[string]CharacterInstance{}, areas: map[*Scene][]AreaEffect{},
		preparations: map[*Scene][]preparedAction{}, doors: map[changeKey]board.ObstacleSegment{},
		geometry: map[changeKey]uint64{},
	}
}

func rememberFirst[K comparable, V any](dst map[K]V, key K, value V) {
	if _, ok := dst[key]; !ok {
		dst[key] = value
	}
}

func (before *actionChangeBefore) includeClock(clock *effectClockBatch) {
	if clock == nil {
		return
	}
	for id, c := range clock.before {
		rememberFirst(before.characters, id, c)
	}
	for scene, areas := range clock.areaBefore {
		rememberFirst(before.areas, scene, areas)
	}
}

func (before *actionChangeBefore) includeAction(ss *Session, action *actionCommit) {
	for _, earlier := range action.earlier {
		before.includeAction(ss, earlier)
	}
	if before.turn == nil && action.turnScene != nil {
		before.turn = action
	}
	if action.plan != nil && len(action.plan.areas) > 0 {
		rememberFirst(before.areas, ss.Scenes[action.plan.SceneID], action.previousAreas)
	}
	if action.preparationScene != nil {
		rememberFirst(before.preparations, action.preparationScene, action.previousPreparations)
	}
	if old := action.previousObject; old != nil {
		before.objects = append(before.objects, *old)
	}
	for id, c := range action.previous {
		rememberFirst(before.characters, id, c)
	}
	if action.plan != nil {
		for ref := range action.plan.doors {
			floor := action.previousDoorFloors[ref.FloorID]
			key := changeKey{SceneID: action.plan.SceneID, FloorID: ref.FloorID, Entity: "obstacleSegment", ID: ref.DoorID}
			rememberFirst(before.doors, key, floor.Obstacles.Segments[ref.DoorID])
			key.Entity, key.ID = "floor", floor.ID
			rememberFirst(before.geometry, key, floor.GeometryRevision)
		}
	}
	before.includeClock(action.areaClock)
	before.includeClock(action.turnClock)
	before.includeClock(action.deferredBatch)
	if action.deferredBatch != nil {
		rememberFirst(before.preparations, action.deferredScene, action.previousPreparations)
	}
}

func (before *actionChangeBefore) record(b *changeBuilder, ss *Session) {
	for _, old := range before.objects {
		sc := ss.Scenes[b.set.SceneID]
		b.record(changeKey{SceneID: sc.ID, Entity: "element", ID: old.ID, Component: "interaction"}, old.Interaction, true, sc.Elements[old.ID].Interaction, true)
	}
	if turn := before.turn; turn != nil {
		sc := turn.turnScene
		b.record(changeKey{SceneID: sc.ID, Entity: "scene", ID: sc.ID, Component: "initiative"}, turn.previousInitiative, true, sc.Initiative, true)
	}
	for id, c := range before.characters {
		b.character(c, ss.CharacterInstances[id])
	}
	for scene, areas := range before.areas {
		// Area order affects evaluation. Keep the bounded collection together.
		b.record(changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "areas"}, areas, areas != nil, scene.Areas, scene.Areas != nil)
	}
	for scene, preparations := range before.preparations {
		b.record(changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "preparations"}, preparations, preparations != nil, scene.Preparations, scene.Preparations != nil)
	}
	for key, old := range before.doors {
		floor := ss.Scenes[key.SceneID].Floors[key.FloorID]
		next, ok := floor.Obstacles.Segments[key.ID]
		key.Component = "open"
		b.record(key, old.Open, true, next.Open, ok)
	}
	for key, revision := range before.geometry {
		key.Component = "geometryRevision"
		b.record(key, revision, true, ss.Scenes[key.SceneID].Floors[key.FloorID].GeometryRevision, true)
	}
}

func (b *changeBuilder) action(ss *Session, action *actionCommit) {
	before := newActionChangeBefore()
	before.includeAction(ss, action)
	if action.plan != nil && action.plan.placement != nil {
		sc := ss.Scenes[action.plan.SceneID]
		before.includeClock(action.plan.placement.clock)
		for _, id := range action.plan.placement.ids {
			t := sc.Tokens[id]
			b.record(changeKey{SceneID: sc.ID, Entity: "token", ID: id}, nil, false, t, true)
			before.characters[t.CharacterInstanceID] = CharacterInstance{}
		}
	}
	if action.turnClock != nil && action.movement == nil && action.turnScene.Maneuver != nil {
		sc := action.turnScene
		b.record(changeKey{SceneID: sc.ID, Entity: "scene", ID: sc.ID, Component: "maneuver"}, nil, false, sc.Maneuver, true)
	}
	if m := action.movement; m != nil {
		before.includeClock(m.clock)
		scene := m.scene
		if m.after.ID != "" {
			b.record(changeKey{SceneID: scene.ID, Entity: "token", ID: m.after.ID, Component: "pose"}, poseOf(m.before), true, poseOf(m.after), true)
		}
		m.clock.followers.record(b)
		key := changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "maneuver"}
		b.record(key, m.maneuver, m.maneuver != nil, scene.Maneuver, scene.Maneuver != nil)
		key.Component = "initiative"
		b.record(key, m.initiative, true, scene.Initiative, true)
		b.transition = m.combatScene != ss.CombatSceneID
		if m.undoNPC != nil {
			b.record(changeKey{SceneID: scene.ID, Entity: "npcActor", ID: m.after.ID}, m.npcBefore, true, scene.npcActor(m.after.ID), true)
			order, ok := scene.NPCOrders[m.after.ID]
			b.record(changeKey{SceneID: scene.ID, Entity: "npcOrder", ID: m.after.ID}, m.orderBefore, m.orderExisted, order, ok)
		}
	}
	before.record(b, ss)
	switch {
	case action.movement != nil && action.movement.scene.Maneuver != nil:
		b.set.RootActionID, b.set.Progress = action.movement.scene.Maneuver.ID, "waiting"
	case action.deferred != nil:
		b.set.RootActionID = action.deferred.ID
		scene := action.deferredScene
		b.record(changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "maneuver"},
			action.previousManeuver, action.previousManeuver != nil, scene.Maneuver, scene.Maneuver != nil)
		if scene.Maneuver != nil {
			b.set.Progress = "waiting"
		} else {
			b.set.Progress = "completed"
		}
	case action.progress != nil:
		b.set.RootActionID, b.set.Progress = action.progress.ID, action.progress.Status
		next := ss.PendingActions[action.progress.ID]
		b.record(changeKey{Entity: "actionProgress", ID: action.progress.ID}, action.previousProgress, action.previousProgress != nil, next, next != nil)
	default:
		b.set.RootActionID, b.set.Progress = action.entry.ExecutionID, "completed"
	}
}

func (b *changeBuilder) obstaclePatch(scene *Scene, old, next board.Floor, patch *board.ObstaclePatch) {
	key := changeKey{SceneID: scene.ID, FloorID: old.ID}
	var oldNodes, newNodes map[string]geom.ScenePoint
	var oldSegments, newSegments map[string]board.ObstacleSegment
	if old.Obstacles != nil {
		oldNodes, oldSegments = old.Obstacles.Nodes, old.Obstacles.Segments
	}
	if next.Obstacles != nil {
		newNodes, newSegments = next.Obstacles.Nodes, next.Obstacles.Segments
	}
	// The patch may also remove orphaned endpoints of replaced segments.
	nodes := map[string]struct{}{}
	segments := map[string]struct{}{}
	for id := range patch.Nodes {
		nodes[id] = struct{}{}
	}
	for _, id := range patch.Remove {
		segments[id] = struct{}{}
	}
	for id := range patch.Segments {
		segments[id] = struct{}{}
	}
	for id := range segments {
		before, existed := oldSegments[id]
		after, exists := newSegments[id]
		if existed {
			nodes[before.A], nodes[before.B] = struct{}{}, struct{}{}
		}
		key.Entity, key.ID = "obstacleSegment", id
		if existed && exists {
			b.recordObjectFields(key, before, after)
		} else {
			b.record(key, before, existed, after, exists)
		}
	}
	for id := range nodes {
		before, existed := oldNodes[id]
		after, exists := newNodes[id]
		key.Entity, key.ID = "obstacleNode", id
		b.record(key, before, existed, after, exists)
	}
	key.Entity, key.ID = "floor", old.ID
	key.Component = "obstacleDraft"
	b.record(key, old.ObstacleDraft, old.ObstacleDraft != nil, next.ObstacleDraft, next.ObstacleDraft != nil)
	key.Component = "geometryRevision"
	b.record(key, old.GeometryRevision, true, next.GeometryRevision, true)
}
