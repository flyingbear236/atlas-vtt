package server

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestBrowserRulesetV04(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	credentials := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "Ruleset browser"})
	_, source := specZIP(t)
	archive := plainZIP(t, map[string][]byte{
		"rules/examples.toml": source,
		"party/trained.toml":  []byte(specSupplement),
	})
	importSpecZIP(t, f.host.URL, credentials, archive)
	ws := dialRaw(t, f.host.URL, credentials)
	home := read(t, ws, "campaignSnapshot")
	var scenes []SceneSummary
	if err := json.Unmarshal(home["scenes"], &scenes); err != nil || len(scenes) != 1 {
		t.Fatalf("campaign: %s", home)
	}
	subscribeDiceScene(t, ws, scenes[0].ID)
	linkSpecCharacter(t, ws, scenes[0].ID, "hero", 1)
	linkSpecCharacter(t, ws, scenes[0].ID, "trained", 2)
	addUploadedTestObject(t, f, credentials, scenes[0].ID, "Камень", 500, 200)
	ws.Close()
	f.server.mu.Lock()
	f.rng.values = []int{9, 3, 0}
	f.server.mu.Unlock()
	script, err := os.ReadFile("testdata/ruleset-v04/browser.js")
	if err != nil {
		t.Fatal(err)
	}
	runRulesetBrowser(t, chrome, f.host.URL, credentials, string(script))
}

func TestBrowserStatInspection(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	gm := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "Stat inspection"})
	player := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	archive, _ := specZIP(t)
	importSpecZIP(t, f.host.URL, gm, archive)
	ws := dialRaw(t, f.host.URL, gm)
	defer ws.Close()
	var scenes []SceneSummary
	if err := json.Unmarshal(read(t, ws, "campaignSnapshot")["scenes"], &scenes); err != nil || len(scenes) != 1 {
		t.Fatalf("campaign scenes: %v, %v", scenes, err)
	}
	sceneID := scenes[0].ID
	subscribeDiceScene(t, ws, sceneID)
	f.server.mu.Lock()
	playerID := f.server.sessions[gm["session"]].Keys[player["key"]]
	f.server.mu.Unlock()
	sendCommand(t, ws, Command{Type: "create", Client: "tokens", Seq: 1, SceneID: sceneID, CharacterID: "hero",
		Token: Token{X: 300, Y: 200, Size: 70, Opacity: 1, Color: "#ffffff", OwnerIDs: []string{playerID}},
	})
	if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
		t.Fatalf("link hero: %s", msg)
	}
	for role, credentials := range map[string]map[string]string{"gm": gm, "player": player} {
		t.Run(role, func(t *testing.T) {
			runRulesetBrowser(t, chrome, f.host.URL, credentials, browserStatInspection)
		})
	}
}

const browserStatInspection = `async credentials => {
 const query=selector=>document.querySelector(selector);
 const wait=async selector=>{
  for(let i=0;i<200;i++){
   const element=query(selector);if(element)return element;
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  const selected=[...document.querySelectorAll('#characterPanel [aria-selected="true"]')].map(tab=>tab.textContent);
  throw Error('Missing '+selector+' in '+selected.join(' / '));
 };
 (await wait('#resumeList button')).click();
 (await wait('.scene-card .primary')).click();
 (await wait('.token-row-main')).click();
 const health='#characterLayoutContent [data-sheet-item="stat:hp"]';
 const strength='#characterLayoutContent [data-sheet-item="stat:basic.strength"]';
 const toggle=await wait('#playerDetailsToggle');
 const player=!credentials.invite;
 const tip=await wait('.character-stat-inspection');
 const check=async (selector,detailed,technical,visible)=>{
  const sections='.character-action-section-tabs [role="tab"]';
  await wait('#characterPanel:not([inert]) #characterSummary:not([hidden]) .sheet-entry-stat');
  const count=document.querySelectorAll(sections).length;
  for(let i=0;i<count&&!query(selector);i++)document.querySelectorAll(sections)[i].click();
  const target=await wait(selector);
  if(player&&target.closest('[title]')?.title)throw Error('Native title on '+selector);
  const card=target.closest('.character-stat-card,.character-resource-card');
  card.dispatchEvent(new PointerEvent('pointerenter',{clientX:1100,clientY:300}));
  for(const part of visible)if(tip.hidden||!tip.textContent.includes(part))throw Error('Missing '+part+': '+tip.textContent);
  for(const part of technical)if(tip.textContent.includes(part)!==detailed)throw Error('Unexpected detail '+part+': '+tip.textContent);
  card.dispatchEvent(new PointerEvent('pointerleave'));
  if(!tip.hidden)throw Error('Inspection still open after pointer exit');
 };
 for(const detailed of player?[false,true,false]:[true]){
  if(player&&(toggle.getAttribute('aria-pressed')==='true')!==detailed)toggle.click();
  await check(health+' .character-resource-step',detailed,['stat.hp','integer','Default: 100'],['Здоровье','Ресурс','Текущее: 85']);
  await check(strength+' .character-stat-derived-value',detailed,['stat.basic.strength','integer','Default: 16','floor((value - 10) / 2)'],['Сила','Стат','Физическая сила персонажа','Текущее: 18']);
 }
 if(player){
  (await wait('#characterMechanicsToggle')).click();
  await wait('#characterPanel.character-sheet-editing');
  await check(health+' .character-resource-value-input',false,['stat.hp','integer','Default: 100'],['Здоровье','Текущее: 85']);
 }
 return true;
}`

func runRulesetBrowser(t *testing.T, chrome, url string, credentials map[string]string, script string) {
	t.Helper()
	browser := startTestChrome(t, chrome, "", "", 10*time.Second, "--no-sandbox", "--disable-background-networking")
	defer browser.close()
	page := profileDial(t, browser.pageURL(""))
	page.call("Runtime.enable", map[string]any{})
	page.call("Page.enable", map[string]any{})
	page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
	seed, err := json.Marshal(credentials)
	if err != nil {
		t.Fatal(err)
	}
	page.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "localStorage.setItem('atlas-sessions',JSON.stringify([" + string(seed) + "]));localStorage.setItem('atlas-dice-animation','off');"})
	navigateBrowser(t, page.call, url, false, func() []string { return page.Errors })
	if result := page.eval("(" + script + ")(" + string(seed) + ")"); string(result) != "true" {
		t.Fatalf("Ruleset browser scenario: %s; exceptions: %v", result, page.Errors)
	}
	if len(page.Errors) > 0 {
		t.Fatalf("Browser exceptions: %v", page.Errors)
	}
}
