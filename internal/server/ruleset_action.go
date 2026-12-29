package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
)

type ActionExecutionRequest struct {
	cycleRoll     bool // resolved from an addressed turn prompt, never from wire input
	at            time.Time
	CharacterID   string             `json:"characterId"`
	ActionID      string             `json:"actionId"`
	SourceID      string             `json:"sourceId,omitempty"`
	Target        *ActionInstanceRef `json:"target,omitempty"`
	ActorTokenID  string             `json:"actorTokenId,omitempty"`
	TargetTokenID string             `json:"targetTokenId,omitempty"`
	Point         *ActionMapPoint    `json:"point,omitempty"`
	AreaID        string             `json:"areaId,omitempty"`
	AreaRevision  uint64             `json:"areaRevision,omitempty"`
	TurnID        string             `json:"turnId,omitempty"`
	TurnVersion   uint64             `json:"turnVersion,omitempty"`
	ModeID        string             `json:"modeId,omitempty"`
}

// A selected scene object uses ElementID. CharacterID and ItemID identify
// character and inventory source instances; they are exclusive of ElementID.
type ActionInstanceRef struct {
	CharacterID string `json:"characterId"`
	ItemID      string `json:"itemId,omitempty"`
	ElementID   string `json:"elementId,omitempty"`
	DoorID      string `json:"doorId,omitempty"`
	FloorID     string `json:"floorId,omitempty"`
}

type ActionExecutionResult struct {
	// Provenance of the messages actually emitted, in the same order. The
	// server uses their compiled references to project interpolated values.
	diagnosticStage  string
	actionName       string
	sourceObject     string
	messageTemplates []*actionMessage
	progress         *actionProgress
	output           *actionStepValue
	outputs          map[string]actionStepValue
	projectileAim    *ActionMapPoint
	ActionID         string                 `json:"actionId"`
	ModeID           string                 `json:"modeId,omitempty"`
	ModeName         string                 `json:"modeName,omitempty"`
	Payment          []ActionChange         `json:"-"`
	Actor            ActionInstanceRef      `json:"actor"`
	Source           *ActionInstanceRef     `json:"source,omitempty"`
	Target           *ActionInstanceRef     `json:"target,omitempty"`
	Roll             *ActionExecutionRoll   `json:"roll,omitempty"`
	Variables        map[string]any         `json:"variables,omitempty"`
	Messages         []string               `json:"messages,omitempty"`
	Outcomes         []ActionOutcome        `json:"outcomes,omitempty"`
	Plan             *ActionChangePlan      `json:"plan,omitempty"`
	Skipped          []ActionExecutionIssue `json:"skipped,omitempty"`
	Trace            *ActionTrace           `json:"-"`
	Errors           []ActionExecutionIssue `json:"errors,omitempty"`
}

type ActionExecutionRoll struct {
	Info      *acceptedActionDie `json:"info,omitempty"`
	Base      int64              `json:"base"`
	Total     int64              `json:"total"`
	Dice      []dice.DiceGroup   `json:"dice,omitempty"`
	CheckStep string             `json:"checkStep,omitempty"`
}

type ActionExecutionIssue struct {
	Operation string `json:"operation"`
	Message   string `json:"message"`
}

type actionExecution struct {
	paidMovement          bool
	request               ActionExecutionRequest
	neighbor              *actionNeighbor
	targetSources         []ActionSource
	helpReservation       string
	offMap                bool
	objectInteraction     *ObjectInteraction
	landing               *SceneElement
	callContext           *actionCallContext
	combatParticipant     bool
	combatOwnTurn         bool
	session               *Session
	actorState            EffectiveCharacter
	ordinaryActorState    *EffectiveCharacter
	spatial               actionSpatialContext
	spatialEffects        spatialActionEffects
	spatialPrevious       *actionProgress
	initialCharacter      *CharacterInstance // state immediately before an autonomous write
	registry              EffectiveRegistry
	frame                 *ExpressionFrame
	refs                  map[string]ActionInstanceRef
	missingOptionalTarget bool
	effectsRemoved        bool
	plan                  ActionChangePlan
	result                ActionExecutionResult
	statTraces            map[string]*statCalculationTrace
	targetStatTraces      map[string]*statCalculationTrace
}

