package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	logTrace = slog.LevelDebug - 4
	logFileBytes = 10 << 20
	logArchives = 4
	logRecent = 512
	logDetailDuration = 15 * time.Minute
)

func diagnosticLevel(name string) (slog.Level, bool) {
	switch strings.ToLower(name) {
	case "trace": return logTrace, true
	case "debug": return slog.LevelDebug, true
	case "info": return slog.LevelInfo, true
	case "warn": return slog.LevelWarn, true
	case "error": return slog.LevelError, true
	default: return 0, false
	}
}

func diagnosticLevelName(level slog.Level) string {
	if level == logTrace { return "TRACE" }
	return level.String()
}

type diagnosticOverride struct {
	level slog.Level
	until time.Time
}

type diagnosticRecord struct {
	campaign string
	record slog.Record
}

type diagnosticLine struct {
	campaign string
	line string
}

type diagnostics struct {
	base slog.Level
	overrides atomic.Pointer[map[string]diagnosticOverride]
	settingsMu sync.Mutex
	queue chan diagnosticRecord
	stop, done chan struct{}
	dropped atomic.Uint64
	files *diagnosticFiles
	fileFailed atomic.Bool
	exporting chan struct{}

	recentMu sync.Mutex
	recent [logRecent]diagnosticLine
	nextRecent int
}

func newDiagnostics(root string, base slog.Level) *diagnostics {
	d := &diagnostics{
		base: base, queue: make(chan diagnosticRecord, 1280),
		stop: make(chan struct{}), done: make(chan struct{}), exporting: make(chan struct{}, 1),
		files: &diagnosticFiles{dir: filepath.Join(root, "logs"), limit: logFileBytes},
	}
	go d.run()
	return d
}

func (d *diagnostics) close() {
	close(d.stop)
	<-d.done
}

func (d *diagnostics) effective(campaign string) (slog.Level, time.Time) {
	if overrides := d.overrides.Load(); overrides != nil {
		if setting, ok := (*overrides)[campaign]; ok && time.Now().Before(setting.until) {
			return setting.level, setting.until
		}
	}
	return d.base, time.Time{}
}

func (d *diagnostics) setLevel(campaign, name string) bool {
	level, valid := diagnosticLevel(name)
	if !valid && name != "default" { return false }
	d.settingsMu.Lock()
	defer d.settingsMu.Unlock()
	now := time.Now()
	active := make(map[string]diagnosticOverride)
	if previous := d.overrides.Load(); previous != nil {
		for key, setting := range *previous {
			if key != campaign && now.Before(setting.until) { active[key] = setting }
		}
	}
	if name != "default" {
		if len(active) >= 128 { return false }
		active[campaign] = diagnosticOverride{level, now.Add(logDetailDuration)}
	}
	d.overrides.Store(&active)
	return true
}

func (d *diagnostics) enabled(campaign string, level slog.Level) bool {
	if d == nil { return false }
	minimum, _ := d.effective(campaign)
	return level >= minimum
}

// Callers pass fixed event names and explicitly selected metadata.
func (d *diagnostics) event(campaign string, level slog.Level, event string, attrs ...slog.Attr) {
	if !d.enabled(campaign, level) { return }
	if level < slog.LevelWarn && len(d.queue) >= 1024 {
		d.dropped.Add(1)
		return
	}
	record := slog.NewRecord(time.Now(), level, event, 0)
	if campaign != "" { record.AddAttrs(slog.String("campaign", campaign)) }
	record.AddAttrs(attrs...)
	select {
	case d.queue <- diagnosticRecord{campaign, record}:
	default: d.dropped.Add(1)
	}
}

