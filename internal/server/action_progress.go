package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
)

var (
	errActionProgressLimit = errors.New("завершите ожидающие действия перед запуском нового")
	errActionProgressGone  = errors.New("ожидающее действие уже завершено или недоступно")
	errActionStepStale     = errors.New("этап действия изменился")
	errActionStepChoice    = errors.New("выберите один из предложенных вариантов")
	errActionTargetNeeded  = errors.New("выберите цель действия")
	errActionGMOnly        = errors.New("Для этого действия нужны права ГМа")
	errEffectParentEnded   = errors.New("Действие источника уже завершилось")
)

func isPublicProgressError(message string) bool {
	if message == errPlacementUnavailable.Error() {
		return true
	}
	return message == errTurnActionUnavailable.Error() || message == errActionGMOnly.Error() || message == errActionProgressLimit.Error() || message == errActionProgressGone.Error() ||
		message == errPoolPrice.Error() || message == errBonusPrice.Error() || message == errActionStepStale.Error() ||
		message == errActionStepChoice.Error() || message == errActionTargetNeeded.Error() || message == errCallSelection.Error()
}

func (ss *Session) answerOpen(scene string, now, deadline time.Time) bool {
	return ss.sceneMode(scene) != frozenTime && ss.gameNow(scene, now).Before(deadline)
}

func (p *actionProgress) answerDeadline() time.Time {
	if p.Check != nil {
		return p.Check.Deadline
	}
	if p.Decision != nil {
		return p.Decision.Deadline
	}
	return p.Deadline
}

func actionInterruptionReason(err error, fallback string) string {
	if errors.Is(err, errPlacementUnavailable) {
		return errPlacementUnavailable.Error()
	}
	if reason := publicBudgetError(err); reason != nil {
		return reason.Error()
	}
	if errors.Is(err, errActionTargetRejected) {
		return errActionTargetRejected.Error()
	}
	if errors.Is(err, errActionOutOfRange) {
		return errActionOutOfRange.Error()
	}
	if errors.Is(err, errEffectParentEnded) {
		return errEffectParentEnded.Error()
	}
	return fallback
}

func actionProgressInvalid(session *Session, current *actionProgress, now time.Time) string {
	return progressContextInvalid(session, current, now, "")
}

