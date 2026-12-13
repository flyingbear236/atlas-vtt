package board

import (
	"errors"
	"testing"

	polyclip "github.com/ctessum/polyclip-go"

	geom "planar/internal/geometry"
)

func mustRectangle(t *testing.T, minX, minY, maxX, maxY float64) geom.Polygon {
	t.Helper()
	polygon, err := geom.RectanglePolygon(geom.AABB{MinX: minX, MinY: minY, MaxX: maxX, MaxY: maxY})
	if err != nil {
		t.Fatal(err)
	}
	return polygon
}

func TestPolygonClipUnionTopology(t *testing.T) {
	for name, second := range map[string]geom.Polygon{
		"overlap":     mustRectangle(t, 5, 5, 15, 15),
		"shared edge": mustRectangle(t, 10, 0, 20, 10),
	} {
		t.Run(name, func(t *testing.T) {
			result, err := geom.UnionPolygons([]geom.Polygon{mustRectangle(t, 0, 0, 10, 10), second})
			if err != nil || len(result) != 1 {
				t.Fatalf("got %d polygons, err %v", len(result), err)
			}
		})
	}
	result, err := geom.UnionPolygons([]geom.Polygon{mustRectangle(t, 0, 0, 10, 10), mustRectangle(t, 10, 10, 20, 20)})
	if err != nil || len(result) != 2 {
		t.Fatalf("corner touch must stay disconnected: %d, %v", len(result), err)
	}
}

func TestPolygonClipDifferenceHoleAndSplit(t *testing.T) {
	hole, err := geom.DifferencePolygons([]geom.Polygon{mustRectangle(t, 0, 0, 20, 20)}, []geom.Polygon{mustRectangle(t, 5, 5, 15, 15)})
	if err != nil || len(hole) != 1 || len(hole[0].Holes) != 1 {
		t.Fatalf("hole result: %#v, %v", hole, err)
	}
	split, err := geom.DifferencePolygons([]geom.Polygon{mustRectangle(t, 0, 0, 20, 20)}, []geom.Polygon{mustRectangle(t, 9, -1, 11, 21)})
	if err != nil || len(split) != 2 {
		t.Fatalf("split result: %#v, %v", split, err)
	}
}

func TestPolygonClipPreservesExistingHole(t *testing.T) {
	polygon := mustRectangle(t, 0, 0, 20, 20)
	polygon.Holes = [][]geom.ScenePoint{mustRectangle(t, 5, 5, 15, 15).Outer}
	result, err := geom.UnionPolygons([]geom.Polygon{polygon})
	if err != nil || len(result) != 1 || len(result[0].Holes) != 1 {
		t.Fatalf("existing hole was not preserved: %#v, %v", result, err)
	}
}

func TestPolygonClipRejectsResultLimitsBeforeConversion(t *testing.T) {
	tests := map[string]polyclip.Polygon{
		"ring vertices": {make(polyclip.Contour, geom.MaxGeometryRingVertices+1)},
		"total vertices": {
			make(polyclip.Contour, 3000),
			make(polyclip.Contour, 3000),
			make(polyclip.Contour, geom.MaxGeometryResultVertices-6000+1),
		},
		"components": make(polyclip.Polygon, geom.MaxWalkableComponents*2+1),
	}
	for name, clipped := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := geom.ClipPolygonToAtlas(clipped); !errors.Is(err, geom.ErrGeometryLimitExceeded) {
				t.Fatalf("limit+1 result accepted: %v", err)
			}
		})
	}
}
