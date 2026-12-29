package server

import (
	"fmt"
	"slices"
	"time"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type pendingActionChoice struct {
	TokenID  string                 `json:"tokenId,omitempty"`
	Options  []actionProgressOption `json:"options"`
	Deadline time.Time              `json:"deadline"`
}

type actionDecisionView struct {
	Point      *ActionMapPoint `json:"point,omitempty"`
	Role       string          `json:"role"`
	ServerTime int64           `json:"serverTime"`
	Deadline   int64           `json:"deadline"`
	Fallback   string          `json:"fallback,omitempty"`
	Frozen     bool            `json:"frozen,omitempty"`
}

func choiceConditionKey(prefix string, i int) string {
	return fmt.Sprintf("%soptions.%d.when", prefix, i)
}

func parseActionChoiceRule(raw any, selector string, edges []actionStepEdge) (*actionChoiceRule, error) {
	if raw == nil {
		for _, edge := range edges {
			if edge.condition != "" || len(edge.cost) != 0 || edge.description != "" || edge.place != nil {
				return nil, fmt.Errorf("conditional, described or paid options require decision")
			}
		}
		return nil, nil
	}
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("decision must be a table")
	}
	if err := defs.CheckStepFields(fields, "role timeout fallback"); err != nil {
		return nil, err
	}
	role, _ := fields["role"].(string)
	placement := slices.ContainsFunc(edges, func(edge actionStepEdge) bool { return edge.place != nil })
	if placement != (role == "gm") || placement && selector != "select(point)" {
		return nil, fmt.Errorf("place requires a GM decision at a selected point")
	}
	if !placement && role != "actor" && (role != "target" || selector != "select(character)") {
		return nil, fmt.Errorf("decision.role requires actor or a selected target; an intervening participant requires an accepted intervention")
	}
	seconds := int64(60)
	if raw, exists := fields["timeout"]; exists {
		seconds, ok = raw.(int64)
		if !ok || seconds < 1 || seconds > 600 {
			return nil, fmt.Errorf("decision.timeout: expected 1–600 seconds")
		}
	}
	fallback, _ := fields["fallback"].(string)
	for _, edge := range edges {
		if edge.id == fallback && edge.condition == "" && len(edge.cost) == 0 && edge.place == nil {
			return &actionChoiceRule{role: role, fallback: fallback, timeout: time.Duration(seconds) * time.Second}, nil
		}
	}
	return nil, fmt.Errorf("decision.fallback must name an unconditional free option")
}

