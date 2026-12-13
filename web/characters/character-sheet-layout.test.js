import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {buildSheet,normalizeLayout,moveEntry,sheetStatGroup,resolveSheetTab,removeSheetTab} from './character-sheet-layout.js';
const entries=[{key:'stat:hp',type:'stat',name:'Health',resource:true},{key:'stat:power',type:'stat',name:'Power',resource:false,group:'Атрибуты'},{key:'action:slash',type:'action',name:'Slash',group:'Атаки'}];
test('default layout groups deterministically and contains four built-in tabs',()=>{
 const result=buildSheet(normalizeLayout(null),entries);
 assert.deepEqual(result.tabs.map(t=>t.id),['stats','actions','inventory','effects']);
 assert.equal(resolveSheetTab(result),'actions');
 assert.equal(result.tabs[0].sections.find(s=>s.name==='Характеристики').items[0],'stat:hp');
 assert.equal(result.tabs[1].sections.find(s=>s.name==='Атаки').items[0],'action:slash');
});
test('a saved starting tab wins, and deleting Actions falls back to its neighbor without losing entries',()=>{
 const layout=normalizeLayout({version:1,defaultTab:'stats',tabs:[
  {id:'stats'},{id:'actions',sections:[{id:'one',items:['action:slash']}]},{id:'user:combat'},{id:'inventory'},{id:'effects'},
 ]});
 assert.equal(resolveSheetTab(layout),'stats');
 assert.equal(resolveSheetTab(layout,'inventory'),'inventory');
 const deleted=normalizeLayout(JSON.parse(JSON.stringify(removeSheetTab(layout,'actions'))));
 assert.equal(deleted.tabs.some(tab=>tab.id==='actions'),false);
 assert.equal(resolveSheetTab(deleted),'stats');
 delete deleted.defaultTab;
 assert.equal(resolveSheetTab(deleted),'user:combat');
 const built=buildSheet(deleted,[...entries,{key:'action:new',type:'action',name:'New'}]);
 assert.deepEqual(built.tabs.find(tab=>tab.id==='user:combat').sections.flatMap(section=>section.items),['action:slash','action:new']);
 assert.equal(resolveSheetTab(removeSheetTab(deleted,'user:combat')),'inventory');
 const actionsLast=normalizeLayout({version:1,tabs:[{id:'stats'},{id:'inventory'},{id:'effects'},{id:'actions'}]});
 assert.equal(resolveSheetTab(removeSheetTab(actionsLast,'actions')),'effects');
});
test('movement, new definitions and corrupted layout',()=>{
 let layout=normalizeLayout(null);layout.tabs[0].sections.push({id:'user:one',name:'Main',view:'list',collapsed:false,items:[]});
 layout=moveEntry(layout,'action:slash','stats','user:one');
 const merged=buildSheet(layout,[...entries,{key:'stat:new',name:'New',type:'stat'}]);
 assert.deepEqual(merged.tabs[0].sections.find(s=>s.id==='user:one').items,['action:slash']);
 assert.ok(merged.tabs[0].sections.some(s=>s.items.includes('stat:new')));
 assert.deepEqual(normalizeLayout({version:999,tabs:[{id:'x'}]}).tabs.map(t=>t.id),['stats','actions','inventory','effects']);
});
test('duplicate assignments are removed and hidden entries stay hidden',()=>{
 const layout=normalizeLayout({version:1,tabs:[{id:'stats',sections:[{id:'user:a',items:['stat:hp']},{id:'user:b',items:['stat:hp']}]},{id:'actions',sections:[]}],hidden:['action:slash']});
 const full=buildSheet(layout,entries);
 assert.equal(full.tabs[0].sections.flatMap(s=>s.items).filter(x=>x==='stat:hp').length,1);
 assert.equal(full.tabs.flatMap(t=>t.sections.flatMap(s=>s.items)).includes('action:slash'),false);
});

test('Unicode groups and definition IDs with spaces are stable',()=>{
 const items=[{key:'stat:магия смерти',name:'Магия',type:'stat',group:'Внутренняя магия'}];
 const fresh=buildSheet(normalizeLayout(null),items);
 const section=fresh.tabs[0].sections[0];
 assert.equal(section.name,'Внутренняя магия');
 const stored=normalizeLayout(fresh);
 assert.equal(stored.tabs[0].sections[0].items[0],'stat:магия смерти');
});

test('inventory is a built-in tab, saved custom tabs and assignments survive',()=>{
 const legacy={version:1,tabs:[{id:'actions',sections:[{id:'user:acts',name:'Attacks',view:'list',items:['action:slash']}]},{id:'stats',sections:[]},{id:'user:own',name:'Custom',sections:[]}],hidden:[]};
 const restored=normalizeLayout(legacy);
 assert.deepEqual(restored.tabs.map(t=>t.id),['actions','stats','user:own','inventory','effects']);
 assert.deepEqual(restored.tabs[0].sections[0].items,['action:slash']);
 assert.deepEqual(restored.tabs.find(t=>t.id==='effects').sections,[]);
 const inventory=restored.tabs.find(t=>t.id==='inventory');
 inventory.sections.push({id:'user:bag',name:'Панель',view:'list',items:[]});
 const withItem=moveEntry(restored,'stat:power','inventory','user:bag');
 assert.deepEqual(withItem.tabs.find(t=>t.id==='inventory').sections[0].items,['stat:power']);
});

