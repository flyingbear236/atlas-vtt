package server

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func spatialFixture(t *testing.T) (*Session, *Member, *Scene) {
	t.Helper()
	ss, m := executorSession(t)
	data, err := os.ReadFile("testdata/diagnostics/spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	sc := ss.Scenes["arena"]
	f := firstFloorID(sc)
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	sc.Tokens = map[string]Token{"a": {ID: "a", FloorID: f, X: 0, Y: 0, Size: 10, Opacity: 1, CharacterInstanceID: "hero", OwnerIDs: []string{m.ID}}, "t": {ID: "t", FloorID: f, X: 50, Y: 0, Size: 10, Opacity: 1, CharacterInstanceID: "other"}, "alias": {ID: "alias", FloorID: f, X: 51, Y: 0, Size: 10, Opacity: 1, CharacterInstanceID: "other"}}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	return ss, m, sc
}

// A movement ruleset has an internal compiled descent effect without a TOML
// definition. Opening a scene must not expose it as a manual area effect.
func TestManualAreaOptionsWithBuiltinDescent(t *testing.T) {
	snapshot, err := ParseRulesetTOML([]byte(`
[stat.movement]
default = 6000
resource = true
movement = true
[stat.hp]
default = 10
[effect.test_area]
name = "Test area"
application = ['area']
target = 'stat.hp'
formula = 'target + 1'
`))
	if err != nil {
		t.Fatal(err)
	}
	builtin := snapshot.Registry.mechanics.effects[board.StandardLedgeEffectID]
	if builtin == nil || snapshot.Registry.Effects[board.StandardLedgeEffectID] != nil {
		t.Fatal("expected compiled-only descent effect")
	}
	if _, ok := manualAreaEffectKeys(builtin); ok {
		t.Fatal("builtin descent must not be offered as a manual area")
	}
	options := manualAreaOptions(&Session{Ruleset: snapshot})
	if len(options) != 1 || options[0].ID != "test_area" || options[0].Name != "Test area" {
		t.Fatalf("unexpected manual area options: %+v", options)
	}
}

func TestSpatialPreviewMetadata(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	floor := firstFloorID(sc)
	ss.EffectArtwork = map[string]string{"burning": "image"}
	sc.Areas = []AreaEffect{{ID: "zone", FloorID: floor, EffectID: "burning", RadiusMeters: 3, RemainingMS: 18000, Visible: true}}
	p := &peer{}
	project := func() areaView {
		return trackAreaContours(p, projectAreas(ss, sc, true, floor, nil), false)[0]
	}
	if v := project(); v.Name != "Область" || len(v.Move) != 0 || p.areaArtwork["image"] {
		t.Fatal("private area disclosed effect metadata")
	}
	sc.Areas[0].PublicPreview = true
	if v := project(); len(v.Move) != 1 || v.Move[0].PrimaryTag != "effect.burning" || !p.areaArtwork["image"] {
		t.Fatal("missing public area preview")
	}
	duration := int64(12)
	sc.Areas[0].CrossingEffects = &[]board.CrossingEffect{{Event: "move", Effect: "burning", Duration: &duration, PreviewText: "На {duration} с"}}
	if v := project(); len(v.Move) != 1 || v.Move[0].Text != "На 12 с" {
		t.Fatal("entry template was not applied")
	}
	(*sc.Areas[0].CrossingEffects)[0].PreviewText = "???"
	if v := project(); v.Name != "Область" || len(v.Move) != 1 || v.Move[0].Text != "???" || v.Move[0].PrimaryTag != "effect.unknown" || p.areaArtwork["image"] {
		t.Fatal("concealed preview exposed artwork or the original tag")
	}
}

func TestSpatialRangeRejectsBeforeRoll(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "attack", SourceID: "weapon-1", ActorTokenID: "a", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
	tok := sc.Tokens["t"]
	tok.X = 301
	sc.Tokens["t"] = tok
	sc.rebuildRuntime()
	rng := &deterministicDiceRNG{values: []int{5}, failAt: 1}
	out, err := ExecuteRulesetAction(ss, sc.ID, m, req, rng)
	if err == nil || out.Plan != nil || rng.next != 0 {
		t.Fatalf("out of range was executed: %v", err)
	}
	tok.X = 300
	sc.Tokens["t"] = tok
	sc.rebuildRuntime()
	out, err = ExecuteRulesetAction(ss, sc.ID, m, req, rng)
	if err != nil || out.Plan == nil || rng.next != 1 {
		t.Fatalf("boundary failed: %v", err)
	}
	sc.MapTools.Calibration = maptools.MapCalibration{}
	if _, err = ExecuteRulesetAction(ss, sc.ID, m, req, rng); err == nil {
		t.Fatal("uncalibrated action accepted")
	}
}

func TestSpatialPersistentAreaClockAndAliases(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.RealIntervalMS = 2000
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("area creation: %v", err)
	}
	if len(result.Plan.areas) != 1 || len(result.Plan.replacements["hero"].Inventory) != 2 || len(sc.Areas) != 0 || len(ss.CharacterInstances["hero"].Inventory) != 3 {
		t.Fatal("action did not stage atomically")
	}
	start := time.Now()
	for cid, c := range result.Plan.replacements {
		ss.CharacterInstances[cid] = c
	}
	sc.Areas = result.Plan.areas
	sc.Areas[0].anchor = start
	for i := 1; i <= 9; i++ {
		b := effectClockBatch{ss: ss}
		if err := b.advanceAreasReal(start.Add(time.Duration(i*2)*time.Second), false, false); err != nil {
			t.Fatal(err)
		}
		if got := ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer(); got != int64(30-2*i) {
			t.Fatalf("duplicate or missing tick at %d: %d", i, got)
		}
	}
	if len(sc.Areas) != 0 {
		t.Fatal("zone did not expire")
	}
}

