import {tokenPortrait} from '../characters/appearance.js';
import {currentTokenPosition,headingStep,normalizeHeading} from './token-controls.js';
import {playRemoteTokenPosition,segmentHeading} from './motion-playback.js';
import {passageProgress} from '../vision/maneuver-sight.js';
export {queueRemoteTokenPosition} from './motion-playback.js';
import {paint,current as appearance} from '../themes/theme.js';
import {visualCombatStatus} from '../actions/action-visual-gate.js';
import {artworkSpec} from '../scene/rendering.js';
import {drawTagIcon,tagIconInfo} from '../rules/tag-icons.js';
import {formatMovement} from '../combat/combat-movement.js';
import {drawAnimatedReaction} from './token-emotes.js';

export function shortCharacterID(id){return String(id||'').slice(0,8);}
export function tokenDisplayName(token,showCharacterIDs=false){const name=token?.name||'';return showCharacterIDs&&token?.characterInstanceId?`[${shortCharacterID(token.characterInstanceId)}] ${name}`:name;}

function displayScalar(value){if(!value)return '—';if(value.type==='boolean')return value.value?'✓':'□';if(value.type==='string')return value.value===''?'—':String(value.value);return String(value.value);}

export function resourceOverlayPresentation(definition,resource,config,movementSettings){
 if(!definition||!resource||!config)return null;const current=displayScalar(resource.current),initial=displayScalar(resource.initial),prefix=config.showName?`${definition.name||config.statId}: `:'';
 if(definition.type==='boolean')return {kind:'text',text:`${definition.name||config.statId}: ${resource.current?.value?'Да':'Нет'}`,color:config.color};
 if(definition.type==='string')return {kind:'text',text:`${definition.name||config.statId}: ${current}`,color:config.color};
 if((definition.type==='number'||definition.type==='integer')&&config.mode==='bar'){const currentNumber=Number(resource.current?.value),initialNumber=Number(resource.initial?.value);if(Number.isFinite(currentNumber)&&Number.isFinite(initialNumber)&&initialNumber>0)return {kind:'bar',ratio:Math.max(0,Math.min(1,currentNumber/initialNumber)),label:config.showName?(definition.name||config.statId):'',color:config.color};}
 if(definition.movement)return {kind:'text',text:`${prefix}${formatMovement(Number(resource.current?.value),movementSettings)} / ${formatMovement(Number(resource.initial?.value),movementSettings)}`,color:config.color};
 return {kind:'text',text:`${prefix}${current} / ${initial}`,color:config.color};
}

export function truncateOverlayText(ctx,text,maxWidth){
 // Bound per-frame text measurement cost for unusually long user-defined strings.
 if(text.length>180)text=text.slice(0,180)+'…';
 if(ctx.measureText(text).width<=maxWidth)return text;
 const suffix='…';let lo=0,hi=text.length;while(lo<hi){const mid=Math.ceil((lo+hi)/2);if(ctx.measureText(text.slice(0,mid)+suffix).width<=maxWidth)lo=mid;else hi=mid-1;}return text.slice(0,lo)+suffix;
}

const NAME_HEIGHT=18,RESOURCE_ROW=22;
const labels=new WeakMap();
const buffers=new WeakMap();
function tokenBuffers(artwork){
 const work=buffers.get(artwork);
 // Only completed draws return empty buffers for reuse.
 if(work)buffers.set(artwork,null);
 return work||{candidates:new Map(),items:[],pinned:[],finals:new Map(),headings:new Map()};
}

