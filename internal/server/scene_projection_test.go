package server

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	geom "planar/internal/geometry"
)

// A camera change cannot expand the server's authorized visibility. The same
// delivered-set baseline must then be used by movement / door FOV patches.
func TestRegionPatchSharesRestrictedVisionBaseline(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	floor := firstFloorID(scene)
	installVisionBarriers(scene, false)
	scene.ObstacleSettings.FieldOfView = true
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -10, Top: -10, Right: 10, Bottom: 10}, out: make(chan any, 12)}
	s := &Server{peers: map[*peer]bool{p: true}}
	s.snapshotSceneForPeer(ss, p)
	old := p.region
	p.region = &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}
	if !s.refreshSceneProjection(ss, scene, p, "", true, true, old) {
		t.Fatal("region patch missing")
	}
	msg := (<-p.out).(map[string]any)
	if msg["type"] != "regionPatch" || msg["delivery"] != uint64(1) || len(msg["tokens"].(map[string]Token)) != 0 {
		t.Fatalf("region leaked or repeated tokens: %#v", msg)
	}
	view := msg["vision"].(visionPresentation)
	if !view.ReuseMasks || view.PredictionGeometry != nil || len(view.MaskChanges) != 0 {
		t.Fatal("unchanged FOV or private geometry was sent")
	}
	installVisionBarriers(scene, true)
	if !s.refreshVisionProjection(ss, scene, p, "") {
		t.Fatal("door did not update FOV")
	}
	msg = (<-p.out).(map[string]any)
	if msg["type"] != "visionPatch" || msg["delivery"] != uint64(2) || msg["tokens"].(map[string]Token)["t"].ID == "" {
		t.Fatalf("incorrect FOV delta: %#v", msg)
	}
	old = p.region
	p.region = &SceneRegion{Left: -10, Top: -10, Right: 10, Bottom: 10}
	s.refreshSceneProjection(ss, scene, p, "", true, true, old)
	msg = (<-p.out).(map[string]any)
	if len(msg["removedTokens"].([]string)) != 2 || len(p.visionTokens) != 1 || p.visionTokens["a"].ID == "" {
		t.Fatal("departing visible tokens remained subscribed")
	}
}

func TestTargetVisibilityPartialRenderBounds(t *testing.T) {
	bounds := &geom.Polygon{Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 100}, {X: 0, Y: 100}}}
	for _, tc := range []struct {
		x, y    float64
		visible bool
	}{{50, 50, true}, {105, 50, true}, {111, 50, false}, {109, 109, false}} {
		if got := tokenIntersectsTargetBounds(Token{X: tc.x, Y: tc.y, Size: 20}, bounds); got != tc.visible {
			t.Errorf("(%v,%v): got %v, want %v", tc.x, tc.y, got, tc.visible)
		}
	}
}

func TestTokenOpacityPatchAndReconnect(t *testing.T) {
	for _, opacity := range []float64{0, .5, 1} {
		t.Run(strconv.FormatFloat(opacity, 'f', -1, 64), func(t *testing.T) {
			server := testServer(t, t.TempDir())
			host := httptest.NewServer(server.routes())
			defer host.Close()
			gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Opacity"})
			ws := dial(t, host.URL, gm)
			read(t, ws, "snapshot")
			initialOpacity := 1.0
			if opacity == 1 {
				initialOpacity = .5
			}
			ws.WriteJSON(Command{Type: "create", Client: "opacity", Seq: 1, Token: Token{Name: "Token", Size: 80, Opacity: initialOpacity}})
			token := tokenFrom(t, read(t, ws, "upsert"))
			read(t, ws, "ack")
			ws.WriteJSON(Command{Type: "properties", Client: "opacity", Seq: 2, Token: Token{ID: token.ID}, Properties: Properties{Opacity: &opacity}})
			updated := tokenFrom(t, read(t, ws, "upsert"))
			read(t, ws, "ack")
			if updated.Opacity != opacity {
				t.Fatalf("updated opacity = %v, want %v", updated.Opacity, opacity)
			}
			ws.Close()

			reconnected := dial(t, host.URL, gm)
			snapshot := read(t, reconnected, "snapshot")
			var tokens map[string]Token
			if err := json.Unmarshal(snapshot["tokens"], &tokens); err != nil {
				t.Fatal(err)
			}
			if tokens[token.ID].Opacity != opacity {
				t.Fatalf("reconnected opacity = %v, want %v", tokens[token.ID].Opacity, opacity)
			}
		})
	}
}

func TestTokenOpacityValidation(t *testing.T) {
	server := testServer(t, t.TempDir())
	host := httptest.NewServer(server.routes())
	defer host.Close()
	gm := post(t, host.URL+"/api/sessions", map[string]string{"name": "Opacity validation"})
	ws := dial(t, host.URL, gm)
	read(t, ws, "snapshot")
	ws.WriteJSON(Command{Type: "create", Token: Token{Name: "Token", Size: 80, Opacity: 1}})
	token := tokenFrom(t, read(t, ws, "upsert"))
	invalid := 1.01
	ws.WriteJSON(Command{Type: "properties", Token: Token{ID: token.ID}, Properties: Properties{Opacity: &invalid}})
	read(t, ws, "error")
	if got := firstScene(server.sessions[gm["session"]]).Tokens[token.ID].Opacity; got != 1 {
		t.Fatalf("invalid opacity changed token to %v", got)
	}
}
