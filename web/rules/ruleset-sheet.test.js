import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionTargetPicker,modeStartReason,preparationBlock,fixedPriceReason,actionFeedback,actionStartBlocked,activeActionCostOptions,localActionBudgetError,localActionTargeting,selectableActionModes,actionCostPresentation,preparationModesFor,preparationQuoteAvailable,preparationQuoteText,formatActionCost,previewActionAllowed} from './ruleset-sheet.js';
import {catalogDefinitionFields} from './stat-catalog.js';

test('failed requirements remain visible and block a shot before spatial targeting',()=>{
 const empty={id:'shot',applicable:true,requirement:'Магазин пуст'};
 assert.deepEqual(selectableActionModes({modes:[empty,{id:'hidden',applicable:false}]}),[empty]);
 assert.deepEqual(actionCostPresentation({mode:empty}),{groups:[],reason:empty.requirement});
 assert.equal(actionStartBlocked({},null,{mode:empty,dynamicSpatial:true}),true);
 const stats={...empty,requirement:'Нужно больше силы',requirementUsesStats:true};
 assert.equal(actionStartBlocked({},null,{mode:stats,dynamicSpatial:true}),false);
 assert.equal(actionStartBlocked({},null,{mode:stats,dynamicSpatial:false}),true);
 assert.equal(actionStartBlocked({},null,{mode:stats,dynamicSpatial:true,onlyReaction:true}),true);
});
test('preparation checks requirements per radius even without reserving execution',()=>{
 const mode={id:'shot',applicable:true},empty={...mode,requirement:'Магазин пуст'};
 const far={radius:25,modes:[empty]},near={radius:10,modes:[mode]};
 const preview={modes:[empty],reactionQuotes:[far]};
 assert.equal(preparationModesFor(preview)[0].requirement,empty.requirement);
 assert.equal(preparationQuoteAvailable(far,'shot'),false);
 assert.equal(preparationQuoteAvailable(far),false);
 assert.match(preparationQuoteText(far,'shot'),/Магазин пуст/);
 preview.reactionQuotes.push(near);
 assert.equal(preparationModesFor(preview)[0].requirement,'');
 assert.equal(preparationQuoteAvailable(near,'shot'),true);
});

function fixture(t,accept=true){
 const oldDocument=globalThis.document;
 const node=()=>({ownerDocument:globalThis.document,hidden:false,children:[],classList:{add(){}},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;},setAttribute(){}});
 globalThis.document={createElement:node,createElementNS:node,getElementById:node,addEventListener(){}};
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

test('a filtered action waits for the current admissions and checks the chosen token',t=>{
 const {picker,executions}=fixture(t);
 picker.open('scene',action,'select(character)',{spatial:true,admission:4});
 const targets=[{characterId:'victim',tokenId:'right'}];
 picker.choose('victim','right');
 assert.deepEqual(executions,[]);
 assert.equal(picker.updateAdmissions({sceneId:'scene',seq:3,targets}),false);
 assert.equal(picker.updateAdmissions({sceneId:'elsewhere',seq:4,targets}),false);
 assert.equal(picker.updateAdmissions({sceneId:'scene',seq:4,targets}),true);
 assert.deepEqual(executions,[['scene',{...action,target:{characterId:'victim'},targetTokenId:'right'}]]);
 assert.equal(picker.updateAdmissions({sceneId:'scene',seq:4,targets}),false);
 assert.equal(executions.length,1);
});

test('only the last click may fire and a rejected target leaves the picker open',t=>{
 const {picker,executions}=fixture(t);
 picker.open('scene',action,'select(character)',{spatial:true,admission:4});
 picker.choose('victim','right');
 picker.choose('victim','wrong');
 picker.updateAdmissions({sceneId:'scene',seq:4,targets:[{characterId:'victim',tokenId:'right'}],effectBlocked:['wrong']});
 assert.deepEqual(executions,[]);
 assert.match(picker.status.textContent,/Цель недоступна из-за эффекта/);
 picker.choose('victim','out-of-range');
 assert.doesNotMatch(picker.status.textContent,/эффект/);
 picker.choose('victim','right');
 assert.deepEqual(executions,[['scene',{...action,target:{characterId:'victim'},targetTokenId:'right'}]]);
});

