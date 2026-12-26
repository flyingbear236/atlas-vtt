package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	"planar/internal/diagnostics"
	"planar/internal/dice"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
	"planar/internal/vision"
)

func installVisionBarriers(sc *Scene, doorOpen bool) {
	f := firstFloorID(sc)
	floor := sc.Floors[f]
	block := true
	floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"a": {X: 20, Y: -30}, "b": {X: 20, Y: 10}, "c": {X: 20, Y: 30}},
		Segments: map[string]board.ObstacleSegment{
			"door":   {A: "a", B: "b", Kind: "door", Open: doorOpen, Overrides: board.ObstacleProperties{BlocksVision: &block, BlocksMovement: &block}},
			"window": {A: "b", B: "c", Kind: "window", Overrides: board.ObstacleProperties{BlocksMovement: &block}},
		}}
	sc.Floors[f] = floor
}

func TestVisionDoorWindowAndSelectiveDelta(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	floor := firstFloorID(scene)
	installVisionBarriers(scene, false)
	scene.ObstacleSettings.FieldOfView = true
	scene.ObstacleSettings.Collisions = true
	region := &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: region, out: make(chan any, 12)}
	p.member.GM, p.member.Role = false, "player"
	s := &Server{peers: map[*peer]bool{p: true}}
	view := visionForPeer(ss, scene, p, floor)
	if !view.seesPoint(floor, geom.ScenePoint{X: 40, Y: 24}) || view.seesPoint(floor, geom.ScenePoint{X: 40, Y: 0}) || view.seesPoint("else", geom.ScenePoint{X: 40, Y: 24}) {
		t.Fatal("broken visibility through a door, window or floor")
	}
	if scene.movementAllowed(floor, geom.ScenePoint{X: 0, Y: 0}, geom.ScenePoint{X: 40, Y: 24}, tokenMovementLimits{}) {
		t.Fatal("transparent window should still block movement")
	}
	snapshot := s.snapshotSceneForPeer(ss, p).(map[string]any)
	if _, ok := snapshot["tokens"].(map[string]Token)["t"]; ok {
		t.Fatal("hidden token was sent")
	}
	a := audienceForAction(ss, p)
	if a.seesActionTarget(ActionInstanceRef{CharacterID: "other"}) || a.seesTargetToken(scene.Tokens["t"]) {
		t.Fatal("a direct target request could select the hidden character")
	}
	if _, ok := visibleCharacterHover(ss, p, "t"); ok || peerCanAccessVisionSheet(ss, p, "other") {
		t.Fatal("hidden character details remained available")
	}
	if rollVisibleInVision(ss, p, dice.RollEvent{CharacterInstanceID: "other"}) {
		t.Fatal("a character-specific roll disclosed a hidden character")
	}
	installVisionBarriers(scene, true)
	if !s.refreshVisionProjection(ss, scene, p, "") {
		t.Fatal("opening the door did not update projection")
	}
	msg := (<-p.out).(map[string]any)
	if msg["type"] != "visionPatch" || msg["tokens"].(map[string]Token)["t"].ID == "" {
		t.Fatal("opening the door did not send the newly visible target")
	}
	installVisionBarriers(scene, false)
	s.refreshVisionProjection(ss, scene, p, "")
	msg = (<-p.out).(map[string]any)
	removed := msg["removedTokens"].([]string)
	if len(removed) != 2 {
		t.Fatalf("expected both aliases to leave the projection, got %v", removed)
	}
	if _, ok := p.visionTokens["t"]; ok {
		t.Fatal("hidden target remained delivered")
	}
}

