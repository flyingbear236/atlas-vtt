package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func overlay(statID, position string, slot int, mode string) ResourceOverlayConfig {
	return ResourceOverlayConfig{StatID: statID, Enabled: true, Position: position, Slot: slot, ShowName: true, Color: "#76d275", Mode: mode}
}

func TestResourceOverlayConfigValidation(t *testing.T) {
	registry := EffectiveRegistry{Stats: map[string]StatDefinition{
		"hp":       {ID: "hp", Name: "HP", Type: StatTypeInteger, Kind: StatKindResource},
		"mp":       {ID: "mp", Name: "MP", Type: StatTypeNumber, Kind: StatKindResource},
		"alive":    {ID: "alive", Name: "Alive", Type: StatTypeBoolean, Kind: StatKindResource},
		"note":     {ID: "note", Name: "Note", Type: StatTypeString, Kind: StatKindResource},
		"strength": {ID: "strength", Name: "Strength", Type: StatTypeInteger},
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
	registry := EffectiveRegistry{Stats: map[string]StatDefinition{
		"hp":     {ID: "hp", Name: "HP", Type: StatTypeInteger, Kind: StatKindResource},
		"unused": {ID: "unused", Name: "Unused", Type: StatTypeInteger, Kind: StatKindResource},
	}, Presets: map[string]CharacterPresetDefinition{
		"wolf": {ID: "wolf", Name: "Wolf", Stats: map[string]StatValue{"hp": IntegerStatValue(10), "unused": IntegerStatValue(99)}},
	}, Actions: map[string]ActionDefinition{}}
	preset := registry.Presets["wolf"]
	instance := NewCharacterInstance("character-shared", &preset)
	instance.ResourceCurrent = map[string]StatValue{"hp": IntegerStatValue(4)}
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
		EffectID: "burning", FloorID: firstFloorID(scene), Center: ScenePoint{50, 0}, RadiusMeters: 4,
		DurationMS: 18000, Color: "#FF5522", TickAt: "turn_start", RetainOnExit: true,
		SourceFields: capturedFields{"source.damage": int64(3)},
	}
	if err := batch.createManualArea(scene, request, request.FloorID, time.Now()); err != nil {
		t.Fatal(err)
	}
	instance := ss.CharacterInstances["other"]
	temporary := &tokenEffectNames{Temporary: []string{"Горение"}}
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
	mixed := &tokenEffectNames{Temporary: []string{"Горение"}, Permanent: []string{"Слепота"}}
	if names := tokenEffectNamesForCharacter(batch.registry, instance); !reflect.DeepEqual(names, mixed) {
		t.Fatalf("mixed effect names include a suppressed modifier or omit an active one: %+v", names)
	}
	instance.TimedEffects = nil
	permanent := &tokenEffectNames{Permanent: []string{"Слепота"}}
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
	hp.Kind = StatKindResource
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
	writeCharacterCommand(t, gmWS, Command{Type: "characterLink", Client: "overlay-character", Seq: 2, SceneID: fixture.sceneA.ID, TokenID: fixture.tokens["wolf2"], CharacterID: characterID})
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

	writeCharacterCommand(t, playerWS, Command{Type: "characterResourceCurrentSet", Client: "overlay-live", Seq: 1, CharacterID: characterID, StatID: "hp", StatValue: statValuePointer(IntegerStatValue(7))})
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

	data, err := os.ReadFile(filepath.Join(fixture.server.root, "sessions.json"))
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