function tokenLabel(token,name){
 let label=labels.get(token);
 if(!label||label.name!==name||label.theme!==appearance.id){
  label={name,theme:appearance.id,key:`label:${appearance.id}:${name}`,width:Math.max(16,Math.min(650,name.length*9+10))};
  labels.set(token,label);
 }
 return label;
}
function drawTokenLabel(ctx,name,x,y,width){
 ctx.font='11px system-ui';ctx.fillStyle=paint.panel+'ed';
 ctx.fillRect(x,y,width,NAME_HEIGHT);
 ctx.fillStyle=paint.text;ctx.textAlign='center';ctx.textBaseline='middle';
 ctx.fillText(name,x+width/2,y+NAME_HEIGHT/2,width);
}
// All distances are screen pixels. Never change the physical token size to fit UI.
export function tokenLabelLayout(diameter,ring=0,showName=true){
 const edge=diameter/2+ring+3;
 return {nameTop:edge,topBar:-(edge+4),bottomBar:edge+(showName?NAME_HEIGHT+2:0)+16};
}
export function resourceOverlayOffset(layout,position,slot,compactBar=false){
 const index=Math.max(1,Math.min(2,slot||1))-1;
 return position==='top'?layout.topBar-index*RESOURCE_ROW:layout.bottomBar+index*RESOURCE_ROW-(compactBar?8:0);
}
function drawResourceOverlay(ctx,item,config,definitions,display,movementSettings,layout){
 const resource=display?.resources?.[config.statId],definition=definitions?.[config.statId],presentation=resourceOverlayPresentation(definition,resource,config,movementSettings);if(!presentation)return;
 const baseY=item.y+resourceOverlayOffset(layout,config.position,config.slot,presentation.kind==='bar'&&!presentation.label);ctx.save();ctx.globalAlpha=item.alpha;ctx.font='10px system-ui';ctx.textBaseline='middle';
 if(presentation.kind==='bar'){const width=Math.max(36,Math.min(92,item.diameter)),height=7,left=item.x-width/2,y=baseY-height/2;ctx.fillStyle=paint.panel+'ed';ctx.fillRect(left-1,y-1,width+2,height+2);ctx.fillStyle=paint.raised;ctx.fillRect(left,y,width,height);ctx.fillStyle=presentation.color;ctx.fillRect(left,y,width*presentation.ratio,height);if(presentation.label){ctx.fillStyle=paint.text;ctx.textAlign='center';ctx.fillText(presentation.label,item.x,baseY-9);}}
 else{const textY=baseY+(config.position==='top'?-4:-5),text=truncateOverlayText(ctx,presentation.text,172),width=Math.max(28,Math.min(180,ctx.measureText(text).width+8));ctx.fillStyle=paint.panel+'ed';ctx.fillRect(item.x-width/2,textY-7,width,14);ctx.fillStyle=presentation.color;ctx.textAlign='center';ctx.fillText(text,item.x,textY);}ctx.restore();return true;
}

export function showsTokenEffects(display,mode){
 const names=display?.effectNames;
 if(mode==='temporary')return !!names?.temporary?.length;
 return mode==='all'&&!!(names?.temporary?.length||names?.permanent?.length);
}

const EFFECT_BADGE_TEXT_WIDTH=194,EFFECT_BADGE_ROW_HEIGHT=16,EFFECT_ICON_SIZE=13,EFFECT_ICON_COLUMN=17;
const effectBadgeLayouts=new WeakMap();
function tokenEffectBadgeLayout(ctx,names,mode){
 let layouts=effectBadgeLayouts.get(names);
 if(!layouts){layouts={};effectBadgeLayouts.set(names,layouts);}
 if(layouts[mode])return layouts[mode];

 const temporary=names.temporary||[];
 const selectedNames=mode==='all'&&names.permanent?.length?temporary.concat(names.permanent):temporary;
 let width=selectedNames.length>2?ctx.measureText(`+${selectedNames.length}`).width:0;
 const lines=selectedNames.map(name=>{
  const text=truncateOverlayText(ctx,name,EFFECT_BADGE_TEXT_WIDTH-EFFECT_ICON_COLUMN);
  width=Math.max(width,ctx.measureText(text).width+EFFECT_ICON_COLUMN);
  return {text,icon:tagIconInfo({primaryTag:names.tags?.[name]})};
 });
 return layouts[mode]={lines,width:Math.ceil(width)+10};
}

