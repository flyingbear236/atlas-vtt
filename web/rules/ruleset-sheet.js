import {renderReactionCard,preparationRequirement} from '../actions/reaction-card.js';
import {knownActionFormula,shortActionFormula} from '../actions/action-groups.js';
import {areaColor} from './tag-icons.js';
import {diag,journal} from '../diagnostics/diagnostic-journal.js';
import {formatMovement} from '../combat/combat-movement.js';
// Player View is a playable projection of the confirmed active token.
// A pending switch must not send commands for the previous actor.
export function previewActionAllowed(state,actorTokenId,previewSwitchPending=false,pendingActiveSwitch=false){
  if(previewSwitchPending)return false;
  return !state?.playerPreview||(!pendingActiveSwitch&&!!state.activeTokenId&&actorTokenId===state.activeTokenId);
}

export function displayRulesetValue(value){
  if(typeof value==='boolean')return value?'Да':'Нет';
  return typeof value==='object'&&value!==null?JSON.stringify(value):String(value??'');
}

export function appendStatFields(card,fields,description,baseInput){
  if(!fields)return;
  if(description)card.title=description;
  const list=document.createElement('dl');
  list.className='ruleset-stat-fields';
  const add=(label,value)=>{
    const name=document.createElement('dt'),shown=document.createElement('dd');
    name.textContent=label;
    if(value instanceof HTMLElement)shown.append(value);
    else shown.textContent=displayRulesetValue(value);
    list.append(name,shown);
  };
  add('Базовое',baseInput||fields.base);
  for(const field of fields.derived||[])add(field.name,field.value);
  card.append(list);
}

// A conservative local preflight: unknown information is left to actionExecute.
// StatValues may contain exact rational strings (e.g. "10/7").
function nonnegativeNumber(value){
  if(typeof value==='string'){
    const fraction=/^(\d+)\/(\d+)$/.exec(value);
    if(fraction)value=Number(fraction[1])/Number(fraction[2]);
    else if(/^(?:\d+(?:\.\d+)?)(?:e[+-]?\d+)?$/i.test(value))value=Number(value);
    else return null;
  }
  return typeof value==='number'&&Number.isFinite(value)&&value>=0&&value<=Number.MAX_SAFE_INTEGER?value:null;
}

function localTurnError(initiative,characterId,tokenFor,completeInitiative){
  const active=initiative.active?tokenFor(initiative.active):null;
  if(active?.characterInstanceId===characterId)return '';
  // Player locators intentionally omit character IDs, and a hidden active token
  // may not be projected at all. Never infer absence from incomplete data.
  const knownOther=!!active?.characterInstanceId;
  if(completeInitiative&&Array.isArray(initiative.entries)){
    const entries=initiative.entries.map(entry=>tokenFor(entry.tokenId));
    if(entries.every(Boolean)&&!entries.some(token=>token.characterInstanceId===characterId))return 'Персонаж не участвует в бою';
    if(!initiative.active||active)return 'Платное действие доступно только в свой ход';
  }
  return knownOther?'Платное действие доступно только в свой ход':'';
}

// Unknown metadata is not evidence that an action is unaffordable. The
// server uses the same scope filtering before selecting an alternative.
export function activeActionCostOptions(snapshot,fields,initiative){
  if(fields?.cost==null)return [];
  if(typeof initiative?.inCombat!=='boolean')return null;
  const options=Array.isArray(fields.cost)?fields.cost:[fields.cost],active=[];
  for(const option of options){
    if(!option||typeof option!=='object'||Array.isArray(option))return null;
    const entries=[];
    for(const [stat,raw] of Object.entries(option)){
      const d=snapshot.statDefinitions?.[stat];
      if(!fields.cost_scope&&!d)return null;
      const scope=fields.cost_scope||d?.costScope||(d?.budget||d?.movement?'combat':'always');
      if(!['always','combat','outside_combat'].includes(scope))return null;
      if(scope==='always'||scope==='combat'&&initiative.inCombat||scope==='outside_combat'&&!initiative.inCombat)entries.push([stat,raw]);
    }
    if(entries.length)active.push(Object.fromEntries(entries));
  }
  return active;
}

