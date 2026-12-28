package server

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"
)

// Keep both identities across the pause. A new occupant of the same token
// cannot inherit an offered target. Names and visibility are projected live.
type replyTarget struct {
	Token, Character string
}

type replyTargetView struct {
	TokenID string `json:"tokenId"`
	Name    string `json:"name"`
}

func validHelpSelection(in *actionStepRequest, choose bool) bool {
	copy := *in
	if choose {
		if in.TargetTokenID == "" {
			return false
		}
		copy.TargetTokenID = ""
	}
	return !hasCallSelection(&copy)
}

func supportsRecipient(step actionStep) bool {
	return step.reducible || step.check != nil && step.rollInfo != nil && step.check.compare == "threshold" && step.check.pools[0] == nil
}

func (r *actionExecution) recipientOptions(p *actionProgress, step actionStep, options []helpOption, final bool) []helpOption {
	ss := r.session
	if len(ss.Ruleset.recipientChecks) == 0 || !p.InCombat || p.OffMap || p.Request.TargetTokenID == "" || !supportsRecipient(step) {
		return options
	}
	if c := r.callContext; c == nil || c.reaction || c.forcedCheck || c.parent != nil && ss.Ruleset.actionPlans[c.parent.Request.ActionID].steps[c.parent.Step].call.commit != "each" {
		return options
	}
	scene := ss.Scenes[p.SceneID]
	t := scene.Tokens[p.Request.TargetTokenID]
	early := p.Check == nil
	// Use the sources already resolved when binding this exact target.
	for _, src := range r.targetSources {
		rule := ss.Ruleset.recipientChecks[src.ActionID]
		if rule == nil {
			continue
		}
		h := rule.Help
		reply := h.Effect == "reply"
		if step.reducible != (h.Effect == "reduce") || early && !h.Early || !early && reply != final || h.Kind != "" && h.Kind != step.rollInfo.kind || h.Tag != "" && !r.recipientCheckTag(p, step, h.Tag) ||
			!step.reducible && !reply && (h.Bonus < 0) != (step.check.role == "actor") {
			continue
		}
		// An outcome-dependent intervention may only probe a hidden defence
		// derived from the recipient's own sheet.
		if !step.reducible && !reply && step.check.hideThreshold && (len(step.check.other.Dependencies) == 0 || slices.ContainsFunc(step.check.other.Dependencies, func(key string) bool { return !strings.HasPrefix(key, "target.stat.") })) {
			continue
		}
		mode, _ := rule.policy(ss, t, src, r.registry)
		if mode != "auto" && (mode == "manual" && !early || automaticSide(scene, checkSide{TokenID: t.ID}) || automaticSide(scene, checkSide{TokenID: p.Request.ActorTokenID})) {
			continue
		}
		o := helpOption{ActionSource: src, Character: t.CharacterInstanceID, Token: t.ID, Owners: strings.Join(t.OwnerIDs, "\x00"), Object: preferenceContext(ss, t, src, r.registry).Object, Policy: mode}
		if !early && (reply || len(options) == 0) && !o.useful(p.Check, step.check, h, 0) {
			continue
		}
		if ok, _ := o.eligible(ss, p, r.registry); ok == nil || !o.canReceive(ss, p) {
			continue
		}
		if _, ok, err := r.helpPrice(o, rule, false); !ok || err != nil {
			continue
		}
		if reply {
			o.Controller = o.controller(ss, p)
			o.Targets = o.replyTargets(ss, p, rule)
			if len(o.Targets) == 0 {
				continue
			}
		}
		o.ID = id()
		index := len(options)
		for index > 0 && ss.Ruleset.actionPlans[options[index-1].ActionID].reaction.Priority < rule.Priority {
			index--
		}
		if index < maxCheckHelpers {
			options = slices.Insert(options, index, o)
			options = options[:min(len(options), maxCheckHelpers)]
		}
	}
	return options
}

// A wrapper may classify the same shared check differently (e.g. a
// melee or ranged weapon attack). A rule can match the roll or action tag.
func (r *actionExecution) recipientCheckTag(p *actionProgress, step actionStep, tag string) bool {
	if slices.Contains(step.rollInfo.tags, tag) || slices.Contains(r.registry.Actions[p.Request.ActionID].Tags, tag) {
		return true
	}
	return r.callContext.parent != nil && slices.Contains(r.registry.Actions[r.callContext.parent.Request.ActionID].Tags, tag)
}

