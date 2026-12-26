package server

import (
	"fmt"
	"math"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

// A nil primary polygon means unrestricted. An explicitly empty primary
// polygon means the last visible component was subtracted.
func renderPolygons(floor board.Floor) []geom.Polygon {
	if floor.RenderBounds == nil || len(floor.RenderBounds.Outer) == 0 {
		return nil
	}
	if len(floor.RenderBoundsExtra) == 0 {
		return []geom.Polygon{*floor.RenderBounds}
	}
	return append([]geom.Polygon{*floor.RenderBounds}, floor.RenderBoundsExtra...)
}

func renderAllowsPoint(floor board.Floor, point geom.ScenePoint) bool {
	if floor.RenderBounds == nil {
		return true
	}
	if len(floor.RenderBounds.Outer) == 0 {
		return false
	}
	if geom.PointInPolygon(*floor.RenderBounds, point) {
		return true
	}
	for _, p := range floor.RenderBoundsExtra {
		if geom.PointInPolygon(p, point) {
			return true
		}
	}
	return false
}

func renderAllowsToken(floor board.Floor, token Token) bool {
	if floor.RenderBounds == nil {
		return true
	}
	if len(floor.RenderBounds.Outer) == 0 {
		return false
	}
	if tokenIntersectsTargetBounds(token, floor.RenderBounds) {
		return true
	}
	for _, p := range floor.RenderBoundsExtra {
		if tokenIntersectsTargetBounds(token, &p) {
			return true
		}
	}
	return false
}

func renderAllowsElement(floor board.Floor, element SceneElement) bool {
	if floor.RenderBounds == nil {
		return true
	}
	if len(floor.RenderBounds.Outer) == 0 {
		return false
	}
	if elementIntersectsRenderBounds(element, floor.RenderBounds) {
		return true
	}
	for _, p := range floor.RenderBoundsExtra {
		if elementIntersectsRenderBounds(element, &p) {
			return true
		}
	}
	return false
}

func areaComponents(floor board.Floor, kind string) []geom.WalkableComponent {
	if kind == "movement" {
		return floor.WalkableComponents
	}
	result := []geom.WalkableComponent{}
	for i, p := range renderPolygons(floor) {
		result = append(result, geom.WalkableComponent{ID: fmt.Sprintf("%06d", i), Polygon: p})
	}
	return result
}

func setAreaComponents(floor board.Floor, kind string, components []geom.WalkableComponent, clear bool) board.Floor {
	if kind == "movement" {
		floor.WalkableComponents = append([]geom.WalkableComponent{}, components...)
		if clear {
			floor.WalkableMode = board.WalkableModeExclude
		}
		return floor
	}
	floor.RenderBoundsExtra = nil
	floor.RenderBounds = nil
	if !clear {
		empty := geom.Polygon{Outer: []geom.ScenePoint{}}
		floor.RenderBounds = &empty
		if len(components) > 0 {
			first := components[0].Polygon
			floor.RenderBounds = &first
			for _, c := range components[1:] {
				floor.RenderBoundsExtra = append(floor.RenderBoundsExtra, c.Polygon)
			}
		}
	}
	return floor
}

type areaStroke struct {
	Points []geom.ScenePoint `json:"points"`
	Radius float64           `json:"radius"`
}

// Build one connected footprint before touching the floor. Round-ended
// segments overlap at bends, including when a stroke crosses itself.
func (s areaStroke) polygon() (geom.Polygon, error) {
	if len(s.Points) == 0 || !geom.ValidNumber(s.Radius) || s.Radius < .01 {
		return geom.Polygon{}, geom.ErrInvalidGeometry
	}
	if len(s.Points) > 64 {
		return geom.Polygon{}, geom.ErrGeometryLimitExceeded
	}
	for _, p := range s.Points {
		if _, err := geom.QuantizePoint(p); err != nil {
			return geom.Polygon{}, err
		}
	}
	parts := make([]geom.Polygon, 0, len(s.Points))
	for i := 0; i < max(1, len(s.Points)-1); i++ {
		a, b := s.Points[i], s.Points[min(i+1, len(s.Points)-1)]
		angle := math.Atan2(b.Y-a.Y, b.X-a.X) - math.Pi/2
		ring := make([]geom.ScenePoint, 0, 14)
		for j, center := range []geom.ScenePoint{b, a} {
			for k := 0; k <= 6; k++ {
				if a == b && k == 6 {
					continue
				}
				sin, cos := math.Sincos(angle + float64(j*6+k)*math.Pi/6)
				ring = append(ring, geom.ScenePoint{X: center.X + s.Radius*cos, Y: center.Y + s.Radius*sin})
			}
		}
		parts = append(parts, geom.Polygon{Outer: ring})
	}
	merged, err := geom.UnionPolygons(parts)
	if err != nil {
		return geom.Polygon{}, err
	}
	if len(merged) != 1 {
		return geom.Polygon{}, geom.ErrInvalidGeometry
	}
	return merged[0], nil
}

func editAreaGeometry(floor board.Floor, command Command, generateID board.ComponentIDGenerator) (board.Floor, bool, error) {
	kind, op := command.AreaKind, command.AreaOperation
	if kind != "render" && kind != "movement" {
		return floor, false, geom.ErrInvalidGeometry
	}
	old := areaComponents(floor, kind)
	// Commands paint walkability. Subtracting it adds to the blocked set,
	// including the very first stroke on an otherwise open floor.
	if kind == "movement" && floor.WalkableMode != board.WalkableModeRestricted {
		switch op {
		case "subtract":
			op = "add"
		case "add":
			op = "subtract"
		}
	}
	var next []geom.WalkableComponent
	var err error
	var changed bool
	switch op {
	case "clear":
		return setAreaComponents(floor, kind, nil, true), len(old) > 0 || kind == "render" && floor.RenderBounds != nil || kind == "movement" && floor.WalkableMode != board.WalkableModeExclude, nil
	case "moveVertex", "insertVertex", "deleteVertex":
		index := command.AreaComponentIndex
		if index < 0 || index >= len(old) {
			return floor, false, geom.ErrInvalidGeometry
		}
		polygon := old[index].Polygon
		polygon.Holes = append([][]geom.ScenePoint(nil), polygon.Holes...)
		ringIndex := command.AreaRingIndex
		if ringIndex < 0 || ringIndex > len(polygon.Holes) {
			return floor, false, geom.ErrInvalidGeometry
		}
		ring := polygon.Outer
		if ringIndex > 0 {
			ring = polygon.Holes[ringIndex-1]
		}
		ring = append([]geom.ScenePoint(nil), ring...)
		vertex := command.AreaVertexIndex
		if vertex < 0 || vertex > len(ring) || (op != "insertVertex" && vertex == len(ring)) {
			return floor, false, geom.ErrInvalidGeometry
		}
		if op == "deleteVertex" {
			if len(ring) <= 3 {
				return floor, false, geom.ErrInvalidGeometry
			}
			ring = append(ring[:vertex], ring[vertex+1:]...)
		} else {
			if command.AreaPoint == nil {
				return floor, false, geom.ErrInvalidGeometry
			}
			if op == "insertVertex" {
				ring = append(ring, geom.ScenePoint{})
				copy(ring[vertex+1:], ring[vertex:])
			}
			ring[vertex] = *command.AreaPoint
		}
		if ringIndex == 0 {
			polygon.Outer = ring
		} else {
			polygon.Holes[ringIndex-1] = ring
		}
		normalized, e := geom.NormalizePolygon(polygon)
		if e != nil {
			return floor, false, e
		}
		remaining := append([]geom.WalkableComponent{}, old[:index]...)
		remaining = append(remaining, old[index+1:]...)
		next, _, err = board.AddWalkablePolygon(remaining, normalized, generateID)
		changed = true
	case "add", "subtract", "replace":
		var input geom.Polygon
		if command.AreaStroke != nil {
			if command.AreaPolygon != nil || op == "replace" || command.AreaFinishDraft {
				return floor, false, geom.ErrInvalidGeometry
			}
			input, err = command.AreaStroke.polygon()
			if err != nil {
				return floor, false, err
			}
		} else if command.AreaPolygon != nil {
			input = *command.AreaPolygon
		} else {
			return floor, false, geom.ErrInvalidGeometry
		}
		if op != "replace" {
			if err = geom.ValidateGeometryInputPolygon(input); err != nil {
				return floor, false, err
			}
		} else if _, ok := geom.PolygonVertexCountWithin(input, geom.MaxGeometryResultVertices); !ok {
			return floor, false, geom.ErrGeometryLimitExceeded
		}
		polygon, e := geom.NormalizePolygon(input)
		if e != nil {
			return floor, false, e
		}
		if op == "replace" {
			index := command.AreaComponentIndex
			if index < 0 || index >= len(old) {
				return floor, false, geom.ErrInvalidGeometry
			}
			remaining := append([]geom.WalkableComponent{}, old[:index]...)
			remaining = append(remaining, old[index+1:]...)
			next, _, err = board.AddWalkablePolygon(remaining, polygon, generateID)
			changed = true
		} else if op == "add" {
			next, changed, err = board.AddWalkablePolygon(old, polygon, generateID)
		} else {
			next, changed, err = board.SubtractWalkablePolygon(old, polygon, generateID)
		}
	default:
		return floor, false, geom.ErrInvalidGeometry
	}
	if err != nil {
		return floor, false, err
	}
	if !changed {
		return floor, false, nil
	}
	return setAreaComponents(floor, kind, next, false), true, nil
}

func validAreaDraft(kind string, draft *board.AreaDraft) bool {
	if kind != "render" && kind != "movement" {
		return false
	}
	if draft == nil {
		return true
	}
	if len(draft.Points) == 0 || len(draft.Points) > geom.MaxGeometryInputVertices || (draft.Operation != "add" && draft.Operation != "subtract") {
		return false
	}
	for _, point := range draft.Points {
		if _, err := geom.QuantizePoint(point); err != nil {
			return false
		}
	}
	return true
}

func withAreaDraft(floor board.Floor, kind string, draft *board.AreaDraft) board.Floor {
	drafts := make(map[string]board.AreaDraft, len(floor.AreaDrafts)+1)
	for key, value := range floor.AreaDrafts {
		drafts[key] = value
	}
	if draft == nil {
		delete(drafts, kind)
	} else {
		drafts[kind] = *draft
	}
	floor.AreaDrafts = drafts
	return floor
}

func validObstacleDraft(floor board.Floor, draft *board.ObstacleDraft, rules RulesetSnapshot) bool {
	if draft == nil {
		return true
	}
	if draft.Revision > floor.GeometryRevision || defs.ValidateID(draft.First) != nil || defs.ValidateID(draft.Last) != nil {
		return false
	}
	if len(draft.Anchors) > board.MaxObstaclePatchEntries {
		return false
	}
	for id, p := range draft.Anchors {
		if _, err := geom.QuantizePoint(p); err != nil || defs.ValidateID(id) != nil {
			return false
		}
	}
	if len(draft.Order) > 0 {
		if len(draft.Order) != len(draft.Segments) {
			return false
		}
		last := draft.First
		seen := map[string]bool{}
		for _, id := range draft.Order {
			edge, ok := draft.Segments[id]
			if !ok || seen[id] || edge.A != last {
				return false
			}
			last = edge.B
			seen[id] = true
		}
		if last != draft.Last {
			return false
		}
	}
	count := len(draft.Nodes) + len(draft.Segments)
	if draft.BasePatch != nil {
		count += len(draft.BasePatch.Nodes) + len(draft.BasePatch.Segments) + len(draft.BasePatch.Remove)
	}
	if count > board.MaxObstaclePatchEntries {
		return false
	}
	for key, p := range draft.Nodes {
		if _, err := geom.QuantizePoint(p); err != nil || defs.ValidateID(key) != nil {
			return false
		}
	}
	for key, e := range draft.Segments {
		if defs.ValidateID(key) != nil || validateObstacleReferences(e, rules) != nil {
			return false
		}
	}
	if draft.BasePatch != nil {
		for key, p := range draft.BasePatch.Nodes {
			if _, err := geom.QuantizePoint(p); err != nil || defs.ValidateID(key) != nil {
				return false
			}
		}
		for key, e := range draft.BasePatch.Segments {
			if defs.ValidateID(key) != nil || validateObstacleReferences(e, rules) != nil {
				return false
			}
		}
	}
	return true
}
