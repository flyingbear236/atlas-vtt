const mib=1024*1024,historyLimit=300,eventLimit=128;
const fmt=(n,d=1)=>Number.isFinite(n)?n.toFixed(d):'н/д';
const delta=(a,b,key)=>b[key]-a[key];

export function activitySummary(admin){
 const counts={enabled:0,walking:0,waiting:0,turning:0,stopped:0,retry:0,manual:0};
 for(const [id,a] of Object.entries(admin.config.actors||{})){
  if(!a.enabled)continue;
  counts.enabled++;
  const {activity='',stop='',manual}=admin.statuses[id]||{};
  if(stop){
   counts.stopped++;
   if(stop.includes('повтор позже'))counts.retry++;
   if(manual)counts.manual++;
  }else if(activity.startsWith('Поворот'))counts.turning++;
  else if(/^(В пути|Прогулка|Побег)/.test(activity))counts.walking++;
  else if(/^(Ожидание|Пребывание)/.test(activity))counts.waiting++;
 }
 return counts;
}

// Keep numeric data only. No token names, map coordinates, free text,
// roster, command bodies or authentication data in the downloadable log.
export function intervalStats(a,b,frames,loopMS,playbackMS){
 const seconds=(b.at-a.at)/1000;
 if(seconds<=0||b.wsOut<a.wsOut||b.work.Searches<a.work.Searches)return null;
 const samples=frames.slice().sort((x,y)=>x-y);
 const work=k=>delta(a.work,b.work,k),nav=k=>delta(a.nav,b.nav,k);
 const searches=work('Searches'),searchMS=nav('SearchUS')/1000;
 const trips=nav('Trips')||0;
 const r={
  time:new Date(b.at).toISOString(),seconds,tokens:b.tokens,clients:b.clients,speed:b.speed,...b.activity,
  paused:b.paused===a.paused?Number(!!b.paused):null,segments:b.segments??0,fov:Number(!!b.fov),fog:Number(!!b.fog),
  routes:b.routes,scheduled:b.scheduled,zones:b.zones,playing:b.client.playing,
  areas:b.areas??null,areaReplans:a.nav.AreaReplans==null||b.nav.AreaReplans==null?null:nav('AreaReplans'),
  decisions:work('Decisions'),retries:work('Retries'),searches,direct:nav('Direct'),blocked:nav('Blocked'),
  trips,legsPerTrip:trips?nav('TripLegs')/trips:null,
  farLinks:nav('FarLinks')||0,retainedTurns:nav('RetainedTurns')||0,busyLegs:nav('BusyLegs')||0,
  expanded:nav('Widenings'),budget:nav('BudgetStops'),checks:work('EdgeChecks'),hits:nav('CacheHits'),
  builds:work('GraphBuilds'),nodes:b.nodes,edges:b.edges,searchMS,meanSearchMS:searches?searchMS/searches:null,
  maxSearchEverMS:b.nav.LongestUS/1000,events:nav('Events'),late:nav('LateEvents'),
  auraPairs:work('AuraPairs'),sight:work('SightSchedules'),plans:work('PlanMessages'),entries:work('PlanEntries'),
  cpuCores:a.cpu>=0&&b.cpu>=a.cpu?(b.cpu-a.cpu)/seconds:null,cores:b.cores,heapMB:b.heap/mib,
  allocMBps:(b.alloc-a.alloc)/mib/seconds,gc:b.gc-a.gc,
  commits:b.db&&a.db?b.db.commits-a.db.commits:null,
  writeKBps:b.db&&a.db?(b.db.bytes-a.db.bytes)/1024/seconds:null,
  dbMS:b.db&&a.db?(b.db.commitUS-a.db.commitUS)/1000:null,
  dbWaitMS:b.db&&a.db?(b.db.waitUS-a.db.waitUS)/1000:null,
  dbErrors:b.db&&a.db?b.db.errors-a.db.errors:null,dbQueue:b.db?.pending??null,
  downKBps:(b.wsOut-a.wsOut)/1024/seconds,upKBps:(b.wsIn-a.wsIn)/1024/seconds,
  sceneNpcKBps:nav('PacketBytes')/1024/seconds,npcKBps:(b.npcOut-a.npcOut)/1024/seconds,queueKB:b.queued/1024,rttMS:b.rtt,
  tileKBps:(b.client.tileBytes-a.client.tileBytes)/1024/seconds,
  frames:samples.length,rafHz:samples.length?samples.length*1000/samples.reduce((x,y)=>x+y,0):null,
  p95MS:samples[Math.ceil(samples.length*.95)-1]??null,maxFrameMS:samples.at(-1)??null,
  slow:samples.filter(x=>x>50).length,loopMS,playbackMS,
  jsMB:b.jsHeap==null?null:b.jsHeap/mib,imagesMB:b.client.images/mib,
  diskMB:b.client.disk==null?null:b.client.disk/mib,reads:b.client.diskReads-a.client.diskReads,writes:b.client.diskWrites-a.client.diskWrites
 };
 return r;
}

