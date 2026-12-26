package server

import (
	"maps"

	"planar/internal/vision"
)

// Cones are a presentation subscription. They never add observers to peerVision.
// Poses travel in the existing token stream, including combat and NPC playback.
type coneLens struct {
	Angle       float64 `json:"angle"`
	Radius      float64 `json:"radius"`
	ShapeMode   int     `json:"shapeMode"`
	NearRadius  float64 `json:"nearRadius"`
	ShapeOffset float64 `json:"shapeOffset"`
	characterID string
	size        float64
}

type coneSubscription struct {
	lenses   map[string]coneLens
	geometry *visionPredictionGeometry
	key      coneLensKey
}

// peerVision may update its revisions in place when the observer's own
// eyes did not change. Snapshot the inputs independently for other lenses.
type coneLensKey struct {
	characterRevision, registryRevision uint64
	angleOverride                       int
	shape                               vision.ShapeConfig
	scale                               float64
}

func conesAllowed(ss *Session, p *peer) bool {
	return !peerUsesPlayerProjection(p) || !visionVisualSettings(ss).PlayerConesDisabled
}

func (key coneLensKey) lens(ss *Session, t Token) coneLens {
	lens := resolveVisionLens(ss, t.CharacterInstanceID)
	shape := key.shape.World(t.Size)
	return coneLens{lens.angle, min(maxVisionWorldRadius, lens.meters/key.scale), shape.Mode, shape.Near, shape.Offset, t.CharacterInstanceID, t.Size}
}

func coneKey(ss *Session, scene *Scene) coneLensKey {
	visual := visionVisualSettings(ss)
	return coneLensKey{ss.CharacterRevision, ss.RegistryRevision, visual.AngleOverride, visual.ShapeConfig(), scene.MapTools.Calibration.MetersPerUnit}
}

// Use the ownership index and the already authorized set of loaded tokens.
// Even the initial subscription needs no scan of NPCs or extra visibility queries.
func (p *peer) coneUpdate(ss *Session, scene *Scene, full bool) map[string]any {
	prev, v := p.cones, p.visionSent
	if prev == nil || v == nil || v.scene != scene || !conesAllowed(ss, p) {
		return nil
	}
	player := peerUsesPlayerProjection(p)
	key := coneKey(ss, scene)
	next := &coneSubscription{key: key, lenses: make(map[string]coneLens)}
	add := func(id string) {
		t, ok := p.visionTokens[id]
		if !ok || t.CharacterInstanceID == "" || tokenFloorID(scene, t) != v.floorID || key.scale <= 0 ||
			player && (t.Hidden || visionOwnToken(p, t)) {
			return
		}
		if _, ok := next.lenses[id]; ok {
			return
		}
		if cached, ok := prev.lenses[id]; ok && prev.key == key && cached.characterID == t.CharacterInstanceID && cached.size == t.Size {
			next.lenses[id] = cached
			return
		}
		next.lenses[id] = key.lens(ss, t)
	}
	if !player && p.activeTokenID != "" {
		add(p.activeTokenID)
	}
	for owner, ids := range scene.ensureRuntime().ownedTokens {
		m := ss.Members[owner]
		if m == nil || m.Revoked || memberIsGM(m) {
			continue
		}
		for id := range ids {
			add(id)
		}
	}
	// Players use only the ordinary prediction geometry or their authorized masks.
	if !player && len(next.lenses) > 0 {
		next.geometry = scene.opacityGeometry(v.floorID, ss.Ruleset.obstaclePlan).prediction
	}
	p.cones = next
	if !full && prev.geometry == next.geometry && maps.Equal(prev.lenses, next.lenses) {
		return nil
	}
	view := map[string]any{"floorId": v.floorID, "lenses": next.lenses}
	if !full && next.geometry != nil && next.geometry == prev.geometry {
		view["reuseGeometry"] = true
	} else if next.geometry != nil {
		view["geometry"] = next.geometry
	}
	return view
}

func (s *Server) sendConeUpdate(ss *Session, scene *Scene, p *peer, full bool) {
	if view := p.coneUpdate(ss, scene, full); view != nil {
		s.send(p, map[string]any{"type": "visionCones", "sceneId": scene.ID, "visionCones": view})
	}
}
