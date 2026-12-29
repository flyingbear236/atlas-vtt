package server

import (
	"container/heap"
	"container/list"
	"fmt"
	"math"
	"slices"
	"time"

	geom "planar/internal/geometry"
)

const maxNPCRoutesPerScene = 512
const maxNPCEventsPerWake = 256

// The save contains intentions and committed token poses. Monotonic times,
// caches and pending contact events are process-local.
type npcDestination struct {
	Point   geom.ScenePoint `json:"point"`
	Speed   float64         `json:"speed"` // world units per second at a neutral multiplier
	WaitMS  int64           `json:"waitMs,omitempty"`
	Heading *float64        `json:"heading,omitempty"`
	TurnMS  int64           `json:"turnMs,omitempty"`
}
type npcOrder struct {
	Activity string          `json:"activity,omitempty"`
	Zone     string          `json:"zone,omitempty"`
	Goal     npcDestination  `json:"goal"`
	Next     *npcDestination `json:"next,omitempty"`
	Turned   bool            `json:"turned,omitempty"`
	Anchor   npcRouteAnchor  `json:"anchor"`
}

// A confirmed hand move can be saved before the deferred route cancellation.
// Recovery discards any order that no longer owns the saved token pose.
type npcRouteAnchor struct {
	Floor      string    `json:"floorId"`
	Character  string    `json:"characterId"`
	Transition uint64    `json:"transitionRevision,omitempty"`
	Pose       sightPose `json:"pose"`
}

func npcAnchor(t Token) npcRouteAnchor {
	return npcRouteAnchor{t.FloorID, t.CharacterInstanceID, t.TransitionRevision, observedPose(t)}
}

type npcRouteStep struct {
	path       auraPath
	start, end time.Time
	phaseEnd   time.Time
	phase      string
	clock      bool
	hits       []crossingHit
	contacts   []auraEvent
	speed      float64
	local      []EffectGrant
	passage    passageRules
}

func (step npcRouteStep) pose(at time.Time) Token {
	if !at.Before(step.end) {
		return step.path.To
	}
	if !at.After(step.start) {
		return step.path.From
	}
	return step.path.at(float64(at.Sub(step.start)) / float64(step.end.Sub(step.start)))
}

type npcRoute struct {
	rebuild     *list.Element // one cancellable entry in the campaign path queue
	decision    bool
	threat      *npcShot
	retryLevel  uint8
	ss          *Session
	scene       *Scene
	tokenID     string
	version     uint64
	manualBase  uint64
	geometry    npcGeometryKey
	floor       string
	destination npcDestination
	committed   npcRouteAnchor
	path        []geom.ScenePoint
	nextPath    []geom.ScenePoint
	step        npcRouteStep
	observeAt   time.Time
	replicateAt time.Time
	nextStep    *npcRouteStep
	reason      string
	index       int
}

func (r *npcRoute) deadline() time.Time {
	at := r.step.end
	for _, candidate := range [2]time.Time{r.observeAt, r.replicateAt} {
		if !candidate.IsZero() && candidate.Before(at) {
			at = candidate
		}
	}
	return at
}

type npcEventHeap []*npcRoute

func (h npcEventHeap) Len() int { return len(h) }
func (h npcEventHeap) Less(i, j int) bool {
	return npcEventBefore(h[i], h[j])
}
func npcEventBefore(a, b *npcRoute) bool {
	if x, y := a.deadline(), b.deadline(); !x.Equal(y) {
		return x.Before(y)
	}
	if a.ss.ID != b.ss.ID {
		return a.ss.ID < b.ss.ID
	}
	if a.scene.ID != b.scene.ID {
		return a.scene.ID < b.scene.ID
	}
	return a.tokenID < b.tokenID
}
func (h npcEventHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *npcEventHeap) Push(x any)   { r := x.(*npcRoute); r.index = len(*h); *h = append(*h, r) }
func (h *npcEventHeap) Pop() any {
	items := *h
	i := len(items) - 1
	r := items[i]
	items[i] = nil
	*h = items[:i]
	r.index = -1
	return r
}

