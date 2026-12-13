import {test} from 'node:test';
import assert from 'node:assert/strict';
import {movementLimited,movementCost,movementContext,movementContextValid,movementStatus,formatMovement} from './combat-movement.js';

function fixture(){
 const token={id:'a',floorId:'f',x:0,y:0,characterInstanceId:'hero'};
 const state={scene:{id:'s'},floors:{f:{geometryRevision:1,walkableMode:'unrestricted'}},tokens:{a:token},mapTools:{unit:'m',calibration:{metersPerUnit:.1}},initiative:{inCombat:true,movementResource:'movement',movementTurn:'turn1',movementReady:['a'],active:'a',movementPolicy:{}}};
 const snapshot={characterId:'hero',effective:{resources:{movement:{current:{value:9144},initial:{value:9144}}}}};
 const drag={id:'a',floorId:'f',sceneId:'s',x:30,y:40,combat:movementContext(state,token)};
 return {state,snapshot,drag};
}
test('distance uses physical scale, rounds nonzero millimetres up, and ignores camera or display units',()=>{
 const p={x:0,y:0};assert.equal(movementCost(p,{x:30,y:40},.1),5000);assert.equal(movementCost(p,{x:30,y:0},.3048),9144);assert.equal(movementCost(p,{x:0.000001,y:0},.1),1);assert.equal(movementCost(p,p,.1),0);assert.equal(movementCost(p,{x:1,y:0},0),null);assert.equal(formatMovement(9144,{unit:'ft'}),'30 фт');assert.equal(formatMovement(9144,{unit:'cm'}),'914,4 см');
});
test('preview checks available budget and maximum without modifying token or resource',()=>{
 const {state,snapshot,drag}=fixture(),before=JSON.stringify({state,snapshot});assert.equal(movementLimited(state),true);const result=movementStatus(state,drag,snapshot,'f');assert.equal(result.allowed,true);assert.equal(result.cost,5000);assert.equal(result.remaining,9144);assert.equal(JSON.stringify({state,snapshot}),before);
 snapshot.effective.resources.movement.current.value=4000;assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);snapshot.effective.resources.movement.current.value=9144;snapshot.effective.resources.movement.initial.value=4000;assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
});
test('turn, token, floor, geometry and calibration invalidate a stale drag',()=>{
 for(const change of [s=>s.initiative.movementTurn='turn2',s=>s.tokens.a.x=1,s=>s.tokens.a.floorId='g',s=>s.floors.f.geometryRevision++,s=>s.mapTools.calibration.metersPerUnit=.2,s=>s.initiative.inCombat=false,s=>s.initiative.movementResource='other']){
  const {state,snapshot,drag}=fixture();change(state);assert.equal(movementContextValid(state,drag,'f'),false);assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
 }
});
test('off-turn, single-segment, missing calibration, and restricted geometry',()=>{
 const {state,snapshot,drag}=fixture();state.initiative.active='b';assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);state.initiative.movementPolicy.allowOutsideTurn=true;assert.equal(movementStatus(state,drag,snapshot,'f').allowed,true);state.initiative.movementPolicy.singleSegment=true;state.initiative.movementUsed=['a'];assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);state.initiative.movementUsed=[];state.floors.f.walkableMode='restricted';assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);state.floors.f.walkableMode='unrestricted';state.mapTools.calibration.metersPerUnit=0;drag.combat=movementContext(state,state.tokens.a);assert.match(movementStatus(state,drag,snapshot,'f').label,/Масштаб не задан/);state.initiative.movementPolicy.disabled=true;assert.equal(movementLimited(state),false);
});
test('movement preview charges the effective multiplier without changing physical distance',()=>{
 const {state,snapshot,drag}=fixture();snapshot.effective.statValues={'stat.movement.cost_multiplier':2};
 let result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,10000);assert.equal(result.allowed,false);assert.match(result.label,/Расход/);
 snapshot.effective.statValues['stat.movement.cost_multiplier']='1/2';result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,2500);assert.equal(result.allowed,true);
 snapshot.effective.statValues['stat.movement.cost_multiplier']=0;result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,0);assert.equal(result.allowed,true);
});

test('a wall bypass in combat still checks the cost and floor geometry',()=>{
 const {state,snapshot,drag}=fixture();
 state.obstacles={floorId:'f',edges:[[15,0,15,50]]};
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
 drag.ignoreObstacles=true;
 assert.equal(movementStatus(state,drag,snapshot,'f').cost,5000);
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,true);
 state.floors.f.walkableMode='restricted';
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
});

test('paid turn combines effective rate with distance, stationary rotation does not consume single segment',()=>{
 const {state,snapshot,drag}=fixture();state.initiative.turnCost={enabled:true,percent:1};
 snapshot.effective.statValues={'stat.movement.turn_cost_percent':2};drag.angle=90;
 let result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,8292);assert.equal(result.allowed,true);
 drag.x=drag.y=0;state.initiative.movementPolicy.singleSegment=true;state.initiative.movementUsed=['a'];
 result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,3292);assert.equal(result.allowed,true);
 snapshot.effective.resources.movement.current.value=2000;assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
 state.initiative.turnCost.enabled=false;assert.equal(movementStatus(state,drag,snapshot,'f').cost,0);
});
test('paid rotation works without map calibration, unmetered movement needs no stat',()=>{
 const {state,snapshot,drag}=fixture();state.initiative.turnCost={enabled:true,percent:1};state.initiative.movementPolicy.disabled=true;state.mapTools.calibration.metersPerUnit=0;
 drag.combat=movementContext(state,state.tokens.a);drag.x=drag.y=0;drag.angle=355;snapshot.effective.statValues={'stat.movement.turn_cost_percent':'1/2'};
 assert.equal(movementStatus(state,drag,snapshot,'f').cost,46);
 state.initiative.turnCost.enabled=false;state.initiative.movementResource='';drag.combat=movementContext(state,state.tokens.a);drag.x=10;assert.equal(movementStatus(state,drag,null,'f').allowed,true);
});

test('directional ledge adds a crossing charge to the combat preview and blocks the ascent',()=>{
 const {state,snapshot,drag}=fixture();state.obstacles={floorId:'f',edges:[[15,0,15,50,-1,1000,0]]};
 assert.equal(movementStatus(state,drag,snapshot,'f').cost,6000);assert.equal(movementStatus(state,drag,snapshot,'f').allowed,true);
 state.obstacles.edges=[[15,0,15,50,1,0,1000]];assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
});
