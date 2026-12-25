package server

import (
	"math"
	"time"

	geom "planar/internal/geometry"
)

// A transient snapshot, shared by all listeners. Neither the shooter nor
// the aim point is sent to clients or persisted with an NPC's destination.
type npcShot struct {
	shooter, floor string
	from, aim      geom.ScenePoint
}

// Remember a location, never a live reference to the shooter. The clock
// runs in real time even when autonomous movement is accelerated.
type npcFear struct {
	center     geom.ScenePoint
	floor      string
	transition uint64
	start      time.Time
	duration   time.Duration
	fraction   float64
	speed      float64
	runsLeft   int
}

const npcUnsafeRoute = "NPC избегает места угрозы"

type npcDanger struct {
	center  geom.ScenePoint
	radius2 float64
}

func (scene *Scene) npcPanicRadius(p npcSettings) float64 {
	scale := scene.MapTools.Calibration.MetersPerUnit
	if scale <= 0 {
		scale = 1
	}
	return p.PanicRadius / scale
}

// Evaluate once per decision or replan. No expiry events or changes to
// shared visibility edges, zone samples or connectivity are necessary.
func (scene *Scene) npcDanger(t Token, at time.Time) npcDanger {
	a := scene.npcActor(t.ID)
	f := a.fear
	if f == nil {
		return npcDanger{}
	}
	if at.Sub(f.start) >= f.duration || f.floor != t.FloorID || f.transition != t.TransitionRevision ||
		a.Character != t.CharacterInstanceID || !a.Enabled || a.Manual || a.Settings.PanicRadius <= 0 {
		a.fear = nil
		scene.NPCBehavior.Actors[t.ID] = a
		return npcDanger{}
	}
	return f.danger(scene.npcPanicRadius(a.Settings), at)
}

func (f *npcFear) danger(radius float64, at time.Time) npcDanger {
	elapsed := max(0, at.Sub(f.start))
	radius *= f.fraction * float64(f.duration-elapsed) / float64(f.duration)
	return npcDanger{center: f.center, radius2: radius * radius}
}

func (d npcDanger) contains(p geom.ScenePoint) bool {
	x, y := p.X-d.center.X, p.Y-d.center.Y
	return d.radius2 > 0 && x*x+y*y < d.radius2
}

func (d npcDanger) allows(from, to geom.ScenePoint) bool {
	if d.radius2 == 0 || from == to {
		return true
	}
	x, y := from.X-d.center.X, from.Y-d.center.Y
	dx, dy := to.X-from.X, to.Y-from.Y
	dot := x*dx + y*dy
	// Inside the circle, each leg must move away from the shooter.
	if dot >= 0 {
		return true
	}
	// Otherwise test the closest point on the finite segment.
	u := min(1., -dot/(dx*dx+dy*dy))
	x, y = x+u*dx, y+u*dy
	return x*x+y*y >= d.radius2
}

func (d npcDanger) allowsPath(from geom.ScenePoint, path []geom.ScenePoint) bool {
	if d.radius2 == 0 {
		return true
	}
	for _, to := range path {
		if !d.allows(from, to) {
			return false
		}
		from = to
	}
	return true
}

// A lane offset or a rounded corner can enter danger even if the original
// path is safe. Fall back to the same search result before giving up.
func (scene *Scene) npcSafeTrajectory(ss *Session, t Token, speed float64, boundary *SceneRegion, path []geom.ScenePoint, danger npcDanger) ([]geom.ScenePoint, bool) {
	varied := scene.npcTrajectory(ss, t, speed, boundary, path)
	territory := scene.npcTerritory(t.ID)
	if danger.allowsPath(auraPoint(t), varied) && territory.allowsPath(auraPoint(t), varied) {
		return varied, true
	}
	return path, danger.allowsPath(auraPoint(t), path) && territory.allowsPath(auraPoint(t), path)
}

func npcShotForAction(ss *Session, scene *Scene, req ActionExecutionRequest, at time.Time) *npcShot {
	if scene == nil || scene.NPCBehavior == nil || scene.npcPause(ss) != "" {
		return nil
	}
	if !ss.Ruleset.actionPlans[req.ActionID].threat {
		return nil
	}
	actor := scene.tokenAt(req.ActorTokenID, at)
	if actor.ID == "" || actor.CharacterInstanceID != req.CharacterID {
		return nil
	}
	shot := &npcShot{shooter: actor.ID, floor: tokenFloorID(scene, actor), from: auraPoint(actor), aim: auraPoint(actor)}
	if target := scene.tokenAt(req.TargetTokenID, at); target.ID != "" && tokenFloorID(scene, target) == shot.floor {
		shot.aim = auraPoint(target)
	} else if req.Point != nil && req.Point.FloorID == shot.floor {
		shot.aim = req.Point.ScenePoint
	}
	return shot
}