func TestSpatialModifierMembershipAndPrivacy(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "darkness", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("modifier creation: %v", err)
	}
	sc.Areas = result.Plan.areas
	for cid, c := range result.Plan.replacements {
		ss.CharacterInstances[cid] = c
		ss.trackTimedCharacter(cid, time.Now())
	}
	if len(ss.CharacterInstances["other"].TimedEffects) != 1 {
		t.Fatal("modifier missing or duplicated")
	}
	if len(projectAreas(ss, sc, true, firstFloorID(sc), nil)) != 0 || len(projectAreas(ss, sc, false, firstFloorID(sc), nil)) != 1 {
		t.Fatal("hidden area projection")
	}
	sc.Areas[0].Visible = true
	gmView := projectAreas(ss, sc, false, firstFloorID(sc), nil)
	playerView := projectAreas(ss, sc, true, firstFloorID(sc), nil)
	if len(gmView) != 1 || gmView[0].Inspection == nil || gmView[0].Inspection.Formula != "false" || gmView[0].ActionID != "darkness" {
		t.Fatal("GM inspection missing")
	}
	if len(playerView) != 1 || playerView[0].Inspection != nil || playerView[0].EffectID != "" || playerView[0].ActionID != "" {
		t.Fatal("GM-only metadata leaked")
	}
	sc.Areas[0].Visible = false
	for _, id := range []string{"t", "alias"} {
		tok := sc.Tokens[id]
		tok.X = 1000
		sc.Tokens[id] = tok
	}
	sc.rebuildRuntime()
	b := effectClockBatch{ss: ss}
	if err := b.reconcileAreaModifiers(true); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["other"].TimedEffects) != 0 {
		t.Fatal("modifier remains after exit")
	}
	b.rollback()
	if len(ss.CharacterInstances["other"].TimedEffects) != 1 {
		t.Fatal("rollback lost modifier")
	}
}

