package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func startTestActors(t *testing.T, s *Server) *campaignHub {
	t.Helper()
	if err := s.startCampaigns(); err != nil {
		t.Fatal(err)
	}
	fogDone := make(chan error, 1)
	go func() { fogDone <- s.runFog() }()
	t.Cleanup(func() {
		if err := s.hub.shutdown(&http.Server{}, fogDone); err != nil {
			t.Error(err)
		}
	})
	return s.hub
}

func TestCampaignActionDeadlines(t *testing.T) {
	now := time.Now()
	sc := &Scene{ID: "scene", GameMS: 5000, gameAnchor: now}
	ss := &Session{Scenes: map[string]*Scene{sc.ID: sc}, PendingActions: map[string]*actionProgress{}}
	ss.sim = &simulationState{active: map[string]*Scene{sc.ID: sc}}
	clock := ss.gameNow(sc.ID, now)
	check := func(want time.Time) {
		t.Helper()
		if got := ss.nextActionDeadline(); !got.Equal(want) {
			t.Fatalf("wake %v, want %v", got, want)
		}
	}
	check(time.Time{})
	ss.PendingActions["choice"] = &actionProgress{SceneID: sc.ID, Deadline: clock.Add(time.Minute),
		Decision: &pendingActionChoice{Deadline: clock.Add(20 * time.Second)}}
	check(now.Add(20 * time.Second))
	child := &actionProgress{SceneID: sc.ID, Deadline: clock.Add(time.Minute), Check: &pendingCheck{Deadline: clock.Add(8 * time.Second)}}
	ss.PendingActions["roll"] = &actionProgress{SceneID: sc.ID, Deadline: clock.Add(time.Minute), Call: &actionCallState{Child: child}}
	check(now.Add(8 * time.Second))
	delete(ss.sim.active, sc.ID)
	sc.GameMS, sc.gameAnchor = sc.gameMS(now.Add(3*time.Second)), time.Time{}
	check(time.Time{})
	ss.sim.active[sc.ID], sc.gameAnchor = sc, now.Add(time.Hour)
	check(sc.gameAnchor.Add(5 * time.Second))
	delete(ss.PendingActions, "roll")
	check(sc.gameAnchor.Add(17 * time.Second))
	delete(ss.PendingActions, "choice")
	ss.battle = &combatHistory{Scene: sc.ID, Open: "move", Deadline: clock.Add(time.Minute)}
	sc.Maneuver = &combatManeuver{Wait: &maneuverWait{Reaction: &reactionFrame{Deadline: clock.Add(10 * time.Second)}}}
	check(sc.gameAnchor.Add(7 * time.Second))
	ss.battle.Open = ""
	check(time.Time{})
}

func TestCampaignActorsIsolationAndBackpressure(t *testing.T) {
	s := testServer(t, t.TempDir())
	first := createSessionForStorageTest(t, s, "first").ID
	second := createSessionForStorageTest(t, s, "second").ID
	h := startTestActors(t, s)
	if len(h.actors()) != 0 || s.database.lookup(first) != nil {
		t.Fatal("empty campaigns must stay cold")
	}
	const n = 12
	arrivals := make(chan *campaignActor, n)
	for range n {
		go func() {
			a, err := h.acquire(first)
			if err != nil {
				t.Error(err)
			}
			arrivals <- a
		}()
	}
	var a *campaignActor
	for range n {
		owner := <-arrivals
		if owner == nil {
			continue
		}
		defer owner.release()
		if a != nil && a != owner {
			t.Error("duplicate actor")
		}
		a = owner
	}
	if a == nil {
		t.Fatal("no actor")
	}
	b, err := h.acquire(second)
	if err != nil {
		t.Fatal(err)
	}
	defer b.release()
	// Occupy the writer connection. A is now waiting for a real SQLite commit.
	tx, err := s.database.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	written := make(chan error, 1)
	go func() {
		var saveErr error
		err := a.call(actorQueueBytes, func() {
			ss := a.local.sessions[first]
			ss.Name = "renamed"
			a.local.dirty = true
			saveErr = a.local.saveCampaignLocked(ss)
		})
		written <- errors.Join(err, saveErr)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for s.database.writer.bytes.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("writer did not receive batch")
		}
		time.Sleep(time.Millisecond)
	}
	if !errors.Is(a.call(1, func() {}), errCampaignBusy) {
		t.Fatal("byte limit ignored")
	}
	progress := make(chan error, 1)
	go func() { progress <- b.call(1, func() { b.local.expireMotions(time.Now()) }) }()
	select {
	case err := <-progress:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("unrelated RAM operation stalled")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if a.queued.Load() != 0 || s.database.writer.bytes.Load() != 0 {
		t.Fatal("queue bytes leaked")
	}
}

