package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/testutil"
)

func TestAreaGeometryIslandsHolesAndDraft(t *testing.T) {
	floor := board.Floor{WalkableMode: board.WalkableModeRestricted, WalkableComponents: []geom.WalkableComponent{}}
	n := 0
	nextID := func() string { n++; return fmt.Sprintf("id-%03d", n) }
	rect := func(x, y, w, h float64) *geom.Polygon {
		p, err := geom.RectanglePolygon(geom.AABB{MinX: x, MinY: y, MaxX: x + w, MaxY: y + h})
		if err != nil {
			t.Fatal(err)
		}
		return &p
	}
	edit := func(kind, op string, p *geom.Polygon) {
		t.Helper()
		next, changed, err := editAreaGeometry(floor, Command{AreaKind: kind, AreaOperation: op, AreaPolygon: p}, nextID)
		if err != nil || !changed {
			t.Fatalf("%s %s: %v %v", kind, op, changed, err)
		}
		floor = next
	}
	edit("render", "add", rect(0, 0, 100, 100))
	edit("render", "add", rect(200, 0, 100, 100))
	edit("render", "subtract", rect(20, 20, 20, 20))
	if len(renderPolygons(floor)) != 2 || renderAllowsPoint(floor, geom.ScenePoint{X: 30, Y: 30}) || !renderAllowsPoint(floor, geom.ScenePoint{X: 250, Y: 50}) || renderAllowsPoint(floor, geom.ScenePoint{X: 150, Y: 50}) {
		t.Fatal("render union or hole incorrect")
	}
	if !validFloorGeometry(floor) {
		t.Fatal("invalid persisted geometry")
	}
	edit("movement", "add", rect(0, 0, 100, 100))
	edit("movement", "subtract", rect(20, 20, 20, 20))
	if board.WalkableAllowsPoint(floor, geom.ScenePoint{X: 30, Y: 30}) {
		t.Fatal("movement hole allowed")
	}
	draft := &board.AreaDraft{Operation: "add", Points: []geom.ScenePoint{{X: 500, Y: 500}, {X: 600, Y: 500}}}
	if !validAreaDraft("render", draft) {
		t.Fatal("open draft rejected")
	}
	floor = withAreaDraft(floor, "render", draft)
	if renderAllowsPoint(floor, geom.ScenePoint{X: 550, Y: 500}) {
		t.Fatal("draft affected render bounds")
	}
	edit("render", "clear", nil)
	if floor.RenderBounds != nil || !renderAllowsPoint(floor, geom.ScenePoint{X: 550, Y: 500}) {
		t.Fatal("clear did not restore unrestricted render")
	}
}

func TestMovementBrushStartsOpenAndCutsOnlyTheStroke(t *testing.T) {
	scene := newScene("scene", "Test")
	floor := scene.Floors[firstFloorID(scene)]
	start, end := geom.ScenePoint{X: -60}, geom.ScenePoint{X: 60}
	center := geom.ScenePoint{}
	cross := func() bool { return CanMoveTokenSegment(scene, floor.ID, start, end) }
	if floor.WalkableMode != board.WalkableModeExclude || len(floor.WalkableComponents) != 0 || !cross() {
		t.Fatal("new floor should be open without a background polygon")
	}
	edit := func(op string, radius float64) {
		t.Helper()
		cmd := Command{AreaKind: "movement", AreaOperation: op}
		if radius > 0 {
			cmd.AreaStroke = &areaStroke{Points: []geom.ScenePoint{center}, Radius: radius}
		}
		next, changed, err := editAreaGeometry(floor, cmd, id)
		if err != nil || !changed || !validFloorGeometry(next) {
			t.Fatalf("%s: changed=%v err=%v", op, changed, err)
		}
		next.GeometryRevision++
		floor = next
		scene.Floors[floor.ID] = floor
	}
	edit("subtract", 20)
	if cross() || CanOccupyTokenPoint(scene, floor.ID, center) || !CanOccupyTokenPoint(scene, floor.ID, start) {
		t.Fatal("first erase must block the stroke and crossings, leaving distant points open")
	}
	if !CanMoveTokenSegment(scene, floor.ID, geom.ScenePoint{X: -60, Y: 30}, geom.ScenePoint{X: 60, Y: 30}) {
		t.Fatal("stroke blocked movement outside its footprint")
	}
	edit("add", 10)
	if !CanOccupyTokenPoint(scene, floor.ID, center) || cross() {
		t.Fatal("restored island must still be surrounded by the blocked ring")
	}
	edit("add", 25)
	if !cross() || len(floor.WalkableComponents) != 0 {
		t.Fatal("painting back the final zone should open the whole floor")
	}
	edit("subtract", 20)
	edit("clear", 0)
	if !cross() || floor.WalkableMode != board.WalkableModeExclude {
		t.Fatal("clear should restore the open, enabled default")
	}
}

