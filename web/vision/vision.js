import {avatarKey} from '../characters/appearance.js';
import {paint,mapBackground as MAP_BACKGROUND} from '../themes/theme.js';
import {fogRasterBudget} from './fog.js';
import {VisionPolish,MAX_POLISH_PIXELS,MIN_REVEAL_MS,REVEAL_MS,revealEnabled,singleEyePaths} from './vision-polish.js';

function node(tag,text=''){
 const n=document.createElement(tag);
 if(text)n.textContent=text;
 return n;
}

function polygonContainsPoint(polygon,x,y){
 if(!polygon?.length)return false;
 let inside=false;
 for(let i=0,j=polygon.length-1;i<polygon.length;j=i++){
  const a=polygon[j],b=polygon[i];
  if((a.y>y)!==(b.y>y)&&x<(b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x)inside=!inside;
 }
 return inside;
}
export function visionContains(vision,floor,x,y){
 if(!vision||vision.mode==='full')return true;
 return vision.floorId===floor&&visionMaskIndex(vision,x,y)>=0;
}
export function visionMaskIndex(vision,x,y){
 for(let i=0;i<(vision.masks?.length||0);i++){
  if(polygonContainsPoint(vision.masks[i],x,y)&&(!vision.predictionClips||!(i in vision.predictionClips)||polygonContainsPoint(vision.predictionClips[i],x,y)))return i;
 }
 return -1;
}
// Only terrain and server-provided wall markings may follow a public
// prediction ahead of confirmation. Live objects still use visionContains.
function terrainClips(vision,fog){
 return fog?.terrainPrediction?null:vision.predictionClips;
}
function wallVisionMasks(vision,floor){
 return vision&&vision.floorId===floor&&(vision.mode==='selected'||vision.mode==='union')?vision.masks:null;
}
// FOV polygons are replaced on a pose change. Group consecutive edges
// once per polygon, including the closing edge, and let old indices expire
// with their masks. Both intersections and point tests use the same boxes.
const wallMaskBlocks=new WeakMap(),WALL_EPS=1e-6,CUT_EPS=1e-10;
function wallBlocks(poly){
 let blocks=wallMaskBlocks.get(poly);
 if(blocks)return blocks;
 blocks=[];
 for(let start=0;start<poly.length;start+=16){
  const end=Math.min(start+16,poly.length),prev=poly[start?start-1:poly.length-1];
  let left=prev.x,right=prev.x,top=prev.y,bottom=prev.y;
  for(let i=start;i<end;i++){
   const {x,y}=poly[i];
   left=Math.min(left,x);right=Math.max(right,x);top=Math.min(top,y);bottom=Math.max(bottom,y);
  }
  const pad=2*WALL_EPS;
  blocks.push({start,end,left:left-pad,right:right+pad,top:top-pad,bottom:bottom+pad});
 }
 wallMaskBlocks.set(poly,blocks);
 return blocks;
}

function wallMaskContains(poly,x,y){
 if(!poly||poly.length<3)return false;
 let inside=false;
 for(const block of wallBlocks(poly)){
  if(y<block.top||y>block.bottom||x>block.right)continue;
  for(let i=block.start,j=i?i-1:poly.length-1;i<block.end;j=i++){
   const p=poly[j],q=poly[i],dx=q.x-p.x,dy=q.y-p.y;
   if((p.y>y)!==(q.y>y)&&x<p.x+dx*(y-p.y)/dy)inside=!inside;
   if(x<block.left)continue;
   const u=x-p.x,v=y-p.y,length2=dx*dx+dy*dy;
   if(!length2)continue;
   const eps=WALL_EPS*Math.sqrt(length2),along=u*dx+v*dy;
   if(Math.abs(dx*v-dy*u)<=eps&&along>=-eps&&along<=length2+eps)return true;
  }
 }
 return inside;
}

// Clip the centreline, including polygon boundaries, rather than clipping the
// painted stroke. Restricted eyes must satisfy both of their contours.
export function visibleWallIntervals(edge,vision,floor,fog=null){
 const polys=wallVisionMasks(vision,floor);
 if(!polys?.length)return [];
 const [x,y,a,b]=edge,dx=a-x,dy=b-y,len=Math.hypot(dx,dy);
 if(!len)return [];
 const left=Math.min(x,a),right=Math.max(x,a),top=Math.min(y,b),bottom=Math.max(y,b);
 const cross=(u,v)=>dx*v-dy*u;
 const cuts=[0,1],clips=terrainClips(vision,fog);
 // Discard cuts indistinguishable from 0/1 before sorting. Otherwise a
 // skipped sliver leaves the visible interval just short of its end dot.
 const add=t=>{if(t>CUT_EPS&&t<1-CUT_EPS)cuts.push(t);};
 const collect=poly=>{
  if(!poly?.length)return;
  for(const block of wallBlocks(poly)){
   if(right<block.left||left>block.right||bottom<block.top||top>block.bottom)continue;
   for(let i=block.start,j=i?i-1:poly.length-1;i<block.end;j=i++){
    const p=poly[j],q=poly[i],u=p.x-x,v=p.y-y,s=q.x-p.x,t=q.y-p.y,den=cross(s,t);
    if(Math.abs(den)>1e-12){const k=-cross(u,v)/den;if(k>=0&&k<=1)add((u*t-v*s)/den);}
    else if(Math.abs(cross(u,v))<=WALL_EPS*len){add((u*dx+v*dy)/(len*len));add(((q.x-x)*dx+(q.y-y)*dy)/(len*len));}
   }
  }
 };
 for(let i=0;i<polys.length;i++){collect(polys[i]);if(clips?.[i])collect(clips[i]);}
 cuts.sort((a,b)=>a-b);const result=[];
 for(let i=1;i<cuts.length;i++){const lo=cuts[i-1],hi=cuts[i];if(hi-lo<CUT_EPS)continue;const t=(lo+hi)/2,px=x+dx*t,py=y+dy*t;
  if(polys.some((poly,j)=>wallMaskContains(poly,px,py)&&(!clips||!(j in clips)||wallMaskContains(clips[j],px,py)))){
   const last=result.at(-1);if(last&&lo-last[1]<CUT_EPS)last[1]=hi;else result.push([lo,hi]);
  }
 }return result;
}

// A vector overlay above the opaque mask; no additional viewport raster.
const FULL_WALL=[[0,1]];
export class VisibleWalls{
 constructor(){this.svg=null;this.cache=new WeakMap();this.masks=null;this.clips=null;this.floor=null;}
 draw(ctx,lines,vision,floor,camera,view,overlay,unrestricted=false,fog=null){
  const direct=unrestricted&&!vision&&!!lines?.length;
  const masks=lines?.length?wallVisionMasks(vision,floor):null;
  const clips=masks?.length?terrainClips(vision,fog):null;
  if(this.masks!==masks||this.clips!==clips||this.floor!==floor){this.cache=new WeakMap();this.masks=masks;this.clips=clips;this.floor=floor;}
  if(this.svg&&(!masks?.length||this.svg.parentNode!==overlay)){this.svg.remove();this.svg=null;}
  if(!direct&&!masks?.length)return;
  const ns='http://www.w3.org/2000/svg',scale=camera.scale,r=1/scale;
  if(!direct&&overlay&&!this.svg){this.svg=document.createElementNS(ns,'svg');this.svg.style.cssText='position:absolute;inset:0;width:100%;height:100%;pointer-events:none';overlay.append(this.svg);}
  const svg=this.svg;if(svg){if(overlay.lastChild!==svg)overlay.append(svg);svg.setAttribute('viewBox',`${camera.x} ${camera.y} ${view.right-camera.x} ${view.bottom-camera.y}`);svg.replaceChildren();}
  const dash=5*r,gap=4*r;
  ctx.save();ctx.setLineDash([dash,gap]);
  for(const line of lines){const [x,y,a,b]=line.edge,width=(line.lineWidth||1.5)*r,dot=Math.max(2*r,width/2),pad=dot;if(Math.min(x,a)>view.right+pad||Math.max(x,a)<camera.x-pad||Math.min(y,b)>view.bottom+pad||Math.max(y,b)<camera.y-pad)continue;
   ctx.lineWidth=width;
   let intervals=direct?FULL_WALL:this.cache.get(line);if(!intervals){intervals=visibleWallIntervals(line.edge,vision,floor,fog);this.cache.set(line,intervals);}
   const dx=a-x,dy=b-y,len=Math.hypot(dx,dy);
   for(const [lo,hi] of intervals){const x1=x+dx*lo,y1=y+dy*lo,x2=x+dx*hi,y2=y+dy*hi;
    // Advance past the hidden prefix so every fragment follows the original wall's pattern.
    const offset=(lo*len)%(dash+gap);
    if(svg){const path=document.createElementNS(ns,'path');path.setAttribute('d',`M${x1} ${y1}L${x2} ${y2}`);path.setAttribute('stroke',line.color);path.setAttribute('stroke-width',width);path.setAttribute('stroke-dasharray',`${dash} ${gap}`);path.setAttribute('stroke-dashoffset',offset);svg.append(path);}
    else{ctx.strokeStyle=line.color;ctx.lineDashOffset=offset;ctx.beginPath();ctx.moveTo(x1,y1);ctx.lineTo(x2,y2);ctx.stroke();}
    for(const t of [lo,hi]){if(t!==0&&t!==1)continue;const px=x+dx*t,py=y+dy*t;
     if(svg){const c=document.createElementNS(ns,'circle');c.setAttribute('cx',px);c.setAttribute('cy',py);c.setAttribute('r',dot);c.setAttribute('fill',line.color);svg.append(c);}
     else{ctx.fillStyle=line.color;ctx.beginPath();ctx.arc(px,py,dot,0,Math.PI*2);ctx.fill();}
    }
   }
  }ctx.restore();
 }
}

function polygonPath(ctx,polygon){
 ctx.beginPath();ctx.moveTo(polygon[0].x,polygon[0].y);
 for(let i=1;i<polygon.length;i++)ctx.lineTo(polygon[i].x,polygon[i].y);
 ctx.closePath();
}

export function lookAngle(center,point){
 return (Math.atan2(point.y-center.y,point.x-center.x)*180/Math.PI+360)%360;
}

export function lookHandle(token,scale,angle=token.lookAngle||0){
 const distance=token.size/2+11/scale,radians=angle*Math.PI/180;
 return {x:token.x+Math.cos(radians)*distance,y:token.y+Math.sin(radians)*distance,r:7/scale};
}

export function hitLookHandle(handle,point){
 return Math.hypot(handle.x-point.x,handle.y-point.y)<=handle.r;
}

export function drawLookHandle(ctx,token,scale,angle){
 const h=lookHandle(token,scale,angle);
 ctx.save();
 ctx.lineWidth=1.5/scale;
 ctx.strokeStyle=paint.accent;
 const dx=h.x-token.x,dy=h.y-token.y,d=Math.hypot(dx,dy),fraction=(token.size/2)/d;
 ctx.beginPath();
 ctx.moveTo(token.x+dx*fraction,token.y+dy*fraction);
 ctx.lineTo(h.x,h.y);
 ctx.stroke();
 ctx.beginPath();
 ctx.arc(h.x,h.y,5/scale,0,Math.PI*2);
 ctx.fillStyle=paint.inset;
 ctx.fill();
 ctx.stroke();
 ctx.restore();
}

export {MAP_BACKGROUND};

// One raster around the viewport, never a texture of the whole world. Extra
// cache area is bounded; on very large displays fall back to viewport size.
const MASK_CACHE_PIXELS=8*1024*1024,MASK_CACHE_EDGE=4096,ZOOM_SETTLE_MS=140,MAX_ZOOM_REUSE=1.5;
const GEOMETRY_SETTLE_MS=250,FOG_MOTION_PIXELS=3*1024*1024;
export function maskRasterSize(width,height,dpr,cached=true,pixelBudget=MASK_CACHE_PIXELS){
 const w=Math.max(1,Math.ceil(width*dpr)),h=Math.max(1,Math.ceil(height*dpr));
 const available=cached?Math.min(1.5,Math.sqrt(pixelBudget/(w*h)),MASK_CACHE_EDGE/w,MASK_CACHE_EDGE/h):1;
 // A few pixels of padding would cause frequent, more expensive rebuilds.
 const factor=available>=1.12?available:1;
 const padX=Math.floor(w*(factor-1)/2),padY=Math.floor(h*(factor-1)/2);
 return {w:w+2*padX,h:h+2*padY,padX,padY};
}

export class VisionMask{
 constructor(mount=null){this.mount=mount;this.canvas=null;this.overlay=null;this.cache=null;this.lastView=null;this.lastPanAt=-Infinity;this.lastGeometryAt=-Infinity;this.lastZoomAt=-Infinity;this.zoomPending=false;this.fogQualityPending=false;this.foreground=null;this.polish=new VisionPolish();this.presented=null;}
 clear(){
  this.clearForeground();this.polish.clear();this.presented=null;
  if(this.overlay){this.overlay.remove();this.overlay=null;}
  if(this.canvas){this.canvas.width=1;this.canvas.height=1;this.canvas=null;}
  this.cache=null;this.masks=null;this.lastView=null;this.lastPanAt=-Infinity;this.lastGeometryAt=-Infinity;this.lastZoomAt=-Infinity;this.zoomPending=false;this.fogQualityPending=false;
 }
 needsFrame(now){return this.polish.active||this.zoomPending&&now-this.lastZoomAt>=ZOOM_SETTLE_MS||this.fogQualityPending&&now-this.lastGeometryAt>=GEOMETRY_SETTLE_MS;}
 draw(ctx,vision,camera,width,height,dpr,{quality=1,mode='cached',floorId=vision?.floorId,now=performance.now(),softEdges=false,smoothReveal=false,revealMs=REVEAL_MS,frameMs=MIN_REVEAL_MS,effectContext='',fog=null,lowMemory=false}={}){
  if(!vision||vision.mode==='full'||mode==='off'){this.clear();return {status:mode==='off'?'disabled':'inactive',pixels:0};}
  const opaque=!!vision.hideOutsideVision,masks=vision.floorId===floorId?vision.masks:null,clips=vision.floorId===floorId?terrainClips(vision,fog):null;
  const old=this.cache,previousView=this.lastView;
  const geometryChanged=old&&old.floorId===floorId&&(old.masks!==masks||old.clips!==clips);
  if(old?.floorId!==floorId)this.lastGeometryAt=-Infinity;
  else if(geometryChanged)this.lastGeometryAt=now;
  const stableGeometry=now-this.lastGeometryAt>=GEOMETRY_SETTLE_MS;
  // Avoid toggling history on/off around a single frame interval. After an
  // automatic bypass, require a little headroom before enabling it again.
  const sameReveal=old&&old.floorId===floorId&&old.requestedReveal===smoothReveal&&old.revealMs===revealMs;
  const revealThreshold=sameReveal&&!old.effectiveReveal?frameMs*1.25:frameMs;
  const effectiveReveal=revealEnabled(smoothReveal,revealMs,revealThreshold);
  const budget=fog?fogRasterBudget(width,height,dpr*quality,lowMemory,smoothReveal||softEdges&&masks?.length>1):null;
  // Limit fill and compositing work during repeated FOV changes on large
  // displays. The same contours and clips are rasterized on every rebuild.
  const idleDensity=budget?.density??dpr*quality;
  const density=budget&&!stableGeometry?Math.min(idleDensity,Math.sqrt(FOG_MOTION_PIXELS/(width*height))):idleDensity;
  this.fogQualityPending=density<idleDensity;
  const solid=softEdges||effectiveReveal,scale=camera.scale*density;
  const panning=previousView&&previousView.floorId===floorId&&previousView.scale===camera.scale&&previousView.width===width&&previousView.height===height&&(previousView.x!==camera.x||previousView.y!==camera.y);
  if(previousView?.floorId!==floorId||previousView?.scale!==camera.scale)this.lastPanAt=-Infinity;
  if(panning)this.lastPanAt=now;
  // Only stable geometry benefits from a larger buffer during pan.
  this.lastView={x:camera.x,y:camera.y,scale:camera.scale,width,height,floorId};

  const zooming=!!previousView&&previousView.floorId===floorId&&previousView.scale!==camera.scale;
  if(zooming)this.lastZoomAt=now;
  const background=opaque?MAP_BACKGROUND:solid?paint.fog:paint.fogTranslucent;
  let reason=!old?'initial':old.floorId!==floorId?'floor':geometryChanged?'geometry':old.opaque!==opaque||old.background!==background||old.solid!==solid||old.softEdges!==softEdges||old.effectiveReveal!==effectiveReveal?'opacity':old.mode!==mode?'mode':old.density!==density?'resolution':old.width!==width||old.height!==height?'viewport':null;
  if(!reason&&old.fogRevision!==fog?.revision)reason='fog';
  // Map the current viewport into the ORIGINAL raster's world coordinates.
  // Reuse is allowed only with full coverage and bounded magnification.
  const rasterScale=old?.scale??scale;let ratio=scale/rasterScale;
  let sx=old?(camera.x-old.x)*rasterScale+old.padX:0,sy=old?(camera.y-old.y)*rasterScale+old.padY:0;
  let sw=width*density/ratio,sh=height*density/ratio;
  const guard=opaque&&ratio!==1?2:0;
  const covered=old&&sx>=guard&&sy>=guard&&sx+sw<=old.w-guard&&sy+sh<=old.h-guard;
  if(!reason&&old.scale!==scale){
   if(mode==='viewport'||opaque&&!old.padX&&!old.padY||ratio>MAX_ZOOM_REUSE||ratio<1/MAX_ZOOM_REUSE||!covered)reason='zoom';
   else if(now-this.lastZoomAt>=ZOOM_SETTLE_MS)reason='zoom-settle';
  }
  if(!reason&&(mode==='viewport'||!old.padX&&!old.padY&&ratio===1?camera.x!==old.x||camera.y!==old.y:!covered))reason='camera';
  if(!this.canvas){this.canvas=node('canvas');this.canvas.className='vision-mask-raster';this.canvas.setAttribute('aria-hidden','true');}
  const c=this.canvas;
  if(reason){
   // Padding pays off only while the world-space visibility geometry is stable.
   const padded=stableGeometry&&(reason==='zoom'?(opaque||!!old&&scale<old.scale):reason!=='zoom-settle'&&(panning||now-this.lastPanAt<250));
   const softPaths=softEdges?singleEyePaths(masks,clips):null;
   const auxiliary=effectiveReveal||softEdges&&softPaths===null;
   const {w,h,padX,padY}=mode==='viewport'?{w:Math.max(1,Math.round(width*density)),h:Math.max(1,Math.round(height*density)),padX:0,padY:0}:maskRasterSize(width,height,density,padded,budget?.limit??(auxiliary?MAX_POLISH_PIXELS:MASK_CACHE_PIXELS));
   if(c.width!==w)c.width=w;
   if(c.height!==h)c.height=h;
   this.cache={x:camera.x,y:camera.y,scale,density,width,height,w,h,padX,padY,masks,clips,floorId,opaque,background,mode,solid,softEdges,effectiveReveal,requestedReveal:smoothReveal,revealMs,softPaths};this.masks=masks;
   this.cache.fogRevision=fog?.revision;
   sx=padX;sy=padY;ratio=1;sw=width*density;sh=height*density;
   const mask=c.getContext('2d');
   mask.setTransform(1,0,0,1,0,0);
   mask.globalCompositeOperation='source-over';
   mask.clearRect(0,0,w,h);
   mask.fillStyle=background;
   mask.fillRect(0,0,w,h);
   mask.globalCompositeOperation='destination-out';
   mask.fillStyle='#000';
   mask.setTransform(scale,0,0,scale,padX-camera.x*scale,padY-camera.y*scale);
   for(let i=0;i<(masks?.length||0);i++){
    const polygon=masks[i];if(!polygon||polygon.length<3)continue;
    // Restricted local prediction must never erase the mask outside the
    // corresponding authoritative eye, even with approximate ray sampling.
    if(clips&&i in clips){
     const clip=clips[i];if(!clip||clip.length<3)continue;
     mask.save();polygonPath(mask,clip);mask.clip();polygonPath(mask,polygon);mask.fill();mask.restore();
    }else{polygonPath(mask,polygon);mask.fill();}
   }
   if(opaque&&(padX||padY)&&masks?.length){
    // Resampling a translated or scaled opaque texture must not open a fringe beyond
    // the authorized contour. Expand the opaque union by two raster pixels
    // (not each polygon individually, which would add seams in overlaps).
    mask.setTransform(1,0,0,1,0,0);mask.globalCompositeOperation='source-over';
    mask.drawImage(c,2,0);mask.drawImage(c,-2,0);mask.drawImage(c,0,2);mask.drawImage(c,0,-2);
   }
  }
  const raster=this.cache;raster.requestedReveal=smoothReveal;raster.revealMs=revealMs;this.zoomPending=ratio!==1;
  const wasActive=this.polish.active;
  const polishStarted=performance.now(),polished=this.polish.render(c,raster,{softEdges,smoothReveal,revealMs,frameMs,effectiveReveal,context:effectContext,reason,now,color:opaque?MAP_BACKGROUND:paint.fog}),shown=polished.canvas,polishMs=performance.now()-polishStarted;
  // Apply once to each newly composed surface. Reusing the same canvas
  // on a pan must never accumulate transparency.
  if(fog&&(reason||wasActive||polished.active||raster.fogSurface!==shown)){
   fog.paint(shown.getContext('2d'),raster);
   raster.fogSurface=shown;
  }
  if(opaque&&this.mount){
   if(!this.overlay){this.overlay=node('div');this.overlay.className='vision-occlusion';this.overlay.setAttribute('aria-hidden','true');this.mount.append(this.overlay);}
   if(this.presented!==shown||shown.parentNode!==this.overlay){this.presented?.remove();this.overlay.append(shown);if(this.foreground)this.overlay.append(this.foreground);this.presented=shown;}
   // Transform the existing texture without a second viewport-sized raster.
   const w=`${mode==='viewport'?width:raster.w/density}px`,h=`${mode==='viewport'?height:raster.h/density}px`,transform=mode==='viewport'?'none':`translate(${-sx*ratio/density}px,${-sy*ratio/density}px)${ratio===1?'':` scale(${ratio})`}`;
   if(shown.style.width!==w)shown.style.width=w;if(shown.style.height!==h)shown.style.height=h;if(shown.style.transform!==transform)shown.style.transform=transform;
  }else{
   if(this.overlay){this.clearForeground();this.overlay.remove();this.overlay=null;this.presented=null;}
   ctx.save();if(solid&&!opaque)ctx.globalAlpha=(ctx.globalAlpha??1)*.91;
   if(mode==='viewport'){ctx.setTransform(1,0,0,1,0,0);ctx.drawImage(shown,0,0,Math.round(width*dpr),Math.round(height*dpr));}
   else{ctx.setTransform(dpr,0,0,dpr,0,0);ctx.drawImage(shown,sx,sy,sw,sh,0,0,width,height);}
   ctx.restore();
  }
  return {status:reason?'rebuild':'hit',reason,pixels:raster.w*raster.h,width:raster.w,height:raster.h,padded:!!(raster.padX||raster.padY),zoomReused:ratio!==1,polishPixels:polished.pixels,polishActive:polished.active,polishBypassed:polished.bypassed,polishMs,softMs:polished.softMs,revealCpuMs:polished.revealCpuMs,composeMs:polished.composeMs,auxMs:polished.auxMs,auxPixels:polished.auxPixels,softMode:polished.softMode,shortReveal:polished.shortReveal};
 }
 clearForeground(){if(this.foreground){this.foreground.remove();this.foreground.width=this.foreground.height=1;this.foreground=null;}}
 // A small authorized marker/handle above the opaque mask. The map and
 // other entities remain in the lower, masked layers.
 drawForeground(camera,width,height,dpr,token,paint){
  if(!token){this.clearForeground();return;}
  const x=(token.x-camera.x)*camera.scale,y=(token.y-camera.y)*camera.scale,r=token.size*camera.scale/2+24;
  this.drawForegroundRect(width,height,dpr,{left:x-r,top:y-r,width:r*2,height:r*2},paint,camera);
 }
 // A bounded sprite-sized surface. Keep its dimensions stable as the token
 // moves: clipping to the viewport on every subpixel move caused reallocations.
 // The parent already clips to the stage. Clip very large sprites explicitly.
 drawForegroundRect(width,height,dpr,bounds,paint,worldCamera=null){
  if(!this.overlay||!bounds){this.clearForeground();return;}
  let {left,top,width:w,height:h}=bounds;
  if(!(w>0&&h>0)||left>=width||top>=height||left+w<=0||top+h<=0){this.clearForeground();return;}
  if(w>width){const right=Math.min(width,left+w);left=Math.max(0,left);w=right-left;}
  if(h>height){const bottom=Math.min(height,top+h);top=Math.max(0,top);h=bottom-top;}
  w=Math.ceil(w);h=Math.ceil(h);
  const density=Math.min(dpr,1024/w,1024/h);
  if(!this.foreground){this.foreground=node('canvas');this.foreground.setAttribute('aria-hidden','true');this.foreground.style.cssText='position:absolute;pointer-events:none;max-width:none;max-height:none;';this.overlay.append(this.foreground);}
  const c=this.foreground,cw=Math.max(1,Math.min(1024,Math.ceil(w*density))),ch=Math.max(1,Math.min(1024,Math.ceil(h*density)));
  if(c.width!==cw)c.width=cw;if(c.height!==ch)c.height=ch;
  for(const [key,value] of [['left',`${left}px`],['top',`${top}px`],['width',`${w}px`],['height',`${h}px`]])if(c.style[key]!==value)c.style[key]=value;
  const ctx=c.getContext('2d');ctx.setTransform(1,0,0,1,0,0);ctx.globalAlpha=1;ctx.globalCompositeOperation='source-over';ctx.clearRect(0,0,cw,ch);
  const scale=worldCamera?.scale??1;
  ctx.setTransform(scale*cw/w,0,0,scale*ch/h,(-left-(worldCamera?.x??0)*scale)*cw/w,(-top-(worldCamera?.y??0)*scale)*ch/h);
  paint(ctx);
 }
}

// FOV deltas do not modify the observer roster or the sheet's resources.
// Compare only UI dependencies, never serialize the mask or area contour.
export function visionUIChanged(previous,next){
 return previous?.mode!==next?.mode||!!previous?.noObserver!==!!next?.noObserver;
}
export function visionInitiativeUIChanged(previous,next){
 if(previous===next)return false;
 const {activePosition:oldPosition,...oldUI}=previous||{};
 const {activePosition:newPosition,...newUI}=next||{};
 return JSON.stringify(oldUI)!==JSON.stringify(newUI);
}
export function visionAreaUIChanged(previous=[],next=[]){
 if(previous.length!==next.length)return true;
 const fields=a=>[a.id,a.floorId,a.actionId,a.effectId,a.inspection?.name,a.radiusMeters,a.remainingMs,a.visible,a.paused,a.spatial];
 return previous.some((a,i)=>JSON.stringify(fields(a))!==JSON.stringify(fields(next[i])));
}

export function updateVisionView(previous,next){
 if(!next?.reuseMasks)return next;
 const predictionGeometry=next.reusePredictionGeometry?previous?.predictionGeometry:next.predictionGeometry;
 const updates=Object.entries(next.maskChanges||{});
 const masks=updates.length?[...(previous?.masks||[])]:previous?.masks;
 for(const [index,polygon] of updates)masks[index]=polygon;
 return {...next,masks,predictionGeometry};
}

export class VisionControls{
 constructor({mount,choose,mode,avatar}){
  this.mount=mount;
  this.choose=choose;
  this.mode=mode;
  this.avatar=avatar;
  this.rows=new Map();
  this.stateKey='';
  this.controls=node('div');
  this.controls.className='vision-modes';
  this.roster=node('div');
  this.roster.className='vision-roster';
  this.message=node('p');
  this.message.className='vision-message';
  this.message.setAttribute('role','status');
  mount.append(this.controls,this.roster,this.message);
 }
 remove(id){
  const row=this.rows.get(id);
  row.abort?.abort();
  if(row.url)URL.revokeObjectURL(row.url);
  row.button.remove();
  this.rows.delete(id);
 }
 clearActorPicker(){
  this.actor?.remove();
  this.search?.remove();
  this.actor=null;
  this.search=null;
  this.updateActorOptions=null;
 }
 refresh(state,gm,selected,floor){
  const view=gm?null:state?.vision,preview=!!state?.playerPreview,role=preview?'preview':'player';
  this.mount.hidden=!view;
  if(!view){
   for(const id of this.rows.keys())this.remove(id);
   this.clearActorPicker();
   this.stateKey='';
   return;
  }
  const tokens=Object.values(state.ownedTokens||{});
  const choices=preview?[]:[['selected','Мой персонаж'],['union','Общий обзор']];
  const key=role+'/'+view.mode;
  if(this.stateKey!==key){
   this.controls.replaceChildren();
   this.controls.hidden=choices.length===0;
   for(const [id,title] of choices){
    const b=node('button',title);
    b.type='button';
    b.setAttribute('aria-pressed',String(view.mode===id));
    b.onclick=()=>this.mode(id);
    this.controls.append(b);
   }
   this.stateKey=key;
  }
  this.selected=state.activeTokenId;
  this.message.hidden=!view.noObserver;
  this.message.textContent=preview?'Выберите персонажа для просмотра.':'Попросите ГМа назначить вам персонажа.';
  if(preview&&state.previewTokenChoices){
   for(const id of this.rows.keys())this.remove(id);
   const roster=state.previewTokenChoices;
   if(!this.actor?.isConnected||this.actorRole!==role){
    this.actor=node('select');
    this.actor.setAttribute('aria-label','Активный персонаж');
    this.actor.onchange=()=>{
     const id=this.actor.value;
     this.actor.value=this.selected||'';
     this.choose(id,false,false);
    };
    this.search=node('input');
    this.search.type='search';
    this.search.placeholder='Найти персонажа';
    this.search.setAttribute('aria-label',this.search.placeholder);
    this.search.oninput=()=>this.updateActorOptions();
    this.roster.replaceChildren(this.search,this.actor);
    this.actorRole=role;
    this.optionsKey='';
   }
   this.search.hidden=roster.size<=64;
   this.updateActorOptions=()=>{
    const options=[];
    const query=this.search.hidden?'':(this.search.value||'').trim().toLocaleLowerCase();
    const current=roster.get(this.selected);
    if(current)options.push(current);
    const matches=token=>token.id!==this.selected&&(!query||`${token.name||token.id} ${state.floors?.[token.floorId]?.name||''}`.toLocaleLowerCase().includes(query));
    for(const token of roster.values()){
     if(matches(token))options.push(token);
     if(options.length>=64)break;
    }
    const labels=options.map(t=>{
     const name=t.name||t.id,floorName=state.floors?.[t.floorId]?.name;
     return [t.id,floorName?`${name} · ${floorName}`:name];
    });
    const optionsKey=JSON.stringify(labels);
    if(this.optionsKey!==optionsKey){
     this.actor.replaceChildren();
     this.actor.append(node('option','Выберите персонажа'));
     this.actor.firstChild.value='';
     for(const [id,name] of labels){
      const option=node('option',name);
      option.value=id;
      this.actor.append(option);
     }
     this.optionsKey=optionsKey;
    }
    this.actor.value=this.selected||'';
   };
   this.updateActorOptions();
   return;
  }
  this.clearActorPicker();
  const wanted=new Set(tokens.map(t=>t.id));
  for(const id of this.rows.keys())if(!wanted.has(id))this.remove(id);
  for(const t of tokens){
   let row=this.rows.get(t.id);
   const asset=avatarKey(state.tokenListAvatars?.[t.id]);
   if(row&&row.asset!==asset){this.remove(t.id);row=null;}
   if(!row){
    const button=node('button'),name=node('span'),image=node('img'),initial=node('span');
    image.alt='';
    image.hidden=true;
    initial.className='vision-avatar';
    button.type='button';
    button.append(image,initial,name);
    button.onclick=()=>this.choose(t.id,false,false);
    button.ondblclick=()=>this.choose(t.id,true,false);
    row={button,name,image,initial,asset,url:'',abort:new AbortController()};
    this.rows.set(t.id,row);
    this.roster.append(button);
    if(asset){
     const entry=row;
     this.avatar(asset,entry.abort.signal).then(blob=>{
      if(entry.abort.signal.aborted)return;
      entry.url=URL.createObjectURL(blob);
      image.src=entry.url;
      image.hidden=false;
      initial.hidden=true;
     }).catch(()=>{});
    }
   }
   row.name.textContent=t.name;
   row.initial.textContent=t.name?.[0]||'◆';
   row.button.setAttribute('aria-pressed',String(t.id===this.selected));
   row.button.title=state.floors?.[t.floorId]?.name||'';
  }
 }
}
