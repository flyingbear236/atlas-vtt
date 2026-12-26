import {applyAppearance} from '../themes/theme.js';
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {MAP_BACKGROUND, VisibleWalls, visibleWallIntervals, visionContains, lookAngle, lookHandle, hitLookHandle, VisionMask, VisionControls, updateVisionView, maskRasterSize, visionUIChanged, visionAreaUIChanged, visionInitiativeUIChanged} from './vision.js';
import {areasAtPoint, drawAreaShape, AreaProjection} from '../actions/spatial-actions.js';

const p=(x,y)=>({x,y});
const rectangle=(left,top,right,bottom)=>[p(left,top),p(right,top),p(right,bottom),p(left,bottom)];

test('GM preview can choose a character outside the projected token list',t=>{
 const document=globalThis.document;
 const createElement=()=>({
  isConnected:true,children:[],setAttribute(){},remove(){this.isConnected=false;},
  append(...children){this.children.push(...children);},
  replaceChildren(...children){this.children=children;},
  get firstChild(){return this.children[0];},
 });
 globalThis.document={createElement};
 t.after(()=>{globalThis.document=document;});
 const chosen=[];
 const controls=new VisionControls({mount:createElement(),choose:(id,focus,gm)=>chosen.push({id,focus,gm})});
 const active={id:'a',name:'Алиса',floorId:'f'};
 const other={id:'b',name:'Борис',floorId:'g'};
 const state={vision:{mode:'selected'},playerPreview:true,activeTokenId:'a',ownedTokens:{a:active},
  previewTokenChoices:new Map([['a',active],['b',other]])};
 controls.refresh(state,false,'a','f');
 assert.deepEqual(controls.actor.children.map(option=>option.value),['','a','b']);
 controls.actor.value='b';
 controls.actor.onchange();
 assert.deepEqual(chosen,[{id:'b',focus:false,gm:false}]);
 assert.equal(controls.actor.value,'a');
 controls.refresh({...state,activeTokenId:'b'},false,'b','g');
 assert.equal(controls.actor.value,'b');
 controls.refresh(null,false,'','');
 assert.equal(controls.updateActorOptions,null);
});

test('only player preview offers the GM a searchable observer picker',t=>{
 const document=globalThis.document;
 const createElement=()=>({
  isConnected:true,children:[],setAttribute(){},remove(){this.isConnected=false;},
  append(...children){this.children.push(...children);},
  replaceChildren(...children){this.children=children;},
  get firstChild(){return this.children[0];},
 });
 globalThis.document={createElement};
 t.after(()=>{globalThis.document=document;});
 const chosen=[];
 const controls=new VisionControls({mount:createElement(),choose:(id,focus,gm)=>chosen.push({id,focus,gm})});
 const a={id:'a',name:'Алиса',floorId:'f'},b={id:'b',name:'Борис',floorId:'f'},c={id:'c',name:'Вера',floorId:'g'};
 const state={vision:{mode:'selected'},tokens:{a},tokenCatalog:{a,b,c},floors:{f:{name:'Первый'},g:{name:'Второй'}}};
 controls.refresh(state,true,'a','f');
 assert.equal(controls.mount.hidden,true);
 assert.equal(controls.actor,null);
 state.playerPreview=true;
 state.previewTokenChoices=new Map(Object.entries(state.tokenCatalog));
 state.activeTokenId='a';
 controls.refresh(state,false,'a','f');
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','a','b','c']);
 assert.equal(controls.actor.children[3].textContent,'Вера · Второй');
 controls.actor.value='b';controls.actor.onchange();
 assert.deepEqual(chosen,[{id:'b',focus:false,gm:false}]);
 controls.refresh({...state,activeTokenId:'b',tokens:{}},false,'b','f');
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','b','a','c']);
 delete state.tokenCatalog.b;state.previewTokenChoices.delete('b');
 controls.refresh(state,false,'','f');
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','a','c']);
 for(let i=0;i<80;i++)state.tokenCatalog['n'+i]={id:'n'+i,name:'Страж '+i,floorId:'f'};
 state.tokenCatalog.last={id:'last',name:'Последний',floorId:'g'};
 state.previewTokenChoices=new Map(Object.entries(state.tokenCatalog));
 controls.refresh(state,false,'a','f');
 assert.equal(controls.actor.children.length,65);
 controls.search.value='последний';controls.search.oninput();
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','a','last']);
});

test('vision unions masks in the current floor and handles all viewer modes',()=>{
 const v={mode:'union',floorId:'f',masks:[rectangle(0,0,10,10),rectangle(5,5,20,20)]};
 assert.ok(visionContains(v,'f',2,2));
 assert.ok(visionContains(v,'f',7,7));
 assert.ok(visionContains(v,'f',15,15));
 assert.equal(visionContains(v,'f',2,15),false);
 assert.equal(visionContains(v,'other',7,7),false);
 assert.equal(visionContains({...v,mode:'none',masks:[]},'f',7,7),false);
 assert.ok(visionContains({...v,mode:'full'},'other',100,100));
});

