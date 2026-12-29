package server

import (
	"fmt"
	"slices"
)

// An after-action belongs to an exact hit and an exact instance of the
// listener. Its only argument comes from the validated resource draft.
type lossResponse struct {
	Step, Effect, Watch, Action, Resource string
	Target                                replyTarget
	Amount                                int64
}

func (p *actionProgress) activeLoss() *lossResponse {
	for ; p != nil && p.Call != nil; p = p.Call.Child {
		if p.LossCommitted && p.Call.Done >= 0 && p.Call.Done < len(p.Call.Loss) {
			return &p.Call.Loss[p.Call.Done]
		}
	}
	return nil
}

func (l lossResponse) active(ss *Session) bool {
	return slices.ContainsFunc(ss.CharacterInstances[l.Target.Character].TimedEffects, func(e TimedEffect) bool {
		return e.ID == l.Effect && e.EffectID == l.Watch && e.activeAddressed() && e.Source == (ActionInstanceRef{CharacterID: l.Target.Character})
	})
}

func (r *compoundExecution) lossResponses(p *actionProgress, plan *ActionChangePlan) []lossResponse {
	ss := r.audience.session
	calls := ss.Ruleset.actionPlans[p.Request.ActionID].impacts
	if len(calls) == 0 || p.Request.Target == nil {
		return nil
	}
	var result []lossResponse
	attach := func(target replyTarget) {
		c := plan.replacements[target.Character]
		if len(c.TimedEffects) == 0 {
			return
		}
		for _, call := range calls {
			rule := call.rule
			if rule.watch == "" {
				continue
			}
			if _, applied := p.Results[call.result]; !applied {
				continue
			}
			for _, e := range c.TimedEffects {
				if e.EffectID != rule.watch || !e.activeAddressed() || e.Source != (ActionInstanceRef{CharacterID: c.ID}) {
					continue
				}
				// The recipient's final apply follows any choice price. A
				// response paid after that write is also separate from loss.
				after := c.ResourceCurrent[rule.resource].Integer()
				for i := len(plan.Changes) - 1; i >= 0; i-- {
					change := plan.Changes[i]
					if change.Instance != e.Source || change.Field != "stat."+rule.resource+".current" {
						continue
					}
					if plan.rollDecisionWrites[i] {
						after = change.Before.Integer()
						continue
					}
					amount := change.Before.Integer() - after
					if amount > 0 {
						result = append(result, lossResponse{Step: call.step, Effect: e.ID, Watch: e.EffectID, Action: rule.after, Resource: rule.resource, Target: target, Amount: amount})
					}
					return
				}
			}
		}
	}
	attach(replyTarget{Token: p.Request.TargetTokenID, Character: p.Request.Target.CharacterID})
	if plan.linkedTarget != nil {
		attach(*plan.linkedTarget)
	}
	return result
}

func (a *compiledAction) dropsAfter(step actionStep) bool {
	return a.dropsItem && step.call != nil && step.call.commit == "each" &&
		step.call.source == "same" && step.call.target == "same" && a.steps[step.next].consequences.drop
}

func (p *actionProgress) validLossCall(a compiledAction, plans map[string]compiledAction) bool {
	c := p.Call
	if !p.LossCommitted || c == nil || len(c.Loss) < 1 || len(c.Loss) > 2 || c.Count != len(c.Loss) || c.Done < 0 || c.Done >= c.Count || c.Child == nil || p.Step < 0 || p.Step >= len(a.steps) || a.steps[p.Step].kind != "finish" {
		return false
	}
	// A terminal drop can inherit the already-started response of the
	// weapon call. Only accept listeners declared by that candidate.
	if c.Candidate != "" {
		if !slices.ContainsFunc(a.steps, func(step actionStep) bool {
			return a.dropsAfter(step) && a.steps[step.next].next == p.Step &&
				slices.ContainsFunc(step.call.candidates, func(candidate actionCallCandidate) bool { return candidate.actionID == c.Candidate })
		}) {
			return false
		}
		a = plans[c.Candidate]
	}
	for i, l := range c.Loss {
		if l.Amount <= 0 || l.Effect == "" || l.Target.Character == "" || i > 0 && c.Loss[0].Target.Character == l.Target.Character ||
			!slices.ContainsFunc(a.impacts, func(call impactCall) bool {
				return call.step == l.Step && call.rule.after == l.Action && call.rule.watch == l.Watch && call.rule.resource == l.Resource
			}) {
			return false
		}
	}
	l := c.Loss[c.Done]
	child := c.Child
	req := child.Request
	return req.ActionID == l.Action && req.Target != nil && *req.Target == (ActionInstanceRef{CharacterID: l.Target.Character}) && req.TargetTokenID == l.Target.Token &&
		req.SourceID == "" && req.ActorTokenID == p.Request.ActorTokenID && child.Params["loss"] == impactNumber(l.Amount)
}

// Reuse the compound child and the ordinary targeted check (including manual
// rolls, personal decisions and deadlines). Never resume the parent's apply.
func (r *compoundExecution) advanceLoss(p *actionProgress, frame compoundFrame, input *actionStepRequest) (ActionExecutionResult, error) {
	out := resultForCall(p)
	c := p.Call
	for c.Done < c.Count {
		l := c.Loss[c.Done]
		if !l.active(r.audience.session) {
			// Never carry an answer over to a different recipient.
			c.Child, input = nil, nil
			c.Done++
			continue
		}
		req := ActionExecutionRequest{ActionID: l.Action, CharacterID: p.Request.CharacterID, ActorTokenID: p.Request.ActorTokenID, TargetTokenID: l.Target.Token, Target: &ActionInstanceRef{CharacterID: l.Target.Character}}
		next := compoundFrame{child: true, parentStep: l.Step, depth: frame.depth + 1, iteration: c.Done + 1, loss: &l, displayName: r.audience.session.Ruleset.Registry.Actions[l.Action].Name}
		next.automaticOnly = frame.automaticOnly
		seen := 0
		if c.Child != nil {
			next.id = c.Child.ID
			seen = len(c.Child.Rolls)
		} else {
			r.limits.Calls++
			if next.depth > maxActionCallDepth || r.limits.Calls > maxActionCalls {
				return out, fmt.Errorf("compound loss limit exceeded")
			}
			next.id = id()
		}
		child, err := r.execute(req, c.Child, input, next)
		if err != nil {
			return out, err
		}
		input = nil
		waiting := child.progress.Status == "waiting"
		if !waiting || child.Plan != nil || child.Roll != nil || len(child.Messages) > 0 || len(child.Outcomes) > 0 || len(child.progress.Rolls) > seen {
			if err := r.checkpoint(req, child, next, seen); err != nil {
				return out, err
			}
			r.completed = len(r.commits)
		}
		if waiting {
			c.Child = child.progress
			p.Status = "waiting"
			return out, nil
		}
		c.Child = nil
		c.Done++
	}
	p.Call = nil
	p.Status = "completed"
	return out, nil
}
