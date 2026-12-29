package server

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/maptools"
	"planar/internal/rulesource"
	"planar/internal/sheet"
)

type InventoryItem struct {
	ID       string              `json:"id"`
	ObjectID string              `json:"objectId"` // canonical TOML path below object
	Equipped bool                `json:"equipped"`
	Fields   *defs.RulesetFields `json:"fields,omitempty"`
}

// An empty SourceID denotes an action supplied by the character directly.
type ActionSource struct {
	ActionID string `json:"actionId"`
	SourceID string `json:"sourceId,omitempty"`
}

type objectMechanics struct {
	actionUI         map[string]itemActionPresentation
	actions, effects []string
	resources        map[string]itemResourceField
	stackable        bool
}

// A count cannot distinguish individual fields, charges or magazines.
func (o objectMechanics) canStack(item InventoryItem) bool {
	return o.stackable && item.Fields == nil && len(o.resources) == 0
}

type rulesetMechanics struct {
	events       map[string]*defs.RulesetFields
	eventOptions []rulesetEventView
	generation   *generationPlan
	effects      map[string]*compiledEffect
	passages     map[string]*movementPassage
	spendRolls   map[string]bool
	objects      map[string]objectMechanics
	actionLeaves map[string][]string
}

func createCharacterInstance(session *Session, cmd Command, registry EffectiveRegistry) (CharacterInstance, error) {
	if id := cmd.CharacterDefinitionID; id != "" {
		if cmd.PresetID != "" {
			return CharacterInstance{}, fmt.Errorf("choose one character definition or preset")
		}
		if _, exists := session.CharacterInstances[id]; exists {
			return CharacterInstance{}, fmt.Errorf("character %q already exists; link the existing instance", id)
		}
		definition := session.Ruleset.Characters[id]
		if definition == nil {
			return CharacterInstance{}, fmt.Errorf("unknown character definition %q", id)
		}
		instance, err := decodeNestedCharacter(id, definition, registry)
		instance.Hotkeys = nil // authored defaults are looked up in the current ruleset
		if err == nil && instance.Appearance == nil {
			instance.Appearance = registry.presetAppearance(nil, newAppearanceSeed())
		}
		if err == nil {
			err = initializeInventoryResources(instance.Inventory, registry.Objects)
		}
		return instance, err
	}
	if cmd.PresetID != "" {
		preset, exists := registry.Presets[cmd.PresetID]
		if !exists {
			return CharacterInstance{}, fmt.Errorf("unknown preset %q", cmd.PresetID)
		}
		return registry.newCharacterInstance(nextCharacterID(session), &preset)
	}
	instance, err := registry.newCharacterInstance(nextCharacterID(session), nil)
	if err != nil {
		return CharacterInstance{}, err
	}
	if name := strings.TrimSpace(cmd.CharacterName); name != "" {
		instance.Name = name
	}
	return instance, nil
}

