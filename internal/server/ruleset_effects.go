package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

// EffectGrant identifies one provider on the actor. For an inventory grant,
// SourceID is the item instance ID, including when two items share a definition.
type EffectGrant struct {
	EffectID, SourceID string
	Item               bool
}

type compiledEffect struct {
	movementPrice                                 bool
	movementLink                                  *movementLinkRule
	impact                                        *effectImpact
	spend                                         effectSpend
	threat                                        bool
	periodic                                      *actionApply
	tickAtStart                                   bool
	manualAreaBlocked                             bool
	tickImmediate                                 bool
	tickIntervalMS                                int64
	id                                            string
	blockedBy                                     string
	targets                                       []string
	priority                                      int64
	sourceScope, unique, needsSource, needsTarget bool
	additiveValue                                 int64
	additiveEditable                              bool
	formulaSource                                 string
	formula, when                                 *Expression
}

func (s *RulesetSnapshot) compileEffects() map[string]*compiledEffect {
	effects := make(map[string]*compiledEffect, len(s.Registry.Effects))
	for id, fields := range s.Registry.Effects {
		f := fields.Values()
		prefix := "effect." + id + "."
		e := &compiledEffect{id: id, formula: s.expressions[prefix+"formula"], when: s.expressions[prefix+"when"],
			sourceScope: f["scope"] == "source", unique: f["stack"] == "unique"}
		if f["spend_on"] != nil {
			e.spend, _ = parseEffectSpend(f["spend_on"])
		}
		if f["movement_link"] != nil {
			e.movementLink, _ = parseMovementLink(f["movement_link"])
		}
		e.threat = f["threat"] == true
		if ref, ok := f["blocked_by"].(string); ok {
			parts, _ := rulesource.ParsePath(ref)
			e.blockedBy = rulesource.Path(parts[1:])
		}
		e.manualAreaBlocked = !effectAllowsApplication(f, "area")
		if f["kind"] == "periodic" {
			e.tickAtStart = f["tick_at"] == "turn_start"
			e.tickImmediate = f["tick_at"] == "immediate"
			e.tickIntervalMS = tickIntervalMS(f["tick_interval"])
			path, _ := rulesource.ParsePath(f["apply"].(map[string]any)["path"].(string))
			e.periodic = &actionApply{path: path, formula: s.expressions[prefix+"apply.formula"]}
			effects[id] = e
			continue
		}
		e.priority, _ = f["priority"].(int64)
		e.formulaSource, _ = f["formula"].(string)
		targets, _ := rulesource.Strings(f["target"], "target", true)
		for _, target := range targets {
			parts, _ := rulesource.ParsePath(target)
			e.targets = append(e.targets, rulesource.Path(parts))
			if len(parts) >= 3 && parts[0] == "stat" && parts[len(parts)-1] == "cost_multiplier" && s.Registry.Stats[rulesource.Path(parts[1:len(parts)-1])].Movement {
				e.movementPrice = true
			}
		}
		slices.Sort(e.targets)
		e.targets = slices.Compact(e.targets)
		for _, p := range []*Expression{e.formula, e.when} {
			if p != nil {
				e.needsTarget = e.needsTarget || p.UsesOptionalTarget
				for _, dep := range p.Dependencies {
					if strings.HasPrefix(dep, "source.") {
						e.needsSource = true
					}
				}
			}
		}
		// An individual item may override an additive constant, never a
		// conditional, multiplicative or arbitrarily computed effect.
		if e.formula != nil && e.formula.root != nil {
			n := e.formula.root
			if (n.op == "+" || n.op == "-") && n.left != nil && n.left.op == "read" && n.left.address == "target" && n.right != nil && n.right.op == "literal" {
				if literal, ok := n.right.literal.(int64); ok {
					e.additiveEditable = true
					e.additiveValue = literal
					if n.op == "-" {
						e.additiveValue = -literal
					}
				}
			}
		}
		effects[id] = e
	}
	if stat := movementResourceID(s.Registry.Stats); stat != "" && effects[board.StandardLedgeEffectID] == nil {
		id := board.StandardLedgeEffectID
		if p := s.expressions["effect."+id+".formula"]; p != nil {
			effects[id] = &compiledEffect{id: id, targets: []string{"stat." + stat + ".cost_multiplier"}, formula: p, formulaSource: "target * 2", unique: true, priority: 100, manualAreaBlocked: true}
		}
	}
	return effects
}

