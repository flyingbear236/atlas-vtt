package server

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func npcTestEdit(t *testing.T, s *Server, ss *Session, scene *Scene, at time.Time, edit npcEdit) {
	t.Helper()
	if err := s.settleNPCEvents(at); err != nil {
		t.Fatal(err)
	}
	b, reset, err := scene.editNPCs(ss, &edit)
	if err != nil {
		t.Fatal(err)
	}
	if edit.Operation == "pauseScene" || edit.Operation == "editScene" {
		s.checkpointSceneNPCs(scene, at)
	}
	for id := range reset {
		if r := scene.npcRoutes[id]; r != nil {
			s.checkpointNPC(r, at, false)
		}
		delete(scene.NPCOrders, id)
	}
	scene.NPCBehavior = b
	scene.bumpNPCRevision()
	s.commitNPCEdit(ss, scene, &edit, reset, at)
}
func npcTestZone(id, floor string, x float64) npcZone {
	return npcZone{ID: id, Floor: floor, Name: id, Weight: 5, StayMin: 4, StayMax: 4, Activity: "stay", Bounds: SceneRegion{Left: x - 1, Right: x + 1, Top: -1, Bottom: 1}}
}

func TestNPCTripSpeedTenthsAndLegacySettings(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	p := defaultNPCSettings()
	p.SpeedMin, p.SpeedMax = 0, 0
	if s.npcTripSpeed(p) != p.Speed {
		t.Fatal("old settings changed speed")
	}
	sc.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{npc.ID: {Character: npc.CharacterInstanceID, Settings: p}}}
	edit := npcEdit{Operation: "settings", IDs: []string{npc.ID}}
	for _, invalid := range []string{`{"speedMax":4.1}`, `{"speedMin":0.9}`, `{"speedMax":1.01}`, `{"speedMin":2,"speedMax":1}`, `{"panicRadius":-1}`} {
		edit.Settings = json.RawMessage(invalid)
		if _, _, err := sc.editNPCs(ss, &edit); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
	edit.Settings = json.RawMessage(`{"speedMax":4,"panicRadius":30}`)
	b, _, err := sc.editNPCs(ss, &edit)
	if err != nil {
		t.Fatal(err)
	}
	p = b.Actors[npc.ID].Settings
	for i := range 31 {
		s.npcRandom = func() float64 { return (float64(i) + .5) / 31 }
		if got := s.npcTripSpeed(p); math.Abs(got-float64(10+i)*4) > 1e-8 {
			t.Fatalf("draw %d speed %v", i, got)
		}
	}
	p.SpeedMin, p.SpeedMax = 2.5, 2.5
	p.Visit, p.Wander, p.Wait = 0, 1, 0
	order, _, reason := s.chooseNPC(ss, sc, npc, p, npcDanger{})
	if reason != "" || order.Goal.Speed != 100 {
		t.Fatalf("trip speed missing: %+v %s", order, reason)
	}
	sc.NPCOrders = map[string]npcOrder{npc.ID: order}
	sc.NPCBehavior.SpeedScale = 2
	s.installNPCOrder(ss, sc, npc.ID, time.Now())
	if route := sc.npcRoutes[npc.ID]; route == nil || route.step.speed != 200 {
		t.Fatal("restored trip lost speed or applied the multiplier twice")
	}
}

