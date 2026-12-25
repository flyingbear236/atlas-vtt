package server

import (
	"bytes"
	"encoding/json"
	"testing"
)

func generationFixture(t *testing.T) diceCommandFixture {
	t.Helper()
	f := newDiceCommandFixture(t)
	rules, err := ParseRulesetTOML([]byte(generationExample(t) + `
[preset.skeleton_archer]
name = "Скелет-лучник"
kind = "monster"
appearance = { species = "skeleton" }
stat.hp.base = 14
inventory = [{ id = "bow", object = "object.bow", equipped = true }]
`))
	if err != nil {
		t.Fatal(err)
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.session.Ruleset = rules
	f.server.dirty = true
	if err = f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	return f
}
func TestCharacterGenerationTransport(t *testing.T) {
	f := generationFixture(t)
	gm := actionConnection(t, f, f.gm)
	other := actionConnection(t, f, f.alice)
	query := map[string]any{"type": "generationQuery", "generation": map[string]any{"op": "catalog"}}
	sendCommand(t, other, query)
	if result := read(t, other, "generationResult"); !bytes.Contains(result["problem"], []byte("forbidden")) || result["result"] != nil {
		t.Fatal(result)
	}
	sendCommand(t, gm, query)
	if result := read(t, gm, "generationResult"); !bytes.Contains(result["result"], []byte("Типаж")) {
		t.Fatal(result)
	}
	intent := map[string]any{"op": "resolve", "presetId": "commoner", "overrides": map[string]any{"tags": map[string]string{"species": "cat"}, "exclude": []string{"rich"}}}
	query["generation"] = intent
	sendCommand(t, gm, query)
	if result := read(t, gm, "generationResult"); !bytes.Contains(result["result"], []byte("override")) {
		t.Fatal(result)
	}
	intent["op"] = "preview"
	sendCommand(t, gm, query)
	msg := read(t, gm, "generationResult")
	var preview struct {
		PreviewID string
		Members   []struct{ Instance CharacterInstance }
	}
	if err := json.Unmarshal(msg["result"], &preview); err != nil || len(preview.Members) != 1 {
		t.Fatal(err, msg)
	}
	ch := preview.Members[0].Instance
	cmd := map[string]any{"type": "characterCreateSaved", "client": "gen", "seq": 1, "generation": map[string]string{"previewId": preview.PreviewID}}
	for range 2 {
		sendCommand(t, gm, cmd)
		if ack := read(t, gm, "ack"); string(ack["characterId"]) != "\""+ch.ID+"\"" || string(ack["error"]) != "\"\"" {
			t.Fatal(ack)
		}
	}
	query["generation"] = map[string]string{"op": "state"}
	query["characterId"] = ch.ID
	sendCommand(t, gm, query)
	msg = read(t, gm, "generationResult")
	var sheet struct{ Instance CharacterInstance }
	if err := json.Unmarshal(msg["result"], &sheet); err != nil || sheet.Instance.Generation.Seed != ch.Generation.Seed {
		t.Fatal(err, msg)
	}
	sendCommand(t, gm, map[string]any{"type": "characterTraitRemove", "characterId": ch.ID, "traitId": "coward", "expectedRegistryRevision": 1, "client": "gen", "seq": 2})
	if ack := read(t, gm, "ack"); !bytes.Contains(ack["generation"], []byte("required_conflict")) {
		t.Fatal(ack)
	}
	sendCommand(t, gm, map[string]any{"type": "characterTraitAdd", "characterId": ch.ID, "traitId": "rich", "expectedRegistryRevision": 1, "client": "gen", "seq": 3})
	if ack := read(t, gm, "ack"); string(ack["error"]) != "\"\"" {
		t.Fatal(ack)
	}
	f.server.mu.Lock()
	head, _, version := f.session.editTops(f.sceneA.ID, "gm")
	f.server.mu.Unlock()
	if head == nil || head.Kind != "characterTraitAdd" {
		t.Fatal("missing trait history")
	}
	sendCommand(t, gm, genJSON{"type": "editorUndo", "client": "gen", "seq": 4, "sceneId": f.sceneA.ID, "editor": editorRequest{ID: head.ID, Version: version}})
	if ack := read(t, gm, "ack"); len(ack["error"]) > 2 {
		t.Fatalf("%s", ack)
	}
	sendCommand(t, gm, query)
	msg = read(t, gm, "generationResult")
	var restored struct{ Instance CharacterInstance }
	if err := json.Unmarshal(msg["result"], &restored); err != nil || len(restored.Instance.Inventory) != len(ch.Inventory) || len(restored.Instance.Generation.Rewards) != len(ch.Generation.Rewards) {
		t.Fatal("reward or ledger still present", err)
	}
	sendCommand(t, other, query)
	if msg = read(t, other, "generationResult"); msg["result"] != nil {
		t.Fatal("leaked sheet")
	}
}
