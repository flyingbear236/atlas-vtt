package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func sampleObstacles() *board.ObstacleGeometry {
	block := true
	return &board.ObstacleGeometry{
		Nodes: map[string]geom.ScenePoint{"top": {X: 20, Y: -50}, "join": {X: 20, Y: 20}, "bottom": {X: 20, Y: 50}},
		Segments: map[string]board.ObstacleSegment{
			"secret-door": {A: "top", B: "join", Kind: "door", Hidden: true, Overrides: board.ObstacleProperties{BlocksMovement: &block}},
			"wall":        {A: "join", B: "bottom", Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block}},
		},
	}
}

func TestObstaclePresetInheritanceAndValidation(t *testing.T) {
	rules, err := ParseRulesetTOML([]byte(`
[obstacle.glass]
name = "Glass"
kind = "window"
blocks_movement = true
blocks_vision = false
actions = { ranged = false, touch = true }
areas = { mist = true }
actor_effects = []
`))
	if err != nil {
		t.Fatal(err)
	}
	preset := rules.obstaclePlan.Values["glass"]
	segment := board.ObstacleSegment{Kind: "door", PresetID: "glass"}
	if p := segment.Properties(rules.obstaclePlan); !*p.BlocksMovement || *p.BlocksVision || !(*p.Actions)["touch"] || (*p.Actions)["ranged"] {
		t.Fatalf("bad inheritance: %+v", p)
	}
	segment.Overrides.Actions = new(map[string]bool)
	value := false
	preset.Properties.BlocksMovement = &value
	next, err := compileObstaclePresetEdit(rules, "glass", preset)
	if err != nil {
		t.Fatal(err)
	}
	if p := segment.Properties(next.obstaclePlan); *p.BlocksMovement || p.Actions != segment.Overrides.Actions {
		t.Fatal("preset edit did not preserve the override")
	}
	segment.Open = true
	if p := segment.Properties(next.obstaclePlan); p != (board.ObstacleProperties{}) {
		t.Fatal("open door has mechanical properties")
	}
	preset.Properties.TargetEffects = &[]string{"missing"}
	if _, err := compileObstaclePresetEdit(rules, "glass", preset); err == nil {
		t.Fatal("unknown effect accepted")
	}
	if _, err := compileObstaclePresetEdit(next, "new_preset", next.obstaclePlan.Values["glass"]); err != nil {
		t.Fatal(err)
	}
}

func TestObstacleIndexTracksInheritedMovementAndReusesGeometry(t *testing.T) {
	scene := newScene("index", "Index")
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	floor.Obstacles = sampleObstacles()
	door := floor.Obstacles.Segments["secret-door"]
	door.PresetID, door.Overrides = "glass", board.ObstacleProperties{}
	floor.Obstacles.Segments["secret-door"] = door
	scene.Floors[floorID] = floor
	scene.ObstacleSettings.Collisions = true
	rules, err := ParseRulesetTOML([]byte("[obstacle.glass]\nname = 'Glass'\nkind = 'window'\nblocks_movement = true\n"))
	if err != nil {
		t.Fatal(err)
	}
	from, to := geom.ScenePoint{X: 0, Y: 0}, geom.ScenePoint{X: 40, Y: 0}
	original := scene.obstacleIndex(floor, rules.obstaclePlan)
	if !original.blocks(from, to) {
		t.Fatal("inherited rule did not block movement")
	}
	scene.Revision++
	if rebuilt := scene.obstacleIndex(floor, rules.obstaclePlan); &original.edges[0] != &rebuilt.edges[0] {
		t.Fatal("unrelated revision rebuilt the obstacle index")
	}
	preset := rules.obstaclePlan.Values["glass"]
	preset.Name = "Edited glass"
	next, err := compileObstaclePresetEdit(rules, "glass", preset)
	if err != nil {
		t.Fatal(err)
	}
	if updated := scene.obstacleIndex(floor, next.obstaclePlan); updated.version != original.version {
		t.Fatal("cosmetic preset edit invalidated collisions")
	}
	preset.Properties.BlocksMovement = new(bool)
	next, err = compileObstaclePresetEdit(next, "glass", preset)
	if err != nil {
		t.Fatal(err)
	}
	if updated := scene.obstacleIndex(floor, next.obstaclePlan); updated.version == original.version || updated.blocks(from, to) {
		t.Fatal("inherited movement edit did not invalidate collisions")
	}
}

