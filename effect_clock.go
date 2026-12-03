package main

import (
	"fmt"
	"log/slog"
	"slices"
	"time"
)

const maxCombatEffectTicks = 1024

func (ss *Session) realInterval() int64 {
	if ss.RealIntervalMS == 0 {
		return 6000
	}
	return ss.RealIntervalMS
}

func (ss *Session) trackTimedCharacter(id string, now time.Time) {
	c := ss.CharacterInstances[id]
	if len(c.TimedEffects) == 0 {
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
}

func (ss *Session) rebuildTimedRecipients(now time.Time) {
	ss.timedRecipients = nil
	ss.areaModifiersDirty = true
	for _, scene := range ss.Scenes {
		for i := range scene.Areas {
			scene.Areas[i].anchor = now
		}
	}
	for id := range ss.CharacterInstances {
		ss.trackTimedCharacter(id, now)
	}
}

// One transaction per wakeup. The same draft is used by the initiative command,
// so turn order, personal clocks and the command receipt share the disk commit.
type effectClockBatch struct {
	ss                    *Session
	registry              EffectiveRegistry
	before                map[string]CharacterInstance
	changed               map[string]bool
	mechanical            map[string]bool
	backlog               bool
	areaBefore            map[*Scene][]AreaEffect
	areaReconciled        bool
	areaMembershipChanged bool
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
	if _, ok := b.before[c.ID]; !ok {
		b.before[c.ID] = b.ss.CharacterInstances[c.ID]
	}
	b.ss.CharacterInstances[c.ID] = c
	b.changed[c.ID] = false
}

func (b *effectClockBatch) rollback() {
	for scene, areas := range b.areaBefore {
		scene.Areas = areas
	}
	if b.areaReconciled {
		b.ss.areaModifiersDirty = true
	}
	for id, c := range b.before {
		b.ss.CharacterInstances[id] = c
	}
}
func (b *effectClockBatch) publish(s *Server, now time.Time) {
	if b.areaReconciled {
		b.ss.areaModifiersDirty = false
	}
	for scene := range b.areaBefore {
		s.publishAreaState(b.ss, scene)
	}
	for id := range b.changed {
		b.ss.trackTimedCharacter(id, now)
	}
	var renamed map[string]bool
	for id, old := range b.before {
		if old.Name != b.ss.CharacterInstances[id].Name {
			if renamed == nil {
				renamed = map[string]bool{}
			}
			renamed[id] = false
		}
	}
	if len(renamed) > 0 {
		s.publishCharacterTokens(b.ss, renamed)
	}
	if len(b.mechanical) > 0 {
		if b.registry.Stats != nil {
			changes := map[string][]actionImpact{}
			for cid := range b.mechanical {
				if v := effectiveStatImpacts(b.before[cid], b.ss.CharacterInstances[cid], b.registry); len(v) > 0 {
					changes[cid] = v
				}
			}
			s.publishEffectiveImpacts(b.ss, changes, id(), "", "", nil)
		}
		s.publishCharacterDisplayChanged(b.ss, b.mechanical)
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
		if e.Paused || e.Permanent || e.AreaID != "" {
			return false
		}
		def := mechanics.effects[e.EffectID]
		return def == nil || !e.immediate(def) && (!combat || e.atStart(def) == start)
	}
	ready := force || combat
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
			if err != nil {
				// Isolate a formula invalidated by later edits. Keep its last
				// good state and let the GM inspect/remove the paused instance.
				c.TimedEffects[index].Paused = true
				continue
			}
			c = next
			mechanical = true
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
	if mechanical {
		if b.mechanical == nil {
			b.mechanical = map[string]bool{}
		}
		b.mechanical[id] = false
	}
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
	if err := b.reconcileAreaModifiers(b.areaMembershipChanged); err != nil {
		return err
	}
	for id := range b.ss.timedRecipients {
		if len(b.ss.CharacterInstances[id].TimedEffects) == 0 {
			delete(b.ss.timedRecipients, id)
			continue
		}
		if err := b.advance(id, now, b.ss.realInterval(), false, reset, force); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) processEffectClocks(now time.Time, force bool) error {
	batches := []*effectClockBatch{}
	for _, ss := range s.sessions {
		if ss.EffectTimeDisabled && !ss.areaModifiersDirty || len(ss.timedRecipients) == 0 && !ss.hasAreaWork() {
			continue
		}
		b := &effectClockBatch{ss: ss}
		var err error
		if ss.CombatSceneID != "" {
			err = b.reconcileAreaModifiers(false)
		} else {
			err = b.advanceReal(now, false, force)
		}
		if err != nil {
			b.rollback()
			s.diagnostic(slog.LevelWarn, "effects.clock_failed", "error", err.Error())
			continue
		}
		if b.hasChanges() {
			batches = append(batches, b)
		} else if b.areaReconciled {
			ss.areaModifiersDirty = false
		}
	}
	return s.commitClockBatches(now, batches)
}

func (s *Server) commitClockBatches(now time.Time, batches []*effectClockBatch) error {
	if len(batches) == 0 {
		return nil
	}
	oldDirty := s.dirty
	for _, b := range batches {
		b.ss.CharacterRevision++
	}
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		for _, b := range batches {
			b.rollback()
			b.ss.CharacterRevision--
		}
		s.dirty = oldDirty
		return err
	}
	for _, b := range batches {
		b.publish(s, now)
	}
	return nil
}
