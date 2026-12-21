// Package appearance resolves character portraits from declarative ATLAS packs.
package appearance

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

//go:embed atlas-appearance-*.json
var bundled embed.FS

type Package struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type pack struct {
	Package
	Format                                           string
	SchemaVersion                                    int
	Label, Description                               string
	Dependencies                                     []Package
	Reference, BackgroundDesign, Defaults, Authoring json.RawMessage
	Data                                             *struct {
		Species                                    []species
		Genders                                    []gender
		Eras, Backgrounds, HairColors, Accessories []item
		Professions                                []profession
		OutfitPalettes                             map[string][]palette
		RigProfiles                                map[string]rig
		HeadwearFittings                           map[string]fitting
		Compatibility                              map[string]map[string][]string
		OutfitAdditions                            map[string]map[string]outfit
	}
	Geometry *struct {
		Templates         map[string][][]any
		Anatomies         map[string]anatomy
		Clothes, Headwear map[string]string
		Eyewear           map[string]map[string]string
	}
}

type item struct {
	ID, Label, Color, Shade string
	Probability             *float64
}
type palette map[string]string
type species struct {
	ID, Label, Anatomy, Rig, Shape string
	Variations                     []palette
	BackgroundPool, HairPool       []string
}
type gender struct {
	ID, Label              string
	ResolveTo, HairChoices []string
}
type profession struct {
	ID, Label string
	Outfits   map[string]outfit
}
type outfit struct {
	Label, Style, Headwear string
	PaletteSet             *string
	Accessories            []string
	Variants               []variant
}
type variant struct {
	ID, Label, Style, Headwear string
	Weight                     *float64
	PaletteSet                 *string
	Accessories                []string
	When                       struct{ Species, Genders []string }
}
type rig struct {
	Crown, Chin, Throat, Collar             []float64
	Temples, Shoulders, Eyes, GlassesMounts [][]float64
	CheekY, HeadClearanceTop                float64
	Appendages                              []struct {
		Root, Tip []float64
		Split     float64
	}
}
type fitting struct {
	Seat, Top float64
	Cut       *float64
}
type anatomy struct {
	Shoulders, Appendages string
	Face                  map[string]string
	BackHair, FrontHair   map[string]map[string]string
	Variables             map[string]any
}

