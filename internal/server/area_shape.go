package server

import (
	"fmt"
	"math"
	"slices"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/vision"
)

// For a line or cone, radius is the forward reach; for a square it is
// the half side. An empty shape is a circle in previously saved scenes.
type areaForm struct {
	Shape    string  `json:"shape,omitempty"`
	AngleDeg float64 `json:"angleDeg,omitempty"`
	WidthM   float64 `json:"widthMeters,omitempty"`
}

func readAreaForm(fields map[string]any) (areaForm, error) {
	var f areaForm
	f.Shape, _ = fields["shape"].(string)
	for _, field := range []struct {
		name string
		dest *float64
	}{{"angle_deg", &f.AngleDeg}, {"width_m", &f.WidthM}} {
		if value, ok := fields[field.name]; ok {
			switch n := value.(type) {
			case int64:
				*field.dest = float64(n)
			case float64:
				*field.dest = n
			}
			if !(*field.dest > 0) {
				return f, fmt.Errorf("area.%s must be positive", field.name)
			}
		}
	}
	if f.Shape == "" || !f.valid() {
		return f, fmt.Errorf("Некорректная форма: круг, квадрат, конус (угол до 180°) или линия (с шириной)")
	}
	if f.Shape == "circle" {
		f.Shape = ""
	}
	return f, nil
}

func (f areaFootprint) contour(extent float64, indices ...*obstacleIndex) []geom.ScenePoint {
	start, span := 0., 2*math.Pi
	var boundary func(float64) float64
	var corners []float64
	switch f.Shape {
	case "cone":
		span = f.AngleDeg * math.Pi / 180
		start = f.heading - span/2
	case "square", "line":
		rect := f.rectangle()
		if len(indices) == 0 {
			return rect[:]
		}
		if f.Shape == "square" {
			boundary = func(a float64) float64 { return f.radius / max(math.Abs(math.Cos(a)), math.Abs(math.Sin(a))) }
			corners = []float64{math.Pi / 4, 3 * math.Pi / 4, 5 * math.Pi / 4, 7 * math.Pi / 4}
		} else {
			start, span = f.heading-math.Pi/2, math.Pi
			boundary = func(a float64) float64 { return min(f.radius/math.Sin(a), f.halfWidth/math.Abs(math.Cos(a))) }
			corner := math.Atan2(f.radius, f.halfWidth)
			corners = []float64{corner, math.Pi - corner}
		}
	}
	return limitedRadialContour(f.center, extent, start, span, vision.MaxRadialSamples, nil, boundary, corners, indices...)
}

func (f areaForm) valid() bool {
	switch f.Shape {
	case "", "circle", "square":
		return f.AngleDeg == 0 && f.WidthM == 0
	case "cone":
		return f.AngleDeg > 0 && f.AngleDeg <= 180 && f.WidthM == 0
	case "line":
		return f.AngleDeg == 0 && f.WidthM > 0 && maptools.RegionNumber(f.WidthM)
	}
	return false
}

func (f areaForm) aims() bool { return f.Shape == "cone" || f.Shape == "line" }

func (f areaForm) extent(radius float64) float64 {
	switch f.Shape {
	case "square":
		return radius * math.Sqrt2
	case "line":
		return math.Hypot(radius, f.WidthM/2)
	}
	return radius
}

func (a *AreaEffect) place(actor geom.ScenePoint, point *ActionMapPoint) error {
	a.Center = actor
	if !a.aims() {
		if point != nil {
			a.Center = point.ScenePoint
		}
		return nil
	}
	if point == nil || actor == point.ScenePoint {
		return fmt.Errorf("Укажите направление в стороне от токена исполнителя")
	}
	a.Heading = math.Atan2(point.Y-actor.Y, point.X-actor.X)
	return nil
}

func (a AreaEffect) extentWorld(scene *Scene) float64 {
	return a.extent(a.RadiusMeters) / scene.MapTools.Calibration.MetersPerUnit
}

func (a AreaEffect) validShape() bool {
	return a.areaForm.valid() && a.Heading >= -math.Pi && a.Heading <= math.Pi && (a.aims() || a.Heading == 0)
}

type areaFootprint struct {
	areaForm
	center                 geom.ScenePoint
	radius, halfWidth, tol float64
	heading, sin, cos      float64
	halfAngleCos           float64
}

func (a AreaEffect) footprint(scene *Scene) areaFootprint {
	return a.footprintAt(scene.MapTools.Calibration.MetersPerUnit)
}

