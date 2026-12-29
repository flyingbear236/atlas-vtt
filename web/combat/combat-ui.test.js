import {test} from 'node:test';
import assert from 'node:assert/strict';
import {waitingForCombatants,cycleBlock,combatTokenError,tokenMovementError,effectiveCombatCost,tokenStateValue,tokenStateOperators,validTokenStateDraft,CombatSettingsPanel,tokenStateRulesByStat,tokenStateMatches,tokenStateCondition,CombatHUD} from './combat-ui.js';
import {turnArrowGeometry} from '../tokens/token-renderer.js';
import {CombatTracker,combatLinkValues,previousTurnBlock} from './combat-tracker.js';
import {MapToolsRuntime} from '../map/map-tools.js';
import {applyCharacterChanges} from '../characters/characters.js';

test('excluded and conditionally blocked tokens are blocked only during combat',()=>{
 const token={id:'a',characterInstanceId:'hero'},state={initiative:{inCombat:true,entries:[{tokenId:'a'}]},characterDisplays:{hero:{combatStatus:{label:'Исчерпано',block:true}}}};
 assert.equal(combatTokenError(state,token),'Исчерпано');state.characterDisplays.hero.combatStatus.block=false;assert.equal(combatTokenError(state,token),'');
 state.initiative.entries=[];assert.match(combatTokenError(state,token),/не участвует/);
 state.initiative.inCombat=false;assert.equal(combatTokenError(state,token),'');
});
test('cost overrides use the matching authoritative revision; stale sheets do not reject',()=>{
 const state={initiative:{settingsRevision:2}},fields={cost:{ap:2}},sheet={combatSettingsRevision:2,combatCostOverrides:{free:{},strike:{mana:1}}};
 assert.deepEqual(effectiveCombatCost(sheet,fields,state,'free'),{});assert.deepEqual(effectiveCombatCost(sheet,fields,state,'strike'),{mana:1});assert.deepEqual(effectiveCombatCost(sheet,fields,state,'normal'),fields.cost);
 state.initiative.settingsRevision++;assert.equal(effectiveCombatCost(sheet,fields,state,'strike'),undefined);
 const next=applyCharacterChanges(sheet,[{path:['combatSettingsRevision'],value:3},{path:['combatCostOverrides','strike'],value:{ap:1}},{path:['combatRefills'],value:{ap:'never'}}]);
 assert.deepEqual(effectiveCombatCost(next,fields,state,'strike'),{ap:1});assert.equal(next.combatRefills.ap,'never');assert.equal(sheet.combatSettingsRevision,2);
});
test('quick start requires the GM and sends only one start until receipt',()=>{
 const state={initiative:{entries:[]}},commands=[];
 let gm=false;
 const tools=Object.assign(Object.create(MapToolsRuntime.prototype),{
  getState:()=>state,isGM:()=>gm,queue:(type,payload)=>{commands.push({type,...payload});return true;},
  combatTracker:{pick(){},refresh(){}},refreshMovementControls(){},
 });
 assert.equal(tools.startBattle(),false);
 gm=true;state.initiative.otherCombat=true;assert.equal(tools.startBattle(),false);
 state.initiative.otherCombat=false;assert.equal(tools.startBattle(),true);assert.equal(tools.startBattle(),false);
 assert.deepEqual(commands,[{type:'initiativeUpdate',initiativeCommand:{operation:'start'}}]);
 tools.initiativeReceipt(commands[0].initiativeCommand,'rejected');assert.equal(tools.startBattle(),true);
 state.initiative.inCombat=true;tools.initiativeReceipt(commands[1].initiativeCommand,null);
 assert.equal(tools.startBattle(),false);
});

