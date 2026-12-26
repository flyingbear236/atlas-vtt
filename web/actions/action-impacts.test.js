import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {ActionImpacts,impactLabel,movementImpactTime} from './action-impacts.js';
import {ActionVisualGate} from './action-visual-gate.js';
import {queueRemoteTokenPosition,playRemoteTokenPosition} from '../tokens/motion-playback.js';

const tokens={a:{id:'a',characterInstanceId:'attacker',floorId:'f',x:0,y:0},b:{id:'b',characterInstanceId:'victim',floorId:'f',x:60,y:0}};
const hit={executionId:'hit',actorId:'attacker',targetId:'victim',changes:[{name:'Здоровье',delta:'-2',negative:true}]};
const app=readFileSync(new URL('../app.js',import.meta.url),'utf8');
const impactHandler=app.slice(app.indexOf("  if(msg.type==='actionImpact'||msg.type==='actionImpactBatch'){"),app.indexOf('  if(dice.handle(msg))return;'));
const presentationCallback=app.slice(app.indexOf('onBeforeActionPresented:async'),app.indexOf('},onActionPresented:')+1);
test('one frame crosses two contacts in order once, without waiting for the second actor',()=>{
 const v={x:0,y:0},gate=new ActionVisualGate(),effects=new ActionImpacts();
 const visuals=new Map([['b',v],['a',{x:5,y:1}]]),moves=new Map(),shown=[];
 const ctx={state:{scene:{id:'s'},tokens},visuals,confirmedCombatMoves:moves,actionVisualGate:gate,actionImpacts:effects,
  actionPresentation:{generation:1},performance:{now:()=>0},dirty:false};
 for(let index=1;index<=2;index++){
  queueRemoteTokenPosition(v,{...tokens.b,x:index*30},{stream:9,index,time:60*(index-1),first:60,final:index===2},0);
  const id='event'+index;
  ctx.msg={type:'actionImpactBatch',sceneId:'s',executionId:id,movement:{tokenId:'b',floorId:'f',stream:9,index,progress:.5},
   targets:[{...hit,changes:[{name:'hp',delta:index===1?'-3':'3',negative:index===1}]},...(index===2?[{...hit,targetId:'attacker'}]:[])]};
  for(let n=0;n<2;n++)runInNewContext('((msg)=>{'+impactHandler+'})(msg)',ctx);
  assert.ok(gate.defer(id,()=>shown.push(index)));
 }
 const draw=now=>{playRemoteTokenPosition(v,v.remotePositions,now);gate.advanceMovement(now,tokens,visuals,moves,'f');};
 draw(80);assert.equal(effects.active,false);assert.equal(gate.pending.size,0);
 draw(220);draw(240);
 assert.deepEqual(shown,[1,2]);assert.equal(v.x,60);
 assert.deepEqual(effects.entries.map(e=>[e.targetId,e.contact?.x]),[['b',15],['b',45],['a',undefined]]);
 assert.equal(gate.movement.size,0);assert.equal(gate.defer('event2',()=>{}),false);
});
test('local control can pass the contact before the echo, with no second playback buffer',()=>{
 const gate=new ActionVisualGate(),shown=[];
 const own={stream:8,index:3,x:10,y:15,dx:40,dy:20};
 gate.atMovement('hit',{stream:8,index:3,progress:.25,tokenId:'b',floorId:'f'},null,null,(_,p)=>shown.push(p),{own});
 const visuals=new Map([['b',{x:120,y:90}]]);
 gate.advanceMovement(50,tokens,visuals,new Map(),'f');
 assert.deepEqual(shown,[{tokenId:'b',x:20,y:20}]);
 assert.equal(visuals.get('b').x,120);
});
test('an automatic reaction releases on the later of contact and projectile arrival',()=>{
 const gate=new ActionVisualGate(),effects=new ActionImpacts(),moves=new Map([['b',{fromX:0,fromY:0,toX:60,toY:0,start:0,duration:200}]]);
 const msg={type:'actionImpactBatch',sceneId:'s',executionId:'auto',movement:{tokenId:'b',floorId:'f',progress:1},
  projectile:{floorId:'f',from:{x:0,y:0},to:{x:60,y:0}},targets:[hit]};
 runInNewContext('(()=>{'+impactHandler+'})()',{state:{scene:{id:'s'},tokens},confirmedCombatMoves:moves,actionVisualGate:gate,
  msg,movementImpactTime,actionImpacts:effects,actionPresentation:{generation:1},performance:{now:()=>0},dirty:false});
 let shown=0;gate.defer('auto',()=>shown++);
 moves.clear();gate.advanceMovement(200,tokens,new Map(),moves,'f');
 assert.equal(shown,0);assert.equal(effects.entries.length,1);
 gate.advanceMovement(260,tokens,new Map(),moves,'f');
 assert.equal(shown,1);assert.equal(effects.entries.length,2);assert.equal(effects.entries[1].contact.x,60);
});
test('revoking a path releases state but never paints an obsolete contact',()=>{
 const gate=new ActionVisualGate(),v={x:0,y:0},visuals=new Map([['b',v]]);
 queueRemoteTokenPosition(v,tokens.b,{stream:3,index:1,time:0},0);
 let applied=0;
 gate.atMovement('stop',{stream:3,index:1,progress:1,tokenId:'b',floorId:'f'},v.remotePositions,null,()=>assert.fail('stale hit'));
 gate.defer('stop',()=>applied++);
 visuals.clear();
 gate.advanceMovement(50,tokens,visuals,new Map(),'f');
 assert.equal(applied,1);assert.equal(gate.movement.size,0);
 gate.atMovement('stop',{},null,null,()=>assert.fail('duplicate'));assert.equal(gate.movement.size,0);
});
test('overlapping damage flashes at the moving target, expires and deduplicates',()=>{
 const effects=new ActionImpacts();
 assert.equal(impactLabel(hit.changes[0]),'−2 Здоровье');
 assert.equal(effects.add(hit,tokens,0),true);
 assert.equal(effects.timeUntilHit('hit',0),260);assert.equal(effects.remaining('hit',0),1610);assert.equal(effects.remaining('other',0),0);
 assert.equal(effects.add(hit,tokens,0),false);
 effects.add({...hit,executionId:'tick',actorId:''},tokens,260);
 effects.update(350);
 const rings=[],labels=[],pose={x:70,y:42};
 const ctx={save(){},restore(){},setTransform(){},beginPath(){},stroke(){},arc(x,y){rings.push([x,y]);},strokeText(){},fillText(text){labels.push(text);}};
 effects.draw({ctx,camera:{x:0,y:0,scale:1},viewport:{w:400,h:100},dpr:1,tokens:{...tokens,b:{...tokens.b,size:20}},
  visuals:new Map([['b',pose]]),floorId:'f',now:350});
 assert.deepEqual(rings,[[70,42],[70,42]]);
 assert.deepEqual(labels,['−2 Здоровье','−2 Здоровье']);
 assert.deepEqual(pose,{x:70,y:42});
 effects.update(1681);assert.equal(effects.active,false);
});
test('gain has a positive label and no projectile for unloaded actor',()=>{
 const effects=new ActionImpacts(),gain={...hit,executionId:'gain',changes:[{name:'Сила',delta:'2',negative:false}]};
 assert.equal(impactLabel(gain.changes[0]),'+2 Сила');
 effects.add(gain,{b:tokens.b},0);assert.equal(effects.entries[0].flight,0);assert.equal(effects.entries[0].positive,true);
 effects.update(400);assert.equal(effects.active,true);effects.clear();assert.equal(effects.active,false);
});
test('effects and deduplication are bounded even during bursts',()=>{
 const effects=new ActionImpacts();for(let i=0;i<200;i++)effects.add({...hit,executionId:String(i)},tokens,0);
 assert.equal(effects.entries.length,32);assert.equal(effects.seen.size,128);
 assert.equal(effects.add({...hit,executionId:'absent',targetId:'invisible'},tokens,0),false);
});
test('one committed action animates multiple recipients without duplicate delivery',()=>{
 const effects=new ActionImpacts();
 const extra={c:{id:'c',characterInstanceId:'another',floorId:'f',x:120,y:0}};
 const batch=[hit,{...hit,targetId:'another'}];
 assert.equal(effects.addBatch(batch,{...tokens,...extra},0),true);
 assert.equal(effects.entries.length,2);
 assert.equal(effects.addBatch(batch,{...tokens,...extra},10),false);
 assert.equal(effects.entries.length,2);
});

