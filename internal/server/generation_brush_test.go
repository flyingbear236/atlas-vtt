package server

import (
	"bytes"
	"encoding/json"
	"testing"
)

type genJSON = map[string]any

func TestBrushTransport(t *testing.T) {
	f := generationFixture(t)
	gm := actionConnection(t, f, f.gm)
	floor := firstFloorID(f.sceneA)
	send := func(cmd genJSON, kind string) map[string]json.RawMessage {
		t.Helper()
		sendCommand(t, gm, cmd)
		return read(t, gm, kind)
	}
	request := func(op genJSON) json.RawMessage {
		t.Helper()
		msg := send(genJSON{"type": "generationQuery", "generation": op}, "generationResult")
		if msg["problem"] != nil {
			t.Fatalf("%s", msg["problem"])
		}
		return msg["result"]
	}
	recipe := genJSON{"mode": "weight", "total": 11, "entries": []genJSON{{"presetId": "skeleton", "weight": 7}, {"presetId": "commoner", "weight": 3}}}
	var rows []brushRow
	if err := json.Unmarshal(request(genJSON{"op": "calculate", "recipe": recipe}), &rows); err != nil || len(rows) != 2 || rows[0].Count != 8 || rows[1].Count != 3 {
		t.Fatal(err, rows)
	}
	recipe = genJSON{"mode": "count", "entries": []genJSON{{"presetId": "skeleton", "count": 2}, {"presetId": "skeleton_archer", "count": 1}}, "simulation": genJSON{"groups": []string{"A", "B"}}, "overrides": genJSON{"tags": genJSON{"age": genJSON{"adult": 90, "elder": 10}, "gender": genJSON{"female": 50, "male": 50}}}}
	save := func(seq int, intent genJSON) generationResult {
		t.Helper()
		msg := send(genJSON{"type": "brushSave", "client": "brush", "seq": seq, "generation": intent}, "ack")
		var result generationResult
		if err := json.Unmarshal(msg["generation"], &result); err != nil || result.BrushID == "" {
			t.Fatalf("%v %s", err, msg)
		}
		return result
	}
	original := save(1, genJSON{"name": "Исходная", "recipe": recipe})
	copy := save(2, genJSON{"name": "Ковен", "copy": true, "brushId": original.BrushID, "revision": 1, "overrides": genJSON{"tags": genJSON{"age": "elder", "gender": "female"}}})
	if copy.BrushID == original.BrushID || !bytes.Contains(request(genJSON{"op": "brush", "brushId": original.BrushID}), []byte("90")) {
		t.Fatal("copy changed original")
	}
	preview := func(intent genJSON, n int) string {
		t.Helper()
		intent["op"] = "brushPreview"
		intent["limit"] = 2
		var page struct {
			PreviewID string
			Total     int
			Members   []struct {
				Key      string
				Instance CharacterInstance
			}
		}
		if err := json.Unmarshal(request(intent), &page); err != nil || page.Total != n || len(page.Members) != 2 || page.Members[0].Key == page.Members[1].Key {
			t.Fatal("page", err, page.Total)
		}
		if n == 3 && page.Members[0].Instance.Generation.tag("age") != "elder" {
			t.Fatal("override")
		}
		if !bytes.Contains(request(genJSON{"op": "page", "previewId": page.PreviewID, "limit": 1}), []byte(page.Members[0].Key)) {
			t.Fatal("unstable page")
		}
		return page.PreviewID
	}
	key := preview(genJSON{"brushId": copy.BrushID, "revision": 1}, 3)
	mask := bytes.Repeat([]byte{255}, 2048)
	req := genJSON{"previewId": key, "bounds": SceneRegion{Left: 0, Top: 0, Right: 160, Bottom: 80}, "mask": mask}
	cmd := genJSON{"type": "npcSpawn", "client": "place", "seq": 1, "floorId": floor, "npcSpawn": req}
	space := send(genJSON{"type": "generationQuery", "generation": genJSON{"op": "space", "previewId": key}, "npcSpawn": req, "floorId": floor}, "generationResult")
	if !bytes.Contains(space["result"], []byte(`"required":3`)) || !bytes.Contains(space["result"], []byte(`"found":`)) {
		t.Fatalf("%s", space)
	}
	msg := send(cmd, "ack")
	if !bytes.Contains(msg["generation"], []byte("insufficient_space")) {
		t.Fatalf("%s", msg)
	}
	req["bounds"] = SceneRegion{Left: 0, Top: 0, Right: 640, Bottom: 640}
	cmd["seq"] = 2
	msg = send(cmd, "ack")
	var result generationResult
	if err := json.Unmarshal(msg["generation"], &result); err != nil || len(result.Placed) != 3 || result.Placed[1].Group != "B" {
		t.Fatalf("%v %s", err, msg)
	}
	if !bytes.Equal(send(cmd, "ack")["generation"], msg["generation"]) {
		t.Fatal("replay")
	}
	f.server.mu.Lock()
	undo, _, version := f.session.editTops(f.sceneA.ID, "gm")
	f.server.mu.Unlock()
	if undo == nil {
		t.Fatal("no history")
	}
	msg = send(genJSON{"type": "editorUndo", "client": "place", "seq": 3, "sceneId": f.sceneA.ID, "editor": editorRequest{ID: undo.ID, Version: version}}, "ack")
	if len(msg["error"]) > 2 {
		t.Fatalf("%s", msg)
	}
	f.server.mu.Lock()
	if len(f.sceneA.Tokens) != 1 || len(f.session.CharacterInstances) != 1 || f.sceneA.NPCBehavior != nil && len(f.sceneA.NPCBehavior.Groups) > 0 {
		t.Error("partial batch or undo")
	}
	f.server.mu.Unlock()
	key = preview(genJSON{"brushId": copy.BrushID, "revision": 1}, 3)
	cmd["seq"], cmd["npcSpawn"] = 4, genJSON{"previewId": key, "center": genJSON{"x": 900, "y": 500}}
	if msg = send(cmd, "ack"); len(msg["error"]) > 2 {
		t.Fatalf("%s", msg)
	}
	key = preview(genJSON{"recipe": genJSON{"mode": "count", "entries": []genJSON{{"presetId": "skeleton", "count": 512}}}}, 512)
	req["bounds"], req["previewId"] = SceneRegion{Left: 2000, Top: 2000, Right: 6000, Bottom: 6000}, key
	cmd["npcSpawn"], cmd["seq"] = req, 5
	raw, _ := json.Marshal(cmd)
	if len(raw) > 15000 || len(raw) > maxWebSocketMessageBytes {
		t.Fatal(len(raw))
	}
	t.Log("mask command bytes", len(raw))
	msg = send(cmd, "ack")
	if err := json.Unmarshal(msg["generation"], &result); err != nil || len(result.Placed) != 512 {
		t.Fatalf("%v %.500s", err, msg)
	}
	if !bytes.Equal(send(cmd, "ack")["generation"], msg["generation"]) {
		t.Fatal("large replay")
	}
	update := save(3, genJSON{"brushId": original.BrushID, "revision": 1, "name": "Обновлено"})
	if update.BrushRevision != 2 {
		t.Fatal(update)
	}
	change := genJSON{"type": "brushDelete", "client": "brush", "seq": 4, "generation": genJSON{"brushId": original.BrushID, "revision": 1}}
	if msg := send(change, "ack"); !bytes.Contains(msg["generation"], []byte("revision_conflict")) {
		t.Fatal(msg)
	}
	change["seq"] = 5
	change["generation"] = genJSON{"brushId": original.BrushID, "revision": 2}
	if msg := send(change, "ack"); len(msg["error"]) > 2 {
		t.Fatal(msg)
	}
	gm.Close()
	f.host.Close()
	restarted := testServer(t, f.root)
	ss := restarted.sessions[f.session.ID]
	if ss == nil || len(ss.Brushes) != 1 || ss.Brushes[copy.BrushID].Name != "Ковен" || len(ss.CharacterInstances) != 516 || len(ss.Receipts["gm:place"].Generation.Placed) != 512 {
		t.Fatal("restart")
	}
}

