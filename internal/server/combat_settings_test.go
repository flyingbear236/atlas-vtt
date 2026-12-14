package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func TestCombatTurnAuthorityAndStaleCommand(t *testing.T) {
	ss, scene, player := budgetFixture(t)
	movementTurn(t, ss, scene, "start")
	cmd := maptools.InitiativeCommand{Operation: "next", TokenID: scene.Initiative.Active, Round: scene.Initiative.Round, TurnID: scene.Initiative.TurnID}
	if cmd.TurnID == "" || !canFinishCombatTurn(ss, scene, player, &cmd) {
		t.Fatal("owner cannot end turn")
	}
	if canFinishCombatTurn(ss, scene, &Member{ID: "other", Role: "player"}, &cmd) {
		t.Fatal("foreign player can end turn")
	}
	movementTurn(t, ss, scene, "next")
	if canFinishCombatTurn(ss, scene, player, &cmd) {
		t.Fatal("stale request advanced a later turn")
	}
	cmd.Round = scene.Initiative.Round
	if canFinishCombatTurn(ss, scene, player, &cmd) {
		t.Fatal("round alone must not authorize stale turn")
	}
	cmd.TurnID = scene.Initiative.TurnID
	if !canFinishCombatTurn(ss, scene, player, &cmd) {
		t.Fatal("new turn unavailable")
	}
	movementTurn(t, ss, scene, "end")
	if canFinishCombatTurn(ss, scene, player, &cmd) {
		t.Fatal("ended combat accepts turn command")
	}
}

func TestCombatTokenStateAndRecovery(t *testing.T) {
	ss, scene, player := budgetFixture(t)
	ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{ID: "empty", StatID: "mana", Operator: "<=", Value: tokenStateTestValue(defs.IntegerStatValue(0)), Label: "Исчерпано", Color: "#ffff00", Block: true}}}
	if err := validateCombatSettings(ss, ss.CombatSettings); err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances["runner"] = WithResourceCurrent(ss.CharacterInstances["runner"], "mana", defs.IntegerStatValue(0))
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	display, ok := characterDisplayForConfig(ss, reg, "runner")
	if !ok || display.CombatStatus == nil || display.CombatStatus.Color != "#ffff00" {
		t.Fatal("missing token state presentation")
	}
	run := func() error {
		_, err := ExecuteRulesetAction(ss, scene.ID, player, ActionExecutionRequest{CharacterID: "runner", ActionID: "free", ActorTokenID: "a"}, nil)
		return err
	}
	if err := run(); err != nil {
		t.Fatal("outside combat blocked", err)
	}
	if err := ss.tokenMovementError(scene, scene.Tokens["a"]); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("realtime move was allowed while blocked: %v", err)
	}
	movementTurn(t, ss, scene, "start")
	if err := run(); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("blocked free action: %v", err)
	}
	if err := ss.tokenCombatError(scene, scene.Tokens["a"]); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("blocked movement: %v", err)
	}
	ss.CharacterInstances["runner"] = WithResourceCurrent(ss.CharacterInstances["runner"], "mana", defs.IntegerStatValue(1))
	ss.CharacterRevision++
	if err := ss.tokenCombatError(scene, scene.Tokens["a"]); err != nil {
		t.Fatal("stale blocked cache", err)
	}
	if err := run(); err != nil {
		t.Fatal("restored resource still blocks", err)
	}
	scene.Initiative.Entries = nil
	if err := run(); !errors.Is(err, errBudgetNotInCombat) {
		t.Fatalf("excluded free action: %v", err)
	}
}

