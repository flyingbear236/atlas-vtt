import {test} from 'node:test';
import assert from 'node:assert/strict';
import {presetDraft,presetDraftChanged,presetSavePayload} from './preset-sheet.js';
const n=value=>({type:'integer',value});
function fixture(){
 const preset={id:'skeleton',name:'Skeleton',stats:{ammo:n(20)},actionIds:['bite'],effectIds:['accuracy'],inventory:[{id:'bow',objectId:'bow',equipped:true}]};
 const snapshot={preset,statDefinitions:{ammo:{type:'integer',kind:'resource',default:n(10)},accuracy:{type:'integer',default:n(0)},computed:{type:'integer'}},statFields:{ammo:{base:20},accuracy:{base:0}},effective:{stats:{accuracy:n(2),computed:n(8)},resources:{ammo:{initial:n(20),current:n(20)}},actionIds:['bite','shoot']}};
 const draft=presetDraft(snapshot,{base:snapshot,name:'Skeleton',stats:{...snapshot.effective.stats},resourceInitial:{ammo:n(20)},actionIds:['bite','shoot']});
 return {snapshot,draft};
}
test('preview does not promote effective bonuses, formula outputs or granted actions to overrides',()=>{
 const {draft}=fixture();assert.equal(presetDraftChanged(draft),false);assert.deepEqual(presetSavePayload(draft).stats,{ammo:n(20)});assert.deepEqual(presetSavePayload(draft).actionIds,['bite']);assert.deepEqual(draft.stats.accuracy,n(0));
 draft.name='Renamed';assert.deepEqual(presetSavePayload(draft).stats,{ammo:n(20)});
});
test('explicit zero and empty inventory are saved without mutating snapshot',()=>{
 const {draft,snapshot}=fixture();draft.resourceInitial.ammo=n(0);draft.inventory=[];draft.effectIds=[];draft.stats.accuracy=n(3);assert.equal(presetDraftChanged(draft),true);
 const payload=presetSavePayload(draft);assert.deepEqual(payload.stats,{ammo:n(0),accuracy:n(3)});assert.deepEqual(payload.inventory,[]);assert.deepEqual(payload.effectIds,[]);assert.equal(snapshot.preset.inventory.length,1);assert.deepEqual(snapshot.preset.stats,{ammo:n(20)});
});
test('reset of explicit base removes only that override',()=>{const {draft}=fixture();delete draft.resourceInitial.ammo;assert.deepEqual(presetSavePayload(draft).stats,{});});
test('template hotkeys preserve the exact source and send an empty table when the last default is cleared',()=>{
 const {snapshot}=fixture();
 snapshot.preset.hotkeys={1:{actionId:'shoot',sourceId:'bow'}};
 const draft=presetDraft(snapshot,{base:snapshot,name:'Skeleton',stats:{...snapshot.effective.stats},resourceInitial:{ammo:n(20)}});
 assert.equal(Object.hasOwn(presetSavePayload(draft),'hotkeys'),false);
 draft.hotkeys[1]={actionId:'shoot',sourceId:'second_bow'};
 assert.deepEqual(presetSavePayload(draft).hotkeys,{1:{actionId:'shoot',sourceId:'second_bow'}});
 delete draft.hotkeys[1];
 assert.equal(presetDraftChanged(draft),true);
 assert.deepEqual(presetSavePayload(draft).hotkeys,{});
 assert.equal(snapshot.preset.hotkeys[1].sourceId,'bow');
});
