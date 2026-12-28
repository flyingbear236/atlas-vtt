package server

import (
	"container/heap"
	"maps"
	"slices"
	"time"
)

type simulationSettings struct {
	Activity      string `json:"activity"`
	Scope         string `json:"scope"`
	CampaignDelay int    `json:"campaignDelay"`
	SceneDelay    int    `json:"sceneDelay"`
}

func (cfg simulationSettings) valid() bool {
	validDelay := func(n int) bool { return n == 0 || n == 15 || n == 30 || n == 60 || n == 300 }
	return (cfg.Activity == "" || cfg.Activity == "gm" || cfg.Activity == "members" || cfg.Activity == "always") &&
		(cfg.Scope == "" || cfg.Scope == "visited" || cfg.Scope == "all") &&
		validDelay(cfg.CampaignDelay) && validDelay(cfg.SceneDelay)
}

type timeMode uint8

const (
	frozenTime timeMode = iota
	realTime
	turnTime
)

// Only a falling edge starts a grace period. A cold load has no prior presence.
type activityGate struct {
	active      bool
	absentSince time.Time
}

func (g *activityGate) update(present bool, seconds int, now time.Time, next *time.Time) {
	if present || !g.active {
		g.active = present
		g.absentSince = time.Time{}
		return
	}
	if g.absentSince.IsZero() {
		g.absentSince = now
	}
	end := g.absentSince.Add(time.Duration(seconds) * time.Second)
	if !now.Before(end) {
		*g = activityGate{}
	} else if next.IsZero() || end.Before(*next) {
		*next = end
	}
}

// Derived indexes belong to the owning campaignActor. Presence is sampled
// on changes only. A timer batch never walks peers or the placement index.
type simulationState struct {
	campaign  activityGate
	gates     map[string]activityGate
	active    map[string]*Scene
	real      map[string]*Scene
	battle    map[string]bool
	timers    map[string]bool
	deadlines personalDeadlines
	byOwner   map[string]*personalDeadline
	npcRefs   map[string]map[CharacterTokenReference]struct{}
	// Lazily grouped only for shared characters used in projections.
	sceneRefs map[string]map[string][]string
	// Published counts are adjusted by the current transaction's drafts.
	total      int
	counts     map[string]int
	links      map[string][]string
	holders    map[string]map[string]bool
	placements map[string]bool
	next       time.Time
	// At most one failed boundary is held by the actor. Retry at the
	// original cutoff on a storage flush, never at the next wall time.
	pending  *simulationBoundary
	settling bool
	// Keep navigation for quick returns without retaining every visited map.
	recentNav []*Scene
}

type simulationBoundary struct {
	at           time.Time
	active, real map[string]*Scene
	leaving      map[string]bool
	npc          bool
	err          error
}

func (ss *Session) boundaryError() error {
	if ss != nil && ss.sim != nil && ss.sim.pending != nil {
		return ss.sim.pending.err
	}
	return nil
}

func (ss *Session) sceneMode(id string) timeMode {
	if ss.sim != nil && ss.sim.active[id] == nil {
		return frozenTime
	}
	if id != "" && ss.CombatSceneID == id {
		return turnTime
	}
	return realTime
}

func (ss *Session) combatants() map[string]bool {
	var ids map[string]bool
	if sc := ss.Scenes[ss.CombatSceneID]; sc != nil {
		ids = make(map[string]bool, len(sc.Initiative.Entries))
		for _, e := range sc.Initiative.Entries {
			if id := sc.Tokens[e.TokenID].CharacterInstanceID; id != "" {
				ids[id] = true
			}
		}
	}
	return ids
}

func (ss *Session) inBattle(cid string) bool {
	if ss.CombatSceneID == "" || cid == "" {
		return false
	}
	if ss.sim != nil {
		return ss.sim.battle[cid]
	}
	return ss.combatants()[cid]
}

func (ss *Session) characterMode(cid string) timeMode {
	if ss.inBattle(cid) {
		return ss.sceneMode(ss.CombatSceneID)
	}
	if ss.sim == nil {
		return realTime
	}
	for ref := range ss.characterReferences[cid] {
		if ss.sim.real[ref.SceneID] != nil {
			return realTime
		}
	}
	return frozenTime
}

func (ss *Session) acceptsSpatial(scene *Scene, cid string) bool {
	return ss.sceneMode(scene.ID) != frozenTime && (scene.ID == ss.CombatSceneID || !ss.inBattle(cid))
}

