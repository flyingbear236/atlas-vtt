package raster

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"planar/internal/testutil"
)

func TestCampaignMediaRasterFormatAllowlist(t *testing.T) {
	for _, tt := range []struct{ header, want string }{{"GIF89a", "gif"}, {"RIFFabcdWEBP", "webp"}, {"BMabcdef", "bmp"}, {"\x00\x00\x00\x18ftypavif\x00\x00\x00\x00avif", "avif"}, {"%PDF-1.7", ""}, {"<svg></svg>", ""}, {"RIFFabcdWAVE", ""}} {
		if got := additionalMediaFormat([]byte(tt.header)); got != tt.want {
			t.Fatalf("%q: got %q want %q", tt.header, got, tt.want)
		}
	}
}

func TestStreamingPipelineAlphaAndTokenSize(t *testing.T) {
	data := testutil.PipelinePNG(t, 32, 16)
	want, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	prepared := map[string]Asset{}
	for _, kind := range []string{"map", "token", "avatar"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			a, err := Prepare(root, data, kind)
			if err != nil {
				t.Fatal(err)
			}
			if a.RenderMode != "bitmap" {
				t.Fatalf("small %s chose %q instead of bitmap", kind, a.RenderMode)
			}
			if a.SourceID == "" || a.RepresentationVersion != RepresentationVersion {
				t.Fatalf("missing immutable representation identity: %#v", a)
			}
			if kind == "map" && a.Kind != AssetKindScene {
				t.Fatalf("legacy map upload was not normalized to scene raster: %q", a.Kind)
			}
			prepared[kind] = a
			name := "0_0_0.png"
			if kind == "map" {
				name = "image.png"
			}
			if kind == "token" {
				name = "token.png"
			}
			if kind == "avatar" {
				name = "avatar.png"
			}
			f, err := os.Open(filepath.Join(root, "assets", a.ID, name))
			if err != nil {
				t.Fatal(err)
			}
			got, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			if got.Bounds() != want.Bounds() {
				t.Fatal("small image was resized")
			}
			for y := 0; y < 16; y++ {
				for x := 0; x < 32; x++ {
					if color.NRGBAModel.Convert(got.At(x, y)) != color.NRGBAModel.Convert(want.At(x, y)) {
						t.Fatalf("alpha/pixel changed at %d,%d", x, y)
					}
				}
			}
		})
	}
	if prepared["map"].SourceID != prepared["token"].SourceID || prepared["map"].ID == prepared["token"].ID {
		t.Fatal("source and prepared representation identities were not separated")
	}
}

func TestAvatarPipelinePNGJPEGLargeAndNoOriginal(t *testing.T) {
	inputs := map[string][]byte{"png": testutil.PipelinePNG(t, 48, 32)}
	large := image.NewGray(image.Rect(0, 0, 5000, 4000))
	var jpegBody bytes.Buffer
	if err := jpeg.Encode(&jpegBody, large, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	inputs["large-jpeg"] = jpegBody.Bytes()
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			asset, err := Prepare(root, input, AssetKindAvatar)
			if err != nil {
				t.Fatal(err)
			}
			if asset.Kind != AssetKindAvatar || asset.RenderMode != RenderModeBitmap || asset.MimeType != "image/png" {
				t.Fatalf("unexpected avatar metadata: %#v", asset)
			}
			path := filepath.Join(root, "assets", asset.ID)
			entries, err := os.ReadDir(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 2 {
				t.Fatalf("avatar representation retained extra files: %v", entries)
			}
			file, err := os.Open(filepath.Join(path, "avatar.png"))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(file)
			file.Close()
			if err != nil {
				t.Fatal(err)
			}
			if decoded.Bounds().Dx() > maxAvatarOutputSide || decoded.Bounds().Dy() > maxAvatarOutputSide {
				t.Fatalf("avatar output exceeds %d: %v", maxAvatarOutputSide, decoded.Bounds())
			}
			if _, err := os.Stat(filepath.Join(path, "original")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("avatar original was retained: %v", err)
			}
		})
	}
}

