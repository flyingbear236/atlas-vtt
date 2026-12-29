package server

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"planar/internal/appearance"
	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

const v04RollCommandIssue = "use actionExecute for Ruleset v0.4 actions"

func rulesetV04Manifest(source string, doc rulesource.V04Document) RulesetFileManifest {
	return RulesetFileManifest{
		Digest: rulesetFileDigest(source), Source: source, V04: true, HasSheet: doc["sheet"]["layout"] != nil,
		Stats: defs.SortedIDs(doc["stat"]), Actions: defs.SortedIDs(doc["action"]),
		Effects: defs.SortedIDs(doc["effect"]), Objects: defs.SortedIDs(doc["object"]),
		Characters: defs.SortedIDs(doc["character"]), Presets: defs.SortedIDs(doc["preset"]), SceneObjects: defs.SortedIDs(doc["scene_object"]),
		Generation: defs.SortedIDs(doc["generation"]), Obstacles: defs.SortedIDs(doc["obstacle"]),
		Conditions: defs.SortedIDs(doc["condition"]),
		Events:     defs.SortedIDs(doc["event"]),
	}
}

func encodeRulesetV04(doc rulesource.V04Document) []byte {
	var out strings.Builder
	if fields := doc["sheet"]["layout"]; fields != nil {
		fmt.Fprintf(&out, "[sheet]\n%s\n", fields.TOML())
	}
	for _, kind := range rulesource.V04Kinds {
		for _, id := range defs.SortedIDs(doc[kind]) {
			fmt.Fprintf(&out, "[%s.%s]\n%s\n", kind, id, doc[kind][id].TOML())
		}
	}
	if out.Len() == 0 {
		return []byte("[stat]\n")
	}
	return []byte(out.String())
}

func (s RulesetSnapshot) v04Document(manifest *RulesetFileManifest) rulesource.V04Document {
	doc := rulesource.V04Document{
		"stat": {}, "action": {}, "condition": s.Conditions, "effect": s.Registry.Effects, "event": s.Events,
		"object": s.Registry.Objects, "character": s.Characters, "preset": {}, "scene_object": s.SceneObjects, "obstacle": s.ObstaclePresets, "generation": s.Generation,
	}
	for id, stat := range s.Registry.Stats {
		if stat.V04 != nil {
			doc["stat"][id] = stat.V04
		}
	}
	for id, action := range s.Registry.Actions {
		if action.V04 != nil {
			doc["action"][id] = action.V04
		}
	}
	for id, preset := range s.Registry.Presets {
		if preset.Source != nil {
			doc["preset"][id] = preset.Source
		}
	}
	if s.SheetSource != nil && (manifest == nil || manifest.HasSheet) {
		doc["sheet"] = map[string]*defs.RulesetFields{"layout": s.SheetSource}
	}
	if manifest == nil {
		return doc
	}
	for kind, ids := range map[string][]string{
		"stat": manifest.Stats, "action": manifest.Actions, "condition": manifest.Conditions, "effect": manifest.Effects,
		"event":  manifest.Events,
		"object": manifest.Objects, "character": manifest.Characters, "preset": manifest.Presets, "scene_object": manifest.SceneObjects, "obstacle": manifest.Obstacles, "generation": manifest.Generation,
	} {
		owned := make(map[string]*defs.RulesetFields, len(ids))
		for _, id := range ids {
			owned[id] = doc[kind][id]
		}
		doc[kind] = owned
	}
	return doc
}

func (s RulesetSnapshot) usesV04() bool {
	for _, file := range s.Files {
		if file.V04 {
			return true
		}
	}
	return false
}

func (s RulesetSnapshot) executionDiagnostic() string {
	if s.usesV04() && s.actionPlans == nil {
		return "Ruleset v0.4 actions have not been compiled"
	}
	return ""
}

func (s RulesetSnapshot) ExecutionReady() bool { return s.executionDiagnostic() == "" }

func rulesetExpression(fields map[string]any, key string) error {
	if _, exists := fields[key]; !exists {
		return nil
	}
	_, err := rulesource.String(fields, key, true)
	return err
}

func rulesetStatType(raw any) defs.StatType {
	switch raw.(type) {
	case int64:
		return defs.StatTypeInteger
	case float64:
		return defs.StatTypeNumber
	case bool:
		return defs.StatTypeBoolean
	case string:
		return defs.StatTypeString
	default:
		return ""
	}
}

