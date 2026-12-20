package server

import (
	"cmp"
	"math"
	"math/bits"
	"slices"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

// Only the immutable grid descriptor lives in atlas.db. World coordinates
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
	audience     fogAudience
	other        string
	last         *peerVision
	renderBounds *geom.Polygon
	// Only the fog worker reads and updates the tile versions.
	sent   map[string]map[fogCoord]uint64
	cursor map[string]fogCoord
}

func (s *Server) observeFog(scene *Scene, p *peer, v *peerVision, regionChanged bool) {
	if !restrictedVision(v) || p.playerPreview && p.previewFogDisabled || !scene.ObstacleSettings.FogOfWar || scene.Fog == nil || !peerUsesPlayerProjection(p) || p.region == nil || !sceneVisible(scene, p.member) {
		p.fog = nil
		return
	}
	a := fogAudience{grid: *scene.Fog, viewer: p.member.ID, floor: v.floorID, preview: p.playerPreview}
	if a.preview {
		a.viewer = p.previewAssetKey
	}
	bounds := fogBounds(scene, v.floorID)
	if !regionChanged && p.fog != nil && p.fog.last == v && p.fog.renderBounds == bounds.RenderBounds {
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
	boundsChanged := p.fog.renderBounds != bounds.RenderBounds
	if old == v && !boundsChanged {
		return
	}
	p.fog.last = v
	p.fog.renderBounds = bounds.RenderBounds
	for i, eye := range v.eyes {
		if old != nil && !boundsChanged {
			if j, ok := slices.BinarySearch(old.ids, v.ids[i]); ok && sameFogView(old.eyes[j], eye) {
				continue
			}
		}
		if eye.radius > 0 {
			s.enqueueFog(fogObservation{a, eye, bounds})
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
		eye.contour = nil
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
	// Validated wire-format bytes. Replace the slice on mutation, so queued
	// tiles and campaign snapshots can share it without copying.
	detail []byte
}

type fogSheet map[fogCoord]*fogBlock

type fogRevealResult struct {
	added, detailDelta, boundaryCells, vectors, masks, detailLOS int
	changed, limited                                             bool
}

type fogRevealBudget struct {
	tiles, detailBytes int
}

func (sheet fogSheet) reveal(o fogObservation, budget fogRevealBudget, version uint64) (result fogRevealResult) {
	eye, step := o.eye, o.audience.grid.Step
	contour := eye.contour
	if contour == nil {
		contour = eye.buildContour(256)
	}
	if len(contour) < 3 {
		return
	}
	render := renderPolygons(o.bounds)
	if o.bounds.RenderBounds != nil && len(render) == 0 {
		return
	}
	radius := min(1024, int(math.Ceil(eye.radius/step))+1)
	scan := newFogScan(o, contour, render, radius, sheet)
	if scan.limited {
		// A smaller certified region is useful in dense geometry. Never
		// sample with an incomplete list of boundaries or obstacle shadows.
		result.limited = true
		if radius <= 32 {
			return
		}
		scan = newFogScan(o, contour, render, 32, sheet)
		if scan.limited {
			return
		}
	}
	var cuts, edges []float64
	for offset, row := range scan.rows {
		y := scan.minY + offset
		centerY := float64(y) + .5
		cuts = scan.cuts(cuts, row.contour, centerY)
		if len(cuts) < 2 {
			continue
		}
		edges = scan.cuts(edges, row.bounds, centerY)
		bound := 0
		for i := 1; i < len(cuts); i += 2 {
			left := max(scan.minX, int(math.Ceil(cuts[i-1]-.5)))
			right := min(scan.maxX, int(math.Floor(cuts[i]-.5)))
			for x := left; x <= right; {
				if scan.bounded {
					for bound+1 < len(edges) && edges[bound+1] < float64(x)+.5 {
						bound += 2
					}
					if bound+1 >= len(edges) {
						break
					}
					x = max(x, int(math.Ceil(edges[bound]-.5)))
					if x > right {
						break
					}
				}
				coord := fogCoord{x >> 6, y >> 6}
				end := min(right, (coord.X<<6)+63)
				if scan.bounded {
					end = min(end, int(math.Floor(edges[bound+1]-.5)))
					if end < x {
						bound += 2
						continue
					}
				}
				mask := (^uint64(0) << (x & 63)) & (^uint64(0) >> (63 - (end & 63)))
				x = end + 1
				if boundary := scan.tiles[coord]; boundary != nil {
					mask &^= boundary.rows[y&63]
				}
				if mask == 0 {
					continue
				}
				block := sheet[coord]
				if block != nil {
					mask &^= block.rows[y&63]
				} else if result.added >= budget.tiles || len(sheet) >= fogFloorLimit {
					result.limited = true
					continue
				}
				var discovered uint64
				for mask != 0 {
					bit := bits.TrailingZeros64(mask)
					mask &= mask - 1
					point := geom.ScenePoint{X: (float64((coord.X<<6)+bit) + .5) * step, Y: centerY * step}
					if eye.sees(point) {
						discovered |= 1 << bit
					}
				}
				if discovered == 0 {
					continue
				}
				if block == nil {
					block = &fogBlock{}
					sheet[coord] = block
					result.added++
				}
				block.rows[y&63] |= discovered
				block.version = version
				result.changed = true
				if len(block.detail) > 0 {
					// Include interior tiles whose full bits now supersede
					// their saved partial records.
					if _, ok := scan.tiles[coord]; !ok {
						scan.tiles[coord] = nil
					}
				}
			}
		}
	}

	coords := make([]fogCoord, 0, len(scan.tiles))
	for coord := range scan.tiles {
		coords = append(coords, coord)
	}
	slices.SortFunc(coords, compareFogCoords)
	var scratch []byte
	var cells []int
	for _, coord := range coords {
		block := sheet[coord]
		newTile := block == nil
		if newTile {
			if result.added >= budget.tiles || len(sheet) >= fogFloorLimit {
				result.limited = true
				continue
			}
			block = &fogBlock{}
		}
		boundary := scan.tiles[coord]
		cells = cells[:0]
		if boundary != nil {
			for cell := range boundary.heads {
				cells = append(cells, cell)
			}
			slices.Sort(cells)
		}
		size := len(block.detail)
		if scan.updateTile(block, coord, boundary, cells, &scratch, budget.detailBytes-result.detailDelta, &result) {
			block.version = version
			result.changed = true
			result.detailDelta += len(block.detail) - size
			if newTile {
				sheet[coord] = block
				result.added++
			}
		}
	}
	result.limited = result.limited || scan.limited
	result.detailLOS = scan.detailLOS
	return
}

func compareFogCoords(a, b fogCoord) int {
	if a.Y != b.Y {
		return cmp.Compare(a.Y, b.Y)
	}
	return cmp.Compare(a.X, b.X)
}

func fogDetailSize(payload int) int {
	if payload == 0 {
		return 0
	}
	return payload + 1
}

// Merge one sorted pass over prior records and new boundary cells. Copy the
// encoded prefix only when the first record changes; unchanged tiles retain
// their backing array, version and cached wire representation.
func (s *fogScan) updateTile(block *fogBlock, coord fogCoord, boundary *fogBoundaryTile, cells []int, scratch *[]byte, available int, result *fogRevealResult) bool {
	previous := block.detail
	payload := max(0, len(previous)-1)
	limit := min(fogTileDetailLimit, len(previous)+max(0, available))
	offset := 1
	changed, rewritten := false, false
	var local [fogCellEdgeLimit]fogSegment
	for offset < len(previous) || len(cells) > 0 {
		index, old, size := 4096, fogCellDetail{}, 0
		if offset < len(previous) {
			index, old, size = readFogCell(previous[offset:])
		}
		hasBoundary := len(cells) > 0 && cells[0] <= index
		if hasBoundary {
			if cells[0] < index {
				index, old, size = cells[0], fogCellDetail{}, 0
			}
			cells = cells[1:]
		}
		row, bit := index>>6, uint64(1)<<(index&63)
		next := old
		if block.rows[row]&bit != 0 {
			next = fogCellDetail{}
		} else if hasBoundary && s.detailLOS < fogDetailLOSMax && s.pointWork < fogDetailPointLimit {
			result.boundaryCells++
			x, y := (coord.X<<6)+(index&63), (coord.Y<<6)+row
			if edges, ok := s.localEdges(x, y, boundary.heads[index], local[:0]); ok {
				discovery, full := s.discover(x, y, edges, old)
				if !full {
					next, full = old.union(discovery)
				}
				if full {
					block.rows[row] |= bit
					next = fogCellDetail{}
					changed = true
				} else if next != old {
					growth := next.size() - size
					if growth > 0 && fogDetailSize(payload+growth) > limit {
						result.limited = true
						next = old
					}
				}
			}
		} else if hasBoundary {
			result.limited = true
		}
		if next != old {
			if !rewritten {
				*scratch = append((*scratch)[:0], fogDetailVersion)
				if offset > 1 {
					*scratch = append(*scratch, previous[1:offset]...)
				}
				rewritten = true
			}
			payload += next.size() - size
			if next.chord != 0 {
				result.vectors++
			}
			if next.mask != 0 {
				result.masks++
			}
		}
		if rewritten {
			*scratch = next.appendTo(*scratch, index)
		}
		offset += size
	}
	if rewritten {
		block.detail = nil
		if payload > 0 {
			block.detail = make([]byte, len(*scratch))
			copy(block.detail, *scratch)
		}
	}
	return changed || rewritten
}
