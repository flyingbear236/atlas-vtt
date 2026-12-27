package server

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func simulationPeer(s *Server, ss *Session, sc *Scene, m *Member) *peer {
	p := &peer{session: ss.ID, member: m, sceneID: sc.ID, floorID: firstFloorID(sc), out: make(chan any, 256)}
	s.peers[p] = true
	return p
}

func TestSimulationPresence(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	defer clear(s.peers)
	other := newScene("town", "Town")
	other.Published = true
	ss.Scenes[other.ID] = other
	now := time.Now()
	player := simulationPeer(s, ss, sc, m)
	s.startSimulation(ss, now)
	check := func(want ...string) {
		t.Helper()
		s.refreshSimulation(ss, now)
		if len(ss.sim.active) != len(want) {
			t.Fatalf("active %v want %v", ss.sim.active, want)
		}
		for _, id := range want {
			if ss.sim.active[id] == nil {
				t.Fatalf("missing active scene %s", id)
			}
		}
	}
	check()
	if ss.playerTimeIssue(player, Command{Type: "roll"}) != missingGM {
		t.Fatal("missing pause")
	}
	tok := sc.Tokens["a"]
	tok.X = 12
	s.command(ss, player, Command{Type: "final", Token: tok, SceneID: sc.ID, Seq: 1, Client: "p", at: now})
	if sc.Tokens["a"].X != 0 || ss.Receipts[m.ID+":p"].Error != missingGM {
		t.Fatal("direct command bypassed pause", ss.Receipts)
	}
	cfg := simulationSettings{Activity: "always", Scope: "all"}
	s.command(ss, player, Command{Type: "simulationSet", Simulation: &cfg, Seq: 2, Client: "p", at: now})
	if ss.Simulation.Activity != "" {
		t.Fatal("player changed settings")
	}
	gm := &Member{ID: "gm", GM: true}
	ss.Members[gm.ID] = gm
	a := simulationPeer(s, ss, other, gm)
	check(sc.ID, other.ID)
	b := simulationPeer(s, ss, sc, gm)
	a.sceneID = sc.ID
	check(sc.ID)
	delete(s.peers, b)
	check(sc.ID)
	second := simulationPeer(s, ss, other, &Member{ID: "2", GM: true})
	delete(s.peers, a)
	check(sc.ID, other.ID)
	second.member.GM = false
	check()
	second.member.GM = true
	other.Background = true
	second.sceneID = ""
	check(sc.ID, other.ID)
	second.invalidated = true
	check()
	ss.Simulation.Activity = "members"
	check(sc.ID, other.ID)
	delete(s.peers, player)
	check()
	second.invalidated = false
	s.command(ss, second, Command{Type: "simulationSet", Simulation: &cfg, Seq: 1, Client: "g", at: now})
	if ss.Simulation != cfg {
		t.Fatal("GM settings rejected", ss.Receipts)
	}
	off := false
	s.command(ss, second, Command{Type: "sceneUpdate", SceneID: other.ID, Background: &off, Seq: 2, Client: "g", at: now})
	if r := ss.Receipts["2:g"]; r.Seq != 2 || r.Error != "" || !other.Background {
		t.Fatal("all-scenes mode overwrote the individual flag", r)
	}
	delete(s.peers, second)
	check(sc.ID, other.ID)
	if _, ok := s.simulationView(ss, m)["settings"]; ok {
		t.Fatal("player received GM settings")
	}
	for _, bad := range []simulationSettings{{Activity: "x"}, {Scope: "invalid"}, {CampaignDelay: -1}, {SceneDelay: 14}} {
		if bad.valid() {
			t.Fatal("invalid setting accepted")
		}
	}
}

func TestSimulationDelay(t *testing.T) {
	for _, delays := range [][2]int{{30, 15}, {15, 30}} {
		ss, _, sc := spatialFixture(t)
		s := testServer(t, t.TempDir())
		s.sessions[ss.ID] = ss
		defer clear(s.peers)
		p := simulationPeer(s, ss, sc, &Member{ID: "gm", GM: true})
		ss.Simulation = simulationSettings{CampaignDelay: delays[0], SceneDelay: delays[1]}
		at := time.Now()
		s.startSimulation(ss, at)
		for i := 0; i < 2; i++ {
			delete(s.peers, p)
			s.refreshSimulation(ss, at)
			if !ss.sim.next.Equal(at.Add(15 * time.Second)) {
				t.Fatal("grace periods did not start concurrently")
			}
			if i == 0 {
				at = at.Add(time.Second)
				s.peers[p] = true
				s.refreshSimulation(ss, at)
				if !ss.sim.next.IsZero() {
					t.Fatal("return did not cancel both deadlines")
				}
			}
		}
		s.simulationDeadlines(ss, at.Add(7*24*time.Hour))
		if !ss.sim.next.IsZero() || len(ss.sim.active) > 0 || sc.GameMS != 16000 {
			t.Fatal("late scheduler changed cutoff", sc.GameMS)
		}
	}
}

func simulationPoison(ss *Session, cid string) {
	c := WithResourceCurrent(ss.CharacterInstances[cid], "hp", defs.IntegerStatValue(30))
	c.TimedEffects = []TimedEffect{{ID: "poison-" + cid, EffectID: "burning", Recipient: cid, Source: ActionInstanceRef{CharacterID: cid}, SourceFields: capturedFields{"source.damage": int64(5)}, RemainingMS: 18000}}
	ss.CharacterInstances[cid] = c
}
func simulationCopy(ss *Session, sc *Scene) *Scene {
	city := newScene("city", "City")
	city.Published = true
	city.MapTools.Calibration = sc.MapTools.Calibration
	for id, tok := range sc.Tokens {
		tok.FloorID = firstFloorID(city)
		tok.LayerID = layerIDByKind(city, tok.FloorID, layerKindTokens)
		city.Tokens[id] = tok
	}
	city.rebuildRuntime()
	ss.Scenes[city.ID] = city
	rebuildCharacterReferences(ss)
	return city
}
func simulationTick(t *testing.T, s *Server, at time.Time) {
	t.Helper()
	if err := s.checkpointClocks(at); err != nil || s.storageDegraded {
		t.Fatal("clock checkpoint", err)
	}
}

