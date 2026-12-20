package server

import (
	"reflect"
	"testing"
	"time"

	defs "planar/internal/definition"
)

func TestActionImpactNumericTarget(t *testing.T) {
	target := ActionInstanceRef{CharacterID: "victim"}
	plan := &ActionChangePlan{Changes: []ActionChange{
		{Instance: target, Field: "stat.hp.current", Before: defs.IntegerStatValue(10), After: defs.IntegerStatValue(8)},
		{Instance: target, Field: "stat.strength.base", Before: defs.IntegerStatValue(4), After: defs.IntegerStatValue(6)},
		{Instance: target, Field: "stat.unnamed.base", Before: defs.NumberStatValue(1), After: defs.NumberStatValue(1.5)},
		{Instance: target, Field: "stat.hp.current", Before: defs.IntegerStatValue(8), After: defs.IntegerStatValue(8)},
		{Instance: target, Field: "stat.flag.base", Before: defs.BooleanStatValue(false), After: defs.BooleanStatValue(true)},
		{Instance: ActionInstanceRef{CharacterID: "attacker"}, Field: "stat.hp.current", Before: defs.IntegerStatValue(10), After: defs.IntegerStatValue(8)},
	}}
	stats := map[string]defs.StatDefinition{"hp": {Name: "Здоровье"}, "strength": {Name: "Сила"}}
	want := []actionImpact{{Name: "Здоровье", Delta: "-2", Negative: true}, {Name: "Сила", Delta: "2"}, {Name: "stat.unnamed", Delta: "0.5"}}
	if got := actionImpacts(plan, &target, stats); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if got := actionImpacts(plan, &ActionInstanceRef{ElementID: "object"}, stats); len(got) != 0 {
		t.Fatal("scene object received character impact")
	}
}

func TestEffectiveImpactsModifierGainAndRemoval(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	before := ss.CharacterInstances["hero"]
	stageTimeAction(t, ss, m, "guard", "", nil, time.Now())
	after := ss.CharacterInstances["hero"]
	registry, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	gain := effectiveStatImpacts(before, after, registry)
	loss := effectiveStatImpacts(after, before, registry)
	if len(gain) != 1 || gain[0].Name != "Защита" || gain[0].Delta != "2" || len(loss) != 1 || loss[0].Delta != "-2" {
		t.Fatalf("gain %+v, loss %+v", gain, loss)
	}
}

func TestPreparedProjectileKeepsVisibleFiringPoseWithoutStatChanges(t *testing.T) {
	ss, scene, member := movementFixture(t)
	actor := scene.Tokens["a"]
	target := actor
	target.ID, target.X, target.OwnerIDs = "target", 30, nil
	scene.Tokens[target.ID] = target
	scene.rebuildRuntime()
	// The player observes from the shooter. Put the target 30 m away,
	// beyond the default 24 m view but inside the subscribed region.
	scene.MapTools.Calibration.MetersPerUnit = 1
	scene.ObstacleSettings.FieldOfView = true
	ss.Ruleset.actionPlans["shot"] = compiledAction{spatialPolicy: actionSpatialPolicy{category: "projectile"}}
	region := &SceneRegion{Left: -100, Top: -100, Right: 100, Bottom: 100}
	visible := &peer{session: ss.ID, sceneID: scene.ID, floorID: actor.FloorID, member: &Member{GM: true}, region: region, out: make(chan any, 1)}
	hidden := &peer{session: ss.ID, sceneID: scene.ID, floorID: actor.FloorID, member: member, activeTokenID: actor.ID, region: region, out: make(chan any, 1)}
	view := audienceForAction(ss, hidden)
	if !view.seesTargetToken(actor) || view.seesTargetToken(target) {
		t.Fatal("expected only the firing endpoint to be visible to the player")
	}
	s := testServer(t, t.TempDir())
	s.peers[visible], s.peers[hidden] = true, true
	defer delete(s.peers, visible)
	defer delete(s.peers, hidden)

	req := ActionExecutionRequest{ActionID: "shot", ActorTokenID: actor.ID, TargetTokenID: target.ID}
	b := effectClockBatch{ss: ss}
	b.captureActionImpact(batchImpactEvent{id: "miss", projectile: s.captureProjectile(ss, scene, req)}, nil)
	target.X = 300
	scene.Tokens[target.ID] = target
	b.publishBatchImpacts(s)

	select {
	case raw := <-visible.out:
		msg := raw.(map[string]any)
		path, ok := msg["projectile"].(*impactProjectile)
		if msg["type"] != "actionImpactBatch" || msg["executionId"] != "miss" || !ok || path.To.X != 30 {
			t.Fatalf("expected the projectile at the firing position, got %+v", msg)
		}
	default:
		t.Fatal("miss did not publish a projectile")
	}
	if len(hidden.out) != 0 {
		t.Fatal("projectile disclosed a firing position outside the viewer's FOV")
	}
}
