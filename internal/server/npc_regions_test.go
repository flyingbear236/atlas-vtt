package server

import (
	"testing"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func npcRoomFixture(sc *Scene, floor string, open bool, side int) {
	f := sc.Floors[floor]
	block := true
	g := &board.ObstacleGeometry{
		Nodes: map[string]geom.ScenePoint{
			"a": {X: 20, Y: -32}, "b": {X: 20, Y: 32}, "c": {X: 80, Y: 32}, "d": {X: 80, Y: -32},
		},
		Segments: map[string]board.ObstacleSegment{},
	}
	for _, k := range []string{"ab", "bc", "cd", "da"} {
		seg := board.ObstacleSegment{A: k[:1], B: k[1:], Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block}}
		if k == "ab" {
			seg.Kind, seg.Open = "door", open
			seg.Overrides.MovementSide = &side
		}
		g.Segments[k] = seg
	}
	f.Obstacles = g
	sc.Floors[floor] = f
	sc.ObstacleSettings.Collisions = true
}

func TestNPCZoneSamplingAndRoomInvalidation(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	floor := npc.FloorID
	npcRoomFixture(sc, floor, false, 0)
	z := npcTestZone("square", floor, 32)
	z.Bounds = SceneRegion{Left: 0, Right: 64, Top: -8, Bottom: 8}
	sc.NPCBehavior = &npcBehavior{Zones: map[string]npcZone{z.ID: z}}
	p := defaultNPCSettings()
	p.Wait, p.Wander = 0, 0
	// The ordinary draw always lands inside the building.
	s.npcRandom = func() float64 { return .5 }
	order, path, reason := s.chooseNPC(ss, sc, npc, p, npcDanger{})
	if reason != "" || order.Zone != z.ID || order.Goal.Point.X >= 20 || !npcContains(z.Bounds, order.Goal.Point) ||
		len(path) != 1 || sc.npcWork.ZoneResamples != 1 || sc.npcWork.GraphBuilds != 0 {
		t.Fatalf("inaccessible draw was not replaced: %+v %v %s", order, path, reason)
	}
	regions := sc.npcFloors[floor].regions()
	if regions.zones[z.Bounds].tested != 8 {
		t.Fatal("prepared a whole zone in one decision")
	}
	inside := geom.ScenePoint{X: 40}
	if _, err := sc.findNPCPath(ss, floor, auraPoint(npc), inside); err == nil || sc.npcWork.RegionRejects != 1 || sc.npcWork.GraphBuilds != 0 {
		t.Fatal("started graph search into a sealed room")
	}
	if _, err := sc.findNPCPath(ss, floor, inside, geom.ScenePoint{X: 60}); err != nil {
		t.Fatal("lost travel inside the same room", err)
	}
	z.Bounds.Left = 24
	sc.NPCBehavior.Zones[z.ID] = z
	before := sc.npcWork.Searches
	if _, _, reason := s.chooseNPC(ss, sc, npc, p, npcDanger{}); reason == "" || sc.npcWork.Searches != before {
		t.Fatal("resized zone used stale points or attempted a futile search")
	}
	npc.X = 40
	if goal, _, reason := s.chooseNPC(ss, sc, npc, p, npcDanger{}); reason != "" || goal.Goal.Point.X < 24 {
		t.Fatal("room samples were specific to a different actor")
	}
	npc.X = 0
	npcRoomFixture(sc, floor, true, 0)
	if _, _, reason := s.chooseNPC(ss, sc, npc, p, npcDanger{}); reason != "" || sc.npcFloors[floor].regions() == regions {
		t.Fatal("opening the door did not invalidate connectivity and samples")
	}
	npcRoomFixture(sc, floor, false, -1)
	if _, _, reason := s.chooseNPC(ss, sc, npc, p, npcDanger{}); reason != "" || len(sc.npcFloors[floor].regions().rings) != 0 {
		t.Fatal("one-way door treated as a sealed wall")
	}
}

func TestNPCRegionIslandsAndWallBoundary(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	f := sc.Floors[npc.FloorID]
	f.WalkableMode = board.WalkableModeRestricted
	for _, x := range []float64{-5, 35} {
		poly, err := geom.RectanglePolygon(geom.AABB{MinX: x, MaxX: x + 10, MinY: -5, MaxY: 5})
		if err != nil {
			t.Fatal(err)
		}
		f.WalkableComponents = append(f.WalkableComponents, geom.WalkableComponent{Polygon: poly})
	}
	f.GeometryRevision++
	sc.Floors[f.ID] = f
	if _, err := sc.findNPCPath(ss, f.ID, auraPoint(npc), geom.ScenePoint{X: 40}); err == nil || sc.npcWork.GraphBuilds != 0 || sc.npcWork.RegionRejects != 1 {
		t.Fatal("searched disconnected islands")
	}
	var r npcRegions
	r.compileRooms(map[obstacleEdge]movementRule{{0, 0, 10, 10}: {}, {10, 10, 20, 0}: {}, {0, 0, 20, 0}: {}})
	a, b := r.locate(geom.ScenePoint{X: 5, Y: 5.0001}), r.locate(geom.ScenePoint{X: 5, Y: 4.9999})
	if !a.separate(b) || r.locate(geom.ScenePoint{X: 5, Y: 5}).separate(b) {
		t.Fatal("rounded across a diagonal or prevented departure from a wall")
	}
}