func TestCampaignSnapshotAndRetirement(t *testing.T) {
	root := t.TempDir()
	setup := testServer(t, root)
	ss := createSessionForStorageTest(t, setup, "before")
	var key string
	for k := range ss.Keys {
		key = k
	}
	scene := firstScene(ss)
	grid := fogGrid{ID: id(), Step: 16}
	scene.Fog = &grid
	scene.ObstacleSettings.FieldOfView = true
	scene.ObstacleSettings.FogOfWar = true
	setup.dirty = true
	if err := setup.save(); err != nil {
		t.Fatal(err)
	}
	if err := setup.stop(); err != nil {
		t.Fatal(err)
	}
	s, err := openServer(root, true)
	if err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, s)
	if h.fogManifest()[grid.ID].campaign != ss.ID || len(h.actors()) != 0 {
		t.Fatal("sleeping grid missing or owner running")
	}
	route := "/api/library?session=" + ss.ID
	bad := httptest.NewRecorder()
	s.routes().ServeHTTP(bad, httptest.NewRequest("GET", route, nil))
	if bad.Code != 403 || len(h.actors()) != 0 {
		t.Fatal("unauthorized wakeup")
	}
	a, err := h.acquire(ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	err = h.readSnapshot(context.Background(), ss.ID, func(ctx context.Context, snap CampaignSnapshot) error {
		if _, ok := snap.Fog[grid.ID]; !ok || snap.Version != 1 {
			return errors.New("incomplete snapshot")
		}
		var writeErr error
		a.local.owned(func() {
			current := a.local.sessions[ss.ID]
			current.Name = "after"
			a.local.dirty = true
			writeErr = a.local.saveCampaignLocked(current)
		})
		if writeErr != nil {
			return writeErr
		}
		var header Session
		err := snap.walk(ctx, func(k rowKey, body []byte) error {
			if bytes.Contains(body, []byte(key)) || bytes.Contains(body, []byte(ss.Invite)) {
				return errors.New("credentials in snapshot")
			}
			if k.kind == campaignRow {
				return json.Unmarshal(body, &header)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if header.Name != "before" {
			return errors.New("snapshot crossed commit boundary")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/auth/delete-campaign?session="+ss.ID, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	s.routes().ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("delete: %d %s", out.Code, out.Body.String())
	}
	if next, err := h.acquire(ss.ID); err != errUnknownCampaign {
		if next != nil {
			next.release()
		}
		t.Fatal("deleted actor resurrected")
	}
	ran := false
	a.local.campaignHTTP(httptest.NewRecorder(), req, func(http.ResponseWriter) { ran = true })
	if ran || h.fogManifest()[grid.ID].campaign != "" {
		t.Fatal("stale generation survived deletion")
	}
}

func TestCampaignFailedIdleFlushKeepsOwner(t *testing.T) {
	s := testServer(t, t.TempDir())
	cid := createSessionForStorageTest(t, s, "idle").ID
	h := startTestActors(t, s)
	a, err := h.acquire(cid)
	if err != nil {
		t.Fatal(err)
	}
	a.release()
	if err := setWriteFailure(s.root, true); err != nil {
		t.Fatal(err)
	}
	var slept bool
	a.local.owned(func() {
		ss := a.local.sessions[cid]
		ss.areaModifiersDirty = false
		ss.Name = "pending"
		a.local.dirty = true
		slept = a.trySleep(time.Now().Add(2 * actorIdle))
	})
	if slept {
		t.Fatal("lost dirty actor on failed flush")
	}
	if err := setWriteFailure(s.root, false); err != nil {
		t.Fatal(err)
	}
	a.local.owned(func() { slept = a.trySleep(time.Now().Add(2 * actorIdle)) })
	if !slept {
		t.Fatal("did not evict after recovery")
	}
	a.stopOnce.Do(func() { close(a.halt) })
	<-a.done
	fresh, err := h.acquire(cid)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.release()
	var name string
	fresh.local.owned(func() { name = fresh.local.sessions[cid].Name })
	if fresh == a || name != "pending" {
		t.Fatal("failed to restore flushed state")
	}
}

func TestCampaignQueueLimitsAndDetachedDelivery(t *testing.T) {
	a := &campaignActor{inbox: make(chan actorCall, actorMailbox)}
	for range cap(a.inbox) {
		a.inbox <- actorCall{}
	}
	if a.call(42, func() {}) != errCampaignBusy || a.queued.Load() != 0 {
		t.Fatal("mailbox overflow retained capacity")
	}
	p := &peer{conn: &websocket.Conn{}, queuedBytes: new(atomic.Int64), out: make(chan any, 1)}
	positions := map[string]int{"x": 1}
	if !p.enqueue(map[string]any{"position": positions}) {
		t.Fatal("failed to queue projection")
	}
	positions["x"] = 2
	size := p.queuedBytes.Load()
	if p.enqueue(positions) || p.queuedBytes.Load() != size {
		t.Fatal("slow subscriber was not bounded")
	}
	payload := (<-p.out).([]byte)
	if string(payload) != `{"position":{"x":1}}` || int64(len(payload)) != size {
		t.Fatal("queued data changed")
	}
	p.queuedBytes.Store(16 << 20)
	if p.enqueue(positions) || len(p.out) != 0 || p.queuedBytes.Load() != 16<<20 {
		t.Fatal("outbound byte limit ignored")
	}
}
