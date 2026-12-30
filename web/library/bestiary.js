import {avatarKey,tokenAvatarDetails} from '../characters/appearance.js';
import {GenerationClient,portrait,syncPortraits} from './bestiary-generation.js';
import {BrushEditor} from './bestiary-brush.js';
import {Wardrobe} from './bestiary-wardrobe.js';
import {ThumbnailPool} from '../characters/thumbnail-pool.js';
import {BestiaryExplorer,BESTIARY_TABS,entryKey,rowKey,placementOps,searchCatalogue,modeFor,canPlaceSaved,saveBeforeRepeating} from './bestiary-explorer.js';
import {btn,ib,esc,icon,labelForMode,clamp} from './bestiary-layout.js';
import {folderArt} from './media-layout.js';
import {sceneExplorer,viewSize,defaultView,tileView,galleryWindow,returnWindowMs} from './scene-explorer.js';
import {BestiaryActions} from './bestiary-actions.js';
export {BESTIARY_TABS,entryKey};
export function bestiaryWindow(count,width,height,scroll,size=108){
 const cols=Math.max(1,Math.floor((Math.max(1,width)-8)/size)),tile=Math.max(1,Math.floor((width-8-(cols-1)*6)/cols)),step=tile+43;
 const rows=Math.ceil(count/cols),first=Math.max(0,Math.floor(scroll/step)-1),last=Math.min(rows,Math.ceil((scroll+height)/step)+1);
 return {cols,tile,step,height:rows*step+8,start:Math.min(count,first*cols),end:Math.min(count,last*cols)};
}
export {ThumbnailPool};

const mod=e=>e.ctrlKey||e.metaKey;

