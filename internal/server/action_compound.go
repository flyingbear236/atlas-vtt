package server

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

var errCallSelection = errors.New("выберите допустимое поддействие, источник и цель")

func activeActionProgress(progress *actionProgress) *actionProgress {
	for progress.Call != nil && progress.Call.Child != nil {
		progress = progress.Call.Child
	}
	return progress
}

func hasCallSelection(input *actionStepRequest) bool {
	return input.Stop || input.SourceID != "" || input.ActorTokenID != "" || input.Target != nil || input.TargetTokenID != "" || input.Point != nil
}

type compoundFrame struct {
	automaticOnly  bool
	loss           *lossResponse
	unpublished    *ActionExecutionResult
	parent         *actionProgress
	args           []callExpression
	id, parentStep string
	displayName    string
	iteration      int
	depth          int
	child          bool
	grantedSource  bool
}

type compoundExecution struct {
	server    *Server
	audience  actionAudience
	command   Command
	root      *actionProgress
	rootID    string
	manual    bool
	limits    actionCompoundState
	commits   []*actionCommit
	completed int // prefix through the last independently completed "each" child
	published map[string]int

	preparation actionPreparation
}

func (s *Server) prepareCompoundAction(a actionAudience, c Command, req ActionExecutionRequest, previous *actionProgress, stream, digest string) (*actionCommit, error) {
	run := compoundExecution{server: s, audience: a, command: c, rootID: id(), manual: a.session.CombatSettings.ActionRollMode == "manual", published: map[string]int{}}
	if f := a.movementReply; f != nil && f.Auto {
		run.manual = false
	}
	if previous != nil {
		run.root, run.rootID, run.manual = previous, previous.ID, previous.ManualRolls
		if a.movementReply != nil {
			// The maneuver owns this progress instead of PendingActions.
			run.published[run.rootID] = len(previous.Rolls)
		}
		if previous.Compound != nil {
			run.limits = *previous.Compound
			run.limits.History = slices.Clone(run.limits.History)
		}
	}
	result, err := run.advance(req, previous, c.ActionStep, compoundFrame{id: run.rootID, depth: 1, grantedSource: directlyGrantedSource(a.session, req)})
	if err == nil {
		result.progress.Compound = &run.limits
		commit, failure := s.actionCommitFromResult(a.session, a, c, req, result, stream, digest)
		if failure == nil {
			if seen := run.published[run.rootID]; seen != 0 {
				commit.entry.NamedRolls = result.progress.Rolls[seen:]
			}
			commit.earlier = run.commits
			return commit, nil
		}
		err = failure
	}
	// A checkpoint before a call makes the paid draft visible to the child.
	// It is still provisional until that step succeeds or actually pauses.
	// Never undo a completed child or a payment from an earlier command.
	for len(run.commits) > run.completed {
		last := run.commits[len(run.commits)-1]
		last.rollback(a.session)
		if last.entry.Roll != nil {
			a.session.RollRevision--
		}
		run.commits = run.commits[:len(run.commits)-1]
	}
	if len(run.commits) == 0 && errors.Is(err, errPoolPrice) {
		return nil, errPoolPrice
	}
	if len(run.commits) == 0 && errors.Is(err, errBonusPrice) {
		return nil, errBonusPrice
	}
	if len(run.commits) == 0 && (previous == nil || errors.Is(err, errCallSelection) || errors.Is(err, errActionStepChoice)) {
		if public := publicBudgetError(err); public != nil {
			return nil, public
		}
		if errors.Is(err, errActionTargetNeeded) {
			return nil, errActionTargetNeeded
		}
		// Match the plain action's public rejection without exposing the call path.
		if errors.Is(err, errActionOutOfRange) {
			return nil, errActionOutOfRange
		}
		return nil, err
	}
	reason := actionInterruptionReason(err, "Не удалось выполнить поддействие")
	current := *run.root
	current.Compound = &run.limits
	commit := s.interruptActionProgress(a.session, &current, a.peer.member, c.Seq, stream, digest, reason, "interrupted")
	commit.earlier = run.commits
	s.diagnosticActionResult(c, result, err, 0)
	return commit, nil
}

func (r *compoundExecution) execute(req ActionExecutionRequest, previous *actionProgress, input *actionStepRequest, frame compoundFrame) (ActionExecutionResult, error) {
	req.at = r.audience.at
	if err := r.audience.validateActionActorTarget(req); err != nil {
		return ActionExecutionResult{}, err
	}
	if err := r.audience.validateSpatialRequest(req); err != nil {
		return ActionExecutionResult{}, err
	}
	context := &actionCallContext{preparation: &r.preparation, limits: &r.limits, child: frame.child, manual: r.manual, args: frame.args, parent: frame.parent, unpublished: frame.unpublished}
	context.audience = &r.audience
	if frame.automaticOnly {
		context.automaticOnly = true
		context.manual = false
	}
	if frame.loss != nil {
		context.loss = frame.loss
		context.params = map[string]actionStepValue{"loss": impactNumber(frame.loss.Amount)}
		context.forcedCheck = true
	}
	if f := r.audience.movementReply; f != nil {
		context.eventTargetTokenID = r.audience.eventTargetTokenID
		if !frame.child {
			context.reaction = true
			context.reactionParams = &f.Parameters
		}
	}
	for {
		out, err := executeActionFrame(r.audience.session, r.audience.scene.ID, r.audience.peer.member, req, r.server.rollService.rng, previous, input, context)
		if previous == nil && out.progress != nil {
			out.progress.ID = frame.id
		}
		if !frame.child && out.progress != nil {
			r.root = out.progress
		}
		p := out.progress
		if err != nil || p == nil || p.Help == nil || !p.Help.Final || p.Help.Waiting {
			return out, err
		}
		// An automatic or previously declared response needs no client turn.
		// Make the payment and the immutable roll visible before executing it.
		from := 0
		if previous != nil {
			from = len(previous.Rolls)
		}
		if err := r.checkpoint(req, out, frame, from); err != nil {
			return out, err
		}
		r.completed = len(r.commits)
		r.runReply(p, p.Help.Options[0], frame.depth)
		previous, input, context.unpublished = p, nil, nil
	}
}

