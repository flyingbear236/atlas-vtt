// The server sends complete 64x64 tiles. The wire order is little-endian,
// least significant bit first. A missing payload means a wholly explored tile.
const TILE=64, MAX_TILES=1024, MAX_RECTS=32768;
const tileKey=t=>t.x+','+t.y;

function decodeTile(tile){
 if(!tile.bits)return null;
 const raw=atob(tile.bits);
 if(raw.length!==512)throw new Error('Invalid fog tile');
 const data=new Uint8Array(512);
 for(let i=0;i<512;i++)data[i]=raw.charCodeAt(i);
 return data;
}

function tilePath(tile,step){
 const path=new Path2D(),left=tile.x*TILE,top=tile.y*TILE;
 if(!tile.data){
  path.rect(left*step,top*step,TILE*step,TILE*step);
  return {path,count:1};
 }
 // Merge consecutive equal rows and horizontal runs. Adjacent runs share
 // exact world coordinates and are filled together, including at tile seams.
 const data=tile.data;
 let count=0;
 for(let y=0;y<TILE;){
  const row=y*8;
  let end=y+1;
  while(end<TILE){
   let i=0;
   while(i<8&&data[row+i]===data[end*8+i])i++;
   if(i!==8)break;
   end++;
  }
  for(let x=0;x<TILE;){
   if(!(data[row+(x>>3)]&(1<<(x&7)))){x++;continue;}
   const start=x++;
   while(x<TILE&&(data[row+(x>>3)]&(1<<(x&7))))x++;
   path.rect((left+start)*step,(top+y)*step,(x-start)*step,(end-y)*step);
   count++;
  }
  y=end;
 }
 return {path,count};
}

// On exceptionally fragmented maps keep complete 8x8 patches at overview
// scale. Every surviving rectangle is a subset of the confirmed bits.
function overviewPath(tile,step){
 const path=new Path2D();
 for(let row=0;row<64;row+=8){
  let mask=255;
  for(let y=row;y<row+8;y++){
   for(let x=0;x<8;x++)if(tile.data[y*8+x]!==255)mask&=~(1<<x);
  }
  for(let x=0;x<8;){
   if(!(mask&(1<<x))){x++;continue;}
   const start=x++;
   while(x<8&&(mask&(1<<x)))x++;
   path.rect((tile.x*TILE+start*8)*step,(tile.y*TILE+row)*step,(x-start)*8*step,8*step);
  }
 }
 return path;
}

class FogFloor {
 constructor(){
  this.tiles=new Map();
  this.pending=new Map();
  this.newTiles=0;
  this.path=null;
  this.rects=0;
 }
 releasePaths(){
  this.path=null;
  this.rects=0;
  for(const tile of this.tiles.values())tile.shape=tile.overview=null;
 }
 update(){
  if(!this.pending.size)return false;
  for(const [key,tile] of this.pending){
   const old=this.tiles.get(key);
   if(old?.shape)this.rects-=old.shape.count;
   this.tiles.set(key,tile);
  }
  this.pending.clear();
  this.newTiles=0;
  this.path=null;
  return true;
 }
 visiblePath(step,view){
  const old=this.path;
  if(old&&old.left<=view.left&&old.top<=view.top&&old.right>=view.right&&old.bottom>=view.bottom)return old.path;
  const span=TILE*step;
  const left=view.left-span,top=view.top-span,right=view.right+span,bottom=view.bottom+span;
  let path=new Path2D();
  let count=0;
  for(const tile of this.tiles.values()){
   const x=tile.x*span,y=tile.y*span;
   if(x>right||y>bottom||x+span<left||y+span<top)continue;
   const shape=tile.shape||tilePath(tile,step);
   if(!tile.shape&&this.rects+shape.count<=MAX_RECTS){
    tile.shape=shape;
    this.rects+=shape.count;
   }
   count+=shape.count;
   if(count>MAX_RECTS){
    path=new Path2D();
    for(const entry of this.tiles.values()){
     if(!entry.data){path.rect(entry.x*span,entry.y*span,span,span);continue;}
     entry.overview??=overviewPath(entry,step);
     path.addPath(entry.overview);
    }
    break;
   }
   path.addPath(shape.path);
  }
  this.path={path,left,top,right,bottom};
  return path;
 }
}

