import test from 'node:test';
import assert from 'node:assert/strict';
import {FogOfWar,fogRasterBudget} from './fog.js';
import {VisibleWalls,VisionMask,maskRasterSize,visionContains} from './vision.js';
import {VisionPredictor} from './vision-prediction.js';
import {SettingsCenter} from '../ui/settings.js';

const state=()=>({id:'c',scene:{id:'s'},you:{id:'u'},previewRevision:1,currentFloorId:'low',
 floors:{low:{},high:{}},vision:{floorId:'low',mode:'selected',hideOutsideVision:true,fog:{id:'g',step:2},masks:[]}});
const packet=(tiles,opts={})=>({sceneId:'s',grid:'g',floorId:'low',viewFloor:'low',previewRevision:1,tiles,...opts});
function installPaths(t){
 const previous=globalThis.Path2D;
 globalThis.Path2D=class {
  constructor(old){this.rectangles=old?.rectangles.slice()??[];this.polygons=old?.polygons.slice()??[];}
  rect(...r){this.rectangles.push(r);}
  addPath(other){this.rectangles.push(...other.rectangles);this.polygons.push(...other.polygons);}
  moveTo(x,y){this.polygon=[[x,y]];}
  lineTo(x,y){this.polygon.push([x,y]);}
  closePath(){this.polygons.push(this.polygon);}
 };
 t.after(()=>{globalThis.Path2D=previous;});
}
const view={left:-200,top:-200,right:200,bottom:200};

test('fog decodes signed tile coordinates, row boundaries and full tiles without crossing floors',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state();
 f.configure(s);
 const data=Buffer.alloc(512);
 data[0]=data[8]=3;
 data[511]=128;
 const p=packet([{x:-1,y:0,bits:data.toString('base64')},{x:0,y:0}]);
 assert.ok(f.accept(p,s));
 assert.equal(f.accept(p,s),false);
 f.frame(s.vision,false,0);
 const floor=f.floors.get('low'),path=floor.visiblePath(2,view);
 assert.deepEqual(path.rectangles,[[-128,0,4,4],[-2,126,2,2],[0,0,128,128]]);
 assert.equal(floor.visiblePath(2,view),path);
 f.clipFloor({clip:p=>assert.equal(p.rectangles.length,0)},'high',view);
 f.configure({...s,currentFloorId:'high'});
 assert.equal(f.accept(p,s),false);
 assert.equal(f.floors.get('low').tiles.size,2);
});

const emptyBase=Buffer.alloc(512).toString('base64');
const details=hex=>Buffer.from(hex,'hex').toString('base64');
// Version 1, left-half chord in cell 0, and a 2x2 corner mask in cell 1.
const hybridTile=(x=0,y=0)=>({x,y,bits:emptyBase,detail:details('01001080000a01200303000000000000')});

test('fog draws packed chords, masks and their union using signed tile coordinates',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),tile=hybridTile(-1,0);
 f.configure(s);
 assert.ok(f.accept(packet([tile]),s));
 f.frame(s.vision,false,0);
 const floor=f.floors.get('low'),path=floor.visiblePath(2,view);
 assert.deepEqual(path.polygons,[[[-127,0],[-127,2],[-128,2],[-128,0]]]);
 assert.deepEqual(path.rectangles,[[-126,0,.5,.5]]);
 assert.equal(f.accept(packet([tile]),s),false);
 const combined={...tile,detail:details('01003080000ac000000000000000')};
 assert.ok(f.accept(packet([combined]),s));
 f.frame(s.vision,false,1);
 const replaced=floor.visiblePath(2,view);
 assert.deepEqual(replaced.polygons,path.polygons);
 assert.deepEqual(replaced.rectangles,[[-126.5,0,.5,.25]]);
});

