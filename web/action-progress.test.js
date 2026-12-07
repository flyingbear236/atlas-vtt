import {test} from 'node:test';
import assert from 'node:assert/strict';
import {actionStepIntent,stopCallIntent} from './action-progress.js';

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
