package server

import (
	"math"
	"testing"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/vision"
)

func testFogObservation(contour []geom.ScenePoint, blockers ...obstacleEdge) fogObservation {
	floor := &spatialFloorGeometry{}
	floor.vision.edges = blockers
	floor.vision.buildTree()
	return fogObservation{
		audience: fogAudience{grid: fogGrid{ID: id(), Step: 1}, viewer: "test", floor: "ground"},
		eye: &visionEye{
			key:    visionEyeKey{opacity: &cachedOpacityGeometry{floor: floor}},
			radius: 100, angle: 2 * math.Pi, contour: contour,
		},
	}
}

func testFogRectangle(left, top, right, bottom float64) []geom.ScenePoint {
	return []geom.ScenePoint{{X: left, Y: top}, {X: right, Y: top}, {X: right, Y: bottom}, {X: left, Y: bottom}}
}

func testFogCell(sheet fogSheet, x, y int) (bool, fogCellDetail) {
	block := sheet[fogCoord{x >> 6, y >> 6}]
	if block == nil {
		return false, fogCellDetail{}
	}
	full := block.rows[y&63]&(1<<(x&63)) != 0
	cell := (y&63)*64 + (x & 63)
	for offset := 1; offset < len(block.detail); {
		index, detail, size := readFogCell(block.detail[offset:])
		if index == cell {
			return full, detail
		}
		offset += size
	}
	return full, fogCellDetail{}
}

func testFogCovered(sheet fogSheet, x, y float64) bool {
	cx, cy := math.Floor(x), math.Floor(y)
	full, detail := testFogCell(sheet, int(cx), int(cy))
	x, y = x-cx, y-cy
	return full || detail.chord != 0 && detail.chord.cross(geom.ScenePoint{X: x, Y: y}) >= 0 ||
		detail.mask&(1<<(int(y*8)*8+int(x*8))) != 0
}

func TestHybridFogDiagonalAndRepeat(t *testing.T) {
	// Bottom edge climbs 1 cell every 4 columns. It crosses a negative
	// tile seam and the first cell's center is on the hidden side.
	o := testFogObservation([]geom.ScenePoint{{X: -66, Y: -6}, {X: 4, Y: -6}, {X: 4, Y: 16.75}, {X: -66, Y: -.75}})
	sheet := fogSheet{}
	budget := fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}
	result := sheet.reveal(o, budget, 1)
	if !result.changed || result.limited || result.vectors == 0 || result.detailDelta <= 0 {
		t.Fatalf("missing diagonal detail: %+v", result)
	}
	if result.detailLOS >= 8*result.boundaryCells {
		t.Fatal("simple edges triggered too many subcell visibility checks")
	}
	for _, x := range []int{-66, -65, -64} {
		full, detail := testFogCell(sheet, x, -1)
		if full || detail.chord == 0 {
			t.Fatalf("expected a chord in cell %d: %+v", x, detail)
		}
	}
	if !testFogCovered(sheet, -65.5, -.8) || testFogCovered(sheet, -65.5, -.5) {
		t.Fatal("partial cell quantized by its center")
	}
	for _, x := range []float64{-64.0001, -63.9999} {
		if !testFogCovered(sheet, x, -.3) || testFogCovered(sheet, x, -.2) {
			t.Fatal("chords mismatch across the tile seam")
		}
	}
	if repeated := sheet.reveal(o, budget, 2); repeated.changed || repeated.detailDelta != 0 {
		t.Fatalf("repeated observation changed exploration: %+v", repeated)
	}
	for _, block := range sheet {
		tile := block.tile(fogCoord{})
		if block.version != 1 || validateFogDetail(tile.Detail, tile.Bits) != nil {
			t.Fatal("invalid tile or version changed on repeat")
		}
	}
}

func testFogStreet(crossing bool) fogObservation {
	// Long sight line down a street with many building edges behind its walls.
	var walls []obstacleEdge
	for _, side := range []float64{-7, 7} {
		if crossing {
			walls = append(walls, obstacleEdge{side, -100, side, -7}, obstacleEdge{side, 7, side, 100})
		} else {
			walls = append(walls, obstacleEdge{side, -100, side, 100})
		}
	}
	for x := -90.; x <= 90; x += 6 {
		if math.Abs(x) < 10 {
			continue
		}
		for y := -90.; y < 90; y += 6 {
			if !crossing || y < -7 || y > 7 {
				walls = append(walls, obstacleEdge{x, y, x, y + 5})
			}
		}
	}
	o := testFogObservation(nil, walls...)
	o.eye.shape = vision.NewShape(vision.ShapeConfig{Mode: 1}, o.eye.angle)
	o.eye.contour = o.eye.buildContour(vision.MaxRadialSamples)
	return o
}