func TestRepresentationPolicyThreshold(t *testing.T) {
	for _, tc := range []struct {
		name       string
		width      int
		height     int
		mode       string
		decodedMiB int64
	}{
		{"512 square", 512, 512, RenderModeBitmap, 1},
		{"1024 square", 1024, 1024, RenderModeBitmap, 4},
		{"2048 square", 2048, 2048, RenderModeTiled, 16},
		{"4096 square", 4096, 4096, RenderModeTiled, 64},
		{"target battlemap", 11220, 11516, RenderModeTiled, 492},
		{"long narrow bitmap", 8192, 128, RenderModeBitmap, 4},
		{"long narrow dimension guard", 9000, 128, RenderModeTiled, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := RepresentationPolicy(RasterMetadata{Width: tc.width, Height: tc.height})
			if plan.Mode != tc.mode || plan.PixelCount != int64(tc.width)*int64(tc.height) || plan.EstimatedDecodedBytes/(1<<20) != tc.decodedMiB {
				t.Fatalf("policy(%dx%d) = %#v, want mode=%s decoded=%d MiB", tc.width, tc.height, plan, tc.mode, tc.decodedMiB)
			}
		})
	}
}

func TestRepresentationIdentityIncludesRoleModeAndVersion(t *testing.T) {
	const source = "source-hash"
	base := RepresentationID(source, AssetKindScene, RepresentationVersion, RenderModeBitmap)
	for name, candidate := range map[string]string{
		"role":    RepresentationID(source, AssetKindToken, RepresentationVersion, RenderModeBitmap),
		"mode":    RepresentationID(source, AssetKindScene, RepresentationVersion, RenderModeTiled),
		"version": RepresentationID(source, AssetKindScene, RepresentationVersion+"-next", RenderModeBitmap),
	} {
		if candidate == base {
			t.Fatalf("%s did not change immutable representation ID", name)
		}
	}
}

func TestPreparedRepresentationIsReusedForSameSource(t *testing.T) {
	root := t.TempDir()
	input := testutil.PipelinePNG(t, 128, 96)
	workerCalls := 0
	ImageWorkerObserver = func(*exec.Cmd) func() {
		workerCalls++
		return nil
	}
	defer func() { ImageWorkerObserver = nil }()
	first, err := Prepare(root, input, AssetKindScene)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Prepare(root, input, AssetKindScene)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || first.SourceID != second.SourceID || workerCalls != 1 {
		t.Fatalf("prepared representation was duplicated: first=%#v second=%#v workers=%d", first, second, workerCalls)
	}
}

func TestStreamingPipelineFailureCleanup(t *testing.T) {
	data := testutil.PipelinePNG(t, 64, 64)
	t.Run("missing worker", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("ATLAS_VIPS", filepath.Join(root, "missing-vips.exe"))
		if _, err := Prepare(root, data, "map"); !errors.Is(err, ErrVipsMissing) {
			t.Fatalf("missing worker: %v", err)
		}
		testutil.AssertNoPartialAssets(t, root)
	})
	t.Run("truncated input", func(t *testing.T) {
		root := t.TempDir()
		if _, err := Prepare(root, data[:50], "map"); err == nil {
			t.Fatal("truncated PNG accepted")
		}
		testutil.AssertNoPartialAssets(t, root)
	})
	t.Run("cancel running worker", func(t *testing.T) {
		root := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		observed := false
		ImageWorkerObserver = func(cmd *exec.Cmd) func() { cancel(); return func() { observed = cmd.ProcessState != nil } }
		defer func() { ImageWorkerObserver = nil }()
		if _, err := prepareReader(ctx, root, bytes.NewReader(data), "map"); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
		if !observed {
			t.Fatal("worker not reaped")
		}
		testutil.AssertNoPartialAssets(t, root)
	})
}

