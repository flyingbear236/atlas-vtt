package server

import (
	"encoding/json"
	"os"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

func TestActionShortcutMetadataFromEditorToCharacterSheet(t *testing.T) {
	session, member := executorSession(t)
	edit := func(shortName string) (RulesetSnapshot, error) {
		name, tags, primary := `"Осмотреть местность"`, `["action.use", "action.inspect"]`, `"action.inspect"`
		return compileMechanicEdits(session.Ruleset, []mechanicDefinitionEdit{{
			Kind: "action", ID: "simple", Fields: []mechanicFieldEdit{
				{Path: []string{"name"}, Value: &name},
				{Path: []string{"short_name"}, Value: &shortName},
				{Path: []string{"tags"}, Value: &tags},
				{Path: []string{"primary_tag"}, Value: &primary},
			},
		}})
	}
	if _, err := edit("123"); err == nil {
		t.Fatal("accepted a non-string short_name")
	}
	var previous *characterSnapshot
	for _, tc := range []struct{ raw, want string }{{`" Осмотр "`, "Осмотр"}, {`"  "`, ""}, {`""`, ""}} {
		next, err := edit(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		session.Ruleset = next
		session.RegistryRevision++
		snapshot, err := buildCharacterSnapshot(session, member, "hero", 1, false, previous)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(snapshot.Actions["simple"])
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		short, present := wire["shortName"].(string)
		if short != tc.want || present != (tc.want != "") || wire["name"] != "Осмотреть местность" || wire["primaryTag"] != "action.inspect" {
			t.Fatalf("unexpected action metadata: %s", data)
		}
		previous = &snapshot
	}
}

func TestMechanicEditsPreserveDefinitionsAndCompileLinkedChanges(t *testing.T) {
	data, err := os.ReadFile("examples/definitions/ruleset-v05-spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	original, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	literal := func(path []string, value string) mechanicFieldEdit {
		return mechanicFieldEdit{Path: path, Value: &value}
	}
	next, err := compileMechanicEdits(original, []mechanicDefinitionEdit{
		{Kind: "action", ID: "molotov", Fields: []mechanicFieldEdit{literal([]string{"area", "radius", "formula"}, `"5"`), literal([]string{"area", "tick_at"}, `"turn_start"`), literal([]string{"area", "retain_on_exit"}, `true`)}},
		{Kind: "effect", ID: "burning", Fields: []mechanicFieldEdit{literal([]string{"apply", "formula"}, `"value - 3"`), literal([]string{"area_defaults", "radius_meters"}, `5.5`), literal([]string{"area_defaults", "color"}, `"#a6d8ad"`), literal([]string{"area_defaults", "duration_ms"}, `12000`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := readManualAreaDefaults(next.Registry.Effects["burning"].Values())
	if err != nil || defaults.RadiusMeters != 5.5 || defaults.DurationMS != 12000 || defaults.Color != "#a6d8ad" {
		t.Fatalf("defaults: %+v %v", defaults, err)
	}
	if !rulesource.EqualRulesetFields(original.Registry.Actions["attack"].V04, next.Registry.Actions["attack"].V04) || !rulesource.EqualRulesetFields(original.Characters["hero"], next.Characters["hero"]) {
		t.Fatal("unrelated definitions changed")
	}
	if _, err = compileMechanicEdits(original, []mechanicDefinitionEdit{{Kind: "effect", ID: "burning", Fields: []mechanicFieldEdit{literal([]string{"apply", "path"}, `"target.stat.missing.current"`)}}}); err == nil {
		t.Fatal("invalid target accepted")
	}
}

func TestAreaDefaultsDoNotChangeRunningMechanics(t *testing.T) {
	before, err := defs.NewRulesetFields(map[string]any{"kind": "modifier", "target": "stat.sight", "formula": "false"})
	if err != nil {
		t.Fatal(err)
	}
	raw := "4.5"
	after, err := editedMechanicFields(before, []mechanicFieldEdit{{Path: []string{"area_defaults", "radius_meters"}, Value: &raw}})
	if err != nil {
		t.Fatal(err)
	}
	if !equalAreaEffectMechanics(before, after) {
		t.Fatal("authoring defaults invalidated running effect")
	}
	raw = `"true"`
	modified, err := editedMechanicFields(after, []mechanicFieldEdit{{Path: []string{"formula"}, Value: &raw}})
	if err != nil {
		t.Fatal(err)
	}
	if equalAreaEffectMechanics(after, modified) {
		t.Fatal("mechanical change was ignored")
	}
}

func TestMechanicEditOrderedAppliesAndCostScope(t *testing.T) {
	original, err := ParseRulesetTOML([]byte(executorRules))
	if err != nil {
		t.Fatal(err)
	}
	apply := `[{ path = "actor.stat.hp.current", formula = "value - 1" }, { path = "actor.stat.hp.current", formula = "value + 2" }]`
	scope, cost := `"always"`, `{ hp = 1 }`
	next, err := compileMechanicEdits(original, []mechanicDefinitionEdit{{Kind: "action", ID: "recover", Fields: []mechanicFieldEdit{{Path: []string{"apply"}, Value: &apply}, {Path: []string{"cost_scope"}, Value: &scope}, {Path: []string{"cost"}, Value: &cost}}}})
	if err != nil {
		t.Fatal(err)
	}
	plan := next.actionPlans["recover"]
	if len(plan.direct.apply) != 2 || plan.costScope != "always" || len(plan.costs) != 1 || !rulesource.EqualRulesetFields(original.Registry.Actions["simple"].V04, next.Registry.Actions["simple"].V04) {
		t.Fatal("incorrect saved definition")
	}
	fields, err := mechanicFieldsView(next.Registry.Actions["recover"].V04.Values(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range fields {
		if len(row.Path) == 1 && row.Path[0] == "apply" {
			if len(row.ApplyEntries) != 2 || row.ApplyEntries[1].Formula != "value + 2" {
				t.Fatalf("editor entries: %+v", row)
			}
			return
		}
	}
	t.Fatal("apply row missing")
}

func TestVisionSourceEdits(t *testing.T) {
	data, err := os.ReadFile("examples/definitions/ruleset-v05-spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	original, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	field := func(key, value string) mechanicFieldEdit {
		return mechanicFieldEdit{Path: []string{key}, Value: &value}
	}
	edit := func(snapshot RulesetSnapshot, fields ...mechanicFieldEdit) (RulesetSnapshot, error) {
		return compileMechanicEdits(snapshot, []mechanicDefinitionEdit{{Kind: "stat", ID: "strength", Fields: fields}})
	}
	next, err := edit(original, field("vision", `"range"`), field("vision_unit", `"ft"`), field("default", "32"))
	if err != nil {
		t.Fatal(err)
	}
	if next.vision.distance != "strength" || next.vision.unit != .3048 {
		t.Fatalf("range: %+v", next.vision)
	}
	for _, invalid := range []mechanicFieldEdit{field("name", `"changed"`), field("default", "-1"), field("vision", `"angle"`), field("vision_unit", `"unknown"`)} {
		if _, err := edit(next, invalid); err == nil {
			t.Fatal("unexpected stat edit", invalid)
		}
	}
	if _, err := edit(original, field("default", "1")); err == nil {
		t.Fatal("edited unrelated stat")
	}
	reset, err := edit(next, mechanicFieldEdit{Path: []string{"vision"}}, mechanicFieldEdit{Path: []string{"vision_unit"}})
	if err != nil || reset.vision.distance != "" {
		t.Fatal("range reset", err)
	}
}
