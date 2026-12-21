package server

import (
	"math"
	"math/bits"
	"slices"

	geom "planar/internal/geometry"
)

const (
	fogGridEpsilon      = 1e-9
	fogScanLimit        = 65536
	fogCellEdgeLimit    = 64
	fogDetailLOSMax     = 8192
	fogDetailPointLimit = 1 << 18
)

// Coordinates in the scan are measured in fog cells. Boundary segments are
// indexed by the cells they touch, including both sides of a grid line.
type fogSegment struct{ a, b geom.ScenePoint }

type fogScanRow struct {
	contour, bounds []int
	left, right     int // conservative span of the entire contour in this slab
}

type fogBoundaryTile struct {
	rows  [64]uint64
	heads map[int]int
}

type fogBoundaryLink struct{ segment, next int }

type fogScan struct {
	minX, minY, maxX, maxY       int
	step                         float64
	eye                          *visionEye
	bounded, limited, radial     bool
	visits, detailLOS, pointWork int
	rows                         []fogScanRow
	segments                     []fogSegment
	links                        []fogBoundaryLink
	tiles                        map[fogCoord]*fogBoundaryTile
	sheet                        fogSheet
}

func newFogScan(o fogObservation, contour []geom.ScenePoint, render []geom.Polygon, radius int, sheet fogSheet) *fogScan {
	step, eye := o.audience.grid.Step, o.eye
	x, y := int(math.Floor(eye.key.center.X/step)), int(math.Floor(eye.key.center.Y/step))
	// Keep the eye and all candidate cells in the obstacle query. Any
	// blocker between them must intersect this box, even for a narrow cone.
	box := geom.PolygonBounds(geom.Polygon{Outer: contour})
	left, right := fogTouchedRange(box.MinX/step, box.MaxX/step)
	top, bottom := fogTouchedRange(box.MinY/step, box.MaxY/step)
	scan := &fogScan{
		minX: max(x-radius, min(x, left)), maxX: min(x+radius, max(x, right)),
		minY: max(y-radius, min(y, top)), maxY: min(y+radius, max(y, bottom)),
		step: step, eye: eye, bounded: o.bounds.RenderBounds != nil,
		tiles: make(map[fogCoord]*fogBoundaryTile), sheet: sheet, radial: true,
	}
	scan.rows = make([]fogScanRow, scan.maxY-scan.minY+1)
	for i := range scan.rows {
		scan.rows[i].left, scan.rows[i].right = scan.maxX+1, scan.minX-1
	}
	scan.ring(contour, false)
	for _, poly := range render {
		scan.ring(poly.Outer, true)
		for _, hole := range poly.Holes {
			scan.ring(hole, true)
		}
	}
	opacity := eye.key.opacity
	scan.shadows(&opacity.floor.vision)
	scan.shadows(&opacity.index)
	return scan
}

func (s *fogScan) ring(ring []geom.ScenePoint, bounds bool) {
	if len(ring) < 3 || s.limited {
		return
	}
	a := ring[len(ring)-1]
	eye := s.eye.key.center
	for _, b := range ring {
		// Only prune endpoint rays if the eye is on the interior side
		// of every contour edge (in the kernel of this polygon).
		if !bounds && obstacleDeterminant(a.X-eye.X, a.Y-eye.Y, b.X-eye.X, b.Y-eye.Y) < 0 {
			s.radial = false
		}
		s.segment(a, b, true, bounds)
		a = b
		if s.limited {
			break
		}
	}
}

