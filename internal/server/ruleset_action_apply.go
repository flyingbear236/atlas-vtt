package server

import (
	"fmt"
	"maps"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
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
	replacements       map[string]CharacterInstance
	grantedLink        bool
	areas              []AreaEffect
	areaBursts         []AreaEffect
	areaWrites         map[int]bool
	rollDecisionWrites map[int]bool
	transitionWrites   map[int]bool
	linkedTarget       *replyTarget
	doors              map[ActionInstanceRef]bool
	object             *SceneElement
	placement          *actionPlacement
	movement           *actionMovement
}

type ActionChange struct {
	Instance ActionInstanceRef `json:"instance"`
	Field    string            `json:"field"`
	Before   defs.StatValue    `json:"before"`
	After    defs.StatValue    `json:"after"`
}

func (r *actionExecution) apply(apply *actionApply) error {
	path := apply.path[1:]
	address := rulesource.Path(apply.path)
	ref, ok := r.refs[apply.path[0]]
	if !ok {
		return fmt.Errorf("no instance at %s", address)
	}
	if ref.DoorID != "" {
		return fmt.Errorf("scene object fields are read-only")
	}
	var draft CharacterInstance
	var before defs.StatValue
	var write savedFieldWriter
	var err error
	if ref.ElementID != "" {
		before, write, err = r.objectField(ref.ElementID, path)
	} else {
		draft = r.draft(ref.CharacterID)
		before, write, err = r.savedField(&draft, ref, path)
	}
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
	if ref.ElementID == "" {
		r.plan.replacements[ref.CharacterID] = draft
	}
	r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: ref, Field: rulesource.Path(path), Before: before, After: after})
	r.appendTraceStep(ActionTraceStep{Kind: "change", Name: address, Before: traceScalar(before.Interface()), Result: traceScalar(after.Interface())})
	return nil
}

type savedFieldWriter func(defs.StatValue) error

