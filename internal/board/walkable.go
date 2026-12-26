package board

import (
	"sort"

	geom "planar/internal/geometry"
)

type ComponentIDGenerator func() string

func CommandWalkableAABB(bounds *WalkableBounds) (geom.AABB, error) {
	if bounds == nil || !validWalkableBounds(*bounds) {
		return geom.AABB{}, geom.ErrInvalidGeometry
	}
	result := geom.AABB{MinX: bounds.X, MinY: bounds.Y, MaxX: bounds.X + bounds.Width, MaxY: bounds.Y + bounds.Height}
	if !result.Valid() {
		return geom.AABB{}, geom.ErrInvalidGeometry
	}
	return result, nil
}

// addWalkableRect returns an atomic replacement for the component slice. It
// assumes stored components were normalized when accepted; only AABB-selected
// candidates enter the comparatively expensive clipping operation.
func AddWalkableRect(components []geom.WalkableComponent, rectangle geom.AABB, generateID ComponentIDGenerator) ([]geom.WalkableComponent, bool, error) {
	if !WalkableGeometryWithinLimits(components) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	added, err := geom.RectanglePolygon(rectangle)
	if err != nil {
		return nil, false, err
	}
	return AddWalkablePolygon(components, added, generateID)
}

func AddWalkablePolygon(components []geom.WalkableComponent, added geom.Polygon, generateID ComponentIDGenerator) ([]geom.WalkableComponent, bool, error) {
	if !WalkableGeometryWithinLimits(components) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	var err error
	addedBounds := geom.PolygonBounds(added)

	existingIDs := make(map[string]bool, len(components)+1)
	unaffected := make([]geom.WalkableComponent, 0, len(components))
	affected := make([]geom.WalkableComponent, 0, 4)
	for _, component := range components {
		if component.ID == "" || existingIDs[component.ID] || len(component.Polygon.Outer) < 3 {
			return nil, false, geom.ErrInvalidGeometry
		}
		existingIDs[component.ID] = true
		if geom.PolygonBounds(component.Polygon).Intersects(addedBounds) {
			normalized, err := geom.NormalizePolygon(component.Polygon)
			if err != nil {
				return nil, false, err
			}
			affected = append(affected, geom.WalkableComponent{ID: component.ID, Polygon: normalized})
		} else {
			unaffected = append(unaffected, component)
		}
	}

	inputs := make([]geom.Polygon, 0, len(affected)+1)
	for _, component := range affected {
		inputs = append(inputs, component.Polygon)
	}
	inputs = append(inputs, added)
	union, err := geom.UnionPolygons(inputs)
	if err != nil {
		return nil, false, err
	}
	if len(unaffected)+len(union) > geom.MaxWalkableComponents {
		return nil, false, geom.ErrGeometryLimitExceeded
	}

	result := append([]geom.WalkableComponent(nil), unaffected...)
	usedIDs := make(map[string]bool, len(existingIDs)+1)
	for _, component := range unaffected {
		usedIDs[component.ID] = true
	}
	for _, polygon := range union {
		componentID := matchingComponentID(polygon, affected, usedIDs)
		if componentID == "" {
			componentID, err = freshComponentID(generateID, existingIDs)
			if err != nil {
				return nil, false, err
			}
			existingIDs[componentID] = true
		}
		usedIDs[componentID] = true
		result = append(result, geom.WalkableComponent{ID: componentID, Polygon: polygon})
	}
	if !WalkableGeometryWithinLimits(result) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })

	if WalkableComponentSetsEqual(components, result) {
		return append([]geom.WalkableComponent(nil), components...), false, nil
	}
	return result, true, nil
}

// subtractWalkableRect applies one difference to every AABB candidate. A split
// keeps the old ID on the lexicographically first normalized piece; subsequent
// pieces receive fresh IDs. The input slice is never mutated.
func SubtractWalkableRect(components []geom.WalkableComponent, rectangle geom.AABB, generateID ComponentIDGenerator) ([]geom.WalkableComponent, bool, error) {
	if !WalkableGeometryWithinLimits(components) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	cut, err := geom.RectanglePolygon(rectangle)
	if err != nil {
		return nil, false, err
	}
	return SubtractWalkablePolygon(components, cut, generateID)
}

func SubtractWalkablePolygon(components []geom.WalkableComponent, cut geom.Polygon, generateID ComponentIDGenerator) ([]geom.WalkableComponent, bool, error) {
	if !WalkableGeometryWithinLimits(components) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	cutBounds := geom.PolygonBounds(cut)
	existingIDs, err := componentIDs(components)
	if err != nil {
		return nil, false, err
	}

	result := make([]geom.WalkableComponent, 0, len(components))
	for _, component := range components {
		if len(component.Polygon.Outer) < 3 {
			return nil, false, geom.ErrInvalidGeometry
		}
		if !geom.PolygonBounds(component.Polygon).Intersects(cutBounds) {
			result = append(result, component)
			continue
		}
		normalized, err := geom.NormalizePolygon(component.Polygon)
		if err != nil {
			return nil, false, err
		}
		pieces, err := geom.DifferencePolygons([]geom.Polygon{normalized}, []geom.Polygon{cut})
		if err != nil {
			return nil, false, err
		}
		for index, piece := range pieces {
			componentID := component.ID
			if index > 0 {
				componentID, err = freshComponentID(generateID, existingIDs)
				if err != nil {
					return nil, false, err
				}
				existingIDs[componentID] = true
			}
			result = append(result, geom.WalkableComponent{ID: componentID, Polygon: piece})
		}
	}
	if !WalkableGeometryWithinLimits(result) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	if WalkableComponentSetsEqual(components, result) {
		return append([]geom.WalkableComponent(nil), components...), false, nil
	}
	return result, true, nil
}

