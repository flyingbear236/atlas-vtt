package server

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

type soloDiceAttempt struct {
	Phase               string  `json:"phase"`
	ClickAt             float64 `json:"clickAt"`
	Disabled            bool    `json:"disabled"`
	RendererReady       bool    `json:"rendererReady"`
	AnimationsPending   int     `json:"animationsPending"`
	AnimationRunning    bool    `json:"animationRunning"`
	SentAt              float64 `json:"sentAt,omitempty"`
	Sends               int     `json:"sends,omitempty"`
	LiveAt              float64 `json:"liveAt,omitempty"`
	EventID             string  `json:"eventId,omitempty"`
	AckAt               float64 `json:"ackAt,omitempty"`
	AckID               string  `json:"ackId,omitempty"`
	ReceiptError        string  `json:"receiptError,omitempty"`
	QueueDepth          int     `json:"queueDepth,omitempty"`
	PendingAfterEnqueue int     `json:"pendingAfterEnqueue,omitempty"`
	BusyAtArrival       bool    `json:"busyAtArrival,omitempty"`
	EnqueuedAt          float64 `json:"enqueuedAt,omitempty"`
	Animated            *bool   `json:"animated,omitempty"`
	RenderAt            float64 `json:"renderAt,omitempty"`
	BoxRollAt           float64 `json:"boxRollAt,omitempty"`
	SimulationMS        float64 `json:"simulationMs,omitempty"`
	FrameAt             float64 `json:"frameAt,omitempty"`
	SoundReadyAtFrame   *bool   `json:"soundReadyAtFrame,omitempty"`
	TotalAt             float64 `json:"totalAt,omitempty"`
	DisplayedTotal      int     `json:"displayedTotal,omitempty"`
	ExpectedTotal       int     `json:"expectedTotal,omitempty"`
	RendererError       string  `json:"rendererError,omitempty"`
}

type soloDiceBrowserReport struct {
	SceneAt         float64           `json:"sceneAt"`
	WarmupStartedAt float64           `json:"warmupStartedAt"`
	WarmupReadyAt   float64           `json:"warmupReadyAt"`
	Attempts        []soloDiceAttempt `json:"attempts"`
	Errors          []string          `json:"errors"`
	Failure         string            `json:"failure"`
}

func summarizeSoloDice(attempts []soloDiceAttempt) map[string]any {
	disabled, confirmed, bypassed, frames, peakPending := 0, 0, 0, 0, 0
	durations := map[string][]float64{}
	add := func(name string, from, to float64) {
		if from > 0 && to >= from {
			durations[name] = append(durations[name], to-from)
		}
	}
	for _, row := range attempts {
		peakPending = max(peakPending, row.AnimationsPending, row.QueueDepth, row.PendingAfterEnqueue)
		if row.Disabled {
			disabled++
			continue
		}
		if row.AckAt > 0 && row.ReceiptError == "" {
			confirmed++
		}
		if row.Animated != nil && !*row.Animated {
			bypassed++
		}
		if row.FrameAt > 0 {
			frames++
		}
		add("clickToSendMs", row.ClickAt, row.SentAt)
		add("sendToRollEventMs", row.SentAt, row.LiveAt)
		add("clickToAckMs", row.ClickAt, row.AckAt)
		add("rollEventToRenderMs", row.LiveAt, row.RenderAt)
		add("rendererInitWaitMs", row.RenderAt, row.BoxRollAt)
		add("boxRollToFrameMs", row.BoxRollAt, row.FrameAt)
		add("rollEventToFrameMs", row.LiveAt, row.FrameAt)
		add("clickToFrameMs", row.ClickAt, row.FrameAt)
		add("clickToTotalMs", row.ClickAt, row.TotalAt)
		if row.BoxRollAt > 0 {
			durations["physicsSimulationMs"] = append(durations["physicsSimulationMs"], row.SimulationMS)
		}
	}
	metrics := make(map[string]map[string]float64, len(durations))
	for name, values := range durations {
		metrics[name] = stats(values)
	}
	return map[string]any{
		"clicks": len(attempts), "disabledClicks": disabled, "confirmedRolls": confirmed,
		"rollsWithFrame": frames, "animationsBypassed": bypassed, "peakObservedPending": peakPending,
		"latency": metrics,
	}
}

