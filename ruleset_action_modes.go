package main

import (
	"errors"
	"fmt"
	"strings"
)

const maxActionModes = 16

var (
	errActionModeRequired     = errors.New("выберите способ выполнения действия")
	errActionModeUnknown      = errors.New("неизвестный способ выполнения действия")
	errActionModeInapplicable = errors.New("выбранный способ выполнения недоступен")
	errActionModeCost         = errors.New("не удалось рассчитать стоимость выбранного способа")
)

type actionModeSpec struct {
	id, name, when string
	costs          [][]actionCostEntry
}

type compiledActionMode struct {
	id, name    string
	when        *Expression
	costs       [][]actionCostEntry
	needsSource bool
}

func parseActionModes(raw any, stats map[string]StatDefinition) ([]actionModeSpec, error) {
	table, ok := raw.(map[string]any)
	if !ok || len(table) == 0 || len(table) > maxActionModes {
		return nil, fmt.Errorf("modes must be a table with 1–%d ways to execute the action", maxActionModes)
	}
	modes := make([]actionModeSpec, 0, len(table))
	for _, id := range sortedDefinitionIDs(table) {
		path := actionModePath(id)
		if err := validateID(id); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		fields, ok := table[id].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a table", path)
		}
		for _, field := range sortedDefinitionIDs(fields) {
			if field != "name" && field != "when" && field != "cost" {
				return nil, fmt.Errorf("%s: unknown field %q", path, field)
			}
		}
		name, _ := fields["name"].(string)
		if err := validateText("name", name, MaxDefinitionNameRunes, false); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := rulesetExpression(fields, "when"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		when, _ := fields["when"].(string)
		mode := actionModeSpec{id: id, name: name, when: when}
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
	return rulesetPath([]string{"modes", id})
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

func (m compiledActionMode) applicable(frame *ExpressionFrame) (bool, error) {
	if m.needsSource && frame.Bindings["source"] == nil {
		return false, nil
	}
	if m.when == nil {
		return true, nil
	}
	value, err := frame.Evaluate(m.when)
	return value.flag, err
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
