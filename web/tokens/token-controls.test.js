import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {drawTokens} from './token-renderer.js';
import {headingDistance} from '../vision/vision-prediction.js';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {currentTokenPosition,transitionView,normalizeHeading,headingStep,cursorHeading,steeringState,movementHeading,smoothHeading,confirmedLookHeading,commitAimHeading,keyboardDirection,combatWheelHeading,controlHints} from './token-controls.js';
test('small cursor and movement noise do not change heading; shift locks and reanchors',()=>{
 const s=steeringState({x:0,y:0},350);movementHeading(s,{x:2,y:1},1,true);assert.equal(s.target,350);
 movementHeading(s,{x:10,y:0},1,true);assert.equal(s.target,0);assert.equal(headingStep(350,0),10);
 smoothHeading(s,.016);assert.ok(s.angle>350&&s.angle<360);
 movementHeading(s,{x:100,y:100},1,false);assert.equal(s.target,s.angle);
 movementHeading(s,{x:102,y:100},1,true);assert.equal(s.target,s.angle);
 assert.equal(cursorHeading({x:0,y:0},{x:1,y:1},1,350),350);assert.equal(normalizeHeading(-90),270);
});
test('diagonal keys preserve speed; opposite keys stop',()=>{
 const d=keyboardDirection(new Set(['KeyW','KeyD']));assert.ok(Math.abs(Math.hypot(d.x,d.y)-1)<1e-10);assert.equal(keyboardDirection(new Set(['KeyW','KeyS'])),null);
});
test('camera toggle appears only in RPG and paid standing turn needs explicit gesture',()=>{
 const state={combat:false,paid:false,cone:true,rpg:true,following:false,camera:true};
 assert.deepEqual(controlHints(state).keys,[['Shift','Взгляд выкл.',false],['C','Камера вкл.',true],['Esc','выход']]);
 const paid={...state,combat:true,paid:true,rpg:false};assert.ok(controlHints(paid).keys.some(([k])=>k==='Shift + ЛКМ'));assert.ok(!controlHints(paid).keys.some(([k])=>k==='C'));
 assert.ok(controlHints({...paid,gesture:'keys'}).keys.some(([k])=>k==='Enter / ЛКМ'));
});

test('Shift toggles look with sidebar focus without taking text input or handling map keys twice',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const canvas={},sidebarButton={},token={id:'a'};
 let shortcut,toggles=0,available=true,paid=false;
 const context={canvas,transitionFollow:null,document:{addEventListener(type,fn){assert.equal(type,'keydown');shortcut=fn;}},
  controlledToken:()=>token,tokenInputAvailable:()=>available,probeLookAngle(){},canTurnLook:()=>true,
  state:{},drag:null,paidTurn:()=>paid,toggleFollowLook:()=>{toggles++;}};
 runInNewContext(source.slice(source.indexOf('function handleTokenControlKey('),source.indexOf('function tickTokenControls(')),context);
 const event=(target,fields)=>({key:'Shift',code:'ShiftLeft',target,preventDefault(){this.defaultPrevented=true;},...fields});
 const map=event(canvas);
 assert.equal(context.handleTokenControlKey(map),true);
 shortcut(map);
 assert.equal(toggles,1);
 const sidebar=event(sidebarButton);
 shortcut(sidebar);
 assert.equal(sidebar.defaultPrevented,true);
 assert.equal(toggles,2);
 shortcut(event(sidebarButton,{repeat:true}));
 shortcut(event({closest:()=>true}));
 shortcut(event({isContentEditable:true}));
 shortcut(event(sidebarButton,{altKey:true}));
 available=false;shortcut(event(sidebarButton));
 available=true;paid=true;shortcut(event(sidebarButton));
 assert.equal(toggles,2);
 context.drag={type:'token',input:'keys',combat:{}};
 shortcut(event(sidebarButton));
 assert.equal(toggles,3);
});

