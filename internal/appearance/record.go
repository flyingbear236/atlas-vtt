package appearance

import (
	"fmt"
	"slices"
	"unicode/utf16"

	"planar/internal/rulesource"
)

// Records are immutable. Changes create a replacement so snapshots and rollback
// retain the previous choices, even if the package catalog grows.
type Record struct {
	Format        string            `json:"format"`
	SchemaVersion int               `json:"schemaVersion"`
	Tags          map[string]string `json:"tags"`
	Seed          string            `json:"seed"`
	Choices       Choices           `json:"choices"`
	Packages      []Package         `json:"packages"`
}

func (r *Record) Tag(key string) string {
	switch key {
	case "gender":
		return r.Choices.Gender
	case "variation":
		return r.Choices.Variation
	case "outfitVariant":
		return r.Choices.OutfitVariant
	}
	return r.Tags[key]
}

type Choices struct {
	Gender        string   `json:"gender"`
	OutfitVariant string   `json:"outfitVariant"`
	Variation     string   `json:"variation"`
	Palette       *string  `json:"palette"`
	Background    string   `json:"background"`
	HairColor     string   `json:"hairColor"`
	HairShape     string   `json:"hairShape"`
	Accessories   []string `json:"accessories"`
}

var tags = []string{"species", "era", "profession", "gender", "variation", "outfitVariant"}

func IsTag(key string) bool { return slices.Contains(tags, key) }

type constraints map[string][]string

func (f constraints) allows(k, v string) bool { return len(f[k]) == 0 || slices.Contains(f[k], v) }

func parse(raw any) (constraints, error) {
	table, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("appearance must be a table")
	}
	f := constraints{}
	for key, value := range table {
		if !IsTag(key) {
			return nil, fmt.Errorf("unknown appearance.%s", key)
		}
		list, err := rulesource.Strings(value, "appearance."+key, true)
		if err != nil || len(list) == 0 || len(list) > 256 {
			return nil, fmt.Errorf("invalid appearance.%s", key)
		}
		if len(list) == 1 && (list[0] == "any" || list[0] == "auto") {
			continue
		}
		if !validFilter(list, validID) {
			return nil, fmt.Errorf("invalid appearance.%s values", key)
		}
		f[key] = list
	}
	return f, nil
}

// Match the generator's channel-specific FNV-1a hash and first LCG sample.
func random(seed, channel string) float64 {
	h := uint32(2166136261)
	for _, r := range seed + "|" + channel {
		if r > 0xffff {
			r, _ = utf16.EncodeRune(r)
		}
		h = (h ^ uint32(r)) * 16777619
	}
	return float64(h*1664525+1013904223) / 4294967296
}
func pick(list []string, seed, channel string) string {
	return list[int(random(seed, channel)*float64(len(list)))]
}

func (v variant) matches(sp, g string) bool {
	return (v.When.Species == nil || slices.Contains(v.When.Species, sp)) && (v.When.Genders == nil || slices.Contains(v.When.Genders, g))
}
func (v variant) weight() float64 {
	if v.Weight != nil {
		return *v.Weight
	}
	return 1
}

type combination struct {
	sp              species
	g               gender
	era, profession string
	variations      []string
	variants        []variant
}