func (h npcEventHeap) first() *npcRoute {
	if len(h) == 0 {
		return nil
	}
	return h[0]
}

func (s *Server) nextNPCWork(includeDecisions bool) *npcRoute {
	r := s.npcEvents.first()
	if includeDecisions {
		if d := s.npcDecisions.first(); d != nil && (r == nil || npcEventBefore(d, r)) {
			return d
		}
	}
	return r
}

func (s *Server) nextNPCEvent() (time.Time, bool) {
	event, decision := s.npcEvents.first(), s.npcDecisions.first()
	if decision != nil {
		at := decision.deadline()
		if s.actor != nil {
			at = maxTime(at, s.actor.decisionAfter)
		}
		if event == nil || at.Before(event.deadline()) {
			return at, true
		}
	}
	if event == nil {
		return time.Time{}, false
	}
	return event.deadline(), true
}
func (s *Server) wakeNPCScheduler() {
	select {
	case s.npcWake <- struct{}{}:
	default:
	}
}
func (s *Server) unscheduleNPC(r *npcRoute) {
	if r.rebuild != nil {
		s.actor.paths.Remove(r.rebuild)
		r.rebuild = nil
	}
	if r.index >= 0 {
		if r.decision {
			heap.Remove(&s.npcDecisions, r.index)
		} else {
			heap.Remove(&s.npcEvents, r.index)
		}
		s.wakeNPCScheduler()
	}
}

// tokenAt is side-effect-free, including for hypothetical times during the
// current segment. A caller asking beyond that segment gets its endpoint.
func (scene *Scene) tokenAt(id string, at time.Time) Token {
	t := scene.Tokens[id]
	if r := scene.npcRoutes[id]; !at.IsZero() && t.ID != "" && r != nil && r.index >= 0 && npcAnchor(t) == r.committed {
		pose := r.step.pose(at)
		t.X, t.Y, t.LookAngle = pose.X, pose.Y, pose.LookAngle
	}
	return t
}

func npcSweep(step npcRouteStep, padding float64) SceneRegion {
	a, b := step.path.From, step.path.To
	return SceneRegion{Left: min(a.X, b.X) - padding, Top: min(a.Y, b.Y) - padding, Right: max(a.X, b.X) + padding, Bottom: max(a.Y, b.Y) + padding}
}

func regionOverlaps(a, b SceneRegion) bool {
	return a.Left <= b.Right && a.Right >= b.Left && a.Top <= b.Bottom && a.Bottom >= b.Top
}

// Augment the ordinary token index with the finite set of active sweeps.
// This covers plans leaving their saved buckets without rebuilding the
// index as time advances. Only overlapping sweeps need a pose evaluation.
func (rt *sceneRuntime) queryAt(region SceneRegion, at time.Time) []Token {
	out := rt.query(region)
	if len(rt.scene.npcRoutes) == 0 || at.IsZero() {
		return out
	}
	present := map[string]bool{}
	kept := out[:0]
	for _, t := range out {
		t = rt.scene.tokenAt(t.ID, at)
		if tokenIntersectsRegion(t, region) {
			kept = append(kept, t)
			present[t.ID] = true
		}
	}
	for id, r := range rt.scene.npcRoutes {
		if r.index < 0 || present[id] || !regionOverlaps(npcSweep(r.step, rt.scene.Tokens[id].Size/2), region) {
			continue
		}
		t := rt.scene.tokenAt(id, at)
		if t.ID != "" && tokenIntersectsRegion(t, region) {
			kept = append(kept, t)
		}
	}
	return kept
}