// Preserve the original receipt for replay and diagnostics. Older servers and
// GM projections include the operation and sometimes the internal stat ID.
const insufficientBudget='Недостаточно ресурсов для действия';
export function actionFeedback(message){
  if(typeof message!=='string'||!message)return message;
  if(/^context:/i.test(message)){
    message=message.replace(/^(?:context:\s*)+/i,'');
    if(/^(Цель недоступна|target token is unavailable|selected character is unavailable|selected object is unavailable)$/i.test(message))return 'Выбранная цель недоступна. Выберите цель заново.';
    if(/^actor (token )?is unavailable/.test(message))return 'Выберите персонажа на текущей сцене.';
    if(message==='scene is unavailable')return 'Сцена недоступна.';
    if(message==='action requires an item source')return 'Выберите предмет для этого действия.';
    if(message==='point target requires map coordinates')return 'Выберите точку на карте.';
    if(message==='selected target has the wrong instance type')return 'Для этого действия нужна цель другого типа.';
    if(!message||(/^[a-z]/i.test(message)&&!/^cost:/i.test(message)))return 'Не удалось выполнить действие. Проверьте персонажа и выбранную цель.';
  }
  if(message==='action rejected')return 'Действие недоступно. Проверьте условия и выбранную цель.';
  const reason=message.replace(/^cost:\s*/i,'');
  if(/^недостаточно ресурсов для действия$/i.test(reason))return 'Действие недоступно. Не хватает ресурса для выполнения.';
  if(/^ресурс действия недоступен(?:\s*:.*)?$/i.test(reason))return 'У персонажа нет нужного ресурса для этого действия.';
  if(reason!==message){
    if(/^(платное действие|персонаж |выбранный способ)/i.test(reason))return reason[0].toUpperCase()+reason.slice(1);
    return 'Не удалось рассчитать стоимость действия.';
  }
  return message;
}

export function localActionBudgetError(snapshot,fields,initiative,tokenFor,completeInitiative=false){
  const options=activeActionCostOptions(snapshot,fields,initiative);
  return paymentError(snapshot,options,initiative,tokenFor,completeInitiative,fields?.off_turn===true);
}

// A scoped price can change after choosing a spatial target. Preparation
// pays a separate price and may allow a reaction without reserving execution.
export function actionStartBlocked(snapshot,options,{dynamicSpatial,onlyReaction,mode,initiative}={}){
  if(mode?.requirement)return !(dynamicSpatial&&!onlyReaction&&mode.requirementUsesStats);
  if(dynamicSpatial||onlyReaction)return false;
  if(mode){
    const quote=initiative?.inCombat===true?mode.combat:initiative?.inCombat===false?mode.outsideCombat:null;
    return quote?.available===false;
  }
  return paymentError(snapshot,options)===insufficientBudget;
}

function paymentError(snapshot,options,initiative,tokenFor,completeInitiative,offTurn){
  if(!options?.length)return '';
  const effective=snapshot.effective;
  if(!effective?.resources||!effective.statValues||!options.length)return '';
  for(const option of options){
    if(!option||typeof option!=='object'||Array.isArray(option)||!Object.keys(option).length)return '';
    let paid=false,unaffordable=false,unknown=false;
    for(const [stat,raw] of Object.entries(option)){
      // Formula costs are deliberately not evaluated on the client.
      if(typeof raw!=='number'){unknown=true;continue;}
      const base=nonnegativeNumber(raw),mult=nonnegativeNumber(effective.statValues[`stat.${stat}.cost_multiplier`]??1);
      if(base===null||mult===null){unknown=true;continue;}
      const cost=base*mult;
      if(!Number.isFinite(cost)||cost>Number.MAX_SAFE_INTEGER){unknown=true;continue;}
      if(cost===0)continue;
      paid=true;
      const resource=effective.resources[stat];
      const current=nonnegativeNumber(resource?.current?.value),maximum=nonnegativeNumber(resource?.initial?.value);
      if(current===null||maximum===null){unknown=true;continue;}
      // For an integer resource, ceil(cost) <= available is equivalent to
      // cost <= available. Allow borderline float comparisons on the server.
      const available=Math.min(current,maximum),tolerance=Number.EPSILON*8*Math.max(cost,available);
      if(cost-available>tolerance)unaffordable=true;
      else if(cost>available||options.length>1&&Math.abs(cost-available)<=tolerance&&!(Number.isSafeInteger(base)&&Number.isSafeInteger(mult)&&Number.isSafeInteger(available)))unknown=true;
    }
    if(unaffordable)continue;
    if(unknown)return '';
    if(!paid)return '';
    return initiative?.inCombat&&!offTurn?localTurnError(initiative,snapshot.characterId,tokenFor,completeInitiative):'';
  }
  return insufficientBudget;
}

export function selectableActionModes(preview){
  return preview?.modes?.filter(mode=>mode.applicable!==false)||[];
}

