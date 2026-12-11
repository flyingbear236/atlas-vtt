package main

import (
	"fmt"
	"maps"
	"math"
	"slices"
)

const maxSpatialGrants = 128

type actionSpatialPolicy struct {
	enabled, disabled, ignore  bool
	category                   string
	ignorePresets, ignoreAreas []string
}

func spatialSelector(selector string) bool {
	return selector == "select(character)" || selector == "select(object)" || selector == "select(point)" || selector == "select(door)"
}
func validateActionSpatial(f map[string]any, selector string, executable bool) error {
	for _, key := range []string{"spatial", "ignore_spatial", "spatial_category", "ignore_obstacle_presets", "ignore_area_categories"} {
		raw, ok := f[key]
		if !ok {
			continue
		}
		if !executable || !spatialSelector(selector) {
			return fmt.Errorf("%s requires a spatial target", key)
		}
		switch key {
		case "spatial", "ignore_spatial":
			if _, ok := raw.(bool); !ok {
				return fmt.Errorf("%s must be boolean", key)
			}
		case "spatial_category":
			if v, ok := raw.(string); !ok || validateID(v) != nil {
				return fmt.Errorf("invalid spatial category")
			}
		default:
			ids, err := rulesetStrings(raw, key, false)
			if err != nil {
				return err
			}
			if len(ids) > maxObstacleReferences {
				return fmt.Errorf("too many %s", key)
			}
			for _, id := range ids {
				if validateID(id) != nil {
					return fmt.Errorf("invalid %s identifier", key)
				}
			}
		}
	}
	if f["spatial"] == false && (f["range"] != nil || (selector == "select(point)" || selector == "select(door)") || f["spatial_category"] != nil) {
		return fmt.Errorf("spatial=false conflicts with spatial target requirements")
	}
	return nil
}
func readActionSpatial(f map[string]any) actionSpatialPolicy {
	p := actionSpatialPolicy{disabled: f["spatial"] == false, enabled: f["spatial"] == true, ignore: f["ignore_spatial"] == true}
	p.category, _ = f["spatial_category"].(string)
	p.ignorePresets, _ = rulesetStrings(f["ignore_obstacle_presets"], "ignore_obstacle_presets", false)
	p.ignoreAreas, _ = rulesetStrings(f["ignore_area_categories"], "ignore_area_categories", false)
	return p
}

// Stored only in the pending execution, not in the character or public view.
// A nil snapshot means no trajectory was acquired; empty is a valid snapshot.
type spatialActionEffects struct {
	Actor  []EffectGrant `json:"actor,omitempty"`
	Target []EffectGrant `json:"target,omitempty"`
}

func mergeSpatialEffects(mechanics *rulesetMechanics, base *ActiveEffects, extra []EffectGrant) (*ActiveEffects, error) {
	grants := slices.Clone(extra)
	seen := map[string]bool{}
	timed := map[string]string{}
	if base != nil {
		for _, defs := range base.byTarget {
			for _, def := range defs {
				if seen[def.id] {
					continue
				}
				seen[def.id] = true
				grants = append(grants, def.sources...)
				maps.Copy(timed, def.timedItems)
			}
		}
	}
	for _, g := range extra {
		d := mechanics.effects[g.EffectID]
		if d == nil || d.periodic != nil || d.sourceScope || g.Item {
			return nil, fmt.Errorf("invalid local spatial effect")
		}
	}
	return indexActiveEffects(mechanics, grants, timed)
}

// Use the same contour as the area's membership/rendering. Unclipped disks
// need only one analytic segment-distance test, including both endpoints.
func areaIntersectsAction(a AreaEffect, scene *Scene, presets *compiledObstaclePresets, from, to ScenePoint) bool {
	radius := a.radiusWorld(scene)
	if !(radius > 0 && radius <= maxAreaWorldRadius) {
		return false
	}
	if !circleBounds(a.Center, radius).intersects(segmentBounds(from, to)) {
		return false
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = max(0, min(1, ((a.Center.X-from.X)*dx+(a.Center.Y-from.Y)*dy)/l))
	}
	if math.Hypot(from.X+t*dx-a.Center.X, from.Y+t*dy-a.Center.Y) > radius {
		return false
	}
	g := a.geometry(scene, presets)
	if len(g.contour) == 0 {
		return true
	}
	if a.containsPoint(scene, from, presets) || a.containsPoint(scene, to, presets) {
		return true
	}
	for i, p := range g.contour {
		if segmentsIntersect(from, to, p, g.contour[(i+1)%len(g.contour)]) {
			return true
		}
	}
	return false
}