function drawTokenEffectBadge(ctx,item,top,names,mode,badges,viewport){
 ctx.font='11px system-ui';
 const {lines,width}=tokenEffectBadgeLayout(ctx,names,mode);
 const left=item.x-width/2,right=left+width,bottom=item.y+top;
 if(left>=viewport.w||right<=0||bottom<=0)return;
 const rows=Math.min(lines.length,Math.max(1,Math.floor((bottom-4)/EFFECT_BADGE_ROW_HEIGHT)));
 const visibleNames=rows<lines.length&&rows>1?rows-1:rows;
 const height=rows*EFFECT_BADGE_ROW_HEIGHT+4,y=bottom-height;
 ctx.fillStyle=paint.panel;ctx.fillRect(left,y,width,height);
 ctx.fillStyle=paint.text;ctx.textAlign='left';ctx.textBaseline='middle';
 for(let i=0;i<rows;i++){
  const middle=y+2+(i+.5)*EFFECT_BADGE_ROW_HEIGHT;
  if(i>=visibleNames){ctx.fillText(`+${lines.length-visibleNames}`,left+5,middle);continue;}
  const {text,icon}=lines[i];
  drawTagIcon(ctx,icon,left+5,middle-EFFECT_ICON_SIZE/2,EFFECT_ICON_SIZE);
  ctx.fillText(text,left+5+EFFECT_ICON_COLUMN,middle);
 }
 if(!item.history)badges.push({tokenId:item.t.id,left,top:y,right,bottom});
}

export function tokenEffectBadgeAt(badges,x,y){
 for(let i=badges.length-1;i>=0;i--){
  const badge=badges[i];
  if(x>=badge.left&&x<=badge.right&&y>=badge.top&&y<=badge.bottom)return badge.tokenId;
 }
 return '';
}

export function turnArrowGeometry(camera,viewport,token){
 const {w,h}=viewport,{scale}=camera;
 if(!(w>0&&h>0&&scale>0))return null;
 const x=(token.x-camera.x)*scale,y=(token.y-camera.y)*scale,radius=token.size*scale/2;
 const outsideX=Math.max(0,-x,x-w),outsideY=Math.max(0,-y,y-h);
 if(Math.hypot(outsideX,outsideY)<=radius)return null;
 const centerX=w/2,centerY=h/2,inset=Math.min(14,centerX/2,centerY/2);
 const dx=x-centerX,dy=y-centerY;
 const factor=1/Math.max(Math.abs(dx)/(centerX-inset),Math.abs(dy)/(centerY-inset));
 return {x:centerX+factor*dx,y:centerY+factor*dy,angle:Math.atan2(dy,dx)};
}

export function startConfirmedCombatMove(from,to,now,duration){return {fromX:from.x,fromY:from.y,toX:to.x,toY:to.y,start:now,duration,...(Number.isFinite(from.lookAngle)&&Number.isFinite(to.lookAngle)?{fromAngle:from.lookAngle,toAngle:to.lookAngle}:{})};}
export function confirmedCombatPose(move,now){
 const t=passageProgress(move,now);
 return {x:t===1?move.toX:move.fromX+(move.toX-move.fromX)*t,y:t===1?move.toY:move.fromY+(move.toY-move.fromY)*t,done:t>=1,...(Number.isFinite(move.fromAngle)?{heading:segmentHeading(move.fromAngle,move.toAngle,t)}:{})};
}

