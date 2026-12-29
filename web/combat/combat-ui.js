// Combat state is derived from the last authoritative map and character updates.
// Local checks are hints only; all mutations are validated by the server.
// Players may see an empty list during another character's turn.
export function waitingForCombatants(turn){
 return !!turn?.inCombat&&!turn.round&&!turn.active&&!turn.entries?.length;
}
export function cycleBlock(turn){
 if(!turn?.rolling)return '';
 if(turn.entries?.some(e=>e.needsRoll))return 'Дождитесь бросков или внесите оценки в списке боя';
 if(!turn.entries?.some(e=>!e.waiting))return 'Нет допущенных участников. Исправьте оценки в списке боя';
 return '';
}
export function combatTokenError(state, token) {
 if (!state?.initiative?.inCombat || !token?.characterInstanceId) return '';
 if (!state.initiative.entries?.some(e => e.tokenId === token.id)) return 'Персонаж не участвует в бою';
 const status = state.characterDisplays?.[token.characterInstanceId]?.combatStatus;
 return status?.block ? status.label || 'Персонаж не может действовать' : '';
}
export function tokenMovementError(state,token) {
 if(state?.wallEditing)return 'Движение остановлено для редактирования стен';
 const display=state?.characterDisplays?.[token?.characterInstanceId];
 if(display?.combatStatus?.block)return display.combatStatus.label||'Персонаж не может двигаться';
 return state?.initiative?.inCombat?combatTokenError(state,token):display?.movementBlocked||'';
}
export function rememberRealtimeMovementBlock(state,token){
 const id=token?.characterInstanceId;
 if(!state||!id||state.initiative?.inCombat)return;
 state.characterDisplays??={};
 const display=state.characterDisplays[id];
 state.characterDisplays[id]={...display,movementBlocked:'Персонаж не может двигаться'};
}
export function effectiveCombatCost(snapshot, fields, state, id) {
 if ((snapshot?.combatSettingsRevision||0)!==(state?.initiative?.settingsRevision||0)) return undefined;
 const overrides=snapshot?.combatCostOverrides;
 if (overrides && Object.hasOwn(overrides,id)) return overrides[id];
 return fields?.cost;
}
const el=(tag,cls,text)=>{const node=document.createElement(tag);if(cls)node.className=cls;if(text!==undefined)node.textContent=text;return node;};
const button=(text,fn)=>{const b=el('button','',text);b.type='button';b.onclick=fn;return b;};
const label=(text,control)=>{const l=el('label','combat-config-field');l.append(el('span','',text),control);return l;};
const select=(options,value)=>{const s=el('select');for(const [id,name] of options){const o=el('option','',name);o.value=id;s.append(o);}s.value=value;return s;};
const costScopeNames={always:'В любом режиме',combat:'Только в бою',outside_combat:'Только вне боя'};
const phaseNames={turn_start:'В начале хода',turn_end:'В конце хода',each_turn_start:'В начале каждого хода',other_turn_start:'В начале чужого хода',round_start:'В начале раунда',cycle_start:'В начале цикла',never:'Не восстанавливать'};
const numberFormat=new Intl.NumberFormat('ru-RU',{maximumFractionDigits:4});
function resourceValue(value,movement,unit){if(!Number.isFinite(value))return '—';if(!movement)return numberFormat.format(value);const factor={m:1,cm:.01,ft:.3048}[unit]||1;return `${numberFormat.format(value/1000/factor)} ${{m:'м',cm:'см',ft:'фт'}[unit]||'м'}`;}
// Resource pages contain at most two rows. A final odd item spans the last row.
export function combatResourcePages(resources){const pages=[];for(let i=0;i<resources.length;i+=4)pages.push(resources.slice(i,i+4));return pages;}
export function preparationResourcePreview(quote,reserve=false,modeID=''){
 const totals=new Map(),add=q=>{if(!q?.costKnown)return;for(const c of q.costs||[]){const str=String(c.amount??''),parts=str.split('/'),n=parts.length===2?Number(parts[0])/Number(parts[1]):str.trim()?Number(str):NaN;if(Number.isFinite(n)&&n>=0)totals.set(c.statId,(totals.get(c.statId)||0)+n);}};
 const mode=quote?.modes?.find(m=>m.id===modeID)||(quote?.modes?.length===1?quote.modes[0]:null);
 add(quote?.preparation);if(reserve)add(mode?.combat||quote?.execution);
 const allowed=quote?.preparation?.available!==false&&mode?.applicable!==false&&!mode?.requirement&&(!reserve||(mode?.reserveAvailable??quote?.reserveAvailable)!==false);
 return [...totals].map(([id,cost])=>({id,cost,allowed}));
}
export class CombatHUD {
 constructor({getState,isGM,complete,useOption,endCombat,focusActor}){
  Object.assign(this,{getState,isGM,complete,useOption});this.root=el('section','combat-hud');this.root.hidden=true;this.root.setAttribute('aria-label','Пошаговый режим');
  this.heading=el('div','combat-hud-heading');this.heading.setAttribute('aria-live','polite');
  this.mode=el('strong','combat-hud-mode');this.turn=el('span','combat-hud-turn');this.status=el('span','combat-hud-status');this.heading.append(this.mode,this.turn,this.status);
  this.find=button('Найти на карте',()=>focusActor({tokenId:getState()?.initiative?.active}));
  this.find.className='combat-hud-find';this.heading.append(this.find);
  this.resourceRows=new Map();this.resources=el('div','combat-hud-resources');this.resources.tabIndex=0;this.resources.setAttribute('aria-label','Боевые ресурсы');
  this.dots=el('div','combat-hud-dots');this.prev=button('‹',()=>this.showPage(this.page-1));this.next=button('›',()=>this.showPage(this.page+1));this.prev.title='Предыдущая страница';this.next.title='Следующая страница';
  this.nav=el('div','combat-hud-nav');this.nav.append(this.prev,this.dots,this.next);this.resourceBox=el('div','combat-hud-resource-box');this.resourceBox.append(this.resources,this.nav);
  this.end=button('Завершить ход',()=>complete());this.end.className='combat-hud-end';this.end.title='Завершить ход (Enter)';
  this.finish=button('Завершить бой',endCombat);this.finish.className='combat-hud-finish';this.finish.hidden=true;
  this.actionBox=el('div','combat-hud-actions');this.actionBox.append(this.end,this.finish);
  this.toggle=button('⌃ Свернуть',()=>this.collapse(!this.collapsed));this.toggle.className='combat-hud-toggle';this.toggle.setAttribute('aria-expanded','true');
  this.side=el('div','combat-hud-side');this.prepared=el('div','combat-hud-prepared');this.prepared.hidden=true;this.side.append(this.prepared);
  this.options=el('div','combat-hud-options');this.options.hidden=true;this.options.setAttribute('aria-live','polite');this.side.append(this.options);
  this.root.append(this.heading,this.resourceBox,this.actionBox,this.toggle,this.side);
  document.getElementById('combatHudAnchor').append(this.root);
  this.page=0;this.pageCount=0;this.preparation=[];this.previewRows=[];this.collapsed=false;
  let drag=null,lastWheel=-Infinity;
  this.resources.addEventListener('wheel',e=>{if(this.pageCount<=1)return;const delta=Math.abs(e.deltaX)>Math.abs(e.deltaY)?e.deltaX:e.deltaY;if(!delta)return;e.preventDefault();if(performance.now()-lastWheel<280)return;lastWheel=performance.now();this.showPage(this.page+Math.sign(delta));},{passive:false});
  this.resources.addEventListener('keydown',e=>{if(!['ArrowLeft','ArrowRight','PageUp','PageDown'].includes(e.key))return;e.preventDefault();e.stopPropagation();this.showPage(this.page+(['ArrowRight','PageDown'].includes(e.key)?1:-1));});
  this.resources.addEventListener('pointerdown',e=>{if(this.pageCount<=1||e.button!==0)return;drag={id:e.pointerId,x:e.clientX,page:this.page,left:this.page*this.resources.clientWidth};this.resources.classList.add('dragging');this.resources.setPointerCapture(e.pointerId);this.resources.scrollLeft=drag.left;});
  this.resources.addEventListener('pointermove',e=>{if(drag?.id===e.pointerId)this.resources.scrollLeft=drag.left+drag.x-e.clientX;});
  const endDrag=(e,cancel=false)=>{if(drag?.id!==e.pointerId)return;const dx=e.clientX-drag.x,p=drag.page+(cancel||Math.abs(dx)<32?0:dx<0?1:-1);drag=null;this.resources.classList.remove('dragging');if(this.resources.hasPointerCapture(e.pointerId))this.resources.releasePointerCapture(e.pointerId);this.showPage(p);};
  this.resources.addEventListener('pointerup',e=>endDrag(e));this.resources.addEventListener('pointercancel',e=>endDrag(e,true));this.resources.addEventListener('lostpointercapture',e=>endDrag(e,true));
  if(typeof ResizeObserver!=='undefined'){
   this.resize=new ResizeObserver(()=>{
    if(!this.root.hidden&&!this.collapsed)this.showPage(this.page,false);
   });
   this.resize.observe(this.resources,{box:'border-box'});
  }
 }
 collapse(value){if(value===this.collapsed)return;this.collapsed=value;this.root.classList.toggle('collapsed',value);this.toggle.textContent=value?'⌄ Бой':'⌃ Свернуть';this.toggle.setAttribute('aria-expanded',String(!value));this.heading.inert=this.resourceBox.inert=this.actionBox.inert=value;this.side.inert=value;if(!value)this.showPage(this.page,false);}
 showPage(index,smooth=true){this.page=Math.max(0,Math.min(this.pageCount-1,index));this.resources.scrollTo({left:this.page*this.resources.clientWidth,behavior:smooth&&!matchMedia('(prefers-reduced-motion: reduce)').matches?'smooth':'instant'});this.prev.disabled=this.page===0;this.next.disabled=this.page>=this.pageCount-1;[...this.dots.children].forEach((d,i)=>{d.classList.toggle('active',i===this.page);if(i===this.page)d.setAttribute('aria-current','page');else d.removeAttribute('aria-current');});}
 hide(){this.root.hidden=true;this.key='';this.stopIntro();this.battleActive=false;this.preparation=[];this.movement=null;this.movementKey=null;this.previewRows=[];}
 refresh(pending=false){
  const s=this.getState(),v=s?.initiative;if(!v?.inCombat){this.hide();this.scene=s?.scene?.id;return;}
  const hud=s.combatHud||{},gm=this.isGM(),own=!!hud.canEnd,active=v.entries?.find(e=>e.tokenId===v.active),unit=s.mapTools?.unit||'m';
  const scene=s.scene?.id,was=this.battleActive&&this.scene===scene,start=!was&&this.scene===scene;
  if(!was){this.stopIntro();this.scene=scene;this.battleActive=true;this.collapse(false);this.page=0;}
  const waiting=waitingForCombatants(v),checkRequired=v.turnActions?.some(p=>p.blocksTurn);
  const cycleReason=gm?cycleBlock(v):v.rolling&&checkRequired&&!v.turnActions[0].canContinue?'Бросок недоступен · см. карточку':'';
  const key=JSON.stringify([scene,waiting,checkRequired,v.rolling,cycleReason,v.window,v.turnId,v.round,v.active,active?.name,hud,gm,pending,!!v.maneuver,unit]);if(key===this.key&&!this.root.hidden)return;this.key=key;this.root.hidden=false;
  this.root.classList.toggle('is-own-turn',own);this.root.classList.toggle('waiting',waiting||!!v.rolling);
  this.mode.textContent=waiting?'Бой':`Бой · раунд ${v.round||1}`;
  this.turn.textContent=v.rolling?cycleReason||(gm?'Проверьте порядок ходов':checkRequired?'Бросьте инициативу':'Инициатива · ждём начала раунда'):waiting?'Ведущий добавляет токены в бой':own&&!gm?`Твой ход${active?.name?' · '+active.name:''}`:active?`Ход: ${active.name||'Персонаж'}`:gm?'Нет активного участника':'Ход другого участника';
  this.status.hidden=!hud.status;this.status.textContent=hud.status?.label||'';
  this.find.hidden=!active;
  this.previewRows=[];this.previewKey=null;this.resourceRows.clear();this.resources.replaceChildren();const pages=combatResourcePages(hud.resources||[]);this.pageCount=pages.length;
  for(const [i,entries] of pages.entries()){
   const page=el('div','combat-hud-page');page.dataset.count=String(entries.length);
   for(const r of entries){const current=r.resource?.current?.value,maximum=r.resource?.initial?.value,box=el('div','combat-hud-resource'),title=el('span','combat-hud-resource-title',r.name||r.id),value=el('span','combat-hud-value');title.title=r.name||r.id;const meter=el('div','combat-hud-meter'),fill=el('div','combat-hud-fill'),ghost=el('div','combat-hud-ghost');ghost.hidden=true;meter.append(fill,ghost);box.append(title,value,meter);page.append(box);const row={box,value,fill,ghost,current,maximum,movement:r.movement,unit,page:i};this.resourceRows.set(r.id,row);this.paintRow(row,null);}
   this.resources.append(page);
  }
  this.resourceBox.hidden=!pages.length;this.nav.hidden=pages.length<2;this.dots.replaceChildren(...pages.map((_,i)=>{const dot=button('',()=>this.showPage(i));dot.title=`Страница ${i+1} из ${pages.length}`;dot.setAttribute('aria-label',dot.title);return dot;}));this.showPage(this.page,false);
  this.end.hidden=!(hud.canEnd||gm&&v.entries?.length);this.end.disabled=pending||!!v.maneuver||!!checkRequired;this.end.title=checkRequired?'Перед завершением хода выполните обязательную проверку':'Завершить ход (Enter)';this.end.textContent=pending?'Завершение…':checkRequired?'Требуется проверка':'Завершить ход';
  const offer=v.window,ending=offer?.at==='turn_end';
  this.options.hidden=!offer;this.options.replaceChildren();
  if(offer){
   this.collapse(false);
   if(ending){this.end.disabled=true;this.end.textContent='Выберите действие';this.end.title='Завершение хода';}
   this.options.append(el('strong','',ending?'В конце хода':'До первого действия или перемещения'));
   for(const option of offer.options||[]){
    const costs=option.costs?.map(c=>c.amount+' '+c.name).join(', ');
    const use=button(option.name+(costs?' · '+costs:''),()=>this.useOption(option,v.turnId,offer.version));
    use.dataset.action=option.actionId;use.disabled=pending||!!checkRequired;this.options.append(use);
   }
   if(ending){
    const skip=button('Завершить без остальных',()=>this.complete(offer.version,v.turnId));
    skip.className='turn-skip';skip.disabled=pending;this.options.append(skip);
   }
  }
  if(v.rolling){
   this.end.disabled=pending||!!v.maneuver||!!cycleReason;
   this.end.textContent=cycleReason?'Инициатива':'Начать раунд';
   this.end.title=cycleReason||'Начать первый ход в выбранном порядке';
  }
  this.finish.hidden=!gm;this.finish.disabled=pending;
  this.actionBox.hidden=this.end.hidden&&this.finish.hidden;
  this.applyPreview();if(start)this.intro();
 }
 paintRow(row,preview){const valid=preview&&Number.isFinite(preview.cost)&&Number.isFinite(row.current),after=valid?Math.max(0,row.current-preview.cost):row.current,pct=n=>Number.isFinite(n)&&row.maximum>0?Math.max(0,Math.min(100,n/row.maximum*100)):0;
  row.value.textContent=`${resourceValue(after,row.movement,row.unit)} / ${resourceValue(row.maximum,row.movement,row.unit)}`;row.fill.style.width=`${pct(after)}%`;row.ghost.hidden=!valid;row.ghost.style.left=`${pct(after)}%`;row.ghost.style.width=`${Math.max(0,pct(row.current)-pct(after))}%`;row.box.classList.toggle('movement-preview',!!valid);row.box.classList.toggle('movement-preview-invalid',!!valid&&!preview.allowed);row.box.title=valid?`Предполагаемый расход: ${resourceValue(preview.cost,row.movement,row.unit)}`:'';
 }
 applyPreview(){const previews=this.preparation.length?this.preparation:this.movement?[this.movement]:[],key=JSON.stringify(previews);if(key===this.previewKey)return;this.previewKey=key;for(const row of this.previewRows)this.paintRow(row,null);this.previewRows=[];for(const p of previews){const row=this.resourceRows.get(p.id);if(row){this.paintRow(row,p);this.previewRows.push(row);}}}
 setMovementPreview(preview){const key=preview?`${preview.id}/${preview.cost}/${preview.allowed}`:'';if(key===this.movementKey)return;this.movementKey=key;this.movement=preview;this.applyPreview();}
 setPreparationPreview(previews){const previous=JSON.stringify(this.preparation);this.preparation=previews||[];this.applyPreview();if(previous===JSON.stringify(this.preparation))return;const row=this.resourceRows.get(this.preparation[0]?.id);if(row&&row.page!==this.page)this.showPage(row.page);}
 stopIntro(){this.introAnimation?.cancel();this.introAnimation=null;this.sparkLayer?.remove();this.sparkLayer=null;this.root.classList?.remove('intro-running');}
 intro(){this.stopIntro();if(matchMedia('(prefers-reduced-motion: reduce)').matches)return;const rect=this.root.getBoundingClientRect();
  const scale=Math.min(1.18,Math.max(1,(innerWidth-24)/rect.width));
  this.root.classList.add('intro-running');
  const center=`translate(-50%,calc(50vh - 50%)) scale(${scale})`;
  const layer=el('div','combat-hud-sparks');layer.setAttribute('aria-hidden','true');this.root.parentElement.append(layer);this.sparkLayer=layer;
  for(let i=0;i<80;i++){const a=i/80*Math.PI*2+Math.sin(i*12.7)*.15,x=Math.cos(a),y=Math.sin(a),distance=100+(i*37)%175,r=Math.min(rect.width*scale/2/Math.max(.001,Math.abs(x)),rect.height*scale/2/Math.max(.001,Math.abs(y))),n=el('i','combat-hud-spark');n.style.cssText=`left:calc(50% + ${x*r}px);top:calc(50% + ${y*r}px);width:${i%4===0?5:18+(i*19)%35}px;height:${2+i%3}px`;layer.append(n);const t=(f,k)=>`translate(${x*distance*f}px,${y*distance*f+35*f*f}px) rotate(${a}rad) scaleX(${k})`;n.animate([{opacity:0,transform:t(0,.35)},{opacity:1,transform:t(.12,1),offset:.10},{opacity:.95,transform:t(.5,1),offset:.4},{opacity:0,transform:t(1,.1)}],{duration:790+(i*29)%400,delay:(i%7)*12,easing:'cubic-bezier(.15,.55,.35,1)',fill:'forwards'});}
  this.introAnimation=this.root.animate([
   {opacity:0,transform:center},
   {opacity:1,transform:center,offset:.07},
   {transform:center,offset:.32,easing:'cubic-bezier(.45,.03,.20,1)'},
   {opacity:1,transform:'translate(-50%,0px) scale(1)'}
  ],{duration:1320,fill:'both'});this.introAnimation.onfinish=()=>this.stopIntro();
 }
}
const comparisonOptions=[['==','Равно'],['!=','Не равно'],['<','Меньше'],['<=','Меньше или равно'],['>','Больше'],['>=','Больше или равно']];
export function tokenStateOperators(type){return comparisonOptions.slice(0,type==='integer'||type==='number'?6:2);}
export function tokenStateValue(type,raw){
 if(type==='string')return {type,value:String(raw)};
 if(type==='boolean')return raw==='true'||raw==='false'?{type,value:raw==='true'}:null;
 if(type!=='integer'&&type!=='number'||String(raw).trim()==='')return null;
 const value=Number(raw);if(!Number.isFinite(value)||type==='integer'&&!Number.isSafeInteger(value))return null;
 return {type,value};
}
export function validTokenStateDraft(rule,stats){
 const d=Object.hasOwn(stats,rule.statId)?stats[rule.statId]:null;
 if(!d||!rule.id)return false;if(rule.disabled)return true;
 const v=rule.value;
 return !!v&&v.type===d.type&&tokenStateOperators(d.type).some(([op])=>op===rule.operator)&&typeof rule.label==='string'&&!!rule.label.trim()&&[...rule.label].length<=80&&/^#[0-9a-f]{6}$/i.test(rule.color)&&Number.isSafeInteger(rule.priority===undefined?0:rule.priority)&&Math.abs(rule.priority??0)<=1000000&&((v.type==='string'&&typeof v.value==='string'&&[...v.value].length<=4000)||(v.type==='boolean'&&typeof v.value==='boolean')||(v.type==='number'&&Number.isFinite(v.value))||(v.type==='integer'&&Number.isSafeInteger(v.value)));
}
const sameTokenState=(a,b)=>a.statId===b.statId&&a.id===b.id;
// Effective rule list for the GM's editor and character cards. Keep disabled
// defaults visible so they can be re-enabled; no client-side combat authority.
export function tokenStateRulesByStat(view){
 const result=new Map(),add=(rule,source)=>{let rules=result.get(rule.statId);if(!rules)result.set(rule.statId,rules=[]);const i=rules.findIndex(r=>r.id===rule.id);const item={...rule,source};if(i<0)rules.push(item);else rules[i]=item;};
 for(const r of view?.tokenStateDefaults||[])add(r,'ruleset');
 for(const r of view?.overrides?.tokenStates||[])add(r,'campaign');
 return result;
}
export function tokenStateMatches(rule,actual){
 if(rule.disabled||!actual||actual.type!==rule.value?.type)return false;
 const a=actual.value,b=rule.value.value;
 switch(rule.operator){case '==':return a===b;case '!=':return a!==b;case '<':return a<b;case '<=':return a<=b;case '>':return a>b;case '>=':return a>=b;default:return false;}
}
export function tokenStateCondition(rule){const v=rule.value;return `${rule.operator||'=='} ${v?.type==='boolean'?(v.value?'Да':'Нет'):v?.type==='string'?JSON.stringify(v.value):v?.value??'—'}`;}
export class CombatSettingsPanel {
 constructor({mount,save}){Object.assign(this,{mount,save});}
 update(view,locked){
  const updatedView=this.view!==view;
  const revision=view.overrides?.revision||0;
  this.view=view;this.locked=locked;
  if(!this.draft||revision!==this.draft.revision&&!this.saving&&!this.modified)this.open(view);
  if(this.awaitingRevision&&revision>this.draft.revision)this.confirm(revision);
  if(this.modified&&!this.saving&&revision!==this.draft.revision)this.showConflict();
  this.refills.hidden=this.costs.hidden=locked;
  if(updatedView&&this.queued&&!this.saving)this.commit();
 }
 confirm(revision){
  const queued=this.queued;
  this.modified=this.editedWhileSaving;
  this.saving=this.awaitingRevision=this.editedWhileSaving=this.queued=false;
  if(revision>this.draft.revision+1){
   if(this.modified){this.showConflict();return;}
   this.open(this.view);
  }
  else this.draft.revision=revision;
  this.feedback.textContent='Изменения сохранены';
  if(queued)this.commit();
 }
 receipt(error){
  if(!this.saving)return;
  if(error){
   const queued=this.queued;
   this.saving=this.awaitingRevision=this.editedWhileSaving=this.queued=false;
   this.feedback.textContent=String(error);
   if(queued)this.commit();
   return;
  }
  const revision=this.view.overrides?.revision||0;
  if(revision>this.draft.revision)this.confirm(revision);
  else this.awaitingRevision=true;
 }
 markModified(){this.modified=true;if(this.saving)this.editedWhileSaving=true;}
 showConflict(){
  this.feedback.textContent='Настройки изменились. Обновите их перед дальнейшим редактированием.';
  this.reload.hidden=false;
 }
 commit(){
  this.markModified();
  if(this.saving){this.queued=true;return;}
  this.queued=false;
  const {revision,tokenStates,refills,costs}=this.draft;
  if(revision!==(this.view.overrides?.revision||0)){
   this.showConflict();
   return;
  }
  if(tokenStates.some(rule=>!validTokenStateDraft(rule,this.view.stats||{}))||Object.values(costs).some(cost=>Object.values(cost).some(n=>typeof n!=='number'||!Number.isFinite(n)||n<0||n>1e9))){
   this.feedback.textContent='Проверьте условия состояний и стоимость ресурсов';
   return;
  }
  if(this.save(structuredClone({revision,tokenStates,refills,costs}))){
   this.saving=true;
   this.feedback.textContent='Сохранение…';
  }else this.queued=true;
 }
 open(view){
  const overrides=view.overrides||{};
  this.draft={revision:overrides.revision||0,tokenStates:structuredClone(overrides.tokenStates||[]),refills:structuredClone(overrides.refills||{}),costs:structuredClone(overrides.costs||{})};
  this.modified=false;
  const body=el('div','combat-config-body');this.body=body;
  const states=el('section','combat-config-section');states.append(el('h3','','Условные состояния токенов'),el('p','muted','Условие проверяется по эффективному значению характеристики, у ресурса — по текущему значению. Надпись и оттенок видны и вне боя; запрет действий работает только в бою. Блокирующее состояние важнее остальных, затем выигрывает больший приоритет.'));
  const statOptions=Object.entries(view.stats||{}).map(([id,d])=>[id,`${d.name||id} (${id})`]);
  const defaults=view.tokenStateDefaults||[];
  const firstRule=Object.hasOwn(view.stats||{},this.selectedStat)?this.selectedStat:(this.draft.tokenStates[0]||defaults[0])?.statId||'';
  const statePicker=select([['','Выберите характеристику…'],...statOptions],firstRule);this.selectedStat=firstRule;
  const openRules=new Set(),renderedRules=new Map();const keyFor=r=>JSON.stringify([r.statId,r.id]);
  const stateEditor=el('div','combat-config-section'),addBar=el('div','combat-config-cost-row');
  const add=button('Добавить условие',()=>{const statId=statePicker.value;if(!statId)return;if(this.draft.tokenStates.length>=64){this.feedback.textContent='Достигнут предел 64 собственных правил';return;}const type=view.stats[statId].type;let n=1;while([...defaults,...this.draft.tokenStates].some(r=>r.statId===statId&&r.id===`campaign-${n}`))n++;openRules.add(keyFor({statId,id:`campaign-${n}`}));this.draft.tokenStates.push({id:`campaign-${n}`,statId,operator:'==',value:tokenStateValue(type,type==='boolean'?'false':type==='string'?'':'0'),label:'Состояние',color:'#808080',block:false,priority:0});renderState();this.commit();});
  add.disabled=!firstRule;statePicker.onchange=()=>{this.selectedStat=statePicker.value;add.disabled=!statePicker.value;};
  addBar.append(label('Характеристика',statePicker),add);states.append(addBar,stateEditor);body.append(states);
  const findOwn=r=>this.draft.tokenStates.find(x=>sameTokenState(x,r));
  const replaceOwn=(key,value)=>{const index=this.draft.tokenStates.findIndex(x=>sameTokenState(x,key));if(index<0){if(value)this.draft.tokenStates.push(value);}else if(value)this.draft.tokenStates[index]=value;else this.draft.tokenStates.splice(index,1);};
  const renderState=()=>{
   for(const [id,row] of renderedRules){if(row.open)openRules.add(id);else openRules.delete(id);}renderedRules.clear();stateEditor.replaceChildren();
   const ids=new Set([...defaults,...this.draft.tokenStates].map(r=>r.statId));
   if(!ids.size)stateEditor.append(el('p','muted','Нет настроенных состояний.'));
   for(const [statId,title] of statOptions){if(!ids.has(statId))continue;const d=view.stats[statId],type=d.type;
   const group=el('section','combat-state-group');group.append(el('h4','',title));stateEditor.append(group);
   const baseRules=defaults.filter(r=>r.statId===statId),ownRules=this.draft.tokenStates.filter(r=>r.statId===statId);
   const keys=[...baseRules,...ownRules.filter(r=>!baseRules.some(b=>sameTokenState(b,r)))];
   for(const key of keys){
    const base=baseRules.find(r=>sameTokenState(r,key)),own=findOwn(key),r=own&&!own.disabled?own:base||own;
    const row=el('details','combat-state-rule'),name=el('input'),color=el('input'),block=el('input'),priority=el('input');
    name.type='text';name.maxLength=80;name.value=r?.label??'Состояние';color.type='color';color.value=r?.color||'#808080';block.type='checkbox';block.checked=r?.block??false;priority.type='number';priority.min='-1000000';priority.max='1000000';priority.step='1';priority.value=r?.priority===null?'':String(r?.priority??0);
    const operators=tokenStateOperators(type),op=select(operators,r?.operator||'==');
    const raw=r?.value===null?'':r?.value?.value??(type==='boolean'?false:type==='string'?'':0);
    const value=type==='boolean'?select([['false','Нет (false)'],['true','Да (true)']],String(raw)):el('input');
    if(type!=='boolean'){value.type=type==='string'?'text':'number';if(type!=='string')value.step=type==='integer'?'1':'any';else value.maxLength=4000;value.value=String(raw);}
    const mode=base?select([['inherit','Как в рулсете'],['custom','Переопределить'],['off','Отключить']],own?(own.disabled?'off':'custom'):'inherit'):null;
    const fields=el('div','combat-config-section');fields.append(label('Оператор',op),label('Значение',value),label('Красная надпись',name),label('Оттенок',color),label('Приоритет',priority),label('Запретить действия и игровое перемещение',block));
    const summary=el('summary','',`${r?.label||key.id} · ${own?.disabled?'Отключено':tokenStateCondition(r||{})}`);row.open=openRules.has(keyFor(key));renderedRules.set(keyFor(key),row);row.append(summary);
    const controls=el('div','combat-config-section combat-state-fields');if(mode)controls.append(label('Источник',mode));controls.append(fields);row.append(controls);
    const store=()=>{const m=mode?.value||'custom';if(m==='inherit')replaceOwn(key,null);else if(m==='off')replaceOwn(key,{id:key.id,statId,disabled:true});else replaceOwn(key,{id:key.id,statId,operator:op.value,value:tokenStateValue(type,value.value),label:name.value,color:color.value,block:block.checked,priority:priority.value===''?null:Number(priority.value)});};
    if(mode)mode.onchange=()=>{store();renderState();this.commit();};else controls.append(button('Удалить правило',()=>{replaceOwn(key,null);renderState();this.commit();}));
    for(const input of [op,value,name,color,block,priority]){
     input.disabled=!!mode&&mode.value!=='custom';
     input.oninput=()=>{this.markModified();store();const next=findOwn(key);summary.textContent=`${next?.label||key.id} · ${tokenStateCondition(next||{})}`;};
     input.onchange=()=>{input.oninput();this.commit();};
    }
    fields.hidden=mode?.value==='off';group.append(row);
   }
   }
  };renderState();
  const refills=this.refills=el('section','combat-config-section');refills.append(el('h3','','Восстановление ресурсов'));
  for(const [id,phase] of Object.entries(view.refills||{})){
   const s=select([['',`Как в рулсете (${phaseNames[phase]||phase})`],...Object.entries(phaseNames).filter(([key])=>(key!=='cycle_start'||view.cycles)&&(!view.stats[id]?.movement||['turn_start','turn_end','never'].includes(key)))],this.draft.refills[id]||'');
   s.onchange=()=>{
    if(s.value)Object.defineProperty(this.draft.refills,id,{value:s.value,writable:true,enumerable:true,configurable:true});
    else delete this.draft.refills[id];
    this.commit();
   };
   refills.append(label(view.stats[id]?.name||id,s));
  }
  if(!Object.keys(view.refills||{}).length)refills.append(el('p','muted','В рулсете нет расходуемых ресурсов действия.'));
  const costs=this.costs=el('section','combat-config-section');costs.append(el('h3','','Стоимость действий'),el('p','muted','Стоимость именованных способов задаётся в рулсете. Пустая собственная стоимость обычного действия делает его бесплатным. Формулы и альтернативы сохраняются при выборе «Как в рулсете».'));
  const actionPicker=select([['','Выберите действие…'],...Object.entries(view.actions||{}).filter(([,action])=>!action.hasModes).map(([id,a])=>[id,`${a.name||id} (${id})`])],'');const costEditor=el('div','combat-config-section');costs.append(label('Действие',actionPicker),costEditor);
  const budgets=statOptions.filter(([id])=>view.stats[id]?.resource&&['integer','number'].includes(view.stats[id]?.type));
  const renderCost=()=>{
   costEditor.replaceChildren();const id=actionPicker.value;if(!id)return;
   const action=view.actions[id],base=action?.cost;
   const mode=select([['inherit','Как в рулсете'],['custom','Собственная стоимость']],Object.hasOwn(this.draft.costs,id)?'custom':'inherit');
   const list=el('div','combat-config-section');
   costEditor.append(label('Режим',mode),el('p','muted',`Рулсет: ${base==null?'бесплатно':JSON.stringify(base)}`),el('p','muted',`Списание: ${costScopeNames[action?.costScope]||'По настройке каждого ресурса'}. Режим меняется в редакторе действия или рулсете.`),list);
   const rows=()=>{
    list.replaceChildren();list.hidden=mode.value!=='custom';if(list.hidden)return;
    for(const [stat,n] of Object.entries(this.draft.costs[id]||{})){
     const row=el('div','combat-config-cost-row'),input=el('input');
     input.type='number';input.min='0';input.max='1000000000';input.step='any';input.value=String(n);
     input.oninput=()=>{this.markModified();this.draft.costs[id][stat]=input.value===''?null:Number(input.value);};
     input.onchange=()=>{input.oninput();this.commit();};
     row.append(label(`${view.stats[stat]?.name||stat} · ${costScopeNames[action?.costScope||view.stats[stat]?.costScope]||'По рулсету'}`,input),button('Убрать',()=>{delete this.draft.costs[id][stat];rows();this.commit();}));
     list.append(row);
    }
    const picker=select([['','Добавить ресурс…'],...budgets.filter(([stat])=>!Object.hasOwn(this.draft.costs[id]||{},stat))],'');
    picker.onchange=()=>{
     if(!picker.value)return;
     Object.defineProperty(this.draft.costs[id],picker.value,{value:1,writable:true,enumerable:true,configurable:true});
     rows();this.commit();
    };
    list.append(picker);
   };
   mode.onchange=()=>{
    if(mode.value==='custom')Object.defineProperty(this.draft.costs,id,{value:Object.create(null),writable:true,enumerable:true,configurable:true});
    else delete this.draft.costs[id];
    rows();this.commit();
   };
   rows();
  };
  actionPicker.onchange=renderCost;
  this.feedback=el('p','muted');this.feedback.setAttribute('role','status');
  this.reload=button('Загрузить сохранённые настройки',()=>this.open(this.view));this.reload.hidden=true;
  refills.hidden=costs.hidden=!!this.locked;
  body.append(refills,costs);
  this.mount.replaceChildren(this.feedback,this.reload,body);
 }
}