func decodeRulesetV04Stat(id string, fields *defs.RulesetFields) (defs.StatDefinition, error) {
	f := fields.Values()
	name, err := rulesource.String(f, "name", false)
	if err != nil {
		return defs.StatDefinition{}, err
	}
	if _, err := rulesource.String(f, "description", false); err != nil {
		return defs.StatDefinition{}, err
	}
	def := defs.StatDefinition{ID: id, Name: name, V04: fields}
	if raw, exists := f["type"]; exists {
		switch raw {
		case "integer", "number", "boolean", "string":
			def.Type = defs.StatType(raw.(string))
		default:
			return def, fmt.Errorf("type must be integer, number, boolean or string")
		}
	}
	if raw, exists := f["resource"]; exists {
		resource, ok := raw.(bool)
		if !ok {
			return def, fmt.Errorf("resource must be boolean")
		}
		if resource {
			def.Kind = defs.StatKindResource
		}
	}
	if raw, exists := f["movement"]; exists {
		value, ok := raw.(bool)
		if !ok {
			return def, fmt.Errorf("movement must be boolean")
		}
		def.Movement = value
		if value && (!def.IsResource() || (def.Type != "" && def.Type != defs.StatTypeInteger)) {
			return def, fmt.Errorf("movement requires an integer resource")
		}
	}
	if raw, exists := f["allow_aura_reset"]; exists {
		enabled, ok := raw.(bool)
		if !ok || enabled && (def.IsResource() || def.Type != "" && def.Type != defs.StatTypeInteger || f["default"] != int64(0)) {
			return def, fmt.Errorf("allow_aura_reset must be boolean and requires a non-resource integer with default 0")
		}
	}
	if raw, exists := f["turn_cost_percent"]; exists {
		amount, ok := turnCostPercent(raw)
		if !def.Movement || !ok || amount < 0 || amount > 100 {
			return def, fmt.Errorf("turn_cost_percent requires a movement resource and a number between 0 and 100")
		}
	}
	if raw, exists := f["turn_cost_enabled"]; exists {
		if _, ok := raw.(bool); !ok || f["turn_cost_percent"] == nil || !def.Movement {
			return def, fmt.Errorf("turn_cost_enabled requires turn_cost_percent and must be boolean")
		}
	}
	if raw, exists := f["budget"]; exists {
		value, ok := raw.(bool)
		if !ok {
			return def, fmt.Errorf("budget must be boolean")
		}
		def.Budget = value
	}
	if raw, exists := f["refill"]; exists {
		value, ok := raw.(string)
		if !ok || !validRefillPhase(value, def.Movement) {
			return def, fmt.Errorf("invalid refill phase for resource (turn_start, turn_end, each_turn_start, other_turn_start, round_start, cycle_start or never)")
		}
		if !def.IsResource() {
			return def, fmt.Errorf("refill requires a numeric resource")
		}
		def.Refill = value
	}
	if raw, exists := f["cost_scope"]; exists {
		value, ok := raw.(string)
		if !ok || !validCostScope(value) || !def.IsResource() {
			return def, fmt.Errorf("cost_scope requires a resource and always, combat or outside_combat")
		}
		def.CostScope = value
	}
	if (def.Budget || def.Refill != "" || def.CostScope != "") && (!def.IsResource() || (def.Type != "" && def.Type != defs.StatTypeInteger && def.Type != defs.StatTypeNumber)) {
		return def, fmt.Errorf("budget, refill and cost_scope require a numeric resource")
	}
	raw := f["default"]
	if formula, ok := raw.(map[string]any); ok {
		if len(formula) != 1 {
			return def, fmt.Errorf("default must be a scalar or { formula = ... }")
		}
		_, err := rulesource.String(formula, "formula", true)
		return def, err
	}
	inferred := rulesetStatType(raw)
	if inferred == "" {
		return def, fmt.Errorf("default must be an integer, number, boolean, string or formula")
	}
	if def.Type == "" {
		def.Type = inferred
	} else if def.Type != inferred && !(def.Type == defs.StatTypeNumber && inferred == defs.StatTypeInteger) {
		return def, fmt.Errorf("default has type %q, expected %q", inferred, def.Type)
	}
	if def.Movement && def.Type != defs.StatTypeInteger {
		return def, fmt.Errorf("movement requires an integer resource")
	}
	if (def.Budget || def.Refill != "" || def.CostScope != "") && def.Type != defs.StatTypeInteger && def.Type != defs.StatTypeNumber {
		return def, fmt.Errorf("budget, refill and cost_scope require a numeric resource")
	}
	value, err := tomlStatValue(raw, def.Type)
	def.Default = &value
	return def, err
}

func decodeRulesetV04Action(id string, fields *defs.RulesetFields) (ActionDefinition, error) {
	name, err := rulesource.String(fields.Values(), "name", false)
	if err != nil {
		return ActionDefinition{}, err
	}
	shortName, err := rulesource.String(fields.Values(), "short_name", false)
	if err != nil {
		return ActionDefinition{}, err
	}
	shortName = strings.TrimSpace(shortName)
	if err := defs.ValidateText("short_name", shortName, defs.MaxDefinitionNameRunes, true); err != nil {
		return ActionDefinition{}, err
	}
	description, err := rulesource.String(fields.Values(), "description", false)
	if err != nil {
		return ActionDefinition{}, err
	}
	tags, err := definitionTags(fields.Values())
	return ActionDefinition{ID: id, Name: name, ShortName: shortName, Description: description, Tags: tags, V04: fields}, err
}

func (s RulesetSnapshot) hasV04Reference(kind, id string) bool {
	switch kind {
	case "stat":
		return s.Registry.Stats[id].V04 != nil
	case "action":
		return s.Registry.Actions[id].V04 != nil
	case "effect":
		return s.Registry.Effects[id] != nil
	case "object":
		return s.Registry.Objects[id] != nil
	}
	return false
}

func (s RulesetSnapshot) validateV04Reference(kind, ref string) error {
	parts, err := rulesource.ParsePath(ref)
	if err != nil {
		return err
	}
	if len(parts) < 2 || parts[0] != kind || !s.hasV04Reference(kind, rulesource.Path(parts[1:])) {
		return fmt.Errorf("unknown %s reference %q", kind, ref)
	}
	return nil
}

