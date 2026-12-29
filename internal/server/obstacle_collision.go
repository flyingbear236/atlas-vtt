package server

import (
	"cmp"
	"math"
	"slices"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

// Coordinates only. This is also the wire format of the player projection.
type obstacleEdge [4]float64

type obstacleIndexNode struct {
	bounds      geom.AABB
	left, right int
	first, end  int
}

type obstacleIndex struct {
	edges    []obstacleEdge
	directed map[obstacleEdge]int
	nodes    []obstacleIndexNode
	version  uint64
	movement map[obstacleEdge]movementRule
	passages map[obstacleEdge][]passageObstacle
	wire     [][]float64
}

type movementRule struct {
	side int
} // side 2 = no block
func originSide(e obstacleEdge, from geom.ScenePoint) int {
	d := obstacleDeterminant(e[2]-e[0], e[3]-e[1], from.X-e[0], from.Y-e[1])
	if d > 0 {
		return 1
	}
	if d < 0 {
		return -1
	}
	return 0
}
func appliesOnSide(side int, e obstacleEdge, from geom.ScenePoint) bool {
	return side == 0 || side == originSide(e, from)
}

type preparedObstacles struct {
	geometry *board.ObstacleGeometry
	presets  *board.CompiledObstaclePresets
	index    obstacleIndex
}

func segmentBounds(a, b geom.ScenePoint) geom.AABB {
	return geom.AABB{MinX: min(a.X, b.X), MinY: min(a.Y, b.Y), MaxX: max(a.X, b.X), MaxY: max(a.Y, b.Y)}
}

func (e obstacleEdge) bounds() geom.AABB {
	return segmentBounds(geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]})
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

func (scene *Scene) obstacleIndex(floor board.Floor, presets *board.CompiledObstaclePresets) obstacleIndex {
	if floor.Obstacles == nil {
		return obstacleIndex{}
	}
	runtime := scene.ensureRuntime()
	if cached, ok := runtime.preparedObstacles[floor.ID]; ok && cached.geometry == floor.Obstacles {
		if cached.presets == presets {
			return cached.index
		}
		if cached.presets.HasIndividualPassage() == presets.HasIndividualPassage() &&
			cached.presets.MovementSignature() == presets.MovementSignature() {
			cached.presets = presets
			runtime.preparedObstacles[floor.ID] = cached
			return cached.index
		}
	}
	index := obstacleIndex{movement: map[obstacleEdge]movementRule{}}
	if presets.HasIndividualPassage() {
		index.passages = map[obstacleEdge][]passageObstacle{}
	}
	for _, key := range defs.SortedIDs(floor.Obstacles.Segments) {
		segment := floor.Obstacles.Segments[key]
		p := segment.Properties(presets)
		blocked := p.BlocksMovement != nil && *p.BlocksMovement
		if !blocked {
			continue
		}
		a, b := floor.Obstacles.Nodes[segment.A], floor.Obstacles.Nodes[segment.B]
		side := board.Side(p.MovementSide)
		if geom.PointLess(b, a) {
			a, b = b, a
			side = -side
		}
		e := obstacleEdge{a.X, a.Y, b.X, b.Y}
		if index.passages != nil {
			entry := passageObstacle{kind: segment.Kind, preset: segment.PresetID, side: side}
			if !slices.Contains(index.passages[e], entry) {
				index.passages[e] = append(index.passages[e], entry)
			}
		}
		rule, exists := index.movement[e]
		if !exists {
			index.edges = append(index.edges, e)
			rule.side = 2
		}
		if blocked {
			if rule.side == 2 {
				rule.side = side
			} else if rule.side != side {
				rule.side = 0
			}
		}
		index.movement[e] = rule
	}
	for _, e := range index.edges {
		rule := index.movement[e]
		coords := []float64{e[0], e[1], e[2], e[3]}
		if rule.side != 0 {
			coords = append(coords, float64(rule.side))
		}
		index.wire = append(index.wire, coords)
		if rule == (movementRule{}) {
			delete(index.movement, e)
		}
	}

	if len(index.movement) == 0 {
		index.movement = nil
	}
	if len(index.edges) > 0 {
		index.build(0, len(index.edges))
		runtime.obstacleBuilds++
		index.version = runtime.obstacleBuilds
	}
	runtime.preparedObstacles[floor.ID] = preparedObstacles{floor.Obstacles, presets, index}
	return index
}

func (ix *obstacleIndex) allowsRay(e obstacleEdge, from geom.ScenePoint) bool {
	if ix.movement != nil {
		r := ix.movement[e]
		return r.side != 2 && appliesOnSide(r.side, e, from)
	}
	if ix.directed == nil {
		return true
	}
	side := ix.directed[e]
	return side == 0 || float64(side)*obstacleDeterminant(e[2]-e[0], e[3]-e[1], from.X-e[0], from.Y-e[1]) >= 0
}

func (ix obstacleIndex) blocks(from, to geom.ScenePoint) bool {
	return ix.blocksMovement(from, to, nil)
}

func (ix obstacleIndex) blocksMovement(from, to geom.ScenePoint, passage passageRules) bool {
	return len(ix.nodes) > 0 && ix.query(len(ix.nodes)-1, segmentBounds(from, to), from, to, passage)
}

func (ix obstacleIndex) containsPoint(point geom.ScenePoint) bool {
	return len(ix.nodes) != 0 && ix.queryPoint(len(ix.nodes)-1, point)
}

