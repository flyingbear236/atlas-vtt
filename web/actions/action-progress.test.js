import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionProgressPanel,actionStepIntent,stopCallIntent,phaseFormula,actionTargetProgressChanged,maneuverProgressView} from './action-progress.js';
import {ActionVisualGate} from './action-visual-gate.js';
import {RollHUD,checkHistory} from './roll-hud.js';

const progress={id:'execution',version:2,stepId:'check',stepKind:'roll',canContinue:true};
const duel={...progress,stepKind:'check',name:'Удар',canCancel:false,check:{tie:'target',sides:[
 {name:'Рен',label:'Атака',role:'actor',requestId:'own',parts:[{label:'1d20'},{value:'4'}]},
 {name:'Страж',label:'Парирование',role:'target',ready:true},
]}};
test('only an offered request can send a roll or an explicit retry choice',()=>{
 const answer=(p,choice='',id='own',cancel=false)=>actionStepIntent(p,choice,cancel,'',id);
 assert.deepEqual(answer(duel),{executionId:'execution',stepId:'check',version:2,requestId:'own'});
 assert.equal(answer(duel,'','other'),null);
 assert.equal(answer(duel,'','own',true),null);
 assert.equal(answer(duel,'reroll'),null);
 const retry={...duel,stepKind:'reroll'};
 for(const choice of ['reroll','keep'])assert.equal(answer(retry,choice).choiceId,choice);
 for(const choice of ['','17','cancel'])assert.equal(answer(retry,choice),null);
 assert.equal(answer({...retry,canContinue:false},'keep'),null);
});
test('the scene HUD survives sheet rendering, folding and sync without duplicate input',t=>{
 const node=tag=>({tag,children:[],dataset:{},setAttribute(){},append(...nodes){this.children.push(...nodes);},
  get childElementCount(){return this.children.length;},replaceChildren(...nodes){this.children=nodes;},
  remove(){},querySelector(){return null;},insertBefore(child){this.append(child);},closest(){return null;}});
 const previous=globalThis.document;
 globalThis.document={createElement:node};t.after(()=>{globalThis.document=previous;});
 const slot=node(),submissions=[],hud=new RollHUD(node());
 const panel=new ActionProgressPanel(node(),{rollHUD:hud,inlineRoots:()=>[{querySelectorAll:()=>[slot]}],
   submit:(_,value)=>submissions.push(value),isPending:()=>!!submissions.length});
 panel.attach(slot,{phases:[{id:'check'},{id:'damage'}],manual:true,setStartingDisabled(){}});
 panel.setScene('arena');
 const sync=p=>panel.receive({type:'rollHistory',sceneId:'arena',pendingActions:[p]});
 sync(duel);panel.render();
 const buttons=n=>[...(n.tag==='button'?[n]:[]),...n.children.flatMap(buttons)];
 assert.equal(buttons(slot).length,0);assert.equal(panel.root.hidden,true);
 const card=hud.cards.get(duel.id);
 assert.deepEqual(card.labels.map(mark=>mark.text),['Бросок принят']);
 const stale=buttons(card.node)[1];assert.equal(stale.textContent,'Атака · 1d20 + 4');
 assert.equal(hud.fold(),true);
 sync({...duel,version:3});
 assert.equal(card.folded,true);assert.equal(buttons(card.node).length,1);
 stale.onclick();assert.equal(submissions.length,0);
 card.folded=false;hud.draw(card);
 const send=buttons(card.node)[1];send.onclick();send.onclick();
 assert.deepEqual(submissions,[{executionId:'execution',version:3,stepId:'check',requestId:'own'}]);
 const sides=duel.check.sides.map((s,i)=>({...s,requestId:undefined,ready:true,result:{total:i?15:17,selected:i?12:13,modifier:i?3:4}}));
 sync({...duel,stepKind:'reroll',version:4,canContinue:false,check:{sides,winner:'actor',retryRole:'target'}});
 assert.equal(buttons(card.node).length,1);
 assert.deepEqual(card.labels.map(mark=>mark.text),['Атака · 17','Парирование · 15']);
 panel.setScene('other');assert.equal(hud.root.hidden,true);
});
test('journal relates attempts to one price, selected die and winner',()=>{
 const lines=checkHistory({tie:'target',winner:'target',sides:[
  {name:'Рен',label:'Атака',role:'actor',sides:20,selected:13,modifier:4,total:17},
  {name:'Страж',label:'Парирование',role:'target',sides:20,first:12,second:16,mode:'best',paid:{amount:'1',name:'Удача'},selected:16,modifier:3,total:19}
 ]}).join('\n');
 assert.match(lines,/16 \+ 3 = 19/);assert.match(lines,/12 → 16 · Берём лучший · Принято 16 · 1 Удача/);
 assert.match(lines,/Победа · Страж/);
});
test('a continuation sends only execution identity, version and step identity',()=>{
 assert.deepEqual(actionStepIntent(progress),{executionId:'execution',version:2,stepId:'check'});
 assert.equal(actionStepIntent(progress,'999'),null);
 assert.equal(actionStepIntent({...progress,canContinue:false}),null);
});
test('a human choice uses the server option ID; cancellation has no extra input',()=>{
 const choice={...progress,stepKind:'choice',options:[{id:'one',name:'Один'}]};
 assert.equal(actionStepIntent(choice,'unknown'),null);
 assert.equal(actionStepIntent(choice,'one').choiceId,'one');
 assert.deepEqual(actionStepIntent({...choice,canContinue:false},'',true),{executionId:'execution',version:2,stepId:'check',cancel:true});
});

