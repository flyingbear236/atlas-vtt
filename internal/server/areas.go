package server

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

// Zone modifiers are represented by ordinary non-expiring timed grants, owned
// by the zone rather than the personal clock. Reconcile only after a scene
// revision, zone change, or clock transition, not on every rendered frame.
func (b *effectClockBatch) areaStage(scene *Scene, areas []AreaEffect) {
	if b.areaBefore == nil {
		b.areaBefore = map[*Scene][]AreaEffect{}
	}
	if _, ok := b.areaBefore[scene]; !ok {
		b.areaBefore[scene] = scene.Areas
	}
	delete(b.contactsOnly, scene)
	scene.nextAreaClock = time.Time{}
	scene.Areas = areas
}

func (b *effectClockBatch) hasChanges() bool { return len(b.changed) > 0 || len(b.areaBefore) > 0 }

func (b *effectClockBatch) areaRegistry() (EffectiveRegistry, error) {
	if b.registry.Stats == nil {
		r, err := rollRegistry(b.ss)
		if err != nil {
			return r, err
		}
		b.registry = r
	}
	return b.registry, nil
}

func (b *effectClockBatch) markMechanical(cid string) {
	if b.mechanical == nil {
		b.mechanical = map[string]bool{}
	}
	b.mechanical[cid] = false
}

func (b *effectClockBatch) areaRecipients(a AreaEffect, scene *Scene, only string) []string {
	if a.Aura != nil {
		if !a.Aura.active(b.ss.CombatSceneID == scene.ID) {
			return nil
		}
		if only == "" {
			return a.auraRecipients()
		}
		if a.Aura.hasTrigger("inside") && !a.Aura.periodicInside() && a.Aura.Contacts[only].Inside {
			return []string{only}
		}
		return nil
	}
	var recipients []string
	if only != "" {
		for ref := range b.ss.characterReferences[only] {
			if ref.SceneID == scene.ID {
				if token := scene.tokenAt(ref.TokenID, b.clockTime); token.ID != "" && a.contains(scene, token, b.ss.Ruleset.obstaclePlan) {
					recipients = []string{only}
					break
				}
			}
		}
	} else {
		recipients = a.recipientsAt(scene, b.clockTime, b.ss.Ruleset.obstaclePlan)
	}
	return recipients
}

func (b *effectClockBatch) tickArea(scene *Scene, a AreaEffect, recipients []string) error {
	if b.ss.sceneMode(scene.ID) == frozenTime {
		return nil
	}
	if scene.ID != b.ss.CombatSceneID && b.ss.CombatSceneID != "" {
		recipients = slices.DeleteFunc(recipients, b.ss.inBattle)
	}
	if err := b.areaTickRecipients(scene, a, recipients); err != nil {
		return err
	}
	if scene.NPCBehavior != nil && scene.npcPause(b.ss) == "" && len(recipients) > 0 && b.registry.mechanics.effects[a.EffectID].threat {
		def := b.registry.mechanics.effects[a.EffectID]
		for _, cid := range recipients {
			if def.blockedBy == "" || !b.ss.CharacterInstances[cid].hasAddressedEffect(def.blockedBy, a.Source) {
				b.npcThreats.area(b.ss, scene, a, cid, b.clockTime)
			}
		}
	}
	return nil
}

func (b *effectClockBatch) areaTickRecipients(scene *Scene, a AreaEffect, recipients []string) error {
	if len(recipients) == 0 {
		return nil
	}
	if len(recipients) > maxAreaRecipients {
		return fmt.Errorf("too many recipients in area")
	}
	r, err := b.areaRegistry()
	if err != nil {
		return err
	}
	def := r.mechanics.effects[a.EffectID]
	if def == nil || def.periodic == nil {
		return fmt.Errorf("invalid periodic area")
	}
	// A failed recipient must not leave the other recipients partially updated.
	priorLosses := len(b.npcLosses)
	next := make([]CharacterInstance, 0, len(recipients))
	var ended []string
	for _, cid := range recipients {
		if !b.ss.acceptsSpatial(scene, cid) {
			continue
		}
		c, ok := b.ss.CharacterInstances[cid]
		if !ok || c.hasAddressedEffect(def.blockedBy, a.Source) {
			continue
		}
		updated, changes, err := periodicWriteChanges(b.ss, r, c, a.timed(cid, -1), def.periodic)
		if err != nil {
			b.npcLosses = b.npcLosses[:priorLosses]
			return err
		}
		if b.ss.npcRecording != nil {
			b.recordNPCTick(a.ID, changes)
		}
		if len(updated.TimedEffects) < len(c.TimedEffects) && len(b.ss.effectLinks[cid]) != 0 {
			ended = append(ended, cid)
		}
		next = append(next, updated)
	}
	if len(ended) != 0 {
		// A linked recipient may have taken damage in this same tick.
		// Reconcile against its draft before publishing any of the writes.
		indices := make(map[string]int, len(next))
		for i := range next {
			indices[next[i].ID] = i
		}
		read := func(id string) CharacterInstance {
			if i, ok := indices[id]; ok {
				return next[i]
			}
			return b.ss.CharacterInstances[id]
		}
		err = b.ss.reconcileEffectLinks(ended, r, read, func(c CharacterInstance) error {
			c, _, err := preserveResourceCurrents(read(c.ID), r, c, r, "")
			if err != nil {
				return err
			}
			if i, ok := indices[c.ID]; ok {
				next[i] = c
			} else {
				indices[c.ID] = len(next)
				next = append(next, c)
			}
			return nil
		})
		if err != nil {
			b.npcLosses = b.npcLosses[:priorLosses]
			return err
		}
	}
	for _, c := range next {
		b.stage(c)
		b.markMechanical(c.ID)
	}
	return nil
}

