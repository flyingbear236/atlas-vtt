// Local diagnostic instrumentation. No gameplay messages are reordered or dropped
// independently: overload closes the transport so normal snapshot recovery can run.
export class IncomingDelay {
 constructor({now=()=>performance.now(),schedule=(fn,ms)=>setTimeout(fn,ms),cancel=id=>clearTimeout(id),random=Math.random,deliver,overflow,maxCount=256,maxChars=8*1024*1024}={}){
  Object.assign(this,{now,schedule,cancel,random,deliver,overflow,maxCount,maxChars});this.queue=[];this.chars=0;this.timer=null;this.delay=0;this.jitter=0;this.batch=0;this.until=0;
 }
 hold(ms){this.until=this.now()+ms;for(const item of this.queue)item.due=Math.max(item.due,this.until);this.arm();}
 remove(predicate){
  this.queue=this.queue.filter(item=>{if(!predicate(item.message))return true;this.chars-=item.chars;return false;});
  this.arm();
 }
 configure(delay,jitter,batch=0){this.delay=delay;this.jitter=jitter;this.batch=batch;if(!delay&&!jitter&&!batch){this.until=0;for(const item of this.queue)item.due=this.now();this.arm();}}
 push(message,received,chars){
  if(!this.queue.length&&!this.delay&&!this.jitter&&!this.batch&&received>=this.until){this.deliver(message,received);return;}
  if(this.queue.length>=this.maxCount||this.chars+chars>this.maxChars){this.clear();this.overflow();return;}
  let due=received+Math.max(0,this.delay+(this.random()*2-1)*this.jitter);
  if(this.batch)due=(Math.floor(due/this.batch)+1)*this.batch;
  due=Math.max(due,this.until);
  this.queue.push({message,received,chars,due:Math.max(due,this.queue.at(-1)?.due??0)});this.chars+=chars;if(this.timer===null)this.arm();
 }
 arm(){if(this.timer!==null)this.cancel(this.timer);this.timer=null;if(this.queue.length)this.timer=this.schedule(()=>this.drain(),Math.max(0,this.queue[0].due-this.now()));}
 drain(){this.timer=null;const start=this.now();let n=0;while(this.queue.length&&this.queue[0].due<=this.now()&&n++<8){const item=this.queue.shift();this.chars-=item.chars;this.deliver(item.message,item.received);if(this.now()-start>=8)break;}this.arm();}
 clear(){if(this.timer!==null)this.cancel(this.timer);this.timer=null;this.queue=[];this.chars=0;this.until=0;}
}

