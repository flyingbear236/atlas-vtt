package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"os"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/pelletier/go-toml/v2"

	defs "planar/internal/definition"
	"planar/internal/library"
	"planar/internal/portable"
	"planar/internal/raster"
	"planar/internal/rulesource"
)

// The library is a namespace over existing storage, not an additional file store.
// Ruleset.Files owns source TOML, CharacterSources owns character TOML, and
// Ruleset.Media names immutable assets, and AppearancePacks owns project JSON.
// UnknownTOML owns uninterpreted documents.
const maxLibraryDirectories = 4096

const maxUnknownTOMLFiles = 256

// LibraryFile is derived; definition IDs are not duplicated in persisted data.
type LibraryFile struct {
	Path            string                    `json:"path"`
	Type            string                    `json:"type"` // definitions, character, image, unknown-toml
	CharacterID     string                    `json:"characterId,omitempty"`
	AssetID         string                    `json:"assetId,omitempty"`
	StatIDs         []string                  `json:"statIds,omitempty"`
	ActionIDs       []string                  `json:"actionIds,omitempty"`
	PresetIDs       []string                  `json:"presetIds,omitempty"`
	EffectIDs       []string                  `json:"effectIds,omitempty"`
	ObjectIDs       []string                  `json:"objectIds,omitempty"`
	SceneObjectIDs  []string                  `json:"sceneObjectIds,omitempty"`
	CharacterIDs    []string                  `json:"characterIds,omitempty"`
	SourcePreserved bool                      `json:"sourcePreserved,omitempty"`
	Name            string                    `json:"name,omitempty"`
	PresetID        string                    `json:"presetId,omitempty"`
	Materialized    bool                      `json:"materialized,omitempty"`
	Persistent      bool                      `json:"persistent,omitempty"`
	ResourceCurrent map[string]defs.StatValue `json:"resourceCurrent,omitempty"`
	ResourceInitial map[string]defs.StatValue `json:"resourceInitial,omitempty"`
	HasArtwork      bool                      `json:"hasArtwork,omitempty"`
	MimeType        string                    `json:"mimeType,omitempty"`
	Width           int                       `json:"width,omitempty"`
	Height          int                       `json:"height,omitempty"`
	Size            int64                     `json:"size,omitempty"`
}

type LibraryTree struct {
	Directories         []string      `json:"directories"`
	ExplicitDirectories []string      `json:"explicitDirectories"`
	Files               []LibraryFile `json:"files"`
	RegistryRevision    uint64        `json:"registryRevision"`
	LibraryRevision     uint64        `json:"libraryRevision"`
	CharacterRevision   uint64        `json:"characterRevision"`
	AppearanceDigests   []string      `json:"appearanceDigests,omitempty"`
}

func libraryFiles(ss *Session) []LibraryFile {
	files := make([]LibraryFile, 0, len(ss.Ruleset.Files)+len(ss.CharacterSources)+len(ss.Ruleset.Media)+len(ss.UnknownTOML))
	for p, m := range ss.Ruleset.Files {
		files = append(files, LibraryFile{
			Path: p, Type: "definitions", StatIDs: slices.Clone(m.Stats), ActionIDs: slices.Clone(m.Actions),
			PresetIDs: slices.Clone(m.Presets), EffectIDs: slices.Clone(m.Effects), ObjectIDs: slices.Clone(m.Objects),
			CharacterIDs: slices.Clone(m.Characters), SceneObjectIDs: slices.Clone(m.SceneObjects), SourcePreserved: m.Source != "",
		})
	}
	for id, instance := range ss.CharacterInstances {
		if instance.Persistent {
			source := ss.CharacterSources[id]
			name := source.FileName
			if name == "" {
				name = characterSuggestedPath(instance, 8)
			}
			files = append(files, LibraryFile{Path: name, Type: "character", CharacterID: id, SourcePreserved: source.Source != "", Name: instance.Name, PresetID: instance.PresetID, Persistent: instance.Persistent, Materialized: instance.Materialized != nil, HasArtwork: instance.ArtworkPath != "" || instance.AvatarAssetID != nil})
			if instance.Materialized != nil {
				files[len(files)-1].ResourceInitial = instance.Materialized.ResourceInitial
			}
		}
	}
	for p, asset := range ss.Ruleset.Media {
		meta := ss.Assets[asset]
		files = append(files, LibraryFile{Path: p, Type: "image", AssetID: asset, MimeType: meta.MimeType, Width: meta.Width, Height: meta.Height, Size: meta.Size})
	}
	for p := range ss.UnknownTOML {
		files = append(files, LibraryFile{Path: p, Type: "unknown-toml", SourcePreserved: true})
	}
	for p, source := range ss.AppearancePacks {
		files = append(files, LibraryFile{Path: p, Type: "appearance-pack", SourcePreserved: true, Size: int64(len(source))})
	}
	slices.SortFunc(files, func(a, b LibraryFile) int { return strings.Compare(a.Path, b.Path) })
	return files
}

