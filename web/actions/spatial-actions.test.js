import {test} from 'node:test';
import assert from 'node:assert/strict';
import {spatialTargetStatus,drawSceneAreas,AreaBursts,areasAtPoint,areaInspectionLines,traceMovementGuide,aimedArea,areaAimContour} from './spatial-actions.js';

const settings={unit:'m',calibration:{metersPerUnit:.1}};
test('a cone takes its origin and direction from the actor and clips only category walls',()=>{
 const origin={x:10,y:15},cast={shape:'cone',angleDeg:3,radiusMeters:6,category:'magic'};
 assert.equal(aimedArea(cast,origin,origin),null);
 const zone=aimedArea(cast,origin,{x:40,y:15});
 assert.equal(zone.center,origin);
 assert.equal(zone.heading,0);
 const nodes={a:{x:30,y:-20},b:{x:30,y:50}};
 const wall={a:'a',b:'b',presetId:'wall'};
 const presets={wall:{properties:{areas:{magic:true}}}};
 const contour=areaAimContour(zone,.1,{nodes,segments:{wall}},presets);
 assert.ok(contour.length>=3&&Math.abs(Math.max(...contour.map(p=>p.x))-30)<1e-8);
 assert.equal(areaAimContour(zone,.1,{nodes,segments:{wall:{...wall,open:true}}},presets),undefined);
 assert.equal(areaAimContour({...zone,category:'gas'},.1,{nodes,segments:{wall}},presets),undefined);
});
test('disabling effect time keeps entry previews until the area itself pauses',()=>{
 const area={id:'a',floorId:'f',name:'Fire',center:{x:30,y:0},radiusMeters:1,remainingMs:-1,paused:false,
  move:[{name:'Fire',membership:true}],inspection:{kind:'periodic',timeDisabled:true,phase:'immediate'}};
 const state={mapTools:settings,areas:[area]};
 const hits=()=>traceMovementGuide(state,'f',{x:0,y:0},area.center,{ignoreObstacles:true}).hits;
 assert.equal(areaInspectionLines(area,true).at(-1),'Учёт времени отключён');
 assert.equal(hits().length,1);
 area.paused=true;
 assert.equal(areaInspectionLines(area,true).at(-1),'Область приостановлена');
 assert.equal(hits().length,0);
});
test('aura inspection follows the visible pose, stops on floor change and respects concealment',()=>{
 const token={id:'s',x:50,y:0,floorId:'f'},area={id:'a',anchorTokenId:'s',center:{x:0,y:0},visible:true,radiusMeters:1};
 const state={mapTools:settings,tokens:{s:token},areas:[area]},visuals=new Map([['s',{x:25,y:0,floorId:'f'}]]);
 const hit=(x,gm=false,floor='f')=>areasAtPoint(state,floor,x,0,gm,visuals).length;
 assert.equal(hit(25),1);assert.equal(hit(0),0);assert.equal(hit(50),0);
 token.hidden=true;assert.equal(hit(25),0);assert.equal(hit(25,true),1);
 token.hidden=false;token.floorId='g';assert.equal(hit(25),0);assert.equal(hit(50,false,'g'),1);
 area.paused=true;assert.equal(hit(50,true,'g'),0);
 area.paused=false;delete state.tokens.s;assert.equal(hit(50,true,'g'),0);
 assert.deepEqual(area.center,{x:0,y:0});
});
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
 const arcs=[],names=[],labels=[];const ctx=new Proxy({globalAlpha:1,measureText:()=>({width:25}),fillText:name=>names.push(name),createRadialGradient:()=>({addColorStop(){}}),arc:(...a)=>arcs.push(a)},{get(o,k){return o[k]??(()=>{});}});
 const a={floorId:'f',name:'Дым',center:{x:50,y:50},radiusMeters:2,color:'#e2a36e',visible:true};
 drawSceneAreas(ctx,{mapTools:settings,areas:[a,{...a,floorId:'other'},{...a,center:{x:1000,y:1000}}]},{x:0,y:0,scale:2},'f',{left:0,top:0,right:100,bottom:100},labels);
 assert.deepEqual(arcs.map(a=>a[2]),[20,17.5]);
 assert.deepEqual(names,['ДЫМ']);assert.deepEqual(labels,[{x:84.5,y:64,w:31,h:18}]);
});