func TestCombatOverridesAndRulesetDefaults(t *testing.T) {
	ss, scene, player := budgetFixture(t)
	source := strings.Replace(budgetRules, "refill = \"never\"", "refill = \"never\"\ntoken_states = [{id = \"empty\", operator = \"<=\", value = 0, label = \"Empty\", color = \"#808080\", blocks_combat = false}]", 1)
	rs, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	if rules := ss.tokenStateRules(reg); len(rules) != 1 || rules[0].Block {
		t.Fatalf("defaults: %+v", rules)
	}
	ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{ID: "empty", StatID: "mana", Disabled: true}}, Refills: map[string]string{"mana": "turn_end"}, Costs: map[string]map[string]float64{"dual": {"mana": 2}, "impossible": {}}}
	if err := validateCombatSettings(ss, ss.CombatSettings); err != nil {
		t.Fatal(err)
	}
	if len(ss.tokenStateRules(reg)) != 0 {
		t.Fatal("disabled override ignored")
	}
	movementTurn(t, ss, scene, "start")
	out, err := ExecuteRulesetAction(ss, scene.ID, player, ActionExecutionRequest{CharacterID: "runner", ActionID: "dual"}, nil)
	if err != nil || out.Plan == nil {
		t.Fatal("override", err)
	}
	for id, c := range out.Plan.replacements {
		ss.CharacterInstances[id] = c
	}
	state, err := characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
	if err != nil || state.Resources["mana"].Current.Integer() != 2 || state.Resources["ap"].Current.Number() != 2.5 {
		t.Fatal("incorrect override debit", err)
	}
	if _, err := ExecuteRulesetAction(ss, scene.ID, player, ActionExecutionRequest{CharacterID: "runner", ActionID: "impossible"}, nil); err != nil {
		t.Fatal("explicitly free override rejected", err)
	}
	movementTurn(t, ss, scene, "next")
	state, err = characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
	if err != nil || state.Resources["mana"].Current.Integer() != 4 {
		t.Fatal("override refill failed", err)
	}
}

func tokenStateTestValue(v defs.StatValue) *defs.StatValue { return &v }

const universalTokenStateRules = `
[stat.hp]
resource = true
default = 10
[[stat.hp.token_states]]
id = "dead"
operator = "<="
value = 0
label = "Умер"
color = "#808080"
blocks_combat = true
priority = -1
[stat.madness]
default = 0
token_states = [
    {id = "mad", operator = "==", value = 3, label = "Ебанулся", color = "#ff0000", priority = 10},
    {id = "agitated", operator = ">=", value = 3, label = "Возбуждён", color = "#ff5500", priority = 5},
]
[stat.state]
default = "Vasya"
token_states = [{id = "vasya", operator = "==", value = "Vasya", label = "Ebat' ti Vasya", color = "#ffff00"}]
[stat.alert]
default.formula = "stat.madness >= 3"
token_states = [{id = "alert", operator = "==", value = true, label = "Тревога", color = "#0000ff", priority = 1}]
[stat.ratio]
type = "number"
default = 0.25
token_states = [{id = "low", operator = "<", value = 0.5, label = "Low", color = "#ffffff", priority = -2}]
[effect.rage]
application = ['equipment', 'character', 'action', 'area']
target = ["stat.madness"]
formula = "target + 3"
`

