import {BestiaryExplorer,catalogue,placementOps,searchCatalogue,rowKey} from './bestiary-explorer.js';
import {FolderNavigation} from './folder-navigation.js';
import {BestiaryActions} from './bestiary-actions.js';
import test from 'node:test';
import assert from 'node:assert/strict';
import {Bestiary,bestiaryWindow,entryKey,indexEntries,BESTIARY_TABS} from './bestiary.js';
import {GenerationClient,maximum,mergeRecipes,weightedRecipe,shares} from './bestiary-generation.js';
import {BrushEditor,inheritedDistribution,resizeShare} from './bestiary-brush.js';
import {PaintArea} from './bestiary-paint.js';
import {Wardrobe} from './bestiary-wardrobe.js';

const entries=[
 {id:'wolf',name:'Волк',preset:true,mode:'copy',folder:'Лес'},
 {id:'hero',name:'Рыцарь',persistent:true,mode:'link',folder:'Герои',ownerIds:['a','b'],tokens:[{id:'one',floor:'f1'},{id:'two',floor:'f2'}]},
 {id:'scar',name:'Шрам',folder:'Лес',tokens:[{id:'three',floor:'f2'}]},
 {id:'base',key:'p:boar',name:'Кабан',persistent:true,mode:'copy'}
];

test('collection type filter combines with nested folders and search and keeps brushes separate',()=>{
 const brush={id:'pack',name:'Волчья стая',brush:true,folder:'Лес'};
 const tree=catalogue([...entries,brush],[],'collection');
 const find=(kind,folder='',query='',recursive=true)=>searchCatalogue(tree,folder,query,String,recursive,undefined,kind).items;
 assert.deepEqual(find('template'),[entries[0]]);
 assert.deepEqual(find('character','','рыц'),[entries[1]]);
 assert.deepEqual(find('brush','Лес','',false),[brush]);
 assert.deepEqual(find('template','Лес','стая'),[]);
 assert.ok(find('').includes(brush));
});

test('brush rows never enter point placement and retain their own recipe when mixed',()=>{
 const brush={id:'a',name:'Патруль',brush:true,folder:'Мир/Город',recipe:{
  mode:'weight',entries:[{presetId:'base',weight:3},{presetId:'wolf',weight:1,fixed:true}],overrides:{tags:{gender:'female'},chance:{lucky:.25}}
 }};
 const other={...brush,id:'b',name:'Рынок',recipe:{mode:'count',entries:[{presetId:'base',count:3}],overrides:{tags:{age:'adult'}}}};
 assert.equal(placementOps([brush]),null);
 assert.equal(placementOps([entries[0],brush],true,'copy'),null);
 assert.equal(entryKey(brush),'b:a');
 const tree=catalogue([...entries,brush],[],'collection');
 assert.deepEqual(searchCatalogue(tree,'Мир','патруль',String,true).items,[brush]);
 assert.equal(indexEntries([brush]).has('c:a'),false);
 const recipe=mergeRecipes([brush,other,entries[0]]);
 assert.equal(maximum(recipe),0);
 assert.equal(maximum({...recipe,total:20}),20);
 assert.equal(maximum(other.recipe),0);
 assert.deepEqual(recipe.entries.map(e=>e.weight),[.75,.25,1,1]);
 assert.equal(recipe.entries[0].overrides.chance.lucky,.25);
 const presets=new Map([['base',{tags:{age:{adult:1,elder:1}}}],['wolf',{}]]);
 assert.deepEqual(inheritedDistribution(recipe,presets,'age',[]),{adult:1.375,elder:.375});
 const editor=Object.assign(Object.create(BrushEditor.prototype),{recipe,presets});
 assert.deepEqual(editor.intent.recipe.entries.map(e=>e.fixed),[false,true,false,true]);
});

