package server

import (
	"os"
	"strings"
	"testing"
)

func previewPart(preview ActionPreview, label string) (string, bool) {
	for _, part := range preview.Parts {
		if part.Label == label {
			return part.Value, true
		}
	}
	return "", false
}

func findActionPreview(t *testing.T, list []ActionPreview, actionID string) ActionPreview {
	t.Helper()
	for _, preview := range list {
		if preview.ActionID == actionID && preview.SourceID == "" {
			return preview
		}
	}
	t.Fatalf("missing preview for %s", actionID)
	return ActionPreview{}
}

func TestActionPreviewUpdatesAfterEquipmentAndCondition(t *testing.T) {
	source, err := os.ReadFile("examples/definitions/ruleset-v04-playground.toml")
	if err != nil {
		t.Fatal(err)
	}
	ruleset, err := ParseRulesetTOML(source)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: ruleset.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := decodeNestedCharacter("tester", ruleset.Characters["tester"], registry)
	if err != nil {
		t.Fatal(err)
	}
	show := func() ActionPreview {
		t.Helper()
		state := mustEffectiveCharacter(t, instance, nil, registry)
		return findActionPreview(t, actionPreviewsForSheet(ruleset, instance, state, registry), "lab.skill")
	}
	preview := show()
	if value, ok := previewPart(preview, "Атлетика"); !ok || value != "5" {
		t.Fatalf("equipped rings: %#v", preview)
	}
	if value, ok := previewPart(preview, "Мастерство"); !ok || value != "3" {
		t.Fatalf("enabled mastery: %#v", preview)
	}
	if preview.Parts[0].Label != "1d20" {
		t.Fatalf("dice not symbolic: %#v", preview)
	}
	for i := range instance.Inventory {
		if instance.Inventory[i].ID == "ring-a" || instance.Inventory[i].ID == "ring-b" {
			instance.Inventory[i].Equipped = false
		}
	}
	preview = show()
	if value, ok := previewPart(preview, "Атлетика"); !ok || value != "3" {
		t.Fatalf("unequipped rings: %#v", preview)
	}
	training, ok := instance.V04.Values()["training"].(map[string]any)
	if !ok {
		t.Fatal("missing training context")
	}
	training["ready"] = false
	preview = show()
	if _, ok := previewPart(preview, "Мастерство"); ok {
		t.Fatalf("disabled conditional effect still visible: %#v", preview)
	}
}

func TestActionPreviewDoesNotAssumeSelectedTarget(t *testing.T) {
	source, err := os.ReadFile("examples/definitions/ruleset-v04-playground.toml")
	if err != nil {
		t.Fatal(err)
	}
	ruleset, err := ParseRulesetTOML(source)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: ruleset.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := decodeNestedCharacter("tester", ruleset.Characters["tester"], registry)
	if err != nil {
		t.Fatal(err)
	}
	state := mustEffectiveCharacter(t, instance, nil, registry)
	previews := actionPreviewsForSheet(ruleset, instance, state, registry)
	for _, preview := range previews {
		if preview.ActionID != "weapon.strike.hit" {
			continue
		}
		if !strings.Contains(strings.Join(preview.Notes, " "), "цели") {
			t.Fatalf("target-dependent modifier was silently omitted: %#v", preview)
		}
		return
	}
	t.Fatal("missing weapon action preview")
}

func TestActionPreviewCannotRollIndirectVariable(t *testing.T) {
	access, err := parseExpression("var.surprise")
	if err != nil {
		t.Fatal(err)
	}
	random, err := parseExpression("1d20")
	if err != nil {
		t.Fatal(err)
	}
	frame := ExpressionFrame{Locals: map[string]*Expression{
		"var.surprise": {root: random, Type: exprNumber},
	}}
	if _, err := previewEvalNode(&frame, access); err == nil || !strings.Contains(err.Error(), "rolls are unavailable") {
		t.Fatalf("preview drew a die through var reference: %v", err)
	}
}

