package server

import (
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
	"planar/internal/vision"
)

const budgetRules = `
[stat.ap]
name = "Action points"
type = "number"
resource = true
budget = true
default = 2.5
refill = "turn_end"
cost_multiplier = 1
[stat.mana]
resource = true
budget = true
default = 4
refill = "never"
[stat.movement]
resource = true
movement = true
default = 10000
cost_multiplier = 1
[stat.effort]
default = 1
[stat.stamina]
resource = true
budget = true
type = "number"
default.formula = "stat.effort * 0.5"
refill = "turn_start"
[effect.slow]
application = ['equipment', 'character', 'action', 'area']
target = ["stat.ap.cost_multiplier", "stat.movement.cost_multiplier"]
formula = "target * 2.0"
[action.dual]
cost = {ap = 0.5, mana = 1}
message = "dual"
[action.either]
cost = [{ap = 3}, {mana = 2}]
message = "either"
[action.impossible]
cost = {ap = 1, mana = 99}
message = "impossible"
[action.half]
cost = {ap = "stat.effort * 0.5"}
message = "half"
outcomes = [
  { id = "success", name = "Успех", when = "false" },
  { id = "fail", name = "Неудача" },
]

[action.free]
message = "free"
[character.runner]
name = "Runner"
actions = ["action.dual", "action.either", "action.impossible", "action.half", "action.free"]
`

func budgetFixture(t *testing.T) (*Session, *Scene, *Member) {
	t.Helper()
	ss, scene, member := movementFixture(t)
	rs, err := ParseRulesetTOML([]byte(budgetRules))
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
	return ss, scene, member
}

func TestCombatBudgetAtomicAlternativesAndRefill(t *testing.T) {
	ss, scene, member := budgetFixture(t)
	run := func(name string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: name}, nil)
	}
	if out, err := run("dual"); err != nil || out.Plan != nil {
		t.Fatalf("outside combat: %+v %v", out, err)
	}
	ss.EffectTimeDisabled = true
	movementTurn(t, ss, scene, "start")
	apply := func(name string) ActionExecutionResult {
		t.Helper()
		out, err := run(name)
		if err != nil || out.Plan == nil {
			t.Fatalf("%s: %v", name, err)
		}
		for id, c := range out.Plan.replacements {
			ss.CharacterInstances[id] = c
		}
		return out
	}
	resource := func(stat string) defs.StatValue {
		t.Helper()
		reg, err := rollRegistry(ss)
		if err != nil {
			t.Fatal(err)
		}
		state, err := characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
		if err != nil {
			t.Fatal(err)
		}
		return state.Resources[stat].Current
	}
	if got := resource("stamina").Number(); got != .5 {
		t.Fatalf("formula maximum: %v", got)
	}
	apply("dual")
	if resource("ap").Number() != 2 || resource("mana").Integer() != 3 {
		t.Fatal("wrong combined debit")
	}
	before, _ := json.Marshal(ss.CharacterInstances["runner"])
	if out, err := run("impossible"); err == nil || out.Plan != nil {
		t.Fatal("unaffordable action accepted")
	}
	after, _ := json.Marshal(ss.CharacterInstances["runner"])
	if string(before) != string(after) {
		t.Fatal("partial debit")
	}
	apply("either")
	if resource("ap").Number() != 2 || resource("mana").Integer() != 1 {
		t.Fatal("wrong alternative")
	}
	c := ss.CharacterInstances["runner"]
	c.EffectIDs = []string{"slow"}
	ss.CharacterInstances[c.ID] = c
	out := apply("half")
	if !hasTestOutcome(out.Outcomes, "fail") || resource("ap").Number() != 1 {
		t.Fatal("failed roll must still pay modified cost")
	}
	if out, err := run("free"); err != nil || out.Plan != nil {
		t.Fatal("free action was charged")
	}
	p := &peer{member: member, sceneID: scene.ID, activeTokenID: "a", floorID: scene.Tokens["a"].FloorID}
	command := movementCommand(scene, scene.Tokens["a"], 1, 30, 40)
	moved, err := validateCombatMove(ss, scene, p, command, scene.Tokens["a"])
	if err != nil || moved.ResourceCurrent["movement"].Integer() != 0 {
		t.Fatalf("slow movement: %+v %v", moved.ResourceCurrent, err)
	}
	ss.CharacterInstances[moved.ID] = moved
	movementTurn(t, ss, scene, "next")
	if resource("ap").Number() != 2.5 || resource("mana").Integer() != 1 || resource("movement").Integer() != 10000 {
		t.Fatal("refill policy or independent clock failed")
	}
}