// Visit compatible rows without constructing the Cartesian product of palettes,
// backgrounds, accessories and hairstyles. Validate explicit alternatives too.
func (c *Catalog) choose(f constraints, seed string) (combination, error) {
	var selected combination
	genders := map[string][]string{}
	for _, g := range c.genders {
		if !f.allows("gender", g.ID) {
			continue
		}
		if g.ResolveTo == nil {
			genders[g.ID] = append(genders[g.ID], g.ID)
		}
		for _, id := range g.ResolveTo {
			genders[id] = append(genders[id], g.ID)
		}
	}
	missing := map[string]bool{}
	for k, list := range f {
		for _, id := range list {
			missing[k+"/"+id] = true
		}
	}
	count := 0
	// Reuse scratch space across rows. The selected variants are copied only
	// when reservoir sampling replaces the current candidate.
	variants := make([]variant, 0, 4)
	for _, sp := range c.species {
		if !f.allows("species", sp.ID) {
			continue
		}
		var variations []string
		for _, v := range sp.Variations {
			if f.allows("variation", v["id"]) {
				variations = append(variations, v["id"])
			}
		}
		if len(variations) == 0 {
			continue
		}
		for _, era := range c.eras {
			if !f.allows("era", era.ID) {
				continue
			}
			for _, prof := range c.allowed[sp.ID+"/"+era.ID] {
				if !f.allows("profession", prof) {
					continue
				}
				base := c.outfits[prof+"/"+era.ID]
				for _, g := range c.genders {
					if genders[g.ID] == nil {
						continue
					}
					variants = variants[:0]
					if f.allows("outfitVariant", "base") {
						variants = append(variants, variant{ID: "base"})
					}
					for _, v := range base.Variants {
						if f.allows("outfitVariant", v.ID) && v.matches(sp.ID, g.ID) {
							variants = append(variants, v)
						}
					}
					if len(variants) == 0 {
						continue
					}
					if len(missing) > 0 {
						delete(missing, "species/"+sp.ID)
						delete(missing, "era/"+era.ID)
						delete(missing, "profession/"+prof)
						for _, id := range genders[g.ID] {
							delete(missing, "gender/"+id)
						}
						for _, id := range variations {
							delete(missing, "variation/"+id)
						}
						for _, v := range variants {
							delete(missing, "outfitVariant/"+v.ID)
						}
					}
					count++
					if count == 1 || random(seed, "combination:"+sp.ID+"/"+era.ID+"/"+prof+"/"+g.ID) < 1/float64(count) {
						selected = combination{sp, g, era.ID, prof, variations, append(selected.variants[:0], variants...)}
					}
				}
			}
		}
	}
	if count == 0 {
		return selected, fmt.Errorf("no compatible appearance combination")
	}
	for key := range missing {
		return selected, fmt.Errorf("unknown or incompatible appearance %s", key)
	}
	return selected, nil
}

func (c *Catalog) Generate(raw any, seed string) (*Record, error) {
	if raw == nil {
		return c.generate(c.defaults, seed)
	}
	f, err := parse(raw)
	if err != nil {
		return nil, err
	}
	return c.generate(f, seed)
}
func (c *Catalog) generate(f constraints, seed string) (*Record, error) {
	row, err := c.choose(f, seed)
	if err != nil {
		return nil, err
	}
	sp, g := row.sp, row.g
	total := 0.0
	for _, v := range row.variants {
		total += v.weight()
	}
	roll := random(seed, "outfit-variant:"+row.profession+":"+row.era) * total
	chosen := row.variants[len(row.variants)-1]
	for _, v := range row.variants {
		roll -= v.weight()
		if roll < 0 {
			chosen = v
			break
		}
	}
	o := chosen.overlay(c.outfits[row.profession+"/"+row.era])
	x := Choices{Gender: g.ID, OutfitVariant: chosen.ID, Variation: pick(row.variations, seed, "species:"+sp.ID+":variation"),
		Background: pick(sp.BackgroundPool, seed, "background"), HairColor: pick(sp.HairPool, seed, "hair-color"), HairShape: pick(g.HairChoices, seed, "hair-shape"), Accessories: []string{}}
	if o.PaletteSet != nil {
		palette := pick(c.palettes[*o.PaletteSet], seed, "outfit:"+*o.PaletteSet)
		x.Palette = &palette
	}
	for _, id := range o.Accessories {
		if random(seed, id) < c.accessories[id] {
			x.Accessories = append(x.Accessories, id)
		}
	}
	t := map[string]string{"species": sp.ID, "era": row.era, "profession": row.profession, "gender": g.ID, "variation": x.Variation, "outfitVariant": chosen.ID}
	r := &Record{Format: "atlas-appearance-record", SchemaVersion: 2, Tags: t, Seed: seed, Choices: x}
	r.Packages = c.required(r, o)
	return r, nil
}

func (c *Catalog) required(r *Record, o outfit) []Package {
	t, x := r.Tags, r.Choices
	sp, era, prof := t["species"], t["era"], t["profession"]
	need := map[string]bool{"atlas.core": true}
	for _, key := range []string{
		"species/" + sp, "rig/" + sp, "era/" + era, "profession/" + prof,
		"gender/" + x.Gender, "background/" + x.Background, "hair/" + x.HairColor,
		"outfit/" + prof + "/" + era, "rule/" + sp + "/" + era + "/" + prof,
		"clothes/" + o.Style, "headwear/" + o.Headwear, "fit/" + o.Headwear,
	} {
		need[c.owners[key]] = true
	}
	if o.PaletteSet != nil {
		need[c.owners["palette/"+*o.PaletteSet]] = true
	}
	for _, id := range x.Accessories {
		need[c.owners["accessory/"+id]] = true
	}
	for i := len(c.packages) - 1; i >= 0; i-- {
		id := c.packages[i].ID
		if need[id] {
			for _, dep := range c.dependencies[id] {
				need[dep.ID] = true
			}
		}
	}
	var list []Package
	for _, p := range c.packages {
		if need[p.ID] {
			list = append(list, p)
		}
	}
	return list
}

