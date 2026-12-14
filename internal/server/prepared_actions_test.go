package server

import (
	"errors"
	"math"
	"os"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/maptools"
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
	ss, sc, member := movementFixture(t)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML(append(data, []byte(`
[stat.team]
default = "КТ"
[action.ready_test]
name = "Подготовка"
target = "select(character)"
roll = "1d20"
cost = { movement = 100 }
reaction = { trigger = "enter", radius = 1, targets = "all", target_when = "target.stat.team != stat.team", only = true, reserve_cost = true, prepare_cost = { movement = 100 } }
[character.guard]
name = "Страж"
stat.speed.base = 30
stat.team.base = "Т"
actions = ["action.ready_test"]
`)...))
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
	gm := &Member{ID: "gm", Name: "GM", GM: true, Secret: "gm-secret"}
	ss.Members[gm.ID] = gm
	ss.Keys[gm.Secret] = gm.ID
	guard := sc.Tokens["a"]
	guard.ID = "guard"
	guard.CharacterInstanceID = "guard"
	guard.OwnerIDs = nil
	guard.X = 50
	sc.Tokens[guard.ID] = guard
	runner := sc.Tokens["a"]
	runner.X = 45
	sc.Tokens[runner.ID] = runner
	sc.Initiative.Entries = append(sc.Initiative.Entries, maptools.InitiativeEntry{TokenID: guard.ID, Score: 20})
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
	gp := &peer{member: gm, session: ss.ID, sceneID: sc.ID, floorID: guard.FloorID, activeTokenID: guard.ID, out: make(chan any, 64)}
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, floorID: guard.FloorID, activeTokenID: "a", out: make(chan any, 64)}
	// The reaction-only body cannot be invoked through an ordinary request,
	// including by a GM. No roll or payment may occur.
	direct := ActionExecutionRequest{CharacterID: "guard", ActionID: "ready_test", ActorTokenID: guard.ID, Target: &ActionInstanceRef{CharacterID: "runner"}, TargetTokenID: "a"}
	if _, err := ExecuteRulesetAction(ss, sc.ID, gm, direct, rng); !errors.Is(err, errReactionOnly) || rng.next != 0 {
		t.Fatalf("direct reaction-only execution: %v", err)
	}
	s.command(ss, gp, Command{Type: "prepareReaction", SceneID: sc.ID, Client: "prepare", Seq: 1, Preparation: &preparationCommand{TurnID: sc.Initiative.TurnID, Request: ActionExecutionRequest{CharacterID: "guard", ActionID: "ready_test", ActorTokenID: guard.ID}}})
	if len(sc.Preparations) != 1 || sc.Preparations[0].Reserved["movement"] != 100 || sc.Maneuver != nil || rng.next != 0 {
		t.Fatalf("preparation not created: %+v", sc.Preparations)
	}
	movementTurn(t, ss, sc, "next")
	// The enemy was already within the zone when it was prepared. Neither
	// staying inside nor leaving it creates a fresh entry.
	for i, x := range []float64{46, 38} {
		s.command(ss, p, movementCommand(sc, sc.Tokens["a"], uint64(i+1), x, 0))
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
	// The same token becomes an enemy; a later genuine entry is offered.
	ss.CharacterInstances["runner"] = WithStatOverride(ss.CharacterInstances["runner"], "team", defs.StringStatValue("КТ"))
	ss.CharacterRevision++
	s.command(ss, p, movementCommand(sc, sc.Tokens["a"], 4, 38, 0))
	if sc.Maneuver == nil || sc.Maneuver.step() != "reaction" || math.Abs(sc.Tokens["a"].X-60) > 1e-6 || rng.next != 0 {
		t.Fatalf("unexpected stop: %+v", sc.Maneuver)
	}
	waiting := sc.Maneuver
	cmd := Command{Type: "maneuverAnswer", SceneID: sc.ID, Client: "answer", Seq: 1, ManeuverAnswer: &maneuverAnswer{ID: waiting.ID, Version: waiting.Version, Step: "reaction", Choice: "decline"}}
	s.command(ss, p, cmd)
	if sc.Maneuver == nil {
		t.Fatal("foreign response accepted")
	}
	s.command(ss, gp, cmd)
	s.command(ss, gp, cmd)
	if sc.Maneuver != nil || sc.Tokens["a"].X != 38 || rng.next != 0 {
		t.Fatal("decline did not resume exactly once")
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