func TestUniversalTokenStatesProjectionAndCombat(t *testing.T) {
	ss, scene, player := budgetFixture(t)
	rs, err := ParseRulesetTOML([]byte(budgetRules + universalTokenStateRules))
	if err != nil {
		t.Fatal(err)
	}
	// Saved rulesets must rebuild compiled state rules, including inferred types.
	raw, err := json.Marshal(rs)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &ss.Ruleset); err != nil {
		t.Fatal(err)
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	if rules := ss.tokenStateRules(reg); len(rules) != 6 {
		t.Fatalf("rules after load: %d", len(rules))
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, ss.Ruleset, reg)
	if err != nil {
		t.Fatal(err)
	}
	check := func(label string, block bool) {
		t.Helper()
		d, ok := characterDisplayForConfig(ss, reg, "runner")
		if !ok || d.CombatStatus == nil || d.CombatStatus.Label != label || d.CombatStatus.Block != block {
			t.Fatalf("display: %+v, want %s", d.CombatStatus, label)
		}
		state, err := characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
		if err != nil {
			t.Fatal(err)
		}
		full := combatStatusFor(ss.tokenStateRules(reg), state)
		if full == nil || *full != *d.CombatStatus {
			t.Fatalf("projection disagrees with action state: %+v", full)
		}
	}
	update := func(c CharacterInstance) { ss.CharacterInstances["runner"] = c; ss.CharacterRevision++ }
	check("Ebat' ti Vasya", false)
	c := cloneCharacterInstance(ss.CharacterInstances["runner"])
	c.EffectIDs = append(c.EffectIDs, "rage")
	update(c)
	check("Ебанулся", false)
	// Disabling a single default leaves the other rule on the same stat active.
	ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{ID: "mad", StatID: "madness", Disabled: true}}}
	if err := validateCombatSettings(ss, ss.CombatSettings); err != nil {
		t.Fatal(err)
	}
	check("Возбуждён", false)
	ss.CombatSettings.TokenStates = append(ss.CombatSettings.TokenStates, maptools.TokenStateRule{ID: "agitated", StatID: "madness", Disabled: true})
	ss.CombatSettings.Revision++
	check("Тревога", false)
	c = WithResourceCurrent(ss.CharacterInstances["runner"], "hp", defs.IntegerStatValue(0))
	update(c)
	check("Умер", true)
	run := func() error {
		_, err := ExecuteRulesetAction(ss, scene.ID, player, ActionExecutionRequest{CharacterID: "runner", ActionID: "free", ActorTokenID: "a"}, nil)
		return err
	}
	if err := run(); err != nil {
		t.Fatal("outside combat", err)
	}
	movementTurn(t, ss, scene, "start")
	if err := run(); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("free action not blocked: %v", err)
	}
	if err := ss.tokenCombatError(scene, scene.Tokens["a"]); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("movement not blocked: %v", err)
	}
	update(WithResourceCurrent(ss.CharacterInstances["runner"], "hp", defs.IntegerStatValue(10)))
	check("Тревога", false)
	if err := ss.tokenCombatError(scene, scene.Tokens["a"]); err != nil {
		t.Fatal("cached block after recovery", err)
	}
	c = cloneCharacterInstance(ss.CharacterInstances["runner"])
	c.EffectIDs = nil
	c = WithStatOverride(c, "state", defs.StringStatValue("vasya"))
	update(c)
	check("Low", false) // string comparisons are case sensitive; fractional stat still matches.
	if err := run(); err != nil {
		t.Fatal("non-blocking state", err)
	}
	// A plain string stat can also become a blocking campaign rule.
	ss.CombatSettings.TokenStates = append(ss.CombatSettings.TokenStates, maptools.TokenStateRule{ID: "custom", StatID: "state", Operator: "==", Value: tokenStateTestValue(defs.StringStatValue("vasya")), Label: "Stop", Color: "#ffff00", Block: true})
	ss.CombatSettings.Revision++
	if err := validateCombatSettings(ss, ss.CombatSettings); err != nil {
		t.Fatal(err)
	}
	check("Stop", true)
	if err := run(); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("string rule not blocking action: %v", err)
	}
	if err := ss.tokenCombatError(scene, scene.Tokens["a"]); !errors.Is(err, errCombatTokenState) {
		t.Fatalf("string rule not blocking movement: %v", err)
	}
	update(WithStatOverride(ss.CharacterInstances["runner"], "state", defs.StringStatValue("other")))
	check("Low", false)
	if err := ss.tokenCombatError(scene, scene.Tokens["a"]); err != nil {
		t.Fatal("string recovery", err)
	}
}

