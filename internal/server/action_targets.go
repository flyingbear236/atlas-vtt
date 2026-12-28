package server

import (
	"cmp"
	"maps"
	"slices"

	defs "planar/internal/definition"
)

func inventoryItemName(objects map[string]*defs.RulesetFields, item InventoryItem) string {
	if definition := objects[item.ObjectID]; definition != nil {
		if name, ok := definition.Values()["name"].(string); ok && name != "" {
			return name
		}
	}
	return item.ObjectID
}

type actionTargetOption struct {
	ActionInstanceRef
	Name    string `json:"name"`
	TokenID string `json:"tokenId,omitempty"`
}

func (s *Server) sendActionTargets(session *Session, p *peer, command Command) {
	response := map[string]any{"type": "actionTargets", "sceneId": p.sceneID, "seq": command.Seq}
	defer func() { s.send(p, response) }()
	a := audienceForAction(session, p)
	request := command.Action
	if request == nil || request.Target != nil || command.SceneID != p.sceneID || !a.seesCharacter(request.CharacterID, true) {
		response["error"] = "Действие недоступно"
		return
	}
	plan := session.Ruleset.actionPlans[request.ActionID]
	if plan.reaction != nil && plan.reaction.Help != nil {
		// Check replies expose only the candidates of the actual event.
		response["error"] = errReactionOnly.Error()
		return
	}
	selector := plan.selector
	if !spatialSelector(selector) {
		response["error"] = "Действие не использует выбор цели"
		return
	}
	if err := a.validateSpatialRequest(*request); err != nil {
		response["error"] = err.Error()
		return
	}
	var run actionExecution
	if err := run.prepare(session, p.sceneID, p.member, *request, nil); err != nil {
		s.diagnosticProjectionFailure("action.targets_prepare_failed", session, request.CharacterID, err)
		response["error"] = "Действие или источник недоступны"
		return
	}
	if a.requiresGMWithoutTarget(&plan) {
		response["error"] = errActionGMOnly.Error()
		return
	}
	check := run.checkActionCombat
	if !plan.spatialIn(a.scene) {
		check = func() error { return run.chargeActionCosts(plan, request.ModeID) }
	}
	if err := check(); err != nil {
		if reason := publicBudgetError(err); reason != nil {
			response["error"] = reason.Error()
		} else if memberIsGM(p.member) {
			response["error"] = err.Error()
		} else {
			s.diagnosticProjectionFailure("action.targets_cost_failed", session, request.CharacterID, err)
			response["error"] = "Не удалось проверить стоимость действия"
		}
		return
	}
	response["spatial"] = plan.spatialIn(a.scene)
	if plan.spatialIn(a.scene) {
		if (plan.rangeLimit != nil || selector == "select(point)") && a.scene.MapTools.Calibration.MetersPerUnit <= 0 {
			response["error"] = "Масштаб сцены не задан"
			return
		}
		if plan.rangeLimit != nil {
			meters, err := plan.rangeLimit.meters(run.frame)
			if err != nil {
				response["error"] = "Не удалось вычислить дальность"
				return
			}
			response["rangeMeters"] = meters
		}
		for _, block := range plan.atomicConsequenceBlocks() {
			if block.area != nil {
				meters, err := block.area.radius.meters(run.frame)
				if err != nil {
					response["error"] = "Не удалось вычислить радиус"
					return
				}
				response["radiusMeters"] = meters
				response["areaColor"] = block.area.color
				break
			}
		}
	}
	options := []actionTargetOption{}
	if selector == "select(point)" {
		response["targets"] = options
		return
	}
	if selector == "select(door)" {
		for _, door := range projectActionDoors(session, a.scene, currentFloorForPeer(p, a.scene), p.region, a.vision, peerUsesPlayerProjection(p)) {
			options = append(options, actionTargetOption{ActionInstanceRef: ActionInstanceRef{DoorID: door.ID, FloorID: door.FloorID}, Name: "Дверь"})
		}
		response["targets"] = options
		return
	}
	if selector == "select(object)" {
		// The region is already spatially indexed and bounded by the current subscription.
		if p.region != nil {
			for _, e := range a.scene.ensureRuntime().queryElements(*p.region) {
				if a.seesObject(e.ID) {
					options = append(options, actionTargetOption{ActionInstanceRef: ActionInstanceRef{ElementID: e.ID}, Name: objectName(e)})
				}
			}
		}
		response["targets"] = options
		return
	}
	seen := map[string]bool{}
	var effectBlocked []string
	addToken := func(token Token) {
		id := token.CharacterInstanceID
		if !plan.spatialIn(a.scene) && seen[id] {
			return
		}
		if plan.spatialIn(a.scene) {
			if tokenFloorID(a.scene, token) != tokenFloorID(a.scene, a.scene.Tokens[request.ActorTokenID]) || !a.seesTargetToken(token) {
				return
			}
		} else if !a.seesCharacter(id, false) {
			return
		}
		instance, ok := session.CharacterInstances[id]
		if !ok || !a.allowsTargetWrites(plan.targetAccess, &ActionInstanceRef{CharacterID: id}) {
			return
		}
		seen[id] = true
		if plan.targetWhen != nil {
			candidate := *request
			candidate.Target = &ActionInstanceRef{CharacterID: id}
			if plan.spatialIn(a.scene) {
				candidate.TargetTokenID = token.ID
				// Each token can have its own geometry and modifiers.
				delete(seen, id)
			}
			if err := run.checkCandidate(a.scene, p.member, plan, candidate); err != nil {
				// Only explain a visible, in-range refusal that depends solely
				// on the acting character's own effects. Keep other filters private.
				if err == errActionTargetRejected && len(plan.admissionEffects) != 0 {
					effectBlocked = append(effectBlocked, cmp.Or(candidate.TargetTokenID, id))
				}
				return
			}
		}
		option := actionTargetOption{ActionInstanceRef: ActionInstanceRef{CharacterID: id}, Name: instance.Name}
		if plan.spatialIn(a.scene) {
			option.TokenID = token.ID
		}
		options = append(options, option)
	}
	if plan.spatialIn(a.scene) && p.region != nil {
		for _, token := range a.scene.ensureRuntime().queryAt(*p.region, a.at) {
			addToken(token)
		}
	} else {
		for id := range a.scene.Tokens {
			addToken(a.scene.tokenAt(id, a.at))
		}
	}
	slices.SortFunc(options, func(a, b actionTargetOption) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.CharacterID, b.CharacterID), cmp.Compare(a.ItemID, b.ItemID), cmp.Compare(a.TokenID, b.TokenID))
	})
	response["targets"] = options
	if len(effectBlocked) != 0 {
		response["effectBlocked"] = effectBlocked
	}
}