// All updates belong to the same batch as personal clocks. A delayed wake is
// bounded to 32 intervals; like the existing clock, restart does not catch up.
func (b *effectClockBatch) advanceAreasReal(now time.Time, reset, force bool) error {
	if b.ss.EffectTimeDisabled {
		return nil
	}
	var activeScenes []string
	for sid, scene := range b.ss.realScenes() {
		if !force && !reset && now.Before(scene.nextAreaClock) {
			continue
		}
		if b.ss.sceneMode(sid) == realTime && (b.onlyScenes == nil || b.onlyScenes[sid]) && len(scene.Areas) > 0 {
			activeScenes = append(activeScenes, sid)
		}
	}
	slices.Sort(activeScenes)
	for _, sid := range activeScenes {
		scene := b.ss.Scenes[sid]
		var next []AreaEffect
		// Cache a conservative lower bound only for an unchanged area set.
		// Edits, contacts, rollback and clock rebasing invalidate it.
		checkAt := now.Add(6 * time.Second)
		changed := false
		for _, original := range scene.Areas {
			a := original
			if a.Paused {
				next = append(next, a)
				continue
			}
			if a.anchor.IsZero() {
				a.anchor = now
			}
			def := b.ss.Ruleset.Registry.mechanics.effects[a.EffectID]
			if a.Aura != nil && a.Aura.Action != "" {
				def = &compiledEffect{}
			}
			if def == nil {
				return fmt.Errorf("unknown area effect")
			}
			interval := def.interval(b.ss.realInterval())
			periodic := def.periodic != nil && !a.immediate(def) && (a.Aura == nil || a.Aura.hasTrigger("inside") && !a.Aura.periodicInside())
			// A sleeping aura has no historical recipients. Its first
			// contact rebases the phase, including after a long idle period.
			empty := periodic && a.Aura != nil && a.RemainingMS < 0 && len(a.Aura.Contacts) == 0
			if empty && !force && !reset {
				next = append(next, a)
				continue
			}
			insideTicks := a.Aura != nil && a.Aura.periodicInside() && a.Aura.active(false)
			elapsed := max(int64(0), now.Sub(a.anchor).Milliseconds())
			if force && !reset && elapsed == 0 && !original.anchor.IsZero() {
				next = append(next, a)
				continue
			}
			due := a.RemainingMS
			if periodic && (due < 0 || interval-a.ProgressMS < due) {
				due = interval - a.ProgressMS
			}
			if insideTicks {
				if nextTick := a.Aura.nextInsideTick(); nextTick >= 0 {
					untilTick := max(int64(0), nextTick-a.Aura.ElapsedMS)
					if due < 0 || untilTick < due {
						due = untilTick
					}
					// Bound a delayed wake without changing the phase of other contacts.
					if cutoff := untilTick + 31*a.Aura.IntervalMS; elapsed > cutoff && (a.RemainingMS < 0 || a.RemainingMS > cutoff) {
						if reset {
							return fmt.Errorf("обрабатываются пропущенные интервалы ауры")
						}
						elapsed = cutoff
						b.backlog = true
					}
				}
			}
			cooldowns := a.Aura != nil && !a.Aura.periodicInside() && a.Aura.IntervalMS > 0 && len(a.Aura.Contacts) > 0
			if !reset && !force && (due < 0 || elapsed < due) && (a.RemainingMS < 0 && !periodic && !cooldowns || elapsed < 6000) {
				if a.RemainingMS >= 0 || periodic || cooldowns {
					if due < 0 || due > 6000 {
						due = 6000
					}
				}
				if deadline := a.anchor.Add(time.Duration(due) * time.Millisecond); due >= 0 && deadline.Before(checkAt) {
					checkAt = deadline
				}
				if a.anchor != original.anchor {
					changed = true
				}
				next = append(next, a)
				continue
			}
			if periodic && !empty && elapsed > 32*interval && (a.RemainingMS < 0 || a.RemainingMS > 32*interval) {
				if reset {
					return fmt.Errorf("обрабатываются пропущенные интервалы областей")
				}
				elapsed = 32 * interval
				b.backlog = true
			}
			debit := elapsed
			if a.RemainingMS >= 0 {
				debit = min(debit, a.RemainingMS)
			}
			if periodic {
				ticks := (a.ProgressMS + debit) / interval
				var recipients []string
				if ticks > 0 {
					recipients = b.areaRecipients(a, scene, "")
				}
				for i := int64(0); i < ticks && len(recipients) > 0; i++ {
					if err := b.tickArea(scene, a, recipients); err != nil {
						a.Paused = true
						b.areaMembershipChanged = true
						break
					}
				}
				if a.Paused {
					changed = true
					next = append(next, a)
					continue
				}
				a.ProgressMS = (a.ProgressMS + debit) % interval
			}
			if a.Aura != nil && a.Aura.IntervalMS > 0 {
				r := *a.Aura
				r.ElapsedMS += debit
				if insideTicks {
					if err := b.tickInsideAura(scene, a, &r, r.ElapsedMS, false); err != nil {
						a.Paused = true
						b.areaMembershipChanged = true
					}
				}
				// Cooldowns can expire even if nobody moves near this source again.
				cloned := false
				for cid, c := range r.Contacts {
					if !c.keep(r.auraRule, r.ElapsedMS, false, "", "") {
						if !cloned {
							r.Contacts = maps.Clone(r.Contacts)
							cloned = true
						}
						delete(r.Contacts, cid)
					}
				}
				a.Aura = &r
			}
			if a.RemainingMS >= 0 {
				a.RemainingMS -= debit
			}
			a.anchor = a.anchor.Add(time.Duration(debit) * time.Millisecond)
			if reset {
				if def.tickIntervalMS == 0 {
					a.ProgressMS = 0
				}
				a.anchor = now
			}
			changed = true
			if a.RemainingMS != 0 {
				next = append(next, a)
			} else {
				b.areaMembershipChanged = true
			}
		}
		if changed {
			b.areaStage(scene, next)
		} else if b.ss.sim != nil {
			scene.nextAreaClock = checkAt
		}
	}
	return nil
}

func (b *effectClockBatch) areaCombatTurn(scene *Scene, cid string, span int64) error {
	return b.areaCombatTurnPhase(scene, cid, span, false)
}

func (b *effectClockBatch) areaCombatTurnPhase(scene *Scene, cid string, span int64, start bool) error {
	if b.ss.sim != nil && b.ss.sceneMode(scene.ID) != turnTime || b.ss.EffectTimeDisabled || span <= 0 {
		return nil
	}
	var next []AreaEffect
	for i, a := range scene.Areas {
		def := b.ss.Ruleset.Registry.mechanics.effects[a.EffectID]
		phase := "turn_end"
		if start {
			phase = "turn_start"
		}
		if (a.Aura == nil || a.Aura.active(true) && a.Aura.hasTrigger("inside") && !a.Aura.periodicInside()) && !a.Paused && def != nil && def.periodic != nil && a.timedPhase(def, phase) {
			debit := span
			if a.RemainingMS >= 0 {
				debit = min(debit, a.RemainingMS)
			}
			ticks := (a.ProgressMS + debit) / def.interval(span)
			if ticks == 0 {
				continue
			}
			recipients := b.areaRecipients(a, scene, cid)
			if len(recipients) == 0 {
				continue
			}
			if err := b.reserveCombatTicks(ticks); err != nil {
				return err
			}
			for tick := int64(0); tick < ticks; tick++ {
				if err := b.areaTickRecipients(scene, a, recipients); err != nil {
					if next == nil {
						next = slices.Clone(scene.Areas)
					}
					next[i].Paused = true
					b.areaMembershipChanged = true
					break
				}
			}
		}
	}
	if next != nil {
		b.areaStage(scene, next)
	}
	return nil
}

func (b *effectClockBatch) areaCombatRound(scene *Scene, span int64) error {
	if b.ss.sim != nil && b.ss.sceneMode(scene.ID) != turnTime || b.ss.EffectTimeDisabled || len(scene.Areas) == 0 || span <= 0 {
		return nil
	}
	next := make([]AreaEffect, 0, len(scene.Areas))
	changed := false
	for _, a := range scene.Areas {
		if a.Aura != nil && a.Aura.active(true) && !a.Paused {
			debit := span
			if a.RemainingMS >= 0 {
				debit = min(debit, a.RemainingMS)
				a.RemainingMS -= debit
				changed = true
			}
			if a.Aura.IntervalMS > 0 {
				r := *a.Aura
				r.ElapsedMS += debit
				if r.periodicInside() {
					if err := b.tickInsideAura(scene, a, &r, r.ElapsedMS, true); err != nil {
						return err
					}
				}
				a.Aura = &r
				changed = true
			}
		} else if a.Aura == nil && !a.Paused {
			debit := span
			if a.RemainingMS >= 0 {
				debit = min(debit, a.RemainingMS)
				a.RemainingMS -= debit
				changed = true
			}
			if d := b.ss.Ruleset.Registry.mechanics.effects[a.EffectID]; d != nil && d.periodic != nil && !a.immediate(d) && d.tickIntervalMS > 0 {
				progress := (a.ProgressMS + debit) % d.tickIntervalMS
				if progress != a.ProgressMS {
					a.ProgressMS = progress
					changed = true
				}
			}
		}
		if a.RemainingMS != 0 {
			next = append(next, a)
		} else {
			b.areaMembershipChanged = true
			changed = true
		}
	}
	if changed {
		b.areaStage(scene, next)
	}
	return nil
}

func (b *effectClockBatch) resetAreaAnchors(now time.Time, only *Scene) {
	for _, scene := range b.ss.Scenes {
		if only != nil && scene != only {
			continue
		}
		if len(scene.Areas) == 0 {
			continue
		}
		next := slices.Clone(scene.Areas)
		for i := range next {
			next[i].anchor = now
			if d := b.ss.Ruleset.Registry.mechanics.effects[next[i].EffectID]; d == nil || d.tickIntervalMS == 0 {
				next[i].ProgressMS = 0
			}
		}
		b.areaStage(scene, next)
	}
}

func (b *effectClockBatch) reconcileEditedArea(scene *Scene, a AreaEffect, removed bool) error {
	if a.Aura != nil || b.ss.areaModifiersDirty {
		return b.reconcileAreaModifiers(true)
	}
	scope := map[string]bool{}
	for cid := range b.ss.timedRecipients {
		for _, e := range b.ss.CharacterInstances[cid].TimedEffects {
			if e.AreaID == a.ID {
				scope[cid] = true
				break
			}
		}
	}
	if !removed {
		for _, cid := range a.recipientsAt(scene, b.clockTime, b.ss.Ruleset.obstaclePlan) {
			scope[cid] = true
		}
	}
	return b.reconcileAreaScope(true, scope)
}

