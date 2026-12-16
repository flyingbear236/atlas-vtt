package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

func profileMillis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func profileGC(before, after runtime.MemStats) map[string]float64 {
	var pauses []float64
	count := after.NumGC - before.NumGC
	for i := range min(count, uint32(len(after.PauseNs))) {
		n := after.NumGC - 1 - i
		pauses = append(pauses, profileMillis(time.Duration(after.PauseNs[n%uint32(len(after.PauseNs))])))
	}
	return stats(pauses)
}

func profileStorageSizes(t *testing.T, s *Server) map[string]int64 {
	t.Helper()
	sizes := make(map[string]int64, 2)
	for _, file := range []string{dbName, dbName + "-wal"} {
		info, err := os.Stat(filepath.Join(s.root, file))
		if os.IsNotExist(err) && file != dbName {
			sizes[file] = 0
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		sizes[file] = info.Size()
	}
	return sizes
}

func profileGeneration(t *testing.T, s *Server) int64 {
	t.Helper()
	var n int64
	if err := s.hub.reader.QueryRow("SELECT generation FROM storage WHERE singleton=1").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Production routes backed by the Actor, writer and fog worker. Shutdown runs
// after the browser connections registered by the caller have been closed.
func TestProfileCampaignActors(t *testing.T) {
	output := loadProfileOutput(t, "ATLAS_ACTOR_PROFILE")
	rows := map[string]any{}
	scenarios := []struct {
		name string
		run  func(*testing.T) any
	}{
		{"cold-campaigns", profileColdCampaigns},
		{"realtime-checkpoints", profileRealtimeCheckpoints},
		{"npc-fog-editing", profileNPCFogEditing},
		{"sleep-wake", profileSleepWake},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) { rows[scenario.name] = scenario.run(t) })
	}
	writeLoadProfile(t, output, map[string]any{"scenarios": rows})
}

func profileColdCampaigns(t *testing.T) any {
	var rows []map[string]any
	for _, count := range []int{1, 5, 10} {
		t.Run(fmt.Sprintf("%d-stored", count), func(t *testing.T) {
			root := t.TempDir()
			fixture := testServer(t, root)
			var active loadCampaign
			for i := range count {
				cid, scene, accounts := combatProfileFixture(t, fixture, fmt.Sprintf("Stored %d", i), raster.Asset{})
				if i == 0 {
					active = loadCampaign{sessionID: cid, sceneID: scene, accounts: accounts}
				}
			}
			if err := fixture.stop(); err != nil {
				t.Fatal(err)
			}
			startup := time.Now()
			s, err := openServer(root, true)
			if err != nil {
				t.Fatal(err)
			}
			h := startTestActors(t, s)
			startupMS := profileMillis(time.Since(startup))
			host := httptest.NewServer(s.routes())
			defer host.Close()
			for _, account := range active.accounts {
				active.sockets = append(active.sockets, dialLoadAccount(t, host.URL, &active, account))
			}
			if len(h.actors()) != 1 {
				t.Fatal("opening one table woke unrelated campaigns")
			}
			const rounds = 24
			var ack, hp []float64
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			start := time.Now()
			for round := range rounds {
				samples := runLoadCampaignRound(t, []loadCampaign{active}, uint64(round+1), start.Add(time.Duration(round)*200*time.Millisecond))
				for _, sample := range samples[0] {
					ack = append(ack, sample.AckMS)
					hp = append(hp, sample.HPMS)
				}
			}
			runtime.ReadMemStats(&after)
			rows = append(rows, map[string]any{"storedCampaigns": count, "activeCampaigns": 1, "startupMs": startupMS, "actions": len(ack), "ackMs": stats(ack), "remoteHpMs": stats(hp),
				"allocatedBytesPerAction": (after.TotalAlloc - before.TotalAlloc) / uint64(len(ack)), "heapBeforeBytes": before.HeapAlloc, "heapAfterBytes": after.HeapAlloc, "storageBytes": profileStorageSizes(t, s)})
		})
	}
	return rows
}

func profileTestMember(ss *Session, role string) *Member {
	m := &Member{ID: id(), Name: role, Role: role, GM: role == "gm", Secret: id()}
	ss.Members[m.ID] = m
	ss.Keys[m.Secret] = m.ID
	return m
}

