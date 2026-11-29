import {test} from 'node:test';
import assert from 'node:assert/strict';
import {spatialTargetStatus,drawSceneAreas} from './spatial-actions.js';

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
