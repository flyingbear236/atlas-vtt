package main

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	playerCookieName  = "atlas_player"
	playerCookieTTL   = 90 * 24 * time.Hour
	browserSessionTTL = 24 * time.Hour
	invitationTTL     = 7 * 24 * time.Hour
	maxInvitations    = 32
	passwordRounds    = 600_000
)

type playerPassword struct {
	Salt string `json:"salt"`
	Hash string `json:"hash"`
}

type playerAccount struct {
	Name               string            `json:"name"`
	Password           playerPassword    `json:"password"`
	Version            string            `json:"version"`
	Admin              bool              `json:"admin,omitempty"`
	CanCreateCampaigns *bool             `json:"canCreateCampaigns,omitempty"`
	Members            map[string]string `json:"members"` // campaign ID -> member ID
}

type playerInvitation struct {
	Password           string `json:"password"`
	ExpiresAt          int64  `json:"expiresAt"`
	CanCreateCampaigns bool   `json:"canCreateCampaigns,omitempty"`
}

type playerAuthData struct {
	CookieKey string                    `json:"cookieKey"`
	Accounts  map[string]*playerAccount `json:"accounts"`
}

type playerAuth struct {
	playerAuthData
	byName       map[string]string
	passwordJobs chan struct{}
	setupCode    string
}

type campaignFile struct {
	Version              int                 `json:"version"`
	Sessions             map[string]*Session `json:"sessions"`
	Players              *playerAuthData     `json:"players"`
	PendingAssetRemovals map[string]bool     `json:"pendingAssetRemovals,omitempty"`
}

func (s *Server) readCampaigns(data []byte) error {
	var root struct{ Version json.RawMessage }
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	if root.Version == nil {
		return json.Unmarshal(data, &s.sessions)
	}
	var file campaignFile
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	if file.Version != 1 || file.Sessions == nil || file.Players == nil || file.Players.Accounts == nil || !validHex(file.Players.CookieKey, 32) {
		return errors.New("invalid campaign file version or player data")
	}
	for assetID := range file.PendingAssetRemovals {
		if !validHex(assetID, sha256.Size) {
			return errors.New("invalid pending asset removal")
		}
	}
	s.sessions = file.Sessions
	s.players.playerAuthData = *file.Players
	s.pendingAssetRemovals = file.PendingAssetRemovals
	return nil
}

func (s *Server) marshalCampaigns() ([]byte, error) {
	if len(s.players.Accounts) == 0 && len(s.pendingAssetRemovals) == 0 {
		return json.Marshal(s.sessions)
	}
	return json.Marshal(campaignFile{
		Version: 1, Sessions: s.sessions, Players: &s.players.playerAuthData,
		PendingAssetRemovals: s.pendingAssetRemovals,
	})
}

func (s *Server) initPlayerAuth() error {
	if s.players.Accounts == nil {
		s.players.playerAuthData = playerAuthData{CookieKey: id() + id(), Accounts: map[string]*playerAccount{}}
	}
	s.players.byName = make(map[string]string, len(s.players.Accounts))
	s.players.passwordJobs = make(chan struct{}, 2)
	linked := make(map[*Member]bool)
	accountCampaigns := make(map[string]bool)
	hasAdmin := false
	for accountID, account := range s.players.Accounts {
		if account == nil || !validHex(accountID, 16) || !validPlayerName(account.Name) ||
			!validHex(account.Version, 16) || !validHex(account.Password.Salt, 16) ||
			!validHex(account.Password.Hash, sha256.Size) || account.Members == nil {
			return errors.New("invalid player account")
		}
		name := strings.ToLower(account.Name)
		if s.players.byName[name] != "" {
			return errors.New("duplicate player name")
		}
		s.players.byName[name] = accountID
		hasAdmin = hasAdmin || account.Admin
		for campaignID, memberID := range account.Members {
			ss := s.sessions[campaignID]
			if ss == nil {
				return errors.New("invalid player campaign membership")
			}
			member := ss.Members[memberID]
			if member == nil || member.Name != account.Name || linked[member] {
				return errors.New("invalid player campaign membership")
			}
			linked[member] = true
			if !member.Revoked {
				accountCampaigns[campaignID] = true
			}
		}
	}
	for id, ss := range s.sessions {
		if ss != nil && len(ss.Keys) == 0 && !accountCampaigns[id] {
			return errors.New("campaign has no access keys or accounts")
		}
	}
	if !hasAdmin {
		s.players.setupCode = newInvitationPassword()
	}
	return nil
}

