import {headingStep,normalizeHeading} from './token-controls.js';

const INITIAL_DELAY=150,MAX_DELAY=350,BRAKE=20,MAX_POINTS=16,MAX_SPAN=600,IDLE=1000;
const clamp=(v,min,max)=>Math.max(min,Math.min(max,v));

export function segmentFraction(time,start,end){
 return end>start?clamp((time-start)/(end-start),0,1):1;
}
export function segmentHeading(from,to,t){
 // Match auraPath.at's signed half-turn when both arcs are equally short.
 return t>=1?to:normalizeHeading(from+(to-from===180?180:headingStep(from,to))*t);
}

// Positions are on the server-approved polyline. Smooth the clock, never the
// geometry: a spline or a spring across two segments could cut through a wall.
function beginTrack(v,stamp,receivedAt,previous){
 const first=clamp(stamp.first||60,1,INITIAL_DELAY);
 const tail=previous?.samples.at(-1);
 const pending=tail&&previous.cursor<tail.time&&receivedAt-previous.frame<MAX_SPAN;
 // After suspension the old partial segment can no longer be replayed.
 // Start at its confirmed end instead of cutting across the missing corner.
 if(tail&&!pending&&previous.cursor<tail.time){
  v.x=tail.x;v.y=tail.y;v.heading=tail.heading;
 }
 // A quick release/restart or takeover must still pass through the old endpoint.
 const samples=pending?previous.samples:[{x:v.x,y:v.y,heading:v.heading,time:-first,index:0}];
 const time=pending?tail.time+first:0;
 const cursor=pending?previous.cursor:-INITIAL_DELAY;
 return {
  samples,stream:stamp.stream,index:0,sourceTime:stamp.time,time,cursor,
  frame:pending?previous.frame:receivedAt,origin:receivedAt-time,
  receivedAt,rate:1,delay:INITIAL_DELAY,interval:60,jitter:0,count:0,
  final:false,starved:false
 };
}

function observe(track,step,receivedAt){
 // Only differences of intervals matter. A steady 500ms transit costs the
 // same buffer as a steady 5ms transit. Age peaks slowly after a burst.
 const dt=receivedAt-track.receivedAt;
 const nominal=track.origin+track.time;
 const late=Math.max(0,receivedAt-nominal);
 // Let the baseline follow a permanent change of route (25 ms per second).
 track.origin=Math.min(receivedAt,nominal+dt*.025)-track.time;
 track.interval+=.12*(clamp(step,10,250)-track.interval);
 track.jitter=Math.max(late,track.jitter*Math.exp(-dt/4000));
 let goal=clamp(track.interval+40+track.jitter,100,MAX_DELAY);
 if(track.starved)goal=Math.min(MAX_DELAY,Math.max(goal,track.delay+35));
 if(goal>track.delay)track.delay=goal;
 else if(track.count>=10)track.delay=Math.max(goal,track.delay-dt*.01);
 track.starved=false;
}