func TestObstacleMovementProjectionAndRestart(t *testing.T) {
	root := t.TempDir()
	s := testServer(t, root)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	credentials := post(t, host.URL+"/api/sessions", map[string]string{"name": "Obstacles"})
	ws := dial(t, host.URL, credentials)
	read(t, ws, "snapshot")
	s.mu.Lock()
	ss := s.sessions[credentials["session"]]
	scene := firstScene(ss)
	scene.MapTools.Calibration = maptools.MapCalibration{} // exercise the unscaled rejection explicitly
	floorID := firstFloorID(scene)
	registryRevision := ss.RegistryRevision
	s.mu.Unlock()
	expected := uint64(0)
	run := func(c Command, success bool) {
		t.Helper()
		if err := ws.WriteJSON(c); err != nil {
			t.Fatal(err)
		}
		if c.Type == "patchObstacles" && success {
			read(t, ws, "obstacleFloor")
		} else {
			read(t, ws, "snapshot")
		}
		if got := read(t, ws, "ack"); (string(got["error"]) == `""`) != success {
			t.Fatalf("%s ack: %s", c.Type, got["error"])
		}
	}
	run(Command{Type: "setObstacleSettings", Client: "obstacles-unscaled", Seq: 1, SceneID: scene.ID, ExpectedObstacleSettingsRevision: &expected,
		ObstacleSettings: &board.ObstacleSettings{Collisions: true, FieldOfView: true}}, false)
	s.mu.Lock()
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .01, CellSize: 100}
	s.mu.Unlock()
	run(Command{Type: "setObstacleSettings", Client: "obstacles", Seq: 1, SceneID: scene.ID, ExpectedObstacleSettingsRevision: &expected,
		ObstacleSettings: &board.ObstacleSettings{Collisions: true, FieldOfView: true}}, true)
	req := httptest.NewRequest(http.MethodPost, "/api/definitions/obstacle-preset?session="+ss.ID,
		strings.NewReader(`{"registryRevision":`+strconv.FormatUint(registryRevision, 10)+`,"preset":{"name":"Passage","kind":"door","properties":{"blocksMovement":true}}}`))
	req.Header.Set("Authorization", "Bearer "+credentials["key"])
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	var saved struct{ ID string }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &saved) != nil || saved.ID == "" {
		t.Fatalf("preset save failed: %d %s", rec.Code, rec.Body)
	}
	geometry := sampleObstacles()
	placed := geometry.Segments["secret-door"]
	placed.PresetID = saved.ID
	geometry.Segments["secret-door"] = placed
	run(Command{Type: "patchObstacles", Client: "obstacles", Seq: 2, SceneID: scene.ID, FloorID: floorID,
		ExpectedGeometryRevision: &expected, ObstaclePatch: &board.ObstaclePatch{ObstacleGeometry: *geometry}}, true)
	run(Command{Type: "patchObstacles", Client: "obstacles", Seq: 3, SceneID: scene.ID, FloorID: floorID,
		ExpectedGeometryRevision: &expected, ObstaclePatch: &board.ObstaclePatch{Remove: []string{"secret-door"}}}, false)
	s.mu.Lock()
	gm := ss.Members[ss.Keys[credentials["key"]]]
	if gm == nil {
		for _, member := range ss.Members {
			if memberIsGM(member) {
				gm = member
				break
			}
		}
	}
	state := s.snapshotSceneAtFloorProjection(ss, gm, scene.ID, nil, floorID, true, nil)
	raw, err := json.Marshal(state)
	s.mu.Unlock()
	if err != nil || bytes.Contains(raw, []byte("secret-door")) || bytes.Contains(raw, []byte("overrides")) || bytes.Contains(raw, []byte("obstaclePresets")) {
		t.Fatalf("leaked obstacle metadata: %s / %v", raw, err)
	}
	var projection struct{ Obstacles obstacleProjection }
	if err := json.Unmarshal(raw, &projection); err != nil || len(projection.Obstacles.Edges) != 2 || projection.Obstacles.Geometry != nil {
		t.Fatalf("bad collision projection: %+v %v", projection, err)
	}

	restarted, err := openTestServer(t, root)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := restarted.sessions[ss.ID]
	scene = reloaded.Scenes[scene.ID]
	floor := scene.Floors[floorID]
	if floor.GeometryRevision != 1 || !reflect.DeepEqual(floor.Obstacles, geometry) || !scene.ObstacleSettings.FieldOfView ||
		reloaded.Ruleset.ObstaclePresets[saved.ID] == nil {
		t.Fatal("obstacle state did not survive restart")
	}
	cases := []struct {
		from, to geom.ScenePoint
		allow    bool
	}{
		{geom.ScenePoint{X: -999999, Y: 0}, geom.ScenePoint{X: 999999, Y: 0}, false},
		{geom.ScenePoint{X: 0, Y: 20}, geom.ScenePoint{X: 40, Y: 20}, false},
		{geom.ScenePoint{X: 0, Y: 0}, geom.ScenePoint{X: 20, Y: 0}, false},
		{geom.ScenePoint{X: 19, Y: 0}, geom.ScenePoint{X: 19, Y: 40}, true},
		{geom.ScenePoint{X: 20, Y: 0}, geom.ScenePoint{X: 20, Y: 40}, true},
		{geom.ScenePoint{X: 20, Y: 0}, geom.ScenePoint{X: 30, Y: 0}, true},
	}
	for _, c := range cases {
		if got := CanMoveTokenSegment(scene, floorID, c.from, c.to); got != c.allow {
			t.Errorf("%v -> %v: got %v, want %v", c.from, c.to, got, c.allow)
		}
	}
	door := geometry.Segments["secret-door"]
	door.Open = true
	floor.Obstacles, err = patchObstacles(floor.Obstacles, &board.ObstaclePatch{ObstacleGeometry: board.ObstacleGeometry{Segments: map[string]board.ObstacleSegment{"secret-door": door}}}, reloaded.Ruleset)
	if err != nil {
		t.Fatal(err)
	}
	scene.Floors[floorID] = floor
	if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 0, Y: 0}, geom.ScenePoint{X: 40, Y: 0}) ||
		CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 0, Y: 40}, geom.ScenePoint{X: 40, Y: 40}) {
		t.Fatal("opening the door did not free only its own span")
	}
	scene.ObstacleSettings.Collisions = false
	if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 0, Y: 40}, geom.ScenePoint{X: 40, Y: 40}) {
		t.Fatal("disabled collisions still active")
	}
}

