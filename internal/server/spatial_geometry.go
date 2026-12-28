package server

import (
	"math"
	"slices"
	"sort"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/vision"
)

type actionObstacleProperties struct {
	id, preset string
	properties board.ObstacleProperties
}

type spatialFloorGeometry struct {
	actions            obstacleIndex
	movements          obstacleIndex
	movementProperties map[obstacleEdge][]actionObstacleProperties
	guides             obstacleIndex
	guideIDs           map[obstacleEdge][]string
	publicGuides       int
	privateMovements   bool
	doors              obstacleIndex
	doorIDs            map[obstacleEdge][]string
	actionProperties   map[obstacleEdge][]actionObstacleProperties
	actionActorEffects bool
	source             *board.ObstacleGeometry
	presets            *board.CompiledObstaclePresets
	vision             obstacleIndex
	tokenVision        obstacleIndex
	privateVision      bool
	areas              obstacleIndex
	categories         map[obstacleEdge]map[string]bool
}

type sceneSpatialGeometry struct {
	floors  map[string]*spatialFloorGeometry
	areas   map[string]cachedAreaGeometry
	opacity map[string]*cachedOpacityGeometry
}

func (s *Scene) spatialGeometry() *sceneSpatialGeometry {
	rt := s.ensureRuntime()
	if rt.spatial == nil {
		rt.spatial = &sceneSpatialGeometry{
			floors: map[string]*spatialFloorGeometry{}, areas: map[string]cachedAreaGeometry{}, opacity: map[string]*cachedOpacityGeometry{},
		}
	}
	return rt.spatial
}

func (s *Scene) spatialFloor(floorID string, presets *board.CompiledObstaclePresets) *spatialFloorGeometry {
	geometry := s.spatialGeometry()
	source := s.Floors[floorID].Obstacles
	cached := geometry.floors[floorID]
	if cached != nil && cached.source == source && (source == nil || cached.presets == presets) {
		return cached
	}
	current := &spatialFloorGeometry{source: source, presets: presets, categories: map[obstacleEdge]map[string]bool{}, actionProperties: map[obstacleEdge][]actionObstacleProperties{}, movementProperties: map[obstacleEdge][]actionObstacleProperties{}, doorIDs: map[obstacleEdge][]string{}}
	if source != nil {
		current.guideIDs = map[obstacleEdge][]string{}
		visionSides := map[obstacleEdge]int{}
		for id, segment := range source.Segments {
			// A secret door may disclose its existence or state even when open.
			if segment.Hidden {
				current.privateVision = true
			}
			p := segment.Properties(presets)
			a, b := source.Nodes[segment.A], source.Nodes[segment.B]
			// Keep the original orientation for both directed guide policies.
			if p.Actions != nil || p.ActorEffects != nil || p.TargetEffects != nil || p.CrossingEffects != nil || p.BlocksMovement != nil && *p.BlocksMovement {
				edge := obstacleEdge{a.X, a.Y, b.X, b.Y}
				if len(current.guideIDs[edge]) == 0 {
					current.guides.edges = append(current.guides.edges, edge)
				}
				current.guideIDs[edge] = append(current.guideIDs[edge], id)
				if p.PublicPreview != nil && *p.PublicPreview && !segment.Hidden {
					current.publicGuides++
				}
			}
			if geom.PointLess(b, a) {
				a, b = b, a
			}
			e := obstacleEdge{a.X, a.Y, b.X, b.Y}
			if segment.Kind == "door" && !segment.Hidden {
				if len(current.doorIDs[e]) == 0 {
					current.doors.edges = append(current.doors.edges, e)
				}
				current.doorIDs[e] = append(current.doorIDs[e], id)
			}
			if p.Actions != nil || p.ActorEffects != nil || p.TargetEffects != nil || board.HasCrossingEvent(p.CrossingEffects, "action") {
				if p.ActorEffects != nil || board.HasCrossingEvent(p.CrossingEffects, "action") {
					current.actionActorEffects = true
				}
				if len(current.actionProperties[e]) == 0 {
					current.actions.edges = append(current.actions.edges, e)
				}
				if source.Nodes[segment.A] != a {
					actionSide, effectSide := -board.Side(p.ActionSide), -board.Side(p.EffectSide)
					p.ActionSide, p.EffectSide = &actionSide, &effectSide
				}
				current.actionProperties[e] = append(current.actionProperties[e], actionObstacleProperties{id, segment.PresetID, p})
			}
			if board.HasCrossingEvent(p.CrossingEffects, "move") {
				if segment.Hidden || p.PublicPreview == nil || !*p.PublicPreview {
					current.privateMovements = true
				}
				if len(current.movementProperties[e]) == 0 {
					current.movements.edges = append(current.movements.edges, e)
				}
				if source.Nodes[segment.A] != a {
					side := -board.Side(p.MovementEffectSide)
					p.MovementEffectSide = &side
				}
				current.movementProperties[e] = append(current.movementProperties[e], actionObstacleProperties{id, segment.PresetID, p})
			}
			if p.BlocksVision != nil && *p.BlocksVision {
				current.vision.edges = append(current.vision.edges, e)
				_, side, hideTokens := segment.Visual(presets)
				hideTokens = hideTokens && side != 0
				if source.Nodes[segment.A] != a {
					side = -side
				}
				if previous, ok := visionSides[e]; ok && previous != side {
					side = 0
				}
				visionSides[e] = side
				if hideTokens {
					current.tokenVision.edges = append(current.tokenVision.edges, e)
				}
			}
			if p.Areas != nil {
				for category, blocked := range *p.Areas {
					if !blocked {
						continue
					}
					if current.categories[e] == nil {
						current.categories[e] = map[string]bool{}
						current.areas.edges = append(current.areas.edges, e)
					}
					current.categories[e][category] = true
				}
			}
		}
		current.vision.directed = visionSides
	}
	current.guides.buildTree()
	current.actions.buildTree()
	current.movements.buildTree()
	current.doors.buildTree()
	current.vision.buildTree()
	current.tokenVision.buildTree()
	current.areas.buildTree()
	geometry.floors[floorID] = current
	return current
}

