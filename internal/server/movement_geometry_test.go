package server

import (
	"testing"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/testutil"
)

func movementTestScene(t *testing.T, mode string, polygons ...geom.Polygon) (*Scene, string) {
	t.Helper()
	floorID := "floor"
	components := make([]geom.WalkableComponent, len(polygons))
	for i, input := range polygons {
		polygon, err := geom.NormalizePolygon(input)
		if err != nil {
			t.Fatal(err)
		}
		components[i] = geom.WalkableComponent{ID: string(rune('a' + i)), Polygon: polygon}
	}
	return &Scene{
		Floors: map[string]board.Floor{floorID: {ID: floorID, WalkableMode: mode, WalkableComponents: components}},
		Tokens: map[string]Token{},
	}, floorID
}

func TestCanMoveTokenSegmentWalkableGeometry(t *testing.T) {
	t.Run("unrestricted", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeUnrestricted)
		if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: -100, Y: -100}, geom.ScenePoint{X: 100, Y: 100}) {
			t.Fatal("unrestricted floor rejected movement")
		}
	})

	t.Run("inside", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, testutil.RectangleInput(0, 0, 100, 100))
		if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 10, Y: 10}, geom.ScenePoint{X: 90, Y: 90}) {
			t.Fatal("inside segment was rejected")
		}
	})

	t.Run("hole", func(t *testing.T) {
		polygon := testutil.RectangleInput(0, 0, 100, 100)
		polygon.Holes = [][]geom.ScenePoint{testutil.RectangleInput(40, 40, 60, 60).Outer}
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, polygon)
		if CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 10, Y: 50}, geom.ScenePoint{X: 90, Y: 50}) {
			t.Fatal("segment through a hole was accepted")
		}
	})

	t.Run("concave gap", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, geom.Polygon{Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 30}, {X: 30, Y: 30}, {X: 30, Y: 100}, {X: 0, Y: 100}}})
		if CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 15, Y: 80}, geom.ScenePoint{X: 80, Y: 15}) {
			t.Fatal("segment crossing a concave notch was accepted")
		}
	})

	t.Run("separate components", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, testutil.RectangleInput(0, 0, 40, 40), testutil.RectangleInput(60, 0, 100, 40))
		if CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 20, Y: 20}, geom.ScenePoint{X: 80, Y: 20}) {
			t.Fatal("movement across a gap was accepted")
		}
	})

	t.Run("shared edge", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, testutil.RectangleInput(0, 0, 50, 50), testutil.RectangleInput(50, 0, 100, 50))
		if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 25, Y: 25}, geom.ScenePoint{X: 75, Y: 25}) {
			t.Fatal("movement across a shared edge was rejected")
		}
	})

	t.Run("corner contact", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, testutil.RectangleInput(0, 0, 50, 50), testutil.RectangleInput(50, 50, 100, 100))
		if CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 25, Y: 25}, geom.ScenePoint{X: 75, Y: 75}) {
			t.Fatal("zero-width corner passage was accepted")
		}
	})

	t.Run("starts outside", func(t *testing.T) {
		scene, floorID := movementTestScene(t, board.WalkableModeRestricted, testutil.RectangleInput(0, 0, 100, 100))
		if CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: -1, Y: 50}, geom.ScenePoint{X: 50, Y: 50}) {
			t.Fatal("token already outside walkable area was allowed to move")
		}
	})
}

