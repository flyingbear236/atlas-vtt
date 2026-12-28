import {tagIcon} from '../rules/tag-icons.js';
import {ActionReferencePanel} from '../actions/action-reference.js';
import {humanTargetName,simpleEffectStatus} from '../rules/ruleset-presentation.js';

// Both the inventory drawer and the character-wide effects tab use the same
// server-provided entries. Never infer an active bonus from the TOML formula.
// Item effects are already present in itemDetails. Compose the character-wide
// list once per immutable snapshot to avoid duplicating them on the wire.
const combinedEffects = new WeakMap();
export function characterEffectsFromSnapshot(snapshot){
 if(!snapshot)return [];
 if(Array.isArray(snapshot.characterEffects)&&!snapshot.timedEffects?.length)return snapshot.characterEffects;
 let effects=combinedEffects.get(snapshot);
 if(effects)return effects;
 effects=(snapshot.timedEffects||[]).map(effect=>({...effect,sourceKind:effect.permanent?'permanent':'timed',state:effect.state||(effect.paused?'conditional':'active')}));
 if(Array.isArray(snapshot.characterEffects))effects.push(...snapshot.characterEffects);
 else{
  for(const item of snapshot.instance?.inventory||[])effects.push(...(snapshot.itemDetails?.[item.id]?.effects||[]));
  effects.push(...(snapshot.directEffects||[]));
 }
 combinedEffects.set(snapshot,effects);
 return effects;
}
export function effectStatus(effect){
 // Older snapshots can have state="active" with a later "Снят" status.
 if(/снят|unique|не складывается/i.test(effect?.status||''))return 'inactive';
 if(['active','conditional','inactive'].includes(effect?.state))return effect.state;
 if(/условие|только для/i.test(effect?.status||''))return 'conditional';
 return 'active';
}
export function effectCounts(effects=[]){
 const counts={active:0,conditional:0,inactive:0};
 for(const effect of effects)counts[effectStatus(effect)]++;
 return counts;
}
export function effectMatches(effect,query='',filter='all'){
 const state=effectStatus(effect);
 if(filter==='active'&&state==='inactive'||filter==='inactive'&&state!=='inactive')return false;
 const needle=query.trim().toLocaleLowerCase();
 if(!needle)return true;
 return [effect.name,effect.id,effect.definitionId,effect.sourceName,effect.sourceId,effect.status,effect.description,effect.mechanic,effect.formula,...(effect.targets||[])].join(' ').toLocaleLowerCase().includes(needle);
}
export function effectKey(effect){return isTimed(effect)?`timed:${effect.id}`:`${effect.sourceKind}:${effect.sourceId}:${effect.id}`;}
// Use the same names that the character sheet already receives. Match the
// longest definition path so derived targets still resolve to their parent.
export function effectTargetName(target,snapshot,detailed=true){
 if(!detailed)return humanTargetName(target,snapshot);
 const raw=String(target||'');
 const path=raw.replace(/^(?:actor|target)\./,'');
 const kind=path.startsWith('stat.')?'stat':path.startsWith('action.')?'action':null;
 if(!kind)return path;
 const definitions=kind==='stat'?snapshot?.statDefinitions:snapshot?.actions;
 if(!definitions)return snapshot?.referenceNames?.[raw]||raw;
 const rest=path.slice(kind.length+1);
 for(let id=rest;id;){
  const name=definitions[id]?.name;
  if(typeof name==='string'&&name.trim()&&name!==id){
   const suffix=rest.slice(id.length).replace(/^\./,'');
   return suffix?`${name} · ${suffix}`:name;
  }
  const lastDot=id.lastIndexOf('.');
  if(lastDot<0)break;
  id=id.slice(0,lastDot);
 }
 return snapshot?.referenceNames?.[raw]||raw;
}
const node=(tag,cls='',value)=>{const el=document.createElement(tag);if(cls)el.className=cls;if(value!==undefined)el.textContent=String(value);return el;};
const effectValue=effect=>effect.value===undefined||effect.value===null?'ƒ':`${Number(effect.value)>0?'+':''}${effect.value}`;
const isTimed=effect=>effect.sourceKind==='timed'||effect.sourceKind==='permanent';
export const effectDefinitionId=effect=>effect.definitionId||effect.id;
export const effectDuration=effect=>effect.deadline||(effect.area?'Пока в области':effect.permanent?'Постоянный':effect.remainingMs<0?'Бессрочно':`Осталось ${Math.ceil(Math.max(0,effect.remainingMs||0)/1000)} с${effect.clock?' по границам боя':''}${effect.frozen?' · пауза':''}`);
export const areaDuration=effect=>!effect.area||!Number.isFinite(effect.areaRemainingMs)?'':effect.areaRemainingMs<0?'Бессрочно':`Осталось ${Math.ceil(Math.max(0,effect.areaRemainingMs)/1000)} с${effect.areaTimePaused?' · пауза':''}`;
export const effectTickLabel=effect=>effect.periodic?(effect.immediate?(effect.area?'При входе в область':'Однократно'):effect.timeDisabled?(effect.area?'При входе в область':'Учёт времени отключён'):effect.frozen?'Таймер приостановлен':effect.clock||(effect.realtime?'За срабатывание':effect.tickAtStart?'В начале хода':'В конце хода')):'';
const impactValue=change=>`${change.negative?'−':'+'}${String(change.delta).replace(/^[-+]/,'')}`;
const effectStatusLabel=(effect,detailed)=>effect.paused?'Ошибка расчёта, таймер приостановлен':detailed?(effect.status||'Активен'):simpleEffectStatus(effect);

