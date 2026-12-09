// Presentation only: never changes visionContains, targeting or the received
// entity projection. All surfaces are screen/overscan rasters, not world maps.
export const DEFAULT_VISION_VISUAL=Object.freeze({softEdges:true,angleOverride:0,revealMs:0,combatMoveMs:350,entityFade:true});
export const REVEAL_MS=100,ENTITY_REVEAL_MS=100;
export const MAX_POLISH_PIXELS=4*1024*1024;
const MAX_POLISH_EDGE=4096,MAX_REVEALS=1024;

function surface(){const c=document.createElement('canvas');c.className='vision-mask-raster';c.setAttribute('aria-hidden','true');return c;}
function release(c){if(c){c.remove();c.width=c.height=1;}}
function prepare(c,r){
 if(c.width!==r.w)c.width=r.w;if(c.height!==r.h)c.height=r.h;
 const g=c.getContext('2d');g.setTransform(1,0,0,1,0,0);g.globalAlpha=1;g.globalCompositeOperation='source-over';g.filter='none';return g;
}
function invertHardMask(g,target,r,color){
 g.clearRect(0,0,r.w,r.h);g.fillStyle=color;g.fillRect(0,0,r.w,r.h);
 g.globalCompositeOperation='destination-out';g.drawImage(target,0,0);g.globalCompositeOperation='source-over';
}
// Visibility history is an alpha raster. Add light linearly (lighter), and
// intersect with the current hard visibility every frame. Thus an old view
// can only delay revealing pixels; it cannot keep any newly hidden pixel lit.
// A scratch/output canvas also handles world-coordinate reprojection on a
// cache rebuild, avoiding a fourth retained raster.
export class VisionPolish{
 constructor(){this.clear();}
 invalidate(){this.key=null;}
 clear(){
  release(this.history);release(this.output);release(this.soft);
  this.history=this.output=this.soft=null;this.raster=null;this.key=null;this.until=-Infinity;this.lastAt=null;this.active=false;
 }
 render(target,r,{softEdges=false,smoothReveal=false,revealMs=REVEAL_MS,context='',reason=null,now,color}){
  smoothReveal=smoothReveal&&revealMs>0;
  const requested=softEdges||smoothReveal;
  if(!requested||r.w*r.h>MAX_POLISH_PIXELS||Math.max(r.w,r.h)>MAX_POLISH_EDGE){
   this.clear();return {canvas:target,pixels:0,active:false,bypassed:requested};
  }
  const key=JSON.stringify([context,r.floorId,r.opaque,r.mode,softEdges,smoothReveal,revealMs]);
  const old=this.raster,reset=key!==this.key||!old;
  if(reset)this.clear();
  const changed=reset||old!==r;
  // Only a new visibility geometry starts a reveal. Pure camera changes,
  // floor changes, snapshots and role/observer switches must not do so.
  const newGeometry=!reset&&changed&&reason==='geometry';
  if(smoothReveal&&newGeometry)this.until=now+revealMs;
  const wasActive=this.active;
  this.active=smoothReveal&&now<this.until;
  if(!changed&&!wasActive&&!this.active)return this.result(target,r);
  if(softEdges&&changed){
   this.soft??=surface();const g=prepare(this.soft,r);g.clearRect(0,0,r.w,r.h);
   // Feather inward: blur may darken currently visible pixels, but the
   // unfiltered hard mask composited last guarantees no outward reveal.
   g.filter=`blur(${3*r.density}px)`;g.drawImage(target,0,0);g.filter='none';g.drawImage(target,0,0);
  }
  if(smoothReveal){
   this.history??=surface();this.output??=surface();
   if(reset||!this.active){
    const g=prepare(this.history,r);invertHardMask(g,target,r,'#fff');
   }else{
    const ratio=r.scale/old.scale,dx=(old.x-r.x)*r.scale+r.padX-old.padX*ratio,dy=(old.y-r.y)*r.scale+r.padY-old.padY*ratio;
    if(this.history.width!==r.w||this.history.height!==r.h||ratio!==1||dx!==0||dy!==0){
     const scratch=prepare(this.output,r);
     // A viewport entering previously uncached space has no temporal
     // history there. Start it at full visibility, then apply the hard clip.
     scratch.fillStyle='#fff';scratch.fillRect(0,0,r.w,r.h);
     scratch.clearRect(dx,dy,old.w*ratio,old.h*ratio);
     scratch.drawImage(this.history,dx,dy,old.w*ratio,old.h*ratio);
     const h=prepare(this.history,r);h.clearRect(0,0,r.w,r.h);h.drawImage(this.output,0,0);
    }
    const g=prepare(this.history,r);
    // Start the newly revealed part promptly, including after a long idle.
    const dt=Math.max(0,now-(this.lastAt??now));
    const step=Math.min(1,(newGeometry&&(dt===0||dt>revealMs)?16.7:dt)/revealMs);
    g.globalCompositeOperation='lighter';g.globalAlpha=step;g.fillStyle='#fff';g.fillRect(0,0,r.w,r.h);
    g.globalAlpha=1;g.globalCompositeOperation='destination-out';g.drawImage(target,0,0);g.globalCompositeOperation='source-over';
   }
   const g=prepare(this.output,r);
   if(this.active){
    invertHardMask(g,this.history,r,color);
    g.drawImage(this.soft||target,0,0);
   }else{
    g.clearRect(0,0,r.w,r.h);g.drawImage(this.soft||target,0,0);
   }
  }
  this.key=key;this.raster=r;this.lastAt=now;
  return this.result(target,r);
 }
 result(target,r){return {canvas:this.output||this.soft||target,pixels:r.w*r.h*(Number(!!this.history)+Number(!!this.output)+Number(!!this.soft)),active:this.active,bypassed:false};}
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
