package main

import (
	"slices"
	"time"
)

func restrictedVision(v *peerVision) bool {
	return v != nil && v.mode != visionFull
}

func tokenInVision(p *peer, scene *Scene, v *peerVision, t Token) bool {
	owned := visionOwnToken(p, t)
	if restrictedVision(v) && peerUsesPlayerProjection(p) && !owned &&
		!tokenIntersectsTargetBounds(t, scene.Floors[tokenFloorID(scene, t)].RenderBounds) {
		return false
	}
	return tokenVisibleToPeer(p, t) && v.seesToken(scene, t, owned)
}

func elementInVision(v *peerVision, e SceneElement) bool {
	return e.Interaction == nil || v.seesElement(e)
}

func (s *Server) publishVisionChanges(ss *Session, scene *Scene) {
	for p := range s.peers {
		if p.session == ss.ID && p.sceneID == scene.ID && sceneVisible(scene, p.member) && (!p.playerPreview || scene.Published) {
			s.refreshVisionProjection(ss, scene, p, "")
		}
	}
}

func (s *Server) publishVisionCharacters(ss *Session, changed map[string]bool) {
	for p := range s.peers {
		if p.session != ss.ID {
			continue
		}
		scene := ss.Scenes[p.sceneID]
		if !sceneVisible(scene, p.member) || p.playerPreview && !scene.Published || !scene.ObstacleSettings.FieldOfView {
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
		}
	}
}

// The return value tells the token publisher whether the visibility delta
// already delivered the changed token.
func (s *Server) refreshVisionProjection(ss *Session, scene *Scene, p *peer, changedToken string, force ...bool) bool {
	started := time.Now()
	floorID := currentFloorForPeer(p, scene)
	v := visionForPeer(ss, scene, p, floorID)
	visionMs := float64(time.Since(started).Microseconds()) / 1000
	was := p.visionSent
	if v == nil || v == was && len(force) == 0 {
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
	assets := map[string]Asset{}
	var removedTokens, removedElements []string
	floors := visibleFloorSet(scene, floorID)
	if p.region != nil {
		runtime := scene.ensureRuntime()
		view := *p.region
		for _, t := range runtime.query(view) {
			if _, ok := floors[tokenFloorID(scene, t)]; !ok || !tokenInVision(p, scene, v, t) {
				continue
			}
			tokens[t.ID] = t
			if previous, ok := p.visionTokens[t.ID]; !ok || t.ID == changedToken || !tokensEqual(t, previous) {
				presented := presentToken(ss, registry, t)
				upsertTokens[t.ID] = presented
				if asset, ok := ss.Assets[presented.Asset]; ok {
					assets[asset.ID] = publicAsset(asset)
				}
			}
		}
		for _, e := range runtime.queryElements(view) {
			if _, ok := floors[e.FloorID]; !ok || !elementInVision(v, e) || peerUsesPlayerProjection(p) && !runtime.elementPublic(e) {
				continue
			}
			elements[e.ID] = e
			if _, ok := p.visionElements[e.ID]; !ok {
				upsertElements[e.ID] = projectObjectElement(e)
				if asset, ok := ss.Assets[e.AssetID]; ok {
					assets[asset.ID] = publicAsset(asset)
				}
			}
		}
	}
	for id := range p.visionTokens {
		if _, ok := tokens[id]; !ok {
			removedTokens = append(removedTokens, id)
		}
	}
	for id := range p.visionElements {
		if _, ok := elements[id]; !ok {
			removedElements = append(removedElements, id)
		}
	}
	p.visionSent, p.visionTokens, p.visionElements = v, tokens, elements
	presentation := decorateVisionAngles(ss, p, v, tokens)
	if was != nil && was.scene == scene && was.floorID == floorID && was.mode == v.mode && slices.Equal(was.ids, v.ids) {
		presentation.Masks = nil
		presentation.ReuseMasks = true
		if presentation.PredictionGeometry != nil && len(was.eyes) > 0 && was.eyes[0].key.opacity.prediction == presentation.PredictionGeometry {
			presentation.PredictionGeometry = nil
			presentation.ReusePredictionGeometry = true
		}
		for i, eye := range v.eyes {
			if was.eyes[i] == eye {
				continue
			}
			if presentation.MaskChanges == nil {
				presentation.MaskChanges = map[int][]ScenePoint{}
			}
			presentation.MaskChanges[i] = eye.contour
		}
	}
	p.delivery++
	message := map[string]any{
		"type": "visionPatch", "sceneId": scene.ID, "revision": scene.Revision, "delivery": p.delivery,
		"vision": presentation, "tokens": upsertTokens, "elements": upsertElements,
		"actionDoors":   projectActionDoors(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p)),
		"actionHints":   projectActionHints(ss, scene, floorID, p.region, v, peerUsesPlayerProjection(p)),
		"removedTokens": removedTokens, "removedElements": removedElements, "assets": assets,
		"characterDisplays": characterDisplaysForViewer(ss, registry, upsertTokens, p.member, p.playerPreview),
		"initiative":        projectInitiativeForPeer(ss, scene, p, peerUsesPlayerProjection(p), v),
		"areas":             trackAreaContours(p, projectAreas(ss, scene, peerUsesPlayerProjection(p), floorID, p.region, v), true),
	}
	message["visionDiagnostic"] = map[string]float64{"visionMs": visionMs, "buildMs": v.buildMs, "prepareMs": float64(time.Since(started).Microseconds()) / 1000}
	s.send(p, message)
	return true
}

func projectInitiativeForPeer(ss *Session, scene *Scene, p *peer, player bool, v *peerVision) initiativeView {
	out := projectInitiative(ss, scene, player)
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
	gm := memberIsGM(p.member)
	if !gm && c.VisionMode != visionSelected && c.VisionMode != visionUnion ||
		gm && (p.playerPreview || c.VisionMode != visionFull && c.VisionMode != visionSelected && c.VisionMode != visionNone) {
		return
	}
	p.visionMode = c.VisionMode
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
	if !includeTokens || !isCharacterArtworkAsset(ss.Assets[assetID]) {
		return false
	}
	if p == nil {
		return avatarAssetVisibleTo(ss, member, assetID)
	}
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	for id := range p.visionTokens {
		t := scene.Tokens[id]
		if !t.Hidden && (visionOwnToken(p, t) || tokenInVision(p, scene, view, t)) &&
			presentToken(ss, registry, t).Asset == assetID {
			return true
		}
	}
	return !memberIsGM(member) && avatarAssetVisibleTo(ss, member, assetID)
}
