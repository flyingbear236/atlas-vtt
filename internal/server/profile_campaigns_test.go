package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"planar/internal/identity"
	"planar/internal/raster"
)

type loadCampaign struct {
	sessionID, sceneID string
	accounts           []combatProfileClient
	sockets            []*websocket.Conn
	characters         []string
}

func dialLoadAccount(t *testing.T, url string, campaign *loadCampaign, account combatProfileClient) *websocket.Conn {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"name": account.Name, "password": account.Password})
	if err != nil {
		t.Fatal(err)
	}
	httpClient := http.Client{Timeout: 10 * time.Second}
	response, err := httpClient.Post(url+"/api/auth/login", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	cookies := response.Cookies()
	if response.StatusCode != http.StatusOK || len(cookies) != 1 || cookies[0].Name != identity.PlayerCookieName {
		t.Fatalf("load account login: %s", response.Status)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	cookie := cookies[0]
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+"/ws", http.Header{
		"Cookie": {cookie.Name + "=" + cookie.Value}, "Origin": {url},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	sendCommand(t, conn, map[string]string{"session": campaign.sessionID, "member": account.Member})
	home := read(t, conn, "campaignSnapshot")
	var identity Member
	if err := json.Unmarshal(home["you"], &identity); err != nil || identity.ID != account.Member || memberIsGM(&identity) != account.GM {
		t.Fatalf("wrong load account identity: %+v, %v", identity, err)
	}
	snapshot := subscribeSceneLoaded(t, conn, campaign.sceneID)
	var tokens map[string]Token
	if err := json.Unmarshal(snapshot["tokens"], &tokens); err != nil || len(tokens) != 40 {
		t.Fatalf("expected 40 load tokens, got %d: %v", len(tokens), err)
	}
	character := tokens[account.Token].CharacterInstanceID
	if character == "" {
		t.Fatal("load account has no assigned character")
	}
	watchLoadCharacter(t, conn, character, 1, 100)
	campaign.characters = append(campaign.characters, character)
	return conn
}

func watchLoadCharacter(t *testing.T, conn *websocket.Conn, character string, watch uint64, hp int64) {
	t.Helper()
	sendCommand(t, conn, Command{Type: "characterWatch", CharacterID: character, CharacterWatch: watch, CharacterDelta: true})
	message := read(t, conn, "characterSnapshot")
	var effective EffectiveCharacter
	if err := json.Unmarshal(message["effective"], &effective); err != nil || effective.ID != character ||
		effective.Resources["hp"].Current.Integer() != hp {
		t.Fatalf("character %s expected HP %d: %s (%v)", character, hp, message["effective"], err)
	}
}

type loadCampaignMessage struct {
	Type        string      `json:"type"`
	Client      string      `json:"client"`
	Seq         uint64      `json:"seq"`
	Error       string      `json:"error"`
	Message     string      `json:"message"`
	Replayed    bool        `json:"replayed"`
	ExecutionID string      `json:"executionId"`
	CharacterID string      `json:"characterId"`
	Action      ActionEvent `json:"action"`
	Event       ActionEvent `json:"event"`
}

type loadCampaignDelivery struct {
	ackAt, deltaAt time.Time
	actionID, hpID string
	seen           map[string]bool
	err            error
}

func receiveLoadRound(campaign *loadCampaign, index int, seq uint64, deadline time.Time) (result loadCampaignDelivery) {
	conn := campaign.sockets[index]
	if err := conn.SetReadDeadline(deadline); err != nil {
		result.err = err
		return
	}
	players := len(campaign.sockets) - 1
	if index == 0 {
		result.seen = make(map[string]bool, players)
	}
	for result.hpID == "" || (index == 0 && len(result.seen) < players) || (index != 0 && result.actionID == "") {
		var message loadCampaignMessage
		if err := conn.ReadJSON(&message); err != nil {
			result.err = err
			return
		}
		switch message.Type {
		case "ack":
			if index == 0 || message.Client != "campaign-load" || message.Seq != seq ||
				message.Error != "" || message.Replayed || message.Action.ExecutionID == "" ||
				message.Action.SceneID != campaign.sceneID || message.Action.CharacterID != campaign.characters[index] {
				result.err = fmt.Errorf("unexpected action receipt: %+v", message)
				return
			}
			result.ackAt, result.actionID = time.Now(), message.Action.ExecutionID
		case "characterDelta", "characterSnapshot":
			if message.CharacterID != campaign.characters[index] {
				result.err = fmt.Errorf("received another character's sheet: %s", message.CharacterID)
				return
			}
			if message.ExecutionID != "" && result.hpID == "" {
				result.deltaAt, result.hpID = time.Now(), message.ExecutionID
			}
		case "actionRoll":
			if message.Event.SceneID != campaign.sceneID || message.ExecutionID != message.Event.ExecutionID {
				result.err = fmt.Errorf("unexpected roll: %+v", message.Event)
				return
			}
			if index == 0 {
				result.seen[message.ExecutionID] = true
			}
		case "error", "fatal", "saveError", "storageError":
			result.err = fmt.Errorf("%s: %s (%s)", message.Type, message.Message, message.Error)
			return
		}
	}
	return
}

type loadCampaignSample struct {
	AckMS float64 `json:"ackMs"`
	HPMS  float64 `json:"remoteHpMs"`
}

func runLoadCampaignRound(t *testing.T, campaigns []loadCampaign, seq uint64, at time.Time) [][]loadCampaignSample {
	t.Helper()
	time.Sleep(time.Until(at))
	deadline := time.Now().Add(10 * time.Second)
	starts := make([][]time.Time, len(campaigns))
	deliveries := make([][]loadCampaignDelivery, len(campaigns))
	var ready sync.WaitGroup
	start := make(chan struct{})
	for c := range campaigns {
		campaign := &campaigns[c]
		deliveries[c] = make([]loadCampaignDelivery, len(campaign.sockets))
		starts[c] = make([]time.Time, len(campaign.sockets))
		for i, conn := range campaign.sockets {
			ready.Go(func() {
				<-start
				if i != 0 {
					next := i%(len(campaign.sockets)-1) + 1
					command := actionCommandWire{
						Type: "actionExecute", Client: "campaign-load", Seq: seq, SceneID: campaign.sceneID,
						Action: &ActionExecutionRequest{ActionID: "strike", CharacterID: campaign.characters[i],
							Target: &ActionInstanceRef{CharacterID: campaign.characters[next]}},
					}
					starts[c][i] = time.Now()
					if err := conn.SetWriteDeadline(deadline); err != nil {
						deliveries[c][i].err = err
						return
					}
					if err := conn.WriteJSON(command); err != nil {
						deliveries[c][i].err = err
						return
					}
				}
				deliveries[c][i] = receiveLoadRound(campaign, i, seq, deadline)
			})
		}
	}
	close(start)
	ready.Wait()

	samples := make([][]loadCampaignSample, len(campaigns))
	for c, clients := range deliveries {
		players := clients[1:]
		gm := clients[0]
		for i, client := range clients {
			if client.err != nil {
				t.Fatalf("round %d campaign %d client %d: %v", seq, c+1, i, client.err)
			}
		}
		for i, actor := range players {
			recipient := players[(i+1)%len(players)]
			if actor.actionID != recipient.hpID || !gm.seen[actor.actionID] || (i == len(players)-1 && gm.hpID != recipient.hpID) {
				t.Fatalf("round %d campaign %d actor %d: mismatched action, HP update, or GM broadcast", seq, c+1, i+1)
			}
			started := starts[c][i+1]
			samples[c] = append(samples[c], loadCampaignSample{
				AckMS: float64(actor.ackAt.Sub(started)) / float64(time.Millisecond),
				HPMS:  float64(recipient.deltaAt.Sub(started)) / float64(time.Millisecond),
			})
		}
	}
	return samples
}

func TestProfileConcurrentCampaigns(t *testing.T) {
	output := loadProfileOutput(t, "ATLAS_CAMPAIGNS_PROFILE")
	const warmup, rounds, interval = 3, 32, 500 * time.Millisecond
	rows := make([]map[string]any, 0, 2)
	for _, count := range []int{1, 3} {
		if !t.Run(fmt.Sprintf("%d-campaigns", count), func(t *testing.T) {
			s, err := newServer(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			campaigns := make([]loadCampaign, count)
			for i := range campaigns {
				campaign := &campaigns[i]
				campaign.sessionID, campaign.sceneID, campaign.accounts =
					combatProfileFixture(t, s, fmt.Sprintf("Campaign %d", i+1), raster.Asset{})
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan error, 1)
			go func() { stopped <- s.serve(ctx, listener) }()
			t.Cleanup(func() {
				cancel()
				if err := <-stopped; err != nil {
					t.Errorf("stop load server: %v", err)
				}
			})
			for i := range campaigns {
				campaign := &campaigns[i]
				for _, account := range campaign.accounts {
					conn := dialLoadAccount(t, "http://"+listener.Addr().String(), campaign, account)
					campaign.sockets = append(campaign.sockets, conn)
				}
			}
			start := time.Now()
			for i := range warmup {
				runLoadCampaignRound(t, campaigns, uint64(i+1), start.Add(time.Duration(i)*interval))
			}

			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			peak := before.HeapAlloc
			start = time.Now()
			samples := make([][]loadCampaignSample, count)
			overruns := 0
			for i := range rounds {
				at := start.Add(time.Duration(i) * interval)
				for c, batch := range runLoadCampaignRound(t, campaigns, uint64(warmup+i+1), at) {
					samples[c] = append(samples[c], batch...)
				}
				if time.Since(at) > interval {
					overruns++
				}
				runtime.ReadMemStats(&after)
				peak = max(peak, after.HeapAlloc)
			}
			elapsed := time.Since(start)
			var ack, hp []float64
			for c, campaign := range campaigns {
				for _, sample := range samples[c] {
					ack = append(ack, sample.AckMS)
					hp = append(hp, sample.HPMS)
				}
				for i, conn := range campaign.sockets {
					watchLoadCharacter(t, conn, campaign.characters[i], 2, 100-warmup-rounds)
				}
			}
			info, err := os.Stat(filepath.Join(s.root, "sessions.json"))
			if err != nil {
				t.Fatal(err)
			}
			rows = append(rows, map[string]any{
				"campaigns": count, "clientsPerCampaign": len(campaigns[0].sockets), "tokensPerCampaign": 40,
				"rounds": rounds, "warmupRounds": warmup, "roundIntervalMs": interval.Milliseconds(),
				"elapsedSeconds": elapsed.Seconds(), "overrunRounds": overruns,
				"ackMs": stats(ack), "remoteHpMs": stats(hp), "samplesByCampaign": samples,
				"persistedBytes": info.Size(), "allocatedBytesPerAction": (after.TotalAlloc - before.TotalAlloc) / uint64(len(ack)),
				"sampledPeakHeapBytes": peak, "gcCycles": after.NumGC - before.NumGC,
			})
			t.Logf("%d campaigns, %d actions, %d overrun rounds, ACK ms %+v, remote HP ms %+v", count, len(ack), overruns, stats(ack), stats(hp))
		}) {
			return
		}
	}
	writeLoadProfile(t, output, map[string]any{"rows": rows})
}
