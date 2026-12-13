package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"planar/internal/portable"
	"planar/internal/raster"
)

const rulesetDraftFixture = `# Preserve this comment
[stat.sight]
default = 10

[effect.a]
application = ['equipment', 'character', 'action', 'area']
target = "stat.sight"
formula = "target + 1"

[effect.keep]
application = ['equipment', 'character', 'action', 'area']
target = "stat.sight"
formula = "target + 2"

[action.b]
target = "self"
grant = { effect = "effect.a", duration = 6 }

[action.c]
target = "self"
grant = { effect = "effect.a", duration = 6 }

[object.tool]
actions = [
  "action.b",
  "action.c",
]
effects = ["effect.a", "effect.keep"]

[object.other]
effects = ["effect.keep"]

[character.pc]
name = "Player"
[[character.pc.inventory]]
id = "tool"
object = "object.tool"
equipped = true
[[character.pc.inventory]]
id = "other"
object = "object.other"
equipped = true
`

func TestRulesetDraftResolvesCascadeBeforeApplying(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Ruleset draft"})
	files := map[string]string{"rules.toml": rulesetDraftFixture}
	status, body := rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/preview", gm, files, nil)
	var initial definitionPreviewResponse
	if status != 200 || json.Unmarshal(body, &initial) != nil {
		t.Fatalf("initial ruleset preview: %d %s", status, body)
	}
	params := url.Values{"expectedRevision": {fmt.Sprint(initial.RegistryRevision)}, "digest": {initial.Digest}, "key": {"draft-fixture"}}
	status, body = rulesetPackageHTTP(t, host.URL, "/api/definitions/ruleset/apply", gm, files, params)
	if status != 200 {
		t.Fatalf("initial ruleset apply: %d %s", status, body)
	}
	ss := server.sessions[gm["session"]]
	rev := ss.RegistryRevision
	draft := rulesetDraftRequest{BaseRevision: &rev, Delete: []rulesetDraftEntity{{"rules.toml", "effect", "a"}}}
	empty := plainZIP(t, nil)
	call := func(action string, confirmation *portableImportPreview, expected int) portableImportPreview {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("file", "draft.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(empty); err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(draft)
		if err != nil {
			t.Fatal(err)
		}
		fields := map[string]string{"options": `{"mode":"replace"}`, "draft": string(payload)}
		if confirmation != nil {
			fields["digest"], fields["optionsDigest"] = confirmation.Digest, confirmation.OptionsDigest
			fields["registryRevision"], fields["characterRevision"] = fmt.Sprint(confirmation.RegistryRevision), fmt.Sprint(confirmation.CharacterRevision)
			fields["campaignRevision"], fields["libraryRevision"] = fmt.Sprint(confirmation.CampaignRevision), fmt.Sprint(confirmation.LibraryRevision)
			if confirmation.ReplacementImpact != nil {
				fields["impactDigest"] = confirmation.ReplacementImpact.Digest
			}
		}
		for key, value := range fields {
			if err := form.WriteField(key, value); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/definitions/package/"+action+"?session="+gm["session"], &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+gm["key"])
		response := httptest.NewRecorder()
		server.routes().ServeHTTP(response, req)
		if response.Code != expected {
			t.Fatalf("%s: %d %s", action, response.Code, response.Body)
		}
		var preview portableImportPreview
		if action == "preview" {
			if err := json.Unmarshal(response.Body.Bytes(), &preview); err != nil {
				t.Fatal(err)
			}
		}
		return preview
	}

	preview := call("preview", nil, 200)
	if len(preview.Errors) != 2 {
		t.Fatalf("want independent conflicts for both actions: %+v", preview.Errors)
	}
	for _, issue := range preview.Errors {
		location, source := issue.Location, preview.DraftSources[issue.File]
		if issue.File != "rules.toml" || location.Entity.Kind != "action" || source[location.Start:location.End] != "effect.a" {
			t.Fatalf("incorrect source range: %+v", issue)
		}
	}
	draft.Delete = append(draft.Delete, preview.Errors[0].Location.Entity)
	preview = call("preview", nil, 200)
	if len(preview.Errors) != 1 || preview.Errors[0].Location.Entity.ID != "c" {
		t.Fatalf("expected remaining conflict on action.c: %+v", preview.Errors)
	}
	draft.Edits = map[string]string{"rules.toml": strings.ReplaceAll(preview.DraftSources["rules.toml"], `"effect.a"`, `"effect.keep"`)}
	preview = call("preview", nil, 200)
	if len(preview.Errors) != 0 || preview.ReplacementImpact != nil {
		t.Fatalf("a reference cleanup should preserve the live character: %+v", preview)
	}
	if ss.Ruleset.Registry.Effects["a"] == nil || ss.Ruleset.Registry.Actions["b"].ID == "" || ss.RegistryRevision != rev {
		t.Fatal("draft mutated the live ruleset")
	}
	saved := draft.Edits["rules.toml"]
	draft.Edits["rules.toml"] = saved + "# changed after preview\n"
	call("apply", &preview, 409)
	draft.Edits["rules.toml"] = saved
	call("apply", &preview, 200)
	source := ss.Ruleset.Files["rules.toml"].Source
	tool := ss.Ruleset.Registry.Objects["tool"]
	if ss.Ruleset.Registry.Effects["a"] != nil || ss.Ruleset.Registry.Actions["b"].ID != "" || !strings.Contains(source, "# Preserve this comment") ||
		len(ss.CharacterInstances["pc"].Inventory) != 2 || !slices.Equal(rulesetGrantIDs(tool.Values()["actions"]), []string{"c"}) {
		t.Fatalf("inconsistent commit: %+v\n%s", ss.CharacterInstances["pc"], source)
	}
}

func TestRulesetDraftItemEffectsAreScopedToInventoryInstances(t *testing.T) {
	initial, err := CompileRulesetFiles(map[string]string{"rules.toml": rulesetDraftFixture})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: initial.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instances, err := seedRulesetCharacters(nil, nil, initial, registry)
	if err != nil {
		t.Fatal(err)
	}
	pc := instances["pc"]
	pc.TimedEffects = []TimedEffect{
		{ID: "from-tool", EffectID: "keep", Source: ActionInstanceRef{CharacterID: "pc", ItemID: "tool"}, Recipient: "pc", RemainingMS: 1000},
		{ID: "from-other", EffectID: "keep", Source: ActionInstanceRef{CharacterID: "pc", ItemID: "other"}, Recipient: "pc", RemainingMS: 1000},
	}
	instances["pc"] = pc
	rev := uint64(1)
	base := &Session{RegistryRevision: rev, CharacterRevision: 1, Ruleset: initial, CharacterInstances: instances, Assets: map[string]raster.Asset{}}
	archive := portableImportArchive{Ruleset: map[string]string{}, DraftSources: map[string]string{}}
	draft := &rulesetDraftRequest{BaseRevision: &rev, Delete: []rulesetDraftEntity{{"rules.toml", "object", "tool"}}}
	if err := prepareRulesetDraft(base, &archive, draft); err != nil {
		t.Fatal(err)
	}
	candidate, err := buildPortableImportCandidate(t.Context(), base, archive, portable.ImportOptions{Mode: "replace"}, t.TempDir(), map[string]raster.Asset{}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	next := candidate.Characters["pc"]
	if candidate.RemovedCharacters["pc"] != "" || len(next.Inventory) != 1 || next.Inventory[0].ID != "other" ||
		len(next.TimedEffects) != 1 || next.TimedEffects[0].ID != "from-other" || candidate.Ruleset.Registry.Effects["keep"] == nil {
		t.Fatalf("item cleanup changed independent effects or removed the character: %+v", next)
	}
	if !reflect.DeepEqual(base.CharacterInstances["pc"], pc) {
		t.Fatal("draft changed the original character")
	}
}
