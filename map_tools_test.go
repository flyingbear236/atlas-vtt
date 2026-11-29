package main

import (
	"math"
	"testing"
)

func TestMapToolsCalibration(t *testing.T) {
	c := MapCalibration{MetersPerUnit: .01524, CellSize: 100, Origin: ScenePoint{X: 17, Y: -2}}
	unit := "ft"
	settings, ok := patchMapTools(MapToolSettings{}, &MapToolPatch{Calibration: &c, Unit: &unit})
	if !ok || settings.DefaultTokenSize != 80 || settings.Calibration != c {
		t.Fatalf("invalid calibration: %+v", settings)
	}
	d, ok := settings.Calibration.distanceMeters(ScenePoint{}, ScenePoint{X: 100})
	if !ok || math.Abs(d-1.524) > 1e-9 {
		t.Fatalf("distance %v %v", d, ok)
	}
	unit = "m"
	changed, ok := patchMapTools(settings, &MapToolPatch{Unit: &unit})
	if !ok || changed.Calibration != settings.Calibration {
		t.Fatal("display unit changed world scale")
	}
	// Independently changing grid spacing, origin and visibility leaves the physical scale intact.
	grid := c
	grid.CellSize = 25
	grid.Origin = ScenePoint{X: 40, Y: 15}
	hidden := true
	changed, ok = patchMapTools(settings, &MapToolPatch{Calibration: &grid, GridHidden: &hidden})
	if !ok || !changed.GridHidden || changed.Calibration != grid {
		t.Fatalf("grid update rejected: %+v", changed)
	}
	if d, ok := changed.Calibration.distanceMeters(ScenePoint{}, ScenePoint{X: 100}); !ok || math.Abs(d-1.524) > 1e-9 {
		t.Fatal("grid change affected distance")
	}
	invalidGrid := grid
	invalidGrid.CellSize = 0
	if rejected, ok := patchMapTools(settings, &MapToolPatch{Calibration: &invalidGrid, GridHidden: &hidden}); ok || rejected != settings {
		t.Fatal("invalid grid partially changed scene settings")
	}
	invalid := MapCalibration{MetersPerUnit: math.NaN(), CellSize: 100}
	if _, ok := patchMapTools(settings, &MapToolPatch{Calibration: &invalid}); ok {
		t.Fatal("accepted NaN")
	}
	zero := 0.0
	if _, ok := patchMapTools(settings, &MapToolPatch{DefaultTokenSize: &zero}); ok {
		t.Fatal("accepted zero token size")
	}
	if _, ok := (MapCalibration{}).distanceMeters(ScenePoint{}, ScenePoint{X: 100}); ok {
		t.Fatal("unconfigured scale invented a distance")
	}
}

func TestMapToolsInitiativeRoundsAndHiddenTokens(t *testing.T) {
	scene := &Scene{Tokens: map[string]Token{"a": {ID: "a", Name: "A"}, "b": {ID: "b", Name: "B", Hidden: true}}}
	ss := &Session{}
	apply := func(op string, id string, score float64) {
		t.Helper()
		v, ok := applyInitiative(scene, &InitiativeCommand{Operation: op, TokenID: id, Score: score})
		if !ok {
			t.Fatalf("rejected %s", op)
		}
		scene.Initiative = v
	}
	apply("set", "a", 5)
	apply("set", "b", 20)
	apply("next", "", 0)
	if scene.Initiative.Active != "b" || scene.Initiative.Round != 1 {
		t.Fatalf("unexpected first turn %+v", scene.Initiative)
	}
	projected := projectInitiative(ss, scene, true)
	if len(projected.Entries) != 1 || projected.Entries[0].TokenID != "a" || projected.Active != "" {
		t.Fatalf("leaked hidden token %+v", projected)
	}
	apply("next", "", 0)
	apply("next", "", 0)
	if scene.Initiative.Round != 2 || scene.Initiative.Active != "b" {
		t.Fatal("round did not wrap")
	}
	apply("previous", "", 0)
	if scene.Initiative.Round != 1 || scene.Initiative.Active != "a" {
		t.Fatal("previous turn did not wrap")
	}
	delete(scene.Tokens, "a")
	if v := projectInitiative(ss, scene, false); len(v.Entries) != 1 || v.Active != "b" {
		t.Fatalf("deleted token retained %+v", v)
	}
	apply("reset", "", 0)
	if scene.Initiative.Round != 0 || scene.Initiative.Active != "" || len(scene.Initiative.Entries) != 1 {
		t.Fatal("reset lost roster")
	}
}

