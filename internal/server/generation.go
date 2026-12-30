package server

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"

	"planar/internal/appearance"
	defs "planar/internal/definition"
)

// GenerationOverrides replaces each specified distribution in full. An
// omitted key inherits, null clears it. Include and Exclude use trait IDs.
type GenerationOverrides struct {
	Tags    map[string]any     `json:"tags,omitempty"`
	Include []string           `json:"include,omitempty"`
	Exclude []string           `json:"exclude,omitempty"`
	Chance  map[string]float64 `json:"chance,omitempty"`
}

// Immutable once published. Sources are active grants, Rewards is the
// per-instance ledger, independent of the lifetime of those sources.
type GenerationRecord struct {
	Seed    string              `json:"seed"`
	Tags    map[string]string   `json:"tags,omitempty"`
	Sources []GenerationSource  `json:"sources,omitempty"`
	Rewards map[string][]string `json:"rewards,omitempty"`
	Warning string              `json:"warning,omitempty"`
}
type GenerationSource struct {
	Key         string           `json:"key"`
	Trait       string           `json:"trait,omitempty"`
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Required    bool             `json:"required,omitempty"`
	Origin      string           `json:"origin,omitempty"`
	Actions     []string         `json:"actions,omitempty"`
	Effects     []string         `json:"effects,omitempty"`
	Caps        map[string]int64 `json:"caps,omitempty"`
}

func (g *GenerationRecord) tag(key string) string {
	if g == nil {
		return ""
	}
	return g.Tags[key]
}
func (g *GenerationRecord) bindings() map[string]any {
	result := make(map[string]any, len(gameTags))
	for _, k := range gameTags {
		result[k] = g.tag(k)
	}
	return result
}
func (g *GenerationRecord) limit(id string, raw any) any {
	if g == nil {
		return raw
	}
	for _, source := range g.Sources {
		if cap, ok := source.Caps[id]; ok {
			switch n := raw.(type) {
			case int64:
				raw = min(n, cap)
			case float64:
				raw = min(n, float64(cap))
			case *big.Rat:
				if n.Cmp(big.NewRat(cap, 1)) > 0 {
					raw = cap
				}
			}
		}
	}
	return raw
}
func (g *GenerationRecord) appendEffects(grants []EffectGrant) []EffectGrant {
	if g != nil {
		for _, src := range g.Sources {
			for _, eid := range src.Effects {
				grants = append(grants, EffectGrant{eid, src.Key, false})
			}
		}
	}
	return grants
}
func (g *GenerationRecord) validate(r EffectiveRegistry) error {
	if g == nil {
		return nil
	}
	if g.Seed == "" || len(g.Seed) > 160 || len(g.Sources) > 2048 || len(g.Rewards) > 4096 {
		return fmt.Errorf("invalid generation record")
	}
	for key, v := range g.Tags {
		if !isGameTag(key) || defs.ValidateID(v) != nil {
			return fmt.Errorf("invalid game tag %s", key)
		}
	}
	seen := map[string]bool{}
	for _, src := range g.Sources {
		if src.Key == "" || seen[src.Key] || src.Trait != "" && src.Key != "trait:"+src.Trait {
			return fmt.Errorf("invalid generation source %q", src.Key)
		}
		seen[src.Key] = true
		for _, id := range src.Actions {
			if _, ok := r.Actions[id]; !ok {
				return fmt.Errorf("%s: unknown action %q", src.Key, id)
			}
		}
		for _, id := range src.Effects {
			if r.Effects[id] == nil || r.Effects[id].Values()["kind"] == "periodic" {
				return fmt.Errorf("%s: invalid effect %q", src.Key, id)
			}
		}
		for id, cap := range src.Caps {
			typ := r.Stats[id].Type
			if typ != defs.StatTypeNumber && typ != defs.StatTypeInteger || cap < 0 || cap > defs.MaxSafeInteger {
				return fmt.Errorf("invalid cap %q", id)
			}
		}
	}
	return nil
}

type generationRNG struct{ *rand.Rand }

