import {icon,ib,clamp} from './bestiary-layout.js';

// Both catalogues share the dock geometry and view, but keep their own navigation.
const defaults={side:42,stack:36,visible:true};
// Keep only the most recent view during a quick round trip between dock tabs.
export const returnWindowMs=15000;
export const viewSize={small:64,medium:96,large:132};
export const defaultView='large';
export const tileView=tile=>tile<86?'small':tile<116?'medium':'large';

// Square art plus a two-line caption. Keep the row pitch identical to the
// CSS grid, including fractional widths and both overscan rows.
export function galleryWindow(count,width,height,scroll,tile,list){
 const cols=list?1:Math.max(1,Math.floor((width+6)/(tile+6)));
 const gap=list?2:8;
 const cell=(width-(cols-1)*6)/cols;
 const rowH=list?52:Math.round((cell+44)*64)/64;
 const rows=Math.ceil(count/cols),total=Math.max(0,rows*rowH-gap);
 const top=clamp(scroll,0,Math.max(0,total-height));
 const first=Math.max(0,Math.floor(top/rowH)-2),last=Math.min(rows,Math.ceil((top+height)/rowH)+2);
 return {cols,rowH,gap,start:first*cols,end:Math.min(count,last*cols),offset:first*rowH,total};
}
let current;
function preferences(identity,view,tile){
 if(current&&current.identity===identity)return current;
 let saved;
 try{saved=JSON.parse(localStorage.getItem('atlas-explorer-v1/'+identity));}catch{}
 if(saved?.view==='list'||Object.hasOwn(viewSize,saved?.view)){
  view=saved.view;tile=viewSize[view]??tile;
 }else if(view==='small'&&tile===76){
  // Both panels wrote the old initial size on close, even without a view change.
  view=defaultView;tile=viewSize[view];
 }
 current={identity,view,tile:clamp(Number(saved?.tile)||tile||viewSize[defaultView],64,164),visible:saved?.visible!==false,
  side:clamp(Number(saved?.side)||defaults.side,36,60),
  stack:clamp(Number(saved?.stack)||defaults.stack,16,72)};
 return current;
}
export class ExplorerSplit {
 constructor(ui){
  this.ui=ui;
  const {body,splitResize:handle}=ui;
  let drag;
  const axis=()=>body.clientWidth>=479?'side':'stack';
  const update=()=>{
   const wide=axis()==='side';
   handle.setAttribute('aria-orientation',wide?'vertical':'horizontal');
   handle.setAttribute('aria-valuemin',wide?36:16);
   handle.setAttribute('aria-valuemax',wide?60:72);
   handle.setAttribute('aria-valuenow',this.prefs[axis()]);
  };
  const set=(key,value)=>{
   const wide=key==='side';
   this.prefs[key]=clamp(Math.round(value),wide?36:16,wide?60:72);
   body.style.setProperty('--'+key,this.prefs[key]+'%');
   update();
  };
  this.observer=new ResizeObserver(update);
  handle.onpointerdown=e=>{
   if(e.button!==0)return;
   e.preventDefault();handle.setPointerCapture(e.pointerId);
   drag={id:e.pointerId,axis:axis(),rect:body.getBoundingClientRect()};
   handle.classList.add('moving');
  };
  handle.onpointermove=e=>{
   if(!drag||e.pointerId!==drag.id)return;
   const r=drag.rect;
   set(drag.axis,100*(drag.axis==='side'?(e.clientX-r.left)/r.width:(e.clientY-r.top)/r.height));
  };
  handle.onlostpointercapture=()=>{
   if(!drag)return;
   drag=null;handle.classList.remove('moving');this.save();
  };
  handle.ondblclick=()=>{set(axis(),defaults[axis()]);this.save();};
  handle.onkeydown=e=>{
   const key=axis(),delta=(key==='side'?{ArrowLeft:-4,ArrowRight:4}:{ArrowUp:-4,ArrowDown:4})[e.key];
   if(!delta)return;
   e.preventDefault();e.stopPropagation();set(key,this.prefs[key]+delta);this.save();
  };
 }
 open(identity,view=defaultView,tile=viewSize[view]){
  this.prefs=preferences(identity,view,tile);
  const {body}=this.ui;
  for(const key of ['side','stack'])body.style.setProperty('--'+key,this.prefs[key]+'%');
  this.visible(this.prefs.visible);
  this.observer.observe(body);
  return this.prefs;
 }
 close(){
  this.observer.disconnect();
  this.ui.viewMenu.open=false;
 }
 save(){
  const {identity,side,stack,visible,view,tile}=this.prefs;
  try{localStorage.setItem('atlas-explorer-v1/'+identity,JSON.stringify({side,stack,visible,view,tile}));}catch{}
 }
 rememberView(view,tile){
  if(this.prefs.view===view&&this.prefs.tile===tile)return;
  this.prefs.view=view;this.prefs.tile=tile;
  this.save();
 }
 visible(on){
  const {treePane,splitResize,toggleTree}=this.ui;
  treePane.hidden=splitResize.hidden=!on;
  toggleTree.setAttribute('aria-expanded',String(on));
  toggleTree.title=toggleTree.dataset.tip=on?'Свернуть дерево':'Развернуть дерево';
  toggleTree.setAttribute('aria-label',toggleTree.title);
  if(this.prefs.visible!==on){this.prefs.visible=on;this.save();}
 }
}