func TestSimulationSharedClocks(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation.Activity = "always"
	sc.Background = true
	for i := 1; i < 100; i++ {
		tok := sc.Tokens["a"]
		tok.ID = fmt.Sprintf("a%d", i)
		sc.Tokens[tok.ID] = tok
	}
	delete(sc.Tokens, "t")
	delete(sc.Tokens, "alias")
	rebuildCharacterReferences(ss)
	simulationPoison(ss, "hero")
	simulationPoison(ss, "other")
	at := time.Now()
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	assert := func(id string, hp, remain, progress int64) {
		t.Helper()
		c := ss.CharacterInstances[id]
		if c.ResourceCurrent["hp"].Integer() != hp || len(c.TimedEffects) != 1 || c.TimedEffects[0].RemainingMS != remain || c.TimedEffects[0].ProgressMS != progress {
			t.Fatalf("%s hp %d effects %+v", id, c.ResourceCurrent["hp"].Integer(), c.TimedEffects)
		}
	}
	if len(ss.sim.timers) != 1 || len(ss.sim.deadlines) != 1 || len(ss.npcReferences("hero")) != 0 {
		t.Fatal("expected one active recipient")
	}
	at = at.Add(6 * time.Second)
	for range 2 {
		if err := s.processEffectClocks(at, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(ss.sim.deadlines) != 1 || !ss.sim.deadlines[0].at.Equal(at.Add(6*time.Second)) {
		t.Fatal("duplicate or stale deadline after shared tick")
	}
	assert("hero", 25, 12000, 0)
	assert("other", 30, 18000, 0)
	city.Background = true
	s.refreshSimulation(ss, at)
	at = at.Add(time.Second)
	remove := func(sc *Scene, id string) {
		tok := sc.Tokens[id]
		delete(sc.Tokens, id)
		updateCharacterReference(ss, sc.ID, tok, true, Token{}, false)
		s.afterSimulationCommand(ss, Command{Type: "delete", at: at}, "")
	}
	for id := range sc.Tokens {
		remove(sc, id)
	}
	at = at.Add(time.Second)
	tok := city.Tokens["a"]
	remove(city, "a")
	assert("hero", 25, 10000, 2000)
	if ss.characterMode("hero") != frozenTime {
		t.Fatal("unplaced character runs")
	}
	city.Background = false
	s.refreshSimulation(ss, at)
	at = at.Add(7 * 24 * time.Hour)
	simulationTick(t, s, at)
	assert("other", 30, 16000, 2000)
	assert("hero", 25, 10000, 2000)
	sc.Tokens["a"] = tok
	updateCharacterReference(ss, sc.ID, Token{}, false, tok, true)
	s.afterSimulationCommand(ss, Command{Type: "create", at: at}, "")
	for i := 0; i < 40; i++ {
		at = at.Add(100 * time.Millisecond)
		sc.Background = false
		s.refreshSimulation(ss, at)
		at = at.Add(time.Hour)
		sc.Background = true
		s.refreshSimulation(ss, at)
	}
	assert("hero", 20, 6000, 0)
	assert("other", 30, 16000, 2000)
}

func TestSimulationCombat(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation.Activity = "always"
	sc.Background, city.Background = true, true
	at := time.Now()
	simulationPoison(ss, "hero")
	simulationPoison(ss, "other")
	setup := &effectClockBatch{ss: ss, clockTime: at}
	testAura(t, setup, city, "t", 6, auraRule{Trigger: "inside", Targets: "all", IntervalMS: 2000})
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	sc.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "a", Score: 20}}, RoundSeconds: 6}
	op := func(operation string) {
		t.Helper()
		b := &effectClockBatch{ss: ss, clockTime: at}
		next, err := b.initiative(sc, &maptools.InitiativeCommand{Operation: operation}, at)
		if err != nil {
			t.Fatal(err)
		}
		sc.Initiative = next
		b.publish(s, at)
		s.syncBattleClocks(ss, at)
	}
	at = at.Add(time.Second)
	op("start")
	if ss.characterMode("hero") != turnTime || ss.characterMode("other") != realTime {
		t.Fatal("wrong owner")
	}
	p := &peer{sceneID: city.ID, member: m}
	if ss.playerTimeIssue(p, Command{Type: "final", Token: city.Tokens["a"]}) == "" {
		t.Fatal("combat bypass")
	}
	p.sceneID = sc.ID
	owned := sc.Tokens["a"]
	unowned := owned
	unowned.OwnerIDs = nil
	sc.Tokens["a"] = unowned
	equip := Command{Type: "characterItemEquip", CharacterID: "hero"}
	if ss.playerTimeIssue(p, equip) == "" || ss.playerTimeIssue(p, Command{Type: "characterResourceCurrentReset", CharacterID: "hero"}) == "" {
		t.Fatal("external owner used the battle sheet")
	}
	if err := applyCharacterCommand(ss, m, sc.ID, equip, newCharacterMutation(ss)); err != errBudgetNotInCombat {
		t.Fatal("missing initiative ownership check", err)
	}
	sc.Tokens["a"] = owned
	if ss.playerTimeIssue(p, equip) != "" {
		t.Fatal("battle token owner lost access")
	}
	hp := func(cid string) int64 { return ss.CharacterInstances[cid].ResourceCurrent["hp"].Integer() }
	at = at.Add(5 * time.Second)
	simulationTick(t, s, at)
	if hp("hero") != 30 || hp("other") > 25 || ss.CharacterInstances["other"].TimedEffects[0].RemainingMS != 12000 {
		t.Fatal("wrong real tick", hp("hero"), hp("other"))
	}
	remaining := ss.CharacterInstances["other"].TimedEffects[0].RemainingMS
	op("next")
	if hp("hero") != 25 || ss.CharacterInstances["other"].TimedEffects[0].RemainingMS != remaining {
		t.Fatal("wrong turn tick", hp("hero"))
	}
	sc.Background = false
	s.refreshSimulation(ss, at)
	turn := sc.Initiative.TurnID
	if ss.characterMode("hero") != frozenTime {
		t.Fatal("combatant unfrozen by alias")
	}
	at = at.Add(3 * time.Second)
	simulationTick(t, s, at)
	sc.Background = true
	s.refreshSimulation(ss, at)
	if hp("hero") != 25 || turn != sc.Initiative.TurnID {
		t.Fatal("paused battle changed")
	}
	op("end")
	if ss.characterMode("hero") != realTime || ss.CharacterInstances["other"].TimedEffects[0].ProgressMS != 3000 {
		t.Fatal("end reset other timers")
	}
	simulationTick(t, s, at.Add(time.Second))
	if hp("hero") != 22 {
		t.Fatal("missed aura ticks replayed, hp", hp("hero"))
	}
	simulationTick(t, s, at.Add(3*time.Second))
	if ss.CharacterInstances["other"].TimedEffects[0].RemainingMS != 6000 {
		t.Fatal("other character did not resume on time")
	}
}

func TestSimulationNPCRoute(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	at := time.Now()
	ss.Simulation.Activity = "members"
	p := simulationPeer(s, ss, sc, &Member{ID: "member"})
	defer clear(s.peers)
	sc.Published = true
	s.startSimulation(ss, at)
	if err := s.assignNPC(ss, sc, npc.ID, npcDestination{Point: geom.ScenePoint{X: 40}, Speed: 2}, nil, at); err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Second)
	x := sc.tokenAt(npc.ID, at).X
	delete(s.peers, p)
	s.refreshSimulation(ss, at)
	at = at.Add(7 * 24 * time.Hour)
	if _, ok := s.nextNPCEvent(); ok || x == 0 || sc.tokenAt(npc.ID, at).X != x || len(sc.NPCOrders) != 1 || needsSimulation(ss) {
		t.Fatalf("pause: %v %v %v", x, sc.Tokens[npc.ID].X, sc.NPCOrders)
	}
	s.peers[p] = true
	s.refreshSimulation(ss, at)
	if sc.tokenAt(npc.ID, at).X != x || sc.tokenAt(npc.ID, at.Add(time.Second)).X <= x {
		t.Fatal("route did not resume from checkpoint")
	}
}

func TestSimulationSourcesAndManualPause(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation.Activity = "always"
	sc.Background, city.Background = true, true
	at := time.Now()
	ss.CharacterInstances["hero"] = WithResourceCurrent(ss.CharacterInstances["hero"], "hp", defs.IntegerStatValue(30))
	b := &effectClockBatch{ss: ss, clockTime: at}
	for _, scene := range []*Scene{sc, city} {
		testAura(t, b, scene, "t", 6, auraRule{Trigger: "inside", Targets: "all", IntervalMS: 2000})
	}
	grant := testAura(t, b, sc, "t", 6, auraRule{Trigger: "inside", Targets: "all"})
	testAura(t, b, sc, "t", 6, auraRule{Trigger: "enter", Targets: "all"})
	sc.Areas[0].RemainingMS = 15000
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	hp := func() int64 { return ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() }
	initial := hp()
	check := func(dormant bool, remaining int64, want int64) {
		t.Helper()
		if sc.Areas[0].RemainingMS != remaining || hp() != want {
			t.Fatalf("hp=%v want %v remaining=%v want %v", hp(), want, sc.Areas[0].RemainingMS, remaining)
		}
		for _, e := range ss.CharacterInstances["hero"].TimedEffects {
			if e.AreaID == grant && e.dormant == dormant && sc.Areas[2].Aura.Contacts["hero"].Inside {
				return
			}
		}
		t.Fatalf("contact or modifier changed %+v", ss.CharacterInstances["hero"].TimedEffects)
	}
	at = at.Add(3 * time.Second)
	simulationTick(t, s, at)
	check(false, 12000, initial-6)
	sc.Background = false
	s.refreshSimulation(ss, at)
	at = at.Add(2 * time.Second)
	simulationTick(t, s, at)
	check(true, 12000, initial-9)
	city.Background = false
	s.refreshSimulation(ss, at)
	at = at.Add(7 * 24 * time.Hour)
	sc.Background = true
	s.refreshSimulation(ss, at)
	check(false, 12000, initial-9)
	at = at.Add(time.Second)
	simulationTick(t, s, at)
	check(false, 11000, initial-12)
	disabled := true
	batch := &effectClockBatch{ss: ss}
	if _, err := batch.initiative(sc, &maptools.InitiativeCommand{Operation: "effectTime", EffectTimeDisabled: &disabled}, at); err != nil {
		t.Fatal(err)
	}
	batch.publish(s, at)
	sc.Background = false
	s.refreshSimulation(ss, at)
	sc.Background = true
	at = at.Add(time.Hour)
	s.refreshSimulation(ss, at)
	simulationTick(t, s, at.Add(time.Minute))
	if !ss.EffectTimeDisabled || ss.hasClockWork() {
		t.Fatal("manual pause was lost")
	}
	check(false, 11000, initial-12)
}