func (s *fogScan) shadows(index *obstacleIndex) {
	if s.limited {
		return
	}
	eye := s.eye.key.center
	// Any blocker before a point in the scan intersects this rectangle.
	bounds := geom.AABB{MinX: float64(s.minX) * s.step, MaxX: float64(s.maxX+1) * s.step,
		MinY: float64(s.minY) * s.step, MaxY: float64(s.maxY+1) * s.step}
	distance := math.Hypot(bounds.MaxX-bounds.MinX, bounds.MaxY-bounds.MinY)
	// Connected walls cast just one ray per shared vertex.
	projected := make(map[geom.ScenePoint]struct{})
	index.within(bounds, func(e obstacleEdge) {
		if s.limited || !index.allowsRay(e, eye) ||
			obstacleDeterminant(e[2]-e[0], e[3]-e[1], eye.X-e[0], eye.Y-e[1]) == 0 {
			return
		}
		a, b := geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
		s.segment(a, b, false, false)
		for _, p := range [2]geom.ScenePoint{a, b} {
			if _, seen := projected[p]; seen {
				continue
			}
			projected[p] = struct{}{}
			// A radial contour starts at the eye along each direction.
			// A shadow starting outside it cannot enter it farther out.
			if s.radial && !s.shadowCandidate(p) {
				continue
			}
			dx, dy := p.X-eye.X, p.Y-eye.Y
			scale := distance / math.Hypot(dx, dy)
			s.segment(p, geom.ScenePoint{X: p.X + dx*scale, Y: p.Y + dy*scale}, false, false)
		}
	})
}

func (s *fogScan) shadowCandidate(p geom.ScenePoint) bool {
	x, y := p.X/s.step, p.Y/s.step
	if y < float64(s.minY) || y >= float64(s.maxY+1) {
		return false
	}
	row := &s.rows[int(math.Floor(y))-s.minY]
	if x < float64(row.left) || x >= float64(row.right+1) {
		return false
	}
	// Reserve at least three quarters of the point budget for cell
	// details. When pruning becomes expensive, just keep the ray.
	if s.pointWork+len(row.contour) > fogDetailPointLimit/4 {
		return true
	}
	s.pointWork += len(row.contour)
	return s.inside(row.contour, x, y)
}

func (s *fogScan) spend() bool {
	if s.visits >= fogScanLimit {
		s.limited = true
		return false
	}
	s.visits++
	return true
}

func (s *fogScan) segment(a, b geom.ScenePoint, ring, bounds bool) {
	if a == b || s.limited || !s.spend() {
		return
	}
	seg := fogSegment{geom.ScenePoint{X: a.X / s.step, Y: a.Y / s.step}, geom.ScenePoint{X: b.X / s.step, Y: b.Y / s.step}}
	lo, hi := fogTouchedRange(seg.a.Y, seg.b.Y)
	lo, hi = max(lo, s.minY), min(hi, s.maxY)
	if lo > hi {
		return
	}
	id := len(s.segments)
	s.segments = append(s.segments, seg)
	for y := lo; y <= hi; y++ {
		if !s.spend() {
			return
		}
		row := &s.rows[y-s.minY]
		if ring && a.Y != b.Y {
			if bounds {
				row.bounds = append(row.bounds, id)
			} else {
				row.contour = append(row.contour, id)
			}
		}
		left, right := seg.columns(y)
		if ring && !bounds {
			row.left, row.right = min(row.left, left), max(row.right, right)
		} else {
			// Keep every crossing for parity above, but skip boundary work
			// outside the contour, including rays behind intervening walls.
			left, right = max(left, row.left), min(right, row.right)
		}
		right = min(right, s.maxX)
		for x := max(left, s.minX); x <= right; {
			if !s.spend() {
				return
			}
			coord := fogCoord{x >> 6, y >> 6}
			end := min(right, (coord.X<<6)+63)
			var known uint64
			if block := s.sheet[coord]; block != nil {
				known = block.rows[y&63]
			}
			unknown := (^uint64(0) << (x & 63)) & (^uint64(0) >> (63 - (end & 63))) &^ known
			// Charge the geometric traversal consistently on repeat views,
			// while allocating links only for cells that still need them.
			s.visits += end - x + 1
			if s.visits > fogScanLimit {
				s.limited = true
				return
			}
			x = end + 1
			if unknown == 0 {
				continue
			}
			tile := s.tiles[coord]
			if tile == nil {
				tile = &fogBoundaryTile{heads: make(map[int]int)}
				s.tiles[coord] = tile
			}
			tile.rows[y&63] |= unknown
			for unknown != 0 {
				cell := (y&63)*64 + bits.TrailingZeros64(unknown)
				unknown &= unknown - 1
				s.links = append(s.links, fogBoundaryLink{id, tile.heads[cell]})
				tile.heads[cell] = len(s.links)
			}
		}
	}
}

