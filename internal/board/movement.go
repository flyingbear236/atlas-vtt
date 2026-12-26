package board

import (
	"math"
	"sort"

	geom "planar/internal/geometry"
)

const segmentParameterEpsilon = 1e-9

func WalkableAllowsPoint(floor Floor, point geom.ScenePoint) bool {
	if floor.WalkableMode == WalkableModeUnrestricted {
		return true
	}
	if floor.WalkableMode == WalkableModeExclude {
		for _, component := range floor.WalkableComponents {
			if insideExclusion(component.Polygon, point) {
				return false
			}
		}
		return true
	}
	if floor.WalkableMode != WalkableModeRestricted || len(floor.WalkableComponents) == 0 {
		return false
	}
	for _, component := range floor.WalkableComponents {
		if geom.PointInPolygon(component.Polygon, point) {
			return true
		}
	}
	return false
}

// Contour edges remain usable for sliding and as navigation waypoints.
func insideExclusion(polygon geom.Polygon, point geom.ScenePoint) bool {
	if geom.RingLocation(polygon.Outer, point) != geom.PointInside {
		return false
	}
	for _, hole := range polygon.Holes {
		if geom.RingLocation(hole, point) != geom.PointOutside {
			return false
		}
	}
	return true
}

func SegmentEntersExclusion(from, to geom.ScenePoint, polygon geom.Polygon) bool {
	if insideExclusion(polygon, from) || insideExclusion(polygon, to) {
		return true
	}
	if geom.SamePoint(from, to) {
		return false
	}
	parameters := appendRingIntersectionParameters([]float64{0, 1}, from, to, polygon.Outer)
	for _, hole := range polygon.Holes {
		parameters = appendRingIntersectionParameters(parameters, from, to, hole)
	}
	sort.Float64s(parameters)
	parameters = UniqueParameters(parameters)
	for i, t := range parameters[1:] {
		if insideExclusion(polygon, InterpolatePoint(from, to, (parameters[i]+t)/2)) {
			return true
		}
	}
	return false
}

func segmentContainedInPolygon(from, to geom.ScenePoint, polygon geom.Polygon) bool {
	return SegmentContainedInPolygonUnion(from, to, []geom.Polygon{polygon})
}

// segmentContainedInPolygonUnion splits a segment at every boundary crossing
// and tests each open interval. This catches holes, concave notches and gaps;
// testing endpoints alone would miss all three.
func SegmentContainedInPolygonUnion(from, to geom.ScenePoint, polygons []geom.Polygon) bool {
	if len(polygons) == 0 || len(polygonOwnersAt(polygons, from)) == 0 || len(polygonOwnersAt(polygons, to)) == 0 {
		return false
	}
	if geom.SamePoint(from, to) {
		return true
	}

	parameters := []float64{0, 1}
	for _, polygon := range polygons {
		parameters = appendRingIntersectionParameters(parameters, from, to, polygon.Outer)
		for _, hole := range polygon.Holes {
			parameters = appendRingIntersectionParameters(parameters, from, to, hole)
		}
	}
	sort.Float64s(parameters)
	parameters = UniqueParameters(parameters)

	var previousOwners []int
	for i := 0; i+1 < len(parameters); i++ {
		if parameters[i+1]-parameters[i] <= segmentParameterEpsilon {
			continue
		}
		midpoint := InterpolatePoint(from, to, (parameters[i]+parameters[i+1])/2)
		owners := polygonOwnersAt(polygons, midpoint)
		if len(owners) == 0 {
			return false
		}
		if len(previousOwners) > 0 && !ownerSetsConnect(previousOwners, owners, polygons) {
			// Components touching only at a point do not form a passage.
			return false
		}
		previousOwners = owners
	}
	return true
}

func appendRingIntersectionParameters(parameters []float64, from, to geom.ScenePoint, ring []geom.ScenePoint) []float64 {
	for i, start := range ring {
		parameters = append(parameters, segmentEdgeParameters(from, to, start, ring[(i+1)%len(ring)])...)
	}
	return parameters
}

