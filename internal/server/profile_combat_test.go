package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"planar/internal/identity"
	"planar/internal/maptools"
	"planar/internal/raster"
	"planar/internal/testutil"
	"planar/web"
)

const combatProfileRules = `
[stat.hp]
name = "Здоровье"
default = 100
resource = true

[stat.defense]
name = "Защита"
default = 10

[stat.movement]
name = "Перемещение"
type = "integer"
default = 9000
resource = true
movement = true

[effect.stagger]
application = ['equipment', 'character', 'action', 'area']
name = "Пошатнулся"
target = "stat.defense"
formula = "target - 1"

[action.strike]
name = "Удар"
target = "select(character)"
roll = "1d6"
apply = { path = "target.stat.hp.current", formula = "value - 1" }
grant = { effect = "effect.stagger", duration = 12 }
`

type combatProfileClient struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Member   string `json:"member"`
	Token    string `json:"token"`
	GM       bool   `json:"gm"`
}

func combatProfileMap(t *testing.T, s *Server) raster.Asset {
	t.Helper()
	mapPath := filepath.Join(t.TempDir(), "battlefield.png")
	if err := testutil.ProfilePNG(mapPath, 4096, 4096, 8); err != nil {
		t.Fatal(err)
	}
	png, err := os.ReadFile(mapPath)
	if err != nil {
		t.Fatal(err)
	}
	asset, err := raster.Prepare(s.root, png, raster.AssetKindScene)
	if err != nil {
		t.Fatal(err)
	}
	return asset
}

func combatProfileFixture(t *testing.T, s *Server, name string, asset raster.Asset) (string, string, []combatProfileClient) {
	t.Helper()
	scene := newScene(id(), "Battlefield")
	scene.Published = true
	scene.Bounds.Width, scene.Bounds.Height = 4096, 4096
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .05, CellSize: 30}
	floor := firstFloorID(scene)
	tokenLayer := layerIDByKind(scene, floor, layerKindTokens)
	session := &Session{
		ID: id(), Name: name, Invite: id(), Members: map[string]*Member{}, Keys: map[string]string{},
		Scenes: map[string]*Scene{scene.ID: scene}, Assets: map[string]raster.Asset{},
		CampaignRevision: 1, CharacterRevision: 1, RegistryRevision: 1, LibraryRevision: 1,
	}
	if asset.ID != "" {
		session.Assets[asset.ID] = asset
		scene.Elements["battlefield"] = SceneElement{
			ID: "battlefield", Name: "Battlefield", FloorID: floor, LayerID: layerIDByKind(scene, floor, layerKindVisual),
			AssetID: asset.ID, Transform: raster.Transform{Width: 4096, Height: 4096}, Visible: true, Opacity: 1,
		}
	}

	const playerCount = 4
	clients := make([]combatProfileClient, playerCount+1)
	var rules strings.Builder
	rules.WriteString(combatProfileRules)
	accounts := make(map[string]*playerAccount, len(clients))
	for i := range clients {
		c := &clients[i]
		*c = combatProfileClient{Name: fmt.Sprintf("%s player %d", name, i), Password: id(), Member: id(), GM: i == 0}
		role := "player"
		if c.GM {
			role = "gm"
		}
		session.Members[c.Member] = &Member{ID: c.Member, Name: c.Name, Role: role, GM: c.GM}
		accounts[id()] = &playerAccount{
			Name: c.Name, Password: identity.HashPassword(c.Password, id()), Version: id(), Admin: c.GM,
			Members: map[string]string{session.ID: c.Member},
		}
		if c.GM {
			continue
		}
		character := fmt.Sprintf("fighter_%d", i)
		c.Token = fmt.Sprintf("fighter-%d", i)
		fmt.Fprintf(&rules, "\n[character.%s]\nname = %q\nactions = ['action.strike']\n", character, c.Name)
		scene.Tokens[c.Token] = Token{
			ID: c.Token, Name: c.Name, CharacterInstanceID: character, OwnerIDs: []string{c.Member},
			FloorID: floor, LayerID: tokenLayer, X: float64(1630 + 140*i), Y: 1900, Size: 96, Color: "#9fc6a4", Opacity: 1,
		}
		scene.Initiative.Entries = append(scene.Initiative.Entries, maptools.InitiativeEntry{TokenID: c.Token, Score: float64(20 - i)})
	}
	clients[0].Token = clients[1].Token // The GM watches the first player's sheet.
	var err error
	session.Ruleset, err = CompileRulesetFiles(map[string]string{"combat.toml": rules.String()})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rollRegistry(session)
	if err != nil {
		t.Fatal(err)
	}
	session.CharacterInstances, err = seedRulesetCharacters(nil, nil, session.Ruleset, registry)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 36 {
		addBrowserToken(session, scene, Token{
			ID: fmt.Sprintf("npc-%02d", i), Name: fmt.Sprintf("NPC %02d", i+1), FloorID: floor, LayerID: tokenLayer,
			X: float64(1250 + i%9*185), Y: float64(2200 + i/9*160), Size: 84, Color: "#c6a49f", Opacity: 1,
		})
	}
	initializeSessionCharacterCollections(session)
	rebuildCharacterReferences(session)
	scene.rebuildRuntime()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[session.ID] = session
	for accountID, account := range accounts {
		s.players.Accounts[accountID] = account
	}
	if err := s.initPlayerAuth(); err != nil {
		t.Fatal(err)
	}
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	return session.ID, scene.ID, clients
}

