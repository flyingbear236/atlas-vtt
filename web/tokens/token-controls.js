// A single local gesture owns the heading. Angles are degrees, independent of
// camera zoom. Accumulate actual travel before changing the target heading.
export const normalizeHeading=value=>((value%360)+360)%360;
export const headingStep=(from,to)=>normalizeHeading(to-from+180)-180;

let motionSequence=0;
// A restored final can be sent on the new page's socket before fresh input.
export function resumeMotionSequence(queue){
 for(const cmd of queue){
  if(Number.isSafeInteger(cmd.motion?.gesture))motionSequence=Math.max(motionSequence,cmd.motion.gesture);
 }
}
// Capture the pose time before outbox retries, throttling or a delayed release.
// The outbox retains a value copy, never the gesture's mutable clock.
export function motionInput(g,state,final=false,formedAt){
 if(g.administrativeMove||state.initiative?.inCombat)return undefined;
 const at=formedAt??g.poseAt??g.motionStart??0;
 const clock=g.motionClock??={gesture:++motionSequence,index:0,base:state.revision||0,start:g.motionStart??at,last:0};
 clock.last=Math.max(clock.last,Math.round(at-clock.start));
 const input={gesture:clock.gesture,index:++clock.index,base:clock.base,elapsed:clock.last};
 if(final){delete g.motionClock;delete g.motionStart;}
 return input;
}
// A single unsent extremum is enough to preserve a quick look and return.
// The newest significant reversal wins under prolonged backpressure.
export function rememberTurn(g,before,angle,network){
 const direction=Math.sign(headingStep(before,angle));
 if(!direction)return;
 if(g.turnDirection&&direction!==g.turnDirection&&Math.abs(headingStep(network,before))>=3){
  g.turn={angle:before,at:g.poseAt};
 }
 g.turnDirection=direction;
}
export function cursorHeading(at,cursor,scale,previous){
 if(!cursor||Math.hypot(cursor.x-at.x,cursor.y-at.y)*scale<6)return previous;
 return normalizeHeading(Math.atan2(cursor.y-at.y,cursor.x-at.x)*180/Math.PI);
}
// Keep the latch across key releases. Stop at the displayed heading, even
// when the previous target was still being approached.
export function rpgHeading(view,at,cursor,scale,angle,radius){
 if(!cursor)return angle;
 const dx=cursor.x-at.x,dy=cursor.y-at.y;
 view.lookLocked=Math.hypot(dx,dy)*scale<=radius+(view.lookLocked?8:0);
 return view.lookLocked?angle:normalizeHeading(Math.atan2(dy,dx)*180/Math.PI);
}

// Only the extra offset is filtered, in CSS pixels. Its target depends on
// the fixed viewport centre, never on the token's projected position.
export function followRpgCamera(view,camera,viewport,at,cursor,{lead,halfLife},dt){
 const {w,h}=viewport,limit=.25*(lead/100);
 if(cursor){
  const dx=cursor.x-w/2,dy=cursor.y-h/2;
  const distance=Math.hypot(dx,dy),dead=Math.min(24,w*.08,h*.08);
  // Fraction of the way to the edge along this ray. Quadratic response
  // preserves direction on wide screens and reaches both limits at corners.
  const edge=Math.max(Math.abs(dx)*2/w,Math.abs(dy)*2/h);
  const travel=distance>dead?(distance-dead)/(distance/edge-dead):0;
  const gain=edge?2*limit*travel*travel/edge:0;
  const blend=halfLife?1-2**(-dt*1000/halfLife):1;
  const tx=dx*gain,ty=dy*gain;
  view.x+=blend*(tx-view.x);
  view.y+=blend*(ty-view.y);
  // End the redraw and viewport-save loop once the remainder is subpixel.
  if(Math.abs(tx-view.x)<.1)view.x=tx;
  if(Math.abs(ty-view.y)<.1)view.y=ty;
 }
 // A dock can shrink the map while the pointer is over the UI.
 view.x=Math.max(-w*limit,Math.min(w*limit,view.x));
 view.y=Math.max(-h*limit,Math.min(h*limit,view.y));
 const x=at.x-(w/2-view.x)/camera.scale,y=at.y-(h/2-view.y)/camera.scale;
 if(camera.x===x&&camera.y===y)return false;
 camera.x=x;camera.y=y;
 return true;
}
export function movementHeading(steering,at,scale,enabled){
 if(!enabled){steering.anchorX=at.x;steering.anchorY=at.y;steering.target=steering.angle;return;}
 const dx=at.x-steering.anchorX,dy=at.y-steering.anchorY;
 if(Math.hypot(dx,dy)*scale<8)return;
 steering.target=normalizeHeading(Math.atan2(dy,dx)*180/Math.PI);
 steering.anchorX=at.x;steering.anchorY=at.y;
}
export function steeringState(at,angle){return {anchorX:at.x,anchorY:at.y,angle,target:angle};}
export function smoothHeading(steering,dt,halfLife=40){
 const d=headingStep(steering.angle,steering.target);
 const cap=900*dt;
 if(Math.abs(d)<.15||!halfLife){steering.angle=steering.target;return false;}
 steering.angle=normalizeHeading(steering.angle+Math.max(-cap,Math.min(cap,d*(1-Math.pow(2,-dt*1000/halfLife)))));
 return true;
}
// The observer's heading belongs to the same projection as its polygon.
export function confirmedLookHeading(token,eye){
 const angle=eye?.id===token?.id&&Number.isFinite(eye?.heading)?eye.heading:token?.lookAngle;
 return Number.isFinite(angle)?normalizeHeading(angle):0;
}
// Settling commits the angle without relinquishing local cursor control.
export function commitAimHeading(aim,enqueue){
 const angle=normalizeHeading(aim.steering.angle);
 if(!aim.sent&&Math.abs(headingStep(aim.start,angle))<=.01)return false;
 if(!enqueue(angle))return false;
 aim.start=angle;aim.network=angle;aim.sent=false;
 return true;
}
// A reliable final can still be waiting for its receipt after a portal jump.
export function currentTokenPosition(command,token,realtimeMoveEpoch=0){
 return !!token&&command.token?.id===token.id&&command.token.floorId===token.floorId&&
  (command.expectedTransitionRevision==null||command.expectedTransitionRevision===(token.transitionRevision||0))&&
  (command.type!=='final'&&command.type!=='visionDirectionFinal'||command.administrativeMove||(command.realtimeMoveEpoch||0)===realtimeMoveEpoch);
}