// Use the resource's public name and current value, never a private stat ID.
function shortage(snapshot,costs){
 for(const {statId,amount} of costs||[]){
  const name=snapshot.statDefinitions?.[statId]?.name,resource=snapshot.effective?.resources?.[statId];
  const need=nonnegativeNumber(amount),current=nonnegativeNumber(resource?.current?.value),max=nonnegativeNumber(resource?.initial?.value);
  if(!name||need===null||current===null||max===null)continue;
  const have=Math.min(current,max);
  if(need-have>Number.EPSILON*8*Math.max(need,have)){
   return name+' · нужно '+formatActionCost(need)+', доступно '+formatActionCost(have);
  }
 }
 return '';
}

export function fixedPriceReason(snapshot,options,initiative,tokenFor,complete,offTurn){
 const reason=paymentError(snapshot,options,initiative,tokenFor,complete,offTurn);
 if(reason!==insufficientBudget)return reason;
 if(options.length===1){
  const costs=Object.entries(options[0]).map(([statId,base])=>{
   const multiplier=nonnegativeNumber(snapshot.effective.statValues['stat.'+statId+'.cost_multiplier']??1);
   const value=typeof base==='number'&&multiplier!==null?base*multiplier:NaN;
   return {statId,amount:snapshot.statDefinitions?.[statId]?.type==='integer'?Math.ceil(value):value};
  });
  return shortage(snapshot,costs)||insufficientBudget;
 }
 return 'Не хватает ресурсов ни для одного варианта оплаты';
}

export function modeStartReason(snapshot,mode,initiative,dynamicSpatial,tokenFor,complete,offTurn){
 const quote=initiative?.inCombat===true?mode.combat:initiative?.inCombat===false?mode.outsideCombat:null;
 if(mode.applicable===false)return 'Условия действия не выполнены';
 if(mode.requirement)return actionStartBlocked(snapshot,null,{mode,dynamicSpatial})?mode.requirement:'';
 if(quote?.available===false){
  const missing=shortage(snapshot,quote.costs);
  if(missing)return missing;
  if(!dynamicSpatial)return actionFeedback(quote.reason)||insufficientBudget;
 }
 if(initiative?.inCombat&&!offTurn&&quote?.costs?.some(c=>nonnegativeNumber(c.amount)>0))
  return localTurnError(initiative,snapshot.characterId,tokenFor,complete);
 return '';
}

// One usable radius is enough. Never combine a cheap radius with a different
// radius whose requirements pass, or charge a non-reserved reaction up front.
export function preparationBlock(snapshot,quotes,mode,reserve){
 if(mode?.requirement)return mode.requirement;
 if(!quotes?.length)return '';
 const reasons=[];
 for(const q of quotes){
  const sample=preparationMode(q,mode?.id);
  if(mode&&(!sample||sample.applicable===false))continue;
  if(preparationQuoteAvailable(q,mode?.id,reserve))return '';
  reasons.push(sample?.requirement||(q.preparation?.available===false?
   shortage(snapshot,q.preparation.costs)||'Недостаточно ресурсов для подготовки':
   'Не хватает ресурсов для резерва'));
 }
 return reasons.length&&reasons.every(r=>r===reasons[0])?reasons[0]:'Нет доступного радиуса подготовки';
}

