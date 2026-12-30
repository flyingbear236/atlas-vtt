package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"planar/internal/appearance"
	"planar/internal/portable"
)

func TestCampaignAppearancePackImportAndReuse(t *testing.T) {
	const name = "looks/local.json"
	const source = `{
	  "format":"atlas-appearance-pack","schemaVersion":3,"id":"test.campaign","version":"1.0.0","label":"Campaign",
	  "dependencies":[{"id":"atlas.core","version":"3.0.0"}],
	  "geometry":{"clothes":{"coat":"coat"},"templates":{"coat":[["rect",40,180,120,40,"#113355"]]}},
	  "data":{"eras":[{"id":"campaign-era","label":"Campaign era"}],
	    "professions":[{"id":"campaign-role","label":"Campaign role"}],
	    "outfits":[{"id":"coat","label":"Campaign coat","clothes":"coat",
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
	base := &Session{RegistryRevision: 1, CharacterRevision: 1, Ruleset: RulesetSnapshot{Registry: emptyRulesetRegistry()}}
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
	otherLook, err := (EffectiveRegistry{}).generateAppearance(map[string]any{"species": "human", "outfit": "test.campaign:coat"}, "other-campaign")
	if err != nil || otherLook == nil || otherLook.Outfit != "" || otherLook.Tag("species") != "human" {
		t.Fatal("a local pack leaked into a different campaign")
	}
	missingLook, err := registry.generateAppearance(map[string]any{"species": "human", "outfit": "test.campaign:missing"}, "missing-outfit")
	if err != nil || missingLook == nil || missingLook.Outfit != "" || missingLook.Tag("species") != "human" {
		t.Fatalf("missing wardrobe was replaced by another outfit: %+v, %v", missingLook, err)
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

func TestAppearancePacksCanBeInstalledInStages(t *testing.T) {
	const source = `[preset.aura_lab_operator]
name = "Оператор"
appearance = { species = "human", profession = "scientist" }
`
	rules, err := compileRulesetFiles(map[string]string{"lab.toml": source}, false)
	if err != nil {
		t.Fatal(err)
	}
	base := &Session{RegistryRevision: 1, CharacterRevision: 1, Ruleset: rules}
	archive, err := plainArchive(t, map[string][]byte{
		"bandit.json": []byte(wardrobeFixture("bandit")),
		"other.toml":  []byte("[preset.other]\nname = \"Other\"\nappearance = { species = \"missing\" }\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := portable.ImportOptions{Mode: "selected", SelectedFiles: []string{"bandit.json"}}
	if issues, incomplete := diagnosePortableImport(base, archive, opts); len(issues) != 0 || incomplete {
		t.Fatal(issues)
	}
	root := t.TempDir()
	for _, strict := range []bool{false, true} {
		next, err := buildPortableImportCandidate(context.Background(), base, archive, opts, root, nil, nil, strict)
		if err != nil {
			t.Fatal(err)
		}
		if next.AppearancePacks["bandit.json"] == "" || !reflect.DeepEqual(next.Ruleset.Files, rules.Files) || base.Ruleset.Registry.appearance != nil {
			t.Fatal("pack missing, sources changed or live catalog mutated")
		}
		warnings := appendAppearanceWarnings(nil, next.Ruleset)
		if len(warnings) != 1 || warnings[0].File != "lab.toml" || !strings.Contains(warnings[0].Message, "preset.aura_lab_operator") || !strings.Contains(warnings[0].Message, "scientist") {
			t.Fatal(warnings)
		}
		if strict {
			base.Ruleset, base.AppearancePacks = next.Ruleset, next.AppearancePacks
		}
	}
	second := portableImportArchive{AppearancePacks: map[string]string{"scientist.json": wardrobeFixture("scientist")}}
	opts.SelectedFiles = []string{"scientist.json"}
	next, err := buildPortableImportCandidate(context.Background(), base, second, opts, root, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if warnings := appendAppearanceWarnings(nil, next.Ruleset); len(warnings) != 0 || len(next.AppearancePacks) != 2 || next.Ruleset.Files["lab.toml"].Source != source {
		t.Fatal("profession did not resolve with the second pack", warnings)
	}
	base.Ruleset, base.AppearancePacks = next.Ruleset, next.AppearancePacks
	opts.SelectedFiles = []string{"bandit.json", "other.toml"}
	if issues, _ := diagnosePortableImport(base, archive, opts); len(issues) == 0 || !strings.Contains(issues[0].Message, "preset.other") {
		t.Fatal("new TOML bypassed catalog checks", issues)
	}
	if _, err := buildPortableImportCandidate(context.Background(), base, archive, opts, root, nil, nil, true); err == nil {
		t.Fatal("applied invalid TOML alongside a pack")
	}
}

func TestSavedRulesetCanBeReadWithoutAppearancePack(t *testing.T) {
	const source = `
[preset.guard]
name = "Guard"
appearance = { profession = "guard", outfit = "removed.pack:coat" }
`
	files := map[string]string{"ruleset.toml": source}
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
	preset := restored.Registry.Presets["guard"]
	if r := (EffectiveRegistry{}).previewAppearance(&preset); r == nil || r.Outfit != "" {
		t.Fatal("missing wardrobe hid the entire portrait")
	}
}

func wardrobeFixture(name string) string {
	return fmt.Sprintf(`{"format":"atlas-appearance-pack","schemaVersion":3,"id":"test.%[1]s","version":"1.0.0","label":"Wardrobe",
    "dependencies":[{"id":"atlas.core","version":"3.0.0"}],
    "data":{"eras":[{"id":"modern","label":"Modern"}],"professions":[{"id":"%[1]s","label":"Role"}],
    "outfits":[{"id":"coat","label":"Coat","clothes":"coat","tags":{"era":["modern"],"profession":["%[1]s"]}}]},
    "geometry":{"clothes":{"coat":"coat"},"templates":{"coat":[["rect",70,170,80,40,"#113355"]]}}}`, name)
}

func TestWardrobeImportInLobbyAndProject(t *testing.T) {
	old := strings.NewReplacer(
		`"schemaVersion":3`, `"schemaVersion":2`,
		`"version":"3.0.0"`, `"version":"2.0.0"},{"id":"unused.roles","version":"2.0.0"`,
		`"eras":[{"id":"modern","label":"Modern"}],"professions":[{"id":"guard","label":"Role"}],`, "",
		`"modern"`, `"medieval"`,
	).Replace(wardrobeFixture("guard"))
	modern := strings.Replace(wardrobeFixture("soldier"), `"eras":[{"id":"modern","label":"Modern"}],`, "", 1)
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"extra":[`+old+","+modern+`]}`))
	w := httptest.NewRecorder()
	var config appearanceStudioConfig
	if !readStudioConfig(w, req, &config, &config) {
		t.Fatal(w.Body.String())
	}
	stored, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	config, err = savedStudioConfig(stored)
	if err != nil || len(config.Extra) != 2 {
		t.Fatal("wardrobe was lost on reload", err)
	}
	common, err := loadAppearance()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := common.Studio(config.Extra, nil)
	if err != nil {
		t.Fatal(err)
	}
	for era, profession := range map[string]string{"medieval": "guard", "modern": "soldier"} {
		r, err := catalog.Generate(map[string]any{"era": era, "profession": profession}, "preview")
		if err != nil || r.Outfit != "test."+profession+":coat" {
			t.Fatal(era, r, err)
		}
	}
	archive := portableImportArchive{AppearancePacks: map[string]string{"guard.json": old}}
	if err := archive.prepareAppearance(&Session{}, portable.ImportOptions{Mode: "replace"}); err != nil {
		t.Fatal(err)
	}
	if len(activeProjectPacks(archive.projectPacks)) != 1 || archive.projectPacks["guard.json"] != string(config.Extra[0]) {
		t.Fatal("project and lobby imports must produce the same v3 pack")
	}
}

