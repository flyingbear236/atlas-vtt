import {tabs as settingsPages} from './settings-pages.js';

// The workspace changes navigation only. Permissions and combat state come from the server.
const $=id=>document.getElementById(id);
export const sections={
 build:['media','obstacles','transitions','bestiary','presets'],
 game:['combat','bestiary','presets','npc'],
 player:['actors','combat']
};
const labels={media:'Карта и слои',obstacles:'Стены',transitions:'Переходы',bestiary:'Бестиарий',presets:'Объекты',npc:'Симуляция NPC',combat:'Бой',members:'Участники',actors:'Персонажи',sheet:'Чарлист',properties:'Свойства объекта',areas:'Области воздействия'};
const mediaWidthKey='atlas-explorer-width-v1';
const widthKey='atlas-inspector-width-v1',modeKey='atlas-workspace-mode-v1';
function load(key){try{return localStorage.getItem(key);}catch{return null;}}
function save(key,value){try{localStorage.setItem(key,value);}catch{}}
export function dockSize(width,viewport,media=false){
 if(media){
  const max=Math.max(0,viewport<=850?viewport-20:Math.min(Math.floor(viewport*.56),viewport-260));
  const min=Math.min(478,max);
  return {width:Math.max(min,Math.min(max,Math.round(width))),min,max,collapse:width<=min-48};
 }
 const max=Math.max(0,viewport<=800?Math.min(592,viewport-20):Math.min(900,Math.floor(viewport*.7),viewport-260));
 const min=Math.min(238,max);
 return {width:Math.max(min,Math.min(max,Math.round(width))),min,max,collapse:width<=min-48};
}
export function canPickActor(token,gm,userId,preview){
 return !!token&&(gm||!token.hidden&&(preview||!!userId&&!!token.ownerIds?.includes(userId)));
}
export function sheetAvailable(token,gm,userId,preview,active){
 return canPickActor(token,gm,userId,preview)&&(gm||!!token.characterInstanceId&&(!preview||token.id===active));
}
// An owned offscreen locator can lack a character ID until the server confirms activation.
export function combatFocusTarget(state,id,token,gm,floor){
 const turn=state?.initiative;
 if(!id||!turn?.entries?.some(e=>e.tokenId===id))return null;
 const position=token||(turn.active===id?turn.activePosition:null);
 if(!position||!Number.isFinite(position.x)||!Number.isFinite(position.y)||!gm&&position.hidden)return null;
 const activate=!gm&&!state.playerPreview&&canPickActor(token,false,state.you?.id,false);
 if(!gm&&!activate&&position.floorId!==floor)return null;
 return {position,activate,openSheet:sheetAvailable(token,gm,state.you?.id,state.playerPreview,state.activeTokenId)};
}
const geometryModes=[['walls','Стены'],['movement','Проходимость'],['render','Границы']];
export class GeometryFloorGrid{
 constructor(select){
  this.root=document.createElement('div');
  this.root.className='geometry-floor-grid';
  this.root.setAttribute('role','group');
  this.root.setAttribute('aria-label','Этаж и инструмент');
  this.root.onclick=event=>{
   const cell=event.target.closest('button[data-geometry-mode]');
   if(cell)select(cell.dataset.geometryFloor,cell.dataset.geometryMode);
  };
 }
 update(floors,current,mode){
  const key=JSON.stringify(floors.map(f=>[f.id,f.name]));
  if(key!==this.key){
   this.key=key;
   this.active=null;
   this.root.replaceChildren(...floors.map(f=>{
    const row=document.createElement('div'),name=document.createElement('span');
    row.className='geometry-floor-row';
    name.title=name.textContent=f.name;
    row.append(name);
    for(const [kind,label] of geometryModes){
     const cell=document.createElement('button');
     cell.type='button';
     cell.dataset.geometryFloor=f.id;
     cell.dataset.geometryMode=kind;
     if(kind==='movement')cell.append('Проходи',document.createElement('wbr'),'мость');
     else cell.textContent=label;
     cell.title=f.name+' · '+(kind==='render'?'Границы отрисовки':label);
     cell.setAttribute('aria-label',cell.title);
     cell.setAttribute('aria-pressed','false');
     row.append(cell);
    }
    return row;
   }));
  }
  if(this.active?.dataset.geometryFloor===current&&this.active.dataset.geometryMode===mode)return;
  this.active?.setAttribute('aria-pressed','false');
  const row=this.root.children[floors.findIndex(f=>f.id===current)];
  this.active=row?.children[1+geometryModes.findIndex(([id])=>id===mode)];
  if(!this.active)return;
  this.active.setAttribute('aria-pressed','true');
  const top=row.offsetTop,bottom=top+row.offsetHeight;
  if(top<this.root.scrollTop)this.root.scrollTop=top;
  else if(bottom>this.root.scrollTop+this.root.clientHeight)this.root.scrollTop=bottom-this.root.clientHeight;
 }
}

