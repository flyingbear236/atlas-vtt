package server

import (
	"fmt"
	"slices"
)

// Deliberately excludes owner IDs, internal item IDs and the eligibility
// expression. A waiting initiator only receives the phase and its clock.
type helpView struct {
	Targets             []replyTargetView   `json:"targets,omitempty"`
	Initiator           string              `json:"initiator,omitempty"`
	Description         string              `json:"description,omitempty"`
	Committed           bool                `json:"committed,omitempty"`
	RequestID           string              `json:"requestId,omitempty"`
	Helper              string              `json:"helper,omitempty"`
	Name                string              `json:"name,omitempty"`
	Target              string              `json:"target,omitempty"`
	Effect              string              `json:"effect,omitempty"`
	Price               *actionProgressCost `json:"price,omitempty"`
	Bonus               int64               `json:"bonus,omitempty"`
	Sides               int64               `json:"sides,omitempty"`
	Face                int                 `json:"face,omitempty"`
	Total               int64               `json:"total"`
	Alternative         int                 `json:"alternative,omitempty"`
	AlternativeTotal    *int64              `json:"alternativeTotal,omitempty"`
	AlternativeSelected int                 `json:"alternativeSelected,omitempty"`
	Threshold           *int64              `json:"threshold,omitempty"`
	Early               bool                `json:"early,omitempty"`
	Joined              bool                `json:"joined,omitempty"`
	SkipOnly            bool                `json:"skipOnly,omitempty"`
}

func (o helpOption) label(ss *Session, reg EffectiveRegistry) string {
	name := reg.Actions[o.ActionID].Name
	if o.SourceID != "" {
		for i, item := range effectiveCharacterConfig(ss.CharacterInstances[o.Character], reg).Inventory {
			if item.ID != o.SourceID {
				continue
			}
			if title := reg.mechanics.objects[item.ObjectID].actionUI[o.ActionID].Name; title != "" {
				name = title
			}
			return fmt.Sprintf("%s · %s №%d", name, inventoryItemName(reg.Objects, item), i+1)
		}
	}
	return name
}

func (h *helpPhase) joinedBy(character string) bool {
	return slices.ContainsFunc(h.Options, func(o helpOption) bool { return o.Character == character && o.Joined })
}

func (a actionAudience) helpAccess(p *actionProgress, o helpOption) (bool, bool) {
	if a.peer.member.Revoked || !a.seesCheck(p) {
		return false, false
	}
	t := a.scene.Tokens[o.Token]
	if !o.matches(t) || !peerCanControlToken(a.peer, t) || !a.seesTargetToken(t) {
		return false, false
	}
	gm := peerCanReadTrace(a.peer)
	return tokenOwnedBy(t, a.peer.member.ID) || gm && len(t.OwnerIDs) == 0, gm
}

// Do not make a mandatory save or an opposed roll cancellable just
// because another participant has an optional reaction.
func (p *actionProgress) canCancelBeforeRoll(ss *Session) bool {
	// The cancel control must not reveal that a nearby helper is ready.
	if !p.ManualRolls || !p.InCombat || p.Check == nil || len(p.Check.Sides) != 1 || p.Check.Sides[0].Die.Role != "actor" || p.Check.Sides[0].Die.rolled() {
		return false
	}
	steps := ss.Ruleset.actionPlans[p.Request.ActionID].steps
	if p.Step < 0 || p.Step >= len(steps) {
		return false
	}
	info := steps[p.Step].rollInfo
	return steps[p.Step].check != nil && (len(ss.Ruleset.recipientChecks) > 0 && p.Request.TargetTokenID != "" && supportsRecipient(steps[p.Step]) || ss.Ruleset.helpRadius[""] > 0 || info != nil && ss.Ruleset.helpRadius[info.kind] > 0)
}

func (p *actionProgress) beforeCheck() bool {
	if p.Help == nil || p.Help.Waiting || !p.ManualRolls {
		return false
	}
	if p.Check != nil {
		for _, s := range p.Check.Sides {
			if s.Die.rolled() {
				return false
			}
		}
	}
	return true
}

