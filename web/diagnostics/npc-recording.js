import {summarize} from './render-diagnostics.js';
import {trafficHTML,trafficSummary} from './npc-traffic.js';

const sampleLimit = 4096;

class NPCWireMetrics {
 constructor(){
  this.probes = new Map();
  this.pending = new Map();
  this.commands = new Map();
  this.rtt = [];
  this.offeredPings = 0;
  this.movers = new Set();
  this.sentMoves = 0;
  this.playerMoveUpdates = 0;
  this.serverErrors = 0;
  this.lastError = '';
  this.sendErrors = 0;
  this.limited = false;
 }
 ping(nonce, now){
  if(this.probes.size >= sampleLimit){this.limited = true;return;}
  this.probes.set(nonce, now);
  this.offeredPings++;
 }
 sent(command, now){
  const {type, client, seq, token} = command;
  if(type === 'diagnosticPing')this.ping(command.diagnosticNonce,now);
  if(type === 'move' || type === 'final' || type === 'combatMove'){
   this.sentMoves++;
   if(token?.id && this.movers.size < sampleLimit)this.movers.add(token.id);
  }
  if(!seq || !client)return;
  const key = client + '/' + seq;
  if(this.pending.has(key))return;
  if(this.pending.size >= sampleLimit){this.limited = true;return;}
  if(!this.commands.has(type))this.commands.set(type, {offered:0, accepted:0, rejected:0, delays:[]});
  const count = this.commands.get(type);
  count.offered++;
  this.pending.set(key, {count, now});
 }
 receive(msg, now){
  if(msg.type === 'diagnosticPong'){
   const sent = this.probes.get(msg.diagnosticNonce);
   if(sent === undefined)return;
   this.probes.delete(msg.diagnosticNonce);
   this.rtt.push(now - sent);
  }else if(msg.type === 'ack'){
   const key = msg.client + '/' + msg.seq;
   const request = this.pending.get(key);
   if(!request)return;
   this.pending.delete(key);
   const count = request.count;
   if(msg.error){
    count.rejected++;
    this.lastError = msg.errorCode || 'rejected';
   }
   else count.accepted++;
   if(count.delays.length < sampleLimit)count.delays.push(now - request.now);
   else this.limited = true;
  }else if(msg.type === 'move' && this.movers.has(msg.id)){
   this.playerMoveUpdates++;
  }else if(['error','storageError','saveError','fatal'].includes(msg.type)){
   this.serverErrors++;
   this.lastError = msg.errorCode || msg.type;
  }
 }
 report(){
  const commands = {};
  for(const [type, {offered, accepted, rejected, delays}] of this.commands){
   commands[type] = {offered, accepted, rejected, unconfirmed:offered-accepted-rejected, ackMs:summarize(delays)};
  }
  const areas = commands.areaCreate;
  return {
   offeredPings:this.offeredPings, pongs:this.rtt.length, pingUnconfirmed:this.probes.size, pingMs:summarize(this.rtt),
   offeredAreas:areas?.offered ?? 0, areaAccepted:areas?.accepted ?? 0, areaRejected:areas?.rejected ?? 0,
   areaUnconfirmed:areas?.unconfirmed ?? 0, areaAckMs:areas?.ackMs ?? null,
   sentMoves:this.sentMoves, playerMoveUpdates:this.playerMoveUpdates, serverErrors:this.serverErrors,
   sendErrors:this.sendErrors, lastError:this.lastError, commands, clientTrackingLimited:this.limited
  };
 }
}

function download(blob, extension){
 const link = document.createElement('a');
 link.href = URL.createObjectURL(blob);
 link.download = 'atlas-npc-' + new Date().toISOString().replace(/[:.]/g,'-') + extension;
 link.click();
 setTimeout(()=>URL.revokeObjectURL(link.href),1000);
}