func (ss *Session) realRecipients() map[string]bool {
	if ss.sim == nil {
		return ss.timedRecipients
	}
	return ss.sim.timers
}
func (ss *Session) realScenes() map[string]*Scene {
	if ss.sim == nil {
		return ss.Scenes
	}
	return ss.sim.real
}

func (ss *Session) resetEffectIndex() {
	sim := ss.sim
	sim.total = 0
	sim.counts = make(map[string]int, len(ss.timedRecipients))
	sim.links = map[string][]string{}
	sim.holders = map[string]map[string]bool{}
	for cid := range ss.timedRecipients {
		ss.indexEffects(cid)
	}
}

// Keep only the identities of linked grants. Their full payload remains
// on the character. Unpublished changes and rollbacks leave this index alone.
func (ss *Session) indexEffects(cid string) {
	sim := ss.sim
	if sim == nil {
		return
	}
	effects := ss.CharacterInstances[cid].TimedEffects
	sim.total += len(effects) - sim.counts[cid]
	if len(effects) > 0 {
		sim.counts[cid] = len(effects)
	} else {
		delete(sim.counts, cid)
	}
	old := sim.links[cid]
	for _, aid := range old {
		delete(sim.holders[aid], cid)
		if len(sim.holders[aid]) == 0 {
			delete(sim.holders, aid)
		}
	}
	links := old[:0]
	for _, e := range effects {
		if e.AreaID == "" {
			continue
		}
		if sim.holders[e.AreaID] == nil {
			sim.holders[e.AreaID] = map[string]bool{}
		}
		sim.holders[e.AreaID][cid] = true
		links = append(links, e.AreaID)
	}
	if len(links) > 0 {
		sim.links[cid] = links
	} else {
		delete(sim.links, cid)
	}
}

func (ss *Session) effectTotal(changed map[string]bool) int {
	if sim := ss.sim; sim != nil {
		total := sim.total
		for cid := range changed {
			total += len(ss.CharacterInstances[cid].TimedEffects) - sim.counts[cid]
		}
		return total
	}
	total := 0
	for cid := range ss.timedRecipients {
		total += len(ss.CharacterInstances[cid].TimedEffects)
	}
	for cid := range changed {
		if !ss.timedRecipients[cid] {
			total += len(ss.CharacterInstances[cid].TimedEffects)
		}
	}
	return total
}

// One heap node per running character, not per token or effect. A command
// can inspect just the due subtree without popping uncommitted deadlines.
type personalDeadline struct {
	cid   string
	at    time.Time
	index int
}

type personalDeadlines []*personalDeadline

func (q personalDeadlines) Len() int { return len(q) }
func (q personalDeadlines) Less(i, j int) bool {
	return q[i].at.Before(q[j].at) || q[i].at.Equal(q[j].at) && q[i].cid < q[j].cid
}
func (q personalDeadlines) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].index, q[j].index = i, j
}
func (q *personalDeadlines) Push(x any) {
	d := x.(*personalDeadline)
	d.index = len(*q)
	*q = append(*q, d)
}
func (q *personalDeadlines) Pop() any {
	last := len(*q) - 1
	d := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	return d
}

func (q personalDeadlines) visitDue(now time.Time, i int, visit func(string) error) error {
	if i >= len(q) || now.Before(q[i].at) {
		return nil
	}
	if err := visit(q[i].cid); err != nil {
		return err
	}
	if err := q.visitDue(now, 2*i+1, visit); err != nil {
		return err
	}
	return q.visitDue(now, 2*i+2, visit)
}

func (sim *simulationState) stopTimer(cid string) {
	delete(sim.timers, cid)
	if d := sim.byOwner[cid]; d != nil {
		heap.Remove(&sim.deadlines, d.index)
		delete(sim.byOwner, cid)
	}
}

