package server

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/maptools"
)

func testAura(t *testing.T, b *effectClockBatch, scene *Scene, anchor string, radius float64, rule auraRule) string {
	t.Helper()
	req := &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: firstFloorID(scene), RadiusMeters: radius, DurationMS: -1, Color: "#e2a36e", Visible: true, AnchorTokenID: anchor, Aura: &rule}
	if rule.Trigger == "inside" && !rule.periodicInside() {
		req.EffectID = "blind"
		req.SourceFields = nil
	}
	if err := b.createManualArea(scene, req, req.FloorID, b.clockTime); err != nil {
		t.Fatal(err)
	}
	return scene.Areas[len(scene.Areas)-1].ID
}

func TestAuraRelativeMotionAndBoundary(t *testing.T) {
	path := func(x, y, end float64) auraPath { return auraPath{Token{X: x, Y: y}, Token{X: end, Y: y}} }
	check := func(src, dst auraPath, inside bool, fractions ...float64) {
		t.Helper()
		events := auraCrossings(nil, "aura", 10, auraBarriers{}, src, []auraPath{dst}, inside, "test")
		if len(events) != len(fractions) {
			t.Fatalf("got %+v, want %v", events, fractions)
		}
		for i, e := range events {
			if e.Enter == inside || math.Abs(e.Fraction-fractions[i]) > 1e-10 || e.Source.X != src.at(e.Fraction).X || e.Target.X != dst.at(e.Fraction).X || e.Reason != "test" {
				t.Fatalf("bad event %+v", e)
			}
			inside = e.Enter
		}
	}
	fixed := path(0, 0, 0)
	check(path(-50, 0, 50), path(50, 0, -50), false, .45, .55)
	check(fixed, path(-50, 10, 50), false)
	check(fixed, path(-50, 0, -10), false, 1)
	check(fixed, path(-10, 0, -10), true)
	check(fixed, path(-10, 0, -10), false)
	check(fixed, path(-10, 0, -20), true, 0)
	check(fixed, path(-10, 0, 20), true, 2.0/3)
	check(fixed, path(0, 0, 0), false, 0)
}

func TestAuraMovementStopsAtFirstBlockingContact(t *testing.T) {
	for _, block := range []bool{false, true} {
		ss, _, scene := spatialFixture(t)
		now := time.Unix(1000, 0)
		setup := &effectClockBatch{ss: ss, clockTime: now}
		testAura(t, setup, scene, "t", 1, auraRule{Trigger: "enter"})
		testAura(t, setup, scene, "t", 1, auraRule{Trigger: "exit"})
		floor := firstFloorID(scene)
		req := &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: floor, RadiusMeters: .5, DurationMS: -1, Color: "#e2a36e", TickAt: "immediate"}
		req.Center.X = 80
		if err := setup.createManualArea(scene, req, floor, now); err != nil {
			t.Fatal(err)
		}
		if block {
			ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{ID: "stop", StatID: "hp", Operator: "<=", Value: tokenStateTestValue(defs.IntegerStatValue(27)), Label: "Стоп", Color: "#ffff00", Block: true}}}
		}
		path := auraPath{scene.Tokens["a"], scene.Tokens["a"]}
		path.To.X = 100
		for i := 0; i < 2; i++ {
			if events := ss.auraEvents(scene, &path, "move"); len(events) != 4 || events[0].Target.X != 40 || events[3].Target.X != 60 || len(scene.Areas[0].Aura.Contacts) != 0 {
				t.Fatalf("impure or wrong preview: %v", events)
			}
		}
		b := &effectClockBatch{ss: ss, clockTime: now}
		got, stopped, err := b.applyAuraMove(scene, path, ss.auraEvents(scene, &path, "move"), false)
		if err != nil {
			t.Fatal(err)
		}
		wantX, wantHP := 100.0, int64(21)
		if block {
			wantX, wantHP = 40, 27
		}
		if got.X != wantX || stopped != block || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != wantHP || scene.Areas[0].Aura.Contacts["hero"].Inside != block {
			t.Fatalf("block=%v, got %v, %v, %v", block, got, stopped, ss.CharacterInstances["hero"].ResourceCurrent)
		}
		b.rollback()
		if len(scene.Areas[0].Aura.Contacts) > 0 || scene.Tokens["a"].X != 0 {
			t.Fatal("draft leaked on rollback")
		}
	}
}

