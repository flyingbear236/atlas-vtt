package server

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	geom "planar/internal/geometry"
)

// Poses in a common normalized interval. Supplying two non-constant paths
// also handles a moving emitter and a moving target on the same timeline.
type auraPath struct{ From, To Token }
type auraEvent struct {
	Fraction       float64
	AreaID         string
	Source, Target Token
	Enter          bool
	Reason         string
}

func (p auraPath) at(t float64) Token {
	if t == 1 {
		return p.To
	}
	v := p.From
	v.X += (p.To.X - v.X) * t
	v.Y += (p.To.Y - v.Y) * t
	v.LookAngle += math.Remainder(p.To.LookAngle-v.LookAngle, 360) * t
	if v.LookAngle < 0 {
		v.LookAngle += 360
	}
	if v.LookAngle >= 360 {
		v.LookAngle -= 360
	}
	return v
}

func auraPoint(t Token) geom.ScenePoint { return geom.ScenePoint{X: t.X, Y: t.Y} }

// Split only at roots where the sign of a separation test can change.
func auraRoots(cuts []float64, a, b, c float64) []float64 {
	add := func(t float64) {
		if t > 0 && t < 1 {
			cuts = append(cuts, t)
		}
	}
	if a == 0 {
		if b != 0 {
			add(-c / b)
		}
	} else if d := b*b - 4*a*c; d >= 0 {
		q := -.5 * (b + math.Copysign(math.Sqrt(d), b))
		add(q / a)
		if q != 0 {
			add(c / q)
		}
	}
	return cuts
}

// A sight segment changes intersection with a fixed edge only when one
// endpoint crosses the other line. For two moving points the orientation
// of their line relative to a fixed vertex is quadratic.
func auraWallCuts(cuts []float64, e obstacleEdge, s, t auraPath) []float64 {
	return auraWallCutsAt(cuts, e, s, t, 0)
}

func auraWallCutsAt(cuts []float64, e obstacleEdge, s, t auraPath, tolerance float64) []float64 {
	cross := func(x, y, dx, dy float64) float64 { return x*dy - y*dx }
	// A rounded contact can be a few ulps off the line. For a grazing
	// approach that tiny perpendicular error can represent a long distance
	// along the path. Snap the initial determinant, preserving a second
	// root when both participants move. Sight queries keep exact roots.
	initial := func(x, y, u, v float64) float64 {
		d := cross(x, y, u, v)
		if tolerance > 0 && math.Abs(d) <= tolerance*(math.Abs(x)+math.Abs(y)+math.Abs(u)+math.Abs(v)) {
			return 0
		}
		return d
	}
	sx, sy := s.To.X-s.From.X, s.To.Y-s.From.Y
	tx, ty := t.To.X-t.From.X, t.To.Y-t.From.Y
	ex, ey := e[2]-e[0], e[3]-e[1]
	cuts = auraRoots(cuts, 0, cross(ex, ey, sx, sy), initial(ex, ey, s.From.X-e[0], s.From.Y-e[1]))
	cuts = auraRoots(cuts, 0, cross(ex, ey, tx, ty), initial(ex, ey, t.From.X-e[0], t.From.Y-e[1]))
	for i := 0; i <= 2; i += 2 {
		x, y := s.From.X-e[i], s.From.Y-e[i+1]
		u, v := t.From.X-e[i], t.From.Y-e[i+1]
		cuts = auraRoots(cuts, cross(sx, sy, tx, ty), cross(sx, sy, u, v)+cross(x, y, tx, ty), initial(x, y, u, v))
	}
	return cuts
}

type auraBarriers struct {
	index      *obstacleIndex
	categories map[obstacleEdge]map[string]bool
	category   string
}

func (a AreaEffect) barriers(ss *Session, scene *Scene, floor string) auraBarriers {
	if a.IgnoreObstacles {
		return auraBarriers{}
	}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	if a.Category != "" {
		return auraBarriers{&f.areas, f.categories, a.Category}
	}
	return auraBarriers{index: &f.vision}
}

func (w auraBarriers) within(bounds geom.AABB, fn func(obstacleEdge)) {
	if w.index == nil {
		return
	}
	w.index.within(bounds, func(e obstacleEdge) {
		if w.category == "" || w.categories[e][w.category] {
			fn(e)
		}
	})
}

