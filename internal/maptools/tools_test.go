package maptools

import (
	"math"
	"testing"

	geom "planar/internal/geometry"
)

func TestMapToolsCalibration(t *testing.T) {
	c := MapCalibration{MetersPerUnit: .01524, CellSize: 100, Origin: geom.ScenePoint{X: 17, Y: -2}}
	unit := "ft"
	settings, ok := PatchMapTools(MapToolSettings{}, &MapToolPatch{Calibration: &c, Unit: &unit})
	if !ok || settings.DefaultTokenSize != 80 || settings.Calibration != c {
		t.Fatalf("invalid calibration: %+v", settings)
	}
	d, ok := settings.Calibration.DistanceMeters(geom.ScenePoint{}, geom.ScenePoint{X: 100})
	if !ok || math.Abs(d-1.524) > 1e-9 {
		t.Fatalf("distance %v %v", d, ok)
	}
	unit = "m"
	changed, ok := PatchMapTools(settings, &MapToolPatch{Unit: &unit})
	if !ok || changed.Calibration != settings.Calibration {
		t.Fatal("display unit changed world scale")
	}
	// Independently changing grid spacing, origin and visibility leaves the physical scale intact.
	grid := c
	grid.CellSize = 25
	grid.Origin = geom.ScenePoint{X: 40, Y: 15}
	hidden := true
	changed, ok = PatchMapTools(settings, &MapToolPatch{Calibration: &grid, GridHidden: &hidden})
	if !ok || !changed.GridHidden || changed.Calibration != grid {
		t.Fatalf("grid update rejected: %+v", changed)
	}
	if d, ok := changed.Calibration.DistanceMeters(geom.ScenePoint{}, geom.ScenePoint{X: 100}); !ok || math.Abs(d-1.524) > 1e-9 {
		t.Fatal("grid change affected distance")
	}
	invalidGrid := grid
	invalidGrid.CellSize = 0
	if rejected, ok := PatchMapTools(settings, &MapToolPatch{Calibration: &invalidGrid, GridHidden: &hidden}); ok || rejected != settings {
		t.Fatal("invalid grid partially changed scene settings")
	}
	invalid := MapCalibration{MetersPerUnit: math.NaN(), CellSize: 100}
	if _, ok := PatchMapTools(settings, &MapToolPatch{Calibration: &invalid}); ok {
		t.Fatal("accepted NaN")
	}
	zero := 0.0
	if _, ok := PatchMapTools(settings, &MapToolPatch{DefaultTokenSize: &zero}); ok {
		t.Fatal("accepted zero token size")
	}
	if _, ok := (MapCalibration{}).DistanceMeters(geom.ScenePoint{}, geom.ScenePoint{X: 100}); ok {
		t.Fatal("unconfigured scale invented a distance")
	}
}

func TestMapInkAdvisoryThresholds(t *testing.T) {
	if MapInkOverBudget(nil) || MapInkOverBudget(&MapInkFloor{Points: WarnMapInkPoints, Batches: make([]MapInk, warnMapInkBatches)}) {
		t.Fatal("warning at or below threshold")
	}
	if !MapInkOverBudget(&MapInkFloor{Points: WarnMapInkPoints + 1}) || !MapInkOverBudget(&MapInkFloor{Batches: make([]MapInk, warnMapInkBatches+1)}) {
		t.Fatal("warning missing beyond either threshold")
	}
}
