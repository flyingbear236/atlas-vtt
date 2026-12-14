package server

import (
	"fmt"
	"maps"
	"slices"
	"time"

	defs "planar/internal/definition"
)

func (scene *Scene) hasAuras() bool {
	return slices.ContainsFunc(scene.Areas, func(a AreaEffect) bool { return a.Aura != nil })
}

// Clone only on the first write in this transaction. Area snapshots and
// their contact maps remain valid for rollback and for identical retries.
func (b *effectClockBatch) mutableAura(scene *Scene, i int) *auraBinding {
	a := scene.Areas[i]
	if _, ok := b.auraWrites[a.Aura]; ok {
		return a.Aura
	}
	if b.auraWrites == nil {
		b.auraWrites = map[*auraBinding]int{}
	}
	r := *a.Aura
	r.Contacts = maps.Clone(r.Contacts)
	if r.Contacts == nil {
		r.Contacts = map[string]auraContact{}
	}
	next := slices.Clone(scene.Areas)
	next[i].Aura = &r
	// An unlimited edge-triggered aura can have an old clock anchor after
	// long idle periods. Save the game time at the first new contact.
	if a.RemainingMS < 0 && r.IntervalMS > 0 && !b.clockTime.IsZero() {
		r.ElapsedMS = a.auraTime(b.clockTime, b.ss)
		next[i].anchor = b.clockTime
	}
	_, changed := b.areaBefore[scene]
	silent := b.sweeping && (!changed || b.contactsOnly[scene])
	b.areaStage(scene, next)
	if silent {
		if b.contactsOnly == nil {
			b.contactsOnly = map[*Scene]bool{}
		}
		b.contactsOnly[scene] = true
	}
	b.auraWrites[&r] = 0
	return &r
}

// Consume a confirmed boundary once. Contact and trigger eligibility are
// independent: an ignored re-entry still needs a matching exit.
func (b *effectClockBatch) applyAuraEvent(scene *Scene, event auraEvent) (bool, error) {
	return b.acceptAuraContact(scene, event, true)
}

// During a full reconciliation the normal area pass installs all linked
// grants together, including removals and retained static effects.
func (b *effectClockBatch) acceptAuraContact(scene *Scene, event auraEvent, applyLinked bool) (bool, error) {
	i := slices.IndexFunc(scene.Areas, func(a AreaEffect) bool { return a.ID == event.AreaID })
	if i < 0 {
		return false, nil
	}
	a := scene.Areas[i]
	cid := event.Target.CharacterInstanceID
	if a.Aura == nil || a.Paused || !a.Aura.active(b.ss.CombatSceneID == scene.ID) || a.Aura.TokenID != event.Source.ID || cid == "" {
		return false, nil
	}
	c := a.Aura.Contacts[cid]
	phase := event.Reason == "turn_start" || event.Reason == "turn_end"
	if !phase && c.Inside == event.Enter || phase && (!c.Inside || c.Phase == scene.Initiative.TurnID+event.Reason) {
		return false, nil
	}
	if b.clockTime.IsZero() {
		b.clockTime = time.Now()
	}
	r := b.mutableAura(scene, i)
	if phase {
		c.Phase = scene.Initiative.TurnID + event.Reason
	} else {
		c.Inside = event.Enter
	}
	inside := r.Trigger == "inside"
	now := b.auraClock(scene, a)
	fire := b.auraEligible(scene, a, event, c, now)
	if inside && applyLinked {
		if err := b.updateAuraGrant(a, cid, event.Enter); err != nil {
			return false, err
		}
	}
	if fire && event.Target.ID != "" {
		if b.auraWrites[r] >= maxAreaRecipients {
			return false, fmt.Errorf("Превышен лимит срабатываний ауры")
		}
		b.auraWrites[r]++
		switch {
		case b.ss.CombatSceneID == scene.ID && !applyLinked:
			// Geometry changes seed contacts; only execution requests a roll.
			fire = false
		case b.ss.CombatSceneID == scene.ID && b.maneuver != nil && a.Aura.Action != "" && a.Aura.Combat != "auto":
			b.maneuver.waitFor(b.ss, scene, a, event)
		case b.ss.CombatSceneID != scene.ID && a.Aura.Outside == "start_combat":
			if !b.sweeping || event.Reason != "move" || b.ss.CombatSceneID != "" {
				return false, nil
			}
			b.realtimeCheck = &event
		default:
			if err := b.auraConsequence(scene, a, cid); err != nil {
				return false, err
			}
		}
		if fire && b.ss.CombatSceneID == scene.ID {
			c.Turn, c.Round = combatAuraPeriod(scene)
		}
		switch {
		case !fire:
		case r.Repeat == "once":
			c.Fired = true
		case r.Repeat == "interval":
			c.NextMS = now + r.IntervalMS
		}
	}
	turn, round := combatAuraPeriod(scene)
	keepLimit := b.ss.CombatSceneID == scene.ID && (r.Limit == "turn" && c.Turn == turn || r.Limit == "round" && c.Round == round)
	if !c.Inside && !c.Fired && c.NextMS <= now && !keepLimit {
		delete(r.Contacts, cid)
	} else {
		r.Contacts[cid] = c
	}
	return true, nil
}