// Static slots only. Folder names, selections and other user data are rendered by the owners.
export function sceneExplorer(mount,{tabs,search,tools,context='',tree='',gallery,footer,media=false}){
 const button=(key,glyph,label,extra='')=>ib(key,glyph,label,`data-ui="${key}" ${extra}`);
 mount.innerHTML=`<div class="scene-explorer">
  <div class="explorer-tabs"><div role="group" aria-label="Разделы каталога">${tabs}</div>
   ${button('close','close','Закрыть панель')}</div>
  <div data-ui="explorerHead" class="explorer-head">
   <div class="navigation" role="group" aria-label="История папок">
    ${button('navBack','back','Назад · Alt + ←','disabled')}
    ${button('navForward','forward','Вперёд · Alt + →','disabled')}
    ${button('navUp','up','На уровень выше · Alt + ↑','disabled')}
   </div>
   <div class="address-frame"><div data-ui="address" class="address" tabindex="0" aria-label="Путь к папке"></div><div class="address-fade"></div></div>
   ${media?'<button type="button" class="picker-only icon-button" data-ui="favorites" aria-pressed="false" title="Избранное" aria-label="Избранное">☆</button>':''}
   <details class="view-menu" data-ui="viewMenu"><summary title="Вид и размер миниатюр" aria-label="Вид и размер миниатюр"><span data-ui="viewIcon">${icon('grid')}</span></summary>
    <div class="menu-pop">
     <div class="caption">Вид миниатюр</div>
     <label>Размер миниатюр<input data-ui="tileSize" type="range" min="64" max="164" value="${viewSize[defaultView]}"></label>
     ${[['small','Мелкие'],['medium','Средние'],['large','Крупные'],['list','Список']].map(([id,name])=>
       `<button type="button" data-view="${id}">${icon('check')}${name}</button>`).join('')}
    </div>
   </details>
   ${button('more','more','Действия и настройки')}
   ${media?ib('pickerClose','close','Закрыть окно','data-ui="pickerClose"','picker-only'):''}
  </div>
  <div class="explorer-tools">
   <label class="search-box">${icon('search')}<input data-ui="query" type="search" autocomplete="off" placeholder="${search}" aria-label="${search}"></label>
   ${tools}
  </div>
  <div class="explorer-context">
   ${button('toggleTree','tree','Свернуть дерево','aria-expanded="true"')}
   <strong data-ui="treeTitle">Слои сцены</strong><small data-ui="targetName"></small>
   ${context}${button('help','info','Подсказки')}
  </div>
  <div class="explorer-body" data-ui="body">
   <div class="tree-pane" data-ui="treePane">${tree}</div>
   <div class="splitter" data-ui="splitResize" tabindex="0" role="separator" aria-label="Размер дерева"></div>
   <div class="${media?'media-pane':'gallery-pane'}" data-ui="mediaPane">${gallery}</div>
  </div>
  <div class="explorer-foot ${media?'media-foot':'footer'}" data-ui="footer">${footer}</div>
 </div>`;
 const ui=Object.fromEntries([...mount.querySelectorAll('[data-ui]')].map(n=>[n.dataset.ui,n]));
 const choices=ui.viewMenu.querySelectorAll('[data-view]');
 ui.showView=(view,tile)=>{
  const list=view==='list',active=list?'list':tileView(tile);
  ui.tileSize.value=tile;
  ui.gallery.style.setProperty('--tile',tile+'px');
  ui.viewIcon.innerHTML=icon(list?'list':'grid');
  for(const b of choices)b.setAttribute('aria-pressed',String(b.dataset.view===active));
 };
 if(media)for(const button of mount.querySelectorAll('button[data-tip]'))button.title=button.dataset.tip;
 ui.split=new ExplorerSplit(ui);
 return ui;
}
