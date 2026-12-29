package server

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

const (
	maxBranchOutcomes      = 64
	maxOutcomeMessageBytes = 2 << 10
	maxActionOutcomeBytes  = 8 << 10
	outcomeAnimationMiss   = "miss"
)

var actionOutcomeColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ActionOutcome is the authored presentation of one resolved branch.
type ActionOutcome struct {
	StepID    string `json:"stepId"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Color     string `json:"color,omitempty"`
	Animation string `json:"animation,omitempty"`
	Message   string `json:"message,omitempty"`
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
	allowed := "id name color message animation next"
	if requiredWhen {
		allowed += " when"
	}
	if err := defs.CheckStepFields(fields, allowed); err != nil {
		return spec, err
	}
	var err error
	if requiredWhen {
		spec.condition, err = rulesource.String(fields, "when", true)
		if err != nil {
			return spec, err
		}
	}
	o := &spec.compiled.outcome
	o.ID, _ = fields["id"].(string)
	if defs.ValidateID(o.ID) != nil || strings.Contains(o.ID, "/") || len(o.ID) > maxStepValueSize {
		return spec, fmt.Errorf("invalid outcome id")
	}
	o.Name, err = rulesource.String(fields, "name", true)
	if err != nil {
		return spec, err
	}
	if err := defs.ValidateText("name", o.Name, defs.MaxDefinitionNameRunes, false); err != nil {
		return spec, err
	}
	o.Color, err = rulesource.String(fields, "color", false)
	if err != nil {
		return spec, err
	}
	if _, exists := fields["color"]; exists && !actionOutcomeColorPattern.MatchString(o.Color) {
		return spec, fmt.Errorf("color must use #RRGGBB")
	}
	if v, exists := fields["animation"]; exists {
		if v != outcomeAnimationMiss {
			return spec, fmt.Errorf("animation must be %q", outcomeAnimationMiss)
		}
		o.Animation = outcomeAnimationMiss
	}
	spec.message, err = rulesource.String(fields, "message", false)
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
		size += len(o.StepID) + len(o.ID) + len(o.Name) + len(o.Color) + len(o.Animation) + len(o.Message)
	}
	return size
}

func validActionOutcomes(outcomes []ActionOutcome) bool {
	if len(outcomes) > maxActionSteps || actionOutcomeSize(outcomes) > maxActionOutcomeBytes {
		return false
	}
	for _, o := range outcomes {
		if defs.ValidateID(o.StepID) != nil || defs.ValidateID(o.ID) != nil || len(o.ID) > maxStepValueSize ||
			defs.ValidateText("name", o.Name, defs.MaxDefinitionNameRunes, false) != nil ||
			o.Color != "" && !actionOutcomeColorPattern.MatchString(o.Color) ||
			o.Animation != "" && o.Animation != outcomeAnimationMiss || len(o.Message) > maxOutcomeMessageBytes {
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
		r.frame.Bindings[rulesource.Path([]string{"result", step.id})] = outcome.ID
		// A computational call exposes only its declared output. Its local
		// branches are control flow, not public outcomes.
		if len(r.session.Ruleset.actionPlans[progress.Request.ActionID].returns) != 0 {
			return branch.next, nil
		}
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
		if err := defs.CheckStepFields(fields, "id name color when message animation apply grant remove_effect consume area door"); err != nil {
			return nil, nil, err
		}
		meta := map[string]any{}
		for _, key := range []string{"id", "name", "color", "when", "animation"} {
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
				address := rulesource.Path(path)
				if local := r.frame.Locals[address]; local != nil {
					return local.Type, nil
				}
				raw, ok := expressionBinding(r.frame.Bindings, address, path)
				if !ok && path[0] == "stat" {
					raw, ok = expressionBinding(r.frame.Bindings, "actor."+address, append([]string{"actor"}, path...))
				}
				if !ok && path[0] == "actor" && len(path) > 2 && path[1] == "stat" {
					raw, ok = expressionBinding(r.frame.Bindings, rulesource.Path(path[1:]), path[1:])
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

const (
	maxActionSteps   = 24
	maxActionLocals  = 64 // All declarations, including mutually exclusive paths.
	maxStepChoices   = 8
	maxStepValueSize = 256
)

type actionStepEdge struct {
	place                            *presetPlacement
	id, name, description, condition string
	next                             int
	when                             *Expression
	cost                             [][]actionCostEntry
}

type actionChoiceRule struct {
	role, fallback string
	timeout        time.Duration
}

type actionStep struct {
	reducible                   bool
	impact                      *impactRule
	locals, outputs             []callExpression
	id, kind, name, description string
	conditional                 bool
	liveTargetNeighbor          bool
	liveEffectReads             []string
	next                        int
	edges                       []actionStepEdge
	choice                      *actionChoiceRule
	outcomes                    []actionOutcomeCase
	program                     *Expression
	check                       *rollRule
	rollInfo                    *actionRollInfo
	consequences                actionConsequences
	call                        *actionCall
}

type actionStepDefinition struct {
	actionStep
	fields       map[string]any
	result       exprType
	input        exprType
	available    map[string]exprType
	outcomeSpecs []actionOutcomeSpec
}

func actionStepPrefix(i int) string {
	return fmt.Sprintf("steps.%d.", i)
}

func stepScalarType(raw any) exprType {
	switch raw {
	case "number":
		return exprNumber
	case "boolean":
		return exprBool
	case "text":
		return exprText
	}
	return ""
}

func actionStepTableList(raw any, limit int) ([]map[string]any, error) {
	list, ok := raw.([]any)
	if !ok {
		if tables, ok := raw.([]map[string]any); ok && len(tables) > 0 && len(tables) <= limit {
			return tables, nil
		}
	}
	if !ok || len(list) == 0 || len(list) > limit {
		return nil, fmt.Errorf("requires an array of 1–%d tables", limit)
	}
	tables := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		table, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("entries must be tables")
		}
		tables = append(tables, table)
	}
	return tables, nil
}

func parseStepChoices(raw any, indices map[string]int, index int) ([]actionStepEdge, error) {
	tables, err := actionStepTableList(raw, maxStepChoices)
	if err != nil {
		return nil, err
	}
	edges := make([]actionStepEdge, 0, len(tables))
	seen := map[string]bool{}
	for _, table := range tables {
		if err := defs.CheckStepFields(table, "id name description when cost next place"); err != nil {
			return nil, err
		}
		edge := actionStepEdge{}
		if raw, ok := table["place"]; ok {
			edge.place, err = parsePresetPlacement(raw)
			if err != nil {
				return nil, err
			}
		}
		edge.id, _ = table["id"].(string)
		if err := defs.ValidateID(edge.id); err != nil {
			return nil, fmt.Errorf("choice id: %w", err)
		}
		if len(edge.id) > maxStepValueSize || seen[edge.id] {
			return nil, fmt.Errorf("choice id too long or duplicated")
		}
		seen[edge.id] = true
		edge.name, err = rulesource.String(table, "name", true)
		if err != nil {
			return nil, err
		}
		if err = defs.ValidateText("name", edge.name, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, err
		}
		edge.description, err = rulesource.String(table, "description", false)
		if err != nil {
			return nil, err
		}
		if err := defs.ValidateText("description", edge.description, defs.MaxDefinitionDescriptionRunes, true); err != nil {
			return nil, err
		}
		edge.condition, err = rulesource.String(table, "when", table["when"] != nil)
		if err != nil {
			return nil, err
		}
		if table["cost"] != nil {
			cost, err := parseActionCosts(table["cost"], nil)
			if err != nil || len(cost) != 1 {
				return nil, fmt.Errorf("choice cost requires one resource table")
			}
			for _, entry := range cost[0] {
				if _, dynamic := entry.raw.(string); dynamic {
					return nil, fmt.Errorf("choice cost requires fixed resource amounts")
				}
			}
			edge.cost = cost
		}
		edge.next, err = nextActionStep(table["next"], indices, index)
		if err != nil {
			return nil, err
		}
		edges = append(edges, edge)
	}
	return edges, nil
}

func nextActionStep(raw any, indices map[string]int, index int) (int, error) {
	id, _ := raw.(string)
	next, ok := indices[id]
	if !ok || next <= index {
		return -1, fmt.Errorf("next must reference a later step, got %q", id)
	}
	return next, nil
}

func parseActionSteps(body map[string]any, actions map[string]ActionDefinition) ([]actionStepDefinition, error) {
	for _, key := range []string{"roll", "pool", "outcomes", "var", "apply", "area", "grant", "remove_effect", "consume", "message", "door"} {
		if _, ok := body[key]; ok {
			return nil, fmt.Errorf("%s must be declared in steps for a staged action", key)
		}
	}
	_, returns, err := actionSignature(body)
	if err != nil {
		return nil, err
	}
	tables, err := actionStepTableList(body["steps"], maxActionSteps)
	if err != nil {
		return nil, err
	}
	indices := make(map[string]int, len(tables))
	for i, table := range tables {
		id, _ := table["id"].(string)
		if err := defs.ValidateID(id); err != nil {
			return nil, fmt.Errorf("steps.%d.id: %w", i, err)
		}
		if strings.Contains(id, "/") {
			return nil, fmt.Errorf("steps.%d.id must not contain /", i)
		}
		if _, exists := indices[id]; exists {
			return nil, fmt.Errorf("duplicate step %q", id)
		}
		indices[id] = i
	}
	selector, _ := body["target"].(string)
	first, _ := tables[0]["kind"].(string)
	if strings.HasPrefix(selector, "select(") && first != "target" {
		return nil, fmt.Errorf("selected targets require a first step of kind target")
	}
	inputs := make([]map[string]exprType, len(tables))
	inputs[0] = map[string]exprType{}
	localNames := map[string]bool{}
	checkResults := map[string]bool{}
	paths := make([]uint32, len(tables))
	required := ^uint32(0)
	steps := make([]actionStepDefinition, 0, len(tables))
	for i, table := range tables {
		step, err := parseActionStep(table, indices, i, selector)
		if err != nil {
			return nil, fmt.Errorf("steps.%d: %w", i, err)
		}
		if inputs[i] == nil {
			return nil, fmt.Errorf("step %q is unreachable", step.id)
		}
		step.available = inputs[i]
		for _, local := range step.locals {
			if localNames[local.name] {
				return nil, fmt.Errorf("step %q locals.%s: duplicate local name; choose a different name", step.id, local.name)
			}
			localNames[local.name] = true
			step.available[localKey(local.name)] = local.typ
		}
		if len(localNames) > maxActionLocals {
			return nil, fmt.Errorf("step %q: too many local definitions; limit is %d", step.id, maxActionLocals)
		}
		out := step.available
		if step.kind == "finish" && (len(returns) > 0 || isOutputTable(table["output"])) {
			step.outputs, err = callExpressions(table["output"], returns, "output")
			if err != nil {
				return nil, fmt.Errorf("steps.%d.%w", i, err)
			}
		}
		if step.call != nil {
			fields, err := step.call.bindSignature(table, actions)
			if err != nil {
				return nil, fmt.Errorf("steps.%d.%w", i, err)
			}
			if len(fields) != 0 {
				out = maps.Clone(out)
				for name, typ := range fields {
					out[returnKey(step.id, name)] = typ
				}
			}
		}
		if step.result != "" {
			out = maps.Clone(out)
			out[step.id] = step.result
			if step.check != nil {
				for _, field := range []struct {
					field, key string
					typ        exprType
				}{
					{"success", step.check.success, exprBool}, {"opponent_result", step.check.opponentResult, exprNumber},
					{"face_result", step.check.faceResult, exprNumber},
				} {
					if field.key == "" {
						continue
					}
					_, declared := indices[field.key]
					if declared || checkResults[field.key] || out[field.key] != "" {
						return nil, fmt.Errorf("steps.%d.check.%s: duplicate result %q", i, field.field, field.key)
					}
					checkResults[field.key] = true
					out[field.key] = field.typ
				}
				for n, pool := range step.check.pools {
					if pool == nil {
						continue
					}
					key := step.id
					if n == 1 {
						key = step.check.opponentResult
					}
					for _, flag := range pool.flags {
						out[returnKey(key, flag.id)] = exprBool
					}
				}
			}
		}
		// Intersect the phases taken on every route to a join or finish.
		path := paths[i] | 1<<i
		propagate := func(next int) {
			if inputs[next] == nil {
				inputs[next] = maps.Clone(out)
				paths[next] = path
				return
			}
			paths[next] &= path
			for id := range inputs[next] {
				if _, exists := out[id]; !exists {
					delete(inputs[next], id)
				}
			}
		}
		if step.next >= 0 {
			propagate(step.next)
		}
		for _, edge := range step.edges {
			propagate(edge.next)
		}
		for _, outcome := range step.outcomeSpecs {
			propagate(outcome.compiled.next)
		}
		if step.kind == "apply" && tables[step.next]["kind"] != "finish" {
			return nil, fmt.Errorf("step %q must proceed directly to finish", step.id)
		}
		if step.kind == "finish" {
			required &= path
		}
		steps = append(steps, step)
	}
	for i := range steps {
		steps[i].conditional = required&(1<<i) == 0
	}
	return steps, nil
}

func parseActionStep(table map[string]any, indices map[string]int, i int, selector string) (actionStepDefinition, error) {
	step := actionStepDefinition{fields: table}
	step.id, _ = table["id"].(string)
	step.kind, _ = table["kind"].(string)
	step.next = -1
	allowed := "id kind name description locals"
	var err error
	if raw, exists := table["locals"]; exists {
		step.locals, err = parseStepLocals(raw)
		if err != nil {
			return step, fmt.Errorf("step %q: %w", step.id, err)
		}
	}
	step.name, err = rulesource.String(table, "name", step.kind == "roll" || step.kind == "choice" || step.kind == "call")
	if err != nil {
		return step, err
	}
	if err := defs.ValidateText("name", step.name, defs.MaxDefinitionNameRunes, true); err != nil {
		return step, err
	}
	step.description, err = rulesource.String(table, "description", false)
	if err != nil {
		return step, err
	}
	if err := defs.ValidateText("description", step.description, defs.MaxDefinitionDescriptionRunes, true); err != nil {
		return step, err
	}
	switch step.kind {
	case "target":
		allowed += " impact"
		if raw, ok := table["impact"]; ok {
			step.impact, err = parseImpactRule(raw)
		}
		if i != 0 || !strings.HasPrefix(selector, "select(") {
			return step, fmt.Errorf("target must be the first step of an action with a selected target")
		}
	case "roll":
		allowed += " formula check roll_info pool"
		step.result, step.input = exprNumber, exprNumber
		if raw, ok := table["check"]; ok {
			step.check, err = parseRollRule(raw, selector)
			if err != nil {
				return step, fmt.Errorf("check: %w", err)
			}
		}
		if raw, exists := table["pool"]; exists {
			if step.check == nil {
				step.check, err = parseRollRule(map[string]any{"role": "actor"}, selector)
				if err != nil {
					return step, err
				}
			}
			step.check.pools[0], err = parseRollPool(raw, step.check.role, step.check.compare != "")
			if err != nil {
				return step, fmt.Errorf("pool: %w", err)
			}
		}
	case "calculate":
		allowed += " formula type"
		step.result = stepScalarType(table["type"])
		if step.result == "" {
			return step, fmt.Errorf("calculate requires type number, boolean or text")
		}
		step.input = step.result
	case "branch":
		allowed += " cases otherwise"
		step.outcomeSpecs, err = parseNamedBranch(table, indices, i)
		step.result = exprText
	case "choice":
		allowed += " options decision"
		step.result = exprText
		step.edges, err = parseStepChoices(table["options"], indices, i)
		if err == nil {
			step.choice, err = parseActionChoiceRule(table["decision"], selector, step.edges)
		}
	case "call":
		allowed += " count candidates commit source target optional area"
		step.call, err = parseActionCall(table)
		if err == nil && step.call.commit == "sum" {
			step.result = exprNumber
		}
		if err == nil {
			err = rulesetExpression(table, "count")
		}
	case "apply":
		allowed += " apply area grant remove_effect consume message door"
		if table["apply"] == nil && table["area"] == nil && table["grant"] == nil && table["remove_effect"] == nil && table["consume"] == nil && table["message"] == nil && table["door"] == nil {
			return step, fmt.Errorf("apply requires at least one consequence")
		}
	case "finish":
		allowed += " output"
		if !isOutputTable(table["output"]) {
			err = rulesetExpression(table, "output")
		}
	default:
		return step, fmt.Errorf("unknown step kind %q", step.kind)
	}
	if err != nil {
		return step, err
	}
	if step.input != "" {
		if _, err := rulesource.String(table, "formula", true); err != nil {
			return step, err
		}
	}
	if step.kind != "finish" && step.kind != "choice" && len(step.outcomeSpecs) == 0 {
		allowed += " next"
		step.next, err = nextActionStep(table["next"], indices, i)
		if err != nil {
			return step, err
		}
	}
	return step, defs.CheckStepFields(table, allowed)
}
