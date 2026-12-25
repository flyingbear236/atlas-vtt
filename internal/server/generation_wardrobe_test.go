package server

import (
	"bytes"
	"encoding/json"
	defs "planar/internal/definition"
	"planar/internal/raster"
	"planar/internal/testutil"
	"reflect"
	"testing"
)

func TestWardrobeTransport(t *testing.T) {
	f := generationFixture(t)
	ss := f.session
	asset, err := raster.Prepare(f.root, testutil.PipelinePNG(t, 32, 32), raster.AssetKindAvatar)
	if err != nil {
		t.Fatal(err)
	}
	f.server.mu.Lock()
	ss.AppearancePacks = map[string]string{"mage.json": wardrobeFixture("mage"), "guard.json": wardrobeFixture("guard")}
	if err = ss.compileAppearancePacks(); err != nil {
		f.server.mu.Unlock()
		t.Fatal(err)
	}
	r, err := MergeDefinitionRegistries(sessionRegistries(ss))
	if err != nil {
		f.server.mu.Unlock()
		t.Fatal(err)
	}
	hero, err := r.GenerateCharacter("hero", "commoner", GenerationOverrides{Tags: map[string]any{"profession": "mage", "species": "cat", "age": "adult"}}, "mage")
	if err != nil {
		f.server.mu.Unlock()
		t.Fatal(err)
	}
	hero.Persistent = true
	ss.CharacterInstances["hero"] = hero
	png := r.duplicateCharacter(hero, "png", ss.Ruleset)
	png.AvatarAssetID = &asset.ID
	ss.Assets[asset.ID] = asset
	ss.CharacterInstances["png"] = png
	f.server.dirty = true
	err = f.server.saveLocked()
	f.server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	gm := actionConnection(t, f, f.gm)
	query := func(intent genJSON) json.RawMessage {
		t.Helper()
		sendCommand(t, gm, genJSON{"type": "generationQuery", "generation": intent})
		msg := read(t, gm, "generationResult")
		if msg["problem"] != nil {
			t.Fatalf("%s", msg["problem"])
		}
		return msg["result"]
	}
	apply := func(seq int, intent genJSON) json.RawMessage {
		t.Helper()
		sendCommand(t, gm, genJSON{"type": "wardrobeApply", "client": "dress", "seq": seq, "generation": intent})
		ack := read(t, gm, "ack")
		if ack["generation"] == nil {
			t.Fatalf("%s", ack)
		}
		return ack["generation"]
	}
	if !bytes.Contains(query(genJSON{"op": "outfits", "ids": []string{"hero"}}), []byte("test.guard:coat")) {
		t.Fatal("catalog")
	}
	intent := genJSON{"op": "try", "tokenIds": []string{"token-a"}, "ids": []string{"hero", "png"}, "change": genJSON{"mode": "manual", "outfit": "test.guard:coat"}}
	var page struct {
		PreviewID string
		Items     []wardrobeTarget
	}
	if err = json.Unmarshal(query(intent), &page); err != nil || len(page.Items) != 2 || page.Items[0].Status != "ready" || page.Items[1].Status != "manual_confirmation" {
		t.Fatal(err, page)
	}
	confirm := genJSON{"previewId": page.PreviewID}
	if got := apply(1, confirm); !bytes.Contains(got, []byte("manual_confirmation")) {
		t.Fatal(string(got))
	}
	f.server.mu.Lock()
	if ss.CharacterInstances["hero"].Appearance.Outfit != hero.Appearance.Outfit {
		t.Error("partial commit")
	}
	live := cloneCharacterInstance(hero)
	live.ResourceCurrent["hp"] = defs.IntegerStatValue(7)
	ss.CharacterInstances["hero"] = live
	ss.CharacterRevision++
	f.server.mu.Unlock()
	confirm["ids"] = []string{"hero"}
	ack := apply(2, confirm)
	if !bytes.Contains(ack, []byte("ready")) || !bytes.Equal(ack, apply(2, confirm)) {
		t.Fatal(string(ack))
	}
	f.server.mu.Lock()
	changed := ss.CharacterInstances["hero"]
	undo, _, version := ss.editTops(f.sceneA.ID, "gm")
	f.server.mu.Unlock()
	if changed.Appearance.Outfit != "test.guard:coat" || changed.Generation.tag("profession") != "mage" || changed.Appearance.BodyHash != hero.Appearance.BodyHash || !reflect.DeepEqual(lookOf(hero).apply(changed), live) {
		t.Fatal("mechanics or identity changed")
	}
	if undo == nil {
		t.Fatal("missing history")
	}
	sendCommand(t, gm, genJSON{"type": "editorUndo", "client": "undo", "seq": 1, "sceneId": f.sceneA.ID, "editor": editorRequest{ID: undo.ID, Version: version}})
	if msg := read(t, gm, "ack"); len(msg["error"]) > 2 {
		t.Fatalf("%s", msg)
	}
	f.server.mu.Lock()
	if !reflect.DeepEqual(ss.CharacterInstances["hero"], live) {
		t.Error("undo changed mechanics")
	}
	f.server.mu.Unlock()
	if got := apply(3, genJSON{"ids": []string{"hero"}, "change": genJSON{"mode": "outfit"}}); !bytes.Contains(got, []byte("no_alternative")) {
		t.Fatal(string(got))
	}
	if err = json.Unmarshal(query(intent), &page); err != nil {
		t.Fatal(err)
	}
	quick := genJSON{"ids": []string{"hero", "png"}, "change": intent["change"], "replaceManual": true}
	if got := apply(4, quick); !bytes.Contains(got, []byte("ready")) {
		t.Fatal(string(got))
	}
	confirm["previewId"] = page.PreviewID
	if got := apply(5, confirm); !bytes.Contains(got, []byte("revision_conflict")) {
		t.Fatal(string(got))
	}
	if got := apply(6, genJSON{"ids": []string{"png"}, "change": genJSON{"mode": "restore"}}); !bytes.Contains(got, []byte("ready")) {
		t.Fatal(string(got))
	}
	if got := apply(7, genJSON{"ids": []string{"png"}, "change": genJSON{"mode": "auto"}}); !bytes.Contains(got, []byte("manual_confirmation")) {
		t.Fatal(string(got))
	}
	if got := apply(8, genJSON{"ids": []string{"hero"}, "change": genJSON{"mode": "auto"}}); !bytes.Contains(got, []byte("ready")) {
		t.Fatal(string(got))
	}
	if state := query(genJSON{"op": "wardrobe", "ids": []string{"hero"}}); !bytes.Contains(state, []byte("test.mage:coat")) || bytes.Contains(state, []byte("test.guard:coat")) {
		t.Fatal(string(state))
	}
	if got := apply(9, genJSON{"ids": []string{"hero"}, "change": intent["change"]}); !bytes.Contains(got, []byte("ready")) {
		t.Fatal(string(got))
	}
	gm.Close()
	f.host.Close()
	restarted := testServer(t, f.root)
	after := restarted.sessions[ss.ID]
	if after == nil || after.CharacterInstances["hero"].Appearance.Outfit != "test.guard:coat" || after.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 7 || effectiveCharacterAvatar(after, after.CharacterInstances["png"], r) != asset.ID {
		t.Fatal("restore")
	}
}