func (s *RulesetSnapshot) compileMechanics() error {
	m := &rulesetMechanics{
		events:       s.Events,
		effects:      s.compileEffects(),
		objects:      make(map[string]objectMechanics, len(s.Registry.Objects)),
		actionLeaves: map[string][]string{},
	}
	for _, id := range defs.SortedIDs(s.Events) {
		event, err := readRulesetEvent(id, s.Events[id])
		if err != nil {
			return err
		}
		m.eventOptions = append(m.eventOptions, event)
	}
	var executable []string
	for id, def := range s.Registry.Effects {
		if raw := def.Values()["movement_passage"]; raw != nil {
			rule, err := parseMovementPassage(raw)
			if err != nil {
				return fmt.Errorf("effect.%s: %w", id, err)
			}
			if m.passages == nil {
				m.passages = map[string]*movementPassage{}
			}
			m.passages[id] = rule
		}
		if raw := def.Values()["impact"]; raw != nil {
			if err := s.compileEffectImpact(m.effects[id], raw); err != nil {
				return fmt.Errorf("effect.%s.impact: %w", id, err)
			}
		}
	}
	for _, effect := range m.effects {
		if kind := effect.spend.kind; kind != "" {
			if m.spendRolls == nil {
				m.spendRolls = map[string]bool{}
			}
			m.spendRolls[kind] = true
		}
	}
	for _, id := range defs.SortedIDs(s.Registry.Actions) {
		if a := s.Registry.Actions[id]; a.V04 != nil && a.V04.Values()["call_only"] != true && rulesetExecutable(a.V04.Values()) {
			executable = append(executable, id)
		}
	}
	for id, a := range s.Registry.Actions {
		if a.V04 == nil {
			continue
		}
		if a.V04.Values()["call_only"] == true {
			continue
		}
		if rulesetExecutable(a.V04.Values()) {
			m.actionLeaves[id] = []string{id}
			continue
		}
		prefix := id + "."
		start := sort.SearchStrings(executable, prefix)
		end := start
		for end < len(executable) && strings.HasPrefix(executable[end], prefix) {
			end++
		}
		m.actionLeaves[id] = executable[start:end]
	}
	for id, definition := range s.Registry.Objects {
		f := definition.Values()
		grants := rulesetGrantIDs(f["actions"])
		presentation, err := parseItemActionPresentation(f["action_ui"], grants, m.actionLeaves)
		if err != nil {
			return fmt.Errorf("object.%s.action_ui: %w", id, err)
		}
		resources, _ := declaredItemResources(definition) // validated during compilation
		tags, _ := rulesource.Strings(f["tags"], "tags", false)
		stackable := f["consumable"] == true || f["throwable"] == true || slices.ContainsFunc(tags, func(tag string) bool {
			return tag == "item.consumable" || tag == "item.throwable" || strings.HasPrefix(tag, "item.throwable_")
		})
		for _, grant := range grants {
			if stackable {
				break
			}
			for _, action := range m.actionLeaves[grant] {
				eachItemConsequence(s.actionPlans[action], func(block actionConsequences, _ bool) {
					stackable = stackable || block.consume
				})
				if stackable {
					break
				}
			}
		}
		m.objects[id] = objectMechanics{actionUI: presentation, actions: grants, effects: rulesetGrantIDs(f["effects"]), resources: resources, stackable: stackable}
	}
	s.Registry.mechanics = m
	return nil
}

// References have already been validated by the TOML model.
func rulesetGrantIDs(raw any) []string {
	refs, _ := rulesource.Strings(raw, "grants", false)
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		parts, _ := rulesource.ParsePath(ref)
		ids = append(ids, rulesource.Path(parts[1:]))
	}
	return appendUnique(nil, ids...)
}

func validateCharacterGrants(instance CharacterInstance, registry EffectiveRegistry) error {
	// Preset inventory and effects are validated once by ValidateEffectiveRegistry.
	if len(instance.Inventory) > 2000 {
		return fmt.Errorf("inventory limit reached")
	}
	if err := validateTimedEffects(instance, registry); err != nil {
		return err
	}
	for _, id := range instance.EffectIDs {
		if registry.Effects[id] == nil || registry.Effects[id].Values()["kind"] == "periodic" {
			return fmt.Errorf("unknown character effect %q", id)
		}
	}
	seen := make(map[string]bool, len(instance.Inventory))
	for _, item := range instance.Inventory {
		if err := defs.ValidateID(item.ID); err != nil {
			return fmt.Errorf("inventory id %q: %w", item.ID, err)
		}
		if seen[item.ID] {
			return fmt.Errorf("duplicate inventory id %q", item.ID)
		}
		seen[item.ID] = true
		if registry.Objects[item.ObjectID] == nil {
			return fmt.Errorf("inventory %q references unknown object %q", item.ID, item.ObjectID)
		}
	}
	return nil
}

