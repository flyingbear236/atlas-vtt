package server

import (
	"math"
	"testing"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/vision"
)

func slitFixture(t *testing.T) (*Session, *Scene, *Member, auraPath, auraPath) {
	t.Helper()
	ss, m, scene := spatialFixture(t)
	scene.Published = true
	m.GM, m.Role = false, "player"
	scene.ObstacleSettings.FieldOfView = true
	ss.CombatSceneID = scene.ID
	f := firstFloorID(scene)
	floor := scene.Floors[f]
	block := true
	g := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	for i, y := range []float64{-100, .001, .002, 2.001, 2.002, 100} {
		g.Nodes[string(rune('a'+i))] = geom.ScenePoint{X: 5, Y: y}
	}
	for _, pair := range []string{"ab", "cd", "ef"} {
		g.Segments[pair] = board.ObstacleSegment{A: pair[:1], B: pair[1:], Kind: "wall", Overrides: board.ObstacleProperties{BlocksVision: &block}}
	}
	floor.Obstacles = g
	scene.Floors[f] = floor
	a, b := scene.Tokens["a"], scene.Tokens["t"]
	b.X, b.Y, b.Size = 10, -10, 1
	scene.Tokens[b.ID] = b
	delete(scene.Tokens, "alias")
	scene.rebuildRuntime()
	end := b
	end.Y = 10
	return ss, scene, m, auraPath{a, a}, auraPath{b, end}
}

func TestSightRepeatedNarrowOpeningsAndFirstReaction(t *testing.T) {
	ss, scene, _, eye, path := slitFixture(t)
	pass := newSightPass(ss, scene, eye)
	visible := func(f float64) bool { return reactionSees(ss, scene, eye.From, path.at(f)) }
	for i := 0; i <= 128; i++ {
		if visible(float64(i) / 128) {
			t.Fatal("coarse fixture unexpectedly visible")
		}
	}
	spans := pass.intervals(path, nil)
	if len(spans) != 2 {
		t.Fatalf("expected two openings: %+v", spans)
	}
	first, ok := firstPathEntry(pass.cuts(path, nil), visible)
	if !ok || math.Abs(first-spans[0].Start) > 1e-10 {
		t.Fatalf("reaction %v vs observations %+v", first, spans)
	}
	for i, want := range []float64{.5001, .7001} {
		span := spans[i]
		if math.Abs(span.Start-want) > 1e-7 || math.Abs(span.End-want-.0001) > 1e-7 || !visible(span.Start) || !visible(span.End) {
			t.Fatalf("bad boundary %+v", span)
		}
	}
	if y := path.at(spans[1].End).Y; math.Abs(y-4.004) > 1e-6 {
		t.Fatalf("last visible y=%v", y)
	}
	region := SceneRegion{Left: 8, Right: 12, Top: 3, Bottom: 5}
	if got := pass.intervals(path, &region); len(got) != 1 || got[0] != spans[1] {
		t.Fatalf("wrong loaded part: %+v", got)
	}
	// Swap the paths. The old point is inspected through both slits even
	// with no character present there.
	if got := newSightPass(ss, scene, path).inspectedPoint(auraPoint(eye.From)); len(got) != 2 {
		t.Fatalf("empty location: %+v", got)
	}
}

func TestSightTurnAcrossNorthAndMovingNearDisk(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 1, ShapeMode: 1}
	a, b := scene.Tokens["a"], scene.Tokens["t"]
	eyes := auraPath{a, a}
	eyes.From.LookAngle = 350
	eyes.To.LookAngle = 10
	spans := newSightPass(ss, scene, eyes).intervals(auraPath{b, b}, nil)
	if len(spans) != 1 || math.Abs(spans[0].Start-.475) > 1e-7 || math.Abs(spans[0].End-.525) > 1e-7 {
		t.Fatalf("wrap %+v", spans)
	}
	ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 5, ShapeMode: 3, NearRadius: 2}
	eyes.From.X, eyes.To.X = -20, 20
	eyes.From.LookAngle, eyes.To.LookAngle = 60, 130
	b.X, b.Y = 0, -6
	spans = newSightPass(ss, scene, eyes).intervals(auraPath{b, b}, nil)
	if len(spans) != 1 || math.Abs(spans[0].Start-.3) > 1e-7 || math.Abs(spans[0].End-.7) > 1e-7 {
		t.Fatalf("near %+v", spans)
	}
	for _, mode := range []int{1, 3, 4, 5, 6, 7} {
		ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 25, ShapeMode: mode, NearRadius: 2, ShapeOffset: 1}
		pass := newSightPass(ss, scene, eyes)
		got := pass.intervals(auraPath{b, b}, nil)
		for i := 0; i <= 1000; i++ {
			f := float64(i) / 1000
			seen := false
			for _, span := range got {
				seen = seen || f >= span.Start && f <= span.End
			}
			if seen != pass.sees(eyes.at(f), b) {
				t.Fatalf("mode %d at %v: %+v", mode, f, got)
			}
		}
	}
}

