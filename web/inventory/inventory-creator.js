// GM inventory authoring. Definitions are fetched only when the picker opens;
// the ordinary character watch remains small and only holds owned items.
const reservedProperties=new Set(['id','name','description','tags','primary_tag','actions','effects','equipped','object','effect_overrides','resource_fields']);
const grantLimit=20;
const pluralRules=new Intl.PluralRules('ru');
const typeNames={one:'вид',few:'вида',many:'видов'};

function objectDraftPayload(draft, originalProperties=new Map()) {
 const name=String(draft.name||'').trim();
 if(!name)throw new Error('Укажите название предмета');
 if([...name].length>200)throw new Error('Слишком длинное название');
 const properties={},seen=new Set();
 for(const entry of draft.properties||[]){
  const key=String(entry.name||'').trim(),value=String(entry.value??'');
  if(!/^[A-Za-z][A-Za-z0-9_]{0,63}$/.test(key)||reservedProperties.has(key))throw new Error(`Некорректное имя свойства: ${key}`);
  if(seen.has(key))throw new Error(`Повторяющееся свойство: ${key}`);
  seen.add(key);
  if(originalProperties.get(key)!==value)properties[key]=value;
 }
 const removedProperties=[...originalProperties.keys()].filter(key=>!seen.has(key));
 if(Object.keys(properties).length>24||removedProperties.length>24)throw new Error('За одно сохранение можно изменить до 24 свойств и удалить до 24 свойств');
 const payload={name,description:String(draft.description||''),properties,actions:draft.actions||[],effects:draft.effects||[]};
 if(removedProperties.length)payload.removedProperties=removedProperties;
 if(draft.artworkAssetId!==undefined)payload.artworkAssetId=draft.artworkAssetId;
 return payload;
}

export function inventoryGrantPayload(characterId, selected, count, equipped, draft=null) {
 if(!characterId||!Number.isSafeInteger(count)||count<1||count>grantLimit)throw new Error(`Укажите количество от 1 до ${grantLimit}`);
 if(draft){
  return {type:'characterItemCreate',payload:{characterId,itemCount:count,equipped,objectDraft:objectDraftPayload(draft)}};
 }
 if(!selected)throw new Error('Выберите предмет');
 return {type:'characterItemAdd',payload:{characterId,objectId:selected,itemCount:count,equipped}};
}

export function inventoryBatchPayload(characterId, selected, equipped) {
 const itemGrants=[...selected].map(([objectId,count])=>({objectId,itemCount:Number(count)}));
 if(!characterId||!itemGrants.length)throw new Error('Выберите предметы для выдачи');
 let total=0;
 for(const {objectId,itemCount} of itemGrants){
  if(!objectId||!Number.isSafeInteger(itemCount)||itemCount<1)throw new Error('Укажите количество для каждого выбранного предмета');
  total+=itemCount;
 }
 if(total>grantLimit)throw new Error(`За одну выдачу можно добавить до ${grantLimit} предметов`);
 return {type:'characterItemAdd',payload:{characterId,itemGrants,equipped}};
}

const make=(tag,cls='',text='')=>{const el=document.createElement(tag);if(cls)el.className=cls;if(text)el.textContent=text;return el;};
const field=(title,input)=>{const label=make('label','item-create-field');label.append(make('span','',title),input);return label;};
const inp=(placeholder,type='text')=>{const el=make('input');el.type=type;el.placeholder=placeholder;return el;};
const button=(label,style='subtle')=>{const el=make('button',style,label);el.type='button';return el;};

