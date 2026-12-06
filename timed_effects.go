package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"
)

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
	ID           string            `json:"id" toml:"id"`
	OriginAreaID string            `json:"originAreaId,omitempty" toml:"origin_area_id,omitempty"`
	TickAt       string            `json:"tickAt,omitempty" toml:"tick_at,omitempty"`
	Permanent    bool              `json:"permanent,omitempty" toml:"permanent,omitempty"`
	AreaID       string            `json:"areaId,omitempty" toml:"area_id,omitempty"`
	EffectID     string            `json:"effectId" toml:"effect"`
	Source       ActionInstanceRef `json:"source" toml:"source"`
	Recipient    string            `json:"recipient" toml:"recipient"`
	RemainingMS  int64             `json:"remainingMs,omitempty" toml:"remaining_ms,omitempty"` // -1 is unlimited; omitted for permanent modifiers
	ProgressMS   int64             `json:"progressMs,omitempty" toml:"progress_ms,omitempty"`
	SourceFields capturedFields    `json:"sourceFields,omitempty" toml:"source_fields,omitempty"`
	Paused       bool              `json:"paused,omitempty" toml:"paused,omitempty"`
	anchor       time.Time         // monotonic, never persisted
}

func validateTimedEffects(c CharacterInstance, r EffectiveRegistry) error {
	if len(c.TimedEffects) > maxTimedEffects {
		return fmt.Errorf("too many timed effects")
	}
	seen := map[string]bool{}
	for _, e := range c.TimedEffects {
		if validateID(e.ID) != nil || seen[e.ID] || e.Recipient != c.ID || (validateID(e.Source.CharacterID) != nil && !((e.AreaID != "" || e.OriginAreaID != "") && e.Source.CharacterID == "" && e.Source.ItemID == "")) || e.Source.ElementID != "" ||
			(e.Source.ItemID != "" && validateID(e.Source.ItemID) != nil) || r.Effects[e.EffectID] == nil ||
			e.RemainingMS < -1 || e.RemainingMS == 0 && !e.Permanent || e.RemainingMS > maxTimedMS || e.ProgressMS < 0 || e.ProgressMS >= 86400000 {
			return fmt.Errorf("invalid timed effect %q", e.ID)
		}
		if e.TickAt != "" && !validEffectPhase(e.TickAt) || e.OriginAreaID != "" && validateID(e.OriginAreaID) != nil || e.Permanent && (e.RemainingMS != 0 || e.AreaID != "" || e.ProgressMS != 0 || r.Effects[e.EffectID].values["kind"] == "periodic") {
			return fmt.Errorf("invalid effect timing")
		}
		if e.AreaID != "" && (validateID(e.AreaID) != nil || e.RemainingMS != -1 || e.ProgressMS != 0) {
			return fmt.Errorf("invalid area modifier")
		}
		if len(e.SourceFields) > maxExpressionSteps {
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

func (r *actionExecution) consumeSource(prefix string) error {
	if r.result.Source == nil {
		return fmt.Errorf("consume requires an inventory source")
	}
	ref := *r.result.Source
	c := ownCharacterInventory(r.draft(ref.CharacterID), r.registry)
	i := slices.IndexFunc(c.Inventory, func(item InventoryItem) bool { return item.ID == ref.ItemID })
	if i < 0 {
		return fmt.Errorf("source has already been consumed")
	}
	c.Inventory = slices.Delete(c.Inventory, i, i+1)
	r.recordOperation(c, ActionOperation{Kind: "consume", Instance: ref}, prefix+"consume", "Предмет израсходован.")
	return nil
}

func (r *actionExecution) grantEffect(g *effectGrantPlan, prefix string) error {
	ref := r.result.Actor
	if r.result.Target != nil {
		ref = *r.result.Target
	}
	c := r.draft(ref.CharacterID)
	v, err := r.frame.Evaluate(g.duration)
	if err != nil {
		return err
	}
	ms, err := durationMS(v)
	if err != nil {
		return err
	}
	source := r.result.Actor
	if r.result.Source != nil {
		source = *r.result.Source
	}
	e := TimedEffect{ID: id(), EffectID: g.effectID, Recipient: c.ID, Source: source, RemainingMS: ms}
	def := r.registry.mechanics.effects[g.effectID]
	if def.periodic != nil {
		// Persist only scalar source reads of this tick formula, even if the item
		// disappears in this very transaction. Actor/target stats remain live.
		fields := map[string]any{}
		for _, key := range def.periodic.formula.Dependencies {
			if !strings.HasPrefix(key, "source.") {
				continue
			}
			path, _ := parseRulesetPath(key)
			raw, ok := expressionBinding(r.frame.Bindings, key, path)
			if !ok {
				return fmt.Errorf("missing %s for periodic effect", key)
			}
			fields[key] = raw
		}
		e.SourceFields = fields
	}
	if def.periodic != nil && (def.tickImmediate || r.session.EffectTimeDisabled) {
		next, changes, err := periodicWriteChanges(r.session, r.registry, c, e, def.periodic)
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
	if r.session.EffectTimeDisabled {
		e.RemainingMS = 0
		e.Permanent = true
		ms = 0
	}
	c.TimedEffects = append(c.TimedEffects, e)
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
	view := effectiveCharacterConfig(c, r)
	bindings := map[string]any{"target": characterInstanceBindings(view), "actor": characterInstanceBindings(view)}
	if e.SourceFields != nil {
		maps.Copy(bindings, e.SourceFields)
	}
	for _, dep := range a.formula.Dependencies {
		if strings.HasPrefix(dep, "stat.") || strings.HasPrefix(dep, "actor.stat.") || strings.HasPrefix(dep, "target.stat.") {
			state, err := characterStatsForRegistry(c, r)
			if err != nil {
				return c, nil, err
			}
			for k, v := range state.StatValues {
				bindings[k] = v
				bindings["target."+k] = v
			}
			break
		}
	}
	run := actionExecution{session: ss, initialCharacter: &c, registry: r, refs: map[string]ActionInstanceRef{"target": {CharacterID: c.ID}},
		frame: &ExpressionFrame{Bindings: bindings}, plan: ActionChangePlan{replacements: map[string]CharacterInstance{c.ID: cloneCharacterInstance(c)}}}
	if err := run.apply(a); err != nil {
		return c, nil, err
	}
	next := run.plan.replacements[c.ID]
	if err := ValidateCharacterInstance(next, r); err != nil {
		return c, nil, err
	}
	next, _, err := preserveResourceCurrents(c, r, next, r, "")
	return next, run.plan.Changes, err
}
