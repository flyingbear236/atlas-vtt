package server

import (
	"fmt"
	"math"
	"math/big"
	"slices"
)

func (ss *Session) terrainArea(a AreaEffect) bool {
	if a.Paused || a.Aura != nil || ss.Ruleset.Registry.mechanics == nil {
		return false
	}
	d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]
	return d != nil && d.movementPrice
}

type terrainSpan struct {
	end        float64
	multiplier *big.Rat
}

// The disk is closed for membership, but a single point costs nothing.
// Project the existing effects at the midpoint of each open interval.
// This neither grants a real effect nor triggers entry ticks during preview.
func (ss *Session) terrainSpans(scene *Scene, path auraPath, reg EffectiveRegistry, stat string, local []EffectGrant) ([]terrainSpan, error) {
	if len(scene.Areas) == 0 || auraPoint(path.From) == auraPoint(path.To) {
		return nil, nil
	}
	c := ss.CharacterInstances[path.From.CharacterInstanceID]
	var areas []AreaEffect
	var cuts []float64
	for _, a := range scene.Areas {
		if a.FloorID != path.From.FloorID || !ss.terrainArea(a) {
			continue
		}
		d := reg.mechanics.effects[a.EffectID]
		if d.blockedBy != "" && c.hasAddressedEffect(d.blockedBy, a.Source) {
			continue
		}
		// A retained grant already covers the whole move, including a
		// re-entry. Keep it in the base projection exactly once.
		if a.RetainOnExit && slices.ContainsFunc(c.TimedEffects, func(e TimedEffect) bool {
			return e.AreaID == a.ID || e.OriginAreaID == a.ID
		}) {
			continue
		}
		points := staticAreaCuts(ss, scene, a, path)
		if len(points) == 0 {
			continue
		}
		// Walls can introduce several candidate cuts with no actual change.
		prev := false
		for i := 1; i < len(points); i++ {
			inside := a.contains(scene, path.at((points[i-1]+points[i])/2), ss.Ruleset.obstaclePlan)
			if i > 1 && inside != prev {
				cuts = append(cuts, points[i-1])
			}
			prev = inside
		}
		areas = append(areas, a)
	}
	if len(areas) == 0 {
		return nil, nil
	}
	cuts = append(cuts, 1)
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	if len(cuts) > maxManeuverBoundaries {
		return nil, fmt.Errorf("Слишком много границ на пути")
	}
	preset := reg.Presets[c.PresetID]
	base := make([]TimedEffect, 0, len(c.TimedEffects)+len(areas))
	for _, effect := range c.TimedEffects {
		if effect.AreaID == "" || !slices.ContainsFunc(areas, func(a AreaEffect) bool { return effect.AreaID == a.ID }) {
			base = append(base, effect)
		}
	}
	spans := make([]terrainSpan, 0, len(cuts))
	start := 0.
	for _, end := range cuts {
		if end <= start || end > 1 {
			continue
		}
		point := path.at((start + end) / 2)
		c.TimedEffects = base
		for _, a := range areas {
			inside := a.contains(scene, point, ss.Ruleset.obstaclePlan)
			if !inside {
				for ref := range ss.characterReferences[c.ID] {
					if ref.SceneID == scene.ID && ref.TokenID != point.ID && a.contains(scene, scene.Tokens[ref.TokenID], ss.Ruleset.obstaclePlan) {
						inside = true
						break
					}
				}
			}
			if inside {
				c.TimedEffects = append(c.TimedEffects, TimedEffect{ID: a.ID, AreaID: a.ID, EffectID: a.EffectID, Recipient: c.ID, Source: a.Source, RemainingMS: -1})
			}
		}
		state, err := projectSpatialCharacterStats(c, &preset, reg, local, nil)
		if err != nil {
			return nil, err
		}
		mult, err := budgetMultiplier(state, stat)
		if err != nil {
			return nil, err
		}
		spans = append(spans, terrainSpan{end, mult})
		start = end
	}
	return spans, nil
}

// Eliminate only floating-point noise at exact millimetre boundaries,
// as in movementCost. Leave authored fractional multipliers exact.
func terrainAmount(amount *big.Rat) *big.Rat {
	value, _ := amount.Float64()
	if math.Abs(math.Round(value)-value) < 1e-9 && value >= 1 {
		return new(big.Rat).SetFloat64(math.Round(value))
	}
	return amount
}

func terrainMultiplier(spans []terrainSpan) *big.Rat {
	total := new(big.Rat)
	start := new(big.Rat)
	for _, s := range spans {
		end := new(big.Rat).SetFloat64(s.end)
		delta := new(big.Rat).Sub(end, start)
		total.Add(total, delta.Mul(delta, s.multiplier))
		start = end
	}
	return total
}
