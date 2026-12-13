import {paint} from '../themes/theme.js';
import {formatDistance,settingsOf} from '../map/map-tools.js';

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

// Player hints contain only explicitly public reaction policies, never effect IDs.
// The server always checks the trace.
const cross=(ax,ay,bx,by)=>ax*by-ay*bx;
function hitParameter(a,b,c,d,includeStart=false){
 const rx=b.x-a.x,ry=b.y-a.y,sx=d.x-c.x,sy=d.y-c.y,den=cross(rx,ry,sx,sy);
 if(Math.abs(den)<=Number.EPSILON*4*(Math.abs(rx*sy)+Math.abs(ry*sx)))return null;
 const t=cross(c.x-a.x,c.y-a.y,sx,sy)/den,u=cross(c.x-a.x,c.y-a.y,rx,ry)/den;
 return (includeStart?t>=0:t>0)&&t<=1&&u>=0&&u<=1?t:null;
}
function diskHit(a,b,c,r){const dx=b.x-a.x,dy=b.y-a.y,px=a.x-c.x,py=a.y-c.y,k=px*px+py*py-r*r;if(k<=0)return 0;const len=dx*dx+dy*dy;if(!len)return null;const p=px*dx+py*dy,disc=p*p-len*k;if(disc<0)return null;const t=(-p-Math.sqrt(disc))/len;return t>=0&&t<=1?t:null;}
let geometryCache;
function guideEdges(state,floor){
 const geometry=state?.obstacles?.geometry,presets=state?.obstaclePresets,hints=state?.actionHints;
 if(geometryCache?.geometry===geometry&&geometryCache?.presets===presets&&geometryCache?.floor===floor&&geometryCache?.hints===hints)return geometryCache.edges;
 const edges=[];
 if(geometry&&state.obstacles.floorId===floor)for(const [id,s] of Object.entries(geometry.segments||{})){
  if(s.open)continue;const a=geometry.nodes[s.a],b=geometry.nodes[s.b],props={...presets?.[s.presetId]?.properties,...s.overrides};
  if(a&&b&&(props.actions||props.actorEffects?.length||props.targetEffects?.length||props.crossingEffects?.some(r=>r.event==='action')))edges.push({id,a,b,preset:s.presetId,props,left:Math.min(a.x,b.x),right:Math.max(a.x,b.x),top:Math.min(a.y,b.y),bottom:Math.max(a.y,b.y)});
 }
 if(!geometry)for(const e of hints||[]){if(e.floorId!==floor)continue;const {a,b}=e;edges.push({id:e.doorId,a,b,preset:e.preset,props:e.policy,left:Math.min(a.x,b.x),right:Math.max(a.x,b.x),top:Math.min(a.y,b.y),bottom:Math.max(a.y,b.y)});}
 geometryCache={geometry,presets,floor,hints,edges};return edges;
}
export function traceActionGuide(state,floor,a,b,policy={},excludedDoor=''){
 const hits=[];if(!state?.spatialActionsEnabled||policy.ignore_spatial||policy.spatial===false)return {hits};
 const category=policy.spatial_category||'default';
 const add=(t,p,side=0)=>{const blocked=(!p.actionSide||p.actionSide===side)&&!!(p.actions?.[category]??p.actions?.default),modified=(!p.effectSide||p.effectSide===side)&&!!(p.modified||p.modifiedCategories?.includes(category)||p.actorEffects?.length||p.targetEffects?.length||p.crossingEffects?.some(r=>r.event==='action'&&(!r.category||r.category===category)));if(blocked||modified)hits.push({t,blocked,modified});};
 const left=Math.min(a.x,b.x),right=Math.max(a.x,b.x),top=Math.min(a.y,b.y),bottom=Math.max(a.y,b.y);
 for(const e of guideEdges(state,floor)){if(e.id===excludedDoor||policy.ignore_obstacle_presets?.includes(e.preset)||e.left>right||e.right<left||e.top>bottom||e.bottom<top)continue;const t=hitParameter(a,b,e.a,e.b);if(t!==null)add(t,e.props,Math.sign(cross(e.b.x-e.a.x,e.b.y-e.a.y,a.x-e.a.x,a.y-e.a.y)));}
 const scale=settingsOf(state).calibration?.metersPerUnit;
 if(scale>0)for(const area of state.areas||[]){const p=area.spatial||area.actionHint;if(!p||area.paused||area.floorId!==floor||policy.ignore_area_categories?.includes(p.category))continue;const t=diskHit(a,b,area.center,area.radiusMeters/scale);if(t===null)continue;if(!area.contour?.length){add(t,p);continue;}let first=t===0&&insideAreaContour(area,a.x,a.y)?0:Infinity;for(let i=0;i<area.contour.length;i++){const h=hitParameter(a,b,area.contour[i],area.contour[(i+1)%area.contour.length],true);if(h!==null)first=Math.min(first,h);}if(first===Infinity&&insideAreaContour(area,b.x,b.y))first=1;if(first!==Infinity)add(first,p);}
 hits.sort((a,b)=>a.t-b.t);return {hits,blocked:hits.some(h=>h.blocked),modified:hits.some(h=>h.modified)};
}
export function actionDoorAt(state,floor,x,y,scale){let found=null,best=8/scale;for(const d of state?.actionDoors||[]){if(d.floorId!==floor)continue;const dx=d.b.x-d.a.x,dy=d.b.y-d.a.y,t=Math.max(0,Math.min(1,((x-d.a.x)*dx+(y-d.a.y)*dy)/(dx*dx+dy*dy))),distance=Math.hypot(x-d.a.x-t*dx,y-d.a.y-t*dy);if(distance<=best){found=d;best=distance;}}return found;}
export function drawActionDoors(ctx,state,floor,scale,view){ctx.save();ctx.lineWidth=3/scale;for(const d of state.actionDoors||[]){if(d.floorId!==floor||Math.max(d.a.x,d.b.x)<view.left||Math.min(d.a.x,d.b.x)>view.right||Math.max(d.a.y,d.b.y)<view.top||Math.min(d.a.y,d.b.y)>view.bottom)continue;ctx.strokeStyle=d.open?paint.ok:paint.warning;ctx.setLineDash(d.open?[4/scale,4/scale]:[]);ctx.beginPath();ctx.moveTo(d.a.x,d.a.y);ctx.lineTo(d.b.x,d.b.y);ctx.stroke();}ctx.restore();}
