import {FolderNavigation} from './folder-navigation.js';
import {libraryParent,libraryBasename} from './library-explorer.js';
import {btn,esc,icon} from './bestiary-layout.js';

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
 if(tab==='scene'){
  const count=node=>node.count=node.children.reduce((n,child)=>n+count(child),node.items.length);
  count(root);
 }
 return {nodes,root,items,labels};
}
export function searchCatalogue(tree,folder,query,ownerName,recursive=false){
 const needle=query.trim().toLocaleLowerCase('ru'),node=tree.nodes.get(folder)||tree.root;
 if(!needle&&!recursive)return {folders:node.children,items:node.items};
 if(!needle&&!node.children.length)return {folders:[],items:node.items};
 const scope=[];
 function visit(n){for(const e of n.items)scope.push(e);for(const child of n.children)visit(child);}
 if(recursive)visit(node);
 const items=(recursive?scope:tree.items).filter(e=>!needle||[e.name,e.description,e.folder,e.floorName,e.presetName,e.brushName,...e.templates||[],...Object.values(e.tags||{}),...(e.ownerIds||[]).map(ownerName)]
  .join(' ').toLocaleLowerCase('ru').includes(needle));
 return {folders:[],items:items.sort(compare)};
}
export class BestiaryExplorer {
 constructor(panel,ui){
  this.panel=panel;this.ui=ui;this.selection=new Set();this.states=new Map();
  this.navigation=new FolderNavigation(ui,this);
 }
 clearSelection(){this.selection.clear();this.anchor=null;}
 select(e,event){
  const key=rowKey(e),add=event.ctrlKey||event.metaKey;
  const items=this.panel.items;
  if(!add)this.selection.clear();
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
 setData(){
  const p=this.panel,key=p.tab==='scene'?'scene:'+p.o.context()+':'+p.grouping:p.tab;
  if(this.stateKey!==key){
   if(this.stateKey)this.states.set(this.stateKey,{folder:this.folder,history:this.history,index:this.index,expanded:this.expanded,collapsed:this.collapsed});
   if(this.states.size>32)this.states.delete(this.states.keys().next().value);
   Object.assign(this,this.states.get(key)||{history:[''],folder:'',index:0,expanded:new Set(),collapsed:new Set()});
   this.stateKey=key;this.clearSelection();
  }
  this.tree=catalogue(p.entries,p.data.directories||[],p.tab,{floors:p.o.floors(),byFloor:p.byFloor,flat:p.flat,grouping:p.grouping,ownerName:p.o.ownerName,owners:p.tab==='heroes'?p.o.owners():[]});
  if(p.tab==='scene'&&!this.folder&&this.history.length===1){
   const floor=encodeURIComponent(p.o.floor());
   if(this.tree.nodes.has(floor+'/tokens')){
    this.expanded.add(floor);this.expanded.add(floor+'/tokens');this.navigation.visit(floor+'/tokens');
   }
  }
  while(this.folder&&!this.tree.nodes.has(this.folder))this.folder=libraryParent(this.folder);
  this.render();
 }
 changeFolder(path,travel=false){
  if(!this.tree.nodes.has(path))return;
  if(this.panel.tab==='scene'&&this.panel.byFloor&&path)this.panel.o.setFloor(decodeURIComponent(path.split('/')[0]));
  this.navigation.visit(path,travel);
  for(let f=path;f;f=libraryParent(f)){this.expanded.add(f);this.collapsed.delete(f);}
  this.collapsed.delete('');
  this.clearSelection();this.panel.query='';
  this.panel.search.value='';this.render();this.panel.filter();
 }
 travel(delta){this.navigation.travel(delta,path=>this.tree.nodes.has(path));}
 render(){
  const collection=this.panel.tab==='collection';
  const branch=(n,depth)=>{
   const open=!this.collapsed.has(n.path)&&(!depth||this.expanded.has(n.path));
   const attrs='data-path="'+esc(n.path)+'"';
   const drop=collection||this.panel.tab==='heroes'?' data-drop-tab="'+this.panel.tab+'" data-dest="'+esc(n.path)+'"':'';
   return '<div class="tree-row '+(n.path===this.folder?'active':'')+'" style="--depth:'+Math.min(depth,5)+'" '+attrs+drop+'>'+
    (n.children.length?btn('expand',icon(open?'down':'right'),'tree-caret',attrs+' aria-expanded="'+open+'" data-tip="'+(open?'Свернуть':'Развернуть')+'"'):'<span style="width:16px;flex:none"></span>')+
    btn('folder',icon(n.kind==='floor'?'layers':n.kind==='tokens'?'people':n.kind==='owner'?'person':'folder')+'<span>'+esc(n.name)+'</span>'+(n.count!=null&&depth>1?'<small>'+n.count+'</small>':''),'tree-open',attrs+' data-tip="'+esc(n.name)+'"')+'</div>'+
    (open&&n.kind==='floor'&&this.panel.o.hasLayers()?btn('images',icon('image')+' Изображения ↗','quiet bc-images',attrs):'')+
    (open?n.children.map(c=>branch(c,depth+1)).join(''):'');
  };
  this.ui.tree.innerHTML=branch(this.tree.root,0)+(collection?btn('newFolder',icon('plus')+' Папка','quiet'):'');
  this.address();
 }
 address(){
  this.navigation.render(this.tree.root.name,path=>this.tree.labels.get(path));
  const el=this.ui.address;el.querySelector('.crumb-sep')?.remove();
  el.querySelectorAll('.crumb-sep').forEach(n=>n.textContent='›');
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
