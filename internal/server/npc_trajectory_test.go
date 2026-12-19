package server

import (
	"math"
	"slices"
	"testing"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func TestNPCTrajectoryVariesWithoutMovingDestination(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	goal := geom.ScenePoint{X: 60}
	direct := []geom.ScenePoint{goal}
	first := sc.npcTrajectory(ss, npc, 5, nil, direct)
	if len(first) != 2 || first[0].Y == 0 || first[1] != goal || !slices.Equal(first, sc.npcTrajectory(ss, npc, 5, nil, direct)) {
		t.Fatal("missing or unstable direct offset", first)
	}
	npc.ID = "other"
	if slices.Equal(first, sc.npcTrajectory(ss, npc, 5, nil, direct)) {
		t.Fatal("different actors walking an identical line")
	}
	narrow := SceneRegion{Left: 0, Right: 60, Top: -.01, Bottom: .01}
	if !slices.Equal(direct, sc.npcTrajectory(ss, npc, 5, &narrow, direct)) {
		t.Fatal("left narrow territory")
	}
	// A wall that runs alongside the original segment must never be crossed.
	npcRoomFixture(sc, npc.FloorID, false, 0)
	npc.Y = -32.01
	path := []geom.ScenePoint{{X: 100, Y: npc.Y}}
	shifted := sc.npcTrajectory(ss, npc, 5, nil, path)
	if len(shifted) != 2 || shifted[0].Y >= npc.Y || shifted[1] != path[0] {
		t.Fatal("walk through wall or no fallback to free side", shifted)
	}
}

func TestNPCTrajectoryCornerAndWorkBounds(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	npcRoomFixture(sc, npc.FloorID, false, 0)
	npc.Y = -32.001
	corner := geom.ScenePoint{X: 80.001, Y: npc.Y}
	goal := geom.ScenePoint{X: corner.X, Y: 60}
	original := []geom.ScenePoint{corner, goal}
	path := sc.npcTrajectory(ss, npc, 5, nil, original)
	if len(path) != 4 || path[3] != goal || original[0] != corner || sc.npcWork.RoundedTurns != 1 {
		t.Fatal("corner did not round", path)
	}
	if npcDistance(path[1], corner) < 4.5 || path[0].X >= path[1].X || path[2].Y <= path[1].Y {
		t.Fatal("wide street collapsed onto a tip or reversed a chord", path)
	}
	at := auraPoint(npc)
	for _, p := range path {
		if !sc.movementAllowed(npc.FloorID, at, p, tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}) {
			t.Fatal("corner cut through building", at, p)
		}
		at = p
	}
	npc.ID = "different"
	other := sc.npcTrajectory(ss, npc, 5, nil, original)
	if len(other) != 4 || npcDistance(path[0], path[1]) == npcDistance(other[0], other[1]) {
		t.Fatal("corner radius identical for different actors")
	}
	before := sc.npcWork.OffsetChecks
	long := make([]geom.ScenePoint, maxNPCPathPoints)
	for i := range long {
		long[i] = geom.ScenePoint{X: -float64(i+1) * 20, Y: npc.Y}
	}
	out := sc.npcTrajectory(ss, npc, 5, nil, long)
	if len(out) > maxNPCPathPoints || out[len(out)-1] != long[len(long)-1] || sc.npcWork.OffsetChecks-before > 48 {
		t.Fatal("lost path tail or exceeded variation budget")
	}
}

func TestNPCTrajectoryUsesStreetWidthAfterEdit(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	f := sc.Floors[npc.FloorID]
	f.WalkableMode = board.WalkableModeRestricted
	goal := geom.ScenePoint{X: 80}
	for _, w := range []float64{12, 4, .1} {
		poly, err := geom.RectanglePolygon(geom.AABB{MinX: -1, MaxX: 81, MinY: -.01, MaxY: w - .01})
		if err != nil {
			t.Fatal(err)
		}
		f.WalkableComponents = []geom.WalkableComponent{{Polygon: poly}}
		f.GeometryRevision++
		sc.Floors[f.ID] = f
		path := sc.npcTrajectory(ss, npc, 5, nil, []geom.ScenePoint{goal})
		if w < 1 {
			if len(path) != 1 || path[0] != goal {
				t.Fatal("forced offset in slit", path)
			}
			continue
		}
		if len(path) != 3 || path[2] != goal || path[0].Y != path[1].Y || math.Abs((path[0].Y+.01)/w-.5) > .174 {
			t.Fatalf("width %g did not move the route into the street: %v", w, path)
		}
	}
}

