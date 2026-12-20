package server

import (
	"encoding/json"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func TestEditorSharedEndpointAndDurableHeads(t *testing.T) {
	f := newActionFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	store := &recordingCampaignStore{campaignStore: s.campaignStore()}
	s.store = store
	floor := firstFloorID(sc)
	ss.Members["alice"].GM = true
	peerFor := func(id string) *peer {
		return &peer{session: ss.ID, sceneID: sc.ID, member: ss.Members[id], out: make(chan any, 256)}
	}
	a, b := peerFor("gm"), peerFor("alice")
	rev := func() uint64 { return sc.Floors[floor].GeometryRevision }
	draw := func(p *peer, seq, base uint64, start, end string, nodes map[string]geom.ScenePoint) {
		t.Helper()
		patch := &board.ObstaclePatch{}
		patch.Nodes = nodes
		patch.Segments = map[string]board.ObstacleSegment{start + end: {Kind: "wall", A: start, B: end}}
		s.command(ss, p, Command{Type: "patchObstacles", SceneID: sc.ID, FloorID: floor, Seq: seq, Client: "wall", ExpectedGeometryRevision: &base, Cooperative: true, ObstaclePatch: patch})
		if r := ss.Receipts[p.member.ID+":wall"]; r.Seq != seq || r.Error != "" {
			t.Fatalf("draw: %+v", r)
		}
	}
	traverse := func(p *peer, redo bool) Command {
		t.Helper()
		u, r, v := ss.editTops(sc.ID, p.member.ID)
		kind := "editorUndo"
		if redo {
			kind = "editorRedo"
			u = r
		}
		if u == nil || ss.editIssue(u) != "" {
			t.Fatalf("unexpected head: %+v", u)
		}
		return Command{Type: kind, Client: "traverse", Seq: ss.Receipts[p.member.ID+":traverse"].Seq + 1, SceneID: sc.ID, Editor: &editorRequest{ID: u.ID, Version: v}}
	}
	base := rev()
	draw(a, 1, base, "a", "b", map[string]geom.ScenePoint{"a": {X: 120, Y: 120}, "b": {X: 220, Y: 120}})
	draw(b, 1, base, "d", "e", map[string]geom.ScenePoint{"d": {X: 120, Y: 320}, "e": {X: 220, Y: 320}})
	draw(b, 2, rev(), "b", "c", map[string]geom.ScenePoint{"c": {X: 320, Y: 120}})
	undo := traverse(a, false)
	before := rev()
	store.fail = true
	s.command(ss, a, undo)
	if rev() != before || traverse(a, false).Editor.ID != undo.Editor.ID || ss.Receipts["gm:traverse"].Seq != 0 {
		t.Fatal("failed commit moved head, receipt or geometry")
	}
	store.fail = false
	s.command(ss, a, undo)
	s.command(ss, a, undo)
	g := sc.Floors[floor].Obstacles
	if rev() != before+1 || len(g.Segments) != 2 || g.Segments["bc"].A != "b" || g.Nodes["b"].X != 220 || len(g.Nodes) != 4 {
		t.Fatalf("lost shared endpoint or replayed retry: %+v", g)
	}
	file, err := s.database.Load()
	if err != nil {
		t.Fatal(err)
	}
	loaded := file.Sessions[ss.ID]
	_, redo, v := loaded.editTops(sc.ID, a.member.ID)
	if redo == nil || redo.ID != undo.Editor.ID || v == undo.Editor.Version || len(loaded.Scenes[sc.ID].Floors[floor].Obstacles.Nodes) != 4 {
		t.Fatal("world and history did not persist together")
	}
	stale := undo
	stale.Client = "other-tab"
	s.command(ss, a, stale)
	if ss.Receipts["gm:other-tab"].Error == "" || rev() != before+1 {
		t.Fatal("stale tab accepted")
	}
	s.command(ss, b, traverse(b, false))
	s.command(ss, b, traverse(b, true))
	s.command(ss, a, traverse(a, true))
	g = sc.Floors[floor].Obstacles
	if len(g.Segments) != 3 || len(g.Nodes) != 5 {
		t.Fatalf("shared endpoint redo failed: %+v", g)
	}
	// Both tabs start with the same wall. Moving its endpoint must not
	// conflict with a delayed repaint of the segment itself.
	shared := rev()
	edge := g.Segments["ab"]
	move := func(seq uint64, x float64) {
		t.Helper()
		expected := rev()
		patch := &board.ObstaclePatch{}
		patch.Nodes = map[string]geom.ScenePoint{"a": {X: x, Y: 120}}
		s.command(ss, a, Command{Type: "patchObstacles", Client: "drag", Seq: seq, SceneID: sc.ID, FloorID: floor, ExpectedGeometryRevision: &expected, Cooperative: true, ObstaclePatch: patch})
		if rev() != expected+1 {
			t.Fatal(ss.Receipts["gm:drag"].Error)
		}
	}
	move(1, 130)
	move(2, 140)
	color := "#112233"
	edge.Color = &color
	paint := &board.ObstaclePatch{}
	paint.Segments = map[string]board.ObstacleSegment{"ab": edge}
	s.command(ss, b, Command{Type: "patchObstacles", Client: "brush", Seq: 1, SceneID: sc.ID, FloorID: floor, ExpectedGeometryRevision: &shared, Cooperative: true, ObstaclePatch: paint})
	for i, want := range []float64{130, 120, 130, 140} {
		s.command(ss, a, traverse(a, i >= 2))
		got := sc.Floors[floor].Obstacles
		if got.Nodes["a"].X != want || got.Segments["ab"].Color == nil || *got.Segments["ab"].Color != color {
			t.Fatalf("step %d lost an independent change: %+v", i, got)
		}
	}
}

func TestEditorDeletedSceneRequiresOwnerAndCatalog(t *testing.T) {
	f := newActionFixture(t)
	s, ss := f.server, f.session
	s.mu.Lock()
	defer s.mu.Unlock()
	gm := &peer{session: ss.ID, member: ss.Members["gm"], out: make(chan any, 64)}
	other := &peer{session: ss.ID, member: ss.Members["alice"], out: make(chan any, 64)}
	s.command(ss, gm, Command{Type: "sceneCreate", SceneName: "Editor restore", Client: "catalog", Seq: 1})
	var sc *Scene
	for _, candidate := range ss.Scenes {
		if candidate.Name == "Editor restore" {
			sc = candidate
		}
	}
	if sc == nil {
		t.Fatal("missing scene")
	}
	floor := firstFloorID(sc)
	s.command(ss, gm, Command{Type: "sceneDelete", SceneID: sc.ID, Client: "catalog", Seq: 2})
	head, _, version := ss.editTops(sc.ID, gm.member.ID)
	if head == nil || head.Kind != "sceneDelete" || len(ss.catalogEdits(gm.member.ID)) != 1 || len(ss.catalogEdits(other.member.ID)) != 0 {
		t.Fatal("incorrect catalog history")
	}
	undo := Command{Type: "editorUndo", SceneID: sc.ID, Client: "restore", Seq: 1, Editor: &editorRequest{Catalog: true, ID: head.ID, Version: version}}
	s.command(ss, other, undo)
	if ss.Scenes[sc.ID] != nil || ss.Receipts["alice:restore"].Error == "" {
		t.Fatal("accepted foreign restore")
	}
	s.command(ss, gm, undo)
	restored := ss.Scenes[sc.ID]
	if restored == nil || restored.Floors[floor].ID != floor || restored.Revision <= sc.Revision || len(ss.catalogEdits(gm.member.ID)) != 0 {
		t.Fatal("scene identity, epoch or catalog not restored")
	}
	_, redo, version := ss.editTops(sc.ID, gm.member.ID)
	if redo == nil || redo.ID != head.ID {
		t.Fatal("missing redo")
	}
	gm.sceneID = sc.ID
	s.command(ss, gm, Command{Type: "editorRedo", SceneID: sc.ID, Client: "restore", Seq: 2, Editor: &editorRequest{ID: redo.ID, Version: version}})
	if ss.Scenes[sc.ID] != nil {
		t.Fatal(ss.Receipts["gm:restore"].Error)
	}
}

func TestEditorVersionConflictsAndBranching(t *testing.T) {
	ss := &Session{ID: "test"}
	commit := func(author, field, from, to string) *editorEntry {
		t.Helper()
		b := newChangeBuilder(ss, "scene", author, Command{Type: "patchObstacles"}, "", "", changeRevisions{})
		b.record(changeKey{SceneID: "scene", FloorID: "f", Entity: "obstacleSegment", ID: "wall", Component: field}, from, true, to, true)
		if err := ss.recordEdit(b, "f"); err != nil {
			t.Fatal(err)
		}
		ss.finishEdit(true)
		return ss.edits[b.set.ID]
	}
	first := commit("a", "color", "red", "blue")
	commit("b", "lineWidth", "1", "2")
	if ss.edits[first.ID].BlockedBy != "" {
		t.Fatal("independent field blocked")
	}
	commit("b", "color", "blue", "red")
	commit("b", "color", "red", "blue")
	if ss.edits[first.ID].BlockedBy != "b" {
		t.Fatal("ABA accepted")
	}
	x := *commit("a", "lineWidth", "2", "3")
	x.Redo = true
	if err := ss.stageEdit(&x, true, x.Changes); err != nil {
		t.Fatal(err)
	}
	ss.finishEdit(true)
	commit("b", "hidden", "false", "true")
	if _, r, _ := ss.editTops("scene", "a"); r == nil || r.ID != x.ID {
		t.Fatal("other author pruned redo")
	}
	commit("a", "hidden", "true", "false")
	if _, r, _ := ss.editTops("scene", "a"); r != nil {
		t.Fatal("new branch retained redo")
	}
}

func TestEditorDraftOwnershipAndIncompleteGesture(t *testing.T) {
	f := withEditorDraft(board.Floor{}, "a", "", &board.ObstacleDraft{First: "a"}, nil)
	f = withEditorDraft(f, "b", "", &board.ObstacleDraft{First: "b"}, nil)
	after := withEditorDraft(f, "a", "", nil, nil)
	if len(after.EditorDrafts) != 1 || after.EditorDrafts["b"].Obstacle.First != "b" || len(f.EditorDrafts) != 2 {
		t.Fatal("draft isolation or rollback")
	}
	raw, _ := json.Marshal(Command{Type: "patchObstacles", Seq: 1, Client: "tab"})
	now := time.Now()
	var a editorAssembly
	send := func(i int, at time.Time) (bool, error) {
		data := raw[:8]
		if i == 1 {
			data = raw[8:]
		}
		c := Command{Type: "editorChunk", EditorChunk: &editorChunk{ID: "id", Part: i, Count: 2, Data: data}}
		return a.accept(&c, at)
	}
	if ok, err := send(0, now); ok || err != nil {
		t.Fatal("partial command released")
	}
	if ok, err := send(1, now.Add(time.Minute)); ok || err == nil {
		t.Fatal("expired assembly accepted")
	}
	if ok, err := send(1, now); ok || err == nil {
		t.Fatal("missing prefix accepted")
	}
	send(0, now)
	if ok, err := send(1, now); !ok || err != nil {
		t.Fatal("complete retry rejected")
	}
}
