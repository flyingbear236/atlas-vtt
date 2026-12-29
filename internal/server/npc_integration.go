package server

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

const wallEditPause = "Движение остановлено для редактирования стен"

func (s *Server) enterWallEditor(ss *Session, scene *Scene, p *peer, at time.Time) {
	if p.wallScene == scene {
		return
	}
	s.leaveWallEditor(ss, p)
	p.wallScene = scene
	scene.wallEditors++
	if scene.wallEditors > 1 {
		return
	}
	s.checkpointSceneNPCs(scene, at)
	clear(scene.motions)
	scene.bumpNPCRevision()
	scene.RealtimeMoveEpoch = scene.Revision
	for id := range scene.npcPending {
		s.cancelNPCDecision(scene, id)
	}
	for _, r := range scene.npcRoutes {
		s.planNPC(r, at, true)
	}
	s.publishWallState(ss, scene, "editing")
}

func (s *Server) leaveWallEditor(ss *Session, p *peer) {
	scene := p.wallScene
	if scene == nil {
		return
	}
	p.wallScene = nil
	scene.wallEditors--
	if scene.wallEditors != 0 || ss == nil || ss.Scenes[scene.ID] != scene || s.stopping {
		return
	}
	s.publishWallState(ss, scene, "compiling")
	if ss.sceneMode(scene.ID) == realTime {
		scene.prepareNPCNavigation(ss)
	}
	now := time.Now()
	for _, r := range scene.npcRoutes {
		s.requestNPCPath(r, now)
	}
	s.syncNPCBehavior(ss, scene, now)
	s.markNPCAdmin(scene, "")
	s.publishWallState(ss, scene, "ready")
}

func (s *Server) publishWallState(ss *Session, scene *Scene, phase string) {
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID != scene.ID || !sceneVisible(scene, p.member) {
			continue
		}
		s.send(p, map[string]any{"type": "wallNavigation", "sceneId": scene.ID, "phase": phase})
		if phase == "editing" {
			s.send(p, s.snapshotSceneForPeer(ss, p))
		}
	}
}

type npcDecisionSave struct {
	RemainingMS int64            `json:"remainingMs"`
	Retry       uint8            `json:"retry,omitempty"`
	Threat      *geom.ScenePoint `json:"threat,omitempty"`
	Floor       string           `json:"floor,omitempty"`
}

// Use elapsed time to preserve the shrinking danger radius and the
// remaining escape budget, even if the actor is unloaded during a pause.
type npcFearSave struct {
	Center                geom.ScenePoint
	Floor                 string
	Transition            uint64
	ElapsedMS, DurationMS int64
	Fraction, Speed       float64
	RunsLeft              int
}

func (r *npcRoute) savedDecision(at time.Time) npcDecisionSave {
	d := npcDecisionSave{RemainingMS: max(0, r.deadline().Sub(at).Milliseconds()), Retry: r.retryLevel}
	if r.threat != nil {
		d.Threat = &r.threat.from
		d.Floor = r.threat.floor
	}
	return d
}

func (f *npcFear) savedFear(at time.Time) npcFearSave {
	return npcFearSave{f.center, f.floor, f.transition, max(0, at.Sub(f.start).Milliseconds()), f.duration.Milliseconds(), f.fraction, f.speed, f.runsLeft}
}

func (scene *Scene) saveDecisions(at time.Time) {
	scene.SavedFears = nil
	if scene.NPCBehavior != nil {
		for id, a := range scene.NPCBehavior.Actors {
			f := a.fear
			if f == nil || at.Sub(f.start) >= f.duration {
				continue
			}
			if scene.SavedFears == nil {
				scene.SavedFears = map[string]npcFearSave{}
			}
			scene.SavedFears[id] = f.savedFear(at)
		}
	}
	scene.SavedDecisions = nil
	if len(scene.npcPending) == 0 {
		return
	}
	scene.SavedDecisions = make(map[string]npcDecisionSave, len(scene.npcPending))
	for id, r := range scene.npcPending {
		scene.SavedDecisions[id] = r.savedDecision(at)
	}
}

// An active scene owns its queue. Keep a second copy only for the duration
// of the snapshot so later scene writes cannot persist obsolete decisions.
func (s *Server) checkpointWaiting(now time.Time) func() {
	var captured []*Scene
	for _, ss := range s.sessions {
		if ss.sim == nil {
			continue
		}
		for _, sc := range ss.Scenes {
			if ss.sim.active[sc.ID] == nil {
				// A crash can leave these waits in per-actor rows. Portable
				// snapshots read the complete scene header, even before wake.
				if len(sc.SavedDecisions)+len(sc.SavedFears) > 0 {
					s.deferSceneClock(ss, sc)
					s.dirty = true
				}
				continue
			}
			if sc.npcPause(ss) == "" {
				sc.saveDecisions(now)
				if sc.SavedDecisions != nil || sc.SavedFears != nil {
					captured = append(captured, sc)
				}
			}
			if len(ss.PendingActions) > 0 || sc.Maneuver != nil || len(sc.SavedDecisions) > 0 || sc.NPCBehavior != nil {
				s.dirty = true
				s.deferSceneClock(ss, sc)
			}
		}
	}
	return func() {
		for _, sc := range captured {
			sc.SavedDecisions, sc.SavedFears = nil, nil
		}
	}
}

