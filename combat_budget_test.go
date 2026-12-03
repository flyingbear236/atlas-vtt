package main

import (
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
)

const budgetRules = `
[stat.ap]
name = "Action points"
type = "number"
resource = true
budget = true
default = 2.5
refill = "turn_end"
cost_multiplier = 1
[stat.mana]
resource = true
budget = true
default = 4
refill = "never"
[stat.movement]
resource = true
movement = true
default = 10000
cost_multiplier = 1
[stat.effort]
default = 1
[stat.stamina]
resource = true
budget = true
type = "number"
default.formula = "stat.effort * 0.5"
refill = "turn_start"
[effect.slow]
target = ["stat.ap.cost_multiplier", "stat.movement.cost_multiplier"]
formula = "target * 2.0"
[action.dual]
cost = {ap = 0.5, mana = 1}
message = "dual"
[action.either]
cost = [{ap = 3}, {mana = 2}]
message = "either"
[action.impossible]
cost = {ap = 1, mana = 99}
message = "impossible"
[action.half]
cost = {ap = "stat.effort * 0.5"}
success = "false"
message = "half"
[action.free]
message = "free"
[character.runner]
name = "Runner"
actions = ["action.dual", "action.either", "action.impossible", "action.half", "action.free"]
`

func budgetFixture(t *testing.T) (*Session, *Scene, *Member) {
	t.Helper()
	ss, scene, member := movementFixture(t)
	rs, err := ParseRulesetTOML([]byte(budgetRules))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	return ss, scene, member
}

func TestCombatBudgetAtomicAlternativesAndRefill(t *testing.T) {
	ss, scene, member := budgetFixture(t)
	run := func(name string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: name}, nil)
	}
	if out, err := run("dual"); err != nil || out.Plan != nil {
		t.Fatalf("outside combat: %+v %v", out, err)
	}
	ss.EffectTimeDisabled = true
	movementTurn(t, ss, scene, "start")
	apply := func(name string) ActionExecutionResult {
		t.Helper()
		out, err := run(name)
		if err != nil || out.Plan == nil {
			t.Fatalf("%s: %v", name, err)
		}
		for id, c := range out.Plan.replacements {
			ss.CharacterInstances[id] = c
		}
		return out
	}
	resource := func(stat string) StatValue {
		t.Helper()
		reg, err := rollRegistry(ss)
		if err != nil {
			t.Fatal(err)
		}
		state, err := characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
		if err != nil {
			t.Fatal(err)
		}
		return state.Resources[stat].Current
	}
	if got := resource("stamina").Number(); got != .5 {
		t.Fatalf("formula maximum: %v", got)
	}
	apply("dual")
	if resource("ap").Number() != 2 || resource("mana").Integer() != 3 {
		t.Fatal("wrong combined debit")
	}
	before, _ := json.Marshal(ss.CharacterInstances["runner"])
	if out, err := run("impossible"); err == nil || out.Plan != nil {
		t.Fatal("unaffordable action accepted")
	}
	after, _ := json.Marshal(ss.CharacterInstances["runner"])
	if string(before) != string(after) {
		t.Fatal("partial debit")
	}
	apply("either")
	if resource("ap").Number() != 2 || resource("mana").Integer() != 1 {
		t.Fatal("wrong alternative")
	}
	c := ss.CharacterInstances["runner"]
	c.EffectIDs = []string{"slow"}
	ss.CharacterInstances[c.ID] = c
	out := apply("half")
	if out.Success == nil || *out.Success || resource("ap").Number() != 1 {
		t.Fatal("failed roll must still pay modified cost")
	}
	if out, err := run("free"); err != nil || out.Plan != nil {
		t.Fatal("free action was charged")
	}
	p := &peer{member: member, sceneID: scene.ID, activeTokenID: "a", floorID: scene.Tokens["a"].FloorID}
	command := movementCommand(scene, scene.Tokens["a"], 1, 30, 40)
	moved, err := validateCombatMove(ss, scene, p, command, scene.Tokens["a"])
	if err != nil || moved.ResourceCurrent["movement"].Integer() != 0 {
		t.Fatalf("slow movement: %+v %v", moved.ResourceCurrent, err)
	}
	ss.CharacterInstances[moved.ID] = moved
	movementTurn(t, ss, scene, "next")
	if resource("ap").Number() != 2.5 || resource("mana").Integer() != 1 || resource("movement").Integer() != 10000 {
		t.Fatal("refill policy or independent clock failed")
	}
}

func TestBudgetFractionalAndInvalidCosts(t *testing.T) {
	r := EffectiveResource{Current: NumberStatValue(.3), Initial: NumberStatValue(.3)}
	for _, cost := range []*big.Rat{big.NewRat(1, 10), big.NewRat(2, 10)} {
		next, ok, err := budgetDebit(r, cost)
		if err != nil || !ok {
			t.Fatalf("decimal debit: %v", err)
		}
		r.Current = next
	}
	if r.Current.Number() != 0 {
		t.Fatal("decimal debit did not reach zero")
	}
	integer := EffectiveResource{Current: IntegerStatValue(2), Initial: IntegerStatValue(2)}
	next, ok, err := budgetDebit(integer, big.NewRat(1, 2))
	if err != nil || !ok || next.Integer() != 1 {
		t.Fatal("integer cost must round up")
	}
	for _, bad := range []string{"-1", "inf", "true", `"1d20"`, `"roll"`, `"target.stat.ap"`} {
		text := strings.Replace(budgetRules, "ap = 0.5", "ap = "+bad, 1)
		if _, err := ParseRulesetTOML([]byte(text)); err == nil {
			t.Fatalf("accepted invalid cost %s", bad)
		}
	}
}

func TestCombatBudgetRejectionReasons(t *testing.T) {
	ss, scene, member := budgetFixture(t)
	// The runner is present on the scene; a different character owns the turn.
	other := ss.CharacterInstances["runner"]
	other.ID = "other"
	ss.CharacterInstances[other.ID] = other
	token := scene.Tokens["a"]
	token.ID, token.CharacterInstanceID = "b", other.ID
	scene.Tokens[token.ID] = token
	scene.Initiative.Entries = []InitiativeEntry{{"b", 20}, {"a", 10}}
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	movementTurn(t, ss, scene, "start")
	if scene.Initiative.Active != "b" {
		t.Fatal("expected other character's turn")
	}
	run := func(name string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: name}, nil)
	}
	before, _ := json.Marshal(ss.CharacterInstances["runner"])
	for _, reason := range []error{errBudgetWrongTurn, errBudgetNotInCombat} {
		out, err := run("dual")
		if !errors.Is(err, reason) || publicBudgetError(err) != reason || out.Plan != nil {
			t.Fatalf("expected %v, got %v", reason, err)
		}
		if _, err := run("free"); err != nil {
			t.Fatalf("free action rejected: %v", err)
		}
		scene.Initiative.Entries = []InitiativeEntry{{"b", 20}}
	}
	after, _ := json.Marshal(ss.CharacterInstances["runner"])
	if string(before) != string(after) {
		t.Fatal("rejected action modified resources")
	}
	scene.Initiative.Entries = append(scene.Initiative.Entries, InitiativeEntry{"a", 10})
	scene.Initiative.Active = "a"
	if _, err := run("impossible"); !errors.Is(err, errBudgetInsufficient) {
		t.Fatalf("expected insufficient resources, got %v", err)
	}
	if publicBudgetError(errors.New("private calculation details")) != nil {
		t.Fatal("unexpected public reason")
	}
}
