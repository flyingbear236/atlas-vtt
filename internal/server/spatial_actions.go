package server

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

const maxSceneAreas = 64

const maxCampaignAreas = 256

const maxAreaRecipients = 128

const maxAreaWorldRadius = 1e8

type ActionMapPoint struct {
	FloorID string `json:"floorId"`
	geom.ScenePoint
}

type distancePlan struct {
	formula *Expression
	unit    string
}

type areaPlan struct {
	aura *auraRule
	AreaSpatial
	areaForm
	radius                      *distancePlan
	duration                    *Expression
	effectID, color             string
	tickAt                      string
	retainOnExit                bool
	visible, instant, immediate bool
}

type actionSpatialContext struct {
	scene     *Scene
	actor     Token
	point     ActionMapPoint
	hasPoint  bool
	carrierID string
}

func spatialUnit(unit string) float64 {
	switch unit {
	case "m":
		return 1
	case "cm":
		return .01
	case "ft":
		return .3048
	}
	return 0
}

func validateDistanceFormula(raw any) error {
	f, ok := raw.(map[string]any)
	if !ok || len(f) != 2 {
		return fmt.Errorf("distance requires formula and unit")
	}
	formula, ok := f["formula"].(string)
	unit, _ := f["unit"].(string)
	if !ok || strings.TrimSpace(formula) == "" || spatialUnit(unit) == 0 {
		return fmt.Errorf("distance requires expression and unit m, cm or ft")
	}
	return nil
}

func (s RulesetSnapshot) validateArea(raw any, selector string) error {
	f, ok := raw.(map[string]any)
	if !ok || selector != "select(point)" && (f["aura"] == nil || selector != "self" && selector != "select(character)") {
		return fmt.Errorf("Выберите точку для области, для ауры также можно выбрать себя или персонажа")
	}
	for k := range f {
		switch k {
		case "aura", "shape", "radius", "angle_deg", "width_m", "duration", "effect", "color", "visible", "mode", "grant", "tick_at", "retain_on_exit":
		default:
			if !areaSpatialField(k) {
				return fmt.Errorf("unknown area field %s", k)
			}
		}
	}
	spatial, err := readAreaSpatial(f)
	if err != nil {
		return err
	}
	if err = spatial.validate(s.Registry.Effects, true); err != nil {
		return err
	}
	form, err := readAreaForm(f)
	if err != nil {
		return err
	}
	if f["aura"] != nil && form.Shape != "" {
		return fmt.Errorf("Подвижная аура требует круг")
	}
	if err := validateDistanceFormula(f["radius"]); err != nil {
		return err
	}
	if v, ok := f["color"]; ok {
		c, ok := v.(string)
		if !ok || !validAreaColor(c) {
			return fmt.Errorf("invalid area color")
		}
	}
	if v, ok := f["visible"]; ok {
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("area.visible must be boolean")
		}
	}
	if v, ok := f["tick_at"]; ok && (!validEffectPhase(v) || f["mode"] == "instant") {
		return fmt.Errorf("area.tick_at requires a persistent area and immediate, turn_start or turn_end")
	}
	if v, ok := f["retain_on_exit"]; ok {
		if _, ok := v.(bool); !ok || f["mode"] == "instant" {
			return fmt.Errorf("retain_on_exit requires a persistent area and a boolean")
		}
	}
	if rule, err := readAuraRule(f); err != nil {
		return err
	} else if rule != nil {
		if f["mode"] != nil && f["mode"] != "persistent" || f["grant"] != nil {
			return fmt.Errorf("Ауре нужна длительная область")
		}
		if _, err := grantDurationExpression(f["duration"]); err != nil {
			return err
		}
		phase, _ := f["tick_at"].(string)
		retain, _ := f["retain_on_exit"].(bool)
		periodic := false
		if rule.Action != "" {
			if f["effect"] != nil {
				return fmt.Errorf("Укажите либо aura.action, либо area.effect")
			}
		} else {
			ref, _ := f["effect"].(string)
			if err := s.validateV04Reference("effect", ref); err != nil {
				return err
			}
			parts, _ := rulesource.ParsePath(ref)
			periodic = s.Registry.Effects[rulesource.Path(parts[1:])].Values()["kind"] == "periodic"
		}
		if err := rule.validate(spatial, retain, phase, periodic); err != nil {
			return err
		}
		if rule.Action != "" {
			return nil
		}
	}
	var ref string
	if f["mode"] == "instant" {
		if f["grant"] == nil && f["duration"] == nil {
			ref, _ = f["effect"].(string)
			if err := s.validateV04Reference("effect", ref); err != nil {
				return err
			}
			parts, _ := rulesource.ParsePath(ref)
			if !effectAllowsApplication(s.Registry.Effects[rulesource.Path(parts[1:])].Values(), "area") {
				return fmt.Errorf("effect %s does not allow area", ref)
			}
			if s.Registry.Effects[rulesource.Path(parts[1:])].Values()["kind"] != "periodic" {
				return fmt.Errorf("instant area.effect requires a periodic apply definition")
			}
			return nil
		}
		g, ok := f["grant"].(map[string]any)
		if !ok || len(g) != 2 || f["effect"] != nil || f["duration"] != nil {
			return fmt.Errorf("instant area requires either effect, or grant.effect and grant.duration")
		}
		ref, _ = g["effect"].(string)
		if _, err := grantDurationExpression(g["duration"]); err != nil {
			return err
		}
	} else {
		if f["mode"] != nil && f["mode"] != "persistent" || f["grant"] != nil {
			return fmt.Errorf("invalid area mode")
		}
		ref, _ = f["effect"].(string)
		if _, err := grantDurationExpression(f["duration"]); err != nil {
			return err
		}
	}
	if err := s.validateV04Reference("effect", ref); err != nil {
		return err
	}
	parts, _ := rulesource.ParsePath(ref)
	if !effectAllowsApplication(s.Registry.Effects[rulesource.Path(parts[1:])].Values(), "area") {
		return fmt.Errorf("effect %s does not allow area", ref)
	}
	if f["tick_at"] != nil {
		if s.Registry.Effects[rulesource.Path(parts[1:])].Values()["kind"] != "periodic" {
			return fmt.Errorf("area.tick_at requires a periodic effect")
		}
	}
	return nil
}