func (r *compoundExecution) advance(req ActionExecutionRequest, previous *actionProgress, input *actionStepRequest, frame compoundFrame) (ActionExecutionResult, error) {
	var out ActionExecutionResult
	if frame.depth > maxActionCallDepth {
		return out, fmt.Errorf("compound call depth exceeded")
	}
	readRolls := 0
	if previous != nil {
		readRolls = len(previous.Rolls)
	}
	if previous != nil && previous.Call != nil && previous.Call.Boundary == nil {
		plan := r.audience.session.Ruleset.actionPlans[req.ActionID]
		if plan.objectAnchor || plan.dropsItem && !previous.LossCommitted {
			// Recheck the parent before a resumed child can commit damage.
			// The anchor or the landing layer may have changed during the wait.
			var err error
			out, err = r.execute(req, previous, nil, frame)
			if err != nil {
				return out, err
			}
		} else {
			out = resultForCall(previous.copyForTransition())
		}
		if !frame.child {
			r.root = out.progress
		}
	} else {
		if previous != nil && previous.Help != nil && previous.Help.Final && input != nil {
			if input.ChoiceID == "accept" && !input.expired {
				o, ok := previous.Help.replySelection(input)
				if !ok {
					return out, errActionStepChoice
				}
				r.runReply(previous, o, frame.depth)
			}
			input = nil
		}
		if input != nil && hasCallSelection(input) {
			return out, errActionStepChoice
		}
		if previous != nil && input != nil && previous.Call == nil {
			step := r.audience.session.Ruleset.actionPlans[req.ActionID].steps[previous.Step]
			switch step.kind {
			case "roll":
				if previous.Check == nil && (input.ChoiceID != "" || !previous.ManualRolls) {
					return out, errActionStepChoice
				}
			case "choice":
				if !slices.ContainsFunc(step.edges, func(edge actionStepEdge) bool { return edge.id == input.ChoiceID }) {
					return out, errActionStepChoice
				}
			default:
				return out, errActionStepChoice
			}
		}
		var err error
		out, err = r.execute(req, previous, input, frame)
		if err != nil {
			return out, err
		}
		input = nil
	}
	var pendingLoss *actionCallState
	for out.progress != nil && out.progress.Call != nil {
		parent := out.progress
		if parent.Call.Boundary != nil {
			return out, nil
		}
		if len(parent.Call.Loss) != 0 {
			return r.advanceLoss(parent, frame, input)
		}
		plan := r.audience.session.Ruleset.actionPlans[req.ActionID]
		step := plan.steps[parent.Step]
		call := parent.Call
		if call.Done < call.Count && !frame.grantedSource && !step.call.optional &&
			!slices.ContainsFunc(step.call.candidates, func(candidate actionCallCandidate) bool { return candidate.inheritedObjects == nil }) {
			return out, fmt.Errorf("configured source or target unavailable")
		}
		if out.Plan != nil || out.Roll != nil || len(out.Messages) != 0 || len(out.Outcomes) != 0 {
			// A silent calculation must not split an attack and its damage
			// into two journal entries. Always commit actual writes first.
			if step.call.commit == "one" && out.Plan == nil {
				pending := out
				frame.unpublished = &pending
			} else {
				if err := r.checkpoint(req, out, frame, readRolls); err != nil {
					return out, err
				}
				readRolls = len(parent.Rolls)
			}
		}
		out = resultForCall(parent)
		if call.Child == nil && input != nil && input.Stop {
			onlyStop := *input
			onlyStop.Stop = false
			if !step.call.optional || input.ChoiceID != "" || hasCallSelection(&onlyStop) {
				return out, errActionStepChoice
			}
			call.Count = call.Done
			input = nil
		}
		if call.Done == call.Count {
			var err error
			out, err = r.execute(req, parent, nil, frame)
			frame.unpublished = nil
			if err != nil {
				return out, err
			}
			continue
		}
		if call.Child == nil && step.call.asks() && input == nil {
			parent.Status = "waiting"
			return out, nil
		}
		childFrame := compoundFrame{child: true, parent: parent, parentStep: step.id, iteration: call.Done + 1, depth: frame.depth + 1}
		var childReq ActionExecutionRequest
		var childInput *actionStepRequest
		var childRolls int
		if call.Child != nil {
			if reason := progressContextInvalid(r.audience.session, call.Child, time.Now(), r.root.areaToken()); reason != "" {
				return out, fmt.Errorf("%s", reason)
			}
			childFrame.id, childReq, childInput = call.Child.ID, call.Child.Request, input
			childRolls = len(call.Child.Rolls)
		} else {
			var err error
			childReq, call.Candidate, err = r.audience.callRequest(parent, step.call, input)
			if err != nil {
				if input == nil {
					return out, fmt.Errorf("configured source or target unavailable")
				}
				return out, err
			}
			if step.call.area == nil {
				r.limits.Calls++
				if r.limits.Calls > maxActionCalls {
					return out, fmt.Errorf("compound call limit exceeded")
				}
			}
			childFrame.id = id()
		}
		selected := slices.IndexFunc(step.call.candidates, func(c actionCallCandidate) bool { return c.id == call.Candidate })
		if selected < 0 {
			return out, errActionProgressGone
		}
		candidate := step.call.candidates[selected]
		consumes := childReq.SourceID != "" && r.audience.session.Ruleset.actionPlans[childReq.ActionID].consumesItem
		if consumes && r.audience.session.itemBusy(childReq.CharacterID, childReq.SourceID, r.rootID) {
			return out, errItemBusy
		}
		childFrame.grantedSource = frame.grantedSource && step.call.source == "same" && childReq.SourceID == parent.Request.SourceID
		if candidate.inheritedObjects != nil && !childFrame.grantedSource {
			return out, fmt.Errorf("configured source or target unavailable")
		}
		if call.Child != nil && (candidate.actionID != childReq.ActionID || step.call.source == "same" && childReq.SourceID != parent.Request.SourceID || step.call.source != "none" && !allowedCallItem(r.audience.session, childReq.CharacterID, childReq.SourceID, candidate)) {
			return out, errActionProgressGone
		}
		childFrame.args = candidate.args
		childFrame.displayName = r.audience.session.Ruleset.Registry.Actions[childReq.ActionID].Name
		// A shared internal body can keep the distinct titles of its public entries.
		if candidate.inheritedObjects != nil {
			childFrame.displayName = parent.ActionName
		} else if len(candidate.args) > 0 && candidate.name != "" {
			childFrame.displayName = candidate.name
		}
		var child ActionExecutionResult
		var err error
		if step.call.area != nil {
			before := len(r.commits)
			child, err = r.advanceAreaChild(childReq, call.Child, childInput, childFrame, step.call)
			if errors.Is(err, errActionTargetRejected) && call.Child == nil && len(r.commits) == before {
				if step.call.target == "choose" {
					return out, errCallSelection
				}
				// A later recipient can cease to qualify during a preceding
				// check. Never fill the vacancy from outside the frozen roster.
				input = nil
				call.Child, call.Candidate = nil, ""
				call.Done++
				continue
			}
		} else {
			child, err = r.advance(childReq, call.Child, childInput, childFrame)
		}
		input = nil
		if err != nil {
			return out, err
		}
		waiting := child.progress != nil && child.progress.Status == "waiting"
		if step.call.commit != "each" && child.Plan != nil {
			return out, fmt.Errorf("a computational subaction produced writes")
		}
		publishedLoss := child.progress != nil && child.progress.LossCommitted
		publish := !publishedLoss && (!waiting && step.call.commit == "each" || child.Plan != nil || child.Roll != nil || len(child.Messages) != 0 || len(child.Outcomes) != 0 || child.progress != nil && len(child.progress.Rolls) > childRolls)
		if pending := frame.unpublished; pending != nil && (waiting || publish) {
			if err := r.checkpoint(req, *pending, frame, readRolls); err != nil {
				return out, err
			}
			frame.unpublished = nil
			readRolls = len(parent.Rolls)
		}
		if publish {
			if err := r.checkpoint(childReq, child, childFrame, childRolls); err != nil {
				return out, err
			}
			if !waiting && step.call.commit == "each" {
				r.completed = len(r.commits)
			}
		}
		if waiting && publishedLoss && call.Done+1 == call.Count && plan.dropsAfter(step) {
			// The hit is committed. Land the item in this same transaction,
			// before handing the outstanding loss check to its recipient.
			pendingLoss = child.progress.Call
			pendingLoss.Candidate = childReq.ActionID
		} else if waiting {
			call.Child = child.progress
			parent.Status = "waiting"
			return out, nil
		}
		// The child owns the shot and its outcome. Remember it across any
		// later pauses so completing the wrapper cannot fire a second time.
		if (child.projectileAim != nil || child.progress != nil && child.progress.DelegatedShot) && step.call.commit == "each" && step.call.source == "same" && step.call.target == "same" {
			parent.DelegatedShot = true
		}
		if step.call.commit == "one" {
			if len(child.outputs) == 0 {
				return out, fmt.Errorf("missing named output")
			}
			for name, value := range child.outputs {
				parent.Results[returnKey(step.id, name)] = value
			}
			if len(plan.impacts) > 0 {
				calc := r.audience.session.Ruleset.actionPlans[candidate.actionID]
				if rule := calc.impactRule(); rule != nil && rule.transition != "" {
					r.limits.Results -= len(calc.params) + len(calc.steps[1].locals)
				}
			}
		}
		if step.call.commit == "sum" {
			if err := addCallOutput(call, child.output); err != nil {
				return out, err
			}
		}
		summary := actionChildSummary{Name: childFrame.displayName}
		if child.progress != nil {
			summary.Note = child.progress.Reason
			if outcomes := child.progress.Outcomes; len(outcomes) != 0 {
				latest := outcomes[len(outcomes)-1]
				latest.Message = ""
				summary.Outcome = &latest
			}
		}
		if child.progress == nil && len(child.Outcomes) > 0 {
			latest := child.Outcomes[len(child.Outcomes)-1]
			latest.Message = ""
			summary.Outcome = &latest
		}
		// Keep the owner's accepted choice label, never a silent calculation.
		if step.call.area == nil && (step.call.commit != "one" || call.Child != nil) {
			r.limits.History = append(r.limits.History, summary)
		}
		call.Child, call.Candidate = nil, ""
		call.Done++
		// After the last child consumes the wrapper's own item, a bare finish
		// has no reads or writes. Reopening the missing source would turn a
		// successful, committed use into a spurious interruption.
		if consumes && call.Done == call.Count && childReq.SourceID == req.SourceID && child.Plan != nil {
			last := plan.steps[step.next]
			if last.kind == "finish" && last.program == nil && len(last.outputs) == 0 && len(last.locals) == 0 &&
				slices.ContainsFunc(child.Plan.Operations, func(op ActionOperation) bool {
					return op.Kind == "consume" && op.Instance.CharacterID == req.CharacterID && op.Instance.ItemID == req.SourceID
				}) {
				r.limits.Ops++
				if r.limits.Ops > maxCompoundOps {
					return out, fmt.Errorf("compound operation limit exceeded")
				}
				parent.Call, parent.Step, parent.StepID = nil, step.next, last.id
				parent.complete(last)
			}
		}
	}
	if p := out.progress; p != nil && p.Status == "completed" && out.Plan != nil && !p.LossCommitted {
		if pendingLoss == nil {
			if losses := r.lossResponses(p, out.Plan); len(losses) > 0 {
				pendingLoss = &actionCallState{Count: len(losses), Loss: losses, Sum: "0"}
			}
		}
		if pendingLoss != nil {
			if err := r.checkpoint(req, out, frame, readRolls); err != nil {
				return out, err
			}
			r.completed = len(r.commits)
			p.LossCommitted = true
			p.DelegatedShot = p.DelegatedShot || out.projectileAim != nil
			p.Call = pendingLoss
			if pendingLoss.Child != nil {
				p.Status = "waiting"
				return resultForCall(p), nil
			}
			return r.advanceLoss(p, frame, nil)
		}
	}
	return out, nil
}

