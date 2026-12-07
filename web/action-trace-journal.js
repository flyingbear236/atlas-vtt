import {outcomeLines} from './action-outcomes.js';

const PAGE_SIZE=100,MAX_ENTRIES=500;

export function actionTraceSummary(event){
 if(!event?.trace||!event.executionId)return null;
 const actionName=event.actionName||event.actionId||'Действие';
 return {
  id:event.executionId,
  sceneId:event.sceneId,
  title:event.modeName?`${actionName} · ${event.modeName}`:actionName,
  actor:event.characterName||event.characterId||'',
  time:event.timestamp||'',
  revision:event.actionRevision||0,
  roll:event.roll||null,
  success:event.success,
  outcomes:event.outcomes||[],
  trace:event.trace,
  messages:event.messages||[],
 };
}

function text(tag,content,cls){const el=document.createElement(tag);if(cls)el.className=cls;el.textContent=String(content??'');return el;}
function line(label,value){const row=document.createElement('div');row.className='action-trace-line';row.append(text('span',label),text('strong',value));return row;}
function section(title,container){const s=document.createElement('section');s.className='action-trace-section';s.append(text('h3',title));container.append(s);return s;}
const stepKinds={consume:'Расход предмета',grant:'Наложение эффекта',roll:'Бросок',calculation:'Вычисление',check:'Проверка',branch:'Ветка',change:'Изменение состояния',effect:'Эффект',skip:'Пропуск',message:'Сообщение'};
const shownValue=value=>value==='true'?'да':value==='false'?'нет':String(value??'—');
export function traceStepTitle(step){return `${stepKinds[step.kind]||step.kind} · ${step.name||'выражение'}`;}
export function traceExpression(formula,inputs){return String(formula||'').replace(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[\p{L}_][\p{L}\p{N}_]*(?:\.[\p{L}_][\p{L}\p{N}_]*)*/gu, token=>Object.hasOwn(inputs||{},token)?`${token} [${inputs[token]}]`:token);}
function renderSteps(trace,container){
 const block=section('Последовательность исполнения',container),reads=new Map((trace.reads||[]).map(row=>[row.path,row]));
 for(const [index,step] of trace.steps.entries()){
  const row=document.createElement('section');row.className='trace-step trace-step-'+step.kind;
  const result=step.before!==undefined?`${shownValue(step.before)} → ${shownValue(step.result)}`:shownValue(step.result);
  row.append(line(`${index+1}. ${traceStepTitle(step)}`,result));
  for(const dice of step.dice||[])row.append(line(`${dice.count}d${dice.sides}`,(dice.results||[]).join(' + ')));
  const expanded=traceExpression(step.formula,step.inputs);if(step.formula)row.append(text('code',expanded,'trace-step-expression'));
  for(const check of step.checks||[])row.append(text('small',check.replace('right operand skipped','правая часть не вычислялась')));
  for(const [path,value] of Object.entries(step.inputs||{})){
   const read=reads.get(path);if(!read||!read.name&&!(read.effects||[]).length&&!read.origin){if(!expanded.includes(`${path} [${value}]`))row.append(line(path,value));continue;}
   const name=read.name?`${path.startsWith('target.')?'Цель: ':''}${read.name} (${path})`:path;
   row.append(line(name,value));
   for(const effect of (read.effects||[]))row.append(line(`effect.${effect.effectId}`,`${valueText(effect.before)} → ${valueText(effect.after)}`));
   for(const effect of (read.origin?.effects||[]))row.append(line(`effect.${effect.effectId}`,`${valueText(effect.before)} → ${valueText(effect.after)}`));
   for(const ignored of [...(read.skipped||[]),...(read.origin?.skipped||[])])row.append(line(`Пропуск effect.${ignored.effectId}`,ignored.reason));
  }
  if(step.truncated)row.append(text('small','Часть входов опущена из-за лимита.'));
  block.append(row);
 }
}
function valueText(value){if(value&&typeof value==='object')return value.value??JSON.stringify(value);return String(value??'—');}