func TestSightProjectionAudienceAndAcceptedPrefix(t *testing.T) {
	ss, scene, m, eyes, path := slitFixture(t)
	gm := &Member{ID: "gm", GM: true, Role: "gm"}
	makePeer := func(member *Member, preview bool) *peer {
		p := &peer{session: ss.ID, member: member, sceneID: scene.ID, activeTokenID: eyes.From.ID, playerPreview: preview, floorID: eyes.From.FloorID, region: &SceneRegion{Left: -20, Top: -20, Right: 20, Bottom: 20}}
		p.visionSent = visionForPeer(ss, scene, p, p.floorID)
		return p
	}
	player, editor, preview := makePeer(m, false), makePeer(gm, false), makePeer(gm, true)
	s := &Server{peers: map[*peer]bool{player: true, editor: true, preview: true}}
	stop := path.at(.4)
	first := s.newManeuverSight(ss, scene, path.From)
	first.record(ss, scene, auraPath{path.From, stop}, 0, .4)
	if first.projection(player) != nil || first.projection(preview) != nil {
		t.Fatal("future observation before continuation")
	}
	resume := s.newManeuverSight(ss, scene, stop)
	resume.record(ss, scene, auraPath{stop, path.To}, .4, 1)
	if resume.projection(editor) != nil {
		t.Fatal("unrestricted GM should use live tokens")
	}
	for _, p := range []*peer{player, preview} {
		r := resume.projection(p)
		if r == nil || len(r.Events) != 2 || len(r.Faces) != 1 || len(r.Faces[0].Token.OwnerIDs) != 0 {
			t.Fatalf("report: %+v", r)
		}
		if math.Abs(r.Events[0].Start-(.5001-.4)/.6) > 1e-7 || r.Events[1].Target != "t" || r.Events[1].Observer != "a" || math.Abs(r.Events[1].Last.Y-4.004) > 1e-6 {
			t.Fatalf("wrong chronology: %+v", r.Events)
		}
		if r.Faces[0].Token.Y != r.Events[0].First.Y || resume.projection(p) != nil {
			t.Fatal("leaked start or duplicate delivery")
		}
	}
}

func TestSightClosedDoorAndHiddenTargets(t *testing.T) {
	ss, _, scene := spatialFixture(t)
	scene.ObstacleSettings.FieldOfView = true
	a, b := scene.Tokens["a"], scene.Tokens["t"]
	for _, open := range []bool{false, true} {
		installVisionBarriers(scene, open)
		pass := newSightPass(ss, scene, auraPath{a, a})
		if got := pass.intervals(auraPath{b, b}, nil); (len(got) > 0) != open {
			t.Fatalf("open=%v spans=%+v", open, got)
		}
		for _, mutate := range []func(*Token){func(t *Token) { t.Hidden = true }, func(t *Token) { t.Opacity = 0 }, func(t *Token) { t.FloorID = "other" }} {
			hidden := b
			mutate(&hidden)
			if len(pass.intervals(auraPath{hidden, hidden}, nil)) != 0 {
				t.Fatal("unavailable token in report")
			}
		}
	}
}

func TestSightHiddenEndpointsDeliverOnlyHistory(t *testing.T) {
	ss, scene, member, eye, path := slitFixture(t)
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: eye.From.ID, floorID: eye.From.FloorID,
		region: &SceneRegion{Left: -20, Top: -20, Right: 20, Bottom: 20}, out: make(chan any, 16)}
	s := &Server{peers: map[*peer]bool{p: true}}
	p.visionSent = visionForPeer(ss, scene, p, p.floorID)
	p.visionTokens = map[string]Token{eye.From.ID: eye.From}
	sight := s.newManeuverSight(ss, scene, path.From)
	sight.record(ss, scene, path, 0, 1)
	scene.Tokens[path.To.ID] = path.To
	scene.rebuildRuntime()
	scene.Revision++
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	s.publishObserved(ss, reg, scene.ID, "move", path.From, true, path.To, sight, true)
	var count int
	for len(p.out) > 0 {
		msg, _ := (<-p.out).(map[string]any)
		if r, _ := msg["sight"].(*sightReport); r != nil {
			count++
			if len(r.Events) != 2 || msg["delivery"] != p.delivery || msg["token"] != nil {
				t.Fatalf("invalid delivery %+v", msg)
			}
		}
	}
	if count != 1 || p.visionTokens[path.To.ID].ID != "" || peerCanAccessVisionSheet(ss, p, "other") {
		t.Fatal("an observation was lost or granted live access")
	}
}