func TestActionPreviewKnownAndUnknownConditionalDice(t *testing.T) {
	ruleset, err := ParseRulesetTOML([]byte(`
[stat.adv]
type = "boolean"
default = false
[action.check]
roll = "if(stat.adv, max(1d20, 1d20), 1d20) + 2"
`))
	if err != nil {
		t.Fatal(err)
	}
	root := ruleset.expressions["action.check.roll"].root
	for _, tc := range []struct {
		bindings map[string]any
		want     string
		partial  bool
	}{
		{map[string]any{"stat.adv": false}, "1d20", false},
		{map[string]any{"stat.adv": true}, "2d20kh1", false},
		{nil, "1d20", true},
	} {
		var p ActionPreview
		appendPreviewExpression(&p, root, &ExpressionFrame{Bindings: tc.bindings}, EffectiveRegistry{}, 1)
		if len(p.Parts) != 2 || p.Parts[0].Label != tc.want || (len(p.Notes) > 0) != tc.partial {
			t.Fatalf("unexpected preview for %v: %+v", tc.bindings, p)
		}
	}
}

func TestActionPhasePreviewUsesNestedRollAndKnownModifier(t *testing.T) {
	ruleset, err := ParseRulesetTOML([]byte(`
[stat.bonus]
default = 3
[action.attack]
steps = [
  {id="strike", kind="call", name="Удар", source="none", target="none", commit="each", candidates=[{id="body", action="action.attack_body"}], next="done"},
  {id="done", kind="finish"},
]
[action.attack_body]
call_only = true
steps = [
  {id="hit", kind="roll", name="Попадание", formula="1d20", next="total"},
  {id="total", kind="calculate", type="number", formula="result.hit + stat.bonus", next="done"},
  {id="done", kind="finish"},
]
`))
	if err != nil {
		t.Fatal(err)
	}
	phases := appendActionPhases(nil, ruleset, "attack", EffectiveRegistry{}, map[string]any{"stat.bonus": int64(3)}, "", false)
	if len(phases) != 1 || phases[0].ID != "strike\x00hit" || phases[0].Name != "Попадание" || len(phases[0].Parts) != 2 || phases[0].Parts[0].Label != "1d20" || phases[0].Parts[1].Value != "3" {
		t.Fatalf("expected the child's roll and calculated bonus, got %+v", phases)
	}
}

func TestActionPhasePreviewMarksOnlyTheConditionalPath(t *testing.T) {
	ruleset, err := ParseRulesetTOML([]byte(`
[action.sequence]
steps = [
  {id="check", kind="roll", name="Бипки", formula="1d6", next="branch"},
  {id="branch", kind="branch", cases=[{id="choice", name="Доступно", when="result.check >= 4", next="option"}], otherwise={id="skip",name="Пропуск",next="last"}},
  {id="option", kind="choice", name="Бопки", description="Доступно при результате от четырёх.", options=[{id="yes", name="Да", next="last"}]},
  {id="last", kind="roll", name="Попки", formula="1d4", next="done"},
  {id="done", kind="finish"},
]
`))
	if err != nil {
		t.Fatal(err)
	}
	phases := appendActionPhases(nil, ruleset, "sequence", EffectiveRegistry{}, nil, "", false)
	if len(phases) != 3 || phases[0].Conditional || !phases[1].Conditional || phases[2].Conditional || phases[1].Description != "Доступно при результате от четырёх." {
		t.Fatalf("unexpected conditional phase preview: %+v", phases)
	}
}

