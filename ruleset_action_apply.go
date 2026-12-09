package main

import (
	"fmt"
	"maps"
	"slices"
)

type ActionChangePlan struct {
	SessionID         string            `json:"sessionId"`
	SceneID           string            `json:"sceneId"`
	SceneRevision     uint64            `json:"sceneRevision"`
	CampaignRevision  uint64            `json:"campaignRevision"`
	RegistryRevision  uint64            `json:"registryRevision"`
	CharacterRevision uint64            `json:"characterRevision"`
	Operations        []ActionOperation `json:"operations,omitempty"`
	Changes           []ActionChange    `json:"changes"`

	// Keep the validated copies for the atomic server commit. The
	// public change list describes the declared writes in execution order.
	replacements map[string]CharacterInstance
	areas        []AreaEffect
	areaBursts   []AreaEffect
	areaWrites   map[int]bool
	doors        map[ActionInstanceRef]bool
}

type ActionChange struct {
	Instance ActionInstanceRef `json:"instance"`
	Field    string            `json:"field"`
	Before   StatValue         `json:"before"`
	After    StatValue         `json:"after"`
}

func (r *actionExecution) apply(apply *actionApply) error {
	path := apply.path[1:]
	address := rulesetPath(apply.path)
	ref, ok := r.refs[apply.path[0]]
	if !ok {
		return fmt.Errorf("no instance at %s", address)
	}
	if ref.ElementID != "" || ref.DoorID != "" {
		return fmt.Errorf("scene object fields are read-only")
	}
	draft := r.draft(ref.CharacterID)
	before, write, err := r.savedField(&draft, ref, path)
	if err != nil {
		return fmt.Errorf("%s: %w", address, err)
	}
	r.frame.Bindings["value"] = before.Interface()
	value, err := r.frame.Evaluate(apply.formula)
	delete(r.frame.Bindings, "value")
	if err != nil {
		return err
	}
	after, err := tomlStatValue(value.scalar(), before.Type())
	if err != nil {
		return fmt.Errorf("%s: %w", address, err)
	}
	if err := write(after); err != nil {
		return fmt.Errorf("%s: %w", address, err)
	}
	r.plan.replacements[ref.CharacterID] = draft
	r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: ref, Field: rulesetPath(path), Before: before, After: after})
	r.appendTraceStep(ActionTraceStep{Kind: "change", Name: address, Before: traceScalar(before.Interface()), Result: traceScalar(after.Interface())})
	return nil
}

type savedFieldWriter func(StatValue) error

func (r *actionExecution) savedField(draft *CharacterInstance, ref ActionInstanceRef, path []string) (StatValue, savedFieldWriter, error) {
	if ref.ItemID != "" {
		items := effectiveCharacterConfig(*draft, r.registry).Inventory
		i := slices.IndexFunc(items, func(item InventoryItem) bool { return item.ID == ref.ItemID })
		if i < 0 {
			return StatValue{}, nil, fmt.Errorf("unknown item instance")
		}
		item := items[i]
		save := func() { *draft = ownCharacterInventory(*draft, r.registry); draft.Inventory[i] = item }
		switch path[0] {
		case "equipped":
			if len(path) == 1 {
				return BooleanStatValue(item.Equipped), func(v StatValue) error {
					if item.Equipped != v.Boolean() {
						item.Equipped = v.Boolean()
						save()
					}
					return nil
				}, nil
			}
		case "id", "object", "actions", "effects":
			return StatValue{}, nil, fmt.Errorf("item field is read-only")
		default:
			before, write, err := customSavedField(&item.Fields, path)
			if err != nil {
				return StatValue{}, nil, err
			}
			return before, func(v StatValue) error {
				if v == before {
					return nil
				}
				if err := write(v); err != nil {
					return err
				}
				save()
				return nil
			}, nil
		}
		return StatValue{}, nil, fmt.Errorf("unknown item field")
	}
	switch path[0] {
	case "stat":
		return r.savedStat(draft, path)
	case "name":
		if len(path) == 1 {
			return StringStatValue(draft.Name), func(v StatValue) error {
				if err := validateText("character name", v.String(), MaxDefinitionNameRunes, true); err != nil {
					return err
				}
				draft.Name = v.String()
				return nil
			}, nil
		}
	case "id", "inventory", "actions", "effects":
		return StatValue{}, nil, fmt.Errorf("character field is read-only")
	default:
		fields := effectiveCharacterConfig(*draft, r.registry).V04
		before, write, err := customSavedField(&fields, path)
		if err != nil {
			return StatValue{}, nil, err
		}
		return before, func(v StatValue) error {
			if v == before {
				return nil
			}
			if err := write(v); err != nil {
				return err
			}
			draft.V04, draft.InheritFields = fields, false
			return nil
		}, nil
	}
	return StatValue{}, nil, fmt.Errorf("unknown character field")
}

