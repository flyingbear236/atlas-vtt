package server

import (
	"testing"
	"time"
)

func TestManualMotionBatchAndRelease(t *testing.T) {
	token := Token{ID: "a", FloorID: "f"}
	scene := &Scene{Tokens: map[string]Token{"a": token}}
	owner := &peer{member: &Member{ID: "owner"}}
	observer := &peer{member: &Member{ID: "observer"}}
	now := time.Unix(100, 0)
	c := Command{Type: "move", Token: token, Client: "client", Motion: &motionInput{Gesture: 1}}
	for i := 1; i <= 5; i++ {
		c.Motion.Index = uint64(i)
		c.Motion.Elapsed = int64(i * 60)
		if scene.staleMotion(owner, c) {
			t.Fatal("valid sample rejected")
		}
		old := token
		token.X += 60
		token.LookAngle += 10
		scene.Revision++
		scene.Tokens[token.ID] = token
		if !scene.recordMotion(owner, c, old, token, "move", false, true, false, now) {
			t.Fatal("missing motion")
		}
		if !scene.staleMotion(owner, c) {
			t.Fatal("duplicate accepted")
		}
		stamp, ok := scene.motionFor(observer, token, now)
		if !ok || stamp.Own || stamp.Stream != 1 || stamp.Time != int64(i-1)*60 || stamp.Accepted != now.UnixMilli() || stamp.Final {
			t.Fatalf("observer stamp: %+v", stamp)
		}
		snapshot := map[string]any{}
		scene.projectMotions(snapshot, owner, scene.Tokens, now)
		stamp.Own = true
		if got := snapshot["motions"].(map[string]motionStamp)["a"]; got != stamp {
			t.Fatalf("owner stamp: %+v", got)
		}
	}
	meta := token
	meta.Name = "updated"
	scene.recordMotion(owner, Command{Type: "properties"}, token, meta, "upsert", false, true, false, now)
	c.Type = "final"
	c.Seq = 1
	c.Motion.Index++
	owner = &peer{member: owner.member}
	if scene.staleMotion(owner, c) {
		t.Fatal("reconnected owner cannot finish last preview")
	}
	if !scene.recordMotion(owner, c, meta, meta, "upsert", false, false, false, now.Add(time.Second)) {
		t.Fatal("unchanged release lost")
	}
	end, ok := scene.motionFor(observer, meta, now.Add(time.Second))
	if !ok || !end.Final || end.Time != 240 || end.Index != 6 {
		t.Fatalf("wrong end %+v", end)
	}
	if echo, ok := scene.motionFor(owner, meta, now.Add(time.Second)); !ok || !echo.Own {
		t.Fatal("release lost local identity after reconnect")
	}
	c.Motion.Index++
	if !scene.staleMotion(owner, c) {
		t.Fatal("closed gesture resumed")
	}
	if _, ok := scene.motionFor(observer, meta, now.Add(8*time.Second)); ok {
		t.Fatal("expired motion projected")
	}
}

func TestManualMotionTakeoverAndClockReset(t *testing.T) {
	a, b := &peer{member: &Member{ID: "a"}}, &peer{member: &Member{ID: "b"}}
	token := Token{ID: "t", FloorID: "f"}
	scene := &Scene{Tokens: map[string]Token{"t": token}}
	now := time.Unix(1, 0)
	cmd := Command{Type: "move", Client: "a", Token: token, Motion: &motionInput{Gesture: 1, Index: 1, Elapsed: 60}}
	apply := func(p *peer, c Command) motionStamp {
		t.Helper()
		if scene.staleMotion(p, c) {
			t.Fatal("unexpected stale command")
		}
		old := token
		token.X++
		scene.Revision++
		scene.Tokens[token.ID] = token
		scene.recordMotion(p, c, old, token, "move", false, true, false, now)
		result, ok := scene.motionFor(nil, token, now)
		if !ok {
			t.Fatal("missing sample")
		}
		return result
	}
	first := apply(a, cmd)
	other := Command{Type: "move", Client: "b", Token: token, Motion: &motionInput{Gesture: 1, Index: 1, Base: scene.Revision, Elapsed: 60}}
	second := apply(b, other)
	if first.Stream == second.Stream || second.Time != 0 {
		t.Fatal("shared clock across controllers")
	}
	cmd.Motion.Index++
	if !scene.staleMotion(a, cmd) {
		t.Fatal("late sample undid takeover")
	}
	other.Motion.Index++
	other.Motion.Elapsed = 40
	reset := apply(b, other)
	if reset.Stream == second.Stream || reset.Time != 0 {
		t.Fatal("backward clock reused")
	}
	other.Motion.Index++
	other.Motion.Elapsed = 1 << 62
	if huge := apply(b, other); huge.Stream == reset.Stream || huge.Time != 0 {
		t.Fatal("unbounded time")
	}
	now = now.Add(2 * time.Second)
	other.Motion.Index++
	if resumed := apply(b, other); resumed.Time != 0 {
		t.Fatal("pause carried over")
	}
	hidden := map[string]any{}
	scene.projectMotions(hidden, a, map[string]Token{}, now)
	if hidden["motions"] != nil {
		t.Fatal("unprojected motion leaked")
	}
	scene.RealtimeMoveEpoch++
	if _, ok := scene.motionFor(b, token, now); ok {
		t.Fatal("stale epoch projected")
	}
	server := &Server{sessions: map[string]*Session{"s": {Scenes: map[string]*Scene{"f": scene}}}}
	server.expireMotions(now.Add(6 * time.Second))
	if len(scene.motions) != 0 {
		t.Fatal("motion not collected")
	}
}
