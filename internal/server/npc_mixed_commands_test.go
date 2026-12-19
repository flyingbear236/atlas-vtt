package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

func TestNPCRecordingActorSocket(t *testing.T) {
	s := testServer(t, t.TempDir())
	ss := createSessionForStorageTest(t, s, "recording")
	gm := profileTestMember(ss, "gm")
	sc := firstScene(ss)
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	s.players.Accounts["admin"] = &playerAccount{Version: "v1", Admin: true}
	startTestActors(t, s)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	start := Command{Type: "npcRecordingStart", SceneID: sc.ID}
	stop := Command{Type: "npcRecordingStop"}
	ordinary := profileActorSocket(t, host.URL, ss, gm)
	defer ordinary.Close()
	sendCommand(t, ordinary, start)
	if msg := read(t, ordinary, "npcRecording"); string(msg["profile"]) != `"adminRequired"` {
		t.Fatal("GM without admin account gained profiler access")
	}
	sendCommand(t, ordinary, stop)
	if msg := read(t, ordinary, "npcRecording"); string(msg["cpuProfile"]) != "null" || bytes.Contains(msg["report"], []byte(`"traffic"`)) {
		t.Fatal("unexpected CPU profile or coordinates")
	}
	cookie := httptest.NewRecorder()
	s.issuePlayerCookie(cookie, httptest.NewRequest(http.MethodGet, host.URL, nil), "admin", "v1", false)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/ws", http.Header{
		"Cookie": {cookie.Result().Cookies()[0].String()}, "Origin": {host.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sendCommand(t, conn, map[string]string{"session": ss.ID, "key": gm.Secret})
	read(t, conn, "campaignSnapshot")
	subscribeSceneLoaded(t, conn, sc.ID)
	start.NPCTraffic = true
	sendCommand(t, conn, start)
	if msg := read(t, conn, "npcRecording"); string(msg["profile"]) != `"recording"` {
		t.Fatalf("admin profile not started: %s", msg["profile"])
	}
	profilePing(t, conn, 1)
	invalid := Command{Type: "actionExecute", SceneID: sc.ID, Client: "rejected", Seq: 1, ActionGeneration: ss.ActionGeneration}
	for range 2 {
		sendCommand(t, conn, invalid)
		if ack := read(t, conn, "ack"); string(ack["error"]) != `"invalid action command"` {
			t.Fatalf("unexpected action response: %s", ack["error"])
		}
	}
	sendCommand(t, conn, stop)
	msg := read(t, conn, "npcRecording")
	var report struct {
		Diagnostics struct {
			SceneID string
			DB, Nav json.RawMessage
		}
		WSBytes          uint64
		ActionRejections map[string]int
		Traffic          *npcTraffic
	}
	if err := json.Unmarshal(msg["report"], &report); err != nil || report.Diagnostics.SceneID != sc.ID ||
		report.Diagnostics.DB == nil || report.Diagnostics.Nav == nil || report.WSBytes == 0 {
		t.Fatalf("missing combined measurements: %s", msg["report"])
	}
	if report.Traffic == nil {
		t.Fatal("missing requested floor report")
	}
	if report.ActionRejections["invalid action command"] != 1 {
		t.Fatalf("expected one rejection without replay: %v", report.ActionRejections)
	}
	var data []byte
	if err := json.Unmarshal(msg["cpuProfile"], &data); err != nil {
		t.Fatal(err)
	}
	profile, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	if n, err := io.Copy(io.Discard, profile); err != nil || n == 0 {
		t.Fatalf("invalid CPU profile: %v", err)
	}
}

func TestNPCRecordingRedactsActionErrors(t *testing.T) {
	var r npcRecording
	r.rejectedAction("Токен цели недоступен")
	r.rejectedAction("Secret Tavern")
	if r.actionRejections["Токен цели недоступен"] != 1 || r.actionRejections["unclassified_error"] != 1 || len(r.actionRejections) != 2 {
		t.Fatalf("unsafe categories: %v", r.actionRejections)
	}
}

// Use the measured workload's actual socket, rules and population, with the
// decision scheduler paused. This isolates command validity from overload.
func TestNPCMixedCommandsWithoutLoad(t *testing.T) {
	s := testServer(t, t.TempDir())
	ss, sc, gm, starts := npcMixedFixture(t, s, false)
	floor := firstFloorID(sc)
	h := startTestActors(t, s)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	conn := profileActorSocket(t, host.URL, ss, gm)
	defer conn.Close()
	owner, err := h.acquire(ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.release()
	var nav *npcNavigation
	owner.local.owned(func() {
		ss = owner.local.sessions[ss.ID]
		sc = ss.Scenes[sc.ID]
		nav = sc.npcNavigation(ss, floor)
	})
	for i, effect := range []string{"burning", "blind"} {
		req := &manualAreaRequest{EffectID: effect, FloorID: floor, Center: geom.ScenePoint{X: 230 + float64(i*160), Y: 230}, RadiusMeters: 4, DurationMS: 5000, Color: "#e2a36e", Visible: true}
		if i == 0 {
			req.SourceFields = capturedFields{"source.damage": int64(1)}
		} else {
			req.Color = areaPalette["grey"]
			req.BlocksVision = true
		}
		sendCommand(t, conn, Command{Type: "areaCreate", SceneID: sc.ID, Client: effect, Seq: 1, ManualArea: req})
		if ack := read(t, conn, "ack"); string(ack["error"]) != `""` {
			t.Fatalf("%s: %s", effect, ack["error"])
		}
	}
	sendCommand(t, conn, Command{Type: "move", SceneID: sc.ID, Token: Token{ID: "aura-player", FloorID: floor, X: 250, Y: 230}})
	if msg := read(t, conn, "move"); string(msg["id"]) != `"aura-player"` || string(msg["x"]) != "250" {
		t.Fatalf("move projection: %s %s", msg["id"], msg["x"])
	}
	profilePing(t, conn, 1)
	owner.local.owned(func() {
		if sc.npcNavigation(ss, floor) != nav {
			t.Error("static areas invalidated navigation")
		}
	})
	got := npcMixedSample(owner, ss.ID, sc.ID, floor, starts)
	if got.Areas != 2 || got.PlayerX != 250 || got.PlayerY != 230 {
		t.Fatalf("areas=%d player=(%v,%v)", got.Areas, got.PlayerX, got.PlayerY)
	}
}

func TestNPCCommandSettlesMovingAuraBeforePendingDecisions(t *testing.T) {
	ss, member, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	src, dst := sc.Tokens["a"], sc.Tokens["t"]
	dst.X = -40
	src.X, src.Y = 0, -30
	sc.Tokens[src.ID], sc.Tokens[dst.ID] = src, dst
	delete(sc.Tokens, "alias")
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	cid := dst.CharacterInstanceID
	ss.CharacterInstances[cid] = WithResourceCurrent(ss.CharacterInstances[cid], "hp", defs.IntegerStatValue(30))
	start := time.Now().Add(-time.Second)
	nav := sc.npcNavigation(ss, src.FloorID)
	testAura(t, &effectClockBatch{ss: ss, clockTime: start}, sc, src.ID, 1, auraRule{Trigger: "enter", Targets: "npc"})
	if err := s.assignNPC(ss, sc, dst.ID, npcDestination{Point: geom.ScenePoint{X: 40}, Speed: 40}, nil, start); err != nil {
		t.Fatal(err)
	}
	s.enqueueNPCDecision(ss, sc, "unstarted", start, "")
	p := &peer{sceneID: sc.ID, session: ss.ID, member: member, out: make(chan any, 64)}
	// The saved NPC pose (-40,0) misses the entire vertical player sweep.
	// Its interpolated pose crosses the sweep at command time.
	s.command(ss, p, Command{Type: "move", SceneID: sc.ID, Token: Token{ID: src.ID, FloorID: src.FloorID, X: 0, Y: 30}})
	if sc.npcNavigation(ss, src.FloorID) != nav {
		t.Fatal("moving aura invalidated navigation")
	}
	if sc.Tokens[src.ID].Y != 30 || ss.CharacterInstances[cid].ResourceCurrent["hp"].Integer() != 27 {
		t.Fatalf("sweep: source=%v hp=%v", sc.Tokens[src.ID].Y, ss.CharacterInstances[cid].ResourceCurrent["hp"])
	}
	if err := s.settleNPCEvents(start.Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances[cid].ResourceCurrent["hp"].Integer() != 27 || sc.npcPending["unstarted"] == nil {
		t.Fatal("damage repeated or decision executed at command boundary")
	}
}

func TestNPCWallEditorSocketLifecycle(t *testing.T) {
	s := testServer(t, t.TempDir())
	ss := createSessionForStorageTest(t, s, "wall editor")
	gm := profileTestMember(ss, "gm")
	sc := firstScene(ss)
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	startTestActors(t, s)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	conn := dialRaw(t, host.URL, map[string]string{"session": ss.ID, "key": gm.Secret})
	defer conn.Close()
	read(t, conn, "campaignSnapshot")
	snapshot := subscribeSceneLoaded(t, conn, sc.ID)
	var session string
	if err := json.Unmarshal(snapshot["wallEditorSession"], &session); err != nil || session == "" {
		t.Fatal("missing wall editor session")
	}
	edit := func(seq uint64, open bool, nonce string) {
		sendCommand(t, conn, Command{Type: "npcBehavior", SceneID: sc.ID, Client: "wall-editor", Seq: seq, NPCEdit: &npcEdit{Operation: "wallEditor", Value: open, EditorSession: nonce}})
	}
	ack := func() {
		if msg := read(t, conn, "ack"); string(msg["error"]) != `""` {
			t.Fatalf("wall editor rejected: %s", msg["error"])
		}
	}
	phase := func(want string) {
		if msg := read(t, conn, "wallNavigation"); string(msg["phase"]) != `"`+want+`"` {
			t.Fatalf("phase: %s", msg["phase"])
		}
	}
	edit(1, true, session)
	phase("editing")
	if snap := read(t, conn, "snapshot"); string(snap["wallEditing"]) != "true" {
		t.Fatal("missing freeze in snapshot")
	}
	ack()
	edit(2, false, "previous-connection")
	ack()
	edit(3, false, session)
	phase("compiling")
	phase("ready")
	ack()
}

func TestNPCWallEditorFreezeAndGraphIdentity(t *testing.T) {
	s, ss, sc, tok := npcTestScene(t)
	start := time.Now()
	goal := npcDestination{Point: geom.ScenePoint{X: 50}, Speed: 2}
	if err := s.assignNPC(ss, sc, tok.ID, goal, nil, start); err != nil {
		t.Fatal(err)
	}
	a, b := &peer{}, &peer{}
	at := start.Add(time.Second)
	s.enterWallEditor(ss, sc, a, at)
	s.enterWallEditor(ss, sc, b, at)
	if r := sc.npcRoutes[tok.ID]; r.index >= 0 || sc.tokenAt(tok.ID, at.Add(time.Hour)).X != 2 {
		t.Fatal("movement continued during editing")
	}
	gm := &Member{ID: "wall-gm", GM: true, Role: "gm"}
	controller := &peer{sceneID: sc.ID, session: ss.ID, member: gm, out: make(chan any, 8)}
	s.command(ss, controller, Command{Type: "move", SceneID: sc.ID, AdministrativeMove: true, RealtimeMoveEpoch: sc.RealtimeMoveEpoch, Token: Token{ID: tok.ID, FloorID: tok.FloorID, X: 90}})
	if sc.Tokens[tok.ID].X != 2 {
		t.Fatal("administrative move escaped the freeze")
	}
	s.leaveWallEditor(ss, a)
	if sc.npcRoutes[tok.ID].index >= 0 {
		t.Fatal("another editor is active")
	}
	s.leaveWallEditor(ss, b)
	nav := sc.npcNav[tok.FloorID]
	if nav == nil || sc.npcRoutes[tok.ID].index < 0 {
		t.Fatal("route did not resume after compilation")
	}
	if err := s.assignNPC(ss, sc, tok.ID, npcDestination{Point: geom.ScenePoint{Y: 25}, Speed: 2}, nil, at); err != nil {
		t.Fatal(err)
	}
	if sc.npcNavigation(ss, tok.FloorID) != nav {
		t.Fatal("goal invalidated the graph")
	}
	sc.NPCBehavior = &npcBehavior{Paused: true}
	s.enterWallEditor(ss, sc, a, at)
	s.leaveWallEditor(ss, a)
	if sc.npcRoutes[tok.ID].index >= 0 || !sc.NPCBehavior.Paused {
		t.Fatal("editor cleared manual pause")
	}
	sc.NPCBehavior.Paused = false
	ss.CombatSceneID = sc.ID
	s.enterWallEditor(ss, sc, a, at)
	s.leaveWallEditor(ss, a)
	if sc.npcRoutes[tok.ID].index >= 0 || ss.CombatSceneID != sc.ID {
		t.Fatal("editor resumed combat movement")
	}
}

func TestNPCCompiledDirectedNavigation(t *testing.T) {
	_, ss, sc, tok := npcTestScene(t)
	f := sc.Floors[tok.FloorID]
	sc.ObstacleSettings.Collisions = true
	f.Obstacles = npcMixedGeometry()
	sc.Floors[f.ID] = f
	from, to := geom.ScenePoint{X: 70, Y: 70}, geom.ScenePoint{X: 870, Y: 390}
	path, err := sc.findNPCPath(ss, f.ID, from, to)
	if err != nil || len(path) < 2 {
		t.Fatalf("missing detour: %v %v", path, err)
	}
	for _, p := range path {
		if !CanMoveTokenSegment(sc, f.ID, from, p) {
			t.Fatal("illegal shortcut")
		}
		from = p
	}
	if from != to {
		t.Fatal("did not reach destination")
	}
	blocked := true
	side := 1
	g := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"a": {Y: -10}, "b": {Y: 10}}, Segments: map[string]board.ObstacleSegment{"wall": {A: "a", B: "b", Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &blocked}}}}
	segment := g.Segments["wall"]
	segment.Overrides.MovementSide = &side
	g.Segments["wall"] = segment
	f.Obstacles = g
	f.GeometryRevision++
	sc.Floors[f.ID] = f
	nav := sc.npcNavigation(ss, f.ID)
	asymmetric := false
	for i, a := range nav.nodes {
		for j, b := range nav.nodes {
			if i == j {
				continue
			}
			got := nav.link(sc, f.ID, i, j)
			if got != CanMoveTokenSegment(sc, f.ID, a, b) {
				t.Fatal("direction lost")
			}
			asymmetric = asymmetric || got != CanMoveTokenSegment(sc, f.ID, b, a)
		}
	}
	if !asymmetric {
		t.Fatal("fixture did not exercise a directed link")
	}
	clone := *g
	clone.Segments = maps.Clone(g.Segments)
	transparent := false
	segment.Overrides.BlocksVision = &transparent
	clone.Segments["wall"] = segment
	f.Obstacles = &clone
	f.GeometryRevision++
	sc.Floors[f.ID] = f
	if sc.npcNavigation(ss, f.ID) != nav {
		t.Fatal("identical collision policy triggered a build")
	}
	// Flip the allowed direction. Both positive and negative cached
	// answers that cross the barrier must be rechecked.
	reverse := -side
	segment.Overrides.MovementSide = &reverse
	edited := clone
	edited.Segments = maps.Clone(clone.Segments)
	edited.Segments["wall"] = segment
	f.Obstacles = &edited
	f.GeometryRevision++
	sc.Floors[f.ID] = f
	updated := sc.npcNavigation(ss, f.ID)
	if updated == nav || updated.edges.count == 0 || updated.edges.count >= nav.edges.count {
		t.Fatal("expected selective invalidation of directed links")
	}
	for i, a := range updated.nodes {
		for j, b := range updated.nodes {
			if i != j && updated.link(sc, f.ID, i, j) != CanMoveTokenSegment(sc, f.ID, a, b) {
				t.Fatal("stale link after reversing one-way barrier")
			}
		}
	}
}

