import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {searchCharacterSheet,normalizeSheetSearch} from './character-search.js';
import {buildSheet,normalizeLayout} from './character-sheet-layout.js';

const entries=[
 {key:'stat:strength',type:'stat',name:'Сила',group:'Атрибуты'},
 {key:'stat:defense',type:'stat',name:'Защита',group:'Защита'},
 {key:'stat:hidden',type:'stat',name:'Защита скрытая',ui:{visibility:'hidden'}},
 {key:'stat:technical',type:'stat',name:'Защита техническая',ui:{visibility:'technical'}},
 {key:'stat:conditional',type:'stat',name:'Защита условная',ui:{visibility:'conditional'},condition:false},
 {key:'action:shoot',type:'action',name:'Выстрел',group:'Атаки'},
 {key:'action:reload',type:'action',name:'Перезарядка',group:'Атаки'},
 {key:'action:hidden',type:'action',name:'Выстрел скрытый'},
 {key:'action:legacy',type:'action',name:'Защитная стойка'},
];
const snapshot={
 effective:{actionSources:[{actionId:'shoot',sourceId:'bow'},{actionId:'shoot',sourceId:'crossbow'},{actionId:'reload',sourceId:'crossbow'},{actionId:'hidden',sourceId:'bow'}]},
 inactiveActionSources:[{actionId:'reload',sourceId:'bow'}],
 actionSelectors:{shoot:{},reload:{},hidden:{},legacy:{}},
 actions:{shoot:{v04:{}},reload:{v04:{}},hidden:{v04:{}},legacy:{}},
 instance:{inventory:[{id:'bow',objectId:'bow.long',equipped:false},{id:'crossbow',objectId:'crossbow',equipped:true}]},
 itemNames:{bow:'Длинный лук',crossbow:'Арбалет'},
 characterEffects:[{id:'accuracy',sourceKind:'item',sourceId:'bow',sourceName:'Длинный лук',name:'Меткий стрелок',state:'inactive'},{id:'shield',sourceKind:'character',name:'Защита',state:'active'},{id:'flame',sourceKind:'character',name:'Огнём',description:'Сожжение',formula:'stat.fire + 2'}],
};
const layout=buildSheet(normalizeLayout({version:1,hidden:['action:hidden'],tabs:[{id:'custom',name:'Личное',sections:[{id:'custom-section',name:'Особые',collapsed:true,items:['stat:defense']}]}]}),entries);
const search=(query,data=snapshot)=>searchCharacterSheet(data,layout,entries,query);

test('item name finds only the matching action source, including unequipped sources and inactive effects',()=>{
 const result=search('  ЛУК  ');
 assert.equal(result.count,4);
 assert.deepEqual(result.items.map(x=>x.id),['bow']);
 assert.deepEqual(result.actionGroups.map(g=>[g.sourceId,g.choices.map(c=>c.actionId)]),[['bow',['shoot','reload']]]);
 assert.equal(result.effects[0].state,'inactive');
});
test('action-name search returns every distinct matching source but no unrelated actions',()=>{
 const result=search('выстрел');
 assert.deepEqual(result.actionGroups.map(g=>[g.sourceId,g.choices.map(c=>c.actionId)]),[['bow',['shoot']],['crossbow',['shoot']]]);
 assert.equal(result.count,2);
});
test('global layout includes collapsed and custom sections but respects all visibility rules',()=>{
 const result=search('защит');
 assert.deepEqual(result.stats,['stat:defense']);
 assert.deepEqual(result.fallbackActions,['action:legacy']);
 assert.deepEqual(result.effects.map(e=>e.id),['shield']);
 assert.equal(result.count,3);
 assert.deepEqual(search('особые').stats,['stat:defense']);
});
test('case, ё, partial IDs, original effect description/formula search and empty result',()=>{
 assert.equal(normalizeSheetSearch('  ОГНЁМ '),'огнем');
 for(const query of ['огнем','сожж','stat.fire'])assert.deepEqual(search(query).effects.map(e=>e.id),['flame']);
 assert.deepEqual(search('stren').stats,['stat:strength']);
 assert.equal(search('несуществующее').count,0);
});
test('effect membership changes when a snapshot changes; numeric updates alone preserve membership',()=>{
 const before=search('лук');
 const changed={...snapshot,characterEffects:snapshot.characterEffects.map(e=>({...e,value:2}))};
 assert.equal(search('лук',changed).signature,before.signature);
 assert.notEqual(search('лук',{...snapshot,characterEffects:[]}).signature,before.signature);
});
