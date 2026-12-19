import {rectangleArea} from './area-editor.js';
import {updateAssetArea} from '../scene/asset-selection.js';
import {NPCDiagnostics} from './npc-diagnostics.js';
import {paint} from '../themes/theme.js';

export function mergeNPCAdmin(previous,patch){
 if(patch.config)return patch;
 if(!previous)return;
 for(const [id,status] of Object.entries(patch.statuses)){
  if(!status.activity&&!status.stop&&!previous.config.actors?.[id])delete previous.statuses[id];
  else previous.statuses[id]=status;
 }
 if(patch.temporary)previous.temporary=patch.temporary;
 for(const key of ['work','routes','scheduled'])previous[key]=patch[key];
 return previous;
}

export function mixedSettings(admin,ids){
 const result={};
 for(const key of Object.keys(admin.defaults)){
  const read=id=>admin.config.actors?.[id]?.settings?.[key]??admin.defaults[key]??(key==='places'?[]:'');
  const first=read(ids[0]);
  result[key]=ids.every(id=>JSON.stringify(read(id))===JSON.stringify(first))?first:undefined;
 }
 return result;
}

export function npcRectangle(a,b){
 const [p,,q]=rectangleArea(a,b).outer;
 return {left:Math.min(p.x,q.x),right:Math.max(p.x,q.x),top:Math.min(p.y,q.y),bottom:Math.max(p.y,q.y)};
}

export function npcInFrame(roster,box,pose){
 return roster.filter(t=>{
  const {x,y}=pose(t);
  return x>=box.left&&x<=box.right&&y>=box.top&&y<=box.bottom;
 }).map(t=>t.id);
}

const fields=[
 ['group','Группа','text'],['speed','Скорость, ед/с',.001,10000,'any'],
 ['speedMin','Множитель от, ×',1,4,.1],['speedMax','Множитель до, ×',1,4,.1],
 ['waitMin','Ожидание от, с',1,86400],['waitMax','До, с',1,86400],
 ['stayMin','Пребывание от, с',1,86400],['stayMax','До, с',1,86400],
 ['visit','Вес посещения',0,1000],['wander','Вес прогулки',0,1000],['wait','Вес ожидания',0,1000],
 ['resume','После перехвата, с',0,86400],
 ['gaze','Взгляд на месте',[['travel','По ходу'],['random','Случайный'],['fixed','Фиксированный']]],
 ['angle','Угол, °',0,359.999,'any'],['territory','Граница','zones'],
 ['assigned','Выбор мест',[['false','Все доступные'],['true','Только назначенные']]],
 ['panicRadius','Радиус паники, м',0,10000,'any']
];

function button(text,run,style='subtle'){
 const b=document.createElement('button');b.type='button';b.textContent=text;b.className=style;b.onclick=run;return b;
}
function label(text,input){
 const l=document.createElement('label');l.textContent=text;l.append(input);return l;
}
function inputFor([key,title,type,max,step],value,zones){
 const mixed=value===undefined;
 if(type==='zones')type=[['','Весь этаж'],...zones.map(z=>[z.id,z.name])];
 if(Array.isArray(type)){
  const input=document.createElement('select');
  if(mixed)input.append(new Option('Разные','__mixed__',true,true));
  for(const [id,name] of type)input.append(new Option(name,id,false,id===String(value)));
  return input;
 }
 const input=document.createElement('input');
 if(type==='text'){input.type='text';input.maxLength=80;}
 else{input.type='number';input.min=type;input.max=max;input.step=step||1;}
 if(mixed)input.placeholder='Разные';else input.value=value;
 return input;
}

