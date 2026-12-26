import assert from 'node:assert/strict';
import {test} from 'node:test';
import {membershipPatch,openNPCEditor} from './npc-editor.js';
import {packMask} from './npc-brush.js';
import {groupedRoster,npcActions,NPCManagement,mergeNPCAdmin,mixedSettings,npcInFrame,npcRectangle} from './npc-management.js';
import {NPCPlayback} from '../tokens/npc-playback.js';
import {VisionMemory} from '../vision/vision-memory.js';

function snapshot(){
 const defaults={group:'',speed:40,speedMin:1,speedMax:1,panicRadius:0,visit:7,wait:1,wander:2,assigned:false,places:null};
 const actors={a:{enabled:true,settings:{...defaults,group:'Дозор',places:['well']}},
  b:{enabled:false,settings:{...defaults,speed:30,group:'Дозор',places:['inn']}}};
 return {config:{automatic:true,zones:{well:{id:'well',name:'Колодец',floorId:'f'},inn:{id:'inn',name:'Таверна',floorId:'f'}},actors},
  defaults,statuses:{a:{activity:'В пути',goal:{x:10,y:15}}},temporary:[]};
}

test('NPC selection requires Ctrl and the left button while brush gestures work without Ctrl',()=>{
 const manager={canFrame:true,allowed:()=>true,ids:new Set(),move:()=>{}};
 const point={x:10,y:15};
 const down=(button,ctrlKey)=>NPCManagement.prototype.down.call(manager,{button,ctrlKey,pointerId:1},point);
 assert.equal(down(0,false),false);
 assert.equal(down(2,true),false);
 assert.equal(down(0,true),true);
 assert.equal(manager.gesture.start,point);
 manager.mode='zone';
 for(const button of [0,2]){
  manager.gesture=null;
  assert.equal(down(button,false),true);
  assert.equal(manager.gesture.erase,button===2);
 }
});

test('NPC zone and spawn erasers can be resized without modifying the mask',()=>{
 for(const mode of ['zone','spawn']){
  const strokes=[],point={x:10,y:15},right={button:2,pointerId:1};
  const m=Object.assign(Object.create(NPCManagement.prototype),{mode,brushSize:48,eraserSize:32,allowed:()=>true,
   camera:()=>({scale:2}),changed(){},ids:new Set(),brush:{stroke(...args){strokes.push(args);}}});
  m.resizeBrush({deltaY:-100});
  assert.ok(m.brushSize>48);assert.equal(m.eraserSize,32);
  m.down(right,point);m.resizeBrush({deltaY:100,buttons:2});m.up(right,point);
  assert.ok(m.eraserSize<32);assert.equal(strokes.length,0);
  m.down(right,point);m.up(right,point);
  assert.deepEqual(strokes[0],[point,point,m.eraserSize/4,true]);
  m.down(right,point);m.resizeBrush({deltaY:-100,buttons:2});m.move(right,{x:20,y:15});
  assert.deepEqual(strokes[1],[point,{x:20,y:15},m.eraserSize/4,true]);
 }
});

test('group settings distinguish an empty assignment, different values and identical defaults',()=>{
 const data=snapshot(),mixed=mixedSettings(data,['a','b']);
 assert.equal(mixed.group,'Дозор');
 assert.equal(mixed.speed,undefined);
 assert.equal(mixed.places,undefined);
 assert.equal(mixed.assigned,false);
 assert.deepEqual(mixedSettings(data,['c','d']).places,[]);
 assert.equal(mixedSettings(data,['c','a']).speed,40);
 delete data.config.actors.a.settings.speedMin;
 delete data.config.actors.a.settings.speedMax;
 assert.equal(mixedSettings(data,['a','b']).speedMin,1);
 data.config.actors.b.settings.speedMax=3.7;
 data.config.actors.b.settings.panicRadius=30;
 assert.equal(mixedSettings(data,['a','b']).speedMax,undefined);
 assert.equal(mixedSettings(data,['a','b']).panicRadius,undefined);
});

test('grouped roster mirrors selection, preserves empty groups and does not duplicate commands',()=>{
 const data=snapshot(),roster=[{id:'a',name:'A'},{id:'b',name:'B'},{id:'c',name:'C'}];
 data.config.groups=['Empty'];
 data.config.actors.a.settings.groups=['Дозор','Охрана'];
 const {filtered,groups}=groupedRoster(data.config,roster,'');
 assert.equal(filtered.length,3);assert.equal(groups.get('Empty').length,0);
 assert.equal(groups.get('Дозор').length,2);assert.equal(groups.get('Охрана')[0],roster[0]);
 assert.deepEqual(groupedRoster(data.config,roster,'охр').filtered,[roster[0]]);
 assert.deepEqual(npcActions(data,['a','a','b','c']),{resume:['b','c'],disable:['a']});
 data.statuses.a.manual=true;
 assert.deepEqual(npcActions(data,['a','b','a']),{resume:['a','b'],disable:['a']});
 assert.deepEqual(membershipPatch(new Map([['Охрана',false],['Новая',true]])),{addGroups:['Новая'],removeGroups:['Охрана']});
});

