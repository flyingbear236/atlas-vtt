import {obstacleIntersections,obstacleIntersectionParameter} from '../map/obstacle-collision.js';
import {paint} from '../themes/theme.js';
import {formatDistance,settingsOf} from '../map/map-tools.js';
import {polygonContains,radialContour,visionGeometryIndex} from '../vision/vision-prediction.js';

// Scene coordinates are independent of zoom; compare physical meters using the
// same tolerance as the server. Missing calibration only blocks spatial rules.
export function spatialTargetStatus(source,target,settings,rangeMeters=null,required=false){
 const factor=settings?.calibration?.metersPerUnit;
 if(!source||!target||!(factor>0))return {allowed:!required,label:'Масштаб не задан',meters:null};
 const world=Math.hypot(target.x-source.x,target.y-source.y),meters=world*factor;
 return {allowed:rangeMeters==null||meters<=rangeMeters+1e-9,label:formatDistance(world,settings),meters};
}
function paintArea(ctx,x,y,r,color,scale,hidden,circle){
 const alpha=ctx.globalAlpha;
 const fill=ctx.createRadialGradient(x,y,0,x,y,r);
 fill.addColorStop(0,color+'42');fill.addColorStop(1,color+'14');
 ctx.globalAlpha=alpha*(hidden ? .5 : 1);ctx.fillStyle=fill;ctx.fill();
 ctx.globalAlpha=alpha;ctx.strokeStyle=color;ctx.lineWidth=1.3/scale;
 ctx.setLineDash(hidden?[3/scale,6/scale]:[5/scale,5/scale]);ctx.stroke();
 if(circle&&r*scale>10){
  ctx.beginPath();ctx.arc(x,y,r-5/scale,0,Math.PI*2);
  ctx.setLineDash([]);ctx.lineWidth=1/scale;ctx.globalAlpha=alpha*.15;ctx.stroke();
 }
}
export function drawAreaCircle(ctx,x,y,r,color,scale,hidden=false){
 if(!Number.isFinite(r)||r<=0)return;
 ctx.save();ctx.beginPath();ctx.arc(x,y,r,0,Math.PI*2);
 paintArea(ctx,x,y,r,color,scale,hidden,true);
 ctx.restore();
}
export const directionalArea=area=>area?.shape==='cone'||area?.shape==='line';
export const areaSizeLabel=area=>area?.shape==='square'?'Половина стороны':directionalArea(area)?'Длина':'Радиус';
const extent=(area,r,scale)=>area.shape==='square'?r*Math.SQRT2:area.shape==='line'?Math.hypot(r,area.widthMeters/(2*scale)):r;
function rectangle(area,r,w){
 const {x,y}=area.center;
 if(area.shape==='square')return [{x:x-r,y:y-r},{x:x+r,y:y-r},{x:x+r,y:y+r},{x:x-r,y:y+r}];
 const c=Math.cos(area.heading||0),s=Math.sin(area.heading||0);
 return [[0,-w],[r,-w],[r,w],[0,w]].map(([u,v])=>({x:x+c*u-s*v,y:y+s*u+c*v}));
}
export function aimedArea(form,actor,point){
 if(!directionalArea(form))return {...form,center:point};
 const x=point.x-actor.x,y=point.y-actor.y;
 return x||y?{...form,center:actor,heading:Math.atan2(y,x)}:null;
}

