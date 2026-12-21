import {FolderNavigation} from './folder-navigation.js';
import {libraryParent,libraryBasename} from './library-explorer.js';
import {folderArt,icon} from './media-layout.js';

const make=(tag,cls,text='')=>{const el=document.createElement(tag);el.className=cls;el.textContent=text;return el;};
function control(title,svg,run){
 const b=make('button','subtle');b.type='button';b.title=title;b.setAttribute('aria-label',title);
 b.innerHTML=icon(svg,16);b.onclick=run;return b;
}
const join=(p,name)=>p?p+'/'+name:name;
const roots={away:'Сохранённые',presets:'Каталог',heroes:'Игроки'};
const collator=new Intl.Collator('ru',{numeric:true});
export function bestiaryDirectories(entries,explicit,tab){
 const dirs=new Set(),owners=tab==='heroes',prefix=tab==='presets'?'p:':'c:';
 const add=p=>{while(p&&!dirs.has(p)){dirs.add(p);p=libraryParent(p);}};
 if(!owners)for(const path of explicit)if(path.startsWith(prefix))add(path.slice(2));
 for(const item of entries){
  if(owners){for(const id of item.ownerIds||[])add(id);}
  else if(tab==='presets'?item.preset:!item.preset&&item.persistent)add(item.folder);
 }
 return dirs;
}
export class BestiaryExplorer{
 constructor(panel,tools){
  this.panel=panel;this.clear();
  const bar=this.bar=make('div','be-path'),body=make('div','be-body');
  this.tree=make('nav','be-tree');this.tree.setAttribute('aria-label','Папки бестиария');
  this.treeButton=control('Дерево папок','list',()=>{panel.view().collapsed=!panel.view().collapsed;this.renderTree();panel.save();});
  const address=make('div','be-address'),navBack=control('Назад','back'),navForward=control('Вперёд','forward'),navUp=control('На уровень выше','up');
  this.nav=new FolderNavigation({address,navBack,navForward,navUp},this);
  this.newFolder=control('Создать папку','folderAdd',()=>this.editFolder('create'));
  this.viewButton=control('Размер значков','tiles',()=>{panel.view().large=!panel.view().large;panel.resetFilter();});
  this.menu=make('details','be-actions');
  const more=make('summary','','•••');more.title='Действия с папкой';more.setAttribute('aria-label',more.title);
  const popup=make('div','be-menu');
  for(const [op,title] of [['rename','Переименовать папку'],['delete','Удалить папку']]){
   const b=make('button','subtle',title);b.type='button';b.onclick=()=>{this.menu.open=false;this.editFolder(op);};popup.append(b);
  }
  this.menu.append(more,popup);
  this.menu.onfocusout=e=>{if(!this.menu.contains(e.relatedTarget))this.menu.open=false;};
  bar.append(this.treeButton,navBack,navForward,navUp,address,this.newFolder,this.menu);
  tools.append(this.viewButton);
  panel.scroll.before(bar,body);body.append(this.tree,panel.scroll);
  this.destination=make('button','subtle be-move');this.destination.type='button';
  this.destination.onclick=()=>this.move(this.folder);
  this.deselect=control('Снять выделение','close',()=>this.clearSelection());
  this.batch=make('div','be-batch');bar.hidden=this.viewButton.hidden=this.tree.hidden=this.batch.hidden=true;this.batch.append(this.destination,this.deselect);body.before(this.batch);
  for(const root of [bar,body]){
   root.addEventListener('dragover',e=>{
    const dest=e.target.closest('[data-folder-dest]');
    if(!this.writable||!panel.dragKey||!dest)return;
    e.preventDefault();e.dataTransfer.dropEffect='move';dest.classList.add('be-drop');
   });
   root.addEventListener('dragleave',e=>e.target.closest('[data-folder-dest]')?.classList.remove('be-drop'));
   root.addEventListener('drop',e=>{
    const dest=e.target.closest('[data-folder-dest]');
    if(!this.writable||!panel.dragKey||!dest)return;
    e.preventDefault();dest.classList.remove('be-drop');
    const key=panel.dragKey;panel.dragKey='';
    this.move(dest.dataset.folderDest,this.selection.has(key)?this.selection:[key]);
   });
  }
  panel.mount.addEventListener('keydown',e=>{
   if(!this.enabled||e.target.closest('input,textarea,select'))return;
   if(e.altKey&&['ArrowLeft','ArrowRight','ArrowUp'].includes(e.key)){
    e.preventDefault();if(e.key==='ArrowUp')navUp.click();else this.travel(e.key==='ArrowLeft'?-1:1);
   }else if(this.writable&&(e.ctrlKey||e.metaKey)&&e.code==='KeyA'){
    e.preventDefault();e.stopPropagation();
    for(const entry of panel.items)if(!entry.directory)this.selection.add(this.key(entry));
    this.syncSelection();
   }
  });
 }
 clear(){
  this.views={};this.selection=new Set();this.expanded=new Set();this.tab='';this.anchor='';
  this.dirs=new Set();this.children=new Map();this.renderedFolder=null;
  if(this.bar)this.bar.hidden=this.viewButton.hidden=this.tree.hidden=this.batch.hidden=true;
 }
 get enabled(){return this.panel.tab!=='scene';}
 get writable(){return this.panel.tab==='presets'||this.panel.tab==='away';}
 key(entry){return (entry.preset?'p:':'c:')+entry.id;}
 label(path){return this.tab==='heroes'?this.panel.o.ownerName(path):libraryBasename(path);}
 travel(delta){this.nav.travel(delta,p=>this.dirs.has(p));}
 changeFolder(path,travel=false){
  if(path&&!this.dirs.has(path))return;
  this.nav.visit(path,travel);
  Object.assign(this.panel.view(),{folder:path,query:'',fav:false});
  this.panel.resetFilter();
 }
 setData(data){
  this.data=data;this.rebuild=true;
  for(const key of this.selection)if(!this.panel.byKey.has(key))this.selection.delete(key);
 }
 filter(items){
  const panel=this.panel,view=panel.view();
  if(this.tab!==panel.tab){
   if(this.tab)this.views[this.tab]={history:this.history,index:this.index,expanded:this.expanded};
   this.tab=panel.tab;this.selection.clear();this.anchor='';this.rebuild=true;
   this.folder=view.folder||'';
   Object.assign(this,this.views[this.tab]||{history:[this.folder],index:0,expanded:new Set()});
  }
  this.menu.open=false;this.bar.hidden=!this.enabled;
  this.viewButton.hidden=!this.enabled;
  this.syncSelection();
  if(!this.enabled){this.tree.hidden=true;return items;}
  if(this.rebuild){
   this.dirs=bestiaryDirectories(panel.entries,this.data?.directories||[],this.tab);
   this.children=new Map();
   for(const p of this.dirs){
    const parent=libraryParent(p);
    if(!this.children.has(parent))this.children.set(parent,[]);
    this.children.get(parent).push(p);
   }
   for(const list of this.children.values())list.sort((a,b)=>collator.compare(this.label(a),this.label(b)));
   for(const p of this.expanded)if(!this.dirs.has(p))this.expanded.delete(p);
   this.renderedFolder=null;this.rebuild=false;
  }
  while(this.folder&&!this.dirs.has(this.folder))this.folder=libraryParent(this.folder);
  this.history[this.index]=view.folder=this.folder;
  this.nav.render(roots[this.tab],path=>this.label(path));
  this.menu.hidden=!this.writable||!this.folder;this.newFolder.hidden=!this.writable;
  this.viewButton.setAttribute('aria-pressed',String(!!view.large));
  this.viewButton.title=view.large?'Мелкие значки':'Крупные значки';
  if(this.renderedFolder!==this.folder){
   for(let p=libraryParent(this.folder);p;p=libraryParent(p))this.expanded.add(p);
   this.renderTree();
  }
  if(view.query.trim()||view.fav)return items;
  const dirs=(this.children.get(this.folder)||[]).map(path=>({directory:true,path,name:this.label(path)}));
  return dirs.concat(items.filter(item=>this.tab==='heroes'?item.ownerIds.includes(this.folder):(item.folder||'')===this.folder));
 }
 renderTree(){
  const view=this.panel.view();
  this.tree.hidden=!!view.collapsed;
  this.treeButton.setAttribute('aria-pressed',String(!view.collapsed));
  if(this.tree.hidden)return;
  this.renderedFolder=this.folder;
  const fragment=document.createDocumentFragment();
  const visit=(path,level)=>{
   const row=make('div','be-dir'),kids=this.children.get(path);
   row.style.paddingLeft=level*11+'px';
   const expanded=!path||this.expanded.has(path);
   const toggle=make('button','be-expand',expanded?'⌄':'›');toggle.type='button';toggle.disabled=!kids||!path;
   toggle.title=expanded?'Свернуть':'Раскрыть';
   toggle.onclick=()=>{if(expanded)this.expanded.delete(path);else this.expanded.add(path);this.renderTree();};
   const b=make('button','be-name',path?this.label(path):roots[this.tab]);b.type='button';b.title=b.textContent;
   b.onclick=()=>{this.expanded.add(path);this.renderedFolder=null;this.changeFolder(path);};
   if(this.folder===path)b.setAttribute('aria-current','location');
   row.dataset.folderDest=path;row.append(toggle,b);fragment.append(row);
   if(expanded)for(const p of kids||[])visit(p,level+1);
  };
  visit('',0);this.tree.replaceChildren(fragment);
 }
 directoryCard(item){
  const b=make('button','bestiary-card be-folder');b.type='button';b.dataset.folderDest=item.path;
  const art=make('span','bestiary-art');art.innerHTML=folderArt;
  b.append(art,make('span','bestiary-name',item.name));b.title=item.name;
  b.onclick=()=>this.changeFolder(item.path);return b;
 }
 clearSelection(){this.selection.clear();this.anchor='';this.syncSelection();}
 syncSelection(){
  this.batch.hidden=!this.writable||!this.selection.size;
  if(!this.batch.hidden)this.destination.textContent='Переместить сюда · '+this.selection.size;
  for(const [k,card] of this.panel.cards)this.mark(k,card);
 }
 mark(key,card){
  const selected=this.selection.has(key);card.classList.toggle('be-selected',selected);
  card.querySelector('.be-check')?.setAttribute('aria-pressed',String(selected));
 }
 select(key,range){
  if(range&&this.anchor){
   const keys=this.panel.items.filter(e=>!e.directory).map(e=>this.key(e)),a=keys.indexOf(this.anchor),b=keys.indexOf(key);
   if(a>=0&&b>=0)for(const k of keys.slice(Math.min(a,b),Math.max(a,b)+1))this.selection.add(k);
   else this.selection.add(key);
  }else if(this.selection.has(key))this.selection.delete(key);else this.selection.add(key);
  this.anchor=key;this.syncSelection();
 }
 decorate(card,art,key){
  if(!this.writable)return;
  const check=make('button','be-check','✓');check.type='button';check.title='Выделить · Shift для диапазона';check.setAttribute('aria-label','Выделить');
  check.onclick=e=>{e.stopPropagation();this.select(key,e.shiftKey);};
  art.append(check);this.mark(key,card);
 }
 move(target,selection=this.selection){
  const ids=[...selection].map(key=>key.slice(2));
  if(ids.length)this.run({operation:'move',target,ids});
 }
 editFolder(operation){
  const path=this.folder;
  if(operation==='delete'){
   if(confirm('Удалить папку «'+path+'» со всеми вложенными папками? Карточки останутся в корне.'))this.run({operation,path},'');
   return;
  }
  const name=prompt(operation==='create'?'Название папки':'Новое название папки',operation==='create'?'':libraryBasename(path))?.trim();
  if(!name||name.includes('/'))return;
  const target=join(operation==='create'?path:libraryParent(path),name);
  if(target!==path)this.run({operation,path,target},target);
 }
 async run(command,goTo){
  const p=this.panel,tab=this.tab,context=p.o.context();
  if(this.busy||!this.data||!p.opened||!this.writable||!p.o.allowed())return;
  this.busy=true;
  try{
   await p.o.organize({...command,tab,sceneId:context,revision:this.data.revision,registry:this.data.registry});
   if(!p.opened||p.o.context()!==context)return;
   if(this.tab===tab){
    this.clearSelection();
    if(goTo!=null){this.nav.visit(goTo);Object.assign(p.view(),{query:'',fav:false,scroll:0,folder:goTo});p.save();}
   }
   p.changed();
  }catch(e){p.o.toast(e.message);p.changed();}
  finally{this.busy=false;}
 }
}