func TestHybridFogDenseStreetKeepsDistantExploration(t *testing.T) {
	for _, crossing := range []bool{false, true} {
		o := testFogStreet(crossing)
		scan := newFogScan(o, o.eye.contour, nil, 101, nil)
		if scan.limited {
			t.Fatalf("crossing=%v exhausted the scan budget: %d visits", crossing, scan.visits)
		}
		t.Logf("crossing=%v visits=%d point work=%d", crossing, scan.visits, scan.pointWork)
		sheet := fogSheet{}
		budget := fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}
		result := sheet.reveal(o, budget, 1)
		if !testFogCovered(sheet, .5, -70.5) || testFogCovered(sheet, 7.5, -70.5) {
			t.Fatalf("crossing=%v distant street missing or wall breached: %+v", crossing, result)
		}
	}
}

func TestHybridFogDenseConeNearCircle(t *testing.T) {
	// Distant edges project many rays onto just a few cells of the
	// near circle while looking away from a built-up part of the map.
	var walls []obstacleEdge
	for i := range 152 {
		x, y := -40.-float64(i%8)*5, -12.1+float64(i/8)*1.3
		walls = append(walls, obstacleEdge{x, y, x, y + .95})
	}
	o := testFogObservation(nil, walls...)
	eye := o.eye
	eye.key.center = geom.ScenePoint{X: .25, Y: .25}
	eye.angle = 75 * math.Pi / 180
	eye.shape = vision.NewShape(vision.ShapeConfig{Mode: 3, Near: 8}, eye.angle)
	sheet := fogSheet{}
	for i, heading := range []float64{0, 40, 90, 180} {
		eye.key.heading = heading
		eye.start = heading*math.Pi/180 - eye.angle/2
		eye.contour = eye.buildContour(vision.MaxRadialSamples)
		result := sheet.reveal(o, fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}, uint64(i+1))
		if result.limited || !testFogCovered(sheet, -6.5, .5) || !testFogCovered(sheet, 60.5, .5) {
			t.Fatalf("heading=%v vertices=%d incomplete exploration: %+v", heading, len(eye.contour), result)
		}
		if i == 0 && testFogCovered(sheet, -12.5, .5) {
			t.Fatal("exploration exceeded the near circle behind the observer")
		}
	}
}

func TestHybridFogDistantConeSurvivesTurn(t *testing.T) {
	o := testFogStreet(true)
	eye := o.eye
	eye.key.center = geom.ScenePoint{X: -.75, Y: .25}
	eye.angle = math.Pi / 2
	eye.shape = vision.NewShape(vision.ShapeConfig{Mode: 3, Near: 8}, eye.angle)
	sheet := fogSheet{}
	for i, heading := range []float64{-90, 0, 90, 180} {
		eye.key.heading = heading
		eye.start = heading*math.Pi/180 - eye.angle/2
		eye.contour = eye.buildContour(vision.MaxRadialSamples)
		result := sheet.reveal(o, fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}, uint64(i+1))
		if !testFogCovered(sheet, .5, -70.5) || testFogCovered(sheet, 7.5, -70.5) {
			t.Fatalf("heading=%v distant street missing or wall breached: %+v", heading, result)
		}
		if i == 0 && testFogCovered(sheet, .5, 70.5) {
			t.Fatal("terrain behind the observer was revealed before turning")
		}
	}
}

func TestHybridFogThinBlockerAndRenderHole(t *testing.T) {
	// The supplied contour deliberately misses a narrow shadow. The exact
	// wall and shadow rays must prevent any coverage in it.
	o := testFogObservation(testFogRectangle(-4, -4, 8, 4), obstacleEdge{3, .11, 3, .14})
	o.bounds.RenderBounds = &geom.Polygon{Outer: testFogRectangle(-4, -4, 8, 4),
		Holes: [][]geom.ScenePoint{testFogRectangle(1.13, 1.1, 1.19, 1.9)}}
	sheet := fogSheet{}
	sheet.reveal(o, fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}, 1)
	if testFogCovered(sheet, 5.5, .23) || !testFogCovered(sheet, 5.5, .8) {
		t.Fatal("thin obstacle shadow was overfilled or blocked the whole tile")
	}
	if testFogCovered(sheet, 1.16, 1.5) || !testFogCovered(sheet, 1.8, 1.5) {
		t.Fatal("render hole was overfilled or blocked the whole tile")
	}
}