func (a actionAudience) projectHelp(root, p *actionProgress, step actionStep, owner bool) *actionProgressView {
	h := p.Help
	if h == nil || !h.Waiting && !p.beforeCheck() {
		return nil
	}
	ss := a.session
	reg, err := rollRegistry(ss)
	if err != nil {
		return nil
	}
	frozen := ss.sceneMode(p.SceneID) == frozenTime
	now := ss.gameNow(p.SceneID, a.at)
	name := p.ActionName
	// A shared weapon body can inherit the public command's exact item.
	if owner || root.Request.SourceID != "" && root.Request.SourceID == p.Request.SourceID &&
		root.Request.CharacterID == p.Request.CharacterID && root.Request.ActorTokenID == p.Request.ActorTokenID &&
		a.seesTargetToken(a.scene.Tokens[root.Request.ActorTokenID]) {
		name = root.ActionName
	}
	view := &actionProgressView{ID: root.ID, Version: root.Version, Name: name, StepID: p.StepID, StepName: step.name, PhaseID: p.StepID, StepKind: "help", BlocksTurn: p.InCombat, CanCancel: new(bool)}
	deadline := p.answerDeadline()
	if h.Waiting {
		view.Check = &checkView{ServerTime: now.UnixMilli(), Deadline: deadline.UnixMilli(), Frozen: frozen, OnTimeout: "skip", Sides: []checkSideView{}}
		if h.NewFace != 0 {
			view.Check.OnTimeout = "keep"
		}
		if owner && ss.Ruleset.recipientChecks[h.Options[0].ActionID] != nil {
			appendProgressPayment(view, root, ss)
			if !h.Final {
				view.Description = "Итог ещё не определён. Без ответа проверка продолжится."
				if step.check == nil {
					view.Description = fmt.Sprintf("%s · %d. Без ответа цели результат не изменится.", step.name, p.Check.Sides[0].Die.Total)
				}
			}
		}
		if h.Final {
			view.Rolls = a.projectedRolls(p.Rolls[len(p.Rolls)-1:], p.Request.CharacterID, p.Request.Target)
		}
	}
	for i, o := range h.Options {
		if !h.Waiting && !o.Joined && h.joinedBy(o.Character) || h.Waiting && i > 0 && !h.alternative(o) {
			continue
		}
		control, gm := a.helpAccess(p, o)
		if control || gm && h.Waiting {
			rule, mod := o.eligible(ss, p, reg)
			if rule != nil && h.Waiting && i > 0 && (!o.useful(p.Check, step.check, rule.Help, mod) || !o.affordable(ss, p, reg, rule)) {
				continue
			}
			if rule != nil && (h.Waiting || rule.Help.Early) {
				t := a.scene.Tokens[o.Token]
				price := o.price(ss)
				v := helpView{Helper: t.Name, Name: o.label(ss, reg), Effect: rule.Help.Effect, Price: &price, Bonus: rule.Help.Bonus, Sides: rule.Help.Sides, Early: !h.Waiting, Joined: o.Joined, SkipOnly: !control}
				if v.Helper == "" {
					v.Helper = ss.CharacterInstances[o.Character].Name
				}
				if rule.Targets == "recipient" {
					v.Initiator = a.scene.Tokens[p.Request.ActorTokenID].Name
					if v.Initiator == "" {
						v.Initiator = ss.CharacterInstances[p.Request.CharacterID].Name
					}
					v.Description = reg.Actions[o.ActionID].Description
					v.Committed = len(root.Payment) > 0
					if control {
						for _, target := range o.Targets {
							t := a.scene.Tokens[target.Token]
							if t.CharacterInstanceID != target.Character || !o.visibleReplyTarget(a, t, rule) {
								continue
							}
							name := t.Name
							if name == "" {
								name = ss.CharacterInstances[target.Character].Name
							}
							v.Targets = append(v.Targets, replyTargetView{TokenID: t.ID, Name: name})
						}
						if !o.Joined && rule.Help.Effect == "reply" && len(v.Targets) == 0 {
							v.SkipOnly = true
						}
					}
				}
				if h.Waiting {
					d := p.Check.Sides[o.Side].Die
					v.Target, v.Face, v.Total, v.Alternative = d.Name, d.Selected, d.Total, h.NewFace
					if rule.Help.Effect == "reduce" {
						after := rule.Help.reducedTotal(d.Total)
						v.AlternativeTotal = &after
					} else if h.NewFace != 0 {
						if err := d.replaceSelectedFace(h.NewFace, false); err != nil {
							v.SkipOnly = true
						} else {
							v.AlternativeTotal, v.AlternativeSelected = &d.Total, d.Selected
						}
					}
					if step.check != nil && !step.check.hideThreshold {
						v.Threshold = p.Check.Threshold
					}
					v.RequestID = h.requestID(i)
				} else {
					role := "actor"
					if step.check != nil {
						role = step.check.role
					}
					if o.Side == 1 {
						role = "target"
					}
					target, _ := p.checkToken(ss, role)
					v.Target = target.Name
					v.RequestID = o.ID
				}
				if frozen || !now.Before(deadline) {
					v.RequestID = ""
				}
				view.Help = append(view.Help, v)
			}
		}
	}
	if !owner && len(view.Help) == 0 {
		return nil
	}
	return view
}

