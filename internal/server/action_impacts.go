package server

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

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
// or coordinates of hidden areas are sent. Distinct movement contacts can
// share a single commit, including changes that cancel out at the endpoint.
type maneuverImpactTiming struct {
	Stream   uint64  `json:"stream,omitempty"`
	Index    uint64  `json:"index,omitempty"`
	SceneID  string  `json:"-"`
	TokenID  string  `json:"tokenId"`
	FloorID  string  `json:"floorId"`
	Progress float64 `json:"progress"`
}

// A sweep can stop early. Geometry fractions refer to the requested path,
// while observers only receive the accepted prefix of that path.
type realtimeImpactPath struct {
	scene      *Scene
	from, to   Token
	start, end float64
}

func (b *effectClockBatch) captureAreaImpact(a AreaEffect, cid string, entering bool) {
	p := b.realtime
	if p == nil || p.from.CharacterInstanceID != cid || a.Aura != nil || a.FloorID != p.from.FloorID {
		return
	}
	from, to := auraPoint(p.from), auraPoint(p.to)
	if !entering {
		from, to = to, from
	}
	at := crossingAreaFraction(a, b.ss, p.scene, from, to)
	if !entering {
		at = 1 - at
	}
	fraction := p.start + (p.end-p.start)*at
	b.captureImpact("", "", cid, []string{cid}, &fraction)
}

func (b *effectClockBatch) bindRealtimeImpacts(scene *Scene, t Token, stamp motionStamp) {
	b.realtimeTiming = &maneuverImpactTiming{SceneID: scene.ID, TokenID: t.ID, FloorID: t.FloorID, Stream: stamp.Stream, Index: stamp.Index}
	// Static area membership is reconciled after wall grants. Order the visual
	// events by contact, without executing any of the writes a second time.
	progress := func(e batchImpactEvent) float64 {
		if e.fraction == nil {
			return 1
		}
		return *e.fraction
	}
	slices.SortStableFunc(b.impactEvents, func(a, c batchImpactEvent) int {
		return cmp.Compare(progress(a), progress(c))
	})
}

type batchImpactEvent struct {
	id, actor, target string
	changes           map[string][]actionImpact
	displays          map[string]CharacterDisplay
	fraction          *float64
	attack            *batchAttack
}

type impactProjectile struct {
	FloorID       string          `json:"floorId"`
	ActorTokenID  string          `json:"actorTokenId"`
	TargetTokenID string          `json:"targetTokenId,omitempty"`
	From          geom.ScenePoint `json:"from"`
	To            geom.ScenePoint `json:"to"`
	Miss          bool            `json:"miss,omitempty"`
	TargetRadius  float64         `json:"targetRadius,omitempty"`
}

type impactFailure struct {
	FloorID      string `json:"floorId"`
	ActorTokenID string `json:"actorTokenId"`
}

type batchAttack struct {
	projectile *impactProjectile
	failure    *impactFailure
	peers      map[*peer]bool
}

