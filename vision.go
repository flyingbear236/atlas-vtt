package main

import (
	"fmt"
	"math"
	"slices"
	"time"
)

const (
	defaultVisionMeters  = 24.0
	maxVisionWorldRadius = 2e6
	visionSelected       = "selected"
	visionUnion          = "union"
	visionFull           = "full"
	visionNone           = "none"
)

type rulesetVision struct {
	angle, distance string
	unit            float64
}

func compileRulesetVision(stats map[string]StatDefinition) (rulesetVision, error) {
	var out rulesetVision
	for _, id := range sortedDefinitionIDs(stats) {
		stat := stats[id]
		if stat.V04 == nil {
			continue
		}
		if stat.V04.values["vision"] == nil {
			if stat.V04.values["vision_unit"] != nil {
				return out, fmt.Errorf("stat.%s: vision_unit requires a vision range", id)
			}
			continue
		}
		if stat.Type != "" && stat.Type != StatTypeInteger && stat.Type != StatTypeNumber {
			return out, fmt.Errorf("stat.%s: vision requires a numeric stat", id)
		}
		switch stat.V04.values["vision"] {
		case "angle":
			if out.angle != "" || stat.V04.values["vision_unit"] != nil {
				return out, fmt.Errorf("stat.%s: invalid vision angle definition", id)
			}
			out.angle = id
		case "range":
			if out.distance != "" {
				return out, fmt.Errorf("stat.%s: duplicate vision range", id)
			}
			out.distance, out.unit = id, 1
			if raw, exists := stat.V04.values["vision_unit"]; exists {
				unit, _ := raw.(string)
				out.unit = spatialUnit(unit)
				if out.unit == 0 {
					return out, fmt.Errorf("stat.%s: vision_unit must be m, cm or ft", id)
				}
			}
		default:
			return out, fmt.Errorf("stat.%s: vision must be angle or range", id)
		}
	}
	return out, nil
}

type visionLens struct{ angle, meters float64 }

func resolveVisionLens(ss *Session, cid string) visionLens {
	lens := visionLens{360, defaultVisionMeters}
	override := visionVisualSettings(ss).AngleOverride
	if override > 0 {
		lens.angle = float64(override)
	}
	config := ss.Ruleset.vision
	if (config.angle == "" || override > 0) && config.distance == "" {
		return lens
	}
	registry, err := rollRegistry(ss)
	if err != nil {
		return visionLens{}
	}
	c, err := characterStatsForRegistry(ss.CharacterInstances[cid], registry)
	if err != nil {
		return visionLens{}
	}
	number := func(id string) float64 {
		if value, err := exprScalar(c.StatValues["stat."+id]); err == nil && value.typ == exprNumber {
			n, _ := value.num.Float64()
			if regionNumber(n) {
				return n
			}
		}
		return 0
	}
	if config.angle != "" && override == 0 {
		lens.angle = min(360, max(0, number(config.angle)))
	}
	if config.distance != "" {
		lens.meters = max(0, number(config.distance)*config.unit)
	}
	return lens
}

type visionEyeKey struct {
	floorID, characterID string
	center               ScenePoint
	lens                 visionLens
	heading, scale       float64
	opacity              *cachedOpacityGeometry
	budget               int
	shape                visionShapeConfig
}

type visionEye struct {
	key                  visionEyeKey
	radius, angle, start float64
	contour              []ScenePoint
	shape                visionShape
}

func makeVisionEye(ss *Session, scene *Scene, token Token, lens visionLens, opacity *cachedOpacityGeometry, budget int) *visionEye {
	key := visionEyeKey{tokenFloorID(scene, token), token.CharacterInstanceID, ScenePoint{token.X, token.Y}, lens, token.LookAngle, scene.MapTools.Calibration.MetersPerUnit, opacity, budget, visionVisualSettings(ss).shapeConfig().world(token.Size)}
	result := &visionEye{key: key, angle: lens.angle * math.Pi / 180}
	result.shape = newVisionShape(key.shape, result.angle)
	if key.scale <= 0 || lens.meters <= 0 || lens.angle <= 0 {
		return result
	}
	for _, a := range scene.Areas {
		if a.FloorID == key.floorID && a.BlocksVision && !a.Paused && a.containsPoint(scene, key.center, ss.Ruleset.obstaclePlan) {
			return result
		}
	}
	result.radius = min(maxVisionWorldRadius, lens.meters/key.scale)
	result.start = key.heading*math.Pi/180 - result.angle/2
	if result.shape.mode == 1 {
		result.contour = boundedRadialContour(key.center, result.radius, result.start, result.angle, budget, &opacity.floor.vision, &opacity.index)
	} else {
		span := result.shape.span()
		result.contour = shapedRadialContour(key.center, result.radius, key.heading*math.Pi/180-span/2, span, budget, &result.shape, &opacity.floor.vision, &opacity.index)
	}
	return result
}