test('invalid hybrid replacements preserve the last confirmed tile and never open a full tile',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),tile=hybridTile();
 f.configure(s);
 f.accept(packet([tile]),s);
 f.frame(s.vision,false,0);
 const floor=f.floors.get('low'),previous=floor.visiblePath(2,view);
 const occupied=Buffer.alloc(512);
 occupied[0]=1;
 for(const invalid of [
  {...tile,bits:undefined},
  {...tile,bits:occupied.toString('base64')},
  {...tile,detail:details('02001080000a')},
  {...tile,detail:details('0100108000')},
  {...tile,detail:details('010010000000')},
  {...tile,detail:details('010020ffffffffffffffff')},
  {...tile,detail:details('01001080000a001080000a')},
  {...tile,detail:Buffer.alloc(8193).toString('base64')}
 ]){
  assert.equal(f.accept(packet([invalid]),s),false);
 }
 f.frame(s.vision,false,1);
 assert.equal(floor.visiblePath(2,view),previous);
});

test('replacing a hybrid tile preserves its neighbors and coalesces pending versions',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state();
 f.configure(s);
 f.accept(packet([hybridTile(),hybridTile(1,0)]),s);
 f.frame(s.vision,false,0);
 const floor=f.floors.get('low');
 floor.visiblePath(2,view);
 const neighbor=floor.tiles.get('1,0').shape;
 assert.ok(neighbor);
 f.accept(packet([{x:0,y:0}]),s);
 f.accept(packet([{x:0,y:0,bits:emptyBase}]),s);
 f.frame(s.vision,false,1);
 const path=floor.visiblePath(2,view);
 assert.equal(floor.tiles.get('1,0').shape,neighbor);
 assert.equal(path.polygons.length,1);
 assert.deepEqual(path.rectangles,[[130,0,.5,.5]]);
});

test('a late tile cannot cover previously displayed cells, but a grid reset can',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),tile=Buffer.alloc(512);
 tile[0]=1;f.configure(s);
 const patch=()=>packet([{x:0,y:0,bits:tile.toString('base64')}]);
 f.accept(patch(),s);
 f.frame(s.vision,false,0);
 tile[0]=3;assert.ok(f.accept(patch(),s));
 tile[0]=0;assert.equal(f.accept(patch(),s),false);
 f.frame(s.vision,false,1);
 assert.deepEqual(f.floors.get('low').visiblePath(2,view).rectangles,[[0,0,4,2]]);
 s.vision.fog.id='fresh';f.configure(s);
 assert.equal(f.floors.get('low').visiblePath(2,view).rectangles.length,0);
});

test('geometry preparation continues across frames and overview retains isolated partial cells',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),v=s.vision;
 f.configure(s);
 f.accept(packet([hybridTile(1,0),hybridTile(-1,0),hybridTile()]),s);
 const opts={scale:.3,x:0,y:0};
 for(let i=0;i<3;i++){
  f.frame(v,false,i,v,opts);
  f.work.deadline=-Infinity;
  const path=f.visiblePath(f.floors.get('low'),view);
  assert.equal(path.polygons.length,i+1);
  assert.equal(f.needsFrame(i),i<2);
 }
 assert.equal(f.overview,true);
 f.frame(v,false,4,v,{scale:.5});
 assert.equal(f.overview,true);
 f.frame(v,false,5,v,{scale:1});
 assert.equal(f.overview,false);
});

test('overflowing detail never removes complete cells from a fragmented tile',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),base=Buffer.alloc(512),detail=Buffer.alloc(8191);
 base.fill(255,448);
 base[320]=4; // isolated cell (2,40) outside any complete 8x8 block
 detail[0]=1;
 for(let cell=0;cell<819;cell++){
  const offset=1+cell*10;
  detail.writeUInt16LE(0x2000|cell,offset);
  for(let row=0;row<8;row++)detail[offset+2+row]=row%2?0x55:0xaa;
 }
 f.configure(s);
 f.accept(packet([{x:0,y:0,bits:base.toString('base64'),detail:detail.toString('base64')}]),s);
 f.frame(s.vision,false,0);
 const floor=f.floors.get('low'),path=floor.visiblePath(2,view);
 assert.deepEqual(path.rectangles.slice(0,2),[[4,80,2,2],[0,112,128,16]]);
 assert.ok(path.rectangles.length<=2048);
 assert.equal(floor.tiles.get('0,0').shape.emergency,true);
});

