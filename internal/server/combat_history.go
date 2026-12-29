package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

var errCombatCapacity = errors.New("Действие превышает лимит истории боя. Отмените ожидающий шаг или уменьшите объём действия")

type combatRequest struct {
	Epoch   string `json:"epoch"`
	ID      string `json:"id"`
	Version uint64 `json:"version"`
}

type combatStep struct {
	ChangeSet
	Label       string
	TurnAdvance bool `json:"turnAdvance,omitempty"`
	Size        int
}

type combatCorrection struct {
	ID     string    `json:"id"`
	Author string    `json:"author"`
	Redo   bool      `json:"redo"`
	At     time.Time `json:"at"`
}

// Only the header and changed roots are written on incremental commits.
// Steps are immutable. Replacing the header is reversible until SQLite commits.
type combatHistory struct {
	Scene, Epoch, Context, Open, Boundary string
	Entrance                              bool
	Version                               uint64
	Deadline                              time.Time
	Order                                 []string
	Cursor, Bytes                         int
	Corrections                           []combatCorrection
	Steps                                 map[string]*combatStep `json:"-"`
}

func newCombatHistory(scene string) *combatHistory {
	return &combatHistory{Scene: scene, Epoch: id(), Context: id(), Version: 1, Steps: map[string]*combatStep{}}
}

func (ss *Session) combatContext() string {
	if ss.battle == nil {
		return "initial"
	}
	return ss.battle.Context
}

func (h *combatHistory) top(redo bool) *combatStep {
	i := h.Cursor - 1
	if redo {
		i++
	}
	if i < 0 || i >= len(h.Order) {
		return nil
	}
	return h.Steps[h.Order[i]]
}

// A sheet can be opened from another map. Keep characters referenced by
// the encounter or one of its pending action frames locked.
func (ss *Session) independentSheetCommand(c Command) bool {
	switch c.Type {
	case "characterResourceCurrentSet", "characterResourceCurrentReset", "characterItemEquip",
		"characterItemRemove", "characterItemAdd", "characterTraitAdd", "characterTraitRemove",
		"characterEffectAdd", "characterEffectRemove", "characterTimedEffectRemove":
	default:
		return false
	}
	cid := c.CharacterID
	if cid == "" || c.SceneID == "" || ss.Scenes[c.SceneID] == nil || ss.sceneMode(c.SceneID) != realTime || ss.inBattle(cid) {
		return false
	}
	local := false
	for ref := range ss.characterReferences[cid] {
		if ref.SceneID == ss.CombatSceneID {
			return false
		}
		local = local || ref.SceneID == c.SceneID
	}
	for _, pending := range ss.PendingActions {
		if pending.SceneID != ss.CombatSceneID {
			continue
		}
		for frame := pending; frame != nil; frame = frame.Call.Child {
			req := frame.Request
			if req.CharacterID == cid || req.Target != nil && req.Target.CharacterID == cid {
				return false
			}
			if frame.Call == nil {
				break
			}
		}
	}
	return local
}

func (ss *Session) combatIssue(c Command) string {
	h := ss.battle
	stale := c.BattleContext != "" && c.BattleContext != ss.combatContext()
	if h != nil && h.Scene != "" && c.wireBytes > 0 && c.BattleContext == "" {
		switch c.Type {
		case "combatMove", "maneuverAnswer", "actionExecute", "prepareReaction", "cancelReaction", "initiativeUpdate", "areaCreate", "areaDelete", "areaGeometrySet", "visionDirection", "visionDirectionFinal", "final":
			stale = true
		default:
			stale = characterCommandType(c.Type)
		}
	}
	if stale {
		return "Состояние боя изменилось. Повторите действие"
	}
	if h == nil || h.Open == "" {
		return ""
	}
	// A prompt locks its encounter. Commands with their own validated
	// scene can continue on a different real-time map.
	if c.SceneID != "" && c.SceneID != h.Scene && ss.Scenes[c.SceneID] != nil && !ss.inBattle(c.CharacterID) {
		switch c.Type {
		case "move", "final", "visionDirection", "visionDirectionPreview", "visionDirectionFinal", "actionExecute", "areaCreate", "areaDelete", "areaGeometrySet":
			return ""
		}
		if ss.independentSheetCommand(c) {
			return ""
		}
	}
	if c.Type == "cancelledPosition" {
		return ""
	}
	if c.Type == "actionExecute" && c.ActionStep != nil && (c.ActionStep.ExecutionID == h.Open || h.Entrance && ss.PendingActions[c.ActionStep.ExecutionID] != nil) {
		return ""
	}
	if sc := ss.Scenes[h.Scene]; sc != nil && sc.Maneuver != nil && (c.SceneID == h.Scene || c.SceneID == "") && c.Type == "maneuverAnswer" {
		if !c.at.IsZero() && !ss.gameNow(h.Scene, c.at).Before(h.Deadline) {
			return "Истекло время ожидания реакции"
		}
		return ""
	}
	return "Сначала завершите ожидающее действие или реакцию"
}