func (r EffectiveRegistry) characterGrants(instance CharacterInstance, directActions []string, effectsOnly bool) ([]ActionSource, *ActiveEffects, error) {
	if r.mechanics == nil {
		return nil, nil, validateCharacterGrants(instance, r)
	}
	instance = effectiveCharacterConfig(instance, r)
	var actions []ActionSource
	seen := map[ActionSource]bool{}
	addActions := func(ids []string, source string) {
		for _, id := range ids {
			for _, leaf := range r.mechanics.actionLeaves[id] {
				option := ActionSource{ActionID: leaf, SourceID: source}
				if !seen[option] {
					seen[option] = true
					actions = append(actions, option)
				}
			}
		}
	}
	if !effectsOnly {
		addActions(directActions, "")
		if instance.Generation != nil {
			for _, src := range instance.Generation.Sources {
				addActions(src.Actions, "")
			}
		}
	}
	grants := make([]EffectGrant, 0, len(instance.EffectIDs))
	grants = instance.Generation.appendEffects(grants)
	for _, id := range instance.EffectIDs {
		grants = append(grants, EffectGrant{id, instance.ID, false})
	}
	for _, item := range instance.Inventory {
		if !item.Equipped {
			continue
		}
		object, ok := r.mechanics.objects[item.ObjectID]
		if !ok {
			return nil, nil, fmt.Errorf("inventory %q references unknown object %q", item.ID, item.ObjectID)
		}
		if !effectsOnly {
			addActions(object.actions, item.ID)
		}
		for _, id := range object.effects {
			grants = append(grants, EffectGrant{id, item.ID, true})
		}
	}
	var timedItems map[string]string
	for _, effect := range instance.TimedEffects {
		if def := r.mechanics.effects[effect.EffectID]; !effect.dormant && def != nil && def.periodic == nil {
			provider := "timed:" + effect.ID
			grants = append(grants, EffectGrant{effect.EffectID, provider, false})
			if def.sourceScope && effect.Source.CharacterID == instance.ID && effect.Source.ItemID != "" {
				if timedItems == nil {
					timedItems = map[string]string{}
				}
				timedItems[provider] = effect.Source.ItemID
			}
		}
	}
	effects, err := indexActiveEffects(r.mechanics, grants, timedItems)
	return actions, effects, err
}

func (r EffectiveRegistry) itemBindings(item InventoryItem) map[string]any {
	defaults := r.Objects[item.ObjectID].Values()
	fields := maps.Clone(defaults)
	if item.Fields != nil {
		maps.Copy(fields, item.Fields.Values())
		if r.mechanics != nil {
			mergeItemResourceTables(fields, defaults, item.Fields.Values(), r.mechanics.objects[item.ObjectID].resources)
		}
	}
	delete(fields, "action_ui")
	delete(fields, "resource_fields")
	delete(fields, "tags")
	delete(fields, "primary_tag")
	fields["id"] = item.ID
	fields["object"] = "object." + item.ObjectID
	fields["equipped"] = item.Equipped
	return fields
}

// The action executor can use this after checking access to the actor. Source
// selection always uses current server-owned inventory and grants.
func (s RulesetSnapshot) characterActionFrame(instance CharacterInstance, registry EffectiveRegistry, choice ActionSource, target map[string]any, rng dice.DiceRNG) (*ExpressionFrame, error) {
	state, err := characterStatsForRegistry(instance, registry)
	if err != nil {
		return nil, err
	}
	bindings, _, err := characterActionBindings(instance, state, registry, choice)
	if err != nil {
		return nil, err
	}
	if target != nil {
		bindings["target"] = target
	}
	return s.actionFrameWithEffects(choice.ActionID, bindings, rng, state.activeEffects), nil
}

func characterInstanceBindings(instance CharacterInstance) map[string]any {
	fields := map[string]any{}
	if instance.V04 != nil {
		maps.Copy(fields, instance.V04.Values())
	}
	fields["tags"] = instance.Generation.bindings()
	fields["id"], fields["name"] = instance.ID, instance.Name
	if instance.Appearance != nil {
		fields["appearance"] = appearanceBindings(instance.Appearance)
	}
	return fields
}

func characterActionBindings(instance CharacterInstance, state EffectiveCharacter, registry EffectiveRegistry, choice ActionSource) (map[string]any, *InventoryItem, error) {
	return bindCharacterActionSource(instance, state, registry, choice, false)
}