func (b *effectClockBatch) reconcilePointAuraEdit(scene *Scene, i int, before AreaEffect) error {
	a := scene.Areas[i]
	scope := map[string]bool{}
	for cid, contact := range before.Aura.Contacts {
		if contact.Inside {
			scope[cid] = true
		}
	}
	if b.reconcileAuraBinding(scene, i) {
		a = scene.Areas[i]
		inCombat := b.ss.CombatSceneID == scene.ID
		events := b.ss.appendAuraEventsAt(nil, scene, a, nil, "placement", b.clockTime, inCombat)
		sortAuraEvents(events)
		// Editing the map moves no token. Resolve automatic contacts at
		// the destination and preserve the ordinary manual check policies.
		apply := a.Center != before.Center && (!inCombat || a.Aura.Combat == "auto" || a.Aura.Action == "")
		for _, event := range events {
			scope[event.Target.CharacterInstanceID] = true
			if _, err := b.acceptAuraContact(scene, event, apply); err != nil {
				return err
			}
		}
	} else if err := b.releaseRemovedCenters(); err != nil {
		return err
	}
	return b.reconcileAreaScope(true, scope)
}

// Membership is computed from authoritative token centers and deduplicated
// across aliases. The persisted grants are removed when the zone disappears.
// A single pass only runs when a scene revision or a zone changes; the regular
// scheduler calls it under the same server lock as actions and movement.
func (b *effectClockBatch) reconcileAreaModifiers(force bool) error {
	if err := b.reconcileAreaScope(force, nil); err != nil {
		return err
	}
	return b.flushAreaParents()
}

// Scope is safe when all other characters retain their current memberships.
// Count their existing grants toward the same limits as a full reconciliation.
func (b *effectClockBatch) reconcileAreaScope(force bool, scope map[string]bool) error {
	ss := b.ss
	if ss.areaModifiersDirty {
		scope = nil
	}
	if !force && (!ss.areaModifiersDirty || b.areaReconciled) {
		return nil
	}
	if !b.sweeping && scope == nil {
		if err := b.reconcileAuras(); err != nil {
			return err
		}
		if err := b.releaseRemovedCenters(); err != nil {
			return err
		}
	}
	desired := map[string]map[string]AreaEffect{}
	var threatScenes map[string]*Scene
	live := map[string]AreaEffect{}
	sources := map[string]*Scene{}
	// Count personal grants first. Pause a zone as a unit if membership would
	// exceed the limits, rather than blocking all campaign clocks indefinitely.
	personal := map[string]int{}
	retained := map[string]map[string]bool{}
	total := 0
	candidates := map[string]bool{}
	fixed := map[string]int{}
	countExisting := func(cid string) {
		if scope == nil || scope[cid] {
			candidates[cid] = true
			return
		}
		effects := ss.CharacterInstances[cid].TimedEffects
		total += len(effects)
		for _, e := range effects {
			if e.AreaID != "" {
				fixed[e.AreaID]++
			}
		}
	}
	scenes := ss.Scenes
	if scope != nil && ss.sim != nil {
		total = ss.effectTotal(b.changed)
		// During a sweep the token stays on its scene. Only scenes with
		// another representation of the same instance can affect ownership.
		if b.sweeping {
			scenes = map[string]*Scene{}
		}
		for cid := range scope {
			candidates[cid] = true
			total -= len(ss.CharacterInstances[cid].TimedEffects)
			if b.sweeping {
				for ref := range ss.characterReferences[cid] {
					if sc := ss.Scenes[ref.SceneID]; sc != nil {
						scenes[ref.SceneID] = sc
					}
				}
			}
		}
		for _, sc := range scenes {
			for _, a := range sc.Areas {
				fixed[a.ID] = len(ss.sim.holders[a.ID])
			}
		}
		for cid := range scope {
			for _, id := range ss.sim.links[cid] {
				fixed[id]--
			}
		}
		for cid := range b.changed {
			if scope[cid] {
				continue
			}
			for _, id := range ss.sim.links[cid] {
				fixed[id]--
			}
			for _, e := range ss.CharacterInstances[cid].TimedEffects {
				if e.AreaID != "" {
					fixed[e.AreaID]++
				}
			}
		}
	} else {
		for cid := range ss.timedRecipients {
			countExisting(cid)
		}
		for cid := range b.changed {
			if !ss.timedRecipients[cid] {
				countExisting(cid)
			}
		}
		for cid := range scope {
			candidates[cid] = true
		}
	}
	for _, scene := range scenes {
		for _, a := range scene.Areas {
			if !a.Paused {
				live[a.ID] = a
				sources[a.ID] = scene
			}
		}
	}
	now := b.clockTime
	if now.IsZero() {
		now = time.Now()
	}
	detach := func(e TimedEffect) (TimedEffect, bool) {
		a, ok := live[e.AreaID]
		if !ok || !a.RetainOnExit || e.dormant || !ss.acceptsSpatial(sources[a.ID], e.Recipient) {
			return e, false
		}
		d := ss.Ruleset.Registry.mechanics.effects[e.EffectID]
		if d == nil || d.blockedBy != "" && ss.CharacterInstances[e.Recipient].hasAddressedEffect(d.blockedBy, a.Source) ||
			d.periodic != nil && (a.immediate(d) || ss.EffectTimeDisabled) {
			return e, false
		}
		remaining := a.RemainingMS
		if ss.sceneMode(sources[a.ID].ID) == realTime && !ss.EffectTimeDisabled && remaining >= 0 && !a.anchor.IsZero() {
			remaining = max(int64(0), remaining-max(int64(0), now.Sub(a.anchor).Milliseconds()))
		}
		if remaining == 0 {
			return e, false
		}
		e.dormant = false
		e.OriginAreaID = e.AreaID
		e.AreaID = ""
		e.RemainingMS = remaining
		e.anchor = now
		if ss.EffectTimeDisabled {
			e.RemainingMS = 0
			e.Permanent = true
		}
		return e, true
	}
	for cid := range candidates {
		for _, e := range ss.CharacterInstances[cid].TimedEffects {
			origin := e.OriginAreaID
			if e.AreaID != "" {
				if _, ok := detach(e); !ok {
					continue
				}
				origin = e.AreaID
			}
			personal[cid]++
			total++
			if origin != "" {
				if retained[cid] == nil {
					retained[cid] = map[string]bool{}
				}
				retained[cid][origin] = true
			}
		}
	}
	for _, sid := range defs.SortedIDs(scenes) {
		scene := scenes[sid]
		var next []AreaEffect
		for i, a := range scene.Areas {
			def := ss.Ruleset.Registry.mechanics.effects[a.EffectID]
			if a.Paused || def == nil || a.Aura != nil && !a.Aura.active(ss.CombatSceneID == scene.ID) {
				continue
			}
			live[a.ID] = a
			var recipients []string
			if scope == nil {
				recipients = a.recipientsAt(scene, b.clockTime, ss.Ruleset.obstaclePlan)
			} else {
				for cid := range scope {
					if len(b.areaRecipients(a, scene, cid)) != 0 {
						recipients = append(recipients, cid)
					}
				}
			}
			if def.blockedBy != "" {
				recipients = slices.DeleteFunc(slices.Clone(recipients), func(cid string) bool {
					return ss.CharacterInstances[cid].hasAddressedEffect(def.blockedBy, a.Source)
				})
			}
			added := 0
			overflow := fixed[a.ID]+len(recipients) > maxAreaRecipients
			for _, cid := range recipients {
				if retained[cid][a.ID] {
					continue
				}
				added++
				if personal[cid] >= maxTimedEffects {
					overflow = true
					break
				}
			}
			if overflow || total+added > maxCampaignTimedEffects {
				if scope != nil {
					return b.reconcileAreaScope(force, nil)
				}
				if next == nil {
					next = slices.Clone(scene.Areas)
				}
				next[i].Paused = true
				delete(live, a.ID)
				continue
			}
			if def.threat && scene.NPCBehavior != nil && len(recipients) != 0 {
				if threatScenes == nil {
					threatScenes = make(map[string]*Scene)
				}
				threatScenes[a.ID] = scene
			}
			for _, cid := range recipients {
				if desired[cid] == nil {
					desired[cid] = map[string]AreaEffect{}
				}
				desired[cid][a.ID] = a
				if !retained[cid][a.ID] {
					personal[cid]++
					total++
				}
			}
		}
		if next != nil {
			b.areaStage(scene, next)
		}
	}
	// Existing index includes only characters with timed effects. Also consider
	// staged grants from this transaction, which are not indexed until publish.
	if total > maxCampaignTimedEffects {
		return fmt.Errorf("Превышен лимит эффектов кампании")
	}
	for cid := range desired {
		candidates[cid] = true
	}
	if len(candidates) == 0 {
		b.areaReconciled = b.areaReconciled || !b.sweeping
		b.areaMembershipChanged = false
		return nil
	}
	r, err := b.areaRegistry()
	if err != nil {
		return err
	}
	for _, cid := range defs.SortedIDs(candidates) {
		old, ok := ss.CharacterInstances[cid]
		if !ok {
			continue
		}
		want := desired[cid]
		// Usually one mover crossed a boundary. Leave every other character's
		// inventory, resources and effect slice alone until the first edit.
		var kept []TimedEffect
		copyPrefix := func(n int) {
			if kept == nil {
				kept = make([]TimedEffect, n, len(old.TimedEffects)+len(want))
				copy(kept, old.TimedEffects[:n])
			}
		}
		var boundary AreaEffect
		entering := false
		for i, e := range old.TimedEffects {
			if e.AreaID == "" {
				// Re-entry restores zone ownership rather than stacking a second grant.
				if a, ok := want[e.OriginAreaID]; ok {
					if !ss.acceptsSpatial(sources[a.ID], cid) {
						// Contact through a suppressed alias cannot consume or
						// reset the existing personal effect.
						delete(want, a.ID)
						if kept != nil {
							kept = append(kept, e)
						}
						continue
					}
					copyPrefix(i)
					e.AreaID = a.ID
					e.dormant = !ss.acceptsSpatial(sources[a.ID], cid)
					e.OriginAreaID = ""
					e.RemainingMS = -1
					e.ProgressMS = 0
					e.Permanent = false
					e.TickAt = a.TickAt
					delete(want, a.ID)
				}
			} else if _, ok := want[e.AreaID]; ok {
				off := !ss.acceptsSpatial(sources[e.AreaID], cid)
				if off != e.dormant {
					copyPrefix(i)
					e.dormant = off
				}
				delete(want, e.AreaID)
			} else {
				copyPrefix(i)
				boundary = live[e.AreaID]
				if detached, ok := detach(e); ok {
					kept = append(kept, detached)
				}
				continue
			}
			if kept != nil {
				kept = append(kept, e)
			}
		}
		if kept == nil && len(want) == 0 {
			continue
		}
		copyPrefix(len(old.TimedEffects))
		var entryTicks []TimedEffect
		added := defs.SortedIDs(want)
		for _, aid := range added {
			a := want[aid]
			boundary, entering = a, true
			e := a.timed(cid, -1)
			e.AreaID = a.ID
			e.dormant = !ss.acceptsSpatial(sources[a.ID], cid)
			if d := r.mechanics.effects[a.EffectID]; !e.dormant && d != nil && d.periodic != nil && (a.immediate(d) || ss.EffectTimeDisabled) {
				entryTicks = append(entryTicks, e)
			}
			kept = append(kept, e)
		}
		c := cloneCharacterInstance(old)
		c.TimedEffects = kept
		if err := b.stageAreaGrants(old, c, r, entryTicks, live); err != nil {
			return err
		}
		for _, aid := range added {
			if scene := threatScenes[aid]; scene != nil && ss.acceptsSpatial(scene, cid) {
				b.npcThreats.area(ss, scene, want[aid], cid, b.clockTime)
			}
		}
		if b.realtime != nil && boundary.ID != "" && len(entryTicks) == 0 {
			b.captureAreaImpact(boundary, cid, entering)
		}
	}
	b.areaReconciled = b.areaReconciled || !b.sweeping
	b.areaMembershipChanged = false
	return nil
}

