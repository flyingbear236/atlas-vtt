package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

func TestCharacterEditAtomicReplaceAndIsolatedConflict(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	defer fixture.server.mu.Unlock()
	session := fixture.session
	gm := session.Members[session.Keys[fixture.gm["key"]]]
	alice := session.Members[session.Keys[fixture.alice["key"]]]
	preset := session.Ruleset.Registry.Presets["wolf"]
	original := NewCharacterInstance("sheet-edit-test", &preset)
	session.CharacterInstances[original.ID] = original
	tracked := defs.StatDefinition{ID: "energy_edit", Name: "Energy", Kind: defs.StatKindResource, Type: defs.StatTypeInteger}
	const actionID = "rest_edit"
	session.Ruleset.Registry.Actions[actionID] = ActionDefinition{ID: actionID, Name: "Rest"}
	edit := &CharacterEditPayload{
		ExpectedCharacterRevision: session.CharacterRevision,
		ExpectedRegistryRevision:  session.RegistryRevision,
		ExpectedInstance:          ptrCharacter(original),
		Name:                      "Edited Wolf",
		Stats:                     map[string]defs.StatValue{"dexterity": defs.IntegerStatValue(18)},
		ResourceInitial:           map[string]defs.StatValue{tracked.ID: defs.IntegerStatValue(10)},
		ResourceCurrent:           map[string]defs.StatValue{tracked.ID: defs.IntegerStatValue(4)},
		ActionIDs:                 []string{actionID},
		Definitions:               []defs.StatDefinition{tracked},
	}
	command := Command{Type: "characterEdit", CharacterID: original.ID, CharacterEdit: edit}
	mutation := newCharacterMutation(session)
	if err := applyCharacterCommand(session, gm, fixture.sceneA.ID, command, mutation); err != nil {
		t.Fatal(err)
	}
	after := session.CharacterInstances[original.ID]
	if after.Name != "Edited Wolf" || after.Materialized == nil || after.Materialized.Stats["dexterity"].Integer() != 18 || after.ResourceCurrent[tracked.ID].Integer() != 4 {
		t.Fatalf("batch not applied: %+v", after)
	}
	if _, ok := after.Materialized.Stats["hp"]; ok {
		t.Fatal("removed inherited characteristic remains")
	}
	if session.Ruleset.Registry.Presets["wolf"].Stats["hp"].Integer() != 11 {
		t.Fatal("original preset changed")
	}
	if len(after.Materialized.ActionIDs) != 1 || after.Materialized.ActionIDs[0] != actionID {
		t.Fatal("assigned action missing")
	}
	if _, ok := session.Ruleset.Registry.Stats[tracked.ID]; !ok {
		t.Fatal("new definition missing")
	}
	// Replaying an old snapshot after an unrelated revision increment is a conflict
	// only if this exact character changed.
	stale := newCharacterMutation(session)
	if err := applyCharacterCommand(session, gm, fixture.sceneA.ID, command, stale); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("stale batch: %v", err)
	}
	stale.rollback()
	denied := newCharacterMutation(session)
	if err := applyCharacterCommand(session, alice, fixture.sceneA.ID, Command{Type: "characterEdit", CharacterID: after.ID, CharacterEdit: edit}, denied); err == nil {
		t.Fatal("player edited mechanical state")
	}
	denied.rollback()
}

