package server

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"planar/internal/rulesource"
)

type impactReduction struct {
	Option        helpOption
	Step          string
	Before, After int64
}

func (h *helpRule) reducedTotal(total int64) int64 {
	return max(int64(0), total+h.Bonus)
}

// A classified ordinary roll can have many dice. Its accepted raw total stays
// in Rolls. Only its numeric result for the subsequent calculation changes.
func (p *actionProgress) pendingReduction(step actionStep) bool {
	c := p.Check
	return step.reducible && p.Help != nil && p.Help.Waiting &&
		c != nil && !c.Retry && !c.Bonus && c.Threshold == nil && len(c.Sides) == 1 && c.Sides[0].TokenID == p.Request.ActorTokenID &&
		c.Sides[0].Die.Role == "actor" && c.Sides[0].Die.Total > 0 && len(p.Rolls) > 0 &&
		p.Rolls[len(p.Rolls)-1].Total == strconv.FormatInt(c.Sides[0].Die.Total, 10) && p.Results[step.id].Text == p.Rolls[len(p.Rolls)-1].Total
}

func (r *actionExecution) offerReduction(p *actionProgress, step actionStep, total int64) bool {
	early := p.Help
	p.Help = nil
	if total <= 0 || p.Reduction != nil || p.Request.ActorTokenID == "" || len(r.session.Ruleset.recipientChecks) == 0 ||
		!slices.ContainsFunc(r.targetSources, func(src ActionSource) bool {
			rule := r.session.Ruleset.recipientChecks[src.ActionID]
			return rule != nil && rule.Help.Effect == "reduce" && rule.Help.Kind == step.rollInfo.kind
		}) {
		return false
	}

	side := checkSide{TokenID: p.Request.ActorTokenID, Die: checkDie{Role: "actor", Total: total, Name: r.session.CharacterInstances[p.Request.CharacterID].Name}}
	p.Check = &pendingCheck{Sides: []checkSide{side}}
	if early != nil {
		for _, o := range early.Options {
			if o.Joined {
				p.Help = &helpPhase{Options: []helpOption{o}}
				r.resolveReduction(p, nil)
				return false
			}
		}
	}
	opts := r.recipientOptions(p, step, nil, false)
	if len(opts) == 0 {
		p.Check = nil
		return false
	}
	p.Help = &helpPhase{Options: opts}
	if opts[0].Policy == "auto" {
		r.resolveReduction(p, nil)
		return false
	}
	rule := r.session.Ruleset.recipientChecks[opts[0].ActionID]
	p.Help.Waiting, p.Help.Request = true, id()
	p.Check.Deadline = r.session.gameNow(p.SceneID, time.Now()).Add(rule.Timeout)
	return true
}

func (r *actionExecution) resolveReduction(p *actionProgress, in *actionStepRequest) {
	h, total := p.Help, p.Check.Sides[0].Die.Total
	p.Help, p.Check = nil, nil
	if h.Waiting && (in == nil || in.expired || in.ChoiceID != "accept") {
		return
	}
	for i, o := range h.Options {
		if h.Waiting && h.requestID(i) != in.RequestID {
			continue
		}
		rule, _ := o.eligible(r.session, p, r.registry)
		if rule == nil || rule.Help.Effect != "reduce" || !o.canReceive(r.session, p) {
			return
		}
		if _, ok, err := r.helpPrice(o, rule, false); !ok || err != nil {
			return
		}
		if in != nil {
			o.Controller = in.controller
		}
		amount := rule.Help.reducedTotal(total)
		p.Reduction = &impactReduction{Option: o, Step: p.StepID, Before: total, After: amount}
		p.Results[p.StepID] = impactNumber(amount)
		r.frame.Bindings[rulesource.Path([]string{"result", p.StepID})] = amount
		return
	}
}

// Keep the price in the same plan as the dependent writes. A later mandatory
// decision may have changed the owner's authorization or the available price.
func (r *actionExecution) payReduction(p *actionProgress) error {
	d := p.Reduction
	o := d.Option
	rule, _ := o.eligible(r.session, p, r.registry)
	if rule == nil || rule.Help.Effect != "reduce" || !o.canReceive(r.session, p) || rule.Help.reducedTotal(d.Before) != d.After || p.Results[d.Step] != impactNumber(d.After) {
		return errActionTargetRejected
	}
	if o.Controller != "" {
		if _, ok := o.replyAudience(r.session, p); !ok {
			return errActionTargetRejected
		}
	}
	price, ok, err := r.helpPrice(o, rule, true)
	if err != nil {
		return err
	}
	if !ok {
		return errBudgetInsufficient
	}
	r.impactNotice(fmt.Sprintf("%s · %d → %d. Потрачено %s × %s.", r.registry.Actions[o.ActionID].Name, d.Before, d.After, price.Name, price.Amount))
	p.Reduction = nil
	return nil
}

func impactNumber(n int64) actionStepValue {
	return actionStepValue{Type: exprNumber, Text: strconv.FormatInt(n, 10)}
}

func (r *actionExecution) impactNotice(message string) {
	r.result.Messages = append(r.result.Messages, message)
	r.result.messageTemplates = append(r.result.messageTemplates, &actionMessage{})
}
