import test from 'node:test';
import assert from 'node:assert/strict';
import {ArtworkImage,avatarGeometry,artworkGeometry,zoomArtwork,normalizeArtworkPlacement,artworkPreferences} from './character-artwork.js';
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
test('legacy backgrounds no longer override header settings',()=>{
 const p=artworkPreferences({mode:'background',header:{zoom:2,x:.3},background:{zoom:.75,x:.8}});
 assert.equal(p.header.zoom,2);assert.equal(p.header.x,.3);
 assert.deepEqual(Object.keys(p).sort(),['header','headerHeight']);
});
test('invalid persisted values and extreme image proportions are bounded',()=>{
 const p=artworkPreferences({mode:'invalid',header:{zoom:Infinity,x:NaN,opacity:-4}});assert.equal(p.header.zoom,1);assert.equal(p.header.opacity,.1);
 const g=artworkGeometry(frame,{width:50000,height:1},{zoom:100},'header');assert.ok(g.width<frame.width*13);assert.ok(g.feather<=g.height*.24);assert.equal(artworkGeometry(frame,{width:0,height:0},p.header,'header'),null);
});

test('avatar fills the square at all drag limits and clamps zoom',()=>{
 const square={width:200,height:200};
 for(const image of [portrait,{width:1200,height:600}]){
  for(const x of [-10,10])for(const y of [-10,10])for(const zoom of [.1,20]){
   const g=avatarGeometry(square,image,{x,y,zoom});
   assert.equal(g.zoom,zoom<1?1:4);
   assert.ok(g.left<=0&&g.top<=0&&g.left+g.width>=200&&g.top+g.height>=200);
  }
 }
 assert.equal(avatarGeometry(square,{width:0,height:0},{x:.5,y:.5,zoom:1}),null);
});
test('avatar crop scales proportionally from preview to output',()=>{
 const p={x:.4,y:.8,zoom:1.75};
 const preview=avatarGeometry({width:200,height:200},portrait,p);
 const output=avatarGeometry({width:600,height:600},portrait,p);
 for(const key of ['width','height','left','top'])assert.ok(Math.abs(output[key]-preview[key]*3)<1e-8);
});

test('header resize is bounded and persists independently from zoom',()=>{
 assert.equal(artworkPreferences().headerHeight,164);
 assert.equal(artworkPreferences({headerHeight:900}).headerHeight,320);
 assert.equal(artworkPreferences({headerHeight:1}).headerHeight,112);
 assert.equal(artworkPreferences({headerHeight:185,header:{zoom:2}}).headerHeight,185);
});

test('a failed artwork download or decode permits retrying the same image',async()=>{
 let downloads=0,decodes=0,ready=0;
 const errors=[];
 const img={
  removeAttribute(name){delete this[name];},
  async decode(){if(++decodes===1)throw Error('decode failed');}
 };
 const image=new ArtworkImage(img,async()=>{
  if(++downloads===1)throw Error('download failed');
  return new Blob(['image']);
 },()=>ready++);
 const load=retry=>image.set('asset','sheet',error=>errors.push(error.message),undefined,retry);
 try{
  await load();
  assert.equal(image.failed,true);
  assert.equal(img.hidden,true);
  await load(true);
  assert.equal(image.failed,true);
  assert.equal(image.url,'');
  await load(true);
  await load();
  assert.equal(image.failed,false);
  assert.equal(img.hidden,false);
  assert.equal(downloads,3);
  assert.equal(ready,1);
  assert.deepEqual(errors,['download failed','decode failed']);
 }finally{image.clear();}
});
