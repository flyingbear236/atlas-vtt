package server

import (
	"container/heap"
	"math/rand/v2"
	"slices"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

// Only settings and committed intentions survive a restart. Automatic places,
// decision deadlines and navigation graphs belong to this process.
type npcBehavior struct {
	SpeedScale float64             `json:"speedScale,omitempty"`
	Paused     bool                `json:"paused"`
	Editing    bool                `json:"editing"`
	Automatic  bool                `json:"automatic"`
	Actors     map[string]npcActor `json:"actors"`
	Zones      map[string]npcZone  `json:"zones"`
}
type npcActor struct {
	Character string      `json:"character"`
	Enabled   bool        `json:"enabled"`
	Manual    bool        `json:"manual"`
	ResumeAt  int64       `json:"resumeAt,omitempty"`
	Settings  npcSettings `json:"settings"`
}
type npcSettings struct {
	Speed     float64  `json:"speed"`
	WaitMin   int      `json:"waitMin"`
	WaitMax   int      `json:"waitMax"`
	StayMin   int      `json:"stayMin"`
	StayMax   int      `json:"stayMax"`
	Visit     int      `json:"visit"`
	Wander    int      `json:"wander"`
	Wait      int      `json:"wait"`
	Gaze      string   `json:"gaze"`
	Angle     float64  `json:"angle"`
	Resume    int      `json:"resume"`
	Group     string   `json:"group"`
	Territory string   `json:"territory"`
	Assigned  bool     `json:"assigned"`
	Places    []string `json:"places"`
}
type npcZone struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Floor    string      `json:"floorId"`
	Bounds   SceneRegion `json:"bounds"`
	Weight   int         `json:"weight"`
	StayMin  int         `json:"stayMin"`
	StayMax  int         `json:"stayMax"`
	Activity string      `json:"activity"`
	Groups   []string    `json:"groups"`
}
type npcPlaces struct {
	key    npcGeometryKey
	zones  []npcZone
	cursor int
}

func (scene *Scene) npcBaseSpeed(speed float64) float64 {
	if b := scene.NPCBehavior; b != nil && b.SpeedScale > 0 {
		return max(.001, min(10000, speed*b.SpeedScale))
	}
	return speed
}

func defaultNPCSettings() npcSettings {
	return npcSettings{Speed: 40, WaitMin: 2, WaitMax: 6, StayMin: 5, StayMax: 15, Visit: 7, Wander: 2, Wait: 1, Gaze: "random"}
}
func (scene *Scene) npcActor(id string) npcActor {
	if scene.NPCBehavior == nil {
		return npcActor{}
	}
	return scene.NPCBehavior.Actors[id]
}
func (scene *Scene) npcPause(ss *Session) string {
	if scene.wallEditors > 0 {
		return wallEditPause
	}
	if ss.CombatSceneID == scene.ID {
		return npcCombatPause
	}
	if b := scene.NPCBehavior; b != nil {
		if b.Editing {
			return "Редактирование карты"
		}
		if b.Paused {
			return "Пауза сцены"
		}
	}
	return ""
}
func npcContains(b SceneRegion, p geom.ScenePoint) bool {
	return p.X >= b.Left && p.X <= b.Right && p.Y >= b.Top && p.Y <= b.Bottom
}
func (scene *Scene) npcBoundary(t Token) *SceneRegion {
	a := scene.npcActor(t.ID)
	if a.Settings.Territory == "" {
		return nil
	}
	z := scene.NPCBehavior.Zones[a.Settings.Territory]
	if z.Floor != t.FloorID {
		return &SceneRegion{Left: 1}
	}
	return &z.Bounds
}
func npcIntersection(a SceneRegion, b *SceneRegion) (SceneRegion, bool) {
	a.Left = max(a.Left, -geom.MaxSceneDimension)
	a.Top = max(a.Top, -geom.MaxSceneDimension)
	a.Right = min(a.Right, geom.MaxSceneDimension)
	a.Bottom = min(a.Bottom, geom.MaxSceneDimension)
	if b != nil {
		a.Left = max(a.Left, b.Left)
		a.Top = max(a.Top, b.Top)
		a.Right = min(a.Right, b.Right)
		a.Bottom = min(a.Bottom, b.Bottom)
	}
	return a, a.valid()
}
func (s *Server) npcDraw() float64 {
	if s.npcRandom != nil {
		return s.npcRandom()
	}
	return rand.Float64()
}
func (s *Server) npcSeconds(lo, hi int) int64 {
	return int64(lo)*1000 + int64(s.npcDraw()*float64(hi-lo)*1000)
}
func (s *Server) npcPoint(b SceneRegion) geom.ScenePoint {
	return geom.ScenePoint{X: b.Left + s.npcDraw()*(b.Right-b.Left), Y: b.Top + s.npcDraw()*(b.Bottom-b.Top)}
}
func (s *Server) npcLook(g *npcDestination, p npcSettings) {
	if p.Gaze == "travel" {
		return
	}
	angle := p.Angle
	if p.Gaze == "random" {
		angle = s.npcDraw() * 360
	}
	g.Heading = &angle
	g.TurnMS = 400
}
func npcLocalRegion(t Token, speed float64) SceneRegion {
	d := max(t.Size, speed*12)
	return SceneRegion{Left: t.X - d, Top: t.Y - d, Right: t.X + d, Bottom: t.Y + d}
}

