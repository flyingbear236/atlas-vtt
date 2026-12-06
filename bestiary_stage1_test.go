package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const bestiaryStage1Rules = `[stat.ammo]
default = 20
resource = true
[stat.accuracy]
default = 0
[action.shoot]
roll = "1d20 + stat.accuracy"
apply = {path = "actor.stat.ammo.current", formula = "value - 1"}
[effect.accuracy]
application = ['equipment', 'character', 'action', 'area']
target = "stat.accuracy"
formula = "target + 2"
[object.bow]
actions = ["action.shoot"]
[object.knife]
[object.shield]
[preset.skeleton]
name = "Skeleton"
kind = "monster"
artwork = "media/skeleton.webp"
description = "Archer"
effects = ["effect.accuracy"]
trained = 2
stat.ammo.base = 20
[[preset.skeleton.inventory]]
id = "bow"
object = "object.bow"
equipped = true
`

func bestiaryStage1Registry(t *testing.T, source string) EffectiveRegistry {
	t.Helper()
	snapshot, err := CompileRulesetFiles(map[string]string{"bestiary.toml": source})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestBestiaryStage1SharedInventoryAndIndependentResources(t *testing.T) {
	registry := bestiaryStage1Registry(t, bestiaryStage1Rules)
	p := registry.Presets["skeleton"]
	if len(p.Inventory) != 1 || p.Artwork != "media/skeleton.webp" {
		t.Fatalf("invalid preset: %+v", p)
	}
	for i := 0; i < 1000; i++ {
		c := NewCharacterInstance("skeleton", &p)
		if c.Materialized != nil || c.Inventory != nil || c.EffectIDs != nil || c.V04 != nil {
			t.Fatal("instance copied template data")
		}
		view := effectiveCharacterConfig(c, registry)
		if &view.Inventory[0] != &p.Inventory[0] {
			t.Fatal("effective inventory was copied")
		}
	}
	a := NewCharacterInstance("archer", &p)
	b := NewCharacterInstance("guard", &p)
	pristine := NewCharacterInstance("pristine", &p)
	a = WithResourceCurrent(a, "ammo", IntegerStatValue(0))
	if a.Materialized != nil || !a.InheritInventory || !a.InheritEffects {
		t.Fatal("resource write broke inheritance")
	}
	state, err := characterStatsForRegistry(a, registry)
	if err != nil {
		t.Fatal(err)
	}
	if state.Resources["ammo"].Current.Integer() != 0 || state.Stats["accuracy"].Integer() != 2 || len(state.ActionSources) != 1 || state.Description != "Archer" {
		t.Fatalf("unexpected effective state: %+v", state)
	}
	b = ownCharacterInventory(b, registry)
	b.Inventory = append(b.Inventory, InventoryItem{ID: "knife", ObjectID: "knife", Equipped: true})
	next := bestiaryStage1Registry(t, strings.ReplaceAll(bestiaryStage1Rules, "stat.ammo.base = 20", "stat.ammo.base = 30")+`[[preset.skeleton.inventory]]
id = "shield"
object = "object.shield"
equipped = true
`)
	av, bv := effectiveCharacterConfig(a, next), effectiveCharacterConfig(b, next)
	if len(av.Inventory) != 2 || av.Inventory[1].ObjectID != "shield" || len(bv.Inventory) != 2 || bv.Inventory[1].ObjectID != "knife" || !b.InheritEffects || b.Materialized != nil {
		t.Fatal("inventory edit affected unrelated blocks or characters")
	}
	pristine, _, err = preserveResourceCurrents(pristine, registry, pristine, next, "")
	if err != nil {
		t.Fatal(err)
	}
	state, err = characterStatsForRegistry(pristine, next)
	if err != nil || state.Resources["ammo"].Current.Integer() != 30 {
		t.Fatalf("pristine resource did not inherit new initial: %+v %v", state, err)
	}
	state, err = characterStatsForRegistry(a, next)
	if err != nil || state.Resources["ammo"].Current.Integer() != 0 {
		t.Fatalf("explicit zero was lost: %+v %v", state, err)
	}
}

func TestBestiaryStage1EmptyOwnedBlocksRoundTripAndGC(t *testing.T) {
	registry := bestiaryStage1Registry(t, bestiaryStage1Rules)
	p := registry.Presets["skeleton"]
	c := NewCharacterInstance("saved", &p)
	c = ownCharacterInventory(c, registry)
	c.Inventory = nil
	c = ownCharacterEffects(c, registry)
	c.EffectIDs = nil
	c = WithResourceCurrent(c, "ammo", IntegerStatValue(0))
	c.Persistent = true
	data, err := EncodeCharacterTOML(c, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := DecodeCharacterTOML(data, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(restored)
	if err != nil {
		t.Fatal(err)
	}
	var saved CharacterInstance
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	view := effectiveCharacterConfig(saved, registry)
	if saved.InheritInventory || saved.InheritEffects || !saved.InheritFields || len(view.Inventory) != 0 || len(view.EffectIDs) != 0 || saved.Materialized != nil || saved.ResourceCurrent["ammo"] != IntegerStatValue(0) {
		t.Fatalf("lost individual state: %+v", saved)
	}
	var old CharacterInstance
	if err := json.Unmarshal([]byte(`{"id":"old","name":"Old","presetId":"skeleton"}`), &old); err != nil {
		t.Fatal(err)
	}
	if len(effectiveCharacterConfig(old, registry).Inventory) != 0 {
		t.Fatal("legacy empty inventory was re-equipped")
	}
	session := &Session{CharacterInstances: map[string]CharacterInstance{saved.ID: saved, old.ID: old}}
	if _, deleted := gcCharacterIfUnreferenced(session, saved.ID); deleted {
		t.Fatal("persistent character deleted")
	}
	if _, deleted := gcCharacterIfUnreferenced(session, old.ID); !deleted {
		t.Fatal("unreferenced transient character retained")
	}
}

func TestBestiaryStage1InvalidReferencesAndCurrent(t *testing.T) {
	for _, source := range []string{strings.ReplaceAll(bestiaryStage1Rules, "object.bow\"", "object.missing\""), strings.ReplaceAll(bestiaryStage1Rules, "stat.ammo.base = 20", "stat.ammo.current = 0")} {
		if _, err := CompileRulesetFiles(map[string]string{"bestiary.toml": source}); err == nil {
			t.Fatal("invalid preset accepted")
		}
	}
}
