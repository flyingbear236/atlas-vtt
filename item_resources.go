package main

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// Explicit resource declarations are the only source of resource labels and defaults.
type itemResourceField struct {
	path []string
	name string
}
type itemResourceView struct {
	Path  []string `json:"path"`
	Name  string   `json:"name"`
	Value *string  `json:"value,omitempty"`
}
type itemSpendView struct {
	Name        string `json:"name"`
	Amount      string `json:"amount,omitempty"`
	Conditional bool   `json:"conditional,omitempty"`
}

func itemFieldPath(path []string) bool {
	return len(path) > 0 && len(path) <= 5 && !slices.Contains([]string{"id", "object", "equipped", "name", "description", "actions", "effects", "effect_overrides", "resource_fields"}, path[0])
}

// Use the same nested path semantics as customSavedField. In particular a
// literal key containing a dot is not interchangeable with two path segments.
func itemFieldValue(fields map[string]any, path []string) (any, bool) {
	var raw any = fields
	for _, key := range path {
		table, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		raw, ok = table[key]
		if !ok {
			return nil, false
		}
	}
	return raw, true
}

func numericItemField(fields map[string]any, path []string) (StatValue, bool) {
	raw, ok := itemFieldValue(fields, path)
	if !ok {
		return StatValue{}, false
	}
	typ := rulesetStatType(raw)
	if typ != StatTypeInteger && typ != StatTypeNumber {
		return StatValue{}, false
	}
	value, err := tomlStatValue(raw, typ)
	return value, err == nil
}
func declaredItemResources(object *RulesetFields) (map[string]itemResourceField, error) {
	result := map[string]itemResourceField{}
	if object == nil {
		return result, nil
	}
	raw, exists := object.values["resource_fields"]
	if !exists {
		return result, nil
	}
	table, ok := raw.(map[string]any)
	if !ok || len(table) > 32 {
		return nil, fmt.Errorf("resource_fields must be a table of up to 32 field labels")
	}
	for key, v := range table {
		path, err := parseRulesetPath(key)
		name, ok := v.(string)
		if err != nil || !itemFieldPath(path) || !ok || validateText("resource name", name, 120, false) != nil {
			return nil, fmt.Errorf("invalid resource_fields entry %q", key)
		}
		if _, ok := numericItemField(object.values, path); !ok {
			return nil, fmt.Errorf("resource_fields %q requires a numeric default on the object", key)
		}
		canonical := rulesetPath(path)
		if _, exists := result[canonical]; exists {
			return nil, fmt.Errorf("duplicate resource field %q", canonical)
		}
		result[canonical] = itemResourceField{path, strings.TrimSpace(name)}
	}
	return result, nil
}

// A nested resource override must not hide definition-only properties in the
// same table (e.g. stock.capacity). Only resource-bearing roots need a merge.
func mergeItemResourceTables(fields, defaults, saved map[string]any, resources map[string]itemResourceField) {
	if len(resources) == 0 {
		return
	}
	seen := map[string]bool{}
	for _, field := range resources {
		if len(field.path) < 2 {
			continue
		}
		root := field.path[0]
		if seen[root] {
			continue
		}
		seen[root] = true
		base, ok := defaults[root].(map[string]any)
		if !ok {
			continue
		}
		override, ok := saved[root].(map[string]any)
		if !ok {
			continue
		}
		fields[root] = mergeItemResourceTable(base, override)
	}
}
func mergeItemResourceTable(base, override map[string]any) map[string]any {
	merged := maps.Clone(base)
	for key, value := range override {
		if child, ok := value.(map[string]any); ok {
			if prior, ok := base[key].(map[string]any); ok {
				merged[key] = mergeItemResourceTable(prior, child)
				continue
			}
		}
		merged[key] = value
	}
	return merged
}

func sourceWritePath(a compiledAction, write *actionApply) []string {
	if len(write.path) < 2 || (write.path[0] != "source" && !(write.path[0] == "target" && a.selector == "source")) {
		return nil
	}
	path := write.path[1:]
	if !itemFieldPath(path) {
		return nil
	}
	return path
}
func eachItemConsequence(a compiledAction, visit func(actionConsequences, bool)) {
	visit(a.direct, false)
	for _, outcome := range a.outcomes {
		visit(outcome.consequences, true)
	}
	for _, step := range a.steps {
		if step.kind == "apply" {
			visit(step.consequences, true)
		}
	}
}
func itemResourceViews(registry EffectiveRegistry, item InventoryItem) []itemResourceView {
	if registry.mechanics == nil {
		return nil
	}
	fields := registry.mechanics.objects[item.ObjectID].resources
	if len(fields) == 0 {
		return nil
	}
	var saved map[string]any
	if item.Fields != nil {
		saved = item.Fields.values
	}
	var result []itemResourceView
	for _, key := range sortedDefinitionIDs(fields) {
		field := fields[key]
		v, ok := numericItemField(saved, field.path)
		view := itemResourceView{Path: field.path, Name: field.name}
		if ok {
			text := fmt.Sprint(v.Interface())
			view.Value = &text
		}
		result = append(result, view)
	}
	return result
}

