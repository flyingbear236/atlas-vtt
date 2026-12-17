package server

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func npcTestScene(t *testing.T) (*Server, *Session, *Scene, Token) {
	t.Helper()
	ss, scene, _ := movementFixture(t)
	token := scene.Tokens["a"]
	token.OwnerIDs = nil
	scene.Tokens[token.ID] = token
	scene.rebuildRuntime()
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	return s, ss, scene, token
}

func TestNPCStaticAreaChangeSelectsCurrentAndForecastLegs(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	scene.MapTools.Calibration.MetersPerUnit = .5
	leg := func(x, end float64) npcRouteStep {
		return npcRouteStep{path: auraPath{From: Token{X: x}, To: Token{X: end}}}
	}
	next := leg(6, 12)
	near := &npcRoute{floor: npc.FloorID, step: leg(0, 20)}
	future := &npcRoute{floor: npc.FloorID, step: leg(0, 6), nextStep: &next}
	wait := &npcRoute{floor: npc.FloorID, step: leg(8, 8)}
	far := &npcRoute{floor: npc.FloorID, step: leg(-10, 7)}
	other := &npcRoute{floor: "other", step: leg(0, 20)}
	scene.npcRoutes = map[string]*npcRoute{"near": near, "future": future, "wait": wait, "far": far, "other": other}
	// Synthetic legs have no owning session or order to checkpoint at shutdown.
	defer clear(scene.npcRoutes)
	zone := AreaEffect{ID: "zone", FloorID: npc.FloorID, Center: geom.ScenePoint{X: 10}, RadiusMeters: 1}
	unchanged := AreaEffect{ID: "old", FloorID: npc.FloorID, RadiusMeters: 1, Aura: &auraBinding{
		auraRule: auraRule{Trigger: "enter"}, TokenID: npc.ID, CharacterID: npc.CharacterInstanceID,
	}}
	scene.Areas = []AreaEffect{zone, unchanged}
	added := s.changedNPCAreas(ss, scene, scene.Areas[1:])
	if !added.affects(near) || !added.affects(future) || !added.affects(wait) || added.affects(far) || added.affects(other) {
		t.Fatal("wrong routes selected on insertion")
	}
	batch := &effectClockBatch{ss: ss}
	batch.areaStage(scene, scene.Areas[1:])
	got := s.npcClockChanges(batch)
	if len(got) != 3 || !got[near] || !got[future] || !got[wait] {
		t.Fatal("expiration missed a leg or invalidated unrelated routes")
	}
	zone.BlocksVision = true
	second := zone
	second.ID, second.Center.X, second.BlocksVision = "hot", 12, false
	expired := s.changedNPCAreas(ss, scene, []AreaEffect{zone, unchanged, second})
	if !expired.affects(near) || !expired.affects(future) || expired.affects(far) || expired.affects(other) || s.npcSightDirty[scene] != ss {
		t.Fatal("overlapping zones must update distant sight without replanning distant movement")
	}
	if addedAura := s.changedNPCAreas(ss, scene, nil); !addedAura.affects(far) {
		t.Fatal("changing the aura itself must keep the conservative refresh")
	}
}

func TestNPCBacklogDefersTheSameCommandWithoutCommittingIt(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	gm := &Member{ID: "gm", GM: true, Role: "gm", Name: "GM", Secret: "gm-key"}
	ss.Members[gm.ID] = gm
	ss.Keys[gm.Secret] = gm.ID
	p := &peer{member: gm, session: ss.ID, sceneID: scene.ID, floorID: npc.FloorID, out: make(chan any, 8)}
	// Expired entries for discarded routes consume the event budget without
	// mutating the scene. The remaining entry is drained on the retry.
	for i := 0; i <= 8*maxNPCEventsPerWake; i++ {
		s.npcEvents = append(s.npcEvents, &npcRoute{ss: ss, scene: scene, tokenID: npc.ID, index: i})
	}
	cmd := Command{Type: "npcBehavior", SceneID: scene.ID, Client: "test", Seq: 1, NPCEdit: &npcEdit{Operation: "enable", IDs: []string{npc.ID}}}
	s.command(ss, p, cmd)
	select {
	case v := <-p.out:
		m, ok := v.(map[string]any)
		if !ok || m["type"] != "commandDeferred" || m["errorCode"] != "npcBacklog" || m["client"] != cmd.Client || m["seq"] != cmd.Seq {
			t.Fatalf("unexpected deferral: %v", v)
		}
	default:
		t.Fatal("no reply to pending command")
	}
	if ss.Receipts["gm:test"].Seq != 0 || scene.npcActor(npc.ID).Enabled {
		t.Fatal("deferral committed a command")
	}
	s.command(ss, p, cmd)
	if ss.Receipts["gm:test"].Seq != 1 || !scene.npcActor(npc.ID).Enabled {
		t.Fatal("retry did not commit the original command")
	}
}

