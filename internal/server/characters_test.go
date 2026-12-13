package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/raster"
)

func TestCharacterMechanicalMaterializationLifecycle(t *testing.T) {
	preset := CharacterPresetDefinition{
		ID: "wolf", Name: "Wolf",
		Stats:     map[string]defs.StatValue{"hp": defs.IntegerStatValue(11), "dex": defs.IntegerStatValue(14)},
		ActionIDs: []string{"bite", "dash"},
	}
	linked := NewCharacterInstance("linked", &preset)
	if linked.Materialized != nil || linked.Name != "Wolf" {
		t.Fatalf("new preset character was unexpectedly materialized: %#v", linked)
	}
	linked.Name = "Personal name"
	linked.Persistent = true
	avatar := "own-avatar"
	linked.AvatarAssetID = &avatar
	if linked.Materialized != nil {
		t.Fatal("independent character fields materialized mechanics")
	}
	preset.Name = "New preset name"
	preset.Stats["hp"] = defs.IntegerStatValue(12)
	preset.ActionIDs = append(preset.ActionIDs, "claw")
	if linked.Name != "Personal name" || mustEffectiveCharacter(t, linked, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}}).Stats["hp"].Integer() != 12 {
		t.Fatal("name or linked mechanics incorrectly followed the preset")
	}
	if len(mustEffectiveCharacter(t, linked, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}}).ActionIDs) != 3 {
		t.Fatal("linked character did not receive preset action")
	}

	edited := MaterializeCharacter(linked, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	edited = WithStatOverride(edited, "hp", defs.IntegerStatValue(3))
	if edited.Materialized.Stats["dex"].Integer() != 14 ||
		!reflect.DeepEqual(edited.Materialized.ActionIDs, []string{"bite", "dash", "claw"}) {
		t.Fatalf("incomplete mechanical snapshot: %#v", edited.Materialized)
	}
	if edited.Materialized.ResourceInitial != nil && len(edited.Materialized.ResourceInitial) != 0 {
		t.Fatal("unexpected resource initial values")
	}
	preset.Stats["dex"] = defs.IntegerStatValue(99)
	preset.ActionIDs = []string{"bite"}
	effective := mustEffectiveCharacter(t, edited, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	if effective.Stats["dex"].Integer() != 14 || len(effective.ActionIDs) != 3 ||
		effective.AvatarAssetID != "own-avatar" || effective.Name != "Personal name" {
		t.Fatalf("materialized character changed with preset: %#v", effective)
	}
	edited = WithActionRemoved(edited, "bite")
	edited = WithActionAdded(edited, "bite")
	if !reflect.DeepEqual(edited.Materialized.ActionIDs, []string{"dash", "claw", "bite"}) {
		t.Fatal("action mutations did not change the independent action set")
	}
	bare := NewCharacterInstance("bare", nil)
	if bare.Materialized == nil || len(bare.Materialized.Stats) != 0 || bare.PresetID != "" {
		t.Fatalf("standalone character mechanics were not initialized: %#v", bare)
	}
}

func TestRulesetPresetRemovalProjectionGuardsGlobals(t *testing.T) {
	preset := CharacterPresetDefinition{ID: "wolf", Name: "Wolf", Stats: map[string]defs.StatValue{"hp": defs.IntegerStatValue(11)}, ActionIDs: []string{"bite"}}
	old := RulesetSnapshot{Registry: RulesetRegistry{
		Stats:   map[string]defs.StatDefinition{"hp": {ID: "hp", Type: defs.StatTypeInteger}},
		Actions: map[string]ActionDefinition{"bite": {ID: "bite", Name: "Bite"}},
		Presets: map[string]CharacterPresetDefinition{"wolf": preset},
	}}
	materialized := MaterializeCharacter(NewCharacterInstance("custom", &preset), &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	materialized.Materialized.Stats["hp"] = defs.IntegerStatValue(3)
	session := &Session{
		Ruleset: old, CampaignDefinitions: emptyCampaignRegistry(),
		CharacterInstances: map[string]CharacterInstance{
			"linked": NewCharacterInstance("linked", &preset),
			"custom": materialized,
		},
	}
	next := cloneRulesetSnapshot(old)
	delete(next.Registry.Presets, "wolf")
	if _, err := prepareDefinitionCharacters(session, next, session.CampaignDefinitions); err == nil {
		t.Fatal("referenced preset removal accepted")
	}
	if session.CharacterInstances["linked"].Materialized != nil || session.CharacterInstances["custom"].Materialized.Stats["hp"].Integer() != 3 {
		t.Fatal("failed removal changed characters")
	}
	removedStat := cloneRulesetSnapshot(old)
	delete(removedStat.Registry.Stats, "hp")
	if _, err := prepareDefinitionCharacters(session, removedStat, session.CampaignDefinitions); err == nil || !strings.Contains(err.Error(), "stat") {
		t.Fatalf("used global stat removal was allowed: %v", err)
	}
	removedAction := cloneRulesetSnapshot(old)
	delete(removedAction.Registry.Actions, "bite")
	if _, err := prepareDefinitionCharacters(session, removedAction, session.CampaignDefinitions); err == nil || !strings.Contains(err.Error(), "action") {
		t.Fatalf("used global action removal was allowed: %v", err)
	}

}

func TestRulesetUsedPresetRemovalRejected(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Preset removal"})
	document := string(testRulesetTOML("delete-test", "1"))
	cut := strings.Index(document, "[presets.wolf]")
	if cut < 0 {
		t.Fatal("fixture missing preset")
	}
	installed := map[string]string{"ruleset.toml": document}
	reduced := map[string]string{"ruleset.toml": document[:cut]}
	base, err := CompileRulesetFiles(installed)
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	session := server.sessions[gm["session"]]
	session.Ruleset = base
	preset := base.Registry.Presets["wolf"]
	linked := NewCharacterInstance("linked", &preset)
	linked.Name = "Unique name"
	linked.Persistent = true
	custom := MaterializeCharacter(NewCharacterInstance("custom", &preset), &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	custom.Materialized.Stats["hp"] = defs.IntegerStatValue(7)
	session.CharacterInstances[linked.ID] = linked
	session.CharacterInstances[custom.ID] = custom
	session.RegistryRevision++
	server.dirty = true
	if err := server.saveLocked(); err != nil {
		server.mu.Unlock()
		t.Fatal(err)
	}
	beforeRevision := session.RegistryRevision
	server.mu.Unlock()

	status, body := rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/preview", gm, reduced, nil)
	if status == http.StatusOK {
		t.Fatalf("used preset removal accepted: %s", body)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if session.RegistryRevision != beforeRevision || session.CharacterInstances["linked"].Materialized != nil || session.Ruleset.Registry.Presets["wolf"].ID != "wolf" {
		t.Fatal("rejected removal modified campaign")
	}

}

func TestCharacterCommandsMaterializeOnlyForMechanics(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	defer fixture.server.mu.Unlock()
	session := fixture.session
	gm := session.Members[session.Keys[fixture.gm["key"]]]
	create := func(tokenName string) string {
		mutation := newCharacterMutation(session)
		err := applyCharacterCommand(session, gm, fixture.sceneA.ID, Command{
			Type: "characterCreate", TokenID: fixture.tokens[tokenName], PresetID: "wolf",
		}, mutation)
		if err != nil {
			t.Fatal(err)
		}
		return mutation.resultCharacterID
	}
	edit := func(command Command) {
		mutation := newCharacterMutation(session)
		if err := applyCharacterCommand(session, gm, fixture.sceneA.ID, command, mutation); err != nil {
			mutation.rollback()
			t.Fatal(err)
		}
	}
	statID := create("wolf1")
	actionAddID := create("wolf2")
	actionRemoveID := create("wolf3")
	independentID := create("wolf4")
	edit(Command{Type: "characterStatSet", CharacterID: statID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(3))})
	edited := session.CharacterInstances[statID]
	if edited.Materialized == nil || edited.Materialized.Stats["dexterity"].Integer() != 15 ||
		!reflect.DeepEqual(edited.Materialized.ActionIDs, []string{"bite"}) {
		t.Fatalf("stat edit did not fully materialize: %#v", edited)
	}
	edit(Command{Type: "characterActionAdd", CharacterID: actionAddID, ActionID: "bite"})
	if session.CharacterInstances[actionAddID].Materialized == nil {
		t.Fatal("action add did not materialize")
	}
	edit(Command{Type: "characterActionRemove", CharacterID: actionRemoveID, ActionID: "bite"})
	removed := session.CharacterInstances[actionRemoveID]
	if removed.Materialized == nil || len(removed.Materialized.ActionIDs) != 0 ||
		removed.Materialized.Stats["hp"].Integer() != 11 {
		t.Fatalf("action removal did not materialize: %#v", removed)
	}
	edit(Command{Type: "characterNameSet", CharacterID: independentID, CharacterName: "Individual wolf"})
	edit(Command{Type: "characterSetPersistent", CharacterID: independentID, Persistent: boolPointer(true)})
	edit(Command{Type: "characterAvatarSet", CharacterID: independentID, AvatarAssetID: stringPointer("avatar")})
	token := fixture.sceneA.Tokens[fixture.tokens["wolf4"]]
	token.OwnerIDs = []string{session.Keys[fixture.alice["key"]]}
	fixture.sceneA.Tokens[token.ID] = token
	unchanged := session.CharacterInstances[independentID]
	if unchanged.Materialized != nil || unchanged.Name != "Individual wolf" ||
		!unchanged.Persistent || unchanged.AvatarAssetID == nil || *unchanged.AvatarAssetID != "avatar" {
		t.Fatalf("independent edits materialized mechanics: %#v", unchanged)
	}
}

func resourceStatDefinition(id string, statType defs.StatType) defs.StatDefinition {
	return defs.StatDefinition{ID: id, Name: id, Type: statType, Kind: defs.StatKindResource}
}

func TestResourceStatTOMLKindAndBackwardCompatibility(t *testing.T) {
	legacy, err := ParseDefinitionsTOML([]byte(`
schema_version = 1

[stats.hp]
name = "HP"
type = "integer"
`))
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Stats["hp"].Kind != "" || legacy.Stats["hp"].IsResource() {
		t.Fatalf("stat without kind changed semantics: %#v", legacy.Stats["hp"])
	}

	compiled, err := CompileRulesetFiles(map[string]string{"resources.toml": `
schema_version = 1

[[stats]]
id = "hp"
name = "HP"
type = "integer"
kind = "resource"
`})
	if err != nil {
		t.Fatal(err)
	}
	if definition := compiled.Registry.Stats["hp"]; definition.Kind != defs.StatKindResource || definition.Type != defs.StatTypeInteger {
		t.Fatalf("resource stat did not compile: %#v", definition)
	}
}

func TestEffectiveResourceCurrentInitialAndScalarTypes(t *testing.T) {
	registry := EffectiveRegistry{
		Stats: map[string]defs.StatDefinition{
			"hp":        resourceStatDefinition("hp", defs.StatTypeInteger),
			"enabled":   resourceStatDefinition("enabled", defs.StatTypeBoolean),
			"note":      resourceStatDefinition("note", defs.StatTypeString),
			"stamina":   resourceStatDefinition("stamina", defs.StatTypeNumber),
			"unchanged": resourceStatDefinition("unchanged", defs.StatTypeInteger),
			"dexterity": {ID: "dexterity", Name: "Dexterity", Type: defs.StatTypeInteger},
		},
		Actions: map[string]ActionDefinition{"bite": {ID: "bite", Name: "Bite"}},
		Presets: map[string]CharacterPresetDefinition{},
	}
	preset := CharacterPresetDefinition{
		ID: "wolf", Name: "Wolf",
		Stats: map[string]defs.StatValue{
			"hp": defs.IntegerStatValue(55), "enabled": defs.BooleanStatValue(true), "note": defs.StringStatValue("preset"),
			"stamina": defs.NumberStatValue(12.5), "unchanged": defs.IntegerStatValue(7), "dexterity": defs.IntegerStatValue(15),
		},
		ActionIDs: []string{"bite"},
	}
	registry.Presets[preset.ID] = preset
	instance := NewCharacterInstance("linked", &preset)

	effective := mustEffectiveCharacter(t, instance, &preset, registry)
	if effective.Resources["hp"].Current.Integer() != 55 || effective.Resources["hp"].Initial.Integer() != 55 {
		t.Fatalf("missing current did not fall back to initial: %#v", effective.Resources["hp"])
	}
	if _, exists := effective.Stats["hp"]; exists || effective.Stats["dexterity"].Integer() != 15 {
		t.Fatalf("resource and ordinary stat classification is wrong: %#v", effective)
	}

	instance = WithResourceCurrent(instance, "hp", defs.IntegerStatValue(44))
	instance = WithResourceCurrent(instance, "enabled", defs.BooleanStatValue(false))
	instance = WithResourceCurrent(instance, "note", defs.StringStatValue(""))
	instance = WithResourceCurrent(instance, "stamina", defs.NumberStatValue(0))
	if instance.Materialized != nil {
		t.Fatal("changing current materialized a linked character")
	}
	if value, exists := instance.ResourceCurrent["enabled"]; !exists || value.Type() != defs.StatTypeBoolean || value.Boolean() {
		t.Fatalf("explicit false was lost: value=%#v exists=%v", value, exists)
	}
	if value, exists := instance.ResourceCurrent["note"]; !exists || value.Type() != defs.StatTypeString || value.String() != "" {
		t.Fatalf("explicit empty string was lost: value=%#v exists=%v", value, exists)
	}
	if value, exists := instance.ResourceCurrent["stamina"]; !exists || value.Type() != defs.StatTypeNumber || value.Number() != 0 {
		t.Fatalf("explicit number zero was lost: value=%#v exists=%v", value, exists)
	}
	if value, exists := instance.ResourceCurrent["hp"]; !exists || value.Type() != defs.StatTypeInteger || value.Integer() != 44 {
		t.Fatalf("explicit integer current was lost: value=%#v exists=%v", value, exists)
	}

	preset.Stats["hp"] = defs.IntegerStatValue(100)
	preset.Stats["unchanged"] = defs.IntegerStatValue(9)
	registry.Presets[preset.ID] = preset
	effective = mustEffectiveCharacter(t, instance, &preset, registry)
	if effective.Resources["hp"].Current.Integer() != 44 || effective.Resources["hp"].Initial.Integer() != 100 {
		t.Fatalf("explicit current did not survive preset initial change: %#v", effective.Resources["hp"])
	}
	if _, exists := instance.ResourceCurrent["unchanged"]; exists || effective.Resources["unchanged"].Current.Integer() != 9 || effective.Resources["unchanged"].Initial.Integer() != 9 {
		t.Fatalf("missing current did not track new preset initial: %#v", effective.Resources["unchanged"])
	}
	if effective.Resources["enabled"].Current.Boolean() || effective.Resources["note"].Current.String() != "" || effective.Resources["stamina"].Current.Type() != defs.StatTypeNumber {
		t.Fatalf("explicit scalar resource values changed: %#v", effective.Resources)
	}

	materialized := MaterializeCharacter(instance, &preset, registry)
	if materialized.Materialized == nil || materialized.Materialized.ResourceInitial["hp"].Integer() != 100 || materialized.Materialized.Stats["dexterity"].Integer() != 15 || !reflect.DeepEqual(materialized.Materialized.ActionIDs, []string{"bite"}) {
		t.Fatalf("mechanical materialization did not include complete state: %#v", materialized.Materialized)
	}
	preset.Stats["hp"] = defs.IntegerStatValue(200)
	registry.Presets[preset.ID] = preset
	effective = mustEffectiveCharacter(t, materialized, &preset, registry)
	if effective.Resources["hp"].Current.Integer() != 44 || effective.Resources["hp"].Initial.Integer() != 100 {
		t.Fatalf("materialized resource initial followed preset: %#v", effective.Resources["hp"])
	}
}

func TestResourceCommandsMaterializationAndPermissions(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	hp := fixture.session.Ruleset.Registry.Stats["hp"]
	hp.Kind = defs.StatKindResource
	fixture.session.Ruleset.Registry.Stats["hp"] = hp
	fixture.server.dirty = true
	if err := fixture.server.saveLocked(); err != nil {
		fixture.server.mu.Unlock()
		t.Fatal(err)
	}
	fixture.server.mu.Unlock()

	gmWS := dialRaw(t, fixture.host.URL, fixture.gm)
	read(t, gmWS, "campaignSnapshot")
	aliceWS := dialRaw(t, fixture.host.URL, fixture.alice)
	read(t, aliceWS, "campaignSnapshot")
	charlieWS := dialRaw(t, fixture.host.URL, fixture.charlie)
	read(t, charlieWS, "campaignSnapshot")

	writeCharacterCommand(t, gmWS, Command{Type: "characterCreate", Client: "resource-create", Seq: 1, SceneID: fixture.sceneA.ID, TokenID: fixture.tokens["wolf1"], PresetID: "wolf"})
	characterID := characterIDFromACK(t, read(t, gmWS, "ack"))

	set44 := Command{Type: "characterResourceCurrentSet", Client: "resource-current", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(44))}
	writeCharacterCommand(t, aliceWS, set44)
	if issue := ackError(t, read(t, aliceWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	fixture.server.mu.Lock()
	instance := fixture.session.CharacterInstances[characterID]
	fixture.server.mu.Unlock()
	if instance.Materialized != nil || instance.ResourceCurrent["hp"].Integer() != 44 {
		t.Fatalf("current update changed mechanical ownership: %#v", instance)
	}

	writeCharacterCommand(t, charlieWS, Command{Type: "characterResourceCurrentSet", Client: "resource-denied", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(1))})
	if issue := ackError(t, read(t, charlieWS, "ack")); !strings.Contains(issue, "access denied") {
		t.Fatalf("unrelated player changed resource current: %q", issue)
	}
	writeCharacterCommand(t, aliceWS, Command{Type: "characterResourceInitialSet", Client: "resource-initial-denied", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(100))})
	if issue := ackError(t, read(t, aliceWS, "ack")); !strings.Contains(issue, "GM") {
		t.Fatalf("ordinary player changed resource initial: %q", issue)
	}

	writeCharacterCommand(t, gmWS, Command{Type: "characterResourceInitialSet", Client: "resource-initial", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(100))})
	if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	fixture.server.mu.Lock()
	registry, err := MergeDefinitionRegistries(sessionRegistries(fixture.session))
	if err != nil {
		fixture.server.mu.Unlock()
		t.Fatal(err)
	}
	instance = fixture.session.CharacterInstances[characterID]
	preset := registry.Presets[instance.PresetID]
	effective := mustEffectiveCharacter(t, instance, &preset, registry)
	fixture.server.mu.Unlock()
	if instance.Materialized == nil || instance.Materialized.ResourceInitial["hp"].Integer() != 100 || instance.Materialized.Stats["dexterity"].Integer() != 15 || !reflect.DeepEqual(instance.Materialized.ActionIDs, []string{"bite"}) {
		t.Fatalf("initial update did not materialize complete effective mechanics: %#v", instance.Materialized)
	}
	if instance.ResourceCurrent["hp"].Integer() != 44 || effective.Resources["hp"].Current.Integer() != 44 || effective.Resources["hp"].Initial.Integer() != 100 {
		t.Fatalf("initial update changed current: instance=%#v effective=%#v", instance, effective.Resources["hp"])
	}
}

func TestResourceRulesetCompatibilityAndPresetRemoval(t *testing.T) {
	old := RulesetSnapshot{Registry: RulesetRegistry{
		Stats: map[string]defs.StatDefinition{
			"hp":        resourceStatDefinition("hp", defs.StatTypeInteger),
			"dexterity": {ID: "dexterity", Name: "Dexterity", Type: defs.StatTypeInteger},
		},
		Actions: map[string]ActionDefinition{"bite": {ID: "bite", Name: "Bite"}},
		Presets: map[string]CharacterPresetDefinition{
			"wolf": {ID: "wolf", Name: "Wolf", Stats: map[string]defs.StatValue{"hp": defs.IntegerStatValue(55), "dexterity": defs.IntegerStatValue(15)}, ActionIDs: []string{"bite"}},
		},
	}}
	preset := old.Registry.Presets["wolf"]
	linked := NewCharacterInstance("linked", &preset)
	linked = WithResourceCurrent(linked, "hp", defs.IntegerStatValue(44))
	session := &Session{
		Ruleset:            old,
		CharacterInstances: map[string]CharacterInstance{"linked": linked},
		Assets:             map[string]raster.Asset{},
	}

	incompatible := cloneRulesetSnapshot(old)
	definition := incompatible.Registry.Stats["hp"]
	definition.Type = defs.StatTypeNumber
	incompatible.Registry.Stats["hp"] = definition
	changedPreset := incompatible.Registry.Presets["wolf"]
	changedPreset.Stats["hp"] = defs.NumberStatValue(55)
	incompatible.Registry.Presets["wolf"] = changedPreset
	if _, err := prepareDefinitionCharacters(session, incompatible, emptyCampaignRegistry()); err == nil || !strings.Contains(err.Error(), "requires \"number\"") {
		t.Fatalf("incompatible resource type was accepted: %v", err)
	}
	if session.Ruleset.Registry.Stats["hp"].Type != defs.StatTypeInteger || session.CharacterInstances["linked"].ResourceCurrent["hp"].Integer() != 44 || session.CharacterInstances["linked"].Materialized != nil {
		t.Fatal("candidate validation mutated committed state")
	}

	removed := cloneRulesetSnapshot(old)
	delete(removed.Registry.Presets, "wolf")
	if _, err := prepareDefinitionCharacters(session, removed, emptyCampaignRegistry()); err == nil {
		t.Fatal("used preset removal accepted")
	}
	if session.CharacterInstances["linked"].ResourceCurrent["hp"].Integer() != 44 || session.CharacterInstances["linked"].Materialized != nil {
		t.Fatal("rejected removal changed resources")
	}

}

func TestResourceCurrentSaveFailureRollsBack(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	hp := fixture.session.Ruleset.Registry.Stats["hp"]
	hp.Kind = defs.StatKindResource
	fixture.session.Ruleset.Registry.Stats["hp"] = hp
	fixture.server.dirty = true
	if err := fixture.server.saveLocked(); err != nil {
		fixture.server.mu.Unlock()
		t.Fatal(err)
	}
	fixture.server.mu.Unlock()

	gmWS := dialRaw(t, fixture.host.URL, fixture.gm)
	read(t, gmWS, "campaignSnapshot")
	aliceWS := dialRaw(t, fixture.host.URL, fixture.alice)
	read(t, aliceWS, "campaignSnapshot")
	writeCharacterCommand(t, gmWS, Command{Type: "characterCreate", Client: "resource-rollback-create", Seq: 1, SceneID: fixture.sceneA.ID, TokenID: fixture.tokens["wolf1"], PresetID: "wolf"})
	characterID := characterIDFromACK(t, read(t, gmWS, "ack"))

	blocker := filepath.Join(fixture.server.root, "sessions.json.tmp")
	if err := os.Mkdir(blocker, 0755); err != nil {
		t.Fatal(err)
	}
	command := Command{Type: "characterResourceCurrentSet", Client: "resource-rollback", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(20))}
	writeCharacterCommand(t, aliceWS, command)
	read(t, aliceWS, "saveError")
	fixture.server.mu.Lock()
	instance := fixture.session.CharacterInstances[characterID]
	aliceID := fixture.session.Keys[fixture.alice["key"]]
	receiptLeaked := fixture.session.Receipts[aliceID+":resource-rollback"].Seq != 0
	fixture.server.mu.Unlock()
	if _, exists := instance.ResourceCurrent["hp"]; exists || instance.Materialized != nil || receiptLeaked {
		t.Fatalf("failed current save leaked state or receipt: instance=%#v receipt=%v", instance, receiptLeaked)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	writeCharacterCommand(t, aliceWS, command)
	if issue := ackError(t, read(t, aliceWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	fixture.server.mu.Lock()
	instance = fixture.session.CharacterInstances[characterID]
	fixture.server.mu.Unlock()
	if instance.Materialized != nil || instance.ResourceCurrent["hp"].Integer() != 20 {
		t.Fatalf("retry did not persist current independently: %#v", instance)
	}
}

func baseCharacterRegistries() DefinitionRegistries {
	return DefinitionRegistries{
		Ruleset: RulesetRegistry{
			Stats: map[string]defs.StatDefinition{
				"hp":       {ID: "hp", Name: "HP", Type: defs.StatTypeInteger},
				"accuracy": {ID: "accuracy", Name: "Accuracy", Type: defs.StatTypeNumber},
			},
			Actions: map[string]ActionDefinition{
				"bite": {ID: "bite", Name: "Bite", Tags: []string{"attack"}},
				"dash": {ID: "dash", Name: "Dash"},
			},
			Presets: map[string]CharacterPresetDefinition{
				"wolf": {
					ID:        "wolf",
					Name:      "Wolf",
					Kind:      "monster",
					Stats:     map[string]defs.StatValue{"hp": defs.IntegerStatValue(11)},
					ActionIDs: []string{"bite", "bite", "dash"},
				},
			},
		},
		Campaign: CampaignRegistry{
			Stats:   map[string]defs.StatDefinition{},
			Actions: map[string]ActionDefinition{},
			Presets: map[string]CharacterPresetDefinition{},
		},
	}
}

func TestMergeDefinitionRegistriesCombinesNamespaces(t *testing.T) {
	registries := baseCharacterRegistries()
	registries.Campaign.Stats["stamina"] = defs.StatDefinition{ID: "stamina", Name: "Stamina", Type: defs.StatTypeInteger}
	registries.Campaign.Stats["воля.духа"] = defs.StatDefinition{ID: "воля.духа", Name: "Воля духа", Type: defs.StatTypeBoolean}
	registries.Campaign.Actions["howl"] = ActionDefinition{ID: "howl", Name: "Howl"}
	registries.Campaign.Presets["red_wolf"] = CharacterPresetDefinition{ID: "red_wolf", Name: "Red wolf", Kind: "monster"}

	merged, err := MergeDefinitionRegistries(registries)
	if err != nil {
		t.Fatal(err)
	}
	if merged.Stats["stamina"].Name != "Stamina" || merged.Actions["howl"].Name != "Howl" || merged.Presets["red_wolf"].Name != "Red wolf" {
		t.Fatalf("unexpected merged registry: %#v", merged)
	}
	if _, ok := merged.Stats["воля.духа"]; !ok {
		t.Fatal("Unicode stat ID was not preserved")
	}

	merged.Actions["bite"] = ActionDefinition{}
	if registries.Ruleset.Actions["bite"].ID != "bite" {
		t.Fatal("merge mutated ruleset")
	}
}

func TestMergeRejectsRulesetStatTypeConflict(t *testing.T) {
	registries := baseCharacterRegistries()
	registries.Campaign.Stats["hp"] = defs.StatDefinition{ID: "hp", Name: "HP", Type: defs.StatTypeBoolean}
	if _, err := MergeDefinitionRegistries(registries); err == nil {
		t.Fatal("expected stat type conflict")
	}
}

func TestDefaultsAreOnlyAppliedWhenStatIsExplicitlyAdded(t *testing.T) {
	defaultHP := defs.IntegerStatValue(10)
	definition := defs.StatDefinition{ID: "hp", Name: "HP", Type: defs.StatTypeInteger, Default: &defaultHP}
	preset := CharacterPresetDefinition{ID: "blank", Name: "Blank"}
	instance := NewCharacterInstance("one", &preset)
	effective := mustEffectiveCharacter(t, instance, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	if _, exists := effective.Stats["hp"]; exists {
		t.Fatal("default materialized into effective stats")
	}
	value, err := defs.ResolveAddedStatValue(definition, nil)
	if err != nil || value.Integer() != 10 {
		t.Fatalf("explicit add did not use default: %#v %v", value, err)
	}
}

func TestEffectiveStatsOverridesResetAndPresetChanges(t *testing.T) {
	preset := CharacterPresetDefinition{ID: "wolf", Name: "Wolf", Stats: map[string]defs.StatValue{
		"hp": defs.IntegerStatValue(11), "zero": defs.IntegerStatValue(5), "ready": defs.BooleanStatValue(true), "note": defs.StringStatValue("preset"),
	}, ActionIDs: []string{"bite", "dash"}}
	instance := NewCharacterInstance("wolf-1", &preset)
	if instance.Materialized != nil || instance.Name != "Wolf" {
		t.Fatal("new preset character should be linked and keep preset name")
	}
	instance = MaterializeCharacter(instance, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	instance = WithStatOverride(instance, "hp", defs.IntegerStatValue(4))
	instance = WithStatOverride(instance, "zero", defs.IntegerStatValue(0))
	instance = WithStatOverride(instance, "ready", defs.BooleanStatValue(false))
	instance = WithStatOverride(instance, "note", defs.StringStatValue(""))
	preset.Stats["hp"] = defs.IntegerStatValue(20)
	preset.Stats["armor"] = defs.IntegerStatValue(12)
	preset.ActionIDs = []string{"dash"}
	effective := mustEffectiveCharacter(t, instance, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	if effective.Stats["hp"].Integer() != 4 || len(effective.Stats) != 4 ||
		effective.Stats["zero"].Integer() != 0 || effective.Stats["ready"].Boolean() ||
		effective.Stats["note"].String() != "" || !reflect.DeepEqual(effective.ActionIDs, []string{"bite", "dash"}) {
		t.Fatalf("materialization failed to freeze all fields: %#v", effective)
	}
	reset := ResetStatOverride(instance, "hp")
	if _, ok := mustEffectiveCharacter(t, reset, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}}).Stats["hp"]; ok {
		t.Fatal("reset accidentally restored inheritance")
	}
	if instance.Materialized.Stats["hp"].Integer() != 4 {
		t.Fatal("reset mutated its input")
	}
}

func TestEffectiveActionsStableDeduplicatedAndRemoved(t *testing.T) {
	preset := CharacterPresetDefinition{ID: "wolf", Name: "Wolf", ActionIDs: []string{"bite", "dash", "bite", "hide"}}
	instance := NewCharacterInstance("one", &preset)
	instance = MaterializeCharacter(instance, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	instance = WithActionAdded(instance, "roar")
	instance = WithActionRemoved(instance, "dash")
	instance = WithActionRemoved(instance, "roar")
	if got := mustEffectiveCharacter(t, instance, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}}).ActionIDs; !reflect.DeepEqual(got, []string{"bite", "hide"}) {
		t.Fatalf("actions = %#v", got)
	}
	if !reflect.DeepEqual(preset.ActionIDs, []string{"bite", "dash", "bite", "hide"}) {
		t.Fatal("materialization mutated preset")
	}
	added := WithActionAdded(instance, "roar")
	if !reflect.DeepEqual(added.Materialized.ActionIDs, []string{"bite", "hide", "roar"}) {
		t.Fatalf("add action failed: %#v", added)
	}
	removed := WithActionRemoved(added, "hide")
	if !reflect.DeepEqual(removed.Materialized.ActionIDs, []string{"bite", "roar"}) {
		t.Fatalf("remove action failed: %#v", removed)
	}
}

func TestNewInstancesDoNotShareMutableState(t *testing.T) {
	preset := CharacterPresetDefinition{ID: "wolf", Name: "Wolf", Stats: map[string]defs.StatValue{"hp": defs.IntegerStatValue(11)}, ActionIDs: []string{"bite"}}
	one := NewCharacterInstance("one", &preset)
	two := NewCharacterInstance("two", &preset)
	one = MaterializeCharacter(one, &preset, EffectiveRegistry{Stats: map[string]defs.StatDefinition{}})
	one.Materialized.Stats["hp"] = defs.IntegerStatValue(3)
	one.Materialized.ActionIDs = append(one.Materialized.ActionIDs, "dash")
	if two.Materialized != nil || preset.Stats["hp"].Integer() != 11 || len(preset.ActionIDs) != 1 {
		t.Fatal("instances or preset share mutable state")
	}
	standalone := NewCharacterInstance("independent", nil)
	if standalone.Materialized == nil || len(standalone.Materialized.Stats) != 0 || standalone.PresetID != "" {
		t.Fatalf("standalone must begin materialized and empty: %#v", standalone)
	}
}

func TestInferUnknownStatsIsAtomicAndRejectsTypeConflict(t *testing.T) {
	registries := baseCharacterRegistries()
	campaign, err := WithInferredStatDefinitions(registries, map[string]defs.StatValue{
		"цвет":  defs.StringStatValue("рыжий"),
		"alive": defs.BooleanStatValue(false),
	})
	if err != nil || campaign.Stats["цвет"].Type != defs.StatTypeString || campaign.Stats["alive"].Type != defs.StatTypeBoolean {
		t.Fatalf("inference failed: %#v %v", campaign, err)
	}
	if len(registries.Campaign.Stats) != 0 {
		t.Fatal("inference mutated input campaign")
	}
	if _, err := WithInferredStatDefinitions(registries, map[string]defs.StatValue{"hp": defs.BooleanStatValue(true)}); err == nil {
		t.Fatal("expected existing stat type conflict")
	}
	registries.Campaign.Presets["fox"] = CharacterPresetDefinition{ID: "fox", Name: "Fox", Stats: map[string]defs.StatValue{"цвет": defs.StringStatValue("рыжий")}}
	if _, err := WithInferredStatDefinitions(registries, map[string]defs.StatValue{"цвет": defs.StringStatValue("рыжий")}); err != nil {
		t.Fatalf("atomic inference plus preset validation failed: %v", err)
	}
}

func TestValidationChecksReferencesAndReturnsIndependentLookup(t *testing.T) {
	registries := baseCharacterRegistries()
	registries.Campaign.Actions["strike"] = ActionDefinition{ID: "strike", Name: "Strike", Rolls: []RollSpec{{
		ID: "attack", Name: "Attack", Count: 1, Sides: 20, ModifierStat: "accuracy",
	}}}
	merged, err := MergeDefinitionRegistries(registries)
	if err != nil {
		t.Fatal(err)
	}
	action, ok := merged.LookupAction("strike")
	if !ok {
		t.Fatal("action lookup failed")
	}
	action.Rolls[0].Sides = 2
	if merged.Actions["strike"].Rolls[0].Sides != 20 {
		t.Fatal("lookup leaked mutable registry slice")
	}
	registries.Campaign.Actions["bad"] = ActionDefinition{ID: "bad", Name: "Bad", Rolls: []RollSpec{{ID: "x", Name: "X", Count: 1, Sides: 20, ModifierStat: "missing"}}}
	if _, err := MergeDefinitionRegistries(registries); err == nil {
		t.Fatal("expected unresolved reference error")
	}
}
