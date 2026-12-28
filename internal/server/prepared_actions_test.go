package server

import (
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
	"planar/internal/vision"
)

func TestReactionRuleValidation(t *testing.T) {
	for _, trigger := range []string{"appearance", "enter", "defend"} {
		rule, err := parseReaction(map[string]any{"trigger": trigger, "radius": int64(10), "reserve_cost": true}, nil)
		if err != nil || rule.Trigger != trigger || rule.Uses != 1 || !rule.Reserve {
			t.Fatalf("%s: %+v %v", trigger, rule, err)
		}
	}
	for _, bad := range []map[string]any{
		{"trigger": "appearance", "radius": int64(10), "visibility": false},
		{"trigger": "enter", "radius": int64(0)},
		{"trigger": "defend", "reserve_cost": true, "uses": int64(2)},
		{"trigger": "defend", "end_turn": true},
		{"trigger": "enter", "radius": int64(4), "end_turn": "true"},
	} {
		if _, err := parseReaction(bad, nil); err == nil {
			t.Fatalf("accepted invalid rule: %v", bad)
		}
	}
}

func TestReactionFindsNarrowOpeningBetweenInvisibleEndpoints(t *testing.T) {
	observer := Token{X: 0, Y: 0}
	path := auraPath{Token{X: 10, Y: -10}, Token{X: 10, Y: 10}}
	walls := []obstacleEdge{{5, -100, 5, .001}, {5, .002, 5, 100}}
	cuts := []float64{0, 1}
	for _, w := range walls {
		cuts = auraWallCuts(cuts, w, auraPath{observer, observer}, path)
	}
	visible := func(f float64) bool {
		for _, w := range walls {
			if w.blocks(auraPoint(observer), auraPoint(path.at(f))) {
				return false
			}
		}
		return true
	}
	if visible(0) || visible(1) {
		t.Fatal("fixture endpoints must be hidden")
	}
	at, ok := firstPathEntry(cuts, visible)
	if !ok || !visible(at) || math.Abs(at-.5001) > 1e-8 {
		t.Fatalf("narrow opening: %v %v", at, ok)
	}
}

func TestPreparedEntryPausesAndDeclineResumesOnce(t *testing.T) {
	testPreparedEntry(t, preparedEntryOptions{})
}

func TestPreparedPlayerEntryExecutesAutomaticallyOnce(t *testing.T) {
	testPreparedEntry(t, preparedEntryOptions{automatic: true})
}

func TestPreparedEntryCanEndTheTurn(t *testing.T) {
	testPreparedEntry(t, preparedEntryOptions{automatic: true, endTurn: true})
}

func TestPreparedEntryRemovesPositionOnMovementWithoutRefund(t *testing.T) {
	testPreparedEntry(t, preparedEntryOptions{automatic: true, leavePosition: true})
}

func TestPreparedEntryFreeTurnAllowsTargetOutsideCurrentSight(t *testing.T) {
	testPreparedEntry(t, preparedEntryOptions{automatic: true, freeLook: true})
}

func TestPreparedExit(t *testing.T) {
	testPreparedEntry(t, preparedEntryOptions{exit: true})
}

type preparedEntryOptions struct {
	exit                                        bool
	automatic, endTurn, freeLook, leavePosition bool
}

