package server

import (
	"planar/internal/board"
	geom "planar/internal/geometry"
)

type preparedWalkableComponent struct {
	Polygon geom.Polygon
	Bounds  geom.AABB
}

type preparedWalkableGeometry struct {
	Revision   uint64
	Components []preparedWalkableComponent
}

func (scene *Scene) preparedWalkableComponents(floor board.Floor) []preparedWalkableComponent {
	runtime := scene.ensureRuntime()
	if prepared, ok := runtime.preparedWalkable[floor.ID]; ok && prepared.Revision == floor.GeometryRevision {
		return prepared.Components
	}
	components := make([]preparedWalkableComponent, 0, len(floor.WalkableComponents))
	for _, component := range floor.WalkableComponents {
		components = append(components, preparedWalkableComponent{Polygon: component.Polygon, Bounds: geom.PolygonBounds(component.Polygon)})
	}
	runtime.preparedWalkable[floor.ID] = preparedWalkableGeometry{Revision: floor.GeometryRevision, Components: components}
	return components
}

// CanOccupyTokenPoint applies the authoritative floor-area restrictions to one
// token-centre position. Transition endpoints deliberately do not use it: a GM
// may place them independently from render and movement geometry.
func CanOccupyTokenPoint(scene *Scene, floorID string, point geom.ScenePoint) bool {
	floor, ok := scene.Floors[floorID]
	if !ok {
		return false
	}
	if !board.WalkableAllowsPoint(floor, point) {
		return false
	}
	return renderAllowsPoint(floor, point)
}

// CanMoveTokenSegment validates the token centre along the complete movement
// segment for geometry with local properties. Session movement additionally
// resolves preset properties and applies the viewer's movement permissions.
func CanMoveTokenSegment(scene *Scene, floorID string, from, to geom.ScenePoint) bool {
	return scene.movementAllowed(floorID, from, to, tokenMovementLimits{})
}

type tokenMovementLimits struct {
	presets                      *board.CompiledObstaclePresets
	passage                      passageRules
	ignoreAreas, ignoreObstacles bool
}

func (scene *Scene) movementAllowed(floorID string, from, to geom.ScenePoint, limits tokenMovementLimits) bool {
	return scene.movementIssue(floorID, from, to, limits) == ""
}

func (scene *Scene) movementIssue(floorID string, from, to geom.ScenePoint, limits tokenMovementLimits) string {
	if !limits.ignoreAreas && !canMoveTokenThroughAreas(scene, floorID, from, to) {
		return movementBlockedIssue
	}
	if limits.ignoreObstacles {
		return ""
	}
	return scene.obstacleMovementIssue(limits.presets, floorID, from, to, limits.passage)
}

func (scene *Scene) placementAllowed(floorID string, point geom.ScenePoint, limits tokenMovementLimits) bool {
	if !CanOccupyTokenPoint(scene, floorID, point) {
		return false
	}
	return !scene.ObstacleSettings.Collisions || !scene.obstacleIndex(scene.Floors[floorID], limits.presets).containsPoint(point)
}

func canMoveTokenThroughAreas(scene *Scene, floorID string, from, to geom.ScenePoint) bool {
	floor, ok := scene.Floors[floorID]
	if !ok {
		return false
	}
	if !walkableAllowsSegment(scene, floor, from, to) {
		return false
	}
	if floor.RenderBounds == nil {
		return true
	}
	return board.SegmentContainedInPolygonUnion(from, to, renderPolygons(floor))
}

func walkableAllowsSegment(scene *Scene, floor board.Floor, from, to geom.ScenePoint) bool {
	if floor.WalkableMode == board.WalkableModeUnrestricted {
		return true
	}
	if floor.WalkableMode == board.WalkableModeExclude {
		if len(floor.WalkableComponents) == 0 {
			return true
		}
		bounds := segmentBounds(from, to)
		for _, component := range scene.preparedWalkableComponents(floor) {
			if component.Bounds.Intersects(bounds) && board.SegmentEntersExclusion(from, to, component.Polygon) {
				return false
			}
		}
		return true
	}
	if floor.WalkableMode != board.WalkableModeRestricted || len(floor.WalkableComponents) == 0 {
		return false
	}
	prepared := scene.preparedWalkableComponents(floor)
	candidateCapacity := len(prepared)
	if candidateCapacity > 8 {
		candidateCapacity = 8
	}
	polygons := make([]geom.Polygon, 0, candidateCapacity)
	bounds := segmentBounds(from, to)
	for _, component := range prepared {
		if component.Bounds.Intersects(bounds) {
			polygons = append(polygons, component.Polygon)
		}
	}
	return board.SegmentContainedInPolygonUnion(from, to, polygons)
}