func validNPCDestination(goal npcDestination) bool {
	return geom.ValidNumber(goal.Point.X) && geom.ValidNumber(goal.Point.Y) && goal.Speed >= .001 && goal.Speed <= 10000 &&
		goal.WaitMS >= 0 && goal.WaitMS <= 86400000 && goal.TurnMS >= 0 && goal.TurnMS <= 60000 &&
		(goal.Heading == nil && goal.TurnMS == 0 || validLookAngle(goal.Heading))
}

func copyNPCDestination(g npcDestination) npcDestination {
	if g.Heading != nil {
		heading := *g.Heading
		g.Heading = &heading
	}
	return g
}

func newNPCOrder(t Token, goal npcDestination, next *npcDestination) npcOrder {
	order := npcOrder{Goal: copyNPCDestination(goal), Anchor: npcAnchor(t)}
	if next != nil {
		n := copyNPCDestination(*next)
		order.Next = &n
	}
	return order
}

// assignNPC is the internal, lock-held entry point. Nil next removes the
// previous queued plan. queueNPC can replace just the offline next plan.
func (s *Server) assignNPC(ss *Session, scene *Scene, id string, goal npcDestination, next *npcDestination, now time.Time) error {
	if !validNPCDestination(goal) || next != nil && !validNPCDestination(*next) {
		return fmt.Errorf("некорректная цель или скорость NPC")
	}
	if err := s.settleNPCEvents(now); err != nil {
		return err
	}
	t := scene.Tokens[id]
	if scene.ID == ss.CombatSceneID || t.ID == "" || t.CharacterInstanceID == "" || !ss.auraNPC(t) {
		return fmt.Errorf("автономное движение недоступно")
	}
	if scene.npcRoutes[id] == nil && len(scene.NPCOrders) >= maxNPCRoutesPerScene {
		return fmt.Errorf("достигнут лимит маршрутов NPC")
	}
	if r := scene.npcRoutes[id]; r != nil {
		s.checkpointNPC(r, now, true)
		t = scene.Tokens[id]
	}
	if scene.NPCOrders == nil {
		scene.NPCOrders = map[string]npcOrder{}
	}
	scene.NPCOrders[id] = newNPCOrder(t, goal, next)
	scene.bumpNPCRevision()
	s.installNPCOrder(ss, scene, id, now)
	return nil
}

func (s *Server) installNPCOrder(ss *Session, scene *Scene, id string, at time.Time) {
	s.startNPCOrder(ss, scene, id, at, nil)
}

func (s *Server) startNPCOrder(ss *Session, scene *Scene, id string, at time.Time, path []geom.ScenePoint) {
	s.cancelNPCDecision(scene, id)
	if old := scene.npcRoutes[id]; old != nil {
		s.unscheduleNPC(old)
	}
	if scene.npcRoutes == nil {
		scene.npcRoutes = map[string]*npcRoute{}
	}
	delete(scene.motions, id)
	r := &npcRoute{ss: ss, scene: scene, tokenID: id, index: -1, manualBase: scene.Revision}
	scene.npcRoutes[id] = r
	if ss.sim != nil && !scene.npcActor(id).Enabled {
		delete(ss.sim.npcRefs, scene.Tokens[id].CharacterInstanceID)
	}
	s.dirty = true
	s.markTokenPose(ss, scene, id)
	if path != nil {
		t, order := scene.Tokens[id], scene.NPCOrders[id]
		r.floor, r.geometry, r.destination, r.path = t.FloorID, npcGeometry(ss, scene, t.FloorID), order.Goal, path
		if order.Next != nil {
			r.nextPath = []geom.ScenePoint{order.Next.Point}
		}
	}
	if path == nil {
		s.requestNPCPath(r, at)
	} else {
		s.planNPC(r, at, false)
	}
}