func bindCharacterActionSource(instance CharacterInstance, state EffectiveCharacter, registry EffectiveRegistry, choice ActionSource, internal bool) (map[string]any, *InventoryItem, error) {
	if !internal && !slices.Contains(state.ActionSources, choice) {
		return nil, nil, fmt.Errorf("character %q cannot use action %q from source %q", instance.ID, choice.ActionID, choice.SourceID)
	}
	instance = effectiveCharacterConfig(instance, registry)
	// Each call needs fresh bindings, even when it reuses a prepared character.
	bindings := make(map[string]any, len(state.StatValues)+2)
	bindings["actor"] = characterInstanceBindings(instance)
	var source *InventoryItem
	if choice.SourceID != "" {
		for _, item := range instance.Inventory {
			if item.ID == choice.SourceID && item.Equipped {
				bindings["source"] = registry.itemBindings(item)
				source = &item
				break
			}
		}
		if source == nil {
			return nil, nil, fmt.Errorf("action source is unavailable")
		}
	}
	maps.Copy(bindings, state.StatValues)
	return bindings, source, nil
}

type rulesetSheetPlan struct {
	layout     *sheet.Layout
	entries    map[string]sheet.Entry
	conditions map[string]*Expression
}

func (s *RulesetSnapshot) compileSheetPlan(c *expressionCompiler) error {
	layout, err := sheet.DecodeLayout(s.SheetSource)
	if err != nil {
		return fmt.Errorf("sheet: %w", err)
	}
	plan := &rulesetSheetPlan{layout: layout, entries: map[string]sheet.Entry{}, conditions: map[string]*Expression{}}
	for _, kind := range []string{"stat", "action"} {
		definitions := s.v04Document(nil)[kind]
		// Validate explicit metadata even on groups; inheritance is field-by-field.
		explicit := map[string]map[string]any{}
		for _, id := range defs.SortedIDs(definitions) {
			if raw, ok := definitions[id].Values()["ui"]; ok {
				table, ok := raw.(map[string]any)
				if !ok {
					return fmt.Errorf("%s.%s.ui must be a table", kind, id)
				}
				if _, err := sheet.DecodeEntry(table, layout, false); err != nil {
					return fmt.Errorf("%s.%s.ui: %w", kind, id, err)
				}
				explicit[id] = table
			}
		}
		if len(explicit) == 0 {
			continue
		}
		for _, id := range defs.SortedIDs(definitions) {
			fields := map[string]any{}
			if kind == "action" {
				parts, err := rulesource.ParsePath(id)
				if err != nil {
					return err
				}
				for i := 1; i < len(parts); i++ {
					maps.Copy(fields, explicit[rulesource.Path(parts[:i])])
				}
			}
			maps.Copy(fields, explicit[id])
			if len(fields) == 0 {
				continue
			}
			entry, err := sheet.DecodeEntry(fields, layout, true)
			if err != nil {
				return fmt.Errorf("%s.%s.ui: %w", kind, id, err)
			}
			if len(entry.Preview) > 0 {
				if kind != "action" {
					return fmt.Errorf("%s.%s.ui.preview requires an action", kind, id)
				}
				if rulesetExecutable(definitions[id].Values()) {
					for _, ref := range entry.Preview {
						if c.programs["action."+id+"."+ref] == nil {
							return fmt.Errorf("action.%s.ui.preview: unknown expression %s", id, ref)
						}
					}
				}
			}
			key := kind + ":" + id
			plan.entries[key] = entry
			if entry.Visibility == "conditional" {
				// Use the existing expression language, but restrict reads to character
				// stat addresses and prohibit random numbers or action/target context.
				root, err := parseExpression(entry.VisibleWhen)
				if err != nil {
					return fmt.Errorf("%s.%s.ui.visible_when: %w", kind, id, err)
				}
				program, err := checkExpression(root, func(parts []string) (exprType, error) {
					if len(parts) < 2 || parts[0] != "stat" {
						return "", fmt.Errorf("only stat addresses are allowed")
					}
					return c.addressType(rulesource.Path(parts))
				}, false)
				if err != nil {
					return fmt.Errorf("%s.%s.ui.visible_when: %w", kind, id, err)
				}
				if program.Type != exprBool {
					return fmt.Errorf("%s.%s.ui.visible_when must return boolean", kind, id)
				}
				plan.conditions[key] = program
			}
		}
	}
	if layout != nil || len(plan.entries) > 0 {
		s.sheetPlan = plan
	}
	return nil
}

