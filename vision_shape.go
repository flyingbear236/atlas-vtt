package main

import "math"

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

type visionShapeConfig struct {
	mode         int
	near, offset float64
}

func (v VisionVisualSettings) shapeConfig() visionShapeConfig {
	return visionShapeConfig{v.ShapeMode, v.NearRadius, v.ShapeOffset}
}

func (c visionShapeConfig) world(size float64) visionShapeConfig {
	r := max(0, size/2)
	c.near *= r
	c.offset *= r
	// Irrelevant parameters must not invalidate an ordinary cone.
	if c.mode == 6 {
		c.near = 0
	} else if c.mode == 4 {
		c.offset = min(c.offset, c.near)
	} else {
		c.offset = 0
	}
	if c.mode == 1 {
		c.near = 0
	}
	return c
}

type visionShape struct {
	visionShapeConfig
	half, peak, width, offsetNumerator float64
}

func newVisionShape(c visionShapeConfig, angle float64) visionShape {
	if c.mode == 4 {
		c.offset = min(c.offset, c.near)
	}
	s := visionShape{visionShapeConfig: c, half: angle / 2}
	if angle >= fullCircle || c.mode == 6 && c.offset <= 0 || c.mode != 6 && c.near <= 0 || (c.mode == 5 || c.mode == 7) && s.half >= shoulderHalf {
		s.mode = 1
	}
	if s.mode == 7 {
		if s.half >= shoulderPeak {
			s.mode = 5
		} else {
			s.peak = shoulderPeak
			s.width = s.shoulderRadius(s.peak) * math.Sin(s.peak)
		}
	}
	if s.mode == 6 {
		s.offsetNumerator = s.offset * math.Sin(s.half)
	}
	return s
}

func (s visionShape) shoulderRadius(u float64) float64 {
	return s.near * math.Sqrt(max(0, (shoulderHalf-u)/(shoulderHalf-s.half)))
}

func (s visionShape) span() float64 {
	switch s.mode {
	case 3, 4, 6:
		return fullCircle
	case 5, 7:
		return 2 * shoulderHalf
	}
	return 2 * s.half
}

// u is the absolute angular distance from the heading, in [0, pi].
func (s visionShape) limit(u, r float64) float64 {
	if u <= s.half+1e-10 {
		return r
	}
	var d float64
	switch s.mode {
	case 3:
		d = s.near
	case 4:
		d = s.offset*math.Cos(u) + math.Sqrt(max(0, s.near*s.near-s.offset*s.offset*math.Sin(u)*math.Sin(u)))
		if s.half < math.Pi/2 && u < math.Pi/2 {
			lateral := s.near / math.Sin(u)
			if lateral*math.Cos(u) >= s.offset {
				d = max(d, lateral)
			}
		}
	case 5, 7:
		if u >= shoulderHalf {
			return 0
		}
		if s.mode == 7 && u < s.peak {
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
func (s visionShape) events(r float64) []float64 {
	if s.mode == 1 {
		return nil
	}
	halfSpan := s.span() / 2
	values := []float64{s.half, s.half + rayAngleInset}
	switch s.mode {
	case 4:
		values = append(values, math.Pi/2, math.Atan2(s.near, s.offset))
		if s.near < r {
			values = append(values, math.Asin(s.near/r))
		}
	case 5, 7:
		values = append(values, shoulderHalf-math.Pi/360)
		if s.near > r {
			q := r / s.near
			values = append(values, shoulderHalf-(shoulderHalf-s.half)*q*q)
		}
		if s.mode == 7 {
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