func testPreparedEntry(t *testing.T, options preparedEntryOptions) {
	t.Helper()
	ss, sc, member := movementFixture(t)
	data, err := os.ReadFile("testdata/diagnostics/movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	angle := 360
	trigger := "enter"
	if options.exit {
		trigger = "exit"
	}
	if options.freeLook {
		angle, trigger = 90, "appearance"
		ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 90}
		sc.ObstacleSettings.FieldOfView = true
	}
	rs, err := ParseRulesetTOML(append(data, fmt.Sprintf(`
[stat.team]
default = "КТ"
[action.ready_test]
name = "Подготовка"
target = "select(character)"
roll = "1d20"
cost = { movement = 100 }
reaction = { trigger = %q, radius = 1, angle = %d, targets = "all", target_when = "target.stat.team != stat.team", only = true, auto = %t, end_turn = %t, reserve_cost = true, prepare_cost = { movement = 100 } }
[character.guard]
name = "Страж"
stat.speed.base = 30
stat.team.base = "Т"
actions = ["action.ready_test"]
`, trigger, angle, options.automatic, options.endTurn)...))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	reg, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rs.Registry})
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	owner := &Member{ID: "guard-owner", Name: "Guard owner", GM: !options.automatic, Secret: "guard-key"}
	ss.Members[owner.ID] = owner
	ss.Keys[owner.Secret] = owner.ID
	guard := sc.Tokens["a"]
	guard.ID = "guard"
	guard.CharacterInstanceID = "guard"
	guard.OwnerIDs = nil
	if options.automatic {
		guard.OwnerIDs = []string{owner.ID}
	}
	guard.X = 50
	sc.Tokens[guard.ID] = guard
	runner := sc.Tokens["a"]
	runner.X = 45
	if options.freeLook {
		// The direct invocation must reach the reaction-only check before
		// the guard turns away from the prepared sector.
		runner.X = 55
	}
	sc.Tokens[runner.ID] = runner
	var ok bool
	sc.Initiative, ok = applyInitiative(sc, &maptools.InitiativeCommand{Operation: "set", TokenID: guard.ID, Score: 20})
	if !ok {
		t.Fatal("could not add guard to initiative")
	}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	movementTurn(t, ss, sc, "start")
	if sc.Initiative.Active != guard.ID {
		t.Fatal("guard must start")
	}
	s := testServer(t, t.TempDir())
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	s.rollService = NewRollService(rng)
	s.sessions[ss.ID] = ss
	guardPeer := &peer{member: owner, session: ss.ID, sceneID: sc.ID, floorID: guard.FloorID, activeTokenID: guard.ID, out: make(chan any, 64)}
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, floorID: guard.FloorID, activeTokenID: "a", out: make(chan any, 64)}
	// The reaction-only body cannot be invoked through an ordinary request,
	// including by a GM. No roll or payment may occur.
	direct := ActionExecutionRequest{CharacterID: "guard", ActionID: "ready_test", ActorTokenID: guard.ID, Target: &ActionInstanceRef{CharacterID: "runner"}, TargetTokenID: "a"}
	if _, err := ExecuteRulesetAction(ss, sc.ID, owner, direct, rng); !errors.Is(err, errReactionOnly) || rng.next != 0 {
		t.Fatalf("direct reaction-only execution: %v", err)
	}
	turn := sc.Initiative.TurnID
	prepare := Command{Type: "prepareReaction", SceneID: sc.ID, Client: "prepare", Seq: 1, Preparation: &preparationCommand{TurnID: turn, Request: ActionExecutionRequest{CharacterID: "guard", ActionID: "ready_test", ActorTokenID: guard.ID}}}
	s.command(ss, guardPeer, prepare)
	if len(sc.Preparations) != 1 || sc.Preparations[0].Reserved["movement"] != 100 || sc.Maneuver != nil || rng.next != 0 {
		t.Fatalf("preparation not created: %+v", sc.Preparations)
	}
	if options.leavePosition {
		before := ss.CharacterInstances["guard"].ResourceCurrent["movement"].Integer()
		if before != 9044 {
			t.Fatalf("preparation price was not charged: %d", before)
		}
		s.command(ss, guardPeer, movementCommand(sc, guard, 1, 51, 0))
		if sc.Tokens[guard.ID].X != 51 || len(sc.Preparations) != 0 || ss.CharacterInstances["guard"].ResourceCurrent["movement"].Integer() != before-100 ||
			len(reservedReactionCosts(ss, sc, "guard", "")) != 0 {
			t.Fatal("leaving the position did not remove the sector and retain its preparation price")
		}
		return
	}
	if options.freeLook {
		heading := 180.
		s.command(ss, guardPeer, Command{Type: "visionDirectionFinal", SceneID: sc.ID, Client: "look", Seq: 1, Token: Token{ID: guard.ID}, LookAngle: &heading})
		east := runner
		east.X = 60
		if sc.Tokens[guard.ID].LookAngle != heading || len(sc.Preparations) != 1 || sc.Preparations[0].Heading != 0 ||
			viewerCanSeeToken(ss, sc, guardPeer, east, false) {
			t.Fatal("owner must face away from the unchanged preparation sector")
		}
	}
	if options.endTurn {
		nextTurn := sc.Initiative.TurnID
		s.command(ss, guardPeer, prepare)
		if sc.Initiative.Active != runner.ID || nextTurn == turn || sc.Initiative.TurnID != nextTurn {
			t.Fatal("preparation must advance initiative exactly once")
		}
	} else {
		movementTurn(t, ss, sc, "next")
	}
	// The enemy was already within the zone when it was prepared. Neither
	// staying inside nor leaving it creates a fresh entry.
	for i, x := range []float64{46, 38} {
		s.command(ss, p, movementCommand(sc, sc.Tokens["a"], uint64(i+1), x, 0))
		if options.exit && i == 1 {
			if sc.Maneuver == nil || sc.Maneuver.Wait.Event.Reason != "exit" || math.Abs(sc.Tokens["a"].X-40) > 1e-6 || rng.next != 0 {
				t.Fatal("missing departure")
			}
			answer := exitAnswer(ss, sc, 1, "accept")
			s.command(ss, guardPeer, answer)
			s.command(ss, guardPeer, answer)
			if sc.Maneuver != nil || sc.Tokens["a"].X != 38 || rng.next != 1 || len(sc.Preparations) != 0 || ss.CharacterInstances["guard"].ResourceCurrent["movement"].Integer() != 8944 {
				t.Fatal("exit answer", rng.next, ss.Receipts)
			}
			return
		}
		if sc.Maneuver != nil || math.Abs(sc.Tokens["a"].X-x) > 1e-6 || len(sc.Preparations) != 1 {
			t.Fatalf("existing occupant/exit paused at %v", x)
		}
	}
	// A teammate crosses the entire zone with no interruption or consumption.
	ss.CharacterInstances["runner"] = WithStatOverride(ss.CharacterInstances["runner"], "team", defs.StringStatValue("Т"))
	ss.CharacterRevision++
	s.command(ss, p, movementCommand(sc, sc.Tokens["a"], 3, 62, 0))
	if sc.Maneuver != nil || sc.Tokens["a"].X != 62 || len(sc.Preparations) != 1 || rng.next != 0 {
		t.Fatal("ally triggered reaction")
	}
	// The same token becomes an enemy; the next entry triggers its preparation.
	ss.CharacterInstances["runner"] = WithStatOverride(ss.CharacterInstances["runner"], "team", defs.StringStatValue("КТ"))
	ss.CharacterRevision++
	move := movementCommand(sc, sc.Tokens["a"], 4, 38, 0)
	beforeTurn, beforeOrder := sc.Initiative.TurnID, slices.Clone(sc.Initiative.Entries)
	s.command(ss, p, move)
	if options.automatic {
		s.command(ss, p, move)
		if sc.Initiative.TurnID != beforeTurn || !slices.Equal(sc.Initiative.Entries, beforeOrder) {
			t.Fatal("prepared response changed initiative")
		}
		if sc.Maneuver != nil || math.Abs(sc.Tokens["a"].X-38) > 1e-6 || len(sc.Preparations) != 0 || rng.next != 1 || len(ss.ActionHistory) != 1 {
			t.Fatalf("expected one automatic response before resuming movement, got %+v, %d preparations, %d rolls and %d entries", sc.Maneuver, len(sc.Preparations), rng.next, len(ss.ActionHistory))
		}
		return
	}
	if sc.Maneuver == nil || sc.Maneuver.step() != "reaction" || math.Abs(sc.Tokens["a"].X-60) > 1e-6 || rng.next != 0 {
		t.Fatalf("unexpected stop: %+v", sc.Maneuver)
	}
	waiting := sc.Maneuver
	cmd := Command{Type: "maneuverAnswer", SceneID: sc.ID, Client: "answer", Seq: 1, ManeuverAnswer: &maneuverAnswer{ID: waiting.ID, Version: waiting.Version, Step: "reaction", Choice: "decline"}}
	s.command(ss, p, cmd)
	if sc.Maneuver == nil {
		t.Fatal("foreign response accepted")
	}
	s.command(ss, guardPeer, cmd)
	s.command(ss, guardPeer, cmd)
	if sc.Maneuver != nil || sc.Tokens["a"].X != 38 || rng.next != 0 {
		t.Fatal("decline did not resume exactly once")
	}
}