// The picker has already authenticated the actor, checked the grant and
// prepared the source without a target. Resolve the individual path before
// deciding whether that actor projection still applies.
func (r *actionExecution) checkCandidate(scene *Scene, member *Member, plan compiledAction, req ActionExecutionRequest) error {
	probe := actionExecution{session: r.session, registry: r.registry, offMap: r.offMap}
	if plan.targetNeighbor != nil {
		probe.request, probe.neighbor = req, plan.targetNeighbor
	}
	probe.plan.SceneID = scene.ID
	probe.result.ActionID, probe.result.Actor, probe.result.Source = req.ActionID, r.result.Actor, r.result.Source
	if err := probe.resolveSpatial(r.session, scene, member, plan, req); err != nil {
		return err
	}
	state := r.actorState
	var bindings map[string]any
	if len(probe.spatialEffects.Actor) == 0 {
		bindings = maps.Clone(r.frame.Bindings)
	} else {
		actor := r.session.CharacterInstances[req.CharacterID]
		var err error
		preset := r.registry.Presets[actor.PresetID]
		state, err = projectSpatialCharacterStats(actor, &preset, r.registry, probe.spatialEffects.Actor, nil)
		if err != nil {
			return err
		}
		bindings, _, err = bindCharacterActionSource(actor, state, r.registry, ActionSource{ActionID: req.ActionID, SourceID: req.SourceID}, plan.callOnly)
		if err != nil {
			return err
		}
		bindReactionParameters(bindings, plan.reaction, nil)
	}
	probe.refs = map[string]ActionInstanceRef{}
	if err := probe.bindTarget(scene, member, plan.selector, req.Target, bindings, state); err != nil {
		return err
	}
	probe.frame = r.session.Ruleset.actionFrameWithEffects(req.ActionID, bindings, nil, state.activeEffects)
	probe.actorState = state
	probe.bindAddressedEffects(plan)
	probe.frame.effectOverrides = r.frame.effectOverrides
	if err := probe.checkSpatial(plan, req); err != nil {
		return err
	}
	return probe.checkTargetAdmission(plan)
}
