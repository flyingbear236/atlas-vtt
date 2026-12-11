const KINDS={wall:'Стена',window:'Окно',door:'Дверь',custom:'Препятствие'};
const TOOLS={select:'Узлы и сегменты',chain:'Цепочка',rectangle:'Прямоугольник',circle:'Окружность',split:'Разделить сегмент',door:'Вставить дверь',window:'Вставить окно'};
const SETTINGS={
 collisions:'Коллизии препятствий',
 fieldOfView:'Поле зрения',
 hideOutsideVision:'Полностью скрывать карту вне поля зрения',
 strictVisionPrediction:'Строгий FOV: раскрытие карты только по серверу',
 spatialActions:'Пространственные действия',
};
const DEFAULTS={blocksMovement:true,blocksVision:true};
const MAX_CHAIN_EDGES=36;
const MAX_PATCH_BYTES=11*1024;
const encoder=new TextEncoder();
const emptyGeometry={nodes:{},segments:{}};

function el(tag,text=''){
 const node=document.createElement(tag);
 if(text)node.textContent=text;
 return node;
}
function button(text,click){
 const result=el('button',text);
 result.type='button';
 result.className='subtle';
 result.onclick=click;
 return result;
}
function labeled(parent,text,input){
 const label=el('label',text);
 label.append(input);
 parent.append(label);
 return input;
}
function select(options,value=''){
 const result=el('select');
 for(const [key,text] of Object.entries(options)){
  const option=el('option',text);
  option.value=key;
  result.append(option);
 }
 result.value=value;
 return result;
}
function checkbox(parent,text,checked=false){
 const input=el('input');
 input.type='checkbox';
 input.checked=checked;
 const label=el('label');
 label.className='check';
 label.append(input,document.createTextNode(text));
 parent.append(label);
 return input;
}
function newID(){
 return 'g'+Array.from(crypto.getRandomValues(new Uint32Array(2)),n=>n.toString(36).padStart(7,'0')).join('');
}
function project(p,a,b){
 const x=b.x-a.x,y=b.y-a.y,length=x*x+y*y;
 const t=length?Math.max(0,Math.min(1,((p.x-a.x)*x+(p.y-a.y)*y)/length)):0;
 return {t,x:a.x+x*t,y:a.y+y*t};
}
const distance=(a,b)=>Math.hypot(a.x-b.x,a.y-b.y);
const entries=Object.entries;
const own=(map,key)=>Object.hasOwn(map,key)?map[key]:undefined;
const fitsPatch=patch=>encoder.encode(JSON.stringify(patch)).length<=MAX_PATCH_BYTES;

export function splitObstacle(geometry,key,point,insertion,createID=newID){
 const old=own(geometry.segments,key);
 if(!old||insertion&&(old.kind==='door'||old.kind==='window'))return null;
 const a=geometry.nodes[old.a],b=geometry.nodes[old.b],hit=project(point,a,b),length=distance(a,b);
 const nodes={},segments={};
 function node(t){
  const id=createID();
  nodes[id]={x:a.x+(b.x-a.x)*t,y:a.y+(b.y-a.y)*t};
  return id;
 }
 if(!insertion){
  if(hit.t*length<.002||(1-hit.t)*length<.002)return null;
  const mid=node(hit.t);
  segments[key]={...old,b:mid};
  segments[createID()]={...old,a:mid};
 }else{
  const half=Math.min(32/length,hit.t*.85,(1-hit.t)*.85);
  if(half*length<.002)return null;
  const start=node(hit.t-half),end=node(hit.t+half);
  segments[key]={...old,b:start};
  segments[createID()]={...insertion,a:start,b:end};
  segments[createID()]={...old,a:end};
 }
 return {nodes,segments};
}

