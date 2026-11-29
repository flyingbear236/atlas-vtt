package main

import (
	"fmt"
	"slices"
	"time"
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
func (b *effectClockBatch) areaTick(a AreaEffect, scene *Scene, only string) error {
	var recipients []string
	if only != "" {
		for ref := range b.ss.characterReferences[only] {
			if ref.SceneID == scene.ID {
				if token, ok := scene.Tokens[ref.TokenID]; ok && a.contains(scene, token) {
					recipients = []string{only}
					break
				}
			}
		}
	} else {
		recipients = a.recipients(scene)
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
	next := make([]CharacterInstance, 0, len(recipients))
	for _, cid := range recipients {
		c, ok := b.ss.CharacterInstances[cid]
		if !ok {
			continue
		}
		updated, err := periodicWrite(b.ss, r, c, a.timed(cid, -1), def.periodic)
		if err != nil {
			return err
		}
		next = append(next, updated)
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
	interval := b.ss.realInterval()
	var activeScenes []string
	for sid, scene := range b.ss.Scenes {
		if len(scene.Areas) > 0 {
			activeScenes = append(activeScenes, sid)
		}
	}
	slices.Sort(activeScenes)
	for _, sid := range activeScenes {
		scene := b.ss.Scenes[sid]
		var next []AreaEffect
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
			if def == nil {
				return fmt.Errorf("unknown area effect")
			}
			periodic := def.periodic != nil
			elapsed := max(int64(0), now.Sub(a.anchor).Milliseconds())
			due := a.RemainingMS
			if periodic && (due < 0 || interval-a.ProgressMS < due) {
				due = interval - a.ProgressMS
			}
			if !reset && !force && (due < 0 || elapsed < due) && (a.RemainingMS < 0 && !periodic || elapsed < 6000) {
				if a.anchor != original.anchor {
					changed = true
				}
				next = append(next, a)
				continue
			}
			if periodic && elapsed > 32*interval && (a.RemainingMS < 0 || a.RemainingMS > 32*interval) {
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
				for i := int64(0); i < ticks; i++ {
					if err := b.areaTick(a, scene, ""); err != nil {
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
			if a.RemainingMS >= 0 {
				a.RemainingMS -= debit
			}
			a.anchor = a.anchor.Add(time.Duration(debit) * time.Millisecond)
			if reset {
				a.ProgressMS = 0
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
		}
	}
	return nil
}
func (b *effectClockBatch) areaCombatTurn(scene *Scene, cid string, span int64) error {
	return b.areaCombatTurnPhase(scene, cid, span, false)
}

func (b *effectClockBatch) areaCombatTurnPhase(scene *Scene, cid string, span int64, start bool) error {
	if span <= 0 {
		return nil
	}
	var next []AreaEffect
	for i, a := range scene.Areas {
		def := b.ss.Ruleset.Registry.mechanics.effects[a.EffectID]
		if !a.Paused && def != nil && def.periodic != nil && def.tickAtStart == start && (a.RemainingMS < 0 || a.RemainingMS >= span) {
			if err := b.areaTick(a, scene, cid); err != nil {
				if next == nil {
					next = slices.Clone(scene.Areas)
				}
				next[i].Paused = true
				b.areaMembershipChanged = true
			}
		}
	}
	if next != nil {
		b.areaStage(scene, next)
	}
	return nil
}
func (b *effectClockBatch) areaCombatRound(scene *Scene, span int64) {
	if len(scene.Areas) == 0 || span <= 0 {
		return
	}
	next := make([]AreaEffect, 0, len(scene.Areas))
	changed := false
	for _, a := range scene.Areas {
		if !a.Paused && a.RemainingMS >= 0 {
			a.RemainingMS = max(int64(0), a.RemainingMS-span)
			changed = true
		}
		if a.RemainingMS != 0 {
			next = append(next, a)
		} else {
			b.areaMembershipChanged = true
		}
	}
	if changed {
		b.areaStage(scene, next)
	}
}
func (b *effectClockBatch) resetAreaAnchors(now time.Time) {
	for _, scene := range b.ss.Scenes {
		if len(scene.Areas) == 0 {
			continue
		}
		next := slices.Clone(scene.Areas)
		for i := range next {
			next[i].anchor = now
			next[i].ProgressMS = 0
		}
		b.areaStage(scene, next)
	}
}

// Membership is computed from authoritative token centers and deduplicated
// across aliases. The persisted grants are removed when the zone disappears.
// A single pass only runs when a scene revision or a zone changes; the regular
// scheduler calls it under the same server lock as actions and movement.
func (b *effectClockBatch) reconcileAreaModifiers(force bool) error {
	ss := b.ss
	if !force && (!ss.areaModifiersDirty || b.areaReconciled) {
		return nil
	}
	desired := map[string]map[string]AreaEffect{}
	// Count personal grants first. Pause a zone as a unit if membership would
	// exceed the limits, rather than blocking all campaign clocks indefinitely.
	personal := map[string]int{}
	total := 0
	for cid := range ss.timedRecipients {
		for _, e := range ss.CharacterInstances[cid].TimedEffects {
			if e.AreaID == "" {
				personal[cid]++
				total++
			}
		}
	}
	for cid := range b.changed {
		if _, tracked := ss.timedRecipients[cid]; !tracked {
			for _, e := range ss.CharacterInstances[cid].TimedEffects {
				if e.AreaID == "" {
					personal[cid]++
					total++
				}
			}
		}
	}
	for _, sid := range sortedDefinitionIDs(ss.Scenes) {
		scene := ss.Scenes[sid]
		var next []AreaEffect
		for i, a := range scene.Areas {
			def := ss.Ruleset.Registry.mechanics.effects[a.EffectID]
			if a.Paused || def == nil {
				continue
			}
			recipients := a.recipients(scene)
			overflow := len(recipients) > maxAreaRecipients || total+len(recipients) > maxCampaignTimedEffects
			for _, cid := range recipients {
				if personal[cid]+len(desired[cid]) >= maxTimedEffects {
					overflow = true
					break
				}
			}
			if overflow {
				if next == nil {
					next = slices.Clone(scene.Areas)
				}
				next[i].Paused = true
				continue
			}
			for _, cid := range recipients {
				if desired[cid] == nil {
					desired[cid] = map[string]AreaEffect{}
				}
				desired[cid][a.ID] = a
				total++
			}
		}
		if next != nil {
			b.areaStage(scene, next)
		}
	}
	// Existing index includes only characters with timed effects. Also consider
	// staged grants from this transaction, which are not indexed until publish.
	candidates := map[string]bool{}
	for cid := range desired {
		candidates[cid] = true
	}
	for cid := range ss.timedRecipients {
		candidates[cid] = true
	}
	for cid := range b.changed {
		candidates[cid] = true
	}
	if len(candidates) == 0 {
		b.areaReconciled = true
		b.areaMembershipChanged = false
		return nil
	}
	r, err := b.areaRegistry()
	if err != nil {
		return err
	}
	for _, cid := range sortedDefinitionIDs(candidates) {
		old, ok := ss.CharacterInstances[cid]
		if !ok {
			continue
		}
		c := cloneCharacterInstance(old)
		want := desired[cid]
		kept := make([]TimedEffect, 0, len(c.TimedEffects))
		changed := false
		for _, e := range c.TimedEffects {
			if e.AreaID == "" {
				kept = append(kept, e)
				continue
			}
			if _, ok := want[e.AreaID]; ok {
				kept = append(kept, e)
				delete(want, e.AreaID)
			} else {
				changed = true
			}
		}
		for _, aid := range sortedDefinitionIDs(want) {
			a := want[aid]
			e := a.timed(cid, -1)
			e.AreaID = a.ID
			kept = append(kept, e)
			changed = true
		}
		if !changed {
			continue
		}
		c.TimedEffects = kept
		next, _, err := preserveResourceCurrents(old, r, c, r, "")
		if err != nil {
			return err
		}
		if err := ValidateCharacterInstance(next, r); err != nil {
			return err
		}
		b.stage(next)
		b.markMechanical(cid)
	}
	b.areaReconciled = true
	b.areaMembershipChanged = false
	return nil
}
func (ss *Session) hasAreaWork() bool {
	if ss.areaModifiersDirty {
		return true
	}
	for _, sc := range ss.Scenes {
		if len(sc.Areas) > 0 {
			return true
		}
	}
	return false
}
func (s *Server) flushAreaMembership(ss *Session, now time.Time) error {
	if !ss.areaModifiersDirty {
		return nil
	}
	b := &effectClockBatch{ss: ss}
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
		if d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]; !a.Paused && d != nil {
			return true
		}
	}
	return false
}