func TestObstacleNormalAndCombatCommands(t *testing.T) {
	ss, scene, player := movementFixture(t)
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	floor.Obstacles = sampleObstacles()
	scene.Floors[floorID] = floor
	scene.ObstacleSettings.Collisions = true
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	p := &peer{member: player, session: ss.ID, sceneID: scene.ID, floorID: floorID, activeTokenID: "a", out: make(chan any, 64)}
	gm := &peer{member: &Member{ID: "gm", Role: "gm", GM: true}, session: ss.ID, sceneID: scene.ID, floorID: floorID, out: make(chan any, 64)}
	c := Command{Type: "move", Token: Token{ID: "a", FloorID: floorID, X: 40}, IgnoreObstacles: true}
	s.command(ss, p, c)
	if scene.Tokens["a"].X != 0 {
		t.Fatal("player bypassed obstacle")
	}
	c.IgnoreObstacles = false
	s.command(ss, gm, c)
	if scene.Tokens["a"].X != 0 {
		t.Fatal("normal GM drag bypassed obstacle")
	}
	c.IgnoreObstacles = true
	s.command(ss, gm, c)
	if scene.Tokens["a"].X != 40 {
		t.Fatal("GM ignore toggle did not bypass obstacle")
	}
	c.Token.X = 0
	s.command(ss, gm, c)
	movementTurn(t, ss, scene, "start")
	combat := movementCommand(scene, scene.Tokens["a"], 1, 40, 0)
	combat.IgnoreObstacles = true
	if _, err := validateCombatMove(ss, scene, p, combat, scene.Tokens["a"]); err == nil || err.Error() != movementBlockedIssue {
		t.Fatalf("player combat move bypassed obstacle: %v", err)
	}
	if next, err := validateCombatMove(ss, scene, gm, combat, scene.Tokens["a"]); err != nil || next.ResourceCurrent["movement"].Integer() != 5144 {
		t.Fatalf("GM bypass interfered with movement cost: %v %v", next.ResourceCurrent, err)
	}
	floor.WalkableMode = board.WalkableModeRestricted
	scene.Floors[floorID] = floor
	if _, err := validateCombatMove(ss, scene, gm, combat, scene.Tokens["a"]); err == nil || err.Error() != movementBlockedIssue {
		t.Fatalf("GM bypass also removed the area limit: %v", err)
	}
}

