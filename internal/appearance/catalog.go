// Package appearance materializes character portraits from declarative packs.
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

const coreID = "atlas.core"
const schemaVersion = 2

type Package struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type pack struct {
	Package
	Format                                string
	SchemaVersion                         int
	Label, Description                    string
	Dependencies                          []Package
	Reference, BackgroundDesign, Defaults json.RawMessage
	Data                                  packData
	Geometry                              packGeometry
}

type packData struct {
	Species                 []species
	Genders                 []gender
	Eras, Professions       []tag
	Backgrounds, HairColors []colorAsset
	Outfits                 []outfit
	Accessories             []accessory
	Palettes                map[string][]palette
	RigProfiles             map[string]rig
	HeadwearFittings        map[string]fitting
}

type packGeometry struct {
	Templates map[string][][]any
	Anatomies map[string]anatomy
	Clothes   map[string]string
}

type tag struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type colorAsset struct {
	tag
	Color string `json:"color"`
	Shade string `json:"shade,omitempty"`
}
type palette map[string]string
type species struct {
	tag
	Anatomy        string    `json:"anatomy"`
	Rig            string    `json:"rig"`
	Variations     []palette `json:"variations"`
	BackgroundPool []string  `json:"backgroundPool"`
	HairPool       []string  `json:"hairPool"`
}
type gender struct {
	tag
	ResolveTo   []string `json:"resolveTo,omitempty"`
	HairChoices []string `json:"hairChoices,omitempty"`
}
type rig struct {
	Crown            []float64   `json:"crown"`
	Chin             []float64   `json:"chin"`
	Throat           []float64   `json:"throat"`
	Collar           []float64   `json:"collar"`
	Temples          [][]float64 `json:"temples"`
	Shoulders        [][]float64 `json:"shoulders"`
	Eyes             [][]float64 `json:"eyes"`
	GlassesMounts    [][]float64 `json:"glassesMounts"`
	Ears             [][]float64 `json:"ears,omitempty"`
	CheekY           float64     `json:"cheekY"`
	HeadClearanceTop float64     `json:"headClearanceTop,omitempty"`
	Appendages       []struct {
		Root  []float64 `json:"root"`
		Tip   []float64 `json:"tip"`
		Split float64   `json:"split"`
	} `json:"appendages"`
}
type fitting struct {
	Seat float64  `json:"seat"`
	Top  float64  `json:"top"`
	Cut  *float64 `json:"cut"`
}
type anatomy struct {
	Shoulders  string                       `json:"shoulders"`
	Appendages string                       `json:"appendages"`
	Face       map[string]string            `json:"face"`
	BackHair   map[string]map[string]string `json:"backHair"`
	FrontHair  map[string]map[string]string `json:"frontHair"`
	Variables  map[string]any               `json:"variables,omitempty"`
	varOrder   []string
}

