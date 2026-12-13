package server

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/rulesource"
)

func validDoorRef(ref ActionInstanceRef) bool {
	return ref.DoorID != "" && ref.FloorID != "" && ref.CharacterID == "" && ref.ItemID == "" && ref.ElementID == ""
}

func actionDoor(scene *Scene, ref ActionInstanceRef) (board.ObstacleSegment, bool) {
	if scene == nil || !validDoorRef(ref) {
		return board.ObstacleSegment{}, false
	}
	g := scene.Floors[ref.FloorID].Obstacles
	if g == nil {
		return board.ObstacleSegment{}, false
	}
	door, ok := g.Segments[ref.DoorID]
	return door, ok && door.Kind == "door"
}

func doorCenter(scene *Scene, ref ActionInstanceRef, door board.ObstacleSegment) geom.ScenePoint {
	g := scene.Floors[ref.FloorID].Obstacles
	a, b := g.Nodes[door.A], g.Nodes[door.B]
	return geom.ScenePoint{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}
}

// Visibility of a closed door is evaluated on its observer-facing surface.
// This inset excludes endpoint contact, not intervening obstacles.
func actionSightPoint(from, to geom.ScenePoint, door bool) geom.ScenePoint {
	if !door {
		return to
	}
	dx, dy := from.X-to.X, from.Y-to.Y
	if d := math.Hypot(dx, dy); d > 0 {
		k := min(.5, max(1e-8, math.Max(math.Abs(to.X), math.Abs(to.Y))*1e-14)/d)
		to.X += dx * k
		to.Y += dy * k
	}
	return to
}

func visionSeesDoor(v *peerVision, floor string, point geom.ScenePoint) bool {
	if v == nil || v.mode == visionFull {
		return true
	}
	if v.floorID != floor {
		return false
	}
	for _, eye := range v.eyes {
		if eye.sees(actionSightPoint(eye.key.center, point, true)) {
			return true
		}
	}
	return false
}

func (a actionAudience) seesDoor(ref ActionInstanceRef, region bool) bool {
	if a.scene == nil || !sceneVisible(a.scene, a.peer.member) || a.peer.playerPreview && !a.scene.Published || ref.FloorID != currentFloorForPeer(a.peer, a.scene) {
		return false
	}
	door, ok := actionDoor(a.scene, ref)
	if !ok || door.Hidden {
		return false
	}
	point := doorCenter(a.scene, ref, door)
	if peerUsesPlayerProjection(a.peer) {
		if !renderAllowsPoint(a.scene.Floors[ref.FloorID], point) {
			return false
		}
		if !visionSeesDoor(a.vision, ref.FloorID, point) {
			return false
		}
	}
	if region && a.peer.region != nil {
		r := a.peer.region
		if point.X < r.Left || point.X > r.Right || point.Y < r.Top || point.Y > r.Bottom {
			return false
		}
	}
	return true
}

type actionDoorView struct {
	ID      string          `json:"id"`
	FloorID string          `json:"floorId"`
	A       geom.ScenePoint `json:"a"`
	B       geom.ScenePoint `json:"b"`
	Open    bool            `json:"open"`
}

func projectActionDoors(ss *Session, scene *Scene, floor string, region *SceneRegion, v *peerVision, player bool) []actionDoorView {
	out := []actionDoorView{}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	if f.source == nil {
		return out
	}
	// Query only the subscribed region; never send hidden door identities.
	bounds := geom.AABB{MinX: -1e12, MinY: -1e12, MaxX: 1e12, MaxY: 1e12}
	if region != nil {
		bounds = geom.AABB{MinX: region.Left, MinY: region.Top, MaxX: region.Right, MaxY: region.Bottom}
	}
	f.doors.within(bounds, func(edge obstacleEdge) {
		for _, id := range f.doorIDs[edge] {
			door := f.source.Segments[id]
			ref := ActionInstanceRef{DoorID: id, FloorID: floor}
			point := doorCenter(scene, ref, door)
			if player && (!visionSeesDoor(v, floor, point) || !renderAllowsPoint(scene.Floors[floor], point)) {
				continue
			}
			out = append(out, actionDoorView{id, floor, f.source.Nodes[door.A], f.source.Nodes[door.B], door.Open})
		}
	})
	return out
}

func (r *actionExecution) stageDoor(open bool) error {
	ref := r.refs["target"]
	door, ok := actionDoor(r.spatial.scene, ref)
	if !ok || door.Hidden {
		return fmt.Errorf("Дверь недоступна")
	}
	if r.plan.doors == nil {
		r.plan.doors = map[ActionInstanceRef]bool{}
	}
	r.plan.doors[ref] = open
	r.appendTraceStep(ActionTraceStep{Kind: "change", Name: "door:" + ref.DoorID, Before: traceScalar(door.Open), Result: traceScalar(open)})
	return nil
}

