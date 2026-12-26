package appearance

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"planar/internal/rulesource"
)

const recordFormat = "atlas-appearance-record"
const recordVersion = 4

// Records are immutable. Changes create a replacement so snapshots and rollback
// retain the previous materialized choices as the catalog changes.
type Record struct {
	Format        string            `json:"format"`
	SchemaVersion int               `json:"schemaVersion"`
	Tags          map[string]string `json:"tags"`
	Seed          string            `json:"seed"`
	Outfit        string            `json:"outfit,omitempty"`
	NoOutfit      bool              `json:"noOutfit,omitempty"`
	OutfitHash    string            `json:"outfitHash,omitempty"`
	BodyHash      string            `json:"bodyHash"`
	Choices       Choices           `json:"choices"`
	Packages      []Package         `json:"packages"`
}

func (r *Record) UnmarshalJSON(data []byte) error {
	type wire Record
	var current wire
	if err := json.Unmarshal(data, &current); err != nil {
		// Schema 2 stored color and palette IDs as strings and accessories as
		// an array. Refresh only needs the identity, including resolved tags.
		var legacy struct {
			wire
			Choices struct {
				Gender    string `json:"gender"`
				Variation string `json:"variation"`
			} `json:"choices"`
		}
		if json.Unmarshal(data, &legacy) != nil || legacy.Format != recordFormat || legacy.SchemaVersion != 2 {
			return err
		}
		current = legacy.wire
		if current.Tags["gender"] != "" && legacy.Choices.Gender != "" {
			current.Tags["gender"] = legacy.Choices.Gender
		}
		if current.Tags["variation"] == "auto" && legacy.Choices.Variation != "" {
			current.Tags["variation"] = legacy.Choices.Variation
		}
	}
	*r = Record(current)
	return nil
}

func (r *Record) Tag(key string) string {
	if key == "outfit" {
		if r.Outfit == "" {
			return "none"
		}
		return r.Outfit
	}
	return r.Tags[key]
}

