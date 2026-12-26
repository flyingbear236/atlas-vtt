import {entryKey,rowKey,catalogue,canPlaceSaved,modeFor,saveBeforeRepeating} from './bestiary-explorer.js';
import {libraryParent,libraryBasename} from './library-explorer.js';
import {BLOCKS,esc,ib,btn,icon,labelForMode,menuButton,sep} from './bestiary-layout.js';

const unique=entries=>[...new Map(entries.map(e=>[entryKey(e),e])).values()];
const field=(label,inner)=>'<label class="form-field"><span>'+label+'</span>'+inner+'</label>';
const nameField=(label,value='')=>field(label,'<input name="name" maxlength="80" placeholder="'+label+'" value="'+esc(value)+'" required autofocus>');
const option=(id,label,chosen)=>'<option value="'+esc(id)+'" '+(chosen===id?'selected':'')+'>'+esc(label)+'</option>';
export function folders(data,chosen='',label='Папка'){
 const tree=catalogue(data.entries,data.directories||[],'collection');
 return field(label,'<select name="folder">'+[...tree.nodes.keys()].sort((a,b)=>a.localeCompare(b,'ru')).map(k=>option(k,k||'Коллекция (корень)',chosen)).join('')+'</select>');
}

export class BestiaryActions{
 constructor(panel){this.p=panel;this.o=panel.o;}
 async data(params){
  const scene=this.o.context(),identity=this.o.identity();
  try{
   const data=await this.o.load(undefined,params);
   if(this.o.allowed()&&this.o.context()===scene&&this.o.identity()===identity)return data;
  }catch(e){this.o.toast(e.message);}
 }
 dialog(title,body,primary='Сохранить',sub='',danger=false,setup){
  const scene=this.o.context(),identity=this.o.identity(),el=document.createElement('dialog');
  this.p.menu.hidden=true;this.p.hideTip();this.p.hidePreview();
  el.className='bc-layer';el.setAttribute('aria-label',title);
  el.innerHTML='<div class="modal-overlay"><form class="modal"><div class="modal-head"><div><h2>'+esc(title)+'</h2>'+(sub?'<p>'+esc(sub)+'</p>':'')+'</div>'+ib('closeModal','close','Закрыть')+'</div><div class="modal-body">'+body+'</div><div class="modal-foot"><span class="error"></span>'+btn('closeModal','Отмена','quiet')+'<button type="submit" class="'+(danger?'danger-fill':'primary')+'">'+primary+'</button></div></form></div>';
  document.body.append(el);
  return new Promise(resolve=>{
   const form=el.querySelector('form');
   el.onclose=()=>{
    const result=el.returnValue&&this.o.allowed()&&this.o.context()===scene&&this.o.identity()===identity?new FormData(form):null;
    result?.set('action',el.returnValue);el.remove();resolve(result);
   };
   el.onclick=e=>{
    const act=e.target.closest('[data-act]')?.dataset.act;
    if(e.target===form.parentNode||act==='closeModal')el.close('');
    if(act==='restore')el.close('restore');
   };
   form.onsubmit=e=>{
    e.preventDefault();
    const name=form.elements.namedItem('name');
    if(name&&!name.value.trim()){form.querySelector('.error').textContent='Укажите название.';return;}
    el.close('submit');
   };
   const input=form.querySelector('input[autofocus]');
   if(!input)form.querySelector('button[type=submit]').autofocus=true;
   setup?.(form,el);
   el.showModal();input?.select();
  });
 }
 menu(html,x,y,handle){
  const p=this.p,m=p.menu;p.hideTip();p.hidePreview();
  m.innerHTML=html;m.hidden=false;
  m.style.left=Math.max(4,Math.min(x,innerWidth-m.offsetWidth-5))+'px';
  m.style.top=Math.max(4,Math.min(y,innerHeight-m.offsetHeight-5))+'px';
  m.onclick=ev=>{
   const button=ev.target.closest('button');if(!button)return;
   m.hidden=true;handle(button.dataset.act,button.dataset);
  };
 }
 options(b){
  const {tab,treeVisible,byFloor,flat}=this.p;
  const r=b.getBoundingClientRect();
  let html=menuButton('toggleTree','tree',(treeVisible?'Скрыть':'Показать')+' дерево');
  if(tab==='scene')html+=sep+menuButton('toggleFloors','layers','Группировать по этажам'+(byFloor?' ✓':''))+menuButton('toggleFlat','list','Без папок'+(flat?' ✓':''));
  html+=sep+menuButton('brush','brush','Создать кисть')+menuButton('newFolder','folderAdd','Создать папку')+
   menuButton('newCharacter','person','Создать персонажа')+menuButton('import','upload','Импорт TOML')+sep+menuButton('help','info','Подсказки');
  this.menu(html,r.right-215,r.bottom+3,a=>{
   if(a==='help')this.help();
   else if(a==='brush')this.p.editBrush([]);
   else if(a==='newFolder'&&tab!=='collection'){
    this.p.tab='collection';this.p.rebuild();this.p.save();
    this.run(a);
   }
   else this.run(a,{path:tab==='collection'?this.p.explorer.folder:''});
  });
 }
 help(){
  const kinds=[
   ['person','Сохранённый персонаж','Остаётся в коллекции, когда вы убираете его со сцены.'],
   ['clock','Временный персонаж','Исчезнет вместе с последним токеном. Нажмите ПКМ по значку, чтобы сохранить его.'],
   ['template','Шаблон','Создаёт персонажей по правилам кампании. Двойной щелчок открывает настройки кисти на основе шаблона.'],
   ['brush','Кисть','Перетащите на карту и закрасьте область. ПКМ стирает. Пустой максимум или 0 снимает ограничение кисти.']
  ];
  const legend=kinds.map(([key,title,description])=>'<div class="bc-help-kind"><strong class="card-badge '+key+'">'+icon(key)+title+'</strong><span>'+description+'</span></div>').join('');
  const keys=[
   ['Двойной клик','Открыть чарлист или настроить кисть'],
   ['ПКМ','Действия с карточкой или её значком'],
   ['Ctrl + клик','Добавить к выбору или снять выделение'],
   ['Shift + клик','Выделить диапазон'],
   ['ЛКМ на карте','Щелчок выбирает токен в разделе «На сцене». Тяните токен или выделенную группу, за фон двигайте карту.'],
   ['Ctrl + ЛКМ','Протяните рамку вокруг токенов. С Shift добавьте их к выбору.'],
   ['Ctrl + C / Ctrl + V','Скопировать выбранные токены и вставить независимые копии под курсором'],
   ['Delete','Убрать выбранные токены со сцены'],
   ['V','Переключиться между ладонью и инструментом'],
   ['Пробел / СКМ','Временно двигать карту']
  ];
  return this.dialog('Как пользоваться бестиарием',legend+
   '<div class="bc-help-keys">'+keys.map(([key,action])=>'<kbd>'+key+'</kbd><span>'+action+'</span>').join('')+'</div>'+
   '<p class="bc-help-note">Чтобы собрать кисть, выделите шаблоны и кисти с Ctrl и нажмите ПКМ. В разделе «Игроки» повторный клик по '+icon('people')+' вернёт вас к списку.</p>',
   'Готово','',false,form=>form.querySelector('.modal-foot [data-act=closeModal]').remove());
 }
 status(e,x,y){
  const saved=canPlaceSaved(e);
  this.menu('<div class="menu-title">'+(saved?'Сохранённый персонаж':'Временный персонаж')+'</div>'+
   menuButton('status',saved?'clock':'person',saved?'Сделать временным':'Сохранить в кампании')+
   '<p class="bc-hint">'+(saved?'Исчезнет после удаления последнего токена.':'Сохранится после снятия со сцены.')+'</p>',x,y,()=>saved?this.unsave([e]):this.saveEntry(e));
 }
 async brushCommand(e,act,folder){
  const p=this.p,remove=act==='delete',copy=act==='duplicate';
  try{
   const generation={brushId:e.id,revision:e.revision};
   if(remove){
    if(!await this.dialog('Удалить кисть?','<p>«'+esc(e.name)+'» исчезнет из коллекции. Уже созданные персонажи сохранятся.</p>','Удалить','',true))return;
   }else{
    const base=e.name+' · копия';
    let name=base,i=2;
    if(copy)while(p.data.brushes.some(x=>x.name===name))name=base+' '+i++;
    else{
     const f=await this.dialog('Переименовать кисть',nameField('Название',e.name));if(!f)return;
     name=f.get('name').trim();
    }
    Object.assign(generation,{copy,name,folder:folder??e.folder});
   }
   const result=await p.api.write(remove?'brushDelete':'brushSave',{generation});
   if(!p.opened)return;
   if(remove)p.changed();else p.revealAfterRefresh('collection',generation.folder,['b:'+result.brushId]);
  }catch(err){this.o.toast(err.message);}
 }
 context(ev,selectionEntry){
  const p=this.p,x=p.explorer;if(!p.loaded||ev.target.closest('input'))return;
  ev.preventDefault();
  const e=selectionEntry||p.visible.get(ev.target.closest('[data-card]')?.dataset.card);
  if(!e){
   const path=ev.target.closest('[data-path]')?.dataset.path??x.folder;
   const node=x.tree.nodes.get(path);if(!node)return;
   let html='<div class="menu-title">'+esc(node.name)+'</div>'+menuButton('open','folder','Открыть');
   if(p.tab==='collection')html+=menuButton('newFolder','folderAdd','Создать папку')+(path?sep+menuButton('renameFolder','edit','Переименовать')+menuButton('deleteFolder','trash','Удалить папку','','danger'):'');
   return this.menu(html,ev.clientX,ev.clientY,a=>this.run(a,{path}));
  }
  if(ev.target.closest('[data-act=badge]')&&!e.preset&&!e.brush)return this.status(e,ev.clientX,ev.clientY);
  if(!x.selection.has(rowKey(e)))x.select(e,ev);
  const selected=p.selected(),entries=unique(selected),n=entries.length,c={...e,saved:canPlaceSaved(e)},isScene=p.tab==='scene';
 const header='<div class="menu-title">'+esc(n>1?'Выбрано: '+n:c.name)+'</div>';
 const move=menuButton('contextMove','folder','Переместить');
 if(entries.some(v=>v.brush)){
  const body=n===1?menuButton('edit','edit','Изменить')+menuButton('draw','brush','Рисовать')+sep+
   menuButton('duplicate','people','Дублировать')+menuButton('rename','edit','Переименовать')+move+menuButton('delete','trash','Удалить','','danger'):
   (entries.every(v=>v.brush||v.preset)?menuButton('compose','brush','Создать кисть'):'')+move+menuButton('clear','close','Снять выбор');
  return this.menu(header+body,ev.clientX,ev.clientY,a=>{
   if(a==='clear'){x.clearSelection();return p.syncSelection();}
   if(a==='contextMove')return this.moveDialog(entries);
   if(['draw','edit','compose'].includes(a))return p.editBrush(entries,a);
   return this.brushCommand(e,a);
  });
 }
 const templates=entries.every(v=>v.preset);
 let html=header+(templates?menuButton('compose','brush','Создать кисть')+menuButton('point','pin','Разместить по одному')+menuButton('multiple','people','Создать несколько…')+sep:'')+
 menuButton('contextSheet','book',e.preset?'Открыть шаблон':'Открыть чарлист')+menuButton('contextFloat','float','Открыть в отдельном окне')+sep+
 (entries.every(v=>!v.preset)?menuButton('wardrobe','dress','Подобрать наряд')+menuButton('quick','roll','Сменить наряд')+sep:'')+
 (templates?'':menuButton('contextPlace','clock',labelForMode('copy'),'data-mode="copy"',modeFor(c)==='copy'?'menu-preferred':''))+
 (entries.every(canPlaceSaved)?menuButton('contextPlace','person',labelForMode('link'),'data-mode="link"',modeFor(c)==='link'?'menu-preferred':''):'')+
 (templates?'':menuButton('contextMultiple','people','Создать несколько копий…'))+sep;
 if(isScene){html+=menuButton('contextCenter','search','Центрировать на персонаже')+(c.saved?menuButton('contextUnsave','person','Убрать из коллекции'):menuButton('contextSave','person','Сохранить в коллекции'))+menuButton('contextRename','edit','Переименовать','','','F2')+sep+menuButton('contextRemove','trash','Убрать со сцены','','danger','Del');}
 else{html+=menuButton('contextDuplicate','people','Дублировать в коллекции')+menuButton('contextRename','edit','Переименовать','','','F2')+(c.saved?menuButton('contextMove','folder','Переместить'):menuButton('contextSave','person','Сохранить в коллекции'))+sep+(c.saved?menuButton('contextUnsave','trash','Удалить','','danger','Del'):'');}
  this.menu(html,ev.clientX,ev.clientY,async(a,d)=>{
   switch(a){
    case 'compose':case 'multiple':return p.editBrush(entries,a);
    case 'point':return p.start(entries,'copy');
    case 'wardrobe':case 'quick':return p.fit(entries,a==='quick');
    case 'contextSheet':case 'contextFloat':return p.openSheet(e,a==='contextFloat');
    case 'contextCenter':return this.o.center(e);
    case 'contextPlace':return p.start(entries,d.mode);
    case 'contextMultiple':{
     const max=Math.floor(512/n);
     if(!max)return this.o.toast('Выберите до 512 персонажей');
     const f=await this.dialog('Создать несколько копий',field('Количество персонажей (1–'+max+')','<input name="count" type="number" min="1" max="'+max+'" value="'+Math.min(10,max)+'" required autofocus>'),'Разместить на карте',n===1?e.name:'Выбрано: '+n);
     if(f)p.start(entries,'copy',Number(f.get('count')));return;
    }
    case 'contextRemove':return this.remove(selected);
    case 'contextDuplicate':return this.duplicate(entries);
    case 'contextRename':return this.rename(e);
    case 'contextSave':return this.saveEntry(e);
    case 'contextUnsave':return this.unsave(entries);
    case 'contextMove':return this.moveDialog(entries);
   }
  });
 }
 async moveDialog(entries){
  const f=await this.dialog('Переместить в папку',folders(this.p.data,this.p.explorer.folder,'Папка назначения'),'Переместить',entries.length===1?entries[0].name:'Выбрано · '+entries.length);
  if(f)this.move(entries,f.get('folder'));
 }
 async run(a,{path=this.p.explorer.folder}={}){
  const p=this.p;
  switch(a){
   case 'toggleTree':
    if(p.treeVisible)p.savedTreeScroll=p.explorer.scroller().scrollTop;
    p.treeVisible=!p.treeVisible;return p.filter(true);
   case 'toggleFloors':p.byFloor=!p.byFloor;p.flat=false;break;
   case 'toggleFlat':p.flat=!p.flat;break;
   case 'open':return p.explorer.changeFolder(path);
   case 'import':return this.o.add('presets');
   case 'newCharacter':{
    const f=await this.dialog('Создать персонажа',nameField('Имя')+folders(p.data,path)+field('При перетаскивании','<select name="mode"><option value="link">Размещать сохранённого</option><option value="copy">Создавать независимую копию</option></select>'),'Создать');
    if(f)this.o.queue('characterCreateSaved',{characterName:f.get('name').trim(),collection:{mode:f.get('mode'),folder:f.get('folder')}});
    return;
   }
   case 'newFolder':case 'renameFolder':{
    const rename=a==='renameFolder',base=rename?libraryParent(path):path;
    const f=await this.dialog(rename?'Переименовать папку':'Создать папку',nameField('Название',rename?libraryBasename(path):''),rename?'Сохранить':'Создать');
    if(f)await this.organize(rename?'rename':'create',path,[base,f.get('name').trim()].filter(Boolean).join('/'));return;
   }
   case 'deleteFolder':
    if(await this.dialog('Удалить папку','<p>Папка «'+esc(libraryBasename(path))+'» будет удалена. Её персонажи и вложенные папки перейдут на уровень выше.</p>','Удалить','',true))await this.organize('delete',path);
    return;
   default:return;
  }
  p.save();p.rebuild();
 }
 async organize(operation,path,target='',ids=[]){
  const p=this.p;if(!p.loaded||p.tab!=='collection')return;
  const {revision,registry}=p.data;
  try{
   await this.o.organize({operation,path,target,ids,revision,registry,sceneId:this.o.context(),tab:'collection'});
   p.refresh();
  }catch(e){this.o.toast(e.message);p.changed();}
 }
 move(entries,target){return this.organize('move','',target,unique(entries).map(entryKey));}
 update(e,persistent,collection={},characterName){
  return this.o.queue('characterSetPersistent',{[e.preset?'presetId':'characterId']:e.id,persistent,collection,characterName});
 }
 async rename(e){
  if(e.brush)return this.brushCommand(e,'rename');
  const f=await this.dialog('Переименовать персонажа',nameField('Название',e.name));
  if(f)this.update(e,canPlaceSaved(e),{},f.get('name').trim());
 }
 duplicate(entries,folder,ownerIds=[]){
  for(const e of unique(entries)){
   if(e.brush){this.brushCommand(e,'duplicate',folder);continue;}
   const source=e.preset?{presetId:e.id}:{};
   if(!this.o.queue('characterCreateSaved',{...source,token:{ownerIds},characterName:(e.name.slice(0,72)+' — копия'),collection:{source:e.preset?'':e.id,folder:folder??e.folder??''}}))break;
  }
 }
 dropToCollection(entries,folder,same){
  if(this.p.tab==='collection')return this.move(entries,folder);
  if(!same)return this.duplicate(entries,folder);
  for(const entry of unique(entries))if(!this.update(entry,true,{folder}))break;
 }
 async dropToPlayer(entries,owner,same){
  const session=this.o.identity(),scene=this.o.context(),owners=this.o.owners();
  if(!owners.length)return this.o.toast('В кампании пока нет игроков');
  if(!owner){
   if(owners.length===1)owner=owners[0].id;
   else{
    const form=await this.dialog('Выбрать игрока',field('Игрок','<select name="owner">'+owners.map(m=>option(m.id,m.name)).join('')+'</select>'),'Назначить');
    if(!form)return;
    owner=form.get('owner');
   }
  }
  if(session!==this.o.identity()||scene!==this.o.context()||!this.o.allowed()||!this.o.owners().some(m=>m.id===owner))return;
  const ownerIds=[owner];
  if(!same)return this.duplicate(entries,undefined,ownerIds);
  for(const entry of unique(entries)){
   try{
    const data=entry.preset?null:await this.o.load(undefined,{ownership:entry.id});
    if(session!==this.o.identity()||scene!==this.o.context()||!this.o.allowed())return;
    if(data?.placements?.length){
     for(const placement of data.placements){
      const owners=placement.ownerIds||[];
      if(!owners.includes(owner)&&!this.o.assignPlacedOwner(placement,[...owners,owner],entry.id))return;
     }
    }else if(!this.update(entry,true,{owners:[...new Set([...(entry.ownerIds||[]),owner])]}))return;
   }catch(error){this.o.toast(error.message);return;}
  }
 }
 async saveEntry(e,loaded){
  const data=loaded||this.p.data||await this.data();if(!data)return;
  const f=await this.dialog('Сохранить в коллекции',nameField('Имя персонажа',e.name)+folders(data,e.folder),'Сохранить','Текущее здоровье, предметы и изменения сохранятся.');
  if(f)this.update(e,true,{folder:f.get('folder')},f.get('name').trim());
 }
 async unsave(entries){
  const list=unique(entries).filter(canPlaceSaved);if(!list.length)return;
  const count=list.filter(e=>!e.references).length;
  const msg=(list.length===1?'Удалить «'+list[0].name+'» из коллекции?':'Убрать '+list.length+' персонажей из коллекции?')+(count<list.length?' Токены на сценах и их текущее состояние сохранятся. После удаления последнего токена персонаж исчезнет.':'')+(count?' Без токенов будут удалены из коллекции: '+count+'.':'');
  if(await this.dialog('Убрать из коллекции','<p>'+esc(msg)+'</p>','Убрать','',true))for(const e of list)if(!this.update(e,false))break;
 }
 async remove(entries){
  if(entries.some(e=>e.brush)){
   if(entries.length!==1)return this.o.toast('Удаляйте кисти по одной');
   return this.brushCommand(entries[0],'delete');
  }
  if(this.p.tab!=='scene')return this.unsave(entries);
  if(await this.dialog('Убрать со сцены','<p>Убрать токены со сцены ('+entries.length+')? Несохранённые персонажи исчезнут вместе с последним токеном.</p>','Убрать','',true))this.o.remove(entries);
 }
 async persistence(id,preset=false){
  const data=await this.data(),e=data?.entries.find(x=>!!x.preset===preset&&x.id===id);
  if(e)return canPlaceSaved(e)?this.unsave([e]):this.saveEntry(e,data);
 }
 async settings(id,preset,token){
  const data=await this.data(),e=data?.entries.find(x=>!!x.preset===preset&&x.id===id);
  if(!e)return;
  const src=e.source&&(data.entries.find(x=>entryKey(x)===e.source)||(e.sourceName&&{name:e.sourceName}));
  const owners=token?.ownerIds||e.ownerIds||[],owner=owners[0]||'';
  const placeSaved=canPlaceSaved(e);
  const modes=[['copy','Создавать независимую копию','Новый независимый персонаж'],['link','Размещать сохранённого','Общее состояние на разных сценах']];
  const body='<div class="sheet-modal-settings"><div class="settings-item"><h3>При перетаскивании на карту</h3>'+(placeSaved?modes.map(([mode,t,d])=>'<label class="radio-row"><input type="radio" name="mode" value="'+mode+'" '+(modeFor(e)===mode?'checked':'')+'><span>'+t+'<small class="subtle" style="display:block">'+d+'</small></span></label>').join('')+'<span class="subtle">Ctrl временно меняет способ размещения.</span>':'<p class="subtle">'+saveBeforeRepeating+'</p>')+'</div>'+
   field('Владелец','<select name="owner" '+(e.references&&!token?'disabled':'')+'>'+option('','Ведущий',owner)+this.o.owners().map(m=>option(m.id,m.name,owner)).join('')+'</select>')+
   (src?'<div class="settings-item"><h3>Исходные настройки</h3><span class="subtle">'+esc(src.name)+'</span>'+btn('restore',icon('reset')+' Восстановить настройки блоков')+'</div>':'')+'</div>';
  const f=await this.dialog('Настройки персонажа',body,'Готово');if(!f)return;
  if(f.get('action')==='restore')return this.restore(e,src,e.individual||0,data.registry);
  const mode=f.get('mode'),next=f.get('owner'),edit={};
  if(placeSaved&&mode!==null&&mode!==modeFor(e))edit.mode=mode;
  if(next!==null&&next!==owner){
   const ownerIds=next?[next]:[];
   if(token)this.o.queue('properties',{token:{id:token.id},properties:{ownerIds}});
   else edit.owners=ownerIds;
  }
  if(Object.keys(edit).length)this.update(e,canPlaceSaved(e),edit);
 }
 async restore(e,src,mask,expectedRegistryRevision){
  const body=BLOCKS.map(([key,t],i)=>'<label class="check-line"><input type="checkbox" name="block" value="'+key+'" '+(mask&(1<<i)?'checked':'')+'>'+esc(t)+(mask&(1<<i)?' <span class="subtle">(индивидуально)</span>':'')+'</label>').join('')+'<p class="subtle">Текущее здоровье и расходуемые ресурсы останутся прежними.</p>';
  const f=await this.dialog('Восстановить исходные настройки',body,'Восстановить','Источник: '+src.name);
  if(!f)return;
  const inheritanceBlock=f.getAll('block').join(',');
  if(!inheritanceBlock)return this.o.toast('Выберите хотя бы один блок');
  this.o.queue('characterResetInheritance',{characterId:e.id,expectedRegistryRevision,inheritanceBlock});
 }
 inCollection(id){
  const ctx=this.p.sheetContext;
  return this.o.allowed()&&ctx?.tab==='collection'&&ctx.session===this.o.identity()&&ctx.scene===this.o.context()&&ctx.id===id;
 }
 async confirmChanges(id,bits,preset=false){
  if(!bits||(!preset&&!this.inCollection(id)))return true;
  const result=await this.data({impact:(preset?'p:':'c:')+id,mask:bits});
  if(!result)return false;
  const {receivers,blocked}=result;
  if(!receivers&&!blocked)return true;
  const title=({1:'характеристик',2:'инвентаря',4:'эффектов',8:'полей',16:'изображений'})[bits]||'настроек персонажа';
  const form=new Intl.PluralRules('ru').select(receivers);
  const target=form==='one'?'персонаж':form==='few'?'персонажа':'персонажей';
  return !!await this.dialog('Изменение '+title,'<div class="impact"><p>Изменения получ'+(form==='one'?'ит':'ат')+' <strong>'+receivers+' '+target+'</strong>.</p><p>У '+blocked+(new Intl.PluralRules('ru').select(blocked)==='one'?' персонажа ':' персонажей ')+(bits&(bits-1)?'часть блоков настроена':'этот блок настроен')+' индивидуально.</p></div>');
 }
}