// ExecuteRulesetAction reads a consistent server snapshot. Callers holding a
// live session must hold its server lock. The plan includes the input revisions
// so the commit path can reject stale execution results.
func ExecuteRulesetAction(session *Session, sceneID string, member *Member, req ActionExecutionRequest, rng dice.DiceRNG) (ActionExecutionResult, error) {
	return executeActionTransition(session, sceneID, member, req, rng, nil, nil)
}

func executeActionTransition(session *Session, sceneID string, member *Member, req ActionExecutionRequest, rng dice.DiceRNG, progress *actionProgress, input *actionStepRequest) (ActionExecutionResult, error) {
	return executeActionFrame(session, sceneID, member, req, rng, progress, input, nil)
}

func executeActionFrame(session *Session, sceneID string, member *Member, req ActionExecutionRequest, rng dice.DiceRNG, progress *actionProgress, input *actionStepRequest, call *actionCallContext) (ActionExecutionResult, error) {
	run := actionExecution{callContext: call, spatialPrevious: progress, result: ActionExecutionResult{ActionID: req.ActionID, Actor: ActionInstanceRef{CharacterID: req.CharacterID}}}
	if err := run.prepare(session, sceneID, member, req, rng); err != nil {
		return run.failure("context", err)
	}
	if call != nil && call.unpublished != nil {
		prior := call.unpublished
		run.result.Roll, run.result.Trace, run.result.Outcomes = prior.Roll, prior.Trace, prior.Outcomes
		run.result.Messages, run.result.messageTemplates = prior.Messages, prior.messageTemplates
	}
	action := call.executionPlan(session, req.ActionID)
	if action.reaction != nil && action.reaction.Only && (call == nil || !call.reaction) {
		return run.failure("context", errReactionOnly)
	}
	if len(action.steps) != 0 && action.steps[0].kind == "target" &&
		(run.missingOptionalTarget || action.selector == "select(point)" && req.Point == nil) {
		return run.failure("target", errActionTargetNeeded)
	}
	if err := run.checkSpatial(action, req); err != nil {
		return run.failure("spatial", err)
	}
	if len(action.params) > 0 {
		if progress != nil {
			call.params = progress.Params
		} else {
			if call.params == nil {
				values, err := evaluateCallFields(call.args, run.frame.Bindings, call.parent)
				if err != nil {
					return run.failure("args", err)
				}
				call.params = values
			}
			for range call.params {
				if err := call.recordResult(); err != nil {
					return run.failure("args", err)
				}
			}
		}
		if !validCallParams(action.params, call.params) {
			return run.failure("args", fmt.Errorf("invalid action parameters"))
		}
		if err := bindFrameValues(run.frame.Bindings, "param", call.params); err != nil {
			return run.failure("args", err)
		}
	}
	if err := run.checkTargetAdmission(action); err != nil {
		return run.failure("target", err)
	}
	if action.dropsItem {
		dest, err := run.throwDestination(req)
		if err != nil {
			return run.failure("target", err)
		}
		run.landing = &dest
	}
	if action.objectAnchor && (progress == nil || progress.Call == nil || progress.Call.Done < progress.Call.Count) && len(session.effectLinks[anchorKey(sceneID, req.Target.ElementID)]) != 0 {
		return run.failure("target", errActionTargetRejected)
	}
	if (action.movementLink || action.linkRelease) && (call == nil || call.aura == nil) {
		if err := run.checkActionLinks(session.Scenes[sceneID], action, req); err != nil {
			return run.failure("target", err)
		}
		if err := run.checkDirectCapacity(session.Scenes[sceneID], action, req.ActorTokenID); err != nil {
			return run.failure("target", err)
		}
	}
	if action.movement != nil {
		if call != nil {
			return run.failure("movement", errRuleMovement)
		}
		move, err := run.planActionMovement(sceneID, member, req, action)
		if err != nil {
			return run.failure("movement", err)
		}
		run.plan.movement = move
	}
	var poolLayout *acceptedPool
	if action.pool != nil {
		layout, _, err := action.pool.layout(run.frame.Bindings)
		if err != nil {
			return run.failure("pool", err)
		}
		poolLayout = layout
	}
	if progress == nil {
		if err := run.chargeActionCosts(action, req.ModeID); err != nil {
			return run.failure("cost", err)
		}
	} else if err := run.checkActionCombat(); err != nil {
		return run.failure("context", err)
	}
	if len(action.steps) != 0 {
		if op, err := run.runSteps(action, req, member.ID, progress, input); err != nil {
			return run.failure(op, err)
		}
		return run.finish()
	}
	if program := run.frame.Locals["roll"]; program != nil && !run.skip("roll", program.UsesOptionalTarget) {
		roll := &ActionExecutionRoll{}
		modify := run.frame.modifyRoll
		run.frame.modifyRoll = func(base exprValue) (exprValue, error) {
			roll.Base = base.num.Num().Int64()
			if run.result.Trace != nil {
				run.result.Trace.RollBase = traceScalar(roll.Base)
			}
			if modify != nil {
				return modify(base)
			}
			return base, nil
		}
		if action.pool != nil {
			info, err := action.pool.accept(run.frame, poolLayout, "actor", member.Name, action.rollInfo)
			if err != nil {
				return run.failure("pool", err)
			}
			roll.Info = info
			action.pool.count(info, run.frame.Bindings, true)
		}
		run.frame.diceTrace = &roll.Dice
		capture := actionFaceCapture{info: action.rollInfo}
		if action.rollInfo != nil {
			run.frame.faceCapture = &capture
		}
		value, err := run.frame.Evaluate(program)
		run.frame.diceTrace, run.frame.faceCapture = nil, nil
		if err != nil {
			return run.failure("roll", err)
		}
		roll.Total = value.num.Num().Int64()
		if action.pool != nil {
			err = action.pool.outcomes(roll.Info, roll.Total, false, nil)
		} else {
			roll.Info, err = capture.result(roll.Dice, roll.Total, "actor", session.Members[member.ID].Name)
		}
		if err != nil {
			return run.failure("roll", err)
		}
		if run.result.Trace != nil {
			run.result.Trace.RollTotal = traceScalar(roll.Total)
		}
		run.result.Roll = roll
		run.spendRollEffects(action.rollInfo, "actor", nil)
	}
	var selected *actionOutcomeCase
	// Resolve before any writes, preserving the existing snapshot semantics.
	for i := range action.outcomes {
		b := &action.outcomes[i]
		prefix := atomicOutcomePath(i)
		match, skipped, err := run.matchesOutcome(atomicOutcomeStep, b, prefix)
		if err != nil {
			return run.failure(prefix+"when", err)
		}
		if skipped {
			break
		}
		if match {
			selected = b
			break
		}
	}
	if op, err := run.consequences("", action.direct); err != nil {
		return run.failure(op, err)
	}
	if selected != nil {
		outcome := selected.outcome
		run.result.Outcomes = append(run.result.Outcomes, outcome)
		run.appendTraceStep(ActionTraceStep{Kind: "branch", Name: atomicOutcomeStep, Result: outcome.ID})
		// Messages remain in the common consequence stream (including target access checks).
		for i := range action.outcomes {
			if &action.outcomes[i] == selected {
				if op, err := run.consequences(atomicOutcomePath(i), selected.consequences); err != nil {
					return run.failure(op, err)
				}
				break
			}
		}
	}
	return run.finish()
}