func validHex(value string, bytes int) bool {
	if len(value) != 2*bytes {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validPlayerName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.RuneCountInString(name) <= 80 &&
		strings.IndexFunc(name, unicode.IsControl) == -1
}

func validPlayerPassword(password string) bool {
	// Deliberately accept any nonempty password for now.
	return password != ""
}

func (account *playerAccount) canCreateCampaigns() bool {
	// Accounts saved before invitation permissions could all create campaigns.
	return account != nil && (account.Admin || account.CanCreateCampaigns == nil || *account.CanCreateCampaigns)
}

func hashPlayerPassword(password, salt string) playerPassword {
	hash, err := pbkdf2.Key(sha256.New, password, []byte(salt), passwordRounds, sha256.Size)
	if err != nil {
		panic(err) // The salt, iteration count and output length are fixed.
	}
	return playerPassword{Salt: salt, Hash: hex.EncodeToString(hash)}
}

func (s *Server) passwordJob(w http.ResponseWriter) bool {
	select {
	case s.players.passwordJobs <- struct{}{}:
		return true
	default:
		fail(w, http.StatusTooManyRequests, "Слишком много попыток входа. Попробуйте ещё раз чуть позже")
		return false
	}
}

func newInvitationPassword() string {
	var random [12]byte
	rand.Read(random[:])
	encoding := base32.NewEncoding("23456789ABCDEFGHJKLMNPQRSTUVWXYZ").WithPadding(base32.NoPadding)
	code := encoding.EncodeToString(random[:])
	return code[:5] + "-" + code[5:10] + "-" + code[10:15] + "-" + code[15:]
}

func (s *Server) playerSignature(value string) string {
	mac := hmac.New(sha256.New, []byte(s.players.CookieKey))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func setPlayerCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	origin, _ := url.Parse(r.Header.Get("Origin"))
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || (origin != nil && origin.Scheme == "https")
	http.SetCookie(w, &http.Cookie{
		Name: playerCookieName, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: maxAge,
	})
}

func (s *Server) issuePlayerCookie(w http.ResponseWriter, r *http.Request, id, version string, remember bool) {
	ttl, maxAge, prefix := browserSessionTTL, 0, "s"
	if remember {
		ttl, maxAge, prefix = playerCookieTTL, int(playerCookieTTL/time.Second), ""
	}
	expires := prefix + strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	value := id + "." + version + "." + expires
	setPlayerCookie(w, r, value+"."+s.playerSignature(value), maxAge)
}

// The caller holds s.mu while looking up the account and using its membership.
func (s *Server) playerFromCookie(r *http.Request) *playerAccount {
	account, _, _ := s.playerSession(r)
	return account
}

func (s *Server) playerSession(r *http.Request) (*playerAccount, bool, int64) {
	cookie, err := r.Cookie(playerCookieName)
	if err != nil || len(cookie.Value) > 160 {
		return nil, false, 0
	}
	accountID, rest, _ := strings.Cut(cookie.Value, ".")
	version, rest, _ := strings.Cut(rest, ".")
	expiry, signature, ok := strings.Cut(rest, ".")
	if !ok {
		return nil, false, 0
	}
	account := s.players.Accounts[accountID]
	if account == nil || account.Version != version {
		return nil, false, 0
	}
	expiry, browserSession := strings.CutPrefix(expiry, "s")
	expires, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil || expires <= time.Now().Unix() {
		return nil, false, 0
	}
	value := cookie.Value[:len(cookie.Value)-len(signature)-1]
	if !hmac.Equal([]byte(signature), []byte(s.playerSignature(value))) {
		return nil, false, 0
	}
	return account, !browserSession, expires
}

func (account *playerAccount) member(ss *Session, memberID string) *Member {
	if account == nil || ss == nil || memberID == "" || account.Members[ss.ID] != memberID {
		return nil
	}
	member := ss.Members[memberID]
	if member != nil && !member.Revoked {
		return member
	}
	return nil
}

func (s *Server) playerMember(r *http.Request, ss *Session, memberID string) *Member {
	return s.playerFromCookie(r).member(ss, memberID)
}

func webSocketOriginAllowed(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

type campaignAccess struct {
	Session   string `json:"session"`
	Name      string `json:"name"`
	Member    string `json:"member,omitempty"`
	CanDelete bool   `json:"canDelete,omitempty"`
}

type playerView struct {
	Name               string           `json:"name"`
	Admin              bool             `json:"admin"`
	CanCreateCampaigns bool             `json:"canCreateCampaigns"`
	Campaigns          []campaignAccess `json:"campaigns"`
	OtherCampaigns     []campaignAccess `json:"otherCampaigns,omitempty"`
}

func (s *Server) playerView(account *playerAccount) *playerView {
	if account == nil {
		return nil
	}
	result := &playerView{
		Name: account.Name, Admin: account.Admin, CanCreateCampaigns: account.canCreateCampaigns(),
		Campaigns: make([]campaignAccess, 0, len(account.Members)),
	}
	for id, memberID := range account.Members {
		ss := s.sessions[id]
		if member := account.member(ss, memberID); member != nil {
			result.Campaigns = append(result.Campaigns, campaignAccess{
				Session: id, Name: ss.Name, Member: memberID, CanDelete: account.Admin || memberIsGM(member),
			})
		}
	}
	if account.Admin {
		for id, ss := range s.sessions {
			if account.member(ss, account.Members[id]) == nil {
				result.OtherCampaigns = append(result.OtherCampaigns, campaignAccess{Session: id, Name: ss.Name, CanDelete: true})
			}
		}
		sortCampaigns(result.OtherCampaigns)
	}
	sortCampaigns(result.Campaigns)
	return result
}

func sortCampaigns(campaigns []campaignAccess) {
	sort.Slice(campaigns, func(i, j int) bool {
		a, b := campaigns[i], campaigns[j]
		if a.Name == b.Name {
			return a.Session < b.Session
		}
		return a.Name < b.Name
	})
}

var playerOriginProtection http.CrossOriginProtection

func allowPlayerRequest(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" || playerOriginProtection.Check(r) != nil {
		fail(w, http.StatusForbidden, "Недопустимый запрос авторизации")
		return false
	}
	return true
}

func (s *Server) registerPlayerRoutes(mux *http.ServeMux) {
	routes := map[string]http.HandlerFunc{
		"/api/auth/status":          s.playerStatus,
		"/api/auth/login":           s.playerLogin,
		"/api/auth/logout":          s.playerLogout,
		"/api/auth/credentials":     s.changePlayerCredentials,
		"/api/auth/invitation":      s.inspectPlayerInvitation,
		"/api/auth/accept":          s.acceptPlayerInvitation,
		"/api/auth/invitations":     s.managePlayerInvitations,
		"/api/auth/setup":           s.setupFirstAdmin,
		"/api/auth/admin":           s.manageAccounts,
		"/api/auth/delete-campaign": s.deleteCampaign,
	}
	for path, handler := range routes {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if allowPlayerRequest(w, r) {
				handler(w, r)
			}
		})
	}
}

