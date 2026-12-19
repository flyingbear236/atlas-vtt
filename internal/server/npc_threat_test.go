package server

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func TestNPCPanicRulesetPolicy(t *testing.T) {
	rs, err := ParseRulesetTOML([]byte(`
[action.alarm]
threat = true
message = "Alarm"

[action.projectile]
target = "select(character)"
spatial_category = "projectile"
roll = "1d20"

[action.silent]
tags = ["action.shoot"]
target = "select(character)"
spatial_category = "projectile"
threat = false
roll = "1d20"

[action.quiet]
message = "Quiet"
`))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"alarm": true, "projectile": true, "silent": false, "quiet": false} {
		if plan, found := rs.actionPlans[id]; !found || plan.threat != want {
			t.Errorf("%s: expected panic=%v", id, want)
		}
	}
	for _, invalid := range []string{
		"[action.test]\nmessage = 'Hi'\nthreat = 'false'",
		"[action.test]\nmessage = 'Hi'\nthreat = 1",
		"[action.test]\nthreat = true\n[action.test.child]\nmessage = 'Hi'",
		"[stat.hp]\ndefault = 10\n[effect.test]\napplication = ['area']\ntarget = 'stat.hp'\nformula = 'target + 1'\nthreat = 'true'",
	} {
		if _, err := ParseRulesetTOML([]byte(invalid)); err == nil || !strings.Contains(err.Error(), "threat") {
			t.Fatalf("invalid panic setting accepted or misdiagnosed: %v", err)
		}
	}
}

