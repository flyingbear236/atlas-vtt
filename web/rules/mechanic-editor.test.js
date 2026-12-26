import {test} from 'node:test';
import assert from 'node:assert/strict';
import {MechanicDraft,MechanicEditor,manualAreaEdits} from './mechanic-editor.js';

const row=(path,raw,text=raw)=>({path:path.split('.'),raw,text});
test('short_name is an optional string independent of the full action name',()=>{
 const draft=new MechanicDraft({kind:'action',id:'aim',fields:[row('name','"Прицелиться"','Прицелиться'),row('short_name','"Цель"','Цель')]});
 assert.equal(draft.text('short_name'),'Цель');
 draft.setText('short_name','Прицел');
 assert.deepEqual(draft.payload().fields,[{path:['short_name'],value:'"Прицел"'}]);
 draft.setText('short_name','');
 assert.deepEqual(draft.payload().fields,[{path:['short_name'],value:null}]);
 assert.equal(draft.text('name'),'Прицелиться');
});

test('action panic policy writes TOML booleans and removes the field for automatic detection',()=>{
 const draft=new MechanicDraft({kind:'action',id:'alarm',fields:[row('threat','true')]});
 let config;
 MechanicEditor.prototype.actionFields.call({field(parent,d,path,label,options){if(path==='threat')config=options;},group(){}},draft);
 assert.equal(config.type,'boolean');
 assert.deepEqual(config.options.map(([value])=>value),['','true','false']);
 draft.setText('threat','false',true);
 assert.deepEqual(draft.payload().fields,[{path:['threat'],value:'false'}]);
 draft.setText('threat','',true);
 assert.deepEqual(draft.payload().fields,[{path:['threat'],value:null}]);
});
test('effect threat is a TOML boolean independent of the tick formula',()=>{
 const draft=new MechanicDraft({kind:'effect',id:'burning',fields:[row('kind','"periodic"','periodic'),row('apply.formula','"value - 1"','value - 1')]});
 for(const value of ['true','false']){
  draft.setText('threat',value,true);
  assert.deepEqual(draft.payload().fields,[{path:['threat'],value}]);
 }
});
test('field patches preserve untouched exact integer and sibling formula',()=>{
 const draft=new MechanicDraft({kind:'action',id:'test',fields:[row('cost','9223372036854775807'),row('area.radius.formula','"source.radius"','source.radius'),row('area.radius.unit','"m"','m')]});
 draft.setText('area.radius.formula','3');
 assert.deepEqual(draft.payload(),{kind:'action',id:'test',fields:[{path:['area','radius','formula'],value:'"3"'}]});
 draft.setText('area.radius.formula','source.radius');assert.equal(draft.edits.size,0);
});
test('removing a group removes its pending nested edits without touching siblings',()=>{
 const draft=new MechanicDraft({kind:'action',id:'test',fields:[row('grant','{apply={}}'),row('grant.apply.formula','"value - 2"','value - 2'),row('area','{message="miss"}')]});
 draft.setText('grant.apply.formula','value + 1');draft.removeGroup('grant');
 assert.equal(draft.hasGroup('grant'),false);assert.equal(draft.hasGroup('area'),true);
 assert.deepEqual(draft.payload().fields,[{path:['grant'],value:null}]);
 draft.showGroup('grant');assert.equal(draft.hasGroup('grant'),true);assert.equal(draft.edits.size,0);
});
test('new groups and quoted string literals round-trip as field edits',()=>{
 const draft=new MechanicDraft({kind:'effect',id:'burn',fields:[]});draft.showGroup('area_defaults');
 draft.setText('area_defaults.color','#aa0000');draft.setText('area_defaults.visible','false',true);draft.setText('apply.formula','value + "текст"');
 assert.deepEqual(draft.payload().fields.map(f=>f.value),['"#aa0000"','false',JSON.stringify('value + "текст"')]);
 draft.removeGroup('area_defaults');assert.equal(draft.edits.size,1);
});
test('aura settings reopen as typed nested fields and can be reverted to a static circle',()=>{
 const settings={radiusMeters:1,durationMs:-1,color:'#b9d18a',visible:true,tickAt:'',aura:{trigger:'enter',repeat:'interval',intervalMs:1200,includeSelf:false}};
 const draft=new MechanicDraft({kind:'effect',id:'burn',fields:[]});
 for(const e of manualAreaEdits(settings))draft.set(e.path,e.raw,e.text);
 assert.equal(draft.text('area_defaults.aura.trigger'),'enter');
 assert.equal(draft.text('area_defaults.aura.interval_ms',true),'1200');
 assert.equal(draft.text('area_defaults.aura.include_self',true),'false');
 const saved=new MechanicDraft({kind:'effect',id:'burn',fields:[row('area_defaults.aura','{}'),...draft.edits.values()]});
 for(const e of manualAreaEdits({...settings,aura:null}))saved.set(e.path,e.raw,e.text);
 assert.deepEqual(saved.payload().fields,[{path:['area_defaults','aura'],value:null}]);
});
test('manual placement defaults are typed and phase can be cleared',()=>{
 const settings={radiusMeters:4.5,durationMs:-1,color:'#b9d18a',visible:false,tickAt:'',retainOnExit:true};
 const edits=manualAreaEdits(settings);assert.deepEqual(edits.map(e=>e.raw),['4.5','-1','"#b9d18a"','false',null,'true']);
 assert.throws(()=>manualAreaEdits({...settings,color:'#123456'}));
 const crossing=manualAreaEdits({...settings,crossingEffects:[{event:'move',effect:'slow',previewText:'На {duration} с'}]}).at(-1);
 assert.equal(crossing.raw,'[{ event = "move", effect = "slow", preview_text = "На {duration} с" }]');
 assert.throws(()=>manualAreaEdits({...settings,durationMs:0}));assert.throws(()=>manualAreaEdits({...settings,radiusMeters:Infinity}));assert.throws(()=>manualAreaEdits({...settings,tickAt:'bad'}));
});
test('apply lists preserve order and support reverting or deleting a single original table',()=>{
 const original=[{path:'actor.stat.hp.current',formula:'value - 2'}];
 const draft=new MechanicDraft({kind:'action',id:'test',fields:[{...row('apply','{ path = "actor.stat.hp.current", formula = "value - 2" }'),applyEntries:original}]});
 const edits=draft.applyEntries('apply');edits.push({path:'target.stat.hp.current',formula:'if(value > 0, value + 1, 0)'});
 draft.setApplyEntries('apply',edits);assert.deepEqual(draft.applyEntries('apply'),edits);
 assert.deepEqual(draft.payload().fields,[{path:['apply'],value:'[{ path = "actor.stat.hp.current", formula = "value - 2" }, { path = "target.stat.hp.current", formula = "if(value > 0, value + 1, 0)" }]'}]);
 draft.setApplyEntries('apply',edits.slice().reverse());assert.equal(draft.applyEntries('apply')[0].path,'target.stat.hp.current');
 draft.setApplyEntries('apply',original);assert.equal(draft.edits.size,0);
 draft.setApplyEntries('apply',[]);assert.deepEqual(draft.payload().fields,[{path:['apply'],value:null}]);assert.deepEqual(draft.applyEntries('apply'),[]);
 draft.setApplyEntries('apply',original);assert.equal(draft.edits.size,0);
});
test('named ways can replace a base price in the same draft',()=>{
 const draft=new MechanicDraft({kind:'action',id:'move',fields:[row('cost','{time=1}')]});
 const raw='{ normal = { name = "Обычный", cost = { time = 1 } }, quick = { name = "Быстрый", when = "stat.trained", cost = {} } }';
 draft.setText('cost','',true);
 draft.setText('modes',raw,true);
 assert.deepEqual(draft.payload().fields,[{path:['cost'],value:null},{path:['modes'],value:raw}]);
});
