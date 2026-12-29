import {test} from 'node:test';
import assert from 'node:assert/strict';
import {traceMovementGuide} from '../actions/spatial-actions.js';
import {movementLimited,movementCost,movementContext,movementContextValid,movementStatus,formatMovement,movementPreviewKey,movementCrossingPlan,acceptMovementCrossingPreview} from './combat-movement.js';

function fixture(){
 const token={id:'a',floorId:'f',x:0,y:0,characterInstanceId:'hero'};
 const state={movementWalls:{complete:true},movementAreas:{complete:true},scene:{id:'s'},floors:{f:{geometryRevision:1,walkableMode:'unrestricted'}},tokens:{a:token},mapTools:{unit:'m',calibration:{metersPerUnit:.1}},initiative:{inCombat:true,movementResource:'movement',movementTurn:'turn1',movementReady:['a'],active:'a',movementPolicy:{}}};
 const snapshot={characterId:'hero',effective:{resources:{movement:{current:{value:9144},initial:{value:9144}}}}};
 const drag={id:'a',floorId:'f',sceneId:'s',x:30,y:40,combat:movementContext(state,token)};
 return {state,snapshot,drag};
}
test('terrain quotes depend on both endpoints, including exits and full transits',()=>{
 const {state,snapshot,drag}=fixture();
 state.movementAreas.areas=[{id:'mud',center:{x:15,y:20},radiusMeters:1,exact:true}];
 const plan=movementCrossingPlan(state,drag);
 assert.equal(plan.reusable,false);
 assert.equal(acceptMovementCrossingPreview(state,drag,{key:plan.key,generation:0},{result:{cost:7000}}),true);
 assert.equal(movementStatus(state,drag,snapshot,'f').cost,7000);
 drag.x=31;
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
 state.movementAreas.areas[0].center={x:0,y:0};
 assert.equal(movementCrossingPlan(state,drag).reusable,false);
 state.movementAreas.areas[0].center={x:100,y:100};
 assert.equal(movementCrossingPlan(state,drag).needed,false);
});
test('a linked character needs a server route preview without anchor data',()=>{
 const {state,snapshot,drag}=fixture();
 assert.equal(movementCrossingPlan(state,drag).needed,false);
 state.characterDisplays={hero:{movementLinked:true}};
 const plan=movementCrossingPlan(state,drag);
 assert.equal(plan.needed,true);
 assert.equal(plan.reusable,false);
 const reason='Действующая связь запрещает приближаться к источнику';
 assert.equal(acceptMovementCrossingPreview(state,drag,{key:plan.key,generation:0},{result:{},reason}),true);
 assert.equal(movementStatus(state,drag,snapshot,'f').reason,reason);
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
 delete state.characterDisplays.hero;
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,true);
});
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

test('individual passage asks the server about the wall and keeps the reason for an invalid endpoint',()=>{
 const {state,snapshot,drag}=fixture();
 state.obstacles={floorId:'f',edges:[[15,0,15,50]]};
 state.characterDisplays={hero:{movementPassage:true}};
 const plan=movementCrossingPlan(state,drag);
 assert.equal(plan.reusable,false);
 assert.match(movementStatus(state,drag,snapshot,'f').reason,/Расчёт/);
 assert.equal(acceptMovementCrossingPreview(state,drag,{key:plan.key,generation:0},{result:{cost:5000}}),true);
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,true);
 drag.x=15;
 const reason='Нельзя остановиться в выбранной точке. Выберите свободное место';
 assert.equal(acceptMovementCrossingPreview(state,drag,{key:movementPreviewKey(drag),generation:0},{reason}),true);
 assert.equal(movementStatus(state,drag,snapshot,'f').reason,reason);
 delete state.characterDisplays.hero;
 assert.equal(movementStatus(state,drag,snapshot,'f').reason,'Путь перекрыт');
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

test('crossing preview uses authoritative cost and area entries only for the exact trajectory',()=>{
 const {state,snapshot,drag}=fixture();state.movementWalls={complete:false};state.obstacles={floorId:'f',edges:[[15,0,15,50,-1]]};
 assert.match(movementStatus(state,drag,snapshot,'f').reason,/Расчёт/);
 drag.crossingPreview={key:movementPreviewKey(drag),result:{cost:6000,areaEntries:['visible']},reason:''};
 const result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,6000);assert.equal(result.allowed,true);assert.deepEqual(result.areaEntries,['visible']);
 drag.x++;assert.match(movementStatus(state,drag,snapshot,'f').reason,/Расчёт/);
 drag.crossingPreview={key:movementPreviewKey(drag),result:{cost:10000},reason:'Недостаточно ресурса перемещения'};assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
});