func (ix *obstacleIndex) buildTree() {
	if len(ix.edges) > 0 {
		ix.build(0, len(ix.edges))
	}
}

func (ix *obstacleIndex) within(bounds geom.AABB, visit func(obstacleEdge)) {
	if len(ix.nodes) > 0 {
		ix.visitBounds(len(ix.nodes)-1, bounds, visit)
	}
}

func (ix *obstacleIndex) visitBounds(i int, bounds geom.AABB, visit func(obstacleEdge)) {
	n := ix.nodes[i]
	if !n.bounds.Intersects(bounds) {
		return
	}
	if n.end-n.first > 8 {
		ix.visitBounds(n.left, bounds, visit)
		ix.visitBounds(n.right, bounds, visit)
		return
	}
	for _, e := range ix.edges[n.first:n.end] {
		if e.bounds().Intersects(bounds) {
			visit(e)
		}
	}
}

func circleBounds(p geom.ScenePoint, r float64) geom.AABB {
	return geom.AABB{MinX: p.X - r, MinY: p.Y - r, MaxX: p.X + r, MaxY: p.Y + r}
}

func wrapAngle(a float64) float64 {
	a = math.Mod(a, vision.FullCircle)
	if a < 0 {
		return a + vision.FullCircle
	}
	return a
}

