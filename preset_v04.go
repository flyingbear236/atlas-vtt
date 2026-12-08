package main

import (
	"fmt"
	"maps"
)

// Native preset declarations have the same stat, inventory and grant syntax
// as character declarations, but no current resource or live identity.
func (s RulesetSnapshot) decodeV04Preset(id string, fields *RulesetFields) (CharacterPresetDefinition, error) {
	p := CharacterPresetDefinition{ID: id, Source: fields, Stats: map[string]StatValue{}}
	f := fields.values
	var err error
	if p.Name, err = rulesetString(f, "name", true); err != nil {
		return p, err
	}
	if p.Kind, err = rulesetString(f, "kind", false); err != nil {
		return p, err
	}
	if p.AvatarAssetID, err = rulesetString(f, "avatar", false); err != nil {
		return p, err
	}
	if p.Artwork, err = rulesetString(f, "artwork", false); err != nil {
		return p, err
	}
	if description, err := rulesetString(f, "description", false); err != nil {
		return p, err
	} else if err := validateText("preset description", description, MaxDefinitionDescriptionRunes, true); err != nil {
		return p, err
	}
	if err := s.validateV04Character(f); err != nil {
		return p, err
	}
	p.ActionIDs = rulesetGrantIDs(f["actions"])
	p.EffectIDs = rulesetGrantIDs(f["effects"])
	p.Inventory, err = decodeInventory(f["inventory"])
	if err != nil {
		return p, err
	}
	if err := initializeInventoryResources(p.Inventory, s.Registry.Objects); err != nil {
		return p, err
	}
	if table, ok := f["stat"].(map[string]any); ok {
		var current string
		err := s.walkV04CharacterStats(nil, table, func(id, key string, def StatDefinition, value StatValue) {
			if key == "current" {
				current = id
				return
			}
			p.Stats[id] = value
		})
		if err != nil {
			return p, err
		}
		if current != "" {
			return p, fmt.Errorf("preset stat %q cannot define current; use base", current)
		}
	}
	p.StatFieldOverrides, err = decodeNestedStatFieldOverrides(f["stat_field_overrides"])
	if err != nil {
		return p, err
	}
	custom := maps.Clone(f)
	for _, key := range rulesetReservedFields["preset"] {
		delete(custom, key)
	}
	if len(custom) != 0 {
		p.V04, err = newRulesetFields(custom)
	}
	return p, err
}

// Update native artwork references in the original source, not a detached
// projection of the preset. The caller owns the candidate and commits it atomically.
func rewriteNativePresetArtwork(snapshot *RulesetSnapshot, changes map[string]string) error {
	if len(changes) == 0 {
		return nil
	}
	sources := make(map[string]string, len(snapshot.Files))
	for name, manifest := range snapshot.Files {
		sources[name] = manifest.Source
	}
	for _, id := range sortedDefinitionIDs(changes) {
		p := snapshot.Registry.Presets[id]
		if p.Source == nil {
			return fmt.Errorf("preset %q is not a native preset", id)
		}
		fields := maps.Clone(p.Source.values)
		delete(fields, "avatar")
		if changes[id] == "" {
			delete(fields, "artwork")
		} else {
			fields["artwork"] = changes[id]
		}
		next, err := newRulesetFields(fields)
		if err != nil {
			return err
		}
		owner, err := definitionFileOwner(*snapshot, "preset", id)
		if err != nil {
			return err
		}
		sources[owner], err = rewriteMechanicSource(owner, sources[owner], "preset", id, next)
		if err != nil {
			return err
		}
	}
	next, err := CompileRulesetFiles(sources)
	if err != nil {
		return err
	}
	next.Media = snapshot.Media
	*snapshot = next
	return nil
}
