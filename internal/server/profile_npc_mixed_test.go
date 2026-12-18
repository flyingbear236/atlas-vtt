package server

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

const (
	npcMixedCount = 500
	npcMixedWalls = 481
	npcMixedHP    = 1000000
	npcMixedSeed  = 17122026
)

// Synthetic city: 15 blocks of buildings, open streets on all sides.
// Interior partitions give the graph real obstacle work; all destinations
// and spawn points are on the connected street network, never inside rooms.
func npcMixedGeometry() *board.ObstacleGeometry {
	g := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	block := true
	for b := 0; b < 15; b++ {
		node := func(x, y int) string {
			key := fmt.Sprintf("b%02d-%d-%d", b, x, y)
			g.Nodes[key] = geom.ScenePoint{X: float64(100 + 160*(b%5) + 30*x), Y: float64(100 + 160*(b/5) + 30*y)}
			return key
		}
		add := func(x, y, xx, yy int) {
			if len(g.Segments) >= npcMixedWalls {
				return
			}
			a, z := node(x, y), node(xx, yy)
			key := fmt.Sprintf("wall-%03d", len(g.Segments))
			g.Segments[key] = board.ObstacleSegment{A: a, B: z, Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block, BlocksVision: &block}}
		}
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				if x < 3 {
					add(x, y, x+1, y)
				}
				if y < 3 {
					add(x, y, x, y+1)
				}
				if x < 3 && y < 3 {
					add(x, y, x+1, y+1)
				}
			}
		}
	}
	return g
}

// Keep the street network but detach 48 diagonal partitions inside
// their rooms. A one-way wall exercises directed searches on this floor.
func npcDenseGeometry() *board.ObstacleGeometry {
	g := npcMixedGeometry()
	detached := 0
	for i := 0; detached < 48 && i < len(g.Segments); i++ {
		id := fmt.Sprintf("wall-%03d", i)
		edge := g.Segments[id]
		a, b := g.Nodes[edge.A], g.Nodes[edge.B]
		if a.X == b.X || a.Y == b.Y {
			continue
		}
		edge.A, edge.B = id+"-a", id+"-b"
		g.Nodes[edge.A] = geom.ScenePoint{X: a.X + 5, Y: a.Y + 5}
		g.Nodes[edge.B] = geom.ScenePoint{X: b.X - 5, Y: b.Y - 5}
		if detached == 0 {
			side := 1
			edge.Overrides.MovementSide = &side
		}
		g.Segments[id] = edge
		detached++
	}
	return g
}

