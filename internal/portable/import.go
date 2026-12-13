package portable

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"planar/internal/raster"
)

// Portable imports are prepared from a bounded archive, independently of the
// live session. Preview and apply use exactly the same candidate builder.
type ImportOptions struct {
	Mode          string            `json:"mode"` // replace or selected
	SelectedFiles []string          `json:"selectedFiles,omitempty"`
	Characters    map[string]string `json:"characters,omitempty"` // existing ID: replace or skip
	Media         map[string]string `json:"media,omitempty"`      // conflicting path: replace or keep
	Unknown       map[string]string `json:"unknown,omitempty"`    // unknown TOML collision: keep or replace
	SkipObstacles bool              `json:"skipObstacles,omitempty"`
}

const MaxImportImage uint64 = 32 << 20

func OptionsDigest(opts ImportOptions) string {
	// Bind the preview to normalized user decisions, not map iteration order.
	if opts.Mode == "replace" {
		opts.SelectedFiles = nil
	} else {
		opts.SelectedFiles = append([]string(nil), opts.SelectedFiles...)
		slices.Sort(opts.SelectedFiles)
	}
	if opts.Characters == nil {
		opts.Characters = map[string]string{}
	}
	if opts.Media == nil {
		opts.Media = map[string]string{}
	}
	if opts.Unknown == nil {
		opts.Unknown = map[string]string{}
	}
	data, _ := json.Marshal(opts)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func ReadImportEntry(f *zip.File, limit int) ([]byte, error) {
	r, e := f.Open()
	if e != nil {
		return nil, e
	}
	defer r.Close()
	data, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if e != nil {
		return nil, e
	}
	if len(data) > limit {
		return nil, fmt.Errorf("archive entry %q exceeds limit", f.Name)
	}
	return data, nil
}

func EqualImportedMedia(ctx context.Context, root string, f *zip.File, asset raster.Asset) bool {
	if !raster.IsCharacterArtworkAsset(asset) {
		return false
	}
	r, e := f.Open()
	if e != nil {
		return false
	}
	defer r.Close()
	incoming := sha256.New()
	if _, e = io.Copy(incoming, io.LimitReader(r, int64(MaxImportImage)+1)); e != nil {
		return false
	}
	existing := sha256.New()
	if e = WritePortableMedia(ctx, existing, root, f.Name, asset); e != nil {
		return false
	}
	return bytes.Equal(incoming.Sum(nil), existing.Sum(nil))
}
