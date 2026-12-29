package server

import (
	"fmt"
	"slices"
	"time"
)

// A point has a pose but no token. The controller authorizes the command;
// only the area instance supplies the displacement and contact history.
func (a AreaEffect) parentActive(ss *Session, scene *Scene) bool {
	if a.Aura.ParentID == "" {
		return true
	}
	owner := scene.Tokens[a.Aura.Controller]
	return owner.ID != "" && owner.CharacterInstanceID == a.Source.CharacterID && slices.ContainsFunc(ss.CharacterInstances[a.Source.CharacterID].TimedEffects, func(e TimedEffect) bool {
		return e.ID == a.Aura.ParentID && e.Source == a.Source && e.Group != "" && e.activeAddressed()
	})
}

func (a AreaEffect) canMoveCenter(ss *Session, scene *Scene, actor Token, rule *actionMovementRule, revision uint64) bool {
	combat := ss.CombatSceneID == scene.ID
	return rule != nil && rule.area != "" && a.ActionID == rule.area && a.Aura.TokenID == "" && a.Aura.Controller == actor.ID &&
		actor.CharacterInstanceID == a.Source.CharacterID && actor.FloorID == a.FloorID && a.GeometryRevision == revision && !a.Paused &&
		a.RemainingMS != 0 && (combat || !a.Aura.Disabled && a.Aura.Outside != "start_combat") && a.parentActive(ss, scene)
}

func (m *combatManeuver) areaID() string {
	if m.Cause != nil {
		return m.Cause.AreaID
	}
	return ""
}

func (m *combatManeuver) currentPose(scene *Scene) Token {
	if m.areaID() == "" {
		return scene.Tokens[m.Path.From.ID]
	}
	a, ok := findAura(scene, m.areaID())
	if !ok {
		return Token{}
	}
	t, _ := a.auraSource(scene)
	return t
}

func (m *combatManeuver) visiblePassengers(ss *Session, scene *Scene, p *peer, v *peerVision, gm bool) []string {
	var names []string
	for cid := range ss.followersBySource[m.Cause.Actor] {
		for _, e := range ss.CharacterInstances[cid].TimedEffects {
			if e.MovementLink == nil || e.MovementLink.AreaID != m.areaID() || !e.activeAddressed() {
				continue
			}
			t := scene.Tokens[e.MovementLink.Recipient]
			if gm || tokenVisibleToPeer(p, t) && t.Opacity > 0 && tokenFloorID(scene, t) == currentFloorForPeer(p, scene) && tokenInVision(p, scene, v, t) {
				names = append(names, t.Name)
			}
		}
	}
	slices.Sort(names)
	return names
}

func (b *effectClockBatch) stageCenter(scene *Scene, t Token) error {
	m := b.maneuver
	i := slices.IndexFunc(scene.Areas, func(a AreaEffect) bool { return a.ID == m.areaID() })
	if i < 0 || scene.Areas[i].GeometryRevision != m.Cause.AreaRevision {
		return errRuleMovement
	}
	if scene.Areas[i].Center == auraPoint(t) {
		return nil
	}
	if _, ok := b.areaBefore[scene]; !ok {
		b.areaStage(scene, slices.Clone(scene.Areas))
	}
	delete(b.contactsOnly, scene)
	scene.Areas[i].Center = auraPoint(t)
	scene.Areas[i].GeometryRevision++
	m.Cause.AreaRevision++
	return nil
}

func (e TimedEffect) linkSource(scene *Scene, at time.Time) Token {
	if e.MovementLink.AreaID == "" {
		return scene.tokenAt(e.MovementLink.Source, at)
	}
	if a, ok := findAura(scene, e.MovementLink.AreaID); ok && !a.Paused {
		t, _ := a.auraSource(scene)
		t.ID = a.ID
		return t
	}
	return Token{}
}

func (ss *Session) areaPassenger(area string, t Token) bool {
	return len(ss.effectLinkSources[t.CharacterInstanceID]) != 0 && slices.ContainsFunc(ss.CharacterInstances[t.CharacterInstanceID].TimedEffects, func(e TimedEffect) bool {
		return e.MovementLink != nil && e.MovementLink.AreaID == area && e.MovementLink.Recipient == t.ID && e.activeAddressed()
	})
}