func profileCampaignPeer(ss *Session, sc *Scene, m *Member) *peer {
	return &peer{session: ss.ID, sceneID: sc.ID, floorID: firstFloorID(sc), member: m, out: make(chan any, 8)}
}

func profileRealtimeCheckpoints(t *testing.T) any {
	s := testServer(t, t.TempDir())
	// Drive the same flush method on exact window boundaries so the assertion
	// is independent of ticker phase and CI scheduling.
	s.flushInterval = time.Hour
	ss := createSessionForStorageTest(t, s, "Movement")
	sc := firstScene(ss)
	const players, hz, windows = 8, 20, 12
	var ids, tokens [players]string
	for i := range players {
		member := profileTestMember(ss, "player")
		ids[i] = member.ID
		token := Token{ID: fmt.Sprintf("mover-%d", i), Name: member.Name, FloorID: firstFloorID(sc), LayerID: layerIDByKind(sc, firstFloorID(sc), layerKindTokens), OwnerIDs: []string{member.ID}, Size: 24, Opacity: 1, X: 100, Y: float64(100 + 60*i)}
		tokens[i] = token.ID
		addBrowserToken(ss, sc, token)
	}
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, s)
	a, err := h.acquire(ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	var peers [players]*peer
	a.local.owned(func() {
		ss = a.local.sessions[ss.ID]
		sc = firstScene(ss)
		for i, member := range ids {
			peers[i] = profileCampaignPeer(ss, sc, ss.Members[member])
		}
	})
	sequence := profileGeneration(t, s)
	storageStart := profileStorageSizes(t, s)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	peakHeap := before.HeapAlloc
	processStart := readProcessStats(os.Getpid())
	peakRSS := processStart.WorkingSet
	overruns := 0
	const ticks = hz * 5
	var calls, flushes []float64
	var checkpoints []map[string]int64
	start := time.Now()
	for window := range windows {
		sampleStart := time.Now()
		for tick := range ticks {
			time.Sleep(time.Until(sampleStart.Add(time.Duration(tick) * time.Second / hz)))
			for i, p := range peers {
				position := Token{ID: tokens[i], X: float64(101 + window*ticks + tick), Y: float64(100 + 60*i)}
				began := time.Now()
				var accepted bool
				if err := a.call(256, func() {
					a.local.command(ss, p, Command{Type: "move", Token: position})
					accepted = sc.Tokens[position.ID].X == position.X
				}); err != nil {
					t.Fatal(err)
				}
				calls = append(calls, profileMillis(time.Since(began)))
				if !accepted {
					t.Fatalf("window %d tick %d rejected the move for %s", window, tick, position.ID)
				}
			}
		}
		if time.Since(sampleStart) > 5*time.Second {
			overruns++
		}
		time.Sleep(time.Until(sampleStart.Add(5 * time.Second)))
		if got := profileGeneration(t, s); got != sequence {
			t.Fatalf("window %d wrote intermediate positions: %d -> %d", window, sequence, got)
		}
		if window == 0 {
			if err := setWriteFailure(s.root, true); err != nil {
				t.Fatal(err)
			}
			var failure error
			var kept int
			a.local.owned(func() { failure = a.local.flushLocked(); kept = len(a.local.dirtyPoses) })
			if err := setWriteFailure(s.root, false); err != nil {
				t.Fatal(err)
			}
			if failure == nil || kept != players || profileGeneration(t, s) != sequence {
				t.Fatal("failed transaction did not preserve the pending poses")
			}
		}
		began := time.Now()
		var flushErr error
		var pending int
		a.local.owned(func() { pending = len(a.local.dirtyPoses); flushErr = a.local.flushLocked() })
		flushes = append(flushes, profileMillis(time.Since(began)))
		if flushErr != nil || pending != players || profileGeneration(t, s) != sequence+1 {
			t.Fatalf("window %d did not commit exactly one batch of %d poses: pending=%d err=%v", window, players, pending, flushErr)
		}
		sequence++
		var history int
		if err := h.reader.QueryRow("SELECT count(*) FROM change_parts WHERE campaign=?", ss.ID).Scan(&history); err != nil || history != 0 {
			t.Fatalf("realtime history rows=%d err=%v", history, err)
		}
		for i := range players {
			var data []byte
			var stored Token
			err := h.reader.QueryRow("SELECT body FROM objects WHERE campaign=? AND scene=? AND kind='token' AND id=?", ss.ID, sc.ID, tokens[i]).Scan(&data)
			if err != nil || json.Unmarshal(data, &stored) != nil || stored.X != float64(100+(window+1)*ticks) {
				t.Fatalf("window %d player %d has wrong durable pose: %+v err=%v", window, i, stored, err)
			}
		}
		runtime.ReadMemStats(&after)
		peakHeap = max(peakHeap, after.HeapAlloc)
		peakRSS = max(peakRSS, readProcessStats(os.Getpid()).WorkingSet)
		checkpoints = append(checkpoints, profileStorageSizes(t, s))
	}
	var idleErr error
	a.local.owned(func() { idleErr = a.local.flushLocked() })
	if idleErr != nil || profileGeneration(t, s) != sequence {
		t.Fatalf("idle flush wrote a transaction: %v", idleErr)
	}
	return map[string]any{"players": players, "requestedHzPerPlayer": hz, "windows": windows, "moves": len(calls), "commits": windows, "failedFlushes": 1,
		"moveMs": stats(calls), "flushMs": stats(flushes), "elapsedSeconds": time.Since(start).Seconds(),
		"sampledPeakHeapBytes": peakHeap, "allocatedBytes": after.TotalAlloc - before.TotalAlloc, "gcCycles": after.NumGC - before.NumGC,
		"overrunWindows": overruns, "gcPauseMs": profileGC(before, after), "sampledPeakWorkingSetBytes": peakRSS,
		"processCpuSeconds": readProcessStats(os.Getpid()).CPUSeconds - processStart.CPUSeconds,
		"storageStartBytes": storageStart, "storageBytesByWindow": checkpoints}
}

