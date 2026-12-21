import test from 'node:test';
import assert from 'node:assert/strict';
import {ActionShortcuts,resolveActionShortcuts,shortcutSlot} from './action-shortcuts.js';
import {applyCharacterChanges} from '../characters/characters.js';
import {currentStackAction,itemStacks,stackHotkey} from '../characters/item-stacks.js';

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
  shortcuts.buttons=[];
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

test('a consumable shortcut follows equipped copies until the stack is depleted',()=>{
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
 const shortcuts=Object.create(ActionShortcuts.prototype),classes=new Map(),key='character:hero';
 const button={label:{},source:{},setAttribute(){},classList:{toggle:(name,on)=>classes.set(name,on)}};
 Object.assign(shortcuts,{current:{key},root:{},buttons:[button]});
 const stored={instance:{inventory:[{...second,equipped:false}]},itemDetails:details,effective:{actionSources:[]}};
 shortcuts.sync({key,snapshot:stored,overrides:{1:binding}});
 assert.equal(classes.get('unavailable'),false);
 shortcuts.sync({key,snapshot:empty,overrides:{1:binding}});
 assert.equal(classes.get('unavailable'),true);
});
