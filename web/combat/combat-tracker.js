import {avatarKey} from '../characters/appearance.js';
import {ThumbnailPool} from '../characters/thumbnail-pool.js';
import {cycleBlock} from './combat-ui.js';
import {combatHead} from '../map/combat-history.js';

const links=[
 ['Учитывать поле зрения','vision','s-fieldOfView'],
 ['Масштаб','map','scaleCalibrationEntry'],
 ['Эффекты над токенами','tokens','s-effectOverlay'],
 ['Показать, кто ходит','combat','s-turnIndicator'],
 ['Показывать ресурсы','tokens','resourceNativeSlot'],
 ['Многоэтапные проверки','combat','s-checkMode']
];

export function combatLinkValues(state,effects){
 const turn=state?.initiative,map=state?.mapTools,c=map?.calibration;
 const scale=c?.metersPerUnit;
 const standard=scale===.01&&c.cellSize===100&&!c.origin?.x&&!c.origin?.y&&map.defaultTokenSize===75;
 const enabled=state?.resourceOverlays?.filter(r=>r.enabled).length||0;
 return [
  scale>0&&state?.obstacleSettings?.fieldOfView?'Учитывается':'Не учитывается',
  scale>0?(standard?'По умолчанию · ':'Задан · ')+Number((scale*100).toPrecision(4)).toLocaleString('ru-RU')+' см/ед.':'Не задан',
  ({temporary:'Только временные',all:'Все активные',off:'Не отображать'})[effects],
  ({none:'Нет',arrow:'Стрелочка',highlight:'Подсветка'})[turn?.turnIndicator]||'Подсветка',
  enabled?enabled+' из 4':'Не отображать',
  turn?.actionRollMode==='manual'?'Бросок на каждый этап':'Автоподсчёт'
 ];
}

export function previousTurnBlock(state){
 const {entry,reason}=combatHead(state?.combatHistory,'undo');
 if(reason)return reason;
 if(!entry.turnAdvance)return 'Сначала отмените действия текущего хода в истории боя';
 return '';
}

function node(tag,cls,text=''){
 const e=document.createElement(tag);e.className=cls;e.textContent=text;return e;
}
function button(text,run,cls=''){
 const b=node('button',cls,text);b.type='button';b.onclick=run;return b;
}
function actions(...items){
 const row=node('div','map-initiative-controls');row.append(...items);return row;
}