test('instant area grows, fades, expires and stays bounded without changing scene state',()=>{
 const bursts=new AreaBursts(),arcs=[],strokes=[],stack=[];
 const ctx=new Proxy({globalAlpha:1,createRadialGradient:()=>({addColorStop(){}}),save(){stack.push(this.globalAlpha);},restore(){this.globalAlpha=stack.pop();},arc:(...a)=>arcs.push(a),stroke(){strokes.push(this.globalAlpha);}},{get(o,k){return o[k]??(()=>{});}});
 const state={mapTools:settings,areas:[]},area={floorId:'f',center:{x:50,y:50},radiusMeters:2,color:'#e2a36e',visible:true},camera={scale:2},view={left:0,top:0,right:100,bottom:100};
 bursts.add({...area,executionId:'attack'},1000);bursts.draw(ctx,state,camera,'f',view,1000);assert.equal(arcs[0][2],5);
 assert.equal(bursts.remaining('attack',1100),600);assert.equal(bursts.remaining('other',1100),0);
 bursts.draw(ctx,state,camera,'f',view,1100);assert.equal(arcs[1][2],20);assert.equal(strokes[1],1);
 bursts.draw(ctx,state,camera,'f',view,1400);assert.equal(strokes[3],.5);
 bursts.draw(ctx,state,camera,'other',view,1500);assert.equal(arcs.length,5);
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
 const geometry={nodes:{a:{x:20,y:-10},b:{x:20,y:10}}};
 const state={spatialActionsEnabled:true,mapTools:settings,actionHints:[{a:geometry.nodes.a,b:geometry.nodes.b,doorId:'door',floorId:'f',preset:'glass',policy:{name:'Стекло',actions:{shot:true,magic:false},modified:true,action:[{text:'???'}]}}]};
 const a={x:0,y:0},b={x:40,y:0};
 assert.equal(traceActionGuide(state,'f',a,b,{spatial_category:'shot'}).blocked,true);
 assert.deepEqual(traceActionGuide(state,'f',a,b,{spatial_category:'magic'}).hits,[{t:.5,source:'wall:0',name:'Стекло',blocked:false,modified:true,effects:[{text:'???'}]}]);
 assert.deepEqual(traceActionGuide(state,'f',a,b,{spatial_category:'shot'},'door').hits,[]);
 assert.deepEqual(traceActionGuide(state,'f',a,b,{ignore_obstacle_presets:['glass']}).hits,[]);
 assert.deepEqual(traceActionGuide({...state,actionHints:[],obstacles:{floorId:'f',edges:[[20,-10,20,10]]}},'f',a,b,{spatial_category:'shot'}).hits,[]);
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

test('aim uses the referenced preset policy and stops at the first blocker',()=>{
 const edge=(x,policy,reuse)=>({floorId:'f',a:{x,y:-10},b:{x,y:10},policy,reuse});
 const state={spatialActionsEnabled:true,actionHints:[
  edge(10,{modified:true,name:'Туман',action:[{text:'???'}]}),edge(20,null,1),
  edge(30,{actions:{default:true},name:'Дверь'}),edge(35,null,1)
 ]};
 const trace=traceActionGuide(state,'f',{x:0,y:0},{x:40,y:0});
 assert.deepEqual(trace.hits.map(h=>[h.t,h.source,h.effects[0].text]),[
  [.25,'wall:0','???'],[.5,'wall:1','???'],[.75,'wall:2','Траектория заблокирована']
 ]);
});
