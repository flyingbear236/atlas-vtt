package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"planar/internal/identity"
	"planar/internal/raster"
)

// Keep the authored TOML exactly, including comments. JSON metadata points
// to it by stable path instead of embedding another copy of the source.
func (w *snapshotWriter) sources(k rowKey, body []byte) error {
	if k.kind == "toml" {
		var source string
		if err := json.Unmarshal(body, &source); err != nil {
			return err
		}
		return w.data("rules/extra/"+snapshotID(k.id)+".toml", []byte(source))
	}
	var fields snapshotFields
	if err := json.Unmarshal(body, &fields); err != nil {
		return err
	}
	extract := func(f snapshotFields, path string) error {
		if f["source"] == nil {
			return nil
		}
		var source string
		if err := json.Unmarshal(f["source"], &source); err != nil {
			return err
		}
		if err := w.data(path, []byte(source)); err != nil {
			return err
		}
		delete(f, "source")
		f["sourceFile"], _ = json.Marshal(path)
		return nil
	}
	if k.kind == "source" {
		if err := extract(fields, "characters/"+snapshotID(k.id)+".toml"); err != nil {
			return err
		}
	} else {
		var rules struct {
			Media    map[string]string
			Registry struct {
				Presets map[string]struct{ AvatarAssetID string }
			}
			Files map[string]snapshotFields
		}
		if err := json.Unmarshal(body, &rules); err != nil {
			return err
		}
		for _, id := range rules.Media {
			w.require(id)
		}
		for _, p := range rules.Registry.Presets {
			w.require(p.AvatarAssetID)
		}
		for _, name := range slices.Sorted(maps.Keys(rules.Files)) {
			if err := extract(rules.Files[name], "rules/files/"+snapshotID(name)+".toml"); err != nil {
				return err
			}
		}
		if len(rules.Files) > 0 {
			files, err := json.Marshal(rules.Files)
			if err != nil {
				return err
			}
			fields["files"] = files
		}
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return w.data(snapshotPath(k), data)
}

func (w *snapshotWriter) require(id string) {
	if id != "" {
		w.required[id] = true
	}
}

func (w *snapshotWriter) references(k rowKey, body []byte) error {
	switch k.kind {
	case campaignRow, sceneRow:
		var card struct{ Cover string }
		if err := json.Unmarshal(body, &card); err != nil {
			return err
		}
		if !coverPreset(card.Cover, k.kind == sceneRow) {
			w.require(card.Cover)
		}
	case "asset":
		var a raster.Asset
		if err := json.Unmarshal(body, &a); err != nil {
			return err
		}
		if a.ID != k.id || !identity.ValidHex(a.ID, sha256.Size) {
			return errors.New("invalid snapshot asset")
		}
		w.assets[a.ID] = a
		if w.manifest.Mode != SnapshotTemplate || a.RetentionPolicy == raster.AssetKeep {
			w.require(a.ID)
		}
	case "media":
		var m CampaignMedia
		if err := json.Unmarshal(body, &m); err != nil {
			return err
		}
		for _, file := range m.Files {
			w.require(file.AssetID)
		}
	case "itemArtwork", "effectArtwork":
		var id string
		if err := json.Unmarshal(body, &id); err != nil {
			return err
		}
		w.require(id)
	case "element":
		var e SceneElement
		if err := json.Unmarshal(body, &e); err != nil {
			return err
		}
		w.require(e.AssetID)
		for _, id := range objectMediaIDs(e.Interaction) {
			w.require(id)
		}
	case "editor":
		var e struct{ Files []string }
		if err := json.Unmarshal(body, &e); err != nil {
			return err
		}
		for _, id := range e.Files {
			w.require(id)
		}
	case "token", "character":
		var ref struct{ Asset, AvatarAssetID, PortraitAssetID string }
		if err := json.Unmarshal(body, &ref); err != nil {
			return err
		}
		w.require(ref.Asset)
		w.require(ref.AvatarAssetID)
		w.require(ref.PortraitAssetID)
	}
	return nil
}

func (w *snapshotWriter) media(root string) error {
	if len(w.required) == 0 {
		return nil
	}
	// A derived raster may itself have a derived source. Check the entire
	// chain once per asset, including missing registrations and cycles.
	done := map[string]bool{}
	for id := range w.required {
		var chain []string
		for id != "" && !done[id] {
			a, ok := w.assets[id]
			if !ok {
				return fmt.Errorf("unregistered snapshot asset %q", id)
			}
			if len(chain) >= len(w.assets) {
				return errors.New("cyclic snapshot asset provenance")
			}
			chain = append(chain, id)
			id = a.ProvenanceSourceID()
		}
		for _, id := range chain {
			done[id] = true
		}
	}
	dir, err := os.OpenRoot(filepath.Join(root, "assets"))
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, id := range slices.Sorted(maps.Keys(done)) {
		if err := w.asset(dir, w.assets[id]); err != nil {
			return fmt.Errorf("snapshot asset %s: %w", id, err)
		}
	}
	return nil
}

func (w *snapshotWriter) asset(dir *os.Root, a raster.Asset) error {
	name := "original"
	switch a.Kind {
	case raster.AssetKindAvatar:
		// Avatar upload intentionally deletes the unprocessed original.
		name = "avatar.png"
	case raster.AssetKindToken:
		if _, err := dir.Lstat(filepath.Join(a.ID, name)); errors.Is(err, os.ErrNotExist) && a.RepresentationVersion == "legacy" {
			name = "token.png"
		}
	default:
		if !raster.IsSceneRasterKind(a.Kind) {
			return errors.New("unknown media kind")
		}
	}
	part := filepath.Join(a.ID, name)
	info, err := dir.Lstat(part)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("missing or non-regular media")
	}
	if info.Size() > w.mediaLeft {
		return errSnapshotLimit
	}
	src, err := dir.Open(part)
	if err != nil {
		return err
	}
	defer src.Close()
	base := "media/" + snapshotID(a.ID) + "/"
	metadata, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err = w.data(base+"asset.json", metadata); err != nil {
		return err
	}
	err = w.entry(base+name, &w.mediaLeft, func(dst io.Writer) error {
		if w.mediaBuffer == nil {
			w.mediaBuffer = make([]byte, 64<<10)
		}
		_, err := io.CopyBuffer(dst, raster.NewContextReader(w.ctx, src), w.mediaBuffer)
		return err
	})
	if err != nil {
		return err
	}
	file := w.manifest.Files[len(w.manifest.Files)-1]
	if file.Bytes != info.Size() || name == "original" && identity.ValidHex(a.SourceID, sha256.Size) && file.SHA256 != a.SourceID {
		return errors.New("media differs from registered source")
	}
	return nil
}
