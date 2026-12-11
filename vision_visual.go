package main

import (
	"encoding/json"
	"net/http"
)

// Campaign presentation settings and authoritative vision geometry.
// Animation durations never change the cost or legality of movement.
type VisionVisualSettings struct {
	SoftEdges     bool    `json:"softEdges"`
	RevealMS      int     `json:"revealMs"`
	AngleOverride int     `json:"angleOverride"`
	CombatMoveMS  int     `json:"combatMoveMs"`
	EntityFade    bool    `json:"entityFade"`
	ShapeMode     int     `json:"shapeMode"`
	NearRadius    float64 `json:"nearRadius"`
	ShapeOffset   float64 `json:"shapeOffset"`
}

func visionVisualSettings(ss *Session) VisionVisualSettings {
	if ss.VisionVisual != nil {
		v := *ss.VisionVisual
		if v.ShapeMode == 0 {
			v.ShapeMode, v.NearRadius, v.ShapeOffset = 1, 1.6, 1
		}
		return v
	}
	return VisionVisualSettings{SoftEdges: true, RevealMS: 0, CombatMoveMS: 500, EntityFade: true, ShapeMode: 1, NearRadius: 1.6, ShapeOffset: 1}
}

func (s *Server) setVisionVisual(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SoftEdges     *bool    `json:"softEdges"`
		RevealMS      *int     `json:"revealMs"`
		AngleOverride *int     `json:"angleOverride"`
		CombatMoveMS  *int     `json:"combatMoveMs"`
		EntityFade    *bool    `json:"entityFade"`
		ShapeMode     *int     `json:"shapeMode"`
		NearRadius    *float64 `json:"nearRadius"`
		ShapeOffset   *float64 `json:"shapeOffset"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || req.SoftEdges == nil || req.RevealMS == nil || req.AngleOverride == nil || req.CombatMoveMS == nil || req.EntityFade == nil || req.ShapeMode == nil || req.NearRadius == nil || req.ShapeOffset == nil || !validVisionShape(*req.ShapeMode) || *req.NearRadius < 0 || *req.NearRadius > 4 || *req.ShapeOffset < 0 || *req.ShapeOffset > 1 || *req.RevealMS < 0 || *req.RevealMS > 2000 || *req.AngleOverride < 0 || *req.AngleOverride > 360 || *req.CombatMoveMS < 0 || *req.CombatMoveMS > 3000 {
		fail(w, 400, "Некорректные настройки отображения FOV")
		return
	}
	next := VisionVisualSettings{SoftEdges: *req.SoftEdges, RevealMS: *req.RevealMS, AngleOverride: *req.AngleOverride, CombatMoveMS: *req.CombatMoveMS, EntityFade: *req.EntityFade, ShapeMode: *req.ShapeMode, NearRadius: *req.NearRadius, ShapeOffset: *req.ShapeOffset}
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, m := s.auth(r)
	if ss == nil || !memberIsGM(m) {
		fail(w, 403, "Нужны права ведущего")
		return
	}
	if visionVisualSettings(ss) == next {
		reply(w, map[string]any{"visionVisual": next, "campaignRevision": ss.CampaignRevision})
		return
	}
	previous := visionVisualSettings(ss)
	geometryChanged := previous.AngleOverride != next.AngleOverride || previous.shapeConfig() != next.shapeConfig()
	old, rev, dirty := ss.VisionVisual, ss.CampaignRevision, s.dirty
	ss.VisionVisual = &next
	ss.CampaignRevision++
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		ss.VisionVisual, ss.CampaignRevision, s.dirty = old, rev, dirty
		fail(w, 500, "Ошибка сохранения")
		return
	}
	for p := range s.peers {
		if p.session == ss.ID {
			s.send(p, map[string]any{"type": "visionVisualChanged", "visionVisual": next, "campaignRevision": ss.CampaignRevision})
		}
	}
	if geometryChanged {
		s.publishVisionCharacters(ss, nil)
	}
	reply(w, map[string]any{"visionVisual": next, "campaignRevision": ss.CampaignRevision})
}

func validVisionShape(mode int) bool { return mode == 1 || mode >= 3 && mode <= 7 }
