package testutil

import (
	geom "planar/internal/geometry"
)

func RectangleInput(left, top, right, bottom float64) geom.Polygon {
	return geom.Polygon{Outer: []geom.ScenePoint{{X: left, Y: top}, {X: right, Y: top}, {X: right, Y: bottom}, {X: left, Y: bottom}}}
}
