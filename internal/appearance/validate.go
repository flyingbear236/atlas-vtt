package appearance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var color = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)

// Reject duplicate keys before decoding into maps (including template IDs).
func checkDocument(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	count := 0
	var visit func(int) error
	visit = func(depth int) error {
		count++
		if depth > 32 || count > 300000 {
			return fmt.Errorf("pack structure limit")
		}
		token, err := dec.Token()
		if err != nil {
			return err
		}
		switch v := token.(type) {
		case float64:
			if v < -1e6 || v > 1e6 {
				return fmt.Errorf("number out of range")
			}
		case string:
			if len(v) > 20000 {
				return fmt.Errorf("string too long")
			}
		case json.Delim:
			seen := map[string]bool{}
			for i := 0; dec.More(); i++ {
				if v == '{' {
					key, err := dec.Token()
					if err != nil {
						return err
					}
					k, ok := key.(string)
					if !ok || seen[k] || len(k) > 180 || k == "__proto__" || k == "constructor" || k == "prototype" {
						return fmt.Errorf("duplicate or invalid key %q", k)
					}
					seen[k] = true
				} else if i >= 12000 {
					return fmt.Errorf("array too large")
				}
				if err := visit(depth + 1); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	return visit(0)
}

func validPalette(list []palette, keys ...string) bool {
	seen := map[string]bool{}
	for _, v := range list {
		id := v["id"]
		if !validID(id) || seen[id] || v["label"] == "" {
			return false
		}
		seen[id] = true
		for _, k := range keys {
			if !color.MatchString(v[k]) {
				return false
			}
		}
		for k, x := range v {
			if k != "id" && k != "label" && !color.MatchString(x) {
				return false
			}
		}
	}
	return len(list) > 0 && len(list) <= 256
}

func validRig(r rig) bool {
	point := func(p []float64) bool { return len(p) == 2 && p[0] >= 0 && p[0] <= 220 && p[1] >= 0 && p[1] <= 220 }
	for _, p := range [][]float64{r.Crown, r.Chin, r.Throat, r.Collar} {
		if !point(p) {
			return false
		}
	}
	for _, pair := range [][][]float64{r.Temples, r.Shoulders, r.GlassesMounts} {
		if len(pair) != 2 || !point(pair[0]) || !point(pair[1]) || pair[0][0] > pair[1][0] {
			return false
		}
	}
	if len(r.Eyes) < 1 || len(r.Eyes) > 2 || r.CheekY > 220 || r.Appendages == nil {
		return false
	}
	for _, p := range r.Eyes {
		if !point(p) || p[1] > r.CheekY {
			return false
		}
	}
	for _, a := range r.Appendages {
		if !point(a.Root) || !point(a.Tip) || slices.Equal(a.Root, a.Tip) || a.Split < 0 || a.Split > 1 {
			return false
		}
	}
	return true
}

func (c *Catalog) validate(packs []*pack) error {
	if len(c.species) > 200 || len(c.eras) > 32 || len(c.genders) > 64 {
		return fmt.Errorf("appearance catalog limit")
	}
	has := func(kind, id string) bool { return c.owners[kind+"/"+id] != "" }
	template := func(id string) bool { return has("template", id) }
	concrete := map[string]bool{}
	for _, g := range c.genders {
		concrete[g.ID] = g.ResolveTo == nil
	}
	for _, g := range c.genders {
		if g.Label == "" || len(g.HairChoices) == 0 || len(g.HairChoices) > 256 || len(g.ResolveTo) > 32 || g.ResolveTo != nil && !validFilter(g.ResolveTo, func(id string) bool { return concrete[id] }) {
			return fmt.Errorf("invalid gender %s", g.ID)
		}
		for _, h := range g.HairChoices {
			if !validID(h) {
				return fmt.Errorf("invalid hair %s", h)
			}
		}
	}
	templates, professions := 0, 0
	for _, p := range packs {
		d, g := p.Data, p.Geometry
		templates += len(g.Templates)
		professions += len(d.Professions)
		if templates > 3000 || professions > 200 {
			return fmt.Errorf("appearance catalog limit")
		}
		for _, b := range d.Backgrounds {
			if !color.MatchString(b.Color) || !color.MatchString(b.Shade) {
				return fmt.Errorf("invalid background %s", b.ID)
			}
		}
		for _, h := range d.HairColors {
			if !color.MatchString(h.Color) {
				return fmt.Errorf("invalid hair color %s", h.ID)
			}
		}
		for key, v := range d.OutfitPalettes {
			if !validPalette(v, "main", "shade", "trim") {
				return fmt.Errorf("invalid palette %s", key)
			}
		}
		for id, r := range d.RigProfiles {
			if !validRig(r) {
				return fmt.Errorf("invalid rig %s", id)
			}
		}
		for id, f := range d.HeadwearFittings {
			if f.Seat < 49 || f.Seat > 105 || f.Top < 0 || f.Top > 105 || f.Cut != nil && (*f.Cut < 0 || *f.Cut > 125) {
				return fmt.Errorf("invalid fitting %s", id)
			}
		}
		for id, list := range g.Templates {
			if list == nil || len(list) > 500 {
				return fmt.Errorf("invalid template %s", id)
			}
			for _, cmd := range list {
				if !validCommand(cmd) {
					return fmt.Errorf("invalid drawing command in %s", id)
				}
			}
		}
		for id, v := range g.Clothes {
			if !template(v) {
				return fmt.Errorf("unknown clothing template %s", id)
			}
		}
		for id, v := range g.Headwear {
			if !template(v) || !has("fit", id) {
				return fmt.Errorf("invalid headwear %s", id)
			}
		}
		for id, eyes := range g.Eyewear {
			if len(eyes) != 2 || !template(eyes["1"]) || !template(eyes["2"]) {
				return fmt.Errorf("invalid eyewear %s", id)
			}
		}
		for _, a := range d.Accessories {
			if !has("eyewear", a.ID) {
				return fmt.Errorf("unknown accessory %s", a.ID)
			}
		}
		for id, a := range g.Anatomies {
			for name, value := range a.Variables {
				if !variableName.MatchString(name) || !expression(value, false, 0) {
					return fmt.Errorf("invalid anatomy variable %s/%s", id, name)
				}
			}
			if !template(a.Shoulders) || !template(a.Appendages) {
				return fmt.Errorf("invalid anatomy %s", id)
			}
			for _, ref := range a.Face {
				if !template(ref) {
					return fmt.Errorf("unknown face %s", ref)
				}
			}
			for _, gender := range c.genders {
				if !template(a.Face[gender.ID]) && !template(a.Face["unspecified"]) && !template(a.Face["default"]) {
					return fmt.Errorf("missing face %s/%s", id, gender.ID)
				}
				for _, hair := range []map[string]map[string]string{a.BackHair, a.FrontHair} {
					for _, mode := range []string{"open", "covered"} {
						for _, ref := range hair[mode] {
							if !template(ref) {
								return fmt.Errorf("unknown hair template %s", ref)
							}
						}
						for _, shape := range gender.HairChoices {
							if !template(hair[mode][shape]) && !template(hair[mode]["default"]) {
								return fmt.Errorf("missing hair %s/%s", id, shape)
							}
						}
					}
				}
			}
		}
		for id := range d.Compatibility {
			if !has("species", id) {
				return fmt.Errorf("unknown species %s", id)
			}
		}
		for id := range d.OutfitAdditions {
			if !has("profession", id) {
				return fmt.Errorf("unknown profession %s", id)
			}
		}
	}
	for key, o := range c.outfits {
		_, era, _ := strings.Cut(key, "/")
		if !has("era", era) || !c.validOutfit(o) || len(o.Variants) > 32 {
			return fmt.Errorf("invalid outfit %s", key)
		}
		seen := map[string]bool{"base": true}
		for _, v := range o.Variants {
			if !validID(v.ID) || seen[v.ID] || v.Weight != nil && (*v.Weight < .001 || *v.Weight > 1000) || !c.validOutfit(v.overlay(o)) ||
				!validFilter(v.When.Species, func(id string) bool { return has("species", id) }) || !validFilter(v.When.Genders, func(id string) bool { return concrete[id] }) {
				return fmt.Errorf("invalid variant %s/%s", key, v.ID)
			}
			seen[v.ID] = true
		}
	}
	for key, list := range c.allowed {
		sp, era, _ := strings.Cut(key, "/")
		if !has("species", sp) || !has("era", era) {
			return fmt.Errorf("invalid compatibility %s", key)
		}
		for _, id := range list {
			if !has("outfit", id+"/"+era) {
				return fmt.Errorf("unknown outfit %s/%s", id, era)
			}
		}
	}
	for _, s := range c.species {
		if s.Label == "" || !has("anatomy", s.Anatomy) || !has("rig", s.ID) || !validPalette(s.Variations, "base", "shade", "light", "iris") || len(s.BackgroundPool) == 0 || len(s.HairPool) == 0 {
			return fmt.Errorf("invalid species %s", s.ID)
		}
		for _, id := range s.BackgroundPool {
			if !has("background", id) {
				return fmt.Errorf("unknown background %s", id)
			}
		}
		for _, id := range s.HairPool {
			if !has("hair", id) {
				return fmt.Errorf("unknown hair color %s", id)
			}
		}
		for _, era := range c.eras {
			if !has("outfit", "none/"+era.ID) {
				return fmt.Errorf("missing none outfit for %s", era.ID)
			}
			key := s.ID + "/" + era.ID
			if !slices.Contains(c.allowed[key], "none") {
				c.allowed[key] = append(c.allowed[key], "none")
			}
		}
	}
	return nil
}

func validFilter(ids []string, valid func(string) bool) bool {
	for i, id := range ids {
		if !valid(id) || slices.Contains(ids[:i], id) {
			return false
		}
	}
	return ids == nil || len(ids) > 0
}
func (c *Catalog) validOutfit(o outfit) bool {
	if o.Label == "" || c.owners["clothes/"+o.Style] == "" || c.owners["headwear/"+o.Headwear] == "" || o.Accessories == nil {
		return false
	}
	for i, id := range o.Accessories {
		if _, ok := c.accessories[id]; !ok || slices.Contains(o.Accessories[:i], id) {
			return false
		}
	}
	if o.PaletteSet == nil {
		return o.Style == "none" && o.Headwear == "none"
	}
	return len(c.palettes[*o.PaletteSet]) > 0
}

func (v variant) overlay(o outfit) outfit {
	o.Label = v.Label
	if v.Style != "" {
		o.Style = v.Style
	}
	if v.Headwear != "" {
		o.Headwear = v.Headwear
	}
	if v.PaletteSet != nil {
		o.PaletteSet = v.PaletteSet
	}
	if v.Accessories != nil {
		o.Accessories = v.Accessories
	}
	return o
}

func validCommand(cmd []any) bool {
	if len(cmd) < 3 {
		return false
	}
	switch cmd[0] {
	case "poly", "line":
		points, ok := cmd[1].([]any)
		if !ok || len(points) < 2 || len(points) > 128 || cmd[0] == "poly" && (len(points) < 3 || len(cmd) != 3) || len(cmd) > 4 {
			return false
		}
		for _, p := range points {
			if !validPoint(p) {
				return false
			}
		}
		return expression(cmd[2], true, 0) && (len(cmd) == 3 || expression(cmd[3], false, 0))
	case "ellipse", "rect", "strokeEllipse":
		if len(cmd) != 6 && len(cmd) != 7 || (cmd[0] == "strokeEllipse") != (len(cmd) == 7) {
			return false
		}
		for _, v := range cmd[1:5] {
			if !expression(v, false, 0) {
				return false
			}
		}
		return expression(cmd[5], true, 0) && (len(cmd) == 6 || expression(cmd[6], false, 0))
	case "curve":
		return len(cmd) == 7 && validPoint(cmd[1]) && validPoint(cmd[2]) && (cmd[3] == nil || validPoint(cmd[3])) && validPoint(cmd[4]) && expression(cmd[5], true, 0) && expression(cmd[6], false, 0)
	}
	return false
}
func validPoint(v any) bool {
	p, ok := v.([]any)
	return ok && len(p) == 2 && expression(p[0], false, 0) && expression(p[1], false, 0)
}

var variableName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]*$`)
var reference = regexp.MustCompile(`^\$[a-zA-Z][a-zA-Z0-9]*(\.[a-zA-Z0-9_]+)+$`)

func expression(raw any, isColor bool, depth int) bool {
	if depth >= 12 {
		return false
	}
	switch v := raw.(type) {
	case float64:
		return !isColor && v >= -2000 && v <= 2000
	case string:
		return isColor && color.MatchString(v) || len(v) < 100 && reference.MatchString(v)
	case []any:
		if len(v) < 3 || len(v) > 11 {
			return false
		}
		if isColor {
			return len(v) == 4 && v[0] == "mix" && expression(v[1], true, depth+1) && expression(v[2], true, depth+1) && expression(v[3], false, depth+1)
		}
		if v[0] != "min" && v[0] != "max" && (len(v) != 3 || v[0] != "add" && v[0] != "sub" && v[0] != "mul") {
			return false
		}
		for _, arg := range v[1:] {
			if !expression(arg, false, depth+1) {
				return false
			}
		}
		return true
	}
	return false
}