// Clip against the range disk before extracting endpoint angles. This also
// finds a wall crossing the entire disk with both endpoints outside it.
func edgeInDisk(e obstacleEdge, p geom.ScenePoint, r float64) (obstacleEdge, bool) {
	x, y := e[0]-p.X, e[1]-p.Y
	dx, dy := e[2]-e[0], e[3]-e[1]
	squared := dx*dx + dy*dy
	center := -(x*dx + y*dy) / squared
	qx, qy := x+center*dx, y+center*dy
	remaining := r*r - qx*qx - qy*qy
	if remaining < 0 {
		return obstacleEdge{}, false
	}
	half := math.Sqrt(remaining / squared)
	lo, hi := max(0, center-half), min(1, center+half)
	if lo > hi {
		return obstacleEdge{}, false
	}
	return obstacleEdge{e[0] + lo*dx, e[1] + lo*dy, e[0] + hi*dx, e[1] + hi*dy}, true
}

func rayIntersectsBox(x, y float64, invX, invY float64, b geom.AABB, limit float64) bool {
	start, end := 0.0, limit
	if math.IsInf(invX, 0) {
		if x < b.MinX || x > b.MaxX {
			return false
		}
	} else {
		a, c := (b.MinX-x)*invX, (b.MaxX-x)*invX
		start, end = max(start, min(a, c)), min(end, max(a, c))
	}
	if math.IsInf(invY, 0) {
		if y < b.MinY || y > b.MaxY {
			return false
		}
	} else {
		a, c := (b.MinY-y)*invY, (b.MaxY-y)*invY
		start, end = max(start, min(a, c)), min(end, max(a, c))
	}
	return start <= end
}

type spatialRay struct {
	origin           geom.ScenePoint
	x, y, invX, invY float64
}

func (ix *obstacleIndex) rayLength(i int, ray spatialRay, limit float64) float64 {
	n := ix.nodes[i]
	if !rayIntersectsBox(ray.origin.X, ray.origin.Y, ray.invX, ray.invY, n.bounds, limit) {
		return limit
	}
	if n.end-n.first > 8 {
		return ix.rayLength(n.right, ray, ix.rayLength(n.left, ray, limit))
	}
	for _, e := range ix.edges[n.first:n.end] {
		if !ix.allowsRay(e, ray.origin) {
			continue
		}
		dx, dy := e[2]-e[0], e[3]-e[1]
		qx, qy := e[0]-ray.origin.X, e[1]-ray.origin.Y
		den := ray.x*dy - ray.y*dx
		if den == 0 {
			continue
		}
		t := (qx*dy - qy*dx) / den
		u := (qx*ray.y - qy*ray.x) / den
		if t > 1e-9 && t < limit && u >= 0 && u <= 1 {
			limit = t
		}
	}
	return limit
}

// The contour is independent of viewport and zoom. Cast on both sides of
// edges' angular endpoints so a narrow opening gets its own rays.
func radialContour(origin geom.ScenePoint, r, start, span float64, indices ...*obstacleIndex) []geom.ScenePoint {
	return boundedRadialContour(origin, r, start, span, vision.MaxRadialSamples, indices...)
}

func boundedRadialContour(origin geom.ScenePoint, r, start, span float64, budget int, indices ...*obstacleIndex) []geom.ScenePoint {
	return shapedRadialContour(origin, r, start, span, budget, nil, indices...)
}

