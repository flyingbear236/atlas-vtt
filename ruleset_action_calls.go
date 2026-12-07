package main

import (
	"fmt"
	"slices"
)

const (
	maxActionCallDepth  = 4
	maxActionCallRepeat = 8
	maxActionCalls      = 24
	maxCompoundOps      = 192
	maxCompoundResults  = 64
	maxCallSources      = 16
)

type actionCallCandidate struct {
	id, name, actionID, modeID string
	objects                    []string
}

type actionCall struct {
	source, target, commit string
	optional               bool
	candidates             []actionCallCandidate
}

func callReference(raw any, kind string) (string, error) {
	ref, _ := raw.(string)
	parts, err := parseRulesetPath(ref)
	if err != nil || len(parts) < 2 || parts[0] != kind {
		return "", fmt.Errorf("expected a %s reference, got %q", kind, ref)
	}
	return rulesetPath(parts[1:]), nil
}

func parseActionCall(table map[string]any) (*actionCall, error) {
	call := &actionCall{}
	call.source, _ = table["source"].(string)
	call.target, _ = table["target"].(string)
	call.commit, _ = table["commit"].(string)
	for _, field := range []struct {
		name  string
		value string
	}{{"source", call.source}, {"target", call.target}} {
		if field.value != "none" && field.value != "same" && field.value != "choose" {
			return nil, fmt.Errorf("%s must be none, same or choose", field.name)
		}
	}
	if call.commit != "each" && call.commit != "sum" {
		return nil, fmt.Errorf("commit must be each or sum")
	}
	if call.commit == "sum" && call.target != "same" {
		return nil, fmt.Errorf("sum requires target = 'same'")
	}
	if raw, exists := table["optional"]; exists {
		var ok bool
		call.optional, ok = raw.(bool)
		if !ok {
			return nil, fmt.Errorf("optional must be boolean")
		}
	}
	tables, err := actionStepTableList(table["candidates"], maxStepChoices)
	if err != nil {
		return nil, fmt.Errorf("candidates: %w", err)
	}
	seen := map[string]bool{}
	for _, fields := range tables {
		if err := checkStepFields(fields, "id name action mode objects"); err != nil {
			return nil, err
		}
		candidate := actionCallCandidate{}
		candidate.id, _ = fields["id"].(string)
		if err := validateID(candidate.id); err != nil {
			return nil, fmt.Errorf("candidate id: %w", err)
		}
		if seen[candidate.id] {
			return nil, fmt.Errorf("duplicate candidate %q", candidate.id)
		}
		seen[candidate.id] = true
		candidate.name, err = rulesetString(fields, "name", false)
		if err != nil {
			return nil, err
		}
		if err := validateText("name", candidate.name, MaxDefinitionNameRunes, true); err != nil {
			return nil, err
		}
		candidate.actionID, err = callReference(fields["action"], "action")
		if err != nil {
			return nil, err
		}
		candidate.modeID, err = rulesetString(fields, "mode", false)
		if err != nil {
			return nil, err
		}
		if raw, ok := fields["objects"]; ok {
			objects, err := rulesetStrings(raw, "objects", false)
			if err != nil || len(objects) == 0 || len(objects) > maxStepChoices || call.source == "none" {
				return nil, fmt.Errorf("objects requires 1–%d references and an item source", maxStepChoices)
			}
			for _, ref := range objects {
				objectID, err := callReference(ref, "object")
				if err != nil {
					return nil, err
				}
				if slices.Contains(candidate.objects, objectID) {
					return nil, fmt.Errorf("duplicate object %q", objectID)
				}
				candidate.objects = append(candidate.objects, objectID)
			}
		}
		call.candidates = append(call.candidates, candidate)
	}
	return call, nil
}

func (c actionCall) asks() bool {
	return c.optional || len(c.candidates) > 1 || c.source == "choose" || c.target == "choose"
}

