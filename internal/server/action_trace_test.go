package server

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func traceRules(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/diagnostics/spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(string(raw), `actions = ["action.darkness"]`, `actions = ["action.darkness", "action.trace_test", "action.trace_steps", "action.open_door"]`, 1) + `
[effect.trace_penalty]
application = ['action']
kind = 'modifier'
target = 'stat.strength'
formula = 'target - 3'
stack = 'repeat'

[action.trace_test]
target = 'select(character)'
spatial_category = 'shot'
roll = '1d20 + stat.strength - target.stat.strength + 10'
cost_scope = 'always'
cost = {hp = '20 - stat.strength'}

[action.trace_steps]
target = 'select(character)'
spatial_category = 'shot'
steps = [{id='target',kind='target',next='aim'}, {id='aim',kind='roll',name='Aim',formula='1d20 + stat.strength',next='damage'}, {id='damage',kind='roll',name='Damage',formula='1d20 + stat.strength',next='done'}, {id='done',kind='finish'}]

[action.open_door]
target = 'select(door)'
range = {formula='3',unit='m'}
spatial_category = 'touch'
door = 'open'
`
}

func traceFixture(t *testing.T) (*Session, *Member, *Scene) {
	t.Helper()
	ss, m, sc := spatialFixture(t)
	rs, err := ParseRulesetTOML([]byte(traceRules(t)))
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
	sc.ObstacleSettings.SpatialActions = true
	return ss, m, sc
}

func traceBarrier(sc *Scene, props board.ObstacleProperties, kind string) ActionInstanceRef {
	f := firstFloorID(sc)
	floor := sc.Floors[f]
	floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"a": {X: 20, Y: -30}, "b": {X: 20, Y: 30}}, Segments: map[string]board.ObstacleSegment{"wall": {A: "a", B: "b", Kind: kind, Overrides: props}}}
	sc.Floors[f] = floor
	return ActionInstanceRef{DoorID: "wall", FloorID: f}
}

