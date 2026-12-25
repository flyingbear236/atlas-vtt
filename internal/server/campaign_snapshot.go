package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"
)

const campaignSnapshotVersion = 1

type SnapshotMode string

const (
	SnapshotTemplate SnapshotMode = "template"
	SnapshotSavegame SnapshotMode = "savegame"
	SnapshotArchive  SnapshotMode = "archive"
)

// CampaignSnapshot is a private, versioned view of one completed actor step.
// The transaction and file lease are valid only inside the callback. Even a
// template can contain unpublished maps and GM-authored rules.
type CampaignSnapshot struct {
	Version    int
	Mode       SnapshotMode
	CampaignID string
	Fog        map[string][]fogRecord
	grids      map[string]fogManifest
	tx         *sql.Tx
}

// Stream stable keys in storage order, with no global accounts, credentials,
// invitations, operation receipts or replay cursors.
func (snapshot CampaignSnapshot) walk(ctx context.Context, visit func(rowKey, []byte) error) error {
	kinds, err := snapshot.Mode.rowKinds()
	if err != nil {
		return err
	}
	rows, err := snapshot.tx.QueryContext(ctx, `SELECT kind,scene,floor,id,body FROM objects WHERE campaign=?
 AND kind IN (`+kinds+`) ORDER BY kind,scene,floor,id`, snapshot.CampaignID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var total int64
	grids := map[string]bool{}
	for rows.Next() {
		var k rowKey
		var body []byte
		if err := rows.Scan(&k.kind, &k.scene, &k.floor, &k.id, &body); err != nil {
			return err
		}
		total += int64(len(body))
		if total > snapshotDataLimit {
			return errSnapshotLimit
		}
		if k.kind == sceneRow && snapshot.Mode != SnapshotTemplate {
			var header struct{ Fog *fogGrid }
			if err := json.Unmarshal(body, &header); err != nil {
				return err
			}
			if g := header.Fog; g != nil {
				if _, ok := snapshot.Fog[g.ID]; !ok || grids[g.ID] || snapshot.grids[g.ID].grid != *g {
					return errors.New("snapshot fog generation mismatch")
				}
				grids[g.ID] = true
			}
		}
		body, err = snapshot.project(k, body)
		if err != nil {
			return fmt.Errorf("snapshot %s: %w", k.kind, err)
		}
		if err := visit(k, body); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(grids) != len(snapshot.Fog) {
		return errors.New("unmatched snapshot fog grid")
	}
	if snapshot.Mode != SnapshotArchive {
		return nil
	}
	parts, err := snapshot.tx.QueryContext(ctx, "SELECT commit_no,body FROM change_parts WHERE campaign=? ORDER BY commit_no", snapshot.CampaignID)
	if err != nil {
		return err
	}
	defer parts.Close()
	for parts.Next() {
		var n int64
		var body []byte
		if err := parts.Scan(&n, &body); err != nil {
			return err
		}
		total += int64(len(body))
		if total > snapshotDataLimit {
			return errSnapshotLimit
		}
		k := rowKey{kind: "change", id: fmt.Sprintf("%020d", n)}
		body, err = snapshot.project(k, body)
		if err != nil {
			return err
		}
		if err := visit(k, body); err != nil {
			return err
		}
	}
	return parts.Err()
}

func (h *campaignHub) readSnapshot(parent context.Context, cid string, read func(context.Context, CampaignSnapshot) error) error {
	// Trusted internal reader used for persistence checks. User requests go
	// through exportCampaignSnapshot, including a fresh permission check.
	return h.withSnapshot(parent, cid, SnapshotSavegame, nil, read)
}

func (h *campaignHub) withSnapshot(parent context.Context, cid string, mode SnapshotMode, allowed func(*Session) bool, read func(context.Context, CampaignSnapshot) error) error {
	if err := parent.Err(); err != nil {
		return err
	}
	if !h.snapshotBusy.CompareAndSwap(false, true) {
		return errCampaignBusy
	}
	defer h.snapshotBusy.Store(false)
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	a, err := h.acquire(cid)
	if err != nil {
		return err
	}
	defer a.release()

	snapshot := CampaignSnapshot{Version: campaignSnapshotVersion, Mode: mode, CampaignID: cid}
	defer func() {
		if snapshot.tx != nil {
			_ = snapshot.tx.Rollback()
		}
	}()
	// Don't hold the file lease while waiting for an actor's mailbox.
	var pinned bool
	defer func() {
		if pinned {
			h.exports.RUnlock()
		}
	}()
	var captureErr error
	if err := a.call(0, func() {
		if allowed != nil && !allowed(a.local.sessions[cid]) {
			captureErr = errSnapshotDenied
			return
		}
		if ctx.Err() != nil {
			captureErr = ctx.Err()
			return
		}
		pinned = h.exports.TryRLock()
		if !pinned {
			captureErr = errCampaignBusy
			return
		}
		captureErr = a.capture(ctx, &snapshot)
	}); err != nil {
		return err
	}
	if captureErr != nil {
		return captureErr
	}
	// Sorting detached tiles need not delay the owner or the fog worker.
	for _, records := range snapshot.Fog {
		if err := ctx.Err(); err != nil {
			return err
		}
		sort.Slice(records, func(i, j int) bool {
			x, y := records[i], records[j]
			if x.Viewer != y.Viewer {
				return x.Viewer < y.Viewer
			}
			if x.Floor != y.Floor {
				return x.Floor < y.Floor
			}
			if x.Tile.X != y.Tile.X {
				return x.Tile.X < y.Tile.X
			}
			return x.Tile.Y < y.Tile.Y
		})
	}
	if err := read(ctx, snapshot); err != nil {
		return err
	}
	return ctx.Err()
}

func (a *campaignActor) capture(ctx context.Context, snapshot *CampaignSnapshot) error {
	s := a.local
	if s.stopping || s.sessions[a.id] == nil {
		return errUnknownCampaign
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	s.simulationDeadlines(s.sessions[a.id], now)
	if err := s.settleNPCEvents(now); err != nil {
		return err
	}
	s.checkpointAllNPCs(now)
	defer s.checkpointWaiting(now)()
	if err := s.checkpointClocks(now); err != nil {
		return err
	}
	// Expiration can itself commit a terminal step. Refuse the snapshot if
	// a failed commit left an invalid process in memory.
	ss := s.sessions[a.id]
	s.expirePendingActions(now)
	for _, p := range ss.PendingActions {
		if compoundContextInvalid(ss, p, now) != "" {
			return errors.New("unsettled action at snapshot boundary")
		}
	}
	if b := ss.battle; b != nil && b.Open != "" && !ss.gameNow(b.Scene, now).Before(b.Deadline) {
		return errors.New("unsettled combat step at snapshot boundary")
	}
	if err := s.persistLocked(campaignWrite{}); err != nil {
		return err
	}
	tx, err := a.hub.reader.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	snapshot.tx = tx
	// BEGIN is deferred. Materialize the WAL read view before resuming the owner.
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT entries FROM owners WHERE campaign=?", a.id).Scan(&count); err != nil {
		return err
	}
	if count != len(s.database.lookup(a.id)) {
		return errors.New("incomplete campaign snapshot")
	}
	if snapshot.Mode == SnapshotTemplate {
		return nil
	}
	manifest := s.fogManifest()
	if len(manifest) == 0 {
		return nil
	}
	req := fogSnapshotRequest{manifest: manifest, queue: s.fog, reply: make(chan fogSnapshotResult, 1)}
	select {
	case a.hub.fogSnapshots <- req:
		s.fog = fogQueue{refresh: true}
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case result := <-req.reply:
		snapshot.grids = manifest
		snapshot.Fog = result.data
		return result.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type fogSnapshotRequest struct {
	manifest map[string]fogManifest
	queue    fogQueue
	reply    chan fogSnapshotResult
}
type fogSnapshotResult struct {
	data map[string][]fogRecord
	err  error
}

// Runs between fog batches. Earlier observations have already been consumed.
// Copy tiles, never the worker's mutable sheets or ephemeral GM previews.
func (fs *fogStore) snapshot(h *campaignHub, req fogSnapshotRequest) fogSnapshotResult {
	result := fogSnapshotResult{data: map[string][]fogRecord{}}
	fs.version++
	h.fogInstall.Lock()
	result.err = fs.reconcile(h.fogManifest())
	h.fogInstall.Unlock()
	now := time.Now()
	for _, o := range req.queue.pending {
		if _, err := fs.observe(o, now); err != nil {
			result.err = err
		}
	}
	if req.queue.overloaded {
		result.err = errors.New("incomplete fog observations")
	}
	if result.err != nil {
		return result
	}
	total, detailBytes := 0, 0
	for key, m := range req.manifest {
		current := fs.live[key]
		if current.campaign != m.campaign || current.grid != m.grid || !maps.Equal(current.floors, m.floors) {
			return fogSnapshotResult{err: errors.New("fog grid changed")}
		}
		d := fs.loaded[key]
		if d == nil {
			d = &fogData{sheets: map[fogAudience]fogSheet{}}
			if err := fs.read(key, d); err != nil {
				return fogSnapshotResult{err: err}
			}
		}
		detailBytes += d.detailBytes
		if detailBytes > fogCampaignDetailLimit {
			return fogSnapshotResult{err: errors.New("snapshot fog detail limit")}
		}
		var records []fogRecord
		for a, sheet := range d.sheets {
			if a.preview || !m.floors[a.floor] {
				continue
			}
			total += len(sheet)
			if total > fogCampaignLimit {
				return fogSnapshotResult{err: errors.New("snapshot fog limit")}
			}
			for c, b := range sheet {
				tile := b.tile(c)
				tile.Detail = slices.Clone(tile.Detail)
				records = append(records, fogRecord{a.viewer, a.floor, tile})
			}
		}
		result.data[key] = records
	}
	return result
}
