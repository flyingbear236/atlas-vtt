import {physicalDistance} from '../map/map-tools.js';
import {visionShape} from '../vision/vision-shape.js';
import {themes,accents} from '../themes/theme.js';
import {silhouetteRanges,tokenSilhouette} from '../characters/appearance.js';

const esc=x=>String(x??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const glyphs={
 target:'M3 3h7v7H3zM14 14h7v7h-7zM14 3h7v7h-7zM3 14h7v7H3z',settings:'M4 6h16M4 12h16M4 18h16M8 3v6m8 0v6m-6 0v6',
 eye:'M2 12Q12 -3 22 12 12 27 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
 combat:'m3 3 5 1 12 13-3 3L4 8Zm13 12 5-5M4 20l5-5m1 6-7-7M21 3l-5 1-4 5',
 token:'M12 2 21 7v10l-9 5-9-5V7ZM12 12 21 7M12 12 3 7m9 5v10',
 users:'M8 12a4 4 0 1 1 0-8 4 4 0 1 1 0 8M2 22v-3a6 6 0 0 1 12 0v3M16 4a4 4 0 0 1 0 8m1 3a5 5 0 0 1 5 5v2',
 file:'M5 3h10l4 4v14H5zM14 3v5h5M8 12h8m-8 4h8',
 theme:'M12 2a10 10 0 1 0 10 10h-10zM12 2v10h10',
 diag:'M2 12h4l3-7 5 14 3-7h5',
 map:'M3 5l6-3 6 3 6-3v17l-6 3-6-3-6 3zM9 2v17M15 5v17',
 npc:'M7 3h10v5l-2 2 4 8v3H5v-3l4-8-2-2zM5 17h14'
};
function icon(k){return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="'+(glyphs[k]||glyphs.settings)+'"/></svg>';}
export const tabs=[
 ['map','map','Карта и масштаб'],['rules','file','Рулсет и файлы'],['vision','eye','Поле зрения'],['combat','combat','Бой и время'],['tokens','token','Индикаторы токенов'],['objects','target','Интерактивные объекты'],
 ['simulation','diag','Фоновая симуляция'],['npc','npc','Симуляция NPC'],['access','users','Игроки и доступ'],['ui','theme','Визуальные темы'],['diag','diag','Диагностика']
];
const scopeNames={scene:'Текущая сцена',campaign:'Вся кампания',rules:'Рулсет',local:'Только у вас',floor:'Текущий этаж'};
export function navigation(activePage){
 return tabs.map(([p,i,l])=>'<button data-page="'+p+'" class="'+(p===activePage?'active':'')+'" aria-current="'+(p===activePage?'page':'false')+'"><span class="icon">'+icon(i)+'</span>'+l+'</button>').join('');
}

const $=id=>document.getElementById(id);
export function pageMarkup(p,S,{record,lastReport,showReport,elapsed,showDiagExperiment}){
 const combat=S.locked;
 const unitShort={m:'м',cm:'см',ft:'фт'};
 const unitOptions=[['m','Метры'],['ft','Футы'],['cm','Сантиметры']];
 const calibrated=()=>S.calibration.metersPerUnit>0;
 const fmt=n=>Number.isFinite(n)?Number(n.toPrecision(4)).toLocaleString('ru-RU'):'—';
 const physical=w=>physicalDistance(w,S);
 function action(key,text,cls='',disabled=false){return '<button type="button" class="'+cls+'" data-action="'+key+'" '+(disabled?'disabled ':'')+'>'+text+'</button>';}
 const openButton=(p,text,cls='')=>'<button data-open="'+p+'" class="'+cls+'">'+text+'</button>';
 const actions=(...a)=>'<div class="actions">'+a.join('')+'</div>';
 const note=(t,w=false)=>'<p class="note'+(w?' warning':'')+'">'+t+'</p>';
 function row(k,label,type,opts={}){
  const val=S[k],off=opts.disabled?'disabled':'',id='s-'+k;let control;
  if(type==='switch')control='<button type="button" id="'+id+'" class="switch '+(val?'on':'')+'" role="switch" aria-label="'+esc(label)+'" aria-checked="'+!!val+'" data-toggle="'+k+'" '+off+'></button>';
  else if(type==='select')control='<select id="'+id+'" data-key="'+k+'" '+off+'>'+opts.options.map(([a,b])=>'<option value="'+esc(a)+'" '+(String(val)===String(a)?'selected':'')+'>'+esc(b)+'</option>').join('')+'</select>';
  else if(type==='range'){
   const {min,max,step}=silhouetteRanges[k];
   const percent=S.silhouette?.[k]??tokenSilhouette()[k];
   const prefix=k.endsWith('Spread')?'±':'';
   control='<div class="setting-range"><input id="'+id+'" type="range" min="'+min+'" max="'+max+'" step="'+step+'" value="'+esc(percent)+'" data-silhouette="'+k+'"><output for="'+id+'" data-prefix="'+prefix+'">'+prefix+esc(percent)+'%</output></div>';
  }
  else control='<input id="'+id+'" type="'+type+'" '+(type==='number'?'required inputmode="decimal" step="'+(opts.step||'any')+'" min="'+(opts.min??0)+'" '+(opts.max!=null?'max="'+opts.max+'"':''):'')+' value="'+esc(val)+'" data-key="'+k+'" '+off+'>';
  const badge=opts.scope?'<span class="scope">'+scopeNames[opts.scope]+'</span>':'';
  return '<div class="setting-row"><label class="setting-label" for="'+id+'"><strong>'+label+badge+'</strong>'+(opts.hint?'<span class="help">'+opts.hint+'</span>':'')+'</label>'+control+'</div>';
 }
 const sec=(title,sc,...children)=>'<section class="section"><div class="section-head"><h3>'+title+'</h3>'+(sc?'<span class="scope">'+scopeNames[sc]+'</span>':'')+'</div>'+children.join('')+'</section>';
 const select=(k,l,o,h='',disabled=false)=>row(k,l,'select',{options:o,hint:h,disabled});
 const toggle=(k,l,h='',disabled=false)=>row(k,l,'switch',{hint:h,disabled});
 const num=(k,l,min,max,h='',disabled=false,step='any')=>row(k,l,'number',{min,max,hint:h,disabled,step});
 const combos=(...a)=>a.map(x=>[x,x]);
 function fogMode(){
  return S.fogOfWar?'fog':S.hideOutsideVision?'hide':'regular';
 }
 function fogRow(){
  return '<div class="setting-row fog-mode-row"><label for="fogMode" class="setting-label"><strong>Карта вне поля зрения</strong></label><select id="fogMode" data-key="fogMode" '+(!S.fieldOfView||!calibrated()?'disabled':'')+'>'+[['hide','Скрыть'],['regular','Затемнить'],['fog','Fog of War']].map(([k,l])=>'<option value="'+k+'" '+(fogMode()===k?'selected':'')+'>'+l+'</option>').join('')+'</select></div>';
 }
 const noScale=()=>calibrated()?'':note('Задайте физический масштаб сцены, чтобы использовать FOV и пространственные действия.',true)+actions(openButton('map','Карта и масштаб'));
 function recordSection(){
  const status=record?'<span class="rec">Идёт запись</span><span id="recordElapsed">'+elapsed()+'</span>':lastReport?'Запись остановлена · отчёт готов':'Запись выключена';
  return sec('Запись диагностики','local',
  '<div class="statusline">'+status+'</div>',
  '<div class="record-grid">'+[['recordFov','Диагностика FPS и сети'],['recordNpc','NPC и нагрузка на сервер'],['recordTech','Лог ошибок']].map(([k,l])=>'<label><input type="checkbox" data-key="'+k+'" '+(S[k]?'checked ':'')+(record?'disabled':'')+'>'+l+'</label>').join('')+'</div>',
  S.recordNpc?toggle('traffic','Добавлять карту движения','Координаты маршрутов, стен и зон текущего этажа.',!!record):'',
  S.recordTech?select('logLevel','Уровень детализации',combos('ERROR','WARN','INFO','DEBUG','TRACE'),'',!!record):'',
  actions(action('record',record?'Остановить запись':'Начать запись','primary',!record&&!S.recordFov&&!S.recordNpc&&!S.recordTech),action('downloadReport','Скачать TXT','',!lastReport||!!record),S.trafficReady?action('routeMap','Карта движения'):'',S.cpuReady?action('cpu','CPU-профиль'):''),
  record?actions(action('mark','Отметить рывок'),action('stageMark','Новый этап')):'',
  lastReport&&!record?actions(action('viewReport',showReport?'Скрыть отчёт':'Предпросмотр TXT'),action('resetRecord','Сброс замеров')):'',
  showReport&&lastReport?'<pre class="log">'+esc(lastReport)+'</pre>':'',
  note('Запись NPC ограничена пятью минутами. CPU-профиль доступен администратору.'));
 }
 function numberOptions(a){return a.map(n=>[n,String(n)]);}
  switch(p){

  case 'simulation':{
   const choice=(key,value,label,hint)=>{
    const id='s-'+key+'-'+value;
    return '<div class="setting-row"><label class="setting-label" for="'+id+'"><strong>'+label+'</strong><span class="help">'+hint+'</span></label>'+
     '<input type="radio" name="'+key+'" id="'+id+'" data-key="'+key+'" value="'+value+'" '+(S[key]===value?'checked':'')+'></div>';
   };
   const delays=[[0,'Сразу'],[15,'15 секунд'],[30,'30 секунд'],[60,'1 минута'],[300,'5 минут']];
   return sec('Когда активна кампания','campaign',
    choice('activity','gm','При наличии ведущего','Время идёт, пока к кампании подключён хотя бы один ведущий.'),
    choice('activity','members','При наличии участников','Достаточно одного подключённого игрока или ведущего.'),
    choice('activity','always','Постоянно','Сервер продолжает симуляцию, даже когда все вышли.'),
    note('Постоянный режим увеличивает нагрузку на сервер. NPC могут перемещаться, а эффекты могут изменить состояние персонажей в ваше отсутствие.',true))+
    sec('Какие сцены работают','campaign',
     choice('scope','visited','Только посещаемые сцены','Работают открытые участниками сцены и сцены с индивидуальным разрешением.'),
     choice('scope','all','Все сцены кампании','Пока кампания активна, время идёт и на пустых сценах.'))+
    sec('Задержка до приостановки','campaign',
     select('campaignDelay','Для кампании',delays),select('sceneDelay','Для отдельной сцены',delays),
     note('Во время задержки игра продолжается. Если действуют обе задержки, сработает та, которая закончится первой.'))+
    (S.currentScene?sec('Исключение','scene',toggle('background','Симулировать в отсутствие участников',
     S.scope==='all'?'Уже включена симуляция всех сцен. Выбор для этой сцены сохранится.':'Разрешение действует только при активной кампании.',S.scope==='all')):'');
  }
  case 'map':return sec('Физический масштаб','scene',
  '<div class="statusline"><span class="status-dot" style="background:'+(calibrated()?'var(--ok)':'var(--warning)')+'"></span>'+(calibrated()?(S.isDefault?'Масштаб по умолчанию':'Масштаб задан')+' · 1 ед. карты = '+fmt(S.calibration.metersPerUnit*100)+' см':'Масштаб не задан')+'</div>',
  '<p class="note">Масштаб необходим для расчёта дистанции перемещения, стрельбы, поля зрения и радиусов эффектов. На новой сцене одна единица карты равна 1 см, диаметр стандартного токена — 0,75 м, а сторона клетки — 1 м (10 м = 1000 единиц карты). Перед началом игры проверьте масштаб загруженной карты и при необходимости откалибруйте его.</p>',
  select('unit','Единица отображения расстояний',unitOptions),
  '<div class="actions"><button type="button" class="primary" data-action="wizardScale" id="scaleCalibrationEntry">Задать масштаб</button></div>',
  actions(action('resetScale','Сбросить масштаб','quiet',S.isDefault)))
  +sec('Сетка','scene',
    note(calibrated()?'Сторона клетки: '+fmt(physical(S.calibration.cellSize))+' '+unitShort[S.unit]:'Сначала задайте физический масштаб.'),
    toggle('gridDefault','Показывать сетку по умолчанию','Определяет начальное отображение для пользователей.'),
    actions(action('wizardGrid','Настроить размер и положение сетки','',!calibrated())),
    actions(action('grid-local','Показать или скрыть сетку у себя')),
    note('В меню камеры сетку можно скрыть локально без изменения этой настройки.'))
  +sec('Пространственные механики','scene',
    toggle('collisions','Коллизии препятствий'),
    toggle('spatialActions','Пространственные действия','Проверять пространственные условия действий.',!calibrated()),
    noScale(),
    actions(openButton('vision','Настройки FOV')))
  +sec('Движение ведущего','local',
    toggle('adminMoving','Административное перемещение','Перемещать токены без расхода движения и проверки препятствий. Тот же режим включает кнопка с двумя стрелками внизу слева.'))
  +sec('Стандартный токен','scene',calibrated()?'<div class="setting-row"><div class="setting-label"><strong>Стандартный диаметр</strong><span class="help">Изменение пропорционально изменяет размеры всех токенов сцены.</span></div><div>'+fmt(physical(S.standardToken))+' '+unitShort[S.unit]+'</div></div>':note('Требуется масштаб сцены.'),
    actions(action('standardToken','Изменить размер всех токенов','',!calibrated())));

  case 'vision':return '<section class="section" aria-label="Текущая сцена">'
    +row('fieldOfView','Использовать поле зрения','switch',{hint:'Учитывать видимость персонажей.',disabled:!calibrated(),scope:'scene'})
    +noScale()+fogRow()
    +toggle('strictVisionPrediction','Строгая предикция FOV','Новая территория остаётся скрытой до серверного подтверждения.',!S.fieldOfView||!calibrated())
    +toggle('hideWallLines','Скрывать линии препятствий от игроков')
    +actions(action('resetFog','Сбросить Fog of War для всех игроков','danger',!S.fogOfWar||!S.fieldOfView))+'</section>'
  +sec('Конусы зрения','local',
    toggle('showCones','Показывать конусы зрения','У выбранного токена и персонажей игроков. Тот же режим включает кнопка внизу слева.',!S.fieldOfView))
  +sec('Доступ игроков','campaign',
    toggle('allowPlayerCones','Разрешить игрокам видеть конусы зрения','Игрок может включить конусы других игроков, чьи персонажи ему видны.'))
  +sec('Геометрия поля зрения','campaign','<div class="split-section"><div>'
    +select('shape','Форма FOV',[[1,'Обычный конус'],[3,'Конус + круг 360°'],[4,'Круг + конус с прямыми плечами'],[5,'Конус с плавными плечами'],[6,'Смещённая форма'],[7,'Скруглённые прямые плечи']])+([3,4,5,7].includes(S.shape)?num('near','Ближняя зона, R',0,4,'В радиусах токена, включая сам токен.',false,.1):'')+([4,6].includes(S.shape)?num('offset','Смещение формы, R',0,1,'Для формы 06 — назад, для формы 04 — вперёд.',false,.05):'')
    +num('angleOverride','Угол зрения, °',0,360,'0 — по рулсету. Иначе общий угол.',false,1)+'</div><div class="preview-side"><div class="fov-preview"><canvas id="fovCanvas" width="220" height="220"></canvas></div><p class="preview-caption">Предпросмотр геометрии · угол рулсета в примере 120°</p></div></div>')
  +sec('Дальность зрения','rules',
   select('visionSource','Источник дальности',[['','Не задан · 24 м'],...S.sources.map(s=>[s.id,(s.name||s.id)+' ('+s.id+')'])],
    'В рулсете используется характеристика vision = "range".',combat||!S.sources.length),
   S.visionSource?select('visionUnit','Единица характеристики',unitOptions,'',combat)
    +num('visionDefault','Значение по умолчанию',0,100000,'Персонажи сохраняют свои значения и модификаторы.',combat,S.integerRange?1:'any'):note('Если характеристика не определена, сервер использует 24 м.'),
   actions(action('editVisionRule','Открыть определение в рулсете','quiet',!S.visionSource)))
  +sec('Память и отображение','campaign',
    toggle('memory','Последняя известная позиция','Выключение очищает память кампании.'),
    toggle('softEdges','Мягкие границы видимости'),
    num('revealMs','Плавное раскрытие территории, мс',0,2000,'При 0 территория раскрывается мгновенно. Видимость теряется сразу.',false,1),
    toggle('entityFade','Плавное появление обнаруженных сущностей','100 мс после обнаружения.'))
  +recordSection()
    +actions(openButton('diag','Экспериментальные параметры диагностики','quiet'));

  case 'combat':return sec('Проведение боя','campaign',
    select('checkMode','Многоэтапные проверки',[['manual','Бросок на каждый этап'],['automatic','Автоподсчёт']]),
    select('turnIndicator','Показать, кто ходит',[['arrow','Стрелочка'],['highlight','Подсветка'],['none','Нет']])+'<div class="turn-example"><span><i class="token-selected"></i> Выбранный токен</span><span><i class="token-active '+(S.turnIndicator==='arrow'?'arrow':S.turnIndicator==='none'?'none':'')+'"></i> Активный ход</span></div>',
    num('combatMoveMs','Анимация перемещения и поворота, мс',0,3000,'0 — мгновенно. Стоимость манёвра не меняется.',false,1))
  +sec('Длительность хода','scene',
    num('duration','Длительность хода для эффектов, с',.001,86400,'Если яд или другой эффект действует 12 секунд, а один ход длится 6 секунд, яд наносит урон два хода подряд.',false,.001))
  +sec('Время эффектов','campaign',
    toggle('effectTime','Учитывать время эффектов','Доступно вне боя.',combat),
    num('interval','Интервал эффектов вне боя, с',1,86400,'Яд, огонь и другие периодические эффекты наносят урон раз в '+fmt(S.interval)+' секунд.',false,.001))
  +sec('Перемещение в бою','campaign',combat?note('Настройка правил перемещения и стоимости доступна вне боя.',true):'',
    toggle('movementLimit','Ограничивать запас перемещения','',combat),
    toggle('allowOutside','Разрешать движение вне своего хода','',combat),
    select('singleSegmentLabel','Траектория',[['multiple','Несколько отрезков'],['single','Один прямой отрезок']], '',combat))
  +sec('Стоимость поворота','rules',
    toggle('turnCostEnabled','Платные повороты',S.hasTurnCost?'Расход ресурса перемещения.':'В рулсете не задана стоимость поворота.',combat||!S.hasTurnCost),
    num('turnCostPercent','Стоимость 5°, % полного ресурса',0,100,'Эффекты персонажа могут изменять стоимость.',combat||!S.hasTurnCost||!S.turnCostEnabled))
  +sec('Состояния, ресурсы и стоимость действий','campaign','<div id="combatNativeSlot"></div>');

  case 'tokens':return sec('Отображение эффектов','local',select('effectOverlay','Эффекты над токенами',[['temporary','Только временные'],['all','Все активные'],['off','Не отображать']]))
  +sec('Пропорции фигур на токенах','local',
    row('childScale','Масштаб детей','range'),
    row('teenScale','Масштаб подростков','range'),
    row('widthSpread','Разброс по ширине','range'),
    row('heightSpread','Разброс по высоте','range'),
    note('Действует во всех сценах. 100% отключает уменьшение по возрасту, 0% отключает разброс по выбранной оси.'),
    actions(action('applySilhouette','Применить к токенам','primary')))
  +sec('Подсказка по Alt','local',toggle('avatarDetails','Параметры сгенерированного аватара','Возраст, вид, пол, вариация и одежда персонажа при наведении на токен.'))
  +sec('Индикаторы над токенами','campaign','<div id="resourceNativeSlot"></div>');

  case 'objects':return sec('Интерактивные объекты','campaign',
    select('glowMode','Режим свечения',[['always','Всегда'],['hover','При наведении'],['never','Никогда']]),
    row('glowColor','Цвет контура','color'),
    num('occlusion','Порог перекрытия при назначении, %',1,100,'Накопленная непрозрачность верхних изображений.',false,1));

  case 'npc':return sec('Общие параметры поведения NPC','scene',
    num('npcSpeed','Скорость всех NPC сцены, ×',.1,10,'Множитель действует дополнительно к индивидуальным настройкам.'),
    toggle('npcAutomatic','Временные места'),
    actions(action('npcPanel','Открыть рабочую панель NPC')),
    note('Выбор персонажей, зоны интереса и индивидуальное поведение находятся в панели NPC.'))
  +sec('Диагностика NPC','local',
    note('Запись маршрутов, нагрузки и сетевых показателей доступна в общем регистраторе.'),
    actions(openButton('diag','Запись диагностики')));

  case 'access':return sec('Разрешения на текущей сцене','scene',
    toggle('drawAllowed','Разрешить игрокам рисование и ластик'),
    toggle('laserAllowed','Разрешить игрокам указатель'))
  +sec('Участники','campaign','<div class="roster">'+S.members.map(m=>'<div class="person-row">'+esc(m.name)+' <small>'+esc(m.role)+'</small></div>').join('')+'</div>',
    actions(action('invite','Пригласить пользователя'),action('members','Участники и доступ')),
    note('Действия с участниками доступны также из меню кампании.'));

  case 'rules':return '<div id="rulesNativeSlot"></div>'+sec('Кампания и сцены','campaign',
    actions(action('scene-list','Все сцены')));

  case 'ui':return sec('Внешний вид','local',
    select('theme','Тема',themes.map(t=>[t.id,t.name])),
    select('accent','Акцентный цвет',[['','Цвет темы'],...accents.map(t=>[t.id,t.name])]),
    toggle('diceAnimation','Анимация бросков'))
  +sec('Управление','local',
    actions(action('help','Справка и управление'),action('keys','Горячие клавиши')),
    note('Назначение действий на клавиши и эмоуты пока являются заглушками существующего интерфейса.'));

  case 'diag':return recordSection()
  +sec('Обслуживание','local',
    select('cache','RAM-кэш изображений',[['auto','Auto'],['64','64 MiB'],['128','128 MiB'],['256','256 MiB'],['512','512 MiB']]),
    toggle('continuous','Постоянная отрисовка'),
    actions(action('reconnect','Переподключиться'),action('clearCache','Очистить кэш изображений'),action('testTokens','Добавить 100 тестовых токенов')),
    actions(action('technical','Технический журнал')))
  +sec('Экспериментальные параметры','local','<details class="advanced" '+(showDiagExperiment?'open':'')+' id="diagAdvanced"><summary>FOV, маска и эмуляция сети</summary>'
    +select('maskMode','Маска FOV',[['cached','Кэш вокруг камеры'],['viewport','Прежний способ'],['off','Не рисовать']])
    +select('maskQuality','Разрешение маски',[[1,'100%'],[.75,'75%'],[.5,'50%'],[.25,'25%']])
    +select('prediction','Предсказание FOV',[['on','Включено'],['off','Серверный FOV (A/B)']])
    +'<h4 style="margin-top:12px">Входящие сообщения</h4>'
    +select('incomingDelay','Задержка, мс',numberOptions([0,50,100,200,300,500,1000]))
    +num('incomingJitter','Джиттер, мс',0,1000)
    +num('incomingBatch','Пакетирование, мс',0,1000)
    +actions(action('holdIn','Пауза входящих на 300 мс'))
    +'<h4 style="margin-top:12px">Исходящие сообщения</h4>'
    +select('outgoingDelay','Задержка, мс',numberOptions([0,50,100,200,300,500,1000]))
    +num('outgoingJitter','Джиттер, мс',0,1000)
    +num('outgoingBatch','Пакетирование, мс',0,1000)
    +actions(action('holdOut','Пауза исходящих на 300 мс'))
    +note('Эмуляция и режим сравнения маски действуют в этой вкладке. Для реального A/B-теста необходимы соответствующие права.')+'</details>',
    note('Отдельные отчёты сервера, карта маршрутов и CPU-профиль остаются в диагностике NPC. Общий TXT содержит доступные результаты.'));
  }
}

export function drawFovPreview(S){
 const c=$('fovCanvas');if(!c)return;const x=c.getContext('2d'),W=c.width,H=c.height,ox=W/2,oy=H/2,r=96,heading=-Math.PI/2;
 x.fillStyle=getComputedStyle(document.documentElement).getPropertyValue('--inset');x.fillRect(0,0,W,H);x.strokeStyle='#88888822';for(let i=0;i<W;i+=22){x.beginPath();x.moveTo(i,0);x.lineTo(i,H);x.stroke();x.beginPath();x.moveTo(0,i);x.lineTo(W,i);x.stroke();}
 const shape=visionShape((S.angleOverride||120),S.shape,S.near*12,S.offset*12);x.fillStyle='#eab66b33';x.strokeStyle='#eab66b';x.lineWidth=1.5;x.beginPath();for(let i=0;i<=720;i++){const u=-Math.PI+2*Math.PI*i/720,d=shape.limit(Math.abs(u),r),px=ox+d*Math.cos(heading+u),py=oy+d*Math.sin(heading+u);if(i===0)x.moveTo(px,py);else x.lineTo(px,py);}x.closePath();x.fill();x.stroke();x.beginPath();x.arc(ox,oy,12,0,Math.PI*2);x.fillStyle='#8c9ea0';x.fill();x.strokeStyle='#dededb';x.stroke();
 x.beginPath();x.moveTo(ox,oy-7);x.lineTo(ox-4,oy+1);x.lineTo(ox+4,oy+1);x.closePath();x.fillStyle='#20262a';x.fill();
}