func TestNPCScheduleStaticSurfaceAndPureRead(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), "movement = true", "movement = true\ncost_multiplier = 1", 1))
	ss.Ruleset, err = ParseRulesetTOML(append(data, []byte(`
[effect.slow_surface]
name = "Медленная поверхность"
application = ["area"]
kind = "modifier"
target = "stat.movement.cost_multiplier"
formula = "target * 2"
`)...))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1000, 0)
	scene.Areas = []AreaEffect{{ID: "surface", FloorID: npc.FloorID, Center: geom.ScenePoint{X: 12}, RadiusMeters: .4, EffectID: "slow_surface", RemainingMS: -1,
		Source: ActionInstanceRef{CharacterID: npc.CharacterInstanceID}, Color: defaultAreaColor, Visible: true, anchor: start}}
	if err := s.assignNPC(ss, scene, npc.ID, npcDestination{Point: geom.ScenePoint{X: 24}, Speed: 2}, nil, start); err != nil {
		t.Fatal(err)
	}
	for i, seconds := range []float64{4, 12, 16} {
		deadline, ok := s.nextNPCEvent()
		if !ok || math.Abs(deadline.Sub(start).Seconds()-seconds) > 1e-5 {
			t.Fatalf("boundary %d time %v, want %v", i, deadline.Sub(start), seconds)
		}
		before, writes := scene.Revision, s.writes
		pose := scene.tokenAt(npc.ID, deadline)
		if math.Abs(pose.X-float64(i+1)*8) > 1e-5 {
			t.Fatalf("boundary %d position %v", i, pose.X)
		}
		for n := 0; n < 10; n++ {
			if !tokensEqual(pose, scene.tokenAt(npc.ID, deadline)) {
				t.Fatal("unstable pose read")
			}
		}
		if scene.Revision != before || s.writes != writes {
			t.Fatal("pose read mutated campaign")
		}
		if err := s.advanceNPCEvents(deadline); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.npcEvents) != 0 || len(scene.NPCOrders) != 0 {
		t.Fatal("finished route still scheduled")
	}
}

