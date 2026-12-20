import {bestiaryWindow,ThumbnailPool} from './bestiary.js';
import {compositeFloors,elementsAtPoint,orderedLayers} from '../scene/scene-content.js';
import {editableAsset} from '../scene/asset-selection.js';
export const OBJECT_PRESET_DRAG='application/x-atlas-object-preset';
// Honor an explicit visual layer. Prefer an unlocked layer for automatic placement.
export function objectPlacementLayer(state,floorId,selectedLayerId){
 if(!(state?.floors?.[floorId]?.opacity>0))return null;
 const layers=orderedLayers(state,floorId).filter(l=>l.kind==='visual'&&l.visible&&l.opacity>0);
 return layers.find(l=>l.id===selectedLayerId)||layers.findLast(l=>!l.locked)||layers.at(-1)||null;
}
// All visually contributing elements are occluders, including locked decoration.
// A missing mask defers selection rather than guessing through an unloaded image.
export function objectAssignmentTarget(state,floorId,x,y,index,sample,threshold=85,preferTop=false){
 let transmission=1,target=null;
 const cutoff=Math.max(1,Math.min(100,threshold))/100;
 for(const {floor,alpha} of compositeFloors(state,floorId).reverse()){
  if(alpha<=0)continue;
  for(const e of elementsAtPoint(state,floor.id,x,y,index)){
   const eligible=floor.id===floorId&&!!e.assetId&&!e.interaction&&editableAsset(state,e,floorId);
   const pixel=e.assetId?sample(e):255;
   if(pixel===null||pixel===undefined)return {target:null,loading:true};
   const coverage=alpha*state.layers[e.layerId].opacity*e.opacity*pixel/255;
   if(coverage<=0)continue;
   if(eligible){target=e;if(preferTop)return {target,loading:false};}
   transmission*=1-coverage;
   if(1-transmission+1e-12>=cutoff)return {target,loading:false};
  }
  if(floor.id===floorId)break;
 }
 return {target,loading:false};
}
export function filterObjectPresets(entries,query='',actions=new Set()){
 const q=query.trim().toLocaleLowerCase('ru');
 return entries.filter(e=>(!q||`${e.name} ${e.id} ${e.description||''}`.toLocaleLowerCase('ru').includes(q))&&(!actions.size||(e.actionIds||[]).some(id=>actions.has(id)))).sort((a,b)=>a.name.localeCompare(b.name,'ru')||a.id.localeCompare(b.id));
}
export function objectActionChoices(snapshot,element,previewFor,fieldsFor,spatial=false){
 if(!snapshot||!element?.interaction||element.interaction.disabled||!snapshot.permissions?.edit)return [];
 const ids=new Set(element.interaction.availableActions||[]),result=[];
 for(const source of snapshot.effective?.actionSources||[]){
  const id=source.actionId;if(!ids.has(id)||snapshot.actionSelectors?.[id]!=='select(object)')continue;
  const preview=previewFor(snapshot,id,source.sourceId),fields=fieldsFor(snapshot.actions?.[id])||{};
  const name=snapshot.actions?.[id]?.name||id,sourceName=source.sourceId?(snapshot.itemNames?.[source.sourceId]||source.sourceId):'';
  const label=sourceName?`${name} · ${sourceName}`:name;
  const staged=!!preview?.staged||!!fields.steps?.length;
  if(staged){result.push({source,label:`${label} — выполните из чарлиста`,disabled:true});continue;}
  if(preview?.modes?.length||fields.modes){
   const modes=(preview?.modes||[]).filter(m=>m.applicable!==false);
   if(!modes.length)result.push({source,label:`${label} — нет доступных способов`,disabled:true});
   for(const mode of modes){
    const blocked=!!mode.requirement&&!(mode.requirementUsesStats&&spatial&&fields.spatial!==false&&!fields.ignore_spatial);
    result.push({source,mode,label:`${label} · ${mode.name||mode.id}${blocked?' — '+mode.requirement:''}`,disabled:blocked});
   }
  }else result.push({source,label,disabled:false});
 }
 return result;
}
const el=(tag,cls='',text='')=>{const n=document.createElement(tag);n.className=cls;n.textContent=text;return n;};
const button=(text,fn,cls='subtle')=>{const b=el('button',cls,text);b.type='button';b.onclick=fn;return b;};
export class ObjectPresetCatalog {
 constructor(mount,o){
  this.mount=mount;this.o=o;this.entries=[];this.items=[];this.actions=[];this.filters=new Set();this.cards=new Map();this.generation=0;this.frame=0;this.opened=false;mount.className='bestiary-panel object-preset-panel';mount.hidden=true;
  const head=el('div','bestiary-head');head.append(button('＋ Сделать пресет',()=>o.edit('')),el('strong','','Объекты'));
  const tools=el('div','bestiary-tools');this.search=el('input');this.search.type='search';this.search.placeholder='Найти объект';this.search.oninput=()=>this.filter(true);
  this.filterButton=button('Фильтр',()=>{this.filterBox.hidden=!this.filterBox.hidden;this.filterButton.setAttribute('aria-expanded',String(!this.filterBox.hidden));});this.filterButton.title='Фильтр по действиям (ИЛИ)';this.filterButton.setAttribute('aria-expanded','false');tools.append(this.search,this.filterButton);
  this.mode=el('div','bestiary-tabs object-preset-modes');this.modeButtons=new Map();this.placementMode='place';for(const [id,label] of [['place','Разместить'],['marker','Маркер'],['attach','Назначить']]){const b=button(label,()=>this.setMode(id));this.modeButtons.set(id,b);this.mode.append(b);}this.setMode('place');
  this.filterBox=el('div','object-preset-filters');this.filterBox.hidden=true;
  this.scroll=el('div','bestiary-scroll');this.grid=el('div','bestiary-grid');this.scroll.append(this.grid);this.status=el('div','bestiary-status');mount.append(head,this.mode,tools,this.filterBox,this.scroll,this.status);
  this.scroll.addEventListener('scroll',()=>this.schedule());this.ro=new ResizeObserver(()=>this.schedule());
  this.grid.addEventListener('dragstart',e=>{const card=e.target.closest('[data-preset]');if(!card)return;e.dataTransfer.setData(OBJECT_PRESET_DRAG,card.dataset.preset);e.dataTransfer.effectAllowed='copy';this.dragId=card.dataset.preset;this.dragMode=this.placementMode;});
  document.addEventListener('dragend',()=>{this.dragId='';this.dragMode='';});
 }
 setMode(id){this.placementMode=id;for(const [key,b] of this.modeButtons){b.classList.toggle('active',key===id);b.setAttribute('aria-pressed',String(key===id));}this.updateStatus();}
 updateStatus(){if(this.status)this.status.textContent=`${this.items.length} · ${this.placementMode==='attach'?'Перетащите на ассет (Shift — верхняя цель)':this.placementMode==='marker'?'Перетащите маркер на карту':'Перетащите объект на карту'}`;}
 open(){if(this.opened)return;this.opened=true;this.mount.hidden=false;this.pool=new ThumbnailPool(this.o.thumb);this.ro.observe(this.scroll);const identity=this.o.identity();if(identity!==this.identity){this.identity=identity;this.search.value='';this.filters.clear();}this.refresh();}
 close(){if(!this.opened)return;this.opened=false;this.generation++;this.controller?.abort();this.controller=null;this.ro.disconnect();cancelAnimationFrame(this.frame);this.frame=0;this.pool?.destroy();this.pool=null;this.cards.clear();this.entries=[];this.items=[];this.actions=[];this.grid.replaceChildren();this.grid.style.height='0px';this.dragId='';this.dragMode='';this.mount.hidden=true;}
 async refresh(){if(!this.opened)return;this.controller?.abort();const controller=this.controller=new AbortController(),generation=++this.generation,identity=this.o.identity();this.status.textContent='Загрузка…';try{const data=await this.o.load(controller.signal);if(!this.opened||generation!==this.generation||identity!==this.o.identity())return;this.entries=data.entries||[];this.actions=data.actions||[];const valid=new Set(this.actions.map(a=>a.id));this.filters=new Set([...this.filters].filter(id=>valid.has(id)));this.renderFilters();this.filter(false);}catch(error){if(!controller.signal.aborted)this.status.textContent=error.message;}finally{if(this.controller===controller)this.controller=null;}}
 renderFilters(){this.filterBox.replaceChildren(el('small','','Хотя бы одно выбранное действие (ИЛИ)'));const reset=button('Сбросить',()=>{this.filters.clear();this.renderFilters();this.filter(true);});this.filterBox.append(reset);for(const a of this.actions){const label=el('label'),check=el('input');check.type='checkbox';check.checked=this.filters.has(a.id);check.onchange=()=>{if(check.checked)this.filters.add(a.id);else this.filters.delete(a.id);this.filter(true);};label.append(check,el('span','',a.name));this.filterBox.append(label);}}
 filter(reset){this.items=filterObjectPresets(this.entries,this.search.value,this.filters);this.filterButton.textContent=this.filters.size?`Фильтр (${this.filters.size})`:'Фильтр';this.filterButton.classList.toggle('active',!!this.filters.size);if(reset)this.scroll.scrollTop=0;this.updateStatus();this.render(true);}
 schedule(){if(!this.opened||this.frame)return;this.frame=requestAnimationFrame(()=>{this.frame=0;this.render();});}
 render(force=false){if(!this.opened||!this.pool)return;const w=this.scroll.clientWidth,h=this.scroll.clientHeight;if(!w||!h)return;const v=bestiaryWindow(this.items.length,w,h,this.scroll.scrollTop);this.grid.style.height=`${v.height}px`;const wanted=new Map(),images=new Map();for(let i=v.start;i<v.end;i++){const e=this.items[i];let card=this.cards.get(e.id);if(!card||force){card?.remove();card=this.card(e);this.grid.append(card);}card.style.left=`${4+i%v.cols*(v.tile+6)}px`;card.style.top=`${4+Math.floor(i/v.cols)*v.step}px`;card.style.width=`${v.tile}px`;card.style.setProperty('--bestiary-tile',`${v.tile}px`);wanted.set(e.id,card);const img=card.querySelector('img');if(img){if(!images.has(e.assetId))images.set(e.assetId,[]);images.get(e.assetId).push(img);}}
  for(const [id,card] of this.cards)if(!wanted.has(id))card.remove();this.cards=wanted;this.pool.sync(images);}
 card(e){const card=el('button','bestiary-card');card.type='button';card.draggable=true;card.dataset.preset=e.id;card.title=e.name;const art=el('span','bestiary-art');art.append(el('span','bestiary-fallback',(e.name||'?').slice(0,1).toUpperCase()));if(e.assetId){const img=el('img');img.alt='';img.draggable=false;art.append(img);}card.append(art,el('span','bestiary-name',e.name),el('small','bestiary-meta',`${(e.actionIds||[]).length} действий`));card.onclick=()=>this.o.edit(e.id);card.oncontextmenu=ev=>{ev.preventDefault();this.o.menu(e,ev);};return card;}
 readDrop(event){if(!this.opened||!this.dragId||event.dataTransfer.getData(OBJECT_PRESET_DRAG)!==this.dragId)return null;const item=this.entries.find(e=>e.id===this.dragId);this.dragId='';return item||null;}
}
