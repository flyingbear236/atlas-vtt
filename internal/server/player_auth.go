package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"planar/internal/identity"
)

type playerAccount struct {
	Name               string            `json:"name"`
	Password           identity.Password `json:"password"`
	Version            string            `json:"version"`
	PasswordChangedAt  int64             `json:"passwordChangedAt,omitempty"`
	Admin              bool              `json:"admin,omitempty"`
	CanCreateCampaigns *bool             `json:"canCreateCampaigns,omitempty"`
	Members            map[string]string `json:"members"` // campaign ID -> member ID
}

type playerInvitation struct {
	Password           string `json:"password"`
	ExpiresAt          int64  `json:"expiresAt"`
	Label              string `json:"label,omitempty"`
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

func (s *Server) installCampaignFile(file campaignFile) {
	s.sessions = file.Sessions
	if file.Players != nil {
		s.players.playerAuthData = *file.Players
	}
	s.pendingAssetRemovals = file.PendingAssetRemovals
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
		if account == nil || !identity.ValidHex(accountID, 16) || !identity.ValidName(account.Name) ||
			!identity.ValidHex(account.Version, 16) || !identity.ValidHex(account.Password.Salt, 16) ||
			!identity.ValidHex(account.Password.Hash, sha256.Size) || account.Members == nil {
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
		s.players.setupCode = identity.NewInvitationPassword()
	}
	return nil
}

func (account *playerAccount) canCreateCampaigns() bool {
	// Accounts saved before invitation permissions could all create campaigns.
	return account != nil && (account.Admin || account.CanCreateCampaigns == nil || *account.CanCreateCampaigns)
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

func (s *Server) playerSignature(value string) string {
	mac := hmac.New(sha256.New, []byte(s.players.CookieKey))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func setPlayerCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	origin, _ := url.Parse(r.Header.Get("Origin"))
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || (origin != nil && origin.Scheme == "https")
	http.SetCookie(w, &http.Cookie{
		Name: identity.PlayerCookieName, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: maxAge,
	})
}

func (s *Server) issuePlayerCookie(w http.ResponseWriter, r *http.Request, id, version string, remember bool) {
	ttl, maxAge, prefix := identity.BrowserSessionTTL, 0, "s"
	if remember {
		ttl, maxAge, prefix = identity.PlayerCookieTTL, int(identity.PlayerCookieTTL/time.Second), ""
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
	cookie, err := r.Cookie(identity.PlayerCookieName)
	if err != nil || len(cookie.Value) > 160 {
		return nil, false, 0
	}
	accountID, rest, _ := strings.Cut(cookie.Value, ".")
	version, rest, _ := strings.Cut(rest, ".")
	expiry, signature, ok := strings.Cut(rest, ".")
	if !ok {
		return nil, false, 0
	}
	accounts := s.players.Accounts
	if s.actor != nil {
		accounts = s.hub.accounts.Load().Accounts
	}
	account := accounts[accountID]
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
	Role      string `json:"role,omitempty"`
	Cover     string `json:"cover,omitempty"`
	Scenes    int    `json:"scenes"`
	People    int    `json:"people"`
}

func (ss *Session) visibleSceneCount(gm bool) int {
	if ss.Scenes == nil {
		if gm {
			return ss.sceneCount
		}
		return ss.publishedSceneCount
	}
	if gm {
		return len(ss.Scenes)
	}
	count := 0
	for _, scene := range ss.Scenes {
		if scene.Published {
			count++
		}
	}
	return count
}

func (ss *Session) lobbyCard(member *Member) campaignAccess {
	gm := memberIsGM(member)
	card := campaignAccess{Session: ss.ID, Name: ss.Name, Cover: ss.Cover, Scenes: ss.visibleSceneCount(gm)}
	if member != nil {
		card.Role = "player"
		if gm {
			card.Role, card.CanDelete = "gm", true
		}
	}
	for _, entry := range ss.Members {
		if !entry.Revoked {
			card.People++
		}
	}
	return card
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
			card := ss.lobbyCard(member)
			card.Member, card.CanDelete = memberID, account.Admin || card.CanDelete
			result.Campaigns = append(result.Campaigns, card)
		}
	}
	if account.Admin {
		for id, ss := range s.sessions {
			if account.member(ss, account.Members[id]) == nil {
				card := ss.lobbyCard(nil)
				card.CanDelete = true
				result.OtherCampaigns = append(result.OtherCampaigns, card)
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
				legacy = append(legacy, ss.lobbyCard(member))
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
	var password identity.Password
	if account != nil {
		password = account.Password
	}
	s.mu.Unlock()
	if account == nil || !identity.ValidPassword(req.Password) {
		fail(w, http.StatusUnauthorized, invalidCredentials)
		return
	}
	if !s.passwordJob(w) {
		return
	}
	actual := identity.HashPassword(req.Password, password.Salt)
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
	if !identity.ValidName(req.Name) {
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
	var password identity.Password
	if req.Password != "" {
		if !s.passwordJob(w) {
			return
		}
		password = identity.HashPassword(req.Password, id())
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
			account.PasswordChangedAt = time.Now().Unix()
		}
		oldDirty := s.dirty
		affected := make([]*Session, 0, len(account.Members))
		for campaignID, memberID := range account.Members {
			affected = append(affected, s.sessions[campaignID])
			s.sessions[campaignID].Members[memberID].Name = req.Name
		}
		s.dirty = true
		if err := s.saveAccessLocked(affected...); err != nil {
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
			p.invalidate()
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
	var req struct {
		Session, Invite string
		Legacy          bool
	}
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	ss := s.sessions[req.Session]
	invite, ok := ss.playerInvitation(req.Invite, time.Now().Unix())
	if req.Legacy {
		ok = ss != nil && req.Invite != "" && req.Invite == ss.Invite
		invite = playerInvitation{}
	}
	var result map[string]string
	if ok {
		result = map[string]string{"campaign": ss.Name, "cover": ss.Cover, "scenes": strconv.Itoa(ss.visibleSceneCount(false)),
			"password": invite.Password, "canCreateCampaigns": strconv.FormatBool(invite.CanCreateCampaigns), "expiresAt": strconv.FormatInt(invite.ExpiresAt, 10)}
	}
	s.mu.Unlock()
	if !ok {
		fail(w, http.StatusForbidden, invalidInvitation)
		return
	}
	reply(w, result)
}

type managedInvitation struct {
	Token string `json:"token"`
	playerInvitation
}

func (s *Server) managePlayerInvitations(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Operation, Token   string
		Tokens             []string
		Count              int
		Label              string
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
	var created []string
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
			if req.Count == 0 {
				req.Count = 1
			}
			if req.Count < 1 || req.Count > 50 || len([]rune(req.Label)) > 60 {
				s.mu.Unlock()
				fail(w, 400, "Проверьте количество приглашений и длину метки")
				return
			}
			if len(invitations)+req.Count > identity.MaxInvitations {
				s.mu.Unlock()
				fail(w, http.StatusConflict, "Слишком много активных приглашений. Отзовите одно из них")
				return
			}
			active := len(invitations)
			for _, other := range s.sessions {
				if other == ss {
					continue
				}
				for _, invite := range other.PlayerInvitations {
					if invite.ExpiresAt > now {
						active++
					}
				}
			}
			if active+req.Count > 1000 {
				s.mu.Unlock()
				fail(w, 409, "Достигнут лимит в 1000 активных приглашений на сервере")
				return
			}
			for range req.Count {
				req.Token = id()
				invitations[req.Token] = playerInvitation{
					Password: identity.NewInvitationPassword(), ExpiresAt: now + int64(identity.InvitationTTL/time.Second),
					Label: strings.TrimSpace(req.Label), CanCreateCampaigns: req.CanCreateCampaigns,
				}
				created = append(created, req.Token)
			}
		case "rotate", "revoke", "campaignCreation":
			if len(req.Tokens) == 0 {
				req.Tokens = []string{req.Token}
			}
			tokens := make(map[string]bool, len(req.Tokens))
			for _, token := range req.Tokens {
				if _, ok := invitations[token]; !ok {
					s.mu.Unlock()
					fail(w, http.StatusForbidden, invalidInvitation)
					return
				}
				tokens[token] = true
			}
			for token := range tokens {
				invite := invitations[token]
				switch req.Operation {
				case "rotate":
					invite.Password = identity.NewInvitationPassword()
					invitations[token] = invite
				case "revoke":
					delete(invitations, token)
				case "campaignCreation":
					invite.CanCreateCampaigns = req.CanCreateCampaigns
					invitations[token] = invite
				}
			}
		default:
			s.mu.Unlock()
			fail(w, http.StatusBadRequest, "Неизвестное действие с приглашением")
			return
		}
		before, oldDirty := ss.PlayerInvitations, s.dirty
		ss.PlayerInvitations, s.dirty = invitations, true
		if err := s.saveCampaignLocked(ss); err != nil {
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
	reply(w, map[string]any{"invitations": active, "selected": req.Token, "created": created, "limit": identity.MaxInvitations})
}

func (s *Server) acceptPlayerInvitation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Session, Invite, Name, Password string
		Mode                            string
		UseCookie                       bool
		Remember                        *bool
	}
	if !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	name := strings.ToLower(req.Name)
	if !req.UseCookie && (!identity.ValidName(req.Name) || !identity.ValidPassword(req.Password)) {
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
	var password identity.Password
	if req.UseCookie {
		account, remember, _ = s.playerSession(r)
		if account == nil {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, "Войдите снова, чтобы принять приглашение")
			return
		}
		accountID = s.players.byName[strings.ToLower(account.Name)]
	} else {
		if req.Mode == "new" && account != nil {
			s.mu.Unlock()
			fail(w, http.StatusConflict, "Это имя уже занято. Войдите в аккаунт или выберите другое имя")
			return
		}
		if req.Mode == "existing" && account == nil {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, invalidCredentials)
			return
		}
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
		actual := identity.HashPassword(req.Password, salt)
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
	if err := s.saveAccessLocked(ss); err != nil {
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