func resultForCall(progress *actionProgress) ActionExecutionResult {
	req := progress.Request
	out := ActionExecutionResult{progress: progress, ActionID: req.ActionID, ModeID: req.ModeID, ModeName: progress.ModeName,
		Actor: ActionInstanceRef{CharacterID: req.CharacterID}, Target: req.Target}
	if req.SourceID != "" {
		out.Source = &ActionInstanceRef{CharacterID: req.CharacterID, ItemID: req.SourceID}
	}
	return out
}

func addCallOutput(call *actionCallState, output *actionStepValue) error {
	if output == nil || output.Type != exprNumber {
		return fmt.Errorf("subaction did not export a number")
	}
	total, ok := new(big.Rat).SetString(call.Sum)
	raw, valid := output.binding()
	if !ok || !valid {
		return fmt.Errorf("invalid summed output")
	}
	value, err := checkedRat(total.Add(total, raw.(*big.Rat)))
	if err != nil {
		return err
	}
	frozen, err := freezeActionStepValue(value)
	if err != nil {
		return err
	}
	call.Sum = frozen.Text
	return nil
}

func (r *compoundExecution) checkpoint(req ActionExecutionRequest, result ActionExecutionResult, frame compoundFrame, previousRolls int) error {
	command := r.command
	command.Seq = 0
	a := r.audience
	if parent := frame.parent; parent != nil && parent.Area != nil && req.Target != nil {
		plan := a.session.Ruleset.actionPlans[parent.Request.ActionID]
		if plan.steps[parent.Step].call == plan.areaCall && parent.Call.Done < len(parent.Area.Targets) {
			a.areaTarget = parent.Area.Targets[parent.Call.Done]
		}
	}
	commit, err := r.server.actionCommitFromResult(a.session, a, command, req, result, "", "")
	if err != nil {
		return err
	}
	commit.progress = nil
	commit.entry.WorkflowID = r.rootID
	commit.entry.Checkpoint = true
	if frame.child {
		commit.entry.ChildID, commit.entry.CallStep, commit.entry.Iteration = frame.id, frame.parentStep, frame.iteration
		commit.entry.ActionName = frame.displayName
		if a.includesAreaTarget(req.Target) {
			commit.entry.SpatialArea = true
			commit.entry.CheckTargetToken = req.TargetTokenID
			commit.entry.GMOnly = commit.entry.GMOnly || a.scene.Tokens[req.TargetTokenID].Hidden
		}
	}
	if result.progress != nil {
		from := max(previousRolls, r.published[frame.id])
		commit.entry.NamedRolls = result.progress.Rolls[from:]
		r.published[frame.id] = len(result.progress.Rolls)
		if h := result.progress.Help; result.progress.Status == "calling" || h != nil && h.Final && !h.Waiting {
			commit.entry.WorkflowState = "checkpoint"
		}
	}
	oldRolls := r.audience.session.RollRevision
	commit.apply(r.audience.session)
	if commit.plan != nil {
		// A committed draft can also change equipment, area grants or other
		// characters. Only the definitions remain invariant across a write.
		r.preparation.actor, r.preparation.target = preparedCharacter{}, preparedCharacter{}
	}
	if err := commit.reconcileAreas(r.audience.session); err != nil {
		commit.rollback(r.audience.session)
		r.audience.session.RollRevision = oldRolls
		return err
	}
	r.commits = append(r.commits, commit)
	return nil
}

