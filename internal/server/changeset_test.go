package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"testing"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

type recordingCampaignStore struct {
	campaignStore
	fail    bool
	calls   int
	changes *ChangeSet
	poses   []savedTokenPose
}

func (store *recordingCampaignStore) Commit(write campaignWrite) error {
	store.calls++
	store.changes, store.poses = write.ChangeSet, write.pendingTokenPoses()
	if store.fail {
		return errors.New("injected campaign store failure")
	}
	return store.campaignStore.Commit(write)
}

func recordedChanges(t *testing.T, set *ChangeSet, kind string) map[changeKey]stateChange {
	t.Helper()
	if set == nil || set.Kind != kind || set.Version != changeSetVersion || set.RootActionID == "" {
		t.Fatalf("missing ChangeSet for %s: %+v", kind, set)
	}
	byKey := make(map[changeKey]stateChange, len(set.Changes))
	for _, change := range set.Changes {
		if _, exists := byKey[change.Key]; exists || bytes.Equal(change.Before, change.After) {
			t.Fatalf("redundant change: %+v", change)
		}
		byKey[change.Key] = change
	}
	return byKey
}

func assertChangeValue(t *testing.T, got json.RawMessage, want any) {
	t.Helper()
	var raw []byte
	if want != nil {
		var err error
		raw, err = json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("change value = %s, want %s", got, raw)
	}
}

