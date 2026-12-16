package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/portable"
	"planar/internal/raster"
	"planar/internal/rulesource"
)

const inventoryRules = `
[stat.basic.strength]
default = 14
[stat.hp]
resource = true
default = { formula = "80 + stat.basic.strength" }

[action.weapon.attack]
[action.weapon.attack.hit]
roll = "1d20"
[action.weapon.attack.damage]
roll = "dice(source.damage) + source.grip.bonus"

[effect.ring_strength]
application = ['equipment', 'character', 'action', 'area']
target = "stat.basic.strength"
formula = "target + 2"
[effect.direct]
application = ['equipment', 'character', 'action', 'area']
target = "stat.basic.strength"
formula = "target + actor.trained"
[effect.runic_accuracy]
application = ['equipment', 'character', 'action', 'area']
target = "action.weapon.attack.hit.roll"
scope = "source"
formula = "target + 1"
[effect.broken]
application = ['equipment', 'character', 'action', 'area']
target = "stat.basic.strength"
formula = "target / 0"

[object.ring]
effects = ["effect.ring_strength"]
[object.runic_sword]
effects = ["effect.runic_accuracy"]
actions = ["action.weapon.attack", "action.weapon.attack.hit"]
damage = "1d8"
grip.bonus = 2
[object.sword]
actions = ["action.weapon.attack"]
damage = "1d6"
grip.bonus = 0
[object.broken]
effects = ["effect.broken"]
`

const inventoryHero = `
# Hero declaration
[character.hero]
name = "Hero"
trained = 1
effects = ["effect.direct"]
actions = ["action.weapon.attack.hit"]

[character.hero.stat.basic.strength]
base = 15
[character.hero.stat.hp]
current = 85

[[character.hero.inventory]]
id = "ring-1"
object = "object.ring"
equipped = true

[[character.hero.inventory]]
id = "ring-2"
object = "object.ring"
equipped = false

[[character.hero.inventory]]
id = "runic-1"
object = "object.runic_sword"
equipped = true
grip.bonus = 3

[[character.hero.inventory]]
id = "runic-2"
object = "object.runic_sword"

[[character.hero.inventory]]
id = "steel"
object = "object.sword"
equipped = true

[[character.hero.inventory]]
id = "broken"
object = "object.broken"
`

func sessionEffectiveHero(t *testing.T, session *Session, expected int64) (EffectiveRegistry, EffectiveCharacter) {
	t.Helper()
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		t.Fatal(err)
	}
	instance := session.CharacterInstances["hero"]
	state := mustEffectiveCharacter(t, instance, nil, registry)
	if instance.ID != "hero" || !instance.Persistent || len(instance.Inventory) != 6 || state.StatValues["stat.basic.strength.base"] != int64(15) ||
		state.Stats["basic.strength"] != defs.IntegerStatValue(expected) || state.Resources["hp"] != (EffectiveResource{Initial: defs.IntegerStatValue(80 + expected), Current: defs.IntegerStatValue(85)}) {
		t.Fatalf("unexpected hero: %+v, stats %+v, resources %+v", instance, state.StatValues, state.Resources)
	}
	return registry, state
}

