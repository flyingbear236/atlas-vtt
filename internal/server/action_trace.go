package server

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/dice"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
	"planar/internal/vision"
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
			if v, ok := raw.(string); !ok || defs.ValidateID(v) != nil {
				return fmt.Errorf("invalid spatial category")
			}
		default:
			ids, err := rulesource.Strings(raw, key, false)
			if err != nil {
				return err
			}
			if len(ids) > board.MaxObstacleReferences {
				return fmt.Errorf("too many %s", key)
			}
			for _, id := range ids {
				if defs.ValidateID(id) != nil {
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
	p.ignorePresets, _ = rulesource.Strings(f["ignore_obstacle_presets"], "ignore_obstacle_presets", false)
	p.ignoreAreas, _ = rulesource.Strings(f["ignore_area_categories"], "ignore_area_categories", false)
	return p
}

// Stored only in the pending execution, not in the character or public view.
// A nil snapshot means no trajectory was acquired; empty is a valid snapshot.
type spatialActionEffects struct {
	Crossing []crossingHit `json:"crossing,omitempty"`
	Actor    []EffectGrant `json:"actor,omitempty"`
	Target   []EffectGrant `json:"target,omitempty"`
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

// Check the same path intervals as entry events and terrain.
func areaIntersectsAction(a AreaEffect, scene *Scene, presets *board.CompiledObstaclePresets, from, to geom.ScenePoint) bool {
	radius := a.extentWorld(scene)
	if !(radius > 0 && radius <= maxAreaWorldRadius) {
		return false
	}
	if !circleBounds(a.Center, radius).Intersects(segmentBounds(from, to)) {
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
	if (a.Shape == "" || a.Shape == "circle") && len(g.index.edges) == 0 {
		return true
	}
	if g.contains(from) || g.contains(to) {
		return true
	}
	path := auraPath{Token{X: from.X, Y: from.Y}, Token{X: to.X, Y: to.Y}}
	cuts := g.pathCuts(path)
	for i := 1; i < len(cuts); i++ {
		if g.contains(auraPoint(path.at(cuts[i]))) || g.contains(auraPoint(path.at((cuts[i-1]+cuts[i])/2))) {
			return true
		}
	}
	return false
}

const targetOutsideVision = "Цель вне поля зрения персонажа"

func (r *actionExecution) resolveSpatial(ss *Session, scene *Scene, member *Member, plan compiledAction, req ActionExecutionRequest) error {
	if r.offMap || !plan.spatialIn(scene) || req.Target == nil && req.Point == nil {
		return nil
	} // prepare also serves target/price previews
	actor := scene.tokenAt(req.ActorTokenID, req.at)
	if actor.ID == "" || actor.CharacterInstanceID != req.CharacterID || !memberCanControlToken(member, actor) {
		return fmt.Errorf("Токен исполнителя недоступен")
	}
	floor := tokenFloorID(scene, actor)
	from := geom.ScenePoint{X: actor.X, Y: actor.Y}
	point := ActionMapPoint{FloorID: floor}
	var carrierID string
	switch plan.selector {
	case "select(point)":
		if req.Point == nil || req.Target != nil {
			return fmt.Errorf("Выберите точку на карте")
		}
		point = *req.Point
	case "select(character)":
		if req.Target == nil || req.Point != nil && !plan.movement.selectsDestination() {
			return fmt.Errorf("Выберите цель")
		}
		target := scene.tokenAt(req.TargetTokenID, req.at)
		if target.ID == "" || target.CharacterInstanceID != req.Target.CharacterID || target.Opacity <= 0 || target.Hidden && !memberIsGM(member) && !r.areaTarget(req.Target) {
			return fmt.Errorf("Токен цели недоступен. Выберите цель заново")
		}
		point = ActionMapPoint{tokenFloorID(scene, target), geom.ScenePoint{X: target.X, Y: target.Y}}
		if plan.hasAura {
			carrierID = target.ID
		}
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
			return fmt.Errorf("Выбранный объект недоступен")
		}
		point = ActionMapPoint{e.FloorID, geom.ScenePoint{X: e.Transform.X + e.Transform.Width/2, Y: e.Transform.Y + e.Transform.Height/2}}
	default:
		return fmt.Errorf("Недопустимая пространственная цель")
	}
	if point.FloorID != floor || scene.Floors[floor].ID == "" || !maptools.ValidMapPoint(point.ScenePoint) {
		return fmt.Errorf("Цель должна быть на этаже исполнителя")
	}
	if plan.aimsArea {
		if point.ScenePoint == from && r.spatialPrevious == nil {
			return fmt.Errorf("Укажите направление в стороне от токена исполнителя")
		}
		// The click supplies a heading, not a destination. The area applies
		// its own line of effect from the actor to each recipient.
		r.spatial = actionSpatialContext{scene: scene, actor: actor, point: point, hasPoint: true}
		return nil
	}
	eventTarget := plan.selector == "select(character)" && r.callContext != nil && req.TargetTokenID == r.callContext.eventTargetTokenID && req.TargetTokenID != ""
	if scene.ObstacleSettings.FieldOfView && !eventTarget && !r.areaTarget(req.Target) && !actorSeesActionPoint(ss, scene, actor, actionSightPoint(from, point.ScenePoint, plan.selector == "select(door)")) {
		return fmt.Errorf(targetOutsideVision)
	}
	r.spatial = actionSpatialContext{scene: scene, actor: actor, point: point, hasPoint: true, carrierID: carrierID}
	if !scene.ObstacleSettings.SpatialActions || plan.spatialPolicy.ignore || plan.spatialPolicy.disabled ||
		plan.movement != nil && (plan.movement.kind == "place" || plan.movement.area != "") && plan.selector == "select(point)" {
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

func actorSeesActionPoint(ss *Session, scene *Scene, actor Token, point geom.ScenePoint) bool {
	floor := tokenFloorID(scene, actor)
	from := geom.ScenePoint{X: actor.X, Y: actor.Y}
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
	eye := visionEye{key: visionEyeKey{center: from, opacity: opacity}, radius: min(maxVisionWorldRadius, lens.meters/scale), angle: angle, start: actor.LookAngle*math.Pi/180 - angle/2, shape: vision.NewShape(visionVisualSettings(ss).ShapeConfig().World(actor.Size), angle)}
	return eye.sees(point)
}

func traceSpatialAction(ss *Session, scene *Scene, floor string, from, to geom.ScenePoint, policy actionSpatialPolicy, excludeDoor ...string) (spatialActionEffects, error) {
	var out spatialActionEffects
	category := policy.category
	if category == "" {
		category = "default"
	}
	add := func(id string, props board.ObstacleProperties) error {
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
			props := hit.properties
			if !appliesOnSide(board.Side(props.ActionSide), edge, from) {
				props.Actions = nil
			}
			if !appliesOnSide(board.Side(props.EffectSide), edge, from) {
				props.ActorEffects, props.TargetEffects, props.CrossingEffects = nil, nil, nil
			}
			if err := add("obstacle:"+floor+":"+hit.id, props); err != nil {
				failure = err
				return
			}
			if err := collectCrossing(&out.Crossing, props.CrossingEffects, "action", category, "obstacle:"+floor+":"+hit.id, props.PublicPreview != nil && *props.PublicPreview); err != nil {
				failure = err
				return
			}
		}
	})
	if failure != nil {
		return spatialActionEffects{}, failure
	}
	for _, a := range scene.Areas {
		if a.FloorID != floor || a.Paused || slices.Contains(policy.ignoreAreas, a.Category) || a.Actions == nil && a.ActorEffects == nil && a.TargetEffects == nil && !board.HasCrossingEvent(a.CrossingEffects, "action") {
			continue
		}
		if areaIntersectsAction(a, scene, ss.Ruleset.obstaclePlan, from, to) {
			if err := add("area:"+a.ID, board.ObstacleProperties{Actions: a.Actions, ActorEffects: a.ActorEffects, TargetEffects: a.TargetEffects}); err != nil {
				return spatialActionEffects{}, err
			}
			if err := collectCrossing(&out.Crossing, a.CrossingEffects, "action", category, "area:"+a.ID, a.Visible && a.PublicPreview); err != nil {
				return spatialActionEffects{}, err
			}
		}
	}
	out.Actor = append(out.Actor, localCrossingGrants(out.Crossing)...)
	if len(out.Actor) > maxSpatialGrants {
		return spatialActionEffects{}, fmt.Errorf("Слишком много пространственных эффектов")
	}
	return out, nil
}

func validSavedSpatialEffects(e *spatialActionEffects) bool {
	if e == nil {
		return true
	}
	if !validCrossingHits(e.Crossing) {
		return false
	}
	for _, grants := range [][]EffectGrant{e.Actor, e.Target} {
		if len(grants) > maxSpatialGrants {
			return false
		}
		for _, g := range grants {
			if g.Item || defs.ValidateID(g.EffectID) != nil || len(g.SourceID) > 1024 || g.SourceID == "" {
				return false
			}
		}
	}
	return true
}

// ActionTrace is a bounded, GM-only explanation captured during execution.
// Its scalar values are snapshots, not formulas re-evaluated after the action.
type ActionTrace struct {
	Steps             []ActionTraceStep      `json:"steps,omitempty"`
	RollFormula       string                 `json:"rollFormula,omitempty"`
	SkippedOperations []ActionExecutionIssue `json:"skippedOperations,omitempty"`
	RollBase          string                 `json:"rollBase,omitempty"`
	RollTotal         string                 `json:"rollTotal,omitempty"`
	Reads             []ActionTraceRead      `json:"reads,omitempty"`
	Effects           []ActionTraceEffect    `json:"effects,omitempty"`
	Skipped           []ActionTraceSkip      `json:"skipped,omitempty"`
	Changes           []ActionChange         `json:"changes,omitempty"`
	Variables         map[string]any         `json:"variables,omitempty"`
	Truncated         bool                   `json:"truncated,omitempty"`
}

// Steps are captured in completion order: dependencies before their consumers.
// Formulas refer to immutable compiled text and inputs are the actual values read.
type ActionTraceStep struct {
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	Formula   string            `json:"formula,omitempty"`
	Result    string            `json:"result,omitempty"`
	Inputs    map[string]string `json:"inputs,omitempty"`
	Dice      []dice.DiceGroup  `json:"dice,omitempty"`
	Checks    []string          `json:"checks,omitempty"`
	Before    string            `json:"before,omitempty"`
	Truncated bool              `json:"truncated,omitempty"`
}

func (s *ActionTraceStep) addInput(path string, value exprValue) {
	if privateFramePath(path) {
		return
	}
	if _, ok := s.Inputs[path]; ok {
		return
	}
	if len(s.Inputs) >= 24 {
		s.Truncated = true
		return
	}
	if s.Inputs == nil {
		s.Inputs = make(map[string]string)
	}
	s.Inputs[path] = traceScalar(value.scalar())
}

func (s *ActionTraceStep) addCheck(value string) {
	if len(s.Checks) >= 16 {
		s.Truncated = true
		return
	}
	s.Checks = append(s.Checks, value)
}

func (r *actionExecution) appendTraceStep(step ActionTraceStep) {
	t := r.result.Trace
	if t == nil {
		return
	}
	if len(t.Steps) >= 96 {
		t.Truncated = true
		return
	}
	t.Steps = append(t.Steps, step)
}

type ActionTraceOrigin struct {
	Path    string            `json:"path"`
	Name    string            `json:"name"`
	Initial string            `json:"initial,omitempty"`
	Current string            `json:"current"`
	Effects []statEffectTrace `json:"effects,omitempty"`
	Skipped []statEffectSkip  `json:"skipped,omitempty"`
}

type ActionTraceRead struct {
	Formula string             `json:"formula,omitempty"`
	Origin  *ActionTraceOrigin `json:"origin,omitempty"`
	Path    string             `json:"path"`
	Name    string             `json:"name,omitempty"`
	Value   string             `json:"value"`
	Initial string             `json:"initial,omitempty"`
	Effects []statEffectTrace  `json:"effects,omitempty"`
	Skipped []statEffectSkip   `json:"skipped,omitempty"`
}

type ActionTraceEffect struct {
	EffectID   string `json:"effectId"`
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName,omitempty"`
	Formula    string `json:"formula"`
	Before     string `json:"before"`
	After      string `json:"after"`
}

type ActionTraceSkip struct {
	EffectID string `json:"effectId"`
	Reason   string `json:"reason"`
}

const maxTraceReads = 24

const maxTraceEffects = 24

const maxTraceSkips = 24

func traceScalar(v any) string {
	s := fmt.Sprint(v)
	if len(s) > 128 {
		s = strings.ToValidUTF8(s[:128], "�")
	}
	return s
}

func traceStatName(path string, registry EffectiveRegistry) string {
	path = strings.TrimPrefix(strings.TrimPrefix(path, "target."), "actor.")
	if !strings.HasPrefix(path, "stat.") {
		return ""
	}
	id := strings.TrimPrefix(path, "stat.")
	if def, ok := registry.Stats[id]; ok {
		return def.Name
	}
	for len(id) > 0 {
		cut := strings.LastIndexByte(id, '.')
		if cut < 0 {
			break
		}
		id = id[:cut]
		if def, ok := registry.Stats[id]; ok {
			return def.Name + " · " + strings.TrimPrefix(path, "stat."+id+".")
		}
	}
	return ""
}

func traceItemName(instance CharacterInstance, registry EffectiveRegistry, grant EffectGrant) string {
	if !grant.Item {
		if strings.HasPrefix(grant.SourceID, "obstacle:") {
			return "Препятствие: " + grant.SourceID
		}
		if strings.HasPrefix(grant.SourceID, "area:") {
			return "Область: " + grant.SourceID
		}
		return "У персонажа"
	}
	for _, item := range effectiveCharacterConfig(instance, registry).Inventory {
		if item.ID == grant.SourceID {
			return inventoryItemName(registry.Objects, item)
		}
	}
	return grant.SourceID
}

func privateFramePath(path string) bool {
	return strings.HasPrefix(path, "param.") || strings.HasPrefix(path, "result.") && strings.Count(path, ".") > 1
}

func (r *actionExecution) appendTraceRead(path string, v exprValue) {
	// Frame input and named exports can include private details. Only
	// explicitly authored messages may expose these values to the audience.
	if privateFramePath(path) {
		return
	}
	t := r.result.Trace
	if t == nil {
		return
	}
	for _, existing := range t.Reads {
		if existing.Path == path {
			return
		}
	}
	if len(t.Reads) >= maxTraceReads {
		t.Truncated = true
		return
	}
	row := ActionTraceRead{Path: path, Name: traceStatName(path, r.registry), Value: traceScalar(v.scalar())}
	address := strings.TrimPrefix(path, "actor.")
	traces := r.statTraces
	if strings.HasPrefix(address, "target.") {
		address = strings.TrimPrefix(address, "target.")
		traces = r.targetStatTraces
	}
	if strings.HasPrefix(address, "stat.") {
		// Resolve nested derived values back to the owning stat. This
		// exposes, for example, the two ring contributions behind strength.bonus.
		id := strings.TrimPrefix(address, "stat.")
		for end := len(id); end > 0; {
			if def, exists := r.registry.Stats[id[:end]]; exists {
				parentPath := "stat." + id[:end]
				if address != parentPath {
					field := strings.TrimPrefix(address, parentPath+".")
					if def.V04 != nil {
						if raw, ok := def.V04.Values()[field].(map[string]any); ok {
							row.Formula, _ = raw["formula"].(string)
						}
					}
					if origin := traces[parentPath]; origin != nil {
						entry := &ActionTraceOrigin{Path: parentPath, Name: def.Name, Current: traceScalar(origin.Result)}
						if origin.Initial != nil {
							entry.Initial = traceScalar(origin.Initial)
						}
						for i, e := range origin.Effects {
							if i >= 8 {
								t.Truncated = true
								break
							}
							entry.Effects = append(entry.Effects, e)
						}
						for i, e := range origin.Skipped {
							if i >= 8 {
								t.Truncated = true
								break
							}
							entry.Skipped = append(entry.Skipped, e)
						}
						row.Origin = entry
					}
				}
				break
			}
			cut := strings.LastIndexByte(id[:end], '.')
			if cut < 0 {
				break
			}
			end = cut
		}
		if record := traces[address]; record != nil {
			if record.Initial != nil {
				row.Initial = traceScalar(record.Initial)
			}
			for i, e := range record.Skipped {
				if i >= 8 {
					t.Truncated = true
					break
				}
				row.Skipped = append(row.Skipped, e)
			}
			for i, e := range record.Effects {
				if i >= 8 {
					t.Truncated = true
					break
				}
				row.Effects = append(row.Effects, e)
			}
		}
	}
	t.Reads = append(t.Reads, row)
}

func (r *actionExecution) appendTraceEffect(effect *activeDefinition, grant EffectGrant, before, after exprValue) {
	t := r.result.Trace
	if t == nil {
		return
	}
	if len(t.Effects) >= maxTraceEffects {
		t.Truncated = true
		return
	}
	actor := r.session.CharacterInstances[r.result.Actor.CharacterID]
	r.appendTraceStep(ActionTraceStep{Kind: "effect", Name: effect.id, Formula: effect.formulaSource, Before: traceScalar(before.scalar()), Result: traceScalar(after.scalar())})
	t.Effects = append(t.Effects, ActionTraceEffect{EffectID: effect.id, SourceID: grant.SourceID, SourceName: traceItemName(actor, r.registry, grant), Formula: effect.formulaSource, Before: traceScalar(before.scalar()), After: traceScalar(after.scalar())})
}

func (r *actionExecution) appendTraceSkip(effect *activeDefinition, reason string) {
	t := r.result.Trace
	if t == nil {
		return
	}
	if len(t.Skipped) >= maxTraceSkips {
		t.Truncated = true
		return
	}
	r.appendTraceStep(ActionTraceStep{Kind: "skip", Name: effect.id, Result: reason})
	t.Skipped = append(t.Skipped, ActionTraceSkip{EffectID: effect.id, Reason: reason})
}