export function concerns(r){
 const messages=[];
 if(r.budget)messages.push('Исчерпан бюджет поиска пути');
 if(r.retries)messages.push('NPC повторяют выбор цели');
 if(r.late)messages.push('События NPC опаздывают более чем на 50 мс');
 if(r.searchMS/r.seconds>100)messages.push('Поиск занял более 100 мс на секунду сцены');
 if(r.p95MS>33.4)messages.push('У клиента длинные интервалы между кадрами');
 if(r.maxFrameMS>=250)messages.push('Пауза между кадрами от 250 мс');
 if(r.queueKB>256)messages.push('Накопилась очередь отправки WebSocket');
 if(r.dbErrors)messages.push('Есть ошибки записи SQLite');
 if(r.dbWaitMS>100)messages.push('Ожидание записи SQLite превысило 100 мс за интервал');
 return messages;
}

function sections(r){
 return [
  ['Поведение на сцене',`Токенов ${r.tokens} · включено NPC ${r.enabled} · скорость ×${r.speed}
В пути ${r.walking} · ждут ${r.waiting} · поворот ${r.turning}
Остановлены ${r.stopped} · вручную ${r.manual} · ждут повтора ${r.retry}
Маршрутов ${r.routes} · в очереди ${r.scheduled} · зон ${r.zones}
Областей эффектов ${r.areas??'н/д'} · перепланирований из-за областей ${r.areaReplans??'н/д'}
Решений ${r.decisions} · повторов ${r.retries} · опозданий ${r.late} из ${r.events}`],
  ['Поиск пути',`Точек на этаже ${r.nodes} · связей в кэше ${r.edges}
Поисков ${r.searches} · напрямую ${r.direct} · перекрыто ${r.blocked}
Расширений ${r.expanded} · остановок по бюджету ${r.budget}
Проверок ${r.checks} · попаданий в кэш ${r.hits}
Принято маршрутов ${r.trips} · отрезков на маршрут ${fmt(r.legsPerTrip,2)}
Дальних связей A* ${r.farLinks} · сохранено поворотов ${r.retainedTurns} · повторных проходов ${r.busyLegs}
Всего ${fmt(r.searchMS)} мс · среднее ${fmt(r.meanSearchMS,2)} мс
Максимум за жизнь сцены ${fmt(r.maxSearchEverMS)} мс`],
  ['Сервер · все кампании',`CPU процесса ${fmt(r.cpuCores,2)} ядра · лимит Go ${r.cores}
Куча Go ${fmt(r.heapMB)} МиБ · выделено ${fmt(r.allocMBps)} МиБ/с · GC ${r.gc}
SQLite · записей ${fmt(r.commits,0)} · ≈ ${fmt(r.writeKBps)} КиБ/с
Запись ${fmt(r.dbMS)} мс · очередь ${fmt(r.dbWaitMS)} мс · ошибок ${fmt(r.dbErrors,0)}`],
  ['Сеть · это подключение',`WS ↓ ${fmt(r.downKBps)} ↑ ${fmt(r.upKBps)} КиБ/с · отклик ${fmt(r.rttMS,0)} мс
Из входящих пакетов планы и статусы NPC ${fmt(r.npcKBps)} КиБ/с
Очередь ${fmt(r.queueKB)} КиБ · тайлы ↓ ${fmt(r.tileKBps)} КиБ/с
Планы и статусы всем (${r.clients} подключений) ${fmt(r.sceneNpcKBps)} КиБ/с`],
  ['Клиент · активная вкладка',`Кадровый цикл ${fmt(r.rafHz)} Гц · p95 ${fmt(r.p95MS)} мс · максимум ${fmt(r.maxFrameMS)} мс · пауз >50 мс ${r.slow}
Обработка сообщений WS ${fmt(r.dispatchMS)} мс · максимум ${fmt(r.maxDispatchMS)} мс
Цикл ${fmt(r.loopMS)} мс · из них воспроизведение NPC ${fmt(r.playbackMS)} мс
Куча JS ${fmt(r.jsMB)} МиБ · изображения ${fmt(r.imagesMB)} МиБ
Дисковый кэш ${fmt(r.diskMB)} МиБ · чтений ${r.reads} · записей ${r.writes}`]
 ];
}

