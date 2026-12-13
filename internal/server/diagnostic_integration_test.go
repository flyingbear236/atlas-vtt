package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"planar/internal/diagnostics"
)

func TestDiagnosticsActionRejectionThroughWebSocket(t *testing.T) {
	f := newActionFixture(t)
	dir := t.TempDir()
	d, err := diagnostics.New(dir, diagnostics.TraceLevel)
	if err != nil {
		t.Fatal(err)
	}
	f.server.mu.Lock()
	f.server.diag = d
	f.server.mu.Unlock()
	defer d.Close()
	alice := actionConnection(t, f, f.alice)
	cmd := damageCommand(f, "hero", 1)
	cmd.Action.ActionID = "missing_diagnostic_action"
	sendCommand(t, alice, cmd)
	ack := read(t, alice, "ack")
	if string(ack["error"]) != "\"action rejected\"" || string(ack["diagnosticReason"]) != "\"action rejected\"" {
		t.Fatalf("unexpected projected rejection: %s", ack)
	}
	// A later sync is a barrier: the previous command and deferred observer ran.
	sendCommand(t, alice, Command{Type: "sync"})
	read(t, alice, "snapshot")
	d.Close()
	b, err := os.ReadFile(filepath.Join(dir, "atlas-server.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"action.evaluation_failed", "stage=action_lookup", "unknown v0.4 action", "operation.completed", "outcome=rejected", "seq=1"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q in %s", want, b)
		}
	}
}
