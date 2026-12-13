package server

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/library"
	"planar/internal/portable"
	"planar/internal/raster"
)

type portableExportSnapshot struct {
	Session   Session
	Assets    map[string]raster.Asset
	Obstacles portableObstacleGeometry
}

// snapshotPortableExport is called under s.mu. It captures only the portable
// mechanical state, never scenes, tokens, roll history or raw image bytes.
func snapshotPortableExport(session *Session) portableExportSnapshot {
	copy := Session{
		Ruleset:            cloneRulesetSnapshot(session.Ruleset),
		CharacterInstances: make(map[string]CharacterInstance),
		CharacterSources:   make(map[string]CharacterTOMLSource),
		LibraryDirectories: append([]string(nil), session.LibraryDirectories...),
		UnknownTOML:        maps.Clone(session.UnknownTOML),
	}
	for id, instance := range session.CharacterInstances {
		if instance.Persistent {
			copy.CharacterInstances[id] = cloneCharacterInstance(instance)
			if origin, ok := session.CharacterSources[id]; ok {
				copy.CharacterSources[id] = origin
			}
		}
	}
	assets := maps.Clone(session.Assets)
	return portableExportSnapshot{Session: copy, Assets: assets}
}

// resolvePortableMediaPaths operates on the export-only snapshot. It never
// changes the campaign. An unmapped legacy asset gets a stable .png path.
func resolvePortableMediaPaths(s *portableExportSnapshot) error {
	if s.Session.Ruleset.Media == nil {
		s.Session.Ruleset.Media = map[string]string{}
	}
	media := s.Session.Ruleset.Media
	mapped := make(map[string]bool, len(media))
	for name, id := range media {
		if err := validateRulesetMediaPath(name); err != nil {
			return err
		}
		mapped[id] = true
	}
	ensure := func(id string) error {
		if id == "" || mapped[id] {
			return nil
		}
		if err := defs.ValidateID(id); err != nil {
			return fmt.Errorf("artwork asset ID: %w", err)
		}
		name := "character-artwork-" + id + ".png"
		if err := validateRulesetMediaPath(name); err != nil {
			return err
		}
		if existing, ok := media[name]; ok && existing != id {
			for index := 2; ; index++ {
				candidate := fmt.Sprintf("character-artwork-%s-%d.png", id, index)
				if _, occupied := media[candidate]; !occupied {
					name = candidate
					break
				}
			}
		}
		media[name] = id
		mapped[id] = true
		return nil
	}
	for _, instance := range s.Session.CharacterInstances {
		if err := ensure(instance.PortraitAssetID); err != nil {
			return err
		}
		if instance.AvatarAssetID != nil && *instance.AvatarAssetID != "" {
			if err := ensure(*instance.AvatarAssetID); err != nil {
				return err
			}
		}
	}
	if len(media) > maxRulesetMediaEntries {
		return fmt.Errorf("portable media mappings exceed %d entries", maxRulesetMediaEntries)
	}
	return nil
}

