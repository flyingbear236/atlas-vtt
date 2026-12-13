package raster

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFixedRotationPlanPreservesCenterAndAnisotropicScale(t *testing.T) {
	asset := Asset{Width: 120, Height: 60}
	transform := Transform{X: -100, Y: -20, Width: 240, Height: 60, Rotation: 90}
	plan, err := PlanFixedRotation(asset, transform)
	if err != nil {
		t.Fatal(err)
	}
	if plan.PixelDensity != .5 || plan.ScaledWidth != 120 || plan.ScaledHeight != 30 || plan.OutputWidth != 30 || plan.OutputHeight != 120 {
		t.Fatalf("unexpected raster plan: %#v", plan)
	}
	if math.Abs(plan.WorldX-(-10)) > 1e-9 || math.Abs(plan.WorldY-(-110)) > 1e-9 || math.Abs(plan.WorldWidth-60) > 1e-9 || math.Abs(plan.WorldHeight-240) > 1e-9 {
		t.Fatalf("world footprint changed: %#v", plan)
	}
	beforeX, beforeY := transform.X+transform.Width/2, transform.Y+transform.Height/2
	afterX, afterY := plan.WorldX+plan.WorldWidth/2, plan.WorldY+plan.WorldHeight/2
	if beforeX != afterX || beforeY != afterY {
		t.Fatalf("center moved from %v,%v to %v,%v", beforeX, beforeY, afterX, afterY)
	}
	transform.Rotation = 37
	if arbitrary, err := PlanFixedRotation(asset, transform); err != nil || arbitrary.WorldX >= 0 || arbitrary.WorldY >= 0 || arbitrary.OutputWidth <= 0 || arbitrary.OutputHeight <= 0 {
		t.Fatalf("arbitrary negative-coordinate rotation: %#v, %v", arbitrary, err)
	}
}

func TestFixedRotationPipelinePreservesVisualOrientation(t *testing.T) {
	root := t.TempDir()
	input := image.NewNRGBA(image.Rect(0, 0, 120, 60))
	colors := [4]color.NRGBA{{R: 240, A: 255}, {G: 240, A: 255}, {B: 240, A: 255}, {R: 240, G: 240, A: 255}}
	for y := 0; y < 60; y++ {
		for x := 0; x < 120; x++ {
			input.SetNRGBA(x, y, colors[(y/30)*2+x/60])
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, input); err != nil {
		t.Fatal(err)
	}
	source, err := Prepare(root, encoded.Bytes(), AssetKindScene)
	if err != nil {
		t.Fatal(err)
	}
	transform := Transform{X: -100, Y: -20, Width: 240, Height: 60, Rotation: 90}
	plan, err := PlanFixedRotation(source, transform)
	if err != nil {
		t.Fatal(err)
	}
	recipe, hash := FixedRotationRecipe(source, transform, plan)
	derived, err := prepareFixedRotation(context.Background(), root, source, recipe, hash)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(root, "assets", derived.ID, "image.png"))
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := png.Decode(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Bounds().Dx() != 30 || rotated.Bounds().Dy() != 120 {
		t.Fatalf("rotated bitmap dimensions = %v", rotated.Bounds())
	}
	for _, sample := range []struct {
		x, y int
		want color.NRGBA
	}{
		{5, 15, colors[2]}, {24, 15, colors[0]}, {5, 104, colors[3]}, {24, 104, colors[1]},
	} {
		got := color.NRGBAModel.Convert(rotated.At(sample.x, sample.y)).(color.NRGBA)
		if absByte(got.R, sample.want.R) > 4 || absByte(got.G, sample.want.G) > 4 || absByte(got.B, sample.want.B) > 4 || got.A < 250 {
			t.Fatalf("visual orientation changed at %d,%d: got %#v want %#v", sample.x, sample.y, got, sample.want)
		}
	}
	if derived.Provenance == nil || PublicAsset(derived).Provenance != nil {
		t.Fatal("derived provenance was not persisted privately")
	}
}

func absByte(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestFixedRotationTiledOutputRecordsTransparentTiles(t *testing.T) {
	root := t.TempDir()
	input := image.NewNRGBA(image.Rect(0, 0, 2048, 2048))
	for y := 992; y < 1056; y++ {
		for x := 992; x < 1056; x++ {
			input.SetNRGBA(x, y, color.NRGBA{R: 220, G: 120, B: 40, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, input); err != nil {
		t.Fatal(err)
	}
	source, err := Prepare(root, encoded.Bytes(), AssetKindScene)
	if err != nil {
		t.Fatal(err)
	}
	transform := Transform{X: -300, Y: -200, Width: 2048, Height: 2048, Rotation: 37}
	plan, err := PlanFixedRotation(source, transform)
	if err != nil {
		t.Fatal(err)
	}
	recipe, hash := FixedRotationRecipe(source, transform, plan)
	derived, err := prepareFixedRotation(context.Background(), root, source, recipe, hash)
	if err != nil {
		t.Fatal(err)
	}
	if derived.RenderMode != RenderModeTiled || derived.TilePresence == "" || !ValidTilePresence(derived) {
		t.Fatalf("sparse tiled manifest missing: %#v", derived)
	}
	original, err := os.Open(filepath.Join(root, "assets", derived.ID, "original"))
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(original)
	original.Close()
	if err != nil {
		t.Fatal(err)
	}
	corner := color.NRGBAModel.Convert(raster.At(0, 0)).(color.NRGBA)
	center := color.NRGBAModel.Convert(raster.At(raster.Bounds().Dx()/2, raster.Bounds().Dy()/2)).(color.NRGBA)
	if corner.A != 0 || center.A == 0 {
		t.Fatalf("derived alpha damaged: corner=%#v center=%#v", corner, center)
	}
	w, h := derived.Width, derived.Height
	missing, present := 0, 0
	for z, encodedLevel := range strings.Split(derived.TilePresence, ".") {
		bits, err := base64.StdEncoding.DecodeString(encodedLevel)
		if err != nil {
			t.Fatal(err)
		}
		nx, ny := (w+511)/512, (h+511)/512
		for y := 0; y < ny; y++ {
			for x := 0; x < nx; x++ {
				index := y*nx + x
				exists := bits[index/8]&(1<<uint(index%8)) != 0
				_, statErr := os.Stat(filepath.Join(root, "assets", derived.ID, strings.Join([]string{strconv.Itoa(z), strconv.Itoa(x), strconv.Itoa(y)}, "_")+".png"))
				if exists {
					present++
					if statErr != nil {
						t.Fatalf("manifest points to missing tile %d/%d/%d: %v", z, x, y, statErr)
					}
				} else {
					missing++
					if !errors.Is(statErr, os.ErrNotExist) {
						t.Fatalf("empty tile exists or stat failed %d/%d/%d: %v", z, x, y, statErr)
					}
				}
			}
		}
		w, h = (w+1)/2, (h+1)/2
	}
	if missing == 0 || present == 0 {
		t.Fatalf("sparse pyramid did not contain both empty and present tiles: missing=%d present=%d", missing, present)
	}
}
