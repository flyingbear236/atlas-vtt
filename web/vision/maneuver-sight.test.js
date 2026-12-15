import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ManeuverSight,passageProgress} from './maneuver-sight.js';
import {ActionVisualGate} from '../actions/action-visual-gate.js';
import {confirmedCombatPose,drawTokens,startConfirmedCombatMove} from '../tokens/token-renderer.js';

function setup(duration=1000){
 const t={id:'t',floorId:'f',name:'Band',asset:'avatar',characterInstanceId:'c',size:20,x:80,y:50,lookAngle:1};
 const face={token:{...t,x:10},display:{resources:{ammo:{current:4}}}};
 const pose=(x,heading)=>({x,y:50,heading});
 const event=(start,end,x)=>({start,end,target:'t',observer:'a',face:0,first:pose(x,359),last:pose(x+10,1)});
 const msg={sceneId:'s',revision:7,sight:{floorId:'f',mover:'t',events:[event(.1,.2,10),event(.6,.7,50)],faces:[face],assets:{avatar:{width:32}}}};
 const moves=new Map(),tokens={},delivered=[];
 const playback=new ManeuverSight((facts,faces)=>delivered.push({facts,faces}));
 const options={sceneId:'s',floorId:'f',context:'p',tokens,moves,now:100,duration};
 const frame=t=>playback.frame(100+t,'p',moves);
 return {playback,options,delivered,msg,moves,frame,t,tokens};
}

test('two appearances use only the authorized endpoints and never insert a live token',()=>{
 const {playback,options,msg,frame,tokens,delivered}=setup();
 assert.ok(playback.accept(msg,options));assert.equal(playback.accept(msg,options),false);
 assert.equal(delivered.length,1);assert.equal(delivered[0].faces[0].display.resources.ammo.current,4);
 assert.equal(frame(50).poses.size,0);
 const p=frame(150).poses.get('t').pose;
 assert.ok(Math.abs(p.x-15)<1e-8);assert.ok(Math.abs(p.heading)<1e-8);
 assert.equal(frame(400).poses.size,0);assert.ok(Math.abs(frame(650).poses.get('t').pose.x-55)<1e-8);
 assert.deepEqual(tokens,{});assert.equal(frame(1000),null);assert.equal(playback.assets,undefined);
 assert.equal(playback.latest.observations.at(-1).last.x,60);
});

test('memory receives facts before drawing, including zero duration, low fps, cancellation and replacement',()=>{
 for(const duration of [0,1000]){
  const {playback,options,msg,frame,delivered}=setup(duration);
  playback.accept(msg,options);assert.equal(delivered[0].facts.observations.length,2);
  assert.equal(frame(1100),null);assert.equal(delivered.length,1);
  playback.accept({...msg,revision:8},options);playback.accept({...msg,revision:9},options);
  assert.equal(delivered.length,3);assert.equal(playback.frame(110,'other',new Map()),null);
  assert.equal(playback.active,null);playback.clear();assert.equal(playback.latest,null);
 }
});

test('strict contours, observer position, angle and encounter read the same progress',()=>{
 const {playback,options,msg,moves,frame}=setup();
 const path=startConfirmedCombatMove({x:0,y:0,lookAngle:350},{x:100,y:0,lookAngle:10},100,1000);
 moves.set('a',path);msg.sight.mover='a';
 msg.sight.masks=[{at:0,points:[]},{at:.15,points:[{x:15,y:1}]},{at:.5,points:[{x:50,y:0}]}];
 const view={predictionEyes:[{id:'a'},{id:'b'}],masks:[[],[{x:10,y:40}]]};
 playback.accept(msg,options);
 assert.equal(frame(180).poses.size,1);
 assert.equal(passageProgress(path,280),.15);
 const pose=confirmedCombatPose(path,280);assert.equal(pose.x,15);assert.equal(pose.heading,353);
 const mask=playback.mask(view);assert.equal(mask.masks[0][0].x,15);assert.equal(mask.masks[1],view.masks[1]);assert.equal(playback.mask(view),mask);
 moves.delete('a');assert.equal(frame(200),null);assert.equal(playback.mask(view),null);
 assert.equal(path.masks,undefined);
});

test('turn in place takes the same signed half-turn as the executed segment, even off region',()=>{
 const {playback,options,msg,frame}=setup();
 msg.sight.mover='a';
 const eyeMove=startConfirmedCombatMove({x:0,y:0,lookAngle:0},{x:0,y:0,lookAngle:180},100,1000);
 playback.accept(msg,{...options,eyeMove});
 assert.equal(confirmedCombatPose(frame(500).passage,600).heading,90);
 assert.equal(playback.hides('t'),true);
 assert.equal(frame(1000),null);
});

test('a visual consequence waits for the displayed private contour and fires once',()=>{
 const gate=new ActionVisualGate(),shown=[];
 const move={fromX:0,fromY:0,toX:100,toY:0,start:100,duration:1000,masks:[{at:0},{at:.3},{at:.5}]};
 const moves=new Map([['a',move]]),tokens={a:{floorId:'f'}};
 gate.atMovement('hit',{tokenId:'a',floorId:'f',progress:.4},null,move,(_,contact)=>shown.push(contact.x));
 const draw=now=>gate.advanceMovement(now,tokens,new Map(),moves,'f');
 draw(520);assert.deepEqual(shown,[]);
 draw(610);draw(700);assert.deepEqual(shown,[40]);
});

test('a live final appearance replaces a passive sprite once with no extra hit targets',()=>{
 const {playback,options,msg,frame,tokens,t}=setup();
 tokens.t=t;msg.sight.events[1].end=1;
 playback.accept(msg,options);
 const requests=[],visuals=new Map(),headingWedges=[];
 const draw=elapsed=>{
  const sight=frame(elapsed);headingWedges.length=0;
  drawTokens({sight,ctx:{save(){},restore(){},setTransform(){},drawImage(){}},camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},dpr:1,tokens,index:{query:()=>[t]},
   visuals,moving:new Set(),queue:[],artwork:{begin(){},get:()=>({})},delta:16,floorId:'f',headingWedges,requestImage:path=>requests.push(path)});
 };
 draw(150);assert.equal(headingWedges.length,1);assert.equal(headingWedges[0].history,true);
 assert.equal(visuals.get('t').x,80);assert.equal(playback.hides('t'),true);
 draw(300);assert.equal(headingWedges.length,0);
 draw(1000);assert.equal(headingWedges.length,1);assert.equal(headingWedges[0].history,undefined);
 assert.equal(playback.hides('t'),false);assert.deepEqual(requests,['avatar/token.png','avatar/token.png']);
});

test('union visibility deduplicates simultaneous observations without losing the individual facts',()=>{
 const {playback,options,msg,frame}=setup();
 msg.sight.events.splice(1,0,{...msg.sight.events[0],observer:'second'});
 playback.accept(msg,options);assert.equal(frame(150).poses.size,1);
 assert.deepEqual(playback.latest.observations.map(e=>e.observer),['a','second','a']);
});

test('a second continuous view keeps the live token while the passing eye receives its own facts',()=>{
 const {playback,options,msg,frame,tokens,t}=setup();
 tokens.t=t;
 msg.sight.live={t:true};
 playback.accept(msg,options);
 assert.equal(frame(150),null);assert.equal(playback.hides('t'),false);
 assert.equal(playback.latest.observations[0].face,0);
 delete msg.sight.live;
 msg.sight.events.unshift({...msg.sight.events[0],start:0,end:1,observer:'other'});
 playback.accept({...msg,revision:8},options);
 assert.equal(frame(400),null);assert.equal(playback.latest.observations.length,3);
});
