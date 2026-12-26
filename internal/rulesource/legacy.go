package rulesource

import (
	"maps"
	"reflect"
	"slices"
)

type DefinitionsTOMLDocument struct {
	SchemaVersion int                             `toml:"schema_version"`
	Ruleset       *RulesetTOMLMetadata            `toml:"ruleset,omitempty"`
	Stats         map[string]StatTOMLDefinition   `toml:"stats,omitempty"`
	Actions       map[string]ActionTOMLDefinition `toml:"actions,omitempty"`
	Presets       map[string]PresetTOMLDefinition `toml:"presets,omitempty"`
}

type RulesetTOMLMetadata struct {
	ID      string `toml:"id"`
	Name    string `toml:"name"`
	Version string `toml:"version"`
}

type StatTOMLDefinition struct {
	Name    string `toml:"name,omitempty"`
	Type    string `toml:"type"`
	Kind    string `toml:"kind,omitempty"`
	Group   string `toml:"group,omitempty"`
	Default any    `toml:"default,omitempty"`
}

type ActionTOMLDefinition struct {
	Name        string         `toml:"name"`
	ShortName   string         `toml:"short_name,omitempty"`
	Description string         `toml:"description,omitempty"`
	Group       string         `toml:"group,omitempty"`
	Tags        []string       `toml:"tags,omitempty"`
	Rolls       []RollTOMLSpec `toml:"rolls,omitempty"`
}

type RollTOMLSpec struct {
	ID            string  `toml:"id"`
	Name          string  `toml:"name"`
	Count         int     `toml:"count"`
	Sides         int     `toml:"sides"`
	ModifierStat  string  `toml:"modifier_stat,omitempty"`
	ModifierFixed float64 `toml:"modifier_fixed,omitempty"`
}

type PresetTOMLDefinition struct {
	Name    string         `toml:"name"`
	Kind    string         `toml:"kind,omitempty"`
	Avatar  string         `toml:"avatar,omitempty"`
	Artwork string         `toml:"artwork,omitempty"`
	Stats   map[string]any `toml:"stats,omitempty"`
	// The exchange format uses "actions" while runtime explicitly uses
	// CharacterPresetDefinition.ActionIDs.
	Actions []string `toml:"actions,omitempty"`
}

func SameTOMLDocument(left, right DefinitionsTOMLDocument) bool {
	if left.SchemaVersion != right.SchemaVersion || !reflect.DeepEqual(left.Ruleset, right.Ruleset) {
		return false
	}
	if len(left.Stats) != len(right.Stats) || len(left.Actions) != len(right.Actions) || len(left.Presets) != len(right.Presets) {
		return false
	}
	for id, a := range left.Stats {
		b, ok := right.Stats[id]
		if !ok || !reflect.DeepEqual(a, b) {
			return false
		}
	}
	for id, a := range left.Actions {
		b, ok := right.Actions[id]
		if !ok || a.Name != b.Name || a.Description != b.Description || a.Group != b.Group || !slices.Equal(a.Tags, b.Tags) || !slices.Equal(a.Rolls, b.Rolls) {
			return false
		}
	}
	for id, a := range left.Presets {
		b, ok := right.Presets[id]
		if !ok || a.Name != b.Name || a.Kind != b.Kind || a.Avatar != b.Avatar || a.Artwork != b.Artwork || !slices.Equal(a.Actions, b.Actions) || !maps.EqualFunc(a.Stats, b.Stats, func(x, y any) bool { return reflect.DeepEqual(x, y) }) {
			return false
		}
	}
	return true
}
