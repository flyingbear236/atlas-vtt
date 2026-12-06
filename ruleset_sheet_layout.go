package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Presentation data is deliberately kept outside the mechanical registry.
// The source is persisted as TOML; the immutable plan is rebuilt on compilation.
type rulesetSheetTab struct {
	Name      string `json:"name,omitempty"`
	HideEmpty bool   `json:"hideEmpty,omitempty"`
}
type rulesetSheetLayout struct {
	DefaultTab string                     `json:"defaultTab,omitempty"`
	TabOrder   []string                   `json:"tabOrder,omitempty"`
	Tabs       map[string]rulesetSheetTab `json:"tabs,omitempty"`
}
type rulesetSheetEntry struct {
	Tab         string            `json:"tab,omitempty"`
	Section     string            `json:"section,omitempty"`
	View        string            `json:"view,omitempty"`
	Derived     string            `json:"derived,omitempty"`
	Order       int64             `json:"order,omitempty"`
	Visibility  string            `json:"visibility,omitempty"`
	VisibleWhen string            `json:"-"`
	Preview     map[string]string `json:"-"`
}
type rulesetSheetPlan struct {
	layout     *rulesetSheetLayout
	entries    map[string]rulesetSheetEntry
	conditions map[string]*Expression
}

var sheetTabID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func sheetTable(raw any, keys ...string) (map[string]any, error) {
	table, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a table")
	}
	for key := range table {
		if !slices.Contains(keys, key) {
			return nil, fmt.Errorf("unknown field %q", key)
		}
	}
	return table, nil
}
func sheetString(table map[string]any, key string, max int) (string, error) {
	if _, ok := table[key]; !ok {
		return "", nil
	}
	value, err := rulesetString(table, key, true)
	if err == nil && (utf8.RuneCountInString(value) > max || strings.ContainsAny(value, "\r\n\x00")) {
		err = fmt.Errorf("invalid %s", key)
	}
	return value, err
}
func decodeSheetLayout(source *RulesetFields) (*rulesetSheetLayout, error) {
	if source == nil {
		return nil, nil
	}
	table, err := sheetTable(source.values, "default_tab", "tab_order", "tabs")
	if err != nil {
		return nil, err
	}
	layout := &rulesetSheetLayout{Tabs: map[string]rulesetSheetTab{}}
	if raw, ok := table["tabs"]; ok {
		tabs, ok := raw.(map[string]any)
		if !ok || len(tabs) > 28 {
			return nil, fmt.Errorf("tabs must be a table with at most 28 entries")
		}
		for id, raw := range tabs {
			if !sheetTabID.MatchString(id) {
				return nil, fmt.Errorf("invalid tab id %q", id)
			}
			fields, err := sheetTable(raw, "name", "hide_empty")
			if err != nil {
				return nil, fmt.Errorf("tabs.%s: %w", id, err)
			}
			name, err := sheetString(fields, "name", 120)
			if err != nil {
				return nil, err
			}
			if name == "" && !builtinSheetTab(id) {
				return nil, fmt.Errorf("tabs.%s.name is required", id)
			}
			tab := rulesetSheetTab{Name: name}
			if value, exists := fields["hide_empty"]; exists {
				var valid bool
				tab.HideEmpty, valid = value.(bool)
				if !valid {
					return nil, fmt.Errorf("tabs.%s.hide_empty must be boolean", id)
				}
			}
			// Built-in inventory/effects have content outside the entry layout.
			if tab.HideEmpty && builtinSheetTab(id) {
				return nil, fmt.Errorf("hide_empty is only supported for custom tabs")
			}
			layout.Tabs[id] = tab
		}
	}
	layout.DefaultTab, err = sheetString(table, "default_tab", 64)
	if err != nil {
		return nil, err
	}
	if layout.DefaultTab != "" && !layout.hasTab(layout.DefaultTab) {
		return nil, fmt.Errorf("unknown default_tab %q", layout.DefaultTab)
	}
	if raw, ok := table["tab_order"]; ok {
		layout.TabOrder, err = rulesetStrings(raw, "tab_order", false)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, id := range layout.TabOrder {
			if !layout.hasTab(id) || seen[id] {
				return nil, fmt.Errorf("unknown or duplicate tab %q", id)
			}
			seen[id] = true
		}
	}
	return layout, nil
}
func builtinSheetTab(id string) bool {
	return id == "stats" || id == "actions" || id == "inventory" || id == "effects"
}
func (l *rulesetSheetLayout) hasTab(id string) bool {
	if builtinSheetTab(id) {
		return true
	}
	if l == nil {
		return false
	}
	_, ok := l.Tabs[id]
	return ok
}

