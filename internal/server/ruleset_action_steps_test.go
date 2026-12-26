package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
)

const namedOutcomeRules = `
[action.balance]
name = "Удержать равновесие"
target = "select(character)"
steps = [
  {id = "target", kind = "target", next = "check"},
  {id = "check", kind = "roll", name = "Проверка", formula = "1d20", next = "outcome"},
  {id = "outcome", kind = "branch", cases = [
    {id = "slip", when = "result.check <= 2", name = "Поскользнуться", color = "#AA66CC", animation = "miss", message = "Выпало {result.check}, выбран исход {result.outcome}", next = "effect"},
    {id = "waver", when = "result.check < target.stat.ac", name = "Пошатнуться", color = "#BBAA44", next = "effect"}
  ], otherwise = {id = "steady", name = "Устоять", color = "#44AA77", next = "effect"}},
  {id = "effect", kind = "roll", name = "Последствия", formula = "1d4 + if(result.outcome == 'slip', 2, 0)", next = "apply"},
  {id = "apply", kind = "apply", message = "Сохранён исход {result.outcome}", next = "done"},
  {id = "done", kind = "finish"}
]
`

func installNamedOutcomeRules(t *testing.T, ss *Session) {
	t.Helper()
	rs, err := ParseRulesetTOML([]byte(executorRules + namedOutcomeRules))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	ss.CharacterInstances["hero"] = WithActionAdded(ss.CharacterInstances["hero"], "balance")
}

func TestNamedOutcomeChoosesFirstMatchAndSurvivesContinuation(t *testing.T) {
	ss, member := executorSession(t)
	installNamedOutcomeRules(t, ss)
	ss.CombatSettings.ActionRollMode = "manual"
	rng := &deterministicDiceRNG{values: []int{0, 0}, failAt: -1}
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "balance", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	start, err := ExecuteRulesetAction(ss, "arena", member, req, rng)
	if err != nil || start.progress.StepID != "check" || rng.next != 0 {
		t.Fatalf("unexpected start: %+v %v", start, err)
	}
	chosen, err := executeActionTransition(ss, "arena", member, req, rng, start.progress, &actionStepRequest{StepID: "check"})
	want := ActionOutcome{StepID: "outcome", ID: "slip", Name: "Поскользнуться", Color: "#AA66CC", Animation: "miss", Message: "Выпало 1, выбран исход slip"}
	if err != nil || chosen.progress.StepID != "effect" || len(chosen.Outcomes) != 1 || chosen.Outcomes[0] != want ||
		chosen.progress.Results["outcome"].Text != "slip" || rng.next != 1 {
		t.Fatalf("first matching outcome: %+v %v", chosen, err)
	}
	data, err := json.Marshal(chosen.progress)
	if err != nil {
		t.Fatal(err)
	}
	var restored actionProgress
	if err := json.Unmarshal(data, &restored); err != nil || len(restored.Outcomes) != 1 || restored.Outcomes[0] != want {
		t.Fatalf("lost persisted outcome: %+v %v", restored.Outcomes, err)
	}
	finished, err := executeActionTransition(ss, "arena", member, req, rng, &restored, &actionStepRequest{StepID: "effect"})
	if err != nil || finished.Roll.Total != 3 || finished.progress.Status != "completed" ||
		len(finished.Outcomes) != 0 || len(finished.Messages) != 1 || finished.Messages[0] != "Сохранён исход slip" || rng.next != 2 {
		t.Fatalf("outcome was lost or replayed: %+v %v", finished, err)
	}
}

func TestNamedOutcomeUsesFallbackAutomatically(t *testing.T) {
	ss, member := executorSession(t)
	installNamedOutcomeRules(t, ss)
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "balance", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	for _, tc := range []struct {
		draw      int
		id, color string
	}{{8, "waver", "#BBAA44"}, {19, "steady", "#44AA77"}} {
		rng := &deterministicDiceRNG{values: []int{tc.draw, 0}, failAt: -1}
		result, err := ExecuteRulesetAction(ss, "arena", member, req, rng)
		if err != nil || len(result.Outcomes) != 1 || result.Outcomes[0].ID != tc.id || result.Outcomes[0].Color != tc.color || rng.next != 2 {
			t.Fatalf("unexpected automatic outcome for %d: %+v %v", tc.draw, result, err)
		}
	}
}

