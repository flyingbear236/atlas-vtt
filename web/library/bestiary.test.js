import {BestiaryExplorer,catalogue,placementOps,searchCatalogue,rowKey} from './bestiary-explorer.js';
import {FolderNavigation} from './folder-navigation.js';
import {BestiaryActions} from './bestiary-actions.js';
import test from 'node:test';
import assert from 'node:assert/strict';
import {Bestiary,bestiaryWindow,entryKey,indexEntries,BESTIARY_TABS} from './bestiary.js';

const entries=[
 {id:'wolf',name:'Волк',preset:true,mode:'copy',folder:'Лес'},
 {id:'hero',name:'Рыцарь',persistent:true,mode:'link',folder:'Герои',ownerIds:['a','b'],tokens:[{id:'one',floor:'f1'},{id:'two',floor:'f2'}]},
 {id:'scar',name:'Шрам',folder:'Лес',tokens:[{id:'three',floor:'f2'}]},
 {id:'base',key:'p:boar',name:'Кабан',persistent:true,mode:'copy'}
];

test('one collection, individual tokens by floor and shared characters by owner',()=>{
 assert.deepEqual(BESTIARY_TABS.map(([,title])=>title),['На сцене','Коллекция','Игроки']);
 const tree=catalogue(entries,['p:Лес','c:Лес','c:Пусто'],'collection');
 assert.equal(tree.nodes.size,4);
 assert.deepEqual(tree.items.map(entryKey),['p:wolf','c:hero','p:boar']);
 const scene=catalogue(entries,[],'scene',{floors:{f1:{name:'Первый'},f2:{name:'Второй'}}});
 assert.equal(scene.nodes.get('f2/Лес').items[0].id,'scar');
 assert.equal(scene.nodes.get('f1/Герои').items[0].id,'hero');
 assert.deepEqual(scene.items.map(rowKey),['t:one','t:two','t:three']);
 assert.equal(catalogue(entries,[],'scene',{flat:true}).root.items.length,3);
 const players=catalogue(entries,[],'heroes');
 assert.equal(players.nodes.get('a').items[0],players.nodes.get('b').items[0]);
 assert.equal(searchCatalogue(players,'','Вика',()=> 'Вика').items.length,1);
 assert.deepEqual(searchCatalogue(scene,'f2','Рыцарь',id=>id).items.map(rowKey),['t:one','t:two']);
 assert.equal(indexEntries(entries).get('c:base'),indexEntries(entries).get('p:boar'));
});

test('dragging between collection and player folders copies by default and links with Ctrl',async()=>{
 const writes=[];
 const actions=Object.create(BestiaryActions.prototype);
 actions.p={tab:'heroes'};
 actions.o={queue:(type,payload)=>{writes.push([type,payload]);return true;},identity:()=> 'session',context:()=> 'map',
  owners:()=>[{id:'a',name:'Игрок'}],allowed:()=>true,load:async()=>({placements:[{sceneId:'other',tokenId:'one',ownerIds:['b']}]}),
  assignPlacedOwner:(placement,owners)=>{writes.push(['assigned',placement.sceneId,owners]);return true;}};
 actions.dropToCollection([entries[1]],'Герои',false);
 actions.dropToCollection([entries[1]],'Герои',true);
 assert.equal(writes[0][0],'characterCreateSaved');
 assert.equal(writes[0][1].collection.source,'hero');
 assert.equal(writes[1][0],'characterSetPersistent');
 assert.equal(writes[1][1].characterId,'hero');
 await actions.dropToPlayer([entries[1]],'a',false);
 assert.deepEqual(writes[2][1].token.ownerIds,['a']);
 await actions.dropToPlayer([entries[1]],'a',true);
 assert.deepEqual(writes[3],['assigned','other',['b','a']]);
 const players=catalogue([],[],'heroes',{owners:[{id:'a',name:'Игрок'}]});
 assert.equal(players.nodes.get('a').name,'Игрок');
});