func TestPreparedSightKeepsOcclusionAndPaidHeading(t *testing.T) {
	ss, scene, _ := movementFixture(t)
	ss.CombatSceneID = scene.ID
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 60}
	owner := scene.Tokens["a"]
	owner.LookAngle = 180
	target := Token{ID: "target", FloorID: owner.FloorID, X: 40, Opacity: 1}
	if !reactionSees(ss, scene, owner, target) {
		t.Fatal("free turning must ignore the facing angle")
	}
	installVisionBarriers(scene, false)
	if reactionSees(ss, scene, owner, target) {
		t.Fatal("free turning must respect a closed door")
	}
	installVisionBarriers(scene, true)
	if !reactionSees(ss, scene, owner, target) {
		t.Fatal("an open door should restore sight")
	}
	data, err := os.ReadFile("testdata/diagnostics/movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset, err = ParseRulesetTOML([]byte(strings.Replace(string(data), "movement = true", "movement = true\nturn_cost_percent = 1.0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if reactionSees(ss, scene, owner, target) {
		t.Fatal("paid rotation must respect the facing angle")
	}
	owner.LookAngle = 0
	if !reactionSees(ss, scene, owner, target) {
		t.Fatal("a target inside the current FOV should remain eligible")
	}
}

func TestReactionTargetFilterIsTypedAndUsesEventTarget(t *testing.T) {
	prefix := `
[stat.team]
default = "КТ"
[stat.hp]
default = 100
resource = true
[stat.strength]
default = 6
[character.owner]
name = "Владелец"
stat.team.base = "Т"
actions = ["action.defense"]
[character.friend]
name = "Союзник"
stat.team.base = "Т"
[character.enemy]
name = "Противник"
stat.team.base = "КТ"
stat.hp.current = 40
[character.healthy]
name = "Здоровый"
stat.team.base = "КТ"
[action.defense]
name = "Защита"
target = "self"
message = "Защита"
`
	makeRules := func(filter string) (RulesetSnapshot, error) {
		return ParseRulesetTOML([]byte(prefix + `reaction = { trigger = "defend", only = true, targets = "all", target_when = "` + filter + `" }`))
	}
	rules, err := makeRules("target.stat.team == 'КТ' AND target.stat.team != actor.stat.team AND target.stat.hp.current < 50 AND target.stat.strength > 5")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rules.Registry})
	if err != nil {
		t.Fatal(err)
	}
	chars, err := seedRulesetCharacters(nil, nil, rules, reg)
	if err != nil {
		t.Fatal(err)
	}
	ss := &Session{Ruleset: rules, CharacterInstances: chars}
	r := rules.actionPlans["defense"].reaction
	owner := Token{CharacterInstanceID: "owner"}
	for _, tc := range []struct {
		id   string
		want bool
	}{{"friend", false}, {"enemy", true}, {"healthy", false}} {
		if got := reactionTargetMatches(ss, owner, Token{CharacterInstanceID: tc.id}, r); got != tc.want {
			t.Fatalf("%s: %v", tc.id, got)
		}
	}
	for _, invalid := range []string{"1d20 > 5", "target.stat.missing > 5", "target.stat.hp.current", "source.damage > 1", "roll > 5"} {
		if _, err := makeRules(invalid); err == nil {
			t.Fatalf("accepted invalid filter: %s", invalid)
		}
	}
}

