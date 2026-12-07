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