func TestBudgetFractionalAndInvalidCosts(t *testing.T) {
	r := EffectiveResource{Current: defs.NumberStatValue(.3), Initial: defs.NumberStatValue(.3)}
	for _, cost := range []*big.Rat{big.NewRat(1, 10), big.NewRat(2, 10)} {
		next, ok, err := budgetDebit(r, cost)
		if err != nil || !ok {
			t.Fatalf("decimal debit: %v", err)
		}
		r.Current = next
	}
	if r.Current.Number() != 0 {
		t.Fatal("decimal debit did not reach zero")
	}
	integer := EffectiveResource{Current: defs.IntegerStatValue(2), Initial: defs.IntegerStatValue(2)}
	next, ok, err := budgetDebit(integer, big.NewRat(1, 2))
	if err != nil || !ok || next.Integer() != 1 {
		t.Fatal("integer cost must round up")
	}
	for _, bad := range []string{"-1", "inf", "true", `"1d20"`, `"roll"`, `"target.stat.ap"`} {
		text := strings.Replace(budgetRules, "ap = 0.5", "ap = "+bad, 1)
		if _, err := ParseRulesetTOML([]byte(text)); err == nil {
			t.Fatalf("accepted invalid cost %s", bad)
		}
	}
}

func TestCombatBudgetRejectionReasons(t *testing.T) {
	ss, scene, member := budgetFixture(t)
	// The runner is present on the scene; a different character owns the turn.
	other := ss.CharacterInstances["runner"]
	other.ID = "other"
	ss.CharacterInstances[other.ID] = other
	token := scene.Tokens["a"]
	token.ID, token.CharacterInstanceID = "b", other.ID
	scene.Tokens[token.ID] = token
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "b", Score: 20}, {TokenID: "a", Score: 10}}
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	movementTurn(t, ss, scene, "start")
	if scene.Initiative.Active != "b" {
		t.Fatal("expected other character's turn")
	}
	run := func(name string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: name}, nil)
	}
	before, _ := json.Marshal(ss.CharacterInstances["runner"])
	for _, reason := range []error{errBudgetWrongTurn, errBudgetNotInCombat} {
		out, err := run("dual")
		if !errors.Is(err, reason) || publicBudgetError(err) != reason || out.Plan != nil {
			t.Fatalf("expected %v, got %v", reason, err)
		}
		if _, err := run("free"); (reason == errBudgetNotInCombat && !errors.Is(err, reason)) || (reason == errBudgetWrongTurn && err != nil) {
			t.Fatalf("free action: unexpected result %v", err)
		}
		scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "b", Score: 20}}
	}
	after, _ := json.Marshal(ss.CharacterInstances["runner"])
	if string(before) != string(after) {
		t.Fatal("rejected action modified resources")
	}
	scene.Initiative.Entries = append(scene.Initiative.Entries, maptools.InitiativeEntry{TokenID: "a", Score: 10})
	scene.Initiative.Active = "a"
	if _, err := run("impossible"); !errors.Is(err, errBudgetInsufficient) {
		t.Fatalf("expected insufficient resources, got %v", err)
	}
	if publicBudgetError(errors.New("private calculation details")) != nil {
		t.Fatal("unexpected public reason")
	}
}

