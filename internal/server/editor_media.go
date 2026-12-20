package server

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"planar/internal/library"
)

func mediaDirs(c CampaignMedia) map[string]bool {
	dirs := make(map[string]bool, len(c.Directories))
	for _, d := range c.Directories {
		dirs[d] = true
	}
	return dirs
}

// Resolve a mixed selection once, then rewrite each descendant at most once.
// Copies create catalog links, never additional raster files.
func transferMedia(c CampaignMedia, req mediaOperation) (CampaignMedia, map[string]string, error) {
	n, err := newMediaNamespace(c)
	if err != nil {
		return c, nil, err
	}
	remove, copying := req.Type == "remove", req.Type == "duplicate"
	if len(req.Paths) == 0 || len(req.Paths) > maxMediaBatch || !remove && !n.hasDir(req.Target) {
		return c, nil, errors.New("Проверьте выбор и папку назначения")
	}
	roots := map[string]bool{}
	for _, p := range req.Paths {
		if p == "" || (!n.hasDir(p) && c.Files[p].AssetID == "") {
			return c, nil, errors.New("Элемент медиатеки больше недоступен")
		}
		roots[p] = true
	}
	targets := map[string]string{}
	suffix := map[string]int{}
	unique := func(p string, dir bool) string {
		candidate := p
		ext := ""
		if !dir {
			ext = path.Ext(p)
		}
		base := strings.TrimSuffix(p, ext)
		key := library.Key(p)
		for n.dirs[library.Key(candidate)] != "" || n.files[library.Key(candidate)] != "" {
			suffix[key] = max(2, suffix[key]+1)
			candidate = fmt.Sprintf("%s (%d)%s", base, suffix[key], ext)
		}
		if dir {
			n.dirs[library.Key(candidate)] = candidate
		} else {
			n.files[library.Key(candidate)] = candidate
		}
		return candidate
	}
	dirs := mediaDirs(c)
	for _, p := range req.Paths {
		if _, ok := targets[p]; ok {
			continue
		}
		nested := false
		for parent := mediaParent(p); parent != ""; parent = mediaParent(parent) {
			if roots[parent] {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		dir := n.hasDir(p)
		if !remove {
			if dir && mediaUnder(req.Target, p) {
				return c, nil, errors.New("Нельзя поместить папку внутрь себя")
			}
			if !copying && mediaParent(p) == req.Target {
				continue
			}
			targets[p] = unique(mediaJoin(req.Target, path.Base(p)), dir)
		} else {
			targets[p] = ""
		}
		if parent := mediaParent(p); !copying && parent != "" {
			dirs[parent] = true
		}
	}
	if len(targets) == 0 {
		return c, nil, errors.New("Выберите другую папку назначения")
	}
	rootOf := func(p string) string {
		for d := p; d != ""; d = mediaParent(d) {
			if _, ok := targets[d]; ok {
				return d
			}
		}
		return ""
	}
	next := cloneCampaignMedia(c)
	for _, d := range c.Directories {
		if root := rootOf(d); root != "" {
			if !copying {
				delete(dirs, d)
			}
			if !remove {
				dirs[targets[root]+d[len(root):]] = true
			}
		}
	}
	now := time.Now().Unix()
	for p, entry := range c.Files {
		root := rootOf(p)
		if root == "" {
			continue
		}
		if !copying {
			delete(next.Files, p)
		}
		if remove {
			// Deleting a folder returns its contents to the root. Explicitly
			// deleting a file removes only the selected link.
			if root != p {
				next.Files[unique(path.Base(p), false)] = entry
			}
			continue
		}
		if copying {
			entry.AddedAt = now
		}
		next.Files[targets[root]+p[len(root):]] = entry
	}
	next.Directories = slices.Sorted(maps.Keys(dirs))
	if _, err := newMediaNamespace(next); err != nil {
		return c, nil, err
	}
	return next, targets, nil
}

func (ss *Session) recordMediaEdit(sc *Scene, author string, next CampaignMedia) error {
	old := ss.MediaLibrary
	b := ss.editBuilder(sc, author, Command{Type: "mediaLibrary"}, "", "", sc.Revision)
	editMap(b, "mediaFolder", mediaDirs(old), mediaDirs(next))
	editMap(b, "mediaLink", old.Files, next.Files)
	// Only the last removed reference needs a history pin.
	removed := map[string]bool{}
	for p, f := range old.Files {
		if next.Files[p].AssetID != f.AssetID {
			removed[f.AssetID] = true
		}
	}
	for _, f := range next.Files {
		delete(removed, f.AssetID)
	}
	return ss.recordEdit(b, "", slices.Sorted(maps.Keys(removed))...)
}

func (ss *Session) applyMediaEdit(scene string, actual []stateChange, now time.Time) (func(), error) {
	old, assets := ss.MediaLibrary, ss.Assets
	next := cloneCampaignMedia(old)
	dirs := mediaDirs(old)
	for _, x := range actual {
		if x.Key.SceneID != scene {
			return nil, errEditConflict
		}
		var err error
		switch x.Key.Entity {
		case "mediaLink":
			err = editApply(next.Files, x)
		case "mediaFolder":
			err = editApply(dirs, x)
		default:
			return nil, errEditConflict
		}
		if err != nil {
			return nil, errEditConflict
		}
	}
	next.Directories = slices.Sorted(maps.Keys(dirs))
	next.Revision++
	ss.MediaLibrary = next
	if err := validateCampaignMedia(ss); err != nil {
		ss.MediaLibrary = old
		return nil, errEditConflict
	}
	ss.Assets = maps.Clone(assets)
	refreshAssetOrphans(ss, now)
	return func() { ss.MediaLibrary, ss.Assets = old, assets }, nil
}
