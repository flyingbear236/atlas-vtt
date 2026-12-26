import {defaultGlowColor} from './defaults.js';
import {paint} from '../themes/theme.js';
import {previewElement} from './element-preview.js';
export function orderedFloors(state){return Object.values(state?.floors||{}).sort((a,b)=>a.order-b.order||a.id.localeCompare(b.id));}
export function orderedLayers(state,floorId){return Object.values(state?.layers||{}).filter(layer=>layer.floorId===floorId).sort((a,b)=>a.order-b.order||a.id.localeCompare(b.id));}

// Keeps only render order. Element values are resolved from current state so
// transform previews do not invalidate the index or retain stale objects.
export class SceneRenderIndex {
  constructor(){this.layers=new Map();this.objectLayers=new Map();this.rebuilds=0;}
  clear(){this.layers.clear();this.objectLayers.clear();}
  reset(){this.clear();}
  invalidateLayer(id){if(id){this.layers.delete(id);this.objectLayers.delete(id);}}
  elementChanged(previous,next){
    if(!previous||!next||previous.layerId!==next.layerId||previous.floorId!==next.floorId||previous.zOrder!==next.zOrder){
      this.invalidateLayer(previous?.layerId);this.invalidateLayer(next?.layerId);
    }else if((!!previous.interaction&&!previous.interaction.disabled)!==(!!next.interaction&&!next.interaction.disabled)){this.objectLayers.delete(next.layerId);}
  }
  forLayer(state,layerId){
    let ids=this.layers.get(layerId);
    if(!ids){ids=Object.values(state?.elements||{}).filter(element=>element.layerId===layerId).sort((a,b)=>a.zOrder-b.zOrder||a.id.localeCompare(b.id)).map(element=>element.id);this.layers.set(layerId,ids);this.rebuilds++;}
    return ids;
  }
  forObjectLayer(state,layerId){
    let ids=this.objectLayers.get(layerId);
    if(!ids){ids=this.forLayer(state,layerId).filter(id=>{const i=state.elements[id]?.interaction;return i&&!i.disabled;});this.objectLayers.set(layerId,ids);}
    return ids;
  }
}

export function compositeFloors(state,currentFloorId){
  const floors=orderedFloors(state);if(!floors.length)return[];let index=floors.findIndex(f=>f.id===currentFloorId);if(index<0)index=0;
  if(index===0){const out=[{floor:floors[0],alpha:floors[0].opacity}];if(floors[1]){const alpha=floors[1].opacity*floors[1].opacityWhenViewedFromBelow;if(alpha>0)out.push({floor:floors[1],alpha});}return out;}
  const out=[];if(floors[0].opacity>0)out.push({floor:floors[0],alpha:floors[0].opacity});out.push({floor:floors[index],alpha:floors[index].opacity});return out;
}

export function inversePoint(transform,x,y){
  const cx=transform.x+transform.width/2,cy=transform.y+transform.height/2,angle=-transform.rotation*Math.PI/180,dx=x-cx,dy=y-cy;
  return {x:dx*Math.cos(angle)-dy*Math.sin(angle)+transform.width/2,y:dx*Math.sin(angle)+dy*Math.cos(angle)+transform.height/2};
}

function worldPoint(transform,x,y){
  const angle=transform.rotation*Math.PI/180,dx=x-transform.width/2,dy=y-transform.height/2,cx=transform.x+transform.width/2,cy=transform.y+transform.height/2;
  return {x:dx*Math.cos(angle)-dy*Math.sin(angle)+cx,y:dx*Math.sin(angle)+dy*Math.cos(angle)+cy};
}

// Every catalog entry now has an explicit lock. Older snapshots may omit it.
export function assetLocked(state,element){
  return !!(element?.locked ?? state?.layers?.[element?.layerId]?.locked);
}

export function hitElement(state,floorId,x,y,renderIndex,skipLocked=false,transforms=null){
  return elementsAtPoint(state,floorId,x,y,renderIndex,false,transforms).find(element=>!skipLocked||!assetLocked(state,element))||null;
}

export function elementsAtPoint(state,floorId,x,y,renderIndex,objectsOnly=false,transforms=null){
  const result=[],layers=orderedLayers(state,floorId).filter(layer=>layer.kind==='visual'&&layer.visible&&layer.opacity>0);
  for(let layerIndex=layers.length-1;layerIndex>=0;layerIndex--){
    const layer=layers[layerIndex],elements=renderIndex?(objectsOnly?renderIndex.forObjectLayer(state,layer.id):renderIndex.forLayer(state,layer.id)):Object.values(state?.elements||{}).filter(element=>element.layerId===layer.id).sort((a,b)=>a.zOrder-b.zOrder||a.id.localeCompare(b.id));
    for(let elementIndex=elements.length-1;elementIndex>=0;elementIndex--){const element=previewElement(renderIndex?state?.elements?.[elements[elementIndex]]:elements[elementIndex],transforms);if(!element||element.floorId!==floorId||!element.visible||element.opacity<=0||objectsOnly&&(!element.interaction||element.interaction.disabled))continue;const p=inversePoint(element.transform,x,y);if(p.x>=0&&p.y>=0&&p.x<=element.transform.width&&p.y<=element.transform.height)result.push(element);}
  }
  return result;
}

export function elementHandleAt(element,x,y,scale,allowRotation=true){
  if(!element)return null;const t=element.transform,r=9/scale;
  const handles=[['nw',0,0],['n',t.width/2,0],['ne',t.width,0],['e',t.width,t.height/2],['se',t.width,t.height],['s',t.width/2,t.height],['sw',0,t.height],['w',0,t.height/2]];if(allowRotation)handles.push(['rotate',t.width/2,-28/scale]);
  for(const [name,hx,hy]of handles){const p=worldPoint(t,hx,hy);if(Math.hypot(x-p.x,y-p.y)<=r)return name;}return null;
}

export function transformedFromDrag(start,handle,dx,dy,freeAspect=false){
  if(handle==='move')return {...start,x:start.x+dx,y:start.y+dy};
  if(handle==='rotate'){const cx=start.x+start.width/2,cy=start.y+start.height/2;return {...start,rotation:Math.atan2((start.pointerY+dy)-cy,(start.pointerX+dx)-cx)*180/Math.PI+90};}
  const angle=-start.rotation*Math.PI/180,localDX=dx*Math.cos(angle)-dy*Math.sin(angle),localDY=dx*Math.sin(angle)+dy*Math.cos(angle);let left=0,top=0,right=start.width,bottom=start.height;
  if(handle.includes('w'))left+=localDX;if(handle.includes('e'))right+=localDX;if(handle.includes('n'))top+=localDY;if(handle.includes('s'))bottom+=localDY;
  const corner=handle.length===2;if(corner&&!freeAspect){const ratio=start.width/start.height;let width=Math.max(8,right-left),height=Math.max(8,bottom-top);if(Math.abs(width-start.width)>Math.abs(height-start.height)*ratio)height=width/ratio;else width=height*ratio;if(handle.includes('w'))left=right-width;else right=left+width;if(handle.includes('n'))top=bottom-height;else bottom=top+height;}
  if(right-left<8){if(handle.includes('w'))left=right-8;else right=left+8;}if(bottom-top<8){if(handle.includes('n'))top=bottom-8;else bottom=top+8;}
  const oldCenter=worldPoint(start,start.width/2,start.height/2),newLocalCenter={x:(left+right)/2,y:(top+bottom)/2},newCenter=worldPoint(start,newLocalCenter.x,newLocalCenter.y);
  return {x:start.x+newCenter.x-oldCenter.x-(right-left-start.width)/2,y:start.y+newCenter.y-oldCenter.y-(bottom-top-start.height)/2,width:right-left,height:bottom-top,rotation:start.rotation};
}

