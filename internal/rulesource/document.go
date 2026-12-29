package rulesource

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	defs "planar/internal/definition"
)

var V04Kinds = [...]string{"stat", "condition", "action", "effect", "object", "character", "preset", "scene_object", "obstacle", "generation", "event"}

func EqualRulesetFields(a, b *defs.RulesetFields) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.TOML() == b.TOML()
}

type V04Document map[string]map[string]*defs.RulesetFields

func HasRulesetV04Roots(root map[string]any) bool {
	if _, ok := root["sheet"]; ok {
		return true
	}
	for _, kind := range V04Kinds {
		if _, exists := root[kind]; exists {
			return true
		}
	}
	return false
}

type rulesetTablePath struct {
	explicit bool
	array    bool
	children map[string]*rulesetTablePath
}

func (p *rulesetTablePath) add(parts []string, array bool) {
	for _, part := range parts {
		if p.array {
			return
		}
		if p.children == nil {
			p.children = map[string]*rulesetTablePath{}
		}
		if p.children[part] == nil {
			p.children[part] = &rulesetTablePath{}
		}
		p = p.children[part]
	}
	p.explicit, p.array = !array, array
}

func TOMLKey(node *unstable.Node) []string {
	var parts []string
	for keys := node.Key(); keys.Next(); {
		parts = append(parts, string(keys.Node().Data))
	}
	return parts
}

func Path(parts []string) string {
	var path strings.Builder
	for i, part := range parts {
		if i != 0 {
			path.WriteByte('.')
		}
		if part != "" && strings.IndexFunc(part, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
		}) == -1 {
			path.WriteString(part)
		} else {
			quoted, _ := json.Marshal(part)
			path.Write(quoted)
		}
	}
	return path.String()
}

func ParsePath(path string) ([]string, error) {
	input := []byte("[" + path + "]")
	var parser unstable.Parser
	parser.Reset(input)
	if !parser.NextExpression() || parser.Expression().Kind != unstable.Table {
		return nil, fmt.Errorf("invalid path %q", path)
	}
	node := parser.Expression()
	parts := TOMLKey(node)
	// Ensure the last closing bracket belongs to this expression.
	for keys := node.Key(); keys.Next(); {
		if keys.IsLast() {
			raw := keys.Node().Raw
			if strings.TrimSpace(string(input[raw.Offset+raw.Length:])) != "]" {
				return nil, fmt.Errorf("invalid path %q", path)
			}
		}
	}
	if parser.NextExpression() || parser.Error() != nil {
		return nil, fmt.Errorf("invalid path %q", path)
	}
	return parts, nil
}

var ReservedFields = map[string][]string{
	"condition":    {"formula"},
	"stat":         {"name", "description", "type", "default", "resource", "movement", "vision", "vision_unit", "budget", "refill", "cost_scope", "allow_aura_reset", "token_states", "ui"},
	"effect":       {"name", "description", "tags", "primary_tag", "preview_text", "preview_vars", "target", "formula", "priority", "when", "scope", "stack", "kind", "apply", "tick_at", "tick_interval", "area_defaults", "application", "threat", "blocked_by", "spend_on", "movement_link", "movement_passage"},
	"action":       {"name", "short_name", "description", "tags", "primary_tag", "target", "target_when", "target_neighbor", "roll", "pool", "roll_info", "var", "outcomes", "success", "on", "message", "apply", "consume", "grant", "remove_effect", "range", "spatial", "spatial_category", "threat", "ignore_spatial", "ignore_obstacle_presets", "ignore_area_categories", "door", "area", "movement", "cost", "cost_scope", "modes", "steps", "call_only", "params", "returns", "reaction", "at", "turn_prompt", "turn_order", "off_turn", "npc_target_stats", "target_stats", "ui"},
	"object":       {"name", "description", "tags", "primary_tag", "actions", "action_ui", "effects", "resource_fields"},
	"scene_object": {"name", "description", "artwork", "attributes", "hover", "reactions"},
	"obstacle":     {"name", "kind", "blocks_movement", "blocks_vision", "actions", "areas", "actor_effects", "target_effects", "public_preview", "color", "line_width", "vision_side", "hide_tokens", "movement_side", "action_side", "effect_side", "movement_effect_side", "crossing_effects"},
	"character":    {"name", "appearance", "actions", "effects", "stat", "inventory", "stat_field_overrides", "hotkeys"},
	"generation":   {"name", "description", "trait", "when", "domains", "actions", "effects", "caps", "items", "traits", "chance", "pools"},
	"preset":       {"tags", "generate", "name", "appearance", "kind", "folder", "brush_only", "avatar", "artwork", "actions", "effects", "stat", "inventory", "stat_field_overrides", "hotkeys"},
}

// Reserved subtables can imply a containing entity when the author uses only
// a nested header. The field's shape distinguishes it from a namespace segment.
func implicitRulesetField(kind, key string, table map[string]any) bool {
	switch kind + "." + key {
	case "stat.ui", "action.ui", "object.action_ui", "object.resource_fields":
		return len(table) > 0
	case "stat.default":
		return table["formula"] != nil
	case "action.reaction":
		return table["trigger"] != nil
	case "action.cost", "action.modes":
		return len(table) > 0
	case "action.range":
		return table["formula"] != nil
	case "effect.area_defaults", "effect.preview_vars":
		return len(table) > 0
	case "effect.spend_on":
		return table["roll"] != nil || table["recipient"] != nil
	case "action.area":
		return table["radius"] != nil || table["shape"] != nil
	case "action.grant":
		return table["effect"] != nil || table["duration"] != nil
	case "action.apply", "effect.apply":
		return table["path"] != nil || table["formula"] != nil
	case "action.on":
		return len(table) > 0 // reject the obsolete syntax as one field, never an action namespace
	case "scene_object.attributes", "scene_object.reactions", "scene_object.hover":
		return len(table) > 0
	case "obstacle.actions", "obstacle.areas":
		return true
	case "preset.tags", "preset.generate", "generation.domains", "generation.when", "character.appearance", "preset.appearance":
		return true
	case "character.stat", "preset.stat":
		return hasSavedStatFields(table)
	}
	return false
}