func validEffectPhase(v any) bool { return v == "immediate" || v == "turn_start" || v == "turn_end" }

func tickIntervalMS(v any) int64 {
	var seconds float64
	switch n := v.(type) {
	case int64:
		seconds = float64(n)
	case float64:
		seconds = n
	default:
		return 0
	}
	if !maptools.ValidClockSeconds(seconds, true) {
		return 0
	}
	return int64(math.Round(seconds * 1000))
}

func (d *compiledEffect) interval(fallback int64) int64 {
	if d.tickIntervalMS > 0 {
		return d.tickIntervalMS
	}
	return fallback
}

type activeDefinition struct {
	*compiledEffect
	sources    []EffectGrant
	timedItems map[string]string
}

func (e *activeDefinition) grantsForItem(id string) []EffectGrant {
	if id == "" {
		return nil
	}
	if len(e.timedItems) > 0 {
		var matching []EffectGrant
		for _, g := range e.sources {
			if g.Item && g.SourceID == id || e.timedItems[g.SourceID] == id {
				matching = append(matching, g)
			}
		}
		return matching
	}
	i, _ := slices.BinarySearchFunc(e.sources, id, func(g EffectGrant, id string) int { return strings.Compare(g.SourceID, id) })
	for ; i < len(e.sources) && e.sources[i].SourceID == id; i++ {
		if e.sources[i].Item {
			return e.sources[i : i+1]
		}
	}
	return nil
}

// ActiveEffects is an immutable index for a single actor and ruleset revision.
// Replace it when the actor's grants change. It holds no evaluated stat or roll.
type ActiveEffects struct {
	byTarget map[string][]*activeDefinition
}

func (s RulesetSnapshot) ActiveEffects(grants []EffectGrant) (*ActiveEffects, error) {
	return indexActiveEffects(s.Registry.mechanics, grants)
}

func indexActiveEffects(mechanics *rulesetMechanics, grants []EffectGrant, timedItems ...map[string]string) (*ActiveEffects, error) {
	if len(grants) == 0 {
		return nil, nil
	}
	active := &ActiveEffects{byTarget: map[string][]*activeDefinition{}}
	groups := map[string]*activeDefinition{}
	for _, grant := range grants {
		var def *compiledEffect
		if mechanics != nil {
			def = mechanics.effects[grant.EffectID]
		}
		if def == nil || grant.SourceID == "" {
			return nil, fmt.Errorf("invalid effect grant %q from %q", grant.EffectID, grant.SourceID)
		}
		g := groups[def.id]
		if g == nil {
			g = &activeDefinition{compiledEffect: def}
			if def.sourceScope && len(timedItems) > 0 {
				g.timedItems = timedItems[0]
			}
			groups[def.id] = g
			for _, target := range def.targets {
				active.byTarget[target] = append(active.byTarget[target], g)
			}
		}
		g.sources = append(g.sources, grant)
	}
	for _, g := range groups {
		slices.SortFunc(g.sources, func(a, b EffectGrant) int {
			if c := strings.Compare(a.SourceID, b.SourceID); c != 0 {
				return c
			}
			if a.Item == b.Item {
				return 0
			}
			if a.Item {
				return 1
			}
			return -1
		})
		g.sources = slices.Compact(g.sources)
	}
	for _, entries := range active.byTarget {
		slices.SortFunc(entries, func(a, b *activeDefinition) int {
			if c := cmp.Compare(a.priority, b.priority); c != 0 {
				return c
			}
			return strings.Compare(a.id, b.id)
		})
	}
	return active, nil
}

