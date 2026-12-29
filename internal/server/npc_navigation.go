package server

import (
	"cmp"
	"container/heap"
	"errors"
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
	maxNPCNavVisits  = 262144
	maxNPCNavChecks  = 32768
	maxNPCPathPoints = 128
)

type npcGeometryKey struct{ revision uint64 }

var errNPCNavBudget = errors.New("исчерпан бюджет поиска пути NPC")

// Floor geometry is copy-on-write. The frequent check compares only the input
// revisions. On an edit compare the effective collision policies once, so a
// new visual preset or a transparent wall does not replace the navigation.
type npcFloorGeometry struct {
	regionsCache *npcRegions
	areaEdges    *obstacleIndex
	floor        board.Floor
	presets      *board.CompiledObstaclePresets
	collisions   bool
	movement     map[obstacleEdge]movementRule
	key          npcGeometryKey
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
		next.regionsCache = old.regionsCache
		next.areaEdges = old.areaEdges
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
	scene.npcFloors[id] = next
	return next.key
}

type npcNavigation struct {
	floorData   *npcFloorGeometry
	compileTime time.Duration
	key         npcGeometryKey
	nodes       []geom.ScenePoint
	edges       npcEdgeCache
	neighbours  []npcNeighbourRow
	heat        *[npcHeatSlots]npcHeat
	heatScale   float64
	prepared    int
}

// Two bits per directed link, allocated only on first use. Beyond 1 MiB
// switch to bounded, replaceable slots without dropping any graph nodes.
const (
	npcMatrixLimit = 2048
	npcSparseSlots = 1 << 15
	npcBlockedEdge = 1
	npcOpenEdge    = 2
)

type npcEdgeSlot struct {
	from, to int
	state    uint64
}

type npcEdgeCache struct {
	size, count int
	matrix      []uint64
	slots       []npcEdgeSlot
}

func npcEdgeIndex(i, j int) int {
	// Mix both indices so adjacent rows don't all evict the same column.
	return (i*73856093 ^ j*19349663) & (npcSparseSlots - 1)
}

func (c *npcEdgeCache) get(i, j int) uint64 {
	if c.matrix != nil {
		k := i*c.size + j
		return c.matrix[k/32] >> (2 * (k % 32)) & 3
	}
	if c.slots != nil {
		slot := c.slots[npcEdgeIndex(i, j)]
		if slot.from == i && slot.to == j {
			return slot.state
		}
	}
	return 0
}

// The caller only inserts unknown pairs. Geometry changes build a new cache.
func (c *npcEdgeCache) put(i, j int, state uint64) {
	if c.size <= npcMatrixLimit {
		if c.matrix == nil {
			c.matrix = make([]uint64, (c.size*c.size+31)/32)
		}
		k := i*c.size + j
		c.matrix[k/32] |= state << (2 * (k % 32))
		c.count++
		return
	}
	if c.slots == nil {
		c.slots = make([]npcEdgeSlot, npcSparseSlots)
	}
	slot := &c.slots[npcEdgeIndex(i, j)]
	if slot.state == 0 {
		c.count++
	}
	*slot = npcEdgeSlot{i, j, state}
}

func (c *npcEdgeCache) each(visit func(i, j int, state uint64)) {
	for index, word := range c.matrix {
		// Each occupied pair has exactly one set bit.
		for ; word != 0; word &= word - 1 {
			bit := bits.TrailingZeros64(word)
			k := 32*index + bit/2
			visit(k/c.size, k%c.size, 1<<(bit%2))
		}
	}
	for _, slot := range c.slots {
		if slot.state != 0 {
			visit(slot.from, slot.to, slot.state)
		}
	}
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
	floor := scene.Floors[floorID]
	started := time.Now()
	graph := &npcNavigation{key: key, floorData: scene.npcFloors[floorID]}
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
	if scene.ObstacleSettings.Collisions && floor.Obstacles != nil {
		// Two offsets behind a free tip, one bisector per sector at
		// a junction. Never use a wall endpoint as a turning point.
		ends := map[geom.ScenePoint][]float64{}
		index := scene.obstacleIndex(floor, ss.Ruleset.obstaclePlan)
		for _, e := range index.edges {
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
				// A straight chord suffices inside a convex sector between
				// bilateral walls. Keep all sectors for one-way movement.
				if len(index.movement) != 0 || b-a > math.Pi+1e-12 {
					offset((a + b) / 2)
				}
			}
		}
	}
	// Count is bounded by the source geometry. Keep every region.
	indexNPCPoints(graph.nodes, false)
	graph.edges.size = len(graph.nodes)
	graph.reuseEdges(scene.npcNav[floorID])
	graph.compileTime = time.Since(started)
	scene.npcNav[floorID] = graph
	scene.npcWork.GraphBuilds++
	return graph
}

