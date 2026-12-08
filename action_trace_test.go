package main

import (
	"slices"
	"testing"
)

func TestActionTraceCapturesRollAndEffectsWithoutReroll(t *testing.T) {
	session, member := executorSession(t)
	rng := &deterministicDiceRNG{values: []int{10}, failAt: 1}
	result, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "weapon.hit", SourceID: "blade", Target: &ActionInstanceRef{CharacterID: "goblin"}}, rng)
	if err != nil {
		t.Fatal(err)
	}
	trace := result.Trace
	if trace == nil || trace.RollBase != "14" || trace.RollTotal != "15" || trace.RollFormula != "1d20 + stat.strength.bonus" || rng.next != 1 {
		t.Fatalf("incorrect actual trace: %#v, rng=%d", trace, rng.next)
	}
	if !slices.ContainsFunc(trace.Reads, func(row ActionTraceRead) bool { return row.Path == "stat.strength.bonus" && row.Value == "3" }) {
		t.Fatalf("stat dependency missing: %+v", trace.Reads)
	}
	if !slices.ContainsFunc(trace.Effects, func(effect ActionTraceEffect) bool {
		return effect.EffectID == "accurate" && effect.SourceID == "blade" && effect.Before == "14" && effect.After == "15"
	}) {
		t.Fatalf("source-specific effect missing: %+v", trace.Effects)
	}
}

func TestActionTracePrivateToGM(t *testing.T) {
	session, player := executorSession(t)
	data := &actionJournalEntry{ActionEvent: ActionEvent{SceneID: "arena", CharacterID: "hero", ActionID: "simple", Trace: &ActionTrace{RollFormula: "1d20 + hidden"}}}
	audience := audienceForAction(session, &peer{member: player, sceneID: "arena", playerDetails: true})
	projected, ok := audience.project(data)
	if ok && projected.Trace != nil {
		t.Fatalf("trace leaked to player: %v %+v", ok, projected)
	}
	gm := &Member{ID: "gm", GM: true}
	audience = audienceForAction(session, &peer{member: gm, sceneID: "arena"})
	projected, ok = audience.project(data)
	if !ok || projected.Trace == nil {
		t.Fatalf("GM trace hidden: %v %+v", ok, projected)
	}
	audience.peer.playerPreview = true
	projected, ok = audience.project(data)
	if ok && projected.Trace != nil {
		t.Fatal("GM player preview received debug data")
	}
}

func TestActionTraceVariableDiceAndShortCircuit(t *testing.T) {
	snapshot, err := ParseRulesetTOML([]byte(`
[action.test]
roll = "1d6"
var.aim = "1d100"
var.zone_roll = "1d100"
var.zone = "floor((var.zone_roll + 100000 - 31) / 100000)"
outcomes = [
  { id = "success", name = "Успех", when = "var.aim <= 80 && var.zone >= 0" },
  { id = "fail", name = "Неудача" },
]

`))
	if err != nil {
		t.Fatal(err)
	}
	rng := &deterministicDiceRNG{values: []int{9, 22}, failAt: 2}
	frame := snapshot.actionExpressionFrame("test", nil, rng)
	var steps []ActionTraceStep
	frame.observeStep = func(step ActionTraceStep) { steps = append(steps, step) }
	program := snapshot.expressions["action.test.outcomes.0.when"]
	v, err := frame.Evaluate(program)
	if err != nil || !v.flag || rng.next != 2 {
		t.Fatalf("result %v, RNG %d, error %v", v, rng.next, err)
	}
	if _, err := frame.Evaluate(program); err != nil || rng.next != 2 {
		t.Fatal("cached expression re-evaluated")
	}
	if len(steps) != 4 || steps[0].Name != "var.aim" || steps[1].Name != "var.zone_roll" || steps[2].Name != "var.zone" || steps[3].Name != "outcomes.0.when" {
		t.Fatalf("dependency order: %+v", steps)
	}
	if steps[0].Dice[0].Results[0] != 10 || steps[1].Dice[0].Results[0] != 23 || steps[2].Inputs["var.zone_roll"] != "23" || steps[3].Result != "true" {
		t.Fatalf("wrong trace values: %+v", steps)
	}
	if len(steps[3].Checks) != 2 {
		t.Fatalf("missing comparisons: %+v", steps[3])
	}
	rng = &deterministicDiceRNG{values: []int{98}, failAt: 1}
	frame = snapshot.actionExpressionFrame("test", nil, rng)
	steps = nil
	frame.observeStep = func(step ActionTraceStep) { steps = append(steps, step) }
	v, err = frame.Evaluate(program)
	if err != nil || v.flag || rng.next != 1 || len(steps) != 2 || len(steps[1].Checks) != 2 {
		t.Fatalf("short circuit: %+v, %v, %v", steps, v, err)
	}
}