func (b *effectClockBatch) stageAreaGrants(old, c CharacterInstance, r EffectiveRegistry, entryTicks []TimedEffect, live map[string]AreaEffect) error {
	next, _, err := preserveResourceCurrents(old, r, c, r, "")
	if err != nil {
		return err
	}
	for _, e := range entryTicks {
		var changes []ActionChange
		next, changes, err = periodicWriteChanges(b.ss, r, next, e, r.mechanics.effects[e.EffectID].periodic)
		if err != nil {
			return err
		}
		if b.ss.npcRecording != nil {
			b.recordNPCTick(e.AreaID, changes)
		}
		if b.realtime != nil && live != nil {
			b.stage(next)
			b.captureAreaImpact(live[e.AreaID], c.ID, true)
		}
	}
	if err := ValidateCharacterInstance(next, r); err != nil {
		return err
	}
	b.stage(next)
	b.markMechanical(c.ID)
	if len(next.TimedEffects) < len(c.TimedEffects) {
		return b.reconcileEffectSource(c.ID)
	}
	return nil
}

// A realtime sample can cross a small area completely between clock ticks.
func (ss *Session) realtimeAreaEntries(scene *Scene, old, next Token) (bool, []AreaEffect) {
	if old.CharacterInstanceID == "" || old.FloorID == next.FloorID && old.X == next.X && old.Y == next.Y ||
		len(scene.Areas) == 0 || ss.Ruleset.Registry.mechanics == nil {
		return false, nil
	}
	scale := scene.MapTools.Calibration.MetersPerUnit
	if scale <= 0 {
		return false, nil
	}
	from, to := geom.ScenePoint{X: old.X, Y: old.Y}, geom.ScenePoint{X: next.X, Y: next.Y}
	bounds := segmentBounds(from, to)
	var boundary bool
	var transit []AreaEffect
	for _, area := range scene.Areas {
		if area.Aura != nil || area.Paused || area.FloorID != old.FloorID && area.FloorID != next.FloorID {
			continue
		}
		radius := (area.extent(area.RadiusMeters) + 1e-9) / scale
		if !circleBounds(area.Center, radius).Intersects(bounds) {
			continue
		}
		def := ss.Ruleset.Registry.mechanics.effects[area.EffectID]
		if def == nil {
			continue
		}
		before := area.contains(scene, old, ss.Ruleset.obstaclePlan)
		after := area.contains(scene, next, ss.Ruleset.obstaclePlan)
		boundary = boundary || before != after
		// In combat a complete transit is governed by crossing_effects.
		if ss.CombatSceneID != scene.ID && !before && !after && area.FloorID == old.FloorID && old.FloorID == next.FloorID &&
			def.periodic != nil && (area.immediate(def) || ss.EffectTimeDisabled) &&
			areaIntersectsAction(area, scene, ss.Ruleset.obstaclePlan, from, to) {
			transit = append(transit, area)
		}
	}
	return boundary, transit
}

// Temporarily expose the accepted destination to the existing membership
// reconciliation. The caller publishes the token and effects together.
func (b *effectClockBatch) reconcileRealtimeMove(scene *Scene, old, next Token, boundary bool, transit []AreaEffect) error {
	for _, a := range transit {
		cid := old.CharacterInstanceID
		if !b.ss.acceptsSpatial(scene, cid) || len(b.areaRecipients(a, scene, cid)) != 0 {
			continue
		}
		if err := b.areaTickRecipients(scene, a, []string{cid}); err != nil {
			return err
		}
		if b.registry.mechanics.effects[a.EffectID].threat {
			b.npcThreats.add(b.ss, scene, old, a.Center, b.clockTime)
		}
		b.captureAreaImpact(a, cid, true)
	}
	if !boundary {
		return nil
	}
	return b.reconcileTokenPose(scene, next, true)
}

// Administrative changes and transitions compare endpoints. Make the same
// draft visible to the spatial index and the normal action target resolver.
func (b *effectClockBatch) reconcileTokenPose(scene *Scene, next Token, present bool) error {
	return b.withTokenPose(scene, next, present, func(original Token) error {
		if present && b.sweeping && next.CharacterInstanceID != "" && next.CharacterInstanceID == original.CharacterInstanceID && !b.areaMembershipChanged {
			return b.reconcileAreaScope(true, map[string]bool{next.CharacterInstanceID: true})
		}
		return b.reconcileAreaModifiers(true)
	})
}

func (b *effectClockBatch) withTokenPose(scene *Scene, next Token, present bool, reconcile func(Token) error) error {
	runtime := scene.ensureRuntime()
	original, exists := scene.Tokens[next.ID]
	if exists {
		runtime.remove(original)
		delete(scene.Tokens, original.ID)
	}
	if present {
		scene.Tokens[next.ID] = next
		runtime.add(next)
	}
	updateCharacterReference(b.ss, scene.ID, original, exists, next, present)
	defer func() {
		updateCharacterReference(b.ss, scene.ID, next, present, original, exists)
		if present {
			runtime.remove(next)
			delete(scene.Tokens, next.ID)
		}
		if exists {
			scene.Tokens[original.ID] = original
			runtime.add(original)
		}
	}()
	return reconcile(original)
}