func segmentEdgeParameters(a, b, c, d geom.ScenePoint) []float64 {
	rx, ry := b.X-a.X, b.Y-a.Y
	sx, sy := d.X-c.X, d.Y-c.Y
	denominator := rx*sy - ry*sx
	qx, qy := c.X-a.X, c.Y-a.Y
	if math.Abs(denominator) > segmentParameterEpsilon {
		t := (qx*sy - qy*sx) / denominator
		u := (qx*ry - qy*rx) / denominator
		if t >= -segmentParameterEpsilon && t <= 1+segmentParameterEpsilon && u >= -segmentParameterEpsilon && u <= 1+segmentParameterEpsilon {
			return []float64{min(1, max(0, t))}
		}
		return nil
	}
	if math.Abs(qx*ry-qy*rx) > segmentParameterEpsilon {
		return nil
	}
	lengthSquared := rx*rx + ry*ry
	if lengthSquared == 0 {
		return nil
	}
	t0 := ((c.X-a.X)*rx + (c.Y-a.Y)*ry) / lengthSquared
	t1 := ((d.X-a.X)*rx + (d.Y-a.Y)*ry) / lengthSquared
	result := make([]float64, 0, 2)
	for _, value := range []float64{t0, t1} {
		if value >= -segmentParameterEpsilon && value <= 1+segmentParameterEpsilon {
			result = append(result, min(1, max(0, value)))
		}
	}
	return result
}

func UniqueParameters(sorted []float64) []float64 {
	result := sorted[:0]
	for _, value := range sorted {
		if len(result) == 0 || value-result[len(result)-1] > segmentParameterEpsilon {
			result = append(result, value)
		}
	}
	return result
}

func InterpolatePoint(from, to geom.ScenePoint, parameter float64) geom.ScenePoint {
	return geom.ScenePoint{X: from.X + (to.X-from.X)*parameter, Y: from.Y + (to.Y-from.Y)*parameter}
}

func polygonOwnersAt(polygons []geom.Polygon, point geom.ScenePoint) []int {
	owners := make([]int, 0, 1)
	for i, polygon := range polygons {
		if geom.PointInPolygon(polygon, point) {
			owners = append(owners, i)
		}
	}
	return owners
}

func ownerSetsConnect(previous, next []int, polygons []geom.Polygon) bool {
	for _, left := range previous {
		for _, right := range next {
			if left == right || polygonsShareBoundarySegment(polygons[left], polygons[right]) {
				return true
			}
		}
	}
	return false
}

func polygonsShareBoundarySegment(left, right geom.Polygon) bool {
	leftRings := append([][]geom.ScenePoint{left.Outer}, left.Holes...)
	rightRings := append([][]geom.ScenePoint{right.Outer}, right.Holes...)
	for _, a := range leftRings {
		for i, a0 := range a {
			a1 := a[(i+1)%len(a)]
			for _, b := range rightRings {
				for j, b0 := range b {
					if collinearOverlapHasLength(a0, a1, b0, b[(j+1)%len(b)]) {
						return true
					}
				}
			}
		}
	}
	return false
}

func collinearOverlapHasLength(a, b, c, d geom.ScenePoint) bool {
	ga, gb, gc, gd := geom.PointGrid(a), geom.PointGrid(b), geom.PointGrid(c), geom.PointGrid(d)
	if geom.Cross(ga, gb, gc) != 0 || geom.Cross(ga, gb, gd) != 0 {
		return false
	}
	if abs64(gb.X-ga.X) >= abs64(gb.Y-ga.Y) {
		return min(gb.X, ga.X) < max(gc.X, gd.X) && min(gc.X, gd.X) < max(gb.X, ga.X)
	}
	return min(gb.Y, ga.Y) < max(gc.Y, gd.Y) && min(gc.Y, gd.Y) < max(gb.Y, ga.Y)
}

func abs64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}