func (a actionAudience) callRequest(parent *actionProgress, call *actionCall, input *actionStepRequest) (ActionExecutionRequest, string, error) {
	candidate := call.candidates[0]
	if input != nil {
		index := slices.IndexFunc(call.candidates, func(c actionCallCandidate) bool { return c.id == input.ChoiceID })
		if index < 0 {
			return ActionExecutionRequest{}, "", errCallSelection
		}
		candidate = call.candidates[index]
	}
	plan := a.session.Ruleset.actionPlans[candidate.actionID]
	req := ActionExecutionRequest{CharacterID: parent.Request.CharacterID, ActorTokenID: parent.Request.ActorTokenID,
		ActionID: candidate.actionID, ModeID: candidate.modeID}
	if input != nil && input.ActorTokenID != "" {
		if !plan.spatialIn(a.scene) || call.target != "choose" || req.ActorTokenID != "" && req.ActorTokenID != input.ActorTokenID {
			return req, "", errCallSelection
		}
		req.ActorTokenID = input.ActorTokenID
	}
	switch call.source {
	case "same":
		req.SourceID = parent.Request.SourceID
	case "choose":
		if input != nil {
			req.SourceID = input.SourceID
		}
	}
	if input != nil && call.source != "choose" && input.SourceID != "" {
		return req, "", errCallSelection
	}
	if call.source != "none" && !allowedCallItem(a.session, req.CharacterID, req.SourceID, candidate) {
		return req, "", errCallSelection
	}
	switch call.target {
	case "area":
		if input != nil || parent.Area == nil || parent.Call.Done >= len(parent.Area.Targets) {
			return req, "", errCallSelection
		}
		t := parent.Area.Targets[parent.Call.Done]
		req.Target, req.TargetTokenID = &ActionInstanceRef{CharacterID: t.Character}, t.Token
		return req, candidate.id, nil // validated by execute with server-selected scope
	case "same":
		req.Target, req.TargetTokenID, req.Point = parent.Request.Target, parent.Request.TargetTokenID, parent.Request.Point
	case "choose":
		a.areaTarget = areaMember{}
		if input != nil {
			req.Target, req.TargetTokenID, req.Point = input.Target, input.TargetTokenID, input.Point
		}
		if req.Target == nil && req.Point == nil {
			return req, "", errCallSelection
		}
	}
	if input != nil && call.target != "choose" && (input.Target != nil || input.TargetTokenID != "" || input.Point != nil) {
		return req, "", errCallSelection
	}
	if call.target == "choose" && !validCallTarget(plan.selector, req) {
		return req, "", errCallSelection
	}
	if err := a.validateActionActorTarget(req); err != nil {
		return req, "", errCallSelection
	}
	if err := a.validateSpatialRequest(req); err != nil {
		return req, "", errCallSelection
	}
	if call.area != nil && !parent.chooseAreaTarget(req) {
		return req, "", errCallSelection
	}
	return req, candidate.id, nil
}

