package server

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"planar/internal/appearance"
	defs "planar/internal/definition"
	"planar/internal/library"
	"planar/internal/maptools"
	"planar/internal/portable"
	"planar/internal/raster"
	"planar/internal/rulesource"
)

type portableImportArchive struct {
	Directories     []string
	Skipped         []string
	Ruleset         map[string]string
	Characters      map[string][]byte
	Media           map[string]*zip.File
	Unknown         map[string]string
	AppearancePacks map[string]string
	projectPacks    map[string]string
	appearance      *appearanceCatalog
	Diagnostics     []portableImportIssue
	DraftSources    map[string]string
	Draft           *rulesetDraftPlan
	Obstacles       portableObstacleGeometry

	removeWithoutScenes bool
}

func (a portableImportArchive) checksAppearanceCatalog() bool {
	// Saved character records stand on their own when a portable campaign is
	// moved to a server without the original appearance packs.
	return len(a.Characters) == 0 || a.Draft != nil && !a.Draft.current
}

type portableImportIssue struct {
	File     string               `json:"file,omitempty"`
	Message  string               `json:"message"`
	Location rulesetDraftLocation `json:"location,omitzero"`
}

type portableImportPreview struct {
	AvailableFiles        []string                  `json:"availableFiles"`
	Digest                string                    `json:"digest"`
	CampaignRevision      uint64                    `json:"campaignRevision"`
	LibraryRevision       uint64                    `json:"libraryRevision"`
	OptionsDigest         string                    `json:"optionsDigest"`
	UnknownFiles          []string                  `json:"unknownFiles"`
	SkippedFiles          []string                  `json:"skippedFiles"`
	RegistryRevision      uint64                    `json:"registryRevision"`
	CharacterRevision     uint64                    `json:"characterRevision"`
	AddedFiles            []string                  `json:"addedFiles"`
	ReplacedFiles         []string                  `json:"replacedFiles"`
	RemovedFiles          []string                  `json:"removedFiles"`
	RulesetDiff           RulesetReplacementDiff    `json:"rulesetDiff"`
	AddedCharacters       []string                  `json:"addedCharacters"`
	ConflictingCharacters []string                  `json:"conflictingCharacters"`
	AddedMedia            []string                  `json:"addedMedia"`
	ConflictingMedia      []string                  `json:"conflictingMedia"`
	ConflictingUnknown    []string                  `json:"conflictingUnknown"`
	MissingMedia          []string                  `json:"missingMedia"`
	Errors                []portableImportIssue     `json:"errors,omitempty"`
	Warnings              []portableImportIssue     `json:"warnings,omitempty"`
	ChecksIncomplete      bool                      `json:"checksIncomplete,omitempty"`
	ReplacementImpact     *rulesetReplacementImpact `json:"replacementImpact,omitempty"`
	DraftSources          map[string]string         `json:"draftSources,omitempty"`
	DraftChanges          []string                  `json:"draftChanges,omitempty"`
	ObstacleScenes        []string                  `json:"obstacleScenes,omitempty"`
}

type portableImportCandidate struct {
	Ruleset           RulesetSnapshot
	Campaign          CampaignRegistry
	Characters        map[string]CharacterInstance
	Sources           map[string]CharacterTOMLSource
	Assets            map[string]raster.Asset
	Unknown           map[string]string
	AppearancePacks   map[string]string
	Directories       []string
	Overlays          []ResourceOverlayConfig
	CombatSettings    maptools.CombatSettings
	RemovedCharacters map[string]string
	RemovedOverlays   []string
	Preview           portableImportPreview
}

const maxPortableImportFiles = 2048

const maxPortableImportCompressed int64 = 512 << 20

const maxPortableImportUncompressed uint64 = 768 << 20

func readPortableImportArchive(reader *zip.Reader) (portableImportArchive, error) {
	return readPortableImportArchiveWithDiagnostics(reader, false)
}

func readPortableImportArchiveWithDiagnostics(reader *zip.Reader, collectDiagnostics bool) (portableImportArchive, error) {
	return readPortableDraftArchive(reader, collectDiagnostics, nil, false)
}

