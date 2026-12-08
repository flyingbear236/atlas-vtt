package main

import "strings"

func canInspectTokenEffects(session *Session, member *Member, preview bool, characterID string) bool {
	if member == nil || member.Revoked {
		return false
	}
	if preview {
		return memberOwnsPublishedCharacter(session, member, characterID)
	}
	return memberCanAccessCharacter(session, member, characterID)
}

func timedEffectIsSuppressed(active *ActiveEffects, def *compiledEffect, effect TimedEffect) bool {
	if !def.unique || def.sourceScope || len(def.targets) == 0 {
		return false
	}
	for _, group := range active.forTarget(def.targets[0]) {
		if group.id == effect.EffectID && len(group.sources) > 0 {
			return group.sources[0].SourceID != "timed:"+effect.ID
		}
	}
	return false
}

type tokenEffectNames struct {
	Temporary []string `json:"temporary,omitempty"`
	Permanent []string `json:"permanent,omitempty"`
}

// Keep descriptions and tick forecasts on the hover request.
func tokenEffectNamesForCharacter(registry EffectiveRegistry, instance CharacterInstance) *tokenEffectNames {
	mechanics := registry.mechanics
	if mechanics == nil || len(mechanics.effects) == 0 {
		return nil
	}
	instance = effectiveCharacterConfig(instance, registry)
	var names tokenEffectNames
	seen := map[string]bool{}
	add := func(id string, permanent bool) {
		fields := registry.Effects[id]
		if fields == nil || mechanics.effects[id] == nil {
			return
		}
		name, _ := fields.values["name"].(string)
		if name == "" {
			name = id
		}
		if seen[name] {
			return
		}
		seen[name] = true
		if permanent {
			names.Permanent = append(names.Permanent, name)
		} else {
			names.Temporary = append(names.Temporary, name)
		}
	}

	var active *ActiveEffects
	indexed := false
	// A name present in both groups is listed once, among temporary effects.
	for _, permanent := range []bool{false, true} {
		for _, effect := range instance.TimedEffects {
			def := mechanics.effects[effect.EffectID]
			if def == nil || effect.Permanent != permanent {
				continue
			}
			if def.unique && !def.sourceScope && def.periodic == nil {
				if !indexed {
					_, active, _ = registry.characterGrants(instance, nil, true)
					indexed = true
				}
				if timedEffectIsSuppressed(active, def, effect) {
					continue
				}
			}
			add(effect.EffectID, permanent)
		}
	}
	for _, item := range instance.Inventory {
		if item.Equipped {
			for _, id := range mechanics.objects[item.ObjectID].effects {
				add(id, true)
			}
		}
	}
	for _, id := range instance.EffectIDs {
		add(id, true)
	}
	if len(seen) == 0 {
		return nil
	}
	return &names
}

func characterSheetEffectGrants(registry EffectiveRegistry, instance CharacterInstance) []EffectGrant {
	grants := make([]EffectGrant, 0, len(instance.EffectIDs))
	for _, id := range instance.EffectIDs {
		grants = append(grants, EffectGrant{EffectID: id, SourceID: instance.ID})
	}
	if registry.mechanics != nil {
		for _, effect := range instance.TimedEffects {
			if def := registry.mechanics.effects[effect.EffectID]; def != nil && def.periodic == nil {
				grants = append(grants, EffectGrant{EffectID: effect.EffectID, SourceID: "timed:" + effect.ID})
			}
		}
	}
	return grants
}

func tokenEffectsForHover(session *Session, member *Member, registry EffectiveRegistry, instance CharacterInstance, mode string) []timedEffectView {
	instance = effectiveCharacterConfig(instance, registry)
	_, active, _ := registry.characterGrants(instance, nil, true)
	realtime := session.CombatSceneID == "" && !session.EffectTimeDisabled
	var effects []timedEffectView
	for _, view := range timedEffectsForSheet(session, member, instance, registry, realtime, active) {
		if view.State == "inactive" || mode == "temporary" && view.Permanent {
			continue
		}
		if view.Periodic && (view.Immediate || view.TimeDisabled) {
			view.RetainOnExit = false
		}
		effects = append(effects, view)
	}
	if mode == "all" {
		details := inventorySheetDetails(registry, instance.Inventory, true, characterSheetEffectGrants(registry, instance)...)
		appendEffect := func(effect inventorySheetEffect) {
			if effect.State != "inactive" {
				effects = append(effects, timedEffectView{inventorySheetEffect: effect})
			}
		}
		for _, item := range instance.Inventory {
			for _, effect := range details[item.ID].Effects {
				appendEffect(effect)
			}
		}
		for _, effect := range directCharacterEffectsForSheet(registry, instance, details) {
			appendEffect(effect)
		}
	}
	for i := range effects {
		view := &effects[i]
		view.SourceID, view.ArtworkAssetID = "", ""
		for j, target := range view.Targets {
			view.Targets[j] = tokenEffectTargetName(registry, target)
		}
	}
	return effects
}

func tokenEffectTargetName(registry EffectiveRegistry, target string) string {
	path := strings.TrimPrefix(strings.TrimPrefix(target, "actor."), "target.")
	if suffix, ok := strings.CutPrefix(path, "action."); ok {
		for id := suffix; id != ""; {
			if name := registry.Actions[id].Name; name != "" {
				if rest := strings.TrimPrefix(suffix[len(id):], "."); rest != "" {
					return name + " · " + rest
				}
				return name
			}
			index := strings.LastIndexByte(id, '.')
			if index < 0 {
				break
			}
			id = id[:index]
		}
	}
	return timedEffectTargetName(registry, path)
}
