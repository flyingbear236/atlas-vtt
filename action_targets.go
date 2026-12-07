package main

import (
	"cmp"
	"slices"
)

func inventoryItemName(objects map[string]*RulesetFields, item InventoryItem) string {
	if definition := objects[item.ObjectID]; definition != nil {
		if name, ok := definition.values["name"].(string); ok && name != "" {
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
	selector := plan.selector
	if selector != "select(character)" && selector != "select(object)" && selector != "select(point)" {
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
	if err := run.chargeActionCosts(plan, request.ModeID); err != nil {
		if reason := publicBudgetError(err); reason != nil {
			response["error"] = reason.Error()
		} else if memberIsGM(p.member) {
			response["error"] = err.Error()
		} else {
			s.diagnosticProjectionFailure("action.targets_cost_failed", session, request.CharacterID, err)
			response["error"] = "action unavailable or calculation failed"
		}
		return
	}
	response["spatial"] = plan.spatial()
	if plan.spatial() {
		if a.scene.MapTools.Calibration.MetersPerUnit <= 0 {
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
		for _, block := range []actionConsequences{plan.direct, plan.onSuccess, plan.onFail} {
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
	addToken := func(token Token) {
		id := token.CharacterInstanceID
		if !plan.spatial() && seen[id] {
			return
		}
		if plan.spatial() {
			if tokenFloorID(a.scene, token) != tokenFloorID(a.scene, a.scene.Tokens[request.ActorTokenID]) || !a.seesTargetToken(token) {
				return
			}
		} else if !a.seesCharacter(id, false) {
			return
		}
		instance, ok := session.CharacterInstances[id]
		if !ok {
			return
		}
		seen[id] = true
		option := actionTargetOption{ActionInstanceRef: ActionInstanceRef{CharacterID: id}, Name: instance.Name}
		if plan.spatial() {
			option.TokenID = token.ID
		}
		options = append(options, option)
	}
	if plan.spatial() && p.region != nil {
		for _, token := range a.scene.ensureRuntime().query(*p.region) {
			addToken(token)
		}
	} else {
		for _, token := range a.scene.Tokens {
			addToken(token)
		}
	}
	slices.SortFunc(options, func(a, b actionTargetOption) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.CharacterID, b.CharacterID), cmp.Compare(a.ItemID, b.ItemID), cmp.Compare(a.TokenID, b.TokenID))
	})
	response["targets"] = options
}