func (e *ActiveEffects) forTarget(target string) []*activeDefinition {
	if e == nil {
		return nil
	}
	return e.byTarget[target]
}

type effectContext struct {
	sourceID             string
	hasSource, hasTarget bool
	overrides            map[string]map[string]int64
	trace                func(*activeDefinition, EffectGrant, exprValue, exprValue)
	skip                 func(*activeDefinition, string)
}

func actionEffectContext(bindings map[string]any) effectContext {
	raw, _ := expressionBinding(bindings, "source.id", []string{"source", "id"})
	id, _ := raw.(string)
	ctx := effectContext{sourceID: id, hasSource: bindings["source"] != nil, hasTarget: bindings["target"] != nil}
	for key := range bindings {
		ctx.hasSource = ctx.hasSource || strings.HasPrefix(key, "source.")
		ctx.hasTarget = ctx.hasTarget || strings.HasPrefix(key, "target.") || strings.HasPrefix(key, "action.target.")
		if ctx.hasSource && ctx.hasTarget {
			break
		}
	}
	return ctx
}

// Individual effect overrides are stored with the inventory instance, not the
// shared object or effect definition. The engine uses the same override for
// each projection, including after a restart or an import.
func itemEffectOverrides(instance CharacterInstance) map[string]map[string]int64 {
	result := make(map[string]map[string]int64)
	for _, item := range instance.Inventory {
		if item.Fields == nil {
			continue
		}
		raw, ok := item.Fields.Values()["effect_overrides"].(map[string]any)
		if !ok {
			continue
		}
		values := make(map[string]int64)
		for id, value := range raw {
			if n, ok := value.(int64); ok {
				values[id] = n
			}
		}
		if len(values) > 0 {
			result[item.ID] = values
		}
	}
	return result
}

func withItemEffectOverride(item InventoryItem, effectID string, value int64) (InventoryItem, error) {
	fields := map[string]any{}
	if item.Fields != nil {
		maps.Copy(fields, item.Fields.Values())
	}
	entries := map[string]any{}
	if existing, ok := fields["effect_overrides"].(map[string]any); ok {
		maps.Copy(entries, existing)
	}
	entries[effectID] = value
	fields["effect_overrides"] = entries
	updated, err := defs.NewRulesetFields(fields)
	if err != nil {
		return item, err
	}
	item.Fields = updated
	return item, nil
}

func applyEffects(entries []*activeDefinition, value exprValue, parent *ExpressionFrame, ctx effectContext, integerDestination bool) (exprValue, error) {
	for _, e := range entries {
		if e.needsSource && !ctx.hasSource || e.needsTarget && !ctx.hasTarget {
			if ctx.skip != nil {
				ctx.skip(e, "Отсутствует необходимый source или target")
			}
			continue
		}
		grants := e.sources
		if e.sourceScope {
			grants = e.grantsForItem(ctx.sourceID)
			if len(grants) == 0 {
				if ctx.skip != nil {
					ctx.skip(e, "Эффект принадлежит другому источнику")
				}
				continue
			}
		}
		frame := ExpressionFrame{Bindings: parent.Bindings, readStat: parent.readStat, intermediate: &value}
		if e.when != nil {
			ok, err := frame.evaluateOnce(e.when)
			if err != nil {
				return exprValue{}, fmt.Errorf("effect.%s.when: %w", e.id, err)
			}
			if !ok.flag {
				if ctx.skip != nil {
					ctx.skip(e, "Условие when не выполнено")
				}
				continue
			}
		}
		if e.unique && len(grants) > 1 {
			if ctx.skip != nil {
				ctx.skip(e, "stack = unique: повторные источники пропущены")
			}
			grants = grants[:1]
		}
		for _, grant := range grants {
			frame.steps = 0
			before := value
			next, err := frame.evaluateOnce(e.formula)
			if err != nil {
				return exprValue{}, fmt.Errorf("effect.%s.formula: %w", e.id, err)
			}
			if grant.Item && e.additiveEditable && next.typ == exprNumber {
				if override, ok := ctx.overrides[grant.SourceID][e.id]; ok {
					delta := new(big.Int).Sub(big.NewInt(override), big.NewInt(e.additiveValue))
					next.num = new(big.Rat).Add(next.num, new(big.Rat).SetInt(delta))
				}
			}
			if next.typ != value.typ || integerDestination && next.typ == exprNumber && !next.num.IsInt() {
				return exprValue{}, fmt.Errorf("effect.%s.formula: incompatible target result", e.id)
			}
			value = next
			if ctx.trace != nil {
				ctx.trace(e, grant, before, next)
			}
		}
	}
	return value, nil
}