func (run *actionExecution) finish() (ActionExecutionResult, error) {
	// Only a completed action crosses the trajectory; waiting previews and
	// intermediate workflow steps must not grant an effect twice.
	if (run.result.progress == nil || run.result.progress.Status == "completed") && slices.ContainsFunc(run.spatialEffects.Crossing, func(h crossingHit) bool { return h.Rule.Duration != nil }) {
		c := run.draft(run.result.Actor.CharacterID)
		next, err := applyCrossingGrants(run.session, run.registry, c, run.spatialEffects.Crossing, run)
		if err != nil {
			return run.failure("spatial", err)
		}
		run.plan.replacements[next.ID] = next
	}

	if err := run.validatePlan(); err != nil {
		return run.failure("plan", err)
	}
	if len(run.plan.replacements) > 0 || len(run.plan.areas) > 0 || len(run.plan.areaBursts) > 0 || len(run.plan.doors) > 0 || run.plan.movement != nil || run.plan.object != nil || run.plan.placement != nil {
		run.result.Plan = &run.plan
	}
	run.collectVariables()
	if run.result.Trace != nil {
		run.result.Trace.SkippedOperations = run.result.Skipped
	}
	return run.result, nil
}

func (r *actionExecution) failure(op string, err error) (ActionExecutionResult, error) {
	r.collectVariables()
	r.result.Errors = append(r.result.Errors, ActionExecutionIssue{op, err.Error()})
	return r.result, fmt.Errorf("%s: %w", op, err)
}

