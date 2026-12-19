package server

import (
	"maps"
	"slices"
	"strings"

	geom "planar/internal/geometry"
)

// Keep extra measurements out of high-frequency roster patches.
type npcWork struct {
	npcMeasurements                                                     `json:"-"`
	Decisions, Retries, Searches, GraphBuilds, EdgeChecks, SeedAttempts uint64
	AuraPairs, AuraContacts, SightSchedules, PlanMessages, PlanEntries  uint64
}
type npcStatus struct {
	Activity string            `json:"activity,omitempty"`
	Stop     string            `json:"stop,omitempty"`
	Goal     *geom.ScenePoint  `json:"goal,omitempty"`
	Path     []geom.ScenePoint `json:"path,omitempty"`
	Manual   bool              `json:"manual"`
	ResumeAt int64             `json:"resumeAt,omitempty"`
}

func (scene *Scene) npcStatus(ss *Session, id string) npcStatus {
	a, r, t := scene.npcActor(id), scene.npcRoutes[id], scene.Tokens[id]
	status := npcStatus{Manual: a.Manual, ResumeAt: a.ResumeAt}
	if t.ID == "" || !a.Enabled && r == nil {
		return status
	}
	var stops []string
	if scene.wallEditors > 0 {
		stops = append(stops, wallEditPause)
	}
	if scene.ID == ss.CombatSceneID {
		stops = append(stops, "Бой")
	}
	if b := scene.NPCBehavior; b != nil {
		if b.Paused {
			stops = append(stops, "Пауза сцены")
		}
		if b.Editing {
			stops = append(stops, "Правка карты")
		}
	}
	if a.Manual && (r == nil || r.index < 0) {
		reason := "Ручная пауза"
		if a.ResumeAt > 0 {
			reason = "Ожидание после перехвата"
		}
		stops = append(stops, reason)
	}
	if err := ss.tokenStateBlockError(t); err != nil {
		stops = append(stops, err.Error())
	}
	if pending := scene.npcPending[id]; pending != nil {
		if pending.reason != "" {
			stops = append(stops, pending.reason+" · повтор позже")
		}
		status.Activity = "Подготовка маршрута"
	}
	if r != nil {
		if r.index >= 0 {
			order := scene.NPCOrders[id]
			status.Goal = &order.Goal.Point
			status.Path = slices.Clone(r.path)
			switch {
			case order.Activity == "flee" && r.step.phase == "move":
				status.Activity = "Побег"
			case order.Activity == "flee":
				status.Activity = "Ожидание после испуга"
			case r.step.phase == "turn":
				status.Activity = "Поворот"
			case r.step.phase == "wait" && order.Activity == "visit":
				status.Activity = "Пребывание"
			case r.step.phase == "wait":
				status.Activity = "Ожидание"
			case order.Activity == "wander":
				status.Activity = "Прогулка"
			default:
				status.Activity = "В пути"
			}
			if order.Zone != "" && scene.NPCBehavior != nil {
				if name := scene.NPCBehavior.Zones[order.Zone].Name; name != "" {
					status.Activity += " · " + name
				}
			}
		} else if r.reason != "" && r.reason != scene.npcPause(ss) {
			stops = append(stops, r.reason)
		}
	}
	status.Stop = strings.Join(stops, " · ")
	return status
}

// Never expose settings or future targets in player/preview projections.
// Only a configuration edit or a snapshot needs a copy of the roster.
func (scene *Scene) npcAdminView(ss *Session, changed map[string]bool) map[string]any {
	result := map[string]any{"work": scene.npcWork, "scheduled": len(scene.npcPending), "routes": len(scene.npcRoutes)}
	statuses := map[string]npcStatus{}
	if changed == nil || changed[""] {
		b := npcBehavior{Automatic: true}
		if scene.NPCBehavior != nil {
			b = *scene.NPCBehavior
			b.Actors = maps.Clone(b.Actors)
			b.Zones = maps.Clone(b.Zones)
		}
		result["config"] = b
		result["defaults"] = defaultNPCSettings()
		for id := range b.Actors {
			statuses[id] = scene.npcStatus(ss, id)
		}
		for id := range scene.npcRoutes {
			if _, ok := statuses[id]; !ok {
				statuses[id] = scene.npcStatus(ss, id)
			}
		}
	} else {
		for id := range changed {
			if id != "" {
				statuses[id] = scene.npcStatus(ss, id)
			}
		}
	}
	if _, refresh := changed[""]; changed == nil || refresh {
		places := []npcZone{}
		for _, group := range scene.npcPlaces {
			places = append(places, group.zones...)
		}
		result["temporary"] = places
	}
	result["statuses"] = statuses
	return result
}
func (s *Server) markNPCPlaces(scene *Scene) {
	if _, ok := s.npcAdminDirty[scene][""]; ok {
		return
	}
	s.markNPCAdmin(scene, "")
	if s.npcAdminDirty[scene] != nil {
		s.npcAdminDirty[scene][""] = false
	}
}
func (s *Server) markNPCAdmin(scene *Scene, id string) {
	if len(s.peers) == 0 {
		return
	}
	if s.npcAdminDirty == nil {
		s.npcAdminDirty = map[*Scene]map[string]bool{}
	}
	if s.npcAdminDirty[scene] == nil {
		s.npcAdminDirty[scene] = map[string]bool{}
	}
	s.npcAdminDirty[scene][id] = true
}
func (s *Server) flushNPCAdmin() {
	if len(s.npcAdminDirty) == 0 {
		return
	}
	views := map[*Scene]map[string]any{}
	for p := range s.peers {
		ss := s.sessions[p.session]
		if ss == nil || !memberIsGM(p.member) || peerUsesPlayerProjection(p) {
			continue
		}
		scene := ss.Scenes[p.sceneID]
		if scene == nil || len(s.npcAdminDirty[scene]) == 0 || !sceneVisible(scene, p.member) {
			continue
		}
		if views[scene] == nil {
			views[scene] = scene.npcAdminView(ss, s.npcAdminDirty[scene])
		}
		p.delivery++
		s.sendNPCPacket(p, scene, map[string]any{"type": "npcAdmin", "sceneId": scene.ID, "revision": scene.Revision, "delivery": p.delivery, "npcAdmin": views[scene]})
	}
	clear(s.npcAdminDirty)
}
