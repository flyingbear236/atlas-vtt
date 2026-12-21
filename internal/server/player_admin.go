package server

import (
	"crypto/hmac"
	"net/http"
	"slices"
	"strings"
	"time"

	"planar/internal/identity"
)

func (s *Server) setupFirstAdmin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code, Name, Password string
		Remember             *bool
	}
	if !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !identity.ValidName(req.Name) || !identity.ValidPassword(req.Password) {
		fail(w, http.StatusBadRequest, "Укажите имя до 80 символов и непустой пароль")
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	login := strings.ToLower(req.Name)
	s.mu.Lock()
	if s.players.setupCode == "" {
		s.mu.Unlock()
		fail(w, http.StatusConflict, "Первый администратор уже настроен")
		return
	}
	if !hmac.Equal([]byte(code), []byte(s.players.setupCode)) {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Неверный код настройки из консоли сервера")
		return
	}
	accountID := s.players.byName[login]
	account := s.players.Accounts[accountID]
	var previousPassword identity.Password
	salt := id()
	if account != nil {
		previousPassword = account.Password
		salt = previousPassword.Salt
	}
	s.mu.Unlock()
	if !s.passwordJob(w) {
		return
	}
	password := identity.HashPassword(req.Password, salt)
	<-s.players.passwordJobs

	s.mu.Lock()
	if s.players.setupCode != code || s.players.byName[login] != accountID {
		s.mu.Unlock()
		fail(w, http.StatusConflict, "Настройка аккаунтов изменилась. Обновите страницу")
		return
	}
	if account != nil && (account.Password != previousPassword || !hmac.Equal([]byte(password.Hash), []byte(previousPassword.Hash))) {
		s.mu.Unlock()
		fail(w, http.StatusUnauthorized, invalidCredentials)
		return
	}
	if s.stopping {
		s.mu.Unlock()
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return
	}
	created := account == nil
	if created {
		accountID = id()
		account = &playerAccount{
			Name: req.Name, Password: password, Version: id(), CanCreateCampaigns: new(bool), Members: map[string]string{},
		}
		s.players.Accounts[accountID] = account
	}
	previousVersion := account.Version
	if !created {
		account.Version = id()
	}
	account.Admin = true
	if !s.commitAccountChange(w, func() {
		account.Admin, account.Version = false, previousVersion
		if created {
			delete(s.players.Accounts, accountID)
		}
	}) {
		s.mu.Unlock()
		return
	}
	s.players.byName[login] = accountID
	s.players.setupCode = ""
	if !created {
		s.disconnectAccount(account)
	}
	version, view := account.Version, s.playerView(account)
	s.mu.Unlock()
	s.issuePlayerCookie(w, r, accountID, version, req.Remember == nil || *req.Remember)
	reply(w, view)
}

// The caller holds s.mu until the change is persisted or rolled back.
func (s *Server) commitAccountChange(w http.ResponseWriter, rollback func(), campaigns ...*Session) bool {
	oldDirty := s.dirty
	s.dirty = true
	if err := s.saveAccessLocked(campaigns...); err != nil {
		rollback()
		s.dirty = oldDirty
		fail(w, http.StatusInternalServerError, "Ошибка сохранения")
		return false
	}
	return true
}

type adminAccountView struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Admin             bool              `json:"admin"`
	PasswordChangedAt int64             `json:"passwordChangedAt,omitempty"`
	Members           map[string]string `json:"members"`
}

type adminView struct {
	Self      string             `json:"self"`
	Accounts  []adminAccountView `json:"accounts"`
	Campaigns []campaignAccess   `json:"campaigns"`
}

