package server

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"planar/internal/appearance"
	"planar/internal/portable"
)

func TestCampaignAppearancePackImportAndReuse(t *testing.T) {
	const name = "looks/local.json"
	const source = `{
	  "format":"atlas-appearance-pack","schemaVersion":2,"id":"test.campaign","version":"1.0.0","label":"Campaign",
	  "dependencies":[{"id":"atlas.core","version":"2.0.0"}],
	  "data":{"eras":[{"id":"campaign-era","label":"Campaign era"}],
	    "professions":[{"id":"campaign-role","label":"Campaign role"}],
	    "outfits":[{"id":"coat","label":"Campaign coat","clothes":"atlas.core:none",
	      "tags":{"era":["campaign-era"],"profession":["campaign-role"],"species":["human"]}}]}
	}`
	const rules = `
[preset.local]
name = "Local"
appearance = { outfit = "test.campaign:coat" }
`
	a, err := plainArchive(t, map[string][]byte{name: []byte(source), "rules.toml": []byte(rules), "other.json": []byte(`{"note":"ordinary JSON"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if a.AppearancePacks[name] != source || !reflect.DeepEqual(a.Skipped, []string{"other.json"}) {
		t.Fatal("JSON classification changed")
	}
	base := &Session{Ruleset: RulesetSnapshot{Registry: emptyRulesetRegistry()}}
	opts := portable.ImportOptions{Mode: "selected", SelectedFiles: []string{name, "rules.toml"}}
	result, err := buildPortableImportCandidate(context.Background(), base, a, opts, t.TempDir(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: result.Ruleset.Registry})
	if err != nil {
		t.Fatal(err)
	}
	preset := registry.Presets["local"]
	if record := registry.previewAppearance(&preset); record == nil || record.Outfit != "test.campaign:coat" {
		t.Fatal("ruleset did not resolve the local outfit")
	}
	unrestricted := false
	for i := 0; i < 128; i++ {
		record, err := registry.generateAppearance(map[string]any{}, fmt.Sprint(i))
		if err != nil {
			t.Fatal(err)
		}
		if record.Tag("era") == "campaign-era" && record.Tag("profession") == "campaign-role" {
			unrestricted = true
			break
		}
	}
	if !unrestricted {
		t.Fatal("unrestricted NPC generation missed the local era and profession")
	}
	if err := base.Ruleset.Registry.checkAppearance(map[string]any{"outfit": "test.campaign:coat"}); err == nil {
		t.Fatal("a local pack leaked into a different campaign")
	}
	project := &Session{Ruleset: result.Ruleset, AppearancePacks: result.AppearancePacks}
	export := snapshotPortableExport(project)
	files, _, err := portableExportFiles(&export, false)
	if err != nil || string(files[name]) != source {
		t.Fatalf("export did not preserve the original pack: %v", err)
	}
	ref := fmt.Sprintf(`{"format":"%s","sha256":"%s"}`, appearanceReferenceFormat, appearance.SourceDigest(source))
	retry := portableImportArchive{AppearancePacks: map[string]string{name: ref}}
	if err := retry.prepareAppearance(project, opts); err != nil || retry.projectPacks[name] != source || retry.appearance != project.Ruleset.Registry.appearance {
		t.Fatalf("reuse did not preserve the current catalog: %v", err)
	}
	retry = portableImportArchive{AppearancePacks: map[string]string{name: ref}}
	if err := retry.prepareAppearance(base, opts); err == nil {
		t.Fatal("a file reference resolved outside the authorized campaign")
	}
}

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
	common := EffectiveRegistry{}
	if !reflect.DeepEqual(common.previewAppearance(&p), common.previewAppearance(&p)) {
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
