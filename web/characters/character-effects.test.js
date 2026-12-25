import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {effectCounts,effectMatches,effectKey,effectStatus,effectTargetName,characterEffectsFromSnapshot,effectDefinitionId,effectDuration,areaDuration,effectTickLabel,renderEffectRow,EffectReferencePanel,tokenEffectInspectionLines} from './character-effects.js';
const effects=[
 {name:'Сила',id:'effect.ring_strength',sourceName:'Кольцо',sourceId:'a',sourceKind:'item',targets:['stat.strength'],status:'Активен',state:'active',value:5},
 {name:'Фокус',id:'effect.ring_focus',sourceName:'Кольцо',sourceId:'b',sourceKind:'item',targets:['stat.focus'],status:'Не складывается (unique)',state:'inactive',value:3},
 {name:'Стойка',id:'effect.open_guard',sourceName:'У персонажа',sourceId:'hero',sourceKind:'character',targets:['action.weapon.hit.roll'],status:'Условие проверяется при расчёте',state:'conditional'}
];
test('single-list counts distinguish active, conditional and inactive sources',()=>{
 assert.deepEqual(effectCounts(effects),{active:1,conditional:1,inactive:1});
 assert.equal(effectStatus(effects[1]),'inactive');
});
test('filters and search find individual item instances and direct effects',()=>{
 assert.deepEqual(effects.filter(e=>effectMatches(e,'','active')).map(e=>e.id),['effect.ring_strength','effect.open_guard']);
 assert.deepEqual(effects.filter(e=>effectMatches(e,'','inactive')).map(e=>e.id),['effect.ring_focus']);
 assert.deepEqual(effects.filter(e=>effectMatches(e,'stat.focus','all')).map(e=>e.id),['effect.ring_focus']);
 assert.deepEqual(effects.filter(e=>effectMatches(e,'КОЛЬЦО','all')).length,2);
 assert.deepEqual(effects.filter(e=>effectMatches(e,'hero','all')).length,1);
 assert.notEqual(effectKey(effects[0]),effectKey({...effects[0],sourceId:'b'}));
});

test('unequipped snapshot entries cannot be shown in active filters, even with legacy state',()=>{
 const removed={...effects[0],status:'Снят',state:'active'};
 assert.equal(effectStatus(removed),'inactive');
 assert.equal(effectMatches(removed,'','active'),false);
 assert.equal(effectMatches(removed,'','inactive'),true);
 assert.deepEqual(effectCounts([removed,effects[2]]),{active:0,conditional:1,inactive:1});
});


test('target names resolve from character definitions, including derived fields',()=>{
 const snapshot={
  statDefinitions:{'body.strength':{name:'Сила'},focus:{name:'Фокус'},signal:{name:'Сигнал'}},
  actions:{'weapon.strike.hit':{name:'Попадание'}}
 };
 assert.equal(effectTargetName('stat.body.strength',snapshot),'Сила');
 assert.equal(effectTargetName('stat.focus',snapshot),'Фокус');
 assert.equal(effectTargetName('stat.signal.gain',snapshot),'Сигнал · gain');
 assert.equal(effectTargetName('action.weapon.strike.hit.roll',snapshot),'Попадание · roll');
 assert.equal(effectTargetName('stat.unknown',snapshot),'stat.unknown');
 assert.equal(effectTargetName('action.weapon.strike.hit.roll',null),'action.weapon.strike.hit.roll');
 assert.equal(effectTargetName('stat.focus.extra',{statDefinitions:{foc:{name:'Другой'}}}),'stat.focus.extra');
});

// The server sends inventory effects only in itemDetails, and character
// grants separately. The combined view preserves inventory order and IDs.
test('inventory and direct character effects combine once per snapshot',async()=>{
 const {characterEffectsFromSnapshot}=await import('./character-effects.js');
 const snapshot={instance:{inventory:[{id:'ring-b'},{id:'ring-a'},{id:'missing'}]},
  itemDetails:{'ring-b':{effects:[{id:'effect.strength',sourceId:'ring-b',sourceKind:'item'}]},
   'ring-a':{effects:[{id:'effect.strength',sourceId:'ring-a',sourceKind:'item'}]}},
  directEffects:[{id:'effect.training',sourceId:'hero',sourceKind:'character'}]};
 const combined=characterEffectsFromSnapshot(snapshot);
 assert.deepEqual(combined.map(effect=>effect.sourceId),['ring-b','ring-a','hero']);
 assert.equal(characterEffectsFromSnapshot(snapshot),combined);
 assert.deepEqual(characterEffectsFromSnapshot({...snapshot,directEffects:[]}).map(effect=>effect.sourceId),['ring-b','ring-a']);
 assert.equal(characterEffectsFromSnapshot({characterEffects:combined}),combined);
});


