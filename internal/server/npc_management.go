package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

type npcEdit struct {
	IgnoreTraffic *bool                 `json:"ignoreTraffic,omitempty"`
	Group         string                `json:"group,omitempty"`
	Name          string                `json:"name,omitempty"`
	AddGroups     []string              `json:"addGroups,omitempty"`
	RemoveGroups  []string              `json:"removeGroups,omitempty"`
	Temporary     *npcTemporarySettings `json:"temporary,omitempty"`
	EditorSession string                `json:"editorSession,omitempty"`
	SpeedScale    float64               `json:"speedScale,omitempty"`
	Operation     string                `json:"operation"`
	IDs           []string              `json:"ids,omitempty"`
	Settings      json.RawMessage       `json:"settings,omitempty"`
	Value         bool                  `json:"value,omitempty"`
	Zone          *npcZone              `json:"zone,omitempty"`
	ZoneID        string                `json:"zoneId,omitempty"`
}

// Expand before checkpointing or digesting a command. Invalid blocks
// must never turn into a partial selection.
func (e *npcEdit) UnmarshalJSON(data []byte) error {
	type plain npcEdit
	var wire struct {
		plain
		Packed []byte `json:"packedIds"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Packed != nil {
		if len(wire.IDs) != 0 || len(wire.Packed)%16 != 0 || len(wire.Packed) > 16*maxNPCRoutesPerScene {
			return fmt.Errorf("некорректная группа NPC")
		}
		for len(wire.Packed) > 0 {
			wire.IDs = append(wire.IDs, hex.EncodeToString(wire.Packed[:16]))
			wire.Packed = wire.Packed[16:]
		}
	}
	*e = npcEdit(wire.plain)
	return nil
}

func validNPCSeconds(lo, hi int) bool { return lo >= 1 && lo <= hi && hi <= 86400 }
func validNPCZone(z npcZone) bool {
	if !z.Mask.valid() || !geom.ValidNumber(z.Bounds.Left) || !geom.ValidNumber(z.Bounds.Top) || !geom.ValidNumber(z.Bounds.Right) || !geom.ValidNumber(z.Bounds.Bottom) {
		return false
	}
	if defs.ValidateID(z.ID) != nil || defs.ValidateID(z.Name) != nil || z.Floor == "" || !z.Bounds.valid() || z.Weight < 0 || z.Weight > 1000 ||
		!(z.StayMin == 0 && z.StayMax == 0 || validNPCSeconds(z.StayMin, z.StayMax)) ||
		z.Activity != "stay" && z.Activity != "wander" || len(z.Groups) > 32 {
		return false
	}
	for _, g := range z.Groups {
		if !validNPCGroup(g) {
			return false
		}
	}
	return true
}

func (b *npcBehavior) validate() error {
	if b == nil {
		return nil
	}
	cfg := b.temporarySettings()
	if cfg.Count < 1 || cfg.Count > 64 || cfg.Weight < 0 || cfg.Weight > 1000 || !validNPCSeconds(cfg.Min, cfg.Max) {
		return fmt.Errorf("Проверьте параметры временных мест")
	}
	if !validNPCGroups(b.Groups, 512) {
		return fmt.Errorf("Проверьте названия и число групп сцены (до 512)")
	}
	if b.SpeedScale != 0 && !(b.SpeedScale >= .1 && b.SpeedScale <= 10) {
		return fmt.Errorf("Множитель скорости должен быть от 0,1 до 10")
	}
	if len(b.Actors) > maxNPCRoutesPerScene || len(b.Zones) > 128 {
		return fmt.Errorf("Слишком много NPC или зон интереса")
	}
	for id, z := range b.Zones {
		if id != z.ID || !validNPCZone(z) {
			return fmt.Errorf("Проверьте границы, название, группы и время зоны")
		}
	}
	for id, a := range b.Actors {
		p := a.Settings
		lo, hi := p.speedRange()
		if !(lo >= 1 && lo <= hi && hi <= 4 && math.Round(lo*10) == lo*10 && math.Round(hi*10) == hi*10) {
			return fmt.Errorf("Укажите множители скорости от 1 до 4 с шагом 0,1. Минимум не может превышать максимум")
		}
		if !(p.PanicRadius >= 0 && p.PanicRadius <= 10000) {
			return fmt.Errorf("Радиус паники должен быть от 0 до 10 000")
		}
		if id == "" || a.Character == "" || a.ResumeAt < 0 || a.ResumeAt > defs.MaxSafeInteger ||
			!(p.Speed >= .001 && p.Speed <= 10000) || !validNPCSeconds(p.WaitMin, p.WaitMax) || !validNPCSeconds(p.StayMin, p.StayMax) ||
			p.Visit < 0 || p.Visit > 1000 || p.Wander < 0 || p.Wander > 1000 || p.Wait < 0 || p.Wait > 1000 || p.Visit+p.Wander+p.Wait == 0 ||
			p.Resume < 0 || p.Resume > 86400 || p.Gaze != "travel" && p.Gaze != "fixed" && p.Gaze != "random" || !validLookAngle(&p.Angle) ||
			p.Group != "" && (!validNPCGroup(p.Group) || len(p.Groups) > 0) || !validNPCGroups(p.Groups, 32) || len(p.Places) > 128 {
			return fmt.Errorf("Проверьте скорость, интервалы, веса занятий и направление NPC")
		}
		if p.Territory != "" && b.Zones[p.Territory].ID == "" {
			return fmt.Errorf("Сначала снимите ограничение территории у NPC")
		}
		seen := map[string]bool{}
		for _, place := range p.Places {
			if seen[place] || b.Zones[place].ID == "" {
				return fmt.Errorf("Некорректный набор мест NPC")
			}
			seen[place] = true
		}
	}
	return nil
}

// Validate and build a replacement before changing either the durable intent
// or the heap. Only explicitly supplied fields overwrite a group member.
func (scene *Scene) editNPCs(ss *Session, e *npcEdit) (*npcBehavior, map[string]bool, error) {
	b := &npcBehavior{Automatic: true, Actors: map[string]npcActor{}, Zones: map[string]npcZone{}}
	if old := scene.NPCBehavior; old != nil {
		b.IgnoreTraffic = old.IgnoreTraffic
		b.Automatic, b.Editing, b.Paused = old.Automatic, old.Editing, old.Paused
		b.SpeedScale, b.Temporary, b.Groups = old.SpeedScale, old.Temporary, old.groupNames()
		maps.Copy(b.Actors, old.Actors)
		maps.Copy(b.Zones, old.Zones)
	}
	reset := map[string]bool{}
	switch e.Operation {
	case "traffic":
		b.IgnoreTraffic = !e.Value
	case "configure":
		if e.SpeedScale == 0 || e.Temporary == nil {
			return nil, nil, fmt.Errorf("Не заданы настройки симуляции")
		}
		if e.IgnoreTraffic != nil {
			b.IgnoreTraffic = *e.IgnoreTraffic
		}
		b.Automatic, b.SpeedScale, b.Temporary = e.Value, e.SpeedScale, e.Temporary
	case "renameGroup":
		if err := b.renameGroup(e.Group, e.Name); err != nil {
			return nil, nil, err
		}
	case "speed":
		if e.SpeedScale == 0 {
			return nil, nil, fmt.Errorf("Укажите множитель скорости")
		}
		b.SpeedScale = e.SpeedScale
	case "pauseScene":
		b.Paused = e.Value
	case "editScene":
		b.Editing = e.Value
	case "automatic":
		b.Automatic = e.Value
	case "zone":
		z := e.Zone
		if z == nil || !validNPCZone(*z) || scene.Floors[z.Floor].ID == "" {
			return nil, nil, fmt.Errorf("Некорректная зона интереса")
		}
		old := b.Zones[z.ID]
		if old.ID != "" && old.Floor != z.Floor {
			return nil, nil, fmt.Errorf("Этаж зоны изменился")
		}
		b.Zones[z.ID] = *z
		for id, a := range b.Actors {
			if a.Settings.Territory == z.ID && (old.Bounds != z.Bounds || !bytes.Equal(old.Mask, z.Mask)) {
				reset[id] = true
			}
		}
	case "deleteZone":
		if b.Zones[e.ZoneID].ID == "" {
			return nil, nil, fmt.Errorf("Зона уже удалена")
		}
		delete(b.Zones, e.ZoneID)
		for id, a := range b.Actors {
			if slices.Contains(a.Settings.Places, e.ZoneID) {
				a.Settings.Places = slices.DeleteFunc(slices.Clone(a.Settings.Places), func(v string) bool { return v == e.ZoneID })
				b.Actors[id] = a
			}
		}
	case "createGroup", "enable", "disable", "pause", "resume", "settings":
		if e.Operation == "createGroup" {
			if !validNPCGroup(e.Name) || slices.Contains(b.Groups, e.Name) {
				return nil, nil, fmt.Errorf("Недопустимое или занятое название группы")
			}
			b.Groups = append(b.Groups, e.Name)
		}
		if !validNPCGroups(e.AddGroups, 32) || !validNPCGroups(e.RemoveGroups, 512) {
			return nil, nil, fmt.Errorf("Некорректное изменение групп")
		}
		if len(e.IDs) == 0 && e.Operation != "createGroup" || len(e.IDs) > maxNPCRoutesPerScene {
			return nil, nil, fmt.Errorf("Выберите от 1 до 512 NPC")
		}
		for _, id := range e.IDs {
			t := scene.Tokens[id]
			if t.ID == "" || t.CharacterInstanceID == "" || !ss.auraNPC(t) {
				return nil, nil, fmt.Errorf("В группе есть недоступный персонаж")
			}
			a := b.Actors[id]
			if a.Character != t.CharacterInstanceID {
				a = npcActor{Character: t.CharacterInstanceID, Settings: defaultNPCSettings()}
			}
			switch e.Operation {
			case "createGroup":
				a.Settings.editGroups([]string{e.Name}, nil)
			case "settings":
				// Unmarshalling into a non-nil slice may reuse the saved backing array.
				old := a.Settings
				a.Settings.SpeedMin, a.Settings.SpeedMax = old.speedRange()
				a.Settings.Places = slices.Clone(old.Places)
				a.Settings.Groups = slices.Clone(old.Groups)
				decoder := json.NewDecoder(bytes.NewReader(e.Settings))
				decoder.DisallowUnknownFields()
				if decoder.Decode(&a.Settings) != nil || a.Settings.SpeedMin == 0 || a.Settings.SpeedMax == 0 {
					return nil, nil, fmt.Errorf("Некорректные поля поведения NPC")
				}
				if a.Settings.Group != old.Group {
					a.Settings.Groups = nil
				} else if !slices.Equal(a.Settings.Groups, old.Groups) {
					a.Settings.Group = ""
				}
				if len(e.AddGroups)+len(e.RemoveGroups) > 0 {
					a.Settings.editGroups(e.AddGroups, e.RemoveGroups)
				}
				if a.Settings.Territory != "" && b.Zones[a.Settings.Territory].Floor != t.FloorID {
					return nil, nil, fmt.Errorf("Территория на другом этаже")
				}
				for _, zone := range a.Settings.Places {
					if b.Zones[zone].Floor != t.FloorID {
						return nil, nil, fmt.Errorf("Место на другом этаже")
					}
				}
				stopPanic := a.Settings.PanicRadius == 0 && scene.NPCOrders[id].Activity == "flee"
				if old.Territory != a.Settings.Territory || old.Speed != a.Settings.Speed || stopPanic {
					reset[id] = true
				}
			case "pause":
				a.Manual, a.ResumeAt = true, 0
				reset[id] = true
			case "disable":
				a.Enabled, a.Manual, a.ResumeAt = false, false, 0
				reset[id] = true
			case "resume", "enable":
				if !a.Enabled || e.Operation == "resume" {
					reset[id] = true
					a.Enabled, a.Manual, a.ResumeAt = true, false, 0
				}
			}
			if !a.Enabled || a.Manual || a.Settings.PanicRadius == 0 {
				a.fear = nil
			}
			b.Actors[id] = a
		}
	default:
		return nil, nil, fmt.Errorf("Неизвестная настройка NPC")
	}
	b.Groups = b.groupNames()
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return b, reset, nil
}

func (s *Server) commitNPCEdit(ss *Session, scene *Scene, e *npcEdit, reset map[string]bool, at time.Time) {
	if ss.sim != nil {
		ss.sim.npcRefs = nil
	}
	if e.Operation == "traffic" {
		// A routing preference applies at the next decision. Keep live orders,
		// speed checkpoints and temporary destinations intact.
		s.markNPCAdmin(scene, "")
		return
	}
	if e.Operation == "configure" {
		scene.npcPlaces = nil
		s.cancelNPCDecision(scene, "")
		s.markNPCPlaces(scene)
	}
	if e.Operation == "settings" || e.Operation == "createGroup" {
		for _, id := range e.IDs {
			if pending := scene.npcPending[id]; pending != nil && (pending.retryLevel > 0 || pending.threat != nil && scene.npcActor(id).Settings.PanicRadius == 0) {
				s.cancelNPCDecision(scene, id)
			}
		}
	} else if e.Operation == "zone" || e.Operation == "deleteZone" || e.Operation == "automatic" {
		for id, pending := range scene.npcPending {
			if pending.retryLevel > 0 {
				s.cancelNPCDecision(scene, id)
			}
		}
	}
	if (e.Operation == "enable" || e.Operation == "resume" || e.Operation == "pauseScene" || e.Operation == "editScene") && scene.npcPause(ss) == "" {
		scene.prepareNPCNavigation(ss)
	}
	for id := range reset {
		s.deferNPCWait(ss, scene, id)
		s.cancelNPCDecision(scene, id)
		if r := scene.npcRoutes[id]; r != nil {
			s.closeNPC(r)
		}
	}
	if e.Operation == "speed" || e.Operation == "configure" {
		// The checkpoint already advanced each pose and reduced remaining
		// wait/turn times. Geometry and destinations are unchanged.
		for _, id := range defs.SortedIDs(scene.npcRoutes) {
			if r := scene.npcRoutes[id]; r != nil && r.index >= 0 {
				s.planNPC(r, at, false)
			}
		}
	}
	if e.Operation == "pauseScene" || e.Operation == "editScene" {
		if scene.npcPause(ss) != "" {
			for id := range scene.npcPending {
				s.cancelNPCDecision(scene, id)
			}
			for _, r := range scene.npcRoutes {
				s.requestNPCPath(r, at)
			}
		} else {
			for id, r := range scene.npcRoutes {
				if scene.NPCOrders[id].Activity != "" {
					s.deferNPCPath(r)
				} else {
					s.requestNPCPath(r, at)
				}
			}
		}
	}
	s.syncNPCBehavior(ss, scene, at)
	s.markNPCAdmin(scene, "")
}

// Preserve the intention, but discard all time-dependent work. Rebuilding
// hundreds of paths belongs on the staggered decision queue.
func (s *Server) deferNPCPath(r *npcRoute) {
	s.unscheduleNPC(r)
	delete(r.scene.npcRoutes, r.tokenID)
	s.changeNPCPlan(r)
}

func (s *Server) syncNPCBehavior(ss *Session, scene *Scene, at time.Time) {
	if ss.sceneMode(scene.ID) == frozenTime && ss.Scenes[scene.ID] == scene {
		return
	}
	b := scene.NPCBehavior
	if b == nil {
		return
	}
	if ss.Scenes[scene.ID] != scene {
		for id := range scene.npcPending {
			s.cancelNPCDecision(scene, id)
		}
		return
	}
	slot := 0
	for _, id := range defs.SortedIDs(b.Actors) {
		a, t := b.Actors[id], scene.Tokens[id]
		if t.ID == "" || a.Character != t.CharacterInstanceID || !ss.auraNPC(t) {
			delete(b.Actors, id)
			if ss.sim != nil {
				delete(ss.sim.npcRefs, a.Character)
			}
			s.deferNPCWait(ss, scene, id)
			s.cancelNPCDecision(scene, id)
			if r := scene.npcRoutes[id]; r != nil {
				s.closeNPC(r)
			}
			delete(scene.NPCOrders, id)
			s.markNPCAdmin(scene, "")
			s.dirty = true
			s.markTokenPose(ss, scene, id)
			continue
		}
		// Floor-local assignments cannot follow a transition. Require the GM
		// to resume explicitly before moving without the old hard boundary.
		foreign := func(zone string) bool { return b.Zones[zone].Floor != t.FloorID }
		if a.Settings.Territory != "" && foreign(a.Settings.Territory) || slices.ContainsFunc(a.Settings.Places, foreign) {
			if a.Settings.Territory != "" && foreign(a.Settings.Territory) {
				a.Settings.Territory = ""
			}
			a.Settings.Places = slices.DeleteFunc(slices.Clone(a.Settings.Places), foreign)
			a.Manual, a.ResumeAt, a.fear = a.Enabled, 0, nil
			b.Actors[id] = a
			s.deferNPCWait(ss, scene, id)
			s.cancelNPCDecision(scene, id)
			if r := scene.npcRoutes[id]; r != nil {
				s.closeNPC(r)
			}
			delete(scene.NPCOrders, id)
			s.dirty = true
			s.markTokenPose(ss, scene, id)
			s.markNPCAdmin(scene, "")
			continue
		}
		if !a.Enabled {
			continue
		}
		if ss.tokenStateBlockError(t) != nil {
			s.cancelNPCDecision(scene, id)
			if r := scene.npcRoutes[id]; r != nil {
				s.closeNPC(r)
			}
			delete(scene.NPCOrders, id)
			s.markNPCAdmin(scene, id)
			continue
		}
		if pending := scene.npcPending[id]; pending != nil && pending.retryLevel > 0 && pending.geometry != npcGeometry(ss, scene, t.FloorID) {
			s.cancelNPCDecision(scene, id)
		}
		if scene.npcPending[id] != nil || scene.npcRoutes[id] != nil || a.Manual && a.ResumeAt == 0 || scene.npcPause(ss) != "" {
			continue
		}
		slot++
		s.scheduleNPCDecision(ss, scene, id, at.Add(time.Duration(slot)*15*time.Millisecond), "")
	}
	s.updateNPCPlaces(ss, scene, at, false)
}

// Manual input is staged alongside the pose before an immediate save.
// A repeated sample extends only the optional release deadline.
func (scene *Scene) stageNPCManual(id string, at time.Time, delayed bool) func() {
	a := scene.npcActor(id)
	if !a.Enabled {
		return nil
	}
	old := a
	order, ok := scene.NPCOrders[id]
	delete(scene.NPCOrders, id)
	a.Manual, a.ResumeAt, a.fear = true, 0, nil
	if delayed && a.Settings.Resume > 0 && (!old.Manual || old.ResumeAt > 0) {
		base := at.UnixMilli()
		if !scene.gameAnchor.IsZero() {
			base = scene.gameMS(at)
		}
		a.ResumeAt = base + int64(a.Settings.Resume)*1000
	}
	scene.NPCBehavior.Actors[id] = a
	return func() {
		scene.NPCBehavior.Actors[id] = old
		if ok {
			scene.NPCOrders[id] = order
		}
	}
}

func (s *Server) manualNPC(ss *Session, scene *Scene, id string, at time.Time) {
	s.cancelNPCDecision(scene, id)
	if route := scene.npcRoutes[id]; route != nil {
		s.closeNPC(route)
	}
	if a := scene.npcActor(id); a.Enabled {
		s.deferNPCWait(ss, scene, id)
		s.markNPCAdmin(scene, id)
		s.scheduleNPCDecision(ss, scene, id, at, "")
	}
}
