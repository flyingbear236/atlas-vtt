package appearance

import (
	"maps"
	"reflect"
	"slices"
	"strings"
)

type Dressing struct {
	Mode        string            `json:"mode"`
	Outfit      string            `json:"outfit,omitempty"`
	Palette     string            `json:"palette,omitempty"`
	Accessories map[string]string `json:"accessories,omitempty"`
}

func (c *Catalog) paletteOptions(id string) []PaletteChoice {
	var result []PaletteChoice
	for _, p := range c.palettes[id] {
		result = append(result, PaletteChoice{ID: id + "/" + p["id"], Colors: colors(p)})
	}
	return result
}
func (c *Catalog) wardrobeConstraints(r *Record, keep bool) constraints {
	f := constraints{}
	for k, v := range r.Tags {
		if keep || slices.Contains(biologyTags, k) {
			f[k] = []string{v}
		}
	}
	return f
}
func (c *Catalog) compatibleSlots(o *outfit, r *Record, ids map[string]string) bool {
	sp := c.species[r.Tag("species")].Profiles[r.Tag("age")]
	current := map[string]*accessory{}
	changed := 0
	for name := range ids {
		if _, ok := o.Slots[name]; !ok {
			return false
		}
	}
	for name, rule := range o.Slots {
		id := ids[name]
		a := c.accessories[id]
		if id != rule.Default {
			changed++
			if rule.Mode != "open" && rule.Mode != "pool" || rule.Mode == "pool" && !slices.Contains(rule.Items, id) || a == nil || !matchesStyles(a, rule) {
				return false
			}
		}
		if id == "" {
			continue
		}
		if a == nil || a.Slot != name || !a.matches(r.Tags, sp, c.rigs[sp.Rig]) || a.Palette == "" && !hasFields(o.cloth, a.cloth) || conflictsIn(name, a, current) {
			return false
		}
		current[name] = a
	}
	return o.MaxSlotChanges == nil || changed <= *o.MaxSlotChanges
}
func (c *Catalog) matchesPalette(id string, selection *PaletteChoice) bool {
	if id == "" || selection == nil {
		return id == "" && selection == nil
	}
	for _, p := range c.palettes[id] {
		if selection.ID == id+"/"+p["id"] {
			return maps.Equal(selection.Colors, colors(p))
		}
	}
	return false
}
func (c *Catalog) WardrobeAvailable(r *Record) bool {
	if r == nil || c.Validate(r) != nil || c.bodyHash(r) != r.BodyHash {
		return false
	}
	if r.Outfit == "" {
		return true
	}
	o := c.outfits[r.Outfit]
	if o == nil || !c.matchesPalette(o.Palette, r.Choices.Palette) || o.hash != r.OutfitHash || !o.fitsRecord(r) || !c.accessoriesStillFit(r, r.Choices.Accessories) {
		return false
	}
	ids := map[string]string{}
	for slot, v := range r.Choices.Accessories {
		if !c.matchesPalette(c.accessories[v.ID].Palette, v.Palette) {
			return false
		}
		ids[slot] = v.ID
	}
	return c.compatibleSlots(o, r, ids)
}
func (c *Catalog) pickAccessories(r *Record, o *outfit, changes map[string]string, seed string) string {
	old := r.Choices.Accessories
	ids := map[string]string{}
	for slot, choice := range old {
		ids[slot] = choice.ID
	}
	if len(changes) == 0 {
		// Enumerating single-slot replacements also finds rare alternatives
		// without depending on repeated lucky samples.
		var choices []weightedVisual[[2]string]
		for _, slot := range keys(o.Slots) {
			rule := o.Slots[slot]
			if rule.Mode != "open" && rule.Mode != "pool" {
				continue
			}
			previous := ids[slot]
			try := func(id string) {
				if previous == id {
					return
				}
				ids[slot] = id
				if c.compatibleSlots(o, r, ids) {
					hash, w := "", 1.
					if a := c.accessories[id]; a != nil {
						hash, w = a.hash, weight(a.Weight)
					}
					choices = append(choices, weightedVisual[[2]string]{id, slot + hash, w, [2]string{slot, id}})
				}
			}
			if rule.Default == "" {
				try("")
			}
			for _, a := range c.accessorySlots[slot] {
				try(a.ID)
			}
			ids[slot] = previous
		}
		if len(choices) == 0 {
			return "no_alternative"
		}
		pair := chooseVisual(choices, seed, "slot:change")
		changes = map[string]string{pair[0]: pair[1]}
	}
	for slot, id := range changes {
		if id != "" && c.accessories[id] == nil {
			return "missing_resource"
		}
		ids[slot] = id
	}
	if !c.compatibleSlots(o, r, ids) {
		return "incompatible"
	}
	next := maps.Clone(old)
	for slot, id := range changes {
		if id == "" {
			delete(next, slot)
			continue
		}
		if old[slot].ID == id {
			continue
		}
		a := c.accessories[id]
		next[slot] = AccessoryChoice{id, a.hash, c.pickPalette(a.Palette, seed, "slot:"+slot+":palette")}
	}
	r.Choices.Accessories = next
	return ""
}