func TestScopedCostsAndIndependentRefill(t *testing.T) {
	ss, scene, member := budgetFixture(t)
	rules := strings.Replace(budgetRules, `"action.free"]`, `"action.free", "action.mixed", "action.outside", "action.force", "action.scoped_alt", "action.overridden"]`, 1) + `
[stat.sanity]
resource = true
default = 4
[stat.glory]
resource = true
budget = true
cost_scope = "always"
refill = "never"
default = 3
[stat.regen]
resource = true
refill = "turn_end"
default = 3
[action.mixed]
cost = {ap = 0.5, sanity = 1, glory = 1, regen = 1}
message = "mixed"
[action.outside]
cost_scope = "outside_combat"
cost = {glory = 1}
message = "outside"
[action.force]
cost_scope = "always"
cost = {ap = 1}
message = "force"
[action.scoped_alt]
cost = [{ap = 1}, {glory = 99}]
message = "alternative"
[action.overridden]
message = "override"
`
	rs, err := ParseRulesetTOML([]byte(rules))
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
	ss.CombatSettings.Costs = map[string]map[string]float64{"overridden": {"sanity": 1}}
	if err := validateCombatSettings(ss, ss.CombatSettings); err != nil {
		t.Fatal(err)
	}
	run := func(name string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: name}, nil)
	}
	commit := func(name string) {
		t.Helper()
		out, err := run(name)
		if err != nil || out.Plan == nil {
			t.Fatalf("%s: %v", name, err)
		}
		for id, c := range out.Plan.replacements {
			ss.CharacterInstances[id] = c
		}
	}
	check := func(ap float64, sanity, glory, regen int64) {
		t.Helper()
		state, err := characterStatsForRegistry(ss.CharacterInstances["runner"], reg)
		if err != nil {
			t.Fatal(err)
		}
		if state.Resources["ap"].Current.Number() != ap || state.Resources["sanity"].Current.Integer() != sanity || state.Resources["glory"].Current.Integer() != glory || state.Resources["regen"].Current.Integer() != regen {
			t.Fatalf("unexpected resources: %+v", state.Resources)
		}
	}
	commit("mixed")
	check(2.5, 3, 2, 2)
	commit("force")
	check(1.5, 3, 2, 2)
	commit("outside")
	commit("overridden")
	check(1.5, 2, 1, 2)
	if out, err := run("scoped_alt"); !errors.Is(err, errBudgetInsufficient) || out.Plan != nil {
		t.Fatalf("inactive alternative bypass: %v %+v", err, out.Plan)
	}
	ss.EffectTimeDisabled = true
	movementTurn(t, ss, scene, "start")
	if out, err := run("outside"); err != nil || out.Plan != nil {
		t.Fatalf("outside scope charged in combat: %v", err)
	}
	commit("mixed")
	check(1, 1, 0, 1)
	before, _ := json.Marshal(ss.CharacterInstances["runner"])
	if out, err := run("mixed"); !errors.Is(err, errBudgetInsufficient) || out.Plan != nil {
		t.Fatalf("unaffordable mixed action: %v", err)
	}
	after, _ := json.Marshal(ss.CharacterInstances["runner"])
	if string(before) != string(after) {
		t.Fatal("partial debit")
	}
	movementTurn(t, ss, scene, "next")
	check(2.5, 1, 0, 3)
}

func TestInvalidCostScopeAndNonNumericCost(t *testing.T) {
	for _, text := range []string{
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, "cost = {ap = 0.5, mana = 1}\ncost_scope = \"wrong\"", 1),
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, `cost = {effort = 1}`, 1),
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, `cost = {flag = 1}`, 1) + "\n[stat.flag]\nresource = true\ndefault = false\n",
		strings.Replace(budgetRules, `cost = {ap = 0.5, mana = 1}`, `cost = {flag = 1}`, 1) + "\n[stat.flag]\nresource = true\ndefault.formula = \"true\"\n",
	} {
		if _, err := ParseRulesetTOML([]byte(text)); err == nil {
			t.Fatal("invalid cost accepted")
		}
	}
}

