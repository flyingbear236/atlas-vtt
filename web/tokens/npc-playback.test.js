import assert from 'node:assert/strict';
import {test} from 'node:test';
import {NPCClock,NPCPlayback} from './npc-playback.js';
import {VisionMemory} from '../vision/vision-memory.js';
import {drawTokens} from './token-renderer.js';

const token={id:'npc',floorId:'f',name:'NPC',characterInstanceId:'npc-character',size:10,color:'#a0b0c0',rotation:0};
const pose=(x,y=0,heading=0)=>({x,y,heading});
const step=(start,end,from,to)=>({start,end,from,to});
const update=(serverTime,version,active,next)=>({serverTime,plans:{npc:{version,token,active,next}}});
const sample=(playback,now)=>playback.frame(now).get('npc')?.pose;

test('ordered route deltas retain portraits, replace or clear displays, and release shared assets',()=>{
 const p=new NPCPlayback(),active=step(0,2000,pose(0),pose(100));
 const asset={id:'shared'},display={id:'hero'},other={...token,id:'other'};
 const send=(serverTime,plans)=>p.apply({serverTime,plans},serverTime);
 send(0,{npc:{version:1,active,token,display,asset},other:{version:1,active,token:other,asset}});
 const frame=p.frame(10),position=frame.get('npc').pose;
 assert.equal(p.activeCount,2);
 send(20,{npc:{version:2,baseVersion:1,active}});
 assert.equal(p.frame(30),frame);
 assert.equal(p.plans.get('npc').pose,position);
 assert.equal(p.plans.get('npc').plan.token,token);
 assert.equal(p.plans.get('npc').plan.display,display);
 send(40,{npc:{version:2,baseVersion:2,display:{id:'updated'},active}});
 send(35,{npc:{version:2,baseVersion:1,active}});
 assert.equal(p.plans.get('npc').plan.display.id,'updated');
 send(50,{npc:{version:3,baseVersion:2,clearDisplay:true,active}});
 assert.equal(p.plans.get('npc').plan.display,undefined);
 assert.deepEqual(send(60,{npc:{version:4,baseVersion:3,finalPose:pose(4,5,90)}}),[{...token,x:4,y:5,lookAngle:90}]);
 assert.equal(p.activeCount,1);
 assert.equal(p.assets.shared,asset);
 send(70,{other:{version:2}});
 assert.equal(p.activeCount,0);
 assert.equal(p.assets.shared,undefined);
 assert.equal(p.assetRefs.size,0);
});

test('missing route baseline requests one resync and never revives a cancelled appearance',()=>{
 const p=new NPCPlayback(),active=step(0,1000,pose(0),pose(10));
 const delta={serverTime:20,plans:{npc:{version:2,baseVersion:1,active}}};
 p.apply(update(0,1,active),0);
 p.apply(undefined,10,10,true);
 assert.equal(p.apply(delta,20),null);
 assert.deepEqual(p.apply(delta,25),[]);
 assert.equal(sample(p,30),undefined);
 p.apply(update(40,3,active),40,40,true);
 assert.equal(p.activeCount,1);
 assert.deepEqual(p.apply(delta,50),[]);
 assert.equal(p.plans.get('npc').plan.version,3);
 assert.equal(p.apply({...delta,plans:{npc:{version:5,baseVersion:4,active}}},60),null);
 assert.equal(p.activeCount,0);
});

test('offscreen NPCs keep their live pose without requesting visibility or artwork',()=>{
 const p=new NPCPlayback(),visuals=new Map();
 p.apply(update(0,1,step(0,1000,pose(300),pose(500))),0);
 const npc=p.frame(500);
 drawTokens({ctx:{save(){},restore(){},setTransform(){}},npc,npcVisible:()=>assert.fail('offscreen vision check'),
  camera:{x:0,y:0,scale:1},viewport:{w:100,h:100},dpr:1,tokens:{npc:token},index:{query:()=>[]},
  visuals,moving:new Set(),queue:[],artwork:{begin(){},get(){assert.fail('offscreen artwork');}},floorId:'f'});
 assert.equal(visuals.get('npc').x,400);
});

