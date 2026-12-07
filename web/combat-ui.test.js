import {test} from 'node:test';
import assert from 'node:assert/strict';
import {combatTokenError,effectiveCombatCost,tokenStateValue,tokenStateOperators,validTokenStateDraft,CombatSettingsDialog,tokenStateRulesByStat,tokenStateMatches,tokenStateCondition} from './combat-ui.js';
import {MapToolsRuntime} from './map-tools.js';
import {applyCharacterChanges} from './characters.js';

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
test('player end turn sends a specific authoritative turn only once, then accepts next turn',()=>{
 const r=Object.create(MapToolsRuntime.prototype),commands=[],state={scene:{id:'s'},initiative:{inCombat:true,active:'a',round:1,turnId:'one',entries:[{tokenId:'a'}]},combatHud:{canEnd:false}};
 Object.assign(r,{getState:()=>state,isGM:()=>false,queue:(type,payload)=>{commands.push({type,...payload});return true;},combatHUD:{refresh(){}}});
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

test('campaign dialog edits multiple conditions independently and sends typed values',()=>{
 class Node {
  constructor(tag){this.tagName=tag;this.children=[];this.value='';this.textContent='';}
  append(...children){this.children.push(...children);}
  replaceChildren(...children){this.children=children;}
  addEventListener(){}
  setAttribute(){}
  showModal(){this.open=true;}
  close(){this.open=false;}
 }
 const previous=globalThis.document;globalThis.document={createElement:tag=>new Node(tag),body:new Node('body')};
 try{
  const submitted=[],notices=[],dialog=new CombatSettingsDialog({save:d=>{submitted.push(structuredClone(d));return true;},toast:t=>notices.push(t)});
  const base={id:'dead',statId:'hp',operator:'<=',value:{type:'integer',value:0},label:'Умер',color:'#808080',block:true};
  const view={stats:{hp:{type:'integer',resource:true},madness:{type:'integer'},state:{type:'string'},alert:{type:'boolean'}},tokenStateDefaults:[base],overrides:{revision:7}};
  dialog.open(view,'hp',true);
  const section=()=>dialog.body.children.find(node=>node.children[0]?.textContent==='Условные состояния токенов'),picker=()=>section().children[2].children[0].children[1],editor=()=>section().children[3];
  const field=(node,title)=>node.children.find(n=>n.tagName==='label'&&n.children[0].textContent===title).children[1];
  const group=id=>editor().children.find(n=>n.children[0]?.textContent===`${id} (${id})`);
  const controls=(id,n=0)=>group(id).children[n+1].children[1];
  const fields=(id,n=0)=>controls(id,n).children.find(x=>x.className==='combat-config-section');
  const add=()=>section().children[2].children[1].onclick();
  const choose=id=>{picker().value=id;picker().onchange();};
  assert.equal(picker().value,'hp');assert.equal(dialog.body.children.length,2);
  const rollMode=field(dialog.body,'Броски в многоэтапных действиях');
  assert.equal(rollMode.value,'automatic');rollMode.value='manual';rollMode.onchange();
  const source=field(controls('hp'),'Источник');source.value='off';source.onchange();
  assert.deepEqual(dialog.draft.tokenStates,[{id:'dead',statId:'hp',disabled:true}]);
  choose('madness');add();add();assert.equal(group('madness').children.length,3);
  const numeric=field(fields('madness'),'Значение');numeric.value='3';numeric.oninput();
  const threshold=field(fields('madness',1),'Значение');threshold.value='5';threshold.oninput();
  const op=field(fields('madness',1),'Оператор');op.value='>=';op.onchange();
  choose('state');add();const text=field(fields('state'),'Значение');text.value='Vasya';text.oninput();
  choose('alert');add();const bool=field(fields('alert'),'Значение');bool.value='true';bool.onchange();
  // Every group remains accessible regardless of the add picker.
  assert.equal(editor().children.length,4);assert.equal(field(fields('madness'),'Значение').value,'3');
  const invalid=field(fields('madness'),'Значение');invalid.value='3.5';invalid.oninput();dialog.saveButton.onclick();assert.equal(submitted.length,0);assert.equal(notices.length,1);
  invalid.value='3';invalid.oninput();dialog.saveButton.onclick();assert.equal(submitted.length,1);
  const rules=submitted[0].tokenStates;assert.equal(submitted[0].revision,7);assert.equal(submitted[0].actionRollMode,'manual');
  assert.deepEqual(rules.find(r=>r.statId==='state').value,{type:'string',value:'Vasya'});
  assert.deepEqual(rules.find(r=>r.statId==='alert').value,{type:'boolean',value:true});
  assert.equal(rules.filter(r=>r.statId==='madness').length,2);
  assert.equal(rules.find(r=>r.statId==='madness'&&r.operator==='>=').value.value,5);
  assert.equal(rules.find(r=>r.id==='dead').disabled,true);
  // Save acknowledgement keeps the same modal open and replaces the revision.
  dialog.receipt(null,{...view,overrides:{...submitted[0],revision:8}},true);
  assert.equal(dialog.dialog.open,true);assert.equal(dialog.draft.revision,8);assert.equal(editor().children.length,4);
  controls('state').children.find(x=>x.textContent==='Удалить правило').onclick();
  assert.equal(group('state'),undefined);assert.equal(editor().children.length,3);
  const inherit=field(controls('hp'),'Источник');inherit.value='inherit';inherit.onchange();
  dialog.saveButton.onclick();assert.equal(submitted.length,2);assert.equal(submitted[1].revision,8);
  assert.equal(submitted[1].tokenStates.some(r=>r.statId==='state'||r.statId==='hp'),false);
  dialog.receipt('Конфликт',view,true);assert.equal(dialog.dialog.open,true);assert.equal(dialog.saveButton.disabled,false);assert.equal(dialog.feedback.textContent,'Конфликт');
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