test('timed grants share the effects list while keeping instance identity and definition artwork',()=>{
 const first={id:'burning-1',definitionId:'effect.burning',name:'Горение',remainingMs:18000,periodic:true,targets:['target.stat.hp.current'],artworkAssetId:'fire-art'};
 const second={...first,id:'burning-2',area:true,paused:true};
 const snapshot={characterEffects:effects,timedEffects:[first,second]};
 const entries=characterEffectsFromSnapshot(snapshot);
 assert.equal(entries.length,5);
 assert.equal(entries[0].sourceKind,'timed');
 assert.equal(effectDefinitionId(entries[0]),effectDefinitionId(entries[1]));
 assert.notEqual(effectKey(entries[0]),effectKey(entries[1]));
 assert.equal(effectStatus(entries[1]),'conditional');
 assert.equal(effectMatches(entries[0],'effect.burning'),true);
 assert.equal(effectDuration(entries[0]),'Осталось 18 с');
 assert.equal(effectDuration(entries[1]),'Пока в области');
 assert.equal(areaDuration(entries[1]),'');
 assert.equal(areaDuration({...entries[1],areaRemainingMs:12500}),'Осталось 13 с');
 assert.equal(areaDuration({...entries[1],areaRemainingMs:0}),'Осталось 0 с');
 assert.equal(areaDuration({...entries[1],areaRemainingMs:-1}),'Бессрочно');
 assert.equal(areaDuration({...entries[1],areaRemainingMs:12000,areaTimePaused:true}),'Осталось 12 с · пауза');
 assert.equal(areaDuration({...first,areaRemainingMs:12000}),'');
 assert.equal(effectDuration({...first,remainingMs:-1}),'Бессрочно');
 assert.equal(effectTickLabel(first),'В конце хода');
 assert.equal(effectTickLabel({...first,tickAtStart:true}),'В начале хода');
 assert.equal(effectTickLabel({...first,realtime:true}),'За срабатывание');
 assert.equal(effectTickLabel({...first,area:true,immediate:true}),'При входе в область');
 assert.equal(effectTickLabel({...first,area:true,timeDisabled:true}),'При входе в область');
 assert.equal(effectTickLabel({...first,timeDisabled:true}),'Учёт времени отключён');
 const permanent=characterEffectsFromSnapshot({timedEffects:[{...first,periodic:false,permanent:true,remainingMs:0}]})[0];
 assert.equal(permanent.sourceKind,'permanent');
 assert.equal(effectDuration(permanent),'Постоянный');
 assert.equal(effectKey(permanent),effectKey(entries[0]));
 assert.equal(effectTargetName(first.targets[0],{statDefinitions:{hp:{name:'Здоровье'}}}),'Здоровье · current');
 assert.equal(effectTargetName(first.targets[0],{statDefinitions:{hp:{name:'Здоровье'}}},false),'Здоровье');
 assert.equal(characterEffectsFromSnapshot(snapshot),entries);
});

test('token effect details include actual changes, timing and what happens on exit',()=>{
 const burning={sourceKind:'timed',sourceName:'Область на карте',periodic:true,area:true,areaRemainingMs:12000,tickAtStart:true,combatTickIntervalMs:6000,tickIntervalMs:4000,targets:['Здоровье'],formula:'value - 3',nextTick:[{name:'Здоровье',negative:true,delta:'-3'}]};
 const lines=tokenEffectInspectionLines(burning);
 for(const line of ['Меняет: Здоровье','В начале хода','Интервал в бою · 6 с','Вне боя · каждые 4 с','Следующее срабатывание: −3 Здоровье','После выхода новые тики прекращаются'])assert.ok(lines.includes(line),line);
 assert.ok(tokenEffectInspectionLines({...burning,retainOnExit:true}).includes('Сохраняется после выхода'));
 assert.ok(tokenEffectInspectionLines({...burning,area:false,retainedOnExit:true,realtime:true,remainingMs:8000}).includes('Сохранился после выхода из области'));
 assert.ok(tokenEffectInspectionLines({...burning,realtime:true}).includes('Срабатывает каждые 4 с'));
 assert.ok(tokenEffectInspectionLines({...burning,periodic:false}).includes('Снимается при выходе'));
});

