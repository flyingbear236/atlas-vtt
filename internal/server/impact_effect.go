package server

import (
	"fmt"
	"maps"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// An ordinary periodic formula writes a final value. Only a declared impact
// supplies the formula as an input to a named calculation instead.
type effectImpact struct {
	action, amount string
	args           map[string]actionStepValue
}

func (s *RulesetSnapshot) compileEffectImpact(e *compiledEffect, raw any) error {
	f, ok := raw.(map[string]any)
	if !ok || e == nil || e.periodic == nil {
		return fmt.Errorf("impact requires a periodic effect")
	}
	if err := defs.CheckStepFields(f, "action amount args"); err != nil {
		return err
	}
	id, err := callReference(f["action"], "action")
	if err != nil {
		return err
	}
	a := s.actionPlans[id]
	rule := a.impactRule()
	amount, err := rulesource.String(f, "amount", true)
	if err != nil || rule == nil || rule.transition == "" || a.params[amount] != exprNumber || rulesource.Path(e.periodic.path) != "target.stat."+rule.resource+".current" {
		return fmt.Errorf("expected a matching resource, numeric input and transition")
	}
	if slices.ContainsFunc(s.actionPlans[rule.transition].steps, func(step actionStep) bool { return step.kind == "choice" }) {
		return fmt.Errorf("an autonomous effect cannot make a recipient choice")
	}
	// A tick can run as an area grant. A loss listener must not let it
	// bypass the ordinary area write policy.
	for _, step := range s.actionPlans[rule.after].steps {
		for _, w := range step.consequences.apply {
			if !s.areaPlayerWriteAllowed(w) {
				return fmt.Errorf("effect loss listener requires target resources")
			}
		}
	}
	args, ok := f["args"].(map[string]any)
	if !ok && f["args"] != nil {
		return fmt.Errorf("invalid impact arguments")
	}
	params := map[string]actionStepValue{amount: impactNumber(0)}
	for k, raw := range args {
		v, err := exprScalar(raw)
		if err != nil || k == amount {
			return fmt.Errorf("invalid impact argument %q", k)
		}
		params[k], err = freezeActionStepValue(v)
		if err != nil {
			return err
		}
	}
	if !validCallParams(a.params, params) {
		return fmt.Errorf("impact arguments do not match action.%s", id)
	}
	e.impact = &effectImpact{id, amount, params}
	return nil
}

// Ticks may run without a scene, member or live source. Use the same
// recipient draft and check executor, with no optional personal spending.
func (r *actionExecution) applyEffectImpact(spec *effectImpact, a *actionApply, parent *actionExecution) error {
	plan := r.session.Ruleset.actionPlans[spec.action]
	rule := plan.impactRule()
	ref := r.refs["target"]
	r.refs["actor"] = ref
	r.request = ActionExecutionRequest{ActionID: spec.action, CharacterID: ref.CharacterID, Target: &ref}
	r.result = ActionExecutionResult{ActionID: spec.action, Actor: ref, Target: &ref}
	if parent != nil {
		r.frame.RNG = parent.frame.RNG
	}
	key := "target.stat." + rule.resource + ".current"
	r.frame.Bindings["value"] = r.frame.Bindings[key]
	value, err := r.frame.Evaluate(a.formula)
	delete(r.frame.Bindings, "value")
	if err != nil {
		return err
	}
	if value.typ != exprNumber || !value.num.IsInt() || value.num.Sign() < 0 {
		return fmt.Errorf("expected a nonnegative impact")
	}
	params := maps.Clone(spec.args)
	params[spec.amount], err = freezeActionStepValue(value)
	if err != nil {
		return err
	}
	r.callContext = &actionCallContext{child: true, limits: &actionCompoundState{Calls: 1}, params: params, automaticOnly: true, forcedCheck: true}
	if err = bindFrameValues(r.frame.Bindings, "param", params); err != nil {
		return err
	}
	r.bindAddressedEffects(plan)
	if _, err = r.runSteps(plan, r.request, "", nil, nil); err != nil {
		return err
	}
	p := r.result.progress
	inputs := map[string]actionStepValue{}
	if err = addImpactInputs(inputs, r.session.Ruleset.actionPlans[rule.transition].params, r.result.outputs, ""); err != nil {
		return err
	}
	child, err := r.transitionFrame(p, rule, replyTarget{Character: ref.CharacterID}, inputs, nil, nil)
	if err != nil {
		return err
	}
	if err = r.commitTransition(p, child); err != nil {
		return err
	}
	if rule.watch != "" {
		if err = r.afterEffectImpact(rule, ref); err != nil {
			return err
		}
	}
	// Area recipients may be hidden. Their deltas use the area projection.
	if parent != nil && parent.result.Target != nil && *parent.result.Target == ref {
		for i := range r.plan.transitionWrites {
			if parent.plan.transitionWrites == nil {
				parent.plan.transitionWrites = map[int]bool{}
			}
			parent.plan.transitionWrites[len(parent.plan.Changes)+i] = true
		}
		parent.result.Outcomes = append(parent.result.Outcomes, r.result.Outcomes...)
		parent.appendTransitionMessage(child, false)
		if follow := r.result.progress; follow != p {
			parent.appendTransitionMessage(r, false)
			p.Rolls = append(p.Rolls, follow.Rolls...)
		}
		if q := parent.result.progress; q != nil {
			q.Rolls = append(q.Rolls, p.Rolls...)
			q.Outcomes = append(q.Outcomes, r.result.Outcomes...)
			if len(q.Rolls) > maxActionSteps || !validActionOutcomes(q.Outcomes) {
				return fmt.Errorf("impact result limit exceeded")
			}
		}
	}
	return nil
}

func (r *actionExecution) afterEffectImpact(rule *impactRule, ref ActionInstanceRef) error {
	c := r.plan.replacements[ref.CharacterID]
	for _, e := range c.TimedEffects {
		if e.EffectID != rule.watch || e.Source != ref || !e.activeAddressed() {
			continue
		}
		for _, change := range r.plan.Changes {
			if change.Field != "stat."+rule.resource+".current" {
				continue
			}
			amount := change.Before.Integer() - change.After.Integer()
			if amount <= 0 {
				return nil
			}
			if err := r.bindActorDraft(c); err != nil {
				return err
			}
			r.callContext.loss = &lossResponse{Target: replyTarget{Character: c.ID}, Effect: e.ID, Amount: amount}
			r.callContext.params = map[string]actionStepValue{"loss": impactNumber(amount)}
			if err := bindFrameValues(r.frame.Bindings, "param", r.callContext.params); err != nil {
				return err
			}
			r.request.ActionID = rule.after
			plan := r.session.Ruleset.actionPlans[rule.after]
			r.bindAddressedEffects(plan)
			_, err := r.runSteps(plan, r.request, "", nil, nil)
			return err
		}
	}
	return nil
}