type combatProfileStrike struct {
	ID         string  `json:"id"`
	Cold       bool    `json:"cold"`
	SoundReady bool    `json:"soundReadyAtFirstFrame"`
	StartedAt  float64 `json:"startedAt"`
	AckAt      float64 `json:"ackAt"`
	FrameAt    float64 `json:"frameAt"`
	ResultAt   float64 `json:"resultAt"`
}

func combatProfileEval(t *testing.T, page *profileCDP, expression string, result any) {
	t.Helper()
	raw := page.eval("globalThis.__atlasCombatProfile." + expression)
	if err := json.Unmarshal(raw, result); err != nil {
		t.Fatalf("%s: %v (%s)", expression, err, raw)
	}
}

const combatProfileProbePath = "testdata/profile-combat/browser.js"

func loadProfileBrowserHost(t *testing.T, s *Server, probePath string, audioDelay time.Duration) string {
	t.Helper()
	probe, err := os.ReadFile(probePath)
	if err != nil {
		t.Fatal(err)
	}
	app, err := web.Files.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	startTestActors(t, s)
	base := s.routes()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /app.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(app)
		w.Write(probe)
	})
	if audioDelay > 0 {
		mux.HandleFunc("GET /dice-assets/sounds/", func(w http.ResponseWriter, r *http.Request) {
			timer := time.NewTimer(audioDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
				base.ServeHTTP(w, r)
			case <-r.Context().Done():
			}
		})
	}
	mux.Handle("/", base)
	host := httptest.NewServer(mux)
	t.Cleanup(host.Close)
	return host.URL
}

func loadProfileBrowsers(t *testing.T, output, hostURL string, count int) ([]*profileCDP, json.RawMessage) {
	t.Helper()
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Fatal("ATLAS_CHROME required")
	}
	pages := make([]*profileCDP, count)
	var browserVersion json.RawMessage
	for i := range pages {
		browser := startTestChrome(t, chrome, output, fmt.Sprintf("browser-%d.log", i), 20*time.Second,
			append([]string{"--no-sandbox", "--disable-background-networking", "--autoplay-policy=no-user-gesture-required"}, profileChromeArgs...)...)
		page := profileDial(t, browser.pageURL(""))
		pages[i] = page
		page.call("Runtime.enable", nil)
		page.call("Page.enable", nil)
		page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
		if i == 0 {
			browserVersion = profileDial(t, browser.wsURL).call("Browser.getVersion", nil)
		}
		navigateBrowser(t, page.call, hostURL, false, func() []string { return page.Errors })
	}
	return pages, browserVersion
}