export function npcReportText(report, samples, fov, profile){
 const route=report.traffic?trafficSummary(report.traffic):null;
 const lines = [
  'ATLAS · Ручной тест NPC', 'Начало UTC  ' + report.startedAt,
  'Длительность, с  ' + report.elapsedSeconds.toFixed(2),
  ...(report.stopReason === 'disconnect' ? ['Обрыв связи. Последний замер сервера, с  ' + (report.serverSampleSeconds ?? 'нет данных')] : []),
  'Двигались NPC  ' + (report.measuredMovedNPCs ?? 'нет данных'),
  'Перемещения отправлены  ' + report.sentMoves + ' · Обновления позиции  ' + report.playerMoveUpdates,
  'Области подтверждены  ' + report.areaAccepted + ' / ' + report.offeredAreas,
  'Ошибки сервера  ' + report.serverErrors,
  ...(report.measuredZoneResamples!=null?[
   'Новая точка в зоне  '+report.measuredZoneResamples+' · Отклонено целей до поиска  '+report.measuredGoalRejects,
   'Раздельные области при поиске  '+report.measuredRegionRejects+' · Исчерпан бюджет поиска  '+report.measuredBudgetStops,
   'Путей со смещением  '+report.measuredOffsetPaths+' · Скруглений  '+report.measuredRoundedTurns+' · Проверок отрезков  '+report.measuredOffsetChecks
  ]:[]),
  ...(report.measuredTrips!=null?[
   'Принято маршрутов  '+report.measuredTrips+' · Отрезков на маршрут  '+(report.measuredTrips?(report.measuredTripLegs/report.measuredTrips).toFixed(2):'—'),
   'Дальних связей A*  '+report.measuredFarLinks+' · Сохранено поворотов  '+report.measuredRetainedTurns+' · Повторных проходов по ячейкам  '+report.measuredBusyLegs,
   'Время поиска, мс  '+(report.measuredSearchUS/1000).toFixed(1)+' · Проверок  '+report.measuredEdgeChecks+' · Попаданий в кэш  '+report.measuredCacheHits+' · Расширений  '+report.measuredWidenings
  ]:[]),
  'RTT p50 / p95 / p99 / max, мс  ' + (report.pingMs ? ['p50','p95','p99','max'].map(k=>report.pingMs[k]).join(' / ') : '—'),
  'CPU, память и GC относятся ко всему процессу сервера. Сеть и подтверждения относятся к этой вкладке.',
  'Потери HP учитывают списания hp и aura_hp. В npcResourceLoss указаны списания каждого ресурса по источникам.',
  ...(route?[
   'Карта движения · выбранный при старте этаж. Файл содержит координаты.',
   'Участки движения  '+route.legs+' · Длина в единицах карты  '+route.distance,
   'Доля пути в 10% самых посещаемых ячеек  '+route.topDecileDistancePercent+'%',
   'Известные проходимые рёбра  '+route.open+' · Из них без выборов A*  '+route.unusedBySearch,
   'Нет в кеше  '+route.unknown+' · Заблокированы  '+route.blocked,
   'Рёбра в edges записаны как [откуда, куда, выборы A*, после спрямления]. Нумерация с нуля.',
   'matrix2bit содержит Base64, пара i→j по индексу i*N+j, от младших битов. 0 неизвестно, 1 закрыто, 2 открыто.',
   'legsF64LE содержит Base64, по пять Float64 LE на участок [x0, y0, x1, y1, скорость].',
   'walls содержит [x0, y0, x1, y1, сторона блокировки]. Зоны показывают попытки и построенные маршруты.',
   'В trafficSummary raw учитывает выборы A*, planned — после спрямления, walked — полные участки с концами в вершинах. Прямые пути входят в тепловую карту.',
   ...route.warnings
  ]:[]),
  'Сводка (JSON)', JSON.stringify(route?{...report,trafficSummary:route}:report,null,2),
  'Накопительные показатели от начала записи (JSONL)', ...samples.map(sample=>JSON.stringify(sample))
 ];
 if(fov)lines.push('',fov);
 if(profile)lines.push('', '----- BEGIN cpu.pprof BASE64 -----',profile,'----- END cpu.pprof BASE64 -----');
 return lines.join('\n') + '\n';
}

