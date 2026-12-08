package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const namedOutcomeRules = `
[action.balance]
name = "Удержать равновесие"
target = "select(character)"
steps = [
  {id = "target", kind = "target", next = "check"},
  {id = "check", kind = "roll", name = "Проверка", formula = "1d20", next = "outcome"},
  {id = "outcome", kind = "branch", cases = [
    {id = "slip", when = "result.check <= 2", name = "Поскользнуться", color = "#AA66CC", message = "Выпало {result.check}, выбран исход {result.outcome}", next = "effect"},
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
	want := ActionOutcome{StepID: "outcome", ID: "slip", Name: "Поскользнуться", Color: "#AA66CC", Message: "Выпало 1, выбран исход slip"}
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
outcomes = [{id="done", name="Done"}]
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
		} else if len(r.Outcomes) != 1 || r.Outcomes[0].ID != tc.want {
			t.Fatal(r.Outcomes)
		}
	}
}