test('look handle is independent of sprite rotation and covers only its own hit circle',()=>{
 const token={x:5,y:5,size:20,lookAngle:90,rotation:180};
 const handle=lookHandle(token,2);
 assert.equal(handle.x,5+Math.cos(Math.PI/2)*15.5);
 assert.equal(handle.y,20.5);
 assert.equal(handle.r,3.5);
 assert.ok(hitLookHandle(handle,p(5,18)));
 assert.equal(hitLookHandle(handle,p(5,16)),false);
 assert.equal(lookAngle(token,p(5,0)),270);
});

test('turning one observer replaces only that observer mask',()=>{
 const previous={mode:'union',masks:[rectangle(0,0,10,10),rectangle(5,5,20,20)]};
 const update=updateVisionView(previous,{mode:'union',reuseMasks:true,maskChanges:{1:null}});
 assert.strictEqual(update.masks[0],previous.masks[0]);
 assert.equal(update.masks[1],null);
 assert.ok(previous.masks[1].length);
});

function mockMaskDOM(t){
 const prior=globalThis.document,operations=[],surfaces=[];
 const node=tag=>({tag,style:{},width:0,height:0,parentNode:null,children:[],setAttribute(){},append(child){child.remove();child.parentNode=this;this.children.push(child);},remove(){if(this.parentNode){this.parentNode.children=this.parentNode.children.filter(c=>c!==this);this.parentNode=null;}}});
 globalThis.document={createElement(tag){const n=node(tag);if(tag==='canvas'){
  surfaces.push(n);const g={setTransform(...args){operations.push(['transform',...args]);},clearRect(){operations.push(['clear']);},fillRect(){operations.push(['cover',this.fillStyle]);},beginPath(){},moveTo(){},lineTo(){},closePath(){},save(){operations.push(['save']);},restore(){operations.push(['restore']);},clip(){operations.push(['clip']);},fill(){operations.push(['cut',this.globalCompositeOperation]);},stroke(){operations.push(['stroke',this.lineWidth,this.globalAlpha,this.globalCompositeOperation]);},drawImage(c,x,y){operations.push(['guard',x,y]);}};n.getContext=()=>g;
 }return n;}};
 t.after(()=>{globalThis.document=prior;});
 const draws=[],ctx={save(){},restore(){},setTransform(){},drawImage(...args){draws.push(args.slice(1));}};
 return {operations,surfaces,ctx,draws,mount:node('stage')};
}

test('pan reuses one bounded raster and crops it in world coordinates',t=>{
 const {ctx,draws,surfaces,operations}=mockMaskDOM(t),mask=new VisionMask();
 const v={mode:'union',floorId:'f',masks:[rectangle(0,0,10,10),rectangle(5,5,15,15)]},camera={x:0,y:0,scale:1};
 const draw=(x,y,now)=>mask.draw(ctx,v,{...camera,x,y},200,100,2,{now});
 assert.equal(draw(0,0,0).reason,'initial');assert.deepEqual([surfaces[0].width,surfaces[0].height],[400,200]);
 assert.equal(draw(2,0,16).reason,'camera');assert.deepEqual([surfaces[0].width,surfaces[0].height],[600,300]);
 assert.equal(draw(12,-5,32).status,'hit');assert.deepEqual(draws.at(-1),[120,40,400,200,0,0,200,100]);
 assert.equal(draw(-48,0,48).status,'hit');assert.equal(draw(-49,0,64).reason,'camera');
 assert.equal(surfaces.length,1);assert.equal(operations.filter(x=>x[0]==='clear').length,3);
 const shifted=mask.draw(ctx,v,{...camera,x:-49,scale:2},200,100,2,{now:80});assert.equal(shifted.reason,'zoom');assert.equal(shifted.padded,false);
});

