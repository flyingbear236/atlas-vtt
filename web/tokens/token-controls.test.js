import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {drawTokens} from './token-renderer.js';
import {NPCPlayback} from './npc-playback.js';
import {headingDistance} from '../vision/vision-prediction.js';
import {tokenMovementError} from '../combat/combat-ui.js';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {motionInput,rememberTurn,currentTokenPosition,transitionView,normalizeHeading,headingStep,cursorHeading,rpgHeading,followRpgCamera,steeringState,movementHeading,smoothHeading,confirmedLookHeading,commitAimHeading,keyboardDirection,combatWheelHeading,controlHints} from './token-controls.js';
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
test('RPG look holds the visible angle until the cursor clears the extra eight screen pixels',()=>{
 const view={},at={x:20,y:10};
 const aim=distance=>rpgHeading(view,at,{x:20,y:10+distance/2},2,45,24);
 assert.equal(aim(27),90);
 assert.equal(aim(24),45);
 assert.equal(aim(31),45);
 assert.equal(aim(33),90);
 assert.equal(rpgHeading(view,at,null,2,45,24),45);
});
test('RPG camera filters only the screen offset, freezes off-canvas and settles to an exact stop',()=>{
 const view={x:0,y:0},camera={x:9000,y:-800,scale:2},viewport={w:800,h:600};
 const at={x:10,y:15},settings={lead:100,halfLife:80},corner={x:800,y:0};
 const tick=(cursor,dt=.08)=>followRpgCamera(view,camera,viewport,at,cursor,settings,dt);
 const screen=()=>[(at.x-camera.x)*camera.scale,(at.y-camera.y)*camera.scale];
 tick(corner);
 assert.deepEqual(screen(),[300,375]);
 at.x+=99;at.y-=12;tick(null);
 assert.deepEqual(screen(),[300,375]);
 camera.scale=.5;tick(null);
 assert.deepEqual(screen(),[300,375]);
 for(let i=0;i<80;i++)tick(corner,.016);
 assert.deepEqual(screen(),[200,450]);
 assert.equal(tick(corner),false);
 viewport.w=400;tick(null);
 assert.deepEqual(screen(),[100,450]);
 settings.halfLife=0;
 tick({x:220,y:300});
 assert.deepEqual(screen(),[200,300]);
 tick({x:300,y:300});
 assert.ok(view.x>0&&view.x<50);
 settings.lead=0;tick(corner);
 assert.deepEqual(screen(),[200,300]);
});
test('RPG frame follows constrained WASD and a pending final without a cone, then respects manual pan and C',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const token={id:'a',floorId:'f',x:10,y:15,size:40};
 const c={state:{scene:{id:'s'},tokens:{a:token}},currentFloorID:'f',controlledToken:()=>token,controlContext:()=>'a',
  rpgContext:'a',rpgView:{x:0,y:0},rpgSettings:{lead:100,halfLife:0},followCamera:true,followLook:false,
  camera:{x:0,y:0,scale:1},viewport:{w:800,h:600},controlCursor:{x:400,y:300},controlFrame:100,
  drag:{...token,type:'token',input:'keys',sceneId:'s',previewRevision:0,networkX:10,networkY:15},
  moveKeys:new Set(['KeyD']),keyboardDirection,planPan:null,transitionFollow:null,tokenInputAvailable:()=>true,
  socket:{readyState:1},WebSocket:{OPEN:1},canMove:()=>true,canTurnLook:()=>false,isEditorView:()=>false,
  tokenMovementError:()=>'',constrainTokenMovement:(_s,_f,_from,to)=>({...to,x:Math.min(to.x,12)}),
  npcPlayback:{plans:new Map()},lastMove:100,movementNotice:null,dirty:false,processIdleLook(){},
  followRpgCamera,renderDiagnostics:{count(){}},saves:0,scheduleViewportSave(){c.saves++;},saveControlPreference(){}};
 runInNewContext(block('function pauseRpgCamera(', 'function startLookDrag(')+
  block('function updateRpgCamera(', 'function handleTokenControlKey(')+block('function tickTokenControls(', 'canvas.onpointermove=e=>'),c);
 c.tickTokenControls(140,true);
 assert.equal(c.drag.x,12);assert.equal(c.camera.x,12-400);
 const final=c.drag;c.drag=null;c.queuedPose=()=>final;c.controlCursor.x=800;
 c.tickTokenControls(156,true);
 assert.equal(c.camera.x,12-200);
 c.dirty=false;c.tickTokenControls(172,true);
 assert.equal(c.dirty,false);assert.equal(c.saves,2);
 c.pauseRpgCamera();c.camera.x=999;c.tickTokenControls(188,true);
 assert.equal(c.camera.x,999);
 c.toggleFollowCamera();c.tickTokenControls(204,true);
 assert.equal(c.camera.x,12-200);
 c.toggleFollowCamera();c.controlCursor.x=0;c.tickTokenControls(220,true);
 assert.equal(c.camera.x,12-200);
});
test('camera toggle appears only in RPG and paid standing turn needs explicit gesture',()=>{
 const state={combat:false,paid:false,cone:true,rpg:true,following:false,camera:true};
 assert.deepEqual(controlHints(state).keys,[['Shift','Взгляд выкл.',false],['C','Камера вкл.',true],['Esc','выход']]);
 const paid={...state,combat:true,paid:true,rpg:false};assert.ok(controlHints(paid).keys.some(([k])=>k==='Shift + ЛКМ'));assert.ok(!controlHints(paid).keys.some(([k])=>k==='C'));
 assert.ok(controlHints({...paid,gesture:'keys'}).keys.some(([k])=>k==='Enter / ЛКМ'));
});