// Each Chrome has its own profile, login, cookie and WebSocket.
func TestProfileCombat(t *testing.T) {
	output := loadProfileOutput(t, "ATLAS_COMBAT_PROFILE")
	s := testServer(t, t.TempDir())
	sessionID, _, clients := combatProfileFixture(t, s, "Combat", combatProfileMap(t, s))
	const audioDelay = 2 * time.Second
	hostURL := loadProfileBrowserHost(t, s, combatProfileProbePath, audioDelay)
	pages, browserVersion := loadProfileBrowsers(t, output, hostURL, len(clients))
	for i, client := range clients {
		config, err := json.Marshal(client)
		if err != nil {
			t.Fatal(err)
		}
		var ready bool
		combatProfileEval(t, pages[i], fmt.Sprintf("join(%q,%s,true)", sessionID, config), &ready)
		if !ready {
			t.Fatalf("client %d did not enter the battlefield", i)
		}
	}

	type strikeResult struct {
		Turn       int     `json:"turn"`
		Actor      int     `json:"actor"`
		Target     int     `json:"target"`
		ID         string  `json:"id"`
		Cold       bool    `json:"cold"`
		SoundReady bool    `json:"soundReadyAtFirstFrame"`
		AckMS      float64 `json:"ackMs"`
		FrameMS    float64 `json:"frameMs"`
		ResultMS   float64 `json:"resultMs"`
		HPMS       float64 `json:"hpMs"`
	}
	const turns, turnInterval = 20, 15 * time.Second
	players := pages[1:]
	plannedDuration := turns * turnInterval
	start := time.Now()
	results := make([]strikeResult, 0, 2*turns-1)
	seen := make(map[string]bool, cap(results))
	overlappingTurns := 0
	var ready bool
	for _, page := range pages {
		combatProfileEval(t, page, "startFrames()", &ready)
	}
	for turn := range turns {
		active := turn % len(players)
		token := clients[active+1].Token
		combatProfileEval(t, pages[0], fmt.Sprintf("advance(%q,%t)", token, turn == 0), &ready)
		combatProfileEval(t, players[active], fmt.Sprintf("move(%t)", (turn/len(players))%2 == 0), &ready)
		t.Logf("combat turn %d/%d, active player %d", turn+1, turns, active+1)

		actors := []int{active}
		if turn > 0 {
			actors = append(actors, (active+2)%len(players))
		}
		for _, actor := range actors {
			target := (actor + 1) % len(players)
			combatProfileEval(t, players[target], "observeHP()", &ready)
			combatProfileEval(t, players[actor], "aim()", &ready)
		}
		launchAt := time.Now().Add(500 * time.Millisecond).UnixMilli()
		for _, actor := range actors {
			target := (actor + 1) % len(players)
			combatProfileEval(t, players[actor], fmt.Sprintf("strikeAt(%q,%d)", clients[target+1].Token, launchAt), &ready)
		}
		var firstStrike combatProfileStrike
		for i, actor := range actors {
			target := (actor + 1) % len(players)
			var strike combatProfileStrike
			combatProfileEval(t, players[actor], "strikeResult()", &strike)
			var hp struct {
				ID string  `json:"id"`
				At float64 `json:"at"`
			}
			combatProfileEval(t, players[target], "hpResult()", &hp)
			if strike.ID == "" || seen[strike.ID] || strike.ID != hp.ID ||
				strike.StartedAt <= 0 || strike.AckAt < strike.StartedAt || strike.FrameAt < strike.StartedAt ||
				strike.ResultAt < strike.FrameAt || hp.At < strike.StartedAt || strike.Cold != (turn == 0) {
				t.Fatalf("turn %d player %d: invalid or unmatched strike %+v, HP observation %+v", turn+1, actor+1, strike, hp)
			}
			seen[strike.ID] = true
			if i == 0 {
				firstStrike = strike
			} else if strike.StartedAt < firstStrike.ResultAt && firstStrike.StartedAt < strike.ResultAt {
				overlappingTurns++
			}
			results = append(results, strikeResult{
				Turn: turn + 1, Actor: actor + 1, Target: target + 1, ID: strike.ID, Cold: strike.Cold, SoundReady: strike.SoundReady,
				AckMS: strike.AckAt - strike.StartedAt, FrameMS: strike.FrameAt - strike.StartedAt,
				ResultMS: strike.ResultAt - strike.StartedAt, HPMS: hp.At - strike.StartedAt,
			})
		}
		time.Sleep(time.Until(start.Add(time.Duration(turn+1) * turnInterval)))
	}
	if overlappingTurns == 0 {
		t.Error("no player strikes overlapped")
	}

	warm := map[string][]float64{"ackMs": {}, "frameMs": {}, "resultMs": {}, "hpMs": {}}
	for _, strike := range results[1:] {
		warm["ackMs"] = append(warm["ackMs"], strike.AckMS)
		warm["frameMs"] = append(warm["frameMs"], strike.FrameMS)
		warm["resultMs"] = append(warm["resultMs"], strike.ResultMS)
		warm["hpMs"] = append(warm["hpMs"], strike.HPMS)
	}
	warmStats := make(map[string]map[string]float64, len(warm))
	for name, samples := range warm {
		warmStats[name] = stats(samples)
	}
	type frameResult struct {
		Samples int     `json:"samples"`
		P95MS   float64 `json:"p95Ms"`
		MaxMS   float64 `json:"maxMs"`
	}
	frames := make([]frameResult, len(pages))
	for i, page := range pages {
		combatProfileEval(t, page, "finish()", &frames[i])
		if frames[i].Samples == 0 || len(page.Errors) > 0 {
			t.Errorf("client %d: frame samples=%d, browser errors=%v", i, frames[i].Samples, page.Errors)
		}
	}
	report := map[string]any{
		"browser": browserVersion, "viewport": "1440x1000 DPR1", "clients": len(pages), "tokens": 40,
		"plannedSeconds": plannedDuration.Seconds(), "elapsedSeconds": time.Since(start).Seconds(),
		"audioDelayMs": audioDelay.Milliseconds(), "coldStrike": results[0], "warmStats": warmStats,
		"strikes": results, "overlappingTurns": overlappingTurns, "canvasDrawsByClient": frames,
	}
	writeLoadProfile(t, output, report)
	t.Logf("%d strikes, cold=%+v, warm=%+v, canvas draws by client=%+v", len(results), results[0], warmStats, frames)
}
