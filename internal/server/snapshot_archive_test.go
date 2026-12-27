package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"planar/internal/dice"
	"planar/internal/maptools"
	"planar/internal/raster"
)

type snapshotFixture struct {
	h                                                *campaignHub
	a                                                *campaignActor
	r                                                *http.Request
	cid, sid, gm, key, invite, source, derived, grid string
}

func newSnapshotFixture(t *testing.T) snapshotFixture {
	t.Helper()
	root := t.TempDir()
	rules, err := ParseRulesetTOML(testRulesetTOML("snapshot", "1"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := openTestServer(t, root, rules)
	if err != nil {
		t.Fatal(err)
	}
	ss := createSessionForStorageTest(t, s, "snapshot test")
	addPersistedCharacterFixture(t, s, ss)
	sc := firstScene(ss)
	f := snapshotFixture{cid: ss.ID, sid: sc.ID, invite: ss.Invite, grid: id()}
	for key, mid := range ss.Keys {
		if memberIsGM(ss.Members[mid]) {
			f.key, f.gm = key, mid
		}
	}
	f.r = httptest.NewRequest("GET", "/internal?session="+ss.ID, nil)
	f.r.Header.Set("Authorization", "Bearer "+f.key)
	extra := sc.Floors[firstFloorID(sc)]
	extra.ID, extra.Name, extra.Order = "upper", "Upper", 1
	sc.Floors[extra.ID] = extra
	addFloorLayers(sc, extra.ID)
	sc.Fog = &fogGrid{ID: f.grid, Step: 1}
	sc.ObstacleSettings.FieldOfView = true
	sc.ObstacleSettings.FogOfWar = true
	put := func(body string) string {
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
		dir := filepath.Join(root, "assets", hash)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"original": body, "image.png": "discard-tile-cache"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		ss.Assets[hash] = raster.Asset{ID: hash, SourceID: hash, Width: 1, Height: 1, Kind: raster.AssetKindScene, RenderMode: raster.RenderModeBitmap, RepresentationVersion: raster.RepresentationVersion, RetentionPolicy: raster.AssetReclaimable, Filename: "image.png", MimeType: "image/png"}
		return hash
	}
	f.source = put("snapshot original")
	f.derived = put("rotated")
	asset := ss.Assets[f.derived]
	asset.Provenance = &raster.AssetProvenance{SourceAssetID: f.source, Operation: "fixRotation", RecipeHash: "hash", RecipeVersion: "v1", Transform: raster.Transform{Rotation: 37}}
	ss.Assets[asset.ID] = asset
	ss.MediaLibrary.Files = map[string]CampaignMediaEntry{"image.png": {AssetID: f.derived, AddedAt: 1}}
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	createSessionForStorageTest(t, s, "foreign-campaign-secret")
	f.h = startTestActors(t, s)
	f.a, err = f.h.acquire(f.cid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.a.release)
	return f
}

func verifySnapshot(t *testing.T, data []byte) (snapshotManifest, map[string][]byte) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, entry := range z.File {
		if !filepath.IsLocal(entry.Name) || files[entry.Name] != nil {
			t.Fatalf("invalid path %s", entry.Name)
		}
		in, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name] = content
	}
	var m snapshotManifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != "atlas.campaign" || m.Version != 1 || m.Profile != snapshotPrivate || m.PlayerLinks != "explicit-remap" || len(m.Files) != len(files)-1 {
		t.Fatalf("invalid manifest %+v", m)
	}
	for _, file := range m.Files {
		body, ok := files[file.Path]
		if !ok || int64(len(body)) != file.Bytes || fmt.Sprintf("%x", sha256.Sum256(body)) != file.SHA256 {
			t.Fatalf("bad checksum %s", file.Path)
		}
	}
	return m, files
}