test('queued discoveries wait for the displayed maneuver, survive a skipped frame and never cross reset or preview',()=>{
 const f=new FogOfWar(),s=state(),p=packet([{x:0,y:0}]);
 f.configure(s);
 f.accept(p,s);
 f.frame(s.vision,true,30);
 assert.equal(f.floors.get('low').tiles.size,0);
 f.frame(s.vision,false,500);
 assert.equal(f.floors.get('low').tiles.size,1);
 f.configure(s);
 assert.equal(f.floors.get('low').tiles.size,1);
 s.vision.fog.id='new';
 f.configure(s);
 assert.equal(f.accept(p,s),false);
 assert.equal(f.floors.get('low').tiles.size,0);
 s.previewRevision++;
 f.configure(s);
 assert.equal(f.accept({...p,grid:'new'},s),false);
 f.configure({...s,vision:null});
 assert.equal(f.floors.size,0);
});

test('latency bridge expires without continuous idle frames or retaining a previous floor',()=>{
 const f=new FogOfWar(),s=state(),poly=[{x:0,y:0},{x:1,y:0},{x:0,y:1}];
 f.configure(s);
 f.frame({...s.vision,masks:[poly]},false,0);
 f.frame({...s.vision,masks:null},false,30);
 assert.equal(f.trail.length,1);
 assert.equal(f.needsFrame(500),false);
 assert.equal(f.needsFrame(700),true);
 f.frame(s.vision,false,700);
 assert.equal(f.trail.length,0);
 assert.equal(f.needsFrame(800),false);
});

test('changing floors releases geometry and limits the trail under frequent turns',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state();
 f.configure(s);
 f.accept(packet([{x:0,y:0}]),s);
 for(let i=0;i<30;i++)f.frame({...s.vision,masks:[Array(1024).fill({x:i,y:0})]},false,i);
 assert.equal(f.trailPoints,8192);
 const floor=f.floors.get('low');
 floor.visiblePath(2,view);
 f.configure({...s,currentFloorId:'high'});
 assert.equal(f.trailPoints,0);
 assert.equal(floor.path,null);
 assert.equal(floor.tiles.size,1);
 f.paint(null,{floorId:'low'});
});

test('public movement presents terrain immediately without granting discovery or live visibility',t=>{
 installPaths(t);
 const s=state(),predictor=new VisionPredictor();
 const v={...s.vision,predictionGeometryPublic:true,predictionGeometry:{edges:[],smoke:[]},
  masks:[[{x:0,y:0},{x:20,y:0},{x:20,y:20},{x:0,y:20}]],
  predictionEyes:[{id:'a',center:{x:10,y:10},radius:10,heading:0,angle:360}]};
 const pose={id:'a',floorId:'low',x:15,y:10,heading:0};
 const display=predictor.render(v,pose,{now:1});
 assert.equal(display.predictionClips[0],v.masks[0]);
 const f=new FogOfWar();
 f.configure(s);
 f.accept(packet([{x:0,y:0}]),s);
 f.frame(v,false,1,display);
 assert.equal(f.terrainPrediction,true);
 assert.equal(visionContains(display,'low',23,10),false);
 const clips=[];
 f.clipLive({clip:path=>clips.push(path)});
 assert.equal(clips.length,2);
 assert.equal(f.trail.length,0);
 const calls=[];
 f.paint({save(){},restore(){},setTransform(){},fill(){calls.push(this.globalAlpha);},clip(path){calls.push(path.rectangles);}},
  {floorId:'low',scale:1,x:0,y:0,padX:0,padY:0,w:200,h:200});
 assert.deepEqual(calls,[.4]);
 f.frame(v,true,2,display);
 assert.equal(f.terrainPrediction,false);
 const strict={...v,predictionGeometryPublic:false,predictionGeometry:null};
 f.frame(strict,false,3,new VisionPredictor().render(strict,pose,{now:3}));
 assert.equal(f.terrainPrediction,false);
 assert.equal(predictor.render(v,{...pose,confirmed:true},{now:30}).predictionClips,null);
 assert.ok(predictor.render(v,{...pose,x:16},{now:31}).predictionClips);
});

