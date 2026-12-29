package server

import (
	"fmt"
	"slices"
	"strings"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

const targetNeighborAddress = "action.target_has_neighbor"

type actionEffectRead struct {
	address, effectID string
	from              string
}

func addressedEffectRead(path []string) (actionEffectRead, bool) {
	if len(path) < 4 || path[1] != "effect" {
		return actionEffectRead{}, false
	}
	from := path[len(path)-1]
	switch {
	case (path[0] == "actor" || path[0] == "target") && from == "any":
	case path[0] == "actor" && from == "from_target":
	case path[0] == "target" && (from == "from_actor" || from == "from_source"):
	default:
		return actionEffectRead{}, false
	}
	return actionEffectRead{rulesource.Path(path), rulesource.Path(path[2 : len(path)-1]), from}, true
}

func (r *actionExecution) bindAddressedEffects(plan compiledAction) {
	if len(plan.effectReads) == 0 {
		return
	}
	actor := r.result.Actor
	var target ActionInstanceRef
	if r.result.Target != nil {
		target = *r.result.Target
	}
	actorState, targetState := r.effectCharacter(actor.CharacterID), r.effectCharacter(target.CharacterID)
	for _, read := range plan.effectReads {
		var found bool
		switch read.from {
		case "any":
			c := targetState
			if strings.HasPrefix(read.address, "actor.") {
				c = actorState
			}
			found = slices.ContainsFunc(c.TimedEffects, func(e TimedEffect) bool {
				return e.EffectID == read.effectID && e.activeAddressed()
			})
		case "from_target":
			found = actorState.hasAddressedEffect(read.effectID, target)
		case "from_actor":
			found = targetState.hasAddressedEffect(read.effectID, actor)
		case "from_source":
			found = r.result.Source != nil && targetState.hasAddressedEffect(read.effectID, *r.result.Source)
		}
		r.frame.Bindings[read.address] = found
	}
}

// Timed effects already own the source/recipient identity and their lifetime.
// An inventory source and its holder are distinct addresses.
func (c CharacterInstance) hasAddressedEffect(effectID string, source ActionInstanceRef) bool {
	if effectID == "" || source.CharacterID == "" {
		return false
	}
	for _, e := range c.TimedEffects {
		if e.EffectID == effectID && e.Source == source && e.activeAddressed() {
			return true
		}
	}
	return false
}

type actionNeighbor struct {
	meters float64
	when   *Expression
}

func parseActionNeighbor(raw any, selector string) (float64, string, error) {
	fields, ok := raw.(map[string]any)
	if !ok || len(fields) != 2 || selector != "select(character)" {
		return 0, "", fmt.Errorf("target_neighbor requires meters and when with select(character)")
	}
	var meters float64
	switch n := fields["meters"].(type) {
	case int64:
		meters = float64(n)
	case float64:
		meters = n
	}
	when, _ := fields["when"].(string)
	if !(meters > 0) || !maptools.RegionNumber(meters) || when == "" {
		return 0, "", fmt.Errorf("target_neighbor requires a positive radius in meters and a condition")
	}
	return meters, when, nil
}

func usesTargetNeighbor(p *Expression) bool {
	if p != nil {
		for _, dep := range p.Dependencies {
			if dep == targetNeighborAddress {
				return true
			}
		}
	}
	return false
}

func (r *actionExecution) readTargetNeighbor() bool {
	if found, ok := r.frame.Bindings[targetNeighborAddress].(bool); ok {
		return found
	}
	found := r.targetHasNeighbor(r.neighbor)
	r.frame.Bindings[targetNeighborAddress] = found
	return found
}

// Keep ordinary attacks local until the actor has a relevant grant. A
// reciprocal restriction on the same link is also checked on submission,
// before payment. Other target filters still require the server picker.
func admissionEffects(p *Expression, reads map[string]actionEffectRead, definitions map[string]*defs.RulesetFields) []string {
	if p == nil || len(reads) == 0 || len(p.Dependencies) == 0 {
		return nil
	}
	var effects []string
	bindings := map[string]any{}
	for _, address := range p.Dependencies {
		read, ok := reads[address]
		if !ok {
			return nil
		}
		if read.from != "from_target" && !isFollowerEffect(definitions[read.effectID]) {
			return nil
		}
		if strings.HasPrefix(address, "target.") {
			if read.from == "from_source" || !slices.Contains(p.Dependencies, "actor.effect."+read.effectID+".any") {
				return nil
			}
		} else if !slices.Contains(effects, read.effectID) {
			effects = append(effects, read.effectID)
		}
		bindings[address] = false
	}
	frame := ExpressionFrame{Bindings: bindings}
	if value, err := frame.evaluateOnce(p); err == nil && value.flag {
		return effects
	}
	return nil
}

func (a compiledAction) needsAdmissionList(c CharacterInstance) bool {
	if a.selector == "select(character)" && (a.targetAccess != targetVisible || a.movementLink || a.linkRelease) {
		return true
	}
	if len(a.admissionEffects) == 0 {
		return a.targetWhen != nil || len(a.objectFields) > 0
	}
	for _, e := range c.TimedEffects {
		if slices.Contains(a.admissionEffects, e.EffectID) && e.activeAddressed() {
			return true
		}
	}
	return false
}

func (e TimedEffect) activeAddressed() bool {
	return !e.Paused && !e.dormant && (e.Permanent || e.RemainingMS != 0)
}

func (r *actionExecution) targetHasNeighbor(rule *actionNeighbor) bool {
	scene := r.session.Scenes[r.plan.SceneID]
	if r.offMap || scene == nil {
		return false
	}
	actor, target := scene.tokenAt(r.request.ActorTokenID, r.request.at), scene.tokenAt(r.request.TargetTokenID, r.request.at)
	if actor.ID == "" || target.ID == "" {
		return false
	}
	floor := tokenFloorID(scene, target)
	scale := scene.MapTools.Calibration.MetersPerUnit
	const epsilon = 1e-9
	radius := (rule.meters + epsilon) / scale
	if tokenFloorID(scene, actor) != floor || !(radius > 0 && radius <= maxAreaWorldRadius) {
		return false
	}
	center := geom.ScenePoint{X: target.X, Y: target.Y}
	region := SceneRegion{Left: center.X - radius, Right: center.X + radius, Top: center.Y - radius, Bottom: center.Y + radius}
	bindings := map[string]any{"actor": r.frame.Bindings["actor"]}
	for k, v := range r.actorState.StatValues {
		bindings[k] = v
	}
	seen := map[string]bool{}
	for _, token := range scene.ensureRuntime().queryAt(region, r.request.at) {
		cid := token.CharacterInstanceID
		if cid == "" || cid == actor.CharacterInstanceID || cid == target.CharacterInstanceID || seen[cid] ||
			token.Hidden || token.Opacity <= 0 || tokenFloorID(scene, token) != floor || !renderAllowsToken(scene.Floors[floor], token) {
			continue
		}
		point := geom.ScenePoint{X: token.X, Y: token.Y}
		distance, ok := scene.MapTools.Calibration.DistanceMeters(center, point)
		if !ok || distance > rule.meters+epsilon || scene.ObstacleSettings.FieldOfView && !actorSeesActionPoint(r.session, scene, actor, point) {
			continue
		}
		seen[cid] = true
		instance, ok := r.session.CharacterInstances[cid]
		if !ok {
			continue
		}
		state, err := characterStatsForRegistry(instance, r.registry)
		if err != nil {
			continue
		}
		bindings["target"] = characterInstanceBindings(effectiveCharacterConfig(instance, r.registry))
		for _, read := range rule.when.Dependencies {
			if k, ok := strings.CutPrefix(read, "target.stat."); ok {
				delete(bindings, read)
				if v, ok := state.StatValues["stat."+k]; ok {
					bindings[read] = v
				}
			}
		}
		frame := ExpressionFrame{Bindings: bindings}
		if value, err := frame.evaluateOnce(rule.when); err == nil && value.flag {
			return true
		}
	}
	return false
}
