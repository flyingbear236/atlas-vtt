package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"planar/internal/raster"
	"planar/internal/testutil"
)

func addTestSceneObject(scene *Scene, id, name string) {
	floor := firstFloorID(scene)
	scene.Elements[id] = SceneElement{ID: id, Name: name, FloorID: floor, LayerID: firstLayerID(scene, floor), Visible: true, Opacity: 1, Transform: raster.Transform{X: 100, Y: 100, Width: 50, Height: 50}, Interaction: &ObjectInteraction{}}
	scene.rebuildRuntime()
}

func TestSceneObjectReactionAndProjection(t *testing.T) {
	e := SceneElement{Name: "Stone", Interaction: &ObjectInteraction{Hover: ObjectMessage{Text: "hidden hover"}, Reactions: map[string]ObjectReaction{"inspect": {Any: ObjectMessage{Text: "common"}, Outcomes: map[string]ObjectMessage{"action/hit": {ImageAssetID: "secret"}}}}}}
	for _, row := range []struct {
		outcomes []ActionOutcome
		want     ObjectMessage
	}{
		{nil, ObjectMessage{Text: "common"}}, {[]ActionOutcome{{StepID: "action", ID: "miss"}}, ObjectMessage{Text: "common"}}, {[]ActionOutcome{{StepID: "action", ID: "hit"}}, ObjectMessage{ImageAssetID: "secret"}},
	} {
		if got := objectReaction(e, "inspect", row.outcomes); got != row.want {
			t.Fatalf("reaction: %+v", got)
		}
	}
	if got := objectReaction(e, "other", nil); got.Text != "Stone молчит." {
		t.Fatal(got)
	}
	raw, _ := json.Marshal(projectObjectElement(e))
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "hidden hover") || strings.Contains(string(raw), "common") {
		t.Fatal(string(raw))
	}
	if !activeObject(projectObjectElement(e)) {
		t.Fatal("interaction flag lost")
	}
}

func TestSceneObjectMediaGrantIsolation(t *testing.T) {
	ss := &Session{ID: "a", Assets: map[string]raster.Asset{"private": {ID: "private"}}}
	a, b := &Member{ID: "a"}, &Member{ID: "b"}
	grant := objectMediaPayload(ss, a, "private")["grant"].(string)
	if !validObjectMediaGrant(ss, a, "private", grant) || validObjectMediaGrant(ss, b, "private", grant) || validObjectMediaGrant(ss, a, "other", grant) {
		t.Fatal("invalid grant scope")
	}
}

func addUploadedTestObject(t *testing.T, f diceCommandFixture, credentials map[string]string, sceneID, name string, x, y int) string {
	t.Helper()
	q := url.Values{"session": {credentials["session"]}, "scene": {sceneID}, "kind": {"scene"}, "name": {"object.png"}, "x": {fmt.Sprint(x)}, "y": {fmt.Sprint(y)}}
	req, err := http.NewRequest("POST", f.host.URL+"/api/upload?"+q.Encode(), bytes.NewReader(testutil.PipelinePNG(t, 64, 64)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+credentials["key"])
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var asset raster.Asset
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&asset) != nil {
		t.Fatalf("upload failed: %d", res.StatusCode)
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.server.sessions[credentials["session"]]
	scene := ss.Scenes[sceneID]
	for id, e := range scene.Elements {
		if e.AssetID == asset.ID && e.Interaction == nil {
			e.Name = name
			e.Interaction = &ObjectInteraction{}
			scene.Elements[id] = e
			scene.rebuildRuntime()
			return id
		}
	}
	t.Fatal("uploaded element missing")
	return ""
}

func TestObjectPresetIndependentNamedOutcomes(t *testing.T) {
	ss, member := executorSession(t)
	rs, err := ParseRulesetTOML([]byte(executorRules + `
[action.open_door]
name = "Open door"
target = "select(object)"
roll = "1d20"
outcomes = [
 {id="silent", name="Silent", when="roll >= 19"},
 {id="opened", name="Opened", when="roll >= 10"},
 {id="blocked", name="Blocked"}
]
[scene_object.door]
name = "Door"
attributes = { dc = 12, locked = true }
reactions.open_door.conditions = {"action/opened" = "roll >= target.object.dc && target.object.locked"}
reactions.open_door.outcomes = {"action/opened" = {text="Door opens"}, "action/blocked" = {text="Locked"}}
`))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	ss.CharacterInstances["hero"] = WithActionAdded(ss.CharacterInstances["hero"], "open_door")
	scene := ss.Scenes["arena"]
	addTestSceneObject(scene, "door2", "Door")
	a, err := rs.instantiateSceneObjectPreset("door", scene.Elements["stone"])
	if err != nil {
		t.Fatal(err)
	}
	b, err := rs.instantiateSceneObjectPreset("door", scene.Elements["door2"])
	if err != nil {
		t.Fatal(err)
	}
	b.Interaction.Attributes["dc"] = float64(17)
	if a.Interaction.Attributes["dc"] != float64(12) {
		t.Fatal("instances share attributes")
	}
	scene.Elements[a.ID], scene.Elements[b.ID] = a, b
	scene.rebuildRuntime()
	for _, tc := range []struct {
		id                string
		draw              int
		outcome, response string
	}{{a.ID, 14, "opened", "Door opens"}, {b.ID, 14, "blocked", "Locked"}, {a.ID, 19, "silent", "Door молчит."}} {
		rng := &deterministicDiceRNG{values: []int{tc.draw}, failAt: 1}
		result, err := ExecuteRulesetAction(ss, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "open_door", Target: &ActionInstanceRef{ElementID: tc.id}}, rng)
		if err != nil || len(result.Outcomes) != 1 || result.Outcomes[0].ID != tc.outcome || rng.next != 1 {
			t.Fatalf("unexpected result: %+v %v", result, err)
		}
		if got := objectReaction(scene.Elements[tc.id], "open_door", result.Outcomes).Text; got != tc.response {
			t.Fatal(got)
		}
	}
	raw, err := json.Marshal(projectObjectElement(a))
	if err != nil {
		t.Fatal(err)
	}
	var projected SceneElement
	if err := json.Unmarshal(raw, &projected); err != nil {
		t.Fatal(err)
	}
	interaction := projected.Interaction
	if interaction == nil || len(interaction.AvailableActions) != 1 || interaction.AvailableActions[0] != "open_door" {
		t.Fatalf("available action missing from projection: %s", raw)
	}
	if len(interaction.Attributes) != 0 || len(interaction.Reactions) != 0 {
		t.Fatalf("private object fields exposed: %s", raw)
	}
}