func TestVisionLensEffectsAndUnion(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	m.GM, m.Role = false, "player"
	rules, err := ParseRulesetTOML([]byte(`
[stat.sight_angle]
type = "number"
default = 90
vision = "angle"
[stat.sight_base]
type = "number"
default = 12
[stat.sight_range]
type = "number"
default = {formula = "stat.sight_base * 2"}
vision = "range"
vision_unit = "m"
[effect.blind]
name = "Blind"
application = ["character"]
target = "stat.sight_range"
formula = "0"
[effect.optics]
name = "Optics"
application = ["character"]
target = "stat.sight_range"
formula = "target + 20"
`))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	ss.CharacterInstances = map[string]CharacterInstance{"hero": NewCharacterInstance("hero", nil), "other": NewCharacterInstance("other", nil)}
	floor := firstFloorID(sc)
	sc.ObstacleSettings.FieldOfView = true
	t2 := sc.Tokens["t"]
	t2.OwnerIDs = []string{m.ID}
	t2.LookAngle = 180
	sc.Tokens[t2.ID] = t2
	sc.rebuildRuntime()
	p := &peer{member: m, sceneID: sc.ID, activeTokenID: "a", floorID: floor}
	first := visionForPeer(ss, sc, p, floor)
	cachedRules := ss.movementRules
	if cachedRules == nil {
		t.Fatal("vision did not cache the rules for the observer")
	}
	if !first.seesPoint(floor, geom.ScenePoint{X: 25, Y: 0}) || first.seesPoint(floor, geom.ScenePoint{X: -25, Y: 0}) || first.seesPoint(floor, geom.ScenePoint{X: 250, Y: 0}) {
		t.Fatalf("effective cone or computed range is incorrect: %+v", first.eyes[0].key.lens)
	}
	p.visionMode = visionUnion
	union := visionForPeer(ss, sc, p, floor)
	if len(union.eyes) != 2 || !union.seesPoint(floor, geom.ScenePoint{X: -25, Y: 0}) || union.eyes[0] != first.eyes[0] {
		t.Fatal("union did not add the second cone or rebuilt the first")
	}
	t2.LookAngle = 0
	sc.Tokens[t2.ID] = t2
	rotated := visionForPeer(ss, sc, p, floor)
	if rotated.eyes[0] != union.eyes[0] || rotated.eyes[1] == union.eyes[1] || rotated.seesPoint(floor, geom.ScenePoint{X: -25, Y: 0}) {
		t.Fatal("turning one observer did not selectively update the union")
	}
	c := ss.CharacterInstances["hero"]
	c.EffectIDs = []string{"optics"}
	ss.CharacterInstances[c.ID] = c
	ss.CharacterRevision++
	if lens := resolveVisionLens(ss, c.ID); lens.meters != 44 {
		t.Fatalf("range bonus not applied: %v", lens.meters)
	}
	if ss.movementRules != cachedRules {
		t.Fatal("a character effect needlessly rebuilt the vision rules")
	}
	c.EffectIDs = []string{"blind"}
	ss.CharacterInstances[c.ID] = c
	ss.CharacterRevision++
	blinded := visionForPeer(ss, sc, p, floor)
	if blinded.eyes[0].radius != 0 || !blinded.seesToken(sc, sc.Tokens["a"], true) {
		t.Fatal("the blindness effect failed or hid the user's own token")
	}
	p.member = &Member{ID: "spectator", Role: "player"}
	p.activeTokenID = ""
	if v := visionForPeer(ss, sc, p, floor); !v.presentation().NoObserver || v.seesPoint(floor, geom.ScenePoint{}) {
		t.Fatal("unassigned spectator received visibility")
	}
}

func TestVisionLookDirectionCommitsWithoutMovementCost(t *testing.T) {
	ss, scene, member := movementFixture(t)
	files := make(map[string]string, len(ss.Ruleset.Files)+1)
	for name, file := range ss.Ruleset.Files {
		files[name] = file.Source
	}
	files["vision.toml"] = "[stat.sight_angle]\ntype='number'\ndefault=90\nvision='angle'\n"
	rules, err := CompileRulesetFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	scene.ObstacleSettings.FieldOfView = true
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	original := scene.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, floorID: original.FloorID, activeTokenID: original.ID, out: make(chan any, 8)}
	angle := 135.
	cmd := Command{Type: "visionDirection", Client: "look", Seq: 1, SceneID: scene.ID, Token: Token{ID: original.ID}, LookAngle: &angle}
	s.command(ss, p, cmd)
	next := scene.Tokens[original.ID]
	if next.LookAngle != 135 || next.Rotation != original.Rotation || next.X != original.X ||
		ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 9144 || len(scene.Initiative.MovementUsed) != 0 {
		t.Fatal("look rotation was rejected or used the movement budget")
	}
	p.member = &Member{ID: "spectator", Role: "player"}
	angle = 180
	s.command(ss, p, cmd)
	if scene.Tokens[original.ID].LookAngle != 135 || ss.Receipts["spectator:look"].Error == "" {
		t.Fatal("a spectator could change another token's view")
	}
}

func TestVisionRevokesHoverPortraitGrant(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	f := firstFloorID(scene)
	installVisionBarriers(scene, true)
	scene.ObstacleSettings.FieldOfView = true
	portrait := raster.Asset{ID: "portrait-vision", Kind: raster.AssetKindScene, RepresentationVersion: raster.UniversalRepresentationVersion}
	ss.Assets = map[string]raster.Asset{portrait.ID: portrait}
	c := ss.CharacterInstances["other"]
	c.PortraitAssetID = portrait.ID
	ss.CharacterInstances[c.ID] = c
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: f, activeTokenID: "a",
		region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}, out: make(chan any, 2)}
	s := &Server{peers: map[*peer]bool{p: true}}
	s.sendCharacterHover(ss, p, Command{SceneID: scene.ID, TokenID: "t"})
	msg := (<-p.out).(map[string]any)
	media, ok := msg["media"].(map[string]any)
	if !ok {
		t.Fatal("visible target did not provide its portrait")
	}
	grant := media["grant"].(string)
	if !s.validVisionHoverMedia(ss, m, scene.ID, portrait.ID, grant) {
		t.Fatal("visible portrait grant was rejected")
	}
	installVisionBarriers(scene, false)
	if s.validVisionHoverMedia(ss, m, scene.ID, portrait.ID, grant) || validObjectMediaGrant(ss, m, portrait.ID, grant) {
		t.Fatal("the retained grant could retrieve a hidden portrait")
	}
}

