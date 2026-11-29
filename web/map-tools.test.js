import {test} from 'node:test';
import assert from 'node:assert/strict';
import {MapToolsRuntime,calibrationFrom,orthogonalEnd,physicalDistance,worldSize,worldDistance,gridSpec,inkBounds,intersectsInk,settingsOf} from './map-tools.js';

test('calibration stores scene units; zoom and display-unit switches preserve the physical distance',()=>{
 const a={x:100,y:-50},b=orthogonalEnd(a,{x:300,y:-49});
 assert.deepEqual(b,{x:300,y:-50});
 const calibration=calibrationFrom(a,b,5,'ft');assert.ok(calibration);
 const settings={...settingsOf(null),unit:'ft',calibration};
 assert.equal(physicalDistance(200,settings),5);
 const pointFromScreen=(camera,screen)=>({x:camera.x+screen.x/camera.scale,y:camera.y+screen.y/camera.scale});
 for(const scale of [.015,.5,1,4]){
  const camera={x:-150,y:50,scale};
  const screen=p=>({x:(p.x-camera.x)*scale,y:(p.y-camera.y)*scale});
  assert.ok(Math.abs(physicalDistance(worldDistance(pointFromScreen(camera,screen(a)),pointFromScreen(camera,screen(b))),settings)-5)<1e-10);
 }
 assert.ok(Math.abs(physicalDistance(200,{...settings,unit:'m'})-1.524)<1e-10);
 assert.ok(Math.abs(physicalDistance(200,{...settings,unit:'cm'})-152.4)<1e-10);
 assert.ok(Math.abs(worldSize(5,settings)-200)<1e-10);
 assert.deepEqual(gridSpec(settings),{step:200,x:100,y:-50});
 assert.deepEqual(gridSpec({...settings,unit:'m'}),gridSpec(settings));
});
test('uncalibrated, degenerate and invalid measurements are explicit',()=>{
 const a={x:0,y:0};assert.equal(physicalDistance(100,settingsOf(null)),null);assert.equal(worldSize(1,settingsOf(null)),null);
 assert.equal(calibrationFrom(a,a,1,'m'),null);assert.equal(calibrationFrom(a,{x:1,y:0},0,'m'),null);assert.equal(calibrationFrom(a,{x:1,y:0},Infinity,'m'),null);
 assert.deepEqual(orthogonalEnd(a,{x:1,y:-30}),{x:0,y:-30});
});
test('ink bounds include brush radius, even for dots and erasers',()=>{
 const dot=inkBounds({points:[{x:100,y:100}],width:20});assert.deepEqual(dot,{left:90,top:90,right:110,bottom:110});
 assert.equal(intersectsInk(dot,{left:110,right:120,top:90,bottom:100}),true);
 assert.equal(intersectsInk(dot,{left:111,right:120,top:90,bottom:100}),false);
 const eraser=inkBounds({points:[{x:0,y:0},{x:-10,y:15}],width:4,erase:true});assert.deepEqual(eraser,{left:-12,top:-2,right:2,bottom:17});
});
function surface(){return {hidden:true,width:1,height:1};}
function recordingContext(){const calls=[];return new Proxy({calls,measureText:()=>({width:10})},{get(o,k){if(k in o)return o[k];return (...args)=>calls.push([k,...args]);},set(o,k,v){o[k]=v;calls.push([k,v]);return true;}});}
function runtime(){const r=Object.create(MapToolsRuntime.prototype),camera={x:0,y:0,scale:1},state={id:'c',scene:{id:'s'},you:{id:'player'},mapTools:settingsOf(null)};let floor='f';Object.assign(r,{getState:()=>state,getFloor:()=>floor,getCamera:()=>camera,context:{sceneId:'s',floorId:'f'},ready:true,inkDirty:true,transientDirty:true,board:{width:200,height:200,clientWidth:100,clientHeight:100},inkCanvas:surface(),transientCanvas:surface(),inkCtx:recordingContext(),transientCtx:recordingContext(),batches:[],pending:new Map(),remote:new Map(),refreshUI(){},toast(){}});return {r,camera,setFloor:f=>floor=f};}
const event=(ink,id='p')=>({type:'mapEvent',sceneId:'s',floorId:'f',memberId:'player',event:{kind:'ink',ink,id}});
test('idle overlay allocates no surface; committed batches draw incrementally; eraser affects only ink',()=>{
 const {r,camera}=runtime();r.tick(100);assert.equal(r.inkCanvas.width,1);assert.equal(r.transientCanvas.width,1);
 const pen={points:[{x:10,y:10},{x:20,y:20}],color:'#f4f4f4',width:4};r.handle(event(pen));r.tick(110);assert.equal(r.inkCanvas.width,150);assert.equal(r.transientCanvas.width,1);
 const after=r.inkCtx.calls.length;r.tick(120);assert.equal(r.inkCtx.calls.length,after);
 r.handle(event({...pen,erase:true},'erase'));assert.ok(r.inkCtx.calls.some(c=>c[0]==='globalCompositeOperation'&&c[1]==='destination-out'));
 assert.equal(r.transientCtx.calls.length,0);const clearCount=()=>r.inkCtx.calls.filter(c=>c[0]==='clearRect').length;assert.equal(clearCount(),1);
 camera.x=500;r.tick(130);assert.equal(r.inkCanvas.width,1);const calls=r.inkCtx.calls.length;r.tick(140);assert.equal(r.inkCtx.calls.length,calls);
 camera.x=0;r.tick(150);assert.equal(r.inkCanvas.width,150);assert.equal(clearCount(),2);
 r.handle({type:'mapEvent',sceneId:'s',floorId:'f',event:{kind:'clear'}});r.tick(160);assert.equal(r.inkCanvas.width,1);
});
test('stale floor events cannot change another floor and pointers expire',()=>{
 const {r,setFloor}=runtime();r.handle({...event({points:[{x:10,y:10}],width:4,color:'#f4f4f4'}),floorId:'other'});assert.equal(r.batches.length,0);
 r.remote.set('sender',{kind:'laser',b:{x:10,y:10},expires:200});r.tick(100);assert.equal(r.transientCanvas.width,150);r.tick(201);assert.equal(r.transientCanvas.width,1);
 setFloor('other');r.tick(300);assert.equal(r.inkCanvas.hidden,true);
});
