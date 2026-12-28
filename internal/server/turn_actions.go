package server

import (
	"errors"
	"fmt"
	"net/url"
	"slices"

	"planar/internal/maptools"
)

var (
	errRequiredTurnAction    = errors.New("Перед завершением хода выполните обязательную проверку")
	errTurnActionUnavailable = errors.New("Проверка или напоминание уже недоступны")
)

// Initiative owns the lifetime of these boundaries. Acted identifies a
// character whose personal turn was completed even if another token of that
// same character is still in the initiative order.
type initiativeBoundaries struct {
	advance              bool
	turnStart, turnEnd   string
	roundStart, roundEnd bool
	cycleStart           bool
}

func initiativeEdges(scene *Scene, old, next maptools.InitiativeState) initiativeBoundaries {
	newRound := next.Round > old.Round
	cycleStart := old.Rolling && next.Active != ""
	roundStart := newRound && !next.Rolling || cycleStart
	edges := initiativeBoundaries{
		advance:    old.Active != next.Active || old.Round != next.Round,
		roundStart: roundStart, roundEnd: newRound && old.Round != 0, cycleStart: cycleStart,
	}
	if !edges.advance {
		return edges
	}
	if old.Active != "" && !slices.Contains(old.Acted, scene.Tokens[old.Active].CharacterInstanceID) {
		edges.turnEnd = old.Active
	}
	if next.Active != "" && (roundStart || !slices.Contains(old.Acted, scene.Tokens[next.Active].CharacterInstanceID) && scene.Tokens[old.Active].CharacterInstanceID != scene.Tokens[next.Active].CharacterInstanceID) {
		edges.turnStart = next.Active
	}
	return edges
}

type turnActionActor struct {
	token    Token
	instance CharacterInstance
	registry EffectiveRegistry
	state    EffectiveCharacter
}

func (ss *Session) turnActionActor(t Token) (turnActionActor, bool) {
	c := ss.CharacterInstances[t.CharacterInstanceID]
	if c.ID == "" {
		return turnActionActor{}, false
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return turnActionActor{}, false
	}
	state, err := characterStatsForRegistry(c, reg)
	if err != nil {
		return turnActionActor{}, false
	}
	return turnActionActor{t, c, reg, state}, true
}

func turnActionID(turnID string, offer maptools.TurnAction) string {
	return turnID + "/" + url.PathEscape(offer.ActionID) + "/" + url.PathEscape(offer.SourceID)
}

func (actor turnActionActor) prompt(ss *Session, scene *Scene, offer maptools.TurnAction) *actionProgressView {
	plan := ss.Ruleset.actionPlans[offer.ActionID]
	if plan.turnPrompt == "" || offer.CharacterID != actor.instance.ID {
		return nil
	}
	bindings, _, err := characterActionBindings(actor.instance, actor.state, actor.registry, ActionSource{ActionID: offer.ActionID, SourceID: offer.SourceID})
	if err != nil {
		return nil
	}
	frame := ExpressionFrame{Bindings: bindings, RNG: previewNoDiceRNG{}}
	view := &actionProgressView{
		ID:      turnActionID(scene.Initiative.TurnID, offer),
		Version: 1, StepID: "turn-prompt", StepKind: "turn-prompt", TurnPrompt: plan.turnPrompt,
		ActorTokenID: actor.token.ID, TurnActor: actor.instance.Name,
		Name: actor.registry.Actions[offer.ActionID].Name, CanContinue: true, BlocksTurn: plan.turnPrompt != "reminder",
	}
	if view.TurnActor == "" {
		view.TurnActor = actor.token.Name
	}
	body := actor.registry.Actions[offer.ActionID].V04.Values()
	view.Description, _ = body["description"].(string)
	if plan.turnPrompt == "reminder" {
		return view
	}
	costs := plan.costs
	if len(plan.modes) == 1 {
		mode := plan.modes[0]
		if mode.check(&frame) != nil {
			return nil
		}
		costs = mode.costs
	} else if override, ok := ss.CombatSettings.Costs[offer.ActionID]; ok {
		costs = nil
		if len(override) != 0 {
			var entries []actionCostEntry
			for stat, price := range override {
				entries = append(entries, actionCostEntry{stat: stat, raw: price})
			}
			costs = [][]actionCostEntry{entries}
		}
	}
	if status := combatStatusFor(ss.tokenStateRules(actor.registry), actor.state); status != nil && status.Block {
		view.Reason, view.CanContinue = errCombatTokenState.Error(), false
	}
	held := reservedReactionCosts(ss, scene, actor.instance.ID, "")
	payment, err := plan.selectPayment(costs, actor.registry, actor.state, &frame, true, true, held)
	if err != nil {
		view.CanContinue = false
		view.Reason = "Цена действия сейчас недоступна"
		if reason := publicBudgetError(err); reason != nil {
			view.Reason = reason.Error()
		}
	}
	for _, price := range payment.costs {
		view.TurnQuote = append(view.TurnQuote, actionProgressCost{Name: actor.registry.Stats[price.StatID].Name, Amount: price.Amount})
	}
	if program := ss.Ruleset.expressions["action."+offer.ActionID+".roll"]; program != nil {
		var preview ActionPreview
		appendPreviewExpression(&preview, program.root, &frame, actor.registry, 1)
		view.Parts = preview.Parts
	}
	return view
}