func traceRequest(action string) ActionExecutionRequest {
	return ActionExecutionRequest{CharacterID: "hero", ActionID: action, ActorTokenID: "a", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
}

func TestActionSpatialTraceBlockAndLocalCost(t *testing.T) {
	ss, m, sc := traceFixture(t)
	before := ss.CharacterInstances["hero"]
	traceBarrier(sc, board.ObstacleProperties{Actions: &map[string]bool{"shot": true}}, "wall")
	rng := &deterministicDiceRNG{values: []int{4}, failAt: -1}
	if result, err := ExecuteRulesetAction(ss, sc.ID, m, traceRequest("trace_test"), rng); err == nil || result.Plan != nil || rng.next != 0 {
		t.Fatalf("blocked action executed: %v", err)
	}
	traceBarrier(sc, board.ObstacleProperties{ActorEffects: &[]string{"trace_penalty"}}, "window")
	result, err := ExecuteRulesetAction(ss, sc.ID, m, traceRequest("trace_test"), rng)
	if err != nil {
		t.Fatal(err)
	}
	if result.Roll.Total != 12 || len(result.Payment) != 1 || result.Payment[0].After.Integer() != 17 {
		t.Fatalf("unexpected result or payment: %+v", result)
	}
	if !reflect.DeepEqual(ss.CharacterInstances["hero"], before) {
		t.Fatal("local effect or staged payment escaped")
	}
	sc.ObstacleSettings.SpatialActions = false
	rng = &deterministicDiceRNG{values: []int{4}, failAt: -1}
	result, err = ExecuteRulesetAction(ss, sc.ID, m, traceRequest("trace_test"), rng)
	if err != nil || result.Roll.Total != 15 {
		t.Fatalf("disabled spatial constraints: %v %+v", err, result.Roll)
	}
}

func TestActionSpatialAreaAndFrozenGrants(t *testing.T) {
	ss, m, sc := traceFixture(t)
	f := firstFloorID(sc)
	area := AreaEffect{ID: "fog", FloorID: f, Center: geom.ScenePoint{X: 25, Y: 0}, RadiusMeters: 2, AreaSpatial: AreaSpatial{ActorEffects: &[]string{"trace_penalty"}}}
	sc.Areas = []AreaEffect{area}
	for _, path := range [][2]geom.ScenePoint{{{X: 0, Y: 0}, {X: 50, Y: 0}}, {{X: 25, Y: 0}, {X: 50, Y: 0}}, {{X: 0, Y: 0}, {X: 25, Y: 0}}, {{X: 25, Y: 0}, {X: 26, Y: 0}}} {
		effects, err := traceSpatialAction(ss, sc, f, path[0], path[1], actionSpatialPolicy{})
		if err != nil || len(effects.Actor) != 1 {
			t.Fatalf("intersection: %v %+v", err, effects)
		}
	}
	ss.CombatSettings.ActionRollMode = "manual"
	req := traceRequest("trace_steps")
	rng := &deterministicDiceRNG{values: []int{4, 4}, failAt: -1}
	initial, err := ExecuteRulesetAction(ss, sc.ID, m, req, rng)
	if err != nil || initial.progress == nil || initial.progress.SpatialEffects == nil || len(initial.progress.SpatialEffects.Actor) != 1 {
		t.Fatalf("start: %v", err)
	}
	sc.Areas = nil
	resumed, err := executeActionTransition(ss, sc.ID, m, req, rng, initial.progress, &actionStepRequest{})
	if err != nil || resumed.Roll == nil || resumed.Roll.Total != 12 {
		t.Fatalf("frozen effect: %v %+v", err, resumed.Roll)
	}
	fresh, err := ExecuteRulesetAction(ss, sc.ID, m, traceRequest("trace_test"), rng)
	if err != nil || fresh.Roll.Total != 15 {
		t.Fatalf("effect leaked: %v", err)
	}
	// The wall clips the east half of the propagation disk.
	traceBarrier(sc, board.ObstacleProperties{Areas: &map[string]bool{"gas": true}}, "wall")
	area.Center = geom.ScenePoint{X: 10, Y: 0}
	area.RadiusMeters = 4
	area.Category = "gas"
	sc.Areas = []AreaEffect{area}
	if areaIntersectsAction(area, sc, ss.Ruleset.obstaclePlan, geom.ScenePoint{X: 30, Y: -5}, geom.ScenePoint{X: 30, Y: 5}) {
		t.Fatal("trace crossed only the clipped-away part")
	}
}

func TestActionSpatialDoorPlanAndRollback(t *testing.T) {
	ss, m, sc := traceFixture(t)
	ref := traceBarrier(sc, board.ObstacleProperties{Actions: &map[string]bool{"default": true}}, "door")
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "open_door", ActorTokenID: "a", Target: &ref}
	out, err := ExecuteRulesetAction(ss, sc.ID, m, req, nil)
	if err != nil || out.Plan == nil || !out.Plan.doors[ref] {
		t.Fatalf("door action: %v", err)
	}
	rev := sc.Revision
	commit := actionCommit{plan: out.Plan}
	commit.applyDoors(ss)
	if d, _ := actionDoor(sc, ref); !d.Open || sc.Revision != rev+1 {
		t.Fatal("door not opened")
	}
	if _, err := traceSpatialAction(ss, sc, ref.FloorID, geom.ScenePoint{X: 0, Y: 0}, geom.ScenePoint{X: 50, Y: 0}, actionSpatialPolicy{}); err != nil {
		t.Fatal(err)
	}
	commit.rollbackDoors(ss)
	if d, _ := actionDoor(sc, ref); d.Open || sc.Revision != rev {
		t.Fatal("rollback failed")
	}
}

func TestActionSpatialPublicHints(t *testing.T) {
	ss, _, sc := traceFixture(t)
	yes := true
	ref := traceBarrier(sc, board.ObstacleProperties{PublicPreview: &yes, Actions: &map[string]bool{"shot": true}, ActorEffects: &[]string{"trace_penalty"}}, "door")
	region := &SceneRegion{Left: -100, Right: 100, Top: -100, Bottom: 100}
	hints := projectActionHints(ss, sc, ref.FloorID, region, nil, true)
	if len(hints) != 1 || !hints[0].Policy.Modified || !hints[0].Policy.Actions["shot"] {
		t.Fatalf("missing public hint: %+v", hints)
	}
	data, _ := json.Marshal(hints)
	if strings.Contains(string(data), "trace_penalty") {
		t.Fatal("effect ID leaked")
	}
	floor := sc.Floors[ref.FloorID]
	g := *floor.Obstacles
	g.Segments = map[string]board.ObstacleSegment{}
	seg := floor.Obstacles.Segments[ref.DoorID]
	seg.Hidden = true
	g.Segments[ref.DoorID] = seg
	floor.Obstacles = &g
	sc.Floors[ref.FloorID] = floor
	if len(projectActionHints(ss, sc, ref.FloorID, region, nil, true)) != 0 {
		t.Fatal("hidden door leaked")
	}
}