test('geometry changes discard overscan immediately and camera-only motion restores it after grace',t=>{
 const {ctx,operations}=mockMaskDOM(t),mask=new VisionMask(),v={mode:'selected',floorId:'f',masks:[rectangle(0,0,10,10)]};
 const draw=(view,x,now,opts={})=>mask.draw(ctx,view,{x,y:0,scale:1},200,100,2,{now,...opts});
 draw(v,0,0);draw(v,10,16);
 const next=updateVisionView(v,{...v,reuseMasks:true,maskChanges:{0:rectangle(1,0,11,10)}});
 assert.equal(draw(next,10,40).reason,'geometry');assert.equal(mask.canvas.width,400);
 assert.equal(draw(next,12,56).padded,false);
 assert.equal(draw(next,14,300).padded,true);assert.equal(mask.canvas.width,600);
 assert.equal(draw(next,15,316).status,'hit');
 const next2=updateVisionView(next,{...next,reuseMasks:true,maskChanges:{0:rectangle(2,0,12,10)}});
 assert.equal(draw(next2,10,400).reason,'geometry');assert.equal(mask.canvas.width,400);
 const cuts=operations.filter(x=>x[0]==='cut').length;
 assert.equal(draw(next2,10,416,{floorId:'other'}).reason,'floor');assert.equal(operations.filter(x=>x[0]==='cut').length,cuts);
 assert.equal(draw(next2,10,432,{floorId:'other'}).status,'hit');
 assert.equal(draw(next2,10,448,{floorId:'f',quality:.5}).reason,'floor');assert.deepEqual([mask.canvas.width,mask.canvas.height],[200,100]);
 assert.equal(draw(next2,10,464,{quality:1}).reason,'resolution');
 assert.equal(draw(next2,10,480,{mode:'viewport'}).reason,'mode');assert.equal(draw(next2,11,496,{mode:'viewport'}).reason,'camera');
});

test('overscan is limited by pixel and edge budget, with viewport fallback for huge displays',()=>{
 const small=maskRasterSize(803,767,1.575);assert.ok(small.padX>0);assert.ok(small.w*small.h<=8*1024*1024);
 const large=maskRasterSize(1920,1080,2);assert.ok(large.w*large.h<=8*1024*1024);assert.ok(large.w<=4096);assert.equal(large.padX,0);
 const huge=maskRasterSize(3840,2160,2);assert.deepEqual(huge,{w:7680,h:4320,padX:0,padY:0});
});

test('a large fog raster stays smaller through consecutive FOV updates and restores quality when idle',t=>{
 const {ctx,mount}=mockMaskDOM(t),mask=new VisionMask(mount),camera={x:0,y:0,scale:1};
 const fog={revision:1,paint(){}};
 const draw=(masks,now)=>mask.draw(ctx,{mode:'selected',floorId:'f',hideOutsideVision:true,masks},camera,2252.83,1652.5,1.2,{now,fog,softEdges:true});
 const start=[rectangle(0,0,20,20)],next=[rectangle(1,0,21,20)],last=[rectangle(2,0,22,20)];
 const idle=draw(start,0);
 assert.ok(idle.pixels>5_000_000);
 const moving=draw(next,60);
 assert.ok(moving.pixels<3_150_000);
 assert.strictEqual(mask.cache.masks,next);
 assert.equal(draw(last,120).pixels,moving.pixels);
 assert.equal(mask.needsFrame(369),false);
 assert.equal(mask.needsFrame(370),true);
 assert.equal(draw(last,370).pixels,idle.pixels);
 assert.equal(mask.needsFrame(1000),false);
});

test('opaque overlay stays above annotations, guards translated edges and releases on disable or mode change',t=>{
 const {ctx,draws,operations,mount,surfaces}=mockMaskDOM(t),mask=new VisionMask(mount),camera={x:0,y:0,scale:1};
 const dimmed={mode:'selected',floorId:'f',masks:[rectangle(0,0,10,10)]};
 const opaque=updateVisionView(dimmed,{mode:'selected',floorId:'f',reuseMasks:true,hideOutsideVision:true});
 mask.draw(ctx,dimmed,camera,200,100,2,{now:0});mask.draw(ctx,opaque,camera,200,100,2,{now:16});
 assert.equal(draws.length,1);assert.equal(mask.overlay.parentNode,mount);assert.equal(mask.canvas.parentNode,mask.overlay);
 assert.equal(mask.canvas.style.transform,'translate(0px,0px)');
 mask.draw(ctx,opaque,{...camera,x:5},200,100,2,{now:32});assert.equal(operations.filter(x=>x[0]==='guard').length,4);
 const clearCount=operations.filter(x=>x[0]==='clear').length;
 assert.equal(mask.draw(ctx,opaque,{...camera,x:10},200,100,2,{now:48}).status,'hit');assert.equal(mask.canvas.style.transform,'translate(-55px,-25px)');
 assert.equal(operations.filter(x=>x[0]==='clear').length,clearCount);
 const cuts=operations.filter(x=>x[0]==='cut').length;
 mask.draw(ctx,{...opaque,masks:null},camera,200,100,2,{now:64});assert.equal(operations.filter(x=>x[0]==='cut').length,cuts);assert.equal(operations.filter(x=>x[0]==='cover').at(-1)[1],MAP_BACKGROUND);
 mask.draw(ctx,dimmed,camera,200,100,2,{now:80});assert.equal(mount.children.length,0);assert.equal(draws.length,2);
 mask.draw(ctx,opaque,camera,200,100,2,{now:96});const old=mask.canvas;
 mask.draw(ctx,opaque,camera,200,100,2,{mode:'off',now:112});assert.equal(mount.children.length,0);assert.deepEqual([old.width,old.height],[1,1]);assert.equal(mask.canvas,null);
 mask.draw(ctx,opaque,camera,200,100,2,{now:128});assert.equal(surfaces.length,2);mask.draw(ctx,{mode:'full'},camera,200,100,2,{now:144});assert.equal(mount.children.length,0);assert.equal(mask.canvas,null);
});

