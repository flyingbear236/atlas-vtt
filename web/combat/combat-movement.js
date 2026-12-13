import {obstacleCrossingCost} from '../map/obstacle-collision.js';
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
export function movementStatus(state,drag,snapshot,floorId){
 const m=drag.combat,v=state?.initiative,token=state?.tokens?.[drag.id],settings=settingsOf(state),to={x:drag.x,y:drag.y},limited=movementLimited(state),paid=paidTurn(state),metered=limited||paid;
 const moved=m.from.x!==to.x||m.from.y!==to.y,turned=Number.isFinite(drag.angle)&&Math.abs(headingDelta(m.fromAngle||0,drag.angle))>.000001;
 const distance=movementCost(m.from,to,m.scale),ownSnapshot=snapshot?.characterId===token?.characterInstanceId?snapshot:null,resource=ownSnapshot?.effective?.resources?.[v?.movementResource];
 const extra=limited&&moved&&!drag.ignoreObstacles&&state.obstacles?.floorId===drag.floorId?obstacleCrossingCost(state.obstacles.edges,m.from,to):0;
 const move=limited&&moved?scaledMovementCost(distance===null?null:distance+extra,ownSnapshot?.effective?.statValues?.[`stat.${v?.movementResource}.cost_multiplier`]??1):0;
 const current=resource?.current?.value,maximum=resource?.initial?.value,remaining=Number.isSafeInteger(current)&&Number.isSafeInteger(maximum)?Math.max(0,Math.min(current,maximum)):null;
 const rotation=paid&&turned?turnCharge(maximum,m.fromAngle||0,drag.angle,ownSnapshot?.effective?.statValues?.[`stat.${v?.movementResource}.turn_cost_percent`]):0;
 const cost=move!==null&&rotation!==null&&Number.isSafeInteger(move+rotation)?move+rotation:null;
 let reason='';
 if(!movementContextValid(state,drag,floorId)||!m.turn)reason='Позиция или ход изменились';
 else if(limited&&moved&&distance===null)reason='Масштаб не задан';
 else if(!v.movementPolicy?.allowOutsideTurn&&v.active!==token.id||metered&&!v.movementReady?.includes(token.id))reason='Сейчас не ваш ход';
 else if(limited&&moved&&v.movementPolicy?.singleSegment&&v.movementUsed?.includes(token.id))reason='Перемещение уже использовано';
 else if(metered&&remaining===null)reason='Загрузка ресурса';
 else if(cost===null)reason='Недопустимая стоимость манёвра';
 else if(metered&&cost>remaining)reason='Недостаточно перемещения';
 else if(moved&&!canMoveTokenSegment(state,drag.floorId,m.from,to,{ignoreObstacles:drag.ignoreObstacles}))reason='Путь перекрыт';
 const label=[distance===null||!moved?'':formatMovement(distance,settings),rotation?`Поворот: ${formatMovement(rotation,settings)}`:'',cost!==null&&(cost!==distance&&moved||rotation)?`Расход: ${formatMovement(cost,settings)}`:'',metered&&remaining!==null?`Остаток: ${formatMovement(Math.max(0,remaining-(cost||0)),settings)}`:'',reason].filter(Boolean).join(' · ');
 return {allowed:!reason&&(moved||turned),cost,remaining,label,reason,move,rotation};
}