// Capture the firing pose and eligible viewers before a maneuver can move
// the target out of sight. Outcome IDs and stat changes carry no hit semantics.
func (s *Server) captureAttack(ss *Session, scene *Scene, req ActionExecutionRequest, aim *ActionMapPoint, outcomes []ActionOutcome, at time.Time) *batchAttack {
	miss := slices.ContainsFunc(outcomes, func(o ActionOutcome) bool { return o.Animation == outcomeAnimationMiss })
	if aim == nil && !miss {
		return nil
	}
	// Non-spatial actions may be initiated from a character sheet without
	// selecting a token. Only infer the actor when the placement is unique.
	if req.ActorTokenID == "" {
		ids := ss.sceneTokensForCharacter(req.CharacterID, scene.ID, nil)
		if len(ids) != 1 {
			return nil
		}
		req.ActorTokenID = ids[0]
	}
	from, to := scene.tokenAt(req.ActorTokenID, at), scene.tokenAt(req.TargetTokenID, at)
	floor := tokenFloorID(scene, from)
	if from.ID == "" || req.TargetTokenID != "" && to.ID == "" {
		return nil
	}
	attack := &batchAttack{}
	if aim != nil {
		if floor != aim.FloorID || from.ID == to.ID {
			return nil
		}
		path := &impactProjectile{FloorID: floor, ActorTokenID: from.ID, From: auraPoint(from), To: aim.ScenePoint, Miss: miss}
		if to.ID != "" {
			path.TargetTokenID, path.To = to.ID, auraPoint(to)
		}
		if miss {
			path.TargetRadius = to.Size / 2
			if to.ID == "" {
				path.TargetRadius = from.Size / 2
			}
		}
		attack.projectile = path
	} else {
		attack.failure = &impactFailure{FloorID: floor, ActorTokenID: from.ID}
	}
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID != scene.ID || p.region == nil || p.playerPreview && !scene.Published ||
			!tokenIntersectsRegion(from, *p.region) || to.ID != "" && !tokenIntersectsRegion(to, *p.region) {
			continue
		}
		a := audienceForActionAt(ss, p, at)
		if !a.seesTargetToken(from) || to.ID != "" && !a.seesTargetToken(to) {
			continue
		}
		if to.ID == "" && req.Target != nil && peerUsesPlayerProjection(p) && !a.seesHistoricalTarget(*req.Target) {
			continue
		}
		if to.ID == "" && aim != nil {
			r := p.region
			if aim.X < r.Left || aim.X > r.Right || aim.Y < r.Top || aim.Y > r.Bottom ||
				peerUsesPlayerProjection(p) && !renderAllowsPoint(scene.Floors[floor], aim.ScenePoint) ||
				req.Point != nil && !a.vision.seesPoint(floor, aim.ScenePoint) {
				continue
			}
		}
		if attack.peers == nil {
			attack.peers = map[*peer]bool{}
		}
		attack.peers[p] = true
	}
	return attack
}

// Capture after the authoritative write, not while planning geometry. Keep
// only visual snapshots and the last baseline for deduplication.
func (b *effectClockBatch) captureImpact(execution, actor, target string, ids []string, fraction *float64) {
	b.captureActionImpact(batchImpactEvent{id: execution, actor: actor, target: target, fraction: fraction}, ids)
}

func (b *effectClockBatch) captureActionImpact(event batchImpactEvent, ids []string) {
	if len(b.impactEvents) >= maxManeuverBoundaries {
		return
	}
	if len(ids) > 0 {
		b.captureImpactChanges(&event, ids)
	}
	if len(event.changes) > 0 || event.attack != nil && len(event.attack.peers) > 0 {
		if event.id == "" {
			event.id = id()
		}
		b.impactEvents = append(b.impactEvents, event)
	}
}

func (b *effectClockBatch) captureImpactChanges(event *batchImpactEvent, ids []string) {
	reg, err := b.areaRegistry()
	if err != nil {
		return
	}
	event.changes = map[string][]actionImpact{}
	event.displays = map[string]CharacterDisplay{}
	for _, cid := range ids {
		previous := b.before[cid]
		if captured, ok := b.impactAfter[cid]; ok {
			previous = captured
		}
		after := b.ss.CharacterInstances[cid]
		changes := effectiveStatImpacts(previous, after, reg)
		// A status or effect badge can change without a numeric delta.
		// Carry the timing barrier even when there is no floating number.
		if len(changes) == 0 && (event.fraction == nil || len(previous.TimedEffects) == len(after.TimedEffects)) {
			continue
		}
		event.changes[cid] = changes
		if b.impactAfter == nil {
			b.impactAfter = map[string]CharacterInstance{}
		}
		b.impactAfter[cid] = after
		if event.fraction != nil && len(b.ss.ResourceOverlays) > 0 {
			if display, ok := characterDisplayForConfig(b.ss, reg, cid); ok {
				event.displays[cid] = CharacterDisplay{ID: display.ID, Resources: display.Resources}
			}
		}
	}
}

