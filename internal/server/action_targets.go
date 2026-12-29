package server

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"

	"planar/internal/board"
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
	a := audienceForActionAt(session, p, command.at)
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
	spatial := plan.spatialIn(a.scene)
	response["spatial"] = spatial
	var rangeMeters float64
	if spatial {
		if (plan.rangeLimit != nil || selector == "select(point)" || plan.hasAura) && a.scene.MapTools.Calibration.MetersPerUnit <= 0 {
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
			rangeMeters = meters
		}
		if selector == "select(point)" {
			var radius *distancePlan
			var color string
			var form areaForm
			if plan.areaCall != nil {
				area := plan.areaCall.area
				radius, color, form = &area.radius, area.color, area.areaForm
			} else {
				for _, block := range plan.consequenceBlocks() {
					if block.area != nil {
						radius, color, form = block.area.radius, block.area.color, block.area.areaForm
						break
					}
				}
			}
			if radius != nil {
				meters, err := radius.meters(run.frame)
				if err != nil || !(form.extent(meters)/a.scene.MapTools.Calibration.MetersPerUnit <= maxAreaWorldRadius) {
					response["error"] = "Не удалось вычислить допустимый размер области"
					return
				}
				response["radiusMeters"], response["areaColor"], response["areaForm"] = meters, color, form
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
		region := p.region
		filter := len(plan.objectFields) > 0 || plan.targetWhen != nil
		if region != nil && filter && rangeMeters > 0 {
			actor := a.scene.tokenAt(request.ActorTokenID, a.at)
			if plan.sharedTargetRange(session, a.scene, tokenFloorID(a.scene, actor)) {
				region = targetSearchRegion(region, actor, (rangeMeters+actionRangeTolerance)/a.scene.MapTools.Calibration.MetersPerUnit)
			}
		}
		if region != nil {
			for _, e := range a.scene.ensureRuntime().queryElements(*region) {
				if !a.seesObject(e.ID) {
					continue
				}
				if len(plan.objectFields) > 0 {
					if _, ok := e.Interaction.Reactions[request.ActionID]; !ok {
						continue
					}
				}
				// Do not expose the state of a hidden link in a player's list.
				if plan.objectAnchor && peerCanReadTrace(p) && len(session.effectLinks[anchorKey(a.scene.ID, e.ID)]) != 0 {
					continue
				}
				ref := ActionInstanceRef{ElementID: e.ID}
				if filter {
					req := *request
					req.at, req.Target = a.at, &ref
					if run.checkCandidate(a.scene, p.member, plan, req, false) != nil {
						continue
					}
				}
				options = append(options, actionTargetOption{ActionInstanceRef: ref, Name: objectName(e)})
			}
		}
		response["targets"] = options
		return
	}
	if plan.movementLink {
		if err := run.checkDirectCapacity(a.scene, plan, request.ActorTokenID); err != nil {
			response["error"] = err.Error()
			return
		}
	}
	actor := a.scene.tokenAt(request.ActorTokenID, a.at)
	floor := tokenFloorID(a.scene, actor)
	region := p.region
	single := spatial && command.TokenID != ""
	// Without target_when the existing list describes access only. The client
	// applies its own range overlay to that list.
	bounded := plan.targetWhen != nil && rangeMeters > 0 && plan.sharedTargetRange(session, a.scene, floor)
	if bounded {
		region = targetSearchRegion(region, actor, (rangeMeters+actionRangeTolerance)/a.scene.MapTools.Calibration.MetersPerUnit)
	}
	seen := map[string]bool{}
	var effectBlocked []string
	addToken := func(token Token) {
		id := token.CharacterInstanceID
		if spatial {
			if tokenFloorID(a.scene, token) != floor {
				return
			}
			if bounded {
				d, ok := a.scene.MapTools.Calibration.DistanceMeters(auraPoint(actor), auraPoint(token))
				if !ok || d > rangeMeters+actionRangeTolerance {
					return
				}
			}
			if !a.seesTargetToken(token) {
				return
			}
		} else if seen[id] || !a.seesCharacter(id, false) {
			return
		}
		instance, ok := session.CharacterInstances[id]
		if !ok || !a.allowsTargetWrites(plan.targetAccess, &ActionInstanceRef{CharacterID: id}) {
			return
		}
		if !spatial {
			seen[id] = true
		}
		if plan.targetWhen != nil || plan.movementLink || plan.linkRelease || single {
			candidate := *request
			candidate.at = a.at
			candidate.Target = &ActionInstanceRef{CharacterID: id}
			if spatial {
				candidate.TargetTokenID = token.ID
			}
			if err := run.checkCandidate(a.scene, p.member, plan, candidate, bounded); err != nil {
				// Only explain a visible, in-range refusal that depends solely
				// on the acting character's own effects. Keep other filters private.
				if err == errCandidateActorEffect {
					effectBlocked = append(effectBlocked, cmp.Or(candidate.TargetTokenID, id))
				}
				return
			}
		}
		option := actionTargetOption{ActionInstanceRef: ActionInstanceRef{CharacterID: id}, Name: instance.Name}
		if spatial {
			option.TokenID = token.ID
		}
		options = append(options, option)
	}
	if single {
		// A click can recheck one visible token without rebuilding the list.
		token := a.scene.tokenAt(command.TokenID, a.at)
		if token.ID != "" && (region == nil || tokenIntersectsRegion(token, *region)) {
			addToken(token)
		}
	} else if spatial && region != nil {
		for _, token := range a.scene.ensureRuntime().queryAt(*region, a.at) {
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

// Literal and equipped item fields do not change along a trajectory. For
// other expressions even an indirect stat dependency can change the range.
func (plan compiledAction) sharedTargetRange(ss *Session, scene *Scene, floor string) bool {
	if !slices.ContainsFunc(plan.rangeLimit.formula.Dependencies, func(dep string) bool {
		return !strings.HasPrefix(dep, "source.")
	}) {
		return true
	}
	for _, read := range plan.effectReads {
		if read.from == "from_target" {
			return false
		}
	}
	if !scene.ObstacleSettings.SpatialActions || plan.spatialPolicy.ignore || plan.spatialPolicy.disabled {
		return true
	}
	if scene.spatialFloor(floor, ss.Ruleset.obstaclePlan).actionActorEffects {
		return false
	}
	for _, area := range scene.Areas {
		if area.FloorID == floor && !area.Paused && (area.ActorEffects != nil || board.HasCrossingEvent(area.CrossingEffects, "action")) {
			return false
		}
	}
	return true
}

func targetSearchRegion(view *SceneRegion, actor Token, radius float64) *SceneRegion {
	if !(radius > 0 && radius <= maxAreaWorldRadius) {
		return view
	}
	box := SceneRegion{Left: actor.X - radius, Top: actor.Y - radius, Right: actor.X + radius, Bottom: actor.Y + radius}
	if view != nil {
		// Subscriptions intersect token bounds, not centers. A large token
		// may touch the viewport even when the two rectangles are disjoint.
		if !regionOverlaps(box, *view) {
			return view
		}
		box.Left, box.Top = max(box.Left, view.Left), max(box.Top, view.Top)
		box.Right, box.Bottom = min(box.Right, view.Right), min(box.Bottom, view.Bottom)
	}
	return &box
}

var errCandidateActorEffect = errors.New("Цель недоступна из-за эффекта исполнителя")

// The picker has already authenticated the actor, checked the grant and
// prepared the source without a target. Resolve the individual path before
// deciding whether that actor projection still applies.
func (r *actionExecution) checkCandidate(scene *Scene, member *Member, plan compiledAction, req ActionExecutionRequest, rangeChecked bool) error {
	if plan.movementLink || plan.linkRelease {
		if err := r.checkActionLinks(scene, plan, req); err != nil {
			return err
		}
	}
	probe := actionExecution{session: r.session, registry: r.registry, offMap: r.offMap, callContext: r.callContext}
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
	evaluateRange := !rangeChecked && plan.rangeLimit != nil
	switch {
	case len(probe.spatialEffects.Actor) != 0:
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
	case evaluateRange || plan.targetWhen == nil:
		// A range formula may also depend on action locals.
		bindings = maps.Clone(r.frame.Bindings)
	default:
		// Admission has no locals. Borrow immutable actor and source fields,
		// keeping target-specific writes in a fresh, small map.
		bindings = map[string]any{"actor": r.frame.Bindings["actor"], "source": r.frame.Bindings["source"]}
		for _, dep := range plan.targetWhen.Dependencies {
			key := strings.TrimPrefix(dep, "actor.")
			if value, ok := state.StatValues[key]; ok {
				bindings[key] = value
			}
		}
	}
	probe.result.Target = req.Target
	if evaluateRange {
		probe.frame = r.session.Ruleset.actionFrameWithEffects(req.ActionID, bindings, nil, state.activeEffects)
		probe.frame.effectOverrides = r.frame.effectOverrides
	} else {
		probe.frame = &ExpressionFrame{Bindings: bindings}
	}
	probe.actorState = state
	probe.bindAddressedEffects(plan)
	if !rangeChecked {
		if err := probe.checkSpatial(plan, req); err != nil {
			return err
		}
	}
	probe.refs = map[string]ActionInstanceRef{}
	if err := probe.bindTarget(scene, member, plan.selector, req.Target, bindings, state, plan.targetWhen); err != nil {
		return err
	}
	err := probe.checkTargetAdmission(plan)
	if err != errActionTargetRejected || len(plan.admissionEffects) == 0 {
		return err
	}
	// Explain an actor-side refusal even if a private condition on the
	// target would independently deny the same attack. This probe is local.
	changed := false
	for _, address := range plan.targetWhen.Dependencies {
		if strings.HasPrefix(address, "target.") && bindings[address] == true {
			bindings[address] = false
			changed = true
		}
	}
	if changed && probe.checkTargetAdmission(plan) == nil {
		return err
	}
	return errCandidateActorEffect
}
