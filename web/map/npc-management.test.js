import assert from 'node:assert/strict';
import {test} from 'node:test';
import {NPCManagement,mergeNPCAdmin,mixedSettings,npcInFrame,npcRectangle} from './npc-management.js';
import {NPCPlayback} from '../tokens/npc-playback.js';
import {VisionMemory} from '../vision/vision-memory.js';

function snapshot(){
 const defaults={group:'',speed:40,speedMin:1,speedMax:1,panicRadius:0,visit:7,wait:1,wander:2,assigned:false,places:null};
 const actors={a:{enabled:true,settings:{...defaults,group:'Дозор',places:['well']}},
  b:{enabled:false,settings:{...defaults,speed:30,group:'Дозор',places:['inn']}}};
 return {config:{automatic:true,zones:{well:{id:'well',name:'Колодец',floorId:'f'},inn:{id:'inn',name:'Таверна',floorId:'f'}},actors},
  defaults,statuses:{a:{activity:'В пути',goal:{x:10,y:15}}},temporary:[]};
}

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

test('bulk editor sends only touched fields and binds the command to the original GM view',t=>{
 const admin=snapshot(),state={npcAdmin:admin,id:'campaign',scene:{id:'s'},previewRevision:12};
 class Element{
  constructor(){this.children=[];this.value='';}
  append(...items){this.children.push(...items);}
  replaceChildren(...items){this.children=items;}
 }
 t.after(()=>{delete globalThis.document;delete globalThis.Option;});
 globalThis.document={createElement:()=>new Element()};
 globalThis.Option=class {};
 const form=new Element(),messages=[];
 const manager=Object.assign(Object.create(NPCManagement.prototype),{
  el:()=>form,getState:()=>state,floor:()=>'f',opened:true,ids:new Set(['a','b']),allowed:()=>true,
  queue:(kind,payload)=>messages.push([kind,payload])
 });
 manager.context=manager.key();
 manager.settings();
 const speed=form.children[0].children[1].children[0];
 assert.equal(speed.placeholder,'Разные');
 speed.value='22';speed.valueAsNumber=22;speed.oninput();
 form.onsubmit({preventDefault(){}});
 assert.deepEqual(messages,[['npcBehavior',{sceneId:'s',previewRevision:12,npcEdit:{operation:'settings',ids:['a','b'],settings:{speed:22}}}]]);
 manager.settings();
 const fields=form.children[0].children.map(label=>label.children[0]);
 const [lo,hi]=fields.slice(2,4),radius=fields.at(-1);
 assert.equal(radius.min,0);
 assert.equal(lo.step,.1);assert.equal(hi.max,4);
 const enter=(field,n)=>{field.value=String(n);field.valueAsNumber=n;field.oninput();};
 enter(lo,1.3);
 let invalid=false;manager.toast=()=>{invalid=true;};
 form.onsubmit({preventDefault(){}});
 assert.equal(invalid,true);assert.equal(messages.length,1);
 enter(hi,3.8);enter(radius,30);
 form.onsubmit({preventDefault(){}});
 assert.deepEqual(messages.pop()[1].npcEdit.settings,{speedMin:1.3,speedMax:3.8,panicRadius:30});
 state.scene.id='other';form.onsubmit({preventDefault(){}});
 assert.equal(messages.length,1);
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

test('zone drawing uses the active floor, drops cancelled gestures and preserves fields on resize',()=>{
 let draft;
 const manager=Object.assign(Object.create(NPCManagement.prototype),{
  opened:true,mode:'zone',panel:{},allowed:()=>true,camera:()=>({scale:2}),floor:()=>'f',
  getState:()=>({id:'s',scene:{id:'scene'}}),changed(){},editZone:z=>{draft=z;}
 });
 manager.context=manager.key();
 const event={pointerId:1,button:0};
 manager.down(event,{x:10,y:15});manager.up(event,null);
 assert.equal(draft,undefined);
 manager.mode='zone';
 manager.down(event,{x:10,y:15});manager.up(event,{x:1,y:2});
 assert.equal(draft.floorId,'f');
 assert.deepEqual(draft.bounds,{left:1,top:2,right:10,bottom:15});
 manager.draft={...draft,name:'Таверна',groups:['Дозор'],weight:8};
 manager.mode='zone';
 manager.down(event,{x:3,y:4});manager.up(event,{x:30,y:20});
 assert.deepEqual(draft,{...manager.draft,bounds:{left:3,top:4,right:30,bottom:20}});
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

test('batch placement binds one command to the selected rectangle and GM context',()=>{
 const messages=[],state={id:'c',scene:{id:'s'},previewRevision:3},event={button:0,pointerId:1};
 const inputs={amount:{valueAsNumber:512},enable:{checked:true},spawn:{}};
 const m=Object.assign(Object.create(NPCManagement.prototype),{
  el:name=>inputs[name],allowed:()=>true,opened:true,getState:()=>state,floor:()=>'f',color:'#abcdef',
  panel:{},camera:()=>({scale:1}),changed(){},toast(){},queue:(kind,payload)=>messages.push([kind,payload])
 });
 m.context=m.key();
 const draw=p=>{m.mode='spawn';m.down(event,{x:300,y:150});m.up(event,p);};
 draw(null);
 assert.equal(messages.length,0);
 draw({x:-10,y:15});
 assert.deepEqual(messages,[['npcSpawn',{sceneId:'s',floorId:'f',previewRevision:3,token:{color:'#abcdef'},
  npcSpawn:{count:512,enable:true,bounds:{left:-10,top:15,right:300,bottom:150}}}]]);
 inputs.amount.valueAsNumber=513;draw({x:1,y:1});
 inputs.amount.valueAsNumber=1;state.scene.id='other';draw({x:1,y:1});
 assert.equal(messages.length,1);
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

test('scene multiplier uses the reliable editor channel independently of diagnostic polling',t=>{
 const controls=new Map(),messages=[],state={id:'c',scene:{id:'s'},previewRevision:7};
 class Element{
  append(){}
  querySelector(key){if(!controls.has(key))controls.set(key,new Element());return controls.get(key);}
 }
 t.after(()=>{delete globalThis.document;});
 globalThis.document={createElement:()=>new Element()};
 const m=new NPCManagement({stage:new Element(),floor:()=>'f',getState:()=>state,allowed:()=>true,
  queue:(kind,payload)=>messages.push([kind,payload]),transmit:()=>assert.fail('wrong channel')});
 m.opened=true;m.context=m.key();
 m.el('speed').valueAsNumber=1.5;
 m.el('speed-form').onsubmit({preventDefault(){}});
 assert.deepEqual(messages,[['npcBehavior',{sceneId:'s',previewRevision:7,npcEdit:{operation:'speed',speedScale:1.5}}]]);
});
