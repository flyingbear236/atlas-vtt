import {passageProgress} from './maneuver-sight.js';

// The ordered projection is authoritative. Only the presentation of a
// change waits for the clock of the confirmed motion that produced it.
export class VisionMemory {
 constructor(){this.clear();}
 clear(){
  this.marks=new Map();
  this.pending=new Map();
 }
 accept(update,progress){
  if(!update)return;
  if(update.reset)this.clear();
  for(const change of update.changes){
   const {target,mark,at}=change;
   let queue=this.pending.get(target);
   if(!progress){
    this.pending.delete(target);
    this.apply(target,mark);
   }else if(queue?.length||progress()<at){
    if(!queue)this.pending.set(target,queue=[]);
    queue.push({mark,at,progress});
    if(queue.length>64)this.apply(target,queue.shift().mark);
    if(this.pending.size>512){
     const [oldest,changes]=this.pending.entries().next().value;
     this.apply(oldest,changes.at(-1).mark);
     this.pending.delete(oldest);
    }
   }else this.apply(target,mark);
  }
 }
 apply(target,mark){
  if(mark)this.marks.set(target,mark);
  else this.marks.delete(target);
 }
 finish(){
  for(const [target,queue] of this.pending)this.apply(target,queue.at(-1).mark);
  this.pending.clear();
 }
 frame(){
  for(const [target,queue] of this.pending){
   let n=0;
   while(n<queue.length&&queue[n].progress()>=queue[n].at){
    this.apply(target,queue[n++].mark);
   }
   if(n===queue.length)this.pending.delete(target);
   else if(n)queue.splice(0,n);
  }
  return this.pending.size>0;
 }
 draw(ctx,camera,width,height,dpr,tokens,sight,color){
  if(!this.marks.size)return;
  ctx.save();
  ctx.setTransform(dpr,0,0,dpr,0,0);
  ctx.strokeStyle=color;
  ctx.globalAlpha=.72;
  ctx.lineWidth=1.5;
  ctx.setLineDash([4,3]);
  ctx.beginPath();
  for(const [target,{x,y,size}] of this.marks){
   if(sight?.poses.has(target)||tokens[target]&&!sight?.managed.has(target))continue;
   const sx=(x-camera.x)*camera.scale,sy=(y-camera.y)*camera.scale,r=size*camera.scale/2;
   if(r<=0||sx+r<0||sy+r<0||sx-r>width||sy-r>height)continue;
   ctx.moveTo(sx+r,sy);
   ctx.arc(sx,sy,r,0,2*Math.PI);
  }
  ctx.stroke();
  ctx.restore();
 }
}

// Share the accepted stage-5 sample clock whenever both transform samples
// are available. Spatial projections never need to supply a hidden endpoint.
export function memoryProgress(passage,now,active){
 return ()=>active()?passageProgress(passage,now()):1;
}