func TestWalkableCommandVersionRetryAndDigest(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Walkable reliable"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sceneID, floorID := scene.ID, firstFloorID(scene)
	server.mu.Unlock()
	expected := uint64(0)
	command := Command{
		Type: "addWalkableRect", Client: "walkable", Seq: 1, SceneID: sceneID,
		FloorID: floorID, ExpectedGeometryRevision: &expected,
		WalkableBounds: &board.WalkableBounds{X: 10, Y: 20, Width: 100, Height: 80},
	}
	if err := ws.WriteJSON(command); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "snapshot")
	ack := read(t, ws, "ack")
	if string(ack["error"]) != `""` {
		t.Fatalf("add rejected: %s", ack["error"])
	}

	server.mu.Lock()
	floor := server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	writes := server.writes
	server.mu.Unlock()
	if floor.GeometryRevision != 1 || len(floor.WalkableComponents) != 1 {
		t.Fatalf("geometry was not committed: %#v", floor)
	}

	// An exact retry is acknowledged from the persisted receipt and does not
	// execute clipping or write the state again.
	if err := ws.WriteJSON(command); err != nil {
		t.Fatal(err)
	}
	ack = read(t, ws, "ack")
	if string(ack["error"]) != `""` {
		t.Fatalf("exact retry rejected: %s", ack["error"])
	}
	server.mu.Lock()
	if server.writes != writes || server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID].GeometryRevision != 1 {
		t.Fatal("exact retry executed the operation again")
	}
	server.mu.Unlock()

	command.WalkableBounds.Width = 101
	if err := ws.WriteJSON(command); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "fatal")
}

func TestWalkableCommandRejectsStaleRevisionAndResyncs(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Walkable conflict"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sceneID, floorID := scene.ID, firstFloorID(scene)
	server.mu.Unlock()
	zero := uint64(0)
	first := Command{Type: "addWalkableRect", Client: "walkable", Seq: 1, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &zero, WalkableBounds: &board.WalkableBounds{Width: 100, Height: 100}}
	ws.WriteJSON(first)
	read(t, ws, "snapshot")
	read(t, ws, "ack")

	stale := Command{Type: "addWalkableRect", Client: "walkable", Seq: 2, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &zero, WalkableBounds: &board.WalkableBounds{X: 200, Width: 100, Height: 100}}
	if err := ws.WriteJSON(stale); err != nil {
		t.Fatal(err)
	}
	snapshot := read(t, ws, "snapshot")
	var floors map[string]board.Floor
	if err := json.Unmarshal(snapshot["floors"], &floors); err != nil {
		t.Fatal(err)
	}
	ack := read(t, ws, "ack")
	var issue string
	if err := json.Unmarshal(ack["error"], &issue); err != nil || issue == "" {
		t.Fatalf("stale command was not rejected: %s", ack["error"])
	}
	if floors[floorID].GeometryRevision != 1 || len(floors[floorID].WalkableComponents) != 1 {
		t.Fatalf("conflict snapshot is not authoritative: %#v", floors[floorID])
	}
	server.mu.Lock()
	floor := server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	server.mu.Unlock()
	if floor.GeometryRevision != 1 || len(floor.WalkableComponents) != 1 {
		t.Fatalf("stale command partially changed state: %#v", floor)
	}
}

