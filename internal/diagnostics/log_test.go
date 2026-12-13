package diagnostics

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDiagnosticLogLevelsAndClose(t *testing.T) {
	dir := t.TempDir()
	d, err := New(dir, slog.LevelWarn)
	if err != nil {
		t.Fatal(err)
	}
	d.Write(slog.LevelDebug, "ignored")
	d.Write(slog.LevelWarn, "warning", "seq", 12)
	d.Write(slog.LevelError, "critical")
	d.Close()
	d.Close()
	d.Write(slog.LevelError, "after_close")
	b, err := os.ReadFile(filepath.Join(dir, "atlas-server.log"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "ignored") || strings.Contains(s, "after_close") || !strings.Contains(s, "msg=warning seq=12") || !strings.Contains(s, "msg=critical") {
		t.Fatal(s)
	}
}

func TestDiagnosticFileRotation(t *testing.T) {
	w := &diagnosticFile{dir: t.TempDir(), limit: 24, archives: 4}
	defer w.Close()
	for i := 0; i < 12; i++ {
		if _, err := w.Write([]byte(fmt.Sprintf("record-%02d........\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil || len(entries) != 5 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.Size() > 24 {
			t.Fatalf("size=%v err=%v", info, err)
		}
	}
	b, err := os.ReadFile(w.path(0))
	if err != nil || !strings.Contains(string(b), "record-11") {
		t.Fatalf("last=%s err=%v", b, err)
	}
}

func TestDiagnosticFloodIsBounded(t *testing.T) {
	dir := t.TempDir()
	d, err := New(dir, TraceLevel)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 2000; n++ {
				d.Write(slog.LevelDebug, "flood", "seq", n)
			}
		}()
	}
	wg.Wait()
	d.Write(slog.LevelError, "critical_after_flood")
	d.Close()
	if len(d.records) != 0 || cap(d.records) != 512 {
		t.Fatal("queue not drained or unexpected capacity")
	}
	b, err := os.ReadFile(filepath.Join(dir, "atlas-server.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "critical_after_flood") || !strings.Contains(string(b), "diagnostics.events_dropped") {
		t.Fatal("critical event or dropped count missing")
	}
}

func TestDiagnosticID(t *testing.T) {
	if ID("abcdef-1234") != "abcdef-1234" || ID("secret-token") != "invalid" || ID(strings.Repeat("a", 81)) != "invalid" {
		t.Fatal("unexpected ID filtering")
	}
}
