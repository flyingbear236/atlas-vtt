package server

import (
	"encoding/json"
	"mime"
	"net/http"
)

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
		Extra []json.RawMessage `json:"extra,omitempty"`
		Off   []string          `json:"off,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || len(req.Extra) > 24 || len(req.Off) > 48 {
		fail(w, 400, "Выберите до 24 пакетов внешности суммарным размером до 4 МБ")
		return
	}
	catalog, err := loadAppearance()
	if err != nil {
		fail(w, 500, "Каталог внешности недоступен")
		return
	}
	if err := catalog.Studio(req.Extra, req.Off); err != nil {
		fail(w, 400, err.Error())
		return
	}
	next, err := json.Marshal(req)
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