func (s *Server) queueNPC(scene *Scene, id string, goal npcDestination) error {
	r := scene.npcRoutes[id]
	if r == nil || !validNPCDestination(goal) {
		return fmt.Errorf("невозможно подготовить следующий маршрут NPC")
	}
	order := scene.NPCOrders[id]
	goal = copyNPCDestination(goal)
	order.Next = &goal
	scene.NPCOrders[id] = order
	t := scene.Tokens[id]
	passage := r.ss.movementPassages(t.CharacterInstanceID, "move")
	r.nextPath, _ = scene.searchNPCPath(r.ss, r.floor, order.Goal.Point, goal.Point, scene.npcBoundary(t), nil, passage)
	if r.step.phase != "move" {
		r.step.passage = passage
	}
	s.refreshNPCNextStep(r, r.step.start)
	s.changeNPCPlan(r)
	s.dirty = true
	s.markTokenPose(r.ss, scene, id)
	return nil
}

func (s *Server) closeNPC(r *npcRoute) {
	s.unscheduleNPC(r)
	if r.ss.sim != nil && !r.scene.npcActor(r.tokenID).Enabled {
		delete(r.ss.sim.npcRefs, r.scene.Tokens[r.tokenID].CharacterInstanceID)
	}
	delete(r.scene.npcRoutes, r.tokenID)
	delete(r.scene.NPCOrders, r.tokenID)
	s.changeNPCPlan(r)
	s.dirty = true
	s.markTokenPose(r.ss, r.scene, r.tokenID)
}

// Call under the server lock after settling deadlines through now.
func (s *Server) takeNPCControl(scene *Scene, id string, now time.Time) Token {
	if r := scene.npcRoutes[id]; r != nil {
		s.checkpointNPC(r, now, true)
		s.closeNPC(r)
	}
	s.cancelNPCDecision(scene, id)
	if scene.stageNPCManual(id, now, false) != nil {
		s.dirty = true
		s.posesOverflow = true
		s.markNPCAdmin(scene, id)
	}
	return scene.Tokens[id]
}

// Bulk geometry changes must invalidate old motion immediately. Until its
// replacement is ready a route stays at its last checkpoint, so input need
// not wait for hundreds of independent searches or replay missed contacts.
func (s *Server) requestNPCPath(r *npcRoute, at time.Time) {
	if s.actor == nil || r.scene.npcPause(r.ss) != "" {
		s.planNPC(r, at, true)
		return
	}
	if r.rebuild != nil {
		return
	}
	s.unscheduleNPC(r)
	r.step = npcRouteStep{}
	r.path, r.nextPath, r.nextStep = nil, nil, nil
	r.rebuild = s.actor.paths.PushBack(r)
	s.changeNPCPlan(r)
}

func (a *campaignActor) rebuildPaths() {
	s := a.local
	start := time.Now()
	for n := 0; n < 4 && a.paths.Len() != 0; n++ {
		now := time.Now()
		if n > 0 && now.Sub(start) >= 4*time.Millisecond {
			return
		}
		if len(s.npcEvents) > 0 && !s.npcEvents[0].deadline().After(now) {
			return
		}
		r := a.paths.Front().Value.(*npcRoute)
		s.unscheduleNPC(r)
		sc := r.scene
		if s.sessions[a.id] != r.ss || r.ss.Scenes[sc.ID] != sc || sc.npcRoutes[r.tokenID] != r {
			continue
		}
		order, ok := sc.NPCOrders[r.tokenID]
		if !ok || order.Anchor != npcAnchor(sc.Tokens[r.tokenID]) {
			s.closeNPC(r)
			continue
		}
		s.planNPC(r, now, true)
	}
}

