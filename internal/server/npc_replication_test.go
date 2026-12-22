package server

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	geom "planar/internal/geometry"
)

func TestNPCPlanDeltaLifetime(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	start := time.Now()
	if err := s.assignNPC(ss, scene, npc.ID, npcDestination{Point: geom.ScenePoint{X: 100}, Speed: 5}, nil, start); err != nil {
		t.Fatal(err)
	}
	r := scene.npcRoutes[npc.ID]
	region := &SceneRegion{Left: -200, Top: -200, Right: 200, Bottom: 200}
	p := &peer{member: ss.Members["player"], region: region, floorID: npc.FloorID, npcPlanDelta: true}
	reg := s.npcRegistry(ss)
	project := func(reset bool) npcWirePlan {
		t.Helper()
		patch := projectNPCPlans(ss, scene, p, reg, region, npc.FloorID, map[string]*npcRoute{npc.ID: r}, start.Add(time.Millisecond), reset)
		if patch == nil || len(patch.Plans) != 1 {
			t.Fatalf("missing plan: %+v", patch)
		}
		return patch.Plans[npc.ID]
	}
	initial := project(true)
	if initial.Active == nil || initial.Token == nil || initial.BaseVersion != 0 {
		t.Fatal("snapshot must establish an independent baseline")
	}
	s.changeNPCPlan(r)
	delta := project(false)
	if delta.BaseVersion != initial.Version || delta.Token != nil || delta.Display != nil || delta.Asset != nil || delta.Active == nil {
		t.Fatalf("unchanged presentation resent: %+v", delta)
	}
	raw, err := json.Marshal(delta)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || fields["token"] != nil || fields["baseVersion"] == nil {
		t.Fatalf("unexpected wire delta: %s", raw)
	}
	c := ss.CharacterInstances[npc.CharacterInstanceID]
	c.Appearance = &appearanceRecord{Seed: "updated"}
	ss.CharacterInstances[c.ID] = c
	if plan := project(false); plan.Token == nil || plan.Token.Appearance != c.Appearance || plan.BaseVersion != 0 {
		t.Fatal("changed portrait did not refresh the presentation")
	}
	ss.ResourceOverlays = []ResourceOverlayConfig{{Enabled: true, StatID: "movement"}}
	if plan := project(false); plan.Token != nil || plan.Display == nil {
		t.Fatal("display update should not resend the portrait")
	}
	ss.ResourceOverlays = nil
	if plan := project(false); !plan.ClearDisplay || plan.Display != nil || plan.Token != nil {
		t.Fatal("removed display was not invalidated")
	}
	if plan := project(true); plan.Token == nil || plan.BaseVersion != 0 {
		t.Fatal("region reset reused the previous baseline")
	}
	hidden := scene.Tokens[npc.ID]
	hidden.Hidden = true
	scene.Tokens[npc.ID] = hidden
	if plan := project(false); plan.Active != nil || plan.Token != nil || plan.FinalPose != nil || len(p.npcPlans) != 0 {
		t.Fatal("hidden NPC exposed a final pose or retained the baseline")
	}
	scene.Tokens[npc.ID] = npc
	if plan := project(false); plan.Token == nil || plan.BaseVersion != 0 {
		t.Fatal("reappearing NPC must establish a new baseline")
	}
	delete(scene.npcRoutes, npc.ID)
	if plan := project(false); plan.FinalPose == nil || plan.Token != nil || plan.BaseVersion != r.version || len(p.npcPlans) != 0 {
		t.Fatalf("wrong final pose or stale baseline: %+v", plan)
	}
}

func TestNPCPlanPacketAudience(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	start := time.Now()
	if err := s.assignNPC(ss, sc, npc.ID, npcDestination{Point: geom.ScenePoint{X: 100}, Speed: 5}, nil, start); err != nil {
		t.Fatal(err)
	}
	gm := &Member{ID: "gm", Role: "gm", GM: true}
	join := func(delta, preview bool) *peer {
		p := &peer{member: gm, session: ss.ID, sceneID: sc.ID, floorID: npc.FloorID, npcPlanDelta: delta, playerPreview: preview,
			region: &SceneRegion{Left: -200, Top: -200, Right: 200, Bottom: 200}, out: make(chan any, 8)}
		s.peers[p] = true
		t.Cleanup(func() { delete(s.peers, p) })
		return p
	}
	editor, preview, legacy := join(true, false), join(true, true), join(false, false)
	for i := 1; i <= 2; i++ {
		s.changeNPCPlan(sc.npcRoutes[npc.ID])
		s.flushNPCProjections(start)
		if len(editor.out) != 1 || len(preview.out) != 1 || len(legacy.out) != 2 {
			t.Fatal("unexpected number of NPC packets")
		}
		if msg := (<-legacy.out).(map[string]any); msg["type"] != "npcAdmin" {
			t.Fatal("legacy admin order changed")
		}
		for _, p := range []*peer{editor, preview, legacy} {
			msg := (<-p.out).(map[string]any)
			if msg["type"] != "npcPlans" || (msg["npcAdmin"] != nil) != (p == editor) || msg["delivery"] != p.delivery {
				t.Fatalf("incorrect audience or delivery: %+v", msg)
			}
			plan := msg["npcPlans"].(*npcPlanPatch).Plans[npc.ID]
			if (plan.Token == nil) != (i == 2 && p.npcPlanDelta) {
				t.Fatal("unexpected presentation for negotiated protocol")
			}
		}
	}
}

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
