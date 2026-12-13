package server

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	defs "planar/internal/definition"
)

func selfContainedTOMLRegistry() CampaignRegistry {
	integerDefault := defs.IntegerStatValue(0)
	numberDefault := defs.NumberStatValue(1.5)
	booleanDefault := defs.BooleanStatValue(false)
	stringDefault := defs.StringStatValue("")
	return CampaignRegistry{
		Stats: map[string]defs.StatDefinition{
			"strength_mod": {ID: "strength_mod", Name: "Strength modifier", Type: defs.StatTypeInteger, Default: &integerDefault},
			"speed":        {ID: "speed", Name: "Speed", Type: defs.StatTypeNumber, Default: &numberDefault},
			"alive":        {ID: "alive", Name: "Alive", Type: defs.StatTypeBoolean, Default: &booleanDefault},
			"заметка.ＧＭ":   {ID: "заметка.ＧＭ", Name: "Заметка", Type: defs.StatTypeString, Default: &stringDefault},
		},
		Actions: map[string]ActionDefinition{
			"bite": {
				ID: "bite", Name: "Укус", Description: "Атака волка", Tags: []string{"attack", "melee"},
				Rolls: []RollSpec{{ID: "attack", Name: "Попадание", Count: 1, Sides: 20, ModifierStat: "strength_mod", ModifierFixed: -1}},
			},
		},
		Presets: map[string]CharacterPresetDefinition{
			"рыжий.волк": {
				ID: "рыжий.волк", Name: "Рыжий волк", Kind: "monster", AvatarAssetID: "avatar-1",
				Stats: map[string]defs.StatValue{
					"strength_mod": defs.IntegerStatValue(2), "speed": defs.NumberStatValue(12.5),
					"alive": defs.BooleanStatValue(false), "заметка.ＧＭ": defs.StringStatValue(""),
				},
				ActionIDs: []string{"bite"},
			},
		},
	}
}

func TestDefinitionsTOMLRoundTripAllKindsAndTypes(t *testing.T) {
	want := selfContainedTOMLRegistry()
	data, err := ExportDefinitionsTOML(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`actions = ['bite']`)) {
		t.Fatalf("TOML actionIds mapping is not explicit:\n%s", data)
	}
	if !bytes.Contains(data, []byte(`'рыжий.волк'`)) || !bytes.Contains(data, []byte(`'заметка.ＧＭ'`)) {
		t.Fatalf("keys requiring quoting were not preserved:\n%s", data)
	}
	got, err := ParseDefinitionsTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip differs\ngot:  %#v\nwant: %#v\nTOML:\n%s", got, want, data)
	}
}

func TestDefinitionsTOMLExportIsCanonicalAcrossMapOrder(t *testing.T) {
	one := selfContainedTOMLRegistry()
	two := CampaignRegistry{Stats: map[string]defs.StatDefinition{}, Actions: map[string]ActionDefinition{}, Presets: map[string]CharacterPresetDefinition{}}
	for _, id := range []string{"заметка.ＧＭ", "alive", "speed", "strength_mod"} {
		two.Stats[id] = defs.CloneStatDefinition(one.Stats[id])
	}
	two.Presets["рыжий.волк"] = clonePresetDefinition(one.Presets["рыжий.волк"])
	two.Actions["bite"] = cloneActionDefinition(one.Actions["bite"])

	first, err := ExportDefinitionsTOML(one)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ExportDefinitionsTOML(two)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("canonical output depends on map insertion order:\n%s\n---\n%s", first, second)
	}
}

func TestRulesetSnapshotTOMLExportRoundTrip(t *testing.T) {
	registry := selfContainedTOMLRegistry()
	for id, preset := range registry.Presets {
		preset.AvatarAssetID = ""
		registry.Presets[id] = preset
	}
	want := RulesetSnapshot{Metadata: RulesetMetadata{ID: "ядро", Name: "Ядро правил", Version: "1.0"}, Registry: RulesetRegistry{Stats: registry.Stats, Actions: registry.Actions, Presets: registry.Presets}}
	data, err := ExportRulesetSnapshotTOML(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Metadata, want.Metadata) || !reflect.DeepEqual(got.Registry, want.Registry) {
		t.Fatalf("ruleset snapshot round trip differs\ngot: %#v\nwant: %#v\n%s", got, want, data)
	}
	if got.Files["ruleset.toml"].Source == "" {
		t.Fatal("parsed ruleset did not retain source TOML")
	}

	withoutMetadata := RulesetSnapshot{Registry: want.Registry}
	data, err = ExportRulesetSnapshotTOML(withoutMetadata)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("[ruleset]")) {
		t.Fatalf("metadata-less ruleset export unexpectedly emitted [ruleset]: %s", data)
	}
}