func readPortableDraftArchive(reader *zip.Reader, collectDiagnostics bool, edits map[string]string, draft bool) (portableImportArchive, error) {
	if len(reader.File) > maxPortableImportFiles {
		return portableImportArchive{}, errors.New("too many ZIP entries")
	}
	a := portableImportArchive{Ruleset: map[string]string{}, Characters: map[string][]byte{}, Media: map[string]*zip.File{}, Unknown: map[string]string{}, Directories: []string{}, Skipped: []string{}}
	if draft {
		a.DraftSources = map[string]string{}
	}
	keys := make(map[string]string, len(reader.File))
	files, dirs := map[string]string{}, map[string]string{}
	var total, totalTOML, totalRules uint64
	appearanceBytes := 0
	for _, f := range reader.File {
		isDir := f.FileInfo().IsDir()
		name := f.Name
		if isDir {
			name = strings.TrimSuffix(name, "/")
		}
		if err := library.ValidatePath(name); err != nil {
			return a, fmt.Errorf("unsafe ZIP entry %q: %w", f.Name, err)
		}
		if !isDir && !f.Mode().IsRegular() {
			return a, fmt.Errorf("unsupported ZIP entry %q", f.Name)
		}
		if isDir && (f.Name != name+"/" || f.UncompressedSize64 != 0) {
			return a, fmt.Errorf("unsafe directory entry %q", f.Name)
		}
		key := library.Key(name)
		if old, ok := keys[key]; ok {
			return a, fmt.Errorf("duplicate ZIP path %q and %q", old, f.Name)
		}
		keys[key] = f.Name
		if isDir {
			dirs[key] = name
			a.Directories = append(a.Directories, name)
			continue
		}
		files[key] = name
		if f.UncompressedSize64 > maxPortableImportUncompressed-total {
			return a, errors.New("ZIP uncompressed size exceeds limit")
		}
		total += f.UncompressedSize64
		if f.UncompressedSize64 > 8<<20 && (f.CompressedSize64 == 0 || f.UncompressedSize64/f.CompressedSize64 > 200) {
			return a, fmt.Errorf("suspicious compression ratio in %q", name)
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".json":
			if name != portableObstacleFile {
				if f.UncompressedSize64 > appearance.MaxPackBytes {
					a.Skipped = append(a.Skipped, name)
					break
				}
				data, err := portable.ReadImportEntry(f, appearance.MaxPackBytes)
				if err != nil {
					return a, err
				}
				var header appearanceFileHeader
				if err := json.Unmarshal(data, &header); err != nil || header.Format != appearancePackFormat && header.Format != appearanceReferenceFormat {
					a.Skipped = append(a.Skipped, name)
					break
				}
				appearanceBytes += len(data)
				if len(a.AppearancePacks) >= appearance.MaxPacks || appearanceBytes > appearance.MaxLocalPackBytes {
					return a, fmt.Errorf("appearance pack import size limit: %s", name)
				}
				if a.AppearancePacks == nil {
					a.AppearancePacks = map[string]string{}
				}
				a.AppearancePacks[name] = string(data)
				break
			}
			data, err := portable.ReadImportEntry(f, maxPortableObstacleBytes)
			if err != nil {
				return a, err
			}
			a.Obstacles, err = readPortableObstacles(data)
			if err != nil {
				return a, fmt.Errorf("%s: %w", name, err)
			}
		case ".toml":
			if f.UncompressedSize64 > defs.MaxDefinitionDocumentBytes {
				return a, fmt.Errorf("TOML %q exceeds size limit", name)
			}
			size := f.UncompressedSize64
			if source, edited := edits[name]; edited {
				size = uint64(len(source))
			}
			totalTOML += size
			if totalTOML > uint64(portable.MaxTOMLBytes) {
				return a, errors.New("ZIP TOML exceeds total limit")
			}
			var data []byte
			var err error
			if source, edited := edits[name]; edited {
				data = []byte(source)
			} else {
				data, err = portable.ReadImportEntry(f, defs.MaxDefinitionDocumentBytes)
				if err != nil {
					return a, err
				}
			}
			if draft {
				a.DraftSources[name] = string(data)
			}
			var root map[string]any
			if err := toml.Unmarshal(data, &root); err != nil {
				if collectDiagnostics {
					a.Diagnostics = append(a.Diagnostics, portableImportIssue{File: name, Message: err.Error(), Location: draftSyntaxLocation(data, err)})
					continue
				}
				return a, fmt.Errorf("TOML %q: %w", name, err)
			}
			if library.Key(name) == library.Key("manifest.toml") {
				if _, old := root["format_version"]; old {
					if _, ok := root["ruleset_files"]; ok {
						return a, errors.New("старый ZIP ATLAS с manifest.toml не поддерживается")
					}
				}
			}
			character := rulesource.IsSavedCharacterTOML(root) || (root["character"] != nil && isNestedCharacterSave(data))
			v04 := !character && rulesource.HasRulesetV04Roots(root)
			known := false
			for _, field := range []string{"stats", "actions", "presets", "ruleset"} {
				if _, ok := root[field]; ok {
					known = true
				}
			}
			if character && known {
				if collectDiagnostics {
					a.Diagnostics = append(a.Diagnostics, portableImportIssue{File: name, Message: "Смешаны секции персонажа и определений"})
					continue
				}
				return a, fmt.Errorf("TOML %q mixes character and definitions", name)
			}
			if character {
				if len(a.Characters) >= defs.MaxCharacterInstances {
					return a, errors.New("too many character TOMLs")
				}
				a.Characters[name] = data
			} else if known || v04 {
				totalRules += size
				if totalRules > MaxRulesetPackageBytes || len(a.Ruleset) >= MaxRulesetFiles {
					return a, errors.New("ruleset package exceeds limits")
				}
				if v04 {
					_, err = rulesource.DecodeV04Source(data, root)
				} else {
					_, err = decodeRulesetSourceFile(name, string(data))
				}
				if err != nil {
					if collectDiagnostics {
						a.Diagnostics = append(a.Diagnostics, portableImportIssue{File: name, Message: err.Error()})
						continue
					}
					return a, err
				}
				a.Ruleset[name] = string(data)
			} else {
				if len(a.Unknown) >= maxUnknownTOMLFiles {
					return a, errors.New("too many unknown TOMLs")
				}
				a.Unknown[name] = string(data)
			}
		case ".png", ".jpg", ".jpeg", ".webp":
			if f.UncompressedSize64 > portable.MaxImportImage || len(a.Media) >= maxRulesetMediaEntries {
				return a, fmt.Errorf("image %q exceeds limits", name)
			}
			a.Media[name] = f
		default:
			a.Skipped = append(a.Skipped, name)
		}
	}
	if len(a.Directories) > maxLibraryDirectories {
		return a, errors.New("too many directories")
	}
	// ZIP paths are a single virtual namespace: ancestors cannot be files.
	for _, name := range files {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if conflicting, ok := files[library.Key(parent)]; ok {
				return a, fmt.Errorf("file %q conflicts with directory %q", conflicting, parent)
			}
		}
	}
	for key, name := range dirs {
		if other, ok := files[key]; ok {
			return a, fmt.Errorf("file %q conflicts with directory %q", other, name)
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if conflicting, ok := files[library.Key(parent)]; ok {
				return a, fmt.Errorf("file %q conflicts with directory %q", conflicting, parent)
			}
		}
	}
	// Preserve a unique directory spelling even when only implicit parents exist.
	allDirectories := map[string]string{}
	for _, name := range keys {
		logical := strings.TrimSuffix(name, "/")
		if strings.HasSuffix(name, "/") {
			key := library.Key(logical)
			if old, ok := allDirectories[key]; ok && old != logical {
				return a, fmt.Errorf("directory case collision: %q and %q", old, logical)
			}
			allDirectories[key] = logical
		}
		for parent := path.Dir(logical); parent != "."; parent = path.Dir(parent) {
			key := library.Key(parent)
			if old, ok := allDirectories[key]; ok && old != parent {
				return a, fmt.Errorf("directory case collision: %q and %q", old, parent)
			}
			allDirectories[key] = parent
		}
	}
	slices.Sort(a.Directories)
	slices.Sort(a.Skipped)
	return a, nil
}