func channelRNG(seed, channel string) generationRNG {
	h := sha256.Sum256([]byte(seed + "\x00" + channel))
	return generationRNG{rand.New(rand.NewPCG(binary.BigEndian.Uint64(h[:8]), binary.BigEndian.Uint64(h[8:16])))}
}
func (r generationRNG) Intn(n int) (int, error) { return r.IntN(n), nil }
func (a genAmount) roll(rng generationRNG, bindings map[string]any) (int64, error) {
	if a.expr == nil {
		return a.low + rng.Int64N(a.high-a.low+1), nil
	}
	frame := ExpressionFrame{Bindings: bindings, RNG: rng}
	v, err := frame.Evaluate(a.expr)
	if err != nil {
		return 0, err
	}
	if !v.num.IsInt() || !v.num.Num().IsInt64() {
		return 0, fmt.Errorf("generation requires an integer result")
	}
	n := v.num.Num().Int64()
	if n < -defs.MaxSafeInteger || n > defs.MaxSafeInteger {
		return 0, fmt.Errorf("generation value outside numeric limits")
	}
	return n, nil
}

func (r EffectiveRegistry) generationPlan() *generationPlan {
	if r.mechanics == nil {
		return nil
	}
	return r.mechanics.generation
}

// GenerateCharacter is side-effect free. The caller allocates the instance
// identity and seed, and decides whether to persist the returned preview.
func (r EffectiveRegistry) GenerateCharacter(instanceID, presetID string, overrides GenerationOverrides, seed string) (CharacterInstance, error) {
	p, ok := r.Presets[presetID]
	if !ok {
		return CharacterInstance{}, fmt.Errorf("unknown preset %q", presetID)
	}
	return r.generateCharacter(instanceID, &p, overrides, seed)
}

func (r EffectiveRegistry) generateCharacter(instanceID string, p *CharacterPresetDefinition, o GenerationOverrides, seed string) (CharacterInstance, error) {
	c := characterBase(instanceID, p)
	if seed == "" || len(seed) > 160 {
		return c, fmt.Errorf("invalid generation seed")
	}
	plan := r.generationPlan()
	var t generationTemplate
	var configured bool
	if plan != nil {
		t, configured = plan.presets[c.PresetID]
	}
	if !configured && len(o.Tags)+len(o.Include)+len(o.Exclude)+len(o.Chance) == 0 {
		c.Appearance = r.presetAppearance(p, seed)
		return c, nil
	}
	if p == nil || plan == nil {
		return c, fmt.Errorf("generation requires a v0.4 preset")
	}
	domains, err := t.overrideTags(o, plan)
	if err != nil {
		return c, err
	}
	catalog, err := activeAppearance(r.appearance)
	if err != nil {
		return c, err
	}
	catalog = catalog.WithOptionalWardrobe()
	var raw any
	if p.Source != nil {
		raw = p.Source.Values()["appearance"]
	}
	if err = t.checkExclusions(catalog, raw, domains, plan, o); err != nil {
		return c, err
	}
	record := &GenerationRecord{Seed: seed}
	record.Tags, c.Appearance, record.Warning, err = catalog.ResolveGameTags(raw, domains, plan.domains, seed, o.Tags["profession"] != nil)
	if err != nil {
		return c, err
	}
	return r.rollGenerated(c, p, t, plan, o, record)
}

func (t generationTemplate) overrideTags(o GenerationOverrides, plan *generationPlan) (appearance.GameDomains, error) {
	domains := maps.Clone(t.tags)
	if domains == nil {
		domains = appearance.GameDomains{}
	}
	for _, key := range defs.SortedIDs(o.Tags) {
		raw := o.Tags[key]
		if !isGameTag(key) {
			return nil, fmt.Errorf("unknown tag %q", key)
		}
		if raw == nil {
			delete(domains, key)
			continue
		}
		replacement, err := parseGameTags(map[string]any{key: raw})
		if err != nil {
			return nil, err
		}
		domains[key] = replacement[key]
	}
	for _, ids := range [][]string{o.Include, o.Exclude} {
		for i, key := range ids {
			if _, ok := plan.traits[key]; !ok || slices.Contains(ids[:i], key) {
				return nil, fmt.Errorf("неизвестная или повторная черта %q", key)
			}
		}
	}
	for _, key := range o.Include {
		if slices.Contains(o.Exclude, key) {
			return nil, fmt.Errorf("обязательная черта %s исключена", key)
		}
	}
	for key, chance := range o.Chance {
		if _, ok := plan.traits[key]; !ok || !(chance >= 0 && chance <= 1) || slices.Contains(o.Include, key) || slices.Contains(o.Exclude, key) {
			return nil, fmt.Errorf("проверьте вероятность и повторы черты %q", key)
		}
	}
	return domains, nil
}

