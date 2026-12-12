package main

import (
	"cmp"
	"math"
	"slices"
)

// Coordinates only. This is also the wire format of the player projection.
type obstacleEdge [4]float64

type obstacleIndexNode struct {
	bounds      AABB
	left, right int
	first, end  int
}

type obstacleIndex struct {
	edges    []obstacleEdge
	directed map[obstacleEdge]int
	nodes    []obstacleIndexNode
	version  uint64
}

type preparedObstacles struct {
	geometry *ObstacleGeometry
	presets  *compiledObstaclePresets
	index    obstacleIndex
}

func segmentBounds(a, b ScenePoint) AABB {
	return AABB{MinX: min(a.X, b.X), MinY: min(a.Y, b.Y), MaxX: max(a.X, b.X), MaxY: max(a.Y, b.Y)}
}

func (e obstacleEdge) bounds() AABB {
	return segmentBounds(ScenePoint{X: e[0], Y: e[1]}, ScenePoint{X: e[2], Y: e[3]})
}

// Each edge occurs in exactly one leaf, including very long diagonal edges.
func (ix *obstacleIndex) build(first, end int) int {
	bounds := ix.edges[first].bounds()
	for _, e := range ix.edges[first+1 : end] {
		b := e.bounds()
		bounds.MinX, bounds.MinY = min(bounds.MinX, b.MinX), min(bounds.MinY, b.MinY)
		bounds.MaxX, bounds.MaxY = max(bounds.MaxX, b.MaxX), max(bounds.MaxY, b.MaxY)
	}
	node := obstacleIndexNode{bounds: bounds, first: first, end: end}
	if end-first > 8 {
		axis := 0
		if bounds.MaxY-bounds.MinY > bounds.MaxX-bounds.MinX {
			axis = 1
		}
		slices.SortFunc(ix.edges[first:end], func(a, b obstacleEdge) int {
			return cmp.Compare(a[axis]+a[axis+2], b[axis]+b[axis+2])
		})
		mid := first + (end-first)/2
		node.left, node.right = ix.build(first, mid), ix.build(mid, end)
	}
	index := len(ix.nodes)
	ix.nodes = append(ix.nodes, node)
	return index
}

func (scene *Scene) obstacleIndex(floor Floor, presets *compiledObstaclePresets) obstacleIndex {
	if floor.Obstacles == nil {
		return obstacleIndex{}
	}
	runtime := scene.ensureRuntime()
	if cached, ok := runtime.preparedObstacles[floor.ID]; ok && cached.geometry == floor.Obstacles {
		if cached.presets == presets {
			return cached.index
		}
		if cached.presets.movementSignature() == presets.movementSignature() {
			cached.presets = presets
			runtime.preparedObstacles[floor.ID] = cached
			return cached.index
		}
	}
	var index obstacleIndex
	for _, key := range sortedDefinitionIDs(floor.Obstacles.Segments) {
		segment := floor.Obstacles.Segments[key]
		blocks := segment.properties(presets).BlocksMovement
		if blocks != nil && *blocks {
			a, b := floor.Obstacles.Nodes[segment.A], floor.Obstacles.Nodes[segment.B]
			index.edges = append(index.edges, obstacleEdge{a.X, a.Y, b.X, b.Y})
		}
	}
	if len(index.edges) > 0 {
		index.build(0, len(index.edges))
		runtime.obstacleBuilds++
		index.version = runtime.obstacleBuilds
	}
	runtime.preparedObstacles[floor.ID] = preparedObstacles{floor.Obstacles, presets, index}
	return index
}

func (ix *obstacleIndex) allowsRay(e obstacleEdge, from ScenePoint) bool {
	if ix.directed == nil {
		return true
	}
	side := ix.directed[e]
	return side == 0 || float64(side)*obstacleDeterminant(e[2]-e[0], e[3]-e[1], from.X-e[0], from.Y-e[1]) >= 0
}
func (ix obstacleIndex) blocks(from, to ScenePoint) bool {
	return len(ix.nodes) > 0 && ix.query(len(ix.nodes)-1, segmentBounds(from, to), from, to)
}

func (ix obstacleIndex) query(i int, bounds AABB, from, to ScenePoint) bool {
	node := ix.nodes[i]
	if !node.bounds.intersects(bounds) {
		return false
	}
	if node.end-node.first > 8 {
		return ix.query(node.left, bounds, from, to) || ix.query(node.right, bounds, from, to)
	}
	for _, edge := range ix.edges[node.first:node.end] {
		if ix.allowsRay(edge, from) && edge.bounds().intersects(bounds) && edge.blocks(from, to) {
			return true
		}
	}
	return false
}

