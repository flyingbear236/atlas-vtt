import test from 'node:test';
import assert from 'node:assert/strict';
import {FogOfWar,fogRasterBudget} from './fog.js';
import {VisionMask,maskRasterSize} from './vision.js';
import {VisionPredictor} from './vision-prediction.js';
import {MapToolsRuntime} from '../map/map-tools.js';

const state=()=>({id:'c',scene:{id:'s'},you:{id:'u'},previewRevision:1,currentFloorId:'low',
 floors:{low:{},high:{}},vision:{floorId:'low',mode:'selected',hideOutsideVision:true,fog:{id:'g',step:2},masks:[]}});
const packet=(tiles,opts={})=>({sceneId:'s',grid:'g',floorId:'low',viewFloor:'low',previewRevision:1,tiles,...opts});
function installPaths(t){
 const previous=globalThis.Path2D;
 globalThis.Path2D=class {
  constructor(old){this.rectangles=old?.rectangles.slice()??[];}
  rect(...r){this.rectangles.push(r);}
  addPath(other){this.rectangles.push(...other.rectangles);}
  moveTo(){} lineTo(){} closePath(){}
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
 assert.ok(f.accept(p,s));
 f.frame(s.vision,false,0);
 const floor=f.floors.get('low'),path=floor.visiblePath(2,view);
 assert.deepEqual(path.rectangles,[[-128,0,4,4],[-2,126,2,2],[0,0,128,128]]);
 assert.equal(floor.visiblePath(2,view),path);
 f.clipFloor({clip:p=>assert.equal(p.rectangles.length,0)},'high',view);
 f.configure({...s,currentFloorId:'high'});
 assert.equal(f.accept(p,s),false);
 assert.equal(f.floors.get('low').tiles.size,2);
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

test('unconfirmed movement lights only explored terrain outside the authorized live area',t=>{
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
 const calls=[];
 f.paint({save(){},restore(){},setTransform(){},fill(){calls.push(this.globalAlpha);},clip(path){calls.push(path.rectangles);}},
  {floorId:'low',scale:1,x:0,y:0,padX:0,padY:0,w:200,h:200});
 assert.deepEqual(calls,[.4,[[0,0,128,128]],1]);
 assert.equal(predictor.render(v,{...pose,confirmed:true},{now:30}).predictionClips,null);
 assert.ok(predictor.render(v,{...pose,x:16},{now:31}).predictionClips);
});

test('GM switch preserves other settings and reset requires confirmation and revision',t=>{
 const node=()=>({dataset:{},style:{},append(){},after(){},addEventListener(){},setAttribute(){},getContext(){return {};}});
 const {document,confirm}=globalThis;
 t.after(()=>Object.assign(globalThis,{document,confirm}));
 globalThis.document={createElement:node,createTextNode:text=>text,getElementById:node};
 const s={obstacleSettings:{fieldOfView:true,collisions:true},obstacleSettingsRevision:5},commands=[];
 let gm=true;
 const tools=new MapToolsRuntime({board:{...node(),parentElement:node()},dock:node(),combatSettingsMount:node(),
  getState:()=>s,isGM:()=>gm,queue:(type,payload)=>commands.push({type,...payload})});
 tools.obstacleChecks.fogOfWar.checked=true;
 tools.obstacleChecks.fogOfWar.onchange();
 assert.deepEqual(commands.shift(),{type:'setObstacleSettings',expectedObstacleSettingsRevision:5,obstacleSettings:{...s.obstacleSettings,fogOfWar:true}});
 s.obstacleSettings.fogOfWar=true;s.obstacleSettingsRevision++;
 globalThis.confirm=()=>false;
 tools.resetFog.onclick();
 gm=false;globalThis.confirm=()=>true;
 tools.resetFog.onclick();
 assert.equal(commands.length,0);
 gm=true;tools.resetFog.onclick();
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