func (s *Server) freezeNPCs(ss *Session, scene *Scene, at time.Time) {
	s.checkpointSceneNPCs(scene, at)
	clear(scene.motions)
	scene.saveDecisions(at)
	if scene.NPCBehavior != nil {
		for id, actor := range scene.NPCBehavior.Actors {
			if actor.fear != nil {
				s.deferNPCWait(ss, scene, id)
			}
		}
	}
	s.discardNPCWork(scene)
	s.markNPCAdmin(scene, "")
}

func (s *Server) discardNPCWork(scene *Scene) {
	for id := range scene.npcPending {
		s.cancelNPCDecision(scene, id)
	}
	for _, r := range scene.npcRoutes {
		s.deferNPCPath(r)
	}
	scene.npcRoutes = nil
	scene.npcPending = nil
}

func (s *Server) restoreNPCOrders(now time.Time) {
	for _, ss := range s.sessions {
		for _, id := range defs.SortedIDs(ss.Scenes) {
			if ss.sceneMode(id) != frozenTime {
				s.restoreSceneNPCs(ss, ss.Scenes[id], now)
			}
		}
	}
}

func (s *Server) restoreSceneNPCs(ss *Session, scene *Scene, now time.Time) {
	if len(scene.NPCOrders) == 0 && scene.NPCBehavior == nil && len(scene.SavedDecisions) == 0 && len(scene.SavedFears) == 0 {
		return
	}
	for id, f := range scene.SavedFears {
		s.deferNPCWait(ss, scene, id)
		a, t := scene.npcActor(id), scene.Tokens[id]
		if !a.Enabled || a.Manual || t.FloorID != f.Floor || t.TransitionRevision != f.Transition {
			continue
		}
		a.fear = &npcFear{center: f.Center, floor: f.Floor, transition: f.Transition, start: now.Add(-time.Duration(f.ElapsedMS) * time.Millisecond), duration: time.Duration(f.DurationMS) * time.Millisecond, fraction: f.Fraction, speed: f.Speed, runsLeft: f.RunsLeft}
		scene.NPCBehavior.Actors[id] = a
	}
	scene.npcRoutes = map[string]*npcRoute{}
	for _, token := range defs.SortedIDs(scene.NPCOrders) {
		t := scene.Tokens[token]
		order := scene.NPCOrders[token]
		if t.ID == "" || !ss.auraNPC(t) || order.Anchor.Character != t.CharacterInstanceID ||
			scene.ID != ss.CombatSceneID && order.Anchor != npcAnchor(t) {
			delete(scene.NPCOrders, token)
			s.dirty = true
			s.markTokenPose(ss, scene, token)
			continue
		}
		if order.Activity != "" {
			if !scene.npcActor(token).Enabled || scene.npcActor(token).Manual {
				delete(scene.NPCOrders, token)
				s.dirty = true
				s.markTokenPose(ss, scene, token)
				continue
			}
			if s.actor == nil || scene.npcPause(ss) != "" {
				continue
			}
		}
		s.cancelNPCDecision(scene, token)
		r := &npcRoute{ss: ss, scene: scene, tokenID: token, index: -1}
		scene.npcRoutes[token] = r
		s.requestNPCPath(r, now)
	}

	paused := scene.npcPause(ss) != ""
	for id, d := range scene.SavedDecisions {
		// Retire the durable row even if the actor was removed or
		// paused before its last scheduled decision could run.
		s.deferNPCWait(ss, scene, id)
		if paused || scene.NPCBehavior == nil {
			continue
		}
		if id != "" && (!scene.npcActor(id).Enabled || scene.Tokens[id].ID == "") {
			continue
		}
		when := now.Add(time.Duration(d.RemainingMS) * time.Millisecond)
		s.enqueueNPCDecision(ss, scene, id, when, "")
		r := scene.npcPending[id]
		if d.Retry > 0 {
			r.retryLevel = d.Retry
			r.geometry = npcGeometry(ss, scene, scene.Tokens[id].FloorID)
		}
		if d.Threat != nil {
			r.threat = &npcShot{from: *d.Threat, floor: d.Floor}
		}
	}
	if len(scene.SavedDecisions) > 0 || len(scene.SavedFears) > 0 {
		scene.SavedFears = nil
		scene.SavedDecisions = nil
		s.deferSceneClock(ss, scene)
		s.dirty = true
	}
	s.syncNPCBehavior(ss, scene, now)
}