// Stage 2 coverage inventory exercised through real command dispatch:
// character currents, token poses, journals/receipts, obstacle nodes/segments
// and floor geometry revision. The compound
// action touches two characters and revisits a resource across checkpoints.
func TestCampaignStoreChangeSetCommands(t *testing.T) {
	f := newActionFixture(t)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	store := &recordingCampaignStore{campaignStore: s.campaignStore()}
	s.store = store
	p := &peer{session: ss.ID, sceneID: scene.ID, member: ss.Members["gm"], out: make(chan any, 256)}
	player := &peer{session: ss.ID, sceneID: scene.ID, member: ss.Members["alice"], out: make(chan any, 256)}

	current := defs.IntegerStatValue(0)
	hp := Command{Type: "characterResourceCurrentSet", Client: "hp", Seq: 1, CharacterID: "goblin", StatID: "hp", StatValue: &current}
	s.command(ss, p, hp)
	res := recordedChanges(t, store.changes, hp.Type)
	hpKey := changeKey{Entity: "character", ID: "goblin", Component: "resourceCurrent", Subkey: "hp"}
	assertChangeValue(t, res[hpKey].Before, defs.IntegerStatValue(27))
	assertChangeValue(t, res[hpKey].After, current)
	hp.Type, hp.Seq, hp.StatValue = "characterResourceCurrentReset", 2, nil
	s.command(ss, p, hp)
	res = recordedChanges(t, store.changes, hp.Type)
	assertChangeValue(t, res[hpKey].Before, current)
	assertChangeValue(t, res[hpKey].After, nil)

	calls := store.calls
	for i := 1; i <= 100; i++ {
		s.command(ss, p, Command{Type: "move", Token: Token{ID: "token-a", X: float64(i), Y: 60}})
	}
	final := Command{Type: "final", Client: "positions", Seq: 1, Token: Token{ID: "token-a", X: 101, Y: 60}}
	s.command(ss, p, final)
	if store.calls != calls || len(s.dirtyPoses) != 1 {
		t.Fatal("position stream wrote eagerly or accumulated intermediate poses")
	}
	store.fail = true
	if err := s.saveLocked(); err == nil || len(s.dirtyPoses) != 1 {
		t.Fatal("failed position flush lost dirty pose")
	}
	store.fail = false
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	if store.changes != nil || len(store.poses) != 1 || store.poses[0].Pose.X != 101 || len(s.dirtyPoses) != 0 {
		t.Fatalf("wrong coalesced pose batch: %+v", store.poses)
	}

	floorID := firstFloorID(scene)
	revision := scene.Floors[floorID].GeometryRevision
	wall := Command{Type: "patchObstacles", Client: "walls", Seq: 1, FloorID: floorID, ExpectedGeometryRevision: &revision,
		ObstaclePatch: &board.ObstaclePatch{ObstacleGeometry: board.ObstacleGeometry{
			Nodes:    map[string]geom.ScenePoint{"a": {X: 120, Y: 120}, "b": {X: 220, Y: 120}},
			Segments: map[string]board.ObstacleSegment{"wall": {Kind: "wall", A: "a", B: "b"}},
		}},
	}
	s.command(ss, p, wall)
	geometry := recordedChanges(t, store.changes, wall.Type)
	var part []byte
	if err := s.database.db.QueryRow("SELECT body FROM change_parts WHERE campaign=? AND root=?", ss.ID, store.changes.RootActionID).Scan(&part); err != nil {
		t.Fatal(err)
	}
	var stored ChangeSet
	if err := json.Unmarshal(part, &stored); err != nil || compareStored(&stored, store.changes) != nil {
		t.Fatal("wall ChangeSet did not reach durable history")
	}
	wallKey := changeKey{SceneID: scene.ID, FloorID: floorID, Entity: "obstacleSegment", ID: "wall"}
	nodeKey := changeKey{SceneID: scene.ID, FloorID: floorID, Entity: "obstacleNode", ID: "b"}
	assertChangeValue(t, geometry[wallKey].Before, nil)
	assertChangeValue(t, geometry[wallKey].After, wall.ObstaclePatch.Segments["wall"])
	assertChangeValue(t, geometry[nodeKey].After, wall.ObstaclePatch.Nodes["b"])
	floorKey := changeKey{SceneID: scene.ID, FloorID: floorID, Entity: "floor", ID: floorID, Component: "geometryRevision"}
	assertChangeValue(t, geometry[floorKey].Before, revision)
	assertChangeValue(t, geometry[floorKey].After, revision+1)
	calls = store.calls
	s.command(ss, p, wall)
	if store.calls != calls {
		t.Fatal("wall retry reached the store")
	}
	revision++
	wall.Seq, wall.ObstaclePatch = 2, &board.ObstaclePatch{Remove: []string{"wall"}}
	store.fail = true
	s.command(ss, p, wall)
	if floor := scene.Floors[floorID]; floor.Obstacles == nil || floor.GeometryRevision != revision ||
		ss.Receipts["gm:walls"].Seq != 1 {
		t.Fatal("failed wall removal leaked geometry revision or receipt")
	}
	store.fail = false
	s.command(ss, p, wall)
	geometry = recordedChanges(t, store.changes, wall.Type)
	assertChangeValue(t, geometry[nodeKey].Before, geom.ScenePoint{X: 220, Y: 120})
	assertChangeValue(t, geometry[nodeKey].After, nil)

	installCompoundRules(t, ss)
	ss.CharacterInstances["goblin"] = WithResourceCurrent(ss.CharacterInstances["goblin"], "hp", defs.IntegerStatValue(27))
	ss.CharacterInstances["hero"] = WithResourceCurrent(ss.CharacterInstances["hero"], "loads", defs.IntegerStatValue(3))
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	goblinBefore := maps.Clone(ss.CharacterInstances["goblin"].ResourceCurrent)
	heroBefore := maps.Clone(ss.CharacterInstances["hero"].ResourceCurrent)
	loadSnapshot := func() []byte {
		t.Helper()
		data, err := readTestSnapshot(f.root)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := loadSnapshot()
	action := Command{Type: "actionExecute", SceneID: scene.ID, Client: "compound", Seq: 1, ActionGeneration: ss.ActionGeneration,
		Action: &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "salvo", Target: &ActionInstanceRef{CharacterID: "goblin"}}}
	store.fail, f.rng.values = true, []int{4, 5}
	s.command(ss, player, action)
	if len(ss.ActionHistory) != 0 || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 ||
		ss.CharacterInstances["hero"].ResourceCurrent["loads"].Integer() != 3 || ss.Receipts["alice:compound"].Seq != 0 ||
		!bytes.Equal(loadSnapshot(), before) {
		t.Fatal("failed compound commit leaked world state or receipt")
	}
	store.fail, f.rng.next = false, 0
	s.command(ss, player, action)
	changes := recordedChanges(t, store.changes, action.Type)
	assertChangeValue(t, changes[hpKey].Before, defs.IntegerStatValue(27))
	assertChangeValue(t, changes[hpKey].After, defs.IntegerStatValue(16))
	loads := changeKey{Entity: "character", ID: "hero", Component: "resourceCurrent", Subkey: "loads"}
	assertChangeValue(t, changes[loads].Before, defs.IntegerStatValue(3))
	assertChangeValue(t, changes[loads].After, defs.IntegerStatValue(1))
	assertResourceRoundTrip(t, changes, "goblin", goblinBefore, ss.CharacterInstances["goblin"].ResourceCurrent)
	assertResourceRoundTrip(t, changes, "hero", heroBefore, ss.CharacterInstances["hero"].ResourceCurrent)
	if len(store.changes.JournalIDs) != len(ss.ActionHistory) || len(ss.ActionHistory) < 3 || f.rng.next != 2 {
		t.Fatal("compound action did not group its committed checkpoints")
	}
	savedReceipt := ss.Receipts["alice:compound"]
	loaded := testServer(t, f.root)
	loaded.rollService = s.rollService
	restored := loaded.sessions[ss.ID]
	retry := &peer{session: ss.ID, sceneID: scene.ID, member: restored.Members["alice"], out: make(chan any, 16)}
	writes := loaded.writes
	loaded.command(restored, retry, action)
	if got := restored.Receipts["alice:compound"]; got.Seq != 1 || got.Digest != savedReceipt.Digest ||
		got.Action == nil || savedReceipt.Action.ExecutionID != got.Action.ExecutionID ||
		restored.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 16 ||
		f.rng.next != 2 || loaded.writes != writes {
		t.Fatal("retry after reload did not reuse the committed action receipt")
	}
}

