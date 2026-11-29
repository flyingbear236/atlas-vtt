import {diag,journal} from './diagnostic-journal.js';
import {popupClose} from './popup-close.js';
export const DICE_SIDES=[4,6,8,10,12,20];
export const MAX_DICE_COUNT=100;
export const MAX_ROLL_JOURNAL=500;
export const MAX_ANIMATED_DICE=30;
export const MAX_PENDING_ANIMATIONS=8;
export const ROLL_ANIMATION_TIMEOUT_MS=20000;
export const MAX_DICE_GROUPS=16;

function eventDiceCount(event){return Array.isArray(event?.groups)&&event.groups.length?event.groups.reduce((sum,group)=>sum+Number(group.count||0),0):Number(event?.count);}

export class DiceAnimator {
  constructor({createRenderer,timeoutMs=ROLL_ANIMATION_TIMEOUT_MS,onError=()=>{},onFinished=()=>{}}={}){
    this.createRenderer=createRenderer;this.timeoutMs=timeoutMs;this.onError=onError;this.onFinished=onFinished;this.sceneId='';this.userId='';this.policy='all';this.pending=[];this.active=null;this.renderer=null;this.working=false;this.generation=0;this.cancelCurrent=null;this.cleanupPromise=Promise.resolve();this.warming=null;
  }

