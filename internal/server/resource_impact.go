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

// A pure named calculation can describe how to split its input, and which
// self-sourced effect listens to the caller's actual resource write.
type impactRule struct {
	resource, amount, link, loss, gain, watch, after string
	share                                            callExpression
}
type impactCall struct {
	step, action, result string
	rule                 *impactRule
}

func parseImpactRule(raw any) (*impactRule, error) {
	f, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("impact requires a table")
	}
	if err := defs.CheckStepFields(f, "resource amount link share loss gain watch after"); err != nil {
		return nil, err
	}
	rule := &impactRule{}
	var err error
	if rule.resource, err = callReference(f["resource"], "stat"); err != nil {
		return nil, err
	}
	if f["link"] != nil || f["share"] != nil || f["amount"] != nil || f["loss"] != nil || f["gain"] != nil {
		if rule.link, err = callReference(f["link"], "effect"); err != nil {
			return nil, err
		}
		for key, field := range map[string]*string{"amount": &rule.amount, "loss": &rule.loss, "gain": &rule.gain, "share": &rule.share.source} {
			if *field, err = rulesource.String(f, key, key != "gain"); err != nil {
				return nil, err
			}
		}
		rule.share.typ = exprNumber
	}
	if f["watch"] != nil || f["after"] != nil || rule.link == "" {
		if rule.watch, err = callReference(f["watch"], "effect"); err != nil {
			return nil, err
		}
		if rule.after, err = callReference(f["after"], "action"); err != nil {
			return nil, err
		}
	}
	return rule, nil
}

func (a *compiledAction) impactRule() *impactRule {
	if len(a.steps) > 0 {
		return a.steps[0].impact
	}
	return nil
}

func (rule *impactRule) validate(s *RulesetSnapshot, a compiledAction) error {
	stat := s.Registry.Stats[rule.resource]
	if !stat.IsResource() || stat.Type != defs.StatTypeInteger || a.selector != "select(character)" || !a.spatialPolicy.disabled || len(a.returns) == 0 || len(a.steps) != 2 || a.steps[1].kind != "finish" || len(a.steps[0].locals) > 0 {
		return fmt.Errorf("expected integer resource and non-spatial target/finish calculation")
	}
	if rule.link != "" && (s.Registry.Effects[rule.link] == nil || a.params[rule.amount] != exprNumber || a.returns[rule.loss] != exprNumber || rule.gain != "" && a.returns[rule.gain] != exprNumber || rule.share.program == nil || rule.share.program.UsesRandom) {
		return fmt.Errorf("expected link effect, numeric input, pure share and numeric loss/gain outputs")
	}
	if rule.after == "" {
		return nil
	}
	follow := s.actionPlans[rule.after]
	if s.Registry.Effects[rule.watch] == nil || !follow.callOnly || follow.selector != "select(character)" || !follow.spatialPolicy.disabled || len(follow.params) != 1 || follow.params["loss"] != exprNumber || len(follow.returns) != 0 || len(follow.costs)+len(follow.modes) > 0 || follow.reaction != nil || follow.movement != nil {
		return fmt.Errorf("expected watch effect and a costless internal action with numeric loss")
	}
	for _, step := range follow.steps {
		block := step.consequences
		if step.call != nil || step.kind == "choice" || step.kind == "roll" && (step.check == nil || step.check.role != "target" || step.check.compare == "versus") ||
			block.removeEffect != "" && block.removeEffect != rule.watch || block.grant != nil || block.area != nil || block.door != "" || block.consume ||
			slices.ContainsFunc(block.apply, func(w *actionApply) bool { return w.path[0] != "target" }) {
			return fmt.Errorf("after supports recipient checks, target changes and removal of the watched effect")
		}
	}
	return nil
}

// These are frozen inputs, not writes or pointers to live character data.
// Several components of one hit may use the same link. Never chain a share.
type impactShare struct {
	Step, Link, Owners string
	Target             replyTarget
	Retained           int64
	Params             map[string]actionStepValue
}

func (a actionAudience) seesLinkedTarget(target replyTarget) bool {
	t := a.scene.tokenAt(target.Token, a.at)
	return t.ID != "" && !t.Hidden && t.CharacterInstanceID == target.Character && a.seesTargetToken(t)
}

