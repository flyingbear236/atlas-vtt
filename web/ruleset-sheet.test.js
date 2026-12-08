import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionTargetPicker,localActionBudgetError,localActionTargeting,selectableActionModes,actionModePrice} from './ruleset-sheet.js';
import {catalogDefinitionFields} from './stat-catalog.js';

function fixture(t,accept=true){
 const oldDocument=globalThis.document;
 const node=()=>({hidden:false,append(){},setAttribute(){}});
 globalThis.document={createElement:node,getElementById:node,addEventListener(){}};
 const errors=[],executions=[];
 const picker=new ActionTargetPicker((...args)=>{executions.push(args);return accept;},message=>errors.push(message));
 t.after(()=>{picker.close();globalThis.document=oldDocument;});
 return {picker,errors,executions};
}
const action={characterId:'beef',actionId:'gun.single',actorTokenId:'actor',sourceId:'gun'};
const tokens={actor:{characterInstanceId:'beef'},duplicate:{characterInstanceId:'beef'},other:{characterInstanceId:'cafe'}};
const tokenFor=id=>tokens[id];
const initiative={inCombat:true,active:'actor',entries:[{tokenId:'actor'},{tokenId:'other'}]};
const snapshot={characterId:'beef',statDefinitions:{time:{budget:true},ammo:{budget:true}},effective:{statValues:{'stat.time.cost_multiplier':1},resources:{time:{current:{type:'number',value:6},initial:{type:'number',value:6}},ammo:{current:{type:'integer',value:2},initial:{type:'integer',value:10}}}},itemDetails:{gun:{fields:[{path:['max_range'],value:'80'},{path:['blast_radius'],value:'5'}]}}};
const budget=(fields,turn=initiative,sheet=snapshot,lookup=tokenFor,complete=true)=>localActionBudgetError(sheet,fields,turn,lookup,complete);