function propertyInputs(parent,initial={}){
 const readers={};
 for(const [key,label] of [['blocksMovement','Перемещение'],['blocksVision','Видимость']]){
  const input=labeled(parent,label,select({'':'Наследовать / по умолчанию',true:'Блокировать',false:'Пропускать'},
   initial[key]===undefined?'':String(initial[key])));
  readers[key]=()=>input.value===''?undefined:input.value==='true';
 }
 const hint=labeled(parent,'Публичная подсказка прицеливания',select({'':'Наследовать / по умолчанию',true:'Показывать',false:'Скрывать'},initial.publicPreview===undefined?'':String(initial.publicPreview)));
 readers.publicPreview=()=>hint.value===''?undefined:hint.value==='true';
 for(const [key,label,categories] of [
  ['actions','Категории действий',true],['areas','Категории областей',true],
  ['actorEffects','Эффекты на исполнителя',false],['targetEffects','Эффекты на цель',false]
 ]){
  const value=initial[key];
  const override=checkbox(parent,label,value!==undefined);
  const input=el('input');
  input.setAttribute('aria-label',label);
  input.placeholder=categories?'ID блокирует, !ID пропускает':'ID через запятую';
  input.value=(categories?entries(value||{}).map(([id,block])=>block?id:'!'+id):value||[]).join(', ');
  input.hidden=!override.checked;
  override.onchange=()=>{input.hidden=!override.checked;};
  parent.append(input);
  readers[key]=()=>{
   if(!override.checked)return undefined;
   const ids=input.value.split(',').map(id=>id.trim()).filter(Boolean);
   return categories?Object.fromEntries(ids.map(id=>id.startsWith('!')?[id.slice(1),false]:[id,true])):ids;
  };
 }
 return ()=>Object.fromEntries(entries(readers).flatMap(([key,read])=>{
  const value=read();
  return value===undefined?[]:[[key,value]];
 }));
}

