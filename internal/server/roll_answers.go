package server

import (
	"slices"
	"strconv"
	"time"
)

// The GM may have started the action or rolled a mandatory check for a
// player. The voluntary payment still belongs to the character's owner.
func (a actionAudience) controlsPoolDecision(p *actionProgress, side checkSide) bool {
	cid := p.checkCharacter(side.Die.Role)
	if p.OffMap {
		return controlsUnplacedActionCharacter(a.session, a.peer.member, cid) &&
			slices.Contains(a.session.CharacterInstances[cid].UnplacedOwnerIDs, a.peer.member.ID)
	}
	t := a.scene.Tokens[side.TokenID]
	return t.ID != "" && t.CharacterInstanceID == cid && peerCanControlToken(a.peer, t) &&
		(tokenOwnedBy(t, a.peer.member.ID) || len(t.OwnerIDs) == 0 && peerCanReadTrace(a.peer))
}

// A command may answer one particular request, never take ownership of the
// parent. The generation stays valid across the sibling's first reply.
func (a actionAudience) canAnswerSide(p *actionProgress, side checkSide) bool {
	if side.RequestID == "" || a.peer.member.Revoked {
		return false
	}
	if p.Check.Bonus || p.Check.Retry && side.Die.Info != nil && side.Die.Info.Pool != nil {
		return a.controlsPoolDecision(p, side)
	}
	if p.OffMap {
		if p.Check.Retry && !slices.Contains(a.session.CharacterInstances[p.checkCharacter(side.Die.Role)].UnplacedOwnerIDs, a.peer.member.ID) {
			return false
		}
		return (side.Die.Role != "actor" || p.OwnerID == a.peer.member.ID || peerCanReadTrace(a.peer)) &&
			controlsUnplacedActionCharacter(a.session, a.peer.member, p.checkCharacter(side.Die.Role))
	}
	t := a.scene.Tokens[side.TokenID]
	if t.ID == "" || t.CharacterInstanceID != p.checkCharacter(side.Die.Role) || !peerCanControlToken(a.peer, t) {
		return false
	}
	if peerCanReadTrace(a.peer) {
		if !p.Check.Retry {
			return true
		}
		if side.Die.Role == "target" {
			return len(t.OwnerIDs) == 0 || tokenOwnedBy(t, a.peer.member.ID)
		}
	}
	return side.Die.Role == "target" || a.peer.member.ID == p.OwnerID
}

func (a actionAudience) seesCheck(p *actionProgress) bool {
	if p.OffMap {
		return a.scene != nil && a.scene.ID == p.SceneID &&
			actionOffMap(a.session, a.scene, a.session.Ruleset.actionPlans[p.Request.ActionID], p.Request) &&
			(controlsUnplacedActionCharacter(a.session, a.peer.member, p.checkCharacter("actor")) ||
				controlsUnplacedActionCharacter(a.session, a.peer.member, p.checkCharacter("target")))
	}
	if a.scene == nil || a.scene.ID != p.SceneID || !a.seesCharacter(p.Request.CharacterID, false) {
		return false
	}
	if p.Request.Target != nil && !a.seesActionTarget(*p.Request.Target) {
		return false
	}
	for _, id := range []string{p.Request.ActorTokenID, p.Request.TargetTokenID} {
		if id != "" && !a.seesTargetToken(a.scene.Tokens[id]) {
			return false
		}
	}
	if p.Check != nil {
		for _, side := range p.Check.Sides {
			t := a.scene.Tokens[side.TokenID]
			if t.ID == "" || t.CharacterInstanceID != p.checkCharacter(side.Die.Role) || !tokenVisibleToPeer(a.peer, t) || !a.seesActionToken(t, visionOwnToken(a.peer, t)) {
				return false
			}
		}
	}
	return true
}

