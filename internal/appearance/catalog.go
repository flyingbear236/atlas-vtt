// Package appearance materializes character portraits from declarative packs.
package appearance

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

//go:embed atlas-appearance-core-v3.json
var defaultCore []byte

const coreID = "atlas.core"
const PackSchemaVersion = 3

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
	Ages, Eras, Professions []tag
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
type profile struct {
	Anatomy  string   `json:"anatomy"`
	Rig      string   `json:"rig"`
	HairPool []string `json:"hairPool,omitempty"`
}

type species struct {
	Profiles map[string]profile `json:"profiles,omitempty"`
	tag
	Variations     []palette `json:"variations"`
	BackgroundPool []string  `json:"backgroundPool"`
}
type gender struct {
	tag
	ResolveTo []string `json:"resolveTo,omitempty"`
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

const maxTraitGroups = 32

type traitGroup struct {
	ID     string      `json:"id"`
	Chance *float64    `json:"chance"`
	Order  int         `json:"order"`
	Tags   constraints `json:"tags,omitempty"`
	Items  []traitItem `json:"items"`
}

type traitItem struct {
	ID      string            `json:"id"`
	Weight  float64           `json:"weight"`
	Layers  map[string]string `json:"layers"`
	Covered map[string]string `json:"covered"`
}

type anatomy struct {
	FaceBase    map[string]string `json:"faceBase,omitempty"`
	TraitGroups []traitGroup      `json:"traitGroups,omitempty"`
	Shoulders   string            `json:"shoulders"`
	Appendages  string            `json:"appendages"`
	Face        map[string]string `json:"face"`
	Variables   map[string]any    `json:"variables,omitempty"`
	varOrder    []string
	needsHair   bool
	skinFields  []string
}

type Catalog struct {
	Revision string
	JSON     []byte
	RawJSON  []byte

	optionalWardrobe bool

	defaults       constraints
	packages       []Package
	packageLabels  map[string]string
	dependencies   map[string][]Package
	owners         map[string]string
	species        map[string]species
	genders        map[string]gender
	ages           map[string]tag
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
	bodyParts      map[string]string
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

// Load selects one biological Core and the server's explicitly installed
// extensions. A server-supplied v3 Core replaces the embedded default.
func Load(dir string) (*Catalog, error) {
	raw := []json.RawMessage{defaultCore}
	sources := map[string]string{}
	var coreFile string
	if dir != "" {
		files, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		remaining := int64(MaxLocalPackBytes)
		for _, file := range files {
			if file.IsDir() || !strings.EqualFold(filepath.Ext(file.Name()), ".json") {
				continue
			}
			f, err := os.Open(filepath.Join(dir, file.Name()))
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(f, min(remaining, MaxPackBytes)+1))
			f.Close()
			if err != nil {
				return nil, err
			}
			remaining -= int64(len(data))
			if remaining < 0 || len(data) > MaxPackBytes {
				return nil, fmt.Errorf("appearance pack size limit: %s", file.Name())
			}
			var header struct {
				ID            string
				SchemaVersion int
			}
			if err := json.Unmarshal(data, &header); err != nil {
				return nil, fmt.Errorf("%s: %w", file.Name(), err)
			}
			if header.ID == coreID {
				if header.SchemaVersion != PackSchemaVersion {
					return nil, fmt.Errorf("%s: server Core must use schema v%d", file.Name(), PackSchemaVersion)
				}
				if coreFile != "" {
					return nil, fmt.Errorf("multiple server Core files: %s and %s", coreFile, file.Name())
				}
				coreFile, raw[0] = file.Name(), data
				continue
			}
			if len(raw) >= MaxPacks {
				return nil, fmt.Errorf("more than %d appearance packs", MaxPacks)
			}
			source := string(data)
			sources[SourceDigest(source)] = source
			if header.SchemaVersion == 2 {
				data, err = ImportWardrobe(data)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", file.Name(), err)
				}
			}
			raw = append(raw, data)
		}
	}
	c, err := build(raw)
	if err != nil {
		return nil, err
	}
	core := string(raw[0])
	sources[SourceDigest(core)] = core
	c.sourceFiles = sources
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

// ImportWardrobe upgrades only the envelope of a v2 clothing pack. Geometry,
// slot rules and references still pass through the full v3 catalog validator.
func ImportWardrobe(data json.RawMessage) (json.RawMessage, error) {
	if len(data) > MaxPackBytes {
		return nil, fmt.Errorf("appearance pack size limit")
	}
	refs := map[string]bool{}
	if err := checkDocument(data, refs); err != nil {
		return nil, err
	}
	var p struct {
		Package
		Format        string                     `json:"format"`
		SchemaVersion int                        `json:"schemaVersion"`
		Label         string                     `json:"label"`
		Description   string                     `json:"description,omitempty"`
		Dependencies  []Package                  `json:"dependencies"`
		Data          map[string]json.RawMessage `json:"data"`
		Geometry      map[string]json.RawMessage `json:"geometry"`
	}
	if err := decodeStrict(data, &p); err != nil {
		return nil, err
	}
	if p.Format != "atlas-appearance-pack" || p.ID == coreID || p.SchemaVersion != 2 || len(p.Dependencies) > MaxPacks {
		return nil, fmt.Errorf("ожидается пакет одежды v2 для импорта в Core v3")
	}
	for k := range p.Data {
		switch k {
		case "eras", "professions", "outfits", "accessories", "palettes", "headwearFittings":
		default:
			return nil, fmt.Errorf("%s: пакет одежды v2 не может содержать data.%s", p.ID, k)
		}
	}
	for k := range p.Geometry {
		if k != "templates" && k != "clothes" {
			return nil, fmt.Errorf("%s: пакет одежды v2 не может содержать geometry.%s", p.ID, k)
		}
	}
	hasItems := func(key string) bool {
		var items []struct{}
		return json.Unmarshal(p.Data[key], &items) == nil && len(items) != 0
	}
	if !hasItems("outfits") && !hasItems("accessories") {
		return nil, fmt.Errorf("%s: в пакете v2 нет одежды или аксессуаров", p.ID)
	}
	// Some v2 dependencies only supplied shared tag names. Keep dependencies
	// on actual assets, which are always qualified as "package:asset".
	p.Dependencies = slices.DeleteFunc(p.Dependencies, func(dep Package) bool {
		return dep.ID != coreID && !refs[dep.ID]
	})
	for i, dep := range p.Dependencies {
		if dep.ID == coreID && strings.HasPrefix(dep.Version, "2.") {
			p.Dependencies[i].Version = "3.0.0"
		}
	}
	p.SchemaVersion = PackSchemaVersion
	return json.Marshal(p)
}

// Extend combines project packs with the common catalog. Multiple paths can
// reference the same pack, but different definitions cannot share a pack ID.
func (c *Catalog) Extend(files map[string]string) (*Catalog, error) {
	return c.Configure(files, nil, nil)
}

// Studio returns the same compiled catalog used by generation.
func (c *Catalog) Studio(extra []json.RawMessage, disabled []string) (*Catalog, error) {
	return c.Configure(nil, extra, disabled)
}

// Configure resolves the project and lobby selections together, including
// dependencies between them. The shared server catalog stays immutable.
func (c *Catalog) Configure(files map[string]string, extra []json.RawMessage, disabled []string) (*Catalog, error) {
	if len(files)+len(extra)+len(disabled) == 0 {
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
	total, changed := 0, false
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
		changed = true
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
		if metadata.ID == coreID && !bytes.Equal(byID[coreID], entry) {
			return nil, fmt.Errorf("the campaign cannot replace %s", coreID)
		}
		byID[metadata.ID] = entry
		changed = true
	}
	for _, id := range disabled {
		if _, ok := byID[id]; ok {
			changed = true
		}
		delete(byID, id)
	}
	if !changed {
		return c, nil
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
		species: map[string]species{}, ages: map[string]tag{}, genders: map[string]gender{}, eras: map[string]tag{}, professions: map[string]tag{},
		backgrounds: map[string]colorAsset{}, hairColors: map[string]colorAsset{},
		rigs: map[string]rig{}, fittings: map[string]fitting{}, palettes: map[string][]palette{},
		geometry: packGeometry{map[string][][]any{}, map[string]anatomy{}, map[string]string{}},
		outfits:  map[string]*outfit{}, accessories: map[string]*accessory{},
	}
	byID := map[string]*pack{}
	rawByID := map[string]json.RawMessage{}
	for i, data := range raw {
		if len(data) > 4<<20 {
			return nil, fmt.Errorf("appearance pack %d exceeds 4 MiB", i)
		}
		p := new(pack)
		if err := checkDocument(data, nil); err != nil {
			return nil, fmt.Errorf("appearance pack %d: %w", i, err)
		}
		if err := decodeStrict(data, p); err != nil {
			return nil, fmt.Errorf("appearance pack %d (%s): %w", i, p.ID, err)
		}
		if p.Format != "atlas-appearance-pack" || p.SchemaVersion != PackSchemaVersion || !validID(p.ID) || !version.MatchString(p.Version) || !validLabel(p.Label) || byID[p.ID] != nil {
			return nil, fmt.Errorf("invalid or duplicate appearance pack %q", p.ID)
		}
		if p.ID != coreID && (p.Reference != nil || p.BackgroundDesign != nil || p.Defaults != nil) {
			return nil, fmt.Errorf("%s defines core rendering data", p.ID)
		}
		byID[p.ID], rawByID[p.ID] = p, data
	}
	core := byID[coreID]
	if core == nil || !strings.HasPrefix(core.Version, "3.") || len(core.Dependencies) != 0 {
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
	sortedIDs := keys(byID)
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
	c.packageLabels = make(map[string]string, len(sortedIDs))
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
		c.packageLabels[p.ID] = p.Label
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
	// Wardrobes may independently declare a shared era or profession.
	// Sorted package order makes the label choice deterministic.
	for kind, list := range map[string][]tag{"era": d.Eras, "profession": d.Professions} {
		seen := map[string]bool{}
		for _, v := range list {
			key := kind + "/" + v.ID
			if seen[v.ID] || !validID(v.ID) || !validLabel(v.Label) {
				return fmt.Errorf("invalid %s/%s", kind, v.ID)
			}
			seen[v.ID] = true
			if c.owners[key] != "" {
				continue
			}
			c.owners[key] = p.ID
			if kind == "era" {
				c.eras[v.ID] = v
			} else {
				c.professions[v.ID] = v
			}
		}
	}
	if err := mergeTags(c, p.ID, "age", d.Ages, c.ages); err != nil {
		return err
	}
	for _, s := range d.Species {
		if _, err := c.claim(p.ID, "species", s.ID, false); err != nil {
			return err
		}
		for i, id := range s.BackgroundPool {
			s.BackgroundPool[i] = qualify(p.ID, id)
		}
		if len(s.Profiles) == 0 {
			return fmt.Errorf("expected age profiles for %s", s.ID)
		}
		for age, prof := range s.Profiles {
			prof.Anatomy, prof.Rig = qualify(p.ID, prof.Anatomy), qualify(p.ID, prof.Rig)
			for i, id := range prof.HairPool {
				prof.HairPool[i] = qualify(p.ID, id)
			}
			s.Profiles[age] = prof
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
		qualifyMap(p.ID, a.FaceBase)
		for _, group := range a.TraitGroups {
			for _, item := range group.Items {
				qualifyMap(p.ID, item.Layers)
				qualifyMap(p.ID, item.Covered)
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
