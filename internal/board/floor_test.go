package board

import (
	"bytes"
	"encoding/json"
	"testing"

	geom "planar/internal/geometry"
)

func TestFloorGeometryJSONRoundTrip(t *testing.T) {
	restricted := Floor{
		ID:                    "restricted",
		Name:                  "Restricted",
		WalkableMode:          WalkableModeRestricted,
		ShowWalkableToPlayers: true,
		WalkableComponents:    []geom.WalkableComponent{},
		RenderBounds:          nil,
		GeometryRevision:      4,
	}
	unrestricted := Floor{ID: "unrestricted", Name: "Unrestricted", WalkableMode: WalkableModeUnrestricted}

	encoded, err := json.Marshal([]Floor{restricted, unrestricted})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"showWalkableToPlayers":true`)) || !bytes.Contains(encoded, []byte(`"walkableComponents":[]`)) || !bytes.Contains(encoded, []byte(`"renderBounds":null`)) {
		t.Fatalf("geometry zero values lost in JSON: %s", encoded)
	}

	var decoded []Floor
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded[0].WalkableMode != WalkableModeRestricted || !decoded[0].ShowWalkableToPlayers || decoded[0].WalkableComponents == nil || len(decoded[0].WalkableComponents) != 0 {
		t.Fatalf("restricted empty geometry was not preserved: %#v", decoded[0])
	}
	if decoded[1].WalkableMode != WalkableModeUnrestricted || decoded[0].RenderBounds != nil {
		t.Fatalf("floor modes or null render bounds changed: %#v", decoded)
	}
}
