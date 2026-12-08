import test from 'node:test';
import assert from 'node:assert/strict';
import {filterObjectPresets,objectActionChoices} from './object-presets.js';
import {SceneObjectEditor} from './scene-objects.js';

const entries=[{id:'door',name:'Дверь',actionIds:['open','inspect']},{id:'barrel',name:'Бочка',actionIds:['inspect']},{id:'iron',name:'Железная дверь',actionIds:['break']},{id:'rock',name:'Камень'}];
test('object catalogue combines search with an OR action filter',()=>{
 const ids=(query,filters)=>filterObjectPresets(entries,query,new Set(filters)).map(e=>e.id).sort();
 assert.deepEqual(ids('', ['inspect','break']),['barrel','door','iron']);
 assert.deepEqual(ids('ДВЕРЬ',['inspect','break']),['door','iron']);
 assert.deepEqual(ids('дверь',['inspect']),['door']);
 assert.deepEqual(ids('',[]),['barrel','door','iron','rock']);
 assert.deepEqual(ids('камень',['inspect']),[]);
});
test('object menu intersects actual action sources and object reactions, disabling workflows',()=>{
 const snapshot={permissions:{edit:true},effective:{actionSources:[{actionId:'open'},{actionId:'inspect'},{actionId:'inspect',sourceId:'lens'},{actionId:'unrelated'},{actionId:'attack'},{actionId:'break'}]},actionSelectors:{open:'select(object)',inspect:'select(object)',unrelated:'select(object)',attack:'select(character)',break:'select(object)'},actions:{open:{name:'Открыть'},inspect:{name:'Осмотреть'},break:{name:'Выбить'},attack:{name:'Атака'}},itemNames:{lens:'Лупа'}};
 const element={interaction:{availableActions:['open','inspect','break','attack','unlearned']}};
 const preview=(_snapshot,id,source)=>id==='break'?{staged:true}:source==='lens'?{modes:[{id:'quick',name:'Быстро'},{id:'slow',applicable:false}]}:undefined;
 const choices=objectActionChoices(snapshot,element,preview,()=>({}));
 assert.deepEqual(choices.map(c=>[c.source.actionId,c.source.sourceId,c.mode?.id,c.disabled]),[['open',undefined,undefined,false],['inspect',undefined,undefined,false],['inspect','lens','quick',false],['break',undefined,undefined,true]]);
 assert.match(choices.at(-1).label,/выполните из чарлиста/);
 assert.match(choices[2].label,/Лупа/);
 assert.deepEqual(objectActionChoices(snapshot,{interaction:{...element.interaction,disabled:true}},preview,()=>({})),[]);
 assert.deepEqual(objectActionChoices({...snapshot,permissions:{edit:false}},element,preview,()=>({})),[]);
});

test('switching reaction views preserves the draft and keeps same-name outcomes distinct',async t=>{
 const descendants=element=>element.children.flatMap(child=>[child,...descendants(child)]);
 const element=tag=>({tag,children:[],attributes:{},scrollTop:0,scrollLeft:0,
  get lastElementChild(){return this.children.at(-1);},
  append(...children){this.children.push(...children);},
  replaceChildren(...children){this.children=children;},
  setAttribute(name,value){this.attributes[name]=value;},
  querySelector(){return descendants(this).find(child=>child.className?.startsWith('scene-object-slot')&&child.attributes['aria-pressed']==='true');},
  addEventListener(){},showModal(){},close(){},reportValidity(){return true;},
 });
 const document=globalThis.document,storage=Object.getOwnPropertyDescriptor(globalThis,'localStorage');
 const preferences=new Map();
 globalThis.document={body:element('body'),createElement:element};
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:key=>preferences.get(key),setItem:(key,value)=>preferences.set(key,value)}});
 t.after(()=>{
  globalThis.document=document;
  if(storage)Object.defineProperty(globalThis,'localStorage',storage);
  else delete globalThis.localStorage;
 });

 const actions=[{id:'open',name:'Открыть',outcomes:[
  {stepId:'check',id:'ok',name:'Успех',conditional:true,formula:'roll >= 10'},
  {stepId:'force',id:'ok',name:'Успех'},
 ]},{id:'hover',name:'Осмотреть',outcomes:[{stepId:'action',id:'found',name:'Находка',conditional:true,formula:'true'}]}];
 let saved;
 const editor=new SceneObjectEditor({preset:true,context:()=>'campaign',toast:message=>assert.fail(message),
  read:()=>({element:{name:'Дверь',interaction:{hover:{text:'Описание двери'}}},actions}),
  save:(_context,_id,body)=>{saved=body.interaction;},
 });
 await editor.open('door');
 const toolbar=()=>editor.dialog.children.find(child=>child.className==='scene-object-toolbar');
 const [list,matrix]=toolbar().children[1].children;
 const table=()=>editor.reactions.children[0];
 const headers=()=>table().children[0].children[0].children.map(cell=>cell.children[0].textContent);
 const rows=()=>table().children[1].children;
 const buttons=container=>descendants(container).filter(child=>child.tag==='button');
 assert.deepEqual(headers(),['Действие','Исход','Реакция']);
 assert.equal(editor.cell.children[0].children[0].textContent,'Alt + наведение');
 buttons(rows()[2])[0].onclick();
 const condition=editor.cell.children[1].children[0],message=editor.cell.lastElementChild.children[0];
 condition.value='roll >= 15';condition.oninput();
 message.value='Замок открыт';message.oninput();

 matrix.onclick();
 assert.deepEqual(headers(),['Действие','Любой исход','Успех','Находка']);
 assert.equal(matrix.attributes['aria-pressed'],'true');
 assert.equal(editor.cell.lastElementChild.children[0],message);
 const successCell=rows()[1].children[2];
 assert.deepEqual(successCell.children.filter(child=>child.tag==='small').map(label=>label.textContent),['check/ok','force/ok']);
 assert.equal(rows()[2].children[2].className,'scene-object-outcome-gap');
 const [check,force]=buttons(successCell);
 assert.equal(check.attributes['aria-pressed'],'true');
 force.onclick();
 assert.equal(check.attributes['aria-pressed'],'false');
 assert.equal(editor.message.text,undefined);
 const forceMessage=editor.cell.lastElementChild.children[0];
 forceMessage.value='Дверь выбита';forceMessage.oninput();

 const search=toolbar().lastElementChild;
 search.value='осмотреть';search.oninput();
 assert.deepEqual(headers(),['Действие','Любой исход','Находка']);
 assert.equal(rows().length,2);
 buttons(rows()[1]).at(-1).onclick();
 assert.equal(editor.cell.children[1].children[0].placeholder,'true');
 const foundMessage=editor.cell.lastElementChild.children[0];
 foundMessage.value='Под дверью лежит ключ';foundMessage.oninput();
 list.onclick();
 assert.deepEqual(headers(),['Действие','Исход','Реакция']);
 assert.equal(search.value,'осмотреть');
 assert.equal(editor.cell.lastElementChild.children[0],foundMessage);
 matrix.onclick();
 await editor.savePreset();
 assert.deepEqual(saved.reactions.open,{
  conditions:{'check/ok':'roll >= 15'},outcomes:{'check/ok':{text:'Замок открыт'},'force/ok':{text:'Дверь выбита'}},
 });
 assert.deepEqual(saved.reactions.hover.outcomes,{'action/found':{text:'Под дверью лежит ключ'}});
 assert.deepEqual(saved.hover,{text:'Описание двери'});
 await editor.open('door');
 assert.deepEqual(headers(),['Действие','Любой исход','Успех','Находка']);
});