func TestNPCAuraDoesNotRepeatRoundedExit(t *testing.T) {
	src := Token{X: 770, Y: 230}
	from := Token{X: 739.9996880312945, Y: 190.00023397843006}
	to := Token{X: 739.999, Y: 190}
	if math.Abs(npcDistance(auraPoint(src), auraPoint(from))-50) > 1e-10 {
		t.Fatal("invalid boundary fixture")
	}
	path := auraPath{from, to}
	for _, inside := range []bool{true, false} {
		events := auraCrossings(nil, "circle", 50, auraBarriers{}, auraPath{src, src}, []auraPath{path}, inside, "move")
		if inside && (len(events) != 1 || events[0].Enter || events[0].Fraction != 0) || !inside && len(events) != 0 {
			t.Fatalf("inside=%v events=%v", inside, events)
		}
	}
}

func TestNPCCommandPaysStationaryDamageBeforeAreaDeletion(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	start := time.Now()
	ss.RealIntervalMS = 1000
	ss.CharacterInstances["hero"] = WithResourceCurrent(ss.CharacterInstances["hero"], "hp", defs.IntegerStatValue(30))
	b := &effectClockBatch{ss: ss, clockTime: start}
	req := &manualAreaRequest{EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(3)}, FloorID: firstFloorID(sc), RadiusMeters: 1, DurationMS: -1, Color: defaultAreaColor}
	if err := b.createManualArea(sc, req, req.FloorID, start); err != nil {
		t.Fatal(err)
	}
	b.publish(s, start)
	s.enqueueNPCDecision(ss, sc, "unstarted", start, "")
	command := Command{Type: "areaDelete", SceneID: sc.ID, AreaID: sc.Areas[0].ID}
	for _, check := range []struct {
		offset time.Duration
		hp     int64
	}{{999 * time.Millisecond, 30}, {time.Second, 27}, {time.Second, 27}} {
		finish, err := s.beforeNPCCommand(ss, &peer{sceneID: sc.ID, member: m}, command, start.Add(check.offset))
		if err != nil {
			t.Fatal(err)
		}
		if finish != nil {
			finish(nil)
		}
		if hp := ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer(); hp != check.hp || sc.npcPending["unstarted"] == nil {
			t.Fatalf("at %v hp=%d expected %d", check.offset, hp, check.hp)
		}
	}
}