func (b *effectClockBatch) auraClock(scene *Scene, a AreaEffect) int64 {
	if b.ss.CombatSceneID == scene.ID {
		return a.Aura.ElapsedMS
	}
	return a.auraTime(b.clockTime, b.ss)
}

func (b *effectClockBatch) auraEligible(scene *Scene, a AreaEffect, event auraEvent, c auraContact, now int64) bool {
	r := a.Aura
	kind := "exit"
	if event.Enter {
		kind = "enter"
	}
	if event.Reason == "turn_start" || event.Reason == "turn_end" {
		kind = event.Reason
	}
	if r.Trigger != kind || c.Fired || now < c.NextMS {
		return false
	}
	if b.ss.CombatSceneID != scene.ID {
		return true
	}
	turn, round := combatAuraPeriod(scene)
	return !(r.Limit == "turn" && c.Turn == turn || r.Limit == "round" && c.Round == round)
}

func (b *effectClockBatch) auraConsequence(scene *Scene, a AreaEffect, cid string) error {
	reg, err := b.areaRegistry()
	if err != nil {
		return err
	}
	if a.Aura.Action != "" {
		return b.runAuraAction(scene, cid, a.Aura.Action)
	}
	d := reg.mechanics.effects[a.EffectID]
	if d == nil {
		return fmt.Errorf("Эффект ауры недоступен")
	}
	if d.periodic != nil {
		return b.areaTickRecipients(a, []string{cid})
	}
	before := b.ss.CharacterInstances[cid]
	if len(before.TimedEffects) >= maxTimedEffects {
		return fmt.Errorf("Превышен лимит эффектов персонажа")
	}
	c := cloneCharacterInstance(before)
	e := a.timed(cid, -1)
	if e.Source.CharacterID == "" {
		e.Source.CharacterID = a.Aura.CharacterID
	}
	if a.Aura.GrantSeconds > 0 {
		e.RemainingMS = a.Aura.GrantSeconds * 1000
	}
	if b.ss.EffectTimeDisabled {
		e.RemainingMS = 0
		e.Permanent = true
	}
	c.TimedEffects = append(c.TimedEffects, e)
	return b.stageAreaGrants(before, c, reg, nil)
}

// A moving source may cross many characters in one sample. Apply the same
// linked grants as the full reconciliation, touching just one recipient.
func (b *effectClockBatch) updateAuraGrant(a AreaEffect, cid string, enter bool) error {
	old := b.ss.CharacterInstances[cid]
	index := slices.IndexFunc(old.TimedEffects, func(e TimedEffect) bool { return e.AreaID == a.ID })
	if enter == (index >= 0) {
		return nil
	}
	reg, err := b.areaRegistry()
	if err != nil {
		return err
	}
	c := cloneCharacterInstance(old)
	var ticks []TimedEffect
	if enter {
		e := a.timed(cid, -1)
		e.AreaID = a.ID
		c.TimedEffects = append(c.TimedEffects, e)
		if d := reg.mechanics.effects[a.EffectID]; d != nil && d.periodic != nil && (a.immediate(d) || b.ss.EffectTimeDisabled) {
			ticks = append(ticks, e)
		}
	} else {
		c.TimedEffects = slices.Delete(c.TimedEffects, index, index+1)
	}
	return b.stageAreaGrants(old, c, reg, ticks)
}

func (b *effectClockBatch) validateAuraMove() error {
	total := 0
	for cid := range b.ss.timedRecipients {
		total += len(b.ss.CharacterInstances[cid].TimedEffects)
	}
	for cid := range b.changed {
		if _, ok := b.ss.timedRecipients[cid]; !ok {
			total += len(b.ss.CharacterInstances[cid].TimedEffects)
		}
	}
	if total > maxCampaignTimedEffects {
		return fmt.Errorf("Превышен лимит эффектов кампании")
	}
	for a := range b.auraWrites {
		if a.Trigger == "inside" && len(a.Contacts) > maxAreaRecipients {
			return fmt.Errorf("Превышен лимит получателей ауры")
		}
	}
	return nil
}