func (r *actionExecution) savedField(draft *CharacterInstance, ref ActionInstanceRef, path []string) (defs.StatValue, savedFieldWriter, error) {
	if ref.ItemID != "" {
		items := effectiveCharacterConfig(*draft, r.registry).Inventory
		i := slices.IndexFunc(items, func(item InventoryItem) bool { return item.ID == ref.ItemID })
		if i < 0 {
			return defs.StatValue{}, nil, fmt.Errorf("unknown item instance")
		}
		item := items[i]
		save := func() { *draft = ownCharacterInventory(*draft, r.registry); draft.Inventory[i] = item }
		switch path[0] {
		case "equipped":
			if len(path) == 1 {
				return defs.BooleanStatValue(item.Equipped), func(v defs.StatValue) error {
					if item.Equipped != v.Boolean() {
						item.Equipped = v.Boolean()
						save()
					}
					return nil
				}, nil
			}
		case "id", "object", "actions", "effects":
			return defs.StatValue{}, nil, fmt.Errorf("item field is read-only")
		default:
			before, write, err := customSavedField(&item.Fields, path)
			if err != nil {
				return defs.StatValue{}, nil, err
			}
			return before, func(v defs.StatValue) error {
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
		return defs.StatValue{}, nil, fmt.Errorf("unknown item field")
	}
	switch path[0] {
	case "tags":
		return defs.StatValue{}, nil, fmt.Errorf("game tags are read-only")
	case "appearance":
		return r.registry.savedAppearance(draft, path)
	case "stat":
		return r.savedStat(draft, path)
	case "name":
		if len(path) == 1 {
			return defs.StringStatValue(draft.Name), func(v defs.StatValue) error {
				if err := defs.ValidateText("character name", v.String(), defs.MaxDefinitionNameRunes, true); err != nil {
					return err
				}
				draft.Name = v.String()
				return nil
			}, nil
		}
	case "id", "inventory", "actions", "effects":
		return defs.StatValue{}, nil, fmt.Errorf("character field is read-only")
	default:
		fields := effectiveCharacterConfig(*draft, r.registry).V04
		before, write, err := customSavedField(&fields, path)
		if err != nil {
			return defs.StatValue{}, nil, err
		}
		return before, func(v defs.StatValue) error {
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
	return defs.StatValue{}, nil, fmt.Errorf("unknown character field")
}

func (r *actionExecution) savedStat(draft *CharacterInstance, path []string) (defs.StatValue, savedFieldWriter, error) {
	if len(path) < 3 {
		return defs.StatValue{}, nil, fmt.Errorf("expected an editable stat base or resource current")
	}
	id, field := rulesource.Path(path[1:len(path)-1]), path[len(path)-1]
	def := r.registry.Stats[id]
	if def.V04 == nil {
		return defs.StatValue{}, nil, fmt.Errorf("unknown v0.4 stat %q", id)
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
					return defs.StatValue{}, nil, err
				}
				before = state.Resources[id].Current
			}
			return before, func(v defs.StatValue) error {
				if draft.ResourceCurrent == nil {
					draft.ResourceCurrent = map[string]defs.StatValue{}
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
			return before, func(v defs.StatValue) error { values[id] = v; return nil }, nil
		}
	}
	return defs.StatValue{}, nil, fmt.Errorf("expected an editable stat base or resource current")
}

func customSavedField(fields **defs.RulesetFields, path []string) (defs.StatValue, savedFieldWriter, error) {
	if *fields == nil {
		return defs.StatValue{}, nil, fmt.Errorf("no saved instance field")
	}
	raw := (*fields).Values()
	var ancestors []map[string]any
	for _, key := range path[:len(path)-1] {
		ancestors = append(ancestors, raw)
		child, _ := raw[key].(map[string]any)
		if child == nil {
			return defs.StatValue{}, nil, fmt.Errorf("no saved instance field")
		}
		raw = child
	}
	key := path[len(path)-1]
	old := raw[key]
	if rulesetStatType(old) == "" {
		return defs.StatValue{}, nil, fmt.Errorf("expected an existing saved scalar field")
	}
	before, err := tomlStatValue(old, rulesetStatType(old))
	if err != nil {
		return defs.StatValue{}, nil, err
	}
	return before, func(v defs.StatValue) error {
		child := maps.Clone(raw)
		child[key] = v.Interface()
		for i := len(ancestors) - 1; i >= 0; i-- {
			parent := maps.Clone(ancestors[i])
			parent[path[i]] = child
			child = parent
		}
		next, err := defs.NewRulesetFields(child)
		if err == nil {
			*fields = next
		}
		return err
	}, nil
}

func (r *actionExecution) validatePlan() error {
	if e := r.plan.object; e != nil {
		r.releaseBrokenAnchors(*e)
	}
	if err := r.reconcileEffectPlan(); err != nil {
		return err
	}
	for _, id := range defs.SortedIDs(r.plan.replacements) {
		if r.plan.SceneID != r.session.CombatSceneID && r.session.inBattle(id) {
			return fmt.Errorf("Персонаж участвует в пошаговом бою")
		}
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
		total := r.session.effectTotal(nil)
		for id, draft := range r.plan.replacements {
			total += len(draft.TimedEffects)
			if sim := r.session.sim; sim != nil {
				total -= sim.counts[id]
			} else if r.session.timedRecipients[id] {
				total -= len(r.session.CharacterInstances[id].TimedEffects)
			}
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
				if def.impact != nil || e.immediate(def) || r.session.EffectTimeDisabled {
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

const (
	maxActionCallDepth  = 4
	maxActionCallRepeat = 8
	maxActionCalls      = 24
	maxCompoundOps      = 192
	maxCompoundResults  = 128 // Conservative path budget, including completed calls. No preallocation.
	maxCallSources      = 16
)

type actionCallCandidate struct {
	inheritedObjects           map[string]bool
	args                       []callExpression
	id, name, actionID, modeID string
	objects                    []string
}

type actionCall struct {
	area                   *areaSelection
	source, target, commit string
	optional               bool
	candidates             []actionCallCandidate
}

func callReference(raw any, kind string) (string, error) {
	ref, _ := raw.(string)
	parts, err := rulesource.ParsePath(ref)
	if err != nil || len(parts) < 2 || parts[0] != kind {
		return "", fmt.Errorf("expected a %s reference, got %q", kind, ref)
	}
	return rulesource.Path(parts[1:]), nil
}

func parseActionCall(table map[string]any) (*actionCall, error) {
	call := &actionCall{}
	call.source, _ = table["source"].(string)
	call.target, _ = table["target"].(string)
	call.commit, _ = table["commit"].(string)
	for _, field := range []struct {
		name  string
		value string
	}{{"source", call.source}, {"target", call.target}} {
		if field.name == "target" && field.value == "area" {
			continue
		}
		if field.value != "none" && field.value != "same" && field.value != "choose" {
			return nil, fmt.Errorf("%s must be none, same or choose", field.name)
		}
	}
	if call.commit != "each" && call.commit != "sum" && call.commit != "one" {
		return nil, fmt.Errorf("commit must be each, sum or one")
	}
	if call.commit == "sum" && call.target != "same" {
		return nil, fmt.Errorf("sum requires target = 'same'")
	}
	if raw, exists := table["optional"]; exists {
		var ok bool
		call.optional, ok = raw.(bool)
		if !ok {
			return nil, fmt.Errorf("optional must be boolean")
		}
	}
	tables, err := actionStepTableList(table["candidates"], maxStepChoices)
	if err != nil {
		return nil, fmt.Errorf("candidates: %w", err)
	}
	if call.target == "area" || table["area"] != nil {
		if len(tables) != 1 || call.commit != "each" || call.source == "choose" || call.target != "area" && call.target != "choose" || call.optional && call.target != "choose" {
			return nil, fmt.Errorf("area requires one fixed candidate, commit each and target area or choose")
		}
		call.area, err = parseAreaSelection(table, call.target == "choose")
		if err != nil {
			return nil, err
		}
	}
	if call.commit == "one" && (len(tables) != 1 || table["count"] != nil || call.asks()) {
		return nil, fmt.Errorf("commit one requires a single fixed candidate without count, optional choice or source/target selection")
	}
	seen := map[string]bool{}
	for _, fields := range tables {
		if err := defs.CheckStepFields(fields, "id name action mode objects args inherit_source"); err != nil {
			return nil, err
		}
		candidate := actionCallCandidate{}
		candidate.id, _ = fields["id"].(string)
		if err := defs.ValidateID(candidate.id); err != nil {
			return nil, fmt.Errorf("candidate id: %w", err)
		}
		if seen[candidate.id] {
			return nil, fmt.Errorf("duplicate candidate %q", candidate.id)
		}
		seen[candidate.id] = true
		candidate.name, err = rulesource.String(fields, "name", false)
		if err != nil {
			return nil, err
		}
		if err := defs.ValidateText("name", candidate.name, defs.MaxDefinitionNameRunes, true); err != nil {
			return nil, err
		}
		candidate.actionID, err = callReference(fields["action"], "action")
		if err != nil {
			return nil, err
		}
		candidate.modeID, err = rulesource.String(fields, "mode", false)
		if err != nil {
			return nil, err
		}
		if raw, exists := fields["inherit_source"]; exists {
			if raw != true || call.source != "same" || fields["objects"] != nil {
				return nil, fmt.Errorf("inherit_source = true requires source = same without objects")
			}
			candidate.inheritedObjects = map[string]bool{}
		}
		if raw, ok := fields["objects"]; ok {
			objects, err := rulesource.Strings(raw, "objects", false)
			if err != nil || len(objects) == 0 || len(objects) > maxStepChoices || call.source == "none" {
				return nil, fmt.Errorf("objects requires 1–%d references and an item source", maxStepChoices)
			}
			for _, ref := range objects {
				objectID, err := callReference(ref, "object")
				if err != nil {
					return nil, err
				}
				if slices.Contains(candidate.objects, objectID) {
					return nil, fmt.Errorf("duplicate object %q", objectID)
				}
				candidate.objects = append(candidate.objects, objectID)
			}
		}
		call.candidates = append(call.candidates, candidate)
	}
	return call, nil
}

func (c actionCall) asks() bool {
	return c.optional || len(c.candidates) > 1 || c.source == "choose" || c.target == "choose"
}

func (s *RulesetSnapshot) validateActionCallGraph() error {
	plans := s.actionPlans
	depths := make(map[string]int, len(plans))
	budgets := make(map[string]callBudget, len(plans))
	visiting := map[string]bool{}
	var visit func(string, int) (int, error)
	visit = func(id string, depth int) (int, error) {
		if visiting[id] {
			return 0, fmt.Errorf("cyclic action call at action.%s", id)
		}
		if depth > maxActionCallDepth {
			return 0, fmt.Errorf("action calls exceed depth %d", maxActionCallDepth)
		}
		if known := depths[id]; known != 0 {
			return known, nil
		}
		visiting[id] = true
		defer delete(visiting, id)
		parent := plans[id]
		if rule := parent.impactRule(); rule != nil {
			if err := rule.validate(s, parent); err != nil {
				return 0, fmt.Errorf("action.%s.impact: %w", id, err)
			}
		}
		parent.unsafeMovementReply = slices.ContainsFunc(parent.consequenceBlocks(), func(b actionConsequences) bool {
			return b.area != nil || b.door != ""
		})
		if parent.anchor != "" && !parent.callOnly {
			return 0, fmt.Errorf("action.%s: anchored link requires call_only", id)
		}
		height := 1
		for _, step := range parent.steps {
			for _, edge := range step.edges {
				if place := edge.place; place != nil {
					if _, ok := s.Registry.Presets[place.preset]; !ok || parent.callOnly || parent.reaction != nil || slices.ContainsFunc(step.edges, func(option actionStepEdge) bool { return parent.steps[option.next].kind != "finish" }) {
						return 0, fmt.Errorf("action.%s: place requires an existing preset, a direct action and a finish step", id)
					}
					if parent.placement != nil || len(step.edges) != 2 || len(parent.costs) != 0 || slices.ContainsFunc(parent.modes, func(m compiledActionMode) bool { return len(m.costs) != 0 }) {
						return 0, fmt.Errorf("action.%s: use one GM confirmation and a free fallback, put the cost on the placement option", id)
					}
					parent.placement = &edge
				}
			}
			parent.hasChoice = parent.hasChoice || step.kind == "choice" ||
				step.check != nil && (step.check.bonus != nil || step.check.retry != nil && !step.check.retry.auto) || step.check.poolChoice()
			parent.hasStagedRoll = parent.hasStagedRoll || step.kind == "roll"
			if step.call == nil {
				continue
			}
			parent.hasChoice = parent.hasChoice || step.call.asks()
			parent.unsafeMovementReply = parent.unsafeMovementReply || step.call.asks() || step.call.area != nil
			for _, candidate := range step.call.candidates {
				child, ok := plans[candidate.actionID]
				if !ok {
					return 0, fmt.Errorf("action.%s step %s: unknown executable action.%s", id, step.id, candidate.actionID)
				}
				if err := validateActionCallCandidate(parent, child, step.call, candidate, s.Registry.Objects); err != nil {
					return 0, fmt.Errorf("action.%s step %s: %w", id, step.id, err)
				}
				next, err := visit(candidate.actionID, depth+1)
				if err != nil {
					return 0, err
				}
				resolved := plans[candidate.actionID]
				if resolved.anchor != "" && (parent.selector != "select(object)" || step.call.target != "choose") {
					return 0, fmt.Errorf("action.%s: anchored link requires an object and a chosen character", id)
				}
				if resolved.anchor != "" {
					parent.objectAnchor = true
					parent.objectFields = append(parent.objectFields, resolved.anchor)
				}
				if resolved.placement != nil {
					return 0, fmt.Errorf("action.%s: placement requires a direct GM decision", id)
				}
				if parent.reaction != nil && parent.reaction.Help != nil && resolved.impactRule() == nil {
					return 0, fmt.Errorf("action.%s: a reply can only call a fixed impact", id)
				}
				if rule := resolved.impactRule(); rule != nil {
					if step.call.commit != "one" || step.call.target != "same" || step.call.source != "none" || len(step.call.candidates) != 1 {
						return 0, fmt.Errorf("action.%s step %s: impact needs one fixed calculation, same target and no source", id, step.id)
					}
					key := returnKey(step.id, resolved.steps[1].outputs[0].name)
					parent.impacts = append(parent.impacts, impactCall{step: step.id, action: candidate.actionID, result: key, rule: rule})
					if rule.transition != "" {
						if _, err := visit(rule.transition, depth+1); err != nil {
							return 0, err
						}
						transition := plans[rule.transition]
						parent.hasStagedRoll = parent.hasStagedRoll || transition.hasStagedRoll
						parent.hasChoice = parent.hasChoice || transition.hasChoice
						if parent.reaction != nil && parent.reaction.Help != nil && slices.ContainsFunc(transition.steps, func(s actionStep) bool { return s.choice != nil }) {
							return 0, fmt.Errorf("action.%s: reply cannot require a transition choice", id)
						}
					}
					if rule.after != "" {
						// Both the second calculation and a recipient's follow-up
						// run at the original call depth, never recursively.
						if _, err := visit(rule.after, depth+1); err != nil {
							return 0, err
						}
						parent.hasStagedRoll = parent.hasStagedRoll || plans[rule.after].hasStagedRoll
						parent.hasChoice = parent.hasChoice || plans[rule.after].hasChoice
					}
				}
				parent.unsafeMovementReply = parent.unsafeMovementReply || resolved.unsafeMovementReply
				parent.inheritsSource = parent.inheritsSource || step.call.source == "same" && (candidate.inheritedObjects != nil || resolved.inheritsSource)
				parent.hasChoice = parent.hasChoice || resolved.hasChoice
				parent.hasStagedRoll = parent.hasStagedRoll || resolved.hasStagedRoll
				height = max(height, next+1)
			}
		}
		if err := parent.validateImpactWrites(); err != nil {
			return 0, fmt.Errorf("action.%s: %w", id, err)
		}
		if r := parent.reaction; r != nil && r.Trigger == "before_exit" && (parent.callOnly || parent.unsafeMovementReply || len(parent.modes) > 1 || r.TargetFilter != nil && r.TargetFilter.UsesRandom) {
			return 0, fmt.Errorf("action.%s: before_exit requires a deterministic filter, one execution mode, fixed calls and no map writes", id)
		}
		if height > maxActionCallDepth {
			return 0, fmt.Errorf("action.%s exceeds call depth %d", id, maxActionCallDepth)
		}
		budget, err := s.actionBudget(parent, budgets)
		if err != nil {
			return 0, fmt.Errorf("action.%s: %w", id, err)
		}
		budgets[id] = budget
		parent.targetAccess = budget.access
		depths[id] = height
		plans[id] = parent
		return height, nil
	}
	for _, id := range defs.SortedIDs(plans) {
		if _, err := visit(id, 1); err != nil {
			return err
		}
	}
	return nil
}

func validateActionCallCandidate(parent, child compiledAction, call *actionCall, candidate actionCallCandidate, objects map[string]*defs.RulesetFields) error {
	if child.areaCall != nil {
		return fmt.Errorf("a fixed area must be confirmed by a direct action")
	}
	if call.area != nil {
		if child.selector != "select(character)" || !child.callOnly || len(child.costs)+len(child.modes) != 0 || child.reaction != nil {
			return fmt.Errorf("area requires a costless internal action with select(character)")
		}
	}
	if child.movement != nil {
		return fmt.Errorf("action.%s with movement requires a direct command", candidate.actionID)
	}
	if child.turnPrompt != "" || child.turnAt != "" {
		return fmt.Errorf("action.%s with turn_prompt or at requires a direct command", candidate.actionID)
	}
	if child.reaction != nil && child.reaction.Only {
		return fmt.Errorf("reaction-only action cannot be called as a subaction")
	}
	if len(child.modes) != 0 || candidate.modeID != "" {
		mode, err := child.mode(candidate.modeID)
		if err != nil {
			return fmt.Errorf("invalid mode of action.%s: %w", candidate.actionID, err)
		}
		if call.source == "none" && mode.needsSource {
			return fmt.Errorf("mode of action.%s requires an item source", candidate.actionID)
		}
	}
	for _, id := range candidate.objects {
		if objects[id] == nil {
			return fmt.Errorf("unknown object.%s", id)
		}
	}
	if (call.source == "choose" || child.callOnly && call.source == "same") && len(candidate.objects) == 0 && candidate.inheritedObjects == nil {
		return fmt.Errorf("action.%s requires an explicit object allowlist or inherited source", candidate.actionID)
	}
	if call.source == "none" && child.selector == "source" {
		return fmt.Errorf("action.%s requires an item source", candidate.actionID)
	}
	switch call.target {
	case "none":
		if spatialSelector(child.selector) {
			return fmt.Errorf("action.%s requires a target", candidate.actionID)
		}
	case "same":
		if parent.selector != child.selector || parent.selector == "" || parent.selector == "source" {
			return fmt.Errorf("action.%s must use the same target selector as its parent", candidate.actionID)
		}
		if child.spatial() && !parent.spatial() {
			return fmt.Errorf("action.%s requires spatial targeting on the parent", candidate.actionID)
		}
	case "choose":
		if !spatialSelector(child.selector) {
			return fmt.Errorf("action.%s does not select a target", candidate.actionID)
		}
	}
	if call.commit == "sum" {
		if !child.callOnly || len(child.costs) != 0 || len(child.modes) != 0 || len(child.steps) == 0 || child.reaction != nil {
			return fmt.Errorf("%s requires a costless internal action with steps", call.commit)
		}
		for i, step := range child.steps {
			if step.kind == "apply" || step.kind == "call" || step.check.paidRetry() {
				return fmt.Errorf("action.%s.steps.%d: %s forbids writes, calls and paid decisions", candidate.actionID, i, call.commit)
			}
			if step.kind == "finish" && step.program == nil {
				return fmt.Errorf("sum requires numeric output on every finish")
			}
		}
		if parent.selector != "select(character)" && parent.selector != "self" {
			return fmt.Errorf("sum requires one character target")
		}
	}
	return nil
}

// Forward-only edges let us bound every path in reverse order. Child plans
// have already been visited by the depth/cycle check. Exclusive branches and
// alternative candidates contribute their maximum, not the sum of all arms.
type callBudget struct {
	calls, ops, results int
	access              targetWriteAccess
}

func (b *callBudget) include(other callBudget) {
	b.calls = max(b.calls, other.calls)
	b.ops = max(b.ops, other.ops)
	b.results = max(b.results, other.results)
}

func (plan *compiledAction) atomicAccess(s *RulesetSnapshot, missingTarget bool) targetWriteAccess {
	required := plan.requiredAccess(plan.direct, s, missingTarget)
	// Without a fallback the action can finish without any outcome.
	if n := len(plan.outcomes); n > 0 && plan.outcomes[n-1].when == nil {
		common := targetGM
		for _, outcome := range plan.outcomes {
			// matchesOutcome stops at a skipped condition, even with a fallback.
			if missingTarget && outcome.when != nil && outcome.when.UsesOptionalTarget {
				return required
			}
			common = min(common, plan.requiredAccess(outcome.consequences, s, missingTarget))
		}
		required = max(required, common)
	}
	return required
}

func (s *RulesetSnapshot) actionBudget(plan compiledAction, children map[string]callBudget) (callBudget, error) {
	if len(plan.steps) == 0 {
		return callBudget{access: plan.atomicAccess(s, false)}, nil
	}
	// Components share one confirmed loss per recipient for the whole hit.
	var follow callBudget
	for _, c := range plan.impacts {
		if c.rule.after != "" || c.rule.transition != "" {
			n := 1
			if c.rule.link != "" {
				n = 2
			}
			var total callBudget
			for _, id := range []string{c.rule.transition, c.rule.after} {
				if id != "" {
					b := children[id]
					total.calls += n * (1 + b.calls)
					total.ops += n * b.ops
					// The recipient frame is gone before an after-action can
					// start. Its params alias the already counted outputs.
					if id == c.rule.transition {
						total.results = n * (b.results - len(s.actionPlans[id].params))
					} else {
						total.results = max(total.results, n*b.results)
					}
				}
			}
			follow.include(total)
		}
	}
	tails := make([]callBudget, len(plan.steps))
	for i := len(plan.steps) - 1; i >= 0; i-- {
		step := plan.steps[i]
		b := &tails[i]
		if step.next >= 0 {
			b.include(tails[step.next])
			b.access = tails[step.next].access
		} else if len(step.edges)+len(step.outcomes) > 0 {
			// Only reject before the roll if every alternative is denied.
			b.access = targetGM
		}
		for _, edge := range step.edges {
			b.include(tails[edge.next])
			b.access = min(b.access, tails[edge.next].access)
		}
		for _, branch := range step.outcomes {
			b.include(tails[branch.next])
			b.access = min(b.access, tails[branch.next].access)
		}
		b.ops += 1 + len(step.locals)
		b.results += len(step.locals)
		switch step.kind {
		case "apply":
			b.access = max(b.access, plan.requiredAccess(step.consequences, s, false))
		case "branch", "calculate", "choice", "roll":
			b.results++
			if step.check != nil {
				for _, pool := range step.check.pools {
					if pool != nil {
						b.results += len(pool.flags)
					}
				}
			}
			if step.check != nil && step.check.success != "" {
				b.results++
				if step.check.opponentResult != "" {
					b.results++
				}
			}
			if step.check != nil && step.check.faceResult != "" {
				b.results++
			}
		case "finish":
			b.results += len(step.outputs)
			if step.program != nil {
				b.results++
			}
		case "call":
			count := maxActionCallRepeat
			if step.call.area != nil {
				// Only the active recipient's bounded call tree is retained.
				// The separate spatial limit bounds the number of such trees.
				count = 1
			} else if len(step.program.Dependencies) == 0 {
				v, err := (&ExpressionFrame{}).Evaluate(step.program)
				if err != nil || v.typ != exprNumber || !v.num.IsInt() || !v.num.Num().IsInt64() || v.num.Sign() < 0 || v.num.Num().Int64() > maxActionCallRepeat {
					return callBudget{}, fmt.Errorf("steps.%d.count: expected integer 0..%d", i, maxActionCallRepeat)
				}
				count = int(v.num.Num().Int64())
			} else if root := step.program.root; root.op == "min" {
				// A literal ceiling bounds the compiled workload. The
				// executor still validates the actual count and its type.
				for _, arg := range root.args {
					if bound, ok := arg.literal.(int64); arg.op == "literal" && ok && bound >= 0 && bound < int64(count) {
						count = int(bound)
					}
				}
			} else if root.op == "if" {
				yes, yesOK := root.args[1].literal.(int64)
				no, noOK := root.args[2].literal.(int64)
				if yesOK && noOK && min(yes, no) >= 0 && max(yes, no) < int64(count) {
					count = int(max(yes, no))
				}
			}
			child := callBudget{access: targetGM}
			for _, candidate := range step.call.candidates {
				child.include(children[candidate.actionID])
				child.access = min(child.access, children[candidate.actionID].access)
			}
			if (step.call.target == "same" || child.access == targetGM) && !step.call.optional && len(step.program.Dependencies) == 0 && count > 0 {
				b.access = max(b.access, child.access)
			}
			b.calls += count * (1 + child.calls)
			b.ops += count * child.ops
			b.results += count * child.results
			if _, ok := plan.shareCall(step.id); ok {
				b.calls++
				b.ops += 1 + child.ops
				b.results += child.results
			}
			// A fixed impact is pure. Its locals and primary arguments are
			// released before the transition starts. A share retains its
			// arguments until the joint write.
			if step.call.commit == "one" {
				calc := s.actionPlans[step.call.candidates[0].actionID]
				if rule := calc.impactRule(); rule != nil && rule.transition != "" {
					n := len(calc.steps[1].locals)
					temp := n + len(calc.params)
					if rule.link != "" {
						temp += n
					}
					b.results -= min(temp, follow.results)
				}
			}
			if step.call.commit == "sum" {
				b.results++
			}
		}
		if i == 0 {
			b.calls += follow.calls
			b.ops += follow.ops
			b.results += len(plan.params) + follow.results
		}
		if b.calls > maxActionCalls || b.ops > maxCompoundOps || b.results > maxCompoundResults {
			return callBudget{}, fmt.Errorf("steps.%d (%s): reduce repetitions or fields: calls %d/%d, operations %d/%d, results %d/%d", i, step.id, b.calls, maxActionCalls, b.ops, maxCompoundOps, b.results, maxCompoundResults)
		}
	}
	return tails[0], nil
}
