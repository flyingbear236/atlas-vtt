import {test} from 'node:test';
import assert from 'node:assert/strict';
import {buildMarkerChains,wallMarkerRows,markerLayout,markerOrientation,markerCount,markerAlpha,visitVisibleMarkers,chipPath,presetMarkerSVG,drawWallMarkers} from './obstacle-markers.js';
import {ObstacleEditor,STANDARD_PRESETS} from './obstacle-editor.js';
const p=(x,y)=>({x,y});
const F=[true,false], B=[false,false], E=[true,true], X=[false,true];
const order=['projectile','vision','move'];
const uniform=state=>order.map(key=>[key,[state,state]]);
function geometry(points,pairs,props=()=>({kind:'wall'})){
 const nodes=Object.fromEntries(points.map((point,i)=>['n'+i,point]));
 const segments=Object.fromEntries(pairs.map(([a,b],i)=>['e'+i,{a:'n'+a,b:'n'+b,...props(i)}]));return {nodes,segments};
}
const groups=g=>buildMarkerChains(Object.entries(g.segments),id=>g.nodes[id],(s,f)=>JSON.stringify([s.kind,s.effect||'',(s.side||0)*f]),()=>uniform(F));
const chainCounts=g=>groups(g).chains.map(c=>c.parts.length).sort((a,b)=>a-b);
const view={left:-1000,top:-1000,right:1000,bottom:1000};
const sequence=n=>Array.from({length:n-1},(_,i)=>[i,i+1]);
function anchors(chain,scale=1,bounds=view){const out=[];visitVisibleMarkers(chain,scale,bounds,(e,center,pos)=>out.push({id:e.id,center,pos}));return out;}