test('opening/cancelling targeting is entirely local; only confirmation executes',t=>{
 const {picker,executions}=fixture(t);
 picker.open('dead',action,'select(character)',{spatial:true,rangeMeters:80});
 assert.equal(picker.banner.hidden,false);assert.equal(picker.rangeMeters,80);assert.deepEqual(executions,[]);
 picker.close();assert.equal(picker.banner.hidden,true);assert.deepEqual(executions,[]);
 picker.open('dead',action,'select(character)',{spatial:true,rangeMeters:80});
 picker.choose('cafe','target');assert.equal(picker.request,null);assert.deepEqual(executions,[['dead',{...action,target:{characterId:'cafe'},targetTokenId:'target'}]]);
});
test('nonspatial character and object targets, including optional empty target',t=>{
 const {picker,executions}=fixture(t);
 picker.open('dead',action,'select(character)');picker.choose('cafe','token');
 picker.open('dead',action,'select(object)');picker.choose('element');
 picker.open('dead',action,'select(character)');picker.choose();
 assert.deepEqual(executions,[['dead',{...action,target:{characterId:'cafe'}}],['dead',{...action,target:{elementId:'element'}}],['dead',action]]);
});
test('spatial character selection does not execute on empty map; point selection submits coordinates',t=>{
 const {picker,executions}=fixture(t);
 picker.open('dead',action,'select(character)',{spatial:true});picker.choose();assert.deepEqual(executions,[]);assert.ok(picker.request);
 picker.open('dead',action,'select(point)',{radiusMeters:5,areaColor:'#AABBCC'});assert.equal(picker.spatial,true);assert.equal(picker.radiusMeters,5);assert.equal(picker.areaColor,'#AABBCC');
 const point={floorId:'floor',x:10,y:20};picker.choosePoint(point);assert.deepEqual(executions,[['dead',{...action,point}]]);assert.equal(picker.banner.hidden,true);
});
test('failed enqueue closes selection and reports the failure',t=>{
 const {picker,errors}=fixture(t,false);
 picker.open('dead',action);picker.choose('cafe');assert.equal(picker.request,null);assert.equal(picker.banner.hidden,true);assert.deepEqual(errors,['Действие недоступно']);
});
test('constant budgets enforce resources and character-based turns only in active combat',()=>{
 const fields=catalogDefinitionFields({v04:'cost = { time = 2.5, ammo = 1 }'});
 assert.equal(budget(fields),'');
 assert.match(budget(fields,{...initiative,active:'other'}),/свой ход/);
 assert.match(budget(fields,{...initiative,active:'other',entries:[{tokenId:'other'}]}),/не участвует/);
 assert.equal(budget(fields,{...initiative,active:'duplicate',entries:[{tokenId:'duplicate'},{tokenId:'other'}]}),'');
 assert.equal(budget({cost:{time:20}},{...initiative,inCombat:false,otherCombat:true,active:'other'}),'');
 assert.equal(budget({}, {...initiative,active:'other'}),'');
 assert.equal(budget({cost:{time:0}},{...initiative,active:'other'}),'');
 assert.match(budget({cost:{time:7}}),/Недостаточно/);
 assert.match(budget({cost:{time:2,ammo:2.1}}),/Недостаточно/);
 assert.equal(budget({cost:{time:6,ammo:2}}),'');
});
test('multipliers, effective maximum and ordered AND/OR options are respected',()=>{
 const slowed=structuredClone(snapshot);slowed.effective.statValues['stat.time.cost_multiplier']='10/7';
 assert.match(budget({cost:{time:5}},initiative,slowed),/Недостаточно/);
 assert.equal(budget({cost:{time:4}},initiative,slowed),'');
 slowed.effective.resources.time.initial.value=3;
 assert.match(budget({cost:{time:3}},initiative,slowed),/Недостаточно/);
 assert.equal(budget({cost:[{time:5,ammo:1},{ammo:2}]},initiative,slowed),'');
 assert.equal(budget({cost:[{time:5},{ammo:0}]},{...initiative,active:'other'},slowed),'');
 assert.match(budget({cost:[{ammo:1},{time:0}]},{...initiative,active:'other'},slowed),/свой ход/);
 slowed.effective.statValues['stat.time.cost_multiplier']=0;
 assert.equal(budget({cost:{time:6}},{...initiative,active:'other'},slowed),'');
 const boundary=structuredClone(snapshot);boundary.effective.statValues['stat.time.cost_multiplier']='1/10';boundary.effective.resources.time.current.value=.3;
 assert.equal(budget({cost:[{time:3},{ammo:0}]},{...initiative,active:'other'},boundary),'');
});
test('unknown formula, missing resources and incomplete player projection defer to the server',()=>{
 assert.equal(budget({cost:{time:'source.reload_time'}},{...initiative,active:'other'}),'');
 assert.equal(budget({cost:[{time:'source.reload_time'},{ammo:3}]}),'');
 assert.equal(budget({cost:{unknown:1}}),'');
 assert.equal(budget({cost:{time:2}},{...initiative,active:'unloaded'},snapshot,id=>id==='actor'?tokens.actor:undefined,false),'');
 assert.equal(budget({cost:{time:2}},{...initiative,active:''},snapshot,tokenFor,false),'');
 assert.match(budget({cost:{time:2}},{...initiative,active:'other'},snapshot,tokenFor,false),/свой ход/);
});
test('literal/source/stat spatial previews preserve meters and unknown formulas stay unknown',()=>{
 const sheet=structuredClone(snapshot);sheet.effective.statValues['stat.range']='25/2';
 const fields=catalogDefinitionFields({v04:'range = { formula = "source.max_range", unit = "m" }\noutcomes = [{ id = "hit", name = "Hit", area = { radius = { formula = "source.blast_radius", unit = "ft" }, color = "#123456" } }]'});
 assert.deepEqual(localActionTargeting(sheet,fields,'gun','select(point)'),{spatial:true,rangeMeters:80,radiusMeters:5*.3048,areaColor:'#123456'});
 assert.equal(localActionTargeting(sheet,{range:{formula:'stat.range',unit:'m'}},'gun','select(character)').rangeMeters,12.5);
 assert.equal(localActionTargeting(sheet,{range:{formula:'source.max_range * 2',unit:'m'}},'gun','select(character)').rangeMeters,null);
 assert.equal(localActionTargeting(sheet,{range:{formula:'250',unit:'cm'}},'gun','select(character)').rangeMeters,2.5);
 assert.equal(localActionTargeting(sheet,{},'gun','select(character)').spatial,false);
});
test('scoped costs remain payable outside combat without a turn check',()=>{
 const sheet=structuredClone(snapshot),outside={...initiative,inCombat:false,active:'other'};
 sheet.statDefinitions.ammo.costScope='always';
 assert.equal(budget({cost:{time:99,ammo:2}},outside,sheet),'');
 assert.match(budget({cost:{time:1,ammo:3}},outside,sheet),/Недостаточно/);
 assert.match(budget({cost:[{time:1},{ammo:3}]},outside,sheet),/Недостаточно/);
 assert.equal(budget({cost:{time:99}},outside,sheet),'');
 assert.match(budget({cost_scope:'always',cost:{time:99}},outside,sheet),/Недостаточно/);
 assert.equal(budget({cost_scope:'outside_combat',cost:{ammo:99}},initiative,sheet),'');
 assert.match(budget({cost_scope:'outside_combat',cost:{ammo:99}},outside,sheet),/Недостаточно/);
 assert.equal(budget({cost_scope:'combat',cost:{ammo:99}},outside,sheet),'');
 assert.match(budget({cost:{time:1,ammo:1}},{...initiative,active:'other'},sheet),/свой ход/);
 const hidden=structuredClone(sheet);delete hidden.statDefinitions.ammo;
 assert.equal(budget({cost:{ammo:99}},outside,hidden),'');
});