// Membership invalidations come from actual mutations (including doors,
// activation and removal), never from drawing, reading or previewing a path.
func (b *effectClockBatch) reconcileAuras() error {
	if b.clockTime.IsZero() {
		b.clockTime = time.Now()
	}
	for _, sid := range defs.SortedIDs(b.ss.Scenes) {
		scene := b.ss.Scenes[sid]
		active := false
		for i := len(scene.Areas) - 1; i >= 0; i-- {
			a := scene.Areas[i]
			if a.Aura == nil {
				continue
			}
			t, ok := a.auraSource(scene)
			if !ok {
				b.areaStage(scene, slices.Delete(slices.Clone(scene.Areas), i, i+1))
				continue
			}
			if floor := tokenFloorID(scene, t); a.FloorID != floor {
				next := slices.Clone(scene.Areas)
				next[i].FloorID = floor
				b.areaStage(scene, next)
			}
			disabled := !a.Aura.active(b.ss.CombatSceneID == sid) || a.Paused
			active = active || !disabled
			now := b.auraClock(scene, a)
			turn, round := combatAuraPeriod(scene)
			for cid, c := range a.Aura.Contacts {
				_, exists := b.ss.CharacterInstances[cid]
				if !exists || (!c.Inside && !c.Fired && c.NextMS <= now &&
					!(b.ss.CombatSceneID == sid && (a.Aura.Limit == "turn" && c.Turn == turn || a.Aura.Limit == "round" && c.Round == round))) {
					delete(b.mutableAura(scene, i).Contacts, cid)
				} else if disabled && c.Inside {
					c.Inside = false
					if c.Fired || c.NextMS > now {
						b.mutableAura(scene, i).Contacts[cid] = c
					} else {
						delete(b.mutableAura(scene, i).Contacts, cid)
					}
				}
			}
		}
		if active {
			for _, event := range b.ss.auraEvents(scene, nil, "membership") {
				if _, err := b.acceptAuraContact(scene, event, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// The state cache is keyed by the committed character revision. A movement
// transaction needs to evaluate its draft before that revision advances.
func (b *effectClockBatch) blockedDuringMove(t Token) (bool, error) {
	if _, changed := b.changed[t.CharacterInstanceID]; !changed {
		return false, nil
	}
	delete(b.ss.combatBlockCache, t.CharacterInstanceID)
	err := b.ss.tokenStateBlockError(t)
	delete(b.ss.combatBlockCache, t.CharacterInstanceID)
	if err == errCombatTokenState {
		return true, nil
	}
	return false, err
}

// Keep ordinary wall/area grants on the accepted prefix of the path. A
// split must not apply the same crossing grant twice within a single sample.
func (b *effectClockBatch) applyAuraMove(scene *Scene, path auraPath, events []auraEvent, ignore bool) (Token, bool, error) {
	old := path.From
	b.sweeping = true
	defer func() { b.sweeping = false }()
	var seen []crossingHit
	for len(events) > 0 || old.X != path.To.X || old.Y != path.To.Y {
		fraction := 1.0
		if len(events) > 0 {
			fraction = events[0].Fraction
		}
		next := path.at(fraction)
		hits, err := movementCrossings(b.ss, scene, old.FloorID, auraPoint(old), auraPoint(next), ignore)
		if err != nil {
			return old, false, err
		}
		var added []crossingHit
		for _, h := range hits {
			if h.Rule.Duration == nil || slices.ContainsFunc(seen, func(p crossingHit) bool {
				return p.Rule.Effect == h.Rule.Effect && *p.Rule.Duration == *h.Rule.Duration
			}) {
				continue
			}
			added = append(added, h)
			seen = append(seen, h)
		}
		if len(seen) > maxSpatialGrants {
			return old, false, fmt.Errorf("Слишком много пространственных эффектов")
		}
		if len(added) > 0 {
			reg, err := b.areaRegistry()
			if err != nil {
				return old, false, err
			}
			c, err := applyCrossingGrants(b.ss, reg, b.ss.CharacterInstances[old.CharacterInstanceID], added)
			if err != nil {
				return old, false, err
			}
			b.stage(c)
			b.markMechanical(c.ID)
		}
		boundary, transit := b.ss.realtimeAreaEntries(scene, old, next)
		for len(events) > 0 && events[0].Fraction == fraction {
			if _, err := b.applyAuraEvent(scene, events[0]); err != nil {
				return old, false, err
			}
			events = events[1:]
			if b.realtimeCheck != nil {
				break
			}
		}
		if err = b.reconcileRealtimeMove(scene, old, next, boundary, transit); err != nil {
			return old, false, err
		}
		if blocked, err := b.blockedDuringMove(next); err != nil {
			return old, false, err
		} else if blocked {
			return next, true, b.validateAuraMove()
		}
		if b.realtimeCheck != nil {
			return next, false, b.validateAuraMove()
		}
		old = next
	}
	return path.To, false, b.validateAuraMove()
}
