package server

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

func passageWall(scene *Scene, x, halfLength float64, kind, preset string) {
	id := firstFloorID(scene)
	floor := scene.Floors[id]
	floor.Obstacles = &board.ObstacleGeometry{
		Nodes: map[string]geom.ScenePoint{
			"top": {X: x, Y: -halfLength}, "bottom": {X: x, Y: halfLength},
		},
		Segments: map[string]board.ObstacleSegment{
			"edge": {A: "top", B: "bottom", Kind: kind, PresetID: preset, Overrides: board.ObstacleProperties{
				BlocksMovement: new(true), BlocksVision: new(true), Actions: new(map[string]bool{"default": true}),
			}},
		},
	}
	scene.Floors[id] = floor
	scene.ObstacleSettings.Collisions = true
}

func TestMovementPassageWorkingDND(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss, scene := f.session, f.sceneA
	var ghost Token
	func() {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		reg := r1Install(t, f, loadWorkingDND(t, f), "ghost", "radan")
		ghost = placeConditionToken(f, "token-a", "ghost", "alice", 0, 0)
		radan := placeConditionToken(f, "victim", "radan", "bob", 0, 2)
		behind := placeConditionToken(f, "behind", "iska", "gm", 22, 0)
		setupConditionMap(f)
		passageWall(scene, 10, 30, "wall", "")
		scene.ObstacleSettings.FieldOfView = true
		end := geom.ScenePoint{X: 20}
		if actorSeesActionPoint(ss, scene, ghost, end) {
			t.Fatal("permission changed the ghost's sight through the wall")
		}
		if _, err := traceSpatialAction(ss, scene, ghost.FloorID, auraPoint(ghost), end, actionSpatialPolicy{category: "melee"}); err == nil {
			t.Fatal("permission unblocked a melee trajectory")
		}
		for _, who := range []string{"alice", "bob", "gm"} {
			displays := characterDisplaysForViewer(ss, reg, scene.Tokens, ss.Members[who], false)
			if displays["ghost"].MovementPassage != (who != "bob") || displays["radan"].MovementPassage {
				t.Fatal("wrong passage projection for", who)
			}
		}
		alice, bob := dndPeer(ss, scene, "alice", ghost.ID), dndPeer(ss, scene, "bob", radan.ID)
		projected := func(p *peer) bool {
			p.region = &SceneRegion{Left: -30, Top: -30, Right: 30, Bottom: 30}
			snapshot := f.server.snapshotSceneForPeer(ss, p).(map[string]any)
			return snapshot["tokens"].(map[string]Token)[behind.ID].ID != ""
		}
		if projected(alice) || projected(bob) || audienceForAction(ss, alice).seesTargetToken(behind) {
			t.Fatal("the unconfirmed route disclosed a token behind the wall")
		}
		for _, tc := range []struct {
			peer *peer
			cmd  Command
		}{
			{bob, followMove(scene, radan, 1, 20, 2)},
			{bob, followMove(scene, ghost, 2, 20, 0)},
			{alice, followMove(scene, ghost, 1, 10, 0)},
		} {
			f.server.command(ss, tc.peer, tc.cmd)
			if ss.Receipts[tc.peer.member.ID+":follow"].Error == "" || scene.Tokens[tc.cmd.Token.ID].X != 0 {
				t.Fatal("illegal placement or foreign movement was accepted", tc.cmd.Token, ss.Receipts)
			}
		}
		move := followMove(scene, ghost, 2, 20, 0)
		f.server.command(ss, alice, move)
		f.server.command(ss, alice, move)
		if scene.Tokens[ghost.ID].X != 20 || ss.Receipts["alice:follow"].Error != "" {
			t.Fatal("legal crossing or replay failed", ss.Receipts)
		}
		if !projected(alice) || projected(bob) {
			t.Fatal("the crossing must change only the mover's view")
		}
		if scene.runtime.obstacleBuilds != 1 {
			t.Fatal("individual routes rebuilt the floor geometry", scene.runtime.obstacleBuilds)
		}
		gm := dndPeer(ss, scene, "gm", ghost.ID)
		f.server.command(ss, gm, Command{Type: "create", Client: "second", Seq: 1, SceneID: scene.ID, PresetID: "ghost",
			Token: Token{FloorID: ghost.FloorID, X: 40, Y: 40, Size: 1, Color: "#ffffff", Opacity: 1}})
		var second string
		for _, token := range scene.Tokens {
			if token.ID != ghost.ID && ss.CharacterInstances[token.CharacterInstanceID].PresetID == "ghost" {
				second = token.CharacterInstanceID
			}
		}
		if second == "" || second == "ghost" || len(ss.movementPassages(second, "move")) != 1 {
			t.Fatal("fresh ghost missing", ss.Receipts["gm:second"])
		}
		other := ss.CharacterInstances[second]
		other.InheritEffects, other.EffectIDs = false, nil
		ss.CharacterInstances[second] = other
		if len(ss.movementPassages(second, "move")) != 0 || len(ss.movementPassages("ghost", "move")) != 1 {
			t.Fatal("changing the copy altered the original grant")
		}
		f.server.dirty = true
		if err := f.server.saveLocked(); err != nil {
			t.Fatal(err)
		}
	}()
	s := testServer(t, f.root)
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.sessions[ss.ID]
	if got.Scenes[scene.ID].Tokens[ghost.ID].X != 20 || len(got.movementPassages("ghost", "move")) != 1 {
		t.Fatal("pose or inherited permission did not survive reload")
	}
}

