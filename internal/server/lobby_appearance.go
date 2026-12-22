package server

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"planar/internal/appearance"
)

// Protected by s.mu and bounded to the last compiled studio catalog.
type appearancePreview struct {
	campaign string
	catalog  *appearance.Catalog
}

type appearanceStudioConfig struct {
	Extra []json.RawMessage `json:"extra,omitempty"`
	Off   []string          `json:"off,omitempty"`
}

func readStudioConfig(w http.ResponseWriter, r *http.Request, request any, config *appearanceStudioConfig) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(request); err != nil || decoder.Decode(new(any)) != io.EOF ||
		len(config.Extra) > 24 || len(config.Off) > 48 {
		fail(w, 400, "Выберите до 24 пакетов внешности суммарным размером до 4 МБ")
		return false
	}
	return true
}

func (s *Server) lobbyAdmin(r *http.Request) bool {
	account := s.playerFromCookie(r)
	return account != nil && account.Admin
}

func (s *Server) lobbyAppearanceSession(r *http.Request) *Session {
	ss, member := s.auth(r)
	if memberIsGM(member) {
		return ss
	}
	if s.lobbyAdmin(r) {
		return s.sessions[r.URL.Query().Get("session")]
	}
	return nil
}

func (s *Server) campaignLooks(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ss := s.lobbyAppearanceSession(r)
	var stored json.RawMessage
	if ss != nil {
		stored = ss.LobbyAppearance
	}
	s.mu.Unlock()
	if ss == nil {
		fail(w, 403, "Внешности кампании доступны ведущему и администратору")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		if len(stored) == 0 {
			stored = json.RawMessage("{}")
		}
		reply(w, stored)
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" || playerOriginProtection.Check(r) != nil {
		fail(w, 403, "Недопустимый запрос")
		return
	}
	var req struct {
		appearanceStudioConfig
		Preview  string         `json:"preview,omitempty"`
		Revision string         `json:"revision,omitempty"`
		Params   map[string]any `json:"params,omitempty"`
		Seed     string         `json:"seed,omitempty"`
	}
	if !readStudioConfig(w, r, &req, &req.appearanceStudioConfig) {
		return
	}
	catalog, err := loadAppearance()
	if err != nil {
		fail(w, 500, "Каталог внешности недоступен")
		return
	}
	if req.Preview == "record" {
		s.mu.Lock()
		preview := s.looksPreview
		s.mu.Unlock()
		if req.Revision != catalog.Revision {
			if preview.campaign != ss.ID || preview.catalog == nil || preview.catalog.Revision != req.Revision {
				fail(w, http.StatusConflict, "Каталог предпросмотра истёк")
				return
			}
			catalog = preview.catalog
		}
		record, err := catalog.Generate(req.Params, req.Seed)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, record)
		return
	}
	compiled, err := catalog.Studio(req.Extra, req.Off)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if req.Preview == "catalog" {
		if compiled != catalog {
			s.mu.Lock()
			s.looksPreview = appearancePreview{campaign: ss.ID, catalog: compiled}
			s.mu.Unlock()
		}
		reply(w, map[string]any{"revision": compiled.Revision, "catalog": json.RawMessage(compiled.JSON)})
		return
	}
	if req.Preview != "" {
		fail(w, 400, "Неизвестный режим предпросмотра")
		return
	}
	next, err := json.Marshal(req.appearanceStudioConfig)
	if err != nil {
		fail(w, 400, "Некорректный пакет внешности")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		if s.lobbyAppearanceSession(r) != ss {
			fail(w, 403, "Доступ к кампании изменился")
			return
		}
		before, dirty := ss.LobbyAppearance, s.dirty
		ss.LobbyAppearance, s.dirty = next, true
		if err := s.saveCampaignLocked(ss); err != nil {
			ss.LobbyAppearance, s.dirty = before, dirty
			fail(w, 500, "Ошибка сохранения")
			return
		}
		reply(w, map[string]bool{"saved": true})
	})
}

func (s *Server) validateLooks(w http.ResponseWriter, r *http.Request) {
	if !allowPlayerRequest(w, r) {
		return
	}
	s.mu.Lock()
	allowed := s.playerFromCookie(r).canCreateCampaigns()
	s.mu.Unlock()
	if !allowed {
		fail(w, 403, "Загрузка внешностей доступна при создании кампании")
		return
	}
	var req appearanceStudioConfig
	if !readStudioConfig(w, r, &req, &req) {
		return
	}
	catalog, err := loadAppearance()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	if _, err := catalog.Studio(req.Extra, req.Off); err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, map[string]bool{"valid": true})
}