func TestBrushSnapshot(t *testing.T) {
	f := newSnapshotFixture(t)
	s := f.a.local
	n := 3
	var err error
	s.owned(func() {
		ss := s.sessions[f.cid]
		ss.AppearancePacks = map[string]string{"roles/guard.json": wardrobeFixture("guard")}
		ss.Brushes = map[string]campaignBrush{"demo": {ID: "demo", Revision: 2, Name: "Отряд", Recipe: brushRecipe{Mode: "count", Entries: []brushEntry{{PresetID: "missing", Count: &n}}}}}
		s.dirty = true
		err = s.saveCampaignLocked(ss)
	})
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err = f.h.exportCampaignSnapshot(f.r, SnapshotSavegame, snapshotPrivate, &data); err != nil {
		t.Fatal(err)
	}
	ss := readSnapshotForTest(t, data.Bytes())
	if ss.Ruleset.Registry.appearance == nil || ss.Ruleset.Registry.appearance.CheckGameValue("profession", "guard") != nil {
		t.Fatal("campaign pack missing after transfer")
	}
	b := ss.Brushes["demo"]
	if b.Revision != 2 || b.Recipe.Entries[0].PresetID != "missing" {
		t.Fatal("missing recipe")
	}
	if _, err = ss.calculateBrush(EffectiveRegistry{}, b.Recipe, false); err == nil {
		t.Fatal("missing preset accepted")
	}
}

