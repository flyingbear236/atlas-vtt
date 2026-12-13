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
func TestBrowser(t *testing.T) {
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
 if(document.getElementById('sidebarMap').hidden||!document.getElementById('sidebarObjects').hidden||!document.getElementById('sidebarMembers').hidden)throw Error('map sidebar is not default');
 document.getElementById('objectsTab').click();if(document.getElementById('sidebarObjects').hidden||!document.getElementById('sidebarMap').hidden)throw Error('objects sidebar did not open');
 document.getElementById('membersTab').click();if(document.getElementById('sidebarMembers').hidden||!document.getElementById('sidebarObjects').hidden)throw Error('members sidebar did not open');
 document.getElementById('mapTab').click();document.getElementById('sidebarToggle').click();if(!document.getElementById('sidebarFrame').classList.contains('collapsed'))throw Error('sidebar did not collapse');
 document.getElementById('objectsTab').click();if(document.getElementById('sidebarFrame').classList.contains('collapsed')||document.getElementById('sidebarObjects').hidden)throw Error('scene tab did not restore sidebar');
 if(document.getElementById('demo')||document.getElementById('sceneSelect')||document.getElementById('sceneDelete'))throw Error('removed scene controls still exist');
 if(document.querySelectorAll('.token-row').length)throw Error('new scene contains old tokens');
 campaignSummary.click();if(campaignScenes.hidden||campaignMembers.hidden)throw Error('scene navigation missing in campaign menu');campaignScenes.click();await wait(()=>!document.getElementById('campaignHome').hidden);
 let published=[...document.querySelectorAll('.scene-card')].find(card=>card.classList.contains('published'));published.querySelector('.primary').click();await wait(()=>!document.getElementById('workspace').hidden);
 if(document.querySelectorAll('.token-row').length)throw Error('tokens mixed while switching scenes');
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
 if(!document.getElementById('tokenUpload').hidden)throw Error('native token file input leaked into sidebar');document.getElementById('add').click();document.querySelector('[data-token-catalog="roster"]').click();if(document.getElementById('tokenCatalogPicker').hidden||!document.getElementById('tokenCatalogSearch')||!document.getElementById('tokenCatalogRosterTab').classList.contains('active'))throw Error('searchable character picker did not open');document.getElementById('tokenCatalogCancel').click();document.getElementById('add').click();document.getElementById('add').click();document.getElementById('addEmptyToken').click();document.getElementById('add').click();document.getElementById('addEmptyToken').click();await wait(()=>document.querySelectorAll('.token-row').length===2).catch(()=>{throw Error('token create timeout: rows='+document.querySelectorAll('.token-row').length+', connection='+document.getElementById('connection').textContent+', queued='+sentCommands.filter(c=>c.type==='create').length)});
 document.querySelector('.token-row').click();const propertiesForm=document.getElementById('properties');if(propertiesForm.parentElement!==document.getElementById('characterSettingsPanel')||document.querySelectorAll('#properties').length!==1)throw Error('token settings were not moved into character settings');await wait(()=>document.getElementById('characterPanel').dataset.characterId&&!document.getElementById('characterSummary').hidden);if(!document.querySelector('.inspector').contains(propertiesForm)||!document.getElementById('noSelection').hidden||document.getElementById('characterPanel').hidden)throw Error('right inspector is not showing character state');if(sentCommands.some(command=>command.type==='characterCreate'))throw Error('new token did not receive its character atomically');if(document.querySelectorAll('.token-floor-group').length!==1)throw Error('GM character list is not grouped by floor');const navigatorRow=document.querySelector('.token-row');if(!navigatorRow.querySelector('.token-row-focus')||!navigatorRow.querySelector('.token-row-menu'))throw Error('character navigator controls missing');const navigatorFocus=navigatorRow.querySelector('.token-row-focus'),navigatorMenu=navigatorRow.querySelector('.token-row-menu');navigatorMenu.click();if(document.getElementById('tokenContextMenu').hidden||document.getElementById('tokenContextMenu').textContent.includes('Переименовать')||!document.getElementById('tokenContextMenu').textContent.includes('Сменить этаж'))throw Error('character context menu is wrong');navigatorMenu.click();if(!document.getElementById('tokenContextMenu').hidden)throw Error('character context menu did not close');navigatorFocus.click();if(document.getElementById('characterPanel').hidden)throw Error('focus control closed the character sheet');const characterGM=document.getElementById('characterGM'),gmScope=characterGM.closest('.gm');if(!gmScope||gmScope.hidden)throw Error('character mutations are not GM-scoped');document.getElementById('characterMechanicsToggle').click();document.getElementById('characterTokenOptions').click();if(propertiesForm.hidden)throw Error('token settings are unavailable behind GM gear');const propertyCount=sentCommands.filter(command=>command.type==='properties').length,sizeInput=document.getElementById('tokenSize');for(const value of ['81','82','83']){sizeInput.value=value;sizeInput.dispatchEvent(new Event('input',{bubbles:true}))}await sleep(900);let propertyCommands=sentCommands.filter(command=>command.type==='properties');if(propertyCommands.length!==propertyCount+1)throw Error('token input was not coalesced: before='+propertyCount+' after='+propertyCommands.length+' valid='+propertiesForm.checkValidity()+' selected='+document.querySelector('.token-row.selected')?.dataset.tokenId);if(propertyCommands.at(-1).properties.size!==83)throw Error('token autosave lost final size');const opacityCount=propertyCommands.length,opacityInput=document.getElementById('tokenOpacity');opacityInput.value='0.5';opacityInput.dispatchEvent(new Event('change',{bubbles:true}));await wait(()=>sentCommands.filter(command=>command.type==='properties').length===opacityCount+1);propertyCommands=sentCommands.filter(command=>command.type==='properties');if(propertyCommands.at(-1).properties.opacity!==0.5)throw Error('token opacity was not sent as a numeric field patch');if(!propertiesForm.querySelector('button[type=submit]').hidden)throw Error('token save button is visible');document.getElementById('characterMechanicsToggle').click();
 const profile=document.getElementById('profileMenu'),rail=document.getElementById('sceneTabs');if(!profile.contains(document.getElementById('viewMode'))||!rail.contains(document.getElementById('definitionsOpen'))||!rail.contains(document.getElementById('mediaLibraryToggle'))||!document.getElementById('sidebarObjects').contains(document.getElementById('characterIDToggle')))throw Error('contextual navigation misplaced');profile.querySelector('summary').click();if(!profile.open||!document.getElementById('viewMode').getBoundingClientRect().width)throw Error('profile mode switch unavailable');profile.querySelector('summary').click();const journalToggle=document.getElementById('diceJournalToggle'),rollJournal=document.getElementById('diceJournal');journalToggle.click();if(rollJournal.hidden||rollJournal.parentElement!==journalToggle.parentElement||rollJournal.getBoundingClientRect().top<journalToggle.getBoundingClientRect().bottom)throw Error('journal not anchored below toggle');journalToggle.click();const panBoard=document.getElementById('board'),panRect=panBoard.getBoundingClientRect(),panX=panRect.left+panRect.width/2,panY=panRect.top+panRect.height/2,selectedBeforePan=document.querySelector('.token-row.selected')?.dataset.tokenId;panBoard.onpointerdown({button:1,pointerId:91,clientX:panX,clientY:panY,preventDefault(){}});panBoard.onpointermove({pointerId:91,clientX:panX+30,clientY:panY+20,shiftKey:false});panBoard.onpointerup();if(document.querySelector('.token-row.selected')?.dataset.tokenId!==selectedBeforePan||document.getElementById('characterPanel').hidden)throw Error('middle-button pan closed the character sheet');
 const idCommands=sentCommands.length,idToggle=document.getElementById('characterIDToggle'),fullCharacterID=document.getElementById('characterPanel').dataset.characterId;if(idToggle.hidden)throw Error('GM character ID toggle is hidden');idToggle.click();await wait(()=>document.getElementById('characterName').textContent.startsWith('['+fullCharacterID.slice(0,8)+']'));if(sentCommands.length!==idCommands||![...Object.keys(localStorage)].some(key=>key.startsWith('atlas-character-ids-v1/')&&localStorage.getItem(key)==='1'))throw Error('character ID toggle is not local-only');const selectedTokenRow=document.querySelector('.token-row.selected');document.getElementById('board').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));if(!document.getElementById('characterPanel').hidden)throw Error('character inspector remained visible after deselection');selectedTokenRow.click();if(document.getElementById('characterPanel').hidden||document.getElementById('characterSummary').hidden||!document.getElementById('characterPanel').inert)throw Error('character inspector blinked while reselecting a token');await wait(()=>!document.getElementById('characterPanel').inert&&document.getElementById('characterPanel').dataset.characterId===fullCharacterID);
 document.getElementById('fit').click();await sleep(2500);document.getElementById('reconnect').click();await sleep(2000);await wait(()=>document.getElementById('connection').textContent.includes('В сети'));await wait(()=>!document.getElementById('workspace').hidden);await wait(()=>document.getElementById('diagnostics').textContent.includes('Загрузка 0'));const representationEntries=performance.getEntriesByType('resource').filter(r=>r.name.includes('/api/asset/')),representationPaths=representationEntries.map(r=>new URL(r.name).pathname);if(!representationPaths.some(path=>path.endsWith('/image.png'))||!representationPaths.some(path=>/\/0_\d+_\d+\.png$/.test(path)))throw Error('representations did not use common SceneElement render path');
	const assetEntries=()=>performance.getEntriesByType('resource').filter(r=>r.name.includes('/api/asset/')),requests=assetEntries().length,requestCounts=new Map();for(const entry of assetEntries()){const path=entry.name.split('?')[0];requestCounts.set(path,(requestCounts.get(path)||0)+1)}document.querySelector('#sceneMenu summary').click();document.getElementById('toScenes').click();await wait(()=>!document.getElementById('campaignHome').hidden);await sleep(500);if(assetEntries().length!==requests)throw Error('campaign home continued scene loading');
	published=[...document.querySelectorAll('.scene-card')].find(card=>card.classList.contains('published'));published.querySelector('.primary').click();await wait(()=>!document.getElementById('workspace').hidden);await wait(()=>document.querySelectorAll('.token-row').length===2);await wait(()=>document.getElementById('diagnostics').textContent.includes('Загрузка 0'));await sleep(500);const reopenedCounts=new Map();for(const entry of assetEntries()){const path=entry.name.split('?')[0];reopenedCounts.set(path,(reopenedCounts.get(path)||0)+1)}for(const [path,count] of requestCounts)if((reopenedCounts.get(path)||0)>count)throw Error('reopening scene reloaded cached representation: '+path);
 return {tokens:document.querySelectorAll('.token-row').length,mapLoaded:document.getElementById('emptyMap').hidden,bitmapMode:bitmapAsset.renderMode,tiledMode:tiledAsset.renderMode,representationRequests:representationEntries.length,diagnostics:document.getElementById('diagnostics').textContent};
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