test('FOV UI refresh only follows actual roster, initiative and editable area dependencies',()=>{
 const v={mode:'selected',noObserver:false,masks:[]};assert.equal(visionUIChanged(v,{...v,masks:[rectangle(0,0,1,1)]}),false);assert.equal(visionUIChanged(v,{...v,noObserver:true}),true);assert.equal(visionUIChanged(v,{...v,mode:'none'}),true);
 const initiative={active:'a',round:1,activePosition:{x:0,y:0}};assert.equal(visionInitiativeUIChanged(initiative,{...initiative,activePosition:{x:2,y:3}}),false);assert.equal(visionInitiativeUIChanged(initiative,{...initiative,active:'b'}),true);
 const a={id:'a',floorId:'f',radiusMeters:2,remainingMs:1000,spatial:{blocksVision:true},contour:rectangle(0,0,2,2)};
 assert.equal(visionAreaUIChanged([a],[{...a,contour:rectangle(0,0,3,3)}]),false);assert.equal(visionAreaUIChanged([a],[{...a,remainingMs:500}]),true);assert.equal(visionAreaUIChanged([a],[{...a,spatial:{blocksVision:false}}]),true);assert.equal(visionAreaUIChanged([a],[]),true);
});

test('clipped areas draw and inspect the same shape, including contour reuse after a tick',()=>{
 const region={id:'a',floorId:'f',center:p(0,0),radiusMeters:20,visible:true,color:'#e2a36e',
  contour:rectangle(-18,-10,5,10)};
 const op=new AreaProjection(),areas=op.accept([region]);
 const next=op.accept([{...region,contour:undefined,reuseContour:true,remainingMs:1000}]);
 assert.strictEqual(next[0].contour,areas[0].contour);
 const state={mapTools:{calibration:{metersPerUnit:1}},areas:next};
 assert.equal(areasAtPoint(state,'f',2,0,false).length,1);
 assert.equal(areasAtPoint(state,'f',10,0,false).length,0);
 const paths=[];
 const ctx={save(){},restore(){},createRadialGradient(){return {addColorStop(){}};},setLineDash(){},beginPath(){},closePath(){},fill(){},stroke(){},lineTo(x,y){paths.push([x,y]);},moveTo(x,y){paths.push([x,y]);},globalAlpha:1};
 drawAreaShape(ctx,next[0],20,1,.5);
 assert.deepEqual(paths,[[-9,-5],[2.5,-5],[2.5,5],[-9,5]]);
});


test('restricted predicted raster clips each eye before cutting, and missing clips fail closed',t=>{
 const {ctx,operations}=mockMaskDOM(t),mask=new VisionMask(),camera={x:0,y:0,scale:1};
 const v={mode:'union',floorId:'f',masks:[rectangle(0,0,20,20),rectangle(30,30,40,40)],predictionClips:{0:rectangle(0,0,10,10)}};
 mask.draw(ctx,v,camera,200,100,2,{now:0});
 assert.deepEqual(operations.filter(o=>['save','clip','cut','restore'].includes(o[0])).map(o=>o[0]),['save','clip','cut','restore','cut']);
 assert.equal(visionContains(v,'f',15,15),false);assert.equal(visionContains(v,'f',5,5),true);assert.equal(visionContains(v,'f',35,35),true);
 operations.length=0;mask.draw(ctx,{...v,predictionClips:{0:null}},camera,200,100,2,{now:16});
 assert.equal(operations.filter(o=>o[0]==='cut').length,1);
});

test('owned foreground is bounded and removed with the opaque overlay',t=>{
 const {ctx,mount}=mockMaskDOM(t),mask=new VisionMask(mount),camera={x:0,y:0,scale:1};
 mask.draw(ctx,{mode:'selected',floorId:'f',masks:[],hideOutsideVision:true},camera,3000,2000,2,{now:0});
 let painted=0;mask.drawForeground(camera,3000,2000,2,{x:1500,y:1000,size:2000},()=>painted++);
 assert.equal(painted,1);const foreground=mask.foreground;assert.ok(foreground.width<=1024&&foreground.height<=1024);assert.equal(foreground.parentNode,mask.overlay);
 mask.clear();assert.deepEqual([foreground.width,foreground.height],[1,1]);assert.equal(foreground.parentNode,null);assert.equal(mount.children.length,0);
});

