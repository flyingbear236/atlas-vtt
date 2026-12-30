import {FolderNavigation} from './folder-navigation.js';
import {libraryParent,libraryBasename} from './library-explorer.js';
import {btn,esc,icon} from './bestiary-layout.js';
import {SceneCharacters} from './scene-characters.js';

export const entryKey=e=>e.key||(e.brush?'b:':e.preset?'p:':'c:')+e.id;
export const rowKey=e=>e.rowKey||entryKey(e);
export const BESTIARY_TABS=[['scene','Персонажи'],['collection','Коллекция']];
export const canPlaceSaved=e=>!!(e.persistent||e.preset);
export const saveBeforeRepeating='Чтобы разместить повторно, сохраните в кампании';
export function modeFor(e,ctrl=false){
 const copy=!canPlaceSaved(e)||e.mode!=='link';
 return copy!==ctrl?'copy':'link';
}
export function placementOps(entries,ctrl=false,forced=null,count=1){
 if(entries.some(e=>e.brush))return null;
 const unique=new Map(entries.map(e=>[entryKey(e),e]));
 const ops=[];
 for(const [key,e] of unique){
  const copy=(forced||modeFor(e,ctrl))==='copy';
  if(!copy&&!canPlaceSaved(e))return null;
  ops.push({key,copy,count});
 }
 return ops;
}
const compare=(a,b)=>Number(!!b.brush)-Number(!!a.brush)||a.name.localeCompare(b.name,'ru')||rowKey(a).localeCompare(rowKey(b));
export function catalogue(entries,dirs,tab,{floors={},byFloor=true,flat=false,grouping,ownerName=id=>id,owners=[]}={}){
 const split=byFloor&&(grouping||Object.keys(floors).length>1);
 const nodes=new Map(),items=[],labels=new Map();
 function add(path,name,kind='folder'){
  if(nodes.has(path))return nodes.get(path);
  const node={path,name:name||libraryBasename(path),kind,children:[],items:[]};
  nodes.set(path,node);
  if(path)add(libraryParent(path)).children.push(node);
  return node;
 }
 const root=add('',tab==='heroes'?'Игроки':BESTIARY_TABS.find(([id])=>id===tab)[1]);
 if(tab==='scene'&&grouping&&split&&!flat)for(const [id,floor] of Object.entries(floors)){
  const key=encodeURIComponent(id);
  add(key,floor.name||id,'floor');
  add(key+'/tokens','Токены','tokens');
 }
 if(tab==='collection')for(const dir of dirs)add(dir.slice(2));
 if(tab==='heroes')for(const owner of owners)add(encodeURIComponent(owner.id),owner.name,'owner');
 function include(e,path){items.push(e);add(path).items.push(e);}
 for(const e of entries){
  if(tab==='collection'){
   if(e.persistent||e.preset||e.brush)include(e,e.folder||'');
  }else if(tab==='scene'){
   for(const t of e.tokens||(e.tokenId?[{id:e.tokenId,floor:e.floorId}]:[])){
    const group=grouping==='preset'?e.presetName||'Без шаблона':'';
    let path=flat?'':group?encodeURIComponent(group):e.folder||'';
    const floorName=floors[t.floor]?.name||t.floor||'';
    if(!flat&&split){
     let key=encodeURIComponent(t.floor);
     add(key,floorName,'floor');
     if(grouping){key+='/tokens';add(key,'Токены','tokens');}
     path=path?key+'/'+path:key;
    }
    if(group&&!flat)add(path,group);
    include({...e,tokenId:t.id,floorId:t.floor,floorName,rowKey:'t:'+t.id},path);
   }
  }else{
   for(const id of e.ownerIds||[]){
    const key=encodeURIComponent(id);
    add(key,ownerName(id),'owner').items.push(e);
   }
   if(e.ownerIds?.length)items.push(e);
  }
 }
 for(const node of nodes.values()){
  labels.set(node.path,node.name);
  node.children.sort((a,b)=>a.name.localeCompare(b.name,'ru',{numeric:true}));
  node.items.sort(compare);
 }
 const count=node=>node.count=node.children.reduce((n,child)=>n+count(child),node.items.length);
 count(root);
 if(tab==='heroes')root.count=items.length;
 return {nodes,root,items,labels};
}
export function searchCatalogue(tree,folder,query,ownerName,recursive=false,order=compare,kind=''){
 const needle=query.trim().toLocaleLowerCase('ru'),node=tree.nodes.get(folder)||tree.root;
 const matchesKind=e=>kind===(e.brush?'brush':e.preset?'template':'character');
 if(!needle&&(!recursive||!node.children.length)){
  const items=kind?node.items.filter(matchesKind):node.items;
  return {folders:recursive?[]:node.children,items:order===compare?items:[...items].sort(order)};
 }
 const scope=[];
 function visit(n){for(const e of n.items)scope.push(e);for(const child of n.children)visit(child);}
 // The root index contains each player character only once, even with multiple owners.
 const nested=recursive&&node!==tree.root;
 if(nested)visit(node);
 const items=(nested?scope:tree.items).filter(e=>(!kind||matchesKind(e))&&(!needle||[e.name,e.description,e.folder,e.floorName,e.presetName,e.brushName,...e.templates||[],...Object.values(e.tags||{}),...(e.ownerIds||[]).map(ownerName)]
  .join(' ').toLocaleLowerCase('ru').includes(needle)));
 return {folders:[],items:items.sort(order)};
}
export class BestiaryExplorer {
 constructor(panel,ui){
  this.panel=panel;this.ui=ui;this.selection=new Set();this.states=new Map();
  this.characters=new SceneCharacters(panel);
  this.navigation=new FolderNavigation(ui,this);
 }
 clearSelection(){this.selection.clear();this.anchor=null;this.tokenSelection=false;}
 scroller(){return this.layers?.elements.tree||this.ui.tree;}
 select(e,event){
  const key=rowKey(e),add=event.ctrlKey||event.metaKey;
  const items=this.panel.items;
  if(!add){this.selection.clear();this.tokenSelection=false;}
  const i=event.shiftKey?items.findIndex(item=>rowKey(item)===this.anchor):-1;
  const j=i<0?-1:items.findIndex(item=>rowKey(item)===key);
  const range=i>=0&&j>=0;
  const picked=range?items.slice(Math.min(i,j),Math.max(i,j)+1):[e];
  const remove=!range&&add&&this.selection.has(key);
  // A scene has one row per token. Only group rows in the current folder/search.
  const linked=this.panel.tab==='scene'?new Set(picked.map(entryKey)):null;
  for(const item of linked?items:picked){
   if(linked&&!linked.has(entryKey(item)))continue;
   if(remove)this.selection.delete(rowKey(item));else this.selection.add(rowKey(item));
  }
  if(!range)this.anchor=key;
  this.panel.syncSelection();
 }
 setData(tokenFloor){
  const p=this.panel,key=p.tab==='scene'?['scene',p.o.context(),p.grouping,!!p.byFloor,!!p.flat].join(':'):p.tab;
  if(this.stateKey!==key){
   if(this.stateKey)this.states.set(this.stateKey,{
    folder:this.folder,history:this.history,index:this.index,expanded:this.expanded,collapsed:this.collapsed,
    selection:this.selection,anchor:this.anchor,tokenSelection:this.tokenSelection,query:p.query,sort:p.sort,
    scroll:p.savedScroll??p.scroll?.scrollTop,treeScroll:p.savedTreeScroll??this.scroller().scrollTop
   });
   const saved=this.states.get(key);
   this.states.delete(key);
   if(this.states.size>32)this.states.delete(this.states.keys().next().value);
   this.folder=saved?.folder||'';this.history=saved?.history||[''];this.index=saved?.index||0;
   this.expanded=saved?.expanded||new Set();this.collapsed=saved?.collapsed||new Set();
   this.selection=saved?.selection||new Set();this.anchor=saved?.anchor;this.tokenSelection=!!saved?.tokenSelection;
   p.query=saved?.query||'';p.sort=saved?.sort||'name';
   if(p.search)p.search.value=p.query;
   p.savedScroll=saved?.scroll||0;
   if(!this.layers||p.tab!=='scene')p.savedTreeScroll=saved?.treeScroll||0;
   this.stateKey=key;
  }
  this.tree=catalogue(p.entries,p.data.directories||[],p.tab,{floors:p.o.floors(),byFloor:p.byFloor,flat:p.flat,grouping:p.grouping,ownerName:p.o.ownerName,owners:p.tab==='heroes'?p.o.owners():[]});
  if(p.tab==='scene'&&(tokenFloor||!this.folder&&this.history.length===1)){
   const path=tokenFloor&&(!p.byFloor||p.flat)?'':encodeURIComponent(tokenFloor||p.o.floor())+'/tokens';
   if(this.tree.nodes.has(path)){
    if(tokenFloor){this.clearSelection();p.query=p.search.value='';p.savedScroll=0;if(!this.layers)p.savedTreeScroll=0;}
    this.visitFolder(path);
   }
  }
  while(this.folder&&!this.tree.nodes.has(this.folder))this.folder=libraryParent(this.folder);
  this.render();
 }
 visitFolder(path,travel=false){
  this.navigation.visit(path,travel);
  for(let f=path;f;f=libraryParent(f)){this.expanded.add(f);this.collapsed.delete(f);}
  this.collapsed.delete('');
 }
 changeFolder(path,travel=false,activateFloor=true){
  if(!this.tree.nodes.has(path))return;
  if(activateFloor&&this.panel.tab==='scene'&&this.panel.byFloor&&path)this.panel.o.setFloor(decodeURIComponent(path.split('/')[0]));
  this.visitFolder(path,travel);
  this.clearSelection();this.panel.query='';
  this.panel.search.value='';this.render();this.panel.filter();
 }
 travel(delta){
  if(this.panel.tab==='heroes'&&delta<0&&!this.index)return this.panel.leavePlayers();
  this.navigation.travel(delta,path=>this.tree.nodes.has(path));
 }
 render(){
  const p=this.panel,collection=p.tab==='collection';
  const branch=(n,depth)=>{
   const open=!this.collapsed.has(n.path)&&(!depth||this.expanded.has(n.path));
   const attrs='data-path="'+esc(n.path)+'"';
   const drop=collection||this.panel.tab==='heroes'?' data-drop-tab="'+this.panel.tab+'" data-dest="'+esc(n.path)+'"':'';
   return '<div class="tree-row '+(n.path===this.folder?'active':'')+'" style="--depth:'+Math.min(depth,5)+'" '+attrs+drop+'>'+
    (n.children.length?btn('expand',icon(open?'down':'right'),'tree-caret',attrs+' aria-expanded="'+open+'" data-tip="'+(open?'Свернуть':'Развернуть')+'"'):'<span style="width:16px;flex:none"></span>')+
    btn('folder',icon(n.kind==='floor'?'layers':n.kind==='tokens'?'people':n.kind==='owner'||p.tab==='heroes'?'person':'folder')+'<span>'+esc(n.name)+'</span><small>'+n.count+'</small>','tree-open',attrs+' data-tip="'+esc(n.name)+'"')+
    (collection&&n.path?btn('folderMenu',icon('more'),'icon small',attrs+' aria-label="Действия с папкой"'):'')+'</div>'+
    (open?n.children.map(c=>branch(c,depth+1)).join(''):'')+
    (open&&n.kind==='floor'?this.panel.o.imageLayers(decodeURIComponent(n.path)).map(l=>
     '<div class="tree-row" style="--depth:2">'+btn('images',icon('image')+'<span>'+esc(l.name)+'</span>','tree-open',
      attrs+' data-layer="'+esc(l.id)+'" data-tip="Открыть в сцене · '+esc(l.name)+'"')+'</div>').join(''):'');
  };
  // In build mode the real layer tree moves between the two panels. Only
  // the character branch comes from the catalogue. Keep game mode separate.
  this.attachLayers();
  if(!this.layers){
   this.ui.tree.innerHTML=branch(this.tree.root,0);
  }
  this.address();
 }
 attachLayers(){
  const layers=this.panel.tab==='scene'&&this.panel.o.layerTree?.();
  if(!layers)this.releaseLayers();
  this.ui.tree.hidden=!!layers;
  if(!layers)return;
  if(this.layers!==layers)this.panel.savedTreeScroll=layers.layerScroll;
  this.layers=layers;
  this.panel.o.attachLayers(this.ui.treePane);
  this.characters.render();
 }
 releaseLayers(){
  if(!this.layers)return;
  const tree=this.layers.elements.tree;
  this.layers.closeMenu();this.layers.cancelDrag();
  if(tree.parentElement===this.ui.treePane){
   if(!this.ui.treePane.hidden)this.layers.layerScroll=tree.scrollTop;
   else if(this.panel.tab==='scene'&&this.panel.savedTreeScroll!=null)this.layers.layerScroll=this.panel.savedTreeScroll;
   this.panel.o.detachLayers(tree);
  }
  this.layers=null;
 }
 openTokens(floor,token){
  const p=this.panel;
  if(!p.loaded){p.treeTarget={floor,token};return;}
  const path=p.byFloor&&!p.flat?encodeURIComponent(floor)+'/tokens':'';
  p.showKeys('scene',path,['t:'+token]);
 }
 address(){
  this.navigation.render(this.panel.tab==='scene'?'На сцене':this.tree.root.name,path=>this.tree.labels.get(path));
  if(this.panel.tab==='heroes')this.ui.navBack.disabled=false;
  const el=this.ui.address;
  for(const b of el.querySelectorAll('button')){
   b.dataset.tip=b.title;b.removeAttribute('title');
   if(this.panel.tab==='collection'||this.panel.tab==='heroes'){
    b.dataset.dropTab=this.panel.tab;b.dataset.dest=b.dataset.folderDest;
   }
  }
  if(this.panel.query.trim())el.insertAdjacentHTML('beforeend','<span class="crumb-sep">› Поиск</span>');
  el.scrollLeft=el.scrollWidth;
 }
 toggle(path){
  if(!this.collapsed.has(path)&&(!path||this.expanded.has(path)))this.collapsed.add(path);
  else {this.collapsed.delete(path);this.expanded.add(path);}
  this.render();
 }
}