func TestHybridFogDiagonalQuantizationAndNarrowPassage(t *testing.T) {
	for _, degrees := range []float64{5, 15, 30, 45, 60, 80} {
		angle := degrees * math.Pi / 180
		dx, dy := math.Cos(angle), math.Sin(angle)
		line := fogSegment{
			geom.ScenePoint{X: .49 - dx, Y: .31 - dy},
			geom.ScenePoint{X: .49 + dx, Y: .31 + dy},
		}
		lo, hi, _ := line.clip(0, 1, 0, 1)
		start, end := fogPerimeterPosition(line.at(lo)), fogPerimeterPosition(line.at(hi))
		for range 2 {
			chord := fogInwardChord(start, end)
			if chord == 0 || !chord.certified([]fogSegment{{line.at(lo), line.at(hi)}}, func(float64, float64) bool { return true }) {
				t.Fatalf("unsafe chord at %g degrees", degrees)
			}
			start, end = end, start
		}
	}
	o := testFogObservation(testFogRectangle(-4, .28, 4, .67))
	sheet := fogSheet{}
	sheet.reveal(o, fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}, 1)
	if !testFogCovered(sheet, .5, .48) || testFogCovered(sheet, .5, .2) || testFogCovered(sheet, .5, .75) {
		t.Fatal("narrow passage was lost or expanded outside its contour")
	}
}

func TestHybridFogDetailQuotaStillAllowsFullDiscovery(t *testing.T) {
	o := testFogObservation(testFogRectangle(-3, -3, .38, 4))
	sheet := fogSheet{}
	result := sheet.reveal(o, fogRevealBudget{tiles: fogFloorLimit}, 1)
	if !result.changed || !result.limited || result.detailDelta != 0 ||
		!testFogCovered(sheet, -1.5, .5) || testFogCovered(sheet, .25, .5) {
		t.Fatalf("detail quota suppressed or overfilled ordinary exploration: %+v", result)
	}
}

func TestHybridFogPreservesVectorWhenMergingIncompatibleViews(t *testing.T) {
	first := testFogObservation(testFogRectangle(-3, -3, .38, 4))
	next := testFogObservation(testFogRectangle(.55, -3, 5, 4))
	next.audience = first.audience
	sheet := fogSheet{}
	budget := fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}
	sheet.reveal(first, budget, 1)
	sheet.reveal(next, budget, 2)
	full, detail := testFogCell(sheet, 0, 0)
	if full || detail.chord == 0 || detail.mask == 0 ||
		!testFogCovered(sheet, .37, .5) || testFogCovered(sheet, .5, .5) || !testFogCovered(sheet, .7, .5) {
		t.Fatalf("incompatible boundaries lost coverage or exposed their gap: %+v", detail)
	}
	if repeat := sheet.reveal(next, budget, 3); repeat.changed {
		t.Fatalf("repeating the second view changed coverage: %+v", repeat)
	}
	open := testFogObservation(testFogRectangle(-3, -3, 5, 4))
	open.audience = first.audience
	result := sheet.reveal(open, fogRevealBudget{tiles: fogFloorLimit}, 4)
	full, detail = testFogCell(sheet, 0, 0)
	if !full || detail != (fogCellDetail{}) || result.detailDelta >= 0 {
		t.Fatalf("full discovery did not reclaim details: %+v", result)
	}
}

func TestHybridFogWorkerAccountsForDetailOnlyUpdates(t *testing.T) {
	o := testFogObservation(testFogRectangle(.18, .18, .48, .48))
	dir := t.TempDir()
	data := fogStore{dir: dir, loaded: make(map[string]*fogData), version: 1}
	key := o.audience.grid.ID
	if err := data.reconcile(map[string]fogManifest{
		key: {grid: o.audience.grid, campaign: "campaign", floors: map[string]bool{o.audience.floor: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// A tiny isolated observation touches a single cell, whose center is
	// outside the contour. One full subcell can still be recorded.
	result, err := data.observe(o, time.Now())
	if err != nil || !result.changed || result.added != 1 || result.detailDelta <= 0 {
		t.Fatalf("detail-only observation did not persist: %+v %v", result, err)
	}
	d := data.loaded[key]
	if !d.dirty || d.detailBytes != result.detailDelta || d.floorDetails[o.audience] != result.detailDelta ||
		data.detailUsage["campaign"] != result.detailDelta || data.residentDetail != result.detailDelta {
		t.Fatal("detail budgets disagree after discovery")
	}
	d.dirty = false
	data.version++
	o.eye.contour = testFogRectangle(.18, .18, .73, .48)
	next, err := data.observe(o, time.Now())
	if err != nil || !next.changed || !d.dirty || next.added != 0 || next.detailDelta != 0 ||
		d.sheets[o.audience][fogCoord{}].version != 2 {
		t.Fatalf("same-size detail update was not marked for delivery: %+v %v", next, err)
	}
	if err := data.reconcile(map[string]fogManifest{}); err != nil || data.residentDetail != 0 {
		t.Fatal("reset retained hybrid exploration", err)
	}
}
