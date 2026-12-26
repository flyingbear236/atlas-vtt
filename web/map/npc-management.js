import {avatarKey} from '../characters/appearance.js';
import {ThumbnailPool} from '../characters/thumbnail-pool.js';
import {rectangleArea} from './area-editor.js';
import {updateAssetArea} from '../scene/asset-selection.js';
import {NPCDiagnostics} from './npc-diagnostics.js';
import {groupsOf,groupNames,esc,icon,iconBtn,openNPCEditor} from './npc-editor.js';
import {NPCBrush,unpackMask} from './npc-brush.js';
import {bindBrushSize,stepBrushSize} from './brush-size.js';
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

export function npcActions(admin,ids){
 const resume=[],disable=[];
 for(const id of new Set(ids)){
  const actor=admin.config.actors?.[id];
  if(!actor?.enabled||(admin.statuses[id]?.manual??actor.manual))resume.push(id);
  if(actor?.enabled)disable.push(id);
 }
 return {resume,disable};
}

export function groupedRoster(cfg,roster,query){
 const q=query.trim().toLocaleLowerCase('ru'),groups=new Map(),filtered=[];
 for(const g of groupNames(cfg))if(g.toLocaleLowerCase('ru').includes(q))groups.set(g,[]);
 for(const t of roster){
  const names=groupsOf(cfg.actors?.[t.id]?.settings);
  if(q&&![t.name||t.id,...names].some(s=>s.toLocaleLowerCase('ru').includes(q)))continue;
  filtered.push(t);
  for(const name of names.length?names:['']){
   if(!groups.has(name))groups.set(name,[]);
   groups.get(name).push(t);
  }
 }
 return {groups,filtered};
}

