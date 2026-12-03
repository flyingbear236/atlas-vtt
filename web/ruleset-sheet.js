import {diag,journal} from './diagnostic-journal.js';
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

// Target selection lives on the scene. The server remains authoritative about
// which characters / items may actually be selected.
export class ActionTargetPicker {
  constructor(send,execute,onError=()=>{}){
    this.send=send;this.execute=execute;this.onError=onError;this.timer=null;this.seq=0;this.request=null;this.onChange=null;
    this.targets=[];this.ready=false;this.pendingCharacter='';this.spatial=false;this.rangeMeters=null;this.radiusMeters=null;this.areaColor='';
    this.banner=document.createElement('section');
    this.banner.className='character-action-target-prompt';this.banner.hidden=true;
    this.banner.setAttribute('role','status');
    const title=document.createElement('strong');title.textContent='Выберите цель';
    this.status=document.createElement('small');this.status.textContent='Кликните по персонажу-цели или по карте, если не хотите выбирать цель. Esc — отмена.';
    this.banner.append(title,this.status);
    (document.getElementById('stage')||document.body).append(this.banner);
    document.addEventListener('keydown',event=>{if(event.key==='Escape'&&this.request&&!document.querySelector('dialog:modal')){event.preventDefault();this.close();}});
  }

  open(sceneId,action,title,selector="select(character)"){
    this.close('replaced');
    this.selector=selector;this.request={type:'actionTargets',sceneId,action,seq:++this.seq};
    this.targets=[];this.ready=false;this.pendingCharacter='';this.spatial=false;this.rangeMeters=null;this.radiusMeters=null;this.areaColor='';
    this.status.textContent='Проверяем доступность действия… Esc — отмена.';
    this.banner.hidden=false;this.onChange?.();
    if(!this.send(this.request)){
      this.fail('Не удалось запросить доступные цели','send_failed');return false;
    }
    const request=this.request;
    this.timer=setTimeout(()=>{if(this.request===request&&!this.ready)this.fail('Сервер не ответил на запрос целей. Повторите действие.','timeout');},8000);
    return true;
  }

  fail(message,reason,serverReason){
    const request=this.request;if(!request)return;
    diag('warn','action.target_request_failed',{scene:request.sceneId,action:request.action.actionId,actor:request.action.characterId,reason,...(serverReason?{server_reason:serverReason}:{})});
    this.close(reason);this.onError(message);
  }

  handle(message){
    if(message.type!=='actionTargets')return false;
    if(!this.request||message.seq!==this.request.seq||message.sceneId!==this.request.sceneId)return true;
    clearTimeout(this.timer);this.timer=null;
    if(message.error){this.fail(message.error,'rejected',message.diagnosticReason||'unclassified_error');return true;}
    this.ready=true;this.spatial=!!message.spatial;this.rangeMeters=message.rangeMeters??null;this.radiusMeters=message.radiusMeters??null;this.areaColor=message.areaColor||'#FF5522';this.targets=message.targets||[];this.onChange?.();this.status.textContent=this.selector==='select(point)'?'Выберите точку на карте. Esc — отмена.':this.spatial?'Выберите доступную цель. Esc — отмена.':this.selector==='select(object)'?'Кликните по объекту на карте. Пустое место — без цели, Esc — отмена.':'Кликните по персонажу-цели или по карте, если не хотите выбирать цель. Esc — отмена.';if(journal.enabled('debug','action'))diag('debug','action.targets_resolved',{scene:message.sceneId,count:this.targets.length});
    if(this.pendingCharacter){const choice=this.pendingCharacter;this.pendingCharacter='';this.choose(choice.characterId,choice.tokenId);}
    return true;
  }

  // A click on empty map space executes with the optional target omitted.
  choose(characterId='',tokenId=''){
    if(!this.request)return false;
    if(!characterId){
      if(!this.ready||this.spatial){this.status.textContent='Выберите доступную цель.';return true;}
      if(this.execute(this.request.sceneId,{...this.request.action}))this.close('submitted');
      return true;
    }
    if(!this.ready){this.pendingCharacter={characterId,tokenId};this.status.textContent='Проверяем доступность выбранной цели…';return true;}
    const matches=this.targets.filter(target=>this.selector==='select(object)'?target.elementId===characterId:target.characterId===characterId&&(!this.spatial||target.tokenId===tokenId));
    if(matches.length!==1){diag('warn','action.target_unavailable',{scene:this.request.sceneId,reason:'target_not_selectable',count:matches.length});
      this.status.textContent='Эта цель недоступна. Выберите другую цель или пустое место карты.';
      return true;
    }
    const target=matches[0];
    const action={...this.request.action,target:this.selector==='select(object)'?{elementId:target.elementId}:{characterId:target.characterId}};
    if(this.spatial&&target.tokenId)action.targetTokenId=target.tokenId;
    if(this.execute(this.request.sceneId,action))this.close('submitted');
    return true;
  }

  choosePoint(point){if(!this.request||!this.ready||this.selector!=='select(point)')return false;if(this.execute(this.request.sceneId,{...this.request.action,point}))this.close('submitted');return true;}

  close(reason='cancelled'){clearTimeout(this.timer);this.timer=null;if(this.request&&journal.enabled('debug','action'))diag('debug','action.target_selection_finished',{scene:this.request.sceneId,outcome:reason});this.request=null;this.targets=[];this.ready=false;this.pendingCharacter='';this.spatial=false;this.rangeMeters=null;this.radiusMeters=null;this.areaColor='';this.banner.hidden=true;this.onChange?.();}
}
