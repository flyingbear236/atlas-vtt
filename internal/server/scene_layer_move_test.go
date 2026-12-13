package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"planar/internal/board"
	"planar/internal/raster"
)

func TestSceneLayerMoveKeepsCharacterLayerBound(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Layer move"})
	ws := dial(t, host.URL, gm)
	defer ws.Close()
	read(t, ws, "snapshot")
	server.mu.Lock()
	session := server.sessions[gm["session"]]
	scene := firstScene(session)
	lower := firstFloorID(scene)
	layerID := firstLayerID(scene, lower)
	tokens := layerIDByKind(scene, lower, layerKindTokens)
	asset := raster.Asset{ID: "layer-test-image", Filename: "image.png", MimeType: "image/png", Width: 64, Height: 64, Levels: 1, Kind: "map", RetentionPolicy: raster.AssetKeep}
	session.Assets[asset.ID] = asset
	server.mu.Unlock()
	send := func(c Command, success bool) {
		t.Helper()
		c.SceneID = scene.ID
		c.Client = "layer-move"
		if err := ws.WriteJSON(c); err != nil {
			t.Fatal(err)
		}
		ack := read(t, ws, "ack")
		var issue string
		if err := json.Unmarshal(ack["error"], &issue); err != nil {
			t.Fatal(err)
		}
		if (issue == "") != success {
			t.Fatalf("command %s: %q, want success=%v", c.Type, issue, success)
		}
	}
	send(Command{Type: "floorCreate", Seq: 1, Floor: board.Floor{Name: "Upper", Order: 1}}, true)
	server.mu.Lock()
	upper := orderedFloors(scene)[1].ID
	originalLayer := scene.Layers[layerID]
	server.mu.Unlock()
	transform := raster.Transform{X: 23, Y: 45, Width: 64, Height: 64, Rotation: 17}
	send(Command{Type: "elementCreate", Seq: 2, Element: SceneElement{Name: "Image", FloorID: lower, LayerID: layerID, AssetID: asset.ID, Transform: transform, Opacity: 1, Visible: true}}, true)
	slot := 0
	send(Command{Type: "layerUpdate", Seq: 3, Layer: Layer{ID: layerID}, LayerProperties: LayerProperties{FloorID: &upper, Slot: &slot}}, true)
	send(Command{Type: "layerUpdate", Seq: 4, Layer: Layer{ID: tokens}, LayerProperties: LayerProperties{FloorID: &upper, Slot: &slot}}, false)
	send(Command{Type: "floorUpdate", Seq: 5, Floor: board.Floor{ID: lower}, FloorProperties: FloorProperties{SwapWith: &upper}}, true)
	server.mu.Lock()
	defer server.mu.Unlock()
	if got := scene.Layers[layerID]; got.FloorID != upper || got.Name != originalLayer.Name || got.ID != originalLayer.ID {
		t.Fatalf("layer identity lost: %+v", got)
	}
	if len(scene.Elements) != 1 {
		t.Fatalf("expected one element, got %d", len(scene.Elements))
	}
	for _, el := range scene.Elements {
		if el.FloorID != upper || el.LayerID != layerID || el.AssetID != asset.ID || el.Transform != transform {
			t.Fatalf("element did not follow its layer: %+v", el)
		}
	}
	if scene.Layers[tokens].FloorID != lower || !validateSceneStructure(scene, session.Assets, session.Members) {
		t.Fatal("character layer invariant violated")
	}
	if orderedFloors(scene)[1].ID != lower {
		t.Fatal("floor swap not applied")
	}
}