func TestAutomaticDefensiveReactionExecutesAgainstInitiatorOutsideFOV(t *testing.T) {
	ss, defender, scene := spatialFixture(t)
	defender.GM, defender.Role = false, "player"
	gm := &Member{ID: "gm", GM: true}
	ss.Members[gm.ID] = gm
	rules, err := ParseRulesetTOML([]byte(`
[stat.sight_angle]
type = "number"
default = 90
vision = "angle"
[stat.hp]
default = 100
resource = true
[character.hero]
name = "Защитник"
actions = ["action.counter"]
[character.other]
name = "Нападающий"
actions = ["action.attack"]
[action.counter]
name = "Ответ"
target = "select(character)"
spatial_category = "projectile"
apply = { path = "target.stat.hp.current", formula = "value - 10" }
message = "Ответ по {target.name}"
reaction = { trigger = "defend", targets = "all", only = true, visibility = true, auto = true }
[action.attack]
name = "Атака"
target = "select(character)"
spatial_category = "projectile"
message = "Атака"
outcomes = [{ id = "evaded", name = "Уклонение", animation = "miss" }]
`))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, rules, reg)
	if err != nil {
		t.Fatal(err)
	}
	attacker := scene.Tokens["t"]
	attacker.X = -50
	scene.Tokens[attacker.ID] = attacker
	delete(scene.Tokens, "alias")
	scene.ObstacleSettings.FieldOfView = true
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "a", Score: 20}, {TokenID: "t", Score: 10}}
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	movementTurn(t, ss, scene, "start")
	p := &peer{member: defender, session: ss.ID, sceneID: scene.ID, floorID: attacker.FloorID, activeTokenID: "a"}
	if audienceForAction(ss, p).seesTargetToken(attacker) {
		t.Fatal("initiator must be outside the defender's FOV")
	}
	prep := &effectClockBatch{ss: ss}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "a", ActionID: "counter"}
	if err := prep.prepareReaction(scene, p, Command{Seq: 1, Preparation: &preparationCommand{Request: req, TurnID: scene.Initiative.TurnID}}); err != nil {
		t.Fatal(err)
	}
	moved := scene.Tokens["a"]
	moved.X++
	scene.Tokens[moved.ID] = moved
	if notices := prunePreparations(ss, scene); len(notices) != 0 || len(scene.Preparations) != 1 || scene.Preparations[0].Radius != 0 {
		t.Fatal("movement removed or gave a sector to a defensive reaction")
	}
	movementTurn(t, ss, scene, "next")
	attack := ActionExecutionRequest{CharacterID: "other", ActorTokenID: "t", ActionID: "attack", Target: &ActionInstanceRef{CharacterID: "hero"}, TargetTokenID: "a"}
	m := deferForDefense(ss, audienceForAction(ss, &peer{member: gm, sceneID: scene.ID, floorID: attacker.FloorID}), attack)
	if m == nil || m.Wait == nil || m.Wait.Reaction == nil || !m.Wait.Reaction.Auto {
		t.Fatal("attack failed to trigger the automatic response")
	}
	commit := &actionCommit{deferred: m, deferredScene: scene}
	commit.apply(ss)
	s := testServer(t, t.TempDir())
	gmView := &peer{member: gm, session: ss.ID, sceneID: scene.ID, floorID: attacker.FloorID,
		region: &SceneRegion{Left: -100, Top: -100, Right: 100, Bottom: 100}, out: make(chan any, 16)}
	s.peers[gmView] = true
	defer delete(s.peers, gmView)
	if err := commit.resolveAutomaticDefense(ss, s); err != nil {
		t.Fatal(err)
	}
	stats, err := characterStatsForRegistry(ss.CharacterInstances["other"], reg)
	if err != nil || stats.Resources["hp"].Current.Integer() != 90 || len(scene.Preparations) != 0 || scene.Maneuver != nil {
		t.Fatalf("defensive response did not commit: %+v, %v", stats.Resources["hp"], err)
	}
	if len(ss.ActionHistory) != 2 || ss.ActionHistory[0].ActionID != "counter" || ss.ActionHistory[1].ActionID != "attack" {
		t.Fatal("expected the counter followed by the resumed attack")
	}
	if _, visible := audienceForAction(ss, p).project(&ss.ActionHistory[0]); visible {
		t.Fatal("result projection disclosed the hidden initiator")
	}
	commit.deferredBatch.publish(s, time.Now())
	exchanges := 0
	var shots, misses int
	for len(gmView.out) > 0 {
		msg, ok := (<-gmView.out).(map[string]any)
		if !ok {
			continue
		}
		switch msg["type"] {
		case "actionRoll", "actionMessage":
			t.Fatalf("exchange sent a standalone presentation: %+v", msg)
		case "actionImpactBatch":
			if path, ok := msg["projectile"].(*impactProjectile); ok {
				shots++
				if path.Miss {
					misses++
					if path.ActorTokenID != attacker.ID || path.TargetTokenID != moved.ID {
						t.Fatalf("wrong participant missed: %+v", path)
					}
				}
			}
		case "actionExchange":
			exchanges++
			events := msg["events"].([2]ActionEvent)
			if events[0].ActionID != "attack" || events[1].ActionID != "counter" {
				t.Fatalf("expected the attack card before the response, got %+v", events)
			}
		}
	}
	if exchanges != 1 {
		t.Fatalf("expected one exchange presentation, got %d", exchanges)
	}
	if shots != 2 || misses != 1 {
		t.Fatalf("expected a miss and a counter hit, got %d shots and %d misses", shots, misses)
	}
	b := newChangeBuilder(ss, scene.ID, gm.ID, Command{Type: "actionExecute"}, "", "", currentChangeRevisions(ss, scene.ID))
	b.game = true
	b.action(ss, commit)
	b.set.After = currentChangeRevisions(ss, scene.ID)
	if err := ss.stageCombat(b); err != nil {
		t.Fatal(err)
	}
	step := ss.battle.top(false)
	applyCombatTestStep(t, ss, scene, step, false)
	stats, err = characterStatsForRegistry(ss.CharacterInstances["other"], reg)
	if err != nil || stats.Resources["hp"].Current.Integer() != 100 || len(scene.Preparations) != 1 {
		t.Fatal("Undo lost prepared defense or counter damage")
	}
	applyCombatTestStep(t, ss, scene, step, true)
	stats, err = characterStatsForRegistry(ss.CharacterInstances["other"], reg)
	if err != nil || stats.Resources["hp"].Current.Integer() != 90 || len(scene.Preparations) != 0 || len(ss.ActionHistory) != 2 {
		t.Fatal("Redo reran defense or corrupted the journal")
	}
}

