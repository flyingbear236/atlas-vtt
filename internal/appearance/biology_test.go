package appearance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func biology(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const clothesV3 = `{"format":"atlas-appearance-pack","schemaVersion":3,"id":"test.gear","label":"Gear","version":"1.0.0",
"dependencies":[{"id":"atlas.core","version":"3.0.0"}],
"data":{"headwearFittings":{"hat":{"seat":78,"top":42,"cut":73}},
"accessories":[{"id":"hat","label":"Hat","slot":"headwear","geometry":"hat","fitting":"hat","rigs":["atlas.core:human_adult","atlas.core:wolf_adult"]},
{"id":"mask","label":"Mask","slot":"facewear","geometry":"mask"}],
"outfits":[{"id":"coat","label":"Coat","clothes":"coat","slots":{"headwear":{"mode":"fixed","default":"hat"},"facewear":{"mode":"fixed","default":"mask"}}}]},
"geometry":{"clothes":{"coat":"coat"},"templates":{"coat":[["rect",40,180,120,40,"#113355"]],"hat":[["rect",60,42,100,31,"#654321"]],"mask":[["rect",65,110,90,35,"#123456"]]}}}`

func TestBiologyRecords(t *testing.T) {
	c := biology(t)
	if len(c.species) != 20 || len(c.packages) != 1 || len(c.eras)+len(c.professions)+len(c.outfits)+len(c.accessories)+len(c.geometry.Clothes)+len(c.palettes) != 0 {
		t.Fatal("unexpected stock resources")
	}
	def, err := c.Generate(nil, "default")
	if err != nil || def.Tag("age") != "adult" || def.Tag("species") != "human" {
		t.Fatal(def, err)
	}
	seen := map[string]bool{}
	for i := range 256 {
		r := materialize(t, c, fmt.Sprint(i), map[string]any{})
		if r.Tag("age") != "adult" {
			t.Fatal(r)
		}
		npc, err := c.GenerateNPC(fmt.Sprint(i))
		if err != nil || c.Validate(npc) != nil {
			t.Fatal(npc, err)
		}
		seen[npc.Tag("species")] = true
		seen[npc.Tag("age")] = true
	}
	if len(seen) != len(c.species)+len(c.ages) {
		t.Fatal(seen)
	}
	var records []*Record
	for _, sp := range keys(c.species) {
		for _, gender := range []string{"male", "female"} {
			for _, age := range []string{"child", "teen", "adult", "elder"} {
				params := map[string]any{"species": sp, "gender": gender, "age": age}
				r := materialize(t, c, "matrix", params)
				if r.SchemaVersion != 4 || r.Tag("age") != age || r.Tag("species") != sp || r.Tag("gender") != gender || r.Outfit != "" || r.OutfitHash != "" || len(r.Tags) != 4 || r.Choices.Traits == nil || !reflect.DeepEqual(r, materialize(t, c, "matrix", params)) {
					t.Fatal(r)
				}
				data, err := json.Marshal(r)
				if err != nil || bytes.Contains(data, []byte(`"outfit`)) || sp == "wolf" && bytes.Contains(data, []byte(`"hair"`)) {
					t.Fatal(string(data), err)
				}
				var restored Record
				if json.Unmarshal(data, &restored) != nil || c.Validate(&restored) != nil || !reflect.DeepEqual(*r, restored) {
					t.Fatal("record changed on reload")
				}
				records = append(records, &restored)
			}
		}
	}
	renderBiology(t, c, records)
	gear, err := c.Extend(map[string]string{"gear.json": clothesV3})
	if err != nil {
		t.Fatal(err)
	}
	var examples []*Record
	for _, species := range []string{"human", "wolf"} {
		for i := range 128 {
			seed := fmt.Sprint(i)
			r := materialize(t, gear, seed, map[string]any{"species": species, "gender": "male"})
			if r.Outfit != "test.gear:coat" || len(r.Choices.Accessories) != 2 {
				t.Fatal(r)
			}
			plain, err := gear.Change(r, "outfit", "none")
			if err != nil || plain.Outfit != "" || plain.BodyHash != r.BodyHash || !reflect.DeepEqual(plain.Choices.Traits, r.Choices.Traits) || gear.Validate(plain) != nil {
				t.Fatal(plain, err)
			}
			if species == "human" && r.Choices.Traits["facial_hair"] != "" && r.Choices.Traits["hair"] != "" || species == "wolf" && r.Choices.Traits["ear_tips"] != "" {
				examples = append(examples, plain, r)
				break
			}
		}
	}
	if len(examples) != 4 {
		t.Fatal("missing hair or tips")
	}
	renderBiology(t, gear, examples)
	child, err := gear.Change(examples[1], "age", "child")
	if err != nil || child.Outfit != "" || child.Tag("age") != "child" || child.Choices.Traits["facial_hair"] != "" || child.Choices.Traits["hair"] != examples[1].Choices.Traits["hair"] {
		t.Fatal(child, err)
	}
	elder, err := gear.Change(examples[1], "age", "elder")
	if err != nil || elder.Choices.Hair == examples[1].Choices.Hair || elder.Choices.Traits["hair"] != examples[1].Choices.Traits["hair"] {
		t.Fatal(elder, err)
	}
	if _, err := gear.Change(child, "outfit", "test.gear:coat"); err == nil {
		t.Fatal("incompatible outfit allowed")
	}
	none := materialize(t, gear, "none", map[string]any{"species": "human", "outfit": "none", "hair": "none"})
	if none.Outfit != "" || none.Choices.Traits["hair"] != "" {
		t.Fatal(none)
	}
	for _, bad := range []Record{
		{Format: recordFormat}, func() Record { r := *none; r.OutfitHash = examples[1].OutfitHash; return r }(),
		func() Record { r := *examples[1]; r.OutfitHash = ""; return r }(),
	} {
		if c.Validate(&bad) == nil {
			t.Fatal("invalid record accepted")
		}
	}
}

func TestWardrobeRefresh(t *testing.T) {
	base := biology(t)
	gear, err := base.Extend(map[string]string{"gear.json": clothesV3})
	if err != nil {
		t.Fatal(err)
	}
	bare := materialize(t, base, "same", map[string]any{"species": "human"})
	disabled, err := base.Change(bare, "outfit", "none")
	if err != nil || !disabled.NoOutfit || gear.Refresh(disabled) != disabled {
		t.Fatal("explicit prohibition lost", err)
	}
	dressed := gear.Refresh(bare)
	if dressed.Outfit != "test.gear:coat" || dressed.BodyHash != bare.BodyHash || gear.Refresh(dressed) != dressed || bare.Outfit != "" {
		t.Fatal("wardrobe addition changed the body or failed to dress it")
	}
	removed := base.Refresh(dressed)
	if removed.Outfit != "" || removed.NoOutfit || len(removed.Choices.Accessories) != 0 || removed.BodyHash != bare.BodyHash || base.Validate(removed) != nil {
		t.Fatal(removed)
	}
	if !reflect.DeepEqual(gear.Refresh(removed), dressed) {
		t.Fatal("reinstalling the wardrobe changed the original appearance")
	}
	child, err := gear.Change(dressed, "age", "child")
	if err != nil || child.Outfit != "" || child.NoOutfit || gear.Refresh(child) != child {
		t.Fatal(child, err)
	}
	adult, err := gear.Change(child, "age", "adult")
	if err != nil || adult.Outfit != dressed.Outfit {
		t.Fatal(adult, err)
	}
}

func TestRestoreSchema2PortraitJSON(t *testing.T) {
	base := biology(t)
	const saved = `{
		"format":"atlas-appearance-record","schemaVersion":2,"seed":"saved",
		"tags":{"species":"human","gender":"any","variation":"auto","era":"old","profession":"guard","outfitVariant":"default"},
		"choices":{"gender":"female","variation":"light","background":"moss","palette":"blue","accessories":["hat"]},
		"packages":[{"id":"atlas.core","version":"1.0.0"}]
	}`
	var old Record
	if err := json.Unmarshal([]byte(saved), &old); err != nil {
		t.Fatal(err)
	}
	if old.SchemaVersion != 2 || base.Validate(&old) == nil || base.ValidateStored(&old) != nil {
		t.Fatal("expected a stored identity, not a current portrait")
	}
	next := base.Refresh(&old)
	if base.Validate(next) != nil || next.Seed != "saved" || next.Tag("species") != "human" ||
		next.Tag("gender") != "female" || next.Tag("variation") != "light" || next.Tag("age") != "adult" {
		t.Fatal(next)
	}
	data, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	var restored Record
	if err := json.Unmarshal(data, &restored); err != nil || !reflect.DeepEqual(next, &restored) {
		t.Fatal("regenerated portrait changed on reload", err)
	}
	for _, invalid := range []string{
		`{"format":"atlas-appearance-record","schemaVersion":4,"choices":{"background":"moss"}}`,
		`{"format":"atlas-appearance-record","schemaVersion":2,"tags":{"species":42},"choices":{"background":"moss"}}`,
	} {
		if json.Unmarshal([]byte(invalid), &restored) == nil {
			t.Fatal("accepted invalid portrait", invalid)
		}
	}
}

func TestRestoreObsoletePortraitFromIdentity(t *testing.T) {
	base := biology(t)
	saved := &Record{Format: recordFormat, SchemaVersion: recordVersion - 1, Seed: "saved", Tags: map[string]string{"gender": "female", "species": "human", "variation": "light"}}
	if base.Validate(saved) == nil || base.ValidateStored(saved) != nil {
		t.Fatal("obsolete record accepted as a current portrait or prevented restore")
	}
	next := base.Refresh(saved)
	if base.Validate(next) != nil || next.Seed != saved.Seed || next.Tag("species") != "human" || next.Tag("variation") != "light" || next.Tag("age") != "adult" || next.Outfit != "" {
		t.Fatal(next)
	}
	saved.Tags["species"] = "unavailable"
	if base.Refresh(saved) != saved {
		t.Fatal("substituted an unavailable species")
	}
}

func TestCoreV3Extensions(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string][]byte{"base.json": defaultCore, "gear.json": []byte(clothesV3)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	base, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	const speciesPack = `{"format":"atlas-appearance-pack","schemaVersion":3,"id":"test.species","version":"1.0.0","label":"Species",
	"dependencies":[{"id":"atlas.core","version":"3.0.0"}],"data":{"species":[{"id":"visitor","label":"Visitor",
	"variations":[{"id":"gray","label":"Gray","base":"#aaaaaa","shade":"#333333","light":"#eeeeee","iris":"#eeeeee"}],
	"backgroundPool":["atlas.core:moss"],"profiles":{"teen":{"anatomy":"atlas.core:wolf_teen","rig":"atlas.core:wolf_teen"}}}]}}`
	local, err := base.Extend(map[string]string{"extra.json": speciesPack, "copy.json": clothesV3})
	if err != nil {
		t.Fatal(err)
	}
	if len(local.packages) != 3 || len(base.species) != 20 || len(local.species) != 21 {
		t.Fatal(local.packages)
	}
	r := materialize(t, local, "visitor", map[string]any{"species": "visitor", "age": "teen"})
	if r.Outfit != "" || len(r.Packages) != 2 {
		t.Fatal(r)
	}
	if err := os.WriteFile(filepath.Join(dir, "duplicate.json"), defaultCore, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("two Core files accepted")
	}
}

func renderBiology(t *testing.T, c *Catalog, records []*Record) {
	t.Helper()
	wire, err := json.Marshal(map[string]any{"compiled": json.RawMessage(c.JSON), "records": records})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", "../../web/characters/appearance.test.mjs", "--biology")
	cmd.Stdin = bytes.NewReader(wire)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestBiologyTraits(t *testing.T) {
	c := biology(t)
	var raw []json.RawMessage
	if err := json.Unmarshal(c.RawJSON, &raw); err != nil {
		t.Fatal(err)
	}
	modify := func(change func(*anatomy)) (*Catalog, error) {
		var p pack
		if err := json.Unmarshal(raw[0], &p); err != nil {
			t.Fatal(err)
		}
		a := p.Geometry.Anatomies["human_adult"]
		change(&a)
		p.Geometry.Anatomies["human_adult"] = a
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return build([]json.RawMessage{data})
	}
	for _, change := range []func(*anatomy){
		func(a *anatomy) { a.TraitGroups = append(a.TraitGroups, a.TraitGroups[0]) },
		func(a *anatomy) { a.TraitGroups[0].Items[0].Weight = 0 },
		func(a *anatomy) { a.TraitGroups[0].Items[0].ID = a.TraitGroups[0].Items[1].ID },
		func(a *anatomy) { a.TraitGroups[0].Items = nil },
		func(a *anatomy) { *a.TraitGroups[0].Chance = 1.1 },
		func(a *anatomy) { a.TraitGroups[0].Items[0].Layers["bad"] = a.Face["male"] },
		func(a *anatomy) { a.TraitGroups[0].Items[0].Covered = map[string]string{"front": "missing"} },
	} {
		if _, err := modify(change); err == nil {
			t.Fatal("invalid trait accepted")
		}
	}
	empty, err := modify(func(a *anatomy) {
		for _, g := range a.TraitGroups {
			*g.Chance = 0
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	r := materialize(t, empty, "empty", map[string]any{"species": "human"})
	if len(r.Choices.Traits) != 0 {
		t.Fatal(r)
	}
	extra, err := modify(func(a *anatomy) {
		g := a.TraitGroups[0]
		g.ID = "new"
		one := 1.
		g.Chance = &one
		a.TraitGroups = append(a.TraitGroups, g)
	})
	if err != nil || extra.bodyHash(r) != r.BodyHash {
		t.Fatal("unselected changes invalidated appearance", err)
	}
	renderBiology(t, extra, []*Record{r})
}
