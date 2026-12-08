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
application = ['equipment', 'character', 'action', 'area']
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
message = "half"
outcomes = [
  { id = "success", name = "Успех", when = "false" },
  { id = "fail", name = "Неудача" },
]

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
	if !hasTestOutcome(out.Outcomes, "fail") || resource("ap").Number() != 1 {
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
		if _, err := run("free"); (reason == errBudgetNotInCombat && !errors.Is(err, reason)) || (reason == errBudgetWrongTurn && err != nil) {
			t.Fatalf("free action: unexpected result %v", err)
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

func TestScopedCostsAndIndependentRefill(t *testing.T) {
	ss, scene, member := budgetFixture(t)
	rules := strings.Replace(budgetRules, `"action.free"]`, `"action.free", "action.mixed", "action.outside", "action.force", "action.scoped_alt", "action.overridden"]`, 1) + `
[stat.sanity]
resource = true
default = 4
[stat.glory]
resource = true
budget = true
cost_scope = "always"
refill = "never"
default = 3
[stat.regen]
resource = true
refill = "turn_end"
default = 3
[action.mixed]
cost = {ap = 0.5, sanity = 1, glory = 1, regen = 1}
message = "mixed"
[action.outside]
cost_scope = "outside_combat"
cost = {glory = 1}
message = "outside"
[action.force]
cost_scope = "always"
cost = {ap = 1}
message = "force"
[action.scoped_alt]
cost = [{ap = 1}, {glory = 99}]
message = "alternative"
[action.overridden]
message = "override"
`
	rs, err := ParseRulesetTOML([]byte(rules))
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
	ss.CombatSettings.Costs = map[string]map[string]float64{"overridden": {"sanity": 1}}
	if err := validateCombatSettings(ss, ss.CombatSettings); err != nil {
		t.Fatal(err)
	}
	run := func(name string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: name}, nil)
	}
	commit := func(name string) {
		t.Helper()
		out, err := run(name)
		if err != nil || out.Plan == nil {
			t.Fatalf("%s: %v", name, err)
		}
		for id, c := range out.Plan.replacements {
			ss.CharacterInstances[id] = c
		}
	}
	check := func(ap float64, sanity, glory, regen int64) {
		t.Helper()
		state, err := characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
		if err != nil {
			t.Fatal(err)
		}
		if state.Resources["ap"].Current.Number() != ap || state.Resources["sanity"].Current.Integer() != sanity || state.Resources["glory"].Current.Integer() != glory || state.Resources["regen"].Current.Integer() != regen {
			t.Fatalf("unexpected resources: %+v", state.Resources)
		}
	}
	commit("mixed")
	check(2.5, 3, 2, 2)
	commit("force")
	check(1.5, 3, 2, 2)
	commit("outside")
	commit("overridden")
	check(1.5, 2, 1, 2)
	if out, err := run("scoped_alt"); !errors.Is(err, errBudgetInsufficient) || out.Plan != nil {
		t.Fatalf("inactive alternative bypass: %v %+v", err, out.Plan)
	}
	ss.EffectTimeDisabled = true
	movementTurn(t, ss, scene, "start")
	if out, err := run("outside"); err != nil || out.Plan != nil {
		t.Fatalf("outside scope charged in combat: %v", err)
	}
	commit("mixed")
	check(1, 1, 0, 1)
	before, _ := json.Marshal(ss.CharacterInstances["runner"])
	if out, err := run("mixed"); !errors.Is(err, errBudgetInsufficient) || out.Plan != nil {
		t.Fatalf("unaffordable mixed action: %v", err)
	}
	after, _ := json.Marshal(ss.CharacterInstances["runner"])
	if string(before) != string(after) {
		t.Fatal("partial debit")
	}
	movementTurn(t, ss, scene, "next")
	check(2.5, 1, 0, 3)
}

func TestInvalidCostScopeAndNonNumericCost(t *testing.T) {
	for _, text := range []string{
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, "cost = {ap = 0.5, mana = 1}\ncost_scope = \"wrong\"", 1),
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, `cost = {effort = 1}`, 1),
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, `cost = {flag = 1}`, 1) + "\n[stat.flag]\nresource = true\ndefault = false\n",
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, `cost = {flag = 1}`, 1) + "\n[stat.flag]\nresource = true\ndefault.formula = \"true\"\n",
	} {
		if _, err := ParseRulesetTOML([]byte(text)); err == nil {
			t.Fatal("invalid cost accepted")
		}
	}
}
