package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"planar/internal/raster"
)

func TestCharacterPortraitAssignmentAndProjection(t *testing.T) {
	s, ss, gm := diagnosticFixture(t, diagnosticScale{"portrait", 1, 1, 2, 0, 0, 0})
	id := "character-0000"
	player := ss.Members["player"]
	outsider := &Member{ID: "viewer", Role: "player"}
	ss.Members[outsider.ID] = outsider
	ss.Keys = map[string]string{"owner": player.ID, "viewer": outsider.ID, "gm-key": gm.ID}
	portrait := raster.Asset{ID: "portrait-a", Kind: raster.AssetKindScene, RepresentationVersion: raster.UniversalRepresentationVersion, Width: 600, Height: 1200, RetentionPolicy: raster.AssetReclaimable}
	private := portrait
	private.ID = "portrait-private"
	ss.Assets[portrait.ID], ss.Assets[private.ID] = portrait, private
	ss.MemberMedia = map[string]map[string]bool{player.ID: {portrait.ID: true}}
	save := func(key string, fields map[string]any) int {
		t.Helper()
		fields["characterId"] = id
		data, _ := json.Marshal(fields)
		req := httptest.NewRequest("POST", "/api/media-library/character-artwork?session="+ss.ID, strings.NewReader(string(data)))
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		s.setCharacterPortrait(w, req)
		return w.Code
	}
	set := func(key, asset, text string, keep bool) int {
		return save(key, map[string]any{"assetId": asset, "text": text, "keepImage": keep})
	}
	before, err := characterSnapshotForMember(ss, player, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if code := set("viewer", portrait.ID, "Not allowed", false); code != 403 {
		t.Fatalf("unowned character: %d", code)
	}
	if code := set("owner", private.ID, "Not allowed", false); code != 403 {
		t.Fatalf("private image: %d", code)
	}
	if code := set("owner", portrait.ID, "Public portrait", false); code != 200 {
		t.Fatalf("owner update: %d", code)
	}
	next, err := buildCharacterSnapshot(ss, player, id, 1, false, &before)
	if err != nil {
		t.Fatal(err)
	}
	if next.PortraitAssetID != portrait.ID || next.Instance.PortraitText != "Public portrait" || next.Effective.AvatarAssetID != before.Effective.AvatarAssetID {
		t.Fatal("portrait should update independently of avatar")
	}
	if avatarAssetVisibleTo(ss, outsider, portrait.ID) {
		t.Fatal("private portrait should not be directly visible to non-owner")
	}
	if code := set("owner", "", "Text only update", true); code != 200 || characterPortraitAsset(ss, ss.CharacterInstances[id]) != portrait.ID {
		t.Fatalf("keep image: %d", code)
	}
	if code := set("gm-key", "", "", false); code != 200 || characterPortraitAsset(ss, ss.CharacterInstances[id]) != "" {
		t.Fatalf("remove image: %d", code)
	}
	if code := save("owner", map[string]any{"assetId": portrait.ID, "avatarAssetId": private.ID}); code != 403 {
		t.Fatalf("inaccessible avatar: %d", code)
	}
	if instance := ss.CharacterInstances[id]; instance.PortraitAssetID != "" || instance.AvatarAssetID != nil {
		t.Fatal("invalid avatar left a partial update")
	}
	if code := save("owner", map[string]any{"assetId": portrait.ID, "avatarAssetId": portrait.ID, "text": "Public text"}); code != 200 {
		t.Fatalf("combined image update: %d", code)
	}
	if code := save("owner", map[string]any{"avatarAssetId": "", "keepImage": true}); code != 200 {
		t.Fatalf("remove avatar: %d", code)
	}
	if instance := ss.CharacterInstances[id]; instance.PortraitAssetID != portrait.ID || instance.PortraitText != "Public text" || instance.AvatarAssetID == nil || *instance.AvatarAssetID != "" {
		t.Fatal("removing the avatar changed the background or its text")
	}
	if code := save("owner", map[string]any{"resetAvatar": true, "keepImage": true}); code != 200 || ss.CharacterInstances[id].AvatarAssetID != nil {
		t.Fatalf("restore inheritance: %d", code)
	}
}

func TestCharacterGeneratedAvatarIndependentOfBackground(t *testing.T) {
	background := raster.Asset{ID: "background", Kind: raster.AssetKindScene, RepresentationVersion: raster.UniversalRepresentationVersion}
	presetAvatar := raster.Asset{ID: "preset-avatar", Kind: raster.AssetKindAvatar}
	ss := &Session{Assets: map[string]raster.Asset{background.ID: background, presetAvatar.ID: presetAvatar}}
	record := new(appearanceRecord)
	c := CharacterInstance{Appearance: record, PortraitAssetID: background.ID}
	if avatar := resolveCharacterArtwork(ss, c, nil, ss.Ruleset).AssetID; avatar != "" || displayedAppearance(c, avatar) != record {
		t.Fatal("the background replaced the saved appearance")
	}
	preset := &CharacterPresetDefinition{AvatarAssetID: presetAvatar.ID}
	c = WithAvatarOverride(c, "")
	avatar := resolveCharacterArtwork(ss, c, preset, ss.Ruleset).AssetID
	if avatar != "" || displayedAppearance(c, avatar) != c.Appearance {
		t.Fatal("removing the avatar did not restore the saved appearance")
	}
	c = ResetAvatarOverride(c)
	if avatar := resolveCharacterArtwork(ss, c, preset, ss.Ruleset).AssetID; avatar != presetAvatar.ID || displayedAppearance(c, avatar) != nil {
		t.Fatal("restoring inheritance did not resolve the preset avatar")
	}
}

func TestCharacterHoverVisibleTokenGrant(t *testing.T) {
	s, ss, gm := diagnosticFixture(t, diagnosticScale{"hover", 1, 1, 2, 0, 0, 0})
	id := "character-0000"
	scene := ss.Scenes["scene"]
	viewer := &Member{ID: "viewer", Role: "player"}
	ss.Members[viewer.ID] = viewer
	asset := raster.Asset{ID: "portrait-a", Kind: raster.AssetKindScene, RepresentationVersion: raster.UniversalRepresentationVersion, Width: 600, Height: 1200}
	ss.Assets[asset.ID] = asset
	instance := ss.CharacterInstances[id]
	instance.PortraitAssetID, instance.PortraitText = asset.ID, "Public"
	description := "Character description"
	if _, err := setCharacterDescription(&instance, &description); err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[id] = instance
	p := &peer{member: viewer, sceneID: scene.ID, floorID: firstFloorID(scene), region: &SceneRegion{Left: 0, Top: 0, Right: 500, Bottom: 500}, out: make(chan any, 1)}
	c := Command{SceneID: scene.ID, TokenID: id, Seq: 1}
	send := func() map[string]any { s.sendCharacterHover(ss, p, c); return (<-p.out).(map[string]any) }
	msg := send()
	if msg["text"] != "Public" || msg["avatarFallback"] != nil {
		t.Fatal(msg)
	}
	media, ok := msg["media"].(map[string]any)
	if !ok {
		t.Fatal(msg)
	}
	grant, ok := media["grant"].(string)
	if !ok || !validObjectMediaGrant(ss, viewer, asset.ID, grant) || validObjectMediaGrant(ss, gm, asset.ID, grant) {
		t.Fatal("invalid member-scoped grant")
	}
	token := scene.Tokens[id]
	token.Hidden = true
	scene.Tokens[id] = token
	if msg = send(); msg["media"] != nil || msg["text"] != nil || msg["avatarFallback"] != nil {
		t.Fatal("hidden token disclosed portrait")
	}
	token.Hidden = false
	scene.Tokens[id] = token
	p.region = &SceneRegion{Left: 1000, Top: 1000, Right: 1500, Bottom: 1500}
	if msg = send(); msg["media"] != nil || msg["avatarFallback"] != nil {
		t.Fatal("unloaded token disclosed portrait")
	}
	p.region = &SceneRegion{Left: 0, Top: 0, Right: 500, Bottom: 500}
	instance.PortraitAssetID = ""
	ss.CharacterInstances[id] = instance
	if msg = send(); msg["media"] != nil || msg["avatarFallback"] != true || msg["text"] != "Public" {
		t.Fatal(msg)
	}
	p.member = ss.Members["player"]
	if msg = send(); msg["avatarFallback"] != true || msg["text"] != description+"\n\nPublic" {
		t.Fatal(msg)
	}
	p.member = viewer
	token.OwnerIDs = nil
	scene.Tokens[id] = token
	if msg = send(); msg["avatarFallback"] != true || msg["text"] != description+"\n\nPublic" {
		t.Fatal(msg)
	}
	scene.Published = false
	if msg = send(); msg["text"] != nil || msg["avatarFallback"] != nil {
		t.Fatal("unpublished scene disclosed portrait")
	}
}

// A projection with unchanged inventory and stats must still refresh artwork.
// Exercise the real save handler and delta generation, not a mutated client fixture.
func TestSheetArtworkRefreshesCachedProjection(t *testing.T) {
	s, ss, gm := diagnosticFixture(t, diagnosticScale{"sheet-art", 1, 1, 2, 2, 1, 0})
	ss.Keys = map[string]string{"gm-key": gm.ID, "player-key": "player"}
	asset := raster.Asset{ID: "gear-art", Kind: raster.AssetKindScene, RepresentationVersion: raster.UniversalRepresentationVersion, Width: 256, Height: 256, RetentionPolicy: raster.AssetReclaimable}
	ss.Assets[asset.ID] = asset
	cid := "character-0000"
	project := func(previous *characterSnapshot) characterSnapshot {
		t.Helper()
		snapshot, err := buildCharacterSnapshot(ss, gm, cid, 1, false, previous)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	set := func(key, kind, id, artwork string, status int) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"kind": kind, "id": id, "assetId": artwork})
		req := httptest.NewRequest("POST", "/api/media-library/sheet-artwork?session="+ss.ID, strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+key)
		out := httptest.NewRecorder()
		s.setSheetArtwork(out, req)
		if out.Code != status {
			t.Fatalf("artwork %s: %d != %d: %s", id, out.Code, status, out.Body.String())
		}
	}
	before := project(nil)
	before.CharacterSequence = 1
	set("player-key", "item", "gear", asset.ID, 403)
	set("gm-key", "item", "gear", asset.ID, 200)
	after := project(&before)
	after.CharacterSequence = 2
	for _, item := range after.Instance.Inventory {
		if before.ItemDetails[item.ID].ArtworkAssetID != "" || after.ItemDetails[item.ID].ArtworkAssetID != asset.ID {
			t.Fatalf("stale item artwork for %s", item.ID)
		}
	}
	assertDeltaProjection(t, before, characterDeltaMessage{Revision: after.Revision, CharacterSequence: after.CharacterSequence, Changes: characterSnapshotChanges(before, after)}, after)
	// The effect UI uses an effect.-prefixed ID, while the definitions and grants use bare IDs.
	set("gm-key", "effect", "effect.item_bonus", asset.ID, 200)
	withEffect := project(&after)
	effects := withEffect.ItemDetails["item-0000"].Effects
	if len(effects) == 0 || effects[0].ArtworkAssetID != asset.ID {
		t.Fatal("effect artwork was not refreshed")
	}
	if !sheetArtworkVisibleTo(ss, ss.Members["player"], asset.ID) {
		t.Fatal("owner cannot access assigned artwork")
	}
	// Verify actual persisted data rather than only the in-memory state.
	raw, err := readTestSnapshot(s.root)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	var art struct{ ItemArtwork, EffectArtwork map[string]string }
	if err := json.Unmarshal(saved[ss.ID], &art); err != nil {
		t.Fatal(err)
	}
	if art.ItemArtwork["gear"] != asset.ID || art.EffectArtwork["item_bonus"] != asset.ID {
		t.Fatal("artwork was not persisted")
	}
	set("gm-key", "item", "gear", "", 200)
	cleared := project(&withEffect)
	if cleared.ItemDetails["item-0000"].ArtworkAssetID != "" {
		t.Fatal("removed artwork remains in projection")
	}
}
