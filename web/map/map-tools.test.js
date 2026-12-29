import {test} from 'node:test';
import assert from 'node:assert/strict';
import {tokenMovementError} from '../combat/combat-ui.js';
import {assetLocked,compositeFloors,elementsAtPoint,orderedLayers,transitionHit,transformTransitionEndpoint} from '../scene/scene-content.js';
import {ObstacleEditor} from './obstacle-editor.js';
import {SettingsCenter} from '../ui/settings.js';
import {pageMarkup} from '../ui/settings-pages.js';
import {MapToolsRuntime,SceneLoadWarning,calibrationFrom,calibrationWithGrid,gridPresentation,rulerLabel,orthogonalEnd,physicalDistance,worldSize,worldDistance,gridSpec,inkBounds,intersectsInk,settingsOf} from './map-tools.js';

test('turn completion cannot skip a refreshed decision or repeat a pending command',()=>{
 const v={inCombat:true,turnId:'one',active:'a',round:2,entries:[{}]};
 const sent=[],runtime={getState:()=>({scene:{id:'s'},initiative:v,combatHud:{canEnd:true}}),isGM:()=>false,
  queue:(kind,cmd)=>{sent.push(cmd.initiativeCommand);return true;},combatHUD:{refresh(){}},combatTracker:{refresh(){}}};
 const finish=MapToolsRuntime.prototype.finishTurn.bind(runtime);
 assert.ok(finish());assert.equal(finish(),false);
 v.window={at:'turn_end',version:3};
 MapToolsRuntime.prototype.refreshCombatHUD.call(runtime);
 assert.equal(finish(),false);assert.equal(finish(2,'one'),false);assert.equal(finish(3,'old'),false);
 assert.ok(finish(3,'one'));assert.equal(finish(3,'one'),false);
 assert.deepEqual(sent.map(c=>c.skipVersion),[undefined,3]);
});

function mockMapTools(t){
 const node=()=>({children:[],dataset:{},style:{},classList:{toggle(){}},append(...children){this.children.push(...children);},
  closest(){return this;},after(){},addEventListener(){},setAttribute(key,value){this[key]=value;},getContext(){return {};}});
 const previous=globalThis.document;
 globalThis.document={createElement:node,createTextNode:text=>text,getElementById:node};
 t.after(()=>{if(previous===undefined)delete globalThis.document;else globalThis.document=previous;});

 const createRuntime=tokenEffectControl=>{
  const board=node();board.parentElement=node();
  return new MapToolsRuntime({board,dock:node(),combatSettingsMount:node(),tokenEffectControl,getState:()=>null,isGM:()=>false});
 };
 return {node,createRuntime};
}

test('map tools initialize before a scene loads and mount the optional token effect control',t=>{
 const {node,createRuntime}=mockMapTools(t);
 const control=node(),withControl=createRuntime(control),withoutControl=createRuntime();
 assert.equal(withControl.tracker.children[0],control);
 assert.equal(withoutControl.tracker.children[0],withoutControl.combatTracker.navigation);
});

test('GM administrative movement defaults on and shares one switch across the toolbar and settings',async t=>{
 const state={scene:{id:'s'},initiative:{inCombat:false}};
 let gm=true;
 const r=mockMapTools(t).createRuntime(),button=r.adminMovement;
 const strip=r.root.children.find(child=>child.className==='map-tools-strip');
 assert.ok(strip.children.includes(button));
 r.getState=()=>state;r.isGM=()=>gm;
 r.refreshMovementControls();
 assert.equal(button.hidden,false);
 assert.equal(r.administrativeMovement(),true);
 assert.equal(button['aria-pressed'],'true');
 button.onclick();
 assert.equal(r.administrativeMovement(),false);
 assert.equal(button['aria-pressed'],'false');
 state.initiative.inCombat=true;r.refreshMovementControls();
 assert.equal(button.hidden,false);
 assert.equal(r.administrativeMovement(),false);
 const settings={tools:r,allowed:()=>true,values:()=>({adminMoving:r.administrativeMovement(),calibration:{metersPerUnit:.01}}),
  state:()=>state,dialog:{open:false},status(message,error){if(error)assert.fail(message);}};
 assert.match(pageMarkup('map',settings.values(),{}),/aria-checked="false" data-toggle="adminMoving"/);
 await SettingsCenter.prototype.change.call(settings,'adminMoving',true);
 assert.equal(r.administrativeMovement(),true);
 assert.equal(button['aria-pressed'],'true');
 state.initiative.inCombat=false;r.refreshMovementControls();
 assert.equal(r.administrativeMovement(),true);
 button.onclick();state.scene.id='other';r.refreshMovementControls();
 assert.equal(r.administrativeMovement(),false);
 button.onclick();gm=false;r.refreshMovementControls();
 assert.equal(button.hidden,true);
 assert.equal(button['aria-pressed'],'false');
 assert.equal(r.administrativeMovement(),false);
 r.setAdministrativeMovement(false);
 gm=true;r.refreshMovementControls();
 assert.equal(button['aria-pressed'],'true');
});

test('vision cones share one local switch and respect the campaign permission',async t=>{
 const state={scene:{id:'s'},vision:{},visionVisual:{}},sent=[];
 const r=mockMapTools(t).createRuntime(),button=r.coneButton;
 r.getState=()=>state;r.isGM=()=>true;r.changed=()=>{};r.send=msg=>sent.push(msg);
 r.syncVisionCones();
 assert.equal(button['aria-pressed'],'false');
 button.onclick();
 assert.deepEqual(sent.pop(),{type:'visionCones',sceneId:'s',enabled:true});
 assert.equal(button['aria-pressed'],'true');
 const settings={tools:r,allowed:()=>true,values:()=>({showCones:r.showCones,allowPlayerCones:true,fieldOfView:true,sources:[],calibration:{metersPerUnit:.01}}),
  state:()=>state,visual:()=>state.visionVisual,saveVisual:v=>{state.visionVisual=v;},dialog:{open:false},status(message,error){if(error)assert.fail(message);}};
 const html=pageMarkup('vision',settings.values(),{});
 assert.match(html,/aria-checked="true" data-toggle="showCones"/);
 assert.match(html,/aria-checked="true" data-toggle="allowPlayerCones"/);
 await SettingsCenter.prototype.change.call(settings,'showCones',false);
 assert.equal(sent.pop().enabled,false);
 assert.equal(button['aria-pressed'],'false');
 r.isGM=()=>false;r.syncVisionCones();
 assert.equal(button.hidden,false);
 button.onclick();state.visionCones={};
 await SettingsCenter.prototype.change.call(settings,'allowPlayerCones',false);
 r.syncVisionCones();
 assert.equal(button.hidden,true);
 assert.equal(state.visionCones,undefined);
 assert.equal(r.showCones,false);
 r.isGM=()=>true;r.refreshMovementControls();
 assert.equal(button.hidden,false);
});