func assertResourceRoundTrip(t *testing.T, changes map[changeKey]stateChange, character string, before, after map[string]defs.StatValue) {
	t.Helper()
	state := maps.Clone(before)
	apply := func(reverse bool) {
		for key, change := range changes {
			if key.Entity != "character" || key.ID != character || key.Component != "resourceCurrent" {
				continue
			}
			from, to := change.Before, change.After
			if reverse {
				from, to = to, from
			}
			value, found := state[key.Subkey]
			if found {
				assertChangeValue(t, from, value)
			} else {
				assertChangeValue(t, from, nil)
			}
			if to == nil {
				delete(state, key.Subkey)
			} else {
				var value defs.StatValue
				if err := json.Unmarshal(to, &value); err != nil {
					t.Fatal(err)
				}
				state[key.Subkey] = value
			}
		}
	}
	apply(false)
	if !maps.Equal(state, after) {
		t.Fatalf("unrecorded resource changes for %s", character)
	}
	apply(true)
	if !maps.Equal(state, before) {
		t.Fatalf("resource changes for %s did not reverse", character)
	}
}

func TestChangeSetKeepsRootAcrossManualRolls(t *testing.T) {
	f := newActionFixture(t)
	s, ss := f.server, f.session
	s.mu.Lock()
	defer s.mu.Unlock()
	installCompoundRules(t, ss)
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{7, 6}
	store := &recordingCampaignStore{campaignStore: s.campaignStore()}
	s.store = store
	p := &peer{session: ss.ID, sceneID: f.sceneA.ID, member: ss.Members["alice"], out: make(chan any, 16)}
	cmd := Command{Type: "actionExecute", SceneID: p.sceneID, Client: "manual", Seq: 1, ActionGeneration: ss.ActionGeneration,
		Action: &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "combined", Target: &ActionInstanceRef{CharacterID: "goblin"}}}
	s.command(ss, p, cmd)
	changes := recordedChanges(t, store.changes, cmd.Type)
	root, firstID := store.changes.RootActionID, store.changes.ID
	key := changeKey{Entity: "actionProgress", ID: root}
	if ss.PendingActions[root] == nil || store.changes.Progress != "waiting" {
		t.Fatal("waiting action did not retain its root")
	}
	assertChangeValue(t, changes[key].Before, nil)
	assertChangeValue(t, changes[key].After, ss.PendingActions[root])
	for i := 0; i < 2; i++ {
		previous := ss.PendingActions[root]
		if previous == nil {
			t.Fatal("expected another manual roll")
		}
		cmd.Seq++
		cmd.Action, cmd.ActionStep = nil, &actionStepRequest{
			ExecutionID: root, Version: previous.Version, StepID: activeActionProgress(previous).StepID,
		}
		s.command(ss, p, cmd)
		changes = recordedChanges(t, store.changes, cmd.Type)
		if store.changes.RootActionID != root || store.changes.ID == firstID {
			t.Fatal("the step must have its own ID under the original root")
		}
		assertChangeValue(t, changes[key].Before, previous)
		if current := ss.PendingActions[root]; current != nil {
			assertChangeValue(t, changes[key].After, current)
		} else {
			assertChangeValue(t, changes[key].After, nil)
		}
	}
	if ss.PendingActions[root] != nil || store.changes.Progress != "completed" || f.rng.next != 2 {
		t.Fatal("manual action did not complete as a single logical operation")
	}
}