func (b *effectClockBatch) publishBatchImpacts(s *Server) map[string]string {
	last := map[string]string{}
	if len(b.impactEvents) == 0 {
		return last
	}
	entries := make(map[string]*actionJournalEntry, len(b.checks))
	for i := range b.checks {
		entries[b.checks[i].ExecutionID] = &b.checks[i]
	}
	for _, event := range b.impactEvents {
		entry := entries[event.id]
		var timing *maneuverImpactTiming
		if b.realtimeTiming != nil && event.fraction != nil {
			stamp := *b.realtimeTiming
			end := 1.0
			if b.realtime != nil && b.realtime.end > 0 {
				end = b.realtime.end
			}
			stamp.Progress = max(0, min(1, *event.fraction/end))
			timing = &stamp
		}
		if m := b.maneuver; event.fraction != nil && m != nil && m.Phase == "" && m.Fraction > b.movementStart {
			// Do not attach stale coordinates across a floor transition. The
			// receiver maps this progress onto its confirmed move, not a timer
			// based on the length of the original unexecuted path.
			if scene := b.ss.Scenes[b.ss.CombatSceneID]; scene != nil && scene.Tokens[m.Path.From.ID].FloorID == m.Path.From.FloorID {
				timing = &maneuverImpactTiming{SceneID: scene.ID, TokenID: m.Path.From.ID, FloorID: m.Path.From.FloorID, Progress: max(0, min(1, (*event.fraction-b.movementStart)/(m.Fraction-b.movementStart)))}
			}
		}
		s.publishEffectiveImpacts(b.ss, event.changes, event.id, event.actor, event.target, entry, &batchImpactProjection{timing: timing, displays: event.displays, attack: event.attack})
		for cid := range event.changes {
			last[cid] = event.id
		}
	}
	return last
}

type batchImpactProjection struct {
	timing   *maneuverImpactTiming
	displays map[string]CharacterDisplay
	attack   *batchAttack
}

type effectiveImpactTarget struct {
	TargetID string         `json:"targetId"`
	ActorID  string         `json:"actorId,omitempty"`
	Changes  []actionImpact `json:"changes"`
}

func (s *Server) publishEffectiveImpacts(ss *Session, changed map[string][]actionImpact, executionID, actorID, selectedTarget string, action *actionJournalEntry, projections ...*batchImpactProjection) {
	var projection *batchImpactProjection
	var attack *batchAttack
	if len(projections) > 0 {
		projection = projections[0]
		if projection != nil {
			attack = projection.attack
		}
	}
	if len(changed) == 0 && attack == nil {
		return
	}
	ids := defs.SortedIDs(changed)
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID == "" || p.region == nil || action != nil && action.GMOnly && peerUsesPlayerProjection(p) {
			continue
		}
		showAttack := attack != nil && attack.peers[p]
		if len(changed) == 0 && !showAttack {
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
				if attack == nil && actorID != "" && a.seesCharacter(actorID, false) {
					source = actorID
				}
			}
		}
		var targets []effectiveImpactTarget
		for _, cid := range ids {
			changes := changed[cid]
			if (len(changes) == 0 && projection == nil) || !a.seesCharacter(cid, false) {
				continue
			}
			visible := false
			for _, id := range ss.sceneTokensForCharacter(cid, p.sceneID, make([]string, 0, 1)) {
				if tok := a.scene.tokenAt(id, a.at); tok.ID != "" && tokenLoadedForPeer(ss, p, a.scene, tok) {
					visible = true
					break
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
		if len(targets) > 0 || showAttack {
			message := map[string]any{"type": "actionImpactBatch", "executionId": executionID, "sceneId": p.sceneID, "targets": targets, "hasRoll": hasRoll, "hasMessage": hasMessage}
			if showAttack {
				if attack.projectile != nil {
					message["projectile"] = attack.projectile
				} else {
					message["failedAttack"] = attack.failure
				}
			}
			if projection != nil && projection.timing != nil {
				timing := projection.timing
				t := a.scene.Tokens[timing.TokenID]
				if timing.SceneID == p.sceneID && t.ID != "" && t.FloorID == timing.FloorID && tokenLoadedForPeer(ss, p, a.scene, t) && a.seesTargetToken(t) {
					message["movement"] = timing
				}
			}
			s.send(p, message)
			if projection != nil {
				for _, t := range targets {
					if display, ok := projection.displays[t.TargetID]; ok {
						s.send(p, map[string]any{"type": "characterDisplayChanged", "sceneId": p.sceneID, "characterId": t.TargetID, "display": display, "executionId": executionID, "visualOnly": true})
					}
				}
			}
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