func TestSightPrivateContoursAndNeutralBoundaries(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	ss.CombatSceneID = scene.ID
	scene.ObstacleSettings.FieldOfView = true
	scene.ObstacleSettings.StrictVisionPrediction = true
	scene.Published = true
	m.GM, m.Role = false, "player"
	delete(scene.Tokens, "alias")
	scene.rebuildRuntime()
	a := scene.Tokens["a"]
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: a.ID, floorID: a.FloorID, region: &SceneRegion{Left: -20, Top: -20, Right: 100, Bottom: 20}}
	s := &Server{peers: map[*peer]bool{p: true}}
	p.visionSent = visionForPeer(ss, scene, p, p.floorID)
	sight := s.newManeuverSight(ss, scene, a)
	for i := 0; i < 8; i++ {
		b := a
		b.X++
		sight.record(ss, scene, auraPath{a, b}, float64(i)/100, float64(i+1)/100)
		a = b
	}
	r := sight.projection(p)
	if r == nil || r.Limited || len(r.Events) != 1 || len(r.Faces) != 1 || r.Events[0].Start != 0 || r.Events[0].End != 1 ||
		len(r.Masks) < 32 || len(r.Masks) > maxSightMasks || r.Masks[len(r.Masks)-1].At < .95 || r.legs != nil {
		t.Fatal("a short accepted prefix must use the whole contour budget and a single observation")
	}
}

func TestSightAnswerCommitsOnlyExecutedPathOnce(t *testing.T) {
	for _, block := range []bool{false, true} {
		ss, sc, member := maneuverFixture(t, block)
		sc.ObstacleSettings.FieldOfView = true
		ss.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 30, ShapeMode: 1}
		// Looking back, the observer can only see the source (x=50) after
		// crossing it. The manual check interrupts the route at x=40.
		token := sc.Tokens["a"]
		token.LookAngle = 180
		sc.Tokens[token.ID] = token
		movementTurn(t, ss, sc, "start")
		s := testServer(t, t.TempDir())
		s.sessions[ss.ID] = ss
		s.rollService = NewRollService(&deterministicDiceRNG{values: []int{8}, failAt: -1})
		p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: token.ID, floorID: token.FloorID,
			region: &SceneRegion{Left: -100, Top: -100, Right: 200, Bottom: 100}, out: make(chan any, 128)}
		s.peers[p] = true
		t.Cleanup(func() { delete(s.peers, p) })
		p.visionSent = visionForPeer(ss, sc, p, p.floorID)
		p.visionTokens = map[string]Token{token.ID: token}
		drain := func() []sightEvent {
			var events []sightEvent
			for len(p.out) > 0 {
				msg, _ := (<-p.out).(map[string]any)
				if r, _ := msg["sight"].(*sightReport); r != nil {
					events = append(events, r.Events...)
				}
			}
			return events
		}
		s.command(ss, p, movementCommand(sc, token, 1, 80, 0))
		if got := drain(); sc.Maneuver == nil || sc.Tokens["a"].X != 40 || len(got) != 0 {
			t.Fatalf("premature discovery: %+v, stop %+v", got, sc.Maneuver)
		}
		answer := Command{Type: "maneuverAnswer", Client: "movement", Seq: 2, SceneID: sc.ID, ManeuverAnswer: &maneuverAnswer{ID: sc.Maneuver.ID, Version: sc.Maneuver.Version, Step: "roll"}}
		s.command(ss, p, answer)
		s.command(ss, p, answer)
		got := drain()
		if block {
			if len(got) != 0 || sc.Tokens["a"].X != 40 {
				t.Fatalf("blocked route: %+v", got)
			}
		} else if len(got) != 1 || got[0].Target != "source" || math.Abs(got[0].Start-.25) > 1e-8 || got[0].End != 1 || sc.Tokens["a"].X != 80 {
			t.Fatalf("resumed discovery: %+v", got)
		}
	}
}
