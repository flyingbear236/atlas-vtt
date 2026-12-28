package server

import (
	"errors"
	"slices"
	"strings"

	"planar/internal/maptools"
)

// The roll belongs to an ordinary actor action. Only deterministic expressions
// run on roster scores, never the action itself or a synthetic turn.
type initiativeRule struct {
	actionID        string
	round, eligible *Expression
}

func (r *initiativeRule) admits(score float64) (bool, error) {
	frame := ExpressionFrame{Bindings: map[string]any{"score": score}}
	value, err := frame.evaluateOnce(r.eligible)
	if err != nil {
		return false, errors.New("Не удалось проверить допуск по инициативе. Проверьте оценку и правило")
	}
	return value.flag, nil
}

func openCycleRolls(v *maptools.InitiativeState) {
	v.Active, v.Rolling, v.Acted = "", true, nil
	for i := range v.Entries {
		v.Entries[i].PendingRoll = id()
	}
}

// Like personal turn boundaries, a roll belongs to the character. Multiple
// tokens may offer it, but the first answer closes every copy atomically.
func acceptCycleScore(scene *Scene, entries []maptools.InitiativeEntry, token string, score float64) {
	cid := scene.Tokens[token].CharacterInstanceID
	for i, entry := range entries {
		if entry.PendingRoll != "" && (entry.TokenID == token || cid != "" && scene.Tokens[entry.TokenID].CharacterInstanceID == cid) {
			entries[i].Score, entries[i].PendingRoll = score, ""
		}
	}
}

// Each recipient gets one ordinary decision card at a time. Owners can
// answer independently. Prefer unowned participants on the GM's screen.
func (ss *Session) cycleRollViews(scene *Scene, p *peer) []*actionProgressView {
	rule := ss.Ruleset.initiative
	if rule == nil || scene.Maneuver != nil {
		return nil
	}
	var floors map[string]float64
	if peerUsesPlayerProjection(p) {
		floors = visibleFloorSet(scene, currentFloorForPeer(p, scene))
	}
	var selected maptools.InitiativeEntry
	for _, entry := range scene.Initiative.Entries {
		t := scene.Tokens[entry.TokenID]
		if entry.PendingRoll == "" || !peerCanControlToken(p, t) || t.CharacterInstanceID == "" {
			continue
		}
		if _, visible := floors[tokenFloorID(scene, t)]; floors != nil && !visible {
			continue
		}
		if len(t.OwnerIDs) == 0 || t.Hidden || peerUsesPlayerProjection(p) {
			selected = entry
			break
		}
		if selected.TokenID == "" {
			selected = entry
		}
	}
	if selected.TokenID == "" {
		return nil
	}
	t := scene.Tokens[selected.TokenID]
	offer := maptools.TurnAction{CharacterID: t.CharacterInstanceID, ActionID: rule.actionID}
	actor, ok := ss.turnActionActor(t)
	var view *actionProgressView
	if ok {
		view = actor.prompt(ss, scene, offer)
	}
	if view == nil {
		view = &actionProgressView{Version: 1, StepID: "turn-prompt", StepKind: "turn-prompt", TurnPrompt: "initiative", TurnActor: ss.CharacterInstances[t.CharacterInstanceID].Name,
			ActorTokenID: t.ID, Name: "Инициатива", BlocksTurn: true, Reason: "Бросок недоступен. ГМ может указать оценку в списке участников."}
	}
	view.ID = selected.PendingRoll + "/" + t.CharacterInstanceID
	return []*actionProgressView{view}
}

func (ss *Session) cycleRollRequest(scene *Scene, p *peer, executionID string) *ActionExecutionRequest {
	rule := ss.Ruleset.initiative
	if rule == nil || scene.Maneuver != nil || !sceneVisible(scene, p.member) {
		return nil
	}
	pending, character, ok := strings.Cut(executionID, "/")
	if !ok || pending == "" || character == "" {
		return nil
	}
	for _, entry := range scene.Initiative.Entries {
		if entry.PendingRoll != pending {
			continue
		}
		t := scene.Tokens[entry.TokenID]
		if t.CharacterInstanceID == character && peerCanControlToken(p, t) {
			return &ActionExecutionRequest{cycleRoll: true, ActorTokenID: t.ID, CharacterID: t.CharacterInstanceID, ActionID: rule.actionID}
		}
	}
	return nil
}

