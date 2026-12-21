import {itemStacks,stackHotkey} from '../characters/item-stacks.js';

const slotCount=6;
const dragType='application/x-atlas-action-shortcut';
const actionKey=choice=>JSON.stringify([choice.actionId,choice.sourceId||'',choice.objectId||'']);

export function resolveActionShortcuts(defaults,overrides){
 return Array.from({length:slotCount},(_,index)=>{
  const slot=String(index+1);
  const choice=Object.hasOwn(overrides||{},slot)?overrides[slot]:defaults?.[slot];
  return choice?.actionId?choice:null;
 });
}

export function shortcutSlot(event){
 if(event.defaultPrevented||event.isComposing||event.altKey||event.ctrlKey||event.metaKey||event.shiftKey||
    event.target?.closest?.('input,textarea,select,[contenteditable],[role=textbox]'))return 0;
 const match=/^(?:Digit|Numpad)([1-6])$/.exec(event.code);
 return match&&event.key===match[1]?Number(match[1]):0;
}

export class ActionShortcuts {
 constructor({context,assign,activate}){
  Object.assign(this,{context,assign,activate});
  this.root=document.createElement('div');this.root.className='action-shortcut-slots';
  this.execution=document.createElement('div');this.execution.className='action-shortcut-execution';this.execution.hidden=true;
  this.root.append(this.execution);
  this.dialog=document.createElement('dialog');this.dialog.className='workspace-popup action-shortcut-picker';
  this.dialog.setAttribute('aria-labelledby','actionShortcutPickerTitle');
  this.dialog.innerHTML='<div class="popup-heading"><h2 id="actionShortcutPickerTitle"></h2><button class="popup-close subtle" type="button" aria-label="Закрыть">×</button></div><input type="search" aria-label="Поиск действия" placeholder="Поиск действия"><div class="setup-links"></div>';
  this.title=this.dialog.querySelector('h2');this.search=this.dialog.querySelector('input');this.results=this.dialog.querySelector('.setup-links');
  this.dialog.querySelector('.popup-close').onclick=()=>this.dialog.close();
  this.dialog.addEventListener('close',()=>{this.results.replaceChildren();this.search.oninput=null;});
  document.body.append(this.dialog);
  this.buttons=Array.from({length:slotCount},(_,index)=>{
   const slot=index+1,button=document.createElement('button');
   button.type='button';button.className='action-shortcut-slot';
   button.setAttribute('aria-keyshortcuts',String(slot));
   const key=document.createElement('kbd'),title=document.createElement('strong'),source=document.createElement('small');
   key.textContent=slot;key.setAttribute('aria-hidden','true');
   button.append(key,title,source);button.label=title;button.source=source;
   button.onclick=()=>this.press(slot,true);
   button.oncontextmenu=event=>{event.preventDefault();this.pickAction(slot);};
   button.ondragover=event=>{
    if(!this.drag||!this.canAssign(this.drag.context)||!event.dataTransfer.types.includes(dragType))return;
    event.preventDefault();event.dataTransfer.dropEffect='copy';button.classList.add('action-shortcut-drop');
   };
   button.ondragleave=event=>{if(!button.contains(event.relatedTarget))button.classList.remove('action-shortcut-drop');};
   button.ondrop=event=>{
    if(!this.drag||!event.dataTransfer.types.includes(dragType))return;
    event.preventDefault();event.stopPropagation();
    const {context,choice}=this.drag;this.finishDrag();this.save(context,slot,choice);
   };
   this.root.append(button);return button;
  });
  document.addEventListener('keydown',event=>{
   const slot=shortcutSlot(event);
   if(!slot||document.querySelector('dialog[open]')||!this.root.getClientRects().length)return;
   if(!event.repeat&&this.current?.slots[slot-1])this.press(slot,false);
   if(this.current?.slots[slot-1])event.preventDefault();
  });
  document.addEventListener('click',event=>{if(!this.root.contains(event.target))this.closeExecution();});
  window.addEventListener('keydown',event=>{
   if(event.key!=='Escape'||this.execution.hidden||this.dialog.open)return;
   const button=this.returnFocus;
   this.closeExecution();button?.focus();event.preventDefault();event.stopImmediatePropagation();
  },true);
 }
 closeExecution(){
  if(this.execution.hidden&&!this.execution.childElementCount)return;
  this.execution.hidden=true;this.execution.replaceChildren();this.returnFocus=null;
 }
 reset(){
  this.dialog.close();this.closeExecution();this.finishDrag();
  this.current=this.index=this.available=this.inactive=null;
 }
 sync(context=this.context()){
  if(context?.key!==this.current?.key)this.reset();
  if(!context){this.root.hidden=true;return;}
  this.root.hidden=false;
  const snapshot=context.snapshot;
  const available=snapshot?.effective?.actionSources,inactive=snapshot?.inactiveActionSources;
  if(available!==this.available||inactive!==this.inactive||!this.index){
   this.available=available;this.inactive=inactive;
   this.index=new Map();
   for(const choice of inactive||[])this.index.set(actionKey(choice),false);
   for(const choice of available||[])this.index.set(actionKey(choice),true);
  }
  const slots=resolveActionShortcuts(context.defaults,context.overrides).map(choice=>stackHotkey(snapshot,choice));
  this.current={...context,slots};
  for(const [index,button] of this.buttons.entries()){
   const choice=slots[index],label=this.describe(choice,snapshot);
   const title=choice?label.name:'Свободный слот',source=label?.source||'';
   const unavailable=!!choice&&(choice.objectId?!snapshot||!itemStacks(snapshot).byObject.has(choice.objectId):this.index.get(actionKey(choice))!==true);
   const description=[index+1,title,source,unavailable?'Недоступно':''].filter(Boolean).join(' · ');
   if(button.title!==description){
    button.title=description;button.setAttribute('aria-label',description);
    button.label.textContent=title;button.source.textContent=source;button.source.hidden=!source;
   }
   button.classList.toggle('empty',!choice);button.classList.toggle('unavailable',unavailable);
  }
 }
 describe(choice,snapshot){
  if(!choice)return null;
  const source=choice.sourceId;
  const stack=choice.objectId&&snapshot&&itemStacks(snapshot).byObject.get(choice.objectId);
  const itemName=choice.objectId&&(snapshot?.itemNames?.[stack?.item.id]||snapshot?.hotkeyNames?.['object.'+choice.objectId]||choice.objectId);
  return {name:snapshot?.actions?.[choice.actionId]?.name||snapshot?.hotkeyNames?.['action.'+choice.actionId]||choice.actionId,
   source:itemName?(stack?itemName+' · '+stack.items.length:itemName):source?snapshot?.itemNames?.[source]||source:'врожденное'};
 }
 canAssign(key){const current=this.context();return current?.key===key&&current.canAssign;}
 save(key,slot,choice,inherit=false){
  const current=this.context();
  if(current?.key===key&&current.canAssign)this.assign(current,String(slot),choice,inherit);
 }
 bind(row,snapshot,choice,heading){
  const key=(snapshot.presetMode?'preset:':'character:')+snapshot.characterId;
  const identity=stackHotkey(snapshot,{actionId:choice.actionId,...(choice.sourceId?{sourceId:choice.sourceId}:{})});
  const startDrag=event=>{
   if(!this.canAssign(key)){event.preventDefault();return;}
   event.stopPropagation();
   this.drag={context:key,choice:identity};
   event.dataTransfer.effectAllowed='copy';event.dataTransfer.setData(dragType,'action');
  };
  const endDrag=event=>{event.stopPropagation();this.finishDrag();};
  heading.draggable=true;heading.classList.add('action-shortcut-drag-handle');
  heading.ondragstart=startDrag;heading.ondragend=endDrag;
  row.addEventListener('contextmenu',event=>{
   if(!this.canAssign(key)||event.target.closest('input,textarea,select,[contenteditable]'))return;
   event.preventDefault();event.stopPropagation();
   this.pickSlot(key,identity);
  });
 }
 finishDrag(){
  this.drag=null;
  for(const button of this.buttons)button.classList.remove('action-shortcut-drop');
 }
 openPicker(title,search,render){
  this.title.textContent=title;this.search.hidden=!search;this.search.value='';
  this.search.oninput=render;render();
  if(!this.dialog.open)this.dialog.showModal();
  if(search)this.search.focus();else this.results.querySelector('button')?.focus();
 }
 option(label,run){
  const button=document.createElement('button');button.type='button';button.textContent=label;
  button.onclick=()=>{this.dialog.close();run();};return button;
 }
 pickSlot(key,choice){
  this.sync();
  const current=this.current;
  if(current?.key!==key||!current.canAssign)return;
  const label=this.describe(choice,current.snapshot);
  this.openPicker(label.name+' · '+label.source,false,()=>{
   this.results.replaceChildren(...current.slots.map((previous,index)=>{
    const detail=this.describe(previous,current.snapshot);
    return this.option((index+1)+' · '+(detail?detail.name+' · '+detail.source:'Свободный слот'),()=>this.save(key,index+1,choice));
   }));
  });
 }
 pickAction(slot){
  this.sync();
  const current=this.current;
  if(!current?.canAssign)return;
  const {key,snapshot,slots,defaults,overrides}=current;
  const choices=new Map();
  for(const choice of [...(snapshot?.effective?.actionSources||[]),...(snapshot?.inactiveActionSources||[])]){
   const binding=stackHotkey(snapshot,choice);
   choices.set(actionKey(binding),binding);
  }
  this.openPicker('Горячая клавиша '+slot,true,()=>{
   const query=this.search.value.toLocaleLowerCase().trim(),options=[];
   if(!query){
    if(slots[slot-1])options.push(this.option('Очистить слот',()=>this.save(key,slot,null)));
    if(defaults?.[slot]?.actionId&&Object.hasOwn(overrides||{},slot))options.push(this.option('Вернуть из шаблона',()=>this.save(key,slot,null,true)));
   }
   const count=options.length;
   for(const choice of choices.values()){
    const detail=this.describe(choice,snapshot),label=detail.name+' · '+detail.source;
    if(!label.toLocaleLowerCase().includes(query))continue;
    options.push(this.option(label,()=>this.save(key,slot,choice)));
    if(options.length>=60)break;
   }
   if(count===options.length){
    const empty=document.createElement('p');empty.textContent='Действия не найдены';options.push(empty);
   }
   this.results.replaceChildren(...options);
  });
 }
 press(slot,openEmpty){
  this.sync();
  const current=this.current,choice=current?.slots[slot-1];
  if(!choice){if(openEmpty)this.pickAction(slot);return;}
  this.closeExecution();
  this.returnFocus=this.buttons[slot-1];
  this.activate(current,choice,this.execution,()=>this.closeExecution());
 }
}