func (s RulesetSnapshot) sheetForCharacter(stats map[string]defs.StatDefinition, actions map[string]ActionDefinition) (*sheet.Layout, map[string]sheet.Entry) {
	if s.sheetPlan == nil {
		return nil, nil
	}
	entries := map[string]sheet.Entry{}
	for id := range stats {
		key := "stat:" + id
		if entry, ok := s.sheetPlan.entries[key]; ok {
			entries[key] = entry
		}
	}
	for id := range actions {
		key := "action:" + id
		if entry, ok := s.sheetPlan.entries[key]; ok {
			entries[key] = entry
		}
	}
	return s.sheetPlan.layout, entries
}

func (plan *rulesetSheetPlan) visible(key string, effective EffectiveCharacter) bool {
	program := plan.conditions[key]
	if program == nil {
		return true
	}
	frame := ExpressionFrame{Bindings: effective.StatValues}
	value, err := frame.Evaluate(program)
	// Runtime arithmetic errors hide presentation only, never reject mechanics.
	return err == nil && value.typ == exprBool && value.flag
}

func (s RulesetSnapshot) sheetVisibility(entries map[string]sheet.Entry, effective EffectiveCharacter) map[string]bool {
	if s.sheetPlan == nil || len(s.sheetPlan.conditions) == 0 {
		return nil
	}
	var result map[string]bool
	for key, entry := range entries {
		if entry.Visibility != "conditional" {
			continue
		}
		if result == nil {
			result = map[string]bool{}
		}
		result[key] = s.sheetPlan.visible(key, effective)
	}
	return result
}

// Compiled addresses are shared by projections of the same ruleset.
type statPlan struct {
	usesActorTags            bool
	steps                    []statStep
	constants                map[string]any
	types                    map[string]defs.StatType
	byAddress                map[string]statStep
	outputs, resourceOutputs []string
	tokenStates              []maptools.TokenStateRule // immutable, validated at ruleset compilation
}

type statStep struct {
	id, owner, field string
	formula          *Expression
}

func (p *statPlan) index(stats map[string]defs.StatDefinition) {
	p.byAddress = make(map[string]statStep)
	for _, step := range p.steps {
		address := step.owner + "." + step.field
		if step.field == "default" {
			address = step.owner
			p.byAddress[address+".base"] = step
			if stats[step.id].IsResource() {
				current := address + ".current"
				p.byAddress[current] = step
				p.outputs = append(p.outputs, current)
				p.resourceOutputs = append(p.resourceOutputs, address, current)
			}
		}
		p.byAddress[address] = step
		p.outputs = append(p.outputs, address)
	}
	p.outputs = append(p.outputs, defs.SortedIDs(p.constants)...)
	p.steps = nil
}

func EffectiveCharacterState(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry) (EffectiveCharacter, error) {
	return projectCharacterStats(instance, preset, registry, nil, nil, false)
}

// actorFields carries custom instance data supplied by the caller.
func (effects *ActiveEffects) CharacterState(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry, actorFields map[string]any) (EffectiveCharacter, error) {
	return projectCharacterStats(instance, preset, registry, effects, actorFields, false)
}

type statPass struct {
	instance       CharacterInstance
	registry       EffectiveRegistry
	state          EffectiveCharacter
	effects        *ActiveEffects
	values         map[string]any
	visiting       map[string]bool
	frame          ExpressionFrame
	trace          map[string]*statCalculationTrace
	traceAddresses map[string]bool
	overrides      map[string]map[string]int64
}

func projectCharacterStats(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry, effects *ActiveEffects, actorFields map[string]any, resourcesOnly bool) (EffectiveCharacter, error) {
	return projectCharacterStatsWithTrace(instance, preset, registry, effects, actorFields, resourcesOnly, nil)
}