func libraryTree(ss *Session) LibraryTree {
	files := libraryFiles(ss)
	dirs := map[string]bool{}
	for _, p := range ss.LibraryDirectories {
		dirs[p] = true
	}
	for _, f := range files {
		for parent := path.Dir(f.Path); parent != "."; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	for _, p := range ss.LibraryDirectories {
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	all := make([]string, 0, len(dirs))
	for p := range dirs {
		all = append(all, p)
	}
	sort.Strings(all)
	explicit := append([]string(nil), ss.LibraryDirectories...)
	sort.Strings(explicit)
	return LibraryTree{Directories: all, ExplicitDirectories: explicit, Files: files, RegistryRevision: ss.RegistryRevision, CharacterRevision: ss.CharacterRevision, LibraryRevision: ss.LibraryRevision, AppearanceDigests: ss.appearanceDigests()}
}

func validateLibrary(ss *Session) error {
	if len(ss.LibraryDirectories) > maxLibraryDirectories || len(ss.UnknownTOML) > maxUnknownTOMLFiles {
		return errors.New("library size limit exceeded")
	}
	fileNames := map[string]string{}
	directories := map[string]string{}
	paths := make([]string, 0, len(ss.LibraryDirectories)+len(ss.Ruleset.Files)+len(ss.CharacterInstances)+len(ss.Ruleset.Media)+len(ss.UnknownTOML))
	for _, f := range libraryFiles(ss) {
		if err := library.ValidateFilePath(f.Path); err != nil {
			return err
		}
		key := library.Key(f.Path)
		if original, exists := fileNames[key]; exists {
			return fmt.Errorf("library file collision: %q and %q", original, f.Path)
		}
		fileNames[key] = f.Path
		paths = append(paths, f.Path)
	}
	for _, p := range ss.LibraryDirectories {
		if err := library.ValidatePath(p); err != nil {
			return err
		}
		key := library.Key(p)
		if original, exists := directories[key]; exists {
			return fmt.Errorf("library directory collision: %q and %q", original, p)
		}
		directories[key] = p
		paths = append(paths, p)
	}
	// Include all implicit ancestors in the same namespace, without adding
	// them to persistent state or imposing an O(files^2) scan on saves.
	for _, p := range paths {
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			if err := library.ValidatePath(parent); err != nil {
				return err
			}
			key := library.Key(parent)
			if previous, exists := directories[key]; exists && previous != parent {
				return fmt.Errorf("directory case collision: %q and %q", previous, parent)
			}
			directories[key] = parent
		}
	}
	for key, p := range fileNames {
		if dir, exists := directories[key]; exists {
			return fmt.Errorf("file %q overlaps directory %q", p, dir)
		}
	}
	for p := range ss.UnknownTOML {
		if !strings.EqualFold(path.Ext(p), ".toml") {
			return fmt.Errorf("unknown TOML %q has invalid extension", p)
		}
	}
	for p := range ss.AppearancePacks {
		if !strings.EqualFold(path.Ext(p), ".json") || library.Key(p) == library.Key(portableObstacleFile) {
			return fmt.Errorf("invalid appearance pack path %q", p)
		}
	}
	return nil
}

func safeCharacterStem(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == ' ' {
			b.WriteRune(r)
		} else if r == '.' || r == '/' || r == '\\' {
			b.WriteRune('-')
		}
	}
	stem := strings.Trim(b.String(), " ._-")
	if stem == "" {
		stem = "Персонаж"
	}
	if len([]rune(stem)) > 45 {
		stem = string([]rune(stem)[:45])
	}
	if library.ValidatePath(stem) != nil {
		stem = "Персонаж"
	}
	return stem
}

