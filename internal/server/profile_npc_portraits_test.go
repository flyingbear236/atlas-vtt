package server

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"net/http/httptest"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// Opt-in server profile. Keep the 45-second measurement window and normal
// walking speed independent of the accelerated area and aura stress tests.
func TestProfileNPCPortraits500(t *testing.T) {
	output := loadProfileOutput(t, "ATLAS_NPC_PORTRAITS_OUT")
	const warmup = 10 * time.Second
	const duration = 45 * time.Second
	const interval = 250 * time.Millisecond
	const pings = int(duration / interval)

	s := testServer(t, t.TempDir())
	ss, sc, gm, starts := npcMixedFixture(t, s, false)
	catalog, err := loadAppearance()
	if err != nil {
		t.Fatal(err)
	}
	cid, sid, floor := ss.ID, sc.ID, firstFloorID(sc)
	speed := defaultNPCSettings().Speed
	for key := range starts {
		actor := sc.NPCBehavior.Actors[key]
		actor.Settings.Speed = speed
		sc.NPCBehavior.Actors[key] = actor
		c := ss.CharacterInstances[key]
		c.Appearance, err = catalog.GenerateNPC(key)
		if err != nil {
			t.Fatal(err)
		}
		ss.CharacterInstances[key] = c
	}
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, s)
	host := httptest.NewServer(s.routes())
	defer host.Close()
	conn := dialRaw(t, host.URL, map[string]string{"session": ss.ID, "key": gm.Secret, "npcPlanDelta": "v1"})
	defer conn.Close()
	read(t, conn, "campaignSnapshot")
	snap := subscribeSceneLoaded(t, conn, sid)

	var tokens map[string]struct{ Appearance *struct{ Seed string } }
	if err := json.Unmarshal(snap["tokens"], &tokens); err != nil {
		t.Fatal(err)
	}
	if len(starts) != 500 {
		t.Fatalf("expected 500 NPCs, got %d", len(starts))
	}
	for id := range starts {
		if portrait := tokens[id].Appearance; portrait == nil || portrait.Seed != id {
			t.Fatalf("missing or wrong portrait for %s", id)
		}
	}

	owner, err := h.acquire(cid)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.release()
	owner.local.owned(func() { owner.local.npcRandom = rand.New(rand.NewPCG(npcMixedSeed, 2)).Float64 })
	sendCommand(t, conn, Command{Type: "npcBehavior", Client: "setup", Seq: 1, SceneID: sid, NPCEdit: &npcEdit{Operation: "pauseScene", Value: false}})
	if got := read(t, conn, "ack"); string(got["error"]) != "\"\"" {
		t.Fatalf("unpause %s", got["error"])
	}

	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	w := &npcMixedWire{pingSent: map[uint64]time.Time{}}
	var sawDelta atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				w.mu.Lock()
				w.readError = err.Error()
				w.mu.Unlock()
				return
			}
			w.receive(raw, time.Now())
			if !sawDelta.Load() && bytes.Contains(raw, []byte(`"baseVersion":`)) {
				sawDelta.Store(true)
			}
		}
	}()
	defer func() { conn.Close(); <-done }()

	time.Sleep(warmup)
	warm := npcMixedSample(owner, cid, sid, floor, starts)
	w.mu.Lock()
	w.bytes, w.npcBytes, w.messages, w.npcMessages = 0, 0, 0, 0
	w.mu.Unlock()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	cpu, _ := npcProcessUsage()
	start := time.Now()
	for i := 1; i <= pings; i++ {
		now := time.Now()
		w.mu.Lock()
		w.pingSent[uint64(i)] = now
		w.mu.Unlock()
		sendCommand(t, conn, Command{Type: "diagnosticPing", DiagnosticNonce: uint64(i)})
		time.Sleep(time.Until(start.Add(time.Duration(i) * interval)))
	}
	elapsed := time.Since(start)
	endCPU, rss := npcProcessUsage()
	runtime.ReadMemStats(&b)
	end := npcMixedSample(owner, cid, sid, floor, starts)

	// Count a token even if it returned to its spawn after warmup.
	moved := 0
	for id, initial := range starts {
		if npcDistance(initial, warm.positions[id]) > 1 || npcDistance(initial, end.positions[id]) > 1 {
			moved++
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	slices.Sort(w.pingMS)
	pingMS := map[string]float64{}
	if n := len(w.pingMS); n > 0 {
		// Nearest ranks, matching the original 180-ping run.
		for name, p := range map[string]int{"p50": 50, "p95": 95, "p99": 99} {
			pingMS[name] = w.pingMS[(p*n-1)/100]
		}
	}
	report := map[string]any{
		"scenario": "npc-portraits-500", "npcCount": len(starts), "speed": speed, "warmupSeconds": warmup.Seconds(), "elapsedSeconds": elapsed.Seconds(),
		"movedNPCs": moved, "activeRoutes": end.Routes, "measuredPlanEntries": end.Work.PlanEntries - warm.Work.PlanEntries, "receivedDelta": sawDelta.Load(),
		"wsBytes": w.bytes, "wsNpcBytes": w.npcBytes, "wsMessages": w.messages, "wsNpcMessages": w.npcMessages,
		"offeredPings": pings, "pongs": w.pongs, "pingMs": pingMS, "serverErrors": w.errors, "lastError": w.lastError, "fatal": w.fatal, "readError": w.readError,
		"allocatedBytes": b.TotalAlloc - a.TotalAlloc, "heapAfterBytes": b.HeapAlloc, "gcCount": b.NumGC - a.NumGC,
	}
	if cpu >= 0 && endCPU >= cpu {
		report["processCPUSeconds"] = endCPU - cpu
	}
	if rss > 0 {
		report["processWorkingSetBytes"] = rss
	}
	writeLoadProfile(t, output, report)
	t.Logf("moved=%d routes=%d NPC bytes=%d messages=%d RTT ms=%v", moved, end.Routes, w.npcBytes, w.npcMessages, pingMS)
	if w.errors != 0 || w.fatal != "" || w.readError != "" || w.pongs != pings {
		t.Errorf("socket errors or missing replies: pongs=%d/%d error=%q fatal=%q read=%q", w.pongs, pings, w.lastError, w.fatal, w.readError)
	}
	if moved != len(starts) || end.Work.PlanEntries <= warm.Work.PlanEntries || w.npcMessages == 0 || !sawDelta.Load() {
		t.Errorf("incomplete NPC workload: moved=%d messages=%d delta=%t", moved, w.npcMessages, sawDelta.Load())
	}
}
