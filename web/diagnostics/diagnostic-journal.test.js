import {test} from 'node:test';
import assert from 'node:assert/strict';
import {DiagnosticJournal,reconcileTransitions} from './diagnostic-journal.js';

test('global transition visibility replays in order and leaves matching rows alone',()=>{
 const fixed={id:'a',showToPlayers:true},partial={id:'b',visibleEndpoint:'endpointB'};
 const snapshot={scene:{id:'s'},transitions:{a:fixed,b:partial,c:{id:'c'}}};
 const show={type:'transitionVisibility',sceneId:'s',transitionVisibility:true};
 reconcileTransitions(snapshot,[show,{type:'transitionUpdate',sceneId:'s',transition:partial},{...show,sceneId:'elsewhere',transitionVisibility:false}]);
 assert.equal(snapshot.transitions.a,fixed);
 assert.equal(snapshot.transitions.b,partial);
 assert.equal(snapshot.transitions.c.showToPlayers,true);
 reconcileTransitions(snapshot,[{...show,transitionVisibility:false}]);
 for(const t of Object.values(snapshot.transitions))assert.ok(!t.showToPlayers&&!t.visibleEndpoint);
});
import {Outbox} from '../session/reliability.js';
import {ScenesRuntime} from '../scene/scenes.js';

test('minimal recording, privacy, and critical terminal when disabled',()=>{
 const log=new DiagnosticJournal({now:()=>1000});
 log.record('debug','command.sent',{seq:1});
 log.record('warn','command.rejected',{client:'abc-123',seq:2,operation:'transitionUpdate',key:'SECRET',message:'PRIVATE',scene:'https://example.com/secret'});
 log.setLevel('off');log.record('warn','discarded');log.record('error','frontend.exception',{error_type:'TypeError',source:'app.js',line:15});
 const text=log.exportText();assert.match(text,/transitionUpdate/);assert.match(text,/frontend.exception/);assert.match(text,/TypeError/);assert.doesNotMatch(text,/command.sent|discarded|SECRET|PRIVATE|example.com/);assert.equal(log.errors.length,1);
});
test('flood, byte cap, retention, and independent error quota',()=>{
 let now=1000;const log=new DiagnosticJournal({level:'trace',maxCount:4,maxBytes:500,now:()=>now});
 for(let i=0;i<2000;i++)log.record('trace','flood',{seq:i});
 log.record('error','critical');assert.equal(log.errors.length,1);assert.ok(log.events.length<=4);assert.ok(log.events.bytes<=500);assert.ok(log.suppressed>0);assert.ok(log.events.evicted>0);
 for(let i=0;i<200;i++){now+=1000;log.record('error','critical',{seq:i});}assert.equal(log.errors.length,100);assert.ok(log.errors.bytes<=128*1024);assert.match(log.errors.values(1)[0],/199/);
});
test('pending transition values survive snapshots, other scenes and deleted transitions remain untouched',()=>{
 const original={id:'a',endpointA:{radius:48,position:{x:1,y:2}},endpointB:{radius:48}};
 const next={...original,endpointA:{radius:80,position:{x:4,y:2}}};
 const latest={...next,endpointA:{radius:90,position:{x:5,y:2}}};
 const snapshot={scene:{id:'scene'},transitions:{a:original}};
 reconcileTransitions(snapshot,[{type:'transitionUpdate',sceneId:'elsewhere',transition:{...latest,id:'a'}},{type:'transitionUpdate',sceneId:'scene',transition:next},{type:'transitionUpdate',sceneId:'scene',transition:latest},{type:'transitionUpdate',sceneId:'scene',transition:{...next,id:'deleted'}}]);
 assert.equal(snapshot.transitions.a,latest);assert.equal(snapshot.transitions.deleted,undefined);
 const confirmed={scene:{id:'scene'},transitions:{a:original}};reconcileTransitions(confirmed,[]);assert.equal(confirmed.transitions.a,original);
});
test('queue logs durable enqueue before send, retry, and resume',()=>{
 let stored=null;const events=[];const box=new Outbox({getItem:()=>stored,setItem:(_,v)=>{stored=v;}},'key',()=>{events.push('send');return true;},()=>{},()=>{},event=>{assert.ok(stored);events.push(event);});
 box.enqueue('sceneCreate',{});box.retry();box.reconnect();assert.deepEqual(events,['enqueued','send','retry','send','resumed','send']);
});
test('scene selector distinguishes loading, pending, empty and disconnected',()=>{
 const elements={homeAdd:{},back:{},campaignScenes:{},status:{},empty:{}};const scenes=new ScenesRuntime(elements,{open(){},home(){},queue(){}});
 assert.equal(elements.empty.hidden,true);assert.equal(elements.homeAdd.disabled,true);assert.match(elements.status.textContent,/Загрузка/);
 scenes.campaign={scenes:[]};scenes.setConnected(true);assert.equal(elements.empty.hidden,false);assert.equal(elements.homeAdd.disabled,false);
 scenes.setPending(1);assert.equal(elements.empty.hidden,true);assert.match(elements.status.textContent,/подтверждения/);
 scenes.setConnected(false);assert.match(elements.status.textContent,/нет связи/);scenes.setSlow();assert.match(elements.status.textContent,/долго/);
});

