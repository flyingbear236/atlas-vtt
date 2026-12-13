package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	defs "planar/internal/definition"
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
		strings.Repeat("max(1,", defs.MaxExpressionDepth) + "1" + strings.Repeat(")", defs.MaxExpressionDepth),
		"max(" + strings.Repeat("1,", defs.MaxExpressionNodes) + "1)",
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
	frame := ExpressionFrame{steps: defs.MaxExpressionSteps - 2}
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
	goblin.ResourceCurrent["hp"] = defs.IntegerStatValue(3)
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

func actionExpr(t *testing.T, source string) *Expression {
	t.Helper()
	snapshot, err := ParseRulesetTOML([]byte(fmt.Sprintf("[action.test]\nroll = '1'\nvar.result = %q\n", source)))
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.expressions["action.test.var.result"]
}

func TestRulesetExpressionValues(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"floor((16 - 10) / 2)", "3"}, {"2 + floor((6 - 1) / 4)", "3"}, {"floor(-5/4)", "-2"},
		{"9007199254740993 - 9007199254740992", "1"}, {"(1 / 3) * 3", "1"}, {"1 / 3", "1/3"},
		{"0.1 + 0.2", "3/10"}, {"2.5 * 4", "10"}, {"-1.25 + 0.5", "-3/4"}, {"floor(-2.5)", "-3"}, {"+2.50", "5/2"},
		{"source.weight * 0.5", "3/2"}, {"-9223372036854775808", "-9223372036854775808"}, {"2 + 3 * 4", "14"},
		{"true && !(3 >= 4) && 'abc' != 'abcd'", "true"}, {"false && target.stateless == 0", "false"},
		{"actor.profile.\"custom.key\"", "hello"}, {"source.weapon_group == 'martial'", "true"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			p := actionExpr(t, tc.source)
			f := ExpressionFrame{Bindings: map[string]any{"actor": map[string]any{"profile": map[string]any{"custom.key": "hello"}}, "source.weapon_group": "martial", "source.weight": int64(3)}}
			value, err := f.Evaluate(p)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			switch value.typ {
			case exprNumber:
				got = value.num.RatString()
			case exprText:
				got = value.text
			case exprBool:
				got = fmt.Sprint(value.flag)
			}
			if got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestRulesetExpressionRejectsInvalidPrograms(t *testing.T) {
	for _, source := range []string{"x", "foo(1)", "1 + true", "'bad' * 3", "2 == '2'", "floor(false)", "1d0", "101d6", "dice('0d6')", "1d10001", "stat.missing", "roll.missing", "value", "var.unknown", "[1]", "1;2", "1.1.1", "1.", ".5", "2.5d6", "9223372036854775808.0", "0." + strings.Repeat("0", 50) + "1", "9223372036854775808", "true garbage", "(1", strings.Repeat("(", 60) + "1" + strings.Repeat(")", 60), strings.Repeat("1+", 60) + "1", strings.Repeat(" ", defs.MaxExpressionBytes) + "1"} {
		_, err := ParseRulesetTOML([]byte(fmt.Sprintf("[action.test]\nroll = %q\n", source)))
		if err == nil || !strings.Contains(err.Error(), "action.test.roll") {
			t.Errorf("missing diagnostic for %.80q: %v", source, err)
		}
	}
	for _, source := range []string{
		"[stat.x]\ndefault={formula='1d20'}",
		"[stat.x]\ntype='boolean'\ndefault={formula='2'}",
		"[stat.x]\ndefault={formula='stat.y'}\n[stat.y]\ndefault={formula='stat.x'}",
		"[action.x]\nroll='var.x'\nvar.x='roll + 1'",
		"[stat.s]\ndefault='text'\n[effect.x]\napplication = ['equipment', 'character', 'action', 'area']\ntarget='stat.s'\nformula='target + 1'",
		"[object.x]\ndamage='1d6'\n[action.x]\nroll='source.damage + 1'",
		"[action.x]\nroll='1'\nsuccess='42'",
	} {
		if _, err := ParseRulesetTOML([]byte(source)); err == nil {
			t.Errorf("accepted invalid TOML %s", source)
		}
	}
}

func TestRulesetExpressionRuntimeLimits(t *testing.T) {
	for _, source := range []string{"9223372036854775807 + 1", "-9223372036854775808 / -1", "1 / 0", "1 % 0", "1 / 9223372036854775807 / 9223372036854775807 / 9223372036854775807", "100d6 + 1d6", "source.damage + 1", "dice(source.damage)", "target.stateless"} {
		p := actionExpr(t, source)
		rng := &deterministicDiceRNG{failAt: -1}
		frame := ExpressionFrame{Bindings: map[string]any{"source.damage": "2d90000"}, RNG: rng}
		if _, err := frame.Evaluate(p); err == nil {
			t.Errorf("unexpected success for %s", source)
		}
		if rng.next > defs.MaxDicePerRoll {
			t.Fatal("dice limit exceeded")
		}
	}
	frame := ExpressionFrame{steps: defs.MaxExpressionSteps - 1}
	if _, err := frame.Evaluate(actionExpr(t, "1+2")); err == nil {
		t.Fatal("execution limit ignored")
	}
}

func TestRulesetExpressionExecutionFrame(t *testing.T) {
	source := "[stat.ac]\ndefault=12\n[action.hit]\nroll='1d20 + dice(source.damage) + dice(\"1d8\")'\nvar.twice='roll + roll'\noutcomes=[{id='success',name='Успех',when='var.twice >= target.stat.ac'}]\n[effect.bonus]\napplication = ['equipment', 'character', 'action', 'area']\ntarget='stat.ac'\nformula='target + action.target.stat.ac'"
	s, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored RulesetSnapshot
	if err = json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	s = cloneRulesetSnapshot(restored)
	rng := &deterministicDiceRNG{values: []int{9, 2, 3}, failAt: -1}
	frame := s.actionExpressionFrame("hit", map[string]any{"source.damage": "1d8", "target.stat.ac": int64(12)}, rng)
	success := s.expressions["action.hit.outcomes.0.when"]
	if !success.UsesOptionalTarget || !success.UsesRandom || !slices.Contains(success.Dependencies, "target.stat.ac") {
		t.Fatalf("dependencies: %+v", success)
	}
	pass, err := frame.Evaluate(success)
	if err != nil || !pass.flag {
		t.Fatalf("success: %v %v", pass, err)
	}
	for _, key := range []string{"roll", "var.twice", "roll"} {
		result, err := frame.Evaluate(frame.Locals[key])
		if err != nil {
			t.Fatal(err)
		}
		want := int64(17)
		if key == "var.twice" {
			want *= 2
		}
		if result.num.Num().Int64() != want || rng.next != 3 {
			t.Fatalf("unstable %s: %v draws %d", key, result, rng.next)
		}
	}
	effect := s.expressions["effect.bonus.formula"]
	e := ExpressionFrame{Bindings: map[string]any{"target": int64(2), "action.target.stat.ac": int64(12)}}
	v, err := e.Evaluate(effect)
	if err != nil || v.num.RatString() != "14" || !effect.UsesOptionalTarget {
		t.Fatalf("effect: %v %v", v, err)
	}
}

func TestRulesetExpressionBindingAndLimits(t *testing.T) {
	notEqual := actionExpr(t, "not 1 == 2 and true")
	logic, err := new(ExpressionFrame).Evaluate(notEqual)
	if err != nil || !logic.flag {
		t.Fatalf("boolean precedence: %v %v", logic, err)
	}
	numericAndString := "[stat.n]\ndefault=2\n[stat.s]\ndefault='some text'\n[effect.e]\napplication = ['equipment', 'character', 'action', 'area']\ntarget=['stat.n','stat.s']\n"
	if _, err := ParseRulesetTOML([]byte(numericAndString + "formula='target + 1'")); err == nil {
		t.Fatal("mixed effect targets accepted numeric-only formula")
	}
	s, err := ParseRulesetTOML([]byte(numericAndString + "formula='target'"))
	if err != nil {
		t.Fatal(err)
	}
	e := s.expressions["effect.e.formula"]
	if e.UsesOptionalTarget || !slices.Contains(e.Dependencies, "stat.s") {
		t.Fatalf("effect dependencies: %+v", e)
	}
	f := ExpressionFrame{Bindings: map[string]any{"target": "a"}}
	got, err := f.Evaluate(e)
	if err != nil || got.text != "a" {
		t.Fatalf("polymorphic target: %v %v", got, err)
	}
	balanced := "1"
	for i := 0; i < 8; i++ {
		balanced = "(" + balanced + "+" + balanced + ")"
	}
	if _, err := parseExpression(balanced); err == nil {
		t.Fatal("node budget exceeded without error")
	}
	p := actionExpr(t, "1d8 + 1d8")
	rng := &deterministicDiceRNG{failAt: 1}
	f = ExpressionFrame{RNG: rng}
	if _, err := f.Evaluate(p); err == nil {
		t.Fatal("RNG failure ignored")
	}
	rng.failAt = -1
	if _, err := f.Evaluate(p); err == nil || rng.next != 1 {
		t.Fatal("failed roll retried within the frame")
	}
}

func TestRulesetExpressionSourceReplacement(t *testing.T) {
	s, err := CompileRulesetFiles(map[string]string{"base.toml": "[stat.hp]\ndefault=1", "calc.toml": "[stat.max]\ndefault={formula='stat.hp * 2'}"})
	if err != nil {
		t.Fatal(err)
	}
	live := &Session{Ruleset: s, RegistryRevision: 1, CharacterRevision: 1}
	candidate := cloneLibrarySession(live)
	err = applyLibraryOperation(candidate, libraryRequest{Operation: "deleteFile", Path: "base.toml"})
	if err == nil || !strings.Contains(err.Error(), "stat.hp") {
		t.Fatalf("dangling expression reference: %v", err)
	}
	if live.Ruleset.expressions["stat.max.default"] == nil || live.Ruleset.Registry.Stats["hp"].Default == nil {
		t.Fatal("failed deletion changed live snapshot")
	}
}