test('zoom reuses a fully covered world raster and schedules one final quality rebuild',t=>{
 const {ctx,draws,operations}=mockMaskDOM(t),mask=new VisionMask();
 const v={mode:'selected',floorId:'f',masks:[rectangle(0,0,20,20)]};
 const draw=(x,y,scale,now,opts={})=>mask.draw(ctx,v,{x,y,scale},200,100,2,{now,...opts});
 draw(0,0,1,0);
 const zoom=draw(10,5,1.25,16);
 assert.equal(zoom.status,'hit');assert.equal(zoom.zoomReused,true);
 assert.deepEqual(draws.at(-1),[20,10,320,160,0,0,200,100]);
 assert.equal(draw(10,5,1.25,155).status,'hit');assert.equal(mask.needsFrame(155),false);
 assert.equal(mask.needsFrame(156),true);assert.equal(draw(10,5,1.25,156).reason,'zoom-settle');
 assert.equal(mask.needsFrame(500),false);assert.equal(operations.filter(o=>o[0]==='clear').length,2);
 assert.equal(draw(10,5,1.4,170,{mode:'viewport'}).reason,'mode');
 assert.equal(draw(10,5,1.5,186,{mode:'viewport'}).reason,'zoom');
});

test('zoom-out expands bounded cache only when coverage is missing and geometry changes invalidate it immediately',t=>{
 const {ctx,draws}=mockMaskDOM(t),mask=new VisionMask();
 const v={mode:'selected',floorId:'f',masks:[rectangle(0,0,20,20)]};
 const draw=(view,x,y,scale,now)=>mask.draw(ctx,view,{x,y,scale},200,100,2,{now});
 draw(v,0,0,1,0);
 const first=draw(v,-25,-12.5,.8,16);assert.equal(first.reason,'zoom');assert.equal(first.padded,true);
 const second=draw(v,100-100/.7,50-50/.7,.7,32);assert.equal(second.status,'hit');assert.equal(second.zoomReused,true);
 const [sx,sy,sw,sh]=draws.at(-1);assert.ok(sx>=0&&sy>=0&&sx+sw<=mask.canvas.width&&sy+sh<=mask.canvas.height);
 const changed={...v,masks:[rectangle(2,2,20,20)]};assert.equal(draw(changed,100-100/.7,50-50/.7,.7,48).reason,'geometry');assert.equal(mask.needsFrame(1000),false);
 // A large scale jump can never stretch or crop the old texture out of bounds.
 assert.equal(draw(changed,0,0,.2,64).reason,'zoom');assert.equal(mask.cache.scale,.4);
});

test('opaque zoom requires a guarded raster and maintains exact overlay transform; revocation never waits for settle',t=>{
 const {ctx,operations,mount}=mockMaskDOM(t),mask=new VisionMask(mount);
 const v={mode:'selected',floorId:'f',masks:[rectangle(0,0,20,20)],hideOutsideVision:true};
 const draw=(view,x,y,scale,now)=>mask.draw(ctx,view,{x,y,scale},200,100,2,{now});
 draw(v,0,0,1,0);
 const first=draw(v,10,5,1.1,16);assert.equal(first.reason,'zoom');assert.equal(first.padded,true);
 assert.equal(operations.filter(o=>o[0]==='guard').length,4);
 const second=draw(v,20,10,1.32,32);assert.equal(second.status,'hit');assert.equal(second.zoomReused,true);
 const ratio=1.32/1.1,cache=mask.cache;
 assert.ok(Math.abs(parseFloat(mask.canvas.style.width)-cache.w/2)<1e-8);
 const sx=(20-cache.x)*cache.scale+cache.padX,sy=(10-cache.y)*cache.scale+cache.padY;
 const transform=mask.canvas.style.transform.match(/translate\(([^p]+)px,([^p]+)px\) scale\(([^)]+)\)/);
 assert.ok(Math.abs(Number(transform[3])-ratio)<1e-8);
 assert.ok(Math.abs(Number(transform[1])+sx*ratio/2)<1e-8);assert.ok(Math.abs(Number(transform[2])+sy*ratio/2)<1e-8);
 const revoked={...v,masks:[]};assert.equal(draw(revoked,20,10,1.32,48).reason,'geometry');assert.equal(mask.needsFrame(1000),false);
 assert.equal(operations.filter(o=>o[0]==='cover').at(-1)[1],MAP_BACKGROUND);
});