func (r *actionExecution) resolveChoice(p *actionProgress, step actionStep, input *actionStepRequest) (actionStepEdge, bool, error) {
	if step.choice == nil {
		if input == nil {
			return actionStepEdge{}, true, nil
		}
		for _, edge := range step.edges {
			if edge.id == input.ChoiceID {
				return edge, false, nil
			}
		}
		return actionStepEdge{}, false, errActionStepChoice
	}
	rule := step.choice
	token, err := p.checkToken(r.session, rule.payer())
	if err != nil {
		return actionStepEdge{}, false, err
	}
	selection := ""
	var offeredCost []actionProgressCost
	if input != nil {
		selection = input.ChoiceID
		if input.expired {
			selection = rule.fallback
		} else if p.Decision == nil {
			return actionStepEdge{}, false, errActionStepChoice
		} else {
			i := slices.IndexFunc(p.Decision.Options, func(option actionProgressOption) bool { return option.ID == selection })
			if i < 0 {
				return actionStepEdge{}, false, errActionStepChoice
			}
			offeredCost = p.Decision.Options[i].Cost
		}
	}
	if rule.role != "gm" && automaticSide(r.session.Scenes[p.SceneID], checkSide{TokenID: token.ID}) {
		selection = rule.fallback
	}
	decision := &pendingActionChoice{TokenID: token.ID, Deadline: r.session.gameNow(p.SceneID, time.Now()).Add(rule.timeout)}
	if p.Decision != nil {
		decision.Deadline = p.Decision.Deadline
	}
	for _, edge := range step.edges {
		if rule.role == "gm" && selection != "" && edge.id != selection {
			continue
		}
		payment, ok, err := r.choicePayment(p, rule, edge, edge.id != selection)
		if err != nil {
			return actionStepEdge{}, false, err
		}
		if !ok {
			if rule.role == "gm" && edge.id == selection {
				return actionStepEdge{}, false, errBudgetInsufficient
			}
			continue
		}
		option := actionProgressOption{ID: edge.id, Name: edge.name, Description: edge.description}
		for _, cost := range payment.costs {
			option.Cost = append(option.Cost, actionProgressCost{Name: r.registry.Stats[cost.StatID].Name, Amount: cost.Amount})
		}
		if edge.id == selection {
			if edge.place != nil {
				if input == nil || input.expired || p.Request.Point == nil {
					return actionStepEdge{}, false, errActionStepChoice
				}
				if !slices.Equal(offeredCost, option.Cost) {
					return actionStepEdge{}, false, errPlacementPriceChanged
				}
				r.plan.placement = edge.place.request(p.Request, r.registry)
			}
			if r.callContext == nil || !r.callContext.deferApply {
				if err := r.payChoice(r.refs[rule.payer()], payment); err != nil {
					return actionStepEdge{}, false, err
				}
			}
			if rule.role == "gm" {
				message := "Участники не размещены. Ресурсы сохранены."
				if edge.place != nil {
					message = fmt.Sprintf("Размещено на карте — «%s» × %d.", r.registry.Presets[edge.place.preset].Name, edge.place.count)
				}
				r.result.Messages = append(r.result.Messages, message)
				r.result.messageTemplates = append(r.result.messageTemplates, &actionMessage{})
			}
			p.Decision = nil
			return edge, false, nil
		}
		decision.Options = append(decision.Options, option)
	}
	if rule.role == "gm" && len(decision.Options) == 1 {
		return actionStepEdge{}, false, errBudgetInsufficient
	}
	p.Decision = decision
	return actionStepEdge{}, true, nil
}

func (rule *actionChoiceRule) payer() string {
	if rule.role == "gm" {
		return "actor"
	}
	return rule.role
}

func (r *actionExecution) choicePayment(p *actionProgress, rule *actionChoiceRule, edge actionStepEdge, preview bool) (actionPayment, bool, error) {
	costs := edge.cost
	if edge.place != nil {
		scope := r.session.Ruleset.actionPlans[p.Request.ActionID]
		// The GM's price replaces the confirmation cost. Starting and
		// declining the request must both remain free.
		if len(scope.modes) == 0 {
			costs = r.session.turnCosts(p.Request.ActionID, costs)
		} else if p.Decision != nil {
			mode, err := scope.mode(p.Request.ModeID)
			if err != nil {
				return actionPayment{}, false, err
			}
			if err := mode.check(&ExpressionFrame{Bindings: r.frame.Bindings}); err != nil {
				return actionPayment{}, false, errPlacementUnavailable
			}
		}
		if p.InCombat && !r.combatOwnTurn && !scope.offTurn {
			return actionPayment{}, false, errBudgetWrongTurn
		}
		if !edge.place.available(r.session, p) {
			return actionPayment{}, false, errPlacementUnavailable
		}
	}
	if edge.when != nil {
		frame := ExpressionFrame{Bindings: r.frame.Bindings}
		value, err := frame.Evaluate(edge.when)
		if err != nil || value.typ != exprBool || !value.flag {
			if edge.place != nil {
				return actionPayment{}, false, errPlacementUnavailable
			}
			return actionPayment{}, false, nil
		}
	}
	if len(costs) == 0 {
		return actionPayment{}, true, nil
	}
	ref := r.refs[rule.payer()]
	state := r.actorState
	if rule.role == "gm" && r.ordinaryActorState != nil {
		state.Resources = r.ordinaryActorState.Resources
	}
	if rule.role == "target" {
		var err error
		state, err = characterStatsForRegistry(r.draft(ref.CharacterID), r.registry)
		if err != nil {
			return actionPayment{}, false, err
		}
	}
	scope := r.session.Ruleset.actionPlans[p.Request.ActionID]
	held := reservedReactionCosts(r.session, r.session.Scenes[p.SceneID], ref.CharacterID, "")
	payment, err := scope.selectPayment(costs, r.registry, state, r.frame, p.InCombat, preview, held)
	return payment, err == nil, nil
}