func TestCanMoveTokenSegmentCombinesRenderBoundsIndependently(t *testing.T) {
	tests := []struct {
		name         string
		walkable     geom.Polygon
		renderBounds *geom.Polygon
		from, to     geom.ScenePoint
		want         bool
	}{
		{
			name:     "nil render bounds",
			walkable: testutil.RectangleInput(0, 0, 100, 100),
			from:     geom.ScenePoint{X: 10, Y: 50}, to: geom.ScenePoint{X: 90, Y: 50}, want: true,
		},
		{
			name:         "render bounds broader than walkable",
			walkable:     testutil.RectangleInput(0, 0, 100, 100),
			renderBounds: polygonPointer(testutil.RectangleInput(-100, -100, 200, 200)),
			from:         geom.ScenePoint{X: 10, Y: 50}, to: geom.ScenePoint{X: 90, Y: 50}, want: true,
		},
		{
			name:         "render bounds narrower than walkable",
			walkable:     testutil.RectangleInput(0, 0, 100, 100),
			renderBounds: polygonPointer(testutil.RectangleInput(20, 20, 80, 80)),
			from:         geom.ScenePoint{X: 30, Y: 50}, to: geom.ScenePoint{X: 90, Y: 50}, want: false,
		},
		{
			name:         "partially overlapping restrictions",
			walkable:     testutil.RectangleInput(0, 0, 100, 100),
			renderBounds: polygonPointer(testutil.RectangleInput(50, -20, 150, 120)),
			from:         geom.ScenePoint{X: 60, Y: 50}, to: geom.ScenePoint{X: 40, Y: 50}, want: false,
		},
		{
			name:         "render bounds without walkable restriction",
			walkable:     geom.Polygon{},
			renderBounds: polygonPointer(testutil.RectangleInput(0, 0, 100, 100)),
			from:         geom.ScenePoint{X: 10, Y: 50}, to: geom.ScenePoint{X: 110, Y: 50}, want: false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mode := board.WalkableModeRestricted
			polygons := []geom.Polygon{test.walkable}
			if len(test.walkable.Outer) == 0 {
				mode, polygons = board.WalkableModeUnrestricted, nil
			}
			scene, floorID := movementTestScene(t, mode, polygons...)
			floor := scene.Floors[floorID]
			if test.renderBounds != nil {
				normalized, err := geom.NormalizePolygon(*test.renderBounds)
				if err != nil {
					t.Fatal(err)
				}
				floor.RenderBounds = &normalized
				scene.Floors[floorID] = floor
			}
			if got := CanMoveTokenSegment(scene, floorID, test.from, test.to); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func polygonPointer(polygon geom.Polygon) *geom.Polygon { return &polygon }

func TestCanOccupyTokenPointUsesWalkableAndRenderBounds(t *testing.T) {
	walkable := testutil.RectangleInput(0, 0, 100, 100)
	walkable.Holes = [][]geom.ScenePoint{testutil.RectangleInput(40, 40, 60, 60).Outer}
	scene, floorID := movementTestScene(t, board.WalkableModeRestricted, walkable)
	floor := scene.Floors[floorID]
	renderBounds, err := geom.NormalizePolygon(testutil.RectangleInput(0, 0, 80, 80))
	if err != nil {
		t.Fatal(err)
	}
	floor.RenderBounds = &renderBounds
	scene.Floors[floorID] = floor

	for _, test := range []struct {
		name  string
		point geom.ScenePoint
		want  bool
	}{
		{name: "inside", point: geom.ScenePoint{X: 20, Y: 20}, want: true},
		{name: "walkable hole", point: geom.ScenePoint{X: 50, Y: 50}, want: false},
		{name: "outside render bounds", point: geom.ScenePoint{X: 90, Y: 20}, want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := CanOccupyTokenPoint(scene, floorID, test.point); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestMovementReusesPreparedWalkableBoundsAcrossTokenRevisions(t *testing.T) {
	scene, floorID := movementTestScene(t, board.WalkableModeRestricted, testutil.RectangleInput(0, 0, 100, 100))
	token := Token{ID: "token", FloorID: floorID, LayerID: layerIDByKind(scene, floorID, layerKindTokens), X: 10, Y: 10, Size: 32}
	scene.Tokens[token.ID] = token
	scene.rebuildRuntime()
	if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 10, Y: 10}, geom.ScenePoint{X: 20, Y: 20}) {
		t.Fatal("initial move was rejected")
	}
	runtime := scene.ensureRuntime()
	prepared, ok := runtime.preparedWalkable[floorID]
	if !ok || len(prepared.Components) != 1 {
		t.Fatal("walkable bounds were not prepared")
	}
	firstBacking := &prepared.Components[0]

	// Normal token updates advance Scene.Revision without changing floor geometry;
	// applyTokenRuntimeChange keeps the runtime alive, so prepared geometry should
	// remain reusable instead of rescanning every polygon on each pointer move.
	next := token
	next.X, next.Y = 20, 20
	scene.Tokens[token.ID] = next
	scene.Revision++
	scene.applyTokenRuntimeChange(token, true, next, true)
	if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 20, Y: 20}, geom.ScenePoint{X: 30, Y: 30}) {
		t.Fatal("second move was rejected")
	}
	reused := scene.ensureRuntime().preparedWalkable[floorID]
	if len(reused.Components) != 1 || &reused.Components[0] != firstBacking {
		t.Fatal("prepared walkable bounds were rebuilt without a geometry change")
	}

	floor := scene.Floors[floorID]
	floor.GeometryRevision++
	scene.Floors[floorID] = floor
	if !CanMoveTokenSegment(scene, floorID, geom.ScenePoint{X: 30, Y: 30}, geom.ScenePoint{X: 40, Y: 40}) {
		t.Fatal("move after geometry revision was rejected")
	}
	refreshed := scene.ensureRuntime().preparedWalkable[floorID]
	if refreshed.Revision != floor.GeometryRevision {
		t.Fatal("prepared walkable bounds were not refreshed for new geometry revision")
	}
}
