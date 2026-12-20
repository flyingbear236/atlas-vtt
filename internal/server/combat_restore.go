package server

import (
	"errors"
	"maps"
	"slices"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func (sc *Scene) committedToken(t Token) Token {
	if angle, ok := sc.combatHeadings[t.ID]; ok {
		t.LookAngle = angle
	}
	return t
}

func (sc *Scene) discardCombatHeadings() {
	for id := range sc.combatHeadings {
		if t, ok := sc.Tokens[id]; ok {
			sc.Tokens[id] = sc.committedToken(t)
		}
	}
	sc.combatHeadings = nil
}

// Apply to detached state before publishing any change. Logical turn IDs are
// part of aura contacts and preparations. Transport freshness uses Context.
func (ss *Session) applyCombat(sc *Scene, b *changeBuilder, now time.Time) (func(), error) {
	old := *sc
	next := old
	characters := ss.CharacterInstances
	changed := map[string]bool{}
	floors := map[string]bool{}
	tokens := len(old.combatHeadings) > 0
	if tokens {
		next.Tokens = maps.Clone(old.Tokens)
		next.discardCombatHeadings()
	}
	for _, x := range b.set.Changes {
		k := x.Key
		if k.SceneID != "" && k.SceneID != sc.ID {
			return nil, errEditConflict
		}
		var err error
		switch k.Entity {
		case "character":
			ch, ok := characters[k.ID]
			if !ok || k.Component == "" {
				return nil, errEditConflict
			}
			if len(changed) == 0 {
				characters = maps.Clone(characters)
			}
			if k.Component == "resourceCurrent" {
				if !changed[k.ID] {
					ch.ResourceCurrent = maps.Clone(ch.ResourceCurrent)
				}
				if ch.ResourceCurrent == nil {
					ch.ResourceCurrent = map[string]defs.StatValue{}
				}
				x.Key = changeKey{ID: k.Subkey}
				err = editApply(ch.ResourceCurrent, x)
				characters[k.ID] = ch
			} else {
				err = editApply(characters, x)
			}
			changed[k.ID] = true
		case "token":
			if k.Component != "pose" || x.After == nil {
				return nil, errEditConflict
			}
			if !tokens {
				next.Tokens = maps.Clone(old.Tokens)
				tokens = true
			}
			t, ok := next.Tokens[k.ID]
			x.Key = editObject(k)
			pos, _, problem := editValue(poseOf(t), ok, x)
			if problem != nil || !ok {
				return nil, errEditConflict
			}
			t.X, t.Y, t.LookAngle = pos.X, pos.Y, pos.LookAngle
			t.FloorID, t.LayerID, t.TransitionRevision = pos.FloorID, pos.LayerID, pos.Transition
			if next.Floors[tokenFloorID(&next, t)].ID == "" || t.LayerID != "" && next.Layers[t.LayerID].ID == "" {
				return nil, errEditConflict
			}
			next.Tokens[t.ID] = t
		case "scene":
			x.Key = editObject(k)
			switch k.Component {
			case "areas":
				next.Areas, _, err = editValue(next.Areas, next.Areas != nil, x)
				for i := range next.Areas {
					if err == nil {
						next.Areas[i].anchor = now
					}
				}
			case "preparations":
				next.Preparations, _, err = editValue(next.Preparations, next.Preparations != nil, x)
			case "initiative":
				next.Initiative, _, err = editValue(next.Initiative, true, x)
				if !maptools.ValidInitiative(next.Initiative) {
					return nil, errEditConflict
				}
			default:
				return nil, errEditConflict
			}
		case "obstacleSegment":
			f := next.Floors[k.FloorID]
			if f.Obstacles == nil || k.Component != "open" || x.After == nil {
				return nil, errEditConflict
			}
			if !floors[f.ID] {
				if len(floors) == 0 {
					next.Floors = maps.Clone(old.Floors)
				}
				floors[f.ID] = true
				g := *f.Obstacles
				g.Segments = maps.Clone(g.Segments)
				f.Obstacles = &g
				f.GeometryRevision++
				next.Floors[f.ID] = f
				b.record(changeKey{SceneID: sc.ID, Entity: "floor", FloorID: f.ID, ID: f.ID, Component: "geometryRevision"}, f.GeometryRevision-1, true, f.GeometryRevision, true)
			}
			door, ok := f.Obstacles.Segments[k.ID]
			x.Key = editObject(k)
			door.Open, _, err = editValue(door.Open, ok, x)
			f.Obstacles.Segments[k.ID] = door
		default:
			return nil, errEditConflict
		}
		if err != nil {
			return nil, err
		}
	}
	if len(changed) > 0 {
		registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
		if err != nil {
			return nil, errEditConflict
		}
		for id := range changed {
			if ValidateCharacterInstance(characters[id], registry) != nil {
				return nil, errEditConflict
			}
		}
	}
	next.Revision++
	next.RealtimeMoveEpoch = next.Revision
	next.motions = nil
	next.runtime = nil
	next.rebuildRuntime()
	previous, rev, dirty := ss.CharacterInstances, ss.CharacterRevision, ss.areaModifiersDirty
	*sc = next
	ss.CharacterInstances = characters
	if len(changed) > 0 {
		ss.CharacterRevision++
	}
	// Membership and aura contacts are already part of the restored image.
	restore := func() {
		*sc = old
		ss.CharacterInstances, ss.CharacterRevision, ss.areaModifiersDirty = previous, rev, dirty
		ss.combatBlockCache = nil
	}
	for _, e := range sc.Initiative.Entries {
		if sc.Tokens[e.TokenID].ID == "" {
			restore()
			return nil, errEditConflict
		}
	}
	if validateAreas(ss) != nil || validateManeuvers(ss) != nil {
		restore()
		return nil, errEditConflict
	}
	for _, p := range sc.Preparations {
		if _, _, _, ok := preparationOwner(ss, sc, p); !ok {
			restore()
			return nil, errEditConflict
		}
	}
	return restore, nil
}

func (s *Server) traverseCombat(ss *Session, p *peer, c Command, stream, digest string, prev Receipt) {
	reject := func(err error) { s.rejectEdit(ss, p, c, stream, digest, prev, err) }
	sc, h := ss.Scenes[c.SceneID], ss.battle
	if c.Seq == 0 || c.Combat == nil || !memberIsGM(p.member) || p.playerPreview || sc == nil || p.sceneID != sc.ID || ss.CombatSceneID != sc.ID || h == nil || h.Scene != sc.ID {
		reject(errors.New("История боя доступна ведущему на текущей боевой сцене"))
		return
	}
	redo := c.Type == "combatRedo"
	step := h.top(redo)
	req := c.Combat
	if req.Version != h.Version || req.Epoch != h.Epoch || step == nil || req.ID != step.RootActionID {
		reject(errEditStale)
		return
	}
	if issue := ss.combatReason(step); issue != "" {
		reject(errors.New(issue))
		return
	}
	if sc.Maneuver != nil {
		reject(errors.New(waitingManeuverIssue))
		return
	}
	b := newChangeBuilder(ss, sc.ID, p.member.ID, c, stream, digest, currentChangeRevisions(ss, sc.ID))
	b.set.RootActionID = step.RootActionID
	b.set.Changes = slices.Clone(step.Changes)
	if !redo {
		slices.Reverse(b.set.Changes)
		for i := range b.set.Changes {
			x := &b.set.Changes[i]
			x.Before, x.After = x.After, x.Before
		}
	}
	now := time.Now()
	restore, err := ss.applyCombat(sc, b, now)
	if err != nil {
		reject(err)
		return
	}
	next := *h
	if redo {
		next.Cursor++
	} else {
		next.Cursor--
	}
	next.Version++
	next.Context = id()
	next.Corrections = append(slices.Clone(h.Corrections[max(0, len(h.Corrections)-maxChangeGroups+1):]), combatCorrection{req.ID, p.member.ID, redo, now.UTC()})
	ss.previousBattle, ss.battle, ss.battleDirty = h, &next, true
	ss.Receipts[stream] = Receipt{Seq: c.Seq, Digest: digest, Updated: now.Unix()}
	b.set.After = currentChangeRevisions(ss, sc.ID)
	ss.blockDoorEdits(&b.set)
	err = s.persistLocked(campaignWrite{ChangeSet: &b.set})
	ss.finishEdit(err == nil)
	ss.finishBattle(err == nil)
	if err != nil {
		restore()
		if prev.Seq == 0 {
			delete(ss.Receipts, stream)
		} else {
			ss.Receipts[stream] = prev
		}
		s.send(p, map[string]any{"type": "saveError", "client": c.Client, "seq": c.Seq, "message": "Не удалось записать исправление боя"})
		return
	}
	s.pruneStoredReceipts(ss, stream)
	affected := map[string]bool{}
	for _, x := range step.Changes {
		if x.Key.Entity == "character" {
			for ref := range ss.characterReferences[x.Key.ID] {
				affected[ref.SceneID] = true
			}
			ss.trackTimedCharacter(x.Key.ID, now)
			delete(ss.combatBlockCache, x.Key.ID)
		}
	}
	for other := range s.peers {
		if other.session == ss.ID && other.sceneID == sc.ID {
			other.previewChoicesSent = false
		}
	}
	s.publishEditorSnapshot(ss, sc.ID, true)
	// Other scenes may also display a sheet belonging to this combat.
	for other := range s.peers {
		if other.session == ss.ID && other.sceneID != "" && other.sceneID != sc.ID {
			if affected[other.sceneID] {
				s.send(other, s.snapshotSceneForPeer(ss, other))
				continue
			}
			s.send(other, map[string]any{"type": "combatHistory", "sceneId": other.sceneID, "battleContext": ss.combatContext()})
		}
	}
	if ss.CharacterRevision != b.set.Before.Character {
		s.publishBestiaryChanged(ss)
	}
	s.refreshCharacterWatches(ss, nil, true)
	s.send(p, map[string]any{"type": "ack", "client": c.Client, "seq": c.Seq, "sceneId": sc.ID, "revision": sc.Revision})
}