func (d *diagnostics) run() {
	defer close(d.done)
	defer d.files.close()
	var buffer bytes.Buffer
	handler := slog.NewJSONHandler(&buffer, &slog.HandlerOptions{
		Level: logTrace,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			switch attr.Key {
			case slog.TimeKey:
				return slog.String("time", attr.Value.Time().Format("2006-01-02T15:04:05.000Z07:00"))
			case slog.LevelKey:
				return slog.String("level", diagnosticLevelName(attr.Value.Any().(slog.Level)))
			case slog.MessageKey:
				attr.Key = "event"
			}
			return attr
		},
	})
	type warningKey struct { campaign, event, command string }
	type warningCount struct { last time.Time; suppressed uint64 }
	warnings := make(map[warningKey]warningCount)
	var lastFileFailure time.Time
	write := func(entry diagnosticRecord) {
		record := entry.record
		if record.Level >= slog.LevelWarn {
			var command string
			record.Attrs(func(attr slog.Attr) bool {
				if attr.Key == "command" { command = attr.Value.String(); return false }
				return true
			})
			key := warningKey{entry.campaign, record.Message, command}
			previous := warnings[key]
			now := time.Now()
			if now.Sub(previous.last) < 3*time.Second {
				previous.suppressed++
				warnings[key] = previous
				return
			}
			if len(warnings) >= 2048 { clear(warnings) }
			warnings[key] = warningCount{last: now}
			if previous.suppressed > 0 {
				record.AddAttrs(slog.Uint64("suppressed", previous.suppressed))
			}
		}
		buffer.Reset()
		_ = handler.Handle(context.Background(), record)
		if record.Level >= slog.LevelWarn {
			d.recentMu.Lock()
			d.recent[d.nextRecent%logRecent] = diagnosticLine{entry.campaign, buffer.String()}
			d.nextRecent++
			d.recentMu.Unlock()
		}
		if lastFileFailure.IsZero() || time.Since(lastFileFailure) >= 5*time.Second {
			err := d.files.write(buffer.Bytes())
			d.fileFailed.Store(err != nil)
			if err != nil { lastFileFailure = time.Now() } else { lastFileFailure = time.Time{} }
		}
	}
	reportDrops := func() {
		if count := d.dropped.Swap(0); count != 0 {
			record := slog.NewRecord(time.Now(), slog.LevelWarn, "diagnostics.queue_full", 0)
			record.AddAttrs(slog.Uint64("dropped", count))
			write(diagnosticRecord{record: record})
		}
	}
	ticker := time.NewTicker(3*time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.stop:
			for {
				select {
				case entry := <-d.queue: write(entry)
				default: reportDrops(); return
				}
			}
		case <-ticker.C: reportDrops()
		case entry := <-d.queue: write(entry)
		}
	}
}

func (d *diagnostics) recentWarnings(campaign string) []json.RawMessage {
	d.recentMu.Lock()
	defer d.recentMu.Unlock()
	result := make([]json.RawMessage, 0, 100)
	for i := d.nextRecent-1; i >= max(0, d.nextRecent-logRecent) && len(result) < cap(result); i-- {
		line := d.recent[i%logRecent]
		if line.campaign == "" || line.campaign == campaign {
			result = append(result, json.RawMessage(line.line))
		}
	}
	slices.Reverse(result)
	return result
}

type diagnosticFiles struct {
	mu sync.Mutex
	dir string
	limit, size int64
	file *os.File
}

func (f *diagnosticFiles) path(index int) string {
	if index == 0 { return filepath.Join(f.dir, "atlas-server.log") }
	return filepath.Join(f.dir, fmt.Sprintf("atlas-server.%d.log", index))
}

func (f *diagnosticFiles) close() {
	if f.file != nil { _ = f.file.Close(); f.file = nil }
}