test('GM battle start opens once after both confirmation and map update, in either order',()=>{
 for(const receiptFirst of [true,false]){
  const state={scene:{id:'s'},initiative:{}},opened=[];
  const tools=Object.assign(Object.create(MapToolsRuntime.prototype),{
   getState:()=>state,isGM:()=>true,queue:()=>true,
   combatTracker:{pick(){},refresh(){}},refreshMovementControls(){},
   openBattle:id=>{opened.push(id);tools.syncBattleStart();},
  });
  const receipt=()=>tools.initiativeReceipt({operation:'start'},null);
  const update=()=>{state.initiative.inCombat=true;};
  tools.startBattle();
  (receiptFirst?receipt:update)();tools.syncBattleStart();
  assert.deepEqual(opened,[]);
  (receiptFirst?update:receipt)();tools.syncBattleStart();tools.syncBattleStart();
  assert.deepEqual(opened,['s']);
  assert.equal(tools.pendingStart,false);
 }
});
test('rejected starts, other scenes and player previews do not take over the panel',()=>{
 for(const reason of ['rejected','scene','preview','remote']){
  const state={scene:{id:'s'},initiative:{}};
  const tools=Object.assign(Object.create(MapToolsRuntime.prototype),{
   getState:()=>state,isGM:()=>!state.playerPreview,queue:()=>true,
   combatTracker:{pick(){},refresh(){}},refreshMovementControls(){},
   openBattle:()=>assert.fail(reason)
  });
  if(reason!=='remote')tools.startBattle();
  state.initiative.inCombat=true;
  if(reason==='scene')state.scene.id='other';
  if(reason==='preview')state.playerPreview=true;
  tools.initiativeReceipt({operation:'start'},reason==='rejected'?'rejected':null);
  tools.syncBattleStart();
  assert.ok(!tools.pendingStart);
 }
});
test('picking a participant again opens its sheet without another add command or moving the camera',()=>{
 const calls=[],tracker=Object.assign(Object.create(CombatTracker.prototype),{
  tools:{isGM:()=>true,initiative:cmd=>calls.push(cmd)},root:{hidden:false},picking:true,roster:new Set(['a']),
  focusActor:(entry,center)=>calls.push({entry,center}),
 });
 tracker.addActor('a');tracker.addActor('b');
 assert.deepEqual(calls,[{entry:{tokenId:'a'},center:false},{operation:'add',tokenId:'b'}]);
});

test('only a newly started combat without a roster waits for participants',()=>{
 assert.ok(waitingForCombatants({inCombat:true,entries:[]}));
 for(const turn of [{},{inCombat:true,round:1},{inCombat:true,active:'a'},{inCombat:true,entries:[{tokenId:'a'}]}]){
  assert.equal(waitingForCombatants(turn),false);
 }
});

test('cycle start waits for all scores and at least one eligible participant',()=>{
 const r=Object.create(MapToolsRuntime.prototype),commands=[],entry={tokenId:'a',needsRoll:true};
 const initiative={inCombat:true,rolling:true,round:4,entries:[entry,{tokenId:'b',waiting:true}]};
 Object.assign(r,{getState:()=>({scene:{id:'s'},initiative}),isGM:()=>true,queue:(type,payload)=>{commands.push(payload.initiativeCommand);return true;},combatHUD:{refresh(){}},combatTracker:{refresh(){}}});
 assert.match(cycleBlock(initiative),/бросков/);assert.equal(r.finishTurn(),false);
 entry.needsRoll=false;entry.waiting=true;
 assert.match(cycleBlock(initiative),/Нет допущенных/);assert.equal(r.finishTurn(),false);
 entry.waiting=false;
 assert.equal(cycleBlock(initiative),'');assert.equal(r.finishTurn(),true);assert.equal(r.finishTurn(),false);
 assert.deepEqual(commands,[{operation:'next',tokenId:'',round:4,turnId:''}]);
});

test('player end turn sends a specific authoritative turn only once, then accepts next turn',()=>{
 const r=Object.create(MapToolsRuntime.prototype),commands=[],state={scene:{id:'s'},initiative:{inCombat:true,active:'a',round:1,turnId:'one',entries:[{tokenId:'a'}]},combatHud:{canEnd:false}};
 Object.assign(r,{getState:()=>state,isGM:()=>false,queue:(type,payload)=>{commands.push({type,...payload});return true;},combatHUD:{refresh(){}},combatTracker:{refresh(){}}});
 assert.equal(r.finishTurn(),false);state.combatHud.canEnd=true;assert.equal(r.finishTurn(),true);assert.equal(r.finishTurn(),false);
 assert.deepEqual(commands[0].initiativeCommand,{operation:'next',tokenId:'a',round:1,turnId:'one'});
 state.initiative.turnId='two';state.initiative.round=2;r.refreshCombatHUD();assert.equal(r.finishTurn(),true);assert.equal(commands.length,2);
});