func (ss *Session) openTurnActions(scene *Scene, token Token) ([]maptools.TurnAction, error) {
	if !ss.Ruleset.hasTurnPrompts {
		return nil, nil
	}
	actor, ok := ss.turnActionActor(token)
	if !ok {
		return nil, nil
	}
	var offers []maptools.TurnAction
	// Two equipped copies of the same rule still produce one offer.
	for _, source := range actor.state.ActionSources {
		if r := ss.Ruleset.initiative; r != nil && source.ActionID == r.actionID {
			continue
		}
		offer := maptools.TurnAction{CharacterID: actor.instance.ID, ActionID: source.ActionID, SourceID: source.SourceID}
		if view := actor.prompt(ss, scene, offer); view != nil && view.CanContinue &&
			!slices.ContainsFunc(offers, func(open maptools.TurnAction) bool { return open.ActionID == offer.ActionID }) {
			if len(offers) == maptools.MaxTurnActions {
				return nil, fmt.Errorf("Слишком много проверок и напоминаний в начале хода. Оставьте не более %d", maptools.MaxTurnActions)
			}
			offers = append(offers, offer)
		}
	}
	return offers, nil
}

// Invalidated offers stay closed if a later edit restores the old condition.
func (ss *Session) pruneTurnActions(scene *Scene) {
	actor, ok := ss.turnActionActor(scene.Tokens[scene.Initiative.Active])
	if !ok {
		scene.Initiative.TurnActions = nil
		return
	}
	old := scene.Initiative.TurnActions
	var valid []maptools.TurnAction
	for _, offer := range old {
		if view := actor.prompt(ss, scene, offer); view != nil {
			valid = append(valid, offer)
		}
	}
	if len(valid) != len(old) {
		scene.Initiative.TurnActions = valid
	}
}

func (b *effectClockBatch) requiredTurnAction(scene *Scene) bool {
	if len(scene.Initiative.TurnActions) == 0 {
		return false
	}
	actor, ok := b.ss.turnActionActor(scene.Tokens[scene.Initiative.Active])
	if !ok {
		return false
	}
	for _, offer := range scene.Initiative.TurnActions {
		if view := actor.prompt(b.ss, scene, offer); view != nil && view.BlocksTurn {
			return true
		}
	}
	return false
}

func turnActionViews(ss *Session, scene *Scene, p *peer) []*actionProgressView {
	if !scene.Initiative.Rolling && len(scene.Initiative.TurnActions) == 0 || p == nil || !sceneVisible(scene, p.member) {
		return nil
	}
	if scene.Initiative.Rolling {
		return ss.cycleRollViews(scene, p)
	}
	token := scene.Tokens[scene.Initiative.Active]
	if !peerCanControlToken(p, token) || token.Hidden && peerUsesPlayerProjection(p) {
		return nil
	}
	actor, ok := ss.turnActionActor(token)
	if !ok {
		return nil
	}
	var views []*actionProgressView
	for _, offer := range scene.Initiative.TurnActions {
		if view := actor.prompt(ss, scene, offer); view != nil {
			if view.TurnPrompt == "reminder" {
				view.CanContinue = peerCanReadTrace(p)
			}
			views = append(views, view)
		}
	}
	return views
}

// Resolve only identity and authority here. The ordinary executor evaluates
// current requirements and payment once, after clocks and spatial effects.
func turnActionRequest(ss *Session, p *peer, c Command) *ActionExecutionRequest {
	input := c.ActionStep
	scene := ss.Scenes[c.SceneID]
	if input.Version != 1 || input.Cancel || input.RequestID != "" || input.ChoiceID != "" || len(input.DiceIDs) != 0 || hasCallSelection(input) ||
		scene == nil || ss.CombatSceneID != scene.ID {
		return nil
	}
	if scene.Initiative.Rolling {
		return ss.cycleRollRequest(scene, p, input.ExecutionID)
	}
	if len(scene.Initiative.TurnActions) == 0 {
		return nil
	}
	token := scene.Tokens[scene.Initiative.Active]
	if !peerCanControlToken(p, token) || token.Hidden && peerUsesPlayerProjection(p) {
		return nil
	}
	for _, offer := range scene.Initiative.TurnActions {
		if offer.CharacterID != token.CharacterInstanceID || turnActionID(scene.Initiative.TurnID, offer) != input.ExecutionID {
			continue
		}
		plan := ss.Ruleset.actionPlans[offer.ActionID]
		if plan.turnPrompt == "" || plan.turnPrompt == "reminder" && !peerCanReadTrace(p) {
			return nil
		}
		req := &ActionExecutionRequest{CharacterID: offer.CharacterID, ActorTokenID: token.ID, ActionID: offer.ActionID, SourceID: offer.SourceID}
		if len(plan.modes) == 1 {
			req.ModeID = plan.modes[0].id
		}
		return req
	}
	return nil
}

func (s *Server) answerTurnAction(ss *Session, p *peer, c Command, stream, digest string) (*actionCommit, error) {
	req := turnActionRequest(ss, p, c)
	if req == nil {
		return nil, errTurnActionUnavailable
	}
	c.Action, c.ActionStep = req, nil
	return s.prepareAction(ss, p, c, stream, digest)
}

func hasCharacterChange(changed map[string]bool, id string) bool {
	_, ok := changed[id]
	return ok
}
