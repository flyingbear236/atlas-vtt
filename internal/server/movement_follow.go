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
		source := scene.Tokens[e.MovementLink.Source]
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

func (r *actionExecution) checkActionLinks(scene *Scene, plan compiledAction, req ActionExecutionRequest) error {
	if plan.movementLink {
		address, err := movementLinkTarget(scene, req)
		if err != nil {
			return err
		}
		g := plan.direct.grant
		if g != nil && g.when == nil {
			if rule := r.registry.mechanics.effects[g.effectID].movementLink; rule != nil && rule.follow {
				if err := r.session.checkFollowerGrant(scene, address, g.effectID, rule, r.effectCharacter, r.plan.replacements); err != nil {
					return err
				}
			}
		}
	}
	if plan.direct.removeLink {
		_, err := r.followRelease(scene, req, plan.direct.removeEffect)
		return err
	}
	return nil
}

func (ss *Session) checkFollowerGrant(scene *Scene, address movementLinkAddress, effect string, rule *movementLinkRule, read func(string) CharacterInstance, pending map[string]CharacterInstance) error {
	holder, passenger := scene.Tokens[address.Source], scene.Tokens[address.Recipient]
	if ss.incomingFollower(scene, passenger, read).ID != "" {
		return errLinkOccupied
	}
	// Each passenger has a single positional parent. Walk only that chain.
	seen := map[string]bool{passenger.ID: true}
	for current := holder; current.ID != ""; {
		if seen[current.ID] {
			return errLinkCycle
		}
		seen[current.ID] = true
		parent := ss.incomingFollower(scene, current, read)
		if parent.ID == "" {
			break
		}
		current = scene.Tokens[parent.MovementLink.Source]
	}
	if rule.capacity == 0 {
		return nil
	}
	remaining := rule.capacity
	count := func(c CharacterInstance) bool {
		for _, e := range c.TimedEffects {
			a := e.MovementLink
			if e.EffectID == effect && e.Source.CharacterID == holder.CharacterInstanceID && e.activeAddressed() &&
				a != nil && a.Scene == scene.ID && a.Source == holder.ID {
				remaining--
				if remaining == 0 {
					return false
				}
			}
		}
		return true
	}
	for cid := range ss.effectLinks[holder.CharacterInstanceID] {
		if !count(read(cid)) {
			return errLinkCapacity
		}
	}
	for cid, c := range pending {
		if !ss.effectLinks[holder.CharacterInstanceID][cid] && !count(c) {
			return errLinkCapacity
		}
	}
	return nil
}

type followerMoves struct {
	scene   *Scene
	poses   map[string]auraPath // first committed pose and latest draft pose
	applied bool
}

// Use the linked-effect index, visiting only dependents of the moving tokens.
// The full group translates by the same vector, leaving its offsets intact.
func (ss *Session) followerPaths(scene *Scene, from Token, to geom.ScenePoint, limits tokenMovementLimits, at time.Time, draft map[string]auraPath, placement bool) ([]auraPath, error) {
	if len(ss.effectLinks[from.CharacterInstanceID]) == 0 || auraPoint(from) == to {
		return nil, nil
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	var paths []auraPath
	var members map[string]bool
	source := from
	for i := 0; ; i++ {
		for _, recipient := range defs.SortedIDs(ss.effectLinks[source.CharacterInstanceID]) {
			for _, e := range ss.CharacterInstances[recipient].TimedEffects {
				rule := ss.movementLinkRule(e)
				if rule == nil || !rule.follow || !e.activeAddressed() || e.Source.CharacterID != source.CharacterInstanceID ||
					e.MovementLink.Scene != scene.ID || e.MovementLink.Source != source.ID {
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
					return nil, errLinkCycle
				}
				members[passenger.ID] = true
				if pose, exists := draft[passenger.ID]; exists {
					passenger = pose.To
				}
				next := passenger
				next.X, next.Y = next.X+dx, next.Y+dy
				paths = append(paths, auraPath{From: passenger, To: next})
			}
		}
		if i >= len(paths) {
			break
		}
		source = paths[i].From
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
		for _, t := range scene.ensureRuntime().query(box) {
			if _, moved := draft[t.ID]; !moved && overlaps(t) {
				return nil, errLinkRoute
			}
		}
		for _, pose := range draft {
			if overlaps(pose.To) {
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
		if len(scene.Areas) != 0 {
			var err error
			if placement {
				err = b.reconcileTokenPose(scene, path.To, true)
			} else {
				boundary, transit := b.ss.realtimeAreaEntries(scene, path.From, path.To)
				err = b.reconcileRealtimeMove(scene, path.From, path.To, boundary, transit)
			}
			if err != nil {
				return err
			}
		}
		b.reconcileMovementLinks(scene, path.From, path.To, "follow")
		if previous, ok := b.followers.poses[path.From.ID]; ok {
			path.From = previous.From
		} else {
			path.From = scene.Tokens[path.From.ID]
		}
		b.followers.poses[path.From.ID] = path
	}
	return nil
}

func (m *followerMoves) apply() {
	if len(m.poses) == 0 {
		return
	}
	runtime := m.scene.ensureRuntime()
	m.applied = true
	for id, path := range m.poses {
		path.To.TransitionRevision = m.scene.Revision
		m.poses[id] = path
		m.scene.Tokens[id] = path.To
		runtime.remove(path.From)
		runtime.add(path.To)
	}
}

func (m *followerMoves) rollback() {
	if !m.applied {
		return
	}
	runtime := m.scene.ensureRuntime()
	for id, path := range m.poses {
		m.scene.Tokens[id] = path.From
		runtime.remove(path.To)
		runtime.add(path.From)
	}
	m.applied = false
}

func (m *followerMoves) record(changes *changeBuilder) {
	for _, id := range defs.SortedIDs(m.poses) {
		path := m.poses[id]
		changes.record(changeKey{SceneID: m.scene.ID, Entity: "token", ID: id, Component: "pose"}, poseOf(path.From), true, poseOf(path.To), true)
	}
}

func (m *followerMoves) publish(s *Server, ss *Session, at time.Time) {
	if len(m.poses) == 0 {
		return
	}
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	for _, id := range defs.SortedIDs(m.poses) {
		path := m.poses[id]
		delete(m.scene.motions, id)
		s.publishObservedAt(ss, registry, m.scene.ID, "upsert", path.From, true, path.To, nil, at)
	}
}