// portableExportFiles produces only small TOML bytes. No image bytes are
// buffered, and no session mutex is held while building them.
func portableExportFiles(snapshot *portableExportSnapshot, includeMedia bool) (map[string][]byte, portable.ExportPlan, error) {
	ss := &snapshot.Session
	if err := resolvePortableMediaPaths(snapshot); err != nil {
		return nil, portable.ExportPlan{}, err
	}
	if _, err := MergeDefinitionRegistries(sessionRegistries(ss)); err != nil {
		return nil, portable.ExportPlan{}, err
	}
	if err := validateLibrary(ss); err != nil {
		return nil, portable.ExportPlan{}, err
	}
	files := map[string][]byte{}
	plan := portable.ExportPlan{MediaFiles: []string{}, Directories: append([]string(nil), ss.LibraryDirectories...)}
	original, err := RulesetSnapshotWithSources(ss.Ruleset)
	if err != nil {
		return nil, plan, err
	}
	names := make([]string, 0, len(original.Files))
	for name := range original.Files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		content, err := RenderRulesetFileTOML(original, name)
		if err != nil {
			return nil, plan, fmt.Errorf("ruleset/%s: %w", name, err)
		}
		p := name
		files[p] = []byte(content)
	}
	used := make(map[string]string, len(ss.CharacterInstances))
	// Reserve imported paths first: generated filenames must not claim them,
	// regardless of the lexical order of character IDs.
	for _, id := range PortableCharacterIDs(ss.CharacterInstances) {
		if origin, ok := ss.CharacterSources[id]; ok && origin.FileName != "" {
			if err := validateCharacterSourceFileName(origin.FileName); err != nil {
				return nil, plan, err
			}
			key := library.Key(origin.FileName)
			if first := used[key]; first != "" {
				return nil, plan, fmt.Errorf("characters %q and %q share %q", first, id, origin.FileName)
			}
			used[key] = id
		}
	}
	var totalTOML int64
	for _, data := range files {
		totalTOML += int64(len(data))
	}
	if totalTOML > portable.MaxTOMLBytes {
		return nil, plan, fmt.Errorf("export TOML exceeds %d bytes", portable.MaxTOMLBytes)
	}
	for _, id := range PortableCharacterIDs(ss.CharacterInstances) {
		name := CharacterSourceFileName(ss, id)
		if err := validateCharacterSourceFileName(name); err != nil {
			return nil, plan, err
		}
		// Imported paths were reserved. Generated paths are stable unless
		// explicitly occupied by a user-provided filename.
		if used[library.Key(name)] != id {
			originalName := name
			for i := 2; used[library.Key(name)] != ""; i++ {
				name = strings.TrimSuffix(originalName, ".toml") + fmt.Sprintf("-%d.toml", i)
			}
			used[library.Key(name)] = id
		}
		data, err := CurrentCharacterTOML(ss, id)
		if err != nil {
			return nil, plan, fmt.Errorf("%s: %w", name, err)
		}
		totalTOML += int64(len(data))
		if totalTOML > portable.MaxTOMLBytes {
			return nil, plan, fmt.Errorf("export TOML exceeds %d bytes", portable.MaxTOMLBytes)
		}
		if _, exists := files[name]; exists {
			return nil, plan, fmt.Errorf("archive path collision %q", name)
		}
		files[name] = data
	}
	for name := range ss.Ruleset.Media {
		plan.MediaFiles = append(plan.MediaFiles, name)
	}
	slices.Sort(plan.MediaFiles)
	slices.Sort(plan.Directories)
	for name, source := range ss.UnknownTOML {
		if err := library.ValidateFilePath(name); err != nil {
			return nil, plan, err
		}
		if !strings.EqualFold(path.Ext(name), ".toml") {
			return nil, plan, fmt.Errorf("unknown file %q must be TOML", name)
		}
		p := name
		if _, exists := files[p]; exists {
			return nil, plan, fmt.Errorf("archive path collision %q", p)
		}
		files[p] = []byte(source)
		totalTOML += int64(len(source))
		if totalTOML > portable.MaxTOMLBytes {
			return nil, plan, fmt.Errorf("export TOML exceeds %d bytes", portable.MaxTOMLBytes)
		}
	}
	return files, plan, nil
}

