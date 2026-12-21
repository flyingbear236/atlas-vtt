import {BestiaryExplorer,bestiaryDirectories} from './bestiary-explorer.js';
import {FolderNavigation} from './folder-navigation.js';
import test from 'node:test';
import assert from 'node:assert/strict';
import {bestiaryItems,bestiaryWindow,reorderBestiary,entryKey,Bestiary,BESTIARY_TABS} from './bestiary.js';
const entries=[{id:'one',name:'Скелет',tokenId:'f1'},{id:'two',name:'Мира',tokenId:'f2',persistent:true,ownerIds:['player']},{id:'three',name:'Раненый волк',persistent:true},{id:'four',name:'Герой',ownerIds:['player'],persistent:true},{id:'five',name:'NPC'},{id:'six',name:'Скелет',preset:true},{id:'seven',name:'Герой на другой сцене',ownerIds:['player']}];
const ids=(...args)=>bestiaryItems(entries,...args).map(e=>e.id).sort();
test('Ctrl-click toggles cards without opening sheets and Shift still selects a range',()=>{
 const opened=[],panel=Object.create(Bestiary.prototype);
 panel.o={openEntry:(entry,floating)=>opened.push([entry.id,floating])};
 const explorer=panel.explorer=Object.create(BestiaryExplorer.prototype);
 Object.assign(explorer,{panel,selection:new Set(),syncSelection(){}});
 const click=(entry,keys={},button=false)=>panel.clickEntry(entry,{target:{closest:()=>button},ctrlKey:false,metaKey:false,shiftKey:false,...keys});
 for(const tab of ['presets','away']){
  panel.tab=tab;explorer.clearSelection();
  const [a,b,c]=panel.items=['a','b','c'].map(id=>({id,preset:tab==='presets'}));
  click(a,{ctrlKey:true});click(b,{ctrlKey:true});
  assert.deepEqual([...explorer.selection],[entryKey(a),entryKey(b)]);
  click(b,{ctrlKey:true});click(c,{metaKey:true});click(b,{ctrlKey:true},true);
  assert.deepEqual([...explorer.selection],[entryKey(a),entryKey(c)]);
  click(a,{shiftKey:true});
  assert.deepEqual(explorer.selection,new Set(panel.items.map(entryKey)));
  assert.deepEqual(opened,[]);
  click(a);assert.deepEqual(opened.pop(),['a',false]);
 }
 for(const tab of ['scene','heroes']){
  panel.tab=tab;click(entries[1],{ctrlKey:true});
  assert.deepEqual(opened.pop(),['two',true]);
 }
});
test('catalogues separate folders by kind and group players by owner, with global search',()=>{
 const rows=[{id:'one',preset:true,folder:'Unit/Scouts',name:'Scout'},{id:'one',persistent:true,folder:'NPC',ownerIds:['a','b'],name:'Hero'}];
 const dirs=['c:Empty','p:Other'];
 assert.deepEqual([...bestiaryDirectories(rows,dirs,'presets')].sort(),['Other','Unit','Unit/Scouts']);
 assert.deepEqual([...bestiaryDirectories(rows,dirs,'away')].sort(),['Empty','NPC']);
 assert.deepEqual([...bestiaryDirectories(rows,dirs,'heroes')],['a','b']);
 assert.equal(bestiaryItems(rows,'presets','unit')[0].name,'Scout');
});
test('folder navigation skips removed directories, truncates forward history and stays bounded',()=>{
 const nav=Object.create(FolderNavigation.prototype);
 const owner=nav.owner={history:[''],folder:'',index:0,changeFolder:path=>nav.visit(path,true)};
 for(const name of ['old','new'])nav.visit(name);
 nav.travel(-1,p=>p!=='old');assert.equal(owner.folder,'');
 nav.travel(1,p=>p!=='old');assert.equal(owner.folder,'new');
 nav.travel(-1,()=>true);nav.visit('other');assert.deepEqual(owner.history,['','old','other']);
 for(let i=0;i<200;i++)nav.visit(String(i));
 assert.equal(owner.history.length,100);assert.equal(owner.index,99);
});

test('four sections represent independent placement, persistence, ownership and preset',()=>{
 assert.deepEqual(ids('scene'),['one','two']);assert.deepEqual(ids('away'),['four','three']);assert.deepEqual(ids('heroes'),['four','seven','two']);assert.deepEqual(ids('presets'),['six']);
 assert.notEqual(entryKey({id:'six',preset:true}),entryKey({id:'six'}));
});
test('search by name or owner, favorites and manual order',()=>{
 assert.deepEqual(ids('away','ВОЛК'),['three']);assert.deepEqual(ids('heroes','алекс',null,[],()=> 'Алекс'),['four','seven','two']);assert.deepEqual(ids('scene','',new Set(['c:two'])),['two']);
 assert.deepEqual(bestiaryItems(entries,'scene','',null,['c:one','c:two']).map(e=>e.id),['one','two']);
 assert.deepEqual(reorderBestiary(['p:six','c:one'],['c:one','c:two'],'c:two','c:one'),['p:six','c:two','c:one']);
});
test('virtual grid keeps bounded visible card count for 20,000 characters, including first add tile',()=>{
 const n=20001;const first=bestiaryWindow(n,360,600,0);assert.equal(first.start,0);assert.ok(first.end<40);const mid=bestiaryWindow(n,360,600,first.height/2);assert.ok(mid.start>1000&&mid.end-mid.start<40);const last=bestiaryWindow(n,360,600,first.height-600);assert.equal(last.end,n);assert.ok(last.start>n-40);assert.ok(bestiaryWindow(1,100,100,0).end===1);
});

test('last-sheet lookup is independent of the current catalogue tab and search',async()=>{
 const catalogue=Object.create(Bestiary.prototype);
 Object.assign(catalogue,{explorer:{setData(){},filter:items=>items},opened:true,loaded:false,controller:null,generation:0,status:{},tab:'presets',views:{presets:{query:'Скелет',fav:false,scroll:0}},order:[],o:{allowed:()=>true,context:()=> 'scene',load:async()=>({entries}),ownerName:id=>id,toast:msg=>assert.fail(msg)},syncControls(){},render(){}});
 await catalogue.refresh();
 assert.deepEqual(catalogue.items.map(entryKey),['p:six']);
 assert.equal(catalogue.byKey.get('c:two').name,'Мира');
 catalogue.view().query='Ничего';catalogue.filter();
 assert.equal(catalogue.items.length,0);assert.equal(catalogue.byKey.get('p:six').id,'six');
 catalogue.o.load=async()=>({entries:entries.filter(e=>e.id!=='two')});
 await catalogue.refresh();assert.equal(catalogue.byKey.has('c:two'),false);
 assert.equal(BESTIARY_TABS.find(([id])=>id==='heroes')[1],'Игроки');
});