const (
	maxCampaignTimedEffects       = 1024
	maxTimedEffects               = 64                                    // per recipient
	maxTimedMS              int64 = int64((1<<63 - 1) / time.Millisecond) // fits both time.Duration and an exact wire integer
)

// Scalar TOML values retain their integer type across the JSON checkpoint.
type capturedFields map[string]any

func (f *capturedFields) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var fields map[string]any
	if err := d.Decode(&fields); err != nil {
		return err
	}
	for k, v := range fields {
		if n, ok := v.(json.Number); ok {
			i, err := n.Int64()
			if err != nil {
				return err
			}
			fields[k] = i
		}
	}
	*f = fields
	return nil
}

type TimedEffect struct {
	dormant       bool              // derived from spatial ownership, never a physical exit
	ID            string            `json:"id" toml:"id"`
	OriginAreaID  string            `json:"originAreaId,omitempty" toml:"origin_area_id,omitempty"`
	TickAt        string            `json:"tickAt,omitempty" toml:"tick_at,omitempty"`
	Permanent     bool              `json:"permanent,omitempty" toml:"permanent,omitempty"`
	AreaID        string            `json:"areaId,omitempty" toml:"area_id,omitempty"`
	EffectID      string            `json:"effectId" toml:"effect"`
	Source        ActionInstanceRef `json:"source" toml:"source"`
	Group         string            `json:"group,omitempty" toml:"group,omitempty"`
	ParentID      string            `json:"parentId,omitempty" toml:"parent_id,omitempty"`
	WhileEquipped bool              `json:"whileEquipped,omitempty" toml:"while_equipped,omitempty"`
	Deadline      *effectDeadline   `json:"deadline,omitempty" toml:"deadline,omitempty"`
	Clock         *effectDeadline   `json:"clock,omitempty" toml:"clock,omitempty"`
	Recipient     string            `json:"recipient" toml:"recipient"`
	RemainingMS   int64             `json:"remainingMs,omitempty" toml:"remaining_ms,omitempty"` // -1 is unlimited; omitted for permanent modifiers
	ProgressMS    int64             `json:"progressMs,omitempty" toml:"progress_ms,omitempty"`
	SourceFields  capturedFields    `json:"sourceFields,omitempty" toml:"source_fields,omitempty"`
	Paused        bool              `json:"paused,omitempty" toml:"paused,omitempty"`
	anchor        time.Time         // monotonic, never persisted

	MovementLink *movementLinkAddress `json:"movementLink,omitempty" toml:"movement_link,omitempty"`
}