func (ss *Session) hasAreaWork() bool {
	if ss.areaModifiersDirty {
		return true
	}
	for _, sc := range ss.realScenes() {
		if ss.sceneMode(sc.ID) == realTime && ss.areaNeedsClock(sc) {
			return true
		}
	}
	return false
}

func (s *Server) flushAreaMembership(ss *Session, now time.Time) error {
	if !ss.areaModifiersDirty {
		return nil
	}
	b := &effectClockBatch{ss: ss, clockTime: now}
	if err := b.reconcileAreaModifiers(false); err != nil {
		b.rollback()
		return err
	}
	if b.hasChanges() {
		return s.commitClockBatches(now, []*effectClockBatch{b})
	}
	ss.areaModifiersDirty = false
	return nil
}

func (ss *Session) sceneHasAreaModifiers(scene *Scene) bool {
	if ss.Ruleset.Registry.mechanics == nil {
		return false
	}
	for _, a := range scene.Areas {
		if d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]; a.Aura != nil || !a.Paused && d != nil {
			return true
		}
	}
	return false
}

// Defaults for GM-created areas are authoring metadata. An area already placed
// on a scene owns its geometry, duration and phase override independently.
type manualAreaDefaults struct {
	Aura *auraRule `json:"aura,omitempty"`
	AreaSpatial
	RadiusMeters float64 `json:"radiusMeters"`
	DurationMS   int64   `json:"durationMs"`
	Color        string  `json:"color"`
	Visible      bool    `json:"visible"`
	TickAt       string  `json:"tickAt"`
	RetainOnExit bool    `json:"retainOnExit"`
}

func readManualAreaDefaults(fields map[string]any) (manualAreaDefaults, error) {
	out := manualAreaDefaults{RadiusMeters: 3, DurationMS: 18000, Color: defaultAreaColor, Visible: true}
	raw, exists := fields["area_defaults"]
	if !exists {
		return out, nil
	}
	f, ok := raw.(map[string]any)
	if !ok {
		return out, fmt.Errorf("area_defaults must be a table")
	}
	for key, v := range f {
		if areaSpatialField(key) || key == "aura" {
			continue
		}
		valid := false
		switch key {
		case "radius_meters":
			switch n := v.(type) {
			case int64:
				out.RadiusMeters = float64(n)
				valid = true
			case float64:
				out.RadiusMeters = n
				valid = true
			}
			valid = valid && maptools.RegionNumber(out.RadiusMeters) && out.RadiusMeters > 0
		case "duration_ms":
			out.DurationMS, valid = v.(int64)
			valid = valid && (out.DurationMS == -1 || out.DurationMS > 0 && out.DurationMS <= maxTimedMS)
		case "color":
			out.Color, valid = v.(string)
			valid = valid && validAreaColor(out.Color)
		case "visible":
			out.Visible, valid = v.(bool)
		case "tick_at":
			out.TickAt, valid = v.(string)
			valid = valid && fields["kind"] == "periodic" && validEffectPhase(out.TickAt)
		case "retain_on_exit":
			out.RetainOnExit, valid = v.(bool)
		}
		if !valid {
			return out, fmt.Errorf("invalid area_defaults.%s", key)
		}
	}
	var err error
	out.AreaSpatial, err = readAreaSpatial(f)
	if err != nil {
		return out, err
	}
	out.Aura, err = readAuraRule(f)
	if err == nil && out.Aura != nil {
		if out.Aura.Action != "" {
			return out, fmt.Errorf("Для ручного размещения ауры выберите эффект")
		}
		err = out.Aura.validate(out.AreaSpatial, out.RetainOnExit, out.TickAt, fields["kind"] == "periodic")
	}
	return out, err
}