func projectCharacterStatsWithTrace(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry, effects *ActiveEffects, actorFields map[string]any, resourcesOnly bool, trace map[string]*statCalculationTrace) (EffectiveCharacter, error) {
	return projectCharacterStatsWithSelectedTrace(instance, preset, registry, effects, actorFields, resourcesOnly, trace, nil)
}

func projectCharacterStatsWithSelectedTrace(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry, effects *ActiveEffects, actorFields map[string]any, resourcesOnly bool, trace map[string]*statCalculationTrace, addresses map[string]bool, extraOutputs ...string) (EffectiveCharacter, error) {
	return projectCharacterStatsInternal(instance, preset, registry, effects, actorFields, resourcesOnly, trace, addresses, nil, extraOutputs...)
}

func projectSpatialCharacterStats(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry, grants []EffectGrant, trace map[string]*statCalculationTrace) (EffectiveCharacter, error) {
	return projectCharacterStatsInternal(instance, preset, registry, nil, nil, false, trace, nil, grants)
}

func projectCharacterStatsInternal(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry, effects *ActiveEffects, actorFields map[string]any, resourcesOnly bool, trace map[string]*statCalculationTrace, addresses map[string]bool, grants []EffectGrant, extraOutputs ...string) (EffectiveCharacter, error) {
	state := characterSourceState(instance, preset, registry)
	instance = effectiveCharacterConfig(instance, registry)
	if registry.mechanics != nil {
		actions, active, err := registry.characterGrants(instance, state.ActionIDs, resourcesOnly)
		if err != nil {
			return EffectiveCharacter{}, err
		}
		state.ActionSources = actions
		if effects == nil {
			effects = active
		}
		if len(grants) != 0 {
			effects, err = mergeSpatialEffects(registry.mechanics, effects, grants)
			if err != nil {
				return EffectiveCharacter{}, err
			}
		}
		state.activeEffects = effects
	}
	if actorFields == nil && registry.statPlan != nil && registry.statPlan.usesActorTags {
		actorFields = characterInstanceBindings(instance)
	}
	if actorFields == nil && instance.V04 != nil {
		actorFields = instance.V04.Values()
	}
	plan := registry.statPlan
	if plan == nil {
		return state, nil
	}
	outputs := plan.outputs
	// A full pass also reads the base of every default stat.
	capacity := len(plan.byAddress) + len(plan.constants)
	if resourcesOnly {
		outputs = plan.resourceOutputs
		capacity = len(outputs)
	}
	pass := statPass{instance: instance, registry: registry, state: state, effects: effects, values: make(map[string]any, capacity), visiting: map[string]bool{}, trace: trace, traceAddresses: addresses, overrides: itemEffectOverrides(instance)}
	pass.frame = ExpressionFrame{Bindings: map[string]any{"actor": actorFields, "actor.id": instance.ID, "actor.name": instance.Name}, readStat: pass.read}
	for _, address := range outputs {
		if _, err := pass.read(address); err != nil {
			return EffectiveCharacter{}, err
		}
	}
	for _, address := range extraOutputs {
		if _, err := pass.read(address); err != nil {
			return EffectiveCharacter{}, err
		}
	}
	pass.state.StatValues = pass.values
	return pass.state, nil
}

// Effect conditions can introduce dependencies in either direction relative to
// declaration order. Resolve actual reads, once per projection.
func (p *statPass) read(address string) (any, error) {
	if raw, ok := p.values[address]; ok {
		return raw, nil
	}
	if p.visiting[address] {
		return nil, fmt.Errorf("cyclic stat/effect dependency at %s", address)
	}
	// Effects can connect independently compiled graphs into a very deep chain.
	if len(p.visiting) >= defs.MaxExpressionSteps {
		return nil, fmt.Errorf("stat/effect dependency depth exceeded at %s", address)
	}
	p.visiting[address] = true
	defer delete(p.visiting, address)
	raw, err := p.compute(address)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", address, err)
	}
	p.values[address] = raw
	return raw, nil
}

