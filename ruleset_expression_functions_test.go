package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestExpressionBuiltins(t *testing.T) {
	for _, tc := range []struct{ formula, want string }{
		{"min(5, 2)", "2"}, {"max(-4, -2)", "-2"},
		{"min(1/3, 0.4) * 3", "1"}, {"MAX(0, 3 - 36)", "0"},
		{"clamp(-1, 5, 95)", "5"}, {"clamp(100, 5, 95)", "95"},
		{"clamp(85, 5, 95)", "85"}, {"clamp(2, 5, 5)", "5"},
		{"abs(-5/4)", "5/4"}, {"abs(0)", "0"},
		{"ceil(-5/4)", "-1"}, {"ceil(5/4)", "2"}, {"ceil(-2)", "-2"},
		{"round(-1.5)", "-2"}, {"round(1.5)", "2"}, {"round(-1.49)", "-1"},
		{"round(1.49)", "1"}, {"round(-0.49)", "0"}, {"round(0.5)", "1"},
		{"floor(-1.25)", "-2"}, {"sqrt(81/16)", "9/4"}, {"sqrt(0)", "0"},
		{"floor(sqrt(2) * 1000)", "1414"}, {"pow(2, -3)", "1/8"},
		{"pow(2/3, 3)", "8/27"}, {"pow(-2, 3)", "-8"},
		{"pow(-2, 63)", "-9223372036854775808"}, {"pow(-1, -99999)", "-1"},
		{"pow(0, 0)", "1"}, {"pow(0, 3)", "0"}, {"pow(9/4, 0.5)", "3/2"},
		{"floor(pow(2, 1.5) * 1000)", "2828"},
		{"mod(7, 3)", "1"}, {"mod(-7, 3)", "-1"}, {"mod(7, -3)", "1"}, {"-7 % 3", "-1"},
		{"if(true, min(5, 4), 99)", "4"}, {"IF(FALSE, 'yes', 'no')", "no"},
		{"if(1 < 2, true, false)", "true"}, {"if(true, if(false, 0, 2), 3)", "2"},
		{"if(false, 1 / 0, 5)", "5"}, {"if(true, 5, source.missing)", "5"},
		{"TRUE AND NOT FALSE", "true"}, {"NOT 1 == 2 AND TRUE", "true"},
		{"FALSE AND (1 / 0 > 0)", "false"}, {"TRUE OR (1 / 0 > 0)", "true"},
		{"TRUE OR TRUE XOR TRUE AND FALSE", "true"},
		{"TRUE XOR TRUE AND FALSE", "true"}, {"TRUE OR TRUE XOR TRUE", "true"},
		{"true XOR false", "true"}, {"true XOR true", "false"},
		{"false XOR true", "true"}, {"false XOR false", "false"},
		{"true XNOR false", "false"}, {"true XNOR true", "true"},
		{"false XNOR true", "false"}, {"false XNOR false", "true"},
		{"false NAND (1 / 0 > 0)", "true"}, {"true NAND false", "true"},
		{"true NAND true", "false"}, {"false NAND false", "true"},
		{"true NOR (1 / 0 > 0)", "false"}, {"false NOR true", "false"},
		{"false NOR false", "true"}, {"true NOR true", "false"},
		{"dice(if(true, '1d1', '1d6'))", "1"},
	} {
		t.Run(tc.formula, func(t *testing.T) {
			frame := ExpressionFrame{RNG: &deterministicDiceRNG{failAt: -1}}
			got, err := frame.Evaluate(actionExpr(t, tc.formula))
			if err != nil {
				t.Fatal(err)
			}
			text := fmt.Sprint(got.scalar())
			if got.typ == exprNumber {
				text = got.num.RatString()
			}
			if text != tc.want {
				t.Fatalf("got %s; want %s", text, tc.want)
			}
		})
	}
}