func TestNamedOutcomeCompilerAcceptsManyAndRejectsInvalidCases(t *testing.T) {
	for _, edit := range []struct{ old, bad string }{
		{`color = "#AA66CC"`, `color = "aaaaddvcv"`},
		{`animation = "miss"`, `animation = "unknown"`},
		{`animation = "miss"`, `animation = true`},
		{`id = "steady"`, `id = "slip"`},
		{`otherwise = {id = "steady"`, `otherwise = {when = "true", id = "steady"`},
		{`when = "result.check <= 2"`, `when = "result.outcome == 'slip'"`},
		{`when = "result.check <= 2"`, `when = "1d6 > 1"`},
		{`when = "result.check <= 2"`, `when = "result.check"`},
		{`выбран исход {result.outcome}`, `выбран исход {result.effect}`},
		{`kind = "branch", cases`, `kind = "branch", formula = "true", cases`},
	} {
		text := strings.Replace(namedOutcomeRules, edit.old, edit.bad, 1)
		if _, err := ParseRulesetTOML([]byte(executorRules + text)); err == nil {
			t.Errorf("accepted %s", edit.bad)
		}
	}
	var cases []string
	for i := 0; i < maxBranchOutcomes; i++ {
		cases = append(cases, fmt.Sprintf(`{id="case%d", name="Исход %d", when="false", next="done"}`, i, i))
	}
	source := func(cases []string) []byte {
		return []byte(`[action.many]
name = "Много исходов"
steps = [
 {id = "outcome", kind = "branch", cases = [` + strings.Join(cases, ",") + `], otherwise = {id="fallback", name="Другой исход", next="done"}},
 {id = "done", kind = "finish"}
]`)
	}
	rs, err := ParseRulesetTOML(source(cases[:maxBranchOutcomes-1]))
	if err != nil || len(rs.actionPlans["many"].steps[0].outcomes) != maxBranchOutcomes {
		t.Fatalf("many outcomes did not compile: %v", err)
	}
	if _, err := ParseRulesetTOML(source(cases)); err == nil {
		t.Fatal("accepted too many outcomes in one branch")
	}
	data, err := ExportRulesetSnapshotTOML(rs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseRulesetTOML(data); err != nil {
		t.Fatalf("exported outcomes were invalid: %v", err)
	}
}

func TestAtomicOutcomeOptionalAndUnconditional(t *testing.T) {
	ss, member := executorSession(t)
	rs, err := ParseRulesetTOML([]byte(executorRules + `
[action.no_outcome]
message = "Done"
[action.single_outcome]
outcomes = [{id="done", name="Done", animation="miss"}]
[action.optional_outcome]
outcomes = [{id="rare", name="Rare", when="false"}]
`))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	for _, tc := range []struct{ action, want string }{{"no_outcome", ""}, {"single_outcome", "done"}, {"optional_outcome", ""}} {
		ss.CharacterInstances["hero"] = WithActionAdded(ss.CharacterInstances["hero"], tc.action)
		r, err := ExecuteRulesetAction(ss, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: tc.action}, &deterministicDiceRNG{failAt: 0})
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			if len(r.Outcomes) != 0 {
				t.Fatal(r.Outcomes)
			}
		} else if len(r.Outcomes) != 1 || r.Outcomes[0].ID != tc.want || r.Outcomes[0].Animation != "miss" {
			t.Fatal(r.Outcomes)
		}
	}
}

