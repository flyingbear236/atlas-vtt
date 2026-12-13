package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"planar/internal/diagnostics"
	"planar/internal/raster"
)

func TestDiagnosticServerMetadataAndHTTP(t *testing.T) {
	dir := t.TempDir()
	d, err := diagnostics.New(dir, slog.LevelDebug)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{diag: d}
	p := &peer{session: "abcd", sceneID: "abcd-12"}
	s.diagnosticOutgoing(p, map[string]any{"type": "ack", "client": "cafe-12", "seq": uint64(5), "error": "PRIVATE_ERROR", "revision": uint64(4), "key": "SECRET"})
	s.diagnosticOutgoing(p, map[string]any{"type": "campaignSnapshot", "scenes": []SceneSummary{{ID: "abcd"}}, "campaignRevision": uint64(2), "name": "PRIVATE_CAMPAIGN"})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/example", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "PRIVATE_HTTP_ERROR", 500) })
	req := httptest.NewRequest("POST", "/api/example?key=SECRET", nil)
	res := httptest.NewRecorder()
	mux.ServeHTTP(s.diagnosticHTTP(res, req), req)
	if res.Code != 500 {
		t.Fatal(res.Code)
	}
	d.Close()
	b, err := os.ReadFile(filepath.Join(dir, "atlas-server.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for _, want := range []string{"command.ack.queued", "client=cafe-12", "seq=5", "campaign.snapshot.queued", "scenes=1", "http.request_failed", "route=\"POST /api/example\"", "status=500"} {
		if !strings.Contains(log, want) {
			t.Fatalf("missing %q: %s", want, log)
		}
	}
	for _, secret := range []string{"PRIVATE", "SECRET"} {
		if strings.Contains(log, secret) {
			t.Fatalf("unexpected sensitive text: %s", log)
		}
	}
}

func TestDiagnosticReasonAndProjectedWirePrivacy(t *testing.T) {
	for _, c := range []struct{ input, want string }{
		{"division by zero", "division by zero"},
		{"cost: платное действие доступно только в свой ход", "платное действие доступно только в свой ход"},
		{"персонаж не участвует в бою", "персонаж не участвует в бою"},
		{"cost: недостаточно ресурсов для действия", "недостаточно ресурсов для действия"},
		{"cost: ресурс действия недоступен: PRIVATE", "ресурс действия недоступен"},
		{"roll: division by zero", "division by zero"},
		{"unknown v0.4 action \"PRIVATE\"", "unknown v0.4 action %q"},
		{"PRIVATE_SECRET", "unclassified_error"},
	} {
		if got := diagnostics.Reason(c.input); got != c.want {
			t.Errorf("reason %q: got %q want %q", c.input, got, c.want)
		}
	}
	original := map[string]any{"type": "ack", "error": "action unavailable or calculation failed", "seq": uint64(11)}
	projected := diagnosticWire(original).(map[string]any)
	if _, ok := original["diagnosticReason"]; ok {
		t.Fatal("mutated shared message")
	}
	if projected["diagnosticReason"] != "action unavailable or calculation failed" {
		t.Fatalf("unexpected player reason %v", projected["diagnosticReason"])
	}
	if diagnosticWire(map[string]any{"type": "snapshot"}).(map[string]any)["diagnosticReason"] != nil {
		t.Fatal("successful snapshot modified")
	}
}

func TestDiagnosticObserverDisabled(t *testing.T) {
	log, err := diagnostics.New(t.TempDir(), slog.LevelWarn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(log.Close)
	s := &Server{diag: log}
	ss := &Session{}
	p := &peer{member: &Member{ID: "a"}}
	c := Command{Seq: 1, Type: "actionExecute"}
	if got := testing.AllocsPerRun(1000, func() {
		if s.beginDiagnosticOperation(ss, p, c) != nil {
			panic("unexpected observation")
		}
	}); got != 0 {
		t.Fatalf("disabled observer allocates: %f", got)
	}
}

func TestDiagnosticOperationAndCalculationFailure(t *testing.T) {
	dir := t.TempDir()
	d, err := diagnostics.New(dir, diagnostics.TraceLevel)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{diag: d}
	p := &peer{member: &Member{ID: "a"}, sceneID: "abcd"}
	ss := &Session{ID: "aaaa", Receipts: map[string]Receipt{}, Scenes: map[string]*Scene{"abcd": {Revision: 1, Elements: map[string]SceneElement{"beef": {ID: "beef", Transform: raster.Transform{Width: 10, Height: 20}}}}}}
	c := Command{Seq: 1, Type: "elementTransform", Client: "cafe", Element: SceneElement{ID: "beef", Transform: raster.Transform{Width: 30, Height: 40}}}
	observation := s.beginDiagnosticOperation(ss, p, c)
	if observation == nil {
		t.Fatal("missing observation")
	}
	ss.Scenes["abcd"].Elements["beef"] = c.Element
	ss.Scenes["abcd"].Revision++
	ss.Receipts["a:cafe"] = Receipt{Seq: 1}
	s.finishDiagnosticOperation(ss, p, c, observation)
	s.diagnosticActionResult(Command{Seq: 2, Client: "cafe"}, ActionExecutionResult{ActionID: "attack", Errors: []ActionExecutionIssue{{Operation: "roll", Message: "division by zero"}}}, fmt.Errorf("roll: division by zero"), time.Millisecond)
	d.Close()
	b, err := os.ReadFile(filepath.Join(dir, "atlas-server.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"operation.completed", "outcome=success", "element.transform.result", "action.evaluation_failed", "stage=roll", "division by zero"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q: %s", want, b)
		}
	}
}
