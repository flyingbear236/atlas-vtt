package server

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

const namedModeRules = `
[stat.time]
name = "Time"
type = "integer"
resource = true
cost_scope = "combat"
default = 2
[stat.stamina]
name = "Stamina"
type = "integer"
resource = true
default = 4
cost_multiplier = 1
[stat.trained]
type = "boolean"
default = true
[effect.heavy]
application = ["character"]
target = "stat.stamina.cost_multiplier"
formula = "target * 2"

[action.travel]
name = "Travel"
[action.travel.step]
name = "Make progress"
message = "Progress"
[action.travel.step.modes.basic]
name = "Take time"
cost = {time = 1}
[action.travel.step.modes.strenuous]
name = "Use stamina"
when = "actor.stat.trained == true"
cost = {stamina = "1.25", time = 2}
[action.travel.rest]
message = "Rest"
[action.wait.modes.free]
name = "Wait"
cost = {}

[action.operate]
roll = "1d6"
[action.operate.modes.manual]
name = "Manual"
cost = {stamina = 0.5}
[action.operate.modes.assisted]
name = "Assisted"
when = "source.enabled == true"
cost = [{stamina = "source.effort"}, {time = 1}]
[object.tool]
name = "Tool"
enabled = true
effort = 1
actions = ["action.operate"]

[character.runner]
name = "Runner"
actions = ["action.travel", "action.operate", "action.wait"]
effects = ["effect.heavy"]
[[character.runner.inventory]]
id = "tool-a"
object = "object.tool"
equipped = true
[[character.runner.inventory]]
id = "tool-b"
object = "object.tool"
equipped = true
effort = 2
`

func installNamedModeRules(t *testing.T, ss *Session) {
	t.Helper()
	installModeSource(t, ss, namedModeRules)
}

func installModeSource(t *testing.T, ss *Session, source string) {
	t.Helper()
	ruleset, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = ruleset
	registry, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, ruleset, registry)
	if err != nil {
		t.Fatal(err)
	}
}

func projectedActionMode(t *testing.T, sheet characterSnapshot, actionID, sourceID, modeID string) actionModePreview {
	t.Helper()
	for _, action := range sheet.ActionPreviews {
		if action.ActionID == actionID && action.SourceID == sourceID {
			for _, mode := range action.Modes {
				if mode.ID == modeID {
					return mode
				}
			}
		}
	}
	t.Fatalf("missing preview %s / %s / %s", actionID, sourceID, modeID)
	return actionModePreview{}
}

