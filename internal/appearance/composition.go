package appearance

import (
	"fmt"
	"slices"
)

var biologyTags = []string{"species", "age", "gender", "variation"}
var wardrobeTags = []string{"era", "profession"}
var semanticTags = slices.Concat(biologyTags, wardrobeTags)

type generationConditions struct {
	RequiresThemes []string `json:"requiresThemes,omitempty"`
}

type outfit struct {
	tag
	Tags           constraints          `json:"tags,omitempty"`
	Conditions     generationConditions `json:"conditions,omitempty"`
	Weight         *float64             `json:"weight,omitempty"`
	Clothes        string               `json:"clothes"`
	Palette        string               `json:"palette,omitempty"`
	Slots          map[string]slotRule  `json:"slots,omitempty"`
	MaxSlotChanges *int                 `json:"maxSlotChanges,omitempty"`

	hash        string
	allowed     constraints
	species     []string
	profileAges map[string][]string
	cloth       []string
}

type slotRule struct {
	Mode          string   `json:"mode"`
	Default       string   `json:"default,omitempty"`
	Chance        *float64 `json:"chance,omitempty"`
	ReplaceChance *float64 `json:"replaceChance,omitempty"`
	Accept        []string `json:"accept,omitempty"`
	Exclude       []string `json:"exclude,omitempty"`
	Items         []string `json:"items,omitempty"`
}

type accessory struct {
	tag
	Slot        string               `json:"slot"`
	Tags        constraints          `json:"tags,omitempty"`
	Conditions  generationConditions `json:"conditions,omitempty"`
	Styles      []string             `json:"styles,omitempty"`
	Weight      *float64             `json:"weight,omitempty"`
	Geometry    string               `json:"geometry,omitempty"`
	EyeGeometry map[string]string    `json:"eyeGeometry,omitempty"`
	Attachment  string               `json:"attachment,omitempty"`
	Fitting     string               `json:"fitting,omitempty"`
	Palette     string               `json:"palette,omitempty"`
	Anatomies   []string             `json:"anatomies,omitempty"`
	Rigs        []string             `json:"rigs,omitempty"`
	Occupies    []string             `json:"occupies,omitempty"`
	Conflicts   []string             `json:"conflicts,omitempty"`
	Order       int                  `json:"order,omitempty"`

	hash  string
	cloth []string
}

type slotDefinition struct {
	attachment, layer string
}

// Distinct layers let back gear sit behind the body, while headwear can
// preserve the authored hair cut and still allow appendages in front.
var slots = map[string]slotDefinition{
	"backwear": {"torso", "back"},
	"neckwear": {"torso", "neck"},
	"headwear": {"head", "headwear"},
	"earwear":  {"ears", "front"},
	"eyewear":  {"eyes", "front"},
	"facewear": {"face", "front"},
}
var slotNames = keys(slots)

func (a *accessory) fits(sp profile, r rig) bool {
	return allows(a.Anatomies, sp.Anatomy) && allows(a.Rigs, sp.Rig) &&
		(a.Attachment != "ears" || len(r.Ears) != 0) &&
		(len(a.EyeGeometry) == 0 || a.EyeGeometry[eyeCount(r)] != "")
}

func eyeCount(r rig) string {
	switch len(r.Eyes) {
	case 1:
		return "1"
	case 2:
		return "2"
	default:
		return ""
	}
}

func (a *accessory) matches(t map[string]string, sp profile, r rig) bool {
	if !a.fits(sp, r) {
		return false
	}
	for _, k := range semanticTags {
		if !allows(a.Tags[k], t[k]) {
			return false
		}
	}
	return true
}

func (a *accessory) conflictsWith(b *accessory) bool {
	return slices.Contains(a.Conflicts, b.ID) || slices.Contains(b.Conflicts, a.ID) ||
		slices.ContainsFunc(a.Occupies, func(s string) bool { return slices.Contains(b.Occupies, s) })
}

func matchesStyles(a *accessory, s slotRule) bool {
	return !intersects(a.Styles, s.Exclude) && (len(s.Accept) == 0 || intersects(a.Styles, s.Accept))
}

func intersects(a, b []string) bool {
	return slices.ContainsFunc(a, func(id string) bool { return slices.Contains(b, id) })
}

func allows(list []string, id string) bool {
	return len(list) == 0 || slices.Contains(list, id)
}

