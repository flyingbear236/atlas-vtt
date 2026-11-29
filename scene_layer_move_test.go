package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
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
	asset := Asset{ID: "layer-test-image", Filename: "image.png", MimeType: "image/png", Width: 64, Height: 64, Levels: 1, Kind: "map", RetentionPolicy: assetKeep}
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
	send(Command{Type: "floorCreate", Seq: 1, Floor: Floor{Name: "Upper", Order: 1}}, true)
	server.mu.Lock()
	upper := orderedFloors(scene)[1].ID
	originalLayer := scene.Layers[layerID]
	server.mu.Unlock()
	transform := Transform{X: 23, Y: 45, Width: 64, Height: 64, Rotation: 17}
	send(Command{Type: "elementCreate", Seq: 2, Element: SceneElement{Name: "Image", FloorID: lower, LayerID: layerID, AssetID: asset.ID, Transform: transform, Opacity: 1, Visible: true}}, true)
	slot := 0
	send(Command{Type: "layerUpdate", Seq: 3, Layer: Layer{ID: layerID}, LayerProperties: LayerProperties{FloorID: &upper, Slot: &slot}}, true)
	send(Command{Type: "layerUpdate", Seq: 4, Layer: Layer{ID: tokens}, LayerProperties: LayerProperties{FloorID: &upper, Slot: &slot}}, false)
	send(Command{Type: "floorUpdate", Seq: 5, Floor: Floor{ID: lower}, FloorProperties: FloorProperties{SwapWith: &upper}}, true)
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