func validateNPCOrders(ss *Session) error {
	for _, scene := range ss.Scenes {
		if scene.GameMS < 0 || scene.GameMS > defs.MaxSafeInteger || len(scene.SavedDecisions) > maxNPCRoutesPerScene+1 {
			return fmt.Errorf("некорректное время сцены")
		}
		if len(scene.SavedFears) > maxNPCRoutesPerScene {
			return fmt.Errorf("слишком много сохранённых реакций NPC")
		}
		for _, f := range scene.SavedFears {
			if f.ElapsedMS < 0 || f.ElapsedMS >= f.DurationMS || f.DurationMS > 90000 || f.Fraction <= 0 || f.Fraction > 1 || f.Speed <= 0 || f.Speed > 10000 || f.RunsLeft < 0 || f.RunsLeft > maxNPCEscapeRuns || !geom.ValidNumber(f.Center.X) || !geom.ValidNumber(f.Center.Y) {
				return fmt.Errorf("некорректная реакция NPC")
			}
		}
		for _, d := range scene.SavedDecisions {
			if d.RemainingMS < 0 || d.RemainingMS > 86400000 || d.Retry > 2 || d.Threat != nil && (!geom.ValidNumber(d.Threat.X) || !geom.ValidNumber(d.Threat.Y)) {
				return fmt.Errorf("некорректное время ожидания NPC")
			}
		}
		if err := scene.NPCBehavior.validate(); err != nil {
			return err
		}
		if len(scene.NPCOrders) > maxNPCRoutesPerScene {
			return fmt.Errorf("слишком много сохранённых маршрутов NPC")
		}
		for id, order := range scene.NPCOrders {
			if id == "" || !validNPCDestination(order.Goal) || order.Next != nil && !validNPCDestination(*order.Next) {
				return fmt.Errorf("некорректное сохранённое назначение NPC")
			}
			// The token may have been deleted, blocked or given to a player by a
			// saved edit. Recovery discards such intentions before execution.
		}
	}
	return nil
}

func (s *Server) pauseSceneNPCs(scene *Scene) {
	clear(scene.motions)
	for id := range scene.npcPending {
		s.cancelNPCDecision(scene, id)
	}
	s.markNPCAdmin(scene, "")
	for _, id := range defs.SortedIDs(scene.npcRoutes) {
		r := scene.npcRoutes[id]
		s.unscheduleNPC(r)
		r.path, r.nextPath, r.nextStep = nil, nil, nil
		r.step = npcRouteStep{}
		r.observeAt, r.replicateAt = time.Time{}, time.Time{}
		r.reason = npcCombatPause
		s.changeNPCPlan(r)
	}
}

func (s *Server) resumeSceneNPCs(scene *Scene, now time.Time) {
	clear(scene.motions)
	for _, id := range defs.SortedIDs(scene.npcRoutes) {
		r := scene.npcRoutes[id]
		order := scene.NPCOrders[id]
		if order.Activity != "" || order.Anchor.Character == "" {
			s.closeNPC(r)
			continue
		}
		token := scene.Tokens[id]
		if order.Anchor.Character != token.CharacterInstanceID {
			s.closeNPC(r)
			continue
		}
		if anchor := npcAnchor(token); order.Anchor != anchor {
			order.Anchor = anchor
			scene.NPCOrders[id] = order
			s.dirty = true
			s.markTokenPose(r.ss, scene, id)
		}
		s.requestNPCPath(r, now)
	}
	s.markNPCAdmin(scene, "")
}

func stageNPCResume(scene *Scene) map[string]npcOrder {
	before := make(map[string]npcOrder, len(scene.NPCOrders))
	for id, order := range scene.NPCOrders {
		if order.Activity != "" {
			before[id] = order
			delete(scene.NPCOrders, id)
			continue
		}
		token := scene.Tokens[id]
		if token.ID != "" && token.CharacterInstanceID == order.Anchor.Character {
			before[id] = order
			order.Anchor = npcAnchor(token)
			scene.NPCOrders[id] = order
		}
	}
	return before
}

func (s *Server) checkpointSceneNPCs(scene *Scene, now time.Time) {
	for _, id := range defs.SortedIDs(scene.npcRoutes) {
		s.checkpointNPC(scene.npcRoutes[id], now, true)
	}
}

func (s *Server) checkpointAllNPCs(now time.Time) {
	for _, ss := range s.sessions {
		s.checkpointSessionNPCs(ss, now)
	}
}

func (s *Server) checkpointSessionNPCs(ss *Session, at time.Time) {
	for _, id := range defs.SortedIDs(ss.realScenes()) {
		scene := ss.Scenes[id]
		for _, token := range defs.SortedIDs(scene.npcRoutes) {
			s.checkpointNPC(scene.npcRoutes[token], at, false)
		}
	}
}

func (s *Server) replanSessionNPCs(ss *Session, at time.Time) {
	for _, id := range defs.SortedIDs(ss.realScenes()) {
		scene := ss.Scenes[id]
		for _, token := range defs.SortedIDs(scene.npcRoutes) {
			r := scene.npcRoutes[token]
			if r.index >= 0 && r.geometry == npcGeometry(ss, scene, r.floor) {
				s.planNPC(r, at, false)
			} else if scene.NPCOrders[token].Activity != "" {
				s.deferNPCPath(r)
			} else {
				s.requestNPCPath(r, at)
			}
		}
		s.syncNPCBehavior(ss, scene, at)
	}
}

func npcPoseCommand(kind string) bool {
	switch kind {
	case "move", "final", "combatMove", "visionDirection", "visionDirectionPreview", "visionDirectionFinal", "properties", "delete", "create", "npcSpawn", "npcRouteSet", "npcRouteStop":
		return true
	}
	return false
}