func (r *actionExecution) collectVariables() {
	if r.frame == nil {
		return
	}
	for _, name := range defs.SortedIDs(r.frame.Locals) {
		if name == "roll" {
			continue
		}
		program := r.frame.Locals[name]
		if r.skip(name, program.UsesOptionalTarget) {
			continue
		}
		if cached, ok := r.frame.cache[program]; ok && cached.err == nil {
			if r.result.Variables == nil {
				r.result.Variables = map[string]any{}
			}
			r.result.Variables[name] = cached.value.scalar()
		}
	}
}

func (r *actionExecution) skip(op string, dependsOnTarget bool) bool {
	if !dependsOnTarget || !r.missingOptionalTarget {
		return false
	}
	r.result.Skipped = append(r.result.Skipped, ActionExecutionIssue{op, "optional target is missing"})
	r.appendTraceStep(ActionTraceStep{Kind: "skip", Name: op, Result: "optional target is missing"})
	return true
}

func (r *actionExecution) consequences(prefix string, block actionConsequences) (string, error) {
	transition := r.callContext != nil && r.callContext.deferApply
	for i, apply := range block.apply {
		op := prefix + "apply"
		if len(block.apply) > 1 {
			op = fmt.Sprintf("%s.%d", op, i)
		}
		if r.skip(op, apply.needsTarget()) {
			continue
		}
		if apply.when != nil {
			enabled, err := r.frame.Evaluate(apply.when)
			if err != nil {
				return op + ".when", err
			}
			if !enabled.flag {
				continue
			}
		}
		if err := r.apply(apply); err != nil {
			return op, err
		}
		if transition && !r.session.Ruleset.areaPlayerWriteAllowed(apply) {
			if r.plan.transitionWrites == nil {
				r.plan.transitionWrites = map[int]bool{}
			}
			r.plan.transitionWrites[len(r.plan.Changes)-1] = true
		}
	}
	if block.removeEffect != "" {
		if r.missingOptionalTarget {
			return prefix + "remove_effect", fmt.Errorf("remove_effect requires a selected character")
		}
		if block.removeAny {
			r.clearTimedEffects(r.result.Actor.CharacterID, func(e TimedEffect) bool {
				return e.EffectID == block.removeEffect && e.AreaID == "" && !e.Permanent
			})
		} else if block.removeLink && r.callContext != nil && r.callContext.aura != nil {
			ev := r.callContext.aura
			r.clearTimedEffects(ev.Target.CharacterInstanceID, func(e TimedEffect) bool {
				return e.EffectID == block.removeEffect && e.MovementLink != nil && e.MovementLink.AreaID == ev.AreaID
			})
		} else if block.removeLink {
			e, err := r.followRelease(r.session.Scenes[r.plan.SceneID], r.request, block.removeEffect)
			if err != nil {
				return prefix + "remove_effect", err
			}
			r.clearTimedEffects(e.Recipient, func(old TimedEffect) bool { return old.ID == e.ID })
		} else if r.callContext != nil && r.callContext.loss != nil {
			loss := r.callContext.loss
			r.clearTimedEffects(loss.Target.Character, func(e TimedEffect) bool {
				return e.ID == loss.Effect && e.EffectID == block.removeEffect && e.Source == *r.result.Target
			})
		} else {
			r.removeAddressedEffect(block.removeEffect)
		}
	}
	if block.grant != nil {
		if r.missingOptionalTarget {
			return prefix + "grant", fmt.Errorf("grant requires a selected character")
		}
		if err := r.grantEffect(block.grant, prefix); err != nil {
			return prefix + "grant", err
		}
	}
	if block.area != nil {
		if err := r.createArea(block.area, prefix, block.grant); err != nil {
			return prefix + "area", err
		}
	}
	if block.door != "" {
		if err := r.stageDoor(block.door == "open"); err != nil {
			return prefix + "door", err
		}
	}
	if block.consume {
		if err := r.consumeSource(prefix, block.drop); err != nil {
			return prefix + "consume", err
		}
	}
	if message := block.message; message != nil && !r.skip(prefix+"message", message.usesTarget) {
		text, err := message.render(r.frame, defs.MaxDefinitionDocumentBytes)
		if err != nil {
			return prefix + "message", err
		}
		r.result.Messages = append(r.result.Messages, text)
		r.appendTraceStep(ActionTraceStep{Kind: "message", Name: prefix + "message", Result: traceScalar(text)})
		r.result.messageTemplates = append(r.result.messageTemplates, message)
	}
	return "", nil
}

