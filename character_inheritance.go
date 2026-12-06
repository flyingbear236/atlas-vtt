package main

import "slices"

// The returned configuration borrows immutable preset data. Never persist or
// mutate this view: copy only the block being changed on the stored instance.
func effectiveCharacterConfig(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	p := registry.Presets[instance.PresetID]
	if instance.InheritInventory {
		instance.Inventory = p.Inventory
	}
	if instance.InheritEffects {
		instance.EffectIDs = p.EffectIDs
	}
	if instance.InheritFields {
		instance.V04 = p.V04
	}
	return instance
}

func ownCharacterInventory(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	instance.Inventory = slices.Clone(effectiveCharacterConfig(instance, registry).Inventory)
	instance.InheritInventory = false
	return instance
}

func ownCharacterEffects(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	instance.EffectIDs = slices.Clone(effectiveCharacterConfig(instance, registry).EffectIDs)
	instance.InheritEffects = false
	return instance
}

func ownCharacterFields(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	if instance.InheritFields {
		instance.V04 = registry.Presets[instance.PresetID].V04
		instance.InheritFields = false
	}
	return instance
}

// A wire snapshot includes the effective inventory for existing clients. Strip
// derived fields before comparing an optimistic edit against stored state.
func storedCharacterConfig(instance CharacterInstance) CharacterInstance {
	if instance.InheritInventory {
		instance.Inventory = nil
	}
	if instance.InheritEffects {
		instance.EffectIDs = nil
	}
	if instance.InheritFields {
		instance.V04 = nil
	}
	return instance
}
