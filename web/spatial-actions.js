import {formatDistance,settingsOf} from './map-tools.js';

// Scene coordinates are independent of zoom; compare physical meters using the
// same tolerance as the server. Missing calibration only blocks spatial rules.
export function spatialTargetStatus(source,target,settings,rangeMeters=null,required=false){
 const factor=settings?.calibration?.metersPerUnit;
 if(!source||!target||!(factor>0))return {allowed:!required,label:'Масштаб не задан',meters:null};
 const world=Math.hypot(target.x-source.x,target.y-source.y),meters=world*factor;
 return {allowed:rangeMeters==null||meters<=rangeMeters+1e-9,label:formatDistance(world,settings),meters};
}
export function drawAreaCircle(ctx,x,y,r,color,scale,hidden=false){
 if(!Number.isFinite(r)||r<=0)return;
 ctx.save();ctx.beginPath();ctx.arc(x,y,r,0,Math.PI*2);ctx.strokeStyle=color;ctx.fillStyle=color;const alpha=ctx.globalAlpha;ctx.globalAlpha=alpha*(hidden ? .09 : .18);ctx.fill();ctx.globalAlpha=alpha;ctx.lineWidth=1.5/scale;if(hidden)ctx.setLineDash([6/scale,4/scale]);ctx.stroke();ctx.restore();
}
export function drawSceneAreas(ctx,state,camera,floor,view){
 const factor=settingsOf(state).calibration?.metersPerUnit;if(!(factor>0))return;
 for(const a of state?.areas||[]){if(a.floorId!==floor)continue;const r=a.radiusMeters/factor,x=a.center.x,y=a.center.y;if(x+r<view.left||x-r>view.right||y+r<view.top||y-r>view.bottom)continue;drawAreaCircle(ctx,x,y,r,a.color,camera.scale,!a.visible);}
}