func weight(p *float64) float64 {
	if p == nil {
		return 1
	}
	return *p
}

// Select among compatible visuals by the maximum weight in each group.
// Selection within a group has a separate channel and cannot bias its weight.
type weightedVisual[T any] struct {
	id, hash string
	weight   float64
	value    T
}

func chooseVisual[T any](items []weightedVisual[T], seed, channel string) T {
	type group struct {
		weight float64
		items  []weightedVisual[T]
	}
	groups := map[string]*group{}
	for _, item := range items {
		g := groups[item.hash]
		if g == nil {
			g = &group{}
			groups[item.hash] = g
		}
		g.weight = max(g.weight, item.weight)
		g.items = append(g.items, item)
	}
	hashes := keys(groups)
	total := 0.0
	for _, hash := range hashes {
		total += groups[hash].weight
	}
	roll := random(seed, channel) * total
	selected := hashes[len(hashes)-1]
	for _, hash := range hashes {
		roll -= groups[hash].weight
		if roll < 0 {
			selected = hash
			break
		}
	}
	members := groups[selected].items
	slices.SortFunc(members, func(a, b weightedVisual[T]) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	return members[sample(len(members), seed, channel+":definition:"+selected)].value
}

func (c *Catalog) assemble(o *outfit, t map[string]string, seed string) map[string]AccessoryChoice {
	current := map[string]*accessory{}
	var flexible []string
	for _, name := range slotNames {
		rule := o.Slots[name]
		if rule.Default != "" {
			current[name] = c.accessories[rule.Default]
		}
		switch rule.Mode {
		case "open", "pool":
			prob := rule.Chance
			if rule.Default != "" {
				prob = rule.ReplaceChance
			}
			if random(seed, "slot:"+name+":chance") < *prob {
				flexible = append(flexible, name)
			}
		}
	}
	slices.SortFunc(flexible, func(a, b string) int {
		ar := random(seed, "slot:"+a+":priority")
		br := random(seed, "slot:"+b+":priority")
		if ar < br {
			return -1
		}
		if ar > br {
			return 1
		}
		return 0
	})
	limit := len(slotNames)
	if o.MaxSlotChanges != nil {
		limit = *o.MaxSlotChanges
	}
	sp := c.species[t["species"]].Profiles[t["age"]]
	rig := c.rigs[sp.Rig]
	for _, name := range flexible {
		if limit == 0 {
			break
		}
		rule := o.Slots[name]
		pool := c.accessorySlots[name]
		if rule.Mode == "pool" {
			pool = make([]*accessory, 0, len(rule.Items))
			for _, id := range rule.Items {
				pool = append(pool, c.accessories[id])
			}
		}
		var candidates []weightedVisual[*accessory]
		for _, a := range pool {
			if old := current[name]; old != nil && a.hash == old.hash {
				continue
			}
			if !matchesStyles(a, rule) || !a.matches(t, sp, rig) ||
				a.Palette == "" && !hasFields(o.cloth, a.cloth) || conflictsIn(name, a, current) {
				continue
			}
			candidates = append(candidates, weightedVisual[*accessory]{a.ID, a.hash, weight(a.Weight), a})
		}
		if len(candidates) != 0 {
			current[name] = chooseVisual(candidates, seed, "slot:"+name+":item")
			limit--
		}
	}
	result := make(map[string]AccessoryChoice, len(current))
	for name, a := range current {
		result[name] = AccessoryChoice{a.ID, a.hash, c.pickPalette(a.Palette, seed, "slot:"+name+":palette")}
	}
	return result
}

func conflictsIn(name string, a *accessory, current map[string]*accessory) bool {
	if slices.Contains(a.Occupies, "clothes") {
		return true
	}
	for slot, b := range current {
		if slot != name && a.conflictsWith(b) {
			return true
		}
	}
	return false
}

func (c *Catalog) compileOutfit(o *outfit) error {
	pkg := c.owners["outfit/"+o.ID]
	if !validLabel(o.Label) || !validWeight(o.Weight) {
		return fmt.Errorf("invalid outfit %s", o.ID)
	}
	if !c.ref(pkg, "clothes", o.Clothes) {
		return fmt.Errorf("%s: missing clothing or undeclared dependency %s", o.ID, o.Clothes)
	}
	if o.Palette != "" && !c.ref(pkg, "palette", o.Palette) {
		return fmt.Errorf("%s: missing palette or undeclared dependency %s", o.ID, o.Palette)
	}
	if err := c.validateConditions(o.Tags, o.Conditions); err != nil {
		return fmt.Errorf("%s: %w", o.ID, err)
	}
	o.cloth = commonColors(c.palettes[o.Palette])
	if !hasFields(o.cloth, c.clothFields[c.geometry.Clothes[o.Clothes]]) {
		return fmt.Errorf("%s: clothing requires additional palette colors", o.ID)
	}
	if o.MaxSlotChanges != nil && (*o.MaxSlotChanges < 0 || *o.MaxSlotChanges > len(slots)) {
		return fmt.Errorf("%s: invalid maxSlotChanges", o.ID)
	}
	fixed := map[string]*accessory{}
	for name, rule := range o.Slots {
		if slots[name].attachment == "" || !validRule(rule) {
			return fmt.Errorf("%s: invalid %s slot rule", o.ID, name)
		}
		for _, id := range append(slices.Clone(rule.Items), rule.Default) {
			if id == "" && rule.Default == "" {
				continue
			}
			if !c.ref(pkg, "accessory", id) || c.accessories[id].Slot != name {
				return fmt.Errorf("%s: invalid %s accessory %s", o.ID, name, id)
			}
		}
		if rule.Default != "" {
			a := c.accessories[rule.Default]
			if conflictsIn(name, a, fixed) {
				return fmt.Errorf("%s: conflicting authored accessory %s", o.ID, a.ID)
			}
			if a.Palette == "" && !hasFields(o.cloth, a.cloth) {
				return fmt.Errorf("%s: accessory %s requires additional palette colors", o.ID, a.ID)
			}
			fixed[name] = a
		}
	}
	o.allowed = constraints{}
	for _, k := range semanticTags {
		list := o.Tags[k]
		for _, a := range fixed {
			next := a.Tags[k]
			if len(next) == 0 {
				continue
			}
			if len(list) == 0 {
				list = next
			} else {
				intersection := make([]string, 0, len(list))
				for _, id := range list {
					if slices.Contains(next, id) {
						intersection = append(intersection, id)
					}
				}
				if len(intersection) == 0 {
					return fmt.Errorf("%s: incompatible authored accessory %s (%s)", o.ID, a.ID, k)
				}
				list = intersection
			}
		}
		o.allowed[k] = list
	}
	// Required accessories can further narrow the set of ages for each species.
	for _, id := range c.domains["species"] {
		sp := c.species[id]
		if !allows(o.allowed["species"], id) || !sp.hasVariation(o.allowed["variation"], nil) {
			continue
		}
		var ages []string
		for age, prof := range sp.Profiles {
			if !allows(o.allowed["age"], age) {
				continue
			}
			fits := true
			for _, a := range fixed {
				if !a.fits(prof, c.rigs[prof.Rig]) {
					fits = false
					break
				}
			}
			if fits {
				ages = append(ages, age)
			}
		}
		if len(ages) == 0 {
			continue
		}
		o.species = append(o.species, id)
		if len(ages) < len(sp.Profiles) {
			if o.profileAges == nil {
				o.profileAges = map[string][]string{}
			}
			slices.Sort(ages)
			o.profileAges[id] = ages
		}
	}
	if len(o.species) == 0 {
		return fmt.Errorf("%s: no compatible anatomy and variation", o.ID)
	}
	return nil
}

func validWeight(value *float64) bool {
	return value == nil || *value >= .001 && *value <= 1000
}

func validRule(r slotRule) bool {
	if !validFilter(r.Accept, validID) || !validFilter(r.Exclude, validID) || !validFilter(r.Items, validFullID) {
		return false
	}
	switch r.Mode {
	case "fixed", "disabled":
		return (r.Mode == "fixed") == (r.Default != "") && r.Chance == nil && r.ReplaceChance == nil &&
			r.Accept == nil && r.Exclude == nil && r.Items == nil
	case "pool", "open":
		if (r.Mode == "pool") != (len(r.Items) != 0) {
			return false
		}
		if r.Default != "" {
			return r.Chance == nil && validProbability(r.ReplaceChance)
		}
		return r.ReplaceChance == nil && validProbability(r.Chance)
	default:
		return false
	}
}

func validProbability(p *float64) bool {
	return p != nil && *p >= 0 && *p <= 1
}
