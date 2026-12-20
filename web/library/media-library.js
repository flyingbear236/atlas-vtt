import {diag,failureMetadata} from '../diagnostics/diagnostic-journal.js';
import {popupClose} from '../ui/popup-close.js';
import {libraryParent,libraryBasename,ViewportPreviews} from './library-explorer.js';

import {mediaLayout,icon,folderArt} from './media-layout.js';
const special=new Set(['@all','@fav']);
const collator=new Intl.Collator('ru',{numeric:true,sensitivity:'base'});
const el=(tag,cls='',text='')=>{const n=document.createElement(tag);n.className=cls;n.textContent=text;return n;};
const btn=(text,fn,title=text)=>{const n=el('button','subtle',text);n.type='button';n.title=title;n.setAttribute('aria-label',title);n.onclick=fn;return n;};
const input=(type,value='')=>{const n=el('input');n.type=type;n.value=value;return n;};
const isTextTarget=n=>!!n?.closest?.('input:not([type=range]),textarea,select,[contenteditable]:not([contenteditable=false])');
// Physical keys work with Cyrillic and other keyboard layouts.
export function mediaShortcut(e){if(!(e.ctrlKey||e.metaKey)||e.altKey||e.shiftKey)return '';return ({KeyC:'c',KeyV:'v',KeyA:'a',KeyX:'x',KeyD:'d'})[e.code]||({с:'c',м:'v',ф:'a',ч:'x',в:'d'})[e.key?.toLowerCase()]||e.key?.toLowerCase()||'';}
export function mediaPasteFolder(folder){return folder==='@all'?'':special.has(folder)?null:folder;}
const bytes=n=>n>=1048576?`${(n/1048576).toFixed(1)} МиБ`:`${Math.ceil((n||0)/1024)} КиБ`;
const inFolder=(p,d)=>d?p.startsWith(d+'/'):libraryParent(p)==='';
const join=(p,n)=>p?p+'/'+n:n;
export function mediaFilter(files,{folder='@all',query='',sort='name',favorites=[]}={}){
 const words=query.toLocaleLowerCase('ru').trim().split(/\s+/).filter(Boolean);
 const fav=folder==='@fav'?new Set(favorites):null;
 return files.filter(f=>{
  if(fav&&!fav.has(f.assetId))return false;
  if(!fav&&folder!=='@all'&&!inFolder(f.path,folder))return false;
  if(!words.length)return true;
  const path=f.path.toLocaleLowerCase('ru');
  return words.every(w=>path.includes(w));
 }).sort((a,b)=>{
  const cmp=collator.compare(libraryBasename(a.path),libraryBasename(b.path))||collator.compare(a.path,b.path);
  return sort==='new'?b.addedAt-a.addedAt||cmp:sort==='size'?b.size-a.size||cmp:cmp;
 });
}
export function mediaSelection(previous,paths,path,anchor,{shiftKey=false,ctrlKey=false,metaKey=false}={}){
 const toggle=ctrlKey||metaKey;let next=new Set(previous);const a=paths.indexOf(anchor),b=paths.indexOf(path);
 if(shiftKey&&a>=0&&b>=0){if(!toggle)next.clear();for(let i=Math.min(a,b);i<=Math.max(a,b);i++)next.add(paths[i]);return {selection:next,anchor};}
 if(toggle){if(next.has(path))next.delete(path);else next.add(path);}else next=new Set([path]);return {selection:next,anchor:path};
}
export function mediaGridWindow(count,width,height,scrollTop,tile,view='medium'){
 const list=view==='list',gap=list?1:7,cols=list?1:Math.max(1,Math.floor((Math.max(1,width)+gap)/(tile+gap)));
 const rowH=list?45:Math.ceil(tile*.72)+(view==='small'?40:55);
 const rows=Math.ceil(count/cols),first=Math.max(0,Math.floor(scrollTop/rowH)-2),last=Math.max(first,Math.min(rows,Math.ceil((scrollTop+height)/rowH)+2));
 return {cols,rowH,start:Math.min(count,first*cols),end:Math.min(count,last*cols),offset:first*rowH,total:rows*rowH};
}
export class CampaignMediaLibrary {
 constructor({mount,workspace,canvas,toggle,request,identity,allowed,place,toast,tree,context,openTree,treeMenu,mapKey}){
  Object.assign(this,{mount,workspace,canvas,toggle,request,identity,allowed,place,toast,tree,context,openTree,mapKey});
  this.catalog={revision:0,files:[],directories:[]};this.files=new Map();this.dirs=new Set();
  this.selection=new Set();this.clipboard=[];this.anchor='';this.folder='';this.query='';this.sort='name';this.tile=68;
  this.cards=new Map();this.visible=[];this.visiblePaths=[];this.opened=false;this.busy=false;this.generation=0;this.prefs={favorites:[]};
  this.lastIdentity='';this.dragPaths=[];this.latestRevision=0;this.history=[''];this.index=0;
  this.dockParent=mount.parentElement;
  mount.className='media-library';mount.hidden=true;mount.tabIndex=-1;mount.setAttribute('aria-label','Медиатека и слои');
  const u=this.ui=mediaLayout(mount);
  this.search=u.query;this.sortControl=u.sort;this.scroll=u.mediaScroll;this.grid=u.gallery;this.spacer=this.grid.parentElement;
  this.title=el('strong','media-picker-title');this.title.hidden=true;
  this.status=el('small','muted media-message');this.pickerConfirm=btn('Выбрать',()=>this.confirmPicker([...this.selection][0]));
  this.pickerConfirm.className='primary media-picker-confirm';this.pickerConfirm.hidden=true;
  this.dropzone=this.buildDropzone();
  u.mediaPane.prepend(this.title);
  u.mediaPane.querySelector('.media-foot').append(this.dropzone,this.status);
  u.mediaClose.onclick=()=>this.close();
  u.treeOptions.onclick=()=>treeMenu(u.treeOptions.getBoundingClientRect());
  this.search.oninput=()=>{this.selection.clear();this.anchor='';this.query=this.search.value;this.resetScroll();this.renderResults();};
  u.sort.onchange=()=>{this.sort=u.sort.value;this.resetScroll();this.renderResults();};
  u.newFolder.onclick=()=>this.newFolder();
  u.selectAll.onclick=()=>{this.selection=new Set(this.visiblePaths);this.syncSelection();};
  u.copySelected.onclick=()=>this.copy();
  u.placeSelected.onclick=()=>this.placePaths(this.chosenFiles());
  u.favorites.onclick=()=>this.changeFolder(this.folder==='@fav'?'':'@fav');
  u.navBack.onclick=()=>this.travel(-1);u.navForward.onclick=()=>this.travel(1);
  u.navUp.onclick=()=>this.changeFolder(this.folder==='@fav'?'':libraryParent(this.folder));
  u.address.onscroll=()=>u.address.parentElement.classList.toggle('has-left',u.address.scrollLeft>0);
  u.address.onwheel=e=>{
   if(u.address.scrollWidth<=u.address.clientWidth)return;
   e.preventDefault();e.stopPropagation();
   u.address.scrollLeft+=(Math.abs(e.deltaX)>Math.abs(e.deltaY)?e.deltaX:e.deltaY)*(e.deltaMode===1?16:e.deltaMode===2?u.address.clientWidth:1);
   if(this.pointer?.active)this.dragAt(this.pointer);
  };
  new ResizeObserver(()=>{if(!this.pointer?.active)u.address.scrollLeft=u.address.scrollWidth;}).observe(u.address);
  for(const b of u.viewMenu.querySelectorAll('[data-view]'))b.onclick=()=>{this.setView(b.dataset.view);u.viewMenu.open=false;};
  u.tileSize.oninput=()=>this.setView('medium',u.tileSize.valueAsNumber);
  this.bindSplit();
  this.scroll.oncontextmenu=e=>{
   if(this.picker||e.target.closest('.asset'))return;
   e.preventDefault();
   this.tree.menu([['Создать папку',()=>this.newFolder(),this.folder==='@fav'],['Вставить',()=>this.pasteFolder(),!this.clipboard.length||this.folder==='@fav'],['Выбрать всё',()=>u.selectAll.click()]],e.clientX,e.clientY);
  };
  this.onScroll=()=>{if(!this.opened||this.frame)return;this.frame=requestAnimationFrame(()=>{this.frame=0;this.drawWindow();});};
  this.scroll.addEventListener('scroll',this.onScroll,{passive:true});this.ro=new ResizeObserver(this.onScroll);
  toggle.onclick=()=>this.opened?this.close():this.open();
  document.addEventListener('keydown',e=>this.onKey(e),{capture:true});
  document.addEventListener('paste',e=>this.onPaste(e),{capture:true});
  document.addEventListener('pointerdown',e=>{
   if(!u.viewMenu.contains(e.target))u.viewMenu.open=false;
   if(e.target.closest('.scene-context-menu'))return;
   this.keyArea=u.treePane.contains(e.target)||e.target===canvas?'map':mount.contains(e.target)?'library':'';
  },true);
  mount.addEventListener('focusin',e=>{this.keyArea=u.treePane.contains(e.target)?'map':'library';});
  canvas.addEventListener('focus',()=>this.keyArea='map');
  this.bindDrag();
  this.pickerUpload=el('button','media-picker-upload subtle','Перетащите изображение или загрузите файл');this.pickerUpload.type='button';this.pickerUpload.hidden=true;
  this.pickerInput=input('file');this.pickerInput.accept='image/*';this.pickerInput.hidden=true;this.pickerUpload.onclick=()=>this.pickerInput.click();this.pickerInput.onchange=()=>{const file=this.pickerInput.files?.[0];this.pickerInput.value='';if(file)this.uploadForPicker(file);};this.pickerUpload.ondragover=e=>{if(e.dataTransfer?.types.includes('Files'))e.preventDefault();};this.pickerUpload.ondrop=e=>{e.preventDefault();const file=e.dataTransfer?.files?.[0];if(file)this.uploadForPicker(file);};
  u.mediaPane.querySelector('.media-foot').append(this.pickerUpload,this.pickerInput,this.pickerConfirm);
 }
 bindSplit(){
  const {splitResize:h,treePane}=this.ui;
  let drag;
  const size=width=>{
   this.treeWidth=Math.max(222,Math.min(this.mount.clientWidth-210,width));
   this.mount.style.setProperty('--tree-width',this.treeWidth+'px');
  };
  h.onpointerdown=e=>{
   if(e.button!==0)return;
   drag={x:e.clientX,w:treePane.offsetWidth,id:e.pointerId};
   h.setPointerCapture(e.pointerId);e.preventDefault();
  };
  h.onpointermove=e=>{if(drag?.id===e.pointerId)size(drag.w+e.clientX-drag.x);};
  h.onpointerup=h.onpointercancel=h.onlostpointercapture=()=>{if(drag)this.savePrefs();drag=null;};
  h.onkeydown=e=>{
   if(e.key==='ArrowRight'||e.key==='ArrowLeft'){e.preventDefault();size(treePane.offsetWidth+(e.key==='ArrowRight'?16:-16));this.savePrefs();}
  };
 }
 setView(view,tile){
  this.view=view;this.tile=tile??({small:68,medium:108,large:150,list:108})[view];
  this.ui.viewIcon.innerHTML=icon(view==='list'?'list':'tiles');
  this.ui.tileSize.value=this.tile;this.grid.dataset.view=view;
  this.grid.style.setProperty('--tile',this.tile+'px');
  for(const b of this.ui.viewMenu.querySelectorAll('[data-view]'))b.classList.toggle('active',b.dataset.view===view);
  this.drawWindow();this.savePrefs();
 }
 restorePrefs(){
  const key=this.identity();if(key===this.lastIdentity)return;
  this.lastIdentity=key;this.clipboard=[];this.cut=false;this.cutPaths=null;this.selection.clear();this.latestRevision=0;
  this.catalog={revision:0,files:[],directories:[]};this.files.clear();this.dirs.clear();this.visible=[];this.visiblePaths=[];
  this.query='';this.search.value='';this.sort=this.sortControl.value='name';
  let p;
  try{p=JSON.parse(localStorage.getItem('atlas-media-v1/'+key));}catch{}
  this.prefs={favorites:Array.isArray(p?.favorites)?p.favorites.slice(0,10000):[]};
  this.folder=typeof p?.folder==='string'&&!['@all','@recent'].includes(p.folder)?p.folder:'';
  this.history=[this.folder];this.index=0;
  this.treeWidth=Number(p?.treeWidth)||274;
  this.mount.style.setProperty('--tree-width',this.treeWidth+'px');
  this.setView(['small','medium','large','list'].includes(p?.view)?p.view:'small',p?.view&&p.tile>=64&&p.tile<=164?Number(p.tile):undefined);
 }
 savePrefs(){
  if(!this.lastIdentity||this.picker)return;
  try{localStorage.setItem('atlas-media-v1/'+this.lastIdentity,JSON.stringify({...this.prefs,folder:this.folder,view:this.view,tile:this.tile,treeWidth:this.treeWidth}));}catch{}
 }
 async open(){
  if(this.opened||!this.allowed()&&!this.picker?.restricted)return;
  this.restorePrefs();this.opened=true;this.mount.hidden=false;
  if(!this.picker){this.openTree(this.ui.treePane);this.toggle.classList.add('active');this.toggle.setAttribute('aria-pressed','true');}
  this.keyArea='library';this.ro.observe(this.scroll);
  this.previewLoader=new ViewportPreviews((path,signal)=>this.image(path,'thumb',signal));
  this.mount.focus({preventScroll:true});await this.refresh();
 }
 closePanel(){
  if(!this.opened)return;
  this.opened=false;this.generation++;this.refreshController?.abort();this.operationController?.abort();this.closePreview();this.issuesModal?.close();
  this.pendingReveal=null;this.finishDrag();this.tree.closeMenu();this.ui.viewMenu.open=false;
  this.ro.disconnect();cancelAnimationFrame(this.frame);this.frame=0;this.previewLoader?.destroy();this.previewLoader=null;
  this.cards.clear();this.grid.replaceChildren();this.mount.hidden=true;
  this.toggle.classList.remove('active');this.toggle.setAttribute('aria-pressed','false');this.savePrefs();
 }
 async openPicker({title='Выбрать изображение',variant='artwork.png',restricted=false,list,image,onLocalFile}={}){
  if(this.picker||this.busy||(!restricted&&!this.allowed()))return null;
  this.restorePrefs();const previous={open:this.opened,history:this.history,index:this.index,clipboard:this.clipboard,selection:new Set(this.selection),folder:this.folder,query:this.query,sort:this.sort,scroll:this.scroll.scrollTop};
  this.closePanel();const dialog=el('dialog','media-picker-dialog');document.body.append(dialog);dialog.append(this.mount);
  return new Promise(resolve=>{this.picker={dialog,previous,resolve,variant,restricted,list,image,onLocalFile};this.title.textContent=title;this.title.hidden=false;this.selection.clear();this.history=[this.folder];this.index=0;this.clipboard=[];
   this.mount.classList.add('media-picking');this.pickerUpload.hidden=false;this.pickerConfirm.hidden=false;this.pickerConfirm.disabled=true;this.ui.explorerHead.classList.toggle('restricted',restricted);
   if(restricted){this.catalog={revision:0,files:[],directories:[]};this.files.clear();this.folder='@all';this.query='';this.search.value='';}
   dialog.addEventListener('cancel',e=>{e.preventDefault();this.finishPicker(null);});dialog.addEventListener('click',e=>{if(e.target===dialog)this.finishPicker(null);});dialog.showModal();this.open().catch(e=>{this.report(e);});
  });
 }
 finishPicker(result){const p=this.picker;if(!p)return;this.closePanel();this.picker=null;this.mount.classList.remove('media-picking');(this.dockParent||this.workspace).append(this.mount);p.dialog.close();p.dialog.remove();this.title.hidden=true;this.status.textContent='';this.pickerUpload.hidden=true;this.pickerConfirm.hidden=true;this.ui.explorerHead.classList.remove('restricted');
  Object.assign(this,{history:p.previous.history,index:p.previous.index,clipboard:p.previous.clipboard,selection:p.previous.selection,folder:p.previous.folder,query:p.previous.query,sort:p.previous.sort});this.search.value=this.query;this.sortControl.value=this.sort;
  if(p.restricted){this.catalog={revision:0,files:[],directories:[]};this.files.clear();this.visible=[];this.visiblePaths=[];this.latestRevision=0;}
  if(p.previous.open&&this.allowed())this.open().then(()=>{this.scroll.scrollTop=p.previous.scroll;});p.resolve(result);
 }
 async confirmPicker(path){const p=this.picker,f=this.files.get(path);if(!p||!f||this.busy)return;this.busy=true;const c=new AbortController();this.operationController=c;this.status.textContent='Подготовка изображения…';try{const asset=p.restricted?{id:f.assetId}:await this.request('/prepare?'+new URLSearchParams({path,variant:p.variant}),{},c.signal);if(this.picker!==p)return;this.finishPicker({file:f,asset});}catch(e){if(this.picker===p)this.report(e);}finally{this.busy=false;if(this.operationController===c)this.operationController=null;if(this.opened&&this.refreshPending){this.refreshPending=false;this.refresh();}}}
 async uploadForPicker(file){const p=this.picker;if(!p||this.busy)return;if(p.restricted){if(!p.onLocalFile)return;this.busy=true;const c=new AbortController();this.operationController=c;this.status.textContent='Подготовка аватара…';try{const asset=await p.onLocalFile(file,c.signal);if(this.picker!==p)return;const catalog=await p.list(c.signal);if(this.picker!==p||c.signal.aborted)return;this.accept(catalog);const entry=this.catalog.files.find(f=>f.assetId===asset.id);if(entry){this.changeFolder('@all');this.choose(entry.path,{});}}catch(e){if(this.picker===p)this.report(e);}finally{this.busy=false;this.operationController=null;}return;}
  const dest=special.has(this.folder)?'':this.folder;this.busy=true;const c=new AbortController();this.operationController=c;this.status.textContent='Загрузка изображения…';try{const result=await this.importRaw([file],dest,c.signal);if(this.picker!==p||!result)return;this.accept(result.catalog);if(result.paths?.length){this.changeFolder(dest);this.choose(result.paths[0],{});}else this.report(new Error(result.issues?.[0]?.message||'Изображение не загружено'));}catch(e){if(this.picker===p)this.report(e);}finally{this.busy=false;this.operationController=null;}
 }
 async importRaw(files,dest,signal){const form=new FormData();for(const f of files){form.append((/\.zip$/i.test(f.name)?'zip:':'file:')+(f.webkitRelativePath||f.name),f,f.name);}return this.request('/import?'+new URLSearchParams({folder:dest}),form,signal);}
 close(){if(this.picker){this.finishPicker(null);return;}this.closePanel();}
 closeAll(){if(this.picker){this.picker.previous.open=false;this.finishPicker(null);}this.closePanel();}
 updateContext(){if(this.picker){if(this.identity()!==this.lastIdentity||(!this.picker.restricted&&!this.allowed()))this.closeAll();return;}if(!this.allowed())this.close();}
 changed(revision){this.latestRevision=Math.max(this.latestRevision,Number(revision)||0);if(this.opened&&!this.picker?.restricted&&!this.busy&&this.latestRevision>this.catalog.revision)this.refresh();}
 async refresh(){if(!this.opened)return;if(this.busy){this.refreshPending=true;return;}this.refreshController?.abort();const controller=new AbortController();this.refreshController=controller;const g=this.generation;this.status.textContent='Загрузка каталога…';try{const data=this.picker?.restricted?await this.picker.list(controller.signal):await this.request('',undefined,controller.signal);if(this.opened&&g===this.generation&&!controller.signal.aborted)this.accept(data);}catch(e){if(!controller.signal.aborted&&this.opened)this.report(e);}finally{if(this.refreshController===controller){this.refreshController=null;if(this.status.textContent==='Загрузка каталога…')this.status.textContent='';}}}
 report(e){diag('warn','media.operation_failed',failureMetadata(e));this.status.textContent=String(e?.message||e);this.toast(this.status.textContent);}
 async run(fn){if(!this.allowed()||this.busy)return false;this.busy=true;this.refreshController?.abort();const g=this.generation;const c=new AbortController();this.operationController=c;this.mount.classList.add('busy');this.status.textContent='';try{await fn(c.signal,g);return !c.signal.aborted&&g===this.generation;}catch(e){if(!c.signal.aborted&&g===this.generation){this.report(e);this.refreshPending=true;}return false;}finally{this.busy=false;this.operationController=null;this.mount.classList.remove('busy');if(this.opened&&(this.refreshPending||this.latestRevision>this.catalog.revision)){this.refreshPending=false;this.refresh();}}}
 image(path,variant,signal){if(this.picker?.restricted)return this.picker.image(this.files.get(path),variant,signal);return this.request('/image?'+new URLSearchParams({path,variant}),undefined,signal,true);}
 resetScroll(){this.scroll.scrollTop=0;}
 accept(data){
  if(!data||Number(data.revision)<this.catalog.revision)return;
  this.catalog={revision:Number(data.revision)||0,files:data.files||[],directories:data.directories||[]};
  this.files=new Map(this.catalog.files.map(f=>[f.path,f]));
  this.dirs=new Set(this.catalog.directories);
  if(this.picker?.restricted)this.folder='@all';
  const exists=p=>this.files.has(p)||this.dirs.has(p);
  this.selection=new Set([...this.selection].filter(exists));this.clipboard=this.clipboard.filter(exists);if(this.cut)this.cutPaths=new Set(this.clipboard);
  if(!special.has(this.folder))while(this.folder&&!this.dirs.has(this.folder))this.folder=libraryParent(this.folder);
  this.history[this.index]=this.folder;
  this.renderAddress();this.renderResults();this.savePrefs();
 }
 async mutate(type,extra){
  return this.run(async(signal,g)=>{
   const data=await this.request('/operation',{sceneId:this.context().sceneId,revision:this.catalog.revision,type,...extra},signal);
   if(signal.aborted||!this.opened||g!==this.generation)return;
   const targets=data.targets||(type==='folderMove'||type==='rename'?{[extra.path]:extra.target}:null);
   if(targets&&(type==='relocate'||type==='folderMove'||type==='rename')){
    const remap=p=>{
     for(let root=p;root;root=libraryParent(root))if(Object.hasOwn(targets,root))return targets[root]+p.slice(root.length);
     return p;
    };
    this.history=this.history.map(remap);this.folder=remap(this.folder);this.clipboard=this.clipboard.map(remap);
   }
   this.selection=new Set(targets?Object.values(targets).filter(Boolean):type==='folderCreate'?[extra.target]:[]);
   this.anchor=[...this.selection].at(-1)||'';
   this.accept(data);
   if(type==='relocate'||type==='duplicate')this.toast((type==='duplicate'?'Скопировано: ':'Перемещено: ')+Object.keys(targets).length+' · '+(extra.target||'Медиатека'));
  });
 }
 travel(delta){
  for(let i=this.index+delta;i>=0&&i<this.history.length;i+=delta){
   const p=this.history[i];if(p&&p!=='@fav'&&!this.dirs.has(p))continue;
   this.index=i;this.changeFolder(p,true);return;
  }
 }
 changeFolder(path,travel=false){
  if(path!==this.folder&&!travel){
   this.history.splice(this.index+1);this.history.push(path);
   if(this.history.length>100)this.history.shift();this.index=this.history.length-1;
  }
  this.folder=path;this.query='';this.search.value='';this.anchor='';this.selection.clear();this.resetScroll();
  this.renderAddress();this.renderResults();this.savePrefs();this.mount.focus({preventScroll:true});this.keyArea='library';
 }
 renderAddress(){
  const u=this.ui,fav=this.folder==='@fav',segments=fav?['Избранное']:this.folder.split('/').filter(Boolean);
  u.address.replaceChildren();
  for(const [i,name] of ['Медиатека',...segments].entries()){
   const p=fav&&i?'@fav':segments.slice(0,i).join('/');
   const b=btn(name,()=>this.changeFolder(p),p||name);b.className='';
   if(p!=='@fav')b.dataset.folderDest=p;
   if(i===segments.length){b.classList.add('current');b.setAttribute('aria-current','location');}
   u.address.append(el('span','crumb-sep','/'),b);
  }
  u.address.scrollLeft=u.address.scrollWidth;
  u.navBack.disabled=!this.index;u.navForward.disabled=this.index>=this.history.length-1;u.navUp.disabled=!this.folder;
  u.navUp.dataset.folderDest=fav?'':libraryParent(this.folder);
  u.favorites.setAttribute('aria-pressed',String(fav));u.favorites.textContent=fav?'★':'☆';u.newFolder.disabled=fav;
 }
 renderResults(){
  const smart=special.has(this.folder);
  const words=this.query.toLocaleLowerCase('ru').trim().split(/\s+/).filter(Boolean);
  const dirs=smart?[]:[...this.dirs].filter(p=>libraryParent(p)===this.folder&&words.every(w=>libraryBasename(p).toLocaleLowerCase('ru').includes(w))).sort(collator.compare);
  const files=smart?this.catalog.files:this.catalog.files.filter(f=>libraryParent(f.path)===this.folder);
  this.visible=dirs.map(path=>({path,isFolder:true})).concat(mediaFilter(files,{folder:smart?this.folder:'@all',query:this.query,sort:this.sort,favorites:this.prefs.favorites}));
  this.visiblePaths=this.visible.map(f=>f.path);
  this.selection=new Set(this.visiblePaths.filter(p=>this.selection.has(p)));
  this.count=[dirs.length?'Папок: '+dirs.length:'',this.visible.length>dirs.length?'Файлов: '+(this.visible.length-dirs.length):''].filter(Boolean).join(' · ')||'0 элементов';
  this.ui.emptyGallery.hidden=!!this.visible.length;
  this.ui.emptyGallery.textContent=this.query?'Ничего не найдено':'Папка пуста';
  this.drawWindow();this.syncSelection();
 }
 drawWindow(){
  if(!this.opened||!this.previewLoader)return;
  const w=mediaGridWindow(this.visible.length,this.spacer.clientWidth,this.scroll.clientHeight,this.scroll.scrollTop,this.tile,this.view);
  const wanted=new Set(this.visible.slice(w.start,w.end).map(f=>f.path));
  for(const [path,c] of this.cards)if(!wanted.has(path)||c.assetId!==this.files.get(path)?.assetId){
   if(c.img)this.previewLoader.unobserve(c.img);
   c.node.remove();this.cards.delete(path);
  }
  this.spacer.style.height=w.total+'px';this.grid.style.top=w.offset+'px';
  this.grid.style.gridTemplateColumns='repeat('+w.cols+',minmax(0,1fr))';
  this.grid.style.gridAutoRows=(w.rowH-(this.view==='list'?1:7))+'px';
  const favorites=new Set(this.prefs.favorites);
  for(let i=w.start;i<w.end;i++){
   const f=this.visible[i];let card=this.cards.get(f.path);
   if(!card){
    card=this.createCard(f);this.cards.set(f.path,card);
    if(card.img)this.previewLoader.observe(card.img,f.path);
   }
   const at=this.grid.children[i-w.start];
   if(at!==card.node)this.grid.insertBefore(card.node,at||null);
   if(card.star){
    const on=favorites.has(f.assetId);card.star.textContent=on?'★':'☆';card.star.setAttribute('aria-pressed',String(on));
   }
   this.markCard(f.path,card);
  }
 }
 createCard(f){
  const n=el('article','asset media-card'+(f.isFolder?' folder':'')),thumb=el('div','thumb');
  n.dataset.path=f.path;n.setAttribute('role','option');n.tabIndex=0;n.title=f.path;
  n.append(thumb,el('span','name',libraryBasename(f.path)),el('span','meta',f.isFolder?'Папка':f.width+' × '+f.height));
  let img,star;
  if(f.isFolder){thumb.innerHTML=folderArt;n.dataset.folderDest=f.path;}
  else{
   img=el('img');img.alt='';img.draggable=false;thumb.append(img);
   if(!this.picker?.restricted){
    star=btn('☆',e=>{e.stopPropagation();this.toggleFavorite(f.assetId);},'Избранное');star.className='star';n.append(star);
   }
  }
  const open=()=>f.isFolder?this.changeFolder(f.path):this.picker?this.confirmPicker(f.path):this.showPreview(f.path);
  n.onclick=e=>{if(!e.target.closest('button'))this.choose(f.path,e);};
  n.ondblclick=e=>{if(!e.target.closest('button'))open();};
  n.onkeydown=e=>{if(e.target!==n)return;if(e.key==='Enter'||e.key===' '){e.preventDefault();e.key==='Enter'?open():this.choose(f.path,e);}};
  n.oncontextmenu=e=>{
   if(this.picker)return;
   e.preventDefault();e.stopPropagation();if(!this.selection.has(f.path))this.choose(f.path,{});
   this.tree.menu([[f.isFolder?'Открыть':'Просмотр',open],
    ...(f.isFolder?[['Вставить в папку',()=>this.pasteFolder(f.path),!this.clipboard.length]]:[
     ['Разместить на карте',()=>this.placePaths(this.chosenFiles())],
     [this.prefs.favorites.includes(f.assetId)?'Убрать из избранного':'В избранное',()=>this.toggleFavorite(f.assetId)]]),
    null,['Вырезать',()=>this.copy(true)],['Копировать',()=>this.copy()],
    ['Дублировать',()=>this.transfer([...this.selection],this.folder,true),this.folder==='@fav'],
    ['Переименовать',()=>this.rename(f.path)],['Удалить',()=>this.deleteSelected()]],e.clientX,e.clientY);
  };
  return {node:n,img,star,assetId:f.assetId};
 }
 chosenFiles(){return [...this.selection].filter(p=>this.files.has(p));}
 markCard(p,card){
  const on=this.selection.has(p);
  card.node.classList.toggle('selected',on);
  card.node.classList.toggle('cut',this.cut&&this.cutPaths?.has(p));
  card.node.setAttribute('aria-selected',String(on));
 }
 syncSelection(){
  for(const [p,c] of this.cards)this.markCard(p,c);
  const u=this.ui,n=this.selection.size;
  u.mediaCount.textContent=n?'Выбрано: '+n:this.count;u.mediaCount.title=u.mediaCount.textContent;
  u.copySelected.disabled=!n;u.placeSelected.disabled=this.pickerConfirm.disabled=!this.chosenFiles().length;
 }
 copy(cut=false){
  if(!this.selection.size)return;
  this.clipboard=[...this.selection];this.cut=cut;this.cutPaths=new Set(this.clipboard);this.syncSelection();
  this.toast((cut?'Вырезано: ':'Скопировано: ')+this.clipboard.length);
 }
 async pasteFolder(target=mediaPasteFolder(this.folder)){
  if(!this.clipboard.length)return;
  if(target===null)return this.toast('Откройте папку назначения');
  if(await this.transfer([...this.clipboard],target,!this.cut)&&this.cut)this.clearClipboard();
 }
 transfer(paths,target,copy){
  if(!paths.length||target==='@fav')return false;
  return this.mutate(copy?'duplicate':'relocate',{paths,target});
 }
 newFolder(){
  if(this.folder==='@fav')return;
  const name=prompt('Название новой папки')?.trim();if(!name)return;
  if(/[/\\]/.test(name))return this.toast('Недопустимое имя папки');
  return this.mutate('folderCreate',{target:join(this.folder,name)});
 }
 rename(path){
  const name=prompt('Новое имя',libraryBasename(path))?.trim();if(!name||name===libraryBasename(path))return;
  if(/[/\\]/.test(name))return this.toast('Недопустимое имя');
  return this.mutate(this.dirs.has(path)?'folderMove':'rename',{path,target:join(libraryParent(path),name)});
 }
 deleteSelected(){
  if(this.picker||this.busy||!this.selection.size)return;
  const paths=[...this.selection];
  if(confirm('Удалить выбранные записи из медиатеки? Размещённые на сцене элементы сохранятся.'+(paths.some(p=>this.dirs.has(p))?' Содержимое удалённых папок переместится в корень.':'')))this.mutate('remove',{paths});
 }
 choose(path,e){if(this.picker){this.selection=new Set([path]);this.anchor=path;this.syncSelection();return;}Object.assign(this,mediaSelection(this.selection,this.visiblePaths,path,this.anchor,e));this.syncSelection();}
 toggleFavorite(id){const fav=new Set(this.prefs.favorites);if(fav.has(id))fav.delete(id);else fav.add(id);this.prefs.favorites=[...fav];
  if(this.folder==='@fav'&&!fav.has(id)){
   for(const path of this.selection)if(this.files.get(path)?.assetId===id)this.selection.delete(path);
  }
  this.savePrefs();this.renderResults();}
 clearClipboard(){this.clipboard=[];this.cut=false;this.cutPaths=null;this.syncSelection();}
 async placePaths(paths,event,layer){
  if(!this.allowed()||!paths.length)return;
  const identity=this.lastIdentity;
  try{
   const res=await this.place(paths,event,layer);
   if(res&&identity===this.identity())this.toast('Размещено: '+res.count+' · '+res.layerName);
  }catch(e){this.report(e);}
 }
 onKey(e){
  if(this.picker||!this.allowed()||this.lastIdentity!==this.identity()||document.querySelector('dialog[open]'))return;
  if(e.key==='Escape'&&(this.pointer||this.ui.viewMenu.open)){
   this.finishDrag();this.ui.viewMenu.open=false;e.preventDefault();e.stopImmediatePropagation();return;
  }
  if(e.defaultPrevented||e.repeat||isTextTarget(e.target))return;
  const inLibrary=this.opened&&this.keyArea==='library',key=mediaShortcut(e);
  let action;
  if(inLibrary){
   if(e.altKey&&!e.ctrlKey&&!e.metaKey)action=({ArrowLeft:()=>this.travel(-1),ArrowRight:()=>this.travel(1),ArrowUp:()=>this.ui.navUp.click()})[e.code];
   else if(e.key==='Delete')action=()=>this.deleteSelected();
   else action=({c:()=>this.copy(),x:()=>this.copy(true),a:()=>this.ui.selectAll.click(),v:this.clipboard.length?()=>this.pasteFolder():null,d:()=>this.transfer([...this.selection],this.folder,true)})[key];
  }else if(this.keyArea==='map'&&this.clipboard.length&&key==='v')action=()=>this.placePaths(this.clipboard.filter(p=>this.files.has(p)));
  if(action){e.preventDefault();e.stopImmediatePropagation();action();}
  else if(this.opened&&this.keyArea==='map'&&(this.mount.contains(e.target)||e.target===document.body)){
   if(this.mapKey(e.key==='Delete'?'Delete':key)){e.preventDefault();e.stopImmediatePropagation();}
  }
 }
 bindDrag(){
  const u=this.ui;
  this.ghost=el('div','media-drag-ghost');this.ghost.hidden=true;document.body.append(this.ghost);
  u.gallery.onpointerdown=e=>{
   const card=e.target.closest('.asset');
   if(!card||this.picker||e.button!==0||e.target.closest('button'))return;
   this.pointer={id:e.pointerId,x:e.clientX,y:e.clientY,path:card.dataset.path};
  };
  u.gallery.ondragstart=e=>e.preventDefault();
  u.gallery.addEventListener('click',e=>{if(this.suppressClick){e.preventDefault();e.stopImmediatePropagation();}},true);
  document.addEventListener('pointermove',e=>{
   const p=this.pointer;if(!p||e.pointerId!==p.id)return;
   if(!p.active){
    if(Math.hypot(e.clientX-p.x,e.clientY-p.y)<5)return;
    if(!this.selection.has(p.path))this.choose(p.path,{});
    this.dragPaths=[...this.selection];p.filesOnly=this.dragPaths.every(path=>this.files.has(path));
    p.active=true;u.gallery.setPointerCapture(p.id);this.workspace.classList.add('media-dragging');this.ghost.hidden=false;
   }
   e.preventDefault();Object.assign(p,{x:e.clientX,y:e.clientY,copy:e.ctrlKey||e.metaKey});this.dragAt(p);
  });
  document.addEventListener('pointerup',e=>this.endDrag(e));
  window.addEventListener('blur',()=>this.finishDrag());
  document.addEventListener('pointercancel',e=>{if(this.pointer?.id===e.pointerId)this.finishDrag();});
  u.mediaPane.ondragover=e=>{if(!this.picker&&e.dataTransfer.types.includes('Files')){e.preventDefault();this.dropzone.classList.add('dragging');}};
  u.mediaPane.ondragleave=e=>{if(!u.mediaPane.contains(e.relatedTarget))this.dropzone.classList.remove('dragging');};
  u.mediaPane.ondrop=e=>{if(!this.picker&&e.dataTransfer.files.length)this.dropzone.ondrop(e);};
 }
 endDrag(e){
  const p=this.pointer;if(!p||p.id!==e.pointerId)return;
  if(p.active)this.dragAt(Object.assign(p,{x:e.clientX,y:e.clientY,copy:e.ctrlKey||e.metaKey}));
  const paths=this.dragPaths,target=this.destination;
  this.finishDrag();
  if(!p.active||!target)return;
  if(target.type==='folder')this.transfer(paths,target.path,e.ctrlKey||e.metaKey);
  else if(target.type==='map')this.placePaths(paths,e);
  else if(target.layers.length===1)this.placePaths(paths,null,target.layers[0]);
  else this.tree.menu(target.layers.map(l=>[l.name,()=>this.placePaths(paths,null,l)]),e.clientX,e.clientY);
 }
 finishDrag(){
  const p=this.pointer;this.pointer=null;
  if(p?.active){
   this.suppressClick=true;setTimeout(()=>this.suppressClick=false,0);
   if(this.grid.hasPointerCapture(p.id))this.grid.releasePointerCapture(p.id);
  }
  clearTimeout(this.hoverTimer);this.hoverFloor='';
  this.dragPaths=[];this.destination=null;this.marked?.classList.remove('library-drop','drop-dest');this.marked=null;
  this.ghost.hidden=true;this.workspace.classList.remove('media-dragging');
 }
 dragAt(p){
  const node=document.elementFromPoint(p.x,p.y),dest=node?.closest('[data-folder-dest]'),floor=node?.closest('.tree-floor');
  let target=null,mark,hover='';
  if(dest&&!dest.disabled){
   const path=dest.dataset.folderDest;
   if(this.dragPaths.every(src=>!this.dirs.has(src)||path!==src&&!path.startsWith(src+'/'))&&
      (p.copy||this.dragPaths.some(src=>libraryParent(src)!==path))){
    target={type:'folder',path};mark=dest;
   }
  }else if(p.filesOnly&&node===this.canvas&&this.context().layerId){
   target={type:'map'};mark=this.canvas;
  }else if(p.filesOnly&&floor&&this.ui.treePane.contains(floor)){
   const layer=node.closest('.tree-layer'),id=floor.dataset.floorId;
   const layers=this.context(id).layers.filter(l=>!layer||layer.dataset.layerId===l.id);
   if(layers.length){target={type:'tree',layers};hover=id;mark=layer?.querySelector('.tree-layer-row')||floor;}
  }
  if(this.hoverFloor!==hover){
   clearTimeout(this.hoverTimer);this.hoverFloor=hover;
   if(hover&&!this.tree.expandedFloors.has(hover))this.hoverTimer=setTimeout(()=>{
    if(this.pointer!==p)return;this.tree.expandedFloors.add(hover);this.tree.rebuild();this.dragAt(p);
   },500);
  }
  if(mark!==this.marked){this.marked?.classList.remove('library-drop','drop-dest');mark?.classList.add(dest?'drop-dest':'library-drop');this.marked=mark;}
  this.destination=target;
  const text=(target?.type==='folder'?(p.copy?'Копировать: ':'Переместить: '):'')+(this.dragPaths.length===1?libraryBasename(p.path):this.dragPaths.length+' элементов');
  const g=this.ghost;
  if(g.textContent!==text)g.textContent=text;
  g.classList.toggle('valid',!!target);
  g.style.left=Math.min(p.x+15,innerWidth-g.offsetWidth-5)+'px';g.style.top=Math.min(p.y+15,innerHeight-g.offsetHeight-5)+'px';
 }
 onPaste(e){if(e.defaultPrevented||isTextTarget(e.target)||this.busy)return;const inLibrary=this.opened&&(this.keyArea==='library'),onMap=e.target===this.canvas||this.keyArea==='map';if(!inLibrary&&!onMap&&!this.picker)return;const files=[...(e.clipboardData?.items||[])].filter(x=>x.kind==='file'&&x.type.startsWith('image/')).map(x=>x.getAsFile()).filter(Boolean);if(this.picker){if(files.length&&this.picker.dialog.contains(e.target)){e.preventDefault();e.stopPropagation();void this.uploadForPicker(files[0]);}return;}if(!this.allowed()||this.lastIdentity!==this.identity()||document.querySelector('dialog[open]'))return;if(files.length){if(inLibrary){e.preventDefault();e.stopPropagation();void this.importFiles(files,special.has(this.folder)?'':this.folder);}return;}if(this.clipboard.length&&(inLibrary||onMap)){e.preventDefault();e.stopPropagation();if(inLibrary)this.pasteFolder();else this.placePaths(this.clipboard.filter(p=>this.files.has(p)),null);}}
 closePreview(){if(this.preview?.open)this.preview.close();}
 showPreview(path){const f=this.files.get(path);if(!f)return;this.closePreview();const d=el('dialog','media-dialog');this.preview=d;const head=el('div','media-head');head.append(el('strong','',libraryBasename(path)),el('div','media-grow'),popupClose(()=>d.close(),false));const img=el('img','media-large-preview');img.alt=libraryBasename(path);const meta=el('small','muted',`${f.width} × ${f.height} · ${bytes(f.size)}`);const c=new AbortController();let url;d.append(head,img,meta);d.append(btn('На карту',()=>{d.close();this.placePaths([path]);}));d.addEventListener('close',()=>{c.abort();if(url)URL.revokeObjectURL(url);d.remove();if(this.preview===d)this.preview=null;},{once:true});d.onclick=e=>{if(e.target===d)d.close();};document.body.append(d);d.showModal();this.image(path,'preview',c.signal).then(blob=>{if(c.signal.aborted)return;url=URL.createObjectURL(blob);img.src=url;}).catch(e=>{if(!c.signal.aborted)meta.textContent=e.message;});}
 buildDropzone(){
  const zone=el('div','media-dropzone');
  const files=input('file'),directory=input('file');
  files.accept='.png,.jpg,.jpeg,.webp,.gif,.avif,.bmp,.zip';
  directory.setAttribute('webkitdirectory','');
  const submit=list=>{
   if(!this.picker&&!this.busy&&list.length)this.importFiles([...list],special.has(this.folder)?'':this.folder);
  };
  for(const picker of [files,directory]){
   picker.hidden=true;picker.multiple=true;
   picker.onchange=()=>{submit(picker.files);picker.value='';};
  }
  const upload=btn('',()=>files.click(),'Загрузить изображения или ZIP');
  upload.innerHTML=icon('upload')+'<span>Загрузить изображения</span>';
  const folder=btn('',()=>directory.click(),'Загрузить папку с изображениями');
  folder.innerHTML=icon('folder')+'<span>Папка</span>';
  zone.append(upload,folder,files,directory);
  zone.ondragover=e=>{
   if(!e.dataTransfer?.types.includes('Files'))return;
   e.preventDefault();e.dataTransfer.dropEffect='copy';zone.classList.add('dragging');
  };
  zone.ondragleave=e=>{if(!zone.contains(e.relatedTarget))zone.classList.remove('dragging');};
  zone.ondrop=e=>{
   e.preventDefault();e.stopPropagation();zone.classList.remove('dragging');
   submit(e.dataTransfer.files);
  };
  return zone;
 }
 async importFiles(files,dest){if(files.length>4096){this.report(new Error('Не более 4096 файлов за импорт'));return;}this.status.textContent='Импорт и подготовка изображений…';await this.run(async (signal,g)=>{const result=await this.importRaw(files,dest,signal);if(signal.aborted||g!==this.generation||!this.opened)return;diag(result.issues?.length?'warn':'info','media.import_completed',{count:result.imported,skipped:result.skipped,changes:result.issues?.length||0,outcome:result.issues?.length?'partial':'success'});this.accept(result.catalog);this.changeFolder(dest);this.status.textContent=`Импортировано: ${result.imported} · пропущено: ${result.skipped}`;if(result.issues?.length){const d=el('dialog','media-dialog'),list=el('div','media-import-issues');this.issuesModal=d;d.append(popupClose(()=>d.close()),el('h3','','Результат импорта'),el('p','',this.status.textContent));for(const i of result.issues)list.append(el('p','',`${i.path}: ${i.message}`));d.append(list,btn('Закрыть',()=>d.close()));d.addEventListener('close',()=>{d.remove();if(this.issuesModal===d)this.issuesModal=null;},{once:true});document.body.append(d);d.showModal();}});}
}
