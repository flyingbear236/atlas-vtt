import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {ManeuverSight} from '../vision/maneuver-sight.js';
import {sameValue} from '../session/reliability.js';
import {motionInput,rememberTurn,resumeMotionSequence,currentTokenPosition} from './token-controls.js';
import {expireRemotePositions,queueRemoteTokenPosition} from './motion-playback.js';
import {drawTokens,followTokenPosition} from './token-renderer.js';
import {NPCPlayback} from './npc-playback.js';

// A unit here is one millisecond of travel at speed 1. Each link is FIFO.
// Include the release at packet 180 so the final delivery is also delayed.
function simulate(extra,link,fps,queue=queueRemoteTokenPosition,follow=followTokenPosition){
 const v={x:0,y:0},packets=[],duration=180*60,dt=1000/fps;
 let accepted=0,delivered=0;
 for(let i=1;i<=180;i++){
  const time=i*60,delay=i%6===0?extra:0;
  accepted=Math.max(accepted,time+30+(link==='down'?0:delay));
  delivered=Math.max(delivered,accepted+30+(link==='up'?0:delay));
  packets.push({x:time,y:0,stamp:{stream:1,index:i,time:time-60,accepted,first:60,final:i===180},delivered});
 }
 let target={x:0,y:0},next=0,start,end,bad=0,frames=0,stalls=0,maxError=0,lag=0;
 for(let frame=0;frame*dt<duration+1800;frame++){
  const now=frame*dt;
  while(next<packets.length&&packets[next].delivered<=now+1e-7){
   target=packets[next++];
   queue(v,target,target.stamp,target.delivered);
  }
  const before=v.x;
  follow(v,target,now,dt);
  assert.ok(v.x>=before-1e-7&&v.x<=target.x+1e-7);
  if(v.x>0)start??=now;
  if(v.x>=duration-1e-7){end=now;break;}
  if(before<=0)continue;
  const error=Math.abs(v.x-before-dt);
  maxError=Math.max(error,maxError);
  if(v.x===before)stalls+=dt;
  if(error>dt*.1+1e-7)bad++;
  frames++;
  lag+=now-v.x;
 }
 assert.equal(v.x,duration);
 return {start,bad:100*bad/frames,stalls,maxError,lag:lag/frames,stop:end-duration};
}

for(const fps of [30,60,144]){
 test(`ordered jitter before, after and on both sides at ${fps} FPS`,()=>{
  for(const extra of [0,90,120,180]){
   const up=simulate(extra,'up',fps),down=simulate(extra,'down',fps);
   assert.deepEqual(up,down,'arrival grouping at the server must not alter source spacing');
   for(const [result,delay] of [[up,extra],[simulate(extra,'both',fps),2*extra]]){
    assert.ok(result.start>=210&&result.start<=210+1000/fps);
    assert.ok(result.bad<(delay>300?5:2));
    assert.ok(result.stalls<=(delay<=90?0:delay));
    assert.ok(result.maxError<=1000/fps+1e-6);
    assert.ok(result.lag>=150&&result.lag<480);
    assert.ok(result.stop>=60+delay&&result.stop<520);
    if(!delay)assert.equal(result.bad,0);
   }
  }
 });
}

test('motion input captures formation time, keeps ordered value copies and ends on release',()=>{
 resumeMotionSequence([{motion:{gesture:42}}]);
 const state={revision:12},g={motionStart:400,poseAt:460};
 const first=motionInput(g,state);
 assert.ok(first.gesture>42);
 state.revision=13;g.poseAt=520;
 const second=motionInput(g,state);
 g.poseAt=519;
 const final=motionInput(g,state,true);
 assert.deepEqual([first,second,final].map(({index,elapsed,base})=>[index,elapsed,base]),[[1,60,12],[2,120,12],[3,120,12]]);
 assert.equal(final.gesture,first.gesture);
 assert.ok(motionInput(g,state).gesture>first.gesture);
 assert.equal(motionInput(g,{initiative:{inCombat:true}}),undefined);
 const token={id:'a',floorId:'f'};
 assert.equal(currentTokenPosition({type:'visionDirectionFinal',token,realtimeMoveEpoch:2},token,3),false);
});