const passageScreenRules = `
[obstacle.phase_screen]
name = "Фазовый экран"
kind = "custom"
blocks_movement = true
blocks_vision = true
actions = { default = true }

[effect.phase_screen_access]
name = "Фазовый ключ"
application = ["action"]
movement_passage = {presets=["phase_screen"], reasons=["move"]}
`

func TestMovementPassageTimedCombat(t *testing.T) {
	ss, sc, member := maneuverFixture(t, false)
	src := editDND(t, r1Read(t, "testdata/diagnostics/movement.toml"), "character", "runner", func(fields map[string]any) {
		fields["actions"] = []string{"action.phase_key"}
	})
	rs, err := ParseRulesetTOML([]byte(src + passageScreenRules + `
[action.phase_key]
name = "Активировать фазовый ключ"
target = "self"
grant = {effect="effect.phase_screen_access", duration=60, when="actor.stat.speed >= 30"}

[action.aura_check]
name = "Проверка"
target = "self"
call_only = true
roll = "1d20"
`))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	passageWall(sc, 60, 100, "custom", "phase_screen")
	old := sc.Tokens["a"]
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	source := ss.CharacterInstances["other"]
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[source.ID] = source
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	s.rollService = NewRollService(rng)
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: old.ID, floorID: old.FloorID, out: make(chan any, 64)}
	target := geom.ScenePoint{X: 80}
	if sc.movementAllowed(old.FloorID, auraPoint(old), target, ss.movementLimits(old, "move")) {
		t.Fatal("screen pass before grant")
	}
	s.command(ss, p, dndActionCommand(ss, sc, "phase-key", 1, &ActionExecutionRequest{ActorTokenID: old.ID, CharacterID: old.CharacterInstanceID, ActionID: "phase_key"}))
	if receipt := ss.Receipts[member.ID+":phase-key"]; receipt.Error != "" || !sc.movementAllowed(old.FloorID, auraPoint(old), target, ss.movementLimits(old, "move")) {
		select {
		case msg := <-p.out:
			t.Fatal("conditional grant did not enable passage", receipt.Error, msg)
		default:
			t.Fatal("conditional grant did not enable passage", receipt.Error)
		}
	}
	if sc.movementAllowed(old.FloorID, auraPoint(old), target, ss.movementLimits(old, "push")) ||
		sc.placementAllowed(old.FloorID, geom.ScenePoint{X: 60}, ss.movementLimits(old, "move")) {
		t.Fatal("self movement exempted forced movement or placement")
	}
	if actorSeesActionPoint(ss, sc, old, target) {
		t.Fatal("phase key granted vision through the screen")
	}
	movementTurn(t, ss, sc, "start")
	cmd := movementCommand(sc, old, 1, 80, 0)
	s.command(ss, p, cmd)
	if sc.Maneuver == nil || sc.Tokens["a"].X != 40 || sc.Maneuver.Paid != 4000 {
		t.Fatal("expected a paid prefix and a manual check", sc.Maneuver, ss.Receipts)
	}
	wire, err := json.Marshal(sc.Maneuver)
	if err != nil {
		t.Fatal(err)
	}
	var loaded combatManeuver
	if err := json.Unmarshal(wire, &loaded); err != nil {
		t.Fatal(err)
	}
	sc.Maneuver = &loaded
	clock := effectClockBatch{ss: ss, clockTime: time.Now()}
	if err := clock.advance(old.CharacterInstanceID, clock.clockTime, 60_000, true, false, false); err != nil {
		t.Fatal(err)
	}
	if len(ss.movementPassages(old.CharacterInstanceID, "move")) != 0 {
		t.Fatal("elapsed effect failed to revoke passage")
	}
	answer := Command{Type: "maneuverAnswer", Client: "movement", Seq: 2, SceneID: sc.ID,
		ManeuverAnswer: &maneuverAnswer{ID: loaded.ID, Version: loaded.Version, Step: "roll"}}
	s.command(ss, p, answer)
	s.command(ss, p, answer)
	c := ss.CharacterInstances[old.CharacterInstanceID]
	if sc.Maneuver != nil || sc.Tokens["a"].X != 40 || len(c.TimedEffects) != 0 || c.ResourceCurrent["movement"].Integer() != 5144 || rng.next != 1 {
		t.Fatal("continuation crossed after revocation, charged again or replayed a roll", sc.Maneuver, ss.Receipts)
	}
}