// One bounded pass over configured NPCs, even on maps with thousands of
// unrelated tokens. Do not interrupt a step or test geometry on the input
// path. The actor will settle timed effects before running each decision.
func (s *Server) alertNPCs(ss *Session, scene *Scene, shot *npcShot, at time.Time) {
	if shot == nil || scene == nil || scene.NPCBehavior == nil || scene.npcPause(ss) != "" {
		return
	}
	scene.npcWork.Shots++
	for id, actor := range scene.NPCBehavior.Actors {
		if !actor.Enabled || actor.Manual || actor.Settings.PanicRadius <= 0 || id == shot.shooter {
			continue
		}
		t := scene.tokenAt(id, at)
		if t.ID == "" || t.FloorID != shot.floor || t.CharacterInstanceID != actor.Character {
			continue
		}
		radius := scene.npcPanicRadius(actor.Settings)
		p := auraPoint(t)
		if npcDistance(p, shot.from) > radius && npcDistance(p, shot.aim) > radius {
			continue
		}
		if pending := scene.npcPending[id]; pending != nil && pending.threat != nil {
			// A burst updates the danger without postponing the first reaction.
			pending.threat = shot
			s.deferNPCWait(ss, scene, id)
			continue
		}
		s.queueNPCPanic(ss, scene, id, actor, shot, at)
	}
}

func (s *Server) queueNPCPanic(ss *Session, scene *Scene, id string, actor npcActor, shot *npcShot, at time.Time) {
	if order, ok := scene.NPCOrders[id]; ok && order.Activity == "" {
		return
	}
	delay := time.Duration(200+s.npcDraw()*1300) * time.Millisecond
	when := at.Add(delay)
	if f := actor.fear; f != nil {
		when = maxTime(when, f.start.Add(1500*time.Millisecond))
	}
	s.enqueueNPCDecision(ss, scene, id, when, "")
	scene.npcPending[id].threat = shot
	scene.npcWork.PanicQueued++
}

// Effects already have recipients. Never run the action's listener scan
// for each of them. A transaction holds at most one signal per active NPC.
type npcEffectThreats map[CharacterTokenReference]npcShot

const npcEffectCooldown = 10 * time.Second

func acceptsNPCEffect(scene *Scene, t Token, at time.Time) bool {
	a := scene.npcActor(t.ID)
	if !a.Enabled || a.Manual || a.Settings.PanicRadius <= 0 || a.Character != t.CharacterInstanceID {
		return false
	}
	if pending := scene.npcPending[t.ID]; pending != nil && pending.threat != nil {
		return false
	}
	return a.fear == nil || at.IsZero() || at.Sub(a.fear.start) >= npcEffectCooldown
}

func (events *npcEffectThreats) add(ss *Session, scene *Scene, t Token, origin geom.ScenePoint, at time.Time) {
	if scene.NPCBehavior == nil || scene.npcPause(ss) != "" || !acceptsNPCEffect(scene, t, at) {
		return
	}
	if *events == nil {
		*events = make(npcEffectThreats)
	}
	ref := CharacterTokenReference{SceneID: scene.ID, TokenID: t.ID}
	if _, exists := (*events)[ref]; !exists {
		(*events)[ref] = npcShot{floor: tokenFloorID(scene, t), from: origin, aim: auraPoint(t)}
	}
}

// Area and clock operations are keyed by character. Use the existing reverse
// index rather than searching the scene for each recipient.
func (events *npcEffectThreats) area(ss *Session, scene *Scene, area AreaEffect, cid string, at time.Time) {
	if scene.NPCBehavior == nil {
		return
	}
	refs := ss.characterReferences[cid]
	for ref := range ss.npcReferences(cid) {
		if _, staged := (*events)[ref]; ref.SceneID != scene.ID || staged {
			continue
		}
		t := scene.tokenAt(ref.TokenID, at)
		if t.CharacterInstanceID != cid || tokenFloorID(scene, t) != area.FloorID || !acceptsNPCEffect(scene, t, at) {
			continue
		}
		origin := area.Center
		if area.Aura != nil {
			source := scene.tokenAt(area.Aura.TokenID, at)
			if source.ID == "" {
				continue
			}
			origin = auraPoint(source)
			if len(refs) > 1 && (!ss.auraTarget(area.Aura, source, t) || npcDistance(origin, auraPoint(t)) > area.radiusWorld(scene)+1e-9 ||
				area.barriers(ss, scene, area.FloorID).blocked(source, t)) {
				continue
			}
		} else if len(refs) > 1 && !area.contains(scene, t, ss.Ruleset.obstaclePlan) {
			continue
		}
		events.add(ss, scene, t, origin, at)
	}
}

