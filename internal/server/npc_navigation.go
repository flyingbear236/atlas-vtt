package server

import (
	"container/heap"
	"fmt"
	"maps"
	"math"
	"math/bits"
	"reflect"
	"slices"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

const (
	maxNPCNavPoints  = 2048 // the directed bit matrix is at most 512 KiB per floor
	maxNPCPathPoints = 128
)

type npcGeometryKey struct{ revision uint64 }

// Floor geometry is copy-on-write. The frequent check compares only the input
// revisions. On an edit compare the effective collision policies once, so a
// new visual preset or a transparent wall does not replace the navigation.
type npcFloorGeometry struct {
	floor      board.Floor
	presets    *board.CompiledObstaclePresets
	collisions bool
	movement   map[obstacleEdge]movementRule
	key        npcGeometryKey
}

func (a *npcFloorGeometry) sameBounds(f board.Floor) bool {
	return a.floor.WalkableMode == f.WalkableMode && reflect.DeepEqual(a.floor.WalkableComponents, f.WalkableComponents) && reflect.DeepEqual(a.floor.RenderBounds, f.RenderBounds) && reflect.DeepEqual(a.floor.RenderBoundsExtra, f.RenderBoundsExtra)
}

// Small door edits change collision decisions only for segments crossing
// one of the modified barriers. A bulk edit uses an ordinary full build.
func (a *npcFloorGeometry) changedEdges(b *npcFloorGeometry) ([]obstacleEdge, bool) {
	if a == nil || !a.sameBounds(b.floor) {
		return nil, false
	}
	var changes []obstacleEdge
	for e, rule := range a.movement {
		if v, ok := b.movement[e]; !ok || v != rule {
			changes = append(changes, e)
			if len(changes) > 8 {
				return nil, false
			}
		}
	}
	for e := range b.movement {
		if _, ok := a.movement[e]; !ok {
			changes = append(changes, e)
			if len(changes) > 8 {
				return nil, false
			}
		}
	}
	return changes, true
}
func npcGeometry(ss *Session, scene *Scene, id string) npcGeometryKey {
	f := scene.Floors[id]
	old := scene.npcFloors[id]
	presets, collisions := ss.Ruleset.obstaclePlan, scene.ObstacleSettings.Collisions
	if old != nil && old.floor.GeometryRevision == f.GeometryRevision && old.floor.Obstacles == f.Obstacles && old.presets == presets && old.collisions == collisions {
		return old.key
	}
	var movement map[obstacleEdge]movementRule
	if collisions && f.Obstacles != nil {
		ix := scene.obstacleIndex(f, presets)
		movement = make(map[obstacleEdge]movementRule, len(ix.edges))
		for _, e := range ix.edges {
			movement[e] = ix.movement[e]
		}
	}
	next := &npcFloorGeometry{floor: f, presets: presets, collisions: collisions, movement: movement}
	if old != nil && old.sameBounds(f) && maps.Equal(old.movement, movement) {
		next.key = old.key
		if nav := scene.npcNav[id]; nav != nil && nav.key == old.key {
			nav.floorData = next
		}
	} else {
		scene.npcGeometryVersion++
		next.key.revision = scene.npcGeometryVersion
	}
	if scene.npcFloors == nil {
		scene.npcFloors = map[string]*npcFloorGeometry{}
	}
	for k := range scene.npcFloors {
		if _, ok := scene.Floors[k]; !ok {
			delete(scene.npcFloors, k)
			delete(scene.npcNav, k)
		}
	}
	scene.npcFloors[id] = next
	return next.key
}

type npcNavigation struct {
	floorData     *npcFloorGeometry
	key           npcGeometryKey
	nodes         []geom.ScenePoint
	edges         []uint64 // directed adjacency, padded to whole words per row
	stride, links int
	compileTime   time.Duration
	limited       bool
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
	started := time.Now()
	graph := &npcNavigation{key: key, floorData: scene.npcFloors[floorID]}
	seen := map[geom.ScenePoint]bool{}
	add := func(p geom.ScenePoint) {
		if len(graph.nodes) >= maxNPCNavPoints {
			graph.limited = true
			return
		}
		if !seen[p] && CanOccupyTokenPoint(scene, floorID, p) {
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
	if scene.ObstacleSettings.Collisions && floor.Obstacles != nil {
		// A shortest path around bilateral walls turns only at endpoints or
		// reflex corners. Inside a convex sector the straight chord is legal.
		// Keep all candidates for asymmetric walls.
		index := scene.obstacleIndex(floor, ss.Ruleset.obstaclePlan)
		incident := map[geom.ScenePoint][]float64{}
		for _, e := range index.edges {
			a, b := geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
			incident[a] = append(incident[a], math.Atan2(b.Y-a.Y, b.X-a.X))
			incident[b] = append(incident[b], math.Atan2(a.Y-b.Y, a.X-b.X))
		}
		vertices := make([]geom.ScenePoint, 0, len(incident))
		for p, angles := range incident {
			if len(index.movement) == 0 && len(angles) > 1 {
				slices.Sort(angles)
				gap := angles[0] + 2*math.Pi - angles[len(angles)-1]
				for i := 1; i < len(angles); i++ {
					gap = max(gap, angles[i]-angles[i-1])
				}
				if gap <= math.Pi+1e-12 {
					continue
				}
			}
			vertices = append(vertices, p)
		}
		slices.SortFunc(vertices, compareNPCPoint)
		for _, p := range vertices {
			for _, offset := range [][2]float64{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}} {
				// Movement rejects arrivals on a wall endpoint. A small offset is
				// sufficient for a point token, and every resulting link is checked.
				const inset = .001
				add(geom.ScenePoint{X: p.X + offset[0]*inset, Y: p.Y + offset[1]*inset})
			}
			if graph.limited {
				break
			}
		}
	}
	n := len(graph.nodes)
	graph.stride = (n + 63) / 64
	graph.edges = make([]uint64, n*graph.stride)
	limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
	var indices map[geom.ScenePoint]int
	var edited []obstacleEdge
	old := scene.npcNav[floorID]
	if old != nil {
		if diff, ok := old.floorData.changedEdges(graph.floorData); ok {
			edited = diff
			indices = make(map[geom.ScenePoint]int, len(old.nodes))
			for i, p := range old.nodes {
				indices[p] = i
			}
		}
	}
	for i, from := range graph.nodes {
		oldI, fromKnown := indices[from]
		for j, to := range graph.nodes {
			if i == j {
				continue
			}
			var allowed bool
			oldJ, toKnown := indices[to]
			if fromKnown && toKnown && !slices.ContainsFunc(edited, func(e obstacleEdge) bool { return e.blocks(from, to) }) {
				allowed = old.edges[oldI*old.stride+oldJ/64]&(1<<uint(oldJ%64)) != 0
			} else {
				scene.npcWork.EdgeChecks++
				allowed = scene.movementAllowed(floorID, from, to, limits)
			}
			if allowed {
				graph.edges[i*graph.stride+j/64] |= 1 << uint(j%64)
				graph.links++
			}
		}
	}
	graph.compileTime = time.Since(started)
	scene.npcNav[floorID] = graph
	scene.npcWork.GraphBuilds++
	return graph
}

func (scene *Scene) prepareNPCNavigation(ss *Session) {
	for floor := range scene.Floors {
		scene.npcNavigation(ss, floor)
	}
}

func compareNPCPoint(a, b geom.ScenePoint) int {
	if geom.PointLess(a, b) {
		return -1
	}
	if geom.PointLess(b, a) {
		return 1
	}
	return 0
}

func npcDistance(a, b geom.ScenePoint) float64 { return math.Hypot(b.X-a.X, b.Y-a.Y) }

func (scene *Scene) findNPCPath(ss *Session, floorID string, from, to geom.ScenePoint) ([]geom.ScenePoint, error) {
	return scene.findNPCPathWithin(ss, floorID, from, to, nil)
}

func (scene *Scene) findNPCPathWithin(ss *Session, floorID string, from, to geom.ScenePoint, boundary *SceneRegion) ([]geom.ScenePoint, error) {
	scene.npcWork.Searches++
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
		return []geom.ScenePoint{to}, nil
	}
	graph := scene.npcNavigation(ss, floorID)
	// Only the two arbitrary endpoints need geometric checks at query time.
	n := len(graph.nodes)
	cost := make([]float64, n)
	parent := make([]int, n)
	closed := make([]bool, n)
	q := npcFrontier{positions: make([]int, n), scores: make([]float64, n)}
	last := -1
	relax := func(i, via int, g float64) {
		if g >= cost[i] {
			return
		}
		score := g + npcDistance(graph.nodes[i], to)
		parent[i], cost[i], q.scores[i] = via, g, score
		if at := q.positions[i]; at >= 0 {
			heap.Fix(&q, at)
		} else {
			heap.Push(&q, i)
		}
	}
	for i, p := range graph.nodes {
		q.positions[i] = -1
		cost[i] = math.Inf(1)
		if boundary != nil && !npcContains(*boundary, p) {
			closed[i] = true
			continue
		}
		scene.npcWork.EdgeChecks++
		if scene.movementAllowed(floorID, from, p, limits) {
			relax(i, -1, npcDistance(from, p))
		}
	}
	for q.Len() > 0 {
		i := heap.Pop(&q).(int)
		closed[i] = true
		p := graph.nodes[i]
		scene.npcWork.EdgeChecks++
		if scene.movementAllowed(floorID, p, to, limits) {
			// A visible goal attains the smallest remaining A* lower bound.
			last = i
			break
		}
		for word, mask := range graph.edges[i*graph.stride : (i+1)*graph.stride] {
			for mask != 0 {
				j := word*64 + bits.TrailingZeros64(mask)
				mask &= mask - 1
				if !closed[j] {
					relax(j, i, cost[i]+npcDistance(p, graph.nodes[j]))
				}
			}
		}
	}
	if last >= 0 {
		path := []geom.ScenePoint{to}
		for i := last; i >= 0; i = parent[i] {
			if len(path) == maxNPCPathPoints {
				return nil, fmt.Errorf("маршрут NPC слишком сложный")
			}
			path = append(path, graph.nodes[i])
		}
		slices.Reverse(path)
		return path, nil
	}
	if graph.limited {
		return nil, fmt.Errorf("исчерпан предел навигационных точек этажа")
	}
	return nil, fmt.Errorf("путь к цели NPC перекрыт")
}

// Each vertex occupies at most one slot. Decreasing a score updates its
// heap position without retaining obsolete alternatives.
type npcFrontier struct {
	nodes, positions []int
	scores           []float64
}

func (q npcFrontier) Len() int { return len(q.nodes) }
func (q npcFrontier) Less(i, j int) bool {
	a, b := q.nodes[i], q.nodes[j]
	return q.scores[a] < q.scores[b] || q.scores[a] == q.scores[b] && a < b
}
func (q npcFrontier) Swap(i, j int) {
	q.nodes[i], q.nodes[j] = q.nodes[j], q.nodes[i]
	q.positions[q.nodes[i]], q.positions[q.nodes[j]] = i, j
}
func (q *npcFrontier) Push(v any) {
	i := v.(int)
	q.positions[i] = len(q.nodes)
	q.nodes = append(q.nodes, i)
}
func (q *npcFrontier) Pop() any {
	n := len(q.nodes) - 1
	i := q.nodes[n]
	q.nodes = q.nodes[:n]
	q.positions[i] = -1
	return i
}