test('a call only sends an offered candidate and its allowed item',()=>{
 const call={...progress,stepKind:'call',call:{optional:true,candidates:[{id:'aim',sources:[{id:'item-a',name:'Источник'}]}]}};
 assert.equal(actionStepIntent(call,'unknown',false,'item-a'),null);
 assert.equal(actionStepIntent(call,'aim',false,'item-b'),null);
 assert.deepEqual(actionStepIntent(call,'aim',false,'item-a'),{executionId:'execution',version:2,stepId:'check',choiceId:'aim',sourceId:'item-a'});
 assert.deepEqual(stopCallIntent(call),{executionId:'execution',version:2,stepId:'check',stop:true});
 assert.equal(stopCallIntent({...call,call:{...call.call,optional:false}}),null);
});

test('spending the last round prevents a new start but still allows the paid roll',t=>{
 const oldDocument=globalThis.document;
 t.after(()=>{globalThis.document=oldDocument;});
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...nodes){this.children.push(...nodes);},replaceChildren(){this.children=[];},closest(){return null;}});
 globalThis.document={createElement:node};
 const slot=node(),identity={characterId:'hero',actionId:'shoot',sourceId:'gun'};
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>[slot]}],isPending:()=>false});
 let disabled;
 panel.attach(slot,{...identity,disabled:false,startBlocked:true,manual:true,setStartingDisabled:v=>{disabled=v;},phases:[
  {id:'attack',name:'Попадание',kind:'roll',parts:[{label:'1d20'}]},
  {id:'damage',name:'Урон',kind:'roll',parts:[{label:'1d8'}]}
 ]});
 panel.setScene('arena');
 assert.equal(disabled,true);
 const buttons=()=>slot.children[0].children.map(b=>b.disabled);
 assert.deepEqual(buttons(),[true,true]);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:progress.id,progress:{...progress,...identity,phaseId:'damage',stepName:'Урон'}});
 assert.deepEqual(buttons(),[true,false]);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:progress.id,progress:null});
 assert.deepEqual(buttons(),[true,true]);
});

