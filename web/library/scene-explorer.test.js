import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ExplorerSplit,galleryWindow,tileView} from './scene-explorer.js';
import {CampaignMediaLibrary} from './media-library.js';
import {Bestiary} from './bestiary.js';
import {SceneCharacters} from './scene-characters.js';
import {BestiaryExplorer,catalogue,searchCatalogue} from './bestiary-explorer.js';
import {FolderNavigation} from './folder-navigation.js';

test('gallery renders the final partial row after resizing or restoring a long scroll',()=>{
 const count=10003;
 for(const width of [163,237,343,479,877])for(const tile of [64,76,96,132,164])for(const list of [true,false]){
  const w=galleryWindow(count,width,369,Number.MAX_SAFE_INTEGER,tile,list);
  assert.equal(w.end,count);
  assert.equal(w.start%w.cols,0);
  assert.ok(w.end-w.start<150);
  assert.equal(w.offset+Math.ceil((count-w.start)/w.cols)*w.rowH-w.gap,w.total);
  assert.equal(w.rowH-w.gap,list?50:Math.round(((width+6)/w.cols+30)*64)/64);
  const empty=galleryWindow(0,width,369,w.total,tile,list);
  assert.equal(empty.start+empty.end+empty.total,0);
 }
 assert.deepEqual([64,85,86,115,116,164].map(tileView),['small','small','medium','medium','large','large']);
});

test('both panels share the split, visibility and view for the same identity only',t=>{
 const old=globalThis.ResizeObserver;
 const storage=Object.getOwnPropertyDescriptor(globalThis,'localStorage'),data=new Map();
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:k=>data.get(k),setItem:(k,v)=>data.set(k,v)}});
 t.after(()=>{if(storage)Object.defineProperty(globalThis,'localStorage',storage);else delete globalThis.localStorage;});
 t.after(()=>{if(old)globalThis.ResizeObserver=old;else delete globalThis.ResizeObserver;});
 globalThis.ResizeObserver=class{constructor(update){this.observe=update;}disconnect(){}};
 const attributes={},style={};
 const handle={setAttribute:(key,value)=>attributes[key]=value};
 const body={clientWidth:478,style:{setProperty:(name,value)=>style[name]=value}};
 const ui={body,splitResize:handle,toggleTree:{dataset:{},setAttribute(){}},treePane:{},viewMenu:{}};
 const media=new ExplorerSplit(ui);
 const key=key=>handle.onkeydown({key,preventDefault(){},stopPropagation(){}});
 media.open('test/one');
 assert.equal(attributes['aria-orientation'],'horizontal');
 key('ArrowDown');assert.equal(style['--stack'],'40%');
 body.clientWidth=479;
 for(let i=0;i<8;i++)key('ArrowRight');
 assert.equal(attributes['aria-orientation'],'vertical');
 assert.equal(style['--side'],'60%');
 handle.ondblclick();assert.equal(style['--side'],'42%');
 media.rememberView('list',128);media.visible(false);media.close();
 const people=new ExplorerSplit({...ui,treePane:{},splitResize:{setAttribute(){}}});
 const saved=people.open('test/one');
 assert.equal(saved.tile,128);assert.equal(saved.view,'list');
 assert.equal(saved.stack,40);assert.ok(people.ui.treePane.hidden&&people.ui.splitResize.hidden);
 people.close();
 const other=media.open('test/two');
 assert.equal(other.view,'large');assert.equal(other.tile,132);
 assert.equal(other.stack,36);assert.ok(!ui.treePane.hidden);
 media.close();
 assert.equal(people.open('test/one').tile,128);
 people.close();
 assert.equal(media.open('test/auto','small',76).tile,132);
 media.rememberView('small',76);media.close();
 assert.equal(people.open('test/custom','medium',101).tile,101);
 people.close();
 assert.equal(media.open('test/auto').tile,76);
 media.close();
});

