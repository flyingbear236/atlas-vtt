export function combatShortcut(event){
 if(!event.ctrlKey||!event.altKey||event.metaKey||event.isComposing||event.keyCode===229||event.defaultPrevented)return;
 if(event.target?.isContentEditable||event.target?.closest?.('input,textarea,select,form,dialog,[contenteditable],[role="textbox"],.cm-editor,.monaco-editor'))return;
 if(event.code==='KeyZ')return event.shiftKey?'redo':'undo';
 if(event.code==='KeyY'&&!event.shiftKey)return 'redo';
}

export function combatHead(history,direction){
 const redo=direction==='redo';
 const entry=history?.entries?.[history.cursor-(redo?0:1)];
 const reason=history?.reason||entry?.reason||(entry?'':redo?'Нет отменённых действий':history?.boundary||'Начало боя');
 const title=(redo?'Повторить':'Отменить')+(entry?' · '+entry.label+' · '+entry.author:'');
 return {title,reason,entry};
}

export function queueCombatHistory(queue,state,direction){
 const history=state?.combatHistory;
 const {entry,reason}=combatHead(history,direction);
 if(!entry||reason||state.playerPreview)return false;
 return queue(direction==='undo'?'combatUndo':'combatRedo',{
  sceneId:state.scene.id,combat:{epoch:history.epoch,version:history.version,id:entry.id}
 });
}

export function installCombatHistory({state,allowed,queue,busy,toast}){
 const bar=document.getElementById('combatHistory'),list=bar.querySelector('ol');
 const buttons=bar.querySelectorAll('button'),note=bar.querySelector('small');
 const details=bar.querySelector('details');
 let previous=null;
 details.addEventListener('toggle',renderEntries);
 function refresh(){
  const history=allowed()?state()?.combatHistory:null;
  bar.hidden=!history;
  if(history===previous||history&&history.epoch===previous?.epoch&&history.version===previous.version)return;
  previous=history;
  if(!history){note.textContent='';details.open=false;list.replaceChildren();return;}
  for(const button of buttons){
   const direction=button.dataset.direction;
   const {title,reason}=combatHead(history,direction);
   button.title=title+' (Ctrl+Alt+'+(direction==='undo'?'Z':'Y')+')'+(reason?' — '+reason:'');
   button.setAttribute('aria-label',button.title);
   button.setAttribute('aria-disabled',String(!!reason));
  }
  bar.querySelector('summary').textContent='Бой · '+history.cursor+' / '+history.entries.length;
  const last=history.correction;
  note.textContent=history.reason||history.boundary||(last?(last.redo?'Повторил(а) · ':'Отменил(а) · ')+last.author:'');
  renderEntries();
 }
 function renderEntries(){
  list.replaceChildren();
  const history=previous;
  if(!details.open||!history)return;
  const rows=document.createDocumentFragment();
  history.entries.forEach((item,index)=>{
   const li=document.createElement('li');
   li.textContent=item.label+' · '+item.author;
   if(index>=history.cursor)li.className='undone';
   if(item.reason)li.textContent+=' — '+item.reason;
   rows.prepend(li);
   li.value=index+1;
  });
  list.append(rows);
 }
 function invoke(direction){
  const current=state();
  if(!allowed()||!current?.combatHistory)return;
  if(busy()){toast('Дождитесь подтверждения предыдущей команды');return;}
  const {reason}=combatHead(current.combatHistory,direction);
  if(reason){toast(reason);return;}
  queueCombatHistory(queue,current,direction);
 }
 for(const button of buttons)button.onclick=()=>invoke(button.dataset.direction);
 window.addEventListener('keydown',event=>{
  const direction=combatShortcut(event);
  if(!direction||!allowed()||!state()?.combatHistory||document.querySelector('dialog[open]'))return;
  event.preventDefault();
  if(!event.repeat)invoke(direction);
 },true);
 return refresh;
}