func TestBrushValidation(t *testing.T) {
	f := generationFixture(t)
	gm := actionConnection(t, f, f.gm)
	other := actionConnection(t, f, f.alice)
	row := genJSON{"presetId": "commoner", "count": 1}
	recipe := genJSON{"mode": "count", "entries": []genJSON{row}, "overrides": genJSON{"exclude": []string{"coward"}}}
	query := genJSON{"type": "generationQuery", "generation": genJSON{"op": "brushPreview", "recipe": recipe}}
	sendCommand(t, gm, query)
	if result := read(t, gm, "generationResult"); !bytes.Contains(result["problem"], []byte("required_conflict")) {
		t.Fatal(result)
	}
	recipe["overrides"] = genJSON{"tags": genJSON{"age": nil, "species": "human"}, "exclude": []string{"coward"}}
	sendCommand(t, gm, query)
	var page struct {
		PreviewID string
		Members   []struct{ Instance CharacterInstance }
	}
	msg := read(t, gm, "generationResult")
	if err := json.Unmarshal(msg["result"], &page); err != nil || len(page.Members) != 1 || page.Members[0].Instance.Generation.tag("age") != "" {
		t.Fatal(err, msg)
	}
	sendCommand(t, other, genJSON{"type": "generationQuery", "generation": genJSON{"op": "page", "previewId": page.PreviewID}})
	if result := read(t, other, "generationResult"); !bytes.Contains(result["problem"], []byte("forbidden")) {
		t.Fatal("unauthorized draft")
	}
	sendCommand(t, gm, genJSON{"type": "generationQuery", "generation": genJSON{"op": "cancel", "previewId": page.PreviewID}})
	read(t, gm, "generationResult")
	sendCommand(t, gm, genJSON{"type": "generationQuery", "generation": genJSON{"op": "page", "previewId": page.PreviewID}})
	if result := read(t, gm, "generationResult"); !bytes.Contains(result["problem"], []byte("expired_preview")) {
		t.Fatal("still active")
	}
	recipe["entries"] = []genJSON{row, row}
	sendCommand(t, gm, query)
	if result := read(t, gm, "generationResult"); result["problem"] == nil {
		t.Fatal("duplicate rows")
	}
	row["weight"] = 1
	recipe["entries"] = []genJSON{row}
	sendCommand(t, gm, query)
	if result := read(t, gm, "generationResult"); result["problem"] == nil {
		t.Fatal("mixed modes")
	}
	delete(row, "count")
	row["weight"] = -1
	recipe["mode"], recipe["total"] = "weight", 5
	sendCommand(t, gm, query)
	if result := read(t, gm, "generationResult"); !bytes.Contains(result["problem"], []byte("invalid_weight")) {
		t.Fatal(result)
	}
}