func (s RulesetSnapshot) validateV04Grants(f map[string]any, application string) error {
	for _, grant := range []struct{ field, kind string }{{"actions", "action"}, {"effects", "effect"}} {
		if raw, exists := f[grant.field]; exists {
			refs, err := rulesource.Strings(raw, grant.field, false)
			if err != nil {
				return err
			}
			for _, ref := range refs {
				if grant.kind == "effect" {
					parts, err := rulesource.ParsePath(ref)
					if err == nil && len(parts) > 1 {
						if def := s.Registry.Effects[rulesource.Path(parts[1:])]; def != nil {
							if def.Values()["kind"] == "periodic" {
								return fmt.Errorf("periodic effects require grant.effect")
							}
							if !effectAllowsApplication(def.Values(), application) {
								return fmt.Errorf("effect %s does not allow %s", ref, application)
							}
						}
					}
				}
				if err := s.validateV04Reference(grant.kind, ref); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func effectAllowsApplication(f map[string]any, mode string) bool {
	modes, err := rulesource.Strings(f["application"], "application", false)
	return err == nil && slices.Contains(modes, mode)
}

func (s RulesetSnapshot) validateV04Effect(f map[string]any) error {
	if raw, exists := f["threat"]; exists {
		if _, ok := raw.(bool); !ok {
			return fmt.Errorf("threat requires a boolean")
		}
	}
	modes, err := rulesource.Strings(f["application"], "application", false)
	if err != nil || len(modes) == 0 {
		return fmt.Errorf("application requires equipment, character, area or action")
	}
	seen := map[string]bool{}
	for _, mode := range modes {
		if seen[mode] || !slices.Contains([]string{"equipment", "character", "area", "action"}, mode) {
			return fmt.Errorf("invalid effect application %q", mode)
		}
		seen[mode] = true
	}
	if f["area_defaults"] != nil && !seen["area"] {
		return fmt.Errorf("area_defaults requires application area")
	}
	if raw, exists := f["movement_passage"]; exists {
		rule, err := parseMovementPassage(raw)
		if err != nil {
			return err
		}
		for _, preset := range rule.presets {
			if s.ObstaclePresets[preset] == nil {
				return fmt.Errorf("unknown movement_passage obstacle preset %q", preset)
			}
		}
		if seen["equipment"] || seen["area"] || f["when"] != nil || f["kind"] == "periodic" || f["scope"] == "source" {
			return fmt.Errorf("movement_passage requires a character or action effect; put conditions on the grant")
		}
	}
	if raw, exists := f["movement_link"]; exists {
		link, err := parseMovementLink(raw)
		if err != nil {
			return err
		}
		if len(seen) != 1 || !seen["action"] || f["when"] != nil || f["kind"] == "periodic" && !link.follow {
			return fmt.Errorf("movement_link requires an unconditional action effect; periodic effects require follow")
		}
	}
	if raw, exists := f["blocked_by"]; exists {
		ref, ok := raw.(string)
		if !ok || seen["equipment"] || seen["character"] {
			return fmt.Errorf("blocked_by requires an effect reference and action or area application")
		}
		if err := s.validateV04Reference("effect", ref); err != nil {
			return fmt.Errorf("blocked_by: %w", err)
		}
	}
	if raw, exists := f["spend_on"]; exists {
		if len(seen) != 1 || !seen["action"] || f["kind"] == "periodic" {
			return fmt.Errorf("spend_on requires an action-only modifier")
		}
		if _, err := parseEffectSpend(raw); err != nil {
			return err
		}
	}
	defaults, err := readManualAreaDefaults(f)
	if err != nil {
		return err
	}
	if err := defaults.AreaSpatial.validate(s.Registry.Effects, true); err != nil {
		return err
	}
	if v, ok := f["tick_at"]; ok && (f["kind"] != "periodic" || !validEffectPhase(v)) {
		return fmt.Errorf("tick_at requires a periodic effect and immediate, turn_start or turn_end")
	}
	if v, ok := f["tick_interval"]; ok {
		if f["kind"] != "periodic" || tickIntervalMS(v) == 0 {
			return fmt.Errorf("tick_interval requires a periodic effect and 1–86400 seconds, whole milliseconds")
		}
		if f["tick_at"] == "immediate" {
			return fmt.Errorf("immediate effects cannot define tick_interval")
		}
	}
	switch f["kind"] {
	case "periodic":
		for _, key := range []string{"formula", "target", "when", "scope", "stack", "priority"} {
			if f[key] != nil {
				return fmt.Errorf("periodic effect cannot define %s", key)
			}
		}
		if err := s.validateV04Apply(f["apply"], "self", false); err != nil {
			return err
		}
		path, _ := rulesource.ParsePath(f["apply"].(map[string]any)["path"].(string))
		if path[0] != "target" {
			return fmt.Errorf("periodic apply must write to target")
		}
		return nil
	case "modifier":
		if f["apply"] != nil {
			return fmt.Errorf("apply requires kind periodic")
		}
	default:
		// In v0.4 both kind and apply could be arbitrary metadata on a modifier.
		if f["kind"] != nil && (f["target"] == nil || f["formula"] == nil) {
			return fmt.Errorf("unknown effect kind")
		}
	}
	if err := rulesetExpression(f, "when"); err != nil {
		return err
	}
	if raw, exists := f["priority"]; exists {
		if _, ok := raw.(int64); !ok {
			return fmt.Errorf("priority must be an integer")
		}
	}
	for _, option := range []struct{ key, a, b string }{{"scope", "actor", "source"}, {"stack", "repeat", "unique"}} {
		if raw, exists := f[option.key]; exists && raw != option.a && raw != option.b {
			return fmt.Errorf("%s must be %q or %q", option.key, option.a, option.b)
		}
	}
	if f["movement_passage"] != nil && f["target"] == nil && f["formula"] == nil {
		return nil
	}
	if _, err := rulesource.String(f, "formula", true); err != nil {
		return err
	}
	targets, err := rulesource.Strings(f["target"], "target", true)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("target must contain at least one path")
	}
	for _, target := range targets {
		parts, err := rulesource.ParsePath(target)
		if err != nil {
			return err
		}
		if f["scope"] == "source" && len(parts) > 0 && parts[0] == "stat" {
			return fmt.Errorf("scope source requires an action roll target")
		}
		if !s.hasV04EffectTarget(parts) {
			return fmt.Errorf("unknown or non-effectable target %q", target)
		}
	}
	return nil
}

func (s RulesetSnapshot) effectPriorityWarnings() []string {
	type targetPriority struct {
		target   string
		priority int64
	}
	var warnings []string
	first := map[targetPriority]string{}
	for _, id := range defs.SortedIDs(s.Registry.Effects) {
		f := s.Registry.Effects[id].Values()
		targets, _ := rulesource.Strings(f["target"], "target", true)
		priority, _ := f["priority"].(int64)
		for _, target := range targets {
			parts, _ := rulesource.ParsePath(target)
			key := targetPriority{rulesource.Path(parts), priority}
			previous, found := first[key]
			switch {
			case !found:
				first[key] = id
			case previous != "" && previous != id:
				warnings = append(warnings, fmt.Sprintf("Effects %q and %q both target %q at priority %d; formula order may affect the result", previous, id, key.target, priority))
				first[key] = ""
			}
		}
	}
	return warnings
}

func (s RulesetSnapshot) hasV04EffectTarget(parts []string) bool {
	if len(parts) < 2 {
		return false
	}
	switch parts[0] {
	case "stat":
		for end := len(parts); end > 1; end-- {
			stat := s.Registry.Stats[rulesource.Path(parts[1:end])]
			if stat.V04 == nil {
				continue
			}
			if end == len(parts) {
				return true
			}
			field := parts[end]
			if slices.Contains(rulesource.ReservedFields["stat"], field) || field == "base" || field == "current" {
				return false
			}
			value := any(stat.V04.Values())
			for _, key := range parts[end:] {
				table, ok := value.(map[string]any)
				if !ok {
					return false
				}
				if _, formula := table["formula"].(string); formula && len(table) == 1 {
					return false
				}
				value = table[key]
			}
			return value != nil
		}
	case "action":
		if len(parts) > 2 && parts[len(parts)-1] == "roll" {
			action := s.Registry.Actions[rulesource.Path(parts[1:len(parts)-1])]
			return action.V04 != nil && action.V04.Values()["roll"] != nil
		}
	}
	return false
}

func objectWritePath(parts []string, selector string) bool {
	return parts[0] == "source" || parts[0] == "target" && (selector == "source" || selector == "select(object)")
}

func (s RulesetSnapshot) validateV04Apply(raw any, selector string, conditional bool) error {
	fields, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("apply must be a table")
	}
	for _, key := range defs.SortedIDs(fields) {
		if key != "path" && key != "formula" && !(conditional && key == "when") {
			return fmt.Errorf("unknown apply field %q", key)
		}
	}
	path, err := rulesource.String(fields, "path", true)
	if err != nil {
		return err
	}
	if _, err := rulesource.String(fields, "formula", true); err != nil {
		return fmt.Errorf("apply.%w", err)
	}
	if _, exists := fields["when"]; exists {
		if _, err := rulesource.String(fields, "when", true); err != nil {
			return fmt.Errorf("apply.%w", err)
		}
	}
	parts, err := rulesource.ParsePath(path)
	if err != nil {
		return err
	}
	if len(parts) < 2 || !slices.Contains([]string{"target", "actor", "source"}, parts[0]) {
		return fmt.Errorf("apply.path %q must address a saved instance field", path)
	}
	if (selector == "select(point)" || selector == "select(door)") && parts[0] == "target" {
		return fmt.Errorf("point is not a writable instance")
	}
	if parts[1] == "tags" && !objectWritePath(parts, selector) {
		return fmt.Errorf("game tags are read-only")
	}
	if parts[1] != "stat" || objectWritePath(parts, selector) {
		// The concrete instance and its custom fields are resolved at execution.
		return nil
	}
	if len(parts) >= 4 {
		stat := s.Registry.Stats[rulesource.Path(parts[2:len(parts)-1])]
		field := parts[len(parts)-1]
		if stat.V04 != nil && (field == "base" && stat.Default != nil || field == "current" && stat.IsResource()) {
			return nil
		}
	}
	return fmt.Errorf("apply.path %q must address an editable stat base or resource current", path)
}

func (s RulesetSnapshot) validateV04Consequences(fields map[string]any, selector string, internal bool) error {
	if v, ok := fields["door"]; ok && (selector != "select(door)" || v != "open" && v != "close") {
		return fmt.Errorf("door requires select(door) and open or close")
	}

	if _, err := rulesource.String(fields, "message", false); err != nil {
		return err
	}
	if v, ok := fields["consume"]; ok && v != "source" && !(v == "drop" && selector == "select(character)") {
		return fmt.Errorf("consume requires source, or drop with select(character)")
	}
	if raw, ok := fields["grant"]; ok {
		g, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("grant requires effect and duration or expires")
		}
		ref, err := rulesource.String(g, "effect", true)
		if err != nil {
			return err
		}
		if err = s.validateV04Reference("effect", ref); err != nil {
			return err
		}
		parts, _ := rulesource.ParsePath(ref)
		effect := s.Registry.Effects[rulesource.Path(parts[1:])].Values()
		if !effectAllowsApplication(effect, "action") {
			return fmt.Errorf("effect %s does not allow action", ref)
		}
		if effect["movement_link"] != nil && selector != "select(character)" && !(internal && selector == "self" && isFollowerEffect(s.Registry.Effects[effectReferenceID(ref)])) {
			return fmt.Errorf("movement_link requires select(character)")
		}
		area, _ := fields["area"].(map[string]any)
		if selector == "select(object)" || selector == "select(point)" && (area["aura"] == nil || g["group"] == nil || g["when"] != nil) || selector == "select(door)" || selector == "source" {
			return fmt.Errorf("grant requires a character recipient")
		}
		if err := validateEffectGrant(g, s); err != nil {
			return err
		}
	}
	if raw, ok := fields["remove_effect"]; ok {
		if table, ok := raw.(map[string]any); ok && table["from_any"] == true && selector != "self" {
			return fmt.Errorf("remove_effect.from_any requires self")
		}
		if selector != "" && selector != "self" && selector != "select(character)" {
			return fmt.Errorf("remove_effect requires a character recipient")
		}
		if _, err := parseRemoveEffect(raw, s); err != nil {
			return err
		}
	}
	if raw, exists := fields["area"]; exists {
		if err := s.validateArea(raw, selector); err != nil {
			return err
		}
	}
	if raw, exists := fields["apply"]; exists {
		tables, err := actionApplyTables(raw)
		if err != nil {
			return err
		}
		for i, table := range tables {
			if err := s.validateV04Apply(table, selector, true); err != nil {
				return fmt.Errorf("%s: %w", actionApplyKey(raw, i), err)
			}
		}
		return nil
	}
	return nil
}

func rulesetExecutable(f map[string]any) bool {
	if f["cost"] != nil || f["modes"] != nil || f["steps"] != nil || f["roll"] != nil || f["message"] != nil || f["apply"] != nil || f["consume"] != nil || f["grant"] != nil || f["remove_effect"] != nil || f["area"] != nil || f["door"] != nil || f["movement"] != nil {
		return true
	}
	if f["outcomes"] != nil {
		return true
	}
	return false
}

func (s RulesetSnapshot) validateV04Action(action *defs.RulesetFields, hasExecutableChild bool) error {
	f := action.Values()
	if _, exists := f["success"]; exists {
		return fmt.Errorf("success is obsolete; declare outcomes")
	}
	if _, exists := f["on"]; exists {
		return fmt.Errorf("on is obsolete; declare outcomes")
	}
	executable := rulesetExecutable(f)
	if raw, exists := f["threat"]; exists {
		if _, ok := raw.(bool); !ok || !executable {
			return fmt.Errorf("threat requires a boolean on an executable action")
		}
	}
	if _, _, err := actionSignature(f); err != nil {
		return err
	}
	if raw, exists := f["call_only"]; exists {
		if _, ok := raw.(bool); !ok || !executable {
			return fmt.Errorf("call_only requires a boolean on an executable action")
		}
	}
	if !executable {
		if !hasExecutableChild {
			return fmt.Errorf("requires roll, message, apply or an executable descendant")
		}
		for _, field := range []string{"target", "target_when", "target_neighbor", "pool", "roll_info", "var", "outcomes", "range", "npc_target_stats", "target_stats"} {
			if _, exists := f[field]; exists {
				return fmt.Errorf("group cannot define %s", field)
			}
		}
	} else if hasExecutableChild {
		return fmt.Errorf("action with executable descendants must be a group")
	}
	if raw, exists := f["target"]; exists {
		switch raw {
		case "select(character)", "select(object)", "select(point)", "select(door)", "self", "source":
		default:
			return fmt.Errorf("invalid target selector")
		}
	}
	for _, key := range []string{"roll"} {
		if err := rulesetExpression(f, key); err != nil {
			return err
		}
	}
	if raw, exists := f["var"]; exists {
		vars, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("var must be a table")
		}
		for key := range vars {
			if err := rulesetExpression(vars, key); err != nil {
				return fmt.Errorf("var.%w", err)
			}
		}
	}
	selector, _ := f["target"].(string)
	if raw, exists := f["off_turn"]; exists {
		if _, ok := raw.(bool); !ok || !executable {
			return fmt.Errorf("off_turn requires a boolean on an executable action")
		}
	}
	if _, exists := f["turn_order"]; exists {
		if !executable || selector != "" || f["roll"] == nil || f["call_only"] == true {
			return fmt.Errorf("turn_order requires a direct actor-only roll")
		}
		for _, key := range []string{"turn_prompt", "reaction", "steps", "modes", "pool", "area", "movement", "door", "outcomes", "apply", "grant", "consume", "remove_effect"} {
			if f[key] != nil {
				return fmt.Errorf("turn_order cannot define %s", key)
			}
		}
		if f["cost"] != nil && f["off_turn"] != true {
			return fmt.Errorf("turn_order cost requires off_turn = true")
		}
	}
	if raw, exists := f["at"]; exists {
		if !executable || raw != "turn_start" && raw != "turn_end" || f["turn_prompt"] != nil || f["turn_order"] != nil || f["off_turn"] == true || f["reaction"] != nil || f["call_only"] == true {
			return fmt.Errorf("at requires turn_start or turn_end on a direct own-turn action")
		}
	}
	if raw, exists := f["turn_prompt"]; exists {
		if !executable || selector != "" || f["steps"] != nil || f["reaction"] != nil || f["call_only"] == true {
			return fmt.Errorf("turn_prompt requires a direct actor-only action")
		}
		switch raw {
		case "check":
			if modes, err := parseActionModes(f["modes"], s.Registry.Stats); f["modes"] != nil && (err != nil || len(modes) != 1) {
				return fmt.Errorf("turn_prompt check supports a single action mode")
			}
			if f["roll"] == nil {
				return fmt.Errorf("turn_prompt check requires roll")
			}
		case "reminder":
			if f["message"] == nil || f["roll"] != nil || f["cost"] != nil || f["modes"] != nil || f["apply"] != nil || f["outcomes"] != nil || f["consume"] != nil || f["grant"] != nil || f["remove_effect"] != nil || f["area"] != nil || f["door"] != nil {
				return fmt.Errorf("turn_prompt reminder requires a message without automatic consequences")
			}
		default:
			return fmt.Errorf("turn_prompt must be check or reminder")
		}
	}
	if raw, exists := f["reaction"]; exists {
		r, err := parseReaction(raw, s.Registry.Stats)
		if err != nil {
			return err
		}
		if !executable || r == nil {
			return fmt.Errorf("reaction requires an executable character action with a matching target")
		}
		validTarget := selector == "select(character)" || r.Trigger == "defend" && selector == "self"
		if r.Help != nil && r.Help.Effect != "reply" {
			validTarget = selector == "self"
		}
		if !validTarget {
			return fmt.Errorf("reaction requires an executable character action with a matching target")
		}
	}
	if err := validateActionSpatial(f, selector, executable); err != nil {
		return err
	}
	if raw, exists := f["cost_scope"]; exists {
		scope, ok := raw.(string)
		if !ok || !validCostScope(scope) {
			return fmt.Errorf("cost_scope must be always, combat or outside_combat")
		}
		// A scope is also useful for a campaign-defined cost override.
		if !executable {
			return fmt.Errorf("group cannot define cost_scope")
		}
	}
	if raw, ok := f["cost"]; ok {
		if _, err := parseActionCosts(raw, s.Registry.Stats); err != nil {
			return err
		}
	}
	if raw, ok := f["modes"]; ok {
		if _, exists := f["cost"]; exists {
			return fmt.Errorf("action with modes must define its costs inside modes")
		}
		if _, err := parseActionModes(raw, s.Registry.Stats); err != nil {
			return err
		}
	}
	if raw, ok := f["range"]; ok {
		if !spatialSelector(selector) {
			return fmt.Errorf("range requires a spatial target")
		}
		if err := validateDistanceFormula(raw); err != nil {
			return err
		}
	}
	if _, ok := f["steps"]; ok {
		steps, err := parseActionSteps(f, s.Registry.Actions)
		if err != nil {
			return err
		}
		for i, step := range steps {
			if step.kind == "apply" {
				if err := s.validateV04Consequences(step.fields, selector, false); err != nil {
					return fmt.Errorf("steps.%d: %w", i, err)
				}
			}
		}
		return nil
	}
	if err := s.validateV04Consequences(f, selector, f["call_only"] == true); err != nil {
		return err
	}
	if raw, exists := f["outcomes"]; exists {
		_, tables, err := parseAtomicOutcomes(raw)
		if err != nil {
			return err
		}
		for i, fields := range tables {
			if err := s.validateV04Consequences(fields, selector, f["call_only"] == true); err != nil {
				return fmt.Errorf("outcomes.%d: %w", i, err)
			}
		}
	}
	return nil
}