test('confirmed cone heading is taken from its observer metadata, preserving legitimate zero',()=>{
 const token={id:'a',lookAngle:0};
 assert.equal(confirmedLookHeading(token,{id:'a',heading:270}),270);
 assert.equal(confirmedLookHeading({id:'a',lookAngle:270},{id:'a',heading:0}),0);
 assert.equal(confirmedLookHeading(token,{id:'b',heading:180}),0);
 assert.equal(confirmedLookHeading({id:'a',lookAngle:120},null),120);
 assert.equal(confirmedLookHeading(null,null),0);
});
test('settled cursor keeps its local heading across delayed final acknowledgement and stale zero-angle echoes',()=>{
 // Execute the actual small application control block without a DOM/socket.
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const token={id:'a',floorId:'f',x:0,y:0,lookAngle:0},commands=[],previews=[],queue=[];
 const context={state:{scene:{id:'s'},vision:{floorId:'f',predictionEyes:[{id:'a',heading:0}]},tokens:{a:token}},
  aimSession:null,controlCursor:{x:0,y:-100},camera:{x:0,y:0,scale:1},drag:null,dirty:false,
  positionOutbox:{data:{queue},hasQueuedBehindInflight:()=>false},outbox:{data:{queue:[]}},socket:{bufferedAmount:0},followLook:true,confirmedCombatMoves:new Map(),
  actorCommandPending:()=>false,controlledToken:()=>token,controlContext:()=> 's/f/a',canTurnLook:()=>true,paidTurn:()=>false,combatOwnTurn:()=>true,lookToolAvailable:()=>true,queuedPose:()=>null,lookTokenPose:()=>token,
  normalizeHeading,headingDistance,cursorHeading,steeringState,smoothHeading,confirmedLookHeading,commitAimHeading,
  send:msg=>{previews.push(msg);return true;},queueTransform:(type,payload)=>{commands.push({type,...payload});queue.push({type,...payload,sceneId:'s'});return true;}};
 runInNewContext(source.slice(source.indexOf('function pendingLookAngle('),source.indexOf('function updateVisionHover(')),context);
 for(let t=0;t<4000;t+=16.67){
  if(t>1200)queue.length=0; // delayed ack; leave old server angle at 0 to model the problematic echo
  context.processIdleLook(t,.01667);
  if(t>700)assert.ok(headingDistance(context.pendingLookAngle(token),270)<.01,`jump at ${t}`);
 }
 assert.equal(commands.length,1);assert.equal(commands[0].lookAngle,270);assert.ok(previews.length<12);assert.ok(context.aimSession);
 context.controlCursor=null;context.flushIdleAim();assert.equal(context.aimSession,null);assert.equal(commands.length,1);
});


test('wheel rotates a locked WASD draft, while cursor-follow and ordinary zoom stay available',()=>{
 assert.equal(combatWheelHeading('keys',false,355,1),0);
 assert.equal(combatWheelHeading('keys',false,0,-1),355);
 assert.equal(combatWheelHeading('keys',true,90,1),null);
 assert.equal(combatWheelHeading('move',true,90,1),95);
 assert.equal(combatWheelHeading('look',false,90,1),null);
 const hints={combat:true,paid:true,cone:true,gesture:'keys',following:false};
 assert.ok(controlHints(hints).keys.some(([k])=>k==='Колесо'));
 assert.ok(!controlHints({...hints,following:true}).keys.some(([k])=>k==='Колесо'));
 assert.ok(!controlHints({...hints,cone:false}).keys.some(([k])=>k==='Колесо'));
});