func TestPreparedPathDoesNotTriggerExistingOccupancy(t *testing.T) {
	inside := func(f float64) bool { return f <= .7 }
	if _, ok := firstPathEntry([]float64{0, .7, 1}, inside); ok {
		t.Fatal("existing occupant or exit triggered an entry")
	}
	if _, ok := firstPathEntry([]float64{0, 1}, func(float64) bool { return true }); ok {
		t.Fatal("stationary occupant triggered")
	}
	predicate := func(f float64) bool { return f <= .2 || f >= .8 }
	at, ok := firstPathEntry([]float64{0, .2, .8, 1}, predicate)
	if !ok || math.Abs(at-.8) > 1e-8 {
		t.Fatalf("real re-entry lost: %v %v", at, ok)
	}
}

func TestPreparedRadiusBounds(t *testing.T) {
	for _, tc := range []struct {
		min     any
		want    float64
		invalid bool
	}{{nil, 20, false}, {int64(5), 5, false}, {float64(.75), .75, false}, {int64(0), 0, true}, {int64(21), 0, true}} {
		raw := map[string]any{"trigger": "appearance", "radius": int64(20)}
		if tc.min != nil {
			raw["min_radius"] = tc.min
		}
		rule, err := parseReaction(raw, nil)
		if tc.invalid {
			if err == nil {
				t.Fatal("accepted invalid minimum")
			}
			continue
		}
		if err != nil || rule.MinRadius != tc.want {
			t.Fatalf("invalid minimum: %v %v", rule, err)
		}
		for _, n := range []float64{0, tc.want, 20} {
			if _, err := rule.selectedRadius(n); err != nil {
				t.Fatal(err)
			}
		}
		for _, n := range []float64{tc.want / 2, 20.01, -1} {
			if _, err := rule.selectedRadius(n); err == nil {
				t.Fatalf("accepted radius %v", n)
			}
		}
	}
}

