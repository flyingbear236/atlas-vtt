package server

import (
	"container/heap"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

// Intentions and remaining decision delays survive a restart. Automatic
// places and navigation graphs belong to this process.
type npcBehavior struct {
	Groups        []string              `json:"groups,omitempty"`
	Temporary     *npcTemporarySettings `json:"temporary,omitempty"`
	SpeedScale    float64               `json:"speedScale,omitempty"`
	Paused        bool                  `json:"paused"`
	Editing       bool                  `json:"editing"`
	Automatic     bool                  `json:"automatic"`
	IgnoreTraffic bool                  `json:"ignoreTraffic,omitempty"`
	Actors        map[string]npcActor   `json:"actors"`
	Zones         map[string]npcZone    `json:"zones"`
}
type npcActor struct {
	Character string      `json:"character"`
	Enabled   bool        `json:"enabled"`
	Manual    bool        `json:"manual"`
	ResumeAt  int64       `json:"resumeAt,omitempty"`
	Settings  npcSettings `json:"settings"`
	fear      *npcFear    // Immutable, process-local and bounded by the actor count.
}
type npcSettings struct {
	Speed       float64  `json:"speed"`
	SpeedMin    float64  `json:"speedMin,omitempty"`
	SpeedMax    float64  `json:"speedMax,omitempty"`
	PanicRadius float64  `json:"panicRadius"`
	WaitMin     int      `json:"waitMin"`
	WaitMax     int      `json:"waitMax"`
	StayMin     int      `json:"stayMin"`
	StayMax     int      `json:"stayMax"`
	Visit       int      `json:"visit"`
	Wander      int      `json:"wander"`
	Wait        int      `json:"wait"`
	Gaze        string   `json:"gaze"`
	Angle       float64  `json:"angle"`
	Resume      int      `json:"resume"`
	Group       string   `json:"group,omitempty"`
	Groups      []string `json:"groups,omitempty"`
	Territory   string   `json:"territory"`
	Assigned    bool     `json:"assigned"`
	Places      []string `json:"places"`
}
type npcZone struct {
	Mask     npcMask     `json:"mask,omitempty"`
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
	return npcSettings{Speed: 40, SpeedMin: 1, SpeedMax: 1, WaitMin: 2, WaitMax: 6, StayMin: 5, StayMax: 15, Visit: 7, Wander: 2, Wait: 1, Gaze: "random"}
}

// Older campaigns have no multiplier fields. A trip stores its sampled
// speed in the destination so rerouting and restarts preserve the draw.
func (p npcSettings) speedRange() (float64, float64) {
	if p.SpeedMin == 0 && p.SpeedMax == 0 {
		return 1, 1
	}
	return p.SpeedMin, p.SpeedMax
}

func (s *Server) npcTripSpeed(p npcSettings) float64 {
	lo, hi := p.speedRange()
	if hi > lo {
		first, last := int(math.Round(lo*10)), int(math.Round(hi*10))
		draw := first + int(s.npcDraw()*float64(last-first+1))
		lo = float64(min(last, draw)) / 10
	}
	return min(10000, p.Speed*lo)
}
func (scene *Scene) npcActor(id string) npcActor {
	if scene.NPCBehavior == nil {
		return npcActor{}
	}
	return scene.NPCBehavior.Actors[id]
}
func (scene *Scene) npcPause(ss *Session) string {
	if ss.sceneMode(scene.ID) == frozenTime {
		return "Симуляция сцены приостановлена"
	}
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
			!scene.movementAllowed(floor, auraPoint(t), point, ss.movementLimits(t, "move")) {
			continue
		}
		bounds := SceneRegion{Left: point.X - radius, Right: point.X + radius, Top: point.Y - radius, Bottom: point.Y + radius}
		bounds, ok = npcIntersection(bounds, boundary)
		if !ok || slices.ContainsFunc(places.zones, func(z npcZone) bool { return regionOverlaps(z.Bounds, bounds) }) {
			continue
		}
		cfg := scene.NPCBehavior.temporarySettings()
		z := npcZone{Name: "Временное место", Floor: floor, Bounds: bounds, Weight: cfg.Weight, Activity: "stay"}
		if len(places.zones) < cfg.Count {
			places.zones = append(places.zones, z)
		} else {
			places.zones[places.cursor] = z
			places.cursor = (places.cursor + 1) % cfg.Count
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
	cfg := b.temporarySettings()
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
			for range cfg.Count {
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
		s.enqueueNPCDecision(ss, scene, "", at.Add(time.Duration(s.npcSeconds(cfg.Min, cfg.Max))*time.Millisecond), "")
	}
}

func (scene *Scene) npcChoices(t Token, p npcSettings, boundary *SceneRegion) []npcZone {
	var out []npcZone
	add := func(z npcZone) {
		if z.Floor != t.FloorID || z.Weight == 0 || !p.matches(z.Groups) {
			return
		}
		// Preserve the original zone for traffic counters. chooseNPC clips
		// the selected rectangle to the actor's territory before sampling.
		if _, ok := npcIntersection(z.Bounds, boundary); !ok {
			return
		}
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
// there. Painted areas also require checking the interior of that leg.
func (s *Server) chooseNPC(ss *Session, scene *Scene, t Token, p npcSettings, danger npcDanger) (npcOrder, []geom.ScenePoint, string) {
	boundary := scene.npcBoundary(t)
	territory := scene.npcTerritory(t.ID)
	if boundary != nil && (!npcContains(*boundary, auraPoint(t)) || !territory.Mask.includes(territory.Bounds, auraPoint(t))) {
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
	npcGeometry(ss, scene, t.FloorID)
	regions := scene.npcFloors[t.FloorID].regions()
	from := auraPoint(t)
	limits := ss.movementLimits(t, "move")
	origin := regions.locate(from)
	if len(limits.passage) != 0 {
		origin = npcRegion{uncertain: true}
	}
	directOnly := false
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
		var selection *npcTrafficZone
		if traffic := recordingTraffic(ss, scene, t.FloorID); traffic != nil && (n < visit || p.Assigned) {
			selection = traffic.zone(zone)
			if selection != nil {
				selection.Attempts++
			}
		}
		goal.Point, ok = s.npcGoalPoint(scene, t.FloorID, regions, from, origin, box, &zone, &territory)
		if !ok {
			continue
		}
		if danger.contains(goal.Point) {
			reason = npcUnsafeRoute
			continue
		}
		var path []geom.ScenePoint
		pref := npcPreference{actor: t.ID}
		if directOnly {
			if !danger.allows(from, goal.Point) || !scene.movementAllowed(t.FloorID, from, goal.Point, limits) {
				continue
			}
			path = []geom.ScenePoint{goal.Point}
		} else {
			var err error
			path, err = scene.searchNPCPath(ss, t.FloorID, from, goal.Point, boundary, &pref, limits.passage)
			if err != nil {
				reason = err.Error()
				// One exhausted search is enough work for this decision.
				if err == errNPCNavBudget {
					break
				}
				continue
			}
		}
		goal.Speed = s.npcTripSpeed(p)
		planned := path
		path, ok = scene.npcSafeTrajectory(ss, t, goal.Speed, boundary, path, danger)
		if !ok {
			// Avoidance must never turn a successful search into multiple
			// A* runs. Remaining attempts may only use direct alternatives.
			directOnly = true
			reason = npcUnsafeRoute
			continue
		}
		pref.accept(scene, from, planned, len(path))
		if selection != nil {
			selection.Planned++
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
			travel := npcStepDuration(npcDistance(goal.Point, point), scene.npcBaseSpeed(goal.Speed)).Milliseconds()
			if travel > 0 && travel < goal.WaitMS && zone.allows(goal.Point, point) && territory.allows(goal.Point, point) && danger.allows(goal.Point, point) &&
				scene.movementAllowed(t.FloorID, goal.Point, point, limits) {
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
		s.deferNPCWait(pending.ss, scene, id)
	}
}
func (s *Server) enqueueNPCDecision(ss *Session, scene *Scene, id string, when time.Time, reason string) {
	if ss.sceneMode(scene.ID) != realTime {
		return
	}
	s.cancelNPCDecision(scene, id)
	if scene.npcPending == nil {
		scene.npcPending = map[string]*npcRoute{}
	}
	r := &npcRoute{ss: ss, scene: scene, tokenID: id, index: -1, decision: true, reason: reason, step: npcRouteStep{end: when}}
	scene.npcPending[id] = r
	s.deferNPCWait(ss, scene, id)
	heap.Push(&s.npcDecisions, r)
	s.wakeNPCScheduler()
	// A pending threat leaves the visible route unchanged until reaction.
	if id != "" && scene.npcRoutes[id] == nil {
		s.markNPCAdmin(scene, id)
	}
}
func (s *Server) scheduleNPCDecision(ss *Session, scene *Scene, id string, when time.Time, reason string) {
	// A trip can end during the reaction delay. Keep the pending escape.
	if pending := scene.npcPending[id]; pending != nil && pending.threat != nil {
		return
	}
	a, t := scene.npcActor(id), scene.Tokens[id]
	if !a.Enabled || t.ID == "" || a.Character != t.CharacterInstanceID || !ss.auraNPC(t) || scene.npcRoutes[id] != nil {
		return
	}
	if scene.npcPause(ss) != "" || ss.tokenStateBlockError(t) != nil || a.Manual && a.ResumeAt == 0 {
		return
	}
	if a.Manual {
		deadline := time.UnixMilli(a.ResumeAt)
		if ss.sim != nil {
			deadline = when.Add(deadline.Sub(ss.gameNow(scene.ID, when)))
		}
		when = maxTime(when, deadline)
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
	if scene.npcPause(ss) != "" {
		return
	}
	if id == "" {
		s.updateNPCPlaces(ss, scene, at, true)
		return
	}
	a, t := scene.npcActor(id), scene.Tokens[id]
	s.markNPCAdmin(scene, id)
	if r.threat != nil && s.fleeNPC(r, at, a, t) {
		return
	}
	if !a.Enabled || t.ID == "" || a.Character != t.CharacterInstanceID || !ss.auraNPC(t) || scene.npcRoutes[id] != nil || scene.npcPause(ss) != "" || ss.tokenStateBlockError(t) != nil {
		return
	}
	if a.Manual {
		if a.ResumeAt == 0 {
			return
		}
		if ss.gameNow(scene.ID, at).UnixMilli() < a.ResumeAt {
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
	danger := scene.npcDanger(t, at)
	if a.fear != nil && a.fear.runsLeft > 0 && danger.contains(auraPoint(t)) {
		s.startNPCEscape(ss, scene, t, at, a, *a.fear)
		return
	}
	scene.npcWork.Decisions++
	order, path, reason := s.chooseNPC(ss, scene, t, a.Settings, danger)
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
