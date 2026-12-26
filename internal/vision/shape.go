package vision

import (
	"math"
)

const (
	FullCircle       = 2 * math.Pi
	RadialArcSamples = 128
	MaxRadialSamples = 8192
	RayAngleInset    = 1e-7
)

// The lab's six shapes are star-shaped around the token center. A single
// radial limit per direction describes them, so all rays still originate at
// the token and use the same wall/smoke indices and distance cap.
const shoulderHalf = 2 * math.Pi / 3

// The lateral maximum is independent of the near radius and cone angle.
// Compute it once, not on every moving observer's contour or action check.
var shoulderPeak = func() float64 {
	lo, hi := 0.0, math.Pi/2
	for i := 0; i < 36; i++ {
		m := (lo + hi) / 2
		if 2*(shoulderHalf-m)*math.Cos(m)-math.Sin(m) > 0 {
			lo = m
		} else {
			hi = m
		}
	}
	return (lo + hi) / 2
}()

type ShapeConfig struct {
	Mode         int     `json:"-"`
	Near, Offset float64 `json:"-"`
}

func (v VisionVisualSettings) ShapeConfig() ShapeConfig {
	return ShapeConfig{v.ShapeMode, v.NearRadius, v.ShapeOffset}
}

func (c ShapeConfig) World(size float64) ShapeConfig {
	r := max(0, size/2)
	c.Near *= r
	c.Offset *= r
	// Irrelevant parameters must not invalidate an ordinary cone.
	if c.Mode == 6 {
		c.Near = 0
	} else if c.Mode == 4 {
		c.Offset = min(c.Offset, c.Near)
	} else {
		c.Offset = 0
	}
	if c.Mode == 1 {
		c.Near = 0
	}
	return c
}

type Shape struct {
	ShapeConfig
	half, peak, width, offsetNumerator float64
}

func NewShape(c ShapeConfig, angle float64) Shape {
	if c.Mode == 4 {
		c.Offset = min(c.Offset, c.Near)
	}
	s := Shape{ShapeConfig: c, half: angle / 2}
	if angle >= FullCircle || c.Mode == 6 && c.Offset <= 0 || c.Mode != 6 && c.Near <= 0 || (c.Mode == 5 || c.Mode == 7) && s.half >= shoulderHalf {
		s.Mode = 1
	}
	if s.Mode == 7 {
		if s.half >= shoulderPeak {
			s.Mode = 5
		} else {
			s.peak = shoulderPeak
			s.width = s.shoulderRadius(s.peak) * math.Sin(s.peak)
		}
	}
	if s.Mode == 6 {
		s.offsetNumerator = s.Offset * math.Sin(s.half)
	}
	return s
}

func (s Shape) shoulderRadius(u float64) float64 {
	return s.Near * math.Sqrt(max(0, (shoulderHalf-u)/(shoulderHalf-s.half)))
}

func (s Shape) Span() float64 {
	switch s.Mode {
	case 3, 4, 6:
		return FullCircle
	case 5, 7:
		return 2 * shoulderHalf
	}
	return 2 * s.half
}

// u is the absolute angular distance from the heading, in [0, pi].
func (s Shape) Limit(u, r float64) float64 {
	if u <= s.half+1e-10 {
		return r
	}
	var d float64
	switch s.Mode {
	case 3:
		d = s.Near
	case 4:
		d = s.Offset*math.Cos(u) + math.Sqrt(max(0, s.Near*s.Near-s.Offset*s.Offset*math.Sin(u)*math.Sin(u)))
		if s.half < math.Pi/2 && u < math.Pi/2 {
			lateral := s.Near / math.Sin(u)
			if lateral*math.Cos(u) >= s.Offset {
				d = max(d, lateral)
			}
		}
	case 5, 7:
		if u >= shoulderHalf {
			return 0
		}
		if s.Mode == 7 && u < s.peak {
			d = s.width / math.Sin(u)
		} else {
			d = s.shoulderRadius(u)
		}
	case 6:
		d = s.offsetNumerator / math.Sin(u-s.half)
	}
	return min(r, d)
}

// Include the discontinuities and exact transitions in addition to the
// ordinary arc samples and obstacle endpoint events. In particular, do not
// interpolate from a far cone edge to a near shoulder across a wide angle.
func (s Shape) Events(r float64) []float64 {
	if s.Mode == 1 {
		return nil
	}
	halfSpan := s.Span() / 2
	values := []float64{s.half, s.half + RayAngleInset}
	switch s.Mode {
	case 4:
		values = append(values, math.Pi/2, math.Atan2(s.Near, s.Offset))
		if s.Near < r {
			values = append(values, math.Asin(s.Near/r))
		}
	case 5, 7:
		values = append(values, shoulderHalf-math.Pi/360)
		if s.Near > r {
			q := r / s.Near
			values = append(values, shoulderHalf-(shoulderHalf-s.half)*q*q)
		}
		if s.Mode == 7 {
			values = append(values, s.peak)
			if s.width < r {
				values = append(values, math.Asin(s.width/r))
			}
		}
	case 6:
		if q := s.offsetNumerator / r; q < 1 {
			a := math.Asin(q)
			values = append(values, s.half+a, s.half+math.Pi-a)
		}
	}
	out := make([]float64, 0, 2*len(values))
	for _, u := range values {
		if u > 0 && u < halfSpan {
			out = append(out, halfSpan-u, halfSpan+u)
		}
	}
	return out
}

// Campaign presentation settings and authoritative vision geometry.
// Animation durations never change the cost or legality of movement.
type VisionVisualSettings struct {
	PlayerConesDisabled bool    `json:"playerConesDisabled,omitempty"`
	MemoryDisabled      bool    `json:"memoryDisabled,omitempty"`
	SoftEdges           bool    `json:"softEdges"`
	RevealMS            int     `json:"revealMs"`
	AngleOverride       int     `json:"angleOverride"`
	CombatMoveMS        int     `json:"combatMoveMs"`
	EntityFade          bool    `json:"entityFade"`
	ShapeMode           int     `json:"shapeMode"`
	NearRadius          float64 `json:"nearRadius"`
	ShapeOffset         float64 `json:"shapeOffset"`
}