function synchronizedClock(offset,delay){
 const clock=new NPCClock();
 let nonce;
 clock.ping(0,msg=>{
  nonce=msg.diagnosticNonce;
  return true;
 });
 clock.pong({diagnosticNonce:nonce,serverTime:offset+delay},2*delay);
 return clock;
}

test('one server timestamp animates identical poses through uneven delivery, waits and turns',()=>{
 const a=new NPCPlayback(synchronizedClock(100000,15));
 const b=new NPCPlayback(synchronizedClock(98000,250));
 const active=step(101000,102000,pose(0),pose(40,0,350));
 const next=step(102500,103000,pose(40,0,350),pose(40,0,10));
 const plan=update(100600,1,active,next);
 a.apply(plan,615);
 b.apply(plan,2850);
 for(const server of [100950,101375,102250,102750,103100]){
  assert.deepEqual(sample(a,server-100000),sample(b,server-98000));
 }
 assert.deepEqual(sample(a,2750),pose(40,0,0));
 assert.deepEqual(sample(a,9000),pose(40,0,10));
 assert.equal(a.nextFrameAt,Infinity);
});

test('late slowdown preserves forward progress and a different route snaps onto its own side of a wall',()=>{
 const playback=new NPCPlayback(synchronizedClock(100000,20));
 playback.apply(update(100550,1,step(101000,111000,pose(0),pose(100))),570);
 assert.equal(sample(playback,6000).x,50);
 // The slowdown was committed five seconds earlier. The old pose is
 // already outside the replacement segment and cannot be blended across it.
 playback.apply(update(101000,2,step(101000,111000,pose(0,10),pose(50,10))),6000);
 assert.deepEqual(sample(playback,6000),pose(25,10));
 playback.apply(update(106000,3,step(106000,111000,pose(20,10),pose(60,10))),6000);
 assert.equal(sample(playback,6000).x,25);
 let prior=25;
 for(let now=6020;now<8000;now+=20){
  const current=sample(playback,now);
  assert.equal(current.y,10);
  assert.ok(current.x>prior);
  prior=current.x;
 }
 assert.deepEqual(sample(playback,12000),pose(60,10));
});

test('an effect changing speed mid-leg neither pulls the NPC back nor freezes it until the server catches up',()=>{
 const p=new NPCPlayback();
 p.apply(update(0,1,step(0,1000,pose(0),pose(100))),0);
 assert.equal(sample(p,500).x,50);
 // Entered the area at 40. By delivery the client is five units ahead.
 p.apply(update(400,2,step(400,1600,pose(40),pose(100))),500);
 assert.equal(sample(p,500).x,50);
 let previous=50;
 for(let now=520;now<=800;now+=20){
  const x=sample(p,now).x;
  assert.ok(x>previous&&x-previous<=1.00001);
  previous=x;
 }
 assert.equal(previous,60);
});

test('stop, stale updates, region reset and reconnect cannot restore cancelled movement',()=>{
 const playback=new NPCPlayback(synchronizedClock(100000,20));
 const active=step(101000,115000,pose(0),pose(140));
 playback.apply(update(100550,1,active),570);
 playback.apply(update(101250,2),1300);
 playback.apply(update(101100,1,active),1400);
 assert.equal(sample(playback,1400),undefined);
 playback.apply(update(101500,3,active),1520);
 playback.apply(undefined,1700,1700,true);
 assert.equal(sample(playback,1700),undefined);
 playback.clear();
 playback.apply(update(102000,3,active),2020,2020,true);
 assert.deepEqual(sample(playback,5000),pose(40));
});