func (f *diagnosticFiles) open() error {
	if err := os.MkdirAll(f.dir, 0700); err != nil { return err }
	file, err := os.OpenFile(f.path(0), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil { return err }
	info, err := file.Stat()
	if err != nil { file.Close(); return err }
	f.file, f.size = file, info.Size()
	return nil
}

func (f *diagnosticFiles) write(line []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.file == nil {
		if err := f.open(); err != nil { return err }
	}
	if f.size+int64(len(line)) > f.limit {
		f.close()
		for i := logArchives; i > 0; i-- {
			if err := os.Rename(f.path(i-1), f.path(i)); err != nil && !errors.Is(err, os.ErrNotExist) { return err }
		}
		if err := f.open(); err != nil { return err }
	}
	n, err := f.file.Write(line)
	f.size += int64(n)
	if err != nil { f.close() }
	return err
}

// Copy the bounded files before streaming. On Windows an open reader can
// prevent rotation, and a slow download must never hold the file lock.
func (f *diagnosticFiles) snapshot() ([][]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files := make([][]byte, 0, logArchives+1)
	for i := logArchives; i >= 0; i-- {
		file, err := os.Open(f.path(i))
		if errors.Is(err, os.ErrNotExist) { continue }
		if err != nil { return nil, err }
		info, err := file.Stat()
		if err != nil { file.Close(); return nil, err }
		data := make([]byte, min(info.Size(), f.limit))
		_, err = io.ReadFull(file, data)
		file.Close()
		if err != nil { return nil, err }
		files = append(files, data)
	}
	return files, nil
}

func (s *Server) diagnosticsAPI(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	session, member := s.auth(r)
	allowed := memberIsGM(member)
	s.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	if !allowed { fail(w, http.StatusForbidden, "Нужны права ведущего"); return }
	d := s.diagnostics
	if d == nil { fail(w, http.StatusServiceUnavailable, "Журнал сервера недоступен"); return }

	if r.Method == http.MethodPost {
		var settings struct { Level string }
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if !decode(w, r, &settings) { return }
		if !d.setLevel(session.ID, settings.Level) { fail(w, http.StatusBadRequest, "Не удалось установить уровень журнала"); return }
	}
	if r.URL.Path == "/api/diagnostics/export" {
		d.export(w, r, session.ID)
		return
	}
	level, until := d.effective(session.ID)
	reply(w, struct {
		Level string `json:"level"`
		DefaultLevel string `json:"defaultLevel"`
		Until time.Time `json:"until,omitzero"`
		Warnings []json.RawMessage `json:"warnings"`
		FileFailed bool `json:"fileFailed"`
	}{diagnosticLevelName(level), diagnosticLevelName(d.base), until, d.recentWarnings(session.ID), d.fileFailed.Load()})
}

func (d *diagnostics) export(w http.ResponseWriter, r *http.Request, campaign string) {
	select {
	case d.exporting <- struct{}{}:
		defer func() { <-d.exporting }()
	default:
		fail(w, http.StatusServiceUnavailable, "Другая выгрузка журнала ещё выполняется")
		return
	}
	files, err := d.files.snapshot()
	if err != nil { fail(w, http.StatusServiceUnavailable, "Не удалось открыть журнал"); return }
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="atlas-server.log"`)
	deadline := http.NewResponseController(w)
	_ = deadline.SetWriteDeadline(time.Now().Add(30*time.Second))
	output := bufio.NewWriterSize(w, 32<<10)
	for _, entry := range files {
		scanner := bufio.NewScanner(bytes.NewReader(entry))
		for scanner.Scan() {
			if r.Context().Err() != nil { return }
			var row struct { Campaign string }
			if json.Unmarshal(scanner.Bytes(), &row) == nil && (row.Campaign == campaign || row.Campaign == "") {
				if _, err = output.Write(scanner.Bytes()); err != nil { return }
				if err = output.WriteByte('\n'); err != nil { return }
			}
		}
	}
	_ = output.Flush()
}

var diagnosticClientID = regexp.MustCompile(`^[0-9a-f]{1,8}(-[0-9a-f]{1,8}){3}$`)

func diagnosticCommandType(kind string) string {
	if sceneContentCommand(kind) || characterCommandType(kind) || definitionCommandType(kind) { return kind }
	switch kind {
	case "create", "delete", "properties", "final", "roll", "actionExecute", "sceneCreate", "sceneUpdate", "sceneDelete", "memberUpdate", "resourceOverlayConfigSet":
		return kind
	default:
		return "unknown"
	}
}

func diagnosticCommandAttrs(kind, client string, seq uint64) []slog.Attr {
	attrs := []slog.Attr{slog.String("command", kind), slog.Uint64("seq", seq)}
	if diagnosticClientID.MatchString(client) { attrs = append(attrs, slog.String("client", client)) }
	return attrs
}

type diagnosticOperation struct {
	campaign, kind, client string
	seq uint64
}

func (s *Server) runCommand(ss *Session, p *peer, c Command) {
	d := s.diagnostics
	if d == nil || c.Type == "move" || c.Type == "elementPreview" {
		s.command(ss, p, c)
		return
	}
	kind := diagnosticCommandType(c.Type)
	p.diagnosticCommand = kind
	s.diagnosticOperation = diagnosticOperation{ss.ID, kind, c.Client, c.Seq}
	defer func() {
		p.diagnosticCommand = ""
		s.diagnosticOperation = diagnosticOperation{}
	}()
	if d.enabled(ss.ID, slog.LevelDebug) {
		d.event(ss.ID, slog.LevelDebug, "command.received", diagnosticCommandAttrs(kind, c.Client, c.Seq)...)
	}
	if c.Seq != 0 && len(c.Client) <= 80 && d.enabled(ss.ID, slog.LevelWarn) {
		previous := ss.Receipts[p.member.ID+":"+c.Client].Seq
		if c.Seq == previous {
			d.event(ss.ID, slog.LevelWarn, "command.repeated", diagnosticCommandAttrs(kind, c.Client, c.Seq)...)
		}
	}
	s.command(ss, p, c)
}

func (s *Server) logOutgoing(p *peer, value any) {
	d := s.diagnostics
	switch msg := value.(type) {
	case map[string]any:
		switch msg["type"] {
		case "ack", "saveError":
			kind, level, event := p.diagnosticCommand, slog.LevelDebug, "command.ack"
			if kind == "" { kind = "unknown" } // Delayed acknowledgements also carry client and seq.
			if issue, _ := msg["error"].(string); issue != "" && msg["errorCode"] != movementBlockedErrorCode {
				level, event = slog.LevelWarn, "command.rejected"
				if kind == "actionExecute" { event = "ruleset.action_rejected" }
			}
			if msg["type"] == "saveError" { level, event = slog.LevelError, "storage.command_retry" }
			if !d.enabled(p.session, level) { return }
			client, _ := msg["client"].(string)
			seq, _ := msg["seq"].(uint64)
			attrs := diagnosticCommandAttrs(kind, client, seq)
			if revision, ok := msg["revision"].(uint64); ok { attrs = append(attrs, slog.Uint64("revision", revision)) }
			d.event(p.session, level, event, attrs...)
		case "campaignSnapshot":
			if d.enabled(p.session, logTrace) {
				revision, _ := msg["campaignRevision"].(uint64)
				d.event(p.session, logTrace, "sync.campaign_snapshot", slog.Uint64("revision", revision))
			}
		case "snapshot":
			if !p.diagnosticView && d.enabled(p.session, logTrace) {
				revision, _ := msg["revision"].(uint64)
				d.event(p.session, logTrace, "sync.scene_snapshot", slog.Uint64("revision", revision), slog.Uint64("delivery", p.delivery))
			}
		case "error":
			if msg["errorCode"] != movementBlockedErrorCode {
				d.event(p.session, slog.LevelWarn, "command.rejected", slog.String("command", p.diagnosticCommand))
			}
		}
	case map[string]string:
		if msg["type"] == "error" || msg["type"] == "fatal" {
			d.event(p.session, slog.LevelWarn, "command."+msg["type"], slog.String("command", p.diagnosticCommand))
		}
	}
}

func (s *Server) logSave(start time.Time, stage string, err error) {
	op := s.diagnosticOperation
	elapsed := time.Since(start)
	level, event := slog.LevelDebug, "storage.save"
	if err != nil {
		level, event = slog.LevelError, "storage.save_failed"
	} else if elapsed >= 250*time.Millisecond {
		level, event = slog.LevelWarn, "performance.save_slow"
	}
	if !s.diagnostics.enabled(op.campaign, level) { return }
	attrs := []slog.Attr{slog.Int64("duration_ms", elapsed.Milliseconds()), slog.String("stage", stage)}
	if op.kind != "" { attrs = append(attrs, diagnosticCommandAttrs(op.kind, op.client, op.seq)...) }
	s.diagnostics.event(op.campaign, level, event, attrs...)
}

type diagnosticHTTPResponse struct {
	http.ResponseWriter
	status int
}

func (w *diagnosticHTTPResponse) WriteHeader(status int) {
	if w.status == 0 { w.status = status }
	w.ResponseWriter.WriteHeader(status)
}

func (s *Server) logMediaRequest(event string, next http.HandlerFunc) http.HandlerFunc {
	if s.diagnostics == nil { return next }
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		session, member := s.auth(r)
		s.mu.Unlock()
		if member == nil { next(w, r); return }
		start := time.Now()
		response := &diagnosticHTTPResponse{ResponseWriter: w}
		next(response, r)
		if r.Context().Err() != nil { return }
		level := slog.LevelInfo
		switch {
		case response.status >= 500: level = slog.LevelError
		case response.status >= 400 || time.Since(start) >= 2*time.Second: level = slog.LevelWarn
		}
		s.diagnostics.event(session.ID, level, event,
			slog.Int("status", max(response.status, http.StatusOK)),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()))
	}
}
