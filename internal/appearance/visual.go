package appearance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// visualHash serializes values made from decoded geometry and typed fields.
// encoding/json orders map keys and preserves drawing command order.
func visualHash(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // internal values contain only validated JSON data
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func validHash(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func colors(p palette) palette {
	result := make(palette, len(p))
	for k, v := range p {
		if k != "id" && k != "label" {
			result[k] = strings.ToLower(v)
		}
	}
	return result
}

func canonicalGeometry(v any) any {
	switch v := v.(type) {
	case []any:
		result := make([]any, len(v))
		for i, x := range v {
			result[i] = canonicalGeometry(x)
		}
		return result
	case string:
		if color.MatchString(v) {
			return strings.ToLower(v)
		}
	case float64:
		if v == 0 {
			return 0
		}
	}
	return v
}

func (c *Catalog) computeVisualHashes() {
	templateHashes := make(map[string]string, len(c.geometry.Templates))
	for id, cmds := range c.geometry.Templates {
		canonical := make([]any, len(cmds))
		for i, cmd := range cmds {
			canonical[i] = canonicalGeometry(cmd)
		}
		templateHashes[id] = visualHash(canonical)
	}
	paletteHashes := make(map[string]string, len(c.palettes))
	for id, p := range c.palettes {
		canonical := make([]string, 0, len(p))
		for _, row := range p {
			canonical = append(canonical, visualHash(colors(row)))
		}
		slices.Sort(canonical)
		paletteHashes[id] = visualHash(canonical)
	}
	replaceRefs := func(in map[string]string) map[string]string {
		out := make(map[string]string, len(in))
		for k, ref := range in {
			out[k] = templateHashes[ref]
		}
		return out
	}
	type anatomyVisual struct {
		Shoulders, Appendages string
		Face                  map[string]string
		BackHair, FrontHair   map[string]map[string]string
		Variables             map[string]any
	}
	anatomyHashes := map[string]string{}
	for id, a := range c.geometry.Anatomies {
		anatomyHashes[id] = visualHash(anatomyVisual{
			templateHashes[a.Shoulders], templateHashes[a.Appendages], replaceRefs(a.Face),
			map[string]map[string]string{"open": replaceRefs(a.BackHair["open"]), "covered": replaceRefs(a.BackHair["covered"])},
			map[string]map[string]string{"open": replaceRefs(a.FrontHair["open"]), "covered": replaceRefs(a.FrontHair["covered"])},
			a.Variables,
		})
	}
	// Decode raw core metadata so different JSON key order does not invalidate
	// an existing appearance.
	var ref, background any
	_ = json.Unmarshal(c.refs, &ref)
	_ = json.Unmarshal(c.background, &background)
	coreVisual := visualHash([]any{ref, background})
	for id, sp := range c.species {
		c.bodyHashes[id] = visualHash([]any{coreVisual, anatomyHashes[sp.Anatomy], c.rigs[sp.Rig]})
	}
	type accessoryVisual struct {
		Geometry, Attachment, Slot, Layer, Palette string
		Eyes                                       map[string]string
		Fit                                        *fitting
		Occupies                                   []string
		Order                                      int
	}
	for _, a := range c.accessories {
		v := accessoryVisual{
			Geometry: templateHashes[a.Geometry], Attachment: a.Attachment, Slot: a.Slot, Layer: slots[a.Slot].layer,
			Palette: paletteHashes[a.Palette], Eyes: replaceRefs(a.EyeGeometry), Occupies: a.Occupies, Order: a.Order,
		}
		if a.Fitting != "" {
			fit := c.fittings[a.Fitting]
			v.Fit = &fit
		}
		a.hash = visualHash(v)
	}
	type ruleItem struct {
		Visual    string
		Conflicts []string
	}
	item := func(id string) ruleItem {
		a := c.accessories[id]
		if a == nil {
			return ruleItem{}
		}
		var targets []string
		for _, id := range a.Conflicts {
			targets = append(targets, c.accessories[id].hash)
		}
		slices.Sort(targets)
		return ruleItem{a.hash, slices.Compact(targets)}
	}
	type slotVisual struct {
		Mode            string
		Default         ruleItem
		Probability     float64
		Accept, Exclude []string
		Pool            []string
	}
	for _, o := range c.outfits {
		rules := map[string]slotVisual{}
		flexible := 0
		for name, rule := range o.Slots {
			v := slotVisual{Mode: rule.Mode, Default: item(rule.Default)}
			switch rule.Mode {
			case "disabled":
				continue
			case "open", "pool":
				if rule.Default == "" {
					v.Probability = *rule.Chance
				} else {
					v.Probability = *rule.ReplaceChance
				}
				if v.Probability == 0 {
					if rule.Default == "" {
						continue
					}
					v.Mode = "fixed"
					break
				}
				flexible++
				v.Accept, v.Exclude = slices.Clone(rule.Accept), slices.Clone(rule.Exclude)
				slices.Sort(v.Accept)
				slices.Sort(v.Exclude)
				for _, id := range rule.Items {
					candidate := c.accessories[id]
					if candidate.hash != v.Default.Visual && matchesStyles(candidate, rule) {
						v.Pool = append(v.Pool, visualHash(item(id)))
					}
				}
				slices.Sort(v.Pool)
				v.Pool = slices.Compact(v.Pool)
			}
			rules[name] = v
		}
		limit := flexible
		if o.MaxSlotChanges != nil {
			limit = min(limit, *o.MaxSlotChanges)
		}
		if limit == 0 {
			for name, v := range rules {
				if v.Default.Visual == "" {
					delete(rules, name)
				} else {
					rules[name] = slotVisual{Mode: "fixed", Default: v.Default}
				}
			}
		}
		o.hash = visualHash([]any{templateHashes[c.geometry.Clothes[o.Clothes]], paletteHashes[o.Palette], rules, limit})
	}
}

type renderOutfit struct {
	tag
	Hash    string      `json:"hash"`
	Clothes string      `json:"clothes"`
	Tags    constraints `json:"tags"`
	Species []string    `json:"species"`
}

type renderAccessory struct {
	ID          string            `json:"id"`
	Hash        string            `json:"hash"`
	Slot        string            `json:"slot"`
	Layer       string            `json:"layer"`
	Order       int               `json:"order"`
	Attachment  string            `json:"attachment"`
	Geometry    string            `json:"geometry,omitempty"`
	EyeGeometry map[string]string `json:"eyeGeometry,omitempty"`
	Fitting     *fitting          `json:"fitting,omitempty"`
	Tags        constraints       `json:"tags,omitempty"`
	Anatomies   []string          `json:"anatomies,omitempty"`
	Rigs        []string          `json:"rigs,omitempty"`
}

func (c *Catalog) renderData() any {
	type renderAnatomy struct {
		anatomy
		VariableOrder []string `json:"variableOrder,omitempty"`
	}
	anatomies := make(map[string]renderAnatomy, len(c.geometry.Anatomies))
	for id, a := range c.geometry.Anatomies {
		anatomies[id] = renderAnatomy{a, a.varOrder}
	}
	outfits := make(map[string]renderOutfit, len(c.outfits))
	for id, o := range c.outfits {
		outfits[id] = renderOutfit{o.tag, o.hash, c.geometry.Clothes[o.Clothes], o.allowed, o.species}
	}
	accessories := make(map[string]renderAccessory, len(c.accessories))
	for id, a := range c.accessories {
		v := renderAccessory{
			ID: id, Hash: a.hash, Slot: a.Slot, Layer: slots[a.Slot].layer, Order: a.Order,
			Attachment: a.Attachment, Geometry: a.Geometry, EyeGeometry: a.EyeGeometry, Tags: a.Tags,
			Anatomies: a.Anatomies, Rigs: a.Rigs,
		}
		if a.Fitting != "" {
			fit := c.fittings[a.Fitting]
			v.Fitting = &fit
		}
		accessories[id] = v
	}
	return map[string]any{
		"format": "atlas-appearance-render-catalog", "schemaVersion": 1,
		"reference": c.refs, "backgroundDesign": c.background, "packages": c.packages,
		"species": c.species, "genders": c.genders, "eras": c.eras, "professions": c.professions,
		"bodyHashes": c.bodyHashes, "anatomies": anatomies, "rigs": c.rigs,
		"templates": c.geometry.Templates, "outfits": outfits, "accessories": accessories,
	}
}
