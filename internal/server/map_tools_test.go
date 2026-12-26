package server

import (
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func TestCalibrationPreservesPlacedTokens(t *testing.T) {
	scene := newScene("s", "test")
	old := scene.MapTools
	if old.Calibration.MetersPerUnit != .01 || old.Calibration.CellSize != 100 || old.DefaultTokenSize != 75 || old.DefaultTokenMeters != .75 {
		t.Fatal(old)
	}
	tokens := map[string]Token{"a": {Size: 75}, "b": {Size: 96, FloorID: "upper"}}
	for _, factor := range []float64{.25, .125, 1e-9, .01} {
		next := old
		next.Calibration.MetersPerUnit = factor
		if resized := rescaleSceneTokens(old, &next, tokens); resized != nil || tokens["a"].Size != 75 || tokens["b"].Size != 96 || next.DefaultTokenSize != min(maptools.MaxTokenSize, .75/factor) {
			t.Fatalf("recalibration changed placed tokens: %+v %+v", next, tokens)
		}
		old = next
	}
}

func TestDefaultTokenSizeRescalesCalibratedScene(t *testing.T) {
	old := maptools.MapToolSettings{Calibration: maptools.MapCalibration{MetersPerUnit: .25, CellSize: 4}, DefaultTokenSize: 4, DefaultTokenMeters: 1}
	tokens := map[string]Token{
		"default": {Size: 4},
		"larger":  {Size: 4.8, FloorID: "another-floor"},
		"smaller": {Size: 3.2},
	}
	size := 8.0
	next, ok := maptools.PatchMapTools(old, &maptools.MapToolPatch{DefaultTokenSize: &size})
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

func TestEmptyCombatFreezesNPCAndStartsFirstTurn(t *testing.T) {
	ss, scene, _ := maneuverFixture(t, false)
	scene.Initiative = maptools.InitiativeState{}
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	gm := &Member{ID: "gm", Role: "gm", GM: true}
	ss.Members[gm.ID] = gm
	p := &peer{member: gm, session: ss.ID, sceneID: scene.ID, floorID: firstFloorID(scene), out: make(chan any, 64)}
	var seq uint64
	update := func(operation, token string) {
		seq++
		s.command(ss, p, Command{Type: "initiativeUpdate", Client: "quick-start", Seq: seq, SceneID: scene.ID,
			InitiativeCommand: &maptools.InitiativeCommand{Operation: operation, TokenID: token}})
	}
	goal := npcDestination{Point: geom.ScenePoint{X: 120}, Speed: 10}
	if err := s.assignNPC(ss, scene, "source", goal, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if route := scene.npcRoutes["source"]; route == nil || route.index < 0 {
		t.Fatal("expected a moving NPC")
	}
	epoch := scene.RealtimeMoveEpoch
	update("start", "")
	v := projectInitiative(ss, scene, true)
	if !v.InCombat || v.Active != "" || v.Round != 0 || v.TurnID != "" || scene.RealtimeMoveEpoch == epoch {
		t.Fatalf("expected combat without a turn: %+v", v)
	}
	if route := scene.npcRoutes["source"]; route == nil || route.index >= 0 || route.reason != npcCombatPause {
		t.Fatal("NPC route still running")
	}
	if _, ok := applyInitiative(scene, &maptools.InitiativeCommand{Operation: "next"}); ok {
		t.Fatal("cannot advance an empty battle")
	}
	update("add", "a")
	turn := scene.Initiative
	if turn.Active != "a" || turn.Round != 1 || turn.TurnID == "" || len(turn.MovementReady) != 1 {
		t.Fatalf("first participant did not get a turn: %+v", turn)
	}
	update("set", "source")
	if len(scene.Initiative.Entries) != 2 || scene.Initiative.TurnID != turn.TurnID {
		t.Fatalf("adding a participant changed the current turn: %+v", scene.Initiative)
	}
	update("remove", "source")
	update("remove", "a")
	if ss.CombatSceneID != scene.ID || scene.Initiative.Round != 0 || scene.Initiative.Active != "" {
		t.Fatal("removing the last token should return to waiting")
	}
	update("end", "")
	if ss.CombatSceneID != "" || scene.npcRoutes["source"] == nil || scene.npcRoutes["source"].index < 0 {
		t.Fatal("NPC did not resume after empty battle")
	}
}

func TestMapToolsInitiativeRoster(t *testing.T) {
	scene := newScene("s", "test")
	scene.Tokens = map[string]Token{"a": {}, "b": {}, "c": {}}
	apply := func(cmd maptools.InitiativeCommand) {
		t.Helper()
		next, ok := applyInitiative(scene, &cmd)
		if !ok {
			t.Fatalf("rejected %+v", cmd)
		}
		scene.Initiative = next
	}
	for _, id := range []string{"a", "b", "c"} {
		apply(maptools.InitiativeCommand{Operation: "add", TokenID: id})
	}
	apply(maptools.InitiativeCommand{Operation: "start"})
	apply(maptools.InitiativeCommand{Operation: "move", TokenID: "c", TargetTokenID: "b"})
	if e := scene.Initiative.Entries[1]; e.TokenID != "c" || e.Score != 0 {
		t.Fatal(scene.Initiative.Entries)
	}
	apply(maptools.InitiativeCommand{Operation: "move", TokenID: "a", TargetTokenID: "b", After: true})
	if e := scene.Initiative.Entries[2]; e.TokenID != "a" || e.Score != -1 || scene.Initiative.Active != "a" || scene.Initiative.Round != 1 {
		t.Fatal(scene.Initiative)
	}
	for _, cmd := range []maptools.InitiativeCommand{
		{Operation: "add", TokenID: "a"},
		{Operation: "move", TokenID: "a", TargetTokenID: "unknown"},
	} {
		if _, ok := applyInitiative(scene, &cmd); ok {
			t.Fatal(cmd)
		}
	}
}

func TestMapToolsInitiativeRoundsAndHiddenTokens(t *testing.T) {
	scene := &Scene{ID: "scene", Floors: map[string]board.Floor{"floor": {ID: "floor"}}, Tokens: map[string]Token{"a": {ID: "a", Name: "A", FloorID: "floor", X: 140, Y: 200, Size: 30}, "b": {ID: "b", Name: "B", Hidden: true}}}
	ss := &Session{CombatSceneID: scene.ID, CombatSettings: maptools.CombatSettings{TurnIndicator: "arrow"}}
	apply := func(op string, id string, score float64) {
		t.Helper()
		v, ok := applyInitiative(scene, &maptools.InitiativeCommand{Operation: op, TokenID: id, Score: score})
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

func TestMapEmotesReplaceImmediatelyForVisiblePeers(t *testing.T) {
	scene := &Scene{ID: "s", Published: true, Floors: map[string]board.Floor{"f": {ID: "f"}},
		Tokens: map[string]Token{"hero": {ID: "hero", FloorID: "f", OwnerIDs: []string{"a"}, Size: 40, Opacity: 1}}}
	ss := &Session{ID: "c", Scenes: map[string]*Scene{scene.ID: scene}}
	s := &Server{peers: map[*peer]bool{}}
	add := func(id string, gm bool) *peer {
		p := &peer{member: &Member{ID: id, GM: gm}, session: ss.ID, sceneID: scene.ID, floorID: "f",
			region: &SceneRegion{Left: -100, Top: -100, Right: 100, Bottom: 100}, out: make(chan any, 12)}
		s.peers[p] = true
		return p
	}
	owner, player, gm, outside := add("a", false), add("b", false), add("gm", true), add("far", false)
	outside.region.Left = 80
	send := func(p *peer, id int) {
		s.mapEventCommand(ss, p, Command{Type: "mapEvent", SceneID: scene.ID, FloorID: "f",
			MapEvent: &maptools.MapEvent{Kind: "emote", ID: "hero", Emote: id}})
	}
	send(player, 1)
	send(owner, 7)
	send(owner, 2)
	send(owner, 6)
	if len(owner.out) != 0 || len(outside.out) != 0 {
		t.Fatal("echoed local animation or sent it outside the scene region")
	}
	for _, viewer := range []*peer{player, gm} {
		if len(viewer.out) != 2 {
			t.Fatalf("expected both reactions for %s", viewer.member.ID)
		}
		for _, want := range []int{2, 6} {
			msg := (<-viewer.out).(map[string]any)
			if event := msg["event"].(*maptools.MapEvent); event.ID != "hero" || event.Emote != want {
				t.Fatalf("wrong reaction: %+v", event)
			}
		}
	}
	token := scene.Tokens["hero"]
	token.Hidden = true
	scene.Tokens["hero"] = token
	send(gm, 4)
	if len(player.out) != 0 || len(owner.out) != 0 {
		t.Fatal("reaction revealed a hidden token")
	}
}

func TestMapToolsSharedInkPermissionsAndFloorIsolation(t *testing.T) {
	scene := &Scene{ID: "s", Published: true, Floors: map[string]board.Floor{"f": {ID: "f"}, "other": {ID: "other"}}}
	ss := &Session{ID: "c", Scenes: map[string]*Scene{"s": scene}}
	makePeer := func(id, floor string, gm bool) *peer {
		return &peer{member: &Member{ID: id, GM: gm}, session: ss.ID, sceneID: scene.ID, floorID: floor, out: make(chan any, 32)}
	}
	a, b, gm, other := makePeer("a", "f", false), makePeer("b", "f", false), makePeer("gm", "f", true), makePeer("other", "other", false)
	s := &Server{peers: map[*peer]bool{a: true, b: true, gm: true, other: true}}
	dispatch := func(p *peer, floor string, event *maptools.MapEvent) {
		s.mapEventCommand(ss, p, Command{Type: "mapEvent", SceneID: scene.ID, FloorID: floor, MapEvent: event})
	}
	pen := &maptools.MapInk{Points: []geom.ScenePoint{{X: 5, Y: 10}, {X: 12, Y: 15}}, Width: 4, Color: "#ff5b67"}
	dispatch(a, "f", &maptools.MapEvent{Kind: "ink", ID: "pen", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 1 || len(a.out) != 1 || len(b.out) != 1 || len(gm.out) != 1 || len(other.out) != 0 {
		t.Fatal("stroke did not reach exactly the current floor")
	}
	dispatch(b, "f", &maptools.MapEvent{Kind: "ink", ID: "eraser", Ink: &maptools.MapInk{Points: pen.Points, Width: 5, Erase: true}})
	if len(scene.mapInk["f"].Batches) != 2 || !scene.mapInk["f"].Batches[1].Erase {
		t.Fatal("player could not erase another player's ink")
	}
	scene.MapTools.BlockDrawing = true
	scene.MapTools.BlockLaser = true
	dispatch(a, "f", &maptools.MapEvent{Kind: "ink", ID: "blocked", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 2 {
		t.Fatal("drawing permission bypassed")
	}
	count := len(b.out)
	dispatch(a, "f", &maptools.MapEvent{Kind: "laser", B: geom.ScenePoint{X: 2}})
	if len(b.out) != count {
		t.Fatal("laser permission bypassed")
	}
	dispatch(a, "f", &maptools.MapEvent{Kind: "ruler", A: geom.ScenePoint{}, B: geom.ScenePoint{X: 5}})
	if len(b.out) != count+1 {
		t.Fatal("ruler incorrectly blocked")
	}
	dispatch(gm, "other", &maptools.MapEvent{Kind: "ink", ID: "wrong-floor", Ink: pen})
	if scene.mapInk["other"] != nil {
		t.Fatal("floor authorization bypassed")
	}
	dispatch(gm, "f", &maptools.MapEvent{Kind: "ink", ID: "gm", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 3 {
		t.Fatal("GM drawing incorrectly blocked")
	}
	scene.mapInk["f"].Points = maptools.WarnMapInkPoints
	dispatch(gm, "f", &maptools.MapEvent{Kind: "ink", ID: "over-limit", Ink: pen})
	if len(scene.mapInk["f"].Batches) != 4 || !maptools.MapInkOverBudget(scene.mapInk["f"]) {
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
	if !warned || snapshot == nil || len(snapshot["batches"].([]maptools.MapInk)) != 4 || snapshot["inkOverBudget"] != true {
		t.Fatal("drawing or warning lost on broadcast/reconnect")
	}
	dispatch(gm, "f", &maptools.MapEvent{Kind: "clear"})
	if scene.mapInk["f"] != nil {
		t.Fatal("clear did not release drawing")
	}
}
