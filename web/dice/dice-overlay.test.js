import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {DiceRuntime} from './dice.js';
import {installPopupEscape} from '../ui/popup-close.js';

// Minimal DOM stand-in to exercise the real event-to-overlay flow without a browser.
class Node {
 constructor(tag='div'){
  this.tag=tag;this.children=[];this.parent=null;this.dataset={};this.style={};this.className='';this.textContent='';this.hidden=false;this.value='';this.scrollTop=0;this.listeners=new Map();
  this.classList={
   contains:name=>this.className.split(' ').includes(name),
   add:name=>{this.className=[...new Set([...this.className.split(' ').filter(Boolean),name])].join(' ');},
   remove:name=>{this.className=this.className.split(' ').filter(x=>x!==name).join(' ');},
   toggle:(name,on)=>{if(on)this.classList.add(name);else this.classList.remove(name);}
  };
 }
 addEventListener(type,listener){this.listeners.set(type,listener);}
 emit(type,event={pointerType:'mouse',clientX:20,clientY:40}){this.listeners.get(type)?.(event);}
 click(){this.onclick?.();}
 checkVisibility(){return !this.hidden&&(this.parent?.checkVisibility()??true);}
 animate(frames,{duration}){
  return {frames,duration,playState:'running',
   play(){this.playState='running';},pause(){this.playState='paused';},cancel(){this.playState='idle';}};
 }
 setAttribute(){}
 setCustomValidity(){}
 get scrollHeight(){return this.children.length;}
 get lastElementChild(){return this.children.at(-1);}
 append(...nodes){for(const node of nodes){node.parent=this;this.children.push(node);}}
 prepend(...nodes){for(const node of nodes.reverse()){node.parent=this;this.children.unshift(node);}}
 replaceChildren(...nodes){this.children=[];this.append(...nodes);}
 remove(){if(this.parent)this.parent.children=this.parent.children.filter(node=>node!==this);}
 replaceWith(node){if(!this.parent)return;const i=this.parent.children.indexOf(this);this.parent.children[i]=node;node.parent=this.parent;}
 querySelector(selector){
  const match=node=>selector.startsWith('.')?node.classList.contains(selector.slice(1)):
   selector.startsWith('[data-event-id=')?node.dataset.eventId===selector.split('"')[1]:false;
  for(const node of this.children){if(match(node))return node;const inner=node.querySelector(selector);if(inner)return inner;}
  return null;
 }
 get innerText(){return [this.textContent,...this.children.map(c=>c.innerText)].filter(Boolean).join('\n');}
}