func TestSimulationRestart(t *testing.T) {
	root := t.TempDir()
	setup := testServer(t, root)
	ss, m, sc := spatialFixture(t)
	ss.Name, ss.Invite = "Restart", "invite"
	m.Name, m.Secret, m.Role = "Player", "secret", "player"
	ss.Keys = map[string]string{m.Secret: m.ID}
	ss.LibraryRevision = 1
	setup.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	cold := newScene("empty", "Empty")
	ss.Scenes[cold.ID] = cold
	sc.Background, city.Background = true, true
	for _, scene := range ss.Scenes {
		for id, tok := range scene.Tokens {
			tok.LayerID = layerIDByKind(scene, tok.FloorID, layerKindTokens)
			scene.Tokens[id] = tok
		}
	}
	ss.Simulation = simulationSettings{Activity: "always", SceneDelay: 15}
	sc.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "a", Score: 20}}, RoundSeconds: 6}
	simulationPoison(ss, "hero")
	simulationPoison(ss, "other")
	now := time.Now()
	ss.rebuildTimedRecipients(now)
	setup.startSimulation(ss, now)
	b := &effectClockBatch{ss: ss, clockTime: now}
	next, err := b.initiative(sc, &maptools.InitiativeCommand{Operation: "start"}, now)
	if err != nil {
		t.Fatal(err)
	}
	sc.Initiative = next
	b.publish(setup, now)
	setup.syncBattleClocks(ss, now)
	simulationTick(t, setup, now.Add(3*time.Second))
	setup.dirty = true
	if err := setup.save(); err != nil {
		t.Fatal(err)
	}
	if err := setup.stop(); err != nil {
		t.Fatal(err)
	}
	restored, err := openTestServer(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.stop()
	live := restored.sessions[ss.ID]
	if live == nil || !needsSimulation(live) || live.Simulation != ss.Simulation {
		t.Fatal("permanent campaign not restored")
	}
	at := now.Add(7 * 24 * time.Hour)
	restored.startSimulation(live, at)
	if live.sceneMode(cold.ID) != frozenTime || live.characterMode("hero") != turnTime || live.characterMode("other") != realTime || live.Scenes[sc.ID].Initiative.TurnID != next.TurnID {
		t.Fatal("owners or initiative lost")
	}
	e := live.CharacterInstances["other"].TimedEffects[0]
	if e.RemainingMS != 15000 || e.ProgressMS != 3000 {
		t.Fatal("progress lost", e)
	}
	simulationTick(t, restored, at.Add(3*time.Second))
	if live.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 25 || live.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 30 {
		t.Fatal("downtime replayed")
	}
}

func TestSimulationFrozenPromptPreventsSceneDeletion(t *testing.T) {
	f := newActionFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	installCompoundRules(t, ss)
	ss.CombatSettings.ActionRollMode = "manual"
	ss.Simulation.Activity, sc.Background = "always", true
	at := time.Now()
	s.startSimulation(ss, at)
	gm := &peer{session: ss.ID, member: ss.Members["gm"], out: make(chan any, 64)}
	s.command(ss, gm, Command{Type: "sceneDelete", SceneID: sc.ID, Client: "catalog", Seq: 1, at: at})
	head, _, version := ss.editTops(sc.ID, gm.member.ID)
	if head == nil {
		t.Fatal("missing scene deletion")
	}
	s.command(ss, gm, Command{Type: "editorUndo", SceneID: sc.ID, Client: "restore", Seq: 1, at: at, Editor: &editorRequest{Catalog: true, ID: head.ID, Version: version}})
	sc = ss.Scenes[sc.ID]
	if sc == nil {
		t.Fatal("missing restored scene")
	}
	gm.sceneID = sc.ID
	p := &peer{session: ss.ID, member: ss.Members["alice"], sceneID: sc.ID, out: make(chan any, 64)}
	s.command(ss, p, Command{Type: "actionExecute", SceneID: sc.ID, Client: "manual", Seq: 1, at: at, ActionGeneration: ss.ActionGeneration,
		Action: &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "combined", TargetTokenID: "token-goblin", Target: &ActionInstanceRef{CharacterID: "goblin"}}})
	if len(ss.PendingActions) != 1 {
		t.Fatal("missing manual roll", ss.Receipts["alice:manual"])
	}
	_, redo, version := ss.editTops(sc.ID, gm.member.ID)
	if redo == nil {
		t.Fatal("missing redo")
	}
	s.command(ss, gm, Command{Type: "editorRedo", SceneID: sc.ID, Client: "restore", Seq: 2, at: at, Editor: &editorRequest{ID: redo.ID, Version: version}})
	if ss.Receipts["gm:restore"].Error != "Сначала завершите или отмените ожидающие действия на сцене" || ss.Scenes[sc.ID] != sc || len(ss.PendingActions) != 1 {
		t.Fatal("redo orphaned a pending action", ss.Receipts["gm:restore"])
	}
	sc.Background = false
	s.refreshSimulation(ss, at.Add(time.Second))
	wake := at.Add(7 * 24 * time.Hour)
	s.expireSessionActions(ss, wake)
	if ss.sceneMode(sc.ID) != frozenTime || len(ss.PendingActions) != 1 {
		t.Fatal("frozen prompt expired")
	}
	s.command(ss, gm, Command{Type: "sceneDelete", SceneID: sc.ID, Client: "delete", Seq: 1, at: wake})
	if ss.Receipts["gm:delete"].Error != "Сначала завершите или отмените ожидающие действия на сцене" || ss.Scenes[sc.ID] != sc || len(ss.PendingActions) != 1 {
		t.Fatal("scene deletion orphaned a prompt", ss.Receipts["gm:delete"])
	}
	sc.Background = true
	s.refreshSimulation(ss, wake)
	s.expireSessionActions(ss, wake.Add(actionStepLifetime+time.Second))
	if len(ss.PendingActions) != 0 {
		t.Fatal("resumed prompt never expired")
	}
}

func simulationBlind(t *testing.T, ss *Session, sc *Scene, at time.Time, retain bool) string {
	t.Helper()
	b := &effectClockBatch{ss: ss, clockTime: at}
	req := &manualAreaRequest{EffectID: "blind", FloorID: firstFloorID(sc), Center: auraPoint(sc.Tokens["a"]), RadiusMeters: 1, DurationMS: 18000, Color: "#e2a36e", Visible: true, RetainOnExit: retain}
	if err := b.createManualArea(sc, req, req.FloorID, at); err != nil {
		t.Fatal(err)
	}
	return sc.Areas[len(sc.Areas)-1].ID
}

