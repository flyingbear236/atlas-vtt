import {test} from 'node:test';
import assert from 'node:assert/strict';
import {VisionPredictor,headingDistance} from './vision-prediction.js';
import {visionContains,updateVisionView} from './vision.js';
const p=(x,y)=>({x,y});
const rect=(l,t,r,b)=>[p(l,t),p(r,t),p(r,b),p(l,b)];
const eye=(center=p(0,0),angle=360,heading=0,id='a')=>({id,center,radius:20,angle,heading});
const view=(e=eye(),masks=[rect(-20,-20,5,20)],geometry={edges:[[5,-100,5,100]],smoke:[]})=>({mode:'selected',floorId:'f',hideOutsideVision:true,predictionEyes:[e],masks,predictionGeometry:geometry});
const pose=(x=0,y=0,heading=0,id='a')=>({id,floorId:'f',x,y,heading});
const sees=(v,x,y)=>visionContains(v,'f',x,y);

test('GM predicts a moved observer against a wall crossing the entire range disk; opening a door replaces the index',()=>{
 const pred=new VisionPredictor(),v=view(),local=pose(1,0);
 const a=pred.render(v,local,{editor:true,now:0});
 assert.ok(sees(a,3,0));assert.equal(sees(a,8,0),false);assert.equal(a.predictionClips,null);assert.equal(a.predictedPose.x,1);
 assert.equal(v.masks[0][0].x,-20); // authoritative view remains untouched
 const b=pred.render({...v,predictionGeometry:{edges:[],smoke:[]}},local,{editor:true,now:1});
 assert.ok(sees(b,8,0));assert.notEqual(b.masks,a.masks);
});
test('GM predicts blocking smoke, including a locally predicted exit',()=>{
 const pred=new VisionPredictor(),v=view(eye(),[[]],{edges:[],smoke:[rect(-3,-3,3,3)]});
 const a=pred.render(v,pose(1,0),{editor:true,now:0});assert.equal(a.masks[0].length,0);
 const b=pred.render(v,pose(5,0),{editor:true,now:40});assert.ok(sees(b,10,0));assert.equal(sees(b,-5,0),false);
});
test('player and Player View cannot expand beyond the latest authoritative eye even if complete geometry is present',()=>{
 const pred=new VisionPredictor(),v=view(eye(),[rect(-10,-10,5,10)],{edges:[],smoke:[]});
 const a=pred.render(v,pose(3,0),{editor:false,now:0});assert.strictEqual(a.predictionClips[0],v.masks[0]);assert.equal(sees(a,8,0),false);assert.ok(sees(a,4,0));
 // The local observer has crossed the old envelope. Intersect the new lens
 // with the authorized polygon; do not reveal new terrain or blank all old terrain.
 const b=pred.render(v,pose(8,0),{editor:false,now:40});assert.ok(sees(b,4,0));assert.equal(sees(b,8,0),false);
 const narrower={...v,predictionEyes:[eye(p(2,0))],masks:[rect(-10,-10,2,10)]};
 const c=pred.render(narrower,pose(8,0),{editor:false,now:41});assert.equal(sees(c,4,0),false);assert.strictEqual(c.predictionClips[0],narrower.masks[0]);
});
test('turn prediction changes the cone immediately and retains other observers in union mode',()=>{
 const pred=new VisionPredictor(),other=rect(30,30,40,40),base=rect(-20,-20,20,20);
 const v={...view(eye(p(0,0),90),[base,other],{edges:[],smoke:[]}),mode:'union',predictionEyes:[eye(p(0,0),90),eye(p(35,35),360,0,'b')]};
 const a=pred.render(v,pose(0,0,90),{editor:true,now:0});assert.ok(sees(a,0,10));assert.equal(sees(a,10,0),false);assert.strictEqual(a.masks[1],other);assert.ok(sees(a,35,35));
 assert.equal(headingDistance(359,1),2);assert.equal(headingDistance(0,180),180);
});
test('local pose survives delayed older confirmations, recomputes after throttle, and reconciles exactly when confirmed',()=>{
 const pred=new VisionPredictor(),g={edges:[],smoke:[]},v=view(eye(),[rect(-20,-20,20,20)],g),local=pose(5,0);
 const a=pred.render(v,local,{editor:true,now:0});
 const older={...v,predictionEyes:[eye(p(1,0))],masks:[rect(-19,-20,21,20)]};
 const b=pred.render(older,local,{editor:true,now:10});assert.equal(b.predictedPose.x,5);assert.strictEqual(b.masks[0],a.masks[0]);
 const c=pred.render(older,pose(6,0),{editor:true,now:11});assert.equal(c.predictedPose.x,5);assert.equal(pred.pending,true);
 const d=pred.render(older,pose(6,0),{editor:true,now:50});assert.equal(d.predictedPose.x,6);
 const confirmed={...older,predictionEyes:[eye(p(6,0))]};assert.strictEqual(pred.render(confirmed,pose(6,0),{editor:true,now:51}),confirmed);
});
test('stale geometry, role/floor changes, disabled prediction and disconnect all fall back safely',()=>{
 const pred=new VisionPredictor(),v=view(eye(),[rect(-20,-20,5,20)],{edges:[],smoke:[]}),local=pose(3,0);
 assert.ok(sees(pred.render(v,local,{editor:true,now:0}),8,0));
 assert.ok(pred.needsFrame(1600));const stale=pred.render(v,local,{editor:true,now:1600});assert.equal(sees(stale,8,0),false);assert.ok(stale.predictionClips);assert.equal(pred.needsFrame(1700),false);
 assert.strictEqual(pred.render(v,local,{connected:false,editor:true,now:1700}),v);
 assert.strictEqual(pred.render(v,local,{enabled:false,editor:true,now:1700}),v);
 assert.strictEqual(pred.render(v,{...local,floorId:'g'},{editor:true,now:1700}),v);
 assert.equal(sees(pred.render(v,local,{editor:false,context:'player',now:1700}),8,0),false);
});
test('too many edges fall back to server masks and never accidentally treat an invalid index as an empty map',()=>{
 const pred=new VisionPredictor(),v=view(eye(),[rect(-20,-20,5,20)],{edges:Array.from({length:2049},(_,i)=>[i,-10,i,10]),smoke:[]});
 assert.strictEqual(pred.render(v,pose(3,0),{editor:true,now:0}),v);
 assert.strictEqual(pred.render(v,pose(4,0),{editor:true,now:40}),v);
});
test('geometry delta keeps the exact reference on explicit reuse only and drops it on permission/geometry removal',()=>{
 const v=view(),next=updateVisionView(v,{...v,predictionGeometry:undefined,reusePredictionGeometry:true,reuseMasks:true,maskChanges:{0:rect(0,0,1,1)}});
 assert.strictEqual(next.predictionGeometry,v.predictionGeometry);
 assert.equal(updateVisionView(next,{mode:'selected',floorId:'f',reuseMasks:true}).predictionGeometry,undefined);
});