test('inline phases enable only the presented step and keep cancellation on that version',t=>{
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},replaceChildren(){this.children=[];},closest(){return null;}});
 const previousDocument=globalThis.document;
 globalThis.document={createElement:node};
 const gate=new ActionVisualGate();
 t.after(()=>{globalThis.document=previousDocument;gate.clear();});
 const slot=node(),submissions=[];
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>[slot]}],
  submit:(scene,intent)=>{submissions.push({scene,intent});return true;},isPending:()=>false,notify:()=>{}});
 const identity={characterId:'hero',actionId:'sword',sourceId:'blade'};
 let first;
 panel.attach(slot,{...identity,disabled:false,manual:true,start:phase=>{first=phase.id;},setStartingDisabled:()=>{},phases:[
  {id:'aim',name:'Цель',kind:'target'},
  {id:'hit\0check',name:'Попадание',kind:'roll',parts:[{label:'1d20'}]},
  {id:'hit\0damage',name:'Урон',kind:'roll',parts:[{label:'1d8'}]},
 ]});
 panel.setScene('arena');
 const buttons=()=>slot.children[0].children;
 const disabled=()=>buttons().map(button=>button.disabled);
 assert.deepEqual(buttons().map(button=>button.children[1].textContent),['Попадание','Урон']);
 assert.deepEqual(disabled(),[false,true]);
 buttons()[0].onclick();assert.equal(first,'hit\0check');
 const start={sceneId:'arena',action:{...identity,target:{characterId:'enemy'}}};
 panel.armFirstRoll(start,first);
 const step={...progress,...identity,phaseId:'hit\0check',stepName:'Попадание'};
 const incoming={type:'actionProgress',sceneId:'arena',executionId:step.id,progress:step};
 panel.receive(incoming);
 assert.equal(panel.root.hidden,true);
 assert.deepEqual(disabled(),[false,true]);
 assert.equal(buttons()[0].children[2].textContent,'d20');
 panel.receipt(start,{action:{workflowId:step.id}});
 panel.receipt(start,{action:{workflowId:step.id},replayed:true});
 assert.equal(submissions.length,1);
 const command=submissions[0];
 assert.deepEqual(command.intent,{executionId:step.id,version:2,stepId:'check'});
 const next={...step,version:3,stepId:'damage',phaseId:'hit\0damage',stepName:'Урон',phaseResults:{'hit\0check':{total:'17'}}};
 gate.hold('roll');
 panel.receive({...incoming,progress:next,presentationId:'roll'},(id,apply)=>gate.defer(id,apply));
 panel.receipt({sceneId:command.scene,actionStep:command.intent},{actionProgress:next});
 assert.equal(panel.rows.get(step.id).stepId,'check');
 assert.deepEqual(disabled(),[true,true]);
 gate.presentNow('roll');
 assert.deepEqual(disabled(),[true,false]);
 assert.equal(buttons()[0].dataset.phaseState,'done');
 assert.equal(buttons()[0].children[2].children[0].textContent,'17');
 slot.children.at(-1).children.at(-1).children.at(-1).onclick();
 assert.deepEqual(submissions.at(-1).intent,{executionId:step.id,version:3,stepId:'damage',cancel:true});
 panel.receive({...incoming,progress:null,presentationId:'damage-roll'},(id,apply)=>gate.defer(id,apply));
 assert.equal(panel.rows.size,1);
 gate.presentNow('damage-roll');
 assert.deepEqual(disabled(),[false,true]);

 const nextStart={...start};
 panel.armFirstRoll(nextStart,first);
 const deferred={...step,id:'deferred'};
 panel.receive({...incoming,executionId:deferred.id,progress:deferred,presentationId:'intro'},(id,apply)=>gate.defer(id,apply));
 panel.receipt(nextStart,{action:{workflowId:deferred.id}});
 assert.equal(submissions.length,2);
 gate.presentNow('intro');
 assert.deepEqual(submissions.at(-1).intent,{executionId:deferred.id,version:2,stepId:'check'});
});


test('single roll uses its header, no extra phase row, and keeps last result',t=>{
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},replaceChildren(){this.children=[];},closest(){return null;}});
 const previousDocument=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previousDocument;});
 const slot=node(),submissions=[];let resume,headerDisabled;
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>[slot]}],submit:(scene,intent)=>{submissions.push(intent);return true;},isPending:()=>false,notify:()=>{}});
 const identity={characterId:'hero',actionId:'check'};
 panel.attach(slot,{...identity,disabled:false,manual:true,phases:[{id:'aim',kind:'target'},{id:'check',kind:'roll',name:'Проверка',parts:[{label:'1d20'}]}],start(){},setStartingDisabled:value=>{headerDisabled=value;},setHeaderRoll:(callback,pending)=>{resume=callback;if(callback)headerDisabled=pending;}});
 panel.setScene('arena');assert.equal(slot.children.length,0);assert.equal(headerDisabled,false);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:'execution',progress:{...progress,...identity,phaseId:'check',stepName:'Проверка'}});
 assert.equal(headerDisabled,false);assert.equal(typeof resume,'function');assert.equal(slot.children[0].className,'action-progress-inline');
 assert.equal(slot.children[0].children.at(-1).children.length,1); // only cancellation
 resume();assert.deepEqual(submissions,[{executionId:'execution',version:2,stepId:'check'}]);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:'execution',progress:null,completed:{...identity,rolls:[{name:'Проверка',total:'19'}]}});
 assert.equal(headerDisabled,false);assert.equal(resume,undefined);assert.equal(slot.children[0].textContent,'Последний результат: Проверка 19');
 panel.armFirstRoll({action:identity},'check');panel.render();assert.equal(slot.children.length,0);
});

