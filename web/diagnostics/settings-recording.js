import {npcReportText} from './npc-recording.js';

const quickLimitMs=5*60*1000;

export function downloadReport(text){
 const link=document.createElement('a');
 link.download='atlas-diagnostics-'+new Date().toISOString().replaceAll(':','-')+'.txt';
 link.href=URL.createObjectURL(new Blob([text],{type:'text/plain;charset=utf-8'}));
 link.click();setTimeout(()=>URL.revokeObjectURL(link.href),1000);
}

// One recording can outlive the settings dialog. Wait for the final NPC
// packet (including a partial report on disconnect) before offering the TXT.
export class SettingsRecording {
 constructor(fov,npc,journal,refresh,save=downloadReport){
  Object.assign(this,{fov,npc,journal,save});
  this.refresh=()=>{this.updateIndicator();refresh();};
  this.options={recordFov:true,recordNpc:false,recordTech:false,traffic:false,logLevel:'WARN'};
  npc.onRecordingChange=phase=>{
   if(this.stopOnStart){
    this.stopOnStart=false;
    if(phase==='started')npc.request();
    return;
   }
   const r=this.record;
   if(!r?.recordNpc||r.npcDone)return;
   this.pending=false;
   if(phase==='started'){
    if(r.stopping)this.stop();
    else this.refresh();
    return;
   }
   if(phase==='error'&&npc.wire&&!r.quick){
    r.stopping=r.download=false;this.refresh();return;
   }
   r.npcDone=true;
   if(r.quick)npc.traffic.checked=r.previousTraffic;
   if(phase==='finished'&&npc.report){
    this.completedNPC=npc.startedAt;
    r.npcText=npcReportText(npc.report,npc.samples,null,npc.profile)+'\n'+npc.intervals;
   }
   // Keep the client trace running across connection loss, including reconnects.
   if(r.quick&&!r.stopping&&(phase==='error'||npc.report?.stopReason==='disconnect'))this.refresh();
   else this.finish();
  };
  this.elapsed=()=>{
   const s=Math.floor((Date.now()-this.record.start)/1000);
   return Math.floor(s/60)+':'+String(s%60).padStart(2,'0');
  };
 }
 bindConnection(button,canRecordNPC,toast){
  this.indicator=button;
  button.onclick=()=>{
   try{
    if(this.record){this.record.download=true;this.stop();}
    else if(this.ready)this.download();
    else this.start({recordFov:true,recordNpc:canRecordNPC(),recordTech:true,traffic:true,logLevel:'TRACE'},true);
   }catch(error){toast(error.message);}
  };
  this.updateIndicator();
 }
 updateIndicator(){
  const b=this.indicator;
  if(!b)return;
  const state=this.record?.stopping?'stopping':this.record?'active':this.ready?'ready':'';
  if(state)b.dataset.recording=state;else delete b.dataset.recording;
  const action=this.record?.stopping?'Завершаем запись…':this.record?'Остановить запись и скачать диагностику':
   this.ready?'Скачать записанную диагностику':'Начать запись диагностики на 5 минут, включая доступные профили и маршруты NPC';
  b.title=b.textContent+' · '+action;
  b.setAttribute('aria-label',b.title);
  b.setAttribute('aria-pressed',String(!!this.record));
 }
 toggle(){
  if(this.pending)return;
  if(this.record)this.stop();
  else this.start(this.options);
 }
 start(opts,quick=false){
  if(opts.recordNpc&&(this.npc.wire||this.npc.toggle.disabled)||opts.recordFov&&this.fov.recording)throw Error('Сначала завершите текущую запись в диагностике');
  const previousTraffic=this.npc.traffic.checked;
  if(opts.recordNpc){
   this.npc.traffic.checked=opts.traffic;
   if(this.npc.request())this.pending=true;
   else if(quick){opts.recordNpc=false;this.npc.traffic.checked=previousTraffic;}
   else throw Error('Не удалось запустить запись NPC');
  }
  this.reset();
  this.record={...opts,quick,start:Date.now(),marks:[],previousTraffic,previousLevel:this.journal.level,previousCapture:this.journal.capture};
  if(opts.recordFov){this.fov.startRecording();this.fov.updateUI();}
  if(opts.recordTech)this.journal.setLevel(opts.logLevel.toLowerCase());
  if(quick){
   this.journal.setCapture('all');
   this.limit=setTimeout(()=>this.stop(),quickLimitMs);
  }
  this.refresh();
 }
 stop(){
  const r=this.record;
  if(!r)return;
  // A stalled connection may never deliver the start or stop acknowledgement.
  if(!r.stopping&&r.quick&&r.recordNpc&&!r.npcDone){
   this.stopTimeout=setTimeout(()=>{
    this.stopOnStart=!this.npc.wire;
    if(this.npc.wire&&this.npc.report){
     r.npcText=npcReportText(this.npc.report,this.npc.samples,null,null);
    }
    r.marks.push('Сервер не подтвердил завершение записи. Данные NPC могут быть неполными.');
    this.finish();
   },10000);
  }
  r.stopping=true;
  if(this.pending){this.updateIndicator();return;}
  if(r.recordNpc&&!r.npcDone&&this.npc.wire){
   if(this.npc.request()){
    this.pending=true;this.refresh();return;
   }
   if(!r.quick){r.stopping=r.download=false;throw Error('Не удалось остановить запись NPC');}
  }
  this.finish();
 }
 mark(stage){
  if(!this.record)return;
  const marks=this.record.marks;
  if(marks.length>=256)marks.shift();
  marks.push(this.elapsed()+(stage?' · Новый этап':' · Рывок'));
  if(this.record.recordFov)this.fov.mount.querySelector(stage?'[data-stage]':'[data-mark]').click();
 }
 finish(){
  const r=this.record;if(!r)return;
  clearTimeout(this.limit);clearTimeout(this.stopTimeout);
  this.pending=false;
  const start=new Date(r.start).toISOString();
  const parts=['ATLAS · '+start+' — '+this.elapsed(),...r.marks];
  if(r.recordFov){this.fov.stopRecording();this.fov.updateUI();parts.push(this.fov.report());}
  if(r.recordNpc)parts.push(r.npcText||'Нет данных записи NPC.');
  if(r.recordTech){
   window.dispatchEvent(new Event('atlas-diagnostic-export'));
   if(r.quick)parts.push(this.journal.exportText());
   else parts.push('Журнал · '+r.logLevel,JSON.stringify(this.journal.context),
    ...this.journal.events.values().filter(line=>line.slice(0,24)>=start));
   if(this.journal.level===r.logLevel.toLowerCase())this.journal.setLevel(r.previousLevel);
   if(r.quick&&this.journal.capture==='all')this.journal.setCapture(r.previousCapture);
  }
  this.record=null;
  this.lastReport=parts.join('\n');
  this.ready=true;
  if(r.download)this.download();
  this.refresh();
 }
 download(){
  this.save(this.lastReport);
  this.ready=false;this.updateIndicator();
 }
 reset(){this.ready=false;this.lastReport=null;this.completedNPC=null;this.showReport=false;this.updateIndicator();}
}