func TestWalkableCommandLimitRejectionIsAtomic(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Walkable limits"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sceneID, floorID := scene.ID, firstFloorID(scene)
	floor := scene.Floors[floorID]
	floor.WalkableMode = board.WalkableModeRestricted
	floor.WalkableComponents = make([]geom.WalkableComponent, 0, geom.MaxWalkableComponents)
	for index := range geom.MaxWalkableComponents {
		x := float64(index * 20)
		polygon, err := geom.RectanglePolygon(geom.AABB{MinX: x, MinY: 0, MaxX: x + 10, MaxY: 10})
		if err != nil {
			server.mu.Unlock()
			t.Fatal(err)
		}
		floor.WalkableComponents = append(floor.WalkableComponents, geom.WalkableComponent{ID: id(), Polygon: polygon})
	}
	scene.Floors[floorID] = floor
	initialSceneRevision := scene.Revision
	server.mu.Unlock()

	expected := uint64(0)
	command := Command{Type: "addWalkableRect", Client: "walkable-limit", Seq: 1, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &expected, WalkableBounds: &board.WalkableBounds{X: 100_000, Width: 10, Height: 10}}
	if err := ws.WriteJSON(command); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "snapshot")
	ack := read(t, ws, "ack")
	var issue string
	if err := json.Unmarshal(ack["error"], &issue); err != nil || issue == "" {
		t.Fatalf("limit command was not rejected: %s", ack["error"])
	}
	server.mu.Lock()
	floor = server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	currentSceneRevision := server.sessions[gm["session"]].Scenes[sceneID].Revision
	server.mu.Unlock()
	if len(floor.WalkableComponents) != geom.MaxWalkableComponents || floor.GeometryRevision != 0 || currentSceneRevision != initialSceneRevision {
		t.Fatalf("limit rejection partially changed state: components=%d geometryRevision=%d sceneRevision=%d", len(floor.WalkableComponents), floor.GeometryRevision, currentSceneRevision)
	}
}

func TestGeometryCommandByteLimitRejectionIsAtomic(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Geometry command bytes"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sceneID, floorID := scene.ID, firstFloorID(scene)
	initialSceneRevision := scene.Revision
	server.mu.Unlock()

	expected := uint64(0)
	command := Command{Type: "setRenderBounds", Client: "geometry-bytes", Seq: 1, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &expected, RenderBounds: &geom.Polygon{Outer: testutil.RectangleInput(0, 0, 100, 100).Outer}}
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	prefix, suffix := string(encoded[:len(encoded)-1])+`,"padding":"`, `"}`
	padding := geom.MaxGeometryCommandBytes + 1 - len(prefix) - len(suffix)
	if padding < 1 {
		t.Fatal("test command unexpectedly exceeds geometry command limit")
	}
	payload := []byte(prefix + strings.Repeat("x", padding) + suffix)
	if len(payload) != geom.MaxGeometryCommandBytes+1 || len(payload) >= maxWebSocketMessageBytes {
		t.Fatalf("invalid test payload size: %d", len(payload))
	}
	if err := ws.WriteMessage(websocket.TextMessage, payload); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "snapshot")
	ack := read(t, ws, "ack")
	var issue string
	if err := json.Unmarshal(ack["error"], &issue); err != nil || !strings.Contains(issue, "размера") {
		t.Fatalf("oversized command was not rejected: %s", ack["error"])
	}

	server.mu.Lock()
	floor := server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	currentSceneRevision := server.sessions[gm["session"]].Scenes[sceneID].Revision
	server.mu.Unlock()
	if floor.RenderBounds != nil || floor.GeometryRevision != 0 || currentSceneRevision != initialSceneRevision {
		t.Fatalf("oversized command partially changed state: floor=%#v sceneRevision=%d", floor, currentSceneRevision)
	}
}