func (s RulesetSnapshot) validateV04Character(f map[string]any) error {
	if _, err := decodeHotkeys(f["hotkeys"], true); err != nil {
		return err
	}
	if raw, ok := f["appearance"]; ok {
		if err := appearance.ValidateDeclaration(raw); err != nil {
			return err
		}
	}
	if err := s.validateV04Grants(f, "character"); err != nil {
		return err
	}
	if raw, exists := f["stat"]; exists {
		table, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("stat must be a table")
		}
		if err := s.validateV04CharacterStats(nil, table); err != nil {
			return err
		}
	}
	if raw, exists := f["inventory"]; exists {
		items, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("inventory must be an array of tables")
		}
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			fields, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("inventory items must be tables")
			}
			id, err := rulesource.String(fields, "id", true)
			if err != nil {
				return fmt.Errorf("inventory: %w", err)
			}
			if seen[id] {
				return fmt.Errorf("duplicate inventory id %q", id)
			}
			seen[id] = true
			ref, err := rulesource.String(fields, "object", true)
			if err != nil {
				return fmt.Errorf("inventory %q: %w", id, err)
			}
			if err := s.validateV04Reference("object", ref); err != nil {
				return fmt.Errorf("inventory %q: %w", id, err)
			}
			objectPath, _ := rulesource.ParsePath(ref) // the reference was validated above
			objectID := rulesource.Path(objectPath[1:])
			// Validate resource overrides without mutating the authored inventory.
			if object := s.Registry.Objects[objectID]; object != nil && object.Values()["resource_fields"] != nil {
				itemFields, err := defs.NewRulesetFields(fields)
				if err != nil {
					return err
				}
				candidate := InventoryItem{ID: id, ObjectID: objectID, Fields: itemFields}
				if err := initializeItemResources(&candidate, object); err != nil {
					return fmt.Errorf("inventory %q: %w", id, err)
				}
			}

			if raw, exists := fields["equipped"]; exists {
				if _, ok := raw.(bool); !ok {
					return fmt.Errorf("inventory %q: equipped must be boolean", id)
				}
			}
		}
	}
	return nil
}