func (ss *Session) indexTimer(cid string, now time.Time) {
	sim := ss.sim
	if sim == nil {
		return
	}
	effects := ss.CharacterInstances[cid].TimedEffects
	if !ss.hasPersonalClock(cid) {
		sim.stopTimer(cid)
		return
	}
	// Existing owners retain their anchor through additional placements.
	if !sim.timers[cid] {
		if ss.characterMode(cid) != realTime {
			return
		}
		for i := range effects {
			effects[i].anchor = now
		}
		sim.timers[cid] = true
	}
	var due time.Time
	for _, e := range effects {
		if e.Permanent || e.Paused || e.AreaID != "" || e.hasBoundary() {
			continue
		}
		ms := int64(6000)
		if m := ss.Ruleset.Registry.mechanics; m != nil {
			if def := m.effects[e.EffectID]; def != nil {
				if e.immediate(def) {
					continue
				}
				if n := nextEventMS(e, def, ss.realInterval()); n >= 0 {
					ms = min(ms, n)
				} else if def.periodic == nil {
					continue
				}
			}
		}
		at := e.anchor.Add(time.Duration(ms) * time.Millisecond)
		if due.IsZero() || at.Before(due) {
			due = at
		}
	}
	if due.IsZero() {
		sim.stopTimer(cid)
		return
	}
	if d := sim.byOwner[cid]; d != nil {
		d.at = due
		heap.Fix(&sim.deadlines, d.index)
	} else {
		if sim.byOwner == nil {
			sim.byOwner = map[string]*personalDeadline{}
		}
		d := &personalDeadline{cid: cid, at: due}
		sim.byOwner[cid] = d
		heap.Push(&sim.deadlines, d)
	}
}

func (ss *Session) placementChanged(cid string) {
	if ss.sim != nil && cid != "" {
		delete(ss.sim.npcRefs, cid)
		delete(ss.sim.sceneRefs, cid)
		if ss.sim.placements == nil {
			ss.sim.placements = map[string]bool{}
		}
		ss.sim.placements[cid] = true
	}
}

// Waiting for user input (including during a turn) uses the scene's
// accumulated online time. No wall timestamp crosses a restart.
func (sc *Scene) gameMS(now time.Time) int64 {
	ms := sc.GameMS
	if !sc.gameAnchor.IsZero() {
		ms += max(0, now.Sub(sc.gameAnchor).Milliseconds())
	}
	return ms
}

func (ss *Session) gameNow(scene string, now time.Time) time.Time {
	if sc := ss.Scenes[scene]; sc != nil && ss.sim != nil {
		return time.UnixMilli(sc.gameMS(now))
	}
	return now
}

// Saves made before scene clocks stored absolute deadlines. They contain
// no last-online timestamp. Give a legacy wait at most one normal timeout
// on migration instead of comparing its Unix date with scene elapsed time.
func (ss *Session) migrateWaitClocks() bool {
	changed := false
	normalize := func(sc *Scene, d *time.Time) {
		if sc == nil || d.IsZero() {
			return
		}
		limit := time.UnixMilli(sc.GameMS).Add(actionStepLifetime)
		if d.After(limit) {
			*d = limit
			changed = true
		}
	}
	prompt := func(p *actionProgress) {
		for depth := 0; p != nil && depth <= maxActionCalls; depth++ {
			normalize(ss.Scenes[p.SceneID], &p.Deadline)
			if p.Call == nil {
				break
			}
			p = p.Call.Child
		}
	}
	for _, p := range ss.PendingActions {
		prompt(p)
	}
	if h := ss.battle; h != nil {
		normalize(ss.Scenes[h.Scene], &h.Deadline)
	}
	for _, sc := range ss.Scenes {
		if m := sc.Maneuver; m != nil {
			if m.Suspended != nil {
				prompt(m.Suspended.Progress)
			}
			if m.Wait != nil && m.Wait.Reaction != nil {
				prompt(m.Wait.Reaction.Progress)
			}
		}
		if sc.NPCBehavior == nil {
			continue
		}
		for id, a := range sc.NPCBehavior.Actors {
			if a.ResumeAt > sc.GameMS+86400000 {
				a.ResumeAt = sc.GameMS + int64(a.Settings.Resume)*1000
				sc.NPCBehavior.Actors[id] = a
				changed = true
			}
		}
	}
	return changed
}

func (s *Server) startSimulation(ss *Session, at time.Time) {
	if ss.migrateWaitClocks() {
		s.deferCampaign(ss)
		s.dirty = true
	}
	ss.sim = &simulationState{gates: map[string]activityGate{}, timers: map[string]bool{}, battle: ss.combatants()}
	ss.resetEffectIndex()
	// Saved grants already describe confirmed contacts. Do not generate
	// membership events just because the campaign was loaded.
	ss.areaModifiersDirty = false
	s.refreshSimulation(ss, at)
}

// Settle old owners at the exact boundary, then activate the new owners.
// A missed wake (e.g. while writing SQLite) must not extend a grace period.
func (s *Server) simulationDeadlines(ss *Session, now time.Time) {
	if ss == nil || ss.sim == nil {
		return
	}
	for ss.sim.pending == nil && !ss.sim.next.IsZero() && !ss.sim.next.After(now) {
		at := ss.sim.next
		s.refreshSimulation(ss, at)
	}
}