test('token state input preserves scalar types and rejects invalid comparisons',()=>{
 const stats={madness:{type:'integer'},ratio:{type:'number'},state:{type:'string'},alert:{type:'boolean'}};
 assert.deepEqual(tokenStateValue('integer','3'),{type:'integer',value:3});
 assert.equal(tokenStateValue('integer','3.5'),null);
 assert.equal(tokenStateValue('integer','9007199254740992'),null);
 assert.equal(tokenStateValue('number',''),null);
 assert.equal(tokenStateValue('number','Infinity'),null);
 assert.deepEqual(tokenStateValue('number','0.25'),{type:'number',value:.25});
 assert.deepEqual(tokenStateValue('string','3'),{type:'string',value:'3'});
 assert.deepEqual(tokenStateValue('string',''),{type:'string',value:''});
 assert.deepEqual(tokenStateValue('boolean','false'),{type:'boolean',value:false});
 assert.deepEqual(tokenStateOperators('boolean').map(([op])=>op),['==','!=']);
 assert.equal(tokenStateOperators('integer').length,6);
 const rule={id:'vasya',statId:'state',operator:'==',value:tokenStateValue('string','Vasya'),label:'Ebat ti Vasya',color:'#ffff00',block:false};
 assert.equal(validTokenStateDraft(rule,stats),true); // omitted zero priority from Go JSON
 assert.equal(validTokenStateDraft({...rule,operator:'>'},stats),false);
 assert.equal(validTokenStateDraft({...rule,value:tokenStateValue('integer','3')},stats),false);
 assert.equal(validTokenStateDraft({...rule,priority:null},stats),false);
 assert.equal(validTokenStateDraft({...rule,priority:1000001},stats),false);
 assert.equal(validTokenStateDraft({...rule,value:tokenStateValue('string','x'.repeat(4001))},stats),false);
 assert.equal(validTokenStateDraft({id:'vasya',statId:'state',disabled:true},stats),true);
});

test('turn arrow follows the camera ray and disappears as the token enters the viewport',()=>{
 const viewport={w:800,h:600},camera={x:0,y:0,scale:2},token={x:200,y:-50,size:10};
 const above=turnArrowGeometry(camera,viewport,token);
 assert.deepEqual([Math.round(above.x),Math.round(above.y),above.angle],[400,14,-Math.PI/2]);
 const shifted=turnArrowGeometry({...camera,x:-100},viewport,token);
 assert.deepEqual([Math.round(shifted.x),Math.round(shifted.y),shifted.angle],[543,14,Math.atan2(-400,200)]);
 const right=turnArrowGeometry(camera,viewport,{...token,x:500,y:160});
 assert.equal(Math.round(right.x),786);
 assert.ok(right.y>300&&right.y<320);
 assert.equal(turnArrowGeometry({...camera,y:-48},viewport,token),null);
 const corner=turnArrowGeometry(camera,viewport,{x:-4,y:-4,size:10});
 assert.ok(corner.x>14&&corner.x<30);
});

test('combat presentation changes queue independently and reconcile without a panel save',()=>{
 const tools=Object.create(MapToolsRuntime.prototype),commands=[];
 Object.assign(tools,{isGM:()=>true,pendingCombatOptions:{},refreshCombatSettings(){},queue:(type,payload)=>{commands.push({type,...payload});return true;}});
 tools.setCombatOption('actionRollMode','manual');
 tools.setCombatOption('actionRollMode','automatic');
 tools.setCombatOption('turnIndicator','arrow');
 assert.deepEqual(commands.map(c=>c.initiativeCommand),[
  {operation:'combatOptions',actionRollMode:'manual'},{operation:'combatOptions',turnIndicator:'arrow'},
 ]);
 tools.initiativeReceipt(commands[0].initiativeCommand,'rejected');
 assert.deepEqual(tools.pendingCombatOptions,{turnIndicator:'arrow'});
 tools.initiativeReceipt(commands[1].initiativeCommand,null);
 assert.deepEqual(tools.pendingCombatOptions,{});
});