func npcGeometryOrRuleCommand(c Command) bool {
	// A purely visual width change cannot affect routes or timed areas.
	if width := c.FloorProperties.RenderFeather; c.Type == "floorUpdate" && width != nil && c.FloorProperties == (FloorProperties{RenderFeather: width}) {
		return false
	}
	if characterCommandType(c.Type) || definitionCommandType(c.Type) || geometryCommand(c.Type) {
		return true
	}
	switch c.Type {
	case "mapToolsSet", "initiativeUpdate", "areaCreate", "areaDelete", "areaGeometrySet", "sceneDelete",
		"sceneUpdate", "memberUpdate", "floorCreate", "floorDelete", "floorUpdate":
		return true
	}
	return false
}

// A segment may enter an area even when both its committed pose and the
// current interpolated pose are outside. Include the advertised next leg too.
func npcAreaOverlaps(scene *Scene, a AreaEffect, r *npcRoute) bool {
	if r.index < 0 || r.floor != a.FloorID {
		return false
	}
	source := npcRouteStep{path: auraPath{From: Token{X: a.Center.X, Y: a.Center.Y}, To: Token{X: a.Center.X, Y: a.Center.Y}}}
	if a.Aura != nil {
		if a.Aura.TokenID == r.tokenID {
			return true
		}
		if owner := scene.npcRoutes[a.Aura.TokenID]; owner != nil && owner.index >= 0 {
			source = owner.step
		} else if t, ok := a.auraSource(scene); ok {
			source.path = auraPath{t, t}
		}
	}
	region := npcSweep(source, a.extentWorld(scene)+1e-8)
	return r.intersectsRegion(region)
}

func (r *npcRoute) intersectsRegion(region SceneRegion) bool {
	if _, ok := npcRegionInterval(r.step.path, region); ok {
		return true
	}
	if r.nextStep != nil {
		_, ok := npcRegionInterval(r.nextStep.path, region)
		return ok
	}
	return false
}

// Only the emitter, an eligible target, or an alias of the same target
// can change the relative contact schedule of this route.
func npcMotionTouchesAura(ss *Session, sc *Scene, from, to Token, r *npcRoute) bool {
	if from.FloorID != to.FloorID || from.TransitionRevision != to.TransitionRevision {
		return true
	}
	t := sc.Tokens[r.tokenID]
	for _, a := range sc.Areas {
		if a.Aura == nil || a.Paused || !a.Aura.active(false) || a.FloorID != r.floor {
			continue
		}
		src, ok := a.auraSource(sc)
		if !ok {
			continue
		}
		switch {
		case src.ID == from.ID && ss.auraTarget(a.Aura, src, t), src.ID == r.tokenID && ss.auraTarget(a.Aura, src, from):
			if r.intersectsRegion(npcSweep(npcRouteStep{path: auraPath{from, to}}, a.radiusWorld(sc)+1e-8)) {
				return true
			}
		case from.CharacterInstanceID == t.CharacterInstanceID && ss.auraTarget(a.Aura, src, t):
			return true
		}
	}
	return false
}

func npcCommandAreas(scene *Scene, c Command) ([]AreaEffect, bool) {
	switch c.Type {
	case "areaCreate":
		if v := c.ManualArea; v != nil {
			a := AreaEffect{FloorID: v.FloorID, Center: v.Center, RadiusMeters: v.RadiusMeters}
			if v.Aura != nil {
				a.Aura = &auraBinding{TokenID: v.AnchorTokenID, CharacterID: scene.Tokens[v.AnchorTokenID].CharacterInstanceID}
			}
			return []AreaEffect{a}, true
		}
	case "areaGeometrySet", "areaDelete":
		for _, a := range scene.Areas {
			if a.ID == c.AreaID {
				areas := []AreaEffect{a}
				if v := c.AreaGeometry; v != nil {
					a.Center, a.RadiusMeters = v.Center, v.RadiusMeters
					areas = append(areas, a)
				}
				return areas, true
			}
		}
	}
	return nil, false
}

func npcMotionRegion(ss *Session, scene *Scene, t Token, c Command) SceneRegion {
	to := t
	if c.Type == "move" || c.Type == "final" || c.Type == "combatMove" {
		to.X, to.Y = c.Token.X, c.Token.Y
	}
	radius := 0.
	if scene.ObstacleSettings.FieldOfView && scene.MapTools.Calibration.MetersPerUnit > 0 && t.CharacterInstanceID != "" {
		lens := resolveVisionLens(ss, t.CharacterInstanceID)
		radius = min(maxVisionWorldRadius, lens.meters/scene.MapTools.Calibration.MetersPerUnit)
	}
	if scene.MapTools.Calibration.MetersPerUnit > 0 {
		for _, area := range scene.Areas {
			if area.Aura != nil && !area.Paused && area.FloorID == t.FloorID {
				radius = max(radius, area.radiusWorld(scene))
			}
		}
	}
	return npcSweep(npcRouteStep{path: auraPath{t, to}}, radius)
}

