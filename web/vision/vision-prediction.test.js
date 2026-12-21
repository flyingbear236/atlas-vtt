import {test} from 'node:test';
import assert from 'node:assert/strict';
import {VisionPredictor,headingDistance} from './vision-prediction.js';
import {visionShape} from './vision-shape.js';
import {visionContains,updateVisionView} from './vision.js';
import {scenePrefetchRegion,scenePrefetchGuard,requestPublicRaster} from '../scene/scene-content.js';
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
test('strict player and Player View cannot expand beyond the latest authoritative eye even if unmarked geometry is present',()=>{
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
 const pred=new VisionPredictor(),v=view(eye(),[rect(-20,-20,5,20)],{edges:Array.from({length:8193},(_,i)=>[i,-10,i,10]),smoke:[]});
 assert.strictEqual(pred.render(v,pose(3,0),{editor:true,now:0}),v);
 assert.strictEqual(pred.render(v,pose(4,0),{editor:true,now:40}),v);
});
test('geometry delta keeps the exact reference on explicit reuse only and drops it on permission/geometry removal',()=>{
 const v=view(),next=updateVisionView(v,{...v,predictionGeometry:undefined,reusePredictionGeometry:true,reuseMasks:true,maskChanges:{0:rect(0,0,1,1)}});
 assert.strictEqual(next.predictionGeometry,v.predictionGeometry);
 assert.equal(updateVisionView(next,{mode:'selected',floorId:'f',reuseMasks:true}).predictionGeometry,undefined);
});


test('hybrid player crosses the last envelope immediately and keeps public geometry during delayed confirmations',()=>{
 const pred=new VisionPredictor(),v={...view(eye(),[rect(-10,-10,5,10)],{edges:[[25,-100,25,100]],smoke:[]}),predictionGeometryPublic:true};
 const a=pred.render(v,pose(15,0),{now:0});assert.equal(a.predictionClips,null);assert.ok(sees(a,20,0));assert.equal(sees(a,30,0),false);
 const index=pred.index;
 assert.strictEqual(pred.render(v,null,{now:10}),v);assert.strictEqual(pred.index,index); // no speculative combat/idle pose
 const b=pred.render(v,pose(17,0),{now:2100});assert.ok(sees(b,21,0));assert.equal(sees(b,30,0),false);assert.strictEqual(pred.index,index);
 assert.equal(pred.needsFrame(5000),false);
 const oldConfirmation={...v,predictionEyes:[eye(p(1,0))],masks:[rect(-9,-10,6,10)]};
 const c=pred.render(oldConfirmation,pose(17,0),{now:2200});assert.strictEqual(c.masks[0],b.masks[0]);assert.ok(sees(c,21,0));assert.equal(sees(oldConfirmation,21,0),false);
});
test('hybrid turn opens a new sector, geometry replacement blocks immediately, revocation restores strict clipping',()=>{
 const pred=new VisionPredictor(),v={...view(eye(p(0,0),90),[rect(0,-10,10,10)],{edges:[],smoke:[]}),predictionGeometryPublic:true};
 const a=pred.render(v,pose(0,0,90),{now:0});assert.ok(sees(a,0,10));assert.equal(sees(a,10,0),false);
 const changed={...v,predictionGeometry:{edges:[[-100,5,100,5]],smoke:[]}};
 const b=pred.render(changed,pose(0,0,90),{now:1});assert.equal(sees(b,0,10),false);
 const revoked=updateVisionView(changed,{mode:'selected',floorId:'f',predictionEyes:v.predictionEyes,reuseMasks:true});
 const c=pred.render(revoked,pose(0,0,90),{now:2});assert.ok(c.predictionClips);assert.equal(sees(c,-2,7),false);assert.notStrictEqual(pred.geometry,changed.predictionGeometry);
 assert.strictEqual(pred.render(revoked,null,{now:3}),revoked);assert.equal(pred.index,null);
});
test('public smoke blocks local view and a predicted exit immediately restores it',()=>{
 const pred=new VisionPredictor(),v={...view(eye(),[[]],{edges:[],smoke:[rect(-3,-3,3,3)]}),predictionGeometryPublic:true};
 assert.equal(pred.render(v,pose(1,0),{now:0}).masks[0].length,0);
 const b=pred.render(v,pose(5,0),{now:40});assert.ok(sees(b,10,0));assert.equal(sees(b,-5,0),false);
});
test('a dense public cone and near circle track a full turn between server updates',()=>{
 // 303 distinct endpoint directions generate 909 rays before the arc and lens samples.
 const edges=Array.from({length:152},(_,i)=>{
  const a=i*2*Math.PI/152+.001,b=a+.012;
  return [12*Math.cos(a),12*Math.sin(a),12*Math.cos(b),12*Math.sin(b)];
 });
 edges[1][0]=edges[0][2];edges[1][1]=edges[0][3];
 const geometry={edges:edges.slice(0,127),directed:edges.slice(127).map(e=>[...e,1])};
 const lens={...eye(p(0,0),75),shapeMode:3,nearRadius:3};
 const v={...view(lens,[rect(0,-10,10,10)],geometry),predictionGeometryPublic:true,fog:{id:'g'}};
 const pred=new VisionPredictor({now:()=>0});
 for(let i=0;i<60;i++){
  const heading=i*6,theta=heading*Math.PI/180;
  const shown=pred.render(v,{...pose(0,0,heading),stable:true},{now:i*1000/60});
  assert.equal(shown.predictedPose?.heading,heading);
  assert.ok(shown.masks[0].length<=1024);
  const terrain={...shown,predictionClips:null};
  assert.ok(sees(terrain,8*Math.cos(theta),8*Math.sin(theta)));
  assert.equal(sees(terrain,-8*Math.cos(theta),-8*Math.sin(theta)),false);
  assert.ok(sees(terrain,-2*Math.cos(theta),-2*Math.sin(theta)));
  assert.equal(sees(shown,-1,0),false);
  pred.noteMaskCost(.3);
 }
});

