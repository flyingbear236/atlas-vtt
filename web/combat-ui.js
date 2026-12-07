// Combat state is derived from the last authoritative map and character updates.
// Local checks are hints only; all mutations are validated by the server.
export function combatTokenError(state, token) {
 if (!state?.initiative?.inCombat || !token?.characterInstanceId) return '';
 if (!state.initiative.entries?.some(e => e.tokenId === token.id)) return 'Персонаж не участвует в бою';
 const status = state.characterDisplays?.[token.characterInstanceId]?.combatStatus;
 return status?.block ? status.label || 'Персонаж не может действовать' : '';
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
  this.resources=el('div','combat-hud-resources');this.status=el('span','combat-hud-status');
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
  this.resources.replaceChildren();for(const r of hud.resources||[]){const current=r.resource?.current?.value,maximum=r.resource?.initial?.value,box=el('div','combat-hud-resource'),title=el('span','combat-hud-resource-title',r.name||r.id),value=el('span','combat-hud-value',`${resourceValue(current,r.movement,unit)} / ${resourceValue(maximum,r.movement,unit)}`);const meter=el('div','combat-hud-meter'),fill=el('div','combat-hud-fill');fill.style.width=`${Number.isFinite(current)&&maximum>0?Math.max(0,Math.min(100,current/maximum*100)):0}%`;meter.append(fill);box.append(title,value,meter);this.resources.append(box);}this.resources.hidden=!this.resources.children.length;
  this.end.hidden=!(hud.canEnd||gm&&v.entries?.length);this.end.disabled=pending;this.end.textContent=pending?'Завершение…':'Завершить ход';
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
export class CombatSettingsDialog {
 constructor({save,toast}){Object.assign(this,{save,toast});this.dialog=el('dialog','combat-config-dialog');this.dialog.addEventListener('cancel',e=>{if(this.saving)e.preventDefault();});document.body.append(this.dialog);}
 close(){this.saving=false;if(this.dialog.open)this.dialog.close();}
 receipt(error,view,locked=false){if(!this.saving)return;this.saving=false;this.body.inert=false;this.saveButton.disabled=false;
  if(error){this.feedback.textContent=String(error);return;}
  if(!view||!(view.overrides?.revision>(this.draft.revision||0))){this.feedback.textContent='Сохранено. Ожидается обновление настроек; при необходимости закройте и откройте окно.';this.saveButton.disabled=true;return;}
  const scroll=this.dialog.scrollTop;this.open(view,this.selectedStat,locked);this.dialog.scrollTop=scroll;this.feedback.textContent='Изменения сохранены';
 }

 open(view,initialStat='',locked=false){if(!view){this.toast('Настройки ещё не загружены');return;}this.view=view;this.draft=structuredClone(view.overrides||{});this.draft.tokenStates||=[];this.draft.refills||={};this.draft.costs||={};this.saving=false;this.dialog.replaceChildren();
  const head=el('div','combat-config-heading');head.append(el('h2','','Настройки пошагового режима'),button('Закрыть',()=>{if(!this.saving)this.close();}));this.dialog.append(head);
  this.dialog.append(el('p','muted','Настройки действуют на всю кампанию и переопределяют значения рулсета. Стоимость и восстановление ресурсов изменяются вне боя.'));
  const body=el('div','combat-config-body');this.body=body;this.dialog.append(body);
  const rollMode=select([['automatic','Автоматически'],['manual','По кнопке на каждом этапе']],this.draft.actionRollMode||'automatic');
  rollMode.onchange=()=>{this.draft.actionRollMode=rollMode.value;};
  body.append(label('Броски в многоэтапных действиях',rollMode));
  const states=el('section','combat-config-section');states.append(el('h3','','Условные состояния токенов'),el('p','muted','Условие проверяется по эффективному значению характеристики, у ресурса — по текущему значению. Надпись и оттенок видны и вне боя; запрет действий работает только в бою. Блокирующее состояние важнее остальных, затем выигрывает больший приоритет.'));
  const statOptions=Object.entries(view.stats||{}).map(([id,d])=>[id,`${d.name||id} (${id})`]);
  const defaults=view.tokenStateDefaults||[];
  const firstRule=initialStat&&Object.hasOwn(view.stats||{},initialStat)?initialStat:(this.draft.tokenStates[0]||defaults[0])?.statId||'';
  const statePicker=select([['','Выберите характеристику…'],...statOptions],firstRule);this.selectedStat=firstRule;
  const openRules=new Set(),renderedRules=new Map();const keyFor=r=>JSON.stringify([r.statId,r.id]);
  const stateEditor=el('div','combat-config-section'),addBar=el('div','combat-config-cost-row');
  const add=button('Добавить условие',()=>{const statId=statePicker.value;if(!statId)return;if(this.draft.tokenStates.length>=64){this.toast('Достигнут предел 64 собственных правил');return;}const type=view.stats[statId].type;let n=1;while([...defaults,...this.draft.tokenStates].some(r=>r.statId===statId&&r.id===`campaign-${n}`))n++;openRules.add(keyFor({statId,id:`campaign-${n}`}));this.draft.tokenStates.push({id:`campaign-${n}`,statId,operator:'==',value:tokenStateValue(type,type==='boolean'?'false':type==='string'?'':'0'),label:'Состояние',color:'#808080',block:false,priority:0});renderState();});
  add.disabled=!firstRule;statePicker.onchange=()=>{this.selectedStat=statePicker.value;add.disabled=!statePicker.value;};
  addBar.append(label('Характеристика',statePicker),add);states.append(addBar,stateEditor);body.append(states);
  const findOwn=r=>this.draft.tokenStates.find(x=>sameTokenState(x,r));
  const replaceOwn=(key,value)=>{const index=this.draft.tokenStates.findIndex(x=>sameTokenState(x,key));if(index<0){if(value)this.draft.tokenStates.push(value);}else if(value)this.draft.tokenStates[index]=value;else this.draft.tokenStates.splice(index,1);};
  let firstRender=true;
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
    const summary=el('summary','',`${r?.label||key.id} · ${own?.disabled?'Отключено':tokenStateCondition(r||{})}`);row.open=openRules.has(keyFor(key))||firstRender&&statId===initialStat;renderedRules.set(keyFor(key),row);row.append(summary);
    const controls=el('div','combat-config-section combat-state-fields');if(mode)controls.append(label('Источник',mode));controls.append(fields);row.append(controls);
    const store=()=>{const m=mode?.value||'custom';if(m==='inherit')replaceOwn(key,null);else if(m==='off')replaceOwn(key,{id:key.id,statId,disabled:true});else replaceOwn(key,{id:key.id,statId,operator:op.value,value:tokenStateValue(type,value.value),label:name.value,color:color.value,block:block.checked,priority:priority.value===''?null:Number(priority.value)});};
    if(mode)mode.onchange=()=>{store();renderState();};else controls.append(button('Удалить правило',()=>{replaceOwn(key,null);renderState();}));
    for(const input of [op,value,name,color,block,priority]){input.disabled=!!mode&&mode.value!=='custom';input.oninput=input.onchange=()=>{store();const next=findOwn(key);summary.textContent=`${next?.label||key.id} · ${tokenStateCondition(next||{})}`;};}
    fields.hidden=mode?.value==='off';group.append(row);
   }
   }
   firstRender=false;
  };renderState();
  const refills=el('section','combat-config-section');refills.append(el('h3','','Восстановление ресурсов'));
  for(const [id,phase] of Object.entries(view.refills||{})){const s=select([['',`Как в рулсете (${phaseNames[phase]||phase})`],...Object.entries(phaseNames)],this.draft.refills[id]||'');s.onchange=()=>{if(s.value)Object.defineProperty(this.draft.refills,id,{value:s.value,writable:true,enumerable:true,configurable:true});else delete this.draft.refills[id];};refills.append(label(view.stats[id]?.name||id,s));}if(!Object.keys(view.refills||{}).length)refills.append(el('p','muted','В рулсете нет расходуемых ресурсов действия.'));if(!locked)body.append(refills);
  const costs=el('section','combat-config-section');costs.append(el('h3','','Стоимость действий'),el('p','muted','Стоимость именованных способов задаётся в рулсете. Пустая собственная стоимость обычного действия делает его бесплатным. Формулы и альтернативы сохраняются при выборе «Как в рулсете».'));
  const actionPicker=select([['','Выберите действие…'],...Object.entries(view.actions||{}).filter(([,action])=>!action.hasModes).map(([id,a])=>[id,`${a.name||id} (${id})`])],'');const costEditor=el('div','combat-config-section');costs.append(label('Действие',actionPicker),costEditor);if(!locked)body.append(costs);
  const budgets=statOptions.filter(([id])=>view.stats[id]?.resource&&['integer','number'].includes(view.stats[id]?.type));
  const renderCost=()=>{costEditor.replaceChildren();const id=actionPicker.value;if(!id)return;const base=view.actions[id]?.cost;const own=Object.hasOwn(this.draft.costs,id);const mode=select([['inherit','Как в рулсете'],['custom','Собственная стоимость']],own?'custom':'inherit');const list=el('div','combat-config-section');costEditor.append(label('Режим',mode),el('p','muted',`Рулсет: ${base==null?'бесплатно':JSON.stringify(base)}`),el('p','muted',`Списание: ${costScopeNames[view.actions[id]?.costScope]||'По настройке каждого ресурса'}. Режим меняется в редакторе действия или рулсете.`),list);const rows=()=>{list.replaceChildren();list.hidden=mode.value!=='custom';if(list.hidden)return;for(const [stat,n] of Object.entries(this.draft.costs[id]||{})){const row=el('div','combat-config-cost-row'),input=el('input');input.type='number';input.min='0';input.max='1000000000';input.step='any';input.value=String(n);input.oninput=()=>{this.draft.costs[id][stat]=input.value===''?null:Number(input.value);};row.append(label(`${view.stats[stat]?.name||stat} · ${costScopeNames[view.actions[id]?.costScope||view.stats[stat]?.costScope]||'По рулсету'}`,input),button('Убрать',()=>{delete this.draft.costs[id][stat];rows();}));list.append(row);}const picker=select([['','Добавить ресурс…'],...budgets.filter(([stat])=>!Object.hasOwn(this.draft.costs[id]||{},stat))],'');picker.onchange=()=>{if(picker.value){Object.defineProperty(this.draft.costs[id],picker.value,{value:1,writable:true,enumerable:true,configurable:true});rows();}};list.append(picker);};mode.onchange=()=>{if(mode.value==='custom'){if(!Object.hasOwn(this.draft.costs,id))Object.defineProperty(this.draft.costs,id,{value:Object.create(null),writable:true,enumerable:true,configurable:true});}else delete this.draft.costs[id];rows();};rows();};actionPicker.onchange=renderCost;
  this.feedback=el('p','muted');this.feedback.setAttribute('role','status');this.dialog.append(this.feedback);
  const foot=el('div','combat-config-heading');this.saveButton=button('Сохранить',()=>{if(this.saving)return;if(this.draft.tokenStates.some(r=>!validTokenStateDraft(r,view.stats||{}))||Object.values(this.draft.costs).some(cost=>Object.values(cost).some(n=>typeof n!=='number'||!Number.isFinite(n)||n<0||n>1e9))){this.toast('Проверьте условия состояний и стоимость ресурсов');return;}if(this.save(this.draft)){this.saving=true;this.body.inert=true;this.saveButton.disabled=true;this.feedback.textContent='Сохранение…';}});foot.append(button('Отмена',()=>{if(!this.saving)this.close();}),this.saveButton);this.dialog.append(foot);if(!this.dialog.open)this.dialog.showModal();
 }
}