export function tokenEffectInspectionLines(effect){
 const lines=[];
 if(effect.description)lines.push(effect.description);
 if(effect.sourceName)lines.push(`Источник: ${effect.sourceName}`);
 if(effect.targets?.length)lines.push(`Меняет: ${effect.targets.join(' · ')}`);
 if(effect.value!=null)lines.push(`Бонус: ${effectValue(effect)}`);
 if(effect.formula)lines.push(`Формула: ${effect.formula}`);
 if(effect.condition)lines.push(`Условие: ${effect.condition}`);
 if(isTimed(effect)){
  lines.push(effectDuration(effect));
  const areaTime=areaDuration(effect);
  if(areaTime)lines.push(`Время жизни области · ${areaTime}`);
  if(effect.realtime&&effect.tickIntervalMs&&!effect.paused&&!effect.areaTimePaused)lines.push(`Срабатывает каждые ${effect.tickIntervalMs/1000} с`);
  else if(effectTickLabel(effect))lines.push(effectTickLabel(effect));
  if(effect.combatTickIntervalMs&&!effect.timeDisabled)lines.push(`Интервал в бою · ${effect.combatTickIntervalMs/1000} с`);
  if(effect.periodic&&!effect.frozen&&!effect.realtime&&!effect.timeDisabled&&effect.tickIntervalMs)lines.push(`Вне боя · каждые ${effect.tickIntervalMs/1000} с`);
  if(effect.nextTick?.length)lines.push(`Следующее срабатывание: ${effect.nextTick.map(change=>`${impactValue(change)} ${change.name}`).join(', ')}`);
  else if(effect.periodic&&!effect.frozen&&!effect.immediate&&!effect.timeDisabled&&!effect.paused&&!effect.areaTimePaused)lines.push('Величина изменения определяется при срабатывании');
  if(effect.retainedOnExit)lines.push('Сохранился после выхода из области');
  else if(effect.area)lines.push(effect.retainOnExit?'Сохраняется после выхода':effect.periodic?'После выхода новые тики прекращаются':'Снимается при выходе');
 }
 if(effect.paused||effectStatus(effect)==='conditional')lines.push(effectStatusLabel(effect,true));
 return lines;
}

export function renderTokenEffectInspection(effects){
 const content=document.createDocumentFragment();
 for(const effect of effects){
  const section=node('section');
  const title=node('strong','effect-choice');title.append(tagIcon(effect),document.createTextNode(effect.name||effect.id));section.append(title);
  for(const line of tokenEffectInspectionLines(effect))section.append(node('p','',line));
  content.append(section);
 }
 return content;
}
const effectValueNode=effect=>{
 const predicted=effect.periodic&&!effect.paused&&effect.nextTick?.length===1?effect.nextTick[0]:null;
 const value=node('b','character-effect-value',predicted?impactValue(predicted):effectValue(effect));
 if(predicted){value.title=`Прогноз: ${predicted.name}`;if(predicted.negative)value.classList.add('is-negative');}
 return value;
};