func (s *Server) playerStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Legacy []struct{ Session, Key string }
	}
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	account := s.playerView(s.playerFromCookie(r))
	setupRequired := s.players.setupCode != ""
	hasAccounts := len(s.players.Accounts) > 0
	legacy := make([]campaignAccess, 0, min(len(req.Legacy), 12))
	for _, entry := range req.Legacy[:min(len(req.Legacy), 12)] {
		if ss := s.sessions[entry.Session]; ss != nil && entry.Key != "" {
			if member := ss.Members[ss.Keys[entry.Key]]; member != nil && !member.Revoked {
				legacy = append(legacy, campaignAccess{Session: ss.ID, Name: ss.Name, CanDelete: memberIsGM(member)})
			}
		}
	}
	s.mu.Unlock()
	reply(w, map[string]any{"account": account, "legacy": legacy, "setupRequired": setupRequired, "hasAccounts": hasAccounts})
}

const invalidCredentials = "Имя или пароль не совпадают"
const invalidInvitation = "Приглашение недействительно, уже использовано или истекло"

func (s *Server) playerLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name, Password string
		Remember       *bool
	}
	if !decode(w, r, &req) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Name))
	s.mu.Lock()
	accountID := s.players.byName[name]
	account := s.players.Accounts[accountID]
	var password playerPassword
	if account != nil {
		password = account.Password
	}
	s.mu.Unlock()
	if account == nil || !validPlayerPassword(req.Password) {
		fail(w, http.StatusUnauthorized, invalidCredentials)
		return
	}
	if !s.passwordJob(w) {
		return
	}
	actual := hashPlayerPassword(req.Password, password.Salt)
	<-s.players.passwordJobs

	s.mu.Lock()
	if s.players.byName[name] != accountID || account.Password != password || !hmac.Equal([]byte(actual.Hash), []byte(password.Hash)) {
		s.mu.Unlock()
		fail(w, http.StatusUnauthorized, invalidCredentials)
		return
	}
	version, view := account.Version, s.playerView(account)
	s.mu.Unlock()
	s.issuePlayerCookie(w, r, accountID, version, req.Remember == nil || *req.Remember)
	reply(w, view)
}

