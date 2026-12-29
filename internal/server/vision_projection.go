package server

import (
	"slices"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/raster"
)

func restrictedVision(v *peerVision) bool {
	return v != nil && v.mode != visionFull
}

func tokenInVision(p *peer, scene *Scene, v *peerVision, t Token) bool {
	owned := visionOwnToken(p, t)
	if restrictedVision(v) && peerUsesPlayerProjection(p) && !owned &&
		!renderAllowsToken(scene.Floors[tokenFloorID(scene, t)], t) {
		return false
	}
	return tokenVisibleToPeer(p, t) && v.seesToken(scene, t, owned)
}

func elementInVision(v *peerVision, e SceneElement) bool {
	return e.Interaction == nil || v.seesElement(e)
}

func (s *Server) publishVisionChanges(ss *Session, scene *Scene) {
	for p := range s.peers {
		if p.session == ss.ID && p.sceneID == scene.ID && sceneVisible(scene, p.member) {
			if !s.refreshVisionProjection(ss, scene, p, "") && p.cones != nil && !peerUsesPlayerProjection(p) {
				s.sendConeUpdate(ss, scene, p, false)
			}
		}
	}
}

func (s *Server) publishVisionCharacters(ss *Session, changed map[string]bool) {
	for p := range s.peers {
		if p.session != ss.ID {
			continue
		}
		scene := ss.Scenes[p.sceneID]
		if !sceneVisible(scene, p.member) || !scene.ObstacleSettings.FieldOfView {
			continue
		}
		// The eyes delivered to this peer are the only lenses that can change
		// its mask. Refresh owned handle angles as part of the same update.
		affected := changed == nil
		if p.visionSent != nil {
			for _, eye := range p.visionSent.eyes {
				if _, ok := changed[eye.key.characterID]; ok {
					affected = true
					break
				}
			}
		}
		if !affected {
			for _, t := range p.visionTokens {
				if _, ok := changed[t.CharacterInstanceID]; ok && visionOwnToken(p, t) {
					affected = true
					break
				}
			}
		}
		if affected {
			s.refreshVisionProjection(ss, scene, p, "", true)
		} else if p.cones != nil {
			for _, lens := range p.cones.lenses {
				if _, ok := changed[lens.characterID]; ok {
					s.sendConeUpdate(ss, scene, p, false)
					break
				}
			}
		}
	}
}

// The return value tells the token publisher whether the visibility delta
// already delivered the changed token.
func (s *Server) refreshVisionProjection(ss *Session, scene *Scene, p *peer, changedToken string, force ...bool) bool {
	return s.refreshSceneProjection(ss, scene, p, changedToken, len(force) != 0, false, nil)
}

// A camera change uses the same visibility projection and ordered delivery as
// FOV deltas. Without FOV, ordinary entity events maintain the old region, so
// its membership can be reconstructed from the spatial index without a second
// per-peer cache. The caller holds the session lock and has checked the floor.
func (s *Server) refreshSceneProjection(ss *Session, scene *Scene, p *peer, changedToken string, force, regionChange bool, previousRegion *SceneRegion, combatMove ...bool) bool {
	return s.refreshObservedProjection(ss, scene, p, changedToken, force, regionChange, previousRegion, nil, nil, combatMove...)
}

func (s *Server) refreshObservedProjection(ss *Session, scene *Scene, p *peer, changedToken string, force, regionChange bool, previousRegion *SceneRegion, report *sightReport, sight *maneuverSight, combatMove ...bool) bool {
	return s.refreshObservedProjectionAt(ss, scene, p, changedToken, force, regionChange, previousRegion, report, sight, time.Now(), combatMove...)
}