func TestAreaSpatialPropagationAndTicks(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	f := firstFloorID(sc)
	floor := sc.Floors[f]
	windowPolicy := map[string]bool{"gas": true, "blast": false}
	wallPolicy := map[string]bool{"gas": true, "blast": true}
	floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"w1": {X: 20, Y: -100}, "w2": {X: 20, Y: 100}, "a": {X: 40, Y: -100}, "b": {X: 40, Y: 100}},
		Segments: map[string]board.ObstacleSegment{
			"window": {A: "w1", B: "w2", Kind: "window", Overrides: board.ObstacleProperties{Areas: &windowPolicy}},
			"wall":   {A: "a", B: "b", Kind: "wall", Overrides: board.ObstacleProperties{Areas: &wallPolicy}},
		}}
	sc.Floors[f] = floor
	base := AreaEffect{ID: "zone", Center: geom.ScenePoint{}, FloorID: f, RadiusMeters: 6}
	gas, blast, magic := base, base, base
	gas.ID, gas.Category = "gas", "gas"
	blast.ID, blast.Category = "blast", "blast"
	magic.ID, magic.Category, magic.IgnoreObstacles = "magic", "blast", true
	for _, tt := range []struct {
		area                        AreaEffect
		near, window, wall, clipped bool
	}{{gas, true, false, false, true}, {blast, true, true, false, true}, {magic, true, true, true, false}} {
		got := []bool{tt.area.containsPoint(sc, geom.ScenePoint{X: 10, Y: 0}), tt.area.containsPoint(sc, geom.ScenePoint{X: 30, Y: 0}), tt.area.containsPoint(sc, geom.ScenePoint{X: 50, Y: 0}), len(tt.area.geometry(sc, nil).contour) > 0}
		if !reflect.DeepEqual(got, []bool{tt.near, tt.window, tt.wall, tt.clipped}) {
			t.Fatalf("%s: %v", tt.area.ID, got)
		}
	}
	now := time.Now()
	beforeHP := ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer()
	req := &manualAreaRequest{EffectID: "burning", FloorID: f, Center: geom.ScenePoint{}, RadiusMeters: 6, DurationMS: -1, Color: "#e2a36e",
		SourceFields: capturedFields{"source.damage": int64(3)}, AreaSpatial: AreaSpatial{Category: "gas", BlocksVision: true}}
	batch := effectClockBatch{ss: ss}
	if err := batch.createManualArea(sc, req, f, now); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["other"].TimedEffects) != 0 {
		t.Fatal("gas granted an effect through the window")
	}
	sc.ObstacleSettings.FieldOfView = true
	view := visionForPeer(ss, sc, &peer{member: &Member{ID: "gm", GM: true}, visionMode: visionSelected, activeTokenID: "a"}, f)
	if len(view.eyes) != 1 || view.eyes[0].radius != 0 {
		t.Fatal("observer inside opaque gas should be blind")
	}
	geometry := *floor.Obstacles
	geometry.Segments = map[string]board.ObstacleSegment{}
	floor.Obstacles = &geometry
	sc.Floors[f] = floor
	batch = effectClockBatch{ss: ss, clockTime: now}
	if err := batch.reconcileAreaModifiers(true); err != nil {
		t.Fatal(err)
	}
	if err := batch.areaTickRecipients(sc, sc.Areas[0], batch.areaRecipients(sc.Areas[0], sc, "")); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["other"].TimedEffects) != 1 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != beforeHP-3 {
		t.Fatal("opening the path did not update membership and tick through it")
	}
}

func TestAreaSpatialTOMLValidation(t *testing.T) {
	program := `
[effect.smoke]
name="Smoke"
application=["area"]
kind="periodic"
apply={path="target.stat.hp.current",formula="0"}
[effect.smoke.area_defaults]
blocks_vision=true
category="gas"
ignore_obstacles=false
actor_effects=["unknown"]
[stat.hp]
type="integer"
resource=true
default=10
`
	if _, err := ParseRulesetTOML([]byte(program)); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("invalid effect not rejected: %v", err)
	}
	raw, err := json.Marshal(AreaSpatial{Category: "gas", BlocksVision: true})
	if err != nil || !strings.Contains(string(raw), "\"blocksVision\":true") {
		t.Fatalf("bad area wire format %s: %v", raw, err)
	}
}

