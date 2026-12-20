package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"planar/internal/portable"
	"planar/internal/raster"
)

func (s *Server) exportSnapshotHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	mode := SnapshotMode(q.Get("mode"))
	if _, err := mode.rowKinds(); err != nil || s.hub == nil {
		fail(w, 400, "Неизвестный формат кампании")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=atlas-"+string(mode)+".zip")
	err := s.hub.exportCampaignSnapshot(r, mode, q.Get("profile"), w)
	if err == nil || r.Context().Err() != nil {
		return
	}
	w.Header().Del("Content-Disposition")
	w.Header().Del("Content-Type")
	switch {
	case errors.Is(err, errSnapshotDenied):
		fail(w, 403, "Нужны права ведущего")
	case errors.Is(err, errCampaignBusy):
		fail(w, 429, "Сервер занят. Повторите экспорт позже.")
	case errors.Is(err, errSnapshotLimit):
		fail(w, 413, "Кампания слишком велика для ZIP.")
	default:
		fail(w, 500, "Не удалось собрать кампанию. Проверьте доступность файлов медиатеки.")
	}
}

func (s *Server) importSnapshotHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.hub == nil || playerOriginProtection.Check(r) != nil || !s.hub.accessServer().playerFromCookie(r).canCreateCampaigns() {
		fail(w, 403, "Нет права создавать кампании")
		return
	}
	if r.Header.Get("Content-Type") != "application/zip" {
		fail(w, 415, "Выберите ZIP кампании")
		return
	}
	if !s.hub.importBusy.CompareAndSwap(false, true) {
		fail(w, 429, "Другой импорт ещё выполняется")
		return
	}
	defer s.hub.importBusy.Store(false)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	file, err := os.CreateTemp("", "atlas-import-*.zip")
	if err != nil {
		fail(w, 500, "Не удалось принять ZIP")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	h := sha256.New()
	const maxZIP = snapshotDataLimit + portable.MaxMediaBytes + (64 << 20)
	stopRead := context.AfterFunc(ctx, func() { _ = r.Body.Close() })
	n, err := io.Copy(io.MultiWriter(file, h), raster.NewContextReader(ctx, http.MaxBytesReader(w, r.Body, maxZIP)))
	stopRead()
	if err != nil {
		fail(w, 413, "Не удалось загрузить ZIP. Проверьте размер файла.")
		return
	}
	digest := hex.EncodeToString(h.Sum(nil))
	apply := strings.HasSuffix(r.URL.Path, "/apply")
	if apply && r.URL.Query().Get("digest") != digest {
		fail(w, 409, "Файл изменился. Проверьте его снова.")
		return
	}
	a, err := openSnapshot(ctx, file, n)
	if errors.Is(err, errSnapshotLimit) {
		fail(w, 413, "Архив превышает лимит импорта")
		return
	}
	if err != nil {
		fail(w, 400, "Нужен целый ZIP кампании ATLAS. Архив библиотеки загружается в библиотеке.")
		return
	}
	ss, err := a.readSession()
	if err != nil {
		fail(w, 400, "Не удалось прочитать данные кампании")
		return
	}
	gm := id()
	stage := &fogStore{}
	if apply {
		stage.dir, err = os.MkdirTemp(s.root, ".snapshot-*")
		if err != nil {
			fail(w, 500, "Не удалось создать временную папку")
			return
		}
		defer os.RemoveAll(stage.dir)
	}
	keys, err := a.restoreFog(ss, stage)
	if err != nil {
		fail(w, 400, "Некорректный состав ZIP или данные тумана войны")
		return
	}
	committed := false
	if apply && len(a.media) > 0 {
		select {
		case s.imageJobs <- struct{}{}:
			defer func() { <-s.imageJobs }()
		default:
			fail(w, 429, "Обрабатывается другое изображение. Повторите импорт позже.")
			return
		}
		prepared := map[string]bool{}
		defer func() {
			if !committed {
				cleaner := Server{hub: s.hub, database: s.database, root: s.root}
				for key := range prepared {
					cleaner.discardPreparedAssetLocked(key)
				}
			}
		}()
		if err := a.prepareMedia(s, ss, prepared); err != nil {
			fail(w, 400, "Не удалось обработать изображения кампании. Проверьте файлы и доступность libvips.")
			return
		}
	}
	if err := a.initialize(ss, gm); err != nil {
		fail(w, 400, "Кампания не прошла проверку данных")
		return
	}
	name := ss.Name
	const suffix = " (копия)"
	if len(name) > 120-len(suffix) {
		name = strings.ToValidUTF8(name[:120-len(suffix)], "")
	}
	ss.Name = name + suffix
	if !apply {
		tokens := 0
		for _, sc := range ss.Scenes {
			tokens += len(sc.Tokens)
		}
		reply(w, map[string]any{"digest": digest, "mode": a.m.Mode, "name": ss.Name, "scenes": len(ss.Scenes), "tokens": tokens, "characters": len(ss.CharacterInstances), "media": len(a.media), "pendingActions": len(ss.PendingActions)})
		return
	}
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		ss.Name = name
	}
	if len(ss.Name) > 120 {
		fail(w, 400, "Сократите название кампании до 120 байт")
		return
	}
	result := campaignAccess{Session: ss.ID, Name: ss.Name, Member: gm, CanDelete: true}
	if !s.hub.runControl(controlCall{done: make(chan any, 1), run: func() {
		owner := s.playerFromCookie(r)
		if !owner.canCreateCampaigns() {
			err = errSnapshotDenied
			return
		}
		if err = ctx.Err(); err == nil {
			err = s.publishSnapshot(ss, gm, owner, stage, keys, a.history)
		}
	}}) {
		fail(w, 503, "Сервер занят")
		return
	}
	if err == errSnapshotDenied {
		fail(w, 403, "Нет права создавать кампании")
		return
	}
	if err != nil {
		fail(w, 500, "Не удалось сохранить копию кампании")
		return
	}
	committed = true
	reply(w, result)
}