func TestExpressionBuiltinValidation(t *testing.T) {
	for _, formula := range []string{
		"min()", "min(1)", "min(1, 2, 3)", "max(1,)", "clamp(1, 2)",
		"if(true, 1, 2, 3)", "if(true, 1,)", "if(1, 2, 3)", "if(true, 1, '2')",
		"if(false, 1, true)", "clamp(1, true, 3)", "abs('x')", "sqrt(true)",
		"pow(1, false)", "mod(1, 'x')", "true XOR 1", "1 NAND false", "not 1",
		"if(true, 1, stat.unknown)", "unknown(1,2)",
		strings.Repeat("max(1,", maxExpressionDepth) + "1" + strings.Repeat(")", maxExpressionDepth),
		"max(" + strings.Repeat("1,", maxExpressionNodes) + "1)",
	} {
		_, err := ParseRulesetTOML([]byte(fmt.Sprintf("[action.test]\nroll = '1'\nvar.result = %q\n", formula)))
		if err == nil || !strings.Contains(err.Error(), "action.test.var.result") {
			t.Errorf("invalid formula accepted or missing context: %.80q: %v", formula, err)
		}
	}
	// The skipped branch is still statically validated, including the
	// deterministic restriction, so invalid rulesets cannot hide errors there.
	for _, source := range []string{
		"[stat.test]\ndefault={formula='if(true, 1, 1d6)'}",
		"[stat.test]\ntype='boolean'\ndefault={formula='if(true, 1, 2)'}",
		"[action.test]\nroll=\"if(true, 'a', source.anything)\"",
	} {
		if _, err := ParseRulesetTOML([]byte(source)); err == nil {
			t.Errorf("invalid ruleset accepted: %s", source)
		}
	}
	for _, formula := range []string{
		"clamp(1, 3, 2)", "sqrt(-1)", "pow(-2, 0.5)", "pow(0, -1)",
		"pow(2, 63)", "pow(2, 999999999)", "pow(1/2, 128)",
		"pow(10, -1000.5)", "pow(10, 1000.5)", "mod(1, 0)", "mod(1.5, 2)",
		"abs(-9223372036854775808)", "round(9223372036854775807.5)",
		"max(1, source.bad)", "if(source.bad, 1, 2)", "if(true, source.bad, 1)",
		"if(false, 1, 1 / 0)", "true XOR (1 / 0 > 0)",
	} {
		frame := ExpressionFrame{Bindings: map[string]any{"source.bad": "bad"}}
		if _, err := frame.Evaluate(actionExpr(t, formula)); err == nil {
			t.Errorf("expected runtime error: %s", formula)
		}
	}
}

func TestExpressionBuiltinLazyDiceAndDependencies(t *testing.T) {
	for _, tc := range []struct {
		formula string
		want    int64
		draws   int
	}{
		{"if(true, 1d6, 100d6)", 3, 1},
		{"if(false, dice(source.missing), 7)", 7, 0},
		{"if(true, 7, 100d6)", 7, 0},
		{"if(1d6 > 1, 1d6, 100d6)", 3, 2},
		{"max(1d6, 1d6)", 3, 2},
		{"if(false NAND (100d6 > 0), 7, 8)", 7, 0},
		{"if(true NOR (100d6 > 0), 7, 8)", 8, 0},
	} {
		rng := &deterministicDiceRNG{values: []int{2}, failAt: tc.draws}
		p := actionExpr(t, tc.formula)
		frame := ExpressionFrame{RNG: rng}
		for i := 0; i < 2; i++ {
			got, err := frame.Evaluate(p)
			if err != nil || got.typ != exprNumber || got.num.Cmp(exprInteger(tc.want).num) != 0 || rng.next != tc.draws {
				t.Fatalf("%s: value=%v error=%v draws=%d", tc.formula, got, err, rng.next)
			}
		}
	}
	p := actionExpr(t, "if(true, 1, max(target.stateless, 1d6))")
	if !p.UsesRandom || !p.UsesOptionalTarget || !slices.Contains(p.Dependencies, "target.stateless") {
		t.Fatalf("conditional dependencies lost: %+v", p)
	}
	// Preview guards must see dice/roll references even inside the third argument.
	if !previewContainsDice(p.root) {
		t.Fatal("preview missed a nested die")
	}
	p = actionExpr(t, "clamp(1, 0, if(true, 10, roll))")
	if !previewNeedsRollValue(p.root) {
		t.Fatal("preview missed a nested roll reference")
	}
	frame := ExpressionFrame{steps: maxExpressionSteps - 2}
	if _, err := frame.Evaluate(actionExpr(t, "clamp(1, 0, 10)")); err == nil {
		t.Fatal("function arguments bypassed the execution limit")
	}
}