test('an almost full ray budget keeps the front walls and a wall crossing the near circle',()=>{
 const edges=Array.from({length:152},(_,i)=>[12,-4+i*.05,12,-3.98+i*.05]);
 edges.push([-1,-8,-1,8]);
 const lens={...eye(p(0,0),75),shapeMode:3,nearRadius:3};
 const v={...view(lens,[rect(-1,-10,5,10)],{edges}),predictionGeometryPublic:true};
 const shown=new VisionPredictor().render(v,{...pose(),stable:true},{now:0});
 assert.ok(shown.predictedPose);
 assert.ok(shown.masks[0].length<=1024);
 assert.ok(sees(shown,10,0));
 assert.equal(sees(shown,15,.01),false);
 assert.equal(sees(shown,-2,0),false);
 assert.ok(sees(shown,-.5,0));
});

test('a 332-edge public floor keeps predicting an offset cone during movement and turns',()=>{
 const edges=Array.from({length:331},(_,i)=>{
  const a=i*2*Math.PI/331,b=a+.005;
  return [12*Math.cos(a),12*Math.sin(a),12*Math.cos(b),12*Math.sin(b)];
 });
 edges.push([-2,5,2,5]);
 const lens={...eye(p(0,0),75),shapeMode:4,nearRadius:3.2,shapeOffset:2};
 const v={...view(lens,[rect(-10,-10,5,10)],{edges}),predictionGeometryPublic:true,fog:{id:'g'}};
 const pred=new VisionPredictor({now:()=>0});
 const east=pred.render(v,{...pose(),stable:true},{now:0});
 assert.equal(east.predictedPose?.heading,0);
 assert.ok(east.masks[0].length<=1024);
 assert.ok(sees({...east,predictionClips:null},8,0));
 assert.equal(sees(east,8,0),false);
 const north=pred.render(v,{...pose(0,1,90),stable:true},{now:40});
 assert.equal(north.predictedPose?.y,1);
 assert.equal(north.predictedPose?.heading,90);
 const terrain={...north,predictionClips:null};
 assert.ok(sees(terrain,0,4));
 assert.equal(sees(terrain,0,7),false);
 assert.strictEqual(north.predictionClips[0],v.masks[0]);
 for(let heading=10;heading<360;heading+=10){
  const shown=pred.render(v,{...pose(0,0,heading),stable:true},{now:40+heading*6});
  assert.equal(shown.predictedPose?.heading,heading);
  assert.ok(shown.masks[0].length<=1024);
 }
});

test('an offset cone retains close walls and narrow shoulders beyond the offset circle',()=>{
 const lens={...eye(p(0,0),30),shapeMode:4,nearRadius:3.2,shapeOffset:2};
 // The rear wall crosses the near circle with both endpoints far away.
 // The short wall is outside the circle, inside the extended shoulder.
 const edges=[[-.6,-16,-.6,16],[8,2.64,8,2.69]];
 const v={...view(lens,[rect(-20,-20,20,20)],{edges}),predictionGeometryPublic:true};
 const shown=new VisionPredictor().render(v,{...pose(),stable:true},{now:0});
 assert.ok(sees(shown,-.3,0));
 assert.equal(sees(shown,-1,0),false);
 assert.ok(sees(shown,7,7/3));
 assert.equal(sees(shown,9,3),false);
 assert.ok(sees(shown,9,2.8));
});

