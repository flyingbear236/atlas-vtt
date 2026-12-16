package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFirstAdminAndPersistentAccess(t *testing.T) {
	const adminName, adminPassword = "admin", "67"
	root := t.TempDir()
	s := testServer(t, root)
	startTestActors(t, s)
	handler := s.routes()
	call := func(path string, body any, cookie *http.Cookie, expected int, result any) *http.Cookie {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != expected {
			t.Fatalf("POST %s returned %d, want %d: %s", path, rec.Code, expected, rec.Body)
		}
		if result != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
		cookies := rec.Result().Cookies()
		if len(cookies) > 0 {
			return cookies[0]
		}
		return nil
	}
	type lobbyStatus struct {
		Account       *playerView
		SetupRequired bool
	}
	var lobby lobbyStatus
	call("/api/auth/status", map[string]string{}, nil, 200, &lobby)
	if lobby.Account != nil || !lobby.SetupRequired {
		t.Fatal("fresh installation did not offer administrator setup")
	}
	credentials := map[string]string{"name": adminName, "password": adminPassword}
	call("/api/auth/login", credentials, nil, 401, nil)
	var legacy map[string]string
	call("/api/sessions", map[string]string{"name": "Existing table"}, nil, 200, &legacy)
	setup := map[string]any{"name": adminName, "password": adminPassword, "code": "wrong", "remember": true}
	call("/api/auth/setup", setup, nil, 403, nil)
	setup["code"] = s.players.setupCode
	var owner playerView
	cookie := call("/api/auth/setup", setup, nil, 200, &owner)
	if cookie == nil || cookie.MaxAge <= 0 || !cookie.HttpOnly || !owner.Admin || len(owner.Campaigns) != 0 {
		t.Fatalf("invalid first administrator or remembered session: %+v", owner)
	}
	call("/api/auth/setup", setup, nil, 409, nil)
	call("/api/sessions", map[string]string{}, nil, 401, nil)
	var campaign campaignAccess
	call("/api/sessions", map[string]any{"name": "Host table", "useAccount": true}, cookie, 200, &campaign)

	var offer struct{ Invitations []managedInvitation }
	call("/api/auth/invitations?session="+legacy["session"], map[string]string{"operation": "create"}, cookie, 200, &offer)
	if len(offer.Invitations) != 1 {
		t.Fatal("administrator could not invite to a campaign without GM membership")
	}
	invite := offer.Invitations[0]
	var player playerView
	playerCookie := call("/api/auth/accept", map[string]any{
		"session": legacy["session"], "invite": invite.Token, "name": "Guest", "password": invite.Password, "remember": false,
	}, nil, 200, &player)
	if playerCookie == nil || playerCookie.MaxAge != 0 || player.Admin || len(player.Campaigns) != 1 {
		t.Fatal("invited player has unexpected authority or a persistent browser cookie")
	}
	playerAccess := player.Campaigns[0]
	call("/api/sessions", map[string]bool{"useAccount": true}, playerCookie, 403, nil)
	list := map[string]string{"operation": "list"}
	call("/api/auth/admin", list, playerCookie, 403, nil)
	var overview adminView
	call("/api/auth/admin", list, cookie, 200, &overview)
	if len(overview.Accounts) != 2 || len(overview.Campaigns) != 2 {
		t.Fatalf("incomplete admin overview: %+v", overview)
	}
	guest := overview.Accounts[1].ID // Sorted by name, admin before Guest.
	call("/api/auth/admin", map[string]any{"operation": "admin", "account": overview.Self, "admin": false}, cookie, 409, nil)
	call("/api/auth/admin", map[string]string{"operation": "access", "account": overview.Self, "session": campaign.Session, "role": "none"}, cookie, 409, nil)
	access := map[string]string{"operation": "access", "account": guest, "session": legacy["session"], "role": "none"}
	call("/api/auth/admin", access, cookie, 200, nil)
	call("/api/auth/status", map[string]string{}, playerCookie, 200, &lobby)
	if lobby.Account == nil || len(lobby.Account.Campaigns) != 0 {
		t.Fatal("revoking access left the campaign in the player's account")
	}
	access["role"] = "player"
	call("/api/auth/admin", access, cookie, 200, nil)
	call("/api/auth/status", map[string]string{}, playerCookie, 200, &lobby)
	if lobby.Account == nil || len(lobby.Account.Campaigns) != 1 || lobby.Account.Campaigns[0] != playerAccess {
		t.Fatal("restoring access did not preserve membership ID")
	}
	call("/api/auth/admin", map[string]any{"operation": "admin", "account": guest, "admin": true}, cookie, 200, nil)
	call("/api/auth/admin", list, playerCookie, 200, nil)

	handler = testServer(t, root).routes()
	call("/api/auth/status", map[string]string{}, cookie, 200, &lobby)
	if lobby.SetupRequired || lobby.Account == nil || !lobby.Account.Admin || len(lobby.Account.Campaigns) != 1 {
		t.Fatalf("remembered administrator lost access after restart: %+v", lobby)
	}
	loginCookie := call("/api/auth/login", credentials, nil, 200, nil)
	call("/api/auth/admin", list, loginCookie, 200, nil)
	call("/api/auth/admin", list, playerCookie, 200, nil)
	call("/api/auth/admin", map[string]string{"operation": "delete", "account": guest}, cookie, 200, nil)
	call("/api/auth/admin", list, playerCookie, 403, nil)
	call("/api/auth/login", map[string]string{"name": "Guest", "password": invite.Password}, nil, 401, nil)

	invitationsPath := "/api/auth/invitations?session=" + legacy["session"]
	call(invitationsPath, map[string]string{"operation": "create"}, cookie, 200, &offer)
	invite = offer.Invitations[0]
	call(invitationsPath, map[string]any{
		"operation": "campaignCreation", "token": invite.Token, "canCreateCampaigns": true,
	}, cookie, 200, &offer)
	if !offer.Invitations[0].CanCreateCampaigns {
		t.Fatal("invitation did not retain campaign creation permission")
	}
	creatorCookie := call("/api/auth/accept", map[string]string{
		"session": legacy["session"], "invite": invite.Token, "name": "Creator", "password": invite.Password,
	}, nil, 200, &player)
	if !player.CanCreateCampaigns || player.Admin {
		t.Fatalf("incorrect permissions for invited creator: %+v", player)
	}
	handler = testServer(t, root).routes()
	var created campaignAccess
	call("/api/sessions", map[string]bool{"useAccount": true}, creatorCookie, 200, &created)
	call("/api/auth/delete-campaign?session="+created.Session, map[string]string{}, creatorCookie, 200, nil)
}
