package server

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func TestNPCPreparedNeighboursMatchTreeAndRespectTerritory(t *testing.T) {
	// A regular grid deliberately produces many ties at the cut-off.
	g := &npcNavigation{}
	for y := range 12 {
		for x := range 12 {
			g.nodes = append(g.nodes, geom.ScenePoint{X: float64(x), Y: float64(y)})
		}
	}
	indexNPCPoints(g.nodes, false)
	g.prepareNeighbours(1)
	if g.prepared != 0 || g.neighbours[0].count != 0 {
		t.Fatal("cached an incomplete row")
	}
	for g.prepared < len(g.nodes) {
		before := g.prepared
		g.prepareNeighbours(maxNPCNavVisits)
		if g.prepared <= before || g.prepared-before > 4 {
			t.Fatal("unbounded neighbour preparation or no progress")
		}
	}
	for i, p := range g.nodes {
		for _, k := range []int{16, 64} {
			v := npcVicinity{nodes: g.nodes, near: make([]npcNeighbour, 0, k), remaining: maxNPCNavVisits}
			ids := g.nearest(&v, i, p)
			if len(ids) != k || v.remaining != maxNPCNavVisits {
				t.Fatal("warm expansion still traversed the tree")
			}
			v.collect(p, 0, len(g.nodes), false)
			for j, n := range v.near {
				if int(ids[j]) != n.id {
					t.Fatalf("changed neighbour order for vertex %d at %d", i, j)
				}
			}
		}
	}
	v := npcVicinity{nodes: g.nodes, near: make([]npcNeighbour, 0, 16), remaining: maxNPCNavVisits,
		territory: &SceneRegion{Left: 0, Top: 0, Right: 1, Bottom: 11}}
	if g.nearest(&v, 0, g.nodes[0]) != nil || len(v.near) != 16 {
		t.Fatal("used the unrestricted row in a territory")
	}
	for _, near := range v.near {
		if !npcContains(*v.territory, g.nodes[near.id]) {
			t.Fatal("neighbour outside territory")
		}
	}
	v.territory = nil
	if g.nearest(&v, len(g.nodes), geom.ScenePoint{X: .5}) != nil || len(v.near) != 16 {
		t.Fatal("used a static row for a moving start")
	}
}

func TestNPCDenseCacheSurvivesFirst32768Links(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	f := sc.Floors[npc.FloorID]
	f.Obstacles = npcDenseGeometry()
	sc.Floors[f.ID] = f
	sc.ObstacleSettings.Collisions = true
	g := sc.npcNavigation(ss, f.ID)
	if len(g.nodes) != 1060 || g.edges.matrix != nil {
		t.Fatalf("unexpected cold graph: nodes=%d words=%d", len(g.nodes), len(g.edges.matrix))
	}
	// Exercise complete rows spanning many words, both allowed and denied.
	open := 0
	for pass := range 2 {
		for i := range 40 {
			for j := range g.nodes {
				if i == j {
					continue
				}
				if g.link(sc, f.ID, i, j) {
					open++
				}
			}
		}
		const pairs = 40 * 1059
		if g.edges.count != pairs || sc.npcWork.EdgeChecks != pairs || sc.npcWork.CacheHits != uint64(pass*pairs) {
			t.Fatalf("pass %d cached=%d work=%+v", pass, g.edges.count, sc.npcWork)
		}
		if open == 0 || open == pairs || len(g.edges.matrix)*8 != 280904 {
			t.Fatalf("unexpected links or memory: open=%d bytes=%d", open, len(g.edges.matrix)*8)
		}
		open = 0
	}
}

func TestNPCNavigationCacheLimitsAndReplacement(t *testing.T) {
	c := npcEdgeCache{size: 2048}
	c.put(2047, 2046, npcOpenEdge)
	c.put(2046, 2047, npcBlockedEdge)
	if len(c.matrix)*8 != 1<<20 || c.get(2047, 2046) != npcOpenEdge || c.get(2046, 2047) != npcBlockedEdge || c.get(2047, 2045) != 0 {
		t.Fatal("matrix lost direction or exceeded its limit")
	}
	// A colliding pair replaces a cold entry. Its old key must miss.
	c = npcEdgeCache{size: npcSparseSlots + 2}
	c.put(0, 1, npcOpenEdge)
	c.put(npcSparseSlots, 1, npcBlockedEdge)
	if c.matrix != nil || c.count != 1 || c.get(0, 1) != 0 || c.get(npcSparseSlots, 1) != npcBlockedEdge {
		t.Fatal("oversized floor lost replacement or returned a stale result")
	}
}

func TestNPCSpatialDetourBeyondOldCutoff(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	sc.ObstacleSettings.Collisions = true
	installVisionBarriers(sc, false)
	obstacle := sc.Floors[npc.FloorID].Obstacles
	block := true
	// Add independent tips strictly to the left. Even the compacted
	// representation now has over 2048 points before the relevant wall.
	for i := range 520 {
		a, b := fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i)
		x := -1000 - float64(i)*5
		obstacle.Nodes[a] = geom.ScenePoint{X: x, Y: -5}
		obstacle.Nodes[b] = geom.ScenePoint{X: x, Y: 5}
		obstacle.Segments[a] = board.ObstacleSegment{A: a, B: b, Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block}}
	}
	from, to := auraPoint(npc), geom.ScenePoint{X: 40}
	for range 2 {
		path, err := sc.findNPCPath(ss, npc.FloorID, from, to)
		if err != nil || len(path) < 2 || path[len(path)-1] != to {
			t.Fatalf("missing detour %v %v", path, err)
		}
		at := from
		for _, p := range path {
			if !sc.movementAllowed(npc.FloorID, at, p, tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}) {
				t.Fatalf("invalid link %v -> %v", at, p)
			}
			at = p
		}
	}
	if g := sc.npcNav[npc.FloorID]; len(g.nodes) <= 2048 || len(g.nodes) > 2100 || g.neighbours != nil || g.edges.count > npcSparseSlots || sc.npcWork.GraphBuilds != 1 || sc.npcWork.CacheHits == 0 {
		t.Fatalf("unexpected spatial graph or cache %d %+v", len(g.nodes), sc.npcWork)
	}
}