// Only compoundExecution owns this snapshot. No frame, target address,
// authorization decision or roll is retained across calls or commands.
type actionPreparation struct {
	registry      EffectiveRegistry
	actor, target preparedCharacter
}

type preparedCharacter struct {
	state  EffectiveCharacter
	traces map[string]*statCalculationTrace
}

// Path effects belong to a particular token pair. Never store their projections.
func (saved *preparedCharacter) project(instance CharacterInstance, registry EffectiveRegistry, grants []EffectGrant, trace bool) (EffectiveCharacter, map[string]*statCalculationTrace, error) {
	if saved != nil && len(grants) == 0 && saved.state.ID == instance.ID && instance.ID != "" {
		return saved.state, saved.traces, nil
	}
	var traces map[string]*statCalculationTrace
	if trace {
		traces = make(map[string]*statCalculationTrace)
	}
	preset := registry.Presets[instance.PresetID]
	state, err := projectSpatialCharacterStats(instance, &preset, registry, grants, traces)
	if err == nil && saved != nil && len(grants) == 0 {
		*saved = preparedCharacter{state, traces}
	}
	return state, traces, err
}

func (r *actionExecution) prepare(session *Session, sceneID string, member *Member, req ActionExecutionRequest, rng dice.DiceRNG) error {
	r.result.diagnosticStage = "authentication"
	if session == nil || member == nil {
		return fmt.Errorf("authenticated campaign member is required")
	}
	member = session.Members[member.ID]
	scene := session.Scenes[sceneID]
	if member == nil || !sceneVisible(scene, member) {
		return fmt.Errorf("scene is unavailable")
	}
	r.result.diagnosticStage = "actor_validation"
	actor, exists := session.CharacterInstances[req.CharacterID]
	if !exists {
		return fmt.Errorf("actor is unavailable in scene")
	}
	r.result.diagnosticStage = "action_lookup"
	plan, ok := session.Ruleset.actionPlans[req.ActionID]
	if !ok {
		if action := session.Ruleset.Registry.Actions[req.ActionID]; action.V04 != nil {
			if rulesetExecutable(action.V04.Values()) {
				return fmt.Errorf("action %q has no compiled plan", req.ActionID)
			}
			return fmt.Errorf("action group %q cannot be executed", req.ActionID)
		}
		return fmt.Errorf("unknown v0.4 action %q", req.ActionID)
	}
	if plan.turnAt != "" && !r.paidMovement && !session.validTurnOption(scene, req, plan.turnAt) || plan.turnPrompt == "initiative" && !req.cycleRoll {
		return errTurnActionUnavailable
	}
	plan = r.callContext.executionPlan(session, req.ActionID)
	r.offMap = actionOffMap(session, scene, plan, req)
	if r.offMap && !controlsUnplacedActionCharacter(session, member, req.CharacterID) ||
		!r.offMap && !characterHasControllableToken(session, scene, member, req.CharacterID) {
		return fmt.Errorf("actor is unavailable in scene")
	}
	if plan.callOnly && (r.callContext == nil || !r.callContext.child) {
		return fmt.Errorf("action %q is only available as a subaction", req.ActionID)
	}
	if !r.offMap && (plan.spatialIn(scene) || req.ActorTokenID != "") {
		t, ok := scene.Tokens[req.ActorTokenID]
		if !ok || t.CharacterInstanceID != req.CharacterID || !memberCanControlToken(member, t) {
			return fmt.Errorf("actor token is unavailable")
		}
	}
	if plan.selector == "self" && req.ActorTokenID != "" {
		r.spatial.scene = scene
		r.spatial.actor = scene.Tokens[req.ActorTokenID]
	}
	if req.TargetTokenID != "" {
		t, ok := scene.Tokens[req.TargetTokenID]
		if !ok || req.Target == nil || t.CharacterInstanceID != req.Target.CharacterID || t.Hidden && !memberIsGM(member) && !r.areaTarget(req.Target) {
			return fmt.Errorf("target token is unavailable")
		}
	}
	r.result.diagnosticStage = "registry"
	var shared *actionPreparation
	if r.callContext != nil {
		shared = r.callContext.preparation
	}
	var registry EffectiveRegistry
	if shared != nil && shared.registry.Actions != nil {
		registry = shared.registry
	} else {
		var err error
		registry, err = rollRegistry(session)
		if err != nil {
			return err
		}
		if shared != nil {
			shared.registry = registry
		}
	}
	r.result.diagnosticStage = "spatial"
	if err := r.resolveSpatial(session, scene, member, plan, req); err != nil {
		return err
	}
	if plan.spatialPolicy.category == "projectile" && r.spatial.hasPoint {
		aim := r.spatial.point
		r.result.projectileAim = &aim
	}
	r.result.diagnosticStage = "actor_stats"
	var saved *preparedCharacter
	if shared != nil {
		saved = &shared.actor
	}
	state, traces, err := saved.project(actor, registry, r.spatialEffects.Actor, true)
	r.statTraces = traces
	if err != nil {
		return err
	}
	if len(r.spatialEffects.Actor) > 0 {
		preset := registry.Presets[actor.PresetID]
		baseline, err := projectCharacterStats(actor, &preset, registry, nil, nil, false)
		if err != nil {
			return err
		}
		r.ordinaryActorState = &baseline
	}
	r.result.diagnosticStage = "source_binding"
	bindings, source, err := bindCharacterActionSource(actor, state, registry, ActionSource{ActionID: req.ActionID, SourceID: req.SourceID}, plan.callOnly)
	if err != nil {
		return err
	}
	r.result.ActionID = req.ActionID
	if session.CombatSceneID == scene.ID {
		for _, e := range scene.Initiative.Entries {
			t := scene.Tokens[e.TokenID]
			if t.ID != "" && t.CharacterInstanceID == actor.ID && memberCanControlToken(member, t) && (req.ActorTokenID == "" || req.ActorTokenID == t.ID) {
				r.combatParticipant = true
				if t.ID == activeInitiativeToken(scene) {
					r.combatOwnTurn = true
					break
				}
			}
		}
	}
	r.session, r.registry = session, registry
	if plan.targetNeighbor != nil {
		r.neighbor = plan.targetNeighbor
	}
	if plan.targetNeighbor != nil || plan.movementLink || plan.linkRelease {
		r.request = req
	}
	r.actorState = state
	r.refs = map[string]ActionInstanceRef{"actor": {CharacterID: actor.ID}}
	r.result.Actor = r.refs["actor"]
	r.result.actionName = registry.Actions[req.ActionID].Name
	if source != nil {
		r.result.sourceObject = source.ObjectID
		if registry.mechanics != nil {
			if name := registry.mechanics.objects[source.ObjectID].actionUI[req.ActionID].Name; name != "" {
				r.result.actionName = name
			}
		}
		ref := ActionInstanceRef{CharacterID: actor.ID, ItemID: source.ID}
		r.refs["source"] = ref
		r.result.Source = &ref
	}
	r.result.diagnosticStage = "target_binding"
	if err := r.bindTarget(scene, member, plan.selector, req.Target, bindings, state, nil); err != nil {
		return err
	}
	r.result.diagnosticStage = "frame_setup"
	var reactionParams *reactionParameters
	if r.callContext != nil {
		reactionParams = r.callContext.reactionParams
	}
	bindReactionParameters(bindings, plan.reaction, reactionParams)
	r.frame = session.Ruleset.actionFrameWithEffects(req.ActionID, bindings, rng, state.activeEffects)
	r.bindAddressedEffects(plan)
	r.frame.effectOverrides = itemEffectOverrides(effectiveCharacterConfig(actor, registry))
	r.result.Trace = &ActionTrace{}
	if def := registry.Actions[req.ActionID]; def.V04 != nil {
		r.result.Trace.RollFormula, _ = def.V04.Values()["roll"].(string)
	}
	r.frame.observeRead = r.appendTraceRead
	r.frame.observeStep = r.appendTraceStep
	r.frame.traceEffect = r.appendTraceEffect
	r.frame.traceSkip = r.appendTraceSkip
	r.plan = ActionChangePlan{
		SessionID: session.ID, SceneID: scene.ID, SceneRevision: scene.Revision,
		RegistryRevision: session.RegistryRevision, CharacterRevision: session.CharacterRevision,
		CampaignRevision: session.CampaignRevision,
	}
	return nil
}