func movementFixture(t *testing.T) (*Session, *Scene, *Member) {
	t.Helper()
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rs.Registry})
	if err != nil {
		t.Fatal(err)
	}
	chars, err := seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	member := &Member{ID: "player", Name: "Player", Role: "player", Secret: "player-key"}
	scene := newScene("arena", "Arena")
	scene.Published = true
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	f := firstFloorID(scene)
	token := Token{ID: "a", FloorID: f, LayerID: layerIDByKind(scene, f, layerKindTokens), Size: 80, Opacity: 1, CharacterInstanceID: "runner", OwnerIDs: []string{member.ID}}
	scene.Tokens[token.ID] = token
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "a", Score: 10}}
	scene.rebuildRuntime()
	ss := &Session{ID: "movement-test", Name: "Movement", Invite: "invite", Members: map[string]*Member{member.ID: member}, Keys: map[string]string{member.Secret: member.ID}, Assets: map[string]raster.Asset{}, Ruleset: rs, CharacterInstances: chars, Scenes: map[string]*Scene{scene.ID: scene}, RegistryRevision: 1, CharacterRevision: 1, CampaignRevision: 1, LibraryRevision: 1}
	rebuildCharacterReferences(ss)
	return ss, scene, member
}

func movementTurn(t *testing.T, ss *Session, scene *Scene, operation string) {
	t.Helper()
	b := effectClockBatch{ss: ss}
	next, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: operation}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	scene.Initiative = next
}

func movementCommand(scene *Scene, token Token, seq uint64, x, y float64) Command {
	return Command{Type: "combatMove", Client: "movement", Seq: seq, SceneID: scene.ID, Token: Token{ID: token.ID, FloorID: token.FloorID, X: x, Y: y}, CombatMove: &CombatMove{Turn: scene.Initiative.MovementTurn, Resource: "movement", From: geom.ScenePoint{X: token.X, Y: token.Y}, GeometryRevision: scene.Floors[token.FloorID].GeometryRevision, Scale: scene.MapTools.Calibration.MetersPerUnit}}
}

func TestMovementRulesetMarkerAndCost(t *testing.T) {
	ss, _, _ := movementFixture(t)
	r, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	if movementResourceID(r.Stats) != "movement" {
		t.Fatal("missing marker")
	}
	_, max, err := movementBudget(ss.CharacterInstances["runner"], r, "movement")
	if err != nil || max != 9144 {
		t.Fatalf("30 ft: %d %v", max, err)
	}
	data, _ := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	for _, invalid := range []string{string(data) + "\n[stat.other]\nname = \"Other\"\nresource = true\nmovement = true\ndefault = 1\n", strings.Replace(string(data), "resource = true", "resource = false", 1), strings.Replace(string(data), "type = \"integer\"", "type = \"boolean\"", 1), strings.Replace(string(data), "movement = true", "movement = 1", 1)} {
		if _, err := ParseRulesetTOML([]byte(invalid)); err == nil {
			t.Fatal("invalid movement marker accepted")
		}
	}
	for _, tc := range []struct {
		scale, x float64
		want     int64
	}{{.3048, 30, 9144}, {.1, .00000001, 1}, {.1, 50, 5000}, {.1, 0, 0}} {
		if cost, ok := movementCost(maptools.MapCalibration{MetersPerUnit: tc.scale}, geom.ScenePoint{}, geom.ScenePoint{X: tc.x}); !ok || cost != tc.want {
			t.Fatalf("cost %d, want %d", cost, tc.want)
		}
	}
	if _, ok := movementCost(maptools.MapCalibration{}, geom.ScenePoint{}, geom.ScenePoint{X: 1}); ok {
		t.Fatal("uncalibrated movement accepted")
	}
}