func decodeSheetEntry(raw map[string]any, layout *rulesetSheetLayout, complete bool) (rulesetSheetEntry, error) {
	var entry rulesetSheetEntry
	table, err := sheetTable(raw, "tab", "section", "view", "order", "visibility", "visible_when", "derived", "preview")
	if err != nil {
		return entry, err
	}
	for _, field := range []struct {
		key  string
		dest *string
		max  int
	}{
		{"tab", &entry.Tab, 64}, {"section", &entry.Section, 120}, {"view", &entry.View, 8}, {"derived", &entry.Derived, 8}, {"visibility", &entry.Visibility, 16}, {"visible_when", &entry.VisibleWhen, maxExpressionBytes},
	} {
		*field.dest, err = sheetString(table, field.key, field.max)
		if err != nil {
			return entry, err
		}
	}
	if entry.Tab != "" && !layout.hasTab(entry.Tab) {
		return entry, fmt.Errorf("unknown tab %q", entry.Tab)
	}
	if entry.View != "" && entry.View != "list" && entry.View != "grid" {
		return entry, fmt.Errorf("view must be list or grid")
	}
	if entry.Derived != "" && entry.Derived != "hidden" && entry.Derived != "always" {
		return entry, fmt.Errorf("derived must be hidden or always")
	}
	if entry.Visibility != "" && !slices.Contains([]string{"always", "hidden", "conditional", "technical"}, entry.Visibility) {
		return entry, fmt.Errorf("unknown visibility %q", entry.Visibility)
	}
	if raw, ok := table["order"]; ok {
		var valid bool
		entry.Order, valid = raw.(int64)
		if !valid || entry.Order < -1000000 || entry.Order > 1000000 {
			return entry, fmt.Errorf("order must be an integer between -1000000 and 1000000")
		}
	}
	if raw, ok := table["preview"]; ok {
		values, ok := raw.(map[string]any)
		if !ok || len(values) == 0 || len(values) > 4 {
			return entry, fmt.Errorf("preview requires 1–4 named expressions")
		}
		entry.Preview = map[string]string{}
		for label, value := range values {
			ref, ok := value.(string)
			if !ok || strings.TrimSpace(label) == "" || utf8.RuneCountInString(label) > 40 || strings.ContainsAny(label, "\r\n") || !(ref == "roll" || strings.HasPrefix(ref, "var.")) {
				return entry, fmt.Errorf("invalid preview reference")
			}
			entry.Preview[label] = ref
		}
	}
	if complete && entry.Visibility == "conditional" && entry.VisibleWhen == "" {
		return entry, fmt.Errorf("conditional visibility requires visible_when")
	}
	return entry, nil
}
func (s *RulesetSnapshot) compileSheetPlan(c *expressionCompiler) error {
	layout, err := decodeSheetLayout(s.SheetSource)
	if err != nil {
		return fmt.Errorf("sheet: %w", err)
	}
	plan := &rulesetSheetPlan{layout: layout, entries: map[string]rulesetSheetEntry{}, conditions: map[string]*Expression{}}
	for _, kind := range []string{"stat", "action"} {
		definitions := s.v04Document(nil)[kind]
		// Validate explicit metadata even on groups; inheritance is field-by-field.
		explicit := map[string]map[string]any{}
		for _, id := range sortedDefinitionIDs(definitions) {
			if raw, ok := definitions[id].values["ui"]; ok {
				table, ok := raw.(map[string]any)
				if !ok {
					return fmt.Errorf("%s.%s.ui must be a table", kind, id)
				}
				if _, err := decodeSheetEntry(table, layout, false); err != nil {
					return fmt.Errorf("%s.%s.ui: %w", kind, id, err)
				}
				explicit[id] = table
			}
		}
		if len(explicit) == 0 {
			continue
		}
		for _, id := range sortedDefinitionIDs(definitions) {
			fields := map[string]any{}
			if kind == "action" {
				parts, err := parseRulesetPath(id)
				if err != nil {
					return err
				}
				for i := 1; i < len(parts); i++ {
					maps.Copy(fields, explicit[rulesetPath(parts[:i])])
				}
			}
			maps.Copy(fields, explicit[id])
			if len(fields) == 0 {
				continue
			}
			entry, err := decodeSheetEntry(fields, layout, true)
			if err != nil {
				return fmt.Errorf("%s.%s.ui: %w", kind, id, err)
			}
			if len(entry.Preview) > 0 {
				if kind != "action" {
					return fmt.Errorf("%s.%s.ui.preview requires an action", kind, id)
				}
				if rulesetExecutable(definitions[id].values) {
					for _, ref := range entry.Preview {
						if c.programs["action."+id+"."+ref] == nil {
							return fmt.Errorf("action.%s.ui.preview: unknown expression %s", id, ref)
						}
					}
				}
			}
			key := kind + ":" + id
			plan.entries[key] = entry
			if entry.Visibility == "conditional" {
				// Use the existing expression language, but restrict reads to character
				// stat addresses and prohibit random numbers or action/target context.
				root, err := parseExpression(entry.VisibleWhen)
				if err != nil {
					return fmt.Errorf("%s.%s.ui.visible_when: %w", kind, id, err)
				}
				program, err := checkExpression(root, func(parts []string) (exprType, error) {
					if len(parts) < 2 || parts[0] != "stat" {
						return "", fmt.Errorf("only stat addresses are allowed")
					}
					return c.addressType(rulesetPath(parts))
				}, false)
				if err != nil {
					return fmt.Errorf("%s.%s.ui.visible_when: %w", kind, id, err)
				}
				if program.Type != exprBool {
					return fmt.Errorf("%s.%s.ui.visible_when must return boolean", kind, id)
				}
				plan.conditions[key] = program
			}
		}
	}
	if layout != nil || len(plan.entries) > 0 {
		s.sheetPlan = plan
	}
	return nil
}
func (s RulesetSnapshot) sheetForCharacter(stats map[string]StatDefinition, actions map[string]ActionDefinition) (*rulesetSheetLayout, map[string]rulesetSheetEntry) {
	if s.sheetPlan == nil {
		return nil, nil
	}
	entries := map[string]rulesetSheetEntry{}
	for id := range stats {
		key := "stat:" + id
		if entry, ok := s.sheetPlan.entries[key]; ok {
			entries[key] = entry
		}
	}
	for id := range actions {
		key := "action:" + id
		if entry, ok := s.sheetPlan.entries[key]; ok {
			entries[key] = entry
		}
	}
	return s.sheetPlan.layout, entries
}
func (s RulesetSnapshot) sheetVisibility(entries map[string]rulesetSheetEntry, effective EffectiveCharacter) map[string]bool {
	if s.sheetPlan == nil || len(s.sheetPlan.conditions) == 0 {
		return nil
	}
	var result map[string]bool
	for key, entry := range entries {
		if entry.Visibility != "conditional" {
			continue
		}
		program := s.sheetPlan.conditions[key]
		frame := ExpressionFrame{Bindings: effective.StatValues}
		value, err := frame.Evaluate(program)
		// Runtime arithmetic errors hide presentation only, never reject mechanics.
		if result == nil {
			result = map[string]bool{}
		}
		result[key] = err == nil && value.typ == exprBool && value.flag
	}
	return result
}