func TestReactionFormulaContext(t *testing.T) {
	rules, err := ParseRulesetTOML([]byte(`
[stat.ap]
default = 10
resource = true
[action.ambush]
name = "Ambush"
target = "select(character)"
roll = "1d20 + var.bonus"
var.bonus = "round(10 - 20 * (reaction.radius - reaction.min_radius) / (reaction.max_radius - reaction.min_radius))"
var.distance = "if(reaction.active, reaction.distance, 0)"
message = "{var.bonus}"
cost = { ap = "reaction.radius / 5" }
reaction = { trigger = "enter", radius = 20, min_radius = 5, prepare_cost = { ap = "reaction.radius / 5" } }
`))
	if err != nil {
		t.Fatal(err)
	}
	plan := rules.actionPlans["ambush"]
	for _, tc := range []struct{ radius, want float64 }{{5, 10}, {12.5, 0}, {20, -10}} {
		bindings := map[string]any{}
		bindReactionParameters(bindings, plan.reaction, &reactionParameters{Radius: tc.radius, MinRadius: 5, MaxRadius: 20, Angle: 360, Active: true, Distance: 3})
		frame := rules.actionFrameWithEffects("ambush", bindings, nil, nil)
		for key, want := range map[string]float64{"var.bonus": tc.want, "var.distance": 3} {
			val, err := frame.Evaluate(rules.expressions["action.ambush."+key])
			if err != nil {
				t.Fatal(err)
			}
			n, _ := val.num.Float64()
			if math.Abs(n-want) > 1e-8 {
				t.Fatalf("%s: %v != %v", key, n, want)
			}
		}
		for _, entry := range []actionCostEntry{plan.costs[0][0], plan.reaction.PrepareCosts[0][0]} {
			if entry.program == nil {
				t.Fatal("missing compiled cost")
			}
			v, err := frame.Evaluate(entry.program)
			if err != nil {
				t.Fatal(err)
			}
			n, _ := v.num.Float64()
			if math.Abs(n-tc.radius/5) > 1e-8 {
				t.Fatalf("cost: %v", n)
			}
		}
	}
}
