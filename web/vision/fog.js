const TILE=64, MAX_TILES=1024, MAX_SHAPES=32768, MAX_TILE_SHAPES=2048;
const MAX_TILE_DETAIL=8*1024, PREPARE_MS=1;

function fogBytes(encoded,min,max){
 if(typeof encoded!=='string'||encoded.length>4*Math.ceil(max/3))throw new Error('Invalid fog payload');
 const raw=atob(encoded);
 if(raw.length<min||raw.length>max)throw new Error('Invalid fog payload size');
 const bytes=new Uint8Array(raw.length);
 for(let i=0;i<bytes.length;i++)bytes[i]=raw.charCodeAt(i);
 return bytes;
}

function perimeterSides(point){
 const side=point>>8;
 return (1<<side)|((point&255)===0?1<<((side+3)&3):0);
}

function decodeTile(tile){
 const data=tile.bits==null?null:fogBytes(tile.bits,512,512);
 const detail=tile.detail==null?null:fogBytes(tile.detail,2,MAX_TILE_DETAIL);
 if(detail){
  if(!data||detail[0]!==1)throw new Error('Invalid fog detail version');
  let previous=-1;
  for(let offset=1;offset<detail.length;){
   const header=detail[offset]|(detail[offset+1]<<8),index=header&4095,kind=header>>12;
   offset+=2;
   if(index<=previous||kind<1||kind>3||(data[index>>3]&(1<<(index&7))))throw new Error('Invalid fog detail cell');
   previous=index;
   if(kind&1){
    const points=detail[offset]|(detail[offset+1]<<8)|(detail[offset+2]<<16);
    if(offset+3>detail.length||points>=1<<20||(perimeterSides(points&1023)&perimeterSides(points>>10)))throw new Error('Invalid fog chord');
    offset+=3;
   }
   if(kind&2){
    if(offset+8>detail.length)throw new Error('Invalid fog detail mask size');
    let union=0,intersection=255;
    for(let i=0;i<8;i++){union|=detail[offset+i];intersection&=detail[offset+i];}
    if(!union||intersection===255)throw new Error('Invalid fog detail mask');
    offset+=8;
   }
  }
 }
 return {x:tile.x,y:tile.y,data,detail};
}

function sameBytes(a,b){
 return a===b||!!a&&!!b&&a.length===b.length&&a.every((byte,i)=>byte===b[i]);
}

// Shared by the base tile and the local 8x8 masks. Merge equal rows and runs
// into rectangles, with a bound on native Path2D commands.
function appendRuns(path,data,offset,size,left,top,step,budget){
 const stride=size>>3;
 let count=0;
 for(let y=0;y<size;){
  const row=offset+y*stride;
  let end=y+1;
  while(end<size){
   let i=0;
   while(i<stride&&data[row+i]===data[offset+end*stride+i])i++;
   if(i!==stride)break;
   end++;
  }
  for(let x=0;x<size;){
   if(!(data[row+(x>>3)]&(1<<(x&7)))){x++;continue;}
   const start=x++;
   while(x<size&&(data[row+(x>>3)]&(1<<(x&7))))x++;
   if(count===budget)return -1;
   path.rect((left+start)*step,(top+y)*step,(x-start)*step,(end-y)*step);
   count++;
  }
  y=end;
 }
 return count;
}

function perimeterX(point){
 switch(point>>8){
 case 0:return (point&255)/256;
 case 1:return 1;
 case 2:return 1-(point&255)/256;
 default:return 0;
 }
}

function appendChord(path,left,top,step,start,end){
 path.moveTo((left+perimeterX(start))*step,(top+perimeterX((start+768)&1023))*step);
 path.lineTo((left+perimeterX(end))*step,(top+perimeterX((end+768)&1023))*step);
 if(start<end)start+=1024;
 for(let corner=(end|255)+1;corner<start;corner+=256){
  const point=corner&1023;
  path.lineTo((left+perimeterX(point))*step,(top+perimeterX((point+768)&1023))*step);
 }
 path.closePath();
}