func TestActionTraceCapturesRollAndEffectsWithoutReroll(t *testing.T) {
	session, member := executorSession(t)
	rng := &deterministicDiceRNG{values: []int{10}, failAt: 1}
	result, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "weapon.hit", SourceID: "blade", Target: &ActionInstanceRef{CharacterID: "goblin"}}, rng)
	if err != nil {
		t.Fatal(err)
	}
	trace := result.Trace
	if trace == nil || trace.RollBase != "14" || trace.RollTotal != "15" || trace.RollFormula != "1d20 + stat.strength.bonus" || rng.next != 1 {
		t.Fatalf("incorrect actual trace: %#v, rng=%d", trace, rng.next)
	}
	if !slices.ContainsFunc(trace.Reads, func(row ActionTraceRead) bool { return row.Path == "stat.strength.bonus" && row.Value == "3" }) {
		t.Fatalf("stat dependency missing: %+v", trace.Reads)
	}
	if !slices.ContainsFunc(trace.Effects, func(effect ActionTraceEffect) bool {
		return effect.EffectID == "accurate" && effect.SourceID == "blade" && effect.Before == "14" && effect.After == "15"
	}) {
		t.Fatalf("source-specific effect missing: %+v", trace.Effects)
	}
}

func TestActionTracePrivateToGM(t *testing.T) {
	session, player := executorSession(t)
	data := &actionJournalEntry{ActionEvent: ActionEvent{SceneID: "arena", CharacterID: "hero", ActionID: "simple", Trace: &ActionTrace{RollFormula: "1d20 + hidden"}}}
	audience := audienceForAction(session, &peer{member: player, sceneID: "arena", playerDetails: true})
	projected, ok := audience.project(data)
	if ok && projected.Trace != nil {
		t.Fatalf("trace leaked to player: %v %+v", ok, projected)
	}
	gm := &Member{ID: "gm", GM: true}
	audience = audienceForAction(session, &peer{member: gm, sceneID: "arena"})
	projected, ok = audience.project(data)
	if !ok || projected.Trace == nil {
		t.Fatalf("GM trace hidden: %v %+v", ok, projected)
	}
	audience.peer.playerPreview = true
	projected, ok = audience.project(data)
	if ok && projected.Trace != nil {
		t.Fatal("GM player preview received debug data")
	}
}

func TestActionTraceVariableDiceAndShortCircuit(t *testing.T) {
	snapshot, err := ParseRulesetTOML([]byte(`
[action.test]
roll = "1d6"
var.aim = "1d100"
var.zone_roll = "1d100"
var.zone = "floor((var.zone_roll + 100000 - 31) / 100000)"
outcomes = [
  { id = "success", name = "Успех", when = "var.aim <= 80 && var.zone >= 0" },
  { id = "fail", name = "Неудача" },
]

`))
	if err != nil {
		t.Fatal(err)
	}
	rng := &deterministicDiceRNG{values: []int{9, 22}, failAt: 2}
	frame := snapshot.actionExpressionFrame("test", nil, rng)
	var steps []ActionTraceStep
	frame.observeStep = func(step ActionTraceStep) { steps = append(steps, step) }
	program := snapshot.expressions["action.test.outcomes.0.when"]
	v, err := frame.Evaluate(program)
	if err != nil || !v.flag || rng.next != 2 {
		t.Fatalf("result %v, RNG %d, error %v", v, rng.next, err)
	}
	if _, err := frame.Evaluate(program); err != nil || rng.next != 2 {
		t.Fatal("cached expression re-evaluated")
	}
	if len(steps) != 4 || steps[0].Name != "var.aim" || steps[1].Name != "var.zone_roll" || steps[2].Name != "var.zone" || steps[3].Name != "outcomes.0.when" {
		t.Fatalf("dependency order: %+v", steps)
	}
	if steps[0].Dice[0].Results[0] != 10 || steps[1].Dice[0].Results[0] != 23 || steps[2].Inputs["var.zone_roll"] != "23" || steps[3].Result != "true" {
		t.Fatalf("wrong trace values: %+v", steps)
	}
	if len(steps[3].Checks) != 2 {
		t.Fatalf("missing comparisons: %+v", steps[3])
	}
	rng = &deterministicDiceRNG{values: []int{98}, failAt: 1}
	frame = snapshot.actionExpressionFrame("test", nil, rng)
	steps = nil
	frame.observeStep = func(step ActionTraceStep) { steps = append(steps, step) }
	v, err = frame.Evaluate(program)
	if err != nil || v.flag || rng.next != 1 || len(steps) != 2 || len(steps[1].Checks) != 2 {
		t.Fatalf("short circuit: %+v, %v, %v", steps, v, err)
	}
}