func validateTimedEffects(c CharacterInstance, r EffectiveRegistry) error {
	if len(c.TimedEffects) > maxTimedEffects {
		return fmt.Errorf("too many timed effects")
	}
	seen := map[string]bool{}
	for _, e := range c.TimedEffects {
		if defs.ValidateID(e.ID) != nil || seen[e.ID] || e.Recipient != c.ID || (defs.ValidateID(e.Source.CharacterID) != nil && !((e.AreaID != "" || e.OriginAreaID != "") && e.Source.CharacterID == "" && e.Source.ItemID == "")) || e.Source.ElementID != "" ||
			(e.Source.ItemID != "" && defs.ValidateID(e.Source.ItemID) != nil) || r.Effects[e.EffectID] == nil ||
			e.RemainingMS < -1 || e.RemainingMS == 0 && !e.Permanent || e.RemainingMS > maxTimedMS || e.ProgressMS < 0 || e.ProgressMS >= 86400000 {
			return fmt.Errorf("invalid timed effect %q", e.ID)
		}
		if e.TickAt != "" && !validEffectPhase(e.TickAt) || e.OriginAreaID != "" && defs.ValidateID(e.OriginAreaID) != nil || e.Permanent && (e.RemainingMS != 0 || e.AreaID != "" || e.ProgressMS != 0 || r.Effects[e.EffectID].Values()["kind"] == "periodic") {
			return fmt.Errorf("invalid effect timing")
		}
		if e.Deadline != nil && (r.mechanics == nil || !e.Deadline.valid(e, r.mechanics.events) || r.Effects[e.EffectID].Values()["kind"] == "periodic") {
			return fmt.Errorf("invalid effect deadline")
		}
		if e.Clock != nil && (e.Deadline != nil || e.Permanent || e.AreaID != "" || e.OriginAreaID != "" ||
			e.Clock.SkipTurn != "" || !e.Clock.Key.validCombatAddress(e.Clock.Of, e) || r.Effects[e.EffectID].Values()["tick_at"] == "immediate") {
			return fmt.Errorf("invalid effect clock")
		}
		if e.AreaID != "" && (defs.ValidateID(e.AreaID) != nil || e.RemainingMS != -1 || e.ProgressMS != 0) {
			return fmt.Errorf("invalid area modifier")
		}
		if e.trackedLink() {
			if err := validateEffectParent(e, c, r); err != nil {
				return err
			}
		}
		if len(e.SourceFields) > defs.MaxExpressionSteps {
			return fmt.Errorf("too many captured source fields")
		}
		for k, v := range e.SourceFields {
			if !strings.HasPrefix(k, "source.") {
				return fmt.Errorf("invalid captured field")
			}
			if _, err := exprScalar(v); err != nil {
				return err
			}
		}
		seen[e.ID] = true
	}
	return nil
}

func (e TimedEffect) atStart(d *compiledEffect) bool {
	if e.TickAt != "" {
		return e.TickAt == "turn_start"
	}
	return d.tickAtStart
}

func (e TimedEffect) immediate(d *compiledEffect) bool {
	if e.TickAt != "" {
		return e.TickAt == "immediate"
	}
	return d.tickImmediate
}

func durationMS(v exprValue) (int64, error) {
	if v.typ == exprNumber {
		if v.num.Cmp(big.NewRat(-1, 1)) == 0 {
			return -1, nil
		}
		ms := new(big.Rat).Mul(v.num, big.NewRat(1000, 1))
		if ms.IsInt() && ms.Sign() > 0 && ms.Num().IsInt64() && ms.Num().Int64() <= maxTimedMS {
			return ms.Num().Int64(), nil
		}
	}
	return 0, fmt.Errorf("duration must be positive whole milliseconds or -1 seconds")
}

type ActionOperation struct {
	Kind       string            `json:"kind"`
	Instance   ActionInstanceRef `json:"instance"`
	EffectID   string            `json:"effectId,omitempty"`
	TimedID    string            `json:"timedId,omitempty"`
	DurationMS int64             `json:"durationMs,omitempty"`
}

func (r *actionExecution) draft(id string) CharacterInstance {
	if draft, ok := r.plan.replacements[id]; ok {
		return draft
	}
	if r.plan.replacements == nil {
		r.plan.replacements = map[string]CharacterInstance{}
	}
	return cloneCharacterInstance(r.session.CharacterInstances[id])
}

func (r *actionExecution) recordOperation(draft CharacterInstance, op ActionOperation, label, message string) {
	r.plan.replacements[draft.ID] = draft
	r.plan.Operations = append(r.plan.Operations, op)
	r.appendTraceStep(ActionTraceStep{Kind: op.Kind, Name: label, Result: op.TimedID + op.Instance.ItemID})
	// Generated notices contain no instance identifiers or private source fields.
	r.result.Messages = append(r.result.Messages, message)
	r.result.messageTemplates = append(r.result.messageTemplates, &actionMessage{})
}

