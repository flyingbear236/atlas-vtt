package appearance

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"planar/internal/rulesource"
)

const recordFormat = "atlas-appearance-record"
const recordVersion = 3

// Records are immutable. Changes create a replacement so snapshots and rollback
// retain the previous materialized choices as the catalog changes.
type Record struct {
	Format        string            `json:"format"`
	SchemaVersion int               `json:"schemaVersion"`
	Tags          map[string]string `json:"tags"`
	Seed          string            `json:"seed"`
	Outfit        string            `json:"outfit"`
	OutfitHash    string            `json:"outfitHash"`
	BodyHash      string            `json:"bodyHash"`
	Choices       Choices           `json:"choices"`
	Packages      []Package         `json:"packages"`
}

func (r *Record) Tag(key string) string {
	if key == "outfit" {
		return r.Outfit
	}
	return r.Tags[key]
}

type Choices struct {
	Palette     *PaletteChoice             `json:"palette,omitempty"`
	Skin        palette                    `json:"skin"`
	Background  colorAsset                 `json:"background"`
	Hair        colorAsset                 `json:"hair"`
	HairShape   string                     `json:"hairShape"`
	Accessories map[string]AccessoryChoice `json:"accessories"`
}

type PaletteChoice struct {
	ID     string  `json:"id"`
	Colors palette `json:"colors"`
}

type AccessoryChoice struct {
	ID      string         `json:"id"`
	Hash    string         `json:"hash"`
	Palette *PaletteChoice `json:"palette,omitempty"`
}

func IsTag(key string) bool { return key == "outfit" || slices.Contains(semanticTags, key) }

type constraints map[string][]string

func parse(raw any) (constraints, error) {
	table, ok := raw.(map[string]any)
	if !ok || table == nil {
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
		validateID := validID
		if key == "outfit" {
			validateID = validFullID
		}
		if !validFilter(list, validateID) {
			return nil, fmt.Errorf("invalid appearance.%s values", key)
		}
		f[key] = list
	}
	return f, nil
}

func random(seed, channel string) float64 {
	hash := sha256.Sum256([]byte(seed + "\x00" + channel))
	return float64(binary.BigEndian.Uint64(hash[:8])>>11) / (1 << 53)
}

func sample(n int, seed, channel string) int {
	return int(random(seed, channel) * float64(n))
}

func pick[T any](items []T, seed, channel string) T {
	return items[sample(len(items), seed, channel)]
}

func (c *Catalog) index() {
	c.accessorySlots = map[string][]*accessory{}
	for _, id := range keys(c.accessories) {
		a := c.accessories[id]
		c.accessorySlots[a.Slot] = append(c.accessorySlots[a.Slot], a)
	}
	c.outfitIndex = map[string]map[string][]*outfit{"era": {}, "profession": {}}
	for _, id := range keys(c.outfits) {
		o := c.outfits[id]
		c.allOutfits = append(c.allOutfits, o)
		for k, index := range c.outfitIndex {
			values := o.allowed[k]
			if len(values) == 0 {
				index[""] = append(index[""], o)
			}
			for _, value := range values {
				index[value] = append(index[value], o)
			}
		}
	}
}

// Use the smallest index for a pinned scope. Wide author filters are handled
// directly against outfit restrictions instead of expanding a product.
func (c *Catalog) candidateOutfits(f constraints) []*outfit {
	if len(f["outfit"]) != 0 {
		outfits := make([]*outfit, 0, len(f["outfit"]))
		for _, id := range f["outfit"] {
			if o := c.outfits[id]; o != nil {
				outfits = append(outfits, o)
			}
		}
		return outfits
	}
	var best []*outfit
	var wildcard []*outfit
	size := len(c.allOutfits)
	for _, k := range []string{"era", "profession"} {
		if len(f[k]) != 1 {
			continue
		}
		index := c.outfitIndex[k]
		one := index[f[k][0]]
		if len(one)+len(index[""]) < size {
			size, best, wildcard = len(one)+len(index[""]), one, index[""]
		}
	}
	if size == len(c.allOutfits) {
		return c.allOutfits
	}
	return append(slices.Clone(best), wildcard...)
}

func (c *Catalog) genderChoices(ids []string) []string {
	var resolved []string
	for _, id := range ids {
		if g, ok := c.genders[id]; ok {
			if g.ResolveTo == nil {
				resolved = append(resolved, id)
			} else {
				resolved = append(resolved, g.ResolveTo...)
			}
		}
	}
	return resolved
}

func domainOverlap(a, b []string) bool {
	return len(a) == 0 || len(b) == 0 || intersects(a, b)
}

func (c *Catalog) compatible(o *outfit, f constraints) bool {
	for _, key := range []string{"era", "profession", "gender"} {
		if !domainOverlap(o.allowed[key], f[key]) {
			return false
		}
	}
	if !domainOverlap(o.species, f["species"]) || !domainOverlap(o.variations, f["variation"]) {
		return false
	}
	if len(f["species"]) == 0 || len(f["variation"]) == 0 {
		return true
	}
	for _, id := range f["species"] {
		if _, ok := slices.BinarySearch(o.species, id); !ok {
			continue
		}
		for _, v := range c.species[id].Variations {
			if allows(o.allowed["variation"], v["id"]) && slices.Contains(f["variation"], v["id"]) {
				return true
			}
		}
	}
	return false
}

