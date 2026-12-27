package server

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type compiledAction struct {
	params, returns map[string]exprType
	reaction        *reactionRule
	callOnly        bool
	compound        bool
	hasChoice       bool
	hasStagedRoll   bool
	costs           [][]actionCostEntry
	modes           []compiledActionMode
	steps           []actionStep
	costScope       string
	selector        string
	rangeLimit      *distancePlan
	spatialPolicy   actionSpatialPolicy
	threat          bool
	outcomes        []actionOutcomeCase
	direct          actionConsequences
}

type actionConsequences struct {
	consume bool
	door    string
	area    *areaPlan
	grant   *effectGrantPlan
	message *actionMessage
	apply   []*actionApply
}

func (b actionConsequences) hasOperations() bool {
	return b.door != "" || b.consume || b.area != nil || b.grant != nil || b.message != nil || len(b.apply) != 0
}

const maxActionApplies = 16

// A single table is shorthand for one write. Arrays preserve declaration order.
func actionApplyTables(raw any) ([]map[string]any, error) {
	var tables []map[string]any
	switch v := raw.(type) {
	case map[string]any:
		tables = []map[string]any{v}
	case []any:
		if len(v) == 0 || len(v) > maxActionApplies {
			return nil, fmt.Errorf("apply requires 1–16 writes")
		}
		for _, item := range v {
			table, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("apply entries must be tables")
			}
			tables = append(tables, table)
		}
	case []map[string]any:
		tables = v
	default:
		return nil, fmt.Errorf("apply must be a table or array of tables")
	}
	if len(tables) == 0 || len(tables) > maxActionApplies {
		return nil, fmt.Errorf("apply requires 1–16 writes")
	}
	return tables, nil
}

func actionApplyKey(raw any, i int) string {
	if _, ok := raw.(map[string]any); ok {
		return "apply"
	}
	return fmt.Sprintf("apply.%d", i)
}

type effectGrantPlan struct {
	effectID string
	duration *Expression
}

func grantDurationExpression(raw any) (string, error) {
	switch v := raw.(type) {
	case int64:
		return fmt.Sprint(v), nil
	case string:
		if strings.TrimSpace(v) != "" {
			return v, nil
		}
	}
	return "", fmt.Errorf("grant.duration requires an expression in seconds")
}

type actionApply struct {
	path    []string
	formula *Expression
}

type actionMessage struct {
	parts      []messagePart
	usesTarget bool
}

type messagePart struct {
	text string
	ref  *exprNode
}