func (a actionAudience) validCheckAnswer(root *actionProgress, in *actionStepRequest) bool {
	active := activeActionProgress(root)
	c := active.Check
	if c == nil || in.RequestID == "" || in.StepID != active.StepID || in.Version < c.Generation || in.Version > root.Version || in.Cancel || hasCallSelection(in) {
		return false
	}
	if active.Help != nil && active.Help.Waiting {
		return a.validHelpAnswer(root, in)
	}
	if c.Retry {
		answer := "reroll"
		if c.Bonus {
			answer = "bonus"
		}
		if in.ChoiceID != "keep" && in.ChoiceID != answer {
			return false
		}
	} else if in.ChoiceID != "" {
		return false
	}
	for i, side := range c.Sides {
		if side.RequestID == in.RequestID && a.canAnswerSide(active, side) && a.seesCheck(active) {
			if in.ChoiceID == "reroll" && side.Die.Info != nil && side.Die.Info.Pool != nil {
				steps := a.session.Ruleset.actionPlans[active.Request.ActionID].steps
				if active.Definition != a.session.RegistryRevision || active.Step < 0 || active.Step >= len(steps) || steps[active.Step].check == nil {
					return false
				}
				rule := steps[active.Step].check
				_, ok := side.Die.Info.Pool.selection(rule.pools[i], in.DiceIDs)
				return ok
			}
			return len(in.DiceIDs) == 0
		}
	}
	return false
}

func checkOwnerAudience(ss *Session, p *actionProgress, now time.Time) actionAudience {
	scene := ss.Scenes[p.SceneID]
	actor := p.Request.ActorTokenID
	if actor == "" {
		if t, err := p.checkToken(ss, "actor"); err == nil {
			actor = t.ID
		}
	}
	peer := &peer{session: ss.ID, sceneID: scene.ID, member: ss.Members[p.OwnerID], activeTokenID: actor, floorID: tokenFloorID(scene, scene.Tokens[actor])}
	return audienceForActionAt(ss, peer, now)
}

// Ownership and the scene clock can change without a roll command. Refresh
// the same filtered projection as a reconnect, including revoked controls.
func (s *Server) syncSceneChecks(ss *Session, sceneID string) {
	for _, root := range ss.PendingActions {
		if root.SceneID != sceneID || !activeActionProgress(root).sharedRoll() {
			continue
		}
		for viewer := range s.peers {
			if viewer.session == ss.ID && viewer.sceneID == sceneID {
				s.send(viewer, map[string]any{"type": "actionProgressSync", "sceneId": sceneID, "pendingActions": pendingActionViews(ss, viewer)})
			}
		}
		return
	}
}

type checkSideView struct {
	Limit     int                 `json:"limit,omitempty"`
	Cost      *actionProgressCost `json:"cost,omitempty"`
	Choosing  bool                `json:"choosing,omitempty"`
	Parts     []ActionPreviewPart `json:"parts,omitempty"`
	Role      string              `json:"role"`
	Label     string              `json:"label"`
	Name      string              `json:"name"`
	TokenID   string              `json:"tokenId"`
	Ready     bool                `json:"ready"`
	RequestID string              `json:"requestId,omitempty"`
	Result    *checkDie           `json:"result,omitempty"`
}
type checkView struct {
	RetryRole  string              `json:"retryRole,omitempty"`
	Sides      []checkSideView     `json:"sides"`
	Threshold  *int64              `json:"threshold,omitempty"`
	Tie        string              `json:"tie,omitempty"`
	Winner     string              `json:"winner,omitempty"`
	Mode       string              `json:"mode,omitempty"`
	Cost       *actionProgressCost `json:"cost,omitempty"`
	ServerTime int64               `json:"serverTime"`
	Deadline   int64               `json:"deadline"`
	OnTimeout  string              `json:"onTimeout"`
	Frozen     bool                `json:"frozen,omitempty"`
	BonusSides int                 `json:"bonusSides,omitempty"`
}