func TestAuraMovingSourceRepeatAndReload(t *testing.T) {
	for _, repeat := range []string{"once", "interval", "each"} {
		ss, _, sc := spatialFixture(t)
		now := time.Unix(1000, 0)
		b := &effectClockBatch{ss: ss, clockTime: now}
		rule := auraRule{Trigger: "enter", Repeat: repeat}
		if repeat == "interval" {
			rule.IntervalMS = 1000
		}
		testAura(t, b, sc, "t", 1, rule)
		path := auraPath{sc.Tokens["t"], sc.Tokens["t"]}
		path.To.LookAngle = 90
		if len(ss.auraEvents(sc, &path, "look")) != 0 {
			t.Fatal("heading moved the aura")
		}
		path.To.X = -50
		for i, delay := range []int{0, 999, 1000} {
			b = &effectClockBatch{ss: ss, clockTime: now.Add(time.Duration(delay) * time.Millisecond)}
			events := ss.auraEvents(sc, &path, "move")
			if len(events) != 2 || events[0].Target.ID != "a" || math.Abs(events[0].Source.X) != 10 || !events[0].Enter || events[1].Enter {
				t.Fatalf("unexpected contacts %+v", events)
			}
			for _, e := range events {
				for attempt := 0; attempt < 2; attempt++ {
					if accepted, err := b.applyAuraEvent(sc, e); err != nil || accepted != (attempt == 0) {
						t.Fatalf("duplicate handling: %v, %v", accepted, err)
					}
				}
			}
			sc.Tokens["t"] = path.To
			sc.rebuildRuntime()
			path.From, path.To = path.To, path.From
			if i == 0 {
				data, err := json.Marshal(sc.Areas)
				if err != nil {
					t.Fatal(err)
				}
				sc.Areas = nil
				if err = json.Unmarshal(data, &sc.Areas); err != nil {
					t.Fatal(err)
				}
				ss.rebuildTimedRecipients(now)
				if err = validateAreas(ss); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.reconcileAreaModifiers(true); err != nil {
				t.Fatal(err)
			}
			hits := int64(1)
			if repeat == "each" {
				hits = int64(i + 1)
			} else if repeat == "interval" && delay >= 1000 {
				hits = 2
			}
			if hp := ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer(); hp != 30-3*hits {
				t.Fatalf("%s at %d: hp=%d", repeat, delay, hp)
			}
		}
	}
}

func TestAuraDoorOverlapAndSourceDeletion(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	installVisionBarriers(sc, false)
	b := &effectClockBatch{ss: ss, clockTime: time.Unix(1000, 0)}
	testAura(t, b, sc, "t", 6, auraRule{Trigger: "inside"})
	other := testAura(t, b, sc, "alias", 6, auraRule{Trigger: "inside"})
	sc.Areas[1].IgnoreObstacles = true
	check := func(n int) {
		t.Helper()
		if err := b.reconcileAreaModifiers(true); err != nil {
			t.Fatal(err)
		}
		if got := ss.CharacterInstances["hero"].TimedEffects; len(got) != n || n == 1 && got[0].AreaID != other {
			t.Fatalf("expected %d independent grants, got %+v", n, got)
		}
	}
	check(1)
	installVisionBarriers(sc, true)
	check(2)
	check(2)
	delete(sc.Tokens, "t")
	sc.rebuildRuntime()
	check(1)
	if len(sc.Areas) != 1 || sc.Areas[0].ID != other {
		t.Fatal("lost unrelated source")
	}
	sc.Areas[0].Aura.Disabled = true
	check(0)
}

func TestAuraTeleportRadiusAndIndependentImmunity(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	b := &effectClockBatch{ss: ss, clockTime: time.Unix(1000, 0)}
	for _, id := range []string{"t", "alias"} {
		testAura(t, b, sc, id, 1, auraRule{Trigger: "enter", Repeat: "once"})
	}
	hero := sc.Tokens["a"]
	hero.X = 100
	if err := b.reconcileTokenPose(sc, hero, true); err != nil {
		t.Fatal(err)
	}
	if len(b.changed) > 0 {
		t.Fatal("teleport hit a circle in transit")
	}
	for i := range sc.Areas {
		sc.Areas[i].RadiusMeters = 6
	}
	for i := 0; i < 2; i++ {
		if err := b.reconcileAreaModifiers(true); err != nil {
			t.Fatal(err)
		}
		if got := ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer(); got != 24 {
			t.Fatalf("per-source immunity: hp=%d", got)
		}
		if err := b.reconcileTokenPose(sc, Token{ID: "a", CharacterInstanceID: "hero", FloorID: "elsewhere", OwnerIDs: hero.OwnerIDs}, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAuraEditorRoundTrip(t *testing.T) {
	ss, _, _ := spatialFixture(t)
	trigger, repeat, interval := `"enter"`, `"interval"`, "1500"
	next, err := compileMechanicEdits(ss.Ruleset, []mechanicDefinitionEdit{{
		Kind: "effect", ID: "burning",
		Fields: []mechanicFieldEdit{
			{Path: []string{"area_defaults", "aura", "trigger"}, Value: &trigger},
			{Path: []string{"area_defaults", "aura", "repeat"}, Value: &repeat},
			{Path: []string{"area_defaults", "aura", "interval_ms"}, Value: &interval},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := readManualAreaDefaults(next.Registry.Effects["burning"].Values())
	if err != nil || opts.Aura == nil || opts.Aura.Trigger != "enter" || opts.Aura.IntervalMS != 1500 {
		t.Fatalf("reopened defaults %+v, %v", opts, err)
	}
	_, err = compileMechanicEdits(next, []mechanicDefinitionEdit{{Kind: "effect", ID: "burning", Fields: []mechanicFieldEdit{{Path: []string{"area_defaults", "aura", "interval_ms"}}}}})
	if err == nil {
		t.Fatal("missing interval accepted")
	}
}

func TestAuraRolesStaticAreasAndProjection(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.Members["gm"] = &Member{ID: "gm", GM: true}
	ghost := sc.Tokens["t"]
	ghost.OwnerIDs = []string{"gm"}
	sc.Tokens["t"] = ghost
	other := ghost
	other.ID, other.CharacterInstanceID = "another", "third"
	rule := &auraBinding{auraRule: auraRule{Trigger: "inside"}}
	if ss.auraTarget(rule, ghost, ghost) || ss.auraTarget(rule, ghost, other) || !ss.auraTarget(rule, ghost, sc.Tokens["a"]) {
		t.Fatal("GM control changed NPC targeting")
	}
	other.OwnerIDs = []string{m.ID}
	if !ss.auraTarget(rule, sc.Tokens["a"], other) || !ss.auraTarget(rule, other, ghost) {
		t.Fatal("player target filter")
	}
	rule.IncludeSelf = true
	if !ss.auraTarget(rule, ghost, ghost) {
		t.Fatal("explicit self target excluded")
	}
	now := time.Unix(1000, 0)
	b := &effectClockBatch{ss: ss, clockTime: now}
	testAura(t, b, sc, "t", 1, auraRule{Trigger: "inside"})
	floor := firstFloorID(sc)
	if v := projectAreas(ss, sc, true, floor, nil); len(v) != 1 || v[0].AnchorTokenID != "t" || v[0].Aura != nil || v[0].Center.X != 50 {
		t.Fatalf("bad public projection %+v", v)
	}
	ghost.Hidden = true
	sc.Tokens["t"] = ghost
	if len(projectAreas(ss, sc, true, floor, nil)) != 0 || len(projectAreas(ss, sc, false, floor, nil)) != 1 {
		t.Fatal("hidden source disclosed to player or missing for GM")
	}
	req := &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: floor, Center: auraPoint(ghost), RadiusMeters: 1, DurationMS: -1, Color: "#e2a36e", TickAt: "immediate"}
	if err := b.createManualArea(sc, req, floor, now); err != nil {
		t.Fatal(err)
	}
	if got := ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer(); got != 27 {
		t.Fatalf("static area ignored NPC or repeated on alias: %d", got)
	}
}

func TestAuraRejectPermanentReset(t *testing.T) {
	for _, stat := range []string{"strength", "speed", "permanent", "unused"} {
		read := stat
		if stat == "unused" {
			read = "strength"
		}
		src := `
[stat.strength]
default=10
[stat.speed]
default=30
[stat.permanent]
default=0
[stat.unused]
default=0
allow_aura_reset=true
[action.check]
call_only=true
target="self"
roll="1d20 + stat.` + read + `"
apply={path="actor.stat.` + stat + `.base", formula="0"}
[action.cast]
target="self"
area.shape="circle"
area.radius={formula="6",unit="m"}
area.duration=-1
area.aura={trigger="enter",action="action.check"}
`
		if _, err := ParseRulesetTOML([]byte(src)); err == nil || !strings.Contains(err.Error(), "Действие ауры check") {
			t.Errorf("%s: expected unsafe aura write rejection, got %v", stat, err)
		}
	}
	for _, fields := range []string{"default=10", "default=0\nresource=true", "default=false", "default={formula='0'}"} {
		if _, err := ParseRulesetTOML([]byte("[stat.test]\nallow_aura_reset=true\n" + fields)); err == nil || !strings.Contains(err.Error(), "allow_aura_reset") {
			t.Errorf("unsafe reset opt-in %s: %v", fields, err)
		}
	}
}

func TestAuraRulesetAutomaticAction(t *testing.T) {
	const raw = `
[stat.hp]
default = 30
resource = true
[action.check]
name = "Проверка"
target = "self"
call_only = true
roll = "1d20"
apply = { path = "target.stat.hp.current", formula = "value - 1" }
[action.cast]
name = "Аура"
target = "self"
area.shape = "circle"
area.radius = { formula = "6", unit = "m" }
area.duration = -1
area.aura = { trigger = "enter", action = "action.check" }
[character.hero]
name = "Герой"
actions = ["action.cast"]
[character.other]
name = "Цель"
stat.hp.current = 30
`
	ss, m, sc := spatialFixture(t)
	if _, err := ParseRulesetTOML([]byte(strings.Replace(raw, "call_only = true", "call_only = false", 1))); err == nil {
		t.Fatal("accepted unrestricted action")
	}
	rs, err := ParseRulesetTOML([]byte(raw))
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
	ss.Members["gm"] = &Member{ID: "gm", GM: true}
	result, err := ExecuteRulesetAction(ss, sc.ID, m, ActionExecutionRequest{ActionID: "cast", CharacterID: "hero", ActorTokenID: "a"}, dice.CryptoDiceRNG{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Plan == nil || len(result.Plan.areas) != 1 || len(result.Plan.replacements) != 0 {
		t.Fatal("creation preview ran a check")
	}
	commit := actionCommit{plan: result.Plan}
	commit.apply(ss)
	if err := commit.reconcileAreas(ss); err != nil {
		t.Fatal(err)
	}
	if got := ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer(); got != 29 {
		t.Fatalf("expected a single check across aliases, hp=%d", got)
	}
}

func TestAuraOwnershipOverridesMonsterKind(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.Members["gm"] = &Member{ID: "gm", GM: true}
	c := ss.CharacterInstances["other"]
	c.PresetID = "monster-test"
	ss.CharacterInstances[c.ID] = c
	if ss.Ruleset.Registry.Presets == nil {
		ss.Ruleset.Registry.Presets = map[string]CharacterPresetDefinition{}
	}
	ss.Ruleset.Registry.Presets["monster-test"] = CharacterPresetDefinition{Kind: "monster"}
	npc, player := sc.Tokens["t"], sc.Tokens["a"]
	rule := &auraBinding{auraRule: auraRule{Targets: "all"}}
	if ss.effectiveTokenKind(npc) != "monster" || !ss.auraTarget(rule, npc, player) || !ss.auraTarget(rule, player, npc) {
		t.Fatal("unowned monster / player")
	}
	other := sc.Tokens["alias"]
	other.CharacterInstanceID = "third"
	if ss.auraTarget(rule, npc, other) || !ss.auraTarget(rule, npc, other, true) {
		t.Fatal("NPC vs NPC mode filter")
	}
	npc.OwnerIDs = []string{"gm", m.ID}
	if ss.effectiveTokenKind(npc) != "character" || !ss.auraTarget(rule, npc, player) {
		t.Fatal("player-owned monster")
	}
	rule.Targets = "opposite"
	if ss.auraTarget(rule, npc, player) {
		t.Fatal("explicit opposite filter ignored")
	}
	npc.OwnerIDs = []string{"gm"}
	if ss.effectiveTokenKind(npc) != "monster" {
		t.Fatal("monster kind not restored")
	}
	npc.OwnerIDs = []string{m.ID}
	m.Revoked = true
	if ss.effectiveTokenKind(npc) != "monster" {
		t.Fatal("revoked player still owns role")
	}
}

func TestAuraInsideIntervalStationaryAndReentry(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	now := time.Unix(1000, 0)
	ss.CharacterInstances["hero"] = WithResourceCurrent(ss.CharacterInstances["hero"], "hp", defs.IntegerStatValue(30))
	setup := &effectClockBatch{ss: ss, clockTime: now}
	id := testAura(t, setup, sc, "t", 6, auraRule{Trigger: "inside", Targets: "all", IntervalMS: 2000})
	hp := func() int64 { return ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() }
	advance := func(ms int64, want int64) {
		t.Helper()
		b := &effectClockBatch{ss: ss, clockTime: now.Add(time.Duration(ms) * time.Millisecond)}
		if err := b.advanceAreasReal(b.clockTime, false, false); err != nil {
			t.Fatal(err)
		}
		if hp() != want {
			t.Fatalf("at %d: hp=%d want %d", ms, hp(), want)
		}
	}
	advance(1999, 30)
	advance(2000, 27)
	advance(4000, 24)
	event := auraEvent{AreaID: id, Source: sc.Tokens["t"], Target: sc.Tokens["a"], Reason: "move"}
	b := &effectClockBatch{ss: ss, clockTime: now.Add(4500 * time.Millisecond)}
	if _, err := b.applyAuraEvent(sc, event); err != nil {
		t.Fatal(err)
	}
	advance(6000, 24)
	event.Enter = true
	b = &effectClockBatch{ss: ss, clockTime: now.Add(6500 * time.Millisecond)}
	if _, err := b.applyAuraEvent(sc, event); err != nil {
		t.Fatal(err)
	}
	advance(8499, 24)
	advance(8500, 21)
	// Round progression uses the same deadline, without legacy phase ticks.
	ss.CombatSceneID = sc.ID
	b = &effectClockBatch{ss: ss, clockTime: now.Add(8500 * time.Millisecond)}
	if err := b.areaCombatTurn(sc, "hero", 6000); err != nil {
		t.Fatal(err)
	}
	if hp() != 21 {
		t.Fatal("double tick at turn end")
	}
	if err := b.areaCombatRound(sc, 6000); err != nil {
		t.Fatal(err)
	}
	if hp() != 12 {
		t.Fatalf("round ticks: %d", hp())
	}
}

func TestAuraInsideIntervalValidation(t *testing.T) {
	r := auraRule{Trigger: "inside", IntervalMS: 2000}
	if err := r.validate(AreaSpatial{}, false, "", true); err != nil {
		t.Fatal(err)
	}
	if err := r.validate(AreaSpatial{}, false, "", false); err == nil {
		t.Fatal("modifier interval accepted")
	}
	if err := r.validate(AreaSpatial{}, false, "turn_start", true); err == nil {
		t.Fatal("ambiguous phase accepted")
	}
	r.IntervalMS = 249
	if err := r.validate(AreaSpatial{}, false, "", true); err == nil {
		t.Fatal("sub-clock interval accepted")
	}
}

func TestAuraCombinedEnterInsideExit(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	now := time.Unix(1000, 0)
	setup := &effectClockBatch{ss: ss, clockTime: now}
	id := testAura(t, setup, sc, "t", 6, auraRule{Triggers: []string{"enter", "inside", "exit"}, Targets: "all", IntervalMS: 2000})
	hp := func() int64 { return ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() }
	if hp() != 27 {
		t.Fatalf("entry: %d", hp())
	}
	step := func(ms, want int64) {
		t.Helper()
		b := &effectClockBatch{ss: ss, clockTime: now.Add(time.Duration(ms) * time.Millisecond)}
		if err := b.advanceAreasReal(b.clockTime, false, false); err != nil {
			t.Fatal(err)
		}
		if hp() != want {
			t.Fatalf("at %d: hp=%d want %d", ms, hp(), want)
		}
	}
	step(1999, 27)
	step(2000, 24)
	e := auraEvent{AreaID: id, Source: sc.Tokens["t"], Target: sc.Tokens["a"], Reason: "move"}
	b := &effectClockBatch{ss: ss, clockTime: now.Add(2500 * time.Millisecond)}
	if _, err := b.applyAuraEvent(sc, e); err != nil {
		t.Fatal(err)
	}
	if hp() != 21 {
		t.Fatalf("exit: %d", hp())
	}
	step(4000, 21)
	e.Enter = true
	b = &effectClockBatch{ss: ss, clockTime: now.Add(4500 * time.Millisecond)}
	if _, err := b.applyAuraEvent(sc, e); err != nil {
		t.Fatal(err)
	}
	if hp() != 18 {
		t.Fatalf("reentry: %d", hp())
	}
	step(6499, 18)
	step(6500, 15)
}

func TestAuraCombinedTriggerHistory(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	ss.CombatSceneID = sc.ID
	r := &auraBinding{auraRule: auraRule{Triggers: []string{"enter", "turn_start", "turn_end"}, Repeat: "once"}}
	a := AreaEffect{Aura: r}
	b := &effectClockBatch{ss: ss}
	c := auraContact{Inside: true}
	c.History[auraHistoryIndex("enter")].Fired = true
	for _, kind := range []string{"turn_start", "turn_end"} {
		e := auraEvent{Enter: true, Reason: kind}
		if !b.auraEligible(sc, a, e, c, 0) {
			t.Fatalf("%s blocked by enter", kind)
		}
		c.History[auraHistoryIndex(kind)].Fired = true
		if b.auraEligible(sc, a, e, c, 0) {
			t.Fatalf("%s repeated", kind)
		}
	}
	if b.auraEligible(sc, a, auraEvent{Enter: true}, c, 0) {
		t.Fatal("enter repeated")
	}
	rule, err := readAuraRule(map[string]any{"aura": map[string]any{"triggers": []any{"enter", "inside"}, "interval_ms": int64(2000)}})
	if err != nil || rule.validate(AreaSpatial{}, false, "", true) != nil {
		t.Fatalf("parse multi: %v", err)
	}
	rule.Triggers = append(rule.Triggers, "enter")
	if rule.validate(AreaSpatial{}, false, "", true) == nil {
		t.Fatal("duplicate accepted")
	}
}