const notes=`Интервалы примерно по 2 с. Время в таблице UTC. Фоновая вкладка пропускается.
Показатели сцены включают все этажи. Точки и кэш графа показаны для текущего этажа после первого обхода.
CPU в занятых ядрах и куча Go относятся ко всему процессу. Время поиска и цикла — прошедшее время, включая паузы.
Память JS доступна лишь в части браузеров. Изображения и кэш — учёт приложения. Полная RAM и CPU вкладки недоступны.
SQLite — оценка объёма задач писателя со служебными данными. Физический ввод-вывод ОС не измеряется.
WS — размер JSON без заголовков. Отдельно учтены npcPlans и npcAdmin без снимков. Отклик включает очередь сервера.
События вкладки используют часы клиента (UTC), таблица — часы сервера. Паузы кадров и долгие задачи могут перекрываться.
Пороги подсказок эвристические. Для сравнения запишите отрезки с паузой сцены и с активными NPC.`;

function comparison(rows){
 const lines=['Сравнение стабильных интервалов по состоянию паузы сцены'];
 for(const paused of [1,0]){
  const group=rows.filter(r=>r.paused===paused);
  if(!group.length)continue;
  const seconds=group.reduce((sum,r)=>sum+r.seconds,0);
  const mean=k=>group.every(r=>Number.isFinite(r[k]))?group.reduce((sum,r)=>sum+r[k]*r.seconds,0)/seconds:null;
  const rate=k=>group.reduce((sum,r)=>sum+r[k],0)/seconds;
  lines.push((paused?'На паузе':'Без паузы')+' · '+fmt(seconds)+' с',
   'CPU сервера '+fmt(mean('cpuCores'),2)+' ядра · поиск '+fmt(rate('searchMS'))+' мс/с · цикл клиента '+fmt(rate('loopMS'))+' мс/с',
   'Планы и статусы всем '+fmt(mean('sceneNpcKBps'))+' КиБ/с · SQLite ≈ '+fmt(mean('writeKBps'))+' КиБ/с');
 }
 return lines;
}

export function reportText(rows,events=[]){
 const header=['ATLAS · Поведение NPC · v2','События вкладки (UTC, последние '+eventLimit+')',...events,''];
 if(!rows.length)return events.length?[...header,'Нет полных серверных интервалов',notes].join('\r\n'):'';
 const keys=Object.keys(rows[0]),last=rows.at(-1);
 const alerts=new Map();
 for(const r of rows)for(const issue of concerns(r))alerts.set(issue,(alerts.get(issue)||0)+1);
 return [...header,rows[0].time+' — '+last.time,
  'Интервалов в отчёте '+rows.length,'','Сигналы за запись (количество интервалов)',
  ...[...alerts].map(([issue,n])=>issue+' · '+n),alerts.size?'':'Пороги не превышены',
  ...comparison(rows),'','Последний интервал',...sections(last).flat(),'',
  notes,'',keys.join('\t'),...rows.map(r=>keys.map(k=>r[k]===null?'NA':typeof r[k]==='number'?+r[k].toFixed(3):r[k]).join('\t'))].join('\r\n');
}