test('distribution editing preserves total and redistributes other shares proportionally',()=>{
 assert.deepEqual(shares([]),[]);
 assert.deepEqual(shares([1,1,1]),[334,333,333]);
 assert.deepEqual(shares([1,999999]),[1,999]);
 assert.deepEqual(shares([1,999999],2,false),[0,2]);
 assert.deepEqual(shares(resizeShare([5,2,1],0,700)),[700,200,100]);
 assert.deepEqual(shares([2,1],0,false),[0,0]);
 assert.deepEqual(shares([2,1],2,false),[1,1]);
 assert.deepEqual(shares(resizeShare([5,0,0],0,600)),[600,200,200]);
});

test('legacy counts become shares and a zero or blank maximum removes the limit',()=>{
 const legacy={mode:'count',entries:[{presetId:'base',count:3},{presetId:'wolf',count:1,fixed:true}],overrides:{}};
 const recipe=weightedRecipe(legacy);
 assert.equal(recipe.mode,'weight');
 assert.deepEqual(recipe.entries,[{presetId:'base',weight:3},{presetId:'wolf',weight:1,fixed:true}]);
 assert.equal(legacy.entries[0].count,3);
 let html;
 const input={validity:{valid:true}};
 const editor=Object.assign(Object.create(BrushEditor.prototype),{
  recipe,presets:new Map(),root:{querySelector:()=>input},show:body=>html=body,bindHandles(){},examples(){}
 });
 editor.render();
 assert.match(html,/min="0"[^>]+name="maximum"/);
 assert.doesNotMatch(html,/В штуках|В долях|data-act="units"/);
 assert.match(html,/75%/);
 for(const value of [0,NaN]){
  input.valueAsNumber=14;input.oninput();assert.equal(editor.limit,14);
  input.valueAsNumber=value;input.oninput();assert.equal(editor.limit,0);
  assert.ok(!Object.hasOwn(editor.intent.recipe,'total'));
 }
});

test('right-click on a status icon, character, brush or mixed selection offers the correct actions',()=>{
 const brush={id:'market',brush:true,name:'Рынок'},hero=entries[1],wolf=entries[0];
 let html,run,selected,saved,drawn;
 const p={loaded:true,visible:new Map([brush,hero,wolf].map(e=>[rowKey(e),e])),selected:()=>selected,
  explorer:{selection:new Set()},editBrush:(items,mode)=>drawn={items,mode}};
 const actions=new BestiaryActions(p);
 actions.menu=(body,x,y,handle)=>{html=body;run=handle;};
 actions.unsave=items=>saved=items;
 function context(items,badge=false){
  selected=items;p.explorer.selection=new Set(items.map(rowKey));
  const card={dataset:{card:rowKey(items[0])}};
  actions.context({preventDefault(){},target:{closest:s=>s==='[data-card]'?card:s==='[data-act=badge]'&&badge}});
 }
 context([hero],true);assert.match(html,/Сделать временным/);assert.doesNotMatch(html,/чарлист/);
 run('status');assert.deepEqual(saved,[hero]);
 context([hero]);assert.match(html,/Открыть чарлист/);assert.match(html,/Подобрать наряд/);
 context([brush]);assert.match(html,/Рисовать/);assert.doesNotMatch(html,/Разместить|в точке|contextPlace/);
 run('draw');assert.deepEqual(drawn,{items:[brush],mode:'draw'});
 context([wolf,brush]);assert.match(html,/Создать кисть/);assert.doesNotMatch(html,/contextPlace/);
 run('compose');assert.deepEqual(drawn,{items:[wolf,brush],mode:'compose'});
 context([wolf]);assert.match(html,/Разместить по одному/);
});

test('Players toggles back to the originating tab, including from the root back button',()=>{
 for(const tab of ['scene','collection']){
  const p=Object.assign(Object.create(Bestiary.prototype),{
   tab,loaded:true,visible:new Map(),search:{},rebuild(){},save(){}
  });
  const click=()=>p.click({target:{closest:s=>s==='[data-act]'?{dataset:{act:'players'}}:null}});
  click();assert.equal(p.tab,'heroes');click();assert.equal(p.tab,tab);
  click();BestiaryExplorer.prototype.travel.call({panel:p,index:0},-1);assert.equal(p.tab,tab);
 }
});

