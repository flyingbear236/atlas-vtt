import {setActionBlock} from './action-hint.js';
import {outcomeText,outcomeLines} from './action-outcomes.js';
import {knownActionFormula,shortActionFormula} from './action-groups.js';
import {hasVariableRollMode,visibleActionPhases} from './action-preview-index.js';
import {formatMovement} from '../combat/combat-movement.js';
import {METERS_PER_UNIT} from '../map/map-tools.js';

function element(tag,text){
 const node=document.createElement(tag);
 if(text!==undefined)node.textContent=text;
 return node;
}

// Convert literal lengths in projected decision labels, including already imported rulesets.
const captionNumber=String.raw`(?:\d{1,3}(?:[ \u00a0\u202f]\d{3})+|\d+)(?:[.,]\d+)?`;
const captionRange=String.raw`[ \u00a0\u202f]*[–—-][ \u00a0\u202f]*|[ \u00a0\u202f]+до[ \u00a0\u202f]+`;
const captionDistance=new RegExp(
 String.raw`(?<![\p{L}\p{N}.,/−–—-])(${captionNumber})(?:(${captionRange})(${captionNumber}))?[ \u00a0\u202f]+`+
 String.raw`(?:(ft|фт|фут(?:а|ов|ах)?)|(cm|см|сантиметр(?:а|ов|ах)?)|m|м|метр(?:а|ов|ах)?)(?![\p{L}\p{N}]|[ \u00a0\u202f]*[/^])`, 'giu');
export function formatRuleDistances(text,unit){
 if(!text||!Object.hasOwn(METERS_PER_UNIT,unit))return text;
 return text.replace(captionDistance,(original,first,separator,last,feet,centimeters)=>{
  const source=feet?'ft':centimeters?'cm':'m';
  if(source===unit)return original;
  const millimeters=value=>Number(value.replace(/[ \u00a0\u202f]/g,'').replace(',','.'))*METERS_PER_UNIT[source]*1000;
  const from=millimeters(first),to=last===undefined?from:millimeters(last);
  if(![from,to].every(value=>Number.isFinite(value)&&value<=Number.MAX_SAFE_INTEGER))return original;
  const formatted=formatMovement(to,{unit});
  return last===undefined?formatted:formatMovement(from,{unit})+separator+formatted;
 });
}

// Preview only: no expression is executed on the client.
export function phaseFormula(phase){
 if(hasVariableRollMode(phase)){
  const bonus=shortActionFormula({parts:phase.parts?.filter(part=>part.value!=null&&part.value!=='')}).trim();
  return bonus?`Бонус ${Number(bonus)>0?'+':''}${bonus}`:'Бросок по ситуации';
 }
 const known=knownActionFormula(phase),short=known?.text||shortActionFormula(phase);
 if(short)return `${known?.partial?'≈ ':''}${short}`;
 return phase.formula|| (phase.kind==='roll'?'При выполнении':'');
}

function phaseIcon(status){
 const path={done:'<path d="m4 8 3 3 6-7"/>',current:'<path d="m6 4 5 4-5 4Z"/>',ready:'<path d="m6 4 5 4-5 4Z"/>',locked:'<rect x="4" y="7" width="8" height="6" rx="1"/><path d="M6 7V5a2 2 0 0 1 4 0v2"/>'}[status];
 return `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${path}</svg>`;
}