// Presentation only: item consequences are not an extra payment. Keep OR
// alternatives separate and never claim that a conditional write is a fixed cost.
const costNumberFormat=new Intl.NumberFormat('ru-RU',{maximumFractionDigits:6,useGrouping:false});
export function formatActionCost(value){
 const n=nonnegativeNumber(value);
 if(n===null)return String(value??'');
 const text=costNumberFormat.format(n);
 return Number(text.replace(',','.'))===n?text:`≈${text}`;
}
export function actionCostPresentation({mode,preview,snapshot,initiative,options,declaredCost,showFree=false,movementSettings}){
 const stock=snapshot?.itemDetails?.[preview?.sourceId]?.resources||[];
 const item=(preview?.itemSpends||[]).map(spend=>{
  const amount=nonnegativeNumber(spend.amount);
  const matches=amount!==null&&!spend.conditional?stock.filter(r=>r.name===spend.name):[];
  const have=matches.length===1?nonnegativeNumber(matches[0].value):null;
  return {text:spend.amount==null?`${spend.name}: возможно изменение`:`${spend.name} ${spend.conditional?'возможно −':'−'}${formatActionCost(spend.amount)}`,
   conditional:!!spend.conditional,insufficient:have!==null&&amount>have};
 });
 if(mode?.requirement)return {groups:item.length?[item]:[],reason:mode.requirement};
 const stat=(id,amount,base=false)=>{
  const n=nonnegativeNumber(amount),resource=snapshot.effective?.resources?.[id];
  const current=nonnegativeNumber(resource?.current?.value),maximum=nonnegativeNumber(resource?.initial?.value);
  const mult=base?nonnegativeNumber(snapshot.effective?.statValues?.['stat.'+id+'.cost_multiplier']??1):1;
  const need=n===null||mult===null?null:n*mult;
  const insufficient=need!==null&&current!==null&&maximum!==null&&need-Math.min(current,maximum)>Number.EPSILON*8*Math.max(need,Math.min(current,maximum));
  const definition=snapshot.statDefinitions?.[id];
  const price=n===null?'по формуле':`−${definition?.movement?formatMovement(n,movementSettings):formatActionCost(amount)}`;
  return {text:`${definition?.name||id} ${price}${base?' (баз.)':''}`,insufficient};
 };
 let groups=[],reason='';
 if(mode){
  const quote=initiative?.inCombat===true?mode.combat:initiative?.inCombat===false?mode.outsideCombat:undefined;
  const costs=(quote?.costs||[]).filter(cost=>nonnegativeNumber(cost.amount)!==0).map(cost=>stat(cost.statId,cost.amount));
  if(!quote?.costKnown)costs.push({text:'Стоимость при выполнении',conditional:true});
  groups=[[...costs,...item]];if(showFree&&!groups[0].length)groups[0].push({text:'Без затрат'});reason=actionFeedback(mode.reason||quote?.reason||'');
 }else if(options?.length){
  groups=options.map(option=>{const group=[...Object.entries(option).filter(([,v])=>nonnegativeNumber(v)!==0).map(([id,v])=>stat(id,v,true)),...item];return group.length||options.length===1?group:[{text:'Без затрат'}];});
 }else{
  groups=[[...(options===null&&declaredCost!=null?[{text:'Стоимость при выполнении',conditional:true}]:[]),...item]];
 }
 return {groups:groups.filter(group=>group.length),reason};
}

// Only resolve literal distances and single already-projected source/stat
// references. Complex formulas are neither evaluated nor guessed.
function previewDistance(spec,snapshot,sourceId){
  const formula=spec?.formula;
  if(typeof formula!=='string')return null;
  const expression=formula.trim();
  let value;
  if(expression.startsWith('source.')){
    const path=expression.slice(7).split('.');
    value=snapshot.itemDetails?.[sourceId]?.fields?.find(field=>field.path.length===path.length&&field.path.every((part,i)=>part===path[i]))?.value;
  }else if(expression.startsWith('stat.'))value=snapshot.effective?.statValues?.[expression];
  else value=expression;
  // Do not interpret arbitrary expressions as a numeric literal.
  if(typeof value==='string'&&!/^(?:\d+(?:\.\d+)?(?:e[+-]?\d+)?|\d+\/\d+)$/i.test(value))return null;
  const n=nonnegativeNumber(value),unit={m:1,cm:.01,ft:.3048}[spec.unit];
  return n>0&&unit>0&&Number.isFinite(n*unit)?n*unit:null;
}

export function localActionTargeting(snapshot,fields,sourceId,selector,scene){
  const area=fields.steps?.find(step=>step.kind==='call'&&step.area)?.area??fields.area??fields.outcomes?.find(o=>o.area)?.area??fields.steps?.find(step=>step.area)?.area;
  return {spatial:!!fields.movement||selector==='select(point)'||selector==='select(door)'||fields.range!=null||fields.spatial===true||!!fields.spatial_category||!!fields.target_neighbor||!!(scene&&['select(character)','select(object)'].includes(selector)&&(scene.fieldOfViewEnabled||fields.spatial!==false&&scene.spatialActionsEnabled)),
    ...(scene?{policy:fields}:{}),
    ...(fields.movement?{movement:fields.movement}:{}),
    rangeMeters:previewDistance(fields.range,snapshot,sourceId),
    radiusMeters:previewDistance(area?.radius,snapshot,sourceId),
    ...(area?.shape?{areaForm:{shape:area.shape,angleDeg:area.angle_deg,widthMeters:area.width_m,category:area.category,ignoreObstacles:area.ignore_obstacles}}:{}),
    areaColor:areaColor(area?.color)};
}

// A reaction sector is centered on the actor's confirmed pose and facing.
// A map point selects distance only; it is never an attack target.
export function preparationRadius(origin,point,metersPerUnit,maximum,minimum=maximum){
 if(!(Number.isFinite(maximum)&&maximum>0&&Number.isFinite(metersPerUnit)&&metersPerUnit>0))return null;
 if(!(Number.isFinite(minimum)&&minimum>0&&minimum<=maximum))return null;
 if(!point)return maximum;
 if(point.floorId!==origin.floorId||![origin.x,origin.y,point.x,point.y].every(Number.isFinite))return null;
 return Math.max(minimum,Math.min(maximum,Math.hypot(point.x-origin.x,point.y-origin.y)*metersPerUnit));
}

