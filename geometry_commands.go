package main

import (
	"fmt"
)

func setRenderBounds(floor Floor, input *Polygon) (Floor, bool, error) {
	if input == nil || len(input.Holes) != 0 {
		return floor, false, errInvalidGeometry
	}
	if err := validateGeometryInputPolygon(*input); err != nil {
		return floor, false, err
	}
	polygon, err := normalizePolygon(*input)
	if err != nil {
		return floor, false, err
	}
	if floor.RenderBounds != nil && len(floor.RenderBoundsExtra) == 0 && polygonsEqual(*floor.RenderBounds, polygon) {
		return floor, false, nil
	}
	floor.RenderBounds = &polygon
	floor.RenderBoundsExtra = nil
	return floor, true, nil
}

func clearRenderBounds(floor Floor) (Floor, bool, error) {
	if floor.RenderBounds == nil {
		return floor, false, nil
	}
	floor.RenderBounds = nil
	floor.RenderBoundsExtra = nil
	return floor, true, nil
}

// A nil primary polygon means unrestricted. An explicitly empty primary
// polygon means the last visible component was subtracted.
func renderPolygons(floor Floor) []Polygon {
	if floor.RenderBounds == nil || len(floor.RenderBounds.Outer) == 0 {
		return nil
	}
	if len(floor.RenderBoundsExtra) == 0 {
		return []Polygon{*floor.RenderBounds}
	}
	return append([]Polygon{*floor.RenderBounds}, floor.RenderBoundsExtra...)
}
func renderAllowsPoint(floor Floor, point ScenePoint) bool {
	if floor.RenderBounds == nil {
		return true
	}
	if len(floor.RenderBounds.Outer) == 0 {
		return false
	}
	if pointInPolygon(*floor.RenderBounds, point) {
		return true
	}
	for _, p := range floor.RenderBoundsExtra {
		if pointInPolygon(p, point) {
			return true
		}
	}
	return false
}