func deterministicSpatial(p *Expression) bool {
	return p != nil && !p.UsesRandom && !p.UsesOptionalTarget && !slices.Contains(p.Dependencies, "roll")
}

func compileDistance(f map[string]any, p *Expression) (*distancePlan, error) {
	if !deterministicSpatial(p) {
		return nil, fmt.Errorf("spatial distance must be deterministic and independent of target")
	}
	return &distancePlan{p, f["unit"].(string)}, nil
}

func compileArea(f map[string]any, programs map[string]*Expression, prefix string) (*areaPlan, error) {
	radius, err := compileDistance(f["radius"].(map[string]any), programs[prefix+"radius.formula"])
	if err != nil {
		return nil, err
	}
	a := &areaPlan{radius: radius, color: defaultAreaColor, visible: true, instant: f["mode"] == "instant"}
	a.areaForm, err = readAreaForm(f)
	if err != nil {
		return nil, err
	}
	a.aura, err = readAuraRule(f)
	if err != nil {
		return nil, err
	}
	a.AreaSpatial, err = readAreaSpatial(f)
	if err != nil {
		return nil, err
	}
	a.tickAt, _ = f["tick_at"].(string)
	a.retainOnExit, _ = f["retain_on_exit"].(bool)
	if c, ok := f["color"].(string); ok {
		a.color = c
	}
	if v, ok := f["visible"].(bool); ok {
		a.visible = v
	}
	ref, _ := f["effect"].(string)
	a.duration = programs[prefix+"duration"]
	if a.instant && f["grant"] == nil {
		parts, _ := rulesource.ParsePath(ref)
		a.effectID = rulesource.Path(parts[1:])
		a.immediate = true
		return a, nil
	}
	if a.instant {
		ref = f["grant"].(map[string]any)["effect"].(string)
		a.duration = programs[prefix+"grant.duration"]
	}
	if ref != "" {
		parts, _ := rulesource.ParsePath(ref)
		a.effectID = rulesource.Path(parts[1:])
	}
	if !deterministicSpatial(a.duration) {
		return nil, fmt.Errorf("area duration must be deterministic and independent of target")
	}
	return a, nil
}

func (d *distancePlan) meters(frame *ExpressionFrame) (float64, error) {
	v, err := frame.Evaluate(d.formula)
	if err != nil {
		return 0, err
	}
	if v.typ != exprNumber {
		return 0, fmt.Errorf("invalid spatial distance")
	}
	n, _ := v.num.Float64()
	n *= spatialUnit(d.unit)
	if n <= 0 || !maptools.RegionNumber(n) {
		return 0, fmt.Errorf("invalid spatial distance")
	}
	return n, nil
}

func (p compiledAction) spatial() bool {
	return p.areaCall != nil || p.hasAura || p.requiresLinkTokens() || p.rangeLimit != nil || (p.selector == "select(point)" || p.selector == "select(door)") ||
		p.spatialPolicy.enabled || p.spatialPolicy.category != "" || p.targetNeighbor != nil && !p.callOnly
}

func (p compiledAction) spatialIn(scene *Scene) bool {
	return p.movement != nil || p.spatial() || spatialSelector(p.selector) && scene != nil && (scene.ObstacleSettings.FieldOfView || !p.spatialPolicy.disabled && scene.ObstacleSettings.SpatialActions)
}

var errActionOutOfRange = errors.New("Цель вне дальности действия")

const actionRangeTolerance = 1e-9

func (r *actionExecution) checkSpatial(plan compiledAction, req ActionExecutionRequest) error {
	scene := r.session.Scenes[r.plan.SceneID]
	if r.offMap || !plan.spatialIn(scene) {
		if req.Point != nil {
			return fmt.Errorf("action does not select a point")
		}
		return nil
	}
	if (plan.areaCall != nil || plan.hasAura) && plan.selector == "self" {
		if scene.MapTools.Calibration.MetersPerUnit <= 0 {
			return fmt.Errorf("Масштаб сцены не задан")
		}
		return nil
	}
	if !r.spatial.hasPoint {
		return fmt.Errorf("Выберите цель на карте")
	}
	if plan.rangeLimit != nil || plan.selector == "select(point)" || plan.hasAura {
		d, ok := scene.MapTools.Calibration.DistanceMeters(geom.ScenePoint{X: r.spatial.actor.X, Y: r.spatial.actor.Y}, r.spatial.point.ScenePoint)
		if !ok {
			return fmt.Errorf("Масштаб сцены не задан")
		}
		if plan.rangeLimit != nil {
			limit, err := plan.rangeLimit.meters(r.frame)
			if err != nil {
				return err
			}
			if d > limit+actionRangeTolerance {
				return errActionOutOfRange
			}
		}
	}
	return nil
}

