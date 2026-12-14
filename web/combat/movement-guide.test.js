import {test} from 'node:test';
import assert from 'node:assert/strict';
import {guideModel,layoutMovementCards} from './movement-guide.js';
import {tagIconInfo} from '../rules/tag-icons.js';
const a={x:100,y:160},b={x:350,y:160};

test('coincident sources share a marker, keep distinct cards and never create an endpoint card',()=>{
 const hits=[
  {t:.4,source:'wall:1',name:'Стена',effects:[{text:'×2'}]},
  {t:.4,source:'area:1',name:'Туман',effects:[{text:'???',primaryTag:'effect.unknown'}]},
  {t:.6,source:'area:2',name:'Область',effects:[{text:'Вход',artworkAssetId:'asset',primaryTag:'effect.burning'}]}
 ];
 const model=guideModel(a,b,hits);
 assert.equal(model.markers.length,2);
 assert.deepEqual(model.markers[0].colors,['#b9c1c1','#c7a8e7']);
 assert.deepEqual(model.cards.map(c=>[c.source,c.point.x,c.effect.text]),[['wall:1',200,'×2'],['area:1',200,'???'],['area:2',250,'Вход']]);
 assert.equal(model.cards[2].tone,'#e2a36e');
 for(const card of model.cards)Object.assign(card,{w:120,h:46});
 const layout=layoutMovementCards(model,600,400,[{x:160,y:16,w:80,h:80}]);
 assert.equal(layout.length,3);
 for(const {card,x,y} of layout){
  assert.ok(x>=8&&x+card.w<=592&&y>=8&&y+card.h<=392);
  for(const other of layout)if(other.card!==card)assert.ok(Math.abs(other.x-x)>=card.w||Math.abs(other.y-y)>=card.h);
 }
 assert.deepEqual(guideModel(a,b,[]).cards,[]);
 assert.deepEqual(guideModel(a,b,[],{point:b,target:b,sources:[]}).cards,[]);
});
test('tags resolve deterministically without inferring mechanics or inspecting names',()=>{
 const tags=['item.gear','effect.heal'];
 assert.equal(tagIconInfo({tags}).tag,'item.gear');
 assert.equal(tagIconInfo({tags,primaryTag:'effect.heal'}).tint,'#a6d8ad');
 assert.equal(tagIconInfo({name:'Огонь',tags:['custom']}).tag,'effect.modifier');
});

test('dense and partially visible paths keep the blocking card in a bounded pool',()=>{
 const hits=Array.from({length:200},(_,i)=>({source:String(i),t:i/200,blocked:i===199,effects:[{text:'×2'}]}));
 const preview=guideModel(a,b,hits,null,{width:500,height:400,visible:p=>p.x>150});
 assert.equal(preview.cards.length,32);
 assert.ok(preview.markers.length<=129);
 assert.equal(preview.cards.at(-1).source,'199');
 assert.ok(preview.cards.every(c=>c.point.x>150));
 const offscreen=guideModel(a,b,hits,null,{width:90,height:300});
 assert.equal(offscreen.markers.length,0);assert.equal(offscreen.cards.length,0);
 assert.deepEqual(offscreen.stop,preview.stop);
});

test('movement refusal is attached to the middle of the route without creating an intersection',()=>{
 const a={x:20,y:80},b={x:180,y:80};
 const model=guideModel(a,b,[],null,{notice:{name:'Перемещение',text:'Обездвижен'}});
 assert.equal(model.markers.length,0);
 assert.equal(model.cards.length,1);
 assert.deepEqual(model.cards[0].point,{x:100,y:80});
 assert.equal(model.cards[0].effect.text,'Обездвижен');
});
