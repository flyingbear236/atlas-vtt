package server

import (
	"cmp"
	"container/heap"
	"fmt"
	"math"
	"slices"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

const (
	maxNPCNavVisits  = 262144
	maxNPCNavChecks  = 32768
	maxNPCPathPoints = 128
)

type npcGeometryKey struct {
	revision   uint64
	obstacles  *board.ObstacleGeometry
	presets    *board.CompiledObstaclePresets
	collisions bool
	scale      float64
}

func npcGeometry(ss *Session, scene *Scene, floorID string) npcGeometryKey {
	floor := scene.Floors[floorID]
	return npcGeometryKey{floor.GeometryRevision, floor.Obstacles, ss.Ruleset.obstaclePlan, scene.ObstacleSettings.Collisions, scene.MapTools.Calibration.MetersPerUnit}
}

type npcNavigation struct {
	key   npcGeometryKey
	nodes []geom.ScenePoint
	edges map[[2]int]bool
}

// The common floor graph uses boundary vertices and points on both sides
// of obstacle endpoints. Edges are directed: every edge uses the actual
// movement policy and a one-sided wall need not allow the return trip.
func (scene *Scene) npcNavigation(ss *Session, floorID string) *npcNavigation {
	key := npcGeometry(ss, scene, floorID)
	if cached := scene.npcNav[floorID]; cached != nil && cached.key == key {
		return cached
	}
	if scene.npcNav == nil {
		scene.npcNav = map[string]*npcNavigation{}
	}
	for id := range scene.npcNav {
		if _, exists := scene.Floors[id]; !exists {
			delete(scene.npcNav, id)
		}
	}
	floor := scene.Floors[floorID]
	graph := &npcNavigation{key: key, edges: map[[2]int]bool{}}
	seen := map[geom.ScenePoint]bool{}
	add := func(p geom.ScenePoint) {
		// The movement test validates both endpoints lazily.
		if !seen[p] {
			seen[p] = true
			graph.nodes = append(graph.nodes, p)
		}
	}
	rings := func(p geom.Polygon) {
		for _, v := range p.Outer {
			add(v)
		}
		for _, hole := range p.Holes {
			for _, v := range hole {
				add(v)
			}
		}
	}
	for _, c := range floor.WalkableComponents {
		rings(c.Polygon)
	}
	for _, p := range renderPolygons(floor) {
		rings(p)
	}
	if key.collisions && key.obstacles != nil {
		// Two offsets behind a free tip, one bisector per sector at
		// a junction. Never use a wall endpoint as a turning point.
		ends := map[geom.ScenePoint][]float64{}
		for _, e := range scene.obstacleIndex(floor, key.presets).edges {
			a, b := geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
			ends[a] = append(ends[a], math.Atan2(b.Y-a.Y, b.X-a.X))
			ends[b] = append(ends[b], math.Atan2(a.Y-b.Y, a.X-b.X))
		}
		for p, angles := range ends {
			slices.Sort(angles)
			angles = slices.Compact(angles)
			offset := func(a float64) {
				y, x := math.Sincos(a)
				add(geom.ScenePoint{X: p.X + geom.Quantum*x, Y: p.Y + geom.Quantum*y})
			}
			if len(angles) == 1 {
				offset(angles[0] + 3*math.Pi/4)
				offset(angles[0] - 3*math.Pi/4)
				continue
			}
			for i, a := range angles {
				b := angles[(i+1)%len(angles)]
				if i+1 == len(angles) {
					b += 2 * math.Pi
				}
				offset((a + b) / 2)
			}
		}
	}
	// Count is bounded by the source geometry. Keep every region.
	indexNPCPoints(graph.nodes, false)
	scene.npcNav[floorID] = graph
	scene.npcWork.GraphBuilds++
	return graph
}

// Median splits form a k-d tree in the shared array. Indices stay
// stable for the lifetime of the directional edge cache.
func indexNPCPoints(points []geom.ScenePoint, vertical bool) {
	if len(points) < 2 {
		return
	}
	slices.SortFunc(points, func(a, b geom.ScenePoint) int {
		if vertical {
			a.X, a.Y, b.X, b.Y = a.Y, a.X, b.Y, b.X
		}
		if a.X != b.X {
			return cmp.Compare(a.X, b.X)
		}
		return cmp.Compare(a.Y, b.Y)
	})
	m := len(points) / 2
	indexNPCPoints(points[:m], !vertical)
	indexNPCPoints(points[m+1:], !vertical)
}

type npcNeighbour struct {
	id   int
	dist float64
}
type npcVicinity struct {
	nodes     []geom.ScenePoint
	territory *SceneRegion
	near      []npcNeighbour
	remaining int
}

func (v *npcVicinity) collect(p geom.ScenePoint, lo, hi int, vertical bool) {
	if lo >= hi || v.remaining <= 0 {
		return
	}
	v.remaining--
	mid := (lo + hi) / 2
	q := v.nodes[mid]
	d := p.X - q.X
	if vertical {
		d = p.Y - q.Y
	}
	nearLo, nearHi, farLo, farHi := lo, mid, mid+1, hi
	if d > 0 {
		nearLo, nearHi, farLo, farHi = farLo, farHi, nearLo, nearHi
	}
	v.collect(p, nearLo, nearHi, !vertical)
	if p != q && (v.territory == nil || npcContains(*v.territory, q)) {
		dx, dy := p.X-q.X, p.Y-q.Y
		dist := dx*dx + dy*dy
		n := len(v.near)
		if n < cap(v.near) || dist < v.near[n-1].dist {
			if n < cap(v.near) {
				v.near = v.near[:n+1]
			}
			i := len(v.near) - 1
			for i > 0 && v.near[i-1].dist > dist {
				v.near[i] = v.near[i-1]
				i--
			}
			v.near[i] = npcNeighbour{mid, dist}
		}
	}
	if len(v.near) < cap(v.near) || d*d < v.near[len(v.near)-1].dist {
		v.collect(p, farLo, farHi, !vertical)
	}
}

type npcVisit struct {
	id, parent, index int
	cost, score       float64
}
type npcFrontier []*npcVisit

func (h npcFrontier) Len() int           { return len(h) }
func (h npcFrontier) Less(i, j int) bool { return h[i].score < h[j].score }
func (h npcFrontier) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *npcFrontier) Push(x any)        { v := x.(*npcVisit); v.index = len(*h); *h = append(*h, v) }
func (h *npcFrontier) Pop() any          { a := *h; v := a[len(a)-1]; *h = a[:len(a)-1]; v.index = -2; return v }

