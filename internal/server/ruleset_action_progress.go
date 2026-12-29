package server

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"time"

	"planar/internal/rulesource"
)

const (
	maxPendingActions  = 32
	actionStepLifetime = 15 * time.Minute
	// Two sides, personal decisions and at most two replies per helper.
	maxProgressVersion = (4+maxCheckHelpers*2)*maxCompoundOps + maxActionCalls + 2
)

type actionStepRequest struct {
	DiceIDs       []string `json:"diceIds,omitempty"`
	RequestID     string   `json:"requestId,omitempty"`
	expired       bool
	answeredBy    string
	controller    string
	ExecutionID   string             `json:"executionId"`
	Version       uint64             `json:"version"`
	StepID        string             `json:"stepId"`
	ChoiceID      string             `json:"choiceId,omitempty"`
	Cancel        bool               `json:"cancel,omitempty"`
	Stop          bool               `json:"stop,omitempty"`
	SourceID      string             `json:"sourceId,omitempty"`
	ActorTokenID  string             `json:"actorTokenId,omitempty"`
	Target        *ActionInstanceRef `json:"target,omitempty"`
	TargetTokenID string             `json:"targetTokenId,omitempty"`
	Point         *ActionMapPoint    `json:"point,omitempty"`
}

type actionStepValue struct {
	Type exprType `json:"type"`
	Text string   `json:"text"`
}

type actionNamedRoll struct {
	Info  *acceptedActionDie `json:"info,omitempty"`
	Name  string             `json:"name"`
	Total string             `json:"total"`
	Math  string             `json:"math,omitempty"`
	Check *checkResult       `json:"check,omitempty"`
}

// This frame contains server-produced scalar results and references only.
// Each successful transition replaces the previous immutable version.
type actionProgress struct {
	Area           *areaRoster                `json:"area,omitempty"`
	Shares         []impactShare              `json:"shares,omitempty"`
	LossCommitted  bool                       `json:"lossCommitted,omitempty"`
	Reduction      *impactReduction           `json:"reduction,omitempty"`
	EffectParents  map[string]string          `json:"effectParents,omitempty"`
	Help           *helpPhase                 `json:"help,omitempty"`
	OffMap         bool                       `json:"offMap,omitempty"`
	Params         map[string]actionStepValue `json:"params,omitempty"`
	SourceObject   string                     `json:"sourceObject,omitempty"`
	ID             string                     `json:"id"`
	CampaignID     string                     `json:"campaignId"`
	SceneID        string                     `json:"sceneId"`
	OwnerID        string                     `json:"ownerId"`
	Request        ActionExecutionRequest     `json:"request"`
	SpatialEffects *spatialActionEffects      `json:"spatialEffects,omitempty"`
	Definition     uint64                     `json:"definitionRevision"`
	Version        uint64                     `json:"version"`
	Step           int                        `json:"step"`
	StepID         string                     `json:"stepId"`
	TurnID         string                     `json:"turnId,omitempty"`
	InCombat       bool                       `json:"inCombat,omitempty"`
	ManualRolls    bool                       `json:"manualRolls,omitempty"`
	Deadline       time.Time                  `json:"deadline"`
	ActionName     string                     `json:"actionName"`
	ModeName       string                     `json:"modeName,omitempty"`
	Status         string                     `json:"status"`
	Reason         string                     `json:"reason,omitempty"`
	Locals         map[string]actionStepValue `json:"locals,omitempty"`
	Results        map[string]actionStepValue `json:"results,omitempty"`
	Rolls          []actionNamedRoll          `json:"rolls,omitempty"`
	Outcomes       []ActionOutcome            `json:"outcomes,omitempty"`
	Payment        []ActionChange             `json:"payment,omitempty"`
	PaymentCommit  string                     `json:"paymentCommit,omitempty"`
	DelegatedShot  bool                       `json:"delegatedShot,omitempty"`
	Call           *actionCallState           `json:"call,omitempty"`
	Compound       *actionCompoundState       `json:"compound,omitempty"`
	Decision       *pendingActionChoice       `json:"decision,omitempty"`
	Check          *pendingCheck              `json:"check,omitempty"`
	RollParts      []ActionPreviewPart        `json:"rollParts,omitempty"`
}