func TestNPCBankWithoutWalls(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	sc.ObstacleSettings.Collisions = false
	f := sc.Floors[npc.FloorID]
	f.WalkableMode = board.WalkableModeRestricted
	// Land between the outer boundary at y=0 and the excluded river at
	// y=12. The two edges have opposite inward normals.
	poly, err := geom.NormalizePolygon(geom.Polygon{
		Outer: []geom.ScenePoint{{X: -10}, {X: 110}, {X: 110, Y: 60}, {X: -10, Y: 60}},
		Holes: [][]geom.ScenePoint{{{X: 0, Y: 12}, {X: 100, Y: 12}, {X: 100, Y: 32}, {X: 0, Y: 32}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.WalkableComponents = []geom.WalkableComponent{{Polygon: poly}}
	f.GeometryRevision++
	sc.Floors[f.ID] = f
	for _, y := range []float64{0, 12} {
		for _, dx := range []float64{-35, 35, -6, 6} {
			npc.X, npc.Y = 50, y
			goal := geom.ScenePoint{X: npc.X + dx, Y: y}
			path := sc.npcTrajectory(ss, npc, 5, nil, []geom.ScenePoint{goal})
			if len(path) < 2 || len(path) > 3 || path[len(path)-1] != goal {
				t.Fatalf("no offset on bank %g, dx=%g: %v", y, dx, path)
			}
			at := auraPoint(npc)
			for i, p := range path {
				if i < len(path)-1 && (p.Y <= 0 || p.Y >= 12 || math.Abs(p.Y-y) < .45) {
					t.Fatalf("wrong bank: %v", path)
				}
				if !CanMoveTokenSegment(sc, f.ID, at, p) {
					t.Fatalf("entered excluded area: %v", path)
				}
				at = p
			}
		}
	}
	// Near-collinear, closely spaced points must not pin the route
	// back to the bank between longer legs.
	npc.X, npc.Y = 10, 12
	base := []geom.ScenePoint{{X: 40, Y: 12}, {X: 41, Y: 12}, {X: 90, Y: 12}}
	path := sc.npcTrajectory(ss, npc, 5, nil, base)
	if len(path) != 3 || path[0].Y >= 9 || path[1].Y != path[0].Y || path[2] != base[2] {
		t.Fatal("short edge pulled route onto waterline", path)
	}
	strip := SceneRegion{Left: 0, Right: 100, Top: 11.99, Bottom: 12}
	if got := sc.npcTrajectory(ss, npc, 5, &strip, base); !slices.Equal(got, base) {
		t.Fatal("left narrow strip to avoid water", got)
	}
}

func TestNPCTurnPriorityAndEarlyRejoin(t *testing.T) {
	path := []geom.ScenePoint{{X: 30}, {X: 60, Y: 16}, {X: 60, Y: 50}, {X: 10, Y: 50}}
	if priority := npcTurnPriority(geom.ScenePoint{}, path, 1, 1); priority != [2]int{1, 2} {
		t.Fatal("shallow bend consumed a sharp turn's slot", priority)
	}
	// The horizontal street narrows far beyond the bend. Its upper
	// shoulder blocks a straight chord exit, but the centreline is open.
	bend := npcBend{prev: geom.ScenePoint{X: -20}, at: geom.ScenePoint{X: -20}, next: geom.ScenePoint{X: 50}, ny: 1, span: 3, offset: 5, dot: .85}
	wall := obstacleEdge{25, .1, 25, 10}
	allowed := func(a, b geom.ScenePoint) bool { return !wall.blocks(a, b) }
	out := bend.appendTo(nil, 2, true, 1, allowed)
	if len(out) != 3 || out[2] != (geom.ScenePoint{X: 20}) || out[0].Y != 5 {
		t.Fatal("failed to rejoin before obstruction", out)
	}
	at := bend.at
	for _, p := range append(out, bend.next) {
		if !allowed(at, p) {
			t.Fatal("invalid rejoin", at, p)
		}
		at = p
	}
}