test('bulk behavior sends only touched fields, validates multipliers and binds to the original GM view',()=>{
 const admin=snapshot(),messages=[],state={id:'c',scene:{id:'s'},previewRevision:12,npcAdmin:admin};
 Object.assign(admin.defaults,{waitMin:1,waitMax:2,stayMin:1,stayMax:2,angle:0,resume:0,gaze:'random'});
 const feedback={},form={reportValidity:()=>true,querySelectorAll:()=>[],querySelector:()=>feedback};
 const m=Object.assign(Object.create(NPCManagement.prototype),{
  inspector:form,getState:()=>state,floor:()=>'f',opened:true,ids:new Set(['a','b']),allowed:()=>true,
  queue:(kind,payload)=>messages.push([kind,payload]),endEditor(){}
 });
 m.context=m.key();
 const enter=(field,n)=>form.oninput({target:{dataset:{field},type:'number',value:String(n)}});
 const save=()=>form.onsubmit({preventDefault(){}});
 openNPCEditor(m,'behavior');assert.match(form.innerHTML,/placeholder="Разные"/);
 enter('speed',22);save();
 assert.deepEqual(messages,[['npcBehavior',{sceneId:'s',previewRevision:12,npcEdit:{operation:'settings',ids:['a','b'],settings:{speed:22}}}]]);
 openNPCEditor(m,'behavior');enter('speedMin',1.3);save();
 assert.match(feedback.textContent,/Множители/);assert.equal(messages.length,1);
 enter('speedMax',3.8);enter('panicRadius',30);save();
 assert.deepEqual(messages.pop()[1].npcEdit.settings,{speedMin:1.3,speedMax:3.8,panicRadius:30});
 state.scene.id='other';save();assert.equal(messages.length,1);
});

test('automatic place replacement and incremental stops keep unrelated routes and selection data',()=>{
 const data=snapshot(),a=data.statuses.a;
 const update={statuses:{b:{stop:'Бой · Ручная пауза'}},temporary:[{name:'Временное место'}]};
 const next=mergeNPCAdmin(data,update);
 assert.equal(next.statuses.a,a);
 assert.equal(next.statuses.b.stop,update.statuses.b.stop);
 assert.equal(next.temporary.length,1);
 assert.equal(next.config.actors.a.enabled,true);
 assert.equal(mergeNPCAdmin(next,snapshot()).statuses.b,undefined);
});

test('GM rectangle uses displayed motion and only the eligible roster, including reversed corners',()=>{
 const playback=new NPCPlayback();
 const step={start:1000,end:2000,from:{x:0,y:0,heading:0},to:{x:20,y:10,heading:0}};
 playback.apply({serverTime:1000,plans:{a:{version:1,active:step},other:{version:1,active:step}}},0);
 const frame=playback.frame(500);
 const roster=[{id:'a',x:0,y:0},{id:'b',x:50,y:80}];
 const box=npcRectangle({x:13,y:8},{x:7,y:2});
 assert.deepEqual(npcInFrame(roster,box,t=>frame.get(t.id)?.pose||t),['a']);
});

test('zone brush uses active floor, drops cancelled gestures and preserves fields on redraw',()=>{
 let draft;
 const area={bounds:{left:1,top:2,right:10,bottom:15},mask:'bits'};
 const m=Object.assign(Object.create(NPCManagement.prototype),{
  opened:true,mode:'zone',panel:{},allowed:()=>true,floor:()=>'f',brush:{record:()=>area},
  getState:()=>({id:'s',scene:{id:'scene'}}),changed(){},edit:(kind,z)=>{draft=z;},
  tools:{},help:{},report:{},gesture:{pointerId:1}
 });
 m.context=m.key();m.up({pointerId:1},null);
 assert.equal(draft,undefined);m.finishBrush();
 assert.equal(draft.floorId,'f');assert.deepEqual(draft.bounds,area.bounds);
 const original={...draft,name:'Таверна',groups:['Дозор'],weight:8};
 m.draft=original;m.mode='zone';m.brush={record:()=>({...area,mask:'more'})};m.finishBrush();
 assert.deepEqual(draft,{...original,mask:'more'});
});

test('empty mask never submits a rectangle, packed bits match row major server order',()=>{
 const rgba=new Uint8ClampedArray(128*128*4);
 assert.equal(packMask(rgba),null);
 for(const i of [0,7,128,16383])rgba[4*i+3]=255;
 const packed=Buffer.from(packMask(rgba),'base64');
 assert.equal(packed.length,2048);assert.equal(packed[0],129);assert.equal(packed[16],1);assert.equal(packed.at(-1),128);
});

