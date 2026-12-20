import test from 'node:test';
import assert from 'node:assert/strict';
import {combatHead,combatShortcut,queueCombatHistory} from './combat-history.js';
import {historyShortcut} from './editor-history.js';

const key={ctrlKey:true,altKey:true,code:'KeyZ'};
test('combat shortcuts are separate and preserve local editing and IME',()=>{
 assert.equal(combatShortcut(key),'undo');
 assert.equal(historyShortcut(key),undefined);
 assert.equal(combatShortcut({...key,code:'KeyY'}),'redo');
 for(const patch of [{altKey:false},{ctrlKey:false},{isComposing:true},{keyCode:229},{defaultPrevented:true},{target:{isContentEditable:true}},{target:{closest:()=>true}}]){
  assert.equal(combatShortcut({...key,...patch}),undefined);
 }
});

const history={version:8,epoch:'fight',entries:[
 {id:'strike',author:'А',label:'Атака'},{id:'turn',author:'Б',label:'Передача хода'}
],cursor:1};

test('combat command identifies only the current head of the requested direction',()=>{
 const state={scene:{id:'arena'},combatHistory:history};
 assert.equal(combatHead(history,'undo').title,'Отменить · Атака · А');
 assert.equal(combatHead(history,'redo').title,'Повторить · Передача хода · Б');
 for(const [d,type,id] of [['undo','combatUndo','strike'],['redo','combatRedo','turn']]){
  assert.equal(queueCombatHistory((t,p)=>{
   assert.equal(type,t);
   assert.deepEqual(p,{sceneId:'arena',combat:{id,epoch:'fight',version:8}});
   return true;
  },state,d),true);
 }
});

test('open groups, preview, empty and blocked heads never enqueue traversal',()=>{
 const fail=()=>assert.fail('unexpected history command');
 for(const patch of [{reason:'Ожидание'},{cursor:0,boundary:'Граница'},{entries:[{id:'one',reason:'Правила изменились'}]}]){
  assert.equal(queueCombatHistory(fail,{combatHistory:{...history,...patch}},'undo'),false);
 }
 assert.equal(queueCombatHistory(fail,{playerPreview:true,combatHistory:history},'redo'),false);
 assert.equal(queueCombatHistory(fail,{},'undo'),false);
 assert.equal(combatHead({...history,cursor:0,boundary:'Граница'},'undo').reason,'Граница');
});
