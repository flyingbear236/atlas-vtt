const esc=x=>String(x??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const glyphs={x:'M6 6l12 12M18 6 6 18',gear:'M4 6h16M4 12h16M4 18h16M8 3v6m8 0v6m-6 0v6',frame:'M3 9V3h6m6 0h6v6m0 6v6h-6m-6 0H3v-6',plus:'M12 5v14M5 12h14',pause:'M8 5v14M16 5v14',play:'m8 5 12 7-12 7z',chevron:'m9 6 6 6-6 6',back:'m14 6-6 6 6 6',zone:'M4 4h16v16H4zM4 9h2m12 0h2M4 15h2m12 0h2',diag:'M3 12h4l3-7 4 14 3-7h4',edit:'m4 20 4-1 12-12-3-3L5 16z',trash:'M3 6h18M8 6V3h8v3M5 6l1 15h12l1-15',search:'M21 21l-5-5M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0',users:'M8 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0m-6 11v-3a7 7 0 0 1 14 0v3m2-18a4 4 0 0 1 0 8m1 3a5 5 0 0 1 4 5v2'};
const icon=k=>'<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="'+glyphs[k]+'"/></svg>';
const iconBtn=(action,k,title,extra='')=>'<button type="button" class="iconbtn quiet" data-action="'+action+'" title="'+esc(title)+'" aria-label="'+esc(title)+'" '+extra+'>'+icon(k)+'</button>';
const btn=(a,t,cls='',extra='')=>'<button type="button" class="'+cls+'" data-action="'+a+'" '+extra+'>'+t+'</button>';
export {esc,icon,iconBtn};
export const groupsOf=settings=>settings?.groups??(settings?.group?[settings.group]:[]);
export function groupNames(cfg){
 const names=new Set(cfg.groups||[]);
 for(const a of Object.values(cfg.actors||{}))for(const g of groupsOf(a.settings))names.add(g);
 for(const z of Object.values(cfg.zones||{}))for(const g of z.groups||[])names.add(g);
 return [...names].sort((a,b)=>a.localeCompare(b,'ru'));
}
export function membershipPatch(changes){
 const addGroups=[],removeGroups=[];
 for(const [g,on] of changes)(on?addGroups:removeGroups).push(g);
 return {...(addGroups.length?{addGroups}:{}),...(removeGroups.length?{removeGroups}:{})};
}

// Edits live for the lifetime of this inspector. Status messages must not
// recreate inputs, change the target selection or discard a partial edit.
export function openNPCEditor(manager,kind,draft={}){
 const modal=kind==='spawn'||kind==='global',root=modal?manager.dialog:manager.inspector;
 const $=id=>root.querySelector('#'+id),cfg=manager.admin.config;
 const zones=manager.zones,floorZones=()=>zones,customGroups=new Set(groupNames(cfg)),knownGroups=()=>[...customGroups];
 const behaviorIds=[...manager.ids],behaviorGroupChanges=new Map(),behaviorPatch={};
 const current=new Map(behaviorIds.map(id=>{
  const actor=cfg.actors?.[id],settings={...manager.admin.defaults,...actor?.settings};
  return [id,{...settings,groups:groupsOf(settings),places:settings.places||[]}];
 }));
 const effectiveSettings=id=>current.get(id);
 const counts=new Map();
 for(const s of current.values())for(const name of s.groups)counts.set(name,(counts.get(name)||0)+1);
 const zoneDraft={...draft,groups:[...(draft.groups||[])]};
 const spawnDraft={count:10,enable:true,...draft,groups:[...(draft.groups||[])]};
 const config={speedScale:cfg.speedScale||1,automatic:cfg.automatic,tempCount:cfg.temporary?.count??5,
  tempWeight:cfg.temporary?.weight??1,tempMin:cfg.temporary?.min??30,tempMax:cfg.temporary?.max??60};
 let section='movement',openPicker='',newGroupOpen=false;
 const feedback=text=>{$('feedback').textContent=text;};
 const sections=[['movement','Движение'],['activity','Занятия'],['places','Места и группы'],['reaction','Реакции']];
 function mixed(key){if(Object.hasOwn(behaviorPatch,key))return behaviorPatch[key];const v=behaviorIds.map(id=>effectiveSettings(id)[key]);return v.length&&v.every(x=>JSON.stringify(x)===JSON.stringify(v[0]))?v[0]:undefined;}
function field(key,title,kind='number',opts={}){
 const v=mixed(key),m=v===undefined;let control;
 if(kind==='select'){
  control='<select data-field="'+key+'">'+(m?'<option value="__mixed__" selected>Разные</option>':'')+opts.options.map(([k,t])=>'<option value="'+esc(k)+'" '+(!m&&String(v)===String(k)?'selected':'')+'>'+esc(t)+'</option>').join('')+'</select>';
 }else{
  control='<input data-field="'+key+'" type="'+kind+'" '+(kind==='number'?'min="'+(opts.min??0)+'" max="'+(opts.max??86400)+'" step="'+(opts.step??1)+'"':'maxlength="80"')+' '+(m?'placeholder="Разные"':'value="'+esc(v)+'"')+'>';
 }
 return '<label class="form-field"><span>'+title+'</span>'+control+(opts.hint?'<small>'+opts.hint+'</small>':'')+'</label>';
}
const pair=(title,k1,k2,min,max,step=1)=>'<div><div class="range-label">'+title+'</div><div class="field-pair">'+field(k1,'От','number',{min,max,step})+field(k2,'До','number',{min,max,step})+'</div></div>';
function placeChecks(){
 const v=mixed('places'),list=floorZones();if(!list.length)return '<p class="help">На этаже нет зон интереса.</p>';
 return '<div><div class="range-label">Назначенные места'+(v===undefined?' · разные':'')+'</div><div class="place-list">'+list.map(z=>'<label><input type="checkbox" data-place="'+esc(z.id)+'" '+(v?.includes(z.id)?'checked':'')+'>'+esc(z.name)+'</label>').join('')+'</div><button type="button" class="textlink" data-action="clearPlaces">Очистить назначения</button><p class="help">Используются в режиме «Только назначенные». При разном наборе изменение заменяет назначения выбранных NPC.</p></div>';
}
function weightMarkup(){
 const x=['visit','wander','wait'].map(mixed),sum=x.reduce((s,v)=>s+(v??0),0);
 if(x.some(v=>v===undefined)||!sum)return '<div class="help">Веса определяют вероятность выбора доступного занятия, а не долю времени.</div>';
 return '<div class="weight-bar">'+x.map((v,i)=>'<span style="width:'+(v/sum*100)+'%;background:'+['#e3ac70','#91c6aa','#8599bc'][i]+'"></span>').join('')+'</div><div class="weight-caption">'+x.map((v,i)=>'<span>'+['Посещение','Прогулка','Ожидание'][i]+' '+Math.round(v/sum*100)+'%</span>').join('')+'</div><p class="help">Относительные веса при доступных занятиях; недоступные цели исключаются.</p>';
}
function behaviorSection(k){
 if(k==='movement')return '<section class="form-section" data-section="movement"><h3>Движение</h3>'+field('speed','Базовая скорость, ед/с','number',{min:.001,max:10000,step:'any'})+pair('Случайный множитель маршрута, ×','speedMin','speedMax',1,4,.1)+'<p class="help">Множитель выбирается на каждый новый маршрут с шагом 0,1. Скорость сцены применяется дополнительно.</p>'+field('gaze','Взгляд на месте','select',{options:[['travel','По ходу'],['random','Случайный'],['fixed','Фиксированный']]})+(mixed('gaze')==='fixed'||mixed('gaze')===undefined?field('angle','Угол, °','number',{min:0,max:359.999,step:'any'}):'')+'</section>';
 if(k==='activity')return '<section class="form-section" data-section="activity"><h3>Занятия</h3><div class="range-label">Вес выбора занятия</div><div class="field-three">'+field('visit','Посещение','number',{min:0,max:1000})+field('wander','Прогулка','number',{min:0,max:1000})+field('wait','Ожидание','number',{min:0,max:1000})+'</div><div id="weightHelp">'+weightMarkup()+'</div>'+pair('Ожидание, с','waitMin','waitMax',1,86400)+pair('Пребывание в месте, с','stayMin','stayMax',1,86400)+'</section>';
 if(k==='places')return '<section class="form-section" data-section="places"><h3>Места и группы</h3><div class="form-field"><span>Группы</span>'+groupPicker('behavior')+'<small>NPC может принадлежать нескольким группам. Зона доступна при совпадении хотя бы одной группы.</small></div>'+field('territory','Граница перемещения','select',{options:[['','Весь этаж'],...floorZones().map(z=>[z.id,z.name])]})+field('assigned','Выбор мест','select',{options:[['false','Все доступные'],['true','Только назначенные']]})+placeChecks()+'</section>';
 return '<section class="form-section" data-section="reaction"><h3>Реакции</h3>'+field('panicRadius','Радиус паники, м','number',{min:0,max:10000,step:'any',hint:'0 отключает реакцию на опасные действия и эффекты. Без масштаба — единицы карты.'})+field('resume','Возврат управления после перехвата, с','number',{min:0,max:86400,hint:'0 — ручное управление до команды «Возобновить».'})+'</section>';
}
 function behaviorTitle(){
  return behaviorIds.length===1?manager.roster.find(a=>a.id===behaviorIds[0])?.name||'NPC':'Поведение · '+behaviorIds.length+' NPC';
 }
 function editorShell(title,sub,body,foot,small=false){return '<section class="editor '+(small?'small':'')+'" role="dialog" aria-modal="true" aria-labelledby="npcModalTitle"><header class="editor-head"><div class="editor-title"><h2 id="npcModalTitle">'+title+'</h2>'+(sub?'<p>'+sub+'</p>':'')+'</div>'+iconBtn('closeOverlay','x','Закрыть')+'</header><div class="editor-body">'+body+'</div><footer class="editor-foot"><div class="feedback" id="feedback"></div>'+foot+'</footer></section>';}
 function globalFields(){
 const c=config;
 return '<label class="form-field"><span>Скорость всех NPC сцены, ×</span><input id="sceneSpeed" type="number" min=".1" max="10" step=".1" value="'+c.speedScale+'"><small>От 0,1 до 10. Умножает собственную скорость каждого NPC, включая случайный множитель маршрута.</small></label>'+
 '<label class="check"><input id="useTraffic" type="checkbox" '+(cfg.ignoreTraffic?'':'checked')+'> Реже выбирать загруженные пути</label>'+
 '<p class="help">При следующем выборе маршрута NPC учитывают недавние проходы по этому этажу. Единственный проход остаётся доступным.</p>'+
 '<section class="form-section"><h3>Временные места</h3><label class="check"><input id="automaticPlaces" type="checkbox" '+(c.automatic?'checked':'')+'> Создавать автоматически</label><fieldset class="temp-fields" id="tempFields" '+(!c.automatic?'disabled':'')+'><div class="field-pair"><label class="form-field"><span>Количество на этаж</span><input id="tempCount" type="number" min="1" max="64" step="1" value="'+c.tempCount+'"></label><label class="form-field"><span>Вес посещения</span><input id="tempWeight" type="number" min="0" max="1000" step="1" value="'+c.tempWeight+'"></label></div><div class="range-label">Интервал замены одного места, с</div><div class="field-pair"><label class="form-field"><span>От</span><input id="tempMin" type="number" min="1" max="86400" step="1" value="'+c.tempMin+'"></label><label class="form-field"><span>До</span><input id="tempMax" type="number" min="1" max="86400" step="1" value="'+c.tempMax+'"></label></div><p class="help">Общие параметры сцены, отдельный набор на каждом этаже. Вес определяет вероятность выбора места относительно других зон; 0 исключает его из посещений.</p></fieldset></section>';
}
function editedGroups(groups){
 const names=new Set(groups);
 for(const [g,on] of behaviorGroupChanges)if(on)names.add(g);else names.delete(g);
 return [...names];
}
 function behaviorGroupCounts(){
  const result=new Map(counts);
  for(const [name,on] of behaviorGroupChanges)if(on)result.set(name,behaviorIds.length);else result.delete(name);
  return result;
 }
 function pickerValues(kind){
 if(kind==='zone')return zoneDraft.groups;
 if(kind==='spawn')return spawnDraft.groups;
 return [...behaviorGroupCounts().keys()];
}
function pickerState(kind,g,counts){
 if(kind==='behavior'){
  const n=(counts||behaviorGroupCounts()).get(g)||0;
  return {checked:n===behaviorIds.length&&n>0,partial:n>0&&n<behaviorIds.length};
 }
 return {checked:pickerValues(kind).includes(g),partial:false};
}
function pickerLabel(kind){
 const picked=pickerValues(kind);
 if(!picked.length)return kind==='zone'?'Все группы':'Без группы';
 if(kind==='behavior'){const counts=behaviorGroupCounts();if(picked.some(g=>pickerState(kind,g,counts).partial))return 'Разные группы · '+picked.length;}
 return picked.map(g=>g||'Без группы').join(', ');
}
function pickerOptions(kind){
 const names=knownGroups(),counts=kind==='behavior'?behaviorGroupCounts():null;if(kind==='spawn')names.unshift('');
 return names.map(g=>{const state=pickerState(kind,g,counts);return '<label><input type="checkbox" data-picker="'+kind+'" data-value="'+esc(g)+'" '+(state.checked?'checked':'')+' data-picker-partial="'+state.partial+'"><span>'+esc(g||'Без группы')+'</span></label>';}).join('')+(kind==='spawn'||kind==='behavior'?btn('newGroup','＋ Создать новую группу','quiet','data-kind="'+kind+'"')+(newGroupOpen?'<div class="new-group-row"><input id="newGroupName" maxlength="80" placeholder="Название группы">'+btn('addGroup','Добавить','primary','data-kind="'+kind+'"')+'</div>':''):'')+(!names.length&&kind==='zone'?'<p class="help">Пока нет групп NPC.</p>':'');
}
function groupPicker(kind){
 return '<div class="group-picker" data-picker-root="'+kind+'">'+btn('openPicker','<span id="pickerLabel">'+esc(pickerLabel(kind))+'</span>'+icon('chevron'),'group-picker-trigger','data-kind="'+kind+'" aria-expanded="'+(openPicker===kind)+'" title="'+esc(pickerLabel(kind))+'"')+'<div id="pickerOptions" class="group-picker-options" '+(openPicker===kind?'':'hidden')+'>'+pickerOptions(kind)+'</div></div>';
}
function applyPickerChecks(){root.querySelectorAll('input[data-picker-partial="true"]').forEach(el=>{el.indeterminate=true;});}
function updatePicker(kind){
 const opt=$('pickerOptions'),lab=$('pickerLabel');
 if(opt){
  const scroll=opt.scrollTop;opt.hidden=openPicker!==kind;opt.innerHTML=pickerOptions(kind);
  opt.scrollTop=scroll;
 }
 if(lab)lab.textContent=pickerLabel(kind);
 const trigger=root.querySelector('[data-picker-root="'+kind+'"] .group-picker-trigger');if(trigger){trigger.setAttribute('aria-expanded',String(openPicker===kind));trigger.title=pickerLabel(kind);}
 applyPickerChecks();
}
function updatePickerChoice(kind,g,checked){
 if(kind==='behavior'){
  if((counts.get(g)||0)===(checked?behaviorIds.length:0))behaviorGroupChanges.delete(g);
  else behaviorGroupChanges.set(g,checked);
 }
 else{const picked=pickerValues(kind);if(checked&&!picked.includes(g))picked.push(g);if(!checked){const i=picked.indexOf(g);if(i>=0)picked.splice(i,1);}}
 updatePicker(kind);
}
function addPickerGroup(kind=openPicker){
 const value=$('newGroupName')?.value.trim();
 if(!value||value.length>80||value.includes(',')){feedback('Укажите название группы без запятой, до 80 символов.');return;}
 if(customGroups.has(value)){feedback('Такое название уже есть');return;}

 customGroups.add(value);newGroupOpen=false;updatePickerChoice(kind,value,true);
}
 function spawnFields(){
 return '<label class="form-field"><span>Количество токенов (1–512)</span><input id="spawnCount" type="number" min="1" max="512" step="1" value="'+esc(spawnDraft.count)+'"></label><div class="form-field"><span>Группы новых NPC</span>'+groupPicker('spawn')+'<small>Поровну между выбранными группами, остаток — первым выбранным. Пустой выбор — без группы.</small></div><label class="check"><input id="spawnEnable" type="checkbox" '+(spawnDraft.enable?'checked':'')+'> Сразу включить поведение NPC</label><p class="help">Если свободного места не хватит, группа не создастся целиком.</p>';
}

function zoneFields(){
 const z=zoneDraft;return '<div class="form-section" style="background:transparent;border:0;padding:0"><label class="form-field"><span>Название</span><input id="zoneName" data-zone-field="name" type="text" value="'+esc(z.name)+'" maxlength="80"></label><label class="form-field"><span>Вес посещения</span><input data-zone-field="weight" type="number" min="0" max="1000" value="'+esc(z.weight)+'"><small>0 — используется только как граница территории.</small></label><div><div class="range-label">Пребывание в зоне, с</div><div class="field-pair"><label class="form-field"><span>От</span><input data-zone-field="stayMin" type="number" min="0" max="86400" value="'+esc(z.stayMin)+'"></label><label class="form-field"><span>До</span><input data-zone-field="stayMax" type="number" min="0" max="86400" value="'+esc(z.stayMax)+'"></label></div><p class="help">0–0 — использует время пребывания самого NPC.</p></div><label class="form-field"><span>Занятие</span><select data-zone-field="activity"><option value="stay" '+(z.activity==='stay'?'selected':'')+'>На месте</option><option value="wander" '+(z.activity==='wander'?'selected':'')+'>Прогулка</option></select></label><div class="form-field"><span>Доступные группы</span>'+groupPicker('zone')+'<small>Если ничего не выбрано, зона доступна всем группам.</small></div>'+btn('redrawZone',icon('edit')+' Изменить область кистью','behavior-open')+(zones.some(a=>a.id===z.id)?btn('deleteZone','Удалить зону','danger'):'')+'</div>';
}
 function validSettings(p){
 if(!Number.isFinite(p.speed)||p.speed<.001||p.speed>10000)return 'Укажите скорость от 0,001 до 10 000.';
 if(!(p.speedMin>=1&&p.speedMax<=4&&p.speedMin<=p.speedMax&&Math.round(p.speedMin*10)===p.speedMin*10&&Math.round(p.speedMax*10)===p.speedMax*10))return 'Множители: от 1 до 4, шаг 0,1; минимум не больше максимума.';
 if(!(['waitMin','waitMax','stayMin','stayMax'].every(k=>Number.isInteger(p[k]))&&p.waitMin>=1&&p.waitMax<=86400&&p.waitMin<=p.waitMax&&p.stayMin>=1&&p.stayMax<=86400&&p.stayMin<=p.stayMax))return 'Проверьте диапазоны времени.';
 if(!['visit','wander','wait'].every(k=>Number.isInteger(p[k])&&p[k]>=0&&p[k]<=1000)||p.visit+p.wander+p.wait===0)return 'Хотя бы один вес занятия должен быть больше нуля; диапазон 0–1000.';
 if(!Number.isFinite(p.panicRadius)||p.panicRadius<0||p.panicRadius>10000||!Number.isInteger(p.resume)||p.resume<0||p.resume>86400)return 'Проверьте радиус паники и время возврата управления.';
 if(!Number.isFinite(p.angle)||p.angle<0||p.angle>=360)return 'Угол должен быть меньше 360°.';
 if(!Array.isArray(p.groups)||p.groups.length>32||p.groups.some(g=>!g||g.includes(',')||g.length>80)||new Set(p.groups).size!==p.groups.length)return 'Допускается до 32 уникальных групп с названиями до 80 символов без запятой.';
 return '';
}
 function render(){
  const behavior=kind==='behavior';
  if(modal){
   const spawn=kind==='spawn';
   root.innerHTML=editorShell(spawn?'Создать пустые токены':'Настройки симуляции NPC',
    spawn?'Новые персонажи будут размещены на текущем этаже.':'Действуют на всей сцене',
    spawn?spawnFields():globalFields(),btn('back','Отмена','quiet')+btn('save',spawn?'Нарисовать область':'Применить','primary'),true);
  }else{
   const tabs=sections.map(([key,title])=>btn('section',title,section===key?'selected':'','data-section="'+key+'"')).join('');
   root.innerHTML='<div class="inspect-head">'+iconBtn('back','back','Вернуться к списку')+
    '<strong>'+esc(behavior?behaviorTitle():zoneDraft.name||'Новая зона')+'</strong>'+iconBtn('close','x','Закрыть панель')+'</div>'+
    '<div class="inspect-sub">'+(behavior?'Изменяются только отредактированные поля':'Зона интереса · '+esc(manager.floorName))+'</div>'+
    (behavior?'<div class="inspect-tabs">'+tabs+'</div>':'')+
    '<div class="inspect-body">'+(behavior?behaviorSection(section):zoneFields())+'</div>'+
    '<div class="inspect-foot"><span class="feedback" id="feedback"></span>'+btn('save',behavior?'Применить к '+behaviorIds.length+' NPC':'Сохранить зону','primary')+'</div>';
  }
  applyPickerChecks();
 }
 function save(){
  if(!root.reportValidity())return;
  let command;
  if(kind==='behavior'){
   if(!Object.keys(behaviorPatch).length&&!behaviorGroupChanges.size)return feedback('Выберите поля для изменения.');
   for(const settings of current.values()){
    const error=validSettings({...settings,...behaviorPatch,groups:editedGroups(settings.groups)});
    if(error)return feedback(error);
   }
   command={operation:'settings',ids:behaviorIds,settings:behaviorPatch,...membershipPatch(behaviorGroupChanges)};
  }else if(kind==='zone'){
   const z=zoneDraft;z.name=z.name.trim();
   if(z.groups.length>32)return feedback('Выберите до 32 групп');
   if(!z.name)return feedback('Укажите название зоны');
   if(z.stayMin>z.stayMax||!z.stayMin&&z.stayMax)return feedback('Укажите диапазон от 1 с или оставьте оба значения нулевыми');
   command={operation:'zone',zone:z};
  }else if(kind==='spawn'){
   spawnDraft.count=$('spawnCount').valueAsNumber;
   if(!Number.isInteger(spawnDraft.count)||spawnDraft.count<1||spawnDraft.count>512)return feedback('Введите целое число от 1 до 512');
   if(spawnDraft.groups.length>32)return feedback('Выберите до 32 групп');
   return manager.begin('spawn',spawnDraft);
  }else{
   const number=id=>id!=='sceneSpeed'&&!$('automaticPlaces').checked&&!Number.isFinite($(id).valueAsNumber)?config[id]:$(id).valueAsNumber;
   const temporary={count:number('tempCount'),weight:number('tempWeight'),min:number('tempMin'),max:number('tempMax')};
   if(temporary.min>temporary.max)return feedback('Проверьте интервал замены');
   const speedScale=number('sceneSpeed'),value=$('automaticPlaces').checked,ignoreTraffic=!$('useTraffic').checked;
   const samePlaces=value===config.automatic&&temporary.count===config.tempCount&&temporary.weight===config.tempWeight&&
    temporary.min===config.tempMin&&temporary.max===config.tempMax;
   command=speedScale===config.speedScale&&samePlaces
    ?{operation:'traffic',value:!ignoreTraffic}
    :{operation:'configure',speedScale,value,temporary,ignoreTraffic};
  }
  if(manager.send(command))manager.endEditor();
 }
 root.onsubmit=e=>{e.preventDefault();save();};
 root.onkeydown=e=>{
  if(kind==='zone'&&e.key==='Enter'&&e.target.matches('input:not([type=checkbox])')){
   e.preventDefault();save();return;
  }
  if(e.target.id==='newGroupName'&&['Enter','Escape'].includes(e.key)){
   e.preventDefault();e.stopPropagation();
   if(e.key==='Enter')addPickerGroup();else{newGroupOpen=false;updatePicker(kind);}
  }
 };
 root.onclick=e=>{
  const b=e.target.closest('button');
  if(!b)return;
  switch(b.dataset.action){
   case 'close':manager.close();break;
   case 'back':case 'closeOverlay':manager.endEditor();break;
   case 'save':save();break;
   case 'section':
    if(root.reportValidity()){section=b.dataset.section;openPicker='';render();}
    break;
   case 'openPicker':openPicker=openPicker?'':kind;updatePicker(kind);break;
   case 'newGroup':newGroupOpen=true;updatePicker(kind);$('newGroupName').focus();break;
   case 'addGroup':addPickerGroup();break;
   case 'clearPlaces':behaviorPatch.places=[];render();break;
   case 'redrawZone':manager.begin('zone',zoneDraft);break;
   case 'deleteZone':
    if(confirm('Удалить зону «'+zoneDraft.name+'» из назначений?')&&manager.send({operation:'deleteZone',zoneId:zoneDraft.id}))manager.endEditor();
    break;
  }
 };
 root.onchange=e=>{
  const t=e.target,d=t.dataset;
  if(t.id==='automaticPlaces')$('tempFields').disabled=!t.checked;
  if(t.id==='spawnEnable')spawnDraft.enable=t.checked;
  if(d.picker)updatePickerChoice(kind,d.value,t.checked);
  if(d.place){
   const val=mixed('places')||[];
   behaviorPatch.places=t.checked?[...new Set([...val,d.place])]:val.filter(id=>id!==d.place);
  }
 };
 root.oninput=e=>{
  const t=e.target;
  if(t.dataset.zoneField)zoneDraft[t.dataset.zoneField]=t.type==='number'?t.valueAsNumber:t.value;
   const key=t.dataset.field;if(!key)return;
 if(t.value==='__mixed__'||(t.type==='number'&&t.value===''))delete behaviorPatch[key];else behaviorPatch[key]=t.type==='number'?Number(t.value):key==='assigned'?t.value==='true':t.value.trim();
 if(['visit','wander','wait'].includes(key)&&$('weightHelp'))$('weightHelp').innerHTML=weightMarkup();

  if(key==='gaze')render();
 };
 render();
 for(const input of root.querySelectorAll('input[type=number]'))input.required=modal||kind==='zone';
 if(modal)manager.modal.showModal();
 else if(kind==='zone')$('zoneName').focus();
}