func (r *actionExecution) payChoice(ref ActionInstanceRef, payment actionPayment) error {
	if len(payment.debits) == 0 {
		return nil
	}
	draft := r.draft(ref.CharacterID)
	for _, debit := range payment.debits {
		path := []string{"stat", debit.stat, "current"}
		_, write, err := r.savedStat(&draft, path)
		if err != nil {
			return err
		}
		if err := write(debit.after); err != nil {
			return err
		}
		r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: ref, Field: rulesource.Path(path), Before: debit.before, After: debit.after})
	}
	r.plan.replacements[ref.CharacterID] = draft
	return nil
}

func (a actionAudience) canAnswerChoice(p *actionProgress, rule *actionChoiceRule) bool {
	if rule == nil || p.Decision == nil || a.scene == nil || a.peer.member.Revoked || !a.seesCheck(p) {
		return false
	}
	if p.OffMap {
		return rule.role != "gm" && controlsUnplacedActionCharacter(a.session, a.peer.member, p.checkCharacter(rule.role)) &&
			(rule.role != "actor" || p.OwnerID == a.peer.member.ID || peerCanReadTrace(a.peer))
	}
	t := a.scene.Tokens[p.Decision.TokenID]
	if rule.role == "gm" {
		return peerCanReadTrace(a.peer) && t.ID != "" && t.CharacterInstanceID == p.Request.CharacterID
	}
	return t.ID != "" && t.CharacterInstanceID == p.checkCharacter(rule.role) && peerCanControlToken(a.peer, t) &&
		(rule.role != "actor" || p.OwnerID == a.peer.member.ID || peerCanReadTrace(a.peer))
}

func (a actionAudience) validChoiceAnswer(root, active *actionProgress, input *actionStepRequest) bool {
	if active.Decision == nil || input.Cancel || input.RequestID != "" || input.Version != root.Version ||
		input.StepID != active.StepID || hasCallSelection(input) || !a.session.answerOpen(root.SceneID, a.at, active.Decision.Deadline) {
		return false
	}
	step := a.session.Ruleset.actionPlans[active.Request.ActionID].steps[active.Step]
	return a.canAnswerChoice(active, step.choice)
}

func (a actionAudience) projectChoice(p *actionProgress, step actionStep, view *actionProgressView) {
	c := p.Decision
	if c == nil {
		return
	}
	decision := &actionDecisionView{Role: step.choice.role, ServerTime: a.session.gameNow(p.SceneID, a.at).UnixMilli(), Deadline: c.Deadline.UnixMilli(),
		Frozen: a.session.sceneMode(p.SceneID) == frozenTime}
	view.Decision, view.Description, view.CanContinue = decision, step.description, false
	if step.choice.role == "gm" {
		decision.Point = p.Request.Point
		if peerCanReadTrace(a.peer) {
			view.CanCancel = new(bool)
		}
		view.ActorTokenID = c.TokenID
		view.Description = a.session.CharacterInstances[p.Request.CharacterID].Name + " · " + step.description
	}
	if !decision.Frozen && decision.ServerTime < decision.Deadline && a.canAnswerChoice(p, step.choice) {
		view.CanContinue = true
		view.Options = c.Options
	}
	if view.CanContinue || step.choice.role == "gm" {
		for _, option := range c.Options {
			if option.ID == step.choice.fallback {
				decision.Fallback = option.Name
			}
		}
	}
}

func validPendingChoice(p *actionProgress) bool {
	c := p.Decision
	if c == nil {
		return true
	}
	if p.Check != nil || p.Call != nil || !p.OffMap && c.TokenID == "" || c.Deadline.IsZero() || len(c.Options) < 1 || len(c.Options) > maxStepChoices {
		return false
	}
	for _, option := range c.Options {
		if defs.ValidateID(option.ID) != nil || defs.ValidateText("name", option.Name, defs.MaxDefinitionNameRunes, false) != nil ||
			defs.ValidateText("description", option.Description, defs.MaxDefinitionDescriptionRunes, true) != nil || len(option.Cost) > maxCostResources {
			return false
		}
	}
	return true
}