func TestNewSceneObstacleDefaults(t *testing.T) {
	scene := newScene("scene", "Scene")
	if !scene.ObstacleSettings.Collisions || !scene.ObstacleSettings.SpatialActions || scene.ObstacleSettings.FieldOfView {
		t.Fatalf("unexpected defaults: %+v", scene.ObstacleSettings)
	}
	ss := &Session{Scenes: map[string]*Scene{scene.ID: scene}}
	if len(snapshotPortableObstacles(ss).Scenes) != 0 {
		t.Fatal("untouched defaults exported an empty map")
	}
	scene.ObstacleSettings = board.ObstacleSettings{}
	ensureSceneStructure(scene)
	if scene.ObstacleSettings.Collisions || scene.ObstacleSettings.SpatialActions {
		t.Fatal("disabled scene settings were overwritten")
	}
}

func TestPortableObstacleArchiveRoundTrip(t *testing.T) {
	scene := newScene("source", "Source")
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	floor.Obstacles = sampleObstacles()
	scene.Floors[floorID] = floor
	ss := &Session{Scenes: map[string]*Scene{scene.ID: scene}}
	snapshot := snapshotPortableExport(ss)
	snapshot.Obstacles = snapshotPortableObstacles(ss)
	var data bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshot, "", false, &data); err != nil {
		t.Fatal(err)
	}
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Obstacle import"})
	importSpecZIP(t, host.URL, gm, data.Bytes())
	server.mu.Lock()
	imported := server.sessions[gm["session"]].Scenes[scene.ID]
	server.mu.Unlock()
	if imported == nil || !reflect.DeepEqual(imported.Floors[floorID].Obstacles, floor.Obstacles) || imported.ObstacleSettings != (board.ObstacleSettings{Collisions: true}) {
		t.Fatal("package API did not apply obstacle data")
	}
	reader, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := readPortableImportArchive(reader)
	if err != nil {
		t.Fatal(err)
	}
	target := &Session{}
	changes, err := planPortableObstacles(target, archive.Obstacles, snapshot.Session.Ruleset)
	if err != nil {
		t.Fatal(err)
	}
	rollback, _ := stagePortableObstacles(target, archive.Obstacles, changes)
	restored := target.Scenes[scene.ID]
	if !validateSceneStructure(restored, nil, nil) || !reflect.DeepEqual(restored.Floors[floorID].Obstacles, floor.Obstacles) ||
		restored.ObstacleSettings != (board.ObstacleSettings{Collisions: true}) {
		t.Fatalf("archive lost scene geometry: %+v", restored)
	}
	changed := archive.Obstacles.Scenes[scene.ID].Floors[floorID].Geometry
	changedCopy := *changed
	changedCopy.Nodes = maps.Clone(changed.Nodes)
	changedCopy.Nodes["join"] = geom.ScenePoint{X: 25, Y: 25}
	archive.Obstacles.Scenes[scene.ID].Floors[floorID] = portableObstacleFloor{Name: floor.Name, Order: floor.Order, Geometry: &changedCopy}
	if _, err := planPortableObstacles(target, archive.Obstacles, snapshot.Session.Ruleset); err == nil || !strings.Contains(err.Error(), floor.Name) {
		t.Fatalf("conflicting floor was accepted: %v", err)
	}
	rollback()
	if len(target.Scenes) != 0 || target.CampaignRevision != 0 {
		t.Fatal("rollback leaked imported scene")
	}
}

func BenchmarkObstacleQuery8192(b *testing.B) {
	for _, indexed := range []bool{true, false} {
		name := "linear"
		if indexed {
			name = "indexed"
		}
		b.Run(name, func(b *testing.B) {
			var ix obstacleIndex
			for i := range board.MaxObstacleSegments {
				x, y := float64(i%128*100), float64(i/128*100)
				ix.edges = append(ix.edges, obstacleEdge{x, y, x + 30, y + 30})
			}
			// Include a map-spanning segment in the same index.
			ix.edges[len(ix.edges)-1] = obstacleEdge{-999999, -999999, 999999, -999999}
			ix.build(0, len(ix.edges))
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				x, y := float64(i%128*100+20), float64(i/128%63*100+60)
				from, to := geom.ScenePoint{X: x, Y: y}, geom.ScenePoint{X: x + 40, Y: y + 20}
				var blocked bool
				if indexed {
					blocked = ix.blocks(from, to)
				} else {
					path := segmentBounds(from, to)
					for _, edge := range ix.edges {
						if edge.bounds().Intersects(path) && edge.blocks(from, to) {
							blocked = true
							break
						}
					}
				}
				if blocked {
					b.Fatal("unexpected hit " + strconv.Itoa(i))
				}
				i++
			}
		})
	}
}