test('a late response cannot fire after cancellation, replacement or a token change',t=>{
 const {picker,executions}=fixture(t);
 const open=admission=>{
  picker.open('scene',action,'select(character)',{spatial:true,admission});
  picker.choose('victim','right');
 };
 const answer=(seq,tokens)=>picker.updateAdmissions({sceneId:'scene',seq,targets:[{characterId:'victim',tokenId:'right'}]},tokens);
 open(1);
 picker.close();
 assert.equal(answer(1),false);
 open(2);
 open(3);
 assert.equal(answer(2),false);
 answer(3,{right:{characterInstanceId:'other'}});
 open(4);
 answer(4,{});
 open(5);
 picker.choose();
 answer(5);
 assert.deepEqual(executions,[]);
});

test('area choice accepts only the offered token even for a nonspatial child',t=>{
 const {picker,executions}=fixture(t);
 picker.open('scene',action,'select(character)',{required:true,areaTargets:[{tokenId:'right',characterId:'victim'}]});
 picker.choose('victim','alias');
 assert.match(picker.status.textContent,/вне исходного списка/);
 picker.choose('other','right');
 assert.equal(executions.length,0);
 picker.choose('victim','right');
 assert.deepEqual(executions,[['scene',{...action,target:{characterId:'victim'},targetTokenId:'right'}]]);
});

test('a stale admission rechecks only the clicked token and keeps unrelated choices',t=>{
 const {picker,executions}=fixture(t);
 const clicked=[],targets=[{characterId:'beef',tokenId:'duplicate'},{characterId:'cafe',tokenId:'other'}];
 const recheck={capture:(tokenId,characterId)=>({characterId}),changed:id=>id==='other',send:id=>10+clicked.push(id)};
 picker.open('scene',action,'select(character)',{spatial:true,admission:10,onAdmissions:()=>recheck});
 const answer=(seq,list)=>picker.updateAdmissions({sceneId:'scene',seq,targets:list},tokens);
 answer(10,targets);
 picker.choose('cafe','other');
 assert.deepEqual(clicked,['other']);
 answer(11,[]);
 assert.equal(picker.acceptsTarget('cafe','other'),false);
 assert.equal(picker.acceptsTarget('beef','duplicate'),true);
 assert.deepEqual(executions,[]);
 picker.choose('cafe','other');
 assert.equal(answer(11,targets),false);
 answer(12,[targets[1]]);
 assert.deepEqual(executions,[['scene',{...action,target:{characterId:'cafe'},targetTokenId:'other'}]]);
 assert.equal(answer(12,targets),false);
});

test('single checks ignore changed identities, older clicks, empty space and cancellation',t=>{
 const {picker,executions}=fixture(t);
 let seq=1;
 const recheck={changed:()=>true,send:()=>++seq};
 picker.open('scene',action,'select(character)',{spatial:true,admission:seq,onAdmissions:()=>recheck});
 const answer=(seq,visible=tokens)=>picker.updateAdmissions({sceneId:'scene',seq,targets:[{characterId:'cafe',tokenId:'other'}]},visible);
 picker.choose('cafe','other');
 picker.updateAdmissions({sceneId:'scene',seq,targets:[]},tokens);
 assert.equal(seq,2);
 picker.choose('beef','duplicate');
 assert.equal(answer(2),false);
 answer(3);
 picker.choose('cafe','other');
 answer(4,{other:{characterInstanceId:'changed'}});
 picker.choose('cafe','other');
 picker.choose();
 assert.equal(answer(5),false);
 picker.choose('cafe','other');
 picker.close();
 assert.equal(answer(6),false);
 assert.deepEqual(executions,[]);
});

test('an optional action still accepts empty space when no character is eligible',t=>{
 const {picker,executions}=fixture(t);
 picker.open('scene',action,'select(character)',{admission:5});
 picker.updateAdmissions({sceneId:'scene',seq:5,targets:[]});
 picker.choose('victim');
 assert.match(picker.status.textContent,/Пустое место/);
 picker.choose();
 assert.deepEqual(executions,[['scene',action]]);
 picker.open('scene',action,'select(character)',{admission:6});
 picker.choose('victim');
 picker.choose();
 assert.equal(picker.updateAdmissions({sceneId:'scene',seq:6,targets:[{characterId:'victim'}]}),false);
 assert.deepEqual(executions,[['scene',action],['scene',action]]);
});