test('calibration stores scene units; zoom and display-unit switches preserve the physical distance',()=>{
 const a={x:100,y:-50},b=orthogonalEnd(a,{x:300,y:-49});
 assert.deepEqual(b,{x:300,y:-50});
 const reference=calibrationFrom(a,b,5,'ft');assert.ok(reference);assert.equal(reference.cellSize,undefined);
 const calibration=calibrationWithGrid(reference,5,'ft');assert.ok(calibration);
 const settings={...settingsOf(null),unit:'ft',calibration};
 assert.equal(physicalDistance(200,settings),5);
 const pointFromScreen=(camera,screen)=>({x:camera.x+screen.x/camera.scale,y:camera.y+screen.y/camera.scale});
 for(const scale of [.015,.5,1,4]){
  const camera={x:-150,y:50,scale};
  const screen=p=>({x:(p.x-camera.x)*scale,y:(p.y-camera.y)*scale});
  assert.ok(Math.abs(physicalDistance(worldDistance(pointFromScreen(camera,screen(a)),pointFromScreen(camera,screen(b))),settings)-5)<1e-10);
 }
 assert.ok(Math.abs(physicalDistance(200,{...settings,unit:'m'})-1.524)<1e-10);
 assert.ok(Math.abs(physicalDistance(200,{...settings,unit:'cm'})-152.4)<1e-10);
 assert.ok(Math.abs(worldSize(5,settings)-200)<1e-10);
 assert.deepEqual(gridSpec(settings),{step:200,x:100,y:-50});
 assert.deepEqual(gridSpec({...settings,unit:'m'}),gridSpec(settings));
});
test('uncalibrated, degenerate and invalid measurements are explicit',()=>{
 const a={x:0,y:0};assert.equal(physicalDistance(100,settingsOf(null)),null);assert.equal(worldSize(1,settingsOf(null)),null);
 assert.equal(calibrationFrom(a,a,1,'m'),null);assert.equal(calibrationFrom(a,{x:1,y:0},0,'m'),null);assert.equal(calibrationFrom(a,{x:1,y:0},Infinity,'m'),null);
 assert.deepEqual(orthogonalEnd(a,{x:1,y:-30}),{x:0,y:-30});
 assert.match(rulerLabel(100,settingsOf(null),true),/«Масштаб»/);assert.match(rulerLabel(100,settingsOf(null),false),/ведущим/);
});
test('ink bounds include brush radius, even for dots and erasers',()=>{
 const dot=inkBounds({points:[{x:100,y:100}],width:20});assert.deepEqual(dot,{left:90,top:90,right:110,bottom:110});
 assert.equal(intersectsInk(dot,{left:110,right:120,top:90,bottom:100}),true);
 assert.equal(intersectsInk(dot,{left:111,right:120,top:90,bottom:100}),false);
 const eraser=inkBounds({points:[{x:0,y:0},{x:-10,y:15}],width:4,erase:true});assert.deepEqual(eraser,{left:-12,top:-2,right:2,bottom:17});
});
function surface(){return {hidden:true,width:1,height:1};}
function recordingContext(){const calls=[];return new Proxy({calls,measureText:()=>({width:10})},{get(o,k){if(k in o)return o[k];return (...args)=>calls.push([k,...args]);},set(o,k,v){o[k]=v;calls.push([k,v]);return true;}});}
function runtime(){const r=Object.create(MapToolsRuntime.prototype),camera={x:0,y:0,scale:1},state={id:'c',scene:{id:'s'},you:{id:'player'},mapTools:{...settingsOf(null)}};let floor='f';Object.assign(r,{getState:()=>state,getFloor:()=>floor,getCamera:()=>camera,context:{key:'c/s/f',sceneId:'s',floorId:'f'},inkWarning:new SceneLoadWarning({hidden:true}),elementWarning:new SceneLoadWarning({hidden:true}),ready:true,inkDirty:true,transientDirty:true,board:{width:200,height:200,clientWidth:100,clientHeight:100},inkCanvas:surface(),transientCanvas:surface(),inkCtx:recordingContext(),transientCtx:recordingContext(),batches:[],pending:new Map(),remote:new Map(),refreshUI(){},toast(){}});return {r,camera,setFloor:f=>floor=f};}
const event=(ink,id='p')=>({type:'mapEvent',sceneId:'s',floorId:'f',memberId:'player',event:{kind:'ink',ink,id}});
test('idle overlay allocates no surface; committed batches draw incrementally; eraser affects only ink',()=>{
 const {r,camera}=runtime();r.tick(100);assert.equal(r.inkCanvas.width,1);assert.equal(r.transientCanvas.width,1);
 const pen={points:[{x:10,y:10},{x:20,y:20}],color:'#f4f4f4',width:4};r.handle(event(pen));r.tick(110);assert.equal(r.inkCanvas.width,150);assert.equal(r.transientCanvas.width,1);
 const after=r.inkCtx.calls.length;r.tick(120);assert.equal(r.inkCtx.calls.length,after);
 r.handle(event({...pen,erase:true},'erase'));assert.ok(r.inkCtx.calls.some(c=>c[0]==='globalCompositeOperation'&&c[1]==='destination-out'));
 assert.equal(r.transientCtx.calls.length,0);const clearCount=()=>r.inkCtx.calls.filter(c=>c[0]==='clearRect').length;assert.equal(clearCount(),1);
 camera.x=500;r.tick(130);assert.equal(r.inkCanvas.width,1);const calls=r.inkCtx.calls.length;r.tick(140);assert.equal(r.inkCtx.calls.length,calls);
 camera.x=0;r.tick(150);assert.equal(r.inkCanvas.width,150);assert.equal(clearCount(),2);
 r.handle({type:'mapEvent',sceneId:'s',floorId:'f',event:{kind:'clear'}});r.tick(160);assert.equal(r.inkCanvas.width,1);
});
test('brush maps left and right drags to independent paint and eraser strokes',()=>{
 const {r,camera}=runtime(),sent=[];
 camera.scale=2;
 Object.assign(r,{mode:'pen',nonce:'tab',sequence:0,width:8,eraserWidth:30,color:'#f4f4f4',
  isGM:()=>false,send:msg=>{sent.push(msg.mapEvent);return true;}});
 Object.assign(r.board,{focus(){},setPointerCapture(){},getBoundingClientRect:()=>({left:0,top:0})});
 const mouse=(button,clientX=5)=>({button,pointerId:1,clientX,clientY:8,preventDefault(){}});
 assert.equal(r.allowed('erase'),false);
 assert.equal(r.pointerDown(mouse(1)),false);
 for(const button of [2,0]){
  assert.equal(r.pointerDown(mouse(button)),true);
  assert.equal(r.pointerUp(mouse(button,40),true),true);
  assert.equal(r.mode,'pen');
 }
 assert.deepEqual(sent.map(e=>[e.ink.erase,e.ink.width]),[[true,15],[false,4],[false,4]]);
 assert.equal(sent[1].stroke,sent[2].stroke);
 assert.notEqual(sent[0].stroke,sent[1].stroke);
 r.getState().mapTools.blockDrawing=true;
 assert.equal(r.pointerDown(mouse(2)),false);
 r.mode='ruler';assert.equal(r.pointerDown(mouse(2)),false);
});