export class PanelHistory {
 constructor(role){this.reset(role);}
 reset(role){
  this.role=role;this.current='';this.previous=role==='player'?'actors':role==='build'?'media':'bestiary';
  this.last=this.previous;
 }
 show(name){
  if(name!=='sheet'&&name!=='properties')this.previous=name;
  this.current=this.last=name;
 }
 close(){this.current='';}
 forgetSelection(){
  if(this.last==='sheet'||this.last==='properties')this.last=this.previous;
 }
}

export class SceneWorkspace {
 constructor({buttons,frames,leave,canSwitch,switchTools,getSelection,restore,setup}){
  Object.assign(this,{buttons,frames,leave,canSwitch,switchTools,getSelection,restore,setup});
  this.mode=load(modeKey)==='build'?'build':'game';
  this.history=new PanelHistory(this.mode);
  this.savedViews=new Map();
  this.dock=$('sceneDock');this.edge=$('panelEdge');this.handle=$('sidebarResize');
  this.width=Number(load(widthKey))||360;
  this.mediaWidth=Number(load(mediaWidthKey))||620;
  this.tabs=$('sceneTabs');
  for(const [name,b] of Object.entries(buttons)){
   b.dataset.panel=name;
   if(name!=='members'&&name!=='areas'){
    b.classList.add('scene-tab');b.title=labels[name];b.setAttribute('aria-controls','sceneDock');
   }
   b.addEventListener('click',event=>{
    if(this.current===name&&name!=='npc'){
     event.stopImmediatePropagation();event.preventDefault();this.close();
    }
   },true);
  }
  this.modeButtons=$('modeSwitch').querySelectorAll('button[data-mode]');
  for(const b of this.modeButtons)b.onclick=()=>this.switchTo(b.dataset.mode);
  $('modeSwitch').querySelector('.mode-track').onclick=()=>this.switchTo(this.mode==='game'?'build':'game');
  $('sidebarToggle').onclick=()=>this.close();
  $('dockOptions').onclick=()=>setup(this.current==='combat'?'combat':this.dock.dataset.geometry==='walls'?'vision':'map');
  this.edge.onclick=()=>this.restore(this.history.last);
  this.edge.onpointerenter=this.edge.onpointermove=e=>{
   const r=this.edge.getBoundingClientRect();
   this.edge.style.setProperty('--edge-y',Math.max(28,Math.min(e.clientY-r.top,r.height-28))+'px');
  };
  this.bindResize();
 }
 get current(){return this.history.current;}
 get role(){return this.history.role;}
 saveView(){
  const {current,last,previous}=this.history;
  this.savedViews.set(this.role,{current,last,previous,selection:this.getSelection()});
 }
 rememberView(){
  this.saveView();
  this.resuming=true;
  this.close();
 }
 restoreView(){
  const saved=this.savedViews.get(this.role);
  if(!saved)return;
  this.history.previous=saved.previous;
  this.history.last=saved.last;
  this.render();
  if(saved.current)this.restore(saved.current,saved.selection);
 }
 sync({gm,preview,scene,combat,paused,pending}){
  const role=gm?this.mode:'player';
  if(this.scene!==scene)this.savedViews.clear();
  if(this.scene!==scene||this.role!==role){
   this.close();this.scene=scene;this.history.reset(role);this.render();
  }
  $('modeSwitch').hidden=!gm||!scene;
  $('workspaceSettings').hidden=!gm||!scene;
  $('gmView').hidden=!preview;$('playerView').hidden=preview;
  $('gmView').querySelector('span').textContent=this.mode==='game'?'Вернуться в игру':'Вернуться в конструктор';
  this.updateIndicators(combat,paused);
  this.navigation();
  if(this.resuming&&!pending){
   this.resuming=false;
   // Wait for the preview scene and its selection to finish updating.
   queueMicrotask(()=>{
    if(this.scene===scene&&this.role===role&&!this.resuming&&!this.current)this.restoreView();
   });
  }
 }
 updateIndicators(combat,paused){
  this.buttons.combat.classList.toggle('has-battle',!!combat);
  this.buttons.npc.classList.toggle('has-pause',!!paused);
 }
 navigation(){
  const role=this.role,order=sections[role];
  $('app').dataset.workspace=role;
  for(const b of this.modeButtons)b.setAttribute('aria-pressed',String(b.dataset.mode===role));
  for(const [name,b] of Object.entries(this.buttons)){
   if(name==='members'||name==='areas')continue;
   b.hidden=!order.includes(name);
  }
  if(this.tabs.dataset.mode!==role){
   this.tabs.dataset.mode=role;
   for(const name of order)this.tabs.append(this.buttons[name]);
  }
 }
 switchTo(mode){
  if(this.role==='player'||this.mode===mode||!this.canSwitch(()=>this.switchTo(mode)))return;
  this.saveView();
  const shared=!this.savedViews.has(mode)&&sections[mode].includes(this.current);
  if(!shared)this.close();
  this.switchTools();
  this.mode=mode;save(modeKey,mode);
  if(shared)this.history.role=mode;
  else this.history.reset(mode);
  this.navigation();
  if(this.savedViews.has(mode))this.restoreView();
  else this.render();
 }
 show(name){
  if(this.current===name)return;
  if(this.role!=='player'&&!sections[this.role].includes(name)){
   const mode=sections.game.includes(name)?'game':sections.build.includes(name)?'build':'';
   if(mode){this.saveView();this.switchTools();this.mode=mode;save(modeKey,mode);this.history.role=mode;this.navigation();}
  }
  const old=this.current;
  this.history.show(name);
  if(old)this.leave(old,name);
  this.render();
 }
 close(){
  const old=this.current;
  if(!old)return;
  this.history.close();this.leave(old,'');this.render();
 }
 reset(){
  this.savedViews.clear();this.resuming=false;this.close();this.scene=null;this.history.reset(this.role);this.render();
 }
 selectionGone(){
  this.history.forgetSelection();
  if(this.current==='sheet'||this.current==='properties')this.close();
 }
 render(){
  const name=this.current,frame=this.frames[name];
  for(const node of new Set(Object.values(this.frames)))if(node.parentElement===$('dockBody')&&node.hidden!==(node!==frame))node.hidden=node!==frame;
  this.dock.hidden=!name;this.dock.dataset.panel=name;
  this.edge.hidden=!!name;
  this.edge.setAttribute('aria-expanded',String(!!name));
  this.edge.setAttribute('aria-label','Открыть панель «'+labels[this.history.last]+'»');
  $('sidebarToggle').setAttribute('aria-expanded',String(!!name));
  $('dockTitle').textContent=labels[name]||'';
  $('dockOptions').hidden=this.role==='player'||!['combat','obstacles'].includes(name);
  const back=$('characterBestiaryLink');
  back.textContent='‹ '+labels[this.history.previous];
  back.setAttribute('aria-label','Назад · '+labels[this.history.previous]);
  for(const [id,b] of Object.entries(this.buttons)){
   const on=id===name;
   b.classList.toggle('active',on);b.setAttribute('aria-pressed',String(on));
   if(id==='combat')b.setAttribute('aria-expanded',String(on));
  }
  this.resize(this.panelWidth);
 }
 get panelWidth(){return this.current==='media'?this.mediaWidth:this.width;}
 bounds(value){return dockSize(value,innerWidth,this.current==='media');}
 resize(value){
  const {min,max,width}=this.bounds(value);
  this.dock.style.setProperty('--dock-width',width+'px');
  for(const [key,n] of Object.entries({min,max,now:width}))this.handle.setAttribute('aria-value'+key,String(n));
 }
 bindResize(){
  const h=this.handle;
  let drag=null;
  const commit=value=>{
   const {width}=this.bounds(value);
   if(this.current==='media'){this.mediaWidth=width;save(mediaWidthKey,width);}
   else{this.width=width;save(widthKey,width);}
   this.resize(width);
  };
  h.onpointerdown=e=>{
   if(e.button!==0||drag)return;
   drag={id:e.pointerId,x:e.clientX,width:this.dock.getBoundingClientRect().width};
   h.setPointerCapture(e.pointerId);document.body.classList.add('inspector-resizing');e.preventDefault();
  };
  h.onpointermove=e=>{
   if(drag?.id!==e.pointerId)return;
   const value=drag.width+drag.x-e.clientX;
   this.resize(value);this.dock.classList.toggle('will-close',this.bounds(value).collapse);
  };
  h.onpointerup=h.onpointercancel=h.onlostpointercapture=e=>{
   if(drag?.id!==e.pointerId)return;
   const value=drag.width+drag.x-e.clientX;
   drag=null;document.body.classList.remove('inspector-resizing');this.dock.classList.remove('will-close');
   if(e.type!=='pointerup')this.resize(this.panelWidth);
   else if(this.bounds(value).collapse)this.close();
   else commit(value);
  };
  h.onkeydown=e=>{
   if(!['ArrowLeft','ArrowRight','Home','End'].includes(e.key))return;
   e.preventDefault();
   const {min,max,width}=this.bounds(this.panelWidth);
   if(e.key==='ArrowRight'&&width===min){this.close();this.edge.focus();}
   else commit(e.key==='Home'?min:e.key==='End'?max:width+(e.key==='ArrowLeft'?16:-16));
  };
  h.ondblclick=()=>commit(this.current==='media'?620:360);
  window.addEventListener('resize',()=>this.resize(this.panelWidth));
 }
}