func (s *Server) refreshObservedProjectionAt(ss *Session, scene *Scene, p *peer, changedToken string, force, regionChange bool, previousRegion *SceneRegion, report *sightReport, sight *maneuverSight, at time.Time, combatMove ...bool) bool {
	started := time.Now()
	floorID := currentFloorForPeer(p, scene)
	v := visionForPeerAt(ss, scene, p, floorID, at)
	visionMs := float64(time.Since(started).Microseconds()) / 1000
	was := p.visionSent
	if !regionChange && (v == nil || v == was && !force) {
		return false
	}
	if was != nil && was.scene != scene {
		p.visionTokens, p.visionElements = nil, nil
	}
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	tokens := map[string]Token{}
	elements := map[string]SceneElement{}
	upsertTokens := map[string]Token{}
	upsertElements := map[string]SceneElement{}
	assets := map[string]raster.Asset{}
	var removedTokens, removedElements, revealedTokens, revealedElements []string
	discovery := !regionChange && visionVisualSettings(ss).EntityFade && peerUsesPlayerProjection(p) && restrictedVision(was) && restrictedVision(v) && was.scene == scene && was.floorID == floorID && was.mode == v.mode && slices.Equal(was.ids, v.ids)
	floors := visibleFloorSet(scene, floorID)
	previousTokens, previousElements := p.visionTokens, p.visionElements
	if regionChange && was == nil && previousRegion != nil {
		previousTokens = map[string]Token{}
		previousElements = map[string]SceneElement{}
		runtime := scene.ensureRuntime()
		for _, t := range runtime.query(*previousRegion) {
			if _, ok := floors[tokenFloorID(scene, t)]; ok && tokenInVision(p, scene, nil, t) {
				previousTokens[t.ID] = t
			}
		}
		for _, e := range runtime.queryElements(*previousRegion) {
			if _, ok := floors[e.FloorID]; ok && (!peerUsesPlayerProjection(p) || runtime.elementPublic(e)) {
				previousElements[e.ID] = e
			}
		}
	}
	if p.region != nil {
		runtime := scene.ensureRuntime()
		view := *p.region
		for _, t := range runtime.queryAt(view, at) {
			if _, ok := floors[tokenFloorID(scene, t)]; !ok || !tokenInVision(p, scene, v, t) {
				continue
			}
			tokens[t.ID] = t
			if previous, ok := previousTokens[t.ID]; !ok || t.ID == changedToken || !tokensEqual(t, previous) {
				presented := presentToken(ss, registry, t)
				upsertTokens[t.ID] = presented
				if discovery && !ok && !visionOwnToken(p, t) {
					revealedTokens = append(revealedTokens, t.ID)
				}
				if asset, ok := ss.Assets[presented.Asset]; ok {
					assets[asset.ID] = raster.PublicAsset(asset)
				}
			}
		}
		for _, e := range runtime.queryElements(view) {
			if _, ok := floors[e.FloorID]; !ok || !elementInVision(v, e) || peerUsesPlayerProjection(p) && !runtime.elementPublic(e) {
				continue
			}
			elements[e.ID] = e
			if _, ok := previousElements[e.ID]; !ok {
				upsertElements[e.ID] = projectObjectElement(e)
				if discovery && e.Interaction != nil {
					revealedElements = append(revealedElements, e.ID)
				}
				if asset, ok := ss.Assets[e.AssetID]; ok {
					assets[asset.ID] = raster.PublicAsset(asset)
				}
			}
		}
	}
	for id := range previousTokens {
		if _, ok := tokens[id]; !ok {
			removedTokens = append(removedTokens, id)
		}
	}
	for id := range previousElements {
		if _, ok := elements[id]; !ok {
			removedElements = append(removedElements, id)
		}
	}
	s.observeFog(scene, p, v, regionChange)
	p.visionSent, p.visionTokens, p.visionElements = v, tokens, elements
	var presentation any
	if v == nil {
		p.visionTokens, p.visionElements = nil, nil
	} else {
		view := decorateVisionAngles(ss, p, v, tokens)
		if was != nil && was.scene == scene && was.floorID == floorID && was.mode == v.mode && slices.Equal(was.ids, v.ids) {
			view.Masks = nil
			view.ReuseMasks = true
			for i, eye := range v.eyes {
				if was.eyes[i] == eye {
					continue
				}
				if view.MaskChanges == nil {
					view.MaskChanges = map[int][]geom.ScenePoint{}
				}
				view.MaskChanges[i] = eye.contour
			}
		}
		// Reuse only geometry actually sent to this peer under the same policy.
		// Store the new baseline even when geometry has been revoked.
		geometry := view.PredictionGeometry
		if geometry != nil && view.ReuseMasks && p.predictionGeometrySent == geometry && p.predictionGeometryPublicSent == view.PredictionGeometryPublic {
			view.PredictionGeometry = nil
			view.ReusePredictionGeometry = true
		}
		p.predictionGeometrySent, p.predictionGeometryPublicSent = geometry, view.PredictionGeometryPublic
		presentation = view
	}
	if v == nil {
		p.predictionGeometrySent, p.predictionGeometryPublicSent = nil, false
	}
	player := peerUsesPlayerProjection(p)
	areas := areasForPeer(ss, scene, player, floorID, p.region, v, p)
	movementAreas := projectMovementAreas(ss, scene, floorID, p.region, player, areas)
	p.delivery++
	message := map[string]any{
		"type": "visionPatch", "sceneId": scene.ID, "revision": scene.Revision, "delivery": p.delivery,
		"vision": presentation, "tokens": upsertTokens, "elements": upsertElements,
		"actionDoors":   projectActionDoors(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p)),
		"removedTokens": removedTokens, "removedElements": removedElements, "assets": assets,
		"characterDisplays": characterDisplaysForViewer(ss, registry, upsertTokens, p.member, p.playerPreview),
		"initiative":        projectInitiativeForPeer(ss, scene, p, peerUsesPlayerProjection(p), v),
		"areas":             trackAreaContours(p, areas, true),
		"movementAreas":     movementAreas,
	}
	if report != nil {
		message["sight"] = report
	}
	scene.reconcileMemory(ss, p, v, tokens, "", regionChange, at)
	if memory := scene.projectMemory(ss, p, v, tokens, false, sight); memory != nil {
		message["memory"] = memory
	}
	if ss.CombatSceneID != scene.ID {
		scene.projectMotions(message, p, upsertTokens, started)
	}
	if player {
		message["actionHints"] = p.trackActionHints(projectActionHints(ss, scene, floorID, p.region, v, true))
	}
	if player && ss.CombatSceneID == scene.ID {
		message["movementWalls"] = projectMovementWalls(ss, scene, floorID, p.region, v, true)
	}
	if len(combatMove) > 0 && combatMove[0] {
		if old, ok := previousTokens[changedToken]; ok {
			if next, ok := upsertTokens[changedToken]; ok && old.FloorID == next.FloorID && (old.X != next.X || old.Y != next.Y || old.LookAngle != next.LookAngle) {
				message["combatMoveToken"] = changedToken
			}
		}
	}
	if len(revealedTokens) != 0 {
		message["revealedTokens"] = revealedTokens
	}
	if len(revealedElements) != 0 {
		message["revealedElements"] = revealedElements
	}
	if v != nil {
		message["visionDiagnostic"] = map[string]float64{"visionMs": visionMs, "buildMs": v.buildMs, "prepareMs": float64(time.Since(started).Microseconds()) / 1000}
	}
	if regionChange {
		message["type"] = "regionPatch"
		message["region"] = p.region
		message["currentFloorId"] = floorID
		message["regionDiagnostic"] = map[string]float64{"prepareMs": float64(time.Since(started).Microseconds()) / 1000}
		if npc := projectNPCPlans(ss, scene, p, registry, p.region, floorID, nil, started, true); npc != nil {
			message["npcPlans"] = npc
		}
	}
	if regionChange || v != was {
		s.markNPCSight(ss, scene)
	}
	if cones := p.coneUpdate(ss, scene, false); cones != nil {
		message["visionCones"] = cones
	}
	s.send(p, message)
	return true
}

