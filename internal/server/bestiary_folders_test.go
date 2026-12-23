package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestBestiaryFolderDefaults(t *testing.T) {
	for _, path := range []string{"..", "a/../b", "x//y", "/root", "a/", "a\\b", " a", strings.Repeat("x/", 12) + "z"} {
		if validBestiaryPath(path) {
			t.Fatal(path)
		}
	}
	if _, err := CompileRulesetFiles(map[string]string{"bad.toml": "[preset.a]\nname='A'\nfolder='../bad'"}); err == nil {
		t.Fatal("invalid folder accepted")
	}
	data, err := os.ReadFile("ATLAS-CS2-v15-bestiary-folders.toml")
	if err != nil {
		t.Fatal(err)
	}
	packs := map[string]string{}
	for _, name := range []string{"atlas-appearance-modern-bandit-core-v3.json", "atlas-appearance-modern-soldier-core-v3.json"} {
		source, err := os.ReadFile("appearance dlc/" + name)
		if err != nil {
			t.Fatal(err)
		}
		packs[name] = string(source)
	}
	var ss Session
	ss.AppearancePacks = packs
	if err := ss.compileAppearancePacks(); err != nil {
		t.Fatal(err)
	}
	rules, err := ss.Ruleset.compileFiles(map[string]string{"rules.toml": string(data)}, true)
	if err != nil {
		t.Fatal(err)
	}
	reg := EffectiveRegistry{Presets: rules.Registry.Presets}
	if len(reg.Presets) < 32 {
		t.Fatal(len(reg.Presets))
	}
	for id, p := range reg.Presets {
		if ss.Bestiary.path("p:"+id, p) == "" || p.V04 != nil && p.V04.Values()["folder"] != nil {
			t.Fatal(id)
		}
	}
	change := func(op, path, target string, ids ...string) {
		t.Helper()
		next, err := ss.changeBestiary(bestiaryOperation{Tab: "presets", Operation: op, Path: path, Target: target, IDs: ids}, reg)
		if err != nil {
			t.Fatal(err)
		}
		ss.Bestiary = next
	}
	change("rename", "Контртеррористы", "КТ")
	if ss.Bestiary.Items["p:ct_sniper"].Path != "КТ/Снайперы" {
		t.Fatal(ss.Bestiary)
	}
	change("move", "", "", "ct_sniper", "ct_support")
	change("delete", "КТ", "")
	for _, id := range []string{"ct_sniper", "ct_support", "ct_rifle"} {
		if ss.Bestiary.path("p:"+id, reg.Presets[id]) != "" {
			t.Fatal("default folder resurrected", id)
		}
	}
	if reg.Presets["ct_sniper"].Source.Values()["folder"] != "Контртеррористы/Снайперы" {
		t.Fatal("modified ruleset")
	}
}

