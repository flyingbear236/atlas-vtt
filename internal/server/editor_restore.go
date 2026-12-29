package server

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func (s *Server) rejectEdit(ss *Session, p *peer, c Command, stream, digest string, previous Receipt, err error) {
	issue := err.Error()
	if c.Seq == 0 {
		s.send(p, map[string]string{"type": "error", "message": issue})
		return
	}
	ss.Receipts[stream] = Receipt{Seq: c.Seq, Digest: digest, Error: issue, Updated: time.Now().Unix()}
	b := newChangeBuilder(ss, c.SceneID, p.member.ID, c, stream, digest, currentChangeRevisions(ss, c.SceneID))
	if b.save(s, ss) != nil {
		if previous.Seq == 0 {
			delete(ss.Receipts, stream)
		} else {
			ss.Receipts[stream] = previous
		}
		s.send(p, map[string]any{"type": "saveError", "client": c.Client, "seq": c.Seq, "message": "Не удалось записать ответ"})
		return
	}
	s.pruneStoredReceipts(ss, stream)
	if memberIsGM(p.member) && !p.playerPreview {
		if p.sceneID == c.SceneID && ss.Scenes[p.sceneID] != nil {
			s.send(p, s.snapshotSceneForPeer(ss, p))
		} else {
			s.send(p, s.snapshotCampaign(ss, p.member))
		}
	}
	s.send(p, map[string]any{"type": "ack", "client": c.Client, "seq": c.Seq, "sceneId": c.SceneID, "error": issue, "revision": sceneRevision(ss, c.SceneID)})
}

