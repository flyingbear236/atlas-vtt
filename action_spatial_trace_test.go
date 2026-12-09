package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func traceFixture(t *testing.T) (*Session, *Member, *Scene) {
	t.Helper()
	ss, m, sc := spatialFixture(t)
	raw, err := os.ReadFile("examples/definitions/ruleset-v05-spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), `actions = ["action.darkness"]`, `actions = ["action.darkness", "action.trace_test", "action.trace_steps", "action.open_door"]`, 1) + `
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
	rs, err := ParseRulesetTOML([]byte(text))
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
func traceBarrier(sc *Scene, props ObstacleProperties, kind string) ActionInstanceRef {
	f := firstFloorID(sc)
	floor := sc.Floors[f]
	floor.Obstacles = &ObstacleGeometry{Nodes: map[string]ScenePoint{"a": {20, -30}, "b": {20, 30}}, Segments: map[string]ObstacleSegment{"wall": {A: "a", B: "b", Kind: kind, Overrides: props}}}
	sc.Floors[f] = floor
	return ActionInstanceRef{DoorID: "wall", FloorID: f}
}
func traceRequest(action string) ActionExecutionRequest {
	return ActionExecutionRequest{CharacterID: "hero", ActionID: action, ActorTokenID: "a", TargetTokenID: "t", Target: &ActionInstanceRef{CharacterID: "other"}}
}
func TestActionSpatialTraceBlockAndLocalCost(t *testing.T) {
	ss, m, sc := traceFixture(t)
	before := ss.CharacterInstances["hero"]
	traceBarrier(sc, ObstacleProperties{Actions: &map[string]bool{"shot": true}}, "wall")
	rng := &deterministicDiceRNG{values: []int{4}, failAt: -1}
	if result, err := ExecuteRulesetAction(ss, sc.ID, m, traceRequest("trace_test"), rng); err == nil || result.Plan != nil || rng.next != 0 {
		t.Fatalf("blocked action executed: %v", err)
	}
	traceBarrier(sc, ObstacleProperties{ActorEffects: &[]string{"trace_penalty"}}, "window")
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
	area := AreaEffect{ID: "fog", FloorID: f, Center: ScenePoint{25, 0}, RadiusMeters: 2, AreaSpatial: AreaSpatial{ActorEffects: &[]string{"trace_penalty"}}}
	sc.Areas = []AreaEffect{area}
	for _, path := range [][2]ScenePoint{{{0, 0}, {50, 0}}, {{25, 0}, {50, 0}}, {{0, 0}, {25, 0}}, {{25, 0}, {26, 0}}} {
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
	traceBarrier(sc, ObstacleProperties{Areas: &map[string]bool{"gas": true}}, "wall")
	area.Center = ScenePoint{10, 0}
	area.RadiusMeters = 4
	area.Category = "gas"
	sc.Areas = []AreaEffect{area}
	if areaIntersectsAction(area, sc, ss.Ruleset.obstaclePlan, ScenePoint{30, -5}, ScenePoint{30, 5}) {
		t.Fatal("trace crossed only the clipped-away part")
	}
}
func TestActionSpatialDoorPlanAndRollback(t *testing.T) {
	ss, m, sc := traceFixture(t)
	ref := traceBarrier(sc, ObstacleProperties{Actions: &map[string]bool{"default": true}}, "door")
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
	if _, err := traceSpatialAction(ss, sc, ref.FloorID, ScenePoint{0, 0}, ScenePoint{50, 0}, actionSpatialPolicy{}); err != nil {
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
	ref := traceBarrier(sc, ObstacleProperties{PublicPreview: &yes, Actions: &map[string]bool{"shot": true}, ActorEffects: &[]string{"trace_penalty"}}, "door")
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
	g.Segments = map[string]ObstacleSegment{}
	seg := floor.Obstacles.Segments[ref.DoorID]
	seg.Hidden = true
	g.Segments[ref.DoorID] = seg
	floor.Obstacles = &g
	sc.Floors[ref.FloorID] = floor
	if len(projectActionHints(ss, sc, ref.FloorID, region, nil, true)) != 0 {
		t.Fatal("hidden door leaked")
	}
}
