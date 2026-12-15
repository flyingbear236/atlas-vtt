import {paint} from '../themes/theme.js';
// Ephemeral, server-confirmed action feedback. No map state is mutated.
const FLIGHT=260,HIT=1350,MAX_ACTIVE=32,MAX_TARGETS=8;
const clamp=(v,min,max)=>Math.max(min,Math.min(max,v));
const progress=(value,duration)=>clamp(value/duration,0,1);
export function impactLabel(change){
 const delta=String(change.delta);
 return `${change.negative?'−':'+'}${delta.replace(/^[-+]/,'')} ${change.name}`;
}
export function impactShake(elapsed,negative){
 if(!negative||elapsed<0||elapsed>=320)return 0;
 return Math.sin(elapsed*.075)*5*(1-elapsed/320);
}
export function movementImpactTime(timing,move,now){
 if(!timing||!move||!Number.isFinite(timing.progress)||timing.progress<0||timing.progress>1)return now;
 return Math.max(now,move.start+move.duration*timing.progress);
}
function drawFlight(ctx,source,target,ratio,color,visible){
 const tail=Math.max(0,ratio-.16),dx=target.x-source.x,dy=target.y-source.y;
 const x=source.x+dx*ratio,y=source.y+dy*ratio;
 if(visible&&!visible(x,y))return;
 const tailX=source.x+dx*tail,tailY=source.y+dy*tail;
 if(!visible||visible(tailX,tailY)){
  ctx.strokeStyle=color;ctx.lineWidth=3;ctx.lineCap='round';ctx.beginPath();ctx.moveTo(tailX,tailY);ctx.lineTo(x,y);ctx.stroke();
 }
 const glow=ctx.createRadialGradient(x,y,0,x,y,10);
 glow.addColorStop(0,paint.text);glow.addColorStop(.28,color);glow.addColorStop(1,color+'00');
 ctx.fillStyle=glow;ctx.beginPath();ctx.arc(x,y,10,0,Math.PI*2);ctx.fill();
}
export class ActionImpacts{
 constructor(){this.entries=[];this.offsets=new Map();this.seen=new Set();}
 get active(){return this.entries.length>0;}
 removeToken(id){
  this.offsets.delete(id);
  if(this.entries.length)this.entries=this.entries.filter(e=>e.targetId!==id&&e.sourceId!==id);
 }
 clear(){this.entries.length=0;this.offsets.clear();this.seen.clear();this.clearForeground();}
 clearForeground(){if(this.foreground){this.foreground.remove();this.foreground=null;}}
 remember(key){
  if(this.seen.has(key))return false;
  this.seen.add(key);if(this.seen.size>128)this.seen.delete(this.seen.values().next().value);
  return true;
 }
 addProjectile(executionId,projectile,now,hitAt){
  const from=projectile?.from,to=projectile?.to;
  if(!executionId||!projectile?.floorId||!Number.isFinite(from?.x)||!Number.isFinite(from?.y)||
   !Number.isFinite(to?.x)||!Number.isFinite(to?.y)||!this.remember(executionId))return false;
  const start=Number.isFinite(hitAt)?Math.max(now,hitAt-FLIGHT):now;
  this.entries.push({executionId,floorId:projectile.floorId,start,flight:FLIGHT,projectile});
  if(this.entries.length>MAX_ACTIVE)this.entries.shift();
  return true;
 }
 addBatch(events,tokens,now){
  if(!events.length)return false;
  const byCharacter=new Map();
  for(const token of Object.values(tokens||{})){const id=token.characterInstanceId;if(!id)continue;let list=byCharacter.get(id);if(!list){list=[];byCharacter.set(id,list);}list.push(token);}
  let added=false;for(const event of events){if(this.add(event,tokens,now,byCharacter))added=true;}return added;
 }
 add(event,tokens,now,byCharacter){
  const eventKey=event.executionId&&`${event.executionId}:${event.targetId}`;
  if(!eventKey||!Array.isArray(event.changes)||!event.changes.length||!this.remember(eventKey))return false;
  const changes=event.changes.filter(c=>typeof c.name==='string'&&typeof c.delta==='string'&&Number.isFinite(Number(c.delta))&&Number(c.delta)!==0).map(c=>({...c,label:impactLabel(c).slice(0,160)}));
  if(!changes.length)return false;
  const actors=byCharacter?.get(event.actorId)||[],targets=byCharacter?.get(event.targetId)||[];
  if(!byCharacter)for(const token of Object.values(tokens||{})){
   if(token.characterInstanceId===event.actorId)actors.push(token);
   if(token.characterInstanceId===event.targetId)targets.push(token);
  }
  // One character can have several token representations. Play on each loaded
  // representation, choosing the closest actor on the same floor.
  for(const target of targets.slice(0,MAX_TARGETS)){
   let source=null,distance=Infinity;
   for(const actor of actors){if(actor.floorId!==target.floorId)continue;const d=(actor.x-target.x)**2+(actor.y-target.y)**2;if(d<distance){distance=d;source=actor;}}
   let flight=source&&source.id!==target.id?FLIGHT:0;
   let start=now+(target.id===this.entries.at(-1)?.targetId?70:0);
   if(Number.isFinite(event.hitAt)){flight=Math.min(flight,Math.max(0,event.hitAt-now));start=Math.max(now,event.hitAt-flight);}
   const contact=event.contact?.tokenId===target.id?event.contact:null;
   this.entries.push({executionId:event.executionId,targetId:target.id,sourceId:source?.id,floorId:target.floorId,start,flight,contact,changes,negative:changes.some(c=>c.negative),positive:changes.some(c=>!c.negative)});
  }
  if(this.entries.length>MAX_ACTIVE)this.entries.splice(0,this.entries.length-MAX_ACTIVE);
  return targets.length>0;
 }
 timeUntilHit(executionId,now){
  let ms=0;for(const entry of this.entries)if(entry.executionId===executionId)ms=Math.max(ms,entry.start+entry.flight-now);
  return ms;
 }
 remaining(executionId,now){
  let ms=0;for(const entry of this.entries)if(entry.executionId===executionId)ms=Math.max(ms,entry.start+entry.flight+(entry.projectile?0:HIT)-now);
  return ms;
 }
 update(now){
  this.offsets.clear();
  if(!this.entries.length)return;
  this.entries=this.entries.filter(e=>now-e.start-e.flight<(e.projectile?0:HIT));
  for(const entry of this.entries){const shake=impactShake(now-entry.start-entry.flight,entry.negative);if(shake)this.offsets.set(entry.targetId,clamp((this.offsets.get(entry.targetId)||0)+shake,-7,7));}
 }
 // Use an ephemeral overlay only when the opaque FOV is itself on a
 // separate DOM canvas. No map raster is copied. Ordinary transparent fog
 // uses the original canvas after the mask draw.
 drawForeground(options,overlay){
  if(!this.active||!overlay){this.clearForeground();if(this.active)this.draw(options);return;}
  if(!this.foreground||this.foreground.parentNode!==overlay){this.clearForeground();this.foreground=document.createElement('canvas');this.foreground.style.cssText='position:absolute;inset:0;width:100%;height:100%;pointer-events:none;z-index:2';overlay.append(this.foreground);}
  const {viewport,dpr}=options,density=Math.min(dpr,Math.sqrt(2000000/Math.max(1,viewport.w*viewport.h))),c=this.foreground;
  const w=Math.max(1,Math.ceil(viewport.w*density)),h=Math.max(1,Math.ceil(viewport.h*density));if(c.width!==w)c.width=w;if(c.height!==h)c.height=h;
  const ctx=c.getContext('2d');ctx.setTransform(1,0,0,1,0,0);ctx.clearRect(0,0,w,h);
  this.draw({...options,ctx,dpr:density});
 }
 draw({ctx,camera,viewport,dpr,tokens,visuals,floorId,alpha=1,resourceVisible,visible,now}){
  if(!this.entries.length)return;
  const screen=p=>({x:(p.x-camera.x)*camera.scale,y:(p.y-camera.y)*camera.scale});
  const flightVisible=visible&&((x,y)=>visible({x:camera.x+x/camera.scale,y:camera.y+y/camera.scale}));
  const position=id=>{const t=tokens[id];if(!t||t.floorId!==floorId)return null;const p=visuals.get(id)||t;
   if(resourceVisible&&!resourceVisible(p.x,p.y,t.size/2)||visible&&!visible(p,t))return null;
   return {...screen(p),r:t.size*camera.scale/2,alpha:(t.hidden?.45:1)*(t.opacity??1)};};
  ctx.save();ctx.setTransform(dpr,0,0,dpr,0,0);
  for(const e of this.entries){
   if(e.floorId!==floorId||now<e.start)continue;
   const elapsed=now-e.start,hit=elapsed-e.flight;
   if(e.projectile){
    if(hit<0){ctx.globalAlpha=alpha;drawFlight(ctx,screen(e.projectile.from),screen(e.projectile.to),progress(elapsed,e.flight),paint.bad,flightVisible);}
    continue;
   }
   const target=position(e.targetId);if(!target||target.alpha<=0)continue;
   if(e.contact){
    if(visible&&!visible(e.contact)||resourceVisible&&!resourceVisible(e.contact.x,e.contact.y,0))continue;
    Object.assign(target,screen(e.contact));
   }
   ctx.globalAlpha=alpha*target.alpha;
   if(hit<0){
    const source=position(e.sourceId);if(!source)continue;
    drawFlight(ctx,source,target,progress(elapsed,e.flight),e.negative?paint.bad:paint.ok,flightVisible);
    continue;
   }
   if(target.x+target.r<0||target.y+target.r<0||target.x-target.r>viewport.w||target.y-target.r>viewport.h)continue;
   const p=progress(hit,HIT),fade=1-progress(hit-850,HIT-850);
   const burst=progress(hit,330);if(burst<1){const radius=clamp(target.r,10,90)+8+24*burst;ctx.globalAlpha=alpha*target.alpha*(1-burst)*.85;ctx.strokeStyle=e.negative?paint.bad:paint.ok;ctx.lineWidth=4*(1-burst)+1;ctx.beginPath();ctx.arc(target.x,target.y,radius,0,Math.PI*2);ctx.stroke();}
   if(e.positive){
    const radius=clamp(target.r,10,90)+8+16*p;
    ctx.fillStyle=paint.ok;ctx.globalAlpha=alpha*target.alpha*fade;
    for(let i=0;i<8;i++){const angle=i*Math.PI/4+p*.7,twinkle=.5+.5*Math.sin(i*2.7+hit*.018),x=target.x+Math.cos(angle)*radius,y=target.y+Math.sin(angle)*radius;
     const size=2+2*twinkle;ctx.beginPath();ctx.moveTo(x,y-size);ctx.lineTo(x+size*.65,y);ctx.lineTo(x,y+size);ctx.lineTo(x-size*.65,y);ctx.closePath();ctx.fill();}
   }
   ctx.globalAlpha=alpha*target.alpha*fade;ctx.font=`800 ${Math.round(20+8*Math.sin(Math.PI*progress(hit,260)))}px system-ui`;ctx.textAlign='left';ctx.textBaseline='middle';ctx.lineJoin='round';ctx.lineWidth=4;ctx.strokeStyle=paint.bg;
   const x=clamp(target.x+Math.min(target.r*.4,30)+8,6,Math.max(6,viewport.w-180));
   const y=target.y-target.r-18-48*p;
   e.changes.forEach((c,i)=>{ctx.fillStyle=c.negative?paint.bad:paint.ok;ctx.strokeText(c.label,x,y-i*27,Math.max(80,viewport.w-x-6));ctx.fillText(c.label,x,y-i*27,Math.max(80,viewport.w-x-6));});
  }
  ctx.restore();
 }
}
