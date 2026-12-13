import {test} from 'node:test';
import assert from 'node:assert/strict';
import {spatialTargetStatus,drawSceneAreas,AreaBursts,areasAtPoint,areaInspectionLines} from './spatial-actions.js';

const settings={unit:'m',calibration:{metersPerUnit:.1}};
test('range uses scene coordinates and canonical meters, including exact boundary',()=>{
 const a={x:0,y:0},b={x:30,y:40};
 assert.equal(spatialTargetStatus(a,b,settings,5,true).allowed,true);
 assert.equal(spatialTargetStatus(a,b,settings,4.99,true).allowed,false);
 assert.equal(spatialTargetStatus(a,b,{...settings,unit:'cm'},5,true).meters,5);
 assert.equal(spatialTargetStatus(a,b,{...settings,unit:'ft'},5,true).allowed,true);
 assert.equal(spatialTargetStatus(a,b,{},5,true).allowed,false);
 assert.equal(spatialTargetStatus(a,b,{},null,false).allowed,true);
});
test('zone rendering culls other floors and off-screen circles; uses physical radius',()=>{
 const arcs=[];const ctx=new Proxy({globalAlpha:1,arc:(...a)=>arcs.push(a)},{get(o,k){return o[k]??(()=>{});}});
 const a={floorId:'f',center:{x:50,y:50},radiusMeters:2,color:'#FF5522',visible:true};
 drawSceneAreas(ctx,{mapTools:settings,areas:[a,{...a,floorId:'other'},{...a,center:{x:1000,y:1000}}]},{scale:2},'f',{left:0,top:0,right:100,bottom:100});
 assert.equal(arcs.length,1);assert.deepEqual(arcs[0].slice(0,3),[50,50,20]);
});

test('instant area grows, fades, expires and stays bounded without changing scene state',()=>{
 const bursts=new AreaBursts(),arcs=[],strokes=[],stack=[];
 const ctx=new Proxy({globalAlpha:1,save(){stack.push(this.globalAlpha);},restore(){this.globalAlpha=stack.pop();},arc:(...a)=>arcs.push(a),stroke(){strokes.push(this.globalAlpha);}},{get(o,k){return o[k]??(()=>{});}});
 const state={mapTools:settings,areas:[]},area={floorId:'f',center:{x:50,y:50},radiusMeters:2,color:'#FF5522',visible:true},camera={scale:2},view={left:0,top:0,right:100,bottom:100};
 bursts.add({...area,executionId:'attack'},1000);bursts.draw(ctx,state,camera,'f',view,1000);assert.equal(arcs[0][2],5);
 assert.equal(bursts.remaining('attack',1100),600);assert.equal(bursts.remaining('other',1100),0);
 bursts.draw(ctx,state,camera,'f',view,1100);assert.equal(arcs[1][2],20);assert.equal(strokes[1],1);
 bursts.draw(ctx,state,camera,'f',view,1400);assert.equal(strokes[2],.5);
 bursts.draw(ctx,state,camera,'other',view,1500);assert.equal(arcs.length,3);
 bursts.draw(ctx,state,camera,'f',view,1700);assert.equal(bursts.active,false);assert.deepEqual(state.areas,[]);
 for(let i=0;i<100;i++)bursts.add(area,2000);assert.equal(bursts.entries.length,64);bursts.clear();assert.equal(bursts.active,false);
});

test('area inspection uses physical radius, floor and projected visibility',()=>{
 const a={floorId:'f',center:{x:0,y:0},radiusMeters:5,visible:true,remainingMs:1000,inspection:{name:'Burn',kind:'periodic',phase:'turn_start',targets:['target.stat.hp.current'],formula:'value - 3',retain:false,intervalMs:6000}};
 const hidden={...a,visible:false},other={...a,floorId:'other'},state={mapTools:settings,areas:[a,hidden,other]};
 assert.deepEqual(areasAtPoint(state,'f',30,40,false),[a]);assert.deepEqual(areasAtPoint(state,'f',30,40,true),[a,hidden]);assert.deepEqual(areasAtPoint(state,'f',51,0,true),[]);
 assert.ok(areaInspectionLines(a,true).includes('Формула: value - 3'));assert.ok(areaInspectionLines(a,true).includes('Срабатывание: В начале хода'));
 assert.equal(areaInspectionLines(a,false).length,2);
});

