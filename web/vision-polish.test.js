import {test} from 'node:test';
import assert from 'node:assert/strict';
import {VisionPolish,EntityRevealFades,MAX_POLISH_PIXELS} from './vision-polish.js';
import {maskRasterSize} from './vision.js';

// A tiny alpha-only Canvas model. This checks ordering and the alpha math
// independently of browser/GPU implementation (not a browser rendering test).
function alphaDOM(t){
 const prior=globalThis.document,created=[];
 class Canvas{
  constructor(){this._w=1;this._h=1;this.data=new Float64Array(1);this.style={};this.ctx=new Context(this);created.push(this);}
  get width(){return this._w;} set width(v){this._w=v;this.reset();}
  get height(){return this._h;} set height(v){this._h=v;this.reset();}
  reset(){this.data=new Float64Array(this.width*this.height);this.ctx.reset();}
  getContext(){return this.ctx;}setAttribute(){}remove(){this.removed=true;}
 }
 class Context{
  constructor(c){this.c=c;this.reset();}
  reset(){this.globalAlpha=1;this.globalCompositeOperation='source-over';this.filter='none';}
  setTransform(){}
  rect(x,y,w,h,paint){for(let j=Math.max(0,Math.ceil(y));j<Math.min(this.c.height,y+h);j++)for(let i=Math.max(0,Math.ceil(x));i<Math.min(this.c.width,x+w);i++)paint(i,j);}
  pixel(x,y,alpha){const i=y*this.c.width+x,a=this.c.data[i],b=alpha*this.globalAlpha;this.c.data[i]=this.globalCompositeOperation==='destination-out'?a*(1-b):this.globalCompositeOperation==='lighter'?Math.min(1,a+b):b+a*(1-b);}
  clearRect(x,y,w,h){this.rect(x,y,w,h,(i,j)=>{this.c.data[j*this.c.width+i]=0;});}
  fillRect(x,y,w,h){this.rect(x,y,w,h,(i,j)=>this.pixel(i,j,1));}
  drawImage(src,x,y,w=src.width,h=src.height){const pixels=src.data.slice(),blur=this.filter!=='none';this.rect(x,y,w,h,(i,j)=>{const a=Math.min(src.width-1,Math.floor((i-x)*src.width/w)),b=Math.min(src.height-1,Math.floor((j-y)*src.height/h));let value=pixels[b*src.width+a];if(blur)value=(value+(pixels[b*src.width+a-1]??value)+(pixels[b*src.width+a+1]??value))/3;this.pixel(i,j,value);});}
 }
 globalThis.document={createElement:()=>new Canvas()};t.after(()=>{globalThis.document=prior;});
 return {created,target(values){const c=new Canvas();c.width=values.length;c.data.set(values);return c;}};
}
const r=(x=0,w=4)=>({x,y:0,w,h:1,padX:0,padY:0,scale:1,density:1,floorId:'f',opaque:true,mode:'cached'});
const close=(actual,expected)=>assert.ok(Math.abs(actual-expected)<1e-8,`${actual} != ${expected}`);
const options={smoothReveal:true,softEdges:false,context:'actor',color:'#121c1d'};

test('new pixels reveal over 100ms, retained pixels stay lit and newly hidden pixels darken immediately',t=>{
 const {target}=alphaDOM(t),fx=new VisionPolish(),first=r(),next=r(),a=target([0,0,1,1]),b=target([1,0,0,1]);
 let out=fx.render(a,first,{...options,now:0});assert.deepEqual([...out.canvas.data],[0,0,1,1]);assert.equal(out.active,false);
 out=fx.render(b,next,{...options,reason:'geometry',now:16});assert.equal(out.active,true);close(out.canvas.data[0],1);close(out.canvas.data[1],0);close(out.canvas.data[2],.84);close(out.canvas.data[3],1);
 out=fx.render(b,next,{...options,now:66});close(out.canvas.data[2],.34);close(out.canvas.data[0],1);
 out=fx.render(b,next,{...options,now:116});assert.deepEqual([...out.canvas.data],[1,0,0,1]);assert.equal(out.active,false);
});

test('continuous moving contours preserve previously accumulated light instead of restarting the whole mask',t=>{
 const {target}=alphaDOM(t),fx=new VisionPolish(),a=target([0,1,1,1]),b=target([0,0,1,1]),c=target([1,0,0,1]);
 fx.render(a,r(),{...options,now:0});fx.render(b,r(),{...options,now:20,reason:'geometry'});
 const out=fx.render(c,r(),{...options,now:40,reason:'geometry'});close(out.canvas.data[0],1);close(out.canvas.data[1],.6);close(out.canvas.data[2],.8);
});

