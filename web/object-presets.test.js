import test from 'node:test';
import assert from 'node:assert/strict';
import {filterObjectPresets,objectActionChoices} from './object-presets.js';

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