func TestMovementPassageNPCAndPassenger(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string {
		return src + `
[effect.carried_passage]
name = "Проход при переносе"
application = ["character"]
movement_passage = {kinds=["wall"], reasons=["follow"]}
`
	}), "purple_worm", "radan")
	carrier := placeConditionToken(f, "token-a", "purple_worm", "gm", 0, 0)
	passenger := placeConditionToken(f, "victim", "radan", "alice", 0, 2)
	setupConditionMap(f)
	if got := followAction(f, "gm", "carry", "swallow_confirmed", "use", carrier, passenger); got.Error != "" {
		t.Fatal(got.Error)
	}
	holder := ss.CharacterInstances[carrier.CharacterInstanceID]
	holder.InheritEffects = false
	holder.EffectIDs = []string{"incorporeal_passage"}
	ss.CharacterInstances[holder.ID] = holder
	passageWall(sc, 10, 30, "wall", "")
	end := geom.ScenePoint{X: 20}
	route := func(t Token) []geom.ScenePoint {
		path, _ := sc.searchNPCPath(ss, t.FloorID, auraPoint(t), end, nil, nil, ss.movementPassages(t.CharacterInstanceID, "move"))
		return path
	}
	if path := route(carrier); len(path) != 1 || path[0] != end {
		t.Fatal("profiled route NPC could not cross", path)
	}
	if path := route(passenger); len(path) == 1 && path[0] == end {
		t.Fatal("ordinary NPC inherited the carrier route")
	}
	when := time.Now()
	npc := &npcRoute{ss: ss, scene: sc, tokenID: carrier.ID, destination: npcDestination{Point: end, Speed: 5}}
	step, err := f.server.npcTravelStep(npc, carrier, end, when)
	if err != nil || auraPoint(step.path.To) != end {
		t.Fatal("NPC could not schedule the legal leg", err)
	}
	npc.step = step
	withoutPassage := holder
	withoutPassage.EffectIDs = nil
	ss.CharacterInstances[holder.ID] = withoutPassage
	if !npcTimingChanged(npc, carrier) {
		t.Fatal("the current NPC leg was not invalidated when its permission changed")
	}
	if _, err := f.server.npcTravelStep(npc, carrier, end, when); err == nil {
		t.Fatal("the NPC could still schedule the leg on its old route")
	}
	ss.CharacterInstances[holder.ID] = holder
	if _, err := ss.followerPaths(sc, carrier, end, when, false); !errors.Is(err, errLinkRoute) {
		t.Fatal("unqualified passenger was carried through", err)
	}
	c := ss.CharacterInstances[passenger.CharacterInstanceID]
	c.InheritEffects = false
	c.EffectIDs = []string{"carried_passage"}
	ss.CharacterInstances[c.ID] = c
	if paths, err := ss.followerPaths(sc, carrier, end, when, false); err != nil || len(paths) != 1 || paths[0].To.X != end.X {
		t.Fatal("qualified passenger could not cross", paths, err)
	}
	if _, err := ss.followerPaths(sc, carrier, end, when, true); err != nil {
		t.Fatal("legal relocation wrongly required a traversable segment", err)
	}
	if _, err := ss.followerPaths(sc, carrier, geom.ScenePoint{X: 10}, when, true); !errors.Is(err, errLinkRoute) {
		t.Fatal("relocation ended the passenger on the wall", err)
	}
}