func TestSavedUnsupportedPacksAreInactive(t *testing.T) {
	const old = `{"format":"atlas-appearance-pack","schemaVersion":2,"id":"test.old"}`
	ss := &Session{
		AppearancePacks: map[string]string{"old.json": old},
		LobbyAppearance: json.RawMessage(`{"extra":[` + old + `]}`),
	}
	if err := ss.compileAppearancePacks(); err != nil {
		t.Fatal(err)
	}
	base, err := loadAppearance()
	if err != nil || ss.appearanceRevision() != base.Revision || ss.AppearancePacks["old.json"] != old {
		t.Fatal("obsolete files must stay archived without affecting the active catalog", err)
	}
	archive := portableImportArchive{AppearancePacks: map[string]string{"new.json": old}}
	if err := archive.prepareAppearance(ss, portable.ImportOptions{Mode: "replace"}); err == nil {
		t.Fatal("new upload of an unsupported pack was accepted")
	}
}

func TestCampaignWardrobeSelection(t *testing.T) {
	bandit, soldier := wardrobeFixture("bandit"), json.RawMessage(wardrobeFixture("soldier"))
	original, err := (EffectiveRegistry{}).generateAppearance(map[string]any{"species": "wolf", "age": "teen"}, "wolf")
	if err != nil || original.Outfit != "" {
		t.Fatal(original, err)
	}
	catalog := withAppearancePacks(t, "soldier").Registry.appearance
	dressed, err := catalog.Change(original, "outfit", "test.soldier:coat")
	if err != nil {
		t.Fatal(err)
	}
	ss := &Session{AppearancePacks: map[string]string{"bandit.json": bandit},
		CharacterInstances: map[string]CharacterInstance{"npc": {ID: "npc", Appearance: dressed}, "bare": {ID: "bare", Appearance: original}}}
	apply := func(off []string, want string) {
		t.Helper()
		data, err := json.Marshal(appearanceStudioConfig{Extra: []json.RawMessage{soldier}, Off: off})
		if err != nil {
			t.Fatal(err)
		}
		ss.LobbyAppearance = data
		if err := ss.compileAppearancePacks(); err != nil {
			t.Fatal(err)
		}
		if _, err := ss.refreshAppearances(); err != nil {
			t.Fatal(err)
		}
		if ss.CharacterInstances["bare"].Appearance != original {
			t.Fatal("installing a pack changed a saved portrait")
		}
		r := ss.CharacterInstances["npc"].Appearance
		if r.Tag("profession") != want || (r.Outfit == "") != (want == "") || r.BodyHash != original.BodyHash || r.Seed != original.Seed {
			t.Fatal(r)
		}
	}
	apply([]string{"test.bandit"}, "soldier")
	apply([]string{"test.soldier"}, "bandit")
	apply([]string{"test.bandit", "test.soldier"}, "")
	apply([]string{"test.bandit"}, "soldier")
}

