import test from 'node:test';
import assert from 'node:assert/strict';
import {ActionShortcuts,resolveActionShortcuts,shortcutSlot} from './action-shortcuts.js';
import {applyCharacterChanges} from '../characters/characters.js';
import {currentStackAction,itemStacks,stackHotkey} from '../characters/item-stacks.js';

function shortcutFixture(t){
 const node=()=>{
  const children=[],queries=new Map(),classes=new Set(),attributes=new Map();
  return {children,style:{setProperty(key,value){this[key]=value;}},
   classList:{toggle(key,on){if(on)classes.add(key);else classes.delete(key);},contains:key=>classes.has(key),remove:key=>classes.delete(key)},
   get firstChild(){return children[0];},append(...nodes){children.push(...nodes);},replaceChildren(...nodes){children.splice(0,children.length,...nodes);},
   querySelector(key){if(!queries.has(key))queries.set(key,node());return queries.get(key);},
   setAttribute(key,value){attributes.set(key,value);},getAttribute:key=>attributes.get(key),
   cloneNode(){return Object.assign(node(),{innerHTML:this.innerHTML});},addEventListener(){},close(){}};
 };
 globalThis.document={body:node(),createElement:node,createElementNS:node,addEventListener(){}};
 globalThis.window={addEventListener(){}};
 globalThis.ResizeObserver=class{constructor(callback){this.callback=callback;}observe(el){el.resize=this.callback;}};
 t.after(()=>{delete globalThis.document;delete globalThis.window;delete globalThis.ResizeObserver;});
 return new ActionShortcuts({});
}

test('slot text and catalog icons follow each source independently, including live metadata changes',t=>{
 const shortcuts=shortcutFixture(t);
 const name='Прицельный выстрел с оптическим прицелом';
 const snapshot={actions:{
  fire:{name,shortName:'Выстрел',tags:['action.shoot']},aim:{name:'Прицеливание',shortName:'   ',tags:['action.shoot','action.aim'],primaryTag:'action.aim'},
  other:{name:'Полное название',tags:['unknown']}},
  itemNames:{a:'Винтовка',b:'Пистолет',c:'Камень'},itemDetails:{a:{primaryTag:'item.firearm'},b:{primaryTag:'item.firearm'},c:{primaryTag:'unknown'}},
  effective:{actionSources:[]}};
 const overrides={1:{actionId:'fire',sourceId:'a'},2:{actionId:'fire',sourceId:'b'},3:{actionId:'aim'},4:{actionId:'other'},5:{actionId:'fire',sourceId:'c'}};
 const sync=snapshot=>shortcuts.sync({key:'character:a',overrides,snapshot});
 sync(snapshot);
 const [first,second,innate,other,stone,empty]=shortcuts.buttons;
 assert.deepEqual(shortcuts.buttons.map(b=>b.getAttribute('aria-keyshortcuts')),['1','2','3','4','5','6']);
 assert.equal(first.label.textContent,'Выстрел');
 assert.equal(first.source.textContent,'Винтовка');
 assert.equal(second.source.textContent,'Пистолет');
 assert.equal(first.detail.icon.tag,'item.firearm');
 assert.notEqual(first.art.firstChild,second.art.firstChild);
 assert.equal(first.art.firstChild.innerHTML,second.art.firstChild.innerHTML);
 assert.equal(innate.source.textContent,'Врождённое');
 assert.equal(innate.label.textContent,'Прицеливание');
 assert.equal(innate.detail.icon.tag,'action.aim');
 assert.equal(other.label.textContent,'Полное название');
 assert.equal(other.detail.icon.tag,'effect.unknown');
 assert.equal(stone.detail.icon.tag,'item.gear');
 assert.ok(empty.classList.contains('empty'));
 assert.equal(empty.art.children.length,0);
 const original=first.art.firstChild;
 sync(applyCharacterChanges(snapshot,[{path:['actions','fire','shortName'],value:'Огонь'}]));
 assert.equal(first.label.textContent,'Огонь');
 assert.equal(first.art.firstChild,original);
 sync(applyCharacterChanges(snapshot,[{path:['actions','fire','shortName'],remove:true},{path:['itemDetails','a','primaryTag'],value:'item.ranged_weapon'}]));
 assert.equal(first.label.textContent,name);
 assert.equal(first.detail.icon.tag,'item.ranged_weapon');
 assert.equal(second.detail.icon.tag,'item.firearm');
});