func renderAllowsToken(floor Floor, token Token) bool {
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

func renderAllowsElement(floor Floor, element SceneElement) bool {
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

func areaComponents(floor Floor, kind string) []WalkableComponent {
	if kind == "movement" {
		return floor.WalkableComponents
	}
	result := []WalkableComponent{}
	for i, p := range renderPolygons(floor) {
		result = append(result, WalkableComponent{ID: fmt.Sprintf("%06d", i), Polygon: p})
	}
	return result
}
func setAreaComponents(floor Floor, kind string, components []WalkableComponent, unrestricted bool) Floor {
	if kind == "movement" {
		wasEmpty := len(floor.WalkableComponents) == 0
		floor.WalkableComponents = append([]WalkableComponent{}, components...)
		if unrestricted {
			floor.WalkableMode = walkableModeUnrestricted
		} else if wasEmpty && len(components) > 0 {
			floor.WalkableMode = walkableModeRestricted
		}
		return floor
	}
	floor.RenderBoundsExtra = nil
	floor.RenderBounds = nil
	if !unrestricted {
		empty := Polygon{Outer: []ScenePoint{}}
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
func editAreaGeometry(floor Floor, command Command, generateID componentIDGenerator) (Floor, bool, error) {
	kind, op := command.AreaKind, command.AreaOperation
	if kind != "render" && kind != "movement" {
		return floor, false, errInvalidGeometry
	}
	old := areaComponents(floor, kind)
	var next []WalkableComponent
	var err error
	var changed bool
	switch op {
	case "clear":
		return setAreaComponents(floor, kind, nil, true), len(old) > 0 || kind == "render" && floor.RenderBounds != nil || kind == "movement" && floor.WalkableMode != walkableModeUnrestricted, nil
	case "moveVertex", "insertVertex", "deleteVertex":
		index := command.AreaComponentIndex
		if index < 0 || index >= len(old) {
			return floor, false, errInvalidGeometry
		}
		polygon := old[index].Polygon
		polygon.Holes = append([][]ScenePoint(nil), polygon.Holes...)
		ringIndex := command.AreaRingIndex
		if ringIndex < 0 || ringIndex > len(polygon.Holes) {
			return floor, false, errInvalidGeometry
		}
		ring := polygon.Outer
		if ringIndex > 0 {
			ring = polygon.Holes[ringIndex-1]
		}
		ring = append([]ScenePoint(nil), ring...)
		vertex := command.AreaVertexIndex
		if vertex < 0 || vertex > len(ring) || (op != "insertVertex" && vertex == len(ring)) {
			return floor, false, errInvalidGeometry
		}
		if op == "deleteVertex" {
			if len(ring) <= 3 {
				return floor, false, errInvalidGeometry
			}
			ring = append(ring[:vertex], ring[vertex+1:]...)
		} else {
			if command.AreaPoint == nil {
				return floor, false, errInvalidGeometry
			}
			if op == "insertVertex" {
				ring = append(ring, ScenePoint{})
				copy(ring[vertex+1:], ring[vertex:])
			}
			ring[vertex] = *command.AreaPoint
		}
		if ringIndex == 0 {
			polygon.Outer = ring
		} else {
			polygon.Holes[ringIndex-1] = ring
		}
		normalized, e := normalizePolygon(polygon)
		if e != nil {
			return floor, false, e
		}
		remaining := append([]WalkableComponent{}, old[:index]...)
		remaining = append(remaining, old[index+1:]...)
		next, _, err = addWalkablePolygon(remaining, normalized, generateID)
		changed = true
	case "add", "subtract", "replace":
		if command.AreaPolygon == nil {
			return floor, false, errInvalidGeometry
		}
		input := *command.AreaPolygon
		if op != "replace" {
			if err = validateGeometryInputPolygon(input); err != nil {
				return floor, false, err
			}
		} else if _, ok := polygonVertexCountWithin(input, maxGeometryResultVertices); !ok {
			return floor, false, errGeometryLimitExceeded
		}
		polygon, e := normalizePolygon(input)
		if e != nil {
			return floor, false, e
		}
		if op == "replace" {
			index := command.AreaComponentIndex
			if index < 0 || index >= len(old) {
				return floor, false, errInvalidGeometry
			}
			remaining := append([]WalkableComponent{}, old[:index]...)
			remaining = append(remaining, old[index+1:]...)
			next, _, err = addWalkablePolygon(remaining, polygon, generateID)
			changed = true
		} else if op == "add" {
			next, changed, err = addWalkablePolygon(old, polygon, generateID)
		} else {
			next, changed, err = subtractWalkablePolygon(old, polygon, generateID)
		}
	default:
		return floor, false, errInvalidGeometry
	}
	if err != nil {
		return floor, false, err
	}
	if !changed {
		return floor, false, nil
	}
	return setAreaComponents(floor, kind, next, false), true, nil
}

// Open chains are editor data only. They never enter collision or visibility.
type AreaDraft struct {
	Points    []ScenePoint `json:"points"`
	Operation string       `json:"operation"`
}

func validAreaDraft(kind string, draft *AreaDraft) bool {
	if kind != "render" && kind != "movement" {
		return false
	}
	if draft == nil {
		return true
	}
	if len(draft.Points) == 0 || len(draft.Points) > maxGeometryInputVertices || (draft.Operation != "add" && draft.Operation != "subtract") {
		return false
	}
	for _, point := range draft.Points {
		if _, err := quantizePoint(point); err != nil {
			return false
		}
	}
	return true
}
func withAreaDraft(floor Floor, kind string, draft *AreaDraft) Floor {
	drafts := make(map[string]AreaDraft, len(floor.AreaDrafts)+1)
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

// A wall draft is persisted separately so a closed contour can still orient
// all of its directed edges together at commit time.
type ObstacleDraft struct {
	Revision  uint64                     `json:"revision"`
	First     string                     `json:"first"`
	Last      string                     `json:"last"`
	Nodes     map[string]ScenePoint      `json:"nodes"`
	Segments  map[string]ObstacleSegment `json:"segments"`
	BasePatch *ObstaclePatch             `json:"basePatch,omitempty"`
}

func validObstacleDraft(floor Floor, draft *ObstacleDraft, rules RulesetSnapshot) bool {
	if draft == nil {
		return true
	}
	if draft.Revision != floor.GeometryRevision || validateID(draft.First) != nil || validateID(draft.Last) != nil {
		return false
	}
	count := len(draft.Nodes) + len(draft.Segments)
	if draft.BasePatch != nil {
		count += len(draft.BasePatch.Nodes) + len(draft.BasePatch.Segments) + len(draft.BasePatch.Remove)
	}
	if count > maxObstaclePatchEntries {
		return false
	}
	for key, p := range draft.Nodes {
		if _, err := quantizePoint(p); err != nil || validateID(key) != nil {
			return false
		}
	}
	for key, e := range draft.Segments {
		if validateID(key) != nil || validateObstacleReferences(e, rules) != nil {
			return false
		}
	}
	if draft.BasePatch != nil {
		for key, p := range draft.BasePatch.Nodes {
			if _, err := quantizePoint(p); err != nil || validateID(key) != nil {
				return false
			}
		}
		for key, e := range draft.BasePatch.Segments {
			if validateID(key) != nil || validateObstacleReferences(e, rules) != nil {
				return false
			}
		}
	}
	return true
}
