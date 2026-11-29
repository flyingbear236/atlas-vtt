package main

import "testing"

func TestTargetVisibilityPartialRenderBounds(t *testing.T) {
	bounds := &Polygon{Outer: []ScenePoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 100}, {X: 0, Y: 100}}}
	for _, tc := range []struct {
		x, y    float64
		visible bool
	}{{50, 50, true}, {105, 50, true}, {111, 50, false}, {109, 109, false}} {
		if got := tokenIntersectsTargetBounds(Token{X: tc.x, Y: tc.y, Size: 20}, bounds); got != tc.visible {
			t.Errorf("(%v,%v): got %v, want %v", tc.x, tc.y, got, tc.visible)
		}
	}
}
