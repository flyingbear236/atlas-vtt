package server

import (
	"planar/internal/board"
	geom "planar/internal/geometry"
)

// This is a conservative rejection test. Equal labels still require a real
// route. A missing wall, one-way passage or unfinished contour cannot seal a
// room. The cache belongs to one effective floor geometry, never to an NPC.
type npcRegions struct {
	rings        []preparedWalkableComponent
	walk, render []geom.AABB
	zones        map[SceneRegion]*npcZoneSamples
}

type npcRegion struct {
	rooms        [4]uint64
	walk, render int
	uncertain    bool
}

func (a npcRegion) separate(b npcRegion) bool {
	return !a.uncertain && !b.uncertain && a != b
}

func (g *npcFloorGeometry) regions() *npcRegions {
	if g.regionsCache != nil {
		return g.regionsCache
	}
	r := &npcRegions{}
	g.regionsCache = r
	if g.floor.WalkableMode == board.WalkableModeRestricted && len(g.floor.WalkableComponents) <= 128 {
		for _, c := range g.floor.WalkableComponents {
			r.walk = npcMergeBounds(r.walk, geom.PolygonBounds(c.Polygon))
		}
	}
	if g.floor.RenderBounds != nil && len(g.floor.RenderBoundsExtra) < 128 {
		for _, p := range renderPolygons(g.floor) {
			r.render = npcMergeBounds(r.render, geom.PolygonBounds(p))
		}
	}
	r.compileRooms(g.movement)
	return r
}

// Overlapping and touching bounds are deliberately joined. Only disjoint
// groups prove separation, even when a group consists of several polygons.
func npcMergeBounds(groups []geom.AABB, box geom.AABB) []geom.AABB {
	for i := 0; i < len(groups); {
		a := groups[i]
		if !a.Intersects(box) {
			i++
			continue
		}
		box.MinX, box.MinY = min(a.MinX, box.MinX), min(a.MinY, box.MinY)
		box.MaxX, box.MaxY = max(a.MaxX, box.MaxX), max(a.MaxY, box.MaxY)
		groups[i] = groups[len(groups)-1]
		groups = groups[:len(groups)-1]
		i = 0
	}
	return append(groups, box)
}

// A DFS back edge closes a cycle of bilateral walls. Marking each cycle
// separately also handles shared walls, courtyards and NPCs inside buildings.
// Bound both traversal and retained vertices. Unindexed cases fall back to A*.
func (r *npcRegions) compileRooms(walls map[obstacleEdge]movementRule) {
	if len(walls) < 3 || len(walls) > 4096 {
		return
	}
	adj := make(map[geom.ScenePoint][]geom.ScenePoint, len(walls))
	for e, rule := range walls {
		if rule.side != 0 {
			continue
		}
		a, b := geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
		adj[a] = append(adj[a], b)
		adj[b] = append(adj[b], a)
	}
	// depth is one-based on the active stack, -1 when finished.
	depth := make(map[geom.ScenePoint]int, len(adj))
	var stack []geom.ScenePoint
	left := 8192
	for root := range adj {
		if depth[root] != 0 {
			continue
		}
		stack = append(stack, root)
		depth[root] = 1
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			if len(adj[p]) == 0 {
				depth[p] = -1
				stack = stack[:len(stack)-1]
				continue
			}
			q := adj[p][0]
			adj[p] = adj[p][1:]
			at := depth[q]
			if at == 0 {
				stack = append(stack, q)
				depth[q] = len(stack)
			} else if at > 0 && len(stack)-at >= 2 {
				ring := stack[at-1:]
				if len(ring) > left || len(r.rings) == 256 {
					return
				}
				left -= len(ring)
				poly := geom.Polygon{Outer: append([]geom.ScenePoint(nil), ring...)}
				r.rings = append(r.rings, preparedWalkableComponent{Polygon: poly, Bounds: geom.PolygonBounds(poly)})
			}
		}
	}
}

func npcIsland(groups []geom.AABB, p geom.ScenePoint) int {
	if len(groups) < 2 {
		return 0
	}
	for i, b := range groups {
		if b.Intersects(segmentBounds(p, p)) {
			return i
		}
	}
	return -1
}

