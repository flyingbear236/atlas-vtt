package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"planar/internal/raster"
)

func TestCampaignDeletionKeepsSharedAssetsAndRecoversCleanup(t *testing.T) {
	root := t.TempDir()
	s := testServer(t, root)
	handler := s.routes()
	call := func(path, body, key string, cookie *http.Cookie, status int, result any) *http.Cookie {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("POST %s returned %d, want %d: %s", path, rec.Code, status, rec.Body)
		}
		if result != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
		if cookies := rec.Result().Cookies(); len(cookies) != 0 {
			return cookies[0]
		}
		return nil
	}
	type legacyAccess struct{ Session, Key, Invite string }
	var first, second, guest legacyAccess
	call("/api/sessions", `{"name":"First"}`, "", nil, 200, &first)
	call("/api/sessions", `{"name":"Second"}`, "", nil, 200, &second)
	join := `{"session":"` + first.Session + `","invite":"` + first.Invite + `","name":"Guest"}`
	call("/api/join", join, "", nil, 200, &guest)
	firstPath := "/api/auth/delete-campaign?session=" + first.Session
	call(firstPath, `{}`, guest.Key, nil, 403, nil)

	var admin playerView
	setup := `{"name":"Admin","password":" ","code":"` + s.players.setupCode + `"}`
	adminCookie := call("/api/auth/setup", setup, "", nil, 200, &admin)
	if len(admin.Campaigns) != 0 || len(admin.OtherCampaigns) != 2 || !admin.OtherCampaigns[0].CanDelete {
		t.Fatalf("administrator cannot manage campaigns outside their membership: %+v", admin)
	}

	shared, exclusive := strings.Repeat("a", 64), strings.Repeat("b", 64)
	assetPath := func(id string) string { return filepath.Join(root, "assets", id) }
	for _, id := range []string{shared, exclusive} {
		asset := raster.Asset{
			ID: id, SourceID: id, Width: 1, Height: 1, Kind: raster.AssetKindScene, RenderMode: raster.RenderModeBitmap,
			Filename: "image.png", MimeType: "image/png", RepresentationVersion: raster.RepresentationVersion,
		}
		s.sessions[first.Session].Assets[id] = asset
		if id == shared {
			s.sessions[second.Session].Assets[id] = asset
		}
		if err := os.Mkdir(assetPath(id), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(assetPath(id), "original"), []byte("image"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Persist both registrations before the deletion targets only one campaign.
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}

	if err := setWriteFailure(root, true); err != nil {
		t.Fatal(err)
	}
	call(firstPath, `{}`, first.Key, nil, 500, nil)
	if s.sessions[first.Session] == nil || len(s.pendingAssetRemovals) != 0 {
		t.Fatal("failed save did not roll back campaign deletion")
	}
	if _, err := os.Stat(assetPath(exclusive)); err != nil {
		t.Fatal("failed save touched campaign files", err)
	}
	if err := setWriteFailure(root, false); err != nil {
		t.Fatal(err)
	}

	s.imageJobs <- struct{}{}
	var result struct{ CleanupPending bool }
	call(firstPath, `{}`, first.Key, nil, 200, &result)
	<-s.imageJobs
	if !result.CleanupPending || s.sessions[first.Session] != nil {
		t.Fatal("deletion did not commit while an image job was active")
	}
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	s = testServer(t, root)
	handler = s.routes()
	s.tryCleanCampaignAssets()
	call(firstPath, `{}`, first.Key, nil, 404, nil)
	if _, err := os.Stat(assetPath(exclusive)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("exclusive image remained after resumed cleanup", err)
	}
	if _, err := os.Stat(assetPath(shared)); err != nil {
		t.Fatal("cleanup removed an image referenced by another campaign", err)
	}
	call("/api/auth/delete-campaign?session="+second.Session, `{}`, "", adminCookie, 200, &result)
	if result.CleanupPending {
		t.Fatal("cleanup unexpectedly deferred with no image job")
	}
	if _, err := os.Stat(assetPath(shared)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("image remained after removal of its last campaign", err)
	}
}
