package server

import (
	"fmt"
	"math"
	"slices"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

const (
	maxNPCNavPoints  = 2048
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
	key     npcGeometryKey
	nodes   []geom.ScenePoint
	edges   map[[2]int]bool
	limited bool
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
	if key.collisions && key.obstacles != nil {
		ends := map[geom.ScenePoint]bool{}
		for _, e := range scene.obstacleIndex(floor, key.presets).edges {
			ends[geom.ScenePoint{X: e[0], Y: e[1]}] = true
			ends[geom.ScenePoint{X: e[2], Y: e[3]}] = true
		}
		vertices := make([]geom.ScenePoint, 0, len(ends))
		for p := range ends {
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
	scene.npcNav[floorID] = graph
	scene.npcWork.GraphBuilds++
	return graph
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
	// Start and destination are transient nodes. The cached edges apply only
	// to this floor's common geometry, independent of the current assignment.
	nodes := make([]geom.ScenePoint, 0, len(graph.nodes)+2)
	// A rectangle is convex. Restrict both endpoints of every graph edge
	// (including shortcuts), keeping the original shared edge cache keys.
	nodes = append(nodes, graph.nodes...)
	start := len(nodes)
	goal := start + 1
	nodes = append(nodes, from, to)
	cost := make([]float64, len(nodes))
	visited := make([]bool, len(nodes))
	parent := make([]int, len(nodes))
	for i := range cost {
		visited[i] = boundary != nil && !npcContains(*boundary, nodes[i])
		cost[i] = math.Inf(1)
		parent[i] = -1
	}
	cost[start] = 0
	checks := 0
	for {
		current := -1
		best := math.Inf(1)
		for i, node := range nodes {
			if visited[i] {
				continue
			}
			score := cost[i] + npcDistance(node, to)
			if score < best {
				current, best = i, score
			}
		}
		if current < 0 {
			break
		}
		if current == goal {
			path := []geom.ScenePoint{}
			for i := goal; i != start; i = parent[i] {
				if len(path) == maxNPCPathPoints {
					return nil, fmt.Errorf("маршрут NPC слишком сложный")
				}
				path = append(path, nodes[i])
			}
			slices.Reverse(path)
			// Remove unnecessary short corners only if the resulting edge passes
			// the same directional test as an ordinary move.
			output := path[:0]
			at := from
			for i := 0; i < len(path); {
				j := len(path) - 1
				for j > i && !scene.movementAllowed(floorID, at, path[j], limits) {
					j--
				}
				at = path[j]
				output = append(output, at)
				i = j + 1
			}
			return output, nil
		}
		visited[current] = true
		for i, toNode := range nodes {
			if visited[i] {
				continue
			}
			distance := cost[current] + npcDistance(nodes[current], toNode)
			if distance >= cost[i] {
				continue
			}
			k := [2]int{current, i}
			allowed, ok := graph.edges[k]
			if !ok {
				if checks >= maxNPCNavChecks {
					return nil, fmt.Errorf("исчерпан бюджет поиска пути NPC")
				}
				checks++
				scene.npcWork.EdgeChecks++
				allowed = scene.movementAllowed(floorID, nodes[current], toNode, limits)
				if current < start && i < start && len(graph.edges) < maxNPCNavChecks {
					graph.edges[k] = allowed
				}
			}
			if allowed {
				cost[i], parent[i] = distance, current
			}
		}
	}
	if graph.limited {
		return nil, fmt.Errorf("исчерпан предел навигационных точек этажа")
	}
	return nil, fmt.Errorf("путь к цели NPC перекрыт")
}
