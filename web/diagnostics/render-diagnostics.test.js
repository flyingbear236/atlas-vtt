import {test} from 'node:test';
import assert from 'node:assert/strict';
import {IncomingDelay,RenderDiagnostics,summarize} from './render-diagnostics.js';
import {Outbox} from '../session/reliability.js';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';

function networkHarness(){
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0'});return nodes.get(key);}};
 const t=clock(),events=[],diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),now:t.now});
 const attach=()=>diag.attach(msg=>events.push([msg,t.now()]),()=>assert.fail('overflow'),item=>events.push([item.message,t.now()]),{...t,random:()=>1});
 return {t,diag,events,attach,nodes};
}
test('independent WS paths, batching, a temporary hold and immediate probes',()=>{
 const {t,diag,events,attach,nodes}=networkHarness(),incoming=attach();
 diag.transmit('move','zero');incoming.push('zero-in',0,1);assert.equal(t.tasks.size,0);
 diag.configure(50,25,100,50,0,100);
 diag.transmit('move','a');incoming.push('patch',0,1);t.advance(10);
 diag.transmit('move','b');diag.transmit('diagnosticPing','probe');
 t.advance(199);assert.deepEqual(events,[['zero',0],['zero-in',0],['probe',10],['patch',75]]);
 t.advance(200);assert.deepEqual(events.slice(-2),[['a',200],['b',200]]);
 nodes.get('[data-out-hold]').onclick();diag.transmit('move','c');t.advance(499);assert.equal(events.length,6);
 t.advance(500);assert.deepEqual(events.at(-1),['c',500]);
 diag.motion({time:120,cursor:20,origin:300,delay:150,jitter:30},60,500);
 const w=diag.currentWindow(500);assert.equal(w.out_delay_ms,100);assert.equal(w.metrics.motion_reserve_ms.mean,100);assert.equal(w.metrics.motion_lag_ms.mean,180);
});
test('disconnect and replacement invalidate both queues without cancelling a new connection',()=>{
 const {t,diag,events,attach}=networkHarness(),old=attach();
 diag.configure(100,0,100,0);diag.transmit('move','old');old.push('old-in',0,1);
 const fresh=attach();diag.transmit('move','new');diag.disconnected(old,1000);t.advance(120);
 assert.deepEqual(events,[['new',100]]);
 diag.transmit('move','stale');diag.disconnected(fresh,1000);t.advance(500);assert.equal(events.length,1);assert.equal(t.tasks.size,0);
});

test('NPC backlog retries the same action or final without reconnecting or consuming a later command',()=>{
 const app=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 for(const position of [false,true]){
  const t=clock(),sent=[],socket={readyState:1},client=position?'drag':'action';
  const storage={getItem:()=>JSON.stringify({client,seq:27,queue:[]}),setItem(){}};
  const box=new Outbox(storage,'k',cmd=>{sent.push(cmd);return true;},()=>{},()=>{});
  const ctx={outbox:position?null:box,positionOutbox:position?box:null,stopped:false,socket,WebSocket:{OPEN:1},
   setTimeout:t.schedule,clearTimeout:t.cancel,npcManager:{report:{visible:false}}};
  const timer=position?'positionCommandTimer':'commandTimer';
  ctx[timer]=t.schedule(()=>assert.fail('stale ACK timer fired'),8000);
  runInNewContext(app.slice(app.indexOf('const deferredCommands='),app.indexOf('function initOutbox(')),ctx);
  const kind=position?'final':'actionExecute',first=box.enqueue(kind,{}),second=box.enqueue(kind,{});
  const msg={client,seq:28,errorCode:'npcBacklog'};
  ctx.deferNPCCommand({...msg,seq:29},socket);
  t.advance(300);assert.deepEqual(sent,[first]);
  ctx.deferNPCCommand(msg,socket);
  t.advance(500);assert.deepEqual(sent,[first,first]);
  ctx.deferNPCCommand(msg,socket);
  t.advance(899);assert.equal(sent.length,2);
  t.advance(900);assert.equal(sent.length,3);
  ctx.deferNPCCommand(msg,socket);
  box.ack(msg);
  t.advance(9000);
  assert.deepEqual(sent,[first,first,first,second]);
  ctx.deferNPCCommand({...msg,seq:29},socket);
  ctx.socket={readyState:1};
  t.advance(10000);assert.equal(sent.length,4);
 }
});
test('a blocked delayed final never leaves the client and other transforms retain sequence numbers',()=>{
 const {t,diag,events,attach}=networkHarness();attach();diag.configure(0,0,100,0);
 let saved=JSON.stringify({client:'x',seq:0,queue:[]});
 const storage={getItem:()=>saved,setItem:(_,s)=>saved=s};
 const box=new Outbox(storage,'k',cmd=>{diag.transmit(cmd.type,String(cmd.seq),cmd);return true;},()=>{},()=>{});
 const first=box.enqueue('final',{token:{id:'a'}});box.enqueue('final',{token:{id:'a'}});box.enqueue('final',{token:{id:'a'},administrativeMove:true});
 diag.outgoing.remove(item=>item.command===first);
 box.cancelPositions(c=>c.token.id==='a',new Set([first]));
 t.advance(150);assert.deepEqual(events,[['3',100]]);assert.equal(box.inflight,true);
 assert.equal(new Outbox(storage,'k').data.queue[0].seq,3);
});