func (r *npcRegions) locate(p geom.ScenePoint) npcRegion {
	a := npcRegion{walk: npcIsland(r.walk, p), render: npcIsland(r.render, p)}
	a.uncertain = a.walk < 0 || a.render < 0
	for i, c := range r.rings {
		if !c.Bounds.Intersects(segmentBounds(p, p)) {
			continue
		}
		// Walls use unrounded positions, unlike floor polygons. A centre
		// within a grid quantum of a diagonal can still be on either side.
		ring := c.Polygon.Outer
		last := ring[len(ring)-1]
		for _, next := range ring {
			d := obstacleDeterminant(next.X-last.X, next.Y-last.Y, p.X-last.X, p.Y-last.Y)
			if d == 0 && segmentBounds(last, next).Intersects(segmentBounds(p, p)) {
				// A token placed on a wall may depart on either side.
				a.uncertain = true
				return a
			}
			if (last.Y > p.Y) != (next.Y > p.Y) && (d > 0) == (next.Y > last.Y) {
				a.rooms[i/64] ^= 1 << (i % 64)
			}
			last = next
		}
	}
	return a
}

// Zone rectangles are clipped by territory before lookup. Build a stratified
// 8x8 set in batches, covering all rows and columns in each batch. Centres
// are hints, not permission to move. Keep testing random points too, so a
// passage narrower than a cell never becomes permanently invisible.
type npcZoneSamples struct {
	tested int
	cells  []npcZoneCell
}
type npcZoneCell struct {
	point  geom.ScenePoint
	region npcRegion
}

func (r *npcRegions) samples(sc *Scene, floor string, box SceneRegion) *npcZoneSamples {
	z := r.zones[box]
	if z == nil {
		if len(r.zones) >= 128 {
			// Resizes and clipped territories must not permanently disable
			// preparation for new rectangles.
			for old := range r.zones {
				delete(r.zones, old)
				break
			}
		}
		if r.zones == nil {
			r.zones = make(map[SceneRegion]*npcZoneSamples)
		}
		z = &npcZoneSamples{}
		r.zones[box] = z
	}
	dx, dy := (box.Right-box.Left)/8, (box.Bottom-box.Top)/8
	for end := min(64, z.tested+8); z.tested < end; z.tested++ {
		x, y := z.tested%8, (3*z.tested+z.tested/8)%8
		p := geom.ScenePoint{X: box.Left + (float64(x)+.5)*dx, Y: box.Top + (float64(y)+.5)*dy}
		if CanOccupyTokenPoint(sc, floor, p) {
			// A grid centre can coincide exactly with the wall of a room.
			// Don't keep selecting that same ambiguous point on retries.
			if region := r.locate(p); !region.uncertain {
				z.cells = append(z.cells, npcZoneCell{p, region})
			}
		}
	}
	return z
}

func (s *Server) npcGoalPoint(sc *Scene, floor string, regions *npcRegions, from geom.ScenePoint, origin npcRegion, box SceneRegion, zone, territory *npcZone) (geom.ScenePoint, bool) {
	painted := len(zone.Mask) > 0 || len(territory.Mask) > 0
	inside := func(p geom.ScenePoint) bool {
		return !painted || zone.Mask.includes(zone.Bounds, p) && territory.Mask.includes(territory.Bounds, p)
	}
	valid := func(p geom.ScenePoint) bool {
		return npcDistance(from, p) >= .001 && CanOccupyTokenPoint(sc, floor, p) && !origin.separate(regions.locate(p))
	}
	var samples *npcZoneSamples
	if zone.ID != "" && (painted || len(regions.rings) > 0 || len(regions.walk) > 0 || len(regions.render) > 0) {
		samples = regions.samples(sc, floor, box)
	}
	p := s.npcPoint(box)
	// Cheap mask probes don't multiply the budget for obstacle and region checks.
	if painted {
		for i := 0; i < 15 && !inside(p); i++ {
			p = s.npcPoint(box)
		}
	}
	if inside(p) && valid(p) {
		return p, true
	}
	if samples != nil {
		var options [64]int
		count := 0
		for i, c := range samples.cells {
			if inside(c.point) && !origin.separate(c.region) && npcDistance(from, c.point) >= .001 {
				options[count] = i
				count++
			}
		}
		if count > 0 {
			c := samples.cells[options[int(s.npcDraw()*float64(count))]].point
			dx, dy := (box.Right-box.Left)/16, (box.Bottom-box.Top)/16
			cell := SceneRegion{Left: max(box.Left, c.X-dx), Right: min(box.Right, c.X+dx), Top: max(box.Top, c.Y-dy), Bottom: min(box.Bottom, c.Y+dy)}
			p = s.npcPoint(cell)
			if !inside(p) || !valid(p) {
				p = c
			}
			sc.npcWork.ZoneResamples++
			return p, true
		}
	}
	sc.npcWork.GoalRejects++
	return p, false
}