test('nested stat paths form display groups while manual placements win',()=>{
 assert.equal(sheetStatGroup('stat.basic.strength'),'basic');
 assert.equal(sheetStatGroup('stat."Базовые".сила'),'Базовые');
 assert.equal(sheetStatGroup('stats."Базовые".сила'),'Базовые');
 assert.equal(sheetStatGroup('stat.body.strength','Мои характеристики'),'Мои характеристики');
 assert.equal(sheetStatGroup('stat.hp'),'');
 const grouped=[{key:'stat:body.strength',type:'stat',name:'Сила',group:sheetStatGroup('stat.body.strength')},{key:'stat:body.dexterity',type:'stat',name:'Ловкость',group:sheetStatGroup('stat.body.dexterity')}];
 const initial=buildSheet(normalizeLayout(null),grouped);
 assert.deepEqual(initial.tabs[0].sections[0].items,['stat:body.dexterity','stat:body.strength']);
 assert.equal(initial.tabs[0].sections[0].name,'body');
 const layout=normalizeLayout({version:1,tabs:[{id:'stats',sections:[{id:'custom:one',name:'Своя папка',items:['stat:body.strength']}]}]});
 const moved=buildSheet(layout,grouped);
 assert.deepEqual(moved.tabs[0].sections.find(s=>s.id==='custom:one').items,['stat:body.strength']);
 assert.deepEqual(moved.tabs[0].sections.filter(s=>s.id!=='custom:one').flatMap(s=>s.items),['stat:body.dexterity']);
});

test('ruleset defaults separate checks, conditional effects and hidden technical entries',async()=>{
 const {rulesetDefaultLayout,revealSheetEntry}=await import('./character-sheet-layout.js');
 const config={defaultTab:'checks',tabOrder:['stats','checks','actions','magic','inventory','effects'],tabs:{checks:{name:'Проверки'},magic:{name:'Магия',hideEmpty:true}}};
 const layout=rulesetDefaultLayout(config);
 const entries=[{key:'action:check',type:'action',name:'Check',ui:{tab:'checks',section:'Навыки',order:2,view:'list'}},{key:'stat:dis',type:'stat',name:'Disadvantage',ui:{tab:'effects',visibility:'conditional'},condition:false},{key:'stat:slot',type:'stat',name:'Slots',ui:{tab:'magic',visibility:'conditional'},condition:false},{key:'stat:tech',type:'stat',name:'Technical',ui:{visibility:'technical'}},{key:'stat:detail',type:'stat',name:'Detail',ui:{visibility:'hidden'}}];
 const build=()=>buildSheet(layout,entries);
 assert.equal(resolveSheetTab(build()),'checks');
 assert.equal(build().tabs.some(t=>t.id==='magic'),false);
 assert.equal(build().tabs.find(t=>t.id==='effects').sections.length,0);
 entries[1].condition=true;entries[2].condition=true;
 assert.deepEqual(build().tabs.find(t=>t.id==='effects').sections[0].items,['stat:dis']);
 assert.equal(build().tabs.some(t=>t.id==='magic'),true);
 revealSheetEntry(layout,'stat:detail');revealSheetEntry(layout,'stat:tech');
 assert.deepEqual(build().tabs.find(t=>t.id==='stats').sections[0].items,['stat:detail']);
 assert.ok(buildSheet(layout,entries,{manage:true}).tabs.find(t=>t.id==='stats').sections[0].items.includes('stat:tech'));
 entries[1].condition=false;assert.equal(build().tabs.find(t=>t.id==='effects').sections.length,0);
});
test('new ruleset tabs and defaults rebase without losing explicit local placements',async()=>{
 const {rulesetDefaultLayout,mergeRuleLayout}=await import('./character-sheet-layout.js');
 const config={defaultTab:'actions',tabs:{checks:{name:'Проверки'}}};
 const old=rulesetDefaultLayout(config);old.tabs.find(t=>t.id==='stats').sections.push({id:'mine',name:'Mine',items:['action:check']});old.hidden=['stat:detail'];
 const raw={...old,ruleTabs:rulesetDefaultLayout(config).tabs.map(({id,name})=>({id,name})),ruleDefault:'actions'};
 const updated=mergeRuleLayout(raw,{defaultTab:'checks',tabOrder:['stats','actions','checks','magic','inventory','effects'],tabs:{checks:{name:'Навыки'},magic:{name:'Магия'}}});
 assert.equal(updated.defaultTab,'checks');assert.equal(updated.tabs.find(t=>t.id==='checks').name,'Навыки');assert.ok(updated.tabs.some(t=>t.id==='magic'));
 assert.deepEqual(updated.tabs.find(t=>t.id==='stats').sections[0].items,['action:check']);assert.deepEqual(updated.hidden,['stat:detail']);
});

test('GM visibility override shows hidden stats without changing layout or revealing actions',()=>{
 const entries=[{key:'stat:secret',type:'stat',name:'Secret',ui:{visibility:'technical'}},{key:'stat:flag',type:'stat',name:'Flag',ui:{visibility:'conditional'},condition:false},{key:'action:secret',type:'action',name:'Secret action',ui:{visibility:'technical'}}];
 const layout=normalizeLayout(null);
 const keys=opts=>buildSheet(layout,entries,opts).tabs.flatMap(t=>t.sections.flatMap(s=>s.items));
 assert.ok(keys({manage:true,showAllStats:true}).includes('stat:secret'));
 assert.ok(keys({manage:true,showAllStats:true}).includes('stat:flag'));
 assert.ok(!keys({manage:false,showAllStats:true}).includes('stat:secret'));
 assert.ok(!keys({manage:true,showAllStats:true}).includes('action:secret'));
 assert.ok(!keys({manage:true}).includes('stat:secret'));
});
