package server

import (
	"math"
	geom "planar/internal/geometry"
)

// A painted area uses a bounded bit grid relative to Bounds (2 KiB).
// Missing masks keep old rectangular zones and spawn requests unchanged.
const npcMaskSize = 128

type npcMask []byte

func (m npcMask) valid() bool {
	if len(m) == 0 {
		return true
	}
	if len(m) != npcMaskSize*npcMaskSize/8 {
		return false
	}
	for _, v := range m {
		if v != 0 {
			return true
		}
	}
	return false
}
func (m npcMask) bit(x, y int) bool {
	if x < 0 || y < 0 || x >= npcMaskSize || y >= npcMaskSize {
		return false
	}
	i := y*npcMaskSize + x
	return m[i/8]&(1<<(i%8)) != 0
}
func npcGridPoint(b SceneRegion, p geom.ScenePoint) (float64, float64) {
	return (p.X - b.Left) * npcMaskSize / (b.Right - b.Left), (p.Y - b.Top) * npcMaskSize / (b.Bottom - b.Top)
}
func (m npcMask) includes(b SceneRegion, p geom.ScenePoint) bool {
	if len(m) == 0 {
		return true
	}
	if !npcContains(b, p) {
		return false
	}
	x, y := npcGridPoint(b, p)
	return m.bit(min(int(x), npcMaskSize-1), min(int(y), npcMaskSize-1))
}

// Require the centre and eight points on the token rim to fit the painted
// spawn area. The lattice already keeps the footprint inside Bounds.
func (m npcMask) fits(b SceneRegion, p geom.ScenePoint, radius float64) bool {
	if len(m) == 0 {
		return true
	}
	if !m.includes(b, p) {
		return false
	}
	for _, dir := range [...]geom.ScenePoint{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {X: .707, Y: .707}, {X: .707, Y: -.707}, {X: -.707, Y: .707}, {X: -.707, Y: -.707}} {
		if !m.includes(b, geom.ScenePoint{X: p.X + dir.X*radius, Y: p.Y + dir.Y*radius}) {
			return false
		}
	}
	return true
}

// Traverse crossed cells only when an autonomous route is committed.
// A line with both ends inside a painted area can still cross a hole.
func (z npcZone) allows(a, b geom.ScenePoint) bool {
	m := z.Mask
	if len(m) == 0 {
		return true
	}
	if !m.includes(z.Bounds, a) || !m.includes(z.Bounds, b) {
		return false
	}
	x, y := npcGridPoint(z.Bounds, a)
	u, v := npcGridPoint(z.Bounds, b)
	axis := func(start, end float64) (cell, last, step int, next, delta float64) {
		cell, last = min(int(start), npcMaskSize-1), min(int(end), npcMaskSize-1)
		if start == end {
			return cell, last, 0, math.Inf(1), 0
		}
		delta = 1 / math.Abs(end-start)
		if end < start {
			return cell, last, -1, (start - float64(cell)) * delta, delta
		}
		return cell, last, 1, (float64(cell+1) - start) * delta, delta
	}
	i, lastI, di, tx, dx := axis(x, u)
	j, lastJ, dj, ty, dy := axis(y, v)
	for i != lastI || j != lastJ {
		if j == lastJ || i != lastI && tx < ty {
			i += di
			tx += dx
		} else if i == lastI || ty < tx {
			j += dj
			ty += dy
		} else {
			i += di
			j += dj
			tx += dx
			ty += dy
		}
		if !m.bit(i, j) {
			return false
		}
	}
	return true
}
func (z npcZone) allowsPath(p geom.ScenePoint, path []geom.ScenePoint) bool {
	if len(z.Mask) == 0 {
		return true
	}
	for _, q := range path {
		if !z.allows(p, q) {
			return false
		}
		p = q
	}
	return true
}
func (scene *Scene) npcTerritory(id string) npcZone {
	if b := scene.NPCBehavior; b != nil {
		if z := b.Actors[id].Settings.Territory; z != "" {
			return b.Zones[z]
		}
	}
	return npcZone{}
}