// moveWalkableComponent translates one complete polygon, including its holes,
// then unions it only with components near the destination. Tokens, assets and
// transitions are deliberately outside this pure geometry operation.
func MoveWalkableComponent(components []geom.WalkableComponent, componentID string, deltaX, deltaY float64) ([]geom.WalkableComponent, bool, error) {
	if !WalkableGeometryWithinLimits(components) || componentID == "" {
		return nil, false, geom.ErrInvalidGeometry
	}
	ids, err := componentIDs(components)
	if err != nil {
		return nil, false, err
	}
	if !ids[componentID] {
		return nil, false, geom.ErrInvalidGeometry
	}
	deltaX, err = geom.QuantizeCoordinate(deltaX)
	if err != nil {
		return nil, false, err
	}
	deltaY, err = geom.QuantizeCoordinate(deltaY)
	if err != nil {
		return nil, false, err
	}
	if deltaX == 0 && deltaY == 0 {
		return append([]geom.WalkableComponent(nil), components...), false, nil
	}

	var moved geom.WalkableComponent
	remaining := make([]geom.WalkableComponent, 0, len(components)-1)
	for _, component := range components {
		if component.ID == componentID {
			polygon, err := translatePolygon(component.Polygon, deltaX, deltaY)
			if err != nil {
				return nil, false, err
			}
			moved = geom.WalkableComponent{ID: component.ID, Polygon: polygon}
		} else {
			remaining = append(remaining, component)
		}
	}
	movedBounds := geom.PolygonBounds(moved.Polygon)
	unaffected := make([]geom.WalkableComponent, 0, len(remaining))
	affected := []geom.WalkableComponent{moved}
	for _, component := range remaining {
		if len(component.Polygon.Outer) < 3 {
			return nil, false, geom.ErrInvalidGeometry
		}
		if !geom.PolygonBounds(component.Polygon).Intersects(movedBounds) {
			unaffected = append(unaffected, component)
			continue
		}
		normalized, err := geom.NormalizePolygon(component.Polygon)
		if err != nil {
			return nil, false, err
		}
		affected = append(affected, geom.WalkableComponent{ID: component.ID, Polygon: normalized})
	}

	inputs := make([]geom.Polygon, len(affected))
	for index, component := range affected {
		inputs[index] = component.Polygon
	}
	union, err := geom.UnionPolygons(inputs)
	if err != nil {
		return nil, false, err
	}
	result := append([]geom.WalkableComponent(nil), unaffected...)
	usedIDs := make(map[string]bool, len(components))
	for _, component := range unaffected {
		usedIDs[component.ID] = true
	}
	for _, polygon := range union {
		resultID := matchingMovedComponentID(polygon, affected, usedIDs)
		if resultID == "" {
			return nil, false, geom.ErrInvalidGeometry
		}
		usedIDs[resultID] = true
		result = append(result, geom.WalkableComponent{ID: resultID, Polygon: polygon})
	}
	if !WalkableGeometryWithinLimits(result) {
		return nil, false, geom.ErrGeometryLimitExceeded
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, true, nil
}

func translatePolygon(polygon geom.Polygon, deltaX, deltaY float64) (geom.Polygon, error) {
	translated := geom.Polygon{
		Outer: make([]geom.ScenePoint, len(polygon.Outer)),
		Holes: make([][]geom.ScenePoint, len(polygon.Holes)),
	}
	for index, point := range polygon.Outer {
		translated.Outer[index] = geom.ScenePoint{X: point.X + deltaX, Y: point.Y + deltaY}
	}
	for holeIndex, hole := range polygon.Holes {
		translated.Holes[holeIndex] = make([]geom.ScenePoint, len(hole))
		for pointIndex, point := range hole {
			translated.Holes[holeIndex][pointIndex] = geom.ScenePoint{X: point.X + deltaX, Y: point.Y + deltaY}
		}
	}
	return geom.NormalizePolygon(translated)
}

func DeleteWalkableComponent(components []geom.WalkableComponent, componentID string) ([]geom.WalkableComponent, bool, error) {
	if !WalkableGeometryWithinLimits(components) || componentID == "" {
		return nil, false, geom.ErrInvalidGeometry
	}
	if _, err := componentIDs(components); err != nil {
		return nil, false, err
	}
	result := make([]geom.WalkableComponent, 0, len(components))
	found := false
	for _, component := range components {
		if component.ID == componentID {
			found = true
			continue
		}
		result = append(result, component)
	}
	if !found {
		return nil, false, geom.ErrInvalidGeometry
	}
	return result, true, nil
}

func ValidWalkableMode(mode string) bool {
	return mode == WalkableModeUnrestricted || mode == WalkableModeRestricted || mode == WalkableModeExclude
}

func SetWalkableMode(floor Floor, mode string) (Floor, bool, error) {
	if !ValidWalkableMode(mode) {
		return floor, false, geom.ErrInvalidGeometry
	}
	if floor.WalkableMode == mode {
		return floor, false, nil
	}
	floor.WalkableMode = mode
	return floor, true, nil
}

func matchingMovedComponentID(polygon geom.Polygon, affected []geom.WalkableComponent, used map[string]bool) string {
	exact := make([]string, 0, 2)
	absorbed := make([]string, 0, len(affected))
	for _, component := range affected {
		if used[component.ID] {
			continue
		}
		if PolygonsEqual(component.Polygon, polygon) {
			exact = append(exact, component.ID)
			continue
		}
		if polygonHasStrictlyInteriorPoint(polygon, component.Polygon) {
			absorbed = append(absorbed, component.ID)
		}
	}
	if len(exact) > 0 {
		exact = append(exact, absorbed...)
		sort.Strings(exact)
		return exact[0]
	}
	return matchingComponentID(polygon, affected, used)
}

func polygonHasStrictlyInteriorPoint(container, candidate geom.Polygon) bool {
	points := make([]geom.ScenePoint, 0, len(candidate.Outer)*2)
	for index, point := range candidate.Outer {
		next := candidate.Outer[(index+1)%len(candidate.Outer)]
		points = append(points, point, geom.ScenePoint{X: (point.X + next.X) / 2, Y: (point.Y + next.Y) / 2})
	}
	for _, point := range points {
		if geom.RingLocation(container.Outer, point) != geom.PointInside {
			continue
		}
		insideHole := false
		for _, hole := range container.Holes {
			if geom.RingLocation(hole, point) != geom.PointOutside {
				insideHole = true
				break
			}
		}
		if !insideHole {
			return true
		}
	}
	return false
}

func componentIDs(components []geom.WalkableComponent) (map[string]bool, error) {
	ids := make(map[string]bool, len(components)+1)
	for _, component := range components {
		if component.ID == "" || ids[component.ID] {
			return nil, geom.ErrInvalidGeometry
		}
		ids[component.ID] = true
	}
	return ids, nil
}

func walkableVertexCount(components []geom.WalkableComponent) int {
	total := 0
	for _, component := range components {
		total += len(component.Polygon.Outer) + geom.RingVertexCount(component.Polygon.Holes)
	}
	return total
}

func WalkableGeometryWithinLimits(components []geom.WalkableComponent) bool {
	if len(components) > geom.MaxWalkableComponents {
		return false
	}
	total := 0
	for _, component := range components {
		count, ok := geom.PolygonVertexCountWithin(component.Polygon, geom.MaxGeometryResultVertices-total)
		if !ok {
			return false
		}
		total += count
	}
	return true
}

func matchingComponentID(polygon geom.Polygon, affected []geom.WalkableComponent, used map[string]bool) string {
	for _, component := range affected {
		if !used[component.ID] && PolygonsEqual(component.Polygon, polygon) {
			return component.ID
		}
	}
	candidates := make([]string, 0, len(affected))
	for _, component := range affected {
		if !used[component.ID] && geom.PointInPolygon(polygon, component.Polygon.Outer[0]) {
			candidates = append(candidates, component.ID)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.Strings(candidates)
	return candidates[0]
}

func freshComponentID(generateID ComponentIDGenerator, existing map[string]bool) (string, error) {
	if generateID == nil {
		return "", geom.ErrInvalidGeometry
	}
	for range 16 {
		candidate := generateID()
		if candidate != "" && !existing[candidate] {
			return candidate, nil
		}
	}
	return "", geom.ErrInvalidGeometry
}

func WalkableComponentSetsEqual(a, b []geom.WalkableComponent) bool {
	if len(a) != len(b) {
		return false
	}
	byID := make(map[string]geom.Polygon, len(a))
	for _, component := range a {
		byID[component.ID] = component.Polygon
	}
	for _, component := range b {
		polygon, ok := byID[component.ID]
		if !ok || !PolygonsEqual(polygon, component.Polygon) {
			return false
		}
	}
	return true
}

func PolygonsEqual(a, b geom.Polygon) bool {
	if !ringsEqual(a.Outer, b.Outer) || len(a.Holes) != len(b.Holes) {
		return false
	}
	for i := range a.Holes {
		if !ringsEqual(a.Holes[i], b.Holes[i]) {
			return false
		}
	}
	return true
}

func ringsEqual(a, b []geom.ScenePoint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !geom.SamePoint(a[i], b[i]) {
			return false
		}
	}
	return true
}