test('combat settings autosave typed rules and merge edits made while saving',()=>{
 class Node {
  constructor(tag){this.tagName=tag;this.children=[];this.value='';this.textContent='';}
  append(...children){this.children.push(...children);}
  replaceChildren(...children){this.children=children;}
  setAttribute(){}
 }
 const previous=globalThis.document;globalThis.document={createElement:tag=>new Node(tag)};
 try{
  const submitted=[],panel=new CombatSettingsPanel({mount:new Node('section'),save:data=>{submitted.push(data);return true;}});
  const base={id:'dead',statId:'hp',operator:'<=',value:{type:'integer',value:0},label:'Умер',color:'#808080',block:true};
  const view={stats:{hp:{type:'integer',resource:true},madness:{type:'integer'},state:{type:'string'},alert:{type:'boolean'}},tokenStateDefaults:[base],overrides:{revision:7}};
  panel.update(view,true);
  const section=()=>panel.body.children.find(node=>node.children[0]?.textContent==='Условные состояния токенов');
  const picker=()=>section().children[2].children[0].children[1],editor=()=>section().children[3];
  const field=(node,title)=>node.children.find(n=>n.tagName==='label'&&n.children[0].textContent===title).children[1];
  const group=id=>editor().children.find(n=>n.children[0]?.textContent===`${id} (${id})`);
  const controls=(id,n=0)=>group(id).children[n+1].children[1];
  const fields=(id,n=0)=>controls(id,n).children.find(x=>x.className==='combat-config-section');
  const add=()=>section().children[2].children[1].onclick();
  const choose=id=>{picker().value=id;picker().onchange();};
  assert.equal(picker().value,'hp');assert.equal(panel.refills.hidden,true);assert.equal(panel.costs.hidden,true);
  const source=field(controls('hp'),'Источник');source.value='off';source.onchange();
  assert.deepEqual(submitted[0],{revision:7,tokenStates:[{id:'dead',statId:'hp',disabled:true}],refills:{},costs:{}});
  choose('madness');add();add();assert.equal(group('madness').children.length,3);
  const numeric=field(fields('madness'),'Значение');numeric.value='3';numeric.oninput();
  const threshold=field(fields('madness',1),'Значение');threshold.value='5';threshold.oninput();
  const op=field(fields('madness',1),'Оператор');op.value='>=';op.onchange();
  choose('state');add();const text=field(fields('state'),'Значение');text.value='Vasya';text.oninput();
  choose('alert');add();const bool=field(fields('alert'),'Значение');bool.value='true';bool.onchange();
  assert.equal(editor().children.length,4);assert.equal(field(fields('madness'),'Значение').value,'3');
  const invalid=field(fields('madness'),'Значение');invalid.value='3.5';invalid.onchange();
  assert.equal(submitted.length,1);
  panel.receipt(null);
  panel.update({...view,overrides:{...submitted[0],revision:8}},true);
  assert.match(panel.feedback.textContent,/Проверьте/);assert.equal(submitted.length,1);
  invalid.value='3';invalid.onchange();assert.equal(submitted.length,2);
  const rules=submitted[1].tokenStates;assert.equal(submitted[1].revision,8);
  assert.deepEqual(rules.find(r=>r.statId==='state').value,{type:'string',value:'Vasya'});
  assert.deepEqual(rules.find(r=>r.statId==='alert').value,{type:'boolean',value:true});
  assert.equal(rules.filter(r=>r.statId==='madness').length,2);
  assert.equal(rules.find(r=>r.statId==='madness'&&r.operator==='>=').value.value,5);
  assert.equal(rules.find(r=>r.id==='dead').disabled,true);
  panel.update({...view,overrides:{...submitted[1],revision:9}},true);panel.receipt(null);
  assert.equal(panel.draft.revision,9);assert.equal(editor().children.length,4);
  controls('state').children.find(x=>x.textContent==='Удалить правило').onclick();
  assert.equal(group('state'),undefined);assert.equal(editor().children.length,3);
  const inherit=field(controls('hp'),'Источник');inherit.value='inherit';inherit.onchange();
  assert.equal(submitted.length,3);assert.equal(submitted[2].revision,9);
  panel.update({...view,overrides:{...submitted[2],revision:10}},false);panel.receipt(null);
  assert.equal(submitted.length,4);assert.equal(submitted[3].revision,10);
  assert.equal(submitted[3].tokenStates.some(r=>r.statId==='state'||r.statId==='hp'),false);
  panel.receipt('Конфликт');assert.equal(panel.saving,false);assert.equal(panel.feedback.textContent,'Конфликт');
  assert.equal(panel.refills.hidden,false);assert.equal(panel.costs.hidden,false);
 } finally{if(previous===undefined)delete globalThis.document;else globalThis.document=previous;}
});