test('the shared inspector follows a timed instance, preserves artwork, and closes on removal',()=>{
 const oldDocument=globalThis.document,oldWindow=globalThis.window;
 class Element{
  constructor(tag){this.tagName=tag;this.children=[];this.value='';this.classList={add(){}};this.style={};this.scrollTop=0;}
  set textContent(value){this.value=String(value);this.children=[];}
  get textContent(){return this.value+this.children.map(child=>child.textContent).join('');}
  get childElementCount(){return this.children.length;}
  append(...children){this.children.push(...children);}
  replaceChildren(...children){this.children=children;this.value='';}
  setAttribute(){}
 }
 globalThis.document={createElement:tag=>new Element(tag),createTextNode:value=>{const el=new Element('#text');el.textContent=value;return el;},body:new Element('body'),querySelector:()=>null};
 globalThis.window={addEventListener(){},innerWidth:1000,innerHeight:800};
 try{
  const first={id:'fire-1',definitionId:'effect.burning',name:'Горение',description:'Из рулсета',periodic:true,formula:'value - 5',targets:['target.stat.hp.current'],remainingMs:18000,tickIntervalMs:5000,nextTick:[{name:'Здоровье',negative:true,delta:'-5'}],artworkAssetId:'fire-art'};
  const second={...first,id:'fire-2',remainingMs:9000};
  const snapshot={characterId:'hero',revision:1,permissions:{manage:true},timedEffects:[first,second],statDefinitions:{hp:{name:'Здоровье'}}};
  let artLoads=0;const panel=new EffectReferencePanel({artwork:slot=>{artLoads++;slot.append(new Element('img'));}});
  const entry=characterEffectsFromSnapshot(snapshot)[0];
  const row=renderEffectRow(entry,effect=>panel.open(snapshot,effect),snapshot,()=>new Element('img'));
  assert.equal(row.tagName,'button');assert.match(row.textContent,/−5/);assert.match(row.textContent,/Интервал: 5 с/);row.onclick();
  assert.equal(panel.host.hidden,false);assert.match(panel.card.textContent,/Из рулсета/);assert.match(panel.card.textContent,/value - 5/);assert.match(panel.card.textContent,/Осталось 18 с/);assert.match(panel.card.textContent,/Интервал5 с/);
  const next={...snapshot,revision:2,timedEffects:[second,{...first,remainingMs:12000}]};
  panel.refresh(next);assert.match(panel.card.textContent,/Осталось 12 с/);assert.equal(artLoads,1);
  panel.refresh({...next,revision:3,timedEffects:[second]});assert.equal(panel.host.hidden,true);
  const permanent={...first,periodic:false,permanent:true,remainingMs:0,tickIntervalMs:0,nextTick:[]};
  const permanentSnapshot={...snapshot,timedEffects:[permanent]};
  const permanentEntry=characterEffectsFromSnapshot(permanentSnapshot)[0];
  renderEffectRow(permanentEntry,effect=>panel.open(permanentSnapshot,effect),permanentSnapshot).onclick();
  assert.match(panel.card.textContent,/Постоянный модификатор/);assert.doesNotMatch(panel.card.textContent,/Осталось|Прогноз следующего/);
  const immediate={...first,area:true,areaRemainingMs:18000,immediate:true,tickIntervalMs:0,nextTick:[]};
  const immediateSnapshot={...snapshot,timedEffects:[immediate]};
  panel.open(immediateSnapshot,characterEffectsFromSnapshot(immediateSnapshot)[0]);
  assert.match(panel.card.textContent,/При входе в область/);assert.doesNotMatch(panel.card.textContent,/Прогноз следующего/);
  const areaRow=renderEffectRow(characterEffectsFromSnapshot(immediateSnapshot)[0],()=>{},immediateSnapshot);
  assert.match(areaRow.textContent,/Пока в области/);assert.match(areaRow.textContent,/Осталось 18 с/);
  assert.match(panel.card.textContent,/Время жизни областиОсталось 18 с/);
  panel.refresh({...immediateSnapshot,revision:2,timedEffects:[{...immediate,areaRemainingMs:12000}]});
  assert.match(panel.card.textContent,/Время жизни областиОсталось 12 с/);
  const simple=new EffectReferencePanel({detailed:()=>false});simple.open(snapshot,entry);
  assert.match(simple.card.textContent,/Из рулсета/);assert.doesNotMatch(simple.card.textContent,/value - 5|effect.burning|fire-1/);
 }finally{globalThis.document=oldDocument;globalThis.window=oldWindow;}
});

test('a frozen clock has neither a real time nor a turn countdown',()=>{
 const v={sourceKind:'timed',periodic:true,frozen:true,tickIntervalMs:1000,remainingMs:12500};
 assert.match(effectDuration(v),/13 с · пауза/);
 assert.match(effectTickLabel(v),/приостановлен/);
 assert.doesNotMatch(tokenEffectInspectionLines(v).join(' '),/каждые|хода/);
 assert.equal(effectTickLabel({...v,frozen:false,realtime:true}),'За срабатывание');
});
