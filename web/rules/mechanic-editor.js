import {areaColor,areaColors,areaColorSelect} from './tag-icons.js';
// A single draft can contain an action and any of its referenced effects.
// Only edited fields are sent; server validates and saves the real TOML atomically.
const node=(tag,text='',cls='')=>{const el=document.createElement(tag);el.textContent=text;if(cls)el.className=cls;return el;};
const button=(text,action,cls='subtle')=>{const el=node('button',text,cls);el.type='button';el.onclick=action;return el;};
const key=path=>JSON.stringify(path);
const pathOf=path=>Array.isArray(path)?path:path.split('.');
const starts=(path,prefix)=>prefix.every((p,i)=>path[i]===p);
const phases=[['','Из рулсета / по умолчанию'],['immediate','Сразу'],['turn_start','В начале хода'],['turn_end','В конце хода']];
const yesNo=[['','По умолчанию'],['true','Да'],['false','Нет']];
const costScopes=[['','По настройке каждого ресурса'],['always','В любом режиме'],['combat','Только в пошаговом режиме'],['outside_combat','Только вне пошагового режима']];
const targets=[['','По умолчанию'],['self','Сам персонаж'],['source','Источник / предмет'],['select(character)','Персонаж'],['select(object)','Объект'],['select(point)','Точка на карте'],['select(door)','Дверь']];

export class MechanicDraft {
 constructor(data){this.kind=data.kind;this.id=data.id;this.owner=data.owner;this.rows=new Map((data.fields||[]).map(row=>[key(row.path),row]));this.edits=new Map();this.groups=new Set();}
 row(path){const p=pathOf(path);return this.edits.get(key(p))||this.rows.get(key(p));}
 text(path,raw=false){const row=this.row(path);return row?.raw==null?'':raw?row.raw:row.text;}
 set(path,raw,text=raw){const p=pathOf(path),k=key(p),before=this.rows.get(k);if(raw===before?.raw||raw==null&&!before){this.edits.delete(k);return;}this.edits.set(k,{path:p,raw,text});}
 setText(path,text,raw=false){const p=pathOf(path),before=this.rows.get(key(p));if(text===(raw?before?.raw:before?.text)){this.edits.delete(key(p));return;}this.set(p,text===''?null:raw?text:JSON.stringify(text),text);}
 hasGroup(path){const p=pathOf(path),row=this.row(p);return row?.raw===null?false:this.groups.has(key(p))||!!row||[...this.edits.values()].some(e=>e.raw!=null&&e.path.length>p.length&&starts(e.path,p));}
 showGroup(path){const p=pathOf(path),k=key(p);if(this.edits.get(k)?.raw===null)this.edits.delete(k);this.groups.add(k);}
 removeGroup(path){const p=pathOf(path);for(const [k,e] of this.edits)if(starts(e.path,p))this.edits.delete(k);for(const k of this.groups)if(starts(JSON.parse(k),p))this.groups.delete(k);this.set(p,null);}
 applyEntries(path){const row=this.row(path);return (row?.applyEntries||[]).map(entry=>({...entry}));}
 setApplyEntries(path,entries){
  const p=pathOf(path),k=key(p),original=this.rows.get(k);
  const value=entries.length?`[${entries.map(({path,formula})=>`{ path = ${JSON.stringify(path)}, formula = ${JSON.stringify(formula)} }`).join(', ')}]`:null;
  // Reverting all string pairs restores the exact original TOML representation.
  if(JSON.stringify(entries)===JSON.stringify(original?.applyEntries||[])){this.edits.delete(k);return;}
  this.set(p,value);const edit=this.edits.get(k);if(edit)edit.applyEntries=entries.map(e=>({...e}));
 }
 payload(){return {kind:this.kind,id:this.id,fields:[...this.edits.values()].map(({path,raw})=>({path,value:raw}))};}
}