test('Ctrl wheel reaches the active brush before zoom and keeps the ink sliders in sync',async t=>{
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const r=mockMapTools(t).createRuntime(),sent=[];
 const camera={x:0,y:0,scale:2};
 Object.assign(r,{mode:'pen',getState:()=>({mapTools:settingsOf(null)}),getFloor:()=>'f',getCamera:()=>camera,changed(){},
  context:{sceneId:'s',floorId:'f'},ready:true,send:msg=>{sent.push(msg.mapEvent);return true;}});
 Object.assign(r.board,{focus(){},setPointerCapture(){},getBoundingClientRect:()=>({left:0,top:0})});
 const inactive={resizeBrush:()=>false};
 let zooms=0;
 const c={canvas:{},drag:null,mapTools:r,npcManager:inactive,obstacleEditor:inactive,areaEditor:inactive,zoom(){zooms++;},point:()=>({x:0,y:0})};
 runInNewContext(source.slice(source.indexOf('canvas.onwheel=e=>'),source.indexOf('function lookTokenPose(')),c);
 const wheel=(deltaY,buttons=0,ctrlKey=true)=>c.canvas.onwheel({deltaY,buttons,ctrlKey,preventDefault(){}});
 wheel(-100);assert.ok(r.width>6);assert.equal(r.eraserWidth,24);
 const mouse={button:2,pointerId:1,clientX:10,clientY:20,preventDefault(){}};
 r.pointerDown(mouse);r.flush(500);
 wheel(100,2);
 assert.ok(r.eraserWidth<24);
 assert.equal(r.gesture.width,r.eraserWidth/2);
 r.pointerUp(mouse,true);assert.equal(sent.length,0);
 for(const field of ['width','eraserWidth']){
  const {slider,output}=r.sizeControls[field];
  assert.equal(slider.value,String(r[field]));assert.equal(output.value,slider.value);
 }
 r.pointerDown(mouse);r.pointerUp(mouse,true);
 assert.equal(sent.length,1);assert.equal(sent[0].ink.width,r.eraserWidth/2);
 for(let i=0;i<80;i++){wheel(-100);wheel(100,2);}
 assert.equal(r.width,60);assert.equal(r.eraserWidth,2);
 assert.equal(zooms,0);
 wheel(-100,0,false);r.mode='ruler';wheel(-100);
 assert.equal(zooms,2);
});

test('one pointer gesture has a stable stroke id but each streamed batch gets its own acknowledgement',()=>{
 const {r}=runtime(),sent=[];
 Object.assign(r,{nonce:'tab',sequence:0,send:msg=>{sent.push(msg.mapEvent);return true;}});
 function start(mode){
  r.gesture={id:1,mode,dirty:true,lastSent:0,width:4,color:'#f4f4f4',points:[{x:1,y:2}]};
 }
 start('pen');r.flush(100);
 r.gesture.points.push({x:8,y:12});r.gesture.dirty=true;r.flush(170);
 r.cancelGesture();
 assert.ok(r.drawing);
 assert.ok(sent[0].stroke);
 assert.equal(sent[1].stroke,sent[0].stroke);
 assert.notEqual(sent[0].id,sent[1].id);
 for(const batch of sent)r.handle(event(batch.ink,batch.id));
 assert.equal(r.drawing,false);
 start('erase');r.flush(240,true);
 assert.notEqual(sent[2].stroke,sent[0].stroke);
 assert.ok(sent[2].ink.erase);
});

test('ink undo and redo keep intervening paint and erasers in server order after a snapshot',()=>{
 const {r}=runtime();
 const batch=(order,stroke,erase=false)=>({order,stroke,erase,width:5,color:'#ff5b67',points:[{x:2,y:4}]});
 const original=[batch(1,'mine'),batch(2,'other'),batch(3,'mine'),batch(4,'',true)];
 const context={sceneId:'s',floorId:'f'};
 r.handle({...context,type:'mapInkSnapshot',batches:original});r.tick(100);
 const undo={...context,type:'mapEvent',event:{kind:'inkUndo',id:'mine'}};
 const orders=()=>r.batches.map(b=>b.ink.order);
 r.handle({...undo,floorId:'another'});assert.deepEqual(orders(),[1,2,3,4]);
 r.handle(undo);assert.deepEqual(orders(),[2,4]);assert.ok(r.inkDirty);
 r.tick(120);r.handle(event(batch(5,'later')));
 r.handle({...context,type:'mapEvent',event:{kind:'inkRedo',id:'mine'},batches:[original[0],original[2]]});
 assert.deepEqual(orders(),[1,2,3,4,5]);
 assert.ok(r.batches[3].ink.erase);
 assert.ok(r.inkDirty);
 r.tick(130);assert.equal(r.inkDirty,false);
});

test('drawing overload warns without rejecting ink; dismissal lasts until the canvas is cleared',()=>{
 const {r}=runtime(),pen={points:[{x:10,y:10}],width:4,color:'#f4f4f4'};
 const overloaded={...event(pen),inkOverBudget:true};
 r.handle(overloaded);assert.equal(r.batches.length,1);assert.equal(r.inkWarning.node.hidden,false);
 r.inkWarning.dismiss();r.handle(overloaded);assert.equal(r.batches.length,2);assert.equal(r.inkWarning.node.hidden,true);
 r.handle({type:'mapInkSnapshot',sceneId:'s',floorId:'f',batches:[pen],inkOverBudget:true});assert.equal(r.inkWarning.node.hidden,true);
 r.handle({type:'mapEvent',sceneId:'s',floorId:'f',event:{kind:'clear'}});assert.equal(r.inkWarning.node.hidden,true);
 r.handle(overloaded);assert.equal(r.inkWarning.node.hidden,false);
 r.inkWarning.dismiss();r.inkWarning.update('c/s/other',true);assert.equal(r.inkWarning.node.hidden,false);
});
test('scene image warning is advisory and re-arms only after returning below threshold',()=>{
 const {r}=runtime();r.updateSceneElementWarning(100000);assert.equal(r.elementWarning.node.hidden,true);
 r.updateSceneElementWarning(100001);assert.equal(r.elementWarning.node.hidden,false);
 r.elementWarning.dismiss();r.updateSceneElementWarning(100002);assert.equal(r.elementWarning.node.hidden,true);
 r.updateSceneElementWarning(100000);r.updateSceneElementWarning(100001);assert.equal(r.elementWarning.node.hidden,false);
});
test('stale floor events cannot change another floor and pointers expire',()=>{
 const {r,setFloor}=runtime();r.handle({...event({points:[{x:10,y:10}],width:4,color:'#f4f4f4'}),floorId:'other'});assert.equal(r.batches.length,0);
 r.remote.set('sender',{kind:'laser',b:{x:10,y:10},expires:200});r.tick(100);assert.equal(r.transientCanvas.width,150);r.tick(201);assert.equal(r.transientCanvas.width,1);
 setFloor('other');r.tick(300);assert.equal(r.inkCanvas.hidden,true);
});


