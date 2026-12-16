package server

import (
	"fmt"
	"slices"
	"time"

	defs "planar/internal/definition"
)

func (s *Server) restoreNPCOrders(now time.Time) {
	for _, sid := range defs.SortedIDs(s.sessions) {
		ss := s.sessions[sid]
		for _, id := range defs.SortedIDs(ss.Scenes) {
			scene := ss.Scenes[id]
			if len(scene.NPCOrders) == 0 {
				continue
			}
			scene.npcRoutes = map[string]*npcRoute{}
			for _, token := range defs.SortedIDs(scene.NPCOrders) {
				if scene.NPCOrders[token].Anchor != npcAnchor(scene.Tokens[token]) {
					delete(scene.NPCOrders, token)
					s.dirty = true
					continue
				}
				r := &npcRoute{ss: ss, scene: scene, tokenID: token, index: -1}
				scene.npcRoutes[token] = r
				s.planNPC(r, now, true)
			}
		}
	}
}

func validateNPCOrders(ss *Session) error {
	for _, scene := range ss.Scenes {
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

func (s *Server) stopSceneNPCs(scene *Scene, now time.Time) {
	for _, id := range defs.SortedIDs(scene.npcRoutes) {
		r := scene.npcRoutes[id]
		s.checkpointNPC(r, now, false)
		s.closeNPC(r)
	}
}

func (s *Server) checkpointAllNPCs(now time.Time) {
	for _, ss := range s.sessions {
		s.checkpointSessionNPCs(ss, now)
	}
}

func (s *Server) checkpointSessionNPCs(ss *Session, at time.Time) {
	for _, id := range defs.SortedIDs(ss.Scenes) {
		scene := ss.Scenes[id]
		for _, token := range defs.SortedIDs(scene.npcRoutes) {
			s.checkpointNPC(scene.npcRoutes[token], at, false)
		}
	}
}

func (s *Server) replanSessionNPCs(ss *Session, at time.Time) {
	for _, id := range defs.SortedIDs(ss.Scenes) {
		scene := ss.Scenes[id]
		for _, token := range defs.SortedIDs(scene.npcRoutes) {
			s.planNPC(scene.npcRoutes[token], at, true)
		}
	}
}

func npcPoseCommand(kind string) bool {
	switch kind {
	case "move", "final", "combatMove", "visionDirection", "visionDirectionPreview", "visionDirectionFinal", "properties", "delete", "create":
		return true
	}
	return false
}

func npcGeometryOrRuleCommand(c Command) bool {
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
func (s *Server) beforeNPCCommand(ss *Session, p *peer, c Command, now time.Time) (func(), error) {
	if err := s.settleNPCEvents(now); err != nil {
		return nil, err
	}
	id := c.SceneID
	if id == "" {
		id = p.sceneID
	}
	scene := ss.Scenes[id]
	poseCommand := npcPoseCommand(c.Type)
	sceneWide := npcGeometryOrRuleCommand(c) || c.Type == "actionExecute" || c.Type == "actionStep" || c.Type == "roll"
	campaignWide := definitionCommandType(c.Type) || characterCommandType(c.Type) || c.Type == "memberUpdate" || c.Type == "initiativeUpdate"
	if (!poseCommand && !sceneWide) || !campaignWide && (scene == nil || len(scene.npcRoutes) == 0) {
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
			if poseCommand && old.ID != "" && r.tokenID != old.ID {
				nearby := r.floor == old.FloorID && regionOverlaps(region, npcSweep(r.step, 0))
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
	if len(routes) == 0 {
		return nil, nil
	}
	// Capture the position after alignment. A rejected move must not stop
	// an autonomous token. Nor does an ordinary metadata change.
	if scene != nil && old.ID != "" {
		old = scene.Tokens[old.ID]
	}
	var oldRevision uint64
	var oldAreas []AreaEffect
	trackAreaEdit := c.Type == "areaCreate" || c.Type == "areaDelete" || c.Type == "areaGeometrySet" ||
		c.Type == "actionExecute" || c.Type == "roll"
	if scene != nil {
		oldRevision = scene.Revision
		if trackAreaEdit {
			oldAreas = slices.Clone(scene.Areas)
		}
	}
	oldCharacters, oldRegistry, oldCampaign := ss.CharacterRevision, ss.RegistryRevision, ss.CampaignRevision
	oldInterval, oldTimeDisabled := ss.RealIntervalMS, ss.EffectTimeDisabled
	return func() {
		var changedContact bool
		if old.ID != "" {
			t := scene.Tokens[old.ID]
			changedContact = t.ID == "" || t.FloorID != old.FloorID || auraPoint(t) != auraPoint(old) ||
				t.TransitionRevision != old.TransitionRevision || t.CharacterInstanceID != old.CharacterInstanceID ||
				!slices.Equal(t.OwnerIDs, old.OwnerIDs)
		} else if c.Type == "create" && scene != nil {
			changedContact = scene.Revision != oldRevision
		}
		changedAreas := scene != nil && trackAreaEdit && npcAreasChanged(oldAreas, scene.Areas)
		changedClock := oldInterval != ss.RealIntervalMS || oldTimeDisabled != ss.EffectTimeDisabled
		for _, r := range routes {
			target := r.scene
			if ss.Scenes[target.ID] != target || target.ID == ss.CombatSceneID {
				s.closeNPC(r)
				continue
			}
			t := target.Tokens[r.tokenID]
			if t.ID == "" || !ss.auraNPC(t) || ss.tokenMovementError(target, t) != nil || npcAnchor(t) != target.NPCOrders[t.ID].Anchor {
				s.closeNPC(r)
				continue
			}
			geometryChanged := npcGeometry(ss, target, t.FloorID) != r.geometry || t.FloorID != r.floor
			if geometryChanged {
				s.planNPC(r, now, true)
				continue
			}
			if r.index < 0 {
				continue
			}
			contactChanged := (changedContact && target == scene || c.Type == "memberUpdate" && ss.CampaignRevision != oldCampaign) && target.hasAuras()
			if contactChanged || changedAreas && target == scene || ss.RegistryRevision != oldRegistry ||
				(changedClock || ss.CharacterRevision != oldCharacters) && npcTimingChanged(r, t) {
				s.planNPC(r, now, false)
			}
		}
	}, nil
}

func npcClockChanges(batch *effectClockBatch) map[*npcRoute]bool {
	ss := batch.ss
	affected := map[*npcRoute]bool{}
	for cid := range batch.changed {
		for ref := range ss.characterReferences[cid] {
			if scene := ss.Scenes[ref.SceneID]; scene != nil {
				if r := scene.npcRoutes[ref.TokenID]; r != nil {
					affected[r] = false
				}
			}
		}
	}
	for scene, before := range batch.areaBefore {
		if npcAreasChanged(before, scene.Areas) {
			for _, r := range scene.npcRoutes {
				affected[r] = true
			}
		}
	}
	return affected
}

func npcAreasChanged(before, after []AreaEffect) bool {
	if len(before) != len(after) {
		return true
	}
	for i, a := range after {
		old := before[i]
		if a.ID != old.ID || a.Paused != old.Paused || a.GeometryRevision != old.GeometryRevision ||
			a.FloorID != old.FloorID || a.Center != old.Center || a.RadiusMeters != old.RadiusMeters {
			return true
		}
	}
	return false
}

// Changes from the existing clock are already committed. Preserve an
// uneventful route on ordinary damage. Checkpoint at the old rate before
// replacing an affected schedule or cancelling it on a blocking state.
func (s *Server) refreshNPCsAfterClock(batch *effectClockBatch, now time.Time) {
	ss := batch.ss
	for r, changedArea := range npcClockChanges(batch) {
		t := r.scene.Tokens[r.tokenID]
		if ss.tokenMovementError(r.scene, t) != nil {
			s.takeNPCControl(r.scene, r.tokenID, now)
			continue
		}
		if r.index < 0 || !r.step.end.After(now) {
			continue
		}
		if changedArea || npcTimingChanged(r, t) {
			s.checkpointNPC(r, now, true)
			s.planNPC(r, now, false)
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
	if step.phase != "move" {
		return false
	}
	speed, err := npcWalkingSpeed(r, t, step.local)
	return err != nil || speed != step.speed
}