// The map and submission snap to the same server-calculated option. No
// interpolation of nonlinear formulas and no client expression interpreter.
export function preparationQuoteForRadius(quotes,radius){
 if(radius===null||!quotes?.length)return null;
 return quotes.reduce((best,q)=>Math.abs(q.radius-radius)<Math.abs(best.radius-radius)?q:best);
}
export function selectedPreparationRadius(p,point){
 const raw=preparationRadius(p.origin,point,p.metersPerUnit,p.maximum,p.minimum);
 return raw===null?null:preparationQuoteForRadius(p.quotes,raw)?.radius??raw;
}
// A preparation may be allowed at only some radii. Keep it selectable
// until every applicable sample reports a failed requirement.
export function preparationModesFor(preview){
 const quotes=preview?.reactionQuotes;
 if(!quotes?.length)return selectableActionModes(preview);
 const modes=[];
 for(const mode of preview.modes||[]){
  const samples=quotes.map(q=>q.modes?.find(m=>m.id===mode.id)).filter(m=>m&&m.applicable!==false);
  if(!samples.length)continue;
  modes.push({...mode,requirement:preparationRequirement(samples)});
 }
 return modes;
}

function preparationMode(quote,modeID){
 return modeID?quote?.modes?.find(m=>m.id===modeID):quote?.modes?.length===1?quote.modes[0]:null;
}
export function preparationQuoteAvailable(quote,modeID,reserve=false){
 if(!quote)return true;
 const mode=preparationMode(quote,modeID);
 return quote.preparation?.available!==false&&mode?.applicable!==false&&!mode?.requirement&&(!reserve||(mode?.reserveAvailable??quote.reserveAvailable)!==false);
}
export function preparationQuoteText(quote,modeID,statDefinitions={},executionOverride){
 if(!quote)return '';
 const price=q=>!q?.costKnown?'уточняется':q.costs?.length?q.costs.map(c=>`${statDefinitions[c.statId]?.name||c.statId} −${formatActionCost(c.amount)}`).join(', '):'без затрат';
 const mode=preparationMode(quote,modeID),execution=mode?.combat||quote.execution;
 const text=p=>{const known=knownActionFormula(p);return known?`${known.partial?'≈ ':''}${known.text}`:shortActionFormula(p)||'при выполнении';};
 const result=quote.result||{},named=result.named||[];
 const parts=[`Подготовка: ${price(quote.preparation)}`,`Реакция: ${mode?.applicable===false?'способ недоступен':mode?.requirement|| (executionOverride??price(execution))}`];
 if(result.itemSpends?.length)parts.push(...result.itemSpends.map(s=>`${s.name}: ${s.amount==null?'возможно изменение':`${s.conditional?'возможно ':''}−${formatActionCost(s.amount)}`}`));
 if(named.length)parts.push(...named.map(p=>`${p.label}: ${text(p)}`));
 else if(result.parts?.length||result.notes?.length)parts.push(`Проверка: ${text(result)}`);
 if(result.phases?.length)parts.push(...result.phases.filter(p=>p.kind==='roll').map(p=>`${p.name||'Бросок'}: ${text(p)}`));
 if(quote.preparation?.available===false)parts.push('Недостаточно ресурсов для подготовки');
 return parts.join(' · ');
}

// Only restricted choices need a server list. Selection never reserves a cost.
export class ActionTargetPicker {
  constructor(execute,onError=()=>{}){
    this.execute=execute;this.onError=onError;this.request=null;this.onChange=null;this.onPreparationChange=null;
    this.spatial=false;this.rangeMeters=null;this.radiusMeters=null;this.areaColor='';
    this.banner=document.createElement('section');
    this.banner.className='character-action-target-prompt';this.banner.hidden=true;
    this.banner.setAttribute('role','status');
    this.title=document.createElement('strong');this.title.textContent='Выберите цель';
    this.status=document.createElement('small');
    this.preparationCard=document.createElement('span');this.preparationCard.className='reaction-card-summary reaction-target-preview';this.preparationCard.hidden=true;
    this.maximumButton=document.createElement('button');this.maximumButton.type='button';this.maximumButton.hidden=true;
    this.maximumButton.textContent='Подготовить весь сектор';this.maximumButton.onclick=()=>this.confirmPreparation();
    this.banner.append(this.title,this.preparationCard,this.status,this.maximumButton);
    (document.getElementById('stage')||document.body).append(this.banner);
  }