type Catalog struct {
	Revision string
	JSON     []byte
	RawJSON  []byte

	defaults       constraints
	packages       []Package
	dependencies   map[string][]Package
	owners         map[string]string
	species        map[string]species
	genders        map[string]gender
	eras           map[string]tag
	professions    map[string]tag
	backgrounds    map[string]colorAsset
	hairColors     map[string]colorAsset
	rigs           map[string]rig
	fittings       map[string]fitting
	geometry       packGeometry
	palettes       map[string][]palette
	accessories    map[string]*accessory
	outfits        map[string]*outfit
	accessorySlots map[string][]*accessory
	outfitIndex    map[string]map[string][]*outfit
	allOutfits     []*outfit
	bodyHashes     map[string]string
	domains        map[string][]string
	clothFields    map[string][]string
	refs           json.RawMessage
	background     json.RawMessage
	sourceFiles    map[string]string
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,80}$`)
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var templateID = regexp.MustCompile(`^[a-z][a-z0-9._-]*(/[a-z0-9._-]+)*$`)

func validID(s string) bool {
	return identifier.MatchString(s) && s != "constructor" && s != "prototype" && s != "auto" && s != "any"
}

func validFullID(id string) bool {
	pkg, local, ok := strings.Cut(id, ":")
	return ok && validID(pkg) && validID(local)
}

func Load(dir string) (*Catalog, error) {
	var raw []json.RawMessage
	for _, name := range []string{"core", "future", "modern-bandit", "modern-soldier"} {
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
	c, err := build(raw)
	if err != nil {
		return nil, err
	}
	c.sourceFiles = make(map[string]string, len(raw))
	for _, data := range raw {
		source := string(data)
		c.sourceFiles[SourceDigest(source)] = source
	}
	return c, nil
}

const MaxPackBytes = 4 << 20
const MaxLocalPackBytes = 16 << 20
const MaxPacks = 24

func SourceDigest(source string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(source))) }

func (c *Catalog) SourceFile(digest string) (string, bool) {
	source, ok := c.sourceFiles[digest]
	return source, ok
}

func (c *Catalog) SourceDigests() []string { return keys(c.sourceFiles) }

// Extend combines project packs with the common catalog. Multiple paths can
// reference the same pack, but different definitions cannot share a pack ID.
func (c *Catalog) Extend(files map[string]string) (*Catalog, error) {
	if len(files) == 0 {
		return c, nil
	}
	if len(files) > MaxPacks {
		return nil, fmt.Errorf("more than %d project appearance files", MaxPacks)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(c.RawJSON, &raw); err != nil {
		return nil, err
	}
	byID := make(map[string]json.RawMessage, len(raw))
	for _, entry := range raw {
		var metadata Package
		if err := json.Unmarshal(entry, &metadata); err != nil {
			return nil, err
		}
		byID[metadata.ID] = entry
	}
	total, added := 0, false
	for _, name := range keys(files) {
		source := files[name]
		total += len(source)
		if len(source) > MaxPackBytes || total > MaxLocalPackBytes {
			return nil, fmt.Errorf("appearance pack size limit: %s", name)
		}
		encoded, err := json.Marshal(json.RawMessage(source))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		entry := json.RawMessage(encoded)
		var metadata Package
		if err := json.Unmarshal(entry, &metadata); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if previous, ok := byID[metadata.ID]; ok {
			if !bytes.Equal(previous, entry) {
				return nil, fmt.Errorf("%s: conflicting appearance pack %q", name, metadata.ID)
			}
			continue
		}
		byID[metadata.ID] = entry
		raw = append(raw, entry)
		added = true
	}
	if !added {
		return c, nil
	}
	return build(raw)
}

// Studio returns the same compiled catalog used by generation. Configuration
// is scoped to the existing campaign preview tool.
func (c *Catalog) Studio(extra []json.RawMessage, disabled []string) (*Catalog, error) {
	if len(extra) == 0 && len(disabled) == 0 {
		return c, nil
	}
	var base []json.RawMessage
	if err := json.Unmarshal(c.RawJSON, &base); err != nil {
		return nil, err
	}
	byID := map[string]json.RawMessage{}
	for _, entry := range base {
		var metadata Package
		if err := json.Unmarshal(entry, &metadata); err != nil {
			return nil, err
		}
		byID[metadata.ID] = entry
	}
	seen := map[string]bool{}
	for _, entry := range extra {
		var metadata Package
		if err := json.Unmarshal(entry, &metadata); err != nil {
			return nil, err
		}
		if seen[metadata.ID] {
			return nil, fmt.Errorf("duplicate appearance pack %q", metadata.ID)
		}
		seen[metadata.ID] = true
		byID[metadata.ID] = entry
	}
	for _, id := range disabled {
		delete(byID, id)
	}
	var packs []json.RawMessage
	for _, id := range keys(byID) {
		packs = append(packs, byID[id])
	}
	return build(packs)
}

func keys[V any](m map[string]V) []string {
	result := make([]string, 0, len(m))
	for k := range m {
		result = append(result, k)
	}
	slices.Sort(result)
	return result
}

func decodeStrict(data []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected a single JSON document")
	}
	return nil
}

func build(raw []json.RawMessage) (*Catalog, error) {
	if len(raw) > 24 {
		return nil, fmt.Errorf("more than 24 appearance packs")
	}
	c := &Catalog{
		owners: map[string]string{}, dependencies: map[string][]Package{},
		species: map[string]species{}, genders: map[string]gender{}, eras: map[string]tag{}, professions: map[string]tag{},
		backgrounds: map[string]colorAsset{}, hairColors: map[string]colorAsset{},
		rigs: map[string]rig{}, fittings: map[string]fitting{}, palettes: map[string][]palette{},
		geometry: packGeometry{map[string][][]any{}, map[string]anatomy{}, map[string]string{}},
		outfits:  map[string]*outfit{}, accessories: map[string]*accessory{}, bodyHashes: map[string]string{},
	}
	byID := map[string]*pack{}
	rawByID := map[string]json.RawMessage{}
	for i, data := range raw {
		if len(data) > 4<<20 {
			return nil, fmt.Errorf("appearance pack %d exceeds 4 MiB", i)
		}
		p := new(pack)
		if err := checkDocument(data); err != nil {
			return nil, fmt.Errorf("appearance pack %d: %w", i, err)
		}
		if err := decodeStrict(data, p); err != nil {
			return nil, fmt.Errorf("appearance pack %d: %w", i, err)
		}
		if p.Format != "atlas-appearance-pack" || p.SchemaVersion != schemaVersion || !validID(p.ID) || !version.MatchString(p.Version) || !validLabel(p.Label) || byID[p.ID] != nil {
			return nil, fmt.Errorf("invalid or duplicate appearance pack %q", p.ID)
		}
		if p.ID != coreID && (p.Reference != nil || p.BackgroundDesign != nil || p.Defaults != nil) {
			return nil, fmt.Errorf("%s defines core rendering data", p.ID)
		}
		byID[p.ID], rawByID[p.ID] = p, data
	}
	core := byID[coreID]
	if core == nil || len(core.Dependencies) != 0 {
		return nil, fmt.Errorf("missing or invalid %s", coreID)
	}
	c.refs, c.background = core.Reference, core.BackgroundDesign
	var defaults map[string]any
	if err := json.Unmarshal(core.Defaults, &defaults); err != nil {
		return nil, err
	}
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
		c.dependencies[p.ID] = p.Dependencies
		return nil
	}
	sortedIDs := keys(byID)
	sortedRaw := make([]json.RawMessage, 0, len(sortedIDs))
	for _, id := range sortedIDs {
		p := byID[id]
		if err := visit(p); err != nil {
			return nil, err
		}
		if err := c.merge(p); err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		c.packages = append(c.packages, p.Package)
		sortedRaw = append(sortedRaw, rawByID[id])
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	c.index()
	if _, err := c.generate(c.defaults, "defaults"); err != nil {
		return nil, fmt.Errorf("core defaults: %w", err)
	}
	c.RawJSON, err = json.Marshal(sortedRaw)
	if err != nil {
		return nil, err
	}
	c.JSON, err = json.Marshal(c.renderData())
	if err != nil {
		return nil, err
	}
	c.Revision = fmt.Sprintf("%x", sha256.Sum256(c.RawJSON))
	return c, nil
}

func validLabel(s string) bool {
	return s != "" && len([]rune(s)) <= 160
}

func qualify(pkg, id string) string {
	if id == "" || strings.Contains(id, ":") {
		return id
	}
	return pkg + ":" + id
}

func (c *Catalog) claim(pkg, kind, id string, internal bool) (string, error) {
	valid := validID(id)
	if kind == "template" {
		valid = len(id) <= 95 && templateID.MatchString(id)
	}
	if internal && valid {
		id = qualify(pkg, id)
	}
	key := kind + "/" + id
	if !valid || c.owners[key] != "" {
		return "", fmt.Errorf("invalid or duplicate %s", key)
	}
	c.owners[key] = pkg
	return id, nil
}

func mergeMap[V any](c *Catalog, pkg, kind string, from, to map[string]V) error {
	for id, v := range from {
		full, err := c.claim(pkg, kind, id, true)
		if err != nil {
			return err
		}
		to[full] = v
	}
	return nil
}

func mergeTags(c *Catalog, pkg, kind string, list []tag, to map[string]tag) error {
	for _, v := range list {
		if _, err := c.claim(pkg, kind, v.ID, false); err != nil {
			return err
		}
		if !validLabel(v.Label) {
			return fmt.Errorf("missing or invalid label for %s/%s", kind, v.ID)
		}
		to[v.ID] = v
	}
	return nil
}

func (c *Catalog) merge(p *pack) error {
	d, g := p.Data, p.Geometry
	if err := mergeTags(c, p.ID, "era", d.Eras, c.eras); err != nil {
		return err
	}
	if err := mergeTags(c, p.ID, "profession", d.Professions, c.professions); err != nil {
		return err
	}
	for _, s := range d.Species {
		if _, err := c.claim(p.ID, "species", s.ID, false); err != nil {
			return err
		}
		s.Anatomy, s.Rig = qualify(p.ID, s.Anatomy), qualify(p.ID, s.Rig)
		for i, id := range s.BackgroundPool {
			s.BackgroundPool[i] = qualify(p.ID, id)
		}
		for i, id := range s.HairPool {
			s.HairPool[i] = qualify(p.ID, id)
		}
		c.species[s.ID] = s
	}
	for _, g := range d.Genders {
		if _, err := c.claim(p.ID, "gender", g.ID, false); err != nil {
			return err
		}
		c.genders[g.ID] = g
	}
	for kind, list := range map[string][]colorAsset{"background": d.Backgrounds, "hair": d.HairColors} {
		for _, v := range list {
			id, err := c.claim(p.ID, kind, v.ID, true)
			if err != nil {
				return err
			}
			v.ID = id
			if kind == "background" {
				c.backgrounds[id] = v
			} else {
				c.hairColors[id] = v
			}
		}
	}
	for id, a := range g.Anatomies {
		a.Shoulders, a.Appendages = qualify(p.ID, a.Shoulders), qualify(p.ID, a.Appendages)
		qualifyMap(p.ID, a.Face)
		for _, hair := range []map[string]map[string]string{a.BackHair, a.FrontHair} {
			for _, m := range hair {
				qualifyMap(p.ID, m)
			}
		}
		g.Anatomies[id] = a
	}
	qualifyMap(p.ID, g.Clothes)
	for _, err := range []error{
		mergeMap(c, p.ID, "palette", d.Palettes, c.palettes),
		mergeMap(c, p.ID, "rig", d.RigProfiles, c.rigs),
		mergeMap(c, p.ID, "fit", d.HeadwearFittings, c.fittings),
		mergeMap(c, p.ID, "template", g.Templates, c.geometry.Templates),
		mergeMap(c, p.ID, "anatomy", g.Anatomies, c.geometry.Anatomies),
		mergeMap(c, p.ID, "clothes", g.Clothes, c.geometry.Clothes),
	} {
		if err != nil {
			return err
		}
	}
	for _, o := range d.Outfits {
		id, err := c.claim(p.ID, "outfit", o.ID, true)
		if err != nil {
			return err
		}
		o.ID = id
		o.Clothes, o.Palette = qualify(p.ID, o.Clothes), qualify(p.ID, o.Palette)
		for name, slot := range o.Slots {
			slot.Default = qualify(p.ID, slot.Default)
			for i, item := range slot.Items {
				slot.Items[i] = qualify(p.ID, item)
			}
			o.Slots[name] = slot
		}
		c.outfits[id] = &o
	}
	for _, a := range d.Accessories {
		id, err := c.claim(p.ID, "accessory", a.ID, true)
		if err != nil {
			return err
		}
		a.ID = id
		a.Geometry, a.Fitting, a.Palette = qualify(p.ID, a.Geometry), qualify(p.ID, a.Fitting), qualify(p.ID, a.Palette)
		qualifyMap(p.ID, a.EyeGeometry)
		for _, list := range [][]string{a.Conflicts, a.Anatomies, a.Rigs} {
			for i, ref := range list {
				list[i] = qualify(p.ID, ref)
			}
		}
		c.accessories[id] = &a
	}
	return nil
}

func qualifyMap(pkg string, m map[string]string) {
	for k, v := range m {
		m[k] = qualify(pkg, v)
	}
}

// Cross-package references to internal assets require a direct dependency.
// Global semantic identifiers are shared by all installed packs.
func (c *Catalog) ref(pkg, kind, id string) bool {
	owner := c.owners[kind+"/"+id]
	return owner == pkg || owner != "" && slices.ContainsFunc(c.dependencies[pkg], func(p Package) bool {
		return p.ID == owner
	})
}