func progressContextInvalid(session *Session, current *actionProgress, now time.Time, areaToken string) string {
	if !session.gameNow(current.SceneID, now).Before(current.Deadline) {
		return "Истекло время ожидания"
	}
	if current.Definition != session.RegistryRevision {
		return "Рулсет изменился"
	}
	scene, member := session.Scenes[current.SceneID], session.Members[current.OwnerID]
	if member == nil || member.Revoked || !sceneVisible(scene, member) ||
		current.OffMap && (!actionOffMap(session, scene, session.Ruleset.actionPlans[current.Request.ActionID], current.Request) ||
			!controlsUnplacedActionCharacter(session, member, current.Request.CharacterID)) ||
		!current.OffMap && !characterHasControllableToken(session, scene, member, current.Request.CharacterID) {
		return "Исполнитель недоступен"
	}
	inCombat := session.CombatSceneID == scene.ID
	if inCombat != current.InCombat || inCombat && current.TurnID != scene.Initiative.TurnID {
		return "Ход или режим боя изменился"
	}
	req := current.Request
	area := areaToken != "" && areaToken == req.TargetTokenID
	plan := session.Ruleset.actionPlans[req.ActionID]
	if req.ActorTokenID != "" {
		token := scene.Tokens[req.ActorTokenID]
		if token.ID == "" || token.CharacterInstanceID != req.CharacterID || !memberCanControlToken(member, token) {
			return "Исполнитель недоступен"
		}
	}
	if req.SourceID != "" && !(current.LossCommitted && plan.consumesItem) {
		instance := session.CharacterInstances[req.CharacterID]
		instance = effectiveCharacterConfig(instance, EffectiveRegistry{Presets: session.Ruleset.Registry.Presets})
		if item, ok := findInventoryItem(instance, req.SourceID); !ok || !item.Equipped || current.SourceObject != "" && item.ObjectID != current.SourceObject {
			return "Источник действия недоступен"
		}
	}
	if current.effectParentEnded(session) {
		return errEffectParentEnded.Error()
	}
	if req.Target != nil {
		if req.Target.DoorID != "" {
			if door, ok := actionDoor(scene, *req.Target); !ok || door.Hidden {
				return "Цель недоступна"
			}
		} else if req.Target.ElementID != "" {
			element, ok := scene.Elements[req.Target.ElementID]
			if !ok || !activeObject(element) || !scene.ensureRuntime().elementPublic(element) {
				return "Цель недоступна"
			}
		} else if !area && !current.OffMap && !actionCharacterVisible(session, scene, member, req.Target.CharacterID) {
			return "Цель недоступна"
		}
		if plan.targetAccess != targetVisible && !memberIsGM(member) {
			owned := characterHasControllableToken(session, scene, member, req.Target.CharacterID)
			if current.OffMap {
				owned = controlsUnplacedActionCharacter(session, member, req.Target.CharacterID)
			}
			if !plan.targetAccess.permits(session, req.Target, owned) {
				return errActionTargetRejected.Error()
			}
		}
	}
	if req.TargetTokenID != "" {
		token := scene.Tokens[req.TargetTokenID]
		if token.ID == "" || req.Target == nil || token.CharacterInstanceID != req.Target.CharacterID || !area && token.Hidden && !memberIsGM(member) {
			return "Цель недоступна"
		}
	}
	steps := plan.steps
	if current.Step < 0 || current.Step >= len(steps) || steps[current.Step].id != current.StepID {
		return "Рулсет изменился"
	}
	if call := current.Call; call != nil && call.Boundary != nil && call.Boundary.stale(session, current, plan) {
		return "Ресурс цели изменился. Прежняя проверка больше не требуется."
	}
	if current.LossCommitted && !current.validLossCall(plan, session.Ruleset.actionPlans) {
		return "Потеря уже учтена. Связанный эффект завершён."
	}
	if d := current.Decision; d != nil {
		rule := steps[current.Step].choice
		token := scene.Tokens[d.TokenID]
		if rule == nil || !current.OffMap && (token.ID == "" || token.CharacterInstanceID != current.checkCharacter(rule.payer())) {
			return "Участник недоступен"
		}
	}
	if c := current.Check; c != nil {
		rule := steps[current.Step].check
		if rule == nil {
			if !current.pendingReduction(steps[current.Step]) {
				return "Рулсет изменился"
			}
		} else if c.Bonus && rule.bonus == nil ||
			c.Retry && !c.Bonus && rule.retry == nil && !rule.poolChoice() || (len(c.Sides) == 2) != (rule.compare == "versus") {
			return "Рулсет изменился"
		}
		for _, side := range c.Sides {
			t := scene.Tokens[side.TokenID]
			if !current.OffMap && (t.ID == "" || t.CharacterInstanceID != current.checkCharacter(side.Die.Role) || t.Hidden && !memberIsGM(member) && t.ID != areaToken || side.Die.Role == "actor" && !memberCanControlToken(member, t)) {
				return "Участник недоступен"
			}
		}
	}
	return ""
}

// Receipts are bound to the responder's stream. The public action still
// belongs to its initiator when somebody else answered a help request.
func (e *actionJournalEntry) setResponder(member *Member, root, active *actionProgress) {
	e.UserID, e.AuthorName = member.ID, member.Name
	if active.Help != nil && active.Help.Waiting && member.ID != root.OwnerID {
		e.HelpOwner = root.OwnerID
	}
}

func (s *Server) prepareActionStep(session *Session, p *peer, c Command, stream, digest string) (*actionCommit, error) {
	input := c.ActionStep
	progress := session.PendingActions[input.ExecutionID]
	if progress == nil && input.StepID == "turn-prompt" {
		return s.answerTurnAction(session, p, c, stream, digest)
	}
	return s.prepareProgressStep(session, p, c, stream, digest, progress, nil)
}