func TestSpatialRejectsRandomRange(t *testing.T) {
	data, err := os.ReadFile("testdata/diagnostics/spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseRulesetTOML([]byte(strings.Replace(string(data), `formula = "source.max_range"`, `formula = "1d20"`, 1))); err == nil {
		t.Fatal("random range accepted")
	}
}

func TestSpatialInstantAndCombatTicks(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "flashbang", SourceID: "flash-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("instant: %v", err)
	}
	effects := result.Plan.replacements["other"].TimedEffects
	if len(result.Plan.areas) != 0 || len(effects) != 1 || effects[0].AreaID != "" || effects[0].RemainingMS != 12000 {
		t.Fatal("wrong instant grants")
	}
	req.ActionID = "molotov"
	req.SourceID = "fire-1"
	result, err = ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("persistent: %v", err)
	}
	sc.Areas = result.Plan.areas
	for i := 1; i <= 3; i++ {
		b := effectClockBatch{ss: ss}
		if err := b.areaCombatTurn(sc, "other", 6000); err != nil {
			t.Fatal(err)
		}
		if got := ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer(); got != int64(30-2*i) {
			t.Fatalf("combat tick %d: %d", i, got)
		}
		b.areaCombatRound(sc, 6000)
	}
	if len(sc.Areas) != 0 {
		t.Fatal("combat zone did not expire")
	}
}

func TestSpatialImmediateWriteConsumesOnceWithoutTimedGrant(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	data, err := os.ReadFile("testdata/diagnostics/spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML([]byte(strings.Replace(string(data), "area.duration = 18", `area.mode = "instant"`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("instant apply: %v", err)
	}
	victim := result.Plan.replacements["other"]
	if victim.ResourceCurrent["hp"].Integer() != 28 || len(victim.TimedEffects) != 0 || len(result.Plan.areas) != 0 || len(result.Plan.replacements["hero"].Inventory) != 2 {
		t.Fatalf("wrong instantaneous result: %+v", victim)
	}
	if ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 30 || len(ss.CharacterInstances["hero"].Inventory) != 3 {
		t.Fatal("uncommitted action mutated session")
	}
	if len(result.Plan.areaBursts) != 1 || result.Plan.areaBursts[0].Color != "#e2a36e" {
		t.Fatal("instant area has no transient visual")
	}
	if len(result.Plan.areaWrites) != 1 {
		t.Fatal("expected exactly one area write across aliases")
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	impacts := effectiveStatImpacts(ss.CharacterInstances["other"], victim, reg)
	if len(impacts) != 1 || impacts[0].Delta != "-2" {
		t.Fatalf("wrong effective delta: %+v", impacts)
	}
}

func TestPeriodicAreaMembershipAndStartPhase(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.Ruleset.Registry.mechanics.effects["burning"].tickAtStart = true
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("area: %v", err)
	}
	sc.Areas = result.Plan.areas
	now := time.Now()
	for cid, c := range result.Plan.replacements {
		ss.CharacterInstances[cid] = c
		ss.trackTimedCharacter(cid, now)
	}
	victim := ss.CharacterInstances["other"]
	if len(victim.TimedEffects) != 1 || victim.TimedEffects[0].AreaID != sc.Areas[0].ID || victim.ResourceCurrent["hp"].Integer() != 30 {
		t.Fatal("missing area membership or premature write")
	}
	b := effectClockBatch{ss: ss}
	if err := b.advancePhase("other", now, 6000, true, false, false, true); err != nil {
		t.Fatal(err)
	}
	if err := b.areaCombatTurnPhase(sc, "other", 6000, true); err != nil {
		t.Fatal(err)
	}
	if err := b.advance("other", now, 6000, true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.areaCombatTurn(sc, "other", 6000); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 28 {
		t.Fatal("area membership ticked twice or missed start phase")
	}
	for _, tid := range []string{"t", "alias"} {
		tok := sc.Tokens[tid]
		tok.X = 1000
		sc.Tokens[tid] = tok
	}
	sc.rebuildRuntime()
	if err := b.reconcileAreaModifiers(true); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["other"].TimedEffects) != 0 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 28 {
		t.Fatal("exit must remove membership without undoing damage")
	}
}