func (r *initiativeRule) startCycle(v *maptools.InitiativeState) error {
	if slices.ContainsFunc(v.Entries, func(e maptools.InitiativeEntry) bool { return e.PendingRoll != "" }) {
		return errors.New("Дождитесь бросков инициативы или укажите результаты вручную в списке участников")
	}
	// The GM may have replaced the ruleset during collection. Finish the
	// outstanding scores manually and resume ordinary priority in that case.
	if r == nil {
		v.Active, v.Rolling = v.Entries[0].TokenID, false
		return nil
	}
	first, err := r.firstEligible(v.Entries, nil, nil)
	if err != nil {
		return err
	}
	if first == "" {
		return errors.New("Нет допущенных участников. Проверьте оценки в списке боя перед началом раунда")
	}
	v.Active, v.Rolling = first, false
	return nil
}

// A token without a character can still receive a manual score from the GM.
func initiativeParticipant(t Token) string {
	if t.CharacterInstanceID == "" {
		return "token:" + t.ID
	}
	return t.CharacterInstanceID
}

func (r *initiativeRule) firstEligible(entries []maptools.InitiativeEntry, scene *Scene, acted map[string]bool) (string, error) {
	for _, e := range entries {
		if acted != nil && acted[initiativeParticipant(scene.Tokens[e.TokenID])] {
			continue
		}
		ok, err := r.admits(e.Score)
		if err != nil || ok {
			return e.TokenID, err
		}
	}
	return "", nil
}

// Use the existing personal boundary ledger even if the GM has dragged a
// remaining participant above the active row or removed the active token.
func (r *initiativeRule) selectNext(scene *Scene, old maptools.InitiativeState, next *maptools.InitiativeState) error {
	if t := scene.Tokens[old.Active]; t.CharacterInstanceID == "" {
		next.Acted = append(slices.Clone(old.Acted), initiativeParticipant(t))
	}
	acted := make(map[string]bool, len(next.Acted))
	for _, who := range next.Acted {
		acted[who] = true
	}
	first, err := r.firstEligible(next.Entries, scene, acted)
	if err != nil {
		return err
	}
	next.Active, next.Round = first, old.Round
	if first == "" {
		next.Round++
	}
	return nil
}

// Run only after the actual round end, before opening any new start boundary.
func (r *initiativeRule) newRound(b *effectClockBatch, scene *Scene, next *maptools.InitiativeState) error {
	var stats []string
	for _, dep := range r.round.Dependencies {
		if strings.HasPrefix(dep, "stat.") {
			stats = append(stats, dep)
		}
	}
	if len(stats) != 0 && b.registry.Stats == nil {
		reg, err := rollRegistry(b.ss)
		if err != nil {
			return err
		}
		b.registry = reg
	}
	for i, entry := range next.Entries {
		bindings := map[string]any{}
		if len(stats) != 0 {
			c := b.ss.CharacterInstances[scene.Tokens[entry.TokenID].CharacterInstanceID]
			preset := b.registry.Presets[c.PresetID]
			state, err := tokenStateProjection(c, &preset, b.registry, nil, stats...)
			if err != nil || c.ID == "" {
				return errors.New("Для расчёта инициативы нужны характеристики участников. Проверьте состав боя")
			}
			bindings = state.StatValues
		}
		bindings["score"] = entry.Score
		value, err := (&ExpressionFrame{Bindings: bindings}).evaluateOnce(r.round)
		if err != nil {
			return errors.New("Не удалось пересчитать инициативу. Проверьте оценки и правило раунда")
		}
		score, _ := value.num.Float64()
		if !maptools.RegionNumber(score) {
			return errors.New("Инициатива выходит за допустимые пределы")
		}
		next.Entries[i].Score = score
	}
	sortInitiative(next.Entries)
	first, err := r.firstEligible(next.Entries, nil, nil)
	if err != nil {
		return err
	}
	if first == "" {
		openCycleRolls(next)
	} else {
		next.Active = first
	}
	return nil
}
