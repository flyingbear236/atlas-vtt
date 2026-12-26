package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/raster"
	"planar/internal/testutil"
)

func TestRenderBoundsReplaceLegacySceneRectangleSemantics(t *testing.T) {
	bounds, err := geom.NormalizePolygon(geom.Polygon{Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 30}, {X: 30, Y: 30}, {X: 30, Y: 100}, {X: 0, Y: 100}}})
	if err != nil {
		t.Fatal(err)
	}
	inside := SceneElement{Transform: raster.Transform{X: 80, Y: 5, Width: 40, Height: 20}}
	notch := SceneElement{Transform: raster.Transform{X: 45, Y: 45, Width: 20, Height: 20}}
	rotatedEdge := SceneElement{Transform: raster.Transform{X: 20, Y: 20, Width: 30, Height: 30, Rotation: 45}}
	if !elementIntersectsRenderBounds(inside, &bounds) || elementIntersectsRenderBounds(notch, &bounds) || !elementIntersectsRenderBounds(rotatedEdge, &bounds) || !elementIntersectsRenderBounds(notch, nil) {
		t.Fatal("visual element filtering does not follow floor render bounds")
	}
	if sceneContentCommand("boundsUpdate") {
		t.Fatal("legacy editable scene bounds command is still accepted")
	}
}

func TestUntouchedFloorsEnableBlockedZonesAndKeepManualOptOut(t *testing.T) {
	for _, withMap := range []bool{false, true} {
		scene := newScene("scene", "Zones")
		id := firstFloorID(scene)
		floor := scene.Floors[id]
		floor.WalkableMode = board.WalkableModeUnrestricted
		scene.Floors[id] = floor
		if withMap && !initializeFloorRenderBounds(scene, id, 100, 100) {
			t.Fatal("could not initialize map bounds")
		}
		if !ensureSceneStructure(scene) || scene.Floors[id].WalkableMode != board.WalkableModeExclude {
			t.Fatalf("untouched floor did not enable blocked zones (map=%v)", withMap)
		}
		if ensureSceneStructure(scene) {
			t.Fatal("repeated load changed the default again")
		}
		floor, changed, err := board.SetWalkableMode(scene.Floors[id], board.WalkableModeUnrestricted)
		if err != nil || !changed {
			t.Fatalf("could not disable blocked zones: %v", err)
		}
		floor.GeometryRevision++
		scene.Floors[id] = floor
		ensureSceneStructure(scene)
		if scene.Floors[id].WalkableMode != board.WalkableModeUnrestricted {
			t.Fatalf("manual opt-out lost on reload (map=%v)", withMap)
		}
	}
}

func TestRemoveLegacyWalkableLayerBeforeValidation(t *testing.T) {
	scene := newScene("scene", "Legacy cleanup")
	floorID := firstFloorID(scene)
	legacyID := "legacy-walkable"
	scene.Layers[legacyID] = Layer{ID: legacyID, FloorID: floorID, Name: "Игровая область", Kind: legacyLayerKindWalkable, Visible: true, Opacity: 1}
	if validateSceneStructure(scene, map[string]raster.Asset{}, map[string]*Member{}) {
		t.Fatal("legacy walkable layer was accepted as part of the current model")
	}
	if !removeLegacyWalkableLayers(scene) {
		t.Fatal("legacy walkable layer was not reported as migrated")
	}
	if _, ok := scene.Layers[legacyID]; ok {
		t.Fatal("legacy walkable layer remained in current model")
	}
	if !validateSceneStructure(scene, map[string]raster.Asset{}, map[string]*Member{}) {
		t.Fatal("scene became invalid after removing legacy walkable layer")
	}
}

func TestTransitionIgnoresPlayableGeometry(t *testing.T) {
	scene := newScene("scene", "Transitions")
	sourceID := firstFloorID(scene)
	destinationID := "upper"
	scene.Floors[destinationID] = board.Floor{ID: destinationID, Name: "Upper", Order: 1, Opacity: 1, WalkableMode: board.WalkableModeRestricted, WalkableComponents: []geom.WalkableComponent{}}
	addFloorLayers(scene, destinationID)
	destinationPolygon, err := geom.NormalizePolygon(testutil.RectangleInput(0, 0, 100, 100))
	if err != nil {
		t.Fatal(err)
	}
	destination := scene.Floors[destinationID]
	destination.WalkableComponents = []geom.WalkableComponent{{ID: "walkable", Polygon: destinationPolygon}}
	destination.RenderBounds = polygonPointer(destinationPolygon)
	scene.Floors[destinationID] = destination
	transition := Transition{ID: "stairs", Name: "Stairs", EndpointA: TransitionEndpoint{FloorID: sourceID, Position: geom.ScenePoint{X: 10, Y: 10}, Radius: 20}, EndpointB: TransitionEndpoint{FloorID: destinationID, Position: geom.ScenePoint{X: 50, Y: 50}, Radius: 20}, Direction: "bidirectional"}
	if !validTransition(scene, transition) {
		t.Fatal("valid transition was rejected by playable geometry")
	}
	transition.Name = ""
	if !validTransition(scene, transition) {
		t.Fatal("transition with an empty name was rejected")
	}
	scene.Transitions[transition.ID] = transition

	// Geometry edits must not invalidate or disable an existing transition.
	destination.RenderBounds = polygonPointer(testutil.RectangleInput(0, 0, 40, 40))
	destination.GeometryRevision++
	scene.Floors[destinationID] = destination
	if !validTransition(scene, transition) {
		t.Fatal("transition was coupled to current render bounds")
	}
	token := Token{FloorID: sourceID, X: 40, Y: 10}
	if endpoint, ok := transitionForMove(scene, token, geom.ScenePoint{X: 10, Y: 10}); !ok || endpoint != transition.EndpointB {
		t.Fatalf("movement did not trigger geometry-independent transition: %+v, %v", endpoint, ok)
	}
}

func TestFirstMapInitializesOnlyItsFloorRenderBounds(t *testing.T) {
	scene := newScene("scene", "Map defaults")
	lowerID := firstFloorID(scene)
	if !initializeFloorRenderBounds(scene, lowerID, 1200, 800) {
		t.Fatal("first floor map did not initialize render bounds")
	}
	lower := scene.Floors[lowerID]
	if lower.RenderBounds == nil || geom.PolygonBounds(*lower.RenderBounds) != (geom.AABB{MaxX: 1200, MaxY: 800}) || lower.GeometryRevision != 1 {
		t.Fatalf("unexpected first-map render bounds: %#v", lower)
	}
	if initializeFloorRenderBounds(scene, lowerID, 2000, 1600) || geom.PolygonBounds(*scene.Floors[lowerID].RenderBounds) != (geom.AABB{MaxX: 1200, MaxY: 800}) {
		t.Fatal("later map changed established render bounds")
	}
	upperID := "upper"
	scene.Floors[upperID] = board.Floor{ID: upperID, Name: "Upper"}
	addFloorLayers(scene, upperID)
	if !initializeFloorRenderBounds(scene, upperID, 600, 400) || geom.PolygonBounds(*scene.Floors[upperID].RenderBounds) != (geom.AABB{MaxX: 600, MaxY: 400}) {
		t.Fatal("first map on a new floor did not get independent render bounds")
	}
}

func elementFrom(t *testing.T, message map[string]json.RawMessage) SceneElement {
	t.Helper()
	var element SceneElement
	if err := json.Unmarshal(message["element"], &element); err != nil {
		t.Fatal(err)
	}
	return element
}

