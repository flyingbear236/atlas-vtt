package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	defs "planar/internal/definition"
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
	a = WithResourceCurrent(a, "ammo", defs.IntegerStatValue(0))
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
	c = WithResourceCurrent(c, "ammo", defs.IntegerStatValue(0))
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
	if saved.InheritInventory || saved.InheritEffects || !saved.InheritFields || len(view.Inventory) != 0 || len(view.EffectIDs) != 0 || saved.Materialized != nil || saved.ResourceCurrent["ammo"] != defs.IntegerStatValue(0) {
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

func TestBestiaryStage2NativePresetSheetAndSave(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Bestiary"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	rules, err := CompileRulesetFiles(map[string]string{"bestiary.toml": bestiaryStage1Rules})
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	session := server.sessions[gm["session"]]
	session.Ruleset = rules
	p := rules.Registry.Presets["skeleton"]
	inherited := WithResourceCurrent(NewCharacterInstance("linked", &p), "ammo", defs.IntegerStatValue(0))
	inherited.Persistent = true
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		server.mu.Unlock()
		t.Fatal(err)
	}
	owned := ownCharacterInventory(NewCharacterInstance("owned", &p), registry)
	owned.Persistent = true
	owned.Inventory = nil
	session.CharacterInstances[inherited.ID], session.CharacterInstances[owned.ID] = inherited, owned
	session.RegistryRevision++
	server.dirty = true
	err = server.saveLocked()
	server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/definitions/preset?id=skeleton"
	if status, _ := presetEditorHTTP(t, host.URL, endpoint, player, nil); status != http.StatusForbidden {
		t.Fatalf("player GET: %d", status)
	}
	status, raw := presetEditorHTTP(t, host.URL, endpoint, gm, nil)
	if status != http.StatusOK {
		t.Fatalf("GET: %d %s", status, raw)
	}
	var data presetEditorData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.Sheet == nil || data.Sheet.Effective.Resources["ammo"].Current.Integer() != 20 || data.Sheet.Effective.Stats["accuracy"].Integer() != 2 || len(data.Sheet.Instance.Inventory) != 1 || len(data.Sheet.Effective.ActionSources) != 1 || defs.ValidateID(data.Sheet.CharacterID) == nil {
		t.Fatalf("invalid preview: %#v", data.Sheet)
	}
	server.mu.Lock()
	if len(session.CharacterInstances) != 2 || session.CharacterInstances[data.Sheet.CharacterID].ID != "" {
		server.mu.Unlock()
		t.Fatal("preview registered")
	}
	server.mu.Unlock()
	p = data.Preset
	p.Name = "Skeleton edited"
	p.Stats["ammo"] = defs.IntegerStatValue(30)
	p.Inventory = append(p.Inventory, InventoryItem{ID: "shield", ObjectID: "shield", Equipped: true})
	description := "New description"
	req := presetEditorSaveRequest{Preset: p, ExpectedRevision: data.Revision, Description: &description}
	if status, _ := presetEditorHTTP(t, host.URL, endpoint, player, req); status != http.StatusForbidden {
		t.Fatalf("player POST: %d", status)
	}
	if status, _ := presetEditorHTTP(t, host.URL, "/api/definitions/preset?id=other", gm, req); status != http.StatusBadRequest {
		t.Fatalf("rename accepted: %d", status)
	}
	bad := req
	bad.Preset.Inventory = append(append([]InventoryItem(nil), p.Inventory...), InventoryItem{ID: "bad", ObjectID: "missing"})
	if status, _ := presetEditorHTTP(t, host.URL, endpoint, gm, bad); status != http.StatusBadRequest {
		t.Fatalf("bad reference: %d", status)
	}
	status, raw = presetEditorHTTP(t, host.URL, endpoint, gm, req)
	if status != http.StatusOK {
		t.Fatalf("save: %d %s", status, raw)
	}
	if status, _ := presetEditorHTTP(t, host.URL, endpoint, gm, req); status != http.StatusConflict {
		t.Fatalf("stale revision: %d", status)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(session.CharacterInstances) != 2 || !reflect.DeepEqual(inherited, session.CharacterInstances[inherited.ID]) || !reflect.DeepEqual(owned, session.CharacterInstances[owned.ID]) {
		t.Fatal("save rewrote instance state")
	}
	next, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		t.Fatal(err)
	}
	view, err := characterStatsForRegistry(session.CharacterInstances[inherited.ID], next)
	if err != nil {
		t.Fatal(err)
	}
	if view.Resources["ammo"].Current.Integer() != 0 || view.Resources["ammo"].Initial.Integer() != 30 || len(effectiveCharacterConfig(inherited, next).Inventory) != 2 || len(effectiveCharacterConfig(owned, next).Inventory) != 0 {
		t.Fatal("inheritance lost")
	}
	rebuilt, err := CompileRulesetFiles(map[string]string{"bestiary.toml": session.Ruleset.Files["bestiary.toml"].Source})
	if err != nil {
		t.Fatal(err)
	}
	saved := rebuilt.Registry.Presets[p.ID]
	if saved.Name != p.Name || saved.Source.Values()["trained"] != int64(2) || saved.Source.Values()["description"] != description || len(saved.Inventory) != 2 {
		t.Fatalf("TOML lost data: %#v", saved)
	}
}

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
	c = WithResourceCurrent(c, "ammo", defs.IntegerStatValue(0))
	c.Persistent = true
	c.TimedEffects = []TimedEffect{{ID: "temporary", RemainingMS: 1000}}
	c.UnplacedOwnerIDs = []string{"player"}
	inventory, err := resetCharacterInheritance(c, registry, "inventory")
	if err != nil || !inventory.InheritInventory || inventory.InheritEffects || inventory.Materialized == nil || len(effectiveCharacterConfig(inventory, registry).Inventory) != 1 {
		t.Fatalf("invalid partial reset: %+v %v", inventory, err)
	}
	all, err := resetCharacterInheritance(c, registry, "all")
	if err != nil || all.Materialized != nil || !all.InheritInventory || !all.InheritEffects || !all.InheritFields || all.ResourceCurrent["ammo"] != defs.IntegerStatValue(0) || !reflect.DeepEqual(all.TimedEffects, c.TimedEffects) || !all.Persistent || all.ID != c.ID || !reflect.DeepEqual(all.UnplacedOwnerIDs, c.UnplacedOwnerIDs) {
		t.Fatalf("invalid full reset: %+v %v", all, err)
	}
	if _, err := resetCharacterInheritance(c, registry, "unknown"); err == nil {
		t.Fatal("unknown block accepted")
	}
	if _, err := resetCharacterInheritance(NewCharacterInstance("unique", nil), registry, "all"); err == nil {
		t.Fatal("standalone character accepted")
	}
}