func (s *Server) traverseEditor(ss *Session, p *peer, c Command, stream, digest string, prev Receipt) {
	reject := func(err error) { s.rejectEdit(ss, p, c, stream, digest, prev, err) }
	sc := ss.Scenes[c.SceneID]
	if c.Seq == 0 || c.Editor == nil || !memberIsGM(p.member) || p.playerPreview || c.SceneID == "" ||
		(!c.Editor.Catalog && (p.sceneID != c.SceneID || sc == nil)) || c.Editor.Catalog && sc != nil {
		reject(errors.New("История редактора недоступна"))
		return
	}
	undo, redo, v := ss.editTops(c.SceneID, p.member.ID)
	entry := undo
	if c.Type == "editorRedo" {
		entry = redo
	}
	if entry == nil || entry.ID != c.Editor.ID || v != c.Editor.Version || c.Editor.Catalog && entry.Kind != "sceneDelete" && entry.Kind != "sceneCreate" {
		reject(errEditStale)
		return
	}
	if why := ss.editIssue(entry); why != "" {
		reject(errors.New(why))
		return
	}
	e := *entry
	actual := slices.Clone(e.Changes)
	if !e.Redo {
		slices.Reverse(actual)
		for i := range actual {
			actual[i].Before, actual[i].After = actual[i].After, actual[i].Before
		}
	}
	if e.Geometry > 0 && geometryCommand(e.Kind) {
		// A stale gesture may span several consecutive Undo/Redo round trips.
		// Keep the affected revisions, sharing the immutable ChangeSet body.
		start := max(0, len(e.PreviousGeometry)-63)
		e.PreviousGeometry = append(slices.Clone(e.PreviousGeometry[start:]), e.Geometry)
	}
	e.Redo = !e.Redo
	e.LastCommand = id()
	before := currentChangeRevisions(ss, c.SceneID)
	var oldFloor board.Floor
	if sc != nil {
		oldFloor = sc.Floors[e.Floor]
	}
	restore, err := ss.applyEditor(&e, actual, c.at)
	if err != nil {
		reject(err)
		return
	}
	if err = ss.stageEdit(&e, true, actual); err != nil {
		restore()
		reject(err)
		return
	}
	if err = ss.stageCombatBoundary(c, c.SceneID, actual, false); err != nil {
		ss.finishEdit(false)
		restore()
		reject(err)
		return
	}
	ss.Receipts[stream] = Receipt{Seq: c.Seq, Digest: digest, Updated: time.Now().Unix()}
	b := newChangeBuilder(ss, c.SceneID, p.member.ID, c, stream, digest, before)
	b.set.ID = e.LastCommand
	b.set.RootActionID = e.ID
	b.set.Changes = actual
	b.set.After = currentChangeRevisions(ss, c.SceneID)
	// Structural edits also affect references and publication metadata.
	write := campaignWrite{ChangeSet: &b.set, Full: map[string]*Session{ss.ID: ss}}
	if e.Kind == bestiaryEdit {
		write.Full = nil
	} else if e.Kind == inkEditKind {
		// The receipt is durable, the drawing is not. No scene rewrite or geometry revision.
		write.Full = nil
	} else if e.Kind == "patchObstacles" && len(actual) > 0 && slices.IndexFunc(actual, func(x stateChange) bool { return x.Key.Entity != "obstacleSegment" && x.Key.Entity != "obstacleNode" }) < 0 {
		write.Full = nil
		// Actual node removals depend on surviving segments, not only
		// on the author of the original endpoint.
		next := ss.Scenes[e.SceneID].Floors[e.Floor]
		patch := &board.ObstaclePatch{}
		patch.Nodes = map[string]geom.ScenePoint{}
		for _, x := range actual {
			if x.Key.Entity == "obstacleSegment" {
				patch.Remove = append(patch.Remove, x.Key.ID)
			} else {
				patch.Nodes[x.Key.ID] = geom.ScenePoint{}
			}
		}
		for id := range e.Endpoints {
			patch.Nodes[id] = geom.ScenePoint{}
		}
		b.set.Changes = nil
		b.obstaclePatch(ss.Scenes[e.SceneID], oldFloor, next, patch)
	}
	departures := effectClockBatch{ss: ss, clockTime: c.at}
	if write.Full != nil {
		err = s.stageDepartures(&departures, e.Kind == "sceneUpdate", "")
	}
	if err == nil {
		err = s.persistLocked(write)
	}
	ss.finishEdit(err == nil)
	s.finishCombatBoundary(ss, err == nil)
	if err != nil {
		departures.rollback()
		restore()
		if prev.Seq == 0 {
			delete(ss.Receipts, stream)
		} else {
			ss.Receipts[stream] = prev
		}
		s.send(p, map[string]any{"type": "saveError", "client": c.Client, "seq": c.Seq, "message": "Не удалось сохранить изменение истории"})
		return
	}
	if departures.hasChanges() {
		departures.publish(s, c.at)
		s.refreshNPCsAfterClock(&departures, c.at)
	}
	s.pruneStoredReceipts(ss, stream)
	ack := map[string]any{"type": "ack", "client": c.Client, "seq": c.Seq, "sceneId": e.SceneID, "revision": sceneRevision(ss, e.SceneID)}
	if e.Kind == "wardrobeApply" {
		ids := map[string]bool{}
		for _, x := range actual {
			ids[x.Key.ID] = false
		}
		s.publishCharacterTokens(ss, ids)
		s.refreshCharacterWatches(ss, ids, false)
		s.publishBestiaryChanged(ss)
		s.publishEdits(ss, e.SceneID)
		s.send(p, ack)
		return
	}
	if e.Kind == bestiaryEdit {
		s.publishBestiaryChanged(ss)
		s.publishEdits(ss, e.SceneID)
		s.send(p, ack)
		return
	}
	if e.Kind == "mediaLibrary" {
		s.publishMediaRevision(ss)
		s.publishEdits(ss, e.SceneID)
		s.send(p, ack)
		return
	}
	if e.Kind == inkEditKind {
		s.publishInkEdit(ss, sc, p, entry)
		s.send(p, ack)
		return
	}
	current := ss.Scenes[e.SceneID]
	if current == nil {
		for other := range s.peers {
			if other.session == ss.ID && other.sceneID == e.SceneID {
				other.sceneID = ""
				other.fog = nil
			}
		}
		s.fog.cleanup = true
	} else {
		if e.Kind == "floorCreate" || e.Kind == "floorDelete" {
			delete(current.npcFloors, e.Floor)
			if current.Fog != nil {
				s.fog.cleanup = true
			}
		}
		if current.RealtimeMoveEpoch == current.Revision {
			current.pruneMemory()
			clear(current.motions)
		}
		if sc == nil {
			s.resumeSceneNPCs(current, c.at)
			s.syncNPCBehavior(ss, current, c.at)
		}
		for other := range s.peers {
			if other.session == ss.ID && other.sceneID == current.ID {
				other.previewChoicesSent = false
				if !current.Published && !memberIsGM(other.member) {
					other.sceneID = ""
					other.fog = nil
				}
			}
		}
		s.publishEditorSnapshot(ss, e.SceneID, ss.CharacterRevision != before.Character)
	}
	if ss.CampaignRevision != before.Campaign {
		s.publishCampaign(ss)
	}
	if ss.CharacterRevision != before.Character {
		s.publishBestiaryChanged(ss)
		s.refreshCharacterWatches(ss, nil, true)
	}
	s.send(p, ack)
}