func (p *statPass) compute(address string) (any, error) {
	plan := p.registry.statPlan
	step, ok := plan.byAddress[address]
	if !ok {
		raw, found := plan.constants[address]
		if !found {
			return nil, fmt.Errorf("unknown stat address")
		}
		override, present := p.instance.StatFieldOverrides[address]
		if !present && p.instance.Materialized == nil {
			override, present = p.registry.Presets[p.instance.PresetID].StatFieldOverrides[address]
		}
		if present {
			if _, integer := raw.(int64); integer {
				raw = override
			}
		}
		return p.modify(address, raw, false)
	}
	def := p.registry.Stats[step.id]
	typ := def.Type
	if typ == "" {
		typ = plan.types[step.id]
	}
	if step.field != "default" {
		raw, err := p.formula(step)
		if err != nil {
			return nil, err
		}
		return p.modify(address, raw, false)
	}
	if address == step.owner+".base" {
		if step.formula != nil {
			raw, err := p.formula(step)
			if err != nil {
				return nil, err
			}
			value, err := tomlStatValue(raw, typ)
			if err != nil {
				return nil, fmt.Errorf("%s.default: %w", step.owner, err)
			}
			return value.Interface(), nil
		}
		if def.IsResource() {
			if source, ok := p.state.Resources[step.id]; ok {
				return source.Initial.Interface(), nil
			}
		} else if source, ok := p.state.Stats[step.id]; ok {
			return source.Interface(), nil
		}
		return def.Default.Interface(), nil
	}
	base, err := p.read(step.owner + ".base")
	if err != nil {
		return nil, err
	}
	if address == step.owner+".current" {
		current, ok := p.instance.ResourceCurrent[step.id]
		if !ok {
			current, err = tomlStatValue(base, typ)
		}
		if err != nil || current.Type() != typ {
			return nil, fmt.Errorf("current requires %s", typ)
		}
		resource := p.state.Resources[step.id]
		if p.instance.Generation != nil {
			current, err = tomlStatValue(p.instance.Generation.limit(step.id, current.Interface()), typ)
			if err != nil {
				return nil, err
			}
		}
		resource.Current = current
		p.state.Resources[step.id] = resource
		return current.Interface(), nil
	}
	raw, err := p.modify(address, base, typ != defs.StatTypeNumber)
	if err != nil {
		return nil, err
	}
	raw = p.instance.Generation.limit(step.id, raw)
	if trace := p.trace[address]; trace != nil {
		trace.Result = raw
	}
	value, err := tomlStatValue(raw, typ)
	if err != nil {
		return nil, err
	}
	if def.IsResource() {
		resource := p.state.Resources[step.id]
		resource.Initial = value
		p.state.Resources[step.id] = resource
	} else {
		p.state.Stats[step.id] = value
	}
	return value.Interface(), nil
}

func (p *statPass) formula(step statStep) (any, error) {
	frame := ExpressionFrame{Bindings: p.frame.Bindings, readStat: p.read, valueAddress: step.owner}
	v, err := frame.evaluateOnce(step.formula)
	if err != nil {
		return nil, fmt.Errorf("%s.%s: %w", step.owner, step.field, err)
	}
	return v.scalar(), nil
}

func (p *statPass) modify(address string, raw any, integerDestination bool) (any, error) {
	entries := p.effects.forTarget(address)
	var record *statCalculationTrace
	if p.trace != nil && (p.traceAddresses == nil || p.traceAddresses[address]) {
		record = &statCalculationTrace{Initial: raw}
		p.trace[address] = record
	}
	if len(entries) == 0 {
		if record != nil {
			record.Result = raw
		}
		return raw, nil
	}
	v, err := exprScalar(raw)
	if err != nil {
		return nil, err
	}
	ctx := effectContext{overrides: p.overrides}
	if record != nil {
		ctx.skip = func(effect *activeDefinition, reason string) {
			if len(record.Skipped) < 16 {
				record.Skipped = append(record.Skipped, statEffectSkip{EffectID: effect.id, Reason: reason})
			}
		}
		ctx.trace = func(effect *activeDefinition, grant EffectGrant, before, after exprValue) {
			entry := statEffectTrace{EffectID: effect.id, SourceID: grant.SourceID, Item: grant.Item, Before: before.scalar(), After: after.scalar(), Formula: effect.formulaSource}
			if grant.Item && effect.additiveEditable && before.typ == exprNumber && after.typ == exprNumber {
				entry.Editable = true
				entry.Value = effect.additiveValue
				if override, ok := p.overrides[grant.SourceID][effect.id]; ok {
					entry.Value = override
				}
				if entry.Value >= 0 {
					entry.Formula = fmt.Sprintf("target + %d", entry.Value)
				} else {
					entry.Formula = fmt.Sprintf("target - %d", -entry.Value)
				}
			}
			record.Effects = append(record.Effects, entry)
		}
	}
	v, err = applyEffects(entries, v, &p.frame, ctx, integerDestination)
	if err != nil {
		return nil, err
	}
	if record != nil {
		record.Result = v.scalar()
	}
	return v.scalar(), nil
}

