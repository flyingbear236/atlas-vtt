package main

import (
	"encoding/json"
	"net/http"
)

// Campaign presentation settings and an optional authoritative lens override.
// Animation durations never change the cost or legality of movement.
type VisionVisualSettings struct {
	SoftEdges     bool `json:"softEdges"`
	RevealMS      int  `json:"revealMs"`
	AngleOverride int  `json:"angleOverride"`
	CombatMoveMS  int  `json:"combatMoveMs"`
	EntityFade    bool `json:"entityFade"`
}

func visionVisualSettings(ss *Session) VisionVisualSettings {
	if ss.VisionVisual != nil {
		return *ss.VisionVisual
	}
	return VisionVisualSettings{SoftEdges: true, RevealMS: 0, CombatMoveMS: 500, EntityFade: true}
}

func (s *Server) setVisionVisual(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SoftEdges     *bool `json:"softEdges"`
		RevealMS      *int  `json:"revealMs"`
		AngleOverride *int  `json:"angleOverride"`
		CombatMoveMS  *int  `json:"combatMoveMs"`
		EntityFade    *bool `json:"entityFade"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || req.SoftEdges == nil || req.RevealMS == nil || req.AngleOverride == nil || req.CombatMoveMS == nil || req.EntityFade == nil || *req.RevealMS < 0 || *req.RevealMS > 2000 || *req.AngleOverride < 0 || *req.AngleOverride > 360 || *req.CombatMoveMS < 0 || *req.CombatMoveMS > 3000 {
		fail(w, 400, "Некорректные настройки отображения FOV")
		return
	}
	next := VisionVisualSettings{SoftEdges: *req.SoftEdges, RevealMS: *req.RevealMS, AngleOverride: *req.AngleOverride, CombatMoveMS: *req.CombatMoveMS, EntityFade: *req.EntityFade}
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
	angleChanged := visionVisualSettings(ss).AngleOverride != next.AngleOverride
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
	if angleChanged {
		s.publishVisionCharacters(ss, nil)
	}
	reply(w, map[string]any{"visionVisual": next, "campaignRevision": ss.CampaignRevision})
}