func TestCampaignSnapshotModes(t *testing.T) {
	f := newSnapshotFixture(t)
	var saveErr error
	s := f.a.local
	s.owned(func() {
		ss := s.sessions[f.cid]
		sc := ss.Scenes[f.sid]
		// The journal retains the last 500 actions. Two earlier rolls and
		// the first three action revisions are no longer available.
		ss.ActionRevision = MaxRollHistory + 3
		for i := uint64(4); i <= ss.ActionRevision; i++ {
			ss.ActionHistory = append(ss.ActionHistory, actionJournalEntry{
				ActionEvent: ActionEvent{Revision: i, SceneID: f.sid, ExecutionID: fmt.Sprint(i), UserID: f.gm, CharacterID: "wolf-1", ActionID: "bite", Timestamp: time.Unix(int64(i), 0)},
				Stream:      f.gm + ":private-client", Seq: i, Digest: strings.Repeat("a", 64), Details: json.RawMessage("{}"),
			})
		}
		ss.ActionHistory[0].Roll = &ActionExecutionRoll{}
		ss.RollHistory = []dice.RollEvent{{ID: "roll-id", SceneID: f.sid, UserID: f.gm, AuthorName: "GM", Count: 1, Sides: 6, Results: []int{4}, Total: 4, Timestamp: time.Unix(1, 0)}}
		ss.RollRevision = 4
		ss.Receipts = map[string]Receipt{"private-receipt": {Seq: 7}}
		s.dirty = true
		b := newChangeBuilder(ss, sc.ID, f.gm, Command{Type: "patchObstacles", Seq: 1}, "private-client", "private-digest", currentChangeRevisions(ss, sc.ID))
		b.full = true
		b.record(changeKey{SceneID: f.sid, Entity: "scene", ID: sc.ID, Component: "maneuver"}, nil, false, combatManeuver{ID: "history-only", Client: "private-client", Sequence: 9}, true)
		saveErr = b.save(s, ss)
		if saveErr != nil {
			return
		}
		for id, token := range sc.Tokens {
			token.X = 321
			sc.Tokens[id] = token
			sc.Revision++
			s.markTokenPose(ss, sc, id)
			s.dirty = true
		}
	})
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	for _, mode := range []SnapshotMode{SnapshotTemplate, SnapshotSavegame, SnapshotArchive} {
		t.Run(string(mode), func(t *testing.T) {
			var a, b bytes.Buffer
			for _, out := range []*bytes.Buffer{&a, &b} {
				if err := f.h.exportCampaignSnapshot(f.r, mode, snapshotPrivate, out); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(a.Bytes(), b.Bytes()) {
				t.Fatal("same state produced different archives")
			}
			m, files := verifySnapshot(t, a.Bytes())
			restored := readSnapshotForTest(t, a.Bytes())
			if restored.Ruleset.Metadata.ID != "snapshot" || restored.Ruleset.Files["ruleset.toml"].Source != string(testRulesetTOML("snapshot", "1")) || len(restored.Scenes) != 2 || len(restored.Assets) != 2 {
				t.Fatal("incomplete restoration")
			}
			if m.CampaignID != f.cid || m.Mode != mode {
				t.Fatal("wrong campaign or mode")
			}
			var pose, member, fog, rules, action, change bool
			for path, body := range files {
				for _, secret := range []string{f.key, f.invite, strings.Repeat("a", 64), "foreign-campaign-secret", "private-receipt", "private-client", "private-digest", "discard-tile-cache"} {
					if bytes.Contains(body, []byte(secret)) {
						t.Fatalf("private or cached data in %s", path)
					}
				}
				if strings.HasPrefix(path, "scenes/"+snapshotID(f.sid)+"/token/") {
					pose = true
					var token Token
					if err := json.Unmarshal(body, &token); err != nil || token.X != 321 {
						t.Fatalf("unflushed token %s", body)
					}
				}
				if strings.HasPrefix(path, "member/") {
					member = true
					if bytes.Contains(body, []byte(`"gm":`)) || bytes.Contains(body, []byte(`"role":`)) {
						t.Fatal("portable player reference granted access")
					}
				}
				fog = fog || strings.HasPrefix(path, "fog/")
				rules = rules || strings.HasSuffix(path, ".toml") && bytes.Contains(body, []byte("wolf"))
				action = action || strings.HasPrefix(path, "history/action/")
				change = change || strings.HasPrefix(path, "history/change/")
			}
			state, archive := mode != SnapshotTemplate, mode == SnapshotArchive
			if !rules || state != pose || state != member || state != fog || archive != action || archive != change || archive != (m.History != nil) {
				t.Fatalf("wrong composition rules=%v pose=%v member=%v fog=%v action=%v change=%v", rules, pose, member, fog, action, change)
			}
			if archive {
				h := m.History
				if h.Actions.First != 4 || h.Actions.Last != MaxRollHistory+3 || fmt.Sprint(h.Actions.Gaps) != "[[1 3]]" || h.Changes.Count != 1 || h.MissingRolls != 2 || h.StandaloneRolls != 1 {
					t.Fatalf("history coverage %+v", h)
				}
			}
			if string(files["media/"+snapshotID(f.source)+"/original"]) != "snapshot original" || string(files["media/"+snapshotID(f.derived)+"/original"]) != "rotated" || !bytes.Contains(files["media/"+snapshotID(f.derived)+"/asset.json"], []byte("fixRotation")) {
				t.Fatal("missing source, derivative or transformation")
			}
		})
	}
}

func TestCampaignSnapshotOpenCombatAndPermissions(t *testing.T) {
	f := newActionFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	installCompoundRules(t, ss)
	ss.CombatSettings.ActionRollMode = "manual"
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "token-goblin", Score: 10}}
	peerFor := func(mid string) *peer {
		return &peer{session: ss.ID, member: ss.Members[mid], sceneID: sc.ID, out: make(chan any, 64)}
	}
	s.command(ss, peerFor("gm"), Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "turn", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	s.command(ss, peerFor("alice"), Command{Type: "actionExecute", SceneID: sc.ID, Client: "private-manual", Seq: 1, ActionGeneration: ss.ActionGeneration, BattleContext: ss.combatContext(), Action: &ActionExecutionRequest{CharacterID: "hero", ActionID: "combined", ActorTokenID: "token-a", TargetTokenID: "token-goblin", Target: &ActionInstanceRef{CharacterID: "goblin"}}})
	if ss.battle == nil || ss.battle.Open == "" {
		t.Fatal(ss.Receipts["alice:private-manual"])
	}
	pending := ss.battle.Open
	h := startTestActors(t, s)
	req := httptest.NewRequest("GET", "/internal?session="+ss.ID, nil)
	req.Header.Set("Authorization", "Bearer alice-key")
	if err := h.exportCampaignSnapshot(req, SnapshotArchive, snapshotPrivate, io.Discard); !errors.Is(err, errSnapshotDenied) {
		t.Fatal("player read a GM snapshot", err)
	}
	req.Header.Set("Authorization", "Bearer gm-key")
	for _, mode := range []SnapshotMode{SnapshotSavegame, SnapshotArchive} {
		var out bytes.Buffer
		if err := h.exportCampaignSnapshot(req, mode, snapshotPrivate, &out); err != nil {
			t.Fatal(err)
		}
		_, files := verifySnapshot(t, out.Bytes())
		restored := readSnapshotForTest(t, out.Bytes())
		if restored.battle == nil || restored.battle.Open != pending || len(restored.battle.Steps) != 0 || restored.PendingActions[pending] == nil || restored.PendingActions[pending].CampaignID != restored.ID || restored.PendingActions[pending].OwnerID != "importer" {
			t.Fatal("lost waiting action or activated foreign history", mode)
		}
		if !bytes.Contains(files["battle.json"], []byte(pending)) || files["progress/"+snapshotID(pending)+".json"] == nil {
			t.Fatal("lost waiting action", mode)
		}
		if (files["history/battleStep/"+snapshotID(pending)+".json"] != nil) != (mode == SnapshotArchive) {
			t.Fatal("incorrect battle history", mode)
		}
		for name, body := range files {
			if bytes.Contains(body, []byte("private-manual")) || bytes.Contains(body, []byte("alice-key")) {
				t.Fatal("transport metadata in", name)
			}
		}
	}
}