func TestTokenStateTypedComparisonAndValidation(t *testing.T) {
	cases := []struct {
		op               string
		value, threshold defs.StatValue
		want             bool
	}{
		{"==", defs.IntegerStatValue(3), defs.IntegerStatValue(3), true},
		{"!=", defs.IntegerStatValue(3), defs.IntegerStatValue(3), false},
		{"<", defs.IntegerStatValue(-1), defs.IntegerStatValue(0), true},
		{"<=", defs.NumberStatValue(0.5), defs.NumberStatValue(0.5), true},
		{">", defs.NumberStatValue(0.51), defs.NumberStatValue(0.5), true},
		{">=", defs.IntegerStatValue(defs.MaxSafeInteger), defs.IntegerStatValue(defs.MaxSafeInteger - 1), true},
		{"==", defs.StringStatValue("Vasya"), defs.StringStatValue("vasya"), false},
		{"==", defs.StringStatValue(""), defs.StringStatValue(""), true},
		{"!=", defs.BooleanStatValue(false), defs.BooleanStatValue(true), true},
		{"==", defs.IntegerStatValue(3), defs.StringStatValue("3"), false},
		{"!=", defs.StatValue{}, defs.StringStatValue("Vasya"), false},
		{">", defs.StringStatValue("z"), defs.StringStatValue("a"), false},
	}
	for _, c := range cases {
		if got := tokenStateMatches(maptools.TokenStateRule{Operator: c.op, Value: &c.threshold}, c.value); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	invalid := []string{
		`{id="a",operator=">",value="Vasya",label="Bad",color="#ffffff"}`,
		`{id="a",operator="==",value=3,label="Bad",color="#ffffff"}`,
		`{id="a",operator="==",label="Bad",color="#ffffff"}`,
		`{id="a",operator="==",value="Vasya",label="Bad",color="red"}`,
		`{id="a",operator="==",value="Vasya",label="Bad",color="#ffffff",blocks_combat="true"}`,
		`{id="a",operator="==",value="Vasya",label="Bad",color="#ffffff",priority=1000001}`,
		`{id="a",operator="==",value="Vasya",label="Bad",color="#ffffff",typo=true}`,
		`{id="a",operator="==",value="Vasya",label="Bad",color="#ffffff"},{id="a",operator="!=",value="Vasya",label="Bad",color="#ffffff"}`,
	}
	for _, r := range invalid {
		if _, err := ParseRulesetTOML([]byte("[stat.state]\ndefault=\"Vasya\"\ntoken_states=[" + r + "]")); err == nil {
			t.Errorf("invalid rule accepted: %s", r)
		}
	}
	// Missing values never satisfy !=, and priority ties are independent of input order.
	state := EffectiveCharacter{Stats: map[string]defs.StatValue{"state": defs.StringStatValue("Vasya")}}
	a := maptools.TokenStateRule{ID: "a", StatID: "state", Operator: "==", Value: tokenStateTestValue(defs.StringStatValue("Vasya")), Label: "A"}
	b := a
	b.ID = "b"
	b.Label = "B"
	missing := a
	missing.StatID = "missing"
	missing.Operator = "!="
	missing.Block = true
	for _, rules := range [][]maptools.TokenStateRule{{a, b, missing}, {b, missing, a}} {
		if s := combatStatusFor(rules, state); s == nil || s.Label != "A" {
			t.Fatalf("unexpected priority: %+v", s)
		}
	}
}

func TestTokenStateSettingsCanChangeDuringCombat(t *testing.T) {
	ss, scene, _ := budgetFixture(t)
	movementTurn(t, ss, scene, "start")
	b := effectClockBatch{ss: ss}
	rule := maptools.TokenStateRule{ID: "empty", StatID: "mana", Operator: "<=", Value: tokenStateTestValue(defs.IntegerStatValue(0)), Label: "Empty", Color: "#808080", Block: true}
	settings := maptools.CombatSettings{Revision: ss.CombatSettings.Revision, TokenStates: []maptools.TokenStateRule{rule}, Refills: map[string]string{}, Costs: map[string]map[string]float64{}}
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "combatOptions", ActionRollMode: "manual", TurnIndicator: "arrow"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ss.CombatSettings.Revision != settings.Revision {
		t.Fatal("presentation change invalidated a rules draft")
	}
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "combatSettings", CombatSettings: &settings}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ss.CombatSettings.Revision != settings.Revision+1 || len(ss.CombatSettings.TokenStates) != 1 {
		t.Fatal("state edit not persisted")
	}
	if ss.CombatSettings.ActionRollMode != "manual" || ss.CombatSettings.TurnIndicator != "arrow" {
		t.Fatal("rules save overwrote independently changed options")
	}
	settings.Revision = ss.CombatSettings.Revision
	settings.Refills = map[string]string{"mana": "turn_end"}
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "combatSettings", CombatSettings: &settings}, time.Now()); err == nil {
		t.Fatal("refill changed during combat")
	}
	settings.Refills = nil
	settings.Costs = map[string]map[string]float64{"dual": {"mana": 2}}
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "combatSettings", CombatSettings: &settings}, time.Now()); err == nil {
		t.Fatal("cost changed during combat")
	}
	settings.Costs = nil
	settings.TokenStates = nil
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "combatSettings", CombatSettings: &settings}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(ss.CombatSettings.TokenStates) != 0 {
		t.Fatal("state removal not persisted")
	}
}