func (a AreaEffect) footprintAt(scale float64) areaFootprint {
	f := areaFootprint{areaForm: a.areaForm, center: a.Center, radius: a.RadiusMeters / scale, halfWidth: a.WidthM / (2 * scale), tol: actionRangeTolerance / scale, heading: a.Heading}
	if a.aims() {
		f.sin, f.cos = math.Sincos(a.Heading)
		if a.Shape == "cone" {
			f.halfAngleCos = math.Cos(a.AngleDeg * math.Pi / 360)
		}
	}
	return f
}

func (f areaFootprint) local(p geom.ScenePoint) (float64, float64) {
	x, y := p.X-f.center.X, p.Y-f.center.Y
	return x*f.cos + y*f.sin, y*f.cos - x*f.sin
}

func (f areaFootprint) point(x, y float64) geom.ScenePoint {
	return geom.ScenePoint{X: f.center.X + x*f.cos - y*f.sin, Y: f.center.Y + x*f.sin + y*f.cos}
}

func (f areaFootprint) contains(p geom.ScenePoint) bool {
	if !(f.radius > 0 && f.tol > 0) {
		return false
	}
	switch f.Shape {
	case "square":
		return math.Abs(p.X-f.center.X) <= f.radius+f.tol && math.Abs(p.Y-f.center.Y) <= f.radius+f.tol
	case "line":
		x, y := f.local(p)
		return x >= -f.tol && x <= f.radius+f.tol && math.Abs(y) <= f.halfWidth+f.tol
	case "cone":
		d := math.Hypot(p.X-f.center.X, p.Y-f.center.Y)
		x, _ := f.local(p)
		return d <= f.radius+f.tol && x+f.tol >= d*f.halfAngleCos
	default:
		return math.Hypot(p.X-f.center.X, p.Y-f.center.Y) <= f.radius+f.tol
	}
}

func (f areaFootprint) rectangle() [4]geom.ScenePoint {
	if f.Shape == "square" {
		x, y, r := f.center.X, f.center.Y, f.radius
		return [4]geom.ScenePoint{{X: x - r, Y: y - r}, {X: x + r, Y: y - r}, {X: x + r, Y: y + r}, {X: x - r, Y: y + r}}
	}
	w := f.halfWidth
	return [4]geom.ScenePoint{f.point(0, -w), f.point(f.radius, -w), f.point(f.radius, w), f.point(0, w)}
}

func (f areaFootprint) bounds(extent float64) geom.AABB {
	switch f.Shape {
	case "square":
		return circleBounds(f.center, f.radius+f.tol)
	case "line":
		rect := f.rectangle()
		return geom.AABB{
			MinX: min(rect[0].X, rect[1].X, rect[2].X, rect[3].X) - 2*f.tol,
			MinY: min(rect[0].Y, rect[1].Y, rect[2].Y, rect[3].Y) - 2*f.tol,
			MaxX: max(rect[0].X, rect[1].X, rect[2].X, rect[3].X) + 2*f.tol,
			MaxY: max(rect[0].Y, rect[1].Y, rect[2].Y, rect[3].Y) + 2*f.tol,
		}
	}
	return circleBounds(f.center, extent+f.tol)
}

func (f areaFootprint) pathCuts(cuts []float64, path auraPath) []float64 {
	switch f.Shape {
	case "line", "square":
		from, to := auraPoint(path.From), auraPoint(path.To)
		rect := f.rectangle()
		for i, p := range rect {
			q := rect[(i+1)%len(rect)]
			if geom.SegmentsIntersect(from, to, p, q) {
				cuts = append(cuts, crossingEdgeFraction(from, to, obstacleEdge{p.X, p.Y, q.X, q.Y}))
			}
		}
		return cuts
	case "cone":
		return radialPathCuts(cuts, path, f.center.X, f.center.Y, f.radius, f.heading*180/math.Pi, f.AngleDeg)
	default:
		return radialPathCuts(cuts, path, f.center.X, f.center.Y, f.radius, 0, 360)
	}
}

func (g cachedAreaGeometry) pathCuts(path auraPath) []float64 {
	cuts := g.shape.pathCuts([]float64{0, 1}, path)
	if len(g.index.edges) != 0 {
		bounds := segmentBounds(auraPoint(path.From), auraPoint(path.To))
		p := g.shape.center
		bounds.MinX, bounds.MaxX = min(bounds.MinX, p.X), max(bounds.MaxX, p.X)
		bounds.MinY, bounds.MaxY = min(bounds.MinY, p.Y), max(bounds.MaxY, p.Y)
		origin := Token{X: p.X, Y: p.Y}
		g.index.within(bounds, func(e obstacleEdge) {
			cuts = auraWallCuts(cuts, e, auraPath{origin, origin}, path)
		})
	}
	slices.Sort(cuts)
	return slices.Compact(cuts)
}