// A place is seeded from a reachable point, rather than a random pixel of
// the whole map. Each attempt is a single direct edge test, never a graph
// search. The final route still checks reachability from the actual visitor.
func (s *Server) seedNPCPlace(ss *Session, scene *Scene, floor string, places *npcPlaces, anchors []string, at time.Time) bool {
	if len(anchors) == 0 {
		return false
	}
	for attempt := range 8 {
		scene.npcWork.SeedAttempts++
		id := anchors[int(s.npcDraw()*float64(len(anchors)))]
		t := scene.tokenAt(id, at)
		p := scene.npcActor(id).Settings
		boundary := scene.npcBoundary(t)
		if boundary != nil && !npcContains(*boundary, auraPoint(t)) {
			continue
		}
		// Try smaller neighbourhoods on cramped maps, with the same budget.
		d := max(t.Size, p.Speed*12) / [...]float64{1, 1, 4, 4, 16, 16, 64, 64}[attempt]
		box, ok := npcIntersection(SceneRegion{Left: t.X - d, Top: t.Y - d, Right: t.X + d, Bottom: t.Y + d}, boundary)
		if !ok {
			continue
		}
		point := s.npcPoint(box)
		radius := min(max(.01, p.Speed), min(box.Right-box.Left, box.Bottom-box.Top)/12)
		if npcDistance(auraPoint(t), point) < radius || !CanOccupyTokenPoint(scene, floor, point) ||
			!scene.movementAllowed(floor, auraPoint(t), point, tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}) {
			continue
		}
		bounds := SceneRegion{Left: point.X - radius, Right: point.X + radius, Top: point.Y - radius, Bottom: point.Y + radius}
		bounds, ok = npcIntersection(bounds, boundary)
		if !ok || slices.ContainsFunc(places.zones, func(z npcZone) bool { return regionOverlaps(z.Bounds, bounds) }) {
			continue
		}
		z := npcZone{Name: "Временное место", Floor: floor, Bounds: bounds, Weight: 1, Activity: "stay"}
		if len(places.zones) < 5 {
			places.zones = append(places.zones, z)
		} else {
			places.zones[places.cursor] = z
			places.cursor = (places.cursor + 1) % 5
		}
		return true
	}
	return false
}
func (s *Server) updateNPCPlaces(ss *Session, scene *Scene, at time.Time, rotate bool) {
	b := scene.NPCBehavior
	if b == nil {
		return
	}
	floors := map[string][]string{}
	if b.Automatic && scene.npcPause(ss) == "" {
		for _, id := range defs.SortedIDs(b.Actors) {
			a, t := b.Actors[id], scene.Tokens[id]
			if a.Enabled && !a.Manual && !a.Settings.Assigned && a.Settings.Visit > 0 && t.ID != "" && ss.auraNPC(t) && ss.tokenStateBlockError(t) == nil {
				floors[t.FloorID] = append(floors[t.FloorID], id)
			}
		}
	}
	if scene.npcPlaces == nil {
		scene.npcPlaces = map[string]*npcPlaces{}
	}
	changed := false
	for floor := range scene.npcPlaces {
		if len(floors[floor]) == 0 {
			delete(scene.npcPlaces, floor)
			changed = true
		}
	}
	for _, floor := range defs.SortedIDs(floors) {
		key := npcGeometry(ss, scene, floor)
		places := scene.npcPlaces[floor]
		if places == nil || places.key != key {
			places = &npcPlaces{key: key}
			scene.npcPlaces[floor] = places
			for range 5 {
				s.seedNPCPlace(ss, scene, floor, places, floors[floor], at)
			}
			changed = true
		} else if rotate && s.seedNPCPlace(ss, scene, floor, places, floors[floor], at) {
			changed = true
		}
	}
	if changed {
		s.markNPCPlaces(scene)
	}
	if len(floors) == 0 {
		s.cancelNPCDecision(scene, "")
	} else if scene.npcPending[""] == nil {
		s.enqueueNPCDecision(ss, scene, "", at.Add(time.Duration(s.npcSeconds(30, 60))*time.Millisecond), "")
	}
}

