// Combat state is derived from the last authoritative map and character updates.
// Local checks are hints only; all mutations are validated by the server.
export function combatTokenError(state, token) {
 if (!state?.initiative?.inCombat || !token?.characterInstanceId) return '';
 if (!state.initiative.entries?.some(e => e.tokenId === token.id)) return 'Персонаж не участвует в бою';
 const status = state.characterDisplays?.[token.characterInstanceId]?.combatStatus;
 return status?.block ? status.label || 'Персонаж не может действовать' : '';
}
export function tokenMovementError(state,token) {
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
const phaseNames={turn_start:'В начале хода',turn_end:'В конце хода',never:'Не восстанавливать'};
const numberFormat=new Intl.NumberFormat('ru-RU',{maximumFractionDigits:4});
function resourceValue(value,movement,unit){if(!Number.isFinite(value))return '—';if(!movement)return numberFormat.format(value);const factor={m:1,cm:.01,ft:.3048}[unit]||1;return `${numberFormat.format(value/1000/factor)} ${{m:'м',cm:'см',ft:'фт'}[unit]||'м'}`;}
export class CombatHUD {
 constructor({parent,getState,isGM,complete,openTracker}){
  Object.assign(this,{getState,isGM});this.root=el('section','combat-hud');this.root.hidden=true;this.root.setAttribute('aria-label','Пошаговый режим');
  this.heading=el('div','combat-hud-heading');this.heading.setAttribute('aria-live','polite');
  this.mode=el('strong','combat-hud-mode');this.turn=el('span','combat-hud-turn');this.heading.append(this.mode,this.turn);
  this.resourceRows=new Map();this.resources=el('div','combat-hud-resources');this.status=el('span','combat-hud-status');
  this.end=button('Завершить ход',complete);this.end.className='combat-hud-end';this.tracker=button('Участники',openTracker);this.tracker.className='combat-hud-tracker';
  const controls=el('div','combat-hud-controls');controls.append(this.tracker,this.end);this.root.append(this.heading,this.status,this.resources,controls);parent.append(this.root);
 }
 hide(){this.root.hidden=true;this.key='';}
 refresh(pending=false){
  const s=this.getState(),v=s?.initiative;if(!v?.inCombat){this.hide();return;}
  const hud=s.combatHud||{},gm=this.isGM(),own=!!hud.canEnd&&!gm,active=v.entries?.find(e=>e.tokenId===v.active),unit=s.mapTools?.unit||'m';
  const key=JSON.stringify([v.round,v.active,active?.name,hud,gm,pending,unit]);if(key===this.key&&!this.root.hidden)return;this.key=key;this.root.hidden=false;
  this.root.classList.toggle('is-own-turn',own);this.mode.textContent=`Бой · раунд ${v.round||1}`;
  this.turn.textContent=own?`Ваш ход${active?.name?' · '+active.name:''}`:active?`Ход: ${active.name||'Персонаж'}`:gm?'Нет активного участника':'Ход другого участника';
  this.status.hidden=!hud.status;this.status.textContent=hud.status?.label||'';
  this.previewRow=null;this.previewKey=null;this.resourceRows.clear();this.resources.replaceChildren();for(const r of hud.resources||[]){const current=r.resource?.current?.value,maximum=r.resource?.initial?.value,box=el('div','combat-hud-resource'),title=el('span','combat-hud-resource-title',r.name||r.id),value=el('span','combat-hud-value',`${resourceValue(current,r.movement,unit)} / ${resourceValue(maximum,r.movement,unit)}`);const meter=el('div','combat-hud-meter'),fill=el('div','combat-hud-fill');fill.style.width=`${Number.isFinite(current)&&maximum>0?Math.max(0,Math.min(100,current/maximum*100)):0}%`;meter.append(fill);box.append(title,value,meter);this.resources.append(box);this.resourceRows.set(r.id,{box,value,fill,current,maximum,movement:r.movement,unit});}this.resources.hidden=!this.resources.children.length;
  this.end.hidden=!(hud.canEnd||gm&&v.entries?.length);this.end.disabled=pending;this.end.textContent=pending?'Завершение…':'Завершить ход';
 }
 setMovementPreview(preview){
  const row=preview&&!this.root.hidden?this.resourceRows.get(preview.id):null;
  const key=row?`${preview.cost}/${preview.allowed}`:'';
  if(row===this.previewRow&&key===this.previewKey)return;
  const restore=r=>{r.value.textContent=`${resourceValue(r.current,r.movement,r.unit)} / ${resourceValue(r.maximum,r.movement,r.unit)}`;r.fill.style.width=`${Number.isFinite(r.current)&&r.maximum>0?Math.max(0,Math.min(100,r.current/r.maximum*100)):0}%`;r.box.classList.remove('movement-preview','movement-preview-invalid');r.box.removeAttribute('title');};
  if(this.previewRow)restore(this.previewRow);this.previewRow=row;this.previewKey=key;
  if(!row||!Number.isFinite(preview.cost)||!Number.isFinite(row.current))return;
  const after=Math.max(0,row.current-preview.cost);row.box.classList.add('movement-preview');row.box.classList.toggle('movement-preview-invalid',!preview.allowed);
  row.value.textContent=`${resourceValue(after,row.movement,row.unit)} / ${resourceValue(row.maximum,row.movement,row.unit)}`;row.fill.style.width=`${row.maximum>0?Math.max(0,Math.min(100,after/row.maximum*100)):0}%`;
  row.box.title=`Прогноз: расход ${resourceValue(preview.cost,row.movement,row.unit)}, текущий запас ${resourceValue(row.current,row.movement,row.unit)}`;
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
   const s=select([['',`Как в рулсете (${phaseNames[phase]||phase})`],...Object.entries(phaseNames)],this.draft.refills[id]||'');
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