func TestReactionRadiusPreviewsQuoteExactCostsAndUnknownDistance(t *testing.T) {
	rules, err := ParseRulesetTOML([]byte(`
[stat.ap]
type = "number"
default = 2.0
resource = true
[action.ambush]
name = "Засада"
target = "select(character)"
roll = "1d20 + round(10 - 20 * (reaction.radius - reaction.min_radius) / (reaction.max_radius - reaction.min_radius)) + if(reaction.active, 2, 0) + reaction.distance"
modes.standard = { name = "Обычный", cost = { ap = "5 - reaction.radius / 5" } }
modes.near = { name = "Ближний", when = "reaction.radius <= 12.5", cost = {} }
reaction = { only = true, trigger = "enter", radius = 20, min_radius = 5, prepare_cost = { ap = "reaction.radius / 5" } }
[character.guard]
name = "Страж"
actions = ["action.ambush"]
`))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rules.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := decodeNestedCharacter("guard", rules.Characters["guard"], registry)
	if err != nil {
		t.Fatal(err)
	}
	state := mustEffectiveCharacter(t, instance, nil, registry)
	preview := findActionPreview(t, actionPreviewsForSheet(rules, instance, state, registry), "ambush")
	if len(preview.ReactionQuotes) != 9 {
		t.Fatalf("quotes: %#v", preview.ReactionQuotes)
	}
	for _, tc := range []struct {
		index                      int
		radius                     float64
		prepare, execute, modifier string
		affordable, near           bool
	}{
		{0, 5, "1", "4", "10", true, true},
		{4, 12.5, "5/2", "5/2", "0", false, true},
		{8, 20, "4", "1", "-10", false, false},
	} {
		q := preview.ReactionQuotes[tc.index]
		if q.Radius != tc.radius || !q.Preparation.CostKnown || len(q.Preparation.Costs) != 1 || q.Preparation.Costs[0].Amount != tc.prepare || q.Preparation.Available == nil || *q.Preparation.Available != tc.affordable {
			t.Fatalf("preparation: %#v", q)
		}
		for _, m := range q.Modes {
			if m.ID == "standard" && (m.Combat == nil || !m.Combat.CostKnown || len(m.Combat.Costs) != 1 || m.Combat.Costs[0].Amount != tc.execute) {
				t.Fatalf("execution: %#v", m)
			}
			if m.ID == "near" && (m.Applicable == nil || *m.Applicable != tc.near) {
				t.Fatalf("near mode: %#v", m)
			}
		}
		if len(q.Result.Parts) != 3 || q.Result.Parts[0].Label != "1d20" || q.Result.Parts[1].Value != tc.modifier || q.Result.Parts[2].Value != "2" || len(q.Result.Notes) == 0 {
			t.Fatalf("result: %#v", q.Result)
		}
	}
}

func TestReactionPreviewFixedAndDefendUseExecutionContext(t *testing.T) {
	rules, err := ParseRulesetTOML([]byte(`
[stat.ap]
type = "integer"
default = 3
resource = true
[action.fixed]
name = "Засада"
target = "select(character)"
roll = "1d20 + reaction.radius"
modes.standard = { name = "Обычный", cost = { ap = "if(reaction.active, 2, 1)" } }
reaction = { only = true, trigger = "enter", radius = 20, prepare_cost = { ap = 1 }, reserve_cost = true }
[action.defend]
name = "Защита"
target = "self"
roll = "1d20 + reaction.distance"
modes.standard = { name = "Обычный", cost = { ap = "if(reaction.active, reaction.distance, 1)" } }
reaction = { only = true, trigger = "defend", visibility = false, prepare_cost = { ap = 1 } }
[character.guard]
name = "Страж"
actions = ["action.fixed", "action.defend"]
`))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rules.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := decodeNestedCharacter("guard", rules.Characters["guard"], registry)
	if err != nil {
		t.Fatal(err)
	}
	state := mustEffectiveCharacter(t, instance, nil, registry)
	previews := actionPreviewsForSheet(rules, instance, state, registry)
	fixed := findActionPreview(t, previews, "fixed").ReactionQuotes
	if len(fixed) != 1 || fixed[0].Radius != 20 || !fixed[0].Preparation.CostKnown || len(fixed[0].Modes) != 1 {
		t.Fatalf("fixed: %#v", fixed)
	}
	m := fixed[0].Modes[0]
	if m.ReserveAvailable == nil || !*m.ReserveAvailable || m.Combat == nil || !m.Combat.CostKnown || len(m.Combat.Costs) != 1 || m.Combat.Costs[0].Amount != "2" {
		t.Fatalf("execution and reservation: %#v", m)
	}
	defend := findActionPreview(t, previews, "defend").ReactionQuotes
	if len(defend) != 1 || defend[0].Radius != 0 || !defend[0].Preparation.CostKnown || len(defend[0].Modes) != 1 || defend[0].Modes[0].Combat == nil || defend[0].Modes[0].Combat.CostKnown || len(defend[0].Result.Notes) == 0 {
		t.Fatalf("defend: %#v", defend)
	}
}
