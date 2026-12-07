import {outcomeText} from './action-outcomes.js';
import {knownActionFormula,shortActionFormula} from './action-groups.js';

function element(tag,text){
 const node=document.createElement(tag);
 if(text!==undefined)node.textContent=text;
 return node;
}

export function actionStepIntent(progress, choiceId='', cancel=false, sourceId=''){
 if(!progress?.id||!progress.stepId||!Number.isSafeInteger(progress.version)||progress.version<1)return null;
 const intent={executionId:progress.id,version:progress.version,stepId:progress.stepId};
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

export class ActionProgressPanel {
 constructor(parent,{inlineRoots=()=>[],submit,pickTarget,isPending,isStarting,notify}){
  Object.assign(this,{inlineRoots,submit,pickTarget,commandPending:isPending,isStarting,notify});
  this.sceneId='';this.rows=new Map();this.presentations=new Map();this.inline=new WeakMap();
  this.firstRolls=new WeakMap();this.firstRollsAfterPresentation=new Map();
  this.root=element('section');this.root.className='action-progress-panel';this.root.hidden=true;
  this.root.setAttribute('aria-label','Ожидающие действия');
  parent.append(this.root);
 }
 attach(slot,action){this.inline.set(slot,action);slot.dataset.actionPhases='';}
 armFirstRoll(command,phaseId){if(command&&phaseId)this.firstRolls.set(command,phaseId);}
 isPending(id){
  const progress=this.rows.get(id);
  return this.presentations.has(id)||this.commandPending(id)||!!(progress&&this.isStarting?.(progress));
 }
 setScene(sceneId,visible=true){
  const next=visible?sceneId:'';
  if(this.sceneId===next)return;
  this.sceneId=next;
  this.rows.clear();this.presentations.clear();this.firstRolls=new WeakMap();this.firstRollsAfterPresentation.clear();
  this.render();
 }
 receive(message,defer){
  if(!this.sceneId||message.sceneId!==this.sceneId)return;
  if(message.type==='rollHistory'){
   this.rows.clear();this.presentations.clear();this.firstRollsAfterPresentation.clear();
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
   this.rows.set(id,progress);
   if(first?.version===progress.version)this.submitFirstRoll(progress,first.phaseId);
   return;
  }
  const previous=this.rows.get(id);
  this.rows.delete(id);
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
  const focused=document.activeElement?.closest?.('.action-progress-panel,[data-action-phases]')?document.activeElement.dataset.stepControl:'';
  const inlineRows=new Set();
  const slots=this.inlineRoots().flatMap(root=>[...root.querySelectorAll('[data-action-phases]')]);
  const activeRows=new Map();
  for(const progress of this.rows.values()){
   const key=this.actionKey(progress);
   if(progress.canContinue||!activeRows.has(key))activeRows.set(key,progress);
  }
  for(const slot of slots){
   const action=this.inline.get(slot);if(!action)continue;
   const progress=activeRows.get(this.actionKey(action));
   const visible=!slot.closest('[hidden],[inert]');
   const starting=!!this.isStarting?.(action),pending=!!progress&&this.isPending(progress.id);
   if(progress&&visible)inlineRows.add(progress.id);
   const previous=action.rendered;
   if(previous?.progress===progress&&previous?.starting===starting&&previous?.pending===pending&&previous?.visible===visible)continue;
   action.rendered={progress,starting,pending,visible};
   action.setStartingDisabled(action.disabled||!!progress||!!starting);
   slot.replaceChildren();
   const strip=element('div');strip.className='action-phase-strip';slot.append(strip);
   let activeRoll=false;
   const phases=action.phases.filter(phase=>phase.kind!=='target');
   for(const [index,phase] of phases.entries()){
    const current=!!progress&&phase.id===progress.phaseId;
    const first=!progress&&index===0;
    const row=element('div');row.className='action-phase-row';
    if(action.manual||progress){
     const button=element('button',phase.name);button.type='button';button.className='action-phase-button';
     if(current)button.setAttribute('aria-current','step');
     const roll=current&&progress.stepKind==='roll'&&progress.canContinue&&!action.disabled;
     button.disabled=roll?pending:!first||action.disabled||starting;
     if(roll){activeRoll=true;this.bindStepButton(button,progress,'');}
     else if(first)button.onclick=()=>action.start(phase);
     row.append(button);
    }else row.append(element('span',phase.name));
    const known=knownActionFormula(phase),formula=known?.text||shortActionFormula(phase);
    const text=formula?`${known?.partial?'≈ ':''}${formula}`:phase.kind==='roll'?'При выполнении':'';
    const hint=[phase.description,...(phase.notes||[])].filter(Boolean).join('\n');
    if(hint)row.title=hint;
    if(text||phase.conditional)row.append(element('small',[text,phase.conditional?'Условно':''].filter(Boolean).join(' · ')));
    strip.append(row);
   }
   if(progress&&visible)slot.append(this.progressCard(progress,activeRoll,true,action.disabled));
  }
  this.root.replaceChildren();
  for(const progress of this.rows.values()){
   if(!inlineRows.has(progress.id))this.root.append(this.progressCard(progress,false,false,false));
  }
  this.root.hidden=!this.root.children.length;
  if(focused)[...this.root.querySelectorAll('button'),...slots.flatMap(slot=>[...slot.querySelectorAll('button')])].find(button=>button.dataset.stepControl===focused&&!button.disabled)?.focus({preventScroll:true});
 }
 actionKey({characterId,actionId,sourceId}){return [characterId,actionId,sourceId||''].join('\0');}
 bindStepButton(button,progress,choiceId,cancel=false){
  button.dataset.stepControl=JSON.stringify([progress.id,choiceId,cancel]);
  button.onclick=()=>{
   if(this.isPending(progress.id))return;
   const intent=actionStepIntent(progress,choiceId,cancel);
   if(intent&&this.submit(this.sceneId,intent))this.render();
  };
 }
 progressCard(progress,inlineRoll,inline,disabled){
   const card=element('article');card.className=inline?'action-progress-inline':'action-progress-card';
   if(!inline)card.append(element('strong',[progress.name||'Действие',progress.modeName].filter(Boolean).join(' · ')));
   if(!inlineRoll)card.append(element('span',progress.stepName));
   if(progress.payment?.length)card.append(element('small',`Оплачено · ${progress.payment.map(entry=>`${entry.name} ${entry.amount}`).join(', ')}`));
   for(const roll of progress.rolls||[])card.append(element('small',`${roll.name} · ${roll.total}`));
   for(const outcome of progress.outcomes||[])card.append(outcomeText(outcome,outcome.name));
   if(progress.reason)card.append(element('small',progress.reason));
   if(progress.call)card.append(element('small',`Выполнено ${progress.call.done} из ${progress.call.count}`));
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
    }else for(const option of progress.options||[])add(option.name,option.id);
   }
   add('Прервать','',true);
   card.append(controls);return card;
 }
}