const MAX_WINDOWS=600,MAX_EVENTS=200,MAX_SAMPLES=4096;
export function summarize(values){
 if(!values?.length)return null;
 const sorted=[...values].sort((a,b)=>a-b),n=sorted.length,q=p=>sorted[Math.max(0,Math.ceil(n*p)-1)];
 const round=x=>Math.round(x*100)/100;
 return {n,mean:round(sorted.reduce((a,b)=>a+b,0)/n),p50:round(q(.5)),p95:round(q(.95)),p99:round(q(.99)),max:round(sorted[n-1])};
}
export class RenderDiagnostics {
 constructor({mount,send,context,now=()=>performance.now(),canCompareMask=()=>false,changed=()=>{}}){
  Object.assign(this,{mount,send,context,now,canCompareMask,changed});this.delay=0;this.jitter=0;this.outDelay=0;this.outJitter=0;this.batch=0;this.outBatch=0;
  const direction=(prefix,label)=>`<label>Задержка ${label}, мс<select data-${prefix}delay>${[0,50,100,200,300,500,1000].map(n=>'<option>'+n+'</option>').join('')}</select></label>
   <label>Джиттер ${label}, ± мс<select data-${prefix}jitter>${[0,25,50,100,200,500].map(n=>'<option>'+n+'</option>').join('')}</select></label>
   <label>Пачки ${label}, мс<select data-${prefix}batch><option>0</option><option>100</option><option>200</option><option>350</option></select></label>
   <button type="button" data-${prefix}hold>Пауза ${label} на 300 мс</button>`;
  this.nonce=0;this.maskMode='cached';this.maskQuality=1;this.prediction=true;this.recording=false;this.reset();
  mount.innerHTML=`<details class="render-diag" open><summary><span>FPS / сеть</span><strong data-summary>—</strong></summary><div class="render-diag-body"><div data-live class="render-diag-live">Сбор показателей…</div><div class="render-diag-controls">${direction('','входящих')}${direction('out-','исходящих')}<label>Маска FOV<select data-mask-mode><option value="cached">Кэш вокруг камеры</option><option value="viewport">Прежний способ</option><option value="off">Не рисовать</option></select></label><label>Разрешение маски<select data-mask-quality><option value="1">100%</option><option value="0.75">75%</option><option value="0.5">50%</option><option value="0.25">25%</option></select></label><label>Предсказание FOV<select data-prediction><option value="on">Включено</option><option value="off">Серверный FOV (A/B)</option></select></label></div><small>Сравнение маски — только для ГМа / Player View. Только эта вкладка. RTT измеряется без эмуляции.</small><div data-warning role="status" class="render-diag-warning"></div><div class="render-diag-actions"><button type="button" data-record>Начать запись</button><button type="button" data-stage>Новый этап</button><button type="button" data-mark>Отметить рывок</button><button type="button" data-reset>Сброс замеров</button><button type="button" data-export>Скачать TXT</button></div></div></details>`;
  this.networkInputs=['delay','jitter','out-delay','out-jitter','batch','out-batch'].map(name=>mount.querySelector('[data-'+name+']'));
  for(const [prefix,key] of [['','incoming'],['out-','outgoing']])mount.querySelector('[data-'+prefix+'hold]').onclick=()=>{this[key]?.hold(300);this.event('queue_hold',{direction:key,ms:300});};
  for(const input of this.networkInputs)input.onchange=()=>this.configure(...this.networkInputs.map(node=>Number(node.value)));
  this.maskModeInput=mount.querySelector('[data-mask-mode]');this.maskQualityInput=mount.querySelector('[data-mask-quality]');this.predictionInput=mount.querySelector('[data-prediction]');
  this.predictionInput.onchange=()=>this.configurePrediction(this.predictionInput.value==='on');
  this.maskModeInput.value=this.maskMode;this.maskQualityInput.value=String(this.maskQuality);
  this.maskModeInput.onchange=this.maskQualityInput.onchange=()=>this.configureMask(this.maskModeInput.value,Number(this.maskQualityInput.value));
  mount.querySelector('[data-record]').onclick=()=>{if(this.recording)this.stopRecording();else this.startRecording();this.updateUI();};
  mount.querySelector('[data-stage]').onclick=()=>{if(!this.recording)return;this.stage++;this.event('test_stage',{stage:this.stage,context:this.context(),delay_ms:this.delay,jitter_ms:this.jitter,...this.maskOptions()});this.marker=`Этап ${this.stage}`;this.updateUI();};
  mount.querySelector('[data-mark]').onclick=()=>{if(!this.recording)return;this.event('visual_stutter',{context:this.context(),delay_ms:this.delay,jitter_ms:this.jitter,stage:this.stage,...this.maskOptions()});this.marker='Рывок отмечен: '+((this.now()-this.start)/1000).toFixed(1)+' с';this.updateUI();};
  mount.querySelector('[data-reset]').onclick=()=>{this.reset();this.updateUI();};mount.querySelector('[data-export]').onclick=()=>this.download();
  this.longTaskSupported=false;
  if(typeof PerformanceObserver!=='undefined'&&PerformanceObserver.supportedEntryTypes?.includes('longtask')){
   try{this.longTaskObserver=new PerformanceObserver(list=>{for(const entry of list.getEntries()){if(entry.startTime<this.start)continue;this.count('long_tasks');this.sample('long_task_ms',entry.duration);}});this.longTaskObserver.observe({type:'longtask'});this.longTaskSupported=true;}catch{this.longTaskObserver?.disconnect();}
  }
  this.updateUI();
 }
 predictionEnabled(){return !this.canCompareMask()||this.prediction;}
 configurePrediction(enabled){if(!this.canCompareMask())return;this.prediction=!!enabled;this.event('prediction_config',{enabled:this.prediction});this.changed();this.updateUI();}
 maskOptions(){const opts=this.canCompareMask()?{mode:this.maskMode,quality:this.maskQuality}:{mode:'cached',quality:1};if(this.frameIntervalMs!==null)opts.frameMs=this.frameIntervalMs;return opts;}
 configureMask(mode,quality){
  if(!this.canCompareMask())return;
  if(!['cached','viewport','off'].includes(mode)||![1,.75,.5,.25].includes(quality))return;
  this.maskMode=mode;this.maskQuality=quality;this.event('mask_config',{mode,quality});this.changed();this.updateUI();
 }
 startRecording(){this.recording=true;this.reset();}
 stopRecording(){if(!this.recording)return;const now=this.now();this.event('recording_stopped');if(now>this.windowStart)this.retain(this.currentWindow(now));this.recording=false;this.ended=new Date().toISOString();}
 reset(){this.started=new Date().toISOString();this.ended=null;this.start=this.now();this.windowStart=this.start;this.samples={};this.counts={};this.windows=[];this.events=[];this.stage=1;this.lastRaf=null;this.frameIntervalMs=null;this.lastDraw=null;this.lastCamera=null;this.lastHeading=null;this.predictionCoverage=null;this.predictionOutsideStreak=0;this.lastReceive=null;this.lastProjection=null;this.lastMoveSend=null;this.pendingDraw=null;this.lastRTT=null;this.pendingPing=null;this.latest=null;this.warning='';this.marker='';this.event('reset',{delay_ms:this.delay,jitter_ms:this.jitter,...this.maskOptions(),prediction_enabled:this.predictionEnabled(),context:this.context()});}
 event(type,extra={}){if(!this.recording)return;this.events.push({t_ms:Math.round(this.now()-this.start),type,...extra});if(this.events.length>MAX_EVENTS)this.events.shift();}
 retain(window){this.windows.push(window);if(this.windows.length>MAX_WINDOWS)this.windows.shift();}
 maskResult(result,ms){this.sample('mask_cpu_ms',ms);if(result.status==='hit')this.count('mask_cache_hit');else if(result.status==='rebuild'){this.count('mask_rebuild');this.count('mask_rebuild_'+result.reason);this.sample('mask_rebuild_cpu_ms',ms);}else this.count('mask_'+result.status);if(result.pixels)this.sample('mask_raster_pixels',result.pixels);if(result.padded)this.count('mask_padded_draws');if(result.zoomReused)this.count('mask_zoom_reused');
  this.sample('mask_soft_edges_cpu_ms',result.softMs);this.sample('mask_reveal_cpu_ms',result.revealCpuMs);this.sample('mask_aux_prepare_cpu_ms',result.auxMs);this.sample('mask_composite_cpu_ms',result.composeMs);
  if(result.auxPixels!==undefined)this.sample('mask_polish_aux_pixels',result.auxPixels);
  if(result.shortReveal)this.count('mask_reveal_short_skipped');
  if(result.softMode&&result.softMs!==undefined)this.count('mask_soft_'+result.softMode);
  // Existing app.js reports aggregate polish only when extra rasters exist.
  if(!result.polishPixels&&result.softMode){this.sample('mask_polish_cpu_ms',result.polishMs);this.sample('mask_polish_pixels',0);}
 }
 // Record abrupt angular changes, without exposing observer IDs.
 headingFrame(key,frame){
  if(!this.recording||!key||!frame||!Number.isFinite(frame.displayed)){this.lastHeading=null;return;}
  const prev=this.lastHeading;this.lastHeading={key,...frame};
  if(!prev||prev.key!==key)return;
  const jump=Math.abs(((frame.displayed-prev.displayed+540)%360+360)%360-180);
  this.sample('fov_heading_step_deg',jump);
  if(jump>=30){this.count('fov_heading_jump');this.event('fov_heading_jump',{previous:prev.displayed,displayed:frame.displayed,requested:frame.requested,authority:frame.authority,token:frame.token,source:frame.source,aim:frame.aim,previous_requested:prev.requested,previous_source:prev.source});}
 }
 cameraFrame(now,active,camera,viewport){
  if(!active){this.lastCamera=null;return false;}
  const previous=this.lastCamera;this.lastCamera={x:camera.x,y:camera.y,scale:camera.scale,w:viewport.w,h:viewport.h,now};
  if(!previous||previous.w!==viewport.w||previous.h!==viewport.h||now<=previous.now)return false;
  const dt=now-previous.now,zoom=previous.scale!==camera.scale;
  const pan=previous.x!==camera.x||previous.y!==camera.y;
  if(!pan&&!zoom)return false;
  this.count('camera_changed_frames');this.sample('camera_motion_raf_gap_ms',dt);
  if(dt>25)this.count('camera_motion_gap_gt25ms');if(dt>50)this.count('camera_motion_gap_gt50ms');
  if(zoom){this.count('camera_zoom_frames');this.sample('camera_zoom_log_per_s',Math.abs(Math.log(camera.scale/previous.scale))*1000/dt);}
  else if(pan){this.count('camera_pan_frames');this.sample('camera_pan_speed_css_px_s',Math.hypot(camera.x-previous.x,camera.y-previous.y)*camera.scale*1000/dt);}
  return true;
 }
 count(key,n=1){this.counts[key]=(this.counts[key]||0)+n;}
 sample(key,value){if(!Number.isFinite(value)||value<0)return;const a=this.samples[key]??=[];if(a.length<MAX_SAMPLES)a.push(value);else this.count('sample_cap');}
 networkSettings(){return {delay_ms:this.delay,jitter_ms:this.jitter,out_delay_ms:this.outDelay,out_jitter_ms:this.outJitter,batch_ms:this.batch,out_batch_ms:this.outBatch};}
 configure(delay,jitter,outDelay=0,outJitter=0,batch=0,outBatch=0){
  if(delay!==this.delay||jitter!==this.jitter||batch!==this.batch)this.incoming?.configure(delay,jitter,batch);
  if(outDelay!==this.outDelay||outJitter!==this.outJitter||outBatch!==this.outBatch)this.outgoing?.configure(outDelay,outJitter,outBatch);
  Object.assign(this,{delay,jitter,outDelay,outJitter,batch,outBatch});
  const values=[delay,jitter,outDelay,outJitter,batch,outBatch];
  this.networkInputs.forEach((node,i)=>node.value=String(values[i]));
  this.event('emulation',this.networkSettings());this.updateUI();
 }
 attach(deliver,overflow,write,clock={}){
  this.incoming?.clear();this.outgoing?.clear();this.pendingPing=null;this.lastRTT=null;this.lastReceive=null;this.lastProjection=null;this.lastMoveSend=null;this.pendingDraw=null;
  const make=(direction,deliver)=>new IncomingDelay({now:this.now,...clock,deliver,overflow:()=>{
   this.event('queue_overflow',{direction});this.count('queue_overflow');this.warning='Очередь переполнена. Эмуляция отключена, переподключение.';
   this.incoming.clear();this.outgoing.clear();this.configure(0,0);overflow();
  }});
  this.incoming=make('incoming',deliver);
  this.outgoing=make('outgoing',write);
  this.incoming.configure(this.delay,this.jitter,this.batch);
  this.outgoing.configure(this.outDelay,this.outJitter,this.outBatch);
  this.event('socket_connecting');return this.incoming;
 }
 transmit(type,message,command){
  const item={type,message,command};
  if(type==='diagnosticPing')this.outgoing.deliver(item);
  else this.outgoing.push(item,this.now(),message.length);
 }
 motion(track,step,now){
  if(step>0)this.sample('motion_step_ms',step);
  this.sample('motion_jitter_ms',track.jitter);
  this.sample('motion_reserve_ms',track.time-track.cursor);
  this.sample('motion_goal_ms',track.delay);
  this.sample('motion_lag_ms',Math.max(0,now-track.origin-track.cursor));
 }
 sceneCleared(){this.setPredictionCoverage(null);this.lastCamera=null;this.lastHeading=null;this.lastReceive=null;this.lastProjection=null;this.lastMoveSend=null;this.pendingDraw=null;this.event('scene_cleared');}
 disconnected(incoming,code){incoming.clear();if(this.incoming!==incoming)return;this.outgoing?.clear();this.setPredictionCoverage(null);this.pendingPing=null;this.lastRTT=null;this.lastReceive=null;this.lastProjection=null;this.lastMoveSend=null;this.pendingDraw=null;this.event('socket_closed',{code});}
 sent(type,chars){this.count('ws_sent');this.count('ws_out_chars',chars);if(type==='view')this.count('region_requested');if(type==='move'){const now=this.now();this.count('move_sent');if(this.lastMoveSend!==null)this.sample('move_send_gap_ms',now-this.lastMoveSend);this.lastMoveSend=now;}else if(type==='final'||type==='combatMove'||type==='visionDirection'||type==='visionDirectionPreview'||type==='visionDirectionFinal')this.count('sent_'+type);}
 dispatched(received){this.count('ws_dispatched');this.sample('ws_receive_to_dispatch_ms',this.now()-received);}
 receive(msg,received,chars,parseMs){this.count('ws_received');this.count('ws_chars',chars);this.sample('json_parse_ms',parseMs);if(msg.type==='visionPatch'){this.count('fov_received');this.sample('fov_message_chars',chars);if(this.lastReceive!==null)this.sample('fov_arrival_gap_ms',received-this.lastReceive);this.lastReceive=received;}if(msg.type==='snapshot'){this.count('snapshot_received');this.sample('snapshot_message_chars',chars);}if(msg.type==='regionPatch'){this.count('region_received');this.sample('region_message_chars',chars);}}
 regionPatch(msg,received,applyMs){this.count('region_applied');this.sample('region_apply_ms',applyMs);this.sample('region_receive_to_apply_ms',this.now()-received);this.sample('server_region_prepare_ms',msg.regionDiagnostic?.prepareMs);this.count('region_tokens_upserted',Object.keys(msg.tokens||{}).length);this.count('region_elements_upserted',Object.keys(msg.elements||{}).length);this.count('region_tokens_removed',msg.removedTokens?.length||0);this.count('region_elements_removed',msg.removedElements?.length||0);}