test('help identifies the four card badges and shows shortcuts',()=>{
 const actions=new BestiaryActions({});actions.dialog=(_,html)=>html;
 const html=actions.help();
 for(const icon of ['person','clock','template','brush'])assert.ok(html.includes('card-badge '+icon));
 assert.match(html,/<kbd>V<\/kbd>/);
});

test('grouping tokens by preset or collection follows the same floor and supports nested folders',()=>{
 const e={...entries[2],presetName:'Кот/маг',folder:'Город/Коты',brushName:'Базар'};
 const floors={f1:{name:'Первый'},f2:{name:'Второй'}};
 const tree=catalogue([e],[],'scene',{floors,grouping:'preset'});
 assert.equal(tree.nodes.get('f1/tokens').count,0);
 assert.equal(tree.nodes.get('f2/tokens').count,1);
 assert.equal(tree.nodes.get('f2/tokens/'+encodeURIComponent('Кот/маг')).name,'Кот/маг');
 assert.equal(searchCatalogue(tree,'f2/tokens','базар',String,true).items[0].tokenId,'three');
 const other=catalogue([e],[],'scene',{floors,grouping:'collection'});
 assert.equal(other.nodes.get('f2/tokens/Город/Коты').items[0].id,e.id);
});

test('scene links reopen the requested token folder and image links target individual layers',async()=>{
 const ui={tree:{querySelector:()=>null}},floor='f/2',path='f%2F2/tokens';
 const panel={entries:[],data:{},tab:'scene',byFloor:true,grouping:'preset',o:{
  context:()=>'scene',floor:()=>'f1',floors:()=>({f1:{name:'Первый'},[floor]:{name:'Второй'}}),
  imageLayers:id=>id===floor?[{id:'map',name:'Основа'},{id:'over',name:'Объекты'}]:[]
 }};
 const x=panel.explorer=Object.assign(Object.create(BestiaryExplorer.prototype),{
  ui,panel,selection:new Set(),states:new Map(),address(){}
 });
 x.navigation=Object.assign(Object.create(FolderNavigation.prototype),{owner:x});
 x.setData();assert.equal(x.folder,'f1/tokens');
 x.collapsed=new Set(['','f%2F2',path]);x.selection.add('old');
 // The catalog can arrive before the server confirms the change of floor.
 let requested,loading;
 Object.assign(panel.o,{setFloor:id=>requested=id,allowed:()=>true,load:async()=>({entries:[]})});
 Object.assign(panel,{
  tab:'collection',treeVisible:false,byFloor:false,flat:true,query:'old',search:{},mount:{},grid:{},generation:0,
  restore(){},ui:{split:{open:()=>({visible:false,view:'small',tile:76})}},ro:{observe(){}},updateHeader(){},filter(){},rebuild:Bestiary.prototype.rebuild,
  refresh(){loading=Bestiary.prototype.refresh.call(this);}
 });
 Bestiary.prototype.open.call(panel,floor);
 await loading;
 assert.equal(requested,floor);assert.equal(panel.tab,'scene');assert.equal(panel.query,'');
 assert.ok(panel.treeVisible&&panel.byFloor&&!panel.flat);
 assert.equal(x.folder,path);assert.equal(x.collapsed.size,0);assert.equal(x.selection.size,0);
 assert.ok(x.expanded.has(path));assert.deepEqual(x.history,['','f1/tokens',path]);
 assert.match(ui.tree.innerHTML,/data-act="images" data-path="f%2F2" data-layer="map"/);
 assert.match(ui.tree.innerHTML,/data-act="images" data-path="f%2F2" data-layer="over"/);
 assert.equal(x.tree.nodes.has('f%2F2/map'),false);
 let opened;
 panel.o.images=(...args)=>opened=args;panel.visible=new Map();
 const link={dataset:{act:'images',path:'f%2F2',layer:'over'}};
 Bestiary.prototype.click.call(panel,{target:{closest:s=>s==='[data-act]'?link:null}});
 assert.deepEqual(opened,[floor,'over']);
 panel.pool.destroy();
});

