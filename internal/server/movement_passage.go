package server

import (
	"fmt"
	"slices"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type movementPassage struct {
	kinds, presets, reasons []string
}

func parseMovementPassage(raw any) (*movementPassage, error) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("movement_passage must be a table")
	}
	if err := defs.CheckStepFields(fields, "kinds presets reasons"); err != nil {
		return nil, err
	}
	var rule movementPassage
	for _, field := range []struct {
		name string
		list *[]string
	}{
		{"kinds", &rule.kinds}, {"presets", &rule.presets}, {"reasons", &rule.reasons},
	} {
		if fields[field.name] == nil {
			continue
		}
		values, err := rulesource.Strings(fields[field.name], field.name, false)
		if err != nil || len(values) == 0 || len(values) > board.MaxObstacleReferences {
			return nil, fmt.Errorf("movement_passage.%s requires 1–16 identifiers", field.name)
		}
		*field.list = values
	}
	for _, kind := range rule.kinds {
		if !board.ValidObstacleKind(kind) {
			return nil, fmt.Errorf("unknown movement_passage obstacle kind %q", kind)
		}
	}
	for _, preset := range rule.presets {
		if err := defs.ValidateID(preset); err != nil {
			return nil, err
		}
	}
	for _, reason := range rule.reasons {
		switch reason {
		case "move", "push", "pull", "follow":
		default:
			return nil, fmt.Errorf("unknown movement_passage reason %q", reason)
		}
	}
	if len(rule.kinds)+len(rule.presets) == 0 || len(rule.reasons) == 0 {
		return nil, fmt.Errorf("movement_passage requires kinds or presets, and reasons")
	}
	return &rule, nil
}

type passageObstacle struct {
	kind, preset string
	side         int
}

type passageRules []*movementPassage

func (rules passageRules) allows(obstacle passageObstacle) bool {
	for _, rule := range rules {
		if slices.Contains(rule.kinds, obstacle.kind) || slices.Contains(rule.presets, obstacle.preset) {
			return true
		}
	}
	return false
}

// Resolve grants from the current character, including staged grants during
// movement. Only characters with a matching effect allocate a rule list.
func (ss *Session) movementPassages(cid, reason string) passageRules {
	m := ss.Ruleset.Registry.mechanics
	if cid == "" || m == nil || len(m.passages) == 0 {
		return nil
	}
	if reason == "" || reason == "walk" {
		reason = "move"
	}
	c := ss.CharacterInstances[cid]
	if c.InheritEffects {
		preset, ok := ss.CampaignDefinitions.Presets[c.PresetID]
		if !ok {
			preset = ss.Ruleset.Registry.Presets[c.PresetID]
		}
		c.EffectIDs = preset.EffectIDs
	}
	var rules passageRules
	add := func(id string) {
		rule := m.passages[id]
		if rule != nil && slices.Contains(rule.reasons, reason) && !slices.Contains(rules, rule) {
			rules = append(rules, rule)
		}
	}
	for _, id := range c.EffectIDs {
		add(id)
	}
	if c.Generation != nil {
		for _, source := range c.Generation.Sources {
			for _, id := range source.Effects {
				add(id)
			}
		}
	}
	for _, effect := range c.TimedEffects {
		if !effect.dormant {
			add(effect.EffectID)
		}
	}
	return rules
}

func (ss *Session) movementLimits(t Token, reason string) tokenMovementLimits {
	limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
	// A point aura carries its author's character ID for attribution only.
	if t.ID != "" {
		limits.passage = ss.movementPassages(t.CharacterInstanceID, reason)
	}
	return limits
}