func withAppearancePacks(t *testing.T, names ...string) RulesetSnapshot {
	t.Helper()
	base, err := appearance.Load("")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, name := range names {
		files[name+".json"] = wardrobeFixture(name)
	}
	catalog, err := base.Extend(files)
	if err != nil {
		t.Fatal(err)
	}
	return RulesetSnapshot{Registry: RulesetRegistry{appearance: catalog}}
}

func TestAppearanceConstraintsAndMaterialization(t *testing.T) {
	const source = `
[preset.pilot]
name = "Pilot"
[preset.pilot.appearance]
era = "modern"
species = "any"
gender = "unspecified"
profession = "pilot"
variation = "auto"
outfit = "test.pilot:coat"
`
	base := withAppearancePacks(t)
	pilot := strings.Replace(wardrobeFixture("pilot"), `"tags":{`, `"tags":{"species":["wolf"],"gender":["female"],`, 1)
	catalog, err := base.Registry.appearance.Extend(map[string]string{"pilot.json": pilot})
	if err != nil {
		t.Fatal(err)
	}
	base.Registry.appearance = catalog
	snapshot, err := base.compileFiles(map[string]string{"rules.toml": source}, true)
	if err != nil {
		t.Fatal(err)
	}
	p := snapshot.Registry.Presets["pilot"]
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(registry.previewAppearance(&p), registry.previewAppearance(&p)) {
		t.Fatal("unstable preview")
	}
	a, err := registry.newCharacterInstance("first", &p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := registry.newCharacterInstance("second", &p)
	if err != nil {
		t.Fatal(err)
	}
	if a.Appearance == nil || b.Appearance == nil || a.Appearance.Seed == b.Appearance.Seed {
		t.Fatal("missing individual seeds")
	}
	record := a.Appearance
	if record.Tag("gender") != "female" || record.Tag("species") != "wolf" || record.Outfit != "test.pilot:coat" || len(record.Packages) != 2 {
		t.Fatalf("incompatible outfit: %+v", record)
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
		strings.Replace(source, "\"any\"", "[\"wolf\", \"unknown\"]", 1),
		strings.Replace(source, "test.pilot:coat", "test.pilot:missing", 1),
	} {
		if _, err := base.compileFiles(map[string]string{"rules.toml": invalid}, true); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
}

func TestAppearanceActionStagesOnlyClothing(t *testing.T) {
	session, member := executorSession(t)
	source := strings.Replace(executorRules, `apply = { path = "actor.stat.hp.current", formula = "value + 3" }`,
		`apply = { path = "actor.appearance.profession", formula = "if(actor.appearance.species == 'orc', 'soldier', 'bandit')" }`, 1)
	source += `
[character.hero.appearance]
species = "orc"
era = "modern"
profession = "bandit"
`
	base := withAppearancePacks(t, "bandit", "soldier")
	snapshot, err := base.compileFiles(map[string]string{"rules.toml": source}, true)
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
	if after == nil || after.Tag("profession") != "soldier" || before.Tag("profession") != "bandit" || session.CharacterInstances["hero"].Appearance != before {
		t.Fatal("appearance change was not staged atomically")
	}
	x, y := before.Choices, after.Choices
	if before.Seed != after.Seed || before.Tag("variation") != after.Tag("variation") || before.Tag("gender") != after.Tag("gender") || !reflect.DeepEqual(x.Skin, y.Skin) || x.Background != y.Background || x.Hair != y.Hair || !reflect.DeepEqual(x.Traits, y.Traits) {
		t.Fatal("changing clothes changed the character")
	}
}

func TestBiologyAppearanceTOMLAndAction(t *testing.T) {
	base := withAppearancePacks(t)
	source := strings.Replace(executorRules, `apply = { path = "actor.stat.hp.current", formula = "value + 3" }`,
		`apply = { path = "actor.appearance.age", formula = "if(actor.appearance.age == 'child', 'teen', 'adult')" }`, 1) + `
[character.hero.appearance]
age = "child"
species = "human"
outfit = "none"

[preset.random]
name = "Random"
[preset.random.appearance]
species = ["human", "wolf"]
age = ["teen","adult"]
`
	if _, err := base.compileFiles(map[string]string{"rules.toml": strings.Replace(source, `"teen","adult"`, `"teen","missing"`, 1)}, true); err == nil {
		t.Fatal("missing age accepted")
	}
	rules, err := base.compileFiles(map[string]string{"rules.toml": source}, true)
	if err != nil {
		t.Fatal(err)
	}
	session, member := executorSession(t)
	session.Ruleset = rules
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rules.Registry})
	if err != nil {
		t.Fatal(err)
	}
	session.CharacterInstances, err = seedRulesetCharacters(nil, nil, rules, registry)
	if err != nil {
		t.Fatal(err)
	}
	hero := session.CharacterInstances["hero"]
	copy := registry.duplicateCharacter(hero, "copy", session.Ruleset).Appearance
	if copy == nil || copy.Outfit != "" || copy.Tag("age") != "child" || !reflect.DeepEqual(copy, hero.Appearance) {
		t.Fatal(copy)
	}
	result, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "recover"}, nil)
	if err != nil || result.Plan == nil {
		t.Fatal(err)
	}
	next := result.Plan.replacements["hero"]
	if next.Appearance.Tag("age") != "teen" || next.Appearance.Outfit != "" || hero.Appearance.Tag("age") != "child" || next.Appearance.Seed != hero.Appearance.Seed {
		t.Fatal(next.Appearance)
	}
	data, err := EncodeCharacterTOML(next, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := DecodeCharacterTOML(data, nil, registry)
	if err != nil || !reflect.DeepEqual(next.Appearance, restored.Appearance) {
		t.Fatal("round trip", err)
	}
}