func TestSceneStructureSeparatesRasterAndTokenAssetRoles(t *testing.T) {
	scene := newScene("scene", "Asset roles")
	floorID := firstFloorID(scene)
	visualLayerID := firstLayerID(scene, floorID)
	tokenLayerID := layerIDByKind(scene, floorID, layerKindTokens)
	assets := map[string]raster.Asset{
		"raster": {ID: "raster", Kind: raster.AssetKindScene, Width: 64, Height: 64, RenderMode: raster.RenderModeBitmap},
		"token":  {ID: "token", Kind: raster.AssetKindToken, Width: 64, Height: 64, RenderMode: raster.RenderModeBitmap},
	}
	scene.Elements["element"] = SceneElement{ID: "element", FloorID: floorID, LayerID: visualLayerID, AssetID: "raster", Transform: raster.Transform{Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Tokens["piece"] = Token{ID: "piece", FloorID: floorID, LayerID: tokenLayerID, Size: 64, Asset: "token"}
	if !validateSceneStructure(scene, assets, map[string]*Member{}) {
		t.Fatal("valid raster element and token portrait were rejected")
	}

	element := scene.Elements["element"]
	element.AssetID = "token"
	scene.Elements["element"] = element
	if validateSceneStructure(scene, assets, map[string]*Member{}) {
		t.Fatal("token portrait was accepted as a visual SceneElement")
	}
	element.AssetID = "raster"
	scene.Elements["element"] = element
	token := scene.Tokens["piece"]
	token.Asset = "raster"
	scene.Tokens["piece"] = token
	if validateSceneStructure(scene, assets, map[string]*Member{}) {
		t.Fatal("SceneElement raster was accepted as a token portrait")
	}
}

func TestPreviousSceneModelIsRejectedExplicitly(t *testing.T) {
	root := t.TempDir()
	mapID := "existing-map"
	member := &Member{ID: "gm", Name: "GM", Role: "gm"}
	floorID, layerID := "floor", "base"
	scene := &Scene{ID: "scene", Name: "Current scene", Published: true, Revision: 7, Bounds: SceneBounds{Width: 12000, Height: 8000}, Floors: map[string]board.Floor{floorID: {ID: floorID, Name: "Этаж 1"}}, Layers: map[string]Layer{layerID: {ID: layerID, FloorID: floorID, Name: "Основа", Visible: true, Opacity: 1}}, Elements: map[string]SceneElement{"map": {ID: "map", FloorID: floorID, LayerID: layerID, AssetID: mapID, Name: "Карта", Transform: raster.Transform{Width: 12000, Height: 8000}, Visible: true, Opacity: 1}}, Tokens: map[string]Token{"hero": {ID: "hero", Name: "Hero", Size: 80}}, Transitions: map[string]Transition{}}
	session := &Session{ID: "campaign", Name: "Campaign", Invite: "invite", Members: map[string]*Member{member.ID: member}, Assets: map[string]raster.Asset{mapID: {ID: mapID, Width: 12000, Height: 8000, Levels: 6, Kind: "map"}}, Keys: map[string]string{"secret": member.ID}, CampaignRevision: 1, Scenes: map[string]*Scene{scene.ID: scene}}
	encoded, err := json.Marshal(map[string]*Session{session.ID: session})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "sessions.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err = testServerNoFatal(root); err == nil || !strings.Contains(err.Error(), "unsupported scene model version") {
		t.Fatalf("old scene model was not rejected explicitly: %v", err)
	}
}

func TestTwoFloorInvariantWalkableAndFloorAwareDelivery(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Two floors"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})

	server.mu.Lock()
	session := server.sessions[gm["session"]]
	scene := firstScene(session)
	lowerID := firstFloorID(scene)
	upperID := "upper"
	scene.Floors[upperID] = board.Floor{ID: upperID, Name: "Этаж 2", Order: 1, Opacity: 1, WalkableMode: board.WalkableModeUnrestricted, WalkableComponents: []geom.WalkableComponent{}}
	addFloorLayers(scene, upperID)
	lower := scene.Floors[lowerID]
	lower.WalkableMode = board.WalkableModeRestricted
	walkablePolygon, err := geom.RectanglePolygon(geom.AABB{MinX: 0, MinY: 0, MaxX: scene.Bounds.Width, MaxY: scene.Bounds.Height})
	if err != nil {
		server.mu.Unlock()
		t.Fatal(err)
	}
	lower.WalkableComponents = []geom.WalkableComponent{{ID: "main", Polygon: walkablePolygon}}
	lower.RenderBounds = &walkablePolygon
	scene.Floors[lowerID] = lower
	var playerMember *Member
	for _, member := range session.Members {
		if member.Role == "player" {
			playerMember = member
		}
	}
	assets := []string{"lower-asset", "upper-asset", "outside-asset"}
	for _, assetID := range assets {
		session.Assets[assetID] = raster.Asset{ID: assetID, Width: 64, Height: 64, Kind: "map", RenderMode: "bitmap"}
	}
	scene.Elements["lower"] = SceneElement{ID: "lower", FloorID: lowerID, LayerID: firstLayerID(scene, lowerID), AssetID: "lower-asset", Transform: raster.Transform{X: 10, Y: 10, Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Elements["upper"] = SceneElement{ID: "upper", FloorID: upperID, LayerID: firstLayerID(scene, upperID), AssetID: "upper-asset", Transform: raster.Transform{X: 20, Y: 20, Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Elements["outside"] = SceneElement{ID: "outside", FloorID: lowerID, LayerID: firstLayerID(scene, lowerID), AssetID: "outside-asset", Transform: raster.Transform{X: scene.Bounds.Width + 100, Y: 10, Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Tokens["hero"] = Token{ID: "hero", Name: "Hero", FloorID: lowerID, LayerID: layerIDByKind(scene, lowerID, layerKindTokens), X: 50, Y: 50, Size: 80, OwnerIDs: []string{playerMember.ID}}
	scene.Tokens["zz-upper"] = Token{ID: "zz-upper", Name: "Upper", FloorID: upperID, LayerID: layerIDByKind(scene, upperID, layerKindTokens), X: 60, Y: 60, Size: 80, OwnerIDs: []string{playerMember.ID}}
	scene.Transitions["stairs"] = Transition{ID: "stairs", Name: "Лестница", EndpointA: TransitionEndpoint{FloorID: lowerID, Position: geom.ScenePoint{X: 70, Y: 70}, Radius: 48}, EndpointB: TransitionEndpoint{FloorID: upperID, Position: geom.ScenePoint{X: 80, Y: 80}, Radius: 48}, Direction: "bidirectional", ShowToPlayers: true, ShowName: true}
	migrateLegacyTokenCharacters(session)
	rebuildCharacterReferences(session)
	scene.Revision++
	scene.rebuildRuntime()
	region := SceneRegion{Left: 0, Top: 0, Right: scene.Bounds.Width + 1000, Bottom: 1000}
	snapshot := server.snapshotSceneAtFloor(session, playerMember, scene.ID, &region, lowerID).(map[string]any)
	elements := snapshot["elements"].(map[string]SceneElement)
	layers := snapshot["layers"].(map[string]Layer)
	markers := snapshot["transitionMarkers"].([]map[string]any)
	if len(markers) != 1 || markers[0]["name"] != "Лестница" || markers[0]["floorId"] != lowerID {
		t.Fatalf("player transition marker lost its public name or floor: %#v", markers)
	}
	if elements["lower"].ID == "" || elements["upper"].ID != "" || elements["outside"].ID != "" {
		t.Fatalf("zero-alpha or out-of-bounds floor content leaked: %#v", elements)
	}
	for _, layer := range layers {
		if layer.Kind != layerKindVisual && layer.Kind != layerKindTokens {
			t.Fatalf("legacy layer leaked to player: %#v", layer)
		}
	}
	if assetVisibleTo(session, playerMember, scene.ID, "upper-asset") || assetVisibleTo(session, playerMember, scene.ID, "outside-asset") {
		t.Fatal("asset authorization ignored compositing floor or render bounds")
	}
	if !assetVisibleToAtToken(session, playerMember, scene.ID, "upper-asset", "zz-upper") {
		t.Fatal("asset authorization ignored the validated active token floor")
	}
	upper := scene.Floors[upperID]
	upper.OpacityWhenViewedFromBelow = .5
	scene.Floors[upperID] = upper
	scene.Revision++
	scene.rebuildRuntime()
	snapshot = server.snapshotSceneAtFloor(session, playerMember, scene.ID, &region, lowerID).(map[string]any)
	elements = snapshot["elements"].(map[string]SceneElement)
	if elements["upper"].ID == "" || !assetVisibleTo(session, playerMember, scene.ID, "upper-asset") {
		t.Fatal("visible upper floor was not delivered and authorized")
	}
	lower = scene.Floors[lowerID]
	lower.Opacity = 0
	scene.Floors[lowerID] = lower
	hero := scene.Tokens["hero"]
	hero.FloorID, hero.LayerID = upperID, layerIDByKind(scene, upperID, layerKindTokens)
	scene.Tokens[hero.ID] = hero
	scene.Revision++
	scene.rebuildRuntime()
	snapshot = server.snapshotSceneAtFloor(session, playerMember, scene.ID, &region, upperID).(map[string]any)
	elements = snapshot["elements"].(map[string]SceneElement)
	if elements["upper"].ID == "" || elements["lower"].ID != "" || assetVisibleTo(session, playerMember, scene.ID, "lower-asset") {
		t.Fatal("zero-alpha lower floor was delivered while viewing the upper floor")
	}
	lower.Opacity = 1
	scene.Floors[lowerID] = lower
	hero.FloorID, hero.LayerID = lowerID, layerIDByKind(scene, lowerID, layerKindTokens)
	scene.Tokens[hero.ID] = hero
	scene.Revision++
	scene.rebuildRuntime()
	server.mu.Unlock()

	gmWS := dial(t, host.URL, gm)
	read(t, gmWS, "snapshot")
	gmWS.WriteJSON(Command{Type: "floorCreate", Client: "floor-limit", Seq: 1, SceneID: scene.ID, Floor: board.Floor{Name: "Этаж 3", Order: 2}})
	ack := read(t, gmWS, "ack")
	var issue string
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("third floor was accepted")
	}
	tokenLayerID := layerIDByKind(scene, lowerID, layerKindTokens)
	gmWS.WriteJSON(Command{Type: "layerDelete", Client: "special-layer", Seq: 1, SceneID: scene.ID, Layer: Layer{ID: tokenLayerID}})
	ack = read(t, gmWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("token layer was deleted")
	}
	gmWS.WriteJSON(Command{Type: "elementCreate", Client: "special-layer", Seq: 2, SceneID: scene.ID, Element: SceneElement{FloorID: lowerID, LayerID: tokenLayerID, AssetID: "lower-asset", Transform: raster.Transform{Width: 64, Height: 64}, Visible: true, Opacity: 1}})
	ack = read(t, gmWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("scene element was placed into token layer")
	}

	gmWS.WriteJSON(Command{Type: "elementFixRotation", Client: "fix-rotation-disabled", Seq: 1, SceneID: scene.ID, Element: SceneElement{ID: "lower"}})
	ack = read(t, gmWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue != "Фиксация ротации отключена" {
		t.Fatalf("disabled fix rotation returned unexpected error: %q", issue)
	}
	server.mu.Lock()
	if len(server.rotationJobs) != 0 {
		server.mu.Unlock()
		t.Fatal("disabled fix rotation started a background job")
	}
	server.mu.Unlock()

	playerWS := dial(t, host.URL, player)
	read(t, playerWS, "snapshot")
	playerWS.WriteJSON(Command{Type: "move", SceneID: scene.ID, Token: Token{ID: "hero", X: scene.Bounds.Width + 500, Y: 50}})
	blocked := read(t, playerWS, "error")
	var operation, errorCode, blockedSceneID, blockedID string
	var blockedX, blockedY float64
	json.Unmarshal(blocked["operation"], &operation)
	json.Unmarshal(blocked["errorCode"], &errorCode)
	json.Unmarshal(blocked["sceneId"], &blockedSceneID)
	json.Unmarshal(blocked["id"], &blockedID)
	json.Unmarshal(blocked["x"], &blockedX)
	json.Unmarshal(blocked["y"], &blockedY)
	if operation != "move" || errorCode != movementBlockedErrorCode || blockedSceneID != scene.ID || blockedID != "hero" || blockedX != 50 || blockedY != 50 {
		t.Fatalf("preview rejection did not return compact authoritative correction: %#v", blocked)
	}
	playerWS.WriteJSON(Command{Type: "final", Client: "other-floor", Seq: 1, SceneID: scene.ID, Token: Token{ID: "zz-upper", X: 100, Y: 100}})
	ack = read(t, playerWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("player moved a controlled token on the other floor")
	}
	playerWS.WriteJSON(Command{Type: "final", Client: "walkable-player", Seq: 1, SceneID: scene.ID, Token: Token{ID: "hero", X: scene.Bounds.Width + 500, Y: 50}})
	ack = read(t, playerWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("player moved token outside walkable bounds")
	}
	json.Unmarshal(ack["errorCode"], &errorCode)
	if errorCode != movementBlockedErrorCode {
		t.Fatalf("reliable movement rejection was not typed: %q", errorCode)
	}
	server.mu.Lock()
	if token := scene.Tokens["hero"]; token.X != 50 || token.Y != 50 {
		t.Fatalf("rejected movement changed state: %#v", token)
	}
	server.mu.Unlock()

	gmWS.WriteJSON(Command{Type: "final", Client: "walkable-gm", Seq: 1, SceneID: scene.ID, Token: Token{ID: "hero", X: scene.Bounds.Width + 500, Y: 50}})
	read(t, gmWS, "upsert")
	ack = read(t, gmWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue != "" {
		t.Fatalf("GM administrative movement was rejected: %s", issue)
	}
	playerWS.WriteJSON(Command{Type: "final", Client: "walkable-player", Seq: 2, SceneID: scene.ID, Token: Token{ID: "hero", X: 50, Y: 50}})
	ack = read(t, playerWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("player moved a token that already started outside walkable geometry")
	}
}

func testServerNoFatal(root string) (*Server, error) { return newServer(root) }

func TestSceneElementRegionVisibilityAndAssetAccess(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Element visibility"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})

	server.mu.Lock()
	session := server.sessions[gm["session"]]
	scene := firstScene(session)
	floorID := firstFloorID(scene)
	visibleLayerID := firstLayerID(scene, floorID)
	hiddenLayerID := "hidden-layer"
	scene.Layers[hiddenLayerID] = Layer{ID: hiddenLayerID, FloorID: floorID, Name: "GM only", Order: 10, Visible: false, Opacity: 1}
	for _, assetID := range []string{"near-element", "far-element", "hidden-element"} {
		session.Assets[assetID] = raster.Asset{ID: assetID, Filename: assetID + ".png", MimeType: "image/png", Width: 64, Height: 64, Levels: 1, Kind: "token", RetentionPolicy: raster.AssetReclaimable}
	}
	scene.Elements["near"] = SceneElement{ID: "near", AssetID: "near-element", FloorID: floorID, LayerID: visibleLayerID, Transform: raster.Transform{X: 100, Y: 100, Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Elements["far"] = SceneElement{ID: "far", AssetID: "far-element", FloorID: floorID, LayerID: visibleLayerID, Transform: raster.Transform{X: 20000, Y: 20000, Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Elements["hidden"] = SceneElement{ID: "hidden", AssetID: "hidden-element", FloorID: floorID, LayerID: hiddenLayerID, Transform: raster.Transform{X: 120, Y: 120, Width: 64, Height: 64}, Visible: true, Opacity: 1}
	scene.Revision++
	scene.rebuildRuntime()
	server.mu.Unlock()

	ws := dialRaw(t, host.URL, player)
	home := read(t, ws, "campaignSnapshot")
	var summaries []SceneSummary
	json.Unmarshal(home["scenes"], &summaries)
	ws.WriteJSON(Command{Type: "subscribe", SceneID: summaries[0].ID})
	read(t, ws, "snapshot")
	region := SceneRegion{Left: 0, Top: 0, Right: 1000, Bottom: 1000}
	ws.WriteJSON(Command{Type: "view", SceneID: scene.ID, Region: &region})
	loaded := read(t, ws, "snapshot")
	var elements map[string]SceneElement
	var assets map[string]raster.Asset
	json.Unmarshal(loaded["elements"], &elements)
	json.Unmarshal(loaded["assets"], &assets)
	if len(elements) != 1 || elements["near"].ID == "" || elements["far"].ID != "" || elements["hidden"].ID != "" {
		t.Fatalf("region snapshot leaked element state: %#v", elements)
	}
	if len(assets) != 1 || assets["near-element"].ID == "" || assets["far-element"].ID != "" || assets["hidden-element"].ID != "" {
		t.Fatalf("region snapshot leaked element asset metadata: %#v", assets)
	}
	farRegion := SceneRegion{Left: 19000, Top: 19000, Right: 21000, Bottom: 21000}
	ws.WriteJSON(Command{Type: "view", SceneID: scene.ID, Region: &farRegion})
	patch := read(t, ws, "regionPatch")
	var entered map[string]SceneElement
	var removed []string
	json.Unmarshal(patch["elements"], &entered)
	json.Unmarshal(patch["removedElements"], &removed)
	if len(entered) != 1 || entered["far"].ID == "" || len(removed) != 1 || removed[0] != "near" {
		t.Fatalf("incorrect element region delta: %s", patch)
	}
	req, _ := http.NewRequest(http.MethodGet, host.URL+"/api/asset/hidden-element/token.png?session="+gm["session"]+"&scene="+scene.ID, nil)
	req.Header.Set("Authorization", "Bearer "+player["key"])
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("hidden layer asset returned %s", res.Status)
	}
}

func TestSceneContentCRUDTransformReuseAndRetention(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Content"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	session := server.sessions[gm["session"]]
	scene := firstScene(session)
	asset := raster.Asset{ID: "shared-image", Filename: "chair.png", MimeType: "image/png", Width: 300, Height: 400, Levels: 1, Kind: "map", RetentionPolicy: raster.AssetReclaimable}
	session.Assets[asset.ID] = asset
	refreshAssetOrphans(session, time.Unix(100, 0))
	server.dirty = true
	if err := server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	writes := server.writes
	server.mu.Unlock()

	create := func(seq uint64, x float64) SceneElement {
		ws.WriteJSON(Command{Type: "elementCreate", Client: "content", Seq: seq, SceneID: scene.ID, Element: SceneElement{AssetID: asset.ID, FloorID: firstFloorID(scene), LayerID: firstLayerID(scene, firstFloorID(scene)), Name: "Chair", Transform: raster.Transform{X: x, Y: 20, Width: 150, Height: 200}, Visible: true, Opacity: 1}})
		element := elementFrom(t, read(t, ws, "elementUpsert"))
		if ack := read(t, ws, "ack"); string(ack["error"]) != "null" && string(ack["error"]) != `""` {
			t.Fatalf("create rejected: %s", ack["error"])
		}
		return element
	}
	first := create(1, 10)
	second := create(2, 300)
	if first.ID == second.ID || first.AssetID != second.AssetID {
		t.Fatalf("asset was not reused: %+v %+v", first, second)
	}
	otherLayer := ""
	for layerID, layer := range scene.Layers {
		if layerID != first.LayerID && layer.FloorID == first.FloorID && layer.Kind == layerKindVisual {
			otherLayer = layerID
		}
	}
	ws.WriteJSON(Command{Type: "elementUpdate", Client: "content", Seq: 3, SceneID: scene.ID, Element: SceneElement{ID: first.ID}, ElementProperties: ElementProperties{FloorID: &first.FloorID, LayerID: &otherLayer, ZOrder: func() *int { value := 12; return &value }()}})
	movedLayer := elementFrom(t, read(t, ws, "elementUpsert"))
	read(t, ws, "ack")
	if movedLayer.LayerID != otherLayer || movedLayer.ZOrder != 12 {
		t.Fatalf("element layer/z-order update failed: %+v", movedLayer)
	}
	order := 50
	ws.WriteJSON(Command{Type: "layerUpdate", Client: "content", Seq: 4, SceneID: scene.ID, Layer: Layer{ID: otherLayer}, LayerProperties: LayerProperties{Order: &order}})
	read(t, ws, "snapshot")
	read(t, ws, "ack")
	if scene.Layers[otherLayer].Order != order {
		t.Fatal("layer order was not updated")
	}

	transform := raster.Transform{X: 900, Y: 700, Width: 240, Height: 320, Rotation: 37}
	server.mu.Lock()
	beforeTransformWrites := server.writes
	server.mu.Unlock()
	ws.WriteJSON(Command{Type: "elementTransform", Client: "positions", Seq: 1, SceneID: scene.ID, Element: SceneElement{ID: first.ID, Transform: transform}})
	updated := elementFrom(t, read(t, ws, "elementUpsert"))
	read(t, ws, "ack")
	server.mu.Lock()
	if server.writes != beforeTransformWrites+1 {
		t.Fatal("final editor transform must commit once before acknowledgement")
	}
	if scene.Elements[first.ID].Transform != transform {
		t.Fatal("authoritative transform was not updated")
	}
	revisionAfterTransform := scene.Revision
	server.mu.Unlock()
	ws.WriteJSON(Command{Type: "elementTransform", Client: "positions", Seq: 2, SceneID: scene.ID, Element: SceneElement{ID: first.ID, Transform: transform}})
	read(t, ws, "ack")
	server.mu.Lock()
	if server.writes != beforeTransformWrites+1 || scene.Revision != revisionAfterTransform {
		t.Fatal("no-op transform created a revision or disk write")
	}
	server.mu.Unlock()

	floorID := firstFloorID(scene)
	expectedGeometryRevision := scene.Floors[floorID].GeometryRevision
	renderBounds, err := geom.RectanglePolygon(geom.AABB{MinX: -100, MinY: -200, MaxX: 20000, MaxY: 18000})
	if err != nil {
		t.Fatal(err)
	}
	ws.WriteJSON(Command{Type: "setRenderBounds", Client: "content", Seq: 5, SceneID: scene.ID, FloorID: floorID, ExpectedGeometryRevision: &expectedGeometryRevision, RenderBounds: &renderBounds})
	read(t, ws, "snapshot")
	read(t, ws, "ack")
	server.mu.Lock()
	if scene.Floors[floorID].RenderBounds == nil || !board.PolygonsEqual(*scene.Floors[floorID].RenderBounds, renderBounds) || scene.Elements[first.ID].Transform != updated.Transform || server.writes <= writes {
		t.Fatal("render bounds update moved content or did not persist pending transform")
	}
	server.mu.Unlock()
	// Continue on the restarted server. Startup migrations can advance the
	// SQLite generation, making the original writer stale.
	ws.Close()
	host.Close()
	if err := server.stop(); err != nil {
		t.Fatal(err)
	}
	server = testServer(t, root)
	session = server.sessions[gm["session"]]
	scene = session.Scenes[scene.ID]
	if scene.Floors[floorID].RenderBounds == nil || !board.PolygonsEqual(*scene.Floors[floorID].RenderBounds, renderBounds) || scene.Elements[first.ID].Transform != transform || scene.Elements[first.ID].LayerID != otherLayer {
		t.Fatal("scene hierarchy/transform did not survive restart")
	}
	host = httptest.NewServer(server.routes())
	defer host.Close()
	ws = dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	ws.WriteJSON(Command{Type: "elementDelete", Client: "content", Seq: 6, SceneID: scene.ID, Element: SceneElement{ID: first.ID}})
	read(t, ws, "elementDelete")
	read(t, ws, "ack")
	ws.WriteJSON(Command{Type: "elementDelete", Client: "content", Seq: 7, SceneID: scene.ID, Element: SceneElement{ID: second.ID}})
	read(t, ws, "elementDelete")
	read(t, ws, "ack")
	server.mu.Lock()
	pinned := session.Assets[asset.ID]
	withoutHistory := *session
	withoutHistory.Assets = map[string]raster.Asset{asset.ID: pinned}
	withoutHistory.edits = nil
	refreshAssetOrphans(&withoutHistory, time.Now())
	server.mu.Unlock()
	if pinned.OrphanSince != nil || withoutHistory.Assets[asset.ID].OrphanSince == nil {
		t.Fatal("only undo history should keep the deleted elements' image alive")
	}

	ws.WriteJSON(Command{Type: "assetRetention", Client: "content", Seq: 8, SceneID: scene.ID, AssetID: asset.ID, RetentionPolicy: raster.AssetKeep})
	read(t, ws, "snapshot")
	read(t, ws, "ack")
	server.mu.Lock()
	kept := session.Assets[asset.ID]
	server.mu.Unlock()
	if kept.RetentionPolicy != raster.AssetKeep || kept.OrphanSince != nil {
		t.Fatalf("keep asset remained orphan: %+v", kept)
	}
}

func TestFloorTransitionAndPlayerPermissions(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Floors"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	gmWS := dial(t, host.URL, gm)
	read(t, gmWS, "snapshot")
	playerWS := dial(t, host.URL, player)
	playerSnapshot := read(t, playerWS, "snapshot")
	var playerMember Member
	json.Unmarshal(playerSnapshot["you"], &playerMember)

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sourceFloor := firstFloorID(scene)
	server.mu.Unlock()
	gmWS.WriteJSON(Command{Type: "floorCreate", Client: "gm-content", Seq: 1, SceneID: scene.ID, Floor: board.Floor{Name: "Этаж 2", Order: 1}})
	read(t, gmWS, "snapshot")
	read(t, gmWS, "ack")
	server.mu.Lock()
	destinationFloor := ""
	for floorID := range scene.Floors {
		if floorID != sourceFloor {
			destinationFloor = floorID
		}
	}
	server.mu.Unlock()

	gmWS.WriteJSON(Command{Type: "create", Client: "gm-content", Seq: 2, SceneID: scene.ID, Token: Token{Name: "Climber", FloorID: sourceFloor, X: 50, Y: 50, Size: 80, OwnerIDs: []string{playerMember.ID}}})
	token := tokenFrom(t, read(t, gmWS, "upsert"))
	read(t, gmWS, "ack")
	read(t, playerWS, "upsert")
	transition := Transition{Name: "Stairs", EndpointA: TransitionEndpoint{FloorID: sourceFloor, Position: geom.ScenePoint{X: 100, Y: 100}, Radius: 40}, EndpointB: TransitionEndpoint{FloorID: destinationFloor, Position: geom.ScenePoint{X: 500, Y: 600}, Radius: 60}, Direction: "bidirectional"}
	gmWS.WriteJSON(Command{Type: "transitionCreate", Client: "gm-content", Seq: 3, SceneID: scene.ID, Transition: transition})
	transitionSnapshot := read(t, gmWS, "snapshot")
	read(t, gmWS, "ack")
	read(t, playerWS, "snapshot")
	var transitions map[string]Transition
	json.Unmarshal(transitionSnapshot["transitions"], &transitions)
	for _, current := range transitions {
		transition = current
	}

	playerWS.WriteJSON(Command{Type: "final", Client: "player-content", Seq: 1, SceneID: scene.ID, Token: Token{ID: token.ID, FloorID: sourceFloor, X: 100, Y: 100}})
	var locator TokenLocator
	if err := json.Unmarshal(read(t, playerWS, "tokenLocatorUpsert")["locator"], &locator); err != nil {
		t.Fatal(err)
	}
	movedSnapshot := read(t, playerWS, "snapshot")
	read(t, playerWS, "ack")
	var movedTokens map[string]Token
	json.Unmarshal(movedSnapshot["tokens"], &movedTokens)
	moved := movedTokens[token.ID]
	if moved.TransitionRevision == 0 || moved.TransitionRevision != locator.TransitionRevision || locator.FloorID != destinationFloor {
		t.Fatalf("floor transition not announced to the controller: %+v / %+v", moved, locator)
	}
	if moved.FloorID != destinationFloor || moved.X != 500 || moved.Y != 600 {
		t.Fatalf("transition failed: %+v", moved)
	}

	// A final event queued before the teleport must not continue the old drag on
	// the destination floor. It is acknowledged as an idempotent no-op so a
	// normal transition does not produce a misleading client error.
	playerWS.WriteJSON(Command{Type: "final", Client: "player-content", Seq: 2, SceneID: scene.ID, Token: Token{ID: token.ID, FloorID: sourceFloor, X: 130, Y: 100}})
	ack := read(t, playerWS, "ack")
	var issue string
	json.Unmarshal(ack["error"], &issue)
	if issue != "" {
		t.Fatalf("stale final after transition returned an error: %s", issue)
	}
	server.mu.Lock()
	afterStale := scene.Tokens[token.ID]
	server.mu.Unlock()
	if afterStale.FloorID != destinationFloor || afterStale.X != 500 || afterStale.Y != 600 {
		t.Fatalf("stale final moved teleported token: %+v", afterStale)
	}

	// Being placed inside B does not immediately trigger B -> A. The token must
	// leave the zone first and then enter it again.
	playerWS.WriteJSON(Command{Type: "final", Client: "player-content", Seq: 3, SceneID: scene.ID, Token: Token{ID: token.ID, FloorID: destinationFloor, X: 600, Y: 600}})
	read(t, playerWS, "upsert")
	read(t, playerWS, "ack")
	playerWS.WriteJSON(Command{Type: "final", Client: "player-content", Seq: 4, SceneID: scene.ID, Token: Token{ID: token.ID, FloorID: destinationFloor, X: 540, Y: 600}})
	backSnapshot := read(t, playerWS, "snapshot")
	read(t, playerWS, "ack")
	json.Unmarshal(backSnapshot["tokens"], &movedTokens)
	backAtA := movedTokens[token.ID]
	if backAtA.TransitionRevision <= moved.TransitionRevision || backAtA.FloorID != sourceFloor || backAtA.X != 100 || backAtA.Y != 100 {
		t.Fatalf("reverse transition failed: %+v", backAtA)
	}

	back := destinationFloor
	playerWS.WriteJSON(Command{Type: "properties", Client: "player-content", Seq: 5, SceneID: scene.ID, Token: Token{ID: token.ID}, Properties: Properties{FloorID: &back}})
	ack = read(t, playerWS, "ack")
	json.Unmarshal(ack["error"], &issue)
	if issue == "" {
		t.Fatal("player changed token floor without transition")
	}
	server.mu.Lock()
	current := scene.Tokens[token.ID]
	server.mu.Unlock()
	if current.FloorID != sourceFloor {
		t.Fatal("rejected floor change mutated token")
	}
}

func TestSameFloorTransitionRejectsStaleMovement(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Portal"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")
	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	floor := firstFloorID(scene)
	server.mu.Unlock()

	ws.WriteJSON(Command{Type: "create", Client: "creation", Seq: 1, SceneID: scene.ID, Token: Token{FloorID: floor, X: 40, Y: 100, Size: 30, TransitionRevision: 999}})
	token := tokenFrom(t, read(t, ws, "upsert"))
	read(t, ws, "ack")
	if token.TransitionRevision != 0 {
		t.Fatal("new token inherited a client-supplied transition")
	}
	portal := Transition{Name: "Portal", Direction: "AToB",
		EndpointA: TransitionEndpoint{FloorID: floor, Position: geom.ScenePoint{X: 100, Y: 100}, Radius: 20},
		EndpointB: TransitionEndpoint{FloorID: floor, Position: geom.ScenePoint{X: 50000, Y: 50000}, Radius: 20}}
	ws.WriteJSON(Command{Type: "transitionCreate", Client: "creation", Seq: 2, SceneID: scene.ID, Transition: portal})
	read(t, ws, "snapshot")
	read(t, ws, "ack")

	ws.WriteJSON(Command{Type: "view", SceneID: scene.ID, Region: &SceneRegion{Left: 0, Top: 0, Right: 800, Bottom: 600}})
	read(t, ws, "regionPatch")
	move := Command{Type: "move", Client: "controls", SceneID: scene.ID, ExpectedTransitionRevision: &token.TransitionRevision, Token: Token{ID: token.ID, FloorID: floor, X: 100, Y: 100}}
	ws.WriteJSON(move)
	var exit GMTokenLocator
	if err := json.Unmarshal(read(t, ws, "tokenCatalogUpsert")["locator"], &exit); err != nil {
		t.Fatal(err)
	}
	if exit.ID != token.ID || exit.TransitionRevision == 0 || exit.X != 50000 || exit.Y != 50000 {
		t.Fatalf("missing off-screen destination: %+v", exit)
	}
	move.Token.X = 140
	ws.WriteJSON(move)
	move.Type, move.Seq, move.Token.X = "final", 1, 150
	ws.WriteJSON(move)
	ack := read(t, ws, "ack")
	var issue string
	json.Unmarshal(ack["error"], &issue)
	server.mu.Lock()
	after := scene.Tokens[token.ID]
	server.mu.Unlock()
	if issue != "" || after.X != exit.X || after.Y != exit.Y || after.TransitionRevision != exit.TransitionRevision {
		t.Fatalf("old gesture moved the token back: %+v, %q", after, issue)
	}
	ws.WriteJSON(Command{Type: "view", SceneID: scene.ID, Region: &SceneRegion{Left: 49500, Top: 49500, Right: 50500, Bottom: 50500}})
	var loaded map[string]Token
	if err := json.Unmarshal(read(t, ws, "regionPatch")["tokens"], &loaded); err != nil || loaded[token.ID].TransitionRevision != exit.TransitionRevision {
		t.Fatalf("exit region does not match locator: %+v, %v", loaded[token.ID], err)
	}

	move.Seq, move.Token.X, move.Token.Y, move.ExpectedTransitionRevision = 2, exit.X+5, exit.Y, &exit.TransitionRevision
	ws.WriteJSON(move)
	read(t, ws, "ack")
	server.mu.Lock()
	after = scene.Tokens[token.ID]
	server.mu.Unlock()
	if after.X != exit.X+5 || after.Y != exit.Y || after.TransitionRevision != exit.TransitionRevision {
		t.Fatalf("new movement failed after transition: %+v", after)
	}
}

func TestPlayerActiveTokenControlsFloorAndNavigation(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Active token"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	secondPlayer := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Second player"})

	server.mu.Lock()
	session := server.sessions[gm["session"]]
	// Only the two players connect during this navigation test.
	session.Simulation.Activity = "members"
	member := session.Members[session.Keys[player["key"]]]
	secondMember := session.Members[session.Keys[secondPlayer["key"]]]
	scene := firstScene(session)
	lowerFloor := firstFloorID(scene)
	upperFloor := id()
	scene.Floors[upperFloor] = board.Floor{ID: upperFloor, Name: "Upper", Order: 1, Opacity: 1, WalkableMode: board.WalkableModeUnrestricted, WalkableComponents: []geom.WalkableComponent{}}
	addFloorLayers(scene, upperFloor)
	owners := []string{member.ID, secondMember.ID}
	lower := Token{ID: "owned-lower", Name: "Lower", OwnerIDs: append([]string(nil), owners...), FloorID: lowerFloor, LayerID: layerIDByKind(scene, lowerFloor, layerKindTokens), X: 100, Y: 120, Size: 80, Asset: "lower-secret"}
	upper := Token{ID: "owned-upper", Name: "Upper", OwnerIDs: append([]string(nil), owners...), FloorID: upperFloor, LayerID: layerIDByKind(scene, upperFloor, layerKindTokens), X: 2400, Y: 1800, Size: 80, Asset: "upper-secret"}
	foreign := Token{ID: "foreign-upper", Name: "Foreign", OwnerIDs: []string{}, FloorID: upperFloor, LayerID: upper.LayerID, X: 2450, Y: 1800, Size: 80}
	scene.Tokens[lower.ID], scene.Tokens[upper.ID], scene.Tokens[foreign.ID] = lower, upper, foreign
	scene.Revision++
	scene.rebuildRuntime()
	server.mu.Unlock()

	ws := dialRaw(t, host.URL, player)
	read(t, ws, "campaignSnapshot")
	if err := ws.WriteJSON(Command{Type: "subscribe", SceneID: scene.ID, ActiveTokenID: upper.ID}); err != nil {
		t.Fatal(err)
	}
	initial := read(t, ws, "snapshot")
	var currentFloor, activeToken string
	json.Unmarshal(initial["currentFloorId"], &currentFloor)
	json.Unmarshal(initial["activeTokenId"], &activeToken)
	if currentFloor != upperFloor || activeToken != upper.ID {
		t.Fatalf("saved active token was not accepted: floor=%s token=%s", currentFloor, activeToken)
	}
	var owned map[string]TokenLocator
	json.Unmarshal(initial["ownedTokens"], &owned)
	if len(owned) != 2 || owned[lower.ID].ID == "" || owned[upper.ID].ID == "" || owned[foreign.ID].ID != "" {
		t.Fatalf("wrong navigation token set: %+v", owned)
	}
	encodedOwned, err := json.Marshal(owned)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedOwned), "asset") || strings.Contains(string(encodedOwned), "characterInstanceId") {
		t.Fatal("navigation list disclosed artwork or character data")
	}

	region := SceneRegion{Left: 0, Top: 0, Right: 800, Bottom: 600}
	if err := ws.WriteJSON(Command{Type: "activeToken", SceneID: scene.ID, ActiveTokenID: lower.ID, Focus: true, Region: &region}); err != nil {
		t.Fatal(err)
	}
	lowerSnapshot := read(t, ws, "snapshot")
	json.Unmarshal(lowerSnapshot["currentFloorId"], &currentFloor)
	if currentFloor != lowerFloor {
		t.Fatalf("active lower token selected floor %s", currentFloor)
	}
	var focused SceneRegion
	json.Unmarshal(lowerSnapshot["region"], &focused)
	if (focused.Left+focused.Right)/2 != lower.X || (focused.Top+focused.Bottom)/2 != lower.Y {
		t.Fatalf("focused region is not centered on token: %+v", focused)
	}

	// WebSocket ordering makes the active-token switch authoritative before the
	// immediately following drag update, including a token on an unseen Floor.
	ws.WriteJSON(Command{Type: "activeToken", SceneID: scene.ID, ActiveTokenID: upper.ID, Focus: true, Region: &region})
	ws.WriteJSON(Command{Type: "move", SceneID: scene.ID, Token: Token{ID: upper.ID, X: 2500, Y: 1850}})
	read(t, ws, "snapshot")
	move := read(t, ws, "move")
	var movedX, movedY float64
	json.Unmarshal(move["x"], &movedX)
	json.Unmarshal(move["y"], &movedY)
	if movedX != 2500 || movedY != 1850 {
		t.Fatalf("move after active switch was lost: %v %v", movedX, movedY)
	}
	otherWS := dialRaw(t, host.URL, secondPlayer)
	read(t, otherWS, "campaignSnapshot")
	otherWS.WriteJSON(Command{Type: "subscribe", SceneID: scene.ID, ActiveTokenID: lower.ID})
	otherSnapshot := read(t, otherWS, "snapshot")
	json.Unmarshal(otherSnapshot["currentFloorId"], &currentFloor)
	if currentFloor != lowerFloor {
		t.Fatalf("second owner did not select the shared token floor: %s", currentFloor)
	}
	otherWS.WriteJSON(Command{Type: "final", Client: "second-owner", Seq: 1, SceneID: scene.ID, Token: Token{ID: lower.ID, X: 140, Y: 160}})
	secondMove := read(t, otherWS, "ack")
	var secondIssue string
	json.Unmarshal(secondMove["error"], &secondIssue)
	if secondIssue != "" {
		t.Fatalf("second owner could not move shared token: %s", secondIssue)
	}
	ws.WriteJSON(Command{Type: "sync"})
	firstSnapshot := read(t, ws, "snapshot")
	json.Unmarshal(firstSnapshot["activeTokenId"], &activeToken)
	if activeToken != upper.ID {
		t.Fatalf("second connection changed first connection active token to %s", activeToken)
	}

	ws.WriteJSON(Command{Type: "activeToken", SceneID: scene.ID, ActiveTokenID: foreign.ID, Region: &region})
	rejected := read(t, ws, "error")
	var operation string
	json.Unmarshal(rejected["operation"], &operation)
	if operation != "activeToken" {
		t.Fatalf("active token rejection was not typed: %q", operation)
	}
	ws.WriteJSON(Command{Type: "sync"})
	afterReject := read(t, ws, "snapshot")
	json.Unmarshal(afterReject["activeTokenId"], &activeToken)
	if activeToken != upper.ID {
		t.Fatalf("rejected token changed active selection to %s", activeToken)
	}
}

func benchmarkSceneRuntime() (*Scene, board.Floor, Layer) {
	floor := board.Floor{ID: "floor", Name: "Floor", Opacity: 1}
	layer := Layer{ID: "visual", FloorID: floor.ID, Name: "Visual", Kind: layerKindVisual, Visible: true, Opacity: 1}
	scene := &Scene{
		ID: "benchmark", Revision: 1, Bounds: SceneBounds{Width: geom.MaxSceneDimension, Height: geom.MaxSceneDimension},
		Floors: map[string]board.Floor{floor.ID: floor}, Layers: map[string]Layer{layer.ID: layer},
		Elements: map[string]SceneElement{}, Tokens: map[string]Token{}, Transitions: map[string]Transition{},
	}
	return scene, floor, layer
}

func TestSceneElementSpatialIndexBoundsOversizedEntries(t *testing.T) {
	scene, floor, layer := benchmarkSceneRuntime()
	long := SceneElement{ID: "long", FloorID: floor.ID, LayerID: layer.ID, Visible: true, Opacity: 1, Transform: raster.Transform{X: -20_000, Y: -50, Width: 50_000, Height: 100}}
	scene.Elements[long.ID] = long
	runtime := newSceneRuntime(scene)
	scene.runtime = runtime
	if _, oversized := runtime.oversizedElements[long.ID]; oversized {
		t.Fatal("axis-aligned thin element was classified as oversized")
	}
	if got := len(runtime.elementCells[long.ID]); got > maxElementSpatialCells || got >= 100 {
		t.Fatalf("thin element used %d cells", got)
	}
	if got := runtime.queryElements(SceneRegion{Left: -20_010, Top: -60, Right: -19_990, Bottom: 60}); len(got) != 1 || got[0].ID != long.ID {
		t.Fatalf("negative-coordinate boundary query missed element: %+v", got)
	}

	rotated := long
	rotated.Transform.Rotation = 45
	scene.Elements[long.ID] = rotated
	scene.Revision++
	scene.applyElementRuntimeChange(long, true, rotated, true)
	if _, oversized := runtime.oversizedElements[long.ID]; !oversized {
		t.Fatal("large rotated AABB did not use oversized storage")
	}
	if len(runtime.elementCells[long.ID]) != 0 {
		t.Fatal("oversized element retained grid cells")
	}
	scene.Elements[long.ID] = long
	scene.Revision++
	scene.applyElementRuntimeChange(rotated, true, long, true)
	if _, oversized := runtime.oversizedElements[long.ID]; oversized || len(runtime.elementCells[long.ID]) == 0 {
		t.Fatal("resized element did not return to grid storage")
	}
	scene.Elements[long.ID] = rotated
	scene.Revision++
	scene.applyElementRuntimeChange(long, true, rotated, true)

	giant := SceneElement{ID: "giant", FloorID: floor.ID, LayerID: layer.ID, Visible: true, Opacity: 1, Transform: raster.Transform{X: 0, Y: 0, Width: geom.MaxSceneDimension, Height: geom.MaxSceneDimension, Rotation: 13}}
	scene.Elements[giant.ID] = giant
	scene.Revision++
	scene.applyElementRuntimeChange(SceneElement{}, false, giant, true)
	if _, oversized := runtime.oversizedElements[giant.ID]; !oversized || len(runtime.elementCells[giant.ID]) != 0 {
		t.Fatal("maximum element allocated spatial cells")
	}
	if got := runtime.queryElements(SceneRegion{Left: 499_900, Top: 499_900, Right: 500_100, Bottom: 500_100}); len(got) == 0 {
		t.Fatal("oversized element was not queryable")
	}

	delete(scene.Elements, long.ID)
	scene.Revision++
	scene.applyElementRuntimeChange(rotated, true, SceneElement{}, false)
	if _, ok := runtime.oversizedElements[long.ID]; ok {
		t.Fatal("delete retained oversized entry")
	}
	scene.rebuildRuntime()
	if _, ok := scene.runtime.oversizedElements[giant.ID]; !ok || scene.runtime.elementIndexed != 1 {
		t.Fatal("runtime rebuild lost oversized state")
	}
}

func BenchmarkSceneElementSpatialIndex(b *testing.B) {
	scene, floor, layer := benchmarkSceneRuntime()
	element := SceneElement{ID: "long", FloorID: floor.ID, LayerID: layer.ID, Visible: true, Opacity: 1, Transform: raster.Transform{X: 100, Y: 100, Width: 50_000, Height: 100}}
	runtime := newSceneRuntime(scene)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runtime.addElement(element)
		runtime.removeElement(element)
	}
}

func BenchmarkOversizedElementQuery(b *testing.B) {
	scene, floor, layer := benchmarkSceneRuntime()
	for i := 0; i < 1000; i++ {
		element := SceneElement{ID: fmt.Sprintf("oversized-%d", i), FloorID: floor.ID, LayerID: layer.ID, Visible: true, Opacity: 1, Transform: raster.Transform{X: 0, Y: 0, Width: geom.MaxSceneDimension, Height: geom.MaxSceneDimension, Rotation: float64(i % 90)}}
		scene.Elements[element.ID] = element
	}
	scene.rebuildRuntime()
	region := SceneRegion{Left: 499_900, Top: 499_900, Right: 500_100, Bottom: 500_100}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := len(scene.runtime.queryElements(region)); got != len(scene.Elements) {
			b.Fatalf("query returned %d of %d oversized elements", got, len(scene.Elements))
		}
	}
}

func BenchmarkTokenPositionIndexUpdate(b *testing.B) {
	scene, floor, _ := benchmarkSceneRuntime()
	tokenLayer := Layer{ID: "tokens", FloorID: floor.ID, Name: "Tokens", Kind: layerKindTokens, Visible: true, Opacity: 1}
	scene.Layers[tokenLayer.ID] = tokenLayer
	token := Token{ID: "moving", FloorID: floor.ID, LayerID: tokenLayer.ID, X: 100, Y: 100, Size: 80}
	scene.Tokens[token.ID] = token
	scene.rebuildRuntime()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		old := token
		token.X = 100 + float64(i%100)
		scene.Tokens[token.ID] = token
		scene.Revision++
		scene.applyTokenRuntimeChange(old, true, token, true)
	}
}

func TestSceneObjectMarkerStructureAndGlowThreshold(t *testing.T) {
	scene := newScene("scene", "Markers")
	floor := firstFloorID(scene)
	marker := SceneElement{ID: "marker", FloorID: floor, LayerID: firstLayerID(scene, floor), Name: "Chest", Transform: raster.Transform{Width: 48, Height: 48}, Visible: true, Opacity: 1, Interaction: &ObjectInteraction{}}
	scene.Elements[marker.ID] = marker
	if !validateSceneStructure(scene, nil, map[string]*Member{}) {
		t.Fatal("assetless interactive marker rejected")
	}
	marker.Interaction = nil
	scene.Elements[marker.ID] = marker
	if validateSceneStructure(scene, nil, map[string]*Member{}) {
		t.Fatal("assetless decorative image accepted")
	}
	g := normalizedObjectGlow(ObjectGlowSettings{})
	if g.OcclusionThreshold != 85 || !validObjectGlow(g) {
		t.Fatalf("bad default: %+v", g)
	}
	for _, n := range []int{1, 100} {
		g.OcclusionThreshold = n
		if !validObjectGlow(g) {
			t.Fatalf("valid threshold rejected: %d", n)
		}
	}
	for _, n := range []int{0, 101, -1} {
		g.OcclusionThreshold = n
		if validObjectGlow(g) {
			t.Fatalf("invalid threshold accepted: %d", n)
		}
	}
}

func TestSceneObjectPresetMarkerAndAssignmentCommands(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Objects"})
	ws := dial(t, host.URL, gm)
	defer ws.Close()
	read(t, ws, "snapshot")
	rules, err := ParseRulesetTOML([]byte(executorRules + `
[scene_object.chest]
name = "Chest"
attributes = { dc = 12 }
`))
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	session := server.sessions[gm["session"]]
	session.Ruleset = rules
	scene := firstScene(session)
	floor := firstFloorID(scene)
	layer := firstLayerID(scene, floor)
	asset := raster.Asset{ID: "raster", Filename: "chest.png", Width: 64, Height: 64, Kind: raster.AssetKindScene, RenderMode: raster.RenderModeBitmap}
	session.Assets[asset.ID] = asset
	server.mu.Unlock()
	sendCommand := func(c Command, success bool) SceneElement {
		t.Helper()
		c.Client = "object-placement"
		c.SceneID = scene.ID
		if err := ws.WriteJSON(c); err != nil {
			t.Fatal(err)
		}
		var e SceneElement
		if success {
			e = elementFrom(t, read(t, ws, "elementUpsert"))
		}
		ack := read(t, ws, "ack")
		if (string(ack["error"]) == `""` || string(ack["error"]) == "null") != success {
			t.Fatalf("unexpected ack: %s", ack["error"])
		}
		return e
	}
	geometry := raster.Transform{X: 100, Y: 100, Width: 60, Height: 50, Rotation: 35}
	placement := SceneElement{FloorID: floor, LayerID: layer, Transform: geometry, Visible: true, Opacity: 1}
	marker := sendCommand(Command{Type: "elementCreate", Seq: 1, SceneObjectPresetID: "chest", SceneObjectWithoutAsset: true, Element: placement}, true)
	if marker.AssetID != "" || !activeObject(marker) || marker.Name != "Chest" {
		t.Fatalf("bad marker: %+v", marker)
	}
	placement.AssetID = asset.ID
	placement.Name = "Decoration"
	placement.ZOrder = 17
	placement.Opacity = .6
	decoration := sendCommand(Command{Type: "elementCreate", Seq: 2, Element: placement}, true)
	assigned := sendCommand(Command{Type: "elementUpdate", Seq: 3, SceneObjectPresetID: "chest", Element: SceneElement{ID: decoration.ID}}, true)
	if !activeObject(assigned) || assigned.ID != decoration.ID || assigned.AssetID != decoration.AssetID || assigned.Transform != decoration.Transform || assigned.LayerID != decoration.LayerID || assigned.ZOrder != decoration.ZOrder || assigned.Opacity != decoration.Opacity {
		t.Fatalf("assignment changed geometry: %+v", assigned)
	}
	sendCommand(Command{Type: "elementUpdate", Seq: 4, SceneObjectPresetID: "chest", Element: SceneElement{ID: assigned.ID}}, false)
	reset := sendCommand(Command{Type: "elementUpdate", Seq: 5, Element: SceneElement{ID: assigned.ID}, ElementProperties: ElementProperties{RemoveInteraction: true}}, true)
	if reset.Interaction != nil || reset.AssetID != asset.ID {
		t.Fatalf("bad reset: %+v", reset)
	}
	sendCommand(Command{Type: "elementUpdate", Seq: 6, Element: SceneElement{ID: marker.ID}, ElementProperties: ElementProperties{RemoveInteraction: true}}, false)
}

func TestRectangularTransitionRequiresNewEntry(t *testing.T) {
	scene := newScene("scene", "Transitions")
	floor := firstFloorID(scene)
	a := TransitionEndpoint{FloorID: floor, Position: geom.ScenePoint{X: 100, Y: 100}, Shape: "rect", Width: 60, Height: 20, Rotation: 90}
	b := TransitionEndpoint{FloorID: floor, Position: geom.ScenePoint{X: 200, Y: 200}, Radius: 20}
	transition := Transition{ID: "portal", EndpointA: a, EndpointB: b, Direction: "bidirectional"}
	if !validTransition(scene, transition) {
		t.Fatal("rotated rectangle rejected")
	}
	scene.Transitions[transition.ID] = transition
	token := Token{FloorID: floor, X: 100, Y: 50}
	if _, ok := transitionForMove(scene, token, geom.ScenePoint{X: 125, Y: 100}); ok {
		t.Fatal("outside rotated rectangle triggered")
	}
	if dest, ok := transitionForMove(scene, token, geom.ScenePoint{X: 100, Y: 70}); !ok || dest != b {
		t.Fatal("entry on rotated boundary did not trigger")
	}
	token.X, token.Y = 200, 200
	for _, point := range []geom.ScenePoint{{X: 215, Y: 200}, {X: 220, Y: 200}, {X: 221, Y: 200}} {
		if _, ok := transitionForMove(scene, token, point); ok {
			t.Fatal("movement inside or out of exit triggered")
		}
		token.X, token.Y = point.X, point.Y
	}
	if dest, ok := transitionForMove(scene, token, geom.ScenePoint{X: 220, Y: 200}); !ok || dest != a {
		t.Fatal("new entry after leaving did not trigger")
	}
	// Overlapping endpoints of the same portal must not re-arm until both zones have been exited.
	transition.EndpointB.Position = geom.ScenePoint{X: 115, Y: 100}
	scene.Transitions[transition.ID] = transition
	token.X, token.Y = 100, 100
	if _, ok := transitionForMove(scene, token, geom.ScenePoint{X: 128, Y: 100}); ok {
		t.Fatal("movement between overlapping endpoints triggered")
	}
	token.X, token.Y = 150, 100
	if dest, ok := transitionForMove(scene, token, geom.ScenePoint{X: 130, Y: 100}); !ok || dest != a {
		t.Fatal("reentry into overlapping portal did not trigger")
	}
	transition.EndpointA.Width = 0
	if validTransition(scene, transition) {
		t.Fatal("zero-width rectangle accepted")
	}
}