  open(sceneId,action,selector="select(character)",targeting={}){
    this.close('replaced');
    this.selector=selector;this.request={sceneId,action,submit:targeting.submit,admission:targeting.admission,movement:targeting.movement};
    this.request.rangeChecked=!!targeting.rangeChecked;
    if(targeting.areaTargets)this.request.areaTargets=new Map(targeting.areaTargets.map(t=>[t.tokenId,t.characterId]));
    this.request.onAdmissions=targeting.onAdmissions;
    this.title.hidden=false;this.title.textContent=targeting.modeName?`Выберите цель · ${targeting.modeName}`:'Выберите цель';
    this.policy=targeting.policy||{};this.spatial=!!targeting.spatial||selector==='select(point)'||selector==='select(door)';this.required=this.spatial||!!targeting.required||selector==='select(object)'&&!!targeting.admission;this.rangeMeters=targeting.rangeMeters??null;this.radiusMeters=targeting.radiusMeters??null;this.areaColor=areaColor(targeting.areaColor);
    this.status.textContent=selector==='select(point)'?'Выберите точку на карте. Esc — отмена.':this.required?'Выберите цель. Esc — отмена.':selector==='select(object)'?'Кликните по объекту на карте. Пустое место — без цели, Esc — отмена.':'Кликните по персонажу-цели или по карте, если не хотите выбирать цель. Esc — отмена.';
    this.areaForm=targeting.areaForm||(this.radiusMeters?{}:null);
    this.banner.className=['cone','line','square'].includes(this.areaForm?.shape)?'character-action-target-prompt area-aim':'character-action-target-prompt';
    if(selector==='select(object)'&&targeting.admission)this.banner.className+=' object-aim';
    this.request.modeName=targeting.modeName;
    if(selector==='select(point)'&&this.areaForm)this.areaAimHint();
    if(this.request.areaTargets)this.admissionHint('Выберите ещё не затронутую цель из исходной области.');
    if(targeting.movement&&selector==='select(point)')this.chooseMovementDestination(action);
    else if(targeting.movement)this.admissionHint('Выберите цель.');
    if(targeting.preparation){
      this.request.preparation={...targeting.preparation,selectedRadius:undefined};
      this.title.textContent=targeting.preparation.name||(targeting.preparation.minimum===targeting.preparation.maximum?'Подтвердите область подготовки':'Выберите радиус подготовки');this.maximumButton.hidden=true;this.title.hidden=!!targeting.preparation.rule;
      this.updatePreparation(null);
    }
    this.banner.hidden=false;this.onChange?.();
    return true;
  }

  updateAdmissions(message,tokens){
    const request=this.request;
    if(!request?.admission||message.sceneId!==request.sceneId||message.seq!==request.admission||request.allowed&&!request.pending)return false;
    if(message.error){
      this.close('rejected');
      this.onError(actionFeedback(message.error));
      return true;
    }
    if(this.selector==='select(point)'){
      request.admission=null;
      this.radiusMeters=message.radiusMeters??this.radiusMeters;
      this.rangeMeters=message.rangeMeters??this.rangeMeters;
      this.areaColor=message.areaColor?areaColor(message.areaColor):this.areaColor;
      if(this.areaForm){
        this.areaForm={...this.areaForm,...message.areaForm};
        this.areaAimHint();
      }
      this.onChange?.();
      return true;
    }
    const pending=request.pending;
    request.pending=null;
    if(request.allowed){
      const {tokenId,targetId}=pending;
      if(tokens?.[tokenId]?.characterInstanceId!==targetId){
        this.admissionHint('Выберите доступную цель.');
        return true;
      }
      if(message.targets?.some(t=>t.tokenId===tokenId&&t.characterId===targetId))return this.submitTarget(targetId,tokenId);
      request.allowed.delete(tokenId);
      this.rejected(message.effectBlocked?.includes(tokenId));
      this.onChange?.(true);
      return true;
    }
    request.allowed=new Map();
    request.recheck=request.onAdmissions?.();
    request.effectBlocked=message.effectBlocked;
    for(const t of message.targets||[])request.allowed.set(t.elementId||t.tokenId||t.characterId,request.recheck?.capture(t.tokenId,t.characterId)??t);
    if(this.selector==='select(object)'){
      if(pending)return this.choose(pending.targetId);
      this.admissionHint(request.allowed.size?'Выберите доступный объект на карте.':'В зоне видимости нет подходящих объектов.');
      this.onChange?.(true);
      return true;
    }
    if(pending&&(!tokens||tokens[pending.tokenId]?.characterInstanceId===pending.targetId)){
      this.choose(pending.targetId,pending.tokenId);
      if(this.request!==request)return true;
    }else{
      this.admissionHint(request.allowed.size?'Выберите доступную цель.':request.recheck?'Сейчас доступных целей нет. Можно проверить цель кликом.':'Доступных целей нет.');
    }
    this.onChange?.(true);
    return true;
  }

