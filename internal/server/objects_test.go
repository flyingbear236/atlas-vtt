package server

import (
	"encoding/json"
	"strings"
	"testing"

	"planar/internal/raster"
)

func TestSceneObjectCatalogEditsCopySourceAndPreserveInstances(t *testing.T) {
	r, err := ParseRulesetTOML([]byte(executorRules + `
[action.open_door]
name = "Open door"
target = "select(object)"
roll = "1d20"
outcomes = [{id="opened",name="Opened",when="roll >= 10"},{id="blocked",name="Blocked"}]
`))
	if err != nil {
		t.Fatal(err)
	}
	i := &ObjectInteraction{Attributes: map[string]any{"dc": float64(12)}, Reactions: map[string]ObjectReaction{"open_door": {Conditions: map[string]string{"action/opened": "roll >= target.object.dc"}, Outcomes: map[string]ObjectMessage{"action/opened": {Text: "Opened"}}}}}
	next, err := compileSceneObjectPresetEdit(r, "door", sceneObjectPresetEdit{Name: "Door", Interaction: i}, raster.Asset{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := next.instantiateSceneObjectPreset("door", SceneElement{})
	if err != nil {
		t.Fatal(err)
	}
	i.Attributes["dc"] = float64(19)
	newer, err := compileSceneObjectPresetEdit(next, "door", sceneObjectPresetEdit{Name: "Heavy door", Interaction: i}, raster.Asset{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := newer.instantiateSceneObjectPreset("door", SceneElement{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != "Door" || first.Interaction.Attributes["dc"] != float64(12) || second.Name != "Heavy door" || second.Interaction.Attributes["dc"] != float64(19) {
		t.Fatalf("unexpected independent instances: %+v %+v", first, second)
	}
	if newer.SceneObjects["door"] == nil || newer.Registry.Actions["open_door"].Name != "Open door" {
		t.Fatal("lost definitions")
	}
	raw, err := json.Marshal(projectObjectElement(second))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"availableActions":["open_door"]`) || strings.Contains(string(raw), "target.object.dc") || strings.Contains(string(raw), `"attributes"`) || strings.Contains(string(raw), `"reactions"`) {
		t.Fatalf("incorrect projection: %s", raw)
	}
}