func profileActorSocket(t *testing.T, host string, ss *Session, member *Member) *websocket.Conn {
	t.Helper()
	socket := dialRaw(t, host, map[string]string{"session": ss.ID, "key": member.Secret})
	read(t, socket, "campaignSnapshot")
	subscribeSceneLoaded(t, socket, firstScene(ss).ID)
	return socket
}

func profilePing(t *testing.T, conn *websocket.Conn, nonce uint64) float64 {
	t.Helper()
	began := time.Now()
	sendCommand(t, conn, Command{Type: "diagnosticPing", DiagnosticNonce: nonce})
	message := read(t, conn, "diagnosticPong")
	var got uint64
	if json.Unmarshal(message["diagnosticNonce"], &got) != nil || got != nonce {
		t.Fatalf("wrong pong: %v", message)
	}
	return profileMillis(time.Since(began))
}

func profileEditWall(scene, floor string, revision, seq uint64, client string, x float64) Command {
	return Command{Type: "patchObstacles", SceneID: scene, FloorID: floor, Seq: seq, Client: client, ExpectedGeometryRevision: &revision,
		ObstaclePatch: &board.ObstaclePatch{ObstacleGeometry: board.ObstacleGeometry{
			Nodes:    map[string]geom.ScenePoint{client + "-a": {X: x, Y: 450}, client + "-b": {X: x, Y: 500}},
			Segments: map[string]board.ObstacleSegment{client: {A: client + "-a", B: client + "-b", Kind: "wall"}},
		}}}
}