test('actual wheel handler and WASD draft retain manual heading while moving and on key release',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const token={id:'a',floorId:'f',x:0,y:0,lookAngle:355};
 const draft={id:'a',type:'token',input:'keys',combat:{from:{x:0,y:0},fromAngle:355},sceneId:'s',floorId:'f',previewRevision:0,x:0,y:0,pointerX:5,pointerY:0,angle:355,pointerDirty:false};
 let zooms=0;
 const c={canvas:{},state:{scene:{id:'s'},tokens:{a:token}},drag:draft,followLook:false,planPan:null,dirty:false,currentFloorID:'f',
  combatWheelHeading,canTurnLook:()=>true,canMove:()=>true,isEditorView:()=>true,movementContextValid:()=>true,constrainTokenMovement:(_s,_f,_from,to)=>to,
  movementStatus:(_s,g)=>({allowed:true,cost:g.angle}),characterWatch:{snapshot:null},headingDistance,cursorHeading,camera:{scale:1},controlCursor:{x:50,y:0},cursorWorld:()=>({x:50,y:0}),
  performance:{now:()=>0},point:()=>({x:0,y:0}),zoom:()=>{zooms++;}};
 runInNewContext(source.slice(source.indexOf('canvas.onwheel=e=>'),source.indexOf('function lookTokenPose(')),c);
 runInNewContext(source.slice(source.indexOf('function processTokenDrag('),source.indexOf('function handleTokenControlKey(')),c);
 const wheel=deltaY=>c.canvas.onwheel({deltaY,preventDefault(){}});
 wheel(1);c.processTokenDrag(0);assert.equal(draft.angle,0);assert.equal(draft.x,5);assert.equal(zooms,0);
 draft.pointerX=10;draft.pointerDirty=true;c.processTokenDrag(16);assert.equal(draft.angle,0);assert.equal(draft.x,10);
 wheel(-1);c.processTokenDrag(32);assert.equal(draft.angle,355);assert.equal(draft.x,10);assert.equal(zooms,0);
 c.followLook=true;wheel(1);assert.equal(zooms,1);draft.pointerDirty=true;c.processTokenDrag(48);assert.equal(draft.angle,0);
});

test('WASD moves a selected token with focus on a sidebar button, including a Cyrillic layout',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const canvas={},token={id:'a',x:10,y:15},sidebar={};
 let shortcut;
 const context={canvas,transitionFollow:null,document:{addEventListener(_,fn){shortcut=fn;}},movementKeys:new Set(['KeyW','KeyA','KeyS','KeyD']),moveKeys:new Set(),
  state:{},drag:null,planPan:null,keyboardDirection,performance:{now:()=>10},controlFrame:0,dirty:false,
  isEditorView:()=>false,controlledToken:()=>token,tokenInputAvailable:()=>true,probeLookAngle(){},
  beginTokenDrag(t,x,y,gm,input){context.drag={type:'token',input,id:t.id};return true;}};
 runInNewContext(source.slice(source.indexOf('function handleTokenControlKey('),source.indexOf('function tickTokenControls(')),context);
 const press=(target,fields={})=>shortcut({code:'KeyW',key:'ц',target,preventDefault(){this.defaultPrevented=true;},...fields});
 press(canvas);press({closest:()=>true});press({isContentEditable:true});press(sidebar,{ctrlKey:true});press(sidebar,{isComposing:true});
 assert.equal(context.drag,null);
 press(sidebar);
 assert.equal(context.drag.input,'keys');
 assert.equal(context.drag.id,token.id);
 assert.equal(keyboardDirection(context.moveKeys).y,-1);
 context.tokenInputAvailable=()=>false;
 press(sidebar,{code:'KeyD'});
 assert.equal(context.moveKeys.size,1);
});