function viewportPolygon(transform,view){return [[view.left,view.top],[view.right,view.top],[view.right,view.bottom],[view.left,view.bottom]].map(([x,y])=>inversePoint(transform,x,y));}
function polygonBounds(points){return {left:Math.min(...points.map(p=>p.x)),top:Math.min(...points.map(p=>p.y)),right:Math.max(...points.map(p=>p.x)),bottom:Math.max(...points.map(p=>p.y))};}
export function floorRenderPolygons(floor){return floor?.renderBounds?.outer?.length?[floor.renderBounds,...(floor.renderBoundsExtra||[])]:[];}
const renderAABBCache=new WeakMap();
export function renderBoundsAABB(polygon){if(!polygon)return null;const cached=renderAABBCache.get(polygon);if(cached&&cached.revision===polygon.geometryRevision&&cached.primary===polygon.renderBounds)return cached.bounds;const points=polygon.outer||floorRenderPolygons(polygon).flatMap(p=>p.outer);let bounds=null;if(points?.length){const b=polygonBounds(points);bounds={...b,width:b.right-b.left,height:b.bottom-b.top};}renderAABBCache.set(polygon,{revision:polygon.geometryRevision,primary:polygon.renderBounds,bounds});return bounds;}
export function floorCameraBounds(state,floorId){
  const renderBounds=renderBoundsAABB(state?.floors?.[floorId]);if(renderBounds)return renderBounds;
  const catalog=Object.values(state?.elementCatalog||{}),elements=catalog.length?catalog:Object.values(state?.elements||{}),points=[];
  for(const element of elements){if(element.floorId!==floorId||!element.transform)continue;const t=element.transform;for(const [x,y]of [[0,0],[t.width,0],[t.width,t.height],[0,t.height]])points.push(worldPoint(t,x,y));}
  for(const token of Object.values(state?.tokens||{})){if(token.floorId!==floorId)continue;const radius=(token.size||0)/2;points.push({x:token.x-radius,y:token.y-radius},{x:token.x+radius,y:token.y+radius});}
  if(!points.length)return null;const bounds=polygonBounds(points);return {...bounds,width:Math.max(1,bounds.right-bounds.left),height:Math.max(1,bounds.bottom-bounds.top)};
}
function rectIntersectsPolygon(left,top,right,bottom,points){
  const axes=[[1,0],[0,1]];for(let i=0;i<points.length;i++){const a=points[i],b=points[(i+1)%points.length];axes.push([-(b.y-a.y),b.x-a.x]);}
  for(const [ax,ay]of axes){let pmin=Infinity,pmax=-Infinity;for(const p of points){const value=p.x*ax+p.y*ay;pmin=Math.min(pmin,value);pmax=Math.max(pmax,value);}const values=[left*ax+top*ay,right*ax+top*ay,right*ax+bottom*ay,left*ax+bottom*ay],rmin=Math.min(...values),rmax=Math.max(...values);if(pmax<rmin||rmax<pmin)return false;}return true;
}

function rectIntersectsSimplePolygon(left,top,right,bottom,points,bounds=polygonBounds(points)){
  if(right<bounds.left||left>bounds.right||bottom<bounds.top||top>bounds.bottom)return false;
  for(const point of points)if(point.x>=left&&point.x<=right&&point.y>=top&&point.y<=bottom)return true;
  const corners=[{x:left,y:top},{x:right,y:top},{x:right,y:bottom},{x:left,y:bottom}];if(corners.some(point=>ringContains(points,point.x,point.y)))return true;
  for(let i=0;i<points.length;i++)for(let j=0;j<corners.length;j++)if(renderBoundsSegmentsIntersect(points[i],points[(i+1)%points.length],corners[j],corners[(j+1)%corners.length]))return true;
  return false;
}

function rectIntersectsArea(left,top,right,bottom,p){if(!rectIntersectsSimplePolygon(left,top,right,bottom,p.outer,p.bounds))return false;const corners=[{x:left,y:top},{x:right,y:top},{x:right,y:bottom},{x:left,y:bottom}];for(const hole of p.holes||[]){if(!corners.every(c=>ringContains(hole,c.x,c.y)===1))continue;let crossing=false;for(let i=0;i<hole.length&&!crossing;i++)for(let j=0;j<4;j++)if(renderBoundsSegmentsIntersect(hole[i],hole[(i+1)%hole.length],corners[j],corners[(j+1)%4])){crossing=true;break;}if(!crossing)return false;}return true;}

export class FloorRenderBoundsResourceCache{
  constructor(limit=8192,elementLimit=512){this.limit=limit;this.elementLimit=elementLimit;this.sceneId='';this.revisions=new Map();this.floors=new Map();this.elements=new Map();this.classifications=new Map();this.hits=0;this.misses=0;}
  clear(){this.sceneId='';this.revisions.clear();this.floors.clear();this.elements.clear();this.classifications.clear();}
  invalidateFloor(floorId){this.revisions.delete(floorId);this.floors.delete(floorId);for(const [key,value]of this.elements)if(value.floorId===floorId)this.elements.delete(key);for(const [key,value]of this.classifications)if(value.floorId===floorId)this.classifications.delete(key);}
  syncState(state){
    const sceneId=state?.scene?.id||'';if(sceneId!==this.sceneId){this.clear();this.sceneId=sceneId;}const floors=state?.floors||{},live=new Set(Object.keys(floors));
    for(const floorId of this.revisions.keys())if(!live.has(floorId))this.invalidateFloor(floorId);for(const floor of Object.values(floors))this.sync(state,floor);
  }
  sync(state,floor){
    const sceneId=state?.scene?.id||'';if(sceneId!==this.sceneId){this.clear();this.sceneId=sceneId;}
    const previous=this.revisions.get(floor.id),revision=floor.geometryRevision;if(previous===revision)return;if(previous!==undefined)this.invalidateFloor(floor.id);this.revisions.set(floor.id,revision);
  }
  floorBounds(state,floor){
    this.sync(state,floor);let cached=this.floors.get(floor.id);if(cached)return cached;const polygons=floorRenderPolygons(floor);cached={polygons};this.floors.set(floor.id,cached);return cached;
  }
  localBounds(state,floor,element){
    this.sync(state,floor);const t=element.transform,signature=`${floor.geometryRevision}:${t.x}:${t.y}:${t.width}:${t.height}:${t.rotation}`,key=`${floor.id}:${element.id}`,cached=this.elements.get(key);if(cached?.signature===signature){this.elements.delete(key);this.elements.set(key,cached);return cached;}
    const polygons=floorRenderPolygons(floor).map(p=>{const outer=p.outer.map(point=>inversePoint(t,point.x,point.y));return {outer,holes:(p.holes||[]).map(r=>r.map(point=>inversePoint(t,point.x,point.y))),bounds:polygonBounds(outer)};}),entry={floorId:floor.id,signature,polygons};this.elements.delete(key);this.elements.set(key,entry);while(this.elements.size>this.elementLimit)this.elements.delete(this.elements.keys().next().value);return entry;
  }
  intersectsRect(state,floor,element,rectKey,left,top,right,bottom){
    if(!floor?.renderBounds)return true;const local=this.localBounds(state,floor,element),key=`${floor.id}:${element.id}:${local.signature}:${rectKey}`,cached=this.classifications.get(key);if(cached){this.hits++;this.classifications.delete(key);this.classifications.set(key,cached);return cached.result;}
    this.misses++;const result=local.polygons.some(p=>rectIntersectsArea(left,top,right,bottom,p));this.classifications.set(key,{floorId:floor.id,result});while(this.classifications.size>this.limit)this.classifications.delete(this.classifications.keys().next().value);return result;
  }
  intersectsCircle(state,floor,x,y,radius){
    if(!floor?.renderBounds)return true;const geometry=this.floorBounds(state,floor);for(const p of geometry.polygons){if(pointInWalkablePolygon(p,x,y))return true;for(const ring of [p.outer,...(p.holes||[])])for(let i=0;i<ring.length;i++)if(renderBoundsEdgeDistance({x,y},ring[i],ring[(i+1)%ring.length])<=radius)return true;}return false;
  }
}

