import {tabs as settingsPages} from './settings-pages.js';
import {reactionNames,paintReactionPreviews} from '../tokens/token-emotes.js';
import {ActionShortcuts} from '../actions/action-shortcuts.js';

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
  this.back=this.lastOpen='';
 }
 show(name){
  if(this.lastOpen&&name!==this.lastOpen)this.back=this.lastOpen;
  this.lastOpen=name;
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
  this.panelSelections=new Map();
  this.dock=$('sceneDock');this.edge=$('panelEdge');this.handle=$('sidebarResize');
  this.width=Number(load(widthKey))||360;
  this.mediaWidth=Number(load(mediaWidthKey))||620;
  this.tabs=$('sceneTabs');
  this.back=$('dockBack');
  this.back.onclick=()=>{
   const name=this.history.back,go=()=>this.restore(name,this.panelSelections.get(name));
   if(name&&this.canSwitch(go))go();
  };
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
  const {current,last,previous,back,lastOpen}=this.history;
  this.savedViews.set(this.role,{current,last,previous,back,lastOpen,selection:this.getSelection()});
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
  this.history.back=saved.back;
  this.history.lastOpen=saved.lastOpen;
  this.render();
  if(saved.current)this.restore(saved.current,saved.selection);
 }
 sync({gm,preview,scene,combat,paused,pending}){
  const role=gm?this.mode:'player';
  if(this.scene!==scene){this.savedViews.clear();this.panelSelections.clear();}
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
   this.tabs.append($('recentCharacter'));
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
  if(name==='sheet'||name==='properties')this.panelSelections.set(name,this.getSelection());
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
  this.savedViews.clear();this.panelSelections.clear();this.resuming=false;this.close();this.scene=null;this.history.reset(this.role);this.render();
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
  this.back.hidden=!this.history.back||this.history.back===name;
  if(!this.back.hidden){
   this.back.textContent='‹ '+labels[this.history.back];
   this.back.setAttribute('aria-label','Назад · '+labels[this.history.back]);
  }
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
 eye:'M2 12Q12 -3 22 12 12 27 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0'
};
export function installWorkspaceMenus({ui,tools,visionMount,settings,isGM,getState,selectedToken,actors,pick,home,emoteToken,sendEmote,soundEnabled,toggleEmoteSound,hotkeys}){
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
 settings.keys=()=>{
  placeholder.querySelector('h2').textContent='Горячие клавиши действий';
  placeholder.querySelector('p').textContent='Клавиши 1–6 выполняют действия из панели. Перетащите действие из чарлиста на слот или откройте список правой кнопкой мыши.';
  placeholder.showModal();
 };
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
 const quick=document.createElement('div');quick.className='action-shortcuts';quick.hidden=true;
 quick.setAttribute('role','group');quick.setAttribute('aria-label','Быстрые действия');
 const emotes=flyout('Эмоуты · E',icons.smile);
 emotes.classList.add('token-emotes');
 emotes.firstChild.onclick=event=>{if(!emoteToken())event.preventDefault();};
 const picker=emotes.lastChild;
 let pickerActorId;
 const pickerTitle=document.createElement('span'),sound=document.createElement('button'),pickerHeader=document.createElement('div');
 pickerHeader.className='emote-picker-header';
 sound.type='button';sound.textContent='Звук';sound.setAttribute('aria-label','Звук эмоутов');
 sound.onclick=async()=>{
  await toggleEmoteSound();
  sound.setAttribute('aria-pressed',String(soundEnabled()));
 };
 pickerHeader.append(pickerTitle,sound);
 const reactions=document.createElement('div');
 reactions.className='emote-reactions';
 for(const [index,label] of reactionNames.entries()){
  const button=document.createElement('button');
  button.type='button';button.title=label;button.setAttribute('aria-label',label);
  button.onclick=()=>{
   if(!sendEmote(index+1))return;
   emotes.open=false;emotes.firstChild.focus();
  };
  reactions.append(button);
 }
 picker.append(pickerHeader,reactions);
 emotes.ontoggle=()=>{
  if(!emotes.open)return;
  const token=emoteToken();
  if(!token){emotes.open=false;return;}
  pickerActorId=token.id;
  pickerTitle.textContent=token.name;
  sound.setAttribute('aria-pressed',String(soundEnabled()));
  if(!reactions.firstChild.firstChild)paintReactionPreviews(Array.from(reactions.children));
 };
 const shortcuts=new ActionShortcuts(hotkeys),separator=document.createElement('span');
 separator.className='action-shortcut-separator';separator.setAttribute('aria-hidden','true');
 quick.append(emotes,separator,shortcuts.root);
 const mapDock=document.querySelector('#stage .quick-dice-dock'),sheetDock=$('sceneDock');
 const overlaySheet=matchMedia('(max-width: 940px)');
 const mountShortcuts=()=>{
  const parent=overlaySheet.matches&&sheetDock.dataset.panel==='sheet'?sheetDock:mapDock;
  if(quick.parentElement!==parent)parent.append(quick);
 };
 mountShortcuts();
 overlaySheet.addEventListener('change',mountShortcuts);
 new MutationObserver(mountShortcuts).observe(sheetDock,{attributes:true,attributeFilter:['data-panel']});
 document.addEventListener('keydown',event=>{
  if(event.code!=='KeyE'||event.defaultPrevented||event.repeat||event.isComposing||
     event.altKey||event.ctrlKey||event.metaKey||event.shiftKey||event.target.closest?.('input,textarea,select,[contenteditable]')||
     document.querySelector('dialog[open]')||!quick.getClientRects().length)return;
  if(!emoteToken())return;
  emotes.open=!emotes.open;emotes.firstChild.focus();
  event.preventDefault();
 });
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
 const syncShortcuts=()=>{
  const context=hotkeys.context(),token=emoteToken();
  quick.hidden=!context&&!token;
  separator.hidden=!context||!token;
  emotes.hidden=!token;
  shortcuts.sync(context);
 };
 const syncActor=()=>{
  const t=selectedToken(),state=getState();
  const accessible=sheetAvailable(t,isGM(),state?.you?.id,state?.playerPreview,state?.activeTokenId);
  const text=accessible?t.name:'';
  vision.hidden=isGM()||visionMount.hidden||!state;
  if(vision.hidden)vision.open=false;
  const actor=emoteToken();
  if(emotes.open&&pickerActorId!==actor?.id)emotes.open=false;
  emotes.firstChild.setAttribute('aria-disabled',String(!actor));
  const view=state?.playerPreview?text||'Вид игрока':'Персонажи';
  if(summary.textContent!==view)summary.textContent=view;
  syncShortcuts();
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
  closeSettings();finder.close();placeholder.close();shortcuts.reset();vision.open=false;quick.hidden=vision.hidden=true;
 };
 return {sync,syncActor,syncShortcuts,shortcuts,setup,closeSettings,reset,vision};
}