func BenchmarkVisionFourObservers512Walls(b *testing.B) {
	sc := newScene("s", "Sight")
	floorID := firstFloorID(sc)
	floor := sc.Floors[floorID]
	floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	block := true
	for i := range 512 {
		a, z := fmt.Sprint("a", i), fmt.Sprint("b", i)
		x, y := float64((i%32)*32), float64((i/32)*32)
		floor.Obstacles.Nodes[a] = geom.ScenePoint{X: x, Y: y}
		floor.Obstacles.Nodes[z] = geom.ScenePoint{X: x + 12, Y: y + 22}
		floor.Obstacles.Segments[a] = board.ObstacleSegment{A: a, B: z, Kind: "wall", Overrides: board.ObstacleProperties{BlocksVision: &block}}
	}
	sc.Floors[floorID] = floor
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1}
	sc.ObstacleSettings.FieldOfView = true
	p := &peer{member: &Member{ID: "player", Role: "player"}, visionMode: visionUnion}
	for i := range 4 {
		id := fmt.Sprint(i)
		sc.Tokens[id] = Token{ID: id, FloorID: floorID, X: float64(200 + i*100), Y: 200, OwnerIDs: []string{p.member.ID}}
	}
	ss := &Session{}
	v := visionForPeer(ss, sc, p, floorID)
	b.Run("cachedQueries", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v.seesPoint(floorID, geom.ScenePoint{X: 320, Y: 228})
		}
	})
	b.Run("movingObserver", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			t := sc.Tokens["0"]
			t.X += .1
			if t.X > 250 {
				t.X = 200
			}
			sc.Tokens[t.ID] = t
			visionForPeer(ss, sc, p, floorID)
		}
	})
}

func TestVisionConesAreLimitedToPlayerTokensAndGMSelection(t *testing.T) {
	ss, player, scene := spatialFixture(t)
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	installVisionBarriers(scene, false)
	gm := &Member{ID: "gm", GM: true}
	ss.Members[gm.ID] = gm
	ss.Members["ally"] = &Member{ID: "ally"}
	ally := scene.Tokens["alias"]
	ally.OwnerIDs = []string{"ally"}
	ally.X = 5
	scene.Tokens[ally.ID] = ally
	for i := range 500 {
		npc := scene.Tokens["t"]
		npc.ID = fmt.Sprintf("npc-%d", i)
		scene.Tokens[npc.ID] = npc
	}
	scene.rebuildRuntime()
	p := &peer{member: gm, activeTokenID: "t", floorID: floor, visionTokens: scene.Tokens}
	p.visionSent = visionForPeer(ss, scene, p, floor)
	if p.coneUpdate(ss, scene, true) != nil {
		t.Fatal("overlay must be opt-in")
	}
	p.cones = &coneSubscription{}
	view := p.coneUpdate(ss, scene, true)
	if len(p.cones.lenses) != 3 || p.cones.lenses["t"].Radius <= 0 || p.cones.lenses["a"].Radius <= 0 || p.cones.lenses["alias"].Radius <= 0 || view["geometry"] == nil {
		t.Fatal("expected only the selected NPC and both players")
	}
	if len(p.visionSent.eyes) != 0 || p.coneUpdate(ss, scene, false) != nil {
		t.Fatal("cones must not add observers or retransmit stationary data")
	}
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 75}
	p.visionSent = visionForPeer(ss, scene, p, floor)
	if p.coneUpdate(ss, scene, false) == nil || p.cones.lenses["t"].Angle != 75 {
		t.Fatal("cached cone ignored a change to the vision settings")
	}
	p.activeTokenID = ""
	if view = p.coneUpdate(ss, scene, false); len(p.cones.lenses) != 2 || view["reuseGeometry"] != true {
		t.Fatal("deselection should drop the NPC and retain the obstacle index")
	}
	p.member, p.activeTokenID = player, "a"
	scene.ObstacleSettings.StrictVisionPrediction = true
	p.visionSent = visionForPeer(ss, scene, p, floor)
	p.visionTokens = map[string]Token{"a": scene.Tokens["a"], "alias": ally}
	view = p.coneUpdate(ss, scene, true)
	if len(p.cones.lenses) != 1 || p.cones.lenses["alias"].Radius <= 0 || view["geometry"] != nil || view["reuseGeometry"] != nil {
		t.Fatal("player received an unauthorized cone or map geometry")
	}
	delete(p.visionTokens, "alias")
	if p.coneUpdate(ss, scene, false) == nil || len(p.cones.lenses) != 0 {
		t.Fatal("an unseen player retained a cone")
	}
	ss.VisionVisual = &vision.VisionVisualSettings{PlayerConesDisabled: true}
	if p.coneUpdate(ss, scene, true) != nil {
		t.Fatal("disabled player received cones")
	}
}

func TestPlayerConeDuringBriefCombatSight(t *testing.T) {
	ss, scene, m, eyes, path := slitFixture(t)
	ss.Members["ally"] = &Member{ID: "ally"}
	path.From.OwnerIDs, path.To.OwnerIDs = []string{"ally"}, []string{"ally"}
	p := &peer{session: ss.ID, member: m, sceneID: scene.ID, floorID: eyes.From.FloorID, activeTokenID: eyes.From.ID,
		region: &SceneRegion{Left: -20, Top: -20, Right: 20, Bottom: 20}, cones: &coneSubscription{}}
	p.visionSent = visionForPeer(ss, scene, p, p.floorID)
	s := &Server{peers: map[*peer]bool{p: true}}
	sight := s.newManeuverSight(ss, scene, path.From)
	sight.record(ss, scene, path, 0, 1)
	report := sight.projection(p)
	if report == nil || report.Cones[path.From.ID].Radius <= 0 || len(report.Faces) == 0 || len(report.Faces[0].Token.OwnerIDs) != 0 {
		t.Fatal("a briefly visible player needs a lens without disclosing ownership")
	}
}

