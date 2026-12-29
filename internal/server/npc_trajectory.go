package server

import (
	"hash/fnv"
	"math"
	"math/rand/v2"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

// Movement walls already have a spatial index. Index floor outlines once
// too, including holes, so measuring a street doesn't scan the entire map.
func (g *npcFloorGeometry) npcAreaEdges() *obstacleIndex {
	if g.areaEdges != nil {
		return g.areaEdges
	}
	ix := &obstacleIndex{}
	addRing := func(ring []geom.ScenePoint, reverse bool) {
		for i, a := range ring {
			b := ring[(i+1)%len(ring)]
			if reverse {
				a, b = b, a
			}
			ix.edges = append(ix.edges, obstacleEdge{a.X, a.Y, b.X, b.Y})
		}
	}
	add := func(p geom.Polygon, reverse bool) {
		addRing(p.Outer, reverse)
		for _, hole := range p.Holes {
			addRing(hole, reverse)
		}
	}
	if g.floor.WalkableMode != board.WalkableModeUnrestricted {
		for _, c := range g.floor.WalkableComponents {
			add(c.Polygon, g.floor.WalkableMode == board.WalkableModeExclude)
		}
	}
	for _, p := range renderPolygons(g.floor) {
		add(p, false)
	}
	ix.buildTree()
	g.areaEdges = ix
	return ix
}

// Measure perpendicular to the path. Rays only suggest a lateral target.
// The authoritative segment checks below decide which moves are legal.
type npcCorridor struct {
	walls, areas *obstacleIndex
	territory    *SceneRegion
	reach        float64
}

// Detect travel along a movement boundary, even when both graph nodes
// lie exactly on the edge (a ray ignores hits at its origin). Normalized
// outer rings and holes wind in opposite directions, so the positive
// cross-product side of either directed edge is land. Reversing travel
// reverses the sign relative to the path, keeping the same physical bank.
func (c npcCorridor) bankSide(a, b geom.ScenePoint, near float64) float64 {
	if len(c.areas.nodes) == 0 {
		return 0
	}
	dx, dy := b.X-a.X, b.Y-a.Y
	length2 := dx*dx + dy*dy
	if length2 == 0 {
		return 0
	}
	mid := board.InterpolatePoint(a, b, .5)
	best, side := near*near, 0.
	c.areas.within(circleBounds(mid, near), func(e obstacleEdge) {
		ex, ey := e[2]-e[0], e[3]-e[1]
		edge2 := ex*ex + ey*ey
		dot := dx*ex + dy*ey
		// Ignore a transverse crossing or a tip beyond the segment.
		if edge2 == 0 || dot*dot < .96*length2*edge2 {
			return
		}
		x, y := mid.X-e[0], mid.Y-e[1]
		if along := x*ex + y*ey; along < 0 || along > edge2 {
			return
		}
		cross := ex*y - ey*x
		if cross < -geom.Quantum*math.Sqrt(edge2) {
			return
		}
		if distance2 := cross * cross / edge2; distance2 < best {
			best, side = distance2, math.Copysign(1, dot)
		}
	})
	return side
}

func (c npcCorridor) space(p geom.ScenePoint, x, y float64) float64 {
	ray := spatialRay{p, x, y, 1 / x, 1 / y}
	d := c.reach
	if b := c.territory; b != nil {
		if x > 0 {
			d = min(d, (b.Right-p.X)/x)
		} else if x < 0 {
			d = min(d, (b.Left-p.X)/x)
		}
		if y > 0 {
			d = min(d, (b.Bottom-p.Y)/y)
		} else if y < 0 {
			d = min(d, (b.Top-p.Y)/y)
		}
	}
	for _, ix := range [...]*obstacleIndex{c.walls, c.areas} {
		if len(ix.nodes) > 0 {
			d = ix.rayLength(len(ix.nodes)-1, ray, d)
		}
	}
	return max(0, d)
}

// Vary only autonomous travel. The destination, persisted order, next activity
// and cached graph are unchanged. Replanning to the same point reuses the
// token's side, offset and corner radius without advancing the behaviour RNG.
func (sc *Scene) npcTrajectory(ss *Session, t Token, speed float64, boundary *SceneRegion, path []geom.ScenePoint) []geom.ScenePoint {
	if len(path) == 0 {
		return path
	}
	from, goal := auraPoint(t), path[len(path)-1]
	unit := 1 / sc.MapTools.Calibration.MetersPerUnit
	if math.IsInf(unit, 0) || unit <= 0 {
		unit = max(1, t.Size/2)
	}
	length := npcDistance(from, goal)
	minChord := max(unit, sc.npcBaseSpeed(speed)*.1)
	if len(path) == 1 && length < min(16*unit, 4*minChord) {
		return path
	}
	npcGeometry(ss, sc, t.FloorID)
	g := sc.npcFloors[t.FloorID]
	corridor := npcCorridor{areas: g.npcAreaEdges(), territory: boundary, reach: 14 * unit}
	bank := corridor.bankSide(from, path[0], 1.5*unit)
	if len(path) == 1 && length < 16*unit && bank == 0 {
		return path
	}
	h := fnv.New64a()
	h.Write([]byte(t.ID))
	random := rand.NewPCG(h.Sum64()^math.Float64bits(goal.X), math.Float64bits(goal.Y))
	rng := rand.New(random)
	side := 1.
	if rng.IntN(2) == 0 {
		side = -1
	}
	// Each trip keeps its relative position across the usable width.
	lane := .5 + side*(.05+.12*rng.Float64())
	radius := (6 + 6*rng.Float64()) * unit
	var walls obstacleIndex
	if g.collisions && g.floor.Obstacles != nil {
		walls = sc.obstacleIndex(g.floor, g.presets)
	}
	corridor.walls = &walls
	limits := ss.movementLimits(t, "move")

	// The old suffix is always a safe fallback. Validate both joins in travel
	// order (including one-way walls) before replacing even a single corner.
	remaining := 48
	allowed := func(a, b geom.ScenePoint) bool {
		if remaining == 0 || (boundary != nil && !npcContains(*boundary, b)) ||
			math.Abs(b.X) > geom.MaxSceneDimension || math.Abs(b.Y) > geom.MaxSceneDimension {
			return false
		}
		remaining--
		sc.npcWork.OffsetChecks++
		return sc.obstaclesAllowMovement(limits.presets, t.FloorID, a, b, limits.passage) &&
			canMoveTokenThroughAreas(sc, t.FloorID, a, b)
	}
	if len(path) == 1 {
		mid := geom.ScenePoint{X: (from.X + goal.X) / 2, Y: (from.Y + goal.Y) / 2}
		dx, dy := goal.X-from.X, goal.Y-from.Y
		nx, ny := -dy/length, dx/length
		if bank != 0 {
			fraction := lane
			if bank < 0 {
				fraction = 1 - lane
			}
			// Keep the middle half parallel to the bank instead of drifting
			// back to the water immediately after the midpoint.
			offset := fraction * min(.25*length, corridor.space(mid, nx*bank, ny*bank))
			for _, scale := range [...]float64{1, .5, .22} {
				d := bank * offset * scale
				if math.Abs(d) < .15*unit {
					break
				}
				p := geom.ScenePoint{X: mid.X + nx*d, Y: mid.Y + ny*d}
				if length >= max(16*unit, 4*minChord) {
					a := geom.ScenePoint{X: p.X - dx*.25, Y: p.Y - dy*.25}
					b := geom.ScenePoint{X: p.X + dx*.25, Y: p.Y + dy*.25}
					if allowed(from, a) && allowed(a, b) && allowed(b, goal) {
						sc.npcWork.OffsetPaths++
						return []geom.ScenePoint{a, b, goal}
					}
				}
				if allowed(from, p) && allowed(p, goal) {
					sc.npcWork.OffsetPaths++
					return []geom.ScenePoint{p, goal}
				}
			}
			return path
		}
		left, right := corridor.space(mid, nx, ny), corridor.space(mid, -nx, -ny)
		offset := lane*(left+right) - right
		offset = math.Copysign(min(math.Abs(offset), .16*length), offset)
		// A nearby obstacle can block a join on the preferred side.
		other := min(.16*length, left*lane)
		if offset > 0 {
			other = -min(.16*length, right*(1-lane))
		}
		for _, d := range [...]float64{offset, offset * .5, other, other * .5} {
			if math.Abs(d) < .15*unit {
				continue
			}
			p := geom.ScenePoint{X: mid.X + nx*d, Y: mid.Y + ny*d}
			if allowed(from, p) && allowed(p, goal) {
				sc.npcWork.OffsetPaths++
				return []geom.ScenePoint{p, goal}
			}
		}
		return path
	}

	// At most two extra legs per trip, independent of graph size. Use the
	// original centreline to compute normals so lateral drift cannot accumulate.
	extra := min(2, maxNPCPathPoints-len(path))
	priority := [2]int{}
	if extra > 0 && len(path) > 3 {
		priority = npcTurnPriority(from, path, unit, minChord)
	}
	out := make([]geom.ScenePoint, 0, len(path)+extra)
	prev, at := from, from
	changed := false
	for i, p := range path[:len(path)-1] {
		if remaining < 2 {
			out = append(out, path[i:len(path)-1]...)
			break
		}
		next := path[i+1]
		incoming := bank
		bank = corridor.bankSide(p, next, 1.5*unit)
		land := incoming + bank
		in, exit := npcDistance(prev, p), npcDistance(p, next)
		shorter := min(in, exit)
		if shorter < geom.Quantum || (shorter < 2*unit && land == 0) {
			out = append(out, p)
			at, prev = p, p
			continue
		}
		ux, uy := (p.X-prev.X)/in, (p.Y-prev.Y)/in
		vx, vy := (next.X-p.X)/exit, (next.Y-p.Y)/exit
		norm := math.Hypot(ux+vx, uy+vy)
		if norm < .3 {
			out = append(out, p)
			at, prev = p, p
			continue
		}
		nx, ny := -(uy+vy)/norm, (ux+vx)/norm
		cross := ux*vy - uy*vx
		outside := -math.Copysign(1, cross)
		dot := ux*vx + uy*vy
		if land != 0 {
			outside = math.Copysign(1, land)
		} else if dot > .999 {
			outside = side
		}
		// A shortest path turns around a tip on the inside. Measure the
		// available space on the outside, along the angle bisector.
		fraction := lane
		if outside < 0 {
			fraction = 1 - lane
		}
		room := corridor.space(p, nx*outside, ny*outside)
		amount := min(room, .74*shorter) * fraction
		if land != 0 {
			// Closely spaced vertices on a digitized shoreline shouldn't
			// pull a whole run back onto the boundary. Taper at its ends.
			if incoming == 0 || i == 0 {
				room = min(room, .65*in)
			}
			if bank == 0 || i == len(path)-2 {
				room = min(room, .65*exit)
			}
			amount = room * fraction
		}
		// If we only have one point for this corner, a large outward
		// shift can sharpen the turn instead of rounding it.
		if extra > 0 && i >= priority[2-extra] && dot < .91 && remaining >= 3 && amount >= .3*unit {
			bend := npcBend{
				prev: prev, tip: p, next: next, at: at, nx: nx, ny: ny, dot: dot,
				offset: outside * amount, span: min(.36*shorter, max(radius, amount*1.35)*math.Sqrt((1-dot)/2)),
			}
			before := len(out)
			out = bend.appendTo(out, extra, i == len(path)-2, minChord, allowed)
			if len(out) > before {
				extra -= len(out) - before - 1
				at, prev = out[len(out)-1], p
				changed = true
				sc.npcWork.RoundedTurns++
				continue
			}
		}
		if dot < .8 && land == 0 {
			amount = min(amount, .2*shorter)
		}
		chosen := p
		for _, factor := range [...]float64{1, .5, .22, -1} {
			if factor < 0 {
				if land != 0 {
					break
				}
				amount = min(corridor.space(p, -nx*outside, -ny*outside), .74*shorter) * (1 - fraction)
			}
			d := outside * factor * amount
			if math.Abs(d) < .15*unit {
				continue
			}
			q := geom.ScenePoint{X: p.X + nx*d, Y: p.Y + ny*d}
			if allowed(at, q) && allowed(q, next) {
				chosen = q
				changed = true
				break
			}
		}
		out = append(out, chosen)
		at, prev = chosen, p
	}
	if !changed {
		return path
	}
	sc.npcWork.OffsetPaths++
	return append(out, goal)
}

// Reserve the limited extra steps for the two sharpest usable turns. If
// one doesn't fit, later turns can still spend its slot.
func npcTurnPriority(from geom.ScenePoint, path []geom.ScenePoint, unit, minChord float64) [2]int {
	first, second := 0, 0
	best, runnerUp := .91, .91
	for i, p := range path[:len(path)-1] {
		next := path[i+1]
		ux, uy, vx, vy := p.X-from.X, p.Y-from.Y, next.X-p.X, next.Y-p.Y
		from = p
		in, exit := math.Hypot(ux, uy), math.Hypot(vx, vy)
		if min(in, exit) < max(2*unit, minChord/.72) {
			continue
		}
		dot := (ux*vx + uy*vy) / (in * exit)
		if dot < -.955 {
			continue
		}
		if dot < best {
			second, runnerUp = first, best
			first, best = i, dot
		} else if dot < runnerUp {
			second, runnerUp = i, dot
		}
	}
	if runnerUp == .91 {
		second = first
	}
	return [2]int{min(first, second), max(first, second)}
}

type npcBend struct {
	prev, tip, next, at       geom.ScenePoint
	nx, ny, dot, offset, span float64
}

// A chord starts the turn before the original tip. Commit only after
// checking the whole replacement, including the join to the unmodified suffix.
func (t npcBend) appendTo(out []geom.ScenePoint, extra int, last bool, minChord float64, allowed func(geom.ScenePoint, geom.ScenePoint) bool) []geom.ScenePoint {
	for _, scale := range [...]float64{1, .55, .3} {
		d, h := t.offset*scale, t.span*scale
		if 2*h < minChord {
			break
		}
		nx, ny := t.nx, t.ny
		mid := geom.ScenePoint{X: t.tip.X + nx*d, Y: t.tip.Y + ny*d}
		a := geom.ScenePoint{X: mid.X - ny*h, Y: mid.Y + nx*h}
		b := geom.ScenePoint{X: mid.X + ny*h, Y: mid.Y - nx*h}
		// On the last bend a spare point can split a sharp turn into thirds.
		if extra == 2 && last && t.dot < .8 && h >= minChord {
			sag := math.Copysign(min(.45*math.Abs(d), h*math.Tan(math.Acos(max(-1, t.dot))/6)), d)
			enter := geom.ScenePoint{X: a.X - nx*sag, Y: a.Y - ny*sag}
			leave := geom.ScenePoint{X: b.X - nx*sag, Y: b.Y - ny*sag}
			if allowed(t.at, enter) && allowed(enter, mid) && allowed(mid, leave) && allowed(leave, t.next) {
				return append(out, enter, mid, leave)
			}
		}
		rejoin := extra == 2 && (last || scale < 1)
		entryOK := allowed(t.at, a)
		if (!entryOK && !rejoin) || !allowed(a, b) {
			continue
		}
		exitOK := allowed(b, t.next)
		if entryOK && exitOK {
			return append(out, a, b)
		}
		// A distant obstruction can block a wide chord's approach or exit.
		// Return to the original leg before that obstruction.
		if rejoin && entryOK {
			join := board.InterpolatePoint(t.tip, t.next, .4)
			if npcDistance(b, join) >= minChord && allowed(b, join) && allowed(join, t.next) {
				return append(out, a, b, join)
			}
		} else if rejoin && exitOK {
			join := board.InterpolatePoint(t.tip, t.prev, .4)
			if npcDistance(join, a) >= minChord && allowed(t.at, join) && allowed(join, a) {
				return append(out, join, a, b)
			}
		}
	}
	return out
}