func TestNPCGroupStartAndPlaceRotation(t *testing.T) {
	s, ss, scene, first := npcTestScene(t)
	writes := s.writes
	now := time.Now()
	ids := []string{first.ID}
	for i := 1; i < 100; i++ {
		token := first
		token.ID = fmt.Sprintf("npc-%03d", i)
		actor := cloneCharacterInstance(ss.CharacterInstances[first.CharacterInstanceID])
		actor.ID = token.ID
		ss.CharacterInstances[actor.ID] = actor
		token.CharacterInstanceID = actor.ID
		token.X = float64(i * 50)
		scene.Tokens[token.ID] = token
		ids = append(ids, token.ID)
	}
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	// A deterministic sequence spaces the temporary places across the group.
	count := 0
	s.npcRandom = func() float64 { count++; return float64((count*17)%101) / 101 }
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	if len(s.npcEvents)+len(s.npcDecisions) != 101 || len(scene.npcRoutes) != 0 || scene.npcWork.Searches != 0 || len(scene.npcPlaces[first.FloorID].zones) != 5 {
		t.Fatal("eager search, missing places or unbounded queue")
	}
	rotation := scene.npcPending[""].deadline()
	if rotation.Before(now.Add(30*time.Second)) || rotation.After(now.Add(time.Minute)) {
		t.Fatal("rotation deadline")
	}
	if err := s.settleNPCEvents(now.Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if scene.npcWork.Searches != 0 || len(s.npcEvents) != 0 || len(s.npcDecisions) != 101 {
		t.Fatal("a command boundary ran background route searches")
	}
	if err := s.advanceNPCEvents(now.Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if len(scene.npcRoutes) != 6 {
		t.Fatalf("expected 6 staggered starts, got %d", len(scene.npcRoutes))
	}
	at := now.Add(1500 * time.Millisecond)
	if err := s.advanceNPCEvents(at); err != nil {
		t.Fatal(err)
	}
	if len(scene.npcRoutes) != 100 || len(s.npcEvents)+len(s.npcDecisions) != 101 || scene.npcWork.Decisions != 100 {
		t.Fatalf("wrong start work %+v", scene.npcWork)
	}
	route := scene.npcRoutes[first.ID]
	version := route.version
	for i, name := range []string{"Таверна", "Колодец"} {
		z := npcTestZone(name, first.FloorID, float64((i+1)*20))
		npcTestEdit(t, s, ss, scene, at, npcEdit{Operation: "zone", Zone: &z})
	}
	s.updateNPCPlaces(ss, scene, at, true)
	if scene.npcRoutes[first.ID] != route || route.version != version || scene.npcWork.Decisions != 100 || len(scene.Areas) != 0 {
		t.Fatal("place edit reset ongoing routes or installed an effect")
	}
	if len(scene.npcChoices(first, scene.npcActor(first.ID).Settings, nil)) != 7 {
		t.Fatal("places not available to the next decision")
	}
	if s.writes != writes {
		t.Fatal("decisions persisted a scene per route")
	}
}

func TestNPCWeightedVisitAndBoundedTerritory(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	now := time.Now()
	ids := []string{npc.ID}
	inn := npcTestZone("inn", npc.FloorID, 40)
	inn.Groups = []string{"Дозор"}
	inn.Activity = "wander"
	well := npcTestZone("well", npc.FloorID, 12)
	well.Weight = 1
	limit := npcTestZone("limit", npc.FloorID, 0)
	limit.Bounds = SceneRegion{Left: -2, Right: 45, Top: -2, Bottom: 2}
	limit.Weight = 0
	for _, z := range []npcZone{inn, well, limit} {
		npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "zone", Zone: &z})
	}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"group":"Дозор","speed":2,"territory":"limit","assigned":true,"places":["inn","well"],"wander":0,"wait":0,"gaze":"fixed","angle":90}`)})
	p := scene.npcActor(npc.ID).Settings
	sequence := []float64{0, .7, .5, .5, .5, .8, .5}
	s.npcRandom = func() float64 { v := sequence[0]; sequence = sequence[1:]; return v }
	order, path, reason := s.chooseNPC(ss, scene, npc, p, npcDanger{})
	if reason != "" || order.Zone != "inn" || len(path) != 1 || order.Next == nil || *order.Next.Heading != 90 || !npcContains(inn.Bounds, order.Next.Point) {
		t.Fatalf("unexpected choice %+v %v", order, reason)
	}
	p.Group = "Другие"
	if zones := scene.npcChoices(npc, p, &limit.Bounds); len(zones) != 1 || zones[0].ID != "well" {
		t.Fatal("group restriction ignored")
	}
	scene.ObstacleSettings.Collisions = true
	installVisionBarriers(scene, false)
	if path, err := scene.findNPCPath(ss, npc.FloorID, auraPoint(npc), order.Goal.Point); err != nil || len(path) < 2 {
		t.Fatal("expected an unrestricted detour", err)
	}
	if _, err := scene.findNPCPathWithin(ss, npc.FloorID, auraPoint(npc), order.Goal.Point, &limit.Bounds); err == nil {
		t.Fatal("detour left hard territory")
	}
	if _, _, err := scene.editNPCs(ss, &npcEdit{Operation: "deleteZone", ZoneID: "limit"}); err == nil {
		t.Fatal("deleted an active hard boundary")
	}
	s.npcRandom = func() float64 { return .5 }
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"places":["inn"]}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	before := scene.npcWork.Searches
	if err := s.advanceNPCEvents(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(s.npcEvents)+len(s.npcDecisions) != 1 || scene.npcPending[npc.ID] == nil || scene.npcWork.Searches-before != 3 || scene.npcStatus(ss, npc.ID).Stop == "" {
		t.Fatal("unreachable goal did not back off")
	}
	// Repeated failures spread out but a door opening must wake this NPC.
	var at time.Time
	for _, delay := range []time.Duration{15 * time.Second, 30 * time.Second, 30 * time.Second} {
		at = scene.npcPending[npc.ID].deadline()
		if err := s.advanceNPCEvents(at); err != nil {
			t.Fatal(err)
		}
		if pending := scene.npcPending[npc.ID]; pending == nil || pending.deadline().Sub(at) != delay {
			t.Fatalf("unexpected retry, want delay %v", delay)
		}
	}
	installVisionBarriers(scene, true)
	s.syncNPCBehavior(ss, scene, at)
	if err := s.advanceNPCEvents(at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if scene.npcPending[npc.ID] != nil || scene.npcRoutes[npc.ID] == nil {
		t.Fatal("NPC still backing off after door opened")
	}
}

func TestNPCMovementRegistryLifetime(t *testing.T) {
	_, ss, _, _ := npcTestScene(t)
	registry := func() *movementRuleCache {
		t.Helper()
		if _, err := ss.movementRegistry(); err != nil {
			t.Fatal(err)
		}
		return ss.movementRules
	}
	initial := registry()
	ss.CharacterRevision++
	if registry() != initial {
		t.Fatal("character update rebuilt unchanged definitions")
	}
	old := ss.Ruleset
	ss.Ruleset = cloneRulesetSnapshot(old)
	draft := registry()
	if draft == initial {
		t.Fatal("reused definitions across a draft replacement")
	}
	ss.Ruleset = old
	restored := registry()
	if restored == draft {
		t.Fatal("kept rolled-back definitions")
	}
	ss.RegistryRevision++
	if registry() == restored {
		t.Fatal("revision change retained stale definitions")
	}
}

func TestNPCSmallTerritoryExhaustsFiniteSeedBudget(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	now := time.Now()
	s.npcRandom = func() float64 { return .5 }
	z := npcTestZone("tiny", npc.FloorID, 0)
	z.Weight = 0
	ids := []string{npc.ID}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "zone", Zone: &z})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"territory":"tiny","wander":0,"wait":0}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	if err := s.advanceNPCEvents(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if scene.npcWork.SeedAttempts != 40 || scene.npcWork.Decisions != 1 || scene.npcWork.Retries != 1 || len(s.npcEvents)+len(s.npcDecisions) != 2 {
		t.Fatalf("unexpected work on tiny floor: %+v", scene.npcWork)
	}
	npcTestEdit(t, s, ss, scene, now.Add(time.Second), npcEdit{Operation: "disable", IDs: ids})
	if len(s.npcEvents)+len(s.npcDecisions) != 0 || len(scene.npcPlaces) != 0 {
		t.Fatal("disabled group retained rotation or retry")
	}
}

func TestNPCManualPauseSurvivesSceneEditCombatAndRecovery(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	now := time.Now()
	s.npcRandom = func() float64 { return .75 }
	second := npc
	second.ID = "b"
	scene.Tokens[second.ID] = second
	scene.rebuildRuntime()
	ids := []string{npc.ID, second.ID}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"visit":0,"wander":1,"wait":0,"speed":5}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: []string{second.ID}, Settings: json.RawMessage(`{"speed":7}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"group":"Стража"}`)})
	if scene.npcActor(npc.ID).Settings.Speed != 5 || scene.npcActor(second.ID).Settings.Speed != 7 {
		t.Fatal("bulk edit overwrote unrelated fields")
	}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	at := now.Add(time.Second)
	if err := s.advanceNPCEvents(at); err != nil {
		t.Fatal(err)
	}
	frozen := s.takeNPCControl(scene, npc.ID, at)
	if frozen.X <= 0 || !scene.npcActor(npc.ID).Manual {
		t.Fatal("takeover missed the executed prefix")
	}
	npcTestEdit(t, s, ss, scene, at, npcEdit{Operation: "enable", IDs: ids})
	if !scene.npcActor(npc.ID).Manual {
		t.Fatal("group enable cleared an individual pause")
	}
	for _, op := range []string{"pauseScene", "editScene"} {
		npcTestEdit(t, s, ss, scene, at, npcEdit{Operation: op, Value: true})
	}
	npcTestEdit(t, s, ss, scene, at, npcEdit{Operation: "pauseScene"})
	if len(s.npcEvents)+len(s.npcDecisions) != 0 || !strings.Contains(scene.npcStatus(ss, npc.ID).Stop, "Правка") {
		t.Fatal("editing pause lost")
	}
	wire, err := json.Marshal(scene)
	if err != nil {
		t.Fatal(err)
	}
	var saved Scene
	if err := json.Unmarshal(wire, &saved); err != nil {
		t.Fatal(err)
	}
	ss.Scenes[scene.ID] = &saved
	restored := &Server{sessions: map[string]*Session{ss.ID: ss}, npcRandom: s.npcRandom}
	restart := at.Add(time.Hour)
	restored.restoreNPCOrders(restart)
	if len(restored.npcEvents)+len(restored.npcDecisions) != 0 {
		t.Fatal("restored paused actor scheduled")
	}
	npcTestEdit(t, restored, ss, &saved, restart, npcEdit{Operation: "editScene"})
	if len(restored.npcEvents)+len(restored.npcDecisions) != 1 || saved.npcPending[npc.ID] != nil {
		t.Fatal("manual pause lost")
	}
	if err := restored.advanceNPCEvents(restart.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	restored.checkpointSceneNPCs(&saved, restart.Add(time.Second))
	ss.CombatSceneID = saved.ID
	restored.pauseSceneNPCs(&saved)
	second.X, second.Y = 112, 33
	saved.Tokens[second.ID] = second
	saved.rebuildRuntime()
	ss.CombatSceneID = ""
	stageNPCResume(&saved)
	restored.resumeSceneNPCs(&saved, restart.Add(2*time.Second))
	restored.syncNPCBehavior(ss, &saved, restart.Add(2*time.Second))
	if err := restored.advanceNPCEvents(restart.Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if saved.npcRoutes[npc.ID] != nil || saved.Tokens[npc.ID].X != frozen.X || saved.npcRoutes[second.ID].step.path.From.X != 112 {
		t.Fatal("resumed a stale pose or a manual actor")
	}
}

func TestNPCGMReceiptAndDelayedRelease(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	gm := &Member{ID: "gm", GM: true, Name: "GM", Role: "gm", Secret: "gm-key"}
	ss.Members[gm.ID] = gm
	ss.Keys[gm.Secret] = gm.ID
	p := &peer{member: gm, sceneID: scene.ID, session: ss.ID, floorID: npc.FloorID, out: make(chan any, 32)}
	cmd := Command{Type: "npcBehavior", SceneID: scene.ID, Client: "life", Seq: 1, NPCEdit: &npcEdit{Operation: "enable", IDs: []string{npc.ID}}}
	now := time.Now()
	cmd.at = now
	s.contentCommand(ss, p, cmd)
	pending := scene.npcPending[npc.ID]
	if pending == nil {
		t.Fatal("GM command not applied")
	}
	s.contentCommand(ss, p, cmd)
	if scene.npcPending[npc.ID] != pending {
		t.Fatal("duplicate receipt scheduled twice")
	}
	p.playerPreview = true
	cmd.Seq = 2
	cmd.NPCEdit = &npcEdit{Operation: "disable", IDs: []string{npc.ID}}
	s.contentCommand(ss, p, cmd)
	if !scene.npcActor(npc.ID).Enabled {
		t.Fatal("preview edited the scene")
	}
	if _, ok := s.snapshotSceneForPeer(ss, p).(map[string]any)["npcAdmin"]; ok {
		t.Fatal("preview received GM-only route or settings")
	}
	p.playerPreview = false
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: []string{npc.ID}, Settings: json.RawMessage(`{"resume":3,"visit":0,"wander":0,"wait":1}`)})
	scene.stageNPCManual(npc.ID, now, true)
	s.manualNPC(ss, scene, npc.ID, now)
	if err := s.advanceNPCEvents(now.Add(2 * time.Second)); err != nil || scene.npcRoutes[npc.ID] != nil {
		t.Fatal("resumed early", err)
	}
	if err := s.advanceNPCEvents(now.Add(3100 * time.Millisecond)); err != nil || scene.npcActor(npc.ID).Manual || scene.npcRoutes[npc.ID] == nil {
		t.Fatal("release did not resume", err)
	}
}

func TestNPCBehaviorAuraStartsCombatAtRealContact(t *testing.T) {
	ss, scene, player := maneuverFixture(t, false)
	ss.battle = newCombatHistory("") // previous encounter already ended
	scene.Areas[0].Aura.Outside = "start_combat"
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	s.rollService = NewRollService(rng)
	s.npcRandom = func() float64 { return .5 }
	now := time.Now()
	source := scene.Tokens["source"]
	ids := []string{source.ID}
	well := npcTestZone("well", source.FloorID, -20)
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "zone", Zone: &well})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"speed":10,"assigned":true,"places":["well"],"wander":0,"wait":0}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	start := scene.npcPending[source.ID].deadline()
	if err := s.advanceNPCEvents(start.Add(4100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	m := scene.Maneuver
	if m == nil || ss.CombatSceneID != scene.ID || math.Abs(scene.Tokens[source.ID].X-10) > 1e-6 || len(s.npcEvents)+len(s.npcDecisions) != 0 {
		t.Fatal("aura did not stop autonomous movement at contact")
	}
	file, err := s.campaignStore().Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range []*Session{ss, file.Sessions[ss.ID]} {
		h := current.battle
		if h == nil || h.Scene != scene.ID || !h.Entrance || h.Open != m.ID || h.Deadline.IsZero() {
			t.Fatalf("contact and encounter history were not committed together: %+v", h)
		}
	}
	viewer := &peer{member: player, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: source.FloorID, out: make(chan any, 32)}
	answer := Command{Type: "maneuverAnswer", Client: "life", Seq: 1, SceneID: scene.ID, ManeuverAnswer: &maneuverAnswer{ID: m.ID, Version: m.Version, Step: "roll"}}
	s.command(ss, viewer, answer)
	s.command(ss, viewer, answer)
	if rng.next != 1 || scene.Maneuver != nil || len(s.npcEvents)+len(s.npcDecisions) != 0 {
		t.Fatal("replayed roll or autonomy in combat")
	}
}

func TestNPCVisitSlitKeepsIndependentObserverMemory(t *testing.T) {
	ss, scene, member, eye, path := slitFixture(t)
	ss.CombatSceneID = ""
	now := time.Now()
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	s.npcRandom = func() float64 { return .5 }
	other := &Member{ID: "second", Name: "Second", Role: "player", Secret: "second-secret"}
	ss.Members[other.ID] = other
	second := eye.From
	second.ID, second.Y, second.OwnerIDs = "second-eye", 2, []string{other.ID}
	mover := path.From
	mover.Y = -.01
	scene.Tokens[mover.ID] = mover
	scene.Tokens[second.ID] = second
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	connect := func(m *Member, tok Token) *peer {
		p := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: tok.ID, floorID: tok.FloorID, out: make(chan any, 64),
			region: &SceneRegion{Left: -20, Top: -20, Right: 20, Bottom: 20}, visionTokens: map[string]Token{tok.ID: tok}}
		p.visionSent = visionForPeerAt(ss, scene, p, tok.FloorID, now)
		return p
	}
	a, b := connect(member, eye.From), connect(other, second)
	s.peers[a], s.peers[b] = true, true
	defer clear(s.peers)
	z := npcTestZone("slit", mover.FloorID, 10)
	z.Bounds.Top, z.Bounds.Bottom = .009, .011
	ids := []string{mover.ID}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "zone", Zone: &z})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"visit":1,"wait":0,"wander":0,"speed":0.006666666666666667,"assigned":true,"places":["slit"]}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	start := scene.npcPending[mover.ID].deadline()
	if err := s.advanceNPCEvents(start.Add(2600 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*peer{connect(member, eye.From), connect(other, second)} {
		projection := scene.projectMemory(ss, p, p.visionSent, nil, true, nil)
		found := false
		for _, c := range projection.Changes {
			if c.Target == mover.ID && c.Mark != nil {
				found = true
				if math.Abs(c.Mark.Y-.004) > 1e-6 {
					t.Fatalf("incorrect last pose %+v", c.Mark)
				}
			}
		}
		if found != (p.member == member) {
			t.Fatalf("memory for %s: %+v", p.member.ID, projection)
		}
	}
}

func TestNPCBehaviorAreaAndMovingAuraUseDifferentTargets(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	now := time.Now()
	s.npcRandom = func() float64 { return .5 }
	delete(scene.Tokens, "alias")
	ghost, player := scene.Tokens["t"], scene.Tokens["a"]
	ghost.X = 20
	other := player
	other.ID, other.CharacterInstanceID, other.OwnerIDs = "b", "b", nil
	ss.CharacterInstances[player.CharacterInstanceID] = WithResourceCurrent(ss.CharacterInstances[player.CharacterInstanceID], "hp", defs.IntegerStatValue(30))
	c := cloneCharacterInstance(ss.CharacterInstances[player.CharacterInstanceID])
	c.ID = other.CharacterInstanceID
	ss.CharacterInstances[c.ID] = c
	scene.Tokens[other.ID], scene.Tokens[ghost.ID] = other, ghost
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	batch := &effectClockBatch{ss: ss, clockTime: now}
	testAura(t, batch, scene, ghost.ID, 1, auraRule{Trigger: "enter"})
	health := func(tok Token) int64 {
		return ss.CharacterInstances[tok.CharacterInstanceID].ResourceCurrent["hp"].Integer()
	}
	before := health(player)
	z := npcTestZone("well", ghost.FloorID, -20)
	ids := []string{ghost.ID}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "zone", Zone: &z})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"speed":2,"assigned":true,"places":["well"],"wander":0,"wait":0}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	at := now.Add(6 * time.Second)
	if err := s.advanceNPCEvents(at); err != nil {
		t.Fatal(err)
	}
	if health(player) >= before || health(other) != before {
		t.Fatal("free aura targeted the wrong pair")
	}
	s.checkpointSceneNPCs(scene, at)
	batch = &effectClockBatch{ss: ss, clockTime: at}
	hp := health(player)
	if err := batch.createManualArea(scene, &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: ghost.FloorID, Center: geom.ScenePoint{}, RadiusMeters: 1, DurationMS: -1, Color: "#e2a36e", TickAt: "immediate"}, ghost.FloorID, at); err != nil {
		t.Fatal(err)
	}
	if health(other) >= before || health(player) >= hp {
		t.Fatal("static area ignored a target")
	}
}

func TestNPCInjuryPreservesTripAndBlockingStateSurvivesCombat(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	delete(scene.Tokens, "alias")
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	s.npcRandom = func() float64 { return .75 }
	now := time.Now()
	npc := scene.Tokens["t"]
	ids := []string{npc.ID}
	ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{
		ID: "stop", StatID: "hp", Operator: "<=", Value: tokenStateTestValue(defs.IntegerStatValue(0)), Label: "Стоп", Color: "#ffff00", Block: true,
	}}}
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"visit":0,"wait":0,"wander":1}`)})
	npcTestEdit(t, s, ss, scene, now, npcEdit{Operation: "enable", IDs: ids})
	if err := s.advanceNPCEvents(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	r := scene.npcRoutes[npc.ID]
	version := r.version
	changeHP := func(hp int64) {
		c := ss.CharacterInstances[npc.CharacterInstanceID]
		c.ResourceCurrent["hp"] = defs.IntegerStatValue(hp)
		ss.CharacterInstances[c.ID] = c
		ss.CharacterRevision++
		s.refreshNPCsAfterClock(&effectClockBatch{ss: ss, changed: map[string]bool{c.ID: true}}, now.Add(time.Second))
	}
	changeHP(25)
	if scene.npcRoutes[npc.ID] != r || r.version != version {
		t.Fatal("ordinary injury reset a trip")
	}
	s.checkpointSceneNPCs(scene, now.Add(time.Second))
	ss.CombatSceneID = scene.ID
	s.pauseSceneNPCs(scene)
	changeHP(0)
	ss.CombatSceneID = ""
	stageNPCResume(scene)
	s.resumeSceneNPCs(scene, now.Add(2*time.Second))
	s.syncNPCBehavior(ss, scene, now.Add(2*time.Second))
	if len(s.npcEvents)+len(s.npcDecisions) != 0 || len(scene.NPCOrders) != 0 || scene.npcStatus(ss, npc.ID).Stop == "" {
		t.Fatal("blocked actor resumed after combat")
	}
}