func projectInitiativeForPeer(ss *Session, scene *Scene, p *peer, player bool, v *peerVision) initiativeView {
	out := projectInitiative(ss, scene, player)
	out.Window = ss.turnWindow(scene, p)
	out.TurnActions = turnActionViews(ss, scene, p)
	out.Maneuver = projectManeuver(ss, scene, p, v)
	out.Preparations = projectPreparations(ss, scene, p)
	if !player || !restrictedVision(v) {
		return out
	}
	allowed := func(id string) bool {
		t, ok := scene.Tokens[id]
		return ok && tokenInVision(p, scene, v, t)
	}
	out.Entries = slices.DeleteFunc(out.Entries, func(e initiativeViewEntry) bool { return !allowed(e.TokenID) })
	out.MovementReady = slices.DeleteFunc(out.MovementReady, func(id string) bool { return !allowed(id) })
	out.MovementUsed = slices.DeleteFunc(out.MovementUsed, func(id string) bool { return !allowed(id) })
	if !allowed(out.Active) {
		out.Active = ""
		out.ActivePosition = nil
	}
	return out
}

func (s *Server) setVisionMode(ss *Session, p *peer, c Command) {
	scene := ss.Scenes[p.sceneID]
	if c.SceneID != p.sceneID || !sceneVisible(scene, p.member) || !scene.ObstacleSettings.FieldOfView {
		return
	}
	if memberIsGM(p.member) {
		if p.playerPreview || c.VisionMode != visionFull && c.VisionMode != visionSelected && c.VisionMode != visionNone {
			return
		}
		// Old clients may request a restricted GM mode. Only Player View uses one.
		p.visionMode = visionFull
	} else {
		if c.VisionMode != visionSelected && c.VisionMode != visionUnion {
			return
		}
		p.visionMode = c.VisionMode
	}
	s.refreshVisionProjection(ss, scene, p, "", true)
}