test('only a current admission rejection ends selection and explains the refusal',t=>{
 const {picker,executions}=fixture(t),errors=[];
 picker.onError=reason=>errors.push(reason);
 picker.open('scene',action,'select(character)',{spatial:true,admission:5});
 const error='Для этого действия нужны права ГМа';
 picker.updateAdmissions({sceneId:'scene',seq:4,error});
 assert.ok(picker.request);
 picker.updateAdmissions({sceneId:'scene',seq:5,error});
 assert.equal(picker.request,null);
 assert.deepEqual(errors,[error]);
 assert.deepEqual(executions,[]);
});

test('resource notices hide internal operation names and distinguish other failures',()=>{
 const text='Действие недоступно. Не хватает ресурса для выполнения.';
 for(const message of ['cost: недостаточно ресурсов для действия','недостаточно ресурсов для действия',budget({cost:{ammo:3}})])assert.equal(actionFeedback(message),text);
 assert.equal(actionFeedback('cost: ресурс действия недоступен: ammo_private'),'У персонажа нет нужного ресурса для этого действия.');
 assert.equal(actionFeedback('cost: cost is below resource precision'),'Не удалось рассчитать стоимость действия.');
 assert.equal(actionFeedback('cost: платное действие доступно только в свой ход'),'Платное действие доступно только в свой ход');
 assert.equal(actionFeedback('Цель недоступна'),'Цель недоступна');
 assert.equal(actionFeedback('context: Цель вне поля зрения персонажа'),'Цель вне поля зрения персонажа');
 assert.equal(actionFeedback('context: Цель недоступна'),'Выбранная цель недоступна. Выберите цель заново.');
 assert.equal(actionFeedback('context: target token is unavailable'),actionFeedback('context: Цель недоступна'));
 assert.equal(actionFeedback('context: actor token is unavailable'),'Выберите персонажа на текущей сцене.');
 assert.equal(actionFeedback('context: cost: недостаточно ресурсов для действия'),text);
 assert.match(actionFeedback('context: '),/^Не удалось выполнить действие/);
});

test('card reasons follow turn, rule requirements, scoped prices and refills',()=>{
 const sheet=structuredClone(snapshot);
 sheet.statDefinitions.time.name='Время действий (с)';
 sheet.effective.resources.time.current.value=.5;
 const mode={applicable:true,combat:{available:false,costKnown:true,costs:[{statId:'time',amount:'3/2'}]}};
 const reason=(m,t=initiative)=>modeStartReason(sheet,m,t,true,tokenFor,true);
 assert.equal(reason({...mode,requirement:'Магазин пуст'}),'Магазин пуст');
 assert.equal(reason({applicable:false,reason:'выбранный способ выполнения недоступен'}),'Условия действия не выполнены');
 assert.equal(reason(mode),'Время действий (с) · нужно 1,5, доступно 0,5');
 assert.equal(fixedPriceReason(sheet,[{time:1.5}],initiative,tokenFor,true),reason(mode));
 assert.equal(reason(mode,{inCombat:false}),'');
 sheet.effective.resources.time.current.value=3;
 mode.combat.available=true;
 assert.equal(reason(mode),'');
 assert.equal(reason(mode,{...initiative,active:'other'}),'Платное действие доступно только в свой ход');
 assert.equal(reason({combat:{costKnown:true,costs:[]}},{...initiative,active:'other'}),'');
 assert.equal(fixedPriceReason(sheet,[{time:6},{time:1}],initiative,tokenFor,true),'');
});

test('a known item shortage stays highlighted when the reason moves to the tooltip',()=>{
 const snapshot={itemDetails:{gun:{resources:[{name:'Патроны',value:'0'}]}}};
 const preview={sourceId:'gun',itemSpends:[{name:'Патроны',amount:'1'}]};
 const mode={requirement:'Магазин пуст'};
 const price=()=>actionCostPresentation({mode,preview,snapshot}).groups[0][0];
 assert.equal(price().insufficient,true);
 preview.itemSpends[0].conditional=true;
 assert.equal(price().insufficient,false);
});

test('one radius must allow both preparation and the mode, reservation is optional',()=>{
 const mode={id:'shot',applicable:true,reserveAvailable:false};
 const near={modes:[mode],preparation:{available:false}};
 const far={modes:[{...mode,requirement:'Нет патронов'}],preparation:{available:true}};
 assert.ok(preparationBlock(snapshot,[near,far],mode,false));
 assert.equal(preparationBlock(snapshot,[far],mode,false),'Нет патронов');
 near.preparation.available=true;
 assert.equal(preparationBlock(snapshot,[near,far],mode,false),'');
 assert.ok(preparationBlock(snapshot,[near],mode,true));
 assert.equal(preparationBlock(snapshot,[{preparation:{available:true},execution:{available:false}}],null,false),'');
});

