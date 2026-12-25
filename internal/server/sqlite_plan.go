package server

import "fmt"

// Deferred writes are keyed by identity, never by arrival order. Full scans
// are restricted to campaigns with structural edits or receipt eviction.
type pendingWrites struct {
	full     map[string]bool
	receipts map[receiptKey]bool
	content  map[contentKey]bool
	global   bool
}
type receiptKey struct{ campaign, stream string }
type contentKey struct {
	campaign, scene, element, floor string
	wait                            bool
}

// Coalesce repeated changes to the same decision. A pose-only write should
// never serialize the queue of an entire scene.
func (s *Server) deferNPCWait(ss *Session, sc *Scene, id string) {
	if ss == nil || ss.sim == nil || ss.Scenes[sc.ID] != sc {
		return
	}
	s.dirty = true
	if len(s.pending.content) >= 16384 {
		s.deferCampaign(ss)
		return
	}
	s.deferSceneClock(ss, sc)
	s.deferContentKey(contentKey{campaign: ss.ID, scene: sc.ID, wait: true, element: id})
}

func (s *Server) deferContent(ss *Session, scene *Scene, cmd Command) {
	if len(s.pending.content) >= 16384 {
		s.deferCampaign(ss)
		return
	}
	k := contentKey{campaign: ss.ID, scene: scene.ID}
	switch cmd.Type {
	case "elementPreview", "elementTransform":
		k.element = cmd.Element.ID
	case "saveAreaDraft", "saveObstacleDraft":
		k.floor = cmd.FloorID
	default:
		s.deferCampaign(ss)
		return
	}
	s.deferContentKey(k)
}

func (s *Server) deferSceneClock(ss *Session, sc *Scene) {
	s.deferContentKey(contentKey{campaign: ss.ID, scene: sc.ID})
}

func (s *Server) deferContentKey(k contentKey) {
	if s.pending.content == nil {
		s.pending.content = map[contentKey]bool{}
	}
	s.pending.content[k] = true
}

func (s *Server) deferCampaign(ss *Session) {
	if s.pending.full == nil {
		s.pending.full = map[string]bool{}
	}
	s.pending.full[ss.ID] = true
}
func (s *Server) deferReceipt(ss *Session, stream string) {
	if len(s.pending.receipts) >= maxReceiptsPerSession {
		s.deferCampaign(ss)
		return
	}
	if s.pending.receipts == nil {
		s.pending.receipts = map[receiptKey]bool{}
	}
	s.pending.receipts[receiptKey{ss.ID, stream}] = true
}

func (st *sqliteStore) plan(w campaignWrite) (map[string]*rowBatch, error) {
	batches := map[string]*rowBatch{}
	batch := func(cid string) *rowBatch {
		if b := batches[cid]; b != nil {
			return b
		}
		b := &rowBatch{old: st.lookup(cid), changed: map[rowKey][]byte{}}
		batches[cid] = b
		return b
	}
	if w.All || w.Global || w.Pending.global {
		b := batch("")
		b.seen = map[rowKey]bool{}
		b.global(w.Snapshot)
	}
	for cid, ss := range w.Full {
		b := batch(cid)
		b.seen = map[rowKey]bool{}
		b.campaign(ss)
		if records := w.ImportHistory[cid]; len(records) > 0 && len(b.old) == 0 {
			putRows(b, "archiveRecord", "", "", records)
		}
	}
	if c := w.ChangeSet; c != nil && w.Full[c.CampaignID] == nil {
		ss := w.Snapshot.Sessions[c.CampaignID]
		b := batch(ss.ID)
		b.header(ss)
		if c.Stream != "" {
			putItem(b, rowKey{kind: "receipt", id: c.Stream}, ss.Receipts)
			putItem(b, rowKey{kind: "stream", id: c.Stream}, ss.ActionStreams)
			if roll := ss.Receipts[c.Stream].RollEvent; roll != nil {
				if w.EvictedRoll != "" && w.EvictedRoll != roll.ID {
					b.remove(rowKey{kind: "roll", id: w.EvictedRoll})
				}
				b.put(rowKey{kind: "roll", id: roll.ID}, roll)
				b.rollOrder(ss)
			}
		}
		b.command(ss, c)
	}
	for _, clock := range w.Clocks {
		ss := clock.ss
		if w.Full[ss.ID] != nil {
			continue
		}
		b := batch(ss.ID)
		b.header(ss)
		for id := range clock.changed {
			putItem(b, rowKey{kind: "character", id: id}, ss.CharacterInstances)
		}
		for sc := range clock.areaBefore {
			b.put(rowKey{kind: "areas", scene: sc.ID}, sc.Areas)
		}
	}
	for k := range w.Pending.receipts {
		if ss := w.Snapshot.Sessions[k.campaign]; ss != nil && w.Full[k.campaign] == nil {
			putItem(batch(k.campaign), rowKey{kind: "receipt", id: k.stream}, ss.Receipts)
		}
	}
	for k := range w.Pending.content {
		ss := w.Snapshot.Sessions[k.campaign]
		if ss == nil || w.Full[ss.ID] != nil {
			continue
		}
		sc := ss.Scenes[k.scene]
		if sc == nil {
			continue
		}
		b := batch(ss.ID)
		if k.wait {
			b.npcWait(sc, k.element)
		} else if k.element != "" {
			b.sceneHeader(sc)
			putItem(b, rowKey{kind: "element", scene: sc.ID, id: k.element}, sc.Elements)
		} else if k.floor == "" {
			b.sceneHeader(sc)
		} else if floor, ok := sc.Floors[k.floor]; ok {
			b.floorHeader(sc.ID, floor)
		}
	}
	for k := range w.PoseKeys {
		ss := w.Snapshot.Sessions[k.CampaignID]
		if ss == nil || w.Full[ss.ID] != nil {
			continue
		}
		sc := ss.Scenes[k.SceneID]
		if sc == nil {
			continue
		}
		b := batch(ss.ID)
		if !b.seenScene(sc.ID) {
			b.sceneHeader(sc)
			if len(sc.Areas) > 0 {
				b.put(rowKey{kind: "areas", scene: sc.ID}, sc.Areas)
			}
		}
		b.putToken(sc, k.TokenID)
		putItem(b, rowKey{kind: "order", scene: sc.ID, id: k.TokenID}, sc.NPCOrders)
		if sc.NPCBehavior != nil {
			putItem(b, rowKey{kind: "npcActor", scene: sc.ID, id: k.TokenID}, sc.NPCBehavior.Actors)
		}
	}
	for cid, b := range batches {
		if ss := w.Snapshot.Sessions[cid]; ss != nil && ss.sim != nil && w.Full[cid] == nil {
			// A commit can advance the scene clock independently of the
			// waiting NPC. Persist that elapsed time without rewriting each wait.
			for _, sc := range ss.sim.real {
				if len(sc.npcPending) > 0 && !b.seenScene(sc.ID) {
					b.sceneHeader(sc)
				}
			}
			for _, p := range ss.PendingActions {
				if sc := ss.sim.active[p.SceneID]; sc != nil && !b.seenScene(sc.ID) {
					b.sceneHeader(sc)
				}
			}
			if sc := ss.sim.active[ss.CombatSceneID]; sc != nil && sc.Maneuver != nil && !b.seenScene(sc.ID) {
				b.sceneHeader(sc)
			}
		}
		if b.err != nil {
			return nil, b.err
		}
		if b.seen != nil {
			for k := range b.old {
				if !b.seen[k] && k.kind != "archiveRecord" {
					b.remove(k)
				}
			}
		}
		if len(b.changed) == 0 {
			delete(batches, cid)
		}
	}
	if w.Deleted != "" {
		batches[w.Deleted] = nil
	}
	if w.All {
		for cid := range st.index {
			if cid != "" && w.Snapshot.Sessions[cid] == nil {
				batches[cid] = nil
			}
		}
	}
	return batches, nil
}

