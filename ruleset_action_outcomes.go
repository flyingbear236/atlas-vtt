package main

import (
	"fmt"
	"regexp"
)

const (
	maxBranchOutcomes      = 64
	maxOutcomeMessageBytes = 2 << 10
	maxActionOutcomeBytes  = 8 << 10
)

var actionOutcomeColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ActionOutcome is the authored presentation of one resolved branch.
type ActionOutcome struct {
	StepID  string `json:"stepId"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color,omitempty"`
	Message string `json:"message,omitempty"`
}

type actionOutcomeCase struct {
	outcome ActionOutcome
	next    int
	when    *Expression
	message *actionMessage
}

type actionOutcomeSpec struct {
	compiled  actionOutcomeCase
	condition string
	message   string
}

func (s actionOutcomeSpec) path(index int) string {
	if s.condition == "" {
		return "otherwise."
	}
	return fmt.Sprintf("cases.%d.", index)
}

func parseNamedBranch(table map[string]any, indices map[string]int, index int) ([]actionOutcomeSpec, error) {
	cases, err := actionStepTableList(table["cases"], maxBranchOutcomes-1)
	if err != nil {
		return nil, fmt.Errorf("cases: %w", err)
	}
	fallback, ok := table["otherwise"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("a conditional branch requires an otherwise outcome")
	}
	specs := make([]actionOutcomeSpec, 0, len(cases)+1)
	seen := map[string]bool{}
	add := func(fields map[string]any, requiredWhen bool) error {
		spec, err := parseOutcomeSpec(fields, indices, index, requiredWhen)
		if err != nil {
			return err
		}
		id := spec.compiled.outcome.ID
		if seen[id] {
			return fmt.Errorf("duplicate outcome %q", id)
		}
		seen[id] = true
		specs = append(specs, spec)
		return nil
	}
	for i, entry := range cases {
		if err := add(entry, true); err != nil {
			return nil, fmt.Errorf("cases.%d: %w", i, err)
		}
	}
	if err := add(fallback, false); err != nil {
		return nil, fmt.Errorf("otherwise: %w", err)
	}
	return specs, nil
}

func parseOutcomeSpec(fields map[string]any, indices map[string]int, index int, requiredWhen bool) (actionOutcomeSpec, error) {
	var spec actionOutcomeSpec
	allowed := "id name color message next"
	if requiredWhen {
		allowed += " when"
	}
	if err := checkStepFields(fields, allowed); err != nil {
		return spec, err
	}
	var err error
	if requiredWhen {
		spec.condition, err = rulesetString(fields, "when", true)
		if err != nil {
			return spec, err
		}
	}
	o := &spec.compiled.outcome
	o.ID, _ = fields["id"].(string)
	if validateID(o.ID) != nil || len(o.ID) > maxStepValueSize {
		return spec, fmt.Errorf("invalid outcome id")
	}
	o.Name, err = rulesetString(fields, "name", true)
	if err != nil {
		return spec, err
	}
	if err := validateText("name", o.Name, MaxDefinitionNameRunes, false); err != nil {
		return spec, err
	}
	o.Color, err = rulesetString(fields, "color", false)
	if err != nil {
		return spec, err
	}
	if _, exists := fields["color"]; exists && !actionOutcomeColorPattern.MatchString(o.Color) {
		return spec, fmt.Errorf("color must use #RRGGBB")
	}
	spec.message, err = rulesetString(fields, "message", false)
	if err != nil {
		return spec, err
	}
	if len(spec.message) > maxOutcomeMessageBytes {
		return spec, fmt.Errorf("outcome message exceeds %d bytes", maxOutcomeMessageBytes)
	}
	spec.compiled.next, err = nextActionStep(fields["next"], indices, index)
	return spec, err
}

func actionOutcomeSize(outcomes []ActionOutcome) int {
	size := 0
	for _, o := range outcomes {
		size += len(o.StepID) + len(o.ID) + len(o.Name) + len(o.Color) + len(o.Message)
	}
	return size
}

func validActionOutcomes(outcomes []ActionOutcome) bool {
	if len(outcomes) > maxActionSteps || actionOutcomeSize(outcomes) > maxActionOutcomeBytes {
		return false
	}
	for _, o := range outcomes {
		if validateID(o.StepID) != nil || validateID(o.ID) != nil || len(o.ID) > maxStepValueSize ||
			validateText("name", o.Name, MaxDefinitionNameRunes, false) != nil ||
			o.Color != "" && !actionOutcomeColorPattern.MatchString(o.Color) || len(o.Message) > maxOutcomeMessageBytes {
			return false
		}
	}
	return true
}

func (r *actionExecution) selectNamedOutcome(progress *actionProgress, step actionStep) (int, error) {
	for _, branch := range step.outcomes {
		if branch.when != nil {
			match, err := r.frame.Evaluate(branch.when)
			if err != nil {
				return -1, err
			}
			if !match.flag {
				continue
			}
		}
		if err := r.callContext.recordResult(); err != nil {
			return -1, err
		}
		outcome := branch.outcome
		outcome.StepID = step.id
		progress.Results[step.id] = actionStepValue{Type: exprText, Text: outcome.ID}
		r.frame.Bindings[rulesetPath([]string{"result", step.id})] = outcome.ID
		if branch.message != nil && !r.skip(step.id+".message", branch.message.usesTarget) {
			text, err := branch.message.render(r.frame, maxOutcomeMessageBytes)
			if err != nil {
				return -1, err
			}
			outcome.Message = text
		}
		progress.Outcomes = append(progress.Outcomes, outcome)
		if actionOutcomeSize(progress.Outcomes) > maxActionOutcomeBytes {
			return -1, fmt.Errorf("action outcomes exceed %d bytes", maxActionOutcomeBytes)
		}
		r.result.Outcomes = append(r.result.Outcomes, outcome)
		r.appendTraceStep(ActionTraceStep{Kind: "branch", Name: step.id, Result: outcome.ID})
		return branch.next, nil
	}
	return -1, fmt.Errorf("no outcome matched")
}