test('phase formulas use known totals, mark partial previews and fall back to declared formula',()=>{
 assert.equal(phaseFormula({kind:'roll',parts:[{label:'1d20'},{label:'Ловкость',value:'4'}]}),'d20 + 4');
 assert.equal(phaseFormula({kind:'roll',parts:[{label:'1d20'}],notes:['Цель неизвестна']}),'≈ d20');
 assert.equal(phaseFormula({kind:'roll',formula:'dice(source.damage)'}),'dice(source.damage)');
});

 test('progress sync without an active picker is safe and only stale workflows close',()=>{
  const sync={type:'actionProgressSync',pendingActions:[{id:'execution',version:2}]};
  const aim={workflowId:'execution',workflowVersion:2};
  assert.equal(actionTargetProgressChanged(undefined,sync),false);
  assert.equal(actionTargetProgressChanged(null,sync),false);
  assert.equal(actionTargetProgressChanged({actionId:'shoot'},sync),false);
  assert.equal(actionTargetProgressChanged(aim,sync),false);
  assert.equal(actionTargetProgressChanged(aim,{...sync,pendingActions:[]}),true);
  assert.equal(actionTargetProgressChanged(aim,{...sync,pendingActions:[{id:'execution',version:3}]}),true);
  const update={type:'actionProgress',executionId:'execution',progress:{version:2}};
  assert.equal(actionTargetProgressChanged(aim,update),false);
  assert.equal(actionTargetProgressChanged(aim,{...update,progress:{version:3}}),true);
  assert.equal(actionTargetProgressChanged(aim,{...update,progress:undefined}),true);
  assert.equal(actionTargetProgressChanged(aim,{...update,executionId:'other',progress:undefined}),false);
 });

test('maneuver uses the roll card with a versioned response and hides mandatory cancellation from the player',t=>{
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},replaceChildren(){this.children=[];}});
 const previous=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previous;});
 const submissions=[];
 const panel=new ActionProgressPanel(node(),{submit:(scene,intent,progress)=>{submissions.push({scene,intent,maneuver:progress.maneuver});return true;},isPending:()=>false});
 panel.setScene('arena');
 panel.setManeuver({step:'roll',responder:'Игрок'});
 assert.equal(panel.root.children[0].children.at(-1).children.length,0);
 panel.setManeuver({id:'m',version:2,step:'roll',canAnswer:true,canCancel:false});
 const buttons=panel.root.children[0].children.at(-1).children;
 assert.equal(buttons.length,1);
 buttons[0].onclick();
 assert.deepEqual(submissions,[{scene:'arena',intent:{executionId:'m',version:2,stepId:'roll'},maneuver:true}]);
 panel.setManeuver({id:'m',version:3,step:'continue',canAnswer:true,canCancel:true,canResume:true});
 panel.root.children[0].children.at(-1).children[0].onclick();
 assert.equal(submissions.at(-1).intent.choiceId,'continue');
 panel.setScene('other');
 assert.equal(panel.root.hidden,true);
});


test('prepared reactions offer accept and decline only on their active version',()=>{
 const view={id:'m',version:7,step:'reaction',canAnswer:true,targetName:'Цель',costs:[{statId:'ap',amount:'1'}]};
 const progress=maneuverProgressView(view);
 assert.deepEqual(actionStepIntent(progress,'accept'),{executionId:'m',version:7,stepId:'reaction',choiceId:'accept'});
 assert.equal(actionStepIntent(progress,'continue'),null);
 assert.equal(actionStepIntent(maneuverProgressView({...view,obsolete:true}),'accept'),null);
 assert.equal(actionStepIntent(maneuverProgressView({...view,canAnswer:false}),'decline'),null);
 const roll=maneuverProgressView({...view,step:'reactionRoll',version:8});
 assert.equal(actionStepIntent(roll,'decline'),null);
 assert.deepEqual(actionStepIntent(roll),{executionId:'m',version:8,stepId:'reactionRoll'});
 assert.equal(maneuverProgressView({step:'waiting'}).canContinue,undefined);
});
