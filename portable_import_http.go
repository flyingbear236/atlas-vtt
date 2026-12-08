package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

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
	var opts portableImportOptions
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
		changes, obstacleErr := planPortableObstacles(ss, archive.Obstacles, snapshot.Ruleset)
		for _, change := range changes {
			snapshot.Preview.ObstacleScenes = append(snapshot.Preview.ObstacleScenes, archive.Obstacles.Scenes[change.id].Name)
		}
		if opts.Mode == "replace" {
			snapshot.Preview.ReplacementImpact = planRulesetImpact(ss, snapshot.Ruleset, snapshot.RemovedCharacters, snapshot.RemovedOverlays, archive.Draft)
		}
		s.mu.Unlock()
		if obstacleErr != nil {
			if apply {
				fail(w, http.StatusConflict, obstacleErr.Error())
				return
			}
			snapshot.Preview.Errors = append(snapshot.Preview.Errors, portableImportIssue{File: portableObstacleFile, Message: obstacleErr.Error()})
		}
		if apply && opts.Mode == "replace" && !snapshot.Preview.ReplacementImpact.confirmed(r.FormValue("impactDigest")) {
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
	prepared := map[string]Asset{}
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
			if opts.Media[name] == "keep" || equalImportedMedia(r.Context(), s.root, entry, base.Assets[oldID]) {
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
	s.mu.Lock()
	live, actor := s.auth(r)
	if live != ss || !memberIsGM(actor) || s.stopping || ss.RegistryRevision != regRev || ss.CharacterRevision != charRev || ss.CampaignRevision != campaignRev || ss.LibraryRevision != libRev {
		s.mu.Unlock()
		fail(w, http.StatusConflict, "Состояние кампании изменилось: повторите preview")
		return
	}
	var impact *rulesetReplacementImpact
	obstacleChanges, err := planPortableObstacles(ss, archive.Obstacles, next.Ruleset)
	if err != nil {
		s.mu.Unlock()
		fail(w, http.StatusConflict, err.Error())
		return
	}
	if opts.Mode == "replace" {
		impact = planRulesetImpact(ss, next.Ruleset, next.RemovedCharacters, next.RemovedOverlays, archive.Draft)
		if !impact.confirmed(r.FormValue("impactDigest")) {
			s.mu.Unlock()
			fail(w, http.StatusConflict, "Последствия замены изменились: повторите проверку")
			return
		}
	}
	oldMedia := ss.MediaLibrary
	// Add imported originals to the live catalog without discarding changes made
	// during the preview. Logical ruleset paths remain independent.
	for _, name := range names {
		if aid := preparedPaths[name]; aid != "" {
			if err := addUnsortedMedia(ss, prepared[aid], filepath.Base(name)); err != nil {
				ss.MediaLibrary = oldMedia
				s.mu.Unlock()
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
	ss.RegistryRevision++
	ss.CharacterRevision++
	ss.LibraryRevision++
	refreshAssetOrphans(ss, time.Now())
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		rollbackObstacles()
		rollbackScenes()
		ss.Ruleset, ss.CharacterInstances, ss.CharacterSources, ss.Assets = oldRuleset, oldChars, oldSources, oldAssets
		ss.ResourceOverlays = oldOverlays
		ss.CombatSettings = oldCombatSettings
		ss.MediaLibrary = oldMedia
		ss.UnknownTOML, ss.LibraryDirectories = oldUnknown, oldDirs
		ss.RegistryRevision, ss.CharacterRevision, ss.LibraryRevision, s.dirty = oldReg, oldChar, oldLibrary, oldDirty
		s.mu.Unlock()
		fail(w, http.StatusInternalServerError, "Ошибка сохранения импорта: "+err.Error())
		return
	}
	ss.rebuildTimedRecipients(time.Now())
	committed = true
	if oldMedia.Revision != ss.MediaLibrary.Revision {
		s.publishMediaRevision(ss)
	}
	commitScenes(s)
	commitObstacles(s)
	s.publishRegistryChanged(ss)
	s.refreshCharacterWatches(ss, nil, true)
	newReg, newChar := ss.RegistryRevision, ss.CharacterRevision
	s.mu.Unlock()
	reply(w, map[string]any{
		"registryRevision": newReg, "characterRevision": newChar,
		"importedCharacters": len(next.Preview.AddedCharacters), "replacedFiles": len(next.Preview.ReplacedFiles),
		"executionDiagnostic": next.Ruleset.executionDiagnostic(),
	})
}

func preparePortableImportMedia(ctx context.Context, root string, f *zip.File) (Asset, error) {
	r, err := f.Open()
	if err != nil {
		return Asset{}, err
	}
	defer r.Close()
	switch strings.ToLower(filepath.Ext(f.Name)) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return prepareCampaignMediaReader(ctx, root, io.LimitReader(r, int64(maxPortableImportImage)+1))
	}
	return Asset{}, fmt.Errorf("unsupported media format %q", f.Name)
}