func TestObstacleLineWidth(t *testing.T) {
	rules, err := ParseRulesetTOML([]byte(`
[obstacle.glass]
name = "Glass"
kind = "window"
color = "#123456"
line_width = 3.5
`))
	if err != nil {
		t.Fatal(err)
	}
	segment := board.ObstacleSegment{PresetID: "glass"}
	if got := segment.ResolvedLineWidth(rules.obstaclePlan); got != 3.5 {
		t.Fatalf("inherited width: %v", got)
	}
	width := 1.5
	segment.LineWidth = &width
	if got := segment.ResolvedLineWidth(rules.obstaclePlan); got != 1.5 {
		t.Fatalf("override width: %v", got)
	}
	preset := rules.obstaclePlan.Values["glass"]
	preset.LineWidth = 6
	next, err := compileObstaclePresetEdit(rules, "glass", preset)
	if err != nil {
		t.Fatal(err)
	}
	segment.LineWidth = nil
	if got := segment.ResolvedLineWidth(next.obstaclePlan); got != 6 {
		t.Fatalf("edited width: %v", got)
	}
	preset.LineWidth = 9
	if _, err := compileObstaclePresetEdit(next, "glass", preset); err == nil {
		t.Fatal("invalid width accepted")
	}
	if got := (board.ObstacleSegment{}).ResolvedLineWidth(nil); got != 1.5 {
		t.Fatalf("default width: %v", got)
	}
}

func TestDirectionalMovementAndCrossingEffects(t *testing.T) {
	scene := newScene("direction", "Direction")
	id := firstFloorID(scene)
	floor := scene.Floors[id]
	yes, blockedSide, effectSide := true, -1, 1
	rules := []board.CrossingEffect{{Event: "move", Effect: board.StandardLedgeEffectID}}
	props := board.ObstacleProperties{BlocksMovement: &yes, MovementSide: &blockedSide, MovementEffectSide: &effectSide, CrossingEffects: &rules}
	floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"a": {X: 0, Y: 0}, "b": {X: 50, Y: 0}, "c": {X: 100, Y: 0}}, Segments: map[string]board.ObstacleSegment{"left": {A: "a", B: "b", Kind: "wall", Overrides: props}, "right": {A: "c", B: "b", Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &yes, MovementSide: &effectSide, MovementEffectSide: &blockedSide, CrossingEffects: &rules}}}}
	scene.Floors[id] = floor
	scene.ObstacleSettings.Collisions = true
	high, low := geom.ScenePoint{X: 50, Y: 10}, geom.ScenePoint{X: 50, Y: -10}
	if !scene.obstaclesAllowMove(nil, id, high, low) || scene.obstaclesAllowMove(nil, id, low, high) {
		t.Fatal("directional collision mismatch")
	}
	ss := &Session{}
	if got, err := movementCrossings(ss, scene, id, high, low, false); err != nil || len(got) != 1 {
		t.Fatalf("shared vertex effects: %v %v", got, err)
	}
	if got, err := movementCrossings(ss, scene, id, low, high, false); err != nil || len(got) != 0 {
		t.Fatalf("wrong direction effects: %v %v", got, err)
	}
	if got := scene.obstacleIndex(floor, nil).wire; len(got) != 2 || len(got[0]) != 5 {
		t.Fatalf("missing directional projection: %v", got)
	}
}

func TestSceneWallLineVisibilityPreservesGeometryAndCollision(t *testing.T) {
	scene := newScene("visibility", "Visibility")
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	floor.Obstacles = sampleObstacles()
	wall := floor.Obstacles.Segments["wall"]
	ss := &Session{}
	scene.Floors[floorID] = floor
	for _, legacy := range []*string{nil, new(string)} {
		wall.Color = legacy
		floor.Obstacles.Segments["wall"] = wall
		got := projectObstacles(ss, scene, floorID, true)
		if len(got.Lines) != 1 || got.Lines[0].Color != "#ded6be" || floor.Obstacles.Segments["wall"].Color != legacy {
			t.Fatalf("legacy colour or secret door visibility: %+v", got)
		}
	}
	color := "#336699"
	wall.Color = &color
	floor.Obstacles.Segments["wall"] = wall
	scene.Floors[floorID] = floor
	scene.ObstacleSettings.Collisions = true
	before := projectObstacles(ss, scene, floorID, true)
	if len(before.Lines) != 1 || before.Lines[0].Color != color || len(before.Edges) == 0 {
		t.Fatalf("unexpected initial projection: %+v", before)
	}
	scene.ObstacleSettings.HideWallLines = true
	if got := projectObstacles(ss, scene, floorID, true); len(got.Lines) != 0 || !reflect.DeepEqual(got.Edges, before.Edges) {
		t.Fatalf("hidden lines changed the movement projection: %+v", got)
	}
	if got := projectObstacles(ss, scene, floorID, false); len(got.Lines) != 0 || got.Geometry != floor.Obstacles {
		t.Fatalf("hidden lines changed the GM geometry: %+v", got)
	}
	scene.ObstacleSettings.HideWallLines = false
	if got := projectObstacles(ss, scene, floorID, true); !reflect.DeepEqual(got.Lines, before.Lines) {
		t.Fatalf("original appearance was not restored: %+v", got)
	}
}