func TestRulesetV04InventoryCommandsAndRestart(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Inventory"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	files := map[string]string{"rules.toml": inventoryRules, "hero.toml": inventoryHero}
	status, body := rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/preview", gm, files, nil)
	if status != http.StatusOK {
		t.Fatalf("preview %d: %s", status, body)
	}
	var preview definitionPreviewResponse
	if err := json.Unmarshal(body, &preview); err != nil {
		t.Fatal(err)
	}
	values := url.Values{"expectedRevision": {fmt.Sprint(preview.RegistryRevision)}, "digest": {preview.Digest}, "key": {"inventory"}}
	status, body = rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/apply", gm, files, values)
	if status != http.StatusOK {
		t.Fatalf("apply %d: %s", status, body)
	}
	sessionEffectiveHero(t, server.sessions[gm["session"]], 18)
	gmWS := dialRaw(t, host.URL, gm)
	defer gmWS.Close()
	read(t, gmWS, "campaignSnapshot")
	playerWS := dialRaw(t, host.URL, player)
	defer playerWS.Close()
	read(t, playerWS, "campaignSnapshot")
	cmd := Command{Type: "characterItemEquip", Client: "equip", Seq: 1, CharacterID: "hero", ItemID: "ring-2", Equipped: boolPointer(true)}
	writeCharacterCommand(t, playerWS, cmd)
	if err := ackError(t, read(t, playerWS, "ack")); !strings.Contains(err, "access denied") {
		t.Fatalf("unauthorized equipment change: %s", err)
	}
	writeCharacterCommand(t, gmWS, cmd)
	if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	writeCharacterCommand(t, gmWS, cmd)
	if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	server.mu.Lock()
	sessionEffectiveHero(t, server.sessions[gm["session"]], 20)
	server.mu.Unlock()
	cmd.Seq, cmd.ItemID = 2, "broken"
	writeCharacterCommand(t, gmWS, cmd)
	if issue := ackError(t, read(t, gmWS, "ack")); !strings.Contains(issue, "division by zero") {
		t.Fatalf("invalid equip: %s", issue)
	}
	for i, item := range []string{"ring-1", "ring-2", "runic-1"} {
		cmd.Seq, cmd.ItemID, cmd.Equipped = uint64(3+i), item, boolPointer(false)
		writeCharacterCommand(t, gmWS, cmd)
		if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
			t.Fatal(issue)
		}
	}
	reloaded, err := openTestServer(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.stop()
	session := reloaded.sessions[gm["session"]]
	_, state := sessionEffectiveHero(t, session, 16)
	expected := []ActionSource{{"weapon.attack.hit", ""}, {"weapon.attack.damage", "steel"}, {"weapon.attack.hit", "steel"}}
	if !slices.Equal(state.ActionSources, expected) || session.CharacterInstances["hero"].Inventory[5].Equipped {
		t.Fatalf("sources or rollback after reload: %+v", state.ActionSources)
	}
}

