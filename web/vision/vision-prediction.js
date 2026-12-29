import {visionShape} from './vision-shape.js';
// Presentation-only FOV. Never use these contours for selection, targeting,
// requests or visibility of server-projected entities.
const TAU=Math.PI*2, EPS=1e-7, MAX_EDGES=8192, MAX_RESTRICTED_EDGES=2048, MAX_RAYS=1024, ARC_RAYS=128, FRAME_JITTER_MS=.5;
// Public terrain needs both sides of each obstacle endpoint. Allow a few
// hundred nearby edges without discarding shadows or waiting for the server.
const MAX_PUBLIC_RAYS=2304;
const wrap=a=>((a%TAU)+TAU)%TAU;
export const headingDistance=(a,b)=>Math.abs(((a-b+540)%360+360)%360-180);
const finitePoint=p=>p&&Number.isFinite(p.x)&&Number.isFinite(p.y);
const samePoint=(a,b)=>a?.x===b?.x&&a?.y===b?.y;

export function polygonContains(poly,p){
 if(!poly||poly.length<3||!finitePoint(p))return false;
 let inside=false;
 for(let i=0,j=poly.length-1;i<poly.length;j=i++){
  const a=poly[j],b=poly[i],dx=b.x-a.x,dy=b.y-a.y,px=p.x-a.x,py=p.y-a.y;
  const length=Math.hypot(dx,dy);
  if(length>0&&Math.abs(dx*py-dy*px)<=EPS*length&&px*dx+py*dy>=-EPS&&px*dx+py*dy<=length*length+EPS)return true;
  if((a.y>p.y)!==(b.y>p.y)&&p.x<(b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x)inside=!inside;
 }
 return inside;
}
function ringEdges(poly,edges){
 for(let i=0,j=poly.length-1;i<poly.length;j=i++){
  const a=poly[j],b=poly[i];if(!samePoint(a,b))edges.push([a.x,a.y,b.x,b.y]);
 }
}
function edgeBounds(e){return [Math.min(e[0],e[2]),Math.min(e[1],e[3]),Math.max(e[0],e[2]),Math.max(e[1],e[3])];}
function indexEdges(edges){
 const items=edges.filter(e=>(e.length===4||e.length===5)&&e.every(Number.isFinite)&&(e[0]!==e[2]||e[1]!==e[3])).map(e=>({e,b:edgeBounds(e)}));
 function branch(items){
  if(!items.length)return null;
  const b=[Infinity,Infinity,-Infinity,-Infinity];for(const item of items){b[0]=Math.min(b[0],item.b[0]);b[1]=Math.min(b[1],item.b[1]);b[2]=Math.max(b[2],item.b[2]);b[3]=Math.max(b[3],item.b[3]);}
  if(items.length<=8)return {b,items};
  const axis=b[2]-b[0]>=b[3]-b[1]?0:1;items.sort((a,c)=>a.b[axis]+a.b[axis+2]-c.b[axis]-c.b[axis+2]);const mid=items.length>>1;
  return {b,left:branch(items.slice(0,mid)),right:branch(items.slice(mid))};
 }
 return branch(items);
}
// Share the immutable floor index between the local prediction and overlays.
// The cache expires with the projection that authorized the geometry.
const geometryIndexes=new WeakMap();
export function visionGeometryIndex(source){
 if(geometryIndexes.has(source))return geometryIndexes.get(source);
 let edges=[];
 if(Array.isArray(source)){
  if(source.length>MAX_EDGES)return undefined;
  ringEdges(source,edges);
 }else{
  const smoke=source.smoke||[];
  edges=[...(source.edges||[]),...(source.directed||[])];
  if(edges.length+smoke.reduce((n,p)=>n+(p?.length||0),0)>MAX_EDGES)return undefined;
  for(const poly of smoke)if(poly?.length)ringEdges(poly,edges);
 }
 const index=indexEdges(edges);
 geometryIndexes.set(source,index);
 return index;
}
function diskEdges(node,p,r,out){
 if(!node||node.b[0]>p.x+r||node.b[2]<p.x-r||node.b[1]>p.y+r||node.b[3]<p.y-r)return;
 if(node.items){for(const {e,b} of node.items)if(b[0]<=p.x+r&&b[2]>=p.x-r&&b[1]<=p.y+r&&b[3]>=p.y-r)out.push(e);}
 else{diskEdges(node.left,p,r,out);diskEdges(node.right,p,r,out);}
}
function rayBox(b,p,x,y,limit){
 let lo=0,hi=limit;
 if(Math.abs(x)<1e-14){if(p.x<b[0]||p.x>b[2])return false;}
 else{const a=(b[0]-p.x)/x,c=(b[2]-p.x)/x;lo=Math.max(lo,Math.min(a,c));hi=Math.min(hi,Math.max(a,c));}
 if(Math.abs(y)<1e-14){if(p.y<b[1]||p.y>b[3])return false;}
 else{const a=(b[1]-p.y)/y,c=(b[3]-p.y)/y;lo=Math.max(lo,Math.min(a,c));hi=Math.min(hi,Math.max(a,c));}
 return lo<=hi;
}
function rayLength(node,p,x,y,limit){
 if(!node||!rayBox(node.b,p,x,y,limit))return limit;
 if(!node.items)return rayLength(node.right,p,x,y,rayLength(node.left,p,x,y,limit));
 for(const {e} of node.items){
  const dx=e[2]-e[0],dy=e[3]-e[1],qx=e[0]-p.x,qy=e[1]-p.y,den=x*dy-y*dx;
  if(Math.abs(den)<1e-14||e[4]&&e[4]*(dx*(p.y-e[1])-dy*(p.x-e[0]))<0)continue;
  const t=(qx*dy-qy*dx)/den,u=(qx*y-qy*x)/den;
  if(t>1e-9&&t<limit&&u>=0&&u<=1)limit=t;
 }
 return limit;
}
// Clip a long wall to the range disk before deriving endpoint events. Even
// walls with both endpoints outside the range must cast a shadow.
function edgeInDisk(e,p,r){
 const x=e[0]-p.x,y=e[1]-p.y,dx=e[2]-e[0],dy=e[3]-e[1],d=dx*dx+dy*dy;
 if(!(d>0))return null;
 const c=-(x*dx+y*dy)/d,qx=x+c*dx,qy=y+c*dy,remaining=r*r-qx*qx-qy*qy;
 if(remaining<0)return null;
 const half=Math.sqrt(remaining/d),lo=Math.max(0,c-half),hi=Math.min(1,c+half);
 return lo<=hi?[e[0]+lo*dx,e[1]+lo*dy,e[0]+hi*dx,e[1]+hi*dy]:null;
}
export function radialContour(p,r,angle,heading,index,requireAllEvents=false,shapeMode=1,nearRadius=0,shapeOffset=0,footprint){
 if(!finitePoint(p)||!(r>0&&angle>0)||!Number.isFinite(heading))return [];
 const shape=visionShape(Math.min(360,angle),shapeMode,nearRadius,shapeOffset),span=shape.span,start=heading*Math.PI/180-span/2,near=[],events=[];
 diskEdges(index,p,r,near);
 for(const edge of near){
  const e=edgeInDisk(edge,p,r);if(!e)continue;
  // Only cull endpoint events if the entire wall misses the near zone.
  // Rays through the cone still check the complete obstacle index.
  const coneOnly=shape.outsideConeRadius<r&&!edgeInDisk(e,p,shape.outsideConeRadius);
  for(let i=0;i<4;i+=2){
   const a=Math.atan2(e[i+1]-p.y,e[i]-p.x)-start;
   for(const delta of [-EPS,0,EPS]){
    const v=wrap(a+delta);
    if(v<span&&(!coneOnly||shape.limit(Math.abs(v-span/2),r)===r))events.push(v);
   }
  }
  if(requireAllEvents&&events.length>MAX_PUBLIC_RAYS*4)return null;
 }
 events.sort((a,b)=>a-b);
 const unique=events.filter((a,i)=>i===0||a-events[i-1]>1e-10),shapeEvents=footprint?.corners||shape.events(r);
 const arc=Math.max(2,Math.ceil(ARC_RAYS*span/TAU)),minArc=Math.ceil(arc*.75);
 const required=unique.length+shapeEvents.length+minArc+1;
 const maxRays=requireAllEvents&&required>MAX_RAYS?MAX_PUBLIC_RAYS:MAX_RAYS;
 const available=maxRays-1-shapeEvents.length;
 // On a marginal overflow spend a few fewer rays on the smooth arc.
 // Keep every public obstacle event and at least 3/4 of the arc samples.
 const count=requireAllEvents?Math.max(minArc,Math.min(arc,available-unique.length)):arc;
 const budget=available-count;
 // A bounded local approximation. The restricted view is clipped again by
 // the server polygon, so downsampling cannot grant additional visibility.
 if(requireAllEvents&&unique.length>budget)return null;
 const stride=Math.max(1,Math.ceil(unique.length/budget)),angles=[];
 for(let i=0;i<unique.length;i+=stride)angles.push(unique[i]);
 angles.push(...shapeEvents);
 for(let i=0;i<=count;i++)angles.push(span*i/count);
 angles.sort((a,b)=>a-b);
 const full=span>=TAU,out=full?[]:[{x:p.x,y:p.y}];
 for(let i=0;i<angles.length;i++){
  const a=angles[i];if(i&&a-angles[i-1]<=1e-10||full&&a===span)continue;
  const x=Math.cos(start+a),y=Math.sin(start+a),limit=footprint?Math.min(r,footprint.limit(a)):shape.mode===1?r:shape.limit(Math.abs(a-span/2),r),d=limit>0?rayLength(index,p,x,y,limit):0;out.push({x:p.x+d*x,y:p.y+d*y});
 }
 return out;
}

// Cache one current-floor geometry index and one observer calculation.
// Public geometry is retained across idle frames and region changes; no history
// of masks, secret entities or previously visited floors is stored.
export class VisionPredictor{
 constructor({now=()=>performance.now()}={}){this.now=now;this.clear();}
 clear(){this.key=null;this.cache=null;this.geometry=null;this.index=null;this.indexValid=false;this.display=null;this.authoritative=null;this.lastConfirmation=0;this.lastBuild=-Infinity;this.interval=1000/30;this.cost=0;this.lastCalcMs=0;this.pending=false;}
 noteMaskCost(ms){if(!Number.isFinite(ms))return;const total=ms+this.lastCalcMs;this.cost=this.cost?this.cost*.8+total*.2:total;this.interval=this.cost>8?50:this.cost>3?1000/30:1000/60;}
 needsFrame(now){return this.pending||!!this.cache&&!this.cache.restricted&&!this.cache.publicGeometry&&!this.cache.pose.confirmed&&!this.cache.pose.stable&&!this.cache.matched&&now-this.lastConfirmation>1500;}
 render(vision,pose,{context='',editor=false,enabled=true,connected=true,now=this.now(),diagnostics=null}={}){
  this.pending=false;this.lastCalcMs=0;
  const i=vision?.predictionEyes?.findIndex(e=>e.id===pose?.id)??-1;
  if(!enabled||!connected||!vision||vision.mode==='full'||vision.mode==='none'){this.clear();return vision;}
  if(!pose){
   // No speculative movement (including combat drag). Retain only the index
   // of the current allowed public geometry, never a speculative mask.
   if(!vision.predictionGeometryPublic||this.geometry!==vision.predictionGeometry){this.clear();return vision;}
   this.cache=null;this.display=null;return vision;
  }
  if(!finitePoint(pose)||i<0||vision.floorId!==pose.floorId){this.clear();return vision;}
  const eye=vision.predictionEyes[i],base=vision.masks?.[i];
  if(!eye||!finitePoint(eye.center)||!Number.isFinite(eye.heading)||!Number.isFinite(eye.radius)||!Number.isFinite(eye.angle)||!Array.isArray(vision.masks)){this.clear();return vision;}
  const key=JSON.stringify([context,vision.floorId,vision.mode,pose.id,editor,!!vision.hideOutsideVision,vision.fog?.id]);
  if(this.key!==key){this.clear();this.key=key;this.lastConfirmation=now;}
  const previous=this.authoritative;
  if(previous!==eye){
   if(previous){diagnostics?.count('prediction_authoritative_update');if(!samePoint(eye.center,pose)||headingDistance(eye.heading,pose.heading)>.01)diagnostics?.count('prediction_confirmation_behind_input');}
   this.authoritative=eye;this.lastConfirmation=now;
  }
  const matched=samePoint(eye.center,pose)&&(eye.angle>=360||headingDistance(eye.heading,pose.heading)<=.01);
  // Public terrain is deliberately available before its discovery. Its
  // revision comes from the ordered stream, independently of eye confirmations.
  // A controlled GM cone keeps current editor geometry while its eye is quiet
  // or behind the cursor. Other transient predictions retain the stale fallback.
  const publicGeometry=!editor&&vision.predictionGeometryPublic===true&&!!vision.predictionGeometry;
  const fullGeometry=publicGeometry||editor&&(pose.confirmed||pose.stable||now-this.lastConfirmation<=1500)?vision.predictionGeometry:null;
  if(matched&&!(pose.stable&&fullGeometry)){
   if(this.geometry!==vision.predictionGeometry){this.geometry=null;this.index=null;this.indexValid=false;}
   this.cache=null;this.display=null;return vision;
  }
  const restricted=!fullGeometry,source=fullGeometry||base;
  if(!source){this.cache=null;this.display=null;diagnostics?.count('prediction_no_geometry');return vision;}
  const changedSource=this.geometry!==source;
  const cache=this.cache,shapeMode=eye.shapeMode??1,nearRadius=eye.nearRadius??0,shapeOffset=eye.shapeOffset??0;
  const sameShape=cache&&cache.shapeMode===shapeMode&&cache.nearRadius===nearRadius&&cache.shapeOffset===shapeOffset;
  const exact=sameShape&&samePoint(cache.pose,pose)&&(eye.angle>=360||headingDistance(cache.pose.heading,pose.heading)<=.01)&&cache.radius===eye.radius&&cache.angle===eye.angle&&cache.restricted===restricted&&cache.publicGeometry===publicGeometry;
  if(!changedSource&&exact){cache.matched=matched;cache.pose.stable=!!pose.stable;cache.pose.confirmed=!!pose.confirmed;return cache.contour===null?vision:this.compose(vision,i,cache.contour,restricted,cache.pose);}
  if(!pose.confirmed&&!pose.done&&!changedSource&&sameShape&&!cache.pose.confirmed&&cache.restricted===restricted&&cache.publicGeometry===publicGeometry&&cache.radius===eye.radius&&cache.angle===eye.angle&&now-this.lastBuild+FRAME_JITTER_MS<this.interval){this.pending=true;return cache.contour===null?vision:this.compose(vision,i,cache.contour,restricted,cache.pose);}
  const started=this.now();
  if(changedSource){
   this.geometry=source;this.index=null;this.indexValid=false;
   const index=restricted&&base.length>MAX_RESTRICTED_EDGES?undefined:visionGeometryIndex(source);
   if(index===undefined){this.cache=null;this.display=null;diagnostics?.count('prediction_geometry_limit');return vision;}
   this.index=index;this.indexValid=true;
  }
  if(!this.indexValid)return vision;
  // Outside the old envelope we cannot know the intervening geometry. Use
  // just the new lens clipped to the previously authorized area, rather than
  // blacking out on every backward/sideways step with a narrow cone. The
  // server still decides what becomes visible next. Inside the envelope,
  // its boundary is also used as an occlusion index.
  const outside=restricted&&!polygonContains(base,pose);
  const blocked=!restricted&&(source.smoke||[]).some(poly=>polygonContains(poly,pose));
  const contour=blocked?[]:radialContour(pose,eye.radius,eye.angle,eye.angle>=360?0:pose.heading,outside?null:this.index,publicGeometry,shapeMode,nearRadius,shapeOffset);
  const ms=this.now()-started;
  this.lastCalcMs=ms;this.lastBuild=now;this.cache={pose:{...pose},contour,radius:eye.radius,angle:eye.angle,shapeMode,nearRadius,shapeOffset,restricted,publicGeometry,matched};
  if(contour===null){this.display=null;this.noteMaskCost(0);diagnostics?.count('prediction_geometry_limit');diagnostics?.sample('prediction_fallback_cpu_ms',ms);return vision;}
  diagnostics?.count('prediction_calculated');diagnostics?.count(restricted?'prediction_restricted':'prediction_full_geometry');if(publicGeometry)diagnostics?.count('prediction_public_geometry');if(blocked)diagnostics?.count('prediction_blocked_origin');if(outside)diagnostics?.count('prediction_outside_envelope');diagnostics?.sample('prediction_cpu_ms',ms);diagnostics?.sample('prediction_vertices',contour.length);
  return this.compose(vision,i,contour,restricted,this.cache.pose);
 }
 compose(vision,i,contour,restricted,pose){
  // Keep the live layer inside the server envelope. FogOfWar can present
  // the public terrain separately without changing entity visibility.
  restricted ||= !!vision.fog&&!pose.confirmed;
  const previous=this.display;
  if(previous&&previous.index===i&&previous.contour===contour&&previous.restricted===restricted&&
   (previous.base===vision.masks||previous.base.length===vision.masks.length&&vision.masks.every((p,j)=>j===i&&!restricted||p===previous.base[j]))){
   previous.base=vision.masks;return previous.view;
  }
  const masks=vision.masks.slice();masks[i]=contour;
  const predictionClips=restricted?{[i]:vision.masks[i]}:null;
  const view={...vision,masks,predictionClips,predictedPose:pose};
  this.display={base:vision.masks,index:i,contour,restricted,view};return view;
 }
}
