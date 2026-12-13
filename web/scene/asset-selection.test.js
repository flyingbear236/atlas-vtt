import {test} from 'node:test';
import assert from 'node:assert/strict';
import {hitElement} from './scene-content.js';
import {assetsInArea,assetShortcut,updateAssetArea,finishAssetArea,groupBounds,transformGroup} from './asset-selection.js';
import {Outbox} from '../session/reliability.js';
import {ObjectPresentation} from './scene-objects.js';
const asset=(id,x,y,extra={})=>({id,floorId:'f',layerId:'l',visible:true,opacity:1,transform:{x,y,width:10,height:10,rotation:0},...extra});
test('area selection intersects rotated assets and excludes locked and other-floor assets',()=>{
 const a=asset('a',0,0),b=asset('b',20,0,{transform:{x:20,y:0,width:10,height:10,rotation:45}}),c=asset('c',0,0,{locked:true}),d=asset('d',0,0,{floorId:'other'}),e=asset('e',0,0,{layerId:'locked'});
 const state={elements:{a,b,c,d,e},layers:{l:{visible:true,opacity:1},locked:{visible:true,opacity:1,locked:true}}};
 assert.deepEqual(assetsInArea(state,'f',{x:31,y:9},{x:0,y:0}),['a','b']);
});
test('rotation is rigid around one group center, preserving dimensions and separation',()=>{
 const group=[asset('a',0,0),asset('b',20,0)],pivot=groupBounds(group);
 const rotated=transformGroup(group,pivot,0,0,90);
 assert.deepEqual(rotated.map(e=>[Math.round(e.transform.x),Math.round(e.transform.y),e.transform.rotation]),[[10,-10,90],[10,10,90]]);
 assert.deepEqual(transformGroup(group,pivot,5,-3).map(e=>[e.transform.x,e.transform.y]),[[5,-3],[25,-3]]);
 assert.equal(group[0].transform.x,0);
});
test('a group queues once locally, preserves wire sequence, and rolls back if storage fails',()=>{
 let saved=JSON.stringify({client:'tab',seq:0,queue:[]}),writes=0,fail=false;const sent=[];
 const box=new Outbox({getItem:()=>saved,setItem:(_,v)=>{if(fail)throw Error('quota');writes++;saved=v;}},'key',c=>{sent.push(c);return true;},()=>{},()=>{});
 box.enqueueMany([{type:'elementTransform',element:{id:'a'}},{type:'elementTransform',element:{id:'b'}}]);assert.equal(writes,1);assert.deepEqual(box.data.queue.map(c=>c.seq),[1,2]);assert.equal(sent.length,1);
 fail=true;assert.throws(()=>box.enqueueMany([{type:'elementDelete'},{type:'elementDelete'}]),/quota/);assert.equal(box.data.seq,2);assert.equal(box.data.queue.length,2);
});
test('leaving a hovered object immediately hides the artwork and rejects stale replies',()=>{
 const view=Object.create(ObjectPresentation.prototype);let cleared=0;Object.assign(view,{tooltip:{hidden:false,replaceChildren(){}},hoverMedia:{clear(){cleared++;}},context:()=> 'scene',currentID:'a',currentScene:'scene',hovered:'a',alt:true,seq:4,openTimer:null});
 view.pointer(null,10,10,true);assert.equal(view.tooltip.hidden,true);assert.equal(cleared,1);assert.equal(view.seq,5);
 assert.equal(view.handle({type:'objectHover',sceneId:'scene',seq:4,id:'a',text:'late'}),true);assert.equal(view.tooltip.hidden,true);
});

test('copy and paste use physical keys in both Russian and English layouts',()=>{
 for(const [key,code,action] of [['с','KeyC','copy'],['c','KeyC','copy'],['м','KeyV','paste'],['v','KeyV','paste']])assert.equal(assetShortcut({key,code,ctrlKey:true}),action);
 assert.equal(assetShortcut({key:'c',code:'KeyC'}),'');assert.equal(assetShortcut({key:'с',code:'KeyC',ctrlKey:true,altKey:true}),'');
});
test('ctrl click toggles assets; release coordinates select an area even without pointermove',()=>{
 const a=asset('a',0,0),b=asset('b',20,0),state={elements:{a,b},layers:{l:{visible:true,opacity:1}}};
 const click={base:['a'],hit:'b',start:{x:25,y:5},current:{x:25,y:5},moved:false};updateAssetArea(click,{x:26,y:5},1);assert.deepEqual([...finishAssetArea(state,'f',click)],['a','b']);
 assert.deepEqual([...finishAssetArea(state,'f',{...click,base:['a','b']})],['a']);
 const box={base:[],start:{x:-2,y:-2},current:{x:-2,y:-2},moved:false};updateAssetArea(box,{x:32,y:12},1);assert.deepEqual([...finishAssetArea(state,'f',box)],['a','b']);
});

test('left click passes through locked images but right click still hits the top image',()=>{
 const below=asset('below',0,0,{locked:false,zOrder:1}),above=asset('above',0,0,{locked:true,zOrder:2});
 const state={elements:{below,above},layers:{l:{id:'l',kind:'visual',floorId:'f',opacity:1,visible:true,locked:true}}};
 assert.equal(hitElement(state,'f',3,3,null,true).id,'below');
 assert.equal(hitElement(state,'f',3,3,null,false).id,'above');
 assert.deepEqual(assetsInArea(state,'f',{x:0,y:0},{x:20,y:20}),['below']);
 state.layers.l.locked=false;
 below.locked=true;
 assert.equal(hitElement(state,'f',3,3,null,true),null);
 assert.equal(hitElement(state,'f',3,3,null,false).id,'above');
});