test('live action messages without dice display a single message card; roll and apply still work',()=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag)};
 globalThis.CSS={escape:value=>value};
 try{
  const named=new Map(),get=name=>{if(!named.has(name))named.set(name,new Node());return named.get(name);};
  const entries=new Node(),overlay=new Node(),journal=new Node();
  overlay.hidden=true;
  journal.querySelector=name=>name==='[data-roll-entries]'?entries:get(name);
  const root=new Node();root.diceUI={journal,overlay,toggle:new Node(),setJournal:()=>{}};
  root.querySelector=name=>name.startsWith('[data-dice-pick=')?{
   classList:{toggle(){}},querySelector:()=>new Node()
  }:get(name);
  root.querySelectorAll=()=>[];
  get('[data-dice-expression]').value='1d20';
  const dice=new DiceRuntime(root,{storage:{getItem:()=>null,setItem:()=>{}}});
  dice.setScene('scene','user');
  const action=(id,name,roll)=>({executionId:id,sceneId:'scene',userId:'user',actionName:name,actionId:id,roll});
  const fixed={...action('fixed','Пробный выпад',{total:15,dice:[]}),outcomes:[{stepId:"action",id:"hit",name:"Успех"}]};
  dice.handle({type:'actionRoll',event:fixed});
  assert.equal(overlay.classList.contains('dice-action-roll'),true);
  const [result,details]=overlay.querySelector('.dice-overlay-content').children;
  assert.equal(result.className,'dice-overlay-result');
  assert.equal(result.innerText,'15\n15');
  assert.equal(details.className,'dice-overlay-details');
  assert.equal(details.innerText,'Пробный выпад\nУспех');
  assert.equal(details.querySelector('.dice-overlay-outcome').textContent,'Успех');
  dice.handle({type:'actionMessage',index:0,message:'DC 13',event:fixed});
  assert.equal(details.innerText,'Пробный выпад\nУспех\nDC 13');
  const report={...action('report','Сводка испытателя'),outcomes:[{stepId:"action",id:"miss",name:"Неудача"}]};
  dice.handle({type:'actionMessage',index:0,message:'Испытатель · сила 16 → 20',event:report});
  const content=overlay.querySelector('.dice-overlay-content');
  assert.equal(overlay.classList.contains('dice-message-only'),true);
  assert.equal(overlay.classList.contains('dice-action-roll'),false);
  assert.equal(content.innerText,'Сводка испытателя\nНеудача\nИспытатель · сила 16 → 20');
  assert.equal(overlay.querySelector('.dice-overlay-outcome').textContent,'Неудача');
  dice.handle({type:'actionMessage',index:1,message:'HP 18/24',event:report});
  assert.equal(overlay.querySelector('.dice-overlay-message')?.textContent,'Испытатель · сила 16 → 20 · HP 18/24');
  assert.equal(content.children.length,3);
  dice.handleReceipt({type:'actionExecute'},{action:action('apply','Исцеление'),details:{changes:[{field:'stat.hp.current',before:{value:10},after:{value:12}}]}});
  assert.equal(overlay.querySelector('.dice-overlay-content').innerText,'Исцеление\nstat.hp.current: 10 → 12');
  assert.equal(overlay.querySelector('.dice-overlay-outcome'),null);
  dice.setScene('new-scene','user');
  assert.equal(overlay.hidden,true);
 }finally{globalThis.document=previousDocument;globalThis.CSS=previousCSS;}
});

function runtimeFixture(options){
 const named=new Map(),get=name=>{if(!named.has(name))named.set(name,new Node());return named.get(name);};
 const entries=new Node(),overlay=new Node(),journal=new Node();overlay.hidden=true;
 globalThis.document.body.append(overlay);
 journal.querySelector=name=>name==='[data-roll-entries]'?entries:get(name);
 const root=new Node();root.diceUI={journal,overlay,toggle:new Node(),setJournal:()=>{}};
 root.querySelector=name=>get(name);root.querySelectorAll=()=>[];get('[data-dice-expression]').value='1d20';
 const dice=new DiceRuntime(root,{storage:{getItem:()=>null,setItem:()=>{}},...options});dice.setScene('scene','user');return dice;
}

test('one result per attack for animated rolls and checks without dice, with journal and map cleanup',t=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),body:new Node('body')};
 globalThis.CSS={escape:value=>value};
 t.after(()=>{globalThis.document=previousDocument;globalThis.CSS=previousCSS;});
 t.mock.timers.enable({apis:['setTimeout']});
 let marks=0,opened=false,queued;
 const dice=runtimeFixture({animator:{setPolicy(){},setContext(){},warmup(){},enqueue(event){queued=event;return true;}}});
 dice.animation.value='all';
 dice.markCheck=()=>{marks++;return ()=>marks--;};
 dice.root.diceUI.setJournal=on=>{opened=on;};
 const side={role:'actor',name:'Тень',label:'Попадание',selected:5,modifier:4,total:9,sides:20};
 const event={executionId:'attack',sceneId:'scene',userId:'user',actionName:'Рукопашная атака',
  namedRolls:[{name:'Попадание',check:{step:'hit',sides:[side]}}],
  roll:{checkStep:'hit',total:9,dice:[{sides:20,count:1,results:[5]}]},
  outcomes:[{name:'Промах'}]};
 dice.handle({type:'actionRoll',event});
 assert.equal(dice.overlay.hidden,true);
 dice.handle({type:'actionMessage',index:0,message:'Касание тени',event});
 dice.finishAnimation(queued);
 dice.handle({type:'actionRoll',event});
 assert.equal(marks,1);assert.equal(dice.heldOverlay,null);
 assert.equal(dice.overlay.querySelector('.dice-overlay-result').innerText,'9\nd20 · 5 + 4');
 assert.match(dice.overlay.innerText,/Промах\nКасание тени/);
 assert.doesNotMatch(dice.overlay.innerText,/Попадание/);
 assert.match(dice.entries.innerText,/Попадание/);
 dice.overlay.querySelector('.dice-overlay-title').click();
 assert.ok(opened&&dice.overlay.hidden);assert.equal(marks,0);
 dice.animation.value='off';
 const second={...event,executionId:'save',userId:'other',roll:undefined,outcomes:[{name:'Успех',message:'У цели остаётся 1 хит.'}],
  namedRolls:[{name:'Стойкость',check:{threshold:10,sides:[{...side,bonus:3,bonusSides:6,total:12}]}}]};
 dice.handle({type:'actionStageEvent',event:second});
 assert.ok(dice.overlay.classList.contains('dice-action-roll'));
 assert.equal(dice.overlay.querySelector('.dice-overlay-result').innerText,'12\nd20 · 5 + 4 + 3');
 assert.match(dice.overlay.innerText,/У цели остаётся 1 хит\.[\s\S]*Сложность 10 · Добавлена к6/);
 t.mock.timers.tick(5000);
 assert.equal(marks,0);assert.equal(dice.overlay.hidden,true);
});