test('a short physical key tap produces a final position even between two rendered frames',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const token={id:'a',floorId:'f',x:10,y:15,size:40};
 const buttons={},handlers={},positions=[];
 let now=100;
 const ctx={canvas:{},state:{scene:{id:'s'},tokens:{a:token}},drag:null,transitionFollow:null,selected:'a',currentFloorID:'f',pendingActiveSwitch:null,
  document:{addEventListener(key,fn){handlers[key]=fn;}},window:{addEventListener(key,fn){handlers[key]=fn;}},
  controlFrame:0,dirty:false,movementKeys:new Set(['KeyW','KeyA','KeyS','KeyD']),moveKeys:new Set(),keyboardDirection,planPan:null,rpgContext:'',
  performance:{now:()=>now},socket:{readyState:1},WebSocket:{OPEN:1},workspaceActive:()=>true,tokenInputAvailable:()=>true,
  isEditorView:()=>true,canMove:()=>true,canTurnLook:()=>false,followCamera:false,followLook:false,lastMove:100,
  mapTools:{},obstacleEditor:{ignoreMovement:()=>false},objectPresentation:{hideHover(){}},positionOutbox:null,outbox:null,
  pendingLookAngle:()=>0,probeLookAngle(){},flushIdleAim(){},combatTokenError:()=>'',queuedPose:()=>null,lookTokenPose:t=>t,steeringState,
  queuePosition:p=>positions.push(p)};
 runInNewContext([
  block('function controlContext(', 'function tokenInputAvailable('),
  block('function beginTokenDrag(', 'canvas.onpointerdown=e=>'),
  block('function processTokenDrag(', 'canvas.onpointermove=e=>'),
  block('function endDrag(commit=', 'canvas.onpointerleave='),
  block("window.addEventListener('keyup',e=>{", "window.addEventListener('keyup',e=>{if(e.code==='Space')")
 ].join('\n'),ctx);
 handlers.keydown({key:'в',code:'KeyD',target:buttons,preventDefault(){}});
 now+=20;
 handlers.keyup({code:'KeyD'});
 assert.equal(positions.length,1);
 assert.equal(positions[0].expectedTransitionRevision,0);
 assert.equal(positions[0].token.x,12);
 assert.equal(positions[0].token.y,15);
 assert.equal(ctx.drag,null);
});

function transitionClient(editor=false){
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const token={id:'a',floorId:'first',x:120,y:220,size:40,name:'A',ownerIds:['me']};
 const c={selected:'a',followCamera:true,transitionFollow:null,previewSwitchPending:null,pendingActiveSwitch:null,
  state:{scene:{id:'s'},activeTokenId:'a',tokens:{a:token},ownedTokens:{a:token},tokenCatalog:{a:token},floors:{first:{},second:{}},region:{left:0,top:0,right:800,bottom:600}},
  camera:{x:100,y:200,scale:2},viewport:{w:800,h:600},currentFloorID:'first',isEditorView:()=>editor,canMove:()=>true,
  drag:{id:'a',type:'token',input:'keys',x:178,y:236},moveKeys:new Set(['KeyW']),planPan:null,aimSession:null,dirty:false,
  regionInFlight:false,regionZoomScale:2,regionLastZoomAt:-Infinity,regionShrinkAt:Infinity,performance:{now:()=>1},
  visuals:new Map([['a',{x:155,y:220}]]),confirmedCombatMoves:new Map(),movingTokens:new Set(),visionFollow:null,visionPredictor:{clear(){}},visionMask:{polish:{invalidate(){}}},
  transitionView,currentTokenPosition,steeringState,controlFrame:0,controlCursor:null,resetMapPan(){},positionOutbox:{data:{queue:[]}},saves:0,scheduleViewportSave(){c.saves++;},
  views:[],send(message){c.views.push(message);return true;},hybridPlayerVision:()=>false,boundedRegion:v=>v,
  areaEditor:{floorChanged(){}},obstacleEditor:{},objectPointer:null,hideAreaInspection(){},objectPresentation:{pointer(){}},
  renderTokenList(){},fillProperties(){},refreshVisionControls(){},updateTokenRow(){},$:()=>({})};
 runInNewContext([
  block('function regionContains(', 'function hybridPlayerVision('),block('function regionTooLarge(', 'function pruneAssetMetadata('),
  block('function navigationToken(', 'function actorCommandPending('),block('function setFloor(', 'function focusElement('),
  block('function controlContext(', 'function tokenInputAvailable('),block('function queuedPose(', 'function pendingLookAngle('),
  block('function canFollowTransition(', 'function toggleFollowCamera('),
  block('function draw(now){','tokenEffectBadges.length=0;')+'throw Error("drew the wrong floor");}',
  'function receive(msg){'+block("if(msg.type==='tokenCatalogUpsert'", "if(msg.type==='snapshot'){")+'}'
 ].join('\n'),c);
 c.rpgContext=c.controlContext(token);
 c.locate=next=>c.receive({type:editor?'tokenCatalogUpsert':'tokenLocatorUpsert',sceneId:'s',id:next.id,locator:next,revision:next.transitionRevision});
 return c;
}