export class NPCRecording {
 constructor({mount, send, scene, fov, toast, monitor}){
  Object.assign(this,{send,scene,fov,toast});
  this.mount = mount;
  this.home = mount.parentNode;
  this.monitor = monitor;
  monitor.recording = this;
  mount.innerHTML = `<details class="render-diag" open>
   <summary><span>Сервер · NPC</span><strong data-status></strong></summary>
   <div class="render-diag-body">
    <div data-info class="render-diag-live" role="status"></div>
    <div class="render-diag-actions">
     <button type="button" data-toggle>Включить запись NPC</button>
     <button type="button" data-txt disabled>Скачать TXT</button>
     <button type="button" data-export hidden>Скачать cpu.pprof</button>
     <button type="button" data-map hidden>Скачать карту HTML</button>
    </div>
    <label><input type="checkbox" data-traffic> Карта движения текущего этажа</label>
    <small>Включает координаты маршрутов, стен и зон в TXT и отдельную карту HTML. Без имён токенов. Доступно после остановки записи.</small>
    <small>До 5 минут на текущей сцене. TXT включает параллельную запись FOV. CPU-профиль доступен администратору сервера.</small>
   </div></details>`;
  this.status = mount.querySelector('[data-status]');
  this.info = mount.querySelector('[data-info]');
  this.toggle = mount.querySelector('[data-toggle]');
  this.txt = mount.querySelector('[data-txt]');
  this.cpu = mount.querySelector('[data-export]');
  this.traffic = mount.querySelector('[data-traffic]');
  this.map = mount.querySelector('[data-map]');
  this.map.onclick = ()=>{
   if(this.report?.traffic)download(new Blob([trafficHTML(this.report.traffic)],{type:'text/html;charset=utf-8'}),'.html');
  };
  this.toggle.onclick = ()=>this.request();
  this.txt.disabled = false;
  this.txt.onclick = ()=>{
   if(!this.report){
    const live = monitor.text();
    if(!live)return this.toast('Пока нет замеров NPC');
    return download(new Blob([live],{type:'text/plain;charset=utf-8'}),'.txt');
   }
   const text = npcReportText(this.report, this.samples, this.savedFov, this.profile) + this.intervals;
   download(new Blob([text],{type:'text/plain;charset=utf-8'}),'.txt');
  };
  this.cpu.onclick = ()=>{
   const bytes = Uint8Array.from(atob(this.profile),c=>c.charCodeAt(0));
   download(new Blob([bytes],{type:'application/octet-stream'}),'.pprof');
  };
 }
 place(container){
  (container || this.home).prepend(this.mount);
 }
 request(){
  const sceneId = this.scene();
  if(!sceneId && !this.wire)return this.toast('Откройте сцену для записи NPC');
  const type = this.wire ? 'npcRecordingStop' : 'npcRecordingStart';
  const options=!this.wire && this.traffic.checked?{npcTraffic:true}:{};
  if(!this.send({type,sceneId,...options,previewRevision:this.monitor.manager.getState()?.previewRevision||0}))return this.toast('Дождитесь подключения к серверу');
  this.traffic.disabled=true;
  this.toggle.disabled = true;
  this.status.textContent = this.wire ? 'Завершение…' : 'Запуск…';
  return true;
 }
 receive(msg, now){
  if(msg.type === 'npcRecording'){
   if(msg.error){
    this.traffic.disabled=!!this.wire;
    this.toggle.disabled = false;
    this.status.textContent = '';
    this.toast(msg.error);
    this.onRecordingChange?.('error');
   }else if(msg.phase === 'started'){
    this.wire = new NPCWireMetrics();
    this.monitor.startRecording();
    this.samples = [];
    this.report = this.profile = this.savedFov = null;
    this.started = Date.now();
    this.startedAt = msg.startedAt || new Date(this.started).toISOString();
    this.stopped = null;
    this.map.hidden = this.cpu.hidden = this.txt.disabled = true;
    this.toggle.disabled = false;
    this.toggle.textContent = 'Остановить запись NPC';
    this.onRecordingChange?.('started');
    this.info.textContent = msg.profile === 'recording' ? 'Идёт запись CPU и показателей сцены' :
     msg.profile === 'busy' ? 'Идёт запись сцены. CPU-профилировщик занят.' : 'Идёт запись показателей сцены';

   }else if(this.wire && msg.report){
    const {diagnostics,traffic,...summary} = msg.report;
    if(diagnostics)this.monitor.sample(diagnostics,this.fov.lastRTT ?? null);
    this.status.textContent = '● ' + Math.floor(summary.elapsedSeconds) + ' с';
    this.report = {...summary,...this.wire.report()};
    this.samples.push(this.report);
    const r = this.report;
    this.info.textContent = `Двигались NPC  ${r.measuredMovedNPCs} · Поиски  ${r.measuredSearches}\nRTT p95  ${r.pingMs?.p95 ?? '—'} мс · Области  ${r.areaAccepted}/${r.offeredAreas} · Ошибки  ${r.serverErrors}`;
    if(msg.phase === 'stopped'){
     if(traffic)this.report={...this.report,traffic};
     this.finish(msg.cpuProfile);
    }
   }
   return true;
  }
  this.wire?.receive(msg,now);
  return false;
 }
 fovText(){
  const fov = this.fov;
  if((fov.recording || fov.ended) && Date.parse(fov.started) <= (this.stopped ?? Date.now()) &&
     (!fov.ended || Date.parse(fov.ended) >= this.started))return fov.report();
  return this.savedFov;
 }
 finish(profile){
  this.intervals = this.monitor.text();
  this.stopped = Date.now();
  this.savedFov = this.fovText();
  this.wire = null;
  this.monitor.previous = null;
  this.profile = profile;
  this.toggle.disabled = false;
  this.toggle.textContent = 'Включить запись NPC';
  this.txt.disabled = !this.report;
  this.cpu.hidden = !profile;
  this.traffic.disabled = false;
  this.traffic.checked = false;
  this.map.hidden = !this.report?.traffic;
  if(this.report?.traffic?.geometryChanged)this.info.textContent+='\nГеометрия изменилась. Карта содержит только первую часть записи.';
  this.status.textContent = this.report ? 'Готово · ' + Math.round(this.report.elapsedSeconds) + ' с' : '';
  if(this.report?.profile === 'sizeLimit')this.info.textContent += '\nПрофиль CPU превысил 4 МиБ.';
  this.onRecordingChange?.('finished');
  if(this.report?.stopReason === 'limit')this.toast('Запись NPC завершена. TXT доступен в диагностике FOV.');
 }
 disconnected(){
  this.toggle.disabled = false;
  this.traffic.disabled = false;
  if(!this.wire){this.onRecordingChange?.('error');return;}
  this.report = {
   scenario:'manual', startedAt:this.startedAt, ...this.report, ...this.wire.report(),
   stopReason:'disconnect', serverSampleSeconds:this.report?.elapsedSeconds ?? null,
   elapsedSeconds:(Date.now()-this.started)/1000, profile:'disconnected'
  };
  this.finish(null);
  this.status.textContent = 'Обрыв связи · частичный отчёт';
  if(!this.samples.length)this.info.textContent = 'До обрыва получены только клиентские показатели.';
 }
}