func validCallTarget(selector string, req ActionExecutionRequest) bool {
	switch selector {
	case "select(door)":
		return req.Point == nil && req.TargetTokenID == "" && req.Target != nil && validDoorRef(*req.Target)
	case "select(point)":
		return req.Target == nil && req.TargetTokenID == "" && req.Point != nil
	case "select(character)":
		return req.Point == nil && req.Target != nil && req.Target.CharacterID != "" && req.Target.ItemID == "" && req.Target.ElementID == "" && req.Target.DoorID == "" && req.Target.FloorID == ""
	case "select(object)":
		return req.Point == nil && req.TargetTokenID == "" && req.Target != nil && req.Target.ElementID != "" && req.Target.CharacterID == "" && req.Target.ItemID == "" && req.Target.DoorID == "" && req.Target.FloorID == ""
	}
	return false
}

func allowedCallItem(session *Session, actorID, itemID string, candidate actionCallCandidate) bool {
	actor := effectiveCharacterConfig(session.CharacterInstances[actorID], EffectiveRegistry{Presets: session.Ruleset.Registry.Presets})
	item, ok := findInventoryItem(actor, itemID)
	return ok && item.Equipped &&
		(candidate.inheritedObjects == nil || candidate.inheritedObjects[item.ObjectID]) &&
		(len(candidate.objects) == 0 || slices.Contains(candidate.objects, item.ObjectID))
}

func directlyGrantedSource(session *Session, req ActionExecutionRequest) bool {
	if req.SourceID == "" || !session.Ruleset.actionPlans[req.ActionID].inheritsSource {
		return false
	}
	registry := session.Ruleset.Registry
	actor := effectiveCharacterConfig(session.CharacterInstances[req.CharacterID], EffectiveRegistry{Presets: registry.Presets})
	item, ok := findInventoryItem(actor, req.SourceID)
	return ok && item.Equipped && registry.mechanics != nil &&
		slices.Contains(registry.mechanics.objects[item.ObjectID].actions, req.ActionID)
}