test('media tabs keep separate selection, history, search and scroll when a folder disappears',()=>{
 const tree={scrollTop:43};
 const media=Object.assign(Object.create(CampaignMediaLibrary.prototype),{
  folder:'A/B',history:['','A','A/B'],index:2,query:'oak',sort:'size',selection:new Set(['A/B/oak.png']),
  anchor:'A/B/oak.png',scroll:{scrollTop:180},search:{},sortControl:{},dirs:new Set(['A','A/B']),tabViews:new Map(),
  ui:{treePane:{querySelector:()=>tree}},renderAddress(){},renderResults(){this.scroll.scrollTop=this.savedScroll;},savePrefs(){}
 });
 media.switchTab('@all');
 assert.equal(media.index,0);assert.equal(media.query,'');assert.equal(media.selection.size,0);
 media.query='barrel';media.selection.add('barrel.png');media.scroll.scrollTop=92;
 media.switchTab('@fav');media.switchTab('');
 assert.equal(media.query,'oak');assert.equal(media.sort,'size');assert.equal(media.index,2);
 assert.equal(media.scroll.scrollTop,180);assert.equal(tree.scrollTop,43);
 assert.ok(media.selection.has('A/B/oak.png'));
 media.switchTab('@all');
 assert.equal(media.query,'barrel');assert.ok(media.selection.has('barrel.png'));
 assert.equal(media.scroll.scrollTop,92);
 media.dirs.delete('A/B');media.switchTab('');
 assert.equal(media.folder,'A');assert.equal(media.history[media.index],'A');
});

test('character folders retain state when switching between collection, scene and players',()=>{
 const panel={entries:[{id:'one',name:'Кот',folder:'A',persistent:true}],data:{directories:['c:A']},
  tab:'collection',search:{},scroll:{},o:{context:()=>1,floors:()=>({}),floor:()=>'',owners:()=>[]}};
 const x=Object.assign(Object.create(BestiaryExplorer.prototype),{ui:{tree:{}},panel,states:new Map(),render(){}});
 x.navigation=Object.assign(Object.create(FolderNavigation.prototype),{owner:x});
 x.setData();x.visitFolder('A');x.selection.add('c:one');
 panel.query='кот';panel.sort='kind';panel.savedScroll=133;panel.savedTreeScroll=24;
 for(const tab of ['scene','heroes']){
  panel.tab=tab;x.setData();
  assert.equal(x.selection.size,0);assert.equal(panel.search.value,'');assert.equal(panel.savedScroll,0);
 }
 panel.tab='collection';x.setData();
 assert.equal(panel.search.value,'кот');assert.equal(panel.sort,'kind');assert.ok(x.selection.has('c:one'));
 assert.equal(panel.savedScroll,133);assert.equal(panel.savedTreeScroll,24);assert.equal(x.folder,'A');
});

test('a shared character appears once at the root and remains searchable in both player folders',()=>{
 const entry={id:'a',name:'Кот',ownerIds:['1','2']};
 const tree=catalogue([entry],[],'heroes');
 assert.equal(tree.root.count,1);
 for(const path of ['','1','2'])assert.deepEqual(searchCatalogue(tree,path,'кот',String,true).items,[entry]);
});

