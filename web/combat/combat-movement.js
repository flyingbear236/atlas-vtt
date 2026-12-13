import {obstacleIntersections,obstacleIntersectionParameter} from '../map/obstacle-collision.js';
import {canMoveTokenSegment} from '../map/movement-geometry.js';
import {settingsOf,METERS_PER_UNIT} from '../map/map-tools.js';

export function movementLimited(state){const v=state?.initiative;return !!(v?.inCombat&&v.movementResource&&!v.movementPolicy?.disabled);}
const movementNumber=new Intl.NumberFormat('ru-RU',{maximumFractionDigits:4});
export function formatMovement(mm,settings){const unit=settings?.unit||'m',n=mm/1000/(METERS_PER_UNIT[unit]||1);return `${movementNumber.format(n)} ${{m:'м',cm:'см',ft:'фт'}[unit]||'м'}`;}
export function movementCost(from,to,scale){const mm=Math.hypot(to.x-from.x,to.y-from.y)*scale*1000;return scale>0&&Number.isFinite(mm)&&mm<=Number.MAX_SAFE_INTEGER?(from.x===to.x&&from.y===to.y?0:Math.max(1,Math.ceil(mm-1e-9))):null;}
// The server sends exact rational derived values as strings and literal numbers as numbers.
export function scaledMovementCost(distance,multiplier=1){
 if(distance===null||!Number.isSafeInteger(distance)||distance<0)return null;
 if(multiplier===1||multiplier==='1')return distance;
 const raw=String(multiplier),fraction=/^(\d+)\/(\d+)$/.exec(raw),decimal=/^(\d+)(?:\.(\d+))?(?:e([+-]?\d+))?$/i.exec(raw);
 let numerator,denominator;
 if(fraction){if(raw.length>100)return null;numerator=BigInt(fraction[1]);denominator=BigInt(fraction[2]);}
 else if(decimal){const digits=decimal[2]||'',exponent=Number(decimal[3]||0)-digits.length;if(raw.length>100||Math.abs(exponent)>100)return null;numerator=BigInt(decimal[1]+digits);denominator=1n;if(exponent>=0)numerator*=10n**BigInt(exponent);else denominator=10n**BigInt(-exponent);}
 else return null;
 if(denominator<=0n)return null;
 const result=(BigInt(distance)*numerator+denominator-1n)/denominator;
 return result<=BigInt(Number.MAX_SAFE_INTEGER)?Number(result):null;
}
export function paidTurn(state){return !!(state?.initiative?.inCombat&&state.initiative.turnCost?.enabled);}
export function headingDelta(from,to){return (to-from+540)%360-180;}
export function turnCharge(maximum,from,to,percent){
 const text=String(percent),parts=/^(\d+)\/(\d+)$/.exec(text),rate=parts?Number(parts[1])/Number(parts[2]):Number(percent);
 if(!Number.isSafeInteger(maximum)||maximum<0||percent==null||!Number.isFinite(rate)||rate<0||!Number.isFinite(from)||!Number.isFinite(to))return null;
 const degrees=Math.abs(headingDelta(from,to)),raw=maximum*rate*degrees/500;
 return degrees===0||rate===0?0:Number.isFinite(raw)&&raw<=Number.MAX_SAFE_INTEGER?Math.max(1,Math.ceil(raw-1e-9)):null;
}
export function movementContext(state,token){const v=state.initiative;return {turn:v.movementTurn||v.turnId,resource:v.movementResource||'',from:{x:token.x,y:token.y},fromAngle:token.lookAngle||0,geometryRevision:state.floors?.[token.floorId]?.geometryRevision||0,scale:settingsOf(state).calibration?.metersPerUnit||0,...(Number.isSafeInteger(state.registryRevision)?{registryRevision:state.registryRevision}:{})};}
export function movementContextValid(state,drag,floorId){const token=state?.tokens?.[drag.id],m=drag.combat,v=state?.initiative;return !!(v?.inCombat&&token&&m&&drag.sceneId===state.scene?.id&&token.floorId===drag.floorId&&floorId===drag.floorId&&token.x===m.from.x&&token.y===m.from.y&&(!paidTurn(state)||(token.lookAngle||0)===(m.fromAngle||0))&&(v.movementTurn||v.turnId)===m.turn&&(v.movementResource||'')===m.resource&&(state.floors?.[drag.floorId]?.geometryRevision||0)===m.geometryRevision&&(settingsOf(state).calibration?.metersPerUnit||0)===m.scale&&(m.registryRevision===undefined||m.registryRevision===state.registryRevision));}
export function movementPreviewKey(drag){return JSON.stringify([drag.id,drag.floorId,drag.combat?.turn,drag.combat?.geometryRevision,drag.combat?.registryRevision,drag.x,drag.y,drag.angle,!!drag.ignoreObstacles]);}
// A complete guide is the only permission to skip an authoritative preview.
// Clipped area contours can depend on hidden geometry: use the disk as a
// broad-phase bound, then defer ambiguous intersections to the server.
export function movementCrossingPlan(state,drag){
 const from=drag.combat.from,to=drag;
 if(from.x===to.x&&from.y===to.y)return {needed:false};
 const exact=()=>({needed:true,reusable:false,key:movementPreviewKey(drag)});
 const walls=state.movementWalls,areas=state.movementAreas;
 const covered=guide=>guide?.complete===true&&(!guide.region||[from,to].every(p=>p.x>=guide.region.left&&p.x<=guide.region.right&&p.y>=guide.region.top&&p.y<=guide.region.bottom));
 if((!drag.ignoreObstacles&&!covered(walls))||!covered(areas))return exact();
 const edges=drag.ignoreObstacles?[]:obstacleIntersections(walls.edges,from,to);
 const hits=[],areaMarkers=[];const scale=drag.combat.scale;
 if(scale>0)for(const area of areas.areas||[]){
  const r=area.radiusMeters/scale;if(!(r>0&&r<=1e8))continue;
  const {x,y}=area.center,dx=to.x-from.x,dy=to.y-from.y;
  const length=dx*dx+dy*dy,t=length>0?Math.max(0,Math.min(1,((x-from.x)*dx+(y-from.y)*dy)/length)):0;
  const nearest=Math.hypot(from.x+t*dx-x,from.y+t*dy-y),origin=Math.hypot(from.x-x,from.y-y)*scale;
  // Cross-language rounding around tangencies/membership must never suppress
  // a possible effect or reuse an incorrect hit set.
  const epsilon=1e-8*Math.max(1,r,Math.abs(x),Math.abs(y),Math.abs(from.x),Math.abs(from.y),Math.abs(to.x),Math.abs(to.y));
  if(nearest>r+epsilon)continue;
  if(area.clipped)return exact();
  if(Math.abs(origin-(area.radiusMeters+1e-9))<=epsilon*scale)return exact();
  if(origin<area.radiusMeters+1e-9)continue;
  if(Math.abs(nearest-r)<=epsilon)return exact();
  hits.push(area.id);
  // Entry into an unclipped disk. The broad phase above rejects ambiguous
  // tangencies; a clipped or private source never gets a guessed location.
  const projection=((x-from.x)*dx+(y-from.y)*dy)/length;
  const perpendicular=Math.hypot(from.x+projection*dx-x,from.y+projection*dy-y);
  const entry=projection-Math.sqrt(Math.max(0,r*r-perpendicular*perpendicular)/length);
  areaMarkers.push({t:Math.max(0,Math.min(1,entry)),kind:'area'});
 }
 if(!edges.length&&!hits.length)return {needed:false};
 if(edges.length+hits.length>128)return exact();
 const markers=[...areaMarkers];
 for(const edge of edges){const t=obstacleIntersectionParameter(edge,from,to);if(t!==null)markers.push({t,kind:'wall'});}
 markers.sort((a,b)=>a.t-b.t);
 // Shared vertices and coincident sources need only one visual marker.
 const unique=markers.filter((m,i)=>!i||Math.abs(m.t-markers[i-1].t)>1e-8);
 return {needed:true,reusable:true,key:JSON.stringify([edges,hits]),markers:unique};
}