func shapedRadialContour(origin geom.ScenePoint, r, start, span float64, budget int, shape *vision.Shape, indices ...*obstacleIndex) []geom.ScenePoint {
	if r <= 0 || span <= 0 {
		return nil
	}
	angles := make([]float64, 0, vision.RadialArcSamples)
	bounds := circleBounds(origin, r)
	for _, ix := range indices {
		ix.within(bounds, func(edge obstacleEdge) {
			e, ok := edgeInDisk(edge, origin, r)
			if !ok {
				return
			}
			// A distant wall cannot affect the near circle outside the cone.
			// Keep all events for segments crossing the circle, even if both
			// endpoints are outside. Every cast still uses the full index.
			coneOnly := false
			if shape != nil && shape.Mode == 3 && shape.Near < r {
				_, intersects := edgeInDisk(e, origin, shape.Near)
				coneOnly = !intersects
			}
			for j := 0; j < 4; j += 2 {
				theta := math.Atan2(e[j+1]-origin.Y, e[j]-origin.X)
				for _, delta := range []float64{-vision.RayAngleInset, 0, vision.RayAngleInset} {
					a := wrapAngle(theta - start + delta)
					if a < span && (!coneOnly || shape.Limit(math.Abs(a-span/2), r) == r) {
						angles = append(angles, a)
					}
				}
			}
		})
	}
	slices.Sort(angles)
	angles = board.UniqueParameters(angles)
	arcSamples := min(vision.RadialArcSamples, max(3, budget/3))
	var shapeEvents []float64
	if shape != nil {
		shapeEvents = shape.Events(r)
		// Keep symmetric transition pairs within the per-observer budget.
		shapeEvents = shapeEvents[:min(len(shapeEvents), 2*max(0, (budget-arcSamples-2)/2))]
	}
	eventBudget := max(1, budget-arcSamples-1-len(shapeEvents))
	if len(angles) > eventBudget {
		step := (len(angles) + eventBudget - 1) / eventBudget
		for i := 0; i*step < len(angles); i++ {
			angles[i] = angles[i*step]
		}
		angles = angles[:(len(angles)+step-1)/step]
	}
	angles = append(angles, shapeEvents...)
	count := max(2, int(math.Ceil(float64(arcSamples)*span/vision.FullCircle)))
	for i := 0; i <= count; i++ {
		angles = append(angles, span*float64(i)/float64(count))
	}
	slices.Sort(angles)
	angles = board.UniqueParameters(angles)
	out := make([]geom.ScenePoint, 0, len(angles)+1)
	if span < vision.FullCircle {
		out = append(out, origin)
	}
	for _, angle := range angles {
		if span == vision.FullCircle && angle == vision.FullCircle {
			break
		}
		y, x := math.Sincos(start + angle)
		ray := spatialRay{origin, x, y, 1 / x, 1 / y}
		d := r
		if shape != nil {
			d = shape.Limit(math.Abs(angle-span/2), r)
		}
		if d > 0 {
			for _, ix := range indices {
				if len(ix.nodes) > 0 {
					d = ix.rayLength(len(ix.nodes)-1, ray, d)
				}
			}
		}
		out = append(out, geom.ScenePoint{X: origin.X + d*x, Y: origin.Y + d*y})
	}
	return out
}

type cachedAreaGeometry struct {
	floor    *spatialFloorGeometry
	center   geom.ScenePoint
	radius   float64
	category string
	index    obstacleIndex
	contour  []geom.ScenePoint
	angles   []float64
}

func (g cachedAreaGeometry) contains(point geom.ScenePoint) bool {
	if len(g.contour) == 0 || point == g.center {
		return true
	}
	angle := wrapAngle(math.Atan2(point.Y-g.center.Y, point.X-g.center.X))
	after := sort.SearchFloat64s(g.angles, angle)
	a, b := g.contour[(after+len(g.contour)-1)%len(g.contour)], g.contour[after%len(g.contour)]
	return obstacleDeterminant(b.X-a.X, b.Y-a.Y, point.X-a.X, point.Y-a.Y) >= 0 && !g.index.blocks(g.center, point)
}