func validateActionCallGraph(plans map[string]compiledAction, objects map[string]*RulesetFields) error {
	depths := make(map[string]int, len(plans))
	visiting := map[string]bool{}
	var visit func(string, int) (int, error)
	visit = func(id string, depth int) (int, error) {
		if visiting[id] {
			return 0, fmt.Errorf("cyclic action call at action.%s", id)
		}
		if depth > maxActionCallDepth {
			return 0, fmt.Errorf("action calls exceed depth %d", maxActionCallDepth)
		}
		if known := depths[id]; known != 0 {
			return known, nil
		}
		visiting[id] = true
		defer delete(visiting, id)
		parent := plans[id]
		height := 1
		for _, step := range parent.steps {
			parent.hasChoice = parent.hasChoice || step.kind == "choice"
			parent.hasStagedRoll = parent.hasStagedRoll || step.kind == "roll"
			if step.call == nil {
				continue
			}
			parent.hasChoice = parent.hasChoice || step.call.asks()
			for _, candidate := range step.call.candidates {
				child, ok := plans[candidate.actionID]
				if !ok {
					return 0, fmt.Errorf("action.%s step %s: unknown executable action.%s", id, step.id, candidate.actionID)
				}
				if err := validateActionCallCandidate(parent, child, step.call, candidate, objects); err != nil {
					return 0, fmt.Errorf("action.%s step %s: %w", id, step.id, err)
				}
				next, err := visit(candidate.actionID, depth+1)
				if err != nil {
					return 0, err
				}
				resolved := plans[candidate.actionID]
				parent.hasChoice = parent.hasChoice || resolved.hasChoice
				parent.hasStagedRoll = parent.hasStagedRoll || resolved.hasStagedRoll
				height = max(height, next+1)
			}
		}
		if height > maxActionCallDepth {
			return 0, fmt.Errorf("action.%s exceeds call depth %d", id, maxActionCallDepth)
		}
		depths[id] = height
		plans[id] = parent
		return height, nil
	}
	for _, id := range sortedDefinitionIDs(plans) {
		if _, err := visit(id, 1); err != nil {
			return err
		}
	}
	return nil
}

func validateActionCallCandidate(parent, child compiledAction, call *actionCall, candidate actionCallCandidate, objects map[string]*RulesetFields) error {
	if len(child.modes) != 0 || candidate.modeID != "" {
		mode, err := child.mode(candidate.modeID)
		if err != nil {
			return fmt.Errorf("invalid mode of action.%s: %w", candidate.actionID, err)
		}
		if call.source == "none" && mode.needsSource {
			return fmt.Errorf("mode of action.%s requires an item source", candidate.actionID)
		}
	}
	for _, id := range candidate.objects {
		if objects[id] == nil {
			return fmt.Errorf("unknown object.%s", id)
		}
	}
	if (call.source == "choose" || child.callOnly && call.source == "same") && len(candidate.objects) == 0 {
		return fmt.Errorf("action.%s requires an explicit object allowlist", candidate.actionID)
	}
	if call.source == "none" && child.selector == "source" {
		return fmt.Errorf("action.%s requires an item source", candidate.actionID)
	}
	switch call.target {
	case "none":
		if child.selector == "select(character)" || child.selector == "select(object)" || child.selector == "select(point)" {
			return fmt.Errorf("action.%s requires a target", candidate.actionID)
		}
	case "same":
		if parent.selector != child.selector || parent.selector == "" || parent.selector == "source" {
			return fmt.Errorf("action.%s must use the same target selector as its parent", candidate.actionID)
		}
		if child.spatial() && !parent.spatial() {
			return fmt.Errorf("action.%s requires spatial targeting on the parent", candidate.actionID)
		}
	case "choose":
		if child.selector != "select(character)" && child.selector != "select(object)" && child.selector != "select(point)" {
			return fmt.Errorf("action.%s does not select a target", candidate.actionID)
		}
	}
	if call.commit == "sum" {
		if parent.selector != "select(character)" && parent.selector != "self" {
			return fmt.Errorf("sum requires one character target")
		}
		if !child.callOnly || len(child.costs) != 0 || len(child.modes) != 0 || len(child.steps) == 0 {
			return fmt.Errorf("sum requires a costless internal action with steps")
		}
		for _, step := range child.steps {
			if step.kind == "apply" || step.kind == "call" || step.kind == "finish" && step.program == nil {
				return fmt.Errorf("sum requires a numeric output on every finish of a computation without writes")
			}
		}
	}
	return nil
}