test('one missed final confirmation resends on the open socket and a late ACK cancels further action',()=>{
 const app=readFileSync(new URL('../app.js',import.meta.url),'utf8'),sent=[];
 let closes=0;
 const socket={readyState:1,close(){closes++;}},storage={getItem:()=>JSON.stringify({client:'move',seq:0,queue:[]}),setItem(){}};
 const box=new Outbox(storage,'k',cmd=>{sent.push(cmd);return true;},()=>{},()=>{});
 const ctx={positionOutbox:box,stopped:false,socket,WebSocket:{OPEN:1},diag(){},commandMetadata:()=>({}),npcManager:{report:{visible:false}}};
 runInNewContext(app.slice(app.indexOf('const deferredCommands='),app.indexOf('function initOutbox(')),ctx);
 const first=box.enqueue('final',{}),second=box.enqueue('final',{});
 ctx.awaitCommandAck(first,true,socket);
 assert.deepEqual(sent,[first,first]);
 assert.equal(closes,0);
 box.ack(first);
 ctx.awaitCommandAck(first,true,socket);
 assert.deepEqual(sent,[first,first,second]);
 assert.equal(closes,0);
 ctx.awaitCommandAck(second,true,socket);
 ctx.awaitCommandAck(second,true,socket);
 assert.deepEqual(sent,[first,first,second,second]);
 assert.equal(closes,1);
});

function clock(){let now=0,id=0;const tasks=new Map();return {now:()=>now,schedule(fn,ms){tasks.set(++id,{fn,at:now+ms});return id;},cancel(id){tasks.delete(id);},advance(to){while(true){const next=[...tasks].filter(([,t])=>t.at<=to).sort((a,b)=>a[1].at-b[1].at)[0];if(!next)break;tasks.delete(next[0]);now=next[1].at;next[1].fn();}now=to;},tasks};}