// Hybrid players retain a larger region and request its replacement before
// reaching the edge. Bound both axes by the protocol's existing span limit.
export function scenePrefetchRegion(view,maxSpan,hybrid=false){
  const width=view.right-view.left,height=view.bottom-view.top,cx=(view.left+view.right)/2,cy=(view.top+view.bottom)/2,factor=hybrid?3:2;
  const w=Math.min(maxSpan,width*factor),h=Math.min(maxSpan,height*factor);
  return {left:cx-w/2,top:cy-h/2,right:cx+w/2,bottom:cy+h/2};
}
export function scenePrefetchGuard(view,maxSpan){
  const w=view.right-view.left,h=view.bottom-view.top;
  // When the span is capped, never require more guard than a freshly
  // centered region can satisfy. Avoid an endless request loop at low zoom.
  const x=Math.max(0,Math.min(w*.35,(maxSpan-w)*.25)),y=Math.max(0,Math.min(h*.35,(maxSpan-h)*.25));
  return {left:view.left-x,top:view.top-y,right:view.right+x,bottom:view.bottom+y};
}
export function elementIntersectsView(element,view){const t=element?.transform;if(!t||!view)return false;return rectIntersectsPolygon(0,0,t.width,t.height,viewportPolygon(t,view));}

const tilePresenceCache=new WeakMap();
export function tileAvailable(asset,z,x,y,nx){
  if(!asset?.tilePresence)return true;let levels=tilePresenceCache.get(asset);if(!levels){levels=asset.tilePresence.split('.').map(encoded=>{const raw=atob(encoded),bytes=new Uint8Array(raw.length);for(let i=0;i<raw.length;i++)bytes[i]=raw.charCodeAt(i);return bytes;});tilePresenceCache.set(asset,levels);}const index=y*nx+x,bytes=levels[z];return !!bytes&&(bytes[index>>3]&(1<<(index&7)))!==0;
}

export function tiledFallbackCandidates(asset,z,x,y){
  const unit=512*2**z,left=x*unit,top=y*unit,right=Math.min(asset.width,left+unit),bottom=Math.min(asset.height,top+unit),out=[];
  for(let fallbackZ=z+1;fallbackZ<asset.levels;fallbackZ++){
    const scale=2**fallbackZ,levelWidth=Math.ceil(asset.width/scale),levelHeight=Math.ceil(asset.height/scale),fallbackX=Math.floor(left/(512*scale)),fallbackY=Math.floor(top/(512*scale)),nx=Math.ceil(levelWidth/512);
    if(!tileAvailable(asset,fallbackZ,fallbackX,fallbackY,nx))continue;
    const nativeWidth=Math.min(512,levelWidth-fallbackX*512),nativeHeight=Math.min(512,levelHeight-fallbackY*512);
    out.push({path:`${asset.id}/${fallbackZ}_${fallbackX}_${fallbackY}.png`,nativeWidth,nativeHeight,cropX:left/scale-fallbackX*512,cropY:top/scale-fallbackY*512,cropWidth:(right-left)/scale,cropHeight:(bottom-top)/scale});
  }
  return out;
}

function drawTiledFallback(ctx,asset,z,x,y,left,top,width,height,peekImage){
  if(!peekImage)return false;
  for(const candidate of tiledFallbackCandidates(asset,z,x,y)){
    const bitmap=peekImage(candidate.path);if(!bitmap)continue;
    const scaleX=bitmap.width/candidate.nativeWidth,scaleY=bitmap.height/candidate.nativeHeight;
    ctx.drawImage(bitmap,candidate.cropX*scaleX,candidate.cropY*scaleY,candidate.cropWidth*scaleX,candidate.cropHeight*scaleY,left,top,width,height);return true;
  }
  return false;
}

function drawTiled(ctx,element,asset,view,camera,dpr,requestImage,peekImage,state,floor,resourceBounds){
  const t=element.transform,polygon=viewportPolygon(t,view),local=polygonBounds(polygon),sx=t.width/asset.width,sy=t.height/asset.height,screenScale=camera.scale*dpr*Math.max(sx,sy);
  const z=Math.max(0,Math.min(asset.levels-1,Math.floor(Math.log2(1/Math.max(screenScale,.000001))))),unit=512*2**z,nx=Math.ceil(asset.width/unit),ny=Math.ceil(asset.height/unit),tileW=unit*sx,tileH=unit*sy;
  const x0=Math.max(0,Math.floor(local.left/tileW)),y0=Math.max(0,Math.floor(local.top/tileH)),x1=Math.min(nx-1,Math.floor(local.right/tileW)),y1=Math.min(ny-1,Math.floor(local.bottom/tileH));
  const visible=new Set();for(let y=y0;y<=y1;y++)for(let x=x0;x<=x1;x++){const left=x*tileW,top=y*tileH,right=Math.min(t.width,left+tileW),bottom=Math.min(t.height,top+tileH),key=`${x}:${y}`;if(!rectIntersectsPolygon(left,top,right,bottom,polygon)||resourceBounds&&!resourceBounds.intersectsRect(state,floor,element,`tile:${z}:${key}`,left,top,right,bottom))continue;visible.add(key);if(!tileAvailable(asset,z,x,y,nx))continue;const bitmap=requestImage(`${asset.id}/${z}_${x}_${y}.png`,Math.max(1,512*screenScale*2**z));if(bitmap)ctx.drawImage(bitmap,left,top,right-left,bottom-top);else drawTiledFallback(ctx,asset,z,x,y,left,top,right-left,bottom-top,peekImage);}
  const prefetch=new Set();for(const key of visible){const [x,y]=key.split(':').map(Number);for(let dy=-1;dy<=1;dy++)for(let dx=-1;dx<=1;dx++){const px=x+dx,py=y+dy,next=`${px}:${py}`;if(px>=0&&py>=0&&px<nx&&py<ny&&!visible.has(next))prefetch.add(next);}}
  for(const key of prefetch){const [x,y]=key.split(':').map(Number),left=x*tileW,top=y*tileH,right=Math.min(t.width,left+tileW),bottom=Math.min(t.height,top+tileH);if(resourceBounds&&!resourceBounds.intersectsRect(state,floor,element,`tile:${z}:${key}`,left,top,right,bottom))continue;if(tileAvailable(asset,z,x,y,nx))requestImage(`${asset.id}/${z}_${x}_${y}.png`,Math.max(1,512*screenScale*2**z),'prefetch');}
}

