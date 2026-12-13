import {assetLocked,elementIntersectsView} from './scene-content.js';

export function editableAsset(state,e,floorId){const l=state?.layers?.[e?.layerId];return !!(e&&e.floorId===floorId&&e.visible&&e.opacity>0&&!assetLocked(state,e)&&l?.visible&&l.opacity>0);}
export function assetsInArea(state,floorId,a,b){const view={left:Math.min(a.x,b.x),top:Math.min(a.y,b.y),right:Math.max(a.x,b.x),bottom:Math.max(a.y,b.y)};return Object.values(state.elements||{}).filter(e=>editableAsset(state,e,floorId)&&elementIntersectsView(e,view)).map(e=>e.id);}
export function groupBounds(elements){let left=Infinity,top=Infinity,right=-Infinity,bottom=-Infinity;for(const {transform:t} of elements){const angle=t.rotation*Math.PI/180,c=Math.cos(angle),s=Math.sin(angle),x=t.x+t.width/2,y=t.y+t.height/2,w=(Math.abs(c)*t.width+Math.abs(s)*t.height)/2,h=(Math.abs(s)*t.width+Math.abs(c)*t.height)/2;left=Math.min(left,x-w);right=Math.max(right,x+w);top=Math.min(top,y-h);bottom=Math.max(bottom,y+h);}return {left,top,right,bottom,x:(left+right)/2,y:(top+bottom)/2};}
export function transformGroup(elements,pivot,dx=0,dy=0,degrees=0){const a=degrees*Math.PI/180,c=Math.cos(a),s=Math.sin(a);return elements.map(e=>{const t=e.transform,x=t.x+t.width/2-pivot.x,y=t.y+t.height/2-pivot.y;return {id:e.id,transform:{...t,x:pivot.x+x*c-y*s-t.width/2+dx,y:pivot.y+x*s+y*c-t.height/2+dy,rotation:((t.rotation+degrees)%360+360)%360}};});}

// Physical keys keep the shortcuts identical in Cyrillic and Latin layouts.
export function assetShortcut(event){if(!(event.ctrlKey||event.metaKey)||event.altKey||event.shiftKey)return '';return event.code==='KeyC'?'copy':event.code==='KeyV'?'paste':'';}
export function updateAssetArea(gesture,point,scale){gesture.current=point;gesture.moved=gesture.moved||Math.hypot(point.x-gesture.start.x,point.y-gesture.start.y)*scale>=4;}
export function finishAssetArea(state,floorId,gesture){const ids=new Set(gesture.base);if(gesture.moved){for(const id of assetsInArea(state,floorId,gesture.start,gesture.current))ids.add(id);}else if(gesture.hit){if(ids.has(gesture.hit))ids.delete(gesture.hit);else ids.add(gesture.hit);}return ids;}
