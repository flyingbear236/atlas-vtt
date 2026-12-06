package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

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
	inherited := WithResourceCurrent(NewCharacterInstance("linked", &p), "ammo", IntegerStatValue(0))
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
	if data.Sheet == nil || data.Sheet.Effective.Resources["ammo"].Current.Integer() != 20 || data.Sheet.Effective.Stats["accuracy"].Integer() != 2 || len(data.Sheet.Instance.Inventory) != 1 || len(data.Sheet.Effective.ActionSources) != 1 || validateID(data.Sheet.CharacterID) == nil {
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
	p.Stats["ammo"] = IntegerStatValue(30)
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
	if saved.Name != p.Name || saved.Source.values["trained"] != int64(2) || saved.Source.values["description"] != description || len(saved.Inventory) != 2 {
		t.Fatalf("TOML lost data: %#v", saved)
	}
}
