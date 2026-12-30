package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"planar/internal/maptools"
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
	other := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Target"})
	files := workingDNDEntries(t)
	name := filepath.Base(workingDNDPath)
	files[name] = []byte(editDND(t, string(files[name]), "character", "iska", func(body map[string]any) {
		body["stat"].(map[string]any)["hide_dc"] = map[string]any{"base": int64(15)}
		bow := dndRow(t, body, "inventory", "bow_one")
		if bow["object"] != "object.bow" || bow["equipped"] != true {
			t.Fatal("expected equipped bow", bow)
		}
		body["inventory"] = append(body["inventory"].([]any), map[string]any{"id": "bow_backup", "object": bow["object"], "equipped": true})
	}))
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
	targetOwner := ss.Keys[other["key"]]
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
		Token: Token{X: 400, Y: 200, Size: 70, Opacity: 1, Color: "#ffffff", OwnerIDs: []string{targetOwner}},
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
 const backup=card('weapon_shoot','bow_backup');
 if(!backup?.querySelector('button:enabled.character-source-roll-content')||backup===bow)throw Error('second equipped bow was lost');
 bow.querySelector('.action-reference-trigger').click();
 await wait(()=>query('.action-reference-shell:not([hidden]) .action-reference-description')?.textContent.includes('одна стрела'),'bow description');
 await click('.action-reference-close');
 for(const key of Object.keys(localStorage))if(key.startsWith('atlas-viewport-v1/'))localStorage.removeItem(key);
 await click('#characterCenter');
 card('weapon_shoot','bow_backup').querySelector('.character-source-roll-content').click();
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
 if(received.some(m=>m.type==='actionTargets'))throw Error('unexpected target lookup for a weapon attack');
 return true;
}`

func TestBrowserWorkingDNDBardDie(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	rs := loadWorkingDND(t, f)
	r1Install(t, f, rs, "mira", "iska")
	target := f.sceneA.Tokens["victim"]
	target.OwnerIDs = []string{"bob"}
	target.Name = f.session.CharacterInstances["iska"].Name
	f.sceneA.Tokens[target.ID] = target
	bard := f.sceneA.Tokens["token-a"]
	bard.ID, bard.CharacterInstanceID, bard.X = "bard", "linn", 55
	f.sceneA.Tokens[bard.ID] = bard
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(f.session)
	f.session.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = []int{0, 3, 5}
	f.server.mu.Unlock()

	client := actionConnection(t, f, f.alice)
	defer client.Close()
	inspire := &ActionExecutionRequest{ActionID: "inspire", CharacterID: "linn", ActorTokenID: "bard", ModeID: "use",
		Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "victim"}
	sendCommand(t, client, actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "bard", Seq: 1, Action: inspire})
	actionACK(t, client, false)
	flame := workingWeaponRequest(weaponCase{actor: "mira", target: "iska", action: "flame"})
	flame.SourceID = ""
	sendCommand(t, client, actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "bard", Seq: 2, Action: flame})
	if event := actionACK(t, client, false); event.WorkflowState != "waiting" {
		t.Fatal("expected personal reroll")
	}

	for _, viewer := range []map[string]string{f.alice, f.gm} {
		runRulesetBrowser(t, chrome, f.host.URL, viewer, `async () => {
 const query=s=>document.querySelector(s);
 const wait=async(fn,label)=>{
  for(let i=0;i<140;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,50));}
  throw Error(label+' '+(query('.rollbox')?.innerText||document.body.innerText).slice(-600));
 };
 (await wait(()=>query('#resumeList button'),'campaign')).click();
 (await wait(()=>query('.scene-card .primary'),'scene')).click();
 const box=await wait(()=>query('.rollbox'),'awaiting target');
 if(!box.innerText.includes('Ждём решения')||box.querySelector('.choices button'))throw Error(box.innerText);
 return true;
}`)
	}
	page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
	defer closeBrowser()
	run := func(script string) {
		t.Helper()
		if result := page.eval("(async()=>{" + script + ";return true})()"); string(result) != "true" || len(page.Errors) > 0 {
			t.Fatal(string(result), page.Errors)
		}
	}
	size := func(w, h int) {
		page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false})
	}
	capture := func(name string) {
		if dir := os.Getenv("ATLAS_BARD_SCREENSHOTS"); dir != "" {
			var shot struct{ Data string }
			if err := json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
				t.Fatal(err)
			}
			if err := writeScreenshot(filepath.Join(dir, name+".png"), shot.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	run(`
 const query=s=>document.querySelector(s);
 const wait=async(fn,label)=>{
  for(let i=0;i<140;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,50));}
  throw Error(label+' '+(query('.rollbox')?.innerText||document.body.innerText).slice(-600));
 };
 const click=async selector=>(await wait(()=>query(selector),selector)).click();
 await click('#resumeList button');
 await click('.scene-card .primary');
 const primary=()=>query('.rollbox .choices .primary:not(:disabled)');
 const reroll=await wait(()=>primary()?.innerText.includes('Перебросить')&&primary(),'personal reroll');
 if(query('#characterClose')?.offsetWidth)throw Error('character sheet opened');
 const seconds=Number(query('.rollbox section > .compare:last-child')?.textContent.match(/(\d+) с/)?.[1]);
 if(!(seconds>0&&seconds<=60))throw Error('invalid deadline '+seconds);
 window.q=query;window.wait=wait;window.click=click;window.primary=primary;
 `)
	capture("atlas-reroll")
	run(`
 primary().click();
 const bonus=await wait(()=>primary()?.innerText.includes('Добавить')&&primary(),'bard die');
 const before=q('.rollbox').innerText;
 if(!before.includes('Кость барда к6')||!before.includes('Оставить текущий итог через')||!before.includes('Оставить'))throw Error(before);
 `)
	capture("atlas-bonus")
	size(800, 650)
	run(`
 await new Promise(r=>setTimeout(r,150));
 const box=q('.rollbox');
 if(box.scrollWidth>box.clientWidth||q('.roll-hud').scrollWidth>q('.roll-hud').clientWidth)throw Error('overflow');
 `)
	capture("atlas-bonus-narrow")
	run(`
 await click('.rollbox header button');
 if(q('.rollbox .choices button'))throw Error('fold left controls');
 await click('.rollbox header button');
 (await wait(primary,'restored bard die')).click();
 await wait(()=>q('.dice-total-overlay:not([hidden])')?.innerText.includes('Добавлена к6')&&!q('.rollbox .choices .primary'),'resolved check');
 `)
	capture("atlas-bonus-final")
	run(`
 await click('.dice-total-overlay:not([hidden]) .dice-overlay-title');
 await wait(()=>q('#diceJournal')?.textContent.includes('Добавлена к6')&&q('#diceJournal')?.textContent.includes('урона нет'),'accepted save');
 `)
	capture("atlas-bonus-journal")
	if mock := os.Getenv("ATLAS_BARD_MOCK"); mock != "" {
		size(1440, 1000)
		page.call("Page.navigate", map[string]any{"url": mock})
		run(`
 let example;
 for(let i=0;i<120;i++){
  example=document.querySelector('#example option[value=luck]')?.parentElement;
  if(example)break;
  await new Promise(r=>setTimeout(r,50));
 }
 if(!example)throw Error('reference scenario unavailable');
 example.value='luck'; example.dispatchEvent(new Event('change'));
 document.querySelector('#characterClose').click();
 document.querySelector('#lab [data-ui=hide]').click();
 const box=document.querySelector('.rollbox');
 if(!box?.innerText.includes('Изменить бросок?')||box.querySelectorAll('.choices button').length!==2)throw Error(box?.innerText);
 `)
		capture("reference-reroll")
		size(800, 650)
		run(`await new Promise(r=>setTimeout(r,150));`)
		capture("reference-reroll-narrow")
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	iska := f.session.CharacterInstances["iska"]
	if len(f.session.PendingActions) != 0 || f.rng.next != 3 || iska.Materialized.Stats["inspired"].Integer() != 0 ||
		iska.ResourceCurrent["heroic"].Integer() != 0 {
		t.Fatal("expected one reroll and one bard die", f.rng.next)
	}
}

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
	page, seed, closeBrowser := openRulesetBrowser(t, chrome, url, credentials)
	defer closeBrowser()
	if result := page.eval("(" + script + ")(" + string(seed) + ")"); string(result) != "true" {
		t.Fatalf("Ruleset browser scenario: %s; exceptions: %v", result, page.Errors)
	}
	if len(page.Errors) > 0 {
		t.Fatalf("Browser exceptions: %v", page.Errors)
	}
}

func openRulesetBrowser(t *testing.T, chrome, url string, credentials map[string]string) (*profileCDP, []byte, func()) {
	t.Helper()
	browser := startTestChrome(t, chrome, "", "", 10*time.Second, "--no-sandbox", "--disable-background-networking")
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
	return page, seed, browser.close
}

func impactBrowserTools(t *testing.T) (func(*profileCDP, string), func(*profileCDP, string)) {
	capture := func(page *profileCDP, name string) {
		t.Helper()
		if dir := os.Getenv("ATLAS_IMPACT_SCREENSHOTS"); dir != "" {
			var shot struct{ Data string }
			if err := json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
				t.Fatal(err)
			}
			if err := writeScreenshot(filepath.Join(dir, name+".png"), shot.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	run := func(page *profileCDP, js string) {
		t.Helper()
		if got := page.eval("(async()=>{" + js + ";return true})().catch(err=>err.message)"); string(got) != "true" || len(page.Errors) > 0 {
			capture(page, "failure")
			t.Fatalf("impact: %s %v", got, page.Errors)
		}
	}
	return run, capture
}

const impactBrowserSetup = conditionBrowserSetup + `
    const primary=()=>q('.rollbox .choices .primary:not(:disabled)');
    window.impactUI={q,wait,click,select,action,pick,primary};
 `

func TestBrowserImpactResponse(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	ss := f.session
	impactSetup(t, f, loadWorkingDND(t, f), "stone_giant", true)
	mage := ss.CharacterInstances["ward_mage"]
	mage.Name = "Маг рубежа из дозора у северных ворот Серебряной крепости"
	ss.CharacterInstances[mage.ID] = mage
	for id, x := range map[string]float64{"token-a": 350, "victim": 510, "mage": 610} {
		token := f.sceneA.Tokens[id]
		token.Size, token.X, token.Y = 42, x, 200
		f.sceneA.Tokens[id] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 5, 0}
	f.server.mu.Unlock()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	bob, _, closeBob := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
	defer closeBob()
	alice, _, closeAlice := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeAlice()
	run, capture := impactBrowserTools(t)
	run(gm, impactBrowserSetup)
	gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	run(bob, impactBrowserSetup+`
	  await select('Каменный великан');
	  const row=await wait(()=>{
	    const row=q('[data-action-id="catch_projectile"]');
	    if(row)return row;
	    const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>/Защита|Реакц/.test(t.textContent));
	    if(tab?.getAttribute('aria-selected')==='false')tab.click();
	  },'reaction tab');
	  const settings=row.querySelector('details.reaction-policy');
	  if(!settings||!settings.innerText.includes('Спрашивать')||!row.innerText.includes('до списания'))throw Error(row.innerText);
	  settings.querySelector('summary').click();
	  if(settings.querySelector('select').options.length!==4)throw Error('missing policies');
	  row.scrollIntoView({block:'center'});
	`)
	capture(bob, "reaction-settings")
	run(bob, `
	  const {q,click,wait}=impactUI;
	  await click('#characterClose');
	  await click('.combat-hud-toggle');
	  await wait(()=>q('.combat-hud.collapsed'),'combat folded');
	`)
	bob.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	run(alice, impactBrowserSetup+`
	  await select('Иска');
	  await action('weapon_shoot','Атаки');
	  await pick(510,200);
	  await wait(()=>q('.character-action-target-prompt').hidden,'target selected');
	  await click('#characterClose');
	  await wait(()=>primary()&&q('.rollbox').innerText.includes('Урон'),'manual damage');
	`)
	run(bob, `const {wait,primary}=impactUI; await wait(()=>primary()?.innerText.includes('Заявить'),'early');`)
	capture(bob, "early")
	run(alice, `impactUI.primary().click()`)
	run(bob, `
	  const {q,click,wait,primary}=impactUI;
	  await wait(()=>primary()?.innerText.includes('Применить −7'),'reduce');
	  const box=q('.rollbox');
	  if(!box.innerText.includes('останется 2')||!box.innerText.includes('Пропустить')||box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error(box.innerText);
	  await click('.rollbox header button');
	  if(primary())throw Error('answer remained visible');
	`)
	capture(bob, "collapsed")
	run(bob, `const {click,wait,primary}=impactUI;await click('.rollbox header button');await wait(primary,'answer');`)
	capture(bob, "catch")
	capture(alice, "waiting")
	run(bob, `impactUI.primary().click()`)
	run(gm, `
	 const {q,wait,primary}=impactUI;
	 await wait(()=>primary()&&q('.rollbox').innerText.includes('Концентрация'),'after');
	 const text=q('.rollbox').innerText;
	 const box=q('.rollbox');
	 if(!text.includes('Серебряной крепости · Хиты −1')||text.includes('Мастерство оружия')||box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error(text);
	`)
	capture(gm, "after")
	run(gm, `
	  const {q,wait,click,primary}=impactUI;
	  primary().click();
	  await click('#diceJournalToggle');
	  await wait(()=>q('#diceJournal')?.innerText.includes('прекращает концентрацию'),'journal');
	  await wait(()=>!q('.rollbox')?.offsetWidth,'check closed');
	  if(primary())throw Error('duplicate confirmation');
	`)
	capture(gm, "after-journal")
	run(bob, `
	  const {select,q,wait}=impactUI;
	  await select('Каменный великан');
	  await wait(()=>q('[data-action-id="catch_projectile"]')?.innerText.includes('Недостаточно ресурса'),'spent reaction');
	`)
	capture(bob, "spent")
	if mock := os.Getenv("ATLAS_IMPACT_MOCK"); mock != "" {
		bob.call("Page.navigate", map[string]any{"url": mock})
		run(bob, `
		  const q=s=>document.querySelector(s);
		  for(let i=0;i<120&&!q('#example option[value=aid]');i++)await new Promise(r=>setTimeout(r,50));
		  q('#example').value='aid';q('#example').dispatchEvent(new Event('change'));
		  q('#characterClose').click();q('#lab [data-ui=hide]').click();
		  await new Promise(r=>setTimeout(r,500));
		`)
		capture(bob, "reference-aid")
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	giant := ss.CharacterInstances["stone_giant"]
	if len(ss.PendingActions) != 0 || f.rng.next != 3 || giant.ResourceCurrent["hp"].Integer() != 125 || giant.ResourceCurrent["reaction"].Integer() != 0 || ss.CharacterInstances["ward_mage"].ResourceCurrent["hp"].Integer() != 23 || len(ss.CharacterInstances["ward_mage"].TimedEffects) != 0 {
		t.Fatal("wrong recipients, reaction or focus", giant.ResourceCurrent, f.rng.next)
	}
}

func TestBrowserImpactFocus(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "iska", "mira")
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "iska", "alice", 350, 200),
		placeConditionToken(f, "victim", "mira", "bob", 510, 200),
	} {
		token.Size = 42
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 5, 17}
	f.server.mu.Unlock()
	bob, _, closeBob := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
	defer closeBob()
	alice, _, closeAlice := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeAlice()
	run, capture := impactBrowserTools(t)
	run(bob, impactBrowserSetup+`
	  await select('Мира');
	  const mark=async id=>await wait(()=>{
	    const card=q('[data-action-id="focus.'+id+'"] .character-source-roll-content');
	    if(card?.offsetWidth)return card;
	    const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Концентрация'));
	    if(tab?.getAttribute('aria-selected')==='false')tab.click();
	  },id);
	  (await mark('start')).click();
	  const stop=await mark('stop');
	  if(q('[data-action-id="focus.start"]')?.offsetWidth)throw Error('ambiguous focus');
	  stop.scrollIntoView({block:'center'});
	`)
	capture(bob, "focus")
	run(bob, `await impactUI.click('#characterClose')`)
	run(alice, impactBrowserSetup+`
	  await select('Иска');
	  await action('weapon_shoot','Атаки');
	  await pick(510,200);
	  await wait(()=>q('.character-action-target-prompt').hidden,'target selected');
	  await click('#characterClose');
	  await wait(()=>primary()&&q('.rollbox').innerText.includes('Урон'),'damage');
	  primary().click();
	`)
	run(bob, `
	  const {q,wait,primary}=impactUI;
	  await wait(()=>primary()&&q('.rollbox').innerText.includes('Хиты −9'),'personal save');
	`)
	capture(bob, "hero-save")
	run(bob, `
	  const {q,wait,click,primary}=impactUI;
	  primary().click();
	  await click('#diceJournalToggle');
	  await wait(()=>q('#diceJournal')?.innerText.includes('сохраняет концентрацию'),'journal');
	  await wait(()=>!q('.rollbox')?.offsetWidth,'check closed');
	`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.rng.next != 3 || len(f.session.PendingActions) != 0 || f.session.CharacterInstances["mira"].ResourceCurrent["hp"].Integer() != 3 {
		t.Fatal("wrong hero loss or repeated roll")
	}
}

func TestBrowserImpactTransition(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "clay_golem", "zombie")
	ss := f.session
	preset := reg.Presets["zombie"]
	other, err := reg.newCharacterInstance("other", &preset)
	if err != nil {
		t.Fatal(err)
	}
	other.Name = "Страж"
	ss.CharacterInstances["other"] = other
	target := ss.CharacterInstances["zombie"]
	target.Name = "Зомби из подземелья у северных ворот"
	ss.CharacterInstances[target.ID] = target
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "clay_golem", "alice", 350, 200),
		placeConditionToken(f, "victim", "zombie", "gm", 420, 200),
		placeConditionToken(f, "other", "other", "gm", 350, 330),
	} {
		token.Size = 42
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	r1Resource(f, "zombie", "hp", 2)
	r1Resource(f, "other", "hp", 15)
	dndStartCombat(t, f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .018
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{14, 5, 6, 19}
	f.server.mu.Unlock()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run, capture := impactBrowserTools(t)
	run(gm, impactBrowserSetup)
	run(player, impactBrowserSetup+`
		await select('Глиняный голем');
		await action('clay_fist','Атаки');
		await pick(420,200);
		await wait(()=>q('.character-action-target-prompt').hidden,'target selected');
		await click('#characterClose');
		(await wait(()=>primary()?.innerText.includes('2d10')&&primary(),'damage')).click();
	`)
	run(gm, `
		const {q,wait,primary}=impactUI;
		await wait(()=>primary()&&q('.rollbox').innerText.includes('Стойкость нежити')&&q('.rollbox').innerText.includes('23'),'save');
		if(!q('#characterPanel').hidden)throw Error('character sheet opened');
	`)
	capture(gm, "fortitude")
	run(player, `
		const {q,wait,primary}=impactUI;
		await wait(()=>!primary()&&q('.rollbox')?.innerText.includes('Ждём')&&q('.combat-hud-value')?.innerText.replaceAll(' ','')==='0/1','paid, waiting for target');
	`)
	capture(player, "fortitude-wait")
	gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run(gm, `
		const {q,wait,click,primary}=impactUI;
		await click('.combat-hud-toggle');
		await click('.rollbox header button');
		if(primary())throw Error('duplicate control');
		await click('.rollbox header button');
		await wait(primary,'reopen');
		const box=q('.rollbox');
		if(box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error('clipped save');
	`)
	capture(gm, "fortitude-narrow")
	run(gm, `impactUI.primary().click()`)
	for name, page := range map[string]*profileCDP{"gm": gm, "player": player} {
		run(page, `
			const {q,wait,click,primary}=impactUI;
			await click('#diceJournalToggle');
			await wait(()=>q('#diceJournal')?.innerText.includes('Потеря хитов 1.'),'result');
			await wait(()=>!q('.rollbox')?.offsetWidth,'request closed');
			if(primary())throw Error('extra roll');
		`)
		capture(page, "fortitude-"+name)
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.rng.next != 4 || len(ss.PendingActions) != 0 || ss.CharacterInstances["zombie"].ResourceCurrent["hp"].Integer() != 1 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 15 {
		t.Fatal("wrong recipients")
	}
}

func TestBrowserWorkingDNDImpact(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "clay_golem")
	ss := f.session
	preset := reg.Presets["clay_golem"]
	other, err := reg.newCharacterInstance("other", &preset)
	if err != nil {
		t.Fatal(err)
	}
	other.Name = "Страж"
	ss.CharacterInstances["other"] = other
	target := ss.CharacterInstances["clay_golem"]
	target.Name = "Глиняный голем из мастерской у Серебряных ворот"
	ss.CharacterInstances[target.ID] = target
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "ward_mage", "alice", 350, 200),
		placeConditionToken(f, "victim", target.ID, "gm", 420, 200),
		placeConditionToken(f, "other", "other", "gm", 350, 320),
	} {
		token.Size = 42
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	r1Resource(f, target.ID, "hp", 131)
	dndStartCombat(t, f)
	f.sceneA.Initiative.Entries = append(f.sceneA.Initiative.Entries, maptools.InitiativeEntry{TokenID: "other", Score: 2})
	f.sceneA.MapTools.Calibration.MetersPerUnit = .018
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 2, 3}
	f.server.mu.Unlock()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run, capture := impactBrowserTools(t)
	run(gm, impactBrowserSetup)
	run(player, impactBrowserSetup+`
   await select('Маг рубежа');
   const strike=await wait(()=>q('[data-action-id="acid_strike"] .character-source-roll-content'),'acid attack');
   strike.scrollIntoView({block:'center'});
   await wait(()=>strike.offsetWidth,'visible attack');
   await action('acid_strike','Атаки');
   await wait(()=>q('.character-action-target-prompt').innerText.includes('Кислотный удар'),'named target prompt');
   await pick(350,320);
   const issue=await wait(()=>q('#toast:not([hidden])')?.textContent,'range rejection');
   if(!issue.includes('вне дальности'))throw Error(issue);
   if(primary()||q('.combat-hud-value').innerText.replaceAll(' ','')!=='1/1')throw Error('rejected attack spent an action');
 `)
	capture(player, "out-of-range")
	run(player, `
   const {q,click,wait}=impactUI;
   await click('[data-action-id="acid_strike"] .character-source-roll-content');
   await wait(()=>q('.character-action-target-prompt:not([hidden])'),'retry attack');
   if(!q('#toast').hidden)throw Error('stale rejection covers the retry');
 `)
	capture(player, "target")
	run(player, `
   const {q,wait,click,pick,primary}=impactUI;
   await pick(420,200);
   await wait(()=>q('.character-action-target-prompt').hidden,'target selected');
   await click('#characterClose');
   await wait(()=>primary()?.innerText.includes('2d6'),'manual damage');
   await wait(()=>q('.combat-hud-value')?.innerText.replaceAll(' ','')==='0/1','paid action');
 `)
	capture(player, "damage-wide")
	run(player, `
   const {q,wait,click,primary}=impactUI;
   if(!q('.rollbox').innerText.includes('Попадание')||!q('.rollbox').innerText.includes('Оплачено'))throw Error(q('.rollbox').innerText);
   if(!primary().innerText.includes('2d6'))throw Error('missing damage preview '+primary().innerText);
   await click('.combat-hud-toggle');
   await wait(()=>q('.combat-hud.collapsed'),'combat folded');
 `)
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	capture(player, "damage")
	run(player, `
   const {q,click,wait,primary}=impactUI;
   const box=q('.rollbox');
   if(box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error('rollbox overflow');
   await click('.rollbox header button');
   if(primary())throw Error('duplicate control');
   await click('.rollbox header button');
   (await wait(primary,'reopen damage')).click();
 `)
	for name, page := range map[string]*profileCDP{"gm": gm, "player": player} {
		run(page, `
    const {q,click,wait,primary}=impactUI;
    await click('#diceJournalToggle');
    await wait(()=>q('#diceJournal')?.innerText.includes('Кислота превращена в лечение. Изменение хитов 2'),'healing in journal');
    if(primary())throw Error('another confirmation');
   `)
		capture(page, name+"-journal")
	}
	if mock := os.Getenv("ATLAS_IMPACT_MOCK"); mock != "" {
		player.call("Page.navigate", map[string]any{"url": mock})
		run(player, `
      const q=s=>document.querySelector(s);
      for(let i=0;i<120&&!q('#example option[value=chain]');i++)await new Promise(r=>setTimeout(r,50));
      q('#example').value='chain';q('#example').dispatchEvent(new Event('change'));
      q('#characterClose').click();q('#lab [data-ui=hide]').click();
      q('.rollbox .choices .primary').click();
      await new Promise(r=>setTimeout(r,500));
    `)
		capture(player, "reference")
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(ss.PendingActions) != 0 || f.rng.next != 3 || ss.CharacterInstances[target.ID].ResourceCurrent["hp"].Integer() != 133 ||
		ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 0 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Type() != "" {
		t.Fatal("wrong healing, payment or recipient")
	}
}
