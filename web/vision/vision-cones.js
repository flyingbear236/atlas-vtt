import {polygonContains,radialContour,visionGeometryIndex} from './vision-prediction.js';
import {visionMaskIndex} from './vision.js';

// Keep only the current projection. Camera changes never invalidate world paths.
const paths=new WeakMap(),clips=new WeakMap(),entries=new WeakMap(),visibility=new WeakMap();
function closedPath(points){
 if(!points||points.length<3)return null;
 const path=new Path2D();
 path.moveTo(points[0].x,points[0].y);
 for(let i=1;i<points.length;i++)path.lineTo(points[i].x,points[i].y);
 path.closePath();
 return path;
}
function clipPath(mask){
 let path=clips.get(mask);
 if(!path){path=closedPath(mask);clips.set(mask,path);}
 return path;
}
function visibleMask(lens,at,vision){
 const {masks,predictionClips}=vision;
 const last=visibility.get(lens);
 if(last&&last.x===at.x&&last.y===at.y&&last.masks===masks&&last.clips===predictionClips)return last.index;
 const index=visionMaskIndex(vision,at.x,at.y);
 visibility.set(lens,{x:at.x,y:at.y,masks,clips:predictionClips,index});
 return index;
}
function conePath(lens,at,heading,geometry){
 if(lens.angle>=360)heading=0;
 const last=paths.get(lens);
 if(last&&last.x===at.x&&last.y===at.y&&last.heading===heading&&last.geometry===geometry)return last.path;
 const index=visionGeometryIndex(geometry);
 let path=null;
 if(index!==undefined&&!geometry.smoke?.some(poly=>polygonContains(poly,at))){
  path=closedPath(radialContour(at,lens.radius,lens.angle,heading,index,false,lens.shapeMode,lens.nearRadius,lens.shapeOffset));
 }
 paths.set(lens,{x:at.x,y:at.y,heading,geometry,path});
 return path;
}

export function updateConeView(previous,next){
 if(!next)return previous;
 return next.reuseGeometry?{...next,geometry:previous?.geometry}:next;
}

export function drawVisionCones(ctx,{view,vision,gm,selected,tokens,visuals,sight,npc,drag,camera,right,bottom,isPlayerToken}){
 if(!view||!vision||view.floorId!==vision.floorId)return false;
 const passage=sight?.report?.cones;
 let lenses=entries.get(view);
 if(!lenses||lenses.passage!==passage){
  lenses={passage,items:Object.entries(passage?{...passage,...view.lenses}:view.lenses)};
  entries.set(view,lenses);
 }
 if(!lenses.items.length)return false;
 const geometry=gm?view.geometry:vision.predictionGeometryPublic&&vision.predictionGeometry;
 if(gm&&!geometry)return false;
 // The combat guide moves while the actual sprite stays at the start.
 // Use its constrained endpoint only for the GM's local overlay.
 const preview=gm&&drag?.type==='token'&&drag.combat&&drag.floorId===view.floorId&&(drag.moved||drag.blockedPreview)?drag:null;
 let previewDrawn=false;
 ctx.save();
 ctx.fillStyle='rgba(78,225,137,.075)';
 ctx.strokeStyle='rgba(77,237,148,.78)';
 ctx.lineWidth=1.5/camera.scale;
 ctx.lineJoin='round';
 for(const [id,lens] of lenses.items){
  const history=sight?.poses.get(id),token=history?.face.token||tokens[id]||npc?.get(id)?.plan.token;
  if(!token||token.floorId!==view.floorId||token.opacity===0||!(lens.radius>0&&lens.angle>0))continue;
  if(!(gm&&id===selected)&&!(history&&passage?.[id])&&!isPlayerToken(token))continue;
  if(sight?.managed.has(id)&&!history)continue;
  const at=preview?.id===id?preview:history?.pose||visuals.get(id)||npc?.get(id)?.pose||token;
  if(at.x+lens.radius<camera.x||at.y+lens.radius<camera.y||at.x-lens.radius>right||at.y-lens.radius>bottom)continue;
  let mask,clip;
  if(!gm){
   // Never infer a new observer. In strict/private scenes use the visible
   // envelope itself as the occluder, just like restricted local prediction.
   const i=visibleMask(lens,at,vision);
   if(i<0)continue;
   mask=vision.masks[i];clip=vision.predictionClips?.[i];
  }
  const path=conePath(lens,at,at.heading??at.angle??token.lookAngle??0,geometry||mask);
  if(!path)continue;
  if(mask){ctx.save();ctx.clip(clipPath(mask));if(clip)ctx.clip(clipPath(clip));}
  ctx.fill(path);ctx.stroke(path);
  if(at===preview)previewDrawn=true;
  if(mask)ctx.restore();
 }
 ctx.restore();
 return previewDrawn;
}
