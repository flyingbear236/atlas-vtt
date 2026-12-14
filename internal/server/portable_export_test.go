package server

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/portable"
	"planar/internal/raster"
)

func portableExportFixture(t *testing.T) *Session {
	t.Helper()
	files := map[string]string{}
	for i := 0; i < 10; i++ {
		files[fmt.Sprintf("source-%02d.toml", i)] = fmt.Sprintf("schema_version = 1\n# note %d\n\n[stats.ability%d]\nname = 'Ability %d'\ntype = 'integer'  # Keep formatting\n", i, i, i)
	}
	files["goblins.toml"] = "schema_version = 1\n# Editable goblin\n[stats.hp]\nname = 'Hit Points'\ntype = 'integer'\nkind = 'resource'\n\n[presets.goblin]\nname = 'Goblin'\nkind = 'monster'\n[presets.goblin.stats]\nhp = 7  # Important comment\n"
	ruleset, err := CompileRulesetFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	return &Session{Ruleset: ruleset, CharacterInstances: map[string]CharacterInstance{
		"survivor":     {ID: "survivor", Name: "Survivor", Persistent: true, PresetID: "goblin", ResourceCurrent: map[string]defs.StatValue{"hp": defs.IntegerStatValue(4)}},
		"materialized": {ID: "materialized", Name: "Independent", Persistent: true, PresetID: "goblin", Materialized: &CharacterMechanicalState{Stats: map[string]defs.StatValue{}, ResourceInitial: map[string]defs.StatValue{"hp": defs.IntegerStatValue(7)}}, ResourceCurrent: map[string]defs.StatValue{"hp": defs.IntegerStatValue(4)}},
		"temporary":    {ID: "temporary", Name: "Temporary", PresetID: "goblin"},
	}, CharacterSources: map[string]CharacterTOMLSource{}}
}

func unpackPortable(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, file := range reader.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		buf := new(bytes.Buffer)
		_, err = buf.ReadFrom(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[file.Name] = buf.Bytes()
	}
	return out
}

func TestPortableExportRoundTripSourcesAndCharacters(t *testing.T) {
	ss := portableExportFixture(t)
	var zipBytes bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), t.TempDir(), false, &zipBytes); err != nil {
		t.Fatal(err)
	}
	entries := unpackPortable(t, zipBytes.Bytes())
	if len(entries) != 13 {
		t.Fatalf("unexpected archive entries: %d", len(entries))
	} // 11 originals + 2 characters
	for name, original := range ss.Ruleset.Files {
		if string(entries[name]) != original.Source {
			t.Fatalf("source %s changed", name)
		}
	}
	if len(entries["characters/"+strings.TrimPrefix(CharacterTOMLFileName("temporary"), "characters/")]) != 0 {
		t.Fatal("temporary character exported")
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"survivor", "materialized"} {
		instance, err := DecodeCharacterTOML(entries[CharacterTOMLFileName(id)], nil, registry)
		if err != nil {
			t.Fatal(err)
		}
		if instance.ResourceCurrent["hp"].Integer() != 4 {
			t.Fatalf("HP incorrect for %s", id)
		}
		if (instance.Materialized == nil) != (ss.CharacterInstances[id].Materialized == nil) {
			t.Fatalf("materialization changed for %s", id)
		}
	}
	if _, exists := entries["manifest.toml"]; exists {
		t.Fatal("export added legacy manifest")
	}
}

func TestPortableExportPreservesSourceEdits(t *testing.T) {
	ss := portableExportFixture(t)
	preset := ss.Ruleset.Registry.Presets["goblin"]
	preset.Stats["hp"] = defs.IntegerStatValue(9)
	ss.Ruleset.Registry.Presets["goblin"] = preset
	var buf bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), t.TempDir(), false, &buf); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, buf.Bytes())
	if !strings.Contains(string(files["goblins.toml"]), "hp = 9  # Important comment") {
		t.Fatalf("comment lost: %s", files["goblins.toml"])
	}
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("source-%02d.toml", i)
		if string(files[name]) != ss.Ruleset.Files[name].Source {
			t.Fatalf("unrelated %s changed", name)
		}
	}
}