func TestMovementGuideCoverageAndPrivateSources(t *testing.T) {
	scene := newScene("guide", "Guide")
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	yes, side := true, 1
	rules := []board.CrossingEffect{{Event: "move", Effect: board.StandardLedgeEffectID}}
	geometry := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"a": {X: 100, Y: 0}, "b": {X: 100, Y: 50}}, Segments: map[string]board.ObstacleSegment{"e": {A: "a", B: "b", Kind: "wall", Overrides: board.ObstacleProperties{CrossingEffects: &rules, PublicPreview: &yes, MovementEffectSide: &side}}}}
	floor.Obstacles = geometry
	scene.Floors[floorID] = floor
	scene.ObstacleSettings.Collisions = true
	ss := &Session{}
	near := &SceneRegion{Left: 0, Top: 0, Right: 50, Bottom: 50}
	far := &SceneRegion{Left: 50, Top: -10, Right: 150, Bottom: 60}
	guide := projectMovementWalls(ss, scene, floorID, near, nil, true)
	if !guide.Complete || guide.Region == nil || *guide.Region != *near || len(guide.Edges) != 0 {
		t.Fatalf("unrelated public wall: %+v", guide)
	}
	guide = projectMovementWalls(ss, scene, floorID, far, nil, true)
	if !guide.Complete || guide.Region != nil || len(guide.Edges) != 1 || guide.Edges[0][4] != 1 {
		t.Fatalf("public directional wall: %+v", guide)
	}
	hidden := geometry.Segments["e"]
	hidden.Hidden = true
	floor.Obstacles = &board.ObstacleGeometry{Nodes: geometry.Nodes, Segments: map[string]board.ObstacleSegment{"e": hidden}}
	scene.Floors[floorID] = floor
	for _, region := range []*SceneRegion{near, far} {
		guide = projectMovementWalls(ss, scene, floorID, region, nil, true)
		if guide.Complete || guide.Region != nil || len(guide.Edges) != 0 {
			t.Fatalf("private wall leaked: %+v", guide)
		}
	}
	if guide = projectMovementWalls(ss, scene, floorID, nil, nil, false); !guide.Complete || len(guide.Edges) != 1 {
		t.Fatalf("GM guide: %+v", guide)
	}
	scene.ObstacleSettings.Collisions = false
	if guide = projectMovementWalls(ss, scene, floorID, near, nil, true); !guide.Complete || len(guide.Edges) != 0 {
		t.Fatalf("disabled collisions: %+v", guide)
	}
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: 1}
	scene.Areas = []AreaEffect{{ID: "area", FloorID: floorID, Center: geom.ScenePoint{X: 100, Y: 20}, RadiusMeters: 10, Visible: true, AreaSpatial: AreaSpatial{PublicPreview: true, CrossingEffects: &rules}}}
	areas := projectMovementAreas(ss, scene, floorID, near, true, nil)
	if !areas.Complete || areas.Region == nil || len(areas.Areas) != 0 {
		t.Fatalf("distant public area: %+v", areas)
	}
	views := []areaView{{ID: "area", FloorID: floorID, Contour: []geom.ScenePoint{{X: 100, Y: 20}}}}
	areas = projectMovementAreas(ss, scene, floorID, far, true, views)
	if !areas.Complete || len(areas.Areas) != 1 || !areas.Areas[0].Clipped {
		t.Fatalf("public area contour: %+v", areas)
	}
	scene.Areas[0].Visible = false
	areas = projectMovementAreas(ss, scene, floorID, near, true, nil)
	if areas.Complete || areas.Region != nil || len(areas.Areas) != 0 {
		t.Fatalf("private area leaked: %+v", areas)
	}
}