export function manualAreaEdits(settings){
 const {radiusMeters,durationMs,color,visible,tickAt,retainOnExit}=settings;
 if(!Number.isFinite(radiusMeters)||radiusMeters<=0||!Number.isSafeInteger(durationMs)||!(durationMs===-1||durationMs>0&&durationMs<=9223372036854)||typeof color!=='string'||!areaColors.includes(color.toLowerCase())||!phases.some(([p])=>p===tickAt))throw Error('Проверьте радиус, длительность, цвет и фазу');
 const fields=[['radius_meters',String(radiusMeters),String(radiusMeters)],['duration_ms',String(durationMs),String(durationMs)],['color',JSON.stringify(color),color],['visible',String(!!visible),String(!!visible)],['tick_at',tickAt?JSON.stringify(tickAt):null,tickAt],['retain_on_exit',String(!!retainOnExit),String(!!retainOnExit)]];
 if(settings.blocksVision!==undefined||settings.ignoreObstacles!==undefined||settings.category!==undefined){
  fields.push(['blocks_vision',String(!!settings.blocksVision),String(!!settings.blocksVision)],
   ['ignore_obstacles',String(!!settings.ignoreObstacles),String(!!settings.ignoreObstacles)],
   ['category',settings.category?JSON.stringify(settings.category):null,settings.category||'']);
 }
 if(settings.publicPreview!==undefined)fields.push(['public_preview',String(!!settings.publicPreview),String(!!settings.publicPreview)]);
 if(settings.actions!==undefined){const raw='{ '+Object.entries(settings.actions).map(([k,v])=>JSON.stringify(k)+' = '+String(!!v)).join(', ')+' }';fields.push(['actions',raw,raw]);}
 for(const [k,name] of [['actorEffects','actor_effects'],['targetEffects','target_effects']])if(settings[k]!==undefined){const raw=JSON.stringify(settings[k]);fields.push([name,raw,raw]);}
 if(settings.crossingEffects!==undefined){const raw='['+settings.crossingEffects.map(rule=>'{ '+Object.entries(rule).map(([k,v])=>(k==='previewText'?'preview_text':k)+' = '+JSON.stringify(v)).join(', ')+' }').join(', ')+']';fields.push(['crossing_effects',raw,raw]);}
 const edits=fields.map(([name,raw,text])=>({path:['area_defaults',name],raw,text}));
 if(settings.aura){
  for(const name of ['actions','actor_effects','target_effects','crossing_effects'])edits.push({path:['area_defaults',name],raw:null,text:''});
  const a=settings.aura;
  for(const [name,value] of Object.entries({trigger:a.trigger,triggers:a.triggers,targets:a.targets,include_self:a.includeSelf,repeat:a.repeat,interval_ms:a.intervalMs,grant_seconds:a.grantSeconds,disabled:a.disabled,combat:a.combat,outside:a.outside,continuation:a.continuation,limit:a.limit,priority:a.priority})){
   edits.push({path:['area_defaults','aura',name],raw:value==null?null:JSON.stringify(value),text:value==null?'':Array.isArray(value)?JSON.stringify(value):String(value)});
  }
 }else if(settings.aura===null)edits.push({path:['area_defaults','aura'],raw:null,text:''});
 return edits;
}