function controlKeyHandlers(source){
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 return block('function textControl(','function cancelMapInteraction(')+block('function handleTokenControlKey(','function tickTokenControls(');
}

test('Shift toggles look with sidebar focus and in paid combat, while leaving text input alone',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const canvas={},sidebarButton={},token={id:'a'};
 let shortcut,toggles=0,available=true;
 const context={canvas,transitionFollow:null,document:{addEventListener(type,fn){assert.equal(type,'keydown');shortcut=fn;}},
  controlledToken:()=>token,tokenInputAvailable:()=>available,probeLookAngle(){},canTurnLook:()=>true,
  state:{},drag:null,visionProbe:null,movementKeys:new Set(),handleObstacleOverlayKey:()=>false,isEditorView:()=>false,
  actionTargetPicker:{request:{},close(){this.request=null;}},toggleFollowLook:()=>{toggles++;}};
 runInNewContext(controlKeyHandlers(source),context);
 const event=(target,fields)=>({key:'Shift',code:'ShiftLeft',target,preventDefault(){this.defaultPrevented=true;},stopImmediatePropagation(){},...fields});
 const map=event(canvas);
 assert.equal(context.handleTokenControlKey(map),true);
 shortcut(map);
 assert.equal(toggles,1);assert.equal(context.actionTargetPicker.request,null);
 const sidebar=event(sidebarButton);
 shortcut(sidebar);
 assert.equal(sidebar.defaultPrevented,true);
 assert.equal(toggles,2);
 shortcut(event(sidebarButton,{repeat:true}));
 shortcut(event({closest:()=>true}));
 shortcut(event({isContentEditable:true}));
 shortcut(event(sidebarButton,{altKey:true}));
 available=false;shortcut(event(sidebarButton));
 assert.equal(toggles,2);
 available=true;context.state.initiative={inCombat:true};shortcut(event(sidebarButton));
 assert.equal(toggles,3);
 context.drag={type:'token',input:'keys',combat:{}};
 shortcut(event(sidebarButton));
 assert.equal(toggles,4);
 context.canTurnLook=()=>false;
 context.state.vision={};
 context.visionProbe={id:token.id};
 shortcut(event(sidebarButton));
 assert.equal(toggles,5);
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
  aimSession:null,rpgContext:'',controlCursor:{x:0,y:-100},camera:{x:0,y:0,scale:1},drag:null,dirty:false,
  positionOutbox:{data:{queue},hasQueuedBehindInflight:()=>false},outbox:{data:{queue:[]}},socket:{bufferedAmount:0},followLook:true,confirmedCombatMoves:new Map(),
  actorCommandPending:()=>false,controlledToken:()=>token,controlContext:()=> 's/f/a',canTurnLook:()=>true,paidTurn:()=>false,combatOwnTurn:()=>true,lookToolAvailable:()=>true,queuedPose:()=>null,lookTokenPose:()=>token,
  motionInput,rememberTurn,normalizeHeading,headingDistance,cursorHeading,steeringState,smoothHeading,confirmedLookHeading,commitAimHeading,currentTokenPosition,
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
  tokenMovementError:()=>'',requestCrossingPreview(){},performance:{now:()=>0},point:()=>({x:0,y:0}),zoom:()=>{zooms++;}};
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
  handleObstacleOverlayKey:()=>false,actionTargetPicker:{request:{},close(){this.request=null;}},
  isEditorView:()=>false,controlledToken:()=>token,tokenInputAvailable:()=>true,probeLookAngle(){},
  beginTokenDrag(t,x,y,gm,input){context.drag={type:'token',input,id:t.id};return true;}};
 runInNewContext(controlKeyHandlers(source),context);
 const press=(target,fields={})=>shortcut({code:'KeyW',key:'ц',target,preventDefault(){this.defaultPrevented=true;},stopImmediatePropagation(){},...fields});
 press({closest:()=>true});press({isContentEditable:true});press(sidebar,{ctrlKey:true});press(sidebar,{isComposing:true});
 assert.equal(context.drag,null);
 press(sidebar);
 assert.equal(context.drag.input,'keys');
 assert.equal(context.drag.id,token.id);assert.equal(context.actionTargetPicker.request,null);
 assert.equal(keyboardDirection(context.moveKeys).y,-1);
 context.tokenInputAvailable=()=>false;
 press(sidebar,{code:'KeyD'});
 assert.equal(context.moveKeys.size,1);
});