func (s *Server) prepareProgressStep(session *Session, p *peer, c Command, stream, digest string, progress *actionProgress, reply *reactionFrame) (*actionCommit, error) {
	input := c.ActionStep
	if progress == nil || progress.SceneID != p.sceneID || progress.ID != input.ExecutionID {
		return nil, errActionProgressGone
	}
	active := activeActionProgress(progress)
	if active.Check == nil && len(input.DiceIDs) > 0 {
		return nil, errActionStepChoice
	}
	request := progress.Request
	a := audienceForActionAt(session, p, c.at)
	request.at = a.at
	if input.RequestID != "" && (input.ChoiceID == "join" || input.ChoiceID == "withdraw") {
		return s.declareHelp(a, progress, c, stream, digest)
	}
	if active.Check != nil && !(input.Cancel && active.canCancelBeforeRoll(session) && len(input.DiceIDs) == 0) {
		if !input.expired {
			if !a.validCheckAnswer(progress, input) {
				return nil, errActionProgressGone
			}
			if !session.answerOpen(p.sceneID, a.at, active.Check.Deadline) {
				return nil, errActionStepStale
			}
			copy := *input
			copy.answeredBy = p.member.Name
			copy.controller = p.member.ID
			if active.Help != nil && active.Help.Final && input.ChoiceID == "accept" {
				t := a.scene.Tokens[input.TargetTokenID]
				if t.ID == "" || !a.seesTargetToken(t) {
					// Never widen the answering client's vision when switching back
					// to the initiator. A lost target skips just this response.
					copy.ChoiceID, copy.TargetTokenID = "skip", ""
				}
			}
			input, c.ActionStep = &copy, &copy
		}
		if session.Members[progress.OwnerID] == nil {
			return nil, errActionProgressGone
		}
		a = checkOwnerAudience(session, progress, a.at)
	} else if active.Decision != nil {
		// Cancellation continues to belong to the initiator and the GM.
		if input.Cancel {
			if p.member.ID != progress.OwnerID && !peerCanReadTrace(p) {
				return nil, errActionProgressGone
			}
		}
		if input.RequestID != "" || input.Version != progress.Version || input.StepID != active.StepID || hasCallSelection(input) || input.Stop {
			return nil, errActionStepStale
		}
		if session.Members[progress.OwnerID] == nil || !input.Cancel && !input.expired && !a.validChoiceAnswer(progress, active, input) {
			return nil, errActionProgressGone
		}
		a = checkOwnerAudience(session, progress, a.at)
	} else {
		if input.RequestID != "" || progress.OwnerID != p.member.ID && !(input.Cancel && peerCanReadTrace(p)) {
			return nil, errActionProgressGone
		}
		if input.Version != progress.Version || input.StepID != active.StepID {
			return nil, errActionStepStale
		}
	}
	if p.playerPreview && active.Check == nil && active.Decision == nil {
		if !a.controlsActionActor(request) {
			return nil, errActionProgressGone
		}
		if request.ActorTokenID == "" {
			request.ActorTokenID = p.activeTokenID
		}
	}
	if input.Cancel {
		if input.ChoiceID != "" || hasCallSelection(input) {
			return nil, errActionStepChoice
		}
		return s.interruptActionProgress(session, progress, p.member, c.Seq, stream, digest, "Отменено", "cancelled"), nil
	}
	if at := session.Ruleset.actionPlans[request.ActionID].turnAt; request.TurnID != "" && (!session.validTurnOption(a.scene, request, at) || !memberCanControlToken(session.Members[progress.OwnerID], a.scene.Tokens[request.ActorTokenID]) || !session.turnSourceGranted(request)) {
		return s.interruptActionProgress(session, progress, p.member, c.Seq, stream, digest, errTurnActionUnavailable.Error(), "interrupted"), nil
	}
	if reason := compoundContextInvalid(session, progress, time.Now()); reason != "" {
		return s.interruptActionProgress(session, progress, p.member, c.Seq, stream, digest, reason, "interrupted"), nil
	}
	if reply != nil {
		a.movementReply = reply
		a.eventTargetTokenID = reply.eventTargetTokenID(session, a.scene, session.Ruleset.actionPlans[request.ActionID].reaction)
	}
	if err := a.validateActionActorTarget(request); err != nil {
		if errors.Is(err, errActionTargetRejected) {
			return s.interruptActionProgress(session, progress, p.member, c.Seq, stream, digest, err.Error(), "interrupted"), nil
		}
		return nil, errActionProgressGone
	}
	if err := a.validateSpatialRequest(request); err != nil {
		return s.interruptActionProgress(session, progress, p.member, c.Seq, stream, digest, "Цель или место действия недоступны", "interrupted"), nil
	}
	if progress.Compound != nil {
		commit, err := s.prepareCompoundAction(a, c, request, progress, stream, digest)
		if commit != nil && (active.Check != nil || active.Decision != nil) {
			commit.entry.setResponder(p.member, progress, active)
		}
		return commit, err
	}
	if hasCallSelection(input) {
		return nil, errActionStepChoice
	}
	plan := session.Ruleset.actionPlans[request.ActionID]
	if progress.Step < 0 || progress.Step >= len(plan.steps) {
		return nil, errActionProgressGone
	}
	step := plan.steps[progress.Step]
	if step.kind == "choice" {
		if !slices.ContainsFunc(step.edges, func(edge actionStepEdge) bool { return edge.id == input.ChoiceID }) {
			return nil, errActionStepChoice
		}
	} else if step.kind != "roll" || active.Check == nil && (!progress.ManualRolls || input.ChoiceID != "") {
		return nil, errActionStepChoice
	}
	result, err := executeActionTransition(session, p.sceneID, a.peer.member, request, s.rollService.rng, progress, input)
	if err == nil {
		var commit *actionCommit
		commit, err = s.actionCommitFromResult(session, a, c, request, result, stream, digest)
		if err == nil {
			if active.Check != nil || active.Decision != nil {
				commit.entry.setResponder(p.member, progress, active)
			}
			return commit, nil
		}
	}
	// A defined option may have been absent from the actual offer.
	// Reject that answer without consuming the pending decision.
	if errors.Is(err, errActionStepChoice) {
		return nil, errActionStepChoice
	}
	if errors.Is(err, errPoolPrice) {
		return nil, errPoolPrice
	}
	if errors.Is(err, errBonusPrice) {
		return nil, errBonusPrice
	}
	s.diagnosticActionResult(c, result, err, 0)
	reason := actionInterruptionReason(err, "Ошибка при выполнении этапа")
	commit := s.interruptActionProgress(session, progress, p.member, c.Seq, stream, digest, reason, "interrupted")
	if result.progress != nil && active.Check == nil {
		commit.progress.Results = result.progress.Results
		commit.progress.Rolls = result.progress.Rolls
		commit.entry.NamedRolls = result.progress.Rolls[len(progress.Rolls):]
		commit.entry.Roll = result.Roll
	}
	return commit, nil
}