func (s *Server) refreshSimulation(ss *Session, at time.Time) {
	sim := ss.sim
	if sim == nil || sim.pending != nil {
		return
	}
	wasActive := sim.campaign.active
	active, real := s.simulationTarget(ss, sim, at, "")
	if sim.active != nil && maps.Equal(active, sim.active) && maps.Equal(real, sim.real) && wasActive == sim.campaign.active {
		return
	}
	s.applyBoundary(ss, simulationBoundary{at: at, active: active, real: real})
}

func (s *Server) simulationTarget(ss *Session, sim *simulationState, at time.Time, disconnect string) (map[string]*Scene, map[string]*Scene) {
	gm, member := false, false
	visited := map[string]bool{}
	for p := range s.peers {
		if p.session != ss.ID || p.invalidated || p.member == nil || p.member.Revoked || disconnect != "" && p.member.ID == disconnect {
			continue
		}
		member = true
		gm = gm || memberIsGM(p.member)
		if sceneVisible(ss.Scenes[p.sceneID], p.member) {
			visited[p.sceneID] = true
		}
	}
	cfg := ss.Simulation
	sim.next = time.Time{}
	sim.campaign.update(cfg.Activity == "always" || gm || cfg.Activity == "members" && member, cfg.CampaignDelay, at, &sim.next)
	active, real := map[string]*Scene{}, map[string]*Scene{}
	for id := range sim.gates {
		if ss.Scenes[id] == nil {
			delete(sim.gates, id)
		}
	}
	for id, sc := range ss.Scenes {
		g := sim.gates[id]
		g.update(cfg.Scope == "all" || sc.Background || visited[id], cfg.SceneDelay, at, &sim.next)
		sim.gates[id] = g
		if sim.campaign.active && g.active {
			active[id] = sc
			if id != ss.CombatSceneID {
				real[id] = sc
			}
		}
	}
	return active, real
}

func (s *Server) holdBoundary(ss *Session, transition simulationBoundary, err error) {
	transition.err = err
	ss.sim.pending = &transition
	if !s.storageDegraded {
		for p := range s.peers {
			if p.session == ss.ID {
				s.send(p, map[string]string{"type": "storageError", "message": storageDegradedMessage})
			}
		}
	}
	s.storageDegraded = true
}

func (s *Server) retryBoundary(ss *Session, now time.Time) error {
	if ss.sim == nil || ss.sim.pending == nil {
		return nil
	}
	t := ss.sim.pending
	ss.sim.pending = nil
	if t.npc {
		ss.sim.settling = true
		err := s.settleNPCEvents(t.at)
		ss.sim.settling = false
		if err != nil {
			s.holdBoundary(ss, *t, err)
			return err
		}
	} else if t.leaving != nil {
		if err := s.checkpointOwners(ss, t.at, nil, t.leaving); err != nil {
			s.holdBoundary(ss, *t, err)
			return err
		}
		s.syncBattleClocks(ss, t.at)
		s.refreshOwners(ss, t.at, false)
	} else {
		s.applyBoundary(ss, *t)
	}
	// Presence may have changed during storage downtime.
	s.simulationDeadlines(ss, now)
	s.refreshSimulation(ss, now)
	return ss.boundaryError()
}

