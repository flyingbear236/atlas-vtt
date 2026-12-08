import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {itemActionsForInventory, nestInventoryFields, itemResourceEntries, itemSpendLabel, nonResourceInventoryFields} from './inventory-presentation.js';
test('item actions are selected by exact sourceId with hit before damage', () => {
 const snapshot={actionSelectors:{'knife.hit':'self','knife.damage':'self'},effective:{actionSources:[{actionId:'knife.damage',sourceId:'one'},{actionId:'knife.hit',sourceId:'two'}]},inactiveActionSources:[{actionId:'knife.hit',sourceId:'one'}]};
 assert.deepEqual(itemActionsForInventory(snapshot,'one').map(x=>x.actionId),['knife.hit','knife.damage']);
 assert.deepEqual(itemActionsForInventory(snapshot,'two').map(x=>x.actionId),['knife.hit']);
});
test('nested fields retain duplicate names under separate groups', () => {
 const tree=nestInventoryFields([{path:['магазин','прочность'],value:'40'},{path:['магазин','патроны'],value:'12'},{path:['рукоять','прочность'],value:'80'},{path:['вес'],value:'3'}]);
 assert.deepEqual(tree.fields,[{name:'вес',value:'3'}]);
 assert.deepEqual(tree.groups.get('магазин').fields.map(f=>f.name),['прочность','патроны']);
 assert.equal(tree.groups.get('рукоять').fields[0].value,'80');
});

test('declared item resources remain independent, including zero and missing fields',()=>{
 const snapshot={itemDetails:{a:{resources:[{name:'Патроны',path:['stock','loaded'],value:'0'},{name:'Резерв',path:['stock','reserve']}],fields:[{path:['stock','loaded'],value:'0'},{path:['damage'],value:'115'}]},b:{resources:[{name:'Патроны',path:['stock','loaded'],value:'5'}]},c:{fields:[{path:['charges'],value:'9'}]}}};
 assert.deepEqual(itemResourceEntries(snapshot,'a').map(x=>x.value),['0','Не задано']);
 assert.equal(itemResourceEntries(snapshot,'b')[0].value,'5');
 assert.deepEqual(itemResourceEntries(snapshot,'c'),[]);
 assert.deepEqual(nonResourceInventoryFields(snapshot,'a'),[{path:['damage'],value:'115'}]);
 assert.equal(itemSpendLabel({name:'Патроны',amount:'1'}),'Расход: Патроны — 1');
 assert.equal(itemSpendLabel({name:'Граната',amount:'1',conditional:true}),'Возможный расход: Граната — 1');
 assert.equal(itemSpendLabel({name:'Топливо',conditional:true}),'Возможно изменение: Топливо');
});
