import {orderedFloors,transitionShape} from './scene-content.js';

const icons={eye:'<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>',off:'<path d="m3 3 18 18M10.6 5.1A12 12 0 0 1 12 5c6 0 10 7 10 7a17 17 0 0 1-3 3.7M6 6.8A18 18 0 0 0 2 12s4 7 10 7a11 11 0 0 0 4.1-.8"/>',search:'<circle cx="10" cy="10" r="6.5"/><path d="m15 15 6 6"/>',circle:'<circle cx="12" cy="12" r="8"/>',rect:'<rect x="4" y="4" width="16" height="16" rx="1"/>'};
function node(tag,cls='',text=''){const el=document.createElement(tag);el.className=cls;el.textContent=text;return el;}
function button(cls,label,click,icon,iconOnly=false){const b=node('button',cls,icon||iconOnly?'':label);b.type='button';b.title=label;b.setAttribute('aria-label',label);if(icon)b.innerHTML=`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${icons[icon]}</svg>`;b.onclick=click;return b;}

const endpoints=['endpointA','endpointB'];
const markerVisible=(t,key)=>!!t.showToPlayers||t.visibleEndpoint===key;
function toggleMarker(t,key){
 const visible=endpoints.filter(k=>k===key?!markerVisible(t,k):markerVisible(t,k));
 return {showToPlayers:visible.length===2,visibleEndpoint:visible.length===1?visible[0]:''};
}