func TestWalkablePersistenceRoundTrip(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Walkable persistence"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sceneID, floorID := scene.ID, firstFloorID(scene)
	server.mu.Unlock()
	revision0, revision1, revision2 := uint64(0), uint64(1), uint64(2)
	commands := []Command{
		{Type: "setWalkableMode", Client: "persist-walkable", Seq: 1, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &revision0, WalkableMode: board.WalkableModeRestricted},
		{Type: "addWalkableRect", Client: "persist-walkable", Seq: 2, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &revision1, WalkableBounds: &board.WalkableBounds{Width: 100, Height: 100}},
		{Type: "subtractWalkableRect", Client: "persist-walkable", Seq: 3, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &revision2, WalkableBounds: &board.WalkableBounds{X: 20, Y: 20, Width: 20, Height: 20}},
	}
	for _, command := range commands {
		if err := ws.WriteJSON(command); err != nil {
			t.Fatal(err)
		}
		read(t, ws, "snapshot")
		ack := read(t, ws, "ack")
		if string(ack["error"]) != `""` {
			t.Fatalf("%s rejected: %s", command.Type, ack["error"])
		}
	}

	server.mu.Lock()
	before := server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	server.mu.Unlock()
	restarted := testServer(t, root)
	after := restarted.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	if before.WalkableMode != board.WalkableModeRestricted || before.GeometryRevision != 3 || len(before.WalkableComponents) != 1 || len(before.WalkableComponents[0].Polygon.Holes) != 1 {
		t.Fatalf("unexpected committed geometry: %#v", before)
	}
	if after.WalkableMode != before.WalkableMode || after.GeometryRevision != before.GeometryRevision || !board.WalkableComponentSetsEqual(after.WalkableComponents, before.WalkableComponents) {
		t.Fatalf("walkable state changed after restart: before=%#v after=%#v", before, after)
	}
}

func TestWalkablePersistenceRejectsNonNormalizedGeometry(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Broken walkable"})
	host.Close()

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	floor.WalkableMode = board.WalkableModeRestricted
	floor.WalkableComponents = []geom.WalkableComponent{{
		ID:      "clockwise",
		Polygon: geom.Polygon{Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 0, Y: 10}, {X: 10, Y: 10}, {X: 10, Y: 0}}},
	}}
	scene.Floors[floorID] = floor
	server.dirty = true
	if err := server.saveLocked(); err != nil {
		server.mu.Unlock()
		t.Fatal(err)
	}
	server.mu.Unlock()

	if _, err := testServerNoFatal(root); err == nil || !strings.Contains(err.Error(), "invalid scene") {
		t.Fatalf("non-normalized geometry was accepted: %v", err)
	}
}

