package server

import (
	"container/heap"
	"math"
	"reflect"
	"slices"
	"time"

	raster "planar/internal/raster"
)

const (
	npcPlanHorizon = 12 * time.Second
	npcPlanRefresh = 9 * time.Second
	npcCombatPause = "Автономное движение приостановлено на время боя"
)

type npcWireStep struct {
	From  sightPose `json:"from"`
	To    sightPose `json:"to"`
	Start int64     `json:"start"`
	End   int64     `json:"end"`
}

type npcWirePlan struct {
	Version      uint64            `json:"version"`
	BaseVersion  uint64            `json:"baseVersion,omitempty"`
	ClearDisplay bool              `json:"clearDisplay,omitempty"`
	FinalPose    *sightPose        `json:"finalPose,omitempty"`
	Token        *Token            `json:"token,omitempty"`
	Display      *CharacterDisplay `json:"display,omitempty"`
	Asset        *raster.Asset     `json:"asset,omitempty"`
	Active       *npcWireStep      `json:"active,omitempty"`
	Next         *npcWireStep      `json:"next,omitempty"`
	Stop         string            `json:"stop,omitempty"`
}

type npcPlanPatch struct {
	ServerTime int64                  `json:"serverTime"`
	Floor      string                 `json:"floorId"`
	Reset      bool                   `json:"reset,omitempty"`
	Plans      map[string]npcWirePlan `json:"plans"`
}

type npcSentPlan struct {
	version uint64
	asset   string
	until   int64
	token   *Token
	artwork *raster.Asset
	display *CharacterDisplay
}

// Only the ordered plan stream can supply this baseline. The scene's token
// set is independent: a prefetched route can enter view before its token.
func (sent npcSentPlan) sameToken(t Token) bool {
	if sent.token == nil || sent.version == 0 || sent.token.Appearance != t.Appearance {
		return false
	}
	t.X, t.Y, t.LookAngle = sent.token.X, sent.token.Y, sent.token.LookAngle
	return tokensEqual(*sent.token, t)
}

func (s *Server) changeNPCPlan(r *npcRoute) {
	r.scene.npcVersion++
	r.version = r.scene.npcVersion
	s.markNPCAdmin(r.scene, r.tokenID)
	s.markNPCPlan(r)
}

func (s *Server) markNPCPlan(r *npcRoute) {
	if s.npcPlansDirty == nil {
		s.npcPlansDirty = map[*Scene]map[string]*npcRoute{}
	}
	if s.npcPlansDirty[r.scene] == nil {
		s.npcPlansDirty[r.scene] = map[string]*npcRoute{}
	}
	s.npcPlansDirty[r.scene][r.tokenID] = r
	s.wakeNPCScheduler()
}

func (s *Server) markNPCSight(ss *Session, scene *Scene) {
	if len(scene.npcRoutes) == 0 {
		return
	}
	if s.npcSightDirty == nil {
		s.npcSightDirty = map[*Scene]*Session{}
	}
	s.npcSightDirty[scene] = ss
	s.wakeNPCScheduler()
}