func TestCharacterEditInvalidDefinitionDoesNotModifyCharacter(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	defer fixture.server.mu.Unlock()
	session := fixture.session
	gm := session.Members[session.Keys[fixture.gm["key"]]]
	original := NewCharacterInstance("invalid-edit-test", nil)
	session.CharacterInstances[original.ID] = original
	edit := &CharacterEditPayload{
		ExpectedRegistryRevision: session.RegistryRevision, ExpectedInstance: ptrCharacter(original), Name: "Try",
		Stats:       map[string]defs.StatValue{"fractional_new": defs.NumberStatValue(1.5)},
		Definitions: []defs.StatDefinition{{ID: "fractional_new", Name: "Decimal", Type: defs.StatTypeNumber}},
	}
	mutation := newCharacterMutation(session)
	if err := applyCharacterCommand(session, gm, fixture.sceneA.ID, Command{Type: "characterEdit", CharacterID: original.ID, CharacterEdit: edit}, mutation); err == nil {
		t.Fatal("float definition accepted")
	}
	mutation.rollback()
	if session.CharacterInstances[original.ID].Name != original.Name {
		t.Fatal("character was modified")
	}
	if _, exists := session.Ruleset.Registry.Stats["fractional_new"]; exists {
		t.Fatal("invalid definition was registered")
	}
}

func ptrCharacter(c CharacterInstance) *CharacterInstance { return &c }

func TestCharacterEditNameOnlyKeepsPresetInheritance(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	defer fixture.server.mu.Unlock()
	session := fixture.session
	member := session.Members[session.Keys[fixture.gm["key"]]]
	preset := session.Ruleset.Registry.Presets["wolf"]
	linked := NewCharacterInstance("edit-name-only", &preset)
	session.CharacterInstances[linked.ID] = linked
	draft := &CharacterEditPayload{
		ExpectedRegistryRevision: session.RegistryRevision, ExpectedInstance: ptrCharacter(linked),
		Name: "Renamed", Description: new(string), Stats: defs.CloneStatValues(preset.Stats), ActionIDs: append([]string(nil), preset.ActionIDs...),
	}
	*draft.Description = "Искатель приключений"
	updatedPortrait := WithAvatarOverride(linked, "")
	updatedPortrait.PortraitText = "Описание артворка"
	session.CharacterInstances[linked.ID] = updatedPortrait
	mutation := newCharacterMutation(session)
	if err := applyCharacterCommand(session, member, fixture.sceneA.ID, Command{Type: "characterEdit", CharacterID: linked.ID, CharacterEdit: draft}, mutation); err != nil {
		t.Fatal(err)
	}
	after := session.CharacterInstances[linked.ID]
	if after.Materialized != nil || after.Name != "Renamed" || after.PresetID != preset.ID || characterDescription(after) != *draft.Description {
		t.Fatalf("name-only edit materialized character: %+v", after)
	}
	if after.PortraitText != updatedPortrait.PortraitText || after.AvatarAssetID == nil || *after.AvatarAssetID != "" {
		t.Fatal("character edit overwrote separately saved artwork")
	}
}

