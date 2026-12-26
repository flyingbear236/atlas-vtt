const encoder=new TextEncoder();
const partSize=7500;
export const maxGestureBytes=2*1024*1024;

export function sendEdit(cmd,send){
  // Recover a drag saved by older tabs. A fractional zOrder would break
  // integer decoding on every reconnect. Keep the original receipt identity.
  const p=cmd.elementProperties;
  if(cmd.type==='elementUpdate'&&cmd.element?.id&&p?.layerId&&p.floorId&&Number.isFinite(p.zOrder)&&!Number.isInteger(p.zOrder)){
    const {element,elementProperties,...meta}=cmd;
    return send({...meta,type:'editorElements',editorElements:[{operation:'elementInsert',id:element.id,floorId:p.floorId,layerId:p.layerId,zOrder:Math.ceil(p.zOrder)}]});
  }
 if(!['patchObstacles','editorElements','generationQuery','brushSave','wardrobeApply'].includes(cmd.type)&&!(cmd.type==='npcSpawn'&&cmd.npcSpawn?.placements?.length))return send(cmd);
 const bytes=encoder.encode(JSON.stringify(cmd)),patch=cmd.obstaclePatch;
 const entries=patch?Object.keys(patch.nodes||{}).length+Object.keys(patch.segments||{}).length+(patch.remove?.length||0):0;
 if(bytes.length<=12*1024&&entries<=128)return send(cmd);
 if(bytes.length>maxGestureBytes)return false;
 const count=Math.ceil(bytes.length/partSize),id=cmd.client+'/'+cmd.seq;
 for(let part=0;part<count;part++){
  const data=btoa(String.fromCharCode(...bytes.subarray(part*partSize,(part+1)*partSize)));
  if(!send({type:'editorChunk',editorChunk:{id,part,count,data}}))return false;
 }
 return true;
}

export function historyShortcut(event){
 if(!(event.ctrlKey||event.metaKey)||event.altKey||event.isComposing||event.keyCode===229||event.defaultPrevented)return;
 if(event.target?.isContentEditable||event.target?.closest?.('input,textarea,select,form,dialog,[contenteditable],[role="textbox"],.cm-editor,.monaco-editor'))return;
 if(event.code==='KeyZ')return event.shiftKey?'redo':'undo';
 if(event.code==='KeyY'&&!event.shiftKey)return 'redo';
}

export function queueHistory(queue,history,direction,catalog=false){
 const entry=history?.[direction];
 if(!entry||entry.reason)return false;
 if(entry.confirm&&!confirm(entry.confirm))return false;
 return queue(direction==='undo'?'editorUndo':'editorRedo',{sceneId:history.sceneId,editor:{catalog,id:entry.id,version:history.version}});
}

export function installEditorHistory({state,allowed,queue,toast,walls,areas,busy}){
 const bar=document.getElementById('editorHistory'),buttons=bar.querySelectorAll('button[data-direction]');
 const copy=document.getElementById('recoverDraft');
 let previous=null;
 const local=()=>walls.active&&(walls.chain?.first&&!walls.chain.origin||walls.canRedoVertex())?walls:
  areas.tool&&areas.tool!=='brush'&&(areas.draft()?.points?.length||areas.canRedoVertex())?areas:null;
 const detail=direction=>{
  const verb=direction==='undo'?'Отменить':'Повторить';
  const draft=local();
  if(draft&&direction==='undo'&&!(draft===walls?walls.chain:areas.draft()))return {label:verb,reason:'Нет вершин для отмены'};
  if(draft)return {label:verb+' вершину',reason:direction==='redo'&&!draft.canRedoVertex()?'Нет отменённых вершин':''};
  const item=state()?.editorHistory?.[direction];
  return {label:verb+(item?' · '+item.label+' · '+item.author:''),reason:item?item.reason:direction==='undo'?'Нет правок для отмены':'Нет правок для повтора'};
 };
 function refresh(){
  const hidden=!allowed();
  if(bar.hidden!==hidden)bar.hidden=hidden;
  if(hidden){previous=null;return;}
  const history=state()?.editorHistory,draft=local(),redo=draft?.canRedoVertex();
  const canUndo=!!(draft===walls?walls.chain:areas.draft());
  const legacy=!!state()?.legacyDrafts;
  if(previous&&previous.history===history&&previous.draft===draft&&previous.redo===redo&&previous.canUndo===canUndo&&previous.legacy===legacy)return;
  previous={history,draft,redo,canUndo,legacy};
  for(const button of buttons){
   const d=button.dataset.direction;
   const {label,reason}=detail(d);
   const title=label+' ('+(d==='undo'?'Ctrl+Z':'Ctrl+Y')+')'+(reason?' — '+reason:'');
   if(button.title===title)continue;
   button.title=title;
   button.setAttribute('aria-label',button.title);
   button.setAttribute('aria-disabled',String(!!reason));
  }
  copy.hidden=!legacy;
 }
 function invoke(d){
  if(!allowed())return;
  const draft=local(),reason=detail(d).reason;
  if(reason)return toast(reason);
  if(walls.pending||areas.pending.size||(!draft&&busy()))return toast('Дождитесь подтверждения правки');
  if(draft)draft.historyVertex(d);else queueHistory(queue,state()?.editorHistory,d);
  refresh();
 }
 for(const button of buttons)button.onclick=()=>invoke(button.dataset.direction);
 copy.onclick=()=>{
  const data=state()?.legacyDrafts,f=state()?.currentFloorId;
  if(!data||!allowed()||!confirm('Скопировать прежний общий черновик этого этажа в ваши черновики? Совпадающие черновики будут заменены.'))return;
  if(data.obstacle)walls.importDraft(data.obstacle);
  for(const [kind,d] of Object.entries(data.areas||{})){
   const key=areas.key(f,kind);
   areas.drafts.set(key,structuredClone(d));areas.saveDraft(key);
  }
  refresh();
 };
 window.addEventListener('keydown',e=>{
  const direction=historyShortcut(e);
  if(!direction||!allowed()||document.querySelector('dialog[open]'))return;
  e.preventDefault();e.stopImmediatePropagation();
  if(!e.repeat)invoke(direction);
 },true);
 return refresh;
}