func TestActionOutsideVisionExplainsRejection(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	scene.ObstacleSettings.FieldOfView = true
	installVisionBarriers(scene, false)
	req := ActionExecutionRequest{ActorTokenID: "a", CharacterID: "hero", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
	plan := compiledAction{selector: "select(character)"}
	var run actionExecution
	if err := run.resolveSpatial(ss, scene, m, plan, req); err == nil || err.Error() != targetOutsideVision {
		t.Fatalf("unexpected visibility error: %v", err)
	}
	req.TargetTokenID = "missing"
	if err := run.resolveSpatial(ss, scene, m, plan, req); err == nil || err.Error() == targetOutsideVision {
		t.Fatalf("missing token was mistaken for a visibility failure: %v", err)
	}
}

func TestVisionPredictionGeometryPolicyAndReuse(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = true, "gm"
	floor := firstFloorID(scene)
	installVisionBarriers(scene, false)
	scene.ObstacleSettings.FieldOfView = true
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", visionMode: visionSelected, region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}, out: make(chan any, 12)}
	s := &Server{peers: map[*peer]bool{p: true}}
	v := visionForPeer(ss, scene, p, floor)
	initial := decorateVisionAngles(ss, p, v, scene.Tokens)
	if initial.PredictionGeometryPublic {
		t.Fatal("editor geometry must not be marked public")
	}
	if len(initial.PredictionEyes) != 1 || initial.PredictionEyes[0].ID != "a" || initial.PredictionEyes[0].Radius <= 0 || initial.PredictionGeometry == nil || len(initial.PredictionGeometry.Edges) == 0 {
		t.Fatal("editor did not receive eye and prediction geometry")
	}
	p.visionSent = v
	p.predictionGeometrySent = initial.PredictionGeometry
	moved := scene.Tokens["a"]
	moved.X += 1
	scene.Tokens[moved.ID] = moved
	scene.rebuildRuntime()
	// Runtime rebuild may retain cached opacity; accept reuse or replacement.
	if !s.refreshVisionProjection(ss, scene, p, moved.ID) {
		t.Fatal("moving the eye did not refresh the projection")
	}
	patch := (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if patch.PredictionGeometry == nil && !patch.ReusePredictionGeometry {
		t.Fatal("editor delta lost the prediction geometry")
	}
	moved.X += 1
	old := scene.Tokens[moved.ID]
	scene.Tokens[moved.ID] = moved
	scene.Revision++
	scene.applyTokenRuntimeChange(old, true, moved, true)
	if !s.refreshVisionProjection(ss, scene, p, moved.ID) {
		t.Fatal("second move did not refresh the projection")
	}
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if patch.PredictionGeometry != nil || !patch.ReusePredictionGeometry {
		t.Fatal("unchanged prediction geometry was retransmitted")
	}
	// Player View uses the same public policy as a real player, but a
	// previous editor-only baseline must not be reused across that boundary.
	p.playerPreview = true
	v = visionForPeer(ss, scene, p, floor)
	preview := decorateVisionAngles(ss, p, v, scene.Tokens)
	if len(preview.PredictionEyes) != 1 || preview.PredictionGeometry == nil || !preview.PredictionGeometryPublic {
		t.Fatal("Player View lacks public geometry")
	}
	m.GM, m.Role, p.playerPreview = false, "player", false
	snapshot := s.snapshotSceneForPeer(ss, p).(map[string]any)
	player := snapshot["vision"].(visionPresentation)
	if !player.PredictionGeometryPublic || player.PredictionGeometry == nil || snapshot["tokens"].(map[string]Token)["t"].ID != "" {
		t.Fatal("public geometry missing or protected token leaked")
	}
	if !s.refreshVisionProjection(ss, scene, p, "", true) {
		t.Fatal("missing forced delta")
	}
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if !patch.ReusePredictionGeometry || !patch.PredictionGeometryPublic || patch.PredictionGeometry != nil {
		t.Fatal("public geometry was resent")
	}
	// Strict scene mode revokes the prediction resource, while keeping eye metadata.
	scene.ObstacleSettings.StrictVisionPrediction = true
	s.refreshVisionProjection(ss, scene, p, "", true)
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if patch.PredictionGeometry != nil || patch.ReusePredictionGeometry || patch.PredictionGeometryPublic || len(patch.PredictionEyes) != 1 || p.predictionGeometrySent != nil {
		t.Fatal("strict policy did not revoke geometry")
	}
	scene.ObstacleSettings.StrictVisionPrediction = false
	s.refreshVisionProjection(ss, scene, p, "", true)
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if patch.PredictionGeometry == nil || patch.ReusePredictionGeometry || !patch.PredictionGeometryPublic {
		t.Fatal("geometry not resent after revocation")
	}
	// An invisible area blocks public prediction without serializing its shape.
	scene.Areas = []AreaEffect{{ID: "secret-smoke", FloorID: floor, Center: geom.ScenePoint{X: 40, Y: 0}, RadiusMeters: 2, AreaSpatial: AreaSpatial{BlocksVision: true}, Visible: false}}
	s.refreshVisionProjection(ss, scene, p, "", true)
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if patch.PredictionGeometry != nil || patch.ReusePredictionGeometry || patch.PredictionGeometryPublic {
		t.Fatal("invisible smoke leaked")
	}
	scene.Areas[0].Visible = true
	s.refreshVisionProjection(ss, scene, p, "", true)
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	if patch.PredictionGeometry == nil || !patch.PredictionGeometryPublic || len(patch.PredictionGeometry.Smoke) != 1 {
		t.Fatal("public smoke change did not invalidate cache")
	}
	// The presence of a hidden door disables the public resource even if open.
	installVisionBarriers(scene, true)
	geometry := scene.Floors[floor].Obstacles
	door := geometry.Segments["door"]
	door.Hidden = true
	geometry.Segments["door"] = door
	s.refreshVisionProjection(ss, scene, p, "", true)
	patch = (<-p.out).(map[string]any)["vision"].(visionPresentation)
	encoded, err := json.Marshal(patch)
	if err != nil || strings.Contains(string(encoded), `"predictionGeometry"`) || strings.Contains(string(encoded), `"reusePredictionGeometry"`) || patch.PredictionGeometryPublic {
		t.Fatalf("secret geometry leaked: %s (%v)", encoded, err)
	}

}

func TestVisionDirectionPreviewReceiptBarrier(t *testing.T) {
	ss, scene, member := movementFixture(t)
	files := make(map[string]string, len(ss.Ruleset.Files)+1)
	for name, file := range ss.Ruleset.Files {
		files[name] = file.Source
	}
	files["vision.toml"] = "[stat.sight_angle]\ntype='number'\ndefault=90\nvision='angle'\n"
	rules, err := CompileRulesetFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	scene.ObstacleSettings.FieldOfView = true
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	original := scene.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, floorID: original.FloorID, activeTokenID: original.ID, out: make(chan any, 8)}
	angle := 90.
	preview := Command{Type: "visionDirectionPreview", Client: "look", SceneID: scene.ID, Token: Token{ID: original.ID}, LookAngle: &angle}
	s.command(ss, p, preview)
	if scene.Tokens[original.ID].LookAngle != 90 || ss.Receipts[member.ID+":look"].Seq != 0 || len(p.out) != 0 {
		t.Fatal("realtime heading preview did not use the unacknowledged path")
	}
	angle = 135
	final := preview
	final.Type, final.Seq = "visionDirection", 1
	s.command(ss, p, final)
	if scene.Tokens[original.ID].LookAngle != 135 || ss.Receipts[member.ID+":look"].Seq != 1 {
		t.Fatal("final heading was not reliably committed")
	}
	angle = 180
	s.command(ss, p, preview)
	if scene.Tokens[original.ID].LookAngle != 135 {
		t.Fatal("stale preview overwrote a newer reliable heading")
	}
	preview.After = 1
	s.command(ss, p, preview)
	next := scene.Tokens[original.ID]
	if next.LookAngle != 180 || next.X != original.X || next.Y != original.Y || next.Rotation != original.Rotation || len(scene.Initiative.MovementUsed) != 0 || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 9144 {
		t.Fatal("look preview modified movement or did not follow the latest receipt")
	}
	p.member = &Member{ID: "spectator", Role: "player"}
	angle = 200
	s.command(ss, p, preview)
	if scene.Tokens[original.ID].LookAngle != 180 {
		t.Fatal("unauthorized peer changed another token's heading")
	}

	if ss.battle == nil || ss.battle.Cursor != 1 || len(s.dirtyPoses) != 0 {
		t.Fatal("previews must not create combat steps or pending pose writes")
	}
	// A separate full save during a gesture must persist the confirmed pose.
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := s.database.db.QueryRow("SELECT body FROM objects WHERE campaign=? AND scene=? AND kind='token' AND id=?", ss.ID, scene.ID, original.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored Token
	if err := json.Unmarshal(raw, &stored); err != nil || stored.LookAngle != 135 || scene.Tokens[original.ID].LookAngle != 180 {
		t.Fatalf("save mixed up preview and confirmed heading: %s (%v)", raw, err)
	}
	step := ss.battle.top(false)
	applyCombatTestStep(t, ss, scene, step, false)
	if scene.Tokens[original.ID].LookAngle != original.LookAngle {
		t.Fatal("undo must discard pending previews and restore the pre-gesture angle")
	}
	applyCombatTestStep(t, ss, scene, step, true)
	if scene.Tokens[original.ID].LookAngle != 135 {
		t.Fatal("redo must restore the confirmed angle")
	}

	p.member = member
	angle = 225
	s.command(ss, p, preview)
	final.Type, final.Seq = "visionDirectionFinal", 2
	s.command(ss, p, final)
	if ss.battle.Cursor != 2 || scene.Tokens[original.ID].LookAngle != angle {
		t.Fatal("a final matching its preview must still commit exactly one turn")
	}
	applyCombatTestStep(t, ss, scene, ss.battle.top(false), false)
	if scene.Tokens[original.ID].LookAngle != 135 {
		t.Fatal("matching final lost its original heading")
	}
}

func TestCampaignVisionOverrideAllowsLookCommands(t *testing.T) {
	ss, scene, member := movementFixture(t)
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 120}
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	original := scene.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, floorID: original.FloorID, activeTokenID: original.ID, out: make(chan any, 16)}
	angle := 90.
	preview := Command{Type: "visionDirectionPreview", Client: "look", SceneID: scene.ID, Token: Token{ID: original.ID}, LookAngle: &angle}
	s.command(ss, p, preview)
	if scene.Tokens[original.ID].LookAngle != 90 {
		t.Fatal("campaign cone did not allow realtime rotation")
	}
	angle = 180
	final := preview
	final.Type, final.Seq = "visionDirection", 1
	s.command(ss, p, final)
	if scene.Tokens[original.ID].LookAngle != 180 || ss.Receipts[member.ID+":look"].Error != "" {
		t.Fatal("campaign cone did not allow final rotation")
	}
	ss.VisionVisual.AngleOverride = 360
	preview.After = 1
	angle = 45
	issue := visionDirectionIssue(ss, scene, p, preview, scene.ID, scene.Tokens[original.ID], true)
	if issue != "Поворот взгляда: действующий угол обзора равен 360 градусам" || diagnostics.Reason(issue) != issue {
		t.Fatalf("full-circle rejection not classified: %q", issue)
	}
	s.command(ss, p, preview)
	if scene.Tokens[original.ID].LookAngle != 180 {
		t.Fatal("full-circle look command changed heading")
	}
}

