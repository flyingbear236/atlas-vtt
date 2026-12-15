import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionVisualGate,ObjectReactionGate,ActionPresentationReady,receiveCharacterDisplay,visualCombatStatus,receiveCombatHud,movementDisplay} from './action-visual-gate.js';
import {rememberRealtimeMovementBlock,tokenMovementError} from '../combat/combat-ui.js';
const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));

test('projection blocks control immediately and displays death on the accepted prefix only',()=>{
 const gate=new ActionVisualGate(),seq=new Map(),death={combatStatus:{label:'Dead',block:true},resources:{hp:0}};
 const actor={id:'a',floorId:'f',characterInstanceId:'c'},tokens={a:actor};
 const state={scene:{id:'s'},characterDisplays:{c:movementDisplay({resources:{hp:12}},death)}};
 const track={samples:[{x:0,y:0,time:0},{stream:2,index:1,x:30,y:0,time:60}],cursor:0};
 const visuals=new Map([['a',{remotePositions:track}]]);
 gate.atMovement('stop',{stream:2,index:1,progress:1,tokenId:'a',floorId:'f'},track,null,()=>{});
 const update=(executionId,display)=>receiveCharacterDisplay(()=>state,seq,gate,{executionId,display,characterId:'c',sceneId:'s'},()=>{},()=>{});
 update('stop',death);
 gate.advanceMovement(40,tokens,visuals,new Map(),'f');
 assert.equal(tokenMovementError(state,actor),'Dead');assert.equal(visualCombatStatus(state.characterDisplays.c),null);
 assert.equal(state.characterDisplays.c.resources.hp,12);
 track.cursor=60;gate.advanceMovement(100,tokens,visuals,new Map(),'f');
 assert.equal(state.characterDisplays.c.resources.hp,0);assert.equal(visualCombatStatus(state.characterDisplays.c).block,true);
 update('',{resources:{hp:5}});assert.equal(tokenMovementError(state,actor),'');
});

test('action damage stays hidden until its result or message is shown',async()=>{
  const gate=new ActionVisualGate({fallbackMs:100,afterPresentationMs:5});
  const changes=[];
  assert.equal(gate.defer('attack',()=>changes.push('HP reduced')),true);
  await sleep(15);assert.deepEqual(changes,[]);
  gate.present('attack');await sleep(20);
  assert.deepEqual(changes,['HP reduced']);gate.clear();
});
test('presentation can precede projected resource updates',async()=>{
  const gate=new ActionVisualGate({fallbackMs:100,afterPresentationMs:5});
  gate.present('attack');
  let applied=0;gate.defer('attack',()=>applied++);
  await sleep(20);assert.equal(applied,1);gate.clear();
});
test('missing result cannot hold resource values indefinitely',async()=>{
  const gate=new ActionVisualGate({fallbackMs:10,afterPresentationMs:2});
  let applied=0;gate.defer('attack',()=>applied++);
  await sleep(30);assert.equal(applied,1);gate.clear();
});
test('scene switch discards deferred visuals',async()=>{
  const gate=new ActionVisualGate({fallbackMs:15,afterPresentationMs:2});
  let applied=0;gate.defer('attack',()=>applied++);gate.clear();
  await sleep(25);assert.equal(applied,0);
});

test('cancel after presentation removes pending delayed update',async()=>{
  const gate=new ActionVisualGate({fallbackMs:50,afterPresentationMs:15});
  gate.present('attack');let applied=0;gate.defer('attack',()=>applied++);gate.clear();
  await sleep(30);assert.equal(applied,0);
});

 test('object reaction waits for real result presentation, even if receipt comes first',async()=>{
 const gate=new ObjectReactionGate({afterPresentationMs:5,expiryMs:1000});const seen=[];gate.defer('a',()=>seen.push('art'));await sleep(20);assert.deepEqual(seen,[]);gate.present('a');await sleep(20);assert.deepEqual(seen,['art']);gate.defer('a',()=>seen.push('duplicate'));await sleep(20);assert.deepEqual(seen,['art']);gate.clear();
 });
 test('object reaction receipt can follow the result',async()=>{
 const gate=new ObjectReactionGate({afterPresentationMs:5,expiryMs:1000});gate.present('a');let seen=0;gate.defer('a',()=>seen++);await sleep(20);assert.equal(seen,1);gate.clear();
 });
 test('expired or cancelled object reaction never reveals the image',async()=>{
 const gate=new ObjectReactionGate({afterPresentationMs:5,expiryMs:20});let seen=0;gate.defer('a',()=>seen++);await sleep(40);gate.present('a');await sleep(20);assert.equal(seen,0);gate.defer('b',()=>seen++);gate.present('b');gate.clear();await sleep(20);assert.equal(seen,0);
 });