func TestDirectionalActionAndEffects(t *testing.T) {
	ss, _, sc := traceFixture(t)
	blockSide, effectSide := 1, -1
	ref := traceBarrier(sc, board.ObstacleProperties{Actions: &map[string]bool{"shot": true}, ActionSide: &blockSide, ActorEffects: &[]string{"trace_penalty"}, EffectSide: &effectSide}, "wall")
	a, b := geom.ScenePoint{X: 0, Y: 0}, geom.ScenePoint{X: 40, Y: 0}
	policy := actionSpatialPolicy{category: "shot"}
	if _, err := traceSpatialAction(ss, sc, ref.FloorID, a, b, policy); err == nil {
		t.Fatal("action passed through blocking side")
	}
	got, err := traceSpatialAction(ss, sc, ref.FloorID, b, a, policy)
	if err != nil || len(got.Actor) != 1 {
		t.Fatalf("reverse action did not receive effect: %v %v", got, err)
	}
	// Reversing the stored endpoints must also reverse the local side convention.
	floor := sc.Floors[ref.FloorID]
	g := *floor.Obstacles
	s := g.Segments["wall"]
	s.A, s.B = s.B, s.A
	s.Overrides.ActionSide, s.Overrides.EffectSide = &effectSide, &blockSide
	g.Segments = map[string]board.ObstacleSegment{"wall": s}
	floor.Obstacles = &g
	sc.Floors[ref.FloorID] = floor
	if _, err := traceSpatialAction(ss, sc, ref.FloorID, a, b, policy); err == nil {
		t.Fatal("canonicalization changed blocking direction")
	}
}

func TestTargetCandidatePathEffects(t *testing.T) {
	ss, m, sc := traceFixture(t)
	// Two tokens of one character on opposite sides of a barrier, plus
	// a hidden alias. Neither candidate order nor character ID decides admission.
	for id, x := range map[string]float64{"alias": 10, "hidden": 8} {
		tok := sc.Tokens["t"]
		tok.ID, tok.X, tok.Hidden = id, x, id == "hidden"
		sc.Tokens[id] = tok
	}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	server := testServer(t, t.TempDir())
	p := dndPeer(ss, sc, m.ID, "a")
	req := &ActionExecutionRequest{ActionID: "trace_test", ActorTokenID: "a", CharacterID: "hero"}
	for _, field := range []string{"stat.strength", "target.stat.strength"} {
		const section = "[action.trace_test]"
		condition := section + `
target_when = "target.id != actor.id AND ` + field + ` == 10"`
		ss.Ruleset = r1Import(t, strings.Replace(traceRules(t), section, condition, 1))
		props := board.ObstacleProperties{}
		if field == "stat.strength" {
			props.ActorEffects = &[]string{"trace_penalty"}
		} else {
			props.TargetEffects = &[]string{"trace_penalty"}
		}
		traceBarrier(sc, props, "window")
		server.sendActionTargets(ss, p, Command{SceneID: sc.ID, Action: req})
		msg := (<-p.out).(map[string]any)
		options, _ := msg["targets"].([]actionTargetOption)
		if len(options) != 1 || options[0].TokenID != "alias" {
			t.Fatal(field, msg)
		}
	}
}
