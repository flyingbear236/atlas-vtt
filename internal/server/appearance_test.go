package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSavedRulesetCanBeReadWithoutAppearancePack(t *testing.T) {
	const source = `
[preset.guard]
name = "Guard"
appearance = { profession = "guard", outfit = "removed.pack:coat" }
`
	files := map[string]string{"ruleset.toml": source}
	if _, err := CompileRulesetFiles(files); err == nil {
		t.Fatal("an unavailable outfit passed authoring validation")
	}
	snapshot, err := compileRulesetFiles(files, false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var restored RulesetSnapshot
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRulesetSnapshot(restored); err != nil {
		t.Fatal(err)
	}
}

func TestAppearanceConstraintsAndMaterialization(t *testing.T) {
	const source = `
[preset.pilot]
name = "Pilot"
[preset.pilot.appearance]
era = "futuristic"
species = "any"
gender = "unspecified"
profession = "pilot"
variation = "auto"
outfit = "atlas.future:open_crown"
`
	snapshot, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	p := snapshot.Registry.Presets["pilot"]
	if !reflect.DeepEqual(previewAppearance(&p), previewAppearance(&p)) {
		t.Fatal("unstable preview")
	}
	a, b := NewCharacterInstance("first", &p), NewCharacterInstance("second", &p)
	if a.Appearance == nil || b.Appearance == nil || a.Appearance.Seed == b.Appearance.Seed {
		t.Fatal("missing individual seeds")
	}
	record := a.Appearance
	if record.Tag("gender") != "female" || record.Tag("species") != "bird" || record.Outfit != "atlas.future:open_crown" || len(record.Packages) != 2 {
		t.Fatalf("incompatible outfit: %+v", record)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	a.Persistent = true
	data, err := EncodeCharacterTOML(a, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := DecodeCharacterTOML(data, nil, registry)
	if err != nil || !reflect.DeepEqual(record, saved.Appearance) {
		t.Fatalf("portrait round trip: %v", err)
	}
	for _, invalid := range []string{
		strings.Replace(source, "unspecified", "male", 1),
		strings.Replace(source, "\"any\"", "[\"bird\", \"unknown\"]", 1),
		strings.Replace(source, "open_crown", "missing", 1),
	} {
		if _, err := ParseRulesetTOML([]byte(invalid)); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
}

func TestAppearanceActionStagesOnlyClothing(t *testing.T) {
	session, member := executorSession(t)
	source := strings.Replace(executorRules, `apply = { path = "actor.stat.hp.current", formula = "value + 3" }`,
		`apply = { path = "actor.appearance.profession", formula = "if(actor.appearance.species == 'orc', 'guard', 'wizard')" }`, 1)
	source += `
[character.hero.appearance]
species = "orc"
era = "medieval"
profession = ["cook","worker","farmer"]
`
	snapshot, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	session.Ruleset = snapshot
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	session.CharacterInstances, err = seedRulesetCharacters(nil, nil, snapshot, registry)
	if err != nil {
		t.Fatal(err)
	}
	before := session.CharacterInstances["hero"].Appearance
	result, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "recover"}, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("action failed: %v", err)
	}
	after := result.Plan.replacements["hero"].Appearance
	if after == nil || after.Tag("profession") != "guard" || before.Tag("profession") == "guard" || session.CharacterInstances["hero"].Appearance != before {
		t.Fatal("appearance change was not staged atomically")
	}
	x, y := before.Choices, after.Choices
	if before.Seed != after.Seed || before.Tag("variation") != after.Tag("variation") || before.Tag("gender") != after.Tag("gender") || !reflect.DeepEqual(x.Skin, y.Skin) || x.Background != y.Background || x.Hair != y.Hair || x.HairShape != y.HairShape {
		t.Fatal("changing clothes changed the character")
	}
}