func (a actionAudience) projectCheck(active *actionProgress, step actionStep, view *actionProgressView) {
	c := active.Check
	rule := step.check
	cv := &checkView{Tie: rule.tie, Threshold: c.Threshold, ServerTime: a.session.gameNow(active.SceneID, a.at).UnixMilli(), Deadline: c.Deadline.UnixMilli(), OnTimeout: "roll", Frozen: a.session.sceneMode(active.SceneID) == frozenTime}
	if rule.hideThreshold {
		cv.Threshold = nil
	}
	view.StepKind, view.CanContinue, view.Check = "check", false, cv
	if c.Retry {
		view.StepKind = "reroll"
		if c.Bonus {
			cv.RetryRole, cv.BonusSides = rule.role, rule.bonus.sides
		} else if rule.retry != nil {
			cv.RetryRole = rule.retry.role
		}
		cv.Winner, cv.OnTimeout = c.winner(rule), "keep"
	}
	for i, side := range c.Sides {
		d := side.Die
		v := checkSideView{Role: d.Role, Name: d.Name, TokenID: side.TokenID, Label: d.Label, Ready: d.rolled()}
		if c.Retry {
			v.Choosing = rule.poolChoice() && side.RequestID != ""
			// Reveal both initial throws together. A revised result stays private
			// until the sibling decision closes.
			if d.Paid != nil && rule.poolChoice() {
				cv.Winner = ""
				// Acknowledging a paid choice must not reveal it to the opponent.
				if peerCanReadTrace(a.peer) || a.controlsPoolDecision(active, side) {
					v.Result = &d
				}
			} else {
				v.Result = &d
			}
		}
		if !cv.Frozen && cv.ServerTime < cv.Deadline && a.canAnswerSide(active, side) {
			v.RequestID, view.CanContinue = side.RequestID, true
			if !c.Retry {
				v.Parts = side.Parts
			}
			if c.Bonus {
				cost := rule.bonus.cost
				stat := a.session.Ruleset.Registry.Stats[cost.resource]
				cv.Cost = &actionProgressCost{Name: stat.Name, Amount: strconv.FormatInt(cost.amount, 10)}
			} else if c.Retry && rule.poolChoice() {
				pool := rule.pools[i]
				v.Limit = d.Info.Pool.limit(pool)
				rr := pool.retry
				v.Cost = &actionProgressCost{Name: a.session.Ruleset.Registry.Stats[rr.resource].Name, Amount: strconv.FormatInt(rr.amount, 10)}
			} else if c.Retry {
				rr := rule.retry
				cv.Mode = rr.mode
				if rr.amount > 0 {
					cv.Cost = &actionProgressCost{Name: a.session.Ruleset.Registry.Stats[rr.resource].Name, Amount: strconv.FormatInt(rr.amount, 10)}
				}
			}
		}
		cv.Sides = append(cv.Sides, v)
	}
}

// The campaign actor serializes deadline handling and normal answers.
// Save the same changes and checkpoints as a command, without a client receipt.
func (s *Server) expireCheck(ss *Session, p *actionProgress, now time.Time) {
	active := activeActionProgress(p)
	input := &actionStepRequest{ExecutionID: p.ID, Version: p.Version, StepID: active.StepID, expired: true, answeredBy: "server"}
	if active.Help != nil && active.Help.Waiting && ss.gameNow(p.SceneID, now).Before(active.Check.Deadline) {
		input.ChoiceID = "unavailable"
	}
	if active.Check != nil && active.Check.Retry {
		input.ChoiceID = "keep"
	}
	if active.Decision != nil {
		input.ChoiceID = ss.Ruleset.actionPlans[active.Request.ActionID].steps[active.Step].choice.fallback
	}
	cmd := Command{Type: "actionExecute", SceneID: p.SceneID, ActionStep: input, at: now}
	owner := checkOwnerAudience(ss, p, now)
	before := currentChangeRevisions(ss, p.SceneID)
	oldRoll, dirty := ss.RollRevision, s.dirty
	m, err := s.prepareActionStep(ss, owner.peer, cmd, "", "")
	if err != nil {
		return
	}
	m.entry.Checkpoint = true
	m.apply(ss)
	err = m.resolveAutomaticDefense(ss, s)
	if err == nil {
		err = m.reconcileAreas(ss)
	}
	if err == nil {
		changes := newChangeBuilder(ss, p.SceneID, p.OwnerID, cmd, "", "", before)
		changes.game = true
		changes.action(ss, m)
		s.dirty = true
		err = changes.save(s, ss)
	}
	if err != nil {
		m.rollback(ss)
		ss.RollRevision = oldRoll
		s.dirty = dirty
		return
	}
	for _, part := range m.earlier {
		s.publishNPCThreats(ss, owner.scene, part, now)
	}
	s.publishNPCThreats(ss, owner.scene, m, now)
	if len(m.earlier) == 0 && m.areaClock == nil {
		s.publishAction(ss, m)
	} else {
		for _, part := range compoundPublication(m) {
			s.publishAction(ss, part)
		}
	}
}