func (w auraBarriers) blocked(s, t Token) bool {
	if w.index == nil || s.X == t.X && s.Y == t.Y {
		return false
	}
	a, b := auraPoint(s), auraPoint(t)
	if w.category == "" {
		return w.index.blocks(a, b)
	}
	blocked := false
	w.within(segmentBounds(a, b), func(e obstacleEdge) { blocked = blocked || e.blocks(a, b) })
	return blocked
}

// All aliases of a character contribute to one union of contact intervals.
// Tangency alone does not count. An arrival on a boundary counts as entry,
// and a subsequent departure can exit at fraction zero.
func auraCrossings(out []auraEvent, id string, r float64, w auraBarriers, source auraPath, targets []auraPath, wasInside bool, reason string) []auraEvent {
	if len(targets) == 0 || !(r > 0 && r <= maxAreaWorldRadius) {
		return out
	}
	stationary := true
	var local [12]float64
	cuts := local[:0]
	cuts = append(cuts, 0, 1)
	for _, p := range targets {
		x, y := p.From.X-source.From.X, p.From.Y-source.From.Y
		dx, dy := (p.To.X-source.To.X)-x, (p.To.Y-source.To.Y)-y
		if dx == 0 && dy == 0 && source.From.X == source.To.X && source.From.Y == source.To.Y {
			continue
		}
		stationary = false
		coord := max(1, r, math.Abs(source.From.X), math.Abs(source.From.Y), math.Abs(p.From.X), math.Abs(p.From.Y))
		tolerance := 4 * (math.Nextafter(coord, math.Inf(1)) - coord)
		// Closest approach avoids cancellation for narrow circles on long paths.
		if d := dx*dx + dy*dy; d > 0 {
			t := -(x*dx + y*dy) / d
			// A consumed root may round back to the same world pose on a short
			// remaining leg. Anchor that root at zero and keep the other
			// intersection; otherwise replanning can alternate enter/exit
			// forever without advancing either participant.
			if math.Abs(math.Hypot(x, y)-r) <= tolerance {
				if other := 2 * t; other > 0 && other < 1 {
					cuts = append(cuts, other)
				}
			} else {
				u, v := x+t*dx, y+t*dy
				if h := r*r - u*u - v*v; h >= 0 {
					half := math.Sqrt(h / d)
					for _, cut := range []float64{t - half, t + half} {
						if cut > 0 && cut < 1 {
							cuts = append(cuts, cut)
						}
					}
				} else {
					continue
				}
			}
		}
		bounds := geom.AABB{MinX: min(source.From.X, source.To.X, p.From.X, p.To.X), MinY: min(source.From.Y, source.To.Y, p.From.Y, p.To.Y), MaxX: max(source.From.X, source.To.X, p.From.X, p.To.X), MaxY: max(source.From.Y, source.To.Y, p.From.Y, p.To.Y)}
		w.within(bounds, func(e obstacleEdge) { cuts = auraWallCutsAt(cuts, e, source, p, tolerance) })
	}
	slices.Sort(cuts)
	current := targets[0]
	observe := func(at, sample float64) {
		s := source.at(sample)
		inside := false
		for _, p := range targets {
			t := p.at(sample)
			dist := math.Hypot(s.X-t.X, s.Y-t.Y)
			// A paused exit and a paused entry can share the exact same
			// coordinate. Re-reading that pose preserves the confirmed side.
			if stationary && !wasInside && math.Abs(dist-r) <= r*1e-12 {
				continue
			}
			if dist <= r*(1+1e-12) && !w.blocked(s, t) {
				inside = true
				current = p
				break
			}
		}
		if inside != wasInside {
			out = append(out, auraEvent{at, id, source.at(at), current.at(at), inside, reason})
			wasInside = inside
		}
	}
	for i := 1; i < len(cuts); i++ {
		if cuts[i] > cuts[i-1]+1e-13 {
			observe(cuts[i-1], (cuts[i]+cuts[i-1])/2)
		}
	}
	observe(1, 1)
	return out
}

func sortAuraEvents(events []auraEvent) {
	slices.SortStableFunc(events, func(a, b auraEvent) int {
		if d := cmp.Compare(a.Fraction, b.Fraction); d != 0 {
			return d
		}
		if d := strings.Compare(a.AreaID, b.AreaID); d != 0 {
			return d
		}
		return strings.Compare(a.Target.CharacterInstanceID, b.Target.CharacterInstanceID)
	})
}

// A zero-length query reconciles activation, edits and doors. A teleport
// compares only its destination to the persisted contact set.
func (ss *Session) auraEvents(scene *Scene, move *auraPath, reason string) []auraEvent {
	return ss.auraEventsAt(scene, move, reason, time.Time{})
}