test('dense front-facing walls can use the extended public ray budget',()=>{
 const edges=Array.from({length:332},(_,i)=>[12,-4+i*.02,12,-3.99+i*.02]);
 const lens={...eye(p(0,0),75),shapeMode:4,nearRadius:3.2,shapeOffset:2};
 const v={...view(lens,[rect(-20,-20,20,20)],{edges}),predictionGeometryPublic:true};
 const shown=new VisionPredictor().render(v,{...pose(),stable:true},{now:0});
 assert.ok(shown.predictedPose);
 assert.ok(shown.masks[0].length>1024&&shown.masks[0].length<=2304);
 assert.equal(sees(shown,15,.005),false);
});

test('dense local geometry has a bounded, throttled authoritative fallback',()=>{
 const pred=new VisionPredictor(),edges=Array.from({length:500},(_,i)=>{const a=i*.012,b=a+.002;return [10*Math.cos(a),10*Math.sin(a),11*Math.cos(b),11*Math.sin(b)];});
 const v={...view(eye(),[rect(-10,-10,5,10)],{edges,smoke:[]}),predictionGeometryPublic:true};
 assert.strictEqual(pred.render(v,pose(1,0),{now:0}),v);assert.equal(pred.cache.contour,null);
 assert.strictEqual(pred.render(v,pose(1.1,0),{now:1}),v);assert.equal(pred.pending,true);
 assert.strictEqual(pred.render(v,pose(1.1,0),{connected:false,now:2}),v);assert.equal(pred.index,null);
});
test('hybrid region margin stays bounded and refreshes before the viewport leaves the loaded region',()=>{
 const view={left:0,top:0,right:100,bottom:100},contains=(a,b)=>a.left<=b.left&&a.top<=b.top&&a.right>=b.right&&a.bottom>=b.bottom;
 const region=scenePrefetchRegion(view,1000,true);assert.deepEqual(region,{left:-100,top:-100,right:200,bottom:200});
 assert.ok(contains(region,scenePrefetchGuard(view,1000)));
 const moved={left:80,top:0,right:180,bottom:100};assert.ok(contains(region,moved));assert.equal(contains(region,scenePrefetchGuard(moved,1000)),false);
 const capped=scenePrefetchRegion(view,110,true);assert.ok(contains(capped,scenePrefetchGuard(view,110)));assert.equal(capped.right-capped.left,110);
});
test('public prefetch requests only small static bitmaps or coarsest tiled fallbacks',()=>{
 const e={visible:true,opacity:1,transform:{x:0,y:0,width:100,height:100,rotation:0}},calls=[],request=(...args)=>calls.push(args);
 assert.equal(requestPublicRaster(e,{id:'map',renderMode:'tiled',width:4096,height:2048,levels:4},request),true);
 assert.equal(requestPublicRaster(e,{id:'small',width:256,height:256},request),true);
 assert.equal(requestPublicRaster(e,{id:'big',width:2048,height:1024},request),false);
 assert.equal(requestPublicRaster({...e,interaction:{}},{id:'private',width:256,height:256},request),false);
 assert.equal(requestPublicRaster({...e,visible:false},{id:'hidden',width:256,height:256},request),false);
 assert.deepEqual(calls,[['map/3_0_0.png',512,'prefetch'],['small/image.png',256,'prefetch']]);
});


test('confirmed multi-second combat animation keeps GM geometry without granting strict-player access',()=>{
 const pred=new VisionPredictor(),v=view(eye(p(10,0)),[rect(-10,-20,5,20)],{edges:[],smoke:[]});
 const start={...pose(0,0),confirmed:true},middle={...pose(3,0),confirmed:true};
 assert.equal(pred.render(v,start,{editor:true,now:0}).predictionClips,null);
 const later=pred.render(v,middle,{editor:true,now:2100});assert.equal(later.predictionClips,null);assert.equal(later.predictedPose.x,3);assert.ok(sees(later,8,0));
 assert.equal(pred.needsFrame(2500),false);
 const strict=pred.render(v,middle,{editor:false,now:2200});assert.ok(strict.predictionClips);assert.equal(sees(strict,8,0),false);
});