func profileNPCFogEditing(t *testing.T) any {
	s := testServer(t, t.TempDir())
	s.flushInterval = time.Hour
	ss := createSessionForStorageTest(t, s, "Busy table")
	neighbor := createSessionForStorageTest(t, s, "Neighbor")
	gm1, gm2 := profileTestMember(ss, "gm"), profileTestMember(ss, "gm")
	scout := profileTestMember(ss, "player")
	var neighborGM *Member
	for _, m := range neighbor.Members {
		neighborGM = m
	}
	sc := firstScene(ss)
	cid, sid := ss.ID, sc.ID
	floor := firstFloorID(sc)
	layer := layerIDByKind(sc, floor, layerKindTokens)
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	sc.ObstacleSettings = board.ObstacleSettings{Collisions: true, FieldOfView: true, FogOfWar: true}
	sc.Fog = &fogGrid{ID: id(), Step: 4}
	// Keep the barriers beside the lanes. NPCs have valid walking routes
	// throughout the edit and the scout has room to accumulate exploration.
	f := sc.Floors[floor]
	geometry := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	const walls, npcs = 64, 100
	for i := range walls {
		id := fmt.Sprintf("wall-%d", i)
		x := float64(450 + 16*i)
		geometry.Nodes[id+"-a"] = geom.ScenePoint{X: x, Y: 40}
		geometry.Nodes[id+"-b"] = geom.ScenePoint{X: x, Y: 380}
		geometry.Segments[id] = board.ObstacleSegment{A: id + "-a", B: id + "-b", Kind: "wall"}
	}
	f.Obstacles = geometry
	sc.Floors[floor] = f
	sc.NPCOrders = make(map[string]npcOrder, npcs)
	for i := range npcs {
		token := Token{ID: fmt.Sprintf("walker-%d", i), Name: "Walker", FloorID: floor, LayerID: layer, X: float64(20 + 30*(i%10)), Y: float64(20 + 30*(i/10)), Size: 12, Opacity: 1}
		addBrowserToken(ss, sc, token)
		token = sc.Tokens[token.ID]
		sc.NPCOrders[token.ID] = newNPCOrder(token, npcDestination{Point: geom.ScenePoint{X: token.X + 95, Y: token.Y}, Speed: 5}, nil)
	}
	addBrowserToken(ss, sc, Token{ID: "scout", Name: "Scout", FloorID: floor, LayerID: layer, X: 15, Y: 15, Size: 12, Opacity: 1, OwnerIDs: []string{scout.ID}})
	rebuildCharacterReferences(ss)
	sc.rebuildRuntime()
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, s)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	a := profileActorSocket(t, host.URL, ss, gm1)
	b := profileActorSocket(t, host.URL, ss, gm2)
	player := profileActorSocket(t, host.URL, ss, scout)
	quiet := profileActorSocket(t, host.URL, neighbor, neighborGM)
	sendCommand(t, player, Command{Type: "activeToken", SceneID: sid, ActiveTokenID: "scout"})
	read(t, player, "fogPatch")
	var started int
	owner, err := h.acquire(cid)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.release()
	deadline := time.Now().Add(10 * time.Second)
	for started < npcs {
		owner.local.owned(func() {
			scene := owner.local.sessions[cid].Scenes[sid]
			started = 0
			for _, route := range scene.npcRoutes {
				if route.index >= 0 {
					started++
				}
			}
		})
		if time.Now().After(deadline) {
			t.Fatalf("only %d/%d NPC routes running", started, npcs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var idlePing, loadedPing, editAck []float64
	for i := range 8 {
		idlePing = append(idlePing, profilePing(t, quiet, uint64(i+1)))
	}

	revision := f.GeometryRevision
	// Two requests with the same base revision must not both commit.
	began := time.Now()
	sendCommand(t, a, profileEditWall(sid, floor, revision, 1, "editor-a", 30))
	sendCommand(t, b, profileEditWall(sid, floor, revision, 1, "editor-b", 60))
	first := read(t, a, "ack")
	second := read(t, b, "ack")
	aWon, bWon := string(first["error"]) == `""`, string(second["error"]) == `""`
	if aWon == bWon {
		t.Fatalf("concurrent edit must produce one success and one conflict: %s %s", first["error"], second["error"])
	}
	editAck = append(editAck, profileMillis(time.Since(began)))
	revision++
	loser, name, x := b, "editor-b", 60.
	if bWon {
		loser, name, x = a, "editor-a", 30
		b.Close()
	} else {
		a.Close()
	}
	sendCommand(t, loser, profileEditWall(sid, floor, revision, 2, name, x))
	if got := read(t, loser, "ack"); string(got["error"]) != `""` {
		t.Fatalf("retry with fresh geometry: %s", got["error"])
	}
	revision++

	// Simulate disk delay by occupying the writer connection. The probe must
	// round-trip in the other campaign while the edit is still blocked.
	tx, err := s.database.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	blockedAt := time.Now()
	sendCommand(t, loser, profileEditWall(sid, floor, revision, 3, name, x+5))
	deadline = time.Now().Add(3 * time.Second)
	for s.database.writer.bytes.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("edit did not reach blocked writer")
		}
		time.Sleep(time.Millisecond)
	}
	for i := range 8 {
		loadedPing = append(loadedPing, profilePing(t, quiet, uint64(i+101)))
	}
	time.Sleep(time.Until(blockedAt.Add(350 * time.Millisecond)))
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, loser, "ack"); string(got["error"]) != `""` {
		t.Fatalf("edit after writer release: %s", got["error"])
	}
	blockedEditMS := profileMillis(time.Since(blockedAt))
	revision++

	busyPing := make([]float64, 0, 24)
	var latestPose float64
	var finalWalls int
	const edits = 24
	for i := range edits {
		began = time.Now()
		sendCommand(t, loser, profileEditWall(sid, floor, revision, uint64(i+4), name, x+float64(6+i)))
		busyPing = append(busyPing, profilePing(t, quiet, uint64(i+201)))
		if got := read(t, loser, "ack"); string(got["error"]) != `""` {
			t.Fatalf("wall edit %d: %s", i, got["error"])
		}
		editAck = append(editAck, profileMillis(time.Since(began)))
		revision++
		sendCommand(t, player, Command{Type: "move", SceneID: sid, Token: Token{ID: "scout", X: float64(16 + i), Y: 15}})
		profilePing(t, player, uint64(i+301))
		time.Sleep(time.Until(began.Add(100 * time.Millisecond)))
	}
	owner.local.owned(func() {
		scene := owner.local.sessions[cid].Scenes[sid]
		latestPose = scene.tokenAt("walker-0", time.Now()).X
		finalWalls = len(scene.Floors[floor].Obstacles.Segments)
	})
	if latestPose <= 20 || finalWalls != walls+2 {
		t.Fatalf("NPC or GM edits failed to advance: pose=%v walls=%d", latestPose, finalWalls)
	}
	var editsStored int
	if err := h.reader.QueryRow("SELECT count(*) FROM change_parts WHERE campaign=? AND scene=?", cid, sid).Scan(&editsStored); err != nil || editsStored != edits+3 {
		t.Fatalf("expected %d successful wall ChangeSets, got %d: %v", edits+3, editsStored, err)
	}
	return map[string]any{"npcs": npcs, "initialWalls": walls, "confirmedEdits": editsStored, "conflictingEdits": 1, "editAckMs": stats(editAck),
		"neighborBeforeMs": stats(idlePing), "neighborDuringEditsMs": stats(busyPing), "neighborWithWriterBlockedMs": stats(loadedPing), "blockedEditMs": blockedEditMS,
		"storageBytes": profileStorageSizes(t, s)}
}

