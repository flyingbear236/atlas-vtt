import {segmentFraction,segmentHeading} from '../tokens/motion-playback.js';

// Private geometry is never reconstructed from hidden obstacles. In that
// mode the observer, the authorized contour and the encounters share a step.
export function passageProgress(passage,now){
 const at=segmentFraction(now,passage.start,passage.start+passage.duration);
 if(at===1||!passage.masks?.length)return at;
 let lo=0,hi=passage.masks.length;
 while(lo+1<hi){
  const mid=(lo+hi)>>1;
  if(passage.masks[mid].at<=at)lo=mid;else hi=mid;
 }
 return passage.masks[lo].at;
}

// Only the current presentation is retained. The observation consumer runs
// synchronously at delivery even when animation is disabled or replaced.
export class ManeuverSight {
 constructor(consume,notify){this.consume=consume;this.notify=notify;this.clear();}
 clear(){this.cancel(false);this.latest=null;this.revision=-1;}
 cancel(notify=true){
  if(notify&&this.active?.missed?.size)this.notify?.(this.active.missed.size);
  if(this.active?.move?.masks)delete this.active.move.masks;
  this.active=null;
 }
 get assets(){return this.active?.report.assets;}
 hides(id){return !!this.active?.managed.has(id);}
 accept(msg,{sceneId,floorId,context,tokens,moves,now,duration,live=()=>false,eyeMove,clock,memoryEnabled=true}){
  const report=msg.sight;
  if(!report||msg.sceneId!==sceneId||report.floorId!==floorId||!Number.isSafeInteger(msg.revision)||msg.revision<=this.revision)return false;
  this.cancel();
  this.revision=msg.revision;
  const events=report.events||[];
  const missed=new Set();
  if(!memoryEnabled)for(const e of events)if(e.start>0&&e.end<1&&!live(e.target)&&!tokens[e.target])missed.add(e.target);
  // Keep the most recent compact facts available for the next stage.
  // Never retain an old sheet, artwork, geometry or replay queue here.
  this.latest={sceneId,floorId,revision:msg.revision,mover:report.mover,limited:!!report.limited,
   observations:events.map(({observer,target,start,end,first,last,face})=>({observer,target,start,end,first,last,face}))};
  this.consume?.(this.latest,report.faces);
  if(!(duration>0)||report.limited){
   if(missed.size)this.notify?.(missed.size);
   return true;
  }
  const move=moves.get(report.mover);
  const passage=move||eyeMove||{start:now,duration};
  if(report.masks?.length)passage.masks=report.masks;
  const managed=new Set(),pending=[],continuous=new Set(),artwork=new Map();
  for(const e of events)if(e.start===0&&e.end===1&&tokens[e.target])continuous.add(e.target);
  for(const event of events){
   const face=report.faces?.[event.face];
   if(!face||face.token.id!==event.target||live(event.target)||continuous.has(event.target))continue;
   if(tokens[event.target]&&report.live?.[event.target])continue;
   managed.add(event.target);
   const {asset,size}=face.token;
   if(asset)artwork.set(asset,Math.max(artwork.get(asset)||0,size));
   pending.push({event,face,pose:{}});
  }
  if(managed.size||passage.masks?.length)this.active={report,move,passage,context,clock,missed,managed,pending,artwork,cursor:0,open:[],poses:new Map()};
  else if(missed.size)this.notify?.(missed.size);
  return true;
 }
 frame(now,context,moves){
  const a=this.active;
  if(!a)return null;
  if(context!==a.context){this.cancel(false);return null;}
  if(a.move&&moves.get(a.report.mover)!==a.move){this.cancel();return null;}
  const at=a.clock?a.clock(now):passageProgress(a.passage,now);
  if(at>=1){this.cancel();return null;}
  a.at=at;
  const {pending,open,poses}=a;
  // Advance in server order. A skipped interval is already in latest and
  // must not be replayed as a stale, selectable token on a later frame.
  while(a.cursor<pending.length&&pending[a.cursor].event.start<=at)open.push(pending[a.cursor++]);
  poses.clear();
  let n=0;
  for(const item of open){
   const {event:e,pose}=item;
   if(e.end<at)continue;
   open[n++]=item;
   const f=segmentFraction(at,e.start,e.end);
   pose.x=e.first.x+(e.last.x-e.first.x)*f;
   pose.y=e.first.y+(e.last.y-e.first.y)*f;
   pose.heading=segmentHeading(e.first.heading,e.last.heading,f);
   poses.set(e.target,item);
   a.missed.delete(e.target);
  }
  open.length=n;
  return a;
 }
 mask(vision){
  const a=this.active;
  if(!a?.passage.masks)return null;
  const i=vision.predictionEyes?.findIndex(e=>e.id===a.report.mover)??-1;
  if(i<0)return null;
  const frame=a.passage.masks.find(f=>f.at===a.at);
  if(!frame)return null;
  if(a.view===vision&&a.maskFrame===frame)return a.maskView;
  const masks=vision.masks.slice();masks[i]=frame.points||[];
  a.view=vision;a.maskFrame=frame;
  return a.maskView={...vision,masks};
 }
}