func (r *actionExecution) bindTarget(scene *Scene, member *Member, selector string, requested *ActionInstanceRef, bindings map[string]any, actor EffectiveCharacter, admission *Expression) error {
	var ref ActionInstanceRef
	switch selector {
	case "self", "source":
		if requested != nil {
			return fmt.Errorf("target is determined by the action")
		}
		if selector == "self" {
			ref = r.refs["actor"]
		} else {
			ref = r.refs["source"]
			if ref.ItemID == "" {
				return fmt.Errorf("action requires an item source")
			}
		}
	case "select(point)":
		if requested != nil {
			return fmt.Errorf("point target requires map coordinates")
		}
		return nil
	case "select(door)":
		if requested == nil {
			r.missingOptionalTarget = true
			return nil
		}
		ref = *requested
		door, ok := actionDoor(scene, ref)
		if !ok || door.Hidden {
			return fmt.Errorf("Дверь недоступна")
		}
		bindings["target"] = map[string]any{"id": ref.DoorID, "name": "Дверь", "open": door.Open}
		r.refs["target"] = ref
		r.result.Target = &ref
		return nil
	case "select(object)":
		if requested == nil {
			r.missingOptionalTarget = true
			return nil
		}
		ref = *requested
		if ref.ElementID == "" || ref.CharacterID != "" || ref.ItemID != "" || ref.DoorID != "" || ref.FloorID != "" {
			return fmt.Errorf("selected target has the wrong instance type")
		}
		element, ok := scene.Elements[ref.ElementID]
		if !ok || !activeObject(element) || !scene.ensureRuntime().elementPublic(element) {
			return fmt.Errorf("selected object is unavailable")
		}
		bindings["target"] = map[string]any{"id": element.ID, "name": objectName(element), "object": element.Interaction.Attributes}
		r.objectInteraction = element.Interaction
		r.refs["target"] = ref
		r.result.Target = &ref
		return nil
	case "select(character)":
		if requested == nil {
			r.missingOptionalTarget = true
			return nil
		}
		ref = *requested
		if ref.ItemID != "" || ref.ElementID != "" || ref.DoorID != "" || ref.FloorID != "" {
			return fmt.Errorf("selected target has the wrong instance type")
		}
		if !r.offMap && !r.areaTarget(requested) && !actionCharacterVisible(r.session, scene, member, ref.CharacterID) {
			return fmt.Errorf("selected character is unavailable")
		}
	default:
		if requested != nil {
			return fmt.Errorf("action has no target selector")
		}
		return nil
	}
	instance, ok := r.session.CharacterInstances[ref.CharacterID]
	if !ok {
		return fmt.Errorf("selected character is unavailable")
	}
	if ref.ItemID != "" {
		if selector == "source" {
			bindings["target"] = bindings["source"]
		} else {
			item, ok := findInventoryItem(effectiveCharacterConfig(instance, r.registry), ref.ItemID)
			if !ok {
				return fmt.Errorf("selected object is unavailable")
			}
			if r.registry.Objects[item.ObjectID] == nil {
				return fmt.Errorf("selected object has unknown definition")
			}
			bindings["target"] = r.registry.itemBindings(item)
		}
	} else {
		state := actor
		r.targetStatTraces = r.statTraces
		if ref.CharacterID != actor.ID || len(r.spatialEffects.Target) != 0 || len(r.spatialEffects.Actor) != 0 {
			var err error
			var saved *preparedCharacter
			if r.callContext != nil && r.callContext.preparation != nil {
				saved = &r.callContext.preparation.target
			}
			state, r.targetStatTraces, err = saved.project(instance, r.registry, r.spatialEffects.Target, r.statTraces != nil)
			if err != nil {
				return fmt.Errorf("target: %w", err)
			}
		}
		r.targetSources = state.ActionSources
		bindings["target"] = characterInstanceBindings(effectiveCharacterConfig(instance, r.registry))
		if admission == nil {
			for address, value := range state.StatValues {
				bindings["target."+address] = value
			}
		} else {
			// Keep projection errors identical to execution, but materialize
			// only the stat bindings the admission expression can read.
			for _, dep := range admission.Dependencies {
				if key, ok := strings.CutPrefix(dep, "target."); ok {
					if value, found := state.StatValues[key]; found {
						bindings[dep] = value
					}
				}
			}
		}
	}
	r.refs["target"] = ref
	r.result.Target = &ref
	return nil
}