// Existing action/effect executors work with committed tokens. At a command
// boundary, first settle elapsed events and then align only the routes the
// operation can touch. The command operates at that one captured instant.
// This is an explicit write path; snapshot and region reads use tokenAt.
func (s *Server) beforeNPCCommand(ss *Session, p *peer, c Command, now time.Time) (func(*ChangeSet), error) {
	if err := s.settleNPCEvents(now); err != nil {
		return nil, err
	}
	// A stationary recipient has no route deadline. Settle its due ticks
	// before an edit can remove the area or change the recipients.
	poseCommand := npcPoseCommand(c.Type)
	sceneWide := npcGeometryOrRuleCommand(c) || c.Type == "actionExecute" || c.Type == "actionStep" || c.Type == "roll"
	clockBoundary := c.Type == "combatUndo" || c.Type == "combatRedo" || c.Type == "editorUndo" || c.Type == "editorRedo" || c.Type == "simulationSet"
	// A roster change must settle already due external hits under the
	// previous ownership. An ordinary turn only advances its own scene.
	turnOnly := c.Type == "initiativeUpdate" && c.InitiativeCommand != nil && c.InitiativeCommand.Operation == "next"
	if !turnOnly && (poseCommand || sceneWide || clockBoundary || c.Type == "npcBehavior" || c.Type == "maneuverAnswer") && ss.hasClockWork() {
		for {
			batch := &effectClockBatch{ss: ss}
			if err := batch.advanceReal(now, false, false); err != nil {
				batch.rollback()
				return nil, err
			}
			if batch.hasChanges() {
				if err := s.commitClockBatches(now, []*effectClockBatch{batch}); err != nil {
					return nil, err
				}
			} else if batch.areaReconciled {
				ss.areaModifiersDirty = false
			}
			if !batch.backlog {
				break
			}
		}
		// A changed movement multiplier can produce a contact at exactly now.
		if err := s.settleNPCEvents(now); err != nil {
			return nil, err
		}
	}
	id := c.SceneID
	if id == "" {
		id = p.sceneID
	}
	scene := ss.Scenes[id]
	if c.Type == "npcSpawn" {
		if scene == nil || p.sceneID != scene.ID || !memberIsGM(p.member) || p.playerPreview || !previewContextMatches(p, c) || (!scene.hasAuras() && !scene.ObstacleSettings.FieldOfView) {
			return nil, nil
		}
		c.Token.ID = ""
	}
	if c.Type == "npcBehavior" && scene != nil && p.sceneID == scene.ID && memberIsGM(p.member) && !p.playerPreview && c.NPCEdit != nil {
		switch c.NPCEdit.Operation {
		case "wallEditor":
			return nil, nil
		case "pauseScene", "editScene", "speed", "configure":
			s.checkpointSceneNPCs(scene, now)
		case "zone":
			if z := c.NPCEdit.Zone; z != nil {
				for id, r := range scene.npcRoutes {
					if scene.npcActor(id).Settings.Territory == z.ID {
						s.checkpointNPC(r, now, true)
					}
				}
			}
		default:
			for _, token := range c.NPCEdit.IDs {
				if r := scene.npcRoutes[token]; r != nil {
					s.checkpointNPC(r, now, true)
				}
			}
		}
		return nil, nil
	}
	clockEdit := c.Type == "initiativeUpdate" && c.InitiativeCommand != nil && (c.InitiativeCommand.Operation == "interval" || c.InitiativeCommand.Operation == "effectTime")
	campaignWide := definitionCommandType(c.Type) || characterCommandType(c.Type) || c.Type == "memberUpdate" || clockEdit
	if (!poseCommand && !sceneWide) || !campaignWide && (scene == nil || len(scene.npcRoutes) == 0 && scene.NPCBehavior == nil) {
		return nil, nil
	}
	if scene != nil && p.sceneID != scene.ID && !memberIsGM(p.member) {
		return nil, nil
	}
	var old Token
	if scene != nil {
		old = scene.tokenAt(c.Token.ID, now)
	}
	routes := []*npcRoute{}
	capture := func(target *Scene) {
		if len(target.npcRoutes) == 0 {
			return
		}
		areas, localEdit := npcCommandAreas(target, c)
		var region SceneRegion
		var destination TransitionEndpoint
		memberBoundary := target.hasAuras()
		if poseCommand && old.ID != "" {
			region = npcMotionRegion(ss, target, old, c)
			if memberBoundary && (c.Type == "move" || c.Type == "final" || c.Type == "combatMove") && (c.Token.X != old.X || c.Token.Y != old.Y) {
				destination, _ = transitionForMove(target, old, auraPoint(c.Token))
			}
		}
		for _, id := range defs.SortedIDs(target.npcRoutes) {
			r := target.npcRoutes[id]
			if localEdit && !slices.ContainsFunc(areas, func(a AreaEffect) bool { return npcAreaOverlaps(target, a, r) }) {
				continue
			}
			if poseCommand && old.ID != "" && r.tokenID != old.ID {
				nearby := r.floor == old.FloorID && r.intersectsRegion(region)
				floorChange := destination.FloorID != "" && r.floor == destination.FloorID ||
					c.Type == "properties" && c.Token.FloorID != "" && r.floor == c.Token.FloorID
				if r.index < 0 || (!memberBoundary && !target.ObstacleSettings.FieldOfView) || (!nearby && !floorChange) {
					continue
				}
			}
			s.checkpointNPC(r, now, true)
			routes = append(routes, r)
		}
	}
	if campaignWide {
		for _, id := range defs.SortedIDs(ss.Scenes) {
			capture(ss.Scenes[id])
		}
	} else if scene != nil {
		capture(scene)
	}
	reconcile := sceneWide && c.Type != "areaCreate" && c.Type != "areaGeometrySet" && c.Type != "areaDelete" || c.Type == "delete" || c.Type == "properties"
	if len(routes) == 0 && !sceneWide && !reconcile && (scene == nil || !scene.npcActor(old.ID).Enabled) {
		return nil, nil
	}
	// Capture the position after alignment. A rejected move must not stop
	// an autonomous token. Nor does an ordinary metadata change.
	if scene != nil && old.ID != "" {
		old = scene.Tokens[old.ID]
	}
	var previousFloors map[string]board.Floor
	if scene != nil && (geometryCommand(c.Type) || c.Type == "actionExecute" || c.Type == "actionStep" || c.Type == "roll") {
		previousFloors = maps.Clone(scene.Floors)
	}
	var oldScale float64
	var oldRevision uint64
	var oldAreas []AreaEffect
	trackAreaEdit := c.Type == "areaCreate" || c.Type == "areaDelete" || c.Type == "areaGeometrySet" ||
		c.Type == "actionExecute" || c.Type == "actionStep" || c.Type == "roll"
	if scene != nil {
		oldScale = scene.MapTools.Calibration.MetersPerUnit
		oldRevision = scene.Revision
		if trackAreaEdit {
			oldAreas = slices.Clone(scene.Areas)
		}
	}
	oldCharacters, oldRegistry, oldCampaign := ss.CharacterRevision, ss.RegistryRevision, ss.CampaignRevision
	oldInterval, oldTimeDisabled := ss.RealIntervalMS, ss.EffectTimeDisabled
	return func(committed *ChangeSet) {
		var changedContact bool
		if old.ID != "" {
			t := scene.Tokens[old.ID]
			changedContact = t.ID == "" || t.FloorID != old.FloorID || auraPoint(t) != auraPoint(old) ||
				t.TransitionRevision != old.TransitionRevision || t.CharacterInstanceID != old.CharacterInstanceID ||
				!slices.Equal(t.OwnerIDs, old.OwnerIDs)
		} else if (c.Type == "create" || c.Type == "npcSpawn") && scene != nil {
			changedContact = scene.Revision != oldRevision
		}
		var areas npcAreaChange
		if scene != nil && trackAreaEdit {
			areas = s.changedNPCAreas(ss, scene, oldAreas)
		}
		changedClock := oldInterval != ss.RealIntervalMS || oldTimeDisabled != ss.EffectTimeDisabled
		// A single hit bumps the campaign-wide character revision. Only use
		// the action's write set if it accounts for the entire revision span
		// (a separate clock flush may have run before the action).
		var changedCharacters map[string]bool
		if ss.CharacterRevision != oldCharacters && committed != nil &&
			committed.Before.Character == oldCharacters && committed.After.Character == ss.CharacterRevision {
			changedCharacters = make(map[string]bool)
			for _, change := range committed.Changes {
				if change.Key.Entity == "character" {
					changedCharacters[change.Key.ID] = true
				}
			}
			ss.retainUnchangedBlockStates(oldCharacters, changedCharacters)
		}
		for id, prior := range previousFloors {
			if current, ok := scene.Floors[id]; ok && ss.sceneMode(scene.ID) == realTime && scene.wallEditors == 0 && current.GeometryRevision != prior.GeometryRevision && scene.npcNav[id] != nil {
				scene.npcNavigation(ss, id)
			}
		}
		for _, r := range routes {
			target := r.scene
			if target.npcRoutes[r.tokenID] != r {
				continue
			}
			if ss.Scenes[target.ID] != target {
				s.closeNPC(r)
				continue
			}
			t := target.Tokens[r.tokenID]
			if t.ID == "" || !ss.auraNPC(t) || ss.tokenStateBlockError(t) != nil {
				s.closeNPC(r)
				continue
			}
			if target.ID == ss.CombatSceneID {
				continue
			}
			if npcAnchor(t) != target.NPCOrders[t.ID].Anchor {
				s.closeNPC(r)
				continue
			}
			key := npcGeometry(ss, target, t.FloorID)
			geometryChanged := key != r.geometry || t.FloorID != r.floor
			previous, observed := previousFloors[r.floor]
			floor := target.Floors[r.floor]
			editedFloor := target == scene && observed && floor.GeometryRevision != previous.GeometryRevision
			if geometryChanged && editedFloor && previous.Obstacles != floor.Obstacles && r.index >= 0 && t.FloorID == r.floor {
				at := auraPoint(t)
				limits := ss.movementLimits(t, "move")
				valid := func(path []geom.ScenePoint) bool {
					for _, p := range path {
						if !target.movementAllowed(r.floor, at, p, limits) {
							return false
						}
						at = p
					}
					return true
				}
				// An opened door may make the remaining detour unnecessary.
				shortcut := len(r.path) > 1 && target.movementAllowed(r.floor, at, r.destination.Point, limits)
				if !shortcut && valid(r.path) && valid(r.nextPath) {
					r.geometry = key
					geometryChanged = false
				}
			}
			if geometryChanged {
				if target.NPCOrders[r.tokenID].Activity != "" {
					s.deferNPCPath(r)
				} else {
					s.requestNPCPath(r, now)
				}
				continue
			}
			if r.index < 0 {
				continue
			}
			contactChanged := (changedContact && target == scene || c.Type == "memberUpdate" && ss.CampaignRevision != oldCampaign) && target.hasAuras()
			if contactChanged && (c.Type == "move" || c.Type == "final") {
				contactChanged = npcMotionTouchesAura(ss, target, old, target.Tokens[old.ID], r)
			}
			areaChanged := target == scene && areas.affects(r)
			if areaChanged {
				target.npcWork.AreaReplans++
			}
			characterChanged := ss.CharacterRevision != oldCharacters && (changedCharacters == nil || changedCharacters[t.CharacterInstanceID])
			if editedFloor || target == scene && target.MapTools.Calibration.MetersPerUnit != oldScale || contactChanged || areaChanged || ss.RegistryRevision != oldRegistry ||
				(changedClock || characterChanged) && npcTimingChanged(r, t) {
				s.planNPC(r, now, false)
			} else if c.Type == "properties" && t.ID == old.ID && !tokensEqual(old, t) {
				s.markNPCPlan(r)
			}
		}
		if reconcile || old.ID != "" && scene.Tokens[old.ID].FloorID != old.FloorID {
			if campaignWide {
				for _, target := range ss.Scenes {
					s.syncNPCBehavior(ss, target, now)
				}
			} else if scene != nil {
				s.syncNPCBehavior(ss, scene, now)
			}
		}
	}, nil
}