test('public turns move the terrain mask immediately, but never grant live visibility or discovery',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),predictor=new VisionPredictor();
 const v={...s.vision,predictionGeometryPublic:true,predictionGeometry:{edges:[],smoke:[]},
  masks:[[{x:10,y:10},{x:20,y:0},{x:20,y:20}]],
  predictionEyes:[{id:'a',center:{x:10,y:10},radius:10,heading:0,angle:90}]};
 const pose={id:'a',floorId:'low',x:10,y:10,heading:180,stable:true};
 const display=predictor.render(v,pose,{now:1});
 f.configure(s);f.frame(v,false,1,display);
 assert.equal(f.terrainPrediction,true);
 assert.equal(visionContains(display,'low',5,10),false);
 assert.equal(f.floors.get('low').tiles.size,0);
 const clips=[];
 f.clipLive({clip:path=>clips.push(path)});
 assert.equal(clips.length,2);
 const previous=globalThis.document;t.after(()=>{globalThis.document=previous;});
 const ctx={save(){},restore(){},drawImage(){},setTransform(){},fillRect(){},clearRect(){},
  beginPath(){},moveTo(){},lineTo(){},closePath(){},fill(){},clip(){throw Error('terrain still waits for the server');}};
 globalThis.document={createElement:()=>({getContext:()=>ctx,setAttribute(){}})};
 const mask=new VisionMask();
 mask.draw(ctx,display,{x:0,y:0,scale:1},200,200,1,{fog:f});
 assert.equal(mask.cache.clips,null);
 const privateView={...v,predictionGeometryPublic:false,predictionGeometry:null};
 f.frame(privateView,false,80,predictor.render(privateView,pose,{now:80}));
 assert.equal(f.terrainPrediction,false);
});
test('wall dashes follow the current terrain on turns and movement before a server update',()=>{
 const f=new FogOfWar(),s=state(),predictor=new VisionPredictor(),walls=new VisibleWalls();
 const lines=[{edge:[5,0,5,20],color:'#ded6be'}];
 const v={...s.vision,predictionGeometryPublic:true,predictionGeometry:{edges:[lines[0].edge]},
  masks:[[{x:10,y:10},{x:20,y:0},{x:20,y:20}]],
  predictionEyes:[{id:'a',center:{x:10,y:10},radius:12,heading:0,angle:90}]};
 f.configure(s);
 const draw=display=>{
  const cuts=[];
  const ctx={save(){},restore(){},setLineDash(){},beginPath(){},stroke(){},moveTo(x,y){cuts.push(y);},lineTo(x,y){cuts.push(y);}};
  walls.draw(ctx,lines,display,'low',{x:0,y:0,scale:1},{right:20,bottom:20},null,false,f);
  return cuts;
 };
 for(const [now,heading,y] of [[0,165,10],[50,180,10],[100,180,11],[150,195,11]]){
  const display=predictor.render(v,{id:'a',floorId:'low',x:10,y,heading,stable:true},{now});
  f.frame(v,false,now,display);
  const [top,bottom]=draw(display);
  const at=angle=>y-5*Math.tan(angle*Math.PI/180);
  assert.ok(Math.abs(top-at(heading+45))<1e-5&&Math.abs(bottom-at(heading-45))<1e-5);
  assert.equal(visionContains(display,'low',6,y),false);
  f.frame(v,true,now,display);
  assert.deepEqual(draw(display),[]);
 }
});