test('camera-only changes do not start a reveal; active history is reprojected in world coordinates',t=>{
 const {target}=alphaDOM(t),fx=new VisionPolish(),a=target([0,0,1,1]),b=target([0,0,0,1]);
 fx.render(a,r(),{...options,now:0});fx.render(b,r(),{...options,now:20,reason:'geometry'});
 const c=target([0,0,1,0]),shifted=r(1);
 let out=fx.render(c,shifted,{...options,now:40,reason:'camera'});
 close(out.canvas.data[0],0);close(out.canvas.data[1],.6);close(out.canvas.data[2],1);close(out.canvas.data[3],0);
 out=fx.render(c,shifted,{...options,now:120});assert.equal(out.active,false);
 out=fx.render(a,r(),{...options,now:130,reason:'camera'});assert.equal(out.active,false);assert.deepEqual([...out.canvas.data],[0,0,1,1]);
});

test('soft edges darken only visible pixels, context changes reset transitions, disable frees buffers',t=>{
 const {target,created}=alphaDOM(t),fx=new VisionPolish(),a=target([1,1,0,0]),b=target([0,0,1,1]);
 let out=fx.render(a,r(),{...options,softEdges:true,now:0});close(out.canvas.data[0],1);close(out.canvas.data[1],1);assert.ok(out.canvas.data[2]>0&&out.canvas.data[2]<1);close(out.canvas.data[3],0);
 out=fx.render(b,r(),{...options,softEdges:true,now:16,reason:'geometry'});assert.equal(out.active,true);close(out.canvas.data[2],1);close(out.canvas.data[3],1);
 out=fx.render(b,r(),{...options,softEdges:true,context:'other',now:17,reason:'geometry'});assert.equal(out.active,false);close(out.canvas.data[0],0);
 out=fx.render(b,r(),{now:18});assert.equal(out.canvas,b);assert.equal(out.pixels,0);assert.ok(created.filter(c=>c!==a&&c!==b).every(c=>c.width===1&&c.height===1&&c.removed));
});

test('polish is bounded and overscan respects the same per-raster budget',t=>{
 const {target}=alphaDOM(t),fx=new VisionPolish(),a=target([1,0,1,0]);
 fx.render(a,r(),{...options,softEdges:true,now:0});
 const oversized={...r(),w:4096,h:4096};const out=fx.render(a,oversized,{...options,softEdges:true,now:16});assert.equal(out.bypassed,true);assert.equal(out.canvas,a);assert.equal(fx.history,null);
 const size=maskRasterSize(1920,1080,1,true,MAX_POLISH_PIXELS);assert.ok(size.w*size.h<=MAX_POLISH_PIXELS);assert.ok(size.padX>0);
});

test('entity reveal timestamps do not restart on updates; removal and expiration discard history',()=>{
 const fx=new EntityRevealFades();fx.start('tokens','a',0);fx.start('tokens','a',50);fx.start('elements','door',10);
 close(fx.alpha('tokens','a',50),.5);close(fx.alpha('elements','door',60),.5);assert.equal(fx.alpha('tokens','ordinary',60),1);
 fx.remove('tokens','a');assert.equal(fx.alpha('tokens','a',60),1);fx.start('tokens','a',60);assert.equal(fx.alpha('tokens','a',60),0);
 assert.equal(fx.tick(160),true);assert.equal(fx.tick(161),false);assert.equal(fx.tokens.size,0);assert.equal(fx.elements.size,0);
 for(let i=0;i<2000;i++)fx.start('tokens',String(i),200);assert.equal(fx.tokens.size,1024);fx.clear();assert.equal(fx.tokens.size,0);
});

test('campaign reveal duration controls progress and zero disables temporal buffers',t=>{
 const {target}=alphaDOM(t),fx=new VisionPolish(),a=target([0,1,1,1]),b=target([0,0,1,1]),first=r(),next=r();
 fx.render(a,first,{...options,revealMs:500,now:0});
 let out=fx.render(b,next,{...options,revealMs:500,now:100,reason:'geometry'});close(out.canvas.data[1],.8);assert.equal(out.active,true);
 out=fx.render(b,next,{...options,revealMs:500,now:350});close(out.canvas.data[1],.3);
 out=fx.render(b,next,{...options,revealMs:0,now:351});assert.equal(out.canvas,b);assert.equal(out.active,false);assert.equal(fx.history,null);
});
