package server

import (
	"fmt"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// Local names share the graph's availability analysis with step results.
func localKey(name string) string { return "\x00" + name }

func parseStepLocals(raw any) ([]callExpression, error) {
	fields, ok := raw.(map[string]any)
	if !ok || len(fields) == 0 || len(fields) > maxCallFields {
		return nil, fmt.Errorf("locals requires 1–%d named scalar definitions", maxCallFields)
	}
	locals := make([]callExpression, 0, len(fields))
	for _, name := range defs.SortedIDs(fields) {
		entry, ok := fields[name].(map[string]any)
		if !ok || defs.ValidateID(name) != nil || strings.ContainsAny(name, "./") || len(name) > maxStepValueSize {
			return nil, fmt.Errorf("locals.%s: use a single field name and a table with type and formula", name)
		}
		if err := defs.CheckStepFields(entry, "type formula"); err != nil {
			return nil, fmt.Errorf("locals.%s: %w", name, err)
		}
		typ := stepScalarType(entry["type"])
		if typ == "" {
			return nil, fmt.Errorf("locals.%s.type: use number, boolean or text", name)
		}
		formula, err := rulesource.String(entry, "formula", true)
		if err != nil {
			return nil, fmt.Errorf("locals.%s: %w", name, err)
		}
		locals = append(locals, callExpression{name: name, source: formula, typ: typ})
	}
	return locals, nil
}

func orderedStepLocals(locals []callExpression, programs map[string]*Expression, prefix string) ([]callExpression, error) {
	if len(locals) == 0 {
		return nil, nil
	}
	indices := make(map[string]int, len(locals))
	for i := range locals {
		indices[rulesource.Path([]string{"local", locals[i].name})] = i
		locals[i].program = programs[prefix+"locals."+locals[i].name]
	}
	ordered := make([]callExpression, 0, len(locals))
	states := make([]uint8, len(locals))
	var visit func(int) error
	visit = func(i int) error {
		local := locals[i]
		switch states[i] {
		case 1:
			return fmt.Errorf("%slocals.%s: cyclic dependency; remove the circular reference", prefix, local.name)
		case 2:
			return nil
		}
		states[i] = 1
		for _, dep := range local.program.Dependencies {
			if j, exists := indices[dep]; exists {
				if err := visit(j); err != nil {
					return err
				}
			}
		}
		states[i] = 2
		ordered = append(ordered, local)
		return nil
	}
	for i := range locals {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

func (r *actionExecution) freezeStepLocals(progress *actionProgress, step actionStep, refresh bool) error {
	locals := step.locals
	if progress.Locals == nil {
		progress.Locals = make(map[string]actionStepValue, len(locals))
	}
	// The bindings are shared with the operation, without publishing private reads.
	frame := ExpressionFrame{Bindings: r.frame.Bindings}
	if step.liveTargetNeighbor {
		frame.targetNeighbor = r.readTargetNeighbor
	}
	var refreshed map[string]bool
	if refresh {
		refreshed = map[string]bool{targetNeighborAddress: true}
		for _, dep := range step.liveEffectReads {
			refreshed[dep] = true
		}
	}
	for _, local := range locals {
		address := rulesource.Path([]string{"local", local.name})
		if refresh {
			if !slices.ContainsFunc(local.program.Dependencies, func(dep string) bool { return refreshed[dep] }) {
				continue
			}
			refreshed[address] = true
		}
		frame.steps = 0
		value, err := frame.Evaluate(local.program)
		if err != nil {
			return fmt.Errorf("locals.%s: %w", local.name, err)
		}
		if value.typ != local.typ {
			return fmt.Errorf("locals.%s: expression must produce %s", local.name, local.typ)
		}
		frozen, err := freezeActionStepValue(value)
		if err != nil {
			return fmt.Errorf("locals.%s: %w", local.name, err)
		}
		if !refresh {
			if err := r.callContext.recordResult(); err != nil {
				return err
			}
		}
		progress.Locals[local.name] = frozen
		r.frame.Bindings[address] = value.scalar()
	}
	return nil
}

func validSavedStepLocals(plan compiledAction, progress *actionProgress) bool {
	if progress.Step >= 0 && len(progress.Locals) == 0 && (progress.Step >= len(plan.steps) || len(plan.steps[progress.Step].locals) == 0) {
		return true
	}
	if progress.Step < 0 || progress.Step >= len(plan.steps) || len(progress.Locals)+len(progress.Results) > maxCompoundResults {
		return false
	}
	remaining := len(progress.Locals)
	for i, step := range plan.steps[:progress.Step+1] {
		for _, local := range step.locals {
			value, exists := progress.Locals[local.name]
			if !exists {
				if i == progress.Step {
					return false
				}
				continue
			}
			if _, ok := value.binding(); !ok || value.Type != local.typ {
				return false
			}
			remaining--
		}
	}
	return remaining == 0
}