func TestNamedActionModeProjectionAndPayment(t *testing.T) {
	ss, scene, member := movementFixture(t)
	installNamedModeRules(t, ss)
	run := func(action, mode string) (ActionExecutionResult, error) {
		return ExecuteRulesetAction(ss, scene.ID, member, ActionExecutionRequest{CharacterID: "runner", ActionID: action, ModeID: mode}, nil)
	}
	assertRejected := func(action, mode string, want error) {
		t.Helper()
		if result, err := run(action, mode); !errors.Is(err, want) || result.Plan != nil {
			t.Fatalf("action %s / %s should fail with %v: %+v, %v", action, mode, want, result, err)
		}
	}
	snapshot := func(previous *characterSnapshot) characterSnapshot {
		t.Helper()
		sheet, err := buildCharacterSnapshot(ss, member, "runner", 1, false, previous)
		if err != nil {
			t.Fatal(err)
		}
		return sheet
	}
	initial := snapshot(nil)
	step := "travel.step"
	basic := projectedActionMode(t, initial, step, "", "basic")
	strenuous := projectedActionMode(t, initial, step, "", "strenuous")
	if initial.ActionGroups[step] != "Travel" || basic.Applicable == nil || !*basic.Applicable || strenuous.Applicable == nil || !*strenuous.Applicable ||
		!slices.Equal(strenuous.Combat.Costs, []actionModeCost{{"stamina", "3"}, {"time", "2"}}) ||
		!slices.Equal(strenuous.OutsideCombat.Costs, []actionModeCost{{"stamina", "3"}}) ||
		!basic.OutsideCombat.CostKnown || len(basic.OutsideCombat.Costs) != 0 {
		t.Fatalf("wrong grouped modes or effective costs: %+v / %+v", basic, strenuous)
	}
	for _, tc := range []struct{ source, amount string }{{"tool-a", "2"}, {"tool-b", "4"}} {
		mode := projectedActionMode(t, initial, "operate", tc.source, "assisted")
		if mode.Applicable == nil || !*mode.Applicable || !slices.Equal(mode.OutsideCombat.Costs, []actionModeCost{{"stamina", tc.amount}}) {
			t.Fatalf("wrong instance price for %s: %+v", tc.source, mode)
		}
	}
	direct := projectedActionMode(t, initial, "operate", "", "assisted")
	if direct.Applicable == nil || *direct.Applicable || direct.Combat != nil {
		t.Fatalf("source-dependent mode offered without a source: %+v", direct)
	}
	assertRejected(step, "", errActionModeRequired)
	assertRejected(step, "forged", errActionModeUnknown)
	assertRejected("travel.rest", "basic", errActionModeUnknown)
	assertRejected("operate", "assisted", errActionModeInapplicable)
	for _, tc := range []struct{ action, mode string }{{"travel.rest", ""}, {"wait", "free"}, {step, "basic"}} {
		if result, err := run(tc.action, tc.mode); err != nil || len(result.Payment) != 0 || result.ModeID != tc.mode {
			t.Fatalf("wrong free action result: %+v %v", result, err)
		}
	}
	outside, err := run(step, "strenuous")
	if err != nil || len(outside.Payment) != 1 || outside.Payment[0].Field != "stat.stamina.current" || outside.Payment[0].After.Integer() != 1 {
		t.Fatalf("wrong mixed scope outside combat: %+v %v", outside, err)
	}
	ss.CombatSceneID, scene.Initiative.Active = scene.ID, "a"
	paid, err := run(step, "strenuous")
	if err != nil || paid.ModeID != "strenuous" || len(paid.Payment) != 2 || paid.Payment[0].After.Integer() != 1 || paid.Payment[1].After.Integer() != 0 {
		t.Fatalf("wrong selected compound debit: %+v %v", paid, err)
	}
	scene.Initiative.Active = ""
	assertRejected(step, "basic", errBudgetWrongTurn)
	if _, err := run("wait", "free"); err != nil {
		t.Fatalf("free mode required a turn: %v", err)
	}
	scene.Initiative.Active = "a"
	changed := WithResourceCurrent(ss.CharacterInstances["runner"], "time", defs.IntegerStatValue(1))
	ss.CharacterInstances["runner"] = changed
	assertRejected(step, "strenuous", errBudgetInsufficient)
	if ss.CharacterInstances["runner"].ResourceCurrent["stamina"] != changed.ResourceCurrent["stamina"] {
		t.Fatal("stamina changed when time was insufficient")
	}
	latest := snapshot(&initial)
	quote := projectedActionMode(t, latest, step, "", "strenuous").Combat
	if quote.Available == nil || *quote.Available || quote.Reason != errBudgetInsufficient.Error() || !slices.Equal(quote.Costs, strenuous.Combat.Costs) {
		t.Fatalf("stale or incomplete quote: %+v", quote)
	}
	// With too little stamina, the assisted mode uses its ordinary second cost
	// alternative in combat, while outside combat that alternative is inactive.
	ss.CharacterInstances["runner"] = WithResourceCurrent(changed, "stamina", defs.IntegerStatValue(1))
	assist := ActionExecutionRequest{CharacterID: "runner", ActionID: "operate", ModeID: "assisted", SourceID: "tool-a"}
	out, err := ExecuteRulesetAction(ss, scene.ID, member, assist, &deterministicDiceRNG{values: []int{0}, failAt: -1})
	if err != nil || len(out.Payment) != 1 || out.Payment[0].Field != "stat.time.current" {
		t.Fatalf("wrong automatic alternative: %+v %v", out, err)
	}
	ss.CombatSceneID = ""
	if _, err := ExecuteRulesetAction(ss, scene.ID, member, assist, nil); !errors.Is(err, errBudgetInsufficient) {
		t.Fatalf("inactive alternative bypassed the price: %v", err)
	}
	ss.CharacterInstances["runner"] = WithStatOverride(changed, "trained", defs.BooleanStatValue(false))
	assertRejected(step, "strenuous", errActionModeInapplicable)
	left := projectedActionMode(t, snapshot(&latest), step, "", "strenuous")
	if left.Applicable == nil || *left.Applicable {
		t.Fatalf("stale applicability: %+v", left)
	}
}