func compoundPublication(commit *actionCommit) []*actionCommit {
	// Each journal event keeps its own renderable roll. Character watchers
	// receive one projection of the durable final state for this command.
	batch := make([]*actionCommit, 0, len(commit.earlier)+1)
	changeBefore := map[string]CharacterInstance{}
	changed := map[string]bool{}
	otherAreas := map[string]bool{}
	plan := &ActionChangePlan{SceneID: commit.entry.SceneID}
	collect := func(current *actionCommit) {
		for id, before := range current.previous {
			if _, ok := changeBefore[id]; !ok {
				changeBefore[id] = before
			}
		}
		maps.Copy(changed, current.changed)
		if clock := current.areaClock; clock != nil {
			for id, before := range clock.before {
				if _, ok := changeBefore[id]; !ok {
					changeBefore[id] = before
				}
			}
			maps.Copy(changed, clock.changed)
			for scene := range clock.areaBefore {
				if scene.ID != commit.entry.SceneID || current.plan == nil || len(current.plan.areas) == 0 && len(current.plan.doors) == 0 {
					otherAreas[scene.ID] = true
				}
			}
		}
		if current.plan != nil {
			if current.plan.placement != nil {
				plan.placement = current.plan.placement
			}
			plan.Changes = append(plan.Changes, current.plan.Changes...)
			plan.areas = append(plan.areas, current.plan.areas...)
			if len(current.plan.doors) > 0 {
				if plan.doors == nil {
					plan.doors = map[ActionInstanceRef]bool{}
				}
				maps.Copy(plan.doors, current.plan.doors)
			}
		}
	}
	for _, earlier := range commit.earlier {
		collect(earlier)
		event := *earlier
		event.changed = nil
		if event.plan != nil {
			view := *event.plan
			view.areas = nil
			view.doors = nil
			view.placement = nil
			event.plan = &view
		}
		batch = append(batch, &event)
	}
	collect(commit)
	final := *commit
	final.changed, final.progress = nil, nil
	if final.plan != nil {
		view := *final.plan
		view.areas = nil
		view.doors = nil
		view.placement = nil
		final.plan = &view
	}
	batch = append(batch, &final)
	// The wrapper can finish without a roll. Attach its combined state and
	// next step to the last roll, or to the last announcement for a roll-free command.
	presentation := &final
	var lastRoll *actionCommit
	for _, event := range batch {
		if event.entry.Roll != nil {
			lastRoll = event
		} else if event.entry.hasAnnouncement() {
			presentation = event
			if lastRoll != nil {
				event.afterRoll = &lastRoll.entry
			}
		}
	}
	if lastRoll != nil {
		presentation = lastRoll
	}
	if presentation.plan != nil {
		plan.areaBursts = presentation.plan.areaBursts
	}
	presentation.previous, presentation.changed, presentation.plan = changeBefore, changed, plan
	presentation.publishAreas, presentation.progress = otherAreas, commit.progress
	presentation.previousProgress = commit.previousProgress
	return batch
}

type actionCallSourceView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type actionCallCandidateView struct {
	AreaTargets []actionTargetOption   `json:"areaTargets,omitempty"`
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Selector    string                 `json:"selector,omitempty"`
	Policy      map[string]any         `json:"policy,omitempty"`
	Spatial     bool                   `json:"spatial,omitempty"`
	Sources     []actionCallSourceView `json:"sources,omitempty"`
}

type actionCallView struct {
	Done       int                       `json:"done"`
	Count      int                       `json:"count"`
	Optional   bool                      `json:"optional,omitempty"`
	Candidates []actionCallCandidateView `json:"candidates,omitempty"`
}

func projectActionCall(a actionAudience, root, current *actionProgress, call *actionCall, canChoose bool) *actionCallView {
	session := a.session
	view := &actionCallView{Done: current.Call.Done, Count: current.Call.Count, Optional: call.optional}
	if !canChoose {
		return view
	}
	reg, err := rollRegistry(session)
	if err != nil {
		return view
	}
	actor := effectiveCharacterConfig(session.CharacterInstances[current.Request.CharacterID], reg)
	var granted []ActionSource
	if slices.ContainsFunc(call.candidates, func(candidate actionCallCandidate) bool {
		return !session.Ruleset.actionPlans[candidate.actionID].callOnly
	}) {
		state, err := characterStatsForRegistry(actor, reg)
		if err != nil {
			return view
		}
		granted = state.ActionSources
	}
	grantedSource := directlyGrantedSource(session, root.Request)
	for frame := root; grantedSource && frame != current; frame = frame.Call.Child {
		parent := session.Ruleset.actionPlans[frame.Request.ActionID]
		grantedSource = parent.steps[frame.Step].call.source == "same"
	}
	for _, candidate := range call.candidates {
		child := session.Ruleset.actionPlans[candidate.actionID]
		allowed := func(sourceID string) bool {
			if sourceID != "" && child.consumesItem && session.itemBusy(actor.ID, sourceID, root.ID) {
				return false
			}
			return child.callOnly || slices.Contains(granted, ActionSource{ActionID: candidate.actionID, SourceID: sourceID})
		}
		option := actionCallCandidateView{ID: candidate.id, Name: candidate.name}
		if option.Name == "" {
			option.Name = reg.Actions[candidate.actionID].Name
		}
		if option.Name == "" {
			option.Name = "Поддействие"
		}
		if call.target == "choose" {
			option.Selector = child.selector
			if call.area != nil {
				for _, member := range current.Area.Targets[current.Call.Done:] {
					t := a.scene.tokenAt(member.Token, a.at)
					ref := ActionInstanceRef{CharacterID: member.Character}
					if t.CharacterInstanceID == member.Character && a.seesTargetToken(t) && a.allowsTargetWrites(child.targetAccess, &ref) {
						option.AreaTargets = append(option.AreaTargets, actionTargetOption{ActionInstanceRef: ref, TokenID: member.Token})
					}
				}
				if len(option.AreaTargets) == 0 {
					continue
				}
			}
			option.Spatial = child.spatialIn(session.Scenes[current.SceneID])
			if option.Spatial {
				p := child.spatialPolicy
				option.Policy = map[string]any{"spatial": !p.disabled, "spatial_category": p.category, "ignore_spatial": p.ignore, "ignore_obstacle_presets": p.ignorePresets, "ignore_area_categories": p.ignoreAreas}
			}
		}
		switch call.source {
		case "choose":
			for _, item := range actor.Inventory {
				if item.Equipped && slices.Contains(candidate.objects, item.ObjectID) && allowed(item.ID) {
					option.Sources = append(option.Sources, actionCallSourceView{ID: item.ID, Name: inventoryItemName(reg.Objects, item)})
					if len(option.Sources) == maxCallSources {
						break
					}
				}
			}
			if len(option.Sources) == 0 {
				continue
			}
		case "same":
			if candidate.inheritedObjects != nil && !grantedSource || !allowed(current.Request.SourceID) || !allowedCallItem(session, actor.ID, current.Request.SourceID, candidate) {
				continue
			}
		default:
			if !allowed("") {
				continue
			}
		}
		view.Candidates = append(view.Candidates, option)
	}
	return view
}

