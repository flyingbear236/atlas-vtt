package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func loadProfileOutput(t *testing.T, variable string) string {
	t.Helper()
	output := os.Getenv(variable)
	if output == "" {
		t.Skipf("set %s to the output directory", variable)
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		t.Fatal(err)
	}
	return output
}

func writeLoadProfile(t *testing.T, output string, report map[string]any) {
	t.Helper()
	report["scenarioVersion"] = 1
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "results.json"), append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}

type accessProfileTiming struct {
	StartedAt  float64 `json:"startedAt"`
	AuthAt     float64 `json:"authAt"`
	SocketAt   float64 `json:"socketAt"`
	CampaignAt float64 `json:"campaignAt"`
	SceneAt    float64 `json:"sceneAt"`
	SheetAt    float64 `json:"sheetAt"`
	ReadyAt    float64 `json:"readyAt"`
	Throttled  int     `json:"throttled"`
	Traffic    struct {
		Requests int `json:"requests"`
		Bytes    int `json:"bytes"`
	} `json:"traffic"`
}

type accessProfileSample struct {
	Client        int     `json:"client"`
	StartOffsetMS float64 `json:"startOffsetMs"`
	LoginMS       float64 `json:"loginMs,omitempty"`
	SocketMS      float64 `json:"socketMs,omitempty"`
	CampaignMS    float64 `json:"campaignMs"`
	SceneMS       float64 `json:"sceneMs"`
	SheetMS       float64 `json:"sheetMs"`
	ReadyMS       float64 `json:"readyMs"`
	LoginRetries  int     `json:"loginRetries"`
	AssetRequests int     `json:"assetRequests"`
	AssetBytes    int     `json:"assetTransferBytes"`
}

func testAccessProfileWave(t *testing.T, pages []*profileCDP, schedule func(int, int64) string, login bool) []accessProfileSample {
	t.Helper()
	at := time.Now().Add(1500 * time.Millisecond).UnixMilli()
	for i, page := range pages {
		var scheduled bool
		combatProfileEval(t, page, schedule(i, at), &scheduled)
		if !scheduled {
			t.Fatalf("client %d did not schedule its access attempt", i)
		}
	}
	samples := make([]accessProfileSample, len(pages))
	for i, page := range pages {
		var timing accessProfileTiming
		combatProfileEval(t, page, "accessResult()", &timing)
		firstAt := timing.SocketAt
		if login {
			firstAt = timing.AuthAt
		}
		offset := timing.StartedAt - float64(at)
		if offset < -5 || offset > 500 || firstAt < timing.StartedAt ||
			timing.CampaignAt < firstAt || timing.SceneAt < timing.CampaignAt ||
			timing.SheetAt < timing.SceneAt || timing.ReadyAt < timing.SheetAt || len(page.Errors) > 0 {
			t.Fatalf("client %d: invalid wave timing %+v, browser errors %v", i, timing, page.Errors)
		}
		if login && timing.Traffic.Requests == 0 {
			t.Fatalf("client %d: no cold map requests", i)
		}
		sample := accessProfileSample{
			Client: i, StartOffsetMS: offset, CampaignMS: timing.CampaignAt - timing.StartedAt,
			SceneMS: timing.SceneAt - timing.StartedAt, SheetMS: timing.SheetAt - timing.StartedAt,
			ReadyMS: timing.ReadyAt - timing.StartedAt, LoginRetries: timing.Throttled,
			AssetRequests: timing.Traffic.Requests, AssetBytes: timing.Traffic.Bytes,
		}
		if login {
			sample.LoginMS = firstAt - timing.StartedAt
		} else {
			sample.SocketMS = firstAt - timing.StartedAt
		}
		samples[i] = sample
	}
	return samples
}

func TestProfileCampaignAccess(t *testing.T) {
	output := loadProfileOutput(t, "ATLAS_ACCESS_PROFILE")
	s := testServer(t, t.TempDir())
	sessionID, _, clients := combatProfileFixture(t, s, "Access", combatProfileMap(t, s))
	hostURL := loadProfileBrowserHost(t, s, combatProfileProbePath, 0)
	pages, browser := loadProfileBrowsers(t, output, hostURL, len(clients))
	configs := make([]json.RawMessage, len(clients))
	for i, client := range clients {
		config, err := json.Marshal(client)
		if err != nil {
			t.Fatal(err)
		}
		configs[i] = config
	}
	login := testAccessProfileWave(t, pages, func(i int, at int64) string {
		return fmt.Sprintf("loginAt(%d,%q,%s)", at, sessionID, configs[i])
	}, true)
	const reconnectWaves = 6
	reconnect := make([][]accessProfileSample, reconnectWaves)
	reconnectReady := make([]float64, 0, reconnectWaves*len(clients))
	for i := range reconnect {
		reconnect[i] = testAccessProfileWave(t, pages, func(_ int, at int64) string {
			return fmt.Sprintf("reconnectAt(%d)", at)
		}, false)
		for _, sample := range reconnect[i] {
			reconnectReady = append(reconnectReady, sample.ReadyMS)
		}
		t.Logf("reconnect wave %d/%d restored all %d clients", i+1, reconnectWaves, len(clients))
	}
	writeLoadProfile(t, output, map[string]any{
		"browser": browser, "viewport": "1440x1000 DPR1", "clients": len(clients), "mapEdge": 4096, "tokens": 40,
		"coldLogin": login, "reconnectWaves": reconnect, "reconnectReadyMs": stats(reconnectReady),
	})
	t.Logf("reconnect to ready (ms): %+v", stats(reconnectReady))
}