test('visual mask uses bounded compositing buffers, preserves opaque overlay and does not rerasterize geometry for reveal frames',t=>{
 const {ctx,mount,operations}=mockMaskDOM(t),mask=new VisionMask(mount),camera={x:0,y:0,scale:1};
 const a={mode:'selected',floorId:'f',hideOutsideVision:true,masks:[rectangle(0,0,10,10)]},b={...a,masks:[rectangle(5,0,15,10)]};
 const draw=(v,now,opts={})=>mask.draw(ctx,v,camera,200,100,1,{now,softEdges:true,smoothReveal:true,revealMs:100,effectContext:'same',...opts});
 let result=draw(a,0);assert.equal(result.polishActive,false);assert.ok(result.polishPixels<200*100*1.3);assert.ok(result.auxPixels<200*100/3);assert.equal(mask.presented.parentNode,mask.overlay);assert.notEqual(mask.presented,mask.canvas);
 result=draw(b,16);assert.equal(result.reason,'geometry');assert.equal(result.polishActive,true);assert.ok(mask.needsFrame(32));
 const cuts=operations.filter(x=>x[0]==='cut').length;
 result=draw(b,32);assert.equal(result.status,'hit');assert.equal(operations.filter(x=>x[0]==='cut').length,cuts);assert.equal(result.polishActive,true);
 result=draw(b,116);assert.equal(result.polishActive,false);assert.equal(mask.needsFrame(117),false);
 const previous=mask.presented;mask.polish.invalidate();assert.equal(previous.parentNode,mask.overlay); // invalidate does not detach a live opaque layer between frames
 result=draw(b,132,{softEdges:false,smoothReveal:false});assert.equal(result.polishPixels,0);assert.equal(mask.presented,mask.canvas);assert.equal(mask.canvas.parentNode,mask.overlay);assert.equal(previous.width,1);
 mask.clear();assert.equal(mount.children.length,0);
});


test('single-eye short reveal strokes only the contour, no extra buffers, no rerender on cache hit',t=>{
 const {ctx,mount,operations,surfaces}=mockMaskDOM(t),mask=new VisionMask(mount);
 const v={mode:'selected',floorId:'f',hideOutsideVision:true,masks:[rectangle(0,0,100,100)]},camera={x:0,y:0,scale:1};
 const draw=(vision,x,now,opts={})=>mask.draw(ctx,vision,{...camera,x},1074,767,1.575,{now,softEdges:true,smoothReveal:true,revealMs:10,...opts});
 let out=draw(v,0,0);assert.equal(out.softMode,'contour');assert.equal(out.shortReveal,true);assert.equal(out.polishPixels,0);assert.equal(out.auxPixels,0);assert.equal(surfaces.length,1);assert.equal(mask.presented,mask.canvas);
 assert.deepEqual(operations.filter(o=>o[0]==='stroke').map(o=>[o[1],o[3]]),[[6,'source-over'],[4,'source-over'],[2,'source-over']]);
 out=draw(v,0,16);assert.equal(out.status,'hit');assert.equal(operations.filter(o=>o[0]==='stroke').length,3);assert.equal(mask.needsFrame(16),false);
 const next={...v,masks:[rectangle(1,0,101,100)]};out=draw(next,2,32);assert.equal(out.reason,'geometry');assert.equal(out.padded,false);assert.equal(surfaces.length,1);assert.equal(operations.filter(o=>o[0]==='stroke').length,6);
 out=draw(next,2,48,{revealMs:100});assert.equal(out.reason,'opacity');assert.ok(out.auxPixels>0);assert.ok(mask.presented!==mask.canvas);
 out=draw(next,2,64,{revealMs:10});assert.equal(out.reason,'opacity');assert.equal(out.auxPixels,0);assert.equal(mask.presented,mask.canvas);
 mask.clear();assert.equal(mount.children.length,0);
});

test('slow-frame reveal bypass has hysteresis and does not oscillate near threshold',t=>{
 const {ctx}=mockMaskDOM(t),mask=new VisionMask(),v={mode:'selected',floorId:'f',masks:[rectangle(0,0,10,10)]},camera={x:0,y:0,scale:1};
 const draw=(now,frameMs)=>mask.draw(ctx,v,camera,200,100,1,{now,frameMs,smoothReveal:true,revealMs:25});
 assert.equal(draw(0,17).shortReveal,false);
 assert.equal(draw(30,30).shortReveal,true);
 assert.equal(draw(52,22).shortReveal,true);
 assert.equal(draw(69,17).shortReveal,false);
});