func TestVisionVisualCampaignPersistence(t *testing.T) {
	root := t.TempDir()
	s := testServer(t, root)
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	gm := post(t, ts.URL+"/api/sessions", map[string]string{"name": "Visual settings"})
	player := post(t, ts.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Alice"})
	set := func(key, body string, want int) {
		t.Helper()
		req, e := http.NewRequest("POST", ts.URL+"/api/campaign/vision-visual?session="+gm["session"], bytes.NewBufferString(body))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("status %d, want %d", resp.StatusCode, want)
		}
	}
	const disabled = `{"playerConesDisabled":true,"softEdges":false,"revealMs":0,"angleOverride":0,"combatMoveMs":0,"entityFade":false,"shapeMode":4,"nearRadius":2.1,"shapeOffset":0.5}`
	set(player["key"], disabled, 403)
	set(gm["key"], `{"softEdges":false}`, 400)
	s.mu.Lock()
	ss := s.sessions[gm["session"]]
	defaults := visionVisualSettings(ss)
	s.mu.Unlock()
	if defaults != (vision.VisionVisualSettings{SoftEdges: true, RevealMS: 0, CombatMoveMS: 180, EntityFade: true, ShapeMode: 3, NearRadius: 1.4, ShapeOffset: .3}) {
		t.Fatal("wrong defaults")
	}
	set(gm["key"], `{"softEdges":false,"revealMs":0,"angleOverride":0,"combatMoveMs":0,"entityFade":false,"shapeMode":2,"nearRadius":2.1,"shapeOffset":0.5}`, 400)
	set(gm["key"], disabled, 200)
	s.mu.Lock()
	got := visionVisualSettings(ss)
	rev := ss.CampaignRevision
	snap := s.snapshotCampaign(ss, ss.Members[ss.Keys[player["key"]]]).(map[string]any)
	s.mu.Unlock()
	if got != (vision.VisionVisualSettings{PlayerConesDisabled: true, ShapeMode: 4, NearRadius: 2.1, ShapeOffset: .5}) || snap["visionVisual"] != got || snap["visionVisualRevision"] != rev {
		t.Fatal("settings not delivered to player")
	}
	data, e := readTestSnapshot(root)
	if e != nil {
		t.Fatal(e)
	}
	loaded, e := decodeCampaignFile(data)
	if e != nil {
		t.Fatal(e)
	}
	if loaded.Sessions[ss.ID].VisionVisual == nil || visionVisualSettings(loaded.Sessions[ss.ID]) != got {
		t.Fatal("explicit false values lost on restart")
	}
	encoded, _ := json.Marshal(got)
	if !bytes.Contains(encoded, []byte(`"entityFade":false`)) {
		t.Fatal("disabled flag omitted")
	}
}