func (r *actionExecution) linkedTarget(p *actionProgress, rule *impactRule) (impactShare, bool) {
	ss := r.session
	target := ss.CharacterInstances[p.Request.Target.CharacterID]
	var active *ActiveEffects
	for _, e := range target.TimedEffects {
		if e.EffectID != rule.link || !e.activeAddressed() || e.ParentID == "" || e.Source.ItemID != "" {
			continue
		}
		if def := r.registry.mechanics.effects[rule.link]; def != nil && def.unique {
			// The same unique grant must determine both the stat bonus
			// and the recipient, even when two providers cast it.
			if active == nil {
				var err error
				_, active, err = r.registry.characterGrants(target, nil, true)
				if err != nil || active == nil {
					break
				}
			}
			if timedEffectIsSuppressed(active, def, e) {
				continue
			}
		}
		source := ss.CharacterInstances[e.Source.CharacterID]
		if source.ID == "" || source.ID == target.ID || source.ID == p.Request.CharacterID || effectLinkBroken(source, r.registry, e) ||
			!slices.ContainsFunc(source.TimedEffects, func(parent TimedEffect) bool { return parent.ID == e.ParentID && parent.activeAddressed() }) {
			break
		}
		var idsBuf [1]string
		ids := ss.sceneTokensForCharacter(source.ID, p.SceneID, idsBuf[:0])
		if len(ids) != 1 {
			break
		}
		ref := replyTarget{ids[0], source.ID}
		a := r.callContext.audience
		if a == nil || !a.seesLinkedTarget(ref) || !a.seesCharacter(source.ID, false) {
			break
		}
		t := a.scene.Tokens[ref.Token]
		if p.InCombat && !initiativeContains(a.scene, t.ID) || reactionController(ss, a.scene, t) == "" {
			break
		}
		if current, ok := source.ResourceCurrent[rule.resource]; ok && current.Integer() <= 0 {
			break
		}
		return impactShare{Target: ref, Link: e.ID, Owners: strings.Join(t.OwnerIDs, "\x00")}, true
	}
	return impactShare{}, false
}

func (r *actionExecution) prepareShare(p *actionProgress, rule *impactRule) error {
	parent := r.callContext.parent
	if p.OffMap || parent.Request.Target == nil || len(r.session.CharacterInstances[parent.Request.Target.CharacterID].TimedEffects) == 0 {
		return nil
	}
	share, ok := r.linkedTarget(parent, rule)
	if !ok {
		return nil
	}
	source := r.session.CharacterInstances[share.Target.Character]
	if _, stored := source.ResourceCurrent[rule.resource]; !stored {
		preset := r.registry.Presets[source.PresetID]
		state, err := resourceState(source, &preset, r.registry)
		if err != nil {
			return err
		}
		if state.Resources[rule.resource].Current.Integer() <= 0 {
			return nil
		}
	}
	amount, err := strconv.ParseInt(p.Params[rule.amount].Text, 10, 64)
	if err != nil {
		return fmt.Errorf("impact needs an integer input")
	}
	if amount <= 0 {
		return nil
	}
	v, err := r.frame.Evaluate(rule.share.program)
	if err != nil || v.typ != exprNumber || !v.num.IsInt() || !v.num.Num().IsInt64() || v.num.Sign() < 0 || v.num.Num().Int64() > amount {
		return fmt.Errorf("share must be an integer within the input")
	}
	n := v.num.Num().Int64()
	if n == 0 {
		return nil
	}
	r.callContext.limits.Ops++
	if r.callContext.limits.Ops > maxCompoundOps {
		return fmt.Errorf("compound operation limit exceeded")
	}
	share.Step = parent.StepID
	share.Retained = amount - n
	share.Params = maps.Clone(p.Params)
	share.Params[rule.amount] = impactNumber(n)
	parent.Shares = append(parent.Shares, share)
	p.Params[rule.amount] = impactNumber(amount - n)
	r.frame.Bindings[rulesource.Path([]string{"param", rule.amount})] = amount - n
	return nil
}

func (a *compiledAction) shareCall(step string) (impactCall, bool) {
	for _, c := range a.impacts {
		if c.step == step && c.rule.link != "" {
			return c, true
		}
	}
	return impactCall{}, false
}