test('reference in centimeters, independently sized and repositioned grid, and local visibility',()=>{
 const reference=calibrationFrom({x:10,y:15},{x:310,y:15},300,'cm');
 const half=calibrationWithGrid(reference,50,'cm',{x:7,y:8});
 const foot=calibrationWithGrid(reference,1,'ft',{x:-3,y:6});
 assert.ok(half&&foot);assert.deepEqual(gridSpec({calibration:half}),{step:50,x:7,y:8});
 assert.ok(Math.abs(foot.cellSize-30.48)<1e-10);
 for(const c of [half,foot])assert.equal(physicalDistance(300,{unit:'m',calibration:c}),3);
 for(const invalid of [0,-1,Infinity,NaN,1e12,1e-20])assert.equal(calibrationWithGrid(reference,invalid,'m'),null);
 assert.equal(calibrationWithGrid(reference,1,'m',{x:Infinity,y:0}),null);
 const state={id:'c',scene:{id:'s'},mapTools:{...settingsOf(null),calibration:half,gridHidden:true}};
 const base=gridPresentation(state,null,null);assert.equal(base.visible,false);
 assert.equal(gridPresentation(state,null,{key:base.key,visible:true}).visible,true);
 const wizard={step:3,calibration:reference,gridLength:'1',gridUnit:'m',origin:{x:12,y:14},gridVisible:true};
 const preview=gridPresentation(state,wizard,null);assert.equal(preview.visible,true);assert.equal(preview.preview,true);assert.equal(gridSpec(preview.settings).step,100);
 assert.equal(gridPresentation(state,{...wizard,gridLength:''},null).visible,false);
 assert.equal(gridPresentation(state,null,null).visible,false);assert.equal(state.mapTools.calibration,half);
});

function wizardRuntime(){
 const {r}=runtime(),queued=[];let reset=0,gm=true,accept=true;
 const control=()=>({hidden:false,value:'',checked:false,disabled:false,textContent:'',classList:{remove(){}},focus(){},select(){}});
 Object.assign(r,{isGM:()=>gm,beforeActivate:()=>true,changed(){},queue(type,payload){if(!accept)return false;queued.push({type,payload});return true;},resetGridPreference(){reset++;},buttons:{},root:{hidden:false,contains:()=>true},mode:'',wizard:null,rulerHelp:control(),wizardPanel:control(),wizardProgress:control(),wizardTitle:control(),wizardText:control(),wizardFields:control(),wizardGridOptions:control(),wizardBack:control(),wizardNext:control(),wizardLengthLabel:control(),wizardLength:control(),wizardUnit:control(),wizardVisible:control(),wizardMessage:control(),refreshBrush(){}});
 const style=new Map();
 r.board.classList={toggle(key,on){this[key]=on;},remove(key){delete this[key];}};
 Object.assign(r.board,{style:{setProperty:(name,value)=>style.set(name,value),removeProperty:name=>style.delete(name),getPropertyValue:name=>style.get(name)||''},focus(){},setPointerCapture(){},getBoundingClientRect:()=>({left:0,top:0})});
 return {r,queued,reset:()=>reset,setGM:value=>gm=value,setAccept:value=>accept=value};
}
function pickReference(r){
 const evt=(clientX,clientY)=>({clientX,clientY,pointerId:1,button:0,preventDefault(){}});
 assert.equal(r.pointerDown(evt(10,20)),true);assert.equal(r.pointerUp(evt(310,21),true),true);assert.equal(r.wizard.step,2);
 r.wizardLength.value='300';r.wizardUnit.value='cm';r.updateWizardInput();assert.equal(r.wizardNext.disabled,false);r.wizardNextStep();assert.equal(r.wizard.step,3);
}
test('V toggles pan from the sidebar and Space is temporary during targeting',async()=>{
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const {r}=wizardRuntime(),request={preparation:true},chain={last:'A'};
 const c={state:{},canvas:r.board,mapTools:r,previewSwitchPending:false,workspaceActive:()=>true,objectPointer:null,
  textControl:target=>target.editable,document:{querySelector:()=>null},hideAreaInspection(){},objectPresentation:{pointer(){}},
  dirty:false,actionTargetPicker:{request},obstacleEditor:{chain}};
 c.canvas.classList.add=key=>c.canvas.classList[key]=true;
 r.beforeActivate=()=>assert.fail('pan cannot exit the active editor');
 runInNewContext(source.slice(source.indexOf('let spacePressed='),source.indexOf("document.addEventListener('keydown',e=>{if(handleMapToolShortcut")),c);
 const press=(code,mods={})=>c.handleMapToolShortcut({code,target:{},preventDefault(){},...mods});
 assert.equal(press('KeyV'),true);assert.equal(r.hand,true);
 press('KeyV',{repeat:true});assert.equal(r.hand,true);
 press('KeyV');assert.equal(r.hand,false);
 assert.equal(press('KeyV',{ctrlKey:true}),false);
 assert.equal(press('KeyV',{target:{editable:true}}),false);
 const button={closest:()=>true};
 c.canvas.matches=()=>false;
 assert.equal(press('Space',{target:button}),false);
 c.canvas.matches=selector=>selector===':hover';
 assert.equal(press('Space',{target:button}),true);assert.ok(c.canvas.classList['is-space-panning']);
 c.releaseSpace();assert.ok(!c.canvas.classList['is-space-panning']);
 assert.equal(r.hand,false);assert.equal(c.actionTargetPicker.request,request);assert.equal(c.obstacleEditor.chain,chain);
});

test('panel pointer defaults are independent and restore explicit choices after editor cleanup',()=>{
 const {r}=wizardRuntime();
 r.restorePointer('obstacles');assert.ok(!r.hand);
 r.restorePointer('bestiary');assert.equal(r.hand,true);
 r.activate('cursor');
 r.restorePointer('obstacles');r.activate('hand');
 r.deactivate();r.restorePointer('bestiary');assert.equal(r.hand,false);
 r.restorePointer('obstacles');assert.equal(r.hand,true);
 r.restorePointer('');assert.equal(r.hand,false);
 r.restorePointer('obstacles');assert.equal(r.board.classList['is-map-hand'],true);
});