  admissionHint(message){
    const movement=this.request?.movement;
    this.status.textContent=message+(movement&&movement.kind!=='place'?' '+this.movementPrice(movement):this.required?'':' Пустое место — без цели.')+' Esc — отмена.';
  }

  movementPrice(movement){
    if(movement.payer==='actor')return 'Дистанция расходует перемещение исполнителя.';
    if(movement.payer==='target')return 'Дистанция расходует перемещение цели.';
    return 'Дистанция не расходует ресурс перемещения.';
  }

  chooseMovementDestination(action){
    const {movement}=this.request;
    this.request.action=action;
    this.request.admission=undefined;
    this.selector='select(point)';
    this.rangeMeters=movement.kind==='place'&&action.targetTokenId?movement.distance_m:Math.min(this.rangeMeters??Infinity,movement.distance_m??Infinity);
    this.title.textContent='Выберите место назначения';
    this.status.textContent=this.movementPrice(movement)+(movement.kind==='place'?' Клик — перенести.':' Клик — пройти.')+' Esc — отмена.';
    if(movement.area){
      this.title.textContent=(movement.controller||'Персонаж')+' · '+(movement.kind==='place'?'Перенос без пути':'Перемещение области');
      this.status.textContent='Выберите новый центр в пределах '+movement.distanceLabel+'. При проверке дождитесь ответа. Esc — отмена.';
    }
    this.onChange?.();
    return true;
  }

  acceptsTarget(targetId,tokenId=''){
    const request=this.request;
    if(request?.areaTargets)return !!targetId&&request.areaTargets.get(tokenId)===targetId;
    if(this.selector==='select(object)'&&request?.admission)return !!request.allowed?.has(targetId);
    return !request?.admission||request.allowed?.get(this.spatial?tokenId:targetId)?.characterId===targetId;
  }

  admissionChanged(tokenId){
    const request=this.request;
    return request.allowed&&request.recheck?.changed(tokenId,request.allowed.get(tokenId));
  }

  submit(action){
    const send=this.request.submit||this.execute;
    if(send(this.request.sceneId,action))this.close('submitted');
    else{this.close('send_failed');this.onError('Действие недоступно');}
    return true;
  }

  rejected(effect){
    if(this.selector==='select(object)'){
      this.admissionHint('Действие недоступно для этого объекта. Проверьте дальность и выберите подходящий объект.');
      return true;
    }
    this.admissionHint(effect?'Цель недоступна из-за эффекта на вашем персонаже. Выберите другую.':this.request.recheck||this.request.allowed.size?'Цель недоступна. Выберите другую.':'Доступных целей нет.');
    return true;
  }

  // A click on empty map space executes with the optional target omitted.
  choose(targetId='',tokenId=''){
    if(!this.request||this.selector==='select(point)')return false;
    // Keep only the last click for this opening of the picker.
    const request=this.request;
    if(request.admission)request.pending=null;
    if(!targetId){
      if(this.required){this.status.textContent='Выберите доступную цель.';return true;}
      return this.submit({...this.request.action});
    }
    if(request.admission&&!request.allowed){
      request.pending={targetId,tokenId};
      this.admissionHint('Проверяем допустимые цели.');
      return true;
    }
    const accepted=this.acceptsTarget(targetId,tokenId);
    if(!accepted&&request.areaTargets){
      this.admissionHint('Эта цель вне исходного списка или уже выбрана. Выберите другую.');
      return true;
    }
    if(request.recheck&&tokenId&&(!accepted||this.admissionChanged(tokenId))){
      const seq=request.recheck.send(tokenId);
      if(!seq){this.close('send_failed');this.onError('Действие недоступно');return true;}
      request.pending={targetId,tokenId};
      request.admission=seq;
      this.admissionHint('Проверяем цель.');
      return true;
    }
    if(!accepted)return this.rejected(request.effectBlocked?.includes(this.spatial?tokenId:targetId));
    return this.submitTarget(targetId,tokenId);
  }