func TestSimulationSuppressedAreaExitAndReplay(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation.Activity, city.Background = "always", true
	at := time.Now()
	aid := simulationBlind(t, ss, sc, at, true)
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	old := ss.CharacterInstances["hero"]
	if len(old.TimedEffects) != 1 || !old.TimedEffects[0].dormant {
		t.Fatal("missing dormant grant")
	}
	next := cloneCharacterInstance(old)
	next.Name = "Changed"
	b := &changeBuilder{}
	b.character(old, next)
	restore, err := ss.applyCombat(city, b, at.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	got := ss.CharacterInstances["hero"]
	if got.Name != next.Name || !got.TimedEffects[0].dormant || got.TimedEffects[0].AreaID != aid {
		t.Fatal("history replay activated a frozen modifier")
	}
	restore()
	tok := sc.Tokens["a"]
	tok.X = 100
	sc.Tokens[tok.ID] = tok
	sc.rebuildRuntime()
	batch := &effectClockBatch{ss: ss, clockTime: at.Add(2 * time.Second)}
	if err := batch.reconcileAreaModifiers(true); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["hero"].TimedEffects) != 0 {
		t.Fatal("suppressed exit created a personal effect")
	}
}

func TestSimulationExpiryPreservesFrozenSource(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation.Activity, sc.Background = "always", true
	at := time.Now()
	expiring := simulationBlind(t, ss, sc, at, true)
	ss.rebuildTimedRecipients(at)
	frozen := simulationBlind(t, ss, city, at, true)
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	if len(ss.sim.holders[expiring]) != 1 || len(ss.sim.holders[frozen]) != 1 {
		t.Fatal("missing initial grants")
	}
	if err := s.processEffectClocks(at.Add(18*time.Second), false); err != nil {
		t.Fatal(err)
	}
	effects := ss.CharacterInstances["hero"].TimedEffects
	if len(effects) != 1 || effects[0].AreaID != frozen || !effects[0].dormant || city.Areas[0].RemainingMS != 18000 ||
		len(sc.Areas) != 0 || len(ss.sim.holders[expiring]) != 0 || ss.hasClockWork() {
		t.Fatal("expiry changed the wrong source or retained a timer", effects)
	}
}

func TestSimulationEmptyAuraAndDisabledCountdown(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	ss.Simulation.Activity, sc.Background = "always", true
	at := time.Now()
	ss.CharacterInstances["hero"] = WithResourceCurrent(ss.CharacterInstances["hero"], "hp", defs.IntegerStatValue(30))
	b := &effectClockBatch{ss: ss, clockTime: at}
	req := &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: firstFloorID(sc), RadiusMeters: 1, DurationMS: -1, Color: "#e2a36e", Visible: true, AnchorTokenID: "t", Aura: &auraRule{Trigger: "inside", Targets: "players"}, TickAt: "turn_end"}
	if err := b.createManualArea(sc, req, req.FloorID, at); err != nil {
		t.Fatal(err)
	}
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	if ss.hasClockWork() {
		t.Fatal("empty unlimited aura kept a timer")
	}
	at = at.Add(time.Minute)
	tok := sc.Tokens["a"]
	tok.X = 50
	sc.Tokens[tok.ID] = tok
	sc.rebuildRuntime()
	b = &effectClockBatch{ss: ss, clockTime: at}
	if err := b.reconcileAreaModifiers(true); err != nil {
		t.Fatal(err)
	}
	b.publish(s, at)
	if !sc.Areas[0].Aura.Contacts["hero"].Inside {
		t.Fatal("missing first contact")
	}
	for _, step := range []struct {
		seconds int
		hp      int64
	}{{0, 30}, {5, 30}, {6, 27}} {
		if err := s.processEffectClocks(at.Add(time.Duration(step.seconds)*time.Second), false); err != nil {
			t.Fatal(err)
		}
		if got := ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer(); got != step.hp {
			t.Fatal("empty time charged to a new recipient", step.seconds, got)
		}
	}
	ss.EffectTimeDisabled = true
	views := projectAreas(ss, sc, false, firstFloorID(sc), nil)
	if len(views) != 1 || views[0].Paused || views[0].Inspection == nil || !views[0].Inspection.TimeDisabled {
		t.Fatal("disabled countdown presented as suspended area")
	}
}

func TestSimulationLinkCommitsRosterAndGrants(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation.Activity, sc.Background, city.Background = "always", true, true
	at := time.Now()
	other := ss.CharacterInstances["other"]
	other.Persistent = true
	ss.CharacterInstances[other.ID] = other
	simulationPoison(ss, other.ID)
	aid := simulationBlind(t, ss, sc, at, false)
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	sc.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "a", Score: 20}}, RoundSeconds: 6}
	b := &effectClockBatch{ss: ss, clockTime: at}
	next, err := b.initiative(sc, &maptools.InitiativeCommand{Operation: "start"}, at)
	if err != nil {
		t.Fatal(err)
	}
	sc.Initiative = next
	b.publish(s, at)
	s.syncBattleClocks(ss, at)
	p := &peer{session: ss.ID, member: &Member{ID: "gm", GM: true}, sceneID: sc.ID, out: make(chan any, 64)}
	cmd := Command{Type: "characterLink", SceneID: sc.ID, TokenID: "a", CharacterID: other.ID, Client: "link", Seq: 1, at: at.Add(3 * time.Second)}
	store := &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
	s.store = store
	s.command(ss, p, cmd)
	if store.calls == 0 || sc.Tokens["a"].CharacterInstanceID != "hero" || ss.CharacterInstances["other"].TimedEffects[0].RemainingMS != 18000 || !ss.sim.timers["other"] {
		t.Fatal("failed link leaked a clock or binding")
	}
	store.fail = false
	s.command(ss, p, cmd)
	if ss.characterMode("other") != turnTime || ss.characterMode("hero") != realTime || ss.sim.timers["other"] {
		t.Fatal("wrong clock after link", ss.Receipts["gm:link"])
	}
	file, err := s.campaignStore().Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range []*Session{ss, file.Sessions[ss.ID]} {
		effects := current.CharacterInstances["other"].TimedEffects
		if current.Scenes[sc.ID].Tokens["a"].CharacterInstanceID != "other" || len(current.CharacterInstances["hero"].TimedEffects) != 0 || len(effects) != 2 || effects[0].RemainingMS != 15000 || effects[1].AreaID != aid {
			t.Fatal("binding, grants and elapsed time diverged", effects)
		}
	}
}

func TestSimulationRetryFailedPause(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	ss.Simulation.Activity, sc.Background = "always", true
	simulationPoison(ss, "hero")
	at := time.Now().Add(-time.Minute)
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	store := &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
	s.store = store
	sc.Background = false
	s.refreshSimulation(ss, at.Add(7*time.Second))
	if ss.boundaryError() == nil || !s.storageDegraded || !ss.sim.timers["hero"] || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 30 {
		t.Fatal("failed pause discarded the clock or leaked damage")
	}
	if err := s.flushLocked(); err == nil || ss.boundaryError() == nil {
		t.Fatal("failed retry cleared the boundary")
	}
	store.fail = false
	if err := s.flushLocked(); err != nil {
		t.Fatal(err)
	}
	c := ss.CharacterInstances["hero"]
	if ss.boundaryError() != nil || ss.characterMode("hero") != frozenTime || c.ResourceCurrent["hp"].Integer() != 25 || c.TimedEffects[0].RemainingMS != 11000 || c.TimedEffects[0].ProgressMS != 1000 {
		t.Fatal("wrong elapsed time or duplicate tick on retry", c.TimedEffects)
	}
}

