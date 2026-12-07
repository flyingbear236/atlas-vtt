package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	maxActionSteps   = 24
	maxStepChoices   = 8
	maxStepValueSize = 256
)

type actionStepEdge struct {
	id, name string
	value    any
	next     int
}

type actionStep struct {
	id, kind, name, description string
	conditional                 bool
	next                        int
	edges                       []actionStepEdge
	outcomes                    []actionOutcomeCase
	program                     *Expression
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

func checkStepFields(table map[string]any, allowed string) error {
	fields := strings.Fields(allowed)
	for _, key := range sortedDefinitionIDs(table) {
		if !slices.Contains(fields, key) {
			return fmt.Errorf("unexpected field %q", key)
		}
	}
	return nil
}

func parseStepEdges(raw any, indices map[string]int, index int, choices bool) ([]actionStepEdge, exprType, error) {
	limit := maxBranchOutcomes - 1
	if choices {
		limit = maxStepChoices
	}
	tables, err := actionStepTableList(raw, limit)
	if err != nil {
		return nil, "", err
	}
	edges := make([]actionStepEdge, 0, len(tables))
	seen := map[any]bool{}
	var typ exprType
	for _, table := range tables {
		edge := actionStepEdge{}
		fields := "value name next"
		if choices {
			fields = "id name next"
		}
		if err := checkStepFields(table, fields); err != nil {
			return nil, "", err
		}
		edge.name, err = rulesetString(table, "name", choices)
		if err != nil {
			return nil, "", err
		}
		if err := validateText("name", edge.name, MaxDefinitionNameRunes, !choices); err != nil {
			return nil, "", err
		}
		if choices {
			edge.id, _ = table["id"].(string)
			if err := validateID(edge.id); err != nil {
				return nil, "", fmt.Errorf("choice id: %w", err)
			}
			if len(edge.id) > maxStepValueSize {
				return nil, "", fmt.Errorf("choice id is too long")
			}
			edge.value = edge.id
		} else {
			edge.value = table["value"]
			switch value := edge.value.(type) {
			case string:
				if len(value) > maxStepValueSize {
					return nil, "", fmt.Errorf("case value is too long")
				}
			case bool, int64:
			default:
				return nil, "", fmt.Errorf("case value must be boolean, integer or text")
			}
		}
		valueType := literalType(edge.value)
		if seen[edge.value] || typ != "" && typ != valueType {
			return nil, "", fmt.Errorf("cases or options must be unique and have the same type")
		}
		seen[edge.value], typ = true, valueType
		edge.next, err = nextActionStep(table["next"], indices, index)
		if err != nil {
			return nil, "", err
		}
		edges = append(edges, edge)
	}
	return edges, typ, nil
}

func nextActionStep(raw any, indices map[string]int, index int) (int, error) {
	id, _ := raw.(string)
	next, ok := indices[id]
	if !ok || next <= index {
		return -1, fmt.Errorf("next must reference a later step, got %q", id)
	}
	return next, nil
}

func parseActionSteps(body map[string]any) ([]actionStepDefinition, error) {
	for _, key := range []string{"roll", "success", "var", "apply", "area", "grant", "consume", "message", "on"} {
		if _, ok := body[key]; ok {
			return nil, fmt.Errorf("%s must be declared in steps for a staged action", key)
		}
	}
	tables, err := actionStepTableList(body["steps"], maxActionSteps)
	if err != nil {
		return nil, err
	}
	indices := make(map[string]int, len(tables))
	for i, table := range tables {
		id, _ := table["id"].(string)
		if err := validateID(id); err != nil {
			return nil, fmt.Errorf("steps.%d.id: %w", i, err)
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
		out := step.available
		if step.result != "" {
			out = maps.Clone(out)
			out[step.id] = step.result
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
	allowed := "id kind name description"
	var err error
	step.name, err = rulesetString(table, "name", step.kind == "roll" || step.kind == "choice" || step.kind == "call")
	if err != nil {
		return step, err
	}
	if err := validateText("name", step.name, MaxDefinitionNameRunes, true); err != nil {
		return step, err
	}
	step.description, err = rulesetString(table, "description", false)
	if err != nil {
		return step, err
	}
	if err := validateText("description", step.description, MaxDefinitionDescriptionRunes, true); err != nil {
		return step, err
	}
	switch step.kind {
	case "target":
		if i != 0 || !strings.HasPrefix(selector, "select(") {
			return step, fmt.Errorf("target must be the first step of an action with a selected target")
		}
	case "roll":
		allowed += " formula"
		step.result, step.input = exprNumber, exprNumber
	case "calculate":
		allowed += " formula type"
		step.result = stepScalarType(table["type"])
		if step.result == "" {
			return step, fmt.Errorf("calculate requires type number, boolean or text")
		}
		step.input = step.result
	case "branch":
		allowed += " cases"
		if _, hasFormula := table["formula"]; hasFormula {
			allowed += " formula"
			step.edges, step.input, err = parseStepEdges(table["cases"], indices, i, false)
		} else {
			allowed += " otherwise"
			step.outcomeSpecs, err = parseNamedBranch(table, indices, i)
			step.result = exprText
		}
	case "choice":
		allowed += " options"
		step.result = exprText
		step.edges, _, err = parseStepEdges(table["options"], indices, i, true)
	case "call":
		allowed += " count candidates commit source target optional"
		step.call, err = parseActionCall(table)
		if err == nil && step.call.commit == "sum" {
			step.result = exprNumber
		}
		if err == nil {
			err = rulesetExpression(table, "count")
		}
	case "apply":
		allowed += " apply area grant consume message"
		if table["apply"] == nil && table["area"] == nil && table["grant"] == nil && table["consume"] == nil && table["message"] == nil {
			return step, fmt.Errorf("apply requires at least one consequence")
		}
	case "finish":
		allowed += " output"
		err = rulesetExpression(table, "output")
	default:
		return step, fmt.Errorf("unknown step kind %q", step.kind)
	}
	if err != nil {
		return step, err
	}
	if step.input != "" {
		if _, err := rulesetString(table, "formula", true); err != nil {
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
	return step, checkStepFields(table, allowed)
}