func (v exprValue) scalar() any {
	switch v.typ {
	case exprBool:
		return v.flag
	case exprText:
		return v.text
	default:
		if v.num.IsInt() {
			return v.num.Num().Int64()
		}
		return v.num // keep the exact fraction for dependent formulas
	}
}

// TOML permits non-finite custom metadata. Keep it outside numeric expression
// evaluation and present its spelling to JSON clients.
type statMetadataFloat float64

func (v statMetadataFloat) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Quote(strconv.FormatFloat(float64(v), 'g', -1, 64))), nil
}

func statFieldLiteral(v any) any {
	if n, ok := v.(float64); ok && (math.IsNaN(n) || math.IsInf(n, 0)) {
		return statMetadataFloat(n)
	}
	return v
}

func characterStatsForRegistry(instance CharacterInstance, registry EffectiveRegistry) (EffectiveCharacter, error) {
	preset := registry.Presets[instance.PresetID]
	return EffectiveCharacterState(instance, &preset, registry)
}

func resourceState(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry) (EffectiveCharacter, error) {
	return projectCharacterStats(instance, preset, registry, nil, nil, true)
}

// Older saves may omit current when a resource is full. Carry that value
// across a write which changes its maximum, including an indirect dependency.
// Reads never materialize either current or computed fields.
func preserveResourceCurrents(before CharacterInstance, old EffectiveRegistry, after CharacterInstance, next EffectiveRegistry, resetID string) (CharacterInstance, bool, error) {
	if next.statPlan == nil {
		return after, false, nil
	}
	var inherited []string
	for id, def := range next.Stats {
		if before.ID != "" && def.V04 != nil && def.IsResource() && old.Stats[id].IsResource() && id != resetID {
			if _, explicit := after.ResourceCurrent[id]; !explicit {
				// A changed preset default is inherited only while the resource has no
				// individual current value. Ordinary equipment/stat writes still preserve it.
				if before.Materialized == nil && after.Materialized == nil && before.PresetID != "" && before.PresetID == after.PresetID {
					if oldPreset, ok := old.Presets[before.PresetID]; ok {
						if newPreset, ok := next.Presets[after.PresetID]; ok {
							a, hasA := oldPreset.Stats[id]
							b, hasB := newPreset.Stats[id]
							if hasA != hasB || a != b {
								continue
							}
						}
					}
				}
				inherited = append(inherited, id)
			}
		}
	}
	original := after
	if len(inherited) != 0 {
		preset := old.Presets[before.PresetID]
		previous, err := resourceState(before, &preset, old)
		if err != nil {
			return original, false, err
		}
		after.ResourceCurrent = defs.CloneStatValues(after.ResourceCurrent)
		for _, id := range inherited {
			if resource, ok := previous.Resources[id]; ok {
				after.ResourceCurrent[id] = resource.Current
			}
		}
	}
	state, err := characterStatsForRegistry(after, next)
	if err != nil {
		return original, false, err
	}
	for _, id := range inherited {
		if after.ResourceCurrent[id] == state.Resources[id].Initial {
			delete(after.ResourceCurrent, id)
		}
	}
	if len(after.ResourceCurrent) == len(original.ResourceCurrent) {
		return original, false, nil
	}
	return after, true, nil
}