func (r *actionExecution) resolveSpatial(ss *Session, scene *Scene, member *Member, plan compiledAction, req ActionExecutionRequest) error {
	if !plan.spatialIn(scene) || req.Target == nil && req.Point == nil {
		return nil
	} // prepare also serves target/price previews
	actor, ok := scene.Tokens[req.ActorTokenID]
	if !ok || actor.CharacterInstanceID != req.CharacterID || !memberCanControlToken(member, actor) {
		return fmt.Errorf("Токен исполнителя недоступен")
	}
	floor := tokenFloorID(scene, actor)
	from := ScenePoint{actor.X, actor.Y}
	point := ActionMapPoint{FloorID: floor}
	switch plan.selector {
	case "select(point)":
		if req.Point == nil || req.Target != nil {
			return fmt.Errorf("Выберите точку на карте")
		}
		point = *req.Point
	case "select(character)":
		if req.Target == nil || req.Point != nil {
			return fmt.Errorf("Выберите цель")
		}
		target, ok := scene.Tokens[req.TargetTokenID]
		if !ok || target.CharacterInstanceID != req.Target.CharacterID || target.Opacity <= 0 || target.Hidden && !memberIsGM(member) {
			return fmt.Errorf("Цель недоступна")
		}
		point = ActionMapPoint{tokenFloorID(scene, target), ScenePoint{target.X, target.Y}}
	case "select(door)":
		if req.Target == nil || req.Point != nil {
			return fmt.Errorf("Выберите дверь")
		}
		door, ok := actionDoor(scene, *req.Target)
		if !ok || door.Hidden {
			return fmt.Errorf("Дверь недоступна")
		}
		point = ActionMapPoint{req.Target.FloorID, doorCenter(scene, *req.Target, door)}
	case "select(object)":
		if req.Target == nil || req.Point != nil {
			return fmt.Errorf("Выберите цель")
		}
		e, ok := scene.Elements[req.Target.ElementID]
		if !ok || !activeObject(e) || !scene.ensureRuntime().elementPublic(e) {
			return fmt.Errorf("Цель недоступна")
		}
		point = ActionMapPoint{e.FloorID, ScenePoint{e.Transform.X + e.Transform.Width/2, e.Transform.Y + e.Transform.Height/2}}
	default:
		return fmt.Errorf("Недопустимая пространственная цель")
	}
	if point.FloorID != floor || scene.Floors[floor].ID == "" || !validMapPoint(point.ScenePoint) {
		return fmt.Errorf("Цель должна быть на этаже исполнителя")
	}
	if scene.ObstacleSettings.FieldOfView && !actorSeesActionPoint(ss, scene, actor, actionSightPoint(from, point.ScenePoint, plan.selector == "select(door)")) {
		return fmt.Errorf("Цель недоступна")
	}
	r.spatial = actionSpatialContext{scene, actor, point, true}
	if !scene.ObstacleSettings.SpatialActions || plan.spatialPolicy.ignore || plan.spatialPolicy.disabled {
		if old := r.spatialPrevious; old != nil && old.SpatialEffects != nil && sameSpatialRequest(old.Request, req) {
			r.spatialEffects = *old.SpatialEffects
		}
		return nil
	}
	doorID := ""
	if plan.selector == "select(door)" {
		doorID = req.Target.DoorID
	}
	effects, err := traceSpatialAction(ss, scene, floor, from, point.ScenePoint, plan.spatialPolicy, doorID)
	if err != nil {
		return err
	}
	// Recheck blocking/current visibility at each transition, but keep the
	// original grants even if an obstacle or area has since disappeared.
	if old := r.spatialPrevious; old != nil && old.SpatialEffects != nil && sameSpatialRequest(old.Request, req) {
		effects = *old.SpatialEffects
	}
	r.spatialEffects = effects
	return nil
}
func sameSpatialRequest(a, b ActionExecutionRequest) bool {
	return a.CharacterID == b.CharacterID && a.ActionID == b.ActionID && a.SourceID == b.SourceID && a.ActorTokenID == b.ActorTokenID && a.TargetTokenID == b.TargetTokenID && (a.Target == nil && b.Target == nil || a.Target != nil && b.Target != nil && *a.Target == *b.Target) && (a.Point == nil && b.Point == nil || a.Point != nil && b.Point != nil && *a.Point == *b.Point)
}
func actorSeesActionPoint(ss *Session, scene *Scene, actor Token, point ScenePoint) bool {
	floor := tokenFloorID(scene, actor)
	from := ScenePoint{actor.X, actor.Y}
	if from == point {
		return true
	}
	lens := resolveVisionLens(ss, actor.CharacterInstanceID)
	opacity := scene.opacityGeometry(floor, ss.Ruleset.obstaclePlan)
	scale := scene.MapTools.Calibration.MetersPerUnit
	if scale <= 0 || lens.meters <= 0 || lens.angle <= 0 {
		return false
	}
	for _, a := range scene.Areas {
		if a.FloorID == floor && a.BlocksVision && !a.Paused && a.containsPoint(scene, from, ss.Ruleset.obstaclePlan) {
			return false
		}
	}
	// Same analytic check as visionEye.sees, without building a render contour.
	angle := lens.angle * math.Pi / 180
	eye := visionEye{key: visionEyeKey{center: from, opacity: opacity}, radius: min(maxVisionWorldRadius, lens.meters/scale), angle: angle, start: actor.LookAngle*math.Pi/180 - angle/2, shape: newVisionShape(visionVisualSettings(ss).shapeConfig().world(actor.Size), angle)}
	return eye.sees(point)
}