function tilePath(tile,step,overview){
 const path=new Path2D(),left=tile.x*TILE,top=tile.y*TILE;
 if(!tile.data){
  path.rect(left*step,top*step,TILE*step,TILE*step);
  return {path,count:1,emergency:false};
 }
 let count=appendRuns(path,tile.data,0,TILE,left,top,step,MAX_TILE_SHAPES);
 if(count<0)return emergencyPath(tile,step);
 const detail=tile.detail;
 const full=(x,y)=>(tile.data[y*8+(x>>3)]&(1<<(x&7)))!==0;
 for(let offset=1;offset<(detail?.length??0);){
  const header=detail[offset]|(detail[offset+1]<<8),index=header&4095,kind=header>>12;
  offset+=2;
  const x=index&63,y=index>>6;
  // At overview scale keep isolated partial cells, including narrow passages.
  const show=!overview||x===0||x===63||y===0||y===63||
   !(full(x-1,y)||full(x+1,y)||full(x,y-1)||full(x,y+1));
  if(kind&1){
   if(show){
    if(count+2>MAX_TILE_SHAPES)return emergencyPath(tile,step);
    const points=detail[offset]|(detail[offset+1]<<8)|(detail[offset+2]<<16);
    appendChord(path,left+x,top+y,step,points&1023,points>>10);
    count+=2;
   }
   offset+=3;
  }
  if(kind&2){
   if(show){
    const runs=appendRuns(path,detail,offset,8,(left+x)*8,(top+y)*8,step/8,MAX_TILE_SHAPES-count);
    if(runs<0)return emergencyPath(tile,step);
    count+=runs;
   }
   offset+=8;
  }
 }
 return {path,count,emergency:false};
}

// A bounded fallback for very fragmented tiles. Only complete blocks survive.
function emergencyPath(tile,step){
 const path=new Path2D(),left=tile.x*TILE,top=tile.y*TILE;
 if(!tile.data){
  path.rect(left*step,top*step,TILE*step,TILE*step);
  return {path,count:1,emergency:true};
 }
 let count=0;
 for(let row=0;row<TILE;row+=8){
  let mask=255;
  for(let y=row;y<row+8;y++){
   for(let x=0;x<8;x++)if(tile.data[y*8+x]!==255)mask&=~(1<<x);
  }
  for(let x=0;x<8;){
   if(!(mask&(1<<x))){x++;continue;}
   const start=x++;
   while(x<8&&(mask&(1<<x)))x++;
   path.rect((left+start*8)*step,(top+row)*step,(x-start)*8*step,8*step);
   count++;
  }
 }
 return {path,count,emergency:true};
}

