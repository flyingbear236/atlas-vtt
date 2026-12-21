package server

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"planar/internal/portable"
	"planar/internal/raster"
)

const (
	snapshotDataLimit = 512 << 20
	snapshotFileLimit = 100000
	snapshotPrivate   = "private"
)

var (
	errSnapshotDenied = errors.New("private campaign snapshot requires GM authorization")
	errSnapshotLimit  = errors.New("campaign snapshot exceeds size limit")
)

type snapshotFile struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type snapshotManifest struct {
	Format      string            `json:"format"`
	Version     int               `json:"version"`
	CampaignID  string            `json:"campaignId"`
	Mode        SnapshotMode      `json:"mode"`
	Profile     string            `json:"profile"`
	IDs         map[string]string `json:"ids,omitempty"`
	PlayerLinks string            `json:"playerLinks"`
	History     *snapshotHistory  `json:"history,omitempty"`
	Files       []snapshotFile    `json:"files"`
}

type snapshotHistory struct {
	Actions         snapshotRange `json:"actionsByRevision"`
	Changes         snapshotRange `json:"changesByStorageCommit"`
	RollRevision    uint64        `json:"rollRevision"`
	FirstRollID     string        `json:"firstStandaloneRollId,omitempty"`
	LastRollID      string        `json:"lastStandaloneRollId,omitempty"`
	StandaloneRolls int           `json:"standaloneRolls"`
	ActionRolls     int           `json:"actionRolls"`
	MissingRolls    uint64        `json:"missingRolls"`
}

// Inclusive missing intervals. SQLite commit numbers are global, so a gap
// there need not represent a lost change to this campaign.
type snapshotRange struct {
	First uint64      `json:"first"`
	Last  uint64      `json:"last"`
	Count int         `json:"count"`
	Gaps  [][2]uint64 `json:"gaps,omitempty"`
}

func (r *snapshotRange) add(n uint64) error {
	if n <= r.Last {
		return errors.New("unordered snapshot history")
	}
	if n > r.Last+1 {
		r.Gaps = append(r.Gaps, [2]uint64{r.Last + 1, n - 1})
	}
	if r.Count == 0 {
		r.First = n
	}
	r.Last = n
	r.Count++
	return nil
}

