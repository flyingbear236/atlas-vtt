package server

import (
	"math"
	"slices"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

func (ss *Session) followerSourceChanges(before, after CharacterInstance, changed map[string]bool) map[string]bool {
	if slices.EqualFunc(before.TimedEffects, after.TimedEffects, func(a, b TimedEffect) bool {
		return a.ID == b.ID && a.activeAddressed() == b.activeAddressed()
	}) {
		return changed
	}
	for _, effects := range [][]TimedEffect{before.TimedEffects, after.TimedEffects} {
		for _, e := range effects {
			if rule := ss.movementLinkRule(e); rule != nil && rule.follow {
				if changed == nil {
					changed = map[string]bool{}
				}
				changed[e.Source.CharacterID] = false
			}
		}
	}
	return changed
}

func (ss *Session) incomingFollower(scene *Scene, token Token, read func(string) CharacterInstance) TimedEffect {
	for _, e := range read(token.CharacterInstanceID).TimedEffects {
		rule := ss.movementLinkRule(e)
		if rule == nil || !rule.follow || !e.activeAddressed() || e.MovementLink.Scene != scene.ID || e.MovementLink.Recipient != token.ID {
			continue
		}
		source := e.linkSource(scene, time.Time{})
		if source.ID != "" && source.FloorID == token.FloorID && source.CharacterInstanceID == e.Source.CharacterID {
			return e
		}
	}
	return TimedEffect{}
}

func (r *actionExecution) followRelease(scene *Scene, req ActionExecutionRequest, effect string) (TimedEffect, error) {
	if scene == nil {
		return TimedEffect{}, errLinkRelease
	}
	tokenID, cid := req.ActorTokenID, req.CharacterID
	if req.Target != nil {
		tokenID, cid = req.TargetTokenID, req.Target.CharacterID
	}
	t := scene.Tokens[tokenID]
	if t.ID != "" && t.CharacterInstanceID == cid {
		if e := r.session.incomingFollower(scene, t, r.effectCharacter); e.EffectID == effect {
			return e, nil
		}
	}
	return TimedEffect{}, errLinkRelease
}

func (a compiledAction) requiresLinkTokens() bool {
	return a.selector == "select(character)" && (a.movementLink || a.linkRelease)
}

func (r *actionExecution) checkActionLinks(scene *Scene, plan compiledAction, req ActionExecutionRequest) error {
	if plan.movementLink {
		address, err := movementLinkTarget(scene, req)
		if err != nil {
			return err
		}
		g := plan.direct.grant
		if g != nil && g.when == nil {
			if rule := r.registry.mechanics.effects[g.effectID].movementLink; rule != nil && rule.follow {
				if err := r.session.checkFollowerChain(scene, address, r.effectCharacter); err != nil {
					return err
				}
			}
		}
	}
	if plan.linkRelease && plan.direct.removeEffect != "" {
		if !plan.direct.removeLink {
			def := r.registry.mechanics.effects[plan.direct.removeEffect]
			if def == nil || def.movementLink == nil || !def.movementLink.follow {
				return nil
			}
		}
		e, err := r.followRelease(scene, req, plan.direct.removeEffect)
		if err != nil {
			return err
		}
		if !plan.direct.removeLink && (e.Source != r.effectSource() || e.MovementLink.Source != req.ActorTokenID) {
			return errLinkRelease
		}
	}
	return nil
}

func (ss *Session) checkFollowerChain(scene *Scene, address movementLinkAddress, read func(string) CharacterInstance) error {
	holder, passenger := scene.Tokens[address.Source], scene.Tokens[address.Recipient]
	if ss.incomingFollower(scene, passenger, read).ID != "" {
		return errLinkOccupied
	}
	if address.AreaID != "" {
		return nil
	} // A free center has no positional parent.
	// Each passenger has a single positional parent. Walk only that chain.
	seen := map[string]bool{passenger.ID: true}
	for current := holder; current.ID != ""; {
		if seen[current.ID] {
			return errLinkCycle
		}
		seen[current.ID] = true
		parent := ss.incomingFollower(scene, current, read)
		if parent.ID == "" || parent.MovementLink.AreaID != "" {
			break
		}
		current = scene.Tokens[parent.MovementLink.Source]
	}
	return nil
}

// Capacity depends on the holder, not the candidate. Check once per picker,
// again before payment, and against staged grants at the actual write.
func (r *actionExecution) checkDirectCapacity(scene *Scene, plan compiledAction, actorToken string) error {
	g := plan.direct.grant
	if !plan.movementLink || g == nil || g.when != nil {
		return nil
	}
	return r.checkFollowerCapacity(scene, actorToken, g.effectID, "")
}

func (r *actionExecution) linkConflict(err error) {
	r.result.Messages = append(r.result.Messages, err.Error()+". Положение определяет ведущий.")
	r.result.messageTemplates = append(r.result.messageTemplates, &actionMessage{})
}

func (r *actionExecution) checkFollowerCapacity(scene *Scene, actorToken, effect, areaID string) error {
	rule := r.registry.mechanics.effects[effect].movementLink
	if rule == nil || rule.capacity == 0 {
		return nil
	}
	holder := scene.Tokens[actorToken]
	remaining := rule.capacity
	count := func(c CharacterInstance) bool {
		for _, e := range c.TimedEffects {
			a := e.MovementLink
			if e.EffectID == effect && e.Source.CharacterID == holder.CharacterInstanceID && e.activeAddressed() &&
				a != nil && a.Scene == scene.ID && a.Source == holder.ID && a.AreaID == areaID {
				remaining--
				if remaining == 0 {
					return false
				}
			}
		}
		return true
	}
	followers := r.session.followersBySource[holder.CharacterInstanceID]
	for cid := range followers {
		if !count(r.effectCharacter(cid)) {
			return errLinkCapacity
		}
	}
	for cid, c := range r.plan.replacements {
		if !followers[cid] && !count(c) {
			return errLinkCapacity
		}
	}
	return nil
}

type followerMoves struct {
	scene *Scene
	poses map[string]auraPath // first committed pose and latest draft pose
}

// Use the linked-effect index, visiting only dependents of the moving tokens.
// The full group translates by the same vector, leaving its offsets intact.
func (ss *Session) followerPaths(scene *Scene, from Token, to geom.ScenePoint, limits tokenMovementLimits, at time.Time, placement bool) ([]auraPath, error) {
	return ss.linkedPaths(scene, from, to, limits, at, placement, "")
}

func (ss *Session) translatedFollowers(scene *Scene, from Token, to geom.ScenePoint, at time.Time, areaID string) ([]auraPath, map[string]bool, error) {
	if len(ss.followersBySource[from.CharacterInstanceID]) == 0 || auraPoint(from) == to {
		return nil, nil, nil
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	var paths []auraPath
	var members map[string]bool
	source := from
	for i := 0; ; i++ {
		for _, recipient := range defs.SortedIDs(ss.followersBySource[source.CharacterInstanceID]) {
			for _, e := range ss.CharacterInstances[recipient].TimedEffects {
				rule := ss.movementLinkRule(e)
				if rule == nil || !rule.follow || !e.activeAddressed() || e.Source.CharacterID != source.CharacterInstanceID ||
					e.MovementLink.Scene != scene.ID || e.MovementLink.AreaID != areaID || areaID == "" && e.MovementLink.Source != source.ID {
					continue
				}
				passenger := scene.tokenAt(e.MovementLink.Recipient, at)
				if passenger.ID == "" || passenger.FloorID != source.FloorID || passenger.CharacterInstanceID != recipient {
					continue
				}
				if members == nil {
					members = map[string]bool{from.ID: true}
				}
				if members[passenger.ID] {
					return nil, nil, errLinkCycle
				}
				members[passenger.ID] = true
				next := passenger
				next.X, next.Y = next.X+dx, next.Y+dy
				paths = append(paths, auraPath{From: passenger, To: next})
			}
		}
		if i >= len(paths) {
			break
		}
		source = paths[i].From
		areaID = ""
	}
	return paths, members, nil
}

func (ss *Session) linkedPaths(scene *Scene, from Token, to geom.ScenePoint, limits tokenMovementLimits, at time.Time, placement bool, areaID string) ([]auraPath, error) {
	paths, members, err := ss.translatedFollowers(scene, from, to, at, areaID)
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		p, q := auraPoint(path.From), auraPoint(path.To)
		if !scene.placementAllowed(path.To.FloorID, q, tokenMovementLimits{presets: limits.presets}) ||
			!placement && !scene.movementAllowed(path.From.FloorID, p, q, tokenMovementLimits{presets: limits.presets}) {
			return nil, errLinkRoute
		}
		if err := ss.checkMovementLinks(scene, path.From, q, "follow", at); err != nil {
			return nil, errLinkRoute
		}
		r := path.To.Size / 2
		box := SceneRegion{Left: q.X - r, Right: q.X + r, Top: q.Y - r, Bottom: q.Y + r}
		overlaps := func(t Token) bool {
			return t.FloorID == path.To.FloorID && !members[t.ID] &&
				math.Hypot(t.X-q.X, t.Y-q.Y) < r+t.Size/2-1e-8
		}
		for _, t := range scene.ensureRuntime().queryAt(box, at) {
			if overlaps(t) {
				return nil, errLinkRoute
			}
		}
	}
	return paths, nil
}

func (b *effectClockBatch) stageFollowers(scene *Scene, paths []auraPath, placement bool) error {
	if len(paths) == 0 {
		return nil
	}
	if b.followers.poses == nil {
		b.followers = followerMoves{scene: scene, poses: make(map[string]auraPath, len(paths))}
	}
	reconcile := placement && len(scene.Areas) != 0
	for _, path := range paths {
		if !placement {
			hits, err := movementCrossingsAt(b.ss, scene, path.From.FloorID, auraPoint(path.From), auraPoint(path.To), false, true)
			if err != nil {
				return err
			}
			if err := b.applyMovementGrants(scene, path.From, hits, 0, 1); err != nil {
				return err
			}
		}
		if !placement && len(scene.Areas) != 0 {
			boundary, transit := b.ss.realtimeAreaEntries(scene, path.From, path.To)
			reconcile = reconcile || boundary
			if err := b.reconcileRealtimeMove(scene, path.From, path.To, false, transit); err != nil {
				return err
			}
		}
		if err := b.reconcileMovementLinks(scene, path.From, path.To, "follow"); err != nil {
			return err
		}
	}
	// All subsequent membership checks, including the holder's own entry,
	// must see the same group positions. The batch owns rollback until save.
	rt := scene.ensureRuntime()
	for _, path := range paths {
		old := scene.Tokens[path.From.ID]
		if previous, ok := b.followers.poses[path.From.ID]; ok {
			path.From = previous.From
		} else {
			path.From = old
		}
		b.followers.poses[path.From.ID] = path
		rt.remove(old)
		scene.Tokens[path.To.ID] = path.To
		rt.add(path.To)
	}
	if reconcile {
		return b.reconcileAreaModifiers(true)
	}
	return nil
}

func (m *followerMoves) stampRevision() {
	for id, path := range m.poses {
		path.To.TransitionRevision = m.scene.Revision
		m.poses[id] = path
		m.scene.Tokens[id] = path.To
	}
}

func (m *followerMoves) rollback() {
	if len(m.poses) == 0 {
		return
	}
	runtime := m.scene.ensureRuntime()
	for id, path := range m.poses {
		m.scene.Tokens[id] = path.From
		runtime.remove(path.To)
		runtime.add(path.From)
	}
	m.poses = nil
}

func (m *followerMoves) record(changes *changeBuilder) {
	for _, id := range defs.SortedIDs(m.poses) {
		path := m.poses[id]
		changes.record(changeKey{SceneID: m.scene.ID, Entity: "token", ID: id, Component: "pose"}, poseOf(path.From), true, poseOf(path.To), true)
	}
}

func (m *followerMoves) publish(s *Server, ss *Session, registry EffectiveRegistry, at time.Time) {
	if len(m.poses) == 0 {
		return
	}
	for _, id := range defs.SortedIDs(m.poses) {
		path := m.poses[id]
		delete(m.scene.motions, id)
		s.publishObservedAt(ss, registry, m.scene.ID, "upsert", path.From, true, path.To, nil, at)
	}
}
