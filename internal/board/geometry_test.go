package board

import (
	"errors"
	"math"
	"testing"

	geom "planar/internal/geometry"
	"planar/internal/testutil"
)

func TestSetRenderBoundsValidation(t *testing.T) {
	floor := Floor{ID: "floor"}
	rectangle := testutil.RectangleInput(0, 0, 100, 80)
	updated, changed, err := SetRenderBounds(floor, &rectangle)
	if err != nil || !changed || updated.RenderBounds == nil {
		t.Fatalf("rectangle rejected: changed=%v err=%v", changed, err)
	}
	if _, changed, err = SetRenderBounds(updated, &rectangle); err != nil || changed {
		t.Fatalf("same bounds must be a no-op: changed=%v err=%v", changed, err)
	}

	concave := geom.Polygon{Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 40}, {X: 40, Y: 40}, {X: 40, Y: 100}, {X: 0, Y: 100}}}
	if _, changed, err = SetRenderBounds(floor, &concave); err != nil || !changed {
		t.Fatalf("concave polygon rejected: changed=%v err=%v", changed, err)
	}

	invalid := map[string]geom.Polygon{
		"self intersection": {Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 100, Y: 100}, {X: 0, Y: 100}, {X: 100, Y: 0}}},
		"zero area":         {Outer: []geom.ScenePoint{{X: 0, Y: 0}, {X: 50, Y: 0}, {X: 100, Y: 0}}},
		"hole":              {Outer: rectangle.Outer, Holes: [][]geom.ScenePoint{testutil.RectangleInput(20, 20, 40, 40).Outer}},
	}
	for name, polygon := range invalid {
		t.Run(name, func(t *testing.T) {
			if _, _, err := SetRenderBounds(floor, &polygon); !errors.Is(err, geom.ErrInvalidGeometry) {
				t.Fatalf("got %v", err)
			}
		})
	}

	cleared, changed, err := ClearRenderBounds(updated)
	if err != nil || !changed || cleared.RenderBounds != nil {
		t.Fatalf("clear failed: changed=%v err=%v", changed, err)
	}
	if _, changed, err = ClearRenderBounds(cleared); err != nil || changed {
		t.Fatalf("repeated clear must be a no-op: changed=%v err=%v", changed, err)
	}
}

func TestGeometryCoordinateAndInputVertexLimits(t *testing.T) {
	if value, err := geom.QuantizeCoordinate(geom.MaxSceneDimension); err != nil || value != geom.MaxSceneDimension {
		t.Fatalf("maximum coordinate rejected: value=%v err=%v", value, err)
	}
	for _, value := range []float64{geom.MaxSceneDimension + geom.Quantum, -geom.MaxSceneDimension - geom.Quantum, math.Inf(1), math.NaN()} {
		if _, err := geom.QuantizeCoordinate(value); !errors.Is(err, geom.ErrInvalidGeometry) {
			t.Fatalf("coordinate %v was accepted: %v", value, err)
		}
	}

	floor := Floor{ID: "floor"}
	tooMany := geom.Polygon{Outer: make([]geom.ScenePoint, geom.MaxGeometryInputVertices+1)}
	for index := range tooMany.Outer {
		angle := 2 * math.Pi * float64(index) / float64(len(tooMany.Outer))
		tooMany.Outer[index] = geom.ScenePoint{X: 1000 * math.Cos(angle), Y: 1000 * math.Sin(angle)}
	}
	result, changed, err := SetRenderBounds(floor, &tooMany)
	if !errors.Is(err, geom.ErrGeometryLimitExceeded) || changed || result.RenderBounds != nil {
		t.Fatalf("input vertex limit was not atomic: changed=%v err=%v floor=%#v", changed, err, result)
	}
}
