package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	geom "planar/internal/geometry"
)

func TestNPCDistantNeighboursRequireDirectedWarmLinks(t *testing.T) {
	g := &npcNavigation{nodes: make([]geom.ScenePoint, 65), edges: npcEdgeCache{size: 65}, neighbours: make([]npcNeighbourRow, 65)}
	row := &g.neighbours[0]
	row.count = 64
	for i := range row.ids {
		row.ids[i] = uint16(i + 1)
	}
	g.edges.put(64, 0, npcOpenEdge)
	g.edges.put(0, 63, npcBlockedEdge)
	g.edges.put(0, 16, npcOpenEdge)
	for i := 17; i <= 20; i++ {
		g.edges.put(0, i, npcOpenEdge)
	}
	remaining := maxNPCNavVisits
	if got := g.distant(0, 0, &remaining); !slices.Equal(got, []uint16{20, 19}) {
		t.Fatal("used unknown, reverse, blocked or local link", got)
	}
	before := remaining
	if got := g.distant(0, 2, &remaining); !slices.Equal(got, []uint16{18, 17}) || remaining != before {
		t.Fatal("did not reuse warm row", got)
	}
	_, ss, sc, npc := npcTestScene(t)
	g.floorData = &npcFloorGeometry{presets: ss.Ruleset.obstaclePlan}
	g.nodes[64].X = 10
	if !g.link(sc, npc.FloorID, 0, 64) || row.farReady {
		t.Fatal("new directed link invisible")
	}
	checks := sc.npcWork.EdgeChecks
	if got := g.distant(0, 0, &remaining); got[0] != 64 || checks != sc.npcWork.EdgeChecks {
		t.Fatal("retested geometry or lost newly opened link")
	}
}

func TestNPCPreferenceHeatDecayAndToggle(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	g := sc.npcNavigation(ss, npc.FloorID)
	a, b := geom.ScenePoint{X: -80}, geom.ScenePoint{X: -20}
	pref := npcPreference{actor: npc.ID}
	pref.init(sc, g, b, 150)
	base := pref.cost(a, b, 60)
	if base < 60 || base > 64.8 || base != pref.cost(b, a, 60) || g.heat != nil {
		t.Fatal("invalid cold penalty", base)
	}
	for range 20 {
		pref.accept(sc, a, []geom.ScenePoint{b}, 1)
	}
	hot := pref.cost(a, b, 60)
	if hot <= base || hot > 72 {
		t.Fatal("missing or excessive heat", hot)
	}
	pref.epoch++
	if cost := pref.cost(a, b, 60); cost <= base || cost >= hot {
		t.Fatal("heat did not halve")
	}
	pref.epoch += 3
	if pref.cost(a, b, 60) != base {
		t.Fatal("stale route heat")
	}
	npcTestEdit(t, s, ss, sc, time.Now(), npcEdit{Operation: "traffic", Value: false})
	pref.init(sc, g, b, 150)
	if pref.useHeat || pref.cost(a, b, 60) != base {
		t.Fatal("disabled preference still penalizes traffic")
	}
	old := *g.heat
	pref.accept(sc, a, []geom.ScenePoint{b}, 1)
	if *g.heat != old {
		t.Fatal("disabled traffic still writes counters")
	}
	next, _, err := sc.editNPCs(ss, &npcEdit{Operation: "pauseScene", Value: true})
	if err != nil {
		t.Fatal(err)
	}
	buf, err := json.Marshal(next)
	var stored npcBehavior
	if err != nil || json.Unmarshal(buf, &stored) != nil || !stored.IgnoreTraffic {
		t.Fatal("lost scene option")
	}
}