// Stop reasons are retained with the intention for geometry failures. Only
// a geometry edit or a new explicit order retries a failed graph search.
func (s *Server) planNPC(r *npcRoute, at time.Time, repath bool) {
	scene, ss := r.scene, r.ss
	order := scene.NPCOrders[r.tokenID]
	t := scene.Tokens[r.tokenID]
	oldStep, oldNext, oldReason := r.step, r.nextStep, r.reason
	oldPathLength, active, refresh := len(r.path), r.index >= 0, r.replicateAt
	s.unscheduleNPC(r)
	r.observeAt, r.replicateAt, r.nextStep = time.Time{}, time.Time{}, nil
	r.reason = ""
	defer func() {
		if scene.npcRoutes[r.tokenID] != r {
			return
		}
		if repath || oldReason != r.reason || oldPathLength != len(r.path) || oldStep.phase != r.step.phase || r.version == 0 {
			s.markNPCAdmin(scene, r.tokenID)
		}
		if active && r.index >= 0 && oldReason == r.reason && oldStep.phase == r.step.phase && sameNPCContinuation(oldStep, r.step, at) &&
			(oldNext == nil && r.nextStep == nil || oldNext != nil && r.nextStep != nil && oldNext.start.UnixMilli() == r.nextStep.start.UnixMilli() && sameNPCContinuation(*oldNext, *r.nextStep, r.nextStep.start)) {
			return
		}
		scene.npcVersion++
		r.version = scene.npcVersion
		s.markNPCPlan(r)
	}()
	if t.ID == "" || !ss.auraNPC(t) || ss.tokenStateBlockError(t) != nil || ss.npcMovementLinked(scene, t) {
		s.closeNPC(r)
		return
	}
	if reason := scene.npcPause(ss); reason != "" {
		r.step = npcRouteStep{}
		r.path, r.nextPath = nil, nil
		r.floor, r.reason = t.FloorID, reason
		return
	}
	key := npcGeometry(ss, scene, t.FloorID)
	// A later waypoint or a queued leg may rely on a grant even if the
	// current leg is clear. Rebuild both paths when that grant changes.
	if !repath && len(oldStep.passage) != 0 && !slices.Equal(oldStep.passage, ss.movementPassages(t.CharacterInstanceID, "move")) {
		repath = true
	}
	if repath || r.geometry != key || r.floor != t.FloorID {
		r.floor, r.geometry = t.FloorID, key
		r.destination = order.Goal
		r.nextPath = nil
		var err error
		boundary := scene.npcBoundary(t)
		limits := ss.movementLimits(t, "move")
		var danger npcDanger
		autonomous := order.Activity == "visit" || order.Activity == "wander"
		if autonomous {
			danger = scene.npcDanger(t, at)
			if danger.contains(order.Goal.Point) {
				s.retryNPC(r, at, npcUnsafeRoute)
				return
			}
		}
		if order.Activity == "flee" {
			// A new wall can cut a paused dash short. Do not search for a
			// detour to an arbitrary escape point after a bulk map edit.
			from, goal := auraPoint(t), order.Goal.Point
			r.path = nil
			if from != goal && scene.npcDanger(t, at).allows(from, goal) &&
				(boundary == nil || npcContains(*boundary, from) && npcContains(*boundary, goal) && scene.npcTerritory(t.ID).allows(from, goal)) &&
				scene.movementAllowed(t.FloorID, from, goal, limits) {
				r.path = []geom.ScenePoint{goal}
			} else if from != goal {
				order.Goal.Point = from
				r.destination = order.Goal
				scene.NPCOrders[t.ID] = order
				s.dirty = true
				s.markTokenPose(ss, scene, t.ID)
			}
		} else {
			var pref *npcPreference
			if autonomous {
				pref = &npcPreference{actor: t.ID}
			}
			r.path, err = scene.searchNPCPath(ss, t.FloorID, auraPoint(t), order.Goal.Point, boundary, pref, limits.passage)
			if err == nil && autonomous {
				var safe bool
				r.path, safe = scene.npcSafeTrajectory(ss, t, order.Goal.Speed, boundary, r.path, danger)
				if !safe {
					s.retryNPC(r, at, npcUnsafeRoute)
					return
				}
			}
		}
		if err != nil {
			r.reason = err.Error()
			if order.Activity != "" {
				s.retryNPC(r, at, r.reason)
			}
			return
		}
		if order.Next != nil {
			if order.Activity != "" {
				if danger.allows(order.Goal.Point, order.Next.Point) && scene.npcTerritory(t.ID).allows(order.Goal.Point, order.Next.Point) && (boundary == nil || npcContains(*boundary, order.Next.Point)) &&
					scene.movementAllowed(t.FloorID, order.Goal.Point, order.Next.Point, limits) {
					r.nextPath = []geom.ScenePoint{order.Next.Point}
				} else {
					order.Next = nil
					scene.NPCOrders[t.ID] = order
					s.dirty = true
					s.markTokenPose(ss, scene, t.ID)
				}
			} else {
				r.nextPath, _ = scene.searchNPCPath(ss, t.FloorID, order.Goal.Point, order.Next.Point, boundary, nil, limits.passage)
			}
		}
	}
	for len(r.path) > 0 && r.path[0] == auraPoint(t) {
		r.path = r.path[1:]
	}
	if len(r.path) > 0 {
		step, err := s.npcTravelStep(r, t, r.path[0], at)
		if err != nil {
			r.reason = err.Error()
			return
		}
		r.step = step
	} else if order.Goal.Heading != nil && !order.Turned {
		angle := *order.Goal.Heading
		next := t
		next.LookAngle = angle
		r.step = npcRouteStep{path: auraPath{t, next}, start: at, end: at.Add(time.Duration(order.Goal.TurnMS) * time.Millisecond), phase: "turn"}
	} else if order.Goal.WaitMS > 0 {
		r.step = npcRouteStep{path: auraPath{t, t}, start: at, end: at.Add(time.Duration(order.Goal.WaitMS) * time.Millisecond), phase: "wait"}
	} else if order.Next != nil {
		s.promoteNPC(r, at)
		return
	} else {
		s.closeNPC(r)
		s.scheduleNPCDecision(ss, scene, t.ID, at.Add(50*time.Millisecond), "")
		return
	}
	if r.step.phase != "move" && len(r.nextPath) != 0 {
		r.step.passage = ss.movementPassages(t.CharacterInstanceID, "move")
	}
	r.step = r.withEffectDeadline(r.step)
	r.committed = npcAnchor(t)
	heap.Push(&s.npcEvents, r)
	s.refreshNPCNextStep(r, at)
	if active && refresh.After(at) {
		r.replicateAt = refresh
	}
	s.scheduleNPCProjection(r, at)
	s.wakeNPCScheduler()
}