func (s *Server) playerLogout(w http.ResponseWriter, r *http.Request) {
	setPlayerCookie(w, r, "", -1)
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) changePlayerCredentials(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Password string }
	if !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validPlayerName(req.Name) {
		fail(w, http.StatusBadRequest, "Укажите имя до 80 символов")
		return
	}
	s.mu.Lock()
	account := s.playerFromCookie(r)
	s.mu.Unlock()
	if account == nil {
		fail(w, http.StatusUnauthorized, "Войдите снова, чтобы изменить данные")
		return
	}
	var password playerPassword
	if req.Password != "" {
		if !s.passwordJob(w) {
			return
		}
		password = hashPlayerPassword(req.Password, id())
		<-s.players.passwordJobs
	}

	s.mu.Lock()
	current, remember, _ := s.playerSession(r)
	if current != account {
		s.mu.Unlock()
		fail(w, http.StatusUnauthorized, "Войдите снова, чтобы изменить данные")
		return
	}
	if s.stopping {
		s.mu.Unlock()
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return
	}
	before := *account
	oldName, newName := strings.ToLower(before.Name), strings.ToLower(req.Name)
	accountID := s.players.byName[oldName]
	if owner := s.players.byName[newName]; owner != "" && owner != accountID {
		s.mu.Unlock()
		fail(w, http.StatusConflict, "Это имя уже занято")
		return
	}
	if before.Name != req.Name || req.Password != "" {
		account.Name, account.Version = req.Name, id()
		if req.Password != "" {
			account.Password = password
		}
		oldDirty := s.dirty
		for campaignID, memberID := range account.Members {
			s.sessions[campaignID].Members[memberID].Name = req.Name
		}
		s.dirty = true
		if err := s.saveLocked(); err != nil {
			for campaignID, memberID := range before.Members {
				s.sessions[campaignID].Members[memberID].Name = before.Name
			}
			*account, s.dirty = before, oldDirty
			s.mu.Unlock()
			fail(w, http.StatusInternalServerError, "Ошибка сохранения")
			return
		}
		delete(s.players.byName, oldName)
		s.players.byName[newName] = accountID
		s.disconnectAccount(account)
	}
	version, view := account.Version, s.playerView(account)
	s.mu.Unlock()
	s.issuePlayerCookie(w, r, accountID, version, remember)
	reply(w, view)
}