test('delay and jitter keep messages and deltas in wire order',()=>{
 const t=clock(),out=[],random=[1,0,0.5];const queue=new IncomingDelay({...t,random:()=>random.shift(),deliver:(msg,received)=>out.push([msg,received,t.now()]),overflow:()=>assert.fail('overflow')});
 queue.configure(100,50);queue.push('snapshot',0,10);t.advance(10);queue.push('visionPatch 1',10,10);t.advance(20);queue.push('visionPatch 2',20,10);t.advance(149);assert.deepEqual(out,[]);t.advance(150);assert.deepEqual(out,[['snapshot',0,150],['visionPatch 1',10,150],['visionPatch 2',20,150]]);assert.equal(queue.chars,0);assert.equal(t.tasks.size,0);
});
test('disable delay drains backlog before newer messages, and disconnect cancels timers',()=>{
 const t=clock(),out=[];const queue=new IncomingDelay({...t,deliver:msg=>out.push(msg),overflow:()=>assert.fail('overflow')});
 queue.configure(500,0);queue.push(1,0,1);queue.push(2,0,1);t.advance(50);queue.configure(0,0);queue.push(3,50,1);t.advance(50);assert.deepEqual(out,[1,2,3]);queue.push(4,50,1);assert.deepEqual(out,[1,2,3,4]);queue.configure(100,0);queue.push(5,50,1);queue.clear();t.advance(1000);assert.deepEqual(out,[1,2,3,4]);assert.equal(t.tasks.size,0);
});
test('backlog limits trigger reconnect callback instead of applying partial stream',()=>{
 const t=clock(),out=[];let overflow=0;const queue=new IncomingDelay({...t,maxCount:2,maxChars:10,deliver:msg=>out.push(msg),overflow:()=>overflow++});
 queue.configure(1000,0);queue.push(1,0,6);queue.push(2,0,5);assert.equal(overflow,1);assert.equal(queue.queue.length,0);assert.equal(queue.chars,0);t.advance(2000);assert.deepEqual(out,[]);
 queue.push(3,2000,1);queue.push(4,2000,1);queue.push(5,2000,1);assert.equal(overflow,2);assert.equal(t.tasks.size,0);
});
test('quantiles distinguish isolated frame spikes',()=>{assert.equal(summarize([]),null);assert.deepEqual(summarize([...Array(99).fill(16),100]),{n:100,mean:16.84,p50:16,p95:16,p99:16,max:100});});
test('records RTT, FOV receive/application/draw, FPS and artificial delay independently',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0',textContent:''});return nodes.get(key);}};let now=0;const sent=[];const diag=new RenderDiagnostics({mount,send:msg=>{sent.push(msg);return true;},context:()=>({active:true}),now:()=>now});
 diag.startRecording();diag.tick(true);assert.equal(sent[0].type,'diagnosticPing');now=32;diag.pong(sent[0],now);assert.equal(diag.lastRTT,32);
 diag.configure(200,50);const msg={type:'visionPatch',visionDiagnostic:{visionMs:2,buildMs:3,prepareMs:4}};now=100;diag.receive(msg,100,500,0.5);now=300;diag.dispatched(100);now=305;diag.projection(msg,100,5,{});diag.frame(300,true);diag.frame(316,true);now=320;diag.draw(316,4);
 const w=diag.currentWindow(1000);assert.equal(w.raf_fps,2);assert.equal(w.draw_fps,1);assert.equal(w.metrics.rtt_ms.mean,32);assert.equal(w.metrics.ws_receive_to_dispatch_ms.mean,200);assert.equal(w.metrics.fov_receive_to_apply_ms.mean,205);assert.equal(w.metrics.fov_receive_to_draw_end_ms.mean,220);assert.equal(w.metrics.fov_apply_to_draw_end_ms.mean,15);assert.equal(w.metrics.server_last_vision_build_ms.mean,3);assert.equal(w.metrics.raf_gap_ms.p95,16);assert.equal(w.delay_ms,200);assert.equal(w.jitter_ms,50);assert.equal(w.counts.fov_received,1);assert.equal(w.counts.fov_applied,1);
 nodes.get('[data-mark]').onclick();assert.equal(diag.events.at(-1).type,'visual_stutter');diag.reset();assert.equal(diag.windows.length,0);assert.equal(diag.delay,200);assert.equal(diag.currentWindow(1000).metrics.rtt_ms,undefined);
});
test('export contains metrics and markers, not message payloads',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0',textContent:''});return nodes.get(key);}};let now=0;const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({active:true}),now:()=>now});
 const priorScreen=globalThis.screen,priorDpr=globalThis.devicePixelRatio;globalThis.screen={width:1920,height:1080};globalThis.devicePixelRatio=2;
 try{diag.startRecording();now=10;diag.receive({type:'visionPatch',tokens:{secretToken:{name:'SECRET_NAME'}}},10,99,1);nodes.get('[data-mark]').onclick();now=1000;diag.tick(false);const report=diag.report();assert.match(report,/ATLAS RENDER \/ FOV DIAGNOSTICS/);assert.match(report,/visual_stutter/);assert.match(report,/fov_received/);assert.doesNotMatch(report,/SECRET_NAME|secretToken/);}finally{if(priorScreen===undefined)delete globalThis.screen;else globalThis.screen=priorScreen;if(priorDpr===undefined)delete globalThis.devicePixelRatio;else globalThis.devicePixelRatio=priorDpr;}
});