export class Bestiary {
 constructor(mount,o){
  this.mount=mount;this.o=o;this.entries=[];this.items=[];this.byKey=new Map();this.generation=0;
  this.api=new GenerationClient(o);this.covers=new Map();
  mount.classList.add('bestiary-panel');mount.hidden=true;
  const ui=this.ui=sceneExplorer(mount,{
   search:'Поиск по сцене',
   tabs:btn('tab',icon('people')+'На сцене','','data-tab="scene"')+
    btn('tab',icon('folder')+'Коллекция','bestiary-root-folder','data-tab="collection" data-drop-tab="collection"')+
    btn('players',icon('person')+'Игроки','bestiary-root-folder','data-tab="heroes" data-drop-tab="heroes"'),
   tools:`<select aria-label="Группировать персонажей" data-ui="group"><option value="preset">По шаблону</option><option value="collection">Коллекция</option><option value="flat">Без папок</option></select>
    <select aria-label="Тип в коллекции" data-ui="kind" hidden><option value="">Все типы</option><option value="template">Шаблоны</option><option value="character">Персонажи</option><option value="brush">Кисти</option></select>
    <select aria-label="Сортировка" data-ui="sort"><option value="name">По имени</option><option value="kind">По типу</option></select>
    ${ib('newFolder','folderAdd','Создать папку','data-ui="newFolder"')}
    ${ib('newCharacter','plus','Создать персонажа','data-ui="newCharacter"')}
    ${ib('brush','brush','Создать кисть')}`,
   context:ib('newCharacter','person','Создать персонажа','data-ui="collectionAdd" hidden'),
   tree:'<div class="tree-scroll" data-ui="tree"></div>',
   gallery:'<div class="gallery-scroll" data-ui="scroll" tabindex="0"><div class="gallery" data-ui="gallery" role="listbox" aria-label="Персонажи" aria-multiselectable="true"></div></div>',
   footer:''
  });
  this.explorer=new BestiaryExplorer(this,ui);
  this.search=ui.query;this.scroll=ui.scroll;this.grid=ui.gallery;this.footer=ui.footer;
  this.group=ui.group;
  this.group.onchange=()=>{
   this.flat=this.group.value==='flat';
   if(!this.flat)this.grouping=this.group.value;
   this.save();if(this.loaded)this.rebuild();
  };
  ui.sort.onchange=()=>{this.sort=ui.sort.value;if(this.loaded)this.filter();};
  ui.kind.onchange=()=>{this.kind=ui.kind.value;this.explorer.clearSelection();if(this.loaded)this.filter();};
  for(const button of ui.viewMenu.querySelectorAll('[data-view]'))button.onclick=()=>{
   this.view=button.dataset.view==='list'?'rows':button.dataset.view;
   this.tile=viewSize[this.view]||this.tile;
   ui.viewMenu.open=false;this.save();this.applyView();this.range=null;this.schedule();
  };
  ui.tileSize.oninput=()=>{
   this.tile=ui.tileSize.valueAsNumber;this.view=tileView(this.tile);
   this.applyView();this.range=null;this.schedule();
  };
  ui.tileSize.onchange=()=>this.save();
  this.layer=document.createElement('div');this.layer.className='bc-layer';
  this.layer.innerHTML=['context','tooltip','art-preview','drag-ghost','drop-ring','placement-banner'].map(c=>'<div class="'+c+'" hidden></div>').join('');
  document.body.append(this.layer);
  [this.menu,this.tip,this.preview,this.ghost,this.ring,this.banner]=this.layer.children;
  this.actions=new BestiaryActions(this);
  this.scroll.addEventListener('scroll',()=>{this.menu.hidden=true;this.hideTip();});
  this.search.oninput=()=>{this.query=this.search.value;if(this.loaded)this.filter();};
  this.ro=new ResizeObserver(()=>this.schedule());this.scroll.onscroll=()=>this.schedule();
  mount.onclick=e=>this.click(e);
  mount.oncontextmenu=e=>{if(!e.defaultPrevented&&(!e.target.closest('.scene-tree')||e.target.closest('.token-groups')))this.actions.context(e);};
  mount.onpointerdown=e=>this.down(e);mount.onpointerover=e=>this.over(e);
  mount.onpointerout=e=>{
   for(const selector of ['[data-tip]','[data-card]']){
    const el=e.target.closest(selector);
    if(el&&!el.contains(e.relatedTarget)){
     if(selector==='[data-tip]')this.hideTip();else this.setHover(null);
    }
   }
  };
  this.banner.onclick=()=>this.cancel();
  window.addEventListener('keydown',e=>this.keyboard(e,true),true);
  window.addEventListener('keyup',e=>this.keyboard(e,false),true);
  window.addEventListener('blur',()=>{this.alt=false;this.cancel();});
  window.addEventListener('pointermove',e=>this.move(e),true);
  window.addEventListener('pointerup',e=>this.up(e),true);
  window.addEventListener('pointercancel',()=>this.cancel());
  window.addEventListener('pointerdown',e=>{
   if(!this.menu.contains(e.target))this.menu.hidden=true;
   if(!ui.viewMenu.contains(e.target))ui.viewMenu.open=false;
  },true);
 }
 restore(){
  const key=this.o.identity();
  if(key===this.identity)return;
  this.identity=key;let prefs={};
  try{prefs=JSON.parse(localStorage.getItem('atlas-bestiary-v1/'+key))||{};}catch{}
  this.tab=BESTIARY_TABS.some(([k])=>k===prefs.tab)?prefs.tab:'scene';
  this.view=prefs.view==='rows'||Object.hasOwn(viewSize,prefs.view)?prefs.view:defaultView;
  this.tile=clamp(Number(prefs.tile)||viewSize[this.view]||viewSize[defaultView],64,164);
  this.sort='name';this.kind='';this.savedScroll=this.savedTreeScroll=0;
  this.flat=!!prefs.flat;this.byFloor=prefs.byFloor!==false;
  this.grouping=prefs.grouping==='collection'?'collection':'preset';
  this.query=this.search.value='';this.clipboard=[];this.sceneClipboard=null;
  this.explorer.states.clear();this.explorer.stateKey=null;this.explorer.clearSelection();
 }
 save(){
  if(!this.identity)return;
  const {tab,view,tile,byFloor,flat,grouping}=this;
  this.ui.split.rememberView(view==='rows'?'list':view,tile);
  try{localStorage.setItem('atlas-bestiary-v1/'+this.identity,JSON.stringify({tab,view,tile,byFloor,flat,grouping}));}catch{}
 }
 open(tokenFloor){
  if(this.opened)return;
  if(this.returnTimer){
   clearTimeout(this.returnTimer);this.returnTimer=null;
   if(this.identity!==this.o.identity()||this.dataContext!==this.o.context()||!this.o.allowed())this.discardCatalogue();
  }
  this.explorer.characters?.cancelLoad();
  this.restore();this.opened=true;this.mount.hidden=false;this.pool??=new ThumbnailPool(this.o.thumb);
  const prefs=this.ui.split.open(this.identity,this.view==='rows'?'list':this.view,this.tile);
  this.view=prefs.view==='list'?'rows':prefs.view;this.tile=prefs.tile;this.treeVisible=prefs.visible;
  this.tokenFloor=tokenFloor;
  if(tokenFloor){
   this.tab='scene';this.treeVisible=true;
   if(!this.o.layerTree?.()){this.byFloor=true;this.flat=false;}
   this.o.setFloor(tokenFloor);
  }
  if(this.dataContext!=null&&this.data){
   this.loaded=true;this.rebuild(true,this.tokenFloor);
  }else{
   this.updateHeader();
   this.explorer.attachLayers();
   if(this.treeVisible&&this.savedTreeScroll!=null){
    this.explorer.scroller().scrollTop=this.savedTreeScroll;
    if(this.explorer.layers)this.savedTreeScroll=null;
   }
  }
  this.ro.observe(this.scroll);this.refresh();
 }
 close(){
  if(!this.opened)return;
  this.work?.close();this.reveal=null;this.treeTarget=null;
  this.save();this.cancel();this.ui.split.close();
  if(this.loaded){
   this.savedScroll=this.scroll.scrollTop;
   if(this.treeVisible)this.savedTreeScroll=this.explorer.scroller().scrollTop;
  }
  this.explorer.releaseLayers();
  this.o.markSelection(null);
  const keep=this.loaded&&!this.invalidated&&this.o.allowed()&&this.identity===this.o.identity()&&this.dataContext===this.o.context();
  this.opened=this.loaded=false;this.mount.hidden=true;this.generation++;
  this.controller?.abort();this.controller=null;this.again=false;
  clearTimeout(this.refreshTimer);this.refreshTimer=null;this.ro.disconnect();
  this.items=[];
  this.footer.replaceChildren();this.ui.address.replaceChildren();
  this.explorer.tree=null;this.explorer.ui.tree.replaceChildren();this.visible?.clear();this.rows=[];this.hover=null;
  if(keep){
   this.pool.retainLoaded();
   this.returnTimer=setTimeout(()=>this.discardCatalogue(),returnWindowMs);
  }else this.discardCatalogue();
 }
 discardCatalogue(){
  clearTimeout(this.returnTimer);this.returnTimer=null;
  this.pool?.destroy();this.pool=null;this.covers.clear();
  this.grid.replaceChildren();this.lastCards=null;
  this.grid.style.paddingTop=this.grid.style.paddingBottom=this.grid.style.gridAutoRows='';
  this.byKey.clear();this.entries=[];this.data=null;this.dataContext=null;
 }
 changed(){
  this.explorer.characters?.invalidate();
  if(!this.opened){
   if(this.returnTimer)this.discardCatalogue();
   this.o.layersChanged?.();return;
  }
  this.invalidated=true;
  clearTimeout(this.refreshTimer);this.refreshTimer=setTimeout(()=>{this.refreshTimer=null;this.refresh();},100);
 }
 async refresh(){
  if(!this.opened||!this.o.allowed())return;
  if(this.controller){this.again=true;return;}
  const gen=++this.generation,context=this.o.context(),controller=this.controller=new AbortController();
  const progress=!this.loaded?setTimeout(()=>{
   if(this.controller===controller)this.grid.textContent='Загрузка…';
  },150):null;
  try{
   const data=await this.o.load(controller.signal);
   if(gen!==this.generation||!this.opened||context!==this.o.context())return;
   this.data=data;this.dataContext=context;data.brushes??=[];
   for(const e of data.brushes)data.entries.push({...e,brush:true,key:'b:'+e.id});
   this.entries=data.entries;this.byKey=indexEntries(this.entries);
   this.explorer.characters?.accept(this.entries);
   this.invalidated=!!(this.again||this.refreshTimer);
   this.loaded=true;this.rebuild(true,this.tokenFloor);
   if(this.treeTarget){
    const {floor,token}=this.treeTarget;this.treeTarget=null;
    this.explorer.openTokens(floor,token);
   }
   if(this.reveal&&gen>=this.reveal.generation){
    const {tab,folder,keys,mode}=this.reveal;this.reveal=null;
    this.showKeys(tab,folder,keys,mode);
   }
  }catch(e){
   if(!controller.signal.aborted){
    this.invalidated=true;
    if(!this.loaded)this.grid.textContent='Не удалось загрузить каталог';
    if(this.explorer.layers)this.explorer.characters.render(true);
    this.o.toast(e.message);
   }
  }finally{
   clearTimeout(progress);
   if(this.controller===controller){
    this.controller=null;if(this.again&&this.opened){this.again=false;this.refresh();}
   }
  }
 }
 revealAfterRefresh(tab,folder,keys){
  this.reveal={tab,folder,keys,generation:this.generation+1};this.refresh();
 }
 floorChanged(){
  if(this.reveal?.tab==='scene')this.reveal=null;
  if(this.work?.paint)this.work.back();
  if(!this.loaded||this.tab!=='scene')return;
  this.updateLayerContext();
  if(!this.byFloor||this.flat)return;
  const path=encodeURIComponent(this.o.floor())+'/tokens';
  if(!this.explorer.folder.startsWith(path))this.explorer.changeFolder(path);
 }
 showKeys(tab,folder,keys,mode='replace'){
  if(!this.loaded){
   this.reveal={tab,folder,keys,mode,generation:this.generation};
   if(!this.controller)this.refresh();
   return;
  }
  this.reveal=null;
  const x=this.explorer;
  if(tab==='scene'&&!folder&&this.byFloor&&!this.flat)folder=encodeURIComponent(this.o.floor())+'/tokens';
  const keep=mode!=='replace'&&tab===this.tab?[...x.selection]:[];
  const switched=this.tab!==tab;
  if(switched){this.tab=tab;this.rebuild();}
  // The map or the shared tree already requested the target floor.
  const revealHidden=tab==='collection'&&this.kind&&keys.some(key=>!this.visible.has(key));
  if(revealHidden)this.kind='';
  if(switched||folder!==x.folder||this.query||revealHidden)x.changeFolder(x.tree.nodes.has(folder)?folder:'',false,false);
  // A map gesture addresses placements. A second token may share the same sheet.
  x.tokenSelection=tab==='scene';
  x.selection=new Set(keep.filter(k=>this.visible.has(k)));
  for(const key of keys)if(this.visible.has(key)){
   if(mode==='toggle'&&x.selection.has(key))x.selection.delete(key);else x.selection.add(key);
  }
  x.anchor=keys.length===1?keys[0]:null;
  this.syncSelection();this.save();
  const i=this.rows.findIndex(v=>x.selection.has(rowKey(v)));
  if(i>=0&&this.layout){
   this.scroll.scrollTop=Math.max(0,Math.floor(i/this.layout.cols)*this.layout.step-this.scroll.clientHeight/3);
   this.schedule();
  }
 }
 rebuild(keep=false,tokenFloor){
  this.explorer.setData(tokenFloor);this.filter(keep);
  if(tokenFloor){
   this.tokenFloor=null;
   if(!this.explorer.layers)this.explorer.scroller().querySelector('.tree-row.active')?.scrollIntoView({block:'nearest'});
  }
 }
 applyView(){
  this.grid.className='gallery '+this.view;
  this.ui.showView(this.view==='rows'?'list':this.view,this.tile);
 }
 updateLayerContext(){
  const {ui}=this,floors=this.o.floors();
  ui.targetName.title=ui.targetName.textContent=floors[this.o.floor()]?.name||'';
 }
 updateHeader(){
  const {mount,ui,tab}=this,scene=tab==='scene',collection=tab==='collection';
  for(const b of mount.querySelectorAll('[data-tab]'))b.setAttribute('aria-pressed',String(b.dataset.tab===tab));
  ui.group.hidden=!scene;ui.group.value=this.flat?'flat':this.grouping;
  ui.sort.hidden=scene;ui.sort.value=this.sort;
  ui.kind.hidden=!collection;ui.kind.value=this.kind;
  ui.newFolder.hidden=ui.collectionAdd.hidden=!collection;
  ui.newCharacter.hidden=collection;
  ui.treeTitle.textContent=scene?'Слои сцены':collection?'Папки':'Игроки';
  if(scene)this.updateLayerContext();
  else{
   ui.targetName.title=ui.targetName.textContent=this.explorer.tree?.nodes.get(this.explorer.folder)?.name||ui.treeTitle.textContent;
  }
  ui.split.visible(this.treeVisible);
  this.search.placeholder={collection:'Поиск по коллекции',scene:'Поиск по сцене',heroes:'Имя или игрок'}[tab];
  this.search.setAttribute('aria-label',this.search.placeholder);
  this.applyView();
 }
 filter(keep=false){
  const scroll=this.savedScroll??(keep?this.scroll.scrollTop:0);
  this.savedScroll=null;
  const x=this.explorer;
  this.updateHeader();
  x.address();
  const type=e=>e.brush?0:e.preset?1:2;
  const order=(a,b)=>(this.sort==='kind'?type(a)-type(b):0)||a.name.localeCompare(b.name,'ru');
  const {folders,items}=searchCatalogue(x.tree,x.folder,this.query,this.o.ownerName,
   this.tab==='scene'||this.treeVisible,this.tab==='scene'?undefined:order,this.tab==='collection'?this.kind:'');
  this.items=items;this.rows=[...folders,...items];this.visible=new Map(items.map(e=>[rowKey(e),e]));
  for(const k of x.selection)if(!this.visible.has(k))x.selection.delete(k);
  if(this.tab==='scene'&&!x.tokenSelection&&x.selection.size){
   // A search or refresh can bring additional placements into the current list.
   const keys=new Set(this.selected().map(entryKey));
   for(const item of items)if(keys.has(entryKey(item)))x.selection.add(rowKey(item));
  }
  this.range=null;
  this.render(scroll);this.scroll.scrollTop=scroll;this.syncSelection();
  if(this.treeVisible&&this.savedTreeScroll!=null){x.scroller().scrollTop=this.savedTreeScroll;this.savedTreeScroll=null;}
 }
 schedule(){
  if(!this.loaded||this.frame)return;
  this.frame=requestAnimationFrame(()=>{this.frame=null;if(this.loaded)this.render(this.scroll.scrollTop);});
 }
 render(scroll){
  const {grid,rows}=this;
  const width=grid.clientWidth;
  if(!width)return;
  const {cols,rowH:step,start,end,offset,total,gap}=galleryWindow(rows.length,width,this.scroll.clientHeight,scroll,this.tile,this.view==='rows');
  this.layout={step,cols};
  const range=[width,cols,start,end].join('/');
  if(range===this.range)return;
  this.setHover(null);
  this.range=range;
  grid.style.gridTemplateColumns='repeat('+cols+',minmax(0,1fr))';
  grid.style.gridAutoRows=rows.length?(step-gap)+'px':'auto';
  grid.style.paddingTop=offset+'px';grid.style.paddingBottom=Math.max(0,total+gap-Math.ceil(end/cols)*step)+'px';
  const cards=rows.slice(start,end).map(e=>this.card(e)).join('')||
   '<div class="empty" style="grid-column:1/-1">'+(this.query.trim()||this.tab==='collection'&&this.kind?'Ничего не найдено'+btn('clearSearch',icon('reset')+' Сбросить фильтры','quiet'):'Папка пуста'+(this.explorer.folder?btn('folder','Показать все','quiet','data-path=""'):''))+'</div>';
  // Keep decoded portraits and keyboard focus when a background refresh changes no visible cards.
  if(this.lastCards!==cards){grid.innerHTML=cards;this.lastCards=cards;}
  syncPortraits(this.pool,grid);
  if(this.tab==='collection')this.loadCovers();
 }
 async loadCovers(){
  if(this.coverBusy===this.pool)return;
  const cards=[...this.grid.querySelectorAll('[data-cover]')];
  const missing=cards.filter(n=>!this.covers.has(n.dataset.cover)).slice(0,16);
  if(!missing.length)return;
  const ids=missing.map(n=>this.visible.get(n.closest('[data-card]').dataset.card).id);
  const pool=this.coverBusy=this.pool;
  try{
   const data=await this.api.query({op:'covers',ids});
   if(!this.opened||this.pool!==pool)return;
   for(let i=0;i<ids.length;i++){
    const html=(data[ids[i]]||[]).map(portrait).join('')||icon('brush');
    this.covers.set(missing[i].dataset.cover,html);
    if(this.covers.size>128)this.covers.delete(this.covers.keys().next().value);
   }
   for(const n of this.grid.querySelectorAll('[data-cover]'))if(this.covers.has(n.dataset.cover)){n.innerHTML=this.covers.get(n.dataset.cover);n.removeAttribute('data-cover');}
   syncPortraits(this.pool,this.grid);
  }catch{return;}
  finally{if(this.coverBusy===pool)this.coverBusy=null;}
  if(this.opened&&this.tab==='collection')this.loadCovers();
 }
 card(e){
  const list=this.view==='rows',scene=this.tab==='scene';
  const info=(name,meta)=>'<div class="card-info"><span class="card-name" data-tip="'+esc(name)+'">'+esc(name)+'</span>'+((meta||!list&&(scene||this.query.trim()))?'<span class="card-meta">'+esc(meta||'')+'</span>':'')+'</div>';
  if(e.children){
   const drop=this.tab==='collection'||this.tab==='heroes'?'data-drop-tab="'+this.tab+'" data-dest="'+esc(e.path)+'"':'';
   return '<div class="card folder" data-path="'+esc(e.path)+'" tabindex="0" role="button" '+drop+'><div class="art">'+folderArt.replace('<svg ','<svg class="folder-art" ')+'</div>'+info(e.name,'Папка')+'</div>';
  }
  const selected=this.explorer.selection.has(rowKey(e));
  const temporary=!canPlaceSaved(e),kind=e.brush?'brush':e.preset?'template':temporary?'clock':'person';
  const tip=e.brush?'Кисть · Двойной клик открывает настройки. Перетащите на карту для рисования.':e.preset?'Шаблон · Выберите несколько и нажмите ПКМ для создания кисти.':
   (temporary?'Временный персонаж':'Сохранён в коллекции')+' · ПКМ по значку меняет статус\n'+labelForMode(modeFor(e))+' при перетаскивании\nCtrl — '+(temporary?saveBeforeRepeating:labelForMode(modeFor(e,true)));
  const badge=ib('badge',kind,tip,'','card-badge '+kind);
  const center='<div class="card-bottom-tools">'+(scene?ib('center','center','На карте','','small'):'')+ib('context','more','Действия','','small')+'</div>';
  const check=ib('toggleSelection','check','Выделить · Shift для диапазона','role="checkbox" aria-checked="'+selected+'"','card-check');
  const key=e.id+'/'+e.revision+'/'+this.data.registry;
  const image=e.brush?'<div class="bc-pile" data-cover="'+esc(key)+'">'+(this.covers.get(key)||icon('brush'))+'</div>'+(e.maximum?'<b class="bc-count">'+e.maximum+'</b>':''):portrait(e);
  const meta=scene?[this.o.health(e),e.floorId!==this.o.floor()?e.floorName:''].filter(Boolean).join(' · '):
   this.tab==='heroes'?(e.ownerIds||[]).map(this.o.ownerName).join(', '):
   this.query.trim()&&e.folder?e.folder:e.brush?'Кисть':e.preset?'Шаблон':'Сохранённый';
  return '<div class="card '+(selected?'selected':'')+'" data-card="'+esc(rowKey(e))+'" role="option" aria-selected="'+selected+'" tabindex="0" aria-label="'+esc(e.name)+'"><div class="art">'+image+badge+(list?'':check+center)+'</div>'+info(e.name,meta)+(list?center+check:'')+'</div>';
 }
 syncSelection(){
  const selected=this.explorer.selection,n=selected.size,count=this.items.length,entries=this.selected();
  const scene=this.tab==='scene'&&n;
  this.o.markSelection(scene&&!this.explorer.tokenSelection?new Set(entries.map(e=>e.id)):null,
   scene&&this.explorer.tokenSelection?new Set(entries.map(e=>e.tokenId)):null);
  for(const node of this.grid.querySelectorAll('[data-card]')){
   const on=selected.has(node.dataset.card);node.classList.toggle('selected',on);node.setAttribute('aria-selected',String(on));
   node.querySelector('.card-check').setAttribute('aria-checked',String(on));
  }
  const one=n===1&&entries[0],brush=entries.some(e=>e.brush),templates=n&&entries.every(e=>e.preset||e.brush);
  const title=one?one.name+(one.brush&&one.maximum?' · '+one.maximum:''):n?'Выбрано · '+n:'Всего · '+count;
  const bio=one?.brush?one.templates?.join(', '):one?[...(tokenAvatarDetails(one)||[]).slice(0,3).map(([,v])=>v),one.presetName,one.brushName].filter(Boolean).join(' · '):'';
  const controls=btn('selectAll','Выбрать все','quiet','data-tip="Выбрать все · Ctrl + A" '+(count?'':'disabled'))+(n?ib('clearSelection','close','Снять выбор · Esc'):'');
  const status='<div class="footer-status"><strong data-tip="'+esc(title)+'">'+esc(title)+'</strong><small data-tip="'+esc(bio)+'">'+esc(bio)+'</small>'+controls+'</div>';
  const sheet=btn('sheet','Открыть','primary'),more=ib('selectionMenu','more','Действия');
  let actions;
  if(!n)actions=ib('import','upload','Импорт TOML')+btn('brush',icon('brush')+' Кисть')+btn('newCharacter',icon('plus')+' Персонаж','primary');
  else if(one?.brush)actions=btn('editBrush',icon('edit')+' Настроить')+btn('drawBrush',icon('brush')+' Рисовать','primary');
  else if(this.tab==='scene')actions=(one?ib('locate','center','На карте'):'')+ib('quick','roll','Сменить наряд')+
   btn('wardrobe',icon('dress')+' Подобрать')+ib('remove','trash','Убрать со сцены','','danger')+(one?sheet:btn('selectionMenu','Действия','primary'));
  else actions=more+(templates?btn('compose',icon('brush')+' Создать кисть'):one?btn('sheet',icon('book')+' Открыть'):'')+
   (!brush?btn('place',icon('pin')+' На карту','primary'):templates?btn('editBrush',icon('edit')+' Настроить','primary'):btn('selectionMenu','Действия','primary'));
  this.footer.innerHTML=status+'<div class="footer-actions">'+actions+'</div>';
 }
 selected(){return [...this.explorer.selection].map(k=>this.visible.get(k)).filter(Boolean);}