  setContext(sceneId,userId=''){
    sceneId=String(sceneId||'');userId=String(userId||'');
    if(sceneId!==this.sceneId){this.sceneId=sceneId;this.userId=userId;this.#interrupt([]);return;}
    this.userId=userId;
  }

  setPolicy(policy){
    if(!['all','self','off'].includes(policy)||policy===this.policy)return;
    this.policy=policy;const retained=this.pending.filter(event=>this.#eligible(event));
    if(policy==='off'||this.active&&!this.#eligible(this.active))this.#interrupt(retained);else this.pending=retained;
  }

  enqueue(event){
    const count=eventDiceCount(event);if(!this.#eligible(event))return false;if(!Number.isSafeInteger(count)||count<1||count>MAX_ANIMATED_DICE){if(journal.enabled('debug','dice'))diag('debug','dice.animation_skipped',{scene:this.sceneId,count,reason:'dice_count_limit'});return false;}
    if(this.working&&this.pending.length>=MAX_PENDING_ANIMATIONS){diag('warn','dice.animation_queue_full',{scene:this.sceneId,pending:this.pending.length});return false;}
    this.pending.push(event);this.#drain();return true;
  }

  warmup(){
    if(!this.sceneId||this.policy==='off'||this.renderer||this.working)return this.warming||Promise.resolve();
    if(this.warming)return this.warming;
    const generation=this.generation,priorCleanup=this.cleanupPromise;
    const warming=(async()=>{
      await priorCleanup;
      if(generation!==this.generation||this.renderer||this.working)return;
      const renderer=this.createRenderer();this.renderer=renderer;
      try{await renderer.init();}
      catch(error){if(generation===this.generation)this.onError(error);if(this.renderer===renderer)await this.#dropRenderer();}
    })();
    this.warming=warming;warming.finally(()=>{if(this.warming===warming)this.warming=null;});
    return warming;
  }

  cancel(){this.#interrupt([]);return this.cleanupPromise;}
  destroy(){return this.cancel();}

  #eligible(event){return !!this.sceneId&&event?.sceneId===this.sceneId&&(this.policy==='all'||this.policy==='self'&&event.userId===this.userId);}

  #interrupt(retained){
    this.generation++;this.pending=retained;this.cancelCurrent?.(new DOMException('Dice animation cancelled','AbortError'));this.cancelCurrent=null;this.active=null;this.#queueCleanup();
  }

  #queueCleanup(){
    const renderer=this.renderer,warming=this.warming;this.renderer=null;
    if(renderer)this.cleanupPromise=this.cleanupPromise.then(()=>warming).catch(()=>{}).then(()=>renderer.cleanup()).catch(error=>this.onError(error));
    this.cleanupPromise.finally(()=>{if(this.pending.length)this.#drain();});
  }

  async #dropRenderer(){const renderer=this.renderer;this.renderer=null;if(renderer)try{await renderer.cleanup();}catch(error){this.onError(error);}}

  async #drain(){
    if(this.working)return;this.working=true;
    try{
      while(this.pending.length){
        const event=this.pending.shift();if(!this.#eligible(event)||eventDiceCount(event)>MAX_ANIMATED_DICE)continue;
        const generation=this.generation;await this.cleanupPromise;if(generation!==this.generation)continue;
        if(!this.renderer)this.renderer=this.createRenderer();this.active=event;
        let timeout,wasCancelled=false;
        const cancellation=new Promise((_,reject)=>{this.cancelCurrent=error=>{wasCancelled=true;reject(error);};});
        const timed=new Promise((_,reject)=>{timeout=setTimeout(()=>reject(new Error('3D dice animation timed out')),this.timeoutMs);});
        try{await Promise.race([this.renderer.renderPredetermined(event),cancellation,timed]);}
        catch(error){if(!wasCancelled&&generation===this.generation)this.onError(error);await this.#dropRenderer();}
        finally{if(!wasCancelled&&generation===this.generation)this.onFinished(event);clearTimeout(timeout);if(generation===this.generation){this.cancelCurrent=null;this.active=null;}}
      }
    }finally{this.working=false;if(this.pending.length)queueMicrotask(()=>this.#drain());}
  }
}

const diceIcons={
  4:'<path d="M12 3 2 21h20z"/>',
  6:'<rect x="4" y="4" width="16" height="16" rx="2"/><path d="m4 9 8 5 8-5M12 14v6"/>',
  8:'<path d="M12 2 3 12l9 10 9-10z"/><path d="m3 12 9-4 9 4M12 8v14"/>',
  10:'<path d="m12 2 10 8-4 12H6L2 10z"/>',
  12:'<path d="m8 2 8 0 6 7v6l-6 7H8l-6-7V9z"/>',
  20:'<path d="M6 3h12l4 9-4 9H6l-4-9z"/><path d="m6 3 6 9 6-9M2 12h20m-16 9 6-9 6 9"/>'
};
const diceIcon=sides=>`<svg viewBox="0 0 24 24" width="23" height="23" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${diceIcons[sides]}</svg>`;

export function createDicePanel(inspector=null){
  const stage=inspector?null:document.getElementById('stage');inspector=inspector||document.querySelector('.inspector');
  const root=document.createElement('section');root.id='dicePanel';root.className='dice-panel';root.hidden=true;
  root.innerHTML=`
    <form class="dice-manual">
      <div class="dice-formula-row">
        <label class="dice-expression-label" for="diceExpression">
          <input aria-label="Формула броска" id="diceExpression" data-dice-expression value="1d20" maxlength="512" inputmode="text" autocomplete="off" spellcheck="false" aria-describedby="diceExpressionHint">
          <svg class="dice-expression-edit" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="m15 5 4 4M4 20l4.5-.8L20 7.7 16.3 4 4.8 15.5 4 20Z"/></svg>
        </label>
      </div>
      <small id="diceExpressionHint" data-dice-error aria-live="polite" hidden></small>
      <div class="dice-options" role="group" aria-label="Количество кубиков">${DICE_SIDES.map(sides=>`
        <button class="dice-pick" type="button" data-dice-pick="${sides}" title="ЛКМ — добавить, ПКМ — убрать. С Ctrl шаг 10.">
          <span class="dice-pick-count" data-dice-count hidden></span>
          ${diceIcon(sides)}
          <span class="dice-pick-label">d${sides}</span>
        </button>`).join('')}
      </div>
      <button class="primary dice-submit" data-dice-submit type="submit">Бросить</button>
    </form>
    <div class="dice-last-result" data-dice-last hidden><strong data-dice-total></strong><span data-dice-values></span></div>
    <div class="dice-last-result" data-action-last role="status" hidden></div>
    <label class="dice-animation">Анимации<select data-roll-animation><option value="all">Все броски</option><option value="self">Только мои</option><option value="off">Выключены</option></select></label>`;
  const quick=document.createElement('button');quick.type='button';quick.className='quick-d20';quick.hidden=true;quick.title='Быстрый бросок';quick.setAttribute('aria-label','Быстрый бросок');quick.setAttribute('aria-expanded','false');quick.innerHTML='<svg viewBox="0 0 64 64" aria-hidden="true"><path fill="#20372e" d="M32 3 57 17 61 43 32 61 3 43 7 17Z"/><path fill="#415d48" d="M19 20H45L32 47Z"/><path fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round" d="M32 3 57 17 61 43 32 61 3 43 7 17ZM32 3 19 20 7 17M32 3 45 20 57 17M19 20H45L32 47ZM19 20 3 43 32 47 32 61M45 20 61 43 32 47"/><text x="32" y="32" fill="currentColor" font-size="12" font-weight="800" text-anchor="middle">20</text></svg>';
  root.classList.add('quick-dice-popover');
  const tools=stage?.querySelector('.canvas-tools');
  if(tools){
    const dock=document.createElement('div');dock.className='quick-dice-dock';
    const controls=document.createElement('div');controls.className='quick-dice-controls';
    tools.before(dock);controls.append(tools,quick);dock.append(root,controls);
  }else (stage||inspector)?.append(root,quick);
  const setQuick=open=>{root.hidden=!open;quick.setAttribute('aria-expanded',String(open));quick.classList.toggle('active',open);};
  const closeQuick=()=>{setQuick(false);quick.focus();};
  quick.setAttribute('aria-controls',root.id);
  quick.onclick=()=>setQuick(root.hidden);
  const closeButton=popupClose(closeQuick,false);
  closeButton.setAttribute('aria-label','Закрыть панель бросков');
  root.querySelector('.dice-formula-row').append(closeButton);
  root.addEventListener('keydown',event=>{
    if(event.key!=='Escape'||event.defaultPrevented||event.isComposing)return;
    event.preventDefault();event.stopPropagation();closeQuick();
  });
  const journal=document.createElement('section');journal.id='diceJournal';journal.className='dice-journal-popover';journal.hidden=true;
  journal.innerHTML='<div class="dice-journal-header"><strong>Журнал действий и бросков <span data-roll-count></span></strong><button type="button" class="subtle" data-journal-close aria-label="Закрыть журнал">×</button></div><div class="roll-entries" data-roll-entries aria-live="polite"></div>';
  (document.getElementById('journalAnchor')||document.body).append(journal);
  const overlay=document.createElement('div');overlay.className='dice-total-overlay';overlay.hidden=true;overlay.setAttribute('aria-live','polite');document.body.append(overlay);
  const toggle=document.getElementById('diceJournalToggle');
  const setJournal=open=>{journal.hidden=!open;if(toggle){toggle.setAttribute('aria-expanded',String(open));toggle.classList.toggle('active',open);}if(open)journal.querySelector('[data-roll-entries]').scrollTop=0;};
  toggle?.addEventListener('click',()=>setJournal(journal.hidden));journal.querySelector('[data-journal-close]').onclick=()=>{if(journal.contains(document.activeElement))toggle?.focus();setJournal(false);};
  root.diceUI={journal,overlay,toggle,setJournal,quick,setQuick};return root;
}

export function normalizeDiceCount(value){
  const count=Number(value);
  return Number.isSafeInteger(count)&&count>=1&&count<=MAX_DICE_COUNT?count:null;
}

export function cycleDiceSides(current,direction=1){
  const index=DICE_SIDES.indexOf(Number(current));
  const start=index<0?DICE_SIDES.length-1:index;
  return DICE_SIDES[(start+(direction<0?-1:1)+DICE_SIDES.length)%DICE_SIDES.length];
}

// A bounded additive grammar: positive dice terms and signed integer constants.
// The text is reformatted when a dice card changes the count.
export function parseDiceFormula(value){
  const input=String(value??'').trim();
  if(!input)return {error:'Введите формулу броска'};
  const groups=[];let modifier=0,total=0,pos=0;
  const token= /\s*([+-]?)\s*(?:(\d*)\s*[dD]\s*(\d+)|(\d+))\s*/gy;
  while(pos<input.length){
    token.lastIndex=pos;const match=token.exec(input);
    if(!match||(!match[1]&&pos>0))return {error:'Используйте кубики d4–d20, +, − и целые числа'};
    if(pos===0&&match[1]==='-'&&match[3])return {error:'Количество кубиков должно быть положительным'};
    if(match[3]!==undefined){
      if(match[1]==='-')return {error:'Вычитание кубиков не поддерживается'};
      const count=normalizeDiceCount(match[2]||'1'),sides=Number(match[3]);
      if(count===null||!DICE_SIDES.includes(sides))return {error:'Неверный тип или количество кубиков'};
      total+=count;if(total>MAX_DICE_COUNT||groups.length>=MAX_DICE_GROUPS)return {error:`Не более ${MAX_DICE_COUNT} кубиков и ${MAX_DICE_GROUPS} групп`};
      groups.push({count,sides});
    }else{
      const number=Number(match[4])*(match[1]==='-'?-1:1);
      if(!Number.isSafeInteger(number)||!Number.isSafeInteger(modifier+number))return {error:'Числовой модификатор слишком большой'};
      modifier+=number;
    }
    pos=token.lastIndex;
  }
  if(!groups.length)return {error:'Добавьте хотя бы один кубик'};
  return {groups,modifier};
}

export function normalizeDiceGroups(value){
  const parsed=parseDiceFormula(value);return parsed.error?null:parsed.groups;
}

export function changeDiceCount(parsed,sides,delta){
  if(parsed.error||!DICE_SIDES.includes(sides)||![-10,-1,1,10].includes(delta))return null;
  let groups=parsed.groups.map(group=>({...group}));
  if(delta>0){
    const match=groups.find(group=>group.sides===sides);
    const count=groups.reduce((sum,group)=>sum+group.count,0);
    const added=Math.min(delta,MAX_DICE_COUNT-count);
    if(added<=0||!match&&groups.length>=MAX_DICE_GROUPS)return null;
    if(match)match.count+=added;
    else groups.push({count:added,sides});
  }else{
    let remaining=-delta;
    for(const group of groups){
      if(group.sides!==sides)continue;
      const removed=Math.min(group.count,remaining);
      group.count-=removed;remaining-=removed;
      if(!remaining)break;
    }
    if(remaining===-delta)return null;
    groups=groups.filter(group=>group.count>0);
  }
  if(!groups.length)return {groups:[],modifier:parsed.modifier,expression:''};
  const expression=groups.map(group=>`${group.count}d${group.sides}`).join(' + ')+modifierText(parsed.modifier).replace(' − ',' - ');
  return {groups,modifier:parsed.modifier,expression};
}

export function diceGroups(event){
  if(Array.isArray(event?.groups)&&event.groups.length)return event.groups;
  const count=Number(event?.count),sides=Number(event?.sides);
  if(!Number.isSafeInteger(count)||count<1||!Number.isSafeInteger(sides)||sides<1)return [];
  return [{count,sides,results:Array.isArray(event?.results)?event.results:[]}];
}

export function diceNotation(event){return diceGroups(event).map(group=>`${group.count}d${group.sides}`).join(' + ');}

function numberText(value){return Number.isInteger(value)?String(value):String(Number(value));}
function modifierText(value){return value>0?` + ${numberText(value)}`:value<0?` − ${numberText(-value)}`:'';}
// Prefer the verified numeric components of the preview; effects depending on
// a chosen target may change the total, so fall back to the executed result.
export function numericRollFormula(event,preview=null){
 const groups=diceGroups(event).filter(group=>Array.isArray(group.results));
 const dice=groups.map(group=>`${group.count===1?'':group.count}d${group.sides}`);
 const diceTotal=groups.reduce((sum,group)=>sum+group.results.reduce((n,result)=>n+Number(result),0),0);
 if(event.actionExecution&&preview?.parts?.length&&!preview.notes?.length){
  const pieces=[],previewDice=[];let expected=0,valid=true;
  for(const part of preview.parts){
   const sign=part.sign==='-'?-1:1;
   if(part.value===''||part.value==null){
    if(!/^\d+d\d+$/i.test(part.label)||sign<0){valid=false;break;}
    previewDice.push(part.label.replace(/^1d/i,'d'));pieces.push({text:part.label.replace(/^1d/i,'d'),sign:1});
   }else{
    const number=Number(part.value);
    if(!Number.isFinite(number)){valid=false;break;}
    expected+=sign*number;pieces.push({text:numberText(Math.abs(number)),sign:sign*Math.sign(number)});
   }
  }
  if(valid&&previewDice.join(',')===dice.join(',')&&Number(event.total)===diceTotal+expected){
   let formula='';
   for(const part of pieces){if(part.sign===0)continue;formula+=!formula?(part.sign<0?'− ':'')+part.text:part.sign<0?` − ${part.text}`:` + ${part.text}`;}
   if(formula)return formula;
  }
 }
 const base=dice.join(' + ');
 const difference=Number(event.total)-diceTotal;
 if(!event.actionExecution)return `${base}${modifierText(Number(event.modifier)||0)}`;
 // For fixed results there are no dice to prefix: show the known total unless
 // the preview above reconstructs a verified numeric decomposition.
 if(!base)return event.rollTotalText??numberText(event.total);
 // The executed total is authoritative, even for context-dependent modifiers.
 return `${base}${Number.isFinite(difference)?modifierText(difference):''}`;
}


export class DiceRuntime {
  constructor(root,{queue,getCharacterId=()=>'',toast=()=>{},onAnimate=()=>{},onActionPresented=()=>{},formatChangeField=field=>field,openTrace=null,animator=null,storage=localStorage}={}){
    this.root=root;this.queue=queue;this.getCharacterId=getCharacterId;this.toast=toast;this.onAnimate=onAnimate;this.onActionPresented=onActionPresented;this.formatChangeField=formatChangeField;this.openTrace=openTrace;this.animator=animator;this.storage=storage;
    this.sceneId='';this.userId='';this.events=[];this.eventIds=new Set();this.actionPreviews=new Map();this.liveActionRolls=new Set();this.liveActionNotices=new Set();this.overlayActionID='';this.groups=[{count:1,sides:20}];this.modifier=0;this.awaitingManual=false;this.awaitingRoll=false;this.overlayTimer=null;
    this.lastAction=root.querySelector('[data-action-last]');
    this.expression=root.querySelector('[data-dice-expression]');this.error=root.querySelector('[data-dice-error]');this.submit=root.querySelector('[data-dice-submit]');this.entries=root.diceUI.journal.querySelector('[data-roll-entries]');this.journalCount=root.diceUI.journal.querySelector('[data-roll-count]');this.animation=root.querySelector('[data-roll-animation]');this.last=root.querySelector('[data-dice-last]');this.overlay=root.diceUI.overlay;
    try{const saved=JSON.parse(this.storage.getItem('atlas-dice-choice')||'null'),expression=saved?.expression||(saved?.count&&saved?.sides?`${saved.count}d${saved.sides}`:'');if(expression&&!parseDiceFormula(expression).error)this.expression.value=expression;}catch{}
    this.animation.value=this.#loadAnimationMode();this.animator?.setPolicy(this.animation.value);
    this.diceButtons=root.querySelectorAll('[data-dice-pick]');
    for(const button of this.diceButtons){
      const sides=Number(button.dataset.dicePick);
      button.addEventListener('click',event=>this.#adjustDice(sides,event.ctrlKey?10:1));
      button.addEventListener('contextmenu',event=>{event.preventDefault();this.#adjustDice(sides,event.ctrlKey?-10:-1);});
      button.addEventListener('keydown',event=>{
        if(event.key!=='ArrowDown')return;
        event.preventDefault();this.#adjustDice(sides,event.ctrlKey?-10:-1);
      });
    }
    this.expression.addEventListener('input',()=>this.#readExpression());
    this.animation.addEventListener('change',()=>{this.#saveAnimationMode();this.animator?.setPolicy(this.animation.value);if(this.animation.value!=='off')this.animator?.warmup();});
    root.querySelector('form').addEventListener('submit',event=>{event.preventDefault();this.rollManual();});
    this.#readExpression();this.#updateCount();root.hidden=true;
  }

  setScene(sceneId,userId=''){
    sceneId=String(sceneId||'');
    if(sceneId!==this.sceneId){this.sceneId=sceneId;this.events=[];this.eventIds.clear();this.actionPreviews.clear();this.liveActionRolls.clear();this.liveActionNotices.clear();this.overlayActionID='';this.entries.replaceChildren();this.awaitingManual=false;this.awaitingRoll=false;this.#setSending(false);this.last.hidden=true;this.lastAction.hidden=true;this.#updateCount();clearTimeout(this.overlayTimer);this.overlay.hidden=true;this.root.diceUI.setJournal(false);this.root.diceUI.setQuick?.(false);}
    this.userId=String(userId||'');this.animator?.setContext(sceneId,this.userId);if(this.root.diceUI.quick){this.root.diceUI.quick.hidden=!sceneId;if(!sceneId)this.root.diceUI.setQuick(false);}else this.root.hidden=!sceneId;this.root.diceUI.toggle.hidden=!sceneId;if(sceneId&&this.animation.value!=='off')this.animator?.warmup();
  }

  disconnect(){return this.animator?.cancel();}

  noteActionPreview(characterId,actionId,sourceId,preview){
    if(!preview)return;
    const key=[characterId,actionId,sourceId].join('\0');
    this.actionPreviews.delete(key);this.actionPreviews.set(key,preview);
    if(this.actionPreviews.size>32)this.actionPreviews.delete(this.actionPreviews.keys().next().value);
  }

  rollManual(){
    if(!this.sceneId||this.awaitingRoll)return false;
    const parsed=this.#readExpression();
    if(!parsed){this.expression.reportValidity();return false;}
    const {groups,modifier}=parsed;
    const roll=groups.length===1?{...groups[0]}:{groups:groups.map(group=>({...group}))};
    if(modifier)roll.manualModifier=modifier;
    const characterId=this.getCharacterId();if(characterId)roll.characterInstanceId=characterId;
    if(!this.queue?.('roll',{sceneId:this.sceneId,roll})){this.toast('Бросок не отправлен: нет соединения с сервером');return false;}
    this.awaitingManual=true;this.awaitingRoll=true;this.#setSending(true);return true;
  }

  handle(message){
    if(message?.type==='actionRoll'||message?.type==='actionMessage'){
      const action=message.event;
      if(action?.sceneId===this.sceneId)this.#updateAction(action,message.type==='actionRoll',message);
      return true;
    }
    if(message?.type!=='rollEvent'&&message?.type!=='rollHistory')return false;
    if(!this.sceneId||message.sceneId!==this.sceneId)return true;
    if(message.type==='rollHistory'){
      const hasActionHistory=Array.isArray(message.actions);
      const merged=new Map(this.events.filter(event=>!hasActionHistory||!event.actionExecution).map(event=>[event.id,event]));
      if(hasActionHistory)this.lastAction.hidden=true;
      for(const event of message.events||[])if(event?.id&&event.sceneId===this.sceneId)merged.set(event.id,event);
      for(const action of message.actions||[])if(action.executionId&&action.sceneId===this.sceneId)merged.set(action.executionId,this.#actionEvent(action));
      this.events=[...merged.values()].sort((a,b)=>a.timestamp<b.timestamp?-1:a.timestamp>b.timestamp?1:0).slice(-MAX_ROLL_JOURNAL);
      this.eventIds=new Set(this.events.map(event=>event.id));
      this.#renderAll();
      return true;
    }
    const added=this.#remember(message.event);
    if(added){this.#append(this.events.at(-1));if(!message.replayed){
      if(message.event.userId===this.userId){this.awaitingManual=false;this.awaitingRoll=false;this.#setSending(false);}
      const animated=this.#shouldAnimate(message.event)&&this.animator?.enqueue(message.event);
      if(!animated){if(message.event.userId===this.userId)this.#lastResult(message.event);this.showTotal(message.event,false);this.onAnimate(message.event);}
    }}
    return true;
  }

  handleReceipt(command,message){
    if(command?.type==='actionExecute'){
      if(message.action?.sceneId===this.sceneId){
        const action=message.objectReaction?{...message.action,objectText:undefined}:message.action;
        this.#updateAction(action,!message.replayed,null,message.details?.changes);
        if(message.objectReaction){const event=this.events.find(row=>row.id===message.action.executionId)||this.#actionEvent(message.action);
          if(event.roll&&message.replayed&&!this.liveActionRolls.has(event.id)){this.liveActionRolls.add(event.id);this.showTotal(event,false);}
          if(!event.roll&&!this.liveActionNotices.has(event.id)){this.liveActionNotices.add(event.id);this.showActionNotice(event);}
        }
      }
      return;
    }
    if(command?.type!=='roll'||message?.sceneId!==this.sceneId)return;
    this.awaitingManual=false;this.awaitingRoll=false;this.#setSending(false);
    if(message.rollEvent&&this.#remember(message.rollEvent)){this.#append(message.rollEvent);this.#lastResult(message.rollEvent);if(this.animation.value==='off')this.showTotal(message.rollEvent,false);}
  }

  finishAnimation(event){if(event?.userId===this.userId)this.#lastResult(event);this.showTotal(event,true);}

  #actionEvent(action){
    const groups=action.roll?.dice||[];
    const {trace,...publicAction}=action;
    return {...publicAction,id:action.executionId,actionExecution:true,groups,
      total:action.roll?.total,results:groups.flatMap(group=>group.results||[])};
  }

  #updateAction(action,liveRoll,message,changes){
    const event=this.#actionEvent(action);
    const index=this.events.findIndex(item=>item.id===event.id);
    const previous=this.events[index];
    if(message?.type==='actionMessage'){
      if(previous)Object.assign(event,previous);
      event.messages=[...(previous?.messages||[])];
      event.messages[message.index]=message.message;
    }else if(previous?.messages?.length&&!event.messages?.length)event.messages=previous.messages;
    event.objectText=event.objectText||previous?.objectText;
    event.changes=changes||previous?.changes;
    if(this.#remember(event))this.#append(event);
    else if(previous){
      this.events[index]=event;
      const row=this.entries.querySelector(`[data-event-id="${CSS.escape(event.id)}"]`);
      if(row)row.replaceWith(this.#row(event));
    }
    // Roll results are shown by the shared overlay and remain in the journal.
    // Do not duplicate them underneath the quick-roll panel.
    this.lastAction.hidden=true;
    if(event.userId===this.userId)this.last.hidden=true;
    if(this.overlayActionID===event.id&&!this.overlay.hidden)this.#updateOverlayMessage(event);
    if(event.id&&event.userId!==this.userId&&!this.#shouldAnimate(event))this.onActionPresented(event.id);
    // An action may emit messages without ever rolling. Show its first
    // announcement once; subsequent streamed messages update the same notice.
    const hasMessages=(event.messages||[]).some(Boolean);
    const notice=(!event.roll&&message?.type==='actionMessage'&&hasMessages)||
      (!event.roll&&!hasMessages&&changes?.length>0);
    if(notice&&!this.liveActionNotices.has(event.id)){
      this.liveActionNotices.add(event.id);
      if(this.liveActionNotices.size>128)this.liveActionNotices.delete(this.liveActionNotices.values().next().value);
      this.showActionNotice(event);
    }
    if(liveRoll&&event.roll&&!this.liveActionRolls.has(event.id)){this.liveActionRolls.add(event.id);if(this.liveActionRolls.size>128)this.liveActionRolls.delete(this.liveActionRolls.values().next().value);
      const supported=event.groups.length>0&&event.groups.every(group=>DICE_SIDES.includes(group.sides));
      if(supported&&this.#shouldAnimate(event)&&this.animator?.enqueue(event))return;
      if(event.userId===this.userId)this.#lastResult(event);
      this.showTotal(event,false);
    }
  }

  #actionLines(event){
    const lines=[];
    const append=(text,element='span')=>{const node=document.createElement(element);node.textContent=text;lines.push(node);};
    append(event.actionName||event.actionId,'strong');
    if(event.roll){
      const dice=event.groups.map(group=>`${group.count}d${group.sides} [${group.results.join(', ')}]`).join(' · ');
      append(`Результат ${event.rollTotalText??event.roll.total}${dice?` · ${dice}`:''}`);
    }
    if(typeof event.success==='boolean')append(event.success?'Успех':'Провал');
    for(const message of event.messages||[])if(message!==undefined)append(message);
    if(event.objectText)append(event.objectText);
    for(const change of event.changes||[]){
      append(`${this.formatChangeField(change.field)} · ${String(change.before.value)} → ${String(change.after.value)}`);
    }
    return lines;
  }

  #remember(event){
    if(!event||event.sceneId!==this.sceneId||typeof event.id!=='string'||!event.id||this.eventIds.has(event.id)||!Array.isArray(event.results))return false;
    this.events.push(event);this.eventIds.add(event.id);
    if(this.events.length>MAX_ROLL_JOURNAL){const removed=this.events.shift();this.eventIds.delete(removed.id);}
    return true;
  }

  #append(event){
    const wasReading=this.entries.scrollTop>12,oldHeight=this.entries.scrollHeight;
    this.entries.prepend(this.#row(event));
    while(this.entries.children.length>MAX_ROLL_JOURNAL)this.entries.lastElementChild.remove();
    if(wasReading)this.entries.scrollTop+=this.entries.scrollHeight-oldHeight;
    this.#updateCount();
  }

  refreshPresentation(){this.#renderAll();}
  receiveTraceAction(action){if(this.eventIds.has(action.executionId)){this.refreshTrace(action.executionId);return;}const event=this.#actionEvent(action);if(this.#remember(event))this.#append(event);}
  refreshTrace(id){const event=this.events.find(row=>row.id===id);const row=this.entries.querySelector(`[data-event-id="${CSS.escape(id)}"]`);if(event&&row)row.replaceWith(this.#row(event));}
  addOlderActions(actions){const merged=new Map(this.events.map(event=>[event.id,event]));for(const action of actions||[])if(action.executionId&&action.sceneId===this.sceneId&&!merged.has(action.executionId))merged.set(action.executionId,this.#actionEvent(action));this.events=[...merged.values()].sort((a,b)=>a.timestamp<b.timestamp?-1:a.timestamp>b.timestamp?1:0).slice(-MAX_ROLL_JOURNAL);this.eventIds=new Set(this.events.map(event=>event.id));this.#renderAll();}

  #renderAll(){
    const fragment=document.createDocumentFragment();
    for(let i=this.events.length-1;i>=0;i--)fragment.append(this.#row(this.events[i]));
    this.entries.replaceChildren(fragment);this.#updateCount();
  }

  #row(event){
    const row=document.createElement('article');row.className='roll-entry';row.dataset.eventId=event.id;
    const heading=document.createElement('strong');heading.textContent=[event.authorName,event.characterName].filter(Boolean).join(' · ')||'Бросок';
    if(event.actionExecution){
      row.append(heading,...this.#actionLines(event));
      if(this.openTrace?.available(event.id)){const detail=document.createElement('button');detail.type='button';detail.className='journal-trace-open';detail.textContent='Подробности';detail.onclick=e=>{e.stopPropagation();this.openTrace.open(event.id);};row.append(detail);row.classList.add('has-action-trace');row.onclick=()=>this.openTrace.open(event.id);}

      return row;
    }
    const source=document.createElement('span');source.className='roll-source';source.textContent='Ручной бросок';
    const notation=document.createElement('span');notation.className='roll-notation';notation.textContent=`${diceNotation(event)}${modifierText(Number(event.modifier)||0)}`;
    const result=document.createElement('span');result.className='roll-result';result.textContent=`[${event.results.join(', ')}]${modifierText(Number(event.modifier)||0)} = ${numberText(event.total)}`;
    row.append(heading,source,notation,result);return row;
  }

  #setSending(sending){this.submit.disabled=!!sending||!!parseDiceFormula(this.expression.value).error;this.submit.textContent=sending?'Ожидание результата…':'Бросить';}
  #saveChoice(){try{this.storage.setItem('atlas-dice-choice',JSON.stringify({expression:this.expression.value}));}catch{}}
  #lastResult(event){if(event.actionExecution||event.userId!==this.userId)return;this.last.hidden=false;this.last.querySelector('[data-dice-total]').textContent=event.rollTotalText??numberText(event.total);const groups=event.actionExecution?event.groups:diceGroups(event),shown=groups.map(group=>`d${group.sides}: ${(group.results||[]).join(' + ')}`).join(' · ');this.last.querySelector('[data-dice-values]').textContent=`${shown}${modifierText(Number(event.modifier)||0)}`;}
  #updateOverlayMessage(event){
    const text=(event.messages||[]).filter(Boolean).join(' · ');
    let message=this.overlay.querySelector('.dice-overlay-message');
    if(!text){message?.remove();return;}
    if(!message){message=document.createElement('div');message.className='dice-overlay-message';
      if(this.overlay.classList.contains('dice-message-only'))this.overlay.append(message);
      else this.overlay.prepend(message);
    }
    message.textContent=text;
  }
  showObjectReaction(reaction){
    const event=this.events.find(row=>row.id===reaction.executionId);
    if(event&&reaction.text){event.objectText=reaction.text;const row=this.entries.querySelector(`[data-event-id="${CSS.escape(event.id)}"]`);if(row)row.replaceWith(this.#row(event));}
    if(reaction.text)this.showActionNotice({id:reaction.executionId+':reaction',sceneId:reaction.sceneId,userId:this.userId,actionName:reaction.name||'Реакция объекта',messages:[reaction.text]},false);
  }
  showActionNotice(event,notify=true){
    if(!this.sceneId||event.sceneId!==this.sceneId)return;
    if(!this.#shouldAnimate(event)&&event.userId!==this.userId)return;
    clearTimeout(this.overlayTimer);this.overlay.hidden=false;this.overlay.replaceChildren();
    this.overlay.classList.remove('dice-total-animate');
    this.overlay.classList.add('dice-message-only');this.overlayActionID=event.id;
    const title=document.createElement('strong');title.textContent=event.actionName||'Действие';this.overlay.append(title);
    if(typeof event.success==='boolean'){const status=document.createElement('small');status.textContent=event.success?'Успех':'Неудача';this.overlay.append(status);}
    this.#updateOverlayMessage(event);
    if(!(event.messages||[]).some(Boolean)&&event.changes?.length){
      const details=document.createElement('div');details.className='dice-overlay-message';
      details.textContent=event.changes.slice(0,3).map(change=>
        `${this.formatChangeField(change.field)}: ${String(change.before?.value??'—')} → ${String(change.after?.value??'—')}`).join(' · ');
      if(event.changes.length>3)details.textContent+=` · ещё ${event.changes.length-3}`;
      this.overlay.append(details);
    }
    const text=(event.messages||[]).filter(Boolean).join(' · ');
    const duration=Math.min(7000,Math.max(3000,1800+text.length*35));
    if(notify)this.onActionPresented(event.id);
    this.overlayTimer=setTimeout(()=>{this.overlay.hidden=true;this.overlayActionID='';},duration);
  }
  showTotal(event,animated=true){
    if(!this.sceneId||event.sceneId!==this.sceneId)return;
    if(!this.#shouldAnimate(event)&&event.userId!==this.userId)return;
    const current=event.actionExecution?this.events.find(row=>row.id===event.id)||event:event;
    const key=[current.actor?.characterId||'',current.actionId||'',current.source?.itemId||''].join('\0');
    const preview=current.actionExecution?this.actionPreviews.get(key):null;
    clearTimeout(this.overlayTimer);this.overlay.hidden=false;this.overlay.replaceChildren();
    this.overlay.classList.remove('dice-message-only');
    this.overlayActionID=current.actionExecution?current.id:'';
    if(current.actionExecution)this.#updateOverlayMessage(current);
    const total=document.createElement('strong');total.textContent=current.rollTotalText??numberText(current.total);
    const formula=document.createElement('small');formula.className='dice-overlay-formula';formula.textContent=numericRollFormula(current,preview);
    this.overlay.append(total,formula);
    if(typeof current.success==='boolean'){const status=document.createElement('small');status.className='dice-overlay-formula';status.textContent=current.success?'Успех':'Неудача';this.overlay.append(status);}
    this.overlay.classList.remove('dice-total-animate');
    if(animated){void this.overlay.offsetWidth;this.overlay.classList.add('dice-total-animate');}
    if(current.actionExecution)this.onActionPresented(current.id);
    this.overlayTimer=setTimeout(()=>{this.overlay.hidden=true;this.overlayActionID='';},animated?1900:1300);
  }
  #adjustDice(sides,delta){
    const parsed=this.expression.value.trim()?parseDiceFormula(this.expression.value):{groups:[],modifier:0},next=changeDiceCount(parsed,sides,delta);
    if(!next)return;
    this.expression.value=next.expression;
    this.#readExpression();
  }
  #readExpression(){
    const parsed=parseDiceFormula(this.expression.value);
    const message=parsed.error||'';this.expression.setCustomValidity(message);
    this.error.textContent=message||'';this.error.hidden=!message;
    this.error.classList.toggle('dice-error',!!message);
    const blank=!this.expression.value.trim();
    if(!message){this.groups=parsed.groups;this.modifier=parsed.modifier;this.#saveChoice();}
    else if(blank){this.groups=[];this.modifier=0;}
    const counts=new Map();
    for(const group of this.groups)counts.set(group.sides,(counts.get(group.sides)||0)+group.count);
    for(const button of this.diceButtons){
      const sides=Number(button.dataset.dicePick),amount=counts.get(sides)||0;
      const counter=button.querySelector('[data-dice-count]');
      counter.textContent=amount?String(amount):'';
      counter.hidden=!amount;
      button.classList.toggle('active',amount>0);
      button.setAttribute('aria-label',`d${sides}, выбрано ${amount}`);
      button.disabled=!!message&&!blank;
    }
    this.#setSending(this.awaitingManual);return message?null:parsed;
  }
  #updateCount(){this.journalCount.textContent=this.events.length?`(${this.events.length})`:'';}
  #shouldAnimate(event){return this.animation.value==='all'||this.animation.value==='self'&&event.userId===this.userId;}
  #loadAnimationMode(){try{const value=this.storage.getItem('atlas-dice-animation');return ['all','self','off'].includes(value)?value:'all';}catch{return 'all';}}
  #saveAnimationMode(){try{this.storage.setItem('atlas-dice-animation',this.animation.value);}catch{}}
}
