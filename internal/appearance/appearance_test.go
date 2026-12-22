package appearance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const testDependency = `{"id":"atlas.core","version":"3.0.0"}`

func testPack(id, dependencies, data, geometry string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"format":"atlas-appearance-pack","schemaVersion":3,
		"id":%q,"version":"1.0.0","label":%q,"dependencies":[%s],"data":%s,"geometry":%s}`,
		id, id, dependencies, data, geometry))
}

func testCatalog(t *testing.T, extra ...json.RawMessage) *Catalog {
	t.Helper()
	raw := []json.RawMessage{defaultCore}
	catalog, err := build(append(raw, extra...))
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func materialize(t *testing.T, c *Catalog, seed string, f map[string]any) *Record {
	t.Helper()
	record, err := c.Generate(f, seed)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(record); err != nil {
		t.Fatal(err)
	}
	return record
}

func TestOutfitRollPrecedesEraAndProfession(t *testing.T) {
	pack := testPack("test.town", testDependency, `{"outfits":[
		{"id":"coat","label":"Coat","clothes":"coat","weight":6,"tags":{"era":["medieval"],"profession":["citizen"]}},
		{"id":"robe","label":"Robe","clothes":"robe","weight":2,"tags":{"era":["medieval"],"profession":["wizard"]}},
		{"id":"suit","label":"Suit","clothes":"suit","weight":2,"tags":{"era":["modern"],"profession":["guard","citizen"]}}
	]}`, `{"clothes":{"coat":"coat","robe":"robe","suit":"suit"},"templates":{
		"coat":[["rect",70,170,80,40,"#113355"]],
		"robe":[["rect",70,170,80,40,"#224466"]],
		"suit":[["rect",70,170,80,40,"#335577"]]
	}}`)
	c := testCatalog(t, pack)
	counts := map[string]int{}
	for i := range 1000 {
		r, err := c.GenerateNPC(fmt.Sprint(i))
		if err != nil {
			t.Fatal(err)
		}
		if o := c.outfits[r.Outfit]; o == nil || !o.fitsRecord(r) {
			t.Fatalf("outfit %q does not match %v", r.Outfit, r.Tags)
		}
		counts[r.Outfit]++
	}
	// A tag-first roll gives the suit 50% and each medieval outfit 25%.
	for id, want := range map[string]int{"coat": 600, "robe": 200, "suit": 200} {
		if got := counts["test.town:"+id]; got < want-60 || got > want+60 {
			t.Fatalf("expected 6:2:2 outfit weights, got %v", counts)
		}
	}
	r := materialize(t, c, "pinned", map[string]any{"era": "modern", "profession": "citizen"})
	if r.Outfit != "test.town:suit" || r.Tag("profession") != "citizen" || r.Tag("era") != "modern" {
		t.Fatal("wardrobe restrictions ignored", r)
	}
}

func TestOutfitPacksAreIndependentAndDeduplicateByVisual(t *testing.T) {
	a := testPack("test.a", testDependency, `{
	  "eras":[{"id":"victorian","label":"Victorian"},{"id":"modern","label":"Modern"}],
	  "professions":[{"id":"noble","label":"Noble"},{"id":"guard","label":"Guard"}],
	  "outfits":[
	    {"id":"coat","label":"Travel coat","weight":2,"tags":{"era":["victorian","modern"],"profession":["noble","guard"]},"clothes":"travel"},
	    {"id":"formal","label":"Formal coat","weight":3,"tags":{"era":["victorian"],"profession":["noble"]},"clothes":"coat"}
	  ]
	}`, `{"clothes":{"coat":"coat","travel":"travel"},"templates":{"coat":[["rect",70,170,80,40,"#113355"]],"travel":[["rect",65,170,90,40,"#112233"]]}}`)
	b := testPack("test.b", testDependency+`,{"id":"test.a","version":"1.0.0"}`, `{
	  "outfits":[
	    {"id":"coat","label":"Different name","weight":1,"tags":{"era":["victorian"],"profession":["noble"]},"clothes":"empty"}
	  ]
	}`, `{"clothes":{"empty":"empty"},"templates":{"empty":[["rect",65,170,90,40,"#112233"]]}}`)
	base, both, reordered := testCatalog(t, a), testCatalog(t, a, b), testCatalog(t, b, a)
	if !bytes.Equal(both.JSON, reordered.JSON) || both.Revision != reordered.Revision {
		t.Fatal("package order changed the catalog")
	}
	query := map[string]any{"era": "victorian", "profession": "noble", "species": "human", "gender": "female"}
	visuals := map[string]bool{}
	for i := 0; i < 256; i++ {
		seed := fmt.Sprint(i)
		initial := materialize(t, base, seed, query)
		expanded := materialize(t, both, seed, query)
		visuals[initial.OutfitHash] = true
		if expanded.OutfitHash != initial.OutfitHash || !reflect.DeepEqual(expanded, materialize(t, reordered, seed, query)) {
			t.Fatalf("adding a lower-weight duplicate changed the visual at seed %s", seed)
		}
	}
	if len(visuals) != 2 || both.outfits["test.a:coat"].hash != both.outfits["test.b:coat"].hash {
		t.Fatal("test requires two distinct visuals and a duplicate with a different namespace")
	}
	query["outfit"] = "test.b:coat"
	copy := materialize(t, both, "explicit", query)
	if copy.Outfit != "test.b:coat" {
		t.Fatal("explicit outfit did not preserve its defining ID")
	}
	query["outfit"], query["era"], query["profession"] = "test.a:coat", "modern", "guard"
	if got := materialize(t, both, "other-tags", query); got.Tag("profession") != "guard" || got.Tag("era") != "modern" {
		t.Fatal(got)
	}
	query["outfit"] = []any{"test.a:coat", "test.b:coat"}
	if _, err := both.Generate(query, "incompatible"); err == nil {
		t.Fatal("an incompatible explicit alternative was ignored")
	}
	if err := both.Check(map[string]any{"era": []any{"modern", "unknown"}}); err == nil {
		t.Fatal("unknown era passed validation")
	}
	more := testPack("test.more", testDependency, `{"outfits":[
	  {"id":"coat","label":"A new coat","tags":{"era":["victorian"],"profession":["noble"]},"clothes":"coat"}
	]}`, `{"clothes":{"coat":"coat"},"templates":{"coat":[["rect",70,170,80,40,"#775533"]]}}`)
	extended := testCatalog(t, a, b, more)
	query["outfit"], query["era"], query["profession"] = "test.more:coat", "victorian", "noble"
	newVisual := materialize(t, extended, "new-outfit", query)
	if visuals[newVisual.OutfitHash] {
		t.Fatal("the additional package did not supply an independent visual")
	}
}

func slotPacks() (json.RawMessage, json.RawMessage) {
	authored := testPack("test.looks", testDependency, `{
      "eras":[{"id":"modern","label":"Modern"}],
      "professions":[{"id":"guard","label":"Guard"},{"id":"shooter","label":"Shooter"}],
	  "palettes":{"velvet":[{"id":"red","label":"Red","main":"#660022","shade":"#330011","trim":"#ffeecc"}]},
	  "headwearFittings":{"hat":{"seat":78,"top":44,"cut":null}},
	  "outfits":[
	    {"id":"fixed","label":"Fixed","clothes":"coat","palette":"velvet","slots":{"headwear":{"mode":"fixed","default":"bow"}}},
	    {"id":"open","label":"Open","clothes":"coat","palette":"velvet","slots":{
	      "headwear":{"mode":"open","default":"bow","replaceChance":1,"accept":["formal"],"exclude":["military"]},
	      "neckwear":{"mode":"open","chance":1,"accept":["jewelry"]},
	      "earwear":{"mode":"open","chance":1,"accept":["jewelry"]}
	    }},
	    {"id":"limited","label":"Limited","clothes":"coat","palette":"velvet","maxSlotChanges":1,"slots":{
	      "headwear":{"mode":"open","default":"bow","replaceChance":1,"accept":["formal"],"exclude":["military"]},
	      "neckwear":{"mode":"open","chance":1,"accept":["jewelry"]}
	    }},
	    {"id":"locked","label":"Locked","clothes":"coat","palette":"velvet","maxSlotChanges":0,"slots":{
	      "headwear":{"mode":"open","default":"bow","replaceChance":1,"accept":["formal"],"exclude":["military"]}
	    }},
	    {"id":"mask","label":"Mask","clothes":"coat","palette":"velvet","slots":{
	      "facewear":{"mode":"fixed","default":"mask"},
	      "eyewear":{"mode":"open","chance":1},
	      "neckwear":{"mode":"pool","chance":1,"items":["chain"]}
	    }},
	    {"id":"conflict","label":"Conflict","clothes":"coat","palette":"velvet","slots":{
	      "facewear":{"mode":"pool","chance":1,"items":["mask"]},
	      "eyewear":{"mode":"pool","chance":1,"items":["glasses"]}
	    }}
	  ],
	  "accessories":[
	    {"id":"bow","label":"Bow","slot":"headwear","geometry":"bow","fitting":"hat"},
	    {"id":"mask","label":"Mask","slot":"facewear","geometry":"mask","occupies":["eyewear"],"conflicts":["chain"]},
	    {"id":"chain","label":"Chain","slot":"neckwear","geometry":"chain"},
	    {"id":"glasses","label":"Glasses","slot":"eyewear","geometry":"glasses"}
	  ]
	}`, `{"clothes":{"coat":"coat"},"templates":{
      "coat":[["rect",70,170,80,40,"$cloth.main"]],
	  "bow":[["rect",96,51,28,12,"#0044aa"]],
	  "mask":[["rect",70,112,80,45,"#003300"]],
	  "chain":[["ellipse",110,190,20,6,"#ffcc11"]],
	  "glasses":[["line",[[80,105],[140,105]],"#442211"]]
	}}`)
	extension := testPack("test.jewelry", testDependency, `{
	  "headwearFittings":{"hat":{"seat":78,"top":44,"cut":null}},
	  "accessories":[
	    {"id":"tiara","label":"Tiara","slot":"headwear","styles":["formal"],"geometry":"tiara","fitting":"hat","tags":{"gender":["female"]}},
	    {"id":"helmet","label":"Helmet","slot":"headwear","styles":["formal","military"],"geometry":"helmet","fitting":"hat","weight":1000},
	    {"id":"choker","label":"Choker","slot":"neckwear","styles":["jewelry"],"geometry":"choker","tags":{"era":["modern"],"profession":["guard","shooter"]}},
	    {"id":"earring","label":"Earring","slot":"earwear","styles":["jewelry"],"geometry":"earring"}
	  ]
	}`, `{"templates":{
	  "tiara":[["rect",86,45,48,13,"#eecc11"]],
	  "helmet":[["ellipse",110,60,55,26,"#88cc11"]],
	  "choker":[["rect",96,174,28,4,"#995533"]],
	  "earring":[["ellipse",0,3,2,3,"#aa7733"]]
	}}`)
	return authored, extension
}

func TestSlotModesCompatibilityAndConflicts(t *testing.T) {
	a, b := slotPacks()
	base, catalog := testCatalog(t, a), testCatalog(t, a, b)
	makeRecord := func(c *Catalog, outfit, species, gender, seed string) *Record {
		return materialize(t, c, seed, map[string]any{
			"outfit": "test.looks:" + outfit, "species": species, "gender": gender, "era": "modern", "profession": "guard",
		})
	}
	old := makeRecord(base, "open", "human", "female", "original")
	initial, _ := json.Marshal(old)
	newRecord := makeRecord(catalog, "open", "human", "female", "original")
	want := func(record *Record, slot, id string) {
		t.Helper()
		if got := record.Choices.Accessories[slot].ID; got != id {
			t.Fatalf("%s %s: got %q want %q", record.Outfit, slot, got, id)
		}
	}
	want(old, "headwear", "test.looks:bow")
	want(old, "neckwear", "")
	want(newRecord, "headwear", "test.jewelry:tiara")
	want(newRecord, "neckwear", "test.jewelry:choker")
	want(newRecord, "earwear", "test.jewelry:earring")
	if old.OutfitHash != newRecord.OutfitHash || old.Choices.Hair != newRecord.Choices.Hair ||
		old.Tag("variation") != newRecord.Tag("variation") || !reflect.DeepEqual(old.Choices.Traits, newRecord.Choices.Traits) {
		t.Fatal("adding a slot candidate changed an independent choice")
	}
	restored, _ := json.Marshal(old)
	if !bytes.Equal(initial, restored) || base.Validate(newRecord) != nil {
		t.Fatal("stored appearance changed or became unreadable with a missing package")
	}
	want(makeRecord(catalog, "open", "monster", "male", "incompatible"), "headwear", "test.looks:bow")
	want(makeRecord(catalog, "open", "monster", "male", "incompatible"), "earwear", "")
	for _, sp := range []string{"human", "hare", "elf"} {
		want(makeRecord(catalog, "open", sp, "female", "ears"), "earwear", "test.jewelry:earring")
	}
	for _, outfit := range []string{"fixed", "locked"} {
		record := makeRecord(catalog, outfit, "human", "female", "fixed")
		want(record, "headwear", "test.looks:bow")
		want(record, "neckwear", "")
	}
	mask := makeRecord(catalog, "mask", "human", "female", "mask")
	want(mask, "facewear", "test.looks:mask")
	want(mask, "eyewear", "")
	want(mask, "neckwear", "")
	var limitedSlots, contestedSlots = map[string]bool{}, map[string]bool{}
	for i := 0; i < 128; i++ {
		seed := fmt.Sprint(i)
		r := makeRecord(catalog, "limited", "human", "female", seed)
		switch {
		case r.Choices.Accessories["headwear"].ID == "test.jewelry:tiara" && r.Choices.Accessories["neckwear"].ID == "":
			limitedSlots["headwear"] = true
		case r.Choices.Accessories["headwear"].ID == "test.looks:bow" && r.Choices.Accessories["neckwear"].ID == "test.jewelry:choker":
			limitedSlots["neckwear"] = true
		default:
			t.Fatal("limit did not count both filling and replacing a slot")
		}
		r = makeRecord(catalog, "conflict", "human", "female", seed)
		if len(r.Choices.Accessories) != 1 {
			t.Fatal("random mask and glasses occupy the same slots")
		}
		for slot := range r.Choices.Accessories {
			contestedSlots[slot] = true
		}
	}
	if len(limitedSlots) != 2 || len(contestedSlots) != 2 {
		t.Fatal("one slot always won the seeded ranking")
	}
}

func TestWardrobeTagInferenceAndImportBoundaries(t *testing.T) {
	clothes := testPack("test.a", testDependency,
		`{"outfits":[{"id":"coat","label":"Coat","clothes":"coat","tags":{"era":["modern"],"profession":["custom"]}}]}`,
		`{"clothes":{"coat":"coat"},"templates":{"coat":[["rect",70,170,80,40,"#113355"]]}}`)
	labels := testPack("test.b", testDependency, `{"eras":[{"id":"modern","label":"Modern age"}]}`, `{}`)
	c := testCatalog(t, clothes, labels)
	if c.eras["modern"].Label != "Modern age" || c.professions["custom"].Label != "custom" {
		t.Fatal("declared labels must win over inferred tags")
	}
	v2 := strings.Replace(string(clothes), `"schemaVersion":3`, `"schemaVersion":2`, 1)
	for _, invalid := range []string{
		strings.Replace(v2, "test.a", coreID, 1),
		strings.Replace(v2, `"outfits":`, `"species":[],"outfits":`, 1),
		strings.Replace(v2, `"templates":`, `"anatomies":{},"templates":`, 1),
		strings.Replace(v2, `"label":"Coat"`, `"label":"Coat","label":"Duplicate"`, 1),
	} {
		if _, err := ImportWardrobe([]byte(invalid)); err == nil {
			t.Fatal("invalid wardrobe accepted", invalid)
		}
	}
}

func TestPackValidation(t *testing.T) {
	base := testCatalog(t)
	a, b := slotPacks()
	cycleA := testPack("test.cycle.a", `{"id":"test.cycle.b","version":"1.0.0"}`, `{}`, `{}`)
	cycleB := testPack("test.cycle.b", `{"id":"test.cycle.a","version":"1.0.0"}`, `{}`, `{}`)
	replace := func(p json.RawMessage, from, to string) json.RawMessage {
		s := string(p)
		if !strings.Contains(s, from) {
			t.Fatalf("invalid fixture replacement %q", from)
		}
		return json.RawMessage(strings.Replace(s, from, to, 1))
	}
	tests := []struct {
		name  string
		packs []json.RawMessage
	}{
		{"missing dependency", []json.RawMessage{cycleA}},
		{"cyclic dependency", []json.RawMessage{cycleA, cycleB}},
		{"incompatible version", []json.RawMessage{replace(a, `"version":"3.0.0"`, `"version":"9.0.0"`)}},
		{"undeclared cross-pack reference", []json.RawMessage{replace(json.RawMessage(clothesV3), testDependency, "")}},
		{"unsupported pack schema", []json.RawMessage{replace(a, `"schemaVersion":3`, `"schemaVersion":2`)}},
		{"duplicate local ID", []json.RawMessage{replace(a, `"id":"open"`, `"id":"fixed"`)}},
		{"duplicate JSON key", []json.RawMessage{replace(a, `"id":"fixed"`, `"id":"fixed","id":"duplicate"`)}},
		{"unknown geometry", []json.RawMessage{replace(b, `"geometry":"tiara"`, `"geometry":"missing"`)}},
		{"explicit probability", []json.RawMessage{replace(a, `,"replaceChance":1`, "")}},
		{"invalid probability", []json.RawMessage{replace(a, `"replaceChance":1`, `"replaceChance":1.1`)}},
		{"conflicting fixed accessories", []json.RawMessage{replace(a, `"eyewear":{"mode":"open","chance":1}`, `"eyewear":{"mode":"fixed","default":"glasses"}`)}},
		{"unavailable campaign conditions", []json.RawMessage{replace(a, `"label":"Fixed"`, `"label":"Fixed","conditions":{"requiresThemes":["christmas"]}`)}},
		{"unknown mandatory condition", []json.RawMessage{replace(a, `"label":"Fixed"`, `"label":"Fixed","conditions":{"requiresWeather":["snow"]}`)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := base.Studio(test.packs, nil); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestOptionalPacksRenderFromServerRecords(t *testing.T) {
	a, b := slotPacks()
	c := testCatalog(t, a, b)
	var records []*Record
	for _, id := range keys(c.outfits) {
		o := c.outfits[id]
		// Try each supported anatomy and pin the outfit. The browser test
		// exercises the resulting canvas command stream without a browser.
		for _, species := range o.species {
			f := map[string]any{"outfit": id, "species": species}
			records = append(records, materialize(t, c, id+":"+species, f))
		}
	}
	studio := c
	example := materialize(t, studio, "render-test", map[string]any{
		"outfit": "test.looks:open", "species": "hare", "gender": "female", "era": "modern", "profession": "guard",
	})
	without, err := studio.Studio(nil, []string{"test.jewelry"})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(map[string]any{
		"compiled": json.RawMessage(c.JSON), "records": records, "extension": json.RawMessage(studio.JSON),
		"example": example, "withoutExtension": json.RawMessage(without.JSON),
	})
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the canvas renderer check")
	}
	cmd := exec.Command(node, "../../web/characters/appearance.test.mjs", "--server-catalog")
	cmd.Stdin = bytes.NewReader(wire)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestMoreThan32OutfitsCanShareScope(t *testing.T) {
	var outfits []string
	for i := 0; i < 40; i++ {
		outfits = append(outfits, fmt.Sprintf(`{"id":"coat_%d","label":"Coat %d","clothes":"coat",
			"tags":{"era":["modern"],"profession":["guard"]}}`, i, i))
	}
	c := testCatalog(t, testPack("test.bulk", testDependency, `{"eras":[{"id":"modern","label":"Modern"}],"professions":[{"id":"guard","label":"Guard"}],"outfits":[`+strings.Join(outfits, ",")+`]}`, `{"clothes":{"coat":"coat"},"templates":{"coat":[["rect",70,170,80,40,"#113355"]]}}`))
	if got := c.outfitIndex["profession"]["guard"]; len(got) < 40 || !slices.Contains(got, c.outfits["test.bulk:coat_39"]) {
		t.Fatal("catalog failed to index additional outfits")
	}
}