func (e *visionEye) sees(point ScenePoint) bool {
	if e.radius <= 0 {
		return false
	}
	center := e.key.center
	dx, dy := point.X-center.X, point.Y-center.Y
	if dx*dx+dy*dy > e.radius*e.radius {
		return false
	}
	if (dx != 0 || dy != 0) && e.angle < fullCircle {
		u := math.Abs(wrapAngle(math.Atan2(dy, dx)-e.start-e.angle/2+math.Pi) - math.Pi)
		limit := e.shape.limit(u, e.radius)
		if dx*dx+dy*dy > limit*limit {
			return false
		}
	}
	o := e.key.opacity
	return !o.floor.vision.blocks(center, point) && !o.index.blocks(center, point)
}

type peerVision struct {
	scene                               *Scene
	floorID, mode                       string
	ids                                 []string
	eyes                                []*visionEye
	masks                               [][]ScenePoint
	angles                              map[string]float64
	lenses                              map[string]visionLens
	characterRevision, registryRevision uint64
	angleOverride                       int
	shapeConfig                         visionShapeConfig
	buildMs                             float64
}

// The local renderer may predict the pose of an already authorized observer.
// This metadata never grants access to additional scene entities.
type visionPredictionEye struct {
	ID          string     `json:"id"`
	Center      ScenePoint `json:"center"`
	Radius      float64    `json:"radius"`
	Angle       float64    `json:"angle"`
	Heading     float64    `json:"heading"`
	ShapeMode   int        `json:"shapeMode"`
	NearRadius  float64    `json:"nearRadius"`
	ShapeOffset float64    `json:"shapeOffset"`
}

type visionPredictionGeometry struct {
	Edges    []obstacleEdge `json:"edges"`
	Directed [][5]float64   `json:"directed,omitempty"`
	Smoke    [][]ScenePoint `json:"smoke"`
}

type visionPresentation struct {
	PredictionEyes           []visionPredictionEye     `json:"predictionEyes,omitempty"`
	PredictionGeometry       *visionPredictionGeometry `json:"predictionGeometry,omitempty"`
	PredictionGeometryPublic bool                      `json:"predictionGeometryPublic,omitempty"`
	ReusePredictionGeometry  bool                      `json:"reusePredictionGeometry,omitempty"`
	Mode                     string                    `json:"mode"`
	FloorID                  string                    `json:"floorId"`
	Masks                    [][]ScenePoint            `json:"masks"`
	HideOutsideVision        bool                      `json:"hideOutsideVision,omitempty"`
	ReuseMasks               bool                      `json:"reuseMasks,omitempty"`
	MaskChanges              map[int][]ScenePoint      `json:"maskChanges,omitempty"`
	Angles                   map[string]float64        `json:"angles,omitempty"`
	NoObserver               bool                      `json:"noObserver,omitempty"`
	ObserverCenters          map[string]ScenePoint     `json:"observerCenters,omitempty"`
}

func (v *peerVision) presentation() visionPresentation {
	var centers map[string]ScenePoint
	var eyes []visionPredictionEye
	if len(v.eyes) > 0 {
		centers = make(map[string]ScenePoint, len(v.eyes))
		for i, eye := range v.eyes {
			centers[v.ids[i]] = eye.key.center
			radius := 0.0
			if eye.key.scale > 0 {
				radius = min(maxVisionWorldRadius, eye.key.lens.meters/eye.key.scale)
			}
			eyes = append(eyes, visionPredictionEye{v.ids[i], eye.key.center, radius, eye.key.lens.angle, eye.key.heading, eye.key.shape.mode, eye.key.shape.near, eye.key.shape.offset})
		}
	}
	return visionPresentation{
		ObserverCenters: centers, PredictionEyes: eyes,
		Mode: v.mode, FloorID: v.floorID, Masks: v.masks, Angles: v.angles,
		HideOutsideVision: v.scene.ObstacleSettings.HideOutsideVision,
		NoObserver:        len(v.eyes) == 0 && v.mode != visionNone && v.mode != visionFull,
	}
}

