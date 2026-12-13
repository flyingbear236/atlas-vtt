package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"planar/internal/raster"
	"planar/internal/testutil"
)

func TestProfileRepresentationPolicy(t *testing.T) {
	if os.Getenv("ATLAS_REPRESENTATION_PROFILE") == "" {
		t.Skip("set ATLAS_REPRESENTATION_PROFILE=1 for representation measurements")
	}
	tool, err := raster.FindVips()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, spec := range []struct {
		name          string
		width, height int
		compareBoth   bool
	}{
		{"square-512", 512, 512, true},
		{"square-1024", 1024, 1024, true},
		{"square-2048", 2048, 2048, true},
		{"square-4096", 4096, 4096, true},
		{"long-8192x128", 8192, 128, true},
		{"target-11220x11516", 11220, 11516, false},
	} {
		input := filepath.Join(root, spec.name+".png")
		if err := testutil.ProfilePNG(input, spec.width, spec.height, 8); err != nil {
			t.Fatal(err)
		}
		plan := raster.RepresentationPolicy(raster.RasterMetadata{Width: spec.width, Height: spec.height})
		modes := []string{plan.Mode}
		if spec.compareBoth {
			modes = []string{raster.RenderModeBitmap, raster.RenderModeTiled}
		}
		for _, mode := range modes {
			stage, err := os.MkdirTemp(root, ".representation-*")
			if err != nil {
				t.Fatal(err)
			}
			asset := raster.Asset{Kind: raster.AssetKindScene, Width: spec.width, Height: spec.height, RenderMode: mode}
			started := time.Now()
			err = raster.PrepareRepresentationFiles(context.Background(), tool, stage, input, &asset)
			elapsed := time.Since(started)
			var files int
			var bytes int64
			if err == nil {
				err = filepath.WalkDir(stage, func(path string, entry os.DirEntry, walkErr error) error {
					if walkErr != nil {
						return walkErr
					}
					if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".png") {
						info, infoErr := entry.Info()
						if infoErr != nil {
							return infoErr
						}
						files++
						bytes += info.Size()
					}
					return nil
				})
			}
			os.RemoveAll(stage)
			if err != nil {
				t.Fatalf("%s/%s: %v", spec.name, mode, err)
			}
			t.Logf("%s mode=%s policy=%s decoded=%.1fMiB prepare=%s files=%d bytes=%d", spec.name, mode, plan.Mode, float64(plan.EstimatedDecodedBytes)/(1<<20), elapsed.Round(time.Millisecond), files, bytes)
		}
		os.Remove(input)
	}
}
