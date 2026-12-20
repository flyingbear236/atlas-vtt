package board

import (
	geom "planar/internal/geometry"
)

func SetRenderBounds(floor Floor, input *geom.Polygon) (Floor, bool, error) {
	if input == nil || len(input.Holes) != 0 {
		return floor, false, geom.ErrInvalidGeometry
	}
	if err := geom.ValidateGeometryInputPolygon(*input); err != nil {
		return floor, false, err
	}
	polygon, err := geom.NormalizePolygon(*input)
	if err != nil {
		return floor, false, err
	}
	if floor.RenderBounds != nil && len(floor.RenderBoundsExtra) == 0 && PolygonsEqual(*floor.RenderBounds, polygon) {
		return floor, false, nil
	}
	floor.RenderBounds = &polygon
	floor.RenderBoundsExtra = nil
	return floor, true, nil
}

func ClearRenderBounds(floor Floor) (Floor, bool, error) {
	if floor.RenderBounds == nil {
		return floor, false, nil
	}
	floor.RenderBounds = nil
	floor.RenderBoundsExtra = nil
	return floor, true, nil
}

// Open chains are editor data only. They never enter collision or visibility.
type AreaDraft struct {
	Points    []geom.ScenePoint `json:"points"`
	Operation string            `json:"operation"`
}

// A wall draft is persisted separately so a closed contour can still orient
// all of its directed edges together at commit time.
type ObstacleDraft struct {
	Anchors   map[string]geom.ScenePoint `json:"anchors,omitempty"`
	Order     []string                   `json:"order,omitempty"`
	Revision  uint64                     `json:"revision"`
	First     string                     `json:"first"`
	Last      string                     `json:"last"`
	Nodes     map[string]geom.ScenePoint `json:"nodes"`
	Segments  map[string]ObstacleSegment `json:"segments"`
	BasePatch *ObstaclePatch             `json:"basePatch,omitempty"`
}