func TestNPCQueueWaitRecoveryAndBoundedReplacement(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	now := time.Unix(1000, 0)
	goal := npcDestination{Point: geom.ScenePoint{X: 8}, Speed: 2, WaitMS: 5000}
	next := npcDestination{Point: geom.ScenePoint{X: 12}, Speed: 2}
	if err := s.assignNPC(ss, scene, npc.ID, goal, &next, now); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		next.Point.X = 12 + float64(i%2)
		if err := s.queueNPC(scene, npc.ID, next); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.npcEvents) != 1 {
		t.Fatal("replacing next plan grew the heap")
	}
	if err := s.advanceNPCEvents(now.Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if v, _ := scene.npcPlan(npc.ID); v.Active == nil || v.Active.Phase != "wait" || v.Next == nil {
		t.Fatal("missing wait or next plan")
	}
	s.checkpointAllNPCs(now.Add(6 * time.Second))
	wire, err := json.Marshal(scene)
	if err != nil {
		t.Fatal(err)
	}
	var saved Scene
	if err = json.Unmarshal(wire, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.npcRoutes != nil || saved.Tokens[npc.ID].X != 8 || saved.NPCOrders[npc.ID].Goal.WaitMS != 3000 {
		t.Fatal("save must retain the committed position and remaining wait")
	}
	restored := &Server{sessions: map[string]*Session{ss.ID: ss}}
	ss.Scenes[scene.ID] = &saved
	restart := time.Unix(8000, 0)
	restored.restoreNPCOrders(restart)
	when, ok := restored.nextNPCEvent()
	if !ok || when.Sub(restart) != 3*time.Second {
		t.Fatal("restored wait used the old clock")
	}
	if err := restored.advanceNPCEvents(when); err != nil {
		t.Fatal(err)
	}
	if v, _ := saved.npcPlan(npc.ID); v.Next != nil || v.Active == nil || v.Active.Phase != "move" || v.Active.To.X != 13 {
		t.Fatalf("invalid promoted plan %+v", v)
	}
	for i := 0; i < 100; i++ {
		if err := restored.assignNPC(ss, &saved, npc.ID, goal, &next, when); err != nil {
			t.Fatal(err)
		}
	}
	if len(restored.npcEvents) != 1 {
		t.Fatal("replacing active plan grew the heap")
	}
	restored.takeNPCControl(&saved, npc.ID, when)
	if len(restored.npcEvents) != 0 || len(saved.NPCOrders) != 0 {
		t.Fatal("control failed to invalidate plans")
	}
}

func TestNPCDoorChangeAtCheckpointAndNavigation(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	now := time.Unix(1000, 0)
	scene.ObstacleSettings.Collisions = true
	installVisionBarriers(scene, true)
	goal := npcDestination{Point: geom.ScenePoint{X: 40}, Speed: 2}
	if err := s.assignNPC(ss, scene, npc.ID, goal, nil, now); err != nil {
		t.Fatal(err)
	}
	change := now.Add(4 * time.Second)
	r := scene.npcRoutes[npc.ID]
	toggle := func(open bool) {
		finish, err := s.beforeNPCCommand(ss, &peer{sceneID: scene.ID, member: ss.Members["player"]}, Command{Type: "patchObstacles", SceneID: scene.ID}, change)
		if err != nil || finish == nil {
			t.Fatalf("missing door checkpoint: %v", err)
		}
		installVisionBarriers(scene, open)
		f := scene.Floors[npc.FloorID]
		f.GeometryRevision++
		scene.Floors[f.ID] = f
		finish(nil)
	}
	toggle(false)
	if scene.Tokens[npc.ID].X != 8 {
		t.Fatal("door edit did not keep actual pose")
	}
	view, _ := scene.npcPlan(npc.ID)
	if view.Active == nil || len(view.Waypoints) < 2 {
		t.Fatalf("expected a detour around the closed door: %+v", view)
	}
	point := auraPoint(scene.Tokens[npc.ID])
	for _, p := range view.Waypoints {
		if !scene.movementAllowed(npc.FloorID, point, p, tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}) {
			t.Fatal("invalid shortcut through closed door")
		}
		point = p
	}
	toggle(true)
	if view, _ := scene.npcPlan(npc.ID); view.Active == nil || len(view.Waypoints) != 1 || view.Waypoints[0] != goal.Point {
		t.Fatalf("open door did not restore the direct route: %+v", view)
	}
	floor := scene.Floors[npc.FloorID]
	floor.WalkableMode = board.WalkableModeRestricted
	floor.WalkableComponents = nil
	floor.GeometryRevision++
	scene.Floors[floor.ID] = floor
	s.planNPC(r, change, true)
	view, _ = scene.npcPlan(npc.ID)
	if view.Active != nil || view.StopReason == "" || len(s.npcEvents) != 0 {
		t.Fatal("blocked NPC kept a scheduled event")
	}
	floor.WalkableMode = board.WalkableModeUnrestricted
	floor.GeometryRevision++
	scene.Floors[floor.ID] = floor
	s.planNPC(r, change, true)
	if len(s.npcEvents) != 1 {
		t.Fatal("geometry repair did not resume routing")
	}
}

