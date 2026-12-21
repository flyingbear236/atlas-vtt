package server

import (
	"math"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

// Only full, unrestricted rows have stable indices in the directed matrix.
// A cold row never requests geometry to fill these optional slots.
func (g *npcNavigation) distant(id int, seed uint64, remaining *int) []uint16 {
	r := &g.neighbours[id]
	if r.count <= 16 {
		return nil
	}
	if !r.farReady {
		// Reserve the rest of the budget for reaching the goal and widening.
		// Never spend more than the first 2048 visits filling optional slots.
		if *remaining < maxNPCNavVisits-2048+int(r.count)-16 {
			return nil
		}
		r.farCount = 0
		for i := int(r.count) - 1; i >= 16 && int(r.farCount) < len(r.far); i-- {
			*remaining--
			if g.edges.get(id, int(r.ids[i])) == npcOpenEdge {
				r.far[r.farCount] = r.ids[i]
				r.farCount++
			}
		}
		r.farReady = true
	}
	if r.farCount <= 2 {
		return r.far[:r.farCount]
	}
	// Rotate the window over the longest known links between trips.
	start := int((seed ^ uint64(id)) % uint64(r.farCount-1))
	return r.far[start : start+2]
}

const npcHeatSlots = 2048

// Direct mapped and tagged: a collision can forget an old entry, never
// penalize an unrelated street. No timer, persistence or per-tick decay.
type npcHeat struct {
	key   uint64
	epoch uint32
	level uint8
}

func (h npcHeat) recent(key uint64, epoch uint32) uint8 {
	if h.key != key {
		return 0
	}
	return h.level >> (epoch - h.epoch)
}

type npcPreference struct {
	actor              string
	seed               uint64
	scale              float64
	epoch              uint32
	graph              *npcNavigation
	useHeat            bool
	farLinks, retained int
	splitTried         bool
}

func npcMix(v uint64) uint64 {
	v ^= v >> 30
	v *= 0xbf58476d1ce4e5b9
	v ^= v >> 27
	v *= 0x94d049bb133111eb
	return v ^ (v >> 31)
}

func (p *npcPreference) init(sc *Scene, g *npcNavigation, goal geom.ScenePoint, unix int64) {
	// Replanning a committed trip uses the same preferences without touching
	// the simulation RNG or adding anything to the persisted order.
	seed := math.Float64bits(goal.X) ^ npcMix(math.Float64bits(goal.Y))
	for i := 0; i < len(p.actor); i++ {
		seed = (seed ^ uint64(p.actor[i])) * 1099511628211
	}
	p.seed = npcMix(seed)
	p.farLinks, p.retained, p.splitTried = 0, 0, false
	p.scale = sc.MapTools.Calibration.MetersPerUnit
	if p.scale <= 0 {
		p.scale = 1
	}
	if g.heatScale != p.scale {
		g.heat = nil
		g.heatScale = p.scale
	}
	p.epoch = uint32(unix / 15)
	p.graph = g
	p.useHeat = sc.NPCBehavior == nil || !sc.NPCBehavior.IgnoreTraffic
}

// Neighbouring edges share a preference in each 16 m cell. Sample the
// midpoint so that travel in either direction has the same cost.
func (p *npcPreference) cell(a, b geom.ScenePoint) uint64 {
	x := int32(math.Floor((a.X + b.X) * (p.scale / 32)))
	y := int32(math.Floor((a.Y + b.Y) * (p.scale / 32)))
	return npcMix(uint64(uint32(x))<<32 | uint64(uint32(y)))
}

func (p *npcPreference) cost(a, b geom.ScenePoint, d float64) float64 {
	if p == nil {
		return d
	}
	key := p.cell(a, b)
	penalty := float64(npcMix(key^p.seed)&255) * (.08 / 255)
	if p.useHeat && p.graph.heat != nil {
		penalty += float64(p.graph.heat[key%npcHeatSlots].recent(key, p.epoch)) * .01
	}
	return d * (1 + penalty)
}

// Called once after danger and territory checks, never for a replan.
func (p *npcPreference) accept(sc *Scene, from geom.ScenePoint, path []geom.ScenePoint, legs int) {
	sc.npcWork.Trips++
	sc.npcWork.TripLegs += uint64(legs)
	sc.npcWork.FarLinks += uint64(p.farLinks)
	sc.npcWork.RetainedTurns += uint64(p.retained)
	if !p.useHeat || p.graph == nil {
		return
	}
	if p.graph.heat == nil {
		p.graph.heat = new([npcHeatSlots]npcHeat)
	}
	var prev uint64
	for i, to := range path {
		key := p.cell(from, to)
		from = to
		if i > 0 && key == prev {
			continue
		}
		prev = key
		h := &p.graph.heat[key%npcHeatSlots]
		level := h.recent(key, p.epoch)
		if level > 0 {
			sc.npcWork.BusyLegs++
		}
		*h = npcHeat{key: key, epoch: p.epoch, level: min(12, level+3)}
	}
}

// Keep at most one deliberate turn per trip. First take the ordinary
// farthest visible shortcut. If a two-leg alternative is materially cheaper,
// validate only that candidate, charging both tests to the original budget.
func (p *npcPreference) split(sc *Scene, floor string, presets *board.CompiledObstaclePresets, initial uint64, a geom.ScenePoint, path []geom.ScenePoint) (geom.ScenePoint, bool) {
	b := path[len(path)-1]
	direct := npcDistance(a, b)
	if direct*p.scale < 8 || sc.npcWork.EdgeChecks-initial+2 > maxNPCNavChecks {
		return geom.ScenePoint{}, false
	}
	best := p.cost(a, b, direct) * .975
	index := -1
	for i, m := range path[:len(path)-1] {
		d1, d2 := npcDistance(a, m), npcDistance(m, b)
		if min(d1, d2)*p.scale < 3 || d1+d2 > direct*1.1 {
			continue
		}
		// Leave small offsets to npcTrajectory. A cell border alone must not
		// turn a straight stretch into extra network legs.
		if math.Abs((m.X-a.X)*(b.Y-a.Y)-(m.Y-a.Y)*(b.X-a.X))*p.scale < 3*direct {
			continue
		}
		if cost := p.cost(a, m, d1) + p.cost(m, b, d2); cost < best {
			best, index = cost, i
		}
	}
	if index < 0 {
		return geom.ScenePoint{}, false
	}
	p.splitTried = true
	m := path[index]
	if index > 0 {
		sc.npcWork.EdgeChecks++
		if !sc.npcCanWalk(floor, presets, a, m) {
			return geom.ScenePoint{}, false
		}
	}
	if index < len(path)-2 {
		sc.npcWork.EdgeChecks++
		if !sc.npcCanWalk(floor, presets, m, b) {
			return geom.ScenePoint{}, false
		}
	}
	p.retained++
	return m, true
}
