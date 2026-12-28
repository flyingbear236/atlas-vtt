package server

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// Call boundaries use the same scalar vocabulary and size limit as calculate.
const maxCallFields = 8

type callExpression struct {
	name, source string
	typ          exprType
	program      *Expression
}

func actionSignature(body map[string]any) (params, returns map[string]exprType, err error) {
	if body["params"] == nil && body["returns"] == nil {
		return nil, nil, nil
	}
	if body["call_only"] != true || body["steps"] == nil {
		return nil, nil, fmt.Errorf("params and returns require call_only = true with steps")
	}
	for _, key := range []string{"params", "returns"} {
		raw, exists := body[key]
		if !exists {
			continue
		}
		fields, ok := raw.(map[string]any)
		if !ok || len(fields) == 0 || len(fields) > maxCallFields {
			return nil, nil, fmt.Errorf("%s must declare 1–%d fields", key, maxCallFields)
		}
		types := make(map[string]exprType, len(fields))
		for name, kind := range fields {
			if defs.ValidateID(name) != nil || strings.ContainsAny(name, "./") {
				return nil, nil, fmt.Errorf("%s.%s: expected a single field name", key, name)
			}
			typ := stepScalarType(kind)
			if typ == "" {
				return nil, nil, fmt.Errorf("%s.%s: expected number, boolean or text, got %v", key, name, kind)
			}
			types[name] = typ
		}
		if key == "params" {
			params = types
		} else {
			returns = types
		}
	}
	return
}

func isOutputTable(raw any) bool { _, ok := raw.(map[string]any); return ok }

func callExpressions(raw any, fields map[string]exprType, path string) ([]callExpression, error) {
	if raw == nil && len(fields) == 0 {
		return nil, nil
	}
	values, ok := raw.(map[string]any)
	if raw != nil && (!ok || len(fields) == 0) {
		return nil, fmt.Errorf("%s: expected a table matching declared fields, got %T", path, raw)
	}
	for name := range values {
		if _, ok := fields[name]; !ok {
			return nil, fmt.Errorf("%s.%s: undeclared field, remove it", path, name)
		}
	}
	var result []callExpression
	for _, name := range defs.SortedIDs(fields) {
		raw, ok := values[name]
		if !ok {
			return nil, fmt.Errorf("%s.%s: missing %s expression", path, name, fields[name])
		}
		var source string
		switch v := raw.(type) {
		case string:
			source = v
		case bool, int64:
			source = fmt.Sprint(v)
		case float64:
			source = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			return nil, fmt.Errorf("%s.%s: expected %s expression, got %T", path, name, fields[name], raw)
		}
		result = append(result, callExpression{name: name, source: source, typ: fields[name]})
	}
	return result, nil
}

// No legal ID contains NUL. Keep a quoted step ID such as "a.b" distinct
// from result.a.b, both in data-flow analysis and in saved frames.
func returnKey(step, field string) string { return step + "\x00" + field }

func (call *actionCall) bindSignature(table map[string]any, actions map[string]ActionDefinition) (map[string]exprType, error) {
	rows, _ := actionStepTableList(table["candidates"], maxStepChoices)
	for i := range call.candidates {
		candidate := &call.candidates[i]
		def := actions[candidate.actionID]
		if def.V04 == nil {
			return nil, fmt.Errorf("candidates.%d.action: unknown action.%s", i, candidate.actionID)
		}
		params, returns, err := actionSignature(def.V04.Values())
		if err != nil {
			return nil, fmt.Errorf("candidates.%d.action.%s: %w", i, candidate.actionID, err)
		}
		candidate.args, err = callExpressions(rows[i]["args"], params, fmt.Sprintf("candidates.%d.args", i))
		if err != nil {
			return nil, err
		}
		if call.commit == "one" {
			if len(returns) == 0 {
				return nil, fmt.Errorf("candidates.%d: commit one needs named returns", i)
			}
			return returns, nil
		}
		if len(returns) > 0 {
			return nil, fmt.Errorf("candidates.%d: named returns require commit one", i)
		}
	}
	return nil, nil
}

func (s actionStep) visitCallFields(prefix string, visit func(string, *callExpression, int)) {
	if s.impact != nil && s.impact.link != "" {
		visit(prefix+"impact.share", &s.impact.share, -1)
	}
	for i := range s.outputs {
		f := &s.outputs[i]
		visit(prefix+"output."+rulesource.Path([]string{f.name}), f, -1)
	}
	if s.call == nil {
		return
	}
	for i, child := range s.call.candidates {
		for j := range child.args {
			f := &child.args[j]
			visit(fmt.Sprintf("%scandidates.%d.args.%s", prefix, i, rulesource.Path([]string{f.name})), f, i)
		}
	}
}

