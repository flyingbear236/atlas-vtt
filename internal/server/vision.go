package server

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/vision"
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

func compileRulesetVision(stats map[string]defs.StatDefinition) (rulesetVision, error) {
	var out rulesetVision
	for _, id := range defs.SortedIDs(stats) {
		stat := stats[id]
		if stat.V04 == nil {
			continue
		}
		if stat.V04.Values()["vision"] == nil {
			if stat.V04.Values()["vision_unit"] != nil {
				return out, fmt.Errorf("stat.%s: vision_unit requires a vision range", id)
			}
			continue
		}
		if stat.Type != "" && stat.Type != defs.StatTypeInteger && stat.Type != defs.StatTypeNumber {
			return out, fmt.Errorf("stat.%s: vision requires a numeric stat", id)
		}
		switch stat.V04.Values()["vision"] {
		case "angle":
			if out.angle != "" || stat.V04.Values()["vision_unit"] != nil {
				return out, fmt.Errorf("stat.%s: invalid vision angle definition", id)
			}
			out.angle = id
		case "range":
			if out.distance != "" {
				return out, fmt.Errorf("stat.%s: duplicate vision range", id)
			}
			out.distance, out.unit = id, 1
			if raw, exists := stat.V04.Values()["vision_unit"]; exists {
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
	// Reuse definitions across observers, but evaluate each character's current effects.
	registry, err := ss.movementRegistry()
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
			if maptools.RegionNumber(n) {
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
	center               geom.ScenePoint
	lens                 visionLens
	heading, scale       float64
	opacity              *cachedOpacityGeometry
	budget               int
	shape                vision.ShapeConfig
}

type visionEye struct {
	key                  visionEyeKey
	radius, angle, start float64
	contour              []geom.ScenePoint
	shape                vision.Shape
}

func makeVisionEye(ss *Session, scene *Scene, token Token, lens visionLens, opacity *cachedOpacityGeometry, budget int) *visionEye {
	key := visionEyeKey{tokenFloorID(scene, token), token.CharacterInstanceID, geom.ScenePoint{X: token.X, Y: token.Y}, lens, token.LookAngle, scene.MapTools.Calibration.MetersPerUnit, opacity, budget, visionVisualSettings(ss).ShapeConfig().World(token.Size)}
	result := &visionEye{key: key, angle: lens.angle * math.Pi / 180}
	result.shape = vision.NewShape(key.shape, result.angle)
	result.place(ss, scene, token)
	if result.radius > 0 && budget > 0 {
		result.contour = result.buildContour(budget)
	}
	return result
}

func (result *visionEye) buildContour(budget int) []geom.ScenePoint {
	key := result.key
	opacity := key.opacity
	if result.shape.Mode == 1 {
		return boundedRadialContour(key.center, result.radius, result.start, result.angle, budget, &opacity.floor.vision, &opacity.index)
	}
	span := result.shape.Span()
	return shapedRadialContour(key.center, result.radius, key.heading*math.Pi/180-span/2, span, budget, &result.shape, &opacity.floor.vision, &opacity.index)
}

// Changing the pose does not require building a contour for a point query.
func (e *visionEye) place(ss *Session, scene *Scene, token Token) {
	e.key.center, e.key.heading = auraPoint(token), token.LookAngle
	e.start = token.LookAngle*math.Pi/180 - e.angle/2
	e.radius = 0
	if e.key.scale <= 0 || e.key.lens.meters <= 0 || e.angle <= 0 {
		return
	}
	// Use the very same opacity snapshot as the rays, including when a
	// later boundary has already changed the scene's active areas.
	for _, k := range e.key.opacity.keys {
		a := AreaEffect{ID: k.id, FloorID: e.key.floorID, Center: k.center, RadiusMeters: k.radiusM, areaForm: k.form, Heading: k.heading}
		a.Category, a.IgnoreObstacles = k.category, k.ignore
		if a.containsPoint(scene, e.key.center, ss.Ruleset.obstaclePlan) {
			return
		}
	}
	e.radius = min(maxVisionWorldRadius, e.key.lens.meters/e.key.scale)
}

func (e *visionEye) seesTokenPoint(point geom.ScenePoint) bool {
	return e.sees(point) && !e.key.opacity.floor.tokenVision.blocks(e.key.center, point)
}

func (e *visionEye) sees(point geom.ScenePoint) bool {
	if e.radius <= 0 {
		return false
	}
	center := e.key.center
	dx, dy := point.X-center.X, point.Y-center.Y
	if dx*dx+dy*dy > e.radius*e.radius {
		return false
	}
	if (dx != 0 || dy != 0) && e.angle < vision.FullCircle {
		u := math.Abs(wrapAngle(math.Atan2(dy, dx)-e.start-e.angle/2+math.Pi) - math.Pi)
		limit := e.shape.Limit(u, e.radius)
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
	masks                               [][]geom.ScenePoint
	angles                              map[string]float64
	lenses                              map[string]visionLens
	characterRevision, registryRevision uint64
	angleOverride                       int
	shapeConfig                         vision.ShapeConfig
	buildMs                             float64
}

// The local renderer may predict the pose of an already authorized observer.
// This metadata never grants access to additional scene entities.
type visionPredictionEye struct {
	ID          string          `json:"id"`
	Center      geom.ScenePoint `json:"center"`
	Radius      float64         `json:"radius"`
	Angle       float64         `json:"angle"`
	Heading     float64         `json:"heading"`
	ShapeMode   int             `json:"shapeMode"`
	NearRadius  float64         `json:"nearRadius"`
	ShapeOffset float64         `json:"shapeOffset"`
}

type visionPredictionGeometry struct {
	Edges    []obstacleEdge      `json:"edges"`
	Directed [][5]float64        `json:"directed,omitempty"`
	Smoke    [][]geom.ScenePoint `json:"smoke"`
}

type visionPresentation struct {
	PredictionEyes           []visionPredictionEye      `json:"predictionEyes,omitempty"`
	PredictionGeometry       *visionPredictionGeometry  `json:"predictionGeometry,omitempty"`
	PredictionGeometryPublic bool                       `json:"predictionGeometryPublic,omitempty"`
	ReusePredictionGeometry  bool                       `json:"reusePredictionGeometry,omitempty"`
	Mode                     string                     `json:"mode"`
	FloorID                  string                     `json:"floorId"`
	Masks                    [][]geom.ScenePoint        `json:"masks"`
	HideOutsideVision        bool                       `json:"hideOutsideVision,omitempty"`
	Fog                      *fogGrid                   `json:"fog,omitempty"`
	PreviewFogDisabled       bool                       `json:"previewFogDisabled,omitempty"`
	ReuseMasks               bool                       `json:"reuseMasks,omitempty"`
	MaskChanges              map[int][]geom.ScenePoint  `json:"maskChanges,omitempty"`
	Angles                   map[string]float64         `json:"angles,omitempty"`
	NoObserver               bool                       `json:"noObserver,omitempty"`
	ObserverCenters          map[string]geom.ScenePoint `json:"observerCenters,omitempty"`
}

func (v *peerVision) presentation() visionPresentation {
	var centers map[string]geom.ScenePoint
	var eyes []visionPredictionEye
	if len(v.eyes) > 0 {
		centers = make(map[string]geom.ScenePoint, len(v.eyes))
		for i, eye := range v.eyes {
			centers[v.ids[i]] = eye.key.center
			radius := 0.0
			if eye.key.scale > 0 {
				radius = min(maxVisionWorldRadius, eye.key.lens.meters/eye.key.scale)
			}
			eyes = append(eyes, visionPredictionEye{v.ids[i], eye.key.center, radius, eye.key.lens.angle, eye.key.heading, eye.key.shape.Mode, eye.key.shape.Near, eye.key.shape.Offset})
		}
	}
	return visionPresentation{
		ObserverCenters: centers, PredictionEyes: eyes,
		Mode: v.mode, FloorID: v.floorID, Masks: v.masks, Angles: v.angles,
		HideOutsideVision: v.scene.ObstacleSettings.HideOutsideVision,
		NoObserver:        len(v.eyes) == 0 && v.mode != visionNone && v.mode != visionFull,
	}
}

func (v *peerVision) seesPoint(floor string, p geom.ScenePoint) bool {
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
	point := geom.ScenePoint{X: t.X, Y: t.Y}
	for _, eye := range v.eyes {
		if eye.seesTokenPoint(point) {
			return true
		}
	}
	return false
}

func (v *peerVision) seesElement(e SceneElement) bool {
	return v.seesPoint(e.FloorID, geom.ScenePoint{X: e.Transform.X + e.Transform.Width/2, Y: e.Transform.Y + e.Transform.Height/2})
}

func areaInVision(scene *Scene, a AreaEffect, v *peerVision, presets *board.CompiledObstaclePresets) bool {
	if v.seesPoint(a.FloorID, a.Center) {
		return true
	}
	if a.FloorID != v.floorID {
		return false
	}
	shape := a.geometry(scene, presets).contour
	r := a.extentWorld(scene)
	if len(shape) == 0 && a.Shape != "" {
		shape = a.footprint(scene).contour(r)
	}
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
			if d > 0 && eye.sees(board.InterpolatePoint(a.Center, p, min(1, (r+1e-4)/d))) {
				return true
			}
		} else {
			for _, q := range shape {
				d := math.Hypot(p.X-q.X, p.Y-q.Y)
				if d > 0 && eye.sees(board.InterpolatePoint(q, p, min(1, 1e-4/d))) {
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
	return visionForPeerAt(ss, scene, p, floorID, time.Now())
}

func visionForPeerAt(ss *Session, scene *Scene, p *peer, floorID string, at time.Time) *peerVision {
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
	budget := max(12, min(vision.MaxRadialSamples, 65536/max(1, len(ids))))
	if len(ids) > 0 {
		opacity = scene.opacityGeometry(floorID, ss.Ruleset.obstaclePlan)
	}
	scale := scene.MapTools.Calibration.MetersPerUnit
	visual := visionVisualSettings(ss)
	angleOverride := visual.AngleOverride
	shapeConfig := visual.ShapeConfig()
	if old != nil && old.floorID == floorID && old.mode == mode && old.characterRevision == ss.CharacterRevision &&
		old.registryRevision == ss.RegistryRevision && old.angleOverride == angleOverride && old.shapeConfig == shapeConfig && slices.Equal(old.ids, ids) {
		same := true
		for i, id := range ids {
			t := scene.tokenAt(id, at)
			key := old.eyes[i].key
			if key.center != (geom.ScenePoint{X: t.X, Y: t.Y}) || key.heading != t.LookAngle || key.characterID != t.CharacterInstanceID ||
				key.scale != scale || key.opacity != opacity || key.shape != shapeConfig.World(t.Size) {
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
		t := scene.tokenAt(id, at)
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
				if key.characterID == t.CharacterInstanceID && key.center == (geom.ScenePoint{X: t.X, Y: t.Y}) && key.heading == t.LookAngle &&
					key.scale == scene.MapTools.Calibration.MetersPerUnit && key.lens == lens && key.opacity == opacity && key.budget == budget && key.shape == shapeConfig.World(t.Size) {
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
	if peerUsesPlayerProjection(p) && v.scene.ObstacleSettings.FogOfWar {
		if p.playerPreview && p.previewFogDisabled {
			result.PreviewFogDisabled = true
		} else {
			result.Fog = v.scene.Fog
			result.HideOutsideVision = true
		}
	}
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
		!renderAllowsToken(scene.Floors[tokenFloorID(scene, t)], t) {
		return false
	}
	return v.seesToken(scene, t, own && visionOwnToken(p, t))
}

func visionVisualSettings(ss *Session) vision.VisionVisualSettings {
	if ss.VisionVisual != nil {
		v := *ss.VisionVisual
		if v.ShapeMode == 0 {
			v.ShapeMode, v.NearRadius, v.ShapeOffset = 1, 1.6, 1
		}
		return v
	}
	return vision.VisionVisualSettings{SoftEdges: true, RevealMS: 0, CombatMoveMS: 500, EntityFade: true, ShapeMode: 1, NearRadius: 1.6, ShapeOffset: 1}
}

func (s *Server) setVisionVisual(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayerConesDisabled *bool    `json:"playerConesDisabled"`
		MemoryDisabled      *bool    `json:"memoryDisabled"`
		SoftEdges           *bool    `json:"softEdges"`
		RevealMS            *int     `json:"revealMs"`
		AngleOverride       *int     `json:"angleOverride"`
		CombatMoveMS        *int     `json:"combatMoveMs"`
		EntityFade          *bool    `json:"entityFade"`
		ShapeMode           *int     `json:"shapeMode"`
		NearRadius          *float64 `json:"nearRadius"`
		ShapeOffset         *float64 `json:"shapeOffset"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || req.SoftEdges == nil || req.RevealMS == nil || req.AngleOverride == nil || req.CombatMoveMS == nil || req.EntityFade == nil || req.ShapeMode == nil || req.NearRadius == nil || req.ShapeOffset == nil || !validVisionShape(*req.ShapeMode) || *req.NearRadius < 0 || *req.NearRadius > 4 || *req.ShapeOffset < 0 || *req.ShapeOffset > 1 || *req.RevealMS < 0 || *req.RevealMS > 2000 || *req.AngleOverride < 0 || *req.AngleOverride > 360 || *req.CombatMoveMS < 0 || *req.CombatMoveMS > 3000 {
		fail(w, 400, "Некорректные настройки отображения FOV")
		return
	}
	next := vision.VisionVisualSettings{SoftEdges: *req.SoftEdges, RevealMS: *req.RevealMS, AngleOverride: *req.AngleOverride, CombatMoveMS: *req.CombatMoveMS, EntityFade: *req.EntityFade, ShapeMode: *req.ShapeMode, NearRadius: *req.NearRadius, ShapeOffset: *req.ShapeOffset}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		previous := visionVisualSettings(ss)
		next.PlayerConesDisabled = previous.PlayerConesDisabled
		if req.PlayerConesDisabled != nil {
			next.PlayerConesDisabled = *req.PlayerConesDisabled
		}
		next.MemoryDisabled = previous.MemoryDisabled
		if req.MemoryDisabled != nil {
			next.MemoryDisabled = *req.MemoryDisabled
		}
		if previous == next {
			reply(w, map[string]any{"visionVisual": next, "campaignRevision": ss.CampaignRevision})
			return
		}
		geometryChanged := previous.AngleOverride != next.AngleOverride || previous.ShapeConfig() != next.ShapeConfig()
		if geometryChanged || previous.MemoryDisabled != next.MemoryDisabled {
			at := time.Now()
			if err := s.settleNPCEvents(at); err != nil {
				fail(w, http.StatusServiceUnavailable, err.Error())
				return
			}
			s.checkpointSessionNPCs(ss, at)
		}
		old, rev, dirty := ss.VisionVisual, ss.CampaignRevision, s.dirty
		ss.VisionVisual = &next
		ss.CampaignRevision++
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			ss.VisionVisual, ss.CampaignRevision, s.dirty = old, rev, dirty
			fail(w, 500, "Ошибка сохранения")
			return
		}
		if previous.MemoryDisabled != next.MemoryDisabled {
			for _, scene := range ss.Scenes {
				scene.visionMemory = nil
			}
		}
		for p := range s.peers {
			if p.session == ss.ID {
				if previous.MemoryDisabled != next.MemoryDisabled {
					p.memorySent = nil
				}
				if next.PlayerConesDisabled && peerUsesPlayerProjection(p) {
					p.cones = nil
				}
				s.send(p, map[string]any{"type": "visionVisualChanged", "visionVisual": next, "campaignRevision": ss.CampaignRevision})
			}
		}
		if geometryChanged {
			s.publishVisionCharacters(ss, nil)
		}
		reply(w, map[string]any{"visionVisual": next, "campaignRevision": ss.CampaignRevision})
	})
}

func validVisionShape(mode int) bool { return mode == 1 || mode >= 3 && mode <= 7 }
