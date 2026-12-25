package appearance

import (
	"fmt"
	"slices"
)

// GameDomains contains only declared axes. A nil distribution means "any".
type GameDomains map[string]map[string]float64

func (c *Catalog) CheckGameValue(key, value string) error {
	if _, ok := slices.BinarySearch(c.domains[key], value); !ok {
		return fmt.Errorf("unknown game tag %s/%s", key, value)
	}
	return nil
}

// ResolveGameTags samples values, never outfits. Restrict the remaining
// domains after each choice so that at least one completion still exists.
func (c *Catalog) ResolveGameTags(raw any, domains GameDomains, allowed map[string][]string, seed string, releaseOutfit bool) (map[string]string, *Record, string, error) {
	candidates, remaining, warning, err := c.gameConstraints(raw, domains, allowed, releaseOutfit)
	if err != nil {
		return nil, nil, "", err
	}
	return c.drawGameTags(candidates, remaining, domains, seed, warning)
}

func (c *Catalog) gameConstraints(raw any, domains GameDomains, allowed map[string][]string, releaseOutfit bool) ([]*outfit, constraints, string, error) {
	var f constraints
	var err error
	if raw != nil {
		f, err = parse(raw)
		if err != nil {
			return nil, nil, "", err
		}
	} else {
		f = constraints{}
	}
	implicit := map[string]bool{}
	for _, k := range semanticTags {
		weights, declared := domains[k]
		if !declared {
			continue
		}
		values := c.domains[k]
		if ids := allowed[k]; len(ids) > 0 {
			values = ids
		}
		if weights != nil {
			var ids []string
			for _, v := range keys(weights) {
				if !slices.Contains(values, v) {
					return nil, nil, "", fmt.Errorf("недопустимый признак %s/%s", k, v)
				}
				if weights[v] > 0 {
					ids = append(ids, v)
				}
			}
			values = ids
		} else {
			implicit[k] = true
		}
		if len(values) == 0 {
			return nil, nil, "", fmt.Errorf("нет вариантов для %s", k)
		}
		f[k] = values
	}
	candidates, remaining, err := c.matchingDomains(f, implicit)
	warning := ""
	if err != nil && releaseOutfit && len(f["outfit"]) > 0 {
		warning = fmt.Sprintf("Наряд %v несовместим с новым типажом. Подобран другой наряд.", f["outfit"])
		delete(f, "outfit")
		candidates, remaining, err = c.matchingDomains(f, implicit)
	}
	if err != nil {
		return nil, nil, "", err
	}
	return candidates, remaining, warning, nil
}

func (c *Catalog) drawGameTags(candidates []*outfit, remaining constraints, domains GameDomains, seed, warning string) (map[string]string, *Record, string, error) {
	chosen := map[string]string{}
	for _, k := range semanticTags {
		weights, declared := domains[k]
		if !declared {
			continue
		}
		options := remaining[k]
		total := 0.0
		var selected string
		// Weighted reservoir over compatible IDs in canonical order.
		for _, v := range options {
			remaining[k] = []string{v}
			ok := len(candidates) == 0 && c.compatible(nil, remaining) || slices.ContainsFunc(candidates, func(o *outfit) bool { return c.compatible(o, remaining) })
			if !ok {
				continue
			}
			w := 1.0
			if weights != nil {
				w = weights[v]
			}
			total += w
			if random(seed, "game:"+k+":"+v)*total < w {
				selected = v
			}
		}
		if selected == "" {
			return nil, nil, "", fmt.Errorf("нет совместимых вариантов для %s", k)
		}
		chosen[k] = selected
		remaining[k] = []string{selected}
		candidates = slices.DeleteFunc(candidates, func(o *outfit) bool { return !c.compatible(o, remaining) })
	}
	// A visual hint may itself be a list. A subset may remain after the
	// game draw, so pass the compatible candidates straight to the renderer.
	record, err := c.materializeMatched(remaining, candidates, seed, nil)
	return chosen, record, warning, err
}

type GameValue struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Species []string `json:"species,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// Only expose labels and compatibility, never the drawing geometry.
func (c *Catalog) GameValues(key string, allowed []string) []GameValue {
	var result []GameValue
	for _, id := range c.domains[key] {
		v := GameValue{ID: id}
		switch key {
		case "species":
			v.Name = c.species[id].Label
		case "gender":
			v.Name = c.genders[id].Label
		case "age":
			v.Name = c.ages[id].Label
		case "profession":
			v.Name = c.professions[id].Label
		case "era":
			v.Name = c.eras[id].Label
		case "variation":
			for _, sp := range keys(c.species) {
				for _, p := range c.species[sp].Variations {
					if p["id"] == id {
						v.Species = append(v.Species, sp)
						v.Name = p["label"]
					}
				}
			}
		}
		if v.Name == "" {
			v.Name = id
		}
		if len(allowed) > 0 && !slices.Contains(allowed, id) {
			v.Reason = "ruleset"
		}
		result = append(result, v)
	}
	return result
}

func (c *Catalog) GameOptions(raw any, domains GameDomains, allowed map[string][]string, release bool) (map[string][]GameValue, string, error) {
	outfits, f, warning, err := c.gameConstraints(raw, domains, allowed, release)
	if err != nil {
		return nil, "", err
	}
	result := map[string][]GameValue{}
	for _, k := range semanticTags {
		values := c.GameValues(k, allowed[k])
		prev := f[k]
		for i, v := range values {
			if v.Reason != "" {
				continue
			}
			f[k] = []string{v.ID}
			if len(outfits) == 0 && !c.compatible(nil, f) || len(outfits) > 0 && !slices.ContainsFunc(outfits, func(o *outfit) bool { return c.compatible(o, f) }) {
				values[i].Reason = "incompatible"
			}
			if w, ok := domains[k]; ok && w != nil && w[v.ID] == 0 && values[i].Reason == "" {
				values[i].Reason = "zero_weight"
			}
		}
		f[k] = prev
		result[k] = values
	}
	return result, warning, nil
}

// GameRulePossible restricts an already declared distribution. It must not
// introduce a tag which was absent or had zero weight.
func (c *Catalog) GameRulePossible(raw any, domains GameDomains, allowed map[string][]string, release bool, when map[string]string) bool {
	for k, v := range when {
		w, ok := domains[k]
		if !ok || w != nil && w[v] <= 0 {
			return false
		}
	}
	outfits, f, _, err := c.gameConstraints(raw, domains, allowed, release)
	if err != nil {
		return false
	}
	for k, v := range when {
		if !slices.Contains(f[k], v) {
			return false
		}
		f[k] = []string{v}
	}
	return len(outfits) == 0 && c.compatible(nil, f) || slices.ContainsFunc(outfits, func(o *outfit) bool { return c.compatible(o, f) })
}
func (c *Catalog) CheckGameTags(raw any, domains GameDomains, allowed map[string][]string, release bool) error {
	_, _, _, err := c.gameConstraints(raw, domains, allowed, release)
	return err
}