func traceSpatialAction(ss *Session, scene *Scene, floor string, from, to ScenePoint, policy actionSpatialPolicy, excludeDoor ...string) (spatialActionEffects, error) {
	var out spatialActionEffects
	category := policy.category
	if category == "" {
		category = "default"
	}
	add := func(id string, props ObstacleProperties) error {
		if props.Actions != nil {
			blocked, ok := (*props.Actions)[category]
			if !ok {
				blocked = (*props.Actions)["default"]
			}
			if blocked {
				return fmt.Errorf("Траектория действия заблокирована")
			}
		}
		for i, refs := range []*[]string{props.ActorEffects, props.TargetEffects} {
			if refs == nil {
				continue
			}
			dst := &out.Actor
			if i == 1 {
				dst = &out.Target
			}
			for _, ref := range *refs {
				if len(*dst) >= maxSpatialGrants {
					return fmt.Errorf("Слишком много пространственных эффектов")
				}
				*dst = append(*dst, EffectGrant{EffectID: ref, SourceID: id})
			}
		}
		return nil
	}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	var failure error
	f.actions.within(segmentBounds(from, to), func(edge obstacleEdge) {
		if failure != nil || !edge.blocks(from, to) {
			return
		}
		for _, hit := range f.actionProperties[edge] {
			if slices.Contains(excludeDoor, hit.id) || slices.Contains(policy.ignorePresets, hit.preset) {
				continue
			}
			if err := add("obstacle:"+floor+":"+hit.id, hit.properties); err != nil {
				failure = err
				return
			}
		}
	})
	if failure != nil {
		return spatialActionEffects{}, failure
	}
	for _, a := range scene.Areas {
		if a.FloorID != floor || a.Paused || slices.Contains(policy.ignoreAreas, a.Category) || a.Actions == nil && a.ActorEffects == nil && a.TargetEffects == nil {
			continue
		}
		if areaIntersectsAction(a, scene, ss.Ruleset.obstaclePlan, from, to) {
			if err := add("area:"+a.ID, ObstacleProperties{Actions: a.Actions, ActorEffects: a.ActorEffects, TargetEffects: a.TargetEffects}); err != nil {
				return spatialActionEffects{}, err
			}
		}
	}
	return out, nil
}

func validSavedSpatialEffects(e *spatialActionEffects) bool {
	if e == nil {
		return true
	}
	for _, grants := range [][]EffectGrant{e.Actor, e.Target} {
		if len(grants) > maxSpatialGrants {
			return false
		}
		for _, g := range grants {
			if g.Item || validateID(g.EffectID) != nil || len(g.SourceID) > 1024 || g.SourceID == "" {
				return false
			}
		}
	}
	return true
}
