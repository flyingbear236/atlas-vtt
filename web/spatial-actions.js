import {formatDistance,settingsOf} from './map-tools.js';

// Scene coordinates are independent of zoom; compare physical meters using the
// same tolerance as the server. Missing calibration only blocks spatial rules.
export function spatialTargetStatus(source,target,settings,rangeMeters=null,required=false){
 const factor=settings?.calibration?.metersPerUnit;
 if(!source||!target||!(factor>0))return {allowed:!required,label:'Масштаб не задан',meters:null};
 const world=Math.hypot(target.x-source.x,target.y-source.y),meters=world*factor;
 return {allowed:rangeMeters==null||meters<=rangeMeters+1e-9,label:formatDistance(world,settings),meters};
}
export function drawAreaCircle(ctx,x,y,r,color,scale,hidden=false){
 if(!Number.isFinite(r)||r<=0)return;
 ctx.save();ctx.beginPath();ctx.arc(x,y,r,0,Math.PI*2);ctx.strokeStyle=color;ctx.fillStyle=color;const alpha=ctx.globalAlpha;ctx.globalAlpha=alpha*(hidden ? .09 : .18);ctx.fill();ctx.globalAlpha=alpha;ctx.lineWidth=1.5/scale;if(hidden)ctx.setLineDash([6/scale,4/scale]);ctx.stroke();ctx.restore();
}
export function drawAreaShape(ctx,area,r,scale,growth=1){
 if(!area.contour?.length){
  drawAreaCircle(ctx,area.center.x,area.center.y,r*growth,area.color,scale,!area.visible);
  return;
 }
 ctx.save();
 ctx.beginPath();
 const center=area.center;
 for(let i=0;i<area.contour.length;i++){
  const p=area.contour[i],x=center.x+(p.x-center.x)*growth,y=center.y+(p.y-center.y)*growth;
  if(i===0)ctx.moveTo(x,y);else ctx.lineTo(x,y);
 }
 ctx.closePath();
 ctx.strokeStyle=ctx.fillStyle=area.color;
 const alpha=ctx.globalAlpha;
 ctx.globalAlpha=alpha*(area.visible?.18:.09);
 ctx.fill();
 ctx.globalAlpha=alpha;
 ctx.lineWidth=1.5/scale;
 if(!area.visible)ctx.setLineDash([6/scale,4/scale]);
 ctx.stroke();
 ctx.restore();
}
export function drawSceneAreas(ctx,state,camera,floor,view){
 const factor=settingsOf(state).calibration?.metersPerUnit;if(!(factor>0))return;
 for(const a of state?.areas||[]){if(a.floorId!==floor)continue;const r=a.radiusMeters/factor,x=a.center.x,y=a.center.y;if(x+r<view.left||x-r>view.right||y+r<view.top||y-r>view.bottom)continue;drawAreaShape(ctx,a,r,camera.scale);}
}

// Transient visuals only: no server timer or persistent scene entity.
const AREA_BURST_MS=700;

export class AreaBursts {
 constructor(){this.entries=[];}
 get active(){return this.entries.length>0;}
 clear(){this.entries.length=0;}
 add(area,now){this.entries.push({...area,started:now});if(this.entries.length>64)this.entries.shift();}
 remaining(executionId,now){
  let ms=0;
  for(const area of this.entries)if(area.executionId===executionId)ms=Math.max(ms,area.started+AREA_BURST_MS-now);
  return ms;
 }
 draw(ctx,state,camera,floor,view,now){
  this.entries=this.entries.filter(a=>now-a.started<AREA_BURST_MS);
  const factor=settingsOf(state).calibration?.metersPerUnit;if(!(factor>0))return;
  for(const a of this.entries){if(a.floorId!==floor)continue;const r=a.radiusMeters/factor,x=a.center.x,y=a.center.y;if(x+r<view.left||x-r>view.right||y+r<view.top||y-r>view.bottom)continue;
   const age=Math.max(0,now-a.started),growth=Math.min(1,.25+.75*age/100),fade=1-Math.max(0,age-100)/600;
   ctx.save();ctx.globalAlpha*=fade;drawAreaShape(ctx,a,r,camera.scale,growth);ctx.restore();
  }
 }
}

export class AreaProjection {
 constructor(){this.contours=new Map();}
 accept(areas=[]){
  const next=new Map();
  const result=areas.map(area=>{
   const contour=area.reuseContour?this.contours.get(area.id):area.contour;
   if(contour?.length)next.set(area.id,contour);
   return area.reuseContour?{...area,contour}:area;
  });
  this.contours=next;
  return result;
 }
}

// Only the already projected scene areas are inspected. No network request.
export function areasAtPoint(state,floor,x,y,gm){
 const factor=settingsOf(state).calibration?.metersPerUnit;if(!(factor>0))return [];
 return (state?.areas||[]).filter(a=>a.floorId===floor&&(gm||a.visible)&&Math.hypot(x-a.center.x,y-a.center.y)*factor<=a.radiusMeters+1e-9&&insideAreaContour(a,x,y));
}

function insideAreaContour(a,x,y){
 const contour=a.contour;
 if(!contour?.length)return true;
 let inside=false;
 for(let i=0,j=contour.length-1;i<contour.length;j=i++){
  const p=contour[j],q=contour[i];
  if((p.y>y)!==(q.y>y)&&x<(q.x-p.x)*(y-p.y)/(q.y-p.y)+p.x)inside=!inside;
 }
 return inside;
}
export function areaInspectionLines(area,gm){
 const lines=[`Радиус: ${area.radiusMeters} м`, `Осталось: ${area.remainingMs<0?'бессрочно':area.remainingMs/1000+' с'}`];
 const v=gm?area.inspection:null;if(!v)return lines;
 const phases={immediate:'Сразу при входе',turn_start:'В начале хода',turn_end:'В конце хода',membership:'При входе, пока персонаж в области'};
 lines.push(`${v.kind==='periodic'?'Изменение характеристики':'Модификатор'}: ${(v.targets||[]).join(', ')}`);
 if(v.formula)lines.push(`Формула: ${v.formula}`);
 if(v.when)lines.push(`Условие: ${v.when}`);
 lines.push(`Срабатывание: ${phases[v.phase]||v.phase}`);
 if(v.intervalMs>0)lines.push(`Вне пошагового режима: ${v.intervalMs/1000} с`);
 lines.push(v.retain?'Сохраняется после выхода':v.kind==='periodic'?'После выхода новые тики прекращаются':'Снимается при выходе');
 if(area.paused||v.timeDisabled)lines.push(area.paused?'Область приостановлена':'Учёт времени отключён');
 return lines;
}