func (a actionAudience) validHelpAnswer(root *actionProgress, in *actionStepRequest) bool {
	p := activeActionProgress(root)
	h := p.Help
	if h == nil || !h.Waiting || in.Cancel || !validHelpSelection(in, h.Final && in.ChoiceID == "accept") || len(in.DiceIDs) != 0 || in.Version != root.Version || in.StepID != p.StepID {
		return false
	}
	idx := slices.IndexFunc(h.Options, func(o helpOption) bool { return h.alternative(o) && o.ID == in.RequestID })
	if in.RequestID == h.Request {
		idx = 0
	} else if idx <= 0 {
		return false
	}
	o := h.Options[idx]
	control, gm := a.helpAccess(p, o)
	if !control && !gm {
		return false
	}
	if h.NewFace == 0 && in.ChoiceID == "skip" || h.NewFace != 0 && in.ChoiceID == "keep" {
		return true
	}
	if !control || h.NewFace == 0 && in.ChoiceID != "accept" || h.NewFace != 0 && in.ChoiceID != "replace" {
		return false
	}
	if h.Final {
		return slices.ContainsFunc(o.Targets, func(t replyTarget) bool { return t.Token == in.TargetTokenID })
	}
	reg, err := rollRegistry(a.session)
	if err != nil {
		return false
	}
	rule, mod := o.eligible(a.session, p, reg)
	if rule == nil || h.NewFace != 0 {
		return rule != nil
	}
	step := a.session.Ruleset.actionPlans[p.Request.ActionID].steps[p.Step]
	return o.useful(p.Check, step.check, rule.Help, mod) && o.affordable(a.session, p, reg, rule)
}

