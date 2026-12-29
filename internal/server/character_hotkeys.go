package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type hotkeyBinding struct {
	ActionSource
	ObjectID string `json:"objectId,omitempty"`
}

// Missing slots inherit the preset. An empty binding explicitly clears a slot.
type characterHotkeys map[string]hotkeyBinding

type characterHotkeyEdit struct {
	Slot string `json:"slot"`
	ActionSource
	ObjectID string `json:"objectId,omitempty"`
	Inherit  bool   `json:"inherit,omitempty"`
}

func validHotkeySlot(slot string) bool { return len(slot) == 1 && slot[0] >= '1' && slot[0] <= '6' }

func (slots characterHotkeys) validate() error {
	for slot, choice := range slots {
		if !validHotkeySlot(slot) {
			return fmt.Errorf("hotkeys: invalid slot %q (expected 1–6)", slot)
		}
		if choice == (hotkeyBinding{}) {
			continue
		}
		if err := defs.ValidateID(choice.ActionID); err != nil {
			return fmt.Errorf("hotkeys.%s.action: %w", slot, err)
		}
		if choice.SourceID != "" {
			if err := defs.ValidateID(choice.SourceID); err != nil {
				return fmt.Errorf("hotkeys.%s.source: %w", slot, err)
			}
		}
		if choice.ObjectID != "" {
			if choice.SourceID != "" {
				return fmt.Errorf("hotkeys.%s: specify either source or object", slot)
			}
			if err := defs.ValidateID(choice.ObjectID); err != nil {
				return fmt.Errorf("hotkeys.%s.object: %w", slot, err)
			}
		}
	}
	return nil
}

func decodeHotkeys(raw any, qualified bool) (characterHotkeys, error) {
	if raw == nil {
		return nil, nil
	}
	table, ok := raw.(map[string]any)
	if !ok || len(table) > 6 {
		return nil, fmt.Errorf("hotkeys must be a table of up to six slots")
	}
	if len(table) == 0 {
		return nil, nil
	}
	slots := make(characterHotkeys, len(table))
	for slot, value := range table {
		var choice hotkeyBinding
		switch v := value.(type) {
		case string:
			choice.ActionID = v
		case map[string]any:
			for key, raw := range v {
				str, ok := raw.(string)
				if !ok {
					return nil, fmt.Errorf("hotkeys.%s: invalid %s", slot, key)
				}
				switch key {
				case "action":
					choice.ActionID = str
				case "source":
					choice.SourceID = str
				case "object":
					choice.ObjectID = str
				default:
					return nil, fmt.Errorf("hotkeys.%s: invalid field %s", slot, key)
				}
			}
		default:
			return nil, fmt.Errorf("hotkeys.%s must be an action reference or table", slot)
		}
		if qualified && choice.ActionID != "" {
			path, err := rulesource.ParsePath(choice.ActionID)
			if err != nil || len(path) < 2 || path[0] != "action" {
				return nil, fmt.Errorf("hotkeys.%s: expected an action.* reference", slot)
			}
			choice.ActionID = rulesource.Path(path[1:])
		}
		if qualified && choice.ObjectID != "" {
			path, err := rulesource.ParsePath(choice.ObjectID)
			if err != nil || len(path) < 2 || path[0] != "object" {
				return nil, fmt.Errorf("hotkeys.%s: expected an object.* reference", slot)
			}
			choice.ObjectID = rulesource.Path(path[1:])
		}
		slots[slot] = choice
	}
	return slots, slots.validate()
}

func defaultCharacterHotkeys(ruleset RulesetSnapshot, characterID string, preset *CharacterPresetDefinition) characterHotkeys {
	var defaults characterHotkeys
	if preset != nil {
		defaults = preset.Hotkeys
	}
	fields := ruleset.Characters[characterID]
	if fields == nil || fields.Values()["hotkeys"] == nil {
		return defaults
	}
	authored, _ := decodeHotkeys(fields.Values()["hotkeys"], true) // validated during ruleset compilation
	if len(defaults) == 0 {
		return authored
	}
	combined := maps.Clone(defaults)
	maps.Copy(combined, authored)
	return combined
}

// Upgrade existing instance bindings before deletion makes their object unknown.
func retainStackHotkeys(instance *CharacterInstance, item InventoryItem, ruleset RulesetSnapshot, registry EffectiveRegistry) {
	if registry.mechanics == nil || !registry.mechanics.objects[item.ObjectID].canStack(item) {
		return
	}
	var preset *CharacterPresetDefinition
	if p, ok := registry.Presets[instance.PresetID]; ok {
		preset = &p
	}
	defaults := defaultCharacterHotkeys(ruleset, instance.ID, preset)
	var updated characterHotkeys
	for slot := byte('1'); slot <= '6'; slot++ {
		key := string(slot)
		choice, ok := instance.Hotkeys[key]
		if !ok {
			choice = defaults[key]
		}
		if choice.SourceID != item.ID {
			continue
		}
		if updated == nil {
			updated = make(characterHotkeys, len(instance.Hotkeys)+1)
			maps.Copy(updated, instance.Hotkeys)
		}
		choice.SourceID, choice.ObjectID = "", item.ObjectID
		updated[key] = choice
	}
	if updated != nil {
		instance.Hotkeys = updated
	}
}