test('the scene and map share expanded branches, nested folders and scroll across both floors',()=>{
 const pane={},rows=['a','b'].map(floorId=>({
  dataset:{floorId,layerId:'layer-'+floorId},nextElementSibling:{},querySelector:()=>({})
 }));
 const tree={scrollTop:93,parentElement:pane,querySelectorAll:()=>rows};
 const layers={elements:{tree},section:'layers',expandedTokens:new Map([['layer-a',new Set()],['layer-b',new Set()]]),closeMenu(){},cancelDrag(){}};
 const tokens={one:{id:'one',name:'Кот <1>',floorId:'a'},two:{id:'two',name:'Кот 2',floorId:'b'}};
 const panel={tab:'scene',loaded:true,opened:true,byFloor:false,grouping:'collection',o:{
  identity:()=>'gm',context:()=>'scene',allowed:()=>true,tokens:()=>tokens,layerTree:()=>layers,
  attachLayers:p=>tree.parentElement=p,detachLayers:()=>tree.parentElement=null
 }};
 const x=panel.explorer=Object.assign(Object.create(BestiaryExplorer.prototype),{
  ui:{treePane:pane,tree:{}},panel,characters:new SceneCharacters(panel)
 });
 x.characters.accept([{folder:'Город/Коты',tokens:[{id:'one'},{id:'two'}]}]);
 const [a,b]=rows.map(r=>r.nextElementSibling);
 x.attachLayers();
 assert.match(a.innerHTML,/Город\/Коты/);assert.match(a.innerHTML,/Кот &lt;1&gt;/);assert.doesNotMatch(a.innerHTML,/Кот 2/);
 assert.match(b.innerHTML,/Кот 2/);
 const toggle=path=>a.onclick({stopPropagation(){},target:{closest:()=>({
  dataset:{},classList:{contains:()=>false},closest:()=>({dataset:{group:path}})
 })}});
 toggle('Город/Коты');assert.doesNotMatch(a.innerHTML,/data-token=/);
 assert.match(b.innerHTML,/data-token="two"/);
 const before=[a.innerHTML,b.innerHTML];
 const click=a.onclick;
 x.releaseLayers();panel.opened=false;x.characters.render();
 assert.deepEqual([a.innerHTML,b.innerHTML],before);
 panel.opened=true;x.attachLayers();
 assert.equal(panel.savedTreeScroll,93);
 x.characters.accept([{folder:'Город/Коты',tokens:[{id:'one'},{id:'two'}]}]);x.characters.render();
 assert.equal(a.onclick,click);
 assert.deepEqual([a.innerHTML,b.innerHTML],before);
 toggle('Город');toggle('Город');
 assert.match(a.innerHTML,/data-token="one"/);
 panel.flat=true;x.characters.render();
 assert.doesNotMatch(a.innerHTML,/data-group=/);assert.match(a.innerHTML,/data-token="one"/);
 assert.doesNotMatch(b.innerHTML,/data-token="one"/);
});
test('a tree click keeps the exact placement when the server confirms the new floor later',()=>{
 let floor='a';
 const panel=Object.assign(Object.create(Bestiary.prototype),{
  tab:'scene',loaded:true,byFloor:true,grouping:'preset',search:{},data:{},query:'',
  entries:[{id:'cat',name:'Кот',tokens:[{id:'one',floor:'a'},{id:'two',floor:'b'}]}],
  o:{context:()=>'scene',floors:()=>({a:{},b:{}}),floor:()=>floor,setFloor:()=>assert.fail('duplicate floor request')},
  syncSelection(){},save(){},updateLayerContext(){},
  filter(){
   this.rows=searchCatalogue(x.tree,x.folder,'',String,true).items;
   this.visible=new Map(this.rows.map(e=>[e.rowKey,e]));
  }
 });
 const x=panel.explorer=Object.assign(Object.create(BestiaryExplorer.prototype),{
  panel,states:new Map(),render(){}
 });
 x.navigation=Object.assign(Object.create(FolderNavigation.prototype),{owner:x});
 x.setData();panel.filter();x.openTokens('b','two');
 assert.equal(x.folder,'b/tokens');assert.deepEqual([...x.selection],['t:two']);
 floor='b';panel.floorChanged();
 assert.deepEqual([...x.selection],['t:two']);
});

test('characters reappear synchronously and a cancelled refresh cannot overwrite the next one',async t=>{
 const requests=[],renders=[],node={style:{},replaceChildren(){}};
 let scene='one';
 const p=Object.assign(Object.create(Bestiary.prototype),{
  identity:'gm',o:{identity:()=>'gm',context:()=>scene,allowed:()=>true,markSelection(){},
   load:signal=>new Promise(resolve=>requests.push({resolve,signal}))},
  ui:{address:node,split:{open:()=>({view:'small',tile:76,visible:true}),close(){}}},
  explorer:{ui:{tree:node},attachLayers(){},releaseLayers(){},scroller:()=>node},
  mount:{},scroll:{scrollTop:90},grid:node,footer:node,ro:{observe(){},disconnect(){}},
  covers:new Map(),byKey:new Map(),generation:0,restore(){},save(){},cancel(){},updateHeader(){},
  rebuild(){renders.push(this.entries[0].name);}
 });
 t.after(()=>{p.close();p.discardCatalogue();});
 const reply=async(i,name)=>{
  requests[i].resolve({entries:[{id:'one',name}]});
  await new Promise(resolve=>setImmediate(resolve));
 };
 p.open();await reply(0,'first');
 const pool=p.pool;
 p.close();p.open();
 assert.equal(p.pool,pool);assert.equal(p.loaded,true);
 assert.deepEqual(renders,['first','first']);
 p.close();p.open();
 assert.ok(requests[1].signal.aborted);
 await reply(1,'stale');
 assert.equal(p.controller.signal,requests[2].signal);
 await reply(2,'current');
 assert.deepEqual(renders,['first','first','first','current']);
 p.close();scene='two';p.open();
 assert.ok(pool.closed);assert.equal(p.loaded,false);
 await reply(3,'other scene');
 p.close();p.changed();
 assert.equal(p.data,null);assert.equal(p.returnTimer,null);
});