func (b *rowBatch) seenScene(id string) bool {
	if b.scenes == nil {
		b.scenes = map[string]bool{}
	}
	seen := b.scenes[id]
	b.scenes[id] = true
	return seen
}

func (b *rowBatch) command(ss *Session, c *ChangeSet) {
	var wroteBestiary bool
	if c.After.Action > c.Before.Action {
		for i := len(ss.ActionHistory) - 1; i >= 0; i-- {
			e := ss.ActionHistory[i]
			if e.Revision <= c.Before.Action {
				break
			}
			b.put(actionKey(e.Revision), e)
			if e.Revision > MaxRollHistory {
				b.remove(actionKey(e.Revision - MaxRollHistory))
			}
		}
	}
	if sc := ss.Scenes[c.SceneID]; sc != nil && c.Before.Scene != c.After.Scene {
		b.sceneHeader(sc)
	}
	for _, change := range c.Changes {
		k := change.Key
		sc := ss.Scenes[k.SceneID]
		switch k.Entity {
		case "bestiaryDirectory", "bestiaryPlacement":
			if !wroteBestiary {
				b.put(rowKey{kind: "bestiary"}, ss.Bestiary)
				wroteBestiary = true
			}
		case "campaign": // covered by header
		case "editorCharacter", "editorAreas": // Covered by the original clock changes.
		case "character":
			putItem(b, rowKey{kind: "character", id: k.ID}, ss.CharacterInstances)
		case "actionProgress":
			putItem(b, rowKey{kind: "progress", id: k.ID}, ss.PendingActions)
		case "element":
			putItem(b, rowKey{kind: "element", scene: k.SceneID, id: k.ID}, sc.Elements)
		case "token":
			b.putToken(sc, k.ID)
		case "npcActor":
			if sc.NPCBehavior != nil {
				putItem(b, rowKey{kind: "npcActor", scene: k.SceneID, id: k.ID}, sc.NPCBehavior.Actors)
			}
		case "npcOrder":
			putItem(b, rowKey{kind: "order", scene: k.SceneID, id: k.ID}, sc.NPCOrders)
		case "scene":
			if k.Component == "realtimeMoveEpoch" {
				b.sceneHeader(sc)
			} else {
				b.simulation(sc)
			}
		case "floor":
			b.floorHeader(sc.ID, sc.Floors[k.FloorID])
		case "obstacleNode", "obstacleSegment":
			g := sc.Floors[k.FloorID].Obstacles
			key := rowKey{kind: "node", scene: k.SceneID, floor: k.FloorID, id: k.ID}
			if k.Entity == "obstacleSegment" {
				key.kind = "segment"
			}
			if g == nil {
				b.remove(key)
			} else if key.kind == "node" {
				putItem(b, key, g.Nodes)
			} else {
				putItem(b, key, g.Segments)
			}
		default:
			b.err = fmt.Errorf("unknown change entity %q", k.Entity)
		}
	}
}