test('a late update follows the old corner and does not jump into the forecast',()=>{
 const p=new NPCPlayback();
 p.apply(update(0,1,step(0,1000,pose(0),pose(100))),0);
 assert.equal(sample(p,850).x,85);
 const turn=step(1000,1200,pose(100,0,90),pose(100,20,90));
 const next=step(1200,2000,pose(100,20),pose(180,20));
 p.apply(update(1200,2,turn,next),1250);
 let prior=pose(85),corner=false;
 for(let now=1250;now<2000;now+=10){
  const at=sample(p,now);
  assert.ok(at.y===0||at.x===100||at.y===20);
  if(at.x<100)assert.equal(at.heading,0);
  if(at.y>0&&at.y<20)assert.equal(at.heading,90);
  assert.ok(Math.hypot(at.x-prior.x,at.y-prior.y)<5);
  if(at.y>0&&at.y<20)corner=true;
  prior={...at};
 }
 assert.ok(corner);
 assert.deepEqual(sample(p,2100),pose(180,20));
});

test('a GM grip survives plan refresh, releases on the path and never crosses floors',()=>{
 const p=new NPCPlayback(),active=step(0,2000,pose(0),pose(200));
 p.apply(update(0,1,active),0);
 assert.equal(sample(p,200).x,20);
 assert.equal(p.frame(300,'npc').get('npc').pose.x,20);
 p.apply(update(400,2,step(400,2000,pose(40),pose(200))),400);
 assert.equal(p.frame(450,'npc').get('npc').pose.x,20);
 assert.equal(sample(p,460).x,20);
 assert.ok(sample(p,480).x<25);
 const other=update(500,3,active);
 other.plans.npc.token={...token,floorId:'upstairs'};
 p.apply(other,500);
 assert.equal(sample(p,500).x,50);
});

test('a fresh plan each paint cannot pin a moving NPC to the last displayed position',()=>{
 const p=new NPCPlayback(),leg=step(0,2000,pose(0),pose(200));
 p.apply(update(0,1,leg),0);
 sample(p,0);
 for(let i=1;i<=30;i++){
  p.apply(update(i*16,i+1,leg),i*16);
  sample(p,i*16);
 }
 assert.ok(sample(p,480).x>=47);
});

test('prefetch never becomes a selectable representation, and a delayed flash still leaves a memory mark',()=>{
 const playback=new NPCPlayback(synchronizedClock(100000,250));
 const active=step(101000,102000,pose(0),pose(20));
 playback.apply(update(100600,1,active),850);
 const ctx={save(){},restore(){},setTransform(){},drawImage(){}};
 const frame=playback.frame(1450),visuals=new Map(),moving=new Set(),drawn=new Set(),tokens={};
 const render=allows=>drawTokens({ctx,npc:frame,npcVisible:allows,npcDrawn:drawn,
  camera:{x:0,y:-10,scale:1},viewport:{w:100,h:100},dpr:1,tokens,index:{query:()=>[]},visuals,moving,queue:[],
  requestImage:()=>null,artwork:{begin(){},get(){return {}; }},headingWedges:[],floorId:'f'});
 render(()=>false);
 assert.equal(drawn.size,0);
 render(()=>true);
 assert.ok(drawn.has('npc'));
 assert.deepEqual(tokens,{});
 assert.equal(visuals.size,0);
 assert.equal(moving.size,0);

 const memory=new VisionMemory(),last={x:14,y:0,size:10};
 // Delivery at 1.9s and 2.2s for an encounter at 1.4–1.7s.
 memory.accept({changes:[{target:'npc',at:0.4}]});
 playback.apply(update(101700,2),2200);
 memory.accept({changes:[{target:'npc',mark:last,at:0.7}]});
 assert.deepEqual(memory.marks.get('npc'),last);
 assert.equal(sample(playback,2200),undefined);
});

test('automatic pause holds the last pose and accepts the authoritative stop delta',()=>{
 const p=new NPCPlayback();
 p.apply(update(0,1,step(0,5000,pose(0),pose(100))),0);
 const x=sample(p,1000).x;
 p.pause();
 p.frame(8000);
 assert.equal(p.activeCount,0);
 assert.equal(p.plans.get('npc').pose.x,x);
 const final=p.apply({serverTime:1100,plans:{npc:{version:2,baseVersion:1,finalPose:pose(22)}}},8000);
 assert.equal(final[0].x,22);
 assert.equal(p.plans.size,0);
});