export class ObstacleEditor{
 constructor({mount,getState,getFloor,getCamera,allowed,activate,queue,savePreset,changed,toast,focus}){
  Object.assign(this,{getState,getFloor,getCamera,allowed,activate,queue,savePreset,changed,toast,focus});
  this.mount=mount;
  this.mount.classList.add('obstacle-tools');
  this.toggle=button('Препятствия',()=>{
   this.panel.hidden=!this.panel.hidden;
   if(this.panel.hidden)this.deactivate();
   this.toggle.setAttribute('aria-expanded',String(!this.panel.hidden));
  });
  this.toggle.setAttribute('aria-expanded','false');
  this.panel=el('div');
  this.panel.className='obstacle-panel';
  this.panel.hidden=true;
  mount.append(this.toggle,this.panel);
  const details=el('details');
  details.append(el('summary','Настройки сцены'));
  this.settings={};
  for(const [key,label] of entries(SETTINGS))this.settings[key]=checkbox(details,label);
  details.append(button('Сохранить настройки',()=>{
   const state=this.getState();
   if(state&&this.allowed())this.queue('setObstacleSettings',{
    obstacleSettings:Object.fromEntries(entries(this.settings).map(([key,input])=>[key,input.checked])),
    expectedObstacleSettingsRevision:state.obstacleSettingsRevision||0
   });
  }));
  this.panel.append(details);
  this.ignore=checkbox(this.panel,'Игнорировать препятствия при движении ГМа');
  this.edit=button('Редактировать на карте',()=>{
   if(this.active){this.deactivate();return;}
   if(!this.allowed()||!this.activate())return;
   this.active=true;
   this.updateMode();
   this.focus();
  });
  this.panel.append(this.edit);
  this.tools=el('div');
  this.tools.className='obstacle-panel';
  this.mode=labeled(this.tools,'Инструмент',select(TOOLS,'select'));
  this.mode.onchange=()=>{this.chain=null;this.nodeDrag=null;this.renderSelection();this.updateMode();this.focus();};
  this.kind=labeled(this.tools,'Вид нового сегмента',select(KINDS,'wall'));
 this.visibleLine=checkbox(this.tools,'Видимый пунктир');this.lineColor=labeled(this.tools,'Цвет линии',el('input'));this.lineColor.type='color';this.lineColor.value='#83d9ec';
 this.inward=checkbox(this.tools,'Видеть внутрь контура');this.hideInside=checkbox(this.tools,'Скрывать токены за входной гранью');
  this.preset=labeled(this.tools,'Пресет',select({'':'Без пресета'}));
  this.preset.onchange=()=>{
   const preset=this.presets()[this.preset.value];
   if(preset)this.kind.value=preset.kind;
   this.presetEdit.disabled=!preset;
  };
  this.presetEdit=button('Изменить пресет',()=>this.editPreset(this.preset.value));
  this.tools.append(button('Новый пресет',()=>this.editPreset('')),this.presetEdit);
  this.finish=button('Сохранить цепочку',()=>this.finishChain());
  this.help=el('small','Щёлкните вдоль цепочки. Enter сохраняет, Esc отменяет.');
  this.tools.append(this.finish,this.help);
  this.hide=checkbox(this.tools,'Скрыть геометрию');
  this.hide.onchange=()=>this.updateMode();
  this.selection=el('div');
  this.selection.className='obstacle-panel';
  this.tools.append(this.selection);
  this.panel.append(this.tools);
  this.dialog=el('dialog');
  this.dialog.className='obstacle-dialog';
  mount.append(this.dialog);
  this.updateMode();
 }
 presets(){return this.getState()?.obstaclePresets||{};}
 geometry(){return this.getState()?.obstacles?.geometry||emptyGeometry;}
 geometryEntries(geometry){
  if(this.prepared?.geometry!==geometry){
   this.prepared={geometry,nodes:entries(geometry.nodes),segments:entries(geometry.segments)};
  }
  return this.prepared;
 }
 context(){
  const state=this.getState(),floorId=this.getFloor(),floor=state?.floors?.[floorId];
  return floor?{key:`${state.id}/${state.scene.id}/${floorId}`,floorId,revision:floor.geometryRevision}:null;
 }
 ignoreMovement(){return this.allowed()&&this.ignore.checked;}
 editing(){return this.active&&this.allowed()&&!this.hide.checked;}
 updateMode(){
  this.tools.hidden=!this.active;
  this.edit.setAttribute('aria-pressed',String(!!this.active));
  this.edit.textContent=this.active?'Выйти из редактора':'Редактировать на карте';
  this.finish.hidden=this.help.hidden=this.mode.value!=='chain';
  this.finish.disabled=!this.chain||!Object.keys(this.chain.segments).length||this.pending;
  this.changed();
 }
 deactivate(){
  this.active=false;
  this.chain=null;
  this.nodeDrag=null;
  this.selected='';
  this.prepared=null;
  this.renderSelection();
  this.updateMode();
 }
 reset(){
  this.deactivate();
  this.ignore.checked=false;
  this.pending=false;
  this.panel.hidden=true;
  this.toggle.setAttribute('aria-expanded','false');
  this.dialog.close();
  this.lastContext=null;
  this.settingsKey=null;
  this.prepared=null;
 }
 refresh(){
  const state=this.getState(),context=this.context();
  this.mount.hidden=!context||!this.allowed();
  if(this.mount.hidden){if(this.active||this.dialog.open)this.reset();return;}
  if(context.key!==this.lastContext?.key){
   this.chain=null;this.nodeDrag=null;this.selected='';this.pending=false;
   this.prepared=null;
  }else if(context.revision!==this.lastContext.revision){
   if(this.chain||this.nodeDrag)this.toast('Геометрия этажа изменилась');
   this.chain=null;this.nodeDrag=null;
  }
  const settingsKey=`${state.id}/${state.scene.id}/${state.obstacleSettingsRevision||0}`;
  if(this.settingsKey!==settingsKey){
   for(const [key,input] of entries(this.settings))input.checked=!!state.obstacleSettings?.[key];
   this.settingsKey=settingsKey;
  }
  const registryKey=`${state.id}/${state.registryRevision||0}`;
  if(this.registryKey!==registryKey){
   const value=this.preset.value;
   this.preset.replaceChildren(...select(this.presetOptions()).children);
   this.preset.value=own(this.presets(),value)?value:'';
   this.presetEdit.disabled=!this.preset.value;
   this.registryKey=registryKey;
   this.renderSelection();
  }else if(context.key!==this.lastContext?.key||context.revision!==this.lastContext?.revision)this.renderSelection();
  this.lastContext=context;
  this.updateMode();
 }
 ack(){
  this.pending=false;
  this.updateMode();
 }
 presetOptions(){
  return Object.fromEntries([['','Без пресета'],...entries(this.presets()).map(([id,p])=>[id,p.name])]);
 }
 patch(patch,context=this.context()){
  if(!context||context.key!==this.context()?.key||this.pending||!this.allowed())return false;
  if(!fitsPatch(patch)){this.toast('Изменение препятствий превышает лимит размера');return false;}
  if(!this.queue('patchObstacles',{floorId:context.floorId,expectedGeometryRevision:context.revision,obstaclePatch:patch}))return false;
  this.pending=true;
  this.updateMode();
  return true;
 }
 newSegment(kind=this.kind.value){
  const presetId=this.preset.value;
  return {kind,presetId,overrides:presetId?{}:{...DEFAULTS,blocksVision:kind!=='window'},color:this.visibleLine.checked?this.lineColor.value:undefined,visionSide:this.inward.checked?1:0,hideTokens:this.hideInside.checked};
 }
 nearestNode(point,geometry,radius,draft){
  let nearest=null,best=radius*radius;
  for(const nodes of [this.geometryEntries(geometry).nodes,entries(draft||{})])for(const [id,p] of nodes){
   const x=p.x-point.x,y=p.y-point.y,delta=x*x+y*y;
   if(delta<=best){nearest=id;best=delta;}
  }
  return nearest;
 }
 nearestSegment(point,geometry,radius){
  let nearest=null,best=radius;
  for(const [id,s] of this.geometryEntries(geometry).segments){
   const delta=distance(project(point,geometry.nodes[s.a],geometry.nodes[s.b]),point);
   if(delta<=best){nearest=id;best=delta;}
  }
  return nearest;
 }
 pointerDown(event,point){
  if(!this.editing()||event.button!==0||event.altKey)return false;
  event.preventDefault();
  if(this.pending)return true;
  const geometry=this.geometry(),radius=10/this.getCamera().scale,mode=this.mode.value;
  if(mode==='chain'){this.chainPoint(point,geometry,radius);return true;}
 if(mode==='rectangle'||mode==='circle'){
 if(!this.chain){this.chain={nodes:{},segments:{},origin:point,preview:point,context:this.context()};this.changed();return true;}
 const a=this.chain.origin,b=point,rad=distance(a,b);if(rad<.01)return true;
 const points=mode==='circle'?Array.from({length:24},(_,i)=>({x:a.x+rad*Math.cos(i*Math.PI/12),y:a.y+rad*Math.sin(i*Math.PI/12)})):[{x:Math.min(a.x,b.x),y:Math.min(a.y,b.y)},{x:Math.max(a.x,b.x),y:Math.min(a.y,b.y)},{x:Math.max(a.x,b.x),y:Math.max(a.y,b.y)},{x:Math.min(a.x,b.x),y:Math.max(a.y,b.y)}];
 if(mode==='rectangle'&&(Math.abs(a.x-b.x)<.01||Math.abs(a.y-b.y)<.01))return true;
 const nodes={},segments={},ids=points.map(p=>{const id=newID();nodes[id]=p;return id;});ids.forEach((id,i)=>{segments[newID()]={...this.newSegment(),a:id,b:ids[(i+1)%ids.length]};});if(this.patch({nodes,segments},this.chain.context))this.chain=null;return true;
 }
  const id=mode==='select'?this.nearestNode(point,geometry,radius):null;
  if(id){
   this.nodeDrag={id,pointerId:event.pointerId,context:this.context(),start:geometry.nodes[id],origin:point,point:geometry.nodes[id]};
   return true;
  }
  const segment=this.nearestSegment(point,geometry,radius);
  if(mode==='select'){this.selected=segment||'';this.renderSelection();this.changed();return true;}
  if(segment){
   const patch=splitObstacle(geometry,segment,point,mode==='split'?null:this.newSegment(mode));
   if(patch)this.patch(patch);
   else this.toast(mode==='split'?'Выберите точку внутри сегмента':'Выберите точку внутри стены или кастомного сегмента');
  }
  return true;
 }
 pointerMove(event,point){
  if(!this.editing())return false;
  if(this.nodeDrag?.pointerId===event.pointerId){this.nodeDrag.point=this.nodePosition(this.nodeDrag,point);this.changed();}
  else if(this.chain?.origin){this.chain.preview=point;this.changed();}
  else if(this.chain){
   const geometry=this.geometry();
   const snap=this.nearestNode(point,geometry,10/this.getCamera().scale,this.chain.nodes);
   this.chain.cursor=snap?(this.chain.nodes[snap]||geometry.nodes[snap]):point;
   this.changed();
  }
  return true;
 }
 pointerUp(event,commit,point){
  const drag=this.nodeDrag;
  if(!drag||drag.pointerId!==event.pointerId)return false;
  this.nodeDrag=null;
  if(commit&&distance(point,drag.origin)*this.getCamera().scale>=2)
   this.patch({nodes:{[drag.id]:this.nodePosition(drag,point)}},drag.context);
  this.changed();
  return true;
 }
 nodePosition(drag,point){
  return {x:drag.start.x+point.x-drag.origin.x,y:drag.start.y+point.y-drag.origin.y};
 }
 chainPoint(point,geometry,radius){
  if(!this.chain)this.chain={nodes:{},segments:{},first:null,last:null,context:this.context()};
  const chain=this.chain;
  const snap=this.nearestNode(point,geometry,radius,chain.nodes);
  const key=snap||newID();
  if(key===chain.last)return;
  if(!snap)chain.nodes[key]=point;
  if(chain.last){
   const edge=newID();
   chain.segments[edge]={...this.newSegment(),a:chain.last,b:key};
   if(!fitsPatch({nodes:chain.nodes,segments:chain.segments})){
    delete chain.segments[edge];
    if(!snap)delete chain.nodes[key];
    this.finishChain();
    return;
   }
  }
  chain.first??=key;
  chain.last=key;
  chain.cursor=snap?(chain.nodes[snap]||geometry.nodes[snap]):point;
  this.updateMode();
  if(Object.keys(chain.segments).length>=MAX_CHAIN_EDGES||(key===chain.first&&Object.keys(chain.segments).length>1))this.finishChain();
 }
 finishChain(){
  const chain=this.chain;
  if(!chain||!Object.keys(chain.segments).length)return;
  if(chain.first===chain.last&&Object.values(chain.segments).some(e=>e.visionSide)){const node=id=>chain.nodes[id]||this.geometry().nodes[id];let area=0;for(const e of Object.values(chain.segments)){const a=node(e.a),b=node(e.b);area+=a.x*b.y-b.x*a.y;}for(const e of Object.values(chain.segments))if(e.visionSide)e.visionSide=area>=0?1:-1;}
  if(this.patch({nodes:chain.nodes,segments:chain.segments},chain.context)){
   this.chain=null;
   this.updateMode();
  }
 }
 keydown(event){
  if(!this.active)return false;
  if(this.hide.checked&&event.key!=='Escape')return false;
  if(event.key==='Escape'){
   if(this.chain||this.nodeDrag){this.chain=null;this.nodeDrag=null;this.updateMode();}
   else this.deactivate();
  }else if(event.key==='Enter'&&this.chain&&!this.chain.origin)this.finishChain();
  else if(event.key==='Delete')this.removeSelected();
  else return false;
  event.preventDefault();
  return true;
 }
 removeSelected(){
  if(this.selected&&own(this.geometry().segments,this.selected)&&this.patch({remove:[this.selected]})){
   this.selected='';
   this.renderSelection();
  }
 }
 renderSelection(){
  this.selection.replaceChildren();
  const id=this.selected,segment=own(this.geometry().segments,id);
  if(!this.active||!segment)return;
  this.selection.append(el('strong','Выбранный сегмент'));
  const kind=labeled(this.selection,'Вид',select(KINDS,segment.kind));
  const preset=labeled(this.selection,'Пресет',select(this.presetOptions(),segment.presetId||''));
  const visible=checkbox(this.selection,'Видимый пунктир',!!segment.color),color=labeled(this.selection,'Цвет линии',el('input'));color.type='color';color.value=segment.color||'#83d9ec';
 const side=labeled(this.selection,'Сторона перекрытия',select({'0':'Обе стороны','1':'Положительная сторона A–B','-1':'Отрицательная сторона A–B'},String(segment.visionSide||0)));
 const hideTokens=checkbox(this.selection,'Скрывать токены за гранью',segment.hideTokens);
 const details=el('details');
  details.append(el('summary','Переопределения'));
  const read=propertyInputs(details,segment.overrides);
  const door=el('div');
  const hidden=checkbox(door,'Скрытая дверь',segment.hidden);
  const open=checkbox(door,'Дверь открыта',segment.open);
  door.hidden=kind.value!=='door';
  kind.onchange=()=>{door.hidden=kind.value!=='door';};
  this.selection.append(details,door,button('Сохранить сегмент',()=>this.patch({segments:{[id]:{
   ...segment,kind:kind.value,presetId:preset.value,overrides:read(),color:visible.checked?color.value:undefined,visionSide:Number(side.value),hideTokens:hideTokens.checked,
   open:kind.value==='door'&&open.checked,hidden:kind.value==='door'&&hidden.checked
  }}})));
  if(segment.kind==='door')this.selection.append(button(segment.open?'Закрыть дверь':'Открыть дверь',
   ()=>this.patch({segments:{[id]:{...segment,open:!segment.open}}})));
  this.selection.append(button('Удалить сегмент',()=>this.removeSelected()));
 }
 editPreset(id){
  if(!this.allowed())return;
  const preset=own(this.presets(),id),revision=this.getState().registryRevision||0,form=el('form');
  form.className='obstacle-panel';
  form.append(el('h3',id?'Редактировать пресет':'Новый пресет'));
  const name=labeled(form,'Название',el('input'));
  name.required=true;name.maxLength=120;name.value=preset?.name||'';
  const kind=labeled(form,'Вид',select(KINDS,preset?.kind||this.kind.value));
  const read=propertyInputs(form,preset?.properties||DEFAULTS);
  const submit=el('button','Сохранить пресет');
  form.append(submit,button('Отмена',()=>this.dialog.close()));
  form.onsubmit=async event=>{
   event.preventDefault();
   if(submit.disabled||!this.allowed())return;
   submit.disabled=true;
   try{
    const saved=await this.savePreset({id,registryRevision:revision,preset:{name:name.value,kind:kind.value,properties:read()}});
    if(!this.allowed()||!this.dialog.open)return;
    this.dialog.close();
    if(![...this.preset.options].some(option=>option.value===saved.id)){
     const option=el('option',saved.preset.name);option.value=saved.id;this.preset.append(option);
    }
    this.preset.value=saved.id;
    this.kind.value=saved.preset.kind;
    this.presetEdit.disabled=false;
   }catch(error){this.toast(error.message);}
   finally{submit.disabled=false;}
  };
  this.dialog.replaceChildren(form);
  this.dialog.showModal();
 }
 draw(ctx,view){
  if(!this.editing())return;
  const geometry=this.geometry(),scale=this.getCamera().scale,r=1/scale;
  const prepared=this.geometryEntries(geometry);
  const node=id=>this.nodeDrag?.id===id?this.nodeDrag.point:this.chain?.nodes[id]||geometry.nodes[id];
  function line(a,b){ctx.beginPath();ctx.moveTo(a.x,a.y);ctx.lineTo(b.x,b.y);ctx.stroke();}
  const drawSegment=(id,segment)=>{
   const a=node(segment.a),b=node(segment.b);
   if(!a||!b||Math.min(a.x,b.x)>view.right+30*r||Math.max(a.x,b.x)<view.left-30*r||
    Math.min(a.y,b.y)>view.bottom+30*r||Math.max(a.y,b.y)<view.top-30*r)return;
   ctx.strokeStyle=id===this.selected?'#ffdc9c':segment.color||({wall:'#ded6be',window:'#83d9ec',door:'#e7b579',custom:'#c6a9ec'})[segment.kind];
   ctx.lineWidth=(id===this.selected?3:2)*r;
   ctx.setLineDash(segment.hidden||segment.open?[5*r,3*r]:[]);
   line(a,b);
   const length=distance(a,b);
   if(length>0&&segment.kind==='window'){
    const x=(b.y-a.y)/length*4*r,y=(a.x-b.x)/length*4*r;
    line({x:a.x+x,y:a.y+y},{x:b.x+x,y:b.y+y});
   }
   if(length>0&&segment.kind==='door'){
    const h=Math.min(length,30*r),dx=(b.x-a.x)/length*h,dy=(b.y-a.y)/length*h;
    const swing={x:a.x-dy,y:a.y+dx};
    ctx.beginPath();
    ctx.moveTo(a.x+dx,a.y+dy);
    ctx.quadraticCurveTo(a.x+dx-dy,a.y+dy+dx,swing.x,swing.y);
    ctx.stroke();
    if(segment.open){ctx.setLineDash([]);line(a,swing);}
   }
  };
  ctx.save();
  ctx.lineCap='round';
  for(const [id,segment] of prepared.segments)drawSegment(id,segment);
  for(const [id,segment] of entries(this.chain?.segments||{}))drawSegment(id,segment);
  ctx.setLineDash([]);
  if(this.chain?.origin&&this.chain.preview){const a=this.chain.origin,b=this.chain.preview;ctx.strokeStyle='#ffdc9c';ctx.lineWidth=r;ctx.setLineDash([4*r,4*r]);ctx.beginPath();if(this.mode.value==='circle')ctx.arc(a.x,a.y,distance(a,b),0,Math.PI*2);else ctx.rect(a.x,a.y,b.x-a.x,b.y-a.y);ctx.stroke();ctx.setLineDash([]);}
  if(this.chain?.cursor){
   ctx.strokeStyle='#ffdc9c';ctx.lineWidth=r;ctx.setLineDash([4*r,4*r]);
   line(node(this.chain.last),this.chain.cursor);ctx.setLineDash([]);
  }
  for(const nodes of [prepared.nodes,entries(this.chain?.nodes||{})]){
   for(const [id] of nodes){
    const p=node(id);
    if(p.x<view.left-6*r||p.x>view.right+6*r||p.y<view.top-6*r||p.y>view.bottom+6*r)continue;
    ctx.fillStyle=this.nodeDrag?.id===id?'#fff0c8':'#1c2927';
    ctx.strokeStyle='#e8dbbd';ctx.lineWidth=1.5*r;
    ctx.beginPath();ctx.arc(p.x,p.y,5*r,0,Math.PI*2);ctx.fill();ctx.stroke();
   }
  }
  ctx.restore();
 }
}
