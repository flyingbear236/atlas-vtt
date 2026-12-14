package portable

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/raster"
)

const MaxMediaBytes int64 = 512 << 20

const MaxTOMLBytes int64 = 128 << 20

type ExportPlan struct {
	MediaFiles  []string
	Directories []string
}

// mediaSourcePath is the immutable processed PNG, not the originally uploaded
// filename. Extension conversion is performed before writing a ZIP entry.
func MediaSourcePath(root string, asset raster.Asset) (string, error) {
	if !raster.IsCharacterArtworkAsset(asset) {
		return "", fmt.Errorf("asset %q is unavailable or is not artwork", asset.ID)
	}
	file := "avatar.png"
	if raster.UniversalMedia(asset) {
		file = "original"
	}
	if asset.Kind == raster.AssetKindToken {
		file = "token.png"
	}
	return mediaAssetPath(root, asset.ID, file)
}

func SceneMediaSourcePath(root string, asset raster.Asset) (string, error) {
	if !raster.IsSceneRasterKind(asset.Kind) {
		return "", fmt.Errorf("asset %q is unavailable or is not scene media", asset.ID)
	}
	return mediaAssetPath(root, asset.ID, "original")
}

func mediaAssetPath(root, id, file string) (string, error) {
	if err := defs.ValidateID(id); err != nil {
		return "", err
	}
	if id == "." || id == ".." || strings.ContainsAny(id, "/\\:") {
		return "", fmt.Errorf("unsafe asset ID %q", id)
	}
	return filepath.Join(root, "assets", id, file), nil
}

// writePortableMedia validates source bytes and encodes the requested image
// format; it never labels PNG bytes with a different extension.
func WritePortableMedia(ctx context.Context, dst io.Writer, root, logicalPath string, asset raster.Asset) error {
	source, err := MediaSourcePath(root, asset)
	if err != nil {
		return err
	}
	file, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("%s: %w", logicalPath, err)
	}
	defer file.Close()
	if raster.UniversalMedia(asset) {
		ext := strings.ToLower(path.Ext(logicalPath))
		same := ext == ".png" && asset.MimeType == "image/png" || (ext == ".jpg" || ext == ".jpeg") && asset.MimeType == "image/jpeg" || ext == ".webp" && asset.MimeType == "image/webp"
		if same {
			_, err = io.Copy(dst, raster.NewContextReader(ctx, file))
			return err
		}
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" {
			return fmt.Errorf("unsupported media path %q", logicalPath)
		}
		tool, e := raster.FindVips()
		if e != nil {
			return e
		}
		tmp, e := os.MkdirTemp("", "atlas-export-media-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		// Convert using the same sequential, disk-backed pipeline. Never decode a
		// full map into Go memory merely to export it under another extension.
		out := filepath.Join(tmp, "image"+ext)
		if e = raster.RunVips(ctx, tool, tmp, "copy", source+"[access=sequential,fail-on=error]", out); e != nil {
			return e
		}
		converted, e := os.Open(out)
		if e != nil {
			return e
		}
		defer converted.Close()
		_, e = io.Copy(dst, raster.NewContextReader(ctx, converted))
		return e
	}
	var sig [8]byte
	if _, err := io.ReadFull(file, sig[:]); err != nil || !bytes.Equal(sig[:], []byte("\x89PNG\r\n\x1a\n")) {
		return fmt.Errorf("%s: stored asset is not PNG", logicalPath)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	switch strings.ToLower(path.Ext(logicalPath)) {
	case ".png":
		_, err = io.Copy(dst, file)
	case ".jpg", ".jpeg":
		img, decodeErr := png.Decode(file)
		if decodeErr != nil {
			return fmt.Errorf("%s: %w", logicalPath, decodeErr)
		}
		err = jpeg.Encode(dst, img, &jpeg.Options{Quality: 92})
	case ".webp":
		// WebP encoding is not in the Go standard library. Use the same
		// bounded libvips subprocess already required by image uploads.
		tool, lookupErr := raster.FindVips()
		if lookupErr != nil {
			return lookupErr
		}
		tmp, tmpErr := os.MkdirTemp("", "atlas-export-webp-")
		if tmpErr != nil {
			return tmpErr
		}
		defer os.RemoveAll(tmp)
		out := filepath.Join(tmp, "image.webp")
		if err = raster.RunVips(ctx, tool, tmp, "copy", source, out); err != nil {
			return err
		}
		converted, openErr := os.Open(out)
		if openErr != nil {
			return openErr
		}
		defer converted.Close()
		var header [12]byte
		if _, err = io.ReadFull(converted, header[:]); err != nil || string(header[:4]) != "RIFF" || string(header[8:]) != "WEBP" {
			return fmt.Errorf("%s: WebP conversion failed", logicalPath)
		}
		if _, err = converted.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_, err = io.Copy(dst, converted)
	default:
		err = fmt.Errorf("unsupported media path %q", logicalPath)
	}
	return err
}