func (s *Server) disconnectAccount(account *playerAccount) {
	for p := range s.peers {
		if p.member.ID == account.Members[p.session] {
			p.conn.Close()
		}
	}
}

func (ss *Session) playerInvitation(token string, now int64) (playerInvitation, bool) {
	if ss == nil {
		return playerInvitation{}, false
	}
	invite, ok := ss.PlayerInvitations[token]
	return invite, ok && invite.ExpiresAt > now
}

func (s *Server) inspectPlayerInvitation(w http.ResponseWriter, r *http.Request) {
	var req struct{ Session, Invite string }
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	ss := s.sessions[req.Session]
	invite, ok := ss.playerInvitation(req.Invite, time.Now().Unix())
	var name string
	if ok {
		name = ss.Name
	}
	s.mu.Unlock()
	if !ok {
		fail(w, http.StatusForbidden, invalidInvitation)
		return
	}
	reply(w, map[string]string{"campaign": name, "password": invite.Password})
}

type managedInvitation struct {
	Token string `json:"token"`
	playerInvitation
}

func (s *Server) managePlayerInvitations(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Operation, Token   string
		CanCreateCampaigns bool
	}
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	ss, member := s.auth(r)
	admin := s.playerFromCookie(r)
	if admin != nil && admin.Admin {
		ss = s.sessions[r.URL.Query().Get("session")]
	} else if !memberIsGM(member) {
		ss = nil
	}
	if ss == nil {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Управление приглашениями доступно ведущему и администратору")
		return
	}
	now := time.Now().Unix()
	invitations := ss.PlayerInvitations
	if req.Operation != "list" {
		if s.stopping {
			s.mu.Unlock()
			fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
			return
		}
		invitations = make(map[string]playerInvitation, len(ss.PlayerInvitations)+1)
		for token, invite := range ss.PlayerInvitations {
			if invite.ExpiresAt > now {
				invitations[token] = invite
			}
		}
		switch req.Operation {
		case "create":
			if len(invitations) >= maxInvitations {
				s.mu.Unlock()
				fail(w, http.StatusConflict, "Слишком много активных приглашений. Отзовите одно из них")
				return
			}
			req.Token = id()
			invitations[req.Token] = playerInvitation{
				Password: newInvitationPassword(), ExpiresAt: now + int64(invitationTTL/time.Second),
				CanCreateCampaigns: req.CanCreateCampaigns,
			}
		case "rotate", "revoke", "campaignCreation":
			invite, ok := invitations[req.Token]
			if !ok {
				s.mu.Unlock()
				fail(w, http.StatusForbidden, invalidInvitation)
				return
			}
			switch req.Operation {
			case "rotate":
				invite.Password = newInvitationPassword()
				invitations[req.Token] = invite
			case "revoke":
				delete(invitations, req.Token)
			case "campaignCreation":
				invite.CanCreateCampaigns = req.CanCreateCampaigns
				invitations[req.Token] = invite
			}
		default:
			s.mu.Unlock()
			fail(w, http.StatusBadRequest, "Неизвестное действие с приглашением")
			return
		}
		before, oldDirty := ss.PlayerInvitations, s.dirty
		ss.PlayerInvitations, s.dirty = invitations, true
		if err := s.saveLocked(); err != nil {
			ss.PlayerInvitations, s.dirty = before, oldDirty
			s.mu.Unlock()
			fail(w, http.StatusInternalServerError, "Ошибка сохранения")
			return
		}
	}
	active := make([]managedInvitation, 0, len(invitations))
	for token, invite := range invitations {
		if invite.ExpiresAt > now {
			active = append(active, managedInvitation{Token: token, playerInvitation: invite})
		}
	}
	s.mu.Unlock()
	sort.Slice(active, func(i, j int) bool {
		if active[i].ExpiresAt == active[j].ExpiresAt {
			return active[i].Token < active[j].Token
		}
		return active[i].ExpiresAt > active[j].ExpiresAt
	})
	reply(w, map[string]any{"invitations": active, "selected": req.Token})
}