func (o helpOption) controller(ss *Session, p *actionProgress) string {
	scene := ss.Scenes[p.SceneID]
	return reactionController(ss, scene, scene.Tokens[o.Token])
}

func reactionController(ss *Session, scene *Scene, t Token) string {
	for _, uid := range t.OwnerIDs {
		if m := ss.Members[uid]; m != nil && !m.Revoked && memberCanControlToken(m, t) && sceneVisible(scene, m) {
			return uid
		}
	}
	if len(t.OwnerIDs) != 0 {
		return ""
	}
	var gm string
	for uid, m := range ss.Members {
		if memberIsGM(m) && (gm == "" || uid < gm) {
			gm = uid
		}
	}
	return gm
}

func (o helpOption) replyRequest(target replyTarget) ActionExecutionRequest {
	req := ActionExecutionRequest{ActorTokenID: o.Token, CharacterID: o.Character, ActionID: o.ActionID, SourceID: o.SourceID}
	if target.Token != "" {
		req.TargetTokenID = target.Token
		req.Target = &ActionInstanceRef{CharacterID: target.Character}
	}
	return req
}

func (o helpOption) replyAudience(ss *Session, p *actionProgress) (actionAudience, bool) {
	scene := ss.Scenes[p.SceneID]
	viewer := reactionPeer(ss, scene, reactionFrame{Owner: o.Controller, Request: o.replyRequest(replyTarget{})})
	if viewer.member == nil || viewer.member.Revoked || !sceneVisible(scene, viewer.member) {
		return actionAudience{}, false
	}
	a := audienceForAction(ss, viewer)
	ok, _ := a.helpAccess(p, o)
	return a, ok
}

func (o helpOption) replyTargets(ss *Session, p *actionProgress, rule *reactionRule) []replyTarget {
	a, ok := o.replyAudience(ss, p)
	if !ok {
		return nil
	}
	scene := a.scene
	owner := scene.Tokens[o.Token]
	scale := scene.MapTools.Calibration.MetersPerUnit
	if scale <= 0 {
		return nil
	}
	candidates := []Token{scene.Tokens[p.Request.ActorTokenID]}
	if rule.Help.Strategy == "choose" {
		d := rule.Radius / scale
		candidates = scene.ensureRuntime().queryAt(SceneRegion{Left: owner.X - d, Right: owner.X + d, Top: owner.Y - d, Bottom: owner.Y + d}, a.at)
		slices.SortFunc(candidates, func(x, y Token) int { return cmp.Compare(x.ID, y.ID) })
	}
	plan := ss.Ruleset.actionPlans[o.ActionID]
	run := actionExecution{callContext: &actionCallContext{reaction: true}}
	if run.prepare(ss, p.SceneID, a.peer.member, o.replyRequest(replyTarget{}), nil) != nil || run.checkActionCombat() != nil {
		return nil
	}
	var targets []replyTarget
	for _, t := range candidates {
		if !o.visibleReplyTarget(a, t, rule) {
			continue
		}
		target := replyTarget{Token: t.ID, Character: t.CharacterInstanceID}
		if run.checkCandidate(scene, a.peer.member, plan, o.replyRequest(target), false) == nil {
			targets = append(targets, target)
			if len(targets) == maxCheckHelpers {
				break
			}
		}
	}
	return targets
}

func (o helpOption) visibleReplyTarget(a actionAudience, t Token, rule *reactionRule) bool {
	owner := a.scene.Tokens[o.Token]
	scale := a.scene.MapTools.Calibration.MetersPerUnit
	return t.ID != "" && t.CharacterInstanceID != "" && t.CharacterInstanceID != o.Character && !t.Hidden && t.Opacity > 0 && t.FloorID == owner.FloorID &&
		scale > 0 && math.Hypot(t.X-owner.X, t.Y-owner.Y)*scale <= rule.Radius && a.seesTargetToken(t) &&
		a.allowsTargetWrites(a.session.Ruleset.actionPlans[o.ActionID].targetAccess, &ActionInstanceRef{CharacterID: t.CharacterInstanceID}) &&
		reactionSees(a.session, a.scene, owner, t)
}