import {traceActionGuide,actionDoorAt} from './spatial-actions.js';
test('trajectory blocks by category, marks modifiers, excludes target door and ignores secret metadata',()=>{
 const wall={a:'a',b:'b',kind:'door',presetId:'glass',overrides:{}},geometry={nodes:{a:{x:20,y:-10},b:{x:20,y:10}},segments:{door:wall}},state={spatialActionsEnabled:true,mapTools:settings,obstacles:{floorId:'f',geometry},obstaclePresets:{glass:{properties:{actions:{shot:true,magic:false},actorEffects:['penalty']}}}};
 const a={x:0,y:0},b={x:40,y:0};
 assert.equal(traceActionGuide(state,'f',a,b,{spatial_category:'shot'}).blocked,true);
 assert.deepEqual(traceActionGuide(state,'f',a,b,{spatial_category:'magic'}).hits,[{t:.5,blocked:false,modified:true}]);
 assert.deepEqual(traceActionGuide(state,'f',a,b,{spatial_category:'shot'},'door').hits,[]);
 assert.deepEqual(traceActionGuide(state,'f',a,b,{ignore_obstacle_presets:['glass']}).hits,[]);
 assert.deepEqual(traceActionGuide({...state,obstacles:{floorId:'f',edges:[[20,-10,20,10]]}},'f',a,b,{spatial_category:'shot'}).hits,[]);
 assert.equal(actionDoorAt({actionDoors:[{id:'door',floorId:'f',a:geometry.nodes.a,b:geometry.nodes.b}]},'f',21,0,2).id,'door');
});
test('area intersections include endpoints once, respect actual contour and ignore categories',()=>{
 const area={floorId:'f',center:{x:0,y:0},radiusMeters:2,spatial:{category:'gas',actorEffects:['penalty']}},state={spatialActionsEnabled:true,mapTools:settings,areas:[area]};
 for(const [a,b] of [[{x:-30,y:0},{x:30,y:0}],[{x:0,y:0},{x:30,y:0}],[{x:-30,y:0},{x:0,y:0}],[{x:0,y:0},{x:1,y:0}]])assert.equal(traceActionGuide(state,'f',a,b).hits.length,1);
 const contour=[{x:-10,y:-10},{x:0,y:-10},{x:0,y:10},{x:-10,y:10}];
 assert.equal(traceActionGuide({...state,areas:[{...area,contour}]},'f',{x:5,y:-5},{x:5,y:5}).hits.length,0);
 assert.equal(traceActionGuide(state,'f',{x:-30,y:0},{x:30,y:0},{ignore_area_categories:['gas']}).hits.length,0);
});

test('player hints expose only public block and modifier indicators',()=>{
 const a={x:0,y:0},b={x:40,y:0},state={spatialActionsEnabled:true,mapTools:settings,actionHints:[{floorId:'f',a:{x:20,y:-10},b:{x:20,y:10},policy:{actions:{shot:true},modified:true}}]};
 assert.equal(traceActionGuide(state,'f',a,b,{spatial_category:'shot'}).blocked,true);
 assert.equal(traceActionGuide(state,'f',a,b,{spatial_category:'magic'}).modified,true);
 assert.deepEqual(traceActionGuide(state,'other',a,b).hits,[]);
 assert.equal(traceActionGuide({...state,actionHints:[],areas:[{floorId:'f',center:{x:20,y:0},radiusMeters:1,actionHint:{modified:true}}]},'f',a,b).modified,true);
});

test('action blocks and effects can apply in opposite directions',()=>{
 const a={x:0,y:0},b={x:40,y:0};const state={spatialActionsEnabled:true,actionHints:[{floorId:'f',a:{x:20,y:-10},b:{x:20,y:10},policy:{actions:{default:true},actionSide:1,effectSide:-1,modified:true}}]};
 const blocked=traceActionGuide(state,'f',a,b),allowed=traceActionGuide(state,'f',b,a);
 assert.equal(blocked.blocked,true);assert.equal(blocked.modified,false);assert.equal(allowed.blocked,false);assert.equal(allowed.modified,true);
});

test('crossing effect hint is limited to the configured action category',()=>{
 const state={spatialActionsEnabled:true,mapTools:{calibration:{metersPerUnit:1}},actionHints:[{floorId:'f',a:{x:5,y:-5},b:{x:5,y:5},policy:{modifiedCategories:['electric']}}]};
 const a={x:0,y:0},b={x:10,y:0};
 assert.equal(traceActionGuide(state,'f',a,b,{spatial_category:'electric'}).modified,true);
 assert.equal(traceActionGuide(state,'f',a,b,{spatial_category:'shot'}).modified,false);
});