func (s *Server) applyBoundary(ss *Session, transition simulationBoundary) {
	sim := ss.sim
	at, active, real := transition.at, transition.active, transition.real
	initial := sim.active == nil
	if !initial {
		sim.settling = true
		for {
			err := s.settleNPCEvents(at)
			if err == errNPCBacklog {
				continue
			}
			sim.settling = false
			if err != nil {
				s.holdBoundary(ss, transition, err)
				return
			}
			break
		}
		// An elapsed contact can start combat before this boundary.
		delete(real, ss.CombatSceneID)
	}
	stopped := map[string]bool{}
	for id, sc := range sim.real {
		if real[id] != sc && ss.Scenes[id] == sc && ss.CombatSceneID != id {
			stopped[id] = true
		}
	}
	if len(stopped) > 0 {
		if err := s.checkpointOwners(ss, at, stopped, nil); err != nil {
			s.holdBoundary(ss, transition, err)
			return
		}
	}
	sim.recentNav = slices.DeleteFunc(sim.recentNav, func(sc *Scene) bool { return active[sc.ID] != nil || ss.Scenes[sc.ID] != sc })
	for id, sc := range sim.active {
		if active[id] == sc {
			continue
		}
		sc.GameMS = sc.gameMS(at)
		sc.gameAnchor = time.Time{}
		if ss.Scenes[id] != sc {
			s.discardNPCWork(sc)
			continue
		}
		s.freezeNPCs(ss, sc, at)
		if len(sc.npcNav)+len(sc.npcFloors) > 0 {
			sim.recentNav = append(sim.recentNav, sc)
			if len(sim.recentNav) > 2 {
				old := sim.recentNav[0]
				old.npcNav, old.npcFloors = nil, nil
				sim.recentNav = slices.Delete(sim.recentNav, 0, 1)
			}
		}
		if len(ss.PendingActions) > 0 || sc.Maneuver != nil || len(sc.SavedDecisions) > 0 || sc.NPCBehavior != nil {
			s.deferSceneClock(ss, sc)
			s.dirty = true
		}
	}
	oldReal, oldActive := sim.real, sim.active
	sim.active, sim.real = active, real
	sim.npcRefs = nil
	for id, sc := range active {
		if oldActive[id] != sc {
			sc.gameAnchor = at
		}
		if real[id] != nil && oldReal[id] != sc {
			sc.nextAreaClock = time.Time{}
			for i := range sc.Areas {
				sc.Areas[i].anchor = at
			}
		}
	}
	s.refreshOwners(ss, at, true)
	for id, sc := range oldActive {
		if active[id] == nil && ss.Scenes[id] == sc && len(sc.Areas) > 0 {
			s.publishAreaState(ss, sc)
		}
	}
	for id, sc := range active {
		if oldActive[id] != sc {
			s.restoreSceneNPCs(ss, sc, at)
		}
		if oldActive[id] != sc && len(sc.Areas) > 0 {
			s.publishAreaState(ss, sc)
		}
	}
	if !initial {
		if len(ss.PendingActions) > 0 {
			for id := range oldActive {
				if active[id] == nil {
					s.syncSceneChecks(ss, id)
				}
			}
			for id := range active {
				if oldActive[id] == nil {
					s.syncSceneChecks(ss, id)
				}
			}
		}
		// Send final poses before the pause notification. They can be
		// deltas against plans still held by the client.
		if len(stopped) > 0 {
			s.flushNPCProjections(at)
		}
		s.publishSimulation(ss)
	}
}

func (s *Server) refreshOwners(ss *Session, at time.Time, all bool) {
	sim := ss.sim
	if sim == nil {
		return
	}
	ids := sim.placements
	sim.placements = nil
	if all {
		ids = ss.timedRecipients
	}
	if len(ids) == 0 && !all {
		return
	}
	var areas map[string]*Scene
	var mechanical map[string]bool
	for cid := range ids {
		c := ss.CharacterInstances[cid]
		if ss.characterMode(cid) != realTime {
			sim.stopTimer(cid)
		}
		ss.indexTimer(cid, at)
		for i, e := range c.TimedEffects {
			if e.AreaID == "" && e.OriginAreaID == "" {
				continue
			}
			if areas == nil {
				areas = map[string]*Scene{}
				for _, sc := range ss.Scenes {
					for _, a := range sc.Areas {
						areas[a.ID] = sc
					}
				}
			}
			if e.AreaID == "" {
				// Re-entry through an alias was ignored while the source
				// was suppressed. Restore area ownership on reactivation.
				if sc := areas[e.OriginAreaID]; sc != nil && ss.acceptsSpatial(sc, cid) {
					ss.areaModifiersDirty = true
				}
				continue
			}
			sc := areas[e.AreaID]
			off := sc == nil || !ss.acceptsSpatial(sc, cid)
			if off != e.dormant {
				c.TimedEffects[i].dormant = off
				if mechanical == nil {
					mechanical = map[string]bool{}
				}
				mechanical[cid] = false
			}
		}
	}
	if s.actor != nil {
		s.actor.timerIDs = nil
	}
	if len(mechanical) > 0 {
		clear(ss.combatBlockCache)
		s.publishCharacterDisplayChangedWithIDs(ss, mechanical, nil, "")
		s.refreshNPCsAfterClock(&effectClockBatch{ss: ss, changed: mechanical}, at)
	}
	if len(s.peers) > 0 {
		s.refreshCharacterWatches(ss, ids, all)
	}
}