export class FogOfWar {
 constructor(){this.revision=0;this.clear();}
 clear(){
  this.key=null;
  this.current=null;
  this.floors=new Map();
  this.trail=[];
  this.trailPoints=0;
  this.prediction=null;
  this.live=null;
  this.clip=null;
  this.clips=null;
  this.authority=null;
  this.last=null;
  this.revision++;
 }
 configure(state){
  const grid=state?.vision?.fog;
  const key=grid?JSON.stringify([state.id,state.scene.id,state.you.id,state.playerPreview,state.previewRevision,state.previewAssetKey,grid.id]):null;
  if(this.key!==key){this.clear();this.key=key;}
  if(!grid)return;
  this.step=grid.step;
  if(this.current!==state.currentFloorId){
   for(const floor of this.floors.values())floor.releasePaths();
   this.trail=[];this.trailPoints=0;this.last=null;this.revision++;
  }
  this.current=state.currentFloorId;
  for(const id of this.floors.keys())if(!state.floors[id])this.floors.delete(id);
  if(!this.floors.has(this.current))this.floors.set(this.current,new FogFloor());
  this.trimFloors();
 }
 // The scene stack has a primary and at most one composited floor. The
 // server resets its version cursor whenever this pair changes.
 trimFloors(other){
  if(this.floors.size<=2)return;
  for(const id of this.floors.keys())if(id!==this.current&&id!==other)this.floors.delete(id);
 }
 accept(msg,state){
  if(!this.key||!Object.hasOwn(state.floors,msg.floorId)||msg.sceneId!==state.scene.id||msg.grid!==state.vision?.fog?.id||
    msg.previewRevision!==state.previewRevision||msg.viewFloor!==this.current)return false;
  let floor=this.floors.get(msg.floorId);
  if(!floor){
   floor=new FogFloor();
   this.floors.set(msg.floorId,floor);
   this.trimFloors(msg.floorId);
  }
  for(const tile of msg.tiles){
   const key=tileKey(tile);
   if(!floor.tiles.has(key)&&!floor.pending.has(key)){
    if(floor.tiles.size+floor.newTiles>=MAX_TILES)continue;
    floor.newTiles++;
   }
   floor.pending.set(key,{x:tile.x,y:tile.y,data:decodeTile(tile)});
  }
  return floor.pending.size>0;
 }
 frame(vision,playing,now,display=vision){
  if(this.live!==display.masks||this.clips!==display.predictionClips){
   this.live=display.masks;
   this.clips=display.predictionClips;
   this.clip=null;
   this.prediction=null;
   if(this.clips&&display.predictionGeometryPublic&&display.predictedPose&&!display.predictedPose.confirmed){
    const i=Object.keys(this.clips)[0];
    this.prediction=new Path2D();
    appendContour(this.prediction,this.live[i]);
   }
  }
  // Never apply the final exploration map ahead of a confirmed maneuver.
  // Keep the recently displayed, confirmed contours during network latency.
  for(const [id,floor] of this.floors){
   if(id===this.current&&playing)continue;
   if(floor.update())this.revision++;
  }
  const masks=vision.predictionClips?null:vision.masks;
  if(this.last!==masks){
   if(this.last){
    for(let i=0;i<this.last.length;i++){
     const polygon=this.last[i];
     if(polygon?.length>=3&&polygon!==masks?.[i]&&polygon.length<=8192){
      while(this.trail.length>=12||this.trailPoints+polygon.length>8192)this.trailPoints-=this.trail.shift().polygon.length;
      this.trail.push({polygon,until:now+600});
      this.trailPoints+=polygon.length;
     }
    }
   }
   this.last=masks;
   this.revision++;
  }
  while(this.trail.length&&this.trail[0].until<=now){this.trailPoints-=this.trail.shift().polygon.length;this.revision++;}
 }
 needsFrame(now){return this.trail.length>0&&this.trail[0].until<=now;}
 clipLive(ctx){
  if(!this.clip){
   this.clip=new Path2D();
   this.authority=this.clips?new Path2D():null;
   for(let i=0;i<(this.live?.length||0);i++){
    appendContour(this.clip,this.live[i]);
    if(this.authority)appendContour(this.authority,i in this.clips?this.clips[i]:this.live[i]);
   }
  }
  ctx.clip(this.clip);
  if(this.authority)ctx.clip(this.authority);
 }
 clipFloor(ctx,id,view){
  if(id===this.current)return;
  ctx.clip(this.floors.get(id)?.visiblePath(this.step,view)??new Path2D());
 }
 paint(ctx,r){
  const floor=this.floors.get(r.floorId);
  if(!floor||r.floorId!==this.current)return;
  const left=r.x-r.padX/r.scale,top=r.y-r.padY/r.scale;
  const explored=floor.visiblePath(this.step,{left,top,right:left+r.w/r.scale,bottom:top+r.h/r.scale});
  let path=explored;
  if(this.trail.length){
   path=new Path2D(path);
   for(const entry of this.trail){
    if(!entry.path){entry.path=new Path2D();appendContour(entry.path,entry.polygon);}
    path.addPath(entry.path);
   }
  }
  ctx.save();
  ctx.setTransform(r.scale,0,0,r.scale,r.padX-r.x*r.scale,r.padY-r.y*r.scale);
  ctx.globalCompositeOperation='destination-out';
  ctx.globalAlpha=.4;
  ctx.fillStyle='#000';
  ctx.fill(path);
  if(this.prediction){
   ctx.clip(explored);
   ctx.globalAlpha=1;
   ctx.fill(this.prediction);
  }
  ctx.restore();
 }
}

function appendContour(path,polygon){
 if(!polygon||polygon.length<3)return;
 path.moveTo(polygon[0].x,polygon[0].y);
 for(let i=1;i<polygon.length;i++)path.lineTo(polygon[i].x,polygon[i].y);
 path.closePath();
}

// Reserve space for the output and three reduced-resolution polish surfaces.
export function fogRasterBudget(width,height,density,lowMemory,auxiliary){
 const pixels=(lowMemory?2:6)*1024*1024;
 const limit=auxiliary?(pixels-3*256*1024)/2:pixels;
 const scale=Math.min(density,4096/width,4096/height,Math.sqrt(limit/(width*height)));
 return {density:scale,limit};
}
