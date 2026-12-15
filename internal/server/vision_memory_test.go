package server

import (
	"math"
	"testing"

	"planar/internal/vision"
)

func TestMemoryRepeatedRealtimeObservationsAndReconnect(t *testing.T) {
	ss, scene, member, eye, path := slitFixture(t)
	ss.CombatSceneID = ""
	makePeer := func(observer Token, preview bool) *peer {
		p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: observer.ID, floorID: observer.FloorID, playerPreview: preview, region: &SceneRegion{Left: -20, Top: -20, Right: 20, Bottom: 20}}
		p.visionSent = visionForPeer(ss, scene, p, p.floorID)
		return p
	}
	p := makePeer(eye.From, false)
	s := &Server{peers: map[*peer]bool{p: true}}
	memory := s.newManeuverSight(ss, scene, path.From)
	memory.record(ss, scene, path, 0, 1)
	if len(scene.visionMemory) != 0 {
		t.Fatal("draft observations leaked before commit")
	}
	scene.Tokens[path.To.ID] = path.To
	scene.Revision++
	memory.commitMemory(scene)
	key := memoryKey(p, eye.From)
	stored := scene.visionMemory[key].entries["t"]
	if stored.visible || math.Abs(stored.Y-4.004) > 1e-6 {
		t.Fatalf("last observation %+v", stored)
	}
	projected := scene.projectMemory(ss, p, p.visionSent, nil, false, memory)
	if projected == nil || len(projected.Changes) != 3 || projected.Changes[0].Mark == nil || projected.Changes[1].Mark != nil ||
		projected.Changes[2].Mark == nil || math.Abs(projected.Changes[2].Mark.Y-4.004) > 1e-6 {
		t.Fatalf("expected mark, rediscovery, and new mark: %+v", projected)
	}
	// Knowledge survives reconnection and changing game modes, within the
	// exact audience and observer. Region movement cannot inspect a point.
	ss.CombatSceneID = scene.ID
	other := eye.From
	other.ID = "other-eye"
	scene.Tokens[other.ID] = other
	scene.rebuildRuntime()
	for _, tc := range []struct {
		p     *peer
		marks int
	}{
		{makePeer(eye.From, false), 1}, {makePeer(other, false), 0}, {makePeer(eye.From, true), 0},
	} {
		got := scene.projectMemory(ss, tc.p, tc.p.visionSent, nil, true, nil)
		if len(got.Changes) != tc.marks {
			t.Fatalf("wrong audience or observer: %+v", got)
		}
	}
	p.region = &SceneRegion{Left: 100, Top: 100, Right: 200, Bottom: 200}
	scene.reconcileMemory(ss, p, p.visionSent, nil, "", true)
	if scene.visionMemory[key].entries["t"] != stored {
		t.Fatal("camera changed memory")
	}
}

func TestMemoryHiddenRemovalAndIntermediateInspection(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	scene.Published = true
	m.GM, m.Role = false, "player"
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 8, ShapeMode: 1}
	observer, target := scene.Tokens["a"], scene.Tokens["t"]
	observer.LookAngle = 350
	scene.Tokens[observer.ID] = observer
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: observer.ID, floorID: observer.FloorID, region: &SceneRegion{Left: -20, Top: -20, Right: 100, Bottom: 30}}
	p.visionSent = visionForPeer(ss, scene, p, p.floorID)
	key := memoryKey(p, observer)
	e := seenMemory(target, scene.Revision, 1, false)
	e.pointSeen = false
	scene.remember(key, &observerMemory{entries: map[string]memoryEntry{target.ID: e}})
	delete(scene.Tokens, target.ID)
	scene.Revision++
	scene.rebuildRuntime()
	scene.reconcileMemory(ss, p, p.visionSent, nil, target.ID, false)
	if scene.visionMemory[key].entries[target.ID] != e {
		t.Fatal("hidden deletion disclosed")
	}
	// Both endpoint cones miss the old position. The accepted turn through
	// zero actually inspects it, without a live target to provide a candidate.
	next := observer
	next.LookAngle = 10
	s := &Server{peers: map[*peer]bool{p: true}}
	observation := s.newManeuverSight(ss, scene, observer)
	observation.record(ss, scene, auraPath{observer, next}, 0, 1)
	observation.commitMemory(scene)
	if _, ok := scene.visionMemory[key].entries[target.ID]; ok {
		t.Fatal("intermediate inspection left a stale circle")
	}

	scene.visionMemory = nil
	ss.VisionVisual.MemoryDisabled = true
	disabled := s.newManeuverSight(ss, scene, observer)
	disabled.record(ss, scene, auraPath{observer, next}, 0, 1)
	disabled.commitMemory(scene)
	if len(scene.visionMemory) != 0 {
		t.Fatal("disabled memory consumed observations")
	}
}

func TestMemoryDoorReinspectionDoesNotDependOnCamera(t *testing.T) {
	ss, member, scene := spatialFixture(t)
	scene.ObstacleSettings.FieldOfView = true
	member.GM, member.Role = false, "player"
	observer, target := scene.Tokens["a"], scene.Tokens["t"]
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: observer.ID, floorID: observer.FloorID,
		region: &SceneRegion{Left: -15, Top: -15, Right: 15, Bottom: 15}}
	key := memoryKey(p, observer)
	mark := seenMemory(target, scene.Revision, 1, false)
	entries := map[string]memoryEntry{target.ID: mark}
	scene.remember(key, &observerMemory{entries: entries})
	delete(scene.Tokens, target.ID)
	for _, open := range []bool{false, true} {
		installVisionBarriers(scene, open)
		scene.Revision++
		view := visionForPeer(ss, scene, p, p.floorID)
		scene.reconcileMemory(ss, p, view, nil, "", false)
		_, exists := entries[target.ID]
		if exists == open {
			t.Fatalf("open=%v, stale marker=%v", open, exists)
		}
	}
}
