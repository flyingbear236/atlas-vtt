import {BestiaryExplorer} from './bestiary-explorer.js';
// The catalogue owns only summaries and local UI preferences. A single shared
// inspector owns the real character/preset sheet and its watch.
export const BESTIARY_DRAG='application/x-atlas-bestiary';
export const BESTIARY_TABS=[['scene','На сцене'],['away','Сохранённые'],['presets','Каталог'],['heroes','Игроки']];
export const entryKey=e=>`${e.preset?'p':'c'}:${e.id}`;
export function bestiaryItems(entries,tab,query='',favorites=null,order=[],nameOf=id=>id){
 const needle=query.trim().toLocaleLowerCase('ru'),rank=new Map(order.map((key,i)=>[key,i]));
 return entries.filter(e=>{
  const match=tab==='presets'?e.preset:!e.preset&&(tab==='scene'?!!e.tokenId:tab==='away'?e.persistent&&!e.tokenId:(e.ownerIds||[]).length>0);
  return match&&(!favorites||favorites.has(entryKey(e)))&&(!needle||[e.name,e.id,e.folder,...(e.ownerIds||[]).map(nameOf)].join(' ').toLocaleLowerCase('ru').includes(needle));
 }).sort((a,b)=>(rank.get(entryKey(a))??Infinity)-(rank.get(entryKey(b))??Infinity)||a.name.localeCompare(b.name,'ru')||entryKey(a).localeCompare(entryKey(b)));
}
export function bestiaryWindow(count,width,height,scroll,size=108){
 const cols=Math.max(1,Math.floor((Math.max(1,width)-8)/size)),tile=Math.max(1,Math.floor((width-8-(cols-1)*6)/cols)),step=tile+43;
 const rows=Math.ceil(count/cols),first=Math.max(0,Math.floor(scroll/step)-1),last=Math.min(rows,Math.ceil((scroll+height)/step)+1);
 return {cols,tile,step,height:rows*step+8,start:Math.min(count,first*cols),end:Math.min(count,last*cols)};
}
export function reorderBestiary(order,visible,source,target,after=false){
 if(source===target||!visible.includes(source)||!visible.includes(target))return order;
 const next=[...new Set([...order,...visible])].filter(key=>key!==source),index=next.indexOf(target);
 next.splice(index+(after?1:0),0,source);return next;
}
const el=(tag,cls='',text='')=>{const n=document.createElement(tag);n.className=cls;n.textContent=text;return n;};
const button=(text,title,click)=>{const b=el('button','subtle',text);b.type='button';b.title=title;b.setAttribute('aria-label',title);b.onclick=click;return b;};
const validTab=t=>BESTIARY_TABS.some(([id])=>id===t);
const MAX_PREFS=20000;