 pong(msg,received){if(this.pendingPing?.nonce!==msg.diagnosticNonce)return;const rtt=received-this.pendingPing.sent;this.pendingPing=null;if(this.lastRTT!==null)this.sample('rtt_jitter_ms',Math.abs(rtt-this.lastRTT));this.lastRTT=rtt;this.sample('rtt_ms',rtt);}
 projection(msg,received,applyMs,vision){const now=this.now();this.count(msg.type==='snapshot'?'snapshot_applied':'fov_applied');this.sample(msg.type==='snapshot'?'snapshot_apply_ms':'fov_patch_apply_ms',applyMs);if(!vision){this.lastProjection=null;this.pendingDraw=null;return;}this.sample('fov_receive_to_apply_ms',now-received);this.sample('server_vision_call_ms',msg.visionDiagnostic?.visionMs);this.sample('server_last_vision_build_ms',msg.visionDiagnostic?.buildMs);this.sample('server_projection_prepare_ms',msg.visionDiagnostic?.prepareMs);if(this.lastProjection!==null)this.sample('fov_apply_gap_ms',now-this.lastProjection);this.lastProjection=now;if(this.pendingDraw)this.count('fov_superseded_before_draw');this.pendingDraw={received,applied:now};}
 setPredictionCoverage(status){this.predictionCoverage=status;if(!status?.outside)this.predictionOutsideStreak=0;}
 frame(now,active){if(!active){this.lastRaf=null;this.frameIntervalMs=null;this.lastDraw=null;this.lastCamera=null;this.lastHeading=null;this.setPredictionCoverage(null);return;}if(this.lastRaf!==null){const gap=now-this.lastRaf;if(gap>0&&gap<=250)this.frameIntervalMs=this.frameIntervalMs===null?gap:this.frameIntervalMs*.8+gap*.2;this.sample('raf_gap_ms',gap);if(gap>25)this.count('raf_gap_gt25ms');if(gap>50)this.count('raf_gap_gt50ms');
  const coverage=this.predictionCoverage;
  // Integrate time spent displaying a local pose, not number of recalculations.
  // The tick may close a window between rAF callbacks; attribute only the
  // portion inside this window to its totals.
  if(coverage&&gap>=0){const elapsed=Math.max(0,now-Math.max(this.lastRaf,this.windowStart));this.count('prediction_pose_ms',elapsed);if(coverage.public)this.count('prediction_public_pose_ms',elapsed);if(coverage.outside){this.count('prediction_outside_ms',elapsed);if(!coverage.unrestricted)this.count('prediction_restricted_outside_ms',elapsed);this.predictionOutsideStreak+=gap;this.sample('prediction_outside_streak_ms',this.predictionOutsideStreak);}}
 }this.lastRaf=now;this.count('raf');}
 draw(now,ms,cameraMoved=false){this.count('draw');this.sample('draw_cpu_ms',ms);if(cameraMoved){this.count('camera_motion_draws');this.sample('camera_motion_draw_cpu_ms',ms);}if(this.lastDraw!==null)this.sample('draw_gap_including_idle_ms',now-this.lastDraw);this.lastDraw=now;if(this.pendingDraw){const end=this.now();this.sample('fov_apply_to_draw_end_ms',end-this.pendingDraw.applied);this.sample('fov_receive_to_draw_end_ms',end-this.pendingDraw.received);this.pendingDraw=null;}}
 currentWindow(now){const duration=now-this.windowStart;const metrics={};for(const [key,values] of Object.entries(this.samples))metrics[key]=summarize(values);return {t_ms:Math.round(this.windowStart-this.start),duration_ms:Math.round(duration),raf_fps:duration>0?Math.round((this.counts.raf||0)*1000/duration*10)/10:0,draw_fps:duration>0?Math.round((this.counts.draw||0)*1000/duration*10)/10:0,counts:{...this.counts},metrics,context:this.context(),...this.networkSettings(),out_queue:this.outgoing?.queue.length||0,queue:this.incoming?.queue.length||0,stage:this.stage,mask_mode:this.maskOptions().mode,mask_quality:this.maskOptions().quality,prediction_enabled:this.predictionEnabled(),rtt_latest_ms:this.lastRTT===null?null:Math.round(this.lastRTT)};}
 tick(active){const now=this.now();if(active){if(this.pendingPing&&now-this.pendingPing.sent>5000){this.count('ping_timeout');this.lastRTT=null;this.pendingPing=null;}if(!this.pendingPing){const nonce=++this.nonce;if(this.send({type:'diagnosticPing',diagnosticNonce:nonce}))this.pendingPing={nonce,sent:this.now()};}}
  if(now-this.windowStart>=950){this.latest=this.currentWindow(now);if(this.recording)this.retain(this.latest);this.windowStart=now;this.samples={};this.counts={};}this.updateUI();}
 updateUI(){const w=this.latest,fmt=v=>Number.isFinite(v)?v.toFixed(1):'—',rtt=fmt(this.lastRTT),q=this.incoming?.queue.length||0;const m=w?.metrics||{},c=w?.counts||{};
  const allowed=this.canCompareMask();this.maskModeInput.disabled=this.maskQualityInput.disabled=this.predictionInput.disabled=!allowed;
  this.predictionInput.value=this.predictionEnabled()?'on':'off';
  const options=this.maskOptions();if(this.maskModeInput.value!==options.mode)this.maskModeInput.value=options.mode;if(this.maskQualityInput.value!==String(options.quality))this.maskQualityInput.value=String(options.quality);
  this.mount.querySelector('[data-record]').textContent=this.recording?'Остановить запись':'Начать запись';
  this.mount.querySelector('[data-stage]').disabled=this.mount.querySelector('[data-mark]').disabled=!this.recording;
  this.mount.querySelector('[data-export]').disabled=!this.recording&&!this.ended;
  this.mount.querySelector('[data-summary]').textContent=`${fmt(w?.raf_fps)} FPS · ${rtt} мс${this.recording?' · REC':''}${this.warning?' · !':''}`;
  this.mount.querySelector('[data-live]').textContent=`rAF / карта: ${fmt(w?.raf_fps)} / ${fmt(w?.draw_fps)} FPS\nКадр p95 / p99: ${fmt(m.raf_gap_ms?.p95)} / ${fmt(m.raf_gap_ms?.p99)} мс\nРендер / маска p95: ${fmt(m.draw_cpu_ms?.p95)} / ${fmt(m.mask_cpu_ms?.p95)} мс\nRTT / джиттер RTT: ${rtt} / ${fmt(m.rtt_jitter_ms?.p95)} мс\nFOV вход / применено: ${c.fov_received||0} / ${c.fov_applied||0} за окно\nFOV расчёт / патч p95: ${fmt(m.server_last_vision_build_ms?.p95)} / ${fmt(m.fov_patch_apply_ms?.p95)} мс\nFOV вход → кадр p95: ${fmt(m.fov_receive_to_draw_end_ms?.p95)} мс\nОтставание сервера p95: ${fmt(m.fov_offset_css_px?.p95)} px\nПредсказание: ${c.prediction_calculated||0} расч. · ${fmt(m.prediction_cpu_ms?.p95)} мс p95\nВизуальное отставание p95: ${fmt(m.fov_display_offset_css_px?.p95)} px\nПодтверждения позади ввода: ${c.prediction_confirmation_behind_input||0}\nОчереди вход / выход  ${q} / ${this.outgoing?.queue.length||0}\nОтсчёт / разброс доставки p95  ${fmt(m.motion_step_ms?.p95)} / ${fmt(m.motion_jitter_ms?.p95)} мс\nЗапас / цель p50  ${fmt(m.motion_reserve_ms?.p50)} / ${fmt(m.motion_goal_ms?.p50)} мс\nИсчерпания  ${c.motion_starved||0} · коррекция до ${fmt(m.motion_correction_px?.max)} px\nОтставание показа p95 ≈ ${fmt(m.motion_lag_ms?.p95)} мс\nКамера: ${c.camera_changed_frames||0} кадров · ${fmt(m.camera_pan_speed_css_px_s?.p95)} px/с\nКадр при движении p95: ${fmt(m.camera_motion_raf_gap_ms?.p95)} мс\nМаска: ${c.mask_cache_hit||0} попаданий / ${c.mask_rebuild||0} перестроений\nКрая / раскрытие p95: ${fmt(m.mask_soft_edges_cpu_ms?.p95)} / ${fmt(m.mask_reveal_cpu_ms?.p95)} мс\nРегион: ${c.region_requested||0} запр. / ${c.region_applied||0} патч. · ${fmt(m.region_apply_ms?.p95)} мс p95\nСнимки: ${c.snapshot_applied||0} · ${fmt(m.snapshot_apply_ms?.p95)} мс p95\nПовторное использование при зуме: ${c.mask_zoom_reused||0}\nДлинные задачи: ${this.longTaskSupported?c.long_tasks||0:'н/д'} · ${fmt(m.long_task_ms?.max)} мс\n${this.recording?'Запись · этап '+this.stage:this.ended?'Запись завершена':'Ожидание начала записи'}`;
  this.mount.querySelector('[data-warning]').textContent=this.warning||this.marker||'';
 }
 report(){const current=this.currentWindow(this.now());return ['ATLAS RENDER / FOV DIAGNOSTICS v8','UTC start: '+this.started,'UTC stop: '+(this.ended||(this.recording?'recording':'not started')),'UTC export: '+new Date().toISOString(),'Client: '+navigator.userAgent,`DPR: ${devicePixelRatio}; screen: ${screen.width}x${screen.height}; hardwareConcurrency: ${navigator.hardwareConcurrency??'unknown'}`,'Units: ms, CSS px, JSON characters (not wire bytes). rAF FPS is callback rate, draw FPS is actual map draw calls; idle draws are intentionally skipped. CPU timings exclude GPU completion. RTT includes server queue/processing and client event dispatch, excludes both artificial delays. RTT jitter is absolute difference between consecutive probe RTTs. FOV server vision call includes cache hits; server_last_vision_build_ms is the last actual view build duration (snapshots/forced patches can repeat the value), projection prepare includes visibility filtering, excludes serialization and network. FOV offsets compare rendered observer to authoritative eye center, not polygon centroid; only sampled for known observer on current floor. Independent FIFO simulation of incoming and outgoing WebSocket messages, no packet loss or HTTP throttling. motion_lag_ms estimates playback behind the delivery baseline, excluding base transit. motion_jitter_ms is the decaying peak lateness; jitter is uniform ± configured amount, clamped to zero and FIFO. All counts are per window; quantiles use nearest rank. Gaps include intentional inactivity; FOV patch counts exclude full snapshots (tracked separately). FOV age during drag measures time since last applied view, not server-to-client one-way latency. Changing nonzero settings affects new messages; setting delay, jitter and batching to zero releases existing messages in FIFO batches. Hidden/inactive windows are marked by context. Last 600 windows retained; no credentials, token names, IDs or scene contents exported.','Camera motion metrics sample any camera transform change between active rAF frames; pan speed excludes zoom and viewport resize; programmatic jumps may be included. camera_follow_steps counts local WASD camera movement; camera_server_correction counts corrections from rejected movement previews (CSS magnitude sampled separately); camera_viewport_resize counts camera recentering due to stage resize. observer_foreground_draws counts normal token renders above the FOV mask. Long tasks >=50 ms are measured via PerformanceObserver where available (support: '+this.longTaskSupported+'); callback delivery can fall in a later window, no task names collected. Mask modes: cached (overscan), viewport (rebuild on any camera change), off (authorized GM comparison only); quality is relative to DPR. The cached mode pads the raster only when geometry has been stable for 250 ms; changing geometry uses the viewport raster. mask_raster_pixels measures one raster, mask_padded_draws counts padded draws. Mask rebuild timing includes draw CPU submission, not GPU completion. UI refresh counters reflect FOV delta processing only. Recording starts explicitly; live sampling continues when stopped. Stage and settings in window context are end-of-window values; events preserve change timestamps.','Prediction metrics: fov_offset_css_px remains authoritative eye vs displayed token; fov_display_offset_css_px measures actual displayed eye vs rendered token on local motion/turn draws (including fallback and disabled prediction); fov_display_angle_error_deg measures the corresponding angular difference; prediction_unmatched_draws counts draws where input differs from authority but prediction is not applied. prediction_visual_offset_css_px compares local predicted eye vs displayed token on predicted draws, prediction_authoritative_offset_css_px and prediction_authoritative_angle_deg measure divergence from the last confirmed eye. prediction_confirmation_behind_input counts changed server eye metadata that differs from current local pose, not discarded protocol deliveries. prediction_restricted uses the last server eye polygon as a conservative clip; prediction_full_geometry includes editor and hybrid public geometry; prediction_public_geometry counts hybrid calculations and prediction_public_draws counts their draws. prediction_outside_envelope counts restricted calculations with origin outside the last confirmed eye polygon; a lens-only intersection is used until a new projection arrives. prediction_blocked_origin means the full-geometry prediction is inside blocking smoke. prediction_pose_ms, prediction_public_pose_ms, prediction_outside_ms and prediction_restricted_outside_ms are approximate rAF-integrated display durations (ms) for local pose, full public prediction, origin outside confirmation, and outside confirmation without full local prediction (including fallback) respectively. prediction_outside_streak_ms is the running sampled length of an outside episode; use maximum, not the sum. These do not measure polygon area or packet loss. prediction_cpu_ms includes local geometry index rebuild if necessary, excludes rasterization; predicted draws still count mask CPU separately. The prediction toggle is GM-only and also disables intermediate look messages for comparison.','Region metrics: regionPatch is an ordered entity delta for same-floor camera requests; region_apply_ms is client application time; server_region_prepare_ms excludes serialization and network. Snapshot and region message sizes are JSON characters. Region counters are separate from FOV patch counters. mask_zoom_reused counts draws using a raster at a different scale; mask_rebuild_zoom-settle counts final quality rebuilds after zoom. Cached opaque masks only reuse guarded padded rasters with complete viewport coverage.','Polish metrics: mask_soft_edges_cpu_ms measures contour strokes or union feather; mask_reveal_cpu_ms measures temporal history and its reduced-resolution darkness pass; mask_aux_prepare_cpu_ms measures downsampling; mask_composite_cpu_ms measures full-resolution output preparation, shared upscaling and hard-mask copy. mask_polish_aux_pixels counts retained reduced-resolution surfaces, mask_polish_pixels includes all auxiliary and output surfaces when allocated. mask_reveal_short_skipped counts draws with configured reveal below the effective frame interval (minimum 16.67 ms); mask_soft_contour and mask_soft_union count work, not cache hits. Exact hard geometry is unchanged.','Heading diagnostics: fov_heading_step_deg measures the shortest angular change between rendered samples of the same observer. A jump of at least 30 degrees records the requested, authoritative and displayed headings, token heading and rendering source; the event has no observer ID.','EVENTS (JSONL)',...this.events.map(e=>JSON.stringify(e)),'WINDOWS (JSONL)',...this.windows.map(w=>JSON.stringify(w)),...(this.recording&&current.duration_ms>0?[JSON.stringify(current)]:[])].join('\n')+'\n';}
 download(){const url=URL.createObjectURL(new Blob([this.report()],{type:'text/plain;charset=utf-8'}));const a=document.createElement('a');a.href=url;a.download=`atlas-render-diagnostics-${new Date().toISOString().replace(/[:.]/g,'-')}.txt`;document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);}
}
