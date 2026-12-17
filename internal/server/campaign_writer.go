package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
)

const (
	maxWriteQueue = 64
	maxWriteBytes = 128 << 20
)

var errCampaignBusy = errors.New("campaign queue is full")

type preparedWrite struct {
	batches map[string]*rowBatch
	part    *storedPart
	all     bool
	bytes   int64
	queued  time.Time
	done    chan error
}

type sqliteWriter struct {
	commits, payload, commitUS, waitUS, failures atomic.Int64
	queue                                        chan preparedWrite
	bytes                                        atomic.Int64
	stopped                                      chan struct{}
}

func (s *Server) startWriter() {
	w := &sqliteWriter{queue: make(chan preparedWrite, maxWriteQueue), stopped: make(chan struct{})}
	s.database.writer = w
	go func() {
		defer close(w.stopped)
		for req := range w.queue {
			start := time.Now()
			err := s.database.commitPrepared(req.batches, req.part, req.all)
			elapsed, wait := time.Since(start), start.Sub(req.queued)
			if err == nil {
				w.commits.Add(1)
				w.payload.Add(req.bytes)
			} else {
				w.failures.Add(1)
			}
			w.commitUS.Add(elapsed.Microseconds())
			w.waitUS.Add(wait.Microseconds())
			w.bytes.Add(-req.bytes)
			req.done <- err
			if wait+elapsed >= 500*time.Millisecond || s.diag.Enabled(slog.LevelDebug) {
				level := slog.LevelDebug
				if wait+elapsed >= 500*time.Millisecond {
					level = slog.LevelWarn
				}
				s.diagnostic(level, "storage.writer", "queue_us", wait.Microseconds(), "commit_us", elapsed.Microseconds(), "bytes", req.bytes, "failed", err != nil)
			}
		}
	}()
}

// Serialize before admission. A producer stays suspended until the transaction
// and its index updates complete. Only the writer touches SQLite generation.
func (w *sqliteWriter) submit(batches map[string]*rowBatch, part *storedPart, all bool) error {
	var size int64
	for _, b := range batches {
		if b == nil {
			continue
		}
		b.seen = nil
		b.scenes = nil
		for k, data := range b.changed {
			size += int64(len(data) + len(k.scene) + len(k.floor) + len(k.id) + 192)
		}
	}
	if part != nil {
		size += int64(len(part.body))
	}
	if size > maxWriteBytes {
		return errors.New("transaction exceeds writer byte limit")
	}
	if w.bytes.Add(size) > maxWriteBytes {
		w.bytes.Add(-size)
		return errCampaignBusy
	}
	req := preparedWrite{batches, part, all, size, time.Now(), make(chan error, 1)}
	select {
	case w.queue <- req:
		return <-req.done
	default:
		w.bytes.Add(-size)
		return errCampaignBusy
	}
}

func (st *sqliteStore) lookup(cid string) rowIndex {
	st.indexMu.Lock()
	defer st.indexMu.Unlock()
	return st.index[cid]
}
func (st *sqliteStore) replaceIndex(cid string, index rowIndex) {
	st.indexMu.Lock()
	defer st.indexMu.Unlock()
	if index == nil {
		delete(st.index, cid)
	} else {
		st.index[cid] = index
	}
}

// A bounded read transaction on the read-only pool never pins the writer's
// connection. No SQL cursor survives decoding into the private session.
func (st *sqliteStore) loadCampaign(parent context.Context, reader *sql.DB, cid string) (*Session, error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	rows, err := reader.QueryContext(ctx, `SELECT entries,kind,scene,floor,id,body FROM objects JOIN owners USING(campaign)
 WHERE campaign=? ORDER BY kind,scene,floor,id`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	file := campaignFile{Sessions: map[string]*Session{}}
	idx := rowIndex{}
	var count int
	for rows.Next() {
		var k rowKey
		var data []byte
		if err := rows.Scan(&count, &k.kind, &k.scene, &k.floor, &k.id, &data); err != nil {
			return nil, err
		}
		if err := decodeRow(&file, cid, k, data); err != nil {
			return nil, fmt.Errorf("read %s: %w", k.kind, err)
		}
		idx[k] = sha256.Sum256(data)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if count != len(idx) || file.Sessions[cid] == nil {
		return nil, errors.New("incomplete campaign")
	}
	st.replaceIndex(cid, idx)
	return file.Sessions[cid], nil
}