class FogFloor {
 constructor(){
  this.tiles=new Map();
  this.pending=new Map();
  this.newTiles=0;
  this.path=null;
  this.shapeCost=0;
  this.previousPath=null;
 }
 releasePaths(){
  this.path=null;this.previousPath=null;
  this.shapeCost=0;
  for(const tile of this.tiles.values())tile.shape=null;
 }
 accept(tiles){
  let changed=false;
  for(const tile of tiles){
   if(!Number.isSafeInteger(tile?.x)||!Number.isSafeInteger(tile?.y))continue;
   const key=tile.x+','+tile.y,old=this.pending.get(key)??this.tiles.get(key);
   if(!old&&this.tiles.size+this.newTiles>=MAX_TILES)continue;
   let decoded;
   try{decoded=decodeTile(tile);}catch{continue;}
   if(old&&sameBytes(old.data,decoded.data)&&sameBytes(old.detail,decoded.detail))continue;
   if(!old)this.newTiles++;
   this.pending.set(key,decoded);
   changed=true;
  }
  return changed;
 }
 update(step){
  if(!this.pending.size)return false;
  const view=this.path,span=TILE*step;
  let visibleChanged=!view;
  for(const [key,tile] of this.pending){
   this.shapeCost-=this.tiles.get(key)?.shape?.count??0;
   this.tiles.set(key,tile);
   if(!visibleChanged){
    const x=tile.x*span,y=tile.y*span;
    visibleChanged=x<=view.right&&y<=view.bottom&&x+span>=view.left&&y+span>=view.top;
   }
  }
  this.pending.clear();
  this.newTiles=0;
  if(visibleChanged){
   // Replacement packets are monotonic within a grid. Keep just the last
   // completed viewport while its successor is built under the frame budget.
   if(view&&!view.remaining.length)this.previousPath=view.path;
   this.path=null;
  }
  return visibleChanged;
 }
 visiblePath(step,view,overview=false,work=null){
  let job=this.path;
  if(!job||job.left>view.left||job.top>view.top||job.right<view.right||job.bottom<view.bottom){
   const span=TILE*step;
   const left=view.left-span,top=view.top-span,right=view.right+span,bottom=view.bottom+span;
   const selected=[];
   for(const tile of this.tiles.values()){
    const x=tile.x*span,y=tile.y*span;
    if(x<=right&&y<=bottom&&x+span>=left&&y+span>=top)selected.push(tile);
    else if(tile.shape&&this.shapeCost>MAX_SHAPES/2){
     this.shapeCost-=tile.shape.count;
     tile.shape=null;
    }
   }
   const path=new Path2D();
   let count=0;
   const remaining=[];
   for(const tile of selected){
    if(tile.shape&&count+tile.shape.count<=MAX_SHAPES){
     path.addPath(tile.shape.path);
     count+=tile.shape.count;
     if(work)work.hits++;
    }else remaining.push(tile);
   }
   if(work){
    const cx=work.x??(view.left+view.right)/2,cy=work.y??(view.top+view.bottom)/2;
    const distance=tile=>{
     const x=tile.x*span,y=tile.y*span;
     const outside=x>view.right||y>view.bottom||x+span<view.left||y+span<view.top;
     return (outside?1e20:0)+(x+span/2-cx)**2+(y+span/2-cy)**2;
    };
    remaining.sort((a,b)=>distance(a)-distance(b));
   }
   job=this.path={path,left,top,right,bottom,count,remaining,next:0};
  }
  while(job.next<job.remaining.length){
   // A single tile may overrun the soft deadline. Its own command cap bounds
   // that work, and allowing one build guarantees progress at low frame rates.
   if(work&&work.processed&&performance.now()>=work.deadline){work.more=true;break;}
   const tile=job.remaining[job.next++];
   if(work)work.processed++;
   let shape=tile.shape;
   if(!shape){
    const started=work?.diagnostics?performance.now():0;
    shape=tilePath(tile,step,overview);
    if(this.shapeCost+shape.count<=MAX_SHAPES){
     tile.shape=shape;
     this.shapeCost+=shape.count;
    }
    if(work){work.built++;if(started)work.buildMs+=performance.now()-started;}
   }
   if(job.count+shape.count>MAX_SHAPES){
    shape=emergencyPath(tile,step);
    if(work)work.emergency++;
   }else if(shape.emergency&&work)work.emergency++;
   if(job.count+shape.count<=MAX_SHAPES){
    job.path.addPath(shape.path);
    job.count+=shape.count;
   }
  }
  if(job.next===job.remaining.length){
   job.remaining=[];this.previousPath=null;
  }else if(this.previousPath){
   const partial=new Path2D(this.previousPath);
   partial.addPath(job.path);
   return partial;
  }
  return job.path;
 }
}