test('Ctrl toggles selected cards and Shift selects a range',()=>{
 const x=Object.create(BestiaryExplorer.prototype);
 x.panel={items:entries,syncSelection(){}};x.selection=new Set();
 x.select(entries[0],{});x.select(entries[1],{ctrlKey:true});
 assert.equal(x.selection.size,2);
 x.select(entries[1],{ctrlKey:true});assert.deepEqual([...x.selection],['p:wolf']);
 x.select(entries[3],{shiftKey:true});assert.deepEqual([...x.selection],['c:hero','c:scar','p:boar']);
});

test('scene hover and selection follow the character, not the name or source',()=>{
 const items=catalogue([entries[1],{id:'copy',source:'c:hero',name:'Рыцарь',tokens:[{id:'clone',floor:'f1'}]}],[],'scene').items;
 const x=Object.create(BestiaryExplorer.prototype),panel=Object.create(Bestiary.prototype);
 const hot=new Set(),nodes=items.map(e=>({dataset:{card:rowKey(e)},classList:{toggle(_,on){if(on)hot.add(e.tokenId);else hot.delete(e.tokenId);}}}));
 Object.assign(panel,{tab:'scene',items,visible:new Map(items.map(e=>[rowKey(e),e])),grid:{querySelectorAll:()=>nodes},o:{highlight(){}},hidePreview(){},syncSelection(){}});
 x.panel=panel;x.selection=new Set();
 panel.setHover(items[1]);assert.deepEqual([...hot],['one','two']);
 panel.setHover(null);assert.equal(hot.size,0);
 x.select(items[0],{});assert.deepEqual([...x.selection],['t:one','t:two']);
 x.select(items[1],{ctrlKey:true});assert.equal(x.selection.size,0);
 x.select(items[2],{});x.select(items[1],{shiftKey:true});assert.equal(x.selection.size,3);
 panel.items=[items[1]];x.select(items[1],{});assert.deepEqual([...x.selection],['t:two']);
});

test('Ctrl inverts each mode during drag. Shared tokens produce only one operation',()=>{
 const group=[entries[0],entries[1],entries[1]];
 assert.deepEqual(placementOps(group).map(o=>o.copy),[true,false]);
 assert.deepEqual(placementOps(group,true).map(o=>o.copy),[false,true]);
 const sceneCopy={id:'copy',source:'c:hero',mode:'link',tokenId:'placed'};
 assert.deepEqual(placementOps([sceneCopy]),[{key:'c:copy',copy:true,count:1}]);
 assert.equal(placementOps([sceneCopy],true),null);
 assert.equal(placementOps([sceneCopy],false,'link'),null);
 assert.equal(placementOps([entries[1],sceneCopy],true),null);
 assert.deepEqual(placementOps([{...sceneCopy,persistent:true}],true),[{key:'c:copy',copy:true,count:1}]);
 assert.deepEqual(placementOps(group,false,'copy',10),[{key:'p:wolf',copy:true,count:10},{key:'c:hero',copy:true,count:10}]);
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

test('virtual grid keeps bounded visible card count for 20,000 characters',()=>{
 const n=20001;const first=bestiaryWindow(n,360,600,0);assert.equal(first.start,0);assert.ok(first.end<40);const mid=bestiaryWindow(n,360,600,first.height/2);assert.ok(mid.start>1000&&mid.end-mid.start<40);const last=bestiaryWindow(n,360,600,first.height-600);assert.equal(last.end,n);assert.ok(last.start>n-40);assert.ok(bestiaryWindow(1,100,100,0).end===1);
});

test('512 distinct placements travel as bounded frames of a single reliable command',async()=>{
 const {sendEdit}=await import('../map/editor-history.js');
 const placements=placementOps(Array.from({length:512},(_,i)=>({id:String(i).padStart(32,'0'),persistent:true,mode:'copy'})));
 const command={type:'npcSpawn',sceneId:'forest',client:'browser',seq:7,npcSpawn:{placements,count:512,center:{x:800,y:800}}};
 const frames=[];
 assert.equal(sendEdit(command,packet=>{frames.push(packet);return true;}),true);
 assert.ok(frames.length>1);
 assert.ok(frames.every(f=>Buffer.byteLength(JSON.stringify(f))<16*1024));
 assert.deepEqual(JSON.parse(Buffer.concat(frames.map(f=>Buffer.from(f.editorChunk.data,'base64'))).toString()),command);
});
