import {journal,diag,diagnosticSubsystems,failureMetadata,scriptLocation as sourceName} from './diagnostic-journal.js';
window.addEventListener('error',event=>{if(event instanceof ErrorEvent)diag('error','frontend.exception',{...failureMetadata(event.error),source:sourceName(event.filename),line:event.lineno,column:event.colno});else if(event.target instanceof HTMLScriptElement)diag('error','frontend.script_failed',{source:sourceName(event.target.src)});},true);
window.addEventListener('unhandledrejection',event=>diag('error','frontend.unhandled_rejection',failureMetadata(event.reason)));
window.addEventListener('webglcontextlost',()=>diag('warn','frontend.graphics_context_lost',{subsystem:'dice'}),true);
const ua=navigator.userAgent, browser=ua.match(/(Edg|Firefox|Chrome|Version)\/([\d.]+)/);journal.setEnvironment({browser:browser?.[1],browser_version:browser?.[2],os:/Android/.test(ua)?'Android':/Windows/.test(ua)?'Windows':/iPhone|iPad/.test(ua)?'iOS':/Macintosh/.test(ua)?'macOS':/Linux/.test(ua)?'Linux':'other'});
export function downloadDiagnosticText(text,prefix='atlas-client'){const url=URL.createObjectURL(new Blob([text],{type:'text/plain;charset=utf-8'}));const a=document.createElement('a');a.href=url;a.download=`${prefix}-${new Date().toISOString().replace(/[:.]/g,'-')}.txt`;a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);}
const button=document.getElementById('technicalLogToggle'),panel=document.getElementById('technicalLogPanel'),level=document.getElementById('technicalLogLevel'),view=document.getElementById('technicalLogView'),output=document.getElementById('technicalLogOutput'),capture=document.getElementById('technicalLogCapture'),filter=document.getElementById('technicalLogFilter');
if(button&&panel&&level&&view&&output&&capture&&filter){
 for(const select of [capture,filter])for(const subsystem of diagnosticSubsystems){const o=document.createElement('option');o.value=subsystem;o.textContent=subsystem;select.append(o);}
 level.value=journal.level;capture.value=journal.capture;let timer=null,seen=0,seenCritical=0,dirty=false,statusTimer=null,observer=null;
 const status=document.getElementById('technicalLogStatus');
 function refreshStatus(){statusTimer=null;if(!panel.open||!status)return;const app=document.getElementById('app');const values=app?.hidden?['Лобби']:['connection','saveStatus','revision'].map(id=>document.getElementById(id)?.textContent?.trim()).filter(Boolean);status.textContent=[...values,`Проблем: ${journal.problems.length} · Критических: ${journal.errors.length} · Подавлено: ${journal.suppressed+journal.problemSuppressed+journal.errorSuppressed}`].join(' · ');}
 function watchStatus(){refreshStatus();observer=new MutationObserver(()=>{if(statusTimer===null)statusTimer=setTimeout(refreshStatus,250);});for(const id of ['connection','saveStatus','revision']){const el=document.getElementById(id);if(el)observer.observe(el,{childList:true,characterData:true,subtree:true});}}
 function stopStatus(){observer?.disconnect();observer=null;clearTimeout(statusTimer);statusTimer=null;}
 function render(){if(timer!==null)clearTimeout(timer);timer=null;if(!dirty)return;dirty=false;const count=journal.problemTotal,critical=journal.errors.length+journal.errors.evicted;const delta=count-seen;button.textContent=delta>0?`Диагностика · ${Math.min(delta,999)}${delta>999?'+':''}`:'Диагностика';button.classList.toggle('has-errors',critical>seenCritical);button.classList.toggle('has-problems',delta>0&&critical<=seenCritical);if(!panel.open)return;seen=count;seenCritical=critical;button.textContent='Диагностика';button.classList.remove('has-errors','has-problems');const ring=view.value==='errors'?journal.errors:view.value==='problems'?journal.problems:view.value==='contexts'?journal.contexts:journal.events;const lines=ring.filteredValues(500,filter.value);const atEnd=output.scrollHeight-output.scrollTop-output.clientHeight<25;output.textContent=lines.length?lines.join(view.value==='contexts'?'\n\n---\n\n':'\n'):'Событий пока нет.';if(atEnd)output.scrollTop=output.scrollHeight;refreshStatus();}
 function schedule(){dirty=true;if(timer===null)timer=setTimeout(render,250);}
 journal.onChange=problem=>{if(problem||panel.open)schedule();};
 function toggle(){if(panel.open){panel.close();return;}panel.showModal();button.setAttribute('aria-expanded','true');watchStatus();dirty=true;render();}
 button.onclick=toggle;panel.addEventListener('close',()=>{stopStatus();button.setAttribute('aria-expanded','false');});document.getElementById('technicalLogClose').onclick=()=>panel.close();
 document.addEventListener('keydown',event=>{if((event.ctrlKey||event.metaKey)&&event.shiftKey&&event.code==='KeyL'&&!event.repeat){event.preventDefault();event.stopPropagation();toggle();}},true);
 level.onchange=()=>{journal.setLevel(level.value);try{localStorage.setItem('atlas-diagnostic-level',level.value);}catch{}diag('info','diagnostics.level_changed',{level:level.value});schedule();};
 capture.onchange=()=>{journal.setCapture(capture.value);try{localStorage.setItem('atlas-diagnostic-capture',capture.value);}catch{}diag('info','diagnostics.capture_changed',{capture:capture.value});schedule();};view.onchange=filter.onchange=schedule;
 const download=()=>{window.dispatchEvent(new Event('atlas-diagnostic-export'));downloadDiagnosticText(journal.exportText());};
 for(const id of ['technicalLogDownload','headerLogDownload','profileLogDownload']){
  const control=document.getElementById(id);
  if(control)control.onclick=download;
 }
}