test('Escape closes map panels without switching Hand to Cursor',()=>{
 const {r}=wizardRuntime();
 Object.assign(r,{areaPanel:{hidden:false},areasButton:{focus(){}},tracker:{hidden:true}});
 r.activate('hand');
 assert.equal(r.hand,true);
 assert.equal(r.escape({target:r.board}),true);
 assert.equal(r.areaPanel.hidden,true);
 assert.equal(r.escape({target:r.board}),false);
 r.activate('hand');
 assert.equal(r.hand,true);
 assert.equal(r.board.classList['is-map-hand'],true);
 r.activate('cursor');
 assert.equal(r.hand,false);
 assert.equal(r.mode,'');
 assert.equal(r.board.style.getPropertyValue('--map-tool-cursor'),'');
});
test('wizard cancellation from every step (including Escape in input) sends no commands',()=>{
 const {r,queued}=wizardRuntime();r.startWizard();assert.equal(r.wizard.step,1);assert.equal(r.escape({target:r.board}),true);assert.equal(r.wizard,null);
 r.startWizard();pickReference(r);r.wizardBackStep();assert.equal(r.wizard.step,2);assert.equal(r.escape({target:r.wizardLength}),true);assert.equal(r.wizard,null);
 r.startWizard();pickReference(r);r.wizardBackStep();assert.equal(r.wizard.step,2);r.wizardBackStep();assert.equal(r.wizard.step,1);
 pickReference(r);r.wizardLength.value='50';r.wizardUnit.value='cm';r.wizardVisible.checked=false;r.updateWizardInput();
 assert.equal(r.gridPresentation(null).visible,false);assert.equal(r.escape({target:r.wizardLength}),true);assert.equal(r.wizard,null);assert.equal(r.mode,'');assert.equal(r.wizardPanel.hidden,true);assert.equal(queued.length,0);assert.equal(r.getState().mapTools.calibration.metersPerUnit,0);
});
test('wizard queues a single atomic settings patch only on successful Save; grid-only mode preserves scale',()=>{
 const {r,queued,reset,setGM,setAccept}=wizardRuntime();r.startWizard();pickReference(r);
 r.wizardLength.value='0';r.updateWizardInput();r.wizardNextStep();assert.equal(queued.length,0);
 r.wizardLength.value='50';r.wizardUnit.value='cm';r.wizardVisible.checked=false;r.updateWizardInput();
 assert.equal(r.pointerDown({clientX:7,clientY:8,pointerId:1,button:0,preventDefault(){}}),true);
 setAccept(false);r.wizardNextStep();assert.equal(r.wizard.step,3);assert.equal(queued.length,0);
 setAccept(true);r.wizardNextStep();assert.equal(queued.length,1);assert.equal(reset(),1);assert.equal(r.wizard,null);
 const patch=queued[0].payload.mapToolPatch;assert.deepEqual(queued[0],{type:'mapToolsSet',payload:{mapToolPatch:{calibration:{metersPerUnit:.01,cellSize:50,origin:{x:7,y:8}},unit:'cm',gridHidden:true}}});
 r.getState().mapTools={...settingsOf(null),...patch};r.startWizard(true);assert.equal(r.wizard.step,3);assert.equal(r.wizard.gridOnly,true);assert.equal(r.wizardBack.hidden,true);
 r.wizardLength.value='3';r.updateWizardInput();assert.equal(r.escape({target:r.wizardLength}),true);assert.equal(queued.length,1);assert.equal(r.getState().mapTools.calibration.cellSize,50);r.startWizard(true);
 r.wizardLength.value='2';r.wizardUnit.value='m';r.updateWizardInput();r.wizardNextStep();assert.equal(queued.length,2);assert.equal(queued[1].payload.mapToolPatch.calibration.metersPerUnit,.01);assert.equal(queued[1].payload.mapToolPatch.calibration.cellSize,200);
 setGM(false);r.startWizard();assert.equal(r.wizard,null);assert.equal(queued.length,2);
});

test('manual area is queued only after a calibrated GM picks a point; Escape cancels',()=>{
 const {r,queued,setGM}=wizardRuntime();
 Object.assign(r,{areaPanel:{hidden:false},manualAreaSelect:{value:'burning'},manualAreaRadius:{value:'3'},manualAreaDuration:{value:'-1'},manualAreaColor:{value:'#e2a36e'},manualAreaVisible:{checked:false},manualAreaPhase:{value:'turn_start'},manualAreaRetain:{checked:true},manualSourceInputs:[['source.damage',{value:'15'}]]});
 r.startManualArea();assert.equal(r.mode,'');assert.equal(queued.length,0);
 r.getState().mapTools={...settingsOf(null),calibration:{metersPerUnit:.1,cellSize:10,origin:{x:0,y:0}}};
 setGM(false);r.startManualArea();assert.equal(r.mode,'');setGM(true);
 r.startManualArea();assert.equal(r.mode,'area');assert.equal(r.escape({target:r.board}),true);assert.equal(r.manualAreaDraft,null);assert.equal(queued.length,0);
 r.startManualArea();const event={clientX:12,clientY:34,pointerId:1,button:0,preventDefault(){}};
 const area=r.manualAreaDraft;
 r.beforeActivate=()=>assert.fail('switching the pointer must preserve the editor');
 r.activate('hand');
 assert.equal(r.pointerDown(event),false);assert.equal(queued.length,0);
 r.activate('cursor');
 assert.equal(r.mode,'area');assert.equal(r.manualAreaDraft,area);
 assert.equal(r.pointerDown(event),true);assert.equal(r.mode,'');assert.equal(queued.length,1);
 assert.deepEqual(queued[0],{type:'areaCreate',payload:{manualArea:{effectId:'burning',radiusMeters:3,durationMs:-1,color:'#e2a36e',visible:false,tickAt:'turn_start',retainOnExit:true,sourceFields:{'source.damage':15},center:{x:12,y:34},floorId:'f'}}});
 assert.equal(r.pointerDown(event),false);assert.equal(queued.length,1);
});

test('manual aura needs a selected character and queues its identity without a map click',()=>{
 const {r,queued}=wizardRuntime();
 r.getState().mapTools={...settingsOf(null),calibration:{metersPerUnit:.1,cellSize:10,origin:{x:0,y:0}}};
 Object.assign(r,{areaPanel:{hidden:false},manualAreaSelect:{value:'burning'},manualOptions:[{id:'burning',periodic:true}],
  manualAreaRadius:{value:'2'},manualAreaDuration:{value:'-1'},manualAreaColor:{value:'#e2a36e'},manualAreaVisible:{checked:true},
  manualAreaPhase:{value:'turn_start'},manualAreaRetain:{checked:true},auraTrigger:{value:'enter'},auraTargets:{value:'players'},
  auraIncludeSelf:{checked:false},auraRepeat:{value:'interval'},auraInterval:{value:'1.25'},getSelected:()=>null});
 r.startManualArea();assert.equal(queued.length,0);
 r.getSelected=()=>({id:'ghost',floorId:'f',characterInstanceId:'npc',x:10,y:15});
 r.startManualArea();assert.equal(queued.length,1);assert.equal(r.mode,'');
 const a=queued[0].payload.manualArea;
 assert.equal(a.anchorTokenId,'ghost');assert.equal(a.tickAt,'');assert.equal(a.retainOnExit,false);
 assert.deepEqual(a.aura,{trigger:'enter',targets:'players',includeSelf:false,repeat:'interval',intervalMs:1250,disabled:false});
});

test('inside aura supports a per-recipient interval only for periodic effects',()=>{
 const {r}=wizardRuntime();
 Object.assign(r,{manualAreaSelect:{value:'burning'},manualOptions:[{id:'burning',periodic:true}],
 manualAreaRadius:{value:'2'},manualAreaDuration:{value:'-1'},manualAreaColor:{value:'#e2a36e'},manualAreaVisible:{checked:true},manualAreaPhase:{value:'turn_start'},manualAreaRetain:{checked:true},auraTrigger:{value:'inside'},auraTargets:{value:'all'},auraIncludeSelf:{checked:false},auraRepeat:{value:'interval'},auraInterval:{value:'2'}});
 const a=r.manualAreaSettings();assert.equal(a.aura.intervalMs,2000);assert.equal(a.aura.repeat,'interval');assert.equal(a.tickAt,'');assert.equal(a.retainOnExit,false);
 r.manualOptions[0].periodic=false;const m=r.manualAreaSettings();assert.equal(m.aura.repeat,'each');assert.equal(m.aura.intervalMs,undefined);
});