// Validate saved pins against the catalog, never against a mutable preset.
func (c *Catalog) Validate(r *Record) error {
	if r == nil {
		return nil
	}
	bad := fmt.Errorf("invalid or unavailable atlas-appearance-record")
	if r.Format != "atlas-appearance-record" || r.SchemaVersion != 2 || r.Seed == "" || len(r.Seed) > 160 || len(r.Tags) != len(tags) || len(r.Packages) > len(c.packages) {
		return bad
	}
	f := constraints{}
	for _, key := range tags {
		f[key] = []string{r.Tags[key]}
	}
	x := r.Choices
	for key, value := range map[string]string{"gender": x.Gender, "variation": x.Variation, "outfitVariant": x.OutfitVariant} {
		if r.Tags[key] != value {
			if key == "gender" {
				if !slices.ContainsFunc(c.genders, func(g gender) bool {
					return g.ID == r.Tags[key] && slices.Contains(g.ResolveTo, value)
				}) {
					return bad
				}
			} else if r.Tags[key] != "auto" {
				return bad
			}
		}
		f[key] = []string{value}
	}
	row, err := c.choose(f, r.Seed)
	if err != nil {
		return bad
	}
	if row.g.ID != x.Gender || !slices.Contains(row.sp.BackgroundPool, x.Background) || !slices.Contains(row.sp.HairPool, x.HairColor) || !slices.Contains(row.g.HairChoices, x.HairShape) {
		return bad
	}
	o := row.variants[0].overlay(c.outfits[row.profession+"/"+row.era])
	if (x.Palette == nil) != (o.PaletteSet == nil) || x.Palette != nil && !slices.Contains(c.palettes[*o.PaletteSet], *x.Palette) {
		return bad
	}
	if x.Accessories == nil || len(x.Accessories) > len(o.Accessories) {
		return bad
	}
	for i, id := range x.Accessories {
		if !slices.Contains(o.Accessories, id) || slices.Contains(x.Accessories[:i], id) {
			return bad
		}
	}
	for i, p := range r.Packages {
		if !slices.Contains(c.packages, p) || slices.Contains(r.Packages[:i], p) {
			return bad
		}
	}
	for _, p := range c.required(r, o) {
		if !slices.Contains(r.Packages, p) {
			return bad
		}
	}
	return nil
}

func (c *Catalog) Change(old *Record, key, value string) (*Record, error) {
	if old == nil || !IsTag(key) || !validID(value) {
		return nil, fmt.Errorf("invalid appearance change")
	}
	if old.Tag(key) == value {
		return old, nil
	}
	if key == "gender" {
		if !slices.ContainsFunc(c.genders, func(g gender) bool { return g.ID == value && g.ResolveTo == nil }) {
			return nil, fmt.Errorf("expected a concrete gender")
		}
	}
	f := constraints{}
	for k, v := range old.Tags {
		f[k] = []string{v}
	}
	f["variation"] = []string{old.Choices.Variation}
	f["gender"] = []string{old.Choices.Gender}
	f["outfitVariant"] = []string{old.Choices.OutfitVariant}
	if key == "species" {
		delete(f, "variation")
	}
	if key == "profession" || key == "era" {
		delete(f, "outfitVariant")
	}
	f[key] = []string{value}
	next, err := c.generate(f, old.Seed)
	if err != nil && (key == "species" || key == "gender") {
		// Prefer the existing outfit, falling back only when its filter excludes the new anatomy.
		delete(f, "outfitVariant")
		next, err = c.generate(f, old.Seed)
	}
	if err != nil {
		return nil, err
	}
	if key != "species" {
		next.Choices.Background = old.Choices.Background
		next.Choices.HairColor = old.Choices.HairColor
	}
	if key != "gender" {
		next.Choices.HairShape = old.Choices.HairShape
	}
	if next.Tags["profession"] == old.Tags["profession"] && next.Tags["era"] == old.Tags["era"] && next.Choices.OutfitVariant == old.Choices.OutfitVariant {
		next.Choices.Palette = old.Choices.Palette
		next.Choices.Accessories = old.Choices.Accessories
	}
	if err := c.Validate(next); err != nil {
		return nil, err
	}
	return next, nil
}
