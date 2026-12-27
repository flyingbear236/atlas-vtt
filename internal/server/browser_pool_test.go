package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowserPoolSelection(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	gm := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "Социальная проверка"})
	player := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Адель"})
	importSpecZIP(t, f.host.URL, gm, plainZIP(t, map[string][]byte{"social.toml": []byte(r1Read(t, poolExample))}))
	ws := dialRaw(t, f.host.URL, gm)
	defer ws.Close()
	var scenes []SceneSummary
	if err := json.Unmarshal(read(t, ws, "campaignSnapshot")["scenes"], &scenes); err != nil || len(scenes) != 1 {
		t.Fatal(err)
	}
	scene := scenes[0].ID
	subscribeDiceScene(t, ws, scene)
	f.server.mu.Lock()
	ss := f.server.sessions[gm["session"]]
	owner := ss.Keys[player["key"]]
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{4, 2, 1, 3, 0, 9, 9}
	f.server.mu.Unlock()
	sendCommand(t, ws, Command{Type: "create", Client: "pool", Seq: 1, SceneID: scene, CharacterID: "hero",
		Token: Token{X: 300, Y: 200, Size: 70, Opacity: 1, Color: "#ffffff", OwnerIDs: []string{owner}}})
	if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
		t.Fatal(msg)
	}
	browser := startTestChrome(t, chrome, "", "", 10*time.Second, "--no-sandbox", "--disable-background-networking")
	defer browser.close()
	page := profileDial(t, browser.pageURL(""))
	page.call("Runtime.enable", map[string]any{})
	page.call("Page.enable", map[string]any{})
	size := func(w, h int) {
		page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false})
	}
	size(1440, 1000)
	seed, _ := json.Marshal(player)
	page.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "localStorage.setItem('atlas-sessions',JSON.stringify([" + string(seed) + "]));localStorage.setItem('atlas-dice-animation','off');"})
	navigateBrowser(t, page.call, f.host.URL, false, func() []string { return page.Errors })
	capture := func(name string) {
		if dir := os.Getenv("ATLAS_POOL_SCREENSHOTS"); dir != "" {
			var shot struct{ Data string }
			json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot)
			if err := writeScreenshot(filepath.Join(dir, name+".png"), shot.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	run := func(js string) {
		t.Helper()
		if result := page.eval("(async()=>{" + js + ";return true})()"); string(result) != "true" || len(page.Errors) > 0 {
			t.Fatal(string(result), page.Errors)
		}
	}
	run(`
 window.q=s=>document.querySelector(s);
 window.wait=async(fn,label)=>{
  for(let i=0;i<120;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,50));}
  throw Error(label+' '+(q('.rollbox')?.innerText||q('#characterLayoutContent')?.innerText||document.body.innerText).slice(-600));
 };
 window.click=async s=>(await wait(()=>q(s),s)).click();
 await click('#resumeList button');await click('.scene-card .primary');
 await click('.token-row .token-row-main');
 await click('#characterLayoutTabs [data-tab-id="actions"]');
 const card=await wait(()=>q('[data-action-id="persuade"]'),'skill');
 (card.querySelector('.action-phase-button:not(:disabled)')||card.querySelector('.character-source-roll-content')).click();
 await wait(()=>q('.rollbox .choices .primary')?.textContent.includes('5d10'),'pool preview');
 await click('#characterClose');
 await click('.rollbox .choices .primary');
 window.dice=()=>[...document.querySelectorAll('.pool button.pool-die')];
 await wait(()=>dice().length===3,'editable dice');
 if(q('#characterClose')?.offsetWidth||document.querySelectorAll('.pool-die').length!==5||!q('.pool .primary').disabled||!q('.pool').innerText.includes('Провал с проявлением Зверя'))throw Error(q('.rollbox').outerHTML);
 dice()[0].click();dice()[1].click();dice()[0].click();dice()[2].click();
 if(!q('.pool').innerText.includes('2 из 3')||!q('.pool').innerText.includes('1 Сила воли'))throw Error(q('.pool').innerText);
 await click('.rollbox header button');
 if(q('.pool'))throw Error('fold left controls');
 await click('.rollbox header button');
 if(!q('.pool').innerText.includes('2 из 3'))throw Error('lost selection');
 `)
	capture("pool-wide")
	size(800, 650)
	run(`
 await new Promise(r=>setTimeout(r,120));
 const box=q('.rollbox');
 if(box.scrollWidth>box.clientWidth||q('.roll-hud').scrollWidth>q('.roll-hud').clientWidth)throw Error('overflow');
 `)
	capture("pool-narrow")
	run(`
 await click('.pool .primary');
 await wait(()=>q('.rollbox')?.innerText.includes('Обычный критический успех'),'final flags');
 await click('#diceJournalToggle');
 await wait(()=>q('#diceJournal')?.textContent.includes('3 → 10')&&q('#diceJournal')?.textContent.includes('2 → 10'),'accepted faces');
 `)
	capture("pool-final")
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(ss.PendingActions) != 0 || f.rng.next != 7 || ss.CharacterInstances["hero"].ResourceCurrent["will"].Integer() != 0 {
		t.Fatal("incorrect pool commit", f.rng.next)
	}
}

func TestBrowserLargePool(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	src := strings.NewReplacer("default = 5", "default = 97", "Обычные", strings.Repeat("Группа", 28), "Социальная проверка", strings.Repeat("Испытание ", 17)+"сил").Replace(poolCheckExample(t, false))
	f := checkFixture(t, src, false, make([]int, 97)...)
	a := actionConnection(t, f, f.alice)
	defer a.Close()
	sendCommand(t, a, actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "alpha", Seq: 1, Action: poolRequest("social")})
	actionACK(t, a, false)
	runRulesetBrowser(t, chrome, f.host.URL, f.alice, `async()=>{
 const wait=async find=>{
  for(let n=0;n<100;n++){const found=find();if(found)return found;await new Promise(r=>setTimeout(r,50));}
  throw Error(document.body.innerText.slice(-450));
 };
 const q=s=>document.querySelector(s);
 (await wait(()=>q('#resumeList button'))).click();
 (await wait(()=>[...document.querySelectorAll('.scene-card')].find(e=>e.textContent.includes('Scene A'))?.querySelector('.primary'))).click();
 const keep=await wait(()=>q('.pool .quiet'));
 const stack=q('.roll-hud');
 if(stack.scrollWidth>stack.clientWidth||stack.scrollHeight<=stack.clientHeight||document.querySelectorAll('.pool-die').length!==97)throw Error('overflow');
 const buttons=document.querySelectorAll('button.pool-die');
 for(const b of [...buttons].slice(0,3))b.click();
 if(!buttons[3].disabled||!q('.pool').innerText.includes('3 из 3'))throw Error('limit');
 keep.scrollIntoView({block:'center'});
 if(keep.getBoundingClientRect().bottom>innerHeight)throw Error('hidden skip');
 keep.click();
 await wait(()=>q('.rollbox')?.textContent.includes('Оставлен исходный результат'));
 return true;
 }`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(f.session.PendingActions) > 0 || f.rng.next != 97 || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Type() != "" {
		t.Fatal("skip charged")
	}
}