func npcMixedFixture(t *testing.T, s *Server, dense bool) (*Session, *Scene, *Member, map[string]geom.ScenePoint) {
	t.Helper()
	raw, err := os.ReadFile("examples/definitions/ruleset-v05-spatial.toml")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(raw), "default = 30", "default = 1000000")
	source = strings.ReplaceAll(source, "stat.hp.current = 30", "stat.hp.current = 1000000")
	source += `
[stat.aura_hp]
name = "Aura damage counter"
default = 1000000
resource = true

[effect.bench_aura]
name = "NPC benchmark aura"
application = ["area"]
kind = "periodic"
apply = { path = "target.stat.aura_hp.current", formula = "value - source.damage" }
`
	s.defaultRuleset, err = ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	ss := createSessionForStorageTest(t, s, "Mixed NPC stress")
	gm := profileTestMember(ss, "gm")
	player := profileTestMember(ss, "player")
	sc := firstScene(ss)
	floor := firstFloorID(sc)
	layer := layerIDByKind(sc, floor, layerKindTokens)
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	sc.ObstacleSettings = board.ObstacleSettings{Collisions: true, FieldOfView: true, FogOfWar: true}
	sc.Fog = &fogGrid{ID: id(), Step: 4}
	ss.RealIntervalMS = 1000
	f := sc.Floors[floor]
	if dense {
		f.Obstacles = npcDenseGeometry()
	} else {
		f.Obstacles = npcMixedGeometry()
	}
	sc.Floors[floor] = f
	if err := board.ValidateObstacleGeometry(f.Obstacles); err != nil {
		t.Fatal(err)
	}
	if len(f.Obstacles.Segments) != npcMixedWalls {
		t.Fatal("fixture wall count")
	}
	sc.NPCBehavior = &npcBehavior{Paused: true, Automatic: false, Actors: map[string]npcActor{}, Zones: map[string]npcZone{}}
	var zoneIDs []string
	var centers []geom.ScenePoint
	for y := 0; y < 3; y++ {
		for x := 0; x < 7; x++ {
			p := geom.ScenePoint{X: float64(70 + 160*x), Y: float64(70 + 160*y)}
			key := fmt.Sprintf("place-%02d", len(centers))
			centers = append(centers, p)
			zoneIDs = append(zoneIDs, key)
			sc.NPCBehavior.Zones[key] = npcZone{ID: key, Name: key, Floor: floor, Weight: 1, StayMin: 1, StayMax: 1, Activity: "stay",
				Bounds: SceneRegion{Left: p.X - 8, Right: p.X + 8, Top: p.Y - 8, Bottom: p.Y + 8}}
		}
	}
	p := defaultNPCSettings()
	p.Speed, p.Visit, p.Wander, p.Wait = p.Speed*10, 1, 0, 0
	p.Gaze, p.Assigned, p.Places = "travel", true, zoneIDs
	starts := make(map[string]geom.ScenePoint, npcMixedCount)
	rng := rand.New(rand.NewPCG(npcMixedSeed, 1))
	for i := 0; i < npcMixedCount; i++ {
		key := fmt.Sprintf("npc-%03d", i)
		c := cloneCharacterInstance(ss.CharacterInstances["other"])
		c.ID, c.Name = key, key
		if c.ResourceCurrent == nil {
			c.ResourceCurrent = map[string]defs.StatValue{}
		}
		c.ResourceCurrent["hp"] = defs.IntegerStatValue(npcMixedHP)
		c.ResourceCurrent["aura_hp"] = defs.IntegerStatValue(npcMixedHP)
		ss.CharacterInstances[key] = c
		// Half of the crowd starts on the central street, so an aura
		// travelling along that street cannot miss the entire population.
		ci := i % len(centers)
		if i < npcMixedCount/2 {
			ci = 7 + i%7
		}
		at := centers[ci]
		at.X += rng.Float64()*16 - 8
		at.Y += rng.Float64()*16 - 8
		starts[key] = at
		sc.Tokens[key] = Token{ID: key, Name: key, CharacterInstanceID: key, FloorID: floor, LayerID: layer, X: at.X, Y: at.Y, Size: 10, Opacity: 1}
		sc.NPCBehavior.Actors[key] = npcActor{Character: key, Enabled: true, Settings: p}
	}
	sc.Tokens["aura-player"] = Token{ID: "aura-player", Name: "Aura player", CharacterInstanceID: "hero", FloorID: floor, LayerID: layer, X: 230, Y: 230, Size: 10, Opacity: 1, OwnerIDs: []string{player.ID}}
	rebuildCharacterReferences(ss)
	sc.rebuildRuntime()
	if ss.auraNPC(sc.Tokens["aura-player"]) {
		t.Fatal("aura owner must be classified as player")
	}
	// Constructive reachability check independent from the algorithm under
	// test: adjacent street centers are linked and every spawn connects to
	// its nearest center. Do not warm the navigation graph here.
	limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
	allowed := func(a, b geom.ScenePoint) bool { return sc.movementAllowed(floor, a, b, limits) }
	for i, center := range centers {
		for _, dx := range []float64{-8, 8} {
			for _, dy := range []float64{-8, 8} {
				if !allowed(center, geom.ScenePoint{X: center.X + dx, Y: center.Y + dy}) {
					t.Fatalf("place corners not reachable: %d", i)
				}
			}
		}
		if i%7 != 6 && !allowed(center, centers[i+1]) || i+7 < len(centers) && !allowed(center, centers[i+7]) {
			t.Fatalf("street network disconnected at %d", i)
		}
	}
	for i, pos := range starts {
		nearest := centers[0]
		for _, center := range centers {
			if npcDistance(pos, center) < npcDistance(pos, nearest) {
				nearest = center
			}
		}
		if !allowed(pos, nearest) {
			t.Fatalf("spawn not connected: %s", i)
		}
	}
	if allowed(centers[0], centers[8]) {
		t.Fatal("fixture lacks a blocked direct route")
	}
	if dense {
		// 50 actors can only choose a sealed room. Keep every spawn and
		// the other 20 places on the verified connected streets.
		room := sc.NPCBehavior.Zones[zoneIDs[0]]
		room.Bounds = SceneRegion{Left: 105, Top: 116, Right: 112, Bottom: 124}
		sc.NPCBehavior.Zones[room.ID] = room
		for i := range npcMixedCount {
			key := fmt.Sprintf("npc-%03d", i)
			actor := sc.NPCBehavior.Actors[key]
			actor.Settings.Places = zoneIDs[1:]
			if i%10 == 0 {
				actor.Settings.Places = zoneIDs[:1]
			}
			sc.NPCBehavior.Actors[key] = actor
		}
	}
	if err := sc.NPCBehavior.validate(); err != nil {
		t.Fatal(err)
	}
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	return ss, sc, gm, starts
}