func actionCharacterVisible(session *Session, scene *Scene, member *Member, id string) bool {
	for ref := range session.characterReferences[id] {
		if ref.SceneID != scene.ID {
			continue
		}
		if token, ok := scene.Tokens[ref.TokenID]; ok && token.CharacterInstanceID == id && (!token.Hidden || memberIsGM(member)) {
			return true
		}
	}
	return false
}

func findInventoryItem(instance CharacterInstance, id string) (InventoryItem, bool) {
	for _, item := range instance.Inventory {
		if item.ID == id {
			return item, true
		}
	}
	return InventoryItem{}, false
}

var errActionTargetRejected = errors.New("Цель недоступна")

func (r *actionExecution) checkTargetAdmission(action compiledAction) error {
	if len(action.objectFields) > 0 {
		if r.objectInteraction == nil {
			return errActionTargetNeeded
		}
		if _, ok := r.objectInteraction.Reactions[r.result.ActionID]; !ok {
			return errActionTargetRejected
		}
		for _, key := range action.objectFields {
			if _, err := tomlStatValue(r.objectInteraction.Attributes[key], defs.StatTypeNumber); err != nil {
				return errActionTargetRejected
			}
		}
	}
	if action.targetWhen == nil {
		return nil
	}
	if r.result.Target == nil {
		return errActionTargetNeeded
	}
	frame := ExpressionFrame{Bindings: r.frame.Bindings}
	if action.targetNeighbor != nil {
		frame.targetNeighbor = r.readTargetNeighbor
	}
	frame.Bindings["action.id"] = r.result.ActionID
	value, err := frame.Evaluate(action.targetWhen)
	delete(frame.Bindings, "action.id")
	if err != nil || value.typ != exprBool || !value.flag {
		return errActionTargetRejected
	}
	return nil
}