func (r EffectiveRegistry) rollGenerated(c CharacterInstance, p *CharacterPresetDefinition, t generationTemplate, plan *generationPlan, o GenerationOverrides, record *GenerationRecord) (CharacterInstance, error) {
	seed := record.Seed
	c = MaterializeCharacter(effectiveCharacterConfig(c, r), p, r)
	c.InheritInventory, c.InheritEffects, c.InheritFields = false, false, false
	c.Generation = record
	for _, roll := range t.rolls {
		n, err := roll.amount.roll(channelRNG(seed, fmt.Sprintf("base:%t:%s", roll.current, roll.stat)), nil)
		if err != nil {
			return c, fmt.Errorf("%s: %w", roll.stat, err)
		}
		def := r.Stats[roll.stat]
		v, err := tomlStatValue(n, def.Type)
		if err != nil {
			return c, err
		}
		switch {
		case roll.current:
			if c.ResourceCurrent == nil {
				c.ResourceCurrent = map[string]defs.StatValue{}
			}
			c.ResourceCurrent[roll.stat] = v
		case def.IsResource():
			c.Materialized.ResourceInitial[roll.stat] = v
		default:
			c.Materialized.Stats[roll.stat] = v
		}
	}
	t.rule.source.Key = "preset:" + p.ID
	t.rule.source.Name = p.Name
	rules := []generationRule{t.rule}
	for _, rule := range plan.rules {
		matched := true
		for key, value := range rule.when {
			if record.Tags[key] != value {
				matched = false
				break
			}
		}
		if matched {
			rules = append(rules, rule)
		}
	}
	selected := map[string]bool{}
	addTrait := func(key, origin string) error {
		if slices.Contains(o.Exclude, key) {
			return fmt.Errorf("обязательная черта «%s» (%s) исключена", key, origin)
		}
		if selected[key] {
			return nil
		}
		selected[key] = true
		return r.grantGeneration(&c, plan.traits[key], origin)
	}
	var pools []traitPool
	for _, rule := range rules {
		if err := r.grantGeneration(&c, rule, ""); err != nil {
			return c, err
		}
		for _, key := range rule.traits {
			if err := addTrait(key, rule.source.Name); err != nil {
				return c, err
			}
		}
		pools = append(pools, rule.pools...)
	}
	for i := range record.Sources {
		if record.Sources[i].Trait != "" {
			record.Sources[i].Required = true
		}
	}
	for _, key := range o.Include {
		if err := addTrait(key, "Уточнение"); err != nil {
			return c, err
		}
	}
	required := maps.Clone(selected)
	// A brush probability replaces optional draws for that trait. Required
	// grants above always win, and a failed roll cannot retry in a pool.
	excluded := o.Exclude
	if len(o.Chance) != 0 {
		keys := defs.SortedIDs(o.Chance)
		excluded = append(slices.Clone(o.Exclude), keys...)
		for _, key := range keys {
			if channelRNG(seed, "brush:chance:"+key).Float64() < o.Chance[key] {
				if err := addTrait(key, "Кисть"); err != nil {
					return c, err
				}
			}
		}
	}
	for _, rule := range rules {
		for _, key := range defs.SortedIDs(rule.chance) {
			if !slices.Contains(excluded, key) && channelRNG(seed, "chance:"+rule.source.Key+":"+key).Float64() < rule.chance[key] {
				if err := addTrait(key, rule.source.Name); err != nil {
					return c, err
				}
			}
		}
	}
	if len(pools) > 0 {
		// Stat dependencies see only the pre-pool snapshot. Later bonuses
		// cannot cause a second draw. Trait reads see earlier pools.
		bindings := map[string]any{}
		var stats map[string]any
		for _, pool := range pools {
			for _, dep := range pool.inputs {
				switch {
				case strings.HasPrefix(dep, "stat."):
					if stats == nil {
						state, err := characterStatsForRegistry(c, r)
						if err != nil {
							return c, err
						}
						stats = state.StatValues
					}
					bindings[dep] = stats[dep]
				case strings.HasPrefix(dep, "trait."):
					bindings[dep] = selected[strings.TrimPrefix(dep, "trait.")]
				case strings.HasPrefix(dep, "tags."):
					bindings[dep] = record.tag(strings.TrimPrefix(dep, "tags."))
				}
			}
		}
		slices.SortFunc(pools, func(a, b traitPool) int { return a.order - b.order })
		for _, pool := range pools {
			choices, err := pool.draw(seed, bindings, selected, required, excluded)
			if err != nil {
				return c, fmt.Errorf("%s: %w", pool.key, err)
			}
			for _, key := range choices {
				if err := addTrait(key, pool.origin); err != nil {
					return c, err
				}
				bindings["trait."+key] = true
			}
		}
	}
	if err := r.finishGeneratedResources(&c); err != nil {
		return c, err
	}
	if err := validateCharacterGrants(c, r); err != nil {
		return c, err
	}
	return c, record.validate(r)
}