func (s RulesetSnapshot) validateV04CharacterStats(parts []string, table map[string]any) error {
	return s.walkV04CharacterStats(parts, table, nil)
}

func (s RulesetSnapshot) walkV04CharacterStats(parts []string, table map[string]any, store func(string, string, defs.StatDefinition, defs.StatValue)) error {
	if len(parts) != 0 && len(table) == 0 && s.Registry.Stats[rulesource.Path(parts)].V04 == nil {
		return fmt.Errorf("unknown stat %q", rulesource.Path(parts))
	}
	for _, key := range defs.SortedIDs(table) {
		raw := table[key]
		nested, isTable := raw.(map[string]any)
		if isTable && key != "base" && key != "current" {
			if err := s.walkV04CharacterStats(append(parts, key), nested, store); err != nil {
				return err
			}
			continue
		}
		id := rulesource.Path(parts)
		def := s.Registry.Stats[id]
		if isTable && def.V04 == nil {
			if err := s.walkV04CharacterStats(append(parts, key), nested, store); err != nil {
				return err
			}
			continue
		}
		if def.V04 == nil {
			return fmt.Errorf("unknown stat %q", id)
		}
		switch key {
		case "base":
			if def.Default == nil {
				return fmt.Errorf("computed stat %q cannot override base", id)
			}
		case "current":
			if !def.IsResource() {
				return fmt.Errorf("stat %q is not a resource", id)
			}
		default:
			return fmt.Errorf("stat %q has unknown saved field %q", id, key)
		}
		typ := rulesetStatType(raw)
		expected := def.Type
		if expected == "" && s.Registry.statPlan != nil {
			expected = s.Registry.statPlan.types[id]
		}
		if typ == "" || (expected != "" && expected != typ && !(expected == defs.StatTypeNumber && typ == defs.StatTypeInteger)) {
			return fmt.Errorf("stat %q %s has incompatible type", id, key)
		}
		if expected != "" {
			typ = expected
		}
		value, err := tomlStatValue(raw, typ)
		if err != nil {
			return fmt.Errorf("stat %q %s: %w", id, key, err)
		}
		if store != nil {
			store(id, key, def, value)
		}
	}
	return nil
}