func (s *Server) interruptActionProgress(session *Session, current *actionProgress, member *Member, seq uint64, stream, digest, reason, status string) *actionCommit {
	terminal := *current
	terminal.Status, terminal.Reason = status, reason
	terminal.Version++
	req := current.Request
	entry := actionJournalEntry{
		ActionEvent: ActionEvent{
			ExecutionID: id(), SceneID: current.SceneID, CharacterID: req.CharacterID, ActionID: req.ActionID,
			UserID: current.OwnerID, CharacterName: session.CharacterInstances[req.CharacterID].Name, ActionName: current.ActionName, SourceID: req.SourceID,
			ModeID: req.ModeID, ModeName: current.ModeName, WorkflowID: current.ID, WorkflowState: status,
			WorkflowNote: reason, Revision: session.ActionRevision + 1, Timestamp: s.rollService.now().UTC(),
		},
		Stream: stream, Seq: seq, Digest: digest, Target: req.Target, Details: json.RawMessage("{}"),
		GMOnly: !sceneVisible(session.Scenes[current.SceneID], &Member{}) || !actionCharacterVisible(session, session.Scenes[current.SceneID], &Member{}, req.CharacterID),
	}
	if member != nil {
		entry.UserID, entry.AuthorName = member.ID, member.Name
	} else if owner := session.Members[current.OwnerID]; owner != nil {
		entry.AuthorName = owner.Name
	}
	return &actionCommit{entry: entry, progress: &terminal}
}

func (s *Server) expirePendingActions(now time.Time) {
	for _, session := range s.sessions {
		s.expireCombatManeuver(session, now)
		session.expireGenerationDrafts(now)
		if len(session.PendingActions) != 0 {
			s.expireSessionActions(session, now)
		}
	}
}

func (s *Server) expireSessionActions(session *Session, now time.Time) {
	// Complete due requests before batching interruptions. A failed save must
	// never roll back an independently committed timeout.
	for _, current := range session.PendingActions {
		active := activeActionProgress(current)
		clock := session.gameNow(current.SceneID, now)
		due := (active.Check != nil || active.Decision != nil) && !clock.Before(active.answerDeadline())
		if loss := current.activeLoss(); loss != nil && !loss.active(session) {
			due = true
		}
		if !due && active.Help != nil && active.Help.Waiting && s.helpUnavailable(session, active) {
			due = true
		}
		if due && session.sceneMode(current.SceneID) != frozenTime && compoundContextInvalid(session, current, now) == "" {
			s.expireCheck(session, current, now)
		}
	}
	var changes *changeBuilder
	var commits []*actionCommit
	rollback := func() {
		for i := len(commits) - 1; i >= 0; i-- {
			commits[i].rollback(session)
		}
	}
	for _, current := range session.PendingActions {
		if session.Scenes[current.SceneID] != nil && session.sceneMode(current.SceneID) == frozenTime {
			continue
		}
		if reason := compoundContextInvalid(session, current, now); reason != "" {
			commit := s.interruptActionProgress(session, current, nil, 0, "", "", reason, "interrupted")
			if h := session.battle; h != nil && h.Open == current.ID {
				changes = newChangeBuilder(session, current.SceneID, current.OwnerID, Command{Type: "actionInterrupted"}, "", "", currentChangeRevisions(session, current.SceneID))
				changes.game, changes.full = true, true
				changes.set.RootActionID, changes.set.Progress = current.ID, "interrupted"
			}
			commit.apply(session)
			commits = append(commits, commit)
			// A timeout after rolling or paying consumes the offer just like
			// an explicit interruption. Keep it in the same history entry.
			if current.Request.TurnID != "" && changes != nil && changes.set.RootActionID == current.ID {
				if err := commit.finishTurnAction(session, Command{SceneID: current.SceneID, at: now}); err != nil {
					rollback()
					return
				}
				changes.action(session, commit)
			}
		}
	}
	if len(commits) == 0 {
		return
	}
	dirty := s.dirty
	s.dirty = true
	if err := changes.save(s, session); err != nil {
		rollback()
		s.dirty = dirty
		return
	}
	for _, commit := range commits {
		s.publishAction(session, commit)
	}
}

