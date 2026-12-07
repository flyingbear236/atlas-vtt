import {outcomeLines,outcomeText} from './action-outcomes.js';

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
 constructor(parent,{submit,pickTarget,isPending,notify}){
  Object.assign(this,{submit,pickTarget,isPending,notify});
  this.sceneId='';this.rows=new Map();
  this.root=element('section');this.root.className='action-progress-panel';this.root.hidden=true;
  this.root.setAttribute('aria-label','Ожидающие действия');
  parent.append(this.root);
 }
 setScene(sceneId,visible=true){
  const next=visible?sceneId:'';
  if(this.sceneId===next)return;
  this.sceneId=next;
  this.rows.clear();
  this.render();
 }
 receive(message){
  if(!this.sceneId||message.sceneId!==this.sceneId)return;
  if(message.type==='rollHistory'){
   this.rows.clear();
   for(const progress of message.pendingActions||[])this.rows.set(progress.id,progress);
  }else if(message.type==='actionProgress'){
   const previous=this.rows.get(message.executionId);
   if(message.progress){
    if(previous&&previous.version>message.progress.version)return;
    this.rows.set(message.executionId,message.progress);
   }else{
    this.rows.delete(message.executionId);
    if(previous?.canContinue&&message.reason)this.notify(message.reason);
   }
  }else return;
  this.render();
 }
 receipt(command,message){
  if(command.sceneId!==this.sceneId||!command.actionStep)return;
  const id=command.actionStep.executionId;
  const current=this.rows.get(id),progress=message.actionProgress;
  if(progress&&(!current||current.version<=progress.version))this.rows.set(id,progress);
  else if(progress===null&&(!current||current.version<=command.actionStep.version))this.rows.delete(id);
  this.render();
 }
 render(){
  const focused=this.root.contains(document.activeElement)?document.activeElement?.dataset.stepControl:'';
  this.root.replaceChildren();
  this.root.hidden=!this.rows.size;
  for(const progress of this.rows.values()){
   const card=element('article');card.className='action-progress-card';
   card.append(element('strong',[progress.name||'Действие',progress.modeName].filter(Boolean).join(' · ')));
   card.append(element('span',progress.stepName));
   if(progress.payment?.length)card.append(element('small',`Оплачено · ${progress.payment.map(entry=>`${entry.name} ${entry.amount}`).join(', ')}`));
   for(const roll of progress.rolls||[])card.append(element('small',`${roll.name} · ${roll.total}`));
   for(const outcome of progress.outcomes||[])card.append(...outcomeLines(outcome));
   if(progress.reason)card.append(element('small',progress.reason));
   if(progress.call)card.append(element('small',`Выполнено ${progress.call.done} из ${progress.call.count}`));
   for(const child of progress.history||[]){
    const row=element('small',child.name||'Поддействие');
    if(child.outcome)row.append(outcomeText(child.outcome,` · ${child.outcome.name}`));
    if(child.note)row.append(element('span',` · ${child.note}`));
    card.append(row);
   }
   const controls=element('div');controls.className='action-progress-controls';
   const pending=this.isPending(progress.id);
   const add=(name,choiceId,cancel=false)=>{
    const button=element('button',name);button.type='button';button.disabled=pending;
    button.dataset.stepControl=JSON.stringify([progress.id,choiceId,cancel]);
    button.onclick=()=>{
     if(this.isPending(progress.id))return;
     const intent=actionStepIntent(progress,choiceId,cancel);
     if(intent&&this.submit(this.sceneId,intent))this.render();
    };
    controls.append(button);
   };
   if(progress.canContinue){
    if(progress.stepKind==='roll')add('Бросить','');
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
   card.append(controls);this.root.append(card);
  }
  if(focused)[...this.root.querySelectorAll('button')].find(button=>button.dataset.stepControl===focused&&!button.disabled)?.focus({preventScroll:true});
 }
}