test('an immobilized realtime token starts neither drag nor WASD and a short tap works after recovery',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const token={id:'a',floorId:'f',x:10,y:15,size:40,characterInstanceId:'char'};
 const buttons={},handlers={},positions=[],notices=[];
 let now=100;
 const ctx={canvas:{},state:{scene:{id:'s'},tokens:{a:token},characterDisplays:{char:{combatStatus:{label:'Мёртв',block:true}}}},drag:null,transitionFollow:null,selected:'a',currentFloorID:'f',pendingActiveSwitch:null,
  document:{addEventListener(key,fn){handlers[key]=fn;}},window:{addEventListener(key,fn){handlers[key]=fn;}},
  controlFrame:0,dirty:false,movementKeys:new Set(['KeyW','KeyA','KeyS','KeyD']),moveKeys:new Set(),keyboardDirection,planPan:null,rpgContext:'',
  performance:{now:()=>now},socket:{readyState:1},WebSocket:{OPEN:1},workspaceActive:()=>true,tokenInputAvailable:()=>true,
  isEditorView:()=>true,canMove:()=>true,canTurnLook:()=>false,followCamera:false,followLook:false,lastMove:100,
  mapTools:{administrativeMovement:()=>false},obstacleEditor:{ignoreMovement:()=>false},objectPresentation:{hideHover(){}},positionOutbox:null,outbox:null,npcPlayback:{plans:new Map()},
  pendingLookAngle:()=>0,probeLookAngle(){},flushIdleAim(){},combatTokenError:()=>'',queuedPose:()=>null,lookTokenPose:t=>t,steeringState,
  actionTargetPicker:{request:null},tokenMovementError,select(){},activatePlayerToken(){},showMovementNotice:(_token,reason)=>notices.push(reason),
  motionInput,movementNotice:null,constrainTokenMovement:(_s,_f,_from,to)=>to,queuePosition:p=>positions.push(p)};
 runInNewContext([
  block('function textControl(', 'function cancelMapInteraction('),
  block('function controlContext(', 'function tokenInputAvailable('),
  block('function beginTokenDrag(', 'canvas.onpointerdown=e=>'),
  block('function processTokenDrag(', 'canvas.onpointermove=e=>'),
  block('function endDrag(commit=', 'canvas.onpointerleave='),
  block("window.addEventListener('keyup',e=>{", "window.addEventListener('keyup',e=>{if(e.code==='Space')")
 ].join('\n'),ctx);
 const press=()=>handlers.keydown({key:'в',code:'KeyD',target:buttons,stopImmediatePropagation(){},preventDefault(){}});
 assert.equal(ctx.beginTokenDrag(token,10,15,true),false);
 press();
 assert.equal(ctx.drag,null);
 assert.equal(ctx.moveKeys.size,0);
 assert.deepEqual(notices,['Мёртв','Мёртв']);
 assert.equal(positions.length,0);
 ctx.state.characterDisplays.char={};
 press();
 now+=20;
 handlers.keyup({code:'KeyD'});
 assert.equal(positions.length,1);
 assert.equal(positions[0].expectedTransitionRevision,0);
 assert.equal(positions[0].token.x,12);
 assert.equal(positions[0].token.y,15);
 assert.equal(positions[0].motion.elapsed,20);
 assert.equal(ctx.drag,null);
 ctx.state.characterDisplays.char={combatStatus:{label:'Мёртв',block:true}};
 ctx.mapTools.administrativeMovement=()=>true;
 assert.ok(ctx.beginTokenDrag(token,10,15,true));
 assert.equal(ctx.drag.administrativeMove,true);
 ctx.drag=null;
 assert.equal(ctx.beginTokenDrag(token,10,15,false),false);
});