export function createInventoryCreator({loadCatalog,submit,toast,pickArtwork,artworkPreview,releaseArtwork,editDefinition=null}) {
 const dialog=make('dialog','character-item-create-dialog');
 dialog.setAttribute('aria-labelledby','inventoryCreatorTitle');
 document.body.append(dialog);
 let charId='',catalog=null,revision=0,mode='existing',chosen=null,query='',itemId='';
 let existingOnly=false;
 let template=null,fromMode='existing',newEditor=null,editor=null,generation=0,pending=0;
 const selected=new Map(),rows=new Map(),actionNames=new Map(),effectsById=new Map();
 let equipped=false;
 const header=make('div','item-create-header');
 const title=make('h2');title.id='inventoryCreatorTitle';
 const hint=make('small');
 const head=make('div');head.append(title,hint);
 const closeButton=button('×','subtle item-create-close');closeButton.setAttribute('aria-label','Закрыть');
 closeButton.onclick=close;
 dialog.addEventListener('cancel',event=>{event.preventDefault();close();});
 const tabs=make('div','item-create-tabs');
 for(const [id,label] of [['existing','Существующие'],['new','Новый'],['from-existing','Из шаблона']]){
  const tab=button(label);tab.dataset.mode=id;
  tab.onclick=()=>{mode=id;sync();};
  tabs.append(tab);
 }
 const shortcuts=make('div','item-create-shortcuts');
 for(const [key,change] of [['ЛКМ','+1'],['ПКМ','−1'],['Ctrl','×10']]){
  const step=make('span');
  step.append(make('kbd','',key),' '+change);
  shortcuts.append(step);
 }
 shortcuts.append(make('span','',`До ${grantLimit} шт. за раз`));
 head.append(tabs);
 header.append(head,shortcuts,closeButton);
 const content=make('div','item-create-content');
 const errorMessage=make('p','item-create-error');errorMessage.setAttribute('role','alert');errorMessage.hidden=true;
 const existing=make('div','item-create-existing');
 const search=inp('Поиск предметов','search');search.setAttribute('aria-label','Поиск предметов');search.autocomplete='off';
 search.oninput=()=>{query=search.value.trim().toLocaleLowerCase();renderObjects();syncGrantState();};
 const split=make('div','item-create-split');
 const list=make('div','item-create-list'),preview=make('div','item-create-preview');
 list.setAttribute('role','group');list.setAttribute('aria-label','Список предметов');
 split.append(list,preview);existing.append(search,split);
 const footer=make('div','item-create-footer');
 const summary=make('p','item-create-summary');summary.setAttribute('aria-live','polite');
 const units=make('strong'),types=make('span');
 summary.append('К выдаче: ',units,types);
 const grantControls=make('div','item-create-controls');
 const reset=button('Сбросить','item-create-reset');
 reset.onclick=()=>{clearSelection();showError();};
 const count=inp('1','number');count.min='1';count.max=String(grantLimit);count.step='1';
 const equip=button('','equipment-switch');
 equip.setAttribute('role','switch');equip.setAttribute('aria-checked','false');
 equip.append(make('span','equipment-track'),make('span','','Экипировать'));
 equip.onclick=()=>{equipped=!equipped;equip.setAttribute('aria-checked',String(equipped));};
 const countLabel=field('Количество',count);
 const action=button('Выдать персонажу','primary');
 const editButton=button('Редактировать шаблон');
 editButton.onclick=()=>startEditing();
 const back=button('К каталогу');
 back.onclick=()=>{editor=null;template=null;mode=fromMode;sync();};
 const saveCurrent=button('Сохранить как текущий');
 saveCurrent.title='Применить изменения ко всем экземплярам шаблона';
 const saveNew=button('Сохранить как новый','primary');
 dialog.append(header,content,errorMessage,footer);

 function showError(message=''){
  errorMessage.textContent=message;
  errorMessage.hidden=!message;
 }

 function selectedTotal(){
  let total=0;
  for(const quantity of selected.values())total+=quantity;
  return total;
 }

 function syncGrantState(){
  if(mode==='edit')return;
  if(mode==='from-existing'){action.disabled=!chosen;return;}
  if(mode==='new'){action.disabled=!catalog;return;}
  const total=selectedTotal();
  units.textContent=`${total} шт.`;
  types.textContent=` · ${selected.size} ${typeNames[pluralRules.select(selected.size)]}`;
  shortcuts.classList.toggle('limit',total===grantLimit);
  reset.disabled=action.disabled=!total;
 }

 function updateQuantity(id,flash=false){
  const entry=rows.get(id);
  if(!entry)return;
  const {row,counter,item}=entry,quantity=selected.get(id)||0;
  row.classList.toggle('chosen',quantity>0);
  row.setAttribute('aria-label',`${item.name}, к выдаче ${quantity} шт.`);
  counter.textContent=String(quantity);
  if(flash)counter.animate([{boxShadow:'inset 0 0 0 2px var(--accent)'},{boxShadow:'none'}],{duration:220,easing:'ease-out'});
 }

 function clearSelection(){
  for(const id of selected.keys()){
   selected.delete(id);
   updateQuantity(id);
  }
  syncGrantState();
 }

 function selectObject(item){
  if(chosen===item)return;
  const attribute=mode==='existing'?'aria-current':'aria-pressed';
  rows.get(chosen?.id)?.row.setAttribute(attribute,'false');
  chosen=item;
  rows.get(item.id).row.setAttribute(attribute,'true');
  renderObjectPreview();
 }

 function changeQuantity(item,delta){
  selectObject(item);
  const previous=selected.get(item.id)||0;
  const next=Math.max(0,previous+Math.min(delta,grantLimit-selectedTotal()));
  if(previous===next)return;
  if(next)selected.set(item.id,next);else selected.delete(item.id);
  updateQuantity(item.id,true);
  syncGrantState();
  showError();
 }

 function bindQuantity(row,item){
  row.setAttribute('aria-description','Плюс или стрелка вверх добавляет предмет, минус или стрелка вниз убирает. Ctrl меняет шаг на десять.');
  row.onpointerenter=row.onfocus=()=>selectObject(item);
  row.onclick=event=>changeQuantity(item,event.ctrlKey?10:1);
  row.oncontextmenu=event=>{event.preventDefault();changeQuantity(item,event.ctrlKey?-10:-1);};
  row.onkeydown=event=>{
   const {key,ctrlKey}=event;
   const sign=['+','=','ArrowUp'].includes(key)?1:['-','ArrowDown','Backspace'].includes(key)?-1:0;
   if(sign){
    event.preventDefault();
    changeQuantity(item,sign*(ctrlKey?10:1));
   }else if(ctrlKey&&(key==='Enter'||key===' ')){
    event.preventDefault();
    if(!event.repeat)changeQuantity(item,10);
   }
  };
 }

 function renderObjects(){
  const granting=mode==='existing';
  if(!catalog)return;
  releaseArtwork('item-catalog');list.replaceChildren();rows.clear();
  const objects=catalog.objects.filter(item=>`${item.name} ${item.id} ${item.description||''}`.toLocaleLowerCase().includes(query));
  if(!objects.includes(chosen))chosen=objects[0]||null;
  for(const item of objects){
   const row=button('','item-create-catalog-row');
   row.setAttribute(granting?'aria-current':'aria-pressed',String(chosen===item));
   const main=make('span','item-create-catalog-main'),identity=make('span');
   identity.append(make('strong','',item.name),make('small','',item.id));
   main.append(artworkPreview(item.artworkAssetId,item,'item-catalog'),identity);
   row.append(main);
   const counter=granting?make('span','item-create-counter'):null;
   rows.set(item.id,{row,counter,item});
   if(granting){
    counter.setAttribute('aria-hidden','true');
    row.append(counter);
    bindQuantity(row,item);
    updateQuantity(item.id);
   }else row.onclick=()=>selectObject(item);
   list.append(row);
  }
  if(!objects.length)list.append(make('p','item-create-empty','Предметы не найдены'));
  renderObjectPreview();
 }

 function renderObjectPreview(){
  releaseArtwork('item-catalog-preview');preview.replaceChildren();preview.scrollTop=0;
  const item=chosen;
  if(!item){preview.append(make('p','muted','Выберите предмет из списка'));return;}
  const heading=make('div','item-create-preview-head'), identity=make('div');
  identity.append(make('h3','',item.name),make('small','',`object.${item.id}`));
  heading.append(identity);
  if(mode==='existing'&&!existingOnly)heading.append(editButton);
  preview.append(heading);
  if(item.description)preview.append(make('p','',item.description));
  if(item.properties?.length){preview.append(make('h4','','Свойства'));for(const row of item.properties.slice(0,20))preview.append(make('div','item-create-catalog-detail',`${row.path?.join('.')}: ${row.value}`));}
  if(item.actions?.length){preview.append(make('h4','','Действия'));for(const id of item.actions)preview.append(make('div','item-create-catalog-detail',actionNames.get(id)||id));}
  if(item.effects?.length){preview.append(make('h4','','Эффекты'));for(const id of item.effects){
   const effect=effectsById.get(id),row=make('div','item-create-catalog-detail effect-choice');
   row.append(artworkPreview(effect?.artworkAssetId,effect,'item-catalog-preview','effect.modifier'),document.createTextNode(effect?.name||id));preview.append(row);
  }}
 }

 function grantPicker(label,entries,kind,selected,scope){
  const details=make('details','item-create-grant-picker');
  const summary=make('summary');
  details.append(summary);
  const items=make('div','item-create-grant-items');
  const filter=inp('Найти по имени или ID','search');filter.setAttribute('aria-label',`Поиск: ${label}`);
  const matches=[],checks=new Map();
  const updateSummary=()=>{summary.textContent=`${label} (${items.querySelectorAll('input:checked').length})`;};
  for(const entry of entries){
   const item=make('div','item-create-grant-row');const label=make('label','item-create-grant-label');const check=make('input');check.type='checkbox';check.dataset.kind=kind;check.value=entry.id;
   checks.set(entry.id,check);
   label.append(check);if(kind==='effects')label.append(artworkPreview(entry.artworkAssetId,entry,scope,'effect.modifier'));label.append(make('span','',`${entry.name||entry.id} · ${entry.id}`));item.append(label);
   if(editDefinition){const edit=button('Ред.');edit.title=`Редактировать ${entry.name||entry.id} в рулсете`;edit.onclick=()=>{const request=generation;editDefinition(kind==='actions'?'action':'effect',entry.id,{expectedRevision:revision,onSaved:newRevision=>{if(request===generation&&dialog.open)revision=newRevision;}});};item.append(edit);}
   items.append(item);matches.push({item,label:item.textContent.toLocaleLowerCase()});
  }
  for(const id of selected){const check=checks.get(id);if(check)check.checked=true;}
  items.onchange=updateSummary;
  updateSummary();
  filter.oninput=()=>{const q=filter.value.toLocaleLowerCase();for(const m of matches)m.item.hidden=!m.label.includes(q);};
  details.append(filter,items);
  return {details,read:()=>{
   const checked=new Set([...items.querySelectorAll('input:checked')].map(input=>input.value));
   const retained=selected.filter(id=>checked.delete(id)||!checks.has(id));
   return [...retained,...checked];
  }};
 }

 function buildEditor(item){
  const root=make('div','item-create-new');
  const name=inp('Например, Эликсир силы');name.maxLength=200;name.value=item?.name||'';
  const desc=make('textarea');desc.rows=3;desc.maxLength=4096;desc.value=item?.description||'';
  root.append(field('Название',name),field('Описание',desc));

  const art=make('div','item-create-artwork'),artPreview=make('div');
  const pick=button('Выбрать изображение'),clear=button('Убрать изображение');
  let artwork=item?.artworkAssetId||'';
  const renderArtwork=()=>{
   releaseArtwork();
   artPreview.replaceChildren(artworkPreview(artwork,item));
   clear.disabled=!artwork;
  };
  pick.onclick=async()=>{
   const request=generation;
   try{
    const assetId=await pickArtwork();
    if(assetId&&dialog.open&&request===generation&&root.isConnected){artwork=assetId;renderArtwork();}
   }catch(error){if(dialog.open&&request===generation)showError(error.message);}
  };
  clear.onclick=()=>{artwork='';renderArtwork();};
  art.append(artPreview,pick,clear);root.append(art);

  const attrsHead=make('div','item-create-section-title'),addAttr=button('+ Свойство');
  attrsHead.append(make('strong','','Свойства'),addAttr);
  const attrs=make('div','item-create-attrs'),originalProperties=new Map();
  const addProperty=(key='',value='')=>{
   const row=make('div','item-create-attribute');
   const k=inp('damage');k.maxLength=64;k.value=key;k.setAttribute('aria-label','Имя свойства');
   const v=inp('1d8');v.maxLength=512;v.value=value;v.setAttribute('aria-label','Значение свойства');
   const del=button('×');del.setAttribute('aria-label','Удалить свойство');
   del.onclick=()=>row.remove();row.append(k,v,del);attrs.append(row);
  };
  addAttr.onclick=()=>{if(attrs.children.length<originalProperties.size+24)addProperty();};
  const readOnly=make('div');
  for(const {path,value,editable} of item?.properties||[]){
   if(editable){originalProperties.set(path[0],value);addProperty(path[0],value);}
   else readOnly.append(make('div','item-create-catalog-detail',`${path.join('.')}: ${value}`));
  }
  root.append(attrsHead,attrs);
  if(readOnly.children.length)root.append(readOnly);
  const actions=grantPicker('Действия',catalog.actions,'actions',item?.actions||[]);
  const effects=grantPicker('Эффекты',catalog.effects.filter(e=>e.application.includes('equipment')),'effects',item?.effects||[],item?'item-grants':'new-item-grants');
  const grants=make('div','item-create-grants');grants.append(actions.details,effects.details);if(editDefinition)root.append(make('p','muted','Ред. изменяет общее определение действия или эффекта. Новый предмет сохраняет ссылки на них; для индивидуальных значений используйте свойства предмета.'));root.append(grants);
  return {root,renderArtwork,originalProperties,read:()=>({
   name:name.value,description:desc.value,actions:actions.read(),effects:effects.read(),
   properties:[...attrs.children].map(row=>({name:row.children[0].value,value:row.children[1].value})),
   artworkAssetId:artwork===(item?.artworkAssetId||'')?undefined:artwork
  })};
 }

 function startEditing(){
  const item=chosen;
  if(!item||existingOnly)return;
  fromMode=mode;
  releaseArtwork('item-grants');template=item;editor=buildEditor(item);mode='edit';sync();
  editor.root.querySelector('input').focus();
 }

 function sync(){
  const editing=mode==='edit';
  title.textContent=editing?'Редактировать шаблон':itemId?'Редактировать предмет':'Предметы';
  hint.textContent=editing?
   'Сохранение текущего обновит все экземпляры шаблона.'+(itemId?' Новый шаблон будет назначен выбранному экземпляру.':''):'';
  hint.hidden=!hint.textContent;
  shortcuts.hidden=mode!=='existing'||!!itemId;
  tabs.hidden=editing||!!itemId||existingOnly;
  for(const tab of tabs.children)tab.setAttribute('aria-pressed',String(tab.dataset.mode===mode));
  if(editing){
   content.replaceChildren(editor.root);
   footer.replaceChildren(...(itemId?[]:[back]),saveCurrent,saveNew);
   editor.renderArtwork();
  }else if(mode==='new'&&catalog){
   newEditor??=buildEditor(null);
   content.replaceChildren(newEditor.root);
   newEditor.renderArtwork();
  }else{
   releaseArtwork();
   content.replaceChildren(existing);
   renderObjects();
  }
  if(!editing){
   action.textContent=mode==='from-existing'?'Редактировать выбранный':mode==='new'?'Создать и выдать':existingOnly?'Добавить в шаблон':'Выдать персонажу';
   if(mode!=='from-existing')grantControls.replaceChildren(mode==='new'?countLabel:reset,equip,action);
   footer.replaceChildren(...(itemId?[]:mode==='existing'?[summary,grantControls]:mode==='new'?[grantControls]:[action]));
   syncGrantState();
  }
  content.scrollTop=0;
  showError();
 }

 function send(type,payload){
  if(new TextEncoder().encode(JSON.stringify({type,...payload})).length>16*1024-256)throw new Error('Изменения предмета слишком велики для одной команды');
  const seq=submit(type,payload);
  if(!seq)return;
  pending=seq;
  if(seq instanceof Promise)seq.then(value=>{
   if(pending!==seq)return;
   pending=value;
   if(!value){content.inert=footer.inert=tabs.inert=false;dialog.removeAttribute('aria-busy');}
  });
  dialog.setAttribute('aria-busy','true');
  content.inert=footer.inert=tabs.inert=true;
 }

 action.onclick=()=>{
  if(mode==='from-existing'){startEditing();return;}
  showError();
  try{
   const {type,payload}=mode==='new'
    ? inventoryGrantPayload(charId,'',Number(count.value),equipped,newEditor.read())
    : inventoryBatchPayload(charId,selected,equipped);
   send(type,payload);
  }catch(error){showError(error.message);}
 };

 function saveTemplate(type){
  showError();
  try{
   const objectDraft=objectDraftPayload(editor.read(),editor.originalProperties);
   send(type,{characterId:charId,objectId:template.id,itemId,expectedRegistryRevision:revision,objectDraft});
  }catch(error){showError(error.message);}
 }
 saveCurrent.onclick=()=>saveTemplate('characterItemUpdate');
 saveNew.onclick=()=>saveTemplate('characterItemCopy');

 function close(){
  if(!dialog.open)return;
  generation++;
  dialog.close();releaseArtwork();releaseArtwork('new-item-grants');releaseArtwork('item-grants');releaseArtwork('item-catalog');releaseArtwork('item-catalog-preview');
  catalog=chosen=template=editor=newEditor=null;
  rows.clear();selected.clear();actionNames.clear();effectsById.clear();
  list.replaceChildren();preview.replaceChildren();content.replaceChildren();footer.replaceChildren();
  pending=0;content.inert=footer.inert=tabs.inert=false;dialog.removeAttribute('aria-busy');
 }

 async function open(characterId,source=null,{existingOnly:only=false}={}){
  close();
  const request=++generation;
  existingOnly=only;charId=characterId;itemId=source?.id||'';mode='existing';query='';search.value='';
  count.value='1';equipped=false;equip.setAttribute('aria-checked','false');
  list.replaceChildren(make('p','muted','Загрузка каталога…'));
  sync();
  dialog.showModal();
  try{
   const response=await loadCatalog();
   if(request!==generation)return;
   catalog=response.objectCatalog||{objects:[],actions:[],effects:[]};revision=response.registryRevision;
   for(const action of catalog.actions)actionNames.set(action.id,action.name);
   for(const effect of catalog.effects)effectsById.set(effect.id,effect);
   if(source){
    chosen=catalog.objects.find(item=>item.id===source.objectId);
    if(!chosen)throw new Error('Шаблон предмета не найден');
    startEditing();
   }else{
    sync();
   }
  }catch(error){
   if(request!==generation)return;
   list.replaceChildren(make('p','muted','Не удалось открыть каталог'));
   showError(error.message);
  }
 }

 return {open,close,isOpen:()=>dialog.open,handleCompleted(command,error){
  if(!pending||command.seq!==pending)return;
  pending=0;content.inert=footer.inert=tabs.inert=false;dialog.removeAttribute('aria-busy');
  if(error){showError(error);return;}
  if(command.type==='characterItemAdd'){
   const items=catalog.objects.filter(item=>selected.has(item.id)).map(item=>`${item.name} ×${selected.get(item.id)}`).join(', ');
   const details=items.length>160?`${selectedTotal()} шт.`:items;
   clearSelection();
   toast(`${existingOnly?'Добавлено в шаблон':'Выдано'}: ${details}${command.equipped?' · Экипировано':''}`);
   return;
  }
  const message=command.type==='characterItemUpdate'?'Текущий шаблон сохранён':
   command.type==='characterItemCopy'?'Новый шаблон сохранён':
   `Выдано: ${command.itemCount||1} шт.`;
  close();toast(message);
 }};
}