func (m *actionCommit) applyDoors(ss *Session) {
	scene := ss.Scenes[m.plan.SceneID]
	m.previousDoorSceneRevision = scene.Revision
	m.previousDoorFloors = map[string]board.Floor{}
	m.previousAreaDirty = ss.areaModifiersDirty
	for ref, open := range m.plan.doors {
		floor := scene.Floors[ref.FloorID]
		if _, ok := m.previousDoorFloors[floor.ID]; !ok {
			m.previousDoorFloors[floor.ID] = floor
			copy := *floor.Obstacles
			copy.Segments = maps.Clone(copy.Segments)
			floor.Obstacles = &copy
			floor.GeometryRevision++
		}
		segment := floor.Obstacles.Segments[ref.DoorID]
		segment.Open = open
		floor.Obstacles.Segments[ref.DoorID] = segment
		scene.Floors[floor.ID] = floor
	}
	scene.Revision++
	if scene.runtime != nil && scene.runtime.revision == m.previousDoorSceneRevision {
		scene.runtime.revision = scene.Revision
		for floor := range m.previousDoorFloors {
			delete(scene.runtime.preparedObstacles, floor)
		}
	}
	ss.areaModifiersDirty = true
}

func (m *actionCommit) rollbackDoors(ss *Session) {
	scene := ss.Scenes[m.plan.SceneID]
	for id, floor := range m.previousDoorFloors {
		scene.Floors[id] = floor
	}
	scene.Revision = m.previousDoorSceneRevision
	scene.rebuildRuntime()
	ss.areaModifiersDirty = m.previousAreaDirty
}

// Only the explicitly selected character's committed numeric writes are
// announced. No formulas, item IDs, or before/after values travel in this event.
type actionImpact struct {
	Name     string `json:"name"`
	Delta    string `json:"delta"`
	Negative bool   `json:"negative"`
}

func actionImpacts(plan *ActionChangePlan, target *ActionInstanceRef, stats map[string]defs.StatDefinition) []actionImpact {
	if plan == nil || target == nil || target.CharacterID == "" || target.ItemID != "" || target.ElementID != "" {
		return nil
	}
	var impacts []actionImpact
	for _, change := range plan.Changes {
		if change.Instance != *target || change.Before.Type() != change.After.Type() {
			continue
		}
		var delta string
		var negative bool
		switch change.Before.Type() {
		case defs.StatTypeInteger:
			d := change.After.Integer() - change.Before.Integer() // both values are safe integers
			if d == 0 {
				continue
			}
			delta, negative = strconv.FormatInt(d, 10), d < 0
		case defs.StatTypeNumber:
			d := change.After.Number() - change.Before.Number()
			if d == 0 || math.IsInf(d, 0) || math.IsNaN(d) {
				continue
			}
			delta, negative = strconv.FormatFloat(d, 'g', 12, 64), d < 0
		default:
			continue
		}
		name := change.Field
		if path, err := rulesource.ParsePath(change.Field); err == nil && len(path) >= 3 && path[0] == "stat" {
			id := rulesource.Path(path[1 : len(path)-1])
			name = strings.TrimSpace(stats[id].Name)
			if name == "" {
				name = "stat." + id
			}
			if path[len(path)-1] == "base" && stats[id].IsResource() {
				name += " (макс.)"
			}
			if stats[id].Movement && change.Before.Type() == defs.StatTypeInteger {
				delta = strconv.FormatFloat(float64(change.After.Integer()-change.Before.Integer())/1000, 'f', -1, 64)
				name += " (м)"
			}
		}
		impacts = append(impacts, actionImpact{Name: name, Delta: delta, Negative: negative})
	}
	return impacts
}

// Compare committed effective values, rather than only declared writes. This
// covers equipment, modifiers, periodic effects and derived resource maxima.
func effectiveStatImpacts(before, after CharacterInstance, registry EffectiveRegistry) []actionImpact {
	if before.ID == "" || after.ID == "" {
		return nil
	}
	old, err := characterStatsForRegistry(before, registry)
	if err != nil {
		return nil
	}
	next, err := characterStatsForRegistry(after, registry)
	if err != nil {
		return nil
	}
	ref := ActionInstanceRef{CharacterID: after.ID}
	plan := &ActionChangePlan{}
	for _, key := range defs.SortedIDs(next.Stats) {
		if v, ok := old.Stats[key]; ok && v != next.Stats[key] {
			plan.Changes = append(plan.Changes, ActionChange{Instance: ref, Field: "stat." + key + ".base", Before: v, After: next.Stats[key]})
		}
	}
	for _, key := range defs.SortedIDs(next.Resources) {
		if v, ok := old.Resources[key]; ok {
			// Movement is a physical distance; don't expose internal millimetres
			// as generic hit text or animate routine turn refills.
			n := next.Resources[key]
			if !registry.Stats[key].Movement && !registry.Stats[key].Budget && v.Current != n.Current {
				plan.Changes = append(plan.Changes, ActionChange{Instance: ref, Field: "stat." + key + ".current", Before: v.Current, After: n.Current})
			}
			if v.Initial != n.Initial {
				plan.Changes = append(plan.Changes, ActionChange{Instance: ref, Field: "stat." + key + ".base", Before: v.Initial, After: n.Initial})
			}
		}
	}
	return actionImpacts(plan, &ref, registry.Stats)
}