func (v *peerVision) seesPoint(floor string, p ScenePoint) bool {
	if v == nil || v.mode == visionFull {
		return true
	}
	if floor != v.floorID {
		return false
	}
	for _, eye := range v.eyes {
		if eye.sees(p) {
			return true
		}
	}
	return false
}

func (v *peerVision) seesToken(scene *Scene, t Token, keepOwned bool) bool {
	if v == nil || v.mode == visionFull {
		return true
	}
	floor := tokenFloorID(scene, t)
	if floor != v.floorID {
		return false
	}
	if keepOwned || slices.Contains(v.ids, t.ID) {
		return true
	}
	if t.Opacity <= 0 {
		return false
	}
	point := ScenePoint{t.X, t.Y}
	for _, eye := range v.eyes {
		if eye.sees(point) && !eye.key.opacity.floor.tokenVision.blocks(eye.key.center, point) {
			return true
		}
	}
	return false
}

func (v *peerVision) seesElement(e SceneElement) bool {
	return v.seesPoint(e.FloorID, ScenePoint{e.Transform.X + e.Transform.Width/2, e.Transform.Y + e.Transform.Height/2})
}

func areaInVision(scene *Scene, a AreaEffect, v *peerVision, presets *compiledObstaclePresets) bool {
	if v.seesPoint(a.FloorID, a.Center) {
		return true
	}
	if a.FloorID != v.floorID {
		return false
	}
	shape := a.geometry(scene, presets).contour
	r := a.radiusWorld(scene)
	for _, eye := range v.eyes {
		p := eye.key.center
		if eye.radius <= 0 || math.Hypot(p.X-a.Center.X, p.Y-a.Center.Y) > r+eye.radius {
			continue
		}
		if a.containsPoint(scene, p, presets) {
			return true
		}
		if len(shape) == 0 {
			d := math.Hypot(p.X-a.Center.X, p.Y-a.Center.Y)
			if d > 0 && eye.sees(interpolatePoint(a.Center, p, min(1, (r+1e-4)/d))) {
				return true
			}
		} else {
			for _, q := range shape {
				d := math.Hypot(p.X-q.X, p.Y-q.Y)
				if d > 0 && eye.sees(interpolatePoint(q, p, min(1, 1e-4/d))) {
					return true
				}
			}
		}
	}
	return false
}

func peerVisionMode(p *peer) string {
	if !memberIsGM(p.member) {
		if p.visionMode == visionUnion {
			return visionUnion
		}
		return visionSelected
	}
	if p.playerPreview {
		return visionSelected
	}
	if p.visionMode == visionSelected || p.visionMode == visionNone {
		return p.visionMode
	}
	return visionFull
}

func visionOwnToken(p *peer, t Token) bool {
	if p == nil || p.member == nil || t.Hidden {
		return false
	}
	if memberIsGM(p.member) {
		return p.playerPreview && p.activeTokenID == t.ID
	}
	return tokenOwnedBy(t, p.member.ID)
}