test('queued action projections wait beyond the usual fallback and release together',async()=>{
 const gate=new ActionVisualGate({fallbackMs:10,afterPresentationMs:0});const applied=[];
 gate.hold('a');gate.defer('a',()=>applied.push('hp'));await sleep(25);assert.deepEqual(applied,[]);
 gate.presentNow('a');assert.deepEqual(applied,['hp']);gate.clear();
});
test('visuals and object reactions survive a queue of long rolls',t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const visual=new ActionVisualGate({holdMs:83700}),reaction=new ObjectReactionGate({expiryMs:83700});
 const applied=[];
 visual.defer('projection-first',()=>applied.push('first'));
 visual.hold('projection-first');
 visual.hold('hold-first');
 visual.defer('hold-first',()=>applied.push('second'));
 reaction.defer('hold-first',()=>applied.push('reaction'));
 t.mock.timers.tick(65000);assert.deepEqual(applied,[]);
 visual.presentNow('projection-first');visual.presentNow('hold-first');reaction.present('hold-first');
 t.mock.timers.tick(900);assert.deepEqual(applied,['first','second','reaction']);
 visual.clear();reaction.clear();
});
test('the presentation marker waits for projections and a context change cancels pending visual work',async()=>{
 const ready=new ActionPresentationReady({fallbackMs:100});let finished=false;
 const wait=ready.wait('a').then(result=>{finished=result;});await Promise.resolve();assert.equal(finished,false);
 ready.ready('a');await wait;assert.equal(finished,true);assert.equal(await ready.wait('a'),true);
 const other=ready.wait('b'),delay=ready.delay(100);ready.clear();assert.equal(await other,false);assert.equal(await delay,false);
});


test('death and healing change token visuals at impact, but authority is immediate',()=>{
 const gate=new ActionVisualGate(),seq=new Map(),state={scene:{id:'s'},characterDisplays:{hero:{resources:{hp:12}}}};
 const death={label:'Dead',color:'#808080',block:true};let checks=0,frames=0;
 const send=(id,display)=>receiveCharacterDisplay(()=>state,seq,gate,{sceneId:'s',characterId:'hero',executionId:id,display},()=>checks++,()=>frames++);
 send('shot',{resources:{hp:0},combatStatus:death});
 assert.equal(state.characterDisplays.hero.combatStatus,death);assert.equal(visualCombatStatus(state.characterDisplays.hero),null);assert.equal(state.characterDisplays.hero.resources.hp,12);
 send('heal',{resources:{hp:12}});assert.equal(state.characterDisplays.hero.combatStatus,undefined);
 gate.presentNow('shot');assert.equal(visualCombatStatus(state.characterDisplays.hero),death);assert.equal(state.characterDisplays.hero.combatStatus,undefined);assert.equal(state.characterDisplays.hero.resources.hp,0);
 gate.presentNow('heal');assert.equal(visualCombatStatus(state.characterDisplays.hero),null);assert.equal(state.characterDisplays.hero.resources.hp,12);assert.equal(checks,2);assert.equal(frames,2);gate.clear();
});

test('a newer projection or a full snapshot cannot be overwritten by a delayed token state',()=>{
 const gate=new ActionVisualGate(),seq=new Map(),state={scene:{id:'s'},characterDisplays:{}};
 const send=(id,label)=>receiveCharacterDisplay(()=>state,seq,gate,{sceneId:'s',characterId:'hero',executionId:id,display:{combatStatus:{label}}},()=>{},()=>{});
 send('old','Old');send('new','New');gate.presentNow('new');gate.presentNow('old');assert.equal(visualCombatStatus(state.characterDisplays.hero).label,'New');
 send('pending','Pending');seq.clear();state.characterDisplays={hero:{combatStatus:{label:'Snapshot'}}};gate.presentNow('pending');assert.equal(visualCombatStatus(state.characterDisplays.hero).label,'Snapshot');gate.clear();
});

test('a late visual frame cannot clear a movement rejection, but the next authoritative update can',()=>{
 const gate=new ActionVisualGate(),seq=new Map(),state={scene:{id:'s'},characterDisplays:{}},token={characterInstanceId:'hero'};
 const send=(executionId,display)=>receiveCharacterDisplay(()=>state,seq,gate,{sceneId:'s',characterId:'hero',executionId,display},()=>{},()=>{});
 send('older-frame',{resources:{hp:12}});
 rememberRealtimeMovementBlock(state,token);
 gate.presentNow('older-frame');
 assert.equal(tokenMovementError(state,token),'Персонаж не может двигаться');
 send('recovery',{resources:{hp:4}});
 assert.equal(tokenMovementError(state,token),'');
 gate.clear();
});


test('HUD status follows impact, but turn authorization and a newer turn are immediate',()=>{
 const gate=new ActionVisualGate(),seq={received:0,applied:0},state={scene:{id:'s'},initiative:{inCombat:true,active:'a',round:1,turnId:'one'},combatHud:{canEnd:true,resources:[{hp:10}]}},death={label:'Dead',block:true};
 const send=(id,hud)=>receiveCombatHud(()=>state,seq,gate,{sceneId:'s',active:'a',round:1,turnId:'one',executionId:id,combatHud:hud},()=>{});
 send('shot',{canEnd:true,status:death,resources:[{hp:0}]});assert.equal(state.combatHud.status,undefined);assert.equal(state.combatHud.resources[0].hp,10);
 gate.presentNow('shot');assert.equal(state.combatHud.status,death);assert.equal(state.combatHud.resources[0].hp,0);
 send('heal',{canEnd:false,resources:[{hp:10}]});assert.equal(state.combatHud.canEnd,false);assert.equal(state.combatHud.status,death);
 state.initiative.turnId='two';seq.applied=++seq.received;state.combatHud={canEnd:true,resources:[{hp:20}]};gate.presentNow('heal');assert.equal(state.combatHud.resources[0].hp,20);assert.equal(state.combatHud.canEnd,true);gate.clear();
});