test('named ways show server prices and resource shortages while omitting inapplicable ways',()=>{
 const cheap={id:'wait',name:'Подождать',applicable:true,combat:{costKnown:true,available:true,costs:[{statId:'time',amount:'1'}]},outsideCombat:{costKnown:true,available:true}};
 const heavy={id:'push',name:'Ускориться',applicable:true,combat:{costKnown:true,available:false,reason:'Недостаточно ресурсов',costs:[{statId:'stamina',amount:'3'},{statId:'time',amount:'2'}]}};
 const unknown={id:'uncertain',name:'Условный способ',reason:'Условие проверяется при выполнении'};
 const modes=selectableActionModes({modes:[cheap,heavy,{id:'hidden',applicable:false},unknown]});
 assert.deepEqual(modes,[cheap,heavy,unknown]);
 const definitions={time:{name:'Время'},stamina:{name:'Выносливость'}};
 assert.deepEqual(actionModePrice(heavy,true,definitions),{price:'Выносливость: 3 + Время: 2',reason:'Недостаточно ресурсов'});
 assert.match(actionModePrice(cheap,true,definitions,'',true).reason,/свой ход/);
 assert.deepEqual(actionModePrice(cheap,false,definitions),{price:'Без затрат',reason:''});
 assert.match(actionModePrice(unknown,true,definitions).reason,/проверяется/);
 assert.equal(actionModePrice(cheap,undefined,definitions).price,'Стоимость при выполнении');
});

test('the chosen way and source survive local targeting with no trusted price in the request',t=>{
 const {picker,executions}=fixture(t);
 const selected={...action,modeId:'push'};
 picker.open('arena',selected,'select(character)',{spatial:true,modeName:'Ускориться'});
 assert.match(picker.title.textContent,/Ускориться/);
 assert.deepEqual(executions,[]);
 picker.choose('target','token');
 assert.deepEqual(executions,[['arena',{...selected,target:{characterId:'target'},targetTokenId:'token'}]]);
});

test('a staged target is required before starting even without a range',t=>{
 const {picker,executions}=fixture(t);
 picker.open('arena',action,'select(character)',{required:true});
 picker.choose();assert.deepEqual(executions,[]);
 picker.choose('target');assert.equal(executions.length,1);
});
test('choosing a target for a child invokes its continuation callback',t=>{
 const {picker,executions}=fixture(t),steps=[];
 const continuation={...action,workflowId:'series',workflowVersion:3};
 picker.open('arena',continuation,'select(character)',{spatial:true,required:true,submit:(...args)=>{steps.push(args);return true;}});
 picker.choose();assert.deepEqual(steps,[]);
 picker.choose('target','token');
 assert.deepEqual(executions,[]);
 assert.deepEqual(steps,[['arena',{...continuation,target:{characterId:'target'},targetTokenId:'token'}]]);
});
