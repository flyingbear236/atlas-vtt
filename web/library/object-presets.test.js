import test from 'node:test';
import assert from 'node:assert/strict';
import {filterObjectPresets,objectActionChoices,objectPlacementLayer,objectAssignmentTarget} from './object-presets.js';
import {SceneRenderIndex} from '../scene/scene-content.js';
import {SceneObjectEditor,ObjectMasks} from '../scene/scene-objects.js';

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
 const [locked]=objectActionChoices(snapshot,element,()=>({modes:[{id:'key',requirement:'Нет ключа'}]}),()=>({}));
 assert.equal(locked.disabled,true);
 assert.match(locked.label,/Нет ключа/);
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

function placementFixture(){
 const floor={id:'f',order:0,opacity:1};
 const layer=(id,order,extra={})=>({id,floorId:'f',kind:'visual',order,visible:true,opacity:1,...extra});
 const layers={base:layer('base',0),furniture:layer('furniture',1),tree:layer('tree',2,{opacity:.6}),tokens:layer('tokens',3,{kind:'tokens'}),locked:layer('locked',4,{locked:true}),hidden:layer('hidden',5,{visible:false})};
 const asset=(id,layerId,extra={})=>({id,assetId:id,floorId:'f',layerId,zOrder:0,visible:true,opacity:1,transform:{x:0,y:0,width:20,height:20,rotation:0},...extra});
 const state={floors:{f:floor},layers,elements:{chest:asset('chest','furniture'),tree:asset('tree','tree')}};
 return {state,asset};
}
test('placement honors the layer lock as a default and prefers unlocked layers for automatic placement',()=>{
 const {state}=placementFixture();
 assert.equal(objectPlacementLayer(state,'f','furniture').id,'furniture');
 assert.equal(objectPlacementLayer(state,'f','locked').id,'locked');
 for(const id of ['tokens','hidden','missing'])assert.equal(objectPlacementLayer(state,'f',id).id,'tree');
 state.layers.tree.locked=true;state.layers.furniture.opacity=0;state.layers.base.locked=true;
 assert.equal(objectPlacementLayer(state,'f','tokens').id,'locked');
});
test('assignment uses deepest visible editable candidate and Shift selects top candidate',()=>{
 const {state}=placementFixture();const index=new SceneRenderIndex();
 const pick=(threshold=85,top=false,sample=()=>255)=>objectAssignmentTarget(state,'f',10,10,index,sample,threshold,top);
 assert.equal(pick().target.id,'chest');assert.equal(pick(85,true).target.id,'tree');
 assert.equal(pick(60).target.id,'tree');
 state.layers.tree.opacity=1;assert.equal(pick().target.id,'tree');
 assert.equal(pick(85,false,e=>e.id==='tree'?0:255).target.id,'chest');
 state.layers.tree.locked=true;assert.equal(pick().target,null);
 assert.equal(pick(85,false,e=>e.id==='tree'?128:255).target.id,'chest');
 assert.equal(pick(85,false,e=>e.id==='tree'?null:255).loading,true);
 state.layers.tree.visible=false;assert.equal(pick().target.id,'chest');
 state.elements.chest.interaction={disabled:true};assert.equal(pick().target,null);
});
test('multiple translucent blockers accumulate; opacity and ordering use actual pixel alpha',()=>{
 const {state,asset}=placementFixture();state.layers.tree.locked=true;
 state.elements.tree2=asset('tree2','tree',{zOrder:1});state.elements.tree3=asset('tree3','tree',{zOrder:2});
 const index=new SceneRenderIndex(),pick=threshold=>objectAssignmentTarget(state,'f',10,10,index,()=>255,threshold);
 assert.equal(pick(85).target,null); // 1 - .4^3 = .936
 assert.equal(pick(95).target.id,'chest');
 state.elements.tree3.opacity=0;assert.equal(pick(85).target.id,'chest'); // 1 - .4^2 = .84
 const result=objectAssignmentTarget(state,'f',10,10,index,()=>128,70);
 assert.equal(result.target.id,'chest');
});
test('upper-floor images can occlude without becoming assignment targets',()=>{
 const {state,asset}=placementFixture();state.floors.upper={id:'upper',order:1,opacity:1,opacityWhenViewedFromBelow:1};
 state.layers.roof={id:'roof',floorId:'upper',kind:'visual',order:0,opacity:1,visible:true};
 state.elements.roof=asset('roof','roof',{floorId:'upper'});const index=new SceneRenderIndex();
 const pick=()=>objectAssignmentTarget(state,'f',10,10,index,()=>255,85);
 assert.equal(pick().target,null);state.floors.upper.opacityWhenViewedFromBelow=.2;assert.equal(pick().target.id,'chest');
});
test('markers have geometry-based interaction without a bitmap; assignment samples cached alpha bytes',()=>{
 const masks=new ObjectMasks(1024,256,true),element={assetId:'',interaction:{},transform:{x:0,y:0,width:20,height:10,rotation:0}};
 assert.equal(masks.hit(element,undefined,10,5),true);assert.equal(masks.hit(element,undefined,21,5),false);
 const a={id:'art'};masks.entries.set(a.id,{w:2,h:1,alpha:new Uint8Array([3]),coverage:new Uint8Array([40,220]),bytes:3});
 const image={...element,assetId:a.id};assert.equal(masks.coverageAt(image,a,2,5),40);assert.equal(masks.coverageAt(image,a,18,5),220);
 const budget={remaining:0,deferred:false};assert.equal(masks.coverageAt({...image,assetId:'unknown'},{id:'unknown'},1,1,()=>assert.fail('mask requested after budget exhausted'),budget),null);assert.equal(budget.deferred,true);
});