const stamp=(index,extra={})=>({stream:1,index,time:(index-1)*60,first:60,...extra});

test('a short glance retains its peak, wraparound takes the shortest arc',()=>{
 const gesture={motionStart:0,poseAt:0},state={};
 motionInput(gesture,state);
 rememberTurn(gesture,270,0,270);gesture.poseAt=85;
 rememberTurn(gesture,0,270,270);gesture.poseAt=160;
 assert.equal(gesture.turn.angle,0);
 assert.equal(motionInput(gesture,state,false,gesture.turn.at).elapsed,85);
 assert.equal(motionInput(gesture,state,true).elapsed,160);
 const v={x:0,y:0,heading:359},t={x:0,y:0,lookAngle:1};
 queueRemoteTokenPosition(v,t,stamp(1),0);
 followTokenPosition(v,t,120,16);assert.equal(v.heading,0);
});

test('render and hit test keep the displayed pose after authority leaves the view, until revoked',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const token={id:'a',floorId:'f',x:900,y:10,size:10,characterInstanceId:'c'},v={x:15,y:10};
 const visuals=new Map([['a',v]]),moving=new Set(['a']),state={tokens:{a:token}},index={query:()=>[]};
 queueRemoteTokenPosition(v,token,stamp(1),0);
 const ctx={maneuverSight:new ManeuverSight(),npcPlayback:new NPCPlayback(),state,visuals,movingTokens:moving,tokenIndex:index,positionOutbox:null,drag:null,currentFloorID:'f',
  actionImpacts:{offsets:new Map([['a',4]])},camera:{scale:1},hiddenByVision:()=>false,guidePointVisible:()=>true,isEditorView:()=>false,
  compositeFloors:()=>[{floor:{id:'f'},alpha:1}],pointInRenderBounds:()=>true,orderedLayers:()=>[{kind:'tokens'}],elementsAtPoint:()=>[],sceneRenderIndex:{}};
 runInNewContext(source.slice(source.indexOf('function visualCandidates('),source.indexOf('function actionGuideSource(')),ctx);
 // Damage feedback never shifts the hitbox or the action target marker.
 assert.equal(ctx.targetedTokenAt(23,10),null);
 assert.equal(ctx.targetedTokenAt(11,10),token);
 assert.equal(ctx.displayedToken(token).x,15);
 ctx.maneuverSight.active={managed:new Set(['a'])};
 assert.equal(ctx.targetedTokenAt(11,10),null);
 ctx.maneuverSight.cancel();
 assert.equal(ctx.targetedTokenAt(900,10),null);
 ctx.guidePointVisible=()=>false;assert.equal(ctx.targetedTokenAt(19,10),null);
 drawTokens({ctx:{save(){},restore(){},setTransform(){}},camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},dpr:1,tokens:state.tokens,index,visuals,moving,queue:[],artwork:{begin(){}},delta:16,floorId:'f',now:120});
 assert.equal(v.x,457.5);
 delete state.tokens.a;ctx.guidePointVisible=()=>true;assert.equal(ctx.targetedTokenAt(v.x,10),null);
});

