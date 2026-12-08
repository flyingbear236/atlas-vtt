import {test} from 'node:test';
import assert from 'node:assert/strict';
import {MAP_BACKGROUND, visionContains, lookAngle, lookHandle, hitLookHandle, VisionMask, VisionControls, updateVisionView} from './vision.js';
import {areasAtPoint, drawAreaShape, AreaProjection} from './spatial-actions.js';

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

test('GM FOV picker uses the complete scene catalog, not the visible projection',t=>{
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
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','a','b','c']);
 assert.equal(controls.actor.children[3].textContent,'Вера · Второй');
 controls.actor.value='b';controls.actor.onchange();
 assert.deepEqual(chosen,[{id:'b',focus:false,gm:true}]);
 controls.refresh({...state,vision:{mode:'none'},tokens:{}},true,'b','f');
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','b','a','c']);
 delete state.tokenCatalog.b;
 controls.refresh(state,true,'','f');
 assert.deepEqual(controls.actor.children.map(o=>o.value),['','a','c']);
 for(let i=0;i<80;i++)state.tokenCatalog['n'+i]={id:'n'+i,name:'Страж '+i,floorId:'f'};
 state.tokenCatalog.last={id:'last',name:'Последний',floorId:'g'};
 controls.refresh(state,true,'a','f');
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

test('mask uses one viewport surface and keeps the raster while the world view stays fixed',()=>{
 const original=globalThis.document,operations=[];
 const g={setTransform(){},clearRect(){operations.push('clear');},fillRect(){},beginPath(){},
  moveTo(){},lineTo(){},closePath(){},fill(){operations.push(this.globalCompositeOperation);}};
 const surface={width:0,height:0,setAttribute(){},getContext:()=>g};
 globalThis.document={createElement:()=>surface};
 try{
  const mask=new VisionMask(),ctx={save(){},restore(){},setTransform(){},drawImage(){operations.push('draw');}};
  const v={mode:'union',floorId:'f',masks:[rectangle(0,0,10,10),rectangle(5,5,15,15)]};
  mask.draw(ctx,v,{x:0,y:0,scale:1},200,100,2);
  mask.draw(ctx,v,{x:0,y:0,scale:1},200,100,2);
  assert.deepEqual(operations,['clear','destination-out','destination-out','draw','draw']);
  assert.deepEqual([surface.width,surface.height],[400,200]);
 }finally{globalThis.document=original;}
});

test('full hiding covers map annotations with the empty board color and releases the overlay',t=>{
 const document=globalThis.document, fills=[], cuts=[];
 const g={setTransform(){},clearRect(){},fillRect(){fills.push(this.fillStyle);},beginPath(){},
  moveTo(){},lineTo(){},closePath(){},fill(){cuts.push(this.globalCompositeOperation);}};
 const surface={width:0,height:0,setAttribute(){},getContext:()=>g,remove(){this.parentNode=null;}};
 const mount={append(canvas){canvas.parentNode=this;}};
 globalThis.document={createElement:()=>surface};
 t.after(()=>{globalThis.document=document;});
 let boardDraws=0;
 const ctx={save(){},restore(){},setTransform(){},drawImage(){boardDraws++;}};
 const mask=new VisionMask(mount),camera={x:0,y:0,scale:1};
 const dimmed={mode:'selected',floorId:'f',masks:[rectangle(0,0,10,10)]};
 mask.draw(ctx,dimmed,camera,200,100,2);
 const opaque=updateVisionView(dimmed,{mode:'selected',floorId:'f',reuseMasks:true,hideOutsideVision:true});
 mask.draw(ctx,opaque,camera,200,100,2);
 mask.draw(ctx,opaque,camera,200,100,2);
 assert.deepEqual(fills,['rgba(6,12,16,.91)',MAP_BACKGROUND]);
 assert.deepEqual(cuts,['destination-out','destination-out']);
 assert.equal(boardDraws,1);
 assert.strictEqual(surface.parentNode,mount);

 mask.draw(ctx,{...opaque,masks:null},camera,200,100,2);
 assert.equal(fills.at(-1),MAP_BACKGROUND);
 assert.equal(cuts.length,2);
 mask.draw(ctx,{mode:'full',hideOutsideVision:true},camera,200,100,2);
 assert.equal(surface.parentNode,null);
 assert.deepEqual([surface.width,surface.height],[1,1]);

 mask.draw(ctx,{...opaque,masks:null},camera,200,100,2);
 assert.equal(fills.length,4);
 mask.draw(ctx,dimmed,camera,200,100,2);
 assert.equal(surface.parentNode,null);
 assert.equal(boardDraws,2);
});

test('clipped areas draw and inspect the same shape, including contour reuse after a tick',()=>{
 const region={id:'a',floorId:'f',center:p(0,0),radiusMeters:20,visible:true,color:'#FF5522',
  contour:rectangle(-18,-10,5,10)};
 const op=new AreaProjection(),areas=op.accept([region]);
 const next=op.accept([{...region,contour:undefined,reuseContour:true,remainingMs:1000}]);
 assert.strictEqual(next[0].contour,areas[0].contour);
 const state={mapTools:{calibration:{metersPerUnit:1}},areas:next};
 assert.equal(areasAtPoint(state,'f',2,0,false).length,1);
 assert.equal(areasAtPoint(state,'f',10,0,false).length,0);
 const paths=[];
 const ctx={save(){},restore(){},beginPath(){},closePath(){},fill(){},stroke(){},lineTo(x,y){paths.push([x,y]);},moveTo(x,y){paths.push([x,y]);},globalAlpha:1};
 drawAreaShape(ctx,next[0],20,1,.5);
 assert.deepEqual(paths,[[-9,-5],[2.5,-5],[2.5,5],[-9,5]]);
});