func TestVisionDiscoveryFlagsExcludeRegionLoadsAndRespectToggle(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	installVisionBarriers(scene, false)
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}, out: make(chan any, 12)}
	s := &Server{peers: map[*peer]bool{p: true}}
	s.snapshotSceneForPeer(ss, p)
	installVisionBarriers(scene, true)
	if !s.refreshVisionProjection(ss, scene, p, "") {
		t.Fatal("missing reveal patch")
	}
	msg := (<-p.out).(map[string]any)
	if ids, ok := msg["revealedTokens"].([]string); !ok || !slices.Contains(ids, "t") || slices.Contains(ids, "a") {
		t.Fatal("discovery flags missing or own actor marked")
	}
	old := p.region
	p.region = &SceneRegion{Left: -10, Top: -10, Right: 10, Bottom: 10}
	s.refreshSceneProjection(ss, scene, p, "", true, true, old)
	<-p.out
	old = p.region
	p.region = &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}
	s.refreshSceneProjection(ss, scene, p, "", true, true, old)
	msg = (<-p.out).(map[string]any)
	if _, ok := msg["revealedTokens"]; ok {
		t.Fatal("camera load incorrectly marked as discovery")
	}
	installVisionBarriers(scene, false)
	s.refreshVisionProjection(ss, scene, p, "")
	<-p.out
	ss.VisionVisual = &vision.VisionVisualSettings{SoftEdges: true, RevealMS: 100, EntityFade: false}
	installVisionBarriers(scene, true)
	s.refreshVisionProjection(ss, scene, p, "")
	msg = (<-p.out).(map[string]any)
	if _, ok := msg["revealedTokens"]; ok {
		t.Fatal("disabled entity fade still marks discovery")
	}
	if msg["tokens"].(map[string]Token)["t"].ID == "" {
		t.Fatal("visual setting changed authorization")
	}
}