type actionProgressOption struct {
	Description string               `json:"description,omitempty"`
	Cost        []actionProgressCost `json:"cost,omitempty"`
	ID          string               `json:"id"`
	Name        string               `json:"name"`
}

type actionProgressCost struct {
	Name   string `json:"name"`
	Amount string `json:"amount"`
}

// Only completed, user-facing phases are projected. Calculations are not
// independently exposed: arbitrary intermediate values can contain private data.
type actionPhaseResult struct {
	Total string `json:"total,omitempty"`
}

func projectedPhaseResults(action compiledAction, frame *actionProgress, prefix string) map[string]actionPhaseResult {
	var results map[string]actionPhaseResult
	for _, step := range action.steps {
		value, ok := frame.Results[step.id]
		if !ok || (step.kind != "roll" && step.kind != "choice") {
			continue
		}
		if results == nil {
			results = make(map[string]actionPhaseResult)
		}
		result := actionPhaseResult{}
		if step.kind == "roll" {
			result.Total = value.Text
		}
		results[prefix+step.id] = result
	}
	return results
}

type actionProgressView struct {
	TurnPrompt    string                       `json:"turnPrompt,omitempty"`
	TurnActor     string                       `json:"turnActor,omitempty"`
	TurnQuote     []actionProgressCost         `json:"turnQuote,omitempty"`
	Help          []helpView                   `json:"help,omitempty"`
	Decision      *actionDecisionView          `json:"decision,omitempty"`
	Check         *checkView                   `json:"check,omitempty"`
	CanCancel     *bool                        `json:"canCancel,omitempty"`
	BlocksTurn    bool                         `json:"blocksTurn,omitempty"`
	NextRoll      string                       `json:"nextRoll,omitempty"`
	NextParts     []ActionPreviewPart          `json:"nextParts,omitempty"`
	Description   string                       `json:"description,omitempty"`
	Threshold     *int64                       `json:"threshold,omitempty"`
	TargetTokenID string                       `json:"targetTokenId,omitempty"`
	TargetName    string                       `json:"targetName,omitempty"`
	Parts         []ActionPreviewPart          `json:"parts,omitempty"`
	ID            string                       `json:"id"`
	Version       uint64                       `json:"version"`
	Name          string                       `json:"name"`
	ActionID      string                       `json:"actionId"`
	SourceID      string                       `json:"sourceId,omitempty"`
	PhaseID       string                       `json:"phaseId"`
	StepID        string                       `json:"stepId"`
	StepName      string                       `json:"stepName"`
	StepKind      string                       `json:"stepKind"`
	ModeName      string                       `json:"modeName,omitempty"`
	Reason        string                       `json:"reason,omitempty"`
	CanContinue   bool                         `json:"canContinue"`
	Options       []actionProgressOption       `json:"options,omitempty"`
	Rolls         []actionNamedRoll            `json:"rolls,omitempty"`
	PhaseResults  map[string]actionPhaseResult `json:"phaseResults,omitempty"`
	Outcomes      []ActionOutcome              `json:"outcomes,omitempty"`
	Payment       []actionProgressCost         `json:"payment,omitempty"`
	CharacterID   string                       `json:"characterId,omitempty"`
	ActorTokenID  string                       `json:"actorTokenId,omitempty"`
	Call          *actionCallView              `json:"call,omitempty"`
	History       []actionChildSummary         `json:"history,omitempty"`
}

// A simple "result.attack >= constant" in a legacy chain is safe to show.
// Never evaluate a future branch or read a target's private stats here.
func fixedRollThreshold(action compiledAction, step actionStep) *int64 {
	if step.check != nil || step.next < 0 || step.next >= len(action.steps) {
		return nil
	}
	next := action.steps[step.next]
	if next.kind != "branch" || len(next.outcomes) != 2 || next.outcomes[0].when == nil {
		return nil
	}
	test := next.outcomes[0].when.root
	if test.op != ">=" || test.left.op != "read" || test.left.address != "result."+step.id || test.right.op != "literal" {
		return nil
	}
	n, err := exprScalar(test.right.literal)
	if err != nil || n.typ != exprNumber || !n.num.IsInt() || !n.num.Num().IsInt64() {
		return nil
	}
	v := n.num.Num().Int64()
	return &v
}

// Keep the comparison visible while its owner rolls the consequence.
func (p *actionProgress) sharedRoll() bool {
	return p.Help != nil || p.Check != nil || p.Decision != nil || len(p.Rolls) > 0 && p.Rolls[len(p.Rolls)-1].Check != nil
}

