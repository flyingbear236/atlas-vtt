package main

import (
	"fmt"
	"maps"
	"reflect"
)

// Defaults for GM-created areas are authoring metadata. An area already placed
// on a scene owns its geometry, duration and phase override independently.
type manualAreaDefaults struct {
	AreaSpatial
	RadiusMeters float64 `json:"radiusMeters"`
	DurationMS   int64   `json:"durationMs"`
	Color        string  `json:"color"`
	Visible      bool    `json:"visible"`
	TickAt       string  `json:"tickAt"`
	RetainOnExit bool    `json:"retainOnExit"`
}

func readManualAreaDefaults(fields map[string]any) (manualAreaDefaults, error) {
	out := manualAreaDefaults{RadiusMeters: 3, DurationMS: 18000, Color: "#FF5522", Visible: true}
	raw, exists := fields["area_defaults"]
	if !exists {
		return out, nil
	}
	f, ok := raw.(map[string]any)
	if !ok {
		return out, fmt.Errorf("area_defaults must be a table")
	}
	for key, v := range f {
		if areaSpatialField(key) {
			continue
		}
		valid := false
		switch key {
		case "radius_meters":
			switch n := v.(type) {
			case int64:
				out.RadiusMeters = float64(n)
				valid = true
			case float64:
				out.RadiusMeters = n
				valid = true
			}
			valid = valid && regionNumber(out.RadiusMeters) && out.RadiusMeters > 0
		case "duration_ms":
			out.DurationMS, valid = v.(int64)
			valid = valid && (out.DurationMS == -1 || out.DurationMS > 0 && out.DurationMS <= maxTimedMS)
		case "color":
			out.Color, valid = v.(string)
			valid = valid && areaColorPattern.MatchString(out.Color)
		case "visible":
			out.Visible, valid = v.(bool)
		case "tick_at":
			out.TickAt, valid = v.(string)
			valid = valid && fields["kind"] == "periodic" && validEffectPhase(out.TickAt)
		case "retain_on_exit":
			out.RetainOnExit, valid = v.(bool)
		}
		if !valid {
			return out, fmt.Errorf("invalid area_defaults.%s", key)
		}
	}
	var err error
	out.AreaSpatial, err = readAreaSpatial(f)
	return out, err
}

func equalAreaEffectMechanics(a, b *RulesetFields) bool {
	if equalRulesetFields(a, b) {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	// Changes to the presentation and future placement defaults do not change
	// a running effect's evaluation or captured fields.
	x, y := maps.Clone(a.values), maps.Clone(b.values)
	for _, key := range []string{"area_defaults", "name", "description", "application"} {
		delete(x, key)
		delete(y, key)
	}
	return reflect.DeepEqual(x, y)
}
