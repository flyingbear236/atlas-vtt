import {avatarKey,tokenAvatarDetails} from '../characters/appearance.js';
import {GenerationClient,portrait,syncPortraits} from './bestiary-generation.js';
import {BrushEditor} from './bestiary-brush.js';
import {Wardrobe} from './bestiary-wardrobe.js';
import {ThumbnailPool} from '../characters/thumbnail-pool.js';
import {BestiaryExplorer,BESTIARY_TABS,entryKey,rowKey,placementOps,searchCatalogue,modeFor,canPlaceSaved,saveBeforeRepeating} from './bestiary-explorer.js';
import {btn,ib,esc,icon,labelForMode,clamp} from './bestiary-layout.js';
import {folderArt} from './media-layout.js';
import {BestiaryActions} from './bestiary-actions.js';
export {BESTIARY_TABS,entryKey};
export function bestiaryWindow(count,width,height,scroll,size=108){
 const cols=Math.max(1,Math.floor((Math.max(1,width)-8)/size)),tile=Math.max(1,Math.floor((width-8-(cols-1)*6)/cols)),step=tile+43;
 const rows=Math.ceil(count/cols),first=Math.max(0,Math.floor(scroll/step)-1),last=Math.min(rows,Math.ceil((scroll+height)/step)+1);
 return {cols,tile,step,height:rows*step+8,start:Math.min(count,first*cols),end:Math.min(count,last*cols)};
}
export {ThumbnailPool};

const mod=e=>e.ctrlKey||e.metaKey;
const viewGlyph={large:'large',rows:'list',small:'grid'};

