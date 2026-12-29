package server

import (
	"math"
	"slices"

	geom "planar/internal/geometry"
	"planar/internal/vision"
)

// The same test is used by a preparation, a confirmed observation and a
// reinspection of a fixed point. No rendering, mutation or delivery here.
type sightPass struct {
	ss       *Session
	scene    *Scene
	observer auraPath
	eye      *visionEye
}

func newSightPass(ss *Session, scene *Scene, observer auraPath) sightPass {
	return buildSightPass(ss, scene, observer, false)
}

func buildSightPass(ss *Session, scene *Scene, observer auraPath, ignoreHeading bool) sightPass {
	p := sightPass{ss: ss, scene: scene, observer: observer}
	if scene.ObstacleSettings.FieldOfView {
		t := observer.From
		lens := resolveVisionLens(ss, t.CharacterInstanceID)
		if ignoreHeading && lens.angle > 0 {
			lens.angle = 360
		}
		p.eye = makeVisionEye(ss, scene, t, lens, scene.opacityGeometry(t.FloorID, ss.Ruleset.obstaclePlan), 0)
	}
	return p
}

func (p sightPass) sees(owner, target Token) bool {
	if target.Hidden || target.Opacity <= 0 || owner.FloorID != target.FloorID || !renderAllowsToken(p.scene.Floors[owner.FloorID], target) {
		return false
	}
	if p.eye == nil {
		return true
	}
	e := *p.eye
	if e.key.center != auraPoint(owner) || e.key.heading != owner.LookAngle {
		e.place(p.ss, p.scene, owner)
	}
	return e.seesTokenPoint(auraPoint(target))
}

// The token's disk can touch an edge or a vertex before the center crosses
// the render boundary. The region test is the ordinary expanded AABB.
func (p sightPass) targetCuts(t auraPath, region *SceneRegion) []float64 {
	cuts := []float64{0, 1}
	dx, dy := t.To.X-t.From.X, t.To.Y-t.From.Y
	if dx == 0 && dy == 0 {
		return cuts
	}
	r := t.From.Size / 2
	if region != nil {
		for _, x := range []float64{region.Left - r, region.Right + r} {
			cuts = auraRoots(cuts, 0, dx, t.From.X-x)
		}
		for _, y := range []float64{region.Top - r, region.Bottom + r} {
			cuts = auraRoots(cuts, 0, dy, t.From.Y-y)
		}
	}
	for _, poly := range renderPolygons(p.scene.Floors[t.From.FloorID]) {
		for _, ring := range append([][]geom.ScenePoint{poly.Outer}, poly.Holes...) {
			for i, a := range ring {
				b := ring[(i+1)%len(ring)]
				ex, ey := b.X-a.X, b.Y-a.Y
				c := (t.From.X-a.X)*ey - (t.From.Y-a.Y)*ex
				slope := dx*ey - dy*ex
				offset := r * math.Hypot(ex, ey)
				cuts = auraRoots(cuts, 0, slope, c-offset)
				cuts = auraRoots(cuts, 0, slope, c+offset)
				cuts = radialPathCuts(cuts, t, a.X, a.Y, r, 0, 360)
			}
		}
	}
	return cuts
}

func (p sightPass) cuts(t auraPath, region *SceneRegion) []float64 {
	cuts := p.targetCuts(t, region)
	e := p.eye
	if e == nil || e.key.scale <= 0 || e.angle <= 0 || e.key.lens.meters <= 0 {
		return cuts
	}
	s := p.observer
	r := min(maxVisionWorldRadius, e.key.lens.meters/e.key.scale)
	rel := auraPath{Token{X: t.From.X - s.From.X, Y: t.From.Y - s.From.Y}, Token{X: t.To.X - s.To.X, Y: t.To.Y - s.To.Y}}
	cuts = append(cuts, lensCuts(rel, s.From.LookAngle, math.Remainder(s.To.LookAngle-s.From.LookAngle, 360), e.shape, e.angle, r)...)
	if auraPoint(s.From) == auraPoint(s.To) && auraPoint(t.From) == auraPoint(t.To) {
		return cuts
	}
	bounds := geom.AABB{MinX: min(s.From.X, s.To.X, t.From.X, t.To.X), MinY: min(s.From.Y, s.To.Y, t.From.Y, t.To.Y), MaxX: max(s.From.X, s.To.X, t.From.X, t.To.X), MaxY: max(s.From.Y, s.To.Y, t.From.Y, t.To.Y)}
	o := e.key.opacity
	for _, ix := range []*obstacleIndex{&o.floor.vision, &o.floor.tokenVision, &o.index} {
		ix.within(bounds, func(edge obstacleEdge) { cuts = auraWallCuts(cuts, edge, s, t) })
	}
	if auraPoint(s.From) != auraPoint(s.To) {
		for _, k := range o.keys {
			a := AreaEffect{Center: k.center, RadiusMeters: k.radiusM, areaForm: k.form, Heading: k.heading}
			cuts = a.footprintAt(e.key.scale).pathCuts(cuts, s)
		}
	}
	return cuts
}