func TestSimulationLiveNPCWaitCommit(t *testing.T) {
	ss, sc, _ := movementFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	npc := sc.Tokens["a"]
	npc.OwnerIDs = nil
	sc.Tokens[npc.ID] = npc
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {Character: npc.CharacterInstanceID, Enabled: true, Settings: defaultNPCSettings()}}}
	ss.Simulation.Activity, sc.Background = "always", true
	at := time.Now().Add(-time.Second)
	s.startSimulation(ss, at)
	s.enqueueNPCDecision(ss, sc, npc.ID, at.Add(time.Minute), "")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	// A second, incremental commit must supersede the original deadline.
	s.enqueueNPCDecision(ss, sc, npc.ID, at.Add(30*time.Second), "")
	r := sc.npcPending[npc.ID]
	r.retryLevel = 2
	r.threat = &npcShot{from: auraPoint(npc), floor: npc.FloorID}
	a := sc.npcActor(npc.ID)
	a.fear = &npcFear{floor: npc.FloorID, start: at, duration: time.Minute, fraction: .5, speed: 1, runsLeft: 2}
	sc.NPCBehavior.Actors[npc.ID] = a
	if err := s.flushLocked(); err != nil {
		t.Fatal(err)
	}
	load := func() *Scene {
		t.Helper()
		file, err := s.campaignStore().Load()
		if err != nil {
			t.Fatal(err)
		}
		return file.Sessions[ss.ID].Scenes[sc.ID]
	}
	saved := load()
	d, f := saved.SavedDecisions[npc.ID], saved.SavedFears[npc.ID]
	if end := saved.GameMS + d.RemainingMS; end < 29999 || end > 30000 || d.Retry != 2 || d.Threat == nil || d.Floor != npc.FloorID || f.ElapsedMS != saved.GameMS || f.RunsLeft != 2 {
		t.Fatalf("ordinary flush lost live waits: %+v %+v game=%d", d, f, saved.GameMS)
	}
	// Advance only the durable scene clock. The decision row itself
	// remains unchanged until an NPC is rescheduled or cancelled.
	sc.gameAnchor = sc.gameAnchor.Add(-5 * time.Second)
	s.deferSceneClock(ss, sc)
	s.dirty = true
	if err := s.flushLocked(); err != nil {
		t.Fatal(err)
	}
	later := load()
	if later.SavedDecisions[npc.ID].RemainingMS != d.RemainingMS-(later.GameMS-saved.GameMS) || later.SavedFears[npc.ID].ElapsedMS != later.GameMS {
		t.Fatal("incremental scene save reset the NPC wait")
	}
	s.cancelNPCDecision(sc, npc.ID)
	if err := s.flushLocked(); err != nil {
		t.Fatal(err)
	}
	if saved = load(); len(saved.SavedDecisions) != 0 || len(saved.SavedFears) != 1 {
		t.Fatal("cancellation revived an old decision or lost fear")
	}
}

func TestSimulationIndependentCopy(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	created, err := ss.collectionTokens(&npcSpawnRequest{Count: 1, Placements: []collectionPlacement{{Key: "c:hero", Copy: true, Count: 1}}}, reg)
	if err != nil {
		t.Fatal(err)
	}
	duplicate := created[0].character
	if duplicate.ID == "hero" || duplicate.ID == "" {
		t.Fatal("copy shares identity")
	}
	ss.CharacterInstances[duplicate.ID] = duplicate
	tok := city.Tokens["a"]
	tok.CharacterInstanceID = duplicate.ID
	city.Tokens[tok.ID] = tok
	rebuildCharacterReferences(ss)
	simulationPoison(ss, "hero")
	simulationPoison(ss, duplicate.ID)
	ss.Simulation.Activity, sc.Background = "always", true
	at := time.Now()
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	simulationTick(t, s, at.Add(6*time.Second))
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 25 || ss.CharacterInstances[duplicate.ID].ResourceCurrent["hp"].Integer() != 30 {
		t.Fatal("original advanced the frozen copy")
	}
	sc.Background, city.Background = false, true
	s.refreshSimulation(ss, at.Add(6*time.Second))
	simulationTick(t, s, at.Add(12*time.Second))
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 25 || ss.CharacterInstances[duplicate.ID].ResourceCurrent["hp"].Integer() != 25 {
		t.Fatal("copy advanced the frozen original")
	}
}

// The controlled-time scale test measures simulation work without SQLite I/O.
type simulationMeasurementStore struct{ campaignStore }

func (simulationMeasurementStore) Commit(campaignWrite) error { return nil }