func (b *effectClockBatch) advanceOwners(ids map[string]bool) error {
	ss, at, scenes := b.ss, b.clockTime, b.onlyScenes
	var err error
	if len(scenes) > 0 {
		err = b.advanceAreasReal(at, false, true)
		if err == nil && b.areaMembershipChanged {
			err = b.reconcileExpiry()
		}
		ids = ss.realRecipients()
	}
	for cid := range ids {
		if err != nil {
			break
		}
		if len(scenes) > 0 {
			affected, other := false, false
			for ref := range ss.characterReferences[cid] {
				if scenes[ref.SceneID] {
					affected = true
				} else if ss.sceneMode(ref.SceneID) == realTime {
					other = true
				}
			}
			if !affected || other {
				continue
			}
		}
		err = b.advance(cid, at, ss.realInterval(), false, false, true)
	}
	return err
}

// Evaluate the proposed presence gates on a copy. The command's full write
// must include the last real-time interval, even if the process exits before
// publication. Only the normal post-commit path changes the live gates.
func (s *Server) stageDepartures(b *effectClockBatch, gates bool, disconnect string) error {
	ss := b.ss
	if ss.sim == nil {
		return nil
	}
	if gates {
		preview := *ss.sim
		preview.gates = maps.Clone(preview.gates)
		_, real := s.simulationTarget(ss, &preview, b.clockTime, disconnect)
		for id, sc := range ss.sim.real {
			if real[id] == nil && ss.Scenes[id] == sc {
				if b.onlyScenes == nil {
					b.onlyScenes = map[string]bool{}
				}
				b.onlyScenes[id] = true
				s.checkpointSceneNPCs(sc, b.clockTime)
			}
		}
		if !ss.EffectTimeDisabled && len(b.onlyScenes) > 0 {
			if err := b.advanceOwners(nil); err != nil {
				return err
			}
		}
	}
	for cid := range ss.sim.placements {
		if ss.sim.timers[cid] && ss.characterMode(cid) != realTime {
			if err := b.advance(cid, b.clockTime, ss.realInterval(), false, false, true); err != nil {
				return err
			}
		}
	}
	if b.backlog {
		return errClockBacklog
	}
	return nil
}

func (s *Server) checkpointOwners(ss *Session, at time.Time, scenes, ids map[string]bool) error {
	if ss.EffectTimeDisabled {
		return nil
	}
	for {
		b := &effectClockBatch{ss: ss, clockTime: at, onlyScenes: scenes}
		err := b.advanceOwners(ids)
		if err != nil {
			b.rollback()
			return err
		}
		if b.hasChanges() {
			if err = s.commitClockBatches(at, []*effectClockBatch{b}); err != nil {
				return err
			}
		}
		if b.backlog && b.hasChanges() {
			continue
		}
		return nil
	}
}

func (s *Server) afterSimulationCommand(ss *Session, c Command, oldCombat string) {
	sim := ss.sim
	if sim == nil {
		return
	}
	at := c.at
	// Reference changes are published together, including both ends of a
	// transfer. Debit the old timer only if its last real placement was lost.
	var leaving map[string]bool
	for cid := range sim.placements {
		if sim.timers[cid] && ss.characterMode(cid) != realTime {
			if leaving == nil {
				leaving = map[string]bool{}
			}
			leaving[cid] = true
		}
	}
	if len(leaving) > 0 {
		if err := s.checkpointOwners(ss, at, nil, leaving); err != nil {
			s.holdBoundary(ss, simulationBoundary{at: at, leaving: leaving}, err)
			return
		}
	}
	switch c.Type {
	case "memberUpdate", "sceneCreate", "sceneDelete", "sceneUpdate", "simulationSet", "editorUndo", "editorRedo":
		if c.Type == "editorUndo" || c.Type == "editorRedo" {
			sim.npcRefs = nil
		}
		s.refreshSimulation(ss, at)
	}
	if sim.pending != nil {
		return
	}
	if oldCombat != ss.CombatSceneID || c.Type == "initiativeUpdate" || c.Type == "combatUndo" || c.Type == "combatRedo" || len(sim.placements) > 0 && ss.CombatSceneID != "" {
		s.syncBattleClocks(ss, at)
	}
	s.refreshOwners(ss, at, false)
}