test('paint ignores a stale capacity after erase and submits only the measured amount and mask',async()=>{
 let resolve,probe,committed,preview;
 const area={bounds:{left:1},record:()=>({mask:'painted'})};
 const editor={active:true,recipe:{simulation:{}},intent:{recipe:{mode:'weight'}},p:{revealAfterRefresh(){}},close(){},async submit(type,body){
  committed=[type,body];return {placed:[{tokenId:'one'}]};
 }};
 const paint=editor.paint=Object.assign(Object.create(PaintArea.prototype),{
  editor,version:1,max:0,scene:'s',floor:'f',area,tools:{querySelector:()=>button},
  o:{context:()=>'s',floor:()=>'f',location:()=>({}),color:()=>'gold',toast(){}},
  api:{query:q=>{if(q.op==='capacity'){probe=q;return new Promise(done=>resolve=done);}preview=q;return {previewId:'draft'};},cancel(){}},
  update(n){this.count=n;button.disabled=!n;}
 });
 const button={disabled:true};
 const first=paint.probe();assert.equal(probe.amount,0);
 paint.version++;area.record=()=>({mask:'erased'});resolve({found:11});await first;
 assert.equal(button.disabled,true);
 await paint.commit();assert.equal(committed,undefined);
 paint.max=4;
 const second=paint.probe();assert.equal(probe.amount,4);
 resolve({found:1});await second;await paint.commit();
 assert.equal(preview.amount,1);
 assert.deepEqual(committed,['npcSpawn',{npcSpawn:{mask:'erased',previewId:'draft'},token:{color:'gold'}}]);
});

test('quick outfit rolls apply without mounting or switching to the wardrobe panel',async()=>{
 const item={characterId:'npc',status:'current'},calls=[];
 const p={changed(){calls.push('changed');},o:{toast(){}},api:{
  async pages(q,each){each({items:[item]});},
  async query(q){calls.push(q.op);return {previewId:'fit',items:[{...item,status:'ready',visual:{generated:true}}],total:1};},
  async write(type){calls.push(type);},cancel(){}
 }};
 const work=new Wardrobe(p,[{id:'npc'}],true);
 assert.equal(work.root,undefined);
 await new Promise(resolve=>setImmediate(resolve));
 assert.deepEqual(calls,['try','wardrobeApply','changed']);assert.equal(p.work,null);
});

test('group fitting preserves manual portraits on refusal and applies only successful previews across pages',async()=>{
 const ids=Array.from({length:67},(_,i)=>'person-'+i);
 const items=ids.slice(1).map((characterId,i)=>({characterId,status:i===64?'incompatible':'ready',visual:{appearance:{outfit:'tunic'}}}));
 const fitting=Object.create(Wardrobe.prototype);
 let tried,applied;
 Object.assign(fitting,{ids,group:true,looks:new Map(),targets:new Map(ids.map((id,i)=>[id,{status:i?'current':'manual_confirmation'}])),
  p:{work:fitting,actions:{dialog:async()=>null},changed(){}},o:{repaint(){},toast(){}},close(){},
  api:{async query(q){
   if(q.op==='try'){tried=q;return {previewId:'fit',items:items.slice(0,64),total:items.length};}
   assert.deepEqual(q,{op:'page',previewId:'fit',offset:64,limit:64});
   return {items:items.slice(64)};
  }},
  async submit(type,body){applied={type,...body};}
 });
 await fitting.change({mode:'outfit'});
 assert.deepEqual(tried.ids,ids.slice(1));assert.equal(tried.replaceManual,false);
 assert.equal(fitting.looks.has(ids[0]),false);assert.equal(fitting.looks.has(ids[65]),false);
 assert.equal(fitting.looks.get(ids[66]).appearance.outfit,'tunic');
 await fitting.apply();
 assert.deepEqual(applied,{type:'wardrobeApply',generation:{ids:ids.filter((_,i)=>i&&i!==65),previewId:'fit'}});
});