test('recording starts explicitly, preserves stopped report and logs numbered stages',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0',textContent:''});return nodes.get(key);}};let now=0;
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({active:true}),now:()=>now});
 diag.count('before');now=1000;diag.tick(false);assert.equal(diag.windows.length,0);
 nodes.get('[data-record]').onclick();assert.equal(diag.recording,true);assert.equal(diag.start,1000);
 now=1100;nodes.get('[data-stage]').onclick();assert.equal(diag.stage,2);diag.count('inside');now=1500;nodes.get('[data-record]').onclick();
 assert.equal(diag.recording,false);assert.equal(diag.windows.length,1);assert.equal(diag.windows[0].counts.inside,1);assert.equal(diag.windows[0].counts.before,undefined);assert.equal(diag.events.find(e=>e.type==='test_stage').stage,2);
 now=2500;diag.count('after');diag.tick(false);assert.equal(diag.windows.length,1);assert.equal(diag.windows[0].counts.after,undefined);
 nodes.get('[data-record]').onclick();assert.equal(diag.windows.length,0);assert.equal(diag.stage,1);assert.equal(diag.start,2500);
});

test('mask comparison options are validated and gated by live GM permission',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0',textContent:''});return nodes.get(key);}};let allowed=false,changed=0;
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),canCompareMask:()=>allowed,changed:()=>changed++});
 diag.startRecording();diag.configureMask('off',.5);assert.deepEqual(diag.maskOptions(),{mode:'cached',quality:1});assert.equal(changed,0);
 allowed=true;diag.configureMask('off',.5);assert.deepEqual(diag.maskOptions(),{mode:'off',quality:.5});assert.equal(changed,1);assert.equal(diag.events.at(-1).type,'mask_config');
 diag.configureMask('cached',0);assert.equal(changed,1);allowed=false;assert.deepEqual(diag.maskOptions(),{mode:'cached',quality:1});
});

test('camera diagnostics separate pan, zoom, resize, idle and cache rebuild reasons',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0',textContent:''});return nodes.get(key);}};
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),now:()=>0});const view={w:800,h:600};
 assert.equal(diag.cameraFrame(0,true,{x:0,y:0,scale:2},view),false);
 assert.equal(diag.cameraFrame(20,true,{x:3,y:4,scale:2},view),true);diag.draw(20,4,true);
 assert.equal(diag.cameraFrame(40,true,{x:3,y:4,scale:2},view),false);
 assert.equal(diag.cameraFrame(80,true,{x:2,y:3,scale:3},view),true);
 assert.equal(diag.cameraFrame(100,true,{x:20,y:30,scale:3},{w:900,h:600}),false);
 diag.cameraFrame(120,false,{x:20,y:30,scale:3},view);assert.equal(diag.cameraFrame(200,true,{x:20,y:30,scale:3},view),false);
 diag.maskResult({status:'rebuild',reason:'camera',pixels:1000,padded:true},3);diag.maskResult({status:'hit',pixels:1000,padded:true},.1);diag.maskResult({status:'disabled',pixels:0},0);
 const w=diag.currentWindow(1000);assert.equal(w.counts.camera_pan_frames,1);assert.equal(w.counts.camera_zoom_frames,1);assert.equal(w.counts.camera_motion_gap_gt25ms,1);assert.equal(w.metrics.camera_pan_speed_css_px_s.mean,500);assert.equal(w.counts.camera_motion_draws,1);assert.equal(w.counts.mask_rebuild_camera,1);assert.equal(w.counts.mask_cache_hit,1);assert.equal(w.counts.mask_padded_draws,2);assert.equal(w.counts.mask_disabled,1);
});


test('prediction A/B control is GM-only and exported independently from artificial delay',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'',textContent:''});return nodes.get(key);}};let allowed=true;
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),canCompareMask:()=>allowed,now:()=>0});
 diag.startRecording();diag.configurePrediction(false);assert.equal(diag.predictionEnabled(),false);assert.equal(diag.currentWindow(1000).prediction_enabled,false);assert.equal(diag.events.at(-1).type,'prediction_config');
 allowed=false;diag.updateUI();assert.equal(diag.predictionEnabled(),true);assert.equal(nodes.get('[data-prediction]').disabled,true);
});