export function actionStepIntent(progress, choiceId='', cancel=false, sourceId='',requestId='',diceIds=[]){
 if(!progress?.id||!progress.stepId||!Number.isSafeInteger(progress.version)||progress.version<1)return null;
 const intent={executionId:progress.id,version:progress.version,stepId:progress.stepId};
 if(progress.stepKind==='turn-prompt')return progress.canContinue&&!choiceId&&!cancel&&!sourceId&&!requestId&&!diceIds.length?intent:null;
 const offer=requestId&&progress.help?.find(h=>h.requestId===requestId);
 if(offer){
  if(cancel||diceIds.length||sourceId)return null;
  if(offer.effect==='reply'&&!offer.joined&&!offer.skipOnly){
   const answer=offer.early?'join':'accept';
   if(choiceId===answer)return null;
   const target=offer.targets?.find(t=>choiceId===answer+'@'+t.tokenId);
   if(target)return {...intent,requestId,choiceId:answer,targetTokenId:target.tokenId};
  }
  const options=offer.early?[offer.joined?'withdraw':'join']:offer.alternative?['keep','replace']:['skip','accept'];
  return options.includes(choiceId)&&(!offer.skipOnly||choiceId===options[0])?{...intent,requestId,choiceId}:null;
 }
 if(progress.check){
  if(cancel&&progress.canCancel&&!requestId&&!choiceId)return {...intent,cancel:true};
  const side=progress.check.sides.find(s=>s.requestId===requestId);
  if(cancel||!requestId||!progress.canContinue||!side)return null;
  if(progress.stepKind==='reroll'&&choiceId==='reroll'&&side.limit){
   if(!diceIds.length||diceIds.length>side.limit||new Set(diceIds).size!==diceIds.length)return null;
   return {...intent,requestId,choiceId,diceIds};
  }
  if(diceIds.length)return null;
  if(progress.stepKind==='check'&&!choiceId)return {...intent,requestId};
  if(progress.stepKind==='reroll'&&[progress.check.bonusSides?'bonus':'reroll','keep'].includes(choiceId))return {...intent,requestId,choiceId};
  return null;
 }
 if(cancel)return {...intent,cancel:true};
 if(!progress.canContinue)return null;
 if(progress.stepKind==='roll'&&!choiceId)return intent;
 if(progress.stepKind==='choice'&&progress.options?.some(option=>option.id===choiceId))return {...intent,choiceId};
 if(progress.stepKind==='call'){
  const candidate=progress.call?.candidates?.find(option=>option.id===choiceId);
  if(candidate&&(!candidate.sources?.length&&!sourceId||candidate.sources?.some(source=>source.id===sourceId))){
   return sourceId?{...intent,choiceId,sourceId}:{...intent,choiceId};
  }
 }
 return null;
}

export function stopCallIntent(progress){
 if(progress.stepKind!=='call'||!progress.call?.optional||!progress.canContinue)return null;
 const intent=actionStepIntent(progress,'',true);
 if(!intent)return null;
 delete intent.cancel;
 return {...intent,stop:true};
}

// A full sync has no executionId. A regular target selection has no workflowId.
// Only a changed or removed workflow invalidates its outstanding target picker.
export function actionTargetProgressChanged(aim,message){
 if(!aim?.workflowId)return false;
 if(message.type==='actionProgressSync'){
  const progress=message.pendingActions?.find(p=>p.id===aim.workflowId);
  return !progress||progress.version!==aim.workflowVersion;
 }
 return message.type==='actionProgress'&&aim.workflowId===message.executionId&&aim.workflowVersion!==message.progress?.version;
}

export function maneuverProgressView(view,unit){
 const reaction=view.step==='reaction',roll=view.step==='roll'||view.step==='reactionRoll';
 return {
  name:view.name||'Манёвр приостановлен',
  stepName:view.step==='waiting'?(view.responder?`Ожидаем: ${view.responder}`:'Ожидается ответ участника'):reaction?'Использовать реакцию?':roll?(view.obsolete?'Закрыть проверку':view.canAnswer?'Бросить кубики':'Ожидается проверка'):'Ожидается решение о продолжении',
  reason:[view.reason,view.paid>0&&('Оплачено за путь · '+formatMovement(view.paid,{unit})),view.targetName&&(view.interrupt?'Инициатор · ':'Цель · ')+view.targetName,view.responder&&`Отвечает ${view.responder}`,view.obsolete&&'Условия изменились',view.costs?.length&&`Стоимость · ${view.costs.map(c=>`${c.amount} ${view.statNames?.[c.statId]||c.statId}`).join(', ')}`].filter(Boolean).join(' · '),
  id:view.id,version:view.version,stepId:view.step,stepKind:roll?'roll':'choice',
  canContinue:view.canAnswer,canCancel:!!view.canCancel,maneuver:true,
  options:reaction?[...(!view.obsolete&&!view.skipOnly?[{id:'accept',name:view.interrupt?'Прервать действие':view.melee?'Ударить':'Использовать'}]:[]),{id:'decline',name:'Пропустить'}]:[...(view.canResume?[{id:'continue',name:'Продолжить путь'}]:[]),{id:'stop',name:'Остановиться'}],
 };
}