func TestPortableExportMediaToggleAndConversion(t *testing.T) {
	ss := portableExportFixture(t)
	ss.Ruleset.Media = map[string]string{"media/a.png": "image1", "media/b.jpg": "image1"}
	ss.Assets = map[string]raster.Asset{"image1": {ID: "image1", Kind: raster.AssetKindAvatar}}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets", "image1"), 0700); err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&input, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "image1", "avatar.png"), input.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		var zipped bytes.Buffer
		if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), root, include, &zipped); err != nil {
			t.Fatal(err)
		}
		files := unpackPortable(t, zipped.Bytes())
		if _, ok := files["media/a.png"]; ok != include {
			t.Fatalf("media toggle failed: %v", include)
		}
		if include {
			if !bytes.Equal(files["media/a.png"], input.Bytes()) {
				t.Fatal("PNG bytes changed")
			}
			if !bytes.HasPrefix(files["media/b.jpg"], []byte{0xff, 0xd8, 0xff}) {
				t.Fatal("JPEG path contains non-JPEG bytes")
			}
		}
	}
	if err := os.Remove(filepath.Join(root, "assets", "image1", "avatar.png")); err != nil {
		t.Fatal(err)
	}
	var zipped bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), root, true, &zipped); err == nil {
		t.Fatal("missing media was silently ignored")
	}
}

func TestPortableExportIncludesCampaignMediaArchive(t *testing.T) {
	ss := portableExportFixture(t)
	ss.LibraryDirectories = []string{"ATLAS-MEDIA-LIBRARY.ZIP"}
	ss.MediaLibrary = CampaignMedia{
		Files: map[string]CampaignMediaEntry{
			"Карты/Арена.png": {AssetID: "scene-image"},
			"Реквизит/Арена":  {AssetID: "scene-image"},
		},
		Directories: []string{"Карты/Пустая"},
	}
	ss.Assets = map[string]raster.Asset{
		"scene-image": {ID: "scene-image", Kind: raster.AssetKindScene},
	}
	root := t.TempDir()
	dir := filepath.Join(root, "assets", "scene-image")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "original")
	if err := os.WriteFile(source, original.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	snapshot := snapshotPortableExport(ss)
	delete(ss.MediaLibrary.Files, "Реквизит/Арена")
	ss.MediaLibrary.Directories[0] = "Другая папка"
	var output bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshot, root, true, &output); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, output.Bytes())
	name := "atlas-media-library-2.zip"
	if _, ok := files["ATLAS-MEDIA-LIBRARY.ZIP/"]; !ok {
		t.Fatal("original outer directory is missing")
	}
	media := unpackPortable(t, files[name])
	if len(media) != 3 {
		t.Fatalf("unexpected media entries: %d", len(media))
	}
	for _, path := range []string{"Карты/Арена.png", "Реквизит/Арена"} {
		if !bytes.Equal(media[path], original.Bytes()) {
			t.Fatalf("original missing or changed at %q", path)
		}
	}
	if _, ok := media["Карты/Пустая/"]; !ok {
		t.Fatal("empty media directory is missing")
	}
	reader, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := readPortableImportArchive(reader)
	if err != nil || len(archive.Media) != 0 || len(archive.Ruleset) == 0 {
		t.Fatalf("unexpected outer import inventory: %v", err)
	}

	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := ExportPortablePackage(context.Background(), snapshot, root, true, &output); err == nil {
		t.Fatal("missing campaign media was silently ignored")
	}
	output.Reset()
	if err := ExportPortablePackage(context.Background(), snapshot, root, false, &output); err != nil {
		t.Fatal(err)
	}
	if _, ok := unpackPortable(t, output.Bytes())[name]; ok {
		t.Fatal("media catalog was exported with media disabled")
	}
}

func TestPortableExportGeneratedDefinitions(t *testing.T) {
	ss := &Session{Ruleset: RulesetSnapshot{Registry: emptyRulesetRegistry()}, CharacterInstances: map[string]CharacterInstance{}}
	definitions := emptyCampaignRegistry()
	definitions.Stats["luck"] = defs.StatDefinition{ID: "luck", Name: "Luck", Type: defs.StatTypeInteger}
	if err := addGeneratedDefinitions(&ss.Ruleset, definitions); err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances["unique"] = CharacterInstance{ID: "unique", Name: "New", Persistent: true, Materialized: &CharacterMechanicalState{Stats: map[string]defs.StatValue{"luck": defs.IntegerStatValue(3)}}}
	var zipped bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), t.TempDir(), false, &zipped); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, zipped.Bytes())
	if len(files[generatedDefinitionsFile]) == 0 || len(files[CharacterTOMLFileName("unique")]) == 0 {
		t.Fatal("UI-created content omitted")
	}
}

