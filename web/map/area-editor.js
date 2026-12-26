import {paint} from '../themes/theme.js';
import {stepBrushSize} from './brush-size.js';
import {floorRenderPolygons,validRenderBounds,renderBoundsHit} from '../scene/scene-content.js';

const kinds=['render','movement'];
const copy=p=>({outer:p.outer.map(v=>({...v})),holes:(p.holes||[]).map(r=>r.map(v=>({...v})))});
const rounded=p=>({x:Math.round(p.x*1000)/1000,y:Math.round(p.y*1000)/1000});
export const rectangleArea=(a,b)=>({outer:[a,{x:b.x,y:a.y},b,{x:a.x,y:b.y}].map(rounded),holes:[]});
export function areaPolygons(floor,kind){return kind==='render'?floorRenderPolygons(floor):(floor?.walkableComponents||[]).map(c=>c.polygon);}
export function areaHit(polygons,point,scale){
 let edge=null;
 for(let i=0;i<polygons.length;i++)for(const [ring,r] of [polygons[i].outer,...(polygons[i].holes||[])].entries()){
  const hit=renderBoundsHit({outer:r},point.x,point.y,scale);
  if(hit?.part==='vertex')return {component:i,ring,index:hit.index,part:'vertex'};
  if(hit?.part==='edge'&&!edge)edge={component:i,ring,index:hit.index,part:'edge'};
 }
 return edge;
}
const ringAt=(p,i)=>i===0?p.outer:p.holes[i-1];
// Keep endpoints and the most pronounced bends. Bound both the preview
// buffer and the amount of geometry sent when the pointer is released.
function brushPath(points,tolerance){
 if(points.length<=2)return points;
 const keep=new Set([0,points.length-1]),spans=[];
 function measure(i,j){
  const a=points[i],b=points[j],dx=b.x-a.x,dy=b.y-a.y,len=dx*dx+dy*dy;
  let error=tolerance*tolerance,index=-1;
  for(let k=i+1;k<j;k++){
   const x=points[k].x-a.x,y=points[k].y-a.y,t=len?Math.min(1,Math.max(0,(x*dx+y*dy)/len)):0;
   const d=(x-t*dx)**2+(y-t*dy)**2;
   if(d>error){error=d;index=k;}
  }
  if(index!==-1)spans.push({i,j,index,error});
 }
 measure(0,points.length-1);
 while(spans.length&&keep.size<64){
  const best=spans.reduce((a,b)=>a.error>b.error?a:b);
  spans.splice(spans.indexOf(best),1);
  keep.add(best.index);
  measure(best.i,best.index);measure(best.index,best.j);
 }
 return points.filter((_,i)=>keep.has(i));
}
export class AreaEditor{
 constructor({getState,getFloor,getCamera,queue,changed,toast}){Object.assign(this,{getState,getFloor,getCamera,queue,changed,toast});this.kind='';this.tool='';this.operation='add';this.operations={movement:'subtract',render:'add'};this.brushSize=48;this.eraserSize=32;this.drafts=new Map();this.pending=new Set();this.scene='';this.selected=null;this.gesture=null;this.cursor=null;this.timer=null;}
 sync(){
  const state=this.getState(),scene=state?.scene?.id||'',scope=state?.id+'/'+state?.you?.id+'/'+scene;
  if(scope!==this.scope){
   clearTimeout(this.timer);this.timer=null;this.scope=scope;this.scene=scene;this.drafts.clear();this.pending.clear();
   this.selected=null;this.gesture=null;this.cursor=null;this.vertexRedo=[];this.previous=null;
  }
  for(const f of Object.values(state?.floors||{}))for(const k of kinds){
   const key=this.key(f.id,k);
   if(!this.drafts.has(key))this.drafts.set(key,f.areaDrafts?.[k]?structuredClone(f.areaDrafts[k]):null);
  }
  for(const key of this.drafts.keys())if(!state?.floors?.[key.split('/')[0]])this.drafts.delete(key);
  const f=this.floor(),prev=this.previous;
  if(prev?.id!==f?.id){this.gesture=null;this.selected=null;this.vertexRedo=[];}
  else if(f&&prev&&prev.geometryRevision!==f.geometryRevision){
   for(const edit of [this.gesture,this.selected]){
    if(!edit||edit.draft||edit.type==='draftVertex')continue;
    edit.baseRevision??=edit.revision;
    if(edit.type==='rect'||edit.type==='brush'||JSON.stringify(areaPolygons(prev,this.kind)[edit.component])===JSON.stringify(areaPolygons(f,this.kind)[edit.component]))edit.revision=f.geometryRevision;
    else if(edit===this.selected)this.selected=null;
   }
  }
  this.previous=f;
 }
 canRedoVertex(){return !!this.vertexRedo?.length;}
 historyVertex(direction){
  const key=this.key(),d=this.draft();
  if(direction==='redo'){
   const step=this.vertexRedo?.pop();if(!step)return;
   if(d)d.points.push(step.point);else this.drafts.set(key,{operation:step.operation,points:[step.point]});
  }else{
   if(!d?.points.length)return;
   (this.vertexRedo??=[]).push({operation:d.operation,point:d.points.pop()});
   if(!d.points.length)this.drafts.set(key,null);
  }
  this.gesture=null;this.selected=null;this.draftChanged(true);
 }
 key(floor=this.getFloor(),kind=this.kind){return `${floor}/${kind}`;}
 floor(){return this.getState()?.floors?.[this.getFloor()];}
 draft(){return this.drafts.get(this.key());}
 setTool(kind,tool){this.flush();this.vertexRedo=[];this.kind=tool?kind:'';if(tool)this.operation=this.operations[kind];this.tool=tool;this.selected=null;this.gesture=null;this.cursor=null;this.sync();this.changed();}
 setOperation(op){this.operations[this.kind]=this.operation=op;this.changed();}
 flush(){if(!this.timer)return;clearTimeout(this.timer);this.timer=null;this.saveDraft(this.key());}
 saveDraft(key){const [floorId,areaKind]=key.split('/');if(!this.getState()?.floors?.[floorId]||!kinds.includes(areaKind))return;const draft=this.drafts.get(key);this.queue('saveAreaDraft',{floorId,areaKind,areaDraft:draft?structuredClone(draft):null});}
 draftChanged(immediate=false){clearTimeout(this.timer);this.timer=null;const key=this.key(),d=this.draft();if(immediate||!d||d.points.length%5===0)this.saveDraft(key);else this.timer=setTimeout(()=>{this.timer=null;this.saveDraft(key);},300);this.changed();}
 floorChanged(){this.flush();this.selected=null;this.gesture=null;this.cursor=null;}
 submit(op,extra={},kind=this.kind){const f=this.floor();if(!f||this.pending.has(f.id))return false;this.flush();if(!this.queue('editAreaGeometry',{floorId:f.id,expectedGeometryRevision:f.geometryRevision,cooperative:true,areaKind:kind,areaOperation:op,...extra}))return false;this.pending.add(f.id);this.changed();return true;}
 receipt(cmd,error){if(cmd.sceneId!==this.scene||cmd.type!=='editAreaGeometry')return;this.pending.delete(cmd.floorId);if(!error&&(cmd.areaFinishDraft||cmd.areaOperation==='clear')){this.vertexRedo=[];this.drafts.set(this.key(cmd.floorId,cmd.areaKind),null);}this.selected=null;this.changed();}
 clear(kind){return this.submit('clear',{},kind);}
 // Painting a blocked area subtracts walkability. Erasing it restores walkability.
 paintOperation(erase){
  if(this.kind==='movement')return erase?'add':'subtract';
  return erase?'subtract':'add';
 }
 resizeBrush(e){
  if(this.tool!=='brush')return false;
  const g=this.gesture,erase=!!(e.buttons&2)||!!g?.erase;
  const size=stepBrushSize(this,erase?'eraserSize':'brushSize',e.deltaY);
  if(g?.type==='brush'&&g.erase===erase){
   g.radius=size/(2*this.getCamera().scale);
   if(g.points.length===1)g.resized=true;
  }
  this.changed();return true;
 }
 down(e,point){if(!this.tool||e.button!==0&&e.button!==2||e.altKey)return false;const f=this.floor();if(!f||this.pending.has(f.id))return true;const p=rounded(point),scale=this.getCamera().scale;this.sync();
  if(e.button===2&&this.tool==='polygon'){
   this.gesture=null;this.selected=null;this.cursor=null;this.vertexRedo=[];
   if(this.draft()){
    this.drafts.set(this.key(),null);
    this.draftChanged(true);
   }else this.changed();
   return true;
  }
  if(e.button===0&&(e.ctrlKey||e.metaKey)){this.gesture={type:'rect',start:p,current:p,operation:this.operation,revision:f.geometryRevision};this.changed();return true;}
  if(this.tool==='brush'){
   const erase=e.button===2,radius=(erase?this.eraserSize:this.brushSize)/(2*scale);
   this.selected=null;this.cursor=p;
   this.gesture={type:'brush',points:[p],radius,erase,operation:this.paintOperation(erase),revision:f.geometryRevision};
   this.changed();return true;
  }
  const d=this.draft();if(d){const index=d.points.findIndex(v=>Math.hypot(v.x-p.x,v.y-p.y)<=8/scale);if(index>=0){this.selected={draft:true,index,revision:f.geometryRevision};this.gesture={type:'draftVertex',index,start:p,original:d.points[index],closeOnClick:index===0&&d.points.length>=3&&!e.shiftKey,moved:false};this.changed();return true;}}
  if(!d){const polygons=areaPolygons(f,this.kind),hit=areaHit(polygons,p,scale);if(hit){this.selected={...hit,revision:f.geometryRevision};const original=polygons[hit.component],preview=copy(original),ring=ringAt(preview,hit.ring),index=hit.part==='edge'?hit.index+1:hit.index;if(hit.part==='edge')ring.splice(index,0,p);this.gesture={type:'vertex',...hit,index,original,preview,start:p,current:p,revision:f.geometryRevision,moved:hit.part==='edge'};this.changed();return true;}}
  if(d&&(d.points.length>=512||JSON.stringify(d.points).length+JSON.stringify(p).length>10500)){this.toast('Достигнут лимит вершин. Замкните цепочку.');return true;}
  this.vertexRedo=[];
  if(!d)this.drafts.set(this.key(),{operation:this.operation,points:[p]});else if(Math.hypot(p.x-d.points.at(-1).x,p.y-d.points.at(-1).y)>.0005)d.points.push(p);
  this.selected=null;this.draftChanged();return true;
 }
 move(e,point){if(!this.tool)return false;this.cursor=point;const g=this.gesture,p=rounded(point);if(g){
  if(g.type==='brush'){
   const last=g.points.at(-1),distance=Math.hypot(p.x-last.x,p.y-last.y);
   if((g.erase||g.resized)&&g.points.length===1&&distance*this.getCamera().scale<3)return true;
   if(distance>0&&(e.type==='pointerup'||distance>=g.radius*.1)){
    if(g.points.length>=1024)g.points=brushPath(g.points,g.radius*.025);
    g.points.push(p);
   }
  }else if(g.type==='rect')g.current=p;else if(g.type==='draftVertex'){g.current=p;g.moved=Math.hypot(p.x-g.start.x,p.y-g.start.y)>.001;}else{g.current=p;ringAt(g.preview,g.ring)[g.index]=p;g.moved=g.moved||Math.hypot(p.x-g.start.x,p.y-g.start.y)>.001;}}this.changed();return true;}
 up(commit=true){const g=this.gesture;if(!g)return false;this.gesture=null;const f=this.floor();if(g.type==='draftVertex'){if(commit&&g.moved){this.vertexRedo=[];this.draft().points[g.index]=g.current;this.draftChanged(true);}else if(commit&&g.closeOnClick)this.finish();}else if(commit&&f?.geometryRevision===g.revision){if(g.type==='brush'){
   if(g.resized&&g.points.length===1){this.changed();return true;}
   const points=brushPath(g.points,g.radius*.06);
   this.submit(g.operation,{areaStroke:{points,radius:g.radius},expectedGeometryRevision:g.baseRevision??g.revision});
  }else if(g.type==='rect'){const polygon=rectangleArea(g.start,g.current);if(validRenderBounds(polygon))this.submit(g.operation,{areaPolygon:polygon,expectedGeometryRevision:g.baseRevision??g.revision});}else if(g.moved){this.submit(g.part==='edge'?'insertVertex':'moveVertex',{expectedGeometryRevision:g.baseRevision??g.revision,areaComponentIndex:g.component,areaRingIndex:g.ring,areaVertexIndex:g.index,areaPoint:g.current});}}else if(commit&&g.type==='brush'){this.toast('Граница изменилась. Повторите мазок.');}else if(commit&&g.moved){this.gesture=g;this.toast("Граница изменилась. Проверьте вершину или нажмите Escape.");}this.changed();return true;}
 finish(){const d=this.draft();if(!d||!validRenderBounds({outer:d.points,holes:[]})){this.toast('Замкните простой полигон минимум из трёх вершин');return false;}return this.submit(d.operation,{areaPolygon:{outer:d.points.map(rounded),holes:[]},areaFinishDraft:true});}
 keydown(e){if(!this.tool)return false;if(e.key==='Escape'){this.up(false);this.flush();this.selected=null;this.changed();}else if(e.key==='Enter'&&this.tool==='polygon'){this.finish();}else if(e.key==='Delete'&&this.selected){const s=this.selected;if(s.draft){this.vertexRedo=[];const d=this.draft();d.points.splice(s.index,1);if(!d.points.length)this.drafts.set(this.key(),null);this.draftChanged(true);}else if(s.revision===this.floor()?.geometryRevision)this.submit('deleteVertex',{expectedGeometryRevision:s.baseRevision??s.revision,areaComponentIndex:s.component,areaRingIndex:s.ring,areaVertexIndex:s.index});this.selected=null;}else return false;e.preventDefault();return true;}
 draw(ctx){if(!this.tool)return;const f=this.floor();if(!f)return;const scale=this.getCamera().scale,g=this.gesture,d=this.draft(),color=this.kind==='render'?paint.warning:paint.ok;ctx.save();ctx.lineWidth=2/scale;
  const trace=(r,close)=>{if(!r.length)return;ctx.moveTo(r[0].x,r[0].y);for(let i=1;i<r.length;i++)ctx.lineTo(r[i].x,r[i].y);if(close)ctx.closePath();};
  const vertices=(r,selected=-1)=>{for(const [i,p]of r.entries()){ctx.fillStyle=i===selected?paint.text:color;ctx.beginPath();ctx.arc(p.x,p.y,(i===selected?5.5:3.5)/scale,0,Math.PI*2);ctx.fill();}};
  const drawPolygon=(p,i,preview=false,op='add')=>{ctx.beginPath();for(const r of [p.outer,...(p.holes||[])])trace(r,true);ctx.fillStyle=op==='subtract'?paint.bad+'30':color+'24';ctx.strokeStyle=op==='subtract'?paint.bad:color;ctx.setLineDash(preview?[6/scale,4/scale]:[]);if(preview||this.kind!=='render')ctx.fill('evenodd');ctx.stroke();ctx.setLineDash([]);for(const [j,r]of [p.outer,...(p.holes||[])].entries())vertices(r,this.selected?.component===i&&this.selected.ring===j?this.selected.index:-1);};
  const polygons=areaPolygons(f,this.kind);
  if(this.kind==='movement'&&f.walkableMode!=='restricted'){
   // Paint the viewport minus the exclusions without a map-sized bitmap.
   ctx.beginPath();
   for(const [i,p] of polygons.entries()){
    const polygon=g?.type==='vertex'&&g.component===i?g.preview:p;
    trace(polygon.outer,true);
    for(const hole of polygon.holes||[])trace(hole,true);
   }
   ctx.fillStyle=paint.bad+'30';ctx.strokeStyle=paint.bad;ctx.fill('evenodd');ctx.stroke();
   if(f.walkableMode==='exclude'){
    ctx.save();ctx.resetTransform();ctx.rect(0,0,ctx.canvas.width,ctx.canvas.height);ctx.restore();
    ctx.fillStyle=color+'24';ctx.fill('evenodd');
   }
   if(this.tool==='polygon')for(const [i,p] of polygons.entries()){
    const polygon=g?.type==='vertex'&&g.component===i?g.preview:p;
    for(const [j,r] of [polygon.outer,...(polygon.holes||[])].entries())vertices(r,this.selected?.component===i&&this.selected.ring===j?this.selected.index:-1);
   }
  }else for(const [i,p]of polygons.entries())drawPolygon(g?.type==='vertex'&&g.component===i?g.preview:p,i,g?.type==='vertex'&&g.component===i);
  if(g?.type==='rect')drawPolygon(rectangleArea(g.start,g.current),-1,true,g.operation);
  if(this.tool==='brush'&&this.cursor){
   const radius=g?.radius??this.brushSize/(2*scale),ink=(g?.operation??this.paintOperation(false))==='subtract'?paint.bad:color;
   if(g){
    ctx.beginPath();trace(g.points,false);ctx.lineCap=ctx.lineJoin='round';
    ctx.lineWidth=radius*2;ctx.strokeStyle=ink+'66';ctx.stroke();
   }
   ctx.lineWidth=1.5/scale;ctx.strokeStyle=ink;ctx.fillStyle=ink+'30';
   ctx.beginPath();ctx.arc(this.cursor.x,this.cursor.y,radius,0,Math.PI*2);ctx.fill();ctx.stroke();
  }
  if(this.tool==='polygon'&&d?.points.length){const points=g?.type==='draftVertex'&&g.moved?d.points.map((p,i)=>i===g.index?g.current:p):d.points;ctx.beginPath();trace(points,false);if(this.cursor&&!g){ctx.lineTo(this.cursor.x,this.cursor.y);}ctx.strokeStyle=d.operation==='subtract'?paint.bad:color;ctx.setLineDash([6/scale,4/scale]);ctx.stroke();ctx.setLineDash([]);vertices(points,this.selected?.draft?this.selected.index:-1);}
  ctx.restore();
 }
}