test('movement impact is synchronized to the confirmed prefix, not its endpoint',()=>{
 const effects=new ActionImpacts(), now=100, hitAt=movementImpactTime({progress:.5},{start:100,duration:800},now);
 assert.equal(hitAt,500);assert.equal(movementImpactTime({progress:.5},null,now),now);
 assert.equal(effects.add({...hit,hitAt},tokens,now),true);
 assert.equal(effects.timeUntilHit('hit',now),400);
 effects.update(490);assert.equal(effects.timeUntilHit('hit',490),10);
 effects.update(550);assert.equal(effects.timeUntilHit('hit',550),0);
 assert.equal(effects.add({...hit,hitAt},tokens,550),false);
});

test('a miss clears either side of the token and gives the shooter a short recoil',()=>{
 const projectile={floorId:'f',actorTokenId:'a',from:{x:10,y:15},to:{x:90,y:75},targetRadius:12,miss:true};
 const sides=new Set();
 for(const id of ['shot1','shot2']){
  const effects=new ActionImpacts(),other=new ActionImpacts();
  assert.ok(effects.addProjectile(id,projectile,0));
  assert.ok(other.addProjectile(id,projectile,120));
  const {to}=effects.entries[0].projectile;
  assert.deepEqual(to,other.entries[0].projectile.to);
  const dx=to.x-10,dy=to.y-15,offset=(80*dy-60*dx)/Math.hypot(dx,dy);
  sides.add(Math.sign(offset));
  assert.ok(Math.abs(offset)>12&&Math.abs(offset)<18);
  assert.ok((80*dx+60*dy)/100>112);
  effects.update(16);
  assert.ok(effects.offsets.get('a').x<0);
  assert.equal(effects.offsets.has('b'),false);
  effects.update(200);
  assert.equal(effects.offsets.size,0);
  assert.ok(effects.active);
  effects.update(360);
  assert.equal(effects.remaining(id,360),1350);
  effects.update(1710);
  assert.equal(effects.active,false);
 }
 assert.equal(sides.size,2);
 assert.deepEqual(projectile.to,{x:90,y:75});
});

