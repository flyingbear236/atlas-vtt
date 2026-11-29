package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func spatialFixture(t *testing.T) (*Session, *Member, *Scene) {
	t.Helper()
	ss, m := executorSession(t)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-spatial.toml")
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
	sc.MapTools.Calibration = MapCalibration{MetersPerUnit: .1, CellSize: 10}
	sc.Tokens = map[string]Token{"a": {ID: "a", FloorID: f, X: 0, Y: 0, Size: 10, Opacity: 1, CharacterInstanceID: "hero", OwnerIDs: []string{m.ID}}, "t": {ID: "t", FloorID: f, X: 50, Y: 0, Size: 10, Opacity: 1, CharacterInstanceID: "other"}, "alias": {ID: "alias", FloorID: f, X: 51, Y: 0, Size: 10, Opacity: 1, CharacterInstanceID: "other"}}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	return ss, m, sc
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
	sc.MapTools.Calibration = MapCalibration{}
	if _, err = ExecuteRulesetAction(ss, sc.ID, m, req, rng); err == nil {
		t.Fatal("uncalibrated action accepted")
	}
}

func TestSpatialPersistentAreaClockAndAliases(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.RealIntervalMS = 2000
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "molotov", SourceID: "fire-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: ScenePoint{50, 0}}}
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
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "darkness", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: ScenePoint{50, 0}}}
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
	if len(projectAreas(sc, true, firstFloorID(sc), nil)) != 0 || len(projectAreas(sc, false, firstFloorID(sc), nil)) != 1 {
		t.Fatal("hidden area projection")
	}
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
	data, err := os.ReadFile("examples/definitions/ruleset-v05-spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseRulesetTOML([]byte(strings.Replace(string(data), `formula = "source.max_range"`, `formula = "1d20"`, 1))); err == nil {
		t.Fatal("random range accepted")
	}
}

func TestSpatialInstantAndCombatTicks(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "flashbang", SourceID: "flash-1", ActorTokenID: "a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: ScenePoint{50, 0}}}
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