test('controlled cone keeps the same contour when delayed authority catches up, and never ignores geometry revocation',()=>{
 const pred=new VisionPredictor(),geometry={edges:[],smoke:[]},v=view(eye(p(0,0),75),[rect(-20,-20,20,20)],geometry);
 const local={...pose(5,0,90),stable:true};
 const a=pred.render(v,local,{editor:true,now:0});
 const confirmed={...v,predictionEyes:[eye(p(5,0),75,90)],masks:[rect(-15,-20,25,20)]};
 const b=pred.render(confirmed,local,{editor:true,now:16.6});
 assert.strictEqual(b.masks[0],a.masks[0]);
 assert.equal(pred.needsFrame(2000),false);
 assert.strictEqual(pred.render(confirmed,local,{editor:true,now:2000}).masks[0],a.masks[0]);
 const revoked={...confirmed,predictionGeometry:undefined};
 assert.strictEqual(pred.render(revoked,local,{editor:true,now:2001}),revoked);
 const player=new VisionPredictor();
 const publicView={...v,predictionGeometryPublic:true};
 const c=player.render(publicView,local,{now:0});
 const publicConfirmed={...confirmed,predictionGeometryPublic:true};
 assert.strictEqual(player.render(publicConfirmed,local,{now:17}).masks[0],c.masks[0]);
 const privateView={...publicConfirmed,predictionGeometryPublic:false};
 assert.strictEqual(player.render(privateView,local,{now:18}),privateView);
 const ahead=player.render(privateView,{...local,x:8},{now:35});
 assert.strictEqual(ahead.predictionClips[0],privateView.masks[0]);
});

test('a public circular fog mask stays aligned when WASD changes the heading',()=>{
 const predictor=new VisionPredictor(),v={...view(),predictionGeometryPublic:true,fog:{id:'g'}};
 const a=predictor.render(v,{...pose(1,0,20),stable:true},{now:0});
 const b=predictor.render(v,{...pose(1,0,125),stable:true},{now:100});
 assert.strictEqual(a.masks,b.masks);
 const c=predictor.render(v,{...pose(2,0,125),stable:true},{now:200});
 assert.notStrictEqual(a.masks,c.masks);
 assert.equal(c.masks[0][0].x-a.masks[0][0].x,1);
 assert.equal(c.masks[0][0].y,a.masks[0][0].y);
});

test('a cheap cone follows nominal 60 Hz frames without missing alternate frames due to sub-millisecond timing jitter',()=>{
 const pred=new VisionPredictor(),v=view(eye(p(0,0),75),[rect(-20,-20,20,20)],{edges:[],smoke:[]});
 const initial={...pose(1,0,10),stable:true};
 pred.render(v,initial,{editor:true,now:0});pred.noteMaskCost(.1);
 for(let i=1;i<=12;i++){
  const local={...initial,x:i+1,heading:10+i};
  const shown=pred.render(v,local,{editor:true,now:i*16.65});
  assert.equal(shown.predictedPose.x,local.x);
  assert.equal(shown.predictedPose.heading,local.heading);
  assert.equal(pred.pending,false);
 }
 const early=pred.render(v,{...initial,x:100},{editor:true,now:12*16.65+2});
 assert.equal(early.predictedPose.x,13);assert.equal(pred.pending,true);
});

test('a held GM cone does not fall back toward an older east-facing server eye after the confirmation timeout',()=>{
 const pred=new VisionPredictor(),geometry={edges:[],smoke:[]},v=view(eye(p(0,0),75,0),[rect(0,-10,20,10)],geometry);
 const held={...pose(0,0,270),stable:true};
 const a=pred.render(v,held,{editor:true,now:0});assert.ok(sees(a,0,-10));assert.equal(sees(a,10,0),false);
 for(const now of [500,1000,1500,2000,6000]){
  assert.equal(pred.needsFrame(now),false);const next=pred.render(v,held,{editor:true,now});assert.equal(next.predictedPose.heading,270);assert.strictEqual(next.masks[0],a.masks[0]);assert.equal(next.predictionClips,null);
 }
 const revoked={...v,predictionGeometry:undefined};const restricted=pred.render(revoked,held,{editor:true,now:6001});assert.strictEqual(restricted.predictionClips[0],v.masks[0]);assert.equal(sees(restricted,0,-15),false);
 const player=new VisionPredictor();const strict=player.render(v,held,{editor:false,now:0});assert.strictEqual(strict.predictionClips[0],v.masks[0]);assert.equal(sees(strict,0,-15),false);
 assert.strictEqual(pred.render(v,held,{editor:true,connected:false,now:6002}),v);
});