test('all three symmetric slots survive in compact mode including a fully blocked/free wall',()=>{
 for(const state of [B,F,E,X]){
  const compact=markerLayout(uniform(state),false),full=markerLayout(uniform(state),true);
  assert.deepEqual(compact.map(m=>m.key),order);assert.deepEqual(compact.map(m=>m.x),[-31,0,31]);
  assert.ok(compact.every(m=>m.compact&&m.y===0&&m.state===state));
  assert.ok(full.every(m=>!m.compact&&m.y===0&&m.mask===(state[0]?3:0)));
 }
});
test('direction is the destination normal, including reversed edges and independently configured effects',()=>{
 const rows=[['projectile',[F,F]],['vision',[B,F]],['move',[E,B]]];
 const layout=markerLayout(rows,false);
 assert.deepEqual(layout.map(({key,y,mask,compact,state})=>({key,y,mask,compact,state})),[
  {key:'projectile',y:0,mask:3,compact:true,state:F},
  {key:'vision',y:-19,mask:2,compact:false,state:F},
  {key:'move',y:19,mask:1,compact:false,state:E}]);
 const flipped=markerLayout(rows,false,true);assert.equal(flipped[1].y,19);assert.equal(flipped[1].mask,1);assert.equal(flipped[2].y,-19);assert.equal(flipped[2].mask,2);
 for(const [a,b] of [[p(0,0),p(100,0)],[p(0,0),p(0,100)],[p(100,100),p(0,0)],[p(0,100),p(100,0)]]){
  const {angle,flip}=markerOrientation(a,b),m=markerLayout([['vision',[F,B]]],false,flip)[0],len=Math.hypot(b.x-a.x,b.y-a.y),sign=Math.sign(m.y);
  assert.ok(Math.abs(-Math.sin(angle)*sign+(b.y-a.y)/len)<1e-10);assert.ok(Math.abs(Math.cos(angle)*sign-(b.x-a.x)/len)<1e-10);
 }
 const effectOnly=markerLayout([['move',[E,F]]],false);assert.equal(effectOnly.length,2);assert.equal(effectOnly.find(m=>m.y>0).state[1],true);assert.equal(effectOnly.find(m=>m.y<0).state[1],false);
 const blockedEffect=markerLayout([['move',[X,B]]],false);assert.equal(blockedEffect.length,1);assert.equal(blockedEffect[0].mask,0);assert.equal(blockedEffect[0].state[1],true);
});
test('projectile, movement and sight read their real independent policies, including open doors',()=>{
 const q={properties:{blocksMovement:true,movementSide:-1,movementEffectSide:1,blocksVision:true,actions:{default:true,projectile:false},effectSide:-1,crossingEffects:[{event:'move',effect:'slow'},{event:'action',category:'projectile',effect:'cover'}]},visionSide:1};
 assert.deepEqual(Object.fromEntries(wallMarkerRows(q)),{projectile:[E,F],vision:[F,B],move:[B,E]});
 assert.deepEqual(wallMarkerRows(q,true),uniform(F));
 assert.deepEqual(Object.fromEntries(wallMarkerRows({...q,properties:{actions:{default:false,projectile:true},actorEffects:['cover']}})).projectile,[X,X]);
 assert.deepEqual(Object.fromEntries(wallMarkerRows({properties:{actions:{default:false},crossingEffects:[{event:'action',category:'melee',effect:'only_melee'}]}})).projectile,[F,F]);
});
test('v10 silhouettes use a single closed path and the sidebar uses the same glyphs and colors',()=>{
 assert.equal(chipPath(3),'M-11 -11L0 -18L11 -11V11L0 18L-11 11Z');
 assert.equal(chipPath(1),'M-11 -7.5Q-11 -11 -7.5 -11H7.5Q11 -11 11 -7.5V11L0 18L-11 11Z');
 for(const mask of [0,1,2,3]){assert.equal((chipPath(mask).match(/M/g)||[]).length,1);assert.ok(chipPath(mask).endsWith('Z'));}
 const html=presetMarkerSVG('move',[E,B]);assert.match(html,/#191d20/);assert.match(html,/#f0f2f1/);assert.match(html,/#e4bf70/);assert.ok(html.includes(chipPath(1)));
});
test('straight runs, gentle zigzags, L shapes, rectangles and smooth closed loops',()=>{
 const line=geometry([p(0,0),p(30,0),p(60,0),p(90,0),p(120,0)],sequence(5));assert.deepEqual(chainCounts(line),[4]);
 const zig=geometry([p(0,0),p(30,5),p(60,0),p(90,5),p(120,0)],sequence(5));assert.deepEqual(chainCounts(zig),[4]);
 const l=geometry([p(0,0),p(50,0),p(100,0),p(100,50),p(100,100)],sequence(5));assert.deepEqual(chainCounts(l),[2,2]);
 const rectangle=geometry([p(0,0),p(50,0),p(100,0),p(100,50),p(100,100),p(50,100),p(0,100),p(0,50)],[...sequence(8),[7,0]]);assert.deepEqual(chainCounts(rectangle),[2,2,2,2]);
 const n=24,ring=geometry(Array.from({length:n},(_,i)=>p(50*Math.cos(i*2*Math.PI/n),50*Math.sin(i*2*Math.PI/n))),[...sequence(n),[n-1,0]]);assert.deepEqual(chainCounts(ring),[24]);assert.equal(anchors(groups(ring).chains[0]).length,1);
 assert.equal(anchors(groups(line).chains[0]).length,1);assert.deepEqual(anchors(groups(line).chains[0])[0].center,p(60,0));
});
test('different properties, sharp turn and junctions separate; reverse storage order is normalized',()=>{
 const line=[p(0,0),p(100,0),p(200,0)];
 assert.deepEqual(chainCounts(geometry(line,[[0,1],[2,1]],i=>({kind:'wall',side:i?1:-1}))),[2]);
 assert.deepEqual(chainCounts(geometry(line,[[0,1],[2,1]],()=>({kind:'wall',side:1}))),[1,1]);
 assert.deepEqual(chainCounts(geometry(line,[[0,1],[1,2]],i=>({kind:'wall',effect:i?'different':''}))),[1,1]);
 assert.deepEqual(chainCounts(geometry([...line,p(100,100)],[[0,1],[1,2],[1,3]])),[1,1,1]);
 const separate=geometry([p(0,0),p(100,0),p(100,0),p(200,0)],[[0,1],[2,3]]);assert.deepEqual(chainCounts(separate),[1,1]);
});
test('short isolated edge is suppressed, short connected edges are eligible, and zoom buckets are stable',()=>{
 assert.equal(markerAlpha(50,1),0);assert.ok(markerAlpha(120,1)>0);assert.equal(markerAlpha(1000,.1),0);
 const long=groups(geometry([p(0,0),p(3000,0)],[[0,1]])).chains[0];
 assert.equal(markerCount(long.length,1),7);assert.equal(markerCount(long.length,1.05),7);
 const all=anchors(long,1,{left:0,top:-1,right:3000,bottom:1});assert.equal(all.length,7);assert.ok(all.slice(1).every((a,i)=>Math.abs(a.pos-all[i].pos-3000/7)<1e-8));
 const narrow=anchors(long,1,{left:2000,top:-1,right:3000,bottom:1});assert.deepEqual(narrow,all.filter(a=>a.center.x>=2000));
 const huge=groups(geometry([p(0,0),p(1e9,0)],[[0,1]])).chains[0];const local=anchors(huge,1,{left:5e8,top:-1,right:5e8+1000,bottom:1});assert.ok(local.length>=2&&local.length<=3);assert.ok(local.every(a=>a.center.x>=5e8&&a.center.x<=5e8+1000));
});
test('large smooth chain is one group; marker cache is reused until geometry or rules change',()=>{
 const n=10000,g=geometry(Array.from({length:n+1},(_,i)=>p(i,0)),sequence(n+1));
 const group=groups(g);assert.equal(group.chains.length,1);assert.equal(group.chains[0].parts.length,n);assert.equal(group.byEdge.size,n);
 let registryRevision=0;const state={obstaclePresets:{},registryRevision};
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{getState:()=>state});
 const prepared=editor.geometryEntries(g),first=editor.markerChains(g,prepared,[],0);
 assert.equal(editor.markerChains(g,prepared,[],0),first);state.registryRevision=++registryRevision;
 assert.notEqual(editor.markerChains(g,prepared,[],0),first);
 const newGeometry={...g,nodes:{...g.nodes,n0:p(0,1)}};
 assert.notEqual(editor.markerChains(newGeometry,editor.geometryEntries(newGeometry),[],0),first);
});
test('J cycles compact/full; outside the editor first activation enables compact mode',()=>{
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{active:true,allowed:()=>true,mode:{value:'select'},directionMode:'asym',changed(){}});
 editor.cycleDirections();assert.equal(editor.directionMode,'all');editor.cycleDirections();assert.equal(editor.directionMode,'asym');
 editor.active=false;editor.showDirections=false;editor.cycleDirections();assert.equal(editor.showDirections,true);assert.equal(editor.directionMode,'asym');editor.cycleDirections();assert.equal(editor.directionMode,'all');
 assert.deepEqual(Object.fromEntries(wallMarkerRows(STANDARD_PRESETS[' standard:ledge'])).move,[B,E]);
});