// A token already on the line can leave it. Non-collinear arrivals at either
// endpoint or the interior stop short, so a second update cannot pass through
// a shared vertex or leave the wall from the opposite side.
func (e obstacleEdge) blocks(from, to ScenePoint) bool {
	sx, sy := e[2]-e[0], e[3]-e[1]
	p := obstacleDeterminant(sx, sy, from.X-e[0], from.Y-e[1])
	q := obstacleDeterminant(sx, sy, to.X-e[0], to.Y-e[1])
	if p == 0 || p > 0 && q > 0 || p < 0 && q < 0 {
		return false
	}
	rx, ry := to.X-from.X, to.Y-from.Y
	a := obstacleDeterminant(rx, ry, e[0]-from.X, e[1]-from.Y)
	b := obstacleDeterminant(rx, ry, e[2]-from.X, e[3]-from.Y)
	return min(a, b) <= 0 && max(a, b) >= 0
}

// Ignore rounding in an almost-cancelled determinant. Keep the tolerance
// relative to the products so it never acts as physical wall thickness.
func obstacleDeterminant(x, y, dx, dy float64) float64 {
	a, b := x*dy, y*dx
	d := a - b
	if math.Abs(d) <= 4*(0x1p-52)*(math.Abs(a)+math.Abs(b)) {
		return 0
	}
	return d
}

func (scene *Scene) obstaclesAllowMove(presets *compiledObstaclePresets, floorID string, from, to ScenePoint) bool {
	if !scene.ObstacleSettings.Collisions {
		return true
	}
	floor, ok := scene.Floors[floorID]
	if !ok || math.IsNaN(from.X+from.Y+to.X+to.Y) {
		return false
	}
	return !scene.obstacleIndex(floor, presets).blocks(from, to)
}

type obstacleProjection struct {
	FloorID  string            `json:"floorId"`
	Version  uint64            `json:"version,omitempty"`
	Edges    []obstacleEdge    `json:"edges,omitempty"`
	Geometry *ObstacleGeometry `json:"geometry,omitempty"`
	Lines    []wallLine        `json:"lines,omitempty"`
}

type wallLine struct {
	Edge      obstacleEdge `json:"edge"`
	Color     string       `json:"color"`
	LineWidth float64      `json:"lineWidth,omitempty"`
}

func projectObstacles(ss *Session, scene *Scene, floorID string, player bool) obstacleProjection {
	floor := scene.Floors[floorID]
	view := obstacleProjection{FloorID: floorID}
	if !player {
		view.Geometry = floor.Obstacles
	}
	if floor.Obstacles != nil {
		for _, id := range sortedDefinitionIDs(floor.Obstacles.Segments) {
			s := floor.Obstacles.Segments[id]
			color, _, _ := s.visual(ss.Ruleset.obstaclePlan)
			if color == "" || player && s.Hidden {
				continue
			}
			a, b := floor.Obstacles.Nodes[s.A], floor.Obstacles.Nodes[s.B]
			width := s.lineWidth(ss.Ruleset.obstaclePlan)
			if width == 1.5 {
				width = 0
			} // Omit the default from the wire representation.
			view.Lines = append(view.Lines, wallLine{Edge: obstacleEdge{a.X, a.Y, b.X, b.Y}, Color: color, LineWidth: width})
		}
	}
	if scene.ObstacleSettings.Collisions {
		index := scene.obstacleIndex(floor, ss.Ruleset.obstaclePlan)
		view.Edges, view.Version = index.edges, index.version
	}
	return view
}

func (s *Server) publishObstacleFloor(ss *Session, scene *Scene, floorID string) {
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID != scene.ID || !sceneVisible(scene, p.member) || p.playerPreview && !scene.Published {
			continue
		}
		message := map[string]any{"type": "obstacleFloor", "sceneId": scene.ID, "revision": scene.Revision, "floorId": floorID,
			"geometryRevision": scene.Floors[floorID].GeometryRevision}
		if currentFloorForPeer(p, scene) == floorID {
			message["obstacles"] = projectObstacles(ss, scene, floorID, peerUsesPlayerProjection(p))
			v := visionForPeer(ss, scene, p, floorID)
			message["actionDoors"] = projectActionDoors(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p))
			message["actionHints"] = projectActionHints(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p))
		}
		s.send(p, message)
	}
}