// A shared character can have many inert map representations. Remember
// only real-time NPCs that can react or have a route to reschedule. The
// cache is bounded by the placement index and invalidated on its edits.
func (ss *Session) npcReferences(cid string) map[CharacterTokenReference]struct{} {
	refs := ss.characterReferences[cid]
	sim := ss.sim
	if sim == nil || len(refs) <= 1 {
		return refs
	}
	if cached, ok := sim.npcRefs[cid]; ok {
		return cached
	}
	if sim.npcRefs == nil {
		sim.npcRefs = map[string]map[CharacterTokenReference]struct{}{}
	}
	var live map[CharacterTokenReference]struct{}
	for ref := range refs {
		sc := sim.real[ref.SceneID]
		if sc != nil && (sc.npcRoutes[ref.TokenID] != nil || sc.npcActor(ref.TokenID).Enabled) {
			if live == nil {
				live = map[CharacterTokenReference]struct{}{}
			}
			live[ref] = struct{}{}
		}
	}
	sim.npcRefs[cid] = live
	return live
}

func (s *Server) npcClockChanges(batch *effectClockBatch) map[*npcRoute]bool {
	ss := batch.ss
	affected := map[*npcRoute]bool{}
	for cid := range batch.changed {
		if ss.sim != nil && len(s.npcEvents) == 0 {
			break
		}
		for ref := range ss.npcReferences(cid) {
			if scene := ss.Scenes[ref.SceneID]; scene != nil {
				if r := scene.npcRoutes[ref.TokenID]; r != nil {
					affected[r] = false
				}
			}
		}
	}
	for scene, before := range batch.areaBefore {
		if areas := s.changedNPCAreas(ss, scene, before); areas.changed {
			for _, r := range scene.npcRoutes {
				if areas.affects(r) {
					affected[r] = true
				}
			}
		}
	}
	return affected
}