func profileSleepWake(t *testing.T) any {
	s := testServer(t, t.TempDir())
	const campaigns, cycles = 5, 10
	var ids []string
	for i := range campaigns {
		cid, _, _ := combatProfileFixture(t, s, fmt.Sprintf("Dormant %d", i), raster.Asset{})
		ids = append(ids, cid)
	}
	h := startTestActors(t, s)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	initialGoroutines := runtime.NumGoroutine()
	var wake, evict []float64
	for range cycles {
		for _, cid := range ids {
			began := time.Now()
			a, err := h.acquire(cid)
			if err != nil {
				t.Fatal(err)
			}
			wake = append(wake, profileMillis(time.Since(began)))
			var count int
			var clockErr error
			a.local.owned(func() {
				count = len(firstScene(a.local.sessions[cid]).Tokens)
				clockErr = a.local.processEffectClocks(time.Now(), false)
			})
			a.release()
			if count != 40 || clockErr != nil {
				t.Fatalf("wake lost scene contents: count=%d err=%v", count, clockErr)
			}
			var slept bool
			began = time.Now()
			a.local.owned(func() { slept = a.trySleep(time.Now().Add(actorIdle)) })
			if !slept {
				t.Fatal("idle campaign could not be unloaded")
			}
			a.stopOnce.Do(func() { close(a.halt) })
			<-a.done
			if h.root.database.lookup(cid) != nil || len(h.actors()) != 0 {
				t.Fatal("retained actor or row index after eviction")
			}
			evict = append(evict, profileMillis(time.Since(began)))
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	return map[string]any{"campaigns": campaigns, "cycles": cycles, "wakeMs": stats(wake), "evictMs": stats(evict),
		"heapBeforeBytes": before.HeapAlloc, "heapAfterBytes": after.HeapAlloc, "goroutinesBefore": initialGoroutines, "goroutinesAfter": runtime.NumGoroutine()}
}