export class FogOfWar {
 constructor(){this.revision=0;this.clear();}
 clear(){
  this.key=null;
  this.patches=0;this.rejected=0;this.lastPatchAt=null;this.deferred=0;
  this.terrainTurn=false;this.turnBase=null;this.bridge=null;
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
  this.overview=false;
  this.work=null;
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
   this.trail=[];this.trailPoints=0;this.last=null;this.bridge=null;
   this.live=null;this.clips=null;this.clip=null;this.prediction=null;this.terrainTurn=false;this.turnBase=null;this.revision++;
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
 diagnostics(state,now){
  return {fog:!!this.key,floor:this.current,observers:state?.vision?.masks?.length||0,
   public_geometry:!!state?.vision?.predictionGeometryPublic,fog_tiles:this.floors.get(this.current)?.tiles.size||0,
   fog_patches:this.patches,fog_rejected:this.rejected,fog_deferred:this.deferred,
   fog_age_ms:this.lastPatchAt===null?undefined:Math.round(now-this.lastPatchAt)};
 }
 accept(msg,state,now=performance.now()){
  if(!state||!Array.isArray(msg.tiles)||msg.tiles.length>16||!this.key||!Object.hasOwn(state.floors,msg.floorId)||msg.sceneId!==state.scene.id||msg.grid!==state.vision?.fog?.id||
    msg.previewRevision!==state.previewRevision||msg.viewFloor!==this.current){this.rejected++;return false;}
  let floor=this.floors.get(msg.floorId);
  if(!floor){
   floor=new FogFloor();
   this.floors.set(msg.floorId,floor);
   this.trimFloors(msg.floorId);
  }
  this.patches++;this.lastPatchAt=now;
  return floor.accept(msg.tiles);
 }
 frame(vision,playing,now,display=vision,options=null){
  if(this.work?.more){this.revision++;this.deferred++;}
  this.work=options?{x:options.x,y:options.y,diagnostics:options.diagnostics,deadline:null,
   more:false,processed:0,built:0,hits:0,emergency:0,buildMs:0}:null;
  if(options){
   const cellPixels=this.step*options.scale;
   const overview=this.overview?cellPixels<=1.25:cellPixels<.75;
   if(overview!==this.overview){
    this.overview=overview;
    for(const floor of this.floors.values())floor.releasePaths();
    this.revision++;
   }
  }
  // With public occluders a turn about the confirmed eye can use the same
  // terrain contour as FOV. Keep the original clips for actors, interactive
  // objects, targeting, strict geometry and all speculative moves.
  const pose=display.predictedPose;
  const index=pose&&display.predictionClips&&vision.predictionGeometryPublic&&vision.predictionGeometry?
   vision.predictionEyes?.findIndex(e=>e.id===pose.id):-1;
  const eye=index>=0&&vision.predictionEyes[index];
  const turn=!!(eye&&eye.angle<360&&eye.center.x===pose.x&&eye.center.y===pose.y&&
   pose.floorId===this.current&&!pose.confirmed&&!playing&&display.predictionClips[index]===vision.masks[index]);
  // The previous heading is already known even before its first fog packet.
  const base=turn?vision.masks[index]:null;
  if(this.turnBase!==base){this.turnBase=base;this.bridge=null;this.revision++;}
  if(this.live!==display.masks||this.clips!==display.predictionClips||this.terrainTurn!==turn){
   this.terrainTurn=turn;
   this.live=display.masks;
   this.clips=display.predictionClips;
   this.clip=null;
   this.prediction=null;
   if(!turn&&this.clips&&display.predictionGeometryPublic&&display.predictedPose&&!display.predictedPose.confirmed){
    const i=Object.keys(this.clips)[0];
    this.prediction=new Path2D();
    appendContour(this.prediction,this.live[i]);
   }
  }
  // Never apply the final exploration map ahead of a confirmed maneuver.
  // Keep the recently displayed, confirmed contours during network latency.
  for(const [id,floor] of this.floors){
   if(id===this.current&&playing)continue;
   if(floor.update(this.step))this.revision++;
  }
  const masks=vision.predictionClips?null:vision.masks;
  if(this.last!==masks){
   if(this.last){
    for(let i=0;i<this.last.length;i++){
     const polygon=this.last[i];
     if(polygon?.length>=3&&polygon!==masks?.[i]&&polygon.length<=8192){
      while(this.trail.length>=12||this.trailPoints+polygon.length>8192)this.trailPoints-=this.trail.shift().polygon.length;
      this.trail.push({polygon});this.bridge=null;
      this.trailPoints+=polygon.length;
     }
    }
   }
   const hadObserver=this.last?.length;
   this.last=masks;
   // Do not turn a slow packet into an unexplored patch after a fixed
   // timeout. This bounded window contains only server-confirmed contours.
   if(masks?.length)this.retireAt=Infinity;
   else if(hadObserver)this.retireAt=now+600;
   this.revision++;
  }
  if(this.trail.length&&this.retireAt<=now){
   this.trail=[];this.trailPoints=0;this.bridge=null;this.revision++;
  }
 }
 needsFrame(now){return !!this.work?.more||this.trail.length>0&&this.retireAt<=now;}
 visiblePath(floor,view){
  if(this.work&&this.work.deadline===null)this.work.deadline=performance.now()+PREPARE_MS;
  return floor.visiblePath(this.step,view,this.overview,this.work);
 }
 reportPreparation(diagnostics){
  const work=this.work;
  if(!work?.diagnostics)return;
  if(work.built){
   diagnostics.sample('fog_prepare_ms',work.buildMs);
   diagnostics.sample('fog_prepared_tiles',work.built);
  }
  if(work.hits)diagnostics.count('fog_path_cache_hits',work.hits);
  if(work.emergency)diagnostics.count('fog_emergency_tiles',work.emergency);
  if(work.more){
   let pending=0;
   for(const floor of this.floors.values()){
    const job=floor.path;
    if(job?.remaining.length)pending+=job.remaining.length-job.next;
   }
   diagnostics.sample('fog_prepare_pending',pending);
  }
 }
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
  const floor=this.floors.get(id);
  ctx.clip(floor?this.visiblePath(floor,view):new Path2D());
 }
 paint(ctx,r){
  const floor=this.floors.get(r.floorId);
  if(!floor||r.floorId!==this.current)return;
  const left=r.x-r.padX/r.scale,top=r.y-r.padY/r.scale;
  const explored=this.visiblePath(floor,{left,top,right:left+r.w/r.scale,bottom:top+r.h/r.scale});
  let path=explored;
  if(this.trail.length||this.turnBase){
   const job=floor.path;
   if(!this.bridge||this.bridge.job!==job||this.bridge.next!==job.next){
    path=new Path2D(explored);
    if(this.turnBase)appendContour(path,this.turnBase,true);
    for(const entry of this.trail){
     if(!entry.path){entry.path=new Path2D();appendContour(entry.path,entry.polygon,true);}
     path.addPath(entry.path);
    }
    this.bridge={job,next:job.next,path};
   }else path=this.bridge.path;
  }
  ctx.save();
  ctx.setTransform(r.scale,0,0,r.scale,r.padX-r.x*r.scale,r.padY-r.y*r.scale);
  ctx.globalCompositeOperation='destination-out';
  ctx.globalAlpha=.4;
  ctx.fillStyle='#000';
  ctx.fill(path);
  if(this.prediction){
   ctx.clip(path);
   ctx.globalAlpha=1;
   ctx.fill(this.prediction);
  }
  ctx.restore();
 }
}

function appendContour(path,polygon,union=false){
 if(!polygon||polygon.length<3)return;
 // Nonzero fill cancels opposite windings. Match the tile rectangles.
 let area=0;
 if(union)for(let i=0,j=polygon.length-1;i<polygon.length;j=i++)area+=polygon[j].x*polygon[i].y-polygon[i].x*polygon[j].y;
 path.moveTo(polygon[0].x,polygon[0].y);
 for(let i=1;i<polygon.length;i++){
  const p=polygon[area<0?polygon.length-i:i];path.lineTo(p.x,p.y);
 }
 path.closePath();
}

// Reserve space for the output and three reduced-resolution polish surfaces.
export function fogRasterBudget(width,height,density,lowMemory,auxiliary){
 const pixels=(lowMemory?2:6)*1024*1024;
 const limit=auxiliary?(pixels-3*256*1024)/2:pixels;
 const scale=Math.min(density,4096/width,4096/height,Math.sqrt(limit/(width*height)));
 return {density:scale,limit};
}