func (p traitPool) draw(seed string, values map[string]any, selected, required map[string]bool, excluded []string) ([]string, error) {
	count, err := p.count.roll(channelRNG(seed, "count:"+p.key), values)
	if err != nil {
		return nil, err
	}
	count = min(int64(p.max), max(int64(0), count))
	weights := maps.Clone(p.weights)
	for _, a := range p.adjustments {
		frame := ExpressionFrame{Bindings: values}
		v, err := frame.Evaluate(a.when)
		if err != nil {
			return nil, err
		}
		if v.flag {
			weights[a.id] = a.weight
		}
	}
	keys := defs.SortedIDs(weights)
	for _, id := range keys {
		if selected[id] || slices.Contains(excluded, id) {
			weights[id] = 0
		}
		if p.included && required[id] {
			count--
		}
	}
	var choices []string
	rng := channelRNG(seed, "traits:"+p.key)
	for ; count > 0; count-- {
		total := 0.0
		chosen := ""
		for _, id := range keys {
			w := weights[id]
			if w == 0 {
				continue
			}
			total += w
			if rng.Float64()*total < w {
				chosen = id
			}
		}
		if chosen == "" {
			break
		}
		choices = append(choices, chosen)
		weights[chosen] = 0
	}
	return choices, nil
}

func (r EffectiveRegistry) grantGeneration(c *CharacterInstance, rule generationRule, origin string) error {
	g := c.Generation
	src := rule.source
	src.Origin = origin
	g.Sources = append(g.Sources, src)
	for _, reward := range rule.items {
		key := fmt.Sprintf("%d:%s:%s", len(src.Key), src.Key, reward.id)
		if _, done := g.Rewards[key]; done {
			continue
		}
		if len(g.Rewards) >= 4096 {
			return fmt.Errorf("превышен лимит наград")
		}
		if g.Rewards == nil {
			g.Rewards = map[string][]string{}
		}
		g.Rewards[key] = nil
		rng := channelRNG(g.Seed, "item:"+key)
		if rng.Float64() >= reward.chance {
			continue
		}
		obj := reward.objects[rng.IntN(len(reward.objects))]
		n, err := reward.amount.roll(rng, nil)
		if err != nil {
			return err
		}
		if n > 0 && c.InheritInventory {
			*c = ownCharacterInventory(*c, r)
		}
		if n < 0 || n > int64(2000-len(c.Inventory)) {
			return fmt.Errorf("недопустимое количество предметов %s", reward.id)
		}
		for range n {
			item := InventoryItem{ID: fmt.Sprintf("gen-%016x%016x", rng.Uint64(), rng.Uint64()), ObjectID: obj, Equipped: reward.equipped}
			if err := initializeItemResources(&item, r.Objects[obj]); err != nil {
				return err
			}
			g.Rewards[key] = append(g.Rewards[key], item.ID)
			c.Inventory = append(c.Inventory, item)
		}
	}
	return nil
}