test('region deltas have independent metrics and never export entity payloads',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'',textContent:''});return nodes.get(key);}};let now=0;
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),now:()=>now});diag.startRecording();diag.sent('view',100);
 const msg={type:'regionPatch',tokens:{secret:{name:'PRIVATE'}},elements:{},removedTokens:['old'],removedElements:['a','b'],regionDiagnostic:{prepareMs:1.5}};
 diag.receive(msg,10,550,.1);now=220;diag.regionPatch(msg,10,2);
 diag.maskResult({status:'hit',pixels:100,zoomReused:true},.1);diag.maskResult({status:'rebuild',reason:'zoom-settle',pixels:100},3);
 const w=diag.currentWindow(1000);assert.equal(w.counts.region_requested,1);assert.equal(w.counts.region_received,1);assert.equal(w.counts.region_applied,1);assert.equal(w.counts.region_tokens_upserted,1);assert.equal(w.counts.region_elements_removed,2);assert.equal(w.counts.fov_applied,undefined);assert.equal(w.metrics.region_receive_to_apply_ms.mean,210);assert.equal(w.metrics.server_region_prepare_ms.mean,1.5);assert.equal(w.metrics.region_message_chars.mean,550);assert.equal(w.counts.mask_zoom_reused,1);assert.equal(w.counts['mask_rebuild_zoom-settle'],1);
});


test('coverage diagnostics integrate visible time independently of calculation frequency',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'',textContent:''});return nodes.get(key);}};let now=0;
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({active:true}),now:()=>now});diag.startRecording();diag.frame(0,true);
 diag.setPredictionCoverage({outside:true,public:false,unrestricted:false});diag.frame(20,true);diag.frame(40,true);
 diag.setPredictionCoverage({outside:true,public:true,unrestricted:true});diag.frame(60,true);diag.frame(80,true);
 diag.setPredictionCoverage({outside:false,public:true,unrestricted:true});diag.frame(100,true);diag.setPredictionCoverage(null);diag.frame(120,true);
 const w=diag.currentWindow(120);assert.equal(w.counts.prediction_pose_ms,100);assert.equal(w.counts.prediction_outside_ms,80);assert.equal(w.counts.prediction_restricted_outside_ms,40);assert.equal(w.counts.prediction_public_pose_ms,60);assert.equal(w.metrics.prediction_outside_streak_ms.max,80);
});


test('polish diagnostics separate contour, reveal, auxiliary costs and estimate frame cadence',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'',textContent:''});return nodes.get(key);}};
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),now:()=>0});
 diag.frame(0,true);diag.frame(33,true);assert.equal(diag.maskOptions().frameMs,33);diag.frame(66,true);
 diag.maskResult({status:'rebuild',reason:'geometry',pixels:100,softMode:'contour',softMs:.3,polishMs:.4,polishPixels:0,auxPixels:0,shortReveal:true},1);
 diag.maskResult({status:'rebuild',reason:'geometry',pixels:100,softMode:'union',softMs:.5,revealCpuMs:.7,auxMs:.2,composeMs:.4,auxPixels:20,polishPixels:120},2);
 const w=diag.currentWindow(1000);assert.equal(w.counts.mask_soft_contour,1);assert.equal(w.counts.mask_soft_union,1);assert.equal(w.counts.mask_reveal_short_skipped,1);assert.equal(w.metrics.mask_soft_edges_cpu_ms.mean,.4);assert.equal(w.metrics.mask_reveal_cpu_ms.mean,.7);assert.equal(w.metrics.mask_aux_prepare_cpu_ms.mean,.2);assert.equal(w.metrics.mask_composite_cpu_ms.mean,.4);assert.equal(w.metrics.mask_polish_aux_pixels.mean,10);
 diag.frame(1000,false);assert.equal(diag.maskOptions().frameMs,undefined);
});

test('heading diagnostics distinguish wraparound from a jump to the east and do not export identity',()=>{
 const nodes=new Map(),mount={querySelector(key){if(!nodes.has(key))nodes.set(key,{value:'0',textContent:''});return nodes.get(key);}};
 const diag=new RenderDiagnostics({mount,send:()=>false,context:()=>({}),now:()=>0});diag.startRecording();
 diag.headingFrame('private-observer',{displayed:359,requested:359,authority:0,source:'local'});
 diag.headingFrame('private-observer',{displayed:1,requested:1,authority:0,source:'local'});
 diag.headingFrame('private-observer',{displayed:270,requested:270,authority:0,source:'local'});
 diag.headingFrame('private-observer',{displayed:0,requested:270,authority:0,source:'server'});
 const event=diag.events.at(-1);assert.equal(event.type,'fov_heading_jump');assert.equal(event.previous,270);assert.equal(event.displayed,0);assert.equal(event.requested,270);assert.equal(event.source,'server');assert.doesNotMatch(JSON.stringify(diag.events),/private-observer/);
 assert.equal(diag.currentWindow(1000).counts.fov_heading_jump,2);
});