func TestMovementTurnRefillAndAliases(t *testing.T) {
	ss, scene, m := movementFixture(t)
	alias := scene.Tokens["a"]
	alias.ID = "copy"
	scene.Tokens[alias.ID] = alias
	scene.Initiative.Entries = append(scene.Initiative.Entries, maptools.InitiativeEntry{TokenID: "copy", Score: 5})
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	movementTurn(t, ss, scene, "start")
	p := &peer{member: m, sceneID: scene.ID, activeTokenID: "a", floorID: alias.FloorID}
	command := movementCommand(scene, scene.Tokens["a"], 1, 30, 40)
	next, err := validateCombatMove(ss, scene, p, command, scene.Tokens["a"])
	if err != nil || next.ResourceCurrent["movement"].Integer() != 4144 {
		t.Fatalf("debit: %v", err)
	}
	ss.CharacterInstances[next.ID] = next
	movementTurn(t, ss, scene, "next")
	if got := ss.CharacterInstances[next.ID].ResourceCurrent["movement"].Integer(); got != 4144 {
		t.Fatalf("duplicate token refilled: %d", got)
	}
	if _, err := validateCombatMove(ss, scene, p, command, scene.Tokens["a"]); err == nil {
		t.Fatal("stale turn accepted")
	}
	movementTurn(t, ss, scene, "next")
	if got := ss.CharacterInstances[next.ID].ResourceCurrent["movement"].Integer(); got != 9144 {
		t.Fatalf("new round did not refill: %d", got)
	}
}

func TestCombatMoveAtomicReceiptAndRollback(t *testing.T) {
	ss, scene, m := movementFixture(t)
	ss.MovementPolicy.SingleSegment = true
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: scene.Tokens["a"].FloorID, out: make(chan any, 64)}
	check := func(x float64, remaining int64) {
		t.Helper()
		if scene.Tokens["a"].X != x || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != remaining {
			t.Fatalf("position/resource mismatch: %v/%v", scene.Tokens["a"].X, ss.CharacterInstances["runner"].ResourceCurrent)
		}
	}
	// Neither legacy preview nor final can bypass the policy.
	s.command(ss, p, Command{Type: "move", Token: Token{ID: "a", X: 40}})
	check(0, 9144)
	s.command(ss, p, Command{Type: "final", Client: "legacy", Seq: 1, Token: Token{ID: "a", X: 40}})
	check(0, 9144)
	if ss.Receipts[m.ID+":legacy"].Error == "" {
		t.Fatal("legacy final accepted")
	}
	s.command(ss, p, Command{Type: "final", Client: "admin-forged", Seq: 1, AdministrativeMove: true, Token: Token{ID: "a", X: 40}})
	check(0, 9144)
	if ss.Receipts[m.ID+":admin-forged"].Error == "" {
		t.Fatal("player used admin bypass")
	}
	cmd := movementCommand(scene, scene.Tokens["a"], 1, 40, 0)
	if err := setWriteFailure(s.root, true); err != nil {
		t.Fatal(err)
	}
	s.command(ss, p, cmd)
	check(0, 9144)
	if ss.Receipts[m.ID+":movement"].Seq != 0 || len(scene.Initiative.MovementUsed) != 0 {
		t.Fatal("failed save leaked receipt or used segment")
	}
	if err := setWriteFailure(s.root, false); err != nil {
		t.Fatal(err)
	}
	s.command(ss, p, cmd)
	check(40, 5144)
	if ss.Receipts[m.ID+":movement"].Error != "" {
		t.Fatal(ss.Receipts[m.ID+":movement"].Error)
	}
	// Reconnect and resend the same reliable request: the receipt is authoritative.
	p2 := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: p.floorID, out: make(chan any, 64)}
	s.command(ss, p2, cmd)
	check(40, 5144)
	second := movementCommand(scene, scene.Tokens["a"], 2, 50, 0)
	s.command(ss, p2, second)
	check(40, 5144)
	if ss.Receipts[m.ID+":movement"].Error == "" {
		t.Fatal("single segment bypassed")
	}
	// Resource editing must not be usable to replenish movement directly.
	val := defs.IntegerStatValue(9144)
	s.command(ss, p2, Command{Type: "characterResourceCurrentSet", Client: "edit", Seq: 1, CharacterID: "runner", StatID: "movement", StatValue: &val})
	check(40, 5144)
}