// A damped approach keeps velocity across packets without predicting a
// position the server has never accepted. Used for untimed corrections.
export function followTokenPosition(visual,token,now,delta,correct){
 const samples=visual.remotePositions?.samples;
 const last=samples?.at(-1);
 if(last&&last.x===token.x&&last.y===token.y&&last.heading===token.lookAngle)return playRemoteTokenPosition(visual,visual.remotePositions,now);
 if(samples)delete visual.remotePositions;
 if(visual.targetX!==token.x||visual.targetY!==token.y){
  const gap=now-(visual.sampleAt??now-50);
  if(correct&&(visual.x!==token.x||visual.y!==token.y)){
   // Restart on the checked straight segment without inherited lateral velocity.
   visual.vx=visual.vy=0;
   if(!correct(visual,token)){visual.x=token.x;visual.y=token.y;}
   visual.response=65;
  }
  if(!correct&&gap>0)visual.response=Math.max(65,Math.min(190,gap*1.25));
  visual.targetX=token.x;visual.targetY=token.y;visual.sampleAt=now;
 }
 const dx=visual.x-token.x,dy=visual.y-token.y;
 if(Math.abs(dx)+Math.abs(dy)<.12){
  visual.x=token.x;visual.y=token.y;visual.vx=visual.vy=0;return false;
 }
 const dt=Math.max(0,Math.min(64,delta)),omega=3/(visual.response||75),decay=Math.exp(-omega*dt);
 const vx=dx*visual.vx<0?visual.vx:0,vy=dy*visual.vy<0?visual.vy:0;
 const rx=vx+omega*dx,ry=vy+omega*dy;
 const ex=(dx+rx*dt)*decay,ey=(dy+ry*dt)*decay;
 visual.x=token.x+(dx*ex>0?ex:0);visual.y=token.y+(dy*ey>0?ey:0);
 visual.vx=dx*ex>0?(vx-omega*rx*dt)*decay:0;
 visual.vy=dy*ey>0?(vy-omega*ry*dt)*decay:0;
 return true;
}

export function followTokenHeading(visual,heading,delta,snap=false){
 if(!Number.isFinite(heading))return false;
 const step=Number.isFinite(visual.heading)?headingStep(visual.heading,heading):0;
 if(snap||Math.abs(step)<.15){visual.heading=heading;return false;}
 visual.heading=normalizeHeading(visual.heading+step*(1-Math.pow(2,-Math.max(0,Math.min(64,delta))/85)));
 return true;
}

const HEADING_WEDGE=[[8,0],[0,-3.5],[0,3.5]];
const headingWedgePath=HEADING_WEDGE.map(([x,y],i)=>`${i?'L':'M'}${x} ${y}`).join('')+'Z';
const wedge=typeof Path2D==='function'?new Path2D(headingWedgePath):null;
const headingOpacity=(hovered,alpha)=>alpha*(hovered?1:.48);

export function drawHeadingWedge(ctx,x,y,radius,heading,hovered,alpha=1,scale=1){
 if(!Number.isFinite(heading))return;
 ctx.save();ctx.translate(x,y);ctx.rotate(heading*Math.PI/180);
 if(scale!==1)ctx.scale(scale,scale);
 const base=radius/scale+3;
 ctx.globalAlpha=headingOpacity(hovered,alpha);
 ctx.fillStyle=paint.text;ctx.strokeStyle=paint.panel;ctx.lineWidth=1;
 if(wedge){
  ctx.translate(base,0);ctx.fill(wedge);ctx.stroke(wedge);
 }else{
  ctx.beginPath();
  ctx.moveTo(base+HEADING_WEDGE[0][0],HEADING_WEDGE[0][1]);
  for(let i=1;i<HEADING_WEDGE.length;i++)ctx.lineTo(base+HEADING_WEDGE[i][0],HEADING_WEDGE[i][1]);
  ctx.closePath();ctx.fill();ctx.stroke();
 }
 ctx.restore();
}

// An opaque mask lives above the map canvas, so paint eligible wedges in its
// SVG overlay. A translucent mask shares the map canvas.
export class TokenHeadingOverlay{
 draw(ctx,overlay,wedges,dpr){
  if(this.svg&&this.svg.parentNode!==overlay){this.svg.remove();this.svg=null;}
  if(!wedges?.length){
   if(this.svg?.lastChild)this.svg.replaceChildren();
   return;
  }
  if(!overlay){
   ctx.save();ctx.setTransform(dpr,0,0,dpr,0,0);
   for(const {x,y,radius,heading,hovered,alpha} of wedges)drawHeadingWedge(ctx,x,y,radius,heading,hovered,alpha);
   ctx.restore();
   return;
  }
  const ns='http://www.w3.org/2000/svg';
  if(!this.svg){
   this.svg=document.createElementNS(ns,'svg');
   this.svg.setAttribute('aria-hidden','true');
   this.svg.style.cssText='position:absolute;inset:0;width:100%;height:100%;z-index:1;pointer-events:none';
   overlay.append(this.svg);
  }
  const {svg}=this;
  svg.setAttribute('fill',paint.text);svg.setAttribute('stroke',paint.panel);
  for(const [i,{x,y,radius,heading,hovered,alpha}] of wedges.entries()){
   let path=svg.children[i];
   if(!path){path=document.createElementNS(ns,'path');path.setAttribute('d',headingWedgePath);svg.append(path);}
   path.setAttribute('transform',`translate(${x} ${y}) rotate(${heading}) translate(${radius+3} 0)`);
   path.setAttribute('opacity',String(headingOpacity(hovered,alpha)));
  }
  while(svg.children.length>wedges.length)svg.lastChild.remove();
 }
}