type npcMixedWire struct {
	mu                                     sync.Mutex
	areaSent                               map[string]time.Time
	pingSent                               map[uint64]time.Time
	areaAckMS, pingMS                      []float64
	areaOK, areaRejected, pongs, errors    int
	bytes, npcBytes, messages, npcMessages int64
	playerMoveUpdates                      int
	playerMaxX                             float64
	fatal, readError, lastError            string
}

func (w *npcMixedWire) receive(raw []byte, at time.Time) {
	var msg struct {
		Type, Client, Error, Message, ID string
		X                                float64
		DiagnosticNonce                  uint64
	}
	if json.Unmarshal(raw, &msg) != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bytes += int64(len(raw))
	w.messages++
	switch msg.Type {
	case "move":
		if msg.ID == "aura-player" {
			w.playerMoveUpdates++
			w.playerMaxX = max(w.playerMaxX, msg.X)
		}
	case "npcPlans", "npcAdmin":
		w.npcBytes += int64(len(raw))
		w.npcMessages++
	case "ack":
		if sent, ok := w.areaSent[msg.Client]; ok {
			delete(w.areaSent, msg.Client)
			w.areaAckMS = append(w.areaAckMS, profileMillis(at.Sub(sent)))
			if msg.Error == "" {
				w.areaOK++
			} else {
				w.areaRejected++
				w.lastError = msg.Error
			}
		}
	case "diagnosticPong":
		if sent, ok := w.pingSent[msg.DiagnosticNonce]; ok {
			delete(w.pingSent, msg.DiagnosticNonce)
			w.pingMS = append(w.pingMS, profileMillis(at.Sub(sent)))
			w.pongs++
		}
	case "error", "storageError":
		w.errors++
		w.lastError = msg.Message
	case "fatal":
		w.fatal = msg.Message
	}
}

type npcMixedSnapshot struct {
	GraphCompileMS                                                                                                   float64
	Work                                                                                                             npcWork
	Writes                                                                                                           uint64
	Walking, Routes, Pending, BudgetStopped, Nodes, CachedEdges, Areas, PausedAreas, Moved, AuraDamaged, ZoneDamaged int
	AuraDamage, ZoneDamage                                                                                           int64
	PlayerX, PlayerY                                                                                                 float64
	Combat                                                                                                           bool
	at                                                                                                               time.Time
	positions                                                                                                        map[string]geom.ScenePoint
	auraHP, zoneHP                                                                                                   map[string]int64
}