test('distant movement-effect walls and the wrong crossing direction are entirely local',()=>{
 const {state,snapshot,drag}=fixture();
 state.movementWalls={complete:true,edges:[[200,0,200,100,0],[15,0,15,50,-1]]};
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,true);
 assert.equal(movementCrossingPlan(state,drag).needed,false);
 state.movementWalls={complete:true,edges:[[200,0,200,100,0],[15,0,15,50,1]]};
 assert.equal(movementCrossingPlan(state,drag).reusable,true);
 assert.match(movementStatus(state,drag,snapshot,'f').reason,/Расчёт/);
 drag.ignoreObstacles=true;assert.equal(movementCrossingPlan(state,drag).needed,false);
});

test('one reusable multiplier covers different distances and recovers from insufficient budget',()=>{
 const {state,snapshot,drag}=fixture();state.movementWalls={complete:true,edges:[[15,0,15,50,1]]};
 const plan=movementCrossingPlan(state,drag),model={multiplier:'2',remaining:9144,maximum:9144};
 drag.crossingPreview={key:movementPreviewKey(drag),result:{cost:10000,model},reason:'Недостаточно ресурса перемещения'};
 drag.crossingModel={key:plan.key,result:drag.crossingPreview.result};
 assert.equal(movementStatus(state,drag,snapshot,'f').allowed,false);
 drag.x=30;drag.y=0;
 let result=movementStatus(state,drag,snapshot,'f');assert.equal(result.allowed,true);assert.equal(result.cost,6000);assert.equal(result.areaEntries,undefined);
 drag.x=10;result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,1000);
 drag.x=35;result=movementStatus(state,drag,snapshot,'f');assert.equal(result.cost,7000);assert.equal(result.allowed,true);
 state.movementWalls={complete:true,edges:[[15,0,15,50,1],[32,-10,32,50,1]]};
 assert.match(movementStatus(state,drag,snapshot,'f').reason,/Расчёт/);
});

test('reusable rational multiplier and modified rotation price are recomputed independently',()=>{
 const {state,snapshot,drag}=fixture();state.initiative.turnCost={enabled:true,percent:1};
 state.movementWalls={complete:true,edges:[[15,0,15,50,1]]};
 drag.crossingModel={key:movementCrossingPlan(state,drag).key,result:{model:{multiplier:'3/2',turnPercent:.5,remaining:9144,maximum:9144}}};
 drag.x=20;drag.y=0;drag.angle=90;
 const result=movementStatus(state,drag,snapshot,'f');assert.equal(result.move,3000);assert.equal(result.rotation,823);assert.equal(result.cost,3823);assert.equal(result.allowed,true);
});

test('area entry, full crossing, staying inside, and a clipped contour use the appropriate preview',()=>{
 const {state,snapshot,drag}=fixture();
 state.movementAreas={complete:true,areas:[{id:'fire',center:{x:30,y:0},radiusMeters:1}]};
 drag.x=10;drag.y=0;assert.equal(movementCrossingPlan(state,drag).needed,false);
 drag.x=25;let plan=movementCrossingPlan(state,drag);assert.equal(plan.reusable,true);
 drag.x=50;assert.equal(movementCrossingPlan(state,drag).key,plan.key);
 state.tokens.a.x=30;drag.combat=movementContext(state,state.tokens.a);assert.equal(movementCrossingPlan(state,drag).needed,false);
 state.tokens.a.x=0;drag.combat=movementContext(state,state.tokens.a);state.movementAreas.areas[0].clipped=true;
 assert.equal(movementCrossingPlan(state,drag).reusable,false);
 drag.x=10;assert.equal(movementCrossingPlan(state,drag).needed,false);
 state.movementAreas.areas[0].clipped=false;
 state.movementAreas.areas[0].center={x:30,y:20};drag.x=40;drag.y=0;
 assert.equal(movementCrossingPlan(state,drag).needed,false);
});

