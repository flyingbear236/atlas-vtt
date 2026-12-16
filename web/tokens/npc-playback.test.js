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

test('late slowdown holds forward progress and a different route snaps onto its own side of a wall',()=>{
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
  assert.ok(current.x>=prior);
  prior=current.x;
 }
 assert.deepEqual(sample(playback,12000),pose(60,10));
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
