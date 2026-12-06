import test from 'node:test';
import assert from 'node:assert/strict';
import {CharacterArtwork,artworkGeometry,zoomArtwork,normalizeArtworkPlacement,artworkPreferences} from './character-artwork.js';
const frame={width:350,height:80}, portrait={width:600,height:1200};
test('vertical portrait preserves proportions and feathered edges in header',()=>{
 const g=artworkGeometry(frame,portrait,{},'header');
 assert.equal(g.height/g.width,2);assert.ok(g.height>frame.height);assert.ok(g.feather>0&&g.feather<=32);
});
test('wheel zoom preserves the image point underneath the cursor',()=>{
 const p=normalizeArtworkPlacement({x:.5,y:.5,zoom:1},'header'), anchor={x:180,y:30};
 const a=artworkGeometry(frame,portrait,p,'header');const next=zoomArtwork(frame,portrait,p,'header',1.25,anchor);const b=artworkGeometry(frame,portrait,next,'header');
 assert.ok(Math.abs((anchor.x-a.left)/a.width-(anchor.x-b.left)/b.width)<1e-8);
 assert.ok(Math.abs((anchor.y-a.top)/a.height-(anchor.y-b.top)/b.height)<1e-8);
});
test('dragging cannot completely lose an image outside the viewport',()=>{
 for(const x of [-100,100])for(const y of [-100,100]){const g=artworkGeometry(frame,portrait,{x,y,zoom:.2},'header');assert.ok(g.left<frame.width&&g.left+g.width>0&&g.top<frame.height&&g.top+g.height>0);}
});
test('header and full background preferences stay independent',()=>{
 const p=artworkPreferences({mode:'background',header:{zoom:2,x:.3},background:{zoom:.75,x:.8}});assert.equal(p.header.zoom,2);assert.equal(p.background.zoom,.75);assert.equal(p.header.x,.3);assert.equal(p.background.x,.8);assert.equal(p.mode,'background');
});
test('invalid persisted values and extreme image proportions are bounded',()=>{
 const p=artworkPreferences({mode:'invalid',header:{zoom:Infinity,x:NaN,opacity:-4}});assert.equal(p.mode,'header');assert.equal(p.header.zoom,1);assert.equal(p.header.opacity,.1);
 const g=artworkGeometry(frame,{width:50000,height:1},{zoom:100},'header');assert.ok(g.width<frame.width*13);assert.ok(g.feather<=g.height*.24);assert.equal(artworkGeometry(frame,{width:0,height:0},p.header,'header'),null);
});

test('artwork edits save automatically and closing waits for changes made during a save',async t=>{
 const documentBefore=globalThis.document,observerBefore=globalThis.ResizeObserver;
 const createElement=tag=>({
  tag,children:[],style:{setProperty(){}},classList:{add(){},remove(){},toggle(){}},
  append(...children){for(const child of children){child.parentElement=this;this.children.push(child);}},
  prepend(child){this.append(child);},replaceChildren(){this.children=[];},
  addEventListener(){},setAttribute(){},removeAttribute(){},showModal(){this.open=true;},close(){this.open=false;},
 });
 const find=(element,tag)=>element.tag===tag?element:element.children.map(child=>find(child,tag)).find(Boolean);
 globalThis.document={createElement,body:createElement('body'),getElementById:()=>null};
 globalThis.ResizeObserver=class{observe(){}disconnect(){}};
 t.mock.timers.enable({apis:['setTimeout']});
 try{
  const writes=[],preferences=[];
  const artwork=new CharacterArtwork({
   summary:createElement('div'),head:createElement('div'),inspector:createElement('aside'),trigger:createElement('button'),
   context:()=> 'campaign',toast(){},save:(_id,_asset,text)=>new Promise(resolve=>writes.push({text,resolve})),
  });
  artwork.storePreferences=(_scope,_id,prefs)=>{preferences.push(prefs.mode);return true;};
  artwork.sync({characterId:'hero',instance:{}},true);
  artwork.trigger.onclick();
  const mode=find(artwork.dialog,'select'),caption=find(artwork.dialog,'textarea');
  mode.value='background';mode.onchange();
  caption.value='Первое описание';caption.oninput();
  t.mock.timers.tick(649);assert.equal(writes.length,0);
  t.mock.timers.tick(1);assert.equal(writes[0].text,'Первое описание');
  caption.value='Итоговое описание';caption.oninput();
  artwork.close();assert.equal(artwork.dialog.open,true);
  writes[0].resolve({assetId:''});await Promise.resolve();
  assert.deepEqual(preferences,['background']);
  assert.equal(writes[1].text,'Итоговое описание');
  writes[1].resolve({assetId:''});await Promise.resolve();
  assert.equal(artwork.dialog.open,false);
 }finally{globalThis.document=documentBefore;globalThis.ResizeObserver=observerBefore;}
});

test('header resize is bounded and persists independently from zoom',()=>{
 assert.equal(artworkPreferences({headerHeight:900}).headerHeight,500);
 assert.equal(artworkPreferences({headerHeight:1}).headerHeight,74);
 assert.equal(artworkPreferences({headerHeight:185,header:{zoom:2}}).headerHeight,185);
});