func (r *actionExecution) consumeSource(prefix string, drop bool) error {
	if r.result.Source == nil {
		return fmt.Errorf("consume requires an inventory source")
	}
	ref := *r.result.Source
	c := ownCharacterInventory(r.draft(ref.CharacterID), r.registry)
	i := slices.IndexFunc(c.Inventory, func(item InventoryItem) bool { return item.ID == ref.ItemID })
	if i < 0 {
		return fmt.Errorf("source has already been consumed")
	}
	item := detachItem(&c, i, r.session.Ruleset, r.registry)
	message := "Предмет израсходован."
	if drop {
		if r.landing == nil {
			return fmt.Errorf("Нет места для предмета")
		}
		r.landing.ID = id()
		r.landing.Interaction.Item = &item
		r.plan.object = r.landing
		message = "Предмет на земле у цели. Подберите его через инвентарь."
	}
	r.recordOperation(c, ActionOperation{Kind: "consume", Instance: ref}, prefix+"consume", message)
	return nil
}

func (r *actionExecution) grantEffect(g *effectGrantPlan, prefix string) error {
	if g.when != nil {
		value, err := r.frame.Evaluate(g.when)
		if err != nil || !value.flag {
			return err
		}
	}
	ref := r.result.Actor
	if r.result.Target != nil {
		ref = *r.result.Target
	}
	source := r.effectSource()
	if g.actorSource {
		source = r.result.Actor
	}
	def := r.registry.mechanics.effects[g.effectID]
	if def.blockedBy != "" {
		recipient, ok := r.plan.replacements[ref.CharacterID]
		if !ok {
			recipient = r.session.CharacterInstances[ref.CharacterID]
		}
		if recipient.hasAddressedEffect(def.blockedBy, source) {
			r.result.Messages = append(r.result.Messages, "Эффект не подействовал.")
			r.result.messageTemplates = append(r.result.messageTemplates, &actionMessage{})
			return nil
		}
	}
	ms := int64(-1)
	var deadline *effectDeadline
	if g.deadline != nil {
		var err error
		deadline, err = g.deadline.bind(r.session, r.plan.SceneID, source.CharacterID, ref.CharacterID)
		if err != nil {
			return err
		}
	} else {
		v, err := r.frame.Evaluate(g.duration)
		if err != nil {
			return err
		}
		ms, err = durationMS(v)
		if err != nil {
			return err
		}
	}
	e := TimedEffect{ID: id(), EffectID: g.effectID, Recipient: ref.CharacterID, Source: source,
		RemainingMS: ms, Group: g.group, WhileEquipped: g.whileEquipped, Deadline: deadline}
	if def.movementLink != nil {
		scene := r.session.Scenes[r.plan.SceneID]
		var address movementLinkAddress
		if r.callContext != nil && r.callContext.aura != nil {
			event := r.callContext.aura
			a, ok := findAura(scene, event.AreaID)
			if !ok || !event.Enter || a.Aura.TokenID != "" || a.Aura.Controller == "" || event.Target.CharacterInstanceID != ref.CharacterID || a.Source.CharacterID == ref.CharacterID {
				return errLinkTokens
			}
			address = movementLinkAddress{Scene: scene.ID, Source: a.Aura.Controller, Recipient: event.Target.ID, AreaID: a.ID}
			e.Source, source = a.Source, a.Source
			if old := r.session.incomingFollower(scene, event.Target, r.effectCharacter); old.ID != "" {
				if old.MovementLink.AreaID != a.ID {
					r.linkConflict(errLinkOccupied)
				}
				return nil
			}
		} else {
			var err error
			address, err = movementLinkTarget(scene, r.request)
			if err != nil {
				return err
			}
		}
		if key := def.movementLink.anchor; key != "" {
			if err := r.bindObjectAnchor(scene, &address, key); err != nil {
				return err
			}
		}
		if def.movementLink.follow {
			if err := r.session.checkFollowerChain(scene, address, r.effectCharacter); err != nil {
				return err
			}
			if err := r.checkFollowerCapacity(scene, address.Source, g.effectID, address.AreaID); err != nil {
				if address.AreaID != "" {
					r.linkConflict(err)
					return nil
				}
				return err
			}
		}
		e.MovementLink = &address
	}
	if g.clock != nil {
		var err error
		e.Clock, err = g.clock.bind(r.session, r.plan.SceneID, source.CharacterID, ref.CharacterID)
		if err != nil {
			return err
		}
	}
	if g.whileEquipped && !sourceEquipped(r.effectCharacter(source.CharacterID), r.registry, source) {
		return fmt.Errorf("Для эффекта нужен экипированный предмет")
	}
	if g.parent != "" {
		e.ParentID = r.effectCharacter(source.CharacterID).activeEffectParent(r.registry, source, g.parent)
		if e.ParentID == "" || r.result.progress != nil && e.ParentID != r.result.progress.EffectParents[g.parentKey()] {
			return errEffectParentEnded
		}
		r.clearTimedEffects(ref.CharacterID, func(old TimedEffect) bool {
			return old.Source == source && old.ParentID == e.ParentID && old.EffectID == e.EffectID
		})
	}
	if g.group != "" {
		remove := func(old TimedEffect) bool { return old.Source == source && old.Group == g.group }
		for recipient := range r.session.effectLinks[source.CharacterID] {
			r.clearTimedEffects(recipient, remove)
		}
		for recipient := range r.plan.replacements {
			r.clearTimedEffects(recipient, remove)
		}
	}
	c := r.draft(ref.CharacterID)
	if def.periodic != nil {
		// Persist only scalar source reads of this tick formula, even if the item
		// disappears in this very transaction. Actor/target stats remain live.
		fields := map[string]any{}
		for _, key := range def.periodic.formula.Dependencies {
			if !strings.HasPrefix(key, "source.") {
				continue
			}
			path, _ := rulesource.ParsePath(key)
			raw, ok := expressionBinding(r.frame.Bindings, key, path)
			if !ok {
				return fmt.Errorf("missing %s for periodic effect", key)
			}
			fields[key] = raw
		}
		e.SourceFields = fields
	}
	if def.periodic != nil && (def.tickImmediate || r.session.EffectTimeDisabled && e.Clock == nil) {
		next, changes, err := periodicWriteWithParent(r.session, r.registry, c, e, def.periodic, r)
		if err != nil {
			return err
		}
		r.plan.Changes = append(r.plan.Changes, changes...)
		message := "Эффект применён однократно."
		for _, impact := range actionImpacts(&ActionChangePlan{Changes: changes}, &ref, r.registry.Stats) {
			message += " " + impact.Name + ": " + impact.Delta + "."
		}
		r.recordOperation(next, ActionOperation{Kind: "grant", Instance: ref, EffectID: g.effectID}, prefix+"grant.effect."+g.effectID, message)
		return nil
	}
	if len(c.TimedEffects) >= maxTimedEffects {
		return fmt.Errorf("timed effect limit reached")
	}
	if r.session.EffectTimeDisabled && !e.hasBoundary() {
		e.RemainingMS = 0
		e.Permanent = true
		ms = 0
	}
	c.TimedEffects = append(c.TimedEffects, e)
	r.plan.grantedLink = r.plan.grantedLink || e.trackedLink()
	message := "Наложен временный эффект."
	if e.Permanent {
		message = "Наложен постоянный эффект."
	}
	r.recordOperation(c, ActionOperation{Kind: "grant", Instance: ref, EffectID: g.effectID, TimedID: e.ID, DurationMS: ms}, prefix+"grant.effect."+g.effectID, message)
	return nil
}

