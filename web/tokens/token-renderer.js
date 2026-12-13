import {currentTokenPosition} from './token-controls.js';
import {paint,current as appearance} from '../themes/theme.js';
import {visualCombatStatus} from '../actions/action-visual-gate.js';
import {artworkSpec} from '../scene/rendering.js';
import {formatMovement} from '../combat/combat-movement.js';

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

const EFFECT_BADGE_TEXT_WIDTH=194,EFFECT_BADGE_ROW_HEIGHT=16;
const effectBadgeLayouts=new WeakMap();
function tokenEffectBadgeLayout(ctx,names,mode){
 let layouts=effectBadgeLayouts.get(names);
 if(!layouts){layouts={};effectBadgeLayouts.set(names,layouts);}
 if(layouts[mode])return layouts[mode];

 const temporary=names.temporary||[];
 const selectedNames=mode==='all'&&names.permanent?.length?temporary.concat(names.permanent):temporary;
 let width=selectedNames.length>2?ctx.measureText(`+${selectedNames.length}`).width:0;
 const lines=selectedNames.map(name=>{
  const text=truncateOverlayText(ctx,name,EFFECT_BADGE_TEXT_WIDTH);
  width=Math.max(width,ctx.measureText(text).width);
  return text;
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
  const line=i<visibleNames?lines[i]:`+${lines.length-visibleNames}`;
  ctx.fillText(line,left+5,y+2+(i+.5)*EFFECT_BADGE_ROW_HEIGHT);
 }
 badges.push({tokenId:item.t.id,left,top:y,right,bottom});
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
export function confirmedCombatPose(move,now){const t=move.duration>0?Math.max(0,Math.min(1,(now-move.start)/move.duration)):1;return {x:move.fromX+(move.toX-move.fromX)*t,y:move.fromY+(move.toY-move.fromY)*t,done:t>=1,...(Number.isFinite(move.fromAngle)?{heading:((move.fromAngle+((move.toAngle-move.fromAngle+540)%360-180)*t)%360+360)%360}:{})};}
export function drawTokens({ctx,camera,viewport,dpr,tokens,index,visuals,moving,confirmedCombatMoves,now=performance.now(),drag,selected,queue,requestImage,artwork,delta,floorId,alpha=1,revealAlpha,outOfBounds,resourceVisible,characterDisplays={},resourceOverlays=[],resourceOverlayDefinitions={},movementSettings,initiative,showCharacterIDs=false,impactOffsets,effectMode='off',effectBadges,foregroundTokenId,deferForeground}){
 const participants=initiative?.inCombat?new Set(initiative.entries?.map(e=>e.tokenId)||[]):null;
 const margin=20/camera.scale;
 const candidates=new Map(index.query(camera.x-margin,camera.y-margin,camera.x+viewport.w/camera.scale+margin,camera.y+viewport.h/camera.scale+margin).filter(t=>t.floorId===floorId).map(t=>[t.id,t]));
 const finals=new Map();
 for(const c of queue){
  if(c.type!=='final'||c.token.floorId!==floorId)continue;
  const token=tokens[c.token.id];if(!currentTokenPosition(c,token))continue;
  finals.set(token.id,c.token);candidates.set(token.id,token);
 }
 for(const id of moving)if(tokens[id]?.floorId===floorId)candidates.set(id,tokens[id]);if(drag?.type==='token'&&tokens[drag.id]?.floorId===floorId)candidates.set(drag.id,tokens[drag.id]);
 const items=[];let animating=false;
 for(const t of candidates.values()){
  const v=visuals.get(t.id)||{x:t.x,y:t.y},final=finals.get(t.id);if(drag?.id===t.id){v.x=drag.x;v.y=drag.y;}else if(confirmedCombatMoves?.has(t.id)){const at=confirmedCombatPose(confirmedCombatMoves.get(t.id),now);v.x=at.x;v.y=at.y;if(at.done){confirmedCombatMoves.delete(t.id);moving.delete(t.id);}else{animating=true;moving.add(t.id);}}else if(final){v.x=final.x;v.y=final.y;}else{const a=Math.min(1,delta/70);v.x+=(t.x-v.x)*a;v.y+=(t.y-v.y)*a;if(Math.abs(t.x-v.x)+Math.abs(t.y-v.y)>.1){animating=true;moving.add(t.id);}else{v.x=t.x;v.y=t.y;moving.delete(t.id);}}
  visuals.set(t.id,v);const diameter=t.size*camera.scale,x=(v.x-camera.x)*camera.scale+(impactOffsets?.get(t.id)||0),y=(v.y-camera.y)*camera.scale;if(x+diameter/2<0||y+diameter/2<0||x-diameter/2>viewport.w||y-diameter/2>viewport.h||resourceVisible&&!resourceVisible(v.x,v.y,t.size/2))continue;
  const bitmap=t.asset?requestImage(`${t.asset}/token.png`,diameter*dpr):null,spec=artworkSpec(t,bitmap,diameter*dpr),outside=!!outOfBounds?.(v.x,v.y),name=tokenDisplayName(t,showCharacterIDs);items.push({t,x,y,diameter,spec,outside,name,alpha:alpha*(t.hidden?.45:1)*(t.opacity??1)*(revealAlpha?.(t.id)??1)});
 }
 artwork.begin(items.flatMap(i=>i.diameter>=24||i.t.id===selected?[i.spec.key,`label:${appearance.id}:${i.name}`]:[i.spec.key]));ctx.save();ctx.setTransform(dpr,0,0,dpr,0,0);
 const paintItem=(ctx,item)=>{const {t,x,y,diameter,spec,outside,name}=item;ctx.globalAlpha=item.alpha;const image=artwork.get(spec.key,spec.w,spec.h,spec.paint),scale=diameter/spec.d,pad=spec.pad*scale;if(image)ctx.drawImage(image,x-diameter/2-pad,y-diameter/2-pad,diameter+2*pad,diameter+2*pad);else{ctx.save();ctx.translate(x-diameter/2-pad,y-diameter/2-pad);ctx.scale(scale,scale);spec.paint(ctx);ctx.restore();}
  const display=characterDisplays?.[t.characterInstanceId],status=visualCombatStatus(display),outOfCombat=!!(participants&&t.characterInstanceId&&!participants.has(t.id)),active=participants&&initiative.turnIndicator!=='none'&&initiative.active===t.id;
  if(status||outOfCombat){ctx.save();ctx.beginPath();ctx.arc(x,y,diameter/2,0,Math.PI*2);ctx.clip();ctx.fillStyle=status?.color||paint.muted;ctx.globalAlpha=item.alpha*.56;ctx.fillRect(x-diameter/2,y-diameter/2,diameter,diameter);ctx.restore();}
  if(active){ctx.beginPath();ctx.arc(x,y,diameter/2+9,0,Math.PI*2);ctx.strokeStyle=paint.warning;ctx.lineWidth=3;ctx.stroke();}
  if(t.id===selected||outside){ctx.beginPath();ctx.arc(x,y,diameter/2+5,0,Math.PI*2);ctx.strokeStyle=outside?paint.bad:paint.accent;ctx.lineWidth=outside?3:2;ctx.stroke();}
  const showName=diameter>=24||t.id===selected,layout=tokenLabelLayout(diameter,active?11:t.id===selected||outside?7:0,showName);
  if(showName){const width=Math.max(16,Math.min(650,name.length*9+10)),label=artwork.get(`label:${appearance.id}:${name}`,width,NAME_HEIGHT,g=>{g.font='11px system-ui';g.fillStyle=paint.panel+'ed';g.fillRect(0,0,width,NAME_HEIGHT);g.fillStyle=paint.text;g.textAlign='center';g.textBaseline='middle';g.fillText(name,width/2,NAME_HEIGHT/2);});if(label)ctx.drawImage(label,x-width/2,y+layout.nameTop);else{ctx.font='11px system-ui';ctx.fillStyle=paint.text;ctx.textAlign='center';ctx.textBaseline='middle';ctx.fillText(name,x,y+layout.nameTop+NAME_HEIGHT/2);}}
  if((status||outOfCombat)&&(diameter>=18||t.id===selected)){ctx.save();ctx.font='bold 11px system-ui';ctx.textAlign='center';ctx.textBaseline='middle';const text=truncateOverlayText(ctx,[status?.label,outOfCombat?'Вне боя':''].filter(Boolean).join(' · '),Math.max(70,Math.min(200,diameter+35))),width=ctx.measureText(text).width+8;ctx.fillStyle=paint.panel+'ed';ctx.fillRect(x-width/2,y-9,width,18);ctx.fillStyle=status?paint.bad:paint.text;ctx.fillText(text,x,y);ctx.restore();}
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
  if(item.t.id===foregroundTokenId&&deferForeground?.(item.t,visuals.get(item.t.id),()=>{
   const {t,x,y,diameter,spec,name}=item,display=characterDisplays?.[t.characterInstanceId];
   const radius=diameter/2+Math.max(14,spec.pad*diameter/spec.d);
   const nameWidth=diameter>=24||t.id===selected?Math.max(16,Math.min(650,name.length*9+10)):0;
   const hasResources=resourceOverlays?.some(c=>c.enabled&&display?.resources?.[c.statId]);
   const effects=showsTokenEffects(display,effectMode)?(display.effectNames.temporary?.length||0)+(effectMode==='all'?(display.effectNames.permanent?.length||0):0):0;
   const halfWidth=Math.max(radius,nameWidth/2+2,hasResources?92:0,effects?104:0,(visualCombatStatus(display)||participants&&t.characterInstanceId&&!participants.has(t.id))?105:0);
   const top=radius+(hasResources?64:4)+Math.min(viewport.h,effects?effects*EFFECT_BADGE_ROW_HEIGHT+4:0);
   const bottom=radius+(hasResources?88:NAME_HEIGHT+12);
   return {left:x-halfWidth,top:y-top,width:2*halfWidth,height:top+bottom};
  },g=>paintItem(g,item)))continue;
  paintItem(ctx,item);
 }
 ctx.restore();return animating;
}