test('stat card rules merge campaign overrides, show multiple matches, and stop matching on recovery',()=>{
 const dead={id:'dead',statId:'hp',operator:'==',value:{type:'integer',value:0},label:'Dead',color:'#808080',block:true};
 const dying={id:'dying',statId:'hp',operator:'<',value:{type:'integer',value:10},label:'Dying',color:'#ff0000'};
 const state={id:'vasya',statId:'state',operator:'==',value:{type:'string',value:'Vasya'},label:'Vasya',color:'#ffff00'};
 const groups=tokenStateRulesByStat({tokenStateDefaults:[dead],overrides:{tokenStates:[{...dead,label:'Здох'},dying,state]}});
 assert.equal(groups.get('hp').length,2);assert.equal(groups.get('hp')[0].label,'Здох');
 assert.equal(groups.get('hp').filter(r=>tokenStateMatches(r,{type:'integer',value:0})).length,2);
 assert.equal(groups.get('hp').filter(r=>tokenStateMatches(r,{type:'integer',value:5})).length,1);
 assert.equal(groups.get('hp').filter(r=>tokenStateMatches(r,{type:'integer',value:12})).length,0);
 assert.equal(tokenStateMatches(state,{type:'string',value:'Vasya'}),true);
 assert.equal(tokenStateMatches({...state,disabled:true},{type:'string',value:'Vasya'}),false);
 assert.equal(tokenStateCondition(state),'== "Vasya"');
});

test('blocking states prevent realtime movement and lift as soon as the state clears',()=>{
 const token={id:'a',characterInstanceId:'c'};
 const state={initiative:{inCombat:false},characterDisplays:{c:{combatStatus:{label:'Обездвижен',block:true}}}};
 assert.equal(tokenMovementError(state,token),'Обездвижен');
 state.characterDisplays.c.combatStatus.block=false;
 assert.equal(tokenMovementError(state,token),'');
});

test('HUD pages are bounded to four resources and preview reserves only actual preparation costs',async()=>{
 const {combatResourcePages,preparationResourcePreview}=await import('./combat-ui.js');
 assert.deepEqual(combatResourcePages(Array.from({length:10},(_,i)=>i)).map(p=>p.length),[4,4,2]);
 const quote={preparation:{costKnown:true,available:true,costs:[{statId:'time',amount:'3/2'}]},execution:{costKnown:true,costs:[{statId:'time',amount:'2'},{statId:'mana',amount:'1'}]}};
 assert.deepEqual(preparationResourcePreview(quote),[{id:'time',cost:1.5,allowed:true}]);
 assert.deepEqual(preparationResourcePreview({...quote,modes:[{id:'shot',requirement:'Магазин пуст'}]}),[{id:'time',cost:1.5,allowed:false}]);
 assert.deepEqual(preparationResourcePreview(quote,true),[{id:'time',cost:3.5,allowed:true},{id:'mana',cost:1,allowed:true}]);
});