const glyph=path=>'<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="'+path+'"/></svg>';
const icons={
 smile:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M8 14q4 5 8 0M9 9h.1M15 9h.1',
 keys:'M2 5h20v14H2zM6 9h.5M10 9h.5M14 9h.5M18 9h.5M6 12h.5M10 12h.5M14 12h.5M18 12h.5M8 15h8',
 eye:'M2 12Q12 -3 22 12 12 27 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
 person:'M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M4 21q0-7 8-7t8 7'
};
function iconButton(name,title,fn){
 const b=document.createElement('button');b.type='button';b.title=title;b.setAttribute('aria-label',title);
 b.innerHTML=glyph(icons[name]);b.onclick=fn;return b;
}
export function installWorkspaceMenus({ui,tools,visionMount,settings,isGM,getState,selectedToken,actors,pick,sheet,home}){
 const dialog=$('workspaceDialog'),finder=$('commandDialog'),placeholder=$('placeholderDialog');
 const input=finder.querySelector('input'),results=$('commandResults');
 const closeSettings=()=>settings.close(true);
 function setup(page){if(isGM())settings.open(page);}
 for(const b of document.querySelectorAll('[data-setup]'))b.onclick=()=>setup(b.dataset.setup);
 for(const popup of [finder,placeholder]){
  popup.querySelector('.popup-close').onclick=()=>popup.close();
  popup.addEventListener('click',e=>{
   if(e.target!==popup)return;
   const box=popup.getBoundingClientRect();
   if(e.clientX<box.left||e.clientX>box.right||e.clientY<box.top||e.clientY>box.bottom)popup.close();
  });
 }
 function stub(type){
  const emote=type==='emote';
  placeholder.querySelector('h2').textContent=emote?'Эмоуты персонажа':'Горячие клавиши действий';
  placeholder.querySelector('p').textContent=emote?'Заглушка. Отправка эмоутов пока недоступна.':'Заглушка. Назначение действий на клавиши 1–6 пока недоступно. Стандартные сочетания указаны в справке.';
  placeholder.showModal();
 }
 settings.keys=()=>stub('keys');
 let choices=[];
 function drawResults(){
  const words=input.value.trim().toLowerCase().replaceAll('ё','е').split(/\s+/);
  const items=document.createDocumentFragment();
  for(const [text,run] of choices){
   if(!words.every(w=>text.toLowerCase().replaceAll('ё','е').includes(w)))continue;
   const b=document.createElement('button');b.type='button';b.textContent=text;
   b.onclick=()=>{finder.close();run();};items.append(b);
   if(items.childElementCount>=64)break;
  }
  results.replaceChildren(items);
  if(!results.childElementCount)results.textContent='Совпадений нет';
  results.scrollTop=0;
 }
 function find(){
  const state=getState();if(!state?.scene)return;
  const panels=isGM()?new Set([...sections.game,...sections.build,'areas','members']):[...sections.player,'members'];
  choices=Array.from(panels,key=>[labels[key],()=>ui.restore(key)]);
  if(isGM()){
   choices.push(['Очистить рисунки текущего этажа',()=>tools.clearInk()]);
   for(const [id,,label] of settingsPages)choices.push(['Настройки · '+label,()=>setup(id)]);
  }
  choices.push(['Все сцены',home],['Журнал',()=>$('diceJournalToggle').click()],['Справка и управление',()=>$('railHelp').click()],['Показать всю карту',()=>$('fit').click()]);
  for(const tool of Object.values(tools.buttons))if(!tool.disabled)choices.push([tool.title,()=>tool.click()]);
  for(const t of actors())if(canPickActor(t,isGM(),state.you.id,state.playerPreview)){
   const id=t.id;choices.push(['Персонаж · '+t.name,()=>pick(id)]);
  }
  input.value='';drawResults();finder.showModal();input.focus();
 }
 finder.onclose=()=>{choices=[];results.replaceChildren();};
 input.oninput=drawResults;
 input.onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing){e.preventDefault();results.querySelector('button')?.click();}};
 document.querySelector('[data-find]').onclick=find;
 window.addEventListener('keydown',e=>{
  if(e.code!=='KeyK'||(!e.ctrlKey&&!e.metaKey)||e.altKey||e.defaultPrevented||!getState()?.scene||document.querySelector('dialog[open]'))return;
  e.preventDefault();if(!e.repeat)find();
 });

 // Keep the original controls, including pointer capture and drag sorting of floors.
 const cameraBar=document.querySelector('#stage .canvas-tools');
 const flyouts=[];
 function flyout(title,icon){
  const node=document.createElement('details');
  node.className='map-menu';
  node.innerHTML='<summary>'+glyph(icon)+'<span class="header-chevron"></span></summary><div></div>';
  node.firstChild.title=title;node.firstChild.setAttribute('aria-label',title);
  flyouts.push(node);return node;
 }
 const floor=flyout('Этажи сцены','m3 8 9-5 9 5-9 5zM3 12l9 5 9-5M3 16l9 5 9-5');
 floor.classList.add('floor-select');
 floor.firstChild.firstChild.after($('sceneLabel'));
 floor.lastChild.append($('floorButtons'));
 floor.lastChild.addEventListener('click',e=>{if(e.target.closest('button'))floor.open=false;});
 floor.firstChild.onclick=e=>{if($('floorButtons').hidden)e.preventDefault();};
 const overlays=flyout('Сетка, координаты и препятствия','M3 3h18v18H3zM3 9h18M3 15h18M9 3v18M15 3v18');
 overlays.classList.add('overlay-select');
 const extra=[...cameraBar.children].slice([...cameraBar.children].indexOf($('grid')));
 tools.areasButton.append(document.createTextNode('Области воздействия'));
 overlays.lastChild.append(...extra,tools.areasButton);
 tools.areasButton.addEventListener('click',()=>{overlays.open=false;});
 cameraBar.prepend(floor);cameraBar.append(overlays);
 const handle=document.querySelector('.scene-label-heading');
 handle.append(document.createTextNode('История'));
 const toolsBar=document.querySelector('.map-tools-strip');
 const pointer=flyout('Курсор или ладонь','M5 3l14 11-7 1-3 6L5 3Z');
 pointer.classList.add('pointer-menu');
 toolsBar.prepend(pointer);
 for(const tool of [tools.buttons.cursor,tools.buttons.hand]){
  const title=tool.getAttribute('aria-label');
  tool.append(document.createTextNode(title));
  pointer.lastChild.append(tool);
  tool.addEventListener('click',()=>{pointer.open=false;});
 }
 const updatePointer=()=>{
  const active=tools.buttons.hand.classList.contains('active')?tools.buttons.hand:tools.buttons.cursor;
  pointer.firstChild.firstChild.replaceWith(active.querySelector('svg').cloneNode(true));
  pointer.firstChild.classList.toggle('active',active.classList.contains('active'));
 };
 const pointerState=new MutationObserver(updatePointer);
 for(const tool of [tools.buttons.hand,tools.buttons.cursor])pointerState.observe(tool,{attributes:true,attributeFilter:['class']});
 updatePointer();
 tools.buttons.laser.append(document.createTextNode('Лазер'));
 tools.buttons.laser.classList.add('laser-shortcut');
 const dice=document.querySelector('#stage .quick-d20');
 if(dice)toolsBar.append(dice);
 const quick=document.createElement('div');quick.className='actor-shortcuts';quick.hidden=true;
 const actor=iconButton('person','Открыть чарлист',sheet),name=document.createElement('span');
 actor.append(name);
 const actorMenu=flyout('Выбрать персонажа','m6 9 6 6 6-6');
 actorMenu.classList.add('actor-menu');
 actorMenu.ontoggle=()=>{
  const list=actorMenu.lastChild;list.replaceChildren();
  if(!actorMenu.open)return;
  const filter=document.createElement('input');filter.type='search';filter.placeholder='Найти персонажа';filter.setAttribute('aria-label',filter.placeholder);
  const items=document.createElement('div');list.append(filter,items);
  const state=getState(),roster=actors().filter(t=>canPickActor(t,isGM(),state?.you.id,state?.playerPreview));
  filter.oninput=()=>{
   items.replaceChildren();
   const query=filter.value.trim().toLowerCase();
   for(const t of roster){
    if(!t.name.toLowerCase().includes(query))continue;
    const b=document.createElement('button');b.type='button';b.textContent=t.name;
    b.onclick=()=>{actorMenu.open=false;pick(t.id);};items.append(b);
    if(items.childElementCount>=64)break;
   }
   if(!items.childElementCount)items.textContent='Совпадений нет';
  };
  filter.oninput();filter.focus();
 };
 quick.append(actor,actorMenu,iconButton('smile','Эмоуты · заглушка',()=>stub('emote')),iconButton('keys','Горячие клавиши · заглушка',()=>stub('keys')));
 document.querySelector('#stage .quick-dice-dock').append(quick);
 document.addEventListener('click',event=>{
  for(const node of flyouts)if(node.open&&!node.contains(event.target))node.open=false;
 });
 window.addEventListener('keydown',e=>{
  if(e.key!=='Escape'||e.defaultPrevented)return;
  for(const node of flyouts)if(node.open){
   node.open=false;node.firstChild.focus();e.preventDefault();e.stopImmediatePropagation();break;
  }
 },true);
 const vision=document.createElement('details');vision.className='header-menu vision-menu';
 vision.innerHTML='<summary title="Режим просмотра и выбор персонажа" aria-label="Режим просмотра и выбор персонажа">'+glyph(icons.eye)+'<span></span><i class="header-chevron"></i></summary>';
 vision.append(visionMount);$('viewMode').before(vision);
 const summary=vision.querySelector('summary span');
 const syncActor=()=>{
  const t=selectedToken(),state=getState();
  const accessible=sheetAvailable(t,isGM(),state?.you?.id,state?.playerPreview,state?.activeTokenId);
  quick.hidden=!accessible;
  const text=accessible?t.name:'';
  if(name.textContent!==text)name.textContent=text;
  vision.hidden=isGM()||visionMount.hidden||!state;
  if(vision.hidden)vision.open=false;
  if(!accessible)actorMenu.open=false;
  const view=state?.playerPreview?text||'Вид игрока':'Персонажи';
  if(summary.textContent!==view)summary.textContent=view;
 };
 const sync=()=>{
  const state=getState(),scene=state?.scene;
  if(!isGM()&&dialog.open)closeSettings();
  $('currentLocation').hidden=!scene;$('sessionTitle').hidden=!!scene;
  if($('currentLocation').textContent!==scene?.name)$('currentLocation').textContent=scene?.name||'';
  $('campaignCaption').textContent=$('sessionTitle').textContent;
  document.querySelector('[data-find]').hidden=!scene;
  document.querySelector('[data-setup="campaign"]').hidden=!isGM();
  syncActor();
 };
 const reset=()=>{
  for(const node of flyouts)node.open=false;
  closeSettings();finder.close();placeholder.close();vision.open=false;quick.hidden=vision.hidden=true;
 };
 return {sync,syncActor,setup,closeSettings,reset,vision};
}