func (a portableImportArchive) fileNames() []string {
	out := make([]string, 0, len(a.Ruleset)+len(a.AppearancePacks))
	for p := range a.Ruleset {
		out = append(out, p)
	}
	for p := range a.AppearancePacks {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func cloneForPortableImport(ss *Session) *Session {
	copy := *ss
	copy.Ruleset = cloneRulesetSnapshot(ss.Ruleset)
	copy.CampaignDefinitions = cloneCampaignRegistry(ss.CampaignDefinitions)
	copy.CharacterInstances = make(map[string]CharacterInstance, len(ss.CharacterInstances))
	for id, inst := range ss.CharacterInstances {
		copy.CharacterInstances[id] = cloneCharacterInstance(inst)
	}
	copy.CharacterSources = maps.Clone(ss.CharacterSources)
	copy.ResourceOverlays = cloneResourceOverlayConfig(ss.ResourceOverlays)
	copy.Assets = cloneAssetRegistry(ss.Assets)
	copy.UnknownTOML = maps.Clone(ss.UnknownTOML)
	copy.AppearancePacks = maps.Clone(ss.AppearancePacks)
	copy.LibraryDirectories = append([]string(nil), ss.LibraryDirectories...)
	// Candidate validation never reads or changes scene data before the final locked apply.
	copy.Scenes = nil
	return &copy
}

// previewMedia uses temporary metadata for images that will be prepared at apply.
// Conflict choices are required only at apply, never silently inferred.
func buildPortableImportCandidate(ctx context.Context, base *Session, a portableImportArchive, opts portable.ImportOptions, root string, assets map[string]raster.Asset, mediaIDs map[string]string, strict bool) (portableImportCandidate, error) {
	candidate := portableImportCandidate{Characters: map[string]CharacterInstance{}, Sources: map[string]CharacterTOMLSource{}}
	info := portableImportPreview{AddedMedia: []string{}, ConflictingUnknown: []string{}, UnknownFiles: []string{}, SkippedFiles: append([]string(nil), a.Skipped...), AvailableFiles: a.fileNames(), AddedFiles: []string{}, ReplacedFiles: []string{}, RemovedFiles: []string{}, AddedCharacters: []string{}, ConflictingCharacters: []string{}, ConflictingMedia: []string{}, MissingMedia: []string{}}
	if opts.Mode != "replace" && opts.Mode != "selected" {
		return candidate, errors.New("import mode must be replace or selected")
	}
	if err := a.prepareAppearance(base, opts); err != nil {
		return candidate, err
	}
	packsOnly := a.selectsOnlyAppearancePacks(opts)
	files := map[string]string{}
	if opts.Mode == "selected" && !packsOnly {
		withSources, e := RulesetSnapshotWithSources(base.Ruleset)
		if e != nil {
			return candidate, e
		}
		for name := range withSources.Files {
			rendered, e := RenderRulesetFileTOML(withSources, name)
			if e != nil {
				return candidate, e
			}
			files[name] = rendered
		}
	}
	selected := map[string]bool{}
	for _, name := range opts.SelectedFiles {
		if selected[name] {
			return candidate, fmt.Errorf("duplicate selected ruleset file %q", name)
		}
		if _, ok := a.Ruleset[name]; !ok && a.AppearancePacks[name] == "" {
			return candidate, fmt.Errorf("unknown or duplicate selected ruleset file %q", name)
		}
		selected[name] = true
	}
	for name, source := range a.Ruleset {
		if opts.Mode == "replace" || selected[name] {
			files[name] = source
		}
	}
	for name := range files {
		if _, ok := base.Ruleset.Files[name]; ok {
			if opts.Mode == "replace" || selected[name] {
				info.ReplacedFiles = append(info.ReplacedFiles, name)
			}
		} else if _, incoming := a.Ruleset[name]; incoming {
			info.AddedFiles = append(info.AddedFiles, name)
		}
	}
	if opts.Mode == "replace" {
		for name := range base.Ruleset.Files {
			if _, ok := files[name]; !ok {
				info.RemovedFiles = append(info.RemovedFiles, name)
			}
		}
	}
	for name := range a.Unknown {
		info.UnknownFiles = append(info.UnknownFiles, name)
	}
	for name, source := range a.projectPacks {
		if previous, ok := base.AppearancePacks[name]; !ok {
			info.AddedFiles = append(info.AddedFiles, name)
		} else if previous != source {
			info.ReplacedFiles = append(info.ReplacedFiles, name)
		}
	}
	slices.Sort(info.UnknownFiles)
	slices.Sort(info.AddedFiles)
	slices.Sort(info.ReplacedFiles)
	slices.Sort(info.RemovedFiles)
	var ruleset RulesetSnapshot
	var e error
	if packsOnly {
		// A campaign may refer to other packs that haven't been installed yet.
		// Keep its compiled rules and original sources when adding packs in stages.
		ruleset = cloneRulesetSnapshot(base.Ruleset)
		ruleset.Registry.appearance = a.appearance
	} else {
		sourceRuleset := RulesetSnapshot{Registry: RulesetRegistry{appearance: a.appearance}}
		ruleset, e = sourceRuleset.compileFiles(files, a.checksAppearanceCatalog())
		if e != nil {
			return candidate, e
		}
		// Keep original manifests of untouched files after recompiling the selected set.
		if opts.Mode == "selected" {
			for name, manifest := range base.Ruleset.Files {
				if !selected[name] {
					ruleset.Files[name] = manifest
				}
			}
		}
	}
	// Only listed paths are part of a fully replaced media library. For a
	// selective import, preserve untouched existing mappings as well.
	nextMedia := map[string]string{}
	maps.Copy(nextMedia, base.Ruleset.Media)
	for name := range a.Media {
		existingID := base.Ruleset.Media[name]
		incoming := a.Media[name]
		if incoming == nil {
			if existingID != "" {
				nextMedia[name] = existingID
			} else {
				info.MissingMedia = append(info.MissingMedia, name)
			}
			continue
		}
		same := existingID != "" && portable.EqualImportedMedia(ctx, root, incoming, base.Assets[existingID])
		if same {
			nextMedia[name] = existingID
			continue
		}
		if existingID == "" {
			info.AddedMedia = append(info.AddedMedia, name)
		}
		if existingID != "" && !same {
			info.ConflictingMedia = append(info.ConflictingMedia, name)
			action := opts.Media[name]
			if strict && action != "keep" && action != "replace" {
				return candidate, fmt.Errorf("media %q requires keep or replace", name)
			}
			if action == "keep" {
				nextMedia[name] = existingID
				continue
			}
		}
		newID := mediaIDs[name]
		if newID == "" {
			h := sha256.Sum256([]byte(name))
			newID = "portable_" + hex.EncodeToString(h[:12])
		}
		nextMedia[name] = newID
		if _, ok := assets[newID]; !ok {
			assets[newID] = raster.Asset{ID: newID, Kind: raster.AssetKindAvatar}
		}
	}
	slices.Sort(info.AddedMedia)
	slices.Sort(info.ConflictingMedia)
	for name := range nextMedia {
		if err := validateRulesetMediaPath(name); err != nil {
			return candidate, err
		}
	}
	pathOwner := map[string]string{}
	for name := range nextMedia {
		lower := library.Key(name)
		if first, ok := pathOwner[lower]; ok && first != name {
			return candidate, fmt.Errorf("media paths %q and %q conflict on case-insensitive filesystems", first, name)
		}
		pathOwner[lower] = name
	}
	ruleset.Media = nextMedia
	if e = ValidateRulesetSnapshot(ruleset); e != nil {
		return candidate, e
	}
	campaign := emptyCampaignRegistry()
	registry, e := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: ruleset.Registry, Campaign: campaign})
	if e != nil {
		return candidate, e
	}
	next := cloneForPortableImport(base)
	next.Ruleset = ruleset
	if next.UnknownTOML == nil {
		next.UnknownTOML = map[string]string{}
	}
	for name, source := range a.Unknown {
		if existing, ok := next.UnknownTOML[name]; ok && existing != source {
			info.ConflictingUnknown = append(info.ConflictingUnknown, name)
			choice := opts.Unknown[name]
			if strict && choice != "keep" && choice != "replace" {
				return candidate, fmt.Errorf("unknown TOML %q requires keep or replace", name)
			}
			if choice != "replace" {
				continue
			}
		}
		next.UnknownTOML[name] = source
	}
	slices.Sort(info.ConflictingUnknown)
	next.LibraryDirectories = append(next.LibraryDirectories, a.Directories...)
	slices.Sort(next.LibraryDirectories)
	next.LibraryDirectories = slices.Compact(next.LibraryDirectories)
	next.CampaignDefinitions = campaign
	next.Assets = assets
	seenCharacters := map[string]bool{}
	for name, data := range a.Characters {
		instance, e := DecodeCharacterTOML(data, ruleset.Media, registry)
		// An imported character joins the destination campaign's time domain.
		for i := range instance.TimedEffects {
			instance.TimedEffects[i].ProgressMS = 0
		}
		if e != nil {
			return candidate, fmt.Errorf("%s: %w", name, e)
		}
		if seenCharacters[instance.ID] {
			return candidate, fmt.Errorf("duplicate character ID %q", instance.ID)
		}
		seenCharacters[instance.ID] = true
		candidate.Sources[instance.ID] = CharacterTOMLSource{FileName: name, Source: string(data)}
		if _, exists := next.CharacterInstances[instance.ID]; exists {
			info.ConflictingCharacters = append(info.ConflictingCharacters, instance.ID)
			action := opts.Characters[instance.ID]
			if strict && action != "skip" && action != "replace" {
				return candidate, fmt.Errorf("character %q requires skip or replace", instance.ID)
			}
			if action != "replace" {
				delete(candidate.Sources, instance.ID)
				continue
			}
		} else {
			info.AddedCharacters = append(info.AddedCharacters, instance.ID)
		}
		next.CharacterInstances[instance.ID] = instance
		next.CharacterSources[instance.ID] = candidate.Sources[instance.ID]
	}
	// Explicit saves take precedence over initial declarations.
	if opts.Mode == "replace" {
		candidate.RemovedCharacters, candidate.RemovedOverlays, e = prepareRulesetReplacement(base, next, registry, candidate.Sources, a.Draft, a.removeWithoutScenes)
		if e != nil {
			return candidate, e
		}
	}
	created, e := seedRulesetTransitionCharacters(base, next, registry, candidate.RemovedCharacters, opts.Mode == "replace" && (a.Draft == nil || !a.Draft.current))
	if e != nil {
		return candidate, e
	}
	for id, instance := range created {
		next.CharacterInstances[id] = instance
		info.AddedCharacters = append(info.AddedCharacters, id)
	}
	slices.Sort(info.AddedCharacters)
	slices.Sort(info.ConflictingCharacters)
	// An ordinary import still rejects destructive changes to characters.
	if opts.Mode == "selected" {
		previousRegistry, e := MergeDefinitionRegistries(sessionRegistries(base))
		if e != nil {
			return candidate, e
		}
		for id, inst := range base.CharacterInstances {
			if _, imported := candidate.Sources[id]; imported {
				continue
			}
			if inst.PresetID != "" && (inst.Materialized == nil || inst.InheritInventory || inst.InheritEffects || inst.InheritFields) {
				if _, ok := registry.Presets[inst.PresetID]; !ok {
					return candidate, fmt.Errorf("existing linked character %q would lose preset %q", id, inst.PresetID)
				}
			}
			if previousRegistry.statPlan != registry.statPlan || previousRegistry.mechanics != registry.mechanics {
				projected, changed, err := preserveResourceCurrents(inst, previousRegistry, inst, registry, "")
				if err != nil {
					return candidate, fmt.Errorf("character %q: %w", id, err)
				}
				if changed {
					next.CharacterInstances[id] = projected
				}
			}
		}
	}
	updates, e := prepareDefinitionCharacters(next, ruleset, campaign)
	if e != nil {
		return candidate, e
	}
	for id, inst := range updates {
		next.CharacterInstances[id] = inst
	}
	next.AppearancePacks = a.projectPacks
	if a.appearance != base.Ruleset.Registry.appearance || len(a.Characters) != 0 {
		if _, e = next.refreshAppearances(); e != nil {
			return candidate, e
		}
	}
	if e = validateLibrary(next); e != nil {
		return candidate, e
	}
	validation := *next
	// The detached candidate has no scene graph. The live commit validates
	// the original combat scene and phase together with the staged cleanup.
	validation.CombatSceneID = ""
	if e = validateSessionCharacterState(&validation); e != nil {
		return candidate, e
	}
	// Refuse imports which cannot be exported again (including duplicate
	// character source names and unsafe source-preserving edits).
	exportSnapshot := snapshotPortableExport(next)
	if _, _, e = portableExportFiles(&exportSnapshot, false); e != nil {
		return candidate, fmt.Errorf("non-exportable imported state: %w", e)
	}
	missing := map[string]bool{}
	for _, name := range info.MissingMedia {
		missing[name] = true
	}
	reportArtwork := func(name string) {
		if name != "" {
			id := ruleset.Media[name]
			if id == "" || !raster.IsCharacterArtworkAsset(next.Assets[id]) {
				missing[name] = true
			}
		}
	}
	for _, preset := range ruleset.Registry.Presets {
		reportArtwork(preset.Artwork)
	}
	for _, preset := range campaign.Presets {
		reportArtwork(preset.Artwork)
	}
	for _, inst := range next.CharacterInstances {
		reportArtwork(inst.ArtworkPath)
		reportArtwork(inst.PortraitPath)
	}
	info.MissingMedia = info.MissingMedia[:0]
	for name := range missing {
		info.MissingMedia = append(info.MissingMedia, name)
	}
	slices.Sort(info.MissingMedia)
	info.RulesetDiff = diffRulesetSnapshots(base.Ruleset, ruleset)
	candidate.Ruleset = ruleset
	candidate.Campaign = campaign
	candidate.Characters = next.CharacterInstances
	candidate.Sources = next.CharacterSources
	candidate.Assets = next.Assets
	candidate.Unknown = next.UnknownTOML
	candidate.AppearancePacks = next.AppearancePacks
	candidate.Directories = next.LibraryDirectories
	candidate.Overlays = next.ResourceOverlays
	candidate.CombatSettings = next.CombatSettings
	candidate.Preview = info
	return candidate, nil
}