export class NPCDiagnostics{
 constructor(manager){this.manager=manager;this.serial=0;this.rows=[];this.events=[];}
 get active(){return this.visible||!!this.recording?.wire;}
 event(label,at=Date.now()){
  if(!this.active)return;
  this.events.push(new Date(at).toISOString()+' · '+label);
  if(this.events.length>eventLimit)this.events.shift();
 }
 dispatch(type,ms){
  this.dispatchMS+=ms;
  this.maxDispatchMS=Math.max(this.maxDispatchMS,ms);
  if(ms>=100){
   const kind=['snapshot','areaState','npcPlans','npcAdmin','characterDisplayChanged','visionPatch','regionPatch','fogPatch'].includes(type)?type:'прочее';
   this.event('Обработка WS · '+kind+' · '+fmt(ms)+' мс');
  }
 }
 open(){
  if(this.visible)return;
  this.visible=true;
  const panel=this.panel=document.createElement('section');
  panel.className='npc-monitor map-tool-panel';
  panel.setAttribute('role','dialog');panel.setAttribute('aria-label','Диагностика поведения NPC');
  panel.innerHTML=`<header><strong>Показатели NPC</strong><button type="button" class="subtle" data-compact>Свернуть</button>
   </header><div data-recording></div>
   <footer><button type="button" class="subtle" data-close>Закрыть панель</button>
   <button type="button" class="subtle" data-reset>Очистить интервалы</button></footer>
   <small data-state></small><small data-alert></small><div data-readings></div>
   <details><summary>Как читать показатели</summary><small data-notes></small></details>`;
  this.manager.stage.append(panel);
  const el=k=>panel.querySelector('[data-'+k+']');
  el('close').onclick=()=>this.close();
  el('reset').onclick=()=>{if(confirm('Удалить накопленные замеры и начать новую запись?'))this.reset();};
  this.compact=el('compact');
  this.compact.onclick=()=>this.setCompact(!this.minimized);
  this.controls=el('recording');
  this.recording?.place(this.controls);
  el('notes').textContent=notes;
  this.status=el('state');this.alert=el('alert');this.readings=el('readings');
  this.visibility=()=>{
   this.event(document.hidden?'Вкладка скрыта':'Вкладка активна');
   this.clearIntervalData(true);this.previous=null;this.pending=null;this.status.textContent='Жду новый интервал…';
  };
  document.addEventListener('visibilitychange',this.visibility);
  const context=this.manager.key();
  this.reset(this.context===context);this.context=context;
  if(!this.visible)return;
  if(globalThis.PerformanceObserver?.supportedEntryTypes?.includes('longtask')){
   this.observer=new PerformanceObserver(list=>this.longTasks(list.getEntries()));
   this.observer.observe({entryTypes:['longtask']});
  }
  this.timer=setInterval(()=>this.poll(),2000);
 }
 setCompact(small){
  this.minimized=small;
  this.panel.classList.toggle('compact',small);
  this.compact.textContent=small?'Развернуть':'Свернуть';
  this.manager.panel.hidden=small;
  if(!small)this.manager.refresh();
  else this.manager.changed();
 }
 longTasks(entries){
  for(const entry of entries)if(entry.duration>=100)this.event('Долгая задача браузера · '+fmt(entry.duration)+' мс',performance.timeOrigin+entry.startTime);
 }
 close(){
  if(!this.visible)return;
  clearInterval(this.timer);
  document.removeEventListener('visibilitychange',this.visibility);
  if(this.observer){this.longTasks(this.observer.takeRecords());this.observer.disconnect();this.observer=null;}
  this.event('Панель закрыта');
  this.recording?.place();
  this.minimized=false;
  if(!this.manager.mode)this.manager.panel.hidden=false;
  this.panel.remove();this.visible=false;this.previous=this.pending=null;
  this.clearIntervalData(true);
 }
 clearIntervalData(breakSequence=true){
  this.frames=[];this.loopMS=0;this.playbackMS=0;this.dispatchMS=0;this.maxDispatchMS=0;
  if(breakSequence)this.last=null;
 }
 reset(resume=false){
  if(!resume){this.rows=[];this.events=[];this.observer?.takeRecords();}
  this.previous=this.pending=null;this.clearIntervalData();
  this.event(resume?'Панель открыта':'Начало интервалов');
  if(!globalThis.PerformanceObserver?.supportedEntryTypes?.includes('longtask'))this.event('Браузер не предоставляет данные о долгих задачах');
  this.status.textContent=this.rows.length?'В записи интервалов · '+this.rows.length:'Собираю первый интервал…';this.alert.textContent='';
  this.readings.replaceChildren();
  this.poll();
 }
 poll(){
  const m=this.manager,state=m.getState();
  if(!m.allowed()||!m.admin||m.context!==m.key()){this.close();return;}
  if(document.hidden||this.recording?.wire)return;
  const now=performance.now();
  if(this.lastPoll&&now-this.lastPoll<1050)return;
  if(this.pending&&now-this.pending.at<5000)return;
  if(this.pending){this.status.textContent='Нет ответа за 5 с';this.event('Нет ответа на замер · '+fmt(now-this.pending.at)+' мс');this.previous=null;this.clearIntervalData(false);}
  this.lastPoll=now;
  const nonce=++this.serial;
  if(m.transmit({type:'npcDiagnostics',sceneId:state.scene.id,previewRevision:state.previewRevision||0,diagnosticNonce:nonce})){
   this.pending={nonce,at:now};
  }else{
   this.pending=this.previous=null;this.status.textContent='Нет связи с сервером';this.event('Нет связи с сервером');this.clearIntervalData(false);
  }
 }
 frame(now,active,ms){
  if(!active){this.last=null;return;}
  if(this.last!==null){
   const gap=now-this.last;
   if(this.frames.length<4096)this.frames.push(gap);
   if(gap>=250)this.event('Пауза между кадрами · '+fmt(gap)+' мс');
  }
  if(ms>=100)this.event('Цикл отрисовки · '+fmt(ms)+' мс');
  this.last=now;this.loopMS+=ms;
 }
 receive(msg,received){
  const m=this.manager;
  if(!this.visible||!this.pending||msg.diagnosticNonce!==this.pending.nonce||document.hidden||
    !m.allowed()||!m.admin||m.context!==m.key()||msg.sceneId!==m.getState().scene.id||msg.floorId!==m.floor())return;
  this.sample(msg,received-this.pending.at);
 }
 sample(msg,rtt){
  const m=this.manager;
  if(!this.active)return;
  if(document.hidden||!m.allowed()||!m.admin||msg.sceneId!==m.getState()?.scene?.id||msg.floorId!==m.floor()){
   this.previous=null;
   this.clearIntervalData();
   return;
  }
  if(this.context!==m.key()){
   this.previous=null;
   this.context=m.key();
   this.clearIntervalData();
  }
  const data={...msg,rtt,client:m.resources(),jsHeap:performance.memory?.usedJSHeapSize,
   speed:m.admin.config.speedScale||1,activity:activitySummary(m.admin),
   zones:Object.keys(m.admin.config.zones||{}).length+(m.admin.temporary?.length||0)};
  this.pending=null;
  const r=this.previous&&intervalStats(this.previous,data,this.frames,this.loopMS,this.playbackMS);
  if(r){r.dispatchMS=this.dispatchMS;r.maxDispatchMS=this.maxDispatchMS;}
  this.previous=data;this.clearIntervalData(false);
  if(!r)return;
  this.rows.push(r);if(this.rows.length>historyLimit)this.rows.shift();
  if(!this.visible)return;
  this.status.textContent='Интервал '+fmt(r.seconds)+' с · в записи '+this.rows.length+' из '+historyLimit+' последних замеров';
  this.alert.textContent=concerns(r).join('\n');
  this.readings.replaceChildren(...sections(r).map(([title,value])=>{
   const section=document.createElement('section'),h=document.createElement('strong'),text=document.createElement('div');
   h.textContent=title;text.textContent=value;section.append(h,text);return section;
  }));
 }
 startRecording(){
  this.context=this.manager.key();
  this.previous=this.pending=null;
  this.rows=[];this.events=[];this.clearIntervalData();
  this.event('Начало записи');
 }
 text(){
  if(this.observer)this.longTasks(this.observer.takeRecords());
  return reportText(this.rows,this.events);
 }
}