func (a AreaEffect) geometry(scene *Scene, presets *board.CompiledObstaclePresets) cachedAreaGeometry {
	r := a.radiusWorld(scene)
	if a.IgnoreObstacles || a.Category == "" || !(r > 0 && r <= maxAreaWorldRadius) {
		return cachedAreaGeometry{}
	}
	floor := scene.spatialFloor(a.FloorID, presets)
	if len(floor.categories) == 0 {
		return cachedAreaGeometry{}
	}
	spatial := scene.spatialGeometry()
	if cached, ok := spatial.areas[a.ID]; ok && cached.floor == floor && cached.center == a.Center && cached.radius == r && cached.category == a.Category {
		return cached
	}
	geometry := cachedAreaGeometry{floor: floor, center: a.Center, radius: r, category: a.Category}
	floor.areas.within(circleBounds(a.Center, r), func(edge obstacleEdge) {
		if floor.categories[edge][a.Category] {
			if _, ok := edgeInDisk(edge, a.Center, r); ok {
				geometry.index.edges = append(geometry.index.edges, edge)
			}
		}
	})
	if len(geometry.index.edges) > 0 {
		geometry.index.buildTree()
		geometry.contour = radialContour(a.Center, r, 0, vision.FullCircle, &geometry.index)
		geometry.angles = make([]float64, len(geometry.contour))
		for i, p := range geometry.contour {
			geometry.angles[i] = wrapAngle(math.Atan2(p.Y-a.Center.Y, p.X-a.Center.X))
		}
	}
	if len(spatial.areas) >= maxSceneAreas {
		clear(spatial.areas)
	}
	if a.ID != "" {
		spatial.areas[a.ID] = geometry
	}
	return geometry
}

type opaqueAreaKey struct {
	id       string
	center   geom.ScenePoint
	radius   float64
	category string
	ignore   bool
	visible  bool
}

type cachedOpacityGeometry struct {
	prediction       *visionPredictionGeometry
	publicPrediction bool
	floor            *spatialFloorGeometry
	keys             []opaqueAreaKey
	index            obstacleIndex
}

func (scene *Scene) opacityGeometry(floorID string, presets *board.CompiledObstaclePresets) *cachedOpacityGeometry {
	floor := scene.spatialFloor(floorID, presets)
	spatial := scene.spatialGeometry()
	cached := spatial.opacity[floorID]
	var keys []opaqueAreaKey
	for _, a := range scene.Areas {
		if a.FloorID == floorID && a.BlocksVision && !a.Paused {
			keys = append(keys, opaqueAreaKey{a.ID, a.Center, a.radiusWorld(scene), a.Category, a.IgnoreObstacles, a.Visible})
		}
	}
	if cached != nil && cached.floor == floor && slices.Equal(cached.keys, keys) {
		return cached
	}
	next := &cachedOpacityGeometry{floor: floor, keys: keys, publicPrediction: !floor.privateVision}
	for _, key := range keys {
		if !key.visible {
			next.publicPrediction = false
		}
	}
	var smoke [][]geom.ScenePoint
	const predictionEdgeLimit = board.MaxObstacleSegments // one bounded, complete floor; no partial geometry
	for _, a := range scene.Areas {
		if a.FloorID != floorID || !a.BlocksVision || a.Paused {
			continue
		}
		contour := a.geometry(scene, presets).contour
		if len(contour) == 0 {
			contour = radialContour(a.Center, a.radiusWorld(scene), 0, vision.FullCircle)
		}
		if len(floor.vision.edges)+len(next.index.edges)+len(contour) <= predictionEdgeLimit {
			smoke = append(smoke, contour)
		}
		for i, p := range contour {
			q := contour[(i+1)%len(contour)]
			if p != q {
				next.index.edges = append(next.index.edges, obstacleEdge{p.X, p.Y, q.X, q.Y})
			}
		}
	}
	next.index.buildTree()
	if len(floor.vision.edges)+len(next.index.edges) <= predictionEdgeLimit && len(smoke) == len(keys) {
		next.prediction = &visionPredictionGeometry{Smoke: smoke}
		for _, e := range floor.vision.edges {
			if side := floor.vision.directed[e]; side != 0 {
				next.prediction.Directed = append(next.prediction.Directed, [5]float64{e[0], e[1], e[2], e[3], float64(side)})
			} else {
				next.prediction.Edges = append(next.prediction.Edges, e)
			}
		}
	}
	spatial.opacity[floorID] = next
	return next
}