// A periodic write uses the same saved-field reader, type checks, copy-on-write
// and resource preservation as a player action. Each invocation gets fresh locals.
func periodicWrite(ss *Session, r EffectiveRegistry, c CharacterInstance, e TimedEffect, a *actionApply) (CharacterInstance, error) {
	next, _, err := periodicWriteChanges(ss, r, c, e, a)
	return next, err
}

func periodicWriteChanges(ss *Session, r EffectiveRegistry, c CharacterInstance, e TimedEffect, a *actionApply) (CharacterInstance, []ActionChange, error) {
	return periodicWriteWithParent(ss, r, c, e, a, nil)
}

func periodicWriteWithParent(ss *Session, r EffectiveRegistry, c CharacterInstance, e TimedEffect, a *actionApply, parent *actionExecution) (CharacterInstance, []ActionChange, error) {
	var impact *effectImpact
	if def := r.mechanics.effects[e.EffectID]; def != nil {
		impact = def.impact
	}
	view := effectiveCharacterConfig(c, r)
	bindings := map[string]any{"target": characterInstanceBindings(view), "actor": characterInstanceBindings(view)}
	if e.SourceFields != nil {
		maps.Copy(bindings, e.SourceFields)
	}
	if impact != nil || slices.ContainsFunc(a.formula.Dependencies, func(dep string) bool {
		return strings.HasPrefix(dep, "stat.") || strings.HasPrefix(dep, "actor.stat.") || strings.HasPrefix(dep, "target.stat.")
	}) {
		state, err := characterStatsForRegistry(c, r)
		if err != nil {
			return c, nil, err
		}
		for k, v := range state.StatValues {
			bindings[k] = v
			bindings["target."+k] = v
		}
	}
	run := actionExecution{session: ss, initialCharacter: &c, registry: r, refs: map[string]ActionInstanceRef{"target": {CharacterID: c.ID}},
		frame: &ExpressionFrame{Bindings: bindings}, plan: ActionChangePlan{replacements: map[string]CharacterInstance{c.ID: cloneCharacterInstance(c)}}}
	if a.formula.UsesRandom {
		run.frame.RNG = dice.CryptoDiceRNG{}
	}
	var err error
	if impact != nil {
		err = run.applyEffectImpact(impact, a, parent)
	} else {
		err = run.apply(a)
	}
	if err != nil {
		return c, nil, err
	}
	next := run.plan.replacements[c.ID]
	if err := ValidateCharacterInstance(next, r); err != nil {
		return c, nil, err
	}
	next, _, err = preserveResourceCurrents(c, r, next, r, "")
	return next, run.plan.Changes, err
}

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
	Temporary []string          `json:"temporary,omitempty"`
	Permanent []string          `json:"permanent,omitempty"`
	Tags      map[string]string `json:"tags,omitempty"`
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
		name, _ := fields.Values()["name"].(string)
		if name == "" {
			name = id
		}
		if seen[name] {
			return
		}
		seen[name] = true
		if tag := primaryTag(fields); tag != "" {
			if names.Tags == nil {
				names.Tags = map[string]string{}
			}
			names.Tags[name] = tag
		}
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
			if effect.dormant || def == nil || effect.Permanent != permanent {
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
	grants := instance.Generation.appendEffects(make([]EffectGrant, 0, len(instance.EffectIDs)))
	for _, id := range instance.EffectIDs {
		grants = append(grants, EffectGrant{EffectID: id, SourceID: instance.ID})
	}
	if registry.mechanics != nil {
		for _, effect := range instance.TimedEffects {
			if def := registry.mechanics.effects[effect.EffectID]; !effect.dormant && def != nil && def.periodic == nil {
				grants = append(grants, EffectGrant{EffectID: effect.EffectID, SourceID: "timed:" + effect.ID})
			}
		}
	}
	return grants
}

func tokenEffectsForHover(session *Session, member *Member, registry EffectiveRegistry, instance CharacterInstance, mode string) []timedEffectView {
	instance = effectiveCharacterConfig(instance, registry)
	_, active, _ := registry.characterGrants(instance, nil, true)
	realtime := session.characterMode(instance.ID) == realTime && !session.EffectTimeDisabled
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