test('a late passage, manual takeover and combat reset keep different confirmed memories across reconnect',()=>{
 const a=new VisionMemory(),b=new VisionMemory(),mark={x:14,y:0,size:8};
 const plans=[new NPCPlayback(),new NPCPlayback()];
 const active={start:1000,end:2000,from:{x:0,y:0,heading:0},to:{x:20,y:0,heading:0}};
 for(const [i,p] of plans.entries()){
  p.apply({serverTime:1000,plans:{npc:{version:1,active}}},[30,500][i]);
  p.apply({serverTime:1750,plans:{npc:{version:2,stop:'Пауза'}}},1250);
  p.apply({serverTime:1400,plans:{npc:{version:1,active}}},1400);
  assert.equal(p.frame(1450).size,0);
 }
 // No rendered frame is needed between the 1.4s and 1.7s reports.
 a.accept({changes:[{target:'npc',at:.4},{target:'npc',at:.7,mark}]});
 for(const p of plans)p.clear();
 for(const memory of [a,b])memory.finish();
 assert.deepEqual(a.marks.get('npc'),mark);
 assert.equal(b.marks.size,0);
 const restored=[a,b].map(memory=>{
  const result=new VisionMemory();
  result.accept({reset:true,changes:Array.from(memory.marks,([target,mark])=>({target,mark}))});
  return result.marks;
 });
 assert.deepEqual(restored[0].get('npc'),mark);
 assert.equal(restored[1].size,0);
});

test('batch placement binds one command to painted area and GM context',()=>{
 const messages=[],state={id:'c',scene:{id:'s'},previewRevision:3},area={mask:'bits',bounds:{left:1,top:2,right:10,bottom:15}};
 const m=Object.assign(Object.create(NPCManagement.prototype),{
  allowed:()=>true,opened:true,getState:()=>state,floor:()=>'f',color:'#abcdef',mode:'spawn',draft:{count:512,enable:true,groups:['A','B']},
  brush:{record:()=>area},tool:()=>({}),stopDrawing(){},queue:(kind,payload)=>messages.push([kind,payload])
 });
 m.context=m.key();m.finishBrush();
 assert.deepEqual(messages,[['npcSpawn',{sceneId:'s',floorId:'f',previewRevision:3,token:{color:'#abcdef'},npcSpawn:{...m.draft,...area}}]]);
 const cmd=messages[0][1];m.finishBrush();assert.equal(messages.length,1);
 m.spawnReceipt(cmd,'Мало места');assert.equal(m.pendingSpawn,null);assert.ok(m.brush);
 state.scene.id='other';m.finishBrush();assert.equal(messages.length,1);
});

test('all 512 generated IDs fit one reliable settings command',()=>{
 const state={id:'c',scene:{id:'s'}},sent=[];
 const m=Object.assign(Object.create(NPCManagement.prototype),{
  allowed:()=>true,opened:true,getState:()=>state,floor:()=>'f',queue:(kind,payload)=>sent.push(payload)
 });
 m.context=m.key();
 const ids=Array.from({length:512},(_,i)=>i.toString(16).padStart(32,'0'));
 m.send({operation:'settings',ids,settings:{speed:30}});
 assert.equal(sent.length,1);
 assert.ok(JSON.stringify(sent[0]).length<15000);
 assert.equal(Buffer.from(sent[0].npcEdit.packedIds,'base64').toString('hex'),ids.join(''));
});

test('scene settings use one reliable command for speed and temporary places',()=>{
 const state={id:'c',scene:{id:'s'},previewRevision:7,npcAdmin:snapshot()},sent=[];
 const values={sceneSpeed:1.5,tempCount:10,tempMin:10,tempMax:20,tempWeight:4};
 const dialog={reportValidity:()=>true,querySelectorAll:()=>[],querySelector:id=>({valueAsNumber:values[id.slice(1)],checked:true})};
 const m=Object.assign(Object.create(NPCManagement.prototype),{
  dialog,modal:{showModal(){}},ids:new Set(),floor:()=>'f',getState:()=>state,allowed:()=>true,
  queue:(kind,payload)=>sent.push([kind,payload]),endEditor(){}
 });
 m.opened=true;m.context=m.key();openNPCEditor(m,'global');dialog.onsubmit({preventDefault(){}});
 assert.deepEqual(sent,[['npcBehavior',{sceneId:'s',previewRevision:7,npcEdit:{
  operation:'configure',speedScale:1.5,value:true,ignoreTraffic:false,temporary:{count:10,weight:4,min:10,max:20}}}]]);
 Object.assign(values,{sceneSpeed:1,tempCount:5,tempMin:30,tempMax:60,tempWeight:1});
 dialog.querySelector=id=>({valueAsNumber:values[id.slice(1)],checked:id!=='#useTraffic'});
 dialog.onsubmit({preventDefault(){}});
 assert.deepEqual(sent[1][1].npcEdit,{operation:'traffic',value:false});
});