func (c *expressionCompiler) compileActionPlans(definitions map[string]ActionDefinition) (map[string]compiledAction, error) {
	plans := map[string]compiledAction{}
	for _, id := range defs.SortedIDs(definitions) {
		def := definitions[id]
		if def.V04 == nil || !rulesetExecutable(def.V04.Values()) {
			continue
		}
		body := def.V04.Values()
		owner := "action." + id
		plan := compiledAction{}
		reaction, err := parseReaction(body["reaction"], nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", owner, err)
		}
		plan.reaction = reaction
		if reaction != nil {
			reaction.TargetFilter = c.programs[owner+".reaction.target_when"]
			for i, option := range reaction.PrepareCosts {
				for j := range option {
					entry := &option[j]
					entry.program = c.programs[owner+".reaction.prepare_"+costProgramKey(i, entry.stat)]
				}
			}
		}
		plan.callOnly, _ = body["call_only"].(bool)
		plan.params, plan.returns, err = actionSignature(body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", owner, err)
		}
		plan.selector, _ = body["target"].(string)
		plan.spatialPolicy = readActionSpatial(body)
		// Explicit false silences even a projectile. Keep the old defaults
		// for existing actions and resolve tags only when compiling.
		if enabled, explicit := body["threat"].(bool); explicit {
			plan.threat = enabled
		} else {
			plan.threat = plan.spatialPolicy.category == "projectile" || slices.Contains(def.Tags, "action.shoot")
		}
		plan.costScope, _ = body["cost_scope"].(string)
		if raw, ok := body["cost"]; ok {
			options, err := parseActionCosts(raw, nil)
			if err != nil {
				return nil, err
			}
			for i, option := range options {
				for j := range option {
					entry := &option[j]
					if typ := c.stats.types[entry.stat]; typ != defs.StatTypeInteger && typ != defs.StatTypeNumber {
						return nil, fmt.Errorf("%s.cost: %s is not a numeric resource", owner, entry.stat)
					}
					entry.program = c.programs[owner+"."+costProgramKey(i, entry.stat)]
					if entry.program != nil {
						if entry.program.UsesRandom || entry.program.UsesOptionalTarget {
							return nil, fmt.Errorf("%s.cost: cost must not depend on dice or target", owner)
						}
						for _, dep := range entry.program.Dependencies {
							if dep == "roll" || strings.HasPrefix(dep, "var.") {
								return nil, fmt.Errorf("%s.cost: cost cannot read roll or action variables", owner)
							}
						}
					}
				}
			}
			plan.costs = options
		}
		if raw, ok := body["modes"]; ok {
			modes, err := parseActionModes(raw, nil)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", owner, err)
			}
			for _, spec := range modes {
				prefix := owner + "." + actionModePath(spec.id) + "."
				mode := compiledActionMode{id: spec.id, name: spec.name, when: c.programs[prefix+"when"], costs: spec.costs}
				mode.needsSource = requiresModeSource(mode.when)
				mode.requirements = spec.requirements
				for i := range mode.requirements {
					req := &mode.requirements[i]
					req.program = c.programs[prefix+requirementKey(i)]
					if req.program == nil {
						return nil, fmt.Errorf("%s%s: missing requirement", prefix, requirementKey(i))
					}
					mode.needsSource = mode.needsSource || requiresModeSource(req.program)
					for _, dep := range req.program.Dependencies {
						if strings.HasPrefix(dep, "stat.") || strings.HasPrefix(dep, "actor.stat.") {
							req.failure.dependsOnStats = true
						}
					}
				}
				for i, option := range mode.costs {
					for j := range option {
						entry := &option[j]
						entry.program = c.programs[prefix+costProgramKey(i, entry.stat)]
						mode.needsSource = mode.needsSource || requiresModeSource(entry.program)
					}
				}
				plan.modes = append(plan.modes, mode)
			}
		}
		if fields, ok := body["range"].(map[string]any); ok {
			p, err := compileDistance(fields, c.programs[owner+".range.formula"])
			if err != nil {
				return nil, err
			}
			plan.rangeLimit = p
		}
		site := expressionSite{kind: "action", owner: owner, selector: plan.selector}
		if _, ok := body["steps"]; ok {
			steps, err := parseActionSteps(body, definitions)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", owner, err)
			}
			for i, def := range steps {
				step := def.actionStep
				step.linkCallPrograms(c.programs, owner+"."+actionStepPrefix(i))
				prefix := actionStepPrefix(i)
				step.program = c.programs[owner+"."+prefix+"formula"]
				if rule := step.check; rule != nil {
					rule.other = c.programs[owner+"."+prefix+"check."+rule.compare]
					if err := rule.validate(step.program); err != nil {
						return nil, fmt.Errorf("%s.%scheck: %w", owner, prefix, err)
					}
				}
				plan.compound = plan.compound || step.call != nil
				if len(def.outcomeSpecs) != 0 {
					results := maps.Clone(def.available)
					results[step.id] = exprText
					context := expressionSite{kind: "workflow", owner: owner, selector: plan.selector, results: results}
					for j, spec := range def.outcomeSpecs {
						outcome := spec.compiled
						key := owner + "." + prefix + spec.path(j)
						outcome.when = c.programs[key+"when"]
						if spec.message != "" {
							message, err := c.compileActionMessage(context, spec.message)
							if err != nil {
								return nil, fmt.Errorf("%smessage: %w", key, err)
							}
							outcome.message = message
						}
						step.outcomes = append(step.outcomes, outcome)
					}
				}
				if step.kind == "roll" && (step.program == nil || !step.program.UsesRandom) {
					return nil, fmt.Errorf("%s.%sformula: roll requires dice; use calculate for a deterministic result", owner, prefix)
				}
				if step.kind == "apply" {
					context := expressionSite{kind: "workflow", owner: owner, selector: plan.selector, results: def.available}
					step.consequences, err = c.compileActionConsequences(context, prefix, def.fields)
					if err != nil {
						return nil, err
					}
				}
				plan.steps = append(plan.steps, step)
			}
			if len(plan.returns) > 0 {
				if len(plan.costs) != 0 || len(plan.modes) != 0 || plan.reaction != nil {
					return nil, fmt.Errorf("%s.returns: remove costs, modes and reactions from a computational action", owner)
				}
				for i, s := range plan.steps {
					if s.kind == "apply" || s.kind == "call" || s.check != nil && s.check.retry != nil && s.check.retry.amount > 0 {
						return nil, fmt.Errorf("%s.steps.%d: one forbids writes, calls and paid decisions", owner, i)
					}
				}
			}
			if plan.reaction != nil && !reactionFrameSupported(plan) {
				return nil, fmt.Errorf("%s: unsupported reaction action", owner)
			}
			plans[id] = plan
			continue
		}
		plan.direct, err = c.compileActionConsequences(site, "", body)
		if err != nil {
			return nil, err
		}
		specs, tables, err := parseAtomicOutcomes(body["outcomes"])
		if err != nil {
			return nil, err
		}
		for i, spec := range specs {
			b := spec.compiled
			prefix := atomicOutcomePath(i)
			b.when = c.programs[owner+"."+prefix+"when"]
			b.consequences, err = c.compileActionConsequences(site, prefix, tables[i])
			if err != nil {
				return nil, err
			}
			plan.outcomes = append(plan.outcomes, b)
		}
		if plan.reaction != nil && !reactionFrameSupported(plan) {
			return nil, fmt.Errorf("%s: unsupported reaction action", owner)
		}
		plans[id] = plan
	}
	return plans, nil
}