func TestExpressionBuiltinsActionExecution(t *testing.T) {
	session, member := executorSession(t)
	old := `roll = "dice(source.damage)"
message = "Damage {roll}"
apply = { path = "target.stat.hp.current", formula = "value - roll" }`
	newAction := `roll = "if(TRUE, dice(source.damage), 1d100)"
var.alive = "stat.hp.current > 0 AND target.stat.hp.current > 0"
var.chance = "clamp(85 + stat.strength.bonus, 5, 95)"
var.absorbed = "min(floor(roll * 0.15), 2)"
var.damage = "max(0, roll - var.absorbed)"
outcomes = [{ id = "success", name = "Успех", when = "var.alive AND var.chance >= 85", message = "Damage {var.damage}", apply = { path = "target.stat.hp.current", formula = "max(0, value - var.damage)" } }]`
	source := strings.Replace(executorRules, old, newAction, 1)
	if source == executorRules {
		t.Fatal("test fixture changed")
	}
	snapshot, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	session.Ruleset = snapshot
	goblin := session.CharacterInstances["goblin"]
	goblin.ResourceCurrent["hp"] = IntegerStatValue(3)
	session.CharacterInstances["goblin"] = goblin
	rng := &deterministicDiceRNG{values: []int{6}, failAt: 1}
	out, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "weapon.damage", SourceID: "blade", Target: &ActionInstanceRef{CharacterID: "goblin"}}, rng)
	if err != nil {
		t.Fatal(err)
	}
	if !hasTestOutcome(out.Outcomes, "success") || out.Roll == nil || out.Roll.Total != 7 || rng.next != 1 || out.Variables["var.alive"] != true || out.Variables["var.damage"] != int64(6) || !slices.Contains(out.Messages, "Damage 6") {
		t.Fatalf("unexpected result: %+v", out)
	}
	if out.Plan == nil || out.Plan.replacements["goblin"].ResourceCurrent["hp"].Integer() != 0 {
		t.Fatalf("damage was not clamped to zero: %+v", out.Plan)
	}
	if session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 3 {
		t.Fatal("action calculation mutated the live character")
	}
}

func TestExpressionBuiltinsStatAndEffectContexts(t *testing.T) {
	snapshot, err := ParseRulesetTOML([]byte(`
[stat.hp]
default = 30
resource = true
[stat.alive]
default = { formula = "stat.hp.current > 0 AND TRUE" }
[stat.label]
default = { formula = "if(stat.alive, 'alive', 'dead')" }
[effect.burning]
application = ['equipment', 'character', 'action', 'area']
kind = "periodic"
apply = { path = "target.stat.hp.current", formula = "max(0, value - source.damage)" }
[effect.healing]
application = ['equipment', 'character', 'action', 'area']
kind = "periodic"
apply = { path = "target.stat.hp.current", formula = "min(stat.hp, value + source.healing)" }
[effect.polymorphic]
application = ['equipment', 'character', 'action', 'area']
target = ["stat.hp", "stat.label"]
formula = "if(true, target, target)"
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key      string
		bindings map[string]any
		want     any
	}{
		{"stat.alive.default", map[string]any{"stat.hp.current": int64(0)}, false},
		{"stat.label.default", map[string]any{"stat.alive": false}, "dead"},
		{"effect.burning.apply.formula", map[string]any{"value": int64(3), "source.damage": int64(5)}, int64(0)},
		{"effect.healing.apply.formula", map[string]any{"value": int64(28), "stat.hp": int64(30), "source.healing": int64(5)}, int64(30)},
		{"effect.polymorphic.formula", map[string]any{"target": int64(5)}, int64(5)},
		{"effect.polymorphic.formula", map[string]any{"target": "dead"}, "dead"},
	} {
		frame := ExpressionFrame{Bindings: tc.bindings}
		got, err := frame.Evaluate(snapshot.expressions[tc.key])
		if err != nil || got.scalar() != tc.want {
			t.Fatalf("%s: got %v, error %v, want %v", tc.key, got, err, tc.want)
		}
	}
	balanced := "1"
	for i := 0; i < 8; i++ {
		balanced = "min(" + balanced + "," + balanced + ")"
	}
	if _, err := parseExpression(balanced); err == nil {
		t.Fatal("multi-argument expressions bypassed the node budget")
	}
}