func (p *actionProgress) validPendingImpact(plans map[string]compiledAction, a compiledAction) bool {
	if p.LossCommitted && p.Call == nil || len(p.Shares) > len(a.impacts) {
		return false
	}
	if len(p.Shares) == 0 && p.Reduction == nil {
		return true
	}
	if p.Request.Target == nil || p.Request.TargetTokenID == "" || p.LossCommitted {
		return false
	}
	if d := p.Reduction; d != nil {
		o := d.Option
		r := plans[o.ActionID].reaction
		if r == nil || r.Help == nil || r.Help.Effect != "reduce" || o.Character != p.Request.Target.CharacterID || o.Token != p.Request.TargetTokenID || o.ID == "" ||
			d.Before <= 0 || d.After != r.Help.reducedTotal(d.Before) || p.Results[d.Step] != impactNumber(d.After) ||
			!slices.ContainsFunc(a.steps[:p.Step], func(s actionStep) bool { return s.id == d.Step && s.reducible && s.rollInfo.kind == r.Help.Kind }) {
			return false
		}
	}
	for i, part := range p.Shares {
		call, ok := a.shareCall(part.Step)
		if !ok || part.Link == "" || part.Target.Character == "" || part.Target.Token == "" || part.Target != p.Shares[0].Target || part.Link != p.Shares[0].Link ||
			slices.ContainsFunc(p.Shares[:i], func(prior impactShare) bool { return prior.Step == part.Step }) ||
			!validCallParams(plans[call.action].params, part.Params) {
			return false
		}
		if _, ok := p.Results[call.result]; !ok {
			return false
		}
	}
	return true
}

func (r *actionExecution) writeShares(p *actionProgress, a compiledAction) error {
	first := p.Shares[0]
	var resource string
	var damage, heal, amount, retained int64
	for _, part := range p.Shares {
		c, ok := a.shareCall(part.Step)
		if !ok || part.Target != first.Target || part.Link != first.Link || resource != "" && resource != c.rule.resource {
			return errActionTargetRejected
		}
		rule := c.rule
		resource = rule.resource
		live, ok := r.linkedTarget(p, rule)
		if !ok || live.Target != part.Target || live.Link != part.Link || live.Owners != part.Owners {
			return errActionTargetRejected
		}
		ctx := &actionCallContext{child: true, preparation: r.callContext.preparation, limits: r.callContext.limits, params: part.Params}
		ctx.limits.Calls++
		if ctx.limits.Calls > maxActionCalls {
			return fmt.Errorf("compound call limit exceeded")
		}
		req := ActionExecutionRequest{ActionID: c.action, CharacterID: p.Request.CharacterID, ActorTokenID: p.Request.ActorTokenID, TargetTokenID: part.Target.Token, Target: &ActionInstanceRef{CharacterID: part.Target.Character}}
		out, err := executeActionFrame(r.session, p.SceneID, r.session.Members[p.OwnerID], req, r.frame.RNG, nil, nil, ctx)
		if err != nil {
			return err
		}
		if part.Retained < 0 || part.Retained > defs.MaxSafeInteger-retained {
			return fmt.Errorf("invalid impact input")
		}
		retained += part.Retained
		for _, field := range []struct {
			value actionStepValue
			total *int64
		}{
			{part.Params[rule.amount], &amount}, {out.outputs[rule.loss], &damage}, {out.outputs[rule.gain], &heal},
		} {
			if field.total == &heal && rule.gain == "" {
				continue
			}
			n, err := strconv.ParseInt(field.value.Text, 10, 64)
			if err != nil || n < 0 || n > defs.MaxSafeInteger-*field.total {
				return fmt.Errorf("invalid impact output")
			}
			*field.total += n
		}
	}
	path, _ := rulesource.ParsePath("stat." + resource + ".current")
	field := rulesource.Path(path)
	if !slices.ContainsFunc(r.plan.Changes, func(c ActionChange) bool { return c.Instance == *p.Request.Target && c.Field == field }) {
		return fmt.Errorf("missing primary impact write")
	}
	draft := r.draft(first.Target.Character)
	before, write, err := r.savedStat(&draft, path)
	if err != nil || before.Integer() <= 0 {
		return errActionTargetRejected
	}
	delta := heal - min(before.Integer(), damage)
	if delta > defs.MaxSafeInteger-before.Integer() {
		return fmt.Errorf("impact exceeds resource bounds")
	}
	after := defs.IntegerStatValue(before.Integer() + delta)
	if err := write(after); err != nil {
		return err
	}
	r.plan.replacements[draft.ID] = draft
	r.plan.linkedTarget = &first.Target
	r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: ActionInstanceRef{CharacterID: draft.ID}, Field: field, Before: before, After: after})
	r.impactNotice(fmt.Sprintf("До защиты у цели %d. %s · доля %d. После защиты %d. %s %+d.", retained, draft.Name, amount, damage, r.registry.Stats[resource].Name, delta))
	p.Shares = nil
	return nil
}