test('unprojected private sources and movement outside covered region retain exact server previews',()=>{
 const {state,drag}=fixture();
 state.movementWalls={complete:true,region:{left:-10,top:-10,right:50,bottom:50}};
 assert.equal(movementCrossingPlan(state,drag).needed,false);
 drag.x=51;assert.equal(movementCrossingPlan(state,drag).reusable,false);
 drag.x=20;state.movementAreas={complete:false};assert.equal(movementCrossingPlan(state,drag).reusable,false);
 drag.ignoreObstacles=true;assert.equal(movementCrossingPlan(state,drag).reusable,false);
 state.movementAreas={complete:true};state.movementWalls={complete:false};assert.equal(movementCrossingPlan(state,drag).needed,false);
 drag.ignoreObstacles=false;drag.x=drag.combat.from.x;drag.y=drag.combat.from.y;assert.equal(movementCrossingPlan(state,drag).needed,false);
});

test('a trajectory intersecting a disk tangentially stays on the exact preview path',()=>{
 const {state,drag}=fixture();state.movementAreas={complete:true,areas:[{id:'disk',center:{x:20,y:10},radiusMeters:1}]};drag.x=40;drag.y=0;
 const plan=movementCrossingPlan(state,drag);assert.equal(plan.needed,true);assert.equal(plan.reusable,false);
});


test('late spatial preview is accepted across endpoint changes but not source or character-state changes',()=>{
 const {state,snapshot,drag}=fixture();state.movementWalls={complete:true,edges:[[15,0,15,50,1]]};
 const request={key:movementPreviewKey(drag),planKey:movementCrossingPlan(state,drag).key,reusable:true,generation:0};
 const message={result:{cost:10000,model:{multiplier:'2',remaining:9144,maximum:9144}},reason:'Недостаточно ресурса перемещения'};
 drag.x=30;drag.y=0;
 assert.equal(acceptMovementCrossingPreview(state,drag,request,message),true);
 assert.equal(movementStatus(state,drag,snapshot,'f').cost,6000);
 drag.x=10;assert.equal(acceptMovementCrossingPreview(state,drag,request,message),false);
 drag.x=30;drag.crossingGeneration=1;assert.equal(acceptMovementCrossingPreview(state,drag,request,message),false);
});

test('movement follows public sources independently of private cost coverage and clips at a one-way wall',()=>{
 const {state,drag}=fixture(),from=drag.combat.from,to={x:100,y:0};
 state.movementWalls.complete=false;
 const wall=(x,policy)=>({floorId:'f',a:{x,y:-10},b:{x,y:10},policy});
 state.actionHints=[wall(30,{name:'Уступ',move:[{text:'×2'}],movementEffectSide:1}),wall(60,{name:'Дверь',blocksMovement:true,movementSide:1})];
 state.areas=[20,40,90].map(x=>({floorId:'f',id:'a'+x,name:'Зона '+x,center:{x,y:0},radiusMeters:.5,move:[{text:'???'}]}));
 const trace=(a,b,opts)=>traceMovementGuide(state,'f',a,b,opts).hits.map(h=>[h.name,Math.round(h.t*100)/100]);
 assert.deepEqual(trace(from,to),[['Зона 20',.15],['Уступ',.3],['Зона 40',.35],['Дверь',.6]]);
 assert.equal(trace(to,from).length,3);
 assert.deepEqual(trace(from,{x:10,y:0}),[]);
 assert.equal(trace(from,to,{ignoreObstacles:true}).length,3);
 assert.deepEqual(trace({x:20,y:0},{x:24,y:0}),[]);
 assert.deepEqual(trace({x:20,y:0},{x:28,y:0}),[]);
 assert.equal(trace(from,to,{areaEntries:[]}).length,2);
});
test('clipped area uses the projected contour, never the outer disk alone',()=>{
 const {state}=fixture();
 const area={floorId:'f',id:'clipped',center:{x:40,y:0},radiusMeters:2,name:'Зона',move:[{text:'Вход',membership:true}],contour:[{x:35,y:-10},{x:55,y:-10},{x:55,y:10},{x:35,y:10}]};
 state.areas=[area];
 assert.equal(traceMovementGuide(state,'f',{x:0,y:0},{x:100,y:0}).hits[0].t,.35);
 assert.deepEqual(traceMovementGuide(state,'f',{x:0,y:0},{x:32,y:0}).hits,[]);
 assert.deepEqual(traceMovementGuide(state,'f',{x:40,y:0},{x:100,y:0}).hits,[]);
 area.contour=undefined;area.reuseContour=true;
 assert.deepEqual(traceMovementGuide(state,'f',{x:0,y:0},{x:100,y:0}).hits,[]);
});