func hasSavedStatFields(table map[string]any) bool {
	for key, value := range table {
		if field, ok := value.(map[string]any); ok {
			if hasSavedStatFields(field) {
				return true
			}
		} else if key == "base" || key == "current" {
			return true
		}
	}
	return false
}

func decodeRulesetV04(data []byte, root map[string]any) (V04Document, error) {
	var parser unstable.Parser
	parser.Reset(data)
	paths := &rulesetTablePath{}
	for parser.NextExpression() {
		expr := parser.Expression()
		if expr.Kind == unstable.Table || expr.Kind == unstable.ArrayTable {
			paths.add(TOMLKey(expr), expr.Kind == unstable.ArrayTable)
		}
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}
	doc := V04Document{}
	if raw, exists := root["sheet"]; exists {
		table, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("sheet must be a table")
		}
		fields, err := defs.NewRulesetFields(table)
		if err != nil {
			return nil, err
		}
		doc["sheet"] = map[string]*defs.RulesetFields{"layout": fields}
	}
	for _, kind := range V04Kinds {
		raw, exists := root[kind]
		if !exists {
			continue
		}
		namespace, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a table of definitions", kind)
		}
		entities := map[string]*defs.RulesetFields{}
		path := paths.children[kind]
		for _, id := range defs.SortedIDs(namespace) {
			child := (*rulesetTablePath)(nil)
			if path != nil {
				child = path.children[id]
			}
			if err := collectRulesetEntities(kind, []string{id}, namespace[id], child, entities); err != nil {
				return nil, err
			}
		}
		doc[kind] = entities
	}
	return doc, nil
}

// Explicit headers declare entities. Reserved subtables belong to the enclosing
// entity. Dotted assignments and inline tables can describe arbitrary fields.
func collectRulesetEntities(kind string, parts []string, raw any, path *rulesetTablePath, entities map[string]*defs.RulesetFields) error {
	if err := defs.ValidateID(parts[len(parts)-1]); err != nil {
		return fmt.Errorf("%s.%s: invalid path segment: %w", kind, Path(parts), err)
	}
	table, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("%s.%s must be a definition table", kind, Path(parts))
	}
	if path == nil {
		path = &rulesetTablePath{explicit: true}
	}
	entity := path.explicit || len(path.children) == 0
	for field, value := range table {
		child := path.children[field]
		nested, isTable := value.(map[string]any)
		// Implicit TOML parents with fields (via dotted assignments or
		// reserved subtables) can also declare an entity.
		if !isTable || child == nil || implicitRulesetField(kind, field, nested) {
			entity = true
		}
	}
	var fields map[string]any
	if entity {
		fields = make(map[string]any, len(table))
	}
	for _, field := range defs.SortedIDs(table) {
		value := table[field]
		child := path.children[field]
		if entity && (child == nil || child.array || slices.Contains(ReservedFields[kind], field)) {
			fields[field] = value
			continue
		}
		if err := collectRulesetEntities(kind, append(parts, field), value, child, entities); err != nil {
			return err
		}
	}
	if entity {
		id := Path(parts)
		definition, err := defs.NewRulesetFields(fields)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", kind, id, err)
		}
		entities[id] = definition
	}
	return nil
}

func V04Source(data []byte) (V04Document, bool, error) {
	var root map[string]any
	if err := toml.Unmarshal(data, &root); err != nil {
		return nil, false, err
	}
	if !HasRulesetV04Roots(root) || IsSavedCharacterTOML(root) {
		return nil, false, nil
	}
	doc, err := DecodeV04Source(data, root)
	return doc, true, err
}

func DecodeV04Source(data []byte, root map[string]any) (V04Document, error) {
	for key := range root {
		if key != "sheet" && !slices.Contains(V04Kinds[:], key) {
			return nil, fmt.Errorf("unexpected v0.4 root field %q", key)
		}
	}
	return decodeRulesetV04(data, root)
}

func EqualV04Documents(a, b V04Document) bool {
	if !EqualRulesetFields(a["sheet"]["layout"], b["sheet"]["layout"]) {
		return false
	}
	for _, kind := range V04Kinds {
		if !maps.EqualFunc(a[kind], b[kind], EqualRulesetFields) {
			return false
		}
	}
	return true
}

func String(fields map[string]any, key string, required bool) (string, error) {
	raw, exists := fields[key]
	if !exists && !required {
		return "", nil
	}
	value, ok := raw.(string)
	if required && (!ok || strings.TrimSpace(value) == "") {
		return "", fmt.Errorf("%s must be a nonempty string", key)
	}
	if !ok {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return value, nil
}

func Strings(raw any, field string, scalar bool) ([]string, error) {
	if value, ok := raw.(string); ok && scalar && strings.TrimSpace(value) != "" {
		return []string{value}, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array of strings", field)
	}
	result := make([]string, 0, len(list))
	for _, item := range list {
		value, ok := item.(string)
		if !ok || strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("%s entries must be nonempty strings", field)
		}
		result = append(result, value)
	}
	return result, nil
}