// Accept a late reply if its evaluated inputs (the crossed sources and the
// drag generation) still match, even though the mouse endpoint has changed.
export function acceptMovementCrossingPreview(state,drag,request,message){
 if(request.generation!==(drag.crossingGeneration||0))return false;
 const plan=movementCrossingPlan(state,drag),exact=request.key===movementPreviewKey(drag);
 const reusable=request.reusable&&plan.reusable&&request.planKey===plan.key&&!!message.result?.model&&(!message.reason||message.reason==='Недостаточно ресурса перемещения');
 if(!exact&&!reusable)return false;
 if(exact)drag.crossingPreview={key:request.key,result:message.result,reason:message.reason};
 if(reusable)drag.crossingModel={key:plan.key,result:message.result};
 return true;
}

export function movementStatus(state,drag,snapshot,floorId){
 const m=drag.combat,v=state?.initiative,token=state?.tokens?.[drag.id],settings=settingsOf(state),to={x:drag.x,y:drag.y},limited=movementLimited(state),paid=paidTurn(state),metered=limited||paid;
 const moved=m.from.x!==to.x||m.from.y!==to.y,turned=Number.isFinite(drag.angle)&&Math.abs(headingDelta(m.fromAngle||0,drag.angle))>.000001;
 const distance=movementCost(m.from,to,m.scale),ownSnapshot=snapshot?.characterId===token?.characterInstanceId?snapshot:null,resource=ownSnapshot?.effective?.resources?.[v?.movementResource];
 const plan=movementCrossingPlan(state,drag),exact=plan.needed&&drag.crossingPreview?.key===movementPreviewKey(drag)?drag.crossingPreview:null;
 const cached=plan.needed&&plan.reusable&&drag.crossingModel?.key===plan.key?drag.crossingModel:null;
 const model=exact?.result?.model||cached?.result?.model;
 const current=resource?.current?.value,maximum=model?.maximum??resource?.initial?.value;
 const remaining=model?.remaining??(Number.isSafeInteger(current)&&Number.isSafeInteger(maximum)?Math.max(0,Math.min(current,maximum)):null);
 const move=limited&&moved?scaledMovementCost(distance,model?.multiplier??ownSnapshot?.effective?.statValues?.[`stat.${v?.movementResource}.cost_multiplier`]??1):0;
 const rotation=paid&&turned?turnCharge(maximum,m.fromAngle||0,drag.angle,model?.turnPercent??ownSnapshot?.effective?.statValues?.[`stat.${v?.movementResource}.turn_cost_percent`]):0;
 let cost=move!==null&&rotation!==null&&Number.isSafeInteger(move+rotation)?move+rotation:null;
 // A reusable model is only useful where the local arithmetic is valid.
 // Exact responses retain the authoritative rounded amount.
 const reuse=!!cached&&!!model&&cost!==null;
 const preview=exact||(reuse?cached:null);
 if(exact&&Number.isSafeInteger(exact.result?.cost)&&(!exact.reason||exact.result?.model||exact.reason==='Недостаточно ресурса перемещения'))cost=exact.result.cost;
 let reason='';
 if(!movementContextValid(state,drag,floorId)||!m.turn)reason='Позиция или ход изменились';
 else if(limited&&moved&&distance===null)reason='Масштаб не задан';
 else if(!v.movementPolicy?.allowOutsideTurn&&v.active!==token.id||metered&&!v.movementReady?.includes(token.id))reason='Сейчас не ваш ход';
 else if(limited&&moved&&v.movementPolicy?.singleSegment&&v.movementUsed?.includes(token.id))reason='Перемещение уже использовано';
 else if(metered&&remaining===null)reason='Загрузка ресурса';
 else if(moved&&!canMoveTokenSegment(state,drag.floorId,m.from,to,{ignoreObstacles:drag.ignoreObstacles}))reason='Путь перекрыт';
 else if(plan.needed&&!preview)reason='Расчёт пространственных эффектов';
 else if(exact?.reason)reason=exact.reason;
 else if(cost===null)reason='Недопустимая стоимость манёвра';
 else if(metered&&cost>remaining)reason='Недостаточно перемещения';
 const metrics=[distance===null||!moved?'':formatMovement(distance,settings),rotation?`Поворот: ${formatMovement(rotation,settings)}`:'',cost!==null&&(cost!==distance&&moved||rotation)?`Расход: ${formatMovement(cost,settings)}`:'',metered&&remaining!==null?`Остаток: ${formatMovement(Math.max(0,remaining-(cost||0)),settings)}`:''].filter(Boolean);
 const effects=preview?.result?.effects||[],label=[...metrics,...effects,reason].filter(Boolean).join(' · ');
 return {allowed:!reason&&(moved||turned),cost,remaining,label,reason,move,rotation,metrics,effects,previewPlan:plan};
}
