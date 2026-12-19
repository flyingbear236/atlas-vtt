package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"time"

	geom "planar/internal/geometry"
)

func TestNPCTrafficClipsAndExtendsObservedMovement(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	start := time.Unix(500, 0)
	traffic := newNPCTraffic(ss, sc, npc.FloorID)
	rec := &npcRecording{scene: sc, traffic: traffic, start: start.Add(time.Second), moved: map[string]bool{}}
	to := npc
	to.X = 100
	r := &npcRoute{ss: ss, scene: sc, tokenID: "private-token", floor: npc.FloorID,
		step: npcRouteStep{phase: "move", path: auraPath{npc, to}, start: start, end: start.Add(10 * time.Second), speed: 10}}
	for _, sec := range []int{0, 2, 2, 4, 3} {
		rec.movement(r, start.Add(time.Duration(sec)*time.Second))
	}
	if len(traffic.Legs) != npcTrafficLegBytes || len(rec.moved) != 1 {
		t.Fatal("duplicate sample or missing movement")
	}
	for i, want := range []float64{10, 0, 40, 0, 10} {
		if got := math.Float64frombits(binary.LittleEndian.Uint64(traffic.Legs[i*8:])); got != want {
			t.Fatalf("coordinate %d got %v want %v", i, got, want)
		}
	}
	r.floor = "different"
	rec.movement(r, start.Add(5*time.Second))
	r.floor = npc.FloorID
	r.step.path.From.X = 40
	r.step.path.To.X = 0
	r.step.start = start.Add(4 * time.Second)
	r.step.end = start.Add(8 * time.Second)
	rec.movement(r, start.Add(5*time.Second))
	if len(traffic.Legs) != 2*npcTrafficLegBytes || math.Float64frombits(binary.LittleEndian.Uint64(traffic.Legs[16:])) != 40 {
		t.Fatal("joined an interrupted route or included another floor")
	}
	sc.MapTools.Calibration.MetersPerUnit = 2
	rec.movement(r, start.Add(6*time.Second))
	if !traffic.Changed || math.Float64frombits(binary.LittleEndian.Uint64(traffic.Legs[npcTrafficLegBytes+16:])) != 30 {
		t.Fatal("combined incompatible map scales")
	}
}

func TestNPCTrafficKeepsOneAutomaticZoneAcrossTerritories(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	z := npcTestZone("", npc.FloorID, 0)
	sc.NPCBehavior = &npcBehavior{}
	sc.npcPlaces = map[string]*npcPlaces{npc.FloorID: {zones: []npcZone{z}}}
	traffic := newNPCTraffic(ss, sc, npc.FloorID)
	for _, b := range []SceneRegion{{Left: -1, Right: 0, Top: -1, Bottom: 1}, {Left: 0, Right: 1, Top: -1, Bottom: 1}} {
		choices := sc.npcChoices(npc, npcSettings{}, &b)
		if len(choices) != 1 {
			t.Fatal("expected one eligible zone")
		}
		if box, ok := npcIntersection(choices[0].Bounds, &b); !ok || box != b {
			t.Fatal("destination region exceeded territory")
		}
		traffic.zone(choices[0]).Attempts++
	}
	if len(traffic.Zones) != 1 || traffic.Zones[0].Attempts != 2 {
		t.Fatal("attempts split across clipped rectangles")
	}
}

func TestNPCTrafficCountsDirectedPathsWithoutProbingEdges(t *testing.T) {
	_, ss, sc, tok := npcTestScene(t)
	floor := tok.FloorID
	z := npcTestZone("private-zone", floor, 50)
	sc.NPCBehavior = &npcBehavior{Zones: map[string]npcZone{z.ID: z}}
	traffic := newNPCTraffic(ss, sc, floor)
	if len(sc.npcNav) != 0 {
		t.Fatal("recording eagerly built navigation")
	}
	a, b, c := geom.ScenePoint{}, geom.ScenePoint{X: 1}, geom.ScenePoint{Y: 1}
	g := &npcNavigation{key: traffic.key, nodes: []geom.ScenePoint{a, b, c}, edges: npcEdgeCache{size: 3}}
	g.edges.put(0, 1, npcOpenEdge)
	g.edges.put(1, 0, npcBlockedEdge)
	g.edges.put(1, 2, npcOpenEdge)
	traffic.path(g, a, []geom.ScenePoint{b, c}, 0)
	traffic.path(g, a, []geom.ScenePoint{c}, 1)
	traffic.path(g, c, []geom.ScenePoint{a}, 0)
	traffic.zone(z).Attempts++
	traffic.finish(ss, sc)
	if sc.npcWork.EdgeChecks != 0 || len(traffic.Matrix) != 8 || traffic.Matrix[0] != 72 || traffic.Matrix[1] != 8 {
		t.Fatal("probed or changed directed cache entries")
	}
	if len(traffic.Edges) != 4 || traffic.Edges[0] != [4]uint32{0, 1, 1, 0} || traffic.Edges[2] != [4]uint32{0, 2, 0, 1} || traffic.Edges[3] != [4]uint32{2, 0, 1, 0} {
		t.Fatal("direction or path phase lost", traffic.Edges)
	}
	wire, err := json.Marshal(traffic)
	if err != nil || bytes.Contains(wire, []byte("private-zone")) || len(traffic.Zones) != 1 || traffic.Zones[0].Attempts != 1 {
		t.Fatal("zone counters leaked labels or were lost")
	}
}