func fogTouchedRange(a, b float64) (int, int) {
	return int(math.Floor(min(a, b) - fogGridEpsilon)), int(math.Floor(max(a, b) + fogGridEpsilon))
}

// Supercover by horizontal slabs, with work proportional to the length on
// the grid. Horizontal segments on a grid line visit both adjacent rows.
func (e fogSegment) columns(row int) (int, int) {
	dy := e.b.Y - e.a.Y
	if dy == 0 {
		return fogTouchedRange(e.a.X, e.b.X)
	}
	t, u := (float64(row)-fogGridEpsilon-e.a.Y)/dy, (float64(row+1)+fogGridEpsilon-e.a.Y)/dy
	lo, hi := max(0, min(t, u)), min(1, max(t, u))
	dx := e.b.X - e.a.X
	return fogTouchedRange(e.a.X+dx*lo, e.a.X+dx*hi)
}

func (e fogSegment) crossing(y float64) (float64, bool) {
	if (e.a.Y > y) == (e.b.Y > y) {
		return 0, false
	}
	return e.a.X + (y-e.a.Y)*(e.b.X-e.a.X)/(e.b.Y-e.a.Y), true
}

func (s *fogScan) cuts(dst []float64, ids []int, y float64) []float64 {
	dst = dst[:0]
	for _, id := range ids {
		if x, ok := s.segments[id].crossing(y); ok {
			dst = append(dst, x)
		}
	}
	slices.Sort(dst)
	return dst
}

func (s *fogScan) inside(ids []int, x, y float64) bool {
	inside := false
	for _, id := range ids {
		if crossing, ok := s.segments[id].crossing(y); ok && x < crossing {
			inside = !inside
		}
	}
	return inside
}

func (s *fogScan) visible(x, y float64) bool {
	row := s.rows[int(math.Floor(y))-s.minY]
	s.pointWork += 1 + len(row.contour) + len(row.bounds)
	if s.pointWork >= fogDetailPointLimit || s.detailLOS >= fogDetailLOSMax {
		s.limited = true
		return false
	}
	if !s.inside(row.contour, x, y) || s.bounded && !s.inside(row.bounds, x, y) {
		return false
	}
	s.detailLOS++
	return s.eye.sees(geom.ScenePoint{X: x * s.step, Y: y * s.step})
}

func (s *fogScan) localEdges(x, y int, head int, dst []fogSegment) ([]fogSegment, bool) {
	for head != 0 {
		link := s.links[head-1]
		seg := s.segments[link.segment]
		seg.a.X -= float64(x)
		seg.b.X -= float64(x)
		seg.a.Y -= float64(y)
		seg.b.Y -= float64(y)
		if start, end, ok := seg.clip(fogGridEpsilon, 1-fogGridEpsilon, 0, 1); ok && start < end {
			if len(dst) == fogCellEdgeLimit {
				s.limited = true
				return dst, false
			}
			a, b, _ := seg.clip(0, 1, 0, 1)
			dst = append(dst, fogSegment{seg.at(a), seg.at(b)})
		}
		head = link.next
	}
	return dst, true
}

func (e fogSegment) at(t float64) geom.ScenePoint {
	return geom.ScenePoint{X: e.a.X + t*(e.b.X-e.a.X), Y: e.a.Y + t*(e.b.Y-e.a.Y)}
}

