import {test} from 'node:test';
import assert from 'node:assert/strict';
import {VisionMemory} from './vision-memory.js';
import {ManeuverSight} from './maneuver-sight.js';

const mark=(x)=>({target:'ghost',x,y:20,size:10});
const update={changes:[
 {target:'ghost',at:.2,mark:mark(10)},
 {target:'ghost',at:.5},
 {target:'ghost',at:.8,mark:mark(50)}
]};

test('a late frame consumes all discoveries and inspections in server order',()=>{
 for(const frames of [[0,.22,.52,.79,1],[0,.4,1],[1]]){
  const memory=new VisionMemory();
  let time=0;
  memory.accept(update,()=>time);
  for(const frame of frames){time=frame;memory.frame();}
  assert.deepEqual(memory.marks.get('ghost'),mark(50));
  assert.equal(memory.pending.size,0);
 }
 const instant=new VisionMemory();
 instant.accept(update);
 assert.deepEqual(instant.marks.get('ghost'),mark(50));
});

test('a new observer snapshot supersedes queued observations and reconnect does not replay them',()=>{
 const memory=new VisionMemory();
 memory.accept(update,()=>0);
 memory.accept({reset:true,changes:[{target:'ghost',at:1,mark:mark(80)}]});
 memory.finish();
 assert.deepEqual(memory.marks.get('ghost'),mark(80));
 memory.clear();
 assert.equal(memory.marks.size,0);
});

test('a circle appears after the buffered token disappears, and cannot duplicate its sprite',()=>{
 const memory=new VisionMemory(),arcs=[];
 const ctx={save(){},restore(){},setTransform(){},setLineDash(){},beginPath(){},moveTo(){},stroke(){},arc(...args){arcs.push(args);}};
 let time=.1;
 memory.accept({changes:[{target:'ghost',at:.35,mark:mark(10)}]},()=>time);
 const draw=(tokens={},sight)=>memory.draw(ctx,{x:0,y:0,scale:2},200,200,1,tokens,sight,'#fff');
 memory.frame();draw();assert.equal(arcs.length,0);
 time=.36;memory.frame();draw({}, {poses:new Map([['ghost',{}]])});assert.equal(arcs.length,0);
 draw({ghost:{}});assert.equal(arcs.length,0);
 draw();assert.deepEqual(arcs[0].slice(0,3),[20,40,10]);
});

test('with storage disabled, a skipped discovery reports once without a live token',()=>{
 for(const duration of [0,100]){
  const notices=[],sight=new ManeuverSight(null,n=>notices.push(n)),moves=new Map();
  const event={observer:'hero',target:'ghost',face:0,start:.35,end:.41,first:{x:4,y:3,heading:0},last:{x:5,y:3,heading:0}};
  const msg={sceneId:'s',revision:7,sight:{floorId:'f',mover:'ghost',events:[event],faces:[{token:{id:'ghost'}}]}};
  const options={sceneId:'s',floorId:'f',context:'ctx',tokens:{},moves,now:0,duration,memoryEnabled:false};
  sight.accept(msg,options);
  sight.frame(90,'ctx',moves);sight.frame(120,'ctx',moves);
  sight.accept(msg,options);
  assert.deepEqual(notices,[1]);
  assert.deepEqual(options.tokens,{});
 }
});