// Dress changes only the clothing axes. No reroll of the body or re-selection
// of face traits, even when the new outfit has a different profession.
func (c *Catalog) Dress(old *Record, change Dressing, seed string) (*Record, string) {
	if !c.WardrobeAvailable(old) {
		return old, "missing_resource"
	}
	r := *old
	o := c.outfits[old.Outfit]
	switch change.Mode {
	case "outfit", "manual":
		keep := change.Mode == "outfit"
		f := c.wardrobeConstraints(old, keep)
		if keep {
			if o == nil {
				return old, "no_alternative"
			}
			var candidates []weightedVisual[*outfit]
			for _, other := range c.candidateOutfits(f) {
				if other.ID != old.Outfit && c.compatible(other, f) {
					candidates = append(candidates, weightedVisual[*outfit]{other.ID, other.hash, weight(other.Weight), other})
				}
			}
			if len(candidates) == 0 {
				return old, "no_alternative"
			}
			o = chooseVisual(candidates, seed, "outfit")
		} else {
			o = c.outfits[change.Outfit]
			if o == nil {
				return old, "missing_resource"
			}
			if !c.compatible(o, f) {
				return old, "incompatible"
			}
			if c.compatible(o, c.wardrobeConstraints(old, true)) {
				f = c.wardrobeConstraints(old, true)
			}
		}
		if o.ID != old.Outfit {
			r.Tags = maps.Clone(old.Tags)
			if _, err := c.selectTags(wardrobeTags, f, []*outfit{o}, r.Tags, seed); err != nil {
				return old, "incompatible"
			}
			r.Outfit, r.OutfitHash, r.NoOutfit = o.ID, o.hash, false
			r.Choices.Palette = c.pickPalette(o.Palette, seed, "clothes:palette")
			r.Choices.Accessories = c.assemble(o, r.Tags, seed)
		}
	case "palette", "accessories":
		if o == nil {
			return old, "no_alternative"
		}
	default:
		return old, "incompatible"
	}
	if change.Mode == "palette" || change.Palette != "" {
		choices := c.paletteOptions(o.Palette)
		choices = slices.DeleteFunc(choices, func(p PaletteChoice) bool {
			if change.Palette != "" {
				return p.ID != change.Palette
			}
			return old.Choices.Palette != nil && maps.Equal(p.Colors, old.Choices.Palette.Colors)
		})
		if len(choices) == 0 {
			if change.Palette != "" {
				return old, "incompatible"
			}
			return old, "no_alternative"
		}
		selected := pick(choices, seed, "clothes:palette")
		r.Choices.Palette = &selected
	}
	if change.Mode == "accessories" || len(change.Accessories) > 0 {
		if status := c.pickAccessories(&r, o, change.Accessories, seed); status != "" {
			return old, status
		}
	}
	r.Packages = c.required(&r)
	if !c.WardrobeAvailable(&r) {
		return old, "incompatible"
	}
	if reflect.DeepEqual(&r, old) {
		return old, "no_alternative"
	}
	return &r, "ready"
}

type WardrobeFilter struct {
	Pack       string `json:"pack,omitempty"`
	Era        string `json:"era,omitempty"`
	Profession string `json:"profession,omitempty"`
	Search     string `json:"search,omitempty"`
	Outfit     string `json:"outfit,omitempty"`
}

func (c *Catalog) Wardrobe(records []*Record, filter WardrobeFilter, offset, limit int) map[string]any {
	var entries []any
	total := 0
	query := strings.ToLower(filter.Search)
	bodies := make([]constraints, 0, len(records))
	for _, r := range records {
		if c.WardrobeAvailable(r) {
			bodies = append(bodies, c.wardrobeConstraints(r, false))
		}
	}
	for _, o := range c.allOutfits {
		pack := c.owners["outfit/"+o.ID]
		if filter.Outfit != "" && filter.Outfit != o.ID || filter.Pack != "" && pack != filter.Pack || filter.Era != "" && !allows(o.allowed["era"], filter.Era) || filter.Profession != "" && !allows(o.allowed["profession"], filter.Profession) || !strings.Contains(strings.ToLower(o.Label+" "+o.ID), query) {
			continue
		}
		total++
		if total <= offset || len(entries) >= limit {
			continue
		}
		compatible := 0
		reasons := map[string]int{}
		if n := len(records) - len(bodies); n > 0 {
			reasons["missing_resource"] = n
		}
		for _, body := range bodies {
			if !c.compatible(o, body) {
				reasons["incompatible"]++
				continue
			}
			compatible++
		}
		options := map[string][]tag{}
		for _, slot := range keys(o.Slots) {
			rule := o.Slots[slot]
			for _, a := range c.accessorySlots[slot] {
				if a.ID == rule.Default || ((rule.Mode == "open" || rule.Mode == "pool" && slices.Contains(rule.Items, a.ID)) && matchesStyles(a, rule) && (a.Palette != "" || hasFields(o.cloth, a.cloth))) {
					options[slot] = append(options[slot], a.tag)
				}
			}
		}
		item := map[string]any{"id": o.ID, "name": o.Label, "pack": pack, "tags": o.allowed, "compatible": compatible, "reasons": reasons, "palettes": c.paletteOptions(o.Palette), "slots": o.Slots, "accessories": options, "maxSlotChanges": o.MaxSlotChanges}
		if len(records) == 1 && compatible == 1 {
			preview, _ := c.Dress(records[0], Dressing{Mode: "manual", Outfit: o.ID}, "fitting:"+o.ID)
			item["appearance"] = preview
		}
		entries = append(entries, item)
	}
	return map[string]any{"packages": c.packages, "packageLabels": c.packageLabels, "eras": c.GameValues("era", nil), "professions": c.GameValues("profession", nil), "total": total, "outfits": entries}
}
