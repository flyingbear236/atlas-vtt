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