test('a long-range miss stays bright at the target, then fades beyond it',()=>{
 const effects=new ActionImpacts(),points=[];
 effects.addProjectile('long',{floorId:'f',from:{x:0,y:0},to:{x:1000,y:0},targetRadius:12,miss:true},0);
 const ctx={save(){},restore(){},setTransform(){},beginPath(){},moveTo(){},lineTo(){},stroke(){},fill(){},
  createRadialGradient(){return {addColorStop(){}};},arc(x,y){points.push({x,y,alpha:this.globalAlpha});}};
 const options={ctx,camera:{x:0,y:0,scale:1},dpr:1,floorId:'f'};
 for(const now of [347,354])effects.draw({...options,now});
 assert.ok(Math.abs(points[0].x-1000)<2&&Math.abs(points[0].y)>12);
 assert.equal(points[0].alpha,1);
 assert.ok(points[1].x>1000&&points[1].alpha>0&&points[1].alpha<1);
 effects.draw({...options,now:355,resourceVisible:x=>x<=1000});
 assert.equal(points.length,2);
});

test('miss and failure labels follow the same position, style and fading as damage',()=>{
 const labels=[],effects=new ActionImpacts();
 const ctx={save(){},restore(){},setTransform(){},beginPath(){},arc(){},stroke(){},strokeText(){},
  fillText(label,x,y){labels.push([label,x,y,this.fillStyle,this.font,this.globalAlpha]);}};
 const options={ctx,camera:{x:0,y:0,scale:1},viewport:{w:600,h:400},dpr:1,
  tokens:{b:{...tokens.b,size:24}},visuals:new Map([['b',{x:220,y:155}]]),floorId:'f'};
 const shot={floorId:'f',actorTokenId:'a',from:{x:10,y:15},to:{x:200,y:150},miss:true};
 effects.addProjectile('wide',{...shot,targetTokenId:'b'},0);
 effects.addFailure('parry',{floorId:'f',actorTokenId:'b'},360);
 effects.add(hit,options.tokens,360);
 effects.draw({...options,now:460,visible:()=>false});
 assert.equal(labels.length,0);
 for(const now of [460,1460]){
  labels.length=0;
  effects.draw({...options,now});
  assert.deepEqual(labels.map(([name])=>name),['промах','провал','−2 Здоровье']);
  assert.deepEqual(labels[0].slice(1),labels[2].slice(1));
  assert.deepEqual(labels[1].slice(1),labels[2].slice(1));
  assert.equal(labels[0][1],232.8);
  assert.ok(labels[0][2]<155);
 }
 effects.clear();labels.length=0;
 effects.addProjectile('point',shot,0);
 effects.draw({...options,now:360,resourceVisible:()=>false});
 assert.equal(labels.length,0);
 effects.draw({...options,now:360});
 assert.deepEqual(labels[0].slice(0,3),['промах',208,132]);
});

