package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestVisionVisualCampaignPersistence(t *testing.T) {
	root := t.TempDir()
	s := testServer(t, root)
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	gm := post(t, ts.URL+"/api/sessions", map[string]string{"name": "Visual settings"})
	player := post(t, ts.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Alice"})
	set := func(key, body string, want int) {
		t.Helper()
		req, e := http.NewRequest("POST", ts.URL+"/api/campaign/vision-visual?session="+gm["session"], bytes.NewBufferString(body))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("status %d, want %d", resp.StatusCode, want)
		}
	}
	const disabled = `{"softEdges":false,"revealMs":0,"angleOverride":0,"combatMoveMs":0,"entityFade":false,"shapeMode":4,"nearRadius":2.1,"shapeOffset":0.5}`
	set(player["key"], disabled, 403)
	set(gm["key"], `{"softEdges":false}`, 400)
	s.mu.Lock()
	ss := s.sessions[gm["session"]]
	defaults := visionVisualSettings(ss)
	s.mu.Unlock()
	if defaults != (VisionVisualSettings{SoftEdges: true, RevealMS: 0, CombatMoveMS: 500, EntityFade: true, ShapeMode: 1, NearRadius: 1.6, ShapeOffset: 1}) {
		t.Fatal("wrong defaults")
	}
	set(gm["key"], `{"softEdges":false,"revealMs":0,"angleOverride":0,"combatMoveMs":0,"entityFade":false,"shapeMode":2,"nearRadius":2.1,"shapeOffset":0.5}`, 400)
	set(gm["key"], disabled, 200)
	s.mu.Lock()
	got := visionVisualSettings(ss)
	rev := ss.CampaignRevision
	snap := s.snapshotCampaign(ss, ss.Members[ss.Keys[player["key"]]]).(map[string]any)
	s.mu.Unlock()
	if got != (VisionVisualSettings{ShapeMode: 4, NearRadius: 2.1, ShapeOffset: .5}) || snap["visionVisual"] != got || snap["visionVisualRevision"] != rev {
		t.Fatal("settings not delivered to player")
	}
	data, e := os.ReadFile(filepath.Join(root, "sessions.json"))
	if e != nil {
		t.Fatal(e)
	}
	loaded := &Server{}
	if e = loaded.readCampaigns(data); e != nil {
		t.Fatal(e)
	}
	if loaded.sessions[ss.ID].VisionVisual == nil || visionVisualSettings(loaded.sessions[ss.ID]) != got {
		t.Fatal("explicit false values lost on restart")
	}
	encoded, _ := json.Marshal(got)
	if !bytes.Contains(encoded, []byte(`"entityFade":false`)) {
		t.Fatal("disabled flag omitted")
	}
}

func TestVisionDiscoveryFlagsExcludeRegionLoadsAndRespectToggle(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	installVisionBarriers(scene, false)
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}, out: make(chan any, 12)}
	s := &Server{peers: map[*peer]bool{p: true}}
	s.snapshotSceneForPeer(ss, p)
	installVisionBarriers(scene, true)
	if !s.refreshVisionProjection(ss, scene, p, "") {
		t.Fatal("missing reveal patch")
	}
	msg := (<-p.out).(map[string]any)
	if ids, ok := msg["revealedTokens"].([]string); !ok || !slices.Contains(ids, "t") || slices.Contains(ids, "a") {
		t.Fatal("discovery flags missing or own actor marked")
	}
	old := p.region
	p.region = &SceneRegion{Left: -10, Top: -10, Right: 10, Bottom: 10}
	s.refreshSceneProjection(ss, scene, p, "", true, true, old)
	<-p.out
	old = p.region
	p.region = &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}
	s.refreshSceneProjection(ss, scene, p, "", true, true, old)
	msg = (<-p.out).(map[string]any)
	if _, ok := msg["revealedTokens"]; ok {
		t.Fatal("camera load incorrectly marked as discovery")
	}
	installVisionBarriers(scene, false)
	s.refreshVisionProjection(ss, scene, p, "")
	<-p.out
	ss.VisionVisual = &VisionVisualSettings{SoftEdges: true, RevealMS: 100, EntityFade: false}
	installVisionBarriers(scene, true)
	s.refreshVisionProjection(ss, scene, p, "")
	msg = (<-p.out).(map[string]any)
	if _, ok := msg["revealedTokens"]; ok {
		t.Fatal("disabled entity fade still marks discovery")
	}
	if msg["tokens"].(map[string]Token)["t"].ID == "" {
		t.Fatal("visual setting changed authorization")
	}
}