test('compact bars rotate with the wall, including the effect dot and blocked stroke',()=>{
 const fills=[],strokes=[];let shape,angle;
 const ctx={globalAlpha:1,save(){},restore(){},translate(){},rotate(a){angle=a;},scale(){},setLineDash(){},
  beginPath(){},roundRect(...args){shape=args;},arc(x,y,r){shape=[x,y,r];},
  fill(){fills.push([shape,this.fillStyle,angle]);},stroke(){strokes.push([this.strokeStyle,this.lineWidth]);}};
 drawWallMarkers(ctx,p(0,0),p(100,100),p(50,50),[['move',[X,X]]],false,1);
 assert.deepEqual(fills,[
  [[-8,-5,16,10,2.5],'#181a1d',Math.PI/4],
  [[-5,-2,10,4,1],'#050505',Math.PI/4],
  [[8,-5,2.4],'#e4bf70',Math.PI/4]
 ]);
 assert.deepEqual(strokes,[['#8b8e92',.8],['#777a7e',.65],['#191d20',1]]);
});

test('canvas overlay uses V11 bars at 100%, reveals icons on hover and restores bars on leave',()=>{
 const g=geometry([p(0,0),p(50,0),p(100,0),p(150,0),p(0,100),p(150,100),p(200,100),p(220,100)],[[0,1],[1,2],[2,3],[4,5],[6,7]],i=>({kind:'wall',overrides:i<3?{blocksMovement:true,blocksVision:true,actions:{default:true}}:{}}));
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{active:false,showDirections:true,allowed:()=>true,geometry:()=>g,getState:()=>({obstaclePresets:{}}),getCamera:()=>({scale:1}),multi:new Set(),mode:{value:'select'},directionMode:'asym',changed(){}});
 globalThis.Path2D??=class{constructor(d){this.d=d;}};
 const bars=[],shapes=[];let rect,scale,x;
 const ctx={globalAlpha:1,save(){},restore(){},translate(dx){x=dx;},rotate(){},scale(s){scale=s;},setLineDash(){},
  beginPath(){rect=null;},roundRect(a,b,w,h){rect={w:w*scale,h:h*scale,x};},
  fill(path){if(path?.d&&[0,1,2,3].some(m=>path.d===chipPath(m)))shapes.push(path.d);else if(!path&&rect)bars.push({...rect,color:this.fillStyle});},stroke(){}};
 const draw=()=>{bars.length=shapes.length=0;editor.draw(ctx,view);};
 draw();assert.equal(bars.length,12);assert.equal(shapes.length,0);
 assert.deepEqual(bars.slice(0,2),[{w:16,h:10,x:-31,color:'#181a1d'},{w:10,h:4,x:-31,color:'#050505'}]);
 assert.deepEqual(bars.filter(b=>b.w===10).map(b=>b.color),[...Array(3).fill('#050505'),...Array(3).fill('#f0f2f1')]);
 editor.pointerMove({},p(75,0));draw();assert.equal(bars.length,6);assert.deepEqual(shapes,Array(3).fill(chipPath(0)));
 editor.clearMarkerHover();draw();assert.equal(bars.length,12);assert.equal(shapes.length,0);
 editor.pointerMove({},p(210,100));draw();assert.equal(bars.length,12);assert.deepEqual(shapes,Array(3).fill(chipPath(3)));
 editor.clearMarkerHover();editor.cycleDirections();draw();assert.equal(bars.length,0);assert.deepEqual(shapes,[...Array(3).fill(chipPath(0)),...Array(3).fill(chipPath(3))]);
});
