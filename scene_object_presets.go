package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// A scene-object preset is a source-owned prototype, separate from inventory
// objects and character templates. A placement must copy it, never inherit it.
type sceneObjectPreset struct {
	Name, Artwork string
	Interaction   *ObjectInteraction
}

func decodeSceneObjectPresetData(id string, fields *RulesetFields) (sceneObjectPreset, error) {
	var p sceneObjectPreset
	if fields == nil {
		return p, fmt.Errorf("unknown scene object preset %q", id)
	}
	f := fields.values
	if err := checkStepFields(f, "name description artwork attributes hover reactions"); err != nil {
		return p, err
	}
	var err error
	p.Name, err = rulesetString(f, "name", true)
	if err != nil {
		return p, err
	}
	if err = validateText("name", p.Name, 120, false); err != nil {
		return p, err
	}
	p.Artwork, err = rulesetString(f, "artwork", false)
	if err != nil {
		return p, err
	}
	if p.Artwork != "" {
		if err = validateRulesetMediaPath(p.Artwork); err != nil {
			return p, err
		}
	}
	// Decode the independent interaction payload on each placement. The source
	// map is immutable, and no live object stores the preset ID or aliases it.
	raw := map[string]any{}
	for _, key := range []string{"attributes", "hover", "reactions"} {
		if v, ok := f[key]; ok {
			raw[key] = v
		}
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return p, err
	}
	p.Interaction = &ObjectInteraction{}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(p.Interaction); err != nil {
		return p, err
	}
	// Presets store textual reactions. Scene media IDs are campaign-local; the
	// future placement UI resolves the artwork path and assigns the actual asset.
	if len(objectMediaIDs(p.Interaction)) != 0 {
		return p, fmt.Errorf("scene object preset reactions cannot contain campaign-local image asset IDs")
	}
	return p, nil
}

func (s RulesetSnapshot) decodeSceneObjectPreset(id string, fields *RulesetFields) (sceneObjectPreset, error) {
	p, err := decodeSceneObjectPresetData(id, fields)
	if err != nil {
		return p, err
	}
	if err = validateObjectInteraction(&Session{Ruleset: s}, p.Interaction); err != nil {
		return p, err
	}

	if s.actionPlans != nil {
		for action, reaction := range p.Interaction.Reactions {
			plan, ok := s.actionPlans[action]
			if !ok || plan.selector != "select(object)" {
				return p, fmt.Errorf("unknown scene-object action %q", action)
			}
			options := map[string]bool{}
			for _, o := range plan.objectOutcomeOptions() {
				options[outcomeKey(o.StepID, o.ID)] = true
			}
			for key := range reaction.Outcomes {
				if !options[key] {
					return p, fmt.Errorf("unknown scene-object outcome %q for %q", key, action)
				}
			}
		}
	}
	return p, nil
}

// instantiateSceneObjectPreset populates a newly allocated scene element. The
// caller owns geometry, layer, identity and the final raster asset selection.
// This helper intentionally performs no placement or persistence side effects.
func (s RulesetSnapshot) instantiateSceneObjectPreset(id string, e SceneElement) (SceneElement, error) {
	p, err := s.decodeSceneObjectPreset(id, s.SceneObjects[id])
	if err != nil {
		return e, err
	}
	if e.AssetID == "" && p.Artwork != "" {
		e.AssetID = s.Media[p.Artwork]
	}
	e.Name = p.Name
	e.Interaction = p.Interaction
	return e, nil
}