test('GM administrative movement turns during WASD and drag, sends the heading with the position and respects Shift',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const controls=source.slice(source.indexOf('function processTokenDrag('),source.indexOf('function handleTokenControlKey('))+
  source.slice(source.indexOf('function endDrag(commit='),source.indexOf('canvas.onpointerleave='));
 for(const [input,followLook] of [['keys',true],['move',true],['keys',false],['move',false]]){
  const token={id:'a',floorId:'f',x:0,y:0,lookAngle:0},sent=[],finals=[];
  const g={type:'token',id:token.id,floorId:'f',sceneId:'s',previewRevision:0,input,administrativeMove:true,
   x:0,y:0,networkX:0,networkY:0,networkAngle:0,angle:0,startAngle:0,steering:steeringState(token,0),
   pointerDirty:true,pointerX:input==='keys'?10:0,pointerY:input==='move'?10:0};
  const c={drag:g,state:{tokens:{a:token},scene:{id:'s'}},currentFloorID:'f',isEditorView:()=>true,canMove:()=>true,
   canTurnLook:()=>true,followLook,followCamera:false,rpgView:{},rpgSettings:{lookRadius:5},camera:{scale:1},
   cursorWorld:()=>({x:10,y:100}),movementHeading,rpgHeading,smoothHeading,headingDistance,normalizeHeading,motionInput,
   npcPlayback:{plans:new Map()},constrainTokenMovement:(_s,_f,_from,to)=>to,movementNotice:null,
   controlContext:()=>'a',aimSession:null,performance:{now:()=>170},lastMove:0,socket:{bufferedAmount:0},
   positionOutbox:null,moveKeys:new Set(),send:msg=>{sent.push(msg);return true;},queuePosition:msg=>finals.push(msg)};
  runInNewContext(controls,c);
  c.processTokenDrag(100,.04);
  assert.equal(g.angle,followLook?36:0);
  assert.equal(sent[0].lookAngle,followLook?g.angle:undefined);
  g.pointerDirty=true;g.pointerX*=2;g.pointerY*=2;
  c.processTokenDrag(160,.04);
  assert.equal(sent.length,2);
  if(followLook)assert.ok(sent[1].lookAngle>sent[0].lookAngle);
  c.endDrag();
  for(const sample of [sent[1],finals[0]]){
   assert.equal(sample.administrativeMove,true);
   assert.deepEqual([sample.token.x,sample.token.y],[g.x,g.y]);
   assert.equal(sample.lookAngle,followLook?g.angle:undefined);
  }
 }
});

test('GM drag keeps the painted grip offset when an NPC plan advances before the first pointer move',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const npcPlayback=new NPCPlayback(),sent=[];
 const token={id:'a',floorId:'f',x:0,y:0};
 const active={start:0,end:1000,from:{x:0,y:0,heading:90},to:{x:100,y:0,heading:90}};
 npcPlayback.apply({serverTime:0,plans:{a:{version:1,token,active}}},0);
 const painted=npcPlayback.frame(200).get('a').pose;
 const ctx={token,npcPlayback,state:{scene:{id:'s'},tokens:{a:token}},drag:null,selected:'a',currentFloorID:'f',
  socket:{readyState:1,bufferedAmount:0},WebSocket:{OPEN:1},pendingActiveSwitch:null,performance:{now:()=>200},
  dirty:false,movementNotice:null,lastMove:0,positionOutbox:null,outbox:null,rpgContext:'',camera:{scale:1},
  select(){},canMove:()=>true,canTurnLook:()=>false,tokenMovementError:()=>'',isEditorView:()=>true,
  flushIdleAim(){},queuedPose:()=>null,lookTokenPose:()=>painted,probeLookAngle(){},steeringState,
  mapTools:{administrativeMovement:()=>false},obstacleEditor:{ignoreMovement:()=>false},objectPresentation:{hideHover(){}},motionInput,
  constrainTokenMovement:(_s,_f,_from,to)=>to,send:msg=>{sent.push(msg);return true;}};
 runInNewContext(source.slice(source.indexOf('function beginTokenDrag('),source.indexOf('canvas.onpointerdown=e=>'))+
  source.slice(source.indexOf('function processTokenDrag('),source.indexOf('function handleTokenControlKey(')),ctx);
 assert.ok(ctx.beginTokenDrag(token,23,0,true));
 assert.ok(ctx.drag.npcGrab);
 assert.equal(sent.length,0);
 npcPlayback.frame(400);
 Object.assign(ctx.drag,{pointerX:30-ctx.drag.dx,pointerDirty:true});
 ctx.processTokenDrag(400);
 assert.equal(ctx.drag.dx,3);
 assert.equal(sent[0].token.x,27);
});

