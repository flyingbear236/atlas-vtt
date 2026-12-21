package server

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"unicode/utf8"

	"planar/internal/portable"
	"planar/internal/raster"
)

var errInvalidSnapshot = errors.New("invalid campaign ZIP")

type snapshotReader struct {
	ctx     context.Context
	m       snapshotManifest
	files   map[string]*zip.File
	rows    []rowKey
	media   map[string]raster.Asset
	payload map[string]*zip.File
	history map[string]json.RawMessage
}

// ZIP paths are schema keys only. Never extract a name from the ZIP to disk.
func openSnapshot(ctx context.Context, src io.ReaderAt, size int64) (*snapshotReader, error) {
	z, err := zip.NewReader(src, size)
	if err != nil || len(z.File) > snapshotFileLimit {
		return nil, errInvalidSnapshot
	}
	a := &snapshotReader{ctx: ctx, files: map[string]*zip.File{}, media: map[string]raster.Asset{}, payload: map[string]*zip.File{}, history: map[string]json.RawMessage{}}
	for _, f := range z.File {
		if !fs.ValidPath(f.Name) || strings.ContainsAny(f.Name, "\\\x00") || len(f.Name) > 1024 || !f.Mode().IsRegular() || a.files[f.Name] != nil {
			return nil, errInvalidSnapshot
		}
		a.files[f.Name] = f
	}
	const manifestLimit = 32 << 20
	if f := a.files["manifest.json"]; f == nil || f.UncompressedSize64 > manifestLimit {
		return nil, errInvalidSnapshot
	}
	raw, err := a.take("manifest.json")
	m := &a.m
	if err != nil || json.Unmarshal(raw, m) != nil || m.Format != "atlas.campaign" || m.Version != campaignSnapshotVersion || m.CampaignID == "" || m.Profile != snapshotPrivate || m.PlayerLinks != "explicit-remap" || len(m.Files) != len(a.files) {
		return nil, errInvalidSnapshot
	}
	kinds, err := m.Mode.rowKinds()
	if err != nil {
		return nil, errInvalidSnapshot
	}
	allowed := map[string]bool{"change": m.Mode == SnapshotArchive}
	for _, kind := range strings.Split(strings.Trim(kinds, "'"), "','") {
		allowed[kind] = true
	}
	delete(allowed, "asset") // Media is reconstructed from verified payloads only.
	for _, required := range []string{"campaign.json", "rules/rules.json", "media.json", "rules/directories.json"} {
		if a.files[required] == nil {
			return nil, errInvalidSnapshot
		}
	}
	seen := map[string]bool{}
	data, media, state := int64(snapshotDataLimit-len(raw)), int64(portable.MaxMediaBytes), int64(maxWriteBytes)
	buf := make([]byte, 64<<10)
	for _, part := range m.Files {
		f := a.files[part.Path]
		if f == nil || seen[f.Name] || part.Bytes < 0 || uint64(part.Bytes) != f.UncompressedSize64 {
			return nil, errInvalidSnapshot
		}
		seen[f.Name] = true
		if strings.HasPrefix(f.Name, "media/") && !strings.HasSuffix(f.Name, "/asset.json") {
			media -= part.Bytes
		} else {
			data -= part.Bytes
			if !strings.HasPrefix(f.Name, "fog/") {
				state -= part.Bytes
			}
		}
		if data < 0 || media < 0 || state < 0 {
			return nil, errSnapshotLimit
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		n, err := io.CopyBuffer(h, raster.NewContextReader(ctx, io.LimitReader(r, part.Bytes+1)), buf)
		r.Close()
		if err != nil || n != part.Bytes || hex.EncodeToString(h.Sum(nil)) != part.SHA256 {
			return nil, errInvalidSnapshot
		}
	}
	for path := range a.files {
		switch {
		case strings.HasPrefix(path, "media/id-"):
			if strings.HasSuffix(path, "/asset.json") {
				if err := a.addMedia(path); err != nil {
					return nil, err
				}
			}
			continue
		case strings.HasPrefix(path, "fog/"), strings.HasPrefix(path, "effects/"), strings.HasPrefix(path, "rules/files/"), strings.HasPrefix(path, "characters/"):
			continue
		}
		k := a.key(path)
		if !allowed[k.kind] || rowPath(k) != path || !validSnapshotKey(k) {
			return nil, errInvalidSnapshot
		}
		a.rows = append(a.rows, k)
	}
	slices.SortFunc(a.rows, func(x, y rowKey) int {
		return cmp.Or(cmp.Compare(x.kind, y.kind), cmp.Compare(x.scene, y.scene), cmp.Compare(x.floor, y.floor), cmp.Compare(x.id, y.id))
	})
	return a, nil
}

func (a *snapshotReader) take(path string) ([]byte, error) {
	f := a.files[path]
	if f == nil {
		return nil, errInvalidSnapshot
	}
	delete(a.files, path)
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(raster.NewContextReader(a.ctx, io.LimitReader(r, int64(f.UncompressedSize64)+1)))
}

func validSnapshotKey(k rowKey) bool {
	var scene, floor, item bool
	switch k.kind {
	case sceneRow, "initiative", "preparations", "maneuver", "areas", "behavior":
		scene = true
	case floorRow:
		scene, floor = true, true
	case "segment", "node":
		scene, floor, item = true, true, true
	case "layer", "element", "token", "transition", "npcActor", "npcZone", "order":
		scene, item = true, true
	case campaignRow, "rules", "media", "lobbyAppearance", "bestiary", "directories", "rollOrder", "battle":
	default:
		item = true
	}
	return (k.scene != "") == scene && (k.floor != "") == floor && (k.id != "") == item
}

func rowPath(k rowKey) string {
	if k.kind == "toml" {
		return "rules/extra/" + snapshotID(k.id) + ".toml"
	}
	return snapshotPath(k)
}

func (a *snapshotReader) key(path string) rowKey {
	decode := func(s string) string {
		if id, ok := strings.CutPrefix(s, "id-"); ok {
			return id
		}
		return a.m.IDs[s]
	}
	if path == "campaign.json" {
		return rowKey{kind: campaignRow}
	}
	if p, ok := strings.CutPrefix(path, "rules/extra/"); ok {
		return rowKey{kind: "toml", id: decode(strings.TrimSuffix(p, ".toml"))}
	}
	parts := strings.Split(strings.TrimSuffix(path, ".json"), "/")
	var k rowKey
	if len(parts) >= 3 && parts[0] == "scenes" {
		k.scene = decode(parts[1])
		parts = parts[2:]
	}
	if len(parts) >= 3 && parts[0] == "floors" {
		k.floor = decode(parts[1])
		parts = parts[2:]
	}
	switch parts[0] {
	case "scene":
		k.kind = sceneRow
		return k
	case "floor":
		k.kind = floorRow
		return k
	case "history", "rules", "geometry", "npc":
		if len(parts) > 1 {
			parts = parts[1:]
		}
	}
	k.kind = parts[0]
	if len(parts) == 2 {
		k.id = decode(parts[1])
	}
	return k
}

func (a *snapshotReader) body(k rowKey) ([]byte, error) {
	data, err := a.take(rowPath(k))
	if err != nil {
		return nil, err
	}
	switch k.kind {
	case "toml":
		if !utf8.Valid(data) {
			return nil, errInvalidSnapshot
		}
		return json.Marshal(string(data))
	case "rules", "source", "character":
		var fields snapshotFields
		if json.Unmarshal(data, &fields) != nil || fields == nil {
			return nil, errInvalidSnapshot
		}
		restore := func(f snapshotFields, path string) error {
			var ref string
			if f["sourceFile"] == nil {
				return nil
			}
			if json.Unmarshal(f["sourceFile"], &ref) != nil || ref != path {
				return errInvalidSnapshot
			}
			text, err := a.take(path)
			if err != nil || !utf8.Valid(text) {
				return errInvalidSnapshot
			}
			f["source"], _ = json.Marshal(string(text))
			delete(f, "sourceFile")
			return nil
		}
		switch k.kind {
		case "rules":
			if raw := fields["files"]; raw != nil {
				var files map[string]snapshotFields
				if json.Unmarshal(raw, &files) != nil {
					return nil, errInvalidSnapshot
				}
				for name, file := range files {
					if err := restore(file, "rules/files/"+snapshotID(name)+".toml"); err != nil {
						return nil, err
					}
				}
				fields["files"], err = json.Marshal(files)
			}
		case "source":
			err = restore(fields, "characters/"+snapshotID(k.id)+".toml")
		case "character":
			if path := "effects/" + snapshotID(k.id) + ".json"; a.files[path] != nil {
				fields["timedEffects"], err = a.take(path)
			}
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(fields)
	}
	return (CampaignSnapshot{CampaignID: a.m.CampaignID, Mode: a.m.Mode}).project(k, data)
}

// Changes from a foreign database cannot be trusted as executable Undo
// patches. Preserve them for re-export without attaching them to local stacks.
func (a *snapshotReader) readSession() (*Session, error) {
	cid := a.m.CampaignID
	file := campaignFile{Sessions: map[string]*Session{}}
	for _, k := range a.rows {
		body, err := a.body(k)
		if err != nil {
			return nil, err
		}
		switch k.kind {
		case "battle", "battleStep", "change", "editor", "archiveRecord":
			if a.m.Mode == SnapshotArchive {
				if !json.Valid(body) {
					return nil, errInvalidSnapshot
				}
				if k.kind != "archiveRecord" {
					body, err = json.Marshal(struct {
						Path string
						Data json.RawMessage
					}{snapshotPath(k), body})
					if err != nil {
						return nil, err
					}
				}
				a.history[fmt.Sprintf("%x", sha256.Sum256(body))] = body
			}
			continue
		}
		if k.kind == sceneRow || k.kind == floorRow {
			if k.scene == "" || k.kind == floorRow && k.floor == "" {
				return nil, errInvalidSnapshot
			}
		}
		if err := decodeRow(&file, cid, k, body); err != nil {
			return nil, fmt.Errorf("%s: %w", k.kind, err)
		}
		ss := file.Sessions[cid]
		switch k.kind {
		case "action":
			e := &ss.ActionHistory[len(ss.ActionHistory)-1]
			e.Stream, e.Seq, e.Digest = e.UserID+":import", e.Revision, fmt.Sprintf("%x", sha256.Sum256(body))
		case "member":
			m := ss.Members[k.id]
			if m == nil || k.id == "" {
				return nil, errInvalidSnapshot
			}
			m.Role, m.Revoked = "player", true
		case sceneRow:
			sc := ss.Scenes[k.scene]
			sc.NPCBehavior, sc.NPCOrders, sc.Preparations, sc.Maneuver, sc.Areas = nil, nil, nil, nil, nil
			if a.m.Mode == SnapshotTemplate {
				sc.Fog = nil
				sc.Revision = 1
			}
		}
	}
	ss := file.Sessions[cid]
	if ss == nil || len(ss.Scenes) == 0 || ss.Name == "" {
		return nil, errInvalidSnapshot
	}
	ss.Assets = a.media
	return ss, nil
}