func TestCharacterDescriptionUsesExistingRulesetField(t *testing.T) {
	registry := EffectiveRegistry{}
	original := NewCharacterInstance("hero", nil)
	original.Persistent = true
	var err error
	original.V04, err = defs.NewRulesetFields(map[string]any{"description": "Старое описание", "custom": int64(7)})
	if err != nil {
		t.Fatal(err)
	}
	copy := cloneCharacterInstance(original)
	desc := "  Пройдоха с района  "
	if changed, err := setCharacterDescription(&copy, &desc); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if characterDescription(original) != "Старое описание" || copy.V04.Values()["custom"] != int64(7) {
		t.Fatal("shared custom fields mutated")
	}
	effective, err := EffectiveCharacterState(copy, nil, registry)
	if err != nil || effective.Description != "Пройдоха с района" {
		t.Fatal(effective.Description, err)
	}
	data, err := EncodeCharacterTOML(copy, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeCharacterTOML(data, nil, registry)
	if err != nil || characterDescription(decoded) != effective.Description {
		t.Fatal(characterDescription(decoded), err)
	}
	tooLong := strings.Repeat("я", defs.MaxDefinitionDescriptionRunes+1)
	before := copy.V04
	if changed, err := setCharacterDescription(&copy, &tooLong); err == nil || changed || copy.V04 != before {
		t.Fatal("invalid description changed state")
	}
	empty := ""
	if changed, err := setCharacterDescription(&copy, &empty); err != nil || !changed || characterDescription(copy) != "" {
		t.Fatal("cannot clear description", err)
	}
}

func overlay(statID, position string, slot int, mode string) ResourceOverlayConfig {
	return ResourceOverlayConfig{StatID: statID, Enabled: true, Position: position, Slot: slot, ShowName: true, Color: "#76d275", Mode: mode}
}

func TestResourceOverlayConfigValidation(t *testing.T) {
	registry := EffectiveRegistry{Stats: map[string]defs.StatDefinition{
		"hp":       {ID: "hp", Name: "HP", Type: defs.StatTypeInteger, Kind: defs.StatKindResource},
		"mp":       {ID: "mp", Name: "MP", Type: defs.StatTypeNumber, Kind: defs.StatKindResource},
		"alive":    {ID: "alive", Name: "Alive", Type: defs.StatTypeBoolean, Kind: defs.StatKindResource},
		"note":     {ID: "note", Name: "Note", Type: defs.StatTypeString, Kind: defs.StatKindResource},
		"strength": {ID: "strength", Name: "Strength", Type: defs.StatTypeInteger},
	}}
	valid := []ResourceOverlayConfig{
		overlay("hp", "top", 1, "bar"), overlay("mp", "top", 2, "text"),
		overlay("alive", "bottom", 1, "text"), overlay("note", "bottom", 2, "text"),
	}
	if err := validateResourceOverlayConfig(valid, registry); err != nil {
		t.Fatal(err)
	}
	for name, config := range map[string][]ResourceOverlayConfig{
		"duplicate slot": {overlay("hp", "top", 1, "bar"), overlay("mp", "top", 1, "text")},
		"ordinary stat":  {overlay("strength", "top", 1, "text")},
		"string bar":     {overlay("note", "top", 1, "bar")},
		"fifth overlay":  append(valid, overlay("hp", "top", 1, "text")),
	} {
		if err := validateResourceOverlayConfig(config, registry); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	definitions := resourceOverlayDefinitions(registry, valid, true)
	if len(definitions) != 4 || definitions["strength"].ID != "" {
		t.Fatalf("settings exposed non-resource stats: %#v", definitions)
	}
}

func TestCharacterDisplaysDeduplicateSharedCharacterAndConfiguredResources(t *testing.T) {
	registry := EffectiveRegistry{Stats: map[string]defs.StatDefinition{
		"hp":     {ID: "hp", Name: "HP", Type: defs.StatTypeInteger, Kind: defs.StatKindResource},
		"unused": {ID: "unused", Name: "Unused", Type: defs.StatTypeInteger, Kind: defs.StatKindResource},
	}, Presets: map[string]CharacterPresetDefinition{
		"wolf": {ID: "wolf", Name: "Wolf", Stats: map[string]defs.StatValue{"hp": defs.IntegerStatValue(10), "unused": defs.IntegerStatValue(99)}},
	}, Actions: map[string]ActionDefinition{}}
	preset := registry.Presets["wolf"]
	instance := NewCharacterInstance("character-shared", &preset)
	instance.ResourceCurrent = map[string]defs.StatValue{"hp": defs.IntegerStatValue(4)}
	session := &Session{CharacterInstances: map[string]CharacterInstance{instance.ID: instance}, ResourceOverlays: []ResourceOverlayConfig{overlay("hp", "top", 1, "text")}}
	tokens := map[string]Token{
		"a": {ID: "a", CharacterInstanceID: instance.ID},
		"b": {ID: "b", CharacterInstanceID: instance.ID},
	}
	displays := characterDisplaysForViewer(session, registry, tokens, nil, false)
	if len(displays) != 1 {
		t.Fatalf("shared character was duplicated: %#v", displays)
	}
	resource := displays[instance.ID].Resources["hp"]
	if resource.Current.Integer() != 4 || resource.Initial.Integer() != 10 || len(displays[instance.ID].Resources) != 1 {
		t.Fatalf("compact resource display is wrong: %#v", displays[instance.ID])
	}
}

func TestTokenEffectOverlayProjectsOnlyAccessibleEffects(t *testing.T) {
	ss, player, scene := spatialFixture(t)
	gm := &Member{ID: "gm", Role: "gm"}
	batch := effectClockBatch{ss: ss}
	request := &manualAreaRequest{
		EffectID: "burning", FloorID: firstFloorID(scene), Center: geom.ScenePoint{X: 50, Y: 0}, RadiusMeters: 4,
		DurationMS: 18000, Color: "#e2a36e", TickAt: "turn_start", RetainOnExit: true,
		SourceFields: capturedFields{"source.damage": int64(3)},
	}
	if err := batch.createManualArea(scene, request, request.FloorID, time.Now()); err != nil {
		t.Fatal(err)
	}
	instance := ss.CharacterInstances["other"]
	temporary := &tokenEffectNames{Temporary: []string{"Горение"}, Tags: map[string]string{"Горение": "effect.burning"}}
	if display := characterDisplaysForViewer(ss, batch.registry, scene.Tokens, gm, false)[instance.ID]; !reflect.DeepEqual(display.EffectNames, temporary) {
		t.Fatalf("GM did not receive the temporary effect name: %+v", display.EffectNames)
	}
	for _, viewer := range []*Member{player, gm} {
		if display := characterDisplaysForViewer(ss, batch.registry, scene.Tokens, viewer, viewer == gm)[instance.ID]; display.EffectNames != nil {
			t.Fatalf("unowned character exposed effect names: %+v", display.EffectNames)
		}
	}
	token := scene.Tokens["t"]
	token.OwnerIDs = []string{player.ID}
	scene.Tokens[token.ID] = token
	if display := characterDisplaysForViewer(ss, batch.registry, scene.Tokens, player, false)[instance.ID]; !reflect.DeepEqual(display.EffectNames, temporary) {
		t.Fatalf("owner did not receive the temporary effect name: %+v", display.EffectNames)
	}
	effects := tokenEffectsForHover(ss, player, batch.registry, instance, "temporary")
	if len(effects) != 1 || !effects[0].RetainOnExit || !effects[0].TickAtStart || effects[0].TickIntervalMS != ss.realInterval() || len(effects[0].NextTick) != 1 {
		t.Fatalf("area effect details: %+v", effects)
	}
	instance.InheritEffects = false
	instance.EffectIDs = []string{"blind"}
	instance.TimedEffects = append(instance.TimedEffects, TimedEffect{ID: "duplicate-blind", EffectID: "blind"})
	mixed := &tokenEffectNames{Temporary: []string{"Горение"}, Permanent: []string{"Слепота"}, Tags: map[string]string{"Горение": "effect.burning", "Слепота": "effect.blind"}}
	if names := tokenEffectNamesForCharacter(batch.registry, instance); !reflect.DeepEqual(names, mixed) {
		t.Fatalf("mixed effect names include a suppressed modifier or omit an active one: %+v", names)
	}
	instance.TimedEffects = nil
	permanent := &tokenEffectNames{Permanent: []string{"Слепота"}, Tags: map[string]string{"Слепота": "effect.blind"}}
	if names := tokenEffectNamesForCharacter(batch.registry, instance); !reflect.DeepEqual(names, permanent) || len(tokenEffectsForHover(ss, player, batch.registry, instance, "temporary")) != 0 {
		t.Fatal("direct modifier counted as temporary")
	}
	if all := tokenEffectsForHover(ss, player, batch.registry, instance, "all"); len(all) != 1 || len(all[0].Targets) != 1 || all[0].Targets[0] != "Зрение" {
		t.Fatalf("direct modifier details: %+v", all)
	}
}

func TestResourceOverlayConfigPersistsAndResourceChangeUsesCompactEvent(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	hp := fixture.session.Ruleset.Registry.Stats["hp"]
	hp.Kind = defs.StatKindResource
	fixture.session.Ruleset.Registry.Stats["hp"] = hp
	fixture.session.ResourceOverlays = nil
	fixture.session.RegistryRevision++
	fixture.server.dirty = true
	if err := fixture.server.saveLocked(); err != nil {
		fixture.server.mu.Unlock()
		t.Fatal(err)
	}
	fixture.server.mu.Unlock()

	gmWS := dialRaw(t, fixture.host.URL, fixture.gm)
	defer gmWS.Close()
	read(t, gmWS, "campaignSnapshot")
	config := []ResourceOverlayConfig{overlay("hp", "top", 1, "bar")}
	writeCharacterCommand(t, gmWS, Command{Type: "resourceOverlayConfigSet", Client: "overlay-config", Seq: 1, ResourceOverlays: config})
	if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
		t.Fatal(issue)
	}

	playerWS := dialRaw(t, fixture.host.URL, fixture.alice)
	defer playerWS.Close()
	read(t, playerWS, "campaignSnapshot")
	writeCharacterCommand(t, playerWS, Command{Type: "resourceOverlayConfigSet", Client: "overlay-denied", Seq: 1, ResourceOverlays: nil})
	if issue := ackError(t, read(t, playerWS, "ack")); issue == "" {
		t.Fatal("player changed resource overlay configuration")
	}

	writeCharacterCommand(t, gmWS, Command{Type: "characterCreate", Client: "overlay-character", Seq: 1, SceneID: fixture.sceneA.ID, TokenID: fixture.tokens["wolf1"], PresetID: "wolf"})
	characterID := characterIDFromACK(t, read(t, gmWS, "ack"))
	writeCharacterCommand(t, gmWS, Command{Type: "characterSetPersistent", Client: "overlay-character", Seq: 2, CharacterID: characterID, Persistent: boolPointer(true)})
	if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	writeCharacterCommand(t, gmWS, Command{Type: "characterLink", Client: "overlay-character", Seq: 3, SceneID: fixture.sceneA.ID, TokenID: fixture.tokens["wolf2"], CharacterID: characterID})
	if issue := ackError(t, read(t, gmWS, "ack")); issue != "" {
		t.Fatal(issue)
	}

	observer := dialRaw(t, fixture.host.URL, fixture.gm)
	defer observer.Close()
	read(t, observer, "campaignSnapshot")
	snapshot := subscribeSceneLoaded(t, observer, fixture.sceneA.ID)
	var displays map[string]CharacterDisplay
	if err := json.Unmarshal(snapshot["characterDisplays"], &displays); err != nil {
		t.Fatal(err)
	}
	if len(displays) == 0 || displays[characterID].Resources["hp"].Initial.Integer() != 11 {
		t.Fatalf("scene snapshot omitted compact shared display: %#v", displays)
	}

	writeCharacterCommand(t, playerWS, Command{Type: "characterResourceCurrentSet", Client: "overlay-live", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(7))})
	if issue := ackError(t, read(t, playerWS, "ack")); issue != "" {
		t.Fatal(issue)
	}
	changed := read(t, observer, "characterDisplayChanged")
	var display CharacterDisplay
	if err := json.Unmarshal(changed["display"], &display); err != nil {
		t.Fatal(err)
	}
	if display.ID != characterID || display.Resources["hp"].Current.Integer() != 7 {
		t.Fatalf("live display event is wrong: %#v", display)
	}
	fixture.server.mu.Lock()
	for peer := range fixture.server.peers {
		if peer.session == fixture.session.ID && peer.member.ID == fixture.session.Keys[fixture.gm["key"]] && peer != nil && peer.characterID != "" {
			fixture.server.mu.Unlock()
			t.Fatal("resource overlay created a CharacterWatch")
		}
	}
	fixture.server.mu.Unlock()

	data, err := readTestSnapshot(fixture.server.root)
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]*Session{}
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored[fixture.session.ID].ResourceOverlays, config) {
		t.Fatalf("overlay config was not persisted: %#v", stored[fixture.session.ID].ResourceOverlays)
	}
}