type actionCallState struct {
	Boundary  *impactBoundary `json:"boundary,omitempty"`
	Loss      []lossResponse  `json:"loss,omitempty"`
	Count     int             `json:"count"`
	Done      int             `json:"done"`
	Sum       string          `json:"sum,omitempty"`
	Candidate string          `json:"candidate,omitempty"`
	Child     *actionProgress `json:"child,omitempty"`
}

type actionChildSummary struct {
	Name    string         `json:"name"`
	Note    string         `json:"note,omitempty"`
	Outcome *ActionOutcome `json:"outcome,omitempty"`
}

type actionCompoundState struct {
	Calls   int                  `json:"calls"`
	Ops     int                  `json:"ops"`
	Results int                  `json:"results"`
	History []actionChildSummary `json:"history,omitempty"`
}

type actionCallContext struct {
	deferApply         bool
	automaticOnly      bool
	audience           *actionAudience
	loss               *lossResponse
	preparation        *actionPreparation
	unpublished        *ActionExecutionResult
	args               []callExpression
	parent             *actionProgress
	params             map[string]actionStepValue
	eventTargetTokenID string
	reactionParams     *reactionParameters
	reaction           bool
	reservation        string
	forcedCheck        bool
	aura               *auraEvent
	limits             *actionCompoundState
	child              bool
	manual             bool
}

func (c *actionCallContext) recordResult() error {
	if c == nil {
		return nil
	}
	c.limits.Results++
	if c.limits.Results > maxCompoundResults {
		return fmt.Errorf("compound result limit exceeded")
	}
	return nil
}

func freezeActionStepValue(v exprValue) (actionStepValue, error) {
	value := actionStepValue{Type: v.typ}
	switch v.typ {
	case exprNumber:
		value.Text = v.num.RatString()
	case exprBool:
		value.Text = fmt.Sprint(v.flag)
	case exprText:
		value.Text = v.text
	default:
		return value, fmt.Errorf("invalid step result type")
	}
	if len(value.Text) > maxStepValueSize {
		return value, fmt.Errorf("step result is too large")
	}
	return value, nil
}

func (v actionStepValue) binding() (any, bool) {
	if len(v.Text) > maxStepValueSize {
		return nil, false
	}
	switch v.Type {
	case exprNumber:
		num, ok := new(big.Rat).SetString(v.Text)
		if !ok {
			return nil, false
		}
		_, err := checkedRat(num)
		return num, err == nil
	case exprBool:
		return v.Text == "true", v.Text == "true" || v.Text == "false"
	case exprText:
		return v.Text, true
	}
	return nil, false
}

func (w actionProgress) copyForTransition() *actionProgress {
	w.Locals = maps.Clone(w.Locals)
	w.Results = maps.Clone(w.Results)
	if w.Results == nil {
		w.Results = map[string]actionStepValue{}
	}
	w.Rolls = slices.Clone(w.Rolls)
	w.Outcomes = slices.Clone(w.Outcomes)
	if w.Help != nil {
		h := *w.Help
		h.Options = slices.Clone(h.Options)
		w.Help = &h
	}
	if w.Check != nil {
		check := *w.Check
		check.Sides = slices.Clone(check.Sides)
		check.Spend = slices.Clone(check.Spend)
		w.Check = &check
	}
	if w.Call != nil {
		call := *w.Call
		w.Call = &call
	}
	w.Shares = slices.Clip(w.Shares)
	w.Version++
	return &w
}

// Staged expressions see the same post-payment actor in automatic and manual
// mode. The draft stays part of the one atomic automatic commit.
func (r *actionExecution) bindPaidActor() error {
	if len(r.result.Payment) == 0 {
		return nil
	}
	return r.bindActorDraft(r.plan.replacements[r.refs["actor"].CharacterID])
}

func (r *actionExecution) bindActorDraft(draft CharacterInstance) error {
	preset := r.registry.Presets[draft.PresetID]
	// Do not write post-payment trace entries into a shared pre-payment projection.
	if r.callContext != nil && r.callContext.preparation != nil {
		r.statTraces = make(map[string]*statCalculationTrace)
		if r.result.Target != nil && *r.result.Target == r.refs["actor"] && len(r.spatialEffects.Actor) == 0 && len(r.spatialEffects.Target) == 0 {
			r.targetStatTraces = r.statTraces
		}
	}
	state, err := projectSpatialCharacterStats(draft, &preset, r.registry, r.spatialEffects.Actor, r.statTraces)
	if err != nil {
		return err
	}
	selfTarget := r.result.Target != nil && *r.result.Target == r.refs["actor"]
	for path, value := range state.StatValues {
		r.frame.Bindings[path] = value
		if selfTarget && len(r.spatialEffects.Actor) == 0 && len(r.spatialEffects.Target) == 0 {
			r.frame.Bindings["target."+path] = value
		}
	}
	if selfTarget && (len(r.spatialEffects.Actor) > 0 || len(r.spatialEffects.Target) > 0) {
		target, err := projectSpatialCharacterStats(draft, &preset, r.registry, r.spatialEffects.Target, r.targetStatTraces)
		if err != nil {
			return err
		}
		for path, value := range target.StatValues {
			r.frame.Bindings["target."+path] = value
		}
	}
	r.actorState = state
	return nil
}