type Catalog struct {
	Revision     string
	JSON         []byte
	defaults     constraints
	packages     []Package
	dependencies map[string][]Package
	owners       map[string]string
	species      []species
	genders      []gender
	eras         []item
	accessories  map[string]float64
	palettes     map[string][]string
	outfits      map[string]outfit
	allowed      map[string][]string
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9._:-]{0,80}$`)
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var templateID = regexp.MustCompile(`^[a-z][a-z0-9._:-]*(/[a-z0-9._-]+)*$`)

func validID(s string) bool {
	return identifier.MatchString(s) && s != "constructor" && s != "prototype" && s != "auto" && s != "any"
}

// Load once before compiling rulesets. The client receives the exact same bytes.
func Load(dir string) (*Catalog, error) {
	var raw []json.RawMessage
	for _, name := range []string{"core", "future", "cs2", "tside", "tside-bird"} {
		data, err := bundled.ReadFile("atlas-appearance-" + name + ".json")
		if err != nil {
			return nil, err
		}
		raw = append(raw, data)
	}
	if dir != "" {
		files, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		remaining := int64(16 << 20)
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			if len(raw) >= 24 {
				return nil, fmt.Errorf("more than 24 appearance packs")
			}
			f, err := os.Open(filepath.Join(dir, file.Name()))
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(f, min(remaining, 4<<20)+1))
			f.Close()
			if err != nil {
				return nil, err
			}
			remaining -= int64(len(data))
			if remaining < 0 || len(data) > 4<<20 {
				return nil, fmt.Errorf("appearance pack size limit: %s", file.Name())
			}
			raw = append(raw, data)
		}
	}
	return build(raw)
}

// Validate a studio configuration against the same package rules as the
// built-in catalog. Studio choices apply to previews for this campaign.
func (c *Catalog) Studio(extra []json.RawMessage, disabled []string) error {
	var base []json.RawMessage
	if err := json.Unmarshal(c.JSON, &base); err != nil {
		return err
	}
	positions := make(map[string]int, len(base)+len(extra))
	ids := make([]string, 0, len(base)+len(extra))
	for i, entry := range base {
		var metadata Package
		if err := json.Unmarshal(entry, &metadata); err != nil {
			return err
		}
		positions[metadata.ID] = i
		ids = append(ids, metadata.ID)
	}
	seen := map[string]bool{}
	for _, entry := range extra {
		var metadata Package
		if err := json.Unmarshal(entry, &metadata); err != nil {
			return err
		}
		if seen[metadata.ID] {
			return fmt.Errorf("duplicate appearance pack %q", metadata.ID)
		}
		seen[metadata.ID] = true
		if i, ok := positions[metadata.ID]; ok {
			base[i] = entry
		} else {
			positions[metadata.ID] = len(base)
			base = append(base, entry)
			ids = append(ids, metadata.ID)
		}
	}
	blocked := make(map[string]bool, len(disabled))
	for _, id := range disabled {
		blocked[id] = true
	}
	packs := make([]json.RawMessage, 0, len(base))
	for i, entry := range base {
		if !blocked[ids[i]] {
			packs = append(packs, entry)
		}
	}
	_, err := build(packs)
	return err
}

func build(raw []json.RawMessage) (*Catalog, error) {
	c := &Catalog{owners: map[string]string{}, dependencies: map[string][]Package{}, outfits: map[string]outfit{}, allowed: map[string][]string{}, accessories: map[string]float64{}, palettes: map[string][]string{}}
	byID := map[string]*pack{}
	var packs []*pack
	for i, data := range raw {
		p := new(pack)
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(p); err != nil {
			return nil, fmt.Errorf("appearance pack %d: %w", i, err)
		}
		if p.Data == nil || p.Geometry == nil || p.Format != "atlas-appearance-pack" || p.SchemaVersion != 1 || !validID(p.ID) || !version.MatchString(p.Version) || p.Label == "" || len([]rune(p.Label)) > 160 || byID[p.ID] != nil {
			return nil, fmt.Errorf("invalid or duplicate appearance pack %q", p.ID)
		}
		if p.ID != "atlas.core" && (p.Reference != nil || p.BackgroundDesign != nil || p.Defaults != nil) {
			return nil, fmt.Errorf("%s overrides core", p.ID)
		}
		if err := checkDocument(data); err != nil {
			return nil, fmt.Errorf("%s: %w", p.ID, err)
		}
		byID[p.ID] = p
		packs = append(packs, p)
	}
	if byID["atlas.core"] == nil || len(byID["atlas.core"].Dependencies) != 0 {
		return nil, fmt.Errorf("missing or invalid atlas.core")
	}
	var defaults map[string]any
	if err := json.Unmarshal(byID["atlas.core"].Defaults, &defaults); err != nil {
		return nil, err
	}
	delete(defaults, "preview")
	var err error
	c.defaults, err = parse(defaults)
	if err != nil {
		return nil, fmt.Errorf("core defaults: %w", err)
	}
	visited := map[string]bool{}
	var visit func(*pack) error
	visit = func(p *pack) error {
		if done, ok := visited[p.ID]; ok {
			if !done {
				return fmt.Errorf("cyclic appearance dependency %s", p.ID)
			}
			return nil
		}
		visited[p.ID] = false
		seen := map[string]bool{}
		for _, dep := range p.Dependencies {
			other := byID[dep.ID]
			if other == nil || other.Version != dep.Version || seen[dep.ID] {
				return fmt.Errorf("%s: invalid dependency %s %s", p.ID, dep.ID, dep.Version)
			}
			seen[dep.ID] = true
			if err := visit(other); err != nil {
				return err
			}
		}
		visited[p.ID] = true
		c.packages = append(c.packages, p.Package)
		c.dependencies[p.ID] = p.Dependencies
		return c.merge(p)
	}
	for _, p := range packs {
		if err := visit(p); err != nil {
			return nil, err
		}
	}
	if err := c.validate(packs); err != nil {
		return nil, err
	}
	if _, err := c.choose(c.defaults, "defaults"); err != nil {
		return nil, err
	}
	data, err := json.Marshal(raw)
	c.JSON = data
	c.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
	return c, err
}

func (c *Catalog) merge(p *pack) error {
	d, g := p.Data, p.Geometry
	var issue error
	claim := func(kind, id string) {
		key := kind + "/" + id
		ok := validID(id)
		if kind == "template" {
			ok = len(id) <= 160 && templateID.MatchString(id) && strings.HasPrefix(id, p.ID+":")
		}
		if kind == "outfit" {
			a, b, _ := strings.Cut(id, "/")
			ok = validID(a) && validID(b)
		}
		if !ok || c.owners[key] != "" {
			issue = fmt.Errorf("%s: invalid or duplicate %s", p.ID, key)
		}
		c.owners[key] = p.ID
	}
	for kind, list := range map[string][]item{"era": d.Eras, "background": d.Backgrounds, "hair": d.HairColors, "accessory": d.Accessories} {
		for _, v := range list {
			claim(kind, v.ID)
			if kind != "hair" && v.Label == "" {
				return fmt.Errorf("missing label: %s", v.ID)
			}
		}
	}
	for _, a := range d.Accessories {
		if a.Probability == nil || *a.Probability < 0 || *a.Probability > 1 {
			return fmt.Errorf("invalid probability: %s", a.ID)
		}
		c.accessories[a.ID] = *a.Probability
	}
	for _, s := range d.Species {
		claim("species", s.ID)
	}
	for _, g := range d.Genders {
		claim("gender", g.ID)
	}
	c.species = append(c.species, d.Species...)
	c.genders = append(c.genders, d.Genders...)
	c.eras = append(c.eras, d.Eras...)
	add := func(id string, outfits map[string]outfit) {
		for era, o := range outfits {
			key := id + "/" + era
			claim("outfit", key)
			c.outfits[key] = o
		}
	}
	for _, v := range d.Professions {
		claim("profession", v.ID)
		if v.Label == "" || v.Outfits == nil {
			return fmt.Errorf("invalid profession %s", v.ID)
		}
		add(v.ID, v.Outfits)
	}
	for id, rows := range d.OutfitAdditions {
		add(id, rows)
	}
	for id, list := range d.OutfitPalettes {
		claim("palette", id)
		for _, v := range list {
			c.palettes[id] = append(c.palettes[id], v["id"])
		}
	}
	for id := range d.RigProfiles {
		claim("rig", id)
	}
	for id := range d.HeadwearFittings {
		claim("fit", id)
	}
	for id := range g.Templates {
		claim("template", id)
	}
	for id := range g.Anatomies {
		claim("anatomy", id)
	}
	for id := range g.Clothes {
		claim("clothes", id)
	}
	for id := range g.Headwear {
		claim("headwear", id)
	}
	for id := range g.Eyewear {
		claim("eyewear", id)
	}
	for sp, eras := range d.Compatibility {
		if !validID(sp) || eras == nil {
			return fmt.Errorf("invalid compatibility species %s", sp)
		}
		for era, list := range eras {
			if !validID(sp) || !validID(era) || list == nil || len(list) > 200 {
				return fmt.Errorf("invalid compatibility %s/%s", sp, era)
			}
			key := sp + "/" + era
			for _, id := range list {
				if !slices.Contains(c.allowed[key], id) {
					c.allowed[key] = append(c.allowed[key], id)
					if id != "none" {
						c.owners["rule/"+key+"/"+id] = p.ID
					}
				}
			}
		}
	}
	return issue
}