func visitRulesetV04Problems(s RulesetSnapshot, checkCatalog bool, visit func(error) bool) error {
	if len(s.Events) > 32 {
		return fmt.Errorf("ruleset supports up to 32 named events")
	}
	doc := s.v04Document(nil)
	executable := make([]string, 0, len(doc["action"]))
	for _, id := range defs.SortedIDs(doc["action"]) {
		if rulesetExecutable(doc["action"][id].Values()) {
			executable = append(executable, id)
		}
	}
	for _, kind := range rulesource.V04Kinds {
		ids := defs.SortedIDs(doc[kind])
		for _, id := range ids {
			fields := doc[kind][id]
			if fields == nil {
				err := fmt.Errorf("%s.%s has no fields", kind, id)
				if visit == nil || !visit(err) {
					return err
				}
				continue
			}
			if err := validateV04Namespace(kind, id, fields, ids); err != nil {
				if visit == nil || !visit(err) {
					return err
				}
				continue
			}
			_, err := rulesource.String(fields.Values(), "name", false)
			if err == nil && kind != "character" {
				_, err = rulesource.String(fields.Values(), "description", false)
			}
			if err == nil && (kind == "effect" || kind == "object") {
				_, err = definitionTags(fields.Values())
			}
			if err == nil && kind == "effect" {
				err = defs.ValidateEffectPreview(fields.Values())
			}
			if err == nil && checkCatalog && (kind == "character" || kind == "preset" && fields.Values()["tags"] == nil) {
				if raw, ok := fields.Values()["appearance"]; ok {
					err = s.Registry.checkAppearance(raw)
				}
			}
			if err == nil {
				switch kind {
				case "stat":
					var projected defs.StatDefinition
					projected, err = decodeRulesetV04Stat(id, fields)
					if err == nil && !equalStatDefinition(s.Registry.Stats[id], projected) {
						err = fmt.Errorf("fields differ from the compiled stat")
					}
				case "action":
					var projected ActionDefinition
					projected, err = decodeRulesetV04Action(id, fields)
					if err == nil && !equalActionDefinition(s.Registry.Actions[id], projected) {
						err = fmt.Errorf("fields differ from the compiled action")
					}
					if err == nil {
						err = s.validateV04Action(fields, hasRulesetDescendant(executable, id))
					}
				case "effect":
					err = s.validateV04Effect(fields.Values())
				case "event":
					_, err = readRulesetEvent(id, fields)
				case "object":
					err = s.validateV04Grants(fields.Values(), "equipment")
					if err == nil {
						_, err = declaredItemResources(fields)
					}
				case "scene_object":
					_, err = s.decodeSceneObjectPreset(id, fields)
				case "character":
					err = s.validateV04Character(fields.Values())
				case "preset":
					if s.expressions == nil {
						var projected CharacterPresetDefinition
						projected, err = s.decodeV04Preset(id, fields)
						if err == nil && !equalPresetDefinition(projected, s.Registry.Presets[id]) {
							err = fmt.Errorf("fields differ from the compiled preset")
						}
					}
				}
			}
			if err != nil {
				err = fmt.Errorf("%s.%s: %w", kind, id, err)
				if visit == nil || !visit(err) {
					return err
				}
			}
		}
	}
	return nil
}