// For relative position R=A+Bt the derivative of the unwrapped bearing
// minus heading is cross(A,B)/|R|² - omega. On either side of its roots
// every angular transition has at most one solution. Distance is monotone
// after splitting at closest approach. This also handles a turn through 0.
func lensCuts(rel auraPath, heading, turn float64, shape vision.Shape, angle, r float64) []float64 {
	cuts := radialPathCuts([]float64{0, 1}, rel, 0, 0, r, 0, 360)
	if angle >= vision.FullCircle {
		return cuts
	}
	if shape.Mode == 3 {
		cuts = radialPathCuts(cuts, rel, 0, 0, shape.Near, 0, 360)
	}
	if turn == 0 && (shape.Mode == 1 || shape.Mode == 3) {
		cuts = angularPathCut(cuts, rel, 0, 0, heading-angle*90/math.Pi)
		return angularPathCut(cuts, rel, 0, 0, heading+angle*90/math.Pi)
	}
	x, y := rel.From.X, rel.From.Y
	dx, dy := rel.To.X-x, rel.To.Y-y
	a, b, c := dx*dx+dy*dy, x*dx+y*dy, x*x+y*y
	if a == 0 && c == 0 {
		return cuts
	}
	omega := turn * math.Pi / 180
	cuts = auraRoots(cuts, 0, a, b)
	cuts = auraRoots(cuts, omega*a, 2*omega*b, omega*c-(x*dy-y*dx))
	events := []float64{0, math.Pi, angle / 2, -angle / 2, shape.Span() / 2, -shape.Span() / 2}
	for _, u := range shape.Events(r) {
		events = append(events, u-shape.Span()/2)
	}
	if shape.Mode == 6 {
		events = append(events, (angle+math.Pi)/2, -(angle+math.Pi)/2)
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	for i, n := 1, len(cuts); i < n; i++ {
		lo, hi := cuts[i-1], cuts[i]
		mid := (lo + hi) / 2
		mx, my := x+mid*dx, y+mid*dy
		center := math.Atan2(my, mx) - heading*math.Pi/180
		bearing := func(f float64) float64 {
			px, py := x+f*dx, y+f*dy
			if px == 0 && py == 0 {
				return center - f*omega
			}
			return center + math.Atan2(mx*py-my*px, mx*px+my*py) - f*omega
		}
		left, right := bearing(lo), bearing(hi)
		for _, event := range events {
			u := event + vision.FullCircle*math.Ceil((min(left, right)-event)/vision.FullCircle)
			if u <= min(left, right) || u >= max(left, right) {
				continue
			}
			l, h := lo, hi
			for j := 0; j < 46; j++ {
				m := (l + h) / 2
				if (bearing(m) < u) == (right > left) {
					l = m
				} else {
					h = m
				}
			}
			cuts = append(cuts, (l+h)/2)
		}
	}
	if shape.Mode == 1 || shape.Mode == 3 {
		return cuts
	}
	// Between shape events the radial limit is monotone as well. Disjoint
	// ranges prove the entire cell in/out. Refine only ambiguous cells down
	// to 1e-8 of a segment, with a work cap for coincident boundaries.
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	bounds := func(f float64) (float64, float64) {
		px, py := x+dx*f, y+dy*f
		u := math.Abs(math.Remainder(math.Atan2(py, px)-heading*math.Pi/180-f*omega, vision.FullCircle))
		return math.Hypot(px, py), shape.Limit(u, r)
	}
	budget := 4096
	var refine func(float64, float64)
	refine = func(lo, hi float64) {
		if hi-lo < 1e-8 || budget <= 0 {
			return
		}
		d1, l1 := bounds(lo + (hi-lo)*1e-10)
		d2, l2 := bounds(hi - (hi-lo)*1e-10)
		if min(d1, d2) > max(l1, l2) || max(d1, d2) <= min(l1, l2) {
			return
		}
		budget--
		m := (lo + hi) / 2
		cuts = append(cuts, m)
		refine(lo, m)
		refine(m, hi)
	}
	for i, n := 1, len(cuts); i < n; i++ {
		refine(cuts[i-1], cuts[i])
	}
	return cuts
}

type sightInterval struct{ Start, End float64 }

// Refine towards the visible side, so the remembered position itself passes
// the predicate even at a strict wall edge. Isolated tangencies are not
// appearances, except for an actually occupied start or end pose.
func visibleBoundary(out, in float64, test func(float64) bool) float64 {
	if test(out) {
		return out
	}
	for i := 0; i < 42; i++ {
		mid := (out + in) / 2
		if test(mid) {
			in = mid
		} else {
			out = mid
		}
	}
	return in
}

func (p sightPass) intervals(target auraPath, region *SceneRegion) []sightInterval {
	test := func(f float64) bool {
		t := target.at(f)
		return (region == nil || tokenIntersectsRegion(t, *region)) && p.sees(p.observer.at(f), t)
	}
	cuts := p.cuts(target, region)
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	var out []sightInterval
	open := test(0)
	start, last := 0., 0.
	for i := 1; i < len(cuts); i++ {
		lo, hi := cuts[i-1], cuts[i]
		mid := (lo + hi) / 2
		inside := test(mid)
		if inside && !open {
			start = visibleBoundary(lo, mid, test)
		}
		if open && !inside {
			out = append(out, sightInterval{start, visibleBoundary(lo, last, test)})
		}
		if inside {
			last = mid
		}
		open = inside
	}
	if open {
		out = append(out, sightInterval{start, visibleBoundary(1, last, test)})
	} else if test(1) {
		out = append(out, sightInterval{1, 1})
	}
	return out
}

// A memory consumer can test an empty former location independently of
// the loaded token set, using the same executed pass and obstacle geometry.
func (p sightPass) inspectedPoint(point geom.ScenePoint) []sightInterval {
	t := Token{FloorID: p.observer.From.FloorID, X: point.X, Y: point.Y, Opacity: 1}
	return p.intervals(auraPath{t, t}, nil)
}