test('a resource spent on failure has its own row above the outcome',()=>{
 const labels=[],effects=new ActionImpacts();
 effects.addFailure('parry',{floorId:'f',actorTokenId:'a'},0);
 effects.add({...hit,executionId:'parry',targetId:'attacker',changes:[{name:'Энергия',delta:'-1',negative:true}]},tokens,0);
 const ctx={save(){},restore(){},setTransform(){},beginPath(){},arc(){},stroke(){},strokeText(){},fillText(label,x,y){labels.push([label,y]);}};
 effects.draw({ctx,camera:{x:0,y:0,scale:1},viewport:{w:400,h:200},dpr:1,
  tokens:{a:{...tokens.a,size:20,y:150}},visuals:new Map(),floorId:'f',now:0});
 assert.deepEqual(labels,[['провал',122],['−1 Энергия',99]]);
});

test('an announced failed attack with no stat changes shows one wave at the attacker',t=>{
 const actionImpacts=new ActionImpacts(),impactGate=new ActionVisualGate(),rings=[],labels=[];
 t.after(()=>impactGate.clear());
 const msg={type:'actionImpactBatch',sceneId:'s',executionId:'parried',hasMessage:true,failedAttack:{floorId:'f',actorTokenId:'a'},targets:[]};
 const context={state:{scene:{id:'s'},tokens},dirty:false,performance:{now:()=>100},actionImpacts,impactGate,actionPresentation:{generation:0},msg};
 for(let i=0;i<2;i++)runInNewContext('(()=>{'+impactHandler+'})()',context);
 assert.equal(actionImpacts.active,false);
 impactGate.presentNow('parried');
 assert.equal(actionImpacts.entries.length,1);
 assert.equal(actionImpacts.timeUntilHit('parried',100),0);
 assert.equal(actionImpacts.remaining('parried',100),1350);
 const pose={x:22,y:35};
 const options={viewport:{w:400,h:200},ctx:{save(){},restore(){},setTransform(){},beginPath(){},stroke(){},strokeText(){},fillText(label){labels.push(label);},arc(x,y,r){rings.push({x,y,r,alpha:this.globalAlpha});}},
  camera:{x:0,y:0,scale:1},dpr:1,tokens:{a:{...tokens.a,size:20}},visuals:new Map([['a',pose]]),floorId:'f'};
 actionImpacts.update(116);
 assert.ok(actionImpacts.offsets.get('a').x>0);
 actionImpacts.draw({...options,now:116,visible:()=>false});
 assert.equal(rings.length,0);
 actionImpacts.draw({...options,now:116});
 actionImpacts.update(320);
 actionImpacts.draw({...options,now:320});
 assert.deepEqual(rings.map(({x,y})=>({x,y})),[pose,pose]);
 assert.ok(rings[1].r>rings[0].r&&rings[1].alpha<rings[0].alpha);
 assert.equal(actionImpacts.offsets.size,0);
 actionImpacts.update(520);
 actionImpacts.draw({...options,now:520});
 assert.equal(rings.length,2);
 assert.deepEqual(labels,['провал','провал','провал']);
 actionImpacts.update(1450);
 assert.equal(actionImpacts.active,false);
});

test('a prepared shot plays once above opaque fog from its confirmed positions',t=>{
 const effects=new ActionImpacts(),projectile={floorId:'f',from:{x:10,y:15},to:{x:70,y:15}};
 const now=100;
 assert.equal(effects.addProjectile('miss',projectile,now,now),true);
 assert.equal(effects.addProjectile('miss',projectile,now,now),false);
 assert.equal(effects.timeUntilHit('miss',now),260);
 const points=[];
 const foregroundCtx={setTransform(){},save(){},restore(){},clearRect(){},
  createRadialGradient(){return {addColorStop(){}};},beginPath(){},moveTo(){},lineTo(){},stroke(){},fill(){},
  arc(x,y){points.push({x,y});}
 };
 const overlay={append(canvas){this.canvas=canvas;canvas.parentNode=this;}};
 const document=globalThis.document;
 globalThis.document={createElement:()=>({style:{},getContext:()=>foregroundCtx,remove(){delete this.parentNode.canvas;}})};
 t.after(()=>{globalThis.document=document;});
 const options={camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},dpr:1,tokens:{},visuals:new Map(),floorId:'f',visible:p=>p.x<=40};
 effects.drawForeground({...options,now:230},overlay);
 assert.deepEqual(points,[{x:40,y:15}]);
 assert.equal(overlay.canvas,effects.foreground);
 effects.drawForeground({...options,now:300},overlay);
 assert.equal(points.length,1);
 effects.update(360);
 effects.drawForeground({...options,now:360},overlay);
 assert.equal(effects.active,false);
 assert.equal(overlay.canvas,undefined);
});