func TestNPCDiverseRoutesAreSafeAndStable(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	floor := npc.FloorID
	sc.MapTools.Calibration.MetersPerUnit = 1
	npcRoomFixture(sc, floor, false, 0)
	from, to := geom.ScenePoint{}, geom.ScenePoint{X: 100}
	manual, err := sc.findNPCPath(ss, floor, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var above, below bool
	for i := range 32 {
		pref := npcPreference{actor: fmt.Sprint(i)}
		var first []geom.ScenePoint
		for repeat := range 2 {
			before := sc.npcWork.Searches
			path, err := sc.searchNPCPath(ss, floor, from, to, nil, &pref)
			if err != nil || len(path) < 2 || path[len(path)-1] != to || sc.npcWork.Searches != before+1 {
				t.Fatal(path, err)
			}
			if repeat == 0 {
				first = path
				above = above || path[0].Y > 0
				below = below || path[0].Y < 0
			} else if !slices.Equal(first, path) {
				t.Fatal("unstable trip")
			}
			a := from
			for _, b := range path {
				if !sc.npcCanWalk(floor, ss.Ruleset.obstaclePlan, a, b) {
					t.Fatal("unsafe shortcut", a, b)
				}
				a = b
			}
		}
	}
	if !above || !below || sc.npcNav[floor].heat != nil {
		t.Fatal("no alternatives or heated speculative routes")
	}
	again, err := sc.findNPCPath(ss, floor, from, to)
	if err != nil || !slices.Equal(manual, again) {
		t.Fatal("changed explicit order")
	}
}

func TestNPCPreferenceShortcutBudget(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	floor := npc.FloorID
	g := sc.npcNavigation(ss, floor)
	pref := npcPreference{actor: npc.ID}
	a, b := geom.ScenePoint{}, geom.ScenePoint{X: 80}
	m := geom.ScenePoint{X: 40, Y: 4}
	pref.init(sc, g, b, 150)
	for range 4 {
		pref.accept(sc, a, []geom.ScenePoint{b}, 1)
	}
	path := []geom.ScenePoint{{X: 2}, m, {X: 78}, b}
	split := func() (geom.ScenePoint, bool) {
		return pref.split(sc, floor, ss.Ruleset.obstaclePlan, 0, a, path)
	}
	sc.npcWork.EdgeChecks = maxNPCNavChecks - 1
	if _, ok := split(); ok || sc.npcWork.EdgeChecks != maxNPCNavChecks-1 {
		t.Fatal("overspent shortcut budget")
	}
	sc.npcWork.EdgeChecks = 0
	if turn, ok := split(); !ok || turn != m || sc.npcWork.EdgeChecks != 2 {
		t.Fatal("lost preferred turn", turn)
	}
	npcRoomFixture(sc, floor, false, 0)
	pref.init(sc, g, b, 150)
	if _, ok := split(); ok || !pref.splitTried || sc.npcWork.EdgeChecks != 3 {
		t.Fatal("unsafe or unbounded extra shortcut")
	}
}

func TestNPCHeatOnlyOnAcceptedAutonomousTrip(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	npcRoomFixture(sc, npc.FloorID, false, 0)
	s.npcRandom = func() float64 { return .5 }
	z := npcTestZone("target", npc.FloorID, 100)
	sc.NPCBehavior = &npcBehavior{Zones: map[string]npcZone{z.ID: z}}
	settings := defaultNPCSettings()
	settings.Wander, settings.Wait = 0, 0
	danger := npcDanger{center: geom.ScenePoint{X: 50}, radius2: 45 * 45}
	_, _, reason := s.chooseNPC(ss, sc, npc, settings, danger)
	if reason != npcUnsafeRoute || sc.npcWork.Trips != 0 || sc.npcNav[npc.FloorID].heat != nil {
		t.Fatal("heated a rejected trip", reason)
	}
	_, path, reason := s.chooseNPC(ss, sc, npc, settings, npcDanger{})
	if reason != "" || sc.npcWork.Trips != 1 || sc.npcWork.TripLegs != uint64(len(path)) || sc.npcNav[npc.FloorID].heat == nil {
		t.Fatal("missing accepted trip", reason)
	}
	npcRoomFixture(sc, npc.FloorID, true, 0)
	if sc.npcNavigation(ss, npc.FloorID).heat != nil {
		t.Fatal("heat survived a geometry change")
	}
}
