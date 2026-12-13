// Screen-space preview: use the same local trace and authoritative effect
// names as movementStatus. Never guess which of multiple sources granted a
// particular effect; in that case show the names in the destination card.
const MAX_MARKERS=12, MAX_CARDS=5;
const pendingReason='Расчёт пространственных эффектов';
const interpolate=(a,b,t)=>({x:a.x+(b.x-a.x)*t,y:a.y+(b.y-a.y)*t});
export function movementGuideModel(a,b,status,contact=null){
 const pending=status.reason===pendingReason,blocked=!!status.reason&&!pending||!!contact&&!status.allowed&&a.x===b.x&&a.y===b.y;
 const effects=status.effects||[],metrics=status.metrics||[];
 const markers=blocked&&status.reason==='Путь перекрыт'?[]:status.previewPlan?.markers||[];
 const labelled=markers.length===1&&effects.length>0;
 const hits=markers.slice(0,MAX_MARKERS).map((m,i)=>({point:interpolate(a,b,m.t),tone:'warning',title:m.kind==='area'?'Вход в область':'Пересечение',lines:labelled?effects:[],card:i<MAX_CARDS&&(labelled||markers.length<=MAX_CARDS)}));
 if(contact)hits.push({point:contact.point,tone:'bad',title:'Путь ограничен',lines:[],card:true});
 const lines=[...(blocked?[status.reason||'Путь ограничен']:pending?['Расчёт эффектов…']:[]),...metrics,...(!labelled?effects:[])];
 if(markers.length>MAX_MARKERS)lines.push(`Пересечений: ${markers.length}`);
 return {tone:pending?'warning':blocked?'bad':'ok',hits,contact,labelledEffects:labelled?effects:[],destination:{point:b,tone:blocked?'bad':pending||effects.length?'warning':'ok',title:blocked?'Движение недоступно':pending?'Перемещение · расчёт':'Перемещение',lines,card:true}};
}
const clip=(v,min,max)=>Math.max(min,Math.min(max,v));
const overlap=(a,b)=>Math.max(0,Math.min(a.x+a.w,b.x+b.w)-Math.max(a.x,b.x))*Math.max(0,Math.min(a.y+a.h,b.y+b.h)-Math.max(a.y,b.y));
function wrap(text,max){
 const value=String(text);if(value.length<=max)return [value];
 const lines=[];let rest=value;
 while(rest.length>max){let cut=rest.lastIndexOf(' ',max);if(cut<Math.floor(max/2))cut=max;lines.push(rest.slice(0,cut));rest=rest.slice(cut).trimStart();if(lines.length===2){lines.push(rest.length>max?rest.slice(0,max-1)+'…':rest);return lines;}}
 return [...lines,rest];
}
export function layoutMovementCards(model,width,height,source,radius){
 if(width<100||height<50)return [];
 const result=[],occupied=[{x:source.x-radius,y:source.y-radius,w:radius*2,h:radius*2},{x:model.destination.point.x-radius,y:model.destination.point.y-radius,w:radius*2,h:radius*2}];
 const inputs=[model.destination,...model.hits.filter(h=>h.card)];
 for(const input of inputs){
  const p=input.point;if(p.x<0||p.y<0||p.x>width||p.y>height)continue;
  const maxWidth=Math.min(270,width-16),maxChars=Math.max(6,Math.floor((maxWidth-26)/7));
  const lines=input.lines.flatMap(s=>wrap(s,maxChars)),maxLines=Math.min(5,Math.max(0,Math.floor((height-40)/15)));const displayed=lines.slice(0,maxLines);if(displayed.length&&lines.length>maxLines)displayed[displayed.length-1]=displayed.at(-1).slice(0,maxChars-1)+'…';
  const title=wrap(input.title,maxChars)[0];
  const w=Math.min(maxWidth,Math.max(96,26+Math.max(title.length,...displayed.map(l=>l.length))*7)),h=24+displayed.length*15;
  const gap=input===model.destination?radius+8:17;
  const candidates=[[gap,-h-9],[-w-gap,-h-9],[gap,9],[-w-gap,9],[-w/2,-h-gap],[-w/2,gap],[gap,-h/2],[-w-gap,-h/2]];
  let best=null,score=Infinity;
  for(const [dx,dy] of candidates){const x=clip(p.x+dx,8,Math.max(8,width-w-8)),y=clip(p.y+dy,8,Math.max(8,height-h-8));const box={x,y,w,h};const cost=occupied.reduce((n,o)=>n+overlap(box,o),0)*100+Math.hypot(x-p.x,y-p.y);if(cost<score){score=cost;best=box;}}
  if(!best)continue;
  // Always keep destination; omit a secondary card rather than overlap it.
  if(input!==model.destination&&occupied.some(o=>overlap(best,o)>4))continue;
  occupied.push({x:best.x-4,y:best.y-4,w:best.w+8,h:best.h+8});result.push({...best,point:p,tone:input.tone,title,lines:displayed,hasEffects:input!==model.destination&&input.lines.length>0});
 }
 if(model.labelledEffects?.length&&!result.some(card=>card.hasEffects)){
  // If the only effect card was offscreen or too crowded, preserve its text
  // in the destination card instead of silently dropping it.
  return layoutMovementCards({...model,labelledEffects:[],destination:{...model.destination,lines:[...model.labelledEffects,...model.destination.lines]}},width,height,source,radius);
 }
 return result;
}
