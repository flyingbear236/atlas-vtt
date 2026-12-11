package main

import (
	"math"
	"testing"
)

// Same representative points as the client prediction test. These distinguish
// the lab's rounded, straight, circular and shifted boundaries at 75 degrees.
func TestVisionShapeLabGeometry(t *testing.T) {
	points := []struct {
		p       ScenePoint
		visible [6]bool
	}{
		{ScenePoint{15, 0}, [6]bool{true, true, true, true, true, true}},
		{ScenePoint{-3, 0}, [6]bool{false, true, true, false, true, false}},
		{ScenePoint{8, 7}, [6]bool{false, false, true, false, true, false}},
		{ScenePoint{6, 5.5}, [6]bool{false, false, true, false, true, true}},
		{ScenePoint{2, 4}, [6]bool{false, true, true, true, true, true}},
		{ScenePoint{21, 0}, [6]bool{}},
	}
	for i, mode := range []int{1, 3, 4, 5, 6, 7} {
		offset := 5.0
		if mode == 4 {
			offset = 0
		}
		shape := newVisionShape(visionShapeConfig{mode, 8, offset}, 75*math.Pi/180)
		span := shape.span()
		poly := Polygon{Outer: shapedRadialContour(ScenePoint{}, 20, -span/2, span, maxRadialSamples, &shape)}
		for _, c := range points {
			d := math.Hypot(c.p.X, c.p.Y)
			actual := d <= shape.limit(math.Abs(math.Atan2(c.p.Y, c.p.X)), 20)
			if actual != c.visible[i] || pointInPolygon(poly, c.p) != c.visible[i] {
				t.Fatalf("mode %d point %v: analytic %v contour %v want %v", mode, c.p, actual, pointInPolygon(poly, c.p), c.visible[i])
			}
		}
		for _, angle := range []float64{1, 75, 180, 240, 359, 360} {
			s := newVisionShape(visionShapeConfig{mode, 8, 5}, angle*math.Pi/180)
			for _, r := range []float64{1, 20} {
				span := s.span()
				poly := shapedRadialContour(ScenePoint{}, r, -span/2, span, 12, &s)
				if len(poly) > 12 {
					t.Fatalf("mode %d exceeded ray budget: %d", mode, len(poly))
				}
				for _, p := range poly {
					if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.Hypot(p.X, p.Y) > r+1e-8 {
						t.Fatalf("mode %d invalid contour point %v", mode, p)
					}
				}
			}
		}
	}
}

func TestVisionShapeInvalidatesProjectionAndActionVisibility(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	floor := firstFloorID(scene)
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &VisionVisualSettings{AngleOverride: 75, ShapeMode: 1, NearRadius: 1.6, ShapeOffset: 1}
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, floorID: floor, activeTokenID: "a"}
	point := ScenePoint{8, 7}
	first := visionForPeer(ss, scene, p, floor)
	if first.seesPoint(floor, point) || actorSeesActionPoint(ss, scene, scene.Tokens["a"], point) {
		t.Fatal("ordinary cone revealed shoulder")
	}
	ss.VisionVisual.ShapeMode = 4
	second := visionForPeer(ss, scene, p, floor)
	if first == second || !second.seesPoint(floor, point) || !actorSeesActionPoint(ss, scene, scene.Tokens["a"], point) {
		t.Fatal("shape did not update projection and action visibility")
	}
	eye := second.presentation().PredictionEyes[0]
	if eye.ShapeMode != 4 || eye.NearRadius != 8 || eye.ShapeOffset != 5 {
		t.Fatalf("wrong prediction metadata: %+v", eye)
	}
	if visionForPeer(ss, scene, p, floor) != second {
		t.Fatal("unchanged shape did not reuse cached view")
	}
	actor := scene.Tokens["a"]
	actor.Size = 4
	scene.Tokens["a"] = actor
	scene.rebuildRuntime()
	third := visionForPeer(ss, scene, p, floor)
	if third == second || third.seesPoint(floor, point) || actorSeesActionPoint(ss, scene, actor, point) {
		t.Fatal("token resize did not update shoulder")
	}
	actor.Size = 50
	scene.Tokens["a"] = actor
	scene.rebuildRuntime()
	installVisionBarriers(scene, false)
	// The door covers y=-30..10; this ray crosses it below y=10.
	blocked := ScenePoint{25, 5}
	for _, mode := range []int{1, 3, 4, 5, 6, 7} {
		ss.VisionVisual.ShapeMode = mode
		v := visionForPeer(ss, scene, p, floor)
		if v.seesPoint(floor, blocked) || actorSeesActionPoint(ss, scene, actor, blocked) {
			t.Fatalf("mode %d revealed through a wall", mode)
		}
	}
}

func TestForwardCircleAndDirectedWalls(t *testing.T) {
	s := newVisionShape(visionShapeConfig{4, 8, 5}, 75*math.Pi/180)
	if s.limit(math.Pi, 20) != 3 {
		t.Fatal("rear radius")
	}
	a, b := obstacleEdge{3, -20, 3, 20}, obstacleEdge{9, -20, 9, 20}
	ix := obstacleIndex{edges: []obstacleEdge{a, b}, directed: map[obstacleEdge]int{a: -1, b: 1}}
	ix.buildTree()
	if ix.blocks(ScenePoint{}, ScenePoint{5, 0}) || !ix.blocks(ScenePoint{}, ScenePoint{12, 0}) {
		t.Fatal("wrong directed occlusion")
	}
}