type Choices struct {
	Palette     *PaletteChoice             `json:"palette,omitempty"`
	Skin        palette                    `json:"skin"`
	Background  colorAsset                 `json:"background"`
	Hair        colorAsset                 `json:"hair,omitzero"`
	Traits      map[string]string          `json:"traits"`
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
		if !IsTag(key) && key != "hair" {
			return nil, fmt.Errorf("unknown appearance.%s", key)
		}
		list, err := rulesource.Strings(value, "appearance."+key, true)
		if err != nil || len(list) == 0 || len(list) > 256 {
			return nil, fmt.Errorf("invalid appearance.%s", key)
		}
		if len(list) == 1 && (list[0] == "any" || list[0] == "auto") {
			continue
		}
		if key == "hair" || key == "outfit" && len(list) == 1 && list[0] == "none" {
			if len(list) != 1 || list[0] != "none" {
				return nil, fmt.Errorf("expected appearance.%s = none", key)
			}
			f[key] = list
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
		// Some old packs encode "unclothed" as an empty outfit. It can
		// still be named explicitly, but must never win an automatic roll.
		if len(c.geometry.Templates[c.geometry.Clothes[o.Clothes]]) == 0 {
			continue
		}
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

func (sp species) hasVariation(a, b []string) bool {
	for _, v := range sp.Variations {
		if allows(a, v["id"]) && allows(b, v["id"]) {
			return true
		}
	}
	return false
}

// A nil outfit checks only biology. Never expand the product of species,
// ages, colors and clothing when checking author-supplied lists.
func (c *Catalog) compatible(o *outfit, f constraints) bool {
	var variations []string
	speciesIDs := f["species"]
	if o != nil {
		for _, k := range []string{"era", "profession", "gender"} {
			if !domainOverlap(o.allowed[k], f[k]) {
				return false
			}
		}
		variations = o.allowed["variation"]
		if len(speciesIDs) == 0 {
			speciesIDs = o.species
		}
	} else if len(speciesIDs) == 0 {
		speciesIDs = c.domains["species"]
	}
	for _, id := range speciesIDs {
		if o != nil {
			if _, ok := slices.BinarySearch(o.species, id); !ok {
				continue
			}
		}
		sp := c.species[id]
		if !sp.hasVariation(variations, f["variation"]) {
			continue
		}
		for _, age := range f["age"] {
			if _, ok := sp.Profiles[age]; ok && (o == nil || allows(o.profileAges[id], age)) {
				return true
			}
		}
	}
	return false
}

func (f constraints) requiresOutfit() bool {
	return len(f["era"]) != 0 || len(f["profession"]) != 0 || len(f["outfit"]) != 0
}

func (c *Catalog) matching(raw constraints) ([]*outfit, constraints, error) {
	return c.matchingDomains(raw, nil)
}

// WithOptionalWardrobe shares the immutable catalog data. Brushes can roll
// game tags without inventing a portrait for an uninstalled wardrobe pack.
func (c *Catalog) WithOptionalWardrobe() *Catalog {
	if c.optionalWardrobe {
		return c
	}
	view := *c
	view.optionalWardrobe = true
	return &view
}

func (c *Catalog) matchingDomains(raw constraints, implicit map[string]bool) ([]*outfit, constraints, error) {
	f := constraints{"age": {"adult"}}
	missingWardrobe := false
	for k, list := range raw {
		for _, id := range list {
			var known bool
			switch k {
			case "outfit":
				known = id == "none" || c.outfits[id] != nil
			case "hair":
				known = id == "none"
			case "gender":
				_, known = c.genders[id]
			default:
				_, known = slices.BinarySearch(c.domains[k], id)
			}
			if !known {
				if c.optionalWardrobe && (k == "era" || k == "profession" || k == "outfit") {
					missingWardrobe = true
					continue
				}
				return nil, nil, fmt.Errorf("unknown appearance %s/%s", k, id)
			}
		}
		f[k] = list
	}
	f["gender"] = c.genderChoices(f["gender"])
	disabled := slices.Contains(f["outfit"], "none")
	if disabled && (len(f["era"]) > 0 || len(f["profession"]) > 0) {
		return nil, nil, fmt.Errorf("appearance.outfit = none excludes era and profession")
	}
	var candidates []*outfit
	if !missingWardrobe && !disabled && f.requiresOutfit() {
		for _, o := range c.candidateOutfits(f) {
			if c.compatible(o, f) {
				candidates = append(candidates, o)
			}
		}
		if len(candidates) == 0 {
			return nil, nil, fmt.Errorf("no compatible outfit for appearance %v", raw)
		}
	} else if !c.compatible(nil, f) {
		return nil, nil, fmt.Errorf("no compatible biological profile for appearance %v", raw)
	}
	for k, ids := range raw {
		if len(ids) < 2 || implicit[k] {
			continue
		}
		old := f[k]
		for _, id := range ids {
			f[k] = []string{id}
			if k == "gender" {
				f[k] = c.genderChoices(f[k])
			}
			ok := c.compatible(nil, f)
			if len(candidates) > 0 {
				ok = slices.ContainsFunc(candidates, func(o *outfit) bool { return (k != "outfit" || o.ID == id) && c.compatible(o, f) })
			}
			if !ok {
				return nil, nil, fmt.Errorf("incompatible appearance %s/%s", k, id)
			}
		}
		f[k] = old
	}
	return candidates, f, nil
}

// GenerateNPC samples all available ages for the chosen species. Authored
// presets and character declarations retain their usual default age.
func (c *Catalog) GenerateNPC(seed string) (*Record, error) {
	return c.generate(constraints{"age": c.domains["age"]}, seed)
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
	return c.materialize(f, seed, nil)
}

func (c *Catalog) materialize(f constraints, seed string, previous *Record) (*Record, error) {
	if seed == "" || len(seed) > 160 {
		return nil, fmt.Errorf("invalid appearance seed")
	}
	candidates, remaining, err := c.matching(f)
	if err != nil {
		return nil, err
	}
	return c.materializeMatched(remaining, candidates, seed, previous)
}

func (c *Catalog) materializeMatched(remaining constraints, candidates []*outfit, seed string, previous *Record) (*Record, error) {
	if c.optionalWardrobe && len(candidates) == 0 && remaining.requiresOutfit() && !slices.Contains(remaining["outfit"], "none") {
		return nil, nil
	}
	var err error
	tags := make(map[string]string, len(semanticTags))
	candidates, err = c.selectTags(biologyTags, remaining, candidates, tags, seed)
	if err != nil {
		return nil, err
	}
	// With no clothing constraints, resolve biology first. Lack of a
	// compatible outfit is then a complete and valid result.
	if !remaining.requiresOutfit() {
		for _, o := range c.allOutfits {
			if c.compatible(o, remaining) {
				candidates = append(candidates, o)
			}
		}
	}
	// Roll across all compatible outfits. Only the chosen outfit's remaining
	// era and profession options participate in the subsequent tag rolls.
	var selected *outfit
	if len(candidates) > 0 {
		weighted := make([]weightedVisual[*outfit], 0, len(candidates))
		for _, o := range candidates {
			weighted = append(weighted, weightedVisual[*outfit]{o.ID, o.hash, weight(o.Weight), o})
		}
		selected = chooseVisual(weighted, seed, "outfit")
		if _, err := c.selectTags(wardrobeTags, remaining, []*outfit{selected}, tags, seed); err != nil {
			return nil, err
		}
	}
	r, err := c.makeRecord(tags, selected, seed, previous, len(remaining["hair"]) != 0)
	if err == nil {
		r.NoOutfit = slices.Contains(remaining["outfit"], "none")
	}
	return r, err
}

func (c *Catalog) selectTags(keys []string, remaining constraints, candidates []*outfit, t map[string]string, seed string) ([]*outfit, error) {
	for _, k := range keys {
		if (k == "era" || k == "profession") && len(c.domains[k]) == 0 {
			continue
		}
		var options []string
		pinned := remaining[k]
		domain := c.domains[k]
		if k == "variation" {
			domain = nil
			for _, v := range c.species[t["species"]].Variations {
				domain = append(domain, v["id"])
			}
			slices.Sort(domain)
		}
		for _, value := range domain {
			if !allows(pinned, value) {
				continue
			}
			remaining[k] = []string{value}
			if (len(candidates) == 0 && c.compatible(nil, remaining)) ||
				slices.ContainsFunc(candidates, func(o *outfit) bool { return c.compatible(o, remaining) }) {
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
	return candidates, nil
}

func (c *Catalog) makeRecord(t map[string]string, o *outfit, seed string, previous *Record, noHair bool) (*Record, error) {
	sp := c.species[t["species"]]
	prof := sp.Profiles[t["age"]]
	v := sp.Variations[slices.IndexFunc(sp.Variations, func(v palette) bool { return v["id"] == t["variation"] })]
	r := &Record{
		Format: recordFormat, SchemaVersion: recordVersion, Tags: t, Seed: seed,
		Choices: Choices{Skin: colors(v), Background: c.backgrounds[pick(sp.BackgroundPool, seed, "background")],
			Accessories: map[string]AccessoryChoice{}, Traits: map[string]string{}},
	}
	if len(prof.HairPool) > 0 {
		r.Choices.Hair = c.hairColors[pick(prof.HairPool, seed, "hair-color")]
	}
	if o != nil {
		r.Outfit, r.OutfitHash = o.ID, o.hash
		r.Choices.Palette = c.pickPalette(o.Palette, seed, "clothes:palette")
		r.Choices.Accessories = c.assemble(o, t, seed)
	}
	if err := c.selectTraits(r, previous, noHair); err != nil {
		return nil, err
	}
	if previous != nil {
		c.retainChoices(r, previous)
	}
	r.BodyHash = c.bodyHash(r)
	r.Packages = c.required(r)
	return r, nil
}

func (g traitGroup) matches(tags map[string]string) bool {
	for k, ids := range g.Tags {
		if !allows(ids, tags[k]) {
			return false
		}
	}
	return true
}

func (c *Catalog) selectTraits(r, old *Record, noHair bool) error {
	prof := c.species[r.Tag("species")].Profiles[r.Tag("age")]
	var prior []traitGroup
	if old != nil && old.Tag("species") == r.Tag("species") {
		prev := c.species[old.Tag("species")].Profiles[old.Tag("age")]
		prior = c.geometry.Anatomies[prev.Anatomy].TraitGroups
	}
	for _, group := range c.geometry.Anatomies[prof.Anatomy].TraitGroups {
		if !group.matches(r.Tags) || noHair && group.ID == "hair" {
			continue
		}
		if old != nil && old.Tag("species") == r.Tag("species") {
			id := old.Choices.Traits[group.ID]
			if id != "" && slices.ContainsFunc(group.Items, func(i traitItem) bool { return i.ID == id }) {
				r.Choices.Traits[group.ID] = id
				continue
			}
			if old.Tag("age") == r.Tag("age") && old.Tag("gender") == r.Tag("gender") && old.Tag("variation") == r.Tag("variation") {
				if id != "" {
					return fmt.Errorf("unavailable appearance trait %s/%s", group.ID, id)
				}
				continue
			}
			if id == "" && slices.ContainsFunc(prior, func(g traitGroup) bool { return g.ID == group.ID && g.matches(old.Tags) }) {
				continue
			}
		}
		channel := "trait:" + group.ID
		if random(r.Seed, channel+":chance") >= *group.Chance {
			continue
		}
		total := 0.0
		for _, item := range group.Items {
			total += item.Weight
		}
		roll := random(r.Seed, channel+":item") * total
		for i, item := range group.Items {
			roll -= item.Weight
			if roll < 0 || i == len(group.Items)-1 {
				r.Choices.Traits[group.ID] = item.ID
				break
			}
		}
	}
	return nil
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
	for _, k := range []string{"species", "age", "gender", "era", "profession"} {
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
	if r.Format != recordFormat || r.SchemaVersion != recordVersion || r.Seed == "" || len(r.Seed) > 160 {
		return bad
	}
	x := r.Choices
	if r.Outfit == "" {
		if r.OutfitHash != "" || x.Palette != nil || len(x.Accessories) != 0 || r.Tags["era"] != "" || r.Tags["profession"] != "" {
			return bad
		}
	} else if r.NoOutfit || !validFullID(r.Outfit) || !validHash(r.OutfitHash) {
		return bad
	}
	for key, value := range r.Tags {
		if !slices.Contains(semanticTags, key) || !validID(value) {
			return bad
		}
	}
	if r.Tags["species"] == "" || r.Tags["gender"] == "" || r.Tags["variation"] == "" {
		return bad
	}
	if r.Tags["age"] == "" || x.Traits == nil || len(x.Traits) > maxTraitGroups {
		return bad
	}
	for group, item := range x.Traits {
		if !validID(group) || !validID(item) {
			return bad
		}
	}
	count := 3 + len(x.Traits)
	if len(r.BodyHash) != count*65-1 {
		return bad
	}
	parts := strings.Split(r.BodyHash, ".")
	if len(parts) != count || slices.ContainsFunc(parts, func(part string) bool { return !validHash(part) }) {
		return bad
	}
	if !validColors(x.Skin, "base", "shade", "light", "iris") || !validPaletteChoice(x.Palette) ||
		x.Hair != (colorAsset{}) && (!validFullID(x.Hair.ID) || !color.MatchString(x.Hair.Color)) ||
		!validFullID(x.Background.ID) || !color.MatchString(x.Background.Color) || !color.MatchString(x.Background.Shade) ||
		x.Accessories == nil || len(x.Accessories) > len(slotNames) {
		return bad
	}
	if !strings.HasSuffix(r.BodyHash, "."+colorHash(x)) {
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

// ValidateStored accepts an obsolete record only as a regeneration request.
// No old geometry, colors, accessories or wardrobe choices are interpreted.
func (c *Catalog) ValidateStored(r *Record) error {
	if r != nil && r.SchemaVersion > 0 && r.SchemaVersion < recordVersion && r.Format == recordFormat &&
		len(r.Seed) > 0 && len(r.Seed) <= 160 && validID(r.Tags["species"]) && validID(r.Tags["gender"]) && validID(r.Tags["variation"]) {
		return nil
	}
	return c.Validate(r)
}

// RefreshSaved keeps an existing character's decision to have no outfit.
// Studio samples can still opt into new clothing via Refresh.
func (c *Catalog) RefreshSaved(old *Record) *Record {
	if old != nil && old.SchemaVersion == recordVersion && old.Outfit == "" {
		return old
	}
	return c.Refresh(old)
}

// Refresh runs on catalog changes and save import, never per token or frame.
// Keep a usable outfit pinned. An empty wardrobe is temporary, unlike an
// explicit outfit = "none". A missing species can return with its pack.
func (c *Catalog) Refresh(old *Record) *Record {
	if old == nil {
		return nil
	}
	if old.SchemaVersion != recordVersion {
		// Only reuse the saved identity. Missing species stay pending until
		// their extension is installed, without substituting a different one.
		f := constraints{}
		for _, k := range biologyTags {
			if v := old.Tags[k]; v != "" {
				f[k] = []string{v}
			}
		}
		if old.NoOutfit {
			f["outfit"] = []string{"none"}
		}
		if next, err := c.generate(f, old.Seed); err == nil {
			return next
		}
		return old
	}
	o := c.outfits[old.Outfit]
	if old.NoOutfit || old.Outfit == "" && len(c.allOutfits) == 0 {
		return old
	}
	if o != nil && o.hash == old.OutfitHash && o.fitsRecord(old) && c.accessoriesStillFit(old, old.Choices.Accessories) {
		return old
	}
	if c.bodyHash(old) != old.BodyHash {
		return old
	}
	f := constraints{}
	for _, k := range biologyTags {
		f[k] = []string{old.Tag(k)}
	}
	if o != nil {
		f["outfit"] = []string{o.ID}
	}
	next, err := c.materialize(f, old.Seed, old)
	if err != nil && o != nil {
		delete(f, "outfit")
		next, err = c.materialize(f, old.Seed, old)
	}
	if err != nil || next.Outfit == "" && old.Outfit == "" {
		return old
	}
	return next
}

func (o *outfit) fitsRecord(r *Record) bool {
	if _, ok := slices.BinarySearch(o.species, r.Tag("species")); !ok || !allows(o.profileAges[r.Tag("species")], r.Tag("age")) {
		return false
	}
	for k, ids := range o.allowed {
		if !allows(ids, r.Tag(k)) {
			return false
		}
	}
	return true
}

func (c *Catalog) Change(old *Record, key, value string) (*Record, error) {
	automaticVariation := key == "variation" && value == "auto"
	if old == nil || !IsTag(key) || key == "outfit" && value != "none" && !validFullID(value) || key != "outfit" && !automaticVariation && !validID(value) {
		return nil, fmt.Errorf("invalid appearance change")
	}
	if old.Tag(key) == value && !(key == "outfit" && value == "none" && !old.NoOutfit) {
		return old, nil
	}
	if old.SchemaVersion != recordVersion || c.bodyHash(old) != old.BodyHash {
		return nil, fmt.Errorf("unavailable appearance profile or trait for %s/%s", old.Tag("species"), old.Tag("age"))
	}
	f := constraints{"age": {old.Tag("age")}}
	if old.Outfit != "" || old.NoOutfit {
		f["outfit"] = []string{old.Tag("outfit")}
	}
	for k, v := range old.Tags {
		f[k] = []string{v}
	}
	if key == "species" {
		delete(f, "variation")
	}
	if automaticVariation {
		delete(f, key)
	} else {
		f[key] = []string{value}
	}
	next, err := c.materialize(f, old.Seed, old)
	if err != nil && key == "outfit" {
		delete(f, "era")
		delete(f, "profession")
		return c.materialize(f, old.Seed, old)
	}
	if err != nil {
		delete(f, "outfit")
		next, err = c.materialize(f, old.Seed, old)
	}
	if err != nil && (key == "age" || key == "species" || key == "variation" || key == "gender") {
		delete(f, "era")
		delete(f, "profession")
		next, err = c.materialize(f, old.Seed, old)
	}
	return next, err
}

func (c *Catalog) retainChoices(next, old *Record) {
	if next.Tags["species"] == old.Tags["species"] {
		next.Choices.Background = old.Choices.Background
		prof := c.species[next.Tag("species")].Profiles[next.Tag("age")]
		if slices.Contains(prof.HairPool, old.Choices.Hair.ID) {
			next.Choices.Hair = old.Choices.Hair
		}
		if next.Tags["variation"] == old.Tags["variation"] {
			next.Choices.Skin = old.Choices.Skin
		}
	}
	if next.OutfitHash == old.OutfitHash {
		next.Choices.Palette = old.Choices.Palette
		if c.accessoriesStillFit(next, old.Choices.Accessories) {
			next.Choices.Accessories = old.Choices.Accessories
		}
	}
}

func (c *Catalog) accessoriesStillFit(r *Record, choices map[string]AccessoryChoice) bool {
	sp := c.species[r.Tags["species"]].Profiles[r.Tag("age")]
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