func TestModeRequirementsPreviewAndPayment(t *testing.T) {
	ss, scene, member := movementFixture(t)
	source := strings.Replace(namedModeRules, `when = "source.enabled == true"`, `when = "source.enabled == true"
requirements = [
 {when = "source.effort >= 2", message = "Слишком мало усилия"},
 {when = "stat.trained == false", message = "Только для новичков"},
]`, 1)
	installModeSource(t, ss, source)
	sheet, err := buildCharacterSnapshot(ss, member, "runner", 1, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		item, message string
		stats         bool
	}{{"tool-a", "Слишком мало усилия", false}, {"tool-b", "Только для новичков", true}} {
		mode := projectedActionMode(t, sheet, "operate", tc.item, "assisted")
		if mode.Applicable == nil || !*mode.Applicable || mode.Requirement != tc.message || mode.RequirementUsesStats != tc.stats || mode.Combat != nil || mode.OutsideCombat != nil {
			t.Fatalf("unexpected requirement for %s: %+v", tc.item, mode)
		}
		request := ActionExecutionRequest{CharacterID: "runner", ActionID: "operate", ModeID: "assisted", SourceID: tc.item}
		result, err := ExecuteRulesetAction(ss, scene.ID, member, request, nil)
		if reason := publicBudgetError(err); reason == nil || reason.Error() != tc.message || result.Plan != nil || len(result.Payment) != 0 {
			t.Fatalf("expected refusal before payment for %s: %+v, %v", tc.item, result, err)
		}
	}
	ss.CharacterInstances["runner"] = WithStatOverride(ss.CharacterInstances["runner"], "trained", defs.BooleanStatValue(false))
	updated, err := buildCharacterSnapshot(ss, member, "runner", 1, false, &sheet)
	if err != nil {
		t.Fatal(err)
	}
	mode := projectedActionMode(t, updated, "operate", "tool-b", "assisted")
	if mode.Requirement != "" || mode.OutsideCombat == nil || mode.OutsideCombat.Available == nil || !*mode.OutsideCombat.Available {
		t.Fatalf("requirement did not clear: %+v", mode)
	}
}

