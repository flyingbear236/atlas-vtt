package main

import "testing"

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