// The editor already receives complete obstacle geometry for its floor.
// The player's outline uses only the authored shape, with no private edges.
let areaPreviewCache;
export function areaAimContour(area,scale,geometry,presets){
 if(!geometry||!area.category||area.ignoreObstacles)return;
 if(areaPreviewCache?.geometry!==geometry||areaPreviewCache.presets!==presets||areaPreviewCache.category!==area.category){
  const edges=[];
  for(const s of Object.values(geometry.segments)){
   const areas=s.overrides?.areas??presets?.[s.presetId]?.properties?.areas;
   if(s.open||!Object.hasOwn(areas||{},area.category)||!areas[area.category])continue;
   const a=geometry.nodes[s.a],b=geometry.nodes[s.b];
   if(a&&b)edges.push([a.x,a.y,b.x,b.y]);
  }
  areaPreviewCache={geometry,presets,category:area.category,index:edges.length?visionGeometryIndex({edges}):null};
 }
 const cache=areaPreviewCache,{x,y}=area.center,r=area.radiusMeters/scale,w=area.widthMeters/(2*scale),heading=area.heading||0;
 if(!cache.index)return;
 const key=[x,y,r,w,heading,area.shape,area.angleDeg].join('/');
 if(cache.key===key)return cache.contour;
 const opts=area.shape==='square'
  ?{limit:a=>r/Math.max(Math.abs(Math.cos(a)),Math.abs(Math.sin(a))),corners:[1,3,5,7].map(n=>n*Math.PI/4)}
  :area.shape==='line'
   ?{limit:a=>Math.min(r/Math.sin(a),w/Math.abs(Math.cos(a))),corners:[Math.atan2(r,w),Math.PI-Math.atan2(r,w)]}
   :undefined;
 cache.key=key;
 cache.contour=radialContour(area.center,extent(area,r,scale),area.shape==='cone'?area.angleDeg:area.shape==='line'?180:360,heading*180/Math.PI,cache.index,false,1,0,0,opts);
 return cache.contour;
}
export function drawAreaShape(ctx,area,r,scale,growth=1,metersPerUnit=1){
 const center=area.center;
 if(!(r>0&&Number.isFinite(r)))return;
 let contour=area.contour;
 if(!area.contour?.length){
  if(area.reuseContour)return;
  if(area.shape==='cone'){
   const heading=area.heading||0,half=area.angleDeg*Math.PI/360;
   ctx.save();ctx.beginPath();ctx.moveTo(center.x,center.y);
   ctx.arc(center.x,center.y,r*growth,heading-half,heading+half);ctx.closePath();
   paintArea(ctx,center.x,center.y,r*growth,area.color,scale,!area.visible,false);ctx.restore();
   return;
  }
  if(area.shape==='line'||area.shape==='square')contour=rectangle(area,r,area.widthMeters/(2*metersPerUnit));
  else{drawAreaCircle(ctx,center.x,center.y,r*growth,area.color,scale,!area.visible);return;}
 }
 ctx.save();ctx.beginPath();
 for(let i=0;i<contour.length;i++){
  const p=contour[i],x=center.x+(p.x-center.x)*growth,y=center.y+(p.y-center.y)*growth;
  if(i===0)ctx.moveTo(x,y);else ctx.lineTo(x,y);
 }
 ctx.closePath();
 paintArea(ctx,center.x,center.y,extent(area,r,metersPerUnit)*growth,area.color,scale,!area.visible,false);
 ctx.restore();
}
// An aura follows the same pose as the token. Never fall back to a
// previously delivered centre after a visibility change or a floor switch.
export function areaAtSource(area,state,visuals,gm=false){
 if(!area.anchorTokenId)return area;
 const token=state.tokens?.[area.anchorTokenId];
 if(!token||area.paused||!gm&&(!area.visible||token.hidden||token.opacity===0))return null;
 const pose=visuals?.get(token.id);
 const center=pose&&pose.floorId===token.floorId&&(pose.transitionRevision??0)===(token.transitionRevision??0)?pose:token;
 return {...area,center,floorId:token.floorId};
}
export function drawSceneAreas(ctx,state,camera,floor,view,labels=[],visuals,gm=false){
 const factor=settingsOf(state).calibration?.metersPerUnit;if(!(factor>0))return;
 for(const raw of state?.areas||[]){
  const a=areaAtSource(raw,state,visuals,gm);
  if(!a||a.floorId!==floor)continue;
  const r=a.radiusMeters/factor,bound=extent(a,r,factor),{x,y}=a.center;
  if(x+bound<view.left||x-bound>view.right||y+bound<view.top||y-bound>view.bottom)continue;
  drawAreaShape(ctx,a,r,camera.scale,1,factor);
  if(!a.name||r*camera.scale<18||a.reuseContour&&!a.contour?.length)continue;
  const scale=camera.scale;
  let top=y-r,bottom=y+r;
  if(a.contour?.length){
   // Anchor on the visible vertical span through the centre of a clipped area.
   top=bottom=y;
   for(let i=0,j=a.contour.length-1;i<a.contour.length;j=i++){
    const p=a.contour[j],q=a.contour[i];
    if((p.x>x)!==(q.x>x)){
     const at=p.y+(x-p.x)*(q.y-p.y)/(q.x-p.x);
     top=Math.min(top,at);bottom=Math.max(bottom,at);
    }
   }
  }
  ctx.save();
  ctx.font='600 11px system-ui';ctx.letterSpacing='1.3px';ctx.textAlign='center';
  const text=a.name.toUpperCase(),width=Math.min(240,r*scale*1.7);
  const w=Math.min(width,ctx.measureText(text).width)+6,left=(x-camera.x)*scale-w/2;
  let baseline=Math.min(y,top+17/scale);
  // Overlapping zones can share a centre. Prefer the opposite rim before stacking.
  const occupied=()=>labels.some(q=>left<q.x+q.w&&left+w>q.x&&Math.abs(q.y-((baseline-camera.y)*scale-13))<18);
  if(occupied()){
   baseline=Math.max(y,bottom-10/scale);
   while(occupied()&&baseline>top+35/scale)baseline-=18/scale;
   if(occupied()){ctx.restore();continue;}
  }
  labels.push({x:left,y:(baseline-camera.y)*scale-13,w,h:18});
  ctx.translate(x,baseline);ctx.scale(1/scale,1/scale);
  ctx.lineWidth=2.5;ctx.lineJoin='round';ctx.strokeStyle=a.color==='#000000'?'#ffffffb0':'#101510bf';ctx.fillStyle=a.color;
  ctx.strokeText(text,0,0,width);ctx.fillText(text,0,0,width);ctx.restore();
 }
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
  for(const a of this.entries){if(a.floorId!==floor)continue;const r=a.radiusMeters/factor,bound=extent(a,r,factor),x=a.center.x,y=a.center.y;if(x+bound<view.left||x-bound>view.right||y+bound<view.top||y-bound>view.bottom)continue;
   const age=Math.max(0,now-a.started),growth=Math.min(1,.25+.75*age/100),fade=1-Math.max(0,age-100)/600;
   ctx.save();ctx.globalAlpha*=fade;drawAreaShape(ctx,a,r,camera.scale,growth,factor);ctx.restore();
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
export function areasAtPoint(state,floor,x,y,gm,visuals){
 const factor=settingsOf(state).calibration?.metersPerUnit;if(!(factor>0))return [];
 return (state?.areas||[]).map(a=>areaAtSource(a,state,visuals,gm)).filter(a=>a&&a.floorId===floor&&(gm||a.visible)&&Math.hypot(x-a.center.x,y-a.center.y)*factor<=extent(a,a.radiusMeters,1)+1e-9&&insideAreaContour(a,x,y));
}

function insideAreaContour(a,x,y){
 const contour=a.contour;
 if(!contour?.length)return !a.reuseContour;
 return polygonContains(contour,{x,y});
}
export function areaInspectionLines(area,gm){
 const lines=[`${areaSizeLabel(area)}: ${area.radiusMeters} м`, `Осталось: ${area.remainingMs<0?'бессрочно':area.remainingMs/1000+' с'}`];
 if(gm&&area.aura){
  const a=area.aura;
  const triggers=a.triggers||[a.trigger],inside=triggers.includes('inside');
  lines.push(triggers.map(t=>({inside:'Пока внутри',enter:'При входе',exit:'При выходе',turn_start:'В начале хода цели',turn_end:'В конце хода цели'})[t]||t).join(' · '));
  if(a.action)lines.push('Действие · '+a.action);
  if(a.repeat==='once')lines.push('Один раз на персонажа');
  if(a.intervalMs>0)lines.push((inside?'Каждые ':'Интервал · ')+a.intervalMs/1000+' с');
  if(!inside)return lines;
 }
 const v=gm?area.inspection:null;if(!v)return lines;
 const phases={immediate:'Сразу при входе',turn_start:'В начале хода',turn_end:'В конце хода',membership:'При входе, пока персонаж в области'};
 lines.push(`${v.kind==='periodic'?'Изменение характеристики':'Модификатор'}: ${(v.targets||[]).join(', ')}`);
 if(v.formula)lines.push(`Формула: ${v.formula}`);
 if(v.when)lines.push(`Условие: ${v.when}`);
 if(!((area.aura?.triggers||[area.aura?.trigger]).includes('inside')&&area.aura.intervalMs>0)){
  lines.push(`Срабатывание: ${phases[v.phase]||v.phase}`);
  if(v.intervalMs>0)lines.push(`Вне пошагового режима: ${v.intervalMs/1000} с`);
 }
 lines.push(v.retain?'Сохраняется после выхода':v.kind==='periodic'?'После выхода новые тики прекращаются':'Снимается при выходе');
 if(area.paused||v.timeDisabled)lines.push(area.paused?'Область приостановлена':'Учёт времени отключён');
 return lines;
}

// Intersection with the projected footprint, including a start inside it.
// Never substitute a full disk when a reused contour has not arrived.
const cross=(ax,ay,bx,by)=>ax*by-ay*bx;
function areaHit(area,a,b,scale,enterOnly){
 const {center,contour}=area,r=extent(area,area.radiusMeters/scale,scale);
 if(!(r>0&&r<=1e8)||area.reuseContour&&!contour?.length)return null;
 const dx=b.x-a.x,dy=b.y-a.y,len=dx*dx+dy*dy,px=a.x-center.x,py=a.y-center.y;
 const projection=len?-(px*dx+py*dy)/len:0,t=Math.min(1,Math.max(0,projection));
 if(Math.hypot(px+t*dx,py+t*dy)>r)return null;
 if(Math.hypot(px,py)<=r+1e-9/scale&&insideAreaContour(area,a.x,a.y))return enterOnly?null:0;
 if(!len)return null;
 if(!contour?.length){
  const u=px+projection*dx,v=py+projection*dy;
  return Math.max(0,Math.min(1,projection-Math.sqrt(Math.max(0,r*r-u*u-v*v)/len)));
 }
 let first=Infinity;
 for(let i=0,j=contour.length-1;i<contour.length;j=i++){
  const p=contour[j],q=contour[i],sx=q.x-p.x,sy=q.y-p.y,rx=p.x-a.x,ry=p.y-a.y;
  const den=cross(dx,dy,sx,sy);
  if(!den){
   if(!cross(rx,ry,dx,dy)){
    const start=(rx*dx+ry*dy)/len,end=start+(sx*dx+sy*dy)/len;
    if(Math.max(start,end)>=0)first=Math.min(first,Math.max(0,Math.min(start,end)));
   }
   continue;
  }
  const u=cross(rx,ry,dx,dy)/den,h=cross(rx,ry,sx,sy)/den;
  if(u>=0&&u<=1&&h>=0&&h<=1)first=Math.min(first,h);
 }
 return first<=1?first:null;
}

let geometryCache;
function guideEdges(state,floor){
 const hints=state.actionHints;
 if(geometryCache?.hints===hints&&geometryCache?.floor===floor)return geometryCache;
 const edges=[],sources=[];
 for(const [index,h] of (hints||[]).entries()){
  if(h.floorId!==floor)continue;
  const props=h.policy||hints[h.reuse-1]?.policy;
  if(!props)continue;
  edges.push([h.a.x,h.a.y,h.b.x,h.b.y,0,sources.length]);
  sources.push({id:'wall:'+index,door:h.doorId,preset:h.preset,props});
 }
 return geometryCache={hints,floor,edges,sources};
}
function wallHits(state,floor,a,b,visit){
 const {edges,sources}=guideEdges(state,floor);
 for(const edge of obstacleIntersections(edges,a,b)){
  const [x,y,x2,y2,,index]=edge,side=Math.sign(cross(x2-x,y2-y,a.x-x,a.y-y));
  visit(sources[index],obstacleIntersectionParameter(edge,a,b),side);
 }
}
const byDistance=(a,b)=>a.t-b.t||Number(b.blocked)-Number(a.blocked)||a.source.localeCompare(b.source);
function finishTrace(hits){
 hits.sort(byDistance);
 const stop=hits.find(h=>h.blocked);
 if(stop)while(hits.at(-1).t>stop.t+1e-9)hits.pop();
 return {hits,blocked:!!stop,modified:hits.some(h=>h.modified)};
}
const blockEffect={primaryTag:'effect.blocked',text:'Путь перекрыт'};
const modifierEffect={primaryTag:'effect.modifier',text:'Модификатор'};
export function traceActionGuide(state,floor,a,b,policy={},excludedDoor=''){
 const hits=[];
 if(!state?.spatialActionsEnabled||policy.ignore_spatial||policy.spatial===false)return {hits};
 const category=policy.spatial_category||'default';
 const add=(t,p,source,preview,side=0)=>{
  const blocked=(!p.actionSide||p.actionSide===side)&&!!(p.actions?.[category]??p.actions?.default);
  const modified=(!p.effectSide||p.effectSide===side)&&!!(p.modified||p.modifiedCategories?.includes(category)||p.actorEffects?.length||p.targetEffects?.length||p.crossingEffects?.some(r=>r.event==='action'&&(!r.category||r.category===category)));
  if(!blocked&&!modified)return;
  const effects=blocked?[{...blockEffect,text:'Траектория заблокирована'}]:preview.action?.filter(e=>!e.category||e.category===category);
  hits.push({t,source,name:preview.name||'Препятствие',blocked,modified,effects:effects?.length?effects:[modifierEffect]});
 };
 wallHits(state,floor,a,b,({id,door,preset,props},t,side)=>{
  if(door&&door===excludedDoor||policy.ignore_obstacle_presets?.includes(preset))return;
  add(t,props,id,props,side);
 });
 const scale=settingsOf(state).calibration?.metersPerUnit;
 if(scale>0)for(const area of state.areas||[]){
  const p=area.spatial||area.actionHint;
  if(area.anchorTokenId||!p||area.paused||area.floorId!==floor||policy.ignore_area_categories?.includes(p.category))continue;
  const t=areaHit(area,a,b,scale,false);
  if(t!==null)add(t,p,'area:'+area.id,area);
 }
 return finishTrace(hits);
}

// This trace is independent of the cost model. Even if private geometry
// requires a server reply, public crossings keep their own positions.
export function traceMovementGuide(state,floor,a,b,{ignoreObstacles=false,verifyPassage=false,areaEntries,wallsOnly=false}={}){
 const hits=[];
 if(a.x===b.x&&a.y===b.y)return {hits};
 if(!ignoreObstacles)wallHits(state,floor,a,b,({id,props:p},t,side)=>{
  const blocked=!verifyPassage&&!!p.blocksMovement&&(!p.movementSide||p.movementSide===side);
  if(!blocked&&(wallsOnly||!p.move?.length||p.movementEffectSide&&p.movementEffectSide!==side))return;
  hits.push({t,source:id,name:p.name,blocked,modified:!blocked,effects:blocked?[blockEffect]:p.move});
 });
 if(wallsOnly)return finishTrace(hits);
 const scale=settingsOf(state).calibration?.metersPerUnit;
 if(scale>0)for(const area of state.areas||[]){
  if(!area.move?.length||area.paused||area.floorId!==floor)continue;
  const t=areaHit(area,a,b,scale,true);
  if(t===null)continue;
  const effects=areaEntries&&!areaEntries.includes(area.id)?area.move.filter(e=>e.membership):area.move;
  if(effects.length)hits.push({t,source:'area:'+area.id,name:area.name,modified:true,blocked:false,effects});
 }
 return finishTrace(hits);
}
export function actionDoorAt(state,floor,x,y,scale){let found=null,best=8/scale;for(const d of state?.actionDoors||[]){if(d.floorId!==floor)continue;const dx=d.b.x-d.a.x,dy=d.b.y-d.a.y,t=Math.max(0,Math.min(1,((x-d.a.x)*dx+(y-d.a.y)*dy)/(dx*dx+dy*dy))),distance=Math.hypot(x-d.a.x-t*dx,y-d.a.y-t*dy);if(distance<=best){found=d;best=distance;}}return found;}
export function drawActionDoors(ctx,state,floor,scale,view){ctx.save();ctx.lineWidth=3/scale;for(const d of state.actionDoors||[]){if(d.floorId!==floor||Math.max(d.a.x,d.b.x)<view.left||Math.min(d.a.x,d.b.x)>view.right||Math.max(d.a.y,d.b.y)<view.top||Math.min(d.a.y,d.b.y)>view.bottom)continue;ctx.strokeStyle=d.open?paint.ok:paint.warning;ctx.setLineDash(d.open?[4/scale,4/scale]:[]);ctx.beginPath();ctx.moveTo(d.a.x,d.a.y);ctx.lineTo(d.b.x,d.b.y);ctx.stroke();}ctx.restore();}