func (s *Server) acceptPlayerInvitation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Session, Invite, Name, Password string
		UseCookie                       bool
		Remember                        *bool
	}
	if !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	name := strings.ToLower(req.Name)
	if !req.UseCookie && (!validPlayerName(req.Name) || !validPlayerPassword(req.Password)) {
		fail(w, http.StatusBadRequest, "Укажите имя до 80 символов и действующий пароль")
		return
	}
	s.mu.Lock()
	ss := s.sessions[req.Session]
	invite, ok := ss.playerInvitation(req.Invite, time.Now().Unix())
	if !ok {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, invalidInvitation)
		return
	}
	accountID := s.players.byName[name]
	account := s.players.Accounts[accountID]
	remember := true
	var password playerPassword
	if req.UseCookie {
		account, remember, _ = s.playerSession(r)
		if account == nil {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, "Войдите снова, чтобы принять приглашение")
			return
		}
		accountID = s.players.byName[strings.ToLower(account.Name)]
	} else {
		if account == nil && subtle.ConstantTimeCompare([]byte(req.Password), []byte(invite.Password)) != 1 {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, invalidCredentials)
			return
		}
		if account != nil {
			password = account.Password
		}
		s.mu.Unlock()
		if !s.passwordJob(w) {
			return
		}
		salt := password.Salt
		if salt == "" {
			salt = id()
		}
		actual := hashPlayerPassword(req.Password, salt)
		<-s.players.passwordJobs
		s.mu.Lock()
		current, ok := ss.playerInvitation(req.Invite, time.Now().Unix())
		if s.sessions[req.Session] != ss || !ok || (account == nil && current.Password != invite.Password) {
			s.mu.Unlock()
			fail(w, http.StatusForbidden, invalidInvitation)
			return
		}
		if s.players.byName[name] != accountID || (account != nil && (account.Password != password || !hmac.Equal([]byte(actual.Hash), []byte(password.Hash)))) {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, invalidCredentials)
			return
		}
		password = actual
		invite = current
	}
	if s.stopping {
		s.mu.Unlock()
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return
	}
	if account != nil {
		if memberID := account.Members[ss.ID]; memberID != "" && account.member(ss, memberID) == nil {
			s.mu.Unlock()
			fail(w, http.StatusForbidden, "Доступ к этой кампании отозван. Обратитесь к администратору")
			return
		}
	}
	newAccount := account == nil
	if newAccount {
		accountID = id()
		account = &playerAccount{
			Name: req.Name, Password: password, Version: id(), Members: map[string]string{},
			CanCreateCampaigns: &invite.CanCreateCampaigns,
		}
		s.players.Accounts[accountID] = account
	}
	oldInvitations, oldRevision, oldDirty := ss.PlayerInvitations, ss.CampaignRevision, s.dirty
	var added *Member
	if account.Members[ss.ID] == "" {
		added = &Member{ID: id(), Name: account.Name, Role: "player"}
		account.Members[ss.ID] = added.ID
		ss.Members[added.ID] = added
		ss.CampaignRevision++
	}
	ss.PlayerInvitations = maps.Clone(oldInvitations)
	delete(ss.PlayerInvitations, req.Invite)
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		if added != nil {
			delete(ss.Members, added.ID)
			delete(account.Members, ss.ID)
		}
		if newAccount {
			delete(s.players.Accounts, accountID)
		}
		ss.PlayerInvitations, ss.CampaignRevision, s.dirty = oldInvitations, oldRevision, oldDirty
		s.mu.Unlock()
		fail(w, http.StatusInternalServerError, "Ошибка сохранения")
		return
	}
	if newAccount {
		s.players.byName[name] = accountID
	}
	version, view := account.Version, s.playerView(account)
	s.mu.Unlock()
	if req.Remember != nil {
		remember = *req.Remember
	}
	s.issuePlayerCookie(w, r, accountID, version, remember)
	reply(w, view)
}