export function drawTokens({ctx,impactOffsets,sight,npc,npcVisible,npcDrawn,camera,viewport,dpr,tokens,index,visuals,moving,confirmedCombatMoves,correct,now=performance.now(),drag,selected,selectedCharacterId=tokens[selected]?.characterInstanceId,markedCharacters,markedTokens,wardrobe,hoveredCharacterId,queue,requestImage,artwork,delta,floorId,alpha=1,revealAlpha,outOfBounds,resourceVisible,characterDisplays={},resourceOverlays=[],resourceOverlayDefinitions={},movementSettings,initiative,combatPicks,showCharacterIDs=false,effectMode='off',effectBadges,foregroundTokenId,deferForeground,aim,hover,headingWedges,emotes}){
 const participants=initiative?.inCombat?new Set(initiative.entries?.map(e=>e.tokenId)||[]):null;
 const margin=20/camera.scale;
 const work=tokenBuffers(artwork),{candidates,items,pinned,finals,headings}=work;
 for(const t of index.query(camera.x-margin,camera.y-margin,camera.x+viewport.w/camera.scale+margin,camera.y+viewport.h/camera.scale+margin)){
  if(t.floorId===floorId)candidates.set(t.id,t);
 }
 for(const c of queue){
  if(c.token?.floorId!==floorId)continue;
  const token=tokens[c.token.id];if(!currentTokenPosition(c,token,initiative?.realtimeMoveEpoch))continue;
  const display=characterDisplays[token.characterInstanceId],blocked=!initiative?.inCombat&&(display?.combatStatus?.block||display?.movementBlocked);
  if(c.type==='final'){
   if((blocked||initiative?.maneuver)&&!c.administrativeMove)continue;
   finals.set(token.id,c.token);candidates.set(token.id,token);
  }
  if((c.type==='final'||c.type==='visionDirectionFinal')&&Number.isFinite(c.lookAngle))headings.set(token.id,c.lookAngle);
 }
 for(const id of moving)if(tokens[id]?.floorId===floorId)candidates.set(id,tokens[id]);
 for(const [id,r] of npc||[])if(r.plan.token.floorId===floorId&&tokens[id])candidates.set(id,tokens[id]);
 if(drag?.type==='token'&&tokens[drag.id]?.floorId===floorId)candidates.set(drag.id,tokens[drag.id]);
 const group=drag?.type==='tokenGroup'&&drag.floorId===floorId?drag.members:null;
 if(group)for(const id of group.keys())if(tokens[id]?.floorId===floorId)candidates.set(id,tokens[id]);
 let animating=false,hoveredId,portraitCount=0;
 const addItem=(t,v,history,checkVisibility=false)=>{
  const diameter=t.size*camera.scale,x=(v.x-camera.x)*camera.scale,y=(v.y-camera.y)*camera.scale;
  if(x+diameter/2<-20||y+diameter/2<-20||x-diameter/2>viewport.w+20||y-diameter/2>viewport.h+20||resourceVisible&&!resourceVisible(v.x,v.y,t.size/2))return;
  if(checkVisibility&&!npcVisible(t,v))return;
  const opacity=alpha*(t.hidden?.45:1)*(t.opacity??1)*(history?1:revealAlpha?.(t.id)??1);
  if(opacity>0&&npc?.has(t.id))npcDrawn?.add(t.id);
  if(!history&&hover&&opacity>0&&(hover.x-x)**2+(hover.y-y)**2<=(diameter/2)**2)hoveredId=t.id;
  const outside=!!outOfBounds?.(v.x,v.y),name=tokenDisplayName(t,showCharacterIDs);
  // Only the clicked token controls movement, vision and actions. Share the visual selection.
  const character=t.characterInstanceId;
  const fitting=!history&&wardrobe?.get(character);
  if(fitting)t={...t,appearance:fitting.appearance,asset:fitting.avatarAssetId};
  const marked=!history&&(t.id===selected||markedTokens?.has(t.id)||!!character&&(character===selectedCharacterId||markedCharacters?.has(character)));
  const highlighted=!history&&!!character&&character===hoveredCharacterId;
  if(!t.asset&&t.appearance)portraitCount++;
  items.push({t,history,x,y,diameter,outside,name,marked,highlighted,alpha:opacity,heading:v.heading});
 };
 for(const t of candidates.values()){
  const prior=visuals.get(t.id);
  const compatible=prior&&(prior.floorId===undefined||prior.floorId===t.floorId)&&(prior.transitionRevision??0)===(t.transitionRevision??0);
  const v=compatible?prior:{x:t.x,y:t.y};
  v.floorId=t.floorId;v.transitionRevision=t.transitionRevision;
  if(initiative?.inCombat&&v.remotePositions)delete v.remotePositions;
  const origin=group?.get(t.id);
  const autonomous=npc?.get(t.id),local=origin||(drag?.id===t.id&&(!autonomous||drag.moved)?drag:null),final=finals.get(t.id),passage=confirmedCombatMoves?.get(t.id);
  let pose=local||final||autonomous?.pose,heading=local?.angle??(aim?.id===t.id?aim.steering.angle:headings.get(t.id))??autonomous?.pose.heading,movingPosition=false;
  if(!local&&passage){
   pose=confirmedCombatPose(passage,now);
   heading=pose.heading??t.lookAngle;
   if(pose.done)confirmedCombatMoves.delete(t.id);
   else movingPosition=true;
  }
  if(pose){
   v.x=origin?origin.x+drag.dx:pose.x;v.y=origin?origin.y+drag.dy:pose.y;v.vx=v.vy=0;
   v.targetX=v.x;v.targetY=v.y;
   delete v.remotePositions;
  }else movingPosition=followTokenPosition(v,t,now,delta,correct);
  const turning=(!v.remotePositions||heading!==undefined)&&followTokenHeading(v,heading??t.lookAngle,delta,heading!==undefined);
  if(movingPosition||turning){animating=true;moving.add(t.id);}
  else if(local||final) moving.add(t.id); // Recheck the displaced pose on release/ACK, even outside the camera.
  else moving.delete(t.id);
  if(!compatible)visuals.set(t.id,v);
  if(!sight?.managed.has(t.id))addItem(t,v,null,autonomous&&!local&&!final);
 }
 for(const [id,r] of npc||[]){
  const {token}=r.plan;
  if(!tokens[id]&&token.floorId===floorId&&!sight?.managed.has(id))addItem(token,r.pose,r.plan,true);
 }
 if(sight?.report.floorId===floorId){
  for(const {face,pose} of sight.poses.values())addItem(face.token,pose,face);
 }
 for(const item of items){
  const {t,diameter}=item,edge=diameter*dpr;
  const portrait=!t.asset&&tokenPortrait(t,edge,portraitCount);
  item.spec=portrait||artworkSpec(t,t.asset?requestImage(`${t.asset}/token.png`,edge):null,edge);
  if(!portrait)pinned.push(item.spec.key);
  if(!item.history&&item.alpha>0&&emotes?.has(t.id)){
   item.reaction=emotes.get(t.id);
   animating=true;
  }else if(diameter>=24||item.marked){
   item.label=tokenLabel(t,item.name);
   pinned.push(item.label.key);
  }
 }
 artwork.begin(pinned);ctx.save();ctx.setTransform(dpr,0,0,dpr,0,0);
 // Crossing the label threshold can reveal hundreds of names at once.
 let labelsCreated=0;
 const paintItem=(ctx,item,collectHeadings)=>{
  const {t,x,y,diameter,spec,outside,name,reaction}=item;
  ctx.globalAlpha=item.alpha;
  const image=spec.canvas||artwork.get(spec.key,spec.w,spec.h,spec.paint),scale=diameter/spec.d,pad=spec.pad*scale;
  const offset=impactOffsets?.get(t.id);
  const shaking=offset&&offset.floorId===floorId;
  if(shaking){ctx.save();ctx.translate(offset.x,offset.y);}
  if(reaction)drawAnimatedReaction(ctx,reaction,x,y,diameter,spec,image);
  else if(image)ctx.drawImage(image,x-diameter/2-pad,y-diameter/2-pad,diameter+2*pad,diameter+2*pad);
  else{ctx.save();ctx.translate(x-diameter/2-pad,y-diameter/2-pad);ctx.scale(scale,scale);spec.paint(ctx);ctx.restore();}
  if(shaking)ctx.restore();
  const display=item.history?item.history.display:characterDisplays?.[t.characterInstanceId],status=visualCombatStatus(display),outOfCombat=!!(!item.history&&participants&&t.characterInstanceId&&!participants.has(t.id)),active=!item.history&&participants&&initiative.turnIndicator!=='none'&&initiative.active===t.id,arrow=active&&initiative.turnIndicator==='arrow';
  if(!reaction&&(status||outOfCombat)){ctx.save();ctx.beginPath();ctx.arc(x,y,diameter/2,0,Math.PI*2);ctx.clip();ctx.fillStyle=status?.color||paint.muted;ctx.globalAlpha=item.alpha*.56;ctx.fillRect(x-diameter/2,y-diameter/2,diameter,diameter);ctx.restore();}
  if(arrow){
   const tip=y-diameter/2-8;
   ctx.fillStyle='#6fdbff';ctx.strokeStyle='#13222b';ctx.lineWidth=1;
   ctx.beginPath();ctx.moveTo(x-9,tip-12);ctx.lineTo(x+9,tip-12);ctx.lineTo(x,tip);ctx.closePath();ctx.fill();ctx.stroke();
  }else if(active){ctx.beginPath();ctx.arc(x,y,diameter/2+9,0,Math.PI*2);ctx.strokeStyle='#6fdbff';ctx.lineWidth=3;ctx.stroke();}
  if(outside||item.marked&&!reaction){ctx.beginPath();ctx.arc(x,y,diameter/2+5,0,Math.PI*2);ctx.strokeStyle=outside?paint.bad:'#f6a14e';ctx.lineWidth=outside?3:2;ctx.stroke();}
  if(item.highlighted){ctx.beginPath();ctx.arc(x,y,Math.max(14,diameter/2+(item.marked||outside?13:5)),0,Math.PI*2);ctx.strokeStyle=paint.accent;ctx.lineWidth=2;ctx.stroke();}
  if(combatPicks&&!item.history&&!combatPicks.has(t.id)){
   const r=diameter/2,bx=x+r*.8,by=y-r*.8;
   ctx.save();ctx.strokeStyle=ctx.fillStyle='#ffcb86';ctx.lineWidth=2;ctx.setLineDash([4,3]);
   ctx.beginPath();ctx.arc(x,y,r+6,0,Math.PI*2);ctx.stroke();ctx.setLineDash([]);
   ctx.beginPath();ctx.arc(bx,by,9,0,Math.PI*2);ctx.fill();
   ctx.fillStyle='#29221b';ctx.fillRect(bx-4,by-1,8,2);ctx.fillRect(bx-1,by-4,2,8);ctx.restore();
  }
  const showName=diameter>=24||item.marked,ring=active&&!arrow?11:item.marked||outside?7:0,layout=tokenLabelLayout(diameter,ring,showName);
  if(arrow)layout.topBar-=20;
  if(Number.isFinite(item.heading)){
   const radius=diameter/2+ring,hovered=hoveredId===t.id;
   if(collectHeadings){
    if(item.alpha>0)headingWedges.push({id:t.id,...(item.history?{history:true}:{}),x,y,radius,heading:item.heading,hovered,alpha:item.alpha});
   }else drawHeadingWedge(ctx,x,y,radius,item.heading,hovered,item.alpha);
   layout.nameTop+=10;layout.bottomBar+=10;layout.topBar-=9;
  }
  // Keep the space around the moving portrait clear for the expression.
  if(reaction)return;
  if(showName){
   const {width,key}=item.label;
   const label=artwork.get(key,width,NAME_HEIGHT,labelsCreated>=24?null:g=>{
    labelsCreated++;
    drawTokenLabel(g,name,0,0,width);
   });
   if(label)ctx.drawImage(label,x-width/2,y+layout.nameTop);
   else drawTokenLabel(ctx,name,x-width/2,y+layout.nameTop,width);
  }
  if((status||outOfCombat)&&(diameter>=18||item.marked)){ctx.save();ctx.font='bold 11px system-ui';ctx.textAlign='center';ctx.textBaseline='middle';const text=truncateOverlayText(ctx,[status?.label,outOfCombat?'Вне боя':''].filter(Boolean).join(' · '),Math.max(70,Math.min(200,diameter+35))),width=ctx.measureText(text).width+8;ctx.fillStyle=paint.panel+'ed';ctx.fillRect(x-width/2,y-9,width,18);ctx.fillStyle=status?paint.bad:paint.text;ctx.fillText(text,x,y);ctx.restore();}
  let effectTop=layout.topBar;
  for(const config of resourceOverlays||[]){
   if(config.enabled&&drawResourceOverlay(ctx,item,config,resourceOverlayDefinitions,display,movementSettings,layout)&&config.position==='top'){
    effectTop=Math.min(effectTop,resourceOverlayOffset(layout,'top',config.slot)-16);
   }
  }
  if(effectBadges&&item.alpha>0&&showsTokenEffects(display,effectMode))drawTokenEffectBadge(ctx,item,effectTop,display.effectNames,effectMode,effectBadges,viewport);
 };
 for(const item of items){
  // The chosen observer is painted once, above the mask, with the same
  // sprite and annotations as ordinary tokens. Never switch artwork based
  // on a point-in-polygon test at the apex of a narrow cone.
  if(!item.history&&item.t.id===foregroundTokenId&&deferForeground?.(item.t,visuals.get(item.t.id),()=>{
   const {t,x,y,diameter,spec}=item,display=characterDisplays?.[t.characterInstanceId];
   const radius=Math.max(diameter/2+Math.max(24,spec.pad*diameter/spec.d),item.reaction?2.6*diameter:0);
   const nameWidth=item.label?.width??0;
   const hasResources=resourceOverlays?.some(c=>c.enabled&&display?.resources?.[c.statId]);
   const effects=showsTokenEffects(display,effectMode)?(display.effectNames.temporary?.length||0)+(effectMode==='all'?(display.effectNames.permanent?.length||0):0):0;
   const halfWidth=Math.max(radius,nameWidth/2+2,hasResources?92:0,effects?104:0,(visualCombatStatus(display)||participants&&t.characterInstanceId&&!participants.has(t.id))?105:0);
   const top=radius+(initiative?.turnIndicator==='arrow'&&initiative.active===t.id?20:0)+(hasResources?64:4)+Math.min(viewport.h,effects?effects*EFFECT_BADGE_ROW_HEIGHT+4:0);
   const bottom=radius+(hasResources?88:NAME_HEIGHT+12);
   return {left:x-halfWidth,top:y-top,width:2*halfWidth,height:top+bottom};
  },g=>paintItem(g,item)))continue;
  paintItem(ctx,item,!!headingWedges);
 }
 ctx.restore();
 candidates.clear();finals.clear();headings.clear();
 items.length=pinned.length=0;
 buffers.set(artwork,work);
 return animating;
}