test('starting combat invalidates buffered travel, held input and pending presentation together',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const npcPlayback=new NPCPlayback();
 npcPlayback.plans.set('npc',{plan:{active:{}}});
 const ctx={visionMemory:{finish(){}},maneuverSight:new ManeuverSight(),npcPlayback,visuals:new Map([['a',{remotePositions:{}}]]),movingTokens:new Set(['a']),confirmedCombatMoves:new Map([['a',{}]]),
  actionVisualGate:{movement:new Map([['hit',{}]]),finishMovement(id){this.movement.delete(id);}},
  drag:{type:'token',id:'a'},moveKeys:new Set(['KeyW']),aimSession:{id:'a'}};
 runInNewContext(source.slice(source.indexOf('function resetTokenControls('),source.indexOf('function sendLookPreview('))+
  source.slice(source.indexOf('function motionVersionChanged('),source.indexOf('function acceptRemoteTokenPosition(')),ctx);
 ctx.resetPlayback();
 for(const map of [ctx.visuals,ctx.movingTokens,ctx.confirmedCombatMoves,ctx.actionVisualGate.movement,ctx.moveKeys,npcPlayback.plans])assert.equal(map.size,0);
 assert.equal(ctx.drag,null);assert.equal(ctx.aimSession,null);
});
test('small corrections stay on the checked line, blocked and large corrections cut directly',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const ctx={state:{},camera:{scale:1},renderDiagnostics:{sample(){}},tokenMovementError:()=>'',canMoveTokenSegment:()=>true};
 runInNewContext(source.slice(source.indexOf('function safeCorrection('),source.indexOf('function acceptRemoteTokenPosition(')),ctx);
 const v={x:0,y:0,vx:1000,vy:-32},t={x:10,y:10,size:40,floorId:'f'};
 followTokenPosition(v,t,0,16,ctx.safeCorrection);assert.ok(v.x>0&&v.x<10);assert.equal(v.x,v.y);
 ctx.canMoveTokenSegment=()=>false;t.x=20;followTokenPosition(v,t,16,16,ctx.safeCorrection);assert.equal(v.x,20);
 ctx.canMoveTokenSegment=()=>true;t.x=200;followTokenPosition(v,t,32,16,ctx.safeCorrection);assert.equal(v.x,200);
 ctx.tokenMovementError=()=>'dead';t.x=205;followTokenPosition(v,t,48,16,ctx.safeCorrection);assert.equal(v.x,205);
 assert.equal(ctx.motionVersionChanged({},{inCombat:true}),true);
 assert.equal(ctx.motionVersionChanged({realtimeMoveEpoch:2},{realtimeMoveEpoch:3}),true);
});

test('mouse and keyboard previews share the final clock even when sending is delayed',()=>{
 const app=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const handlers=app.slice(app.indexOf('function processTokenDrag('),app.indexOf('function handleTokenControlKey('))+
  app.slice(app.indexOf('function endDrag(commit='),app.indexOf('canvas.onpointerleave='));
 for(const input of ['move','keys']){
  const token={id:'a',floorId:'f',x:0,y:0};
  const drag={...token,type:'token',input,sceneId:'s',motionStart:100,previewRevision:0,networkX:0,networkY:0,pointerY:0};
  const sent=[];
  const ctx={motionInput,drag,npcPlayback:new NPCPlayback(),state:{scene:{id:'s'},tokens:{a:token},revision:10},currentFloorID:'f',
   performance:{now:()=>400},lastMove:100,dirty:false,moveKeys:new Set(),socket:{bufferedAmount:0},
   movementNotice:null,canMove:()=>true,canTurnLook:()=>false,tokenMovementError:()=>'',isEditorView:()=>false,
   followCamera:false,followLook:false,positionOutbox:null,constrainTokenMovement:(_s,_f,_from,to)=>to,
   send:msg=>{sent.push(msg);return true;},queuePosition:msg=>sent.push(msg)};
  runInNewContext(handlers,ctx);
  for(const time of [160,220,280]){
   drag.pointerDirty=true;drag.pointerX=time-100;
   if(time===280)ctx.socket.bufferedAmount=70000;
   ctx.processTokenDrag(time);
  }
  ctx.endDrag();
  assert.deepEqual(sent.map(c=>[c.token.x,c.motion.index,c.motion.elapsed]),[[60,1,60],[120,2,120],[180,3,180]]);
  assert.equal(new Set(sent.map(c=>c.motion.gesture)).size,1);
 }
});

