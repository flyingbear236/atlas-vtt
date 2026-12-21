import assert from 'node:assert/strict';
import {test} from 'node:test';
import {NPCDiagnostics,activitySummary,concerns,intervalStats,reportText} from './npc-diagnostics.js';
import {NPCRecording} from '../diagnostics/npc-recording.js';

test('panic uses the ordinary walking and waiting counters',()=>{
 const activity=activitySummary({config:{actors:{a:{enabled:true},b:{enabled:true}}},
  statuses:{a:{activity:'Побег'},b:{activity:'Ожидание после испуга'}}});
 assert.equal(activity.walking,1);
 assert.equal(activity.waiting,1);
});

test('one recorder combines live intervals, FOV probes and acknowledgements after closing the panel',t=>{
 const state={scene:{id:'s'},previewRevision:3};
 const sent=[];
 const manager={allowed:()=>true,admin:{config:{},statuses:{}},context:'f',key:()=>'f',floor:()=>'f',
  getState:()=>state,resources:()=>sample(1).client,transmit:()=>assert.fail('duplicate poll')};
 const monitor=new NPCDiagnostics(manager);
 const mount={querySelector:()=>({})};
 const fov={lastRTT:12,recording:true,started:new Date().toISOString(),report:()=>'FOV report'};
 globalThis.document={hidden:false};
 t.after(()=>{delete globalThis.document;});
 const recorder=new NPCRecording({mount,monitor,fov,send:cmd=>sent.push(cmd),scene:()=>'s'});
 recorder.request();
 assert.equal(sent[0].previewRevision,3);
 recorder.receive({type:'npcRecording',phase:'started'},0);
 monitor.poll();
 recorder.wire.sent({type:'diagnosticPing',diagnosticNonce:1},2);
 assert.equal(recorder.receive({type:'diagnosticPong',diagnosticNonce:1},14),false);
 recorder.wire.sent({type:'areaCreate',client:'c',seq:7},15);
 recorder.receive({type:'ack',client:'c',seq:7},20);
 recorder.wire.sent({type:'final',client:'c',seq:8},25);
 recorder.receive({type:'ack',client:'c',seq:8,error:'Secret Tavern',errorCode:'blocked'},30);
 for(const n of [1,2,3,4]){
  document.hidden=n===2;
  recorder.receive({type:'npcRecording',phase:n===4?'stopped':'sample',
   report:{elapsedSeconds:n*2,diagnostics:{...sample(n),sceneId:'s',floorId:'f'}}},n*2000);
 }
 assert.equal(monitor.rows.length,1);
 assert.equal(recorder.report.lastError,'blocked');
 assert.doesNotMatch(JSON.stringify(recorder.report),/Secret Tavern/);
 assert.equal(recorder.report.pongs,1);
 assert.equal(recorder.report.areaAccepted,1);
 assert.equal(recorder.savedFov,'FOV report');
 assert.match(recorder.intervals,/cpuCores/);
 assert.equal(monitor.active,false);
});

function sample(n){
 return {
  at:2000*n,tokens:100,clients:3,speed:2,routes:10,scheduled:2,zones:3,cores:4,
  activity:activitySummary({config:{actors:{secret:{enabled:true},b:{enabled:true},off:{enabled:false}}},
   statuses:{secret:{activity:'В пути · Secret Tavern'},b:{stop:'повтор позже'}}}),
  work:{Searches:n*4,Decisions:n*2,Retries:n,EdgeChecks:n*200,GraphBuilds:0,AuraPairs:0,SightSchedules:n,PlanMessages:n*3,PlanEntries:n*2},
  nav:{Trips:3*n,TripLegs:12*n,FarLinks:5*n,RetainedTurns:n,BusyLegs:2*n,PacketBytes:4096*n,Direct:n,Blocked:n,Widenings:n,CacheHits:n*20,SearchUS:8000*n,LongestUS:3000,BudgetStops:n,Events:n*15,LateEvents:0},
  cpu:3*n,heap:1048576,alloc:2097152*n,gc:n,edges:20,nodes:12,
  wsIn:1024*n,wsOut:8192*n,npcOut:2048*n,queued:0,rtt:14,db:null,
  client:{playing:1,tileBytes:0,images:1048576,disk:null,diskReads:0,diskWrites:0}
 };
}

