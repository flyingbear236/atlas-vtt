package server

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"planar/internal/library"
	"planar/internal/raster"
)

func coverPreset(value string, scene bool) bool {
	if value == "" {
		return true
	}
	num, ok := strings.CutPrefix(value, "preset:")
	n, err := strconv.Atoi(num)
	limit := 12
	if scene {
		limit = 18
	}
	return ok && err == nil && n >= 0 && n < limit && strconv.Itoa(n) == num
}

func validLobbyCover(ss *Session, current, next string, scene bool) bool {
	if coverPreset(next, scene) || next == current {
		return true
	}
	if ss.Assets[next].ID == "" {
		return false
	}
	for _, entry := range ss.MediaLibrary.Files {
		if entry.AssetID == next {
			return true
		}
	}
	return false
}

func (s *Server) updateCampaignCard(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Cover string }
	if !allowPlayerRequest(w, r) || !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > 80 {
		fail(w, 400, "Введите название кампании до 80 символов")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		if !validLobbyCover(ss, ss.Cover, req.Cover, false) {
			fail(w, 400, "Обложка не найдена в медиа кампании")
			return
		}
		before, cover, revision, dirty := ss.Name, ss.Cover, ss.CampaignRevision, s.dirty
		ss.Name, ss.Cover, ss.CampaignRevision, s.dirty = req.Name, req.Cover, revision+1, true
		if err := s.saveCampaignLocked(ss); err != nil {
			ss.Name, ss.Cover, ss.CampaignRevision, s.dirty = before, cover, revision, dirty
			fail(w, 500, "Ошибка сохранения")
			return
		}
		s.publishCampaign(ss)
		reply(w, map[string]string{"name": ss.Name, "cover": ss.Cover})
	})
}

func (s *Server) uploadLobbyCover(w http.ResponseWriter, r *http.Request) {
	if playerOriginProtection.Check(r) != nil {
		fail(w, 403, "Недопустимый запрос")
		return
	}
	s.mu.Lock()
	ss, member := s.auth(r)
	allowed := memberIsGM(member)
	s.mu.Unlock()
	if !allowed {
		fail(w, 403, "Нужны права ведущего")
		return
	}
	select {
	case s.imageJobs <- struct{}{}:
		defer func() { <-s.imageJobs }()
	default:
		fail(w, 429, "Другая загрузка изображений уже выполняется")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		fail(w, 400, "Выберите файл изображения")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "cover" || !mediaImageExtension(part.FileName()) || library.ValidatePath(part.FileName()) != nil {
		fail(w, 400, "Поддерживаются PNG, JPEG, WebP, GIF, AVIF и BMP до 16 МБ")
		return
	}
	job := mediaImportJob{server: s, ctx: r.Context(), prepared: map[string]raster.Asset{}}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for assetID := range job.prepared {
			s.discardPreparedAssetLocked(assetID)
		}
	}()
	job.addImage(part.FileName(), part)
	if len(job.items) != 1 {
		message := "Не удалось загрузить обложку"
		if len(job.result.Issues) > 0 {
			message = job.result.Issues[0].Message
		}
		fail(w, 400, message)
		return
	}
	item := job.items[0]
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		current, member := s.auth(r)
		if current != ss || !memberIsGM(member) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		next := cloneCampaignMedia(ss.MediaLibrary)
		ns, err := newMediaNamespace(next)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		const folder = "Обложки"
		for path, entry := range next.Files {
			if entry.AssetID == item.asset.ID && mediaUnder(path, folder) {
				reply(w, map[string]string{"cover": item.asset.ID})
				return
			}
		}
		dest := ""
		if !ns.hasDir(folder) && len(next.Directories) < maxLibraryDirectories && ns.addDir(folder) == nil {
			next.Directories = append(next.Directories, folder)
		}
		if ns.hasDir(folder) {
			dest = folder
		}
		if _, err := ns.addFile(&next, mediaJoin(dest, item.path), CampaignMediaEntry{item.asset.ID, time.Now().Unix()}, true); err != nil {
			fail(w, 409, err.Error())
			return
		}
		if err := s.commitCampaignMedia(ss, next, job.prepared); err != nil {
			fail(w, 500, "Ошибка сохранения обложки")
			return
		}
		reply(w, map[string]string{"cover": item.asset.ID})
	})
}

func (s *Server) coverAccess(r *http.Request, ss *Session) (*Member, bool) {
	if ss == nil {
		return nil, false
	}
	if _, member := s.authorizeSession(r, ss); member != nil {
		return member, true
	}
	if account := s.playerFromCookie(r); account != nil {
		if member := account.member(ss, account.Members[ss.ID]); member != nil {
			return member, true
		}
		if account.Admin && r.URL.Query().Get("scene") == "" {
			return nil, true
		}
	}
	token := r.URL.Query().Get("invite")
	_, invited := ss.playerInvitation(token, time.Now().Unix())
	return nil, (invited || token != "" && token == ss.Invite) && r.URL.Query().Get("scene") == ""
}

func (s *Server) lobbyCoverImage(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session")
	if s.hub != nil && s.actor == nil {
		if _, ok := s.hub.accessServer().coverAccess(r, s.hub.accessHead(sessionID)); !ok {
			fail(w, 404, "Обложка не найдена")
			return
		}
		a, err := s.hub.acquire(sessionID)
		if err != nil {
			fail(w, 404, "Обложка не найдена")
			return
		}
		defer a.release()
		a.local.lobbyCoverImage(w, r)
		return
	}
	var asset raster.Asset
	s.mu.Lock()
	if ss := s.sessions[sessionID]; ss != nil {
		if member, ok := s.coverAccess(r, ss); ok {
			value := ss.Cover
			if sceneID := r.URL.Query().Get("scene"); sceneID != "" {
				if scene := ss.Scenes[sceneID]; sceneVisible(scene, member) {
					value = scene.Cover
				} else {
					value = ""
				}
			}
			if value != "" && value == r.URL.Query().Get("v") {
				asset = ss.Assets[value]
			}
		}
	}
	s.mu.Unlock()
	if asset.ID == "" {
		fail(w, 404, "Обложка не найдена")
		return
	}
	part := "media-view.png"
	if r.URL.Query().Get("size") == "thumb" {
		part = "media-thumb.png"
	}
	if err := s.ensureUniversalPart(r.Context(), asset, part); err != nil {
		fail(w, 404, "Обложка не найдена")
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeFile(w, r, filepath.Join(s.root, "assets", asset.ID, universalPartName(asset, part)))
}