function transitionClient(editor=false){
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const token={id:'a',floorId:'first',x:120,y:220,size:40,name:'A',ownerIds:['me']};
 const c={selected:'a',confirmedActiveTokenID:'a',followCamera:true,rpgView:{x:0,y:0,paused:false},transitionFollow:null,previewSwitchPending:null,pendingActiveSwitch:null,
  npcManager:{opened:false,sync(){}},
  state:{scene:{id:'s'},activeTokenId:'a',tokens:{a:token},ownedTokens:{a:token},tokenCatalog:{a:token},floors:{first:{},second:{}},region:{left:0,top:0,right:800,bottom:600}},
  camera:{x:100,y:200,scale:2},viewport:{w:800,h:600},currentFloorID:'first',isEditorView:()=>editor,canMove:()=>true,
  drag:{id:'a',type:'token',input:'keys',x:178,y:236},moveKeys:new Set(['KeyW']),planPan:null,aimSession:null,dirty:false,
  regionInFlight:false,regionZoomScale:2,regionLastZoomAt:-Infinity,regionShrinkAt:Infinity,performance:{now:()=>1},
  visuals:new Map([['a',{x:155,y:220}]]),confirmedCombatMoves:new Map(),movingTokens:new Set(),visionFollow:null,visionPredictor:{clear(){}},visionMask:{polish:{invalidate(){}}},
  transitionView,currentTokenPosition,steeringState,tokenMovementError,controlFrame:0,controlCursor:null,resetMapPan(){},positionOutbox:{data:{queue:[]}},saves:0,scheduleViewportSave(){c.saves++;},
  views:[],send(message){c.views.push(message);return true;},hybridPlayerVision:()=>false,boundedRegion:v=>v,
  areaEditor:{floorChanged(){}},obstacleEditor:{},objectPointer:null,hideAreaInspection(){},objectPresentation:{pointer(){}},
  bestiary:{explorer:{characters:{placementsChanged(){}}}},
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
 assert.deepEqual([visuals.get('a').x,visuals.get('a').y],[exit.x,exit.y]);
 assert.equal(c.queuedPose(exit),null);assert.equal(currentTokenPosition({...cmd,expectedTransitionRevision:77},exit),true);
 assert.equal(currentTokenPosition({...cmd,token:{...before,floorId:'second'}},before),false);
 const final={...cmd,type:'final',expectedTransitionRevision:77,realtimeMoveEpoch:2};
 assert.equal(currentTokenPosition(final,exit,3),false);
 assert.equal(currentTokenPosition(final,exit,2),true);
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

test('token controls resume after dropping an image and stay available with inactive tabs or aiming',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const c={state:{},transitionFollow:null,previewSwitchPending:false,pendingActiveSwitch:false,workspaceActive:()=>true,
  mediaLibrary:{dragPaths:[]},sceneTree:{contextMenu:{},drag:null},
  obstacleEditor:{active:true,editing:()=>false},areaEditor:{tool:''},transitionDraft:null,
  mapTools:{mode:'ruler',gesture:null},document:{querySelector:()=>null},drag:null,actionTargetPicker:{request:{}}};
 runInNewContext(source.slice(source.indexOf('function tokenInputAvailable('),source.indexOf('function lookToolAvailable(')),c);
 assert.equal(c.tokenInputAvailable(),true);
 c.sceneTree.drag={kind:'image',started:true};
 assert.equal(c.tokenInputAvailable(),false);
 c.sceneTree.drag=null;c.mediaLibrary.dragPaths=['map.png'];
 assert.equal(c.tokenInputAvailable(),false);
 c.mediaLibrary.dragPaths=[];c.mediaLibrary.pendingRequest=true;
 assert.equal(c.tokenInputAvailable(),true);
 c.mapTools.mode='pen';assert.equal(c.tokenInputAvailable(),false);
 c.mapTools.mode='';c.areaEditor.tool='polygon';assert.equal(c.tokenInputAvailable(),false);
 c.areaEditor.tool='';assert.equal(c.tokenInputAvailable(),true);
 c.obstacleEditor.editing=()=>true;c.obstacleEditor.mode={value:'select'};
 assert.equal(c.tokenInputAvailable(),true);
 c.obstacleEditor.selectionDrag={};assert.equal(c.tokenInputAvailable(),false);
 c.obstacleEditor.selectionDrag=null;c.obstacleEditor.mode.value='chain';
 assert.equal(c.tokenInputAvailable(),false);
});

test('dropping from the explorer releases the pointer before placing the images',async()=>{
 const {CampaignMediaLibrary}=await import('../library/media-library.js');
 let placed=false;
 const library={
  pointer:{id:3,active:true},dragPaths:['dropped.png'],
  dragAt(p){assert.equal(p.x,48);this.destination={type:'map'};},
  finishDrag(){this.pointer=null;this.dragPaths=[];this.destination=null;},
  placePaths(paths){assert.deepEqual(paths,['dropped.png']);assert.equal(this.pointer,null);placed=true;return new Promise(()=>{});}
 };
 CampaignMediaLibrary.prototype.endDrag.call(library,{pointerId:3,clientX:48,clientY:75});
 assert.equal(placed,true);
});

test('token context menu puts turn-based combat and player assignment first',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const menu={children:[],style:{},hidden:true,offsetWidth:195,offsetHeight:160,
  append(node){this.children.push(node);},replaceChildren(){this.children=[];},querySelector(){return this.children[0];}};
 const calls=[],state={initiative:{entries:[]}};
 const context={state,document:{createElement:()=>({setAttribute(){},focus(){}})},window:{innerWidth:1000,innerHeight:1000},
  npcPlayback:{plans:new Map()},eligibleNPC:()=>false,
  isEditorView:()=>true,navigationToken:()=>({id:'hero',name:'Герой'}),sceneTree:{closeMenu(){}},
  tokenContextMenu:menu,closeTokenContextMenu(){menu.replaceChildren();menu.hidden=true;},tokenContextID:'',
  mapTools:{editScore:(...args)=>calls.push(args),initiative:cmd=>calls.push([cmd.operation,cmd.tokenId])},
  showTokenContextOwners:id=>calls.push(['owner',id])};
 runInNewContext(source.slice(source.indexOf('function openTokenContextMenu('),source.indexOf('function showTokenContextFloors(')),context);
 const buttons=()=>menu.children.filter(node=>node.type==='button');
 context.openTokenContextMenu('hero',0,0);
 assert.deepEqual(buttons().map(node=>node.textContent.trim()),[
  'Добавить в пошаговый','Назначить игроку  ›','Размер и прозрачность  ›','Сменить этаж  ›','Убрать с карты'
 ]);
 buttons()[1].onclick();assert.deepEqual(calls.at(-1),['owner','hero']);
 buttons()[0].onclick();assert.deepEqual(calls.at(-1),['hero','Герой',0]);
 state.initiative.entries=[{tokenId:'hero'}];
 context.openTokenContextMenu('hero',0,0);
 assert.equal(buttons()[0].textContent,'Убрать из пошагового');
 buttons()[0].onclick();assert.deepEqual(calls.at(-1),['remove','hero']);
});