// Measure dequeued decisions here. Actual timer wakes are counted at the
// actor's select and exposed through the campaign's NPC diagnostics.
func TestSimulationScale(t *testing.T) {
	for _, tc := range [][2]int{{1, 1}, {20, 1}, {20, 3}, {20, 0}} {
		count, active := tc[0], tc[1]
		t.Run(fmt.Sprintf("%d_scenes_%d_live", count, active), func(t *testing.T) {
			ss, _, base := spatialFixture(t)
			ss.Scenes = map[string]*Scene{}
			s := &Server{sessions: map[string]*Session{ss.ID: ss}, store: simulationMeasurementStore{}, npcRandom: func() float64 { return .5 }}
			if active > 0 {
				ss.Simulation.Activity = "always"
			}
			now := time.Now()
			for i := 0; i < count; i++ {
				sc := simulationCrowd(ss, base.Tokens["t"], i)
				sc.Background = i < active || active == 0
				for j := 0; j < 500; j++ {
					tok := sc.Tokens[fmt.Sprint(j)]
					c := cloneCharacterInstance(ss.CharacterInstances["other"])
					c.ID = fmt.Sprintf("npc%d_%d", i, j)
					ss.CharacterInstances[c.ID] = c
					tok.CharacterInstanceID = c.ID
					sc.Tokens[tok.ID] = tok
					a := sc.NPCBehavior.Actors[tok.ID]
					a.Character = c.ID
					sc.NPCBehavior.Actors[tok.ID] = a
					if j < 50 {
						simulationPoison(ss, c.ID)
					}
				}
				sc.rebuildRuntime()
			}
			rebuildCharacterReferences(ss)
			ss.rebuildTimedRecipients(now)
			s.startSimulation(ss, now)
			if ss.hasClockWork() != (active > 0) || len(ss.sim.timers) != active*50 || len(ss.sim.deadlines) != active*50 || len(s.npcDecisions) != active*500 {
				t.Fatal("bad active set", len(ss.sim.timers), len(s.npcDecisions))
			}
			heap := func() uint64 { runtime.GC(); var m runtime.MemStats; runtime.ReadMemStats(&m); return m.HeapAlloc }
			before := heap()
			start := time.Now()
			cpu, _ := npcProcessUsage()
			dequeued := 0
			for r := s.npcDecisions.first(); r != nil && !r.deadline().After(now.Add(7500*time.Millisecond)); r = s.npcDecisions.first() {
				s.executeNPCDecision(r, r.deadline(), r.deadline())
				dequeued++
			}
			queue := len(s.npcEvents) + len(s.npcDecisions)
			if queue != active*500 || dequeued != active*500 {
				t.Fatal("wrong work", queue, dequeued)
			}
			at := now.Add(7500 * time.Millisecond)
			for {
				err := s.settleNPCEvents(at)
				if err == errNPCBacklog {
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				break
			}
			if err := s.processEffectClocks(at, false); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			var searches, decisions, events uint64
			for _, sc := range ss.Scenes {
				w := sc.npcWork
				if ss.sceneMode(sc.ID) == frozenTime && w.Events+w.Searches+w.Decisions > 0 {
					t.Fatal("frozen scene ran")
				}
				searches += w.Searches
				decisions += w.Decisions
				events += w.Events
			}
			if int(decisions) != active*500 {
				t.Fatal("wrong number of decisions", decisions)
			}
			for i := 0; i < count; i++ {
				want := int64(30)
				if i < active {
					want = 25
				}
				for j := 0; j < 50; j++ {
					c := ss.CharacterInstances[fmt.Sprintf("npc%d_%d", i, j)]
					if got := c.ResourceCurrent["hp"].Integer(); got != want {
						t.Fatal("wrong active timer", c.ID, got, want)
					}
				}
			}
			ss.Simulation.Activity = "gm"
			s.refreshSimulation(ss, at)
			s.flushNPCProjections(at)
			after := heap()
			for range 100 {
				if active > 0 {
					ss.Simulation.Activity = "always"
				}
				s.refreshSimulation(ss, at)
				if n := len(s.npcEvents) + len(s.npcDecisions); n != queue {
					t.Fatalf("queue %d want %d", n, queue)
				}
				at = at.Add(7500 * time.Millisecond)
				for r := s.npcDecisions.first(); r != nil && !r.deadline().After(at); r = s.npcDecisions.first() {
					s.executeNPCDecision(r, r.deadline(), r.deadline())
				}
				ss.Simulation.Activity = "gm"
				s.refreshSimulation(ss, at)
				s.flushNPCProjections(at)
				if _, ok := s.nextNPCEvent(); ok || needsSimulation(ss) {
					t.Fatal("idle scheduler awakened")
				}
			}
			end, rss := npcProcessUsage()
			final := heap()
			t.Logf("dequeued=%d events=%d decisions=%d searches=%d initial_live_effects=%d queue=%d->0 CPU(including 100 resume cycles)=%.1fms first_start=%v RSS=%.1fMiB heap(initial/paused/100 cycles)=%.2f/%.2f/%.2fMiB", dequeued, events, decisions, searches, active*50, queue, (end-cpu)*1000, elapsed, float64(rss)/(1<<20), float64(before)/(1<<20), float64(after)/(1<<20), float64(final)/(1<<20))
			runtime.KeepAlive(s)
		})
	}
}
func simulationCrowd(ss *Session, token Token, i int) *Scene {
	sc := newScene(fmt.Sprintf("town%d", i), "Town")
	ss.Scenes[sc.ID] = sc
	f := firstFloorID(sc)
	sc.MapTools.Calibration.MetersPerUnit = .1
	b := &npcBehavior{Actors: map[string]npcActor{}, Zones: map[string]npcZone{"square": npcTestZone("square", f, 1000)}}
	sc.NPCBehavior = b
	cfg := defaultNPCSettings()
	cfg.Visit, cfg.Wait, cfg.Wander = 1, 0, 0
	for j := 0; j < 500; j++ {
		tok := token
		tok.ID = fmt.Sprint(j)
		tok.FloorID = f
		tok.OwnerIDs = nil
		tok.X = float64(j)
		sc.Tokens[tok.ID] = tok
		b.Actors[tok.ID] = npcActor{Character: tok.CharacterInstanceID, Enabled: true, Settings: cfg}
	}
	sc.rebuildRuntime()
	return sc
}

func TestSimulationColdCampaigns(t *testing.T) {
	s := testServer(t, t.TempDir())
	for i := 0; i < 100; i++ {
		ss, base, _ := movementFixture(t)
		ss.ID = fmt.Sprintf("cold%d", i)
		ss.Scenes = map[string]*Scene{}
		sc := simulationCrowd(ss, base.Tokens["a"], 0)
		rebuildCharacterReferences(ss)
		s.sessions[ss.ID] = ss
		p := simulationPeer(s, ss, sc, &Member{ID: "gm", GM: true})
		now := time.Now()
		s.startSimulation(ss, now)
		if len(s.npcDecisions) != 500 {
			t.Fatal("missing scheduled decisions")
		}
		delete(s.peers, p)
		s.refreshSimulation(ss, now)
		if _, ok := s.nextNPCEvent(); ok || needsSimulation(ss) {
			t.Fatal("other campaign woken")
		}
	}
	h := startTestActors(t, s)
	if len(h.actors()) != 0 || len(h.slots) != 100 {
		t.Fatal("campaigns did not sleep")
	}
	for _, ss := range s.sessions {
		if len(ss.Scenes) != 0 || len(ss.CharacterInstances) != 0 {
			t.Fatal("heavy data retained")
		}
	}
	t.Log("100 x 500 NPC after disconnect, zero live actors")
}

func TestSimulationActorSleepAndWake(t *testing.T) {
	s := testServer(t, t.TempDir())
	ss, sc, _ := movementFixture(t)
	npc := sc.Tokens["a"]
	npc.OwnerIDs = nil
	sc.Tokens[npc.ID] = npc
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {Character: npc.CharacterInstanceID, Enabled: true, Settings: defaultNPCSettings()}}}
	s.sessions[ss.ID] = ss
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, s)
	if len(h.actors()) != 0 {
		t.Fatal("NPC woke an empty campaign")
	}
	a, err := h.acquire(ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.release()
	var slept, captured, released bool
	gm := &Member{ID: "gm", GM: true}
	at := time.Now()
	a.local.owned(func() {
		local := a.local
		current := local.sessions[ss.ID]
		scene := current.Scenes[sc.ID]
		p := simulationPeer(local, current, scene, gm)
		local.refreshSimulation(current, at)
		local.scheduleNPCDecision(current, scene, npc.ID, at.Add(8*time.Second), "")
		release := local.checkpointWaiting(at.Add(time.Second))
		captured = scene.SavedDecisions[npc.ID].RemainingMS == 7000
		release()
		released = scene.SavedDecisions == nil && scene.npcPending[npc.ID] != nil
		delete(local.peers, p)
		local.refreshSimulation(current, at.Add(3*time.Second))
		slept = a.trySleep(at.Add(2 * actorIdle))
	})
	if !slept {
		t.Fatal("default campaign retained a scheduler")
	}
	if !captured || !released {
		t.Fatal("snapshot left stale decisions or disturbed the live queue")
	}
	a.stopOnce.Do(func() { close(a.halt) })
	<-a.done
	fresh, err := h.acquire(ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.release()
	var remaining time.Duration
	var elapsed int64
	fresh.local.owned(func() {
		local := fresh.local
		current := local.sessions[ss.ID]
		scene := current.Scenes[sc.ID]
		at = at.Add(7 * 24 * time.Hour)
		p := simulationPeer(local, current, scene, gm)
		local.refreshSimulation(current, at)
		elapsed = scene.gameMS(at)
		if next, ok := local.nextNPCEvent(); ok {
			remaining = next.Sub(at)
		}
		delete(local.peers, p)
		local.refreshSimulation(current, at)
	})
	if elapsed != 3000 || remaining != 5*time.Second || fresh == a {
		t.Fatal("decision or game time lost during unload", elapsed, remaining)
	}
}

func TestSimulationWaitingAndManualNPC(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	ss.Simulation.Activity = "always"
	sc.Background = true
	sc.NPCBehavior = &npcBehavior{Paused: true, Actors: map[string]npcActor{npc.ID: {Enabled: true, Character: npc.CharacterInstanceID, Settings: defaultNPCSettings()}}}
	at := time.Now()
	s.startSimulation(ss, at)
	due := ss.gameNow(sc.ID, at).Add(actionStepLifetime)
	sc.Background = false
	s.refreshSimulation(ss, at.Add(time.Minute))
	wake := at.Add(7 * 24 * time.Hour)
	sc.Background = true
	s.refreshSimulation(ss, wake)
	if _, ok := s.nextNPCEvent(); ok || !sc.NPCBehavior.Paused || due.Sub(ss.gameNow(sc.ID, wake)) != actionStepLifetime-time.Minute {
		t.Fatal("manual pause lost or deadline advanced")
	}
}

func TestSimulationNPCBoundaryDuringCombat(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	delete(city.Tokens, "alias")
	city.rebuildRuntime()
	rebuildCharacterReferences(ss)
	ss.Simulation = simulationSettings{Activity: "always", Scope: "all"}
	ss.CombatSceneID = sc.ID
	sc.Initiative = maptools.InitiativeState{Active: "a", Round: 1, RoundSeconds: 6, RoundSpanMS: 6000, Entries: []maptools.InitiativeEntry{{TokenID: "a", Score: 20}}}
	ss.battle = newCombatHistory(sc.ID)
	ss.battle.Open = "reaction"
	ss.battle.Entrance = true
	at := time.Now()
	simulationPoison(ss, "hero")
	simulationPoison(ss, "other")
	b := &effectClockBatch{ss: ss, clockTime: at}
	floor := firstFloorID(city)
	req := &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: floor, Center: geom.ScenePoint{X: 30}, RadiusMeters: .4, DurationMS: 24000, Color: "#e2a36e", Visible: true}
	if err := b.createManualArea(city, req, floor, at); err != nil {
		t.Fatal(err)
	}
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	if why := ss.combatIssue(Command{Type: "final", SceneID: city.ID}); why != "" {
		t.Fatal(why)
	}
	if err := s.assignNPC(ss, city, "t", npcDestination{Point: geom.ScenePoint{X: 5}, Speed: 2}, nil, at); err != nil {
		t.Fatal(err)
	}
	if err := s.advanceNPCEvents(at.Add(11 * time.Second)); err != nil {
		t.Fatal(err)
	}
	simulationTick(t, s, at.Add(11*time.Second))
	if err := s.advanceNPCEvents(at.Add(12 * time.Second)); err != nil {
		t.Fatal(err)
	}
	simulationTick(t, s, at.Add(12*time.Second))
	if city.tokenAt("t", at.Add(12*time.Second)).X >= 30 || city.npcWork.Events < 2 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 17 || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 30 || ss.CharacterInstances["hero"].TimedEffects[0].RemainingMS != 18000 {
		t.Fatal("wrong clocks during crossing", city.Tokens["t"].X, city.npcWork.Events, ss.CharacterInstances["other"].ResourceCurrent, ss.CharacterInstances["hero"].ResourceCurrent)
	}
}