export class Bestiary {
 constructor(mount,o){
  this.mount=mount;this.o=o;this.entries=[];this.items=[];this.byKey=new Map();this.generation=0;
  this.api=new GenerationClient(o);this.covers=new Map();
  mount.classList.add('bestiary-panel');mount.hidden=true;
  const find=s=>mount.querySelector(s),action=a=>find('[data-act="'+a+'"]');
  mount.innerHTML='<div class="dock-head"><div class="tabs">'+BESTIARY_TABS.map(([k,t])=>{
   const folder=k==='collection'||k==='heroes';
   return btn('tab',folder?icon('folder')+' '+t:t,folder?'bestiary-root-folder':'','data-tab="'+k+'"'+(folder?' data-drop-tab="'+k+'"':''));
  }).join('')+'</div>'+ib('close','close','Закрыть список персонажей')+'</div>'+
   '<div class="explorer-head"><div class="nav-buttons">'+ib('back','back','Назад · Alt + ←')+ib('forward','forward','Вперёд · Alt + →')+ib('up','up','На уровень выше · Alt + ↑')+'</div>'+
   '<div class="address-frame"><div class="address" tabindex="0"></div></div><div class="head-actions">'+ib('view','grid','Вид миниатюр')+ib('more','more','Дополнительные настройки')+'</div></div>'+
   '<div class="explorer-tools"><label class="search-box">'+icon('search')+'<input type="search" autocomplete="off"></label>'+
   '<select aria-label="Группировать персонажей"><option value="preset">По шаблону</option><option value="collection">Коллекция</option></select>'+
   btn('brush',icon('plus')+' Кисть','tools-action')+ib('players','people','Игроки','data-drop-tab="heroes"')+ib('help','info','Подсказки')+'</div>'+
   '<div class="explorer-body"><div class="tree-pane"><div class="tree-top"><strong>Папки</strong>'+ib('toggleTree','tree','Свернуть дерево','','small')+'</div><div class="tree-scroll"></div></div>'+
   '<div class="splitter" role="separator" aria-label="Ширина дерева"></div><div class="gallery-pane"><div class="gallery-scroll" tabindex="0"><div class="gallery" role="listbox" aria-multiselectable="true"></div></div></div></div><div class="footer"></div>';
  this.explorer=new BestiaryExplorer(this,{navBack:action('back'),navForward:action('forward'),navUp:action('up'),address:find('.address'),tree:find('.tree-scroll')});
  this.search=find('input');this.scroll=find('.gallery-scroll');this.grid=find('.gallery');this.footer=find('.footer');
  this.layer=document.createElement('div');this.layer.className='bc-layer';
  this.layer.innerHTML=['context','tooltip','art-preview','drag-ghost','drop-ring','placement-banner'].map(c=>'<div class="'+c+'" hidden></div>').join('');
  document.body.append(this.layer);
  [this.menu,this.tip,this.preview,this.ghost,this.ring,this.banner]=this.layer.children;
  this.actions=new BestiaryActions(this);
  this.group=find('select');this.group.onchange=()=>{this.grouping=this.group.value;this.flat=false;this.save();if(this.loaded)this.rebuild();};
  this.scroll.addEventListener('scroll',()=>{this.menu.hidden=true;this.hideTip();});
  this.search.oninput=()=>{this.query=this.search.value;if(this.loaded)this.filter();};
  this.ro=new ResizeObserver(()=>this.schedule());this.scroll.onscroll=()=>this.schedule();
  mount.onclick=e=>this.click(e);mount.oncontextmenu=e=>this.actions.context(e);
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
   if(this.pending&&e.target===o.canvas){
    e.stopImmediatePropagation();e.preventDefault();
    if(e.button===0)this.complete(this.pending,e);
    if(e.button===2)this.cancel();
   }
  },true);
 }
 restore(){
  const key=this.o.identity();if(key===this.identity)return;
  this.identity=key;let prefs={};
  try{prefs=JSON.parse(localStorage.getItem('atlas-bestiary-v1/'+key))||{};}catch{}
  this.tab=BESTIARY_TABS.some(([k])=>k===prefs.tab)?prefs.tab:'collection';
  this.view=Object.hasOwn(viewGlyph,prefs.view)?prefs.view:'small';
  this.treeVisible=prefs.tree!==false;this.treeWidth=clamp(Number(prefs.treeWidth)||128,96,414);
  this.flat=!!prefs.flat;this.byFloor=prefs.byFloor!==false;
  this.grouping=prefs.grouping==='collection'?'collection':'preset';
  this.query=this.search.value='';this.clipboard=[];
  this.explorer.states.clear();this.explorer.stateKey=null;this.explorer.clearSelection();
 }
 save(){
  if(!this.identity)return;
  const {tab,view,treeWidth,byFloor,flat,grouping}=this;
  try{localStorage.setItem('atlas-bestiary-v1/'+this.identity,JSON.stringify({tab,view,treeWidth,byFloor,flat,grouping,tree:this.treeVisible}));}catch{}
 }
 open(){
  if(this.opened)return;
  this.restore();this.opened=true;this.mount.hidden=false;this.pool=new ThumbnailPool(this.o.thumb);
  this.ro.observe(this.scroll);this.refresh();
 }
 close(){
  if(!this.opened)return;
  this.work?.close();this.frameSelection=null;this.reveal=null;this.covers.clear();
  this.save();this.cancel();this.savedScroll=this.scroll.scrollTop;
  this.o.markSelection(null);
  this.opened=this.loaded=false;this.mount.hidden=true;this.generation++;
  this.controller?.abort();clearTimeout(this.refreshTimer);this.ro.disconnect();
  this.pool.destroy();this.grid.replaceChildren();this.byKey.clear();this.entries=[];this.items=[];
  this.explorer.tree=null;this.explorer.ui.tree.replaceChildren();this.data=null;this.visible?.clear();this.rows=[];this.hover=null;
 }
 changed(){if(this.opened){clearTimeout(this.refreshTimer);this.refreshTimer=setTimeout(()=>this.refresh(),100);}}
 async refresh(){
  if(!this.opened||!this.o.allowed())return;
  if(this.controller){this.again=true;return;}
  const gen=++this.generation,context=this.o.context(),controller=this.controller=new AbortController();
  if(!this.loaded)this.grid.textContent='Загрузка…';
  try{
   const data=await this.o.load(controller.signal);
   if(gen!==this.generation||!this.opened||context!==this.o.context())return;
   this.data=data;data.brushes??=[];
   for(const e of data.brushes)data.entries.push({...e,brush:true,key:'b:'+e.id});
   this.entries=data.entries;this.byKey=indexEntries(this.entries);
   this.loaded=true;this.rebuild(true);
   if(this.reveal&&gen>=this.reveal.generation){
    const {tab,folder,keys}=this.reveal;this.reveal=null;
    this.showKeys(tab,folder,keys);
   }
  }catch(e){if(!controller.signal.aborted)this.o.toast(e.message);}
  finally{this.controller=null;if(this.again&&this.opened){this.again=false;this.refresh();}}
 }
 revealAfterRefresh(tab,folder,keys){
  this.reveal={tab,folder,keys,generation:this.generation+1};this.refresh();
 }
 floorChanged(){
  this.frameSelection=null;if(this.work?.paint)this.work.back();
  if(!this.loaded||this.tab!=='scene'||!this.byFloor||this.flat)return;
  const path=encodeURIComponent(this.o.floor())+'/tokens';
  if(!this.explorer.folder.startsWith(path))this.explorer.changeFolder(path);
 }
 showKeys(tab,folder,keys,add=false){
  if(!this.loaded)return;
  const x=this.explorer;
  if(tab==='scene'&&this.byFloor&&!this.flat)folder=encodeURIComponent(this.o.floor())+'/tokens';
  const keep=add&&tab===this.tab?[...x.selection]:[];
  const switched=this.tab!==tab;
  if(switched){this.tab=tab;x.setData();}
  if(switched||folder!==x.folder||this.query)x.changeFolder(x.tree.nodes.has(folder)?folder:'');
  const ids=new Set(keys.map(k=>this.visible.get(k)).filter(Boolean).map(entryKey));
  x.selection=new Set(keep.filter(k=>this.visible.has(k)));
  for(const item of this.items)if(ids.has(entryKey(item))){
   const key=rowKey(item);
   if(add&&x.selection.has(key))x.selection.delete(key);else x.selection.add(key);
  }
  this.syncSelection();this.save();
  const i=this.rows.findIndex(v=>x.selection.has(rowKey(v)));
  if(i>=0&&this.layout){
   this.scroll.scrollTop=Math.max(0,Math.floor(i/this.layout.cols)*this.layout.step-this.scroll.clientHeight/3);
   this.schedule();
  }
 }
 rebuild(keep=false){this.explorer.setData();this.filter(keep);}
 filter(keep=false){
  const scroll=keep?(this.savedScroll??this.scroll.scrollTop):0;
  this.savedScroll=null;
  const {mount,explorer:x}=this;
  for(const b of mount.querySelectorAll('[data-tab]'))b.classList.toggle('active',b.dataset.tab===(this.tab==='heroes'?'scene':this.tab));
  mount.querySelector('[data-act=brush]').hidden=this.tab!=='collection';
  mount.querySelector('[data-act=players]').classList.toggle('active',this.tab==='heroes');
  mount.querySelector('.tree-top strong').textContent=this.tab==='scene'?'Слои сцены':this.tab==='heroes'?'Игроки':'Папки';
  this.group.hidden=this.tab!=='scene';this.group.value=this.grouping;
  for(const n of mount.querySelectorAll('.tree-pane,.splitter'))n.hidden=!this.treeVisible;
  mount.style.setProperty('--tree-w',this.treeWidth+'px');
  mount.querySelector('[data-act=view]').innerHTML=icon(viewGlyph[this.view]);
  this.search.placeholder={collection:'Поиск по коллекции',scene:'Поиск по сцене',heroes:'Имя персонажа или игрока'}[this.tab];
  x.address();
  const {folders,items}=searchCatalogue(x.tree,x.folder,this.query,this.o.ownerName,this.tab==='scene'||this.treeVisible&&this.tab==='collection');
  this.items=items;this.rows=[...folders,...items];this.visible=new Map(items.map(e=>[rowKey(e),e]));
  for(const k of x.selection)if(!this.visible.has(k))x.selection.delete(k);
  if(this.tab==='scene'&&x.selection.size){
   // A search or refresh can bring additional placements into the current list.
   const keys=new Set(this.selected().map(entryKey));
   for(const item of items)if(keys.has(entryKey(item)))x.selection.add(rowKey(item));
  }
  this.grid.className='gallery '+this.view;this.range=null;
  this.render(scroll);this.scroll.scrollTop=scroll;this.syncSelection();
 }
 schedule(){
  if(!this.loaded||this.frame)return;
  this.frame=requestAnimationFrame(()=>{this.frame=null;if(this.loaded)this.render(this.scroll.scrollTop);});
 }
 render(scroll){
  const {grid,rows}=this;
  const css=getComputedStyle(grid),cols=this.view==='rows'?1:Math.max(1,css.gridTemplateColumns.split(' ').length);
  const width=grid.clientWidth;
  if(!width)return;
  const gap=parseFloat(css.rowGap)||0,meta=this.tab==='scene'||this.query.trim();
  const cell=(width-(cols-1)*(parseFloat(css.columnGap)||0))/cols;
  const step=this.view==='rows'?49+gap:cell+2+(this.mount.clientWidth<=425?28.6:29.9)+(meta?14:0)+gap;
  this.layout={step,cols};
  const n=Math.ceil(rows.length/cols),first=clamp(Math.floor(scroll/step)-2,0,Math.max(0,n-1));
  const end=Math.min(n,Math.ceil((scroll+this.scroll.clientHeight)/step)+2);
  const range=[width,first,end].join('/');
  if(range===this.range)return;
  this.setHover(null);
  this.range=range;
  grid.style.paddingTop=first*step+'px';grid.style.paddingBottom=(n-end)*step+'px';
  grid.innerHTML=rows.slice(first*cols,end*cols).map(e=>this.card(e)).join('')||
   '<div class="empty" style="grid-column:1/-1">'+(this.query.trim()?'Ничего не найдено':'Папка пуста')+'</div>';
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
   return '<div class="card folder" data-path="'+esc(e.path)+'" tabindex="0" role="button" '+drop+'><div class="art">'+folderArt.replace('<svg ','<svg class="folder-art" ')+'</div>'+info(e.name,list?'Папка':'')+'</div>';
  }
  const selected=this.explorer.selection.has(rowKey(e));
  const temporary=!canPlaceSaved(e),kind=e.brush?'brush':e.preset?'template':temporary?'clock':'person';
  const tip=e.brush?'Кисть · Двойной клик открывает настройки. Перетащите на карту для рисования.':e.preset?'Шаблон · Выберите несколько и нажмите ПКМ для создания кисти.':
   (temporary?'Временный персонаж':'Сохранён в коллекции')+' · ПКМ по значку меняет статус\n'+labelForMode(modeFor(e))+' при перетаскивании\nCtrl — '+(temporary?saveBeforeRepeating:labelForMode(modeFor(e,true)));
  const badge=ib('badge',kind,tip,'','card-badge '+kind);
  const center='<div class="card-bottom-tools">'+(scene&&list?ib('center','center','На карте','','small'):'')+ib('context','more','Действия','','small')+'</div>';
  const check=ib('toggleSelection','check','Выделить · Shift для диапазона','role="checkbox" aria-checked="'+selected+'"','card-check');
  const key=e.id+'/'+e.revision+'/'+this.data.registry;
  const image=e.brush?'<div class="bc-pile" data-cover="'+esc(key)+'">'+(this.covers.get(key)||icon('brush'))+'</div>'+(e.maximum?'<b class="bc-count">'+e.maximum+'</b>':''):portrait(e);
  const meta=scene?[this.o.health(e),e.floorId!==this.o.floor()?e.floorName:''].filter(Boolean).join(' · '):(this.query.trim()?e.folder:'');
  return '<div class="card '+(selected?'selected':'')+'" data-card="'+esc(rowKey(e))+'" role="option" aria-selected="'+selected+'" tabindex="0" aria-label="'+esc(e.name)+'"><div class="art">'+image+badge+check+(list?'':center)+'</div>'+info(e.name,meta)+(list?center:'')+'</div>';
 }
 syncSelection(){
  const selected=this.explorer.selection,n=selected.size,count=this.items.length,entries=this.selected();
  this.o.markSelection(this.tab==='scene'&&n?new Set(entries.map(e=>e.id)):null);
  for(const node of this.grid.querySelectorAll('[data-card]')){
   const on=selected.has(node.dataset.card);node.classList.toggle('selected',on);node.setAttribute('aria-selected',String(on));
   node.querySelector('.card-check').setAttribute('aria-checked',String(on));
  }
  const one=n===1&&entries[0],brush=entries.some(e=>e.brush),templates=n&&entries.every(e=>e.preset||e.brush);
  const title=one?one.name+(one.brush&&one.maximum?' · '+one.maximum:''):n?'Выбрано · '+n:'';
  const legend=this.tab==='collection'?icon('template')+' Шаблон　'+icon('brush')+' Кисть':icon('person')+' Сохранённый　'+icon('clock')+' Временный';
  const controls=n?ib('clearSelection','close','Снять выбор'):btn('selectAll','Выбрать все','quiet',count?'':'disabled');
  const status='<div class="footer-status"><span>'+(title?'<strong>'+esc(title)+'</strong>':legend)+'</span>'+controls+'</div>';
  if(!n){this.footer.innerHTML=status;return;}
  const bio=one?.brush?one.templates?.join(', '):one&&!templates?[...(tokenAvatarDetails(one)||[]).slice(0,3).map(([,v])=>v),one.presetName,one.brushName].filter(Boolean).join(' · '):'';
  const actions=one?.brush?btn('editBrush',icon('edit')+' Настроить')+btn('drawBrush',icon('brush')+' Рисовать','primary'):
   (templates?btn('compose',icon('brush')+' Создать кисть'):'')+
   (!brush&&this.tab!=='scene'?btn('place',icon('pin')+' На карту','primary'):'')+
   (this.tab==='scene'?(one?ib('locate','pin','На карте')+btn('sheet','Открыть','primary'):'')+btn('quick','Сменить наряд')+btn('wardrobe','Подобрать')+ib('remove','trash','Убрать со сцены'):'');
  this.footer.innerHTML=status+(bio?'<small class="muted">'+esc(bio)+'</small>':'')+'<div class="footer-actions">'+actions+'</div>';
 }
 selected(){return [...this.explorer.selection].map(k=>this.visible.get(k)).filter(Boolean);}

 click(ev){
  if(ev.target.closest('[data-act=close]'))return this.o.close();
  if(this.suppress||!this.loaded)return;
  const target=ev.target,b=target.closest('[data-act]'),act=b?.dataset.act,x=this.explorer;
  const item=this.visible.get(target.closest('[data-card]')?.dataset.card);
  if(act==='tab'||act==='players'){
   this.tab=act==='tab'?b.dataset.tab:'heroes';this.query=this.search.value='';this.rebuild();
  }else if(act==='images')return this.o.images(decodeURIComponent(b.dataset.path));
  else if(act==='context'||act==='badge')return this.actions.context(ev);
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
  else if(act==='selectAll'){x.selection=x.selection.size===this.items.length?new Set():new Set(this.visible.keys());this.syncSelection();}
  else if(act==='place')this.start(this.selected());
  else if(act==='remove')this.actions.remove(this.selected());
  else if(['view','more'].includes(act))this.actions.options(b,act);
  else if(act)this.actions.run(act);
  else if(item){
   if(ev.detail===2&&!mod(ev)&&!ev.shiftKey)return this.activate(item);
   if(item.preset&&!ev.shiftKey&&this.selected().every(e=>e.preset))x.select(item,{ctrlKey:true});
   else x.select(item,ev);
  }
  this.save();
 }
 activate(item){if(item.brush||item.preset)return this.editBrush([item]);this.openSheet(item,false);}
 editBrush(items,mode,event){
  if(items.some(e=>!e.preset&&!e.brush))return this.o.toast('Выберите только шаблоны и кисти');
  if(items.length>512)return this.o.toast('Выберите до 512 шаблонов и кистей');
  new BrushEditor(this,items,mode,event);
 }
 fit(entries,quick){new Wardrobe(this,entries,quick);}
 openSheet(e,float){
  this.o.openEntry(e,float,{id:e.id,folder:e.folder,tab:this.tab,session:this.o.identity(),scene:this.o.context()});
 }
 keyboard(e,down){
  if(!this.opened||!this.loaded||document.querySelector('dialog[open]'))return;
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
  if(key==='Escape'&&(this.drag||this.pending||!this.menu.hidden||x.selection.size)){
   this.cancel();x.clearSelection();this.syncSelection();
  }else if(e.target.closest?.('input,textarea,select,[contenteditable=true]')||this.o.floating())return;
  else if(e.altKey&&key==='ArrowLeft')x.travel(-1);
  else if(e.altKey&&key==='ArrowRight')x.travel(1);
  else if(e.altKey&&key==='ArrowUp')x.ui.navUp.click();
  else if(mod(e)&&e.code==='KeyA'){x.selection=new Set(this.visible.keys());this.syncSelection();}
  else if(mod(e)&&e.code==='KeyC'&&this.tab==='collection'&&x.selection.size){
   this.clipboard=this.selected().map(entryKey);this.o.toast('Скопировано: '+this.clipboard.length);
  }else if(mod(e)&&e.code==='KeyV'&&this.tab==='collection'&&this.clipboard.length){
   this.actions.duplicate(this.clipboard.map(k=>this.byKey.get(k)).filter(Boolean),x.folder);
  }else if(key==='F2'&&x.selection.size){
   const entries=this.selected();
   if(entries.every(e=>entryKey(e)===entryKey(entries[0])))this.actions.rename(entries[0]);
  }
  else if(key==='Delete'&&x.selection.size)this.actions.remove(this.selected());
  else if(key==='Enter'&&e.target.matches?.('[data-card]'))this.activate(this.visible.get(e.target.dataset.card));
  else if(['Enter',' '].includes(key)&&e.target.closest?.('.card')&&!e.target.closest('button'))e.target.click();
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
  this.drag=null;this.resize=null;this.pending=null;this.hideTip();this.hidePreview();
  this.highlightDrop(null);this.menu.hidden=this.ring.hidden=this.banner.hidden=this.ghost.hidden=true;
  this.mount.closest('#sceneDock')?.classList.remove('bc-placing');
  this.setHover(null);
 }
 down(e){
  if(e.button!==0||!this.loaded)return;
  if(e.target.closest('.splitter')){this.resize={id:e.pointerId,x:e.clientX,width:this.explorer.ui.tree.parentElement.offsetWidth};e.preventDefault();return;}
  if(e.target.closest('button'))return;
  const card=e.target.closest('[data-card]'),item=this.visible.get(card?.dataset.card);if(!item)return;
  const items=this.explorer.selection.has(rowKey(item))?this.selected():[item];
  const brush=items.some(e=>e.brush),paintable=brush&&items.every(e=>e.brush||e.preset);
  this.drag={id:e.pointerId,sx:e.clientX,sy:e.clientY,items,brush,paintable,normal:placementOps(items),inverse:placementOps(items,true),img:card.querySelector('img')?.src};
 }
 move(e){
  if(!this.opened)return;
  this.pointer=e;
  if(this.resize?.id===e.pointerId){
   this.treeWidth=clamp(this.resize.width+e.clientX-this.resize.x,96,Math.max(96,this.mount.clientWidth*.45));
   this.mount.style.setProperty('--tree-w',this.treeWidth+'px');return;
  }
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
  if(this.resize?.id===e.pointerId){this.resize=null;this.save();return;}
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
  if(el&&!el.contains(e.relatedTarget)){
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