func TestDefinitionsTOMLRejectsInvalidDocuments(t *testing.T) {
	tests := map[string]string{
		"missing schema": `[stats.hp]
type = "integer"`,
		"wrong schema": `schema_version = 2`,
		"unknown field": `schema_version = 1
[stats.hp]
type = "integer"
typo = true`,
		"duplicate": `schema_version = 1
[stats.hp]
type = "integer"
[stats.hp]
type = "integer"`,
		"invalid stat type": `schema_version = 1
[stats.hp]
type = "object"`,
		"invalid stat value type": `schema_version = 1
[stats.hp]
type = "integer"
[presets.wolf]
name = "Wolf"
[presets.wolf.stats]
hp = true`,
		"missing modifier stat": `schema_version = 1
[actions.bite]
name = "Bite"
[[actions.bite.rolls]]
id = "attack"
name = "Attack"
count = 1
sides = 20
modifier_stat = "strength_mod"`,
		"missing action": `schema_version = 1
[presets.wolf]
name = "Wolf"
actions = ["bite"]`,
		"control in id": "schema_version = 1\n[stats.\"bad\\tkey\"]\ntype = \"integer\"",
	}
	for name, document := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseDefinitionsTOML([]byte(document)); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestDefinitionsTOMLRejectsOversizeInput(t *testing.T) {
	data := []byte("schema_version = 1\n#" + strings.Repeat("x", defs.MaxDefinitionDocumentBytes))
	if _, err := ParseDefinitionsTOML(data); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size error, got %v", err)
	}
}

func TestCompileRulesetFilesMergesFragmentsAndRejectsDuplicateIDs(t *testing.T) {
	core := `schema_version = 1
[stats.strength]
name = "Strength"
type = "integer"
default = 10

[presets.hero]
name = "Hero"
kind = "character"
actions = ["strength_check"]

[presets.hero.stats]
strength = 16
`
	actions := `schema_version = 1
[actions.strength_check]
name = "Strength check"

[[actions.strength_check.rolls]]
id = "check"
name = "Check"
count = 1
sides = 20
modifier_stat = "strength"
`

	snapshot, err := CompileRulesetFiles(map[string]string{"core.toml": core, "actions.toml": actions})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Metadata != (RulesetMetadata{}) || len(snapshot.Files) != 2 || snapshot.Files["core.toml"].Source != core || snapshot.Files["actions.toml"].Source != actions {
		t.Fatalf("unexpected metadata-less ruleset files: %#v", snapshot)
	}
	if snapshot.Registry.Actions["strength_check"].ID == "" || snapshot.Registry.Presets["hero"].Stats["strength"].Integer() != 16 {
		t.Fatalf("fragments were not compiled into one registry: %#v", snapshot.Registry)
	}

	duplicate := actions + `
[stats.strength]
name = "Duplicate strength"
type = "integer"
`
	_, err = CompileRulesetFiles(map[string]string{"core.toml": core, "actions.toml": duplicate})
	var conflict *RulesetDefinitionConflictError
	if !errors.As(err, &conflict) || conflict.Kind != "stat" || conflict.ID != "strength" {
		t.Fatalf("duplicate ID across ruleset files was accepted or misclassified: %v", err)
	}
}