// An early declaration edits only the existing frame. The roll and sibling
// requests retain their generation; the declaration gets a fresh nonce.
func (s *Server) declareHelp(a actionAudience, root *actionProgress, c Command, stream, digest string) (*actionCommit, error) {
	in := c.ActionStep
	p := activeActionProgress(root)
	ss := a.session
	if !p.beforeCheck() || in.Cancel || len(in.DiceIDs) != 0 || in.StepID != p.StepID || root.Version != in.Version ||
		!ss.answerOpen(p.SceneID, a.at, p.answerDeadline()) || compoundContextInvalid(ss, root, a.at) != "" {
		return nil, errActionStepStale
	}
	for i, o := range p.Help.Options {
		if o.ID != in.RequestID {
			continue
		}
		control, _ := a.helpAccess(p, o)
		reg, err := rollRegistry(ss)
		if !control || err != nil || o.Joined != (in.ChoiceID == "withdraw") {
			break
		}
		rule, _ := o.eligible(ss, p, reg)
		if rule == nil || !rule.Help.Early {
			break
		}
		if !validHelpSelection(in, !o.Joined && rule.Help.Effect == "reply") {
			break
		}
		if !o.Joined {
			if p.Help.joinedBy(o.Character) || !o.affordable(ss, p, reg, rule) {
				break
			}
			if rule.Help.Effect == "reduce" {
				o.Controller = a.peer.member.ID
			}
			if rule.Help.Effect == "reply" {
				at := slices.IndexFunc(o.Targets, func(t replyTarget) bool { return t.Token == in.TargetTokenID })
				if at < 0 {
					break
				}
				target := o.Targets[at]
				t := a.scene.Tokens[target.Token]
				if t.CharacterInstanceID != target.Character || !o.visibleReplyTarget(a, t, rule) {
					break
				}
				o.Targets = []replyTarget{target}
				o.Controller = a.peer.member.ID
			}
		} else if rule.Help.Effect == "reply" {
			// Withdrawal must release the reservation even if the only target vanished.
			o.Targets = o.replyTargets(ss, p, rule)
		}
		next := root.copyForTransition()
		next.Version = root.Version
		frame := next
		for frame.Call != nil && frame.Call.Child != nil {
			frame.Call.Child = frame.Call.Child.copyForTransition()
			frame = frame.Call.Child
			frame.Version--
		}
		o.Joined = !o.Joined
		o.ID = id()
		frame.Help.Options[i] = o
		entry := actionJournalEntry{ActionEvent: ActionEvent{ExecutionID: id(), WorkflowID: root.ID, WorkflowState: "waiting", SceneID: root.SceneID, CharacterID: root.Request.CharacterID, ActionID: root.Request.ActionID, ActionName: root.ActionName, UserID: a.peer.member.ID, Revision: ss.ActionRevision + 1, Timestamp: s.rollService.now().UTC()}, Checkpoint: true, GMOnly: true, Stream: stream, Seq: c.Seq, Digest: digest, Details: []byte("{}")}
		return &actionCommit{entry: entry, progress: next}, nil
	}
	return nil, errActionProgressGone
}

func (s *Server) helpUnavailable(ss *Session, p *actionProgress) bool {
	if p.Help == nil || !p.Help.Waiting {
		return false
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return true
	}
	o := p.Help.Options[0]
	rule, _ := o.eligible(ss, p, reg)
	if rule == nil {
		return true
	}
	if p.Help.NewFace != 0 {
		return false
	}
	return !o.affordable(ss, p, reg, rule)
}

func (o helpOption) affordable(ss *Session, p *actionProgress, reg EffectiveRegistry, rule *reactionRule) bool {
	probe := actionExecution{session: ss, registry: reg, refs: map[string]ActionInstanceRef{}, plan: ActionChangePlan{SceneID: p.SceneID}}
	_, ok, err := probe.helpPrice(o, rule, false)
	return ok && err == nil
}

// Help details belong to the people at the check and its helper. Public
// roll totals remain unchanged. Never mutate the persisted journal slice.
func (a actionAudience) projectedRolls(rolls []actionNamedRoll, actor string, target *ActionInstanceRef) []actionNamedRoll {
	var result []actionNamedRoll
	for i, r := range rolls {
		if r.Check == nil {
			continue
		}
		for j, d := range r.Check.Sides {
			if len(d.Assistance) == 0 {
				continue
			}
			if result == nil {
				result = slices.Clone(rolls)
			}
			if result[i].Check == r.Check {
				check := *r.Check
				check.Sides = slices.Clone(check.Sides)
				result[i].Check = &check
			}
			dst := &result[i].Check.Sides[j]
			dst.Assistance = nil
			participant := a.seesCharacter(actor, true) || target != nil && a.seesCharacter(target.CharacterID, true)
			for _, h := range d.Assistance {
				t := a.scene.Tokens[h.TokenID]
				if !peerCanReadTrace(a.peer) && (t.ID == "" || !a.seesTargetToken(t) || !participant && !peerCanControlToken(a.peer, t)) {
					continue
				}
				h.TokenID = ""
				dst.Assistance = append(dst.Assistance, h)
			}
		}
	}
	if result != nil {
		return result
	}
	return rolls
}
