package server

import (
	"container/heap"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

var errNPCBacklog = errors.New("сервер ещё обрабатывает события движения NPC")
var errNPCStorage = errors.New("не удалось сохранить событие NPC")

// Exact circle and contour crossings partition the segment into intervals
// on which the static area's membership is constant. Return the first
// representable pose on the new side, so the existing area engine can use
// its normal boundary rules (including exits from a closed disk).
func npcStaticBoundary(ss *Session, scene *Scene, a AreaEffect, path auraPath) (float64, bool) {
	cuts := staticAreaCuts(ss, scene, a, path)
	if len(cuts) == 0 {
		return 0, false
	}
	test := func(f float64) bool { return a.contains(scene, path.at(f), ss.Ruleset.obstaclePlan) }
	inside := test(0)
	last := 0.
	for i := 1; i < len(cuts); i++ {
		f := (cuts[i-1] + cuts[i]) / 2
		if test(f) != inside {
			return visibleBoundary(last, f, func(at float64) bool { return test(at) != inside }), true
		}
		last = f
	}
	if test(1) != inside {
		return visibleBoundary(last, 1, func(at float64) bool { return test(at) != inside }), true
	}
	return 0, false
}

func staticAreaCuts(ss *Session, scene *Scene, a AreaEffect, path auraPath) []float64 {
	from, to := auraPoint(path.From), auraPoint(path.To)
	radius := a.extentWorld(scene)
	if !(radius > 0 && radius <= maxAreaWorldRadius) || !circleBounds(a.Center, radius+1e-8).Intersects(segmentBounds(from, to)) {
		return nil
	}
	return a.geometry(scene, ss.Ruleset.obstaclePlan).pathCuts(path)
}

func npcWalkingSpeed(r *npcRoute, token Token, local []EffectGrant) (float64, error) {
	// Reuse the movement multiplier that the same effects apply in combat.
	// The route's explicit speed is independent of turn resource refills.
	base := r.scene.npcBaseSpeed(r.destination.Speed)
	stat := movementResourceID(r.ss.Ruleset.Registry.Stats)
	if stat == "" {
		return base, nil
	}
	registry, err := r.ss.movementRegistry()
	if err != nil {
		return 0, err
	}
	c := r.ss.CharacterInstances[token.CharacterInstanceID]
	var effective EffectiveCharacter
	if len(local) == 0 {
		effective, err = characterStatsForRegistry(c, registry)
	} else {
		preset := registry.Presets[c.PresetID]
		effective, err = projectSpatialCharacterStats(c, &preset, registry, local, nil)
	}
	if err != nil {
		return 0, err
	}
	cost, err := budgetMultiplier(effective, stat)
	if err != nil {
		return 0, err
	}
	factor, _ := cost.Float64()
	if factor == 0 {
		return base, nil
	}
	return max(.001, min(10000, base/factor)), nil
}

func (s *Server) npcTravelStep(r *npcRoute, from Token, point geom.ScenePoint, start time.Time) (npcRouteStep, error) {
	ss, scene := r.ss, r.scene
	limits := ss.movementLimits(from, "move")
	if (len(limits.passage) != 0 || len(r.step.passage) != 0) && !scene.movementAllowed(from.FloorID, auraPoint(from), point, limits) {
		return npcRouteStep{}, fmt.Errorf("%s", movementBlockedIssue)
	}
	to := from
	to.X, to.Y = point.X, point.Y
	heading := math.Atan2(to.Y-from.Y, to.X-from.X) * 180 / math.Pi
	to.LookAngle = math.Mod(heading+360, 360)
	// Face the leg from its start, including when a contact cuts it short.
	// Only a stationary turn interpolates between different headings.
	from.LookAngle = to.LookAngle
	path := auraPath{from, to}
	fraction := 1.
	var local []crossingHit
	var areaBoundary map[string]float64
	for _, a := range scene.Areas {
		if a.Paused || a.Aura != nil || a.FloorID != from.FloorID {
			continue
		}
		if f, ok := npcStaticBoundary(ss, scene, a, path); ok {
			fraction = min(fraction, f)
			if areaBoundary == nil {
				areaBoundary = map[string]float64{}
			}
			areaBoundary[a.ID] = f
		}
		if a.contains(scene, from, ss.Ruleset.obstaclePlan) {
			if err := collectCrossing(&local, a.CrossingEffects, "move", "", "area:"+a.ID, false); err != nil {
				return npcRouteStep{}, err
			}
		}
	}
	hits, err := movementCrossingsAt(ss, scene, from.FloorID, auraPoint(from), point, false, true)
	if err != nil {
		return npcRouteStep{}, err
	}
	for i, h := range hits {
		if id, ok := strings.CutPrefix(h.Source, "area:"); ok {
			if f, ok := areaBoundary[id]; ok {
				h.Fraction = f
				hits[i] = h
			}
		}
		if h.Rule.Duration != nil {
			fraction = min(fraction, h.Fraction)
		}
		if h.Rule.Duration == nil && h.Fraction <= fraction && strings.HasPrefix(h.Source, "obstacle:") {
			local = append(local, h)
		}
	}
	grants := localCrossingGrants(local)
	speed, err := npcWalkingSpeed(r, from, grants)
	if err != nil {
		return npcRouteStep{}, err
	}
	distance := npcDistance(auraPoint(from), point)
	// Keep conversions bounded, even with extreme maps or a huge multiplier.
	if distance > speed*3600 {
		fraction = min(fraction, speed*3600/distance)
	}
	var contacts []auraEvent
	if scene.hasAuras() {
		contacts = ss.auraEventsAt(scene, &path, "move", start)
		if len(contacts) > 0 {
			fraction = min(fraction, contacts[0].Fraction)
		}
	}
	to = path.at(fraction)
	if fraction < 1 && len(limits.passage) != 0 && scene.ObstacleSettings.Collisions {
		// An effect on a crossed edge splits a valid leg. Commit the first
		// free pose on the new side, so the next leg cannot repeat the hit.
		index := scene.obstacleIndex(scene.Floors[from.FloorID], limits.presets)
		// Probe locally. A bisection over the rest of the leg can land
		// on another wall and skip everything between the two crossings.
		for delta := 0x1p-52; fraction < 1 && index.containsPoint(auraPoint(to)); delta *= 2 {
			fraction = min(1, fraction+delta)
			to = path.at(fraction)
		}
	}
	step := npcRouteStep{path: auraPath{from, to}, start: start, end: start.Add(npcStepDuration(distance*fraction, speed)), phase: "move", speed: speed, local: grants, passage: limits.passage}
	for _, h := range hits {
		if h.Rule.Duration != nil && h.Fraction <= fraction {
			h.Fraction = 1
			step.hits = append(step.hits, h)
		}
	}
	for _, e := range contacts {
		if e.Fraction > fraction {
			break
		}
		step.contacts = append(step.contacts, e)
	}
	return step, nil
}

// Verify the stationary participant of the planned relative segment. A
// manual trajectory invalidates and rebuilds affected schedules after it
// commits. This check is also a guard for externally replaced poses.
func matchingNPCContact(scene *Scene, mover string, event auraEvent, at time.Time) bool {
	if event.Source.ID == "" {
		a, ok := findAura(scene, event.AreaID)
		if !ok {
			return false
		}
		t, ok := a.auraSourceAt(scene, at)
		if !ok || t.ID != "" || t.FloorID != event.Source.FloorID || auraPoint(t) != auraPoint(event.Source) {
			return false
		}
	}
	for _, t := range []Token{event.Source, event.Target} {
		if t.ID == "" || t.ID == mover {
			continue
		}
		cur := scene.tokenAt(t.ID, at)
		if cur.ID == "" || cur.FloorID != t.FloorID || cur.CharacterInstanceID != t.CharacterInstanceID ||
			cur.TransitionRevision != t.TransitionRevision || npcDistance(auraPoint(cur), auraPoint(t)) > 1e-8 || !slices.Equal(cur.OwnerIDs, t.OwnerIDs) {
			return false
		}
	}
	return true
}

// Personal effect expirations and periodic ticks can overtake a long
// segment. Use their existing anchors and interval calculation. The clock
// batch at this boundary is the ordinary campaign effect executor.
func (r *npcRoute) nextEffectDeadline(step npcRouteStep) time.Time {
	ss, scene := r.ss, r.scene
	if ss.EffectTimeDisabled || ss.sceneMode(scene.ID) != realTime || ss.Ruleset.Registry.mechanics == nil {
		return time.Time{}
	}
	mechanics := ss.Ruleset.Registry.mechanics
	interval := ss.realInterval()
	var deadline time.Time
	add := func(anchor time.Time, ms int64) {
		if anchor.IsZero() || ms < 0 {
			return
		}
		at := anchor.Add(time.Duration(ms) * time.Millisecond)
		if at.Before(step.start) {
			at = step.start
		}
		if deadline.IsZero() || at.Before(deadline) {
			deadline = at
		}
	}
	cid := step.path.From.CharacterInstanceID
	for _, e := range ss.CharacterInstances[cid].TimedEffects {
		d := mechanics.effects[e.EffectID]
		if (ss.sim == nil && !ss.inBattle(cid) || ss.sim != nil && ss.sim.timers[cid]) && d != nil && !e.Paused && !e.Permanent && e.AreaID == "" && !e.immediate(d) {
			add(e.anchor, nextEventMS(e, d, interval))
		}
	}
	for _, a := range scene.Areas {
		if a.FloorID != r.floor || a.Paused || !ss.acceptsSpatial(scene, cid) {
			continue
		}
		d := mechanics.effects[a.EffectID]
		if a.Aura != nil {
			if !a.Aura.active(false) {
				continue
			}
			// A source's expiration also invalidates its upcoming entry.
			if a.Aura.TokenID == r.tokenID {
				add(a.anchor, a.RemainingMS)
			}
			c := a.Aura.Contacts[cid]
			if !c.Inside {
				continue
			}
			add(a.anchor, a.RemainingMS)
			if a.Aura.periodicInside() {
				add(a.anchor, max(int64(0), c.NextMS-a.Aura.ElapsedMS))
				continue
			}
			if !a.Aura.hasTrigger("inside") {
				continue
			}
		} else if !a.contains(scene, step.path.From, ss.Ruleset.obstaclePlan) {
			continue
		} else {
			add(a.anchor, a.RemainingMS)
		}
		if d != nil && d.periodic != nil && !a.immediate(d) {
			add(a.anchor, d.interval(interval)-a.ProgressMS)
		}
	}
	return deadline
}

// A clock, save or manual takeover can interrupt a legal crossing exactly
// on an edge. Leaving an edge is always legal, so never save that pose.
func (r *npcRoute) checkpointBeforeWall(step npcRouteStep, next Token) Token {
	if step.phase != "move" || len(step.passage) == 0 || !r.scene.ObstacleSettings.Collisions {
		return next
	}
	presets := r.ss.Ruleset.obstaclePlan
	if r.scene.obstacleIndex(r.scene.Floors[next.FloorID], presets).containsPoint(auraPoint(next)) {
		from := auraPoint(step.path.From)
		p := r.scene.ruleMovementPrefix(next.FloorID, from, auraPoint(next), tokenMovementLimits{presets: presets, passage: step.passage})
		next.X, next.Y = p.X, p.Y
	}
	return next
}

func (r *npcRoute) withEffectDeadline(step npcRouteStep) npcRouteStep {
	step.phaseEnd = step.end
	deadline := r.nextEffectDeadline(step)
	if deadline.IsZero() || deadline.After(step.end) {
		return step
	}
	step.clock = true
	if deadline.Before(step.end) {
		step.path.To = r.checkpointBeforeWall(step, step.pose(deadline))
		step.end = deadline
		step.hits, step.contacts = nil, nil
	}
	return step
}

func (s *Server) advanceNPCEvents(now time.Time) error {
	return s.advanceNPCWork(now, s.actor == nil)
}

func (s *Server) advanceNPCWork(now time.Time, includeDecisions bool) error {
	if s.actor != nil {
		if err := s.sessions[s.actor.id].boundaryError(); err != nil {
			return err
		}
	}
	started := time.Now()
	if a := s.actor; a != nil && !s.stopping && len(s.npcEvents) > 0 && !s.npcEvents[0].deadline().After(now) {
		// Charge elapsed work (including durable writes) only against starting
		// new trips. Reserve half of the actor's time for commands and
		// projections under sustained load. Debt expires within one clock tick.
		defer func() {
			end := time.Now()
			next := maxTime(a.decisionAfter, started).Add(2 * end.Sub(started))
			a.decisionAfter = end.Add(min(next.Sub(end), 250*time.Millisecond))
		}()
	}
	for count := 0; count < maxNPCEventsPerWake; count++ {
		r := s.nextNPCWork(includeDecisions)
		if r == nil || r.deadline().After(now) {
			return nil
		}
		when := r.deadline()
		if s.actor != nil && !s.stopping && count > 0 && time.Since(started) >= 4*time.Millisecond {
			return errNPCBacklog
		}
		if r.decision {
			s.executeNPCDecision(r, now, when)
			continue
		}
		r.scene.npcWork.Events++
		if now.Sub(when) > 50*time.Millisecond {
			r.scene.npcWork.LateEvents++
		}
		if s.sessions[r.ss.ID] != r.ss || r.ss.Scenes[r.scene.ID] != r.scene || r.scene.npcRoutes[r.tokenID] != r {
			s.unscheduleNPC(r)
			continue
		}
		if when.Before(r.step.end) {
			if when.Equal(r.replicateAt) {
				r.replicateAt = time.Time{}
				s.refreshNPCNextStep(r, when)
				s.markNPCPlan(r)
			}
			if when.Equal(r.observeAt) {
				s.checkpointNPC(r, when, true, true)
			}
			s.scheduleNPCProjection(r, when)
			continue
		}
		s.unscheduleNPC(r)
		if err := s.executeNPCEvent(r, when); err != nil {
			if sim := r.ss.sim; sim != nil && errors.Is(err, errNPCStorage) {
				// The pose and its effects rolled back together. Keep the
				// original event and suspend the actor until the next flush.
				heap.Push(&s.npcEvents, r)
				if !sim.settling {
					s.holdBoundary(r.ss, simulationBoundary{at: when, npc: true}, err)
				}
				return err
			}
			r.reason = err.Error()
			s.changeNPCPlan(r)
			s.diagnostic(slog.LevelWarn, "npc.route_stopped", "scene", r.scene.ID, "token", r.tokenID, "error", err.Error())
			if errors.Is(err, errNPCStorage) {
				s.storageDegraded = true
				return err
			}
		}
	}
	if r := s.nextNPCWork(includeDecisions); r != nil && !r.deadline().After(now) {
		return errNPCBacklog
	}
	return nil
}

func (s *Server) executeNPCDecision(r *npcRoute, now, at time.Time) {
	r.scene.npcWork.Events++
	if now.Sub(r.deadline()) > 50*time.Millisecond {
		r.scene.npcWork.LateEvents++
	}
	if s.sessions[r.ss.ID] != r.ss || r.ss.Scenes[r.scene.ID] != r.scene || r.scene.npcPending[r.tokenID] != r {
		s.unscheduleNPC(r)
		return
	}
	s.decideNPC(r, at)
}

func (s *Server) settleNPCEvents(now time.Time) error {
	for range 8 {
		if err := s.advanceNPCWork(now, false); err != errNPCBacklog {
			return err
		}
	}
	return errNPCBacklog
}

func (s *Server) npcStepSight(r *npcRoute, old, next Token) *maneuverSight {
	if r.step.phase == "move" {
		old.LookAngle = r.step.path.From.LookAngle
	}
	sight := s.newManeuverSight(r.ss, r.scene, old)
	sight.markAutonomous()
	sight.record(r.ss, r.scene, auraPath{old, next}, 0, 1)
	return sight
}

func (s *Server) executeNPCEvent(r *npcRoute, at time.Time) error {
	scene, ss := r.scene, r.ss
	if ss.sceneMode(scene.ID) != realTime {
		s.unscheduleNPC(r)
		return nil
	}
	step := r.step
	old := scene.Tokens[r.tokenID]
	if old.ID == "" || npcAnchor(old) != scene.NPCOrders[r.tokenID].Anchor || !ss.auraNPC(old) ||
		scene.ID == ss.CombatSceneID || ss.tokenMovementError(scene, old) != nil {
		s.closeNPC(r)
		return nil
	}
	if r.geometry != npcGeometry(ss, scene, r.floor) {
		// A geometry change without a preceding checkpoint must never finish
		// a stale segment through a newly blocked edge.
		s.requestNPCPath(r, at)
		return nil
	}
	next := old
	next.X, next.Y, next.LookAngle = step.path.To.X, step.path.To.Y, step.path.To.LookAngle
	batch := &effectClockBatch{ss: ss, clockTime: at, sweeping: true}
	sight := s.npcStepSight(r, old, next)
	oldRevision, oldCharacter, oldCombat := scene.Revision, ss.CharacterRevision, ss.CombatSceneID
	oldBattle := ss.battle
	oldInitiative, oldManeuver, oldEpoch := scene.Initiative, scene.Maneuver, scene.RealtimeMoveEpoch
	oldHistory, oldAction, oldRoll, oldDirty := ss.ActionHistory, ss.ActionRevision, ss.RollRevision, s.dirty
	oldOrder := scene.NPCOrders[r.tokenID]
	committed := false
	defer func() {
		if committed {
			return
		}
		batch.rollback()
		ss.battle = oldBattle
		ss.CombatSceneID, ss.CharacterRevision = oldCombat, oldCharacter
		ss.ActionHistory, ss.ActionRevision, ss.RollRevision = oldHistory, oldAction, oldRoll
		scene.Tokens[old.ID] = old
		scene.NPCOrders[old.ID] = oldOrder
		scene.Revision, scene.Initiative, scene.Maneuver, scene.RealtimeMoveEpoch = oldRevision, oldInitiative, oldManeuver, oldEpoch
		scene.rebuildRuntime()
		s.dirty = oldDirty
	}()
	// The pending grants and contacts belong to precisely this committed
	// time boundary. A route replacement removes its one heap entry.
	boundary, transit := ss.realtimeAreaEntries(scene, old, next)
	if step.clock || boundary || len(transit) > 0 || len(step.contacts) > 0 {
		if err := batch.advanceReal(at, false, false); err != nil {
			return err
		}
		if _, changed := batch.areaBefore[scene]; changed {
			boundary, transit = ss.realtimeAreaEntries(scene, old, next)
		}
	}
	if err := batch.applyMovementGrants(scene, old, step.hits, 0, 1); err != nil {
		return err
	}
	for _, event := range step.contacts {
		if !matchingNPCContact(scene, old.ID, event, at) {
			continue
		}
		cid := event.Target.CharacterInstanceID
		changed, err := batch.applyAuraEvent(scene, event)
		if err != nil {
			return err
		}
		if _, staged := batch.before[cid]; changed && staged {
			fraction := 1.
			batch.captureImpact("", "", cid, []string{cid}, &fraction)
		}
		if batch.realtimeCheck != nil {
			break
		}
	}
	if err := batch.reconcileRealtimeMove(scene, old, next, boundary, transit); err != nil {
		return err
	}
	if batch.realtimeCheck != nil {
		for _, id := range defs.SortedIDs(scene.npcRoutes) {
			other := scene.npcRoutes[id]
			if other != r {
				s.checkpointNPC(other, at, true)
			}
		}
		oldRevision, oldDirty = scene.Revision, s.dirty
		initiative, err := batch.beginCombatAtAura(scene, next)
		if err != nil {
			return err
		}
		scene.Initiative, scene.Maneuver = initiative, batch.maneuver
		ss.battle = ss.transitionHistory(at)
		scene.RealtimeMoveEpoch = scene.Revision + 1
	}
	batch.commitManeuverChecks()
	if len(batch.changed) > 0 {
		ss.CharacterRevision++
	}
	poseChanged := !tokensEqual(old, next)
	if poseChanged {
		s.storeNPCPose(scene, old, next)
	} else if batch.hasChanges() || oldCombat != ss.CombatSceneID {
		scene.Revision++
		s.dirty = true
	}
	order := oldOrder
	order.Anchor = npcAnchor(next)
	if step.phase == "wait" {
		order.Goal.WaitMS = max(0, step.phaseEnd.Sub(at).Milliseconds())
	}
	if step.phase == "turn" {
		order.Turned = !at.Before(step.phaseEnd)
		order.Goal.TurnMS = max(0, step.phaseEnd.Sub(at).Milliseconds())
	}
	scene.NPCOrders[r.tokenID] = order
	s.dirty = s.dirty || step.phase != "move"
	// Effects and the corresponding checkpoint reach disk together. Quiet
	// waypoints and waits use the normal coalesced persistence flush.
	if batch.hasChanges() || len(batch.checks) > 0 || oldCombat != ss.CombatSceneID {
		s.dirty = true
		s.markTokenPose(ss, scene, r.tokenID)
		write := campaignWrite{Clocks: []*effectClockBatch{batch}}
		if oldCombat != ss.CombatSceneID || len(batch.checks) > 0 || ss.RollRevision != oldRoll || ss.ActionRevision != oldAction {
			write.Full = map[string]*Session{ss.ID: ss}
		}
		if err := s.persistLocked(write); err != nil {
			return fmt.Errorf("%w: %w", errNPCStorage, err)
		}
	} else if poseChanged || step.phase != "move" {
		s.markTokenPose(ss, scene, r.tokenID)
	}
	committed = true
	if len(batch.changed) > 0 && len(batch.checks) == 0 && oldCombat == ss.CombatSceneID {
		ss.retainUnchangedBlockStates(oldCharacter, batch.changed)
	}
	if ss.npcRecording != nil {
		ss.npcRecording.movement(r, at)
	}
	if oldCombat != ss.CombatSceneID {
		s.pauseSceneNPCs(scene)
		s.syncBattleClocks(ss, at)
		s.publishCombatHistory(ss, true)
	}
	sight.commitMemory(scene)
	s.commitFog(sight)
	if poseChanged && len(s.peers) > 0 {
		s.publishObservedAt(ss, s.npcRegistry(ss), scene.ID, "move", old, true, next, sight, at)
	}
	batch.publish(s, at)
	if oldCombat != ss.CombatSceneID {
		s.publishVisionChanges(ss, scene)
		s.publishMapState(ss, scene)
	} else {
		s.planNPC(r, at, false)
	}
	s.refreshNPCsAfterClock(batch, at)
	return nil
}
