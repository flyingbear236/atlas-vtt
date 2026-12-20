package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func writeScreenshot(path, data string) error {
	b, e := base64.StdEncoding.DecodeString(data)
	if e != nil {
		return e
	}
	return os.WriteFile(path, b, 0600)
}

// Optional real-browser smoke test. ATLAS_CHROME points to Chrome or Edge.
func TestBrowser(t *testing.T) { runBrowser(t, false) }

func TestBrowserWorkspace(t *testing.T) { runBrowser(t, true) }

func runBrowser(t *testing.T, workspaceOnly bool) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	s := testServer(t, t.TempDir())
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	gm := post(t, ts.URL+"/api/sessions", map[string]string{"name": "Browser expedition"})
	browser := startTestChrome(t, chrome, "", "", 10*time.Second,
		"--no-sandbox", "--disable-extensions", "--disable-default-apps", "--disable-background-networking")
	defer browser.close()
	ws, _, e := websocket.DefaultDialer.Dial(browser.wsURL, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	seq := 0
	browserCall := func(method string, params any) json.RawMessage {
		seq++
		requestID := seq
		if err := ws.WriteJSON(map[string]any{"id": requestID, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for {
			var message struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  any             `json:"error"`
			}
			if err := ws.ReadJSON(&message); err != nil {
				t.Fatal(err)
			}
			if message.ID != requestID {
				continue
			}
			if message.Error != nil {
				t.Fatalf("DevTools %s: %v", method, message.Error)
			}
			return message.Result
		}
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	json.Unmarshal(browserCall("Target.createTarget", map[string]any{"url": "about:blank"}), &created)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(browserCall("Target.attachToTarget", map[string]any{"targetId": created.TargetID, "flatten": true}), &attached)
	if attached.SessionID == "" {
		t.Fatal("Chrome page session unavailable")
	}
	var browserErrors []string
	call := func(method string, params any) json.RawMessage {
		seq++
		requestID := seq
		if err := ws.WriteJSON(map[string]any{"id": requestID, "method": method, "params": params, "sessionId": attached.SessionID}); err != nil {
			t.Fatal(err)
		}
		ws.SetReadDeadline(time.Now().Add(120 * time.Second))
		for {
			var msg struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  any             `json:"error"`
			}
			if e := ws.ReadJSON(&msg); e != nil {
				t.Fatal(e)
			}
			if msg.Method == "Runtime.exceptionThrown" {
				browserErrors = append(browserErrors, string(msg.Params))
			}
			if msg.ID != requestID {
				continue
			}
			if msg.Error == nil {
				return msg.Result
			}
			errorJSON, _ := json.Marshal(msg.Error)
			if method == "Runtime.evaluate" && params.(map[string]any)["expression"] == browserReadyExpression && browserNavigationError(string(errorJSON)) {
				return nil
			}
			t.Fatalf("DevTools %s: %v", method, msg.Error)
		}
	}
	call("Page.enable", map[string]any{})
	call("Runtime.enable", map[string]any{})
	call("Inspector.enable", map[string]any{})
	call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
	navigate := func() { navigateBrowser(t, call, ts.URL, false, func() []string { return browserErrors }) }
	navigate()
	eval := func(js string) string {
		r := call("Runtime.evaluate", map[string]any{"expression": js, "awaitPromise": true, "returnByValue": true})
		var out struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
			Exception any `json:"exceptionDetails"`
		}
		json.Unmarshal(r, &out)
		if out.Exception != nil {
			t.Fatalf("JavaScript exception: %s; browser errors: %v", r, browserErrors)
		}
		return string(out.Result.Value)
	}
	saved, _ := json.Marshal([]map[string]string{gm})
	quoted, _ := json.Marshal(string(saved))
	eval(`localStorage.setItem('atlas-sessions',` + string(quoted) + `);true`)
	navigate()
	if workspaceOnly {
		player := post(t, ts.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
		s.mu.Lock()
		session := s.sessions[gm["session"]]
		for _, scene := range session.Scenes {
			scene.MapTools.Calibration.MetersPerUnit = 0.1
			scene.MapTools.Calibration.CellSize = 10
			scene.ObstacleSettings.FieldOfView = true
			scene.ObstacleSettings.FogOfWar = true
			scene.Fog = newFogGrid(scene)
			floor := orderedFloors(scene)[0]
			floor.Obstacles = sampleObstacles()
			scene.Floors[floor.ID] = floor
			addBrowserToken(session, scene, Token{ID: "test-actor", Name: "Дозорный", OwnerIDs: []string{session.Keys[player["key"]]}, FloorID: floor.ID, LayerID: layerIDByKind(scene, floor.ID, layerKindTokens), Size: 48, Color: "#9fc6a4", Opacity: 1})
			addBrowserToken(session, scene, Token{ID: "other-actor", Name: "Чужой", FloorID: floor.ID, LayerID: layerIDByKind(scene, floor.ID, layerKindTokens), X: 160, Size: 48, Color: "#9fc6a4", Opacity: 1})
			scene.Revision++
			scene.rebuildRuntime()
			rebuildCharacterReferences(session)
			publishBrowserFixtureScene(s, session, scene)
		}
		s.mu.Unlock()
		// httptest serves routes directly, bypassing serve's fog worker.
		fogDone := make(chan error, 1)
		go func() { fogDone <- s.runFog() }()
		t.Cleanup(func() {
			_ = s.stop()
			if err := <-fogDone; err != nil {
				t.Error(err)
			}
		})
		const workspaceHelpers = `
   var by=id=>document.getElementById(id),one=selector=>document.querySelector(selector);
   var sleep=ms=>new Promise(r=>setTimeout(r,ms));
   async function wait(f,label){for(let i=0;i<120;i++){if(f())return;await sleep(50)}throw Error('timeout '+label+' '+by('sceneDock').dataset.panel+' '+by('toast').textContent)}
   async function panel(name){await wait(()=>!by('sceneDock').hidden&&by('sceneDock').dataset.panel===name,name)}
`
		eval(workspaceHelpers + `
   (async()=>{
    await wait(()=>one('#resumeList button'),'session');one('#resumeList button').click();
    await wait(()=>one('.scene-card .primary'),'scene');
    for(const id of ['homeRulesetOpen','campaignExport'])if(!by(id).offsetWidth)throw Error(id);
    by('campaignExport').click();
    if(!by('snapshotDialog').open||by('snapshotExport').hidden)throw Error('export dialog');
    by('snapshotCancel').click();
    by('homeRulesetOpen').click();
    await wait(()=>one('[data-definition-close]')?.offsetWidth,'rulesets');
    one('[data-definition-close]').click();
    await wait(()=>!one('[data-definition-close]').offsetWidth,'close rulesets');
    one('.scene-card .primary').click();await wait(()=>!by('workspace').hidden,'workspace');
    one('[data-mode=build]').click();by('mediaLibraryToggle').click();await panel('media');
    await wait(()=>one('[data-ui=emptyGallery]:not([hidden])'),'empty library');
    const zone=one('.media-dropzone');
    if(!zone.offsetWidth||!one('.media-toolbar input[type=search]')||!one('.media-dropzone [webkitdirectory]')||!one('.gallery[data-view=small]')||!one('.tree-pane .tree-add-floor')?.offsetWidth)throw Error('library controls');
    const sample=document.createElement('canvas'),transfer=new DataTransfer();
    sample.width=sample.height=32;sample.getContext('2d').fillRect(0,0,32,32);
    transfer.items.add(new File([await new Promise(r=>sample.toBlob(r))],'sample.png',{type:'image/png'}));
    zone.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true,cancelable:true}));
    const fileCards=()=>document.querySelectorAll('.gallery .asset:not(.folder)');
    await wait(()=>fileCards()[0]?.offsetWidth,'uploaded image');
    const dbl=node=>node.dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));
    dbl(fileCards()[0]);await wait(()=>one('.media-large-preview')?.naturalWidth,'preview');
    one('.media-dialog[open]').close();
    fileCards()[0].click();one('[data-ui=placeSelected]').click();
    await wait(()=>one('.tree-element-row')&&by('toast').textContent.includes('Объекты'),'top visual layer');
    await wait(()=>one('.tree-element-row.selected')&&!one('[data-ui=treeOptions]').hidden,'reveal on placement');
    one('[data-ui=treeOptions]').click();
    const transform=[...document.querySelectorAll('.scene-context-menu button')].find(b=>b.textContent.includes('Трансформация'));
    transform.click();
    const form=one('.media-transform form');
    if(form.elements.namedItem('width').value!=='32')throw Error('transform width');
    form.elements.namedItem('width').value='35';form.requestSubmit();
    await wait(()=>!one('.media-transform')&&by('elementWidth').value==='35','resize selected image');
    one('[data-ui=viewMenu] summary').click();one('button[data-view=list]').click();
    if(!one('.gallery[data-view=list]')||one('[data-ui=viewMenu]').open)throw Error('list view');
    one('button[data-view=small]').click();fileCards()[0].click();
    const mediaKey=(code,key=code.replace('Key','').toLowerCase())=>by('mediaLibraryMount').dispatchEvent(new KeyboardEvent('keydown',{code,key,ctrlKey:key!=='Delete',bubbles:true,cancelable:true}));
    mediaKey('KeyD');
    await wait(()=>fileCards().length===2,'duplicate in root');
    mediaKey('KeyA');mediaKey('KeyC','с');
    const previousPrompt=window.prompt;
    try{window.prompt=()=>'Samples';one('[data-ui=newFolder]').click();}finally{window.prompt=previousPrompt;}
    await wait(()=>one('.asset.folder'),'target folder');
    dbl(one('.asset.folder'));
    if(one('[data-ui=address]').textContent!=='/Медиатека/Samples')throw Error('address');
    mediaKey('KeyV','м');
    await wait(()=>fileCards().length===2&&one('#editorHistory [data-direction=undo]').title.includes('Медиатека'),'batch paste');
    const previousConfirm=window.confirm;
    try{
     window.confirm=()=>true;
     mediaKey('KeyZ');await wait(()=>fileCards().length===0,'undo batch');
     mediaKey('KeyY');await wait(()=>fileCards().length===2,'redo batch');
     mediaKey('KeyA');let asked=0;window.confirm=()=>++asked>1;
     mediaKey('Delete','Delete');mediaKey('Delete','Delete');
     if(asked!==2)throw Error('delete confirmation');
     await wait(()=>fileCards().length===0,'removed copies');
    }finally{window.confirm=previousConfirm;}
    one('[data-ui=navBack]').click();
    await wait(()=>fileCards().length===2,'originals preserved');
    const folderInput=one('.media-dropzone [webkitdirectory]'),directory=new DataTransfer();
    const nested=new File([transfer.files[0]],'child.png',{type:'image/png'});
    Object.defineProperty(nested,'webkitRelativePath',{value:'Uploaded/Sub/child.png'});
    directory.items.add(nested);folderInput.files=directory.files;folderInput.dispatchEvent(new Event('change'));
    await wait(()=>one('.asset[data-path="Uploaded"]'),'folder import');
    dbl(one('.asset[data-path="Uploaded"]'));dbl(one('.asset[data-path="Uploaded/Sub"]'));
    await wait(()=>one('.asset[data-path="Uploaded/Sub/child.png"]'),'nested import');
    one('[data-ui=address] button').click();
    await wait(()=>one('.asset[data-path="Samples"]'),'return to root');
    by('mapTab').click();await panel('map');
    await wait(()=>one('.tree-boundaries')?.offsetWidth,'boundaries');
    if(!by('dockOptions').offsetWidth||by('dockTitle').textContent!=='Границы')throw Error('boundaries header');
    by('mediaLibraryToggle').click();await panel('media');
    const floorName=()=>one('.tree-floor-name');
    await wait(()=>floorName()?.offsetWidth,'layer tree');
    const originalName=floorName().textContent;
    floorName().click();
    let rename=one('.tree-rename');rename.value='Мастерская';
    rename.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true}));
    await wait(()=>floorName()?.textContent==='Мастерская','rename floor on Enter');
    floorName().click();rename=one('.tree-rename');rename.value=originalName;rename.blur();
    await wait(()=>floorName()?.textContent===originalName,'rename floor on blur');
    by('obstaclesTab').click();await panel('obstacles');
    const help=by('obstacleHelp'),toggleHelp=one('[aria-controls=obstacleHelp]');
    await wait(()=>help.offsetWidth&&one('.dock-caption .obstacle-floor-buttons button')?.offsetWidth,'help and floor picker');
    if(document.querySelectorAll('#obstaclesMount .obstacle-dash-switch').length!==1)throw Error('dash switches');
    const dash=one('.obstacle-dash-switch'),dashOn=()=>dash.getAttribute('aria-checked')==='true';
    dash.click();await wait(()=>!dashOn()&&!dash.disabled,'hide dashes');
    if(!one('.obstacle-preset-dash').style.color)throw Error('missing dash sample');
    dash.click();await wait(()=>dashOn()&&!dash.disabled,'show dashes');
    if(document.querySelectorAll('.obstacle-tool-grid button').length!==4)throw Error('obstacle tools');
    one('.obstacle-help-close').click();if(!help.hidden)throw Error('close help');
    by('mapTab').click();await panel('map');by('obstaclesTab').click();await panel('obstacles');
    if(help.offsetWidth)throw Error('unexpected automatic help');
    toggleHelp.click();if(!help.offsetWidth)throw Error('manual help');
    toggleHelp.click();
    by('transitionsTab').click();await panel('transitions');
    by('objectPresetsToggle').click();await panel('presets');
    by('mapTab').click();await panel('map');
    one('[data-find]').click();
    const found=[...by('commandResults').querySelectorAll('button')].find(b=>b.textContent.includes('Дозорный'));
    if(!found)throw Error(by('commandResults').textContent);found.click();
    await panel('sheet');await wait(()=>by('characterPanel').dataset.characterId,'character');
    const back=by('characterBestiaryLink');
    if(!back.offsetWidth||!back.textContent.includes('Границы'))throw Error('back '+back.textContent);
    back.click();await panel('map');
    by('bestiaryToggle').click();await panel('bestiary');
    await wait(()=>one('.bestiary-card[aria-label="Дозорный"]'),'bestiary entry');
    const card=one('.bestiary-card[aria-label="Дозорный"]');
    card.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,button:2}));
    const context=one('.bestiary-context[open]');
    if(!context||!context.textContent.includes('Открыть чарлист'))throw Error('character context menu');
    context.close();card.click();await panel('sheet');
    if(!back.textContent.includes('Бестиарий'))throw Error('bestiary return');
    back.click();await panel('bestiary');
    one('[data-mode=game]').click();
    one('[data-initiative-toggle]').click();await panel('combat');
    one('.actor-shortcuts button[title^="Эмоуты"]').click();
    if(!by('placeholderDialog').open||!by('placeholderDialog').textContent.includes('Заглушка'))throw Error('placeholder');
    by('placeholderDialog').close();
    await sleep(100);
    const action=text=>[...one('.map-initiative').querySelectorAll('button')].find(b=>b.textContent===text);
    const original=window.prompt;window.prompt=()=>'10';action('Добавить выбранный токен').click();window.prompt=original;
    await wait(()=>!action('Начать бой').disabled,'initiative');action('Начать бой').click();
    await wait(()=>one('.combat-hud:not([hidden])'),'combat HUD');
    if(!one('#sceneTabs .has-battle'))throw Error('missing battle marker');
    if(!matchMedia('(prefers-reduced-motion: reduce)').matches&&!one('.combat-hud.intro-running'))throw Error('combat intro');
    await wait(()=>!one('.combat-hud.intro-running'),'animation');
   })()`)
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1920, "height": 900, "deviceScaleFactor": 1, "mobile": false})
		eval(`(async()=>{
    await wait(()=>one('.combat-hud.in-header'),'turn controls in header');
    const rect=s=>one(s).getBoundingClientRect(),hud=rect('.combat-hud'),end=rect('.combat-hud-end');
    if(hud.top!==0||hud.left<rect('#sceneTabs').right||end.right>Math.min(rect('.header-right').left,rect('#sceneDock').left))throw Error('overlapping turn controls');
    const {createDicePanel,DiceRuntime}=await import('/dice/dice.js');
    const root=createDicePanel(document.createElement('div')),dice=new DiceRuntime(root,{});
    dice.setScene('test','gm');
    dice.showActionNotice({id:'notice',sceneId:'test',userId:'gm',actionName:'Бросить гранату',messages:['Поддержка использовала зажигательную гранату.']},false);
    const card=dice.overlay,close=card.querySelector('.dice-overlay-close');
    card.style.setProperty('--dice-overlay-center','50px');
    const box=card.getBoundingClientRect();
    if(box.width>441||box.height>105||close.getBoundingClientRect().left<box.right-42||!card.contains(document.elementFromPoint(innerWidth/2,50)))throw Error('oversized or covered action result '+JSON.stringify(box));
    close.click();if(!card.hidden)throw Error('close result');
    card.remove();root.diceUI.journal.remove();
   })()`)
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1050, "height": 700, "deviceScaleFactor": 1, "mobile": false})
		eval(`(async()=>{
    await wait(()=>one('.combat-hud').getBoundingClientRect().top>=one('.table-header').getBoundingClientRect().bottom,'narrow HUD clears header');
    one('[title="Перейти к реальному времени"]').click();
    await wait(()=>one('.combat-hud').hidden,'end combat');
   })()`)
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
		// A GM can inspect a draft without publishing it to the player.
		setPublished := func(value bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, scene := range session.Scenes {
				scene.Published = value
				if !value && sceneVisible(scene, session.Members[session.Keys[player["key"]]]) {
					t.Fatal("draft visible to a player")
				}
			}
		}
		setPublished(false)
		eval(`(async()=>{one('[data-panel=npc]').click();await panel('npc');await sleep(200);
    if(one('.vision-menu').offsetWidth||by('previewFog').offsetWidth)throw Error('unexpected GM vision menu');
    by('playerView').click();await wait(()=>by('app').dataset.workspace==='player'&&!by('gmView').disabled,'preview');
    const fog=by('previewFog'),fogOn=()=>fog.getAttribute('aria-pressed')==='true';
    await wait(()=>fog.offsetWidth&&!fog.disabled&&fogOn()&&one('.vision-menu').offsetWidth,'preview fog control');
    const wall=()=>one('.vision-occlusion svg path[stroke="#ded6be"]');
    await wait(wall,'default dash colour');
    const {journal}=await import('/diagnostics/diagnostic-journal.js');
    const snapshot=()=>{window.dispatchEvent(new Event('atlas-diagnostic-export'));return journal.context};
    try{await wait(()=>{const c=snapshot();return c.preview&&c.published===false&&c.region&&c.elements>0&&c.fog_patches>0&&c.fog_tiles>0},'draft map and explored tiles');}
    catch(e){throw Error(e.message+' '+JSON.stringify(snapshot()));}
    // Sample the real canvas before the next network packet, then after a slow turn.
    const {FogOfWar}=await import('/vision/fog.js');
    const {VisionMask,visionContains}=await import('/vision/vision.js');
    const {VisionPredictor}=await import('/vision/vision-prediction.js');
    const layer=new FogOfWar(),mask=new VisionMask(),predictor=new VisionPredictor();
    const eye={id:'a',center:{x:80,y:80},radius:70,heading:0,angle:90};
    const right={mode:'selected',floorId:'low',hideOutsideVision:true,fog:{id:'g',step:2},
     predictionGeometryPublic:true,predictionGeometry:{edges:[],smoke:[]},predictionEyes:[eye],
     masks:[[{x:80,y:80},{x:130,y:30},{x:130,y:130}]]};
    layer.configure({id:'c',scene:{id:'s'},you:{id:'u'},vision:right,currentFloorId:'low',floors:{low:{}}});
    const turn=predictor.render(right,{id:'a',floorId:'low',x:80,y:80,heading:180,stable:true},{now:1});
    const canvas=document.createElement('canvas'),ctx=canvas.getContext('2d');
    const frame=(base,display,now)=>{
     layer.frame(base,false,now,display);
     mask.draw(ctx,display,{x:0,y:0,scale:1},160,160,1,{fog:layer,softEdges:true,now});
    };
    const alpha=x=>mask.canvas.getContext('2d').getImageData(x,80,1,1).data[3];
    frame(right,turn,1);
    if(alpha(45)>5||alpha(115)>160||visionContains(turn,'low',45,80))throw Error('rotation lost terrain or exposed live objects');
    const left={...right,masks:turn.masks,predictionEyes:[{...eye,heading:180}]};
    frame(left,left,100);frame(right,right,150);frame(right,right,1650);
    if(alpha(45)<145||alpha(45)>160||alpha(115)>5)throw Error('exploration lost after turning back');
    mask.clear();
    if(!by('headerLogDownload').offsetWidth)throw Error('missing log button');
    const click=HTMLAnchorElement.prototype.click;let exported;
    try{
     HTMLAnchorElement.prototype.click=function(){exported=this.download};
     by('headerLogDownload').click();
    }finally{HTMLAnchorElement.prototype.click=click;}
    if(!exported?.startsWith('atlas-client-'))throw Error('log export');
    if(by('toast').textContent.includes('Сцена недоступна'))throw Error('draft preview rejected');
    if(one('.vision-occlusion svg path[stroke="#e7b579"]'))throw Error('secret door outline exposed');
    fog.click();await wait(()=>!fogOn()&&!fog.disabled&&!one('.vision-occlusion'),'disable preview fog');
    fog.click();await wait(()=>fogOn()&&wall(),'restore preview fog');
    fog.click();await wait(()=>!fogOn()&&!fog.disabled,'disable until exit');
   by('objectsTab').click();await panel('actors');
    by('gmView').click();await wait(()=>!by('playerView').disabled&&!fog.offsetWidth&&!one('.vision-occlusion'),'full GM view');await panel('npc');
    by('playerView').click();await wait(()=>fog.offsetWidth&&fogOn()&&wall(),'re-enter preview with scene fog');await panel('actors');by('sidebarToggle').click();
    await sleep(350);
   })()`)
		mouse := func(kind string, x, y, buttons int) {
			call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "buttons": buttons, "clickCount": 1})
		}
		mouse("mousePressed", 720, 525, 1)
		mouse("mouseReleased", 720, 525, 0)
		eval(`(async()=>{await panel('sheet');await wait(()=>by('characterPanel').dataset.characterId,'player sheet');by('sidebarToggle').click()})()`)
		eval(`(async()=>{by('objectsTab').click();await panel('actors');await sleep(100)})()`)
		eval(`(async()=>{by('gmView').click();await wait(()=>!by('playerView').disabled,'return');await panel('npc');one('[data-mode=build]').click();by('mapTab').click();await panel('map');
   by('playerView').click();await panel('actors');by('sidebarToggle').click();
   by('gmView').click();await panel('map');
   by('playerView').click();await wait(()=>!by('gmView').disabled&&!by('gmView').hidden,'collapsed preview');
   if(!by('sceneDock').hidden)throw Error('preview reopened a collapsed panel');
   by('panelEdge').click();await panel('actors');
   by('gmView').click();await panel('map');await sleep(100)})()`)
		setPublished(true)
		mouse("mousePressed", 1081, 260, 1)
		mouse("mouseMoved", 1280, 260, 1)
		mouse("mouseReleased", 1280, 260, 0)
		eval(`(async()=>{await wait(()=>by('sceneDock').hidden,'drag collapse');by('panelEdge').click();await panel('map');by('sidebarToggle').click();await sleep(250)})()`)
		mouse("mousePressed", 720, 525, 1)
		mouse("mouseReleased", 720, 525, 0)
		eval(`(async()=>{await panel('sheet');by('workspaceSettings').click();await wait(()=>by('workspaceDialog').open,'settings')})()`)
		eval(`(async()=>{
    by('workspaceDialog').close();by('sidebarToggle').click();
    await wait(()=>document.elementFromPoint(320,420)===by('board'),'canvas after dialog');
    const pen=one('[aria-label="Кисть"]');pen.click();
    await wait(()=>pen.getAttribute('aria-pressed')==='true','brush active');
    const brush=one('.map-brush-panel'),sizes=brush.querySelectorAll('input[type=range]');
    if(sizes.length!==2||one('.map-tools-strip [aria-label="Ластик"]')||brush.scrollWidth>brush.clientWidth)throw Error('combined brush');
    if(brush.offsetWidth!==255||brush.offsetHeight>100)throw Error('brush dimensions '+brush.offsetWidth+' x '+brush.offsetHeight);
    sizes[0].value=8;sizes[0].dispatchEvent(new Event('input'));
    sizes[1].value=28;sizes[1].dispatchEvent(new Event('input'));
    if([...brush.querySelectorAll('output')].map(n=>n.value).join()!=='8,28')throw Error('brush sizes');
    await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
   })()`)
		// The press sends a dot, then the release sends a second batch. Both
		// must disappear with one editor shortcut and reappear with one redo.
		mouse("mousePressed", 320, 420, 1)
		mouse("mouseMoved", 420, 420, 1)
		mouse("mouseReleased", 520, 420, 0)
		eval(`
   function hasPaint(){
    const canvas=one('.map-ink-canvas'),box=canvas.getBoundingClientRect();
    if(canvas.hidden||!box.width)return false;
    return canvas.getContext('2d').getImageData((420-box.x)*canvas.width/box.width,(420-box.y)*canvas.height/box.height,1,1).data[3]>0;
   }
   function shortcut(code){by('board').dispatchEvent(new KeyboardEvent('keydown',{code,ctrlKey:true,cancelable:true,bubbles:true}))}
   (async()=>{
    await wait(()=>hasPaint()&&one('#editorHistory [data-direction=undo]').title.includes('Кисть'),'stroke');
    shortcut('KeyZ');await wait(()=>one('.map-ink-canvas').hidden,'whole stroke undo');
    shortcut('KeyY');await wait(hasPaint,'whole stroke redo');
   })()`)
		for _, kind := range []string{"mousePressed", "mouseMoved", "mouseReleased"} {
			buttons := 2
			if kind == "mouseReleased" {
				buttons = 0
			}
			x := 420
			if kind == "mousePressed" {
				x = 380
			}
			call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": 420, "button": "right", "buttons": buttons, "clickCount": 1})
		}
		eval(`(async()=>{
    await wait(()=>!hasPaint()&&one('#editorHistory [data-direction=undo]').title.includes('Ластик'),'eraser');
    shortcut('KeyZ');await wait(hasPaint,'undo eraser');
    shortcut('KeyY');await wait(()=>!hasPaint(),'redo eraser');
    if(one('.scene-context-menu')||!one('.map-brush-panel').offsetHeight)throw Error('right mouse in brush');
    one('[aria-label="Закрыть кисть"]').click();
    if(!one('.map-brush-panel').hidden)throw Error('brush close');
    const undo=one('#editorHistory [data-direction=undo]'),redo=one('#editorHistory [data-direction=redo]');
    const prompt=window.prompt,confirm=window.confirm;
    by('mediaLibraryToggle').click();await panel('media');
    window.prompt=()=>'Слой после штриха';one('.tree-floor.active .tree-create-layer').click();window.prompt=prompt;
    await wait(()=>undo.title.includes('Правка слоя'),'layer above stroke');
    by('sidebarToggle').click();await wait(()=>by('sceneDock').hidden,'close layers');
    window.confirm=()=>true;shortcut('KeyZ');window.confirm=confirm;
    await wait(()=>undo.title.includes('Ластик')&&redo.title.includes('Правка слоя'),'layer undo');
    shortcut('KeyZ');await wait(hasPaint,'stroke under layer');
    shortcut('KeyY');await wait(()=>!hasPaint()&&redo.title.includes('Правка слоя'),'stroke before layer redo');
    one('[aria-label="Кисть"]').click();
   })()`)
		mouse("mousePressed", 420, 420, 1)
		mouse("mouseReleased", 420, 420, 0)
		eval(`(async()=>{
    await wait(()=>hasPaint()&&one('#editorHistory [data-direction=redo]').getAttribute('aria-disabled')==='true','new drawing invalidates layer redo');
    one('[aria-label="Кисть"]').click();
   })()`)
		// The canvas is ephemeral. In particular a new brush stroke must
		// invalidate a persistent redo without itself surviving a restart.
		stored, err := s.database.Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, edit := range stored.Sessions[gm["session"]].edits {
			if edit.Kind == inkEditKind || edit.Kind == "layerCreate" && edit.Redo {
				t.Fatalf("orphaned editor entry on disk: %s", edit.Kind)
			}
		}
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1050, "height": 700, "deviceScaleFactor": 1, "mobile": false})
		eval(`(async()=>{by('mediaLibraryToggle').click();await panel('media');by('sidebarResize').dispatchEvent(new KeyboardEvent('keydown',{key:'Home'}));if(by('sceneDock').offsetWidth!==478)throw Error('minimum width');
    for(const el of [one('#mediaLibraryMount .explorer-head'),one('.media-dropzone'),one('.media-foot')]){
     if(!el.offsetHeight||el.scrollWidth>el.clientWidth)throw Error('media overflow '+el.className);
    }
    const row=one('.tree-floor-row');
    if(!row.offsetWidth||row.scrollWidth>row.clientWidth||one('.tree-floor-name').offsetWidth<45||!one('.tree-create-layer').offsetWidth)throw Error('narrow floor header');
    one('.tree-floor-name').click();
    const edit=one('.tree-rename');edit.value='Отменить';
    edit.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true,cancelable:true}));
    if(one('.tree-rename')||one('.tree-floor-name').textContent==='Отменить'||by('sceneDock').hidden)throw Error('cancel rename');
    const previous=window.prompt;
    try{window.prompt=()=>'Второй этаж';one('.tree-add-floor').click();}finally{window.prompt=previous;}
    await wait(()=>document.querySelectorAll('.tree-floor').length===2&&!one('.tree-add-floor'),'second floor');})()`)
		// Drag an image onto an empty floor, then between two consecutive images.
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
		eval(`(async()=>{
   const control=by('mapUpload'),transfer=new DataTransfer(),pic=document.createElement('canvas');
   for(const n of [1,2]){
    pic.getContext('2d').fillRect(n,n,10,10);
    transfer.items.add(new File([await new Promise(r=>pic.toBlob(r))],'extra'+n+'.png',{type:'image/png'}));
   }
   control.files=transfer.files;control.dispatchEvent(new Event('change'));
   await wait(()=>document.querySelectorAll('.tree-element-row').length===3,'more images');
  })()`)
		eval(`
   var movingID=one('.tree-element-row').dataset.elementId,imageRow=()=>one('.tree-element-row[data-element-id="'+movingID+'"]'),sourceFloor=imageRow().dataset.floorId;
   var sourceRows=()=>[...document.querySelectorAll('.tree-element-row')].filter(row=>row.dataset.floorId===sourceFloor);
   var otherFloor=()=>[...document.querySelectorAll('.tree-floor')].find(row=>row.dataset.floorId!==sourceFloor);
   function center(el){const r=el.getBoundingClientRect();return [Math.round(r.left+r.width/2),Math.round(r.top+r.height/2)]}
   true`)
		pointOn := func(selector string) (int, int) {
			var pt [2]int
			if err := json.Unmarshal([]byte(eval("center("+selector+")")), &pt); err != nil {
				t.Fatal(err)
			}
			return pt[0], pt[1]
		}
		eval(`wait(()=>one('.gallery .asset[data-path="sample.png"]'),'drag source')`)
		x, y := pointOn(`one('.gallery .asset[data-path="sample.png"]')`)
		mouse("mousePressed", x, y, 1)
		x, y = pointOn(`one('.gallery .asset[data-path="Samples"]')`)
		mouse("mouseMoved", x, y, 1)
		mouse("mouseReleased", x, y, 0)
		eval(`(async()=>{
    await wait(()=>!one('.gallery .asset[data-path="sample.png"]')&&one('#editorHistory [data-direction=undo]').title.includes('Медиатека'),'drag into folder');
    shortcut('KeyZ');
    await wait(()=>one('.gallery .asset[data-path="sample.png"]'),'undo drag');
    if(one('.media-drag-ghost').offsetWidth)throw Error('drag cleanup');
    })()`)
		x, y = pointOn(`one('.gallery .asset[data-path="sample.png"]')`)
		mouse("mousePressed", x, y, 1)
		x, y = pointOn(`one('.tree-floor.active .tree-layer-visual .tree-layer-row')`)
		mouse("mouseMoved", x, y, 1)
		mouse("mouseReleased", x, y, 0)
		eval(`(async()=>{
    await wait(()=>sourceRows().length===4&&one('.tree-floor.active .tree-layer-visual .tree-element-row.selected')&&one('#editorHistory [data-direction=undo]').title.includes('Размещение элемента'),'drop onto layer');
    const originalConfirm=window.confirm;
    try{window.confirm=()=>true;shortcut('KeyZ');}finally{window.confirm=originalConfirm;}
    await wait(()=>sourceRows().length===3&&by('saveStatus').textContent==='Изменения приняты','undo placement');
    })()`)
		x, y = pointOn("imageRow().querySelector('.tree-item-name')")
		mouse("mousePressed", x, y, 1)
		x, y = pointOn("otherFloor().querySelector('.tree-floor-name')")
		mouse("mouseMoved", x, y, 1)
		eval(`wait(()=>otherFloor().querySelector('.tree-layer-visual'),'auto expand floor')`)
		x, y = pointOn("otherFloor().querySelector('.tree-layer-visual .tree-layer-row')")
		mouse("mouseMoved", x, y, 1)
		mouse("mouseReleased", x, y, 0)
		eval(`wait(()=>imageRow()?.dataset.floorId===otherFloor().dataset.floorId&&otherFloor().classList.contains('active'),'move image')`)
		x, y = pointOn("imageRow().querySelector('.tree-item-name')")
		mouse("mousePressed", x, y, 1)
		x, y = pointOn("sourceRows()[0]")
		mouse("mouseMoved", x, y+5, 1)
		mouse("mouseReleased", x, y+5, 0)
		eval(`(async()=>{
   const inserted=()=>sourceRows().length===3&&sourceRows()[1].dataset.elementId===movingID;
   await wait(inserted,'insert between images');
   const previous=window.confirm;
   try{
    window.confirm=()=>true;
    shortcut('KeyZ');await wait(()=>imageRow()?.dataset.floorId===otherFloor().dataset.floorId&&sourceRows().length===2,'undo insert');
    shortcut('KeyY');await wait(inserted,'redo insert');
   }finally{window.confirm=previous}
  })()`)
		eval(`by('mapTab').click();by('sidebarResize').dispatchEvent(new KeyboardEvent('keydown',{key:'Home'}));window.confirm=()=>true;true`)
		for _, kind := range []string{"movement", "render"} {
			eval(`(async()=>{
    one('[data-area="` + kind + `"] [aria-label="Кисть"]').click();
    await wait(()=>one('.tree-boundary-size'),'boundary brush');
    const tools=one('.tree-areas-tools'),clear=tools.lastChild;
    if(tools.children.length!==4||!tools.children[1].querySelector('path')||clear.offsetHeight!==clear.offsetWidth||tools.scrollWidth>tools.clientWidth)throw Error('boundary tools');
    if(document.querySelectorAll('.tree-boundary-size input').length!==2||one('.tree-boundary-size').scrollWidth>one('.tree-boundary-size').clientWidth)throw Error('boundary sizes');
    window.boundaryPanel=one('.tree-boundaries');
   })()`)
			mouse("mousePressed", 320, 420, 1)
			mouse("mouseMoved", 420, 420, 1)
			mouse("mouseMoved", 450, 470, 1)
			mouse("mouseReleased", 520, 460, 0)
			eval(`(async()=>{
    await wait(()=>!boundaryPanel.isConnected&&one('#editorHistory [data-direction=undo]').title.includes('Границы этажа'),'paint boundary');
    window.boundaryPanel=one('.tree-boundaries');
   })()`)
			for i, event := range []string{"mousePressed", "mouseMoved", "mouseReleased"} {
				y := 420
				if kind == "movement" {
					y += (i - 1) * 60
				}
				buttons := 2
				if event == "mouseReleased" {
					buttons = 0
				}
				call("Input.dispatchMouseEvent", map[string]any{"type": event, "x": 380, "y": y, "button": "right", "buttons": buttons, "clickCount": 1})
			}
			eval(`(async()=>{
    await wait(()=>!boundaryPanel.isConnected,'erase boundary');
    if(one('.scene-context-menu'))throw Error('brush context menu');
    for(const key of ['KeyZ','KeyZ','KeyY','KeyY','KeyZ','KeyZ']){
     const previous=one('.tree-boundaries');
     shortcut(key);await wait(()=>!previous.isConnected,'boundary '+key);
    }
    await wait(()=>one('#editorHistory [data-direction=undo]').title.includes('Правка элементов'),'one edit per gesture');
   })()`)
		}
		eval(`(async()=>{
    by('mediaLibraryToggle').click();await panel('media');
    by('transitionsTab').click();await panel('transitions');
    const caption=one('.dock-caption');
    if(by('dockTitle').offsetWidth||caption.scrollWidth>caption.clientWidth||document.querySelectorAll('#transitionCreators button').length!==2||!by('sidebarToggle').offsetWidth)throw Error('transition header');
   })()`)
		for i := 0; i < 2; i++ {
			eval(fmt.Sprintf("by('transitionCreators').children[%d].click();true", i))
			for _, x := range []int{320, 520} {
				mouse("mousePressed", x, 390+i*120, 1)
				mouse("mouseReleased", x, 390+i*120, 0)
			}
			eval(fmt.Sprintf("wait(()=>document.querySelectorAll('.transition-pair').length===%d&&!one('.transition-create').disabled,'new transition')", i+1))
		}
		eval(`(async()=>{
    const cards=[...document.querySelectorAll('.transition-point')];
    if(cards[0].offsetTop!==cards[1].offsetTop||cards.some(c=>c.scrollWidth>c.clientWidth||!c.querySelector('.transition-eye').offsetWidth))throw Error('narrow transition cards');
    const eyes=()=>[...document.querySelectorAll('.transition-eye')].map(b=>b.getAttribute('aria-pressed')==='true');
    const global=()=>one('.transitions-visibility'),undo=()=>one('#editorHistory [data-direction=undo]').title;
    one('.transition-eye').click();
    if(global().getAttribute('aria-pressed')!=='mixed'||eyes().filter(Boolean).length!==1)throw Error('single transition endpoint');
    global().click();
    await wait(()=>eyes().every(Boolean)&&undo().includes('Видимость переходов')&&by('saveStatus').textContent==='Изменения приняты','show transitions');
    shortcut('KeyZ');
    await wait(()=>eyes().filter(Boolean).length===1&&eyes()[0]&&!undo().includes('Видимость переходов'),'undo global visibility');
   })()`)
		snapshot, err := s.database.Load()
		if err != nil {
			t.Fatal(err)
		}
		loaded := snapshot.Sessions[gm["session"]]
		checkedMarker := false
		for _, sc := range loaded.Scenes {
			for _, tr := range sc.Transitions {
				if tr.VisibleEndpoint != "endpointA" {
					continue
				}
				checkedMarker = true
				view := s.snapshotSceneAtFloor(loaded, loaded.Members[loaded.Keys[player["key"]]], sc.ID, nil, tr.EndpointA.FloorID).(map[string]any)
				markers := view["transitionMarkers"].([]map[string]any)
				if len(markers) != 1 || markers[0]["position"] != tr.EndpointA.Position {
					t.Fatalf("unexpected player markers: %v", markers)
				}
			}
		}
		if !checkedMarker {
			t.Fatal("missing saved endpoint visibility after undo")
		}
		eval(`(async()=>{
    const global=()=>one('.transitions-visibility');
    shortcut('KeyY');await wait(()=>global().getAttribute('aria-pressed')==='true','redo visibility');
    global().click();await wait(()=>global().getAttribute('aria-pressed')==='false'&&by('saveStatus').textContent==='Изменения приняты','hide all transitions');
   })()`)
		mouse("mousePressed", 320, 390, 1)
		mouse("mouseReleased", 320, 390, 0)
		eval(`(async()=>{
    const partner=()=>one('.transition-point.selected + .transition-point');
    await wait(partner,'select A');
    const floor=()=>partner()?.querySelector('.transition-floor-label.active').textContent;
    const before=floor();
    partner().querySelector('.transition-floor-switch').click();
    await wait(()=>partner()&&floor()!==before&&by('saveStatus').textContent==='Изменения приняты','move B to another floor');
    window.expectedFloor=floor();
   })()`)
		mouse("mousePressed", 520, 390, 1)
		mouse("mouseReleased", 520, 390, 0)
		eval(`wait(()=>one('.transition-point + .transition-point.selected')&&by('sceneLabel').textContent===expectedFloor,'click faded B to change floor')`)
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 780, "deviceScaleFactor": 1, "mobile": false})
		eval(`(async()=>{by('bestiaryToggle').click();await panel('bestiary');if(by('sceneDock').offsetWidth!==238||by('sceneDock').getBoundingClientRect().right!==innerWidth)throw Error('mobile dock')})()`)
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
		saved, _ = json.Marshal([]map[string]string{player})
		quoted, _ = json.Marshal(string(saved))
		eval(`localStorage.setItem('atlas-sessions',` + string(quoted) + `);true`)
		navigate()
		eval(workspaceHelpers + `
   (async()=>{
    await wait(()=>one('#resumeList button'),'player session');one('#resumeList button').click();
    await wait(()=>one('.scene-card .primary'),'scene');
    if(by('homeRulesetOpen').offsetWidth||by('campaignExport').offsetWidth)throw Error('GM tools for player');
    one('.scene-card .primary').click();await wait(()=>!by('workspace').hidden&&one('.token-row'),'player scene');
    if(by('modeSwitch').offsetWidth||by('workspaceSettings').offsetWidth||by('previewFog').offsetWidth)throw Error('GM controls visible to player');
    await wait(()=>one('.vision-occlusion'),'actual player fog');
    await sleep(200);
   })()`)
		mouse("mousePressed", 840, 525, 1)
		mouse("mouseReleased", 840, 525, 0)
		eval(`(async()=>{await sleep(150);if(!by('sceneDock').hidden)throw Error('foreign sheet')})()`)
		mouse("mousePressed", 720, 525, 1)
		mouse("mouseReleased", 720, 525, 0)
		eval(`(async()=>{
    await wait(()=>by('sceneDock').dataset.panel==='sheet'&&by('characterName').textContent.includes('Дозорный'),'own sheet');
    by('characterBestiaryLink').click();
    await wait(()=>by('sceneDock').dataset.panel==='actors','player roster');
   })()`)
		if len(browserErrors) > 0 {
			t.Fatal(browserErrors)
		}
		return
	}
	eval(`
 var sentCommands=[],sceneSocket={connections:0,snapshot:null},TestNativeWebSocket=window.WebSocket;
 const sendOriginal=TestNativeWebSocket.prototype.send;
 TestNativeWebSocket.prototype.send=function(data){try{sentCommands.push(JSON.parse(data))}catch{}return sendOriginal.call(this,data)};
 window.WebSocket=class extends TestNativeWebSocket {
  constructor(...args) {
   super(...args);
   const connection=++sceneSocket.connections;
   sceneSocket.snapshot=null;
   this.addEventListener('message',event=>{
    const message=JSON.parse(event.data);
    if(connection!==sceneSocket.connections)return;
    if(message.type==='snapshot')sceneSocket.snapshot=message;
    if(message.type==='regionPatch'&&sceneSocket.snapshot?.scene?.id===message.sceneId){
     const snapshot=sceneSocket.snapshot;
     for(const id of message.removedTokens||[])delete snapshot.tokens[id];
     for(const id of message.removedElements||[])delete snapshot.elements[id];
     Object.assign(snapshot.tokens,message.tokens);Object.assign(snapshot.elements,message.elements);
     snapshot.region=message.region;snapshot.delivery=message.delivery;snapshot.revision=message.revision;
    }
   });
  }
 };
 true`)
	result := eval(`(async()=>{
 const sleep=ms=>new Promise(r=>setTimeout(r,ms));
 const wait=async f=>{for(let i=0;i<300;i++){if(f())return;await sleep(100)}throw Error('UI timeout')};
 await wait(()=>document.querySelector('#resumeList button'));document.querySelector('#resumeList button').click();
 await wait(()=>document.getElementById('connection').textContent.includes('В сети'));
 if(document.getElementById('campaignHome').hidden)throw Error('campaign home not shown');
 if(!document.getElementById('sceneTabs').hidden)throw Error('scene tabs shown on campaign home');
 const campaignMenu=document.getElementById('campaignMenu'),campaignSummary=campaignMenu.querySelector('summary'),campaignScenes=document.getElementById('campaignScenes'),campaignMembers=document.getElementById('campaignMembers');
 campaignSummary.click();
 if(!campaignMenu.open||!campaignMenu.contains(document.getElementById('invite'))||!campaignMenu.contains(document.getElementById('leaveCampaign'))||!campaignScenes.hidden||!campaignMembers.hidden||!document.getElementById('sceneLocation').hidden||document.getElementById('homeRulesetOpen').hidden)throw Error('campaign navigation unavailable');
 campaignSummary.click();
 if(performance.getEntriesByType('resource').some(r=>r.name.includes('/api/asset/')))throw Error('campaign home loaded scene assets');
 window.prompt=()=> 'Hidden Browser';document.getElementById('homeSceneAdd').click();await wait(()=>document.querySelectorAll('.scene-card').length===2);
 const hidden=[...document.querySelectorAll('.scene-card')].find(card=>card.textContent.includes('Hidden Browser'));if(!hidden||!hidden.classList.contains('gm-only'))throw Error('hidden scene card missing');
 hidden.querySelector('.primary').click();await wait(()=>!document.getElementById('workspace').hidden);
 if(document.getElementById('sceneTabs').hidden)throw Error('scene tabs hidden inside scene');
 const dock=document.getElementById('sceneDock'),edge=document.getElementById('panelEdge'),modes=document.querySelectorAll('#modeSwitch button');
 if(!dock.hidden||edge.hidden||modes[0].dataset.mode!=='build'||modes[1].dataset.mode!=='game')throw Error('scene workspace is not ready');
 modes[0].click();document.getElementById('mapTab').click();
 if(dock.hidden||dock.dataset.panel!=='map'||Math.abs(dock.getBoundingClientRect().right-innerWidth)>1)throw Error('layers must dock on the right');
 document.getElementById('sidebarToggle').click();
 if(!dock.hidden||edge.hidden)throw Error('right panel did not collapse');
 edge.dispatchEvent(new PointerEvent('pointermove',{clientY:300}));
 if(!edge.style.getPropertyValue('--edge-y'))throw Error('return arrow did not follow pointer');
 edge.click();if(dock.hidden||dock.dataset.panel!=='map')throw Error('return arrow did not restore layers');
 campaignMembers.click();
 if(dock.dataset.panel!=='members'||document.getElementById('sidebarMembers').hidden)throw Error('members did not open');
 modes[1].click();if(!dock.hidden||!document.getElementById('mapTab').hidden)throw Error('constructor tools left open');
 document.querySelector('[data-initiative-toggle]').click();await wait(()=>dock.dataset.panel==='combat');
 document.getElementById('workspaceSettings').click();
 const setup=document.getElementById('workspaceDialog');
 if(!setup.open||!setup.querySelector('.map-tool-config'))throw Error('scene settings unavailable');
 setup.querySelector('[data-page="combat"]').click();
 if(setup.querySelector('.campaign-settings-combat').hidden)throw Error('battle settings unavailable');
 setup.close();await sleep(50);
 modes[0].click();document.getElementById('mapTab').click();
 if(document.getElementById('demo')||document.getElementById('sceneSelect')||document.getElementById('sceneDelete'))throw Error('removed scene controls still exist');
 const actorChoices=()=>{document.querySelector('[data-find]').click();const actors=[...document.querySelectorAll('#commandResults button')].filter(b=>b.textContent.startsWith('Персонаж · '));document.getElementById('commandDialog').close();return actors;};
 if(actorChoices().length)throw Error('new scene contains old tokens');
 campaignSummary.click();if(campaignScenes.hidden||campaignMembers.hidden)throw Error('scene navigation missing in campaign menu');campaignScenes.click();await wait(()=>!document.getElementById('campaignHome').hidden);
 let published=[...document.querySelectorAll('.scene-card')].find(card=>card.classList.contains('published'));published.querySelector('.primary').click();await wait(()=>!document.getElementById('workspace').hidden);
 if(actorChoices().length)throw Error('tokens mixed while switching scenes');
 const creds=JSON.parse(localStorage.getItem('atlas-sessions'))[0],sceneId=published.dataset.sceneId,c=document.createElement('canvas');c.width=1024;c.height=768;const g=c.getContext('2d');g.fillStyle='#344740';g.fillRect(0,0,c.width,c.height);for(let i=0;i<64;i++){g.fillStyle='hsl('+(i*19%360)+' 28% '+(32+i%18)+'%)';g.fillRect((i%8)*128,Math.floor(i/8)*96,128,96)}g.strokeStyle='#d0c6a4';g.lineWidth=12;g.strokeRect(120,100,780,560);const blob=await new Promise(resolve=>c.toBlob(resolve,'image/png'));
 const uploadResponse=await fetch('/api/upload?session='+encodeURIComponent(creds.session)+'&scene='+encodeURIComponent(sceneId)+'&kind=scene&name=bitmap.png',{method:'POST',headers:{Authorization:'Bearer '+creds.key},body:blob});if(!uploadResponse.ok)throw Error('bitmap upload failed: '+uploadResponse.status);const bitmapAsset=await uploadResponse.json();if(bitmapAsset.kind!=='scene'||bitmapAsset.renderMode!=='bitmap'||!bitmapAsset.sourceId||!bitmapAsset.representationVersion)throw Error('bitmap representation metadata');
 const tiledCanvas=document.createElement('canvas');tiledCanvas.width=2048;tiledCanvas.height=2048;const tiledContext=tiledCanvas.getContext('2d');for(let y=0;y<8;y++)for(let x=0;x<8;x++){tiledContext.fillStyle='hsl('+((x+y*8)*23%360)+' 45% 35%)';tiledContext.fillRect(x*256,y*256,256,256)}const tiledBlob=await new Promise(resolve=>tiledCanvas.toBlob(resolve,'image/png'));const tiledResponse=await fetch('/api/upload?session='+encodeURIComponent(creds.session)+'&scene='+encodeURIComponent(sceneId)+'&kind=scene&name=tiled.png',{method:'POST',headers:{Authorization:'Bearer '+creds.key},body:tiledBlob});if(!tiledResponse.ok)throw Error('tiled upload failed: '+tiledResponse.status);const tiledAsset=await tiledResponse.json();if(tiledAsset.kind!=='scene'||tiledAsset.renderMode!=='tiled'||tiledAsset.id===bitmapAsset.id||!tiledAsset.sourceId||tiledAsset.representationVersion!==bitmapAsset.representationVersion)throw Error('tiled representation metadata');
 await wait(()=>document.getElementById('emptyMap').hidden);
 await wait(()=>document.querySelectorAll('.tree-element-row').length===2);const rotationRow=document.querySelector('.tree-element-row');rotationRow.click();if(document.getElementById('fixElementRotation'))throw Error('fix rotation UI still exposed');
 const transformCount=sentCommands.filter(command=>command.type==='elementTransform').length;
 const rotationInput=document.getElementById('elementRotation');
 if(document.getElementById('elementProperties').hidden||!rotationInput||rotationInput.disabled)throw Error('rotation field is unavailable for a selected element');
 for(const value of ['3','31','37']){rotationInput.value=value;rotationInput.dispatchEvent(new Event('input',{bubbles:true}))}await sleep(900);const transforms=sentCommands.filter(command=>command.type==='elementTransform');if(transforms.length!==transformCount+1)throw Error('element input was not coalesced: before='+transformCount+' after='+transforms.length+' valid='+document.getElementById('elementProperties').checkValidity());if(Number(transforms.at(-1).element.transform.rotation)!==37)throw Error('element autosave lost final rotation');if(!document.querySelector('#elementProperties button[type=submit]').hidden)throw Error('element save button is visible');if(sentCommands.some(command=>command.type==='elementFixRotation'))throw Error('disabled fix rotation command was sent');
 const offscreenID=rotationRow.dataset.elementId,xInput=document.getElementById('elementX');xInput.value='50000';xInput.dispatchEvent(new Event('change',{bubbles:true}));await wait(()=>xInput.disabled).catch(()=>{throw Error('offscreen state timeout: x='+xInput.value+', selected='+document.querySelector('.tree-element-row.selected')?.dataset.elementId+', transforms='+JSON.stringify(sentCommands.filter(command=>command.type==='elementTransform').slice(-2)))});if(!document.querySelector('[data-element-id="'+offscreenID+'"]'))throw Error('offscreen element disappeared from editor tree');if(!document.getElementById('duplicateElement').disabled||document.getElementById('elementName').disabled||document.getElementById('deleteElement').disabled)throw Error('offscreen editor restrictions are wrong');const offscreenName=document.getElementById('elementName');offscreenName.value='Offscreen renamed';offscreenName.dispatchEvent(new Event('change',{bubbles:true}));await wait(()=>document.querySelector('[data-element-id="'+offscreenID+'"]').textContent.includes('Offscreen renamed'));const offscreenRow=document.querySelector('[data-element-id="'+offscreenID+'"]');
 offscreenRow.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,button:2}));
 const centerElement=[...document.querySelectorAll('.scene-context-menu button')].find(button=>button.textContent==='Центрировать');
 if(!centerElement)throw Error('center action missing from element context menu');
 centerElement.click();await wait(()=>!xInput.disabled);if(document.getElementById('duplicateElement').disabled)throw Error('centered element did not return to loaded editor state');document.getElementById('fit').click();await sleep(300);
 if(!document.getElementById('tokenUpload').hidden)throw Error('native token file input leaked into sidebar');document.getElementById('add').click();document.querySelector('[data-token-catalog="roster"]').click();if(document.getElementById('tokenCatalogPicker').hidden||!document.getElementById('tokenCatalogSearch')||!document.getElementById('tokenCatalogRosterTab').classList.contains('active'))throw Error('searchable character picker did not open');document.getElementById('tokenCatalogCancel').click();document.getElementById('add').click();document.getElementById('add').click();document.getElementById('addEmptyToken').click();document.getElementById('add').click();document.getElementById('addEmptyToken').click();await wait(()=>actorChoices().length===2);
 document.getElementById('mapTab').click();
 const chooseActor=()=>{document.querySelector('[data-find]').click();[...document.querySelectorAll('#commandResults button')].find(b=>b.textContent.startsWith('Персонаж · ')).click();};
 chooseActor();const propertiesForm=document.getElementById('properties');if(propertiesForm.parentElement!==document.getElementById('characterSettingsPanel')||document.querySelectorAll('#properties').length!==1)throw Error('token settings were not moved into character settings');await wait(()=>document.getElementById('characterPanel').dataset.characterId&&!document.getElementById('characterSummary').hidden);if(!document.querySelector('.inspector').contains(propertiesForm)||!document.getElementById('noSelection').hidden||document.getElementById('characterPanel').hidden)throw Error('right inspector is not showing character state');if(sentCommands.some(command=>command.type==='characterCreate'))throw Error('new token did not receive its character atomically');const characterGM=document.getElementById('characterGM'),gmScope=characterGM.closest('.gm');if(!gmScope||gmScope.hidden)throw Error('character mutations are not GM-scoped');document.getElementById('characterMechanicsToggle').click();document.getElementById('characterTokenOptions').click();if(propertiesForm.hidden)throw Error('token settings are unavailable behind GM gear');const propertyCount=sentCommands.filter(command=>command.type==='properties').length,sizeInput=document.getElementById('tokenSize');for(const value of ['81','82','83']){sizeInput.value=value;sizeInput.dispatchEvent(new Event('input',{bubbles:true}))}await sleep(900);let propertyCommands=sentCommands.filter(command=>command.type==='properties');if(propertyCommands.length!==propertyCount+1)throw Error('token input was not coalesced: before='+propertyCount+' after='+propertyCommands.length+' valid='+propertiesForm.checkValidity()+' selected='+document.getElementById('characterPanel').dataset.characterId);if(propertyCommands.at(-1).properties.size!==83)throw Error('token autosave lost final size');const opacityCount=propertyCommands.length,opacityInput=document.getElementById('tokenOpacity');opacityInput.value='0.5';opacityInput.dispatchEvent(new Event('change',{bubbles:true}));await wait(()=>sentCommands.filter(command=>command.type==='properties').length===opacityCount+1);propertyCommands=sentCommands.filter(command=>command.type==='properties');if(propertyCommands.at(-1).properties.opacity!==0.5)throw Error('token opacity was not sent as a numeric field patch');if(!propertiesForm.querySelector('button[type=submit]').hidden)throw Error('token save button is visible');document.getElementById('characterMechanicsToggle').click();
 const profile=document.getElementById('profileMenu'),rail=document.getElementById('sceneTabs');
 if(!document.querySelector('.table-header').contains(document.getElementById('viewMode'))||!document.getElementById('campaignHome').contains(document.getElementById('campaignExport'))||!rail.contains(document.getElementById('mediaLibraryToggle'))||!profile.contains(document.getElementById('characterIDToggle')))throw Error('contextual navigation misplaced');
 if(dock.dataset.panel!=='sheet')throw Error('sheet did not open on token selection');
 const back=document.getElementById('characterBestiaryLink');
 if(!back.textContent.includes('Слои'))throw Error('missing panel name on back control');
 back.click();if(dock.dataset.panel!=='map')throw Error('did not return to layers');
 chooseActor();
 profile.querySelector('summary').click();if(!profile.open||!document.getElementById('viewMode').getBoundingClientRect().width)throw Error('profile mode switch unavailable');profile.querySelector('summary').click();const journalToggle=document.getElementById('diceJournalToggle'),rollJournal=document.getElementById('diceJournal');journalToggle.click();if(rollJournal.hidden||rollJournal.parentElement!==journalToggle.parentElement||rollJournal.getBoundingClientRect().top<journalToggle.getBoundingClientRect().bottom)throw Error('journal not anchored below toggle');journalToggle.click();const panBoard=document.getElementById('board'),panRect=panBoard.getBoundingClientRect(),panX=panRect.left+panRect.width/2,panY=panRect.top+panRect.height/2,selectedBeforePan=document.getElementById('characterPanel').dataset.characterId;panBoard.onpointerdown({button:1,pointerId:91,clientX:panX,clientY:panY,preventDefault(){}});panBoard.onpointermove({pointerId:91,clientX:panX+30,clientY:panY+20,shiftKey:false});panBoard.onpointerup({button:1,pointerId:91,clientX:panX+30,clientY:panY+20});if(document.getElementById('characterPanel').dataset.characterId!==selectedBeforePan||document.getElementById('characterPanel').hidden)throw Error('middle-button pan closed the character sheet');
 const idCommands=sentCommands.length,idToggle=document.getElementById('characterIDToggle'),fullCharacterID=document.getElementById('characterPanel').dataset.characterId;if(idToggle.hidden)throw Error('GM character ID toggle is hidden');idToggle.click();await wait(()=>document.getElementById('characterName').textContent.startsWith('['+fullCharacterID.slice(0,8)+']'));if(sentCommands.length!==idCommands||![...Object.keys(localStorage)].some(key=>key.startsWith('atlas-character-ids-v1/')&&localStorage.getItem(key)==='1'))throw Error('character ID toggle is not local-only');document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));if(!dock.hidden)throw Error('inspector remained open');chooseActor();if(dock.dataset.panel!=='sheet')throw Error('character inspector did not reopen');await wait(()=>!document.getElementById('characterPanel').inert&&document.getElementById('characterPanel').dataset.characterId===fullCharacterID);
 document.getElementById('fit').click();await sleep(2500);document.getElementById('reconnect').click();await sleep(2000);await wait(()=>document.getElementById('connection').textContent.includes('В сети'));await wait(()=>!document.getElementById('workspace').hidden);await wait(()=>document.getElementById('diagnostics').textContent.includes('Загрузка 0'));const representationEntries=performance.getEntriesByType('resource').filter(r=>r.name.includes('/api/asset/')),representationPaths=representationEntries.map(r=>new URL(r.name).pathname);if(!representationPaths.some(path=>path.endsWith('/image.png'))||!representationPaths.some(path=>/\/0_\d+_\d+\.png$/.test(path)))throw Error('representations did not use common SceneElement render path');
	const assetEntries=()=>performance.getEntriesByType('resource').filter(r=>r.name.includes('/api/asset/')),requests=assetEntries().length,requestCounts=new Map();for(const entry of assetEntries()){const path=entry.name.split('?')[0];requestCounts.set(path,(requestCounts.get(path)||0)+1)}document.querySelector('#sceneMenu summary').click();document.getElementById('toScenes').click();await wait(()=>!document.getElementById('campaignHome').hidden);await sleep(500);if(assetEntries().length!==requests)throw Error('campaign home continued scene loading');
	published=[...document.querySelectorAll('.scene-card')].find(card=>card.classList.contains('published'));published.querySelector('.primary').click();await wait(()=>!document.getElementById('workspace').hidden);await wait(()=>actorChoices().length===2);await wait(()=>document.getElementById('diagnostics').textContent.includes('Загрузка 0'));await sleep(500);const reopenedCounts=new Map();for(const entry of assetEntries()){const path=entry.name.split('?')[0];reopenedCounts.set(path,(reopenedCounts.get(path)||0)+1)}for(const [path,count] of requestCounts)if((reopenedCounts.get(path)||0)>count)throw Error('reopening scene reloaded cached representation: '+path);
 return {tokens:actorChoices().length,mapLoaded:document.getElementById('emptyMap').hidden,bitmapMode:bitmapAsset.renderMode,tiledMode:tiledAsset.renderMode,representationRequests:representationEntries.length,diagnostics:document.getElementById('diagnostics').textContent};
})()`)
	t.Log(result)
	eval(`function movementCheckbox(label){const row=[...document.querySelectorAll('.tree-floor.active [data-area="movement"] label')].find(row=>row.textContent===label);if(!row)throw Error('movement setting missing: '+label);return row.querySelector('input');}true`)
	type walkableGesture struct {
		X1, Y1, X2, Y2 float64
		Before         int
	}
	gestureJSON := eval(`(async()=>{
 const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms)),wait=async test=>{for(let i=0;i<100;i++){if(test())return;await sleep(50)}throw Error('walkable UI timeout')};
 document.getElementById('mapTab').click();await wait(()=>!document.getElementById('sidebarMap').hidden);
 document.querySelector('.tree-floor.active .tree-areas').open=true;
 const mode=()=>movementCheckbox('Включить границы движения');if(!mode().checked){mode().click();await wait(()=>mode().checked&&document.getElementById('saveStatus').textContent==='Изменения приняты')}
 document.querySelector('.tree-floor.active [data-area="movement"] [title="Добавить проходимую область"]').click();const rect=document.getElementById('board').getBoundingClientRect();return {X1:rect.left+100,Y1:rect.top+150,X2:rect.left+280,Y2:rect.top+290,Before:sentCommands.filter(command=>command.type==='addWalkableRect').length};
})()`)
	var walkable walkableGesture
	if err := json.Unmarshal([]byte(gestureJSON), &walkable); err != nil {
		t.Fatal(err)
	}
	dragMouse := func(x1, y1, x2, y2 float64) {
		call("Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x1, "y": y1, "button": "left", "buttons": 1, "clickCount": 1})
		call("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x2, "y": y2, "button": "left", "buttons": 1})
	}
	releaseMouse := func(x, y float64) {
		call("Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x, "y": y, "button": "left", "buttons": 0, "clickCount": 1})
	}
	clickMouse := func(x, y float64) {
		call("Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x, "y": y, "button": "left", "buttons": 1, "clickCount": 1})
		releaseMouse(x, y)
	}
	dragMouse(walkable.X1, walkable.Y1, walkable.X2, walkable.Y2)
	if eval(`sentCommands.filter(command=>command.type==='addWalkableRect').length`) != fmt.Sprint(walkable.Before) {
		t.Fatal("walkable rectangle streamed a command during drag")
	}
	releaseMouse(walkable.X2, walkable.Y2)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='addWalkableRect').length===%d&&document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount==='1'&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`, walkable.Before+1)) != "true" {
		t.Fatal("walkable rectangle was not committed once")
	}

	// A second island gives the component tool both a plain move and a merge.
	secondBefore := walkable.Before + 1
	dragMouse(walkable.X1+270, walkable.Y1, walkable.X2+270, walkable.Y2)
	if eval(`sentCommands.filter(command=>command.type==='addWalkableRect').length`) != fmt.Sprint(secondBefore) {
		t.Fatal("second walkable rectangle streamed during drag")
	}
	releaseMouse(walkable.X2+270, walkable.Y2)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='addWalkableRect').length===%d&&document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount==='2')return true;await sleep(50)}return false})()`, secondBefore+1)) != "true" {
		t.Fatal("second walkable component was not created")
	}

	if eval(`(()=>{document.querySelector('.tree-floor.active [data-area="movement"] [title="Вычесть проходимую область"]').click();return true})()`) != "true" {
		t.Fatal("subtract tool unavailable")
	}
	subtractBefore := eval(`sentCommands.filter(command=>command.type==='subtractWalkableRect').length`)
	subtractRevision := eval(`document.querySelector('.tree-floor.active [data-area="movement"]').dataset.geometryRevision`)
	dragMouse(walkable.X1+55, walkable.Y1+45, walkable.X1+125, walkable.Y1+95)
	if eval(`sentCommands.filter(command=>command.type==='subtractWalkableRect').length`) != subtractBefore {
		t.Fatal("walkable subtraction streamed during drag")
	}
	releaseMouse(walkable.X1+125, walkable.Y1+95)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='subtractWalkableRect').length===1&&document.querySelector('.tree-floor.active [data-area="movement"]').dataset.geometryRevision!==%s)return true;await sleep(50)}return false})()`, subtractRevision)) != "true" {
		t.Fatal("walkable subtraction was not committed once")
	}

	// Escape removes the local preview and pointerup must not resurrect it.
	eval(`document.querySelector('.tree-floor.active [data-area="movement"] [title="Добавить проходимую область"]').click();true`)
	cancelBefore := eval(`sentCommands.filter(command=>command.type==='addWalkableRect').length`)
	dragMouse(walkable.X1, walkable.Y1+330, walkable.X2, walkable.Y2+330)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));true`)
	releaseMouse(walkable.X2, walkable.Y2+330)
	if eval(`sentCommands.filter(command=>command.type==='addWalkableRect').length`) != cancelBefore {
		t.Fatal("Escape committed a cancelled walkable rectangle")
	}

	// Move without merge. The hole must not itself select the component.
	eval(`document.querySelector('.tree-floor.active [data-area="movement"] [title="Переместить область"]').click();true`)
	moveBefore := eval(`sentCommands.filter(command=>command.type==='moveWalkableComponent').length`)
	walkableMoveRevision := eval(`document.querySelector('.tree-floor.active [data-area="movement"]').dataset.geometryRevision`)
	dragMouse(walkable.X1+25, walkable.Y1+25, walkable.X1+40, walkable.Y1+35)
	if eval(`sentCommands.filter(command=>command.type==='moveWalkableComponent').length`) != moveBefore {
		t.Fatal("walkable component streamed during drag")
	}
	releaseMouse(walkable.X1+40, walkable.Y1+35)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='moveWalkableComponent').length===1&&document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount==='2'&&document.querySelector('.tree-floor.active [data-area="movement"]').dataset.geometryRevision!==%s)return true;await sleep(50)}return false})()`, walkableMoveRevision)) != "true" {
		t.Fatal("plain walkable component move failed")
	}
	holeMoveBefore := eval(`sentCommands.filter(command=>command.type==='moveWalkableComponent').length`)
	dragMouse(walkable.X1+90+15, walkable.Y1+70+10, walkable.X1+115+15, walkable.Y1+85+10)
	releaseMouse(walkable.X1+115+15, walkable.Y1+85+10)
	if eval(`sentCommands.filter(command=>command.type==='moveWalkableComponent').length`) != holeMoveBefore {
		t.Fatal("click inside a walkable hole selected the component")
	}

	// Moving the first island onto the second merges topology on the server.
	dragMouse(walkable.X1+360, walkable.Y1+70, walkable.X1+105, walkable.Y1+70)
	if eval(`sentCommands.filter(command=>command.type==='moveWalkableComponent').length`) != holeMoveBefore {
		t.Fatal("merge move streamed during drag")
	}
	releaseMouse(walkable.X1+105, walkable.Y1+70)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='moveWalkableComponent').length===2&&document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount==='1'&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatalf("walkable merge result did not replace client topology: %s", eval(`JSON.stringify({adds:sentCommands.filter(command=>command.type==='addWalkableRect'),moves:sentCommands.filter(command=>command.type==='moveWalkableComponent'),tool:document.querySelector('.tree-floor.active [data-area="movement"] .tree-action.active')?.title,components:document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount,status:document.getElementById('saveStatus').textContent,toast:document.getElementById('toast').textContent})`))
	}

	// An invalid oversized preview is sent once, rejected by the server and
	// replaced by the unchanged authoritative snapshot.
	invalidBefore := eval(`(()=>{document.querySelector('.tree-floor.active [data-area="movement"] [title="Добавить проходимую область"]').click();return sentCommands.filter(command=>command.type==='addWalkableRect').length})()`)
	dragMouse(walkable.X1, walkable.Y1, walkable.X1+10, walkable.Y1+10)
	eval(`(()=>{const board=document.getElementById('board');board.onpointermove({clientX:2000000,clientY:2000000});board.onpointerup();return true})()`)
	releaseMouse(walkable.X1+10, walkable.Y1+10)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='addWalkableRect').length===%s+1&&document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount==='1'&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`, invalidBefore)) != "true" {
		t.Fatalf("rejected walkable preview did not return to authoritative state: %s", eval(`JSON.stringify({adds:sentCommands.filter(command=>command.type==='addWalkableRect').slice(-3),components:document.querySelector('.tree-floor.active [data-area="movement"]')?.dataset.componentCount,status:document.getElementById('saveStatus').textContent,toast:document.getElementById('toast').textContent})`))
	}
	eval(`(async()=>{const board=document.getElementById('board'),sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));board.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));const mode=()=>movementCheckbox('Включить границы движения');if(mode().checked){mode().click();for(let i=0;i<100;i++){if(!mode().checked&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}throw Error('walkable mode cleanup timeout')}return true})()`)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms)),button=()=>movementCheckbox('Показывать границы движения игрокам');button().click();for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="movement"]')&&movementCheckbox('Показывать границы движения игрокам').checked&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatal("walkable player overlay visibility was not enabled")
	}
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms)),button=()=>movementCheckbox('Показывать границы движения игрокам');button().click();for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="movement"]')&&!movementCheckbox('Показывать границы движения игрокам').checked&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatal("walkable player overlay visibility was not disabled")
	}

	// Stage 14: render bounds are drafted locally and committed once.
	renderX1, renderY1 := walkable.X1+35, walkable.Y1+35
	renderX2, renderY2 := renderX1+210, renderY1+170
	renderBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	renderRevision := eval(`document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision`)
	eval(`document.querySelector('.tree-floor.active [data-area="render"] [title="Прямоугольник"]').click();true`)
	dragMouse(renderX1, renderY1, renderX2, renderY2)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != renderBefore {
		t.Fatal("render bounds rectangle streamed during drag")
	}
	releaseMouse(renderX2, renderY2)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){const row=document.querySelector('.tree-floor.active [data-area="render"]');if(sentCommands.filter(command=>command.type==='setRenderBounds').length===%s+1&&row?.dataset.boundsState==='set'&&row.dataset.geometryRevision!==%s&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`, renderBefore, renderRevision)) != "true" {
		t.Fatal("render bounds rectangle was not committed once")
	}
	eval(`(()=>{const old=window.confirm;window.confirm=()=>true;document.querySelector('.tree-floor.active [data-area="render"] [title="Удалить границу отрисовки"]').click();window.confirm=old;return true})()`)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='clearRenderBounds').length===1&&document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='none')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatalf("render bounds clear failed: %s", eval(`JSON.stringify({commands:sentCommands.filter(command=>command.type==='clearRenderBounds'),state:document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState,status:document.getElementById('saveStatus').textContent,toast:document.getElementById('toast').textContent})`))
	}

	// A self-intersecting polygon remains a local invalid preview and Enter
	// must not send it. Escape then discards the unfinished draft.
	eval(`document.querySelector('.tree-floor.active [data-area="render"] [title="Многоугольник"]').click();true`)
	invalidRenderBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	clickMouse(renderX1, renderY1)
	clickMouse(renderX2, renderY2)
	clickMouse(renderX1, renderY2)
	clickMouse(renderX2, renderY1)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));true`)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != invalidRenderBefore {
		t.Fatal("invalid render bounds polygon was committed")
	}
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));true`)

	// Enter completes a valid concave polygon.
	clickMouse(renderX1, renderY1)
	clickMouse(renderX2, renderY1)
	clickMouse(renderX1+125, renderY1+75)
	clickMouse(renderX2, renderY2)
	clickMouse(renderX1, renderY2)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));true`)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='setRenderBounds').length===%s+1&&document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='set')return true;await sleep(50)}return false})()`, invalidRenderBefore)) != "true" {
		t.Fatal("concave render bounds polygon was not completed by Enter")
	}
	eval(`(()=>{const old=window.confirm;window.confirm=()=>true;document.querySelector('.tree-floor.active [data-area="render"] [title="Удалить границу отрисовки"]').click();window.confirm=old;return true})()`)
	eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='none')return true;await sleep(50)}return false})()`)

	// Clicking the first point is the second completion path. Keep this
	// polygon for the vertex editing checks in the following stage.
	clickMouse(renderX1, renderY1)
	clickMouse(renderX2, renderY1)
	clickMouse(renderX1+125, renderY1+75)
	clickMouse(renderX2, renderY2)
	clickMouse(renderX1, renderY2)
	clickMouse(renderX1, renderY1)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='set'&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatal("render bounds polygon was not completed through its first vertex")
	}

	// Stage 15: moving a vertex remains local until pointerup.
	eval(`document.querySelector('.tree-floor.active [data-area="render"] [title="Редактировать"]').click();true`)
	editBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	editRevision := eval(`document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision`)
	dragMouse(renderX1, renderY1, renderX1+15, renderY1+10)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != editBefore {
		t.Fatal("render bounds vertex streamed during drag")
	}
	releaseMouse(renderX1+15, renderY1+10)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='setRenderBounds').length===%s+1&&document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision!==%s)return true;await sleep(50)}return false})()`, editBefore, editRevision)) != "true" {
		t.Fatal("render bounds vertex move did not commit once")
	}

	// Dragging from the polygon interior moves the complete contour.
	moveRenderBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	moveRevision := eval(`document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision`)
	dragMouse(renderX1+40, renderY1+115, renderX1+52, renderY1+123)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != moveRenderBefore {
		t.Fatal("render bounds polygon streamed during drag")
	}
	releaseMouse(renderX1+52, renderY1+123)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='setRenderBounds').length===%s+1&&document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision!==%s)return true;await sleep(50)}return false})()`, moveRenderBefore, moveRevision)) != "true" {
		t.Fatal("whole render bounds polygon move failed")
	}

	// Pressing an edge inserts a vertex; dragging it still produces one command.
	edgeX, edgeY := (renderX1+27+renderX2+12)/2, (renderY1+18+renderY1+8)/2
	insertBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	insertRevision := eval(`document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision`)
	dragMouse(edgeX, edgeY, edgeX, edgeY+20)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != insertBefore {
		t.Fatal("render bounds vertex insertion streamed during drag")
	}
	releaseMouse(edgeX, edgeY+20)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='setRenderBounds').length===%s+1&&document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision!==%s)return true;await sleep(50)}return false})()`, insertBefore, insertRevision)) != "true" {
		t.Fatalf("render bounds edge insertion failed: %s", eval(`JSON.stringify({sets:sentCommands.filter(command=>command.type==='setRenderBounds').slice(-3),toast:document.getElementById('toast').textContent,tool:document.querySelector('.tree-floor.active [data-area="render"] .tree-action.active')?.title})`))
	}

	// Select and delete the inserted vertex with a single durable update.
	deleteBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	deleteRevision := eval(`document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision`)
	clickMouse(edgeX, edgeY+20)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Delete'}));true`)
	if eval(fmt.Sprintf(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(sentCommands.filter(command=>command.type==='setRenderBounds').length===%s+1&&document.querySelector('.tree-floor.active [data-area="render"]').dataset.geometryRevision!==%s)return true;await sleep(50)}return false})()`, deleteBefore, deleteRevision)) != "true" {
		t.Fatal("render bounds vertex deletion failed")
	}

	// An invalid edit and an Escape-cancelled edit never leave the browser.
	invalidEditBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	dragMouse(renderX2+12, renderY1+8, renderX2+12, renderY2+8)
	releaseMouse(renderX2+12, renderY2+8)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != invalidEditBefore {
		t.Fatal("invalid render bounds vertex edit was committed")
	}
	dragMouse(renderX1+27, renderY1+18, renderX1+47, renderY1+38)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));true`)
	releaseMouse(renderX1+47, renderY1+38)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != invalidEditBefore {
		t.Fatal("Escape committed a cancelled render bounds edit")
	}

	// A newer authoritative geometry revision cancels the in-flight edit.
	dragMouse(renderX1+27, renderY1+18, renderX1+37, renderY1+28)
	conflictBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	eval(`(()=>{const old=window.confirm;window.confirm=()=>true;document.querySelector('.tree-floor.active [data-area="render"] [title="Удалить границу отрисовки"]').click();window.confirm=old;return true})()`)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='none')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatal("authoritative render bounds conflict update did not arrive")
	}
	releaseMouse(renderX1+37, renderY1+28)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != conflictBefore {
		t.Fatal("stale render bounds edit survived authoritative update")
	}

	// A triangle is valid, but deleting any one of its vertices is forbidden.
	eval(`document.querySelector('.tree-floor.active [data-area="render"] [title="Многоугольник"]').click();true`)
	clickMouse(renderX1, renderY1)
	clickMouse(renderX2, renderY1)
	clickMouse(renderX1+100, renderY2)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));true`)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='set'&&document.getElementById('saveStatus').textContent==='Изменения приняты')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatal("render bounds triangle setup failed")
	}
	eval(`document.querySelector('.tree-floor.active [data-area="render"] [title="Редактировать"]').click();true`)
	minimumBefore := eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`)
	clickMouse(renderX1, renderY1)
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Delete'}));true`)
	if eval(`sentCommands.filter(command=>command.type==='setRenderBounds').length`) != minimumBefore {
		t.Fatal("render bounds editor deleted below three vertices")
	}
	eval(`document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));true`)
	eval(`(()=>{const old=window.confirm;window.confirm=()=>true;document.querySelector('.tree-floor.active [data-area="render"] [title="Удалить границу отрисовки"]').click();window.confirm=old;return true})()`)
	if eval(`(async()=>{const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));for(let i=0;i<100;i++){if(document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState==='none')return true;await sleep(50)}return false})()`) != "true" {
		t.Fatal("render bounds cleanup failed")
	}
	if eval(`sentCommands.filter(c=>c.type==='properties').every(c=>!('x' in c.token)&&!('y' in c.token))`) != "true" {
		t.Fatal("property command contains coordinates")
	}
	if eval(browserModuleScenario) != "true" {
		t.Fatal("client reliability modules failed")
	}
	if eval(browserDiceRendererScenario) != "true" {
		t.Fatal("local dice renderer failed")
	}
	t.Logf("optimization metrics: %s", eval(`JSON.stringify(window.optimizationMetrics)`))
	var center struct{ X, Y float64 }
	if err := json.Unmarshal([]byte(eval(browserDraftScenario)), &center); err != nil {
		t.Fatal(err)
	}
	call("Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": center.X, "y": center.Y, "button": "left", "clickCount": 1})
	call("Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": center.X, "y": center.Y, "button": "left", "clickCount": 1})
	if eval(`document.querySelector('.token-row.selected')?.dataset.tokenId===window.heroID`) != "true" {
		t.Fatal("list centered on stale token coordinates")
	}
	if eval(`document.getElementById('tokenSize').value`) != "\"91\"" {
		t.Fatal("concurrent token size draft lost")
	}
	if eval(browserCharacterSettingsScenario) != "true" {
		t.Fatal("character settings UI scenario failed")
	}
	browserSeedPlayerView(t, s)
	if eval(browserPlayerViewScenario) != "true" {
		t.Fatal("GM Player View UI scenario failed")
	}
	if os.Getenv("ATLAS_BROWSER_CHARACTERS_DICE_ONLY") != "" {
		if len(browserErrors) > 0 {
			t.Fatalf("Browser errors: %v", browserErrors)
		}
		eval(`localStorage.setItem('atlas-sessions',JSON.stringify([JSON.parse(localStorage.getItem('atlas-browser-player'))]));true`)
		navigate()
		if eval(browserRealPlayerScenario) != "true" {
			t.Fatal("real player UI scenario failed")
		}
		return
	}
	eval(`document.getElementById('fit').click();true`)
	if eval(`(()=>{const s=document.getElementById('imageCacheBudget');s.value='128';s.dispatchEvent(new Event('change',{bubbles:true}));return localStorage.getItem('atlas-image-memory-budget-v1')==='128'})()`) != "true" {
		t.Fatal("image cache override was not saved")
	}
	eval(`(()=>{const original=globalThis.createImageBitmap;window.pressureDecodes=0;globalThis.createImageBitmap=async(...args)=>{const header=new DataView(await args[0].slice(0,24).arrayBuffer());if(header.getUint32(16)===512&&header.getUint32(20)===509)window.pressureDecodes++;return original(...args)};return true})()`)
	browserHeavyScene(t, s)
	t.Log("checking 80 native assets above the decoded-image budget")
	if eval(`(async()=>{const sleep=ms=>new Promise(r=>setTimeout(r,ms));for(let i=0;i<100;i++){if(document.querySelectorAll('.token-row').length>=80){document.getElementById('fit').click();return true}await sleep(50)}return false})()`) != "true" {
		t.Fatal("heavy scene snapshot did not arrive before camera fit")
	}
	eval(`for(let i=0;i<4;i++)document.getElementById('plus').click();true`)
	if eval(`(async()=>{const sleep=ms=>new Promise(r=>setTimeout(r,ms));for(let i=0;i<300;i++){if(performance.getEntriesByType('resource').filter(r=>r.name.includes('/api/asset/')).length>=80&&document.getElementById('diagnostics').textContent.includes('Загрузка 0'))break;await sleep(100)}await sleep(2000);const text=document.getElementById('diagnostics').textContent;const hits=Number(text.match(/кэш (\d+)/)[1]);await sleep(2000);const next=document.getElementById('diagnostics').textContent,resources=performance.getEntriesByType('resource').filter(r=>r.name.includes('/api/asset/')).length;if(Number(next.match(/кэш (\d+)/)[1])!==hits)throw Error('visible images keep decoding');if(Number(next.match(/RAM изображений ([\d.]+)/)[1])>128)throw Error('128 MiB RAM budget exceeded');if(resources<80||!next.includes('ошибки 0'))throw Error('images did not load: '+resources+'; '+next);if(!next.includes('Загрузка 0'))throw Error('image queue did not settle');return document.querySelectorAll('.token-row').length>=80})()`) != "true" {
		t.Fatal("heavy visible cache scenario failed")
	}
	if eval(`(async()=>{const sleep=ms=>new Promise(r=>setTimeout(r,ms)),s=document.getElementById('imageCacheBudget');s.value='64';s.dispatchEvent(new Event('change',{bubbles:true}));for(let i=0;i<100;i++){await sleep(100);const text=document.getElementById('diagnostics').textContent,m=text.match(/RAM изображений ([\d.]+) \/ (\d+) МБ/);if(m&&Number(m[1])<=64&&Number(m[2])===64&&text.includes('Загрузка 0'))return localStorage.getItem('atlas-image-memory-budget-v1')==='64'}throw Error('cache did not shrink to 64 MiB')})()`) != "true" {
		t.Fatal("lower image cache override was not applied")
	}
	if eval(`(async()=>{const sleep=ms=>new Promise(r=>setTimeout(r,ms)),before=window.pressureDecodes;for(let i=0;i<7;i++)document.getElementById('minus').click();await sleep(2000);for(let i=0;i<7;i++)document.getElementById('plus').click();await sleep(2000);const afterZoom=window.pressureDecodes;await sleep(2000);const settled=window.pressureDecodes;if(before<80||afterZoom-before>240||settled!==afterZoom)throw Error('zoom repeatedly decoded retained images: '+before+'/'+afterZoom+'/'+settled);return true})()`) != "true" {
		t.Fatal("zoom did not retain decoded images")
	}
	if eval(`(()=>{const c=document.getElementById('board'),g=c.getContext('2d'),colors=new Set();for(let y=100;y<c.height-100;y+=20)for(let x=100;x<c.width-100;x+=20){colors.add(Array.from(g.getImageData(x,y,1,1).data).join(','))}return colors.size>10})()`) != "true" {
		t.Fatalf("Canvas did not render map detail: %s", eval(`(()=>{const c=document.getElementById('board'),g=c.getContext('2d'),colors=new Set();for(let y=100;y<c.height-100;y+=20)for(let x=100;x<c.width-100;x+=20)colors.add(Array.from(g.getImageData(x,y,1,1).data).join(','));return JSON.stringify({colors:colors.size,bounds:document.querySelector('.tree-floor.active [data-area="render"]')?.dataset.boundsState,diagnostics:document.getElementById('diagnostics').textContent})})()`))
	}
	if len(browserErrors) > 0 {
		t.Fatalf("Browser errors: %v", browserErrors)
	}
	if !strings.Contains(result, `"mapLoaded":true`) || !strings.Contains(result, `"tokens":2`) || !strings.Contains(result, `"bitmapMode":"bitmap"`) || !strings.Contains(result, `"tiledMode":"tiled"`) {
		t.Fatal("UI smoke failed")
	}
	screenshot := call("Page.captureScreenshot", map[string]any{"format": "png"})
	if path := os.Getenv("ATLAS_SCREENSHOT"); path != "" {
		var v struct {
			Data string `json:"data"`
		}
		json.Unmarshal(screenshot, &v)
		if e := writeScreenshot(path, v.Data); e != nil {
			t.Fatal(e)
		}
	}
	eval(`localStorage.setItem('atlas-sessions',JSON.stringify([JSON.parse(localStorage.getItem('atlas-browser-player'))]));true`)
	navigate()
	if eval(browserRealPlayerScenario) != "true" {
		t.Fatal("real player UI scenario failed")
	}
	// Terminal authentication failures must not schedule reconnect attempts.
	for _, missing := range []bool{false, true} {
		badSession := ""
		if missing {
			badSession = "removed-session"
		}
		encoded, _ := json.Marshal(badSession)
		navigate()
		if eval(`(async()=>{
 const Base=WebSocket,missing=`+string(encoded)+`;
 let attempts=0;
 window.WebSocket=class extends Base{
  constructor(...args){super(...args);attempts++;}
  send(data){const hello=JSON.parse(data);hello.key='invalid';if(missing)hello.session=missing;super.send(JSON.stringify(hello));}
 };
 for(let i=0;i<100&&!document.querySelector('#resumeList button');i++)await new Promise(r=>setTimeout(r,30));
 document.querySelector('#resumeList button').click();
 await new Promise(r=>setTimeout(r,3000));
 return attempts===1&&document.getElementById('saveStatus').textContent==='Восстановление остановлено';
})()`) != "true" {
			t.Fatal("fatal auth retried")
		}
	}
}