func npcDistance(a, b geom.ScenePoint) float64 { return math.Hypot(b.X-a.X, b.Y-a.Y) }

func (scene *Scene) findNPCPath(ss *Session, floorID string, from, to geom.ScenePoint) ([]geom.ScenePoint, error) {
	return scene.findNPCPathWithin(ss, floorID, from, to, nil)
}

func (scene *Scene) findNPCPathWithin(ss *Session, floorID string, from, to geom.ScenePoint, boundary *SceneRegion) ([]geom.ScenePoint, error) {
	scene.npcWork.Searches++
	started := time.Now()
	defer func() {
		us := uint64(time.Since(started).Microseconds())
		scene.npcWork.SearchUS += us
		scene.npcWork.LongestUS = max(scene.npcWork.LongestUS, us)
	}()
	if boundary != nil && (!npcContains(*boundary, from) || !npcContains(*boundary, to)) {
		return nil, fmt.Errorf("NPC или цель за пределами территории")
	}
	if !CanOccupyTokenPoint(scene, floorID, from) {
		return nil, fmt.Errorf("NPC оказался вне проходимой области")
	}
	if !CanOccupyTokenPoint(scene, floorID, to) {
		return nil, fmt.Errorf("цель NPC вне проходимой области")
	}
	limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
	if scene.movementAllowed(floorID, from, to, limits) {
		scene.npcWork.Direct++
		return []geom.ScenePoint{to}, nil
	}
	graph := scene.npcNavigation(ss, floorID)
	// Most rejected links on dense maps cross a wall. Check that part
	// of movementAllowed first, before scanning walkable polygon rings.
	canWalk := func(a, b geom.ScenePoint) bool {
		return scene.obstaclesAllowMove(limits.presets, floorID, a, b) && canMoveTokenThroughAreas(scene, floorID, a, b)
	}
	start := len(graph.nodes)
	goal := start + 1
	point := func(i int) geom.ScenePoint {
		if i == start {
			return from
		}
		if i == goal {
			return to
		}
		return graph.nodes[i]
	}
	visits := make([]npcVisit, goal+1)
	nearby := npcVicinity{nodes: graph.nodes, territory: boundary, remaining: maxNPCNavVisits}
	checks := 0
	var frontier npcFrontier
	// Try short links first. A disconnected local cluster gets a wider
	// neighbourhood, then a dense fallback within the SAME search budget.
	for pass, k := range []int{16, 64, 0} {
		if pass > 0 {
			scene.npcWork.Widenings++
		}
		dense := k == 0 || start <= k+1
		nearby.near = make([]npcNeighbour, 0, k)
		for i := range visits {
			visits[i] = npcVisit{id: i, index: -1, cost: math.Inf(1)}
		}
		visits[start].cost = 0
		heap.Push(&frontier, &visits[start])
		for len(frontier) > 0 {
			v := heap.Pop(&frontier).(*npcVisit)
			if v.id == goal {
				path := []geom.ScenePoint{}
				for i := goal; i != start; i = visits[i].parent {
					if len(path) == maxNPCPathPoints {
						return nil, fmt.Errorf("маршрут NPC слишком сложный")
					}
					path = append(path, point(i))
				}
				slices.Reverse(path)
				// Bound shortcut checks too. Each unsimplified link has
				// already passed the directional movement test.
				out := path[:0]
				at := from
				for i := 0; i < len(path); {
					j := len(path) - 1
					for j > i {
						if checks >= maxNPCNavChecks {
							j = i
							break
						}
						checks++
						scene.npcWork.EdgeChecks++
						if canWalk(at, path[j]) {
							break
						}
						j--
					}
					at = path[j]
					out = append(out, at)
					i = j + 1
				}
				return out, nil
			}
			p := point(v.id)
			if !dense {
				nearby.near = nearby.near[:0]
				nearby.collect(p, 0, start, false)
			}
			count := len(nearby.near)
			if dense {
				count = start
			}
			for j := -1; j < count; j++ {
				if nearby.remaining <= 0 || checks >= maxNPCNavChecks {
					scene.npcWork.BudgetStops++
					return nil, fmt.Errorf("исчерпан бюджет поиска пути NPC")
				}
				nearby.remaining--
				i := goal
				if j >= 0 {
					if dense {
						i = j
					} else {
						i = nearby.near[j].id
					}
				}
				w := &visits[i]
				if w.index == -2 || v.id == start && i == goal {
					continue
				}
				q := point(i)
				if boundary != nil && !npcContains(*boundary, q) {
					continue
				}
				cost := v.cost + npcDistance(p, q)
				if cost >= w.cost {
					continue
				}
				key := [2]int{v.id, i}
				allowed, ok := graph.edges[key]
				if !ok {
					checks++
					scene.npcWork.EdgeChecks++
					allowed = canWalk(p, q)
					if v.id < start && i < start && len(graph.edges) < maxNPCNavChecks {
						graph.edges[key] = allowed
					}
				} else {
					scene.npcWork.CacheHits++
				}
				if !allowed {
					continue
				}
				w.parent, w.cost, w.score = v.id, cost, cost+npcDistance(q, to)
				if w.index < 0 {
					heap.Push(&frontier, w)
				} else {
					heap.Fix(&frontier, w.index)
				}
				// A visible goal attains this popped node's lower bound.
				if i == goal {
					break
				}
			}
		}
		if dense {
			break
		}
	}
	scene.npcWork.Blocked++
	return nil, fmt.Errorf("путь к цели NPC перекрыт")
}