test('realtime fog follows WASD and pointer positions through release, but not a combat draft',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const token={id:'a',floorId:'f',x:10,y:15},queue=[];
 const vision={floorId:'f',predictionGeometry:{edges:[]},predictionGeometryPublic:true,fog:{id:'g'},predictionEyes:[{id:'a',angle:360}]};
 const c={state:{scene:{id:'s'},tokens:{a:token},activeTokenId:'a',vision},currentFloorID:'f',
  controlledToken:()=>token,canMove:()=>true,aimSession:null,previewSwitchPending:false,pendingActiveSwitch:false,
  socket:{readyState:1},WebSocket:{OPEN:1},isEditorView:()=>false,currentTokenPosition,
  visuals:new Map(),visionFollow:null,positionOutbox:{data:{queue}},pendingLookAngle:()=>0};
 runInNewContext(source.slice(source.indexOf('function predictionContext('),source.indexOf('function beginTokenDrag(')),c);
 for(const input of ['keys','move']){
  c.drag={...token,type:'token',input,sceneId:'s',x:45};
  const moving=c.predictionPose(1,null);
  assert.equal(moving.x,45);assert.equal(moving.stable,true);
  queue.push({type:'final',sceneId:'s',token:{...token,x:45}});
  c.drag=null;
  assert.equal(c.predictionPose(100,null).x,45);
  queue.length=0;token.x=45;
  assert.equal(c.predictionPose(800,null).x,45);
  token.x=10;
 }
 c.drag={...token,type:'token',input:'keys',sceneId:'s',x:45,combat:{}};
 assert.equal(c.predictionPose(900,null),null);
});

