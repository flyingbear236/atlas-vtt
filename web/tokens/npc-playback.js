import {segmentFraction,segmentHeading} from './motion-playback.js';

const MAX_SAMPLES=8,MAX_VERSIONS=1024,MAX_CORRECTION=1200;

export class NPCClock {
 constructor(){this.reset();}
 reset(){this.samples=[];this.pending=null;this.offset=this.target=undefined;this.last=0;this.nextPing=0;this.serial=0;}
 seed(serverTime,received){
  if(this.offset===undefined&&Number.isFinite(serverTime)){
   this.offset=this.target=serverTime-received;this.last=received;
  }
 }
 ping(now,send){
  if(now<this.nextPing)return;
  const nonce=++this.serial;
  if(send({type:'npcClock',diagnosticNonce:nonce})){
   this.pending={nonce,now};this.nextPing=now+15000;
  }
 }
 pong(msg,received){
  if(msg.diagnosticNonce!==this.pending?.nonce||!Number.isFinite(msg.serverTime))return;
  const sent=this.pending.now;this.pending=null;
  const delay=received-sent;
  if(delay<0||delay>5000){this.nextPing=received+1000;return;}
  const offset=msg.serverTime-(sent+delay/2);
  this.samples.push({delay,offset});
  if(this.samples.length>MAX_SAMPLES)this.samples.shift();
  const best=this.samples.reduce((a,b)=>a.delay<b.delay?a:b);
  this.seed(best.offset+received,received);
  this.target=best.offset;
  if(this.samples.length===1)this.nextPing=received+1200;
 }
 at(now){
  if(this.offset===undefined)return now;
  const allowance=Math.max(0,now-this.last)*.15;
  this.offset+=Math.max(-allowance,Math.min(allowance,this.target-this.offset));
  this.last=Math.max(this.last,now);
  return now+this.offset;
 }
}

function stepAt(plan,at){return plan.next&&at>=plan.next.start?plan.next:plan.active;}

function poseAt(step,at){
 const f=segmentFraction(at,step.start,step.end);
 return {x:step.from.x+(step.to.x-step.from.x)*f,y:step.from.y+(step.to.y-step.from.y)*f,
  heading:segmentHeading(step.from.heading,step.to.heading,f)};
}

function correctionAt(step,old,at){
 const dx=step.to.x-step.from.x,dy=step.to.y-step.from.y,length=dx*dx+dy*dy;
 if(!length)return 0;
 const f=((old.x-step.from.x)*dx+(old.y-step.from.y)*dy)/length;
 // Only preserve a displayed pose that lies on this accepted leg.
 if(f<0||f>1||Math.hypot(old.x-step.from.x-dx*f,old.y-step.from.y-dy*f)>1e-5)return 0;
 const delta=step.start+(step.end-step.start)*f-Math.min(at,step.end);
 return Math.abs(delta)<=MAX_CORRECTION?delta:0;
}

function changesPose(step){return step.from.x!==step.to.x||step.from.y!==step.to.y||step.from.heading!==step.to.heading;}

export class NPCPlayback {
 constructor(clock=new NPCClock()){this.clock=clock;this.clear();}
 clear(){this.plans=new Map();this.versions=new Map();this.drawn=new Set();this.assets={};this.activeCount=0;this.nextFrameAt=Infinity;}
 apply(patch,received,now=received,reset=false){
  if(!patch&&!reset)return [];
  const prior=this.plans;
  if(reset||patch?.reset){this.plans=new Map();this.versions.clear();}
  this.clock.seed(patch?.serverTime,received);
  const at=this.clock.at(now),cancelled=[];
  for(const [id,plan] of Object.entries(patch?.plans||{})){
   const seen=this.versions.get(id);
   if(seen&&(plan.version<seen.version||plan.version===seen.version&&patch.serverTime<seen.time))continue;
   this.versions.delete(id);
   this.versions.set(id,{version:plan.version,time:patch.serverTime});
   if(!plan.active){
    this.plans.delete(id);
    if(plan.stop)this.plans.set(id,{plan});
    if(plan.token)cancelled.push(plan.token);
    continue;
   }
   const old=prior.get(id),step=stepAt(plan,at);
   const correction=old?.pose?correctionAt(step,old.pose,at):0;
   this.plans.set(id,{plan,step,correction,previous:now,pose:old?.pose});
  }
  while(this.versions.size>MAX_VERSIONS)this.versions.delete(this.versions.keys().next().value);
  this.assets={};this.activeCount=0;
  for(const {plan} of this.plans.values()){
   if(plan.active)this.activeCount++;
   if(plan.asset)this.assets[plan.asset.id]=plan.asset;
  }
  for(const id of this.drawn)if(!this.plans.get(id)?.plan.active)this.drawn.delete(id);
  this.nextFrameAt=now;
  return cancelled;
 }
 frame(now){
  const at=this.clock.at(now),out=new Map();
  this.nextFrameAt=Infinity;
  for(const [id,r] of this.plans){
   if(!r.plan.active)continue;
   const step=stepAt(r.plan,at);
   if(step!==r.step){r.step=step;r.correction=0;}
   const dt=Math.max(0,now-r.previous);
   if(r.correction<0)r.correction=Math.min(0,r.correction+dt*1.5);
   if(r.correction>0)r.correction=Math.max(0,r.correction-dt);
   r.previous=now;
   const playing=at+r.correction;
   r.pose=poseAt(step,playing);
   out.set(id,r);
   if(changesPose(step)&&playing<step.end)this.nextFrameAt=Math.min(this.nextFrameAt,now+Math.max(0,step.start-playing));
   if(r.plan.next&&at<r.plan.next.start)this.nextFrameAt=Math.min(this.nextFrameAt,now+r.plan.next.start-at);
  }
  return out;
 }
}