test('foreground sprite uses a stable bounded surface while crossing fractional viewport coordinates',t=>{
 const {ctx,mount,operations}=mockMaskDOM(t),mask=new VisionMask(mount);
 mask.draw(ctx,{mode:'selected',floorId:'f',masks:[],hideOutsideVision:true},{x:0,y:0,scale:1},300,200,2,{now:0});
 mask.drawForegroundRect(300,200,2,{left:-10.25,top:12.75,width:80.5,height:90.25},()=>{});
 const c=mask.foreground,dimensions=[c.width,c.height];
 mask.drawForegroundRect(300,200,2,{left:-9.75,top:13.1,width:80.5,height:90.25},()=>{});
 assert.strictEqual(mask.foreground,c);assert.deepEqual([c.width,c.height],dimensions);
 assert.equal(c.style.left,'-9.75px');assert.equal(c.style.top,'13.1px');
 const transform=operations.filter(o=>o[0]==='transform').at(-1);
 assert.equal(transform[5],9.75*dimensions[0]/81);assert.equal(transform[6],-13.1*dimensions[1]/91);
 mask.drawForegroundRect(300,200,2,{left:301,top:0,width:80,height:80},()=>assert.fail('offscreen'));
 assert.equal(mask.foreground,null);
});

 test('wall centreline includes visible boundary and excludes hidden extensions',()=>{
 const v={mode:'selected',floorId:'f',masks:[rectangle(0,0,10,10)]};
 assert.deepEqual(visibleWallIntervals([-5,0,15,0],v,'f'),[[.25,.75]]);
 assert.deepEqual(visibleWallIntervals([-5,5,15,5],v,'f'),[[.25,.75]]);
 assert.deepEqual(visibleWallIntervals([-5,-1,15,-1],v,'f'),[]);
 assert.deepEqual(visibleWallIntervals([-5,0,15,0],{...v,predictionClips:{0:rectangle(2,0,8,10)}},'f'),[[.35,.65]]);
 assert.deepEqual(visibleWallIntervals([0,0,10,0],v,'other'),[]);
 assert.deepEqual(visibleWallIntervals([-5,0,45,0],{...v,mode:'union',masks:[...v.masks,rectangle(20,0,30,10)]},'f'),[[.1,.3],[.5,.7]]);
 for(const vision of [null,{...v,mode:'full'},{...v,mode:'none'},{...v,masks:[]}]){
  assert.deepEqual(visibleWallIntervals([0,0,10,0],vision,'f'),[]);
 }
 });

test('player dashes without FOV use the whole visible edge, but restricted views without eyes stay empty',()=>{
 const walls=new VisibleWalls(),segments=[];
 const ctx={save(){},restore(){},setLineDash(){},beginPath(){},moveTo(){},lineTo(x,y){segments.push([x,y]);},stroke(){},arc(){},fill(){}};
 const draw=(vision,unrestricted)=>walls.draw(ctx,[{edge:[1,2,30,40],color:'#ded6be'}],vision,'f',{scale:1,x:0,y:0},{right:60,bottom:60},null,unrestricted);
 draw(null,false);draw({mode:'selected',floorId:'f',masks:[]},true);
 assert.deepEqual(segments,[]);
 draw(null,true);assert.deepEqual(segments,[[30,40]]);
});

test('wall vertices survive roundoff at both ends but stay hidden beyond a real cut',()=>{
 const line=[0,5,100,5];
 for(const inset of [0,1e-12,1e-10]){
  const v={mode:'selected',floorId:'f',masks:[rectangle(inset,0,100-inset,10)]};
  assert.deepEqual(visibleWallIntervals(line,v,'f'),[[0,1]]);
  assert.deepEqual(visibleWallIntervals(line,{...v,predictionClips:{0:rectangle(1,0,99,10)}},'f'),[[.01,.99]]);
 }
});

test('wall clipping crosses mask blocks, a concave gap and a second observer',()=>{
 const corners=[p(0,0),p(10,0),p(10,10),p(7,10),p(7,3),p(3,3),p(3,10),p(0,10)];
 const contour=corners.flatMap((a,i)=>{
  const b=corners[(i+1)%corners.length];
  return Array.from({length:16},(_,j)=>p(a.x+(b.x-a.x)*j/16,a.y+(b.y-a.y)*j/16));
 });
 const v={mode:'union',floorId:'f',masks:[contour,rectangle(4,4,6,6)],predictionClips:{0:rectangle(1,0,9,10)}};
 assert.deepEqual(visibleWallIntervals([0,5,10,5],v,'f'),[[.1,.3],[.4,.6],[.7,.9]]);
 assert.deepEqual(visibleWallIntervals([0,3,10,3],v,'f'),[[.1,.9]]);
});