func (s *Server) adminView(actor *playerAccount) adminView {
	result := adminView{
		Self: s.players.byName[strings.ToLower(actor.Name)], Accounts: make([]adminAccountView, 0, len(s.players.Accounts)),
		Campaigns: make([]campaignAccess, 0, len(s.sessions)),
	}
	for id, account := range s.players.Accounts {
		user := adminAccountView{ID: id, Name: account.Name, Admin: account.Admin, PasswordChangedAt: account.PasswordChangedAt, Members: map[string]string{}}
		for campaignID, memberID := range account.Members {
			if member := account.member(s.sessions[campaignID], memberID); member != nil {
				role := "player"
				if memberIsGM(member) {
					role = "gm"
				}
				user.Members[campaignID] = role
			}
		}
		result.Accounts = append(result.Accounts, user)
	}
	slices.SortFunc(result.Accounts, func(a, b adminAccountView) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	for _, ss := range s.sessions {
		result.Campaigns = append(result.Campaigns, ss.lobbyCard(nil))
	}
	sortCampaigns(result.Campaigns)
	return result
}

func (s *Server) manageAccounts(w http.ResponseWriter, r *http.Request) {
	var req accountOperation
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	actor, remember, _ := s.playerSession(r)
	if actor == nil || !actor.Admin {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Управление аккаунтами доступно администратору")
		return
	}
	if req.Operation == "list" {
		view := s.adminView(actor)
		s.mu.Unlock()
		reply(w, view)
		return
	}
	if req.Operation == "invitations" {
		type entry struct {
			Session string `json:"session"`
			managedInvitation
		}
		list := make([]entry, 0)
		now := time.Now().Unix()
		for sessionID, ss := range s.sessions {
			for token, invite := range ss.PlayerInvitations {
				if invite.ExpiresAt > now {
					list = append(list, entry{Session: sessionID, managedInvitation: managedInvitation{Token: token, playerInvitation: invite}})
				}
			}
		}
		s.mu.Unlock()
		slices.SortFunc(list, func(a, b entry) int {
			if a.ExpiresAt == b.ExpiresAt {
				return strings.Compare(a.Token, b.Token)
			}
			if a.ExpiresAt > b.ExpiresAt {
				return -1
			}
			return 1
		})
		reply(w, map[string]any{"invitations": list, "limit": identity.MaxInvitations})
		return
	}
	defer s.mu.Unlock()
	if s.stopping {
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return
	}
	if req.Operation == "accessBatch" || req.Operation == "adminBatch" || req.Operation == "password" {
		s.accountBatch(w, r, actor, remember, req)
		return
	}
	target := s.players.Accounts[req.Account]
	if target == nil {
		fail(w, http.StatusNotFound, "Аккаунт не найден")
		return
	}
	switch req.Operation {
	case "admin", "delete":
		if target.Admin && (req.Operation == "delete" || !req.Admin) && !s.hasOtherAdmin(target) {
			fail(w, http.StatusConflict, "На сервере должен остаться хотя бы один администратор")
			return
		}
		if req.Operation == "delete" {
			if !s.deleteAccount(w, req.Account, target) {
				return
			}
		} else if before := target.Admin; before != req.Admin {
			target.Admin = req.Admin
			if !s.commitAccountChange(w, func() { target.Admin = before }) {
				return
			}
		}
	case "access":
		ss := s.sessions[req.Session]
		if ss == nil {
			fail(w, http.StatusNotFound, "Кампания не найдена")
			return
		}
		if !s.changeAccountAccess(w, target, ss, req.Role) {
			return
		}
	default:
		fail(w, http.StatusBadRequest, "Неизвестное действие с аккаунтом")
		return
	}
	reply(w, map[string]bool{"admin": actor.Admin})
}

type accountOperation struct {
	Operation, Account, Session, Role, Name string
	Admin, Downgrade                        bool
	Accounts, Sessions                      []string
	Passwords                               map[string]string
}

const maxAdminPasswordBatch = 16

type preparedPasswordsKey struct{}

func (s *Server) prepareAccountPasswords(w http.ResponseWriter, r *http.Request, req accountOperation) map[string]identity.Password {
	if len(req.Accounts) == 0 || len(req.Accounts) > maxAdminPasswordBatch {
		fail(w, 400, "Выберите от 1 до 16 аккаунтов для смены паролей")
		return nil
	}
	for _, id := range req.Accounts {
		if !identity.ValidPassword(req.Passwords[id]) || len(req.Passwords[id]) > 320 {
			fail(w, 400, "Введите пароль для каждого выбранного аккаунта")
			return nil
		}
	}
	if !s.passwordJob(w) {
		return nil
	}
	defer func() { <-s.players.passwordJobs }()
	hashes := make(map[string]identity.Password, len(req.Accounts))
	for _, accountID := range req.Accounts {
		if r.Context().Err() != nil {
			return nil
		}
		if _, exists := hashes[accountID]; !exists {
			hashes[accountID] = identity.HashPassword(req.Passwords[accountID], id())
		}
	}
	return hashes
}

func (s *Server) accountBatch(w http.ResponseWriter, r *http.Request, actor *playerAccount, remember bool, req accountOperation) {
	targets := make(map[string]*playerAccount, len(req.Accounts))
	for _, id := range req.Accounts {
		if target := s.players.Accounts[id]; target != nil {
			targets[id] = target
		} else {
			fail(w, 404, "Аккаунт не найден")
			return
		}
	}
	if len(targets) == 0 || len(targets) > 128 {
		fail(w, 400, "Выберите от 1 до 128 аккаунтов")
		return
	}
	switch req.Operation {
	case "accessBatch":
		if !s.changeAccessBatch(w, targets, req) {
			return
		}
	case "adminBatch":
		if !req.Admin && targets[s.players.byName[strings.ToLower(actor.Name)]] != nil {
			fail(w, 409, "Исключите свой аккаунт из выбора")
			return
		}
		before := make(map[*playerAccount]bool, len(targets))
		for _, account := range targets {
			before[account], account.Admin = account.Admin, req.Admin
		}
		if !s.commitAccountChange(w, func() {
			for account, admin := range before {
				account.Admin = admin
			}
		}) {
			return
		}
	case "password":
		hashes, prepared := r.Context().Value(preparedPasswordsKey{}).(map[string]identity.Password)
		if !prepared {
			hashes = s.prepareAccountPasswords(w, r, req)
			if hashes == nil {
				return
			}
		}
		before := make(map[*playerAccount]playerAccount, len(targets))
		for accountID, account := range targets {
			before[account] = *account
			account.Password = hashes[accountID]
			account.Version, account.PasswordChangedAt = id(), time.Now().Unix()
		}
		if !s.commitAccountChange(w, func() {
			for account, old := range before {
				*account = old
			}
		}) {
			return
		}
		for _, account := range targets {
			if account != actor {
				s.disconnectAccount(account)
			}
		}
		if _, changed := before[actor]; changed {
			s.issuePlayerCookie(w, r, s.players.byName[strings.ToLower(actor.Name)], actor.Version, remember)
		}
	}
	reply(w, map[string]bool{"admin": actor.Admin})
}

type accessChange struct {
	campaign *Session
	account  *playerAccount
	member   *Member
	before   Member
	added    bool
}

func (s *Server) changeAccessBatch(w http.ResponseWriter, targets map[string]*playerAccount, req accountOperation) bool {
	if (req.Role != "none" && req.Role != "player" && req.Role != "gm") || len(req.Sessions) == 0 || len(req.Sessions) > 64 {
		fail(w, 400, "Выберите кампании и роль")
		return false
	}
	campaigns := make(map[string]*Session, len(req.Sessions))
	for _, id := range req.Sessions {
		ss := s.sessions[id]
		if ss == nil {
			fail(w, 404, "Кампания не найдена")
			return false
		}
		campaigns[id] = ss
	}
	var changes []accessChange
	affected := make([]*Session, 0, len(campaigns))
	for _, ss := range campaigns {
		gms := 0
		for _, member := range ss.Members {
			if memberIsGM(member) {
				gms++
			}
		}
		before := len(changes)
		for _, target := range targets {
			member := ss.Members[target.Members[ss.ID]]
			current := target.member(ss, target.Members[ss.ID])
			if current == nil && req.Role == "none" || memberIsGM(current) && req.Role == "player" && !req.Downgrade {
				continue
			}
			if current != nil && current.Role == req.Role {
				continue
			}
			change := accessChange{campaign: ss, account: target, member: member, added: member == nil}
			if member != nil {
				change.before = *member
			}
			changes = append(changes, change)
			if memberIsGM(current) {
				gms--
			}
			if req.Role == "gm" {
				gms++
			}
		}
		if len(changes) == before {
			continue
		}
		if gms == 0 {
			fail(w, 409, "Сначала назначьте другого ведущего в кампании «"+ss.Name+"»")
			return false
		}
		affected = append(affected, ss)
	}
	for i := range changes {
		c := &changes[i]
		if c.added {
			c.member = &Member{ID: id(), Name: c.account.Name}
			c.account.Members[c.campaign.ID] = c.member.ID
			c.campaign.Members[c.member.ID] = c.member
		}
		c.member.Revoked = req.Role == "none"
		if !c.member.Revoked {
			c.member.Role, c.member.GM = req.Role, req.Role == "gm"
		}
	}
	for _, ss := range affected {
		ss.CampaignRevision++
	}
	if len(changes) == 0 {
		return true
	}
	if !s.commitAccountChange(w, func() {
		for _, c := range changes {
			if c.added {
				delete(c.account.Members, c.campaign.ID)
				delete(c.campaign.Members, c.member.ID)
			} else {
				*c.member = c.before
			}
		}
		for _, ss := range affected {
			ss.CampaignRevision--
		}
	}, affected...) {
		return false
	}
	for _, change := range changes {
		s.refreshMemberAccess(change.campaign, change.member)
	}
	return true
}

func (s *Server) hasOtherAdmin(target *playerAccount) bool {
	for _, account := range s.players.Accounts {
		if account != target && account.Admin {
			return true
		}
	}
	return false
}

func campaignHasOtherGM(ss *Session, member *Member) bool {
	for _, other := range ss.Members {
		if other != member && memberIsGM(other) {
			return true
		}
	}
	return false
}

func (s *Server) changeAccountAccess(w http.ResponseWriter, target *playerAccount, ss *Session, role string) bool {
	if role != "none" && role != "player" && role != "gm" {
		fail(w, http.StatusBadRequest, "Неизвестная роль в кампании")
		return false
	}
	member := ss.Members[target.Members[ss.ID]]
	if role == "none" && (member == nil || member.Revoked) {
		return true
	}
	if member != nil && !member.Revoked && member.Role == role {
		return true
	}
	if role != "gm" && memberIsGM(member) && !campaignHasOtherGM(ss, member) {
		fail(w, http.StatusConflict, "Сначала назначьте другого ведущего в кампании «"+ss.Name+"»")
		return false
	}
	oldRevision := ss.CampaignRevision
	var rollback func()
	if member == nil {
		member = &Member{ID: id(), Name: target.Name, Role: role, GM: role == "gm"}
		target.Members[ss.ID] = member.ID
		ss.Members[member.ID] = member
		rollback = func() {
			delete(target.Members, ss.ID)
			delete(ss.Members, member.ID)
		}
	} else {
		before := *member
		member.Revoked = role == "none"
		if !member.Revoked {
			member.Role, member.GM = role, role == "gm"
		}
		rollback = func() { *member = before }
	}
	ss.CampaignRevision++
	if !s.commitAccountChange(w, func() {
		rollback()
		ss.CampaignRevision = oldRevision
	}, ss) {
		return false
	}
	s.refreshMemberAccess(ss, member)
	return true
}

func (s *Server) deleteAccount(w http.ResponseWriter, id string, target *playerAccount) bool {
	type membership struct {
		campaign *Session
		member   *Member
	}
	active := make([]membership, 0, len(target.Members))
	for campaignID, memberID := range target.Members {
		ss := s.sessions[campaignID]
		member := target.member(ss, memberID)
		if member == nil {
			continue
		}
		if memberIsGM(member) && !campaignHasOtherGM(ss, member) {
			fail(w, http.StatusConflict, "Сначала назначьте другого ведущего в кампании «"+ss.Name+"»")
			return false
		}
		active = append(active, membership{ss, member})
	}
	affected := make([]*Session, 0, len(active))
	for _, entry := range active {
		affected = append(affected, entry.campaign)
		entry.member.Revoked = true
		entry.campaign.CampaignRevision++
	}
	delete(s.players.Accounts, id)
	if !s.commitAccountChange(w, func() {
		s.players.Accounts[id] = target
		for _, entry := range active {
			entry.member.Revoked = false
			entry.campaign.CampaignRevision--
		}
	}, affected...) {
		return false
	}
	delete(s.players.byName, strings.ToLower(target.Name))
	target.Admin, target.Version = false, ""
	for _, entry := range active {
		s.refreshMemberAccess(entry.campaign, entry.member)
	}
	return true
}

func (s *Server) refreshMemberAccess(ss *Session, member *Member) {
	if s.hub != nil && s.actor == nil {
		s = s.hub.slots[ss.ID].live.local
	}
	ss.areaModifiersDirty = true
	s.publishBestiaryChanged(ss)
	connected := false
	for peer := range s.peers {
		if peer.session == ss.ID && peer.member == member {
			connected = true
			peer.invalidate()
		}
	}
	if !connected {
		s.publishPresence(ss, member, false, nil)
	}
}
