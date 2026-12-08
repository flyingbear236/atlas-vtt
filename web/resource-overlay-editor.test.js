import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {arrangeResourceOverlays,resourceOverlayLabel,resourceOverlaySample} from './resource-overlay-editor.js';
import {resourceOverlayPresentation,truncateOverlayText,tokenLabelLayout,resourceOverlayOffset,showsTokenEffects,tokenEffectBadgeAt} from './token-renderer.js';

const overlay=(id,position,slot=1)=>({statId:id,position,slot,enabled:true,showName:true,color:'#ef963d',mode:'text'});

test('token effect filters honor the projection and hover follows badge paint order',()=>{
 const temporary={effectIndicator:'temporary'},permanent={effectIndicator:'permanent'};
 assert.equal(showsTokenEffects(temporary,'temporary'),true);
 assert.equal(showsTokenEffects(permanent,'temporary'),false);
 assert.equal(showsTokenEffects(permanent,'all'),true);
 assert.equal(showsTokenEffects(temporary,'off'),false);
 assert.equal(showsTokenEffects({},'all'),false);
 const badge={tokenId:'under',left:0,top:0,right:200,bottom:18};
 assert.equal(tokenEffectBadgeAt([badge,{...badge,tokenId:'over',left:30}],40,5),'over');
 assert.equal(tokenEffectBadgeAt([badge,{...badge,tokenId:'over',left:30}],15,5),'under');
 assert.equal(tokenEffectBadgeAt([badge],15,19),'');
});

test('four indicators are assigned unique slots, preserving each side order',()=>{
 const input=[overlay('hp','bottom'),overlay('stamina','top'),overlay('mana','bottom'),overlay('luck','top')];
 const output=arrangeResourceOverlays(input);
 assert.deepEqual(output.map(({statId,position,slot})=>[statId,position,slot]),[['stamina','top',1],['luck','top',2],['hp','bottom',1],['mana','bottom',2]]);
 assert.deepEqual(input.map(i=>i.slot),[1,1,1,1]);
});

test('third indicator on a side is rejected, including when total is below four',()=>{
 assert.throws(()=>arrangeResourceOverlays([overlay('a','top'),overlay('b','top'),overlay('c','top')]),/не больше двух/);
});

test('boolean and string resources show current value rather than current/initial pairs',()=>{
 assert.equal(resourceOverlayLabel({type:'boolean'}, {current:{value:false},initial:{value:true}}),'Нет');
 assert.equal(resourceOverlayLabel({type:'string'}, {current:{value:'Защитная'},initial:{value:'Обычная'}}),'Защитная');
 assert.equal(resourceOverlayPresentation({type:'boolean',name:'Невидимость'}, {current:{value:false},initial:{value:true}},overlay('status','bottom')).text,'Невидимость: Нет');
 assert.equal(resourceOverlayPresentation({type:'string',name:'Стойка'}, {current:{type:'string',value:'Защитная'},initial:{type:'string',value:'Обычная'}},overlay('stance','bottom')).text,'Стойка: Защитная');
 assert.equal(resourceOverlaySample({type:'number'}).initial.value,20);
});

test('long text is clipped to the label maximum and remains readable',()=>{
 const fakeContext={measureText:text=>({width:[...text].length*9})};
 const cropped=truncateOverlayText(fakeContext,'Защитная сверхъестественная стойка с очень длинным описанием',172);
 assert.ok(cropped.endsWith('…'));
 assert.ok(fakeContext.measureText(cropped).width<=172);
 assert.equal(truncateOverlayText(fakeContext,'Коротко',172),'Коротко');
});


test('token names and resource overlays reserve disjoint compact rows even with selection rings',()=>{
 for(const diameter of [12,80,240])for(const ring of [0,7,11])for(const showName of [true,false]){
  const layout=tokenLabelLayout(diameter,ring,showName),near=resourceOverlayOffset(layout,'bottom',1),far=resourceOverlayOffset(layout,'bottom',2);
  const nameBottom=layout.nameTop+(showName?18:0);
  assert.ok(near-14>=nameBottom+2); // 10px label centered nine pixels above its bar
  assert.ok(far-14>near+4.5); // second label clears first bar outline
  const compact=resourceOverlayOffset(layout,'bottom',1,true);
  assert.ok(compact-4.5>nameBottom);
  assert.ok(compact-nameBottom<12);
  const top=resourceOverlayOffset(layout,'top',1),outer=resourceOverlayOffset(layout,'top',2);
  assert.ok(top+4.5<-(diameter/2+ring));
  assert.ok(outer+4.5<top-14);
 }
});