// Server-side contract only. This is separate from the existing portable
// ruleset package and from backups. Authorize before wakeup, inside the actor
// and before exposing any bytes. Never keep a WAL read open for a downloader.
func (h *campaignHub) exportCampaignSnapshot(r *http.Request, mode SnapshotMode, profile string, dst io.Writer) error {
	cid := r.URL.Query().Get("session")
	allowed := func(ss *Session) bool {
		_, member := h.accessServer().authorizeSession(r, ss)
		return memberIsGM(member)
	}
	if profile != snapshotPrivate || !allowed(h.accessHead(cid)) {
		return errSnapshotDenied
	}
	if _, err := mode.rowKinds(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	select {
	case h.exportJobs <- struct{}{}:
	default:
		return errCampaignBusy
	}
	file, err := os.CreateTemp("", "atlas-snapshot-*.zip")
	if err != nil {
		<-h.exportJobs
		return err
	}
	cleanup := sync.OnceFunc(func() {
		file.Close()
		os.Remove(file.Name())
		<-h.exportJobs
	})
	defer cleanup()
	err = h.withSnapshot(ctx, cid, mode, allowed, func(boundary context.Context, snap CampaignSnapshot) error {
		return snap.writeArchive(boundary, h.root.root, file)
	})
	if err != nil {
		return err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if !allowed(h.accessHead(cid)) {
		return errSnapshotDenied
	}
	// A stalled destination must not keep the private file or an export
	// slot alive after cancellation. No actor, WAL or asset lease remains.
	stop := context.AfterFunc(ctx, cleanup)
	defer stop()
	_, err = io.Copy(dst, raster.NewContextReader(ctx, file))
	return err
}

type snapshotWriter struct {
	ctx                 context.Context
	zip                 *zip.Writer
	manifest            snapshotManifest
	seen                map[string]bool
	assets              map[string]raster.Asset
	required            map[string]bool
	dataLeft, mediaLeft int64
	actionRevision      uint64
	mediaBuffer         []byte
}

func (s CampaignSnapshot) writeArchive(ctx context.Context, root string, out io.Writer) error {
	w := snapshotWriter{
		ctx: ctx, zip: zip.NewWriter(out), manifest: snapshotManifest{
			Format: "atlas.campaign", Version: s.Version, CampaignID: s.CampaignID, Mode: s.Mode,
			Profile: snapshotPrivate, PlayerLinks: "explicit-remap",
		},
		seen: map[string]bool{}, assets: map[string]raster.Asset{}, required: map[string]bool{},
		dataLeft: snapshotDataLimit, mediaLeft: portable.MaxMediaBytes,
	}
	if s.Mode == SnapshotArchive {
		w.manifest.History = &snapshotHistory{}
	}
	if err := s.walk(ctx, w.row); err != nil {
		return err
	}
	// The remaining inputs are immutable fog tiles and content-addressed
	// assets. Release SQLite now, keeping only the media lease.
	if err := s.tx.Rollback(); err != nil {
		return err
	}
	if !w.seen["campaign.json"] {
		return errors.New("missing snapshot campaign")
	}
	for _, grid := range slices.Sorted(maps.Keys(s.Fog)) {
		// Encode one tile at a time, keeping even the largest allowed fog
		// sheet out of the JSON encoder's per-value buffer.
		records := s.Fog[grid]
		name := "fog/" + snapshotID(grid) + ".jsonl"
		if err := w.entry(name, &w.dataLeft, func(dst io.Writer) error {
			enc := json.NewEncoder(dst)
			for i := range records {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := enc.Encode(records[i]); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if err := w.media(root); err != nil {
		return err
	}
	if history := w.manifest.History; history != nil {
		a := &history.Actions
		if a.Last < w.actionRevision {
			a.Gaps = append(a.Gaps, [2]uint64{a.Last + 1, w.actionRevision})
		}
		// Legacy roll rows have IDs and an explicit order, but no revision
		// per event. Do not invent positions for evicted or embedded rolls.
		if have := uint64(history.StandaloneRolls + history.ActionRolls); have < history.RollRevision {
			history.MissingRolls = history.RollRevision - have
		}
	}
	data, err := json.Marshal(w.manifest)
	if err != nil {
		return err
	}
	if err = w.data("manifest.json", data); err != nil {
		return err
	}
	return w.zip.Close()
}

type snapshotBudget struct {
	remaining *int64
	dst       io.Writer
}

func (b snapshotBudget) Write(p []byte) (int, error) {
	if int64(len(p)) > *b.remaining {
		return 0, errSnapshotLimit
	}
	n, err := b.dst.Write(p)
	*b.remaining -= int64(n)
	return n, err
}

func (w *snapshotWriter) entry(name string, left *int64, stream func(io.Writer) error) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if len(w.seen) >= snapshotFileLimit {
		return errSnapshotLimit
	}
	if w.seen[name] {
		return fmt.Errorf("duplicate snapshot path %q", name)
	}
	w.seen[name] = true
	// Fixed headers, no host attributes or export timestamp. Already
	// compressed media is copied without re-encoding.
	method := uint16(zip.Deflate)
	if left == &w.mediaLeft {
		method = zip.Store
	}
	dst, err := w.zip.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		return err
	}
	hash := sha256.New()
	before := *left
	if err := stream(snapshotBudget{left, io.MultiWriter(dst, hash)}); err != nil {
		return err
	}
	w.manifest.Files = append(w.manifest.Files, snapshotFile{name, before - *left, hex.EncodeToString(hash.Sum(nil))})
	return nil
}

func (w *snapshotWriter) data(name string, data []byte) error {
	return w.entry(name, &w.dataLeft, func(dst io.Writer) error {
		// Avoid io.Copy's per-file buffer for thousands of small geometry rows.
		for len(data) > 0 {
			if err := w.ctx.Err(); err != nil {
				return err
			}
			part := data[:min(len(data), 64<<10)]
			if _, err := dst.Write(part); err != nil {
				return err
			}
			data = data[len(part):]
		}
		return nil
	})
}

// IDs can contain Unicode, path separators or case aliases on Windows.
// Keep ordinary Atlas IDs readable and map other IDs to a disjoint namespace.
func snapshotID(id string) string {
	if len(id) > 0 && len(id) <= 80 {
		safe := true
		for _, c := range id {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				safe = false
				break
			}
		}
		if safe {
			return "id-" + id
		}
	}
	return fmt.Sprintf("hash-%x", sha256.Sum256([]byte(id)))
}

func snapshotPath(k rowKey) string {
	base := ""
	if k.scene != "" {
		base = "scenes/" + snapshotID(k.scene) + "/"
	}
	if k.floor != "" {
		base += "floors/" + snapshotID(k.floor) + "/"
	}
	switch k.kind {
	case campaignRow:
		return "campaign.json"
	case sceneRow:
		return base + "scene.json"
	case floorRow:
		return base + "floor.json"
	case "action", "roll", "rollOrder", "editor", "battleStep", "change", "archiveRecord":
		base = "history/"
	case "node", "segment":
		base += "geometry/"
	case "behavior", "npcActor", "npcZone", "order":
		base += "npc/"
	case "rules", "toml", "directories":
		base = "rules/"
	}
	if k.id != "" {
		return base + k.kind + "/" + snapshotID(k.id) + ".json"
	}
	return base + k.kind + ".json"
}

func (w *snapshotWriter) row(k rowKey, body []byte) error {
	for _, id := range []string{k.scene, k.floor, k.id} {
		if id != "" {
			if name := snapshotID(id); strings.HasPrefix(name, "hash-") {
				if w.manifest.IDs == nil {
					w.manifest.IDs = map[string]string{}
				}
				w.manifest.IDs[name] = id
			}
		}
	}
	if h := w.manifest.History; h != nil {
		switch k.kind {
		case campaignRow:
			var header Session
			if err := json.Unmarshal(body, &header); err != nil {
				return err
			}
			w.actionRevision, h.RollRevision = header.ActionRevision, header.RollRevision
		case "action", "change":
			n, err := strconv.ParseUint(k.id, 10, 64)
			if err != nil {
				return err
			}
			if k.kind == "action" {
				var event struct {
					Roll *ActionExecutionRoll `json:"roll"`
				}
				if err = json.Unmarshal(body, &event); err != nil {
					return err
				}
				if event.Roll != nil {
					h.ActionRolls++
				}
				err = h.Actions.add(n)
			} else {
				err = h.Changes.add(n)
			}
			if err != nil {
				return err
			}
		case "roll":
			h.StandaloneRolls++
		case "rollOrder":
			var ids []string
			if err := json.Unmarshal(body, &ids); err != nil {
				return err
			}
			if len(ids) != h.StandaloneRolls {
				return errors.New("incomplete roll history")
			}
			if len(ids) > 0 {
				h.FirstRollID, h.LastRollID = ids[0], ids[len(ids)-1]
			}
		}
	}
	switch k.kind {
	case "rules", "source", "toml":
		return w.sources(k, body)
	case "character":
		var fields snapshotFields
		if err := json.Unmarshal(body, &fields); err != nil {
			return err
		}
		if effects := fields["timedEffects"]; effects != nil {
			if err := w.data("effects/"+snapshotID(k.id)+".json", effects); err != nil {
				return err
			}
			delete(fields, "timedEffects")
			data, err := json.Marshal(fields)
			if err != nil {
				return err
			}
			body = data
		}
		fallthrough
	case campaignRow, sceneRow, "asset", "media", "element", "token", "itemArtwork", "effectArtwork", "editor":
		if err := w.references(k, body); err != nil {
			return err
		}
		if k.kind == "asset" {
			return nil
		}
	}
	return w.data(snapshotPath(k), body)
}