// A personal timer belongs to the character. For a grant made on a map,
// restrict the fallback to that scene when the request omitted a token.
func (events *npcEffectThreats) personal(ss *Session, scope *Scene, cid string, at time.Time) {
	for ref := range ss.npcReferences(cid) {
		if scope != nil && ref.SceneID != scope.ID {
			continue
		}
		if scene := ss.Scenes[ref.SceneID]; scene != nil && scene.NPCBehavior != nil {
			if t := scene.tokenAt(ref.TokenID, at); t.CharacterInstanceID == cid {
				events.add(ss, scene, t, auraPoint(t), at)
			}
		}
	}
}

func (events *npcEffectThreats) operation(ss *Session, scene *Scene, req ActionExecutionRequest, plan *ActionChangePlan, op ActionOperation, at time.Time) {
	if scene.NPCBehavior == nil || op.Kind != "grant" && op.Kind != "areaGrant" && op.Kind != "areaApply" {
		return
	}
	if d := ss.Ruleset.Registry.mechanics.effects[op.EffectID]; d == nil || !d.threat {
		return
	}
	cid := op.Instance.CharacterID
	if op.Kind != "grant" {
		for _, areas := range [][]AreaEffect{plan.areas, plan.areaBursts} {
			for _, area := range areas {
				if area.EffectID == op.EffectID {
					events.area(ss, scene, area, cid, at)
					return
				}
			}
		}
		return
	}
	actor := scene.tokenAt(req.ActorTokenID, at)
	t := scene.tokenAt(req.TargetTokenID, at)
	if t.CharacterInstanceID != cid {
		t = actor
	}
	if t.CharacterInstanceID != cid {
		events.personal(ss, scene, cid, at)
		return
	}
	origin := auraPoint(t)
	if actor.ID != "" && actor.FloorID == t.FloorID {
		origin = auraPoint(actor)
	}
	events.add(ss, scene, t, origin, at)
}

func (events npcEffectThreats) publish(s *Server, ss *Session, at time.Time) {
	for ref, shot := range events {
		scene := ss.Scenes[ref.SceneID]
		if scene == nil || scene.npcPause(ss) != "" {
			continue
		}
		t := scene.Tokens[ref.TokenID]
		if t.ID != "" && t.FloorID == shot.floor && acceptsNPCEffect(scene, t, at) {
			s.queueNPCPanic(ss, scene, t.ID, scene.npcActor(t.ID), &shot, at)
		}
	}
}

func (s *Server) publishNPCThreats(ss *Session, scene *Scene, commit *actionCommit, at time.Time) {
	s.alertNPCs(ss, scene, commit.shot, at)
	commit.npcThreats.publish(s, ss, at)
	if clock := commit.areaClock; clock != nil {
		clock.npcThreats.publish(s, ss, at)
	}
}

// A reaction competes for the same decision slot as ordinary behaviour,
// but the existing movement continues through the reaction delay.
func (s *Server) fleeNPC(r *npcRoute, at time.Time, a npcActor, t Token) bool {
	ss, scene, id := r.ss, r.scene, r.tokenID
	if !a.Enabled || a.Manual || a.Settings.PanicRadius <= 0 || t.ID == "" ||
		t.CharacterInstanceID != a.Character || t.FloorID != r.threat.floor ||
		scene.npcPause(ss) != "" || !ss.auraNPC(t) || ss.tokenStateBlockError(t) != nil {
		return false
	}
	order, exists := scene.NPCOrders[id]
	if exists && order.Activity == "" || !exists && len(scene.NPCOrders) >= maxNPCRoutesPerScene {
		return false
	}
	if current := scene.npcRoutes[id]; current != nil {
		s.checkpointNPC(current, at, true)
		t = scene.Tokens[id]
	}
	speed := order.Goal.Speed
	if !exists || order.Activity != "visit" && order.Activity != "wander" {
		speed = s.npcTripSpeed(a.Settings)
	}
	f := npcFear{
		center: r.threat.from, floor: t.FloorID, transition: t.TransitionRevision,
		start: at, duration: time.Duration(s.npcSeconds(30, 90)) * time.Millisecond,
		fraction: .65 + .35*s.npcDraw(),
		speed:    min(10000, speed*(1.3+.5*s.npcDraw())), runsLeft: maxNPCEscapeRuns,
	}
	s.startNPCEscape(ss, scene, t, at, a, f)
	return true
}

const maxNPCEscapeRuns = 3