  submitTarget(targetId,tokenId){
    const action={...this.request.action,target:this.selector==='select(object)'?{elementId:targetId}:{characterId:targetId}};
    if((this.spatial||this.request.areaTargets)&&this.selector==='select(character)'&&tokenId)action.targetTokenId=tokenId;
    if(this.request.movement?.kind==='place')return this.chooseMovementDestination(action);
    return this.submit(action);
  }

  chooseDoor(door){if(!this.request||this.selector!=='select(door)')return false;if(!door){this.status.textContent='Выберите дверь.';return true;}return this.submit({...this.request.action,target:{doorId:door.id,floorId:door.floorId}});}

  areaAimHint(){
    const shape=this.areaForm?.shape,mode=this.request.modeName;
    const title={cone:'Направление конуса',line:'Направление линии',square:'Центр квадрата'}[shape]||'Центр круга';
    const aim=shape==='cone'||shape==='line',size=shape==='square'?'Половина стороны':aim?'Длина':'Радиус';
    const meters=this.radiusMeters?.toLocaleString('ru-RU',{maximumFractionDigits:3});
    const walls=this.areaForm.category&&!this.areaForm.ignoreObstacles?' Преграды учитываются при подтверждении.':'';
    this.title.textContent=mode?`${title} · ${mode}`:title;
    this.status.textContent=this.request.admission&&!meters?'Рассчитываем размер области. Esc — отмена.':`${aim?'Наведите от токена, кликните для подтверждения.':'Выберите точку на карте.'}${meters?` ${size} ${meters} м.`:''}${walls} Esc — отмена.`;
  }

  choosePoint(point){if(!this.request||this.selector!=='select(point)')return false;if(this.request.preparation)return this.confirmPreparation(point);if(this.areaForm&&this.request.admission&&this.radiusMeters==null)return true;return this.submit({...this.request.action,point});}

  updatePreparation(point){
    const p=this.request?.preparation;if(!p)return null;
    const radius=selectedPreparationRadius(p,point);
    if(p.selectedRadius===radius)return radius;
    p.selectedRadius=radius;
    const quote=preparationQuoteForRadius(p.quotes,radius);
    const details=p.rule?'':preparationQuoteText(quote,this.request.action.modeId,p.statDefinitions,p.executionOverride);
    if(p.rule){
      this.preparationCard.hidden=false;
      renderReactionCard(this.preparationCard,{name:p.name,rule:p.rule,quotes:p.quotes,modeID:this.request.action.modeId,statDefinitions:p.statDefinitions,radius,scale:p.scale??p.maximum,executionOverride:p.executionOverride});
    }
    this.maximumButton.disabled=!preparationQuoteAvailable(preparationQuoteForRadius(p.quotes,p.maximum),this.request.action.modeId,p.reserve);
    const prepareLabel=p.rule?.end_turn?'Клик / Enter — подготовить и завершить ход':'Клик / Enter — подготовить';
    const blocked=preparationMode(quote,this.request.action.modeId)?.requirement||'Подготовка недоступна';
    this.status.textContent=radius===null?'Выберите точку на этаже персонажа.':p.rule?`${preparationQuoteAvailable(quote,this.request.action.modeId,p.reserve)?prepareLabel:blocked} · Esc — отмена`:`Радиус ${formatActionCost(radius)} м из ${formatActionCost(p.maximum)} м${p.minimum<p.maximum?` (мин. ${formatActionCost(p.minimum)} м)`:" · фиксированный"} · ${p.angle}°. ${details?details+' · ':''}${preparationQuoteAvailable(quote,this.request.action.modeId,p.reserve)?'Клик — подготовить':blocked}, Esc — отмена.`;
    this.onPreparationChange?.(this.request.action);
    return radius;
  }
  confirmPreparation(point=null){
    if(!this.request?.preparation)return false;
    const radius=point?this.updatePreparation(point):this.request.preparation.selectedRadius;
    if(!Number.isFinite(radius))return false;
    const p=this.request.preparation;
    if(!preparationQuoteAvailable(preparationQuoteForRadius(p.quotes,radius),this.request.action.modeId,p.reserve))return false;
    return this.submit({...this.request.action,radius});
  }

  close(reason='cancelled'){const preparationAction=this.request?.preparation?this.request.action:null;if(this.request&&journal.enabled('debug','action'))diag('debug','action.target_selection_finished',{scene:this.request.sceneId,outcome:reason});this.request=null;this.spatial=false;this.rangeMeters=null;this.radiusMeters=null;this.areaForm=null;this.areaColor='';this.maximumButton.hidden=true;this.preparationCard.hidden=true;if(preparationAction)this.preparationCard.replaceChildren();this.banner.hidden=true;if(preparationAction)this.onPreparationChange?.(preparationAction);this.onChange?.();}
}
