package appearance

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var color = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)

// Reject duplicate keys before decoding into maps (including template IDs).
// Wardrobe conversion also collects qualified asset references in this pass.
func checkDocument(data []byte, refs map[string]bool) error {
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
			if refs != nil {
				if pkg, _, ok := strings.Cut(v, ":"); ok && validID(pkg) {
					refs[pkg] = true
				}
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
		if !validColors(colors(v), keys...) {
			return false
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
	if len(r.Ears) > 8 || r.CheekY <= r.Eyes[0][1] {
		return false
	}
	for _, ear := range r.Ears {
		if !point(ear) {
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

// Wardrobes can name eras and professions directly in filters. Explicit
// declarations from any installed pack take precedence over inferred labels.
func (c *Catalog) inferWardrobeTags() {
	labels := map[string]string{
		"medieval": "Средневековье", "modern": "Современность", "futuristic": "Будущее",
		"bandit": "Бандит", "soldier": "Солдат", "guard": "Стражник", "wizard": "Маг",
		"shooter": "Стрелок", "fighter": "Боец", "scientist": "Учёный", "undead": "Нежить",
		"villager": "Житель деревни", "citizen": "Горожанин",
	}
	add := func(dst map[string]tag, ids []string) {
		for _, id := range ids {
			if _, exists := dst[id]; !exists && validID(id) {
				dst[id] = tag{ID: id, Label: cmp.Or(labels[id], id)}
			}
		}
	}
	infer := func(tags constraints) {
		add(c.eras, tags["era"])
		add(c.professions, tags["profession"])
	}
	for _, o := range c.outfits {
		infer(o.Tags)
	}
	for _, a := range c.accessories {
		infer(a.Tags)
	}
}

func (c *Catalog) validate() error {
	c.inferWardrobeTags()
	if len(c.ages) > 32 || len(c.species) > 200 || len(c.eras) > 32 || len(c.professions) > 200 || len(c.genders) > 64 ||
		len(c.geometry.Templates) > 3000 || len(c.outfits) > 4000 || len(c.accessories) > 4000 {
		return fmt.Errorf("appearance catalog limit")
	}
	var ref struct {
		Canvas struct{ Width, Height int }
	}
	if err := json.Unmarshal(c.refs, &ref); err != nil || ref.Canvas.Width != 220 || ref.Canvas.Height != 220 ||
		!validBackgroundDesign(c.background) || c.defaults == nil {
		return fmt.Errorf("invalid core rendering data")
	}
	for id, g := range c.genders {
		if !validLabel(g.Label) {
			return fmt.Errorf("invalid gender %s", id)
		}
		if len(g.ResolveTo) > 32 || !validFilter(g.ResolveTo, func(id string) bool {
			other, exists := c.genders[id]
			return exists && other.ResolveTo == nil
		}) {
			return fmt.Errorf("invalid gender choices for %s", id)
		}
	}
	for id, v := range c.backgrounds {
		if !validLabel(v.Label) || !color.MatchString(v.Color) || !color.MatchString(v.Shade) {
			return fmt.Errorf("invalid background %s", id)
		}
	}
	for id, v := range c.hairColors {
		if !color.MatchString(v.Color) || v.Shade != "" {
			return fmt.Errorf("invalid hair color %s", id)
		}
	}
	for id, v := range c.palettes {
		if !validPalette(v, "main", "shade", "trim") {
			return fmt.Errorf("invalid palette %s", id)
		}
	}
	for id, r := range c.rigs {
		if !validRig(r) {
			return fmt.Errorf("invalid rig %s", id)
		}
	}
	for id, f := range c.fittings {
		if f.Seat < 49 || f.Seat > 105 || f.Top < 0 || f.Top > 105 || f.Cut != nil && (*f.Cut < 0 || *f.Cut > 125) {
			return fmt.Errorf("invalid fitting %s", id)
		}
	}
	c.clothFields = map[string][]string{}
	bodyRefs := map[string][]string{}
	for id, cmds := range c.geometry.Templates {
		if cmds == nil || len(cmds) > 500 {
			return fmt.Errorf("invalid template %s", id)
		}
		cloth := map[string]bool{}
		body := map[string]bool{}
		for _, cmd := range cmds {
			if !validCommand(cmd) {
				return fmt.Errorf("invalid drawing command in %s", id)
			}
			for _, ref := range expressionRefs(cmd, "$") {
				if name, ok := strings.CutPrefix(ref, "cloth."); ok {
					cloth[name] = true
				} else {
					body[ref] = true
				}
			}
		}
		bodyRefs[id] = keys(body)
		c.clothFields[id] = keys(cloth)
	}
	for id, ref := range c.geometry.Clothes {
		if !c.ref(c.owners["clothes/"+id], "template", ref) {
			return fmt.Errorf("invalid clothing template for %s: %s", id, ref)
		}
	}
	variations := map[string]bool{}
	profileAges := map[string]bool{}
	for id, s := range c.species {
		pkg := c.owners["species/"+id]
		if !validLabel(s.Label) || !validPalette(s.Variations, "base", "shade", "light", "iris") ||
			len(s.BackgroundPool) == 0 || !validFilter(s.BackgroundPool, func(id string) bool { return c.ref(pkg, "background", id) }) {
			return fmt.Errorf("%s: invalid species %s", pkg, id)
		}
		for age, prof := range s.Profiles {
			profileAges[age] = true
			if c.ages[age].ID == "" || !c.ref(pkg, "anatomy", prof.Anatomy) || !c.ref(pkg, "rig", prof.Rig) ||
				!validFilter(prof.HairPool, func(id string) bool { return c.ref(pkg, "hair", id) }) {
				return fmt.Errorf("%s: invalid profile %s/%s", pkg, id, age)
			}
		}
		for _, v := range s.Variations {
			variations[v["id"]] = true
		}
	}
	c.domains = map[string][]string{
		"species": keys(c.species), "age": keys(profileAges), "era": keys(c.eras), "profession": keys(c.professions),
		"variation": keys(variations),
	}
	for _, id := range keys(c.genders) {
		if c.genders[id].ResolveTo == nil {
			c.domains["gender"] = append(c.domains["gender"], id)
		}
	}
	for id, a := range c.geometry.Anatomies {
		if err := c.validateAnatomy(id, a, bodyRefs); err != nil {
			return err
		}
	}
	for _, sp := range c.species {
		skin := commonColors(sp.Variations)
		for age, prof := range sp.Profiles {
			a := c.geometry.Anatomies[prof.Anatomy]
			if !hasFields(skin, a.skinFields) {
				return fmt.Errorf("%s/%s: missing skin colors for %s", sp.ID, age, prof.Anatomy)
			}
			if a.needsHair && len(prof.HairPool) == 0 {
				return fmt.Errorf("%s/%s: missing hairPool", sp.ID, age)
			}
		}
	}
	for _, a := range c.accessories {
		if err := c.validateAccessory(a); err != nil {
			return err
		}
	}
	for _, o := range c.outfits {
		if err := c.compileOutfit(o); err != nil {
			return err
		}
	}
	c.computeVisualHashes()
	return nil
}

func validBackgroundDesign(data json.RawMessage) bool {
	var design struct {
		Radial struct {
			Geometry []float64
			Stops    [][]any
		}
		Grain struct {
			Count              int
			SeedSuffix         string
			Colors             []string
			MinSize, SizeRange float64
		}
		Commands [][]any
	}
	if decodeStrict(data, &design) != nil || len(design.Radial.Geometry) != 6 ||
		design.Radial.Geometry[2] < 0 || design.Radial.Geometry[5] < 0 ||
		len(design.Radial.Stops) < 2 || len(design.Radial.Stops) > 32 ||
		design.Grain.Count < 0 || design.Grain.Count > 8192 || len(design.Grain.SeedSuffix) > 80 ||
		len(design.Grain.Colors) != 2 || !color.MatchString(design.Grain.Colors[0]) || !color.MatchString(design.Grain.Colors[1]) ||
		design.Grain.MinSize < 0 || design.Grain.SizeRange < 0 || design.Commands == nil || len(design.Commands) > 500 {
		return false
	}
	for _, stop := range design.Radial.Stops {
		if len(stop) != 2 {
			return false
		}
		offset, ok := stop[0].(float64)
		if !ok || offset < 0 || offset > 1 || !expression(stop[1], true, 0) {
			return false
		}
	}
	return !slices.ContainsFunc(design.Commands, func(cmd []any) bool { return !validCommand(cmd) })
}

func (c *Catalog) validateAnatomy(id string, a anatomy, bodyRefs map[string][]string) error {
	pkg := c.owners["anatomy/"+id]
	skin := map[string]bool{}
	template := func(ref string) bool {
		if !c.ref(pkg, "template", ref) || len(c.clothFields[ref]) != 0 {
			return false
		}
		for _, field := range bodyRefs[ref] {
			switch root, key, _ := strings.Cut(field, "."); root {
			case "hair":
				a.needsHair = true
			case "var":
				if _, ok := a.Variables[key]; !ok {
					return false
				}
			case "skin":
				skin[key] = true
			}
		}
		return true
	}
	if !template(a.Shoulders) || !template(a.Appendages) {
		return fmt.Errorf("invalid shoulders or appendages for %s", id)
	}
	for name, value := range a.Variables {
		if !variableName.MatchString(name) || !expression(value, false, 0) {
			return fmt.Errorf("invalid anatomy variable %s/%s", id, name)
		}
	}
	var err error
	a.varOrder, err = variableOrder(a.Variables)
	if err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	if len(a.TraitGroups) > maxTraitGroups {
		return fmt.Errorf("%s: too many trait groups", id)
	}
	seen := map[string]bool{}
	for _, group := range a.TraitGroups {
		if !validID(group.ID) || seen[group.ID] || !validProbability(group.Chance) || len(group.Items) == 0 || len(group.Items) > 256 {
			return fmt.Errorf("%s: invalid or duplicate trait group %q", id, group.ID)
		}
		seen[group.ID] = true
		if err := c.validateConditions(group.Tags, generationConditions{}); err != nil {
			return fmt.Errorf("%s/%s: %w", id, group.ID, err)
		}
		variants := map[string]bool{}
		for _, item := range group.Items {
			if !validID(item.ID) || variants[item.ID] || item.Weight <= 0 || len(item.Layers) == 0 {
				return fmt.Errorf("%s/%s: invalid or duplicate trait %q", id, group.ID, item.ID)
			}
			variants[item.ID] = true
			for _, layers := range []map[string]string{item.Layers, item.Covered} {
				for stage, ref := range layers {
					if !slices.Contains([]string{"back", "appendages", "markings", "features", "front"}, stage) || !template(ref) {
						return fmt.Errorf("%s/%s/%s: invalid trait layer %s/%s", id, group.ID, item.ID, stage, ref)
					}
				}
			}
		}
	}
	slices.SortFunc(a.TraitGroups, func(x, y traitGroup) int {
		if x.Order != y.Order {
			return cmp.Compare(x.Order, y.Order)
		}
		return cmp.Compare(x.ID, y.ID)
	})
	for _, ref := range a.FaceBase {
		if !template(ref) {
			return fmt.Errorf("%s: invalid face base template %s", id, ref)
		}
	}
	for _, ref := range a.Face {
		if !template(ref) {
			return fmt.Errorf("%s: invalid face template %s", id, ref)
		}
	}
	for _, g := range c.genders {
		if g.ResolveTo == nil && (!template(a.FaceBase[g.ID]) || !template(a.Face[g.ID])) {
			return fmt.Errorf("missing face layers for %s/%s", id, g.ID)
		}
	}
	a.skinFields = keys(skin)
	c.geometry.Anatomies[id] = a
	return nil
}

func (c *Catalog) validateConditions(tags constraints, conditions generationConditions) error {
	if conditions.RequiresThemes != nil {
		return fmt.Errorf("requiresThemes is reserved for campaign conditions")
	}
	for k, list := range tags {
		domain := c.domains[k]
		if domain == nil || len(list) == 0 || !validFilter(list, func(v string) bool {
			_, ok := slices.BinarySearch(domain, v)
			return ok
		}) {
			return fmt.Errorf("invalid semantic filter %s", k)
		}
	}
	return nil
}

func (c *Catalog) validateAccessory(a *accessory) error {
	slot, ok := slots[a.Slot]
	if !ok || !validLabel(a.Label) || !validWeight(a.Weight) || a.Order < -1000 || a.Order > 1000 ||
		!validFilter(a.Styles, validID) {
		return fmt.Errorf("invalid accessory %s", a.ID)
	}
	if err := c.validateConditions(a.Tags, a.Conditions); err != nil {
		return fmt.Errorf("%s: %w", a.ID, err)
	}
	pkg := c.owners["accessory/"+a.ID]
	if a.Attachment == "" {
		a.Attachment = slot.attachment
	}
	if a.Attachment != slot.attachment && !(a.Slot == "facewear" && a.Attachment == "eyes") {
		return fmt.Errorf("%s: unsupported attachment %s for %s", a.ID, a.Attachment, a.Slot)
	}
	if a.Attachment == "head" && !c.ref(pkg, "fit", a.Fitting) || a.Attachment != "head" && a.Fitting != "" {
		return fmt.Errorf("%s: invalid headwear fitting", a.ID)
	}
	template := func(ref string) bool { return c.ref(pkg, "template", ref) }
	if a.Geometry != "" {
		if a.EyeGeometry != nil || !template(a.Geometry) {
			return fmt.Errorf("%s: invalid geometry", a.ID)
		}
	} else {
		if a.Attachment != "eyes" || len(a.EyeGeometry) == 0 {
			return fmt.Errorf("%s: missing geometry", a.ID)
		}
		for count, ref := range a.EyeGeometry {
			if count != "1" && count != "2" || !template(ref) {
				return fmt.Errorf("%s: invalid eye geometry %s", a.ID, count)
			}
		}
	}
	if a.Palette != "" && !c.ref(pkg, "palette", a.Palette) ||
		!validFilter(a.Anatomies, func(id string) bool { return c.ref(pkg, "anatomy", id) }) ||
		!validFilter(a.Rigs, func(id string) bool { return c.ref(pkg, "rig", id) }) ||
		!validFilter(a.Conflicts, func(id string) bool { return a.ID != id && c.ref(pkg, "accessory", id) }) ||
		!validFilter(a.Occupies, func(id string) bool { return id == "clothes" || slots[id].attachment != "" }) {
		return fmt.Errorf("%s: invalid palette, fit restriction, conflict or occupied slot", a.ID)
	}
	a.cloth = slices.Clone(c.clothFields[a.Geometry])
	for _, ref := range a.EyeGeometry {
		a.cloth = append(a.cloth, c.clothFields[ref]...)
	}
	slices.Sort(a.cloth)
	a.cloth = slices.Compact(a.cloth)
	if a.Palette != "" && !hasFields(commonColors(c.palettes[a.Palette]), a.cloth) {
		return fmt.Errorf("%s: accessory requires additional palette colors", a.ID)
	}
	if !slices.Contains(a.Occupies, a.Slot) {
		a.Occupies = append(a.Occupies, a.Slot)
	}
	slices.Sort(a.Occupies)
	slices.Sort(a.Styles)
	return nil
}

func expressionRefs(v any, prefix string) []string {
	var names []string
	var visit func(any)
	visit = func(raw any) {
		switch x := raw.(type) {
		case string:
			if x, ok := strings.CutPrefix(x, prefix); ok {
				names = append(names, x)
			}
		case []any:
			for _, y := range x {
				visit(y)
			}
		}
	}
	visit(v)
	return names
}

func variableOrder(values map[string]any) ([]string, error) {
	var order []string
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if done, ok := seen[name]; ok {
			if done {
				return nil
			}
			return fmt.Errorf("cyclic anatomy variable %s", name)
		}
		value, ok := values[name]
		if !ok {
			return fmt.Errorf("unknown anatomy variable %s", name)
		}
		seen[name] = false
		for _, dep := range expressionRefs(value, "$var.") {
			if err := visit(dep); err != nil {
				return err
			}
		}
		seen[name] = true
		order = append(order, name)
		return nil
	}
	for _, name := range keys(values) {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func commonColors(list []palette) []string {
	if len(list) == 0 {
		return nil
	}
	fields := keys(colors(list[0]))
	for _, row := range list[1:] {
		fields = slices.DeleteFunc(fields, func(k string) bool { return row[k] == "" })
	}
	return fields
}

func hasFields(available, required []string) bool {
	return !slices.ContainsFunc(required, func(k string) bool { return !slices.Contains(available, k) })
}

func validFilter(ids []string, valid func(string) bool) bool {
	if ids != nil && (len(ids) == 0 || len(ids) > 4000) {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] || !valid(id) {
			return false
		}
		seen[id] = true
	}
	return true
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

func validDrawingReference(ref string, isColor bool) bool {
	if len(ref) >= 100 || !reference.MatchString(ref) {
		return false
	}
	root, field, _ := strings.Cut(ref, ".")
	switch root {
	case "$skin", "$cloth":
		return isColor && variableName.MatchString(field)
	case "$hair":
		return isColor && field == "color"
	case "$background":
		return isColor && (field == "color" || field == "shade")
	case "$var":
		return !isColor && variableName.MatchString(field)
	case "$layout":
		return !isColor && field == "headTop"
	case "$rig":
		return !isColor && validRigReference(field)
	default:
		return false
	}
}

func validRigReference(field string) bool {
	point, path, _ := strings.Cut(field, ".")
	switch point {
	case "crown", "chin", "throat", "collar":
		return path == "0" || path == "1"
	case "cheekY", "headClearanceTop":
		return path == ""
	case "temples", "shoulders", "eyes", "glassesMounts", "ears":
		i, axis, ok := strings.Cut(path, ".")
		if !ok || (axis != "0" && axis != "1") {
			return false
		}
		if point == "ears" {
			return len(i) == 1 && i[0] >= '0' && i[0] <= '7'
		}
		return i == "0" || i == "1"
	default:
		return false
	}
}

func expression(raw any, isColor bool, depth int) bool {
	if depth >= 12 {
		return false
	}
	switch v := raw.(type) {
	case float64:
		return !isColor && v >= -2000 && v <= 2000
	case string:
		return isColor && color.MatchString(v) || validDrawingReference(v, isColor)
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
