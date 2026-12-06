package main

import (
	"reflect"
	"testing"
)

func TestBestiaryStage3CatalogueScope(t *testing.T) {
	registry := bestiaryStage1Registry(t, bestiaryStage1Rules)
	p := registry.Presets["skeleton"]
	s := &Session{CharacterInstances: map[string]CharacterInstance{}, Members: map[string]*Member{"player": {ID: "player"}, "gm": {ID: "gm", GM: true}, "revoked": {ID: "revoked", Revoked: true}}, Scenes: map[string]*Scene{"a": {ID: "a", Tokens: map[string]Token{}}, "b": {ID: "b", Tokens: map[string]Token{}}}}
	for _, id := range []string{"on", "saved", "other", "transient", "hero", "remoteHero"} {
		s.CharacterInstances[id] = NewCharacterInstance(id, &p)
	}
	for _, id := range []string{"saved", "other", "hero"} {
		c := s.CharacterInstances[id]
		c.Persistent = true
		if id == "hero" {
			c.UnplacedOwnerIDs = []string{"player"}
		}
		s.CharacterInstances[id] = c
	}
	s.Scenes["a"].Tokens["z"] = Token{ID: "z", CharacterInstanceID: "on", FloorID: "1", OwnerIDs: []string{"gm"}}
	s.Scenes["a"].Tokens["a"] = Token{ID: "a", CharacterInstanceID: "on", FloorID: "2", OwnerIDs: []string{"player", "revoked"}}
	s.Scenes["b"].Tokens["b"] = Token{ID: "b", CharacterInstanceID: "other"}
	s.Scenes["b"].Tokens["c"] = Token{ID: "c", CharacterInstanceID: "transient"}
	s.Scenes["b"].Tokens["d"] = Token{ID: "d", CharacterInstanceID: "remoteHero", OwnerIDs: []string{"player"}}
	rebuildCharacterReferences(s)
	entries := bestiaryEntries(s, "a", registry)
	byID := map[string]bestiaryEntry{}
	for _, e := range entries {
		if _, ok := byID[e.ID]; ok {
			t.Fatal("duplicate entry")
		}
		byID[e.ID] = e
	}
	if len(entries) != 6 || byID["on"].TokenID != "a" || !reflect.DeepEqual(byID["on"].OwnerIDs, []string{"player"}) || !byID["saved"].Persistent || byID["other"].TokenID != "" || byID["transient"].ID != "" || !reflect.DeepEqual(byID["hero"].OwnerIDs, []string{"player"}) || !reflect.DeepEqual(byID["remoteHero"].OwnerIDs, []string{"player"}) || !byID["skeleton"].Preset {
		t.Fatalf("unexpected catalogue: %+v", entries)
	}
}

func TestBestiaryStage3ResetPreservesRuntime(t *testing.T) {
	registry := bestiaryStage1Registry(t, bestiaryStage1Rules)
	p := registry.Presets["skeleton"]
	c := NewCharacterInstance("saved", &p)
	c = MaterializeCharacter(c, &p, registry)
	c = ownCharacterInventory(c, registry)
	c.Inventory = nil
	c = ownCharacterEffects(c, registry)
	c.EffectIDs = nil
	c = WithResourceCurrent(c, "ammo", IntegerStatValue(0))
	c.Persistent = true
	c.TimedEffects = []TimedEffect{{ID: "temporary", RemainingMS: 1000}}
	c.UnplacedOwnerIDs = []string{"player"}
	inventory, err := resetCharacterInheritance(c, registry, "inventory")
	if err != nil || !inventory.InheritInventory || inventory.InheritEffects || inventory.Materialized == nil || len(effectiveCharacterConfig(inventory, registry).Inventory) != 1 {
		t.Fatalf("invalid partial reset: %+v %v", inventory, err)
	}
	all, err := resetCharacterInheritance(c, registry, "all")
	if err != nil || all.Materialized != nil || !all.InheritInventory || !all.InheritEffects || !all.InheritFields || all.ResourceCurrent["ammo"] != IntegerStatValue(0) || !reflect.DeepEqual(all.TimedEffects, c.TimedEffects) || !all.Persistent || all.ID != c.ID || !reflect.DeepEqual(all.UnplacedOwnerIDs, c.UnplacedOwnerIDs) {
		t.Fatalf("invalid full reset: %+v %v", all, err)
	}
	if _, err := resetCharacterInheritance(c, registry, "unknown"); err == nil {
		t.Fatal("unknown block accepted")
	}
	if _, err := resetCharacterInheritance(NewCharacterInstance("unique", nil), registry, "all"); err == nil {
		t.Fatal("standalone character accepted")
	}
}
