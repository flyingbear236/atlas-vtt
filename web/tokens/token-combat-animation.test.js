import {test} from 'node:test';
import assert from 'node:assert/strict';
import {startConfirmedCombatMove,confirmedCombatPose,drawHeadingWedge,followTokenHeading,followTokenPosition,queueRemoteTokenPosition,drawTokens,TokenHeadingOverlay} from './token-renderer.js';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {VisionPredictor} from '../vision/vision-prediction.js';
import {visionContains} from '../vision/vision.js';

test('selection rings follow visible placements, without selecting independent copies or unlinked tokens',()=>{
 const entries=['hero','hero','copy',undefined,undefined].map((characterInstanceId,i)=>({
  id:'t'+i,characterInstanceId,name:'Стрелок',x:20+i*50,y:30,floorId:'f',size:20
 }));
 function rings(options){
  const result=[];
  drawTokens({
   ctx:{save(){},restore(){},setTransform(){},drawImage(){},beginPath(){},arc(x){result.push(x);},stroke(){}},
   camera:{x:0,y:0,scale:1},viewport:{w:260,h:100},dpr:1,tokens:Object.fromEntries(entries.map(t=>[t.id,t])),
   index:{query:()=>entries},visuals:new Map(),moving:new Set(),queue:[],artwork:{begin(){},get:()=>({})},
   delta:16,floorId:'f',headingWedges:[],...options
  });
  return result;
 }
 assert.deepEqual(rings({selected:'t0'}),[20,70]);
 assert.deepEqual(rings({hoveredCharacterId:'hero'}),[20,70]);
 assert.deepEqual(rings({markedCharacters:new Set(['hero'])}),[20,70]);
 assert.deepEqual(rings({markedTokens:new Set(['t1','t3'])}),[70,170]);
 assert.deepEqual(rings({selected:'t3'}),[170]);
 assert.deepEqual(rings({}),[]);
});

test('recoil offsets only the selected sprite, keeping map and motion coordinates intact',()=>{
 const a={id:'a',name:'Стрелок',characterInstanceId:'hero',x:30,y:20,floorId:'f',size:20};
 const b={...a,id:'b',x:90};
 const visuals=new Map(),painted=[],stack=[];
 let dx=0,dy=0;
 drawTokens({
  ctx:{save(){stack.push([dx,dy]);},restore(){[dx,dy]=stack.pop();},setTransform(){},translate(x,y){dx+=x;dy+=y;},drawImage(){painted.push([dx,dy]);}},
  camera:{x:0,y:0,scale:1},viewport:{w:150,h:100},dpr:1,tokens:{a,b},index:{query:()=>[a,b]},visuals,moving:new Set(),
  queue:[],artwork:{begin(){},get:()=>({})},delta:16,floorId:'f',headingWedges:[],impactOffsets:new Map([['a',{floorId:'f',x:-3,y:1}]])
 });
 assert.deepEqual(painted,[[-3,1],[0,0]]);
 assert.deepEqual([a.x,a.y,visuals.get('a').x,visuals.get('a').y],[30,20,30,20]);
});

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

test('realtime follower smooths irregular packets without overshooting or extrapolating',()=>{
 const visual={x:0,y:0};
 for(let now=16;now<=1184;now+=16){
  const x=now<64?10:now<304?20:70;
  const before=visual.x;
  followTokenPosition(visual,{x,y:0},now,16);
  assert.ok(visual.x>=before&&visual.x<=x);
  if(now===304)assert.ok(visual.x<40,'late packet should not snap the token');
 }
 assert.equal(visual.x,70);
 followTokenPosition(visual,{x:20,y:0},1200,16);
 assert.ok(visual.x<70&&visual.x>20);
});

test('remote playout maintains motion when position updates arrive in bursts',()=>{
 const visual={x:0,y:0};
 const arrivals=[30,110,110,245,245,340,340,400,485];
 let received=0,target={x:0,y:0};
 for(let now=0;now<=650;now+=5){
  while(received<arrivals.length&&arrivals[received]===now){
   target={x:5*(received+1),y:0};
   queueRemoteTokenPosition(visual,target,{stream:1,index:received+1,time:received*50,first:50,final:received===arrivals.length-1},now);
   received++;
  }
  const before=visual.x;
  followTokenPosition(visual,target,now,5);
  assert.ok(visual.x>=before&&visual.x<=target.x);
  if(now>130&&now<=580)assert.ok(Math.abs(visual.x-before-.5)<1e-8);
 }
 assert.equal(visual.x,45);
});

test('remote playout bounds server bursts and eases back in after a long pause',()=>{
 const visual={x:0,y:0};
 let target;
 for(let i=1;i<=200;i++){
  target={x:i,y:0};
  queueRemoteTokenPosition(visual,target,{stream:1,index:i,time:0,first:50,final:i===200},0);
 }
 assert.ok(visual.remotePositions.samples.length<=16);
 assert.ok(visual.remotePositions.samples.at(-1).time<=250);
 followTokenPosition(visual,target,800,16);
 assert.equal(visual.x,200);
 target={x:230,y:0};
 queueRemoteTokenPosition(visual,target,{stream:2,index:1,time:0,first:50,final:true},1000);
 followTokenPosition(visual,target,1000,16);
 assert.equal(visual.x,200);
 followTokenPosition(visual,target,1125,16);
 assert.equal(visual.x,215);
 followTokenPosition(visual,target,1150,16);
 assert.equal(visual.x,230);
});

