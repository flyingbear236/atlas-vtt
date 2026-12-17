package server

import (
	"math"
	"testing"
	"time"

	geom "planar/internal/geometry"
)

func TestNPCFacesEachLegBeforeTurningAtDestination(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	start := time.Now()
	angle := 270.
	first := npcDestination{Point: geom.ScenePoint{Y: 10}, Speed: 10}
	second := npcDestination{Point: geom.ScenePoint{X: -10, Y: 10}, Speed: 10, Heading: &angle, TurnMS: 400}
	if err := s.assignNPC(ss, scene, npc.ID, first, &second, start); err != nil {
		t.Fatal(err)
	}
	r := scene.npcRoutes[npc.ID]
	if r.nextStep == nil {
		t.Fatal("missing forecast around corner")
	}
	for _, leg := range []struct {
		step npcRouteStep
		want float64
	}{{r.step, 90}, {*r.nextStep, 180}} {
		wire := wireNPCStep(leg.step, start, start.Add(npcPlanHorizon))
		if wire == nil || wire.From.Heading != leg.want || wire.To.Heading != leg.want {
			t.Fatalf("wire leg %+v, want constant heading %v", wire, leg.want)
		}
	}
	for _, check := range []struct {
		ms   int
		want float64
	}{{0, 90}, {500, 90}, {1000, 180}, {1500, 180}, {2200, 225}, {2400, 270}} {
		at := start.Add(time.Duration(check.ms) * time.Millisecond)
		if err := s.advanceNPCEvents(at); err != nil {
			t.Fatal(err)
		}
		if got := scene.tokenAt(npc.ID, at).LookAngle; got != check.want {
			t.Fatalf("heading at %d ms = %v, want %v", check.ms, got, check.want)
		}
	}
}

func TestNPCProjectionRecordsBriefSlitBeforeRouteCompletion(t *testing.T) {
	ss, scene, member, eye, path := slitFixture(t)
	ss.CombatSceneID = ""
	start := time.Now()
	mover := path.From
	mover.Y, path.To.Y = -.01, .01
	scene.Tokens[mover.ID] = mover
	scene.rebuildRuntime()
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	region := &SceneRegion{Left: -20, Top: -20, Right: 20, Bottom: 20}
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: eye.From.ID, floorID: eye.From.FloorID,
		region: region, out: make(chan any, 64), visionTokens: map[string]Token{eye.From.ID: eye.From}}
	p.visionSent = visionForPeerAt(ss, scene, p, p.floorID, start)
	s.peers[p] = true
	defer delete(s.peers, p)
	if err := s.assignNPC(ss, scene, mover.ID, npcDestination{Point: auraPoint(path.To), Speed: 1. / 150}, nil, start); err != nil {
		t.Fatal(err)
	}
	patch := projectNPCPlans(ss, scene, p, s.npcRegistry(ss), region, p.floorID, nil, start, true)
	if patch == nil || patch.Plans[mover.ID].Active == nil || p.visionTokens[mover.ID].ID != "" || len(scene.visionMemory) != 0 {
		t.Fatal("prefetch is missing or changed confirmed visibility")
	}
	// This pose lands in the slit, the following pose has already passed it.
	inside, outside := start.Add(1950*time.Millisecond), start.Add(2150*time.Millisecond)
	for _, now := range []time.Time{inside, outside} {
		a := audienceForActionAt(ss, p, now)
		if got := a.seesTargetToken(scene.tokenAt(mover.ID, now)); got != now.Equal(inside) {
			t.Fatalf("target availability at %v is %v", now.Sub(start), got)
		}
	}
	if err := s.advanceNPCEvents(outside.Add(500 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if scene.npcRoutes[mover.ID].index < 0 || p.visionTokens[mover.ID].ID != "" {
		t.Fatal("a brief observation stopped the route or left a live token")
	}
	m := scene.visionMemory[memoryKey(p, eye.From)]
	if m == nil {
		t.Fatal("no observer memory")
	}
	mark := m.entries[mover.ID]
	if mark.visible || math.Abs(mark.Y-.004) > 1e-6 {
		t.Fatalf("last observed position: %+v", mark)
	}
	remote := SceneRegion{Left: 100, Top: 100, Right: 200, Bottom: 200}
	if patch := projectNPCPlans(ss, scene, p, s.npcRegistry(ss), &remote, p.floorID, nil, outside, true); patch != nil || len(p.npcPlans) != 0 {
		t.Fatal("changing the region retained the previous plan projection")
	}
}

func TestNPCAuraCombatFreezeAndResumeFromCombatPose(t *testing.T) {
	ss, scene, member := maneuverFixture(t, false)
	scene.Areas[0].Aura.Outside = "start_combat"
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	s.rollService = NewRollService(rng)
	start := time.Now()
	source := scene.Tokens["source"]
	goal, after := npcDestination{Point: geom.ScenePoint{X: -20}, Speed: 10}, npcDestination{Point: geom.ScenePoint{X: -30}, Speed: 10}
	if err := s.assignNPC(ss, scene, source.ID, goal, &after, start); err != nil {
		t.Fatal(err)
	}
	contact, ok := s.nextNPCEvent()
	if !ok || math.Abs(contact.Sub(start).Seconds()-4) > 1e-6 {
		t.Fatalf("contact should be at 4s: %v", contact.Sub(start))
	}
	if err := s.advanceNPCEvents(contact); err != nil {
		t.Fatal(err)
	}
	wait := scene.Maneuver
	frozen := scene.tokenAt(source.ID, contact.Add(time.Second))
	if ss.CombatSceneID != scene.ID || wait == nil || wait.Phase != "contact" || math.Abs(frozen.X-10) > 1e-6 || scene.npcRoutes[source.ID].index >= 0 {
		t.Fatalf("combat=%q, frozen pose=%+v, check=%+v", ss.CombatSceneID, frozen, wait)
	}
	if err := s.advanceNPCEvents(contact.Add(time.Second)); err != nil || scene.Maneuver != wait {
		t.Fatalf("pending check re-executed: %v", err)
	}
	viewer := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: source.FloorID, out: make(chan any, 64)}
	answer := Command{Type: "maneuverAnswer", Client: "npc-aura", Seq: 1, SceneID: scene.ID,
		ManeuverAnswer: &maneuverAnswer{ID: wait.ID, Version: wait.Version, Step: "roll"}}
	s.command(ss, viewer, answer)
	s.command(ss, viewer, answer)
	if rng.next != 1 || scene.Maneuver != nil || scene.Tokens[source.ID].X != frozen.X {
		t.Fatalf("contact resolved %d times or moved its source", rng.next)
	}
	// Model a regular combat reposition and the saved exit boundary.
	frozen.Y = 5
	scene.Tokens[frozen.ID] = frozen
	scene.rebuildRuntime()
	ss.CombatSceneID, scene.Maneuver = "", nil
	stageNPCResume(scene)
	resumed := contact.Add(2 * time.Second)
	s.resumeSceneNPCs(scene, resumed)
	route := scene.npcRoutes[frozen.ID]
	if route.index < 0 || route.step.start != resumed || route.step.path.From.Y != 5 || scene.NPCOrders[frozen.ID].Next == nil {
		t.Fatalf("autonomy resumed from a stale schedule: %+v", route)
	}
	if err := s.settleNPCEvents(resumed.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if actual := s.takeNPCControl(scene, frozen.ID, resumed.Add(time.Second)); actual.Y >= 5 || scene.npcRoutes[frozen.ID] != nil || len(s.npcEvents) != 0 {
		t.Fatalf("takeover failed to freeze the current pose and clear both plans: %+v", actual)
	}
}