test('only block new actions on definite shortages, respecting scope, refills and alternatives',()=>{
 const empty=structuredClone(snapshot);
 empty.effective.resources.ammo.current.value=0;
 const options=activeActionCostOptions(snapshot,{cost:{time:1,ammo:1}},initiative);
 assert.equal(actionStartBlocked(empty,options),true);
 assert.equal(actionStartBlocked(snapshot,options),false);
 assert.equal(actionStartBlocked(empty,options,{dynamicSpatial:true}),false);
 assert.equal(actionStartBlocked(empty,options,{onlyReaction:true}),false);
 assert.equal(actionStartBlocked(empty,[...options,{time:3}]),false);
 assert.equal(actionStartBlocked(empty,[...options,{time:'source.ap'}]),false);
 assert.equal(actionStartBlocked(empty,activeActionCostOptions(empty,{cost:{ammo:1}},{inCombat:false})),false);
 const mode={combat:{available:false},outsideCombat:{available:true}};
 assert.equal(actionStartBlocked(empty,null,{mode,initiative}),true);
 assert.equal(actionStartBlocked(empty,null,{mode,initiative:{inCombat:false}}),false);
 assert.equal(actionStartBlocked(empty,null,{mode}),false);
 assert.equal(actionStartBlocked(empty,null,{mode,initiative,dynamicSpatial:true}),false);
 assert.equal(actionStartBlocked(empty,null,{mode,initiative,onlyReaction:true}),false);
});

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
 picker.open('dead',action,'select(point)',{radiusMeters:5,areaColor:'#b9d18a'});assert.equal(picker.spatial,true);assert.equal(picker.radiusMeters,5);assert.equal(picker.areaColor,'#b9d18a');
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
 const fields=catalogDefinitionFields({v04:'range = { formula = "source.max_range", unit = "m" }\noutcomes = [{ id = "hit", name = "Hit", area = { radius = { formula = "source.blast_radius", unit = "ft" }, color = "#e39489" } }]'});
 assert.deepEqual(localActionTargeting(sheet,fields,'gun','select(point)'),{spatial:true,rangeMeters:80,radiusMeters:5*.3048,areaColor:'#e39489'});
 const circle={steps:[{kind:'target'},{kind:'call',area:{radius:{formula:'10',unit:'ft'},color:'#b9d18a'}}]};
 assert.equal(localActionTargeting(sheet,circle,'','select(point)').radiusMeters,10*.3048);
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
 const sheet={statDefinitions:definitions,effective:{resources:{stamina:{current:{value:2},initial:{value:4}},time:{current:{value:6},initial:{value:6}}}}};
 const present=(mode,inCombat,extra={})=>actionCostPresentation({mode,snapshot:sheet,initiative:{inCombat},...extra});
 assert.deepEqual(present(heavy,true),{groups:[[{text:'Выносливость −3',insufficient:true},{text:'Время −2',insufficient:false}]],reason:'Недостаточно ресурсов'});
 assert.deepEqual(present(cheap,false),{groups:[],reason:''});
 assert.deepEqual(present(cheap,false,{showFree:true}).groups,[[{text:'Без затрат'}]]);
 assert.match(present(unknown,true).reason,/проверяется/);
 assert.equal(present(cheap,undefined).groups[0][0].text,'Стоимость при выполнении');
});