func TestSimulationRosterChangeAndDueAura(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	city := simulationCopy(ss, sc)
	ss.Simulation = simulationSettings{Activity: "always", Scope: "all"}
	at := time.Now()
	ss.CharacterInstances["hero"] = WithResourceCurrent(ss.CharacterInstances["hero"], "hp", defs.IntegerStatValue(30))
	testAura(t, &effectClockBatch{ss: ss, clockTime: at}, city, "t", 6, auraRule{Trigger: "inside", Targets: "all", IntervalMS: 2000})
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	sc.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "t", Score: 20}}, RoundSeconds: 6}
	p := &peer{member: m, sceneID: sc.ID}
	issue := func(op string) {
		t.Helper()
		cmd := Command{Type: "initiativeUpdate", SceneID: sc.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: op, TokenID: "a"}, at: at}
		if _, err := s.beforeNPCCommand(ss, p, cmd, at); err != nil {
			t.Fatal(err)
		}
		b := &effectClockBatch{ss: ss, clockTime: at}
		next, err := b.initiative(sc, cmd.InitiativeCommand, at)
		if err != nil {
			t.Fatal(err)
		}
		sc.Initiative = next
		b.publish(s, at)
		s.syncBattleClocks(ss, at)
	}
	issue("start")
	at = at.Add(2 * time.Second)
	issue("add")
	if ss.characterMode("hero") != turnTime || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 27 {
		t.Fatal("pre-combat hit lost")
	}
	at = at.Add(4 * time.Second)
	issue("remove")
	simulationTick(t, s, at.Add(time.Millisecond))
	if ss.characterMode("hero") != realTime || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 27 {
		t.Fatal("blocked hits replayed after removal")
	}
	simulationTick(t, s, at.Add(2*time.Second))
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 24 {
		t.Fatal("area did not resume")
	}
}

func TestSimulationDeferredPathCancellation(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	ss.Simulation = simulationSettings{Activity: "always"}
	at := time.Now()
	sc.NPCOrders = map[string]npcOrder{npc.ID: newNPCOrder(npc, npcDestination{Point: geom.ScenePoint{X: 40}, Speed: 2}, nil)}
	a := &campaignActor{local: s, id: ss.ID}
	s.actor = a
	defer func() { s.actor = nil }()
	s.startSimulation(ss, at)
	for range 100 {
		sc.Background = true
		s.refreshSimulation(ss, at)
		s.refreshSimulation(ss, at)
		if a.paths.Len() != 1 || sc.npcWork.Searches != 0 {
			t.Fatal("eager or duplicate rebuild")
		}
		sc.Background = false
		s.refreshSimulation(ss, at)
		if a.paths.Len() != 0 || len(s.npcDecisions)+len(s.npcEvents) != 0 {
			t.Fatal("frozen route retained work")
		}
	}
	sc.Background = true
	s.refreshSimulation(ss, at)
	a.rebuildPaths()
	if a.paths.Len() != 0 || len(s.npcEvents) != 1 {
		t.Fatal("lost route")
	}
	sc.Background = false
	s.refreshSimulation(ss, time.Now())
}

func simulationCommandFixture(t *testing.T, root string) (*Server, *Session, *Scene, *peer, time.Time) {
	t.Helper()
	ss, player, sc := spatialFixture(t)
	s := testServer(t, root)
	s.sessions[ss.ID] = ss
	ss.Name, ss.Invite, ss.LibraryRevision = "Campaign", "invite", 1
	player.Name, player.Secret, player.Role = "Player", "secret", "player"
	gm := &Member{ID: "gm", GM: true, Name: "GM", Secret: "gmkey", Role: "gm"}
	ss.Members[gm.ID] = gm
	ss.Keys = map[string]string{player.Secret: player.ID, gm.Secret: gm.ID}
	for id, tok := range sc.Tokens {
		tok.LayerID = layerIDByKind(sc, tok.FloorID, layerKindTokens)
		sc.Tokens[id] = tok
	}
	at := time.Now().Add(-6 * time.Second)
	ss.Simulation = simulationSettings{Activity: "always", Scope: "all"}
	c := ss.CharacterInstances["hero"]
	c.Persistent = true
	ss.CharacterInstances[c.ID] = c
	simulationPoison(ss, c.ID)
	ss.rebuildTimedRecipients(at)
	s.startSimulation(ss, at)
	p := &peer{session: ss.ID, member: gm, sceneID: sc.ID, floorID: firstFloorID(sc), out: make(chan any, 64)}
	return s, ss, sc, p, at
}

func TestSimulationCommandFreezeAtomic(t *testing.T) {
	root := t.TempDir()
	s, ss, sc, gm, at := simulationCommandFixture(t, root)
	simulationBlind(t, ss, sc, at, false)
	ss.rebuildTimedRecipients(at)
	ss.areaModifiersDirty = false
	gm.sceneID = ""
	s.peers[gm] = true
	defer clear(s.peers)
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	store := &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
	s.store = store
	cmd := Command{Type: "simulationSet", Simulation: &simulationSettings{Activity: "always", Scope: "visited"}, Client: "freeze", Seq: 1, at: at.Add(3 * time.Second)}
	s.command(ss, gm, cmd)
	if ss.Simulation.Scope != "all" || ss.sceneMode(sc.ID) != realTime || ss.Receipts["gm:freeze"].Seq != 0 || ss.CharacterInstances["hero"].TimedEffects[0].RemainingMS != 18000 || sc.Areas[0].RemainingMS != 18000 {
		t.Fatal("failed commit leaked a clock or new mode")
	}
	store.fail, store.calls = false, 0
	s.command(ss, gm, cmd)
	if store.calls != 1 || ss.sceneMode(sc.ID) != frozenTime {
		t.Fatal("mode and clocks need a single commit", store.calls, ss.Receipts["gm:freeze"])
	}
	s.command(ss, gm, cmd)
	// Open the database before shutdown can checkpoint or repair the result.
	fresh, err := openTestServer(t, root)
	if err != nil {
		t.Fatal(err)
	}
	disk := fresh.sessions[ss.ID]
	if disk.Simulation.Scope != "visited" || disk.Receipts["gm:freeze"].Seq != 1 || disk.CharacterInstances["hero"].TimedEffects[0].RemainingMS != 15000 || disk.Scenes[sc.ID].Areas[0].RemainingMS != 15000 {
		t.Fatal("durable mode and clocks disagree")
	}
}