func TestCompileRulesetFilesAllowsEmptyPackageAndRebuildsFromCompleteCandidate(t *testing.T) {
	empty, err := CompileRulesetFiles(map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Files) != 0 || len(empty.Registry.Stats) != 0 || len(empty.Registry.Actions) != 0 || len(empty.Registry.Presets) != 0 {
		t.Fatalf("empty ruleset package is not empty: %#v", empty)
	}

	core := `schema_version = 1
[stats.strength]
name = "Strength"
type = "integer"
`
	oldActions := `schema_version = 1
[actions.strength_check]
name = "Strength check"
`
	current, err := CompileRulesetFiles(map[string]string{"core.toml": core, "actions.toml": oldActions})
	if err != nil {
		t.Fatal(err)
	}
	newActions := strings.Replace(oldActions, "Strength check", "Updated strength check", 1)
	next, err := CompileRulesetFiles(map[string]string{"core.toml": core, "actions-v2.toml": newActions})
	if err != nil {
		t.Fatal(err)
	}
	if next.Registry.Actions["strength_check"].Name != "Updated strength check" {
		t.Fatalf("complete candidate did not rebuild the ruleset: %#v", next.Registry.Actions["strength_check"])
	}
	if _, exists := next.Files["actions.toml"]; exists || next.Files["actions-v2.toml"].Source != newActions {
		t.Fatalf("candidate file set was not replaced atomically: %#v", next.Files)
	}
	if current.Registry.Actions["strength_check"].Name != "Strength check" {
		t.Fatal("building a candidate mutated the current snapshot")
	}
}

func TestRulesetSnapshotWithSourcesReconstructsLegacyManifest(t *testing.T) {
	core := `schema_version = 1
[stats.power]
name = "Power"
type = "integer"

[presets.hero]
name = "Hero"
kind = "character"
actions = ["strike"]

[presets.hero.stats]
power = 3
`
	actions := `schema_version = 1
[actions.strike]
name = "Strike"

[[actions.strike.rolls]]
id = "hit"
name = "Hit"
count = 1
sides = 20
modifier_stat = "power"
`
	legacy, err := CompileRulesetFiles(map[string]string{"core.toml": core, "actions.toml": actions})
	if err != nil {
		t.Fatal(err)
	}
	for name, manifest := range legacy.Files {
		manifest.Source = ""
		legacy.Files[name] = manifest
	}
	if err := ValidateRulesetSnapshot(legacy); err != nil {
		t.Fatalf("legacy source-less manifest should remain readable: %v", err)
	}

	editable, err := RulesetSnapshotWithSources(legacy)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(editable.Files))
	for name, manifest := range editable.Files {
		if manifest.Source == "" {
			t.Fatalf("source was not reconstructed for %q", name)
		}
		files[name] = manifest.Source
	}
	rebuilt, err := CompileRulesetFiles(files)
	if err != nil {
		t.Fatalf("reconstructed files do not compile together: %v", err)
	}
	if !reflect.DeepEqual(rebuilt.Registry, legacy.Registry) {
		t.Fatalf("legacy reconstruction changed registry\ngot: %#v\nwant: %#v", rebuilt.Registry, legacy.Registry)
	}
}

func TestDefinitionGroupsRoundTripAndDiff(t *testing.T) {
	original := selfContainedTOMLRegistry()
	stat := original.Stats["speed"]
	stat.Group = "Атрибуты"
	original.Stats["speed"] = stat
	action := original.Actions["bite"]
	action.Group = "Атаки"
	original.Actions["bite"] = action
	data, err := ExportDefinitionsTOML(original)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("Атрибуты")) || !bytes.Contains(data, []byte("Атаки")) {
		t.Fatalf("group missing from TOML: %s", data)
	}
	roundTrip, err := ParseDefinitionsTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, roundTrip) {
		t.Fatalf("group round trip mismatch: %#v", roundTrip)
	}
	stat.Group = "Изменено"
	if equalStatDefinition(original.Stats["speed"], stat) {
		t.Fatal("changed stat group considered equal")
	}
	action.Group = "Изменено"
	if equalActionDefinition(original.Actions["bite"], action) {
		t.Fatal("changed action group considered equal")
	}
	stat.Group = strings.Repeat("x", defs.MaxDefinitionNameRunes+1)
	if err := defs.ValidateStatDefinition(stat); err == nil {
		t.Fatal("oversized stat group accepted")
	}
	action.Group = strings.Repeat("x", defs.MaxDefinitionNameRunes+1)
	if err := validateActionDefinition(action, original.Stats); err == nil {
		t.Fatal("oversized action group accepted")
	}
}