export function renderEffectCard(effect,onInspect,snapshot,thumbnail,detailed=true){
 const button=node('button','character-effect-card');button.type='button';button.title=`Подробнее об эффекте ${effect.name||effect.id}`;
 const head=node('span','character-effect-card-head');head.append(node('strong','character-effect-name',effect.name||effect.id),effectValueNode(effect));
 const id=node('span','character-effect-id',effectDefinitionId(effect));
 const info=node('span','character-effect-card-meta');info.append(node('span',effectStatus(effect)==='inactive'?'character-effect-status is-inactive':'character-effect-status',effectStatusLabel(effect,detailed)));
 const body=node('span','character-effect-card-body');body.append(head);if(detailed)body.append(id);body.append(info);
 if(effect.description)body.append(node('span','character-effect-description',effect.description));
 if(effect.targets?.length){const target=node('span','character-effect-target');target.title=detailed?effect.targets.join(' · '):'';target.append(node('span','character-effect-field-label',detailed?'Меняет: ':'Влияет на: '),document.createTextNode(effect.targets.map(path=>effectTargetName(path,snapshot,detailed)).join(' · ')));body.append(target);}
 if(detailed&&effect.formula){const formula=node('code','character-effect-formula');formula.append(node('span','character-effect-field-label','Формула: '),document.createTextNode(effect.formula));body.append(formula);}
 if(detailed&&effect.condition)body.append(node('span','character-effect-when',`Условие: ${effect.condition}`));
 button.classList.add(effect.artworkAssetId&&thumbnail?'with-artwork':'with-icon');
 button.append(thumbnail?thumbnail(effect.artworkAssetId):tagIcon(effect),body);
 if(effectStatus(effect)==='inactive')button.classList.add('is-inactive');
 button.onclick=()=>onInspect(effect);return button;
}
export function renderEffectRow(effect,onInspect,snapshot,thumbnail,detailed=true){
 const button=node('button','character-effect-row');button.type='button';button.title=detailed?'Посмотреть источник и формулу эффекта':'Подробнее об эффекте';
 const text=node('span','character-effect-row-info');text.append(node('strong','character-effect-name',effect.name||effectDefinitionId(effect)));
 const source=effect.sourceName||(isTimed(effect)?(effect.permanent?'Постоянный эффект':'Временный эффект'):effect.sourceKind==='character'?'У персонажа':'Предмет');
 text.append(node('span','character-effect-origin',detailed&&effect.sourceKind==='item'&&effect.sourceId?`${source} · ${effect.sourceId}`:source));
 if(effect.targets?.length){
  const targets=node('span','character-effect-target');targets.title=detailed?effect.targets.join(' · '):'';targets.append(node('span','character-effect-field-label',detailed?'Меняет: ':'Влияет на: '),document.createTextNode(effect.targets.map(path=>effectTargetName(path,snapshot,detailed)).join(' · ')));text.append(targets);
 }
 if(effect.tickIntervalMs)text.append(node('span','character-effect-origin',`Интервал: ${effect.tickIntervalMs/1000} с`));
 const tick=effectTickLabel(effect);if(tick)text.append(node('span','character-effect-origin',effect.nextTick?.length===1&&!effect.paused?`${tick} · прогноз`:tick));
 if(effect.periodic&&!effect.frozen&&!effect.paused&&effect.nextTick?.length>1)text.append(node('span','character-effect-origin',`Прогноз: ${effect.nextTick.map(change=>`${impactValue(change)} ${change.name}`).join(', ')}`));
 const end=node('span','character-effect-row-right');end.append(effectValueNode(effect));
 if(isTimed(effect))end.append(node('span','character-effect-status',effectDuration(effect)));
 if(areaDuration(effect))end.append(node('span','character-effect-status',areaDuration(effect)));
 if(!isTimed(effect)||effect.paused||effectStatus(effect)!=='active')end.append(node('span','character-effect-status',effectStatusLabel(effect,detailed)));
 if(thumbnail)button.append(thumbnail(effect.artworkAssetId));
 else if(!effect.artworkAssetId)button.append(tagIcon(effect));
 button.append(text,end);
 if(effectStatus(effect)==='inactive')button.classList.add('is-inactive');
 button.onclick=()=>onInspect(effect);return button;
}