 leavePlayers(){
  this.tab=this.playersFrom||'scene';this.rebuild();this.save();
 }
 click(ev){
  if(ev.target.closest('[data-act=close]'))return this.o.close();
  if(this.suppress||!this.loaded)return;
  const target=ev.target,b=target.closest('[data-act]'),act=b?.dataset.act,x=this.explorer;
  if(target.closest('.view-menu'))return;
  const item=this.visible.get(target.closest('[data-card]')?.dataset.card);
  if(act==='tab'||act==='players'){
   if(act==='players'){
    if(this.tab==='heroes')return this.leavePlayers();
    this.playersFrom=this.tab;
   }
   const tab=act==='players'?'heroes':b.dataset.tab;
   if(this.tab===tab)return;
   this.tab=tab;this.rebuild();this.save();
  }else if(act==='newCharacter')return this.actions.run(act,{path:this.tab==='collection'?x.folder:''});
  else if(act==='clearSearch'){this.query=this.search.value='';if(this.tab==='collection')this.kind='';this.filter();}
  else if(act==='images')return this.o.images(decodeURIComponent(b.dataset.path),b.dataset.layer);
  else if(act==='context'||act==='badge')return this.actions.context(ev);
  else if(act==='folderMenu')return this.actions.context(ev);
  else if(act==='selectionMenu')return this.actions.context(ev,this.selected()[0]);
  else if(act==='help')return this.actions.help();
  else if(act==='brush')return this.editBrush([]);
  else if(act==='editBrush'||act==='compose'||act==='drawBrush')return this.editBrush(this.selected(),act==='drawBrush'?'draw':'edit');
  else if(act==='clearSelection'){x.clearSelection();this.syncSelection();}
  else if(act==='sheet')return this.openSheet(this.selected()[0],false);
  else if(act==='locate')return this.o.center(this.selected()[0]);
  else if(act==='quick'||act==='wardrobe')return this.fit(this.selected(),act==='quick');
  else if(act==='folder'||target.closest('.card.folder'))x.changeFolder((b||target.closest('.card.folder')).dataset.path);
  else if(act==='expand')x.toggle(b.dataset.path);
  else if(act==='center')this.o.center(item);
  else if(act==='toggleSelection')x.select(item,{ctrlKey:true,shiftKey:ev.shiftKey});
  else if(act==='selectAll'){x.selection=new Set(this.visible.keys());this.syncSelection();}
  else if(act==='place')this.start(this.selected());
  else if(act==='remove')this.actions.remove(this.selected());
  else if(act==='more')this.actions.options(b);
  else if(act)this.actions.run(act);
  else if(item){
   if(ev.detail===2&&!mod(ev)&&!ev.shiftKey)return this.activate(item);
   if(item.preset&&!ev.shiftKey&&this.selected().every(e=>e.preset))x.select(item,{ctrlKey:true});
   else x.select(item,ev);
  }
 }
 activate(item){if(item.brush||item.preset)return this.editBrush([item]);this.openSheet(item,false);}
 editBrush(items,mode,event){
  if(items.some(e=>!e.preset&&!e.brush))return this.o.toast('Выберите только шаблоны и кисти');
  if(items.length>512)return this.o.toast('Выберите до 512 шаблонов и кистей');
  new BrushEditor(this,items,mode,event);
 }
 fit(entries,quick){if(!this.work)new Wardrobe(this,entries,quick);}
 openSheet(e,float){
  this.o.openEntry(e,float,{id:e.id,folder:e.folder,tab:this.tab,session:this.o.identity(),scene:this.o.context()});
 }
 copyTokens(){
  const entries=this.selected();
  if(entries.length>512){this.sceneClipboard=null;return this.o.toast('Выберите до 512 токенов');}
  // Copy the current character instance, even for an imported template in link mode.
  this.sceneClipboard={scene:this.o.context(),keys:entries.map(e=>'c:'+e.id)};
  this.o.toast('Скопировано токенов · '+entries.length);
 }
 pasteTokens(){
  const {scene,keys}=this.sceneClipboard;
  if(scene!==this.o.context()||keys.some(k=>!this.byKey.has(k))){
   this.sceneClipboard=null;return this.o.toast('Скопированные персонажи больше недоступны');
  }
  const point=this.pointer?.target===this.o.canvas?this.pointer:null;
  this.o.place(keys.map(key=>({key,copy:true,count:1})),point);
 }
 keyboard(e,down){
  if(!this.opened||!this.loaded||e.defaultPrevented||e.isComposing||document.querySelector('dialog[open]'))return;
  if(e.key==='F2'&&e.target.closest?.('.scene-tree .tree-item-name'))return;
  if(this.work){
   if(down&&e.key==='Escape'){
    if(!this.menu.hidden)this.menu.hidden=true;else this.work.back();
    e.preventDefault();e.stopImmediatePropagation();
   }
   return;
  }
  if(e.key==='Alt'){this.alt=down;this.hideTip();if(down)this.showPreview();else this.hidePreview();}
  if((e.key==='Control'||e.key==='Meta')&&this.drag?.active){this.drag.ctrl=mod(e);this.dragAt(this.drag);return;}
  if(!down)return;
  const x=this.explorer,key=e.key;
  if(this.o.mapGesture?.())return;
  if(key==='Escape'&&this.ui.viewMenu.open){
   this.ui.viewMenu.open=false;e.preventDefault();e.stopImmediatePropagation();return;
  }
  if(key==='Escape'&&x.layers?.contextMenu)return;
  if(key==='Escape'&&(this.drag||this.pending||!this.menu.hidden||x.selection.size)){
   this.cancel();x.clearSelection();this.syncSelection();
  }else if(e.target.closest?.('input,textarea,select,[contenteditable=true]')||this.o.floating()&&e.target!==this.o.canvas)return;
  else if(key==='Escape'&&this.tab==='heroes')this.leavePlayers();
  else if(e.altKey&&key==='ArrowLeft')x.travel(-1);
  else if(e.altKey&&key==='ArrowRight')x.travel(1);
  else if(e.altKey&&key==='ArrowUp')x.ui.navUp.click();
  else if(mod(e)&&e.code==='KeyA'){x.selection=new Set(this.visible.keys());this.syncSelection();}
  else if(this.tab==='scene'&&mod(e)&&!e.altKey&&!e.shiftKey&&e.code==='KeyC'&&x.selection.size){
   if(!e.repeat)this.copyTokens();
  }else if(this.tab==='scene'&&mod(e)&&!e.altKey&&!e.shiftKey&&e.code==='KeyV'&&this.sceneClipboard){
   if(!e.repeat)this.pasteTokens();
  }
  else if(mod(e)&&e.code==='KeyC'&&this.tab==='collection'&&x.selection.size){
   this.clipboard=this.selected().map(entryKey);this.o.toast('Скопировано: '+this.clipboard.length);
  }else if(mod(e)&&e.code==='KeyV'&&this.tab==='collection'&&this.clipboard.length){
   this.actions.duplicate(this.clipboard.map(k=>this.byKey.get(k)).filter(Boolean),x.folder);
  }else if(key==='F2'&&x.selection.size){
   const entries=this.selected();
   if(entries.every(e=>entryKey(e)===entryKey(entries[0])))this.actions.rename(entries[0]);
  }
  else if(key==='Delete'&&x.selection.size){if(!e.repeat)this.actions.remove(this.selected());}
  else if(key==='Enter'&&e.target.matches?.('[data-card]'))this.activate(this.visible.get(e.target.dataset.card));
  else if((key==='Enter'||key===' '&&!this.o.canvas.matches(':hover'))&&e.target.closest?.('.card')&&!e.target.closest('button'))e.target.click();
  else return;
  e.preventDefault();e.stopImmediatePropagation();
 }
 start(entries,forced,count=1){
  this.cancel();
  this.pending=placementOps(entries,false,forced,count);
  if(!this.pending)return this.o.toast(saveBeforeRepeating);
  const n=this.pending.length*count;
  const title=this.pending.every(o=>o.copy)?(n===1?'Независимая копия':'Независимые копии · '+n):this.pending.every(o=>!o.copy)?(n===1?'Разместить сохранённого':'Разместить сохранённых · '+n):'Разместить выбранных персонажей';
  this.banner.innerHTML='<strong>'+title+' · укажите место на карте</strong>'+btn('cancelPlace','Esc · Отмена','quiet');
  this.banner.style.top=this.o.canvas.getBoundingClientRect().top+14+'px';this.banner.hidden=false;
  if(innerWidth<=570)this.mount.closest('#sceneDock')?.classList.add('bc-placing');
 }
 complete(ops,e){this.cancel();this.o.place(ops,e);}
 cancel(){
  this.drag=null;this.pending=null;this.hideTip();this.hidePreview();
  this.highlightDrop(null);this.menu.hidden=this.ring.hidden=this.banner.hidden=this.ghost.hidden=true;
  this.mount.closest('#sceneDock')?.classList.remove('bc-placing');
  this.setHover(null);
 }
 down(e){
  if(e.button!==0||!this.loaded)return;
  if(e.target.closest('button'))return;
  const card=e.target.closest('[data-card]'),item=this.visible.get(card?.dataset.card);if(!item)return;
  const items=this.explorer.selection.has(rowKey(item))?this.selected():[item];
  const brush=items.some(e=>e.brush),paintable=brush&&items.every(e=>e.brush||e.preset);
  this.drag={id:e.pointerId,sx:e.clientX,sy:e.clientY,items,brush,paintable,normal:placementOps(items),inverse:placementOps(items,true),img:card.querySelector('img')?.src};
 }
 move(e){
  if(!this.opened)return;
  this.pointer=e;
  const d=this.drag;
  if(d?.id===e.pointerId){
   d.x=e.clientX;d.y=e.clientY;d.ctrl=mod(e);
   if(!d.active&&Math.hypot(d.x-d.sx,d.y-d.sy)>=5){
    this.cancel();this.drag=d;d.active=true;
   }
   if(d.active){e.preventDefault();this.dragAt(d);}return;
  }
  if(this.pending)this.dropRing(e.target===this.o.canvas,e.clientX,e.clientY);
  if(!this.preview.hidden)this.positionPreview();
 }
 dropRing(on,x,y){this.ring.hidden=!on;if(on)Object.assign(this.ring.style,{left:x+'px',top:y+'px'});}
 highlightDrop(node){
  if(node===this.dest)return;
  this.dest?.classList.remove('drop-target');this.dest=node;node?.classList.add('drop-target');
 }
 dragAt(d){
  const node=document.elementFromPoint(d.x,d.y),folder=node?.closest('[data-dest],[data-drop-tab]'),ops=d.ctrl?d.inverse:d.normal;
  this.highlightDrop(folder);
  const {brush,paintable}=d;
  this.dropRing(node===this.o.canvas&&(!!ops||paintable),d.x,d.y);
  const key=JSON.stringify([d.ctrl,folder?.dataset.dropTab,folder?.dataset.dest]);
  if(key!==d.caption){
   d.caption=key;
   const copy=ops?.filter(o=>o.copy).length||0;
   const same=(ops?.length||0)-copy;
   let name=labelForMode(copy?'copy':'link');
   let hint;
   if(folder){
    const section=folder.dataset.dropTab||'collection';
    if(section==='collection'&&this.tab==='collection'){
     name='Переместить в папку';hint=folder.dataset.dest||'Коллекция';
    }else{
     name=d.ctrl?(section==='heroes'?'Назначить игроку':'Сохранить персонажа'):'Сохранить копию';
     hint=section==='heroes'?(folder.dataset.dest?this.o.ownerName(decodeURIComponent(folder.dataset.dest)):'Игроки'):(folder.dataset.dest||'Коллекция');
    }
   }else if(brush){name=d.items.length===1?'Кисть':'Смешанная кисть';hint=paintable?'Рисовать':'Выберите только шаблоны и кисти';}
   else if(!ops)hint=saveBeforeRepeating;
   else{
    if(copy&&same)name='Копии '+copy+' · Сохранённые '+same;
    else if(copy>1)name='Независимые копии · '+copy;
    else if(same>1)name='Разместить сохранённых · '+same;
    hint=copy&&!same?'Ctrl — разместить сохранённого':'Ctrl — переключить способ';
    if(!d.ctrl&&!d.inverse)hint=saveBeforeRepeating;
   }
   this.ghost.classList.toggle('same',!folder&&!copy);
   this.ghost.classList.toggle('temporary',!folder&&!!copy);
   const glyph=folder?'folder':brush?'brush':copy?'clock':'person';
   this.ghost.innerHTML=(d.img?'<img alt="" src="'+esc(d.img)+'">':'')+'<div><strong>'+icon(glyph)+' '+esc(name)+'</strong><small>'+esc(hint)+'</small></div>';
   this.ghost.hidden=false;d.box=this.ghost.getBoundingClientRect();
  }
  Object.assign(this.ghost.style,{left:clamp(d.x+13,5,innerWidth-d.box.width-5)+'px',top:clamp(d.y+13,5,innerHeight-d.box.height-5)+'px'});
 }
 up(e){
  const d=this.drag;if(d?.id!==e.pointerId)return;this.drag=null;
  if(!d.active)return;
  const node=document.elementFromPoint(e.clientX,e.clientY),dest=node?.closest('[data-dest],[data-drop-tab]');
  this.cancel();this.suppress=true;setTimeout(()=>this.suppress=false,80);
  if(dest){
   const section=dest.dataset.dropTab||'collection',path=dest.dataset.dest||'';
   if(section==='heroes'&&d.brush)return this.o.toast('Кисть нельзя назначить игроку');
   if(section==='heroes')void this.actions.dropToPlayer(d.items,path?decodeURIComponent(path):'',mod(e));
   else this.actions.dropToCollection(d.items,path,mod(e));
  }
  else if(node===this.o.canvas){
   if(d.brush)return this.editBrush(d.items,'draw',e);
   const ops=mod(e)?d.inverse:d.normal;
   if(ops)this.o.place(ops,e);
   else this.o.toast(saveBeforeRepeating);
  }
 }
 over(e){
  const el=e.target.closest('[data-tip]'),card=e.target.closest('[data-card]');
  if(el?.dataset.tip&&!el.contains(e.relatedTarget)){
   this.hideTip();this.timer=setTimeout(()=>{
    if(!el.isConnected||this.drag?.active||this.alt||!this.menu.hidden)return;
    const r=el.getBoundingClientRect(),t=this.tip;t.textContent=el.dataset.tip;t.hidden=false;
    t.style.left=clamp(r.left+(r.width-t.offsetWidth)/2,4,innerWidth-t.offsetWidth-4)+'px';
    t.style.top=(r.bottom+7+t.offsetHeight<innerHeight?r.bottom+6:Math.max(4,r.top-t.offsetHeight-6))+'px';
   },420);
  }
  if(card&&!card.contains(e.relatedTarget)){
   this.setHover(this.visible.get(card.dataset.card));
   if(this.alt)this.showPreview();
  }
 }
 setHover(entry){
  if(this.hover===entry)return;
  this.hidePreview();
  this.hover=entry;
  const key=entry&&this.tab==='scene'?entryKey(entry):null;
  for(const node of this.grid.querySelectorAll('[data-card]')){
   const item=this.visible.get(node.dataset.card);
   node.classList.toggle('linked-hover',!!(key&&item&&entryKey(item)===key));
  }
  this.o.highlight(entry);
 }
 hideTip(){clearTimeout(this.timer);this.tip.hidden=true;}
 hidePreview(){this.artController?.abort();this.preview.hidden=true;if(this.url)URL.revokeObjectURL(this.url);this.url=null;}
 positionPreview(){
  const p=this.pointer;if(!p)return;
  const box=this.preview;box.style.left=clamp(p.clientX-box.offsetWidth-13,5,innerWidth-box.offsetWidth-5)+'px';
  box.style.top=clamp(p.clientY-20,5,innerHeight-box.offsetHeight-5)+'px';
 }
 async showPreview(){
  const e=this.hover;if(!e||this.drag?.active)return;
  this.hidePreview();const {signal}=this.artController=new AbortController();
  const box=this.preview;
  box.innerHTML='<div>'+esc(e.name)+'</div><small>'+esc(e.description)+'</small>';box.hidden=false;this.positionPreview();
  const image=e.artworkAssetId||avatarKey(e.avatarAssetId,e.appearance);
  if(!image)return;
  try{
   const blob=await (e.artworkAssetId?this.o.artwork:this.o.thumb)(image,signal);if(signal.aborted)return;
   const img=new Image();img.onload=()=>this.positionPreview();img.src=this.url=URL.createObjectURL(blob);box.prepend(img);
  }catch{}
 }
}
export function indexEntries(entries){
 const map=new Map();
 for(const e of entries){map.set(entryKey(e),e);if(!e.preset&&!e.brush)map.set('c:'+e.id,e);}
 return map;
}