func (r *actionExecution) savedStat(draft *CharacterInstance, path []string) (StatValue, savedFieldWriter, error) {
	if len(path) < 3 {
		return StatValue{}, nil, fmt.Errorf("expected an editable stat base or resource current")
	}
	id, field := rulesetPath(path[1:len(path)-1]), path[len(path)-1]
	def := r.registry.Stats[id]
	if def.V04 == nil {
		return StatValue{}, nil, fmt.Errorf("unknown v0.4 stat %q", id)
	}
	preset := r.registry.Presets[draft.PresetID]
	switch field {
	case "current":
		if def.IsResource() {
			before, exists := draft.ResourceCurrent[id]
			if !exists {
				// The initially projected current is independent of a staged
				// base or equipment change and can be initialized only once.
				instance := r.session.CharacterInstances[draft.ID]
				if r.initialCharacter != nil {
					instance = *r.initialCharacter
				}
				state, err := resourceState(instance, &preset, r.registry)
				if err != nil {
					return StatValue{}, nil, err
				}
				before = state.Resources[id].Current
			}
			return before, func(v StatValue) error {
				if draft.ResourceCurrent == nil {
					draft.ResourceCurrent = map[string]StatValue{}
				}
				draft.ResourceCurrent[id] = v
				return nil
			}, nil
		}
	case "base":
		if def.Default != nil {
			if draft.Materialized == nil {
				*draft = MaterializeCharacter(*draft, &preset, r.registry)
			}
			values := draft.Materialized.Stats
			if def.IsResource() {
				values = draft.Materialized.ResourceInitial
			}
			before, ok := values[id]
			if !ok {
				before = *def.Default
			}
			return before, func(v StatValue) error { values[id] = v; return nil }, nil
		}
	}
	return StatValue{}, nil, fmt.Errorf("expected an editable stat base or resource current")
}

func customSavedField(fields **RulesetFields, path []string) (StatValue, savedFieldWriter, error) {
	if *fields == nil {
		return StatValue{}, nil, fmt.Errorf("no saved instance field")
	}
	raw := (*fields).values
	var ancestors []map[string]any
	for _, key := range path[:len(path)-1] {
		ancestors = append(ancestors, raw)
		child, _ := raw[key].(map[string]any)
		if child == nil {
			return StatValue{}, nil, fmt.Errorf("no saved instance field")
		}
		raw = child
	}
	key := path[len(path)-1]
	old := raw[key]
	if rulesetStatType(old) == "" {
		return StatValue{}, nil, fmt.Errorf("expected an existing saved scalar field")
	}
	before, err := tomlStatValue(old, rulesetStatType(old))
	if err != nil {
		return StatValue{}, nil, err
	}
	return before, func(v StatValue) error {
		child := maps.Clone(raw)
		child[key] = v.Interface()
		for i := len(ancestors) - 1; i >= 0; i-- {
			parent := maps.Clone(ancestors[i])
			parent[path[i]] = child
			child = parent
		}
		next, err := newRulesetFields(child)
		if err == nil {
			*fields = next
		}
		return err
	}, nil
}

func (r *actionExecution) validatePlan() error {
	for _, id := range sortedDefinitionIDs(r.plan.replacements) {
		draft := r.plan.replacements[id]
		if err := ValidateCharacterInstance(draft, r.registry); err != nil {
			return fmt.Errorf("character %q: %w", id, err)
		}
		draft, _, err := preserveResourceCurrents(r.session.CharacterInstances[id], r.registry, draft, r.registry, "")
		if err != nil {
			return fmt.Errorf("character %q: %w", id, err)
		}
		r.plan.replacements[id] = draft
	}
	if len(r.plan.Operations) > 0 {
		total := 0
		for id := range r.session.timedRecipients {
			if _, staged := r.plan.replacements[id]; !staged {
				total += len(r.session.CharacterInstances[id].TimedEffects)
			}
		}
		for _, draft := range r.plan.replacements {
			total += len(draft.TimedEffects)
		}
		if total > maxCampaignTimedEffects {
			return fmt.Errorf("campaign timed effect limit reached")
		}
	}
	for _, op := range r.plan.Operations {
		if op.Kind != "grant" && op.Kind != "areaGrant" {
			continue
		}
		def := r.registry.mechanics.effects[op.EffectID]
		if def.periodic == nil {
			continue
		}
		c := r.plan.replacements[op.Instance.CharacterID]
		for _, e := range c.TimedEffects {
			if e.ID == op.TimedID {
				if e.immediate(def) || r.session.EffectTimeDisabled {
					break
				}
				if _, err := periodicWrite(r.session, r.registry, c, e, def.periodic); err != nil {
					return fmt.Errorf("invalid periodic apply: %w", err)
				}
				break
			}
		}
	}
	return nil
}
