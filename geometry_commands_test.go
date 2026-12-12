package main

import (
	"fmt"
	"testing"
)

func TestAreaGeometryIslandsHolesAndDraft(t *testing.T) {
	floor := Floor{WalkableMode: walkableModeUnrestricted, WalkableComponents: []WalkableComponent{}}
	n := 0
	nextID := func() string { n++; return fmt.Sprintf("id-%03d", n) }
	rect := func(x, y, w, h float64) *Polygon {
		p, err := rectanglePolygon(AABB{MinX: x, MinY: y, MaxX: x + w, MaxY: y + h})
		if err != nil {
			t.Fatal(err)
		}
		return &p
	}
	edit := func(kind, op string, p *Polygon) {
		t.Helper()
		next, changed, err := editAreaGeometry(floor, Command{AreaKind: kind, AreaOperation: op, AreaPolygon: p}, nextID)
		if err != nil || !changed {
			t.Fatalf("%s %s: %v %v", kind, op, changed, err)
		}
		floor = next
	}
	edit("render", "add", rect(0, 0, 100, 100))
	edit("render", "add", rect(200, 0, 100, 100))
	edit("render", "subtract", rect(20, 20, 20, 20))
	if len(renderPolygons(floor)) != 2 || renderAllowsPoint(floor, ScenePoint{30, 30}) || !renderAllowsPoint(floor, ScenePoint{250, 50}) || renderAllowsPoint(floor, ScenePoint{150, 50}) {
		t.Fatal("render union or hole incorrect")
	}
	if !validFloorGeometry(floor) {
		t.Fatal("invalid persisted geometry")
	}
	edit("movement", "add", rect(0, 0, 100, 100))
	edit("movement", "subtract", rect(20, 20, 20, 20))
	if walkableAllowsPoint(floor, ScenePoint{30, 30}) {
		t.Fatal("movement hole allowed")
	}
	draft := &AreaDraft{Operation: "add", Points: []ScenePoint{{500, 500}, {600, 500}}}
	if !validAreaDraft("render", draft) {
		t.Fatal("open draft rejected")
	}
	floor = withAreaDraft(floor, "render", draft)
	if renderAllowsPoint(floor, ScenePoint{550, 500}) {
		t.Fatal("draft affected render bounds")
	}
	edit("render", "clear", nil)
	if floor.RenderBounds != nil || !renderAllowsPoint(floor, ScenePoint{550, 500}) {
		t.Fatal("clear did not restore unrestricted render")
	}
}