test('Escape dismisses the menu, drawing tool, aiming and panels before token selection',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8').replaceAll('\r\n','\n');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const calls=[],listeners=[];
 const c={state:{},sheetEdit:false,tokenContextMenu:{hidden:false},closeTokenContextMenu(){c.tokenContextMenu.hidden=true;calls.push('token menu');},
  npcManager:{escape:()=>false},
  sceneTree:{contextMenu:{},closeMenu(){this.contextMenu=null;calls.push('image menu');}},
  mediaLibrary:{ui:{viewMenu:{open:false}}},obstacleEditor:{keydown(){return false;}},
  areaEditor:{kind:'render',tool:'polygon'},setAreaTool(){c.areaEditor.tool='';calls.push('drawing');},
  transitionDraft:null,drag:null,assetAreaTool:false,sceneUI:{current:'',tabDrag:true,
   cancelTabDrag(){if(!this.tabDrag)return false;this.tabDrag=false;calls.push('tab drag');return true;}},
  bestiary:{},mapFrame:null,framedTokens:null,mapTools:{combatTracker:{picking:false},escape(){return false;}},
  actionTargetPicker:{request:{},close(){this.request=null;calls.push('aim');}},handleTokenControlKey(){return false;},
  transitionsOpen:true,setTransitionsOpen(){c.transitionsOpen=false;calls.push('tabs');},
  selected:'hero',select(value){c.selected=value;calls.push('selection');},
  characterTracePanel:{host:{hidden:true}},$(){return {click(){c.sheetEdit=false;calls.push('edit');}};},
  window:{addEventListener(_,fn){listeners.push(fn);}},document:{querySelector:()=>null,addEventListener(_,fn){listeners.push(fn);}},
  installPopupEscape(){},canvas:{}};
 runInNewContext(block('function textControl(',"document.addEventListener('scroll',()=>closeTokenContextMenu()")+
  block('canvas.onauxclick=e=>','canvas.onkeydown=e=>'),c);
 function escape(){
  const event={key:'Escape',target:{},preventDefault(){this.defaultPrevented=true;},stopImmediatePropagation(){this.stopped=true;}};
  for(const listener of listeners){listener(event);if(event.stopped)break;}
 }
 c.sheetEdit=true;
 escape();
 assert.deepEqual(calls,['tab drag']);
 assert.equal(c.sheetEdit,true);
 c.sheetEdit=false;
 c.mapTools.hand=true;
 c.drag={type:'tokenGroup'};
 escape();assert.equal(c.drag,null);assert.equal(c.mapTools.hand,true);
 c.mapFrame={id:1};
 escape();assert.equal(c.mapFrame,null);assert.equal(c.mapTools.hand,true);
 c.mapTools.hand=false;
 for(let i=0;i<5;i++){escape();assert.equal(c.selected,'hero');}
 escape();
 assert.deepEqual(calls,['tab drag','token menu','image menu','drawing','aim','tabs','selection']);
 c.selected='hero';c.sheetEdit=true;
 escape();
 assert.equal(c.sheetEdit,false);assert.equal(c.selected,'hero');assert.equal(calls.at(-1),'edit');
 c.selected='hero';c.actionTargetPicker.request={};
 c.canvas.oncontextmenu({preventDefault(){}});
 assert.equal(c.actionTargetPicker.request,null);assert.equal(c.selected,'hero');
});