// Physical radius is independent of grid and camera. Each scene owns a bounded
// collection; source reads survive consumption of the inventory item.
type AreaEffect struct {
	Aura *auraBinding `json:"aura,omitempty"`
	AreaSpatial
	areaForm
	Heading          float64           `json:"heading,omitempty"`
	GeometryRevision uint64            `json:"geometryRevision,omitempty"`
	Manual           bool              `json:"manual,omitempty"`
	TickAt           string            `json:"tickAt,omitempty"`
	RetainOnExit     bool              `json:"retainOnExit,omitempty"`
	ID               string            `json:"id"`
	FloorID          string            `json:"floorId"`
	Center           geom.ScenePoint   `json:"center"`
	RadiusMeters     float64           `json:"radiusMeters"`
	EffectID         string            `json:"effectId"`
	ActionID         string            `json:"actionId,omitempty"`
	Source           ActionInstanceRef `json:"source"`
	SourceFields     capturedFields    `json:"sourceFields,omitempty"`
	RemainingMS      int64             `json:"remainingMs"`
	ProgressMS       int64             `json:"progressMs,omitempty"`
	Color            string            `json:"color"`
	Visible          bool              `json:"visible"`
	Paused           bool              `json:"paused,omitempty"`
	anchor           time.Time
}

func (a AreaEffect) radiusWorld(scene *Scene) float64 {
	return a.RadiusMeters / scene.MapTools.Calibration.MetersPerUnit
}

func (a AreaEffect) contains(scene *Scene, t Token, rules ...*board.CompiledObstaclePresets) bool {
	return tokenFloorID(scene, t) == a.FloorID && a.containsPoint(scene, geom.ScenePoint{X: t.X, Y: t.Y}, rules...)
}

func (a AreaEffect) containsPoint(scene *Scene, point geom.ScenePoint, rules ...*board.CompiledObstaclePresets) bool {
	if !a.footprint(scene).contains(point) {
		return false
	}
	var presets *board.CompiledObstaclePresets
	if len(rules) > 0 {
		presets = rules[0]
	}
	geometry := a.geometry(scene, presets)
	return !geometry.index.blocks(a.Center, point)
}

func (a AreaEffect) recipients(scene *Scene, rules ...*board.CompiledObstaclePresets) []string {
	return a.recipientsAt(scene, time.Time{}, rules...)
}

func (a AreaEffect) recipientsAt(scene *Scene, at time.Time, rules ...*board.CompiledObstaclePresets) []string {
	if a.Aura != nil {
		return a.auraRecipients()
	}
	var presets *board.CompiledObstaclePresets
	if len(rules) > 0 {
		presets = rules[0]
	}
	ids := map[string]bool{}
	_ = a.visitTokens(scene, at, presets, func(t Token) bool {
		ids[t.CharacterInstanceID] = true
		return len(ids) <= maxAreaRecipients
	})
	return defs.SortedIDs(ids)
}

func (a AreaEffect) visitTokens(scene *Scene, at time.Time, presets *board.CompiledObstaclePresets, visit func(Token) bool) error {
	r := a.extentWorld(scene)
	if !(r > 0 && r <= maxAreaWorldRadius) {
		return fmt.Errorf("Недопустимый размер области")
	}
	geometry := a.geometry(scene, presets)
	b := geometry.shape.bounds(r)
	for _, t := range scene.ensureRuntime().queryAt(SceneRegion{Left: b.MinX, Right: b.MaxX, Top: b.MinY, Bottom: b.MaxY}, at) {
		if t.CharacterInstanceID == "" || tokenFloorID(scene, t) != a.FloorID {
			continue
		}
		if geometry.contains(auraPoint(t)) && !visit(t) {
			break
		}
	}
	return nil
}

func captureAreaSource(frame *ExpressionFrame, def *compiledEffect) (capturedFields, error) {
	fields := capturedFields{}
	if def.periodic != nil {
		for _, key := range def.periodic.formula.Dependencies {
			if strings.HasPrefix(key, "source.") {
				path, _ := rulesource.ParsePath(key)
				raw, ok := expressionBinding(frame.Bindings, key, path)
				if !ok {
					return nil, fmt.Errorf("missing %s", key)
				}
				fields[key] = raw
			}
		}
	}
	return fields, nil
}