export class ActionProgressPanel {
 constructor(parent,{inlineRoots=()=>[],distanceUnit=()=>'m',submit,pickTarget,isPending,isStarting,notify,cancelPreparation,rollHUD}){
  this.rollHUD=rollHUD;
  Object.assign(this,{inlineRoots,distanceUnit,submit,pickTarget,commandPending:isPending,isStarting,notify,cancelPreparation});
  this.sceneId='';this.maneuver=null;this.preparations=[];this.rows=new Map();this.presentations=new Map();this.inline=new WeakMap();
  this.firstRolls=new WeakMap();this.firstRollsAfterPresentation=new Map();this.lastResults=new Map();
  this.root=element('section');this.root.className='action-progress-panel';this.root.hidden=true;
  this.root.setAttribute('aria-label','Ожидающие действия');
  parent.append(this.root);
 }
 attach(slot,action){
  this.inline.set(slot,{...action,phases:visibleActionPhases(action.phases)});
  slot.dataset.actionPhases='';
 }
 armFirstRoll(command,phaseId){if(command?.action)this.lastResults.delete(this.actionKey(command.action));if(command&&phaseId)this.firstRolls.set(command,phaseId);}
 isPending(id){
  const progress=this.rows.get(id);
  const reply=this.timedManeuver?.id===id?this.timedManeuver?.movementReply:null;
  return this.presentations.has(id)||this.commandPending(reply?.id||id)||!!(progress&&this.isStarting?.(progress));
 }
 setScene(sceneId,visible=true){
  const next=visible?sceneId:'';
  if(this.sceneId===next)return;
  this.rollHUD?.reset();
  this.sceneId=next;this.maneuver=null;this.timedManeuver=null;this.preparations=[];this.turnActions=[];this.maneuverKey='';
  this.rows.clear();this.presentations.clear();this.firstRolls=new WeakMap();this.firstRollsAfterPresentation.clear();this.lastResults.clear();
  this.render();
 }
 setManeuver(view,preparations=[],turnActions=[]){
  const next=JSON.stringify([view||null,preparations||[],turnActions]);
  if(this.maneuverKey===next)return;
  this.maneuverKey=next;this.maneuver=view||null;this.preparations=preparations||[];this.turnActions=turnActions;
  this.timedManeuver=null;
  if(view?.progress){
   this.timedManeuver={...view.progress,movementReply:{id:view.id,version:view.version,step:view.step}};
  }else if(view){
   const progress=maneuverProgressView(view,this.distanceUnit());
   progress.id||='waiting-maneuver';
   if(view.deadline){
    progress.decision={serverTime:view.serverTime,deadline:view.deadline,frozen:view.frozen,fallback:view.step==='waiting'?'Если ответа нет, путь продолжится':'Пропуск без оплаты'};
    progress.canCancel=false;
   }
   if(!progress.canContinue)progress.options=[];
   this.timedManeuver=progress;
  }
  this.render();
 }
 receive(message,defer){
  if(!this.sceneId||message.sceneId!==this.sceneId)return;
  if(message.type==='rollHistory'||message.type==='actionProgressSync'){
   this.rows.clear();this.presentations.clear();this.firstRollsAfterPresentation.clear();this.lastResults.clear();
   for(const progress of message.pendingActions||[])this.rows.set(progress.id,progress);
  }else if(message.type==='actionProgress'){
   const id=message.executionId,version=message.progress?.version;
   if(version&&(this.rows.get(id)?.version>version||this.presentations.get(id)?.progress?.version>version))return;
   if(message.presentationId&&defer){
    this.presentations.set(id,message);
    defer(message.presentationId,()=>{
     if(this.presentations.get(id)!==message)return;
     this.presentations.delete(id);this.applyUpdate(message);this.render();
    });
   }else{
    this.presentations.delete(id);this.applyUpdate(message);
   }
  }else return;
  this.render();
 }
 applyUpdate(message){
  const {executionId:id,progress,reason}=message;
  const first=this.firstRollsAfterPresentation.get(id);
  this.firstRollsAfterPresentation.delete(id);
  if(progress){
   this.rows.set(id,progress);this.lastResults.delete(this.actionKey(progress));
   if(first?.version===progress.version)this.submitFirstRoll(progress,first.phaseId);
   return;
  }
  const previous=this.rows.get(id);
  this.rows.delete(id);
  if(message.completed){
   const key=this.actionKey(message.completed);
   this.lastResults.delete(key);
   if(message.completed.rolls?.length){
    this.lastResults.set(key,message.completed);
    if(this.lastResults.size>64)this.lastResults.delete(this.lastResults.keys().next().value);
   }
  }
  if(previous?.canContinue&&reason)this.notify(reason,message.presentationId);
 }
 submitFirstRoll(progress,phaseId){
  if(progress?.phaseId!==phaseId||progress.stepKind!=='roll'||this.isPending(progress.id))return;
  const intent=actionStepIntent(progress);
  if(intent)this.submit(this.sceneId,intent);
 }
 receipt(command,message){
  if(command.sceneId!==this.sceneId)return;
  if(command.action){
   const phaseId=this.firstRolls.get(command);
   this.firstRolls.delete(command);
   if(phaseId&&!message.error&&!message.replayed){
    const id=message.action?.workflowId;
    const deferred=this.presentations.get(id)?.progress;
    if(deferred?.phaseId===phaseId&&deferred.stepKind==='roll')this.firstRollsAfterPresentation.set(id,{phaseId,version:deferred.version});
    else this.submitFirstRoll(this.rows.get(id),phaseId);
   }
   this.render();return;
  }
  if(!command.actionStep)return;
  const id=command.actionStep.executionId;
  const current=this.rows.get(id),progress=message.actionProgress;
  // Live progress travels with its visual projections. An ACK may arrive
  // before the die stops, so use it only to recover a replay or a rejection.
  if((message.replayed||message.error)&&!this.presentations.has(id)){
   if(progress&&(!current||current.version<=progress.version))this.rows.set(id,progress);
   else if(progress===null&&(!current||current.version<=command.actionStep.version))this.rows.delete(id);
  }
  this.render();
 }
 render(){
  const timed=this.timedManeuver&&this.rollHUD;
  const rows=timed||this.turnActions?.length?new Map(this.rows):this.rows;
  if(timed)rows.set(this.timedManeuver.id,this.timedManeuver);
  for(const prompt of this.turnActions||[])rows.set(prompt.id,prompt);
  this.rollHUD?.render(rows,id=>this.isPending(id),(progress,choice,request,cancel,diceIds)=>{
   if(rows.get(progress.id)!==progress||this.isPending(progress.id))return;
   const intent=actionStepIntent(progress,choice,cancel,'',request,diceIds);
   if(intent&&this.submit(this.sceneId,intent,progress))this.render();
  });
  const focused=document.activeElement?.closest?.('.action-progress-panel,[data-action-phases]')?document.activeElement.dataset.stepControl:'';
  const distanceUnit=this.distanceUnit();
  const inlineRows=new Set();
  const slots=this.inlineRoots().flatMap(root=>[...root.querySelectorAll('[data-action-phases]')]);
  const activeRows=new Map();
  for(const progress of this.rows.values()){
   const key=this.actionKey(progress);
   if(progress.canContinue||!activeRows.has(key))activeRows.set(key,progress);
  }
  for(const slot of slots){
   const action=this.inline.get(slot);if(!action)continue;
   const key=this.actionKey(action),progress=activeRows.get(key);
   const visible=!slot.closest('[hidden],[inert]');
   const starting=!!this.isStarting?.(action),pending=!!progress&&this.isPending(progress.id);
   const last=!progress&&!starting?this.lastResults.get(key):undefined;
   if(progress&&visible)inlineRows.add(progress.id);
   const previous=action.rendered;
   const decisionUnit=progress?.stepKind==='choice'?distanceUnit:undefined;
   if(previous?.progress===progress&&previous?.starting===starting&&previous?.pending===pending&&previous?.visible===visible&&previous?.last===last&&previous?.decisionUnit===decisionUnit)continue;
   action.rendered={progress,starting,pending,visible,last,decisionUnit};
   const phases=action.phases;
   const single=phases.length<=1;
   const currentPhase=phases.find(phase=>phase.id===progress?.phaseId);
   const inHUD=this.rollHUD?.accepts(progress);
   const canRoll=!inHUD&&progress?.stepKind==='roll'&&progress.canContinue&&!action.disabled;
   // A single visible roll uses the action header itself, even if an earlier
   // automatic step meant that the initial click could not submit that roll.
   const headerRoll=single&&!!currentPhase&&canRoll&&!!action.setHeaderRoll;
   const resume=headerRoll?()=>this.submitRoll(progress):undefined;
   // A previous step may already have spent the last round. Only the
   // first step needs to be affordable, never charge again to continue.
   const cannotStart=action.disabled||!!action.startBlocked||!!starting;
   action.setStartingDisabled(cannotStart||!!progress);
   action.setHeaderRoll?.(resume,pending,progress);
   slot.replaceChildren();
   let activeRoll=headerRoll;
   let matchedCurrent=false;
   if(!single){
    const strip=element('div');strip.className='action-phase-strip';slot.append(strip);
    for(const [index,phase] of phases.entries()){
     const current=!!progress&&phase.id===progress.phaseId;
     const first=!progress&&index===0;
     const completed=!current&&progress?.phaseResults?.[phase.id];
     const roll=current&&progress.stepKind==='roll';
     const buttonNeeded=!inHUD&&(action.manual||!!progress);
     const row=element(buttonNeeded?'button':'div');row.className='action-phase-row'+(buttonNeeded?' action-phase-button':'');
     const status=completed?'done':current?'current':first?'ready':'locked';
     row.dataset.phaseState=status;
     if(current){row.setAttribute('aria-current','step');matchedCurrent=true;}
     if(buttonNeeded){
      row.type='button';row.disabled=roll?!canRoll||pending:!first||cannotStart;
      if(first&&row.disabled&&action.blockReason){row.disabled=false;setActionBlock(row,action.blockReason);}
      if(roll){activeRoll=true;this.bindStepButton(row,progress,'');}
      else if(first&&!cannotStart)row.onclick=()=>action.start(phase);
     }
     const icon=element('span');icon.className='action-phase-icon';icon.setAttribute('aria-hidden','true');
     icon.innerHTML=phaseIcon(status);
     const name=element('span',current?formatRuleDistances(phase.name,decisionUnit):phase.name);name.className='action-phase-name';
     const condition=hasVariableRollMode(phase)?'Кости зависят от цели и условий':phase.conditional?(phase.description||'При выполнении условия'):'';
     if(condition){const hint=element('small',condition);hint.className='action-phase-condition';name.append(hint);}
     const formula=element('span',phaseFormula(phase));formula.className='action-phase-formula';
     const hint=[phase.description,...(phase.notes||[])].filter(Boolean).join('\n');
     if(hint&&!(first&&action.blockReason))row.title=hint;
     if(completed){
      const total=completed.calculated??completed.total;
      if(total!=null){const value=element('strong',total);value.className='action-phase-result';value.title=completed.calculated!=null?`Бросок: ${completed.total}; расчёт: ${completed.calculated}`:`Итог броска: ${completed.total}`;formula.append(value);}
     }
     row.append(icon,name,formula);strip.append(row);
    }
   }
   if(inHUD&&visible)slot.append(element('small',progress.stepName+(progress.canContinue?' · Ответ в HUD':' · Ожидание')));
   else if(progress&&visible)slot.append(this.progressCard(progress,activeRoll,true,action.disabled,matchedCurrent));
   else if(last&&visible){
    const summary=element('small',`Последний результат: ${last.rolls.map(roll=>`${roll.name} ${roll.total}`).join(' · ')}`);
    summary.className='action-phase-last-result';slot.append(summary);
   }
  }
  this.root.replaceChildren();
  for(const progress of this.rows.values()){
   if(!inlineRows.has(progress.id)&&!this.rollHUD?.accepts(progress))this.root.append(this.progressCard(progress,false,false,false));
  }
  if(timed&&!this.rollHUD.accepts(this.timedManeuver))this.root.append(this.progressCard(this.timedManeuver,false,false,false));
  else if(this.maneuver&&!timed)this.root.append(this.maneuverCard(this.maneuver));
  const preparedHost=this.preparedHost||this.root;if(this.preparedHost)preparedHost.replaceChildren();
  for(const p of this.preparations){
   const card=element('article');card.className='action-progress-card';
   card.append(element('small','Подготовлено'),element('strong',p.name),element('small',`${({appearance:'На обнаружение',enter:'На вход',exit:'На выход',defend:'На воздействие'})[p.trigger]||p.trigger} · до следующего хода · осталось ${p.remaining}`));
   if(p.reserved&&Object.keys(p.reserved).length)card.append(element('small',`Резерв · ${Object.entries(p.reserved).map(([k,v])=>`${v} ${p.statNames?.[k]||k}`).join(', ')}`));
   if(p.trigger!=='defend')card.append(element('small',`Радиус ${p.radius} м · сектор ${p.angle}° · при отходе отменяется`));
   const button=element('button','Отменить');button.type='button';button.disabled=!p.canCancel||this.isPending(p.id);
   button.onclick=()=>{if(!this.isPending(p.id)&&this.cancelPreparation?.(this.sceneId,p.id))this.render();};card.append(button);preparedHost.append(card);
  }
  if(this.preparedHost)preparedHost.hidden=!this.preparations.length;
  this.root.hidden=!this.root.children.length;
  if(focused)[...this.root.querySelectorAll('button'),...slots.flatMap(slot=>[...slot.querySelectorAll('button')])].find(button=>button.dataset.stepControl===focused&&!button.disabled)?.focus({preventScroll:true});
 }
 submitRoll(progress){
  if(this.isPending(progress.id))return;
  const intent=actionStepIntent(progress);
  if(intent&&this.submit(this.sceneId,intent))this.render();
 }
 actionKey({characterId,actionId,sourceId}){return [characterId,actionId,sourceId||''].join('\0');}
 bindStepButton(button,progress,choiceId,cancel=false){
  button.dataset.stepControl=JSON.stringify([progress.id,choiceId,cancel]);
  button.onclick=()=>{
   if(this.isPending(progress.id))return;
   const intent=actionStepIntent(progress,choiceId,cancel);
   if(intent&&this.submit(this.sceneId,intent,progress))this.render();
  };
 }
 maneuverCard(view){
  const progress=maneuverProgressView(view,this.distanceUnit());
  return this.progressCard(progress,false,false,false);
 }
 progressCard(progress,inlineRoll,inline,disabled,matchedCurrent=false){
   const card=element('article');card.className=inline?'action-progress-inline':'action-progress-card';
   if(!inline)card.append(element('strong',[progress.name||'Действие',progress.modeName].filter(Boolean).join(' · ')));
   const decisionUnit=progress.stepKind==='choice'?this.distanceUnit():undefined;
   if(!inlineRoll&&!matchedCurrent)card.append(element('span',formatRuleDistances(progress.stepName,decisionUnit)));
   if(progress.payment?.length)card.append(element('small',`Оплачено · ${progress.payment.map(entry=>`${entry.name} ${entry.amount}`).join(', ')}`));
   if(!inline||!matchedCurrent)for(const roll of progress.rolls||[])card.append(element('small',`${roll.name} · ${roll.total}`));
   for(const outcome of progress.outcomes||[])card.append(...outcomeLines(outcome));
   if(progress.reason)card.append(element('small',progress.reason));
   if(progress.call?.count>1)card.append(element('small',`Выполнено ${progress.call.done} из ${progress.call.count}`));
   for(const child of progress.history||[]){
    const row=element('small',child.name||'Поддействие');
    if(child.outcome)row.append(outcomeText(child.outcome,` · ${child.outcome.name}`));
    if(child.note)row.append(element('span',` · ${child.note}`));
    card.append(row);
   }
   const controls=element('div');controls.className='action-progress-controls';
   const pending=disabled||this.isPending(progress.id);
   const add=(name,choiceId,cancel=false)=>{
    const button=element('button',name);button.type='button';button.disabled=pending;
    this.bindStepButton(button,progress,choiceId,cancel);
    controls.append(button);
   };
   if(progress.canContinue){
    if(progress.stepKind==='roll'){if(!inlineRoll)add(progress.stepName||'Бросить','');}
    else if(progress.stepKind==='call'){
     for(const candidate of progress.call?.candidates||[]){
      const sourceSelect=element('select');
      if(candidate.sources?.length){
       sourceSelect.setAttribute('aria-label',`Источник · ${candidate.name}`);
       candidate.sources.forEach((source,index)=>{
        const duplicate=candidate.sources.some(other=>other.id!==source.id&&other.name===source.name);
        const option=element('option',duplicate?`${source.name} · ${index+1}`:source.name);
        option.value=source.id;sourceSelect.append(option);
       });
       sourceSelect.disabled=pending;
       if(candidate.sources.length>1)controls.append(sourceSelect);
      }
      const button=element('button',candidate.selector?`${candidate.name} · выбрать цель`:candidate.name);
      button.type='button';button.disabled=pending;
      button.onclick=()=>{
       if(this.isPending(progress.id))return;
       const intent=actionStepIntent(progress,candidate.id,false,candidate.sources?.length?sourceSelect.value||candidate.sources[0].id:'');
       if(!intent)return;
       if(candidate.selector)this.pickTarget(this.sceneId,progress,candidate,intent);
       else if(this.submit(this.sceneId,intent))this.render();
      };
      controls.append(button);
     }
     if(!progress.call?.candidates?.length)card.append(element('small','Нет доступных поддействий или источников'));
     if(progress.call?.optional){
      const skip=element('button','Пропустить оставшиеся');skip.type='button';skip.disabled=pending;
      skip.onclick=()=>{const intent=stopCallIntent(progress);if(intent&&!this.isPending(progress.id)&&this.submit(this.sceneId,intent))this.render();};
      controls.append(skip);
     }
    }else for(const option of progress.options||[])add(formatRuleDistances(option.name,decisionUnit),option.id);
   }
   if(progress.canCancel??progress.canContinue)add('Прервать','',true);
   card.append(controls);return card;
 }
}
