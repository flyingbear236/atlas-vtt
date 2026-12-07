import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionProgressPanel,actionStepIntent,stopCallIntent} from './action-progress.js';
import {ActionVisualGate} from './action-visual-gate.js';

const progress={id:'execution',version:2,stepId:'check',stepKind:'roll',canContinue:true};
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
 const buttons=()=>slot.children[0].children.map(row=>row.children[0]);
 const disabled=()=>buttons().map(button=>button.disabled);
 assert.deepEqual(buttons().map(button=>button.textContent),['Попадание','Урон']);
 assert.deepEqual(disabled(),[false,true]);
 buttons()[0].onclick();assert.equal(first,'hit\0check');
 const start={sceneId:'arena',action:{...identity,target:{characterId:'enemy'}}};
 panel.armFirstRoll(start,first);
 const step={...progress,...identity,phaseId:'hit\0check',stepName:'Попадание'};
 const incoming={type:'actionProgress',sceneId:'arena',executionId:step.id,progress:step};
 panel.receive(incoming);
 assert.equal(panel.root.hidden,true);
 assert.deepEqual(disabled(),[false,true]);
 assert.equal(slot.children[0].children[0].children[1].textContent,'d20');
 panel.receipt(start,{action:{workflowId:step.id}});
 panel.receipt(start,{action:{workflowId:step.id},replayed:true});
 assert.equal(submissions.length,1);
 const command=submissions[0];
 assert.deepEqual(command.intent,{executionId:step.id,version:2,stepId:'check'});
 const next={...step,version:3,stepId:'damage',phaseId:'hit\0damage',stepName:'Урон'};
 gate.hold('roll');
 panel.receive({...incoming,progress:next,presentationId:'roll'},(id,apply)=>gate.defer(id,apply));
 panel.receipt({sceneId:command.scene,actionStep:command.intent},{actionProgress:next});
 assert.equal(panel.rows.get(step.id).stepId,'check');
 assert.deepEqual(disabled(),[true,true]);
 gate.presentNow('roll');
 assert.deepEqual(disabled(),[true,false]);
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