func (a actionAudience) projectProgressTarget(request ActionExecutionRequest, view *actionProgressView) {
	if request.Target == nil || request.TargetTokenID == "" {
		return
	}
	t := a.scene.Tokens[request.TargetTokenID]
	if t.ID == "" || t.CharacterInstanceID != request.Target.CharacterID || !a.seesTargetToken(t) {
		return
	}
	view.TargetTokenID = t.ID
	view.TargetName = a.session.CharacterInstances[t.CharacterInstanceID].Name
}

func projectActionProgress(session *Session, a actionAudience, current *actionProgress) *actionProgressView {
	if current.SceneID != a.peer.sceneID ||
		current.Status != "waiting" || compoundContextInvalid(session, current, time.Now()) != "" {
		return nil
	}
	loss := current.activeLoss()
	if loss != nil && !loss.active(session) {
		return nil
	}
	active := activeActionProgress(current)
	ownerView := (current.OwnerID == a.peer.member.ID || peerCanReadTrace(a.peer)) && a.validateActionActorTarget(current.Request) == nil && a.validateActionActorTarget(active.Request) == nil
	if token := current.areaToken(); token != "" && !peerCanReadTrace(a.peer) && !a.seesTargetToken(a.scene.Tokens[token]) {
		if current.OwnerID != a.peer.member.ID || a.validateActionActorTarget(current.Request) != nil {
			return nil
		}
		view := &actionProgressView{ID: current.ID, Version: current.Version, Name: current.ActionName, StepKind: "roll", StepName: "Ожидается результат области", BlocksTurn: current.InCombat, CanCancel: new(bool)}
		appendProgressPayment(view, current, session)
		return view
	}
	if !ownerView && (!active.sharedRoll() || !a.seesCheck(active)) {
		return nil
	}
	action := session.Ruleset.actionPlans[active.Request.ActionID]
	step := action.steps[active.Step]
	var early []helpView
	if active.Help != nil {
		projected := a.projectHelp(current, active, step, ownerView)
		if active.Help.Waiting {
			return projected
		}
		if projected != nil {
			if !ownerView && active.Check == nil {
				return projected
			}
			early = projected.Help
		} else if !ownerView && active.Check == nil {
			return nil
		}
	}
	// A loss check belongs to the recipient. The original actor's payment
	// and attack outcomes would describe the wrong character here.
	if !ownerView || loss != nil {
		if step.kind == "choice" && active.Decision != nil {
			if !a.canAnswerChoice(active, step.choice) {
				return nil
			}
			view := &actionProgressView{Help: early, ID: current.ID, Version: current.Version, Name: current.ActionName,
				StepID: step.id, PhaseID: step.id, StepName: step.name, StepKind: step.kind,
				Rolls: a.projectedRolls(active.Rolls, active.Request.CharacterID, active.Request.Target), Outcomes: active.Outcomes, BlocksTurn: current.InCombat, CanCancel: new(bool)}
			a.projectProgressTarget(active.Request, view)
			appendProgressPayment(view, current, session)
			a.projectChoice(active, step, view)
			return view
		}
		if step.kind != "roll" {
			return nil
		}
		view := &actionProgressView{Help: early, ID: current.ID, Version: current.Version, Name: active.ActionName, StepID: step.id, PhaseID: step.id, StepName: step.name, StepKind: step.kind, Description: a.rollDescription(active, step), BlocksTurn: current.InCombat, CanCancel: new(bool)}
		if loss != nil {
			view.PhaseID = active.ID
			view.Description = fmt.Sprintf("%s · %s −%d. %s", session.CharacterInstances[loss.Target.Character].Name, session.Ruleset.Registry.Stats[loss.Resource].Name, loss.Amount, step.description)
		}
		if active.Check != nil {
			a.projectCheck(active, step, view)
			for _, side := range active.Check.Sides {
				if side.Die.Role == "actor" && a.controlsPersonalDecision(active, side) {
					appendProgressPayment(view, current, session)
				}
			}
		} else {
			view.Rolls = a.projectedRolls(active.Rolls[len(active.Rolls)-1:], active.Request.CharacterID, active.Request.Target)
			view.ActorTokenID = active.Request.ActorTokenID
			a.projectProgressTarget(active.Request, view)
		}
		return view
	}
	phaseID := step.id
	prefix := ""
	if active != current {
		var path []string
		for frame := current; frame != active; frame = frame.Call.Child {
			path = append(path, frame.StepID)
		}
		prefix = strings.Join(path, "\x00") + "\x00"
		phaseID = prefix + step.id
	}
	view := &actionProgressView{Help: early, ID: current.ID, Version: current.Version, Name: current.ActionName,
		ActionID: current.Request.ActionID, SourceID: current.Request.SourceID, CharacterID: current.Request.CharacterID,
		StepID: step.id, PhaseID: phaseID, StepName: step.name, StepKind: step.kind, ModeName: current.ModeName,
		CanContinue: current.OwnerID == a.peer.member.ID, Rolls: a.projectedRolls(active.Rolls, active.Request.CharacterID, active.Request.Target), Outcomes: active.Outcomes, Reason: active.Reason,
		PhaseResults: projectedPhaseResults(action, active, prefix)}
	view.BlocksTurn = current.InCombat
	if active.Check != nil {
		view.CanCancel = new(bool)
		*view.CanCancel = active.canCancelBeforeRoll(session)
		a.projectCheck(active, step, view)
	}
	if step.kind == "roll" {
		view.Description = a.rollDescription(active, step)
		view.Threshold = fixedRollThreshold(action, step)
		if t := a.scene.Tokens[active.Request.ActorTokenID]; t.ID != "" && a.seesTargetToken(t) {
			view.ActorTokenID = t.ID
		}
		view.Parts = active.RollParts
	}
	if step.kind == "roll" && step.check == nil {
		for _, next := range action.steps[active.Step+1:] {
			if next.kind == "roll" && next.conditional {
				view.NextRoll = next.name
				if next.check == nil && len(next.program.Dependencies) == 0 {
					var preview ActionPreview
					appendPreviewExpression(&preview, next.program.root, &ExpressionFrame{}, EffectiveRegistry{}, 1)
					if len(preview.Notes) == 0 {
						view.NextParts = preview.Parts
					}
				}
				break
			}
		}
	}
	if current.Compound != nil {
		if current != active {
			view.Outcomes = nil
			for frame := current; ; frame = frame.Call.Child {
				if a.validateActionActorTarget(frame.Request) == nil {
					view.Outcomes = append(view.Outcomes, frame.Outcomes...)
				}
				if frame == active {
					break
				}
			}
		}
		if view.CanContinue {
			view.ActorTokenID = current.Request.ActorTokenID
		}
		view.History = current.Compound.History
		if active.Call != nil && step.call != nil {
			view.Call = projectActionCall(a, current, active, step.call, view.CanContinue)
			if step.call.area != nil && step.call.target == "choose" {
				if view.ModeName == view.Name {
					view.ModeName = ""
				}
				if view.StepName == view.Name {
					view.StepName = "Выбор цели"
				}
				actor := session.CharacterInstances[current.Request.CharacterID].Name
				view.Reason = strings.TrimSpace(view.Reason + " " + actor + " · Выбор из исходной области без затрат. Без ответа действие прервётся, прежние результаты сохранятся.")
			}
		} else if current.Call != nil && (current.Area == nil || peerCanReadTrace(a.peer)) {
			view.Call = &actionCallView{Done: current.Call.Done, Count: current.Call.Count}
		}
	}
	if active.Decision != nil {
		cancel := view.CanContinue || peerCanReadTrace(a.peer)
		view.CanCancel = &cancel
		a.projectChoice(active, step, view)
	} else {
		for _, edge := range step.edges {
			view.Options = append(view.Options, actionProgressOption{ID: edge.id, Name: edge.name})
		}
	}
	if step.kind == "roll" || active.Decision != nil {
		a.projectProgressTarget(active.Request, view)
	}
	appendProgressPayment(view, current, session)
	return view
}