func (ix obstacleIndex) queryPoint(i int, point geom.ScenePoint) bool {
	node := ix.nodes[i]
	bounds := segmentBounds(point, point)
	if !node.bounds.Intersects(bounds) {
		return false
	}
	if node.end-node.first > 8 {
		return ix.queryPoint(node.left, point) || ix.queryPoint(node.right, point)
	}
	for _, edge := range ix.edges[node.first:node.end] {
		if edge.bounds().Intersects(bounds) && originSide(edge, point) == 0 {
			return true
		}
	}
	return false
}

func (ix obstacleIndex) query(i int, bounds geom.AABB, from, to geom.ScenePoint, passage passageRules) bool {
	node := ix.nodes[i]
	if !node.bounds.Intersects(bounds) {
		return false
	}
	if node.end-node.first > 8 {
		return ix.query(node.left, bounds, from, to, passage) || ix.query(node.right, bounds, from, to, passage)
	}
	for _, edge := range ix.edges[node.first:node.end] {
		if edge.bounds().Intersects(bounds) && edge.blocks(from, to) && ix.allowsRay(edge, from) {
			if len(passage) == 0 || len(ix.passages[edge]) == 0 {
				return true
			}
			for _, obstacle := range ix.passages[edge] {
				if appliesOnSide(obstacle.side, edge, from) && !passage.allows(obstacle) {
					return true
				}
			}
		}
	}
	return false
}

// A token already on the line can leave it. Non-collinear arrivals at either
// endpoint or the interior stop short, so a second update cannot pass through
// a shared vertex or leave the wall from the opposite side.
func (e obstacleEdge) blocks(from, to geom.ScenePoint) bool {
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

func (scene *Scene) obstaclesAllowMove(presets *board.CompiledObstaclePresets, floorID string, from, to geom.ScenePoint) bool {
	return scene.obstaclesAllowMovement(presets, floorID, from, to, nil)
}

func (scene *Scene) obstaclesAllowMovement(presets *board.CompiledObstaclePresets, floorID string, from, to geom.ScenePoint, passage passageRules) bool {
	return scene.obstacleMovementIssue(presets, floorID, from, to, passage) == ""
}

func (scene *Scene) obstacleMovementIssue(presets *board.CompiledObstaclePresets, floorID string, from, to geom.ScenePoint, passage passageRules) string {
	if !scene.ObstacleSettings.Collisions {
		return ""
	}
	floor, ok := scene.Floors[floorID]
	if !ok || math.IsNaN(from.X+from.Y+to.X+to.Y) {
		return movementBlockedIssue
	}
	index := scene.obstacleIndex(floor, presets)
	if index.blocksMovement(from, to, passage) {
		return movementBlockedIssue
	}
	if len(passage) != 0 && from != to && index.containsPoint(to) {
		return movementPlacementIssue
	}
	return ""
}

type obstacleProjection struct {
	FloorID  string                  `json:"floorId"`
	Version  uint64                  `json:"version,omitempty"`
	Edges    [][]float64             `json:"edges,omitempty"`
	Geometry *board.ObstacleGeometry `json:"geometry,omitempty"`
	Lines    []wallLine              `json:"lines,omitempty"`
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
	if player && floor.Obstacles != nil && !scene.ObstacleSettings.HideWallLines {
		for _, id := range defs.SortedIDs(floor.Obstacles.Segments) {
			s := floor.Obstacles.Segments[id]
			if s.Hidden {
				continue
			}
			// A legacy empty override meant "no dashes". Inherit the preset
			// colour again without rewriting persisted geometry.
			if s.Color != nil && *s.Color == "" {
				s.Color = nil
			}
			color, _, _ := s.Visual(ss.Ruleset.obstaclePlan)
			if color == "" {
				switch s.Kind {
				case "door":
					color = "#e7b579"
				case "window":
					color = "#83d9ec"
				case "custom":
					color = "#c6a9ec"
				default:
					color = "#ded6be"
				}
			}
			a, b := floor.Obstacles.Nodes[s.A], floor.Obstacles.Nodes[s.B]
			width := s.ResolvedLineWidth(ss.Ruleset.obstaclePlan)
			if width == 1.5 {
				width = 0
			} // Omit the default from the wire representation.
			view.Lines = append(view.Lines, wallLine{Edge: obstacleEdge{a.X, a.Y, b.X, b.Y}, Color: color, LineWidth: width})
		}
	}
	if scene.ObstacleSettings.Collisions {
		index := scene.obstacleIndex(floor, ss.Ruleset.obstaclePlan)
		view.Edges, view.Version = index.wire, index.version
	}
	return view
}

func (s *Server) publishObstacleFloor(ss *Session, scene *Scene, floorID string) {
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID != scene.ID || !sceneVisible(scene, p.member) {
			continue
		}
		message := map[string]any{"type": "obstacleFloor", "sceneId": scene.ID, "revision": scene.Revision, "floorId": floorID,
			"geometryRevision": scene.Floors[floorID].GeometryRevision}
		if currentFloorForPeer(p, scene) == floorID {
			message["obstacles"] = projectObstacles(ss, scene, floorID, peerUsesPlayerProjection(p))
			v := visionForPeer(ss, scene, p, floorID)
			message["movementWalls"] = projectMovementWalls(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p))
			message["actionDoors"] = projectActionDoors(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p))
			message["actionHints"] = p.trackActionHints(projectActionHints(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p)))
		}
		s.send(p, message)
	}
}