// Only send deltas for loaded, visible token representations. No source IDs
// or coordinates of hidden areas are sent. A single event per character and
// commit also coalesces multiple periodic writes and derived changes.
type effectiveImpactTarget struct {
	TargetID string         `json:"targetId"`
	ActorID  string         `json:"actorId,omitempty"`
	Changes  []actionImpact `json:"changes"`
}

func (s *Server) publishEffectiveImpacts(ss *Session, changed map[string][]actionImpact, executionID, actorID, selectedTarget string, action *actionJournalEntry) {
	if len(changed) == 0 {
		return
	}
	ids := defs.SortedIDs(changed)
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID == "" || p.region == nil || action != nil && action.GMOnly && peerUsesPlayerProjection(p) {
			continue
		}
		a := audienceForAction(ss, p)
		if a.scene == nil {
			continue
		}
		source, hasRoll, hasMessage := "", false, false
		if action != nil && p.sceneID == action.SceneID {
			if event, ok := a.project(action); ok {
				hasRoll, hasMessage = event.Roll != nil, event.hasAnnouncement()
				if actorID != "" && a.seesCharacter(actorID, false) {
					source = actorID
				}
			}
		}
		var targets []effectiveImpactTarget
		for _, cid := range ids {
			changes := changed[cid]
			if len(changes) == 0 || !a.seesCharacter(cid, false) {
				continue
			}
			visible := false
			for ref := range ss.characterReferences[cid] {
				if ref.SceneID == p.sceneID {
					if tok, ok := a.scene.Tokens[ref.TokenID]; ok && tokenLoadedForPeer(ss, p, a.scene, tok) {
						visible = true
						break
					}
				}
			}
			if !visible {
				continue
			}
			from := ""
			if cid == selectedTarget {
				from = source
			}
			// Animation is best effort, bounded independently of mechanics.
			targets = append(targets, effectiveImpactTarget{cid, from, changes[:min(len(changes), 16)]})
			if len(targets) >= 32 {
				break
			}
		}
		if len(targets) > 0 {
			s.send(p, map[string]any{"type": "actionImpactBatch", "executionId": executionID, "sceneId": p.sceneID, "targets": targets, "hasRoll": hasRoll, "hasMessage": hasMessage})
		}
	}
}

// Include only names of referenced mechanics, not the entire ruleset registry.
func sheetReferenceNames(session *Session, registry EffectiveRegistry, actions map[string]ActionDefinition, items map[string]inventorySheetDetail, direct []inventorySheetEffect, timed []timedEffectView) map[string]string {
	names := map[string]string{}
	add := func(raw string) {
		parts, err := rulesource.ParsePath(raw)
		if err != nil || len(parts) < 2 {
			return
		}
		if parts[0] == "actor" || parts[0] == "target" {
			parts = parts[1:]
		}
		if len(parts) < 2 {
			return
		}
		for end := len(parts); end >= 2; end-- {
			id := rulesource.Path(parts[1:end])
			var name string
			var fields *defs.RulesetFields
			switch parts[0] {
			case "stat":
				def, ok := registry.Stats[id]
				if !ok {
					continue
				}
				name, fields = def.Name, def.V04
			case "action":
				def, ok := registry.Actions[id]
				if !ok {
					continue
				}
				name, fields = def.Name, def.V04
			default:
				return
			}
			name = strings.TrimSpace(name)
			if name == "" {
				return
			}
			if end < len(parts) {
				suffix := rulesource.Path(parts[end:])
				label := suffix
				switch suffix {
				case "base", "current", "default":
					label = ""
				case "bonus":
					label = "Бонус"
				case "roll":
					label = "Бросок"
				}
				if fields != nil && len(parts)-end == 1 {
					if field, ok := fields.Values()[parts[end]].(map[string]any); ok {
						if v, ok := field["name"].(string); ok && strings.TrimSpace(v) != "" {
							label = v
						}
					}
				}
				if label != "" {
					name += " · " + label
				}
			}
			names[raw] = name
			names[rulesource.Path(parts)] = name
			return
		}
	}
	for _, effect := range timed {
		for _, target := range effect.Targets {
			add(target)
		}
	}
	for _, effect := range direct {
		for _, target := range effect.Targets {
			add(target)
		}
	}
	for _, item := range items {
		for _, effect := range item.Effects {
			for _, target := range effect.Targets {
				add(target)
			}
		}
	}
	for id := range actions {
		if plan, ok := session.Ruleset.actionPlans[id]; ok {
			for _, block := range plan.consequenceBlocks() {
				for _, apply := range block.apply {
					add(rulesource.Path(apply.path))
				}
			}
		}
	}
	return names
}