func (a actionAudience) rollDescription(active *actionProgress, step actionStep) string {
	check := active.Check
	if step.description == "" || check == nil || len(check.Sides) != 1 || check.Sides[0].Die.Role != "target" || active.OffMap {
		return step.description
	}
	token := a.scene.Tokens[active.Request.ActorTokenID]
	if token.ID == "" || token.CharacterInstanceID != active.Request.CharacterID || !a.seesTargetToken(token) {
		return step.description
	}
	name := token.Name
	if name == "" {
		name = a.session.CharacterInstances[token.CharacterInstanceID].Name
	}
	return name + " → " + check.Sides[0].Die.Name + ". " + step.description
}

func appendProgressPayment(view *actionProgressView, current *actionProgress, session *Session) {
	for _, change := range current.Payment {
		before, bErr := exprScalar(change.Before)
		after, aErr := exprScalar(change.After)
		if bErr == nil && aErr == nil && before.typ == exprNumber && after.typ == exprNumber {
			stat := strings.TrimSuffix(strings.TrimPrefix(change.Field, "stat."), ".current")
			name := session.Ruleset.Registry.Stats[stat].Name
			if name == "" {
				name = "Ресурс"
			}
			view.Payment = append(view.Payment, actionProgressCost{Name: name, Amount: new(big.Rat).Sub(before.num, after.num).RatString()})
		}
	}
}