func npcMixedSample(owner *campaignActor, cid, sid, floor string, starts map[string]geom.ScenePoint) npcMixedSnapshot {
	result := npcMixedSnapshot{positions: map[string]geom.ScenePoint{}, auraHP: map[string]int64{}, zoneHP: map[string]int64{}}
	owner.local.owned(func() {
		s := owner.local
		ss := s.sessions[cid]
		sc := ss.Scenes[sid]
		now := time.Now()
		result.at = now
		result.Work, result.Writes = sc.npcWork, s.writes
		result.Routes, result.Pending, result.Areas = len(sc.npcRoutes), len(sc.npcPending), len(sc.Areas)
		result.Combat = ss.CombatSceneID == sid
		for _, a := range sc.Areas {
			if a.Paused {
				result.PausedAreas++
			}
		}
		if nav := sc.npcNav[floor]; nav != nil {
			result.Nodes, result.CachedEdges = len(nav.nodes), nav.edges.count
			result.GraphCompileMS = profileMillis(nav.compileTime)
		}
		for _, r := range sc.npcRoutes {
			if r.index >= 0 && r.step.phase == "move" {
				result.Walking++
			}
		}
		for key, initial := range starts {
			if strings.Contains(sc.npcStatus(ss, key).Stop, "исчерпан бюджет") {
				result.BudgetStopped++
			}
			tok := sc.tokenAt(key, now)
			result.positions[key] = auraPoint(tok)
			if npcDistance(initial, auraPoint(tok)) > 1 {
				result.Moved++
			}
			c := ss.CharacterInstances[tok.CharacterInstanceID]
			result.auraHP[key], result.zoneHP[key] = c.ResourceCurrent["aura_hp"].Integer(), c.ResourceCurrent["hp"].Integer()
			ad := int64(npcMixedHP) - result.auraHP[key]
			zd := int64(npcMixedHP) - result.zoneHP[key]
			if ad > 0 {
				result.AuraDamaged++
				result.AuraDamage += ad
			}
			if zd > 0 {
				result.ZoneDamaged++
				result.ZoneDamage += zd
			}
		}
		player := sc.tokenAt("aura-player", now)
		result.PlayerX, result.PlayerY = player.X, player.Y
	})
	return result
}

// Opt-in real-time load profile, not a timing-sensitive unit test.
// Production SQLite writer, campaign actor, NPC scheduler and WS protocol;
// no browser, wall-clock speedups, mocked pathfinder or precomputed routes.
func TestProfileNPCMixed500(t *testing.T) {
	profileNPCMixed500(t, false)
}

func TestProfileNPCDense500(t *testing.T) {
	profileNPCMixed500(t, true)
}