func combatLabel(kind, op string) string {
	switch kind {
	case "combatMove", "move", "final", "maneuverAnswer":
		return "Манёвр"
	case "prepareReaction":
		return "Подготовка реакции"
	case "cancelReaction":
		return "Снятие подготовки"
	case "visionDirection", "visionDirectionFinal":
		return "Поворот"
	case "initiativeUpdate":
		if op == "next" {
			return "Передача хода"
		}
		return "Инициатива"
	case "areaCreate", "areaDelete", "areaGeometrySet":
		return "Область воздействия"
	case "actionExecute":
		return "Действие"
	case "characterResourceCurrentSet", "characterResourceCurrentReset":
		return "Изменение ресурса"
	default:
		return "Изменение персонажа"
	}
}

func (h *combatHistory) drop(ids []string) {
	for _, k := range ids {
		h.Bytes -= h.Steps[k].Size
		delete(h.Steps, k)
	}
}

// Both player commands and autonomous contacts must persist the same encounter
// header in the transaction that changes CombatSceneID.
func (ss *Session) transitionHistory(at time.Time) *combatHistory {
	h := newCombatHistory(ss.CombatSceneID)
	if ss.battle != nil {
		h.Corrections = ss.battle.Corrections
	}
	if sc := ss.Scenes[h.Scene]; sc != nil && sc.Maneuver != nil {
		h.Entrance = true
		h.Open = sc.Maneuver.ID
		h.Deadline = ss.gameNow(h.Scene, at).Add(actionStepLifetime)
	}
	return h
}

func (ss *Session) stageCombat(b *changeBuilder) error {
	c := &b.set
	if !b.game {
		return nil
	}
	if b.transition {
		h := ss.transitionHistory(time.Now())
		if h.Entrance {
			c.RootActionID, c.Progress = h.Open, "waiting"
		}
		ss.battle = h
		return nil
	}
	if ss.CombatSceneID == "" || c.SceneID != ss.CombatSceneID {
		return nil
	}
	sc := ss.Scenes[c.SceneID]
	previous := ss.battle
	if previous == nil || previous.Scene != sc.ID {
		previous = newCombatHistory(sc.ID)
		previous.Context = ss.combatContext()
	}
	waiting := sc.Maneuver != nil || c.Progress == "waiting"
	if sc.Maneuver != nil {
		c.RootActionID = sc.Maneuver.ID
		c.Progress = "waiting"
	}
	if previous.Open != "" {
		c.RootActionID = previous.Open
	}
	if previous.Entrance {
		h := *previous
		h.Version++
		if !waiting {
			h.Open = ""
			h.Entrance = false
			h.Deadline = time.Time{}
			for _, p := range ss.PendingActions {
				if p.SceneID == sc.ID {
					h.Open, h.Entrance, h.Deadline = p.ID, true, p.Deadline
					break
				}
			}
		}
		ss.battle = &h
		return nil
	}
	if c.RootActionID == "" {
		c.RootActionID = c.ID
	}
	root := c.RootActionID
	step := &combatStep{ChangeSet: *c, Label: combatLabel(c.Kind, b.operation)}
	switch c.Kind {
	case "initiativeUpdate":
		if b.operation == "next" {
			step.TurnAdvance = true
			step.Label = fmt.Sprintf("Передача хода · раунд %d", sc.Initiative.Round)
			if sc.Initiative.Rolling {
				step.Label = fmt.Sprintf("Броски инициативы перед раундом %d", sc.Initiative.Round)
			} else if t := sc.Tokens[sc.Initiative.Active]; t.Name != "" {
				step.Label += " · " + t.Name
			}
		}
	case "characterResourceCurrentSet", "characterResourceCurrentReset":
		for _, x := range c.Changes {
			if x.Key.Entity == "character" {
				step.Label = ss.CharacterInstances[x.Key.ID].Name + " · " + x.Key.Subkey
				break
			}
		}
	case "combatMove", "final", "visionDirection", "visionDirectionFinal":
		for _, x := range c.Changes {
			if x.Key.Entity == "token" {
				step.Label += " · " + sc.Tokens[x.Key.ID].Name
				break
			}
		}
	case "actionExecute":
		for i := len(ss.ActionHistory) - 1; i >= 0 && ss.ActionHistory[i].Revision > c.Before.Action; i-- {
			e := ss.ActionHistory[i]
			if e.ActionName != "" {
				step.Label = e.CharacterName + " · " + e.ActionName
				break
			}
		}
	}
	if old := previous.Steps[root]; old != nil {
		if root != previous.Open {
			return errors.New("Повтор корня боевого действия")
		}
		*step = *old
		step.After = c.After
		step.JournalIDs = append(slices.Clone(old.JournalIDs), c.JournalIDs...)
	}
	var merged changeBuilder
	var prior []stateChange
	if previous.Open != "" {
		prior = step.Changes
	}
	for _, part := range [][]stateChange{prior, c.Changes} {
		for _, x := range part {
			switch x.Key.Entity {
			case "actionProgress", "floor", "npcActor", "npcOrder":
				continue
			case "scene":
				if x.Key.Component == "maneuver" || x.Key.Component == "realtimeMoveEpoch" {
					continue
				}
			}
			merged.recordRaw(x.Key, x.Before, x.After)
		}
	}
	step.Changes = slices.DeleteFunc(merged.set.Changes, func(x stateChange) bool { return bytes.Equal(x.Before, x.After) })
	step.Progress = c.Progress
	empty := !waiting && len(step.Changes) == 0 && len(step.JournalIDs) == 0
	if empty && previous.Open == "" {
		return nil
	}
	h := *previous
	h.Version++
	h.Steps = maps.Clone(previous.Steps)
	h.Order = slices.Clone(previous.Order[:previous.Cursor])
	h.drop(previous.Order[previous.Cursor:])
	if h.Open != "" {
		h.drop(h.Order[len(h.Order)-1:])
		h.Order = h.Order[:len(h.Order)-1]
	}
	h.Open, h.Deadline = "", time.Time{}
	if empty {
		h.Cursor = len(h.Order)
		ss.battle = &h
		return nil
	}
	if waiting {
		h.Open = root
		h.Deadline = ss.gameNow(h.Scene, time.Now()).Add(actionStepLifetime)
		if p := ss.PendingActions[root]; p != nil {
			h.Deadline = p.Deadline
		}
		step.Progress = "waiting"
	}
	raw, err := json.Marshal(step)
	if err != nil {
		return err
	}
	step.Size = len(raw) + 16
	if step.Size > maxChangeBytes || waiting && step.Size > maxChangeBytes-(64<<10) {
		return errCombatCapacity
	}
	h.Bytes += step.Size
	h.Steps[root] = step
	h.Order = append(h.Order, root)
	for h.Bytes > maxChangeBytes || len(h.Order) > maxChangeGroups {
		h.drop(h.Order[:1])
		h.Order = h.Order[1:]
		h.Boundary = "Достигнут лимит истории"
	}
	h.Cursor = len(h.Order)
	ss.battle = &h
	return nil
}