test('named outcomes color the live card and journal without changing ordinary messages',t=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),body:new Node('body')};
 globalThis.CSS={escape:value=>value};
 t.mock.timers.enable({apis:['setTimeout']});
 try{
  const dice=runtimeFixture();
  const event={executionId:'slip-1',sceneId:'scene',userId:'user',actionName:'Равновесие',workflowId:'sequence',
   workflowState:'waiting',outcomes:[{stepId:'outcome',id:'slip',name:'Поскользнуться',color:'#AA66CC',message:'Опора подвела'}]};
  dice.handleReceipt({type:'actionExecute'},{action:event,replayed:true});
  assert.equal(dice.overlay.hidden,true);
  dice.handle({type:'actionStageEvent',event});
  const live=dice.overlay.querySelector('.dice-overlay-content');
  assert.equal(live.querySelector('.dice-overlay-outcome').style.color,'#AA66CC');
  assert.equal(live.querySelector('.action-outcome-message').style.color,'#AA66CC');
  assert.equal(dice.entries.querySelector('.action-outcome-message').textContent,'Опора подвела');
  dice.handle({type:'actionMessage',index:0,message:'Обычное сообщение',event});
  assert.equal(live.querySelector('.action-outcome-message').textContent,'Опора подвела');
  assert.equal(live.querySelector('.dice-overlay-message').textContent,'Обычное сообщение');
  assert.equal(live.querySelector('.dice-overlay-message').style.color,undefined);
  const invalid={...event,executionId:'slip-2',outcomes:[{...event.outcomes[0],color:'var(--danger)'}]};
  dice.handle({type:'actionStageEvent',event:invalid});
  assert.equal(dice.overlay.querySelector('.dice-overlay-outcome').style.color,undefined);
 }finally{globalThis.document=previousDocument;globalThis.CSS=previousCSS;}
});