// ExportPortablePackage is reusable by an HTTP handler or a future scheduled
// job. The session snapshot is captured elsewhere, and the zip is streamed to w.
func ExportPortablePackage(ctx context.Context, snapshot portableExportSnapshot, root string, includeMedia bool, w io.Writer) (err error) {
	files, plan, err := portableExportFiles(&snapshot, includeMedia)
	if err != nil {
		return err
	}
	if len(snapshot.Obstacles.Scenes) > 0 {
		data, err := encodePortableObstacles(snapshot.Obstacles)
		if err != nil {
			return err
		}
		files[portableObstacleFile] = data
	}
	entries := len(files) + len(plan.Directories)
	if includeMedia {
		entries += len(plan.MediaFiles)
	}
	if entries > maxPortableImportFiles {
		return fmt.Errorf("archive exceeds %d entries", maxPortableImportFiles)
	}
	if includeMedia {
		var total int64
		for _, name := range plan.MediaFiles {
			assetID := snapshot.Session.Ruleset.Media[name]
			// portableExportFiles resolves generated media only on its local
			// copy; it must also be visible to the ZIP writer.
			if assetID == "" {
				return fmt.Errorf("media mapping for %q is missing", name)
			}
			asset := snapshot.Assets[assetID]
			source, err := portable.MediaSourcePath(root, asset)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			info, err := os.Stat(source)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%s: not a regular file", name)
			}
			total += info.Size()
			if total > portable.MaxMediaBytes {
				return fmt.Errorf("media exceeds %d bytes", portable.MaxMediaBytes)
			}
		}
	}
	// ZIP extractors on Windows can alias names that differ only in case.
	seenPaths := map[string]string{}
	for p := range files {
		seenPaths[library.Key(p)] = p
	}
	for _, p := range plan.MediaFiles {
		key := library.Key(p)
		if first, ok := seenPaths[key]; ok {
			return fmt.Errorf("archive paths %q and %q conflict", first, p)
		}
		seenPaths[key] = p
	}
	if len(seenPaths) != len(files)+len(plan.MediaFiles) {
		return fmt.Errorf("archive contains case-insensitive duplicate paths")
	}
	for _, d := range plan.Directories {
		if e := library.ValidatePath(d); e != nil {
			return e
		}
		if first, exists := seenPaths[library.Key(d)]; exists {
			return fmt.Errorf("archive file %q conflicts with directory %q", first, d)
		}
		for parent := path.Dir(d); parent != "."; parent = path.Dir(parent) {
			if first, exists := seenPaths[library.Key(parent)]; exists {
				return fmt.Errorf("archive file %q conflicts with directory %q", first, parent)
			}
		}
	}
	for _, p := range seenPaths {
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			if first, exists := seenPaths[library.Key(parent)]; exists {
				return fmt.Errorf("archive file %q conflicts with directory %q", first, parent)
			}
		}
	}
	zw := zip.NewWriter(w)
	defer func() {
		closeErr := zw.Close()
		if err == nil {
			err = closeErr
		}
	}()
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, d := range plan.Directories {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := zw.Create(d + "/"); err != nil {
			return err
		}
	}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		method := uint16(zip.Deflate)
		if p == portableObstacleFile {
			method = zip.Store
		}
		entry, err := zw.CreateHeader(&zip.FileHeader{Name: p, Method: method})
		if err != nil {
			return err
		}
		if _, err := entry.Write(files[p]); err != nil {
			return err
		}
	}
	if !includeMedia {
		return nil
	}
	for _, p := range plan.MediaFiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := zw.Create(p)
		if err != nil {
			return err
		}
		if err := portable.WritePortableMedia(ctx, entry, root, p, snapshot.Assets[snapshot.Session.Ruleset.Media[p]]); err != nil {
			return fmt.Errorf("export media %q: %w", p, err)
		}
	}
	return nil
}

// exportPortablePackage captures the mechanical state briefly under the lock,
// then builds and serves the archive without blocking game commands.
func (s *Server) exportPortablePackage(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	session, member := s.auth(r)
	if !memberIsGM(member) {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return
	}
	snapshot := snapshotPortableExport(session)
	if r.URL.Query().Get("includeObstacles") == "true" {
		snapshot.Obstacles = snapshotPortableObstacles(session)
	}
	s.mu.Unlock()

	includeMedia := r.URL.Query().Get("includeMedia") != "false"
	file, err := os.CreateTemp(s.root, "atlas-export-*.zip")
	if err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось создать временный архив")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := ExportPortablePackage(r.Context(), snapshot, s.root, includeMedia, file); err != nil {
		fail(w, http.StatusConflict, fmt.Sprintf("Ошибка экспорта: %v", err))
		return
	}
	if _, err := file.Seek(0, 0); err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось прочитать архив")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="atlas-export.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "atlas-export.zip", time.Time{}, file)
}

// downloadCurrentDefinitionFile uses the same on-demand source-preserving
// renderer as the existing text-view API, but provides a download filename.
func (s *Server) downloadCurrentDefinitionFile(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	session, member := s.auth(r)
	if !memberIsGM(member) {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return
	}
	name := r.URL.Query().Get("name")
	var data string
	var err error
	data, err = RenderRulesetFileTOML(session.Ruleset, name)
	s.mu.Unlock()
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	if name == "" || strings.ContainsAny(name, "\\\r\n\"") {
		fail(w, http.StatusBadRequest, "Некорректное имя файла")
		return
	}
	filename := name
	w.Header().Set("Content-Type", "application/toml; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(data))
}