func profileNPCMixed500(t *testing.T, dense bool) {
	output := loadProfileOutput(t, "ATLAS_NPC_STRESS_OUT")
	seconds := 60
	if v := os.Getenv("ATLAS_NPC_STRESS_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 15 || n > 300 {
			t.Fatal("ATLAS_NPC_STRESS_SECONDS must be 15..300")
		}
		seconds = n
	}
	oldProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(oldProcs)
	s := testServer(t, t.TempDir())
	ss, sc, gm, starts := npcMixedFixture(t, s, dense)
	cid, sid, floor := ss.ID, sc.ID, firstFloorID(sc)
	h := startTestActors(t, s)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	conn := profileActorSocket(t, host.URL, ss, gm)
	defer conn.Close()
	owner, err := h.acquire(cid)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.release()
	owner.local.owned(func() {
		random := rand.New(rand.NewPCG(npcMixedSeed, 2))
		owner.local.npcRandom = random.Float64
	})
	// Area creation before movement and unpause, via the same reliable WS
	// commands as the application, not direct mutation of runtime contacts.
	sendCommand(t, conn, Command{Type: "areaCreate", Client: "setup", Seq: 1, SceneID: sid, ManualArea: &manualAreaRequest{
		EffectID: "bench_aura", SourceFields: capturedFields{"source.damage": int64(1)}, FloorID: floor, RadiusMeters: 5, DurationMS: -1,
		Color: "#e2a36e", Visible: true, AnchorTokenID: "aura-player", Aura: &auraRule{Triggers: []string{"enter", "inside"}, IntervalMS: 1000, Repeat: "each", Targets: "npc", Outside: "auto"},
	}})
	if got := read(t, conn, "ack"); string(got["error"]) != `""` {
		t.Fatalf("aura creation failed: %s", got["error"])
	}
	before := npcMixedSample(owner, cid, sid, floor, starts)
	if before.ZoneDamage != 0 || before.AuraDamaged > 128 {
		t.Fatalf("unexpected initial damage: %d from aura, %d from zones", before.AuraDamaged, before.ZoneDamaged)
	}
	for key := range starts {
		if before.zoneHP[key] != npcMixedHP || before.auraHP[key] <= 0 || before.auraHP[key] > npcMixedHP {
			t.Fatalf("bad initial resources: %s", key)
		}
	}
	sendCommand(t, conn, Command{Type: "npcBehavior", Client: "setup", Seq: 2, SceneID: sid, NPCEdit: &npcEdit{Operation: "pauseScene", Value: false}})
	if got := read(t, conn, "ack"); string(got["error"]) != `""` {
		t.Fatalf("unpause failed: %s", got["error"])
	}
	// Warmup is outside the measured interval, covers staggered NPC starts.
	// Drain all incoming messages throughout warmup and the timed workload.
	_ = conn.SetReadDeadline(time.Time{})
	wire := &npcMixedWire{areaSent: map[string]time.Time{}, pingSent: map[uint64]time.Time{}}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				wire.mu.Lock()
				wire.readError = err.Error()
				wire.mu.Unlock()
				return
			}
			wire.receive(raw, time.Now())
		}
	}()
	defer func() { conn.Close(); <-readerDone }()
	time.Sleep(10 * time.Second)
	warm := npcMixedSample(owner, cid, sid, floor, starts)
	wire.mu.Lock()
	wire.bytes, wire.npcBytes, wire.messages, wire.npcMessages = 0, 0, 0, 0
	wire.errors, wire.playerMoveUpdates, wire.playerMaxX = 0, 0, 230
	wire.lastError = ""
	wire.mu.Unlock()
	cpuFile, err := os.Create(filepath.Join(output, "cpu.pprof"))
	if err != nil {
		t.Fatal(err)
	}
	defer cpuFile.Close()
	if err := pprof.StartCPUProfile(cpuFile); err != nil {
		t.Fatal(err)
	}
	profileRunning := true
	defer func() {
		if profileRunning {
			pprof.StopCPUProfile()
		}
	}()
	var memBefore, memAfter runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	cpuBefore, _ := npcProcessUsage()
	start := time.Now()
	offeredMoves, sentMoves, offeredAreas, offeredPings := 0, 0, 0, 0
	sendErrors := 0
	var offerLagMS []float64
	send := func(c Command) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		if err := conn.WriteJSON(c); err != nil {
			sendErrors++
			return false
		}
		return true
	}
	// Open-loop load: five motion samples per second, one area and two
	// pings per second. No waiting for ACKs between offers. Unique reliable
	// area streams prevent one unacknowledged area from making all later
	// offers fatal due to a sequence gap on the old implementation.
	for step := 0; step < seconds*5; step++ {
		due := start.Add(time.Duration(step) * 200 * time.Millisecond)
		time.Sleep(time.Until(due))
		offerLagMS = append(offerLagMS, profileMillis(time.Since(due)))
		if step%5 == 0 {
			offeredAreas++
			key := fmt.Sprintf("area-%03d", step/5)
			req := &manualAreaRequest{FloorID: floor, Center: geom.ScenePoint{X: float64(230 + 160*((step/5)%4)), Y: 230},
				RadiusMeters: 4, DurationMS: 5000, Color: "#e2a36e", Visible: true, EffectID: "burning", SourceFields: capturedFields{"source.damage": int64(1)}}
			if step/5%2 == 1 {
				req.EffectID, req.SourceFields, req.Color = "blind", nil, areaPalette["grey"]
				req.BlocksVision = true
			}
			wire.mu.Lock()
			wire.areaSent[key] = time.Now()
			wire.mu.Unlock()
			send(Command{Type: "areaCreate", Client: key, Seq: 1, SceneID: sid, ManualArea: req})
		}
		if step%5 == 0 || step%5 == 2 {
			offeredPings++
			nonce := uint64(offeredPings)
			wire.mu.Lock()
			wire.pingSent[nonce] = time.Now()
			wire.mu.Unlock()
			send(Command{Type: "diagnosticPing", DiagnosticNonce: nonce})
		}
		offeredMoves++
		x := float64(step % 64)
		if x > 32 {
			x = 64 - x
		}
		// Sweep the central street: 20 world units per sample, no teleport
		// across walls, same scene/floor, and a real player-owned token.
		if send(Command{Type: "move", SceneID: sid, Token: Token{ID: "aura-player", FloorID: floor, X: 230 + 20*x, Y: 230}}) {
			sentMoves++
		}
		if sendErrors > 0 {
			break // websocket writes after a timeout are unusable
		}
	}
	time.Sleep(time.Until(start.Add(time.Duration(seconds) * time.Second)))
	elapsed := time.Since(start)
	runtime.ReadMemStats(&memAfter)
	cpuAfter, rss := npcProcessUsage()
	// Freeze the measurement's wire counters before the final actor query.
	wire.mu.Lock()
	report := map[string]any{
		"requestedSeconds": seconds, "elapsedSeconds": elapsed.Seconds(), "warmupSeconds": 10,
		"seed": npcMixedSeed, "npcs": npcMixedCount, "wallSegments": npcMixedWalls, "places": 21,
		"npcSpeedMultiplier": 10, "go": runtime.Version(), "os": runtime.GOOS, "gomaxprocs": runtime.GOMAXPROCS(0),
		"offeredMoves": offeredMoves, "sentMoves": sentMoves, "playerMoveUpdates": wire.playerMoveUpdates, "playerMaxX": wire.playerMaxX, "offeredAreas": offeredAreas, "areaAccepted": wire.areaOK,
		"areaRejected": wire.areaRejected, "areaUnconfirmed": len(wire.areaSent), "areaAckMs": stats(wire.areaAckMS),
		"offeredPings": offeredPings, "pongs": wire.pongs, "pingUnconfirmed": len(wire.pingSent), "pingMs": stats(wire.pingMS),
		"wsBytes": wire.bytes, "wsNpcBytes": wire.npcBytes, "wsMessages": wire.messages, "wsNpcMessages": wire.npcMessages,
		"offerLagMs": stats(offerLagMS), "sendErrors": sendErrors, "serverErrors": wire.errors, "fatal": wire.fatal, "lastError": wire.lastError, "readError": wire.readError,
		"allocatedBytes": memAfter.TotalAlloc - memBefore.TotalAlloc, "heapBeforeBytes": memBefore.HeapAlloc, "heapAfterBytes": memAfter.HeapAlloc,
		"gcCount": memAfter.NumGC - memBefore.NumGC, "gcPauseNs": memAfter.PauseTotalNs - memBefore.PauseTotalNs,
	}
	if cpuBefore >= 0 && cpuAfter >= cpuBefore {
		report["processCPUSeconds"] = cpuAfter - cpuBefore
	}
	if rss > 0 {
		report["processWorkingSetBytes"] = rss
	}
	wire.mu.Unlock()
	pprof.StopCPUProfile()
	profileRunning = false
	if err := cpuFile.Close(); err != nil {
		t.Error(err)
	}
	sampleAt := time.Now()
	end := npcMixedSample(owner, cid, sid, floor, starts)
	report["finalSampleDelayMs"] = profileMillis(time.Since(sampleAt))
	report["before"], report["warm"], report["end"] = before, warm, end
	report["actorCounterWindowSeconds"] = end.at.Sub(warm.at).Seconds()
	moved, auraDamaged, zoneDamaged := 0, 0, 0
	for key := range starts {
		if npcDistance(warm.positions[key], end.positions[key]) > 1 {
			moved++
		}
		if end.auraHP[key] < warm.auraHP[key] {
			auraDamaged++
		}
		if end.zoneHP[key] < warm.zoneHP[key] {
			zoneDamaged++
		}
	}
	report["measuredMovedNPCs"], report["measuredAuraDamagedNPCs"], report["measuredZoneDamagedNPCs"] = moved, auraDamaged, zoneDamaged
	report["measuredAuraDamage"], report["measuredZoneDamage"] = end.AuraDamage-warm.AuraDamage, end.ZoneDamage-warm.ZoneDamage
	report["measuredSearches"] = end.Work.Searches - warm.Work.Searches
	report["measuredEdgeChecks"] = end.Work.EdgeChecks - warm.Work.EdgeChecks
	report["measuredDecisions"] = end.Work.Decisions - warm.Work.Decisions
	report["measuredRetries"] = end.Work.Retries - warm.Work.Retries
	report["measuredGraphBuilds"] = end.Work.GraphBuilds - warm.Work.GraphBuilds
	report["measuredAuraPairs"] = end.Work.AuraPairs - warm.Work.AuraPairs
	report["measuredAuraContacts"] = end.Work.AuraContacts - warm.Work.AuraContacts
	report["measuredPlanEntries"] = end.Work.PlanEntries - warm.Work.PlanEntries
	report["measuredWrites"] = end.Writes - warm.Writes
	report["dense"] = dense
	report["measuredBudgetStops"] = end.Work.BudgetStops - warm.Work.BudgetStops
	report["measuredCacheHits"] = end.Work.CacheHits - warm.Work.CacheHits
	report["measuredLateEvents"] = end.Work.LateEvents - warm.Work.LateEvents
	report["measuredEvents"] = end.Work.Events - warm.Work.Events
	writeLoadProfile(t, output, report)
	if dense {
		if end.Nodes != 1060 || end.Work.Retries == warm.Work.Retries {
			t.Errorf("missing dense geometry or unreachable targets")
		}
		for i := 0; i < npcMixedCount; i += 10 {
			key := fmt.Sprintf("npc-%03d", i)
			if end.positions[key] != starts[key] {
				t.Fatalf("NPC %s moved towards a sealed room", key)
			}
		}
	}
	t.Logf("NPC mixed stress: %.2fs; searches=%v, edges=%v, retries=%v, pings=%v, area ACKs=%v; aura damage to %d NPCs, zone damage to %d NPCs",
		elapsed.Seconds(), report["measuredSearches"], report["measuredEdgeChecks"], report["measuredRetries"], report["pongs"], report["areaAccepted"], auraDamaged, zoneDamaged)
	// Baseline overload is data, never a latency assertion. These checks
	// catch an empty or semantically incorrect workload instead.
	if end.Combat || moved < 100 || auraDamaged < 20 || zoneDamaged == 0 ||
		end.Work.Searches <= warm.Work.Searches || math.Abs(end.PlayerY-230) > 1 {
		t.Errorf("workload not exercised (or server overloaded): %+v; see results.json", end)
	}
	if report["areaAccepted"].(int) == 0 || report["pongs"].(int) == 0 || report["playerMoveUpdates"].(int) < 5 || report["playerMaxX"].(float64) < 270 || sendErrors != 0 {
		t.Errorf("no successful area/diagnostic workload or broken socket; see results.json")
	}
}