func (s *Server) sendVisionAngle(ss *Session, p *peer, c Command) {
	scene := ss.Scenes[p.sceneID]
	if c.SceneID != p.sceneID || !memberIsGM(p.member) || p.playerPreview || !sceneVisible(scene, p.member) || !scene.ObstacleSettings.FieldOfView {
		return
	}
	t, ok := scene.Tokens[c.TokenID]
	if !ok || tokenFloorID(scene, t) != currentFloorForPeer(p, scene) || !tokenLoadedForPeer(ss, p, scene, t) {
		return
	}
	s.send(p, map[string]any{"type": "visionAngle", "sceneId": scene.ID, "id": t.ID, "angle": resolveVisionLens(ss, t.CharacterInstanceID).angle})
}

func fovRasterVisible(ss *Session, scene *Scene, member *Member, p *peer, floors map[string]float64, assetID string, includeTokens bool) bool {
	runtime := scene.ensureRuntime()
	var view *peerVision
	if p != nil {
		view = visionForPeer(ss, scene, p, currentFloorForPeer(p, scene))
	}
	for floor := range floors {
		if runtime.staticPublicAssets[floor][assetID] > 0 {
			return true
		}
	}
	if p != nil && runtime.assetPublic[assetID] > 0 {
		for id := range p.visionElements {
			e, ok := scene.Elements[id]
			if ok && e.AssetID == assetID && floors[e.FloorID] > 0 && runtime.elementPublic(e) && elementInVision(view, e) {
				return true
			}
		}
	}
	if !includeTokens || !raster.IsCharacterArtworkAsset(ss.Assets[assetID]) {
		return false
	}
	if p == nil {
		return avatarAssetVisibleTo(ss, member, assetID)
	}
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	now := time.Now()
	for id := range p.visionTokens {
		t := scene.tokenAt(id, now)
		if !t.Hidden && (visionOwnToken(p, t) || tokenInVision(p, scene, view, t)) &&
			presentToken(ss, registry, t).Asset == assetID {
			return true
		}
	}
	return !memberIsGM(member) && avatarAssetVisibleTo(ss, member, assetID)
}