func (b *effectClockBatch) releaseAreaLink(a AreaEffect, cid string, removeParent bool) error {
	old := b.ss.CharacterInstances[cid]
	next := filterTimedEffects(old, func(e TimedEffect) bool {
		return e.MovementLink != nil && e.MovementLink.AreaID == a.ID || removeParent && a.Aura.ParentID != "" && e.ID == a.Aura.ParentID
	})
	if len(next.TimedEffects) == len(old.TimedEffects) {
		return nil
	}
	reg, err := b.areaRegistry()
	if err != nil {
		return err
	}
	if err = b.stageAreaGrants(old, next, reg, nil, nil); err != nil {
		return err
	}
	return b.reconcileEffectSource(cid)
}

// Examine removed and disabled point bindings. This also covers expiration, for
// which the clock can revoke grants without recomputing scene membership.
func (b *effectClockBatch) releaseRemovedCenters() error {
	for scene, before := range b.areaBefore {
		for _, a := range before {
			if a.Aura == nil || a.Aura.TokenID != "" || a.Aura.ParentID == "" && len(b.ss.followersBySource[a.Source.CharacterID]) == 0 {
				continue
			}
			next, exists := findAura(scene, a.ID)
			if exists && !next.Paused && next.Aura.active(b.ss.CombatSceneID == scene.ID) {
				continue
			}
			for cid := range b.ss.followersBySource[a.Source.CharacterID] {
				if err := b.releaseAreaLink(a, cid, false); err != nil {
					return err
				}
			}
			if !exists && a.Aura.ParentID != "" {
				if err := b.releaseAreaLink(a, a.Source.CharacterID, true); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func lostGroup(old, next CharacterInstance) bool {
	for _, e := range old.TimedEffects {
		if e.Group != "" && e.activeAddressed() && !slices.ContainsFunc(next.TimedEffects, func(n TimedEffect) bool { return n.ID == e.ID && n.activeAddressed() }) {
			return true
		}
	}
	return false
}

// A tick can end a group while the clock is iterating over scene.Areas.
// Wait until the current pass has staged its writes before removing centers.
func (b *effectClockBatch) flushAreaParents() error {
	if !b.areaParentsChanged {
		return nil
	}
	b.areaParentsChanged = false
	return b.removeOrphanCenters()
}

func (b *effectClockBatch) removeOrphanCenters() error {
	for _, scene := range b.ss.Scenes {
		for i := len(scene.Areas) - 1; i >= 0; i-- {
			a := scene.Areas[i]
			if a.Aura != nil && a.Aura.ParentID != "" && !a.parentActive(b.ss, scene) {
				b.areaStage(scene, slices.Delete(slices.Clone(scene.Areas), i, i+1))
				b.areaMembershipChanged = true
			}
		}
	}
	return b.releaseRemovedCenters()
}

func (b *effectClockBatch) centerEvents(scene *Scene, path auraPath, placement bool) ([]auraEvent, error) {
	a, ok := findAura(scene, b.maneuver.areaID())
	if !ok {
		return nil, fmt.Errorf("Область недоступна")
	}
	move, reason := &path, "walk"
	if placement {
		move, reason = nil, "placement"
	}
	combat := b.ss.CombatSceneID == scene.ID
	paths, group, err := b.ss.translatedFollowers(scene, path.From, auraPoint(path.To), b.clockTime, a.ID)
	if err != nil {
		return nil, err
	}
	events := b.ss.appendGroupAuraEvents(nil, scene, a, move, reason, b.clockTime, combat, group)
	// Sweep a carried aura once as a source. For unrelated auras only
	// the translated participants need checking.
	if len(paths) > 0 {
		for _, other := range scene.Areas {
			if other.Aura == nil || other.ID == a.ID {
				continue
			}
			carrier := other.Aura.TokenID
			carried := carrier != "" && group[carrier]
			if placement {
				start := len(events)
				events = b.ss.appendAuraEventsAt(events, scene, other, nil, reason, b.clockTime, combat)
				touched := slices.DeleteFunc(events[start:], func(e auraEvent) bool { return !carried && (e.Target.ID == "" || !group[e.Target.ID]) })
				events = events[:start+len(touched)]
				continue
			}
			for i, p := range paths {
				if carried && carrier != p.From.ID {
					continue
				}
				events = b.ss.appendGroupAuraEvents(events, scene, other, &paths[i], reason, b.clockTime, combat, group)
			}
		}
	}
	sortAuraEvents(events)
	if combat && len(paths) > 0 && len(events) > 1 {
		sortCombatAuraEvents(scene, events)
	}
	return events, nil
}