func TestRulesetV04InventorySourcesAndZIP(t *testing.T) {
	base := &Session{RegistryRevision: 1, CharacterRevision: 1, CharacterInstances: map[string]CharacterInstance{}, CharacterSources: map[string]CharacterTOMLSource{}}
	makeCandidate := func(entries map[string][]byte) portableImportCandidate {
		t.Helper()
		archive, err := plainArchive(t, entries)
		if err != nil {
			t.Fatal(err)
		}
		opts := portable.ImportOptions{Mode: "replace"}
		if issues, incomplete := diagnosePortableImport(base, archive, opts); len(issues) > 0 || incomplete {
			t.Fatalf("ZIP issues: %+v", issues)
		}
		next, err := buildPortableImportCandidate(t.Context(), base, archive, opts, t.TempDir(), map[string]raster.Asset{}, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	rules := strings.Replace(inventoryRules, `formula = "target + 2"`, `formula = "target + 2"
stack = "unique"`, 1)
	candidate := makeCandidate(map[string][]byte{"rules.toml": []byte(rules), "party/hero.toml": []byte(inventoryHero)})
	session := &Session{RegistryRevision: 1, CharacterRevision: 1, Ruleset: candidate.Ruleset, CharacterInstances: candidate.Characters, CharacterSources: candidate.Sources}
	for _, item := range []string{"ring-2", "runic-2"} {
		if err := runStatCommand(t, session, Command{Type: "characterItemEquip", ItemID: item, Equipped: boolPointer(true)}); err != nil {
			t.Fatal(err)
		}
	}
	registry, state := sessionEffectiveHero(t, session, 18)
	for _, tc := range []struct {
		action, source string
		want           int64
	}{
		{"hit", "", 5}, {"hit", "runic-1", 6}, {"hit", "runic-2", 6}, {"hit", "steel", 5},
		{"damage", "runic-1", 8}, {"damage", "runic-2", 7}, {"damage", "steel", 5},
	} {
		choice := ActionSource{"weapon.attack." + tc.action, tc.source}
		if !slices.Contains(state.ActionSources, choice) {
			t.Fatalf("missing %+v", choice)
		}
		rng := &deterministicDiceRNG{values: []int{4}, failAt: -1}
		frame, err := session.Ruleset.characterActionFrame(session.CharacterInstances["hero"], registry, choice, nil, rng)
		if err != nil {
			t.Fatal(err)
		}
		result, err := frame.Evaluate(frame.Locals["roll"])
		if err != nil || result.scalar() != tc.want {
			t.Fatalf("%+v: %v %v", choice, result, err)
		}
	}
	if err := runStatCommand(t, session, Command{Type: "characterItemEquip", ItemID: "runic-2", Equipped: boolPointer(false)}); err != nil {
		t.Fatal(err)
	}
	hero := session.CharacterInstances["hero"]
	if _, err := session.Ruleset.characterActionFrame(hero, registry, ActionSource{"weapon.attack.hit", "runic-2"}, nil, nil); err == nil {
		t.Fatal("unequipped source accepted")
	}
	var packed bytes.Buffer
	if err := ExportPortablePackage(t.Context(), snapshotPortableExport(session), t.TempDir(), false, &packed); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, packed.Bytes())
	saved := files[CharacterTOMLFileName("hero")]
	if !bytes.Contains(saved, []byte("[[character.hero.inventory]]")) || !bytes.Equal(files["party/hero.toml"], []byte(inventoryHero)) {
		t.Fatalf("missing saved or authored TOML: %s", saved)
	}
	restored := makeCandidate(files)
	registry, _ = sessionEffectiveHero(t, &Session{Ruleset: restored.Ruleset, CharacterInstances: restored.Characters}, 18)
	got := restored.Characters["hero"]
	if !got.Inventory[1].Equipped || got.Inventory[3].Equipped || got.Inventory[2].ID != "runic-1" || got.Inventory[2].ObjectID != "runic_sword" {
		t.Fatalf("ZIP lost inventory: %+v", got.Inventory)
	}
	// Changes to an imported nested save keep comments and array table order.
	savedSession := &Session{RegistryRevision: 1, CharacterRevision: 1, Ruleset: restored.Ruleset, CharacterInstances: restored.Characters, CharacterSources: restored.Sources}
	origin := savedSession.CharacterSources["hero"]
	origin.Source = nestedCharacterSaveHeader + inventoryHero
	savedSession.CharacterSources["hero"] = origin
	if err := runStatCommand(t, savedSession, Command{Type: "characterItemEquip", ItemID: "runic-2", Equipped: boolPointer(true)}); err != nil {
		t.Fatal(err)
	}
	edited, err := CurrentCharacterTOML(savedSession, "hero")
	if err != nil || !bytes.Contains(edited, []byte("# Hero declaration\n")) || !bytes.Contains(edited, []byte("equipped = true\nid = \"runic-2\"")) {
		t.Fatalf("nested source edit: %s %v", edited, err)
	}
	// Legacy ATLAS artwork overrides still have a portable representation.
	got = WithAvatarOverride(got, "")
	flat, err := EncodeCharacterTOML(got, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeCharacterTOML(flat, nil, registry)
	if err != nil || decoded.AvatarAssetID == nil || !decoded.Inventory[1].Equipped || !rulesource.EqualRulesetFields(decoded.V04, hero.V04) {
		t.Fatalf("extended saved instance round-trip: %+v %v", decoded, err)
	}
}

func TestRulesetV04MaterializeExistingDeclaration(t *testing.T) {
	snapshot, err := ParseRulesetTOML([]byte(inventoryRules + inventoryHero))
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{Ruleset: snapshot, CharacterInstances: map[string]CharacterInstance{}}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		t.Fatal(err)
	}
	cmd := Command{CharacterDefinitionID: "hero"}
	hero, err := createCharacterInstance(session, cmd, registry)
	if err != nil || hero.ID != "hero" || !hero.Persistent || len(hero.Inventory) != 6 {
		t.Fatalf("materialize installed declaration: %+v %v", hero, err)
	}
	session.CharacterInstances[hero.ID] = hero
	if _, err := createCharacterInstance(session, cmd, registry); err == nil {
		t.Fatal("same character ID was created twice")
	}
}

func TestRulesetSheetDefaults(t *testing.T) {
	files := map[string]string{
		"sheet.toml": `[sheet]
 default_tab = "checks"
 tab_order = ["stats", "actions", "checks", "effects"]
 [sheet.tabs.checks]
 name = "Checks"
 `,
		"stats.toml": `[stat.dis]
 default = false
 ui.tab = "effects"
 ui.visibility = "conditional"
 ui.visible_when = "stat.dis == true"
 [stat.slots]
 default = 3
 resource = true
 ui.visibility = "conditional"
 ui.visible_when = "stat.slots > 0 OR stat.slots.current > 0"
 `,
		"actions.toml": `[action.checks]
 name = "Checks"
 ui.tab = "checks"
 ui.section = "Skills"
 [action.checks.climb]
 roll = "1d20"
 ui.order = 2
 `,
	}
	s, err := CompileRulesetFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	layout, entries := s.sheetForCharacter(s.Registry.Stats, s.Registry.Actions)
	if layout == nil || layout.DefaultTab != "checks" || entries["action:checks.climb"].Tab != "checks" || entries["action:checks.climb"].Order != 2 {
		t.Fatalf("incorrect metadata: %+v %+v", layout, entries)
	}
	effective := EffectiveCharacter{StatValues: map[string]any{"stat.dis": false, "stat.slots": int64(3), "stat.slots.current": int64(0)}}
	visible := s.sheetVisibility(entries, effective)
	if visible["stat:dis"] || !visible["stat:slots"] {
		t.Fatalf("incorrect visibility: %v", visible)
	}
	effective.StatValues["stat.dis"] = true
	if !s.sheetVisibility(entries, effective)["stat:dis"] {
		t.Fatal("active disadvantage is hidden")
	}
	if _, ok := s.Registry.statPlan.constants["stat.dis.ui"]; ok {
		t.Fatal("UI leaked into mechanics")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored RulesetSnapshot
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if err = restored.prepareRulesetExpressions(); err != nil {
		t.Fatal(err)
	}
	if restored.sheetPlan == nil || restored.sheetPlan.layout.DefaultTab != "checks" {
		t.Fatal("lost sheet on reload")
	}
	exported, err := ExportRulesetSnapshotTOML(s)
	if err != nil {
		t.Fatal(err)
	}
	round, err := CompileRulesetFiles(map[string]string{"all.toml": string(exported)})
	if err != nil {
		t.Fatal(err)
	}
	if !rulesource.EqualV04Documents(s.v04Document(nil), round.v04Document(nil)) {
		t.Fatal("lost metadata during TOML round trip")
	}
}

func TestRulesetSheetInvalidConditions(t *testing.T) {
	for _, formula := range []string{"1d20 > 1", "stat.missing == true", "1"} {
		_, err := CompileRulesetFiles(map[string]string{"stats.toml": "[stat.dis]\ndefault = false\nui.visibility = 'conditional'\nui.visible_when = '" + formula + "'\n"})
		if err == nil {
			t.Fatalf("accepted invalid visibility formula %q", formula)
		}
	}
}

const computedStatsTOML = `
[stat.basic.strength]
default = 16
bonus = { formula = "floor((value - 10) / 2)" }
[stat.level]
default = 6
[stat.proficiency]
default = { formula = "2 + floor((stat.level - 1) / 4)" }
[stat.athletics]
default = { formula = "actor.stat.basic.strength.bonus" }
trained.score = { formula = "value + stat.proficiency.base" }
ratio = { formula = "value / 3" }
[stat.result]
default = { formula = "stat.athletics.trained.score + stat.athletics.ratio * 3" }
[stat.hp]
default = { formula = "stat.basic.strength.base + 84" }
resource = true
[stat.full]
default = { formula = "stat.hp.current == stat.hp" }
[stat.label]
default = { formula = "actor.name" }
`

func mustEffectiveCharacter(t *testing.T, instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry) EffectiveCharacter {
	t.Helper()
	state, err := EffectiveCharacterState(instance, preset, registry)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func computedStatSession(t *testing.T, source string) (*Session, EffectiveRegistry) {
	t.Helper()
	snapshot, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	hero := NewCharacterInstance("hero", nil)
	hero.Persistent = true
	return &Session{Ruleset: snapshot, RegistryRevision: 1, CharacterRevision: 1,
		CharacterInstances: map[string]CharacterInstance{"hero": hero}}, registry
}

func runStatCommand(t *testing.T, session *Session, cmd Command) error {
	t.Helper()
	cmd.CharacterID = "hero"
	mutation := newCharacterMutation(session)
	err := applyCharacterCommand(session, &Member{GM: true}, "", cmd, mutation)
	if err != nil {
		mutation.rollback()
	}
	return err
}

func TestComputedStatProjectionAndCommands(t *testing.T) {
	session, registry := computedStatSession(t, computedStatsTOML)
	check := func(bonus, score, result, max, current int64) {
		t.Helper()
		instance := session.CharacterInstances["hero"]
		state := mustEffectiveCharacter(t, instance, nil, registry)
		if state.StatValues["stat.basic.strength.bonus"] != bonus || state.Stats["athletics"] != defs.IntegerStatValue(bonus) ||
			state.StatValues["stat.athletics.trained.score"] != score || state.Stats["result"] != defs.IntegerStatValue(result) ||
			state.Stats["proficiency"] != defs.IntegerStatValue(3) || state.Stats["label"] != defs.StringStatValue(instance.Name) ||
			state.StatValues["stat.hp.base"] != max || state.StatValues["stat.hp"] != max ||
			state.StatValues["stat.hp.current"] != current || state.Stats["full"] != defs.BooleanStatValue(max == current) {
			t.Fatalf("unexpected values %#v", state.StatValues)
		}
	}
	check(3, 6, 9, 100, 100)
	set := func(command, id string, n int64) error {
		return runStatCommand(t, session, Command{Type: command, StatID: id, StatValue: statValuePointer(defs.IntegerStatValue(n))})
	}
	if err := set("characterStatSet", "basic.strength", 18); err != nil {
		t.Fatal(err)
	}
	check(4, 7, 11, 102, 100)
	if err := set("characterResourceCurrentSet", "hp", 85); err != nil {
		t.Fatal(err)
	}
	if err := set("characterStatSet", "basic.strength", 12); err != nil {
		t.Fatal(err)
	}
	check(1, 4, 5, 96, 85)
	if err := set("characterStatSet", "athletics", 77); err == nil || !strings.Contains(err.Error(), "computed") {
		t.Fatalf("editing computed base: %v", err)
	}
	if err := set("characterResourceInitialSet", "hp", 77); err == nil || !strings.Contains(err.Error(), "computed") {
		t.Fatalf("editing computed resource base: %v", err)
	}
	instance := session.CharacterInstances["hero"]
	before, err := EncodeCharacterTOML(instance, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		check(1, 4, 5, 96, 85)
	}
	after, err := EncodeCharacterTOML(session.CharacterInstances["hero"], nil, registry)
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("athletics")) {
		t.Fatalf("read changed saved sources: %s, %v", after, err)
	}
	restored, err := DecodeCharacterTOML(after, nil, registry)
	if err != nil || len(restored.Materialized.Stats) != 1 || len(restored.Materialized.ResourceInitial) != 0 || restored.ResourceCurrent["hp"] != defs.IntegerStatValue(85) {
		t.Fatalf("source round trip: %+v, %v", restored, err)
	}
	session.ResourceOverlays = []ResourceOverlayConfig{{StatID: "hp", Enabled: true}}
	display, ok := characterDisplayForConfig(session, registry, "hero")
	if !ok || display.Resources["hp"] != (EffectiveResource{Current: defs.IntegerStatValue(85), Initial: defs.IntegerStatValue(96)}) {
		t.Fatalf("resource overlay: %+v", display)
	}
}

func TestComputedStatBulkEdit(t *testing.T) {
	session, registry := computedStatSession(t, computedStatsTOML)
	instance := session.CharacterInstances["hero"]
	state := mustEffectiveCharacter(t, instance, nil, registry)
	edit := CharacterEditPayload{ExpectedRegistryRevision: 1, ExpectedInstance: &instance, Name: instance.Name,
		Stats: state.Stats, ResourceInitial: map[string]defs.StatValue{"hp": defs.IntegerStatValue(100)},
		ResourceCurrent: map[string]defs.StatValue{"hp": defs.IntegerStatValue(100)}}
	edit.Stats["basic.strength"] = defs.IntegerStatValue(20)
	if err := runStatCommand(t, session, Command{Type: "characterEdit", CharacterEdit: &edit}); err != nil {
		t.Fatal(err)
	}
	instance = session.CharacterInstances["hero"]
	if len(instance.Materialized.Stats) != 1 || len(instance.Materialized.ResourceInitial) != 0 || instance.ResourceCurrent["hp"] != defs.IntegerStatValue(100) {
		t.Fatalf("effective values leaked into sources: %+v", instance)
	}
	edit.Stats = mustEffectiveCharacter(t, instance, nil, registry).Stats
	edit.Stats["athletics"] = defs.IntegerStatValue(99)
	edit.ResourceInitial["hp"] = defs.IntegerStatValue(104)
	if err := runStatCommand(t, session, Command{Type: "characterEdit", CharacterEdit: &edit}); err == nil || !strings.Contains(err.Error(), "computed") {
		t.Fatalf("bulk computed override: %v", err)
	}
}

func TestComputedStatGraphValidationAndReload(t *testing.T) {
	for _, src := range []string{
		"[stat.a]\ndefault={formula='stat.b.score'}\n[stat.b]\ndefault={formula='stat.a.base'}\nscore={formula='value'}",
		"[stat.a]\ndefault=0\nx={formula='actor.stat.a.y'}\ny={formula='stat.a.x'}",
	} {
		if _, err := ParseRulesetTOML([]byte(src)); err == nil || !strings.Contains(err.Error(), "cyclic") {
			t.Fatalf("cycle accepted: %v", err)
		}
	}
	session, registry := computedStatSession(t, computedStatsTOML)
	updated, err := ParseRulesetTOML([]byte(strings.Replace(computedStatsTOML, "+ 84", "+ 94", 1)))
	if err != nil {
		t.Fatal(err)
	}
	changes, err := prepareDefinitionCharacters(session, updated, emptyCampaignRegistry())
	if err != nil || changes["hero"].ResourceCurrent["hp"] != defs.IntegerStatValue(100) || len(session.CharacterInstances["hero"].ResourceCurrent) != 0 {
		t.Fatalf("ruleset replacement changed or refilled live state: %+v %v", changes, err)
	}
	data, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	var restored Session
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	loaded, err := MergeDefinitionRegistries(sessionRegistries(&restored))
	if err != nil {
		t.Fatal(err)
	}
	got := mustEffectiveCharacter(t, restored.CharacterInstances["hero"], nil, loaded)
	want := mustEffectiveCharacter(t, session.CharacterInstances["hero"], nil, registry)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("reloaded graph produced different values")
	}
}

func TestComputedStatResourceImportAndReset(t *testing.T) {
	const rules = "[stat.hp]\nresource=true\ndefault=100"
	session, registry := computedStatSession(t, rules)
	archive := portableImportArchive{Ruleset: map[string]string{"stats.toml": strings.ReplaceAll(rules, "100", "120")}}
	candidate, err := buildPortableImportCandidate(context.Background(), session, archive, portable.ImportOptions{Mode: "replace"}, t.TempDir(), nil, nil, true)
	if err != nil || candidate.Characters["hero"].ResourceCurrent["hp"] != defs.IntegerStatValue(100) {
		t.Fatalf("ZIP replacement changed implicit current: %+v, %v", candidate.Characters, err)
	}
	if err := runStatCommand(t, session, Command{Type: "characterResourceInitialSet", StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(80))}); err != nil {
		t.Fatal(err)
	}
	state := mustEffectiveCharacter(t, session.CharacterInstances["hero"], nil, registry)
	if state.Resources["hp"] != (EffectiveResource{Initial: defs.IntegerStatValue(80), Current: defs.IntegerStatValue(100)}) {
		t.Fatalf("maximum edit changed or clamped current: %+v", state.Resources)
	}
	if err := runStatCommand(t, session, Command{Type: "characterResourceCurrentReset", StatID: "hp"}); err != nil {
		t.Fatal(err)
	}
	if got := mustEffectiveCharacter(t, session.CharacterInstances["hero"], nil, registry).StatValues["stat.hp.current"]; got != int64(80) {
		t.Fatalf("current after explicit reset: %v", got)
	}
}