func TestSimulationRosterUndoRedoElapsed(t *testing.T) {
	root := t.TempDir()
	s, ss, sc, gm, at := simulationCommandFixture(t, root)
	simulationCopy(ss, sc)
	s.refreshSimulation(ss, at)
	sc.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "t", Score: 20}}, RoundSeconds: 6}
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	for i, op := range []string{"start", "add"} {
		s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "turn", Seq: uint64(i + 1), at: at.Add(time.Duration(i) * 3 * time.Second), InitiativeCommand: &maptools.InitiativeCommand{Operation: op, TokenID: "a"}})
		if r := ss.Receipts["gm:turn"]; r.Error != "" || r.Seq != uint64(i+1) {
			t.Fatal(r)
		}
	}
	for i, tc := range []struct {
		redo                    bool
		seconds, left, progress int64
	}{{false, 3, 15000, 3000}, {true, 4, 14000, 0}, {false, 4, 14000, 4000}} {
		cmd := combatTestRequest(t, ss, tc.redo, "history", uint64(i+1))
		cmd.at = at.Add(time.Duration(tc.seconds) * time.Second)
		if tc.redo {
			store := &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
			s.store = store
			s.command(ss, gm, cmd)
			e := ss.CharacterInstances["hero"].TimedEffects[0]
			if ss.Receipts["gm:history"].Seq != 1 || ss.inBattle("hero") || e.RemainingMS != 15000 || e.ProgressMS != 3000 {
				t.Fatal("failed redo changed time or history", e)
			}
			store.fail = false
		}
		s.command(ss, gm, cmd)
		e := ss.CharacterInstances["hero"].TimedEffects[0]
		if r := ss.Receipts["gm:history"]; r.Error != "" || e.RemainingMS != tc.left || e.ProgressMS != tc.progress || ss.inBattle("hero") != tc.redo {
			t.Fatal(i, r, e, ss.characterMode("hero"))
		}
		if tc.redo {
			fresh, err := openTestServer(t, root)
			if err != nil {
				t.Fatal(err)
			}
			s, ss = fresh, fresh.sessions[ss.ID]
			gm.member = ss.Members["gm"]
			s.startSimulation(ss, cmd.at)
		}
	}
	simulationTick(t, s, at.Add(6*time.Second))
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 25 {
		t.Fatal("replay erased elapsed time")
	}
}

func TestSimulationDeleteAndRestore(t *testing.T) {
	for _, tc := range []struct{ shared, area bool }{{false, false}, {false, true}, {true, true}} {
		root := t.TempDir()
		s, ss, sc, gm, at := simulationCommandFixture(t, root)
		if tc.shared {
			simulationCopy(ss, sc)
			s.refreshSimulation(ss, at)
			if ids := ss.sceneTokensForCharacter("hero", sc.ID, nil); len(ids) != 1 || ids[0] != "a" {
				t.Fatal("missing shared character projection", ids)
			}
		}
		aid := ""
		if tc.area {
			aid = simulationBlind(t, ss, sc, at, false)
			ss.rebuildTimedRecipients(at)
		}
		s.dirty = true
		if err := s.save(); err != nil {
			t.Fatal(err)
		}
		s.command(ss, gm, Command{Type: "delete", Token: Token{ID: "a", FloorID: firstFloorID(sc)}, SceneID: sc.ID, Client: "del", Seq: 1, at: at.Add(3 * time.Second)})
		fresh, err := openTestServer(t, root)
		if err != nil {
			t.Fatal(err)
		}
		disk := fresh.sessions[ss.ID]
		fresh.startSimulation(disk, at.Add(3*time.Second))
		for _, current := range []*Session{ss, disk} {
			if current.Scenes[sc.ID].Tokens["a"].ID != "" || len(current.CharacterInstances["hero"].TimedEffects) != 1 || current.sim.holders[aid]["hero"] || current.sim.timers["hero"] != tc.shared || len(current.sceneTokensForCharacter("hero", sc.ID, nil)) != 0 {
				t.Fatal("stale placement or modifier", tc, current.Receipts["gm:del"])
			}
		}
		undo, _, v := ss.editTops(sc.ID, gm.member.ID)
		if undo == nil {
			t.Fatal("missing delete")
		}
		s.command(ss, gm, Command{Type: "editorUndo", Editor: &editorRequest{ID: undo.ID, Version: v}, SceneID: sc.ID, Client: "undo", Seq: 1, at: at.Add(3 * time.Second)})
		if ss.Scenes[sc.ID].Tokens["a"].ID == "" || ss.sim.holders[aid]["hero"] != tc.area || !ss.sim.timers["hero"] || len(ss.sceneTokensForCharacter("hero", sc.ID, nil)) != 1 {
			t.Fatal("failed to restore placement", tc, ss.Receipts["gm:undo"])
		}
		simulationTick(t, s, at.Add(6*time.Second))
		if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 25 {
			t.Fatal("delete/undo reset time", tc)
		}
	}
}

func TestSimulationRetryContactAndIndependentSheet(t *testing.T) {
	ss, sc, player := maneuverFixture(t, false)
	ss.battle = newCombatHistory("")
	sc.Areas[0].Aura.Outside = "start_combat"
	root := t.TempDir()
	s := testServer(t, root)
	s.sessions[ss.ID] = ss
	at := time.Now().Add(-8 * time.Second)
	ss.Simulation = simulationSettings{Activity: "always", Scope: "all"}
	s.startSimulation(ss, at)
	s.npcRandom = func() float64 { return .5 }
	source := sc.Tokens["source"]
	ids := []string{source.ID}
	well := npcTestZone("well", source.FloorID, -20)
	npcTestEdit(t, s, ss, sc, at, npcEdit{Operation: "zone", Zone: &well})
	npcTestEdit(t, s, ss, sc, at, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"speed":10,"assigned":true,"places":["well"],"wander":0,"wait":0}`)})
	npcTestEdit(t, s, ss, sc, at, npcEdit{Operation: "enable", IDs: ids})
	start := sc.npcPending[source.ID].deadline()
	if err := setWriteFailure(root, true); err != nil {
		t.Fatal(err)
	}
	if err := s.advanceNPCEvents(start.Add(4100 * time.Millisecond)); err == nil || ss.boundaryError() == nil || len(s.npcEvents) != 1 || ss.CombatSceneID != "" {
		t.Fatal("failed contact lost its event", err)
	}
	if err := s.flushLocked(); err == nil || len(s.npcEvents) != 1 {
		t.Fatal("repeated failure duplicated or dropped event")
	}
	if err := setWriteFailure(root, false); err != nil {
		t.Fatal(err)
	}
	if err := s.flushLocked(); err != nil {
		t.Fatal(err)
	}
	if s.storageDegraded || sc.Maneuver == nil || ss.battle.Open != sc.Maneuver.ID || len(s.npcEvents) != 0 {
		t.Fatal("contact not recovered")
	}
	fresh, err := openTestServer(t, root)
	if err != nil {
		t.Fatal(err)
	}
	ss = fresh.sessions[ss.ID]
	sc = ss.Scenes[sc.ID]
	if sc.Maneuver == nil || ss.battle.Open != sc.Maneuver.ID {
		t.Fatal("missing durable reaction")
	}
	city := simulationCopy(ss, sc)
	delete(city.Tokens, "source")
	third := cloneCharacterInstance(ss.CharacterInstances["runner"])
	third.ID = "third"
	ss.CharacterInstances[third.ID] = third
	tok := city.Tokens["a"]
	tok.CharacterInstanceID = third.ID
	city.Tokens[tok.ID] = tok
	tok.ID, tok.CharacterInstanceID = "alias", "runner"
	city.Tokens[tok.ID] = tok
	city.rebuildRuntime()
	rebuildCharacterReferences(ss)
	ss.Simulation.Scope, city.Background = "visited", true
	now := time.Now()
	fresh.startSimulation(ss, now)
	p := simulationPeer(fresh, ss, city, ss.Members[player.ID])
	defer clear(fresh.peers)
	for i, cid := range []string{"third", "runner", "third"} {
		if i == 2 {
			sc.Background = true
			fresh.refreshSimulation(ss, now)
		}
		value := defs.IntegerStatValue(int64(100 + i))
		fresh.command(ss, p, Command{Type: "characterResourceCurrentSet", wireBytes: 100, BattleContext: ss.combatContext(), CharacterID: cid, StatID: "movement", StatValue: &value, SceneID: city.ID, Client: "res", Seq: uint64(i + 1), at: now})
		r := ss.Receipts[player.ID+":res"]
		if r.Seq != uint64(i+1) || (r.Error == "") != (cid == "third") || cid == "third" && ss.CharacterInstances[cid].ResourceCurrent["movement"] != value || ss.battle.Open != sc.Maneuver.ID {
			t.Fatal(i, r)
		}
	}
}