func TestRealtimeAreaEntryBetweenMovementSamples(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	floor := firstFloorID(scene)
	setup := effectClockBatch{ss: ss}
	req := &manualAreaRequest{
		EffectID: "burning", FloorID: floor, Center: geom.ScenePoint{X: 25}, RadiusMeters: .5,
		DurationMS: -1, Color: "#e2a36e", Visible: true, TickAt: "immediate",
		SourceFields: capturedFields{"source.damage": int64(3)},
	}
	if err := setup.createManualArea(scene, req, floor, time.Now()); err != nil {
		t.Fatal(err)
	}
	old := scene.Tokens["a"]
	for _, x := range []float64{25, 45} {
		next := old
		next.X = x
		boundary, transit := ss.realtimeAreaEntries(scene, old, next)
		if boundary != (x == 25) || (len(transit) == 1) != (x == 45) {
			t.Fatalf("wrong area entry at x=%v: boundary=%v, transit=%d", x, boundary, len(transit))
		}
		batch := effectClockBatch{ss: ss}
		if err := batch.reconcileRealtimeMove(scene, old, next, boundary, transit); err != nil {
			t.Fatal(err)
		}
		instance := ss.CharacterInstances["hero"]
		if instance.ResourceCurrent["hp"].Integer() != 27 {
			t.Fatalf("entry at x=%v did not cause exactly one hit", x)
		}
		if len(effectiveStatImpacts(batch.before["hero"], instance, batch.registry)) == 0 {
			t.Fatal("entry damage has no visual impact")
		}
		if scene.Tokens[old.ID].X != old.X {
			t.Fatal("temporary position escaped the movement transaction")
		}
		batch.rollback()
	}
}