func (r *actionExecution) createArea(p *areaPlan, prefix string, grant *effectGrantPlan) error {
	carrierID := r.spatial.carrierID
	centerCharacterID := r.spatial.actor.CharacterInstanceID
	if carrierID != "" {
		centerCharacterID = r.refs["target"].CharacterID
	}
	if !r.spatial.hasPoint {
		if p.aura == nil {
			return fmt.Errorf("area requires map point")
		}
		actor := r.spatial.actor
		if actor.ID == "" || r.spatial.scene == nil {
			return fmt.Errorf("Для ауры выберите токен исполнителя")
		}
		carrierID = actor.ID
		r.spatial.point = ActionMapPoint{tokenFloorID(r.spatial.scene, actor), auraPoint(actor)}
	}
	scene := r.spatial.scene
	radius, err := p.radius.meters(r.frame)
	if err != nil {
		return err
	}
	if p.extent(radius)/scene.MapTools.Calibration.MetersPerUnit > maxAreaWorldRadius {
		return fmt.Errorf("Недопустимый размер области")
	}
	var ms int64
	if !p.immediate {
		value, err := r.frame.Evaluate(p.duration)
		if err != nil {
			return err
		}
		ms, err = durationMS(value)
		if err != nil {
			return err
		}
	}
	def := r.registry.mechanics.effects[p.effectID]
	if p.aura != nil && p.aura.Action != "" {
		def = &compiledEffect{}
	}
	if def == nil {
		return fmt.Errorf("unknown area effect")
	}
	if def.periodic == nil && (def.sourceScope || def.needsSource) {
		return fmt.Errorf("area modifiers cannot depend on inventory source")
	}
	fields, err := captureAreaSource(r.frame, def)
	if err != nil {
		return err
	}
	source := r.refs["actor"]
	if r.result.Source != nil {
		source = *r.result.Source
	}
	a := AreaEffect{ID: id(), ActionID: r.result.ActionID, FloorID: r.spatial.point.FloorID, Center: r.spatial.point.ScenePoint, RadiusMeters: radius, EffectID: p.effectID, Source: source, SourceFields: fields, RemainingMS: ms, Color: p.color, Visible: p.visible, TickAt: p.tickAt, RetainOnExit: p.retainOnExit}
	a.areaForm = p.areaForm
	if err := a.place(auraPoint(r.spatial.actor), &r.spatial.point); err != nil {
		return err
	}
	if p.immediate && def.periodic == nil {
		return fmt.Errorf("instant area.effect requires a periodic apply definition")
	}
	a.AreaSpatial = p.AreaSpatial
	if p.aura != nil {
		a.Aura = &auraBinding{auraRule: *p.aura, TokenID: carrierID, CharacterID: centerCharacterID}
		if carrierID == "" {
			a.Aura.PointPlayer = !r.session.auraNPC(r.spatial.actor)
			a.Aura.Controller = r.spatial.actor.ID
			if grant != nil && grant.group != "" {
				a.Aura.ParentID = r.effectCharacter(source.CharacterID).activeEffectParent(r.registry, source, grant.effectID)
				if a.Aura.ParentID == "" {
					return errEffectParentEnded
				}
			}
		}
	}
	recipients := a.recipients(scene, r.session.Ruleset.obstaclePlan)
	if len(recipients) > maxAreaRecipients {
		return fmt.Errorf("too many recipients in area")
	}
	for _, cid := range recipients {
		if !r.session.acceptsSpatial(scene, cid) {
			continue
		}
		if def.blockedBy != "" && r.session.CharacterInstances[cid].hasAddressedEffect(def.blockedBy, source) {
			continue
		}
		c := r.draft(cid)
		if c.ID == "" {
			continue
		}
		if def.periodic != nil && (p.immediate || a.immediate(def) || r.session.EffectTimeDisabled) {
			next, changes, err := periodicWriteWithParent(r.session, r.registry, c, a.timed(cid, -1), def.periodic, r)
			if err != nil {
				return err
			}
			r.plan.replacements[cid] = next
			for _, change := range changes {
				if r.plan.areaWrites == nil {
					r.plan.areaWrites = map[int]bool{}
				}
				r.plan.areaWrites[len(r.plan.Changes)] = true
				r.plan.Changes = append(r.plan.Changes, change)
			}
			r.plan.Operations = append(r.plan.Operations, ActionOperation{Kind: "areaApply", Instance: ActionInstanceRef{CharacterID: cid}, EffectID: a.EffectID})
			if p.instant {
				continue
			}
			c = next
		}
		if len(c.TimedEffects) >= maxTimedEffects {
			return fmt.Errorf("timed effect limit reached")
		}
		e := a.timed(cid, ms)
		if p.instant && r.session.EffectTimeDisabled {
			e.Permanent = true
			e.RemainingMS = 0
		}
		if !p.instant {
			e.AreaID = a.ID
			e.RemainingMS = -1
		}
		c.TimedEffects = append(c.TimedEffects, e)
		if r.plan.replacements == nil {
			r.plan.replacements = map[string]CharacterInstance{}
		}
		r.plan.replacements[cid] = c
		grantMS := ms
		if e.Permanent {
			grantMS = 0
		}
		r.plan.Operations = append(r.plan.Operations, ActionOperation{Kind: "areaGrant", Instance: ActionInstanceRef{CharacterID: cid}, EffectID: a.EffectID, TimedID: e.ID, DurationMS: grantMS})
	}
	if p.instant {
		r.plan.areaBursts = append(r.plan.areaBursts, a)
	}
	if !p.instant {
		total := len(r.plan.areas)
		for _, sc := range r.session.Scenes {
			total += len(sc.Areas)
		}
		if total >= maxCampaignAreas {
			return fmt.Errorf("campaign area limit reached")
		}
		if len(scene.Areas)+len(r.plan.areas) >= maxSceneAreas {
			return fmt.Errorf("area limit reached")
		}
		r.plan.areas = append(r.plan.areas, a)
		r.plan.Operations = append(r.plan.Operations, ActionOperation{Kind: "area", Instance: r.result.Actor, EffectID: a.EffectID, TimedID: a.ID, DurationMS: ms})
		shape := a.Shape
		if shape == "" {
			shape = "circle"
		}
		r.appendTraceStep(ActionTraceStep{Kind: "area", Name: prefix + "area", Result: shape})
	}
	// Public message deliberately contains neither coordinates nor hidden target IDs.
	message := "Создан эффект области."
	if p.immediate {
		message = "Мгновенное воздействие области применено."
	}
	r.result.Messages = append(r.result.Messages, message)
	r.result.messageTemplates = append(r.result.messageTemplates, &actionMessage{})
	return nil
}

func (a AreaEffect) immediate(d *compiledEffect) bool { return a.timedPhase(d, "immediate") }

func (a AreaEffect) timedPhase(d *compiledEffect, phase string) bool {
	if a.TickAt != "" {
		return a.TickAt == phase
	}
	if phase == "immediate" {
		return d.tickImmediate
	}
	return !d.tickImmediate && d.tickAtStart == (phase == "turn_start")
}

