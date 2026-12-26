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
	aim := &ActionMapPoint{FloorID: target.FloorID, ScenePoint: auraPoint(target)}
	outcomes := []ActionOutcome{{ID: "wide", Animation: "miss"}}
	b := effectClockBatch{ss: ss}
	b.captureActionImpact(batchImpactEvent{id: "miss", attack: s.captureAttack(ss, scene, req, aim, outcomes, time.Now())}, nil)
	target.X = 300
	scene.Tokens[target.ID] = target
	b.publishBatchImpacts(s)

	select {
	case raw := <-visible.out:
		msg := raw.(map[string]any)
		path, ok := msg["projectile"].(*impactProjectile)
		if msg["type"] != "actionImpactBatch" || msg["executionId"] != "miss" || !ok || path.To.X != 30 ||
			!path.Miss || path.ActorTokenID != actor.ID || path.TargetTokenID != target.ID || path.TargetRadius != target.Size/2 {
			t.Fatalf("expected the projectile at the firing position, got %+v", msg)
		}
	default:
		t.Fatal("miss did not publish a projectile")
	}
	if len(hidden.out) != 0 {
		t.Fatal("projectile disclosed a firing position outside the viewer's FOV")
	}
	req.TargetTokenID, req.Point = "", aim
	shot := s.captureAttack(ss, scene, req, aim, nil, time.Now())
	if shot == nil || !shot.peers[visible] || shot.peers[hidden] || shot.projectile.Miss || shot.projectile.To.X != 30 {
		t.Fatal("shot at a map point ignored the selected location or its visibility")
	}
}

func TestAttackFailureOnlyUsesOutcomeAnimation(t *testing.T) {
	ss, scene, _ := movementFixture(t)
	actor := scene.Tokens["a"]
	s := testServer(t, t.TempDir())
	viewer := &peer{session: ss.ID, sceneID: scene.ID, floorID: actor.FloorID, member: &Member{GM: true},
		region: &SceneRegion{Left: -100, Top: -100, Right: 100, Bottom: 100}, out: make(chan any, 4)}
	s.peers[viewer] = true
	defer delete(s.peers, viewer)
	req := ActionExecutionRequest{ActionID: "swing", CharacterID: actor.CharacterInstanceID}
	if attack := s.captureAttack(ss, scene, req, nil, []ActionOutcome{{ID: "miss", Name: "Промах"}}, time.Now()); attack != nil {
		t.Fatal("an arbitrary outcome ID triggered the animation")
	}
	outcomes := []ActionOutcome{{ID: "parried", Animation: "miss"}}
	entry := actionJournalEntry{ActionEvent: ActionEvent{ExecutionID: "swing", SceneID: scene.ID, Outcomes: outcomes}}
	s.publishAction(ss, &actionCommit{entry: entry, attack: s.captureAttack(ss, scene, req, nil, outcomes, time.Now())})
	for _, kind := range []string{"actionStageEvent", "actionImpactBatch", "actionPresentationReady"} {
		select {
		case raw := <-viewer.out:
			msg := raw.(map[string]any)
			if msg["type"] != kind {
				t.Fatalf("want %s, got %+v", kind, msg)
			}
			if kind == "actionImpactBatch" {
				failure, ok := msg["failedAttack"].(*impactFailure)
				if !ok || failure.ActorTokenID != actor.ID || failure.FloorID != actor.FloorID || msg["projectile"] != nil || msg["hasMessage"] != true {
					t.Fatalf("wrong failure without stat changes: %+v", msg)
				}
			}
		default:
			t.Fatalf("missing %s", kind)
		}
	}
}