func TestNPCAuraDoesNotRepeatWallContact(t *testing.T) {
	_, ss, sc, tok := npcTestScene(t)
	f := sc.Floors[tok.FloorID]
	f.Obstacles = npcMixedGeometry()
	sc.Floors[f.ID] = f
	sc.ObstacleSettings.Collisions = true
	walls := (AreaEffect{}).barriers(ss, sc, f.ID)
	// A nearly parallel ray through (260,260) can reproduce a wall cut
	// a few ulps ahead of an already committed entry on every replan.
	emitter := Token{X: 270, Y: 230}
	from := Token{X: 259.9943779114622, Y: 260.01686626561343}
	to := Token{X: 259.9993779114622, Y: 259.9990139594826}
	if events := auraCrossings(nil, "grazing", 50, walls, auraPath{emitter, emitter}, []auraPath{{from, to}}, true, "move"); len(events) != 0 {
		t.Fatalf("replayed grazing contact: %+v", events)
	}
	// Each ray passes through a building corner. When the remaining
	// route starts at that contact, the rounded root must be consumed.
	for _, test := range []struct{ source, from, to Token }{
		{Token{X: 270, Y: 230}, Token{X: 260, Y: 189.999}, Token{X: 259.999, Y: 189.999}},
		{Token{X: 590, Y: 230}, Token{X: 580, Y: 189.999}, Token{X: 579.999, Y: 190}},
	} {
		source := auraPath{test.source, test.source}
		events := auraCrossings(nil, "corner", 50, walls, source, []auraPath{{test.from, test.to}}, false, "move")
		if len(events) != 1 || !events[0].Enter || events[0].Fraction <= 0 || events[0].Fraction >= 1 {
			t.Fatalf("expected one entry around corner: %+v", events)
		}
		rest := auraPath{events[0].Target, test.to}
		if more := auraCrossings(nil, "corner", 50, walls, source, []auraPath{rest}, true, "move"); len(more) != 0 {
			t.Fatalf("replayed contact: %+v", more)
		}
	}
}