func TestComputedStatErrorsAndBounds(t *testing.T) {
	const rules = "[stat.denominator]\ndefault=2\n[stat.hp]\ndefault={formula='10 / stat.denominator'}\nresource=true"
	session, registry := computedStatSession(t, rules)
	for _, n := range []int64{0, 3} {
		if err := runStatCommand(t, session, Command{Type: "characterStatSet", StatID: "denominator", StatValue: statValuePointer(defs.IntegerStatValue(n))}); err == nil || !strings.Contains(err.Error(), "stat.hp.default") {
			t.Fatalf("expected formula diagnostic for %d: %v", n, err)
		}
		if state := mustEffectiveCharacter(t, session.CharacterInstances["hero"], nil, registry); state.StatValues["stat.hp"] != int64(5) {
			t.Fatal("failed edit changed source data")
		}
	}
	if _, err := ParseRulesetTOML([]byte(rules + "\n[character.hero.stat.hp]\ncurrent='85'")); err == nil {
		t.Fatal("accepted wrong current type for inferred computed maximum")
	}
	if _, err := DecodeCharacterTOML([]byte("schema_version=1\n[character]\nid='hero'\nname='Hero'\npersistent=true\nmaterialized=true\n[character.resource_initial]\nhp=20"), nil, registry); err == nil || !strings.Contains(err.Error(), "computed") {
		t.Fatalf("imported editable copy of computed base: %v", err)
	}
}

func TestComputedStatResourceDependencies(t *testing.T) {
	const rules = `[stat.settings]
default = "visible"
profile."sides.count" = 8
unused = { formula = "1 / 0" }
[stat.bonus]
default = 2
part = { formula = 'value * stat.settings.profile."sides.count"' }
[stat.hp]
resource = true
default = { formula = "actor.stat.bonus.part" }
`
	session, registry := computedStatSession(t, rules)
	hero := session.CharacterInstances["hero"]
	if _, err := EffectiveCharacterState(hero, nil, registry); err == nil || !strings.Contains(err.Error(), "stat.settings.unused") {
		t.Fatalf("missing diagnostic for sheet: %v", err)
	}
	session.ResourceOverlays = []ResourceOverlayConfig{{StatID: "hp", Enabled: true}}
	display, ok := characterDisplayForConfig(session, registry, hero.ID)
	if !ok || display.Resources["hp"].Initial != defs.IntegerStatValue(16) {
		t.Fatalf("unrelated field blocked resource overlay: %+v", display)
	}
}