func TestRenderFeatherFloorUpdate(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Render feather"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	ws := dial(t, host.URL, gm)
	defer ws.Close()
	read(t, ws, "snapshot")
	server.mu.Lock()
	ss := server.sessions[gm["session"]]
	scene := firstScene(ss)
	floor := scene.Floors[firstFloorID(scene)]
	server.mu.Unlock()
	for i, width := range []int{256, -1, 257, 0, 64} {
		c := Command{Type: "floorUpdate", SceneID: scene.ID, Client: "feather", Seq: uint64(i + 1), Floor: board.Floor{ID: floor.ID}, FloorProperties: FloorProperties{RenderFeather: &width}}
		if npcGeometryOrRuleCommand(c) {
			t.Fatal("visual edit flagged as NPC geometry")
		}
		if err := ws.WriteJSON(c); err != nil {
			t.Fatal(err)
		}
		ack := read(t, ws, "ack")
		valid := width >= 0 && width <= 256
		if (string(ack["error"]) == `""`) != valid {
			t.Fatalf("width %d: %s", width, ack["error"])
		}
		if valid {
			floor.RenderFeather = width
		}
		server.mu.Lock()
		got := ss.Scenes[scene.ID].Floors[floor.ID]
		server.mu.Unlock()
		if got.RenderFeather != floor.RenderFeather || got.GeometryRevision != floor.GeometryRevision {
			t.Fatalf("width %d left floor at %d, geometry revision %d", width, got.RenderFeather, got.GeometryRevision)
		}
	}
	restarted := testServer(t, root)
	loaded := restarted.sessions[gm["session"]]
	if got := loaded.Scenes[scene.ID].Floors[floor.ID].RenderFeather; got != 64 {
		t.Fatalf("restored width %d", got)
	}
	loaded.Scenes[scene.ID].Published = true
	for _, key := range []string{gm["key"], player["key"]} {
		member := loaded.Members[loaded.Keys[key]]
		view := restarted.snapshotSceneAtFloor(loaded, member, scene.ID, nil, floor.ID).(map[string]any)
		floors := view["floors"].(map[string]board.Floor)
		if got := floors[floor.ID].RenderFeather; got != 64 {
			t.Fatalf("projected width %d for GM=%v", got, memberIsGM(member))
		}
	}
}

func TestRenderBoundsCommandsPersistAndRejectStaleRevision(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Render bounds"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")

	server.mu.Lock()
	scene := firstScene(server.sessions[gm["session"]])
	sceneID, floorID := scene.ID, firstFloorID(scene)
	server.mu.Unlock()
	zero := uint64(0)
	polygon := geom.Polygon{Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 100}, {X: 0, Y: 100}}}
	set := Command{Type: "setRenderBounds", Client: "render-bounds", Seq: 1, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &zero, RenderBounds: &polygon}
	if err := ws.WriteJSON(set); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "snapshot")
	if ack := read(t, ws, "ack"); string(ack["error"]) != `""` {
		t.Fatalf("set rejected: %s", ack["error"])
	}

	server.mu.Lock()
	floor := server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	server.mu.Unlock()
	if floor.RenderBounds == nil || floor.GeometryRevision != 1 {
		t.Fatalf("render bounds were not committed: %#v", floor)
	}
	restarted := testServer(t, root)
	restored := restarted.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	if restored.RenderBounds == nil || !board.PolygonsEqual(*restored.RenderBounds, *floor.RenderBounds) || restored.GeometryRevision != 1 {
		t.Fatalf("render bounds did not survive restart: %#v", restored)
	}

	stale := Command{Type: "clearRenderBounds", Client: "render-bounds", Seq: 2, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &zero}
	if err := ws.WriteJSON(stale); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "snapshot")
	ack := read(t, ws, "ack")
	var issue string
	if err := json.Unmarshal(ack["error"], &issue); err != nil || issue == "" {
		t.Fatalf("stale clear was not rejected: %s", ack["error"])
	}
	server.mu.Lock()
	floor = server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	server.mu.Unlock()
	if floor.RenderBounds == nil || floor.GeometryRevision != 1 {
		t.Fatalf("stale clear changed state: %#v", floor)
	}

	one := uint64(1)
	clear := Command{Type: "clearRenderBounds", Client: "render-bounds", Seq: 3, SceneID: sceneID, FloorID: floorID, ExpectedGeometryRevision: &one}
	if err := ws.WriteJSON(clear); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "snapshot")
	if ack = read(t, ws, "ack"); string(ack["error"]) != `""` {
		t.Fatalf("clear rejected: %s", ack["error"])
	}
	server.mu.Lock()
	floor = server.sessions[gm["session"]].Scenes[sceneID].Floors[floorID]
	server.mu.Unlock()
	if floor.RenderBounds != nil || floor.GeometryRevision != 2 {
		t.Fatalf("clear was not committed: %#v", floor)
	}
}