func (s *Server) previewPortableImport(w http.ResponseWriter, r *http.Request) {
	// ZIP is read into an on-disk bounded upload. Validation completes while it
	// remains available; see withPortableImport below.
	s.withPortableImport(w, r, false, false)
}

func (s *Server) applyPortableImport(w http.ResponseWriter, r *http.Request) {
	s.withPortableImport(w, r, true, false)
}

func (s *Server) inventoryPortableImport(w http.ResponseWriter, r *http.Request) {
	s.withPortableImport(w, r, false, true)
}

func (s *Server) withPortableImport(w http.ResponseWriter, r *http.Request, apply, inventory bool) {
	s.mu.Lock()
	ss, member := s.auth(r)
	allowed := memberIsGM(member) && !s.stopping
	s.mu.Unlock()
	if !allowed {
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return
	}
	// A distinct temporary upload is required because a ZIP entry holds a
	// reference to its parent file until the end of this handler.
	r.Body = http.MaxBytesReader(w, r.Body, maxPortableImportCompressed+(1<<20)+8*MaxRulesetPackageBytes)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	defer r.MultipartForm.RemoveAll()
	raw := r.FormValue("options")
	if len(raw) > 65536 {
		fail(w, http.StatusBadRequest, "Слишком много параметров импорта")
		return
	}
	var opts portable.ImportOptions
	if err := json.Unmarshal([]byte(raw), &opts); err != nil {
		fail(w, http.StatusBadRequest, "Некорректные параметры импорта")
		return
	}
	draft, err := decodeRulesetDraft(r.FormValue("draft"))
	if err != nil || draft != nil && opts.Mode != "replace" {
		if err == nil {
			err = fmt.Errorf("черновик доступен для полной замены и редактирования рулсета")
		}
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		fail(w, http.StatusBadRequest, "Загрузите ZIP")
		return
	}
	defer f.Close()
	tmp, err := os.CreateTemp(s.root, "atlas-import-*.zip")
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(f, maxPortableImportCompressed+1))
	if err != nil || n > maxPortableImportCompressed {
		fail(w, http.StatusRequestEntityTooLarge, "ZIP превышает лимит")
		return
	}
	zipReader, err := zip.NewReader(tmp, n)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var edits map[string]string
	if draft != nil && draft.BaseRevision == nil {
		edits = draft.Edits
	}
	archive, err := readPortableDraftArchive(zipReader, !apply, edits, draft != nil)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if inventory {
		// Reuse the strict ZIP parser, but do not build a candidate, touch
		// assets or mutate any session data merely to display file choices.
		reply(w, map[string]any{"availableFiles": archive.fileNames()})
		return
	}
	if opts.SkipObstacles {
		archive.Obstacles = portableObstacleGeometry{}
	}
	hexDigest := hex.EncodeToString(digest.Sum(nil))
	s.mu.Lock()
	ss, member = s.auth(r)
	if ss == nil || !memberIsGM(member) || s.stopping {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Доступ запрещён")
		return
	}
	// The remove command sends an empty ZIP. Capture scene presence under
	// the lock because the detached candidate always omits the scene graph.
	archive.removeWithoutScenes = opts.Mode == "replace" && draft == nil && len(zipReader.File) == 0 && len(ss.Scenes) == 0
	base := cloneForPortableImport(ss)
	regRev, charRev, campaignRev, libRev := ss.RegistryRevision, ss.CharacterRevision, ss.CampaignRevision, ss.LibraryRevision
	s.mu.Unlock()
	optionsDigest := rulesetDraftOptionsDigest(opts, draft)
	if apply {
		expectedCampaign, e0 := strconv.ParseUint(r.FormValue("campaignRevision"), 10, 64)
		expectedReg, e1 := strconv.ParseUint(r.FormValue("registryRevision"), 10, 64)
		expectedChar, e2 := strconv.ParseUint(r.FormValue("characterRevision"), 10, 64)
		expectedLib, e3 := strconv.ParseUint(r.FormValue("libraryRevision"), 10, 64)
		if e0 != nil || expectedCampaign != campaignRev || e1 != nil || e2 != nil || e3 != nil || expectedLib != libRev || expectedReg != regRev || expectedChar != charRev || r.FormValue("digest") != hexDigest || r.FormValue("optionsDigest") != optionsDigest {
			fail(w, http.StatusConflict, "Изменились ревизии или содержимое ZIP: повторите preview")
			return
		}
	}
	if draft != nil {
		if draft.BaseRevision != nil && *draft.BaseRevision != regRev {
			fail(w, http.StatusConflict, "Установленный рулсет изменился. Откройте новый черновик")
			return
		}
		if err := prepareRulesetDraft(base, &archive, draft); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := archive.prepareAppearance(base, opts); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	issues, incomplete := diagnosePortableImport(base, archive, opts)
	if len(issues) != 0 {
		if apply {
			fail(w, http.StatusBadRequest, "Импорт содержит ошибки: повторите preview после исправления архива")
			return
		}
		reply(w, portableImportPreview{
			AvailableFiles: archive.fileNames(), Errors: issues, ChecksIncomplete: incomplete,
			UnknownFiles: slices.Sorted(maps.Keys(archive.Unknown)), SkippedFiles: archive.Skipped,
			Warnings: portableImportWarnings(archive, nil),
			Digest:   hexDigest, OptionsDigest: optionsDigest,
			DraftSources:     draftSourcesForIssues(archive, issues),
			CampaignRevision: campaignRev, RegistryRevision: regRev,
			CharacterRevision: charRev, LibraryRevision: libRev,
		})
		return
	}
	// Discover conflicts without preparing images. A preview never writes to
	// Asset Store; synthetic IDs have only ephemeral metadata in the candidate.
	snapshot, err := buildPortableImportCandidate(r.Context(), base, archive, opts, s.root, cloneAssetRegistry(base.Assets), nil, false)
	if err != nil {
		if !apply {
			reply(w, portableImportPreview{
				AvailableFiles: archive.fileNames(), Errors: []portableImportIssue{{Message: err.Error()}},
				ChecksIncomplete: true, Warnings: portableImportWarnings(archive, nil),
				Digest: hexDigest, OptionsDigest: optionsDigest,
				DraftSources:     draftSourcesForIssues(archive, nil),
				CampaignRevision: campaignRev, RegistryRevision: regRev,
				CharacterRevision: charRev, LibraryRevision: libRev,
			})
			return
		}
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	snapshot.Preview.Digest = hexDigest
	snapshot.Preview.CampaignRevision = campaignRev
	snapshot.Preview.RegistryRevision = regRev
	snapshot.Preview.CharacterRevision = charRev
	snapshot.Preview.LibraryRevision = libRev
	snapshot.Preview.OptionsDigest = optionsDigest
	if archive.Draft != nil {
		snapshot.Preview.DraftChanges = archive.Draft.changes
	}
	snapshot.Preview.Warnings = portableImportWarnings(archive, snapshot.Preview.MissingMedia)
	if !apply && archive.selectsOnlyAppearancePacks(opts) {
		snapshot.Preview.Warnings = appendAppearanceWarnings(snapshot.Preview.Warnings, snapshot.Ruleset)
	}
	if diagnostic := snapshot.Ruleset.executionDiagnostic(); diagnostic != "" {
		snapshot.Preview.Warnings = append(snapshot.Preview.Warnings, portableImportIssue{Message: diagnostic})
	}
	for _, warning := range snapshot.Ruleset.effectPriorityWarnings() {
		snapshot.Preview.Warnings = appendImportIssue(snapshot.Preview.Warnings, "", warning)
	}
	{
		s.mu.Lock()
		live, actor := s.auth(r)
		if live != ss || !memberIsGM(actor) || s.stopping || ss.RegistryRevision != regRev || ss.CharacterRevision != charRev || ss.CampaignRevision != campaignRev || ss.LibraryRevision != libRev {
			s.mu.Unlock()
			fail(w, http.StatusConflict, "Состояние кампании изменилось: повторите проверку")
			return
		}
		itemErr := ss.validateGroundItems(snapshot.Ruleset)
		changes, obstacleErr := planPortableObstacles(ss, archive.Obstacles, snapshot.Ruleset)
		for _, change := range changes {
			snapshot.Preview.ObstacleScenes = append(snapshot.Preview.ObstacleScenes, archive.Obstacles.Scenes[change.id].Name)
		}
		snapshot.Preview.ReplacementImpact = combatImportImpact(ss)
		if opts.Mode == "replace" {
			snapshot.Preview.ReplacementImpact = planRulesetImpact(ss, snapshot.Ruleset, snapshot.RemovedCharacters, snapshot.RemovedOverlays, archive.Draft)
		}
		s.mu.Unlock()
		if itemErr != nil {
			if apply {
				fail(w, http.StatusConflict, itemErr.Error())
				return
			}
			snapshot.Preview.Errors = append(snapshot.Preview.Errors, portableImportIssue{Message: itemErr.Error()})
		}
		if obstacleErr != nil {
			if apply {
				fail(w, http.StatusConflict, obstacleErr.Error())
				return
			}
			snapshot.Preview.Errors = append(snapshot.Preview.Errors, portableImportIssue{File: portableObstacleFile, Message: obstacleErr.Error()})
		}
		if apply && !snapshot.Preview.ReplacementImpact.confirmed(r.FormValue("impactDigest")) {
			fail(w, http.StatusConflict, "Последствия замены не подтверждены или изменились: повторите проверку")
			return
		}
	}
	if !apply {
		reply(w, snapshot.Preview)
		return
	}
	// Acquiring the existing upload semaphore limits simultaneous vips jobs.
	if len(archive.Media) > 0 {
		select {
		case s.imageJobs <- struct{}{}:
			defer func() { <-s.imageJobs }()
		case <-r.Context().Done():
			fail(w, http.StatusRequestTimeout, "Загрузка отменена")
			return
		default:
			fail(w, http.StatusTooManyRequests, "Другое изображение уже обрабатывается")
			return
		}
	}
	prepared := map[string]raster.Asset{}
	preparedPaths := map[string]string{}
	cleanup := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for id := range prepared {
			s.discardPreparedAssetLocked(id)
		}
	}
	committed := false
	defer func() {
		if !committed {
			cleanup()
		}
	}()
	names := make([]string, 0, len(archive.Media))
	for name := range archive.Media {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		entry := archive.Media[name]
		if entry == nil {
			continue
		}
		oldID := base.Ruleset.Media[name]
		if oldID != "" {
			if opts.Media[name] == "keep" || portable.EqualImportedMedia(r.Context(), s.root, entry, base.Assets[oldID]) {
				continue
			}
		}
		asset, e := preparePortableImportMedia(r.Context(), s.root, entry)
		if e != nil {
			fail(w, http.StatusBadRequest, fmt.Sprintf("Медиа %s: %v", name, e))
			return
		}
		prepared[asset.ID] = asset
		preparedPaths[name] = asset.ID
	}
	allAssets := cloneAssetRegistry(base.Assets)
	for id, asset := range prepared {
		allAssets[id] = asset
	}
	next, err := buildPortableImportCandidate(r.Context(), base, archive, opts, s.root, allAssets, preparedPaths, true)
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		live, actor := s.auth(r)
		npcBoundary := time.Now()
		if live == ss && memberIsGM(actor) && !s.stopping {
			if err := s.settleNPCEvents(npcBoundary); err != nil {

				fail(w, http.StatusServiceUnavailable, err.Error())
				return
			}
		}
		if live != ss || !memberIsGM(actor) || s.stopping || ss.RegistryRevision != regRev || ss.CharacterRevision != charRev || ss.CampaignRevision != campaignRev || ss.LibraryRevision != libRev {

			fail(w, http.StatusConflict, "Состояние кампании изменилось: повторите preview")
			return
		}
		var impact *rulesetReplacementImpact
		if err := ss.validateGroundItems(next.Ruleset); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		obstacleChanges, err := planPortableObstacles(ss, archive.Obstacles, next.Ruleset)
		if err != nil {

			fail(w, http.StatusConflict, err.Error())
			return
		}
		if ss.battle != nil && ss.battle.Open != "" {
			fail(w, http.StatusConflict, "Сначала завершите ожидающее действие")
			return
		}
		impact = combatImportImpact(ss)
		if opts.Mode == "replace" {
			impact = planRulesetImpact(ss, next.Ruleset, next.RemovedCharacters, next.RemovedOverlays, archive.Draft)
		}
		if !impact.confirmed(r.FormValue("impactDigest")) {

			fail(w, http.StatusConflict, "Последствия замены изменились: повторите проверку")
			return
		}
		s.checkpointSessionNPCs(ss, npcBoundary)
		oldMedia := ss.MediaLibrary
		// Add imported originals to the live catalog without discarding changes made
		// during the preview. Logical ruleset paths remain independent.
		for _, name := range names {
			if aid := preparedPaths[name]; aid != "" {
				if err := addUnsortedMedia(ss, prepared[aid], filepath.Base(name)); err != nil {
					ss.MediaLibrary = oldMedia

					fail(w, 400, err.Error())
					return
				}
			}
		}
		oldRuleset := ss.Ruleset
		oldChars := ss.CharacterInstances
		oldSources := ss.CharacterSources
		oldAssets := ss.Assets
		oldOverlays := ss.ResourceOverlays
		oldCombatSettings := ss.CombatSettings
		oldUnknown, oldDirs := ss.UnknownTOML, ss.LibraryDirectories
		oldPacks := ss.AppearancePacks
		oldReg, oldChar, oldLibrary, oldDirty := ss.RegistryRevision, ss.CharacterRevision, ss.LibraryRevision, s.dirty
		ss.Ruleset = next.Ruleset
		ss.CharacterInstances = next.Characters
		ss.CharacterSources = next.Sources
		ss.ResourceOverlays = next.Overlays
		ss.CombatSettings = next.CombatSettings
		rollbackScenes, commitScenes := impact.stageSceneCleanup(ss)
		rollbackObstacles, commitObstacles := stagePortableObstacles(ss, archive.Obstacles, obstacleChanges)
		// Preserve catalog resources imported concurrently while the candidate was built.
		for aid, asset := range oldAssets {
			if _, exists := next.Assets[aid]; !exists {
				next.Assets[aid] = asset
			}
		}
		ss.Assets = next.Assets
		ss.UnknownTOML, ss.LibraryDirectories = next.Unknown, next.Directories
		ss.AppearancePacks = next.AppearancePacks
		ss.RegistryRevision++
		ss.CharacterRevision++
		ss.LibraryRevision++
		refreshAssetOrphans(ss, time.Now())
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			rollbackObstacles()
			rollbackScenes()
			ss.Ruleset, ss.CharacterInstances, ss.CharacterSources, ss.Assets = oldRuleset, oldChars, oldSources, oldAssets
			ss.ResourceOverlays = oldOverlays
			ss.CombatSettings = oldCombatSettings
			ss.MediaLibrary = oldMedia
			ss.UnknownTOML, ss.LibraryDirectories = oldUnknown, oldDirs
			ss.AppearancePacks = oldPacks
			ss.RegistryRevision, ss.CharacterRevision, ss.LibraryRevision, s.dirty = oldReg, oldChar, oldLibrary, oldDirty

			fail(w, http.StatusInternalServerError, "Ошибка сохранения импорта: "+err.Error())
			return
		}
		ss.rebuildTimedRecipients(time.Now())
		s.replanSessionNPCs(ss, npcBoundary)
		committed = true
		if oldMedia.Revision != ss.MediaLibrary.Revision {
			s.publishMediaRevision(ss)
		}
		commitScenes(s)
		commitObstacles(s)
		s.publishRegistryChanged(ss)
		s.refreshCharacterWatches(ss, nil, true)
		newReg, newChar := ss.RegistryRevision, ss.CharacterRevision

		reply(w, map[string]any{
			"registryRevision": newReg, "characterRevision": newChar,
			"importedCharacters": len(next.Preview.AddedCharacters), "replacedFiles": len(next.Preview.ReplacedFiles),
			"executionDiagnostic": next.Ruleset.executionDiagnostic(),
		})
	})
}

func preparePortableImportMedia(ctx context.Context, root string, f *zip.File) (raster.Asset, error) {
	r, err := f.Open()
	if err != nil {
		return raster.Asset{}, err
	}
	defer r.Close()
	switch strings.ToLower(filepath.Ext(f.Name)) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return raster.PrepareCampaignMediaReader(ctx, root, io.LimitReader(r, int64(portable.MaxImportImage)+1))
	}
	return raster.Asset{}, fmt.Errorf("unsupported media format %q", f.Name)
}
