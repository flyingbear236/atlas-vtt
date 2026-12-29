package server

import (
	"errors"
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
	if a.RemainingMS < 0 && r.IntervalMS > 0 && !r.periodicInside() && !b.clockTime.IsZero() {
		r.ElapsedMS = a.auraTime(b.clockTime, b.ss, scene)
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

func auraPassage(reason string) bool {
	return reason == "move" || reason == "walk" || reason == "push" || reason == "pull"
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
	kind := auraEventKind(event)
	hidx := auraHistoryIndex(kind)
	h := c.History[hidx]
	phase := event.Reason == "turn_start" || event.Reason == "turn_end"
	if !phase && c.Inside == event.Enter || phase && (!c.Inside || h.Phase == scene.Initiative.TurnID+event.Reason) {
		return false, nil
	}
	if b.clockTime.IsZero() {
		b.clockTime = time.Now()
	}
	r := b.mutableAura(scene, i)
	// Unlimited inside auras with the effect's own interval can sleep
	// while empty. Advance only their phase, never bill an arriving target
	// for intervals when there was nobody inside.
	if !phase && event.Enter && len(r.Contacts) == 0 && a.RemainingMS < 0 && r.hasTrigger("inside") && !r.periodicInside() &&
		!b.ss.EffectTimeDisabled && b.ss.sceneMode(scene.ID) == realTime {
		if d := b.ss.Ruleset.Registry.mechanics.effects[a.EffectID]; d != nil && d.periodic != nil && !a.immediate(d) {
			if !a.anchor.IsZero() {
				elapsed := max(int64(0), b.clockTime.Sub(a.anchor).Milliseconds())
				scene.Areas[i].ProgressMS = (a.ProgressMS + elapsed) % d.interval(b.ss.realInterval())
			}
			scene.Areas[i].anchor = b.clockTime
		}
	}
	if phase {
		h.Phase = scene.Initiative.TurnID + event.Reason
	} else {
		c.Inside = event.Enter
		if !event.Enter && r.TokenID == "" && len(b.ss.effectLinkSources[cid]) > 0 {
			if err := b.releaseAreaLink(a, cid, false); err != nil {
				return false, err
			}
		}
	}
	inside := r.hasTrigger("inside")
	applied := false
	now := b.auraClock(scene, a)
	if r.periodicInside() && !phase {
		if event.Enter {
			c.NextMS = now + r.IntervalMS
		} else {
			// A movement sample can arrive just before the clock wake. Settle
			// intervals already completed before removing the confirmed contact.
			if auraPassage(event.Reason) && b.ss.sceneMode(scene.ID) == realTime && !b.ss.EffectTimeDisabled && c.NextMS > 0 && c.NextMS <= now {
				ticks := (now-c.NextMS)/r.IntervalMS + 1
				if ticks > 32 {
					return false, fmt.Errorf("Обрабатываются пропущенные интервалы ауры, повторите перемещение")
				}
				for j := int64(0); j < ticks; j++ {
					if err := b.areaTickRecipients(scene, a, []string{cid}); err != nil {
						return false, err
					}
					applied = true
				}
			}
			c.NextMS = 0
		}
	}
	allowed := b.ss.acceptsSpatial(scene, cid)
	fire := allowed && b.auraEligible(scene, a, event, c, now)
	if inside && !r.periodicInside() && applyLinked && !phase {
		if err := b.updateAuraGrant(scene, a, cid, event.Enter); err != nil {
			return false, err
		}
		applied = allowed && event.Enter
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
			if !b.sweeping || !auraPassage(event.Reason) && event.Reason != "placement" || b.ss.CombatSceneID != "" {
				fire = false
			} else {
				b.realtimeCheck = &event
			}
		default:
			if err := b.auraConsequence(scene, a, event); err != nil {
				return false, err
			}
			applied = true
		}
		if fire && b.ss.CombatSceneID == scene.ID {
			h.Turn, h.Round = combatAuraPeriod(scene.Initiative)
		}
		switch {
		case !fire:
		case r.Repeat == "once":
			h.Fired = true
		case r.Repeat == "interval" && !r.periodicInside():
			h.NextMS = now + r.IntervalMS
		}
	}
	if applied && scene.NPCBehavior != nil && r.Action == "" {
		if d := b.ss.Ruleset.Registry.mechanics.effects[a.EffectID]; d != nil && d.threat {
			b.npcThreats.add(b.ss, scene, event.Target, auraPoint(event.Source), b.clockTime)
		}
	}
	turn, round := combatAuraPeriod(scene.Initiative)
	c.History[hidx] = h
	if !c.keep(r.auraRule, now, b.ss.CombatSceneID == scene.ID, turn, round) {
		delete(r.Contacts, cid)
	} else {
		r.Contacts[cid] = c
	}
	if r.periodicInside() && len(r.Contacts) > maxAreaRecipients {
		return false, fmt.Errorf("Превышен лимит получателей ауры")
	}
	if !phase && auraPassage(event.Reason) && b.ss.sceneMode(scene.ID) == realTime && scene.NPCBehavior != nil {
		scene.npcWork.AuraContacts++
	}
	return true, nil
}

func (b *effectClockBatch) auraClock(scene *Scene, a AreaEffect) int64 {
	if b.ss.CombatSceneID == scene.ID {
		return a.Aura.ElapsedMS
	}
	return a.auraTime(b.clockTime, b.ss, scene)
}

func (b *effectClockBatch) auraEligible(scene *Scene, a AreaEffect, event auraEvent, c auraContact, now int64) bool {
	r := a.Aura
	kind := auraEventKind(event)
	if !r.hasTrigger(kind) {
		return false
	}
	h := c.History[auraHistoryIndex(kind)]
	if h.Fired || now < h.NextMS {
		return false
	}
	if b.ss.CombatSceneID != scene.ID {
		return true
	}
	turn, round := combatAuraPeriod(scene.Initiative)
	return !(r.Limit == "turn" && turn != "" && h.Turn == turn || r.Limit == "round" && round != "" && h.Round == round)
}

func (b *effectClockBatch) auraConsequence(scene *Scene, a AreaEffect, event auraEvent) error {
	cid := event.Target.CharacterInstanceID
	reg, err := b.areaRegistry()
	if err != nil {
		return err
	}
	if a.Aura.Action != "" {
		return b.runAuraAction(scene, event, a.Aura.Action)
	}
	d := reg.mechanics.effects[a.EffectID]
	if d == nil {
		return fmt.Errorf("Эффект ауры недоступен")
	}
	if d.periodic != nil {
		return b.areaTickRecipients(scene, a, []string{cid})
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
	return b.stageAreaGrants(before, c, reg, nil, nil)
}

// A moving source may cross many characters in one sample. Apply the same
// linked grants as the full reconciliation, touching just one recipient.
func (b *effectClockBatch) updateAuraGrant(scene *Scene, a AreaEffect, cid string, enter bool) error {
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
		e.dormant = !b.ss.acceptsSpatial(scene, cid)
		c.TimedEffects = append(c.TimedEffects, e)
		if d := reg.mechanics.effects[a.EffectID]; !e.dormant && d != nil && d.periodic != nil && (a.immediate(d) || b.ss.EffectTimeDisabled) {
			ticks = append(ticks, e)
		}
	} else {
		c.TimedEffects = slices.Delete(c.TimedEffects, index, index+1)
	}
	return b.stageAreaGrants(old, c, reg, ticks, nil)
}

func (b *effectClockBatch) validateAuraMove() error {
	if err := b.flushAreaParents(); err != nil {
		return err
	}
	if b.ss.effectTotal(b.changed) > maxCampaignTimedEffects {
		return fmt.Errorf("Превышен лимит эффектов кампании")
	}
	for a := range b.auraWrites {
		if a.hasTrigger("inside") && len(a.Contacts) > maxAreaRecipients {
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
			active = b.reconcileAuraBinding(scene, i) || active
		}
		if active {
			for _, event := range b.ss.auraEventsAt(scene, nil, "membership", b.clockTime) {
				if _, err := b.acceptAuraContact(scene, event, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (b *effectClockBatch) reconcileAuraBinding(scene *Scene, i int) bool {
	a := scene.Areas[i]
	if a.Aura == nil {
		return false
	}
	t, ok := a.auraSource(scene)
	if !ok || !a.parentActive(b.ss, scene) {
		b.areaStage(scene, slices.Delete(slices.Clone(scene.Areas), i, i+1))
		return false
	}
	if floor := tokenFloorID(scene, t); a.FloorID != floor {
		next := slices.Clone(scene.Areas)
		next[i].FloorID = floor
		b.areaStage(scene, next)
	}
	disabled := !a.Aura.active(b.ss.CombatSceneID == scene.ID) || a.Paused
	now := b.auraClock(scene, a)
	turn, round := combatAuraPeriod(scene.Initiative)
	for cid, c := range a.Aura.Contacts {
		_, exists := b.ss.CharacterInstances[cid]
		if !exists || !c.keep(a.Aura.auraRule, now, b.ss.CombatSceneID == scene.ID, turn, round) {
			delete(b.mutableAura(scene, i).Contacts, cid)
		} else if disabled && c.Inside {
			c.Inside = false
			if a.Aura.periodicInside() {
				c.NextMS = 0
			}
			if c.keep(a.Aura.auraRule, now, b.ss.CombatSceneID == scene.ID, turn, round) {
				b.mutableAura(scene, i).Contacts[cid] = c
			} else {
				delete(b.mutableAura(scene, i).Contacts, cid)
			}
		}
	}
	return !disabled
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
	individual := !ignore && len(b.ss.movementPassages(old.CharacterInstanceID, "move")) != 0
	b.sweeping = true
	defer func() { b.sweeping = false }()
	var seen []crossingHit
	start := 0.0
	for len(events) > 0 || old.X != path.To.X || old.Y != path.To.Y {
		fraction := 1.0
		if len(events) > 0 {
			fraction = events[0].Fraction
		}
		next := path.at(fraction)
		if individual {
			limits := b.ss.movementLimits(old, "move")
			if issue := scene.obstacleMovementIssue(limits.presets, old.FloorID, auraPoint(old), auraPoint(next), limits.passage); issue != "" {
				b.movementStop = errors.New(issue)
				return old, true, b.validateAuraMove()
			}
		}
		if err := b.ss.checkMovementLinks(scene, old, auraPoint(next), "", b.clockTime); err != nil {
			b.movementStop = err
			return old, true, b.validateAuraMove()
		}
		followers, err := b.ss.followerPaths(scene, old, auraPoint(next), b.clockTime, false)
		if err != nil {
			b.movementStop = err
			return old, true, b.validateAuraMove()
		}
		if err := b.stageFollowers(scene, followers, false); err != nil {
			return old, false, err
		}
		hits, err := movementCrossingsAt(b.ss, scene, old.FloorID, auraPoint(old), auraPoint(next), ignore, true)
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
		if err := b.applyMovementGrants(scene, old, added, start, fraction); err != nil {
			return old, false, err
		}
		b.sight.record(b.ss, scene, auraPath{old, next}, start, fraction)
		boundary, transit := b.ss.realtimeAreaEntries(scene, old, next)
		for len(events) > 0 && events[0].Fraction == fraction {
			cid := events[0].Target.CharacterInstanceID
			changed, err := b.applyAuraEvent(scene, events[0])
			if err != nil {
				return old, false, err
			}
			if _, staged := b.before[cid]; changed && staged {
				b.captureImpact("", "", cid, []string{cid}, &fraction)
			}
			events = events[1:]
			if b.realtimeCheck != nil {
				break
			}
		}
		b.realtime = &realtimeImpactPath{scene: scene, from: old, to: next, start: start, end: fraction}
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
		old, start = next, fraction
	}
	return path.To, false, b.validateAuraMove()
}

// Deadlines are expressed on the aura clock, separately for every character.
// This pass reads only confirmed contacts, never queries geometry.
func (r *auraBinding) nextInsideTick() int64 {
	next := int64(-1)
	for _, c := range r.Contacts {
		if c.Inside && c.NextMS > 0 && (next < 0 || c.NextMS < next) {
			next = c.NextMS
		}
	}
	return next
}

func (b *effectClockBatch) tickInsideAura(scene *Scene, a AreaEffect, r *auraBinding, until int64, combat bool) error {
	if next := r.nextInsideTick(); next < 0 || next > until {
		return nil
	}
	if len(r.Contacts) > maxAreaRecipients {
		return fmt.Errorf("Превышен лимит получателей ауры")
	}
	// Clone before changing deadlines: rollback keeps the committed map intact.
	r.Contacts = maps.Clone(r.Contacts)
	ids := defs.SortedIDs(r.Contacts)
	for {
		next := r.nextInsideTick()
		if next < 0 || next > until {
			return nil
		}
		recipients := make([]string, 0, len(ids))
		for _, cid := range ids {
			c := r.Contacts[cid]
			if !c.Inside || c.NextMS != next {
				continue
			}
			recipients = append(recipients, cid)
			c.NextMS += r.IntervalMS
			r.Contacts[cid] = c
		}
		if combat {
			if err := b.reserveCombatTicks(int64(len(recipients))); err != nil {
				return err
			}
		}
		if err := b.tickArea(scene, a, recipients); err != nil {
			return err
		}
	}
}