func (r *actionExecution) offerReply(p *actionProgress, step actionStep) bool {
	var options []helpOption
	if p.Help != nil {
		o := p.Help.Options[0]
		if rule, _ := o.eligible(r.session, p, r.registry); rule != nil && o.Joined && rule.Help.Effect == "reply" && o.useful(p.Check, step.check, rule.Help, 0) {
			options = []helpOption{o}
		}
	} else {
		options = r.recipientOptions(p, step, nil, true)
	}
	p.Help = nil
	if len(options) == 0 {
		return false
	}
	o := options[0]
	p.Help = &helpPhase{Options: options, Final: true, Waiting: !o.Joined && o.Policy == "ask"}
	if p.Help.Waiting {
		p.Help.Request = id()
		c := p.Check
		c.Retry, c.Bonus, c.Generation = false, false, 0
		c.Sides[0].RequestID = ""
		c.Deadline = r.session.gameNow(p.SceneID, time.Now()).Add(r.session.Ruleset.actionPlans[o.ActionID].reaction.Timeout)
	}
	return true
}

func (h *helpPhase) replySelection(input *actionStepRequest) (helpOption, bool) {
	for i, o := range h.Options {
		if i != 0 && !h.alternative(o) || h.requestID(i) != input.RequestID {
			continue
		}
		for _, t := range o.Targets {
			if t.Token == input.TargetTokenID {
				o.Targets = []replyTarget{t}
				o.Controller = input.controller
				return o, true
			}
		}
	}
	return helpOption{}, false
}

// An optional reply is a separate command-sized frame. A stale target or
// failed precondition discards only this frame, never the committed check.
func (r *compoundExecution) runReply(p *actionProgress, o helpOption, depth int) {
	if len(o.Targets) != 1 || depth >= maxActionCallDepth || r.limits.Calls >= maxActionCalls {
		return
	}
	ss := r.audience.session
	a, ok := o.replyAudience(ss, p)
	if !ok {
		return
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return
	}
	rule, _ := o.eligible(ss, p, reg)
	step := ss.Ruleset.actionPlans[p.Request.ActionID].steps[p.Step]
	if rule == nil || rule.Help.Effect != "reply" || !o.useful(p.Check, step.check, rule.Help, 0) {
		return
	}
	target := o.Targets[0]
	t := a.scene.Tokens[target.Token]
	req := o.replyRequest(target)
	if t.CharacterInstanceID != target.Character || !o.visibleReplyTarget(a, t, rule) || a.validateActionActorTarget(req) != nil || a.validateSpatialRequest(req) != nil {
		return
	}
	// Reserve the reply itself before any calculation inside it. A rejected
	// optional reply must not consume the interrupted action's budget.
	if depth+1 == maxActionCallDepth && len(ss.Ruleset.actionPlans[req.ActionID].impacts) != 0 {
		return
	}
	limits := r.limits
	limits.Calls++
	ctx := &actionCallContext{reaction: true, reservation: o.ID, limits: &limits, preparation: &r.preparation, audience: &a, automaticOnly: true}
	result, err := executeActionFrame(ss, p.SceneID, a.peer.member, req, r.server.rollService.rng, nil, nil, ctx)
	if err != nil || result.progress != nil && result.progress.Status != "completed" {
		return
	}
	parent := r.audience
	r.audience = a
	defer func() { r.audience = parent }()
	frame := compoundFrame{child: true, depth: depth + 1, id: o.ID, parentStep: p.StepID, iteration: 1, displayName: result.actionName}
	err = r.checkpoint(req, result, frame, 0)
	if err == nil {
		r.limits = limits
		r.completed = len(r.commits)
		if q := result.progress; q != nil && result.Plan != nil {
			if losses := r.lossResponses(q, result.Plan); len(losses) > 0 {
				q.LossCommitted = true
				q.Call = &actionCallState{Count: len(losses), Loss: losses, Sum: "0"}
				frame.automaticOnly = true
				if out, err := r.advanceLoss(q, frame, nil); err != nil {
					r.server.diagnosticActionResult(Command{SceneID: p.SceneID}, out, err, 0)
				}
			}
		}
	}
}