func compoundContextInvalid(session *Session, current *actionProgress, now time.Time) string {
	for frame := current; frame != nil; {
		if reason := progressContextInvalid(session, frame, now, current.areaToken()); reason != "" {
			return reason
		}
		if frame.Call == nil {
			break
		}
		frame = frame.Call.Child
	}
	return ""
}

func validateActionCallState(plans map[string]compiledAction, root, frame *actionProgress, depth int) error {
	if c := frame.Compound; c != nil {
		if c.Calls < 0 || c.Calls > maxActionCalls || c.Ops < 0 || c.Ops > maxCompoundOps ||
			c.Results < 0 || c.Results > maxCompoundResults || len(c.History) > maxActionCalls {
			return fmt.Errorf("invalid compound action limits")
		}
		for _, child := range c.History {
			if child.Outcome != nil && (child.Outcome.Message != "" || !validActionOutcomes([]ActionOutcome{*child.Outcome})) {
				return fmt.Errorf("invalid saved child outcome")
			}
		}
	}
	if depth > maxActionCallDepth || frame.CampaignID != root.CampaignID || frame.SceneID != root.SceneID ||
		frame.OwnerID != root.OwnerID || frame.Request.CharacterID != root.Request.CharacterID ||
		frame.Definition != root.Definition || frame.InCombat != root.InCombat || frame.TurnID != root.TurnID ||
		frame.ID == "" || frame.Status != "waiting" || frame.Step < 0 || frame.Step >= maxActionSteps ||
		frame.StepID == "" || frame.Version == 0 || frame.Version > maxProgressVersion ||
		len(frame.Results) > maxCompoundResults || !validCallParams(plans[frame.Request.ActionID].params, frame.Params) || len(frame.Rolls) > maxActionSteps || !validPendingCheck(frame, plans[frame.Request.ActionID]) || !validPendingChoice(frame) || len(frame.Payment) > maxCostResources || !validActionOutcomes(frame.Outcomes) || !validSavedSpatialEffects(frame.SpatialEffects) {
		return fmt.Errorf("invalid saved subaction")
	}
	plan := plans[frame.Request.ActionID]
	if frame.Step >= len(plan.steps) || plan.steps[frame.Step].id != frame.StepID || !validSavedStepLocals(plan, frame) || !validSavedEffectParents(plan, frame) {
		return fmt.Errorf("invalid saved call step")
	}
	if !frame.validArea(plan) || !frame.validPendingImpact(plans, plan) {
		return fmt.Errorf("invalid saved resource impact")
	}
	ordinary := 0
	for key, result := range frame.Results {
		if _, ok := result.binding(); !ok {
			return fmt.Errorf("invalid saved subaction result")
		}
		step, field, named := strings.Cut(key, "\x00")
		if !named {
			ordinary++
			continue
		}
		idx := slices.IndexFunc(plan.steps[:frame.Step], func(s actionStep) bool { return s.id == step })
		if result.Type == exprBool && slices.ContainsFunc(plan.steps[:frame.Step], func(s actionStep) bool {
			if s.check == nil {
				return false
			}
			for n, pool := range s.check.pools {
				if pool != nil && (n == 0 && s.id == step || n == 1 && s.check.opponentResult == step) && slices.ContainsFunc(pool.flags, func(f poolFlag) bool { return f.id == field }) {
					return true
				}
			}
			return false
		}) {
			continue
		}
		if idx < 0 || plan.steps[idx].call == nil || plan.steps[idx].call.commit != "one" ||
			plans[plan.steps[idx].call.candidates[0].actionID].returns[field] != result.Type {
			return fmt.Errorf("invalid saved named result")
		}
	}
	if ordinary > 2*maxActionSteps {
		return fmt.Errorf("too many saved results")
	}
	if call := frame.Call; call != nil {
		if call.Boundary != nil {
			if !frame.validBoundary(plans, plan) {
				return fmt.Errorf("invalid saved impact transition")
			}
			return validateActionCallState(plans, root, call.Child, depth+1)
		}
		if frame.LossCommitted || len(call.Loss) != 0 {
			if !frame.validLossCall(plan, plans) {
				return fmt.Errorf("invalid saved loss response")
			}
			return validateActionCallState(plans, root, call.Child, depth+1)
		}
		if step := plan.steps[frame.Step].call; step == nil || step.commit == "one" && call.Count != 1 || call.Count < 1 || step.area == nil && call.Count > maxActionCallRepeat || call.Done < 0 || call.Done >= call.Count {
			return fmt.Errorf("invalid saved repetition")
		}
		if _, ok := (actionStepValue{Type: exprNumber, Text: call.Sum}).binding(); !ok {
			return fmt.Errorf("invalid saved aggregate")
		}
		if call.Child != nil {
			if call.Child.ID == frame.ID || call.Candidate == "" {
				return fmt.Errorf("invalid saved child identity")
			}
			return validateActionCallState(plans, root, call.Child, depth+1)
		}
	}
	return nil
}