func TestNPCRestoreRejectsOrderAfterPersistedHandMove(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	now := time.Unix(1000, 0)
	if err := s.assignNPC(ss, scene, npc.ID, npcDestination{Point: geom.ScenePoint{X: 24}, Speed: 2}, nil, now); err != nil {
		t.Fatal(err)
	}
	npc.Y = 10
	scene.Tokens[npc.ID] = npc
	wire, err := json.Marshal(scene)
	if err != nil {
		t.Fatal(err)
	}
	var saved Scene
	if err := json.Unmarshal(wire, &saved); err != nil {
		t.Fatal(err)
	}
	ss.Scenes[scene.ID] = &saved
	restored := &Server{sessions: map[string]*Session{ss.ID: ss}}
	restored.restoreNPCOrders(now)
	if len(restored.npcEvents) != 0 || len(saved.NPCOrders) != 0 || saved.Tokens[npc.ID].Y != 10 {
		t.Fatal("restart revived an order after a committed manual move")
	}
}

func TestNPCMovingAuraContactsAtDeadlineAndReplansForPlayer(t *testing.T) {
	for _, escape := range []bool{false, true} {
		ss, member, scene := spatialFixture(t)
		delete(scene.Tokens, "alias")
		npc, player := scene.Tokens["t"], scene.Tokens["a"]
		npc.X = 20
		scene.Tokens[npc.ID] = npc
		scene.rebuildRuntime()
		rebuildCharacterReferences(ss)
		s := testServer(t, t.TempDir())
		s.sessions[ss.ID] = ss
		now := time.Unix(1000, 0)
		batch := &effectClockBatch{ss: ss, clockTime: now}
		testAura(t, batch, scene, npc.ID, 1, auraRule{Trigger: "enter"})
		ss.CharacterInstances[player.CharacterInstanceID] = WithResourceCurrent(ss.CharacterInstances[player.CharacterInstanceID], "hp", defs.IntegerStatValue(30))
		health := ss.CharacterInstances[player.CharacterInstanceID].ResourceCurrent["hp"].Integer()
		if err := s.assignNPC(ss, scene, npc.ID, npcDestination{Point: geom.ScenePoint{X: -20}, Speed: 2}, nil, now); err != nil {
			t.Fatal(err)
		}
		first, ok := s.nextNPCEvent()
		if !ok || math.Abs(first.Sub(now).Seconds()-5) > 1e-6 {
			t.Fatalf("incorrect aura deadline: %v", first.Sub(now))
		}
		if err := s.advanceNPCEvents(first.Add(-time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if ss.CharacterInstances[player.CharacterInstanceID].ResourceCurrent["hp"].Integer() != health {
			t.Fatal("future aura applied before contact")
		}
		if escape {
			p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: player.ID, floorID: player.FloorID, out: make(chan any, 8)}
			cmd := Command{Type: "move", SceneID: scene.ID, Token: Token{ID: player.ID, FloorID: player.FloorID, X: player.X, Y: 30}}
			finish, err := s.beforeNPCCommand(ss, p, cmd, now.Add(3*time.Second))
			if err != nil || finish == nil {
				t.Fatalf("player boundary unavailable: %v", err)
			}
			player.Y = 30
			scene.Tokens[player.ID] = player
			scene.Revision++
			scene.rebuildRuntime()
			finish(nil)
		}
		if err := s.advanceNPCEvents(first); err != nil {
			t.Fatal(err)
		}
		got := ss.CharacterInstances[player.CharacterInstanceID].ResourceCurrent["hp"].Integer()
		if escape && got != health || !escape && got >= health {
			t.Fatalf("escape=%v health %d -> %d", escape, health, got)
		}
	}
}

type npcTickStore struct {
	campaignStore
	partial bool
}

func (st *npcTickStore) Commit(w campaignWrite) error {
	if !w.All && len(w.Full) == 0 && len(w.Clocks) == 1 {
		for key := range w.PoseKeys {
			ss := w.Clocks[0].ss
			if key.CampaignID != ss.ID {
				continue
			}
			scene := ss.Scenes[key.SceneID]
			token := scene.Tokens[key.TokenID]
			_, changed := w.Clocks[0].changed[token.CharacterInstanceID]
			if changed && scene.NPCOrders[token.ID].Anchor == npcAnchor(token) {
				st.partial = true
			}
		}
	}
	return st.campaignStore.Commit(w)
}

func TestNPCPeriodicDamageCancelsCurrentAndQueuedRoute(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	delete(scene.Tokens, "alias")
	npc := scene.Tokens["t"]
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	now := time.Unix(1000, 0)
	ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{
		ID: "stop", StatID: "hp", Operator: "<=", Value: tokenStateTestValue(defs.IntegerStatValue(27)),
		Label: "Обездвижен", Color: "#ffff00", Block: true,
	}}}
	batch := &effectClockBatch{ss: ss, clockTime: now}
	if err := batch.createManualArea(scene, &manualAreaRequest{
		EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: npc.FloorID,
		Center: auraPoint(npc), RadiusMeters: 3, DurationMS: -1, Color: "#e2a36e", Visible: true,
	}, npc.FloorID, now); err != nil {
		t.Fatal(err)
	}
	goal, next := npcDestination{Point: geom.ScenePoint{X: 100}, Speed: 2, WaitMS: 2000}, npcDestination{Point: geom.ScenePoint{X: 120}, Speed: 2}
	if err := s.assignNPC(ss, scene, npc.ID, goal, &next, now); err != nil {
		t.Fatal(err)
	}
	due := now.Add(6 * time.Second)
	if at, ok := s.nextNPCEvent(); !ok || !at.Equal(due) {
		t.Fatalf("expected the periodic tick before the boundary, got %v", at)
	}
	if err := s.saveCampaignLocked(ss); err != nil {
		t.Fatal(err)
	}
	store := &npcTickStore{campaignStore: s.campaignStore()}
	s.store = store
	if err := s.advanceNPCEvents(due); err != nil {
		t.Fatal(err)
	}
	if !store.partial {
		t.Fatal("damage and route checkpoint must share an incremental commit")
	}
	if hp := ss.CharacterInstances[npc.CharacterInstanceID].ResourceCurrent["hp"].Integer(); hp != 27 ||
		math.Abs(scene.Tokens[npc.ID].X-62) > 1e-6 || len(scene.NPCOrders) != 0 || len(s.npcEvents) != 0 {
		t.Fatalf("tick did not stop the route at the actual position: hp=%d x=%v", hp, scene.Tokens[npc.ID].X)
	}
	if err := s.advanceNPCEvents(due); err != nil {
		t.Fatal(err)
	}
	if hp := ss.CharacterInstances[npc.CharacterInstanceID].ResourceCurrent["hp"].Integer(); hp != 27 {
		t.Fatalf("cancelled route repeated damage: hp=%d", hp)
	}
}