const stagedRules = `
[stat.effort_step]
name = "Усилие"
default = 1
resource = true

[action.sequence]
name = "Серия"
target = "select(character)"
modes.standard = { name = "Обычный", cost = { effort_step = 1 } }
steps = [
  { id = "target", kind = "target", next = "hit" },
  { id = "hit", kind = "roll", name = "Попадание", formula = "1d20 + stat.effort_step.current", next = "outcome" },
  { id = "outcome", kind = "branch", cases = [{ id = "hit", name = "Попадание", when = "result.hit >= 12", next = "damage" }], otherwise = { id = "miss", name = "Промах", next = "miss" } },
  { id = "damage", kind = "roll", name = "Урон", formula = "1d4 + if(result.hit >= 20, 4, 0)", next = "apply" },
  { id = "apply", kind = "apply", apply = { path = "target.stat.hp.current", formula = "value - result.damage" }, next = "done" },
  { id = "miss", kind = "apply", message = "Промах", next = "done" },
  { id = "done", kind = "finish" }
]

[action.contest]
name = "Проверка цели"
target = "select(character)"
steps = [
  { id = "target", kind = "target", next = "check" },
  { id = "check", kind = "roll", name = "Проверка", formula = "1d20", next = "damage" },
  { id = "damage", kind = "calculate", type = "number", formula = "if(result.check >= target.stat.ac, floor(5 / 2), 5)", next = "apply" },
  { id = "apply", kind = "apply", apply = { path = "target.stat.hp.current", formula = "value - result.damage" }, next = "done" },
  { id = "done", kind = "finish" }
]

[action.work]
name = "Работа"
steps = [
  { id = "pick", kind = "choice", name = "Выберите направление", options = [{ id = "left", name = "Налево", next = "tell" }, { id = "right", name = "Направо", next = "tell" }] },
  { id = "tell", kind = "apply", message = "Выбор {result.pick}", next = "done" },
  { id = "done", kind = "finish" }
]
`

func installActionSteps(t *testing.T, ss *Session) {
	t.Helper()
	rs, err := ParseRulesetTOML([]byte(executorRules + stagedRules))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	hero := ss.CharacterInstances["hero"]
	for _, action := range []string{"sequence", "contest", "work"} {
		hero = WithActionAdded(hero, action)
	}
	ss.CharacterInstances["hero"] = hero
}

func TestActionStepsPayOnceAndReuseRolls(t *testing.T) {
	for _, tc := range []struct {
		name        string
		draws       []int
		damage      int64
		wantFurther bool
	}{
		{"critical", []int{19, 1}, 6, true},
		{"miss", []int{0}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ss, member := executorSession(t)
			installActionSteps(t, ss)
			req := ActionExecutionRequest{CharacterID: "hero", ActionID: "sequence", ModeID: "standard",
				Target: &ActionInstanceRef{CharacterID: "goblin"}}
			autoRNG := &deterministicDiceRNG{values: tc.draws, failAt: -1}
			auto, err := ExecuteRulesetAction(ss, "arena", member, req, autoRNG)
			if err != nil || auto.progress.Status != "completed" || len(auto.Payment) != 1 || autoRNG.next != len(tc.draws) {
				t.Fatalf("automatic execution: %+v %v", auto, err)
			}
			ss.CombatSettings.ActionRollMode = "manual"
			rng := &deterministicDiceRNG{values: tc.draws, failAt: -1}
			if _, err := ExecuteRulesetAction(ss, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "sequence"}, rng); !errors.Is(err, errActionTargetNeeded) {
				t.Fatalf("start did not require a target: %v", err)
			}
			begin, err := ExecuteRulesetAction(ss, "arena", member, req, rng)
			if err != nil || begin.progress.StepID != "hit" || len(begin.Payment) != 1 || rng.next != 0 {
				t.Fatalf("manual start: %+v %v", begin, err)
			}
			ss.CharacterInstances["hero"] = begin.Plan.replacements["hero"]
			if _, err := ExecuteRulesetAction(ss, "arena", member, req, rng); !errors.Is(err, errBudgetInsufficient) {
				t.Fatalf("second start should be unaffordable: %v", err)
			}
			resume := func(current *actionProgress) ActionExecutionResult {
				t.Helper()
				out, err := executeActionTransition(ss, "arena", member, req, rng, current, &actionStepRequest{StepID: current.StepID, Version: current.Version})
				if err != nil || len(out.Payment) != 0 {
					t.Fatalf("continuation: %+v %v", out, err)
				}
				return out
			}
			current := resume(begin.progress)
			if tc.wantFurther {
				if current.progress.Status != "waiting" || current.progress.StepID != "damage" || rng.next != 1 {
					t.Fatalf("expected second roll: %+v", current)
				}
				data, err := json.Marshal(current.progress)
				if err != nil {
					t.Fatal(err)
				}
				var restored actionProgress
				if err := json.Unmarshal(data, &restored); err != nil {
					t.Fatal(err)
				}
				// Another committed change to the same target precedes the final write.
				ss.CharacterInstances["goblin"] = WithResourceCurrent(ss.CharacterInstances["goblin"], "hp", defs.IntegerStatValue(25))
				current = resume(&restored)
				if got := current.Plan.replacements["goblin"].ResourceCurrent["hp"].Integer(); got != 25-tc.damage {
					t.Fatalf("write used stale HP: %d", got)
				}
			} else if current.Plan != nil {
				t.Fatal("miss should have no changes")
			}
			if current.progress.Status != "completed" || rng.next != autoRNG.next ||
				fmt.Sprint(current.progress.Rolls) != fmt.Sprint(auto.progress.Rolls) {
				t.Fatalf("rolls differ between modes: %+v / %+v", current.progress.Rolls, auto.progress.Rolls)
			}
		})
	}
}

