package main

import (
	"fmt"
	"maps"
	"math"
)

func validDoorRef(ref ActionInstanceRef) bool {
	return ref.DoorID != "" && ref.FloorID != "" && ref.CharacterID == "" && ref.ItemID == "" && ref.ElementID == ""
}
func actionDoor(scene *Scene, ref ActionInstanceRef) (ObstacleSegment, bool) {
	if scene == nil || !validDoorRef(ref) {
		return ObstacleSegment{}, false
	}
	g := scene.Floors[ref.FloorID].Obstacles
	if g == nil {
		return ObstacleSegment{}, false
	}
	door, ok := g.Segments[ref.DoorID]
	return door, ok && door.Kind == "door"
}
func doorCenter(scene *Scene, ref ActionInstanceRef, door ObstacleSegment) ScenePoint {
	g := scene.Floors[ref.FloorID].Obstacles
	a, b := g.Nodes[door.A], g.Nodes[door.B]
	return ScenePoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
}

// Visibility of a closed door is evaluated on its observer-facing surface.
// This inset excludes endpoint contact, not intervening obstacles.
func actionSightPoint(from, to ScenePoint, door bool) ScenePoint {
	if !door {
		return to
	}
	dx, dy := from.X-to.X, from.Y-to.Y
	if d := math.Hypot(dx, dy); d > 0 {
		k := min(.5, max(1e-8, math.Max(math.Abs(to.X), math.Abs(to.Y))*1e-14)/d)
		to.X += dx * k
		to.Y += dy * k
	}
	return to
}
func visionSeesDoor(v *peerVision, floor string, point ScenePoint) bool {
	if v == nil || v.mode == visionFull {
		return true
	}
	if v.floorID != floor {
		return false
	}
	for _, eye := range v.eyes {
		if eye.sees(actionSightPoint(eye.key.center, point, true)) {
			return true
		}
	}
	return false
}
func (a actionAudience) seesDoor(ref ActionInstanceRef, region bool) bool {
	if a.scene == nil || !sceneVisible(a.scene, a.peer.member) || a.peer.playerPreview && !a.scene.Published || ref.FloorID != currentFloorForPeer(a.peer, a.scene) {
		return false
	}
	door, ok := actionDoor(a.scene, ref)
	if !ok || door.Hidden {
		return false
	}
	point := doorCenter(a.scene, ref, door)
	if peerUsesPlayerProjection(a.peer) {
		if bounds := a.scene.Floors[ref.FloorID].RenderBounds; bounds != nil && !pointInPolygon(*bounds, point) {
			return false
		}
		if !visionSeesDoor(a.vision, ref.FloorID, point) {
			return false
		}
	}
	if region && a.peer.region != nil {
		r := a.peer.region
		if point.X < r.Left || point.X > r.Right || point.Y < r.Top || point.Y > r.Bottom {
			return false
		}
	}
	return true
}

type actionDoorView struct {
	ID      string     `json:"id"`
	FloorID string     `json:"floorId"`
	A       ScenePoint `json:"a"`
	B       ScenePoint `json:"b"`
	Open    bool       `json:"open"`
}

func projectActionDoors(ss *Session, scene *Scene, floor string, region *SceneRegion, v *peerVision, player bool) []actionDoorView {
	out := []actionDoorView{}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	if f.source == nil {
		return out
	}
	// Query only the subscribed region; never send hidden door identities.
	bounds := AABB{MinX: -1e12, MinY: -1e12, MaxX: 1e12, MaxY: 1e12}
	if region != nil {
		bounds = AABB{MinX: region.Left, MinY: region.Top, MaxX: region.Right, MaxY: region.Bottom}
	}
	f.doors.within(bounds, func(edge obstacleEdge) {
		for _, id := range f.doorIDs[edge] {
			door := f.source.Segments[id]
			ref := ActionInstanceRef{DoorID: id, FloorID: floor}
			point := doorCenter(scene, ref, door)
			if player && (!visionSeesDoor(v, floor, point) || scene.Floors[floor].RenderBounds != nil && !pointInPolygon(*scene.Floors[floor].RenderBounds, point)) {
				continue
			}
			out = append(out, actionDoorView{id, floor, f.source.Nodes[door.A], f.source.Nodes[door.B], door.Open})
		}
	})
	return out
}
func (r *actionExecution) stageDoor(open bool) error {
	ref := r.refs["target"]
	door, ok := actionDoor(r.spatial.scene, ref)
	if !ok || door.Hidden {
		return fmt.Errorf("Дверь недоступна")
	}
	if r.plan.doors == nil {
		r.plan.doors = map[ActionInstanceRef]bool{}
	}
	r.plan.doors[ref] = open
	r.appendTraceStep(ActionTraceStep{Kind: "change", Name: "door:" + ref.DoorID, Before: traceScalar(door.Open), Result: traceScalar(open)})
	return nil
}
func (m *actionCommit) applyDoors(ss *Session) {
	scene := ss.Scenes[m.plan.SceneID]
	m.previousDoorSceneRevision = scene.Revision
	m.previousDoorFloors = map[string]Floor{}
	m.previousAreaDirty = ss.areaModifiersDirty
	for ref, open := range m.plan.doors {
		floor := scene.Floors[ref.FloorID]
		if _, ok := m.previousDoorFloors[floor.ID]; !ok {
			m.previousDoorFloors[floor.ID] = floor
			copy := *floor.Obstacles
			copy.Segments = maps.Clone(copy.Segments)
			floor.Obstacles = &copy
			floor.GeometryRevision++
		}
		segment := floor.Obstacles.Segments[ref.DoorID]
		segment.Open = open
		floor.Obstacles.Segments[ref.DoorID] = segment
		scene.Floors[floor.ID] = floor
	}
	scene.Revision++
	if scene.runtime != nil && scene.runtime.revision == m.previousDoorSceneRevision {
		scene.runtime.revision = scene.Revision
		for floor := range m.previousDoorFloors {
			delete(scene.runtime.preparedObstacles, floor)
		}
	}
	ss.areaModifiersDirty = true
}
func (m *actionCommit) rollbackDoors(ss *Session) {
	scene := ss.Scenes[m.plan.SceneID]
	for id, floor := range m.previousDoorFloors {
		scene.Floors[id] = floor
	}
	scene.Revision = m.previousDoorSceneRevision
	scene.rebuildRuntime()
	ss.areaModifiersDirty = m.previousAreaDirty
}