export class NPCManagement{
 constructor(options){
  Object.assign(this,options);
  this.ids=new Set();
  this.toggle=button('NPC',()=>this.report.minimized?this.report.setCompact(false):this.opened?this.close():this.open());
  this.toggle.className='gm npc-toggle';this.toggle.hidden=true;this.toggle.title='Живая сцена и поведение NPC';
  this.stage.querySelector('.canvas-tools').append(this.toggle);
  this.panel=document.createElement('section');
  this.panel.className='npc-manager map-tool-panel';this.panel.hidden=true;
  this.panel.innerHTML=`
   <header><strong>Живая сцена</strong><button type="button" class="subtle" data-close aria-label="Закрыть">×</button></header>
   <div class="npc-controls" data-global></div>
   <form data-speed-form class="npc-inline">
    <label>Скорость всех NPC сцены, ×<input data-speed type="number" step="any" min="0.1" max="10" value="1" required></label>
    <button type="submit">Применить</button>
   </form>
   <div class="npc-controls"><button type="button" data-add>＋ Пустые токены</button><button type="button" data-report>Диагностика ↗</button></div>
   <form data-spawn hidden>
    <label>Сколько токенов создать (1–512)<input data-amount type="number" min="1" max="512" step="1" value="10" required></label>
    <label class="npc-check"><input type="checkbox" data-enable> Сразу включить поведение NPC</label>
    <small>Токены сохранятся на текущем этаже. Если места мало, группа не создастся.</small>
    <button type="submit" class="primary">Выделить область и создать</button>
   </form>
   <label class="npc-check"><input type="checkbox" data-auto> Временные места <small data-count></small></label>
   <details data-zones><summary>Зоны интереса</summary><div data-zone-list></div><div data-editor></div></details>
   <header><strong data-total></strong><button type="button" data-frame>Рамкой</button></header>
   <div class="npc-controls"><input type="search" data-filter placeholder="Имя или группа" aria-label="Поиск по имени или группе"><button type="button" data-all>Все</button><button type="button" data-none>Снять</button></div>
   <div class="npc-roster" data-roster></div>
   <div class="npc-controls" data-actions></div>
   <details data-settings><summary>Поведение выбранных</summary><form data-form></form></details>
   <details data-diagnostics><summary>Счётчики сцены</summary><small data-work></small></details>`;
  this.stage.append(this.panel);
  this.el=name=>this.panel.querySelector('[data-'+name+']');
  this.el('close').onclick=()=>this.close();
  this.el('filter').oninput=()=>this.list();
  this.el('all').onclick=()=>this.select(this.filtered.map(t=>t.id));
  this.el('none').onclick=()=>this.select([]);
  this.el('frame').onclick=()=>this.begin('selection');
  this.report=new NPCDiagnostics(this);
  this.el('report').onclick=()=>this.report.open();
  this.el('speed-form').onsubmit=e=>{
   e.preventDefault();
   this.send({operation:'speed',speedScale:this.el('speed').valueAsNumber});
  };
  this.el('add').onclick=()=>this.showSpawn(!this.el('spawn').hidden);
  this.el('spawn').onsubmit=e=>{
   e.preventDefault();
   this.begin('spawn');
  };
  this.el('auto').onchange=e=>this.send({operation:'automatic',value:e.target.checked});
  for(const [op,title] of [['enable','Включить'],['pause','Пауза'],['resume','Возобновить'],['disable','Отключить']]){
   this.el('actions').append(button(title,()=>this.send({operation:op,ids:[...this.ids]}),op==='enable'?'primary':'subtle'));
  }
  this.el('settings').ontoggle=()=>{if(this.el('settings').open)this.settings();};
  this.el('diagnostics').ontoggle=()=>this.diagnostics();
  this.el('zones').ontoggle=()=>this.changed();
 }
 get admin(){return this.getState()?.npcAdmin;}
 get zones(){return Object.values(this.admin?.config.zones||{}).filter(z=>z.floorId===this.floor());}
 send(npcEdit){
  if(!this.allowed()||!this.opened||this.context!==this.key())return false;
  const state=this.getState();
  // The largest roster exceeds the 16 KiB socket limit as hex strings.
  // Keep the edit atomic by sending the 16-byte identifiers as one block.
  if(npcEdit.ids?.length>400&&npcEdit.ids.length<=512&&npcEdit.ids.every(id=>/^[0-9a-f]{32}$/.test(id))){
   const {ids,...rest}=npcEdit;
   const bytes=ids.join('').replace(/../g,pair=>String.fromCharCode(parseInt(pair,16)));
   npcEdit={...rest,packedIds:btoa(bytes)};
  }
  const payload={sceneId:state.scene.id,previewRevision:state.previewRevision||0,npcEdit};
  if(new TextEncoder().encode(JSON.stringify(payload)).length>15000){this.toast('Слишком большая команда. Разделите группу на части');return false;}
  return this.queue('npcBehavior',payload);
 }
 showSpawn(hide=false){
  this.el('spawn').hidden=hide;
  if(!hide)this.el('amount').select();
 }
 spawn(bounds){
  if(!this.allowed()||!this.opened||this.context!==this.key())return;
  const state=this.getState(),count=this.el('amount').valueAsNumber;
  if(!Number.isInteger(count)||count<1||count>512)return this.toast('Введите целое число от 1 до 512');
  if(this.queue('npcSpawn',{sceneId:state.scene.id,floorId:this.floor(),previewRevision:state.previewRevision||0,
   token:{color:this.color},npcSpawn:{count,bounds,enable:this.el('enable').checked}})){
   this.showSpawn(true);this.toast('Отправлено на сервер · '+count+' токенов');
  }
 }
 key(){return JSON.stringify([this.getState()?.id,this.getState()?.scene?.id,this.floor()]);}
 open(id){
  if(!this.allowed()||!this.admin)return;
  this.close();this.opened=true;this.context=this.key();
  this.toggle.setAttribute('aria-pressed','true');this.panel.hidden=false;
  this.el('filter').value='';this.el('editor').replaceChildren();
  if(id)this.ids.add(id);
  this.refresh();this.changed();
 }
 close(){
  this.report.close();this.el('spawn').hidden=true;this.el('enable').checked=false;
  this.toggle.setAttribute('aria-pressed','false');
  this.opened=false;this.panel.hidden=true;this.mode='';this.gesture=null;this.draft=null;this.ids.clear();
  this.roster=[];this.filtered=[];this.rows=new Map();
  this.el('roster').replaceChildren();this.el('editor').replaceChildren();this.el('form').replaceChildren();
  this.changed();
 }
 sync(){
  if(!this.opened)return;
  if(!this.allowed()||this.context!==this.key()||!this.admin)this.close();else if(!this.report.minimized)this.refresh();
 }
 update(patch){
  if(!this.opened)return;
  if(patch.config){this.sync();return;}
  if(this.report.minimized)return;
  if(patch.temporary)this.count();
  for(const id of Object.keys(patch.statuses))this.status(id);
  this.diagnostics();
  if(this.ids.size===1||patch.temporary)this.changed();
 }
 count(){this.el('count').textContent='· '+(this.admin.temporary||[]).filter(z=>z.floorId===this.floor()).length;}
 refresh(){
  const cfg=this.admin.config;
  this.el('global').replaceChildren(
   button(cfg.paused?'Снять паузу сцены':'Пауза сцены',()=>this.send({operation:'pauseScene',value:!cfg.paused}),cfg.paused?'primary':'subtle'),
   button(cfg.editing?'Завершить правку':'Пауза для правки',()=>this.send({operation:'editScene',value:!cfg.editing}),cfg.editing?'primary':'subtle'));
  if(document.activeElement!==this.el('speed'))this.el('speed').value=cfg.speedScale||1;
  this.el('auto').checked=cfg.automatic;this.count();
  const list=this.el('zone-list');list.replaceChildren();
  for(const z of this.zones)list.append(button(z.name+' · вес '+z.weight,()=>this.editZone(z)));
  list.append(button('＋ Нарисовать зону',()=>this.begin('zone')));
  const state=this.getState();
  this.roster=Object.values(state.tokenCatalog||state.tokens||{}).filter(t=>t.floorId===this.floor()&&this.eligible(t));
  const live=new Set(this.roster.map(t=>t.id));
  for(const id of this.ids)if(!live.has(id))this.ids.delete(id);
  this.list();this.selectionChanged();this.diagnostics();this.changed();
 }
 list(){
  const query=this.el('filter').value.trim().toLocaleLowerCase('ru'),cfg=this.admin.config;
  const host=this.el('roster'),scroll=host.scrollTop;
  this.rows=new Map();host.replaceChildren();
  this.filtered=this.roster.filter(t=>(t.name+' '+(cfg.actors?.[t.id]?.settings.group||'')).toLocaleLowerCase('ru').includes(query));
  for(const t of this.filtered.slice(0,512)){
   const row=document.createElement('label'),check=document.createElement('input'),name=document.createElement('span'),note=document.createElement('small');
   check.type='checkbox';check.checked=this.ids.has(t.id);
   check.onchange=()=>{if(check.checked)this.ids.add(t.id);else this.ids.delete(t.id);this.selectionChanged();};
   const group=cfg.actors?.[t.id]?.settings.group;
   name.textContent=(t.name||t.id)+(group?' · '+group:'');row.append(check,name,note);
   this.rows.set(t.id,{check,note});host.append(row);this.status(t.id);
  }
  if(!this.filtered.length)host.append('На этаже нет подходящих NPC');
  if(this.filtered.length>512)host.append('Показаны первые 512. Уточните поиск');
  host.scrollTop=scroll;
 }
 status(id){
  const row=this.rows.get(id);if(!row)return;
  const status=this.admin.statuses[id],enabled=this.admin.config.actors?.[id]?.enabled;
  const text=status?.stop||status?.activity||(enabled?'Подготовка':'Отключён');
  if(row.note.textContent!==text)row.note.textContent=text;
  row.note.classList.toggle('npc-paused',!!status?.stop);
 }
 select(ids){
  if(ids.length>512){this.toast('Выберите до 512 NPC');return;}
  this.ids=new Set(ids);for(const [id,row] of this.rows)row.check.checked=this.ids.has(id);
  this.selectionChanged();
 }
 selectionChanged(){
  this.el('total').textContent='Выбрано '+this.ids.size+' из '+this.roster.length;
  for(const b of this.el('actions').children)b.disabled=!this.ids.size;
  if(this.el('settings').open)this.settings();
  this.changed();
 }
 settings(){
  const form=this.el('form');form.replaceChildren();
  if(!this.ids.size){form.append('Сначала выберите NPC');return;}
  const values=mixedSettings(this.admin,[...this.ids]),patch={},zones=this.zones;
  const grid=document.createElement('div');grid.className='npc-fields';
  for(const field of fields){
   const [key,title]=field,input=inputFor(field,values[key],zones);
   input.oninput=()=>{
    if(input.value==='__mixed__'||input.type==='number'&&!input.value){delete patch[key];return;}
    patch[key]=input.type==='number'?input.valueAsNumber:key==='assigned'?input.value==='true':input.value.trim();
   };
   grid.append(label(title,input));
  }
  const places=document.createElement('select');places.multiple=true;
  for(const z of zones)places.append(new Option(z.name,z.id,false,values.places?.includes(z.id)));
  places.onchange=()=>{patch.places=Array.from(places.selectedOptions,o=>o.value);};
  const info=document.createElement('small');info.textContent='На каждый новый маршрут NPC выбирает множитель в заданном диапазоне с шагом 0,1. Множитель сцены действует дополнительно.';
  const panic=document.createElement('small');panic.textContent='NPC реагирует на опасное действие рядом с исполнителем или целью и на опасный эффект у самого NPC. Радиус 0 отключает обе реакции. Без калибровки радиус измеряется в единицах карты.';
  const help=document.createElement('small');help.textContent='0 с после перехвата — ручная пауза до команды «Возобновить». Меняются только отредактированные поля.';
  const save=button('Применить к выбранным',null,'primary');save.type='submit';
  form.append(grid,info,panic,help);
  if(zones.length){
   form.append(label(values.places?'Назначенные места':'Назначенные места · разные',places));
   form.append(button('Очистить назначения',()=>{places.selectedIndex=-1;patch.places=[];}));
  }
  form.append(save);
  form.onsubmit=e=>{
   e.preventDefault();
   if(!Object.keys(patch).length){this.toast('Выберите поля для изменения');return;}
   if(('speedMin' in patch||'speedMax' in patch)&&(patch.speedMin??values.speedMin)>(patch.speedMax??values.speedMax)){
    this.toast('Минимальный множитель не может превышать максимальный');return;
   }
   this.send({operation:'settings',ids:[...this.ids],settings:patch});
  };
 }
 editZone(zone){
  const host=this.el('editor'),form=document.createElement('form'),grid=document.createElement('div');
  grid.className='npc-fields';host.replaceChildren(form);
  const fields=[['name','Название','text'],['weight','Вес',0,1000],['stayMin','От, с',0,86400],['stayMax','До, с',0,86400],
   ['activity','Занятие',[['stay','На месте'],['wander','Прогулка']]],['groups','Группы через запятую','text']];
  const inputs={};
  for(const field of fields){
   const key=field[0],value=key==='groups'?(zone.groups||[]).join(', '):zone[key];
   const input=inputFor(field,value);
   if(key==='groups')input.maxLength=1500;else input.required=true;
   grid.append(label(field[1],input));inputs[key]=input;
  }
  const read=()=>({...zone,name:inputs.name.value.trim(),weight:inputs.weight.valueAsNumber,
   stayMin:inputs.stayMin.valueAsNumber,stayMax:inputs.stayMax.valueAsNumber,activity:inputs.activity.value,
   groups:inputs.groups.value.split(',').map(g=>g.trim()).filter(Boolean)});
  const save=button('Сохранить зону',null,'primary');save.type='submit';
  const hint=document.createElement('small');hint.textContent='0–0 берёт время NPC. Пустой список разрешает все группы. Вес 0 оставляет только границу.';
  form.append(grid,hint,button('Изменить границы на карте',()=>this.begin('zone',read())),save);
  if(this.admin.config.zones?.[zone.id])form.append(button('Удалить зону',()=>{
   if(confirm('Удалить зону «'+zone.name+'» из назначений?')&&this.send({operation:'deleteZone',zoneId:zone.id}))host.replaceChildren();
  },'danger'));
  form.append(button('Отмена',()=>{host.replaceChildren();this.draft=null;this.changed();}));
  form.onsubmit=e=>{
   e.preventDefault();const z=read();
   if(z.stayMin>z.stayMax||!z.stayMin&&z.stayMax){this.toast('Укажите диапазон от 1 с или оставьте оба значения нулевыми');return;}
   if(this.send({operation:'zone',zone:z})){host.replaceChildren();this.draft=null;this.changed();}
  };
  this.draft=zone;this.changed();inputs.name.focus();
 }
 begin(mode,zone){
  if(!this.prepare())return;
  this.mode=mode;this.draft=zone;this.panel.hidden=true;
  if(this.report?.visible)this.report.panel.hidden=true;
  this.toast(mode==='spawn'?'Обведите место для '+this.el('amount').value+' токенов. Esc отменяет создание':mode==='selection'?'Обведите NPC рамкой. Esc отменяет выбор':'Обведите зону на карте. Esc отменяет действие');
  this.changed();
 }
 escape(){
  if(!this.opened)return false;
  if(this.report?.minimized)return false;
  if(!this.mode&&this.report?.visible){this.report.close();return true;}
  if(this.mode){
   this.gesture=null;this.mode='';this.panel.hidden=false;
   if(this.report?.visible)this.report.panel.hidden=false;
   this.changed();
  }else this.close();
  return true;
 }
 down(e,point){
  if(!this.mode||e.button!==0||!this.allowed())return false;
  this.gesture={pointerId:e.pointerId,start:point,current:point};return true;
 }
 move(e,point){
  if(this.gesture?.pointerId!==e.pointerId)return false;
  updateAssetArea(this.gesture,point,this.camera().scale);this.changed();return true;
 }
 up(e,point){
  if(!this.gesture||this.gesture.pointerId!==e.pointerId)return false;
  const g=this.gesture,mode=this.mode;if(point)this.move(e,point);
  this.escape();
  if(!point||!g.moved||!this.allowed()||this.context!==this.key())return true;
  const bounds=npcRectangle(g.start,g.current);
  if(mode==='spawn')this.spawn(bounds);
  else if(mode==='selection')this.select(npcInFrame(this.roster,bounds,t=>this.pose(this.getState().tokens?.[t.id]||this.getState().tokenCatalog?.[t.id]||t)));
  else this.editZone({...(this.draft||{id:'place_'+(crypto.randomUUID?.()||Date.now()),floorId:this.floor(),name:'',weight:5,stayMin:0,stayMax:0,activity:'stay'}),bounds});
  return true;
 }
 draw(ctx){
  if(!this.opened||this.report.minimized||!this.admin||this.context!==this.key())return;
  const scale=this.camera().scale;
  ctx.save();ctx.lineWidth=2/scale;ctx.setLineDash([6/scale,4/scale]);ctx.font=(12/scale)+'px sans-serif';
  const box=(b,color,name)=>{
   ctx.strokeStyle=color;ctx.strokeRect(b.left,b.top,b.right-b.left,b.bottom-b.top);
   if(name){ctx.fillStyle=color;ctx.fillText(name,b.left,b.top-4/scale);}
  };
  if(this.el('zones').open||this.mode==='zone'){
   for(const z of this.zones)if(z.id!==this.draft?.id)box(z.bounds,paint.accent,z.name);
   for(const z of this.admin.temporary||[])if(z.floorId===this.floor())box(z.bounds,paint.ok);
   if(this.draft)box(this.draft.bounds,paint.warning,this.draft.name);
  }
  if(this.gesture)box(npcRectangle(this.gesture.start,this.gesture.current),paint.warning);
  if(this.ids.size===1){
   const id=this.ids.values().next().value,status=this.admin.statuses[id],t=this.getState().tokens?.[id];
   if(t&&status?.goal&&t.floorId===this.floor()){
    const at=this.pose(t);ctx.strokeStyle=paint.accent;ctx.beginPath();ctx.moveTo(at.x,at.y);
    for(const point of status.path||[])ctx.lineTo(point.x,point.y);
    ctx.stroke();ctx.setLineDash([]);ctx.beginPath();ctx.arc(status.goal.x,status.goal.y,6/scale,0,Math.PI*2);ctx.stroke();
   }
  }
  ctx.restore();
 }
 diagnostics(){
  if(!this.el('diagnostics').open||!this.admin)return;
  const {work:w,scheduled,routes}=this.admin;
  this.el('work').textContent='Маршруты '+routes+' · в очереди решений '+scheduled+' · решений '+w.Decisions+' · повторов '+w.Retries+' · поисков '+w.Searches+' · графов '+w.GraphBuilds+' · проверок рёбер '+w.EdgeChecks+' · пар аур '+w.AuraPairs+' · расчётов обзора '+w.SightSchedules+' · пакетов маршрутов '+w.PlanMessages+' · записей '+w.PlanEntries;
 }
}
