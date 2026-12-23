package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"planar/internal/maptools"
)

func TestRulesetReplacementConfirmsDependentCharacters(t *testing.T) {
	root := t.TempDir()
	server := testServer(t, root)
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Switch mechanics"})
	player := post(t, host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	preview := func(files map[string]string) definitionPreviewResponse {
		t.Helper()
		status, data := rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/preview", gm, files, nil)
		if status != http.StatusOK {
			t.Fatalf("preview: %d %s", status, data)
		}
		var p definitionPreviewResponse
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	apply := func(files map[string]string, p definitionPreviewResponse, digest string, expected int) {
		t.Helper()
		query := url.Values{
			"expectedRevision": {fmt.Sprint(p.RegistryRevision)}, "digest": {p.Digest},
			"key": {fmt.Sprint("replace-", p.RegistryRevision)}, "impactDigest": {digest},
		}
		status, data := rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/apply", gm, files, query)
		if status != expected {
			t.Fatalf("apply: %d, want %d: %s", status, expected, data)
		}
	}
	first := map[string]string{"fast.toml": `
[stat.speed]
default = 6
[character.alpha]
name = "Alpha"
[character.alpha.stat.speed]
base = 7
[character.beta]
name = "Beta"
[character.gamma]
name = "Gamma"
`}
	second := map[string]string{"health.toml": `
[stat.health]
default = 12
[character.alpha]
name = "Alpha updated"
[character.alpha.stat.health]
base = 12
`}
	apply(first, preview(first), "", http.StatusOK)

	server.mu.Lock()
	ss := server.sessions[gm["session"]]
	owner := ss.Keys[player["key"]]
	scene := firstScene(ss)
	scene.Name = "First scene"
	other := newScene(id(), "Second scene")
	ss.Scenes[other.ID] = other
	place := func(scene *Scene, tokenID, characterID string, owners []string) {
		floor := firstFloorID(scene)
		scene.Tokens[tokenID] = Token{ID: tokenID, FloorID: floor, LayerID: layerIDByKind(scene, floor, layerKindTokens),
			Size: 50, Opacity: 1, CharacterInstanceID: characterID, OwnerIDs: owners}
		scene.rebuildRuntime()
		rebuildCharacterReferences(ss)
	}
	place(scene, "placed", "alpha", []string{owner})
	place(scene, "discarded", "gamma", nil)
	scene.Initiative = maptools.InitiativeState{Entries: []maptools.InitiativeEntry{{TokenID: "placed"}, {TokenID: "discarded"}}, Active: "discarded"}
	rememberUnplacedCharacterOwners(ss, "beta", []string{owner})
	standalone := NewCharacterInstance("standalone", nil)
	standalone.Persistent = true
	ss.CharacterInstances[standalone.ID] = standalone
	server.mu.Unlock()

	p := preview(second)
	if p.ReplacementImpact == nil || len(p.ReplacementImpact.Characters) != 3 {
		t.Fatalf("incomplete impact: %+v", p.ReplacementImpact)
	}
	alpha, beta, gamma := p.ReplacementImpact.Characters[0], p.ReplacementImpact.Characters[1], p.ReplacementImpact.Characters[2]
	if alpha.ID != "alpha" || !alpha.Recreated || !slices.Equal(alpha.Scenes, []string{"First scene"}) || !slices.Equal(alpha.Owners, []string{"Player"}) ||
		beta.ID != "beta" || beta.Recreated || len(beta.Scenes) != 0 || !slices.Equal(beta.Owners, []string{"Player"}) ||
		gamma.ID != "gamma" || gamma.Recreated || !slices.Equal(gamma.Scenes, []string{"First scene"}) || len(gamma.Owners) != 0 {
		t.Fatalf("incorrect placed/unplaced ownership: %+v", p.ReplacementImpact.Characters)
	}
	apply(second, p, "", http.StatusConflict)
	server.mu.Lock()
	place(other, "also-placed", "alpha", []string{owner})
	server.mu.Unlock()
	apply(second, p, p.ReplacementImpact.Digest, http.StatusConflict)
	p = preview(second)
	if !slices.Equal(p.ReplacementImpact.Characters[0].Scenes, []string{"First scene", "Second scene"}) {
		t.Fatal("new placement is missing from confirmation")
	}
	if err := setWriteFailure(root, true); err != nil {
		t.Fatal(err)
	}
	apply(second, p, p.ReplacementImpact.Digest, http.StatusInternalServerError)
	if scene.Tokens["discarded"].ID == "" || scene.Initiative.Active != "discarded" || len(ss.characterReferences["alpha"]) != 2 || ss.CharacterInstances["beta"].ID == "" {
		t.Fatal("failed save changed the old campaign state")
	}
	if err := setWriteFailure(root, false); err != nil {
		t.Fatal(err)
	}
	apply(second, p, p.ReplacementImpact.Digest, http.StatusOK)
	if len(scene.Tokens) != 1 || !slices.Equal(scene.Tokens["placed"].OwnerIDs, []string{owner}) || len(other.Tokens) != 1 ||
		len(scene.Initiative.Entries) != 1 || scene.Initiative.Active != "placed" || len(ss.characterReferences["alpha"]) != 2 ||
		ss.CharacterInstances["alpha"].Name != "Alpha updated" || ss.CharacterInstances["beta"].ID != "" || ss.CharacterInstances["gamma"].ID != "" ||
		ss.CharacterInstances["standalone"].ID == "" {
		t.Fatal("replacement did not update characters, scenes, and initiative together")
	}

	emptyZip := plainZIP(t, nil)
	upload := func(path string, fields map[string]string, result any) {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("file", "remove.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(emptyZip); err != nil {
			t.Fatal(err)
		}
		fields["options"] = `{"mode":"replace"}`
		for key, value := range fields {
			if err := form.WriteField(key, value); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path+"?session="+gm["session"], &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+gm["key"])
		rec := httptest.NewRecorder()
		server.routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if result != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
				t.Fatal(err)
			}
		}
	}
	var removed portableImportPreview
	upload("/api/definitions/package/preview", map[string]string{}, &removed)
	if len(removed.Errors) != 0 || removed.ReplacementImpact == nil || len(removed.ReplacementImpact.Characters) != 1 {
		t.Fatalf("ZIP removal preview: %+v", removed)
	}
	upload("/api/definitions/package/apply", map[string]string{
		"digest": removed.Digest, "optionsDigest": removed.OptionsDigest, "impactDigest": removed.ReplacementImpact.Digest,
		"campaignRevision": fmt.Sprint(removed.CampaignRevision), "characterRevision": fmt.Sprint(removed.CharacterRevision),
		"registryRevision": fmt.Sprint(removed.RegistryRevision), "libraryRevision": fmt.Sprint(removed.LibraryRevision),
	}, nil)
	if rulesetInstalled(ss.Ruleset) || len(ss.CharacterInstances) != 1 || ss.CharacterInstances["standalone"].ID == "" ||
		len(scene.Tokens) != 0 || len(other.Tokens) != 0 || len(scene.Initiative.Entries) != 0 {
		t.Fatal("ruleset removal did not preserve the independent character")
	}

	files := map[string]string{"scout.toml": "[preset.scout]\nname = 'Scout'\nkind = 'character'\n"}
	apply(files, preview(files), "", http.StatusOK)
	server.mu.Lock()
	preset := ss.Ruleset.Registry.Presets["scout"]
	scout := NewCharacterInstance("saved-scout", &preset)
	scout.Persistent = true
	ss.CharacterInstances[scout.ID] = scout
	ss.CharacterRevision++
	server.mu.Unlock()
	var blocked portableImportPreview
	upload("/api/definitions/package/preview", map[string]string{}, &blocked)
	if len(blocked.Errors) == 0 {
		t.Fatal("detached ZIP candidate lost track of the live scenes")
	}

	server.mu.Lock()
	clear(ss.Scenes)
	ss.CampaignRevision++
	server.mu.Unlock()
	var unplaced portableImportPreview
	upload("/api/definitions/package/preview", map[string]string{}, &unplaced)
	impact := unplaced.ReplacementImpact
	if len(unplaced.Errors) != 0 || impact == nil || len(impact.Characters) != 1 || impact.Characters[0].ID != scout.ID ||
		impact.Characters[0].Recreated || impact.Digest == "" || ss.CharacterInstances[scout.ID].PresetID != preset.ID {
		t.Fatalf("expected a pending removal of the saved scout: %+v", unplaced)
	}
	upload("/api/definitions/package/apply", map[string]string{
		"digest": unplaced.Digest, "optionsDigest": unplaced.OptionsDigest, "impactDigest": impact.Digest,
		"campaignRevision": fmt.Sprint(unplaced.CampaignRevision), "characterRevision": fmt.Sprint(unplaced.CharacterRevision),
		"registryRevision": fmt.Sprint(unplaced.RegistryRevision), "libraryRevision": fmt.Sprint(unplaced.LibraryRevision),
	}, nil)
	if rulesetInstalled(ss.Ruleset) || len(ss.CharacterInstances) != 1 || ss.CharacterInstances["standalone"].ID == "" {
		t.Fatal("removal without scenes must preserve the independent character and remove the saved scout")
	}
}