func (a AreaEffect) timed(cid string, ms int64) TimedEffect {
	return TimedEffect{ID: id(), EffectID: a.EffectID, Source: a.Source, Recipient: cid, RemainingMS: ms, SourceFields: a.SourceFields, TickAt: a.TickAt}
}

// The GM can place an area without an inventory provider. Required scalar
// source fields for periodic effects are explicitly supplied at placement.
type manualAreaRequest struct {
	Aura          *auraRule `json:"aura,omitempty"`
	AnchorTokenID string    `json:"anchorTokenId,omitempty"`
	AreaSpatial
	EffectID     string          `json:"effectId"`
	TickAt       string          `json:"tickAt,omitempty"`
	RetainOnExit bool            `json:"retainOnExit,omitempty"`
	FloorID      string          `json:"floorId"`
	Center       geom.ScenePoint `json:"center"`
	RadiusMeters float64         `json:"radiusMeters"`
	DurationMS   int64           `json:"durationMs"`
	Color        string          `json:"color"`
	Visible      bool            `json:"visible"`
	SourceFields capturedFields  `json:"sourceFields,omitempty"`
}

type manualAreaOption struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	SourceKeys []string           `json:"sourceKeys,omitempty"`
	Periodic   bool               `json:"periodic,omitempty"`
	Defaults   manualAreaDefaults `json:"defaults"`
}

func manualAreaEffectKeys(def *compiledEffect) ([]string, bool) {
	if def == nil || def.manualAreaBlocked || def.sourceScope || def.needsSource || def.periodic == nil && def.needsTarget {
		return nil, false
	}
	var keys []string
	if def.periodic != nil {
		for _, key := range def.periodic.formula.Dependencies {
			if strings.HasPrefix(key, "source.") {
				keys = append(keys, key)
			}
		}
	}
	return keys, true
}

func manualAreaOptions(ss *Session) []manualAreaOption {
	out := make([]manualAreaOption, 0)
	if ss.Ruleset.Registry.mechanics == nil {
		return out
	}
	for _, eid := range defs.SortedIDs(ss.Ruleset.Registry.Effects) {
		fields := ss.Ruleset.Registry.Effects[eid]
		if fields == nil {
			continue
		}
		keys, ok := manualAreaEffectKeys(ss.Ruleset.Registry.mechanics.effects[eid])
		if !ok {
			continue
		}
		name, _ := fields.Values()["name"].(string)
		if name == "" {
			name = eid
		}
		defaults, err := readManualAreaDefaults(fields.Values())
		if err != nil {
			continue
		}
		out = append(out, manualAreaOption{ID: eid, Name: name, SourceKeys: keys, Periodic: ss.Ruleset.Registry.mechanics.effects[eid].periodic != nil, Defaults: defaults})
	}
	return out
}

func (b *effectClockBatch) createManualArea(scene *Scene, req *manualAreaRequest, floor string, now time.Time) error {
	b.clockTime = now
	if req == nil || req.TickAt != "" && !validEffectPhase(req.TickAt) || req.FloorID != floor || scene.Floors[floor].ID == "" || !maptools.ValidMapPoint(req.Center) || !maptools.RegionNumber(req.RadiusMeters) || req.RadiusMeters <= 0 || req.DurationMS < -1 || req.DurationMS == 0 || req.DurationMS > maxTimedMS || !validAreaColor(req.Color) {
		return fmt.Errorf("Некорректные параметры области")
	}
	registry, err := b.areaRegistry()
	if err != nil {
		return err
	}
	if registry.mechanics == nil {
		return fmt.Errorf("Нет скомпилированного рулсета")
	}
	def := registry.mechanics.effects[req.EffectID]
	if err := req.AreaSpatial.validate(b.ss.Ruleset.Registry.Effects, true); err != nil {
		return err
	}
	if req.TickAt != "" && (def == nil || def.periodic == nil) {
		return fmt.Errorf("фаза требует периодического эффекта")
	}
	keys, ok := manualAreaEffectKeys(def)
	if !ok || len(req.SourceFields) != len(keys) {
		return fmt.Errorf("Эффект недоступен для области или отсутствуют параметры источника")
	}
	for _, key := range keys {
		raw, ok := req.SourceFields[key]
		if !ok {
			return fmt.Errorf("Отсутствует параметр %s", key)
		}
		if _, err := exprScalar(raw); err != nil {
			return err
		}
		if str, ok := raw.(string); ok && len(str) > 1024 {
			return fmt.Errorf("Слишком длинный параметр источника")
		}
	}
	total := 0
	for _, sc := range b.ss.Scenes {
		total += len(sc.Areas)
	}
	if total >= maxCampaignAreas || len(scene.Areas) >= maxSceneAreas {
		return fmt.Errorf("Превышен лимит областей")
	}
	a := AreaEffect{ID: id(), Manual: true, TickAt: req.TickAt, RetainOnExit: req.RetainOnExit, FloorID: floor, Center: req.Center, RadiusMeters: req.RadiusMeters, EffectID: req.EffectID, RemainingMS: req.DurationMS, Color: req.Color, Visible: req.Visible, SourceFields: req.SourceFields, anchor: now}
	a.AreaSpatial = req.AreaSpatial
	if req.Aura != nil {
		t, ok := scene.Tokens[req.AnchorTokenID]
		if !ok || tokenFloorID(scene, t) != floor || t.CharacterInstanceID == "" || req.Aura.Action != "" {
			return fmt.Errorf("Выберите токен персонажа на текущем этаже")
		}
		a.Aura = &auraBinding{auraRule: *req.Aura, TokenID: t.ID, CharacterID: t.CharacterInstanceID}
		a.Center = auraPoint(t)
		if err := a.validateAura(b.ss); err != nil {
			return err
		}
	}
	if !(a.radiusWorld(scene) > 0 && a.radiusWorld(scene) <= maxAreaWorldRadius) {
		return fmt.Errorf("Задайте масштаб сцены и допустимый радиус")
	}
	if len(a.recipients(scene, b.ss.Ruleset.obstaclePlan)) > maxAreaRecipients {
		return fmt.Errorf("Слишком много целей в области")
	}
	b.areaStage(scene, append(slices.Clone(scene.Areas), a))
	if err := b.reconcileEditedArea(scene, a, false); err != nil {
		return err
	}
	if scene.Areas[len(scene.Areas)-1].Paused {
		return fmt.Errorf("Превышен лимит активных эффектов")
	}
	return nil
}