func (ss *Session) auraEventsAt(scene *Scene, move *auraPath, reason string, at time.Time) []auraEvent {
	var events []auraEvent
	inCombat := ss.CombatSceneID == scene.ID
	for _, a := range scene.Areas {
		events = ss.appendAuraEventsAt(events, scene, a, move, reason, at, inCombat)
	}
	sortAuraEvents(events)
	if inCombat && len(events) > 1 {
		sortCombatAuraEvents(scene, events)
	}
	return events
}

func (ss *Session) appendAuraEventsAt(events []auraEvent, scene *Scene, a AreaEffect, move *auraPath, reason string, at time.Time, inCombat bool) []auraEvent {
	return ss.appendGroupAuraEvents(events, scene, a, move, reason, at, inCombat, nil)
}

func (ss *Session) appendGroupAuraEvents(events []auraEvent, scene *Scene, a AreaEffect, move *auraPath, reason string, at time.Time, inCombat bool, group map[string]bool) []auraEvent {
	if a.Aura == nil || a.Paused || !a.Aura.active(inCombat) {
		return events
	}
	src, ok := a.auraSourceAt(scene, at)
	if !ok {
		return events
	}
	source := auraPath{src, src}
	var only string
	if move != nil {
		if move.From.ID == src.ID {
			source = *move
		} else {
			only = move.From.CharacterInstanceID
			if only == "" || !ss.auraTarget(a.Aura, src, move.From, inCombat) {
				return events
			}
		}
	}
	floor := tokenFloorID(scene, source.To)
	radius := a.radiusWorld(scene)
	if !(radius > 0 && radius <= maxAreaWorldRadius) {
		return events
	}
	bounds := SceneRegion{Left: min(src.X, source.To.X) - radius, Right: max(src.X, source.To.X) + radius, Top: min(src.Y, source.To.Y) - radius, Bottom: max(src.Y, source.To.Y) + radius}
	groups := map[string][]auraPath{}
	add := func(t Token) {
		if tokenFloorID(scene, t) != floor || !ss.auraTarget(a.Aura, src, t, inCombat) {
			return
		}
		path := auraPath{t, t}
		if move != nil && move.From.ID == t.ID {
			path = *move
		} else if group != nil && group[t.ID] {
			path.To.X += source.To.X - source.From.X
			path.To.Y += source.To.Y - source.From.Y
		}
		if max(t.X, path.To.X) < bounds.Left || min(t.X, path.To.X) > bounds.Right || max(t.Y, path.To.Y) < bounds.Top || min(t.Y, path.To.Y) > bounds.Bottom {
			return
		}
		groups[t.CharacterInstanceID] = append(groups[t.CharacterInstanceID], path)
	}
	if only != "" {
		add(move.From)
		for ref := range ss.characterReferences[only] {
			if ref.SceneID == scene.ID && ref.TokenID != move.From.ID {
				add(scene.tokenAt(ref.TokenID, at))
			}
		}
	} else {
		for _, t := range scene.ensureRuntime().queryAt(bounds, at) {
			add(t)
		}
	}
	if len(groups) > 0 {
		w := a.barriers(ss, scene, floor)
		for cid, targets := range groups {
			if !inCombat && move != nil && scene.NPCBehavior != nil {
				scene.npcWork.AuraPairs += uint64(len(targets))
			}
			if len(targets) > 1 {
				slices.SortFunc(targets, func(a, b auraPath) int { return strings.Compare(a.From.ID, b.From.ID) })
			}
			events = auraCrossings(events, a.ID, radius, w, source, targets, a.Aura.Contacts[cid].Inside, reason)
		}
	}
	if move == nil {
		for cid, c := range a.Aura.Contacts {
			if !c.Inside || len(groups[cid]) != 0 {
				continue
			}
			// A floor change or teleport outside the search rectangle
			// still has a destination pose. Removal only drops the link.
			target := Token{CharacterInstanceID: cid}
			for ref := range ss.characterReferences[cid] {
				if ref.SceneID == scene.ID {
					t := scene.tokenAt(ref.TokenID, at)
					if ss.auraTarget(a.Aura, src, t, inCombat) && (target.ID == "" || t.ID < target.ID) {
						target = t
					}
				}
			}
			events = append(events, auraEvent{0, a.ID, src, target, false, reason})
		}
	}
	return events
}