func TestNPCSpeedKeepsPositionDestinationAndIndividualSpeed(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	now := time.Unix(1000, 0)
	goal := npcDestination{Point: geom.ScenePoint{X: 40}, Speed: 2}
	if err := s.assignNPC(ss, sc, npc.ID, goal, nil, now); err != nil {
		t.Fatal(err)
	}
	at := now.Add(time.Second)
	before := sc.tokenAt(npc.ID, at)
	s.checkpointSceneNPCs(sc, at)
	npcTestEdit(t, s, ss, sc, at, npcEdit{Operation: "speed", SpeedScale: 2})
	if sc.NPCOrders[npc.ID].Goal.Speed != 2 || sc.tokenAt(npc.ID, at).X != before.X || math.Abs(sc.tokenAt(npc.ID, at.Add(time.Second)).X-before.X-4) > .001 {
		t.Fatal("speed edit changed position, goal or individual speed")
	}
	for _, scale := range []float64{0, -1, .09, 10.1} {
		if _, _, err := sc.editNPCs(ss, &npcEdit{Operation: "speed", SpeedScale: scale}); err == nil {
			t.Fatal("accepted invalid scale", scale)
		}
	}
	npcTestEdit(t, s, ss, sc, at, npcEdit{Operation: "automatic", Value: false})
	if sc.npcBaseSpeed(3) != 6 {
		t.Fatal("another edit lost the scene multiplier")
	}
}

func TestNPCSpawnBatchAndRollback(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	oldCount, rev := len(ss.CharacterInstances), ss.CharacterRevision
	box := SceneRegion{Left: 100, Top: 100, Right: 3100, Bottom: 3100}
	c := Command{FloorID: npc.FloorID, at: time.Now(), NPCSpawn: &npcSpawnRequest{Bounds: box, Count: 12, Enable: true}}
	undo, err := sc.spawnNPCs(ss, c, &effectClockBatch{ss: ss})
	if err != nil {
		t.Fatal(err)
	}
	if len(sc.Tokens) != 13 || len(ss.CharacterInstances) != oldCount+12 || len(sc.NPCBehavior.Actors) != 12 {
		t.Fatal("partial batch")
	}
	for id, tok := range sc.Tokens {
		if id == npc.ID {
			continue
		}
		if !npcContains(box, auraPoint(tok)) || !sc.npcActor(id).Enabled || len(ss.characterReferences[tok.CharacterInstanceID]) != 1 {
			t.Fatal("invalid spawned NPC")
		}
		for otherID, other := range sc.Tokens {
			if otherID != id && npcDistance(auraPoint(tok), auraPoint(other))+.0001 < (tok.Size+other.Size)/2 {
				t.Fatal("overlap")
			}
		}
	}
	undo()
	if len(sc.Tokens) != 1 || len(ss.CharacterInstances) != oldCount || ss.CharacterRevision != rev || sc.NPCBehavior != nil || len(sc.ensureRuntime().query(box)) != 0 {
		t.Fatal("rollback leaked a batch")
	}
	c.NPCSpawn.Bounds = SceneRegion{Left: -1, Right: 1, Top: -1, Bottom: 1}
	if _, err := sc.spawnNPCs(ss, c, &effectClockBatch{ss: ss}); err == nil || len(sc.Tokens) != 1 {
		t.Fatal("accepted a crowded region")
	}
}

func TestNPCMeasurementsOnlyForCurrentGMView(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	p := &peer{member: ss.Members["player"], session: ss.ID, sceneID: sc.ID, floorID: npc.FloorID, out: make(chan any, 8)}
	c := Command{Type: "npcDiagnostics", SceneID: sc.ID, DiagnosticNonce: 4}
	s.sendNPCDiagnostics(ss, p, c)
	p.member = &Member{ID: "gm", GM: true, Role: "gm"}
	p.playerPreview = true
	s.sendNPCDiagnostics(ss, p, c)
	if len(p.out) != 0 {
		t.Fatal("non-GM projection saw measurements")
	}
	p.playerPreview = false
	s.sendNPCDiagnostics(ss, p, c)
	s.sendNPCDiagnostics(ss, p, c)
	if len(p.out) != 1 || len(sc.npcNav) != 0 {
		t.Fatal("diagnostics built a graph or bypassed rate limit")
	}
}

func TestNPCBulkSelectionDecoding(t *testing.T) {
	var c Command
	if err := json.Unmarshal([]byte(`{"type":"npcBehavior","npcEdit":{"operation":"enable","packedIds":"AAECAwQFBgcICQoLDA0ODw=="}}`), &c); err != nil || c.NPCEdit == nil || c.NPCEdit.Operation != "enable" || len(c.NPCEdit.IDs) != 1 || c.NPCEdit.IDs[0] != "000102030405060708090a0b0c0d0e0f" {
		t.Fatal("invalid group decoding", err)
	}
	if err := json.Unmarshal([]byte(`{"type":"npcBehavior","npcEdit":{"operation":"enable","packedIds":"AQ=="}}`), &c); err == nil {
		t.Fatal("accepted incomplete ID")
	}
}