func TestMapToolsSharedInkPermissionsAndFloorIsolation(t *testing.T) {
	scene := &Scene{ID: "s", Published: true, Floors: map[string]Floor{"f": {ID: "f"}, "other": {ID: "other"}}}
	ss := &Session{ID: "c", Scenes: map[string]*Scene{"s": scene}}
	makePeer := func(id, floor string, gm bool) *peer {
		return &peer{member: &Member{ID: id, GM: gm}, session: ss.ID, sceneID: scene.ID, floorID: floor, out: make(chan any, 32)}
	}
	a, b, gm, other := makePeer("a", "f", false), makePeer("b", "f", false), makePeer("gm", "f", true), makePeer("other", "other", false)
	s := &Server{peers: map[*peer]bool{a: true, b: true, gm: true, other: true}}
	dispatch := func(p *peer, floor string, event *MapEvent) {
		s.mapEventCommand(ss, p, Command{Type: "mapEvent", SceneID: scene.ID, FloorID: floor, MapEvent: event})
	}
	pen := &MapInk{Points: []ScenePoint{{X: 5, Y: 10}, {X: 12, Y: 15}}, Width: 4, Color: "#ff5b67"}
	dispatch(a, "f", &MapEvent{Kind: "ink", ID: "pen", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 1 || len(a.out) != 1 || len(b.out) != 1 || len(gm.out) != 1 || len(other.out) != 0 {
		t.Fatal("stroke did not reach exactly the current floor")
	}
	dispatch(b, "f", &MapEvent{Kind: "ink", ID: "eraser", Ink: &MapInk{Points: pen.Points, Width: 5, Erase: true}})
	if len(scene.mapInk["f"].Batches) != 2 || !scene.mapInk["f"].Batches[1].Erase {
		t.Fatal("player could not erase another player's ink")
	}
	scene.MapTools.BlockDrawing = true
	scene.MapTools.BlockLaser = true
	dispatch(a, "f", &MapEvent{Kind: "ink", ID: "blocked", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 2 {
		t.Fatal("drawing permission bypassed")
	}
	count := len(b.out)
	dispatch(a, "f", &MapEvent{Kind: "laser", B: ScenePoint{X: 2}})
	if len(b.out) != count {
		t.Fatal("laser permission bypassed")
	}
	dispatch(a, "f", &MapEvent{Kind: "ruler", A: ScenePoint{}, B: ScenePoint{X: 5}})
	if len(b.out) != count+1 {
		t.Fatal("ruler incorrectly blocked")
	}
	dispatch(gm, "other", &MapEvent{Kind: "ink", ID: "wrong-floor", Ink: pen})
	if scene.mapInk["other"] != nil {
		t.Fatal("floor authorization bypassed")
	}
	dispatch(gm, "f", &MapEvent{Kind: "ink", ID: "gm", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 3 {
		t.Fatal("GM drawing incorrectly blocked")
	}
	scene.mapInk["f"].Points = maxMapInkPoints
	dispatch(gm, "f", &MapEvent{Kind: "ink", ID: "over-limit", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 3 {
		t.Fatal("ink budget exceeded")
	}
	s.mapEventCommand(ss, b, Command{Type: "mapSync", SceneID: scene.ID, FloorID: "f"})
	var snapshot map[string]any
	for len(b.out) > 0 {
		v := (<-b.out).(map[string]any)
		if v["type"] == "mapInkSnapshot" {
			snapshot = v
		}
	}
	if snapshot == nil || len(snapshot["batches"].([]MapInk)) != 3 {
		t.Fatal("reconnect snapshot lost drawing")
	}
	dispatch(gm, "f", &MapEvent{Kind: "clear"})
	if scene.mapInk["f"] != nil {
		t.Fatal("clear did not release drawing")
	}
}