func TestRealtimeWallAndAreaKeepBothImpactsAtNetZero(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	data, err := os.ReadFile("testdata/diagnostics/spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset, err = ParseRulesetTOML(append(data, []byte(`
[effect.contact]
name = "Контакт"
application = ['area']
kind = "periodic"
apply = { path = "target.stat.hp.current", formula = "value - 3" }
`)...))
	if err != nil {
		t.Fatal(err)
	}
	from := scene.Tokens["a"]
	to := from
	to.X = 50
	floor := scene.Floors[from.FloorID]
	zero, pass := int64(0), false
	rules := []board.CrossingEffect{{Event: "move", Effect: "contact", Duration: &zero}}
	floor.Obstacles = &board.ObstacleGeometry{
		Nodes:    map[string]geom.ScenePoint{"p": {X: 10, Y: -10}, "q": {X: 10, Y: 10}},
		Segments: map[string]board.ObstacleSegment{"wall": {A: "p", B: "q", Kind: "wall", Overrides: board.ObstacleProperties{CrossingEffects: &rules, BlocksMovement: &pass}}},
	}
	scene.Floors[from.FloorID] = floor
	scene.ObstacleSettings.Collisions = true
	scene.rebuildRuntime()
	setup := effectClockBatch{ss: ss}
	req := &manualAreaRequest{EffectID: "burning", FloorID: from.FloorID, Center: geom.ScenePoint{X: 35}, RadiusMeters: .5, DurationMS: -1, Color: "#e2a36e", TickAt: "immediate", SourceFields: capturedFields{"source.damage": int64(-3)}}
	if err := setup.createManualArea(scene, req, from.FloorID, time.Now()); err != nil {
		t.Fatal(err)
	}
	b := effectClockBatch{ss: ss, realtime: &realtimeImpactPath{scene: scene, from: from, to: to, end: 1}}
	hits, err := movementCrossingsAt(ss, scene, from.FloorID, auraPoint(from), auraPoint(to), false, true)
	if err != nil || len(hits) != 1 {
		t.Fatalf("wall: %v, %v", hits, err)
	}
	if err := b.applyMovementGrants(scene, from, hits, 0, 1); err != nil {
		t.Fatal(err)
	}
	boundary, transit := ss.realtimeAreaEntries(scene, from, to)
	if err := b.reconcileRealtimeMove(scene, from, to, boundary, transit); err != nil {
		t.Fatal(err)
	}
	b.bindRealtimeImpacts(scene, to, motionStamp{Stream: 7, Index: 3})
	if len(b.impactEvents) != 2 || b.realtimeTiming.Stream != 7 || b.realtimeTiming.Index != 3 || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 30 {
		t.Fatalf("expected two impacts and zero net damage: %+v", b.impactEvents)
	}
	for i, delta := range []string{"-3", "3"} {
		e := b.impactEvents[i]
		if e.fraction == nil || math.Abs(*e.fraction-[]float64{.2, .6}[i]) > 1e-6 || len(e.changes["hero"]) != 1 || e.changes["hero"][0].Delta != delta {
			t.Fatalf("impact %d: %+v", i, e)
		}
	}
}

func TestGMManualAreaSourceAndRollback(t *testing.T) {
	ss, member, sc := spatialFixture(t)
	now := time.Now()
	b := effectClockBatch{ss: ss}
	req := &manualAreaRequest{EffectID: "burning", FloorID: firstFloorID(sc), Center: geom.ScenePoint{X: 50, Y: 0}, RadiusMeters: 4, DurationMS: -1, Color: "#e2a36e", Visible: false, SourceFields: capturedFields{"source.damage": int64(3)}}
	if err := b.createManualArea(sc, req, req.FloorID, now); err != nil {
		t.Fatal(err)
	}
	c := ss.CharacterInstances["other"]
	if len(sc.Areas) != 1 || !sc.Areas[0].Manual || len(c.TimedEffects) != 1 || c.TimedEffects[0].AreaID != sc.Areas[0].ID {
		t.Fatal("manual membership missing")
	}
	if err := validateAreas(ss); err != nil {
		t.Fatal(err)
	}
	ss.EffectArtwork = map[string]string{"burning": "burning-art"}
	view := timedEffectsForSheet(ss, member, c, b.registry, false, nil)
	if len(view) != 1 || !view[0].Area || len(view[0].NextTick) != 1 || view[0].NextTick[0].Delta != "-3" {
		t.Fatalf("wrong area feedback: %+v", view)
	}
	if view[0].DefinitionID != "effect.burning" || view[0].ID != c.TimedEffects[0].ID || view[0].ArtworkAssetID != "burning-art" || !view[0].Periodic || view[0].Formula != "value - source.damage" || len(view[0].Targets) != 1 || view[0].Targets[0] != "target.stat.hp.current" {
		t.Fatalf("incomplete area projection: %+v", view[0])
	}
	if view[0].AreaRemainingMS == nil || *view[0].AreaRemainingMS != -1 {
		t.Fatalf("indefinite area lifetime missing: %+v", view[0])
	}
	// Compare the two projected durations at a fixed instant. The sheet
	// otherwise subtracts wall time since the area was created.
	anchor := sc.Areas[0].anchor
	sc.Areas[0].anchor = time.Time{}
	sc.Areas[0].RemainingMS = 18000
	view = timedEffectsForSheet(ss, member, c, b.registry, false, nil)
	if view[0].AreaRemainingMS == nil || *view[0].AreaRemainingMS != 18000 || view[0].RemainingMS != -1 {
		t.Fatalf("area and personal duration must be independent: %+v", view[0])
	}
	sc.Areas[0].RemainingMS = 12000
	view = timedEffectsForSheet(ss, member, c, b.registry, false, nil)
	if view[0].AreaRemainingMS == nil || *view[0].AreaRemainingMS != 12000 {
		t.Fatalf("updated area lifetime missing: %+v", view[0])
	}
	// An area-only change must update the recipient's open sheet even when
	// the character itself was not changed by the clock batch.
	areaClock := effectClockBatch{ss: ss, areaBefore: map[*Scene][]AreaEffect{sc: nil}}
	server := &Server{peers: map[*peer]bool{
		&peer{session: ss.ID, characterID: "other"}:               true,
		&peer{session: ss.ID, characterID: "hero"}:                true,
		&peer{session: "different-session", characterID: "other"}: true,
	}}
	if changed := areaClock.sheetWatchChanges(server); len(changed) != 1 || changed["other"] {
		t.Fatalf("area-only refresh selected wrong recipients: %+v", changed)
	} else if _, ok := changed["other"]; !ok {
		t.Fatal("area recipient missing from refresh")
	}
	ss.EffectTimeDisabled = true
	view = timedEffectsForSheet(ss, member, c, b.registry, false, nil)
	if !view[0].AreaTimePaused {
		t.Fatal("paused area lifetime missing")
	}
	ss.EffectTimeDisabled = false
	sc.Areas[0].anchor = anchor
	sc.Areas[0].RemainingMS = -1
	phaseOverride := cloneCharacterInstance(c)
	phaseOverride.TimedEffects[0].TickAt = "turn_start"
	if start := timedEffectsForSheet(ss, member, phaseOverride, b.registry, false, nil); len(start) != 1 || !start[0].TickAtStart || start[0].Immediate {
		t.Fatalf("area phase override lost in sheet: %+v", start)
	}
	phaseOverride.TimedEffects[0].TickAt = "immediate"
	if immediate := timedEffectsForSheet(ss, member, phaseOverride, b.registry, false, nil); len(immediate) != 1 || !immediate[0].Immediate || immediate[0].TickIntervalMS != 0 || len(immediate[0].NextTick) != 0 {
		t.Fatalf("immediate area has a scheduled tick in sheet: %+v", immediate)
	}
	if sheetArtworkVisibleTo(ss, member, "burning-art") {
		t.Fatal("artwork of inaccessible recipient leaked")
	}
	token := sc.Tokens["t"]
	token.OwnerIDs = []string{member.ID}
	sc.Tokens["t"] = token
	if !sheetArtworkVisibleTo(ss, member, "burning-art") {
		t.Fatal("recipient owner cannot access timed artwork")
	}
	if err := b.areaCombatTurn(sc, "other", 6000); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 27 {
		t.Fatal("manual source value ignored")
	}
	b.rollback()
	if len(sc.Areas) != 0 || len(ss.CharacterInstances["other"].TimedEffects) != 0 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 30 {
		t.Fatal("manual rollback incomplete")
	}
	req.SourceFields = nil
	if err := b.createManualArea(sc, req, req.FloorID, now); err == nil {
		t.Fatal("missing source accepted")
	}
}

func TestStartPhaseOnInitiativeTransition(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.Ruleset.Registry.mechanics.effects["burning"].tickAtStart = true
	sc.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "a", Score: 20}, {TokenID: "t", Score: 10}, {TokenID: "alias", Score: 5}}, RoundSeconds: 6}
	now := time.Now()
	turn := func(op string) {
		t.Helper()
		b := effectClockBatch{ss: ss}
		v, err := b.initiative(sc, &maptools.InitiativeCommand{Operation: op}, now)
		if err != nil {
			t.Fatal(err)
		}
		sc.Initiative = v
	}
	turn("start")
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || result.Plan == nil {
		t.Fatalf("area: %v", err)
	}
	sc.Areas = result.Plan.areas
	for cid, c := range result.Plan.replacements {
		ss.CharacterInstances[cid] = c
		ss.trackTimedCharacter(cid, now)
	}
	ss.areaModifiersDirty = true
	turn("next")
	if sc.Initiative.Active != "t" || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 28 {
		t.Fatal("damage must occur at start of victim turn")
	}
	turn("next")
	if sc.Initiative.Active != "alias" || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 28 {
		t.Fatal("duplicate tick on alias or at turn end")
	}
}

func TestImmediatePersistentAreaEntryAndRetention(t *testing.T) {
	for _, immediate := range []bool{false, true} {
		ss, m, sc := spatialFixture(t)
		raw, err := os.ReadFile("testdata/diagnostics/spatial.toml")
		if err != nil {
			t.Fatal(err)
		}
		phase := "turn_end"
		if immediate {
			phase = "immediate"
		}
		src := strings.Replace(string(raw), "area.duration = 18", "area.duration = 18\narea.retain_on_exit = true\narea.tick_at = \""+phase+"\"", 1)
		rs, err := ParseRulesetTOML([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		ss.Ruleset = rs
		req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
		out, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
		if err != nil || out.Plan == nil {
			t.Fatalf("area: %v", err)
		}
		now := time.Now()
		sc.Areas = out.Plan.areas
		sc.Areas[0].anchor = now
		for cid, c := range out.Plan.replacements {
			ss.CharacterInstances[cid] = c
			ss.trackTimedCharacter(cid, now)
		}
		wantHP := int64(30)
		if immediate {
			wantHP = 28
		}
		if ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != wantHP {
			t.Fatal("incorrect spawn tick")
		}
		move := func(x float64, at time.Time) {
			t.Helper()
			for _, tid := range []string{"t", "alias"} {
				tok := sc.Tokens[tid]
				tok.X = x
				sc.Tokens[tid] = tok
			}
			sc.rebuildRuntime()
			b := effectClockBatch{ss: ss, clockTime: at}
			if err := b.reconcileAreaModifiers(true); err != nil {
				t.Fatal(err)
			}
			for cid := range b.changed {
				ss.trackTimedCharacter(cid, at)
			}
		}
		move(1000, now.Add(2*time.Second))
		c := ss.CharacterInstances["other"]
		if immediate {
			if len(c.TimedEffects) != 0 {
				t.Fatal("immediate damage left a personal timer")
			}
		} else if len(c.TimedEffects) != 1 || c.TimedEffects[0].AreaID != "" || c.TimedEffects[0].OriginAreaID != sc.Areas[0].ID || c.TimedEffects[0].RemainingMS != 16000 {
			t.Fatal("retained effect lost its remaining lifetime or ownership")
		}
		move(50, now.Add(3*time.Second))
		c = ss.CharacterInstances["other"]
		if immediate {
			wantHP -= 2
		}
		if len(c.TimedEffects) != 1 || c.TimedEffects[0].AreaID != sc.Areas[0].ID || c.ResourceCurrent["hp"].Integer() != wantHP {
			t.Fatal("re-entry duplicated a grant or missed immediate tick")
		}
		move(51, now.Add(4*time.Second))
		if ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != wantHP {
			t.Fatal("movement within area ticked again")
		}
	}
}

func TestAreaExplicitIntervalInCombat(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.Ruleset.Registry.mechanics.effects["burning"].tickIntervalMS = 5000
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 50, Y: 0}}}
	out, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || out.Plan == nil {
		t.Fatalf("area: %v", err)
	}
	sc.Areas = out.Plan.areas
	sc.Areas[0].RemainingMS = 90000
	for _, want := range []int64{6, -6} {
		b := effectClockBatch{ss: ss}
		if err := b.areaCombatTurn(sc, "other", 60000); err != nil {
			t.Fatal(err)
		}
		if got := ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer(); got != want {
			t.Fatalf("hp=%d want=%d", got, want)
		}
		b.areaCombatRound(sc, 60000)
	}
	if len(sc.Areas) != 0 {
		t.Fatal("area survived its lifetime")
	}
}
