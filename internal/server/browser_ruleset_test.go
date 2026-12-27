package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestBrowserWorkingDNDWeapon(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	gm := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "D&D weapon"})
	player := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	files := workingDNDEntries(t)
	name := filepath.Base(workingDNDPath)
	files[name] = []byte(strings.Replace(string(files[name]), "stat.sneak.base = true", "stat.sneak.base = true\nstat.hide_dc.base = 15", 1))
	importSpecZIP(t, f.host.URL, gm, plainZIP(t, files))
	ws := dialRaw(t, f.host.URL, gm)
	defer ws.Close()
	var scenes []SceneSummary
	if err := json.Unmarshal(read(t, ws, "campaignSnapshot")["scenes"], &scenes); err != nil || len(scenes) != 1 {
		t.Fatalf("campaign scenes: %v, %v", scenes, err)
	}
	scene := scenes[0].ID
	subscribeDiceScene(t, ws, scene)
	f.server.mu.Lock()
	ss := f.server.sessions[gm["session"]]
	owner := ss.Keys[player["key"]]
	ss.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = []int{19, 0, 1, 2, 3, 4}
	f.server.mu.Unlock()
	sendCommand(t, ws, Command{Type: "create", Client: "weapons", Seq: 1, SceneID: scene, CharacterID: "iska",
		Token: Token{X: 300, Y: 200, Size: 70, Opacity: 1, Color: "#ffffff", OwnerIDs: []string{owner}},
	})
	if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
		t.Fatalf("link Iska: %s", msg)
	}
	sendCommand(t, ws, Command{Type: "create", Client: "weapons", Seq: 2, SceneID: scene, PresetID: "skeleton",
		Token: Token{X: 400, Y: 200, Size: 70, Opacity: 1, Color: "#ffffff"},
	})
	if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
		t.Fatalf("instantiate skeleton: %s", msg)
	}
	runRulesetBrowser(t, chrome, f.host.URL, player, browserWorkingDNDWeapon)
}

const browserWorkingDNDWeapon = `async () => {
 const received=[],observed=new WeakSet();
 const send=WebSocket.prototype.send;
 WebSocket.prototype.send=function(data){
  if(!observed.has(this)){
   observed.add(this);
   this.addEventListener('message',e=>{try{received.push(JSON.parse(e.data));}catch{}});
  }
  return send.call(this,data);
 };
 const query=selector=>document.querySelector(selector);
 const wait=async (find,label)=>{
  for(let i=0;i<200;i++){
   const result=find();if(result)return result;
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  throw Error(typeof label==='function'?label():label);
 };
 const click=async selector=>(await wait(()=>query(selector),selector)).click();
 await click('#resumeList button');
 await click('.scene-card .primary');
 const iska=await wait(()=>[...document.querySelectorAll('.token-row')].find(row=>row.textContent.includes('Иска')),'Iska token');
 iska.querySelector('.token-row-main').click();
 await click('#characterLayoutTabs [data-tab-id="actions"]');

 const card=(id,item)=>query('#characterLayoutContent [data-action-id="'+id+'"][data-source-id="'+item+'"]');
 const bow=await wait(()=>{
  const found=card('weapon_shoot','bow_one');
  if(found)return found;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(tab=>tab.textContent.includes('Атаки'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 },'bow card');
 const sword=card('weapon_melee','shortsword_one');
 if(!bow.textContent.includes('Короткий лук')||!sword?.textContent.includes('Короткий меч'))throw Error('wrong item presentation');
 bow.querySelector('.action-reference-trigger').click();
 await wait(()=>query('.action-reference-shell:not([hidden]) .action-reference-description')?.textContent.includes('одна стрела'),'bow description');
 await click('.action-reference-close');
 for(const key of Object.keys(localStorage))if(key.startsWith('atlas-viewport-v1/'))localStorage.removeItem(key);
 await click('#characterCenter');
 card('weapon_shoot','bow_one').querySelector('.character-source-roll-content').click();
 await wait(()=>query('.character-action-target-prompt:not([hidden])'),'target prompt');
 const target=await wait(()=>received.flatMap(m=>Object.values(m.tokens||m.state?.tokens||{})).find(t=>t.name==='Скелет'),'visible skeleton');
 const view=await wait(()=>JSON.parse(localStorage.getItem(Object.keys(localStorage).find(key=>key.startsWith('atlas-viewport-v1/')))||'null'),'saved map center');
 const board=query('#board'),rect=board.getBoundingClientRect();
 const x=rect.left+query('#workspace').getBoundingClientRect().width/2+(target.x-view.cx)*view.scale;
 const y=rect.top+rect.height/2+(target.y-view.cy)*view.scale;
 board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:71,clientX:x,clientY:y}));
 await wait(()=>query('.character-action-target-prompt').hidden,()=> 'target selected: '+JSON.stringify({view,x,y}));
 await click('#characterClose');
 await click('#diceJournalToggle');
 await wait(()=>query('#diceJournal')?.textContent.includes('колющий урон 17'),()=> 'critical result in journal: '+JSON.stringify({
  journal:query('#diceJournal')?.textContent.slice(0,600),messages:received.flatMap(m=>m.events||m.actions||[m]).flatMap(e=>e.messages||[]).slice(-8)
 }));
 if([...document.querySelectorAll('.action-progress-controls button')].some(b=>b.textContent.includes('добавить 1к6')))throw Error('unexpected sneak attack prompt');
 return true;
}`