func TestNPCBlockStatesSurviveOnlyAccountedChanges(t *testing.T) {
	ss := &Session{CharacterRevision: 10, combatBlockCacheKey: combatBlockCacheKey{character: 9},
		combatBlockCache: map[string]bool{"hit": false, "other": true}}
	ss.retainUnchangedBlockStates(9, map[string]bool{"hit": false})
	if _, stale := ss.combatBlockCache["hit"]; stale || !ss.combatBlockCache["other"] || ss.combatBlockCacheKey.character != 10 {
		t.Fatal("damage must invalidate the target even when the change flag is false")
	}
	ss.CharacterRevision = 12
	ss.retainUnchangedBlockStates(11, map[string]bool{"hit": true})
	if ss.combatBlockCacheKey.character == 12 {
		t.Fatal("unobserved changes must invalidate the entire cache")
	}
}

func TestNPCSpatialReadOutsideSavedBucket(t *testing.T) {
	s, ss, scene, npc := npcTestScene(t)
	start := time.Unix(1000, 0)
	goal := npcDestination{Point: geom.ScenePoint{X: 4000}, Speed: 100}
	if err := s.assignNPC(ss, scene, npc.ID, goal, nil, start); err != nil {
		t.Fatal(err)
	}
	region := SceneRegion{Left: 2900, Top: -50, Right: 3100, Bottom: 50}
	rt := scene.ensureRuntime()
	if old := rt.query(region); len(old) != 0 {
		t.Fatalf("saved position is already in the search rectangle: %v", old)
	}
	got := rt.queryAt(region, start.Add(30*time.Second))
	if len(got) != 1 || got[0].ID != npc.ID || math.Abs(got[0].X-3000) > 1e-6 || scene.Tokens[npc.ID].X != 0 || s.writes != 0 {
		t.Fatalf("spatial read missed the route or persisted the sample: %v", got)
	}
}
