// Presentation only: never changes visionContains, targeting or the received
// entity projection. All surfaces are screen/overscan rasters, not world maps.
export const DEFAULT_VISION_VISUAL=Object.freeze({softEdges:true,angleOverride:0,revealMs:0,combatMoveMs:500,entityFade:true,shapeMode:1,nearRadius:1.6,shapeOffset:1,memoryDisabled:false});
export const REVEAL_MS=DEFAULT_VISION_VISUAL.revealMs,ENTITY_REVEAL_MS=100;
export const MAX_POLISH_PIXELS=4*1024*1024;
export const MIN_REVEAL_MS=1000/60;
const MAX_POLISH_EDGE=4096,MAX_REVEALS=1024,MAX_AUX_PIXELS=256*1024,MAX_AUX_EDGE=1024;

export function revealEnabled(requested,ms,frameMs=MIN_REVEAL_MS){
 return !!requested&&ms>Math.max(MIN_REVEAL_MS,Number.isFinite(frameMs)?frameMs:0);
}
// Auxiliary history and union feather need only screen-space detail. Limit
// both DPR and total pixels, without reducing the exact hard mask resolution.
export function auxiliaryRasterSize(r){
 if(r.w*r.h<=64)return {w:r.w,h:r.h};
 const factor=Math.min(.5,.33/r.density,Math.sqrt(MAX_AUX_PIXELS/(r.w*r.h)),MAX_AUX_EDGE/r.w,MAX_AUX_EDGE/r.h);
 return {w:Math.max(1,Math.floor(r.w*factor)),h:Math.max(1,Math.floor(r.h*factor))};
}
// The common single-eye case can feather directly along its contours. For
// overlapping eyes use the raster union instead, to avoid internal seams.
export function singleEyePaths(masks,clips){
 let paths=[];
 for(let i=0;i<(masks?.length||0);i++){
  const polygon=masks[i];if(!polygon||polygon.length<3)continue;
  const restricted=clips&&i in clips,clip=restricted?clips[i]:null;
  if(restricted&&(!clip||clip.length<3))continue;
  if(paths.length)return null;
  paths=clip?[polygon,clip]:[polygon];
 }
 return paths;
}
function feather(g,r,paths,color){
 if(!paths.length)return;
 g.save();g.setTransform(r.scale,0,0,r.scale,r.padX-r.x*r.scale,r.padY-r.y*r.scale);
 g.globalCompositeOperation='source-over';g.strokeStyle=color;g.lineJoin='round';g.lineCap='round';
 g.beginPath();for(const polygon of paths){g.moveTo(polygon[0].x,polygon[0].y);for(let i=1;i<polygon.length;i++)g.lineTo(polygon[i].x,polygon[i].y);g.closePath();}
 // Only the narrow visible side of each stroke changes the hard mask;
 // the hidden side is already opaque. No full-screen blur or readback.
 for(const [width,alpha] of [[6,.14],[4,.28],[2,.48]]){g.lineWidth=width*r.density/r.scale;g.globalAlpha=alpha;g.stroke();}
 g.restore();
}
function surface(){const c=document.createElement('canvas');c.className='vision-mask-raster';c.setAttribute('aria-hidden','true');return c;}
function release(c){if(c){c.remove();c.width=c.height=1;}}
function prepare(c,r){
 if(c.width!==r.w)c.width=r.w;if(c.height!==r.h)c.height=r.h;
 const g=c.getContext('2d');g.setTransform(1,0,0,1,0,0);g.globalAlpha=1;g.globalCompositeOperation='source-over';g.imageSmoothingEnabled=true;g.imageSmoothingQuality='low';return g;
}
function invertMask(g,target,r,color){
 // The opaque color replaces the whole surface; no preceding clear needed.
 g.fillStyle=color;g.fillRect(0,0,r.w,r.h);
 g.globalCompositeOperation='destination-out';g.drawImage(target,0,0,r.w,r.h);g.globalCompositeOperation='source-over';
}
// Low-resolution alpha history can only delay revealing pixels. The exact
// hard mask is always composited last (except additional darkening strokes).
export class VisionPolish{
 constructor(){this.clear();}
 invalidate(){this.key=null;}
 clear(){
  release(this.history);release(this.output);release(this.low);release(this.scratch);
  this.history=this.output=this.low=this.scratch=null;this.raster=null;this.key=null;this.until=-Infinity;this.lastAt=null;this.active=false;this.shown=null;
 }
 render(target,r,{softEdges=false,smoothReveal=false,revealMs=REVEAL_MS,frameMs=MIN_REVEAL_MS,effectiveReveal=revealEnabled(smoothReveal,revealMs,frameMs),context='',reason=null,now,color}){
  const shortReveal=!!smoothReveal&&revealMs>0&&!effectiveReveal;
  smoothReveal=effectiveReveal;
  const paths=softEdges?(r.softPaths===undefined?singleEyePaths(r.masks,r.clips):r.softPaths):null;
  const direct=softEdges&&paths!==null&&!smoothReveal;
  const requested=softEdges||smoothReveal;
  if(!requested){if(this.raster||this.output)this.clear();return {canvas:target,pixels:0,auxPixels:0,active:false,bypassed:false,shortReveal};}
  // Direct contour strokes allocate no auxiliary raster and need no size cap.
  if(direct){
   if(this.raster||this.output)this.clear();
   let softMs;if(reason){const started=performance.now();feather(target.getContext('2d'),r,paths,color);softMs=performance.now()-started;}
   return {canvas:target,pixels:0,auxPixels:0,active:false,bypassed:false,shortReveal,softMs,softMode:'contour'};
  }
  if(r.w*r.h>MAX_POLISH_PIXELS||Math.max(r.w,r.h)>MAX_POLISH_EDGE){
   if(this.raster||this.output)this.clear();return {canvas:target,pixels:0,auxPixels:0,active:false,bypassed:true,shortReveal};
  }
  const key=JSON.stringify([context,r.floorId,r.opaque,r.mode,softEdges,smoothReveal,revealMs,color]);
  const old=this.raster,reset=key!==this.key||!old;
  if(reset)this.clear();
  const changed=reset||old!==r,newGeometry=!reset&&changed&&reason==='geometry';
  if(smoothReveal&&newGeometry)this.until=now+revealMs;
  const wasActive=this.active;this.active=smoothReveal&&now<this.until;
  if(!changed&&!wasActive&&!this.active)return this.result(target,{shortReveal});
  const aux=auxiliaryRasterSize(r),needLow=smoothReveal||softEdges&&paths===null;
  let softMs,revealCpu=0,auxMs,composeMs;
  if(needLow&&changed){
   const started=performance.now();this.low??=surface();const g=prepare(this.low,aux);g.clearRect(0,0,aux.w,aux.h);g.drawImage(target,0,0,aux.w,aux.h);auxMs=performance.now()-started;
  }
  if(smoothReveal){
   const started=performance.now();this.history??=surface();
   if(reset||!this.active){if(changed||wasActive)invertMask(prepare(this.history,aux),this.low,aux,'#fff');}
   else{
    const ratio=r.scale/old.scale,fx=aux.w/r.w,fy=aux.h/r.h;
    const dx=((old.x-r.x)*r.scale+r.padX-old.padX*ratio)*fx,dy=((old.y-r.y)*r.scale+r.padY-old.padY*ratio)*fy;
    const dw=old.w*ratio*fx,dh=old.h*ratio*fy;
    if(this.history.width!==aux.w||this.history.height!==aux.h||dx!==0||dy!==0||Math.abs(dw-this.history.width)>1e-8||Math.abs(dh-this.history.height)>1e-8){
     this.scratch??=surface();const scratch=prepare(this.scratch,aux);
     scratch.fillStyle='#fff';scratch.fillRect(0,0,aux.w,aux.h);scratch.clearRect(dx,dy,dw,dh);scratch.drawImage(this.history,dx,dy,dw,dh);
     // Swap instead of copying the entire history back.
     [this.history,this.scratch]=[this.scratch,this.history];
    }
    const g=prepare(this.history,aux),dt=Math.max(0,now-(this.lastAt??now));
    const step=Math.min(1,(newGeometry&&(dt===0||dt>revealMs)?Math.max(MIN_REVEAL_MS,frameMs):dt)/revealMs);
    g.globalCompositeOperation='lighter';g.globalAlpha=step;g.fillStyle='#fff';g.fillRect(0,0,aux.w,aux.h);
    g.globalAlpha=1;g.globalCompositeOperation='destination-out';g.drawImage(this.low,0,0);g.globalCompositeOperation='source-over';
   }
   revealCpu=performance.now()-started;
  }
  this.shown=target;
  if(this.active||softEdges){
   let lower=null;
   if(this.active){
    const started=performance.now();this.scratch??=surface();const g=prepare(this.scratch,aux);invertMask(g,this.history,aux,color);revealCpu+=performance.now()-started;
    if(softEdges&&paths===null){const startSoft=performance.now();g.drawImage(this.low,0,0);softMs=performance.now()-startSoft;}
    lower=this.scratch;
   }else if(softEdges&&paths===null)lower=this.low;
   // Build all temporal alpha at reduced resolution. Only the final blend
   // and the exact hard mask touch the full-sized output. A full-size copy
   // replaces the previous output without a separate clearRect pass.
   const composeStarted=performance.now();this.output??=surface();const g=prepare(this.output,r);g.globalCompositeOperation='copy';
   composeMs=performance.now()-composeStarted;
   const copyStarted=performance.now();g.drawImage(lower||target,0,0,r.w,r.h);g.globalCompositeOperation='source-over';
   const copyMs=performance.now()-copyStarted;
   if(lower&&!this.active)softMs=copyMs;else composeMs+=copyMs;
   if(lower){const hardStarted=performance.now();g.drawImage(target,0,0);composeMs+=performance.now()-hardStarted;}
   if(softEdges&&paths!==null){const started=performance.now();feather(g,r,paths,color);softMs=performance.now()-started;}
   this.shown=this.output;
  }
  this.key=key;this.raster=r;this.lastAt=now;
  return this.result(target,{shortReveal,softMs,revealCpuMs:smoothReveal?revealCpu:undefined,auxMs,composeMs,softMode:softEdges?(paths===null?'union':'contour'):undefined});
 }
 result(target,extra){
  const auxPixels=(this.low?this.low.width*this.low.height:0)+(this.history?this.history.width*this.history.height:0)+(this.scratch?this.scratch.width*this.scratch.height:0);
  return {canvas:this.shown||target,pixels:auxPixels+(this.output?this.output.width*this.output.height:0),auxPixels,active:this.active,bypassed:false,...extra};
 }
}

// Only explicit server discovery events start a transition. A bounded map
// stores timestamps, never entities, images, positions or hidden data.
export class EntityRevealFades{
 constructor(){this.tokens=new Map();this.elements=new Map();}
 clear(){this.tokens.clear();this.elements.clear();}
 start(kind,id,now){const map=this[kind];if(!map.has(id)&&map.size<MAX_REVEALS)map.set(id,now);}
 remove(kind,id){this[kind].delete(id);}
 alpha(kind,id,now){const start=this[kind].get(id);return start===undefined?1:Math.max(0,Math.min(1,(now-start)/ENTITY_REVEAL_MS));}
 // Return true even on the last frame, so the final fully opaque sprite is
 // painted when the last animation expires between two rAF callbacks.
 tick(now){let repaint=false;for(const map of [this.tokens,this.elements]){if(map.size)repaint=true;for(const [id,start] of map)if(now-start>=ENTITY_REVEAL_MS)map.delete(id);}return repaint;}
}