test('diagnostic report separates traffic, CPU, timing and unavailable data without exporting names',()=>{
 const r=intervalStats(sample(1),sample(2),[16,61,17,15],12,1);
 assert.equal(r.trips,3);assert.equal(r.legsPerTrip,4);
 assert.equal(r.farLinks,5);assert.equal(r.retainedTurns,1);assert.equal(r.busyLegs,2);
 assert.equal(r.cpuCores,1.5);
 assert.equal(r.downKBps,4);assert.equal(r.upKBps,.5);assert.equal(r.npcKBps,1);assert.equal(r.sceneNpcKBps,2);
 assert.equal(r.allocMBps,1);assert.equal(r.jsMB,null);assert.equal(r.dbMS,null);
 assert.equal(r.meanSearchMS,2);assert.equal(r.maxFrameMS,61);assert.equal(r.slow,1);
 assert.equal(r.walking,1);assert.equal(r.retry,1);assert.equal(r.enabled,2);
 assert.ok(concerns(r).some(x=>x.includes('бюджет')));
 const txt=reportText([r]);
 assert.doesNotMatch(txt,/secret|NaN|undefined|Infinity/i);
 assert.match(txt,/Без паузы/);assert.match(txt,/NA/);assert.match(txt,/cpuCores/);
});

test('idle intervals, SQLite deltas and reconnects',()=>{
 const a=sample(1),b=sample(1);b.at+=2000;
 a.db={commits:2,bytes:1024,commitUS:4000,waitUS:1000,errors:0,pending:0};
 b.db={commits:4,bytes:5120,commitUS:15000,waitUS:3000,errors:0,pending:1};
 b.cpu=-1;
 const r=intervalStats(a,b,[],0,0);
 assert.equal(r.meanSearchMS,null);assert.equal(r.rafHz,null);assert.equal(r.cpuCores,null);
 assert.equal(r.writeKBps,2);assert.equal(r.dbMS,11);assert.equal(r.dbWaitMS,2);assert.equal(r.dbQueue,1);
 assert.deepEqual(concerns(r),[]);
 b.wsOut=0;assert.equal(intervalStats(a,b,[],0,0),null);
});

test('ignores stale replies and bounds frame samples while waiting for server',()=>{
 const d=new NPCDiagnostics({});
 d.visible=true;d.clearIntervalData();d.pending={nonce:2};
 d.receive({diagnosticNonce:1},0);
 assert.equal(d.pending.nonce,2);
 for(let i=0;i<5000;i++)d.frame(i,true,1);
 assert.equal(d.frames.length,4096);
 d.frame(5100,false,0);assert.equal(d.last,null);
});

test('a stall straddling a server reply survives export, minimize and reopen on the same floor',t=>{
 class Element{
  classList={toggle(){}};
  append(){}
  replaceChildren(){}
  setAttribute(){}
  querySelector(){return new Element();}
  remove(){}
 }
 const state={scene:{id:'s'}},admin={config:{},statuses:{}};
 const m={allowed:()=>true,admin,context:'f',key:()=>m.context,floor:()=>m.context,
  panel:new Element(),stage:new Element(),changed(){},refresh(){},
  getState:()=>state,resources:()=>sample(1).client,transmit:()=>true};
 globalThis.document={createElement:()=>new Element(),addEventListener(){},removeEventListener(){}};
 const d=new NPCDiagnostics(m);
 t.after(()=>{d.close();delete globalThis.document;});
 function receive(n){
  d.pending={nonce:n,at:0};
  const msg={...sample(n),floorId:m.floor(),sceneId:'s',diagnosticNonce:n,areas:1};
  msg.nav.AreaReplans=3*n;
  d.receive(msg,12);
 }
 d.open();
 d.setCompact(true);
 assert.ok(m.panel.hidden);
 d.frame(25,true,1);
 receive(1);
 d.frame(2025,true,1);
 assert.match(reportText(d.rows,d.events),/Пауза между кадрами · 2000/);
 d.dispatch('secret',120);
 receive(2);
 assert.equal(d.rows[0].maxFrameMS,2000);
 assert.equal(d.rows[0].areaReplans,3);
 assert.equal(d.rows[0].maxDispatchMS,120);
 d.close();
 assert.equal(m.panel.hidden,false);
 d.open();
 const text=reportText(d.rows,d.events);
 assert.match(text,/Пауза между кадрами · 2000/);
 assert.doesNotMatch(text,/secret|NaN|undefined|Infinity/i);
 assert.equal(d.rows.length,1);
 d.close();
 m.context='new floor';d.open();
 assert.equal(d.rows.length,0);
 assert.doesNotMatch(reportText(d.rows,d.events),/Пауза между кадрами/);
});

test('timeouts keep the frame sequence, hidden tabs break it, local event history stays bounded',()=>{
 const d=new NPCDiagnostics({});
 d.visible=true;d.clearIntervalData();
 d.frame(0,true,0);
 d.clearIntervalData(false);
 d.frame(6000,true,0);
 d.frame(6100,false,0);
 d.frame(15000,true,0);
 assert.deepEqual(d.frames,[6000]);
 assert.equal(d.events.length,1);
 for(let i=0;i<200;i++)d.dispatch('snapshot',120);
 assert.equal(d.events.length,128);
});