export class MechanicEditor {
 constructor({request,allowed,toast=()=>{}}){
  Object.assign(this,{request,allowed,toast});this.drafts=new Map();this.generation=0;this.busy=false;
  this.dialog=node('dialog','','character-item-create-dialog mechanic-editor');this.dialog.setAttribute('aria-label','Редактор механики рулсета');
  this.title=node('h2','Редактор механики');const header=node('header','','item-create-header');header.append(this.title,button('×',()=>this.close()));
  this.tabs=node('nav','','item-create-tabs');this.body=node('div','','item-create-content mechanic-editor-body');this.error=node('p','','item-create-error');this.error.setAttribute('role','alert');this.error.hidden=true;
  this.saveButton=button('Сохранить в рулсет',()=>this.save(),'primary');const footer=node('footer','','item-create-footer');footer.append(button('Закрыть',()=>this.close()),this.saveButton);
  this.dialog.append(header,this.tabs,this.body,this.error,footer);document.body.append(this.dialog);
  this.dialog.addEventListener('cancel',e=>{e.preventDefault();this.close();});
 }
 showError(error=''){this.error.textContent=error?.message||String(error);this.error.hidden=!error;}
 dirty(){return [...this.drafts.values()].some(d=>d.edits.size);}
 close(force=false){if(!this.dialog.open)return false;if(!force&&(this.busy||this.dirty()&&!confirm('Несохранённые изменения будут потеряны. Закрыть?')))return false;this.generation++;this.dialog.close();this.busy=false;this.drafts.clear();this.onSaved=null;this.body.replaceChildren();this.tabs.replaceChildren();this.showError();return true;}
 setBusy(busy){this.busy=busy;this.body.inert=this.tabs.inert=busy;this.saveButton.disabled=busy||!this.dirty();this.dialog.setAttribute('aria-busy',String(busy));}
 async open(kind,id,{manualDefaults=null,expectedRevision=null,onSaved=null}={}){
  if(!this.allowed()||!id||this.dialog.open&&!this.close())return false;
  this.drafts.clear();this.catalog=null;this.revision=null;this.expectedRevision=expectedRevision;this.onSaved=onSaved;this.active='';this.title.textContent='Редактор механики рулсета';this.body.textContent='Загрузка…';this.showError();this.dialog.showModal();
  const draft=await this.load(kind,id);
  if(!draft)return false;
  if(manualDefaults){try{for(const edit of manualAreaEdits(manualDefaults))draft.set(edit.path,edit.raw,edit.text);}catch(error){this.showError(error);}}
  this.render();return true;
 }
 async load(kind,id){
  if(!this.allowed()||this.busy)return null;const k=`${kind}.${id}`;
  if(this.drafts.has(k)){this.active=k;this.render();return this.drafts.get(k);}
  if(this.drafts.size>=16){this.showError('За один раз можно редактировать до 16 определений');return null;}
  const request=this.generation;this.setBusy(true);this.showError();
  try{
   const query=new URLSearchParams({kind,id,catalog:this.catalog?'0':'1'});
   const data=await this.request(`/api/definitions/mechanic?${query}`);
   if(request!==this.generation||!this.dialog.open||!this.allowed())return null;
   if((this.revision??this.expectedRevision??data.registryRevision)!==data.registryRevision)throw Error('Рулсет изменился. Откройте актуальный редактор заново.');
   this.revision=data.registryRevision;this.catalog??={effects:data.effects||[],stats:data.stats||[]};
   const draft=new MechanicDraft(data);this.drafts.set(k,draft);this.active=k;this.render();return draft;
  }catch(error){if(request===this.generation)this.showError(error);return null;}
  finally{if(request===this.generation)this.setBusy(false);}
 }
 // Store the original TOML literal for untouched fields, not a coerced JS number.
 field(parent,draft,path,label,{type='text',options=null,placeholder='',list=null,link=false}={}){
  const row=node('div','','mechanic-field'),caption=node('span',label),control=type==='color'?areaColorSelect():node(options?'select':type==='textarea'?'textarea':'input');
  const raw=type==='raw'||type==='boolean'||type==='number';let value=draft.text(path,raw);
  if(options){for(const [v,name] of options){const option=node('option',name);option.value=v;control.append(option);}if(value&&!options.some(([v])=>v===value)){const option=node('option',value);option.value=value;control.append(option);}}
  else if(type==='color'){value=areaColor(value);}
  else if(type==='textarea'){control.rows=3;}
  else{control.type='text';control.spellcheck=false;control.placeholder=placeholder;}
  control.value=value;control.setAttribute('aria-label',label);
  if(list){const dl=node('datalist');dl.id=`mechanic-suggest-${this.listIndex++}`;for(const choice of list){const option=node('option');option.value=choice.id;option.label=choice.name;dl.append(option);}control.setAttribute('list',dl.id);row.append(dl);}
  const changed=()=>{draft.setText(path,control.value,raw);this.saveButton.disabled=this.busy||!this.dirty();this.updateTabMarks();};
  control.oninput=changed;control.onchange=changed;
  row.append(caption,control);parent.append(row);
  if(type==='color')row.append(button('Сбросить',()=>{draft.set(path,null);this.render();}));
  if(link)row.append(button('Редактировать этот эффект',()=>{const ref=control.value;if(!ref.startsWith('effect.')){this.showError('Выберите эффект');return;}void this.load('effect',ref.slice(7));}));
  return control;
 }
 group(parent,draft,path,title,build,{always=false,hint=''}={}){
  const section=node('section','','mechanic-section'),head=node('div','','mechanic-section-head');head.append(node('h3',title));section.append(head);parent.append(section);
  if(!always&&!draft.hasGroup(path)){head.append(button('Добавить',()=>{draft.showGroup(path);this.render();}));return;}
  if(!always)head.append(button('Убрать',()=>{draft.removeGroup(path);this.render();}));
  if(hint)section.append(node('small',hint,'muted'));build(section);
 }
 applyFields(parent,draft,prefix){this.group(parent,draft,prefix,'Изменения характеристик / полей',box=>{
  const entries=draft.applyEntries(prefix);
  const store=()=>{draft.setApplyEntries(prefix,entries);this.saveButton.disabled=this.busy||!this.dirty();this.updateTabMarks();};
  const list=node('div','','mechanic-section');box.append(list);
  const render=()=>{list.replaceChildren();
   entries.forEach((entry,index)=>{
    const row=node('section','','mechanic-section'),head=node('div','','mechanic-section-head');head.append(node('h4',`Изменение ${index+1}`));
    const move=delta=>{const next=index+delta;if(next<0||next>=entries.length)return;[entries[index],entries[next]]=[entries[next],entries[index]];store();render();};
    const up=button('Выше',()=>move(-1)),down=button('Ниже',()=>move(1));up.disabled=index===0;down.disabled=index===entries.length-1;
    head.append(up,down,button('Удалить',()=>{entries.splice(index,1);store();render();}));row.append(head);
    for(const [key,caption,placeholder] of [['path','Куда записать','target.stat.hp.current'],['formula','Новое значение / формула','value - 5']]){
     const field=node('label','','mechanic-field'),input=node('input');input.type='text';input.spellcheck=false;input.value=entry[key];input.placeholder=placeholder;input.setAttribute('aria-label',caption);
     if(key==='path'){const dl=node('datalist');dl.id=`mechanic-suggest-${this.listIndex++}`;for(const choice of this.catalog.stats||[]){const o=node('option');o.value=choice.id;o.label=choice.name;dl.append(o);}input.setAttribute('list',dl.id);field.append(dl);}
     input.oninput=()=>{entry[key]=input.value;store();};field.append(node('span',caption),input);row.append(field);
    }
    list.append(row);
   });
   const add=button('Добавить изменение',()=>{entries.push({path:'',formula:''});store();render();});add.disabled=entries.length>=16;list.append(add);
  };render();
 },{hint:'До 16 операций в порядке списка. value — текущее записываемое значение; остальные ссылки и переменные используют снимок действия.'});}
 grantFields(parent,draft,prefix){this.group(parent,draft,prefix,'Наложение эффекта',box=>{
  this.field(box,draft,`${prefix}.effect`,'Эффект',{list:this.catalog.effects,link:true});
  this.field(box,draft,`${prefix}.duration`,'Длительность, секунды / выражение',{type:'raw',placeholder:'12 или "stat.duration"'});
 });}
 auraFields(parent,draft,prefix,allowAction){
  this.group(parent,draft,prefix,'Круговая аура',box=>{
   this.field(box,draft,prefix+'.trigger','Воздействие',{options:[['','Выберите режим'],['inside','Пока внутри'],['enter','При входе'],['exit','При выходе'],['turn_start','В начале хода цели'],['turn_end','В конце хода цели']]});
   this.field(box,draft,prefix+'.triggers','Несколько событий (вместо одиночного)',{type:'raw',placeholder:'["enter", "inside"]'});
   this.field(box,draft,prefix+'.targets','Цели',{options:[['','По умолчанию'],['opposite','Игрок ↔ NPC'],['players','Игроки'],['npc','NPC'],['all','Все допустимые']]});
   this.field(box,draft,prefix+'.include_self','Включая источник',{type:'boolean',options:yesNo});
   this.field(box,draft,prefix+'.repeat','Повтор на одну цель',{options:[['','По умолчанию'],['each','Каждый раз'],['once','Один раз за срок ауры'],['interval','С интервалом']]});
   this.field(box,draft,prefix+'.interval_ms','Интервал (мс; inside — периодические тики)',{type:'number',placeholder:'6000'});
   this.field(box,draft,prefix+'.grant_seconds','Модификатор при входе или выходе (с)',{type:'number',placeholder:'12 или -1'});
   this.field(box,draft,prefix+'.disabled','Отключить вне боя',{type:'boolean',options:yesNo});
   this.field(box,draft,prefix+'.combat','В бою',{options:[['','По умолчанию'],['auto','Автоматически'],...(allowAction?[['manual','Запросить бросок']]:[]),['off','Отключено']]});
   this.field(box,draft,prefix+'.outside','Вне боя',{options:[['','Автоматически'],['off','Отключено'],...(allowAction?[['start_combat','Начать бой и запросить бросок']]:[])]});
   this.field(box,draft,prefix+'.continuation','После проверки',{options:[['','Продолжить'],['stop','Остановить'],['choice','Спросить автора манёвра']]});
   this.field(box,draft,prefix+'.limit','Лимит на цель',{options:[['','Без лимита'],['turn','Раз за текущий ход'],['round','Раз за раунд']]});
   this.field(box,draft,prefix+'.priority','Приоритет на одной границе',{type:'number',placeholder:'0'});
   if(allowAction)this.field(box,draft,prefix+'.action','Проверка вместо эффекта',{placeholder:'action.save'});
  },{hint:(allowAction?'Цель действия — сам персонаж. На входе, выходе или границе хода вместо эффекта можно вызвать внутреннее действие self без этапов и стоимости, от лица получателя. ':'Источник — выбранный токен. ')+
   'Укажите режим. Пока внутри действует эффект области; для периодического эффекта interval_ms запускает тики отдельно для каждой цели. Вне боя взаимодействия NPC с NPC исключены. При входе и выходе изменение ресурса применяется один раз, а модификатор требует длительности. По умолчанию воздействию мешают преграды обзора, при выборе категории учитываются преграды этой категории.'});
 }
 areaFields(parent,draft,prefix){this.group(parent,draft,prefix,'Площадь воздействия',box=>{
  const shape=this.field(box,draft,`${prefix}.shape`,'Форма',{options:[['','Выберите форму'],['circle','Круг'],['cone','Конус'],['line','Линия'],['square','Квадрат']]});
  this.field(box,draft,`${prefix}.radius.formula`,'Формула размера (радиус, длина или половина стороны)',{placeholder:'3 или source.blast_radius'});
  const angle=this.field(box,draft,`${prefix}.angle_deg`,'Угол конуса (°)',{type:'number',placeholder:'От 0 до 180, исключая 0'});
  const width=this.field(box,draft,`${prefix}.width_m`,'Ширина линии (м)',{type:'number',placeholder:'1.524 для 5 футов'});
  const refreshShape=()=>{
   angle.parentElement.hidden=shape.value!=='cone';
   width.parentElement.hidden=shape.value!=='line';
  };
  const storeShape=shape.onchange;
  shape.onchange=()=>{
   refreshShape();
   for(const field of [angle,width])if(field.parentElement.hidden&&field.value){field.value='';field.onchange();}
   storeShape();
  };
  refreshShape();
  this.field(box,draft,`${prefix}.radius.unit`,'Единица',{options:[['','Выберите единицу'],['m','м'],['cm','см'],['ft','фут']]});
  this.field(box,draft,`${prefix}.mode`,'Режим',{options:[['','Длительная область (по умолчанию)'],['persistent','Длительная область'],['instant','Однократная область']]});
  this.field(box,draft,`${prefix}.duration`,'Длительность, секунды / выражение',{type:'raw',placeholder:'18 или -1'});
  this.field(box,draft,`${prefix}.effect`,'Эффект области',{list:this.catalog.effects,link:true});
  this.grantFields(box,draft,`${prefix}.grant`);
  this.auraFields(box,draft,prefix+'.aura',true);
  this.field(box,draft,`${prefix}.color`,'Цвет',{type:'color'});
  this.field(box,draft,`${prefix}.visible`,'Видимость для игроков',{type:'boolean',options:yesNo});
  this.field(box,draft,`${prefix}.tick_at`,'Срабатывание периодического эффекта',{options:phases});
  this.field(box,draft,`${prefix}.blocks_vision`,'Блокирует зрение',{type:'boolean',options:yesNo});
  this.field(box,draft,`${prefix}.category`,'Категория распространения');
  this.field(box,draft,`${prefix}.ignore_obstacles`,'Игнорировать препятствия',{type:'boolean',options:yesNo});
  this.field(box,draft,`${prefix}.public_preview`,'Публичная подсказка прицеливания',{type:'boolean',options:yesNo});
  this.field(box,draft,`${prefix}.actions`,'Блокируемые категории действий (TOML)',{type:'raw'});
  this.field(box,draft,`${prefix}.crossing_effects`,'Эффекты пересечения (TOML)',{type:'raw'});
  this.field(box,draft,`${prefix}.actor_effects`,'Эффекты на исполнителя (TOML)',{type:'raw'});
  this.field(box,draft,`${prefix}.target_effects`,'Эффекты на цель (TOML)',{type:'raw'});
  this.field(box,draft,`${prefix}.retain_on_exit`,'Сохранять эффект после выхода',{type:'boolean',options:yesNo});
 },{hint:'Для длительной области — effect и duration. Для однократной — effect либо grant; фаза и сохранение после выхода применимы только к длительной области.'});}
 consequences(parent,draft,prefix=''){
  const at=name=>prefix?`${prefix}.${name}`:name;
  this.field(parent,draft,at('message'),'Сообщение',{type:'textarea'});
  this.field(parent,draft,at('door'),'Состояние двери',{options:[['','Не изменять'],['open','Открыть'],['close','Закрыть']]});
  this.field(parent,draft,at('consume'),'Расход источника',{options:[['','Не расходовать'],['source','Расходовать предмет-источник']]});
  this.applyFields(parent,draft,at('apply'));this.grantFields(parent,draft,at('grant'));this.areaFields(parent,draft,at('area'));
 }
 actionFields(draft){const box=this.body;
  this.field(box,draft,'target','Цель',{options:targets});this.field(box,draft,'roll','Формула броска',{placeholder:'1d20 + stat.attack'});
  this.field(box,draft,'outcomes','Именованные исходы (TOML, первый подходящий)',{type:'raw',placeholder:'[{ id = "hit", name = "Попадание", when = "roll >= target.stat.ac", message = "Попадание" }, { id = "miss", name = "Промах", animation = "miss" }]'});
  this.field(box,draft,'cost','Стоимость действия (TOML)',{type:'raw',placeholder:'{ ap = 1, mana = 2 }'});
  this.field(box,draft,'reaction','Подготовленная реакция (TOML)',{type:'raw',placeholder:'{ trigger = "appearance", radius = 12, min_radius = 3, angle = 90, targets = "all", target_when = "target.stat.team != stat.team", only = true, visibility = true, uses = 1, reserve_cost = true, prepare_cost = { ap = 1 } }'});
  this.field(box,draft,'modes','Способы выполнения (TOML)',{type:'raw',placeholder:'{ normal = { name = "Обычный", cost = { time = 1 } }, quick = { name = "Быстрый", when = "stat.trained", cost = { stamina = 2 } } }'});
  this.field(box,draft,'steps','Этапы выполнения (TOML)',{type:'raw',placeholder:'[{ id = "test", kind = "roll", name = "Проверка", formula = "1d6", next = "outcome" }, { id = "outcome", kind = "branch", cases = [{ id = "slip", when = "result.test <= 2", name = "Срыв", color = "#AA66CC", message = "Опора подвела", next = "done" }], otherwise = { id = "balanced", name = "Устойчиво", next = "done" } }, { id = "done", kind = "finish" }]'});
  this.field(box,draft,'spatial','Пространственная проверка',{type:'boolean',options:yesNo});
  this.field(box,draft,'spatial_category','Категория действия');
  this.field(box,draft,'threat','Вызывает панику у NPC',{type:'boolean',options:[['','Авто (action.shoot или projectile)'],['true','Да'],['false','Нет']]});
  this.field(box,draft,'ignore_spatial','Игнорировать препятствия и области',{type:'boolean',options:yesNo});
  this.field(box,draft,'ignore_obstacle_presets','Игнорируемые пресеты (TOML)',{type:'raw'});
  this.field(box,draft,'ignore_area_categories','Игнорируемые категории областей (TOML)',{type:'raw'});
  this.field(box,draft,'call_only','Внутреннее поддействие',{type:'boolean',options:yesNo});
  this.field(box,draft,'cost_scope','Когда списывать стоимость',{options:costScopes});
  this.field(box,draft,'var','Переменные (TOML)',{type:'raw'});
  this.group(box,draft,'range','Дальность',section=>{this.field(section,draft,'range.formula','Формула');this.field(section,draft,'range.unit','Единица',{options:[['','Выберите единицу'],['m','м'],['cm','см'],['ft','фут']]});});
  this.group(box,draft,'direct','Основной результат',section=>this.consequences(section,draft),{always:true});
 }
 effectFields(draft){const box=this.body,periodic=draft.text('kind')==='periodic';
  box.append(node('p',periodic?'Периодический эффект изменяет значение при срабатывании.':'Модификатор влияет на вычисляемое значение, пока эффект активен.','muted'));
  this.field(box,draft,'application','Способы применения (список TOML)',{type:'raw',placeholder:'["character", "action", "area", "equipment"]'});
  this.field(box,draft,'threat','Вызывает панику у получателя',{type:'boolean',options:[['','По умолчанию (нет)'],['true','Да'],['false','Нет']]});
  if(periodic){
   this.field(box,draft,'apply.path','Изменяемая характеристика / поле',{list:this.catalog.stats,placeholder:'target.stat.hp.current'});
   this.field(box,draft,'apply.formula','Новое значение / формула',{placeholder:'value + 5'});
   this.field(box,draft,'tick_at','Срабатывание',{options:phases});
   this.field(box,draft,'tick_interval','Интервал, секунды (не для немедленного эффекта)',{type:'raw'});
  }else{
   this.field(box,draft,'target','Цели модификатора (строка или список TOML)',{type:'raw',placeholder:'"stat.strength"'});
   this.field(box,draft,'formula','Формула модификатора',{placeholder:'target + 2'});
   this.field(box,draft,'when','Условие');this.field(box,draft,'priority','Приоритет',{type:'raw'});
   this.field(box,draft,'scope','Область действия',{options:[['','По умолчанию'],['actor','Персонаж'],['source','Источник']]});
   this.field(box,draft,'stack','Наложение',{options:[['','По умолчанию'],['repeat','Повторяется'],['unique','Уникальный']]});
  }
  this.group(box,draft,'area_defaults','Настройки ручного размещения области',section=>{
   this.auraFields(section,draft,'area_defaults.aura',false);
   this.field(section,draft,'area_defaults.radius_meters','Радиус (м)',{type:'number',placeholder:'3'});
   this.field(section,draft,'area_defaults.duration_ms','Длительность (мс, −1 бессрочно)',{type:'number',placeholder:'18000'});
   this.field(section,draft,'area_defaults.color','Цвет',{type:'color'});
   this.field(section,draft,'area_defaults.visible','Видимость для игроков',{type:'boolean',options:yesNo});
   this.field(section,draft,'area_defaults.blocks_vision','Блокировать зрение',{type:'boolean',options:yesNo});
   this.field(section,draft,'area_defaults.category','Категория распространения');
   this.field(section,draft,'area_defaults.ignore_obstacles','Игнорировать препятствия',{type:'boolean',options:yesNo});
   this.field(section,draft,'area_defaults.public_preview','Публичная подсказка прицеливания',{type:'boolean',options:yesNo});
   this.field(section,draft,'area_defaults.actions','Категории действий (TOML)',{type:'raw'});
   this.field(section,draft,'area_defaults.crossing_effects','Эффекты пересечения (TOML)',{type:'raw'});
   this.field(section,draft,'area_defaults.actor_effects','Эффекты на исполнителя (TOML)',{type:'raw'});
   this.field(section,draft,'area_defaults.target_effects','Эффекты на цель (TOML)',{type:'raw'});
   if(periodic)this.field(section,draft,'area_defaults.tick_at','Срабатывание',{options:phases});
   this.field(section,draft,'area_defaults.retain_on_exit','Сохранять после выхода',{type:'boolean',options:yesNo});
  },{hint:'Применяется к новым областям, созданным ведущим вручную. Радиус и длительность действия задаются в самом действии.'});
 }
 updateTabMarks(){for(const tab of this.tabs.children){const draft=this.drafts.get(tab.dataset.definition);tab.textContent=`${draft.text('name')||draft.id}${draft.edits.size?' *':''}`;}}
 render(){const draft=this.drafts.get(this.active);if(!draft)return;
  this.title.textContent=draft.kind==='action'?'Редактировать действие':'Редактировать эффект';this.tabs.replaceChildren();this.body.replaceChildren();this.listIndex=0;
  for(const [k,d] of this.drafts){const tab=button(d.text('name')||d.id,()=>{this.active=k;this.render();});tab.dataset.definition=k;tab.setAttribute('aria-pressed',String(k===this.active));this.tabs.append(tab);}this.updateTabMarks();
  this.body.append(node('p',`${draft.kind}.${draft.id} · ${draft.owner}`,'muted'),node('p','Изменения применятся ко всем экземплярам определения. Уже размещённые области сохраняют свои параметры; механические изменения активного эффекта требуют снять его экземпляры.','muted'));
  this.field(this.body,draft,'name','Название');
  if(draft.kind==='action')this.field(this.body,draft,'short_name','Короткое название для быстрых действий',{placeholder:'По умолчанию используется полное название'});
  this.field(this.body,draft,'description','Описание',{type:'textarea'});
  this.field(this.body,draft,'tags','Теги (TOML)',{type:'raw'});
  this.field(this.body,draft,'primary_tag','Основной тег');
  if(draft.kind==='action')this.actionFields(draft);
  else{
   this.field(this.body,draft,'preview_text','Текст предпросмотра');
   this.field(this.body,draft,'preview_vars','Параметры предпросмотра (TOML)',{type:'raw'});
   this.effectFields(draft);
  }
  this.saveButton.disabled=this.busy||!this.dirty();
 }
 async save(){if(!this.allowed()||this.busy||!this.dirty())return;const request=this.generation;this.setBusy(true);this.showError();
  try{
   const definitions=[...this.drafts.values()].filter(d=>d.edits.size).map(d=>d.payload());
   const result=await this.request('/api/definitions/mechanic',{expectedRevision:this.revision,definitions});
   if(request!==this.generation||!this.dialog.open)return;
   const saved=this.onSaved;this.close(true);saved?.(result.registryRevision);this.toast('Изменения сохранены в рулсет');
  }catch(error){if(request===this.generation)this.showError(error);}
  finally{if(request===this.generation)this.setBusy(false);}
 }
}