test('new roll details refresh the reading time and duplicate messages keep the deadline',t=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),body:new Node('body')};
 globalThis.CSS={escape:value=>value};
 t.mock.timers.enable({apis:['setTimeout']});
 try{
  const dice=runtimeFixture(),overlay=dice.overlay;
  const event={executionId:'shot',sceneId:'scene',userId:'user',actionName:'Одиночный выстрел',modeName:'Выстрел',
   roll:{total:34,dice:[{count:1,sides:10,results:[1]}]},outcomes:[{stepId:"action",id:"miss",name:"Неудача"}]};
  dice.handle({type:'actionRoll',event});
  assert.equal(overlay.querySelector('.dice-overlay-title').textContent,'Одиночный выстрел');
  assert.equal(dice.events[0].actionName,'Одиночный выстрел · Выстрел');
  const before=dice.overlayCard.countdown;
  assert.equal(before.duration,3000);
  assert.deepEqual(before.frames,[{transform:'scaleX(1)'},{transform:'scaleX(0)'}]);
  t.mock.timers.tick(2500);assert.equal(overlay.hidden,false);
  const message='P250: израсходован 1 патрон, осталось 14. Выстрел не поразил цель: проверка 16/100, шанс 36%. Возможны промах, пустой магазин, выбывший боец или недопустимая цель или препятствие.';
  const update={type:'actionMessage',index:0,message,event};
  dice.handle(update);
  const after=dice.overlayCard.countdown;
  assert.equal(before.playState,'idle');
  assert.equal(after.duration,5000);
  assert.equal(overlay.querySelector('.dice-overlay-result').innerText,'34\nd10 + 33');
  assert.equal(overlay.querySelector('.dice-overlay-message').textContent,message);
  t.mock.timers.tick(4000);assert.equal(overlay.hidden,false);
  dice.handle(update);
  assert.equal(dice.overlayCard.countdown,after);
  t.mock.timers.tick(999);assert.equal(overlay.hidden,false);
  t.mock.timers.tick(1);assert.equal(overlay.hidden,true);
  assert.equal(after.playState,'idle');
 }finally{globalThis.document=previousDocument;globalThis.CSS=previousCSS;}
});

test('a card appearing under the cursor keeps its timer until the mouse leaves and re-enters',t=>{
 const previousDocument=globalThis.document;
 globalThis.document={createElement:tag=>new Node(tag),body:new Node('body')};
 let now=0;
 t.mock.method(performance,'now',()=>now);
 t.mock.timers.enable({apis:['setTimeout']});
 const tick=ms=>{now+=ms;t.mock.timers.tick(ms);};
 try{
  const dice=runtimeFixture(),overlay=dice.overlay;
  const notice=id=>dice.showActionNotice({id,sceneId:'scene',userId:'user',messages:['Текст']},false);
  notice('first');overlay.emit('pointerenter');
  assert.ok(dice.overlayCard.timer);
  overlay.emit('pointermove',{pointerType:'mouse',clientX:21,clientY:40});
  assert.ok(dice.overlayCard.timer);
  tick(3000);assert.equal(overlay.hidden,true);

  notice('second');overlay.emit('pointerenter');tick(500);
  overlay.emit('pointerleave');assert.ok(dice.overlayCard.timer);
  overlay.emit('pointerenter');overlay.emit('pointermove');
  const bar=overlay.querySelector('.dice-overlay-countdown-fill'),countdown=dice.overlayCard.countdown;
  assert.equal(dice.overlayCard.timer,null);
  assert.equal(countdown.playState,'paused');
  assert.equal(bar.classList.contains('is-paused'),true);
  tick(3000);assert.equal(overlay.hidden,false);
  overlay.emit('pointerleave');
  assert.equal(dice.overlayCard.countdown,countdown);
  assert.equal(countdown.playState,'running');
  assert.equal(bar.classList.contains('is-paused'),false);
  tick(2499);assert.equal(overlay.hidden,false);
  tick(1);assert.equal(overlay.hidden,true);
 }finally{globalThis.document=previousDocument;}
});

test('Escape dismisses the latest action notice and the close button dismisses a held notice',()=>{
 const previousDocument=globalThis.document;
 const doc=new Node('document');doc.body=new Node('body');doc.createElement=tag=>new Node(tag);
 doc.querySelectorAll=selector=>selector==='.dice-total-overlay > .dice-overlay-close'
  ?doc.body.children.map(card=>card.querySelector('.dice-overlay-close')).filter(Boolean):[];
 globalThis.document=doc;
 try{
  installPopupEscape(()=>false);
  const dice=runtimeFixture();
  const notice=id=>dice.showActionNotice({id,sceneId:'scene',userId:'user',messages:['Текст']},false);
  notice('first');
  const held=dice.overlay,heldCountdown=dice.overlayCard.countdown;
  held.emit('pointerenter');held.emit('pointermove');
  notice('second');
  const latest=dice.overlay,latestCountdown=dice.overlayCard.countdown;
  const escape={key:'Escape',preventDefault(){this.defaultPrevented=true;},stopImmediatePropagation(){}};
  doc.emit('keydown',escape);
  assert.equal(escape.defaultPrevented,true);
  assert.equal(latest.hidden,true);
  assert.equal(latestCountdown.playState,'idle');
  assert.equal(held.hidden,false);
  held.querySelector('.dice-overlay-close').click();
  assert.equal(heldCountdown.playState,'idle');
  assert.equal(dice.heldOverlay,null);
  assert.deepEqual(doc.body.children,[latest]);
 }finally{globalThis.document=previousDocument;}
});

