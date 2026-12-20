package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"planar/internal/dice"
	"planar/internal/raster"
)

func readSnapshotForTest(t *testing.T, data []byte) *Session {
	t.Helper()
	archive, err := openSnapshot(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	ss, err := archive.readSession()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archive.restoreFog(ss, &fogStore{}); err != nil {
		t.Fatal(err)
	}
	if err := archive.initialize(ss, "importer"); err != nil {
		t.Fatal(err)
	}
	return ss
}

func TestCampaignSnapshotHTTPRoundTrip(t *testing.T) {
	f := newActionFixture(t)
	s := f.server
	// Use a real PNG with an already built immutable representation, so the
	// test also exercises shared media without requiring libvips.
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf("%x", sha256.Sum256(imageBytes.Bytes()))
	asset := raster.Asset{Kind: raster.AssetKindScene, Width: 2, Height: 2, RenderMode: raster.RenderModeBitmap, SourceID: source, RepresentationVersion: raster.RepresentationVersion, RetentionPolicy: raster.AssetKeep, Filename: "map.png", MimeType: "image/png"}
	asset.ID = raster.RepresentationID(source, asset.Kind, asset.RepresentationVersion, asset.RenderMode)
	dir := filepath.Join(s.root, "assets", asset.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(asset)
	for path, data := range map[string][]byte{"meta.json": meta, "original": imageBytes.Bytes(), "image.png": imageBytes.Bytes()} {
		if err := os.WriteFile(filepath.Join(dir, path), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ss := f.session
	ss.Assets[asset.ID] = asset
	ss.MediaLibrary.Files = map[string]CampaignMediaEntry{"map.png": {AssetID: asset.ID, AddedAt: 1}}
	grid := fogGrid{ID: id(), Step: 1}
	sc := f.sceneA
	sc.Fog = &grid
	sc.ObstacleSettings.FogOfWar = true
	sc.ObstacleSettings.FieldOfView = true
	fs := fogStore{dir: filepath.Join(s.root, "fog")}
	audience := fogAudience{grid, "alice", firstFloorID(sc), false}
	if err := fs.write(grid.ID, &fogData{count: 1, sheets: map[fogAudience]fogSheet{audience: {{}: &fogBlock{rows: [64]uint64{123}}}}}); err != nil {
		t.Fatal(err)
	}
	ss.RollHistory = []dice.RollEvent{{ID: "roll-id", SceneID: sc.ID, UserID: "gm", AuthorName: "GM", Count: 1, Sides: 6, Results: []int{4}, Total: 4, Timestamp: time.Unix(1, 0)}}
	ss.RollRevision = 1
	ss.ActionHistory = []actionJournalEntry{{ActionEvent: ActionEvent{Revision: 1, SceneID: sc.ID, ExecutionID: "example", UserID: "gm", CharacterID: "hero", ActionID: "attack", Timestamp: time.Unix(1, 0)}, Stream: "gm:private", Seq: 1, Digest: strings.Repeat("a", 64), Details: json.RawMessage("{}")}}
	ss.ActionRevision = 1
	s.dirty = true
	b := newChangeBuilder(ss, sc.ID, "gm", Command{Type: "patchObstacles", Seq: 1}, "private", "private", currentChangeRevisions(ss, sc.ID))
	b.full = true
	b.record(changeKey{SceneID: sc.ID, Entity: "scene", ID: sc.ID, Component: "maneuver"}, nil, false, combatManeuver{ID: "history-only", Client: "private", Sequence: 9}, true)
	if err := b.save(s, ss); err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, s)
	handler := s.routes()
	setup := httptest.NewRequest("POST", "/api/auth/setup", strings.NewReader(`{"name":"Admin","password":" ","code":"`+s.players.setupCode+`"}`))
	setup.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, setup)
	if out.Code != 200 {
		t.Fatal(out.Body)
	}
	cookie := out.Result().Cookies()[0]
	call := func(t *testing.T, path, key string, data []byte, auth bool, status int) []byte {
		t.Helper()
		method := "GET"
		if data != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/campaign/"+path, bytes.NewReader(data))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		if auth {
			r.AddCookie(cookie)
			if key != "" {
				r.Header.Set("Authorization", "Atlas-Member "+key)
			}
		}
		r.Header.Set("Content-Type", "application/zip")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, r)
		if res.Code != status {
			t.Fatalf("%s: got %d want %d %.240s", path, res.Code, status, res.Body.String())
		}
		return res.Body.Bytes()
	}
	const export = "export?session=dice-campaign&profile=private&mode="
	call(t, export+"savegame", "alice-key", nil, false, http.StatusForbidden)
	call(t, "import/preview", "", []byte("bad"), true, 400)
	for _, mode := range []string{"template", "savegame", "archive"} {
		t.Run(mode, func(t *testing.T) {
			data := call(t, export+mode, "gm-key", nil, false, 200)
			call(t, "import/preview", "", data, false, 403)
			damaged := bytes.Clone(data)
			offset := bytes.Index(damaged, imageBytes.Bytes())
			if offset < 0 {
				t.Fatal("missing PNG payload")
			}
			damaged[offset] ^= 1
			call(t, "import/preview", "", damaged, true, 400)
			call(t, "import/apply?digest=bad", "", data, true, 409)
			var view struct {
				Digest, Mode   string
				Scenes, Tokens int
			}
			if err := json.Unmarshal(call(t, "import/preview", "", data, true, 200), &view); err != nil || view.Mode != mode || view.Scenes == 0 || (view.Tokens == 0) != (mode == "template") {
				t.Fatalf("preview %+v %v", view, err)
			}
			if mode == "savegame" {
				// A storage error must leave neither a campaign nor a linked fog file.
				before, _ := os.ReadDir(fs.dir)
				var old campaignStore
				var count int
				h.runControl(controlCall{done: make(chan any, 1), run: func() {
					old = s.store
					count = len(s.sessions)
					s.store = &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
				}})
				call(t, "import/apply?digest="+view.Digest, "", data, true, 500)
				h.runControl(controlCall{done: make(chan any, 1), run: func() {
					s.store = old
					if len(s.sessions) != count {
						t.Error("campaign survived failed write")
					}
				}})
				after, _ := os.ReadDir(fs.dir)
				if len(after) != len(before) {
					t.Fatal("orphaned fog after failed write")
				}
			}
			var copy campaignAccess
			if err := json.Unmarshal(call(t, "import/apply?name=Copy&digest="+view.Digest, "", data, true, 200), &copy); err != nil {
				t.Fatal(err)
			}
			ss := h.accessHead(copy.Session)
			if ss == nil || ss.ID == "dice-campaign" || ss.Name != "Copy" || !memberIsGM(ss.Members[copy.Member]) || len(ss.Keys) != 0 || ss.Invite == "invite" {
				t.Fatalf("bad copy %+v", copy)
			}
			if orig := h.accessHead("dice-campaign"); orig.Name != "Dice" {
				t.Fatal("overwrote source")
			}
			call(t, "export?session="+copy.Session+"&profile=private&mode=archive", "gm-key", nil, false, 403)
			again := call(t, "export?session="+copy.Session+"&profile=private&mode=archive", copy.Member, nil, true, 200)
			manifest, files := verifySnapshot(t, again)
			if !bytes.Equal(files["media/"+snapshotID(asset.ID)+"/original"], imageBytes.Bytes()) {
				t.Fatal("lost original")
			}
			var fog, archived bool
			for path, body := range files {
				if strings.HasPrefix(path, "fog/") && len(body) > 0 {
					if path == "fog/"+snapshotID(grid.ID)+".jsonl" || !bytes.Contains(body, []byte("alice")) {
						t.Fatal("shared grid or missing exploration")
					}
					fog = true
				}
				if strings.HasPrefix(path, "history/archiveRecord/") && bytes.Contains(body, []byte("history-only")) {
					archived = true
				}
			}
			if fog != (mode != "template") || archived != (mode == "archive") || (manifest.History.Actions.Count == 1) != (mode == "archive") || (manifest.History.StandaloneRolls == 1) != (mode == "archive") {
				t.Fatalf("fog %t, history %t %+v", fog, archived, manifest.History)
			}
		})
	}
}