export class TransitionsPanel {
 constructor(mount,{focus,update,create,creators,menu,setVisibility}){Object.assign(this,{mount,focus,update,create,creators,menu,setVisibility});this.key='';this.editing=false;}
 render(state,selectedId,selectedKey,drafting=false){
  this.args=[state,selectedId,selectedKey,drafting];
  const floors=orderedFloors(state).reverse(),items=Object.values(state?.transitions||{}).sort((a,b)=>(a.name||'').localeCompare(b.name||'')||a.id.localeCompare(b.id));
  const key=JSON.stringify([state?.scene?.id,floors.map(f=>[f.id,f.name]),items,selectedId,selectedKey,drafting]);
  if(this.editing||this.key===key)return;this.key=key;
  const scroll=this.mount.querySelector('.transitions-list')?.scrollTop||0;
  if(this.creators&&this.drafting!==drafting){
   this.drafting=drafting;
   const buttons=[['rect','Квадрат'],['circle','Круг']].map(([shape,label])=>{
    const add=button('subtle transition-create',`Новый переход · ${label}`,()=>{if(!drafting)this.create(shape);},shape);
    add.append(node('span','','Новый переход'));add.disabled=drafting;
    return add;
   });
   this.creators.replaceChildren(...buttons);
  }
  const visible=items.length>0&&items.every(t=>t.showToPlayers);
  const mixed=!visible&&items.some(t=>t.showToPlayers||t.visibleEndpoint);
  const visibility=button('transitions-visibility','Глобальная видимость',()=>{
   if(!drafting&&items.length)this.setVisibility(!visible);
  });
  visibility.disabled=!items.length||drafting;
  visibility.title=visible?'Скрыть все точки от игроков':'Показать все точки игрокам';
  visibility.setAttribute('aria-pressed',mixed?'mixed':String(visible));
  visibility.append(button('transition-icon','',null,visible||mixed?'eye':'off').firstChild);
  const list=node('div','transitions-list');
  if(!items.length)list.append(node('p','muted','Переходов пока нет'));
  items.forEach((t,index)=>{
   const group=node('section','transitions-group');const title=node('div','transition-group-title');
   title.append(this.rename(t.name||'',`Переход ${index+1}`,name=>this.update(t.id,{name}),drafting));
   const more=button('transition-icon','Действия перехода',e=>this.menu(t.id,e.clientX,e.clientY,''));more.textContent='⋯';more.disabled=drafting;title.append(more);group.append(title);
   const pair=node('div','transition-pair');
   for(const endpointKey of endpoints){
    const endpoint=t[endpointKey],label=endpointKey==='endpointA'?'А':'Б';
    const card=node('div','transition-point'+(t.id===selectedId&&(!selectedKey||endpointKey===selectedKey)?' selected':''));
    const head=node('div','transition-point-head');const go=button('transition-icon','Выбрать точку '+label+' и центрировать',()=>this.focus(t.id,endpointKey),'search');go.disabled=drafting;
    const shapeKind=endpoint.shape==='rect'?'rect':'circle';
    const shape=button('transition-icon transition-shape '+shapeKind,shapeKind==='rect'?'Сделать точку круглой':'Сделать точку квадратной',()=>{
     const latest=this.currentEndpoint(t.id,endpointKey);
     if(!drafting&&latest)this.update(t.id,{[endpointKey]:transitionShape(latest,latest.shape==='rect'?'circle':'rect')});
    },shapeKind);
    shape.disabled=drafting;shape.oncontextmenu=e=>{e.preventDefault();if(!drafting)this.menu(t.id,e.clientX,e.clientY,endpointKey);};
    const shown=markerVisible(t,endpointKey);
    const eye=button('transition-icon transition-eye',(shown?'Скрыть точку ':'Показать точку ')+label+(shown?' от игроков':' игрокам'),()=>{
     if(drafting)return;
     this.update(t.id,toggleMarker(t,endpointKey));
    },shown?'eye':'off');
    eye.disabled=drafting;eye.setAttribute('aria-pressed',String(shown));
    head.append(go,this.rename(endpoint.name||'',`Точка ${label}`,name=>this.update(t.id,{[endpointKey]:{...this.currentEndpoint(t.id,endpointKey),name}}),drafting),eye);card.append(head);
    const floorRow=node('div','transition-floor-row'),labels=node('div','transition-floor-labels');const current=floors.findIndex(f=>f.id===endpoint.floorId);
    const moveToFloor=floorId=>{const latest=this.currentEndpoint(t.id,endpointKey);if(!drafting&&latest&&latest.floorId!==floorId)this.update(t.id,{[endpointKey]:{...latest,floorId}});};
    const changeFloor=()=>{const latest=this.currentEndpoint(t.id,endpointKey);if(!latest)return;const other=floors.find(f=>f.id!==latest.floorId);if(other)moveToFloor(other.id);};
    const toggle=button('transition-floor-switch'+(current===1?' lower':''),'Изменить этаж точки '+label,changeFloor,null,true);toggle.setAttribute('role','switch');toggle.setAttribute('aria-checked',String(current===1));toggle.disabled=drafting||floors.length<2;
    for(const f of floors){const active=f.id===endpoint.floorId;const floorLabel=button('transition-floor-label'+(active?' active':''),f.name,()=>moveToFloor(f.id));floorLabel.setAttribute('aria-pressed',String(active));floorLabel.disabled=drafting;labels.append(floorLabel);}floorRow.append(shape,labels,toggle);card.append(floorRow);pair.append(card);
   }
   group.append(pair);list.append(group);
  });
  this.mount.replaceChildren(visibility,list);list.scrollTop=scroll;
 }
 currentEndpoint(id,key){return this.args?.[0]?.transitions?.[id]?.[key];}
 rename(value,placeholder,save,disabled){
  const label=button('transition-edit-label',value||placeholder,()=>{if(this.editing)return;const input=node('input','transition-inline-name');input.value=value;input.placeholder=placeholder;input.maxLength=120;this.editing=true;label.replaceWith(input);input.focus();input.select();let done=false;const finish=commit=>{if(done)return;done=true;this.editing=false;const next=input.value.trim();input.replaceWith(label);if(commit&&next!==value)save(next);this.render(...this.args);};input.onkeydown=e=>{if(e.key==='Enter'||e.key==='Escape'){e.preventDefault();e.stopPropagation();finish(e.key==='Enter');}};input.onblur=()=>finish(true);});label.disabled=disabled;return label;
 }
}