// Exercise the actual canvas routing and shared token-drag setup without a browser.
test('cursor drags allowed tokens, hand and temporary pan take priority over tokens and aiming',async()=>{
 const {readFileSync}=await import('node:fs');
 const {runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const start=source.indexOf('function beginTokenDrag('),end=source.indexOf('function discardMovement(',start);
 assert.ok(start>=0&&end>start);
 const token={id:'a',characterInstanceId:'hero',floorId:'f',x:10,y:15},calls=[];
 const context={performance:{now:()=>100},canvas:{},state:{scene:{id:'s'},initiative:{inCombat:false}},previewSwitchPending:false,transitionFollow:null,drag:null,mapTools:{mode:'',combatTracker:{picking:false},gesture:null,pointerDown:()=>false},spacePressed:false,actionTargetPicker:{request:null},camera:{x:0,y:0,scale:1},currentFloorID:'f',selected:null,dirty:false,
  socket:{readyState:1},WebSocket:{OPEN:1},pendingActiveSwitch:null,confirmedCombatMoves:new Set(),outbox:null,positionOutbox:null,
  sceneTree:{closeFloorVisibility(){}},npcManager:{mode:''},npcPlayback:{plans:new Map()},
  setControlCursor(){},flushIdleAim(){},controlledToken:()=>null,lookTokenPose:t=>t,queuedPose:()=>null,
  pendingLookAngle:()=>0,probeLookAngle(){},steeringState:()=>({}),rpgContext:'',
  hideAreaInspection(){},point:e=>({x:e.x,y:e.y}),targetedTokenAt:()=>token,canMove:()=>true,isEditorView:()=>false,
  captureMapPointer(){},objectPresentation:{hideHover(){}},obstacleEditor:{pointerDown:()=>false},startMapPan(){calls.push('pan');},
  bestiary:{},pendingGeometry:null,selectedElement:null,selectElement(){},selectedTransition:'',fillTransitionProperties(){},
  previewElement:()=>null,elementPreviewTransforms(){},
  activatePlayerToken(t){context.selected=t.id;calls.push('select');},select(id){context.selected=id;calls.push('select');},tokenMovementError,showMovementNotice:(_,msg)=>calls.push(msg)};
 runInNewContext(source.slice(start,end),context);
 const down=(button=0,ctrlKey=false)=>context.canvas.onpointerdown({button,x:12,y:18,pointerId:1,ctrlKey,preventDefault(){}});
 context.mapTools.hand=true;context.actionTargetPicker.request={preparation:true};
 down();assert.deepEqual(calls.splice(0),['pan']);
 context.npcMapPoint=()=>({x:12,y:18});
 down(0,true);
 assert.equal(runInNewContext('mapFrame.id',context),1);
 runInNewContext('mapFrame=null',context);
 context.mapTools.hand=false;context.actionTargetPicker.request=null;
 context.pauseRpgCamera=()=>{};context.scheduleViewportSave=()=>{};
 runInNewContext('toolPointer={id:1,x:12,y:18}',context);
 context.camera.scale=2;
 const move=(x,y,buttons)=>context.panDuringToolDrag({pointerId:1,clientX:x,clientY:y,buttons});
 assert.equal(move(16,22,5),true);
 assert.deepEqual(context.camera,{x:-2,y:-2,scale:2});
 assert.equal(move(18,26,1),false);
 context.spacePressed=true;assert.equal(move(14,22,1),true);
 context.spacePressed=false;context.camera.scale=1;
 assert.deepEqual(context.camera,{x:0,y:0,scale:1});
 down();assert.equal(context.selected,'a');assert.equal(context.drag.type,'token');assert.equal(context.drag.dx,2);assert.equal(context.drag.dy,3);assert.deepEqual(calls,['select']);
 context.drag=null;context.canMove=()=>false;down();assert.equal(calls.at(-1),'pan');
 context.canMove=()=>true;context.spacePressed=true;down();assert.equal(calls.at(-1),'pan');
 context.spacePressed=false;down(1);assert.equal(calls.at(-1),'pan');
 context.targetedTokenAt=()=>null;down();assert.equal(calls.at(-1),'pan');
 context.targetedTokenAt=()=>token;context.state.initiative={inCombat:true,entries:[]};down();assert.equal(context.drag,null);assert.equal(calls.at(-1),'Персонаж не участвует в бою');
 context.state.initiative.inCombat=false;context.state.characterDisplays={hero:{combatStatus:{block:true,label:'Нельзя перемещаться'}}};down();assert.equal(context.drag,null);assert.equal(calls.at(-1),'Нельзя перемещаться');
});

async function editorMapFixture(){
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const floors={},layers={},elements={},calls=[];
 for(const [order,id] of ['lower','upper'].entries()){
  floors[id]={id,order,opacity:1,opacityWhenViewedFromBelow:.6};
  layers[id]={id,floorId:id,kind:'visual',visible:true,opacity:1,order:0};
  layers[id+'-people']={id:id+'-people',floorId:id,kind:'tokens',order:1};
  elements[id]={id,floorId:id,layerId:id,visible:true,opacity:1,zOrder:1,transform:{x:0,y:0,width:20,height:20,rotation:0}};
 }
 const token={id:'cat',characterInstanceId:'character',floorId:'upper',x:50,y:50,size:10};
 const endpoint=x=>({floorId:'lower',position:{x,y:x},radius:12});
 const transitions={stairs:{id:'stairs',endpointA:endpoint(90),endpointB:endpoint(130)}};
 const geometry={nodes:{a:{x:140,y:170},b:{x:200,y:170}},segments:{wall:{a:'a',b:'b'}}};
 const canvas={focus(){},hasPointerCapture:()=>false,classList:{add(){},remove(){}}};
 const c={canvas,state:{scene:{id:'scene'},floors,layers,elements,transitions},currentFloorID:'lower',camera:{scale:1,x:0,y:0},
  previewSwitchPending:false,transitionFollow:null,transitionDraft:null,drag:null,spacePressed:false,dirty:false,
  sceneUI:{role:'build',current:'media',show:panel},sceneTree:{closeFloorVisibility(){}},sceneRenderIndex:null,
  objectPresentation:{hideHover(){},pointer(){}},npcManager:{up:()=>false},areaEditor:{down:()=>false,move:()=>false,up:()=>false},
  obstacleEditor:Object.assign(Object.create(ObstacleEditor.prototype),{mode:{value:'select'},multi:new Set(),allowed:()=>true,
   geometry:()=>geometry,getCamera:()=>c.camera,context:()=>({}),renderSelection(){},changed(){},chooseTool(key){this.mode.value=key;}}),
  mapTools:{combatTracker:{},pointerDown:()=>false,pointerMove:()=>false,pointerUp:()=>false,restorePointer(){}},actionTargetPicker:{},pendingGeometry:null,assetAreaTool:false,
  positionOutbox:null,selectedElement:null,selectedTransition:'',selectedTransitionKey:'',selectedAssets:new Set(),selectedAssetElements:()=>[],
  elementPreviewTransforms:()=>null,previewElement:()=>null,elementAlphaAt:()=>255,transitionHit,transformTransitionEndpoint,
  assetLocked,compositeFloors,elementsAtPoint,orderedLayers,visuals:new Map(),visualCandidates:()=>[token],hiddenByVision:()=>false,
  socket:{readyState:1},WebSocket:{OPEN:1},isEditorView:()=>true,canMove:()=>false,confirmLeaveEdit:()=>true,
  point:e=>({x:e.clientX,y:e.clientY}),setControlCursor(){},flushIdleAim(){},hideAreaInspection(){},hoveredObject:null,
  planPan:null,objectPointer:null,targetHover:null,pauseRpgCamera(){},scheduleViewportSave(){},renderDiagnostics:{count(){}},
  journal:{enabled:()=>false},fillElementProperties(){},fillTransitionProperties(){},
  selectElement(id){c.selectedElement=id;if(id){panel('media');calls.push(['image',id]);}},
  selectTransition(id,key){c.selectedTransition=id;c.selectedTransitionKey=key;calls.push(['transition',id,key]);},
  updateTransition(id,patch){calls.push(['update',id,patch]);},setTransitionsOpen(){panel('transitions');},
  sidebarSections:{},geometryMode:'movement',activateGeometry(mode){assert.equal(mode,'walls');assert.equal(c.obstacleEditor.mode.value,'select');return true;},
  setFloor(id,keep){calls.push(['floor',id,keep]);},select(id,keep){c.selected=id;calls.push(['sheet',id,keep]);},
  bestiary:{explorer:{openTokens:(floor,id)=>calls.push(['people',floor,id]),selection:new Set()}},
  showBestiary(_,floor){panel('bestiary');c.setFloor(floor);}
 };
 function panel(name){c.sceneUI.current=name;c.bestiary.opened=name==='bestiary';c.obstacleEditor.active=name==='obstacles';}
 runInNewContext([
  block('function showSidebarSection(','for(const [name,section] of Object.entries(sidebarSections))'),
  block('function npcMapPoint(','function acceptNPCPlans('),block('function captureMapPointer(','function resetMapPan('),
  block('function cloneTransitionEndpoint(','function transitionPosition('),block('function visualHit(','function actionGuideSource('),
  block('function beginTokenDrag(','function discardMovement('),block('canvas.onpointermove=e=>','canvas.onpointerleave='),
  block('canvas.onpointerup=e=>','canvas.onauxclick=e=>')
 ].join('\n'),c);
 const fire=(type,x,y=x,options={})=>canvas['onpointer'+type]({button:0,buttons:1,pointerId:1,clientX:x,clientY:y,preventDefault(){},...options});
 const click=x=>{fire('down',x);fire('up',x);};
 const double=()=>canvas.ondblclick({preventDefault(){}});
 return {c,calls,floors,elements,token,fire,click,double,panel};
}

test('GM picks visible images and tokens across floors without dragging them before the floor changes',async()=>{
 const {c,calls,floors,elements,click,double,panel}=await editorMapFixture();
 click(10);
 assert.deepEqual(calls.splice(0),[['image','upper'],['floor','upper',true]]);assert.equal(c.drag,null);
 c.currentFloorID='upper';elements.upper.locked=true;
 click(10);assert.deepEqual(calls.splice(0),[['image','lower'],['floor','lower',true]]);
 elements.lower.locked=true;click(10);assert.deepEqual(calls,[]);
 c.currentFloorID='lower';elements.upper.locked=false;
 floors.upper.opacityWhenViewedFromBelow=0;click(10);assert.deepEqual(calls,[]);
 floors.upper.opacityWhenViewedFromBelow=.6;
 click(50);assert.deepEqual(calls,[]);click(50);double();
 assert.deepEqual(calls.splice(0),[['floor','upper',undefined],['people','upper','cat']]);
 click(50);assert.deepEqual(calls.splice(0),[['floor','upper',undefined],['people','upper','cat']]);
 click(10);assert.deepEqual(calls,[]);click(10);double();
 assert.deepEqual(calls.splice(0),[['image','upper'],['floor','upper',true]]);
 c.mapTools.hand=true;click(50);assert.deepEqual(calls,[]);click(50);double();
 assert.deepEqual(calls.splice(0),[['floor','upper',undefined],['people','upper','cat']]);
 panel('');c.mapTools.hand=false;c.sceneUI.role='game';
 click(50);assert.deepEqual(calls.splice(0),[['sheet','cat',false],['floor','upper',true]]);
 assert.equal(c.drag,null);
});

test('editor map switches panels only on a double click, with the cursor or the hand',async()=>{
 const {c,calls,click,double,panel}=await editorMapFixture();
 c.obstacleEditor.showWalls=true;
 for(const hand of [false,true]){
  c.mapTools.hand=hand;
  for(const from of ['media','bestiary','obstacles','transitions','presets','npc','sheet','']){
   for(const [to,x] of [['media',10],['bestiary',50],['transitions',90],['obstacles',170]]){
    if(from===to||from==='sheet'&&to==='bestiary')continue;
    panel(from);calls.length=0;
    click(x);assert.equal(c.sceneUI.current,from);assert.deepEqual(calls,[]);
    click(x);double();assert.equal(c.sceneUI.current,to,from+' → '+to);
    if(to==='transitions')assert.deepEqual(calls,[['transition','stairs','endpointA']]);
    if(to==='obstacles')assert.deepEqual([...c.obstacleEditor.multi],['wall']);
    assert.equal(c.drag,null);
   }
  }
 }
});

test('editor map pans over foreign assets, ignores mismatched clicks and keeps wall tools local',async()=>{
 const {c,calls,fire,click,double,panel}=await editorMapFixture();
 c.currentFloorID='upper';c.selectedElement='upper';
 for(const from of ['transitions','presets','npc','obstacles','bestiary']){
  panel(from);click(10);
  fire('down',10);assert.equal(c.drag.type,'pan');
  fire('move',17);fire('up',17);double();
  assert.equal(c.sceneUI.current,from);assert.equal(c.camera.x,-7);assert.deepEqual(calls,[]);
  c.camera.x=c.camera.y=0;
 }
 c.currentFloorID='lower';panel('npc');
 click(90);click(130);double();assert.deepEqual(calls,[]);
 click(10);fire('down',10);fire('cancel',10);double();assert.deepEqual(calls,[]);
 panel('obstacles');click(170);click(170);double();
 assert.deepEqual([...c.obstacleEditor.multi],['wall']);assert.equal(c.sceneUI.current,'obstacles');
 c.obstacleEditor.mode.value='chain';c.mapTools.hand=true;
 click(50);click(50);double();assert.deepEqual(calls,[]);assert.equal(c.sceneUI.current,'obstacles');
 c.mapTools.hand=false;c.obstacleEditor.mode.value='rectangle';
 click(10);click(10);double();assert.deepEqual(calls,[]);
 assert.equal(c.obstacleEditor.mode.value,'rectangle');assert.equal(c.sceneUI.current,'obstacles');
 panel('media');c.obstacleEditor.showWalls=true;click(170);click(170);double();
 assert.equal(c.sceneUI.current,'obstacles');assert.equal(c.obstacleEditor.mode.value,'select');
 panel('media');c.currentFloorID='upper';
 fire('down',10);assert.equal(c.drag.type,'element');fire('up',10);
});

test('an installed transition moves on the first press, including the other endpoint and a token overlap',async()=>{
 const {c,calls,fire,click,panel,token}=await editorMapFixture();
 panel('transitions');token.x=token.y=90;
 fire('down',94,90);assert.equal(c.drag.type,'transitionTransform');assert.equal(c.drag.key,'endpointA');
 fire('move',100,95);assert.equal(c.drag.preview.position.x,96);
 fire('up',104,97);
 assert.deepEqual(calls[0],['transition','stairs','endpointA']);
 const {position}=calls[1][2].endpointA;assert.deepEqual([position.x,position.y],[100,97]);
 calls.length=0;
 fire('down',130);assert.equal(c.drag.key,'endpointB');fire('up',142,135);
 assert.equal(calls[1][2].endpointB.position.x,142);
 calls.length=0;click(90);
 assert.deepEqual(calls,[['transition','stairs','endpointA']]);
 fire('down',102,90);assert.equal(c.drag.part,'radius');fire('up',108,90);
 assert.equal(calls[1][2].endpointA.radius,18);
});

test('bestiary hand pans the background, picks a token, frames and drags the group on one floor',async()=>{
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const token=(id,x,floorId='f')=>({id,x,y:10,characterInstanceId:'char'+id,floorId});
 const tokens={a:token('a',10),b:token('b',30),c:token('c',10,'other'),d:token('d',80)};
 const calls=[],batches=[],canvas={focus(){},hasPointerCapture:()=>false,classList:{add(){},remove(){}}};
 const selection=new Set(),bestiary={opened:true,loaded:true,tab:'collection',explorer:{selection,clearSelection(){selection.clear();}},syncSelection(){},
  showKeys(tab,folder,keys,mode='replace'){
   this.tab=tab;if(mode==='replace')selection.clear();
   for(const k of keys)if(mode==='toggle'&&selection.has(k))selection.delete(k);else selection.add(k);
  },
  selected:()=>Array.from(selection,key=>{const t=tokens[key.slice(2)];return {tokenId:t.id,id:t.characterInstanceId,floorId:t.floorId};})};
 const c={canvas,bestiary,state:{scene:{id:'s'},tokens,tokenCatalog:tokens,initiative:{realtimeMoveEpoch:4}},
  camera:{scale:2,x:0,y:0},currentFloorID:'f',visuals:new Map(),sceneUI:{role:'build',current:'bestiary'},
  mapTools:{hand:true,mode:'',combatTracker:{},administrativeMovement:()=>true,pointerMove:()=>false},
  obstacleEditor:{editing:()=>false,pointerMove:()=>false},areaEditor:{move:()=>false},npcManager:{up:()=>false},
  positionOutbox:{data:{queue:[]},enqueueMany:commands=>batches.push(commands)},outbox:null,stopped:false,
  socket:{readyState:1},WebSocket:{OPEN:1},pendingActiveSwitch:null,confirmedCombatMoves:new Set(),npcPlayback:{plans:new Map()},
  transitionFollow:null,transitionDraft:null,actionTargetPicker:{request:null},assetAreaTool:false,previewSwitchPending:null,drag:null,
  planPan:null,spacePressed:false,dirty:false,objectPointer:null,targetHover:null,sceneTree:{closeFloorVisibility(){}},
  hideAreaInspection(){},setControlCursor(){},flushIdleAim(){},objectPresentation:{pointer(){},hideHover(){}},
  pauseRpgCamera(){},scheduleViewportSave(){},renderDiagnostics:{count(){}},isEditorView:()=>true,canMove:()=>true,navigationToken:id=>tokens[id],
  point:e=>({x:e.clientX,y:e.clientY}),targetedTokenAt:(x,y)=>Object.values(tokens).find(t=>t.x===x&&t.y===y),
  compositeFloors,elementPreviewTransforms:()=>null,transitionHit,selectedTransition:'',selectedTransitionKey:'',
  performance:{now:()=>1},queuedPose:()=>null,lookTokenPose:t=>t,steeringState:()=>({}),pendingLookAngle:()=>0,probeLookAngle(){},
  toast:m=>calls.push(m),select(id,keep){assert.equal(keep,true);c.selected=id;},selected:null,rpgContext:''};
 runInNewContext([
  block('function npcMapPoint(','function acceptNPCPlans('),
  block('function captureMapPointer(','function resetMapPan('),
  block('function beginTokenDrag(','function discardMovement('),
  block('canvas.onpointermove=e=>','function endDrag('),
  block('canvas.onpointerup=e=>','canvas.onauxclick=e=>')
 ].join('\n'),c);
 const fire=(type,x,y,options={})=>canvas['onpointer'+type]({pointerId:1,button:0,buttons:1,clientX:x*2,clientY:y*2,preventDefault(){},...options});
 fire('down',0,0);assert.equal(c.drag.type,'pan');fire('up',0,0);
 fire('down',10,10,{shiftKey:true});assert.equal(c.drag.type,'pan');fire('up',10,10);
 fire('down',10,10);fire('up',10,10);
 assert.equal(bestiary.tab,'scene');assert.deepEqual([...selection],['t:a']);assert.equal(c.selected,null);
 fire('down',0,0);fire('move',12,4);fire('up',12,4);
 assert.deepEqual([...selection],['t:a']);assert.equal(c.camera.x,-12);
 c.camera.x=c.camera.y=0;
 fire('down',0,0);fire('up',0,0);assert.equal(selection.size,0);
 fire('down',40,20,{ctrlKey:true});fire('move',0,0);fire('up',0,0);
 assert.deepEqual([...selection],['t:a','t:b']);
 fire('down',30,10);fire('move',42,17);
 assert.equal(c.drag.type,'tokenGroup');assert.equal(c.drag.dx,12);assert.equal(c.drag.dy,7);
 assert.equal(c.camera.x,0);assert.equal(batches.length,0);
 fire('up',45,20);
 assert.deepEqual(batches.flat().map(cmd=>[cmd.type,cmd.token.id,cmd.token.x,cmd.token.y,cmd.realtimeMoveEpoch]),[
  ['final','a',25,20,4],['final','b',45,20,4]]);
 fire('down',10,10);fire('move',50,50);fire('cancel',50,50);
 assert.equal(c.drag,null);assert.equal(batches.length,1);
 fire('down',10,10);fire('move',50,50);tokens.b.transitionRevision=1;fire('up',60,50);
 assert.equal(batches.length,1);assert.match(calls.pop(),/Состав группы/);
 c.mapTools.administrativeMovement=()=>false;
 c.tokenMovementError=tokenMovementError;c.canMoveTokenSegment=(_state,_floor,from)=>from.x<20;
 fire('down',10,10);fire('move',18,12);fire('up',18,12);
 assert.equal(batches.length,1);assert.match(calls.pop(),/не может пройти/);
 c.mapTools.administrativeMovement=()=>true;
 fire('down',10,10);fire('up',10,10);
 assert.deepEqual([...selection],['t:a']);
 fire('down',10,10);fire('move',17,12);
 assert.equal(c.drag.type,'token');assert.equal(c.drag.pointerX,17);assert.equal(c.drag.pointerY,12);
 assert.equal(c.selected,'a');assert.ok(bestiary.opened);
});