// Keep the window inside the viewport, including after a viewport resize.
export function fitTraceRect(rect,viewportWidth,viewportHeight){
 const margin=8,maxWidth=Math.max(1,viewportWidth-margin*2),maxHeight=Math.max(1,viewportHeight-margin*2);
 const clamp=(n,min,max)=>Math.min(max,Math.max(min,n));
 const width=clamp(rect.width,Math.min(300,maxWidth),maxWidth),height=clamp(rect.height,Math.min(200,maxHeight),maxHeight);
 return {left:clamp(rect.left,margin,Math.max(margin,viewportWidth-margin-width)),top:clamp(rect.top,margin,Math.max(margin,viewportHeight-margin-height)),width,height};
}
function installTraceWindow(panel,header,grip){
 let gesture=null;
 const viewport=()=>({width:document.documentElement.clientWidth,height:document.documentElement.clientHeight});
 const place=rect=>{const view=viewport(),fitted=fitTraceRect(rect,view.width,view.height);Object.assign(panel.style,{left:`${fitted.left}px`,top:`${fitted.top}px`,width:`${fitted.width}px`,height:`${fitted.height}px`,right:'auto',bottom:'auto'});};
 const fit=()=>{if(!panel.hidden&&panel.style.width)place(panel.getBoundingClientRect());};
 const bind=(handle,resize)=>{
  handle.addEventListener('pointerdown',e=>{if(e.button!==0||e.target.closest('button'))return;gesture={id:e.pointerId,x:e.clientX,y:e.clientY,rect:panel.getBoundingClientRect(),resize};handle.setPointerCapture(e.pointerId);e.preventDefault();});
  handle.addEventListener('pointermove',e=>{if(gesture?.id!==e.pointerId)return;const {rect,x,y}=gesture,dx=e.clientX-x,dy=e.clientY-y,view=viewport();if(resize)place({left:rect.left,top:rect.top,width:Math.min(rect.width+dx,view.width-8-rect.left),height:Math.min(rect.height+dy,view.height-8-rect.top)});else place({left:rect.left+dx,top:rect.top+dy,width:rect.width,height:rect.height});});
  const finish=e=>{if(gesture?.id===e.pointerId)gesture=null;};
  for(const name of ['pointerup','pointercancel','lostpointercapture'])handle.addEventListener(name,finish);
 };
 bind(header,false);bind(grip,true);window.addEventListener('resize',fit);return fit;
}