test('remote heading takes the short arc and the marker turns opaque under the cursor',()=>{
 const visual={heading:350};
 assert.equal(followTokenHeading(visual,10,16),true);
 assert.ok(visual.heading>350&&visual.heading<360);
 for(let i=0;i<60;i++)followTokenHeading(visual,10,16);
 assert.equal(visual.heading,10);
 followTokenHeading(visual,0,16,true);
 assert.equal(visual.heading,0);
 const points=[],alphas=[];
 const ctx={save(){},restore(){},translate(){},rotate(){},scale(){},beginPath(){},closePath(){},
  moveTo(x,y){points.push([x,y]);},lineTo(){},fill(){alphas.push(this.globalAlpha);},stroke(){}};
 drawHeadingWedge(ctx,50,50,20,0,false);
 drawHeadingWedge(ctx,50,50,20,0,true);
 assert.deepEqual(points,[[31,0],[31,0]]);
 assert.deepEqual(alphas,[.48,1]);
});

test('group preview keeps formation outside the original viewport and leaves authoritative coordinates intact',()=>{
 const entries=[{id:'a',x:300},{id:'b',x:340}].map(t=>({...t,y:200,size:20,floorId:'f',name:t.id}));
 const members=new Map(entries.map(t=>[t.id,{x:t.x,y:t.y}]));
 const visuals=new Map();
 drawTokens({
  ctx:{save(){},restore(){},setTransform(){},drawImage(){}},
  camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},dpr:1,tokens:Object.fromEntries(entries.map(t=>[t.id,t])),
  index:{query:()=>[]},visuals,moving:new Set(),queue:[],artwork:{begin(){},get:()=>({})},
  delta:16,floorId:'f',drag:{type:'tokenGroup',floorId:'f',members,dx:-280,dy:-170}
 });
 assert.deepEqual([...visuals.values()].map(v=>[v.x,v.y]),[[20,30],[60,30]]);
 assert.deepEqual(entries.map(t=>t.x),[300,340]);
});

test('visible token layers collect heading markers regardless of ownership',()=>{
 const entries=[
  {id:'owned',name:'Owned',x:30,y:50,floorId:'f',size:20,lookAngle:0,ownerIds:['viewer']},
  {id:'other',name:'Other',x:60,y:50,floorId:'f',size:20,lookAngle:270,ownerIds:['someone-else']},
  {id:'transparent',name:'Transparent',x:90,y:50,floorId:'f',size:20,lookAngle:45,opacity:0}
 ];
 const headingWedges=[];
 drawTokens({
  ctx:{save(){},restore(){},setTransform(){},drawImage(){}},
  camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},dpr:1,tokens:Object.fromEntries(entries.map(t=>[t.id,t])),
  index:{query:()=>entries},visuals:new Map(),moving:new Set(),queue:[],artwork:{begin(){},get:()=>({})},
  delta:16,floorId:'f',hover:{x:30,y:50},headingWedges
 });
 assert.deepEqual(headingWedges.map(({id,heading,hovered})=>[id,heading,hovered]),[['owned',0,true],['other',270,false]]);
});

test('only visible tokens retain their markers above the mask in both viewer roles',t=>{
 const document=globalThis.document;
 const node=()=>({children:[],style:{},attributes:{},
  get lastChild(){return this.children.at(-1);},
  append(child){this.children.push(child);child.parentNode=this;},
  replaceChildren(){for(const child of [...this.children])child.remove();},
  remove(){this.parentNode.children.splice(this.parentNode.children.indexOf(this),1);this.parentNode=null;},
  setAttribute(key,value){this.attributes[key]=value;}
 });
 globalThis.document={createElementNS:node};
 t.after(()=>{globalThis.document=document;});
 const mask=node(),tokenHeadingOverlay=new TokenHeadingOverlay(),source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const draw=source.slice(source.indexOf(' const visibleHeadings=headingWedges'),source.indexOf(' if(gm)drawPresetDropTarget();'));
 const marker={id:'inside',x:30,y:50,radius:10,heading:180,hovered:true,alpha:1};
 const headingWedges=[marker,{...marker,id:'outside',x:70}];
 const context={
  ctx:{},boundaryFeather:{mask:null},tokenHeadingOverlay,visionMask:{overlay:mask},headingWedges,visionContains,dpr:1,currentFloorID:'f',state:{},
  camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},now:0,actionImpacts:{drawForeground(options,overlay){assert.equal(overlay,mask);assert.equal(options.visible({x:70,y:50}),false);}},
  visuals:new Map(headingWedges.map(({id,x,y})=>[id,{x,y}])),pointInRenderBounds:()=>true,
  wallVision:{mode:'selected',floorId:'f',masks:[[{x:28,y:0},{x:65,y:0},{x:65,y:100},{x:28,y:100}]]}
 };
 // The visible token points left, through the edge of the mask.
 runInNewContext(draw,{...context,gm:false});
 const svg=mask.lastChild,path=svg.lastChild;
 assert.equal(svg.children.length,1);
 assert.equal(path.attributes.transform,'translate(30 50) rotate(180) translate(13 0)');
 assert.equal(path.attributes.opacity,'1');
 runInNewContext(draw,{...context,gm:true});
 assert.equal(svg.lastChild,path);
 runInNewContext(draw,{...context,gm:true,wallVision:{mode:'none',floorId:'f'}});
 assert.equal(svg.children.length,0);
});