func (r EffectiveRegistry) finishGeneratedResources(c *CharacterInstance) error {
	if r.statPlan == nil || len(r.statPlan.resourceOutputs) == 0 {
		return nil
	}
	p := r.Presets[c.PresetID]
	state, err := resourceState(*c, &p, r)
	if err != nil {
		return err
	}
	for id, res := range state.Resources {
		_, hasCurrent := c.ResourceCurrent[id]
		if !hasCurrent {
			res.Current = res.Initial
		}
		maxValue, _ := exprScalar(res.Initial)
		current, _ := exprScalar(res.Current)
		if maxValue.typ != exprNumber || current.typ != exprNumber {
			continue
		}
		if current.num.Cmp(maxValue.num) > 0 {
			res.Current = res.Initial
		}
		if c.ResourceCurrent == nil {
			c.ResourceCurrent = map[string]defs.StatValue{}
		}
		c.ResourceCurrent[id] = res.Current
	}
	return nil
}

func (r EffectiveRegistry) setTrait(original CharacterInstance, key string, add bool) (CharacterInstance, error) {
	plan := r.generationPlan()
	if plan == nil {
		return original, fmt.Errorf("нет правил генерации")
	}
	c := cloneCharacterInstance(original)
	g := GenerationRecord{}
	if c.Generation != nil {
		g = *c.Generation
		g.Sources = slices.Clone(g.Sources)
		g.Rewards = maps.Clone(g.Rewards)
	} else {
		g.Seed = id()
	}
	c.Generation = &g
	index := slices.IndexFunc(g.Sources, func(src GenerationSource) bool { return src.Trait == key && key != "" })
	if add == (index >= 0) {
		return original, nil
	}
	if add {
		rule, ok := plan.traits[key]
		if !ok {
			return original, fmt.Errorf("неизвестная черта %q", key)
		}
		if err := r.grantGeneration(&c, rule, "Ведущий"); err != nil {
			return original, err
		}
	} else {
		if g.Sources[index].Required {
			return original, fmt.Errorf("обязательная черта %s (%s)", key, g.Sources[index].Origin)
		}
		g.Sources = slices.Delete(g.Sources, index, index+1)
	}
	if err := g.validate(r); err != nil {
		return original, err
	}
	return c, nil
}

// A concrete copy keeps rolls, grants and appearance. Inventory references
// inside shortcuts and the ledger must follow the new item identities.
func (r EffectiveRegistry) duplicateCharacter(src CharacterInstance, newID string, rules RulesetSnapshot) CharacterInstance {
	c := cloneCharacterInstance(src)
	c.ID = newID
	if c.InheritInventory {
		c = ownCharacterInventory(c, r)
	}
	byID := map[string]string{}
	for i, item := range c.Inventory {
		next := id()
		byID[item.ID] = next
		c.Inventory[i].ID = next
	}
	p := r.Presets[c.PresetID]
	if defaults := defaultCharacterHotkeys(rules, src.ID, &p); len(defaults) > 0 {
		slots := maps.Clone(defaults)
		maps.Copy(slots, c.Hotkeys)
		c.Hotkeys = slots
	}
	for slot, choice := range c.Hotkeys {
		if next := byID[choice.SourceID]; next != "" {
			choice.SourceID = next
			c.Hotkeys[slot] = choice
		}
	}
	if src.Generation != nil {
		g := *src.Generation
		g.Rewards = maps.Clone(g.Rewards)
		for key, ids := range g.Rewards {
			copyIDs := slices.Clone(ids)
			for i, old := range ids {
				if next := byID[old]; next != "" {
					copyIDs[i] = next
				}
			}
			g.Rewards[key] = copyIDs
		}
		c.Generation = &g
	}
	return c
}

func (t generationTemplate) checkExclusions(catalog *appearanceCatalog, raw any, domains appearance.GameDomains, plan *generationPlan, o GenerationOverrides) error {
	if len(o.Exclude) == 0 {
		return nil
	}
	for _, key := range o.Exclude {
		if slices.Contains(t.rule.traits, key) {
			return problem("required_conflict", "overrides.exclude", fmt.Sprintf("Шаблон требует черту %s", key))
		}
	}
	for _, rule := range plan.rules {
		for _, key := range rule.traits {
			if slices.Contains(o.Exclude, key) && catalog.GameRulePossible(raw, domains, plan.domains, o.Tags["profession"] != nil, rule.when) {
				return problem("required_conflict", "overrides.exclude", fmt.Sprintf("Правило %s требует черту %s", rule.source.Key, key))
			}
		}
	}
	return nil
}
