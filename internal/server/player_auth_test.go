package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"planar/internal/identity"
)

func TestPlayerAccountAcrossCampaigns(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	handler := server.routes()
	const publicOrigin = "https://atlas-table.loca.lt"
	request := func(path string, body any, auth string, cookie *http.Cookie, status int, result any) *http.Cookie {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", publicOrigin)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Host = "localhost:8080"
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		if result != nil {
			if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == identity.PlayerCookieName {
				return cookie
			}
		}
		return nil
	}
	createCampaign := func(name string) map[string]string {
		t.Helper()
		var result map[string]string
		request("/api/sessions", map[string]string{"name": name}, "", nil, 200, &result)
		return result
	}
	manage := func(campaign map[string]string, action, token string) managedInvitation {
		t.Helper()
		var result struct {
			Invitations []managedInvitation
			Selected    string
		}
		request("/api/auth/invitations?session="+campaign["session"], map[string]string{"operation": action, "token": token}, "Bearer "+campaign["key"], nil, 200, &result)
		for _, invitation := range result.Invitations {
			if invitation.Token == result.Selected {
				return invitation
			}
		}
		t.Fatal("selected invitation is missing")
		return managedInvitation{}
	}

	first, second, hidden := createCampaign("First"), createCampaign("Second"), createCampaign("Private")
	firstInvite := manage(first, "create", "")
	rotated := manage(first, "rotate", firstInvite.Token)
	if rotated.Token != firstInvite.Token || rotated.Password == firstInvite.Password {
		t.Fatal("rotation changed the link or retained the old password")
	}
	accept := map[string]string{"session": first["session"], "invite": rotated.Token, "name": "Игрок", "password": firstInvite.Password}
	request("/api/auth/accept", accept, "", nil, 401, nil)
	var offer map[string]string
	request("/api/auth/invitation", accept, "", nil, 200, &offer)
	if offer["password"] != rotated.Password {
		t.Fatal("invitation does not offer the current password")
	}
	accept["password"] = rotated.Password
	blocker := filepath.Join(root, "sessions.json.tmp")
	if err := os.Mkdir(blocker, 0700); err != nil {
		t.Fatal(err)
	}
	request("/api/auth/accept", accept, "", nil, 500, nil)
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	var view playerView
	cookie := request("/api/auth/accept", accept, "", nil, 200, &view)
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge <= 0 || len(view.Campaigns) != 1 {
		t.Fatalf("invalid player cookie or campaign list: %+v", view)
	}
	firstAccess := view.Campaigns[0]
	request("/api/auth/accept", accept, "", cookie, 403, nil)
	request("/api/sessions", map[string]bool{"useAccount": false}, "", cookie, 401, nil)

	secondInvite := manage(second, "create", "")
	accept["session"], accept["invite"] = second["session"], secondInvite.Token
	cookie = request("/api/auth/accept", accept, "", nil, 200, &view)
	if len(view.Campaigns) != 2 || view.Campaigns[0] != firstAccess || view.Campaigns[1].Session != second["session"] {
		t.Fatalf("existing account lost access or gained an unrelated campaign: %+v", view.Campaigns)
	}
	path := "/api/media-library/available?session="
	memberHeader := "Atlas-Member " + firstAccess.Member
	request(path+first["session"], nil, memberHeader, nil, 403, nil)
	request(path+hidden["session"], nil, memberHeader, cookie, 403, nil)
	request(path+first["session"], nil, memberHeader, cookie, 200, nil)
	request("/api/auth/invitations?session="+first["session"], map[string]string{"operation": "list"}, memberHeader, cookie, 403, nil)

	oldCookie := cookie
	const newPassword = "🦊"
	cookie = request("/api/auth/credentials", map[string]string{"name": "Новое имя", "password": newPassword}, "", oldCookie, 200, &view)
	if len(view.Campaigns) != 2 || view.Campaigns[0] != firstAccess {
		t.Fatal("changing credentials replaced a membership")
	}
	request(path+first["session"], nil, memberHeader, oldCookie, 403, nil)
	request("/api/auth/login", map[string]string{"name": accept["name"], "password": accept["password"]}, "", nil, 401, nil)
	request("/api/auth/login", map[string]string{"name": view.Name, "password": accept["password"]}, "", nil, 401, nil)

	raw, err := os.ReadFile(filepath.Join(root, "sessions.json"))
	if err != nil || bytes.Contains(raw, []byte(newPassword)) || bytes.Contains(raw, []byte(rotated.Password)) {
		t.Fatal("persisted state contains a redeemed or permanent plaintext password", err)
	}
	restored := testServer(t, root)
	handler = restored.routes()
	var lobby struct{ Account *playerView }
	request("/api/auth/status", map[string]any{}, "", cookie, 200, &lobby)
	if lobby.Account == nil || lobby.Account.Name != "Новое имя" || len(lobby.Account.Campaigns) != 2 {
		t.Fatalf("cookie or memberships lost after reload: %+v", lobby.Account)
	}
	cookie = request("/api/auth/login", map[string]string{"name": "новое имя", "password": newPassword}, "", nil, 200, &view)

	host := httptest.NewServer(handler)
	defer host.Close()
	headers := http.Header{
		"Host": {"localhost:8080"}, "Origin": {publicOrigin},
		"Sec-Fetch-Site": {"same-origin"}, "Cookie": {cookie.Name + "=" + cookie.Value},
	}
	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/ws", headers)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.WriteJSON(map[string]string{"session": firstAccess.Session, "member": firstAccess.Member}); err != nil {
		t.Fatal(err)
	}
	snapshot := read(t, socket, "campaignSnapshot")
	var you Member
	if err := json.Unmarshal(snapshot["you"], &you); err != nil || you.Name != "Новое имя" || you.ID != firstAccess.Member || memberIsGM(&you) {
		t.Fatalf("incorrect WebSocket identity: %+v (%v)", you, err)
	}
}
