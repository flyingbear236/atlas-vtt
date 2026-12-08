import {test} from 'node:test';
import assert from 'node:assert/strict';
import {canMoveTokenSegment,constrainTokenMovement} from './movement-geometry.js';
import {obstacleContact} from './obstacle-collision.js';
import {ObstacleEditor,splitObstacle} from './obstacle-editor.js';

const point=(x,y)=>({x,y});
function scene(edges){
 return {floors:{f:{walkableMode:'unrestricted',geometryRevision:1}},obstacles:{floorId:'f',edges}};
}

test('full segment and shared endpoints block fast cursors without trapping a token already on the wall',()=>{
 const state=scene([[20,-50,20,20],[20,20,20,50]]);
 for(const [a,b] of [
  [point(-999999,0),point(999999,0)],[point(0,20),point(40,20)],[point(0,0),point(20,0)]
 ])assert.equal(canMoveTokenSegment(state,'f',a,b),false);
 for(const [a,b] of [
  [point(19,0),point(19,40)],[point(20,0),point(20,40)],[point(20,0),point(30,0)]
 ])assert.equal(canMoveTokenSegment(state,'f',a,b),true);
 assert.equal(canMoveTokenSegment(scene([[2,2,4,4]]),'f',point(0,4),point(4,0)),false);
});

test('sliding stays on the anchor side and an open span is traversable',()=>{
 const state=scene([[20,-50,20,20],[20,20,20,50]]);
 const from=point(0,0),target=point(40,30);
 const position=constrainTokenMovement(state,'f',from,target);
 assert.ok(position.x<20&&position.x>19.99);
 assert.ok(position.y>29.9);
 assert.equal(canMoveTokenSegment(state,'f',from,position),true);
 state.obstacles.edges=[[20,20,20,50]];
 assert.deepEqual(constrainTokenMovement(state,'f',from,point(40,0)),point(40,0));
});

test('obstacle edges compose with render bounds, and bypass leaves the area limits active',()=>{
 const state=scene([[20,0,20,50]]);
 const rectangle={outer:[point(0,0),point(50,0),point(50,50),point(0,50)]};
 Object.assign(state.floors.f,{walkableMode:'restricted',walkableComponents:[{polygon:rectangle}],
  renderBounds:{outer:[point(0,0),point(45,0),point(45,25),point(0,25)]}});
 const from=point(10,10),target=point(50,35),adjusted=constrainTokenMovement(state,'f',from,target);
 assert.ok(adjusted.x<20&&adjusted.y<=25);
 assert.ok(canMoveTokenSegment(state,'f',from,adjusted));
 assert.ok(canMoveTokenSegment(state,'f',from,point(30,10),{ignoreObstacles:true}));
 assert.equal(canMoveTokenSegment(state,'f',from,target,{ignoreObstacles:true}),false);
 state.obstacles.floorId='other';
 assert.ok(canMoveTokenSegment(state,'f',from,point(30,10)));
});

test('a diagonal cursor can leave a joined corner through successive valid segments',()=>{
 const state=scene([[20,0,20,30],[20,30,45,30]]);
 let from=point(5,5);
 for(const target of [point(30,15),point(30,28),point(19,35),point(32,38),point(50,50)]){
  const to=constrainTokenMovement(state,'f',from,target);
  assert.ok(canMoveTokenSegment(state,'f',from,to));
  from=to;
 }
 assert.deepEqual(from,point(50,50));
});

test('spatial query finds the first crossing on a floor with 8192 segments',()=>{
 const edges=Array.from({length:8192},(_,i)=>{
  const x=i%128*100,y=(i/128|0)*100;
  return [x,y,x+30,y+30];
 });
 edges[8191]=[-999999,500000,999999,-500000];
 assert.equal(obstacleContact(edges,point(1115,520),point(1125,520)).parameter,.5);
 assert.equal(obstacleContact(edges,point(1120,560),point(1160,580)),null);
});

test('inserting a door preserves both wall spans and connects shared nodes',()=>{
 const wall={a:'a',b:'b',kind:'wall',presetId:'masonry',overrides:{blocksMovement:true}};
 const geometry={nodes:{a:point(0,0),b:point(200,0)},segments:{original:wall}};
 let sequence=0;
 const patch=splitObstacle(geometry,'original',point(100,5),{kind:'door',presetId:'wooden',overrides:{}},()=>String(++sequence));
 assert.deepEqual(Object.values(patch.nodes),[point(68,0),point(132,0)]);
 const door=Object.values(patch.segments).find(s=>s.kind==='door');
 const tail=Object.values(patch.segments).find(s=>s.b==='b');
 assert.equal(patch.segments.original.a,'a');
 assert.equal(patch.segments.original.b,door.a);
 assert.equal(tail.a,door.b);
 assert.equal(tail.presetId,'masonry');
 assert.equal(geometry.segments.original.b,'b');
});

test('a chain can continue and close by snapping to existing nodes',()=>{
 const geometry={nodes:{start:point(0,0),end:point(200,0)},segments:{existing:{a:'start',b:'end',kind:'wall'}}};
 const patches=[];
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{
  context:()=>({revision:2}),newSegment:()=>({kind:'wall'}),updateMode(){},patch:patch=>patches.push(patch)
 });
 editor.chainPoint(point(2,1),geometry,8);
 editor.chainPoint(point(0,200),geometry,8);
 editor.chainPoint(point(201,1),geometry,8);
 editor.chainPoint(point(1,1),geometry,8);
 assert.equal(patches.length,1);
 const [shared]=Object.keys(patches[0].nodes);
 const [first,second,third]=Object.values(patches[0].segments);
 assert.deepEqual([first.a,first.b,second.a,second.b,third.a,third.b],['start',shared,shared,'end','end','start']);
 assert.equal(editor.chain,null);
});