func (s *Server) flushNPCProjections(now time.Time) {
	for scene, ss := range s.npcSightDirty {
		if ss.Scenes[scene.ID] == scene {
			for _, r := range scene.npcRoutes {
				if r.index >= 0 && now.Before(r.deadline()) {
					s.scheduleNPCProjection(r, now)
				}
			}
		}
	}
	clear(s.npcSightDirty)
	if len(s.npcPlansDirty) == 0 && len(s.npcAdminDirty) == 0 {
		return
	}
	registries := map[*Session]EffectiveRegistry{}
	views := map[*Scene]map[string]any{}
	for p := range s.peers {
		ss := s.sessions[p.session]
		if ss == nil {
			continue
		}
		scene := ss.Scenes[p.sceneID]
		changed := s.npcPlansDirty[scene]
		if scene == nil || !sceneVisible(scene, p.member) {
			continue
		}
		var admin map[string]any
		if dirty := s.npcAdminDirty[scene]; len(dirty) != 0 && memberIsGM(p.member) && !peerUsesPlayerProjection(p) {
			if views[scene] == nil {
				views[scene] = scene.npcAdminView(ss, dirty)
			}
			admin = views[scene]
		}
		var patch *npcPlanPatch
		if len(changed) != 0 {
			registry, ok := registries[ss]
			if !ok {
				registry = s.npcRegistry(ss)
				registries[ss] = registry
			}
			patch = projectNPCPlans(ss, scene, p, registry, p.region, p.floorID, changed, now, false)
		}
		if admin != nil && (patch == nil || !p.npcPlanDelta) {
			p.delivery++
			s.sendNPCPacket(p, scene, map[string]any{"type": "npcAdmin", "sceneId": scene.ID, "revision": scene.Revision, "delivery": p.delivery, "npcAdmin": admin})
			admin = nil
		}
		if patch != nil {
			scene.npcWork.PlanMessages++
			scene.npcWork.PlanEntries += uint64(len(patch.Plans))
			p.delivery++
			packet := map[string]any{"type": "npcPlans", "sceneId": scene.ID, "revision": scene.Revision, "delivery": p.delivery, "npcPlans": patch}
			if admin != nil {
				packet["npcAdmin"] = admin
			}
			s.sendNPCPacket(p, scene, packet)
		}
	}
	clear(s.npcPlansDirty)
	clear(s.npcAdminDirty)
}