func (c *expressionCompiler) addCallSites(base expressionSite, prefix string, step actionStep, actions map[string]ActionDefinition) {
	step.visitCallFields(prefix, func(key string, f *callExpression, index int) {
		site := base
		site.field, site.source, site.expected = key, f.source, f.typ
		site.callField = true
		if index >= 0 {
			site.argument = true
			site.noSource = step.call.source == "none"
			def := actions[step.call.candidates[index].actionID]
			site.selector, _ = def.V04.Values()["target"].(string)
		}
		c.sites[site.owner+"."+key] = site
	})
}

func (s actionStep) linkCallPrograms(programs map[string]*Expression, prefix string) {
	s.visitCallFields(prefix, func(key string, f *callExpression, _ int) { f.program = programs[key] })
}

func validCallParams(types map[string]exprType, values map[string]actionStepValue) bool {
	if len(types) != len(values) {
		return false
	}
	for name, typ := range types {
		v := values[name]
		if _, ok := v.binding(); !ok || v.Type != typ {
			return false
		}
	}
	return true
}

func bindFrameValues(bindings map[string]any, root string, fields map[string]actionStepValue) error {
	for key, value := range fields {
		raw, ok := value.binding()
		if !ok {
			return fmt.Errorf("invalid stored %s field %q", root, key)
		}
		path := []string{root, key}
		if id, field, named := strings.Cut(key, "\x00"); named {
			path = []string{root, id, field}
		}
		bindings[rulesource.Path(path)] = raw
	}
	return nil
}