// Only explicitly declared defaults are copied. Existing items, including an
// empty magazine, are never refilled by reading or editing their definition.
func initializeItemResources(item *InventoryItem, object *RulesetFields) error {
	fields, err := declaredItemResources(object)
	if err != nil || len(fields) == 0 {
		return err
	}
	var saved map[string]any
	if item.Fields != nil {
		saved = maps.Clone(item.Fields.values)
	} else {
		saved = map[string]any{}
	}
	for _, key := range sortedDefinitionIDs(fields) {
		path := fields[key].path
		if _, exists := itemFieldValue(saved, path); exists {
			actual, ok := numericItemField(saved, path)
			expected, _ := numericItemField(object.values, path)
			if !ok || actual.Type() != expected.Type() {
				return fmt.Errorf("invalid item resource %q", key)
			}
			continue
		}
		raw, _ := itemFieldValue(object.values, path)
		parent := saved
		for _, part := range path[:len(path)-1] {
			child, ok := parent[part].(map[string]any)
			if parent[part] != nil && !ok {
				return fmt.Errorf("resource default conflicts with %q", part)
			}
			if child == nil {
				child = map[string]any{}
			} else {
				child = maps.Clone(child)
			}
			parent[part] = child
			parent = child
		}
		parent[path[len(path)-1]] = raw
	}
	item.Fields, err = newRulesetFields(saved)
	return err
}

// Quote only unconditional source decreases whose formulas can be evaluated
// without dice or a chosen target. Unknown/conditional writes remain explicit.
// This is an estimate of consequences, not an additional mechanical cost.
func itemSpendPreviews(action compiledAction, frame *ExpressionFrame, registry EffectiveRegistry, item InventoryItem) []itemSpendView {
	if registry.mechanics == nil {
		return nil
	}
	fields := registry.mechanics.objects[item.ObjectID].resources
	var saved map[string]any
	if item.Fields != nil {
		saved = item.Fields.values
	}
	staged := map[string]StatValue{}
	unknown := map[string]bool{}
	var bindings map[string]any
	var locals map[string]*Expression
	var result []itemSpendView
	for _, write := range action.direct.apply {
		path := sourceWritePath(action, write)
		if path == nil {
			continue
		}
		key := rulesetPath(path)
		field, ok := fields[key]
		if !ok || unknown[key] {
			continue
		}
		before, ok := staged[key]
		if !ok {
			before, ok = numericItemField(saved, path)
		}
		if !ok {
			continue
		}
		if bindings == nil {
			bindings = maps.Clone(frame.Bindings)
			locals = maps.Clone(frame.Locals)
			delete(locals, "roll")
		}
		bindings["value"] = before.Interface()
		eval := &ExpressionFrame{Bindings: bindings, Locals: locals, RNG: previewNoDiceRNG{}}
		after, err := eval.Evaluate(write.formula)
		if err != nil {
			unknown[key] = true
			result = append(result, itemSpendView{Name: field.name, Conditional: true})
			continue
		}
		value, err := tomlStatValue(after.scalar(), before.Type())
		if err != nil {
			unknown[key] = true
			result = append(result, itemSpendView{Name: field.name, Conditional: true})
			continue
		}
		staged[key] = value
		a, errA := exprScalar(before.Interface())
		b, errB := exprScalar(value.Interface())
		if errA != nil || errB != nil {
			continue
		}
		delta := new(big.Rat).Sub(a.num, b.num)
		if delta.Sign() > 0 {
			result = append(result, itemSpendView{Name: field.name, Amount: delta.RatString()})
		}
	}
	if action.direct.consume {
		result = append(result, itemSpendView{Name: inventoryItemName(registry.Objects, item), Amount: "1"})
	}
	// Conditional/step writes cannot be predicted without choosing their path.
	seen := unknown
	eachItemConsequence(action, func(block actionConsequences, conditional bool) {
		if !conditional {
			return
		}
		for _, write := range block.apply {
			if len(fields) == 0 {
				break
			}
			path := sourceWritePath(action, write)
			if path == nil {
				continue
			}
			key := rulesetPath(path)
			field, ok := fields[key]
			if !ok || seen[key] {
				continue
			}
			if _, numeric := numericItemField(saved, path); !numeric {
				continue
			}
			seen[key] = true
			result = append(result, itemSpendView{Name: field.name, Conditional: true})
		}
		if block.consume && !seen["\x00consume"] {
			seen["\x00consume"] = true
			result = append(result, itemSpendView{Name: inventoryItemName(registry.Objects, item), Amount: "1", Conditional: true})
		}
	})
	return result
}

func initializeInventoryResources(items []InventoryItem, objects map[string]*RulesetFields) error {
	for i := range items {
		if err := initializeItemResources(&items[i], objects[items[i].ObjectID]); err != nil {
			return fmt.Errorf("inventory %q: %w", items[i].ID, err)
		}
	}
	return nil
}