function drawElement(ctx,element,asset,view,camera,dpr,requestImage,peekImage,state,floor,resourceBounds,drawObjectOutline,publicPrefetch){
  const visible=elementIntersectsView(element,view),t=element.transform;
  const prefetch=publicPrefetch?.remaining>0&&asset&&!element.interaction&&!publicPrefetch.assets.has(element.assetId)&&(asset.renderMode==='tiled'||!visible)&&elementIntersectsView(element,publicPrefetch.view);
  if(!visible&&!prefetch)return;
  if(resourceBounds&&!resourceBounds.intersectsRect(state,floor,element,'element',0,0,t.width,t.height))return;
  if(prefetch&&requestPublicRaster(element,asset,requestImage)){publicPrefetch.assets.add(element.assetId);publicPrefetch.remaining--;}
  if(!visible)return;ctx.save();ctx.translate(t.x+t.width/2,t.y+t.height/2);ctx.rotate(t.rotation*Math.PI/180);ctx.translate(-t.width/2,-t.height/2);
  const hoveredObject=element.interaction&&!element.interaction.disabled&&drawObjectOutline?.(element,asset);
  if(asset?.renderMode==='tiled')drawTiled(ctx,element,asset,view,camera,dpr,requestImage,peekImage,state,floor,resourceBounds);
  else if(asset){const edge=Math.max(t.width,t.height)*camera.scale*dpr,bitmap=requestImage(`${asset.id}/image.png`,edge);if(bitmap)ctx.drawImage(bitmap,0,0,t.width,t.height);else{ctx.fillStyle=paint.raised;ctx.fillRect(0,0,t.width,t.height);}}
  else if(!element.assetId&&element.interaction){
    const scale=camera.scale,mode=state.objectGlow?.mode||'hover',hovered=mode!=='never'&&hoveredObject,always=mode==='always'&&!element.interaction.disabled,glow=state.objectGlow?.color||defaultGlowColor;
    const inset=Math.min(t.width,t.height,4/scale)*.5,w=t.width-2*inset,h=t.height-2*inset;
    ctx.fillStyle=paint.panel;ctx.strokeStyle=hovered||always?glow:paint.muted;ctx.lineWidth=(hovered?3:1.5)/scale;
    if(hovered||always){ctx.strokeStyle=glow+'55';ctx.lineWidth=(hovered?9:5)/scale;ctx.strokeRect(inset,inset,w,h);ctx.strokeStyle=glow;ctx.lineWidth=(hovered?3:1.5)/scale;}
    ctx.fillRect(inset,inset,w,h);ctx.strokeRect(inset,inset,w,h);
    ctx.save();ctx.beginPath();ctx.rect(0,0,t.width,t.height);ctx.clip();ctx.textAlign='center';ctx.textBaseline='middle';ctx.fillStyle=paint.text;ctx.font=`600 ${Math.min(13/scale,t.height*.24,t.width*.23)}px system-ui`;ctx.fillText(element.name||'Объект',t.width/2,t.height/2,Math.max(1,t.width-2*inset));ctx.restore();
  }else{ctx.fillStyle=paint.bad;ctx.fillRect(0,0,t.width,t.height);}ctx.restore();
}

export function requestPublicRaster(element,asset,requestImage){
  if(!asset||!element.visible||element.opacity<=0||element.interaction)return false;
  if(asset.renderMode==='tiled'){
    const z=asset.levels-1;
    if(!Number.isInteger(z)||z<0||Math.ceil(asset.width/(512*2**z))!==1||Math.ceil(asset.height/(512*2**z))!==1||!tileAvailable(asset,z,0,0,1))return false;
    requestImage(`${asset.id}/${z}_0_0.png`,512,'prefetch');return true;
  }
  // Bitmap mode sends the full PNG over HTTP even at a reduced decode size.
  // Avoid speculative requests for large bitmaps.
  if(!(asset.width>0&&asset.height>0)||asset.width*asset.height>512*512)return false;
  requestImage(`${asset.id}/image.png`,256,'prefetch');return true;
}
function drawVisualLayer({ctx,state,elementTransforms,layer,floor,floorAlpha,view,camera,dpr,requestImage,peekImage,renderIndex,resourceBounds,drawObjectOutline,publicPrefetch,elementRevealAlpha,fog}){
  if(!layer.visible||layer.opacity<=0)return;const elements=renderIndex?renderIndex.forLayer(state,layer.id):Object.values(state.elements||{}).filter(element=>element.layerId===layer.id).sort((a,b)=>a.zOrder-b.zOrder||a.id.localeCompare(b.id));
  for(const entry of elements){const element=previewElement(renderIndex?state.elements?.[entry]:entry,elementTransforms);if(!element||element.floorId!==layer.floorId||!element.visible||element.opacity<=0)continue;const asset=state.assets?.[element.assetId];
    if(fog&&element.interaction){ctx.save();fog.clipLive(ctx);}
    ctx.globalAlpha=floorAlpha*layer.opacity*element.opacity*(elementRevealAlpha?.(element.id)??1);drawElement(ctx,element,asset,view,camera,dpr,requestImage,peekImage,state,floor,resourceBounds,drawObjectOutline,publicPrefetch);
    if(fog&&element.interaction)ctx.restore();
  }
}

function drawSelection(ctx,element,camera,showRotation){
  if(!element)return;const t=element.transform,size=7/camera.scale,points=[[0,0],[t.width/2,0],[t.width,0],[t.width,t.height/2],[t.width,t.height],[t.width/2,t.height],[0,t.height],[0,t.height/2]];
  ctx.save();ctx.globalAlpha=1;ctx.translate(t.x+t.width/2,t.y+t.height/2);ctx.rotate(t.rotation*Math.PI/180);ctx.translate(-t.width/2,-t.height/2);ctx.strokeStyle=paint.accent;ctx.lineWidth=2/camera.scale;ctx.strokeRect(0,0,t.width,t.height);if(showRotation){ctx.beginPath();ctx.moveTo(t.width/2,0);ctx.lineTo(t.width/2,-28/camera.scale);ctx.stroke();}ctx.fillStyle=paint.accent;const handles=showRotation?[...points,[t.width/2,-28/camera.scale]]:points;for(const [x,y]of handles)ctx.fillRect(x-size/2,y-size/2,size,size);ctx.restore();
}