test('combat HUD introduction and active styling are role-independent, without granting player controls',()=>{
 const makeHUD=(gm,canEnd)=>{
  const state={scene:{id:'s'},initiative:{inCombat:false},combatHud:{canEnd,resources:[]}};
  const classes=new Set(),node=()=>({hidden:false,children:[],textContent:'',replaceChildren(...items){this.children=items;}});
  const hud=Object.assign(Object.create(CombatHUD.prototype),{
   getState:()=>state,isGM:()=>gm,root:{hidden:true,classList:{toggle(name,on){if(on)classes.add(name);else classes.delete(name);}}},
   mode:node(),turn:node(),status:node(),find:node(),resourceRows:new Map(),resources:node(),resourceBox:node(),nav:node(),dots:node(),end:node(),finish:node(),actionBox:node(),options:node(),
   collapse(){},showPage(){},stopIntro(){},intro(){this.intros++;},applyPreview(){},intros:0,
  });
  return {state,hud,classes};
 };
 for(const gm of [true,false]){
  const {state,hud}=makeHUD(gm,false);
  hud.refresh();
  state.initiative={inCombat:true,round:0,entries:[]};
  hud.refresh();
  assert.equal(hud.turn.textContent,'Ведущий добавляет токены в бой');
  assert.equal(hud.find.hidden,true);
  assert.equal(hud.intros,1);assert.equal(hud.end.hidden,true);assert.equal(hud.finish.hidden,!gm);
  assert.equal(hud.options.hidden,true);
  state.initiative.round=1;
  hud.refresh();
  if(!gm)assert.equal(hud.turn.textContent,'Ход другого участника');
  assert.equal(hud.intros,1);
 }
 for(const [gm,canEnd] of [[true,true],[false,true],[false,false]]){
  const {state,hud,classes}=makeHUD(gm,canEnd);
  hud.refresh();
  state.initiative={inCombat:true,round:1,turnId:'one',active:'a',entries:[{tokenId:'a',name:'A'}]};
  hud.refresh();assert.equal(hud.intros,1);assert.equal(hud.root.hidden,false);
  assert.equal(hud.finish.hidden,!gm);
  assert.equal(hud.actionBox.hidden,!gm&&!canEnd);
  assert.equal(hud.end.textContent,'Завершить ход');
  assert.equal(classes.has('is-own-turn'),canEnd);assert.equal(hud.end.hidden,!canEnd);
  assert.equal(hud.turn.textContent,canEnd&&!gm?'Твой ход · A':'Ход: A');
  assert.equal(hud.find.hidden,false);
  state.initiative.turnId='two';hud.refresh();assert.equal(hud.intros,1);
  state.initiative.maneuver={};hud.refresh();assert.equal(hud.end.disabled,true);
  delete state.initiative.maneuver;hud.refresh();assert.equal(hud.end.disabled,false);
  state.initiative.inCombat=false;hud.refresh();assert.equal(hud.root.hidden,true);
  state.initiative.inCombat=true;hud.refresh();assert.equal(hud.intros,2);
  state.scene.id='other';hud.refresh();assert.equal(hud.intros,2);
 }
 const {state,hud}=makeHUD(true,true);
 state.initiative={inCombat:true,round:2,turnId:'existing',active:'a',entries:[{tokenId:'a',name:'A'}]};
 hud.refresh();assert.equal(hud.intros,0); // joining a running battle is not its beginning
});

test('battle links show persisted overlays, local effects and campaign policies',()=>{
 const state={initiative:{actionRollMode:'manual',turnIndicator:'arrow'},resourceOverlays:[{enabled:true},{enabled:false}]};
 assert.deepEqual(combatLinkValues(state,'temporary'),['Не учитывается','Не задан','Только временные','Стрелочка','1 из 4','Бросок на каждый этап']);
 assert.deepEqual(combatLinkValues({},'off'),['Не учитывается','Не задан','Не отображать','Подсветка','Не отображать','Автоподсчёт']);
});

test('previous turn cannot undo unrelated actions or cross a locked history boundary',()=>{
 const combatHistory={cursor:1,entries:[{turnAdvance:true},{label:'Передача хода'}]};
 assert.equal(previousTurnBlock({combatHistory}),'');
 combatHistory.cursor=2;
 assert.ok(previousTurnBlock({combatHistory}));
 combatHistory.cursor=1;combatHistory.reason='Заблокировано';
 assert.equal(previousTurnBlock({combatHistory}),'Заблокировано');
 assert.ok(previousTurnBlock({}));
});