func hotkeyNames(registry EffectiveRegistry, actions map[string]ActionDefinition, defaults, overrides characterHotkeys) map[string]string {
	var names map[string]string
	for _, slots := range []characterHotkeys{defaults, overrides} {
		for _, choice := range slots {
			if choice.ActionID == "" {
				continue
			}
			if names == nil {
				names = make(map[string]string)
			}
			if action, ok := registry.Actions[choice.ActionID]; ok {
				names["action."+choice.ActionID] = action.Name
				// Bindings survive removal of the last granting item from the sheet.
				if _, present := actions[choice.ActionID]; !present {
					if action.ShortName != "" {
						names["shortAction."+choice.ActionID] = action.ShortName
					}
					if tag := primaryTag(action.V04); choice.SourceID == "" && choice.ObjectID == "" && tag != "" {
						names["actionTag."+choice.ActionID] = tag
					}
				}
			}
			if choice.ObjectID != "" {
				names["object."+choice.ObjectID] = inventoryItemName(registry.Objects, InventoryItem{ObjectID: choice.ObjectID})
				if tag := primaryTag(registry.Objects[choice.ObjectID]); tag != "" {
					names["objectTag."+choice.ObjectID] = tag
				}
			}
		}
	}
	return names
}

func restoreWithCurrentHotkeys(change stateChange, current CharacterInstance) (stateChange, error) {
	for _, raw := range []*json.RawMessage{&change.Before, &change.After} {
		if *raw == nil {
			continue
		}
		var instance CharacterInstance
		if err := json.Unmarshal(*raw, &instance); err != nil {
			return change, err
		}
		if maps.Equal(instance.Hotkeys, current.Hotkeys) && maps.Equal(instance.ReactionPolicies, current.ReactionPolicies) {
			continue
		}
		instance.Hotkeys = current.Hotkeys
		instance.ReactionPolicies = current.ReactionPolicies
		encoded, err := json.Marshal(instance)
		if err != nil {
			return change, err
		}
		*raw = encoded
	}
	return change, nil
}

func hotkeysTOML(slots characterHotkeys, qualified bool) map[string]any {
	if len(slots) == 0 {
		return nil
	}
	table := make(map[string]any, len(slots))
	for slot, choice := range slots {
		action := choice.ActionID
		if qualified && action != "" {
			action = "action." + action
		}
		if choice.ObjectID != "" {
			object := choice.ObjectID
			if qualified {
				object = "object." + object
			}
			table[slot] = map[string]any{"action": action, "object": object}
		} else if choice.SourceID == "" {
			table[slot] = action
		} else {
			table[slot] = map[string]any{"action": action, "source": choice.SourceID}
		}
	}
	return table
}

func applyCharacterHotkey(session *Session, member *Member, command Command, registry EffectiveRegistry, mutation *characterMutation) error {
	instance := session.CharacterInstances[command.CharacterID]
	if instance.ID == "" || !memberCanAccessCharacter(session, member, instance.ID) {
		return fmt.Errorf("Нет доступа к персонажу")
	}
	change := command.CharacterHotkey
	if change == nil || !validHotkeySlot(change.Slot) {
		return fmt.Errorf("Некорректный слот горячей клавиши")
	}
	choice := hotkeyBinding{ActionSource: change.ActionSource, ObjectID: change.ObjectID}
	if err := (characterHotkeys{change.Slot: choice}).validate(); err != nil {
		return err
	}
	if choice.ActionID != "" && !characterCanBindAction(session.Ruleset, registry, instance, &choice) {
		return fmt.Errorf("Действие или его источник недоступны")
	}
	old, present := instance.Hotkeys[change.Slot]
	if change.Inherit && !present || !change.Inherit && present && old == choice {
		return nil
	}
	instance.Hotkeys = maps.Clone(instance.Hotkeys)
	if change.Inherit {
		delete(instance.Hotkeys, change.Slot)
	} else {
		if instance.Hotkeys == nil {
			instance.Hotkeys = make(characterHotkeys)
		}
		instance.Hotkeys[change.Slot] = choice
	}
	mutation.setInstance(instance)
	mutation.resultCharacterID = instance.ID
	return nil
}

func characterCanBindAction(ruleset RulesetSnapshot, registry EffectiveRegistry, instance CharacterInstance, choice *hotkeyBinding) bool {
	if _, ok := ruleset.actionPlans[choice.ActionID]; !ok || registry.mechanics == nil {
		return false
	}
	var grants []string
	objectID := choice.ObjectID
	if choice.SourceID == "" && objectID == "" {
		if instance.Materialized != nil {
			grants = instance.Materialized.ActionIDs
		} else {
			grants = registry.Presets[instance.PresetID].ActionIDs
		}
	} else {
		for _, item := range effectiveCharacterConfig(instance, registry).Inventory {
			object := registry.mechanics.objects[item.ObjectID]
			if choice.SourceID != "" && item.ID == choice.SourceID || objectID != "" && item.ObjectID == objectID && object.canStack(item) {
				grants = object.actions
				if object.canStack(item) {
					choice.SourceID, choice.ObjectID = "", item.ObjectID
				}
				break
			}
		}
	}
	return slices.ContainsFunc(grants, func(id string) bool {
		return slices.Contains(registry.mechanics.actionLeaves[id], choice.ActionID)
	})
}