test('confirmed terrain survives slow packets, then resets on grid change',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state();
 f.configure(s);
 const left=[{x:0,y:0},{x:0,y:1},{x:1,y:0}],right=[{x:0,y:0},{x:2,y:0},{x:2,y:1}];
 f.frame({...s.vision,masks:[left]},false,0);
 const v={...s.vision,masks:[right]};
 f.frame(v,false,10);
 f.frame(v,false,2300);
 let terrain;
 f.paint({save(){},restore(){},setTransform(){},fill(path){terrain=path;}},
  {floorId:'low',scale:1,x:0,y:0,padX:0,padY:0,w:200,h:200});
 assert.deepEqual(terrain.polygons,[[[0,0],[1,0],[0,1]]]);
 assert.equal(f.needsFrame(2400),false);
 s.vision.fog.id='reset';f.configure(s);
 assert.equal(f.trail.length,0);
 assert.equal(f.bridge,null);
});
test('a budgeted rebuild retains the last complete view until all replacements are ready',t=>{
 installPaths(t);
 const f=new FogOfWar(),s=state(),floorId='low',opts={scale:1,x:0,y:0};
 f.configure(s);
 const floor=f.floors.get(floorId);
 f.accept(packet([hybridTile(),hybridTile(1,0)]),s,0);
 f.frame(s.vision,false,0);
 floor.visiblePath(2,view);
 f.accept(packet([{x:0,y:0},{x:1,y:0}]),s,10);
 f.frame(s.vision,false,10,s.vision,opts);
 f.work.deadline=-Infinity;
 assert.equal(f.visiblePath(floor,view).polygons.length,2);
 assert.ok(f.needsFrame(10));
 f.frame(s.vision,false,20,s.vision,opts);
 assert.equal(f.visiblePath(floor,view).rectangles.length,2);
 assert.equal(floor.previousPath,null);
 assert.equal(f.diagnostics(s,30).fog_age_ms,20);
});
test('GM switch preserves other settings and reset requires confirmation and revision',async t=>{
 const previous=globalThis.confirm;
 t.after(()=>{globalThis.confirm=previous;});
 const s={obstacleSettings:{fieldOfView:true,collisions:true},obstacleSettingsRevision:5},commands=[];
 let gm=true;
 const tools=Object.assign(Object.create(SettingsCenter.prototype),{
  allowed:()=>gm,state:()=>s,values:()=>({}),status(){},dialog:{open:false},
  queue:(type,payload)=>commands.push({type,...payload})
 });
 await tools.change('fogMode','fog');
 tools.pending=null;
 assert.deepEqual(commands.shift(),{type:'setObstacleSettings',expectedObstacleSettingsRevision:5,obstacleSettings:{...s.obstacleSettings,fogOfWar:true,hideOutsideVision:false}});
 s.obstacleSettings.fogOfWar=true;s.obstacleSettingsRevision++;
 globalThis.confirm=()=>false;
 await tools.action('resetFog');
 gm=false;globalThis.confirm=()=>true;
 await tools.action('resetFog');
 assert.equal(commands.length,0);
 gm=true;await tools.action('resetFog');
 assert.deepEqual(commands,[{type:'resetFog',expectedObstacleSettingsRevision:6}]);
});

test('fog caps large DPR buffers and never fades a cached mask twice',t=>{
 const {density,limit}=fogRasterBudget(1920,1080,2,true,true);
 const r=maskRasterSize(1920,1080,density,true,limit);
 assert.ok((r.w*r.h*2+3*256*1024)*4<8.05*1024*1024);
 const old=globalThis.document;
 t.after(()=>{globalThis.document=old;});
 const ctx={save(){},restore(){},drawImage(){},setTransform(){},fillRect(){},clearRect(){}};
 globalThis.document={createElement:()=>({getContext:()=>ctx,setAttribute(){}})};
 const mask=new VisionMask(),v=state().vision,camera={x:0,y:0,scale:1};
 let paints=0;
 const fog={revision:1,paint(){paints++;}};
 const draw=()=>mask.draw(ctx,v,camera,1920,1080,2,{fog,lowMemory:true});
 assert.equal(draw().status,'rebuild');
 assert.equal(draw().status,'hit');
 assert.equal(paints,1);
 fog.revision++;
 assert.equal(draw().reason,'fog');
 assert.equal(paints,2);
});