test('one full-name hint follows hover and focus and stays inside a narrow dock on resize',t=>{
 const shortcuts=shortcutFixture(t),button=shortcuts.buttons[5],hint=shortcuts.hint;
 const name='Очень длинное действие '.repeat(5),source='Очень длинное название предмета '.repeat(5);
 const choice={actionId:'long',sourceId:'item'};
 shortcuts.sync({key:'one',overrides:{6:choice},snapshot:{actions:{long:{name,shortName:'Удар'}},itemNames:{item:source},effective:{actionSources:[choice]}}});
 Object.assign(button,{offsetLeft:190,offsetWidth:60});
 Object.assign(hint,{offsetParent:{clientWidth:260},offsetWidth:240});
 button.onpointerenter({pointerType:'mouse'});
 assert.equal(hint.hidden,false);
 assert.equal(hint.querySelector('strong').textContent,name);
 assert.equal(hint.querySelector('small').textContent,source);
 assert.equal(hint.style.left,'20px');
 assert.equal(button.getAttribute('aria-label'),'6 · '+name+' · '+source);
 button.onpointerleave();assert.equal(hint.hidden,true);
 button.onfocus();assert.equal(hint.hidden,false);
 button.offsetLeft=8;shortcuts.root.resize();
 assert.equal(hint.style.left,'0px');
 button.onblur();assert.equal(hint.hidden,true);
});

test('identical artwork does not change the source used on click, right click or drop',t=>{
 const shortcuts=shortcutFixture(t),first={actionId:'shoot',sourceId:'first'},second={actionId:'shoot',sourceId:'second'};
 const snapshot={actions:{shoot:{name:'Стрелять'}},effective:{actionSources:[first,second]},
  itemDetails:{first:{primaryTag:'item.firearm'},second:{primaryTag:'item.firearm'}}};
 const current={key:'character:hero',snapshot,overrides:{1:first,2:second},canAssign:true},calls=[];
 shortcuts.context=()=>current;
 shortcuts.activate=(_,choice)=>calls.push(choice);
 shortcuts.pickAction=slot=>calls.push(slot);
 shortcuts.assign=(_,slot,choice)=>calls.push([slot,choice]);
 shortcuts.sync();
 shortcuts.buttons[1].onclick();
 shortcuts.buttons[0].oncontextmenu({preventDefault(){}});
 shortcuts.buttons[2].onclick();
 shortcuts.drag={context:current.key,choice:second};
 shortcuts.buttons[5].ondrop({dataTransfer:{types:['application/x-atlas-action-shortcut']},preventDefault(){},stopPropagation(){}});
 assert.deepEqual(calls,[second,1,3,['6',second]]);
});

test('a character can override or clear one slot without changing other characters or the template',()=>{
 const pistol={actionId:'gun.fire',sourceId:'deagle'};
 const rifle={actionId:'gun.fire',sourceId:'ak'};
 const inspect={actionId:'inspect'};
 const defaults={1:pistol,2:inspect};
 const first={1:rifle,2:{actionId:''}};
 assert.deepEqual(resolveActionShortcuts(defaults,first),[rifle,null,null,null,null,null]);
 assert.deepEqual(resolveActionShortcuts(defaults,{}),[pistol,inspect,null,null,null,null]);
 assert.deepEqual(defaults,{1:pistol,2:inspect});
});

test('digit shortcuts honor the actual key, editing controls and event cancellation',()=>{
 const event={code:'Digit2',key:'2'};
 assert.equal(shortcutSlot(event),2);
 assert.equal(shortcutSlot({code:'Numpad6',key:'6'}),6);
 assert.equal(shortcutSlot({code:'Numpad6',key:'ArrowRight'}),0);
 assert.equal(shortcutSlot({...event,ctrlKey:true}),0);
 assert.equal(shortcutSlot({...event,defaultPrevented:true}),0);
 assert.equal(shortcutSlot({...event,target:{closest:()=>true}}),0);
});

test('a drop after switching characters cannot bind the old character’s item to the new one',()=>{
 const shortcuts=Object.create(ActionShortcuts.prototype),assigned=[];
 let id='first';
 shortcuts.context=()=>({key:'character:'+id,canAssign:true});
 shortcuts.assign=(context,slot,choice)=>assigned.push([context.key,slot,choice]);
 const action={actionId:'gun.fire',sourceId:'deagle'};
 id='second';
 shortcuts.save('character:first',1,action);
 assert.deepEqual(assigned,[]);
 shortcuts.save('character:second',1,action);
 assert.deepEqual(assigned,[['character:second','1',action]]);
});

