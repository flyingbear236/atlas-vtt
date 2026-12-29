package server

import (
	"fmt"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type effectSpend struct {
	kind, recipient, outcome string
	fromActor                bool
}

type rollEffectSpend struct {
	Recipient string `json:"recipient"`
	TimedID   string `json:"timedId"`
	Role      string `json:"role"`
	Outcome   string `json:"outcome"`
}

func parseEffectSpend(raw any) (effectSpend, error) {
	f, ok := raw.(map[string]any)
	if !ok {
		return effectSpend{}, fmt.Errorf("spend_on requires a table")
	}
	if err := defs.CheckStepFields(f, "roll recipient from_actor outcome"); err != nil {
		return effectSpend{}, err
	}
	kind, _ := f["roll"].(string)
	recipient, _ := f["recipient"].(string)
	fromActor, _ := f["from_actor"].(bool)
	if defs.ValidateID(kind) != nil || recipient != "roller" && recipient != "target" ||
		f["from_actor"] != nil && (f["from_actor"] != true && f["from_actor"] != false || recipient != "target") {
		return effectSpend{}, fmt.Errorf("spend_on requires a roll kind and recipient roller or target; from_actor applies only to target")
	}
	outcome, _ := f["outcome"].(string)
	if f["outcome"] != nil && outcome != "success" && outcome != "failure" {
		return effectSpend{}, fmt.Errorf("spend_on.outcome must be success or failure")
	}
	return effectSpend{kind: kind, recipient: recipient, fromActor: fromActor, outcome: outcome}, nil
}

func effectReferenceID(ref string) string {
	parts, err := rulesource.ParsePath(ref)
	if err != nil || len(parts) < 2 {
		return ""
	}
	return rulesource.Path(parts[1:])
}

func (e TimedEffect) trackedLink() bool {
	return e.Group != "" || e.ParentID != "" || e.WhileEquipped || e.MovementLink != nil
}

// Derived from the saved grants. There is one entry per source/recipient pair,
// and none for ordinary effects or for characters without such grants.
func (ss *Session) indexEffectLinks(recipient string) {
	effects := ss.CharacterInstances[recipient].TimedEffects
	previous := ss.effectLinkSources[recipient]
	if len(previous) == 0 && !slices.ContainsFunc(effects, TimedEffect.trackedLink) {
		return
	}
	for _, source := range previous {
		if followers := ss.followersBySource[source]; followers != nil {
			delete(followers, recipient)
			if len(followers) == 0 {
				delete(ss.followersBySource, source)
			}
		}
		delete(ss.effectLinks[source], recipient)
		if len(ss.effectLinks[source]) == 0 {
			delete(ss.effectLinks, source)
		}
	}
	delete(ss.effectLinkSources, recipient)
	if ss.effectLinks == nil {
		ss.effectLinks = map[string]map[string]bool{}
		ss.effectLinkSources = map[string][]string{}
	}
	for _, e := range effects {
		if !e.trackedLink() {
			continue
		}
		source := e.Source.CharacterID
		// Moving a singer or the caster of a party-wide ward must not
		// enumerate all listeners or wards on each position sample.
		if rule := ss.movementLinkRule(e); rule != nil && rule.follow {
			if ss.followersBySource == nil {
				ss.followersBySource = map[string]map[string]bool{}
			}
			if ss.followersBySource[source] == nil {
				ss.followersBySource[source] = map[string]bool{}
			}
			ss.followersBySource[source][recipient] = true
		}
		ss.indexEffectSource(source, recipient)
		if link := e.MovementLink; link != nil && link.ElementID != "" {
			ss.indexEffectSource(anchorKey(link.Scene, link.ElementID), recipient)
		}
	}
}

func (ss *Session) indexEffectSource(source, recipient string) {
	if ss.effectLinks[source] == nil {
		ss.effectLinks[source] = map[string]bool{}
	}
	if !ss.effectLinks[source][recipient] {
		ss.effectLinks[source][recipient] = true
		ss.effectLinkSources[recipient] = append(ss.effectLinkSources[recipient], source)
	}
}

func filterTimedEffects(c CharacterInstance, remove func(TimedEffect) bool) CharacterInstance {
	var kept []TimedEffect
	for i, effect := range c.TimedEffects {
		if remove(effect) {
			if kept == nil {
				kept = make([]TimedEffect, i, len(c.TimedEffects)-1)
				copy(kept, c.TimedEffects[:i])
			}
		} else if kept != nil {
			kept = append(kept, effect)
		}
	}
	if kept != nil {
		c.TimedEffects = kept
	}
	return c
}

func sourceEquipped(c CharacterInstance, registry EffectiveRegistry, source ActionInstanceRef) bool {
	return source.ItemID != "" && slices.ContainsFunc(effectiveCharacterConfig(c, registry).Inventory, func(item InventoryItem) bool {
		return item.ID == source.ItemID && item.Equipped
	})
}

func effectLinkBroken(source CharacterInstance, registry EffectiveRegistry, e TimedEffect) bool {
	if e.WhileEquipped && !sourceEquipped(source, registry, e.Source) {
		return true
	}
	if e.ParentID == "" {
		return false
	}
	return !slices.ContainsFunc(source.TimedEffects, func(parent TimedEffect) bool {
		return parent.ID == e.ParentID && parent.Source == e.Source && parent.Group != "" &&
			parent.ParentID == "" && (!parent.WhileEquipped || sourceEquipped(source, registry, parent.Source))
	})
}

// Reconcile only the records that explicitly rely on changed sources. All
// callers stage the resulting writes in their existing save/rollback transaction.
func (ss *Session) reconcileEffectLinks(sourceIDs []string, registry EffectiveRegistry, read func(string) CharacterInstance, stage func(CharacterInstance) error) error {
	for _, sourceID := range sourceIDs {
		source := read(sourceID)
		for _, recipient := range defs.SortedIDs(ss.effectLinks[sourceID]) {
			c := read(recipient)
			next := filterTimedEffects(c, func(e TimedEffect) bool {
				return e.Source.CharacterID == sourceID && effectLinkBroken(source, registry, e)
			})
			if len(next.TimedEffects) != len(c.TimedEffects) {
				if err := stage(next); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (r *actionExecution) effectCharacter(id string) CharacterInstance {
	if c, ok := r.plan.replacements[id]; ok {
		return c
	}
	return r.session.CharacterInstances[id]
}

func (r *actionExecution) reconcileEffectPlan() error {
	if len(r.plan.replacements) == 0 || !r.plan.grantedLink && len(r.session.effectLinks) == 0 {
		return nil
	}
	for cid, c := range r.plan.replacements {
		next := filterTimedEffects(c, func(e TimedEffect) bool {
			return e.trackedLink() && effectLinkBroken(r.effectCharacter(e.Source.CharacterID), r.registry, e)
		})
		r.plan.replacements[cid] = next
	}
	var sources []string
	for cid := range r.plan.replacements {
		if len(r.session.effectLinks[cid]) != 0 {
			sources = append(sources, cid)
		}
	}
	slices.Sort(sources)
	return r.session.reconcileEffectLinks(sources, r.registry, r.effectCharacter, func(c CharacterInstance) error {
		r.plan.replacements[c.ID] = c
		return nil
	})
}

func (b *effectClockBatch) effectSourceChanges(sourceID string, source CharacterInstance) ([]CharacterInstance, error) {
	if len(b.ss.effectLinks[sourceID]) == 0 {
		return nil, nil
	}
	registry, err := b.areaRegistry()
	if err != nil {
		return nil, err
	}
	var changes []CharacterInstance
	read := func(id string) CharacterInstance {
		if id == sourceID {
			return source
		}
		return b.ss.CharacterInstances[id]
	}
	err = b.ss.reconcileEffectLinks([]string{sourceID}, registry, read, func(c CharacterInstance) error {
		next, _, err := preserveResourceCurrents(read(c.ID), registry, c, registry, "")
		if err == nil {
			changes = append(changes, next)
		}
		return err
	})
	return changes, err
}

// The clock is still advancing the source locally. Only stage its dependents.
func (b *effectClockBatch) reconcileClockSource(source CharacterInstance) (CharacterInstance, error) {
	changes, err := b.effectSourceChanges(source.ID, source)
	if err != nil {
		return source, err
	}
	for _, c := range changes {
		if c.ID == source.ID {
			source = c
		} else {
			b.stage(c)
			b.markMechanical(c.ID)
		}
	}
	return source, nil
}

func (b *effectClockBatch) reconcileEffectSource(source string) error {
	changes, err := b.effectSourceChanges(source, b.ss.CharacterInstances[source])
	if err != nil {
		return err
	}
	for _, c := range changes {
		b.stage(c)
		b.markMechanical(c.ID)
	}
	return nil
}

func (r *actionExecution) clearTimedEffects(recipient string, remove func(TimedEffect) bool) {
	c := r.effectCharacter(recipient)
	next := filterTimedEffects(c, remove)
	if len(c.TimedEffects) != len(next.TimedEffects) {
		// A later apply may write resources or materialized stats into this
		// same draft. Own those maps even when removal was the first write.
		draft := r.draft(recipient)
		draft.TimedEffects = next.TimedEffects
		r.plan.replacements[recipient] = draft
		r.effectsRemoved = true
	}
}

func (r *actionExecution) effectSource() ActionInstanceRef {
	if r.result.Source != nil {
		return *r.result.Source
	}
	return r.result.Actor
}

func (g *effectGrantPlan) parentKey() string {
	if g.actorSource {
		return "actor:" + g.parent
	}
	return g.parent
}

func (c CharacterInstance) activeEffectParent(registry EffectiveRegistry, source ActionInstanceRef, effectID string) string {
	for _, e := range c.TimedEffects {
		if e.EffectID == effectID && e.Source == source && e.Group != "" && e.activeAddressed() &&
			(!e.WhileEquipped || sourceEquipped(c, registry, source)) {
			return e.ID
		}
	}
	return ""
}

func (r *actionExecution) captureEffectParents(required map[string]bool) map[string]string {
	parents := make(map[string]string, len(required))
	for key := range required {
		parents[key] = r.effectParentIdentity(key)
	}
	return parents
}

func (r *actionExecution) effectParentIdentity(key string) string {
	source := r.effectSource()
	effectID, actor := strings.CutPrefix(key, "actor:")
	if actor {
		source = r.result.Actor
	}
	return r.effectCharacter(source.CharacterID).activeEffectParent(r.registry, source, effectID)
}

func validSavedEffectParents(plan compiledAction, p *actionProgress) bool {
	if len(p.EffectParents) != len(plan.effectParents) {
		return false
	}
	for key, id := range p.EffectParents {
		if !plan.effectParents[key] || id != "" && defs.ValidateID(id) != nil {
			return false
		}
	}
	return true
}

// Only a unique captured parent can invalidate the whole request. Alternative
// grants verify their own parent when the corresponding outcome is selected.
func (p *actionProgress) effectParentEnded(ss *Session) bool {
	if len(p.EffectParents) != 1 {
		return false
	}
	for key, id := range p.EffectParents {
		effectID, actor := strings.CutPrefix(key, "actor:")
		source := ActionInstanceRef{CharacterID: p.Request.CharacterID}
		if !actor {
			source.ItemID = p.Request.SourceID
		}
		registry := EffectiveRegistry{Presets: ss.Ruleset.Registry.Presets}
		return id != "" && id != ss.CharacterInstances[source.CharacterID].activeEffectParent(registry, source, effectID)
	}
	return false
}

func (r *actionExecution) removeAddressedEffect(effectID string) {
	recipient := r.result.Actor
	if r.result.Target != nil {
		recipient = *r.result.Target
	}
	source := r.effectSource()
	r.clearTimedEffects(recipient.CharacterID, func(e TimedEffect) bool {
		if e.EffectID != effectID || e.Source != source || e.AreaID != "" {
			return false
		}
		if rule := r.session.movementLinkRule(e); rule != nil && rule.follow && r.request.TargetTokenID != "" {
			a := e.MovementLink
			return a.Scene == r.plan.SceneID && a.Source == r.request.ActorTokenID && a.Recipient == r.request.TargetTokenID
		}
		return true
	})
}

func (r *actionExecution) spendRollEffects(info *actionRollInfo, role string, check *pendingCheck) {
	if info == nil || r.registry.mechanics == nil || !r.registry.mechanics.spendRolls[info.kind] || len(r.session.Ruleset.actionPlans[r.request.ActionID].returns) != 0 {
		return
	}
	actor := r.result.Actor
	var target ActionInstanceRef
	if r.result.Target != nil {
		target = *r.result.Target
	}
	roller := actor
	if role == "target" {
		roller = target
	}
	spend := func(cid string, own, incoming bool) {
		r.clearTimedEffects(cid, func(e TimedEffect) bool {
			def := r.registry.mechanics.effects[e.EffectID]
			if def == nil || def.spend.kind != info.kind || !e.activeAddressed() || e.AreaID != "" {
				return false
			}
			match := own && def.spend.recipient == "roller" ||
				incoming && def.spend.recipient == "target" && (!def.spend.fromActor || e.Source == actor)
			if !match || def.spend.outcome == "" {
				return match
			}
			if check != nil {
				check.Spend = append(check.Spend, rollEffectSpend{
					Recipient: cid, TimedID: e.ID, Role: role, Outcome: def.spend.outcome,
				})
			}
			return false
		})
	}
	if roller.CharacterID != "" {
		spend(roller.CharacterID, true, role == "actor" && roller == target)
	}
	if role == "actor" && target.CharacterID != "" && target != roller {
		spend(target.CharacterID, false, true)
	}
}

func validRollEffectSpends(p *actionProgress, check *pendingCheck) bool {
	if len(check.Spend) > 3*maxTimedEffects {
		return false
	}
	for _, e := range check.Spend {
		if e.Recipient == "" || e.Recipient != p.checkCharacter("actor") && e.Recipient != p.checkCharacter("target") ||
			defs.ValidateID(e.TimedID) != nil || e.Role != "actor" && e.Role != "target" ||
			e.Outcome != "success" && e.Outcome != "failure" {
			return false
		}
	}
	return true
}

func (r *actionExecution) spendCheckEffects(check *pendingCheck, winner string) {
	var recipients map[string]map[string]bool
	for _, e := range check.Spend {
		if (e.Role == winner) == (e.Outcome == "success") {
			if recipients == nil {
				recipients = map[string]map[string]bool{}
			}
			if recipients[e.Recipient] == nil {
				recipients[e.Recipient] = map[string]bool{}
			}
			recipients[e.Recipient][e.TimedID] = true
		}
	}
	for cid, ids := range recipients {
		r.clearTimedEffects(cid, func(saved TimedEffect) bool {
			return ids[saved.ID] && saved.activeAddressed()
		})
	}
}

func validateEffectParent(e TimedEffect, c CharacterInstance, registry EffectiveRegistry) error {
	def := registry.Effects[e.EffectID]
	if a := e.MovementLink; a != nil && (a.ElementID != "" && (defs.ValidateID(a.ElementID) != nil || a.AreaID != "") || a.Source == a.Recipient || e.Source.CharacterID == e.Recipient || a.AreaID != "" && defs.ValidateID(a.AreaID) != nil ||
		defs.ValidateID(a.Scene) != nil || defs.ValidateID(a.Source) != nil || defs.ValidateID(a.Recipient) != nil) {
		return fmt.Errorf("invalid movement link on %q", c.ID)
	}
	if (e.trackedLink() && (e.AreaID != "" || e.OriginAreaID != "")) ||
		def.Values()["kind"] == "periodic" && (e.Group != "" || e.ParentID != "" || e.WhileEquipped) ||
		e.Group != "" && (defs.ValidateID(e.Group) != nil || e.ParentID != "") ||
		e.ParentID != "" && defs.ValidateID(e.ParentID) != nil ||
		e.WhileEquipped && e.Source.ItemID == "" {
		return fmt.Errorf("invalid effect lifecycle on %q", c.ID)
	}
	return nil
}

func validateEffectReference(ref string, s RulesetSnapshot) error {
	if err := s.validateV04Reference("effect", ref); err != nil {
		return err
	}
	f := s.Registry.Effects[effectReferenceID(ref)].Values()
	if !effectAllowsApplication(f, "action") || f["kind"] == "periodic" {
		return fmt.Errorf("%s must be an action modifier effect", ref)
	}
	return nil
}

func compileEffectGrant(g map[string]any, duration, when *Expression) *effectGrantPlan {
	group, _ := g["group"].(string)
	parent, _ := g["parent"].(string)
	plan := &effectGrantPlan{
		effectID: effectReferenceID(g["effect"].(string)), duration: duration, when: when, group: group,
		parent: effectReferenceID(parent), actorSource: g["source"] == "actor", whileEquipped: g["while_equipped"] == true,
	}
	if g["expires"] != nil {
		plan.deadline, _ = parseEffectDeadline(g["expires"])
	}
	if g["clock"] != nil {
		plan.clock, _ = parseEffectDeadline(g["clock"])
	}
	return plan
}

func validateEffectGrant(g map[string]any, s RulesetSnapshot) error {
	if err := defs.CheckStepFields(g, "effect duration expires clock when group parent source while_equipped"); err != nil {
		return err
	}
	if _, err := rulesource.String(g, "when", false); err != nil {
		return err
	}
	ref, _ := g["effect"].(string)
	if raw, ok := g["clock"]; ok {
		clock, err := parseEffectDeadline(raw)
		if err != nil || clock.event != "" || clock.skipCurrent || g["expires"] != nil {
			return fmt.Errorf("grant.clock requires duration and a turn or round boundary without skip_current")
		}
		if s.Registry.Effects[effectReferenceID(ref)].Values()["tick_at"] == "immediate" {
			return fmt.Errorf("grant.clock cannot be combined with immediate ticks")
		}
	}
	if raw, ok := g["expires"]; ok {
		if g["duration"] != nil {
			return fmt.Errorf("grant requires either duration or expires")
		}
		deadline, err := parseEffectDeadline(raw)
		if err != nil {
			return err
		}
		if deadline.event != "" && s.Events[deadline.event] == nil {
			return fmt.Errorf("unknown event %q", deadline.event)
		}
		if err := validateEffectReference(ref, s); err != nil {
			return err
		}
	} else if _, err := grantDurationExpression(g["duration"]); err != nil {
		return err
	}
	if raw, ok := g["group"]; ok {
		group, _ := raw.(string)
		if defs.ValidateID(group) != nil || g["parent"] != nil {
			return fmt.Errorf("grant.group requires a valid key and cannot be combined with parent")
		}
	}
	if raw, ok := g["parent"]; ok {
		parent, _ := raw.(string)
		if parent == ref || validateEffectReference(parent, s) != nil {
			return fmt.Errorf("grant.parent requires a different action modifier effect")
		}
	}
	if raw, ok := g["source"]; ok && (raw != "actor" || g["while_equipped"] == true) {
		return fmt.Errorf("grant.source must be actor, without while_equipped")
	}
	if raw, ok := g["while_equipped"]; ok && raw != true {
		return fmt.Errorf("grant.while_equipped must be true when specified")
	}
	if g["group"] != nil || g["parent"] != nil || g["while_equipped"] != nil {
		return validateEffectReference(ref, s)
	}
	return nil
}

func removeEffectFields(raw any) (string, bool, error) {
	if ref, ok := raw.(string); ok {
		return ref, false, nil
	}
	fields, ok := raw.(map[string]any)
	if !ok {
		return "", false, fmt.Errorf("remove_effect requires an effect reference")
	}
	if err := defs.CheckStepFields(fields, "effect from_link from_any"); err != nil {
		return "", false, err
	}
	ref, ok := fields["effect"].(string)
	if !ok || !(fields["from_link"] == true && fields["from_any"] == nil || fields["from_any"] == true && fields["from_link"] == nil) {
		return "", false, fmt.Errorf("remove_effect table requires effect and either from_link or from_any")
	}
	return ref, fields["from_link"] == true, nil
}

func parseRemoveEffect(raw any, s RulesetSnapshot) (string, error) {
	ref, linked, err := removeEffectFields(raw)
	if err != nil {
		return "", err
	}
	if err := s.validateV04Reference("effect", ref); err != nil {
		return "", err
	}
	effectID := effectReferenceID(ref)
	if linked {
		rule, err := parseMovementLink(s.Registry.Effects[effectID].Values()["movement_link"])
		if err != nil || !rule.follow {
			return "", fmt.Errorf("remove_effect.from_link requires a following effect")
		}
	}
	return effectID, nil
}