test('reason and operation details are retained independently of trace flood',async()=>{
 const {journal,recordReceipt,gestureMetadata}=await import('./diagnostic-journal.js');
 journal.setLevel('trace');journal.setCapture('action');
 recordReceipt({type:'actionExecute',client:'abcd',seq:11,sceneId:'dead',action:{actionId:'attack',characterId:'beef',target:{characterId:'cafe'}}},'PRIVATE_ERROR','invalidAction',{diagnosticReason:'division by zero'});
 assert.match(journal.problems.values(1)[0],/division by zero/);assert.match(journal.problems.values(1)[0],/"action":"attack"/);assert.doesNotMatch(journal.problems.values(1)[0],/PRIVATE_ERROR/);
 const meta=gestureMetadata({type:'element',id:'abcd',mode:'resize',moved:true,start:{width:10,height:20},transform:{width:30,height:40}},true,'dead');assert.equal(meta.before_width,10);assert.equal(meta.width,30);assert.equal(gestureMetadata({type:'pan'},true,'dead'),null);
 const log=new DiagnosticJournal({level:'trace',capture:'action',maxCount:4,now:()=>1000});
 log.record('trace','scene.snapshot.received',{revision:2});assert.equal(log.events.length,0);
 log.record('info','gesture.finished',meta);for(let i=0;i<1000;i++)log.record('trace','action.step',{seq:i});log.record('warn','character.delta_gap',{reason:'missing_sequence'});log.record('error','frontend.exception');assert.equal(log.problems.length,2);assert.equal(log.errors.length,1);assert.equal(log.contexts.length,1);assert.match(log.contexts.values()[0],/missing_sequence/);assert.equal(log.problems.filteredValues(10,'character').length,1);
 journal.setCapture('all');journal.setLevel('info');
});
test('HTTP classification reads only safe reason header, never body',async()=>{
 const {journal,diagnosticFetch}=await import('./diagnostic-journal.js');const oldFetch=globalThis.fetch,oldLocation=globalThis.location;
 try{globalThis.location={origin:'http://localhost'};let reads=0;globalThis.fetch=async()=>({ok:false,status:400,headers:new Headers({'X-Atlas-Diagnostic-Reason':'division+by+zero'}),json(){reads++;throw Error('must not read');}});const res=await diagnosticFetch('/api/definitions',{method:'POST'});assert.equal(res.status,400);assert.equal(reads,0);assert.match(journal.problems.values(1)[0],/division by zero/);}finally{globalThis.fetch=oldFetch;globalThis.location=oldLocation;}
});

test('network failures keep the calling script and position without exposing the URL or stack',async t=>{
 const {diagnosticFetch,journal,stackLocation}=await import('./diagnostic-journal.js');
 const prev=globalThis.location,fetch=globalThis.fetch;
 t.after(()=>{globalThis.location=prev;globalThis.fetch=fetch;});
 globalThis.location={origin:'https://atlas.test'};
 const error=new TypeError('Failed to fetch');
 error.stack='TypeError: Failed to fetch\n    at diagnosticFetch (https://atlas.test/diagnostics/diagnostic-journal.js:90:10)\n    at async https://atlas.test/app.js?token=PRIVATE:450:17';
 assert.deepEqual(stackLocation(error),{source:'app.js',line:450,column:17});
 assert.deepEqual(stackLocation({stack:'fn@https://other.test/script.js:1:2'}),{});
 assert.deepEqual(stackLocation({stack:'fn@https://atlas.test/vision/fog.js:132:6'}),{source:'fog.js',line:132,column:6});
 globalThis.fetch=async()=>{throw error;};
 await assert.rejects(diagnosticFetch('/api/asset/PRIVATE/image.png?session=PRIVATE'));
 const entry=journal.problems.values(1)[0];
 assert.match(entry,/http.network_failed/);
 assert.match(entry,/"line":450/);
 assert.doesNotMatch(entry,/PRIVATE|https:|Failed to fetch/);
});
test('look direction rejections retain operation and classified reason',()=>{
 const log=new DiagnosticJournal({now:()=>1000});
 for(const operation of ['visionDirection','visionDirectionPreview']){
  log.record('warn','protocol.rejected',{operation,server_reason:'Поворот взгляда: действующий угол обзора равен 360 градусам'});
 }
 const text=log.exportText();assert.match(text,/"operation":"visionDirection"/);assert.match(text,/"operation":"visionDirectionPreview"/);assert.match(text,/360 градусам/);
});