test('preparations and reloads can be assigned from their titles without adding a separate drag button',()=>{
 for(const [actionId,template] of [['gun.riposte',true],['gun.reload',false]]){
  const shortcuts=Object.create(ActionShortcuts.prototype),assigned=[];
  shortcuts.buttons=[];shortcuts.hint={};
  const key=(template?'preset:':'character:')+'shooter';
  shortcuts.context=()=>({key,canAssign:true});
  shortcuts.pickSlot=(context,choice)=>assigned.push([context,choice]);
  const listeners={},row={addEventListener(type,listener){listeners[type]=listener;}};
  const heading={classList:{add(){}}},choice={actionId,sourceId:'deagle'};
  shortcuts.bind(row,{presetMode:template,characterId:'shooter'},choice,heading);
  assert.equal(heading.draggable,true);
  const data=new Map(),event={dataTransfer:{setData:(type,value)=>data.set(type,value)},stopPropagation(){}};
  heading.ondragstart(event);
  assert.deepEqual(shortcuts.drag,{context:key,choice});
  assert.equal(event.dataTransfer.effectAllowed,'copy');
  assert.equal(data.get('application/x-atlas-action-shortcut'),'action');
  heading.ondragend(event);
  assert.equal(shortcuts.drag,null);
  listeners.contextmenu({target:{closest:()=>false},preventDefault(){},stopPropagation(){}});
  assert.deepEqual(assigned,[[key,choice]]);
 }
});

test('ruleset updates and personal overrides can arrive in the same live delta',()=>{
 const pistol={actionId:'gun.fire',sourceId:'deagle'};
 const rifle={actionId:'gun.fire',sourceId:'ak'};
 const original={defaultHotkeys:{1:pistol},instance:{}};
 const patched=applyCharacterChanges(original,[
  {path:['defaultHotkeys','1'],value:rifle},
  {path:['instance','hotkeys'],value:{2:pistol}}
 ]);
 assert.deepEqual(resolveActionShortcuts(patched.defaultHotkeys,patched.instance.hotkeys),[rifle,pistol,null,null,null,null]);
 assert.deepEqual(original,{defaultHotkeys:{1:pistol},instance:{}});
});

test('a consumable shortcut follows equipped copies until the stack is depleted',t=>{
 const first={id:'smoke1',objectId:'smoke',equipped:true},second={id:'smoke2',objectId:'smoke',equipped:true};
 const choice=item=>({actionId:'smoke',sourceId:item.id});
 const details={smoke1:{stackable:true},smoke2:{stackable:true}};
 const before={instance:{inventory:[first,second]},itemDetails:details,effective:{actionSources:[choice(first),choice(second)]}};
 const binding=stackHotkey(before,choice(first));
 assert.deepEqual(binding,{actionId:'smoke',objectId:'smoke'});
 assert.equal(itemStacks(before).order[0].items.length,2);
 const after={instance:{inventory:[second]},itemDetails:details,effective:{actionSources:[choice(second)]}};
 assert.deepEqual(currentStackAction(after,binding),choice(second));
 const empty={instance:{inventory:[]},itemDetails:{},effective:{actionSources:[]}};
 assert.equal(currentStackAction(empty,binding),undefined);
 assert.equal(itemStacks(empty).byObject.has(binding.objectId),false);
 const shortcuts=shortcutFixture(t),button=shortcuts.buttons[0],key='character:hero';
 const stored={instance:{inventory:[{...second,equipped:false}]},itemDetails:details,effective:{actionSources:[]}};
 shortcuts.sync({key,snapshot:stored,overrides:{1:binding}});
 assert.equal(button.classList.contains('unavailable'),false);
 empty.hotkeyNames={'action.smoke':'Дымовая завеса','shortAction.smoke':'Дым','object.smoke':'Граната','objectTag.smoke':'item.throwable_area'};
 shortcuts.sync({key,snapshot:empty,overrides:{1:binding}});
 assert.equal(button.classList.contains('unavailable'),true);
 assert.equal(button.label.textContent,'Дым');
 assert.equal(button.source.textContent,'Граната');
 assert.equal(button.detail.icon.tag,'item.throwable_area');
});