test('damage completes before the action overlay; a hovered card cannot block a subsequent local result',async()=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),createDocumentFragment:()=>new Node('fragment'),body:new Node('body')};globalThis.CSS={escape:value=>value};
 const order=[];let release,queued;
 try{
  const dice=runtimeFixture({animator:{setPolicy(){},setContext(){},warmup(){},enqueue:event=>{queued=event;return true;}},onActionQueued:id=>order.push(`queued:${id}`),onBeforeActionPresented:id=>{order.push(`damage:${id}`);return new Promise(resolve=>{release=resolve;});},onActionPresented:id=>order.push(`message:${id}`)});
  const action={executionId:'attack',sceneId:'scene',userId:'user',actionName:'Атака',actionId:'attack',roll:{total:15,dice:[{count:1,sides:20,results:[15]}]}};
  dice.handle({type:'actionRoll',event:action});assert.deepEqual(order,['queued:attack']);assert.equal(dice.overlay.hidden,true);
  const presentation=dice.finishAnimation(queued,true);assert.deepEqual(order,['queued:attack','damage:attack']);assert.equal(dice.overlay.hidden,true);
  dice.handle({type:'actionMessage',index:0,message:'−3 HP',event:action});assert.equal(dice.overlay.hidden,true);
  release(true);await presentation;assert.deepEqual(order,['queued:attack','damage:attack','message:attack']);assert.match(dice.overlay.innerText,/−3 HP/);
  const held=dice.overlay;held.emit('pointerenter');held.emit('pointermove');assert.equal(dice.overlayCard.timer,null);
  dice.showTotal({id:'manual',sceneId:'scene',userId:'user',count:1,sides:20,results:[8],total:8},true);
  assert.notEqual(dice.overlay,held);assert.equal(held.hidden,false);assert.match(held.innerText,/−3 HP/);assert.match(dice.overlay.innerText,/8/);
  assert.equal(dice.overlay.classList.contains('dice-action-roll'),false);
  assert.equal(dice.overlay.querySelector('.dice-overlay-close'),null);
  const previousCountdown=dice.heldOverlay.countdown;
  dice.handle({type:'actionMessage',index:1,message:'У цели осталось 12 HP',event:action});
  assert.match(held.innerText,/У цели осталось 12 HP/);
  assert.equal(previousCountdown.playState,'idle');
  assert.equal(dice.heldOverlay.countdown.playState,'paused');
  assert.equal(dice.heldOverlay.timer,null);
  held.emit('pointerleave');assert.ok(dice.heldOverlay.timer);
  dice.setScene('other','user');assert.equal(dice.overlay.hidden,true);assert.equal(globalThis.document.body.children.length,1);
 }finally{globalThis.document=previousDocument;globalThis.CSS=previousCSS;}
});

test('a reliable receipt or journal entry cannot swallow the first live manual animation',()=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),createDocumentFragment:()=>new Node('fragment'),body:new Node('body')};globalThis.CSS={escape:value=>value};
 try{
  const seen=[];const dice=runtimeFixture({animator:{setPolicy(){},setContext(){},warmup(){},enqueue:event=>{seen.push(event.id);return true;}}});
  const event={id:'manual',sceneId:'scene',userId:'user',count:1,sides:20,results:[12],total:12,timestamp:'2026-01-01'};
  dice.handle({type:'rollHistory',sceneId:'scene',events:[event]});
  dice.handleReceipt({type:'roll'},{sceneId:'scene',rollEvent:event,replayed:false});
  dice.handle({type:'rollEvent',sceneId:'scene',event});assert.deepEqual(seen,['manual']);assert.equal(dice.events.length,1);
  dice.setScene('other','user');
 }finally{globalThis.document=previousDocument;globalThis.CSS=previousCSS;}
});

