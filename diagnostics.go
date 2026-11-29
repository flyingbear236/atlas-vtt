package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const traceLevel = slog.Level(-8)
const diagnosticFileLimit = 10 * 1024 * 1024

func diagnosticLevel(value string) (slog.Level, bool) {
	switch strings.ToLower(value) {
	case "trace":
		return traceLevel, true
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	case "off":
		return slog.Level(100), true
	default:
		return 0, false
	}
}

// Only the writer goroutine touches the file. Producers never wait for disk I/O.
type diagnosticLog struct {
	level   slog.Level
	records chan slog.Record
	done    chan struct{}
	dropped atomic.Uint64
	mu      sync.RWMutex
	closed  bool
}

func newDiagnosticLog(dir string, level slog.Level) (*diagnosticLog, error) {
	if level == 100 {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	w := &diagnosticFile{dir: dir, limit: diagnosticFileLimit, archives: 4}
	if err := w.open(); err != nil {
		return nil, err
	}
	d := &diagnosticLog{level: level, records: make(chan slog.Record, 512), done: make(chan struct{})}
	go d.run(w)
	return d, nil
}
func (d *diagnosticLog) enabled(level slog.Level) bool { return d != nil && level >= d.level }
func (d *diagnosticLog) write(level slog.Level, event string, args ...any) {
	if !d.enabled(level) {
		return
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return
	}
	// Reserve part of the bounded queue for warnings and critical errors.
	if (level < slog.LevelWarn && len(d.records) >= 384) || (level < slog.LevelError && len(d.records) >= 448) {
		d.dropped.Add(1)
		return
	}
	r := slog.NewRecord(time.Now().UTC(), level, event, 0)
	r.Add(args...)
	select {
	case d.records <- r:
	default:
		d.dropped.Add(1)
	}
}
func (d *diagnosticLog) close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.records)
	}
	d.mu.Unlock()
	select {
	case <-d.done:
	case <-time.After(3 * time.Second):
		fmt.Fprintln(os.Stderr, "ATLAS: diagnostic log shutdown timed out")
	}
}
func (d *diagnosticLog) run(w *diagnosticFile) {
	defer close(d.done)
	defer w.Close()
	h := slog.NewTextHandler(w, &slog.HandlerOptions{Level: traceLevel, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if a.Key == slog.LevelKey && a.Value.Any() == traceLevel {
			return slog.String(slog.LevelKey, "TRACE")
		}
		return a
	}})
	ctx := context.Background()
	var window time.Time
	type eventKey struct {
		event string
		level slog.Level
	}
	counts := map[eventKey]int{}
	var suppressed uint64
	var lastFailure time.Time
	handle := func(r slog.Record) {
		if err := h.Handle(ctx, r); err != nil && time.Since(lastFailure) > time.Minute {
			lastFailure = time.Now()
			fmt.Fprintln(os.Stderr, "ATLAS: diagnostic log write failed")
		}
	}
	report := func() {
		if n := d.dropped.Swap(0) + suppressed; n > 0 {
			r := slog.NewRecord(time.Now().UTC(), slog.LevelWarn, "diagnostics.events_dropped", 0)
			r.Add("count", n)
			handle(r)
		}
		suppressed = 0
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case r, ok := <-d.records:
			if !ok {
				report()
				return
			}
			now := time.Now()
			if now.Sub(window) >= time.Second {
				report()
				clear(counts)
				window = now
			}
			// Event names are fixed by the application. Bound repeated warnings and trace floods.
			key := eventKey{r.Message, r.Level}
			counts[key]++
			if counts[key] > 50 {
				suppressed++
				continue
			}
			handle(r)
		case <-ticker.C:
			report()
			clear(counts)
			window = time.Now()
		}
	}
}

type diagnosticFile struct {
	dir      string
	limit    int64
	archives int
	file     *os.File
	size     int64
}

func (w *diagnosticFile) path(n int) string {
	if n == 0 {
		return filepath.Join(w.dir, "atlas-server.log")
	}
	return filepath.Join(w.dir, fmt.Sprintf("atlas-server.%d.log", n))
}
func (w *diagnosticFile) open() error {
	f, err := os.OpenFile(w.path(0), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.file = f
	w.size = st.Size()
	return nil
}
func (w *diagnosticFile) Close() error {
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
func (w *diagnosticFile) Write(p []byte) (int, error) {
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.limit {
		if err := w.Close(); err != nil {
			return 0, err
		}
		if err := os.Remove(w.path(w.archives)); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		for i := w.archives - 1; i >= 0; i-- {
			if err := os.Rename(w.path(i), w.path(i+1)); err != nil && !os.IsNotExist(err) {
				return 0, err
			}
		}
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

var _ io.WriteCloser = (*diagnosticFile)(nil)

// IDs are opaque and expected to be hexadecimal; never log arbitrary command
// payloads, names, error messages, credentials, URLs, or user content.
func diagnosticID(s string) string {
	if len(s) > 80 {
		return "invalid"
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c == '-') {
			return "invalid"
		}
	}
	return s
}