// Clip against a square along the parameter interval [start,end]. Passing
// infinite endpoints clips the supporting line for a candidate chord.
func (e fogSegment) clip(minimum, maximum, start, end float64) (float64, float64, bool) {
	for _, axis := range [2][2]float64{{e.a.X, e.b.X}, {e.a.Y, e.b.Y}} {
		delta := axis[1] - axis[0]
		if delta == 0 {
			if axis[0] < minimum || axis[0] > maximum {
				return 0, 0, false
			}
			continue
		}
		lo, hi := (minimum-axis[0])/delta, (maximum-axis[0])/delta
		start, end = max(start, min(lo, hi)), min(end, max(lo, hi))
		if start > end {
			return 0, 0, false
		}
	}
	return start, end, true
}

func (s *fogScan) discover(x, y int, edges []fogSegment, old fogCellDetail) (fogCellDetail, bool) {
	visible := func(px, py float64) bool { return s.visible(float64(x)+px, float64(y)+py) }
	if len(edges) == 0 {
		return fogCellDetail{}, visible(.5, .5)
	}
	// Usually the cell contains one line (with possibly coincident contour
	// and wall edges). Certify the quantized half-cell before storing it.
	line := edges[0]
	var chord fogChord
	if a, b, ok := line.clip(0, 1, math.Inf(-1), math.Inf(1)); ok {
		start, end := fogPerimeterPosition(line.at(a)), fogPerimeterPosition(line.at(b))
		for range 2 {
			candidate := fogInwardChord(start, end)
			if candidate != 0 && candidate.certified(edges, visible) {
				chord = candidate
				break
			}
			start, end = end, start
		}
	}
	if chord != 0 && fogCollinear(edges) {
		return fogCellDetail{chord: chord}, false
	}
	var crossed uint64
	for _, edge := range edges {
		sub := fogSegment{fogScale(edge.a, 8), fogScale(edge.b, 8)}
		lo, hi := fogTouchedRange(sub.a.Y, sub.b.Y)
		for row := max(0, lo); row <= min(7, hi); row++ {
			left, right := sub.columns(row)
			for col := max(0, left); col <= min(7, right); col++ {
				crossed |= 1 << (row*8 + col)
			}
		}
	}
	// Every uncut connected component is entirely on one side of all
	// visibility boundaries. One LOS query confirms the whole component.
	known := old.mask | old.chord.mask() | chord.mask()
	var discovered uint64
	for open := ^crossed; open != 0; {
		start := bits.TrailingZeros64(open)
		cluster := uint64(1) << start
		for {
			expanded := cluster | (open & fogNeighbors(cluster))
			if expanded == cluster {
				break
			}
			cluster = expanded
		}
		open &^= cluster
		if cluster&^known != 0 && visible((float64(start&7)+.5)/8, (float64(start>>3)+.5)/8) {
			discovered |= cluster
		}
	}
	return fogCellDetail{chord: chord, mask: discovered}, discovered == ^uint64(0)
}

func fogCollinear(edges []fogSegment) bool {
	line := edges[0]
	dx, dy := line.b.X-line.a.X, line.b.Y-line.a.Y
	tolerance := fogGridEpsilon * math.Hypot(dx, dy)
	for _, edge := range edges[1:] {
		for _, p := range [2]geom.ScenePoint{edge.a, edge.b} {
			if math.Abs(dx*(p.Y-line.a.Y)-dy*(p.X-line.a.X)) > tolerance {
				return false
			}
		}
	}
	return true
}

func fogScale(p geom.ScenePoint, scale float64) geom.ScenePoint {
	return geom.ScenePoint{X: p.X * scale, Y: p.Y * scale}
}

func fogNeighbors(mask uint64) uint64 {
	return mask<<8 | mask>>8 | (mask&0xfefefefefefefefe)>>1 | (mask&0x7f7f7f7f7f7f7f7f)<<1
}