func TestBestiaryFolderHistory(t *testing.T) {
	s := testServer(t, t.TempDir())
	host := httptest.NewServer(s.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Bestiary"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "test"})
	rules, err := CompileRulesetFiles(map[string]string{"test.toml": "[preset.a]\nname='A'\nfolder='Pack'\n[preset.b]\nname='B'\nfolder='Pack'"})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	ss := s.sessions[gm["session"]]
	ss.Ruleset = rules
	sc := firstScene(ss)
	s.dirty = true
	err = s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	op := bestiaryOperation{SceneID: sc.ID, Registry: ss.RegistryRevision, Tab: "presets", Operation: "move", IDs: []string{"a", "b"}}
	const path = "/api/bestiary/folders"
	if status, _ := presetEditorHTTP(t, host.URL, path, player, op); status != 403 {
		t.Fatalf("player: %d", status)
	}
	if status, body := presetEditorHTTP(t, host.URL, path, gm, op); status != 200 {
		t.Fatalf("%d: %s", status, body)
	}
	if status, _ := presetEditorHTTP(t, host.URL, path, gm, op); status != 409 {
		t.Fatalf("stale: %d", status)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &peer{session: ss.ID, sceneID: sc.ID, member: ss.Members[ss.Keys[gm["key"]]], out: make(chan any, 256)}
	for i, kind := range []string{"editorUndo", "editorRedo"} {
		head, redo, version := ss.editTops(sc.ID, p.member.ID)
		if i == 1 {
			head = redo
		}
		file, err := s.database.Load()
		if err != nil {
			t.Fatal(err)
		}
		saved := file.Sessions[ss.ID]
		if saved.Bestiary.Revision != uint64(i+1) || len(saved.Bestiary.Items) != 2*(1-i) {
			t.Fatalf("durable state before %s: %+v", kind, saved.Bestiary)
		}
		if head == nil || head.Kind != bestiaryEdit {
			t.Fatalf("missing head %s", kind)
		}
		s.command(ss, p, Command{Type: kind, Client: "traverse", Seq: uint64(i + 1), SceneID: sc.ID, Editor: &editorRequest{ID: head.ID, Version: version}})
		if ss.Bestiary.Revision != uint64(i+2) || len(ss.Bestiary.Items) != 2*i {
			t.Fatalf("%s: %+v %+v", kind, ss.Bestiary, ss.Receipts)
		}
	}
}

func TestBestiaryFolderRulesetReplacement(t *testing.T) {
	s := testServer(t, t.TempDir())
	host := httptest.NewServer(s.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Organized"})
	install := func(folder string) {
		t.Helper()
		files := map[string]string{"group.toml": fmt.Sprintf("[preset.a]\nname='A'\nfolder='%s'\n[preset.b]\nname='B'\nfolder='%s'", folder, folder)}
		status, body := rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/preview", gm, files, nil)
		var preview definitionPreviewResponse
		if status != 200 || json.Unmarshal(body, &preview) != nil {
			t.Fatalf("preview: %d %s", status, body)
		}
		query := url.Values{"expectedRevision": {fmt.Sprint(preview.RegistryRevision)}, "digest": {preview.Digest}, "key": {"install-" + folder}}
		if status, body = rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/apply", gm, files, query); status != 200 {
			t.Fatalf("apply: %d %s", status, body)
		}
	}
	install("Initial")
	s.mu.Lock()
	ss := s.sessions[gm["session"]]
	req := bestiaryOperation{SceneID: firstScene(ss).ID, Registry: ss.RegistryRevision, Tab: "presets", Operation: "move", IDs: []string{"a"}}
	s.mu.Unlock()
	if status, body := presetEditorHTTP(t, host.URL, "/api/bestiary/folders", gm, req); status != 200 {
		t.Fatalf("move: %d %s", status, body)
	}
	install("Updated")
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := s.database.Load()
	if err != nil {
		t.Fatal(err)
	}
	saved := file.Sessions[ss.ID]
	entries := bestiaryEntries(saved, req.SceneID, EffectiveRegistry{Presets: saved.Ruleset.Registry.Presets})
	if len(entries) != 2 || entries[0].ID != "a" || entries[0].Folder != "" || entries[1].Folder != "Updated" {
		t.Fatalf("replacement lost placement or author defaults: %+v", entries)
	}
}

func TestBestiaryFolderSavedCharacters(t *testing.T) {
	ss := Session{CharacterInstances: map[string]CharacterInstance{"same": {Persistent: true}, "temporary": {}}}
	ss.Bestiary.Dirs = map[string]bool{"c:Pack": true}
	ss.Bestiary.Items = map[string]bestiaryPlacement{"p:same": {"Original"}}
	op := bestiaryOperation{Tab: "away", Operation: "move", Target: "Pack", IDs: []string{"same", "temporary"}}
	if _, err := ss.changeBestiary(op, EffectiveRegistry{}); err == nil || len(ss.Bestiary.Items) != 1 {
		t.Fatal("partially moved an invalid batch")
	}
	op.IDs = op.IDs[:1]
	next, err := ss.changeBestiary(op, EffectiveRegistry{})
	if err != nil || next.Items["c:same"].Path != "Pack" || next.Items["p:same"].Path != "Original" {
		t.Fatalf("independent placements: %+v %v", next, err)
	}
}

func TestBestiaryFolderSnapshots(t *testing.T) {
	f := newSnapshotFixture(t)
	s := f.a.local
	var err error
	s.owned(func() {
		ss := s.sessions[f.cid]
		ss.Bestiary = bestiaryFolders{Revision: 2, Dirs: map[string]bool{"p:Empty": true}, Items: map[string]bestiaryPlacement{"c:wolf-1": {"Wolves"}, "p:enemy": {"Bandits"}}}
		s.dirty = true
		err = s.saveCampaignLocked(ss)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []SnapshotMode{SnapshotTemplate, SnapshotSavegame, SnapshotArchive} {
		var out bytes.Buffer
		if err := f.h.exportCampaignSnapshot(f.r, mode, snapshotPrivate, &out); err != nil {
			t.Fatal(err)
		}
		restored := readSnapshotForTest(t, out.Bytes())
		folders := restored.Bestiary
		if !folders.Dirs["p:Empty"] || folders.Items["p:enemy"].Path != "Bandits" || (folders.Items["c:wolf-1"].Path == "Wolves") != (mode != SnapshotTemplate) {
			t.Fatalf("%s: %+v", mode, folders)
		}
	}
}
