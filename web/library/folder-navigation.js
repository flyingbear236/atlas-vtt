import {libraryParent} from './library-explorer.js';

// Each catalogue owns its history, including when a modal temporarily takes
// over the media library. The address and traversal rules are shared.
export class FolderNavigation {
 constructor(ui,owner){
  this.ui=ui;this.owner=owner;
  ui.navBack.onclick=()=>owner.travel(-1);ui.navForward.onclick=()=>owner.travel(1);
  ui.navUp.onclick=()=>owner.changeFolder(libraryParent(owner.folder));
  const address=ui.address;
  address.onscroll=()=>address.parentElement.classList.toggle('has-left',address.scrollLeft>0);
  address.onwheel=e=>{
   if(address.scrollWidth<=address.clientWidth)return;
   e.preventDefault();e.stopPropagation();
   address.scrollLeft+=(Math.abs(e.deltaX)>Math.abs(e.deltaY)?e.deltaX:e.deltaY)*(e.deltaMode===1?16:e.deltaMode===2?address.clientWidth:1);
   if(owner.pointer?.active)owner.dragAt(owner.pointer);
  };
  new ResizeObserver(()=>{if(!owner.pointer?.active)address.scrollLeft=address.scrollWidth;}).observe(address);
 }
 travel(delta,exists){
  const o=this.owner;
  for(let i=o.index+delta;i>=0&&i<o.history.length;i+=delta){
   const path=o.history[i];if(path&&!exists(path))continue;
   o.index=i;o.changeFolder(path,true);return;
  }
 }
 visit(path,travel){
  const o=this.owner;
  if(path!==o.folder&&!travel){
   o.history.splice(o.index+1);o.history.push(path);
   if(o.history.length>100)o.history.shift();o.index=o.history.length-1;
  }
  o.folder=path;
 }
 render(root,label=(_,name)=>name,fav=false,virtualRoot=false){
  const u=this.ui,o=this.owner,segments=virtualRoot?[]:o.folder.split('/').filter(Boolean);
  u.address.replaceChildren();
  for(const [i,name] of [root,...segments].entries()){
   const p=segments.slice(0,i).join('/'),b=document.createElement('button');
   b.type='button';b.textContent=i?label(p,name):root;b.title=b.textContent;
   b.onclick=()=>o.changeFolder(virtualRoot?o.folder:p);
   if(!virtualRoot&&(!fav||!p))b.dataset.folderDest=p;
   if(i===segments.length){b.classList.add('current');b.setAttribute('aria-current','location');}
   if(i){
    const sep=document.createElement('span');sep.className='crumb-sep';sep.textContent='›';
    u.address.append(sep);
   }
   u.address.append(b);
  }
  u.address.scrollLeft=u.address.scrollWidth;
  u.navBack.disabled=!o.index;u.navForward.disabled=o.index>=o.history.length-1;u.navUp.disabled=virtualRoot||!o.folder;
  if(virtualRoot)delete u.navUp.dataset.folderDest;
  else u.navUp.dataset.folderDest=libraryParent(o.folder);
 }
}