export class ActionTraceJournal {
 constructor(mount=document.body,sendPage=()=>false){
  this.sceneId='';this.enabled=false;this.events=new Map();this.selected='';
  this.sendPage=sendPage;this.historyCursor=0;this.hasMore=false;this.loading=false;this.requestedCursor=0;this.loadedPages=1;
  this.panel=document.createElement('aside');this.panel.className='action-trace-panel';this.panel.hidden=true;this.panel.setAttribute('aria-label','Журнал трассировки действий');
  const header=document.createElement('header');header.className='action-trace-header';header.append(text('strong','Трассировка действий'));
  this.closeButton=document.createElement('button');this.closeButton.type='button';this.closeButton.className='subtle action-trace-close';this.closeButton.textContent='×';this.closeButton.setAttribute('aria-label','Закрыть журнал');header.append(this.closeButton);
  this.detail=document.createElement('div');this.detail.className='action-trace-detail';
  const grip=document.createElement('div');grip.className='action-trace-resize';grip.title='Изменить размер окна';grip.setAttribute('aria-hidden','true');
  this.panel.append(header,this.detail,grip);mount.append(this.panel);this.fitWindow=installTraceWindow(this.panel,header,grip);
  this.closeButton.onclick=()=>this.setOpen(false);
 }
 setContext(sceneId,enabled){
  sceneId=String(sceneId||'');enabled=!!enabled&&!!sceneId;
  if(this.sceneId!==sceneId||this.enabled!==enabled){this.events.clear();this.selected='';this.historyCursor=0;this.hasMore=false;this.loading=false;this.requestedCursor=0;this.loadedPages=1;this.sceneId=sceneId;this.enabled=enabled;this.setOpen(false);this.render();}
 }
 loadMore(){
  if(!this.enabled||!this.hasMore||!this.historyCursor||this.loading)return;
  const cursor=this.historyCursor;
  if(this.sendPage({type:'actionHistoryPage',sceneId:this.sceneId,beforeActionRevision:cursor})===false)return;
  this.loading=true;this.requestedCursor=cursor;this.render();
 }
 openEntry(id,messages){if(!this.enabled||!this.events.has(id))return;this.selected=id;if(messages?.length)this.events.get(id).messages=messages;this.setOpen(true);this.detail.scrollTop=0;}
 setOpen(open){this.panel.hidden=!open||!this.enabled;if(!this.panel.hidden){this.fitWindow?.();this.render();}}
 handle(message){
  if(!this.enabled)return false;
  if((message?.type==='rollHistory'||message?.type==='actionTraceHistory')&&message.sceneId===this.sceneId){
   const next=new Map();for(const event of message.actions||[]){const row=actionTraceSummary(event);if(row&&row.sceneId===this.sceneId)next.set(row.id,row);}
   this.loadedPages=1;this.events=new Map([...next.entries()].slice(-PAGE_SIZE));this.selected=this.events.has(this.selected)?this.selected:[...this.events.keys()].at(-1)||'';
   this.historyCursor=message.actions?.[0]?.actionRevision||0;this.hasMore=!!message.actionHistoryHasMore;this.loading=false;this.requestedCursor=0;
   if(!this.panel.hidden)this.render();return true;
  }
  if(message?.type==='actionHistoryPage'&&message.sceneId===this.sceneId){
   if(!this.loading||message.beforeActionRevision!==this.requestedCursor)return true;
   const rows=[...this.events.values()];
   for(const event of message.actions||[]){const row=actionTraceSummary(event);if(row)rows.push(row);}
   rows.sort((a,b)=>a.revision-b.revision);
   this.loadedPages=Math.min(MAX_ENTRIES/PAGE_SIZE,this.loadedPages+1);
   this.events=new Map(rows.slice(-MAX_ENTRIES).map(row=>[row.id,row]));
   this.historyCursor=message.actions?.[0]?.actionRevision||0;this.hasMore=!!message.actionHistoryHasMore;this.loading=false;this.requestedCursor=0;
   if(!this.panel.hidden)this.render();return true;
  }
  if(message?.type==='actionTrace'){
   const row=actionTraceSummary(message.event);if(!row||row.sceneId!==this.sceneId)return true;
   this.events.delete(row.id);this.events.set(row.id,row);
   // While an older page is in flight, keep a bounded overlap. Otherwise
   // pruning the oldest displayed record would create a gap at the cursor.
   const limit=MAX_ENTRIES;
   let pruned=false;
   while(this.events.size>limit){this.events.delete(this.events.keys().next().value);pruned=true;}
   if(pruned&&!this.loading){
    this.historyCursor=[...this.events.values()].reduce((min,event)=>Math.min(min,event.revision||Infinity),Infinity);
    this.hasMore=true;
   }
   if(!this.selected)this.selected=row.id;
   if(!this.panel.hidden&&(this.selected===row.id||!this.events.has(this.selected)))this.render();return true;
  }
  return false;
 }
 render(){
  if(this.panel.hidden)return;
  this.renderDetail(this.events.get(this.selected));
 }
 renderDetail(entry){
  const container=this.detail;container.replaceChildren();if(!entry)return;
  container.append(text('h2',entry.title));
  if(entry.outcomes?.length){
   const block=section('Исходы',container);
   for(const outcome of entry.outcomes)block.append(...outcomeLines(outcome));
  }
  const messages=(entry.messages||[]).filter(msg=>typeof msg==='string'&&msg.trim());
  if(messages.length){const block=document.createElement('div');block.className='action-trace-messages';for(const msg of messages)block.append(text('p',msg));container.append(block);}
  const trace=entry.trace;
  if(trace.steps?.length)renderSteps(trace,container);
  const legacy=trace.steps?.length?document.createElement('details'):container;
  if(legacy!==container){legacy.className='trace-legacy';legacy.append(text('summary','Дополнительные технические сведения'));container.append(legacy);}
  if(entry.roll){
   const block=section('Бросок',legacy);
   if(trace.rollFormula)block.append(text('code',trace.rollFormula,'action-trace-formula'));
   for(const dice of entry.roll.dice||[])block.append(line(`${dice.count}d${dice.sides}`, (dice.results||[]).join(', ')));
   if(trace.rollBase!==undefined&&trace.rollBase!=='')block.append(line('До эффектов на бросок',trace.rollBase));
   block.append(line('Итог',trace.rollTotal||entry.roll.total));
  }
  if(trace.successFormula){const cond=section('Проверка успеха',legacy);cond.append(text('code',trace.successFormula));if(typeof entry.success==='boolean')cond.append(line('Результат',entry.success?'Успех':'Провал'));}
  if((trace.reads||[]).length){
   const block=section('Прочитанные значения',legacy);
   for(const row of trace.reads){
    const detail=document.createElement('details');detail.className='action-trace-read';
    const summary=document.createElement('summary');summary.append(text('strong',row.name||row.path),text('b',row.value));detail.append(summary);
    detail.append(text('code',row.path));
    if(row.formula)detail.append(text('code',row.formula));
    if(row.initial!==''&&row.initial!==undefined)detail.append(line('До эффектов',row.initial));
    if(row.origin){
      const origin=row.origin;const nested=document.createElement('div');nested.className='action-trace-origin';
      nested.append(line(origin.name||origin.path,origin.current),text('code',origin.path));
      if(origin.initial!==''&&origin.initial!==undefined)nested.append(line('Исходное значение',origin.initial));
      for(const effect of origin.effects||[])nested.append(line(`effect.${effect.effectId} · ${effect.sourceId}`,`${valueText(effect.before)} → ${valueText(effect.after)}`));
      for(const ignored of origin.skipped||[])nested.append(line(`Пропущен effect.${ignored.effectId}`,ignored.reason));
      detail.append(nested);
    }
    for(const effect of row.effects||[]){detail.append(line(`${effect.item?'Предмет '+effect.sourceId:'Персонаж'} · effect.${effect.effectId}`,`${valueText(effect.before)} → ${valueText(effect.after)}`));if(effect.formula)detail.append(text('code',effect.formula));}
    for(const ignored of row.skipped||[])detail.append(line(`Пропущен effect.${ignored.effectId}`,ignored.reason));
    block.append(detail);
   }
  }
  if((trace.effects||[]).length){
   const block=section('Эффекты на действие',legacy);
   for(const effect of trace.effects){const row=document.createElement('div');row.className='action-trace-effect';
    row.append(text('strong',effect.sourceName||effect.sourceId||'У персонажа'),text('small',`effect.${effect.effectId} · ${effect.sourceId}`),line('Изменение',`${effect.before} → ${effect.after}`),text('code',effect.formula));block.append(row);}
  }
  if((trace.skippedOperations||[]).length){const block=section('Пропущенные операции',legacy);for(const op of trace.skippedOperations)block.append(line(op.operation,op.message));}
  if((trace.skipped||[]).length){const block=section('Не применились',legacy);for(const skip of trace.skipped)block.append(line(`effect.${skip.effectId}`,skip.reason));}
  if((trace.variables&&Object.keys(trace.variables).length)){const block=section('Переменные действия',legacy);for(const [name,value] of Object.entries(trace.variables))block.append(line(name,valueText(value)));}
  if((trace.changes||[]).length){const block=section('Изменения после действия',legacy);for(const change of trace.changes)block.append(line([change.instance?.characterId,change.instance?.itemId,change.field].filter(Boolean).join(' · '),`${valueText(change.before)} → ${valueText(change.after)}`));}
  if(typeof entry.success==='boolean')container.append(line('Исход действия',entry.success?'Успех':'Провал'));
  if(trace.truncated)container.append(text('p','Часть подробностей скрыта из-за ограничения размера журнала.','action-trace-empty'));
 }
 destroy(){document.removeEventListener('keydown',this.keyDown);this.panel.remove();}
}