func characterSuggestedPath(instance CharacterInstance, suffix int) string {
	digest := sha256.Sum256([]byte(instance.ID))
	token := hex.EncodeToString(digest[:])
	// Keep a visibly stable part of a hex UUID where possible.
	cleanID := strings.ReplaceAll(instance.ID, "-", "")
	if _, err := hex.DecodeString(cleanID); err == nil && len(cleanID) >= 8 {
		token = strings.ToLower(cleanID) + token
	}
	if suffix > len(token) {
		suffix = len(token)
	}
	return "characters/" + safeCharacterStem(instance.Name) + "-" + token[:suffix] + ".toml"
}

func syncLibraryCharacterPaths(ss *Session) error {
	if ss.CharacterSources == nil {
		ss.CharacterSources = map[string]CharacterTOMLSource{}
	}
	// Reserve explicit names first. Deterministic ordering avoids random map order.
	occupied := map[string]bool{}
	for p := range ss.Ruleset.Files {
		occupied[library.Key(p)] = true
	}
	for p := range ss.Ruleset.Media {
		occupied[library.Key(p)] = true
	}
	for p := range ss.UnknownTOML {
		occupied[library.Key(p)] = true
	}
	for _, p := range ss.LibraryDirectories {
		occupied[library.Key(p)] = true
	}
	for _, f := range libraryFiles(ss) {
		if f.Type == "character" {
			continue
		}
		for parent := path.Dir(f.Path); parent != "."; parent = path.Dir(parent) {
			occupied[library.Key(parent)] = true
		}
	}
	for _, p := range ss.LibraryDirectories {
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			occupied[library.Key(parent)] = true
		}
	}
	ids := PortableCharacterIDs(ss.CharacterInstances)
	for _, id := range ids {
		source := ss.CharacterSources[id]
		if !source.AutoName && source.FileName != "" {
			if occupied[library.Key(source.FileName)] {
				return fmt.Errorf("character filename collision %q", source.FileName)
			}
			occupied[library.Key(source.FileName)] = true
		}
	}
	for _, id := range ids {
		source := ss.CharacterSources[id]
		if source.FileName != "" && !source.AutoName {
			continue
		}
		for width := 8; width <= 64; width += 2 {
			p := characterSuggestedPath(ss.CharacterInstances[id], width)
			if !occupied[library.Key(p)] {
				source.FileName = p
				source.AutoName = true
				ss.CharacterSources[id] = source
				occupied[library.Key(p)] = true
				break
			}
		}
		if source.FileName == "" {
			return fmt.Errorf("unable to assign character filename %q", id)
		}
	}
	return nil
}

func (s *Server) readLibrary(w http.ResponseWriter, r *http.Request) {
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		reply(w, libraryTree(ss))
	})
}