// Only the current leg and its published lookahead have been simulated.
// Later legs will evaluate the then-current areas when they start.
type npcAreaChange struct {
	changed bool
	floor   string // empty for changes requiring a scene-wide refresh
	bounds  SceneRegion
}

func (c npcAreaChange) affects(r *npcRoute) bool {
	if !c.changed || c.floor == "" {
		return c.changed
	}
	return r.floor == c.floor && (regionOverlaps(c.bounds, npcSweep(r.step, 0)) ||
		r.nextStep != nil && regionOverlaps(c.bounds, npcSweep(*r.nextStep, 0)))
}

func sameNPCArea(a, b AreaEffect) bool {
	return a.ID == b.ID && a.Paused == b.Paused && a.BlocksVision == b.BlocksVision && a.GeometryRevision == b.GeometryRevision &&
		a.FloorID == b.FloorID && a.Center == b.Center && a.RadiusMeters == b.RadiusMeters && a.areaForm == b.areaForm && a.Heading == b.Heading && (a.Aura == nil) == (b.Aura == nil)
}

func (s *Server) changedNPCAreas(ss *Session, scene *Scene, before []AreaEffect) npcAreaChange {
	after := scene.Areas
	for len(before) > 0 && len(after) > 0 && sameNPCArea(before[0], after[0]) {
		before, after = before[1:], after[1:]
	}
	if len(before)+len(after) == 0 {
		return npcAreaChange{}
	}
	// Trim the unchanged suffix too. Several overlapping zones may be
	// inserted by one action or expire together on the same tick.
	for len(before) > 0 && len(after) > 0 && sameNPCArea(before[len(before)-1], after[len(after)-1]) {
		before, after = before[:len(before)-1], after[:len(after)-1]
	}
	all := npcAreaChange{changed: true}
	scale := scene.MapTools.Calibration.MetersPerUnit
	if !(scale > 0) {
		return all
	}
	var change npcAreaChange
	sight := false
	include := func(a AreaEffect) bool {
		if a.Aura != nil || a.FloorID == "" || !(a.RadiusMeters > 0) || change.changed && change.floor != a.FloorID {
			return false
		}
		sight = sight || a.BlocksVision
		// Include the tolerances of containsPoint and npcStaticBoundary.
		radius := (a.extent(a.RadiusMeters)+1e-9)/scale + 1e-8
		x, y := a.Center.X, a.Center.Y
		if !change.changed {
			change = npcAreaChange{changed: true, floor: a.FloorID, bounds: SceneRegion{Left: x, Right: x, Top: y, Bottom: y}}
		}
		b := &change.bounds
		b.Left, b.Right = min(b.Left, x-radius), max(b.Right, x+radius)
		b.Top, b.Bottom = min(b.Top, y-radius), max(b.Bottom, y+radius)
		return true
	}
	// Several expirations can surround an unchanged aura. Inspect only
	// changed IDs so that the aura does not force a global route refresh.
	var oldByID map[string]AreaEffect
	if len(before) != 0 && len(after) != 0 {
		oldByID = make(map[string]AreaEffect, len(before))
		for _, a := range before {
			oldByID[a.ID] = a
		}
	}
	for _, a := range after {
		if old, ok := oldByID[a.ID]; ok && sameNPCArea(old, a) {
			delete(oldByID, a.ID)
			continue
		}
		if !include(a) {
			return all
		}
	}
	for _, a := range before {
		if oldByID != nil {
			if _, changed := oldByID[a.ID]; !changed {
				continue
			}
		}
		if !include(a) {
			return all
		}
	}
	// A wholesale reorder is rare. Preserve the previous conservative
	// behavior when no IDs changed but their relative order did.
	if !change.changed {
		return all
	}
	if sight {
		// Smoke can change a distant observer's visibility. Refresh all
		// observation deadlines without replacing unrelated movement plans.
		s.markNPCSight(ss, scene)
	}
	return change
}