func TestCampaignVisionAngleOverrideInvalidatesCachedLens(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	rules, err := ParseRulesetTOML([]byte("[stat.sight_angle]\ntype='number'\ndefault=90\nvision='angle'\n"))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	ss.CharacterInstances = map[string]CharacterInstance{"hero": NewCharacterInstance("hero", nil), "other": NewCharacterInstance("other", nil)}
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}}
	first := visionForPeer(ss, scene, p, floor)
	if first.eyes[0].key.lens.angle != 90 || first.seesPoint(floor, ScenePoint{-25, 0}) {
		t.Fatal("ruleset cone not used")
	}
	ss.VisionVisual = &VisionVisualSettings{AngleOverride: 360}
	full := visionForPeer(ss, scene, p, floor)
	if full == first || full.eyes[0].key.lens.angle != 360 || !full.seesPoint(floor, ScenePoint{-25, 0}) {
		t.Fatal("campaign override did not rebuild the cone")
	}
	ss.VisionVisual.AngleOverride = 0
	restored := visionForPeer(ss, scene, p, floor)
	if restored.eyes[0].key.lens.angle != 90 || restored.seesPoint(floor, ScenePoint{-25, 0}) {
		t.Fatal("ruleset cone was not restored")
	}
}

func TestConfirmedCombatMovementProjectionMarker(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &VisionVisualSettings{AngleOverride: 75}
	a := scene.Tokens["a"]
	a.LookAngle = 80
	scene.Tokens[a.ID] = a
	scene.rebuildRuntime()
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a", region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}, out: make(chan any, 8)}
	s := &Server{peers: map[*peer]bool{p: true}}
	snapshot := s.snapshotSceneForPeer(ss, p)
	assertWireTokenHeading(t, snapshot, a.ID, 80)
	a.X = 10
	a.LookAngle = 270
	scene.Tokens[a.ID] = a
	scene.rebuildRuntime()
	if !s.refreshSceneProjection(ss, scene, p, a.ID, false, false, nil, true) {
		t.Fatal("missing movement projection")
	}
	msg := (<-p.out).(map[string]any)
	if msg["combatMoveToken"] != a.ID {
		t.Fatal("accepted combat marker missing")
	}
	assertWireTokenHeading(t, msg, a.ID, 270)
	a.X = 20
	a.LookAngle = 0
	scene.Tokens[a.ID] = a
	scene.rebuildRuntime()
	if !s.refreshVisionProjection(ss, scene, p, a.ID) {
		t.Fatal("missing ordinary movement projection")
	}
	msg = (<-p.out).(map[string]any)
	assertWireTokenHeading(t, msg, a.ID, 0)
	if _, ok := msg["combatMoveToken"]; ok {
		t.Fatal("ordinary update incorrectly marked")
	}
}

// Inspect the serialized payload, not the in-memory Token, because snapshots
// and vision patches pass through Token.MarshalJSON before reaching the browser.
func assertWireTokenHeading(t *testing.T, message any, id string, want float64) {
	t.Helper()
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Tokens map[string]struct {
			LookAngle *float64 `json:"lookAngle"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	angle := wire.Tokens[id].LookAngle
	if angle == nil || *angle != want {
		t.Fatalf("wire heading for %s = %v, want %v", id, angle, want)
	}
	var roundTrip struct {
		Tokens map[string]Token `json:"tokens"`
	}
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip.Tokens[id].LookAngle != want {
		t.Fatalf("decoded heading = %v, want %v", roundTrip.Tokens[id].LookAngle, want)
	}
}
