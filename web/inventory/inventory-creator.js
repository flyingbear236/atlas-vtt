// GM inventory authoring. Definitions are fetched only when the picker opens;
// the ordinary character watch remains small and only holds owned items.
const reservedProperties=new Set(['id','name','description','tags','primary_tag','actions','effects','equipped','object','effect_overrides','resource_fields']);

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
 if(!characterId||!Number.isSafeInteger(count)||count<1||count>20)throw new Error('Укажите количество от 1 до 20');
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
 if(total>20)throw new Error('За одну выдачу можно добавить до 20 предметов');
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
 let charId='',catalog=null,revision=0,mode='existing',chosen='',query='',itemId='';
 let existingOnly=false;
 let template=null,fromMode='existing',newEditor=null,editor=null,generation=0,pending=0;
 const selected=new Map(),rows=new Map();
 let equipped=false,newCount='1';
 const header=make('div','item-create-header');
 const title=make('h2');title.id='inventoryCreatorTitle';
 const hint=make('small');
 const head=make('div');head.append(title,hint);
 const closeButton=button('×','subtle item-create-close');closeButton.setAttribute('aria-label','Закрыть');
 closeButton.onclick=close;
 dialog.addEventListener('cancel',event=>{event.preventDefault();close();});
 header.append(head,closeButton);
 const tabs=make('div','item-create-tabs');
 for(const [id,label] of [['existing','Существующие'],['new','Новый'],['from-existing','Из шаблона']]){
  const tab=button(label);tab.dataset.mode=id;
  tab.onclick=()=>{mode=id;sync();};
  tabs.append(tab);
 }
 const content=make('div','item-create-content');
 const errorMessage=make('p','item-create-error');errorMessage.setAttribute('role','alert');errorMessage.hidden=true;
 const existing=make('div','item-create-existing');
 const search=inp('Поиск по названию или ID','search');search.setAttribute('aria-label','Поиск предметов');search.oninput=()=>{query=search.value.toLocaleLowerCase();renderObjects();};
 const split=make('div','item-create-split');const list=make('div','item-create-list');const preview=make('div','item-create-preview');split.append(list,preview);existing.append(search,split);
 const footer=make('div','item-create-footer');
 const summary=make('p','item-create-summary');summary.setAttribute('aria-live','polite');
 const grantControls=make('div','item-create-controls');
 const count=inp('1','number');count.value='1';count.min='1';count.max='20';count.step='1';
 count.oninput=()=>{
  if(mode==='new')newCount=count.value;
  else if(selected.has(chosen))selected.set(chosen,count.value);
  syncGrantState();
 };
 const equip=button('','equipment-switch');
 equip.setAttribute('role','switch');equip.setAttribute('aria-checked','false');
 equip.append(make('span','equipment-track'),make('span','','Экипировать'));
 equip.onclick=()=>{equipped=!equipped;equip.setAttribute('aria-checked',String(equipped));};
 const countLabel=field('Количество',count);
 const action=button('Выдать персонажу','primary');
 grantControls.append(countLabel,equip,action);
 const editButton=button('Редактировать шаблон');
 editButton.onclick=()=>startEditing();
 const back=button('К каталогу');
 back.onclick=()=>{editor=null;template=null;mode=fromMode;sync();};
 const saveCurrent=button('Сохранить как текущий');
 saveCurrent.title='Применить изменения ко всем экземплярам шаблона';
 const saveNew=button('Сохранить как новый','primary');
 dialog.append(header,tabs,content,errorMessage,footer);

 function showError(message=''){
  errorMessage.textContent=message;
  errorMessage.hidden=!message;
 }

 function selectedObject(){return catalog?.objects.find(item=>item.id===chosen);}

 function syncGrantState(){
  if(mode==='edit')return;
  if(mode==='from-existing'){action.disabled=!selectedObject();return;}
  if(mode==='new'){action.disabled=!catalog;return;}
  let total=0,valid=true;
  for(const value of selected.values()){
   const number=Number(value);
   if(Number.isSafeInteger(number)&&number>0)total+=number;
   else valid=false;
  }
  summary.textContent=!selected.size?'Отметьте предметы в списке':!valid?'Проверьте количество выбранных предметов':
   total>20?`К выдаче: ${total} шт. · максимум 20`:`К выдаче: ${total} шт.`;
  summary.classList.toggle('limit',!valid||total>20);
  action.disabled=!catalog||!selected.size||!valid||total>20;
 }

 function syncCount(){
  const item=selectedObject();
  count.value=mode==='new'?newCount:(selected.get(chosen)??'');
  count.disabled=mode==='existing'&&!selected.has(chosen);
  count.setAttribute('aria-label',mode==='existing'&&item?`Количество: ${item.name}`:'Количество');
  syncGrantState();
 }

 function selectObject(id){
  rows.get(chosen)?.setAttribute('aria-pressed','false');
  chosen=id;
  rows.get(chosen)?.setAttribute('aria-pressed','true');
  renderObjectPreview();
  syncCount();
 }

 function renderObjects(){
  if(!catalog)return;
  releaseArtwork('item-catalog');list.replaceChildren();rows.clear();
  const objects=catalog.objects.filter(item=>`${item.name} ${item.id} ${item.description||''}`.toLocaleLowerCase().includes(query));
  for(const item of objects){
   const row=button('','item-create-catalog-row');
   row.setAttribute('aria-pressed',String(chosen===item.id));
   row.append(artworkPreview(item.artworkAssetId,item,'item-catalog'),make('strong','',item.name),make('small','',item.id));
   row.onclick=()=>selectObject(item.id);
   rows.set(item.id,row);
   if(mode==='existing'){
    const choice=make('div','item-create-choice');
    const pick=make('label','item-create-pick'), check=inp('','checkbox');
    check.checked=selected.has(item.id);
    check.setAttribute('aria-label',`Выдать: ${item.name}`);
    check.onchange=()=>{
     if(check.checked)selected.set(item.id,'1');else selected.delete(item.id);
     selectObject(item.id);
    };
    pick.append(check);choice.append(row,pick);list.append(choice);
   }else list.append(row);
  }
  if(!objects.length)list.append(make('p','muted','Предметы не найдены'));
 }

 function renderObjectPreview(){
  releaseArtwork('item-catalog-preview');preview.replaceChildren();
  const item=selectedObject();
  if(!item){preview.append(make('p','muted','Выберите определение предмета слева'));return;}
  const heading=make('div','item-create-preview-head'), identity=make('div');
  identity.append(make('h3','',item.name),make('small','',`object.${item.id}`));
  heading.append(identity);
  if(mode==='existing'&&!existingOnly)heading.append(editButton);
  preview.append(heading);
  if(item.description)preview.append(make('p','',item.description));
  if(item.properties?.length){preview.append(make('h4','','Свойства'));for(const row of item.properties.slice(0,20))preview.append(make('div','item-create-catalog-detail',`${row.path?.join('.')}: ${row.value}`));}
  const allActions=new Map(catalog.actions.map(a=>[a.id,a.name]));const allEffects=new Map(catalog.effects.map(a=>[a.id,a]));
  if(item.actions?.length){preview.append(make('h4','','Действия'));for(const id of item.actions)preview.append(make('div','item-create-catalog-detail',allActions.get(id)||id));}
  if(item.effects?.length){preview.append(make('h4','','Эффекты'));for(const id of item.effects){
   const effect=allEffects.get(id),row=make('div','item-create-catalog-detail effect-choice');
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
  const item=selectedObject();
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
   renderObjects();renderObjectPreview();
  }
  if(!editing){
   action.textContent=mode==='from-existing'?'Редактировать выбранный':mode==='new'?'Создать и выдать':'Выдать персонажу';
   footer.replaceChildren(...(itemId?[]:mode==='existing'?[summary,grantControls]:mode==='new'?[grantControls]:[action]));
   syncCount();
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
  catalog=template=editor=newEditor=null;
  rows.clear();selected.clear();
  list.replaceChildren();preview.replaceChildren();content.replaceChildren();footer.replaceChildren();
  pending=0;content.inert=footer.inert=tabs.inert=false;dialog.removeAttribute('aria-busy');
 }

 async function open(characterId,source=null,{existingOnly:only=false}={}){
  close();
  const request=++generation;
  existingOnly=only;charId=characterId;itemId=source?.id||'';mode='existing';query='';search.value='';chosen='';
  newCount='1';equipped=false;equip.setAttribute('aria-checked','false');
  list.replaceChildren(make('p','muted','Загрузка каталога…'));
  sync();
  dialog.showModal();
  try{
   const response=await loadCatalog();
   if(request!==generation)return;
   catalog=response.objectCatalog||{objects:[],actions:[],effects:[]};revision=response.registryRevision;
   chosen=source?.objectId||catalog.objects[0]?.id||'';
   if(source){
    if(!selectedObject())throw new Error('Шаблон предмета не найден');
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
  const total=command.itemGrants?.reduce((sum,item)=>sum+item.itemCount,0)||command.itemCount||1;
  const message=command.type==='characterItemUpdate'?'Текущий шаблон сохранён':
   command.type==='characterItemCopy'?'Новый шаблон сохранён':
   existingOnly?`Добавлено в шаблон: ${total} шт.`:`Выдано: ${total} шт.`;
  close();toast(message);
 }};
}