func TestNPCThreatAuraDelivery(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	now := time.Unix(1000, 0)
	on, off := "true", "false"
	changed, err := compileMechanicEdits(ss.Ruleset, []mechanicDefinitionEdit{
		{Kind: "effect", ID: "burning", Fields: []mechanicFieldEdit{{Path: []string{"threat"}, Value: &on}}},
		{Kind: "effect", ID: "blind", Fields: []mechanicFieldEdit{{Path: []string{"threat"}, Value: &off}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ss.Ruleset.Registry.mechanics.effects["burning"].threat || changed.Registry.mechanics.effects["blind"].threat {
		t.Fatal("unmarked and explicitly quiet effects must stay quiet")
	}
	ss.Ruleset = changed
	p := defaultNPCSettings()
	p.PanicRadius = 30
	actor := npcActor{Enabled: true, Character: "other", Settings: p}
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{"t": actor, "alias": actor}}
	alias := sc.Tokens["alias"]
	alias.X = 100 // same character, inside hearing range but outside the aura
	sc.Tokens["alias"] = alias
	sc.rebuildRuntime()

	setup := &effectClockBatch{ss: ss, clockTime: now}
	testAura(t, setup, sc, "a", 6, auraRule{Trigger: "enter", Targets: "all"})
	if len(setup.npcThreats) != 1 || len(s.npcDecisions) != 0 {
		t.Fatal("entry should stage only the affected NPC")
	}
	setup.rollback()
	if len(setup.npcThreats) != 0 || len(s.npcDecisions) != 0 {
		t.Fatal("rollback retained a panic")
	}
	setup = &effectClockBatch{ss: ss, clockTime: now}
	testAura(t, setup, sc, "a", 6, auraRule{Trigger: "inside", Targets: "all", IntervalMS: 2000})
	if len(setup.npcThreats) != 0 {
		t.Fatal("periodic inside aura fired before its first tick")
	}
	advance := func(seconds int, want int) *effectClockBatch {
		t.Helper()
		b := &effectClockBatch{ss: ss, clockTime: now.Add(time.Duration(seconds) * time.Second)}
		if err := b.advanceAreasReal(b.clockTime, false, false); err != nil {
			t.Fatal(err)
		}
		if len(b.npcThreats) != want {
			t.Fatalf("at %ds: got %d threats, want %d", seconds, len(b.npcThreats), want)
		}
		return b
	}
	b := advance(4, 1) // two ticks, one signal
	b.publish(s, b.clockTime)
	if len(s.npcDecisions) != 1 || sc.npcPending["t"] == nil || sc.npcPending["t"].threat == nil ||
		sc.npcPending["t"].threat.from != auraPoint(sc.Tokens["a"]) || sc.npcWork.Shots != 0 {
		t.Fatal("expected a targeted reaction away from the aura source")
	}
	advance(6, 0)
	s.cancelNPCDecision(sc, "t")
	actor.fear = &npcFear{start: now.Add(5 * time.Second), duration: time.Minute, floor: alias.FloorID}
	sc.NPCBehavior.Actors["t"] = actor
	advance(14, 0)
	advance(16, 1)
	sc.NPCBehavior.Paused = true
	advance(18, 0)
}

func TestNPCThreatQuietActionWithDangerousGrant(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	m.GM, m.Role = true, "gm"
	player := &peer{session: ss.ID, sceneID: sc.ID, member: m, floorID: firstFloorID(sc)}
	now := time.Now()
	on, off := "true", "false"
	grant := `{ effect = "effect.burning", duration = 12 }`
	modes, formula := `["area", "action"]`, `"value - 1"`
	changed, err := compileMechanicEdits(ss.Ruleset, []mechanicDefinitionEdit{
		{Kind: "action", ID: "attack", Fields: []mechanicFieldEdit{
			{Path: []string{"threat"}, Value: &off},
			{Path: []string{"grant"}, Value: &grant},
		}},
		{Kind: "effect", ID: "burning", Fields: []mechanicFieldEdit{
			{Path: []string{"threat"}, Value: &on},
			{Path: []string{"application"}, Value: &modes},
			{Path: []string{"apply", "formula"}, Value: &formula},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = changed
	p := defaultNPCSettings()
	p.PanicRadius = 1
	actor := npcActor{Enabled: true, Character: "other", Settings: p}
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{"t": actor, "alias": actor}}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "a", ActionID: "attack", SourceID: "weapon-1", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
	commit, err := s.prepareAction(ss, player, Command{Type: "actionExecute", SceneID: sc.ID, Action: &req, at: now}, "stream", "digest")
	if err != nil {
		t.Fatal(err)
	}
	if commit.shot != nil || len(commit.npcThreats) != 1 || len(s.npcDecisions) != 0 {
		t.Fatal("only the chosen target should have a staged threat")
	}
	s.publishNPCThreats(ss, sc, commit, now)
	if sc.npcPending["t"] == nil || sc.npcPending["alias"] != nil || sc.npcWork.Shots != 0 {
		t.Fatal("quiet action broadcast its grant")
	}
	s.cancelNPCDecision(sc, "t")
	c := commit.plan.replacements["other"]
	c.TimedEffects[0].anchor = now
	ss.CharacterInstances[c.ID] = c
	b := &effectClockBatch{ss: ss}
	if err := b.advance(c.ID, now.Add(3*time.Second), 1000, false, false, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.npcThreats[CharacterTokenReference{SceneID: sc.ID, TokenID: "t"}]; !ok {
		t.Fatal("successful personal ticks did not signal the affected character")
	}
}

func TestNPCPanicMechanicEditsAndActionCommit(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	sc.NPCBehavior = &npcBehavior{}
	m.GM, m.Role = true, "gm"
	actor := &peer{session: ss.ID, sceneID: sc.ID, member: m, floorID: firstFloorID(sc)}
	edit := func(id string, value *string) mechanicDefinitionEdit {
		return mechanicDefinitionEdit{Kind: "action", ID: id, Fields: []mechanicFieldEdit{{Path: []string{"threat"}, Value: value}}}
	}
	on, off := "true", "false"
	changed, err := compileMechanicEdits(ss.Ruleset, []mechanicDefinitionEdit{edit("attack", &off), edit("darkness", &on)})
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = changed
	check := func(req ActionExecutionRequest) *npcShot {
		t.Helper()
		commit, err := s.prepareAction(ss, actor, Command{Type: "actionExecute", SceneID: sc.ID, Action: &req, at: time.Now()}, "stream", "digest")
		if err != nil || len(s.npcDecisions) != 0 {
			t.Fatalf("preparing an action failed or alerted NPCs before commit: %v", err)
		}
		return commit.shot
	}
	attack := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "a", ActionID: "attack", SourceID: "weapon-1", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
	if check(attack) != nil {
		t.Fatal("explicit false did not silence action.shoot")
	}
	point := &ActionMapPoint{FloorID: actor.floorID, ScenePoint: geom.ScenePoint{X: 40}}
	area := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "a", ActionID: "darkness", Point: point}
	if shot := check(area); shot == nil || shot.aim != point.ScenePoint || shot.shooter != "a" {
		t.Fatal("explicit true did not use the target point")
	}
	reset, err := compileMechanicEdits(changed, []mechanicDefinitionEdit{edit("attack", nil), edit("darkness", nil)})
	if err != nil || !reset.actionPlans["attack"].threat || reset.actionPlans["darkness"].threat {
		t.Fatalf("removing the override did not restore old rules: %v", err)
	}
}

func TestNPCShotSelectionAndBurst(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	s.npcRandom = func() float64 { return .5 }
	now := time.Now()
	p := defaultNPCSettings()
	p.PanicRadius = 1 // 10 world units
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{}}
	for _, spec := range []struct {
		id string
		x  float64
	}{{"t", 50}, {"near", 10}, {"far", 25}, {"other-floor", 2}, {"manual", 2}, {"off", 2}} {
		tok := sc.Tokens["t"]
		tok.ID, tok.X = spec.id, spec.x
		if tok.ID == "other-floor" {
			tok.FloorID = "elsewhere"
		}
		sc.Tokens[tok.ID] = tok
		a := npcActor{Enabled: true, Character: tok.CharacterInstanceID, Settings: p, Manual: tok.ID == "manual"}
		if tok.ID == "off" {
			a.Settings.PanicRadius = 0
		}
		sc.NPCBehavior.Actors[tok.ID] = a
	}
	sc.rebuildRuntime()
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "attack", SourceID: "weapon-1", ActorTokenID: "a", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
	m.GM, m.Role = true, "gm"
	actor := &peer{session: ss.ID, sceneID: sc.ID, member: m, floorID: firstFloorID(sc)}
	commit, err := s.prepareAction(ss, actor, Command{Type: "actionExecute", SceneID: sc.ID, Action: &req, at: now}, "shot", "digest")
	if err != nil || len(s.npcDecisions) != 0 {
		t.Fatalf("preparation failed or triggered an uncommitted shot: %v", err)
	}
	shot := commit.shot
	if shot == nil || shot.aim.X != 50 || shot.from.X != 0 {
		t.Fatal("missing tagged shot")
	}
	req.ActionID = "darkness"
	if npcShotForAction(ss, sc, req, now) != nil {
		t.Fatal("an unrelated action caused panic")
	}
	s.alertNPCs(ss, sc, shot, now)
	if len(s.npcDecisions) != 2 || sc.npcPending["near"] == nil || sc.npcPending["t"] == nil {
		t.Fatal("wrong floor, radius or manual exclusion")
	}
	when := sc.npcPending["t"].deadline()
	next := *shot
	next.from.X = 1
	s.alertNPCs(ss, sc, &next, now.Add(100*time.Millisecond))
	if len(s.npcDecisions) != 2 || sc.npcPending["t"].threat != &next || sc.npcPending["t"].deadline() != when {
		t.Fatal("a burst duplicated or postponed the reaction")
	}
	npcTestEdit(t, s, ss, sc, now.Add(150*time.Millisecond), npcEdit{Operation: "pauseScene", Value: true})
	s.alertNPCs(ss, sc, shot, now.Add(time.Second))
	if len(s.npcDecisions) != 0 || len(sc.npcPending) != 0 {
		t.Fatal("scene pause retained a threat")
	}
}

func TestNPCPanicInterruptsAtLivePoseAndReturnsToRoutine(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	s.npcRandom = func() float64 { return .5 }
	now := time.Now()
	p := defaultNPCSettings()
	p.PanicRadius, p.Visit, p.Wander, p.Wait = 1, 0, 0, 1
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {Character: npc.CharacterInstanceID, Enabled: true, Settings: p}}}
	sc.NPCOrders = map[string]npcOrder{npc.ID: {Activity: "wander", Anchor: npcAnchor(npc), Goal: npcDestination{Point: geom.ScenePoint{X: 100}, Speed: 10}}}
	s.installNPCOrder(ss, sc, npc.ID, now)
	shot := &npcShot{floor: npc.FloorID, from: geom.ScenePoint{X: 30}, aim: geom.ScenePoint{X: 30}}
	at := now.Add(2 * time.Second)
	old := sc.npcRoutes[npc.ID]
	searches := sc.npcWork.Searches
	s.alertNPCs(ss, sc, shot, at)
	pending := sc.npcPending[npc.ID]
	if pending == nil || old != sc.npcRoutes[npc.ID] || sc.Tokens[npc.ID].X != 0 {
		t.Fatal("shot did not use live pose or interrupted the input path")
	}
	when := pending.deadline()
	before := sc.tokenAt(npc.ID, when)
	if err := s.advanceNPCEvents(when); err != nil {
		t.Fatal(err)
	}
	r := sc.npcRoutes[npc.ID]
	if r == nil || r == old || r.step.path.From.X != before.X || r.step.path.To.X >= before.X ||
		sc.NPCOrders[npc.ID].Activity != "flee" || sc.npcWork.Searches != searches || len(s.npcEvents) != 1 {
		t.Fatal("escape jumped, ran toward shooter, searched or duplicated the route")
	}
	if r.step.speed != 15.5 || r.step.end.Sub(when) != 5500*time.Millisecond || sc.NPCOrders[npc.ID].Goal.WaitMS != 12500 {
		t.Fatal("escape did not use the interrupted trip speed and real time")
	}
	if err := s.advanceNPCEvents(when.Add(7 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if r.step.phase != "wait" || sc.NPCOrders[npc.ID].Activity != "flee" {
		t.Fatal("panic rest ended too early")
	}
	if err := s.advanceNPCEvents(when.Add(19 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if sc.NPCOrders[npc.ID].Activity != "wait" || sc.npcWork.Escapes != 1 {
		t.Fatal("did not return to normal behaviour")
	}
	first := sc.npcDanger(npc, when.Add(20*time.Second))
	later := sc.npcDanger(npc, when.Add(40*time.Second))
	if first.center != shot.from || math.Abs(first.radius2-5.5*5.5) > 1e-8 || math.Abs(later.radius2-first.radius2/4) > 1e-8 {
		t.Fatal("wrong location, calibration or decay", first, later)
	}
	if sc.npcDanger(npc, when.Add(time.Minute)).radius2 != 0 || sc.npcActor(npc.ID).fear != nil {
		t.Fatal("expired threat retained")
	}
}

func TestNPCEscapeRespectsDoorAndTerritory(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	s.npcRandom = func() float64 { return .5 }
	sc.ObstacleSettings.Collisions = true
	installVisionBarriers(sc, false)
	zone := npcTestZone("zone", npc.FloorID, 0)
	zone.Bounds = SceneRegion{Left: -1, Right: 150, Top: -1, Bottom: 1}
	p := defaultNPCSettings()
	p.Territory = zone.ID
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {Character: npc.CharacterInstanceID, Enabled: true, Settings: p}}, Zones: map[string]npcZone{zone.ID: zone}}
	danger := geom.ScenePoint{X: -10}
	for _, distance := range []float64{p.Speed * 3, 20000} {
		path := s.npcEscape(ss, sc, npc, danger, distance)
		if len(path) != 1 || path[0].X <= 0 || path[0].X >= 20 || !npcContains(zone.Bounds, path[0]) {
			t.Fatal("failed to shorten escape at a closed door", path)
		}
	}
	zone.Bounds.Right = .01
	sc.NPCBehavior.Zones[zone.ID] = zone
	if path := s.npcEscape(ss, sc, npc, danger, p.Speed*3); path == nil || len(path) != 0 {
		t.Fatal("trapped NPC must wait without a full search")
	}
}

func TestNPCEscapeTurnsAtStreetCornerWithoutWaiting(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	s.npcRandom = func() float64 { return .5 }
	sc.MapTools.Calibration.MetersPerUnit = 1
	// A four-metre street turns left after 14 m. There are no walls,
	// only the walkable outline. A straight dash would stop at the bend.
	poly, err := geom.NormalizePolygon(geom.Polygon{Outer: []geom.ScenePoint{
		{X: -2, Y: -2}, {X: 16, Y: -2}, {X: 16, Y: 40},
		{X: 12, Y: 40}, {X: 12, Y: 2}, {X: -2, Y: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	floor := sc.Floors[npc.FloorID]
	floor.WalkableMode = board.WalkableModeRestricted
	floor.WalkableComponents = []geom.WalkableComponent{{Polygon: poly}}
	floor.GeometryRevision++
	sc.Floors[floor.ID] = floor
	p := defaultNPCSettings()
	p.PanicRadius, p.Speed = 50, 4
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {
		Character: npc.CharacterInstanceID, Enabled: true, Settings: p,
	}}}
	shot := &npcShot{floor: npc.FloorID, from: geom.ScenePoint{X: -5}}
	s.alertNPCs(ss, sc, shot, time.Now())
	when := sc.npcPending[npc.ID].deadline()
	if err := s.advanceNPCEvents(when); err != nil {
		t.Fatal(err)
	}
	r := sc.npcRoutes[npc.ID]
	if r == nil || len(r.path) != 2 || r.path[0].X < 12 || r.path[1].Y < 15 ||
		sc.NPCOrders[npc.ID].Goal.Point != r.path[1] || !sc.npcDanger(npc, when).allowsPath(auraPoint(npc), r.path) {
		t.Fatal("escape did not plan through the bend", sc.NPCOrders[npc.ID])
	}
	from := auraPoint(npc)
	for _, point := range r.path {
		if !CanMoveTokenSegment(sc, floor.ID, from, point) {
			t.Fatal("escape left the walkable street", from, point)
		}
		from = point
	}
	corner := r.step.end
	if err := s.advanceNPCEvents(corner); err != nil {
		t.Fatal(err)
	}
	if r.step.phase != "move" || !r.step.start.Equal(corner) || r.step.path.To.Y < 15 || sc.npcWork.Searches != 0 {
		t.Fatal("stopped or searched at the corner")
	}
}

func TestNPCEscapeContinuesInsideDangerWithFixedBudget(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	s.npcRandom = func() float64 { return .5 }
	p := defaultNPCSettings()
	p.PanicRadius, p.Speed = 100, 15 // one run covers about 13 m
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {
		Character: npc.CharacterInstanceID, Enabled: true, Settings: p,
	}}}
	s.alertNPCs(ss, sc, &npcShot{floor: npc.FloorID, from: geom.ScenePoint{X: -20}}, time.Now())
	when := sc.npcPending[npc.ID].deadline()
	for i := range maxNPCEscapeRuns {
		if err := s.advanceNPCEvents(when.Add(time.Duration(i) * 5600 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		r, f := sc.npcRoutes[npc.ID], sc.npcActor(npc.ID).fear
		if r == nil || f == nil || r.step.phase != "move" || !f.start.Equal(when) ||
			r.step.speed != 23.25 || f.runsLeft != maxNPCEscapeRuns-1-i || sc.npcWork.Searches != 0 ||
			len(s.npcEvents) != 1 || len(s.npcDecisions) != 0 {
			t.Fatal("run restarted fear, stopped early or exceeded the work budget", i)
		}
		if wait := sc.NPCOrders[npc.ID].Goal.WaitMS; (wait > 0) != (i == maxNPCEscapeRuns-1) {
			t.Fatal("wrong rest phase", i, wait)
		}
	}
	if err := s.advanceNPCEvents(when.Add(17 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if sc.npcRoutes[npc.ID].step.phase != "wait" || sc.npcWork.Escapes != 1 || sc.npcWork.Decisions != 3 {
		t.Fatal("one shot caused unbounded flight or duplicate panic counts")
	}
}

func TestNPCThreatQueueBound(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	p := defaultNPCSettings()
	p.PanicRadius = 30
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{}}
	for i := range maxNPCRoutesPerScene {
		tok := npc
		tok.ID = fmt.Sprintf("listener-%d", i)
		sc.Tokens[tok.ID] = tok
		sc.NPCBehavior.Actors[tok.ID] = npcActor{Enabled: true, Character: tok.CharacterInstanceID, Settings: p}
	}
	now := time.Now()
	for i := range 10 {
		s.alertNPCs(ss, sc, &npcShot{floor: npc.FloorID}, now.Add(time.Duration(i)*time.Millisecond))
	}
	if err := s.settleNPCEvents(now.Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(s.npcDecisions) != maxNPCRoutesPerScene || sc.npcWork.PanicQueued != maxNPCRoutesPerScene || sc.npcWork.Searches != 0 || len(sc.npcRoutes) != 0 {
		t.Fatal("shot burst grew the queue or ran background work in the command")
	}
}

func TestNPCRepeatedShotsDuringFlightAndRest(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	s.npcRandom = func() float64 { return .5 }
	p := defaultNPCSettings()
	p.PanicRadius = 10
	sc.NPCBehavior = &npcBehavior{SpeedScale: 10, Actors: map[string]npcActor{npc.ID: {
		Character: npc.CharacterInstanceID, Enabled: true, Settings: p,
	}}}
	now := time.Now()
	for i, delay := range []time.Duration{0, 100 * time.Millisecond, 7 * time.Second} {
		at := now.Add(delay)
		if err := s.advanceNPCEvents(at); err != nil {
			t.Fatal(err)
		}
		pos := auraPoint(sc.tokenAt(npc.ID, at))
		shot := &npcShot{floor: npc.FloorID, from: geom.ScenePoint{X: pos.X - 10}, aim: pos}
		s.alertNPCs(ss, sc, shot, at)
		pending := sc.npcPending[npc.ID]
		if pending == nil || len(s.npcDecisions) != 1 || i == 1 && pending.deadline().Before(now.Add(1500*time.Millisecond)) {
			t.Fatal("missing or unbounded repeated reaction", i)
		}
		now = pending.deadline()
		if err := s.advanceNPCEvents(now); err != nil {
			t.Fatal(err)
		}
		r := sc.npcRoutes[npc.ID]
		if r == nil || r.step.phase != "move" || r.step.speed != 620 || r.step.end.Sub(now) != 5500*time.Millisecond ||
			sc.npcDanger(npc, now).center != shot.from || sc.npcWork.Searches != 0 || len(s.npcEvents) != 1 {
			t.Fatal("reaction lost source, compounded speed, or ran a search", i)
		}
	}
	undo := sc.stageNPCManual(npc.ID, now, false)
	if undo == nil || sc.npcActor(npc.ID).fear != nil {
		t.Fatal("manual control retained fear")
	}
	undo()
	if sc.npcDanger(npc, now).radius2 == 0 {
		t.Fatal("failed manual takeover lost fear")
	}
	npcTestEdit(t, s, ss, sc, now, npcEdit{Operation: "settings", IDs: []string{npc.ID}, Settings: []byte(`{"panicRadius":0}`)})
	if sc.npcActor(npc.ID).fear != nil || sc.NPCOrders[npc.ID].Activity == "flee" {
		t.Fatal("disabling panic kept an escape or memory")
	}
}

func TestNPCDangerSegmentsAndOffsetFallback(t *testing.T) {
	d := npcDanger{radius2: 25}
	left, right := geom.ScenePoint{X: -10}, geom.ScenePoint{X: 10}
	if d.allows(left, right) || d.allows(geom.ScenePoint{X: 2}, left) ||
		!d.allows(geom.ScenePoint{X: 2}, right) || !d.allows(geom.ScenePoint{}, left) ||
		!d.allows(geom.ScenePoint{X: -10, Y: 5}, geom.ScenePoint{X: 10, Y: 5}) ||
		d.allowsPath(left, []geom.ScenePoint{{X: -6}, right}) {
		t.Fatal("crossing, exiting, tangent or intermediate segment misclassified")
	}
	_, ss, sc, npc := npcTestScene(t)
	sc.MapTools.Calibration.MetersPerUnit = 1
	base := []geom.ScenePoint{{X: 60}}
	offset := sc.npcTrajectory(ss, npc, 5, nil, base)
	if len(offset) != 2 || offset[0].Y == 0 {
		t.Fatal("expected a lateral offset")
	}
	d = npcDanger{center: offset[0], radius2: offset[0].Y * offset[0].Y / 4}
	path, ok := sc.npcSafeTrajectory(ss, npc, 5, nil, base, d)
	if !ok || len(path) != 1 || path[0] != base[0] {
		t.Fatal("unsafe lane did not fall back to safe original")
	}
}

func TestNPCDangerAvoidsGoalsAndCrossingsWithinBudget(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	s.npcRandom = func() float64 { return .5 }
	p := defaultNPCSettings()
	p.Visit, p.Wander, p.Wait, p.Assigned, p.Places = 1, 0, 0, true, []string{"target"}
	z := npcTestZone("target", npc.FloorID, 50)
	sc.NPCBehavior = &npcBehavior{Zones: map[string]npcZone{z.ID: z}}
	d := npcDanger{center: geom.ScenePoint{X: 50}, radius2: 25}
	if _, _, reason := s.chooseNPC(ss, sc, npc, p, d); reason != npcUnsafeRoute || sc.npcWork.Searches != 0 {
		t.Fatal("searched for an unsafe destination")
	}
	d.center.X = 25
	if _, _, reason := s.chooseNPC(ss, sc, npc, p, d); reason != npcUnsafeRoute || sc.npcWork.Searches != 1 {
		t.Fatal("crossed the danger circle or repeated the search")
	}
	// With the same weights and draw the first pick remains target.
	sc.NPCBehavior.Zones["safe"] = npcTestZone("safe", npc.FloorID, -50)
	p.Places = []string{"safe", "target"}
	order, _, reason := s.chooseNPC(ss, sc, npc, p, d)
	if reason != "" || order.Zone != "safe" || sc.npcWork.Searches != 2 {
		t.Fatal("missed direct alternative", order, reason)
	}
}

func TestNPCDangerReplanAndExplicitOrders(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	now := time.Now()
	p := defaultNPCSettings()
	p.PanicRadius = 1
	f := &npcFear{center: geom.ScenePoint{X: 30}, floor: npc.FloorID, transition: npc.TransitionRevision, start: now, duration: time.Minute, fraction: 1}
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {
		Character: npc.CharacterInstanceID, Enabled: true, Settings: p, fear: f,
	}}}
	near := npcDestination{Point: geom.ScenePoint{X: 10}, Speed: 5}
	far := npcDestination{Point: geom.ScenePoint{X: 50}, Speed: 5}
	sc.NPCOrders = map[string]npcOrder{npc.ID: {Activity: "visit", Anchor: npcAnchor(npc), Goal: near, Next: &far}}
	s.installNPCOrder(ss, sc, npc.ID, now)
	if sc.npcRoutes[npc.ID] == nil || sc.NPCOrders[npc.ID].Next != nil {
		t.Fatal("unsafe local continuation survived a replan")
	}
	sc.NPCOrders[npc.ID] = npcOrder{Activity: "wander", Anchor: npcAnchor(npc), Goal: far}
	s.installNPCOrder(ss, sc, npc.ID, now)
	if sc.npcRoutes[npc.ID] != nil || sc.npcPending[npc.ID] == nil || sc.npcPending[npc.ID].reason != npcUnsafeRoute {
		t.Fatal("unsafe replan did not wait")
	}
	sc.NPCOrders[npc.ID] = npcOrder{Anchor: npcAnchor(npc), Goal: far}
	s.installNPCOrder(ss, sc, npc.ID, now)
	if sc.npcRoutes[npc.ID] == nil || sc.npcPending[npc.ID] != nil {
		t.Fatal("explicit order affected by autonomous fear")
	}
}