test('moving FOV keeps the dash phase at a fixed point on a diagonal wall',()=>{
 const walls=new VisibleWalls(),lines=[{edge:[0,0,60,80],color:'#ded6be'}];
 const ctx={save(){},restore(){},beginPath(){},lineTo(){},stroke(){},setLineDash([dash,gap]){this.period=dash+gap;},
  moveTo(x,y){this.start=Math.hypot(x,y);}};
 for(const scale of [.33,1,2]){
  for(const left of [1,6.25,12,17.5]){
   const vision={mode:'selected',floorId:'f',masks:[rectangle(left,0,55,80)]};
   walls.draw(ctx,lines,vision,'f',{x:0,y:0,scale},{right:60,bottom:80},null);
   // (30,40) is 50 units along the original wall, regardless of clipping.
   const phase=(ctx.lineDashOffset+50-ctx.start)%ctx.period;
   assert.ok(Math.abs(phase-50%ctx.period)<1e-8);
  }
 }
});

test('visible wall thickness remains constant in screen pixels and defaults to 1.5',()=>{
 const walls=new VisibleWalls(),widths=[],dots=[],ctx={save(){},restore(){},setLineDash(){},beginPath(){},moveTo(){},lineTo(){},stroke(){widths.push(this.lineWidth);},arc(x,y,r){dots.push(r);},fill(){}};
 const vision={mode:'selected',floorId:'f',masks:[rectangle(-1,-1,11,2)]};
 walls.draw(ctx,[{edge:[0,0,10,0],color:'#123456',lineWidth:6},{edge:[0,1,10,1],color:'#123456'}],vision,'f',{x:0,y:0,scale:2},{right:20,bottom:20},null);
 assert.deepEqual(widths,[3,.75]);assert.deepEqual(dots,[1.5,1.5,1,1]);
});

test('wall overlay clears when the view loses its active field of vision or changes floors',t=>{
 const document=globalThis.document;
 const element=()=>({
  style:{},children:[],attributes:{},
  get lastChild(){return this.children.at(-1);},
  append(child){this.children.push(child);child.parentNode=this;},
  replaceChildren(){this.children=[];},
  setAttribute(name,value){this.attributes[name]=value;},
  remove(){this.parentNode.children=this.parentNode.children.filter(child=>child!==this);this.parentNode=null;}
 });
 globalThis.document={createElementNS:element};
 t.after(()=>{globalThis.document=document;});
 const walls=new VisibleWalls(),overlay=element(),ctx={save(){},restore(){},setLineDash(){}};
 const lines=[{edge:[-5,5,15,5],color:'#123456'}],vision={mode:'selected',floorId:'f',masks:[rectangle(0,0,10,10)]};
 const draw=(view,floor='f',fog=null)=>walls.draw(ctx,lines,view,floor,{x:0,y:0,scale:1},{right:20,bottom:20},overlay,false,fog);
 // Changing just the terrain clip must invalidate cached intervals in both directions.
 const predicted={...vision,predictionClips:{0:rectangle(3,0,8,10)}};
 for(const active of [false,true,false]){
  draw(predicted,'f',{terrainPrediction:active});
  assert.equal(overlay.lastChild.children[0].attributes.d,active?'M0 5L10 5':'M3 5L8 5');
 }
 for(const left of [0,1.5,5,6]){
  draw({...vision,predictionClips:{0:rectangle(left,0,10,10)}});
  const path=overlay.lastChild.children[0].attributes;
  assert.equal(path.d,`M${left} 5L10 5`);
  assert.equal(Number(path['stroke-dashoffset'])%9,(left+5)%9);
 }
 for(const [view,floor] of [[{...vision,mode:'none'},'f'],[{...vision,mode:'full'},'f'],[null,'f'],[vision,'other']]){
  draw(vision);
  assert.deepEqual(overlay.lastChild.children.map(node=>node.attributes.d),['M0 5L10 5']);
  draw(view,floor);
  assert.equal(overlay.children.length,0);
 }
});

test('changing theme rebuilds the opaque vision raster on a stationary map',t=>{
 const {ctx,operations,mount}=mockMaskDOM(t),mask=new VisionMask(mount);
 const page={style:{setProperty(){}},dataset:{}};
 t.after(()=>applyAppearance(page,{id:'graphite'}));
 const draw=now=>mask.draw(ctx,{mode:'selected',floorId:'f',hideOutsideVision:true,masks:null},{x:0,y:0,scale:1},240,160,1,{now});
 const original=MAP_BACKGROUND;
 draw(0);
 assert.equal(draw(16).status,'hit');
 applyAppearance(page,{id:'paper'});
 assert.notEqual(MAP_BACKGROUND,original);
 assert.equal(draw(32).status,'rebuild');
 assert.equal(operations.filter(x=>x[0]==='cover').at(-1)[1],MAP_BACKGROUND);
 assert.equal(draw(48).status,'hit');
});