func (s *Server) syncBattleClocks(ss *Session, at time.Time) {
	sim := ss.sim
	if sim == nil {
		return
	}
	next := ss.combatants()
	changed := !maps.Equal(next, sim.battle)
	previous := sim.battle
	sim.battle = next
	for id, sc := range sim.active {
		if id == ss.CombatSceneID {
			if sim.real[id] != nil {
				delete(sim.real, id)
				changed = true
			}
		} else if sim.real[id] == nil {
			sim.real[id] = sc
			sc.nextAreaClock = time.Time{}
			for i := range sc.Areas {
				sc.Areas[i].anchor = at
			}
			changed = true
		}
	}
	if changed {
		sim.npcRefs = nil
		s.refreshOwners(ss, at, true)
		// An alias on a running route can gain or lose an effect deadline
		// without a change to the effect payload itself.
		affected := maps.Clone(previous)
		if affected == nil {
			affected = map[string]bool{}
		}
		maps.Copy(affected, next)
		if len(affected) > 0 {
			s.refreshNPCsAfterClock(&effectClockBatch{ss: ss, changed: affected}, at)
		}
		s.publishSimulation(ss)
	}
}

const missingGM = "Игра приостановлена до возвращения ведущего"

func (ss *Session) playerTimeIssue(p *peer, c Command) string {
	if ss.sim == nil || memberIsGM(p.member) && !p.playerPreview || c.Type == "characterHotkeySet" || c.Type == "characterReactionSet" {
		return ""
	}
	if !ss.sim.campaign.active {
		return missingGM
	}
	sid := p.sceneID
	if c.SceneID != "" && c.SceneID != sid && (c.Type == "move" || c.Type == "final" || c.Type == "combatMove" || c.Type == "actionExecute") {
		return "Сцена изменилась"
	}
	if sid != "" && ss.sceneMode(sid) == frozenTime {
		return "Симуляция сцены приостановлена"
	}
	if ss.CombatSceneID == "" {
		return ""
	}
	if sid == ss.CombatSceneID {
		// A sheet can be accessible solely through a token on another scene.
		if ss.inBattle(c.CharacterID) && !characterHasControllableToken(ss, ss.Scenes[sid], p.member, c.CharacterID) {
			return "Персонаж недоступен на боевой сцене"
		}
		return ""
	}
	blocked := func(cid string) bool { return ss.inBattle(cid) }
	if blocked(c.CharacterID) || ss.Scenes[sid] != nil && blocked(ss.Scenes[sid].Tokens[c.Token.ID].CharacterInstanceID) ||
		c.Action != nil && (blocked(c.Action.CharacterID) || c.Action.Target != nil && blocked(c.Action.Target.CharacterID)) ||
		c.Roll != nil && blocked(c.Roll.CharacterInstanceID) {
		return "Персонаж участвует в пошаговом бою"
	}
	if c.ActionStep != nil && !c.ActionStep.Cancel {
		if a := ss.PendingActions[c.ActionStep.ExecutionID]; a != nil {
			req := activeActionProgress(a).Request
			if blocked(req.CharacterID) || req.Target != nil && blocked(req.Target.CharacterID) || c.ActionStep.Target != nil && blocked(c.ActionStep.Target.CharacterID) {
				return "Персонаж участвует в пошаговом бою"
			}
		}
	}
	return ""
}

func (s *Server) simulationView(ss *Session, member *Member) map[string]any {
	v := map[string]any{"paused": ss.sim != nil && !ss.sim.campaign.active}
	if memberIsGM(member) {
		v["settings"] = ss.Simulation
		scenes := map[string]any{}
		for id, sc := range ss.Scenes {
			scenes[id] = map[string]any{"active": ss.sceneMode(id) != frozenTime, "combat": ss.CombatSceneID == id, "background": sc.Background, "empty": ss.sim != nil && !ss.sim.gates[id].active}
		}
		v["scenes"] = scenes
	}
	return v
}
func (s *Server) publishSimulation(ss *Session) {
	for p := range s.peers {
		if p.session == ss.ID && !p.invalidated {
			s.send(p, map[string]any{"type": "simulation", "simulation": s.simulationView(ss, p.member)})
		}
	}
}

func (ss *Session) hasClockWork() bool {
	return ss.areaModifiersDirty || !ss.EffectTimeDisabled && (len(ss.realRecipients()) > 0 || ss.hasAreaWork())
}

func (ss *Session) hasPersonalClock(cid string) bool {
	for _, e := range ss.CharacterInstances[cid].TimedEffects {
		if e.Permanent || e.Paused || e.AreaID != "" || e.hasBoundary() {
			continue
		}
		if e.RemainingMS > 0 {
			return true
		}
		if m := ss.Ruleset.Registry.mechanics; m != nil {
			if d := m.effects[e.EffectID]; d != nil && d.periodic != nil && !e.immediate(d) {
				return true
			}
		}
	}
	return false
}