function pointOnSegment(a,b,x,y){const cross=(b.x-a.x)*(y-a.y)-(b.y-a.y)*(x-a.x);if(Math.abs(cross)>1e-7)return false;return x>=Math.min(a.x,b.x)-1e-7&&x<=Math.max(a.x,b.x)+1e-7&&y>=Math.min(a.y,b.y)-1e-7&&y<=Math.max(a.y,b.y)+1e-7;}
function ringContains(ring,x,y){let inside=false;for(let i=0,j=ring.length-1;i<ring.length;j=i++){const a=ring[j],b=ring[i];if(pointOnSegment(a,b,x,y))return 2;if((a.y>y)!==(b.y>y)&&x<(b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x)inside=!inside;}return inside?1:0;}
export function pointInRenderBounds(state,floorId,x,y){const floor=state?.floors?.[floorId];return !floor?.renderBounds||floorRenderPolygons(floor).some(p=>pointInWalkablePolygon(p,x,y));}
export function pointInWalkablePolygon(polygon,x,y,includeBoundary=true){const outer=ringContains(polygon?.outer||[],x,y);if(!outer)return false;if(outer===2)return includeBoundary;for(const hole of polygon.holes||[]){const hit=ringContains(hole,x,y);if(hit===1)return false;if(hit===2)return includeBoundary;}return true;}
export function pointInPlayableArea(state,floorId,x,y){
  const floor=state?.floors?.[floorId];
  if(!floor||!pointInRenderBounds(state,floorId,x,y))return false;
  const exclude=floor.walkableMode==='exclude';
  if(!exclude&&floor.walkableMode!=='restricted')return true;
  for(const component of floor.walkableComponents||[])if(pointInWalkablePolygon(component.polygon,x,y,!exclude))return !exclude;
  return exclude;
}
export function walkableComponentAt(state,floorId,x,y){const components=[...(state?.floors?.[floorId]?.walkableComponents||[])].sort((a,b)=>a.id.localeCompare(b.id));for(let i=components.length-1;i>=0;i--)if(pointInWalkablePolygon(components[i].polygon,x,y))return components[i];return null;}

function renderBoundsSegmentsIntersect(a,b,c,d){
  const cross=(p,q,r)=>(q.x-p.x)*(r.y-p.y)-(q.y-p.y)*(r.x-p.x),on=(p,q,r)=>Math.abs(cross(p,q,r))<=1e-7&&q.x>=Math.min(p.x,r.x)-1e-7&&q.x<=Math.max(p.x,r.x)+1e-7&&q.y>=Math.min(p.y,r.y)-1e-7&&q.y<=Math.max(p.y,r.y)+1e-7,o1=cross(a,b,c),o2=cross(a,b,d),o3=cross(c,d,a),o4=cross(c,d,b);
  return on(a,c,b)||on(a,d,b)||on(c,a,d)||on(c,b,d)||((o1<0)!==(o2<0))&&((o3<0)!==(o4<0));
}

// A single screen-sized overlay for the active floor. Blur only the edge
// colour, never scene pixels. Keep the opaque exterior independent of blur.
export class RenderBoundaryFeather{
  clear(){this.mask=null;this.path=null;}
  draw(ctx,path,width,camera,viewport,background){
    if(!path||!width){this.clear();return;}
    const {x,y,scale}=camera,w=viewport.w/scale,h=viewport.h/scale;
    // At most 48 samples across the gradient and 1536 along the longest side.
    const density=Math.min(scale,48/width,1536/Math.max(w,h));
    const pad=48,margin=pad/density;
    if(!this.mask||this.path!==path||this.width!==width||this.background!==background||
       this.density!==density||x<this.left||y<this.top||x+w>this.right||y+h>this.bottom){
      const mask=this.mask??=document.createElement('canvas');
      const mw=Math.ceil(w*density)+2*pad,mh=Math.ceil(h*density)+2*pad;
      if(mask.width!==mw)mask.width=mw;
      if(mask.height!==mh)mask.height=mh;
      const g=mask.getContext('2d');
      g.clearRect(0,0,mw,mh);
      g.save();
      g.setTransform(density,0,0,density,pad-x*density,pad-y*density);
      g.fillStyle=g.strokeStyle=background;
      g.lineJoin='round';
      const outside=new Path2D(path);
      outside.rect(x-margin,y-margin,mw/density,mh/density);
      g.fill(outside,'evenodd');
      // The centre of the transition is half the requested distance inside.
      if('filter' in g){
        g.filter='blur('+width*density/6+'px)';
        g.lineWidth=width;
        g.stroke(path);
        g.filter='none';
      }else{
        const steps=Math.max(1,Math.ceil(width*density));
        for(let i=steps;i>0;i--){
          g.globalAlpha=1/i;
          g.lineWidth=2*width*i/steps;
          g.stroke(path);
        }
      }
      g.lineWidth=2/density;
      g.stroke(path);
      g.restore();
      Object.assign(this,{path,width,background,density,left:x-margin/2,top:y-margin/2,
        right:x+w+margin/2,bottom:y+h+margin/2});
    }
    ctx.save();
    ctx.globalAlpha=1;
    ctx.imageSmoothingEnabled=true;
    ctx.drawImage(this.mask,this.left-margin/2,this.top-margin/2,this.mask.width/density,this.mask.height/density);
    ctx.restore();
  }
}

export class FloorRenderBoundsPathCache{
  constructor(){this.sceneId='';this.entries=new Map();this.builds=0;}
  clear(){this.sceneId='';this.entries.clear();}
  syncState(state){const sceneId=state?.scene?.id||'';if(sceneId!==this.sceneId){this.clear();this.sceneId=sceneId;}const floors=state?.floors||{};for(const [floorId,entry]of this.entries){const floor=floors[floorId];if(!floor?.renderBounds||entry.revision!==floor.geometryRevision)this.entries.delete(floorId);}}
  path(state,floor){
    const sceneId=state?.scene?.id||'';if(sceneId!==this.sceneId){this.sceneId=sceneId;this.entries.clear();}
    if(!floor?.renderBounds){this.entries.delete(floor?.id);return null;}const cached=this.entries.get(floor.id);if(cached?.revision===floor.geometryRevision)return cached.path;
    const path=new Path2D();for(const polygon of floorRenderPolygons(floor))traceWalkablePolygon(path,polygon);this.entries.set(floor.id,{revision:floor.geometryRevision,path});this.builds++;return path;
  }
}

export function abortUnwantedImageLoads(pending,wanted){let aborted=0;for(const [key,controller]of pending)if(!wanted.has(key)&&!controller.signal.aborted){controller.abort();aborted++;}return aborted;}
const defaultRenderBoundsPaths=new FloorRenderBoundsPathCache();
export function clipFloorRenderBounds(ctx,state,floor,paths=defaultRenderBoundsPaths){const path=paths.path(state,floor);if(!path)return false;ctx.clip(path,'evenodd');return true;}
function validRenderBoundsBasics(polygon){
  const ring=polygon?.outer;if(!Array.isArray(ring)||ring.length<3||ring.length>10000||(polygon.holes?.length||0))return false;
  for(const point of ring)if(!Number.isFinite(point?.x)||!Number.isFinite(point?.y)||Math.abs(point.x)>1000000||Math.abs(point.y)>1000000)return false;
  let area=0;for(let i=0;i<ring.length;i++){const next=ring[(i+1)%ring.length];if(Math.hypot(ring[i].x-next.x,ring[i].y-next.y)<.0005)return false;area+=ring[i].x*next.y-next.x*ring[i].y;}
  return Math.abs(area)>=.000001;
}
export function validRenderBounds(polygon){
  if(!validRenderBoundsBasics(polygon))return false;const ring=polygon.outer;
  for(let i=0;i<ring.length;i++)for(let j=i+1;j<ring.length;j++){if(j===i+1||i===0&&j===ring.length-1)continue;if(renderBoundsSegmentsIntersect(ring[i],ring[(i+1)%ring.length],ring[j],ring[(j+1)%ring.length]))return false;}
  return true;
}
export function validRenderBoundsChange(polygon,changedEdges=[]){
  if(!validRenderBoundsBasics(polygon))return false;const ring=polygon.outer,n=ring.length,edges=[...new Set(changedEdges.map(index=>(index%n+n)%n))];
  for(const i of edges)for(let j=0;j<n;j++){if(j===i||j===(i+1)%n||(j+1)%n===i)continue;if(renderBoundsSegmentsIntersect(ring[i],ring[(i+1)%n],ring[j],ring[(j+1)%n]))return false;}
  return true;
}
function renderBoundsEdgeDistance(point,a,b){const dx=b.x-a.x,dy=b.y-a.y,length=dx*dx+dy*dy;if(!length)return Math.hypot(point.x-a.x,point.y-a.y);const t=Math.max(0,Math.min(1,((point.x-a.x)*dx+(point.y-a.y)*dy)/length)),x=a.x+t*dx,y=a.y+t*dy;return Math.hypot(point.x-x,point.y-y);}
export function renderBoundsHit(polygon,x,y,scale){
  const ring=polygon?.outer||[],radius=14/scale;for(let i=0;i<ring.length;i++)if(Math.hypot(x-ring[i].x,y-ring[i].y)<=radius)return {part:'vertex',index:i};
  for(let i=0;i<ring.length;i++)if(renderBoundsEdgeDistance({x,y},ring[i],ring[(i+1)%ring.length])<=radius)return {part:'edge',index:i};
  return ringContains(ring,x,y)?{part:'polygon',index:-1}:null;
}

function traceWalkablePolygon(ctx,polygon,dx=0,dy=0){for(const ring of [polygon.outer,...(polygon.holes||[])]){if(!ring.length)continue;ctx.moveTo(ring[0].x+dx,ring[0].y+dy);for(let i=1;i<ring.length;i++)ctx.lineTo(ring[i].x+dx,ring[i].y+dy);ctx.closePath();}}
function drawWalkablePolygon(ctx,polygon,camera,{dx=0,dy=0,selected=false,preview=false,subtract=false}={}){ctx.save();ctx.beginPath();traceWalkablePolygon(ctx,polygon,dx,dy);ctx.fillStyle=subtract?paint.bad+'24':preview?paint.accent+'24':paint.ok+'14';ctx.strokeStyle=subtract?paint.bad:selected?paint.accent:paint.ok+'cc';ctx.lineWidth=(selected?3:2)/camera.scale;ctx.setLineDash(preview?[8/camera.scale,5/camera.scale]:[]);ctx.fill('evenodd');ctx.stroke();ctx.restore();}
export function drawWalkableEditor(ctx,state,floorId,camera,{drag=null,selectedId=''}={}){
  const floor=state?.floors?.[floorId];if(!floor)return;const components=floor.walkableComponents||[],moving=drag?.type==='walkableComponent'&&drag.floorId===floorId?drag:null;
  for(const component of components){if(moving?.componentId===component.id)continue;drawWalkablePolygon(ctx,component.polygon,camera,{selected:component.id===selectedId});}
  if(moving){const component=components.find(item=>item.id===moving.componentId);if(component)drawWalkablePolygon(ctx,component.polygon,camera,{dx:moving.dx,dy:moving.dy,selected:true,preview:true});}
  if(drag?.type==='walkableRect'&&drag.floorId===floorId){const left=Math.min(drag.start.x,drag.current.x),top=Math.min(drag.start.y,drag.current.y),right=Math.max(drag.start.x,drag.current.x),bottom=Math.max(drag.start.y,drag.current.y);if(right>left&&bottom>top)drawWalkablePolygon(ctx,{outer:[{x:left,y:top},{x:right,y:top},{x:right,y:bottom},{x:left,y:bottom}],holes:[]},camera,{preview:true,subtract:drag.operation==='subtractWalkableRect'});}
}

export class FloorWalkableOverlayPathCache{
  constructor(){this.sceneId='';this.entries=new Map();this.builds=0;}
  clear(){this.sceneId='';this.entries.clear();}
  path(state,floor){
    const sceneId=state?.scene?.id||'';if(sceneId!==this.sceneId){this.clear();this.sceneId=sceneId;}
    const exclude=floor?.walkableMode==='exclude';
    if(exclude?!floor.walkableComponents?.length:!floor?.renderBounds){this.entries.delete(floor?.id);return null;}
    const cached=this.entries.get(floor.id);if(cached?.revision===floor.geometryRevision)return cached;
    const path=new Path2D(),bounds=floor.renderBounds?new Path2D():null;
    for(const polygon of floorRenderPolygons(floor)){
      if(!exclude)traceWalkablePolygon(path,polygon);
      traceWalkablePolygon(bounds,polygon);
    }
    for(const component of floor.walkableComponents||[])traceWalkablePolygon(path,component.polygon);
    const entry={revision:floor.geometryRevision,path,bounds};this.entries.set(floor.id,entry);this.builds++;return entry;
  }
}
const defaultWalkableOverlayPaths=new FloorWalkableOverlayPathCache();
export function drawPlayerWalkableOverlay(ctx,state,floorId,camera,paths=defaultWalkableOverlayPaths){
  const floor=state?.floors?.[floorId];
  if(!floor?.showWalkableToPlayers||floor.walkableMode==='unrestricted')return false;
  const entry=paths.path(state,floor);if(!entry)return false;
  ctx.save();if(entry.bounds)ctx.clip(entry.bounds,'evenodd');
  ctx.fillStyle=paint.bad+'18';ctx.strokeStyle=paint.bad+'88';ctx.lineWidth=1.5/camera.scale;ctx.fill(entry.path,'evenodd');ctx.stroke(entry.path);ctx.restore();return true;
}

function traceRenderBounds(ctx,points,close=true){if(!points?.length)return;ctx.moveTo(points[0].x,points[0].y);for(let i=1;i<points.length;i++)ctx.lineTo(points[i].x,points[i].y);if(close)ctx.closePath();}
export function drawRenderBoundsEditor(ctx,state,floorId,camera,{tool='',draft=null,drag=null,selectedVertex=-1}={}){
  const authoritative=state?.floors?.[floorId]?.renderBounds,rectangle=drag?.type==='renderBoundsRect'&&drag.floorId===floorId?{outer:[drag.start,{x:drag.current.x,y:drag.start.y},drag.current,{x:drag.start.x,y:drag.current.y}],holes:[]}:null,edit=drag?.type==='renderBoundsEdit'&&drag.floorId===floorId?drag.preview:null,polygonDraft=draft?.floorId===floorId?{outer:draft.points,holes:[]}:null,preview=rectangle||edit||polygonDraft||authoritative;
  if(!preview)return;const incomplete=polygonDraft&&polygonDraft.outer.length<3,invalid=!incomplete&&(rectangle?!validRenderBounds(preview):edit?!!drag.invalid:polygonDraft?!!draft.invalid:false);
  ctx.save();ctx.beginPath();traceRenderBounds(ctx,preview.outer,!incomplete);if(polygonDraft&&draft.cursor&&draft.points.length){ctx.moveTo(draft.points.at(-1).x,draft.points.at(-1).y);ctx.lineTo(draft.cursor.x,draft.cursor.y);if(draft.points.length>1)ctx.lineTo(draft.points[0].x,draft.points[0].y);}ctx.fillStyle=invalid?paint.bad+'28':paint.warning+'1f';ctx.strokeStyle=invalid?paint.bad:paint.warning;ctx.lineWidth=2/camera.scale;ctx.setLineDash((rectangle||edit||polygonDraft)?[8/camera.scale,5/camera.scale]:[]);if(!incomplete)ctx.fill('evenodd');ctx.stroke();ctx.setLineDash([]);if(tool&&preview.outer.length){const radius=4.5/camera.scale;for(let i=0;i<preview.outer.length;i++){const point=preview.outer[i];ctx.fillStyle=invalid?paint.bad:i===selectedVertex?paint.warning:paint.warning;ctx.beginPath();ctx.arc(point.x,point.y,radius,0,Math.PI*2);ctx.fill();}if(tool==='edit'){ctx.strokeStyle=paint.warning+'aa';ctx.lineWidth=1.5/camera.scale;const size=5/camera.scale;for(let i=0;i<preview.outer.length;i++){const a=preview.outer[i],b=preview.outer[(i+1)%preview.outer.length],x=(a.x+b.x)/2,y=(a.y+b.y)/2;ctx.strokeRect(x-size/2,y-size/2,size,size);}}}ctx.restore();
}

export function drawSceneStack({ctx,state,elementTransforms,currentFloorId,view,camera,dpr,requestImage,peekImage,selectedElement,editor,drawTokenLayer,renderIndex,renderBoundsPaths,resourceBounds,clipRenderBounds=!editor,showRotationHandle=true,drawObjectOutline,publicPrefetchView=null,elementRevealAlpha,fog=null}){
  const publicPrefetch=!editor&&publicPrefetchView?{view:publicPrefetchView,remaining:32,assets:new Set()}:null;
  for(const {floor,alpha}of compositeFloors(state,currentFloorId)){
    if(alpha<=0)continue;const clipped=clipRenderBounds&&floor.renderBounds;if(clipped){ctx.save();clipFloorRenderBounds(ctx,state,floor,renderBoundsPaths);}
    if(fog&&floor.id!==currentFloorId){ctx.save();fog.clipFloor(ctx,floor.id,view);}
    for(const layer of orderedLayers(state,floor.id)){
      if(layer.kind==='visual')drawVisualLayer({ctx,state,elementTransforms,layer,floor,floorAlpha:alpha,view,camera,dpr,requestImage,peekImage,renderIndex,resourceBounds:clipped?resourceBounds:null,drawObjectOutline,publicPrefetch,elementRevealAlpha,fog});
      else if(layer.kind==='tokens'){
       if(fog){ctx.save();fog.clipLive(ctx);}
       drawTokenLayer(floor.id,alpha);
       if(fog)ctx.restore();
      }
    }
    if(fog&&floor.id!==currentFloorId)ctx.restore();
    if(clipped)ctx.restore();
  }
  ctx.globalAlpha=1;if(editor){const selected=previewElement(state.elements?.[selectedElement],elementTransforms);if(selected?.floorId===currentFloorId)drawSelection(ctx,selected,camera,showRotationHandle);}
}

export function transitionTransform(endpoint){
  return {x:endpoint.position.x-endpoint.width/2,y:endpoint.position.y-endpoint.height/2,width:endpoint.width,height:endpoint.height,rotation:endpoint.rotation||0};
}
export function transitionShape(endpoint,shape){
  if(shape==='rect'){
    const size=Math.max(8,Math.min(1e6,endpoint.shape==='rect'?Math.max(endpoint.width,endpoint.height):(endpoint.radius||48)*2));
    return {...endpoint,shape,width:size,height:size,rotation:endpoint.shape==='rect'?endpoint.rotation||0:0};
  }
  const {width,height,rotation,...rest}=endpoint;
  return {...rest,shape:'circle',radius:Math.max(8,Math.min(1e6,endpoint.shape==='rect'?Math.max(width,height)/2:endpoint.radius||48))};
}
export function transitionContains(endpoint,x,y){
  if(!endpoint)return false;
  if(endpoint.shape==='rect'){const t=transitionTransform(endpoint),p=inversePoint(t,x,y);return p.x>=-1e-7&&p.y>=-1e-7&&p.x<=t.width+1e-7&&p.y<=t.height+1e-7;}
  return Math.hypot(x-endpoint.position.x,y-endpoint.position.y)<=endpoint.radius;
}
export function transformTransitionEndpoint(start,part,origin,point){
  const dx=point.x-origin.x,dy=point.y-origin.y;
  if(part==='center')return {...start,position:{x:start.position.x+dx,y:start.position.y+dy}};
  if(part==='radius')return {...start,radius:Math.max(8,Math.min(1e6,Math.hypot(point.x-start.position.x,point.y-start.position.y)))};
  if(part==='diagonal'){
    // At placement the press anchors one corner. Crossing either axis flips the opposite corner.
    const width=Math.min(1e6,Math.max(8,Math.abs(dx))),height=Math.min(1e6,Math.max(8,Math.abs(dy)));
    const position={x:origin.x+(dx<0?-width:width)/2,y:origin.y+(dy<0?-height:height)/2};
    return {...start,position,width,height};
  }
  const t=transformedFromDrag({...transitionTransform(start),pointerX:origin.x,pointerY:origin.y},part,dx,dy,true);
  return {...start,position:{x:t.x+t.width/2,y:t.y+t.height/2},width:Math.min(1e6,t.width),height:Math.min(1e6,t.height),rotation:t.rotation};
}

export function transitionHit(state,currentFloorId,x,y,scale,selectedId='',selectedKey=''){
  const transitions=Object.values(state?.transitions||{}),handleRadius=10/scale;
  const selected=state?.transitions?.[selectedId],keys=selectedKey==='endpointB'?['endpointB','endpointA']:['endpointA','endpointB'];
  // Selected handles must win over either endpoint's interior, even when zones overlap.
  if(selected){for(const key of keys){
    if(selectedKey&&key!==selectedKey)continue;
    const endpoint=selected[key];if(endpoint.floorId!==currentFloorId)continue;
    if(endpoint.shape==='rect'){const part=elementHandleAt({transform:transitionTransform(endpoint)},x,y,scale);if(part)return {transition:selected,key,part};}
    else if(Math.hypot(x-endpoint.position.x-endpoint.radius,y-endpoint.position.y)<=handleRadius)return {transition:selected,key,part:'radius'};
  }}
  // The faded partner on another floor is a navigation target only at its dot.
  // An overlapping zone must not swallow a click on the other endpoint.
  if(selected&&selectedKey&&selected[selectedKey]?.floorId===currentFloorId){
    const key=keys[1],partner=selected[key],current=selected[selectedKey].position;
    const distance=Math.hypot(x-partner.position.x,y-partner.position.y);
    if(distance<=handleRadius&&distance<Math.hypot(x-current.x,y-current.y)){
      return {transition:selected,key,part:partner.floorId===currentFloorId?'center':'navigate'};
    }
  }
  const ordered=selected?[selected,...transitions.filter(t=>t.id!==selectedId)]:transitions;
  for(const transition of ordered){for(const key of keys){
    const endpoint=transition[key];if(endpoint.floorId!==currentFloorId)continue;
    if(Math.hypot(x-endpoint.position.x,y-endpoint.position.y)<=handleRadius||transitionContains(endpoint,x,y))return {transition,key,part:'center'};
  }}
  return null;
}

function drawTransitionEndpoint(ctx,endpoint,label,camera,selected,ghost=false,name=''){
  const line=2/camera.scale,handle=6/camera.scale;ctx.save();ctx.globalAlpha=ghost ? .55 : 1;ctx.strokeStyle=selected?paint.accent:paint.muted;ctx.fillStyle=selected?paint.accent+'20':paint.muted+'12';ctx.lineWidth=line;ctx.setLineDash(selected?[]:[7/camera.scale,6/camera.scale]);ctx.beginPath();if(endpoint.shape==='rect'){const t=transitionTransform(endpoint);ctx.save();ctx.translate(endpoint.position.x,endpoint.position.y);ctx.rotate(t.rotation*Math.PI/180);ctx.rect(-t.width/2,-t.height/2,t.width,t.height);ctx.restore();}else ctx.arc(endpoint.position.x,endpoint.position.y,endpoint.radius,0,Math.PI*2);ctx.fill();ctx.stroke();ctx.setLineDash([]);ctx.fillStyle=selected?paint.accent:paint.muted;ctx.beginPath();ctx.arc(endpoint.position.x,endpoint.position.y,handle,0,Math.PI*2);ctx.fill();ctx.font=`${12/camera.scale}px system-ui`;ctx.textAlign='center';ctx.textBaseline='middle';ctx.fillText(label,endpoint.position.x,endpoint.position.y-handle*2.3);if(selected&&endpoint.shape!=='rect'){ctx.beginPath();ctx.arc(endpoint.position.x+endpoint.radius,endpoint.position.y,handle,0,Math.PI*2);ctx.fill();}ctx.restore();if(selected&&endpoint.shape==='rect')drawSelection(ctx,{transform:transitionTransform(endpoint)},camera,true);
  if(name){const fontSize=12/camera.scale,padX=6/camera.scale,padY=3/camera.scale,y=endpoint.position.y+18/camera.scale;ctx.save();ctx.font=`600 ${fontSize}px system-ui`;ctx.textAlign='center';ctx.textBaseline='middle';const width=ctx.measureText(name).width+padX*2,height=fontSize+padY*2;ctx.fillStyle=paint.panel+'e6';ctx.strokeStyle=selected?paint.accent:paint.border;ctx.lineWidth=1/camera.scale;ctx.beginPath();ctx.roundRect(endpoint.position.x-width/2,y-height/2,width,height,4/camera.scale);ctx.fill();ctx.stroke();ctx.fillStyle=selected?paint.text:paint.muted;ctx.fillText(name,endpoint.position.x,y);ctx.restore();}
}

export function drawTransitionOverlay(ctx,state,currentFloorId,camera,{selectedId='',selectedKey='',draft=null,cursor=null,drag=null}={}){
  const transitions=Object.values(state?.transitions||{});ctx.save();ctx.globalAlpha=1;
  for(const transition of transitions){
    const preview=drag?.id===transition.id?drag.preview:null;
    const selected=transition.id===selectedId,a=preview&&drag.key==='endpointA'&&preview.floorId===transition.endpointA.floorId?preview:transition.endpointA,b=preview&&drag.key==='endpointB'&&preview.floorId===transition.endpointB.floorId?preview:transition.endpointB;
    if(selected&&(a.floorId===currentFloorId||b.floorId===currentFloorId)){ctx.save();ctx.strokeStyle=paint.accent;ctx.fillStyle=paint.text;ctx.lineWidth=1.5/camera.scale;ctx.setLineDash([7/camera.scale,6/camera.scale]);ctx.beginPath();ctx.moveTo(a.position.x,a.position.y);ctx.lineTo(b.position.x,b.position.y);ctx.stroke();ctx.setLineDash([]);ctx.font=`${15/camera.scale}px system-ui`;ctx.textAlign='center';ctx.textBaseline='middle';const mark=transition.direction==='AToB'?'→':transition.direction==='BToA'?'←':'↔';ctx.fillText(mark,(a.position.x+b.position.x)/2,(a.position.y+b.position.y)/2);ctx.restore();}
    const name=transition.showName?(transition.name??''):'';
    if(a.floorId===currentFloorId)drawTransitionEndpoint(ctx,a,a.name||'A',camera,selected&&(!selectedKey||selectedKey==='endpointA'),false,name);else if(selected)drawTransitionEndpoint(ctx,a,a.name||'A',camera,false,true,name);
    if(b.floorId===currentFloorId)drawTransitionEndpoint(ctx,b,b.name||'B',camera,selected&&(!selectedKey||selectedKey==='endpointB'),false,name);else if(selected)drawTransitionEndpoint(ctx,b,b.name||'B',camera,false,true,name);
  }
  if(draft){
    const placing=drag?.type==='transitionPlace'?drag.preview:null;
    const a=draft.phase==='placingA'?placing:draft.endpointA,b=draft.phase==='placingB'?placing:draft.endpointB;
    if(a&&a.floorId===currentFloorId)drawTransitionEndpoint(ctx,a,'A',camera,true);
    const target=b?.position||cursor;
    if(a&&draft.phase==='placingB'&&target){
      ctx.save();ctx.strokeStyle=paint.text;ctx.lineWidth=1.5/camera.scale;ctx.setLineDash([7/camera.scale,6/camera.scale]);
      ctx.beginPath();ctx.moveTo(a.position.x,a.position.y);ctx.lineTo(target.x,target.y);ctx.stroke();ctx.restore();
    }
    if(b&&b.floorId===currentFloorId)drawTransitionEndpoint(ctx,b,'B',camera,true);
  }
  ctx.restore();
}

// Player-visible endpoints are minimal projections: no destination, identifier or radius.
export function drawPlayerTransitionMarkers(ctx,markers,floorId,camera){
  if(!Array.isArray(markers)||camera.scale<.12)return;
  const size=13/camera.scale;
  ctx.save();
  for(const marker of markers){
    if(marker.floorId!==floorId||!marker.position)continue;
    const {x,y}=marker.position;
    ctx.save();ctx.translate(x,y);ctx.lineWidth=2/camera.scale;ctx.fillStyle=paint.panel+'f0';ctx.strokeStyle=paint.accent;
    ctx.beginPath();ctx.roundRect(-size,-size,size*2,size*2,3/camera.scale);ctx.fill();ctx.stroke();
    ctx.beginPath();ctx.moveTo(-size*.53,size*.65);ctx.lineTo(-size*.53,-size*.65);ctx.lineTo(size*.48,-size*.65);ctx.lineTo(size*.48,size*.65);ctx.moveTo(-size*.53,size*.65);ctx.lineTo(size*.48,size*.65);ctx.stroke();
    ctx.beginPath();ctx.arc(size*.22,0,1.6/camera.scale,0,Math.PI*2);ctx.fillStyle=paint.accent;ctx.fill();ctx.restore();
    if(marker.name){const fontSize=12/camera.scale,labelX=x+size+7/camera.scale;ctx.save();ctx.font=`600 ${fontSize}px system-ui`;ctx.textAlign='left';ctx.textBaseline='middle';ctx.lineWidth=3/camera.scale;ctx.strokeStyle=paint.panel;ctx.strokeText(marker.name,labelX,y);ctx.fillStyle=paint.text;ctx.fillText(marker.name,labelX,y);ctx.restore();}
  }
  ctx.restore();
}