// Cut directly to the exit. Preserve the on-screen anchor unless the user
// panned away from the token, in which case put it back in the middle.
export function transitionView(camera,viewport,at,target){
 const w=viewport.w/camera.scale,h=viewport.h/camera.scale;
 const x=at.x-camera.x,y=at.y-camera.y,visible=x>=0&&x<=w&&y>=0&&y<=h;
 const left=target.x-(visible?x:w/2),top=target.y-(visible?y:h/2);
 return {left,top,right:left+w,bottom:top+h};
}

export function keyboardDirection(keys){const x=Number(keys.has('KeyD'))-Number(keys.has('KeyA')),y=Number(keys.has('KeyS'))-Number(keys.has('KeyW')),length=Math.hypot(x,y);return length?{x:x/length,y:y/length}:null;}
// Mouse drag always supports manual rotation. Keyboard drafts use the wheel
// only with cursor-follow disabled, so the next WASD frame cannot overwrite it.
export function combatWheelHeading(gesture,following,heading,delta){
 if(gesture!=='move'&&(gesture!=='keys'||following))return null;
 return normalizeHeading(heading+Math.sign(delta)*5);
}
export function controlHints({combat,paid,cone,rpg,following,camera,gesture,pending,invalid}){
 if(pending)return {label:'Ожидание',keys:[],tone:'pending'};
 const look=cone?[['Shift',following?'Взгляд вкл.':'Взгляд выкл.',following]]:[];
 const cam=rpg?[['C',camera?'Камера вкл.':'Камера выкл.',camera]]:[];
 if(gesture==='look')return {label:invalid?'Поворот недоступен':'Поворот',keys:[['ЛКМ ↑','готово'],['Esc','отмена']],tone:invalid?'error':'plan'};
 if(combat&&gesture==='keys')return {label:invalid?'Манёвр недоступен':'WASD',keys:[...look,...(cone&&!following?[['Колесо','поворот']]:[]),['Enter / ЛКМ','готово'],['Esc','отмена']],tone:invalid?'error':'plan'};
 if(combat&&gesture==='move')return {label:invalid?'Манёвр недоступен':'Маршрут',keys:[...(cone?[['Колесо','поворот']]:[]),['ЛКМ ↑','готово'],['Esc','отмена']],tone:invalid?'error':'plan'};
 if(combat&&paid)return {label:'Бой',keys:[['WASD','маршрут'],...look,...(cone?[['Shift + ЛКМ','поворот']]:[])],tone:'neutral'};
 return {label:rpg?'RPG':combat?'Бой':gesture==='move'?'Перемещение':'Мышь',keys:[...(rpg?[]:[['WASD',combat?'маршрут':'идти']]),...look,...cam,...(rpg?[['Esc','выход']]:[])],tone:rpg?'rpg':'neutral'};
}