func (scene *Scene) npcChoices(t Token, p npcSettings, boundary *SceneRegion) []npcZone {
	var out []npcZone
	add := func(z npcZone) {
		if z.Floor != t.FloorID || z.Weight == 0 || len(z.Groups) > 0 && !slices.Contains(z.Groups, p.Group) {
			return
		}
		bounds, ok := npcIntersection(z.Bounds, boundary)
		if !ok {
			return
		}
		z.Bounds = bounds
		out = append(out, z)
	}
	if p.Assigned {
		for _, id := range p.Places {
			add(scene.NPCBehavior.Zones[id])
		}
	} else {
		for _, id := range defs.SortedIDs(scene.NPCBehavior.Zones) {
			add(scene.NPCBehavior.Zones[id])
		}
		if places := scene.npcPlaces[t.FloorID]; places != nil {
			for _, z := range places.zones {
				add(z)
			}
		}
	}
	return out
}
func (s *Server) pickNPCZone(zones []npcZone) int {
	total := 0
	for _, z := range zones {
		total += z.Weight
	}
	n := int(s.npcDraw() * float64(total))
	for i, z := range zones {
		n -= z.Weight
		if n < 0 {
			return i
		}
	}
	return len(zones) - 1
}

// One decision has a fixed attempt budget. A local wander inside a place
// uses a second directly reachable point and spends the rest of the stay
// there. Convexity keeps that second leg wholly inside the place.
func (s *Server) chooseNPC(ss *Session, scene *Scene, t Token, p npcSettings) (npcOrder, []geom.ScenePoint, string) {
	boundary := scene.npcBoundary(t)
	if boundary != nil && !npcContains(*boundary, auraPoint(t)) {
		return npcOrder{}, nil, "За пределами территории"
	}
	if !CanOccupyTokenPoint(scene, t.FloorID, auraPoint(t)) {
		return npcOrder{}, nil, "NPC оказался вне проходимой области"
	}
	var choices []npcZone
	visit := p.Visit
	if visit > 0 || p.Assigned && p.Wander > 0 {
		choices = scene.npcChoices(t, p, boundary)
		if len(choices) == 0 {
			visit = 0
		}
	}
	wander := p.Wander
	if p.Assigned && len(choices) == 0 {
		wander = 0
	}
	total := visit + wander + p.Wait
	if total == 0 {
		return npcOrder{}, nil, "Нет доступных мест"
	}
	n := int(s.npcDraw() * float64(total))
	goal := npcDestination{Point: auraPoint(t), Speed: p.Speed}
	if n >= visit+wander {
		goal.WaitMS = s.npcSeconds(p.WaitMin, p.WaitMax)
		s.npcLook(&goal, p)
		return npcOrder{Goal: goal, Activity: "wait", Anchor: npcAnchor(t)}, nil, ""
	}
	reason := "Нет достижимой цели"
	for attempt := 0; attempt < 3; attempt++ {
		zone := npcZone{Bounds: npcLocalRegion(t, p.Speed)}
		activity := "wander"
		if n < visit || p.Assigned {
			idx := s.pickNPCZone(choices)
			zone = choices[idx]
			if len(choices) > 1 {
				choices = slices.Delete(choices, idx, idx+1)
			}
			if n < visit {
				activity = "visit"
			}
		}
		box, ok := npcIntersection(zone.Bounds, boundary)
		if !ok {
			continue
		}
		goal.Point = s.npcPoint(box)
		if npcDistance(goal.Point, auraPoint(t)) < .001 || !CanOccupyTokenPoint(scene, t.FloorID, goal.Point) {
			continue
		}
		path, err := scene.findNPCPathWithin(ss, t.FloorID, auraPoint(t), goal.Point, boundary)
		if err != nil {
			reason = err.Error()
			// One exhausted search is enough work for this decision.
			if err == errNPCNavBudget {
				break
			}
			continue
		}
		if activity == "visit" {
			lo, hi := p.StayMin, p.StayMax
			if zone.StayMin > 0 {
				lo, hi = zone.StayMin, zone.StayMax
			}
			goal.WaitMS = s.npcSeconds(lo, hi)
		} else {
			goal.WaitMS = s.npcSeconds(p.WaitMin, p.WaitMax)
		}
		s.npcLook(&goal, p)
		order := npcOrder{Goal: goal, Anchor: npcAnchor(t), Activity: activity, Zone: zone.ID}
		if activity == "visit" && zone.Activity == "wander" {
			point := s.npcPoint(box)
			travel := npcStepDuration(npcDistance(goal.Point, point), scene.npcBaseSpeed(p.Speed)).Milliseconds()
			if travel > 0 && travel < goal.WaitMS && scene.movementAllowed(t.FloorID, goal.Point, point, tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}) {
				next := goal
				next.Point = point
				next.WaitMS -= travel
				goal.WaitMS = next.WaitMS / 2
				next.WaitMS -= goal.WaitMS
				goal.Heading, goal.TurnMS = nil, 0
				order.Goal, order.Next = goal, &next
			}
		}
		return order, path, ""
	}
	return npcOrder{}, nil, reason
}

