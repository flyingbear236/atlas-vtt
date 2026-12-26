import {test} from 'node:test';
import assert from 'node:assert/strict';
import {drawVisionCones,updateConeView} from './vision-cones.js';
import {polygonContains} from './vision-prediction.js';
import {drawTokens,startConfirmedCombatMove} from '../tokens/token-renderer.js';

const box=(x,y,w,h)=>[{x,y},{x:x+w,y},{x:x+w,y:y+h},{x,y:y+h}];
const token=(id,x=0)=>({id,x,y:0,lookAngle:0,floorId:'f'});
const lens=()=>({radius:30,angle:90,shapeMode:1});
function fixture(t){
 const previous=globalThis.Path2D;
 globalThis.Path2D=class{
  points=[];
  moveTo(x,y){this.points.push({x,y});}
  lineTo(x,y){this.moveTo(x,y);}
  closePath(){}
 };
 t.after(()=>{if(previous)globalThis.Path2D=previous;else delete globalThis.Path2D;});
 const strokes=[],clips=[];
 const ctx={save(){},restore(){},clip(path){clips.push(path);},fill(){},stroke(path){strokes.push(path);}};
 const options={gm:true,selected:'npc',view:{floorId:'f',geometry:{edges:[[9,-50,9,50]]},lenses:{npc:lens()}},
  vision:{floorId:'f',mode:'full'},camera:{x:-40,y:-40,scale:1},right:40,bottom:40,visuals:new Map(),
  tokens:{npc:token('npc'),ally:token('ally',2)},isPlayerToken:t=>t.id==='ally'};
 function draw(){
  strokes.length=clips.length=0;
  drawVisionCones(ctx,options);
  return strokes[0];
 }
 return {options,strokes,clips,draw};
}

test('GM iterates only subscribed tokens, clips to obstacles and reuses stationary world paths',t=>{
 const {options,draw,strokes}=fixture(t);
 for(let i=0;i<500;i++)options.tokens[i]=token(String(i));
 const reads=[];
 options.tokens=new Proxy(options.tokens,{ownKeys(){assert.fail('scanned scene tokens');},get(target,id){reads.push(id);return target[id];}});
 const first=draw();
 assert.deepEqual(reads,['npc']);
 assert.ok(polygonContains(first.points,{x:8,y:0}));
 assert.ok(!polygonContains(first.points,{x:12,y:0}));
 options.camera.scale=2;
 assert.equal(draw(),first);
 options.selected='';
 draw();assert.equal(strokes.length,0);
 options.view=updateConeView(options.view,{floorId:'f',reuseGeometry:true,lenses:{ally:lens()}});
 assert.ok(!polygonContains(draw().points,{x:12,y:0}));
 options.view=updateConeView(options.view,{floorId:'f',geometry:{edges:[]},lenses:{ally:lens()}});
 assert.ok(polygonContains(draw().points,{x:12,y:0}));
 options.view.geometry={smoke:[box(-2,-2,7,5)]};
 assert.equal(draw(),undefined);
});

test('same-frame rotation, NPC playback and combat motion use the displayed pose',t=>{
 const {options,draw}=fixture(t);
 const at={x:1.75,y:1,heading:90};
 options.visuals.set('npc',at);
 let path=draw();
 assert.deepEqual(path.points[0],{x:1.75,y:1});
 assert.ok(polygonContains(path.points,{x:1.75,y:20}));
 at.x=2.5;at.heading=180;
 path=draw();
 assert.deepEqual(path.points[0],{x:2.5,y:1});
 assert.ok(polygonContains(path.points,{x:-15,y:1}));
 options.tokens={};options.visuals.clear();
 options.npc=new Map([['npc',{plan:{token:token('npc')},pose:{x:4,y:3,heading:90}}]]);
 assert.deepEqual(draw().points[0],{x:4,y:3});
});

test('GM combat preview follows the constrained endpoint and turn, then returns to the sprite on cancel',t=>{
 const {options,draw}=fixture(t);
 const live={x:1,y:0,heading:0};
 options.visuals.set('npc',live);
 const start=draw();
 options.drag={type:'token',id:'npc',floorId:'f',combat:{},moved:true,x:4,y:3,pointerX:15,angle:90};
 const preview=draw();
 assert.deepEqual(preview.points[0],{x:4,y:3});
 assert.ok(polygonContains(preview.points,{x:4,y:20}));
 assert.deepEqual(live,{x:1,y:0,heading:0});
 options.drag.x=6;options.drag.angle=0;
 const turned=draw();
 assert.deepEqual(turned.points[0],{x:6,y:3});
 assert.ok(!polygonContains(turned.points,{x:12,y:3}));
 options.drag=null;
 assert.deepEqual(draw().points,start.points);
});

test('GM cone follows the actual sprite throughout a confirmed move and turn',t=>{
 const {options,draw}=fixture(t);
 const npc=options.tokens.npc;
 Object.assign(npc,{x:6,y:4,lookAngle:90,size:10,name:'A'});
 const moves=new Map([['npc',startConfirmedCombatMove({x:0,y:0,lookAngle:0},npc,100,200)]]);
 const moving=new Set(['npc']);
 for(const now of [100,200,300]){
  const headings=[];
  drawTokens({ctx:{save(){},restore(){},setTransform(){},drawImage(){}},camera:options.camera,
   viewport:{w:80,h:80},dpr:1,tokens:options.tokens,index:{query:()=>[npc]},visuals:options.visuals,moving,
   confirmedCombatMoves:moves,now,queue:[],artwork:{begin(){},get:()=>({})},delta:16,floorId:'f',headingWedges:headings});
  const [sprite]=headings,path=draw();
  assert.deepEqual(path.points[0],{x:sprite.x+options.camera.x,y:sprite.y+options.camera.y});
  const h=sprite.heading*Math.PI/180;
  assert.ok(polygonContains(path.points,{x:path.points[0].x+2*Math.cos(h),y:path.points[0].y+2*Math.sin(h)}));
  if(now===200)assert.deepEqual(path.points[0],{x:3,y:2});
 }
});

test('players only see a visible ally, with both the current mask and strict prediction clip',t=>{
 const {options,draw,clips,strokes}=fixture(t);
 options.gm=false;
 options.vision={floorId:'f',mode:'selected',masks:[box(-10,-10,20,20)],predictionClips:{0:box(-7,-7,14,14)}};
 options.view.lenses.ally=lens();
 const path=draw();
 assert.equal(strokes.length,1);
 assert.equal(clips.length,2);
 assert.deepEqual(path.points[0],{x:2,y:0});
 assert.ok(!polygonContains(path.points,{x:12,y:0}));
 options.vision.predictionClips={0:null};
 assert.equal(draw(),undefined);
 options.vision.predictionClips={0:box(-7,-7,14,14)};
 options.visuals.set('ally',{x:8,y:0,heading:0});
 assert.equal(draw(),undefined);
 options.view={floorId:'f',lenses:{}};
 delete options.tokens.ally;
 options.sight={report:{cones:{ally:lens()}},managed:new Set(['ally']),poses:new Map([['ally',{face:{token:token('ally')},pose:{x:3.25,y:2,heading:180}}]])};
 assert.deepEqual(draw().points[0],{x:3.25,y:2});
 options.sight.poses.clear();
 assert.equal(draw(),undefined);
});
