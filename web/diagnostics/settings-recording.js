import {npcReportText} from './npc-recording.js';

export function downloadReport(text){
 const link=document.createElement('a');
 link.download='atlas-diagnostics-'+new Date().toISOString().replaceAll(':','-')+'.txt';
 link.href=URL.createObjectURL(new Blob([text],{type:'text/plain;charset=utf-8'}));
 link.click();setTimeout(()=>URL.revokeObjectURL(link.href),1000);
}

// One recording can outlive the settings dialog. Wait for the final NPC
// packet (including a partial report on disconnect) before offering the TXT.
export class SettingsRecording {
 constructor(fov,npc,journal,refresh){
  Object.assign(this,{fov,npc,journal,refresh});
  this.options={recordFov:true,recordNpc:false,recordTech:false,traffic:false,logLevel:'WARN'};
  npc.onRecordingChange=phase=>{
   if(!this.record?.recordNpc)return;
   if(phase==='started'){this.pending=false;refresh();}
   if(phase==='error'){
    this.pending=false;
    if(npc.wire)refresh();else this.finish(false);
   }
   if(phase==='finished')this.finish(true);
  };
  this.elapsed=()=>{
   const s=Math.floor((Date.now()-this.record.start)/1000);
   return Math.floor(s/60)+':'+String(s%60).padStart(2,'0');
  };
 }
 toggle(){
  if(this.pending)return;
  if(this.record){
   if(this.record.recordNpc&&this.npc.wire){
    if(!this.npc.request())throw Error('Не удалось остановить запись NPC');
    this.pending=true;
   }else this.finish(false);
   return;
  }
  const opts=this.options;
  if(opts.recordNpc&&(this.npc.wire||this.npc.toggle.disabled)||opts.recordFov&&this.fov.recording)throw Error('Сначала завершите текущую запись в диагностике');
  if(opts.recordNpc){
   this.npc.traffic.checked=opts.traffic;
   if(!this.npc.request())throw Error('Не удалось запустить запись NPC');
   this.pending=true;
  }
  this.reset();
  this.record={...opts,start:Date.now(),marks:[],previousLevel:this.journal.level};
  if(opts.recordFov){this.fov.startRecording();this.fov.updateUI();}
  if(opts.recordTech)this.journal.setLevel(opts.logLevel.toLowerCase());
 }
 mark(stage){
  if(!this.record)return;
  const marks=this.record.marks;
  if(marks.length>=256)marks.shift();
  marks.push(this.elapsed()+(stage?' · Новый этап':' · Рывок'));
  if(this.record.recordFov)this.fov.mount.querySelector(stage?'[data-stage]':'[data-mark]').click();
 }
 finish(withNPC){
  const r=this.record;if(!r)return;
  this.pending=false;
  const start=new Date(r.start).toISOString();
  const parts=['ATLAS · '+start+' — '+this.elapsed(),...r.marks];
  if(r.recordFov){this.fov.stopRecording();this.fov.updateUI();parts.push(this.fov.report());}
  if(withNPC&&this.npc.report){
   this.completedNPC=this.npc.startedAt;
   parts.push(npcReportText(this.npc.report,this.npc.samples,null,null),this.npc.intervals);
  }else if(r.recordNpc)parts.push('Нет данных записи NPC.');
  if(r.recordTech){
   if(this.journal.level===r.logLevel.toLowerCase())this.journal.setLevel(r.previousLevel);
   window.dispatchEvent(new Event('atlas-diagnostic-export'));
   parts.push('Журнал · '+r.logLevel,JSON.stringify(this.journal.context),
    ...this.journal.events.values().filter(line=>line.slice(0,24)>=start));
  }
  this.record=null;
  this.lastReport=parts.join('\n');
  this.refresh();
 }
 reset(){this.lastReport=null;this.completedNPC=null;this.showReport=false;}
}