func hasRulesetDescendant(sortedIDs []string, id string) bool {
	prefix := id + "."
	index := sort.SearchStrings(sortedIDs, prefix)
	return index < len(sortedIDs) && strings.HasPrefix(sortedIDs[index], prefix)
}

func validateV04Namespace(kind, id string, fields *defs.RulesetFields, ids []string) error {
	if kind == "stat" {
		reserved := []string{"base"}
		if resource, _ := fields.Values()["resource"].(bool); resource {
			reserved = append(reserved, "current")
		}
		for _, field := range reserved {
			address := id + "." + field
			_, child := slices.BinarySearch(ids, address)
			if _, exists := fields.Values()[field]; exists || child || hasRulesetDescendant(ids, address) {
				return fmt.Errorf("stat.%s conflicts with a stat value address", address)
			}
		}
	}
	if !hasRulesetDescendant(ids, id) {
		return nil
	}
	check := func(field string) error {
		child := id + "." + rulesource.Path([]string{field})
		if _, found := slices.BinarySearch(ids, child); found || hasRulesetDescendant(ids, child) {
			return fmt.Errorf("%s.%s conflicts with a field of %s.%s", kind, child, kind, id)
		}
		return nil
	}
	for _, field := range rulesource.ReservedFields[kind] {
		if err := check(field); err != nil {
			return err
		}
	}
	for _, field := range defs.SortedIDs(fields.Values()) {
		if err := check(field); err != nil {
			return err
		}
	}
	return nil
}