// A door edit can reorder the tree. Match endpoints by position and
// leave only affected links for the next search to check lazily.
func (g *npcNavigation) reuseEdges(old *npcNavigation) {
	if old == nil || old.edges.count == 0 {
		return
	}
	edited, ok := old.floorData.changedEdges(g.floorData)
	if !ok {
		return
	}
	ids := make(map[geom.ScenePoint]int, len(g.nodes))
	for i, p := range g.nodes {
		ids[p] = i
	}
	remap := make([]int, len(old.nodes))
	for i, p := range old.nodes {
		id, ok := ids[p]
		if !ok {
			id = -1
		}
		remap[i] = id
	}
	old.edges.each(func(a, b int, state uint64) {
		i, j := remap[a], remap[b]
		if i < 0 || j < 0 {
			return
		}
		from, to := old.nodes[a], old.nodes[b]
		for _, e := range edited {
			if e.blocks(from, to) {
				return
			}
		}
		g.edges.put(i, j, state)
	})
}

func (scene *Scene) prepareNPCNavigation(ss *Session) {
	// Build only for floors with active intentions or a previously used graph.
	for floor := range scene.npcNav {
		scene.npcNavigation(ss, floor)
	}
	for id := range scene.NPCOrders {
		if t, ok := scene.Tokens[id]; ok && scene.npcNav[t.FloorID] == nil {
			scene.npcNavigation(ss, t.FloorID)
		}
	}
	if scene.NPCBehavior != nil {
		for id, actor := range scene.NPCBehavior.Actors {
			if t, ok := scene.Tokens[id]; actor.Enabled && ok && scene.npcNav[t.FloorID] == nil {
				scene.npcNavigation(ss, t.FloorID)
			}
		}
	}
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

// Indices are local to this exact k-d tree. Rebuild on geometry changes,
// even when some directed edge tests can be reused. At most 280 KiB/floor.
type npcNeighbourRow struct {
	count    uint16
	ids      [64]uint16
	far      [4]uint16
	farCount uint8
	farReady bool
}

func (row *npcNeighbourRow) store(near []npcNeighbour) {
	for i, n := range near {
		row.ids[i] = uint16(n.id)
	}
	row.count = uint16(len(near))
	row.farReady = false
}

// Prepare a few more rows for future trips out of the unused visit budget.
// Never scan the whole graph on editor exit or on the first player command.
func (g *npcNavigation) prepareNeighbours(remaining int) {
	n := len(g.nodes)
	if n <= 17 || n > npcMatrixLimit || g.prepared == n || remaining <= 0 {
		return
	}
	if g.neighbours == nil {
		g.neighbours = make([]npcNeighbourRow, n)
	}
	var scratch [64]npcNeighbour
	v := npcVicinity{nodes: g.nodes, remaining: min(remaining, npcMatrixLimit+1)}
	for limit := min(n, g.prepared+4); g.prepared < limit; g.prepared++ {
		row := &g.neighbours[g.prepared]
		if int(row.count) >= min(64, n-1) {
			continue
		}
		v.near = scratch[:0]
		v.collect(g.nodes[g.prepared], 0, n, false)
		if v.remaining <= 0 {
			return
		}
		row.store(v.near)
	}
}

// The first 16 entries of a complete row are the first pass of A*.
// A restricted territory can have different nearest neighbours. Arbitrary
// start positions and oversized graphs also keep the exact tree query.
func (g *npcNavigation) nearest(v *npcVicinity, id int, p geom.ScenePoint) []uint16 {
	v.near = v.near[:0]
	k := cap(v.near)
	var row *npcNeighbourRow
	if id < len(g.nodes) && len(g.nodes) <= npcMatrixLimit && v.territory == nil {
		if g.neighbours == nil {
			g.neighbours = make([]npcNeighbourRow, len(g.nodes))
		}
		row = &g.neighbours[id]
		if int(row.count) >= k {
			return row.ids[:k]
		}
	}
	v.collect(p, 0, len(g.nodes), false)
	if row != nil && v.remaining > 0 {
		row.store(v.near)
	}
	return nil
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

// Reject wall crossings before scanning walkable polygon rings.
func (scene *Scene) npcCanWalk(floor string, presets *board.CompiledObstaclePresets, a, b geom.ScenePoint) bool {
	return scene.obstaclesAllowMove(presets, floor, a, b) && canMoveTokenThroughAreas(scene, floor, a, b)
}

func (g *npcNavigation) link(scene *Scene, floor string, i, j int) bool {
	if state := g.edges.get(i, j); state != 0 {
		scene.npcWork.CacheHits++
		return state == npcOpenEdge
	}
	scene.npcWork.EdgeChecks++
	allowed := scene.npcCanWalk(floor, g.floorData.presets, g.nodes[i], g.nodes[j])
	if allowed {
		g.edges.put(i, j, npcOpenEdge)
		if i < len(g.neighbours) {
			g.neighbours[i].farReady = false
		}
	} else {
		g.edges.put(i, j, npcBlockedEdge)
	}
	return allowed
}

func (scene *Scene) findNPCPath(ss *Session, floorID string, from, to geom.ScenePoint) ([]geom.ScenePoint, error) {
	return scene.findNPCPathWithin(ss, floorID, from, to, nil)
}

func (scene *Scene) findNPCPathWithin(ss *Session, floorID string, from, to geom.ScenePoint, boundary *SceneRegion) ([]geom.ScenePoint, error) {
	return scene.searchNPCPath(ss, floorID, from, to, boundary, nil)
}

func (scene *Scene) searchNPCPath(ss *Session, floorID string, from, to geom.ScenePoint, boundary *SceneRegion, pref *npcPreference, profile ...passageRules) ([]geom.ScenePoint, error) {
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
	if len(profile) > 0 {
		limits.passage = profile[0]
	}
	individual := len(limits.passage) != 0
	if scene.movementAllowed(floorID, from, to, limits) {
		scene.npcWork.Direct++
		return []geom.ScenePoint{to}, nil
	}
	npcGeometry(ss, scene, floorID)
	regions := scene.npcFloors[floorID].regions()
	if !individual && regions.locate(from).separate(regions.locate(to)) {
		scene.npcWork.RegionRejects++
		scene.npcWork.Blocked++
		return nil, fmt.Errorf("цель NPC в изолированной области")
	}
	graph := scene.npcNavigation(ss, floorID)
	allows := func(a, b geom.ScenePoint) bool {
		return scene.obstaclesAllowMovement(limits.presets, floorID, a, b, limits.passage) &&
			canMoveTokenThroughAreas(scene, floorID, a, b)
	}
	if pref != nil {
		pref.init(scene, graph, to, started.Unix())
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
	if boundary == nil && start > 17 && start <= npcMatrixLimit && graph.prepared < start {
		defer func() { graph.prepareNeighbours(nearby.remaining) }()
	}
	initialChecks := scene.npcWork.EdgeChecks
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
					if pref != nil && pass == 0 && !dense && boundary == nil && i < start && visits[i].parent < len(graph.neighbours) {
						row := &graph.neighbours[visits[i].parent]
						if slices.Contains(row.far[:row.farCount], uint16(i)) {
							pref.farLinks++
						}
					}
					path = append(path, point(i))
				}
				slices.Reverse(path)
				traffic := recordingTraffic(ss, scene, floorID)
				if traffic != nil {
					traffic.path(graph, from, path, 0)
				}
				// Bound shortcut checks too. Each unsimplified link has
				// already passed the directional movement test.
				out := path[:0]
				at := from
				for i := 0; i < len(path); {
					j := len(path) - 1
					for j > i {
						if scene.npcWork.EdgeChecks-initialChecks >= maxNPCNavChecks {
							j = i
							break
						}
						scene.npcWork.EdgeChecks++
						if allows(at, path[j]) {
							break
						}
						j--
					}
					if !individual && pref != nil && !pref.splitTried && j > i {
						if turn, ok := pref.split(scene, floorID, limits.presets, initialChecks, at, path[i:j+1]); ok {
							out = append(out, turn)
						}
					}
					at = path[j]
					out = append(out, at)
					i = j + 1
				}
				if traffic != nil {
					traffic.path(graph, from, out, 1)
				}
				return out, nil
			}
			p := point(v.id)
			count := start
			var cached, far []uint16
			if !dense {
				cached = graph.nearest(&nearby, v.id, p)
				count = len(nearby.near)
				if cached != nil {
					count = len(cached)
					scene.npcWork.NeighbourHits++
					if pref != nil && pass == 0 {
						far = graph.distant(v.id, pref.seed, &nearby.remaining)
						count += len(far)
					}
				}
			}
			for j := -1; j < count; j++ {
				if nearby.remaining <= 0 || scene.npcWork.EdgeChecks-initialChecks >= maxNPCNavChecks {
					scene.npcWork.BudgetStops++
					return nil, errNPCNavBudget
				}
				nearby.remaining--
				i := goal
				if j >= 0 {
					if dense {
						i = j
					} else if cached != nil {
						if j < len(cached) {
							i = int(cached[j])
						} else {
							i = int(far[j-len(cached)])
						}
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
				// For undiscovered vertices most dense candidates can be
				// rejected from the matrix without computing a distance.
				var cost float64
				if w.index >= 0 {
					distance := npcDistance(p, q)
					if v.cost+distance >= w.cost {
						continue
					}
					cost = v.cost + pref.cost(p, q, distance)
					if cost >= w.cost {
						continue
					}
				}
				var allowed bool
				if !individual && v.id < start && i < start {
					allowed = graph.link(scene, floorID, v.id, i)
				} else {
					scene.npcWork.EdgeChecks++
					allowed = allows(p, q)
				}
				if !allowed {
					continue
				}
				if w.index < 0 {
					cost = v.cost + pref.cost(p, q, npcDistance(p, q))
				}
				w.parent, w.cost, w.score = v.id, cost, cost+npcDistance(q, to)
				if w.index < 0 {
					heap.Push(&frontier, w)
				} else {
					heap.Fix(&frontier, w.index)
				}
				// Only an unpenalized finish attains the Euclidean lower bound.
				if i == goal && pref == nil {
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