func (c *expressionCompiler) compileActionConsequences(site expressionSite, prefix string, fields map[string]any) (actionConsequences, error) {
	var out actionConsequences
	key := site.owner + "." + prefix
	out.consume = fields["consume"] == "source"
	out.door, _ = fields["door"].(string)
	if area, ok := fields["area"].(map[string]any); ok {
		var err error
		out.area, err = compileArea(area, c.programs, key+"area.")
		if err != nil {
			return out, err
		}
	}
	if g, ok := fields["grant"].(map[string]any); ok {
		parts, _ := rulesource.ParsePath(g["effect"].(string))
		out.grant = &effectGrantPlan{rulesource.Path(parts[1:]), c.programs[key+"grant.duration"]}
	}
	if raw, ok := fields["message"].(string); ok {
		var err error
		out.message, err = c.compileActionMessage(site, raw)
		if err != nil {
			return out, fmt.Errorf("%smessage: %w", key, err)
		}
	}
	if raw, ok := fields["apply"]; ok {
		tables, err := actionApplyTables(raw)
		if err != nil {
			return out, err
		}
		for i, fields := range tables {
			path, _ := rulesource.ParsePath(fields["path"].(string))
			out.apply = append(out.apply, &actionApply{path: path, formula: c.programs[key+actionApplyKey(raw, i)+".formula"]})
		}
	}
	return out, nil
}

func (c *expressionCompiler) compileActionMessage(site expressionSite, text string) (*actionMessage, error) {
	message := &actionMessage{}
	for {
		start := strings.IndexByte(text, '{')
		if start < 0 {
			message.parts = append(message.parts, messagePart{text: text})
			return message, nil
		}
		if len(message.parts)/2 >= defs.MaxExpressionSteps {
			return nil, fmt.Errorf("message reference limit exceeded")
		}
		message.parts = append(message.parts, messagePart{text: text[:start]})
		text = text[start+1:]
		end := messageReferenceEnd(text)
		if end < 0 {
			return nil, fmt.Errorf("unterminated message reference")
		}
		path, err := rulesource.ParsePath(strings.TrimSpace(text[:end]))
		if err != nil || len(path) == 0 {
			return nil, fmt.Errorf("invalid message reference %q", text[:end])
		}
		typ, err := c.resolve(site, path, exprDynamic)
		if err != nil {
			return nil, err
		}
		address := rulesource.Path(path)
		ref := &exprNode{op: "read", path: path, address: address, valueType: typ}
		message.parts = append(message.parts, messagePart{ref: ref})
		if path[0] == "target" {
			message.usesTarget = true
		}
		if local := c.programs[site.owner+"."+address]; (path[0] == "roll" || path[0] == "var") && local != nil {
			message.usesTarget = message.usesTarget || local.UsesOptionalTarget
		}
		text = text[end+1:]
	}
}

// Quoted path segments can contain a literal closing brace.
func messageReferenceEnd(text string) int {
	var quote byte
	for i := 0; i < len(text); i++ {
		b := text[i]
		if quote != 0 {
			if b == '\\' && quote == '"' {
				i++
				continue
			}
			if b == quote {
				quote = 0
			}
		} else {
			switch b {
			case '}':
				return i
			case '\'', '"':
				quote = b
			}
		}
	}
	return -1
}

func (m actionMessage) render(frame *ExpressionFrame, limit int) (string, error) {
	var out strings.Builder
	for _, part := range m.parts {
		text := part.text
		if part.ref != nil {
			v, err := frame.eval(part.ref)
			if err != nil {
				return "", err
			}
			if v.typ == exprNumber {
				text = v.num.RatString()
			} else {
				text = fmt.Sprint(v.scalar())
			}
		}
		if len(text) > limit-out.Len() {
			return "", fmt.Errorf("expanded message exceeds size limit")
		}
		out.WriteString(text)
	}
	return out.String(), nil
}

const maxActionModes = 16

var (
	errActionModeRequired     = errors.New("выберите способ выполнения действия")
	errActionModeUnknown      = errors.New("неизвестный способ выполнения действия")
	errActionModeInapplicable = errors.New("выбранный способ выполнения недоступен")
	errActionModeCost         = errors.New("не удалось рассчитать стоимость выбранного способа")
)