// A checkpoint can shorten the already elapsed prefix without changing the
// client's remaining interpolation. Compare at the wire's time resolution.
func sameNPCContinuation(a, b npcRouteStep, at time.Time) bool {
	return a.end.UnixMilli() == b.end.UnixMilli() && !at.Before(a.start) && !at.After(a.end) &&
		observedPose(a.path.To) == observedPose(b.path.To) && observedPose(a.pose(at)) == observedPose(b.path.From)
}

func (s *Server) promoteNPC(r *npcRoute, at time.Time) {
	order := r.scene.NPCOrders[r.tokenID]
	r.scene.NPCOrders[r.tokenID] = npcOrder{Goal: *order.Next, Anchor: order.Anchor, Activity: order.Activity, Zone: order.Zone}
	r.destination = *order.Next
	r.path, r.nextPath = r.nextPath, nil
	s.dirty = true
	s.markTokenPose(r.ss, r.scene, r.tokenID)
	if len(r.path) == 0 {
		s.requestNPCPath(r, at)
	} else {
		s.planNPC(r, at, false)
	}
}

// Save the elapsed part at an explicit command or shutdown boundary. Since
// the event heap was drained first, the prefix has no unpaid crossing.
func (s *Server) checkpointNPC(r *npcRoute, at time.Time, publish bool, boundary ...bool) {
	if r.index < 0 || !at.After(r.step.start) {
		return
	}
	scene := r.scene
	old := scene.Tokens[r.tokenID]
	next := scene.tokenAt(r.tokenID, at)
	next = r.checkpointBeforeWall(r.step, next)
	if r.step.phase == "wait" || r.step.phase == "turn" {
		s.markTokenPose(r.ss, scene, r.tokenID)
	}
	if r.step.phase == "wait" {
		order := scene.NPCOrders[r.tokenID]
		order.Goal.WaitMS = max(0, r.step.phaseEnd.Sub(at).Milliseconds())
		scene.NPCOrders[r.tokenID] = order
		s.dirty = true
	}
	if r.step.phase == "turn" {
		order := scene.NPCOrders[r.tokenID]
		order.Goal.TurnMS = max(0, r.step.phaseEnd.Sub(at).Milliseconds())
		scene.NPCOrders[r.tokenID] = order
		s.dirty = true
	}
	if tokensEqual(old, next) {
		return
	}
	sight := s.npcStepSight(r, old, next)
	s.storeNPCPose(scene, old, next)
	if r.ss.npcRecording != nil {
		r.ss.npcRecording.movement(r, at)
	}
	s.markTokenPose(r.ss, scene, r.tokenID)
	r.committed = npcAnchor(next)
	order := scene.NPCOrders[r.tokenID]
	order.Anchor = r.committed
	scene.NPCOrders[r.tokenID] = order
	sight.commitMemory(scene)
	s.commitFog(sight)
	if publish && (sight.hasReports() || len(boundary) != 0 && boundary[0]) {
		s.publishObservedAt(r.ss, s.npcRegistry(r.ss), scene.ID, "move", old, true, next, sight, at)
	}
}