func compileRulesetV04(files map[string]string, names []string, documents map[string]rulesource.V04Document, checkCatalog bool, catalog *appearanceCatalog) (RulesetSnapshot, error) {
	snapshot, err := assembleRulesetV04(files, names, documents)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	snapshot.Registry.appearance = catalog
	if err := snapshot.prepareRulesetExpressionsWithCatalog(checkCatalog); err != nil {
		return RulesetSnapshot{}, fmt.Errorf("ruleset package: %w", err)
	}
	return snapshot, nil
}

func assembleRulesetV04(files map[string]string, names []string, documents map[string]rulesource.V04Document) (RulesetSnapshot, error) {
	snapshot := RulesetSnapshot{
		Registry: emptyRulesetRegistry(),
		Files:    make(map[string]RulesetFileManifest, len(files)),
	}
	merged := rulesource.V04Document{}
	var sheetOwner string
	for _, name := range names {
		if fields := documents[name]["sheet"]["layout"]; fields != nil {
			if sheetOwner != "" {
				return RulesetSnapshot{}, fmt.Errorf("sheet is declared in both %q and %q", sheetOwner, name)
			}
			sheetOwner, snapshot.SheetSource = name, fields
		}
	}
	for _, kind := range rulesource.V04Kinds {
		merged[kind] = map[string]*defs.RulesetFields{}
		owners := map[string]string{}
		for _, name := range names {
			for _, id := range defs.SortedIDs(documents[name][kind]) {
				if first := owners[id]; first != "" {
					return RulesetSnapshot{}, &RulesetDefinitionConflictError{Kind: kind, ID: id, FirstFile: first, SecondFile: name}
				}
				owners[id] = name
				merged[kind][id] = documents[name][kind][id]
			}
		}
		for _, id := range defs.SortedIDs(merged[kind]) {
			fields := merged[kind][id]
			var err error
			switch kind {
			case "stat":
				snapshot.Registry.Stats[id], err = decodeRulesetV04Stat(id, fields)
			case "action":
				snapshot.Registry.Actions[id], err = decodeRulesetV04Action(id, fields)
			}
			if err != nil {
				return RulesetSnapshot{}, fmt.Errorf("%s: %s.%s: %w", owners[id], kind, id, err)
			}
		}
	}
	snapshot.Registry.Effects = merged["effect"]
	snapshot.Registry.Objects = merged["object"]
	snapshot.Characters = merged["character"]
	snapshot.SceneObjects = merged["scene_object"]
	snapshot.Generation = merged["generation"]
	snapshot.Conditions = merged["condition"]
	snapshot.Events = merged["event"]
	snapshot.ObstaclePresets = merged["obstacle"]
	for _, id := range defs.SortedIDs(merged["preset"]) {
		preset, err := snapshot.decodeV04Preset(id, merged["preset"][id])
		if err != nil {
			return RulesetSnapshot{}, fmt.Errorf("preset.%s: %w", id, err)
		}
		snapshot.Registry.Presets[id] = preset
	}
	for _, name := range names {
		snapshot.Files[name] = rulesetV04Manifest(files[name], documents[name])
	}
	return snapshot, nil
}