test('two streams adapt independently, ignore constant transit and shrink gradually',()=>{
 const fast={x:0,y:0},slow={x:0,y:0},jitter={x:0,y:0};
 for(let i=1;i<=130;i++){
  const t={x:i,y:0};
  queueRemoteTokenPosition(fast,t,stamp(i),i*60);
  queueRemoteTokenPosition(slow,t,stamp(i),i*60+1000);
  queueRemoteTokenPosition(jitter,t,stamp(i),i*60+(i===128?120:i===129?60:0));
  assert.equal(fast.remotePositions.delay,slow.remotePositions.delay);
 }
 assert.equal(fast.remotePositions.delay,100);
 assert.ok(jitter.remotePositions.delay>210);
 queueRemoteTokenPosition(jitter,{x:131,y:0},stamp(131),131*60);
 assert.ok(jitter.remotePositions.delay>209);
 for(let i=132;i<=500;i++){
  queueRemoteTokenPosition(jitter,{x:i,y:0},stamp(i),i*60+100);
 }
 assert.ok(jitter.remotePositions.delay<105,'a new steady latency is not permanent jitter');
});

test('corner, reversal and takeover preserve the accepted endpoints and short arc',()=>{
 const v={x:0,y:0,heading:350};
 const a={x:60,y:0,lookAngle:10},b={x:60,y:60,lookAngle:30},c={x:60,y:0,lookAngle:50};
 queueRemoteTokenPosition(v,a,stamp(1),0);
 queueRemoteTokenPosition(v,b,stamp(2,{final:true}),60);
 followTokenPosition(v,b,120,16);
 assert.deepEqual([v.x,v.y,v.heading],[30,0,0]);
 assert.equal(v.remotePositions.progress.fraction,.5);
 queueRemoteTokenPosition(v,c,stamp(1,{stream:3,final:true}),130);
 queueRemoteTokenPosition(v,b,stamp(3),131);
 for(const [now,x,y,angle] of [[150,60,0,10],[180,60,30,20],[210,60,60,30],[240,60,30,40],[270,60,0,50]]){
  followTokenPosition(v,c,now,30);
  assert.deepEqual([v.x,v.y,v.heading],[x,y,angle]);
 }
 assert.deepEqual(v.remotePositions.progress,{stream:3,index:1,fraction:1,time:0});
});

test('duplicates, simultaneous ticks and extreme backlogs stay bounded, then expire',()=>{
 const v={x:0,y:0};
 let target;
 for(let i=1;i<=500;i++){
  target={x:i,y:0};
  const s=stamp(i,{time:Math.floor(i/3)*60});
  queueRemoteTokenPosition(v,target,s,0);
  queueRemoteTokenPosition(v,{x:-1,y:0},s,0);
  const points=v.remotePositions.samples;
  assert.equal(points.at(-1).x,i);
  assert.ok(points.length<=16&&points.at(-1).time-points[0].time<=600);
 }
 followTokenPosition(v,target,5000,5000);
 assert.equal(v.x,500);
 expireRemotePositions(new Map([['a',v]]),5001);
 assert.equal(v.remotePositions,undefined);
 queueRemoteTokenPosition(v,{x:600,y:0},stamp(501),5200);
 followTokenPosition(v,{x:600,y:0},5200,16);
 assert.equal(v.x,500);
});

test('an exhausted stream resumes from rest without spending idle time as movement',()=>{
 const v={x:0,y:0},a={x:60,y:0},b={x:120,y:0};
 queueRemoteTokenPosition(v,a,stamp(1),0);
 for(let now=0;now<=200;now+=10)followTokenPosition(v,a,now,10);
 assert.equal(v.x,60);
 queueRemoteTokenPosition(v,b,stamp(2),300);
 followTokenPosition(v,b,300,100);
 assert.equal(v.x,60);
 followTokenPosition(v,b,316,16);
 assert.ok(v.x>60&&v.x<=76);
});