// Arguments see the validated child source and target plus *only* earlier
// parent values. An isolated expression frame cannot publish reads in a trace.
func evaluateCallFields(fields []callExpression, bindings map[string]any, parent *actionProgress) (map[string]actionStepValue, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	if parent != nil {
		bindings = maps.Clone(bindings)
		if err := bindFrameValues(bindings, "param", parent.Params); err != nil {
			return nil, err
		}
		if err := bindFrameValues(bindings, "local", parent.Locals); err != nil {
			return nil, err
		}
		if err := bindFrameValues(bindings, "result", parent.Results); err != nil {
			return nil, err
		}
	}
	frame := ExpressionFrame{Bindings: bindings}
	values := make(map[string]actionStepValue, len(fields))
	for _, f := range fields {
		frame.steps = 0
		value, err := frame.Evaluate(f.program)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
		if value.typ != f.typ {
			return nil, fmt.Errorf("%s: expected %s, got %s", f.name, f.typ, value.typ)
		}
		frozen, err := freezeActionStepValue(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
		values[f.name] = frozen
	}
	return values, nil
}

// Resolve eligible object types once on import. Follow only same-source edges
// from direct public grants, keeping explicit candidate restrictions in force.
func compileInheritedSources(plans map[string]compiledAction, objects map[string]*defs.RulesetFields) (map[string]map[string]bool, error) {
	grants := map[string]map[string]bool{}
	for objectID, object := range objects {
		seen := map[string]bool{}
		var visit func(string)
		visit = func(id string) {
			if seen[id] {
				return
			}
			seen[id] = true
			for _, step := range plans[id].steps {
				if step.call == nil || step.call.source != "same" {
					continue
				}
				for _, candidate := range step.call.candidates {
					if len(candidate.objects) != 0 && !slices.Contains(candidate.objects, objectID) {
						continue
					}
					if candidate.inheritedObjects != nil {
						candidate.inheritedObjects[objectID] = true
					}
					visit(candidate.actionID)
				}
			}
		}
		for _, id := range rulesetGrantIDs(object.Values()["actions"]) {
			if plan := plans[id]; !plan.callOnly && (plan.inheritsSource || plan.hasLocals) {
				visit(id)
			}
		}
		for id := range seen {
			if grants[id] == nil {
				grants[id] = map[string]bool{}
			}
			grants[id][objectID] = true
		}
	}
	for _, id := range defs.SortedIDs(plans) {
		for _, step := range plans[id].steps {
			if step.call == nil {
				continue
			}
			for _, candidate := range step.call.candidates {
				if candidate.inheritedObjects != nil && len(candidate.inheritedObjects) == 0 {
					return nil, fmt.Errorf("action.%s step %s candidate %s: inherit_source requires a same-source path from an object granting the public action", id, step.id, candidate.id)
				}
			}
		}
	}
	return grants, nil
}

// A shared body must type-check for every item on the candidate allowlist.
// The ordinary expression compiler intentionally leaves open item fields
// dynamic. Recheck just source-dependent programs against concrete defaults
// during import. Outgoing arguments belong to the selected child's source.
func (c *expressionCompiler) checkCallSources(plans map[string]compiledAction, objects map[string]*defs.RulesetFields, grants map[string]map[string]bool) error {
	reads := map[string][]string{}
	for key, site := range c.sites {
		if site.argument || !strings.HasPrefix(site.owner, "action.") {
			continue
		}
		for _, path := range c.programs[key].Dependencies {
			if strings.HasPrefix(path, "source.") || site.selector == "source" && strings.HasPrefix(path, "target.") {
				reads[site.owner] = append(reads[site.owner], key)
				break
			}
		}
	}
	registry := EffectiveRegistry{Objects: objects}
	for _, id := range defs.SortedIDs(plans) {
		for _, obj := range defs.SortedIDs(grants[id]) {
			fields := registry.itemBindings(InventoryItem{ObjectID: obj, Equipped: true})
			if err := c.checkSourceVariant(plans[id], fields, reads["action."+id]); err != nil {
				return fmt.Errorf("object.%s grants action.%s: %w", obj, id, err)
			}
		}
		for i, s := range plans[id].steps {
			if s.call == nil {
				continue
			}
			for j, candidate := range s.call.candidates {
				child := plans[candidate.actionID]
				if candidate.inheritedObjects == nil && len(child.params) == 0 && len(child.returns) == 0 && !child.hasLocals {
					continue
				}
				keys := slices.Clone(reads["action."+candidate.actionID])
				for _, arg := range candidate.args {
					keys = append(keys, "action."+id+"."+arg.program.traceName)
				}
				variants := candidate.objects
				if candidate.inheritedObjects != nil {
					variants = defs.SortedIDs(candidate.inheritedObjects)
				} else if s.call.source == "same" && len(variants) == 0 && len(grants[id]) != 0 {
					variants = defs.SortedIDs(grants[id])
				}
				if len(variants) == 0 {
					variants = []string{""}
				}
				for _, obj := range variants {
					var fields map[string]any
					source := "no source"
					if obj != "" {
						source = "object." + obj
						fields = registry.itemBindings(InventoryItem{ObjectID: obj, Equipped: true})
					}
					if err := c.checkSourceVariant(child, fields, keys); err != nil {
						return fmt.Errorf("action.%s.steps.%d.candidates.%d (action.%s, %s): %w", id, i, j, candidate.actionID, source, err)
					}
				}
			}
		}
	}
	return nil
}

func (c *expressionCompiler) checkSourceVariant(child compiledAction, fields map[string]any, keys []string) error {
	for _, key := range keys {
		prog, site := c.programs[key], c.sites[key]
		resolve := func(p []string) (exprType, error) {
			if p[0] == "source" || p[0] == "target" && site.selector == "source" {
				return sourceFieldType(fields, p)
			}
			return c.resolve(site, p, prog.Type)
		}
		typed, err := checkExpression(prog.root, resolve, prog.UsesRandom)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if !exprFits(typed.Type, prog.Type) {
			return fmt.Errorf("%s: expected %s, got %s; correct the field type", key, prog.Type, typed.Type)
		}
	}
	for i, step := range child.steps {
		if err := checkSourceMessage(fields, step.consequences.message, child.selector); err != nil {
			return fmt.Errorf("steps.%d.message: %w", i, err)
		}
		for _, branch := range step.outcomes {
			if err := checkSourceMessage(fields, branch.message, child.selector); err != nil {
				return fmt.Errorf("steps.%d.message: %w", i, err)
			}
		}
	}
	return nil
}

func checkSourceMessage(fields map[string]any, message *actionMessage, selector string) error {
	if message == nil {
		return nil
	}
	for _, part := range message.parts {
		if part.ref == nil {
			continue
		}
		p := part.ref.path
		if p[0] == "source" || p[0] == "target" && selector == "source" {
			if _, err := sourceFieldType(fields, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func sourceFieldType(fields map[string]any, p []string) (exprType, error) {
	if value, ok := expressionBinding(fields, rulesource.Path(p[1:]), p[1:]); ok {
		switch value.(type) {
		case string, bool, int64, float64:
			return literalType(value), nil
		}
	}
	return "", fmt.Errorf("expected a scalar at %s; add the item field or remove the reference", rulesource.Path(p))
}

// A parameterized each body with the very same item and target can share
// its entry's geometry. Resolve it again on resume (tokens may have moved).
// An explicit child policy, including spatial=false, always takes precedence.
func (call *actionCallContext) executionPlan(ss *Session, id string) compiledAction {
	plan := ss.Ruleset.actionPlans[id]
	if call == nil || call.parent == nil || len(plan.params) == 0 || plan.spatial() || plan.spatialPolicy.disabled || plan.spatialPolicy.ignore {
		return plan
	}
	parent := ss.Ruleset.actionPlans[call.parent.Request.ActionID]
	step := parent.steps[call.parent.Step].call
	if step.commit == "each" && step.target == "same" && step.source == "same" {
		plan.spatialPolicy, plan.rangeLimit = parent.spatialPolicy, parent.rangeLimit
	}
	return plan
}
