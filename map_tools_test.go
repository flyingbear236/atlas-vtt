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

func TestCalibrationRescalesExistingAndDefaultTokens(t *testing.T) {
	old := normalizedMapTools(MapToolSettings{})
	tokens := map[string]Token{
		"default": {Size: 80},
		"larger":  {Size: 96, FloorID: "another-floor"},
	}
	next := old
	next.Calibration = MapCalibration{MetersPerUnit: .25, CellSize: 4}
	resized := rescaleSceneTokens(old, &next, tokens)
	if next.DefaultTokenSize != 4 || resized["default"].Size != 4 || math.Abs(resized["larger"].Size-4.8) > 1e-9 {
		t.Fatalf("first calibration did not preserve the 1.2 ratio: %+v %+v", next, resized)
	}
	if tokens["larger"].Size != 96 || resized["larger"].FloorID != "another-floor" {
		t.Fatal("resizing mutated the old scene or moved the token")
	}
	grid := next
	grid.Calibration.CellSize = 12
	if got := rescaleSceneTokens(next, &grid, resized); got != nil || grid.DefaultTokenSize != 4 {
		t.Fatal("changing the grid alone resized tokens")
	}
	second := next
	second.Calibration.MetersPerUnit = .125
	resizedAgain := rescaleSceneTokens(next, &second, resized)
	if second.DefaultTokenSize != 8 || math.Abs(resizedAgain["larger"].Size-9.6) > 1e-9 {
		t.Fatal("recalibration changed the relative token size")
	}
	extreme := second
	extreme.Calibration.MetersPerUnit = 1e-9
	limited := rescaleSceneTokens(second, &extreme, resizedAgain)
	if math.Abs(limited["larger"].Size-maxTokenSize) > 1e-9 || math.Abs(limited["larger"].Size/extreme.DefaultTokenSize-1.2) > 1e-9 {
		t.Fatal("size limits changed the relative token size")
	}
	restored := second
	got := rescaleSceneTokens(extreme, &restored, limited)
	if math.Abs(restored.DefaultTokenSize-8) > 1e-9 || math.Abs(got["larger"].Size-9.6) > 1e-9 {
		t.Fatal("returning to a regular calibration did not recover the intended sizes")
	}
}

func TestDefaultTokenSizeRescalesCalibratedScene(t *testing.T) {
	old := MapToolSettings{Calibration: MapCalibration{MetersPerUnit: .25, CellSize: 4}, DefaultTokenSize: 4, DefaultTokenMeters: 1}
	tokens := map[string]Token{
		"default": {Size: 4},
		"larger":  {Size: 4.8, FloorID: "another-floor"},
		"smaller": {Size: 3.2},
	}
	size := 8.0
	next, ok := patchMapTools(old, &MapToolPatch{DefaultTokenSize: &size})
	if !ok {
		t.Fatal("default diameter change was rejected")
	}
	resized := rescaleSceneTokens(old, &next, tokens)
	if next.Calibration != old.Calibration || next.DefaultTokenSize != 8 || next.DefaultTokenMeters != 2 {
		t.Fatalf("unexpected settings after changing the default diameter: %+v", next)
	}
	for id, token := range tokens {
		if resized[id].Size != token.Size*2 || resized[id].FloorID != token.FloorID {
			t.Fatalf("token %s did not retain its size ratio or floor: %+v", id, resized[id])
		}
	}
	if tokens["larger"].Size != 4.8 {
		t.Fatal("previous token map was mutated")
	}
	if repeated := rescaleSceneTokens(next, &next, resized); repeated != nil {
		t.Fatal("the current default diameter caused another resize")
	}
}

func TestMapToolsInitiativeRoundsAndHiddenTokens(t *testing.T) {
	scene := &Scene{ID: "scene", Floors: map[string]Floor{"floor": {ID: "floor"}}, Tokens: map[string]Token{"a": {ID: "a", Name: "A", FloorID: "floor", X: 140, Y: 200, Size: 30}, "b": {ID: "b", Name: "B", Hidden: true}}}
	ss := &Session{CombatSceneID: scene.ID, CombatSettings: CombatSettings{TurnIndicator: "arrow"}}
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
	if len(projected.Entries) != 1 || projected.Entries[0].TokenID != "a" || projected.Active != "" || projected.ActivePosition != nil {
		t.Fatalf("leaked hidden token %+v", projected)
	}
	apply("next", "", 0)
	projected = projectInitiative(ss, scene, true)
	if projected.Active != "a" || projected.ActivePosition == nil || *projected.ActivePosition != (initiativePosition{FloorID: "floor", X: 140, Y: 200, Size: 30}) {
		t.Fatalf("arrow has no visible token position: %+v", projected)
	}
	ss.CombatSettings.TurnIndicator = "highlight"
	if projectInitiative(ss, scene, true).ActivePosition != nil {
		t.Fatal("highlight mode included an offscreen position")
	}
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
	scene.mapInk["f"].Points = warnMapInkPoints
	dispatch(gm, "f", &MapEvent{Kind: "ink", ID: "over-limit", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 4 || !mapInkOverBudget(scene.mapInk["f"]) {
		t.Fatal("drawing past advisory threshold was not accepted")
	}
	s.mapEventCommand(ss, b, Command{Type: "mapSync", SceneID: scene.ID, FloorID: "f"})
	var snapshot map[string]any
	warned := false
	for len(b.out) > 0 {
		v := (<-b.out).(map[string]any)
		if v["type"] == "mapInkSnapshot" {
			snapshot = v
		} else if v["type"] == "mapEvent" && v["inkOverBudget"] == true {
			warned = true
		}
	}
	if !warned || snapshot == nil || len(snapshot["batches"].([]MapInk)) != 4 || snapshot["inkOverBudget"] != true {
		t.Fatal("drawing or warning lost on broadcast/reconnect")
	}
	dispatch(gm, "f", &MapEvent{Kind: "clear"})
	if scene.mapInk["f"] != nil {
		t.Fatal("clear did not release drawing")
	}
}

func TestMapInkAdvisoryThresholds(t *testing.T) {
	if mapInkOverBudget(nil) || mapInkOverBudget(&mapInkFloor{Points: warnMapInkPoints, Batches: make([]MapInk, warnMapInkBatches)}) {
		t.Fatal("warning at or below threshold")
	}
	if !mapInkOverBudget(&mapInkFloor{Points: warnMapInkPoints + 1}) || !mapInkOverBudget(&mapInkFloor{Batches: make([]MapInk, warnMapInkBatches+1)}) {
		t.Fatal("warning missing beyond either threshold")
	}
}