test('paused and reversing tokens keep separate clocks across frame rates',()=>{
 for(const fps of [30,60,144]){
  const a={x:0,y:0},b={x:0,y:0};
  let time=0;
  for(const stream of [1,2]){
   const base=time,sign=stream===1?1:-1;
   let next=1,tokenA,tokenB;
   for(let frame=0;frame<=fps;frame++){
    time=base+frame*1000/fps;
    while(next<=10&&time>=base+60*(next-1)){
     const x=stream===1?next*60:600-next*60;
     tokenA={x,y:0};tokenB={x:0,y:-x};
     const arrival=base+60*(next-1);
     queueRemoteTokenPosition(a,tokenA,stamp(next,{stream,final:next===10}),arrival);
     queueRemoteTokenPosition(b,tokenB,stamp(next,{stream:stream+10,final:next===10}),arrival);
     next++;
    }
    const before=a.x;
    followTokenPosition(a,tokenA,time,1000/fps);
    followTokenPosition(b,tokenB,time,1000/fps);
    assert.ok(sign*(a.x-before)>=0&&a.x===-b.y);
    if(frame===0)assert.equal(a.x,before);
   }
   assert.equal(a.x,stream===1?600:0);
   time+=2500;
  }
 }
});

test('metadata preserves playback, identical release closes it, own echo and combat bypass it',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const old={id:'a',floorId:'f',x:0,y:0,lookAngle:350},next={...old,x:60,lookAngle:10};
 const v={x:0,y:0,heading:350},visuals=new Map([['a',v]]);
 const ctx={state:{},visuals,drag:null,sameValue,queueRemoteTokenPosition,renderDiagnostics:{motion(){},count(){}}};
 runInNewContext(source.slice(source.indexOf('function acceptRemoteTokenPosition('),source.indexOf('function applyVisionPatch(')),ctx);
 const accept=ctx.acceptRemoteTokenPosition;
 accept(old,next,stamp(1),0);
 const track=v.remotePositions;
 accept(next,{...next,name:'new',asset:'new'},undefined,40);
 accept(next,next,stamp(1),50);
 assert.equal(v.remotePositions,track);
 assert.equal(track.receivedAt,0);
 accept(next,next,stamp(2,{time:0,final:true}),60);
 assert.equal(track.final,true);
 assert.equal(track.samples.length,2);
 followTokenPosition(v,next,120,16);
 assert.deepEqual(track.progress,{stream:1,index:1,fraction:.5,time:-30});
 accept(next,old,stamp(1,{stream:2,own:true}),80);
 assert.equal(v.remotePositions,undefined);
 accept(old,next,stamp(1),90,{inCombat:true});
 assert.equal(v.remotePositions,undefined);
 ctx.drag={id:'a'};
 accept(old,next,stamp(1),100);
 assert.equal(v.remotePositions,undefined);
});

test('draw uses one clock for position and turn, then local prediction and final until ACK',()=>{
 const token={id:'a',floorId:'f',x:60,y:0,size:10,lookAngle:10},v={x:0,y:0,heading:350};
 const visuals=new Map([['a',v]]),moving=new Set(['a']);
 queueRemoteTokenPosition(v,token,stamp(1),0);
 const args={ctx:{save(){},restore(){},setTransform(){}},camera:{x:1000,y:1000,scale:1},viewport:{w:100,h:100},dpr:1,tokens:{a:token},index:{query:()=>[token]},visuals,moving,queue:[],artwork:{begin(){}},delta:16,floorId:'f'};
 drawTokens({...args,now:120});
 assert.equal(v.x,30);assert.equal(v.heading,0);
 const drag={id:'a',x:140,y:0,angle:15};
 drawTokens({...args,now:136,drag});
 assert.equal(v.x,140);assert.equal(v.heading,15);
 assert.equal(v.remotePositions,undefined);
 drawTokens({...args,now:152,queue:[{type:'final',token:{...token,x:140},lookAngle:15}]});
 assert.equal(v.x,140);assert.equal(v.heading,15);
 token.x=140;token.lookAngle=15;
 drawTokens({...args,now:168});
 assert.equal(v.x,140);assert.equal(v.heading,15);
});