func pendingActionViews(session *Session, p *peer) []*actionProgressView {
	if len(session.PendingActions) == 0 {
		return nil
	}
	a := audienceForAction(session, p)
	var out []*actionProgressView
	for _, current := range session.PendingActions {
		if view := projectActionProgress(session, a, current); view != nil {
			out = append(out, view)
		}
	}
	return out
}

func (s *Server) publishActionProgress(session *Session, current *actionProgress, presentation *actionJournalEntry, previous *actionProgress) {
	wasShared := previous != nil && activeActionProgress(previous).sharedRoll()
	shared := activeActionProgress(current).sharedRoll()
	for p := range s.peers {
		if p.session != session.ID || p.sceneID != current.SceneID {
			continue
		}
		owner := p.member.ID == current.OwnerID || peerCanReadTrace(p)
		if !owner && !shared && !wasShared {
			continue
		}
		a := audienceForAction(session, p)
		owner = owner && (!p.playerPreview || a.controlsActionActor(current.Request))
		view := projectActionProgress(session, a, current)
		if !owner && view == nil && (!wasShared || !a.seesCheck(activeActionProgress(previous)) || activeActionProgress(previous).Help != nil && projectActionProgress(session, a, previous) == nil) {
			continue
		}
		note := ""
		if current.Status == "interrupted" {
			note = current.Reason
		}
		message := map[string]any{"type": "actionProgress", "sceneId": current.SceneID, "executionId": current.ID,
			"progress": view, "status": current.Status, "reason": note}
		// The terminal summary carries the same already-public roll totals as
		// the journal. Keep it separate from resumable workflow state.
		if current.Status == "completed" && len(current.Rolls) != 0 && a.validateActionActorTarget(current.Request) == nil {
			if _, ok := a.project(presentation); ok {
				source := ""
				if owner {
					source = current.Request.SourceID
				}
				message["completed"] = map[string]any{"characterId": current.Request.CharacterID, "actionId": current.Request.ActionID, "sourceId": source, "rolls": a.projectedRolls(current.Rolls, current.Request.CharacterID, current.Request.Target)}
			}
		}
		if id := a.presentationID(presentation); id != "" {
			message["presentationId"] = id
		}
		s.send(p, message)
	}
}

// A GM waiting for another participant's save can run an independent
// encounter. Keep serialization for the same scene or the same actor.
func (p *actionProgress) blocksAction(owner, scene, actor string, area bool) bool {
	return p.OwnerID == owner && (p.Area == nil && !area || p.SceneID == scene || p.Request.CharacterID == actor)
}

func validatePendingActions(session *Session) error {
	if len(session.PendingActions) > maxPendingActions {
		return fmt.Errorf("too many pending actions")
	}
	var checked []*actionProgress
	for id, current := range session.PendingActions {
		if current == nil || id == "" || current.ID != id || current.CampaignID != session.ID || current.OwnerID == "" ||
			current.SceneID == "" || current.Request.ActionID == "" || current.Request.CharacterID == "" ||
			current.Version == 0 || current.Version > maxProgressVersion || current.Step < 0 || current.Step >= maxActionSteps ||
			current.StepID == "" || current.Status != "waiting" || current.Deadline.IsZero() ||
			len(current.Results) > maxCompoundResults || len(current.Params) > 0 || len(current.Rolls) > maxActionSteps || !validPendingCheck(current, session.Ruleset.actionPlans[current.Request.ActionID]) || !validPendingChoice(current) || len(current.Payment) > maxCostResources || !validActionOutcomes(current.Outcomes) || !validSavedSpatialEffects(current.SpatialEffects) {
			return fmt.Errorf("invalid pending action %q", id)
		}
		if len(current.Locals) != 0 && !validSavedStepLocals(session.Ruleset.actionPlans[current.Request.ActionID], current) {
			return fmt.Errorf("invalid saved locals in action %q", id)
		}
		if !validSavedEffectParents(session.Ruleset.actionPlans[current.Request.ActionID], current) {
			return fmt.Errorf("invalid saved effect parents in action %q", id)
		}
		if current.Compound == nil {
			for _, value := range current.Results {
				if _, ok := value.binding(); !ok {
					return fmt.Errorf("invalid saved result in action %q", id)
				}
			}
		}
		if current.Compound != nil {
			if err := validateActionCallState(session.Ruleset.actionPlans, current, current, 1); err != nil {
				return err
			}
		} else if current.Call != nil || current.Area != nil {
			return fmt.Errorf("subaction without a compound root")
		}
		for _, other := range checked {
			if other.blocksAction(current.OwnerID, current.SceneID, current.Request.CharacterID, current.Area != nil) {
				return fmt.Errorf("conflicting pending actions")
			}
		}
		checked = append(checked, current)
	}
	return nil
}