test('a later compound announcement names the roll it must wait for',async t=>{
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),createDocumentFragment:()=>new Node('fragment'),body:new Node('body')};globalThis.CSS={escape:value=>value};
 t.after(()=>{globalThis.document=previousDocument;globalThis.CSS=previousCSS;});
 let release;
 const dice=runtimeFixture({onBeforeActionPresented:(id,afterRollId)=>{
  assert.equal(id,'wrapper');assert.equal(afterRollId,'child-roll');
  return new Promise(resolve=>{release=resolve;});
 }});
 const event={executionId:'wrapper',sceneId:'scene',userId:'user',actionName:'Серия',workflowId:'workflow'};
 dice.handle({type:'actionMessage',event,index:0,message:'Готово',afterRollId:'child-roll'});
 assert.equal(dice.overlay.hidden,true);
 release(true);await Promise.resolve();
 assert.match(dice.overlay.innerText,/Готово/);
 dice.setScene('other','user');
});

for(const sides of [20,100])test(`a d${sides} shot exchange finishes both animations before showing the cards in attack order`,async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const previousDocument=globalThis.document,previousCSS=globalThis.CSS;
 globalThis.document={createElement:tag=>new Node(tag),createDocumentFragment:()=>new Node('fragment'),body:new Node('body')};globalThis.CSS={escape:value=>value};
 t.after(()=>{globalThis.document=previousDocument;globalThis.CSS=previousCSS;});
 const queued=[],shown=[];
 let finishEffects;
 const dice=runtimeFixture({
  animator:{setPolicy(){},setContext(){},warmup(){},enqueue:event=>{queued.push(event);return true;}},
  onBeforeActionPresented:ids=>{
   assert.deepEqual(ids,['attack','counter']);
   return new Promise(resolve=>{finishEffects=resolve;});
  },
  onActionPresented:id=>shown.push(id)
 });
 t.after(()=>dice.setScene('other','user'));
 const event=(executionId,total,message)=>({executionId,sceneId:'scene',userId:'user',actionName:executionId,
  roll:{total,dice:[{count:1,sides,results:[total]}]},messages:[message]});
 const message={type:'actionExchange',sceneId:'scene',events:[event('attack',12,'Первый выстрел'),event('counter',9,'Ответный выстрел')]};
 dice.handle(message);dice.handle(message);
 assert.equal(queued.length,sides===20?1:0);
 if(queued.length)assert.deepEqual(queued[0].results,[12,9]);
 assert.equal(dice.overlay.hidden,true);
 const presentation=queued.length?dice.finishAnimation(queued[0],true):Promise.resolve();
 assert.equal(dice.overlay.hidden,true);
 finishEffects(true);await Promise.resolve();
 assert.deepEqual(shown,['attack']);
 const first=dice.overlay;
 assert.match(first.innerText,/Первый выстрел/);
 first.emit('pointerenter');first.emit('pointermove');
 t.mock.timers.tick(239);await Promise.resolve();
 assert.deepEqual(shown,['attack']);
 t.mock.timers.tick(1);await presentation;
 assert.deepEqual(shown,['attack','counter']);
 assert.equal(first.hidden,false);
 assert.equal(first.classList.contains('dice-overlay-exchange'),true);
 assert.match(first.innerText,/Первый выстрел/);
 assert.notEqual(dice.overlay,first);
 assert.equal(dice.overlay.classList.contains('dice-overlay-secondary'),true);
 assert.match(dice.overlay.innerText,/Ответный выстрел/);
 assert.doesNotMatch(dice.overlay.innerText,/Первый выстрел/);
 first.querySelector('.dice-overlay-close').click();
 assert.equal(dice.overlay.hidden,false);
});