func TestProfileSoloDice(t *testing.T) {
	output := loadProfileOutput(t, "ATLAS_SOLO_DICE_PROFILE")
	s := testServer(t, t.TempDir())
	sessionID, sceneID, clients := combatProfileFixture(t, s, "Solo dice", combatProfileMap(t, s))
	hostURL := loadProfileBrowserHost(t, s, "testdata/profile-solo-dice/browser.js", 0)
	pages, browser := loadProfileBrowsers(t, output, hostURL, 1)
	page := pages[0]
	eval := func(method string, target any) {
		t.Helper()
		if err := json.Unmarshal(page.eval("globalThis.__atlasSoloDice."+method), target); err != nil {
			t.Fatalf("solo dice probe %s: %v", method, err)
		}
	}
	account, err := json.Marshal(clients[0])
	if err != nil {
		t.Fatal(err)
	}
	const idleRolls, idleGapMS, burstClicks, burstGapMS = 10, 1500, 16, 120
	var started bool
	eval(fmt.Sprintf("start(%q,%q,%s,%d,%d,%d,%d)", sessionID, sceneID, account, idleRolls, idleGapMS, burstClicks, burstGapMS), &started)
	if !started {
		t.Fatal("solo dice profile did not start")
	}
	var status struct {
		Phase string `json:"phase"`
		Done  bool   `json:"done"`
	}
	phase := ""
	for deadline := time.Now().Add(9 * time.Minute); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		eval("status()", &status)
		if status.Phase != phase {
			phase = status.Phase
			t.Logf("solo dice phase: %s", phase)
		}
		if status.Done {
			break
		}
	}
	var report soloDiceBrowserReport
	eval("report()", &report)
	byPhase := make(map[string][]soloDiceAttempt)
	seen := make(map[string]bool)
	for i, row := range report.Attempts {
		byPhase[row.Phase] = append(byPhase[row.Phase], row)
		if row.Disabled && row.Phase == "burst" {
			if row.SentAt > 0 {
				t.Errorf("disabled click %d sent a roll", i+1)
			}
			continue
		}
		if row.Disabled || row.ClickAt < report.SceneAt || row.SentAt < row.ClickAt || row.LiveAt < row.SentAt || row.AckAt < row.LiveAt ||
			row.EventID == "" || seen[row.EventID] || row.AckID != row.EventID || row.Sends != 1 || row.ReceiptError != "" ||
			row.TotalAt < row.LiveAt || row.DisplayedTotal != row.ExpectedTotal || row.ExpectedTotal < 1 || row.ExpectedTotal > 20 {
			t.Errorf("click %d: missing or invalid roll result: %+v", i+1, row)
		}
		seen[row.EventID] = true
		if row.RendererError != "" || row.Animated == nil || row.EnqueuedAt < row.LiveAt {
			t.Errorf("click %d: unexpected animation outcome: %+v", i+1, row)
			continue
		}
		if !*row.Animated {
			if row.Phase != "burst" || row.FrameAt != 0 {
				t.Errorf("click %d: unexpectedly bypassed animation: %+v", i+1, row)
			}
			continue
		}
		if row.RenderAt < row.EnqueuedAt || row.BoxRollAt < row.RenderAt || row.FrameAt < row.BoxRollAt || row.TotalAt < row.FrameAt {
			t.Errorf("click %d: missing or invalid animation timing: %+v", i+1, row)
		}
	}
	phases := make(map[string]any, 3)
	for _, expected := range []struct {
		name   string
		clicks int
	}{{"initial", 1}, {"idle", idleRolls}, {"burst", burstClicks}} {
		rows := byPhase[expected.name]
		if len(rows) != expected.clicks {
			t.Errorf("%s: got %d clicks, expected %d", expected.name, len(rows), expected.clicks)
		}
		summary := summarizeSoloDice(rows)
		phases[expected.name] = summary
		metrics := summary["latency"].(map[string]map[string]float64)
		t.Logf("%s: %d clicks, %v frames, %v disabled, %v animations bypassed, click→first frame (ms) %+v",
			expected.name, len(rows), summary["rollsWithFrame"], summary["disabledClicks"], summary["animationsBypassed"], metrics["clickToFrameMs"])
	}
	if !status.Done || report.Failure != "" || len(report.Errors) > 0 || len(page.Errors) > 0 ||
		report.SceneAt <= 0 || report.WarmupStartedAt <= 0 || report.WarmupReadyAt < report.WarmupStartedAt {
		t.Errorf("solo dice probe incomplete: phase=%s done=%t failure=%q probe errors=%v browser errors=%v",
			status.Phase, status.Done, report.Failure, report.Errors, page.Errors)
	}
	writeLoadProfile(t, output, map[string]any{
		"browser": browser, "viewport": "1440x1000 DPR1", "clients": 1, "formula": "1d20",
		"mapEdge": 4096, "tokens": 40, "idleGapMs": idleGapMS, "burstGapMs": burstGapMS,
		"measurements": report, "phases": phases,
	})
}