test('an announced reaction at a movement stop waits for its roll and then for the hit effect',async t=>{
 const actionImpacts=new ActionImpacts(),impactGate=new ActionVisualGate(),actionVisualGate=new ActionVisualGate();
 t.after(()=>{impactGate.clear();actionVisualGate.clear();});
 let now=100;
 const delays=[];
 const context={
  state:{scene:{id:'scene'},tokens},dirty:false,performance:{now:()=>now},actionImpacts,impactGate,actionVisualGate,
  areaBursts:{remaining:()=>0},movementImpactTime,confirmedCombatMoves:new Map([['b',{start:100,duration:500}]]),
  actionPresentation:{generation:0,wait:async()=>true,delay:ms=>new Promise(resolve=>delays.push({ms,resolve}))},
  msg:{type:'actionImpactBatch',sceneId:'scene',executionId:'counter',hasRoll:true,movement:{tokenId:'b',floorId:'f',progress:.5},
   projectile:{floorId:'f',actorTokenId:'a',targetTokenId:'b',from:{x:0,y:0},to:{x:60,y:0}},targets:[{...hit,actorId:undefined}]}
 };
 runInNewContext(`(msg=>{${impactHandler}})(msg)`,context);
 assert.equal(actionImpacts.active,false);
 now=600;
 const beforeMessage=runInNewContext(`({${presentationCallback}}).onBeforeActionPresented`,context);
 let mayShow=false;
 const complete=beforeMessage('counter').then(ready=>{mayShow=ready;});
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(actionImpacts.timeUntilHit('counter',now),260);
 actionImpacts.update(now+16);
 assert.deepEqual([...actionImpacts.offsets.keys()],['a']);
 assert.equal(mayShow,false);
 const flight=delays.shift();
 assert.equal(flight.ms,260);
 now+=flight.ms;flight.resolve(true);
 actionImpacts.update(now+16);
 assert.deepEqual([...actionImpacts.offsets.keys()],['b']);
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(mayShow,false);
 const impact=delays.shift();
 assert.equal(impact.ms,1350);
 now+=impact.ms;impact.resolve(true);
 await complete;
 assert.equal(mayShow,true);
});

test('the response follows the first shot and both effects finish before the messages',async t=>{
 const actionImpacts=new ActionImpacts(),impactGate=new ActionVisualGate(),actionVisualGate=new ActionVisualGate();
 t.after(()=>{impactGate.clear();actionVisualGate.clear();});
 const delays=[];
 let now=100;
 const context={state:{scene:{id:'scene'},tokens},dirty:false,performance:{now:()=>now},actionImpacts,impactGate,actionVisualGate,
  areaBursts:{remaining:()=>0},movementImpactTime,confirmedCombatMoves:new Map([['b',{start:100,duration:800}]]),
  actionPresentation:{generation:0,wait:async()=>true,delay:ms=>new Promise(resolve=>delays.push({ms,resolve}))}
 };
 const to={x:60,y:0},from={x:0,y:0};
 const packet={type:'actionImpactBatch',sceneId:'scene',hasRoll:true,movement:{tokenId:'b',floorId:'f',progress:.8}};
 for(const msg of [
  {...packet,executionId:'counter',projectile:{floorId:'f',from:to,to:from},targets:[]},
  {...packet,executionId:'attack',projectile:{floorId:'f',from,to},targets:[{...hit,actorId:undefined}]}
 ]){
  context.msg=msg;
  runInNewContext(`(msg=>{${impactHandler}})(msg)`,context);
 }
 assert.equal(actionImpacts.active,false);
 const beforeMessage=runInNewContext(`({${presentationCallback}}).onBeforeActionPresented`,context);
 let completed=false;
 const finish=beforeMessage(['attack','counter']).then(ready=>{completed=ready;});
 await new Promise(resolve=>setImmediate(resolve));
 assert.deepEqual(actionImpacts.entries.filter(entry=>entry.projectile).map(entry=>[entry.executionId,entry.start]),[['attack',100],['counter',460]]);
 assert.deepEqual(delays.map(delay=>delay.ms),[260,620]);
 const [attackFlight,responseFlight]=delays.splice(0);
 now=360;
 attackFlight.resolve(true);
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(completed,false);
 now=720;
 responseFlight.resolve(true);
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(completed,false);
 const damage=delays.shift();
 assert.equal(damage.ms,1350);
 now=360+damage.ms;damage.resolve(true);
 await finish;
 assert.equal(completed,true);
});