export class CombatTracker {
 constructor(tools,localEffects,{openSettings,focusActor,undoTurn,avatar}){
  this.avatars=new ThumbnailPool(avatar);
  this.tools=tools;this.effects=localEffects;this.focusActor=focusActor;
  const root=this.root=node('div','map-tool-panel map-initiative');
  root.hidden=true;
  if(localEffects){
   root.append(localEffects);
   localEffects.addEventListener('change',()=>this.refreshLinks());
  }
  this.start=button('Начать бой',()=>tools.startBattle(),'primary');
  this.end=button('Завершить бой',()=>{this.pick(false);tools.endBattle();},'battle-end');
  this.end.title='Перейти к реальному времени';
  this.round=node('small','combat-tracker-status');
  this.previous=button('Предыдущий',()=>{
   if(!previousTurnBlock(tools.getState())&&tools.isGM())undoTurn();
  });
  this.next=button('Следующий ход',()=>tools.finishTurn(),'primary');
  this.focus=button('К активному',()=>focusActor({tokenId:tools.getState()?.initiative?.active}));
  this.navigation=actions(this.previous,this.next,this.focus);
  this.settings=node('div','combat-settings-group');
  this.settings.id='combatSettingsLinks';
  const grid=node('div','combat-settings-grid');
  this.values=links.map(([title,page,target])=>{
   const b=button('',()=>{this.pick(false);openSettings(page,target);},'combat-setting-link');
   b.title='Открыть настройку «'+title+'»';
   const value=node('span','combat-setting-value');
   const icon=node('span','combat-setting-icon');
   icon.innerHTML='<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M4 6h16M4 12h16M4 18h16M8 3v6m8 0v6m-6 0v6"/></svg>';
   b.setAttribute('aria-haspopup','dialog');
   b.append(node('span','combat-setting-title',title),value,icon);
   grid.append(b);return value;
  });
  this.settings.append(grid);
  this.split=node('button','combat-split');this.split.type='button';
  this.split.setAttribute('aria-controls',this.settings.id);
  this.bindSplit();
  this.add=button('+ Добавить',()=>this.pick(!this.picking));
  this.add.setAttribute('aria-pressed','false');
  this.head=node('div','combat-roster-head');
  this.head.append(node('h3','','Участники боя'),this.add);
  this.help=node('p','combat-pick-help','Нажимайте на токены на карте. Каждый сразу добавляется с инициативой 0.');
  this.help.hidden=true;
  this.labels=node('div','combat-roster-label');
  this.labels.append(node('span','','Иниц.'),node('span','','Персонаж'));
  this.list=node('div','map-initiative-list combat-roster-list');
  this.visibleAvatars=new Set();
  if(typeof IntersectionObserver!=='undefined'){
   this.avatarObserver=new IntersectionObserver(entries=>{
    for(const entry of entries){
     if(entry.isIntersecting&&this.list.contains(entry.target))this.visibleAvatars.add(entry.target);
     else this.visibleAvatars.delete(entry.target);
    }
    this.syncAvatars();
   },{root:this.list,rootMargin:'64px'});
  }
  this.bindRoster();
  this.footer=node('div','combat-footer');
  this.footer.append(this.start,this.end);
  this.eventSelect=node('select','');
  this.eventSelect.setAttribute('aria-label','Событие рулсета');
  this.eventButton=button('Объявить',()=>{
   const eventId=this.eventSelect.value;
   if(this.tools.initiative({operation:'announceEvent',eventId})){
    this.pendingEvent=eventId;
    this.refresh();
   }
  });
  this.eventSelect.onchange=()=>this.refresh();
  this.eventRow=node('div','map-initiative-controls ruleset-events');
  this.eventRow.append(this.eventSelect,this.eventButton);
  this.eventRow.hidden=true;
  root.append(this.navigation,this.eventRow,this.settings,this.split,this.head,this.help,this.labels,this.list,this.footer);
 }
 toggleSettings(){
  this.fold(!this.folded);
 }
 fold(value){
  this.folded=value;
  this.settings.hidden=value||!this.tools.isGM();
  this.split.classList.toggle('folded',value);
  this.split.setAttribute('aria-expanded',String(!value));
  this.split.title=value?'Раскрыть настройки боя':'Потяните вверх или нажмите, чтобы скрыть настройки боя';
  this.split.setAttribute('aria-label',this.split.title);
 }
 bindSplit(){
  const grip=this.split,box=this.settings;
  let drag=null;
  this.fold(false);
  const resize=height=>{
   const min=Math.min(62,box.firstElementChild.offsetHeight);
   if(height<min-32){this.fold(true);return;}
   this.fold(false);
   box.style.height=height>=box.firstElementChild.offsetHeight?'auto':Math.max(min,height)+'px';
  };
  grip.onpointerdown=e=>{
   if(e.button!==0)return;
   drag={id:e.pointerId,y:e.clientY,h:box.offsetHeight,folded:this.folded,size:box.style.height};
   grip.setPointerCapture(e.pointerId);
  };
  grip.onpointermove=e=>{
   const x=e.clientX-grip.getBoundingClientRect().left;
   grip.style.setProperty('--grip-x',Math.max(20,Math.min(grip.clientWidth-20,x))+'px');
   if(!drag||drag.id!==e.pointerId)return;
   const dy=e.clientY-drag.y;
   if(!drag.moved&&Math.abs(dy)<4)return;
   drag.moved=true;
   if(drag.folded&&dy<30){this.fold(true);return;}
   if(this.folded)this.fold(false);
   resize(drag.h+dy);
  };
  grip.onpointerup=e=>{
   if(drag?.id!==e.pointerId)return;
   if(!drag.moved)this.toggleSettings();
   drag=null;
  };
  grip.onclick=e=>{if(e.detail===0)this.toggleSettings();};
  grip.onlostpointercapture=grip.onpointercancel=()=>{
   if(drag){box.style.height=drag.size;this.fold(drag.folded);drag=null;}
  };
  grip.onkeydown=e=>{
   if(!['ArrowUp','ArrowDown','Home','End'].includes(e.key))return;
   e.preventDefault();
   if(e.key==='Home')this.fold(true);
   else if(e.key==='End'){this.fold(false);box.style.height='auto';}
   else if(e.key==='ArrowDown'&&this.folded)this.fold(false);
   else if(!this.folded)resize(box.offsetHeight+(e.key==='ArrowUp'?-36:36));
  };
 }
 pick(active){
  if(!!this.picking===active)return;
  const tools=this.tools;
  if(active){
   if(!tools.isGM()||this.root.hidden||!tools.beforeActivate())return;
   tools.deactivate();tools.refreshUI();
  }
  this.picking=active;
  this.add.textContent=active?'Готово · Esc':'+ Добавить';
  this.add.setAttribute('aria-pressed',String(active));
  this.help.hidden=!active;
  tools.board.classList.toggle('combat-picking',active);
  if(active)tools.board.focus({preventScroll:true});
  tools.changed();
 }
 addActor(id){
  if(!this.picking||!this.tools.isGM()||this.root.hidden)return;
  if(this.roster.has(id))return this.focusActor({tokenId:id},false);
  this.tools.initiative({operation:'add',tokenId:id});
 }
 move(row,target,after){
  if(!target||target===row||!this.tools.isGM()||this.tools.getState()?.initiative?.maneuver)return;
  if((after?target.nextElementSibling:target.previousElementSibling)===row)return;
  this.tools.initiative({operation:'move',tokenId:row.dataset.token,targetTokenId:target.dataset.token,after});
 }
 bindRoster(){
  const list=this.list;
  let drag=null;
  const clear=()=>{
   if(!drag)return;
   drag.row.classList.remove('dragging');
   drag.target?.classList.remove('drop-before','drop-after');
   list.classList.remove('dragging');drag=null;
  };
  this.cancelDrag=clear;
  list.onpointerdown=e=>{
   if(e.button!==0||drag||!this.tools.isGM()||!e.target.closest('.combat-person-name,.combat-grip'))return;
   const row=e.target.closest('.combat-person');
   if(!row||row.querySelector('.combat-grip').disabled)return;
   drag={id:e.pointerId,row,y:e.clientY,name:!!e.target.closest('.combat-person-name')};
   list.setPointerCapture(e.pointerId);
  };
  list.onpointermove=e=>{
   if(drag?.id!==e.pointerId||!drag.moved&&Math.abs(e.clientY-drag.y)<4)return;
   drag.moved=true;
   drag.row.classList.add('dragging');list.classList.add('dragging');
   const r=list.getBoundingClientRect();
   if(e.clientY<r.top+24)list.scrollTop-=12;
   else if(e.clientY>r.bottom-24)list.scrollTop+=12;
   drag.target?.classList.remove('drop-before','drop-after');
   const target=document.elementFromPoint(e.clientX,Math.min(r.bottom-2,Math.max(r.top+2,e.clientY)))?.closest('.combat-person');
   drag.target=target&&list.contains(target)&&target!==drag.row?target:null;
   if(!drag.target)return;
   const box=target.getBoundingClientRect();
   drag.after=e.clientY>box.top+box.height/2;
   target.classList.add(drag.after?'drop-after':'drop-before');
  };
  list.onpointerup=e=>{
   if(drag?.id!==e.pointerId)return;
   const {row,target,after,moved,name}=drag;
   clear();
   if(moved)this.move(row,target,after);
   else if(name)this.focusActor({tokenId:row.dataset.token},false);
  };
  list.onlostpointercapture=list.onpointercancel=clear;
  list.onkeydown=e=>{
   if(!e.target.matches('.combat-grip')||!['ArrowUp','ArrowDown'].includes(e.key))return;
   e.preventDefault();
   const row=e.target.closest('.combat-person'),down=e.key==='ArrowDown';
   this.move(row,down?row.nextElementSibling:row.previousElementSibling,down);
  };
 }
 syncAvatars(){
  const images=new Map();
  for(const image of this.visibleAvatars){
   const key=image.dataset.avatar;
   if(!images.has(key))images.set(key,[]);
   images.get(key).push(image);
  }
  this.avatars.sync(images);
 }
 refreshLinks(){
  if(!this.tools.isGM())return;
  const values=combatLinkValues(this.tools.getState(),this.effects?.querySelector('select')?.value||'temporary');
  values.forEach((v,i)=>{if(this.values[i].textContent!==v)this.values[i].textContent=v;});
 }
 refreshPrevious(){
  const reason=previousTurnBlock(this.tools.getState());
  this.previous.disabled=!this.tools.isGM()||!!this.tools.getState()?.initiative?.maneuver||!!reason||!!this.tools.pendingTurn;
  this.previous.title=reason||'Отменить передачу хода вместе с её эффектами';
 }
 refresh(){
  const tools=this.tools,state=tools.getState(),turn=state?.initiative||{},gm=tools.isGM();
  const entries=turn.entries||[],battle=!!turn.inCombat;
  if(this.scene!==state?.scene?.id)this.pendingEvent='';
  this.refreshEvents(gm?turn.events:undefined,!!turn.maneuver);
  if(this.effects)this.effects.hidden=gm;
  if(!gm||turn.maneuver||this.scene!==state?.scene?.id||this.battle!==battle)this.pick(false);
  this.scene=state?.scene?.id;this.battle=battle;
  this.settings.hidden=!gm||this.folded;
  this.split.hidden=this.footer.hidden=this.add.hidden=!gm;
  this.add.disabled=!!turn.maneuver;
  this.start.hidden=battle;this.start.disabled=!!tools.pendingStart||!!turn.otherCombat;
  this.end.hidden=!battle;this.end.disabled=!!tools.pendingTurn;
  this.navigation.hidden=!battle||!turn.round;
  const checkRequired=gm&&!turn.rolling&&!!turn.turnActions?.some(p=>p.blocksTurn);
  const blocked=gm?(checkRequired?'Перед завершением хода выполните обязательную проверку':cycleBlock(turn)):'';
  this.next.disabled=!gm||!!turn.maneuver||!entries.length||!!tools.pendingTurn||!!blocked;
  this.focus.disabled=!turn.active;
  this.refreshPrevious();this.refreshLinks();
  const avatars=entries.map(({tokenId})=>{
   const token=state.tokenCatalog?.[tokenId]||state.tokens?.[tokenId];
   return avatarKey(token?.asset||state.tokenListAvatars?.[tokenId],token?.appearance);
  });
  const key=JSON.stringify([gm,battle,turn.otherCombat,turn.round,turn.rolling,turn.cycles,turn.active,!!turn.maneuver,checkRequired,entries]);
  if(key===this.key&&avatars.every((value,i)=>value===this.avatarKeys?.[i]))return;
  this.next.title=blocked;
  this.next.textContent=turn.rolling?'Начать раунд':checkRequired?'Требуется проверка':'Следующий ход';
  this.help.textContent=turn.cycles?'Нажимайте на токены на карте. Перед циклом участники бросают инициативу. В середине раунда задайте оценку новичку.':'Нажимайте на токены на карте. Каждый сразу добавляется с инициативой 0.';
  this.avatarKeys=avatars;
  this.key=key;
  this.avatarObserver?.disconnect();
  this.visibleAvatars.clear();
  this.roster=new Set(entries.map(e=>e.tokenId));
  this.round.textContent=(turn.otherCombat?'Бой на другой сцене':turn.rolling?'Инициатива':battle?(turn.round?'Раунд '+turn.round:'Ожидание участников'):'Подготовка')+' · '+entries.length+' в списке';
  this.labels.hidden=!entries.length;
  this.cancelDrag();
  // Another owner can answer while the GM is entering a manual result.
  const editing=turn.rolling&&gm&&document.activeElement?.dataset?.pendingRoll?document.activeElement:null;
  const focus=document.activeElement?.closest('.combat-grip')?.closest('.combat-person')?.dataset.token;
  const scroll=this.list.scrollTop;
  this.list.replaceChildren();
  if(!entries.length)this.list.append(node('p','muted',gm?'Добавьте персонажей с карты.':'Нет участников'));
  for(const [index,entry] of entries.entries()){
   const name=entry.name||'Токен',id=entry.tokenId,active=battle&&id===turn.active;
   const pending=turn.cycles?entry.needsRoll:!entry.score,disabled=!gm||!!turn.maneuver;
   const row=node('div','combat-person'+(active?' active':'')+(pending?' pending':''));
   row.dataset.token=id;
   const score=editing&&editing.dataset.pendingRoll===entry.pendingRoll?editing:node('input','combat-actor-score');
   score.type='number';score.min='-1000000000';score.max='1000000000';score.step='any';score.required=true;
   if(score!==editing)score.value=entry.needsRoll?'':entry.score??0;
   if(entry.pendingRoll)score.dataset.pendingRoll=entry.pendingRoll;
   if(entry.needsRoll){
    score.placeholder='…';
    score.title=gm?'Введите результат вместо броска. Предыдущая оценка '+entry.score:'Ждём броска инициативы';
   }
   score.disabled=disabled;score.setAttribute('aria-label','Инициатива '+name);
   score.onkeydown=e=>{
    if(e.key==='Escape'){e.stopPropagation();score.value=entry.needsRoll?'':entry.score??0;score.blur();}
    if(e.key==='Enter'){e.preventDefault();score.blur();}
   };
   score.onchange=()=>{
    const previous=entry.needsRoll?'':entry.score??0;
    if(!score.reportValidity()){score.value=previous;return;}
    if((entry.needsRoll||score.valueAsNumber!==entry.score)&&!tools.initiative({operation:'set',tokenId:id,score:score.valueAsNumber,turnId:entry.pendingRoll}))score.value=previous;
   };
   const label=node('div','combat-person-name');label.title=name;
   label.onclick=()=>this.focusActor({tokenId:id},false);
   const avatar=avatars[index];
   if(avatar){
    const image=node('img','combat-avatar');
    image.alt='';label.append(image);
    image.dataset.avatar=avatar;
    if(this.avatarObserver)this.avatarObserver.observe(image);
    else this.visibleAvatars.add(image);
   }
   label.append(node('strong','',name));
   if(entry.needsRoll)label.append(node('small','',gm?'Ждём броска · можно ввести':'Ждём броска'));
   else if(pending)label.append(node('small','','Задайте инициативу'));
   else if(active)label.append(node('small','turn-now','Сейчас ходит'));
   else if(entry.waiting)label.append(node('small','','Пропуск по инициативе'));
   else if(turn.rolling)label.append(node('small','','Оценка принята'));
   else if(turn.cycles&&!battle)label.append(node('small','','Бросок в начале боя'));
   const locate=button('',()=>this.focusActor({tokenId:id}),'combat-locate');
   locate.title='Найти на карте';locate.setAttribute('aria-label','Найти на карте — '+name);
   locate.innerHTML='<svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="10" cy="10" r="6.5"/><path d="m15 15 6 6"/></svg>';
   const grip=node('button','combat-grip');grip.type='button';
   grip.title='Перетащите или используйте стрелки вверх и вниз';
   grip.setAttribute('aria-label','Изменить порядок: '+name);
   const remove=button('×',()=>tools.initiative({operation:'remove',tokenId:id}));
   remove.title='Убрать из боя';remove.setAttribute('aria-label','Убрать из боя — '+name);
   grip.disabled=remove.disabled=disabled;
   row.append(score,label,locate,grip,remove);
   this.list.append(row);
   if(score===editing)score.focus({preventScroll:true});
   else if(focus===id)grip.focus({preventScroll:true});
  }
  this.syncAvatars();
  this.list.scrollTop=scroll;
 }
 refreshEvents(events,waiting){
  this.eventRow.hidden=!events?.length;
  const toggle=this.tools.initiativeButton;
  const title=this.eventRow.hidden?'Пошаговый режим':'Бой и события рулсета';
  if(toggle.title!==title){
   toggle.title=title;
   toggle.setAttribute('aria-label',this.eventRow.hidden?'Бой':title);
  }
  if(this.eventRow.hidden){
   if(this.eventKey){
    this.eventSelect.replaceChildren();
    this.eventKey='';
    this.pendingEvent='';
   }
   return;
  }
  const key=JSON.stringify(events);
  if(key!==this.eventKey){
   this.eventKey=key;
   const previous=this.eventSelect.value;
   this.eventSelect.replaceChildren(new Option('Событие рулсета',''),...events.map(event=>
    new Option(event.name+(event.scope==='campaign'?' · кампания':' · текущая сцена'),event.id)));
   this.eventSelect.value=events.some(event=>event.id===previous)?previous:'';
  }
  this.eventSelect.disabled=waiting||!!this.pendingEvent;
  this.eventButton.disabled=this.eventSelect.disabled||!this.eventSelect.value;
  this.eventButton.textContent=this.pendingEvent?'Объявляем…':'Объявить';
  this.eventButton.title=waiting?'Сначала завершите ожидающее действие':'Объявить выбранное событие';
 }
 eventReceipt(eventId,error){
  if(this.pendingEvent===eventId)this.pendingEvent='';
  const event=this.tools.getState()?.initiative?.events?.find(e=>e.id===eventId);
  if(!error&&event)this.tools.toast('Объявлено: '+event.name);
 }
}