// Changes from the existing clock are already committed. Preserve an
// uneventful route on ordinary damage. Checkpoint at the old rate before
// replacing an affected schedule or cancelling it on a blocking state.
func (s *Server) refreshNPCsAfterClock(batch *effectClockBatch, now time.Time) {
	s.refreshClockRoutes(batch, now, s.npcClockChanges(batch))
}

func (s *Server) refreshClockRoutes(batch *effectClockBatch, now time.Time, routes map[*npcRoute]bool) {
	ss := batch.ss
	for r, changedArea := range routes {
		t := r.scene.Tokens[r.tokenID]
		if ss.tokenStateBlockError(t) != nil || ss.npcMovementLinked(r.scene, t) {
			s.checkpointNPC(r, now, true)
			s.closeNPC(r)
			continue
		}
		if r.index < 0 || !r.step.end.After(now) {
			continue
		}
		if changedArea || npcTimingChanged(r, t) {
			if changedArea {
				r.scene.npcWork.AreaReplans++
			}
			s.checkpointNPC(r, now, true)
			s.planNPC(r, now, false)
		}
	}
	// A personal tick on a non-NPC scene needs no alias traversal.
	if ss.sim != nil {
		hasBehavior := false
		for _, scene := range ss.sim.real {
			if scene.NPCBehavior != nil {
				hasBehavior = true
				break
			}
		}
		if !hasBehavior {
			return
		}
	}
	slot := 0
	for cid := range batch.changed {
		for ref := range ss.npcReferences(cid) {
			scene := ss.Scenes[ref.SceneID]
			if scene == nil || ss.sceneMode(scene.ID) != realTime || !scene.npcActor(ref.TokenID).Enabled {
				continue
			}
			id := ref.TokenID
			if token := scene.Tokens[id]; ss.tokenStateBlockError(token) != nil || ss.npcMovementLinked(scene, token) {
				s.cancelNPCDecision(scene, id)
				delete(scene.NPCOrders, id)
			} else if scene.npcRoutes[id] == nil && scene.npcPending[id] == nil {
				slot++
				s.scheduleNPCDecision(ss, scene, id, now.Add(time.Duration(slot)*15*time.Millisecond), "")
			}
			if ss.hasTokenStateRules() {
				s.markNPCAdmin(scene, id)
			}
		}
	}
}

func npcTimingChanged(r *npcRoute, t Token) bool {
	step := r.step
	deadline := r.nextEffectDeadline(step)
	if !deadline.IsZero() && !deadline.After(step.phaseEnd) {
		if !step.clock || !deadline.Equal(step.end) {
			return true
		}
	} else if step.clock {
		return true
	}
	if (step.phase == "move" || len(r.nextPath) != 0) && !slices.Equal(step.passage, r.ss.movementPassages(t.CharacterInstanceID, "move")) {
		return true
	}
	if step.phase != "move" {
		return false
	}
	speed, err := npcWalkingSpeed(r, t, step.local)
	return err != nil || speed != step.speed
}
