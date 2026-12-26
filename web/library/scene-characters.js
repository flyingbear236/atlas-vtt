import {esc,icon} from './bestiary-layout.js';

const collator=new Intl.Collator('ru',{numeric:true});
const compare=(a,b)=>collator.compare(a.name||'',b.name||'');

// Floor membership comes from the live scene. Only grouping metadata needs
// the bestiary, which can be closed while the layer tree is in the media tab.
function groupCharacters(tokens,labels,mode,closed){
 const root={groups:new Map(),items:[]};
 const obsolete=new Set(closed);
 const preset=mode==='preset';
 for(const token of tokens){
  const info=labels?.get(token.id);
  const parts=preset?[info?.presetName||'Без шаблона']:mode==='collection'&&info?.folder?info.folder.split('/'):[];
  let parent=root,path='';
  for(const name of parts){
   path=preset?encodeURIComponent(name):path?path+'/'+name:name;
   if(!parent.groups.has(name)){
    parent.groups.set(name,{name,path,count:0,groups:new Map(),items:[]});
    obsolete.delete(path);
   }
   parent=parent.groups.get(name);parent.count++;
  }
  parent.items.push({id:token.id,name:token.name});
 }
 for(const path of obsolete)closed.delete(path);
 function sort(node){
  node.groups=[...node.groups.values()].sort(compare);
  node.items.sort(compare);
  for(const child of node.groups)sort(child);
 }
 sort(root);
 return root;
}

function characterRows(root,closed,depth=2){
 const level=Math.min(depth,6);
 const rows=[];
 for(const node of root.groups){
  const open=!closed.has(node.path),path=esc(node.path);
  rows.push(`<div class="tree-row" style="--depth:${level}" data-group="${path}">
   <button type="button" class="tree-caret" aria-expanded="${open}" aria-label="${open?'Свернуть':'Развернуть'}">${icon(open?'down':'right')}</button>
   <button type="button" class="tree-open" title="${esc(node.name)}" aria-expanded="${open}">${icon('folder')}<span>${esc(node.name)}</span><small>${node.count}</small></button></div>`);
  if(open)rows.push(characterRows(node,closed,depth+1));
 }
 for(const token of root.items){
  const name=esc(token.name||'Персонаж');
  rows.push(`<div class="tree-row tree-person-row" style="--depth:${level}"><button type="button" class="tree-open" data-token="${esc(token.id)}" title="${name}">${icon('person')}<span>${name}</span></button></div>`);
 }
 return rows.join('');
}

export class SceneCharacters {
 constructor(panel){this.panel=panel;this.revision=0;}
 cancelLoad(){
  this.controller?.abort();this.controller=null;
 }
 placementsChanged(){
  this.revision++;this.panel.o.layersChanged?.();
 }
 invalidate(){
  this.cancelLoad();this.labels=null;this.revision++;
 }
 accept(entries){
  this.cancelLoad();
  const p=this.panel,identity=p.o.identity(),scene=p.o.context();
  const labels=new Map();
  for(const e of entries){
   if(!e.tokens?.length&&!e.tokenId)continue;
   const info={folder:e.folder,presetName:e.presetName};
   if(e.tokens?.length)for(const token of e.tokens)labels.set(token.id,info);
   else labels.set(e.tokenId,info);
  }
  // Reopening the catalogue refreshes it even if the scene did not change.
  let changed=identity!==this.identity||scene!==this.scene||labels.size!==this.labels?.size;
  if(!changed)for(const [id,info] of labels){
   const old=this.labels.get(id);
   if(!old||old.folder!==info.folder||old.presetName!==info.presetName){changed=true;break;}
  }
  if(changed)this.revision++;
  this.identity=identity;this.scene=scene;this.labels=labels;
 }
 async load(){
  const p=this.panel;
  if(this.controller||p.opened)return;
  const controller=this.controller=new AbortController();
  const identity=this.identity,scene=this.scene;
  try{
   const data=await p.o.load(controller.signal);
   if(controller.signal.aborted||identity!==p.o.identity()||scene!==p.o.context()||!p.o.allowed())return;
   this.controller=null;this.accept(data.entries);this.render();
  }catch(error){
   if(!controller.signal.aborted){
    p.o.toast(error.message);this.render(true);
   }
  }finally{if(this.controller===controller)this.controller=null;}
 }
 render(loadFailed=false){
  const p=this.panel,layers=p.o.layerTree();
  if(!layers||layers.section!=='layers'||!p.o.allowed())return;
  const identity=p.o.identity(),scene=p.o.context();
  if(identity!==this.identity||scene!==this.scene){
   this.invalidate();this.identity=identity;this.scene=scene;
  }
  const fallback=loadFailed&&!this.labels&&!p.flat;
  const mode=p.flat||fallback?'flat':p.grouping;
  const version=this.revision+'/'+mode;
  const catalog=p.o.tokens(),floors=new Map();
  for(const row of layers.elements.tree.querySelectorAll('.tree-layer-tokens > .tree-layer-row')){
   if(row.renderVersion===version)continue;
   const {floorId,layerId}=row.dataset;
   const closed=layers.expandedTokens.get(layerId);
   const list=closed?row.nextElementSibling:null;
   floors.set(floorId,{row,closed,list,count:0,tokens:list?[]:null});
  }
  if(!floors.size)return;
  for(const id in catalog){
   const token=catalog[id],floor=floors.get(token.floorId);
   if(floor){floor.count++;floor.tokens?.push(token);}
  }
  for(const [floorId,{row,list,closed,count,tokens}] of floors){
   const counter=row.querySelector('.tree-token-count');
   if(counter.textContent!==String(count))counter.textContent=count;
   if(!list){row.renderVersion=version;continue;}
   if(count&&mode!=='flat'&&!this.labels){
    if(!list.childElementCount)list.textContent='Загрузка…';
    this.load();continue;
   }
   row.renderVersion=version;
   const root=groupCharacters(tokens,this.labels,mode,fallback?new Set():closed);
   const draw=()=>{list.innerHTML=characterRows(root,closed);};
   draw();
   list.onclick=event=>{
    const button=event.target.closest('button');
    if(!button)return;
    event.stopPropagation();
    if(button.dataset.token)return layers.openTokens(floorId,button.dataset.token);
    const path=button.closest('[data-group]').dataset.group;
    if(closed.has(path)){
     for(const key of closed)if(key===path||key.startsWith(path+'/'))closed.delete(key);
    }else closed.add(path);
    draw();
    if(p.explorer.layers&&p.loaded&&button.classList.contains('tree-open')){
     const prefix=p.byFloor?encodeURIComponent(floorId)+'/tokens/':'';
     p.explorer.changeFolder(prefix+path);
    }
   };
  }
 }
}