test('generation queries and mutation receipts stay correlated and reject stale scenes',async()=>{
 let scene='s',packet,mutation;
 const client=new GenerationClient({identity:()=>1,context:()=>scene,allowed:()=>true,location:()=>({}),send:p=>packet=p,queue:(type,p)=>mutation=p});
 const read=client.query({op:'catalog'}),write=client.write('brushSave',{generation:{name:'Рынок'}});
 client.receipt(mutation,'',{generation:{brushId:'new'}});
 assert.deepEqual(await write,{brushId:'new'});
 scene='other';client.result({client:packet.client,result:{}});
 await assert.rejects(read,/Сцена изменилась/);
 assert.equal(client.pending.size,0);
});

test('one collection, individual tokens by floor and shared characters by owner',()=>{
 assert.deepEqual(BESTIARY_TABS.map(([,title])=>title),['Персонажи','Коллекция']);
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

test('map selection targets exact placements and keyboard operations preserve their count',t=>{
 const prior=globalThis.document;globalThis.document={querySelector:()=>null};
 t.after(()=>{if(prior===undefined)delete globalThis.document;else globalThis.document=prior;});
 const hero={...entries[1],key:'p:root'},items=catalogue([hero,entries[2]],[],'scene').items;
 const canvas={},calls=[],p=Object.assign(Object.create(Bestiary.prototype),{
  opened:true,loaded:true,tab:'scene',byFloor:false,rows:items,items,visible:new Map(items.map(e=>[rowKey(e),e])),
  byKey:indexEntries([hero,entries[2]]),explorer:{folder:'',selection:new Set()},pointer:{target:canvas},
  syncSelection(){},save(){},actions:{remove:items=>calls.push(items.map(rowKey))},
  o:{canvas,context:()=>'s',floating:()=>false,toast(){},place:(ops,point)=>calls.push({ops,point})}
 });
 p.showKeys('scene','',['t:one']);
 assert.deepEqual(p.selected().map(rowKey),['t:one']);
 p.showKeys('scene','',['t:two','t:three'],'add');
 assert.deepEqual(p.selected().map(rowKey),['t:one','t:two','t:three']);
 const press=(code,target=canvas)=>{
  const e={key:code,code,ctrlKey:code!=='Delete',target,preventDefault(){this.prevented=true;},stopImmediatePropagation(){}};
  p.keyboard(e,true);return !!e.prevented;
 };
 assert.equal(press('KeyC'),true);
 assert.equal(press('KeyV',{closest:()=>true}),false);
 assert.equal(press('KeyV'),true);
 assert.deepEqual(calls.pop(),{point:p.pointer,ops:[
  {key:'c:hero',copy:true,count:1},{key:'c:hero',copy:true,count:1},{key:'c:scar',copy:true,count:1}
 ]});
 p.showKeys('scene','',['t:two'],'toggle');
 assert.equal(press('Delete'),true);
 assert.deepEqual(calls.pop(),['t:one','t:three']);
 p.byKey.delete('c:hero');press('KeyV');assert.equal(calls.length,0);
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

test('large generation queries and edits travel as bounded frames without changing their identity',async()=>{
 const {sendEdit}=await import('../map/editor-history.js');
 const placements=placementOps(Array.from({length:512},(_,i)=>({id:String(i).padStart(32,'0'),persistent:true,mode:'copy'})));
 const ids=placements.map(p=>p.key.slice(2)),recipe={mode:'weight',entries:ids.map(presetId=>({presetId,weight:1}))};
 for(const cmd of [
  {type:'npcSpawn',seq:7,npcSpawn:{placements,count:512,center:{x:800,y:800}}},
  {type:'generationQuery',generation:{op:'samples',amount:6,recipe}},
  {type:'brushSave',seq:8,generation:{name:'Рынок',recipe}},
  {type:'wardrobeApply',seq:9,generation:{previewId:'draft',ids}},
 ]){
  const command={...cmd,sceneId:'forest',client:'browser'},frames=[];
  assert.equal(sendEdit(command,packet=>{frames.push(packet);return true;}),true);
  assert.ok(frames.length>1);
  assert.ok(frames.every(f=>Buffer.byteLength(JSON.stringify(f))<16*1024));
  assert.deepEqual(JSON.parse(Buffer.concat(frames.map(f=>Buffer.from(f.editorChunk.data,'base64'))).toString()),command);
 }
});