test('action prices display movement in scene units and check availability in millimeters',()=>{
 const sheet={
  statDefinitions:{walk:{name:'Перемещение',movement:true},ammo:{name:'Стрелы'}},
  effective:{resources:{walk:{current:{value:4571},initial:{value:9144}}}}
 };
 const mode={combat:{costKnown:true,costs:[{statId:'walk',amount:'4572'},{statId:'ammo',amount:'1'}]}};
 const quote=unit=>actionCostPresentation({mode,snapshot:sheet,initiative:{inCombat:true},movementSettings:{unit}}).groups[0];
 assert.deepEqual(quote('ft'),[{text:'Перемещение −15 фт',insufficient:true},{text:'Стрелы −1',insufficient:false}]);
 assert.equal(quote('m')[0].text,'Перемещение −4,572 м');
 sheet.effective.resources.walk.current.value=4572;
 assert.equal(quote('ft')[0].insufficient,false);
 const fixed=actionCostPresentation({snapshot:sheet,options:[{walk:4572}],movementSettings:{unit:'cm'}});
 assert.equal(fixed.groups[0][0].text,'Перемещение −457,2 см (баз.)');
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


test('item and character prices share a group; fractional and conditional costs stay honest',()=>{
 const preview={itemSpends:[{name:'Патроны',amount:'3'},{name:'Заряд',conditional:true}]};
 const mode={combat:{costKnown:true,costs:[{statId:'time',amount:'5/2'}]},outsideCombat:{costKnown:true}};
 const sheet={...snapshot,statDefinitions:{time:{name:'Время (с)'}}};
 const present=inCombat=>actionCostPresentation({mode,preview,snapshot:sheet,initiative:{inCombat}});
 assert.deepEqual(present(true).groups[0].map(x=>x.text),['Время (с) −2,5','Патроны −3','Заряд: возможно изменение']);
 assert.deepEqual(present(false).groups[0].map(x=>x.text),['Патроны −3','Заряд: возможно изменение']);
 assert.equal(formatActionCost('1/3'),'≈0,333333');
 const result=actionCostPresentation({snapshot:sheet,preview,options:[{time:1,ammo:2},{time:'stat.speed'}]});
 assert.equal(result.groups.length,2);
 assert.deepEqual(result.groups[0].slice(0,2).map(x=>x.text),['Время (с) −1 (баз.)','ammo −2 (баз.)']);
 assert.equal(result.groups[1][0].text,'Время (с) по формуле (баз.)');
});

 test('GM Player View permits actions for the confirmed token only',()=>{
  const preview={playerPreview:true,activeTokenId:'actor'};
  assert.equal(previewActionAllowed(preview,'actor'),true);
  assert.equal(previewActionAllowed(preview,'other'),false);
  assert.equal(previewActionAllowed(preview,undefined),false);
  assert.equal(previewActionAllowed({...preview,activeTokenId:''},''),false);
  assert.equal(previewActionAllowed(preview,'actor',true),false);
  assert.equal(previewActionAllowed(preview,'actor',false,{}),false);
  assert.equal(previewActionAllowed({playerPreview:false},undefined),true);
 });
test('scene spatial settings activate targeting without range and doors use stable floor references',t=>{
 const {picker,executions}=fixture(t);
 const targeting=localActionTargeting(snapshot,{},'gun','select(character)',{spatialActionsEnabled:true});assert.equal(targeting.spatial,true);
 assert.equal(localActionTargeting(snapshot,{spatial:false},'gun','select(character)',{spatialActionsEnabled:true}).spatial,false);
 assert.equal(localActionTargeting(snapshot,{spatial:false},'gun','select(character)',{fieldOfViewEnabled:true}).spatial,true);
 const nearby=localActionTargeting(snapshot,{target_neighbor:{meters:1.524}},'gun','select(character)',{});
 picker.open('arena',action,'select(character)',nearby);
 picker.choose('target','token');
 assert.deepEqual(executions.splice(0),[['arena',{...action,target:{characterId:'target'},targetTokenId:'token'}]]);
 picker.open('dead',action,'select(door)');picker.chooseDoor(null);assert.equal(executions.length,0);picker.chooseDoor({id:'door',floorId:'floor'});assert.deepEqual(executions,[['dead',{...action,target:{doorId:'door',floorId:'floor'}}]]);
});

test('preparation uses authored maximum by default, map distance is capped, and no attack target is submitted',t=>{
 const {picker,executions}=fixture(t),sent=[];
 const prep={origin:{x:10,y:20,floorId:'f',heading:90},metersPerUnit:.1,maximum:40,minimum:1,angle:90};
 const open=()=>picker.open('arena',action,'select(point)',{preparation:prep,submit:(...args)=>{sent.push(args);return true;}});
 open();assert.match(picker.status.textContent,/40 м из 40 м/);assert.equal(picker.maximumButton.hidden,true);
 assert.equal(picker.updatePreparation({x:13,y:24,floorId:'f'}),1);
 assert.equal(picker.updatePreparation({x:10,y:20,floorId:'f'}),1);
 assert.equal(picker.choosePoint({x:13,y:24,floorId:'elsewhere'}),false);assert.equal(sent.length,0);
 picker.close();assert.equal(sent.length,0);assert.equal(picker.maximumButton.hidden,true);
 open();picker.choosePoint({x:10,y:120,floorId:'f'});assert.deepEqual(sent[0],['arena',{...action,radius:10}]);
 open();picker.choosePoint({x:1000,y:20,floorId:'f'});assert.deepEqual(sent[1],['arena',{...action,radius:40}]);
 open();picker.confirmPreparation();assert.deepEqual(sent[2],['arena',{...action,radius:40}]);
 assert.deepEqual(executions,[]);
});

test('radius preview shows server prices and result; drawn and submitted radius use same option',t=>{
 const {picker,executions}=fixture(t),sent=[];
 const quote=(radius,amount,bonus,available)=>({radius,preparation:{costKnown:true,costs:[{statId:'time',amount}],available},modes:[{id:'standard',applicable:true,combat:{costKnown:true,costs:[{statId:'time',amount:'7/2'}],available:false}}],result:{parts:[{label:'1d100'},{label:'Число',value:String(bonus)}],itemSpends:[{name:'Патроны',amount:'1'}]}});
 const prep={origin:{x:0,y:0,floorId:'f'},metersPerUnit:1,maximum:60,minimum:15,angle:90,quotes:[quote(15,'1',10,true),quote(37.5,'2',0,true),quote(60,'3',-10,false)],statDefinitions:{time:{name:'Время'}}};
 picker.open('arena',{...action,modeId:'standard'},'select(point)',{preparation:prep,submit:(...args)=>{sent.push(args);return true;}});
 assert.equal(picker.maximumButton.disabled,true);
 assert.match(picker.status.textContent,/Подготовка: Время −3/);
 assert.match(picker.status.textContent,/d100 − 10/);
 assert.equal(picker.choosePoint({x:60,y:0,floorId:'f'}),false);assert.equal(sent.length,0);
 assert.equal(picker.updatePreparation({x:35,y:0,floorId:'f'}),37.5);
 assert.match(picker.status.textContent,/Подготовка: Время −2/);
 assert.match(picker.status.textContent,/Реакция: Время −3,5/);
 assert.match(picker.status.textContent,/Патроны: −1/);
 assert.equal(picker.choosePoint({x:35,y:0,floorId:'f'}),true);
 assert.deepEqual(sent,[['arena',{...action,modeId:'standard',radius:37.5}]]);
 assert.deepEqual(executions,[]);
});

test('preparation callback updates only when snapped radius changes and resets on close',t=>{
 const {picker}=fixture(t),changes=[];
 const prep={origin:{x:0,y:0,floorId:'f'},metersPerUnit:1,maximum:40,minimum:10,angle:90,quotes:[{radius:10},{radius:25},{radius:40}]};
 picker.onPreparationChange=()=>changes.push(picker.request?.preparation.selectedRadius??null);
 picker.open('arena',action,'select(point)',{preparation:prep});
 picker.updatePreparation({x:39,y:0,floorId:'f'});picker.updatePreparation({x:25,y:0,floorId:'f'});picker.updatePreparation({x:26,y:0,floorId:'f'});picker.close();
 assert.deepEqual(changes,[40,25,null]);
 picker.open('arena',action,'select(point)',{preparation:prep});assert.equal(changes.at(-1),40);
});


test('map prompt uses compact server quote card and resets it after confirmation',t=>{
 const {picker}=fixture(t),sent=[];
 const rule={trigger:'appearance',radius:40,min_radius:10,angle:90,auto:true};
 const quote=radius=>({radius,preparation:{costKnown:true,costs:[{statId:'time',amount:'1'}],available:true},execution:{costKnown:true,costs:[]},result:{parts:[{label:'1d20'}]}});
 const prep={rule,origin:{x:0,y:0,floorId:'f'},metersPerUnit:1,maximum:40,minimum:10,angle:90,quotes:[quote(10),quote(40)]};
 picker.open('arena',action,'select(point)',{preparation:prep,submit:(...args)=>{sent.push(args);return true;}});
 assert.equal(picker.preparationCard.hidden,false);assert.equal(picker.preparationCard.children.length,2);assert.equal(picker.status.textContent,'Клик / Enter — подготовить · Esc — отмена');
 picker.choosePoint({x:10,y:0,floorId:'f'});assert.equal(sent[0][1].radius,10);assert.equal(picker.preparationCard.hidden,true);assert.equal(picker.preparationCard.children.length,0);
 picker.open('arena',action,'select(point)',{preparation:{...prep,rule:{...rule,end_turn:true}}});
 assert.equal(picker.status.textContent,'Клик / Enter — подготовить и завершить ход · Esc — отмена');
});