func equalAreaEffectMechanics(a, b *defs.RulesetFields) bool {
	if rulesource.EqualRulesetFields(a, b) {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	// Changes to the presentation and future placement defaults do not change
	// a running effect's evaluation or captured fields.
	x, y := maps.Clone(a.Values()), maps.Clone(b.Values())
	for _, key := range []string{"area_defaults", "name", "description", "application", "tags", "primary_tag", "preview_text", "preview_vars"} {
		delete(x, key)
		delete(y, key)
	}
	return reflect.DeepEqual(x, y)
}

// AreaSpatial is stored with each placement. Category policies belong to the
// ruleset's obstacles; a placed area only names the category it propagates as.
type AreaSpatial struct {
	CrossingEffects *[]board.CrossingEffect `json:"crossingEffects,omitempty"`
	PublicPreview   bool                    `json:"publicPreview,omitempty"`
	BlocksVision    bool                    `json:"blocksVision,omitempty"`
	Category        string                  `json:"category,omitempty"`
	IgnoreObstacles bool                    `json:"ignoreObstacles,omitempty"`
	Actions         *map[string]bool        `json:"actions,omitempty"`
	ActorEffects    *[]string               `json:"actorEffects,omitempty"`
	TargetEffects   *[]string               `json:"targetEffects,omitempty"`
}

type areaGeometryPatch struct {
	AuraDisabled *bool `json:"auraDisabled,omitempty"`
	AreaSpatial
	Center       geom.ScenePoint `json:"center"`
	RadiusMeters float64         `json:"radiusMeters"`
	Revision     uint64          `json:"revision"`
}

func (b *effectClockBatch) editAreaGeometry(scene *Scene, id, floor string, patch *areaGeometryPatch) error {
	if patch == nil || !maptools.ValidMapPoint(patch.Center) || !maptools.RegionNumber(patch.RadiusMeters) || patch.RadiusMeters <= 0 {
		return fmt.Errorf("Некорректная геометрия области")
	}
	if err := patch.AreaSpatial.validate(b.ss.Ruleset.Registry.Effects, true); err != nil {
		return err
	}
	i := slices.IndexFunc(scene.Areas, func(a AreaEffect) bool { return a.ID == id })
	if i < 0 || scene.Areas[i].FloorID != floor || scene.Areas[i].GeometryRevision != patch.Revision {
		return fmt.Errorf("Область уже изменена или находится на другом этаже")
	}
	before := scene.Areas[i]
	a := before
	a.Center, a.RadiusMeters, a.AreaSpatial = patch.Center, patch.RadiusMeters, patch.AreaSpatial
	if a.Aura != nil {
		if patch.AuraDisabled != nil {
			r := *a.Aura
			r.Disabled = *patch.AuraDisabled
			a.Aura = &r
		}
		if err := a.validateAura(b.ss); err != nil {
			return err
		}
		if a.Aura.TokenID != "" {
			a.Center = scene.Areas[i].Center
		} else if !a.Paused && a.Center == before.Center && a.RadiusMeters == before.RadiusMeters &&
			a.Aura.Disabled == before.Aura.Disabled && reflect.DeepEqual(a.AreaSpatial, before.AreaSpatial) {
			return nil
		}
	}
	a.GeometryRevision++
	a.Paused = false
	if !(a.extentWorld(scene) > 0 && a.extentWorld(scene) <= maxAreaWorldRadius) ||
		len(a.recipients(scene, b.ss.Ruleset.obstaclePlan)) > maxAreaRecipients {
		return fmt.Errorf("Превышен лимит радиуса или получателей области")
	}
	next := slices.Clone(scene.Areas)
	next[i] = a
	if b.clockTime.IsZero() {
		b.clockTime = time.Now()
	}
	b.areaStage(scene, next)
	var err error
	if a.Aura != nil && a.Aura.TokenID == "" {
		err = b.reconcilePointAuraEdit(scene, i, before)
	} else {
		err = b.reconcileEditedArea(scene, a, false)
	}
	if err != nil {
		return err
	}
	// Reconciliation can also remove areas whose source disappeared.
	i = slices.IndexFunc(scene.Areas, func(a AreaEffect) bool { return a.ID == id })
	if i < 0 {
		return fmt.Errorf("Источник области больше недоступен")
	}
	if scene.Areas[i].Paused {
		return fmt.Errorf("Превышен лимит активных эффектов")
	}
	return nil
}

func (a AreaSpatial) validate(effects map[string]*defs.RulesetFields, checkEffects bool) error {
	if a.Category != "" {
		if err := defs.ValidateID(a.Category); err != nil {
			return fmt.Errorf("area category: %w", err)
		}
	}
	return board.ValidateObstacleProperties(board.ObstacleProperties{Actions: a.Actions, ActorEffects: a.ActorEffects, TargetEffects: a.TargetEffects, CrossingEffects: a.CrossingEffects}, effects, checkEffects)
}

func areaSpatialField(key string) bool {
	switch key {
	case "public_preview", "blocks_vision", "category", "ignore_obstacles", "actions", "actor_effects", "target_effects", "crossing_effects":
		return true
	}
	return false
}

func readAreaSpatial(fields map[string]any) (AreaSpatial, error) {
	var out AreaSpatial
	if raw, exists := fields["category"]; exists {
		var ok bool
		out.Category, ok = raw.(string)
		if !ok {
			return out, fmt.Errorf("area.category must be a string")
		}
	}
	if raw, exists := fields["ignore_obstacles"]; exists {
		var ok bool
		out.IgnoreObstacles, ok = raw.(bool)
		if !ok {
			return out, fmt.Errorf("area.ignore_obstacles must be a boolean")
		}
	}
	// Policy fields have the same TOML shape and limits as obstacle policies.
	props, err := board.DecodeSpatialProperties(fields)
	if err != nil {
		return out, err
	}
	out.Actions, out.ActorEffects, out.TargetEffects = props.Actions, props.ActorEffects, props.TargetEffects
	out.CrossingEffects = props.CrossingEffects
	out.PublicPreview = props.PublicPreview != nil && *props.PublicPreview
	out.BlocksVision = props.BlocksVision != nil && *props.BlocksVision
	return out, out.validate(nil, false)
}

const maxCombatEffectTicks = 1024

func (ss *Session) realInterval() int64 {
	if ss.RealIntervalMS == 0 {
		return 6000
	}
	return ss.RealIntervalMS
}

func (ss *Session) trackTimedCharacter(id string, now time.Time) {
	c := ss.CharacterInstances[id]
	ss.indexEffectLinks(id)
	ss.indexEffectBoundaries(id)
	ss.indexBoundaryRefills(id, c)
	ss.indexEffects(id)
	if len(c.TimedEffects) == 0 {
		ss.indexTimer(id, now)
		delete(ss.timedRecipients, id)
		return
	}
	if ss.timedRecipients == nil {
		ss.timedRecipients = map[string]bool{}
	}
	ss.timedRecipients[id] = true
	for i := range c.TimedEffects {
		if c.TimedEffects[i].anchor.IsZero() {
			c.TimedEffects[i].anchor = now
		}
	}
	ss.indexTimer(id, now)
}

func (ss *Session) rebuildTimedRecipients(now time.Time) {
	ss.timedRecipients = nil
	ss.effectLinks, ss.effectLinkSources, ss.followersBySource = nil, nil, nil
	ss.effectBoundaries, ss.effectBoundaryKeys = nil, nil
	ss.configureBoundaryRefills()
	if ss.sim != nil {
		for cid := range ss.sim.timers {
			if !ss.hasPersonalClock(cid) || ss.characterMode(cid) != realTime {
				ss.sim.stopTimer(cid)
			}
		}
		ss.resetEffectIndex()
	}
	ss.areaModifiersDirty = true
	for _, scene := range ss.Scenes {
		scene.nextAreaClock = time.Time{}
		for i := range scene.Areas {
			if ss.sim == nil || scene.Areas[i].anchor.IsZero() {
				scene.Areas[i].anchor = now
			}
		}
	}
	for id := range ss.CharacterInstances {
		ss.trackTimedCharacter(id, now)
	}
}

// One transaction per wakeup. The same draft is used by the initiative command,
// so turn order, personal clocks and the command receipt share the disk commit.
type effectClockBatch struct {
	// Reversible initiative edits start after the final real-time debit.
	joined                *CharacterInstance
	onlyScenes            map[string]bool
	npcThreats            npcEffectThreats
	npcLosses             []npcResourceLoss
	sight                 *maneuverSight
	realtime              *realtimeImpactPath
	realtimeTiming        *maneuverImpactTiming
	maneuver              *combatManeuver
	reactionNotices       []reactionNotice
	checks                []actionJournalEntry
	shotExchanges         map[int]int
	impactEvents          []batchImpactEvent
	impactAfter           map[string]CharacterInstance
	movementStart         float64
	movementLinkStop      error
	followers             followerMoves
	realtimeCheck         *auraEvent
	auraWrites            map[*auraBinding]int
	contactsOnly          map[*Scene]bool
	sweeping              bool
	ss                    *Session
	registry              EffectiveRegistry
	before                map[string]CharacterInstance
	changed               map[string]bool
	mechanical            map[string]bool
	backlog               bool
	areaBefore            map[*Scene][]AreaEffect
	areaReconciled        bool
	areaMembershipChanged bool
	areaParentsChanged    bool
	combatTicks           int
	clockTime             time.Time
}

func (b *effectClockBatch) reserveCombatTicks(n int64) error {
	if n > int64(maxCombatEffectTicks-b.combatTicks) {
		return fmt.Errorf("слишком много тиков за переход хода: увеличьте интервал или уменьшите длительность хода")
	}
	b.combatTicks += int(n)
	return nil
}

func (b *effectClockBatch) stage(c CharacterInstance) {
	if b.before == nil {
		b.before = map[string]CharacterInstance{}
		b.changed = map[string]bool{}
	}
	previous := b.ss.CharacterInstances[c.ID]
	if _, ok := b.before[c.ID]; !ok {
		b.before[c.ID] = previous
	}
	b.ss.CharacterInstances[c.ID] = c
	if (len(b.ss.effectBoundaryKeys[c.ID]) > 0 || slices.ContainsFunc(c.TimedEffects, TimedEffect.hasBoundary)) &&
		changedEffectBoundaries(previous.TimedEffects, c.TimedEffects) {
		b.ss.indexEffectBoundaries(c.ID)
	}
	if !slices.EqualFunc(previous.TimedEffects, c.TimedEffects, func(a, b TimedEffect) bool {
		return a.ID == b.ID && a.trackedLink() == b.trackedLink() && a.Source == b.Source
	}) {
		b.areaParentsChanged = b.areaParentsChanged || lostGroup(previous, c)
		b.ss.indexEffectLinks(c.ID)
	}
	b.changed[c.ID] = false
}

func (b *effectClockBatch) rollback() {
	b.followers.rollback()
	b.npcThreats = nil
	for scene, areas := range b.areaBefore {
		scene.nextAreaClock = time.Time{}
		scene.Areas = areas
	}
	if b.areaReconciled {
		b.ss.areaModifiersDirty = true
	}
	for id, c := range b.before {
		b.ss.CharacterInstances[id] = c
		b.ss.indexEffectLinks(id)
		b.ss.indexEffectBoundaries(id)
	}
}

func (b *effectClockBatch) publish(s *Server, now time.Time) {
	b.npcThreats.publish(s, b.ss, now)
	b.npcThreats = nil
	if rec := b.ss.npcRecording; rec != nil {
		for _, loss := range b.npcLosses {
			rec.addLoss(b.ss, loss)
		}
	}
	publishReactionNotices(s, b.ss, b.reactionNotices)
	lastVisual := b.publishBatchImpacts(s)
	var previous *actionJournalEntry
	for i := range b.checks {
		e := &b.checks[i]
		commit := actionCommit{entry: *e}
		if other, ok := b.shotExchanges[i]; ok {
			commit.exchange = &b.checks[other]
			commit.exchangeAttack = i > other
		}
		if e.WorkflowID != "" && previous != nil && previous.WorkflowID == e.WorkflowID {
			commit.afterRoll = previous
		}
		s.publishAction(b.ss, &commit)
		if commit.exchangeAttack {
			previous = commit.exchange
		} else if commit.exchange == nil && (e.Roll != nil || e.hasAnnouncement()) {
			previous = e
		}
	}
	if b.areaReconciled {
		b.ss.areaModifiersDirty = false
	}
	for scene := range b.areaBefore {
		if !b.contactsOnly[scene] {
			s.publishAreaState(b.ss, scene)
		}
	}
	for id := range b.changed {
		b.ss.trackTimedCharacter(id, now)
	}
	var renamed map[string]bool
	for id, old := range b.before {
		if current := b.ss.CharacterInstances[id]; old.Name != current.Name || old.Appearance != current.Appearance {
			if renamed == nil {
				renamed = map[string]bool{}
			}
			renamed[id] = false
		}
	}
	if len(renamed) > 0 {
		s.publishCharacterTokens(b.ss, renamed)
		s.publishBestiaryChanged(b.ss)
	}
	displays := b.mechanical
	var sources map[string]bool
	for cid, before := range b.before {
		sources = b.ss.followerSourceChanges(before, b.ss.CharacterInstances[cid], sources)
	}
	if len(sources) != 0 {
		for cid, deleted := range b.mechanical {
			sources[cid] = deleted
		}
		displays = sources
	}
	if len(displays) > 0 {
		if b.registry.Stats != nil {
			changes := map[string][]actionImpact{}
			for cid := range b.mechanical {
				before := b.before[cid]
				if previous, ok := b.impactAfter[cid]; ok {
					before = previous
				}
				if v := effectiveStatImpacts(before, b.ss.CharacterInstances[cid], b.registry); len(v) > 0 {
					changes[cid] = v
					delete(lastVisual, cid)
				}
			}
			s.publishEffectiveImpacts(b.ss, changes, id(), "", "", nil)
		}
		// One final authoritative projection per character. Captured resource
		// snapshots are cosmetic and use the same presentation IDs as hits.
		s.publishCharacterDisplayChangedWithIDs(b.ss, displays, lastVisual, "")
	}
	// Area clocks can advance without changing any character instance (for
	// example smoke). Refresh only open sheets with affected zone grants.
	changed := b.sheetWatchChanges(s)
	if len(changed) > 0 {
		s.refreshCharacterWatches(b.ss, changed, false)
	}
}

func (b *effectClockBatch) sheetWatchChanges(s *Server) map[string]bool {
	if len(b.areaBefore) == 0 {
		return b.changed
	}
	var areas map[string]bool
	for scene := range b.areaBefore {
		for _, a := range scene.Areas {
			if a.RemainingMS < 0 {
				continue
			}
			if areas == nil {
				areas = make(map[string]bool)
			}
			areas[a.ID] = true
		}
	}
	if len(areas) == 0 {
		return b.changed
	}
	changed := make(map[string]bool, len(b.changed))
	for cid, deleted := range b.changed {
		changed[cid] = deleted
	}
	for p := range s.peers {
		if p.session != b.ss.ID || p.characterID == "" {
			continue
		}
		if _, ok := changed[p.characterID]; ok {
			continue
		}
		for _, e := range b.ss.CharacterInstances[p.characterID].TimedEffects {
			if areas[e.AreaID] {
				changed[p.characterID] = false
				break
			}
		}
	}
	return changed
}

func nextEventMS(e TimedEffect, def *compiledEffect, interval int64) int64 {
	next := e.RemainingMS
	if def.periodic != nil {
		tick := def.interval(interval) - e.ProgressMS
		if next < 0 || tick < next {
			next = tick
		}
	}
	return next
}

func debitEffect(e *TimedEffect, ms int64, periodic bool) {
	if e.RemainingMS >= 0 {
		e.RemainingMS -= ms
	}
	if periodic {
		e.ProgressMS += ms
	}
	e.anchor = e.anchor.Add(time.Duration(ms) * time.Millisecond)
}

// Advance in chronological order. On a shared boundary all ticks read the
// still-active modifiers before modifier expiry. Same-kind ties use grant order.
func (b *effectClockBatch) advance(id string, end time.Time, interval int64, combat, reset, force bool) error {
	return b.advancePhase(id, end, interval, combat, reset, force, false)
}

func (b *effectClockBatch) advancePhase(id string, end time.Time, interval int64, combat, reset, force, start bool) error {
	return b.advanceEffectClock(id, end, interval, combat, reset, force, start, nil)
}

func (b *effectClockBatch) advanceEffectClock(id string, end time.Time, interval int64, combat, reset, force, start bool, boundary *effectBoundary) error {
	if combat {
		if boundary == nil && b.ss.sim != nil && b.ss.characterMode(id) != turnTime {
			return nil
		}
	} else if b.ss.sim != nil && !b.ss.sim.timers[id] || b.ss.inBattle(id) {
		return nil
	}
	if b.ss.EffectTimeDisabled || interval <= 0 {
		return nil
	}
	original := b.ss.CharacterInstances[id]
	if len(original.TimedEffects) == 0 {
		return nil
	}
	mechanics := b.ss.Ruleset.Registry.mechanics
	if mechanics == nil {
		return fmt.Errorf("timed effects require compiled definitions")
	}
	matchesPhase := func(e TimedEffect) bool {
		if e.Paused || e.Permanent || e.AreaID != "" || e.Deadline != nil {
			return false
		}
		def := mechanics.effects[e.EffectID]
		if boundary != nil || e.Clock != nil {
			return boundary != nil && e.Clock != nil && *boundary == e.Clock.Key
		}
		return def == nil || !e.immediate(def) && (!combat || e.atStart(def) == start)
	}
	ready := reset || combat
	hasPersonal := false
	limit := end
	for _, e := range original.TimedEffects {
		if !matchesPhase(e) {
			continue
		}
		hasPersonal = true
		def := mechanics.effects[e.EffectID]
		if def == nil {
			return fmt.Errorf("missing effect %s", e.EffectID)
		}
		if combat {
			continue
		}
		elapsed := end.Sub(e.anchor).Milliseconds()
		if force && elapsed > 0 {
			ready = true
		}
		tickInterval := def.interval(interval)
		due := nextEventMS(e, def, interval)
		if due >= 0 && elapsed >= due || (e.RemainingMS > 0 || def.periodic != nil) && elapsed >= 6000 {
			ready = true
		}
		// Keep delayed wakeups bounded without dropping elapsed online time.
		if def.periodic != nil && elapsed > 32*tickInterval && (e.RemainingMS < 0 || e.RemainingMS > 32*tickInterval) {
			if reset {
				return fmt.Errorf("обрабатываются пропущенные интервалы, повторите команду")
			}
			cutoff := e.anchor.Add(time.Duration(32*tickInterval) * time.Millisecond)
			if cutoff.Before(limit) {
				limit = cutoff
				b.backlog = true
			}
		}
	}
	if !ready || !hasPersonal {
		return nil
	}
	c := cloneCharacterInstance(original)
	mechanical := false
	threatTick := false
	if combat {
		for i := range c.TimedEffects {
			if matchesPhase(c.TimedEffects[i]) {
				c.TimedEffects[i].anchor = end.Add(-time.Duration(interval) * time.Millisecond)
			}
		}
	}
	if b.registry.Stats == nil {
		r, err := rollRegistry(b.ss)
		if err != nil {
			return err
		}
		b.registry = r
	}
	for {
		index := -1
		var first time.Time
		var tick bool
		for i, e := range c.TimedEffects {
			if !matchesPhase(e) {
				continue
			}
			def := mechanics.effects[e.EffectID]
			ms := nextEventMS(e, def, interval)
			if ms < 0 {
				continue
			}
			at := e.anchor.Add(time.Duration(ms) * time.Millisecond)
			isTick := def.periodic != nil && e.ProgressMS+ms == def.interval(interval)
			if !at.After(limit) && (index < 0 || at.Before(first) || at.Equal(first) && isTick && !tick) {
				index, first, tick = i, at, isTick
			}
		}
		if index < 0 {
			break
		}
		e := c.TimedEffects[index]
		def := mechanics.effects[e.EffectID]
		if tick {
			if combat {
				if err := b.reserveCombatTicks(1); err != nil {
					return err
				}
			}
			next, err := periodicWrite(b.ss, b.registry, c, e, def.periodic)
			removed := len(next.TimedEffects) < len(c.TimedEffects)
			if err == nil && removed {
				next, err = b.reconcileClockSource(next)
			}
			if err != nil {
				// Isolate a formula invalidated by later edits. Keep its last
				// good state and let the GM inspect/remove the paused instance.
				c.TimedEffects[index].Paused = true
				continue
			}
			c = next
			mechanical = true
			threatTick = threatTick || def.threat
			if removed {
				// A loss response may end this effect or one preceding it.
				index = slices.IndexFunc(c.TimedEffects, func(t TimedEffect) bool { return t.ID == e.ID })
				if index < 0 {
					continue
				}
			}
		}
		debitEffect(&e, first.Sub(e.anchor).Milliseconds(), def.periodic != nil)
		if tick {
			e.ProgressMS = 0
		}
		if e.RemainingMS == 0 {
			before := c
			c.TimedEffects = slices.Delete(slices.Clone(c.TimedEffects), index, index+1)
			if def.periodic == nil {
				next, _, err := preserveResourceCurrents(before, b.registry, c, b.registry, "")
				if err != nil {
					// Removing this modifier would invalidate a dependent stat.
					// Keep its contribution and isolate the fault to this instance.
					c = before
					c.TimedEffects[index].Paused = true
					continue
				}
				c = next
				mechanical = true
			}
			if e.Group != "" {
				next, err := b.reconcileClockSource(c)
				if err != nil {
					// Keep the last valid group when a leaf's modifier
					// cannot be removed under the current definitions.
					c = before
					c.TimedEffects[index].Paused = true
					continue
				}
				c = next
			}
		} else {
			c.TimedEffects[index] = e
		}
	}
	for i := range c.TimedEffects {
		e := &c.TimedEffects[i]
		if matchesPhase(*e) {
			ms := max(int64(0), limit.Sub(e.anchor).Milliseconds())
			debitEffect(e, ms, mechanics.effects[e.EffectID].periodic != nil)
		}
		if reset {
			if def := mechanics.effects[e.EffectID]; def == nil || def.tickIntervalMS == 0 {
				e.ProgressMS = 0
			}
			e.anchor = end
		}
	}
	b.stage(c)
	if err := b.flushAreaParents(); err != nil {
		return err
	}
	if threatTick && !combat {
		b.npcThreats.personal(b.ss, nil, id, end)
	}
	if mechanical {
		if b.mechanical == nil {
			b.mechanical = map[string]bool{}
		}
		b.mechanical[id] = false
	}
	return nil
}

// An expired or failed area can only remove its own linked grants.
// Avoid recomputing contacts for all other scenes during a clock wake.
func (b *effectClockBatch) reconcileExpiry() error {
	if err := b.flushAreaParents(); err != nil {
		return err
	}
	if !b.areaMembershipChanged {
		return nil
	}
	if b.ss.sim == nil || b.ss.areaModifiersDirty {
		return b.reconcileAreaModifiers(true)
	}
	if err := b.releaseRemovedCenters(); err != nil {
		return err
	}
	scope := map[string]bool{}
	expired := map[string]bool{}
	for sc, before := range b.areaBefore {
		live := map[string]bool{}
		for _, a := range sc.Areas {
			live[a.ID] = !a.Paused
		}
		for _, a := range before {
			if !a.Paused && !live[a.ID] {
				expired[a.ID] = true
				maps.Copy(scope, b.ss.sim.holders[a.ID])
			}
		}
	}
	// No movement took place. Expiration can only revoke grants from
	// these sources, including grants staged since the last publication.
	for cid := range b.changed {
		for _, e := range b.ss.CharacterInstances[cid].TimedEffects {
			if expired[e.AreaID] {
				scope[cid] = true
				break
			}
		}
	}
	for _, cid := range defs.SortedIDs(scope) {
		old := b.ss.CharacterInstances[cid]
		if !slices.ContainsFunc(old.TimedEffects, func(e TimedEffect) bool { return expired[e.AreaID] }) {
			continue
		}
		reg, err := b.areaRegistry()
		if err != nil {
			return err
		}
		next := cloneCharacterInstance(old)
		next.TimedEffects = slices.DeleteFunc(next.TimedEffects, func(e TimedEffect) bool { return expired[e.AreaID] })
		if err := b.stageAreaGrants(old, next, reg, nil, nil); err != nil {
			return err
		}
	}
	b.areaMembershipChanged = false
	return nil
}

func (b *effectClockBatch) advanceReal(now time.Time, reset, force bool) error {
	b.clockTime = now
	if err := b.reconcileAreaModifiers(false); err != nil {
		return err
	}
	if b.ss.EffectTimeDisabled {
		return nil
	}
	if err := b.advanceAreasReal(now, reset, force); err != nil {
		return err
	}
	if err := b.reconcileExpiry(); err != nil {
		return err
	}
	if sim := b.ss.sim; sim != nil && !force && !reset {
		return sim.deadlines.visitDue(now, 0, func(id string) error {
			return b.advance(id, now, b.ss.realInterval(), false, false, false)
		})
	}
	for id := range b.ss.realRecipients() {
		if len(b.ss.CharacterInstances[id].TimedEffects) == 0 {
			b.ss.trackTimedCharacter(id, now)
			continue
		}
		if err := b.advance(id, now, b.ss.realInterval(), false, reset, force); err != nil {
			return err
		}
	}
	return nil
}

// Independent personal timers can yield between characters. A zone tick and
// its recipients, combat and forced checkpoints remain one atomic batch.
func (a *campaignActor) advancePersonalClocks(b *effectClockBatch, now time.Time) error {
	ss := b.ss
	b.clockTime = now
	if len(a.timerIDs) == 0 {
		if ss.sim == nil {
			a.timerIDs = defs.SortedIDs(ss.realRecipients())
		} else {
			// Capture due owners before publication reorders the heap.
			_ = ss.sim.deadlines.visitDue(now, 0, func(id string) error {
				a.timerIDs = append(a.timerIDs, id)
				return nil
			})
			slices.Sort(a.timerIDs)
		}
	}
	started := time.Now()
	for n := 0; n < 128 && len(a.timerIDs) > 0; n++ {
		id := a.timerIDs[0]
		a.timerIDs = a.timerIDs[1:]
		if len(ss.CharacterInstances[id].TimedEffects) == 0 {
			ss.trackTimedCharacter(id, now)
		} else if err := b.advance(id, now, ss.realInterval(), false, false, false); err != nil {
			return err
		}
		if time.Since(started) >= 4*time.Millisecond {
			break
		}
	}
	if len(a.timerIDs) == 0 {
		a.timerIDs = nil
	}
	return nil
}

var errClockBacklog = errors.New("effect clocks have not reached the checkpoint")

// Keep the cutoff fixed across bounded catch-up batches. Never label a
// partially advanced simulation as a consistent snapshot.
func (s *Server) checkpointClocks(now time.Time) error {
	for range 8 {
		if err := s.processEffectClocks(now, true); err != errClockBacklog {
			return err
		}
	}
	return errClockBacklog
}

func (s *Server) processEffectClocks(now time.Time, force bool) error {
	batches := []*effectClockBatch{}
	for _, ss := range s.sessions {
		if err := ss.boundaryError(); err != nil {
			return err
		}
		areaWork := ss.hasAreaWork()
		if a := s.actor; a != nil && (force || ss.EffectTimeDisabled || areaWork || len(ss.realRecipients()) == 0) {
			a.timerIDs = nil
		}
		if ss.EffectTimeDisabled && !ss.areaModifiersDirty || len(ss.realRecipients()) == 0 && !areaWork {
			continue
		}
		if sim := ss.sim; sim != nil && !force && !areaWork && len(sim.deadlines) > 0 && now.Before(sim.deadlines[0].at) {
			if s.actor != nil {
				s.actor.timerIDs = nil
			}
			continue
		}
		b := &effectClockBatch{ss: ss}
		var err error
		if a := s.actor; a != nil && !force && !areaWork && (len(a.timerIDs) != 0 || len(ss.realRecipients()) > 128) {
			err = a.advancePersonalClocks(b, now)
		} else {
			err = b.advanceReal(now, false, force)
		}
		if err != nil {
			b.rollback()
			s.diagnostic(slog.LevelWarn, "effects.clock_failed", "error", err.Error())
			if force && s.actor != nil {
				return err
			}
			continue
		}
		if b.hasChanges() {
			batches = append(batches, b)
		} else if b.areaReconciled {
			ss.areaModifiersDirty = false
		}
	}
	if err := s.commitClockBatches(now, batches); err != nil {
		return err
	}
	if force && s.actor != nil {
		for _, b := range batches {
			if b.backlog {
				return errClockBacklog
			}
		}
	}
	return nil
}

func (s *Server) commitClockBatches(now time.Time, batches []*effectClockBatch) error {
	if len(batches) == 0 {
		return nil
	}
	routes := make([]map[*npcRoute]bool, len(batches))
	for i, b := range batches {
		b.ss.CharacterRevision++
		b.ss.retainUnchangedBlockStates(b.ss.CharacterRevision-1, b.changed)
		routes[i] = s.npcClockChanges(b)
		for r, changedArea := range routes[i] {
			t := r.scene.Tokens[r.tokenID]
			if r.index >= 0 && (changedArea || npcTimingChanged(r, t) || b.ss.tokenMovementError(r.scene, t) != nil) {
				s.checkpointNPC(r, now, false)
			}
		}
	}
	oldDirty := s.dirty
	s.dirty = true
	if err := s.persistLocked(campaignWrite{Clocks: batches}); err != nil {
		for _, b := range batches {
			b.rollback()
			b.ss.CharacterRevision--
			clear(b.ss.combatBlockCache)
		}
		s.dirty = oldDirty
		return err
	}
	for i, b := range batches {
		b.publish(s, now)
		s.refreshClockRoutes(b, now, routes[i])
	}
	return nil
}
