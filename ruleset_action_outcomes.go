package main

import (
	"fmt"
	"regexp"
	"strings"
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
	outcome      ActionOutcome
	next         int
	when         *Expression
	message      *actionMessage
	consequences actionConsequences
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
	if validateID(o.ID) != nil || strings.Contains(o.ID, "/") || len(o.ID) > maxStepValueSize {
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
	if indices != nil {
		spec.compiled.next, err = nextActionStep(fields["next"], indices, index)
	}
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
	for i := range step.outcomes {
		branch := step.outcomes[i]
		match, _, err := r.matchesOutcome(step.id, &branch, step.id+"."+branch.outcome.ID+".")
		if err != nil {
			return -1, err
		}
		if !match {
			continue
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

// Atomic outcomes share the workflow outcome identity and presentation. A missing
// when is an optional final fallback; no matching case is a valid empty outcome.
const atomicOutcomeStep = "action"

func atomicOutcomePath(i int) string { return fmt.Sprintf("outcomes.%d.", i) }
func parseAtomicOutcomes(raw any) ([]actionOutcomeSpec, []map[string]any, error) {
	if raw == nil {
		return nil, nil, nil
	}
	if list, ok := raw.([]any); ok && len(list) == 0 {
		return nil, nil, nil
	}
	tables, err := actionStepTableList(raw, maxBranchOutcomes)
	if err != nil {
		return nil, nil, err
	}
	specs := make([]actionOutcomeSpec, 0, len(tables))
	seen := map[string]bool{}
	for i, fields := range tables {
		if err := checkStepFields(fields, "id name color when message apply grant consume area door"); err != nil {
			return nil, nil, err
		}
		meta := map[string]any{}
		for _, key := range []string{"id", "name", "color", "when"} {
			if v, ok := fields[key]; ok {
				meta[key] = v
			}
		}
		_, conditional := meta["when"]
		if !conditional && i != len(tables)-1 {
			return nil, nil, fmt.Errorf("unconditional outcome must be last")
		}
		spec, err := parseOutcomeSpec(meta, nil, 0, conditional)
		if err != nil {
			return nil, nil, fmt.Errorf("outcomes.%d: %w", i, err)
		}
		id := spec.compiled.outcome.ID
		if seen[id] {
			return nil, nil, fmt.Errorf("duplicate outcome %q", id)
		}
		seen[id] = true
		spec.compiled.outcome.StepID = atomicOutcomeStep
		specs = append(specs, spec)
	}
	return specs, tables, nil
}

// Both action forms publish the same stable step/outcome pair.
func outcomeKey(step, id string) string { return step + "/" + id }

type objectOutcomeOption struct {
	ActionOutcome
	Conditional bool   `json:"conditional"`
	Formula     string `json:"formula,omitempty"`
}

func newObjectOutcomeOption(o ActionOutcome, condition *Expression) objectOutcomeOption {
	option := objectOutcomeOption{ActionOutcome: o, Conditional: condition != nil}
	if condition != nil {
		option.Formula = condition.traceFormula
	}
	return option
}

func (a compiledAction) objectOutcomeOptions() []objectOutcomeOption {
	var out []objectOutcomeOption
	for _, b := range a.outcomes {
		out = append(out, newObjectOutcomeOption(b.outcome, b.when))
	}
	for _, step := range a.steps {
		for _, b := range step.outcomes {
			o := b.outcome
			o.StepID = step.id
			out = append(out, newObjectOutcomeOption(o, b.when))
		}
	}
	return out
}
func (a compiledAction) atomicConsequenceBlocks() []actionConsequences {
	out := []actionConsequences{a.direct}
	for _, b := range a.outcomes {
		out = append(out, b.consequences)
	}
	return out
}
func (a compiledAction) consequenceBlocks() []actionConsequences {
	out := a.atomicConsequenceBlocks()
	for _, step := range a.steps {
		if step.kind == "apply" {
			out = append(out, step.consequences)
		}
	}
	return out
}

func (r *actionExecution) matchesOutcome(step string, b *actionOutcomeCase, prefix string) (bool, bool, error) {
	program := b.when
	if r.objectInteraction != nil && b.when != nil {
		reaction := r.objectInteraction.Reactions[r.result.ActionID]
		if formula := reaction.Conditions[outcomeKey(step, b.outcome.ID)]; formula != "" {
			root, err := parseExpression(formula)
			if err != nil {
				return false, false, err
			}
			resolve := func(path []string) (exprType, error) {
				address := rulesetPath(path)
				if local := r.frame.Locals[address]; local != nil {
					return local.Type, nil
				}
				raw, ok := expressionBinding(r.frame.Bindings, address, path)
				if !ok && path[0] == "stat" {
					raw, ok = expressionBinding(r.frame.Bindings, "actor."+address, append([]string{"actor"}, path...))
				}
				if !ok && path[0] == "actor" && len(path) > 2 && path[1] == "stat" {
					raw, ok = expressionBinding(r.frame.Bindings, rulesetPath(path[1:]), path[1:])
				}
				if !ok {
					return "", fmt.Errorf("unknown object condition reference %q", address)
				}
				v, err := exprScalar(raw)
				return v.typ, err
			}
			program, err = checkExpression(root, resolve, false)
			if err != nil {
				return false, false, err
			}
			if !exprFits(program.Type, exprBool) {
				return false, false, fmt.Errorf("object condition must be boolean")
			}
			program.Type = exprBool
			program.traceName = prefix + "when"
			program.traceFormula = formula
		}
	}
	if program == nil {
		return true, false, nil
	}
	if r.skip(prefix+"when", program.UsesOptionalTarget) {
		return false, true, nil
	}
	value, err := r.frame.Evaluate(program)
	if err != nil {
		return false, false, err
	}
	if value.typ != exprBool {
		return false, false, fmt.Errorf("outcome condition must be boolean")
	}
	return value.flag, false, nil
}