func (m *maneuverSight) hasReports() bool {
	if m != nil {
		if len(m.memoryEvents) > 0 {
			return true
		}
		for _, report := range m.viewers {
			if len(report.Events) > 0 {
				return true
			}
		}
	}
	return false
}

func (s *Server) storeNPCPose(scene *Scene, old, next Token) {
	scene.Tokens[next.ID] = next
	scene.Revision++
	scene.applyTokenRuntimeChange(old, true, next, true)
	delete(scene.motions, next.ID)
	s.dirty = true
}

func (s *Server) npcRegistry(ss *Session) EffectiveRegistry {
	registry, _ := ss.movementRegistry()
	return registry
}

type npcPlanStepView struct {
	From, To       sightPose
	StartMS, EndMS int64
	Phase          string
}
type npcPlanView struct {
	Version, GeometryRevision uint64
	Floor, StopReason         string
	Active                    *npcPlanStepView
	Waypoints                 []geom.ScenePoint
	Next                      *npcDestination
	NextWaypoints             []geom.ScenePoint
}

// Compact value with no references to mutable plan slices. Stage 9 can send
// it through its normal authorized projection alongside server time.
func (scene *Scene) npcPlan(id string) (npcPlanView, bool) {
	r := scene.npcRoutes[id]
	if r == nil {
		return npcPlanView{}, false
	}
	v := npcPlanView{Version: r.version, GeometryRevision: scene.Floors[r.floor].GeometryRevision, Floor: r.floor, StopReason: r.reason,
		Waypoints: slices.Clone(r.path), NextWaypoints: slices.Clone(r.nextPath)}
	if r.index >= 0 {
		step := r.step
		v.Active = &npcPlanStepView{observedPose(step.path.From), observedPose(step.path.To), step.start.UnixMilli(), step.end.UnixMilli(), step.phase}
	}
	if next := scene.NPCOrders[id].Next; next != nil {
		n := copyNPCDestination(*next)
		v.Next = &n
	}
	return v, true
}

func npcStepDuration(distance, speed float64) time.Duration {
	ns := distance / speed * float64(time.Second)
	return time.Duration(math.Ceil(max(0, min(ns, float64(24*time.Hour)))))
}