func TestLayerLockAppliesToContentsAndAllowsIndividualOverrides(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Locks"})
	ws := dial(t, host.URL, gm)
	defer ws.Close()
	read(t, ws, "snapshot")
	server.mu.Lock()
	session := server.sessions[gm["session"]]
	scene := firstScene(session)
	floor := firstFloorID(scene)
	layerID := firstLayerID(scene, floor)
	asset := raster.Asset{ID: "lock-test", Filename: "image.png", MimeType: "image/png", Width: 64, Height: 64, Levels: 1, Kind: "map", RetentionPolicy: raster.AssetKeep}
	session.Assets[asset.ID] = asset
	server.mu.Unlock()
	var seq uint64
	send := func(c Command, success bool) {
		t.Helper()
		seq++
		c.Client, c.Seq, c.SceneID = "locks", seq, scene.ID
		if err := ws.WriteJSON(c); err != nil {
			t.Fatal(err)
		}
		ack := read(t, ws, "ack")
		var issue string
		if err := json.Unmarshal(ack["error"], &issue); err != nil || (issue == "") != success {
			t.Fatalf("%s, success=%v, error=%q (%v)", c.Type, success, issue, err)
		}
	}
	transform := raster.Transform{Width: 64, Height: 64}
	create := func(name string, locked bool) {
		send(Command{Type: "elementCreate", Element: SceneElement{Name: name, FloorID: floor, LayerID: layerID, AssetID: asset.ID, Transform: transform, Opacity: 1, Visible: true, Locked: locked}}, true)
	}
	create("one", false)
	create("two", true)
	server.mu.Lock()
	var one string
	for id, e := range scene.Elements {
		if e.Name == "one" {
			one = id
		}
	}
	server.mu.Unlock()
	locks := func(want map[string]bool) {
		t.Helper()
		server.mu.Lock()
		defer server.mu.Unlock()
		if len(scene.Elements) != len(want) {
			t.Fatalf("expected %d elements, got %d", len(want), len(scene.Elements))
		}
		for _, e := range scene.Elements {
			if locked, ok := want[e.Name]; !ok || locked != e.Locked {
				t.Fatalf("%s locked=%v, want %v", e.Name, e.Locked, locked)
			}
		}
	}
	layer := func(lock bool) {
		send(Command{Type: "layerUpdate", Layer: Layer{ID: layerID}, LayerProperties: LayerProperties{Locked: &lock}}, true)
	}
	layer(true)
	locks(map[string]bool{"one": true, "two": true})
	transform.X = 32
	send(Command{Type: "elementTransform", Element: SceneElement{ID: one, Transform: transform}}, false)
	unlock := false
	send(Command{Type: "elementUpdate", Element: SceneElement{ID: one}, ElementProperties: ElementProperties{Locked: &unlock}}, true)
	send(Command{Type: "elementTransform", Element: SceneElement{ID: one, Transform: transform}}, true)
	create("three", false)
	locks(map[string]bool{"one": false, "two": true, "three": true})
	layer(true)
	locks(map[string]bool{"one": true, "two": true, "three": true})
	opacity := 0.6
	order := 42
	send(Command{Type: "elementUpdate", Element: SceneElement{ID: one}, ElementProperties: ElementProperties{ZOrder: &order, Opacity: &opacity}}, true)
	send(Command{Type: "floorCreate", Floor: board.Floor{Name: "Upper", Order: 1}}, true)
	server.mu.Lock()
	upper := orderedFloors(scene)[1].ID
	server.mu.Unlock()
	send(Command{Type: "layerUpdate", Layer: Layer{ID: layerID}, LayerProperties: LayerProperties{FloorID: &upper, Opacity: &opacity}}, true)
	server.mu.Lock()
	moved, updated := scene.Elements[one], scene.Layers[layerID]
	server.mu.Unlock()
	if moved.FloorID != upper || moved.Opacity != opacity || moved.ZOrder != order || !moved.Locked || updated.Opacity != opacity || !updated.Locked {
		t.Fatalf("locked layer move lost properties: %+v %+v", updated, moved)
	}
	layer(false)
	locks(map[string]bool{"one": false, "two": false, "three": false})
}

func TestLegacyLayerLocksApplyOnce(t *testing.T) {
	scene := newScene("old", "old")
	layerID := firstLayerID(scene, firstFloorID(scene))
	layer := scene.Layers[layerID]
	layer.Locked = true
	scene.Layers[layerID] = layer
	e := SceneElement{ID: "old", LayerID: layerID, FloorID: layer.FloorID}
	scene.Elements[e.ID] = e
	ensureSceneStructure(scene)
	if !scene.Elements[e.ID].Locked {
		t.Fatal("old locked layer lost its locks")
	}
	scene.Elements[e.ID] = e
	data, err := json.Marshal(scene)
	if err != nil {
		t.Fatal(err)
	}
	var loaded Scene
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	ensureSceneStructure(&loaded)
	if loaded.Elements[e.ID].Locked {
		t.Fatal("reload re-locked an individually unlocked image")
	}
}
