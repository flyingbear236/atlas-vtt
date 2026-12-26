package board

import (
	geom "planar/internal/geometry"
)

const (
	WalkableModeUnrestricted = "unrestricted"
	WalkableModeRestricted   = "restricted"
	// In exclude mode only impassable areas are stored. An empty floor is open.
	WalkableModeExclude = "exclude"
)

type WalkableBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type EditorDrafts struct {
	Obstacle *ObstacleDraft       `json:"obstacle,omitempty"`
	Areas    map[string]AreaDraft `json:"areas,omitempty"`
}

type Floor struct {
	EditorDrafts               map[string]EditorDrafts  `json:"editorDrafts,omitempty"`
	ID                         string                   `json:"id"`
	Name                       string                   `json:"name"`
	Order                      int                      `json:"order"`
	Opacity                    float64                  `json:"opacity"`
	OpacityWhenViewedFromBelow float64                  `json:"opacityWhenViewedFromBelow"`
	WalkableMode               string                   `json:"walkableMode"`
	ShowWalkableToPlayers      bool                     `json:"showWalkableToPlayers"`
	WalkableComponents         []geom.WalkableComponent `json:"walkableComponents"`
	RenderBounds               *geom.Polygon            `json:"renderBounds"`
	RenderFeather              int                      `json:"renderFeather,omitempty"`
	RenderBoundsExtra          []geom.Polygon           `json:"renderBoundsExtra,omitempty"`
	AreaDrafts                 map[string]AreaDraft     `json:"areaDrafts,omitempty"`
	ObstacleDraft              *ObstacleDraft           `json:"obstacleDraft,omitempty"`
	GeometryRevision           uint64                   `json:"geometryRevision"`
	Obstacles                  *ObstacleGeometry        `json:"obstacles,omitempty"`
}

func validWalkableBounds(bounds WalkableBounds) bool {
	return geom.ValidNumber(bounds.X) && geom.ValidNumber(bounds.Y) && geom.ValidNumber(bounds.Width) && geom.ValidNumber(bounds.Height) &&
		bounds.Width > 0 && bounds.Height > 0 && bounds.Width <= geom.MaxSceneDimension && bounds.Height <= geom.MaxSceneDimension
}