func TestPaidRotationRuleAndSourceEdit(t *testing.T) {
	ss, _, _ := movementFixture(t)
	if rulesetTurnCost(ss) != nil {
		t.Fatal("turn must be free by default")
	}
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML([]byte(strings.Replace(string(data), "movement = true", "movement = true\nturn_cost_percent = 1.0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	rule := rulesetTurnCost(ss)
	if rule == nil || !rule.Enabled || rule.Percent != 1 || rule.Resource != "movement" {
		t.Fatalf("unexpected turn rule: %+v", rule)
	}
	price, disabled := "2.5", "false"
	next, err := compileMechanicEdits(rs, []mechanicDefinitionEdit{{Kind: "stat", ID: "movement", Fields: []mechanicFieldEdit{{Path: []string{"turn_cost_percent"}, Value: &price}, {Path: []string{"turn_cost_enabled"}, Value: &disabled}}}})
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = next
	if rule := rulesetTurnCost(ss); rule == nil || rule.Enabled || rule.Percent != 2.5 {
		t.Fatalf("unexpected edited turn rule: %+v", rule)
	}
	for _, tc := range []struct {
		maximum           int64
		from, to, percent float64
		want              int64
	}{{9144, 350, 10, 1, 366}, {9144, 0, 90, 2, 3292}, {9144, 0, 5, 1, 92}, {0, 0, 5, 1, 1}, {9144, 0, 90, 0, 0}} {
		got, ok := turnCost(tc.maximum, tc.from, tc.to, tc.percent)
		if !ok || got != tc.want {
			t.Fatalf("turn price: %d != %d", got, tc.want)
		}
	}
}

func TestPaidRotationAtomicManoeuvre(t *testing.T) {
	ss, scene, member := movementFixture(t)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML([]byte(strings.Replace(string(data), "movement = true", "movement = true\nturn_cost_percent = 1.0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 45}
	ss.MovementPolicy.SingleSegment = true
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: scene.Tokens["a"].FloorID, out: make(chan any, 64)}
	from, to := 0.0, 90.0
	s.command(ss, p, Command{Type: "visionDirectionPreview", Client: "preview", Token: Token{ID: "a"}, LookAngle: &to})
	if scene.Tokens["a"].LookAngle != 0 {
		t.Fatal("paid preview changed real heading")
	}
	cmd := movementCommand(scene, scene.Tokens["a"], 1, 0, 0)
	cmd.LookAngle = &to
	cmd.CombatMove.FromAngle = &from
	expected := int64(1646)
	cmd.CombatMove.ExpectedCost = &expected
	s.command(ss, p, cmd)
	if issue := ss.Receipts[member.ID+":movement"].Error; issue != "" {
		t.Fatal(issue)
	}
	if scene.Tokens["a"].LookAngle != to || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 7498 || len(scene.Initiative.MovementUsed) != 0 {
		t.Fatal("rotation must charge once without using the movement segment")
	}
	s.command(ss, p, cmd)
	if ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 7498 {
		t.Fatal("duplicate receipt charged twice")
	}
	// Only the GM's administrative move can carry the heading without
	// spending the runner's movement on another combat manoeuvre.
	reposition := Command{Type: "final", Client: "reposition", Seq: 1, SceneID: scene.ID, RealtimeMoveEpoch: scene.RealtimeMoveEpoch,
		AdministrativeMove: true, Token: Token{ID: "a", FloorID: p.floorID, X: 10}, LookAngle: &from}
	s.command(ss, p, reposition)
	if scene.Tokens["a"].X != 0 || scene.Tokens["a"].LookAngle != to {
		t.Fatal("player used administrative movement to bypass a paid turn")
	}
	member.GM = true
	reposition.Client = "gm-standing"
	reposition.Token.X = 0
	s.command(ss, p, reposition)
	if scene.Tokens["a"].LookAngle != to {
		t.Fatal("administrative flag bypassed a paid turn in place")
	}
	reposition.Client = "gm-reposition"
	reposition.Token.X = 10
	s.command(ss, p, reposition)
	if issue := ss.Receipts[member.ID+":gm-reposition"].Error; issue != "" {
		t.Fatal(issue)
	}
	if scene.Tokens["a"].X != 10 || scene.Tokens["a"].LookAngle != from || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 7498 {
		t.Fatal("GM position and heading must commit together without a resource charge")
	}
}

func TestMovementPreviewReturnsReusableSpatialCost(t *testing.T) {
	ss, scene, member := movementFixture(t)
	floorID := firstFloorID(scene)
	floor := scene.Floors[floorID]
	yes, no := true, false
	rules := []board.CrossingEffect{{Event: "move", Effect: board.StandardLedgeEffectID}}
	floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"a": {X: 15, Y: -50}, "b": {X: 15, Y: 50}}, Segments: map[string]board.ObstacleSegment{"e": {A: "a", B: "b", Kind: "wall", Overrides: board.ObstacleProperties{CrossingEffects: &rules, BlocksMovement: &no, PublicPreview: &yes}}}}
	scene.Floors[floorID] = floor
	scene.ObstacleSettings.Collisions = true
	movementTurn(t, ss, scene, "start")
	token := scene.Tokens["a"]
	p := &peer{member: member, sceneID: scene.ID, activeTokenID: token.ID, floorID: floorID}
	before := ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer()
	preview := movementPreviewResult{}
	_, err := planCombatMove(ss, scene, p, movementCommand(scene, token, 0, 30, 40), token, &preview)
	if err == nil || preview.Cost != 10000 || preview.Model == nil || preview.Model.Multiplier != "2" || preview.Model.Remaining != 9144 {
		t.Fatalf("expensive preview: %+v, %v", preview, err)
	}
	hints := projectActionHints(ss, scene, floorID, nil, nil, false)
	if len(hints) != 1 || hints[0].Policy == nil || len(hints[0].Policy.Move) != 1 || hints[0].Policy.Move[0].Text == "" {
		t.Fatalf("missing source-specific movement preview: %+v", hints)
	}
	if got := ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer(); got != before {
		t.Fatalf("preview spent movement: %d != %d", got, before)
	}
	preview = movementPreviewResult{}
	_, err = planCombatMove(ss, scene, p, movementCommand(scene, token, 0, 30, 0), token, &preview)
	if err != nil || preview.Cost != 6000 || preview.Model == nil || preview.Model.Multiplier != "2" {
		t.Fatalf("shorter preview: %+v, %v", preview, err)
	}
	// The final command still recomputes the authoritative cost.
	command := movementCommand(scene, token, 1, 30, 0)
	wrong := int64(3000)
	command.CombatMove.ExpectedCost = &wrong
	if _, err = validateCombatMove(ss, scene, p, command, token); err == nil {
		t.Fatal("incorrect cached cost accepted")
	}
	correct := int64(6000)
	command.CombatMove.ExpectedCost = &correct
	next, err := validateCombatMove(ss, scene, p, command, token)
	if err != nil || next.ResourceCurrent["movement"].Integer() != 3144 {
		t.Fatalf("commit: %v", err)
	}
}