// Inspect only one selected file; potentially large resource maps are never
// replicated for every character in the routinely refreshed library tree.
func inspectedLibraryFile(ss *Session, name string) (LibraryFile, bool) {
	for _, f := range libraryFiles(ss) {
		if f.Path != name {
			continue
		}
		if f.Type == "character" {
			character := ss.CharacterInstances[f.CharacterID]
			f.ResourceCurrent = character.ResourceCurrent
			if character.Materialized != nil {
				f.ResourceInitial = character.Materialized.ResourceInitial
			}
		}
		return f, true
	}
	return LibraryFile{}, false
}

func (s *Server) inspectLibraryFile(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("path")
	if err := library.ValidateFilePath(name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if ss == nil || !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		file, ok := inspectedLibraryFile(ss, name)
		if !ok {
			fail(w, http.StatusNotFound, "Файл не найден")
			return
		}
		reply(w, file)
	})
}

// Library download uses current on-demand TOML rendering or the existing asset
// pipeline. It never exposes the physical asset path.
func (s *Server) downloadLibraryFile(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("path")
	if err := library.ValidateFilePath(name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	ss, member := s.auth(r)
	if ss == nil || !memberIsGM(member) {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return
	}
	var data []byte
	var asset raster.Asset
	found, imageFile := false, false
	if _, ok := ss.Ruleset.Files[name]; ok {
		content, err := RenderRulesetFileTOML(ss.Ruleset, name)
		if err != nil {
			s.mu.Unlock()
			fail(w, http.StatusConflict, err.Error())
			return
		}
		data, found = []byte(content), true
	} else if source, ok := ss.UnknownTOML[name]; ok {
		data, found = []byte(source), true
	} else if source, ok := ss.AppearancePacks[name]; ok {
		data, found = []byte(source), true
	} else if assetID, ok := ss.Ruleset.Media[name]; ok {
		asset, found, imageFile = ss.Assets[assetID], true, true
	} else {
		for id, origin := range ss.CharacterSources {
			if origin.FileName == name && ss.CharacterInstances[id].Persistent {
				content, err := CurrentCharacterTOML(ss, id)
				if err != nil {
					s.mu.Unlock()
					fail(w, http.StatusConflict, err.Error())
					return
				}
				data, found = content, true
				break
			}
		}
	}
	s.mu.Unlock()
	if !found {
		fail(w, http.StatusNotFound, "Файл не найден")
		return
	}
	if imageFile {
		file, err := os.CreateTemp(s.root, "atlas-download-*.image")
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if err = portable.WritePortableMedia(r.Context(), file, s.root, name, asset); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		if _, err = file.Seek(0, 0); err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		if kind := mime.TypeByExtension(path.Ext(name)); kind != "" {
			w.Header().Set("Content-Type", kind)
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(name)))
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, path.Base(name), time.Time{}, file)
		return
	}
	contentType := "application/toml; charset=utf-8"
	if strings.EqualFold(path.Ext(name), ".json") {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(name)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// A single request rewrites the complete namespace in a candidate. The live
// session remains untouched until all cross-reference checks succeed.
type libraryRequest struct {
	Operation                 string  `json:"operation"`
	Path                      string  `json:"path"`
	Target                    string  `json:"target"`
	ExpectedRegistryRevision  *uint64 `json:"expectedRegistryRevision,omitempty"`
	ExpectedCharacterRevision *uint64 `json:"expectedCharacterRevision,omitempty"`
	ExpectedLibraryRevision   *uint64 `json:"expectedLibraryRevision,omitempty"`
}

func cloneLibrarySession(ss *Session) *Session {
	candidate := *ss
	candidate.Ruleset = cloneRulesetSnapshot(ss.Ruleset)
	candidate.CharacterInstances = maps.Clone(ss.CharacterInstances)
	candidate.CharacterSources = maps.Clone(ss.CharacterSources)
	candidate.UnknownTOML = maps.Clone(ss.UnknownTOML)
	candidate.AppearancePacks = maps.Clone(ss.AppearancePacks)
	candidate.LibraryDirectories = append([]string(nil), ss.LibraryDirectories...)
	return &candidate
}

func libraryDependents(ss *Session, kind, id string) []string {
	registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
	if err != nil {
		return []string{err.Error()}
	}
	return definitionReferences(ss, registry, kind, id)
}

func deleteLibraryFile(ss *Session, p string) error {
	if manifest, ok := ss.Ruleset.Files[p]; ok {
		if manifest.HasMetadata && ss.Ruleset.Metadata != (RulesetMetadata{}) {
			return fmt.Errorf("TOML %q owns active ruleset metadata", p)
		}
		for _, id := range manifest.Stats {
			if deps := libraryDependents(ss, definitionKindStat, id); len(deps) > 0 {
				return fmt.Errorf("stat %s is used by %v", id, deps)
			}
		}
		for _, id := range manifest.Actions {
			if deps := libraryDependents(ss, definitionKindAction, id); len(deps) > 0 {
				return fmt.Errorf("action %s is used by %v", id, deps)
			}
		}
		for _, id := range manifest.Presets {
			if deps := libraryDependents(ss, definitionKindPreset, id); len(deps) > 0 {
				return fmt.Errorf("preset %s is used by %v", id, deps)
			}
		}
		delete(ss.Ruleset.Files, p)
		if manifest.HasSheet {
			ss.Ruleset.SheetSource = nil
			ss.Ruleset.sheetPlan = nil
		}
		for _, id := range manifest.Stats {
			delete(ss.Ruleset.Registry.Stats, id)
		}
		for _, id := range manifest.Actions {
			delete(ss.Ruleset.Registry.Actions, id)
		}
		for _, id := range manifest.Presets {
			delete(ss.Ruleset.Registry.Presets, id)
		}
		for _, id := range manifest.Effects {
			delete(ss.Ruleset.Registry.Effects, id)
		}
		for _, id := range manifest.Objects {
			delete(ss.Ruleset.Registry.Objects, id)
		}
		for _, id := range manifest.Characters {
			delete(ss.Ruleset.Characters, id)
		}
		for _, id := range manifest.SceneObjects {
			delete(ss.Ruleset.SceneObjects, id)
		}
		for _, id := range manifest.Generation {
			delete(ss.Ruleset.Generation, id)
		}
		for _, id := range manifest.Conditions {
			delete(ss.Ruleset.Conditions, id)
		}
		for _, id := range manifest.Obstacles {
			delete(ss.Ruleset.ObstaclePresets, id)
		}
		return nil
	}
	for id, src := range ss.CharacterSources {
		if src.FileName == p {
			for _, scene := range ss.Scenes {
				for _, token := range scene.Tokens {
					if token.CharacterInstanceID == id {
						return fmt.Errorf("character %q used by token %q", id, token.ID)
					}
				}
			}
			delete(ss.CharacterSources, id)
			delete(ss.CharacterInstances, id)
			if len(ss.effectLinks[id]) != 0 {
				batch := effectClockBatch{ss: ss}
				changes, err := batch.effectSourceChanges(id, CharacterInstance{})
				if err != nil {
					return err
				}
				for _, c := range changes {
					ss.CharacterInstances[c.ID] = c
				}
			}
			return nil
		}
	}
	if assetID, ok := ss.Ruleset.Media[p]; ok {
		var deps []string
		for id, preset := range ss.Ruleset.Registry.Presets {
			if preset.Artwork == p {
				deps = append(deps, "preset:"+id)
			}
		}
		for id, inst := range ss.CharacterInstances {
			if inst.ArtworkPath == p || inst.PortraitPath == p {
				deps = append(deps, "character:"+id)
			}
		}
		if len(deps) > 0 {
			sort.Strings(deps)
			return fmt.Errorf("image %q (%s) is used by %v", p, assetID, deps)
		}
		delete(ss.Ruleset.Media, p)
		return nil
	}
	if _, ok := ss.UnknownTOML[p]; ok {
		delete(ss.UnknownTOML, p)
		return nil
	}
	if _, ok := ss.AppearancePacks[p]; ok {
		delete(ss.AppearancePacks, p)
		if err := ss.compileAppearancePacks(); err != nil {
			return err
		}
		_, err := ss.refreshAppearances()
		return err
	}
	return fmt.Errorf("unknown library file %q", p)
}

func applyLibraryOperation(ss *Session, req libraryRequest) error {
	if err := library.ValidatePath(req.Path); err != nil {
		return err
	}
	if err := syncLibraryCharacterPaths(ss); err != nil {
		return err
	}
	if err := validateLibrary(ss); err != nil {
		return err
	}
	files := libraryFiles(ss)
	fileType := ""
	for _, f := range files {
		if f.Path == req.Path {
			fileType = f.Type
			break
		}
	}
	dirs := libraryTree(ss).Directories
	isDir := slices.Contains(dirs, req.Path)
	switch req.Operation {
	case "createDirectory":
		for _, d := range dirs {
			if library.Key(d) == library.Key(req.Path) {
				return fmt.Errorf("directory %q already exists", d)
			}
		}
		ss.LibraryDirectories = append(ss.LibraryDirectories, req.Path)
	case "deleteDirectory":
		if !isDir {
			return fmt.Errorf("unknown directory %q", req.Path)
		}
		for _, f := range files {
			if strings.HasPrefix(f.Path, req.Path+"/") {
				return fmt.Errorf("directory %q contains files", req.Path)
			}
		}
		for _, d := range dirs {
			if d != req.Path && strings.HasPrefix(d, req.Path+"/") {
				return fmt.Errorf("directory %q contains subdirectories", req.Path)
			}
		}
		ss.LibraryDirectories = slices.DeleteFunc(ss.LibraryDirectories, func(p string) bool { return p == req.Path })
	case "renameFile", "moveFile", "renameDirectory", "moveDirectory":
		folder := strings.HasSuffix(req.Operation, "Directory")
		if folder && !isDir {
			return fmt.Errorf("unknown directory %q", req.Path)
		}
		if !folder && fileType == "" {
			return fmt.Errorf("unknown file %q", req.Path)
		}
		if err := library.ValidatePath(req.Target); err != nil {
			return err
		}
		if strings.HasPrefix(req.Operation, "rename") && path.Dir(req.Target) != path.Dir(req.Path) {
			return errors.New("rename may not change parent directory")
		}
		if folder && library.HasPrefix(req.Target, req.Path) {
			return errors.New("cannot move directory into itself or its descendant")
		}
		if !folder && !strings.EqualFold(path.Ext(req.Target), path.Ext(req.Path)) {
			return errors.New("file extension cannot change")
		}
		if folder {
			moved := false
			for i, p := range ss.LibraryDirectories {
				if library.HasPrefix(p, req.Path) {
					ss.LibraryDirectories[i] = library.RenamePath(p, req.Path, req.Target)
					moved = true
				}
			}
			if !moved {
				ss.LibraryDirectories = append(ss.LibraryDirectories, req.Target)
			} // implicit folder becomes explicit
		}
		move := func(p string) string {
			if folder {
				return library.RenamePath(p, req.Path, req.Target)
			}
			if p == req.Path {
				return req.Target
			}
			return p
		}
		// Validate every destination before inserting into maps: map insertion
		// would otherwise silently overwrite a colliding file.
		seen := map[string]string{}
		for _, f := range files {
			next := move(f.Path)
			if err := library.ValidateFilePath(next); err != nil {
				return err
			}
			key := library.Key(next)
			if old, exists := seen[key]; exists {
				return fmt.Errorf("move would overwrite %q with %q", old, next)
			}
			seen[key] = next
		}
		nextFiles := map[string]RulesetFileManifest{}
		for p, v := range ss.Ruleset.Files {
			nextFiles[move(p)] = v
		}
		ss.Ruleset.Files = nextFiles
		nextMedia := map[string]string{}
		for p, v := range ss.Ruleset.Media {
			nextMedia[move(p)] = v
		}
		ss.Ruleset.Media = nextMedia
		nextUnknown := map[string]string{}
		for p, v := range ss.UnknownTOML {
			nextUnknown[move(p)] = v
		}
		ss.UnknownTOML = nextUnknown
		nextPacks := make(map[string]string, len(ss.AppearancePacks))
		for p, source := range ss.AppearancePacks {
			nextPacks[move(p)] = source
		}
		ss.AppearancePacks = nextPacks
		for id, src := range ss.CharacterSources {
			if src.FileName != "" {
				name := move(src.FileName)
				if name != src.FileName {
					src.FileName = name
					src.AutoName = false
					ss.CharacterSources[id] = src
				}
			}
		}
		// Only a moved image changes artwork references. Unknown TOML is opaque.
		nativeArtwork := map[string]string{}
		for _, f := range files {
			if f.Type != "image" {
				continue
			}
			next := move(f.Path)
			if next == f.Path {
				continue
			}
			for id, preset := range ss.Ruleset.Registry.Presets {
				if preset.Artwork == f.Path {
					if preset.Source != nil {
						nativeArtwork[id] = next
					} else {
						preset.Artwork = next
						ss.Ruleset.Registry.Presets[id] = preset
					}
				}
			}
			for id, inst := range ss.CharacterInstances {
				if inst.ArtworkPath != f.Path && inst.PortraitPath != f.Path {
					continue
				}
				if inst.ArtworkPath == f.Path {
					inst.ArtworkPath = next
				}
				if inst.PortraitPath == f.Path {
					inst.PortraitPath = next
				}
				ss.CharacterInstances[id] = inst
			}
		}
		if err := rewriteNativePresetArtwork(&ss.Ruleset, nativeArtwork); err != nil {
			return err
		}
	case "deleteFile":
		if fileType == "" {
			return fmt.Errorf("unknown file %q", req.Path)
		}
		recompile := ss.Ruleset.Files[req.Path].V04
		if err := deleteLibraryFile(ss, req.Path); err != nil {
			return err
		}
		if recompile {
			if err := ss.Ruleset.prepareRulesetExpressions(); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unknown library operation %q", req.Operation)
	}
	if err := validateLibrary(ss); err != nil {
		return err
	}
	if err := ValidateRulesetSnapshot(ss.Ruleset); err != nil {
		return err
	}
	if err := validateCampaignObstacleReferences(ss.Scenes, ss.Ruleset); err != nil {
		return err
	}
	if err := validateSessionCharacterState(ss); err != nil {
		return err
	}
	return nil
}

func (s *Server) libraryOperation(w http.ResponseWriter, r *http.Request) {
	var req libraryRequest
	if !decode(w, r, &req) {
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		if s.stopping {
			fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
			return
		}
		if req.ExpectedRegistryRevision != nil && *req.ExpectedRegistryRevision != ss.RegistryRevision || req.ExpectedCharacterRevision != nil && *req.ExpectedCharacterRevision != ss.CharacterRevision || req.ExpectedLibraryRevision != nil && *req.ExpectedLibraryRevision != ss.LibraryRevision {
			fail(w, http.StatusConflict, "Ревизия библиотеки изменилась")
			return
		}
		candidate := cloneLibrarySession(ss)
		if err := applyLibraryOperation(candidate, req); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		oldRuleset, oldCharacters, oldSources, oldAssets := ss.Ruleset, ss.CharacterInstances, ss.CharacterSources, ss.Assets
		oldDirs, oldUnknown, oldDirty, oldRegRev, oldCharRev, oldLibraryRev := ss.LibraryDirectories, ss.UnknownTOML, s.dirty, ss.RegistryRevision, ss.CharacterRevision, ss.LibraryRevision
		oldPacks := ss.AppearancePacks
		ss.Ruleset, ss.CharacterInstances, ss.CharacterSources = candidate.Ruleset, candidate.CharacterInstances, candidate.CharacterSources
		ss.LibraryDirectories, ss.UnknownTOML = candidate.LibraryDirectories, candidate.UnknownTOML
		ss.AppearancePacks = candidate.AppearancePacks
		if req.Operation == "deleteFile" {
			ss.Assets = cloneAssetRegistry(ss.Assets)
			refreshAssetOrphans(ss, time.Now())
		}
		registryChanged := !reflect.DeepEqual(oldRuleset, ss.Ruleset)
		characterChanged := !reflect.DeepEqual(oldCharacters, ss.CharacterInstances) || !reflect.DeepEqual(oldSources, ss.CharacterSources)
		if registryChanged {
			ss.RegistryRevision++
		}
		if characterChanged {
			ss.CharacterRevision++
		}
		ss.LibraryRevision++
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			ss.Ruleset, ss.CharacterInstances, ss.CharacterSources, ss.Assets = oldRuleset, oldCharacters, oldSources, oldAssets
			ss.LibraryDirectories, ss.UnknownTOML = oldDirs, oldUnknown
			ss.AppearancePacks = oldPacks
			ss.RegistryRevision, ss.CharacterRevision, ss.LibraryRevision = oldRegRev, oldCharRev, oldLibraryRev
			s.dirty = oldDirty
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		if registryChanged {
			s.publishRegistryChanged(ss)
		}
		if characterChanged && len(ss.effectLinks) != 0 {
			changed := map[string]bool{}
			for id, before := range oldCharacters {
				if len(before.TimedEffects) != len(ss.CharacterInstances[id].TimedEffects) {
					ss.trackTimedCharacter(id, time.Now())
					changed[id] = false
				}
			}
			if len(changed) != 0 {
				s.publishCharacterDisplayChanged(ss, changed)
			}
		}
		if registryChanged || characterChanged {
			s.refreshCharacterWatches(ss, nil, true)
		}
		reply(w, libraryTree(ss))
	})
}

func (s *Server) importUnknownTOML(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, defs.MaxDefinitionDocumentBytes)
	var req struct {
		Path   string `json:"path"`
		Source string `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "Invalid TOML request")
		return
	}
	if err := library.ValidateFilePath(req.Path); err != nil || !strings.EqualFold(path.Ext(req.Path), ".toml") {
		fail(w, http.StatusBadRequest, "Invalid TOML path")
		return
	}
	var parsed map[string]any
	if err := toml.Unmarshal([]byte(req.Source), &parsed); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if rulesource.HasRulesetV04Roots(parsed) {
		fail(w, http.StatusBadRequest, "Known TOML schema requires the definitions or character import endpoint")
		return
	}
	if fmt.Sprint(parsed["schema_version"]) == "1" {
		for _, key := range []string{"stats", "actions", "presets", "ruleset"} {
			if _, known := parsed[key]; known {
				fail(w, http.StatusBadRequest, "Known TOML schema requires the definitions or character import endpoint")
				return
			}
		}
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		candidate := cloneLibrarySession(ss)
		if candidate.UnknownTOML == nil {
			candidate.UnknownTOML = map[string]string{}
		}
		if _, exists := candidate.UnknownTOML[req.Path]; exists {
			fail(w, http.StatusConflict, "TOML file already exists")
			return
		}
		candidate.UnknownTOML[req.Path] = req.Source
		if err := validateLibrary(candidate); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		old := ss.UnknownTOML
		oldRevision := ss.LibraryRevision
		dirty := s.dirty
		ss.UnknownTOML = candidate.UnknownTOML
		ss.LibraryRevision++
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			ss.UnknownTOML = old
			ss.LibraryRevision = oldRevision
			s.dirty = dirty
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		reply(w, libraryTree(ss))
	})
}