func TestNamedActionModeSchemaAndEditor(t *testing.T) {
	for _, replacement := range []string{
		`requirements = []`,
		`requirements = [{when = "stat.trained", message = ""}]`,
		`requirements = [{message = "Missing condition"}]`,
		`requirements = [{when = "stat.trained", message = "No", other = true}]`,
		`requirements = [{when = "target.stat.trained", message = "No"}]`,
		`requirements = [{when = "stat.time", message = "No"}]`,
		`requirements = [{when = "1d6 > 1", message = "No"}]`,
		"when = \"1d6 > 1\"", "when = \"target.stat.trained\"", "when = \"roll > 1\"",
		"when = \"var.trained\"", "when = \"stat.missing\"", "when = \"stat.time\"", "roll = \"1d6\"",
	} {
		source := strings.Replace(namedModeRules, `when = "actor.stat.trained == true"`, replacement, 1)
		if _, err := ParseRulesetTOML([]byte(source)); err == nil {
			t.Errorf("accepted %s in a mode", replacement)
		}
	}
	for _, replacement := range []string{
		"", "cost = []", "cost = {missing = 1}", `cost = {time = "target.stat.time"}`,
	} {
		source := strings.Replace(namedModeRules, `cost = {time = 1}`, replacement, 1)
		if _, err := ParseRulesetTOML([]byte(source)); err == nil {
			t.Errorf("accepted invalid mode price %q", replacement)
		}
	}
	source := strings.Replace(namedModeRules, `message = "Progress"`, "cost = {time = 1}\nmessage = \"Progress\"", 1)
	if _, err := ParseRulesetTOML([]byte(source)); err == nil {
		t.Fatal("accepted a base price and named modes together")
	}
	rs, err := ParseRulesetTOML([]byte(namedModeRules))
	if err != nil {
		t.Fatal(err)
	}
	ss := &Session{Ruleset: rs, CombatSettings: maptools.CombatSettings{Costs: map[string]map[string]float64{"travel.step": {}}}}
	if err := validateCombatSettings(ss, ss.CombatSettings); err == nil {
		t.Fatal("accepted a campaign override for a named mode action")
	}
	raw := `{ normal = { name = "New name", cost = { time = 1 } } }`
	edited, err := compileMechanicEdits(rs, []mechanicDefinitionEdit{{
		Kind: "action", ID: "travel.step", Fields: []mechanicFieldEdit{{Path: []string{"modes"}, Value: &raw}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	exported, err := ExportRulesetSnapshotTOML(edited)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := ParseRulesetTOML(exported)
	if err != nil {
		t.Fatal(err)
	}
	mode, err := imported.actionPlans["travel.step"].mode("normal")
	if err != nil || mode.name != "New name" {
		t.Fatalf("mode lost in editing/export: %+v %v", mode, err)
	}
}

func namedModeCommandFixture(t *testing.T, source string) diceCommandFixture {
	t.Helper()
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installModeSource(t, f.session, source)
	delete(f.session.CharacterSources, f.characterID)
	f.session.CharacterInstances["runner"] = WithResourceCurrent(f.session.CharacterInstances["runner"], "stamina", defs.IntegerStatValue(1))
	for _, scene := range []*Scene{f.sceneA, f.sceneB} {
		for id, token := range scene.Tokens {
			token.CharacterInstanceID = "runner"
			scene.Tokens[id] = token
		}
		scene.rebuildRuntime()
	}
	rebuildCharacterReferences(f.session)
	return f
}

func TestModeRequirementPlayerRejectionAndReplay(t *testing.T) {
	source := strings.Replace(namedModeRules, `[action.operate.modes.manual]
name = "Manual"
cost = {stamina = 0.5}`, `modes.manual = { name = "Manual", requirements = [
 {when = "stat.stamina.current >= 2", message = "Восстановите силы"}
], cost = {stamina = 0.5} }`, 1)
	f := namedModeCommandFixture(t, source)
	conn := actionConnection(t, f, f.alice)
	defer conn.Close()
	request := ActionExecutionRequest{CharacterID: "runner", ActionID: "operate", ModeID: "manual"}
	command := actionCommandWire{Type: "actionExecute", Client: "test", Seq: 1, SceneID: f.sceneA.ID, Action: &request}
	for i := 0; i < 2; i++ {
		sendCommand(t, conn, command)
		if issue := ackError(t, read(t, conn, "ack")); issue != "Восстановите силы" {
			t.Fatalf("attempt %d: unexpected public reason %q", i, issue)
		}
	}
}

func TestNamedActionModeConcurrentLastResource(t *testing.T) {
	f := namedModeCommandFixture(t, namedModeRules)
	first, second := actionConnection(t, f, f.alice), actionConnection(t, f, f.alice)
	defer first.Close()
	defer second.Close()
	bob := actionConnection(t, f, f.bob)
	defer bob.Close()
	request := ActionExecutionRequest{CharacterID: "runner", ActionID: "operate", ModeID: "manual"}
	command := actionCommandWire{Type: "actionExecute", Client: "test", Seq: 1, SceneID: f.sceneA.ID, Action: &request}
	sendCommand(t, bob, command)
	if issue := ackError(t, read(t, bob, "ack")); issue == "" {
		t.Fatal("uncontrolled actor executed the mode")
	}
	sendCommand(t, first, command)
	other := command
	other.Client = "other"
	sendCommand(t, second, other)
	accepted, rejected := 0, 0
	for _, ack := range []map[string]json.RawMessage{read(t, first, "ack"), read(t, second, "ack")} {
		var reason string
		if err := json.Unmarshal(ack["error"], &reason); err != nil {
			t.Fatal(err)
		}
		if reason == errBudgetInsufficient.Error() {
			rejected++
			continue
		}
		var event ActionEvent
		if reason != "" || json.Unmarshal(ack["action"], &event) != nil || event.ModeID != "manual" {
			t.Fatalf("unexpected action receipt: %s", ack)
		}
		accepted++
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if accepted != 1 || rejected != 1 || f.session.ActionRevision != 1 || f.rng.next != 1 ||
		f.session.CharacterInstances["runner"].ResourceCurrent["stamina"].Integer() != 0 ||
		f.session.ActionHistory[0].ModeID != "manual" {
		t.Fatal("last resource was not charged exactly once or the mode was not journaled")
	}
}