export class NPCManagement{
 constructor(options){
  Object.assign(this,options);
  this.ids=new Set();this.collapsed=new Set();this.rows=new Map();this.masks=new Map();
  this.toggle=document.createElement('button');this.toggle.type='button';this.toggle.textContent='Симуляция NPC';
  this.toggle.className='gm npc-toggle';this.toggle.hidden=true;this.toggle.title='Живая сцена и поведение NPC';
  this.toggle.onclick=()=>this.report.minimized?this.report.setCompact(false):this.opened?this.close():this.open();
  this.stage.querySelector('.canvas-tools').append(this.toggle);
  this.panel=document.createElement('section');
  this.panel.className='npc-manager map-tool-panel';this.panel.hidden=true;
  this.panel.innerHTML=`
   <div class="npc-home" data-home>
    <div class="scene-control">
     <button class="scene-text" data-action="global" title="Настройки симуляции NPC">
      <span class="state-line"><span data-dot class="dot"></span><span data-state></span></span><small data-active></small>
     </button>
     <button data-speed class="speed-chip" data-action="global" title="Настройки симуляции NPC"></button>
     <button class="simulation-switch" data-action="pause" role="switch" aria-label="Симуляция NPC всей сцены" title="Индивидуальные настройки сохраняются"></button>
     ${iconBtn('close','x','Закрыть панель')}
    </div>
    <button data-action="endEdit" hidden>Завершить правку карты</button>
    <div class="dock-subnav"><button data-action="npc"></button><button data-action="zones"></button></div>
    <section class="npc-page" data-list>
     <div class="dock-tools">
      <div class="row"><input type="search" data-filter placeholder="Имя или группа" aria-label="Имя или группа"><button data-action="spawn">+ NPC</button><button data-action="new">+ Группа</button></div>
      <div class="list-meta"><span class="select-count" data-total></span><div class="spacer"></div><button data-action="all"></button><button data-action="none">Снять выбор</button></div>
     </div>
     <div class="roster-scroll" data-scroll><div data-entry></div><div class="roster" data-roster></div></div>
     <div class="dock-bottom"><div class="selection-bar">
      <div class="selection-actions"><button data-action="resume" class="primary"></button><button data-action="disable" class="danger-fill"></button></div>
      <button data-action="behavior" class="behavior-open">${icon('gear')} Настроить поведение</button>
     </div></div>
    </section>
    <section class="npc-page" data-places hidden>
     <div class="zone-top"><strong data-zone-title></strong><button data-action="draw" class="primary">+ Нарисовать зону</button></div>
     <div class="roster-scroll"><div class="zone-list" data-zone-list></div><div class="temp-row"><span class="dot" data-temp-dot></span><span data-count></span><div class="spacer"></div><button class="quiet" data-action="global">Настроить</button></div></div>
    </section>
    <div class="panel-footer"><span class="floor-note" data-floor></span><div class="spacer"></div><button data-action="report">Диагностика ↗</button></div>
   </div>
   <form class="npc-inspector" data-inspector hidden></form>`;
  this.el=name=>this.panel.querySelector('[data-'+name+']');
  this.action=name=>this.panel.querySelector('[data-action="'+name+'"]');
  this.inspector=this.el('inspector');
  this.modal=document.createElement('dialog');this.modal.className='npc-modal';this.modal.setAttribute('aria-labelledby','npcModalTitle');
  this.dialog=document.createElement('form');this.modal.append(this.dialog);
  this.modal.oncancel=e=>{e.preventDefault();this.escape();};
  this.modal.onclick=e=>{if(e.target===this.modal)this.endEditor();};
  this.help=document.createElement('div');this.help.className='npc-help';this.help.hidden=true;
  this.help.textContent='Ctrl + ЛКМ и перетаскивание — выбрать NPC рамкой';
  const template=document.createElement('template');template.innerHTML=`<div class="npc-drawing" data-drawing hidden><div class="draw-toolbar-row"><strong data-drawText></strong><button class="iconbtn quiet" data-cancelDrawing title="Отмена · Esc" aria-label="Отменить рисование">×</button></div><div data-brushTools class="map-brush-panel"><label>Кисть <input data-brushSize type="range" min="4" max="160" value="48"><output data-brushValue>48</output><span>ЛКМ</span></label><label>Ластик <input data-eraserSize type="range" min="4" max="160" value="32"><output data-eraserValue>32</output><span>ПКМ</span></label><div class="brush-toolbar-actions"><button data-action="clearBrush" title="Очистить нарисованную область">Очистить</button><button data-finishBrush class="primary" data-action="finishBrush">Готово</button></div></div></div>`;
  this.tools=template.content.firstElementChild;
  this.tool=k=>this.tools.querySelector('[data-'+k+']');
  this.tool('cancelDrawing').onclick=()=>this.escape();
  for(const name of ['brush','eraser']){
   const field=name+'Size',slider=this.tool(field);
   this[field]=Number(slider.value);
   bindBrushSize(this,field,slider,this.tool(name+'Value'));
  }
  this.tools.querySelector('[data-action=clearBrush]').onclick=()=>{if(this.pendingSpawn)return;this.brush=new NPCBrush();this.changed();};
  this.tool('finishBrush').onclick=()=>this.finishBrush();
  this.stage.append(this.panel,this.tools,this.help);document.body.append(this.modal);
  this.report=new NPCDiagnostics(this);
  this.el('filter').oninput=()=>this.list();
  this.el('home').onclick=e=>this.click(e);
  this.el('home').onchange=e=>{
   const d=e.target.dataset;
   if(d.select)this.pick([d.select],e.target.checked);
   if(d.group!==undefined)this.pick(this.groups.get(d.group).map(t=>t.id),e.target.checked);
  };
  this.el('scroll').onscroll=()=>this.paintRows();
  this.resize=new ResizeObserver(()=>this.paintRows());
 }
 get admin(){return this.getState()?.npcAdmin;}
 get zones(){return Object.values(this.admin?.config.zones||{}).filter(z=>z.floorId===this.floor());}
 get floorName(){return this.getState()?.floors?.[this.floor()]?.name||'Текущий этаж';}
 get canFrame(){return this.opened&&!this.mode&&!this.editor&&!this.placeTab&&!this.report.visible&&!this.panel.hidden;}
 key(){return JSON.stringify([this.getState()?.id,this.getState()?.scene?.id,this.floor()]);}
 open(id){
  if(!this.allowed()||!this.admin)return;
  this.close();this.opened=true;this.context=this.key();
  this.avatars=new ThumbnailPool(this.avatar);
  this.toggle.setAttribute('aria-pressed','true');this.panel.hidden=false;
  this.el('filter').value='';this.placeTab=false;
  if(id)this.ids.add(id);
  this.refresh();this.resize.observe(this.el('scroll'));
 }
 close(){
  this.avatars?.destroy();this.avatars=null;
  this.report.close();this.toggle.setAttribute('aria-pressed','false');
  this.opened=false;this.panel.hidden=true;this.mode='';this.cursor=this.gesture=this.draft=this.brush=this.pendingSpawn=null;this.ids.clear();
  this.help.hidden=this.tools.hidden=true;this.resize.disconnect();
  this.roster=[];this.filtered=[];this.byID=null;this.activeIDs=new Set();this.manualIDs=new Set();this.rows.clear();this.groups=null;this.lines=null;this.collapsed.clear();this.masks.clear();
  this.el('roster').replaceChildren();this.el('entry').replaceChildren();this.el('zone-list').replaceChildren();
  this.endEditor();this.changed();
 }
 edit(kind,draft){
  this.gesture=null;this.editor=kind;this.help.hidden=true;
  this.inspector.hidden=kind==='global'||kind==='spawn';this.el('home').hidden=!this.inspector.hidden;
  if(kind==='zone'){
   this.previewZone={...draft,image:draft.mask?unpackMask(draft.mask):null};
   this.changed();
  }
  openNPCEditor(this,kind,draft);
 }
 endEditor(){
  if(this.previewZone){this.previewZone=null;this.changed();}
  this.modal.close();this.editor='';
  for(const root of [this.dialog,this.inspector]){
   root.onkeydown=root.onclick=root.onchange=root.oninput=root.onsubmit=null;root.replaceChildren();
  }
  this.inspector.hidden=true;this.el('home').hidden=false;
  this.help.hidden=!this.canFrame;
 }
 showSpawn(){this.edit('spawn');}
 sync(){
  if(!this.opened)return;
  if(!this.allowed()||this.context!==this.key()||!this.admin)this.close();else if(!this.report.minimized)this.refresh();
 }
 update(patch){
  if(!this.opened)return;
  if(patch.config){this.sync();return;}
  if(this.report.minimized)return;
  if(patch.temporary)this.count();
  let buttonsChanged=false;
  for(const id of Object.keys(patch.statuses)){
   const manual=this.manualIDs.has(id);
   this.trackState(id);
   if(this.ids.has(id)&&manual!==this.manualIDs.has(id))buttonsChanged=true;
   this.status(id);
  }
  if(buttonsChanged)this.buttons();
  this.sceneInfo();
  if(this.ids.size===1||patch.temporary)this.changed();
 }
 trackState(id){
  const actor=this.admin.config.actors?.[id],status=this.admin.statuses[id];
  const manual=status?.manual??actor?.manual;
  if(manual)this.manualIDs.add(id);else this.manualIDs.delete(id);
  if(actor?.enabled&&!manual&&!status?.stop)this.activeIDs.add(id);else this.activeIDs.delete(id);
 }
 sceneInfo(){
  const cfg=this.admin.config,battle=this.getState().initiative?.inCombat;
  const stopped=cfg.paused||battle||cfg.editing;
  const active=stopped?0:this.activeIDs.size,enabled=this.enabled;
  const msg='Вся сцена · работают '+active+' из '+enabled+' включённых'+(battle?' · бой':cfg.editing?' · правка карты':'');
  if(this.el('active').textContent!==msg)this.el('active').textContent=msg;
  const dot=this.el('dot'),cls='dot'+(cfg.paused?' off':stopped?' pause':'');
  if(dot.className!==cls)dot.className=cls;
 }
 count(){
  const cfg=this.admin.config,total=(this.admin.temporary||[]).filter(z=>z.floorId===this.floor()).length;
  this.el('temp-dot').className='dot'+(cfg.automatic?'':' off');
  this.el('count').textContent=cfg.automatic?'Временные места · '+total+' из '+(cfg.temporary?.count??5):'Временные места выключены';
 }
 refresh(){
  const cfg=this.admin.config,state=this.getState();
  this.enabled=0;this.activeIDs.clear();this.manualIDs.clear();
  for(const [id,a] of Object.entries(cfg.actors||{})){
   if(a.enabled)this.enabled++;
   this.trackState(id);
  }
  this.sceneInfo();this.count();
  this.action('endEdit').hidden=!cfg.editing;
  this.el('state').textContent=cfg.paused?'Симуляция выключена':'Симуляция включена';
  this.el('speed').textContent='×'+(cfg.speedScale||1).toLocaleString('ru');
  this.action('pause').setAttribute('aria-checked',String(!cfg.paused));
  this.roster=Object.values(state.tokenCatalog||state.tokens||{}).filter(t=>t.floorId===this.floor()&&this.eligible(t));
  const live=this.byID=new Map(this.roster.map(t=>[t.id,t]));
  for(const id of this.ids)if(!live.has(id))this.ids.delete(id);
  this.el('floor').textContent=this.floorName+' · NPC '+this.roster.length;
  this.action('npc').textContent='NPC · '+this.roster.length;
  this.action('zones').textContent='Зоны интереса · '+this.zones.length;
  this.el('zone-title').textContent='Зоны интереса · '+this.floorName;
  this.el('zone-list').innerHTML=this.zones.map(z=>`<button class="zone-row" data-action="zone" data-id="${esc(z.id)}">
   <span class="zone-icon">${icon('zone')}</span><span class="zone-text"><strong>${esc(z.name)}</strong>
   <small>Вес ${z.weight} · ${z.activity==='stay'?'На месте':'Прогулка'}${z.groups?.length?' · '+esc(z.groups.join(', ')):''}</small></span>${icon('edit')}</button>`).join('')||'<p class="empty">На этаже пока нет зон интереса</p>';
  for(const [id,item] of this.masks)if(item.data!==cfg.zones?.[id]?.mask)this.masks.delete(id);
  this.tab(this.placeTab);
 }
 tab(places){
  if(this.placeTab!==places)this.gesture=null;
  this.placeTab=places;
  this.action('zones').classList.toggle('selected',places);this.action('npc').classList.toggle('selected',!places);
  this.el('list').hidden=places;this.el('places').hidden=!places;this.help.hidden=!this.canFrame;
  if(!places)this.list();
  this.changed();
 }
 click(e){
  const b=e.target.closest('button');if(!b)return;
  const {action,id,name}=b.dataset;
  switch(action){
   case 'close':this.close();break;
   case 'global':this.edit('global');break;
   case 'endEdit':this.send({operation:'editScene',value:false});break;
   case 'pause':this.send({operation:'pauseScene',value:!this.admin.config.paused});break;
   case 'report':this.report.open();this.help.hidden=true;break;
   case 'npc':case 'zones':this.tab(action==='zones');break;
   case 'draw':this.begin('zone');break;
   case 'zone':this.edit('zone',this.admin.config.zones[id]);break;
   case 'spawn':this.showSpawn();break;
   case 'new':this.editGroup();break;
   case 'rename':this.editGroup(name,b);break;
   case 'collapse':
    if(this.collapsed.has(name))this.collapsed.delete(name);else this.collapsed.add(name);
    this.list();break;
   case 'pick':this.pick([id],!this.ids.has(id));break;
   case 'center':this.center(id);break;
   case 'all':this.select(this.allSelected?[]:this.filtered.map(t=>t.id));break;
   case 'none':this.select([]);break;
   case 'behavior':if(this.ids.size)this.edit('behavior');break;
   case 'resume':case 'disable':{
    const ids=npcActions(this.admin,this.ids)[action];
    if(ids.length)this.send({operation:action,ids});
    break;
   }
  }
 }
 editGroup(old,anchor){
  const host=this.el('entry'),ids=[...this.ids];
  const input=document.createElement('input');input.type='text';input.className='group-edit';input.maxLength=80;
  input.placeholder='Название новой группы';input.setAttribute('aria-label',old?'Название группы':input.placeholder);input.value=old||'';
  if(anchor)anchor.replaceWith(input);else{
   host.className='group-header';host.replaceChildren(input);this.el('scroll').scrollTop=0;
  }
  let done=false;
  const finish=save=>{
   if(done)return;
   const name=input.value.trim();
   if(save&&name!==old){
    if(!name||name.includes(',')||groupNames(this.admin.config).includes(name)){
     this.toast('Укажите уникальное название без запятой');input.focus();return;
    }
    if(!this.send(old?{operation:'renameGroup',group:old,name}:{operation:'createGroup',name,ids}))return;
    if(old&&this.collapsed.delete(old))this.collapsed.add(name);
    this.el('filter').value='';
   }
   done=true;host.replaceChildren();host.className='';this.list();
  };
  input.onkeydown=e=>{
   if(['Enter','Escape'].includes(e.key)){e.preventDefault();e.stopPropagation();finish(e.key==='Enter');}
  };
  input.onblur=()=>finish(!!old&&!!input.value.trim()&&!groupNames(this.admin.config).includes(input.value.trim()));
  input.focus();input.select();
 }
 list(){
  const {groups,filtered}=groupedRoster(this.admin.config,this.roster,this.el('filter').value);
  this.groups=groups;this.filtered=filtered;
  this.lines=[];let y=0;
  for(const [name,members] of groups){
   this.lines.push({name,y});y+=37;
   if(!this.collapsed.has(name))for(const t of members){this.lines.push({token:t,y});y+=53;}
  }
  this.el('roster').style.height=y+'px';
  this.paintRows(true);this.buttons();
 }
 // Keep duplicate appearances in sync without building up to 512 × 32 rows.
 paintRows(force=false){
  if(!this.lines||!this.opened)return;
  const scroll=this.el('scroll'),host=this.el('roster');
  const top=scroll.scrollTop-80,bottom=top+scroll.clientHeight+200;
  let lo=0,hi=this.lines.length;
  while(lo<hi){const mid=(lo+hi)>>1;if(this.lines[mid].y<top)lo=mid+1;else hi=mid;}
  let end=lo;while(end<this.lines.length&&this.lines[end].y<bottom)end++;
  if(!force&&this.first===lo&&this.end===end)return;
  this.first=lo;this.end=end;this.rows.clear();
  host.innerHTML=this.lines.slice(lo,end).map(({token:t,name,y})=>{
   if(!t){
    const g=esc(name),closed=this.collapsed.has(name),count=this.groups.get(name).length;
    return `<div class="group-header" style="top:${y}px">
     <input type="checkbox" aria-label="Выбрать группу ${g||'Без группы'}" data-group="${g}" ${count?'':'disabled'}>
     <button class="group-toggle" data-action="collapse" data-name="${g}" aria-expanded="${!closed}" title="${closed?'Развернуть':'Свернуть'}">${icon('chevron')}</button>
     ${name?'<button class="group-title" data-action="rename" title="Переименовать группу" data-name="'+g+'">'+g+'</button>':'<span class="group-title">Без группы</span>'}
     <span class="group-count">· ${count}</span></div>`;
   }
   const id=esc(t.id),title=esc(t.name||t.id);
   return `<div class="npc-row" style="top:${y}px" data-npc-row="${id}">
    <input type="checkbox" data-select="${id}" aria-label="Выбрать ${title}">
    <span class="npc-avatar">${esc((t.name||'?')[0])}</span>
    <button class="npc-name" data-action="pick" data-id="${id}" title="${title}"><strong>${title}</strong></button>
    <span class="npc-status"><span class="dot"></span><span class="status-text"></span></span>
    ${iconBtn('center','search','Центрировать на '+t.name,'data-id="'+id+'"')}</div>`;
  }).join('')||(!this.lines.length?'<p class="empty">На этаже нет подходящих NPC</p>':'');
  const images=new Map();
  for(const row of host.querySelectorAll('[data-npc-row]')){
   const id=row.dataset.npcRow;
   if(!this.rows.has(id))this.rows.set(id,[]);
   this.rows.get(id).push(row);
   const token=this.byID.get(id),frame=row.querySelector('.npc-avatar');
   frame.style.backgroundColor=token?.color||this.color;
   const key=avatarKey(token?.asset,token?.appearance);
   if(key){
    const image=document.createElement('img');
    image.alt='';frame.append(image);
    if(!images.has(key))images.set(key,[]);
    images.get(key).push(image);
   }
  }
  this.avatars?.sync(images);
  for(const id of this.rows.keys())this.status(id);
  this.checks();
 }
 status(id){
  const rows=this.rows.get(id);if(!rows)return;
  const a=this.admin.config.actors?.[id],s=this.admin.statuses[id],manual=s?.manual??a?.manual;
  const text=!a?.enabled?'Выключен':this.getState().initiative?.inCombat?'Бой':this.admin.config.paused?'Сцена выключена':manual?'Вручную':s?.stop||s?.activity||'Подготовка';
  const kind=!a?.enabled?'off':manual||s?.stop||this.admin.config.paused||this.getState().initiative?.inCombat?'pause':'run';
  for(const row of rows){
   const note=row.querySelector('.npc-status');
   if(note.lastElementChild.textContent!==text)note.lastElementChild.textContent=text;
   note.title=s?.stop||text;note.className='npc-status '+kind;note.firstElementChild.className='dot '+kind;
  }
 }
 pick(ids,on){
  const next=new Set(this.ids);
  for(const id of ids)if(on)next.add(id);else next.delete(id);
  this.select([...next]);
 }
 select(ids){
  if(ids.length>512){this.checks();this.toast('Выберите до 512 NPC');return;}
  this.ids=new Set(ids);this.checks();this.buttons();this.changed();
 }
 checks(){
  for(const [id,rows] of this.rows)for(const row of rows){
   const on=this.ids.has(id);row.querySelector('input').checked=on;row.classList.toggle('selected',on);
  }
  for(const box of this.el('roster').querySelectorAll('[data-group]')){
   const members=this.groups.get(box.dataset.group),n=members.filter(t=>this.ids.has(t.id)).length;
   box.checked=n>0&&n===members.length;box.indeterminate=n>0&&n<members.length;
  }
 }
 buttons(){
  this.el('total').textContent=this.ids.size+' из '+this.roster.length+' выбрано';
  this.allSelected=this.filtered.length>0&&this.filtered.every(t=>this.ids.has(t.id));
  this.action('all').textContent=this.allSelected?'Снять всё':'Выбрать все';
  this.action('none').hidden=!this.ids.size||this.allSelected;
  const sets=npcActions(this.admin,this.ids);
  for(const op of ['resume','disable']){
   const b=this.action(op);b.textContent=(op==='resume'?'Возобновить ':'Выключить ')+sets[op].length;b.disabled=!sets[op].length;
  }
  const b=this.action('behavior');b.disabled=!this.ids.size;b.classList.toggle('primary',!!this.ids.size);
 }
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
 begin(mode,draft){
  if(!this.prepare())return;
  this.endEditor();this.mode=mode;this.draft=draft;this.gesture=null;
  this.panel.hidden=true;this.help.hidden=true;this.tools.hidden=false;
  this.brush=new NPCBrush(mode==='zone'?draft:null);
  this.tool('drawText').textContent=mode==='zone'?'Зона интереса':'Разместить NPC · '+draft.count;
  this.tool('finishBrush').disabled=false;
  this.tool('finishBrush').textContent=mode==='zone'?'Готово':'Создать '+draft.count+' токенов';
  this.changed();
 }
 stopDrawing(){
  this.brush=this.gesture=this.cursor=this.draft=this.pendingSpawn=null;this.mode='';
  this.panel.hidden=false;this.tools.hidden=true;this.help.hidden=!this.canFrame;this.changed();
 }
 spawnReceipt(cmd,error){
  if(!this.pendingSpawn||cmd.sceneId!==this.getState()?.scene?.id||cmd.floorId!==this.floor()||cmd.npcSpawn.mask!==this.pendingSpawn.mask)return;
  this.pendingSpawn=null;
  if(error){
   this.tool('finishBrush').disabled=false;
   this.tool('finishBrush').textContent='Создать '+this.draft.count+' токенов';
  }else this.stopDrawing();
 }
 finishBrush(){
  if(this.pendingSpawn)return;
  const area=this.brush.record();if(!area)return this.toast('Закрасьте область кистью');
  const draft=this.draft;
  if(this.mode==='spawn'){
   if(!this.allowed()||!this.opened||this.context!==this.key())return;
   const state=this.getState(),npcSpawn={...draft,...area};
   if(new TextEncoder().encode(JSON.stringify(npcSpawn)).length>15000)return this.toast('Слишком много групп. Уменьшите выбор');
   if(this.queue('npcSpawn',{sceneId:state.scene.id,floorId:this.floor(),previewRevision:state.previewRevision||0,
    token:{color:this.color},npcSpawn})){
    this.pendingSpawn=npcSpawn;
    const finish=this.tool('finishBrush');finish.disabled=true;finish.textContent='Создание…';
   }
  }else{
   this.stopDrawing();
   this.edit('zone',{...(draft||{id:'place_'+(crypto.randomUUID?.()||Date.now()),floorId:this.floor(),name:'',weight:5,stayMin:0,stayMax:0,activity:'wander'}),...area});
  }
 }
 escape(){
  if(!this.opened||this.report.minimized)return false;
  const picker=(this.modal.open?this.dialog:this.inspector).querySelector('.group-picker-trigger[aria-expanded=true]');
  if(picker){picker.click();return true;}
  if(this.report.visible){this.report.close();this.help.hidden=!this.canFrame;}
  else if(this.mode){
   const {mode,draft}=this;this.stopDrawing();
   if(draft)this.edit(mode,draft);
  }else if(this.gesture){this.gesture=null;this.changed();}
  else if(this.editor)this.endEditor();
  else this.close();
  return true;
 }
 resizeBrush(e){
  if(!this.mode||this.pendingSpawn)return false;
  const g=this.gesture,erase=!!(e.buttons&2)||!!g?.erase;
  stepBrushSize(this,erase?'eraserSize':'brushSize',e.deltaY);
  if(g?.erase&&g.current===g.start)g.resized=true;
  if(this.cursor)this.cursor.erase=erase;
  this.changed();return true;
 }
 down(e,point){
  if(this.pendingSpawn)return true;
  if(this.gesture||!this.allowed()||!(this.mode||this.canFrame))return false;
  if(e.button!==0&&!(this.mode&&e.button===2))return false;
  if(!this.mode&&!e.ctrlKey&&!e.metaKey)return false;
  this.gesture={pointerId:e.pointerId,start:point,current:point,erase:e.button===2,base:e.shiftKey?[...this.ids]:[]};
  if(this.mode)this.move(e,point);
  return true;
 }
 move(e,point,release=false){
  const g=this.gesture;
  if(g&&g.pointerId!==e.pointerId)return false;
  if(this.mode){
   const erase=g?.erase??!!(e.buttons&2);
   this.cursor={...point,erase};
   if(g){
    const scale=this.camera().scale;
    const waiting=erase&&g.current===g.start&&Math.hypot(point.x-g.start.x,point.y-g.start.y)*scale<3;
    if(!waiting||release&&!g.resized){
     this.brush.stroke(g.current,point,(erase?this.eraserSize:this.brushSize)/(2*scale),erase);
     g.current=point;
    }
   }
  }else if(g)updateAssetArea(g,point,this.camera().scale);
  else return false;
  this.changed();return !!g;
 }
 up(e,point){
  const g=this.gesture;if(!g||g.pointerId!==e.pointerId)return false;
  if(point)this.move(e,point,true);
  if(this.cursor)this.cursor.erase=false;
  this.gesture=null;this.changed();
  if(!point||this.mode||!this.allowed()||this.context!==this.key())return true;
  const state=this.getState(),pose=t=>this.pose(state.tokens?.[t.id]||state.tokenCatalog?.[t.id]||t);
  if(g.moved){
   const ids=npcInFrame(this.roster,npcRectangle(g.start,g.current),pose);
   this.select([...new Set([...g.base,...ids])]);
  }else{
   const hit=this.roster.findLast(t=>{const p=pose(t);return Math.hypot(p.x-point.x,p.y-point.y)<=t.size/2;});
   if(hit)this.select([...new Set([...g.base,hit.id])]);
  }
  return true;
 }
 draw(ctx){
  if(!this.opened||this.report.minimized||!this.admin||this.context!==this.key())return;
  const scale=this.camera().scale;
  ctx.save();ctx.lineWidth=2/scale;ctx.setLineDash([6/scale,4/scale]);ctx.font=(12/scale)+'px sans-serif';
  const box=(b,color,name,image)=>{
   ctx.strokeStyle=color;ctx.fillStyle=color;
   if(image){
    ctx.save();ctx.globalAlpha=.46;ctx.drawImage(image,b.left,b.top,b.right-b.left,b.bottom-b.top);ctx.restore();
   }else ctx.strokeRect(b.left,b.top,b.right-b.left,b.bottom-b.top);
   if(name)ctx.fillText(name,b.left,b.top-4/scale);
  };
  if(this.placeTab){
   for(const z of this.zones)if(z.id!==this.draft?.id&&z.id!==this.previewZone?.id){
    if(z.mask&&!this.masks.has(z.id))this.masks.set(z.id,{data:z.mask,image:unpackMask(z.mask)});
    box(z.bounds,paint.accent,z.name,this.masks.get(z.id)?.image);
   }
   if(this.previewZone)box(this.previewZone.bounds,paint.warning,this.previewZone.name,this.previewZone.image);
   for(const z of this.admin.temporary||[])if(z.floorId===this.floor())box(z.bounds,paint.ok);
  }
  if(this.brush?.bounds)box(this.brush.bounds,paint.accent,'',this.brush.canvas);
  if(this.mode&&this.cursor){
   const {x,y,erase}=this.cursor,radius=(erase?this.eraserSize:this.brushSize)/(2*scale);
   ctx.strokeStyle=erase?'#ff9e9e':paint.accent;ctx.setLineDash([]);ctx.beginPath();ctx.arc(x,y,radius,0,Math.PI*2);ctx.stroke();
  }else if(this.gesture?.moved){
   const b=npcRectangle(this.gesture.start,this.gesture.current);
   box(b,paint.accent);ctx.fillStyle='#ffb75a30';ctx.fillRect(b.left,b.top,b.right-b.left,b.bottom-b.top);
  }
  if(!this.mode&&!this.placeTab&&this.ids.size){
   ctx.strokeStyle=paint.accent;ctx.setLineDash([]);ctx.beginPath();
   const state=this.getState();
   for(const id of this.ids){
    const t=state.tokens?.[id]||this.byID.get(id);if(!t)continue;
    const p=this.pose(t),r=t.size/2+4/scale;
    ctx.moveTo(p.x+r,p.y);ctx.arc(p.x,p.y,r,0,2*Math.PI);
   }
   ctx.stroke();ctx.setLineDash([6/scale,4/scale]);
  }
  if(!this.placeTab&&!this.mode&&this.ids.size===1){
   const id=this.ids.values().next().value,status=this.admin.statuses[id],t=this.getState().tokens?.[id];
   if(t&&status?.goal&&t.floorId===this.floor()){
    const at=this.pose(t);ctx.strokeStyle=paint.accent;ctx.beginPath();ctx.moveTo(at.x,at.y);
    for(const point of status.path||[])ctx.lineTo(point.x,point.y);
    ctx.stroke();ctx.setLineDash([]);ctx.beginPath();ctx.arc(status.goal.x,status.goal.y,6/scale,0,Math.PI*2);ctx.stroke();
   }
  }
  ctx.restore();
 }
}
