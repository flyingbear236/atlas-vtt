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

// snapshotPortableExport is called under s.mu. It captures mechanical state
// and media metadata; the ZIP writer reads the image bytes separately.
func snapshotPortableExport(session *Session) portableExportSnapshot {
	copy := Session{
		Ruleset:            cloneRulesetSnapshot(session.Ruleset),
		CharacterInstances: make(map[string]CharacterInstance),
		CharacterSources:   make(map[string]CharacterTOMLSource),
		MediaLibrary:       cloneCampaignMedia(session.MediaLibrary),
		LibraryDirectories: append([]string(nil), session.LibraryDirectories...),
		UnknownTOML:        maps.Clone(session.UnknownTOML),
		AppearancePacks:    maps.Clone(session.AppearancePacks),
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
	for name, source := range ss.AppearancePacks {
		if _, exists := files[name]; exists {
			return nil, plan, fmt.Errorf("archive path collision %q", name)
		}
		files[name] = []byte(source)
	}
	return files, plan, nil
}

// Keep the media catalog in a standalone ZIP understood by the media importer.
// Its paths are independent from the ruleset files in the surrounding ZIP.
const portableCampaignMediaArchive = "atlas-media-library.zip"

func portableCampaignMediaName(files map[string]string, dirs []string) string {
	roots := make(map[string]bool, len(files)+len(dirs))
	for key := range files {
		root, _, _ := strings.Cut(key, "/")
		roots[root] = true
	}
	for _, dir := range dirs {
		root, _, _ := strings.Cut(dir, "/")
		roots[library.Key(root)] = true
	}
	name := portableCampaignMediaArchive
	for index := 2; roots[library.Key(name)]; index++ {
		name = fmt.Sprintf("atlas-media-library-%d.zip", index)
	}
	return name
}

func writePortableCampaignMedia(ctx context.Context, w io.Writer, root string, catalog CampaignMedia, assets map[string]raster.Asset) (err error) {
	zw := zip.NewWriter(w)
	defer func() {
		closeErr := zw.Close()
		if err == nil {
			err = closeErr
		}
	}()
	dirs := slices.Sorted(slices.Values(catalog.Directories))
	for _, dir := range slices.Compact(dirs) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := zw.Create(dir + "/"); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(catalog.Files)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		asset := assets[catalog.Files[name].AssetID]
		if err := writePortableCampaignImage(ctx, zw, root, name, asset); err != nil {
			return fmt.Errorf("медиатека, %q: %w", name, err)
		}
	}
	return nil
}

func writePortableCampaignImage(ctx context.Context, zw *zip.Writer, root, name string, asset raster.Asset) error {
	source, err := portable.SceneMediaSourcePath(root, asset)
	if err != nil {
		return err
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > raster.UploadLimit {
		return fmt.Errorf("недопустимый размер или тип файла")
	}
	entry, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, raster.NewContextReader(ctx, f))
	return err
}

type portableZipWriter struct {
	dst       io.Writer
	remaining int64
}

func (w *portableZipWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, fmt.Errorf("ZIP с медиатекой превышает лимит в 512 МиБ")
	}
	n, err := w.dst.Write(p)
	w.remaining -= int64(n)
	return n, err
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
	catalog := snapshot.Session.MediaLibrary
	includeCatalog := includeMedia && (len(catalog.Files) != 0 || len(catalog.Directories) != 0)
	if includeCatalog {
		if _, err := newMediaNamespace(catalog); err != nil {
			return err
		}
		if len(catalog.Files)+len(catalog.Directories) > maxMediaImportEntries {
			return fmt.Errorf("медиатека превышает лимит ZIP в %d записей", maxMediaImportEntries)
		}
		entries++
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
	if includeCatalog {
		w = &portableZipWriter{dst: w, remaining: maxPortableImportCompressed}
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
	if includeCatalog {
		name := portableCampaignMediaName(seenPaths, plan.Directories)
		entry, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		return writePortableCampaignMedia(ctx, entry, root, catalog, snapshot.Assets)
	}
	return nil
}

// exportPortablePackage captures the mechanical state briefly under the lock,
// then builds and serves the archive without blocking game commands.
func (s *Server) exportPortablePackage(w http.ResponseWriter, r *http.Request) {
	var pinned bool
	if s.hub != nil {
		select {
		case s.hub.exportJobs <- struct{}{}:
			defer func() { <-s.hub.exportJobs }()
		default:
			http.Error(w, "export busy", http.StatusTooManyRequests)
			return
		}
		s.hub.exports.RLock()
		pinned = true
		defer func() {
			if pinned {
				s.hub.exports.RUnlock()
			}
		}()
	}
	var snapshot portableExportSnapshot
	var allowed bool
	s.owned(func() {
		session, member := s.auth(r)
		allowed = !s.stopping && memberIsGM(member)
		if !allowed {
			return
		}
		snapshot = snapshotPortableExport(session)
		if r.URL.Query().Get("includeObstacles") == "true" {
			snapshot.Obstacles = snapshotPortableObstacles(session)
		}
	})
	if !allowed {
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return
	}
	includeMedia := r.URL.Query().Get("includeMedia") != "false"
	file, err := os.CreateTemp(s.root, "atlas-export-*.zip")
	if err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось создать временный архив")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	if err := ExportPortablePackage(ctx, snapshot, s.root, includeMedia, file); err != nil {
		fail(w, http.StatusConflict, fmt.Sprintf("Ошибка экспорта: %v", err))
		return
	}
	if pinned {
		s.hub.exports.RUnlock()
		pinned = false
	}
	if _, err := file.Seek(0, 0); err != nil {
		fail(w, http.StatusInternalServerError, "Не удалось прочитать архив")
		return
	}
	s.owned(func() { _, member := s.auth(r); allowed = !s.stopping && memberIsGM(member) })
	if !allowed {
		fail(w, http.StatusForbidden, "Нужны права ведущего")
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
