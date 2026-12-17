package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"time"
)

// CampaignSnapshot is a private savegame view. Only valid during readSnapshot's
// callback. It includes GM data and exploration and must not go to a client.
// SQLite pins the row versions, the export lease pins the referenced media.
type CampaignSnapshot struct {
	Version    int
	CampaignID string
	Fog        map[string][]fogRecord
	tx         *sql.Tx
}

// Stream stable keys in storage order, with no global accounts, credentials,
// invitations, operation receipts or replay cursors.
func (snapshot CampaignSnapshot) walk(ctx context.Context, visit func(rowKey, []byte) error) error {
	rows, err := snapshot.tx.QueryContext(ctx, `SELECT kind,scene,floor,id,body FROM objects WHERE campaign=?
 AND kind NOT IN ('key','invitation','receipt','stream','definition') ORDER BY kind,scene,floor,id`, snapshot.CampaignID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var total int64
	for rows.Next() {
		var k rowKey
		var body []byte
		if err := rows.Scan(&k.kind, &k.scene, &k.floor, &k.id, &body); err != nil {
			return err
		}
		total += int64(len(body))
		if total > 512<<20 {
			return errors.New("campaign snapshot exceeds size limit")
		}
		if k.kind == campaignRow {
			var header Session
			if err := json.Unmarshal(body, &header); err != nil {
				return err
			}
			header.Invite = ""
			body, err = json.Marshal(&header)
			if err != nil {
				return err
			}
		}
		if err := visit(k, body); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (h *campaignHub) readSnapshot(parent context.Context, cid string, read func(context.Context, CampaignSnapshot) error) error {
	if !h.snapshotBusy.CompareAndSwap(false, true) {
		return errCampaignBusy
	}
	defer h.snapshotBusy.Store(false)
	a, err := h.acquire(cid)
	if err != nil {
		return err
	}
	defer a.release()
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	h.exports.RLock()
	defer h.exports.RUnlock()
	snapshot := CampaignSnapshot{Version: 1, CampaignID: cid}
	defer func() {
		if snapshot.tx != nil {
			_ = snapshot.tx.Rollback()
		}
	}()
	var captureErr error
	if err := a.call(0, func() { captureErr = a.capture(ctx, &snapshot) }); err != nil {
		return err
	}
	if captureErr != nil {
		return captureErr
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
	if err := s.settleNPCEvents(now); err != nil {
		return err
	}
	s.checkpointAllNPCs(now)
	if err := s.checkpointClocks(now); err != nil {
		return err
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
	result.err = fs.reconcile(h.fogManifest())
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
				records = append(records, fogRecord{a.viewer, a.floor, b.tile(c)})
			}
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
		result.data[key] = records
	}
	return result
}