func (ss *Session) combatReason(e *combatStep) string {
	h := ss.battle
	if h.Open != "" {
		return "Ожидается ответ на действие или реакцию"
	}
	if e == nil {
		return ""
	}
	if e.Version != changeSetVersion || e.After.Rules != ss.RegistryRevision || e.SceneID != ss.CombatSceneID {
		return "Изменились правила или контекст боя"
	}
	return ""
}

type combatEntryView struct {
	ID          string `json:"id"`
	Author      string `json:"author"`
	Label       string `json:"label"`
	TurnAdvance bool   `json:"turnAdvance,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func (ss *Session) combatView(scene string) any {
	h := ss.battle
	if h == nil || scene == "" || scene != ss.CombatSceneID || h.Scene != scene {
		return nil
	}
	view := map[string]any{"epoch": h.Epoch, "version": h.Version, "cursor": h.Cursor, "boundary": h.Boundary, "reason": ss.combatReason(nil)}
	rows := make([]combatEntryView, 0, len(h.Order))
	for i, k := range h.Order {
		e := h.Steps[k]
		name := e.AuthorID
		if m := ss.Members[name]; m != nil {
			name = m.Name
		}
		item := combatEntryView{ID: k, Author: name, Label: e.Label, TurnAdvance: e.TurnAdvance}
		if i == h.Cursor-1 || i == h.Cursor {
			item.Reason = ss.combatReason(e)
		}
		rows = append(rows, item)
	}
	view["entries"] = rows
	if n := len(h.Corrections); n > 0 {
		last := h.Corrections[n-1]
		if slices.Contains(h.Order, last.ID) {
			if m := ss.Members[last.Author]; m != nil {
				last.Author = m.Name
			}
			view["correction"] = last
		}
	}
	return view
}

func (s *Server) publishCombatHistory(ss *Session, contextChanged bool) {
	var view any
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID == "" {
			continue
		}
		gm := memberIsGM(p.member) && !p.playerPreview && p.sceneID == ss.CombatSceneID
		if !gm && !contextChanged {
			continue
		}
		msg := map[string]any{"type": "combatHistory", "sceneId": p.sceneID, "battleContext": ss.combatContext()}
		if gm {
			if view == nil {
				view = ss.combatView(p.sceneID)
			}
			msg["history"] = view
		}
		s.send(p, msg)
	}
}

func (b *rowBatch) combatRows(ss *Session) {
	h := ss.battle
	if h == nil || b.seen == nil && ss.previousBattle == nil && !ss.battleDirty {
		return
	}
	b.put(rowKey{kind: "battle"}, h)
	if prev := ss.previousBattle; prev != nil {
		for k := range prev.Steps {
			if h.Steps[k] == nil {
				b.remove(rowKey{kind: "battleStep", id: k})
			}
		}
	}
	for k, step := range h.Steps {
		key := rowKey{kind: "battleStep", id: k}
		_, stored := b.old[key]
		if !stored || ss.previousBattle != nil && ss.previousBattle.Steps[k] != step {
			b.put(key, step)
		} else if b.seen != nil {
			b.seen[key] = true
		}
	}
}

// The actor sweep also runs when the owner disconnects. Preserve already
// committed payments and poses. A timed voluntary decline continues the
// maneuver. Expiry of the entire maneuver still interrupts it.
func (s *Server) expireCombatManeuver(ss *Session, now time.Time) {
	s.expireTurnOptions(ss, now)
	h := ss.battle
	if h == nil || h.Open == "" || ss.PendingActions[h.Open] != nil {
		return
	}
	sc := ss.Scenes[h.Scene]
	if sc == nil {
		return
	}
	m := sc.Maneuver
	if ss.sceneMode(h.Scene) == frozenTime {
		return
	}
	if m != nil && m.Wait != nil && m.Wait.Reaction != nil && m.RegistryRevision == ss.RegistryRevision {
		f := m.Wait.Reaction
		answer := &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step(), Choice: "decline"}
		clock := ss.gameNow(h.Scene, now)
		due := !f.Deadline.IsZero() && !clock.Before(f.Deadline)
		if f.Intrinsic != nil {
			if f.Progress != nil {
				active := activeActionProgress(f.Progress)
				due = (active.Check != nil || active.Decision != nil) && !clock.Before(active.answerDeadline()) || active.Help != nil && active.Help.Waiting && s.helpUnavailable(ss, active)
				if due {
					answer.Choice = ""
					answer.Input = expiredCheckInput(ss, f.Progress, now)
				}
			}
			if !m.reactionFrameValid(ss, sc, *f) {
				due = true
				if f.Progress != nil {
					answer.Choice = ""
					answer.Input = &actionStepRequest{ExecutionID: f.Progress.ID}
				}
			}
		}
		if due && clock.Before(h.Deadline) {
			// Use the ordinary maneuver transaction, including path continuation,
			// area updates, history and rollback. One bounded stream per campaign.
			for _, member := range ss.Members {
				if member.Revoked || !memberIsGM(member) {
					continue
				}
				const client = "reaction-timeout"
				p := &peer{session: ss.ID, member: member, sceneID: h.Scene, out: make(chan any, 8)}
				s.command(ss, p, Command{Type: "maneuverAnswer", Client: client, Seq: ss.Receipts[member.ID+":"+client].Seq + 1, SceneID: h.Scene, at: now, BattleContext: ss.combatContext(), ManeuverAnswer: answer})
				return
			}
		}
	}
	if m != nil && ss.gameNow(h.Scene, now).Before(h.Deadline) && m.RegistryRevision == ss.RegistryRevision {
		owner := m.Author
		token := m.movementActor(sc, sc.Tokens[m.Path.From.ID]).ID
		if m.Wait != nil {
			owner = m.Wait.Responder
			token = m.Wait.Event.Target.ID
		}
		member := ss.Members[owner]
		author := ss.Members[m.Author]
		authorValid := m.Author == "" || author != nil && !author.Revoked
		if authorValid && (owner == "" || member != nil && !member.Revoked && (memberIsGM(member) || memberCanControlToken(member, sc.Tokens[token]))) {
			return
		}
	}
	author := ""
	if step := h.top(false); step != nil {
		author = step.AuthorID
	}
	b := newChangeBuilder(ss, h.Scene, author, Command{Type: "maneuverInterrupted"}, "", "", currentChangeRevisions(ss, h.Scene))
	b.game = true
	b.set.RootActionID, b.set.Progress = h.Open, "interrupted"
	b.record(changeKey{SceneID: sc.ID, ID: sc.ID, Entity: "scene", Component: "maneuver"}, m, m != nil, nil, false)
	sc.Maneuver = nil
	sc.Revision++
	if err := b.save(s, ss); err != nil {
		sc.Maneuver = m
		sc.Revision--
		return
	}
	s.publishEditorSnapshot(ss, sc.ID, false)
}

func (ss *Session) finishBattle(ok bool) {
	if !ok {
		ss.battle = ss.previousBattle
	}
	ss.previousBattle = nil
	ss.battleDirty = false
}