func passagePushRules(t *testing.T, f diceCommandFixture) RulesetSnapshot {
	t.Helper()
	return loadWorkingDND(t, f, func(src string) string {
		return editDND(t, src, "effect", "incorporeal_passage", func(body map[string]any) {
			body["movement_passage"].(map[string]any)["reasons"] = []string{"push"}
		})
	})
}

func TestMovementPassageForcedPrefix(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, passagePushRules(t, f), "ward_mage", "ghost")
	mage := placeConditionToken(f, "token-a", "ward_mage", "alice", 0, 0)
	target := placeConditionToken(f, "victim", "ghost", "bob", 5, 0)
	source := placeConditionToken(f, "source", "iska", "gm", 14, 0)
	setupConditionMap(f)
	dndStartCombat(t, f)
	r1Resource(f, "ward_mage", "act", 1)
	// A mandatory first pause exactly on the wall cannot be committed.
	passageWall(sc, 10, 30, "wall", "")
	sc.Areas = []AreaEffect{{ID: "aura", FloorID: source.FloorID, Center: auraPoint(source), RadiusMeters: 1.2192, RemainingMS: -1,
		Source: ActionInstanceRef{CharacterID: "iska"}, Aura: &auraBinding{auraRule: auraRule{Trigger: "enter", Combat: "manual", Action: "area_contact_dodge"}, TokenID: source.ID, CharacterID: "iska"}}}
	if got := followAction(f, "alice", "pause", "ward_push", "use", mage, target); got.Error == "" || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatalf("charged for an impossible first stop, x=%v, error=%q", sc.Tokens[target.ID].X, got.Error)
	}
	sc.Areas = nil
	// The first edge is exactly halfway to the requested point. Only the
	// second edge blocks this push. Neither edge is a legal destination.
	passageWall(sc, 10, 30, "wall", "")
	walls := sc.Floors[target.FloorID].Obstacles
	walls.Nodes["a"], walls.Nodes["b"] = geom.ScenePoint{X: 12, Y: -30}, geom.ScenePoint{X: 12, Y: 30}
	walls.Segments["stop"] = board.ObstacleSegment{A: "a", B: "b", Kind: "custom", Overrides: board.ObstacleProperties{BlocksMovement: new(true)}}
	if got := followAction(f, "bob", "push", "ward_push", "use", mage, target); got.Error == "" || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatal("foreign push admitted or charged")
	}
	for range 2 {
		if got := followAction(f, "alice", "push", "ward_push", "use", mage, target); got.Error != "" {
			t.Fatal(got.Error)
		}
	}
	if x := sc.Tokens[target.ID].X; x >= 12 || x < 11.999 || len(ss.ActionHistory) != 1 || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatalf("wrong prefix or charge after replay, x=%v", x)
	}
}

func TestMovementPassageAreaCenter(t *testing.T) {
	g := newCenterGame(t, 210, 50)
	g.next()
	g.next()
	sc := g.sceneA
	c := g.session.CharacterInstances["djinni"]
	c.InheritEffects = false
	c.EffectIDs = append(c.EffectIDs, "incorporeal_passage")
	g.session.CharacterInstances[c.ID] = c
	passageWall(sc, 160, 100, "wall", "")
	if len(g.session.movementPassages(c.ID, "walk")) == 0 {
		t.Fatal("caster lacks passage")
	}
	g.act("gm", "whirlwind_move", 170, false)
	if x := sc.Areas[0].Center.X; x <= 150 || x >= 160 {
		t.Fatalf("the independent center inherited its caster's passage, x=%v", x)
	}
}