func TestCampaignSnapshotMigration(t *testing.T) {
	f := newActionFixture(t)
	migrated := testServer(t, legacyTestSource(t, f.root))
	r := httptest.NewRequest("GET", "/internal?session="+f.session.ID, nil)
	r.Header.Set("Authorization", "Bearer gm-key")
	var before, after bytes.Buffer
	for _, tc := range []struct {
		s   *Server
		dst *bytes.Buffer
	}{{f.server, &before}, {migrated, &after}} {
		h := startTestActors(t, tc.s)
		if err := h.exportCampaignSnapshot(r, SnapshotSavegame, snapshotPrivate, tc.dst); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(before.Bytes(), after.Bytes()) {
		_, a := verifySnapshot(t, before.Bytes())
		_, b := verifySnapshot(t, after.Bytes())
		for name, body := range a {
			if name != "manifest.json" && !bytes.Equal(body, b[name]) {
				t.Errorf("changed file %s", name)
			}
		}
		t.Fatal("snapshot differs after JSON migration")
	}
}

func TestCampaignSnapshotBoundary(t *testing.T) {
	f := newSnapshotFixture(t)
	s := f.a.local
	var changeErr error
	s.owned(func() {
		sc := s.sessions[f.cid].Scenes[f.sid]
		for _, floor := range orderedFloors(sc) {
			for _, preview := range []bool{false, true} {
				o := testFogObservation(testFogRectangle(1, 1, 6, 6))
				o.audience = fogAudience{grid: *sc.Fog, floor: floor.ID, viewer: "player", preview: preview}
				if preview {
					o.audience.viewer = "preview-secret"
				}
				s.enqueueFog(o)
			}
		}
	})
	var out bytes.Buffer
	err := f.h.readSnapshot(context.Background(), f.cid, func(ctx context.Context, snap CampaignSnapshot) error {
		if f.h.exports.TryLock() {
			f.h.exports.Unlock()
			return errors.New("media lease missing")
		}
		if err := f.h.readSnapshot(ctx, f.cid, nil); !errors.Is(err, errCampaignBusy) {
			return errors.New("overlapping snapshot accepted")
		}
		// Change the live rows after the barrier and before reading any files.
		s.owned(func() {
			ss := s.sessions[f.cid]
			ss.Scenes[f.sid].Fog = newFogGrid(ss.Scenes[f.sid])
			s.dirty = true
			if changeErr = s.saveCampaignLocked(ss); changeErr != nil {
				return
			}
			delete(ss.Scenes, f.sid)
			ss.MediaLibrary.Files["image.png"] = CampaignMediaEntry{AssetID: f.source, AddedAt: 2}
			delete(ss.Assets, f.derived)
			s.dirty = true
			changeErr = s.saveCampaignLocked(ss)
		})
		if changeErr != nil {
			return changeErr
		}
		return snap.writeArchive(ctx, s.root, &out)
	})
	if err != nil {
		t.Fatal(err)
	}
	_, files := verifySnapshot(t, out.Bytes())
	fog := files["fog/"+snapshotID(f.grid)+".jsonl"]
	if !bytes.Contains(fog, []byte("player")) || !bytes.Contains(fog, []byte("upper")) || bytes.Count(fog, []byte("player")) < 2 || bytes.Contains(fog, []byte("preview-secret")) {
		t.Fatalf("incorrect exploration %q", fog)
	}
	if !bytes.Contains(files["scenes/"+snapshotID(f.sid)+"/scene.json"], []byte(f.grid)) || !bytes.Contains(files["media.json"], []byte(f.derived)) || string(files["media/"+snapshotID(f.derived)+"/original"]) != "rotated" {
		t.Fatal("snapshot mixed revisions")
	}
}

func TestCampaignSnapshotLimitsAndPaths(t *testing.T) {
	for _, id := range []string{"..", "../../escape", "CON", "A/b", "c:\\data", "floor", "Floor", "объект"} {
		path := snapshotID(id)
		if !filepath.IsLocal(path) || strings.ContainsAny(path, "/\\:") {
			t.Fatalf("unsafe path %q", path)
		}
	}
	if strings.EqualFold(snapshotID("Floor"), snapshotID("floor")) {
		t.Fatal("case-insensitive path collision")
	}
	left := int64(3)
	dst := snapshotBudget{&left, io.Discard}
	if _, err := dst.Write([]byte("abcd")); !errors.Is(err, errSnapshotLimit) || left != 3 {
		t.Fatal("oversized chunk accepted", err)
	}
	if _, err := dst.Write([]byte("abc")); err != nil || left != 0 {
		t.Fatal("exact size rejected", err)
	}
	w := snapshotWriter{assets: map[string]raster.Asset{"derived": {Provenance: &raster.AssetProvenance{SourceAssetID: "missing"}}}, required: map[string]bool{"derived": true}}
	if err := w.media(t.TempDir()); err == nil || !strings.Contains(err.Error(), "unregistered") {
		t.Fatal("missing source accepted", err)
	}
}

func TestCampaignSnapshotFailuresReleaseResources(t *testing.T) {
	f := newSnapshotFixture(t)
	check := func() {
		t.Helper()
		if f.h.snapshotBusy.Load() || len(f.h.exportJobs) != 0 || !f.h.exports.TryLock() {
			t.Fatal("leaked snapshot lease")
		}
		f.h.exports.Unlock()
	}
	var out bytes.Buffer
	for _, profile := range []string{"", "public"} {
		if err := f.h.exportCampaignSnapshot(f.r, SnapshotArchive, profile, &out); !errors.Is(err, errSnapshotDenied) {
			t.Fatal(err)
		}
	}
	bad := f.r.Clone(context.Background())
	bad.Header.Set("Authorization", "Bearer unknown")
	if err := f.h.exportCampaignSnapshot(bad, SnapshotArchive, snapshotPrivate, &out); !errors.Is(err, errSnapshotDenied) {
		t.Fatal(err)
	}
	if err := f.h.exportCampaignSnapshot(f.r, "unknown", snapshotPrivate, &out); err == nil {
		t.Fatal("unknown mode accepted")
	}
	check()
	err := f.h.readSnapshot(context.Background(), f.cid, func(ctx context.Context, snap CampaignSnapshot) error {
		delete(snap.Fog, f.grid)
		return snap.writeArchive(ctx, f.a.local.root, io.Discard)
	})
	if err == nil || !strings.Contains(err.Error(), "fog generation") {
		t.Fatal("missing fog was accepted", err)
	}
	check()
	ctx, cancel := context.WithCancel(context.Background())
	err = f.h.readSnapshot(ctx, f.cid, func(ctx context.Context, snap CampaignSnapshot) error {
		cancel()
		return snap.writeArchive(ctx, f.a.local.root, &out)
	})
	if err == nil {
		t.Fatal("cancelled snapshot succeeded")
	}
	check()
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	if err := f.h.exportCampaignSnapshot(f.r.WithContext(expired), SnapshotSavegame, snapshotPrivate, &out); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	check()
	if err := os.WriteFile(filepath.Join(f.a.local.root, "assets", f.source, "original"), []byte("wrong media"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.h.exportCampaignSnapshot(f.r, SnapshotSavegame, snapshotPrivate, &out); err == nil || out.Len() != 0 {
		t.Fatal("published incomplete archive")
	}
	check()
}
