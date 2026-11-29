import {canMoveTokenSegment} from './movement-geometry.js';
import {settingsOf,METERS_PER_UNIT} from './map-tools.js';

export function movementLimited(state){const v=state?.initiative;return !!(v?.inCombat&&v.movementResource&&!v.movementPolicy?.disabled);}
const movementNumber=new Intl.NumberFormat('ru-RU',{maximumFractionDigits:4});
export function formatMovement(mm,settings){const unit=settings?.unit||'m',n=mm/1000/(METERS_PER_UNIT[unit]||1);return `${movementNumber.format(n)} ${{m:'м',cm:'см',ft:'фт'}[unit]||'м'}`;}
export function movementCost(from,to,scale){const mm=Math.hypot(to.x-from.x,to.y-from.y)*scale*1000;return scale>0&&Number.isFinite(mm)&&mm<=Number.MAX_SAFE_INTEGER?(from.x===to.x&&from.y===to.y?0:Math.max(1,Math.ceil(mm-1e-9))):null;}
export function movementContext(state,token){const v=state.initiative;return {turn:v.movementTurn,resource:v.movementResource,from:{x:token.x,y:token.y},geometryRevision:state.floors?.[token.floorId]?.geometryRevision||0,scale:settingsOf(state).calibration?.metersPerUnit||0};}
export function movementContextValid(state,drag,floorId){const token=state?.tokens?.[drag.id],m=drag.combat;return !!(movementLimited(state)&&token&&m&&drag.sceneId===state.scene?.id&&token.floorId===drag.floorId&&floorId===drag.floorId&&token.x===m.from.x&&token.y===m.from.y&&state.initiative.movementTurn===m.turn&&state.initiative.movementResource===m.resource&&(state.floors?.[drag.floorId]?.geometryRevision||0)===m.geometryRevision&&(settingsOf(state).calibration?.metersPerUnit||0)===m.scale);}
export function movementStatus(state,drag,snapshot,floorId){
 const m=drag.combat,v=state?.initiative,token=state?.tokens?.[drag.id],settings=settingsOf(state),to={x:drag.x,y:drag.y};
 const cost=movementCost(m.from,to,m.scale),resource=snapshot?.characterId===token?.characterInstanceId?snapshot?.effective?.resources?.[v?.movementResource]:null;
 const current=resource?.current?.value,maximum=resource?.initial?.value,remaining=Number.isSafeInteger(current)&&Number.isSafeInteger(maximum)?Math.max(0,Math.min(current,maximum)):null;
 let reason='';
 if(!movementContextValid(state,drag,floorId)||!m.turn)reason='Позиция или ход изменились';
 else if(cost===null)reason='Масштаб не задан';
 else if(!v.movementReady?.includes(token.id)||(!v.movementPolicy?.allowOutsideTurn&&v.active!==token.id))reason='Сейчас не ваш ход';
 else if(v.movementPolicy?.singleSegment&&v.movementUsed?.includes(token.id))reason='Перемещение уже использовано';
 else if(remaining===null)reason='Загрузка ресурса';
 else if(cost>remaining)reason='Недостаточно перемещения';
 else if(!canMoveTokenSegment(state,drag.floorId,m.from,to))reason='Путь перекрыт';
 const label=[cost===null?'':formatMovement(cost,settings),remaining===null?'':`Остаток: ${formatMovement(Math.max(0,remaining-(cost||0)),settings)}`,reason].filter(Boolean).join(' · ');
 return {allowed:!reason&&cost>0,cost,remaining,label};
}