test('camera follows a floor transition once, preserving the local WASD anchor and zoom across a delayed region',()=>{
 const c=transitionClient(),exit={...c.state.tokens.a,floorId:'second',x:90000,y:-50000,transitionRevision:21};
 c.locate(exit);
 assert.equal(c.drag,null);assert.equal(c.moveKeys.size,1);
 c.applyTransitionFollow();c.ensureSceneRegion(c.currentViewRegion());
 assert.equal(c.views.length,0); // Player floor comes from the server.
 c.currentFloorID='second';c.state.tokens={};c.rpgContext='';
 c.applyTransitionFollow();c.draw(1);c.draw(2);
 assert.equal(c.views.length,1);assert.equal(c.views[0].viewFloorId,'second');
 assert.equal(c.views[0].region.left,exit.x-78);assert.equal(c.views[0].region.top,exit.y-36);
 assert.equal(c.camera.x,100);assert.equal(c.saves,0);
 c.state.tokens.a=exit;c.regionInFlight=false;c.state.region=c.views[0].region;c.applyTransitionFollow();
 assert.equal(c.camera.scale,2);assert.equal((exit.x-c.camera.x)*2,156);assert.equal((exit.y-c.camera.y)*2,72);
 assert.equal(c.rpgContext,c.controlContext(exit));assert.equal(c.saves,1);
 assert.equal(c.drag.floorId,exit.floorId);assert.equal(c.drag.expectedTransitionRevision,21);assert.equal(c.drag.x,exit.x);assert.equal(c.drag.networkY,exit.y);assert.equal(c.moveKeys.has('KeyW'),true);
 c.camera.x+=50;c.locate(exit);c.locate({...exit,x:exit.x+1});
 assert.equal(c.transitionFollow,null);assert.equal(c.camera.x,exit.x-28);
});

test('editor requests the destination floor with its region after the previous view completes',()=>{
 const c=transitionClient(true),exit={...c.state.tokens.a,floorId:'second',x:5000,y:5400,transitionRevision:12};
 c.regionInFlight=true;c.locate(exit);c.applyTransitionFollow();assert.equal(c.views.length,0);
 c.regionInFlight=false;c.applyTransitionFollow();c.applyTransitionFollow();
 assert.equal(c.views.length,1);assert.equal(c.views[0].viewFloorId,'second');assert.equal(c.views[0].region.left,exit.x-78);
 c.currentFloorID='second';c.state.tokens.a=exit;c.applyTransitionFollow();
 assert.equal(c.camera.x,exit.x-78);assert.equal(c.camera.y,exit.y-36);
});

test('a same-floor portal discards the old final and interpolation but keeps the position seen at release',()=>{
 const c=transitionClient(true),before=c.state.tokens.a,exit={...before,x:451,y:456,transitionRevision:77};
 c.drag=null;
 const cmd={type:'final',sceneId:'s',expectedTransitionRevision:0,token:{...before,x:175,y:250}};
 c.positionOutbox.data.queue.push(cmd);
 c.acceptTokenTransition(before,exit);c.state.tokens.a=exit;c.applyTransitionFollow();
 assert.equal(c.camera.x,376);assert.equal(c.camera.y,406);assert.equal(c.visuals.has('a'),false);
 const visuals=new Map();
 drawTokens({ctx:{save(){},restore(){},setTransform(){}},camera:{x:800,y:800,scale:1},viewport:c.viewport,dpr:1,
  tokens:c.state.tokens,index:{query:()=>[]},moving:new Set(['a']),visuals,queue:[cmd],delta:16,floorId:'first',artwork:{begin(){}}});
 assert.deepEqual(visuals.get('a'),{x:exit.x,y:exit.y});
 assert.equal(c.queuedPose(exit),null);assert.equal(currentTokenPosition({...cmd,expectedTransitionRevision:77},exit),true);
 assert.equal(currentTokenPosition({...cmd,token:{...before,floorId:'second'}},before),false);
});

