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

function poseAt(step,at,pose={}){
 const f=segmentFraction(at,step.start,step.end);
 pose.x=step.from.x+(step.to.x-step.from.x)*f;
 pose.y=step.from.y+(step.to.y-step.from.y)*f;
 pose.heading=segmentHeading(step.from.heading,step.to.heading,f);
 return pose;
}

function timeOnLeg(step,old){
 const dx=step.to.x-step.from.x,dy=step.to.y-step.from.y,length=dx*dx+dy*dy;
 if(!length||step.end<=step.start)return null;
 const f=((old.x-step.from.x)*dx+(old.y-step.from.y)*dy)/length;
 if(f<0||f>1||Math.hypot(old.x-step.from.x-dx*f,old.y-step.from.y-dy*f)>1e-5)return null;
 return step.start+(step.end-step.start)*f;
}

// Keep at most one unfinished leg. The join must lie ahead on the old
// segment. Never interpolate a shortcut between unrelated plans.
function reconcile(r,oldStep,at){
 r.lead=null;r.correction=0;
 const {plan,pose}=r,step=stepAt(plan,at);
 let cursor=timeOnLeg(step,pose);
 if(cursor===null&&step!==plan.active)cursor=timeOnLeg(plan.active,pose);
 if(cursor===null&&oldStep){
  const start=timeOnLeg(oldStep,pose),end=timeOnLeg(oldStep,plan.active.from);
  if(start!==null&&end!==null&&end>start){
   cursor=plan.active.start-(end-start);
   if(Math.abs(cursor-at)<=MAX_CORRECTION){
    // Finish the old leg before adopting the heading around the corner.
    r.lead={from:{...pose},to:{...plan.active.from,heading:pose.heading},start:cursor,end:plan.active.start};
   }
  }
 }
 if(cursor!==null&&Math.abs(cursor-at)<=MAX_CORRECTION)r.correction=cursor-at;
}

function changesPose(step){return step.from.x!==step.to.x||step.from.y!==step.to.y||step.from.heading!==step.to.heading;}

export class NPCPlayback {
 constructor(clock=new NPCClock()){this.clock=clock;this.clear();}
 clear(){
  this.plans=new Map();this.active=new Map();this.versions=new Map();this.drawn=new Set();
  this.assets={};this.assetRefs=new Map();this.nextFrameAt=Infinity;this.awaitingReset=false;
 }
 // Retain versions and presentation until the server's final pose delta.
 pause(){this.active.clear();this.nextFrameAt=Infinity;}
 get activeCount(){return this.active.size;}
 updateAsset(previous,next){
  if(previous===next)return;
  if(previous&&previous.id!==next?.id){
   const refs=this.assetRefs.get(previous.id)-1;
   if(refs)this.assetRefs.set(previous.id,refs);
   else{this.assetRefs.delete(previous.id);delete this.assets[previous.id];}
  }
  if(next){
   if(previous?.id!==next.id)this.assetRefs.set(next.id,(this.assetRefs.get(next.id)||0)+1);
   this.assets[next.id]=next;
  }
 }
 apply(patch,received,now=received,reset=false){
  reset=reset||!!patch?.reset;
  if(!reset&&(!patch||this.awaitingReset))return [];
  const prior=this.plans,drawn=this.drawn;
  if(reset)this.clear();
  this.clock.seed(patch?.serverTime,received);
  const at=this.clock.at(now),cancelled=[];
  for(const [id,wire] of Object.entries(patch?.plans||{})){
   const seen=this.versions.get(id);
   if(seen&&(wire.version<seen.version||wire.version===seen.version&&patch.serverTime<seen.time))continue;
   const old=prior.get(id),token=old?.plan.token;
   let plan=wire;
   if(wire.baseVersion!==undefined){
    if(reset||!old?.plan.active||!token||old.plan.version!==wire.baseVersion){
     // A route without its presentation must never borrow a scene token.
     this.clear();this.awaitingReset=true;return null;
    }
    if(wire.finalPose){
     const {x,y,heading}=wire.finalPose;
     plan={...wire,token:{...token,x,y,lookAngle:heading}};
    }else{
     plan={...wire,token,asset:old.plan.asset,display:wire.clearDisplay?undefined:wire.display??old.plan.display};
    }
   }
   this.updateAsset(reset?undefined:old?.plan.asset,plan.asset);
   this.versions.delete(id);
   this.versions.set(id,{version:plan.version,time:patch.serverTime});
   if(!plan.active){
    this.active.delete(id);this.drawn.delete(id);
    this.plans.delete(id);
    if(plan.stop)this.plans.set(id,{plan});
    if(plan.token)cancelled.push(plan.token);
    continue;
   }
   const compatible=old?.pose&&token?.floorId===plan.token?.floorId&&
    token?.transitionRevision===plan.token?.transitionRevision&&token?.characterInstanceId===plan.token?.characterInstanceId;
   const r={plan,correction:0,previous:now};
   if(compatible){
    r.pose=old.pose;r.step=old.step;r.held=old.held;
    // Several packets between two paints must not restart the frame clock.
    r.previous=Math.max(now-32,old.previous);
    reconcile(r,old.step,at-(now-r.previous));
   }
   this.plans.set(id,r);
   this.active.set(id,r);
   if(reset&&compatible&&drawn.has(id))this.drawn.add(id);
  }
  while(this.versions.size>MAX_VERSIONS)this.versions.delete(this.versions.keys().next().value);
  this.nextFrameAt=now;
  return cancelled;
 }
 // The map and poses are live. Copy coordinates before retaining a past frame.
 frame(now,heldId){
  const at=this.clock.at(now);
  this.nextFrameAt=Infinity;
  for(const [id,r] of this.active){
   if(id===heldId&&r.pose){
    r.held=true;r.previous=now;continue;
   }
   if(r.held){r.held=false;reconcile(r,r.step,at);r.previous=now;}
   const dt=Math.max(0,now-r.previous);
   if(r.correction<0)r.correction=Math.min(0,r.correction+dt*.5);
   if(r.correction>0)r.correction=Math.max(0,r.correction-dt*.5);
   r.previous=now;
   const playing=at+r.correction;
   if(r.lead&&playing>=r.lead.end)r.lead=null;
   const step=r.step=r.lead||stepAt(r.plan,playing);
   r.pose=poseAt(step,playing,r.pose);
   if(changesPose(step)&&playing<step.end)this.nextFrameAt=Math.min(this.nextFrameAt,now+Math.max(0,step.start-playing));
   if(r.plan.next&&playing<r.plan.next.start)this.nextFrameAt=Math.min(this.nextFrameAt,now+r.plan.next.start-playing);
  }
  return this.active;
 }
}