func (s *Server) cancelNPCDecision(scene *Scene, id string) {
	if pending := scene.npcPending[id]; pending != nil {
		s.unscheduleNPC(pending)
		delete(scene.npcPending, id)
	}
}
func (s *Server) enqueueNPCDecision(ss *Session, scene *Scene, id string, when time.Time, reason string) {
	s.cancelNPCDecision(scene, id)
	if scene.npcPending == nil {
		scene.npcPending = map[string]*npcRoute{}
	}
	r := &npcRoute{ss: ss, scene: scene, tokenID: id, index: -1, decision: true, reason: reason, step: npcRouteStep{end: when}}
	scene.npcPending[id] = r
	heap.Push(&s.npcDecisions, r)
	s.wakeNPCScheduler()
	if id != "" {
		s.markNPCAdmin(scene, id)
	}
}
func (s *Server) scheduleNPCDecision(ss *Session, scene *Scene, id string, when time.Time, reason string) {
	a, t := scene.npcActor(id), scene.Tokens[id]
	if !a.Enabled || t.ID == "" || a.Character != t.CharacterInstanceID || !ss.auraNPC(t) || scene.npcRoutes[id] != nil {
		return
	}
	if scene.npcPause(ss) != "" || ss.tokenStateBlockError(t) != nil || a.Manual && a.ResumeAt == 0 {
		return
	}
	if a.Manual {
		when = maxTime(when, time.UnixMilli(a.ResumeAt))
	}
	s.enqueueNPCDecision(ss, scene, id, when, reason)
}
func (s *Server) retryNPC(r *npcRoute, at time.Time, reason string) {
	s.closeNPC(r)
	s.scheduleNPCDecision(r.ss, r.scene, r.tokenID, at.Add(time.Duration(s.npcSeconds(5, 10))*time.Millisecond), reason)
}
func (s *Server) decideNPC(r *npcRoute, at time.Time) {
	scene, ss, id := r.scene, r.ss, r.tokenID
	s.cancelNPCDecision(scene, id)
	if id == "" {
		s.updateNPCPlaces(ss, scene, at, true)
		return
	}
	a, t := scene.npcActor(id), scene.Tokens[id]
	s.markNPCAdmin(scene, id)
	if !a.Enabled || t.ID == "" || a.Character != t.CharacterInstanceID || !ss.auraNPC(t) || scene.npcRoutes[id] != nil || scene.npcPause(ss) != "" || ss.tokenStateBlockError(t) != nil {
		return
	}
	if a.Manual {
		if a.ResumeAt == 0 {
			return
		}
		if at.UnixMilli() < a.ResumeAt {
			s.scheduleNPCDecision(ss, scene, id, at, "")
			return
		}
		if m, ok := scene.motions[id]; ok && !m.stamp.Final && m.at.Add(motionLifetime).After(at) {
			s.scheduleNPCDecision(ss, scene, id, m.at.Add(motionLifetime), "")
			return
		}
		a.Manual, a.ResumeAt = false, 0
		scene.NPCBehavior.Actors[id] = a
		s.dirty = true
		s.markTokenPose(ss, scene, id)
		s.updateNPCPlaces(ss, scene, at, false)
	}
	if order, ok := scene.NPCOrders[id]; ok && order.Activity != "" && order.Anchor == npcAnchor(t) {
		s.installNPCOrder(ss, scene, id, at)
		return
	}
	if _, exists := scene.NPCOrders[id]; !exists && len(scene.NPCOrders) >= maxNPCRoutesPerScene {
		s.scheduleNPCDecision(ss, scene, id, at.Add(10*time.Second), "Достигнут лимит маршрутов NPC")
		return
	}
	scene.npcWork.Decisions++
	order, path, reason := s.chooseNPC(ss, scene, t, a.Settings)
	if reason != "" {
		scene.npcWork.Retries++
		// Isolated NPCs retry after 5–10, 10–20, then 20–40 seconds.
		// Only the pending decision owns this delay. A successful order,
		// manual takeover or geometry change discards it.
		delay := time.Duration(s.npcSeconds(5, 10)) * time.Millisecond << r.retryLevel
		s.scheduleNPCDecision(ss, scene, id, at.Add(delay), reason)
		if pending := scene.npcPending[id]; pending != nil {
			pending.retryLevel = min(2, r.retryLevel+1)
			pending.geometry = npcGeometry(ss, scene, t.FloorID)
		}
		return
	}
	if scene.NPCOrders == nil {
		scene.NPCOrders = map[string]npcOrder{}
	}
	scene.NPCOrders[id] = order
	scene.bumpNPCRevision()
	s.startNPCOrder(ss, scene, id, at, path)
}

// Settings and intentions don't change spatial buckets.
func (scene *Scene) bumpNPCRevision() {
	scene.Revision++
	if rt := scene.runtime; rt != nil && rt.revision == scene.Revision-1 {
		rt.revision = scene.Revision
	}
}