func TestMovementPassageNPCCrossing(t *testing.T) {
	s, ss, sc, npc := npcTestScene(t)
	var err error
	ss.Ruleset, err = ParseRulesetTOML([]byte(r1Read(t, "testdata/diagnostics/movement.toml") + passageScreenRules + `
[effect.mark]
name = "Метка"
application = ["action"]
target = "stat.speed"
formula = "target - 1"
`))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1000, 0)
	passageWall(sc, 8, 100, "custom", "phase_screen")
	walls := sc.Floors[npc.FloorID].Obstacles
	edge := walls.Segments["edge"]
	edge.Overrides.CrossingEffects = &[]board.CrossingEffect{{Event: "move", Effect: "mark", Duration: new(int64(60))}}
	walls.Segments["edge"] = edge
	// Another passable edge halfway from the first crossing to the goal
	// must not advance the NPC past both walls on the first contact.
	walls.Nodes["a"], walls.Nodes["b"] = geom.ScenePoint{X: 12, Y: -100}, geom.ScenePoint{X: 12, Y: 100}
	walls.Segments["next"] = board.ObstacleSegment{A: "a", B: "b", Kind: "custom", PresetID: "phase_screen"}
	c := ss.CharacterInstances[npc.CharacterInstanceID]
	c.TimedEffects = []TimedEffect{{ID: "key", EffectID: "phase_screen_access", Recipient: c.ID, Source: ActionInstanceRef{CharacterID: c.ID}, RemainingMS: -1}}
	ss.CharacterInstances[c.ID] = c
	ss.trackTimedCharacter(c.ID, start)
	goal := npcDestination{Point: geom.ScenePoint{X: 16}, Speed: 2}
	if err := s.assignNPC(ss, sc, npc.ID, goal, nil, start); err != nil {
		t.Fatal(err)
	}
	if err := s.advanceNPCEvents(start.Add(4100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if x := sc.Tokens[npc.ID].X; x <= 8 || x >= 9 || len(ss.CharacterInstances[c.ID].TimedEffects) != 2 {
		t.Fatalf("first screen was skipped, x=%v", x)
	}
	if err := s.advanceNPCEvents(start.Add(9 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got := ss.CharacterInstances[c.ID].TimedEffects
	if sc.Tokens[npc.ID].X != 16 || len(got) != 2 || got[1].EffectID != "mark" {
		t.Fatalf("expected one crossing and one mark, x=%v effects=%v", sc.Tokens[npc.ID].X, got)
	}
}

func TestMovementPassageNPCExpiry(t *testing.T) {
	for _, wait := range []bool{false, true} {
		t.Run(map[bool]string{false: "on_wall", true: "before_queued_leg"}[wait], func(t *testing.T) {
			s, ss, sc, npc := npcTestScene(t)
			var err error
			ss.Ruleset, err = ParseRulesetTOML([]byte(r1Read(t, "testdata/diagnostics/movement.toml") + passageScreenRules))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(1000, 0)
			passageWall(sc, 8, 100, "custom", "phase_screen")
			c := ss.CharacterInstances[npc.CharacterInstanceID]
			c.TimedEffects = []TimedEffect{{ID: "key", EffectID: "phase_screen_access", Recipient: c.ID, Source: ActionInstanceRef{CharacterID: c.ID}, RemainingMS: 4000}}
			ss.CharacterInstances[c.ID] = c
			ss.trackTimedCharacter(c.ID, start)
			goal := npcDestination{Point: geom.ScenePoint{X: 16}, Speed: 2}
			first := goal
			var next *npcDestination
			if wait {
				first.Point.X, first.WaitMS, next = 4, 4000, &goal
			}
			if err := s.assignNPC(ss, sc, npc.ID, first, next, start); err != nil {
				t.Fatal(err)
			}
			if err := s.advanceNPCEvents(start.Add(4 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if len(ss.movementPassages(c.ID, "move")) != 0 {
				t.Fatal("key did not expire")
			}
			if x := sc.Tokens[npc.ID].X; x >= 8 {
				t.Errorf("expired permission left the NPC on the wall at %v", x)
			}
			if err := s.advanceNPCEvents(start.Add(13 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if x := sc.Tokens[npc.ID].X; x >= 8 {
				t.Fatalf("NPC crossed with an expired key, x=%v", x)
			}
		})
	}
}

func TestMovementPassageTerrainPrice(t *testing.T) {
	ss, sc, member := movementFixture(t)
	src := strings.Replace(r1Read(t, "testdata/diagnostics/movement.toml"), "movement = true", "movement = true\ncost_multiplier = 1", 1)
	var err error
	ss.Ruleset, err = ParseRulesetTOML([]byte(src + passageScreenRules + areaTerrain))
	if err != nil {
		t.Fatal(err)
	}
	passageWall(sc, 35, 100, "custom", "phase_screen")
	c := ss.CharacterInstances["runner"]
	c.TimedEffects = []TimedEffect{{ID: "phase", EffectID: "phase_screen_access", Recipient: c.ID, Source: ActionInstanceRef{CharacterID: c.ID}, RemainingMS: -1}}
	ss.CharacterInstances[c.ID] = c
	movementTurn(t, ss, sc, "start")
	old := sc.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: old.ID, floorID: old.FloorID}
	sc.Areas = []AreaEffect{{ID: "mud", FloorID: old.FloorID, Center: geom.ScenePoint{X: 35}, RadiusMeters: 1, EffectID: "mud", RemainingMS: -1}}
	cmd := movementCommand(sc, old, 1, 60.003, 0)
	var preview movementPreviewResult
	if _, err := planCombatMove(ss, sc, p, cmd, old, &preview); err != nil || preview.Cost != 8002 {
		t.Fatal("fractional distance did not use the existing terrain price", preview.Cost, err)
	}
	sc.ObstacleSettings.Collisions = false
	var ordinary movementPreviewResult
	if _, err := planCombatMove(ss, sc, p, cmd, old, &ordinary); err != nil || ordinary.Cost != preview.Cost {
		t.Fatal("passage changed the terrain price for an identical route", ordinary.Cost, err)
	}
	sc.ObstacleSettings.Collisions = true
	// A reduced budget buys exactly the distance to the terrain boundary.
	// A price split is not a legal checkpoint if it lies on an edge.
	passageWall(sc, 25, 100, "custom", "phase_screen")
	before := ss.CharacterInstances["runner"]
	ss.CharacterInstances["runner"] = WithResourceCurrent(before, "movement", defs.IntegerStatValue(2500))
	short := movementCommand(sc, old, 2, 50, 0)
	cut := effectClockBatch{ss: ss, clockTime: time.Now()}
	stopped, err := cut.beginValidatedManeuver(sc, p, short, maneuverPath(old, short), nil, nil)
	if err != nil || stopped.X != old.X || cut.maneuver.Paid != 0 || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 2500 {
		t.Fatalf("invalid terrain checkpoint, x=%v paid=%v err=%v", stopped.X, cut.maneuver.Paid, err)
	}
	ss.CharacterInstances["runner"] = before
	passageWall(sc, 35, 100, "custom", "phase_screen")
	b := effectClockBatch{ss: ss, clockTime: time.Now()}
	got, err := b.beginManeuver(sc, p, cmd, maneuverPath(old, cmd), nil)
	if err != nil || got.X != cmd.Token.X || b.maneuver.Paid != preview.Cost {
		t.Fatal(got.X, b.maneuver, err)
	}
}

func BenchmarkNPCPassage(b *testing.B) {
	f := newDiceCommandFixture(b)
	ss, sc := f.session, f.sceneA
	r1Install(b, f, loadWorkingDND(b, f), "ghost", "skeleton")
	passageWall(sc, 10, 30, "wall", "")
	from, to := geom.ScenePoint{}, geom.ScenePoint{X: 20}
	for _, mode := range []string{"geometry", "skeleton", "ghost"} {
		b.Run(mode, func(b *testing.B) {
			npc := sc.Tokens["victim"]
			npc.CharacterInstanceID, npc.OwnerIDs = mode, nil
			limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
			b.ReportAllocs()
			for b.Loop() {
				if mode != "geometry" {
					limits = ss.movementLimits(npc, "move")
				}
				if sc.movementAllowed(npc.FloorID, from, to, limits) != (mode == "ghost") {
					b.Fatal("unexpected permission")
				}
			}
		})
	}
}

func TestMovementPassagePushBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	sc := f.sceneA
	r1Install(t, f, passagePushRules(t, f), "ward_mage", "ghost")
	mage := placeConditionToken(f, "token-a", "ward_mage", "alice", 250, 300)
	ghost := placeConditionToken(f, "victim", "ghost", "bob", 350, 300)
	mage.Size, ghost.Size = 48, 48
	sc.Tokens[mage.ID], sc.Tokens[ghost.ID] = mage, ghost
	setupConditionMap(f)
	dndStartCombat(t, f)
	sc.MapTools.Calibration.MetersPerUnit = .0254
	// The ordinary prefix is less than 1 mm. Only the server knows
	// that this particular target can be pushed through the wall.
	passageWall(sc, 350.02, 900, "wall", "")
	r1Resource(f, "ward_mage", "act", 1)
	f.server.mu.Unlock()
	page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeBrowser()
	run, capture := impactBrowserTools(t)
	run(page, impactBrowserSetup+`
 await wait(()=>q('.combat-hud-mode')?.textContent.includes('Бой'),'combat');
 await click('.combat-hud-find');
 await click('#characterLayoutTabs [data-tab-id="actions"]');
 const push=await wait(()=>{
  const found=q('[data-action-id="ward_push"] button.character-source-roll-content');
  if(found)return found;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Тактика'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 },'push action');
 push.click();
 await wait(()=>q('.character-action-target-prompt:not([hidden])'),'target prompt');
 await new Promise(resolve=>setTimeout(resolve,400));
 window.dispatchEvent(new Event('pagehide'));
 const view=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/'))));
 const board=q('#board'),rect=board.getBoundingClientRect();
 window.pointAtGhost=type=>board.dispatchEvent(new PointerEvent(type,{bubbles:true,cancelable:true,button:0,pointerId:51,
  clientX:rect.left+q('#workspace').getBoundingClientRect().width/2+(350-view.cx)*view.scale,
  clientY:rect.top+rect.height/2+(300-view.cy)*view.scale}));
 pointAtGhost('pointermove');
 await wait(()=>q('.combat-movement-guide:not([hidden])')?.textContent.includes('Проход определит сервер'),'private push preview');`)
	capture(page, "passage-push")
	run(page, `const {q,wait}=window.impactUI;
 pointAtGhost('pointerdown');
 await wait(()=>!q('.character-action-target-prompt:not([hidden])'),'push submitted');`)
	for range 60 {
		f.server.mu.Lock()
		x := sc.Tokens[ghost.ID].X
		f.server.mu.Unlock()
		if math.Abs(x-470) < .01 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("push was not committed")
}

func TestMovementPassageBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	for _, spec := range []struct {
		role, character string
		pass            bool
	}{
		{"alice", "ghost", true},
		{"bob", "radan", false},
		{"gm", "ghost", true},
	} {
		t.Run(spec.role, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			sc := f.sceneA
			r1Install(t, f, loadWorkingDND(t, f), spec.character, "iska")
			mover := placeConditionToken(f, "token-a", spec.character, spec.role, 250, 300)
			if spec.role == "gm" {
				c := f.session.CharacterInstances[spec.character]
				c.Name = "Призрак хранителя западного крыла старой крепости"
				f.session.CharacterInstances[c.ID] = c
			}
			mover.Size = 48
			sc.Tokens[mover.ID] = mover
			placeConditionToken(f, "victim", "iska", "gm", 250, 390)
			setupConditionMap(f)
			dndStartCombat(t, f)
			sc.MapTools.Calibration.MetersPerUnit = .02
			passageWall(sc, 400, 900, "wall", "")
			sc.ObstacleSettings.FieldOfView = spec.role == "alice"
			sc.ObstacleSettings.SpatialActions = true
			floor := sc.Floors[mover.FloorID]
			floor.Obstacles.Nodes["screen-top"] = geom.ScenePoint{X: 520, Y: -900}
			floor.Obstacles.Nodes["screen-bottom"] = geom.ScenePoint{X: 520, Y: 900}
			floor.Obstacles.Segments["screen"] = board.ObstacleSegment{
				A: "screen-top", B: "screen-bottom", Kind: "custom",
				Overrides: board.ObstacleProperties{BlocksMovement: new(true)},
			}
			f.server.mu.Unlock()
			credentials := map[string]map[string]string{"gm": f.gm, "alice": f.alice, "bob": f.bob}[spec.role]
			page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, credentials)
			defer closeBrowser()
			run, capture := impactBrowserTools(t)
			if spec.role == "alice" {
				page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 860, "height": 700, "deviceScaleFactor": 1, "mobile": false})
			}
			run(page, impactBrowserSetup+`
 await wait(()=>q('.combat-hud-mode')?.textContent.includes('Бой'),'combat');
 if(q('.admin-movement[aria-pressed="true"]')?.checkVisibility())await click('.admin-movement');
 await click('.combat-hud-find');
 await new Promise(resolve=>setTimeout(resolve,350));
 window.dispatchEvent(new Event('pagehide'));
 `)
			if spec.role == "alice" {
				run(page, `const {wait}=window.impactUI;
 const tab=await wait(()=>[...document.querySelectorAll('#characterLayoutTabs button')].find(b=>b.textContent.includes('Эффекты')),'effects tab');
 tab.click();
 await wait(()=>document.body.innerText.includes('Бестелесный проход'),'passage effect');`)
				capture(page, "passage-effect")
				run(page, `const {click,wait,q}=window.impactUI;
 await click('.combat-hud-toggle');
 await click('#characterClose');
 await wait(()=>q('#sceneDock').hidden,'close sheet');
 await new Promise(resolve=>setTimeout(resolve,400));
 window.dispatchEvent(new Event('pagehide'));`)
				page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "code": "KeyD", "key": "d"})
				run(page, `const {q,wait}=window.impactUI;
 await wait(()=>Number(q('.combat-movement-guide:not([hidden]) svg>circle')?.getAttribute('cx'))>560,'keyboard movement');`)
				page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "KeyD", "key": "d"})
				run(page, `const {q,wait}=window.impactUI;
 await wait(()=>q('.combat-hud-resource.movement-preview:not(.movement-preview-invalid)'),'keyboard passage');
 if(!q('#sceneDock').hidden||q('.combat-hud-toggle').getAttribute('aria-expanded')!=='false'||q('dialog[open]'))throw Error('unexpected panel');`)
				capture(page, "passage-closed")
				page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "code": "Escape", "key": "Escape"})
				page.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": "Escape", "key": "Escape"})
			}
			var point struct{ X, Y, Scale float64 }
			if err := json.Unmarshal(page.eval(`(()=>{const rect=document.querySelector('#board').getBoundingClientRect();
 const view=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/'))));
 return {X:rect.left+document.querySelector('#workspace').getBoundingClientRect().width/2,Y:rect.top+rect.height/2,Scale:view.scale}})()`), &point); err != nil {
				t.Fatal(err)
			}
			mouse := func(kind string, offset float64, buttons int) {
				page.call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": point.X + offset*point.Scale, "y": point.Y, "button": "left", "buttons": buttons, "clickCount": 1})
			}
			mouse("mousePressed", 0, 1)
			if spec.pass {
				mouse("mouseMoved", 150, 1)
				run(page, `const {q,wait}=window.impactUI;
 window.visibleMovementNotice=text=>[...document.querySelectorAll('.crossing-card:not([hidden])')].some(card=>
 card.textContent.includes(text)&&card.checkVisibility({visibilityProperty:true})&&
 (q('#sceneDock').hidden||card.getBoundingClientRect().right<=q('#sceneDock').getBoundingClientRect().left));
 await wait(()=>visibleMovementNotice('Нельзя остановиться'),'wall endpoint');`)
				capture(page, "passage-"+spec.role+"-wall")
				mouse("mouseMoved", 310, 1)
				run(page, `const {wait}=window.impactUI;await wait(()=>visibleMovementNotice('Путь перекрыт'),'second obstacle blocks');
 if([...document.querySelectorAll('.crossing-card:not([hidden])')].filter(card=>card.textContent.includes('Путь перекрыт')).length!==1)throw Error('A passable wall was marked as blocking');`)
				capture(page, "passage-"+spec.role+"-blocked")
			}
			mouse("mouseMoved", 220, 1)
			if spec.pass {
				run(page, `const {q,wait}=window.impactUI;await wait(()=>q('.combat-hud-resource.movement-preview:not(.movement-preview-invalid)')?.title.includes('4,4 м'),'confirmed cost');`)
			} else if !spec.pass {
				run(page, `const {q,wait}=window.impactUI;await wait(()=>q('.combat-movement-guide:not([hidden])')?.textContent.includes('Путь перекрыт'),'ordinary collision');`)
			}
			mouse("mouseReleased", 220, 0)
			for i := 0; i < 60; i++ {
				f.server.mu.Lock()
				x := sc.Tokens[mover.ID].X
				remaining := f.session.CharacterInstances[spec.character].ResourceCurrent["movement"].Integer()
				f.server.mu.Unlock()
				if x != mover.X {
					if spec.pass && (math.Abs(x-470) > .01 || remaining != 7792) || !spec.pass && x >= 400 {
						t.Fatal("unexpected committed position or resource", x, remaining)
					}
					if spec.pass {
						run(page, `const {q,wait}=window.impactUI;await wait(()=>q('.combat-hud-resources')?.textContent.includes('7,792 м'),'committed HUD resource');`)
					}
					capture(page, "passage-"+spec.role)
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			t.Fatal("movement was not committed")
		})
	}
}