test('follow does not react to ordinary positions, unrelated tokens, disabled follow or a new selection',()=>{
 const c=transitionClient(),entry=c.state.tokens.a,exit={...entry,x:9999,transitionRevision:5};
 c.acceptTokenTransition(entry,{...entry,x:9999});assert.equal(c.transitionFollow,null);assert.ok(c.drag);
 c.acceptTokenTransition({...entry,id:'b'},{...exit,id:'b'});assert.equal(c.transitionFollow,null);assert.ok(c.drag);
 c.drag=null;c.moveKeys.clear();c.followCamera=false;c.acceptTokenTransition(entry,exit);assert.equal(c.transitionFollow,null);assert.equal(c.drag,null);
 c.followCamera=true;c.acceptTokenTransition(entry,exit);c.selected='b';c.applyTransitionFollow();
 assert.equal(c.transitionFollow,null);assert.equal(c.saves,0);assert.equal(c.camera.x,100);
 assert.deepEqual(transitionView(c.camera,c.viewport,{x:-100,y:-100},exit),{left:9799,top:70,right:10199,bottom:370});
});

test('a missing exit cannot leave the map waiting indefinitely',()=>{
 const c=transitionClient();
 c.locate({...c.state.tokens.a,floorId:'second',transitionRevision:9});
 c.performance.now=()=>10000;c.applyTransitionFollow();
 assert.equal(c.transitionFollow,null);assert.equal(c.saves,0);
});


test('an active keyboard gesture resumes even if automatic camera follow is disabled; release during loading does not restart movement',()=>{
 const c=transitionClient(true),entry=c.state.tokens.a,exit={...entry,floorId:'second',x:4000,y:5000,transitionRevision:17};
 c.followCamera=false;c.locate(exit);assert.ok(c.transitionFollow);assert.equal(c.moveKeys.size,1);
 c.currentFloorID='second';c.state.tokens.a=exit;c.applyTransitionFollow();
 assert.equal(c.drag.expectedTransitionRevision,17);assert.equal(c.drag.floorId,'second');assert.equal(c.moveKeys.has('KeyW'),true);
 const d=transitionClient(true);d.locate(exit);d.moveKeys.clear();d.currentFloorID='second';d.state.tokens.a=exit;d.applyTransitionFollow();assert.equal(d.drag,null);
});

test('held mouse resumes with its relative destination and new revision; release cancels pending movement',()=>{
 const c=transitionClient(true),entry=c.state.tokens.a,exit={...entry,floorId:'second',x:4000,y:5000,transitionRevision:18};
 c.drag={...c.drag,input:'move',dx:5,dy:6,pointerX:188,pointerY:241};c.moveKeys.clear();c.followCamera=false;
 c.locate(exit);assert.equal(c.drag,null);assert.ok(c.transitionFollow.resume);
 c.currentFloorID='second';c.state.tokens.a=exit;c.applyTransitionFollow();
 assert.equal(c.drag.x,4000);assert.equal(c.drag.pointerX,4010);assert.equal(c.drag.pointerY,5005);assert.equal(c.drag.expectedTransitionRevision,18);assert.equal(c.drag.pointerDirty,true);
 const d=transitionClient(true);d.drag={...d.drag,input:'move',dx:0,dy:0,pointerX:178,pointerY:236};d.locate(exit);d.transitionFollow.resume.released=true;d.currentFloorID='second';d.state.tokens.a=exit;d.applyTransitionFollow();assert.equal(d.drag,null);
});