func (c *Catalog) matching(raw constraints) ([]*outfit, constraints, error) {
	f := make(constraints, len(raw))
	for k, list := range raw {
		for _, id := range list {
			known := false
			switch k {
			case "outfit":
				known = c.outfits[id] != nil
			case "gender":
				_, known = c.genders[id]
			default:
				_, known = slices.BinarySearch(c.domains[k], id)
			}
			if !known {
				return nil, nil, fmt.Errorf("unknown appearance %s/%s", k, id)
			}
		}
		f[k] = list
	}
	f["gender"] = c.genderChoices(f["gender"])
	var candidates []*outfit
	for _, o := range c.candidateOutfits(f) {
		if c.compatible(o, f) {
			candidates = append(candidates, o)
		}
	}
	if len(candidates) == 0 {
		return nil, nil, fmt.Errorf("no compatible appearance combination")
	}
	// Check every explicitly supplied alternative, including a variation
	// that might be supported by only one of the requested species.
	for k, ids := range raw {
		if len(ids) == 1 {
			continue
		}
		old := f[k]
		for _, id := range ids {
			f[k] = []string{id}
			if k == "gender" {
				f[k] = c.genderChoices(f[k])
			}
			if !slices.ContainsFunc(candidates, func(o *outfit) bool {
				return (k != "outfit" || o.ID == id) && c.compatible(o, f)
			}) {
				return nil, nil, fmt.Errorf("unknown or incompatible appearance %s/%s", k, id)
			}
		}
		f[k] = old
	}
	return candidates, f, nil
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

// ValidateDeclaration checks the TOML shape without requiring the author's
// packages to be installed alongside a previously saved campaign.
func ValidateDeclaration(raw any) error {
	_, err := parse(raw)
	return err
}

func (c *Catalog) Check(raw any) error {
	f, err := parse(raw)
	if err != nil {
		return err
	}
	_, _, err = c.matching(f)
	return err
}

func (c *Catalog) generate(f constraints, seed string) (*Record, error) {
	if seed == "" || len(seed) > 160 {
		return nil, fmt.Errorf("invalid appearance seed")
	}
	candidates, remaining, err := c.matching(f)
	if err != nil {
		return nil, err
	}
	t := make(map[string]string, len(semanticTags))
	for _, k := range semanticTags {
		var options []string
		pinned := remaining[k]
		for _, value := range c.domains[k] {
			if !allows(pinned, value) {
				continue
			}
			remaining[k] = []string{value}
			if slices.ContainsFunc(candidates, func(o *outfit) bool { return c.compatible(o, remaining) }) {
				options = append(options, value)
			}
		}
		if len(options) == 0 {
			return nil, fmt.Errorf("no available appearance %s", k)
		}
		t[k] = pick(options, seed, "tag:"+k)
		remaining[k] = []string{t[k]}
		candidates = slices.DeleteFunc(candidates, func(o *outfit) bool { return !c.compatible(o, remaining) })
	}
	weighted := make([]weightedVisual[*outfit], 0, len(candidates))
	for _, o := range candidates {
		weighted = append(weighted, weightedVisual[*outfit]{o.ID, o.hash, weight(o.Weight), o})
	}
	o := chooseVisual(weighted, seed, "outfit")
	sp, g := c.species[t["species"]], c.genders[t["gender"]]
	v := sp.Variations[slices.IndexFunc(sp.Variations, func(v palette) bool { return v["id"] == t["variation"] })]
	r := &Record{
		Format: recordFormat, SchemaVersion: recordVersion, Tags: t, Seed: seed,
		Outfit: o.ID, OutfitHash: o.hash, BodyHash: c.bodyHashes[sp.ID],
		Choices: Choices{
			Palette: c.pickPalette(o.Palette, seed, "clothes:palette"), Skin: colors(v),
			Background: c.backgrounds[pick(sp.BackgroundPool, seed, "background")],
			Hair:       c.hairColors[pick(sp.HairPool, seed, "hair-color")], HairShape: pick(g.HairChoices, seed, "hair-shape"),
			Accessories: c.assemble(o, t, seed),
		},
	}
	r.Packages = c.required(r)
	return r, nil
}

func (c *Catalog) pickPalette(id, seed, channel string) *PaletteChoice {
	if id == "" {
		return nil
	}
	p := pick(c.palettes[id], seed, channel)
	return &PaletteChoice{ID: id + "/" + p["id"], Colors: colors(p)}
}

func (c *Catalog) required(r *Record) []Package {
	need := map[string]bool{}
	var add func(string)
	add = func(id string) {
		if id == "" || need[id] {
			return
		}
		need[id] = true
		for _, p := range c.dependencies[id] {
			add(p.ID)
		}
	}
	add(coreID)
	for _, k := range []string{"species", "gender", "era", "profession"} {
		add(c.owners[k+"/"+r.Tags[k]])
	}
	add(c.owners["outfit/"+r.Outfit])
	for _, a := range r.Choices.Accessories {
		add(c.owners["accessory/"+a.ID])
	}
	for _, v := range []colorAsset{r.Choices.Background, r.Choices.Hair} {
		pkg, _, _ := strings.Cut(v.ID, ":")
		add(pkg)
	}
	result := make([]Package, 0, len(need))
	for _, p := range c.packages {
		if need[p.ID] {
			result = append(result, p)
		}
	}
	return result
}

// Validate checks storage integrity independently of the installed catalog.
// A missing package is handled by the renderer using hashes, or a diagnostic.
func (c *Catalog) Validate(r *Record) error {
	if r == nil {
		return nil
	}
	bad := fmt.Errorf("invalid materialized appearance")
	if r.Format != recordFormat || r.SchemaVersion != recordVersion || r.Seed == "" || len(r.Seed) > 160 ||
		!validFullID(r.Outfit) || !validHash(r.OutfitHash) || !validHash(r.BodyHash) || len(r.Tags) != len(semanticTags) {
		return bad
	}
	for _, key := range semanticTags {
		if !validID(r.Tags[key]) {
			return bad
		}
	}
	x := r.Choices
	if !validColors(x.Skin, "base", "shade", "light", "iris") || !validPaletteChoice(x.Palette) ||
		!validID(x.HairShape) || !validFullID(x.Hair.ID) || !color.MatchString(x.Hair.Color) ||
		!validFullID(x.Background.ID) || !color.MatchString(x.Background.Color) || !color.MatchString(x.Background.Shade) ||
		x.Accessories == nil || len(x.Accessories) > len(slotNames) {
		return bad
	}
	for name, a := range x.Accessories {
		if slots[name].attachment == "" || !validFullID(a.ID) || !validHash(a.Hash) || !validPaletteChoice(a.Palette) {
			return bad
		}
	}
	seen := map[string]bool{}
	for _, p := range r.Packages {
		if !validID(p.ID) || !version.MatchString(p.Version) || seen[p.ID] {
			return bad
		}
		seen[p.ID] = true
	}
	if !seen[coreID] || len(seen) > 24 {
		return bad
	}
	return nil
}

func validPaletteChoice(p *PaletteChoice) bool {
	if p == nil {
		return true
	}
	set, row, ok := strings.Cut(p.ID, "/")
	return ok && validFullID(set) && validID(row) && validColors(p.Colors, "main", "shade", "trim")
}

func validColors(p palette, required ...string) bool {
	if len(p) > 32 {
		return false
	}
	for _, key := range required {
		if !color.MatchString(p[key]) {
			return false
		}
	}
	for k, v := range p {
		if !variableName.MatchString(k) || !color.MatchString(v) {
			return false
		}
	}
	return true
}

func (c *Catalog) Change(old *Record, key, value string) (*Record, error) {
	if old == nil || !IsTag(key) || key == "outfit" && !validFullID(value) || key != "outfit" && !validID(value) {
		return nil, fmt.Errorf("invalid appearance change")
	}
	if old.Tag(key) == value {
		return old, nil
	}
	if key == "gender" && !slices.Contains(c.domains["gender"], value) {
		return nil, fmt.Errorf("expected a concrete gender")
	}
	f := constraints{"outfit": {old.Outfit}}
	for k, v := range old.Tags {
		f[k] = []string{v}
	}
	if key == "species" {
		delete(f, "variation")
	}
	f[key] = []string{value}
	next, err := c.generate(f, old.Seed)
	if err != nil && key != "outfit" {
		delete(f, "outfit")
		next, err = c.generate(f, old.Seed)
	}
	if err != nil {
		return nil, err
	}
	if next.Tags["species"] == old.Tags["species"] {
		next.Choices.Background, next.Choices.Hair = old.Choices.Background, old.Choices.Hair
		if next.Tags["variation"] == old.Tags["variation"] {
			next.Choices.Skin = old.Choices.Skin
		}
	}
	if next.Tags["gender"] == old.Tags["gender"] {
		next.Choices.HairShape = old.Choices.HairShape
	}
	if next.OutfitHash == old.OutfitHash {
		next.Choices.Palette = old.Choices.Palette
		if c.accessoriesStillFit(next, old.Choices.Accessories) {
			next.Choices.Accessories = old.Choices.Accessories
		}
	}
	next.Packages = c.required(next)
	return next, nil
}

func (c *Catalog) accessoriesStillFit(r *Record, choices map[string]AccessoryChoice) bool {
	sp := c.species[r.Tags["species"]]
	current := map[string]*accessory{}
	for slot, choice := range choices {
		a := c.accessories[choice.ID]
		if a == nil || a.hash != choice.Hash || a.Slot != slot || !a.matches(r.Tags, sp, c.rigs[sp.Rig]) || conflictsIn(slot, a, current) {
			return false
		}
		current[slot] = a
	}
	return true
}