// Manual rolls get a new frame on resume. Consecutive automatic rolls share
// one frame, so refresh the affected projections before the next roll's locals.
func (r *actionExecution) refreshRollEffects(action compiledAction) error {
	if draft, ok := r.plan.replacements[r.result.Actor.CharacterID]; ok {
		if err := r.bindActorDraft(draft); err != nil {
			return err
		}
	}
	if target := r.result.Target; target != nil && *target != r.result.Actor && target.ItemID == "" {
		if draft, ok := r.plan.replacements[target.CharacterID]; ok {
			preset := r.registry.Presets[draft.PresetID]
			r.targetStatTraces = make(map[string]*statCalculationTrace)
			state, err := projectSpatialCharacterStats(draft, &preset, r.registry, r.spatialEffects.Target, r.targetStatTraces)
			if err != nil {
				return err
			}
			for path, value := range state.StatValues {
				r.frame.Bindings["target."+path] = value
			}
		}
	}
	r.bindAddressedEffects(action)
	r.effectsRemoved = false
	return nil
}

func (r *actionExecution) runSteps(action compiledAction, req ActionExecutionRequest, owner string, previous *actionProgress, input *actionStepRequest) (string, error) {
	progress := previous
	if previous == nil {
		var roster *areaRoster
		if action.areaCall != nil {
			var err error
			roster, err = r.selectArea(action.areaCall, req)
			if err != nil {
				return "area", err
			}
		}
		if err := r.bindPaidActor(); err != nil {
			return "steps", err
		}
		progress = &actionProgress{
			Area: roster,
			ID:   id(), CampaignID: r.session.ID, SceneID: r.plan.SceneID, OwnerID: owner, Request: req,
			Definition: r.session.RegistryRevision, Version: 1, Deadline: r.session.gameNow(r.plan.SceneID, time.Now()).Add(actionStepLifetime),
			ActionName: r.result.actionName, OffMap: r.offMap, SourceObject: r.result.sourceObject, ModeName: r.result.ModeName, Payment: r.result.Payment,
			SpatialEffects: &r.spatialEffects,
			InCombat:       r.plan.SceneID != "" && r.session.CombatSceneID == r.plan.SceneID,
			ManualRolls:    r.session.CombatSettings.ActionRollMode == "manual", Results: map[string]actionStepValue{},
		}
		if r.callContext != nil {
			progress.ManualRolls = r.callContext.manual
			progress.Params = r.callContext.params
		}
		if progress.InCombat {
			progress.TurnID = r.session.Scenes[r.plan.SceneID].Initiative.TurnID
		}
	} else {
		progress = previous.copyForTransition()
		r.result.ModeID, r.result.ModeName = previous.Request.ModeID, previous.ModeName
		if err := bindFrameValues(r.frame.Bindings, "local", progress.Locals); err != nil {
			return "steps", err
		}
		if err := bindFrameValues(r.frame.Bindings, "result", progress.Results); err != nil {
			return "steps", err
		}
	}
	r.result.progress = progress
	if previous == nil && len(action.effectParents) != 0 {
		progress.EffectParents = r.captureEffectParents(action.effectParents)
	} else if progress.effectParentEnded(r.session) {
		return progress.StepID, errEffectParentEnded
	}
	// Use the saved initiative turn, including when a roll resumes after a pause.
	r.frame.Bindings["combat.turn"] = progress.TurnID
	for progress.Step >= 0 && progress.Step < len(action.steps) {
		step := action.steps[progress.Step]
		// Waiting and resuming are two transitions of a single operation.
		entering := previous == nil || progress.Step != previous.Step
		if r.callContext != nil && entering {
			r.callContext.limits.Ops += 1 + len(step.locals)
			if r.callContext.limits.Ops > maxCompoundOps {
				return step.id, fmt.Errorf("compound operation limit exceeded")
			}
		}
		progress.StepID = step.id
		if r.effectsRemoved && step.kind == "roll" {
			if err := r.refreshRollEffects(action); err != nil {
				return step.id, err
			}
		}
		// Refresh live conditions before accepting the roll. Freeze their
		// values for follow-up decisions and consequences.
		refresh := (step.liveTargetNeighbor || len(step.liveEffectReads) != 0) && !entering && input != nil &&
			(progress.Check == nil || !slices.ContainsFunc(progress.Check.Sides, func(side checkSide) bool { return side.Die.rolled() }))
		if (entering || refresh) && len(step.locals) != 0 {
			if err := r.freezeStepLocals(progress, step, refresh); err != nil {
				return step.id, err
			}
		}
		next := step.next
		// Bounds apply to each declared operation in either roll mode.
		r.frame.steps, r.frame.dice = 0, 0
		switch step.kind {
		case "target":
			// The initial target was verified by the shared execution entry point.
			if step.impact != nil && step.impact.shares() && r.callContext != nil && r.callContext.parent != nil {
				if err := r.prepareShare(progress, step.impact); err != nil {
					return step.id, err
				}
			}
		case "branch":
			var err error
			next, err = r.selectNamedOutcome(progress, step)
			if err != nil {
				return step.id, err
			}
		case "roll", "calculate":
			if step.check != nil {
				if entering && progress.ManualRolls && progress.InCombat && r.session.Ruleset.hasCheckReactions() {
					r.collectHelpers(progress, step)
				}
				if step.check.ownerRoll && progress.Check == nil {
					if progress.ManualRolls && input == nil {
						progress.RollParts = r.rollPreview(step.program, "actor")
						progress.Status = "waiting"
						return "", nil
					}
					progress.RollParts = nil
				}
				done, err := r.runCheck(progress, step, input)
				if err != nil {
					return step.id, err
				}
				if !done {
					progress.Status = "waiting"
					return "", nil
				}
				input = nil
				break
			}
			var roll *ActionExecutionRoll
			capture := actionFaceCapture{info: step.rollInfo}
			if step.kind == "roll" {
				if progress.Check != nil {
					if !progress.pendingReduction(step) {
						return step.id, errActionProgressGone
					}
					r.resolveReduction(progress, input)
					input = nil
					break
				}
				if progress.ManualRolls && input == nil {
					if entering && step.reducible && progress.InCombat {
						if options := r.recipientOptions(progress, step, nil, false); len(options) > 0 {
							progress.Help = &helpPhase{Options: options}
						}
					}
					progress.RollParts = r.rollPreview(step.program, "actor")
					progress.Status = "waiting"
					return "", nil
				}
				progress.RollParts = nil
				input = nil
				roll = &ActionExecutionRoll{}
				r.frame.diceTrace = &roll.Dice
				if step.rollInfo != nil {
					r.frame.faceCapture = &capture
				}
			}
			value, err := r.frame.Evaluate(step.program)
			r.frame.diceTrace, r.frame.faceCapture = nil, nil
			if err != nil {
				return step.id, err
			}
			frozen, err := freezeActionStepValue(value)
			if err != nil {
				return step.id, err
			}
			if err := r.callContext.recordResult(); err != nil {
				return step.id, err
			}
			progress.Results[step.id] = frozen
			r.frame.Bindings[rulesource.Path([]string{"result", step.id})] = value.scalar()
			if roll != nil {
				roll.Total = value.num.Num().Int64()
				roll.Base = roll.Total
				r.result.Roll = roll
				roll.Info, err = capture.result(roll.Dice, roll.Total, "actor", r.session.Members[owner].Name)
				if err != nil {
					return step.id, err
				}
				named := actionNamedRoll{Name: step.name, Total: frozen.Text, Info: roll.Info}
				if roll.Info != nil && roll.Info.Natural != 0 {
					named.Math = fmt.Sprintf("%d %+d", roll.Info.Natural, roll.Info.Modifier)
				} else if len(roll.Dice) == 1 && len(roll.Dice[0].Results) == 1 && value.num.IsInt() && additiveDie(step.program.root, 1) == 1 {
					n := roll.Dice[0].Results[0]
					named.Math = fmt.Sprintf("%d %+d", n, roll.Total-int64(n))
				}
				progress.Rolls = append(progress.Rolls, named)
				r.spendRollEffects(step.rollInfo, "actor", nil)
				if step.reducible && progress.InCombat && value.num.IsInt() && r.offerReduction(progress, step, roll.Total) {
					progress.Status = "waiting"
					return "", nil
				}
			}
		case "choice":
			edge, waiting, err := r.resolveChoice(progress, step, input)
			if err != nil {
				return step.id, err
			}
			if waiting {
				progress.Status = "waiting"
				return "", nil
			}
			if err := r.callContext.recordResult(); err != nil {
				return step.id, err
			}
			next, progress.Reason = edge.next, edge.name
			progress.Results[step.id] = actionStepValue{Type: exprText, Text: edge.id}
			r.frame.Bindings[rulesource.Path([]string{"result", step.id})] = edge.id
			input = nil
		case "call":
			// A check reply has no continuation for a call. Its only allowed
			// child is the same pure calculation, inside the paid draft.
			if r.callContext != nil && r.callContext.automaticOnly {
				if err := r.calculateImpact(progress, step); err != nil {
					return step.id, err
				}
				break
			}
			if progress.Call == nil && step.call.area != nil {
				if progress.Area == nil {
					return step.id, errActionProgressGone
				}
				progress.Call = &actionCallState{Count: progress.Area.Count, Sum: "0"}
			}
			if progress.Call == nil {
				count, err := r.frame.Evaluate(step.program)
				if err != nil {
					return step.id, err
				}
				if count.typ != exprNumber || !count.num.IsInt() || !count.num.Num().IsInt64() ||
					count.num.Sign() < 0 || count.num.Num().Int64() > maxActionCallRepeat {
					return step.id, fmt.Errorf("call count requires an integer from 0 to %d", maxActionCallRepeat)
				}
				progress.Call = &actionCallState{Count: int(count.num.Num().Int64()), Sum: "0"}
			}
			if progress.Call.Done < progress.Call.Count {
				progress.Status = "calling"
				return "", nil
			}
			if step.call.commit == "sum" {
				if err := r.callContext.recordResult(); err != nil {
					return step.id, err
				}
				value := actionStepValue{Type: exprNumber, Text: progress.Call.Sum}
				binding, ok := value.binding()
				if !ok {
					return step.id, fmt.Errorf("invalid summed result")
				}
				progress.Results[step.id] = value
				r.frame.Bindings[rulesource.Path([]string{"result", step.id})] = binding
			}
			progress.Call = nil
		case "apply":
			if r.callContext != nil && r.callContext.deferApply {
				progress.Status = "ready"
				return "", nil
			}
			var suffix *actionExecution
			if len(action.impacts) != 0 && action.impacts[0].rule.transition != "" {
				var err error
				suffix, err = r.transitionImpact(progress, action, input)
				if err != nil || progress.Call != nil {
					return step.id, err
				}
			}
			if progress.Reduction != nil {
				if err := r.payReduction(progress); err != nil {
					return step.id, err
				}
			}
			if op, err := r.consequences(actionStepPrefix(progress.Step), step.consequences); err != nil {
				return op, err
			}
			if suffix != nil {
				r.appendTransitionMessage(suffix, step.consequences.message != nil)
			}
			if len(progress.Shares) > 0 {
				if err := r.writeShares(progress, action); err != nil {
					return step.id, err
				}
			}
		case "finish":
			if len(step.outputs) > 0 {
				values, err := evaluateCallFields(step.outputs, r.frame.Bindings, nil)
				if err != nil {
					return step.id, err
				}
				for range values {
					if err := r.callContext.recordResult(); err != nil {
						return step.id, err
					}
				}
				r.result.outputs = values
			}
			if step.program != nil {
				value, err := r.frame.Evaluate(step.program)
				if err != nil {
					return step.id, err
				}
				output, err := freezeActionStepValue(value)
				if err != nil {
					return step.id, err
				}
				if err := r.callContext.recordResult(); err != nil {
					return step.id, err
				}
				r.result.output = &output
			}
			progress.complete(step)
			return "", nil
		}
		progress.Step = next
	}
	return "steps", fmt.Errorf("invalid execution step")
}

func (progress *actionProgress) complete(step actionStep) {
	progress.Status = "completed"
	if step.name != "" && progress.Reason == "" {
		progress.Reason = step.name
	}
}