func wireNPCStep(step npcRouteStep, from, until time.Time) *npcWireStep {
	start, end := maxTime(step.start, from), minTime(step.end, until)
	if end.Before(start) {
		return nil
	}
	return &npcWireStep{observedPose(step.pose(start)), observedPose(step.pose(end)), start.UnixMilli(), end.UnixMilli()}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func projectNPCPlans(ss *Session, scene *Scene, p *peer, registry EffectiveRegistry, region *SceneRegion, floor string, changes map[string]*npcRoute, now time.Time, reset bool) *npcPlanPatch {
	if p == nil || !reset && region == nil {
		return nil
	}
	prior := p.npcPlans
	if reset {
		p.npcPlans = nil
		changes = scene.npcRoutes
	}
	if region == nil || len(changes) == 0 {
		return nil
	}
	floors := visibleFloorSet(scene, floor)
	patch := &npcPlanPatch{now.UnixMilli(), floor, reset, map[string]npcWirePlan{}}
	player := peerUsesPlayerProjection(p)
	presented := map[string]Token{}
	for id, change := range changes {
		token := scene.tokenAt(id, now)
		r := scene.npcRoutes[id]
		plan := npcWirePlan{Version: change.version}
		if _, ok := floors[token.FloorID]; ok && tokenVisibleToPeer(p, token) && (!player || token.Opacity > 0) {
			if r != nil && r.index >= 0 && ss.CombatSceneID != scene.ID {
				horizon := now.Add(npcPlanHorizon)
				// Keep the preceding few seconds for correction after late delivery.
				active := wireNPCStep(r.step, now.Add(-npcPlanHorizon), horizon)
				var next *npcWireStep
				if r.nextStep != nil {
					next = wireNPCStep(*r.nextStep, now, horizon)
				}
				if npcWireIntersects(active, *region, token.Size/2) || npcWireIntersects(next, *region, token.Size/2) {
					plan.Active, plan.Next = active, next
				}
			}
			if r != nil && !player && r.reason != "" && tokenIntersectsRegion(token, *region) {
				plan.Stop = r.reason
			}
			if plan.Active != nil || plan.Stop != "" || !reset && prior[id].version != 0 && tokenIntersectsRegion(token, *region) && tokenInVision(p, scene, p.visionSent, token) {
				t := presentToken(ss, registry, token)
				t.OwnerIDs = nil
				plan.Token = &t
				if plan.Active != nil {
					presented[id] = t
					if asset, ok := ss.Assets[t.Asset]; ok {
						portable := raster.PublicAsset(asset)
						plan.Asset = &portable
					}
				} else {
					if old := prior[id]; p.npcPlanDelta && !reset && old.sameToken(t) {
						final := observedPose(t)
						plan.BaseVersion, plan.FinalPose, plan.Token = old.version, &final, nil
					}
					if plan.Stop != "" {
						if p.npcPlans == nil {
							p.npcPlans = map[string]npcSentPlan{}
						}
						p.npcPlans[id] = npcSentPlan{version: r.version}
					}
				}
			}
		}
		if plan.Active == nil && plan.Stop == "" {
			if reset || prior[id].version == 0 {
				continue
			}
			delete(p.npcPlans, id)
		}
		patch.Plans[id] = plan
	}
	if len(patch.Plans) == 0 {
		return nil
	}
	if len(presented) == 0 {
		return patch
	}
	if p.npcPlans == nil {
		p.npcPlans = make(map[string]npcSentPlan, len(presented))
	}
	displays := characterDisplaysForViewer(ss, registry, presented, p.member, p.playerPreview)
	for id, token := range presented {
		plan := patch.Plans[id]
		if display, ok := displays[token.CharacterInstanceID]; ok {
			plan.Display = &display
		}
		sent := npcSentPlan{version: plan.Version, asset: token.Asset, until: plan.Active.End}
		if plan.Next != nil {
			sent.until = plan.Next.End
		}
		if p.npcPlanDelta {
			sent.token, sent.artwork, sent.display = plan.Token, plan.Asset, plan.Display
			if old := prior[id]; !reset && old.sameToken(token) && reflect.DeepEqual(old.artwork, plan.Asset) {
				plan.BaseVersion = old.version
				plan.Token, plan.Asset = nil, nil
				if reflect.DeepEqual(old.display, plan.Display) {
					plan.Display = nil
				} else if plan.Display == nil {
					plan.ClearDisplay = true
				}
			}
		}
		p.npcPlans[id] = sent
		patch.Plans[id] = plan
	}
	return patch
}

func npcWireIntersects(step *npcWireStep, region SceneRegion, radius float64) bool {
	if step == nil {
		return false
	}
	_, intersects := npcRegionInterval(auraPath{From: Token{X: step.From.X, Y: step.From.Y, Size: 2 * radius}, To: Token{X: step.To.X, Y: step.To.Y}}, region)
	return intersects
}

// Forecast one further leg under the current rules. Gameplay boundaries
// that can change the continuation need to resolve before queuing it.
func (s *Server) refreshNPCNextStep(r *npcRoute, now time.Time) {
	r.nextStep = nil
	step := r.step
	if r.index < 0 || step.clock || len(step.hits)+len(step.contacts) > 0 || step.end.Sub(now) > npcPlanHorizon {
		return
	}
	from, at := step.path.To, step.end
	order := r.scene.NPCOrders[r.tokenID]
	for _, point := range r.path {
		if point != auraPoint(from) {
			if step.phase == "move" && auraPoint(from) != r.path[0] {
				return // A static crossing splits this leg.
			}
			if next, err := s.npcTravelStep(r, from, point, at); err == nil {
				next = r.withEffectDeadline(next)
				r.nextStep = &next
			}
			return
		}
	}
	if step.phase == "move" && order.Goal.Heading != nil && !order.Turned {
		target := from
		target.LookAngle = *order.Goal.Heading
		next := r.withEffectDeadline(npcRouteStep{path: auraPath{from, target}, start: at, end: at.Add(time.Duration(order.Goal.TurnMS) * time.Millisecond), phase: "turn"})
		r.nextStep = &next
	} else if step.phase != "wait" && order.Goal.WaitMS > 0 {
		next := r.withEffectDeadline(npcRouteStep{path: auraPath{from, from}, start: at, end: at.Add(time.Duration(order.Goal.WaitMS) * time.Millisecond), phase: "wait"})
		r.nextStep = &next
	} else if order.Next != nil {
		goal := *order.Next
		var next npcRouteStep
		switch {
		case len(r.nextPath) > 0:
			preview := *r
			preview.destination = goal
			var err error
			next, err = s.npcTravelStep(&preview, from, r.nextPath[0], at)
			if err != nil {
				return
			}
		case goal.Point == auraPoint(from) && goal.Heading != nil:
			to := from
			to.LookAngle = *goal.Heading
			next = npcRouteStep{path: auraPath{from, to}, start: at, end: at.Add(time.Duration(goal.TurnMS) * time.Millisecond), phase: "turn"}
		case goal.Point == auraPoint(from) && goal.WaitMS > 0:
			next = npcRouteStep{path: auraPath{from, from}, start: at, end: at.Add(time.Duration(goal.WaitMS) * time.Millisecond), phase: "wait"}
		default:
			return
		}
		next = r.withEffectDeadline(next)
		r.nextStep = &next
	}
}

func npcRegionInterval(path auraPath, region SceneRegion) (sightInterval, bool) {
	lo, hi := 0., 1.
	radius := path.From.Size / 2
	for _, a := range [2][4]float64{
		{path.From.X, path.To.X, region.Left - radius, region.Right + radius},
		{path.From.Y, path.To.Y, region.Top - radius, region.Bottom + radius},
	} {
		d := a[1] - a[0]
		if d == 0 {
			if a[0] < a[2] || a[0] > a[3] {
				return sightInterval{}, false
			}
			continue
		}
		x, y := (a[2]-a[0])/d, (a[3]-a[0])/d
		lo, hi = max(lo, min(x, y)), min(hi, max(x, y))
	}
	return sightInterval{lo, hi}, hi >= lo
}

func (s *Server) scheduleNPCProjection(r *npcRoute, now time.Time) {
	r.scene.npcWork.SightSchedules++
	step := r.step
	previous := r.replicateAt
	r.observeAt = time.Time{}
	if !now.Before(step.end) {
		return // The gameplay endpoint owns the last observation.
	}
	start := maxTime(step.start, now)
	duration := step.end.Sub(start)
	path := auraPath{r.scene.tokenAt(r.tokenID, start), r.scene.tokenAt(r.tokenID, step.end)}
	interested := false
	add := func(span sightInterval) {
		for _, f := range [2]float64{span.Start, span.End} {
			if f <= 0 || f >= 1 {
				continue
			}
			// Sample just inside the new visibility state, after the exact
			// boundary. The sight pass still records its exact last point.
			at := start.Add(time.Duration(math.Ceil(float64(duration)*f)) + time.Microsecond)
			if at.Before(step.end) && (r.observeAt.IsZero() || at.Before(r.observeAt)) {
				r.observeAt = at
			}
		}
	}
	for p := range s.peers {
		if p.session != r.ss.ID || p.sceneID != r.scene.ID || p.region == nil || !sceneVisible(r.scene, p.member) ||
			!tokenVisibleToPeer(p, path.From) {
			continue
		}
		if _, ok := visibleFloorSet(r.scene, p.floorID)[r.floor]; !ok {
			continue
		}
		span, overlaps := npcRegionInterval(path, *p.region)
		if !overlaps {
			continue
		}
		interested = true
		v := p.visionSent
		if !restrictedVision(v) || visionOwnToken(p, path.From) || v != nil && v.floorID == r.floor && slices.Contains(v.ids, r.tokenID) {
			add(span)
			continue
		}
		for i, id := range v.ids {
			eye := v.eyes[i]
			observer := r.scene.tokenAt(id, start)
			if id == r.tokenID || observer.FloorID != r.floor || eye.key.scale <= 0 {
				continue
			}
			to := r.scene.tokenAt(id, step.end)
			pass := sightPass{ss: r.ss, scene: r.scene, observer: auraPath{observer, to}, eye: eye}
			if observer.X == to.X && observer.Y == to.Y && !nearSightPath(path, observer, pass.maxRadius()) {
				continue
			}
			for _, visible := range pass.intervals(path, p.region) {
				add(visible)
			}
		}
	}
	r.replicateAt = time.Time{}
	if interested && !previous.IsZero() && previous.Before(step.end) {
		r.replicateAt = previous
	} else if interested && step.end.Sub(now) > npcPlanHorizon {
		r.replicateAt = now.Add(npcPlanRefresh)
	}
	heap.Fix(&s.npcEvents, r.index)
	s.wakeNPCScheduler()
}

func npcPrefetchedAsset(p *peer, scene *Scene, assetID string) bool {
	if p.region == nil || !sceneVisible(scene, p.member) {
		return false
	}
	now := time.Now().UnixMilli()
	for id, sent := range p.npcPlans {
		if r := scene.npcRoutes[id]; sent.asset == assetID && sent.until >= now && r != nil && r.index >= 0 && r.version == sent.version && tokenVisibleToPeer(p, scene.Tokens[id]) {
			return true
		}
	}
	return false
}