test('confirmed animation endpoint is rendered even within the prediction cadence interval',()=>{
 const pred=new VisionPredictor(),v=view(eye(p(10,0),75,0),[rect(-20,-20,20,20)],{edges:[],smoke:[]});
 const a=pred.render(v,{...pose(9,0,5),confirmed:true,stable:true},{editor:true,now:100});
 assert.equal(a.predictedPose.heading,5);
 const b=pred.render(v,{...pose(10,0,0),confirmed:true,stable:true,done:true},{editor:true,now:101});
 assert.equal(b.predictedPose.heading,0);assert.equal(b.predictedPose.x,10);assert.equal(pred.pending,false);
});


test('all six lab shapes use one central observer and retain their distinct boundaries',()=>{
 const points=[[[15,0],[1,1,1,1,1,1]],[[-3,0],[0,1,1,0,1,0]],[[8,7],[0,0,1,0,1,0]],[[6,5.5],[0,0,1,0,1,1]],[[2,4],[0,1,1,1,1,1]],[[21,0],[0,0,0,0,0,0]]];
 const pred=new VisionPredictor(),geometry={edges:[],smoke:[]},local={...pose(),stable:true};
 for(const [i,mode] of [1,3,4,5,6,7].entries()){
  const shape=visionShape(75,mode,8,mode===4?0:5),v=view({...eye(p(0,0),75),shapeMode:mode,nearRadius:8,shapeOffset:mode===4?0:5},[rect(-20,-20,20,20)],geometry);
  // Changing shape at the same pose, within the throttle interval, must rebuild.
  const result=pred.render(v,local,{editor:true,now:i});
  for(const [[x,y],expected] of points){assert.equal(Math.hypot(x,y)<=shape.limit(Math.abs(Math.atan2(y,x)),20),!!expected[i],`analytic ${mode}: ${x},${y}`);assert.equal(sees(result,x,y),!!expected[i],`contour ${mode}: ${x},${y}`);}
  const rotated=pred.render(v,{...local,heading:90,done:true},{editor:true,now:i+.1});
  for(const [[x,y],expected] of points)assert.equal(sees(rotated,-y,x),!!expected[i],`rotated ${mode}: ${x},${y}`);
 }
});
test('expanded shoulders respect walls, restricted authorization, range and token size changes',()=>{
 const pred=new VisionPredictor(),local={...pose(),stable:true},base=rect(-20,-20,3,20),geometry={edges:[[3,-100,3,100]],smoke:[]};
 for(const mode of [1,3,4,5,6,7]){
  const e={...eye(p(0,0),75),shapeMode:mode,nearRadius:8,shapeOffset:5};
  const v=view(e,[base],geometry),result=pred.render(v,local,{editor:true,now:0});
  assert.ok(sees(result,2,0));assert.equal(sees(result,5,0),false);
  const restricted=pred.render(v,{...local,x:1},{editor:false,now:1});assert.equal(sees(restricted,5,0),false);assert.strictEqual(restricted.predictionClips[0],base);
 }
 const e={...eye(p(0,0),75),shapeMode:4,nearRadius:8},g={edges:[],smoke:[]},v=view(e,[base],g);
 assert.ok(sees(pred.render(v,local,{editor:true,now:2}),8,7));
 assert.equal(sees(pred.render({...v,predictionEyes:[{...e,nearRadius:3.2}]},local,{editor:true,now:3}),8,7),false);
 for(const angle of [1,75,180,240,359,360])for(const mode of [1,3,4,5,6,7])for(const radius of [1,20]){
  const v=view({...e,angle,radius,shapeMode:mode,shapeOffset:5},[base],g),r=pred.render(v,{...local,done:true},{editor:true,now:4});
  assert.ok(r.masks[0].length<=1024);for(const q of r.masks[0])assert.ok(Number.isFinite(q.x)&&Number.isFinite(q.y)&&Math.hypot(q.x,q.y)<=radius+1e-8);
  if(angle===360)assert.ok(sees(r,-radius/2,0));
 }
});

 test('forward circle and directed walls',()=>{
 const shape=visionShape(75,4,8,5);assert.equal(shape.limit(Math.PI,20),3);assert.ok(shape.limit(Math.PI/2,20)<8);
 const pred=new VisionPredictor(),local={...pose(),stable:true},v=view(eye(p(0,0),360),[rect(-20,-20,20,20)],{edges:[],directed:[[3,-20,3,20,-1],[9,-20,9,20,1]],smoke:[]});
 const result=pred.render(v,local,{editor:true,now:0});assert.ok(sees(result,5,0));assert.equal(sees(result,12,0),false);
 });