func (ss *Session) areaNeedsClock(sc *Scene) bool {
	for _, a := range sc.Areas {
		if a.Paused {
			continue
		}
		if a.RemainingMS > 0 {
			return true
		}
		if a.Aura != nil {
			if !a.Aura.active(false) || len(a.Aura.Contacts) == 0 {
				continue
			}
			if a.Aura.IntervalMS > 0 {
				return true
			}
			if !a.Aura.hasTrigger("inside") {
				continue
			}
		}
		if m := ss.Ruleset.Registry.mechanics; m != nil {
			if d := m.effects[a.EffectID]; d != nil && d.periodic != nil && !a.immediate(d) {
				return true
			}
		}
	}
	return false
}

// Only the owners moving from real time to turns need a final debit.
// Off-roster tokens on this scene alone stop until there is a real placement.
func (b *effectClockBatch) enterBattle(sc *Scene, at time.Time, joining string) error {
	ss := b.ss
	if ss.EffectTimeDisabled {
		return nil
	}
	if joining == "" {
		b.onlyScenes = map[string]bool{sc.ID: true}
		defer func() { b.onlyScenes = nil }()
		if err := b.advanceAreasReal(at, true, true); err != nil {
			return err
		}
		if err := b.reconcileAreaModifiers(b.areaMembershipChanged); err != nil {
			return err
		}
	}
	if joining != "" {
		if !ss.realRecipients()[joining] {
			return nil
		}
		if ss.sim == nil {
			return b.advance(joining, at, ss.realInterval(), false, true, true)
		}
		if err := b.advance(joining, at, ss.realInterval(), false, false, true); err != nil {
			return err
		}
		if b.backlog {
			return errClockBacklog
		}
		before := ss.CharacterInstances[joining]
		b.joined = &before
		after := before
		after.TimedEffects = ss.turnEffects(before.TimedEffects)
		b.stage(after)
		return nil
	}
	for cid := range ss.realRecipients() {
		member, here, other := false, false, false
		for ref := range ss.characterReferences[cid] {
			if ref.SceneID == sc.ID {
				here = true
				member = member || initiativeContains(sc, ref.TokenID)
			} else if ss.sceneMode(ref.SceneID) == realTime {
				other = true
			}
		}
		if !here || !member && other {
			continue
		}
		if err := b.advance(cid, at, ss.realInterval(), false, member, true); err != nil {
			return err
		}
	}
	return nil
}

// Only the fallback interval changes phase on entry to turn time.
func (ss *Session) turnEffects(effects []TimedEffect) []TimedEffect {
	next := slices.Clone(effects)
	for i, e := range next {
		if d := ss.Ruleset.Registry.mechanics.effects[e.EffectID]; d == nil || d.tickIntervalMS == 0 {
			next[i].ProgressMS = 0
		}
	}
	return next
}

// An explicit change of the global fallback interval also applies to paused
// owners. Preserve the fraction completed without advancing their game time.
func (b *effectClockBatch) changeInterval(ms int64, at time.Time) error {
	ss := b.ss
	old := ss.realInterval()
	if old == ms {
		return nil
	}
	if err := b.advanceReal(at, false, true); err != nil {
		return err
	}
	for cid := range ss.timedRecipients {
		c := ss.CharacterInstances[cid]
		changed := false
		for i, e := range c.TimedEffects {
			if d := ss.Ruleset.Registry.mechanics.effects[e.EffectID]; d != nil && d.tickIntervalMS == 0 && e.ProgressMS > 0 {
				if !changed {
					c = cloneCharacterInstance(c)
					changed = true
				}
				c.TimedEffects[i].ProgressMS = e.ProgressMS * ms / old
			}
		}
		if changed {
			b.stage(c)
		}
	}
	for _, sc := range ss.Scenes {
		sc.nextAreaClock = time.Time{}
		var next []AreaEffect
		for i, a := range sc.Areas {
			if d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]; d != nil && d.tickIntervalMS == 0 && a.ProgressMS > 0 {
				if next == nil {
					next = slices.Clone(sc.Areas)
				}
				next[i].ProgressMS = a.ProgressMS * ms / old
			}
		}
		if next != nil {
			b.areaStage(sc, next)
		}
	}
	ss.RealIntervalMS = ms
	return nil
}