// A GM explicitly opts in to exposing reactions for visible geometry. Effect
// identifiers and formulas remain server-side even for public reactions.
type publicActionPolicy struct {
	spatialPreview
	MovementSide       int             `json:"movementSide,omitempty"`
	MovementEffectSide int             `json:"movementEffectSide,omitempty"`
	BlocksMovement     bool            `json:"blocksMovement,omitempty"`
	ActionSide         int             `json:"actionSide,omitempty"`
	EffectSide         int             `json:"effectSide,omitempty"`
	Actions            map[string]bool `json:"actions,omitempty"`
	Modified           bool            `json:"modified,omitempty"`
	ModifiedCategories []string        `json:"modifiedCategories,omitempty"`
	Category           string          `json:"category,omitempty"`
}

type publicActionEdge struct {
	FloorID string              `json:"floorId"`
	A       geom.ScenePoint     `json:"a"`
	B       geom.ScenePoint     `json:"b"`
	DoorID  string              `json:"doorId,omitempty"`
	Preset  string              `json:"preset,omitempty"`
	Policy  *publicActionPolicy `json:"policy,omitempty"`
	Reuse   int                 `json:"reuse,omitempty"`
}

func actionHintPolicy(actions *map[string]bool, actor, target *[]string, category string) publicActionPolicy {
	p := publicActionPolicy{Category: category, Modified: actor != nil && len(*actor) > 0 || target != nil && len(*target) > 0}
	if actions != nil {
		p.Actions = *actions
	}
	return p
}

func (p *publicActionPolicy) addCrossing(rules *[]board.CrossingEffect) {
	if rules == nil {
		return
	}
	for _, r := range *rules {
		if r.Event != "action" {
			continue
		}
		if r.Category == "" {
			p.Modified = true
		} else if !slices.Contains(p.ModifiedCategories, r.Category) {
			p.ModifiedCategories = append(p.ModifiedCategories, r.Category)
		}
	}
	slices.Sort(p.ModifiedCategories)
}

// A single visibility-filtered projection for aiming and movement. Repeated
// preset policies reference their first edge, scoped to this message only.
func projectActionHints(ss *Session, scene *Scene, floor string, region *SceneRegion, v *peerVision, player bool) []publicActionEdge {
	out := []publicActionEdge{}
	move, action := scene.ObstacleSettings.Collisions, scene.ObstacleSettings.SpatialActions
	if !move && !action || player && region == nil {
		return out
	}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	if player && f.publicGuides == 0 || len(f.guides.edges) == 0 {
		return out
	}
	visible := func(p geom.ScenePoint) bool {
		return renderAllowsPoint(scene.Floors[floor], p) && visionSeesDoor(v, floor, p)
	}
	type policyKey struct {
		name  string
		props board.ObstacleProperties
	}
	seen := map[policyKey]int{}
	visit := func(e obstacleEdge) {
		a, b := geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
		if player && (!visible(a) || !visible(b) || !visible(geom.ScenePoint{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2})) {
			return
		}
		for _, id := range f.guideIDs[e] {
			segment := f.source.Segments[id]
			p := segment.Properties(f.presets)
			if player && (segment.Hidden || p.PublicPreview == nil || !*p.PublicPreview) {
				continue
			}
			blocks := move && p.BlocksMovement != nil && *p.BlocksMovement
			if !blocks && !(move && board.HasCrossingEvent(p.CrossingEffects, "move")) && !(action && (p.Actions != nil || p.ActorEffects != nil || p.TargetEffects != nil || board.HasCrossingEvent(p.CrossingEffects, "action"))) {
				continue
			}
			key := policyKey{obstacleName(f.presets, segment), p}
			hint := publicActionEdge{FloorID: floor, A: a, B: b, Reuse: seen[key]}
			if action {
				hint.Preset = segment.PresetID
			}
			if segment.Kind == "door" {
				hint.DoorID = id
			}
			if hint.Reuse == 0 {
				policy := publicActionPolicy{}
				if action {
					policy = actionHintPolicy(p.Actions, p.ActorEffects, p.TargetEffects, "")
					policy.addCrossing(p.CrossingEffects)
					policy.ActionSide, policy.EffectSide = board.Side(p.ActionSide), board.Side(p.EffectSide)
				}
				policy.spatialPreview = ss.spatialPreview(key.name, p.CrossingEffects, p.ActorEffects, p.TargetEffects, move, action, player)
				if move {
					policy.BlocksMovement = blocks
					policy.MovementSide, policy.MovementEffectSide = board.Side(p.MovementSide), board.Side(p.MovementEffectSide)
				}
				hint.Policy = &policy
				seen[key] = len(out) + 1
			}
			out = append(out, hint)
		}
	}
	if player {
		f.guides.within(geom.AABB{MinX: region.Left, MinY: region.Top, MaxX: region.Right, MaxY: region.Bottom}, visit)
	} else {
		for _, e := range f.guides.edges {
			visit(e)
		}
	}
	return out
}