// One URL and at most one download per visible asset, including a grid of
// identical skeletons. Off-screen assets are aborted/released immediately.
export class ThumbnailPool {
 constructor(load){this.load=load;this.assets=new Map();this.active=0;this.closed=false;}
 sync(images){
  for(const [id,asset] of this.assets)if(!images.has(id)){asset.controller?.abort();if(asset.url)URL.revokeObjectURL(asset.url);this.assets.delete(id);}
  for(const [id,nodes] of images){let asset=this.assets.get(id);if(!asset){asset={nodes};this.assets.set(id,asset);}else asset.nodes=nodes;if(asset.url)for(const img of nodes)img.src=asset.url;}
  this.pump();
 }
 pump(){if(this.closed)return;for(const [id,asset] of this.assets){if(this.active>=4)return;if(asset.controller||asset.url||asset.failed)continue;const controller=new AbortController();asset.controller=controller;this.active++;
  Promise.resolve().then(()=>this.load(id,controller.signal)).then(blob=>{if(this.closed||controller.signal.aborted||this.assets.get(id)!==asset)return;asset.url=URL.createObjectURL(blob);for(const img of asset.nodes)img.src=asset.url;}).catch(()=>{asset.failed=true;}).finally(()=>{this.active--;asset.controller=null;this.pump();});}}
 destroy(){this.closed=true;this.sync(new Map());}
}
export class Bestiary {
 constructor(mount,options){
  this.mount=mount;this.o=options;this.opened=false;this.entries=[];this.byKey=new Map();this.items=[];this.cards=new Map();this.tab='scene';this.views={};this.order=[];this.favorites=new Set();this.key='';this.generation=0;this.dragKey='';this.frame=0;this.pendingRefresh=false;this.loaded=false;this.hover=null;this.alt=false;
  mount.classList.add('bestiary-panel');mount.hidden=true;
  this.sheetButton=button('‹ Чарлист','Вернуться к последнему открытому листу',()=>this.o.sheet());
  this.sheetButton.id='bestiarySheetLink';
  this.tabs=el('nav','bestiary-tabs');this.tabs.setAttribute('aria-label','Разделы бестиария');for(const [id,name] of BESTIARY_TABS){const b=button(name,name,()=>this.changeTab(id));b.dataset.tab=id;this.tabs.append(b);}
  this.savedHint=el('div','bestiary-saved-hint','Здесь сохранённые персонажи без токена на текущей сцене. Они остаются в кампании даже после удаления последнего токена.');
  const tools=el('div','bestiary-tools');this.search=el('input');this.search.type='search';this.search.maxLength=300;this.search.placeholder='Поиск…';this.search.setAttribute('aria-label','Поиск персонажей и шаблонов');this.favButton=button('☆','Только избранное',()=>{this.view().fav=!this.view().fav;this.resetFilter();});tools.append(this.search,this.favButton);
  this.scroll=el('div','bestiary-scroll');this.grid=el('div','bestiary-grid');this.scroll.append(this.grid);this.status=el('div','bestiary-status');this.status.setAttribute('role','status');mount.append(this.tabs,this.savedHint,tools,this.scroll,this.status);
  this.explorer=new BestiaryExplorer(this,tools);
  this.search.oninput=()=>{this.view().query=this.search.value;this.resetFilter();};
  this.scroll.onscroll=()=>{if(!this.opened||!this.loaded||this.restoring||this.pendingScroll!=null||!this.scroll.clientHeight)return;this.view().scroll=this.scroll.scrollTop;this.schedule();};
  this.ro=new ResizeObserver(()=>this.schedule());
  this.scroll.addEventListener('dragstart',e=>{const card=e.target.closest('[data-entry]');if(!card||e.target.closest('button')){e.preventDefault();return;}this.dragKey=card.dataset.entry;e.dataTransfer.setData(BESTIARY_DRAG,this.dragKey);e.dataTransfer.effectAllowed='copyMove';this.hidePreview();});
  this.scroll.addEventListener('dragover',e=>{if(this.dragKey&&e.target.closest('[data-entry]')){e.preventDefault();e.dataTransfer.dropEffect='move';}});
  this.scroll.addEventListener('drop',e=>{const target=e.target.closest('[data-entry]');if(!this.dragKey||!target)return;e.preventDefault();const bounds=target.getBoundingClientRect();this.order=reorderBestiary(this.order,this.items.filter(x=>!x.directory).map(entryKey),this.dragKey,target.dataset.entry,e.clientX>bounds.left+bounds.width/2);this.dragKey='';this.save();this.filter();});
  this.scroll.addEventListener('pointerover',e=>{const card=e.target.closest('[data-entry]');if(!card||card===this.hover)return;this.hover=card;if(e.altKey||this.alt)this.showPreview();});
  this.scroll.addEventListener('pointerout',e=>{if(this.hover&&!this.hover.contains(e.relatedTarget)){this.hover=null;this.hidePreview();}});
  document.addEventListener('dragend',()=>{this.dragKey='';});
  document.addEventListener('keydown',e=>{if(e.key==='Alt'&&this.opened){this.alt=true;this.showPreview();}});
  document.addEventListener('keyup',e=>{if(e.key==='Alt'){this.alt=false;this.hidePreview();}});
  window.addEventListener('blur',()=>{this.alt=false;this.hidePreview();});
  this.preview=el('div','bestiary-artwork-preview');this.preview.hidden=true;document.body.append(this.preview);
 }
 view(){return this.views[this.tab]??=( {query:'',fav:false,scroll:0} );}
 restore(){const key=this.o.identity();if(key===this.key)return;this.key=key;this.explorer.clear();this.tab='scene';this.views={};this.order=[];this.favorites=new Set();try{const p=JSON.parse(localStorage.getItem('atlas-bestiary-v1/'+key));if(p){this.tab=validTab(p.tab)?p.tab:'scene';for(const [id] of BESTIARY_TABS){const v=p.views?.[id];if(v)this.views[id]={folder:typeof v.folder==='string'?v.folder:'',collapsed:!!v.collapsed,large:!!v.large,query:String(v.query||'').slice(0,300),fav:!!v.fav,scroll:Math.max(0,Number(v.scroll)||0)};}this.order=Array.isArray(p.order)?p.order.filter(x=>typeof x==='string').slice(0,MAX_PREFS):[];this.favorites=new Set(Array.isArray(p.favorites)?p.favorites.filter(x=>typeof x==='string').slice(0,MAX_PREFS):[]);}}catch{}}
 save(){if(!this.key)return;try{localStorage.setItem('atlas-bestiary-v1/'+this.key,JSON.stringify({tab:this.tab,views:this.views,order:this.order.slice(0,MAX_PREFS),favorites:[...this.favorites].slice(0,MAX_PREFS)}));}catch{}}
 syncControls(){this.savedHint.hidden=this.tab!=='away';this.search.value=this.view().query;this.favButton.classList.toggle('active',this.view().fav);this.favButton.setAttribute('aria-pressed',String(this.view().fav));for(const b of this.tabs.children){b.classList.toggle('active',b.dataset.tab===this.tab);b.setAttribute('aria-pressed',String(b.dataset.tab===this.tab));}this.sheetButton.disabled=!this.o.hasSheet();}
 open(){if(!this.o.allowed())return;this.restore();if(this.opened){this.syncControls();return;}this.opened=true;this.mount.hidden=false;this.loaded=false;this.syncControls();this.pool=new ThumbnailPool(this.o.thumb);this.ro.observe(this.scroll);this.refresh();}
 close(){if(!this.opened)return;if(this.loaded&&this.scroll.clientHeight&&this.pendingScroll==null)this.view().scroll=this.scroll.scrollTop;this.save();this.opened=false;this.loaded=false;this.pendingScroll=null;this.generation++;this.controller?.abort();this.controller=null;clearTimeout(this.refreshTimer);this.pendingRefresh=false;this.ro.disconnect();cancelAnimationFrame(this.frame);this.frame=0;this.hidePreview();this.hover=null;this.dragKey='';this.pool?.destroy();this.pool=null;this.cards.clear();this.explorer.clear();this.explorer.data=null;this.explorer.tree.replaceChildren();this.entries=[];this.byKey.clear();this.items=[];this.grid.replaceChildren();this.grid.style.height='0px';this.mount.hidden=true;}
 changed(){if(!this.opened)return;clearTimeout(this.refreshTimer);this.refreshTimer=setTimeout(()=>this.refresh(),100);}
 async refresh(){if(!this.opened||!this.o.allowed())return;if(this.controller){this.pendingRefresh=true;return;}const generation=++this.generation,context=this.o.context(),controller=new AbortController();this.controller=controller;if(!this.loaded)this.status.textContent='Загрузка…';try{const result=await this.o.load(controller.signal);if(!this.opened||generation!==this.generation||context!==this.o.context())return;this.entries=result.entries||[];this.byKey=new Map(this.entries.map(e=>[entryKey(e),e]));this.explorer.setData(result);this.loaded=true;this.status.textContent='Перетащите на карту · Alt — артворк';this.filter();}catch(e){if(!controller.signal.aborted&&this.opened){this.status.textContent=e.message;this.o.toast(e.message);}}finally{if(this.controller===controller)this.controller=null;if(generation===this.generation&&this.pendingRefresh&&this.opened){this.pendingRefresh=false;this.refresh();}}}
 changeTab(tab){if(tab===this.tab)return;if(this.loaded&&this.scroll.clientHeight&&this.pendingScroll==null)this.view().scroll=this.scroll.scrollTop;this.tab=tab;this.syncControls();this.save();this.filter();}
 resetFilter(){this.view().scroll=0;this.syncControls();this.save();this.filter();}
 filter(){this.items=bestiaryItems(this.entries,this.tab,this.view().query,this.view().fav?this.favorites:null,this.order,this.o.ownerName);this.syncControls();if(!this.loaded)return;this.items=this.explorer.filter(this.items);this.restoring=true;this.render(true,this.view().scroll);this.restoring=false;}
 schedule(){if(!this.opened||!this.loaded||this.frame)return;this.frame=requestAnimationFrame(()=>{this.frame=0;this.render();});}
 render(force=false,restoreScroll=null){if(!this.opened||!this.loaded)return;const width=this.scroll.clientWidth,height=this.scroll.clientHeight;if(!width||!height){if(restoreScroll!==null)this.pendingScroll=restoreScroll;return;}if(restoreScroll===null&&this.pendingScroll!=null){restoreScroll=this.pendingScroll;force=true;}this.pendingScroll=null;const size=this.explorer.enabled?(this.view().large?143:91):108;let w=bestiaryWindow(this.items.length+1,width,height,restoreScroll??this.scroll.scrollTop,size);this.grid.style.height=`${w.height}px`;if(restoreScroll!==null){this.scroll.scrollTop=restoreScroll;w=bestiaryWindow(this.items.length+1,width,height,this.scroll.scrollTop,size);}
  const wanted=new Map();for(let i=w.start;i<w.end;i++){const item=i?this.items[i-1]:null,key=item?.directory?'d:'+item.path:item?entryKey(item):'+';let card=this.cards.get(key);if(!card||force){if(card){if(this.hover===card){this.hover=null;this.hidePreview();}card.remove();}card=item?.directory?this.explorer.directoryCard(item):item?this.card(item):this.addCard();this.grid.append(card);}card.style.left=`${4+(i%w.cols)*(w.tile+6)}px`;card.style.top=`${4+Math.floor(i/w.cols)*w.step}px`;card.style.width=`${w.tile}px`;card.style.setProperty('--bestiary-tile',`${w.tile}px`);wanted.set(key,card);}
  for(const [key,card] of this.cards)if(!wanted.has(key)){if(this.hover===card){this.hover=null;this.hidePreview();}card.remove();}this.cards=wanted;
  const images=new Map();for(const card of wanted.values()){const img=card.querySelector('img[data-asset]');if(img){const id=img.dataset.asset;if(!images.has(id))images.set(id,[]);images.get(id).push(img);}}this.pool.sync(images);
 }
 addCard(){const card=el('button','bestiary-card bestiary-add');card.type='button';card.append(el('span','bestiary-art','+'),el('span','bestiary-name',this.tab==='presets'?'Импорт TOML':'Добавить персонажа'));card.onclick=()=>this.o.add(this.tab);return card;}
 clickEntry(entry,ev){
  if(ev.target.closest('button'))return;
  const ctrl=ev.ctrlKey||ev.metaKey;
  if(this.explorer.writable&&(ctrl||ev.shiftKey))this.explorer.select(entryKey(entry),ev.shiftKey);
  else this.o.openEntry(entry,ctrl);
 }
 card(e){const key=entryKey(e),card=el('article','bestiary-card');card.dataset.entry=key;card.draggable=true;card.tabIndex=0;card.setAttribute('role','button');card.setAttribute('aria-label',e.name);card.title=e.name+(this.explorer.writable?' · Ctrl+клик — выделить или снять выделение · Shift+клик — диапазон':' · Ctrl+клик — отдельное окно');const art=el('div','bestiary-art'),fallback=el('span','bestiary-fallback',(e.name||'?').slice(0,1).toUpperCase());art.append(fallback);if(e.avatarAssetId){const img=el('img');img.alt='';img.draggable=false;img.dataset.asset=e.avatarAssetId;art.append(img);}const fav=button(this.favorites.has(key)?'★':'☆','Избранное',ev=>{ev.stopPropagation();if(this.favorites.has(key))this.favorites.delete(key);else this.favorites.add(key);this.save();this.filter();});fav.className='bestiary-favorite'+(this.favorites.has(key)?' active':'');art.append(fav);if(e.tokenId){const center=button('','Центрировать на персонаже',ev=>{ev.stopPropagation();this.o.center?.(e);});center.className='bestiary-card-control';center.innerHTML='<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><circle cx="12" cy="12" r="6"/><path d="M12 2v5m0 10v5M2 12h5m10 0h5"/></svg>';art.append(center);}if(!e.preset&&e.tokenId){const remove=button('','Убрать персонажа с текущей сцены',ev=>{ev.stopPropagation();this.o.remove?.(e);});remove.className='bestiary-card-control bestiary-card-delete';remove.innerHTML='<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7"/></svg>';art.append(remove);}const name=el('div','bestiary-name',e.name||e.id);name.title=e.name;const owners=(e.ownerIds||[]).map(this.o.ownerName).join(', ');
  const status=e.preset?'Шаблон':e.persistent?'Сохранён':'Временный';
  const meta=el('small','bestiary-meta',(this.tab==='heroes'?[owners,status]:[status,owners]).filter(Boolean).join(' · '));
  meta.title=meta.textContent;
  if(e.persistent)meta.classList.add('saved');
  card.append(art,name,meta);
  this.explorer.decorate(card,art,key);
  card.onclick=ev=>this.clickEntry(e,ev);
  card.onkeydown=ev=>{if(ev.target===card&&(ev.key==='Enter'||ev.key===' ')){ev.preventDefault();this.o.openEntry(e,ev.ctrlKey||ev.metaKey);}};
  card.oncontextmenu=ev=>{ev.preventDefault();this.o.menu(e,ev);};return card;}
 readDrop(event){if(!this.opened||!this.dragKey||event.dataTransfer.getData(BESTIARY_DRAG)!==this.dragKey)return null;const item=this.byKey?.get(this.dragKey);this.dragKey='';return item||null;}
 showPreview(){const card=this.hover,item=this.byKey?.get(card?.dataset.entry);if(!item?.artworkAssetId||this.previewKey===entryKey(item))return;this.hidePreview();const controller=new AbortController();this.previewController=controller;this.previewKey=entryKey(item);this.o.artwork(item.artworkAssetId,controller.signal).then(blob=>{if(controller.signal.aborted||this.hover!==card||!this.opened)return;this.previewURL=URL.createObjectURL(blob);const img=el('img');img.src=this.previewURL;img.alt=item.name;this.preview.replaceChildren(img);this.preview.hidden=false;const r=card.getBoundingClientRect();this.preview.style.right=`${Math.max(8,innerWidth-r.left+8)}px`;this.preview.style.top=`${Math.max(8,Math.min(r.top,innerHeight-280))}px`;}).catch(()=>{});}
 hidePreview(){this.previewController?.abort();this.previewController=null;this.previewKey='';if(this.previewURL)URL.revokeObjectURL(this.previewURL);this.previewURL='';this.preview.hidden=true;this.preview.replaceChildren();}
}