// Validate on detached maps. No action executor, movement, area entry or
// clock event runs while switching between the two recorded results.
func (ss *Session) applyEditor(e *editorEntry, actual []stateChange, now time.Time) (func(), error) {
	sc := ss.Scenes[e.SceneID]
	if e.Kind == "wardrobeApply" {
		return ss.restoreWardrobe(actual)
	}
	if e.Kind == bestiaryEdit {
		return ss.applyBestiaryEdit(e.SceneID, actual)
	}
	if e.Kind == "mediaLibrary" {
		return ss.applyMediaEdit(e.SceneID, actual, now)
	}
	if e.Kind == inkEditKind {
		return applyInkEdit(sc, e)
	}
	var old, next Scene
	if sc != nil {
		old = *sc
		next = old
	}
	characters := ss.CharacterInstances
	sources := ss.CharacterSources
	changedChars := map[string]bool{}
	copied := map[string]bool{}
	removed, structure, tokenChange := false, false, false
	for i, x := range actual {
		k := x.Key
		if k.SceneID != e.SceneID {
			return nil, errEditConflict
		}
		first := !copied[k.Entity]
		copied[k.Entity] = true
		var err error
		switch k.Entity {
		case "editorScene":
			structure = true
			tokenChange = true
			if x.After == nil {
				if sc == nil || len(sc.Areas) != 0 || sc.Maneuver != nil || len(sc.Preparations) > 0 {
					return nil, errEditConflict
				}
				var expected Scene
				if json.Unmarshal(x.Before, &expected) != nil {
					return nil, errEditConflict
				}
				check := old
				check.Revision = expected.Revision
				check.RealtimeMoveEpoch = expected.RealtimeMoveEpoch
				check.Floors = maps.Clone(check.Floors)
				for id, f := range check.Floors {
					f.GeometryRevision = expected.Floors[id].GeometryRevision
					check.Floors[id] = f
				}
				e.Geometry = max(e.Geometry, old.Revision)
				for _, f := range old.Floors {
					e.Geometry = max(e.Geometry, f.GeometryRevision)
				}
				if _, _, err = editValue(check, true, x); err != nil {
					return nil, err
				}
				removed = true
			} else {
				if sc != nil || json.Unmarshal(x.After, &next) != nil || next.ID != e.SceneID {
					return nil, errEditConflict
				}
				next.Revision = max(e.After.Scene, e.Before.Scene, next.Revision, e.Geometry)
				for id, f := range next.Floors {
					f.GeometryRevision = max(next.Revision, f.GeometryRevision) + 1
					next.Floors[id] = f
				}
			}
		case "sceneInfo":
			structure = true
			info := editorSceneInfo{next.Name, next.Published, next.Cover, next.Background}
			info, _, err = editValue(info, true, x)
			next.Name, next.Published, next.Cover, next.Background = info.Name, info.Published, info.Cover, info.Background
		case "editorSource":
			if first {
				sources = maps.Clone(sources)
				if sources == nil {
					sources = map[string]CharacterTOMLSource{}
				}
			}
			err = editApply(sources, x)
		case "editorCharacter":
			if first {
				characters = maps.Clone(characters)
				if characters == nil {
					characters = map[string]CharacterInstance{}
				}
			}
			// A full character edit recorded before a shortcut assignment
			// still applies to the same character. Keep the current shortcuts.
			if current, exists := characters[k.ID]; exists && k.Component == "" && x.Before != nil {
				x, err = restoreWithCurrentHotkeys(x, current)
				if err != nil {
					return nil, err
				}
				actual[i] = x
			}
			if k.Component == "unplacedOwnerIds" {
				current, ok := characters[k.ID]
				if !ok {
					return nil, errEditConflict
				}
				x.Key = editObject(k)
				current.UnplacedOwnerIDs, _, err = editValue(current.UnplacedOwnerIDs, len(current.UnplacedOwnerIDs) > 0, x)
				characters[k.ID] = current
			} else {
				err = editApply(characters, x)
				for i := range characters[k.ID].TimedEffects {
					restoreEffectAnchor(&characters[k.ID].TimedEffects[i], ss.CharacterInstances[k.ID].TimedEffects, now)
				}
			}
			changedChars[k.ID] = true
		case "editorAreas":
			next.nextAreaClock = time.Time{}
			next.Areas, _, err = editValue(next.Areas, true, x)
			for i := range next.Areas {
				next.Areas[i].anchor = now
			}
		case "editorToken":
			if first {
				next.Tokens = maps.Clone(next.Tokens)
			}
			if next.Maneuver != nil || len(next.Preparations) > 0 || sc != nil && sc.wallEditors > 0 && k.Component == "floorId" {
				return nil, errEditConflict
			}
			tokenChange = true
			err = editApply(next.Tokens, x)
			if k.Component == "" && x.After == nil && next.npcActor(k.ID).Enabled && !slices.ContainsFunc(actual, func(a stateChange) bool { return a.Key.Entity == "editorActor" && a.Key.ID == k.ID }) {
				return nil, errEditConflict
			}
		case "editorOrder":
			if first {
				next.NPCOrders = maps.Clone(next.NPCOrders)
				if next.NPCOrders == nil {
					next.NPCOrders = map[string]npcOrder{}
				}
			}
			err = editApply(next.NPCOrders, x)
		case "editorZone", "zonePlaces", "editorActor", "editorNPCGroup":
			if !copied["behavior"] {
				if next.NPCBehavior == nil {
					next.NPCBehavior = &npcBehavior{}
				}
				b := *next.NPCBehavior
				b.Actors = maps.Clone(b.Actors)
				b.Zones = maps.Clone(b.Zones)
				if b.Zones == nil {
					b.Zones = map[string]npcZone{}
				}
				if b.Actors == nil {
					b.Actors = map[string]npcActor{}
				}
				next.NPCBehavior = &b
				copied["behavior"] = true
			}
			switch k.Entity {
			case "editorZone":
				err = editApply(next.NPCBehavior.Zones, x)
			case "editorActor":
				err = editApply(next.NPCBehavior.Actors, x)
			case "editorNPCGroup":
				groups := slices.Clone(next.NPCBehavior.Groups)
				if x.After == nil {
					groups = slices.DeleteFunc(groups, func(g string) bool { return g == k.ID })
				} else if !slices.Contains(groups, k.ID) {
					groups = append(groups, k.ID)
				}
				next.NPCBehavior.Groups = groups
			case "zonePlaces":
				a, ok := next.NPCBehavior.Actors[k.ID]
				if !ok {
					return nil, errEditConflict
				}
				a.Settings.Places, _, err = editValue(a.Settings.Places, true, x)
				next.NPCBehavior.Actors[k.ID] = a
			}
		case "layer":
			if first {
				next.Layers = maps.Clone(next.Layers)
			}
			err = editApply(next.Layers, x)
		case "element":
			if k.Component == "transform" && next.Elements[k.ID].Locked {
				return nil, errors.New("Элемент заблокирован")
			}
			if first {
				next.Elements = maps.Clone(next.Elements)
			}
			err = editApply(next.Elements, x)
			if err == nil && sc != nil && !ss.validAnchorEdit(sc, k.ID, next.Elements[k.ID]) {
				return nil, errAnchorEdit
			}
		case "transition":
			if first {
				next.Transitions = maps.Clone(next.Transitions)
			}
			err = editApply(next.Transitions, x)
		case "editorFloor", "boundary":
			if first {
				next.Floors = maps.Clone(next.Floors)
			}
			if k.Entity == "editorFloor" && k.Component == "" {
				if x.After == nil {
					f, ok := next.Floors[k.ID]
					var recorded board.Floor
					if !ok || json.Unmarshal(x.Before, &recorded) != nil {
						return nil, errEditConflict
					}
					e.Geometry = max(e.Geometry, f.GeometryRevision)
					f.GeometryRevision = recorded.GeometryRevision
					next.Floors[k.ID] = f
				}
			}
			err = editApply(next.Floors, x)
			if err == nil && k.Entity == "editorFloor" && k.Component == "" && x.After != nil {
				f := next.Floors[k.ID]
				f.GeometryRevision = max(f.GeometryRevision, e.Geometry) + 1
				e.Geometry = f.GeometryRevision
				next.Floors[k.ID] = f
			}
		case "obstacleNode", "obstacleSegment":
			if !copied["walls"] {
				f, ok := next.Floors[e.Floor]
				if !ok {
					return nil, errEditConflict
				}
				next.Floors = maps.Clone(next.Floors)
				f, err = restoreWalls(f, actual, e)
				next.Floors[e.Floor] = f
				e.Geometry = f.GeometryRevision
				copied["walls"] = true
			}
		default:
			return nil, errEditConflict
		}
		if err != nil {
			return nil, err
		}
	}
	if copied["boundary"] {
		f := next.Floors[e.Floor]
		f.GeometryRevision++
		next.Floors[f.ID] = f
		e.Geometry = f.GeometryRevision
	}
	if !removed {
		if !validateSceneStructure(&next, ss.Assets, ss.Members, characters) || validateSceneObstacleReferences(&next, ss.Ruleset) != nil || len(next.Tokens) > maxSceneTokens {
			return nil, errEditConflict
		}
		if next.NPCBehavior != nil {
			if copied["editorNPCGroup"] {
				next.NPCBehavior.Groups = next.NPCBehavior.groupNames()
			}
			if next.NPCBehavior.validate() != nil {
				return nil, errEditConflict
			}
			for _, z := range next.NPCBehavior.Zones {
				if next.Floors[z.Floor].ID == "" {
					return nil, errEditConflict
				}
			}
		}
		for _, a := range next.Areas {
			if next.Floors[a.FloorID].ID == "" {
				return nil, errEditConflict
			}
		}
		if copied["editorToken"] && sc != nil {
			for _, x := range actual {
				if x.Key.Entity != "editorToken" {
					continue
				}
				t, exists := next.Tokens[x.Key.ID]
				if exists && t.CharacterInstanceID != "" && (characters[t.CharacterInstanceID].ID == "" || len(t.Color) > 32) {
					return nil, errEditConflict
				}
			}
		}
		if copied["element"] || structure {
			for _, v := range next.Elements {
				if v.Interaction != nil && groundItem(v) == nil && validateObjectInteraction(ss, v.Interaction) != nil {
					return nil, errEditConflict
				}
			}
		}
		next.Revision++
		if tokenChange {
			next.RealtimeMoveEpoch = next.Revision
		}
		next.runtime = nil
		next.rebuildRuntime()
	}
	for id := range changedChars {
		if _, ok := characters[id]; !ok {
			for ref := range ss.characterReferences[id] {
				if ref.SceneID != e.SceneID || !removed && next.Tokens[ref.TokenID].ID != "" {
					return nil, errEditConflict
				}
			}
		}
	}
	prevSources := ss.CharacterSources
	prevCharacters, prevAssets := ss.CharacterInstances, ss.Assets
	prevCampaign, prevRevision := ss.CampaignRevision, ss.CharacterRevision
	restore := func() {
		ss.CharacterSources = prevSources
		ss.CharacterInstances, ss.Assets = prevCharacters, prevAssets
		ss.CampaignRevision, ss.CharacterRevision = prevCampaign, prevRevision
		if sc == nil {
			delete(ss.Scenes, e.SceneID)
		} else {
			*sc = old
			ss.Scenes[e.SceneID] = sc
		}
		if tokenChange {
			rebuildCharacterReferences(ss)
		}
		for id := range changedChars {
			ss.trackTimedCharacter(id, now)
		}
	}
	if removed {
		delete(ss.Scenes, e.SceneID)
	} else if sc == nil {
		ss.Scenes[e.SceneID] = &next
	} else {
		*sc = next
	}
	ss.CharacterInstances = characters
	ss.CharacterSources = sources
	if tokenChange {
		rebuildCharacterReferences(ss)
	}
	if structure {
		ss.CampaignRevision++
	}
	if tokenChange || len(changedChars) > 0 || structure {
		ss.CharacterRevision++
	}
	for id := range changedChars {
		ss.trackTimedCharacter(id, now)
	}
	if len(e.Files) > 0 || len(changedChars) > 0 || structure {
		ss.Assets = maps.Clone(ss.Assets)
		refreshAssetOrphans(ss, now)
	}
	if (tokenChange || len(changedChars) > 0) && validateSessionCharacterState(ss) != nil {
		restore()
		return nil, errEditConflict
	}
	return restore, nil
}
