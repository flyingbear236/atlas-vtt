package server

import (
	"math"
	"math/bits"
	"slices"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

// Only the immutable grid descriptor lives in sessions.json. World coordinates
// can be negative and placements can extend beyond the nominal scene bounds.
type fogGrid struct {
	ID   string  `json:"id"`
	Step float64 `json:"step"`
}

func newFogGrid(scene *Scene) *fogGrid {
	span := max(scene.Bounds.Width, scene.Bounds.Height)
	for _, floor := range scene.Floors {
		var left, top, right, bottom float64
		for _, poly := range renderPolygons(floor) {
			for _, point := range poly.Outer {
				left, top = min(left, point.X), min(top, point.Y)
				right, bottom = max(right, point.X), max(bottom, point.Y)
			}
		}
		span = max(span, right-left, bottom-top)
	}
	// Reserve a tile for the origin crossing on each axis.
	step := max(1, span/(31*64))
	if scale := scene.MapTools.Calibration.MetersPerUnit; scale > 0 {
		step = max(step, min(maxVisionWorldRadius, defaultVisionMeters/scale)/96)
	}
	return &fogGrid{ID: id(), Step: step}
}

const (
	fogFloorLimit = 1024
	fogSceneLimit = 16384
	fogQueueLimit = 256
)

type fogAudience struct {
	grid          fogGrid
	viewer, floor string
	preview       bool
}

type fogObservation struct {
	audience fogAudience
	eye      *visionEye
	bounds   board.Floor
}

type fogQueue struct {
	pending          []fogObservation
	cleanup, refresh bool
	overloaded       bool
}

type fogSubscription struct {
	audience fogAudience
	other    string
	last     *peerVision
	// Only the fog worker reads and updates the tile versions.
	sent map[string]map[fogCoord]uint64
}

func (s *Server) observeFog(scene *Scene, p *peer, v *peerVision, regionChanged bool) {
	if !restrictedVision(v) || !scene.ObstacleSettings.FogOfWar || scene.Fog == nil || !peerUsesPlayerProjection(p) || p.region == nil || !scene.Published {
		p.fog = nil
		return
	}
	a := fogAudience{grid: *scene.Fog, viewer: p.member.ID, floor: v.floorID, preview: p.playerPreview}
	if a.preview {
		a.viewer = p.previewAssetKey
	}
	if !regionChanged && p.fog != nil && p.fog.last == v {
		return
	}
	other := ""
	if len(scene.Floors) > 1 {
		for _, view := range visibleFloorViews(scene, v.floorID) {
			if view.Floor.ID != v.floorID {
				other = view.Floor.ID
			}
		}
	}
	if p.fog == nil || p.fog.audience != a || p.fog.other != other {
		p.fog = &fogSubscription{audience: a, other: other, sent: make(map[string]map[fogCoord]uint64)}
		regionChanged = true
	}
	if regionChanged {
		s.fog.refresh = true
	}
	old := p.fog.last
	if old == v {
		return
	}
	p.fog.last = v
	for i, eye := range v.eyes {
		if old != nil {
			if j, ok := slices.BinarySearch(old.ids, v.ids[i]); ok && sameFogView(old.eyes[j], eye) {
				continue
			}
		}
		if eye.radius > 0 {
			s.enqueueFog(fogObservation{a, eye, fogBounds(scene, v.floorID)})
		}
	}
}

// Turning a full-circle observer changes the avatar but discovers no terrain.
func sameFogView(old, eye *visionEye) bool {
	if old == eye {
		return true
	}
	if eye.key.lens.angle < 360 || old.radius != eye.radius {
		return false
	}
	key := old.key
	key.heading = eye.key.heading
	return key == eye.key
}

func fogBounds(scene *Scene, floor string) board.Floor {
	f := scene.Floors[floor]
	return board.Floor{RenderBounds: f.RenderBounds, RenderBoundsExtra: f.RenderBoundsExtra}
}

// Keep only accepted intermediate poses. A rejected command drops these
// together with its maneuver. The normal projection supplies the endpoint.
func (m *maneuverSight) sampleFog(a fogAudience, pass sightPass) {
	path := pass.observer
	distance := math.Hypot(path.To.X-path.From.X, path.To.Y-path.From.Y)
	turn := math.Abs(math.Remainder(path.To.LookAngle-path.From.LookAngle, 360))
	if pass.eye.key.lens.angle >= 360 {
		turn = 0
	}
	stride := max(a.grid.Step*3, pass.eye.radius/6)
	steps := int(min(24., math.Ceil(max(distance/stride, turn/max(4, pass.eye.key.lens.angle/4)))))
	for i := 1; i < steps && len(m.fog) < 64; i++ {
		eye := *pass.eye
		eye.place(pass.ss, pass.scene, path.at(float64(i)/float64(steps)))
		if eye.radius > 0 {
			m.fog = append(m.fog, fogObservation{a, &eye, fogBounds(pass.scene, a.floor)})
		}
	}
}

func (s *Server) commitFog(m *maneuverSight) {
	if m == nil {
		return
	}
	for _, o := range m.fog {
		s.enqueueFog(o)
	}
	m.fog = nil
}

func (s *Server) enqueueFog(o fogObservation) {
	if len(s.fog.pending) < fogQueueLimit {
		s.fog.pending = append(s.fog.pending, o)
		return
	}
	// Under overload supersede an older pose for the same viewer. Never
	// interpolate across discarded poses or hold an unbounded geometry history.
	s.fog.overloaded = true
	for i, old := range s.fog.pending {
		if old.audience == o.audience {
			s.fog.pending[i] = o
			return
		}
	}
	s.fog.pending[0] = o
}

type fogCoord struct {
	X int `json:"x"`
	Y int `json:"y"`
}
type fogBlock struct {
	rows    [64]uint64
	version uint64
}

type fogSheet map[fogCoord]*fogBlock

func fogCuts(cuts []float64, ring []geom.ScenePoint, y float64) []float64 {
	if len(ring) == 0 {
		return cuts
	}
	prev := ring[len(ring)-1]
	for _, next := range ring {
		if (prev.Y > y) != (next.Y > y) {
			cuts = append(cuts, prev.X+(y-prev.Y)*(next.X-prev.X)/(next.Y-prev.Y))
		}
		prev = next
	}
	return cuts
}

// Scan the projected contour in world-grid rows. Only unseen candidates
// require LOS checks. Exact rays guard against undersampled narrow blockers.
func (sheet fogSheet) reveal(o fogObservation, available int, version uint64) (added int, changed, limited bool) {
	eye, step := o.eye, o.audience.grid.Step
	contour := eye.contour
	if contour == nil {
		contour = eye.buildContour(256)
	}
	if len(contour) < 3 {
		return
	}
	cx, cy := int(math.Floor(eye.key.center.X/step)), int(math.Floor(eye.key.center.Y/step))
	radius := min(1024, int(math.Ceil(eye.radius/step))+1)
	bounds := renderPolygons(o.bounds)
	if o.bounds.RenderBounds != nil && len(bounds) == 0 {
		return
	}
	cuts := make([]float64, 0, 16)
	var edges []float64
	for y := cy - radius; y <= cy+radius; y++ {
		wy := (float64(y) + .5) * step
		cuts = fogCuts(cuts[:0], contour, wy)
		if len(cuts) == 0 {
			continue
		}
		slices.Sort(cuts)
		edges = edges[:0]
		for _, poly := range bounds {
			edges = fogCuts(edges, poly.Outer, wy)
			for _, hole := range poly.Holes {
				edges = fogCuts(edges, hole, wy)
			}
		}
		slices.Sort(edges)
		edge := 0
		for i := 1; i < len(cuts); i += 2 {
			left := max(cx-radius, int(math.Ceil(cuts[i-1]/step-.5)))
			right := min(cx+radius, int(math.Floor(cuts[i]/step-.5)))
			for x := left; x <= right; {
				if len(bounds) > 0 {
					for edge+1 < len(edges) && edges[edge+1] < (float64(x)+.5)*step {
						edge += 2
					}
					if edge+1 >= len(edges) {
						break
					}
					x = max(x, int(math.Ceil(edges[edge]/step-.5)))
					if x > right {
						break
					}
				}
				coord := fogCoord{x >> 6, y >> 6}
				end := min(right, (coord.X<<6)+63)
				if len(bounds) > 0 {
					end = min(end, int(math.Floor(edges[edge+1]/step-.5)))
					if end < x {
						edge += 2
						continue
					}
				}
				mask := (^uint64(0) << (x & 63)) & (^uint64(0) >> (63 - (end & 63)))
				block := sheet[coord]
				if block != nil {
					mask &^= block.rows[y&63]
				} else if added >= available || len(sheet) >= fogFloorLimit {
					limited = true
					x = end + 1
					continue
				}
				var discovered uint64
				for mask != 0 {
					bit := bits.TrailingZeros64(mask)
					mask &= mask - 1
					point := geom.ScenePoint{X: (float64((coord.X<<6)+bit) + .5) * step, Y: wy}
					if eye.sees(point) {
						discovered |= 1 << bit
					}
				}
				if discovered != 0 {
					if block == nil {
						block = &fogBlock{}
						sheet[coord] = block
						added++
					}
					block.rows[y&63] |= discovered
					block.version = version
					changed = true
				}
				x = end + 1
			}
		}
	}
	return
}
