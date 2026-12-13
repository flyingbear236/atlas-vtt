import {test} from 'node:test';
import assert from 'node:assert/strict';
import {startConfirmedCombatMove,confirmedCombatPose,drawTokens} from './token-renderer.js';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {VisionPredictor} from '../vision/vision-prediction.js';

test('confirmed combat animation uses the exact server segment and configured duration',()=>{
 const move=startConfirmedCombatMove({x:10,y:20},{x:70,y:50},1000,600);
 assert.deepEqual(confirmedCombatPose(move,900),{x:10,y:20,done:false});
 assert.deepEqual(confirmedCombatPose(move,1300),{x:40,y:35,done:false});
 assert.deepEqual(confirmedCombatPose(move,1600),{x:70,y:50,done:true});
 assert.deepEqual(confirmedCombatPose(move,5000),{x:70,y:50,done:true});
 const instant=startConfirmedCombatMove({x:0,y:0},{x:4,y:5},100,0);
 assert.deepEqual(confirmedCombatPose(instant,100),{x:4,y:5,done:true});
});

test('confirmed turn animates across zero on the shortest arc',()=>{
 const move=startConfirmedCombatMove({x:10,y:20,lookAngle:350},{x:10,y:20,lookAngle:10},100,500);
 assert.equal(confirmedCombatPose(move,350).heading,0);
 assert.equal(confirmedCombatPose(move,600).heading,10);
});


test('translation and rotation use the same normalized time, including a zero-degree destination',()=>{
 const from={x:10,y:20,lookAngle:90},to={x:70,y:50,lookAngle:0};
 const m=startConfirmedCombatMove(from,to,1000,500);
 assert.deepEqual(confirmedCombatPose(m,1000),{x:10,y:20,done:false,heading:90});
 assert.deepEqual(confirmedCombatPose(m,1125),{x:25,y:27.5,done:false,heading:67.5});
 assert.deepEqual(confirmedCombatPose(m,1250),{x:40,y:35,done:false,heading:45});
 assert.deepEqual(confirmedCombatPose(m,1500),{x:70,y:50,done:true,heading:0});
 assert.deepEqual(confirmedCombatPose(startConfirmedCombatMove(from,to,1000,0),1000),{x:70,y:50,done:true,heading:0});
});

test('accepted combat pose drives token and cone on the same frame through the endpoint',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const old={id:'a',floorId:'f',x:0,y:0,lookAngle:90,size:10},next={...old,x:100,lookAngle:0};
 const geometry={edges:[],smoke:[]};
 const vision={mode:'selected',floorId:'f',hideOutsideVision:true,predictionEyes:[{id:'a',center:{x:100,y:0},radius:200,angle:75,heading:0}],masks:[[{x:100,y:0},{x:200,y:-50},{x:200,y:50}]],predictionGeometry:geometry};
 const moves=new Map(),moving=new Set(),visuals=new Map(),queue=[{type:'final',sceneId:'s',token:{id:'a',floorId:'f',x:-100,y:0},lookAngle:180}];
 const c={state:{scene:{id:'s'},tokens:{a:old},vision},currentFloorID:'f',confirmedCombatMoves:moves,movingTokens:moving,visuals,
  controlledToken:()=>c.state.tokens.a,canMove:()=>true,aimSession:{id:'a'},controlCursor:{x:1,y:2},renderDiagnostics:{count(){}},visionVisual:{combatMoveMs:500},
  startConfirmedCombatMove,confirmedCombatPose,performance:{now:()=>1000},previewSwitchPending:false,pendingActiveSwitch:false,socket:{readyState:1},WebSocket:{OPEN:1},isEditorView:()=>true,
  visionFollow:null,drag:null,positionOutbox:{data:{queue}},pendingLookAngle:()=>180};
 runInNewContext(source.slice(source.indexOf('function acceptCombatAnimation('),source.indexOf('function applyVisionPatch(')),c);
 runInNewContext(source.slice(source.indexOf('function predictionContext('),source.indexOf('function beginTokenDrag(')),c);
 assert.equal(c.confirmedVisionPose(999),null);
 c.acceptCombatAnimation({combatMoveToken:'a'},old,next);c.state.tokens.a=next;
 assert.equal(c.aimSession,null);assert.equal(c.controlCursor,null);
 const predictor=new VisionPredictor();
 const frame=now=>{
  const sampled=c.confirmedVisionPose(now);
  drawTokens({ctx:{save(){},restore(){},setTransform(){}},camera:{x:1000,y:1000,scale:1},viewport:{w:100,h:100},dpr:1,tokens:c.state.tokens,index:{query:()=>[]},visuals,moving,confirmedCombatMoves:moves,now,queue,requestImage:()=>null,artwork:{begin(){}},delta:16,floorId:'f'});
  const pose=c.predictionPose(now,sampled);
  const display=predictor.render(vision,pose,{context:'s',editor:true,now});
  assert.equal(visuals.get('a').x,pose.x);
  assert.equal(display.predictedPose.x,pose.x);assert.equal(display.predictedPose.heading,pose.heading);
  return pose;
 };
 assert.equal(frame(1000).heading,90);
 const middle=frame(1250);assert.equal(middle.x,50);assert.equal(middle.heading,45);
 const final=frame(1500);assert.equal(final.x,100);assert.equal(final.heading,0);assert.equal(final.done,true);assert.equal(moves.size,0);
});
