import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {headingDistance} from './vision-prediction.js';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {normalizeHeading,headingStep,cursorHeading,steeringState,movementHeading,smoothHeading,confirmedLookHeading,commitAimHeading,keyboardDirection,combatWheelHeading,controlHints} from './token-controls.js';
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
 const source=readFileSync(new URL('./app.js',import.meta.url),'utf8');
 const canvas={},sidebarButton={},token={id:'a'};
 let shortcut,toggles=0,available=true,paid=false;
 const context={canvas,document:{addEventListener(type,fn){assert.equal(type,'keydown');shortcut=fn;}},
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
 const source=readFileSync(new URL('./app.js',import.meta.url),'utf8');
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
 const source=readFileSync(new URL('./app.js',import.meta.url),'utf8');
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