func validateAreas(ss *Session) error {
	total := 0
	for _, scene := range ss.Scenes {
		total += len(scene.Areas)
		if len(scene.Areas) > maxSceneAreas || total > maxCampaignAreas {
			return fmt.Errorf("too many areas")
		}
		seen := map[string]bool{}
		for _, a := range scene.Areas {
			if err := a.validateAura(ss); err != nil {
				return err
			}
			if err := a.AreaSpatial.validate(ss.Ruleset.Registry.Effects, true); err != nil {
				return err
			}
			if a.TickAt != "" && !validEffectPhase(a.TickAt) || defs.ValidateID(a.ID) != nil || seen[a.ID] || scene.Floors[a.FloorID].ID == "" || !maptools.ValidMapPoint(a.Center) || !maptools.RegionNumber(a.RadiusMeters) || a.RadiusMeters <= 0 || !a.validShape() || !(a.extentWorld(scene) > 0 && a.extentWorld(scene) <= maxAreaWorldRadius) || a.Aura != nil && a.Shape != "" || (!a.Manual && defs.ValidateID(a.Source.CharacterID) != nil || a.Manual && (a.Source.CharacterID != "" || a.Source.ItemID != "")) || a.Source.ElementID != "" || (a.Source.ItemID != "" && defs.ValidateID(a.Source.ItemID) != nil) || !validAreaColor(a.Color) || a.RemainingMS == 0 || a.RemainingMS < -1 || a.RemainingMS > maxTimedMS || a.ProgressMS < 0 || a.ProgressMS >= 86400000 || (a.Aura == nil || a.Aura.Action == "") && ss.Ruleset.Registry.Effects[a.EffectID] == nil || len(a.SourceFields) > defs.MaxExpressionSteps {
				return fmt.Errorf("invalid area %s", a.ID)
			}
			if ss.Ruleset.Registry.mechanics != nil {
				if d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]; d != nil && !a.Paused && a.ProgressMS >= d.interval(ss.realInterval()) {
					return fmt.Errorf("invalid area phase %s", a.ID)
				}
			}
			seen[a.ID] = true
			for k, v := range a.SourceFields {
				if !strings.HasPrefix(k, "source.") {
					return fmt.Errorf("invalid area source field")
				}
				if _, err := exprScalar(v); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type areaView struct {
	Controller string `json:"controller,omitempty"`
	areaForm
	Heading       float64   `json:"heading,omitempty"`
	AnchorTokenID string    `json:"anchorTokenId,omitempty"`
	Aura          *auraRule `json:"aura,omitempty"`
	spatialPreview
	ActionHint       *publicActionPolicy `json:"actionHint,omitempty"`
	ReuseContour     bool                `json:"reuseContour,omitempty"`
	GeometryRevision uint64              `json:"geometryRevision,omitempty"`
	Contour          []geom.ScenePoint   `json:"contour,omitempty"`
	Spatial          *AreaSpatial        `json:"spatial,omitempty"`
	ID               string              `json:"id"`
	FloorID          string              `json:"floorId"`
	Center           geom.ScenePoint     `json:"center"`
	RadiusMeters     float64             `json:"radiusMeters"`
	Color            string              `json:"color"`
	Visible          bool                `json:"visible"`
	RemainingMS      int64               `json:"remainingMs"`
	EffectID         string              `json:"effectId,omitempty"`
	Paused           bool                `json:"paused,omitempty"`
	ActionID         string              `json:"actionId,omitempty"`
	Inspection       *areaInspection     `json:"inspection,omitempty"`
}

type areaInspection struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Targets      []string `json:"targets"`
	Formula      string   `json:"formula"`
	When         string   `json:"when,omitempty"`
	Phase        string   `json:"phase"`
	Retain       bool     `json:"retain"`
	IntervalMS   int64    `json:"intervalMs,omitempty"`
	TimeDisabled bool     `json:"timeDisabled,omitempty"`
}

func inspectArea(ss *Session, a AreaEffect) *areaInspection {
	fields := ss.Ruleset.Registry.Effects[a.EffectID]
	if fields == nil || ss.Ruleset.Registry.mechanics == nil {
		return nil
	}
	def := ss.Ruleset.Registry.mechanics.effects[a.EffectID]
	if def == nil {
		return nil
	}
	name, _ := fields.Values()["name"].(string)
	if name == "" {
		name = a.EffectID
	}
	v := &areaInspection{Name: name, Retain: a.RetainOnExit, TimeDisabled: ss.EffectTimeDisabled}
	if def.periodic != nil {
		v.Kind = "periodic"
		v.Targets = []string{rulesource.Path(def.periodic.path)}
		apply, _ := fields.Values()["apply"].(map[string]any)
		v.Formula, _ = apply["formula"].(string)
		for _, phase := range []string{"immediate", "turn_start", "turn_end"} {
			if a.timedPhase(def, phase) {
				v.Phase = phase
				break
			}
		}
		if v.Phase != "immediate" {
			v.IntervalMS = def.interval(ss.realInterval())
		}
	} else {
		v.Kind = "modifier"
		v.Targets = def.targets
		v.Formula = def.formulaSource
		v.Phase = "membership"
		v.When, _ = fields.Values()["when"].(string)
	}
	return v
}

func areaVisibleToPlayer(ss *Session, scene *Scene, a AreaEffect, floor string, region *SceneRegion, v *peerVision) bool {
	if !a.Visible || a.FloorID != floor {
		return false
	}
	r := a.extentWorld(scene)
	if region != nil && (a.Center.X+r < region.Left || a.Center.X-r > region.Right || a.Center.Y+r < region.Top || a.Center.Y-r > region.Bottom) {
		return false
	}
	return v == nil || areaInVision(scene, a, v, ss.Ruleset.obstaclePlan)
}

func projectAreas(ss *Session, scene *Scene, player bool, floor string, region *SceneRegion, views ...*peerVision) []areaView {
	var view *peerVision
	if len(views) > 0 {
		view = views[0]
	}
	return areasForPeer(ss, scene, player, floor, region, view, nil)
}

func areasForPeer(ss *Session, scene *Scene, player bool, floor string, region *SceneRegion, view *peerVision, p *peer) []areaView {
	out := []areaView{}
	now := time.Now()
	for _, a := range scene.Areas {
		if a.Aura != nil {
			t, ok := a.auraSourceAt(scene, now)
			if !ok {
				continue
			}
			a.Center, a.FloorID = auraPoint(t), tokenFloorID(scene, t)
			if player {
				if a.Paused || !a.Aura.active(ss.CombatSceneID == scene.ID) {
					continue
				}
				if a.Aura.TokenID == "" {
					if !areaVisibleToPlayer(ss, scene, a, floor, region, view) {
						continue
					}
				} else if !a.Visible || a.FloorID != floor || t.Hidden || t.Opacity <= 0 || !view.seesToken(scene, t, false) ||
					!renderAllowsToken(scene.Floors[a.FloorID], t) || region != nil && !tokenIntersectsRegion(t, *region) {
					continue
				}
			}
		} else if player && !areaVisibleToPlayer(ss, scene, a, floor, region, view) {
			continue
		}
		v := areaView{areaForm: a.areaForm, Heading: a.Heading, ID: a.ID, FloorID: a.FloorID, Center: a.Center, RadiusMeters: a.RadiusMeters, Color: a.Color, Visible: a.Visible, RemainingMS: a.RemainingMS}
		if a.Aura != nil {
			v.AnchorTokenID = a.Aura.TokenID
			v.Paused = a.Paused || !a.Aura.active(ss.CombatSceneID == scene.ID)
			if !player {
				v.Aura = &a.Aura.auraRule
			}
			if a.Aura.Controller != "" && ss.Ruleset.actionPlans[a.ActionID].controlledArea {
				t := scene.Tokens[a.Aura.Controller]
				if t.ID != "" && t.CharacterInstanceID == a.Source.CharacterID && (!player || p != nil && peerCanControlToken(p, t) && tokenVisibleToPeer(p, t) && tokenInVision(p, scene, view, t) && t.FloorID == floor) {
					v.Controller, v.ActionID, v.GeometryRevision = t.ID, a.ActionID, a.GeometryRevision
				}
			}
		}
		if !player || a.PublicPreview {
			if def := ss.Ruleset.Registry.Effects[a.EffectID]; def != nil {
				v.Name, _ = def.Values()["name"].(string)
				if player && (def.Values()["preview_text"] == "???" || a.CrossingEffects != nil && slices.ContainsFunc(*a.CrossingEffects, func(r board.CrossingEffect) bool {
					return r.Effect == a.EffectID && r.PreviewText == "???"
				})) {
					v.Name = ""
				}
			}
			if !player && a.Aura != nil && v.Name == "" {
				v.Name = ss.Ruleset.Registry.Actions[a.ActionID].Name
			}
			if a.Aura == nil && !a.Paused {
				v.spatialPreview = ss.spatialPreview(v.Name, a.CrossingEffects, a.ActorEffects, a.TargetEffects, true, scene.ObstacleSettings.SpatialActions, player)
				// Explicit entry rules describe the crossing. Otherwise show
				// the area's own effect when entering its footprint.
				if len(v.Move) == 0 {
					duration := a.RemainingMS
					if duration > 0 {
						duration = (duration + 999) / 1000
					}
					own := ss.previewEffect(a.EffectID, "", "", &duration, player)
					own.Membership = true
					v.Move = []effectPreview{own}
				}
			}
		}
		if v.Name == "" {
			v.Name = "Область"
		}
		if a.Aura == nil && player && a.PublicPreview && !a.Paused && scene.ObstacleSettings.SpatialActions {
			hint := actionHintPolicy(a.Actions, a.ActorEffects, a.TargetEffects, a.Category)
			hint.addCrossing(a.CrossingEffects)
			v.ActionHint = &hint
		}
		if a.Aura == nil {
			g := a.geometry(scene, ss.Ruleset.obstaclePlan)
			v.Contour = g.contour
			if len(v.Contour) == 0 && a.Shape != "" {
				v.Contour = g.shape.contour(a.extentWorld(scene))
			}
		} else if v.Name == "Область" {
			v.Name = "Аура"
		}
		// Disabling countdowns still permits immediate entry and crossing
		// effects. Paused areas are excluded entirely from client traces.
		v.Paused = v.Paused || a.Paused || ss.sceneMode(scene.ID) == frozenTime
		if !player {
			v.GeometryRevision = a.GeometryRevision
			v.Spatial = &a.AreaSpatial
			v.EffectID = a.EffectID
			v.ActionID = a.ActionID
			v.Inspection = inspectArea(ss, a)
		}
		out = append(out, v)
	}
	return out
}

func trackAreaContours(p *peer, areas []areaView, reuse bool) []areaView {
	if p == nil {
		return areas
	}
	var next map[string]*geom.ScenePoint
	p.areaArtwork = nil
	for i := range areas {
		a := &areas[i]
		p.areaArtwork.add(a.spatialPreview)
		if len(a.Contour) == 0 {
			continue
		}
		if next == nil {
			next = make(map[string]*geom.ScenePoint, len(areas))
		}
		first := &a.Contour[0]
		next[a.ID] = first
		if reuse && p.areaContours[a.ID] == first {
			a.Contour = nil
			a.ReuseContour = true
		}
	}
	p.areaContours = next
	return areas
}

func (s *RulesetSnapshot) areaPlayerWriteAllowed(apply *actionApply) bool {
	p := apply.path
	return len(p) >= 4 && p[0] == "target" && p[1] == "stat" && p[len(p)-1] == "current" && s.Registry.Stats[rulesource.Path(p[2:len(p)-1])].IsResource()
}

func (a actionAudience) seesTargetToken(t Token) bool {
	if !sceneVisible(a.scene, a.peer.member) || !tokenVisibleToPeer(a.peer, t) || t.Opacity <= 0 || tokenFloorID(a.scene, t) != currentFloorForPeer(a.peer, a.scene) {
		return false
	}
	if peerUsesPlayerProjection(a.peer) && !renderAllowsToken(a.scene.Floors[tokenFloorID(a.scene, t)], t) {
		return false
	}
	return a.seesActionToken(t, false)
}

func (a actionAudience) validateSpatialRequest(req ActionExecutionRequest) error {
	plan := a.session.Ruleset.actionPlans[req.ActionID]
	if a.scene == nil {
		return fmt.Errorf("Сцена недоступна")
	}
	if actionOffMap(a.session, a.scene, plan, req) {
		return nil
	}
	if req.ActorTokenID != "" || plan.spatialIn(a.scene) {
		t, ok := a.scene.Tokens[req.ActorTokenID]
		if !ok || t.CharacterInstanceID != req.CharacterID || !peerCanControlToken(a.peer, t) || !tokenVisibleToPeer(a.peer, t) {
			return fmt.Errorf("Токен исполнителя недоступен")
		}
		if plan.spatialIn(a.scene) && tokenFloorID(a.scene, t) != currentFloorForPeer(a.peer, a.scene) {
			return fmt.Errorf("Выберите токен исполнителя на текущем этаже")
		}
	}
	if req.TargetTokenID != "" {
		t := a.scene.tokenAt(req.TargetTokenID, a.at)
		if t.ID == "" || req.Target == nil || t.CharacterInstanceID != req.Target.CharacterID || !(a.includesAreaTarget(req.Target) && t.ID == a.areaTarget.Token) && !a.seesTargetToken(t) {
			return fmt.Errorf("Токен цели недоступен")
		}
	}
	if req.Point != nil {
		p := req.Point
		if plan.selector != "select(point)" && !plan.movement.selectsDestination() || p.FloorID != currentFloorForPeer(a.peer, a.scene) || !maptools.ValidMapPoint(p.ScenePoint) {
			return fmt.Errorf("Точка недоступна")
		}
		if !plan.aimsArea && !a.vision.seesPoint(p.FloorID, p.ScenePoint) {
			return fmt.Errorf("Точка недоступна")
		}
		if peerUsesPlayerProjection(a.peer) {
			if !renderAllowsPoint(a.scene.Floors[p.FloorID], p.ScenePoint) {
				return fmt.Errorf("Точка недоступна")
			}
			if v := a.peer.region; v != nil && (p.X < v.Left || p.X > v.Right || p.Y < v.Top || p.Y > v.Bottom) {
				return fmt.Errorf("Точка недоступна")
			}
		}
	}
	return nil
}

func (s *Server) publishAreaState(ss *Session, scene *Scene, presentation ...*actionJournalEntry) {
	s.publishVisionChanges(ss, scene)
	for p := range s.peers {
		if p.session == ss.ID && p.sceneID == scene.ID && sceneVisible(scene, p.member) && (!p.playerPreview || scene.Published) {
			s.sendAreaState(ss, scene, p, presentation...)
		}
	}
}

func (s *Server) sendAreaState(ss *Session, scene *Scene, p *peer, presentation ...*actionJournalEntry) {
	floor := currentFloorForPeer(p, scene)
	areas := areasForPeer(ss, scene, peerUsesPlayerProjection(p), floor, p.region, visionForPeer(ss, scene, p, floor), p)
	movementAreas := projectMovementAreas(ss, scene, floor, p.region, peerUsesPlayerProjection(p), areas)
	message := map[string]any{"type": "areaState", "sceneId": scene.ID, "areas": trackAreaContours(p, areas, true), "movementAreas": movementAreas}
	if len(presentation) != 0 {
		if id := audienceForAction(ss, p).presentationID(presentation[0]); id != "" {
			message["executionId"] = id
		}
	}
	s.send(p, message)
}