func TestUploadSizeLimits(t *testing.T) {
	if UploadLimit != 256<<20 {
		t.Fatalf("upload limit = %d, want 256 MiB", UploadLimit)
	}
	for _, tc := range []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{"above old limit", 65 << 20, false},
		{"at new limit", 256 << 20, false},
		{"above new limit", (256 << 20) + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateUploadSize(tc.size)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateUploadSize(%d) = %v, wantErr=%v", tc.size, err, tc.wantErr)
			}
		})
	}
}

func TestAvatarInputLimitsBeforeWorker(t *testing.T) {
	if AvatarUploadLimit != 10<<20 || maxAvatarPixels != 25_000_000 || maxAvatarSide != 8192 || maxAvatarOutputSide != 512 {
		t.Fatal("avatar limits diverged from A5")
	}
	if validateUploadSizeForKind(AssetKindAvatar, AvatarUploadLimit) != nil || !errors.Is(validateUploadSizeForKind(AssetKindAvatar, AvatarUploadLimit+1), errAvatarUploadSize) {
		t.Fatal("avatar byte limit is not inclusive")
	}
	for _, size := range [][2]uint32{{8193, 1}, {5001, 5000}} {
		root := t.TempDir()
		data := testutil.PipelinePNG(t, 2, 2)
		binary.BigEndian.PutUint32(data[16:20], size[0])
		binary.BigEndian.PutUint32(data[20:24], size[1])
		binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
		if _, err := Prepare(root, data, AssetKindAvatar); err == nil {
			t.Fatalf("avatar dimensions %dx%d accepted", size[0], size[1])
		}
		testutil.AssertNoPartialAssets(t, root)
	}
}

func TestAvatarPipelineCancellationCleanup(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	observed := false
	ImageWorkerObserver = func(cmd *exec.Cmd) func() { cancel(); return func() { observed = cmd.ProcessState != nil } }
	defer func() { ImageWorkerObserver = nil }()
	if _, err := prepareReader(ctx, root, bytes.NewReader(testutil.PipelinePNG(t, 64, 64)), AssetKindAvatar); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel avatar: %v", err)
	}
	if !observed {
		t.Fatal("avatar worker was not reaped")
	}
	testutil.AssertNoPartialAssets(t, root)
}

func TestMapDimensionLimitsIncludeLargeBattlemapCornerCase(t *testing.T) {
	if got := int64(11220) * 11516; got != 129_209_520 {
		t.Fatalf("corner-case pixel count changed: %d", got)
	}
	for _, tc := range []struct {
		name    string
		w, h    int
		wantErr bool
	}{
		{"hubble-sized map", 11220, 11516, false},
		{"exactly 150 MP", 15000, 10000, false},
		{"above 150 MP", 15001, 10000, true},
		{"side over limit", 32769, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateImageDimensions("map", tc.w, tc.h)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateImageDimensions(map, %d, %d) = %v, wantErr=%v", tc.w, tc.h, err, tc.wantErr)
			}
		})
	}
}

func TestStreamingPipelineKeepsMapLimitsBeforeWorker(t *testing.T) {
	for _, size := range [][2]uint32{{15001, 10000}, {32769, 1}} {
		root := t.TempDir()
		data := testutil.PipelinePNG(t, 2, 2)
		binary.BigEndian.PutUint32(data[16:20], size[0])
		binary.BigEndian.PutUint32(data[20:24], size[1])
		binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
		if _, err := Prepare(root, data, "map"); err == nil {
			t.Fatal("map limit exceeded")
		}
		testutil.AssertNoPartialAssets(t, root)
	}
}

func TestFrontendUploadLimitMatchesBackend(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("web", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	const frontendLimit = "const UPLOAD_LIMIT_BYTES=256*1024*1024;"
	if !strings.Contains(string(b), frontendLimit) {
		t.Fatalf("frontend upload limit does not match backend %d bytes", UploadLimit)
	}
}