// Only the literal, author-provided message is public. Do not send the
// expression, its bindings, or evaluation errors as a requirement failure.
type unmetRequirement struct {
	message        string
	dependsOnStats bool
}

func (e *unmetRequirement) Error() string { return e.message }

type modeRequirement struct {
	when    string
	program *Expression
	failure unmetRequirement
}

func requirementKey(i int) string { return fmt.Sprintf("requirements.%d.when", i) }

func parseModeRequirements(raw any) ([]modeRequirement, error) {
	const limit = 16
	var rows []any
	switch v := raw.(type) {
	case []any:
		rows = v
	case []map[string]any:
		if len(v) > limit {
			return nil, fmt.Errorf("requirements must contain 1–%d entries", limit)
		}
		for _, entry := range v {
			rows = append(rows, entry)
		}
	}
	if len(rows) < 1 || len(rows) > limit {
		return nil, fmt.Errorf("requirements must contain 1–%d entries", limit)
	}
	result := make([]modeRequirement, len(rows))
	for i, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok || len(row) != 2 {
			return nil, fmt.Errorf("requirements.%d must contain only when and message", i)
		}
		when, err := rulesource.String(row, "when", true)
		if err != nil {
			return nil, fmt.Errorf("requirements.%d: %w", i, err)
		}
		message, err := rulesource.String(row, "message", true)
		if err != nil {
			return nil, fmt.Errorf("requirements.%d: %w", i, err)
		}
		if err := defs.ValidateText("message", message, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, fmt.Errorf("requirements.%d: %w", i, err)
		}
		result[i] = modeRequirement{when: when, failure: unmetRequirement{message: message}}
	}
	return result, nil
}

type actionModeSpec struct {
	requirements   []modeRequirement
	id, name, when string
	costs          [][]actionCostEntry
}

type compiledActionMode struct {
	requirements []modeRequirement
	id, name     string
	when         *Expression
	costs        [][]actionCostEntry
	needsSource  bool
}

func parseActionModes(raw any, stats map[string]defs.StatDefinition) ([]actionModeSpec, error) {
	table, ok := raw.(map[string]any)
	if !ok || len(table) == 0 || len(table) > maxActionModes {
		return nil, fmt.Errorf("modes must be a table with 1–%d ways to execute the action", maxActionModes)
	}
	modes := make([]actionModeSpec, 0, len(table))
	for _, id := range defs.SortedIDs(table) {
		path := actionModePath(id)
		if err := defs.ValidateID(id); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		fields, ok := table[id].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a table", path)
		}
		for _, field := range defs.SortedIDs(fields) {
			if field != "name" && field != "when" && field != "cost" && field != "requirements" {
				return nil, fmt.Errorf("%s: unknown field %q", path, field)
			}
		}
		name, _ := fields["name"].(string)
		if err := defs.ValidateText("name", name, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := rulesetExpression(fields, "when"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		when, _ := fields["when"].(string)
		mode := actionModeSpec{id: id, name: name, when: when}
		if requirements, ok := fields["requirements"]; ok {
			var err error
			mode.requirements, err = parseModeRequirements(requirements)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		// An explicit empty table is the spelling for a free mode.
		if cost, ok := fields["cost"].(map[string]any); !ok || len(cost) != 0 {
			var err error
			mode.costs, err = parseActionCosts(fields["cost"], stats)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		modes = append(modes, mode)
	}
	return modes, nil
}

func actionModePath(id string) string {
	return rulesource.Path([]string{"modes", id})
}

func requiresModeSource(program *Expression) bool {
	if program != nil {
		for _, dep := range program.Dependencies {
			if strings.HasPrefix(dep, "source.") {
				return true
			}
		}
	}
	return false
}

// A false when excludes this mode. A failed requirement keeps the mode
// visible with the first unmet condition. Both precede choosing any payment.
func (m compiledActionMode) check(frame *ExpressionFrame) error {
	if m.needsSource && frame.Bindings["source"] == nil {
		return errActionModeInapplicable
	}
	if m.when != nil {
		value, err := frame.Evaluate(m.when)
		if err != nil {
			return err
		}
		if !value.flag {
			return errActionModeInapplicable
		}
	}
	for i := range m.requirements {
		req := &m.requirements[i]
		value, err := frame.Evaluate(req.program)
		if err != nil {
			return err
		}
		if !value.flag {
			return &req.failure
		}
	}
	return nil
}

func (a compiledAction) mode(id string) (compiledActionMode, error) {
	if id == "" && len(a.modes) != 0 {
		return compiledActionMode{}, errActionModeRequired
	}
	for _, mode := range a.modes {
		if mode.id == id {
			return mode, nil
		}
	}
	return compiledActionMode{}, errActionModeUnknown
}