export class EffectReferencePanel extends ActionReferencePanel{
 constructor({openItem,artwork,releaseArtwork,detailed=()=>true,editDefinition=null}){
  super({editDefinition});this.maxWidth=400;this.openItem=openItem;this.artwork=artwork;this.releaseArtwork=releaseArtwork;this.detailed=detailed;this.key='';this.snapshotRevision=-1;this.effect=null;this.artworkKey='';this.artworkSlot=null;
  this.host.setAttribute('aria-label','Инспектор эффекта');this.host.classList.add('character-effect-inspector');
 }
 open(snapshot,effect){
  if(!snapshot?.characterId||!effect)return false;
  this.characterId=snapshot.characterId;this.openId=effect.id;this.key=effectKey(effect);this.snapshotRevision=snapshot.revision;this.effect=effect;
  this.renderEffect(effect,snapshot);this.host.hidden=false;this.position();return true;
 }
 renderEffect(effect,snapshot){
  const detailed=this.detailed();
  const root=node('div','character-effect-reference');
  const header=node('div','character-effect-reference-header'),title=node('div','character-effect-reference-title');
  title.append(node('h3','',effect.name||effect.id));if(detailed)title.append(node('p','character-effect-id',effectDefinitionId(effect)));
  const artKey=JSON.stringify([snapshot.characterId,effectDefinitionId(effect),effect.artworkAssetId,effect.primaryTag,snapshot.permissions?.manage,detailed]);
  if(this.artworkKey!==artKey||!this.artworkSlot){this.artworkKey=artKey;this.artworkSlot=node('div','character-effect-artwork');this.artwork?.(this.artworkSlot,snapshot,effect);}
  const art=this.artworkSlot;if(art.childElementCount){header.classList.add(effect.artworkAssetId?'with-artwork':'with-artwork-placeholder');header.append(art);}header.append(title);root.append(header);
  if(effect.description)root.append(node('p','character-effect-reference-description',effect.description));
  const block=(heading)=>{const wrapper=node('section','character-effect-reference-block');wrapper.append(node('h4','',heading));root.append(wrapper);return wrapper;};
  const line=(parent,label,value)=>{const row=node('div','character-effect-reference-line');row.append(node('span','',label),node('strong','',value));parent.append(row);};
  const state=block('Состояние');
  line(state,'Статус',effectStatusLabel(effect,detailed));
  line(state,'Источник',effect.sourceName||(isTimed(effect)?(effect.permanent?'Постоянный эффект':'Временный эффект'):'У персонажа'));
  if(detailed&&effect.sourceKind==='item')line(state,'Экземпляр',effect.sourceId);
  if(isTimed(effect)){
   if(detailed)line(state,'Экземпляр эффекта',effect.id);
   line(state,'Тип',effect.periodic?'Периодический эффект':effect.permanent?'Постоянный модификатор':'Временный модификатор');
   line(state,'Длительность',effectDuration(effect));
   if(areaDuration(effect))line(state,'Время жизни области',areaDuration(effect));
   if(effect.tickIntervalMs)line(state,'Интервал',`${effect.tickIntervalMs/1000} с`);
   if(effectTickLabel(effect))line(state,'Срабатывание',effectTickLabel(effect));
  }
  if(detailed&&effect.stack)line(state,'Наложение',effect.stack);
  if(detailed&&effect.scope)line(state,'Область действия',effect.scope);
  const targets=effect.targets?.length?block('На что влияет'):null;
  for(const target of effect.targets||[]){
   const name=effectTargetName(target,snapshot,detailed);
   if(!detailed){line(targets,'Влияет на',name);continue;}
   if(name===target){line(targets,'Цель',target);continue;}
   const row=node('div','character-effect-reference-line');
   const value=node('strong','character-effect-reference-target');
   value.append(node('span','',name),node('code','',target));
   row.append(node('span','','Цель'),value);targets.append(row);
  }
  if(effect.periodic&&!effect.frozen&&!effect.paused&&!effect.immediate&&!effect.timeDisabled){
   const forecast=block('Прогноз следующего срабатывания');
   if(effect.nextTick?.length){for(const change of effect.nextTick)line(forecast,change.name,impactValue(change));}
   else forecast.append(node('p','character-effect-reference-note','Значение определяется при срабатывании; изменения может не быть.'));
  }
  const formula=detailed&&(effect.formula||effect.condition||effect.value!==undefined&&effect.value!==null)?block('Формула из рулсета'):null;
  if(detailed&&effect.formula)formula.append(node('code','character-effect-reference-formula',effect.formula));
  if(detailed&&effect.condition)formula.append(node('p','character-effect-reference-condition',`Условие: ${effect.condition}`));
  if(effect.value!==undefined&&effect.value!==null)(formula||state).append(node('p','character-effect-reference-condition',`Бонус источника: ${effectValue(effect)}`));
  if(effect.sourceKind==='item'){
   const open=node('button','subtle character-effect-source-link',`Открыть предмет «${effect.sourceName||effect.sourceId}»`);
   open.type='button';open.onclick=()=>{this.close();this.openItem(effect.sourceId);};root.append(open);
  }
  if(detailed&&!isTimed(effect))root.append(node('p','character-effect-reference-note','Результаты применения и пропуска при выполнении действий доступны в журнале трассировки.'));
  if(this.editDefinition&&snapshot.permissions?.manage&&detailed){const edit=node('button','subtle','Редактировать эффект в рулсете');edit.type='button';edit.onclick=()=>this.editDefinition(effectDefinitionId(effect));root.prepend(edit);}
  this.card.replaceChildren(root);
 }
 refresh(snapshot){
  if(this.host.hidden)return;
  if(!snapshot||snapshot.characterId!==this.characterId){this.close();return;}
  const effect=characterEffectsFromSnapshot(snapshot).find(entry=>effectKey(entry)===this.key);
  if(!effect){this.close();return;}
  if((this.effect!==effect&&JSON.stringify(this.effect)!==JSON.stringify(effect))||(this.snapshotRevision!==snapshot.revision&&!isTimed(effect))){const scroll=this.card.scrollTop;this.renderEffect(effect,snapshot);this.card.scrollTop=scroll;}
  this.effect=effect;this.snapshotRevision=snapshot.revision;
  this.position();
 }
 close(){this.releaseArtwork?.();super.close();this.key='';this.effect=null;this.artworkKey='';this.artworkSlot=null;}
}