func TestBrowserEmpyreanDecision(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	gm := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "D&D decision"})
	player := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	importSpecZIP(t, f.host.URL, gm, plainZIP(t, workingDNDEntries(t)))
	ws := dialRaw(t, f.host.URL, gm)
	defer ws.Close()
	var scenes []SceneSummary
	if err := json.Unmarshal(read(t, ws, "campaignSnapshot")["scenes"], &scenes); err != nil || len(scenes) != 1 {
		t.Fatalf("campaign scenes: %v, %v", scenes, err)
	}
	scene := scenes[0].ID
	subscribeDiceScene(t, ws, scene)
	f.server.mu.Lock()
	ss := f.server.sessions[gm["session"]]
	owner := ss.Keys[player["key"]]
	ss.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = []int{14, 4, 4, 4, 5}
	f.server.mu.Unlock()
	for seq, x := range []float64{300, 400} {
		token := Token{X: x, Y: 200, Size: 70, Opacity: 1, Color: "#ffffff"}
		if seq == 1 {
			token.OwnerIDs = []string{owner}
		}
		sendCommand(t, ws, Command{Type: "create", Client: "bosses", Seq: uint64(seq + 1), SceneID: scene, PresetID: "empyrean", Token: token})
		if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
			t.Fatalf("place Empyrean: %s", msg)
		}
	}
	f.server.mu.Lock()
	var actor, target Token
	for _, token := range ss.Scenes[scene].Tokens {
		switch token.X {
		case 300:
			actor = token
		case 400:
			target = token
		}
	}
	ss.Scenes[scene].MapTools.Calibration.MetersPerUnit = .02
	ss.Scenes[scene].MapTools.Calibration.CellSize = 100
	req := &ActionExecutionRequest{CharacterID: actor.CharacterInstanceID, ActorTokenID: actor.ID, ActionID: "empyrean_strike",
		ModeID: "use", Target: &ActionInstanceRef{CharacterID: target.CharacterInstanceID}, TargetTokenID: target.ID}
	command := actionCommandWire{Type: "actionExecute", SceneID: scene, Client: "strike", Seq: 1, Action: req,
		ActionGeneration: ss.ActionGeneration, BattleContext: ss.combatContext()}
	f.server.mu.Unlock()
	sendCommand(t, ws, command)
	if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
		t.Fatalf("strike: %s", msg)
	}
	runRulesetBrowser(t, chrome, f.host.URL, player, `async () => {
	  const sent=[],received=[],observed=new WeakSet();
	  let liveSocket;
	  const send=WebSocket.prototype.send;
	  WebSocket.prototype.send=function(data){
	    liveSocket=this;
	    if(!observed.has(this)){
	      observed.add(this);
	      this.addEventListener('message',e=>{try{received.push(JSON.parse(e.data));}catch{}});
	    }
	    try{sent.push(JSON.parse(data));}catch{}
	    return send.call(this,data);
	  };
	  const query=s=>document.querySelector(s);
	  const wait=async(find,label)=>{
	    for(let i=0;i<200;i++){
	      const result=find();if(result)return result;
	      await new Promise(resolve=>setTimeout(resolve,50));
	    }
	    throw Error(typeof label==='function'?label():label);
	  };
	  (await wait(()=>query('#resumeList button'),'session')).click();
	  (await wait(()=>query('.scene-card .primary'),'scene')).click();
	  const option=(label)=>[...document.querySelectorAll('.rollbox button,.action-progress-controls button')].find(b=>b.textContent===label&&!b.disabled);
	  await wait(()=>option('Получить ещё 21 урона'),'target choice');
	  (await wait(()=>query('#objectsTab')?.offsetWidth&&query('#objectsTab'),'characters tab')).click();
	  (await wait(()=>query('.token-row[data-token-id="`+target.ID+`"] .token-row-main'),'target token')).click();
	  await wait(()=>query('#characterClose')?.offsetWidth,'open character sheet');
	  if(!option('Получить ещё 21 урона'))throw Error('choice with open sheet');
	  query('#characterClose').click();
	  const reacquire=await wait(()=>option('Получить ещё 21 урона'),'choice with closed sheet');
	  const card=reacquire.closest('article');
	  if(!card.textContent.includes('Цель · Эмпиреец')||!card.textContent.includes('Принять Шок')||!card.textContent.includes('31'))throw Error(card.textContent);
	  const collapse=card.querySelector('header button');
	  if(collapse){
	    collapse.click();
	    if(option('Получить ещё 21 урона'))throw Error('fold left a duplicate button');
	    card.querySelector('header button').click();
	  }
	  const seconds=()=>Number(option('Получить ещё 21 урона')?.closest('article').textContent.match(/Принять Шок через (\d+) с/)?.[1]);
	  const before=seconds(),previous=liveSocket;
	  if(!before||!previous)throw Error('timeout is missing');
	  previous.close();
	  await wait(()=>liveSocket!==previous&&option('Получить ещё 21 урона'),'restored target choice');
	  if(!(seconds()>0&&seconds()<before))throw Error('timeout was reset');
	  option('Получить ещё 21 урона').click();
	  (await wait(()=>query('#diceJournalToggle'),'journal toggle')).click();
	  await wait(()=>query('#diceJournal')?.textContent.includes('52 дробящего урона без Шока'),()=> 'damage in journal: '+JSON.stringify({
	    journal:query('#diceJournal')?.textContent.slice(0,800),sent:sent.filter(m=>m.type==='actionExecute').slice(-1),
	    receipts:received.filter(m=>['ack','saveError','storageError','fatal','error','commandDeferred'].includes(m.type)).slice(-2),
	    types:[...new Set(received.map(m=>m.type))]
	  }));
	  return true;
	}`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	result := ss.CharacterInstances[target.CharacterInstanceID]
	if result.ResourceCurrent["hp"].Integer() != 261 || len(result.TimedEffects) != 0 || len(ss.PendingActions) != 0 {
		t.Fatalf("choice not committed once: %v, %v, %d waiting", result.ResourceCurrent, result.TimedEffects, len(ss.PendingActions))
	}
}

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