func TestActionStepsOneRollAndRequiredChoice(t *testing.T) {
	ss, member := executorSession(t)
	installActionSteps(t, ss)
	for _, tc := range []struct {
		draw   int
		damage int64
	}{{19, 2}, {0, 5}} {
		rng := &deterministicDiceRNG{values: []int{tc.draw}, failAt: -1}
		req := ActionExecutionRequest{CharacterID: "hero", ActionID: "contest", Target: &ActionInstanceRef{CharacterID: "goblin"}}
		out, err := ExecuteRulesetAction(ss, "arena", member, req, rng)
		if err != nil || rng.next != 1 || out.Plan.replacements["goblin"].ResourceCurrent["hp"].Integer() != 27-tc.damage {
			t.Fatalf("contest draw %d: %+v %v", tc.draw, out, err)
		}
	}
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "work"}
	waiting, err := ExecuteRulesetAction(ss, "arena", member, req, nil)
	if err != nil || waiting.progress.Status != "waiting" || waiting.Roll != nil || waiting.Plan != nil {
		t.Fatalf("automatic mode must await a human choice: %+v %v", waiting, err)
	}
	result, err := executeActionTransition(ss, "arena", member, req, nil, waiting.progress, &actionStepRequest{ChoiceID: "right"})
	if err != nil || result.progress.Status != "completed" || len(result.Messages) != 1 || result.Messages[0] != "Выбор right" {
		t.Fatalf("selected outcome: %+v %v", result, err)
	}
}

func TestActionStepCompilerRejectsInvalidGraphAndContext(t *testing.T) {
	for _, tc := range []struct{ old, invalid string }{
		{`next = "outcome"`, `next = "hit"`},
		{`next = "outcome"`, `next = "absent"`},
		{`value - result.damage`, `value - result.done`},
		{`message = "Промах"`, `message = "{result.damage}"`},
		{`when = "result.hit >= 12"`, `when = "1"`},
		{`floor(5 / 2), 5)`, `floor(5 / 2), 1d6)`},
		{`id = "miss", kind = "apply"`, `id = "damage", kind = "apply"`},
	} {
		text := strings.Replace(stagedRules, tc.old, tc.invalid, 1)
		if _, err := ParseRulesetTOML([]byte(executorRules + text)); err == nil {
			t.Errorf("accepted %s", tc.invalid)
		}
	}
	var oversized []string
	for i := 0; i <= maxActionSteps; i++ {
		oversized = append(oversized, fmt.Sprintf(`{id="step%d",kind="finish"}`, i))
	}
	if _, err := ParseRulesetTOML([]byte("[action.too_many]\nsteps=[" + strings.Join(oversized, ",") + "]")); err == nil {
		t.Fatal("accepted oversized plan")
	}
}