export function queueRemoteTokenPosition(v,token,stamp,receivedAt){
 if(!stamp||!Number.isFinite(stamp.time)||!Number.isFinite(receivedAt))return;
 let track=v.remotePositions;
 if(track&&stamp.stream===track.stream&&(stamp.index<=track.index||stamp.time<track.sourceTime||track.final))return;
 if(track&&stamp.stream<track.stream)return;
 const step=track?stamp.time-track.sourceTime:0;
 const restart=!track||track.stream!==stamp.stream||receivedAt-track.receivedAt>IDLE||step>MAX_DELAY;
 if(restart){
  track=v.remotePositions=beginTrack(v,stamp,receivedAt,track);
  v.vx=v.vy=0;
  delete v.targetX;delete v.targetY;
 }else if(step>0){
  // Rendering may have gone idle at the last confirmed point. Time spent
  // waiting there is not a frame of travel on the newly received segment.
  if(track.starved)track.frame=Math.max(track.frame,receivedAt);
  track.time+=step;
  observe(track,step,receivedAt);
 }
 track.index=stamp.index;
 track.sourceTime=stamp.time;
 track.receivedAt=receivedAt;
 track.final=!!stamp.final;
 track.count++;
 const points=track.samples;
 const last=points.at(-1);
 // A release can acknowledge the very same pose with a new command index.
 // Keep the segment's original identity until it has actually been shown.
 if(last.time===track.time&&last.x===token.x&&last.y===token.y&&last.heading===token.lookAngle)return;
 const point={x:token.x,y:token.y,heading:token.lookAngle,time:track.time,sourceTime:stamp.time,stream:stamp.stream,index:stamp.index};
 // Coarse timestamps and a release at the last preview do not add dwell time.
 if(last.time===track.time)points[points.length-1]=point;
 else points.push(point);
 // Discard only a prefix on pathological backlog. Never join nonadjacent
 // points by a shortcut. Keep one point before the cursor for interpolation.
 while(points.length>MAX_POINTS||points.length>2&&track.time-points[0].time>MAX_SPAN){
  points.shift();
  track.cursor=Math.max(track.cursor,points[0].time);
 }
}

export function playRemoteTokenPosition(v,track,now){
 const dt=Math.max(0,now-track.frame);
 track.frame=Math.max(track.frame,now);
 const points=track.samples,tail=points.at(-1);
 const lag=now-track.origin-track.cursor-dt;
 const error=lag-track.delay;
 const warming=track.count<10&&track.delay<210;
 // At the jitter limit, catching up between bursts would repeatedly empty
 // the buffer just before the next batch. Resume correction as jitter falls.
 const saturated=track.delay>=MAX_DELAY&&error>0;
 const desired=track.final||warming||saturated||Math.abs(error)<3?1:1+clamp(error/500,-.08,.04);
 track.rate+=clamp(desired-track.rate,-dt*.0005,dt*.0005);
 const left=tail.time-track.cursor;
 let advance=Math.min(dt,150)*track.rate;
 if(!track.final&&left>0&&left-advance<BRAKE){
  // Integrate the part of this frame inside the stopping distance, also
  // when a single slow frame spans the entire braking zone.
  const brakingTime=advance-Math.max(0,left-BRAKE);
  advance=left-Math.max(0,Math.sqrt(Math.min(left,BRAKE))-brakingTime/(2*Math.sqrt(BRAKE)))**2;
 }
 // After background suspension, drop expired playback rather than racing
 // through seconds of old motion. No extrapolation and no time reversal.
 if(now-track.receivedAt>MAX_SPAN)advance=left;
 // Leave the braking distance as headroom so the next arrival doesn't undo
 // a soft stop with a jump. The adaptive target itself never exceeds 350 ms.
 track.cursor=Math.min(tail.time,Math.max(track.cursor+advance,tail.time-MAX_DELAY-BRAKE));
 while(points.length>1&&points[1].time<=track.cursor)points.shift();
 const from=points[0],to=points[1]||from;
 const t=segmentFraction(track.cursor,from.time,to.time);
 v.x=t===1?to.x:from.x+(to.x-from.x)*t;
 v.y=t===1?to.y:from.y+(to.y-from.y)*t;
 if(Number.isFinite(to.heading))v.heading=segmentHeading(from.heading??to.heading,to.heading,t);
 // Read after drawing. An event keyed by (stream,index,fraction) fires when
 // progress crosses its mark, including frames that consumed several points.
 const progress=track.progress??={};
 progress.stream=to.stream;
 progress.index=to.index;
 progress.fraction=t;
 progress.time=to.sourceTime-(1-t)*(to.time-from.time);
 if(points.length===1&&!track.final)track.starved=true;
 return points.length>1;
}

export function expireRemotePositions(visuals,now){
 for(const v of visuals.values()){
  const track=v.remotePositions;
  if(track&&now-track.receivedAt>IDLE)delete v.remotePositions;
 }
}