func visionForPeer(ss *Session, scene *Scene, p *peer, floorID string) *peerVision {
	if scene == nil || !scene.ObstacleSettings.FieldOfView || p == nil || p.member == nil {
		return nil
	}
	started := time.Now()
	mode := peerVisionMode(p)
	var ids []string
	switch mode {
	case visionUnion:
		for id := range scene.ensureRuntime().ownedTokens[p.member.ID] {
			t := scene.Tokens[id]
			if !t.Hidden && tokenFloorID(scene, t) == floorID {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
	case visionSelected:
		id := p.activeTokenID
		t := scene.Tokens[id]
		if t.ID != "" && tokenFloorID(scene, t) == floorID && (memberIsGM(p.member) && !p.playerPreview || visionOwnToken(p, t)) {
			ids = append(ids, id)
		}
	}
	old := p.vision
	if old != nil && old.scene != scene {
		old = nil
	}
	var opacity *cachedOpacityGeometry
	budget := max(12, min(maxRadialSamples, 65536/max(1, len(ids))))
	if len(ids) > 0 {
		opacity = scene.opacityGeometry(floorID, ss.Ruleset.obstaclePlan)
	}
	scale := scene.MapTools.Calibration.MetersPerUnit
	visual := visionVisualSettings(ss)
	angleOverride := visual.AngleOverride
	shapeConfig := visual.shapeConfig()
	if old != nil && old.floorID == floorID && old.mode == mode && old.characterRevision == ss.CharacterRevision &&
		old.registryRevision == ss.RegistryRevision && old.angleOverride == angleOverride && old.shapeConfig == shapeConfig && slices.Equal(old.ids, ids) {
		same := true
		for i, id := range ids {
			t := scene.Tokens[id]
			key := old.eyes[i].key
			if key.center != (ScenePoint{t.X, t.Y}) || key.heading != t.LookAngle || key.characterID != t.CharacterInstanceID ||
				key.scale != scale || key.opacity != opacity || key.shape != shapeConfig.world(t.Size) {
				same = false
				break
			}
		}
		if same {
			return old
		}
	}
	next := &peerVision{scene: scene, floorID: floorID, mode: mode, ids: ids, characterRevision: ss.CharacterRevision, registryRevision: ss.RegistryRevision, angleOverride: angleOverride, shapeConfig: shapeConfig}
	if len(ids) > 0 {
		next.lenses = make(map[string]visionLens, len(ids))
	}
	for _, id := range ids {
		t := scene.Tokens[id]
		lens, cached := visionLens{}, false
		if old != nil && old.characterRevision == ss.CharacterRevision && old.registryRevision == ss.RegistryRevision && old.angleOverride == angleOverride {
			lens, cached = old.lenses[t.CharacterInstanceID]
		}
		if !cached {
			lens = resolveVisionLens(ss, t.CharacterInstanceID)
		}
		next.lenses[t.CharacterInstanceID] = lens
		var eye *visionEye
		if old != nil && old.floorID == floorID {
			index, ok := slices.BinarySearch(old.ids, id)
			if ok {
				candidate := old.eyes[index]
				key := candidate.key
				if key.characterID == t.CharacterInstanceID && key.center == (ScenePoint{t.X, t.Y}) && key.heading == t.LookAngle &&
					key.scale == scene.MapTools.Calibration.MetersPerUnit && key.lens == lens && key.opacity == opacity && key.budget == budget && key.shape == shapeConfig.world(t.Size) {
					eye = candidate
				}
			}
		}
		if eye == nil {
			eye = makeVisionEye(ss, scene, t, lens, opacity, budget)
		}
		next.eyes = append(next.eyes, eye)
		next.masks = append(next.masks, eye.contour)
	}
	if old != nil && old.floorID == floorID && old.mode == mode && slices.Equal(old.ids, ids) && slices.Equal(old.eyes, next.eyes) {
		old.lenses = next.lenses
		old.characterRevision, old.registryRevision, old.angleOverride, old.shapeConfig = ss.CharacterRevision, ss.RegistryRevision, angleOverride, shapeConfig
		return old
	}
	next.buildMs = float64(time.Since(started).Microseconds()) / 1000
	p.vision = next
	return next
}

func decorateVisionAngles(ss *Session, p *peer, v *peerVision, tokens map[string]Token) visionPresentation {
	result := v.presentation()
	// The public map geometry is a presentation resource, never an entity
	// projection or authorization. Keep Player View identical to players.
	// Secret occluders and explicitly strict scenes use the original clipping
	// policy. Never serialize an incomplete set of blockers as a whole floor.
	if len(v.eyes) > 0 {
		opacity := v.eyes[0].key.opacity
		if memberIsGM(p.member) && !p.playerPreview {
			result.PredictionGeometry = opacity.prediction
		} else if !v.scene.ObstacleSettings.StrictVisionPrediction && opacity.publicPrediction && opacity.prediction != nil {
			result.PredictionGeometry = opacity.prediction
			result.PredictionGeometryPublic = true
		}
	}
	if v.mode == visionNone {
		return result
	}
	for id, t := range tokens {
		if !(visionOwnToken(p, t) || memberIsGM(p.member) && !p.playerPreview && p.activeTokenID == id) {
			continue
		}
		lens, ok := v.lenses[t.CharacterInstanceID]
		if !ok {
			lens = resolveVisionLens(ss, t.CharacterInstanceID)
		}
		if lens.angle < 360 {
			if result.Angles == nil {
				result.Angles = map[string]float64{}
			}
			result.Angles[id] = lens.angle
		}
	}
	return result
}

func viewerCanSeeToken(ss *Session, scene *Scene, p *peer, t Token, own bool) bool {
	if !tokenVisibleToPeer(p, t) {
		return false
	}
	if !peerUsesPlayerProjection(p) {
		return true
	}
	v := visionForPeer(ss, scene, p, currentFloorForPeer(p, scene))
	if restrictedVision(v) && !(own && visionOwnToken(p, t)) &&
		!tokenIntersectsTargetBounds(t, scene.Floors[tokenFloorID(scene, t)].RenderBounds) {
		return false
	}
	return v.seesToken(scene, t, own && visionOwnToken(p, t))
}