// Each continuation uses the ordinary decision queue. Preserve the same
// origin, speed and expiry. A new threat can refresh the budget.
func (s *Server) startNPCEscape(ss *Session, scene *Scene, t Token, at time.Time, a npcActor, f npcFear) {
	id := t.ID
	goal := npcDestination{Point: auraPoint(t), Speed: f.speed}
	distance := scene.npcBaseSpeed(goal.Speed) * float64(s.npcSeconds(3, 8)) / 1000
	path := s.npcEscape(ss, scene, t, f.center, distance)
	if len(path) != 0 {
		goal.Point = path[len(path)-1]
	}
	if f.runsLeft == maxNPCEscapeRuns {
		if len(path) != 0 {
			scene.npcWork.Escapes++
		} else {
			scene.npcWork.PanicTrapped++
		}
	}
	f.runsLeft--
	danger := f.danger(scene.npcPanicRadius(a.Settings), at)
	if len(path) == 0 || f.runsLeft == 0 || !danger.contains(goal.Point) {
		f.runsLeft = 0
		goal.WaitMS = s.npcSeconds(5, 20)
	}
	a.fear = &f
	scene.NPCBehavior.Actors[id] = a
	s.deferNPCWait(ss, scene, id)
	if scene.NPCOrders == nil {
		scene.NPCOrders = map[string]npcOrder{}
	}
	scene.npcWork.Decisions++
	scene.NPCOrders[id] = npcOrder{Activity: "flee", Goal: goal, Anchor: npcAnchor(t)}
	scene.bumpNPCRevision()
	s.startNPCOrder(ss, scene, id, at, path)
}

// Use the same indexed walls and floor outlines as lane variation. A
// blocked ray spends only part of the distance; the next leg can follow
// the street. No graph search, even if the actor is completely enclosed.
func (s *Server) npcEscape(ss *Session, scene *Scene, t Token, danger geom.ScenePoint, distance float64) []geom.ScenePoint {
	start, boundary := auraPoint(t), scene.npcBoundary(t)
	if boundary != nil && !npcContains(*boundary, start) || !CanOccupyTokenPoint(scene, t.FloorID, start) {
		return []geom.ScenePoint{}
	}
	npcGeometry(ss, scene, t.FloorID)
	g := scene.npcFloors[t.FloorID]
	var walls obstacleIndex
	if g.collisions && g.floor.Obstacles != nil {
		walls = scene.obstacleIndex(g.floor, g.presets)
	}
	corridor := npcCorridor{walls: &walls, areas: g.npcAreaEdges(), territory: boundary}
	unit := 1.
	if scale := scene.MapTools.Calibration.MetersPerUnit; scale > 0 {
		unit = 1 / scale
	}
	angle := math.Atan2(start.Y-danger.Y, start.X-danger.X)
	if start == danger {
		angle = s.npcDraw() * 2 * math.Pi
	}
	spread := (s.npcDraw() - .5) * math.Pi / 4
	side := math.Copysign(1, spread)
	heading := angle + spread
	path := make([]geom.ScenePoint, 0, 4)
	checks := 12
	for len(path) < 4 && distance > 0 && checks > 0 {
		// Prefer a long outward stretch over stopping just short of a wall.
		// Include both tangents for streets running across the line of fire.
		margin := .75 * unit
		corridor.reach = distance + margin
		turn := side * math.Pi / 8
		tangent := side * (math.Pi/2 - 1e-6)
		var best geom.ScenePoint
		var bestScore, bestAngle, bestLength float64
		for i, offset := range [...]float64{heading - angle, 0, turn, -turn, 2 * turn, -2 * turn, 3 * turn, -3 * turn, tangent, -tangent} {
			if checks == 0 {
				break
			}
			outward := math.Cos(offset)
			bearing := angle + offset
			forward := math.Cos(bearing - heading)
			if outward < 0 || len(path) > 0 && forward < -.1 {
				continue
			}
			dy, dx := math.Sincos(bearing)
			free := corridor.space(start, dx, dy)
			length := distance
			if free < corridor.reach {
				length = free - margin
				if length < .5*unit {
					continue
				}
			}
			score := length * (1 + .6*outward + .25*forward)
			if score <= bestScore {
				continue
			}
			q := geom.ScenePoint{X: start.X + dx*length, Y: start.Y + dy*length}
			if q == start || !geom.ValidNumber(q.X) || !geom.ValidNumber(q.Y) {
				continue
			}
			// A ray only proposes a leg. Always check actual movement rules.
			checks--
			if boundary != nil && (!npcContains(*boundary, q) || !scene.npcTerritory(t.ID).allows(start, q)) || !CanOccupyTokenPoint(scene, t.FloorID, q) ||
				!scene.npcCanWalk(t.FloorID, g.presets, start, q) {
				continue
			}
			best, bestScore, bestAngle, bestLength = q, score, bearing, length
			if i == 0 && length == distance {
				break
			}
		}
		if bestScore == 0 {
			break
		}
		path = append(path, best)
		start, heading = best, bestAngle
		distance -= bestLength
		angle = math.Atan2(start.Y-danger.Y, start.X-danger.X)
	}
	return path
}
