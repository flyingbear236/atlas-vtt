import {FolderNavigation} from './folder-navigation.js';
import {libraryParent,libraryBasename} from './library-explorer.js';
import {btn,esc,icon} from './bestiary-layout.js';

export const entryKey=e=>e.key||(e.preset?'p:':'c:')+e.id;
export const rowKey=e=>e.rowKey||entryKey(e);
export const BESTIARY_TABS=[['scene','На сцене'],['collection','Коллекция'],['heroes','Игроки']];
export const canPlaceSaved=e=>!!(e.persistent||e.preset);
export const saveBeforeRepeating='Чтобы разместить повторно, сохраните в кампании';
export function modeFor(e,ctrl=false){
 const copy=!canPlaceSaved(e)||e.mode!=='link';
 return copy!==ctrl?'copy':'link';
}
export function placementOps(entries,ctrl=false,forced=null,count=1){
 const unique=new Map(entries.map(e=>[entryKey(e),e]));
 const ops=[];
 for(const [key,e] of unique){
  const copy=(forced||modeFor(e,ctrl))==='copy';
  if(!copy&&!canPlaceSaved(e))return null;
  ops.push({key,copy,count});
 }
 return ops;
}
const compare=(a,b)=>a.name.localeCompare(b.name,'ru')||rowKey(a).localeCompare(rowKey(b));
export function catalogue(entries,dirs,tab,{floors={},byFloor=true,flat=false,ownerName=id=>id,owners=[]}={}){
 const split=byFloor&&Object.keys(floors).length>1;
 const nodes=new Map(),items=[],labels=new Map();
 function add(path,name,kind='folder'){
  if(nodes.has(path))return nodes.get(path);
  const node={path,name:name||libraryBasename(path),kind,children:[],items:[]};
  nodes.set(path,node);
  if(path)add(libraryParent(path)).children.push(node);
  return node;
 }
 const root=add('',BESTIARY_TABS.find(([id])=>id===tab)[1]);
 if(tab==='collection')for(const dir of dirs)add(dir.slice(2));
 if(tab==='heroes')for(const owner of owners)add(encodeURIComponent(owner.id),owner.name,'owner');
 function include(e,path){items.push(e);add(path).items.push(e);}
 for(const e of entries){
  if(tab==='collection'){
   if(e.persistent||e.preset)include(e,e.folder||'');
  }else if(tab==='scene'){
   for(const t of e.tokens||(e.tokenId?[{id:e.tokenId,floor:e.floorId}]:[])){
    let path=flat?'':e.folder||'';
    const floorName=floors[t.floor]?.name||t.floor||'';
    if(!flat&&split){
     const key=encodeURIComponent(t.floor);
     add(key,floorName,'floor');
     path=path?key+'/'+path:key;
    }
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
  node.children.sort((a,b)=>(a.kind==='floor'?-1:1)*a.name.localeCompare(b.name,'ru',{numeric:true}));
  node.items.sort(compare);
 }
 return {nodes,root,items,labels};
}
export function searchCatalogue(tree,folder,query,ownerName){
 const needle=query.trim().toLocaleLowerCase('ru'),node=tree.nodes.get(folder)||tree.root;
 if(!needle)return {folders:node.children,items:node.items};
 const items=tree.items.filter(e=>[e.name,e.description,e.folder,e.floorName,...(e.ownerIds||[]).map(ownerName)]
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
  const p=this.panel,key=p.tab==='scene'?'scene:'+p.o.context():p.tab;
  if(this.stateKey!==key){
   if(this.stateKey)this.states.set(this.stateKey,{folder:this.folder,history:this.history,index:this.index,expanded:this.expanded,collapsed:this.collapsed});
   if(this.states.size>32)this.states.delete(this.states.keys().next().value);
   Object.assign(this,this.states.get(key)||{history:[''],folder:'',index:0,expanded:new Set(),collapsed:new Set()});
   this.stateKey=key;this.clearSelection();
  }
  this.tree=catalogue(p.entries,p.data.directories||[],p.tab,{floors:p.o.floors(),byFloor:p.byFloor,flat:p.flat,ownerName:p.o.ownerName,owners:p.tab==='heroes'?p.o.owners():[]});
  while(this.folder&&!this.tree.nodes.has(this.folder))this.folder=libraryParent(this.folder);
  this.render();
 }
 changeFolder(path,travel=false){
  if(!this.tree.nodes.has(path))return;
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
    btn('folder',icon(n.kind==='floor'?'layers':n.kind==='owner'?'person':'folder')+'<span>'+esc(n.name)+'</span>','tree-open',attrs+' data-tip="'+esc(n.name)+'"')+'</div>'+
    (open?n.children.map(c=>branch(c,depth+1)).join(''):'');
  };
  this.ui.tree.innerHTML=branch(this.tree.root,0);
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
