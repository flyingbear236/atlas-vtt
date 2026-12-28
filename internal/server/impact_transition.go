package server

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// A transition is the recipient's part of the caller's apply, not another
// independent hit. Only target writes that this rule can authorize itself
// are eligible. No grant, arbitrary call or second payment can sneak in.
func (rule *impactRule) validateTransition(s *RulesetSnapshot, calc compiledAction) error {
	a := s.actionPlans[rule.transition]
	if !a.callOnly || a.selector != "select(character)" || !a.spatialPolicy.disabled ||
		len(a.steps) < 3 || a.targetWhen != nil || len(a.returns)+len(a.costs)+len(a.modes) != 0 ||
		a.reaction != nil || a.movement != nil || a.impactRule() != nil || len(a.params) == 0 {
		return fmt.Errorf("transition requires a costless internal recipient action")
	}
	for name, typ := range a.params {
		if typ != calc.returns[name] || typ != exprNumber && typ != exprBool {
			return fmt.Errorf("transition param.%s needs a matching numeric or boolean output", name)
		}
	}
	for _, step := range a.steps {
		b := step.consequences
		if step.call != nil || step.kind == "roll" && (step.check == nil || step.check.role != "target" || step.check.compare == "versus" || step.check.ownerRoll) ||
			step.kind == "choice" && (step.choice == nil || step.choice.role != "target") ||
			b.grant != nil || b.area != nil || b.consume || b.door != "" || b.removeEffect != "" || a.requiredAccess(b, s, false) != targetVisible {
			return fmt.Errorf("transition supports recipient checks, choices and authorized target stats")
		}
		if step.kind == "apply" {
			n := 0
			for _, w := range b.apply {
				if len(w.path) < 4 || w.path[0] != "target" || w.path[1] != "stat" {
					return fmt.Errorf("transition requires target stats")
				}
				if rulesource.Path(w.path[1:]) == "stat."+rule.resource+".current" {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("transition must write stat.%s.current once", rule.resource)
			}
		} else if step.next >= 0 && a.steps[step.next].kind == "finish" ||
			slices.ContainsFunc(step.edges, func(e actionStepEdge) bool { return a.steps[e.next].kind == "finish" }) ||
			slices.ContainsFunc(step.outcomes, func(o actionOutcomeCase) bool { return a.steps[o.next].kind == "finish" }) {
			return fmt.Errorf("transition must end with apply")
		}
	}
	return nil
}

func (a *compiledAction) validateImpactWrites() error {
	if len(a.impacts) == 0 {
		return nil
	}
	rule := a.impacts[0].rule
	for _, c := range a.impacts {
		if c.rule.transition != rule.transition || rule.transition != "" && c.rule != rule {
			return fmt.Errorf("use the same transition for all components of a hit")
		}
	}
	if rule.transition == "" {
		return nil
	}
	// A miss may skip the calculation. Once a component is accepted every
	// reachable branch must reach the parent's apply before finishing.
	var pending [maxActionSteps]bool
	for i, step := range a.steps {
		if step.kind == "finish" && pending[i] {
			return fmt.Errorf("impact must reach apply before finish")
		}
		if step.kind != "apply" && (pending[i] || slices.ContainsFunc(a.impacts, func(c impactCall) bool { return c.step == step.id })) {
			if step.next >= 0 {
				pending[step.next] = true
			}
			for _, edge := range step.edges {
				pending[edge.next] = true
			}
			for _, branch := range step.outcomes {
				pending[branch.next] = true
			}
		}
		for _, w := range step.consequences.apply {
			if rulesource.Path(w.path) == "target.stat."+rule.resource+".current" {
				return fmt.Errorf("transition already writes stat.%s.current", rule.resource)
			}
		}
	}
	return nil
}

// Fold the processed outputs, not the rolls. One exception flag on any
// component applies to the hit. Text (e.g. explanations) stays per group.
func addImpactInputs(dst map[string]actionStepValue, fields map[string]exprType, values map[string]actionStepValue, step string) error {
	for name, typ := range fields {
		key := name
		if step != "" {
			key = returnKey(step, name)
		}
		v := values[key]
		if v.Type != typ {
			return fmt.Errorf("missing transition input %s", name)
		}
		if typ == exprBool {
			if dst[name].Text != "true" {
				dst[name] = v
			}
			continue
		}
		n, err := strconv.ParseInt(v.Text, 10, 64)
		var prior int64
		if old, ok := dst[name]; ok {
			prior, _ = strconv.ParseInt(old.Text, 10, 64)
		}
		if err != nil || n < 0 || n > defs.MaxSafeInteger-prior {
			return fmt.Errorf("invalid impact amount")
		}
		dst[name] = impactNumber(prior + n)
	}
	return nil
}

// Only scalar progress is persisted during a save. If both recipients
// roll, hold the first apply until the second decision is ready as well.
type sharedInputs struct {
	Params                   map[string]actionStepValue
	Damage, Amount, Retained int64
}
type impactBoundary struct {
	Before, Other       int64
	Stored, OtherStored bool
	Share               *sharedInputs
	Owners              string
	First               *actionProgress `json:"first,omitempty"`
}

// Explicit edits, including a reset to the preset, can invalidate a pending
// check before a response arrives. No projection of other actors is needed.
func (b *impactBoundary) stale(ss *Session, p *actionProgress, plan compiledAction) bool {
	if p.Request.Target == nil || len(plan.impacts) == 0 {
		return true
	}
	resource := plan.impacts[0].rule.resource
	changed := func(cid string, stored bool, old int64) bool {
		v, ok := ss.CharacterInstances[cid].ResourceCurrent[resource]
		return ok && v.Integer() != old || !ok && stored
	}
	if changed(p.Request.Target.CharacterID, b.Stored, b.Before) {
		return true
	}
	return b.First != nil && (len(p.Shares) == 0 || changed(p.Shares[0].Target.Character, b.OtherStored, b.Other))
}

func (p *actionProgress) validBoundary(plans map[string]compiledAction, a compiledAction) bool {
	c := p.Call
	if len(a.impacts) == 0 || p.Request.Target == nil || p.Step < 0 || p.Step >= len(a.steps) || a.steps[p.Step].kind != "apply" ||
		c.Child == nil || c.Child.Call != nil || c.Child.Check == nil && c.Child.Decision == nil || len(c.Loss) > 0 || p.LossCommitted {
		return false
	}
	id := a.impacts[0].rule.transition
	match := func(child *actionProgress, ref replyTarget) bool {
		req := child.Request
		return id != "" && req.ActionID == id && req.SourceID == "" && req.ActorTokenID == p.Request.ActorTokenID && req.Target != nil && *req.Target == (ActionInstanceRef{CharacterID: ref.Character}) && req.TargetTokenID == ref.Token
	}
	ref := replyTarget{p.Request.TargetTokenID, p.Request.Target.CharacterID}
	if first := c.Boundary.First; first != nil {
		plan := plans[id]
		if c.Count != 2 || c.Done != 1 || c.Boundary.Share == nil || !maps.Equal(c.Child.Params, c.Boundary.Share.Params) ||
			len(p.Shares) == 0 || !match(first, ref) || first.OwnerID != p.OwnerID || first.Request.CharacterID != p.Request.CharacterID ||
			len(first.Rolls) > maxActionSteps || len(first.Results) > maxCompoundResults || first.Check != nil || first.Decision != nil ||
			first.Call != nil || first.Status != "ready" || first.Step < 0 || first.Step >= len(plan.steps) ||
			plan.steps[first.Step].kind != "apply" || plan.steps[first.Step].id != first.StepID ||
			!validSavedStepLocals(plan, first) || !validCallParams(plan.params, first.Params) || !validActionOutcomes(first.Outcomes) {
			return false
		}
		ref = p.Shares[0].Target
	} else if c.Count != 1 || c.Done != 0 || c.Boundary.Share != nil {
		return false
	}
	return match(c.Child, ref)
}

func (r *actionExecution) transitionFrame(p *actionProgress, rule *impactRule, target replyTarget, params map[string]actionStepValue, prior *actionProgress, in *actionStepRequest) (*actionExecution, error) {
	plan := r.session.Ruleset.actionPlans[rule.transition]
	ctx := &actionCallContext{child: true, limits: r.callContext.limits, params: params, manual: p.ManualRolls, forcedCheck: true, deferApply: true, automaticOnly: r.callContext.automaticOnly}
	if prior == nil {
		ctx.limits.Calls++
		if ctx.limits.Calls > maxActionCalls {
			return nil, fmt.Errorf("impact limit exceeded")
		}
	} else if !maps.Equal(params, prior.Params) {
		return nil, errActionTargetRejected
	}
	req := ActionExecutionRequest{ActionID: rule.transition, CharacterID: p.Request.CharacterID, ActorTokenID: p.Request.ActorTokenID, TargetTokenID: target.Token, Target: &ActionInstanceRef{CharacterID: target.Character}}
	child := *r
	child.callContext = ctx
	child.request = req
	child.refs = map[string]ActionInstanceRef{"actor": r.refs["actor"], "target": *req.Target}
	child.result = ActionExecutionResult{ActionID: req.ActionID, actionName: r.registry.Actions[req.ActionID].Name, Actor: r.refs["actor"], Target: req.Target, Trace: r.result.Trace}
	child.frame = &ExpressionFrame{Bindings: maps.Clone(r.frame.Bindings), RNG: r.frame.RNG}
	if target.Character != p.Request.Target.CharacterID {
		ctx.preparation = r.callContext.preparation
		child.spatialEffects = spatialActionEffects{}
		if err := child.bindTarget(r.session.Scenes[p.SceneID], r.session.Members[p.OwnerID], plan.selector, req.Target, child.frame.Bindings, r.actorState, nil); err != nil {
			return nil, err
		}
	}
	if err := bindFrameValues(child.frame.Bindings, "param", params); err != nil {
		return nil, err
	}
	child.bindAddressedEffects(plan)
	if prior != nil && prior.Status == "ready" {
		if err := bindFrameValues(child.frame.Bindings, "local", prior.Locals); err != nil {
			return nil, err
		}
		if err := bindFrameValues(child.frame.Bindings, "result", prior.Results); err != nil {
			return nil, err
		}
		child.result.progress = prior
		return &child, nil
	}
	if _, err := child.runSteps(plan, req, p.OwnerID, prior, in); err != nil {
		return nil, err
	}
	r.plan = child.plan
	return &child, nil
}

func (r *actionExecution) commitTransition(p *actionProgress, child *actionExecution) error {
	q := child.result.progress
	plan := r.session.Ruleset.actionPlans[q.Request.ActionID]
	step := plan.steps[q.Step]
	if q.Status != "ready" || step.kind != "apply" {
		return fmt.Errorf("missing transition apply")
	}
	child.plan = r.plan
	// A choice may precede another recipient's wait. Requote the saved
	// selection against the live draft and pay only with the joint write.
	if plan.hasChoice {
		for _, s := range plan.steps[:q.Step] {
			if s.choice == nil {
				continue
			}
			for _, edge := range s.edges {
				if edge.id != q.Results[s.id].Text || len(edge.cost) == 0 {
					continue
				}
				payment, ok, err := child.choicePayment(q, s.choice, edge, false)
				if err != nil {
					return err
				}
				if !ok {
					return errBudgetInsufficient
				}
				if err = child.payChoice(child.refs[s.choice.role], payment); err != nil {
					return err
				}
			}
		}
	}
	start := len(child.plan.Changes)
	if _, err := child.consequences(actionStepPrefix(q.Step), step.consequences); err != nil {
		return err
	}
	r.plan = child.plan
	for i := start; i < len(r.plan.Changes); i++ {
		if !r.session.Ruleset.areaPlayerWriteAllowed(step.consequences.apply[i-start]) {
			if r.plan.transitionWrites == nil {
				r.plan.transitionWrites = map[int]bool{}
			}
			r.plan.transitionWrites[i] = true
		}
	}
	p.Rolls = append(p.Rolls, q.Rolls...)
	r.callContext.limits.Results -= len(q.Results) + len(q.Locals)
	if r.callContext.limits.Results < 0 {
		return fmt.Errorf("invalid impact result count")
	}
	p.Outcomes = append(p.Outcomes, q.Outcomes...)
	r.result.Outcomes = append(r.result.Outcomes, q.Outcomes...)
	if len(p.Rolls) > maxActionSteps || !validActionOutcomes(p.Outcomes) {
		return fmt.Errorf("impact result limit exceeded")
	}
	return nil
}

func (r *actionExecution) appendTransitionMessage(child *actionExecution, join bool) {
	for i, msg := range child.result.Messages {
		t := child.result.messageTemplates[i]
		n := len(r.result.Messages)
		if join && n > 0 {
			r.result.Messages[n-1] += " " + msg
			prev := r.result.messageTemplates[n-1]
			r.result.messageTemplates[n-1] = &actionMessage{parts: slices.Concat(prev.parts, t.parts), usesTarget: prev.usesTarget || t.usesTarget}
		} else {
			r.result.Messages = append(r.result.Messages, msg)
			r.result.messageTemplates = append(r.result.messageTemplates, t)
		}
	}
}

func (r *actionExecution) transitionImpact(p *actionProgress, a compiledAction, input *actionStepRequest) (*actionExecution, error) {
	rule := a.impacts[0].rule
	fields := r.session.Ruleset.actionPlans[rule.transition].params
	var params map[string]actionStepValue
	for _, c := range a.impacts {
		if _, ok := p.Results[c.result]; !ok {
			continue
		}
		if params == nil {
			params = make(map[string]actionStepValue, len(fields))
		}
		if err := addImpactInputs(params, fields, p.Results, c.step); err != nil {
			return nil, err
		}
	}
	if params == nil {
		return nil, nil
	}
	target := replyTarget{p.Request.TargetTokenID, p.Request.Target.CharacterID}
	before, err := exprScalar(r.frame.Bindings["target.stat."+rule.resource+".current"])
	if err != nil || before.typ != exprNumber || !before.num.IsInt() {
		return nil, errActionTargetRejected
	}
	guard := impactBoundary{Before: before.num.Num().Int64()}
	_, guard.Stored = r.session.CharacterInstances[target.Character].ResourceCurrent[rule.resource]
	if scene := r.session.Scenes[p.SceneID]; scene != nil {
		guard.Owners = strings.Join(scene.Tokens[target.Token].OwnerIDs, "\x00")
	}
	var prev, second *actionProgress
	if p.Call != nil {
		old := p.Call.Boundary
		if old == nil || old.stale(r.session, p, a) || old.Before != guard.Before || old.Owners != guard.Owners {
			return nil, errActionTargetRejected
		}
		guard = *old
		prev = p.Call.Child
		if guard.First != nil {
			prev, second = guard.First, prev
		}
	}
	if len(p.Shares) > 0 {
		part := p.Shares[0]
		live, ok := r.linkedTarget(p, rule)
		if !ok || live.Link != part.Link || live.Target != part.Target || live.Owners != part.Owners {
			return nil, errActionTargetRejected
		}
	}
	primary, err := r.transitionFrame(p, rule, target, params, prev, input)
	if err != nil {
		return nil, err
	}
	if primary.result.progress.Status == "waiting" {
		p.Call = &actionCallState{Count: 1, Boundary: &guard, Child: primary.result.progress}
		p.Status = "waiting"
		return nil, nil
	}
	var linked *actionExecution
	if len(p.Shares) > 0 {
		ref := p.Shares[0].Target
		if guard.Share == nil {
			total := sharedImpact{inputs: map[string]actionStepValue{}}
			if err := r.calculateShares(p, a, &total); err != nil {
				return nil, err
			}
			guard.Share = &sharedInputs{total.inputs, total.damage, total.amount, total.retained}
			input = nil
		}

		linked, err = r.transitionFrame(p, rule, ref, guard.Share.Params, second, input)
		if err != nil {
			return nil, err
		}
		r.plan.linkedTarget = &ref
		if linked.result.progress.Status == "waiting" {
			now, err := exprScalar(linked.frame.Bindings["target.stat."+rule.resource+".current"])
			if err != nil || now.typ != exprNumber {
				return nil, errActionTargetRejected
			}
			guard.Other = now.num.Num().Int64()
			_, guard.OtherStored = r.session.CharacterInstances[ref.Character].ResourceCurrent[rule.resource]
			guard.First = primary.result.progress
			p.Call = &actionCallState{Count: 2, Done: 1, Boundary: &guard, Child: linked.result.progress}
			p.Status = "waiting"
			return nil, nil
		}
	}
	if err := r.commitTransition(p, primary); err != nil {
		return nil, err
	}
	if linked != nil {
		if err := r.commitTransition(p, linked); err != nil {
			return nil, err
		}
		x := guard.Share
		r.impactNotice(splitNotice(r.session.CharacterInstances[p.Shares[0].Target.Character].Name, x.Retained, x.Amount, x.Damage))
		r.appendTransitionMessage(linked, true)
		p.Shares = nil
	}
	p.Call = nil
	return primary, nil
}