test('media restores the visible window before its refresh, then releases it on invalidation',async t=>{
 const cancel=globalThis.cancelAnimationFrame;
 globalThis.cancelAnimationFrame=()=>{};
 t.after(()=>{if(cancel)globalThis.cancelAnimationFrame=cancel;else delete globalThis.cancelAnimationFrame;});
 const calls=[],view={open:()=>({view:'small',tile:76}),close(){}},tree={scrollTop:40};
 const loader={pause:()=>calls.push('pause'),observe:()=>calls.push('observe'),destroy:()=>calls.push('destroy')};
 const media=Object.assign(Object.create(CampaignMediaLibrary.prototype),{
  opened:true,ready:true,identity:()=>'gm',lastIdentity:'gm',allowed:()=>true,latestRevision:1,catalog:{revision:1},
  previewLoader:loader,scroll:{scrollTop:512},ui:{treePane:{querySelector:()=>tree},split:view,viewMenu:{},emptyGallery:{}},
  ro:{observe(){},disconnect(){}},toggle:{classList:{add(){},remove(){}},setAttribute(){}},mount:{focus(){}},
  tree:{closeMenu(){}},cards:new Map([['file',{img:{}}]]),grid:{style:{},replaceChildren(){}},spacer:{style:{}},
  setView(){},openTree(){},restorePrefs(){},savePrefs(){},renderAddress(){},finishDrag(){},closePreview(){},
  drawWindow:y=>calls.push(y),syncSelection(){},refresh:()=>calls.push('refresh')
 });
 t.after(()=>media.discardWindow());
 media.closePanel();media.scroll.scrollTop=0;tree.scrollTop=0;
 await media.open();
 assert.deepEqual(calls,['pause','observe',512,'refresh']);
 assert.equal(media.scroll.scrollTop,512);assert.equal(tree.scrollTop,40);
 media.closePanel();media.changed(2);
 assert.equal(media.previewLoader,null);assert.equal(media.cards.size,0);
 assert.equal(calls.at(-1),'destroy');
});

test('map loads grouping only for expanded character layers and ignores late replies after a refresh',async()=>{
 const requests=[],opened=[],errors=[],tokens={one:{id:'one',name:'Кот',floorId:'a'}};
 const row=floorId=>({dataset:{floorId,layerId:'layer-'+floorId},nextElementSibling:{},counter:{},querySelector(){return this.counter;}});
 let rows=[row('a'),row('b')];
 const layers={section:'layers',elements:{tree:{querySelectorAll:()=>rows}},expandedTokens:new Map(),openTokens:(...args)=>opened.push(args)};
 const panel={opened:false,grouping:'preset',o:{
  identity:()=>'gm',context:()=>'scene',allowed:()=>true,tokens:()=>tokens,layerTree:()=>layers,
  load:signal=>new Promise((resolve,reject)=>requests.push({resolve,reject,signal})),layersChanged:()=>characters.render(),
  toast:message=>errors.push(message)
 }};
 const characters=new SceneCharacters(panel);
 characters.render();
 assert.equal(requests.length,0);assert.equal(rows[0].counter.textContent,1);
 for(const r of rows)layers.expandedTokens.set(r.dataset.layerId,new Set());
 rows=[row('a'),row('b')];
 const [a,b]=rows.map(r=>r.nextElementSibling);
 characters.render();characters.render();
 assert.equal(requests.length,1);
 characters.invalidate();characters.render();
 assert.equal(requests.length,2);assert.ok(requests[0].signal.aborted);
 const reply=async(i,presetName)=>{
  requests[i].resolve({entries:[{presetName,tokens:[{id:'one'}]}]});
  await new Promise(resolve=>setImmediate(resolve));
 };
 await reply(1,'Новый');await reply(0,'Старый');
 assert.match(a.innerHTML,/Новый/);assert.doesNotMatch(a.innerHTML,/Старый/);
 tokens.one.floorId='b';characters.placementsChanged();
 assert.equal(a.innerHTML,'');assert.match(b.innerHTML,/Новый/);
 assert.equal(rows[0].counter.textContent,0);assert.equal(rows[1].counter.textContent,1);
 b.onclick({stopPropagation(){},target:{closest:()=>({dataset:{token:'one'}})}});
 assert.deepEqual(opened,[['b','one']]);assert.equal(layers.expandedTokens.size,2);
 assert.equal(requests.length,2);
 characters.invalidate();characters.render();requests[2].reject(Error('offline'));
 await new Promise(resolve=>setImmediate(resolve));
 assert.deepEqual(errors,['offline']);assert.match(b.innerHTML,/data-token="one"/);
 assert.doesNotMatch(b.innerHTML,/data-group=/);
});
