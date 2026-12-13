package raster

import (
	"context"
	"path/filepath"
	"strconv"
)

func IsCharacterArtworkAsset(asset Asset) bool {
	return asset.ID != "" && (asset.Kind == AssetKindAvatar || asset.Kind == AssetKindToken || UniversalMedia(asset))
}

const (
	AssetKindScene     = "scene"
	assetKindLegacyMap = "map"
	AssetKindToken     = "token"
	AssetKindAvatar    = "avatar"
	RenderModeBitmap   = "bitmap"
	RenderModeTiled    = "tiled"
)

func CanonicalAssetKind(kind string) (string, bool) {
	switch kind {
	case AssetKindScene, assetKindLegacyMap:
		return AssetKindScene, true
	case AssetKindToken:
		return AssetKindToken, true
	case AssetKindAvatar:
		return AssetKindAvatar, true
	default:
		return "", false
	}
}

func IsSceneRasterKind(kind string) bool {
	return kind == AssetKindScene || kind == assetKindLegacyMap
}

type Asset struct {
	ID                    string           `json:"id"`
	SourceID              string           `json:"sourceId"`
	RepresentationVersion string           `json:"representationVersion"`
	Filename              string           `json:"filename,omitempty"`
	MimeType              string           `json:"mimeType,omitempty"`
	Width                 int              `json:"width"`
	Height                int              `json:"height"`
	Size                  int64            `json:"size,omitempty"`
	Levels                int              `json:"levels"`
	Kind                  string           `json:"kind"`
	RenderMode            string           `json:"renderMode"`
	TilePresence          string           `json:"tilePresence,omitempty"`
	Provenance            *AssetProvenance `json:"provenance,omitempty"`
	RetentionPolicy       string           `json:"retentionPolicy"`
	CreatedAt             int64            `json:"createdAt,omitempty"`
	OrphanSince           *int64           `json:"orphanSince,omitempty"`
}

const (
	AssetKeep        = "keep"
	AssetReclaimable = "reclaimable"
)

// Transform is the shared world-space representation used by visual elements
// and by token helpers. It deliberately contains no renderer-specific state.
type Transform struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
	Rotation float64 `json:"rotation"`
}

func (asset Asset) ProvenanceSourceID() string {
	if asset.Provenance == nil {
		return ""
	}
	return asset.Provenance.SourceAssetID
}

func UniversalMedia(a Asset) bool {
	return a.RepresentationVersion == UniversalRepresentationVersion && IsSceneRasterKind(a.Kind)
}

func MediaPyramidLevels(w, h int) int {
	levels := 1
	for w > 512 || h > 512 {
		w = (w + 1) / 2
		h = (h + 1) / 2
		levels++
	}
	return levels
}

func GenerateMediaThumbnail(ctx context.Context, tool, stage, original, name string, side int) error {
	return RunVips(ctx, tool, stage, "thumbnail", original, filepath.Join(stage, name)+"[compression=6,keep=none]", strconv.Itoa(side), "--height="+strconv.Itoa(side), "--size=down", "--no-rotate", "--fail-on=error")
}