func TestPortableExportSnapshotStaysConsistent(t *testing.T) {
	ss := portableExportFixture(t)
	snapshot := snapshotPortableExport(ss)
	original := ss.CharacterInstances["survivor"]
	original.ResourceCurrent["hp"] = defs.IntegerStatValue(1)
	ss.CharacterInstances["survivor"] = original
	preset := ss.Ruleset.Registry.Presets["goblin"]
	preset.Stats["hp"] = defs.IntegerStatValue(100)
	ss.Ruleset.Registry.Presets["goblin"] = preset
	var zipped bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshot, t.TempDir(), false, &zipped); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, zipped.Bytes())
	if !strings.Contains(string(files[CharacterTOMLFileName("survivor")]), "hp = 4") {
		t.Fatalf("export observed later current HP: %s", files[CharacterTOMLFileName("survivor")])
	}
	if !strings.Contains(string(files["goblins.toml"]), "hp = 7") {
		t.Fatal("export observed later preset mutation")
	}
}

func TestPortableExportImportedCharacterKeepsComments(t *testing.T) {
	ss := portableExportFixture(t)
	instance := ss.CharacterInstances["survivor"]
	registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := EncodeCharacterTOML(instance, ss.Ruleset.Media, registry)
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Replace(string(canonical), "hp = 4", "hp = 5 # custom GM note", 1)
	ss.CharacterSources["survivor"] = CharacterTOMLSource{FileName: "characters/goblin.toml", Source: source}
	var zipped bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), t.TempDir(), false, &zipped); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, zipped.Bytes())
	if !strings.Contains(string(files["characters/goblin.toml"]), "hp = 4 # custom GM note") {
		t.Fatalf("character comment lost: %s", files["characters/goblin.toml"])
	}
}

func TestPortableExportAmbiguousSourceFailsWithoutReformatting(t *testing.T) {
	ss := portableExportFixture(t)
	original := ss.Ruleset.Files["goblins.toml"]
	// The TOML parser accepts multiline strings; the source-preserving writer
	// intentionally refuses an ambiguous rewrite rather than deleting comments.
	original.Source = strings.Replace(original.Source, "# Editable goblin", "# Editable goblin\n# ''' multiline syntax needs explicit resolution", 1)
	// Make an actual valid multiline-string assignment inside a preset.
	original.Source = strings.Replace(original.Source, "name = 'Goblin'", "name = '''Goblin'''", 1)
	original.Digest = rulesetFileDigest(original.Source)
	ss.Ruleset.Files["goblins.toml"] = original
	preset := ss.Ruleset.Registry.Presets["goblin"]
	preset.Stats["hp"] = defs.IntegerStatValue(8)
	ss.Ruleset.Registry.Presets["goblin"] = preset
	var zipped bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), t.TempDir(), false, &zipped); err == nil {
		t.Fatal("ambiguous source edit succeeded")
	}
	if ss.Ruleset.Files["goblins.toml"].Source != original.Source {
		t.Fatal("original source was modified")
	}
}

func TestPortableExportGeneratedMediaPathAndUnsafeID(t *testing.T) {
	ss := portableExportFixture(t)
	assetID := "image9"
	instance := ss.CharacterInstances["survivor"]
	instance.AvatarAssetID = &assetID
	ss.CharacterInstances["survivor"] = instance
	ss.Assets = map[string]raster.Asset{assetID: {ID: assetID, Kind: raster.AssetKindAvatar}}
	var archive bytes.Buffer
	if err := ExportPortablePackage(context.Background(), snapshotPortableExport(ss), t.TempDir(), false, &archive); err != nil {
		t.Fatal(err)
	}
	files := unpackPortable(t, archive.Bytes())
	if !bytes.Contains(files[CharacterTOMLFileName("survivor")], []byte("character-artwork-image9.png")) {
		t.Fatal("missing generated media mapping")
	}
	if _, exists := files["manifest.toml"]; exists {
		t.Fatal("legacy manifest exported")
	}
	if _, err := portable.MediaSourcePath(t.TempDir(), raster.Asset{ID: "../../etc", Kind: raster.AssetKindAvatar}); err == nil {
		t.Fatal("unsafe asset path accepted")
	}
}