func TestActionStepCommandReplayCancelAndTurn(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	installActionSteps(t, f.session)
	f.session.CombatSettings.ActionRollMode = "manual"
	f.server.mu.Unlock()
	owner := actionConnection(t, f, f.alice)
	defer owner.Close()
	stranger := actionConnection(t, f, f.bob)
	defer stranger.Close()
	begin := actionCommandWire{Type: "actionExecute", Client: "staged", Seq: 1, SceneID: f.sceneA.ID,
		Action: &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "sequence", Target: &ActionInstanceRef{CharacterID: "goblin"}, ModeID: "standard"}}
	sendCommand(t, owner, begin)
	start := actionACK(t, owner, false)
	if start.WorkflowState != "waiting" || start.WorkflowID == "" {
		t.Fatalf("waiting event: %+v", start)
	}
	owner.Close()
	owner = actionConnection(t, f, f.alice)
	defer owner.Close()
	step := actionCommandWire{Type: "actionExecute", Client: "staged", Seq: 2, SceneID: f.sceneA.ID,
		ActionStep: &actionStepRequest{ExecutionID: start.WorkflowID, StepID: "hit", Version: 1}}
	foreign := step
	foreign.Seq = 1
	sendCommand(t, stranger, foreign)
	if raw := read(t, stranger, "ack"); string(raw["error"]) == "\"\"" {
		t.Fatal("foreign member continued the action")
	}
	// Cancel after payment and replay the response under the same reliable sequence.
	step.ActionStep.Cancel = true
	sendCommand(t, owner, step)
	cancel := actionACK(t, owner, false)
	sendCommand(t, owner, step)
	replay := actionACK(t, owner, true)
	if cancel.WorkflowState != "cancelled" || cancel.ExecutionID != replay.ExecutionID || cancel.WorkflowID != start.WorkflowID {
		t.Fatalf("cancel replay: %+v / %+v", cancel, replay)
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(f.session.PendingActions) != 0 || f.rng.next != 0 || f.session.CharacterInstances["hero"].ResourceCurrent["effort_step"].Integer() != 0 {
		t.Fatal("cancellation lost the payment or ran a roll")
	}
	pending := &actionProgress{Deadline: time.Now().Add(time.Minute), OwnerID: "alice", SceneID: f.sceneA.ID,
		Request: *begin.Action, Definition: f.session.RegistryRevision, InCombat: true, TurnID: "old"}
	f.session.CombatSceneID = f.sceneA.ID
	f.sceneA.Initiative.TurnID = "new"
	if got := actionProgressInvalid(f.session, pending, time.Now()); got != "Ход или режим боя изменился" {
		t.Fatalf("old turn remained usable: %q", got)
	}
	pending.TurnID = "new"
	pending.Request.SourceID = "blade"
	actor := f.session.CharacterInstances["hero"]
	actor.Inventory = nil
	f.session.CharacterInstances["hero"] = actor
	if got := actionProgressInvalid(f.session, pending, time.Now()); got != "Источник действия недоступен" {
		t.Fatalf("a removed source remained usable: %q", got)
	}
}

func TestActionStepFailureAfterPaymentEndsExecution(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installActionSteps(t, f.session)
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.failAt = 0
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members["alice"]}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "sequence", Target: &ActionInstanceRef{CharacterID: "goblin"}, ModeID: "standard"}
	cmd := Command{SceneID: p.sceneID, Action: &req, Seq: 1}
	begin, err := f.server.prepareAction(f.session, p, cmd, "alice:steps", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	begin.apply(f.session)
	cmd.Action, cmd.Seq = nil, 2
	cmd.ActionStep = &actionStepRequest{ExecutionID: begin.progress.ID, StepID: "hit", Version: 2}
	if _, err := f.server.prepareAction(f.session, p, cmd, "alice:steps", strings.Repeat("b", 64)); !errors.Is(err, errActionStepStale) {
		t.Fatalf("stale continuation reached the roll: %v", err)
	}
	cmd.ActionStep.Version = 1
	stop, err := f.server.prepareAction(f.session, p, cmd, "alice:steps", strings.Repeat("b", 64))
	if err != nil || stop.plan != nil || stop.progress.Status != "interrupted" {
		t.Fatalf("unexpected failed transition: %+v %v", stop, err)
	}
	stop.apply(f.session)
	if len(f.session.PendingActions) != 0 || f.session.CharacterInstances["hero"].ResourceCurrent["effort_step"].Integer() != 0 {
		t.Fatal("failure restored the payment or left the execution pending")
	}
}