func TestCampaignVisionAngleOverrideInvalidatesCachedLens(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	rules, err := ParseRulesetTOML([]byte("[stat.sight_angle]\ntype='number'\ndefault=90\nvision='angle'\n"))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	ss.CharacterInstances = map[string]CharacterInstance{"hero": NewCharacterInstance("hero", nil), "other": NewCharacterInstance("other", nil)}
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}}
	first := visionForPeer(ss, scene, p, floor)
	if first.eyes[0].key.lens.angle != 90 || first.seesPoint(floor, geom.ScenePoint{X: -25, Y: 0}) {
		t.Fatal("ruleset cone not used")
	}
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 360}
	full := visionForPeer(ss, scene, p, floor)
	if full == first || full.eyes[0].key.lens.angle != 360 || !full.seesPoint(floor, geom.ScenePoint{X: -25, Y: 0}) {
		t.Fatal("campaign override did not rebuild the cone")
	}
	ss.VisionVisual.AngleOverride = 0
	restored := visionForPeer(ss, scene, p, floor)
	if restored.eyes[0].key.lens.angle != 90 || restored.seesPoint(floor, geom.ScenePoint{X: -25, Y: 0}) {
		t.Fatal("ruleset cone was not restored")
	}
}

func TestConfirmedCombatMovementProjectionMarker(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 75}
	a := scene.Tokens["a"]
	a.LookAngle = 80
	scene.Tokens[a.ID] = a
	scene.rebuildRuntime()
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}, out: make(chan any, 8)}
	s := &Server{peers: map[*peer]bool{p: true}}
	snapshot := s.snapshotSceneForPeer(ss, p)
	assertWireTokenHeading(t, snapshot, a.ID, 80)
	a.X = 10
	a.LookAngle = 270
	scene.Tokens[a.ID] = a
	scene.rebuildRuntime()
	if !s.refreshSceneProjection(ss, scene, p, a.ID, false, false, nil, true) {
		t.Fatal("missing movement projection")
	}
	msg := (<-p.out).(map[string]any)
	if msg["combatMoveToken"] != a.ID {
		t.Fatal("accepted combat marker missing")
	}
	assertWireTokenHeading(t, msg, a.ID, 270)
	a.X = 20
	a.LookAngle = 0
	scene.Tokens[a.ID] = a
	scene.rebuildRuntime()
	if !s.refreshVisionProjection(ss, scene, p, a.ID) {
		t.Fatal("missing ordinary movement projection")
	}
	msg = (<-p.out).(map[string]any)
	assertWireTokenHeading(t, msg, a.ID, 0)
	if _, ok := msg["combatMoveToken"]; ok {
		t.Fatal("ordinary update incorrectly marked")
	}
}

// Inspect the serialized payload, not the in-memory Token, because snapshots
// and vision patches pass through Token.MarshalJSON before reaching the browser.
func assertWireTokenHeading(t *testing.T, message any, id string, want float64) {
	t.Helper()
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Tokens map[string]struct {
			LookAngle *float64 `json:"lookAngle"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	angle := wire.Tokens[id].LookAngle
	if angle == nil || *angle != want {
		t.Fatalf("wire heading for %s = %v, want %v", id, angle, want)
	}
	var roundTrip struct {
		Tokens map[string]Token `json:"tokens"`
	}
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip.Tokens[id].LookAngle != want {
		t.Fatalf("decoded heading = %v, want %v", roundTrip.Tokens[id].LookAngle, want)
	}
}
