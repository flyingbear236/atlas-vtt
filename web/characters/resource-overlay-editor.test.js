import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {ResourceOverlayEditor,arrangeResourceOverlays,resourceOverlayLabel,resourceOverlaySample} from './resource-overlay-editor.js';
import {drawTokens,resourceOverlayPresentation,truncateOverlayText,tokenLabelLayout,resourceOverlayOffset,showsTokenEffects,tokenEffectBadgeAt} from '../tokens/token-renderer.js';

const overlay=(id,position,slot=1)=>({statId:id,position,slot,enabled:true,showName:true,color:'#ef963d',mode:'text'});

test('token effect filters honor the projection and hover follows badge paint order',()=>{
 const temporary={effectNames:{temporary:['Горение']}},permanent={effectNames:{permanent:['Слепота']}};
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

test('the token badge draws effect icons, filters names and retains its hover hitbox',t=>{
 const oldPath=globalThis.Path2D;
 globalThis.Path2D=class{
  segments=0;
  addPath(){this.segments++;}
  moveTo(){}
  arc(){this.segments++;}
  roundRect(){this.segments++;}
 };
 t.after(()=>{if(oldPath)globalThis.Path2D=oldPath;else delete globalThis.Path2D;});
 const token={id:'token',characterInstanceId:'character',floorId:'floor',name:'Токен',x:130,y:180,size:20};
 const characterDisplays={character:{effectNames:{
  temporary:['Горение','Длинное название эффекта '.repeat(5)],
  permanent:['Слепота','Стойкость','Защита','Скорость'],
  tags:{'Горение':'effect.burning','Слепота':'effect.blind'},
 }}};
 const draw=(effectMode,y=token.y)=>{
  const lines=[],icons=[],effectBadges=[];
  const ctx={
   save(){},restore(){},setTransform(){},drawImage(){},fillRect(){},translate(){},scale(){},
   stroke(path){assert.ok(path.segments);icons.push(this.strokeStyle);},
   measureText:text=>({width:text.length*8}),
   fillText:text=>lines.push(text),
  };
  drawTokens({
   ctx,camera:{x:0,y:0,scale:1},viewport:{w:400,h:400},dpr:1,tokens:{token},
   index:{query:()=>[{...token,y}]},visuals:new Map(),moving:new Set(),queue:[],
   artwork:{begin(){},get:()=>({})},delta:0,floorId:'floor',characterDisplays,effectMode,effectBadges,
  });
  return {lines,icons,effectBadges};
 };
 const temporary=draw('temporary');
 assert.equal(temporary.lines.length,2);
 assert.equal(temporary.lines[0],'Горение');
 assert.deepEqual(temporary.icons,['#e2a36e','#b9c1c1']);
 assert.ok(temporary.lines[1].endsWith('…'));
 const all=draw('all');
 assert.deepEqual(all.lines,[...temporary.lines,'Слепота','Стойкость','Защита','Скорость']);
 assert.deepEqual(draw('all',100).lines,[...temporary.lines,'Слепота','+3']);
 const [badge]=all.effectBadges;
 assert.equal(tokenEffectBadgeAt(all.effectBadges,token.x,badge.top+1),token.id);
 assert.equal(tokenEffectBadgeAt(all.effectBadges,token.x,badge.bottom-1),token.id);
 assert.equal(tokenEffectBadgeAt(all.effectBadges,token.x,badge.top-1),'');
 assert.deepEqual(draw('off'),{lines:[],icons:[],effectBadges:[]});
});

test('indicator edits queue immediately, preserving selection and newer edits across echoes and reopen',()=>{
 const queue=[],defs={hp:{type:'number'},mp:{type:'integer'}};
 const editor=new ResourceOverlayEditor({classList:{add(){}}},{save:items=>queue.push(items),pending:()=>queue.at(-1)});
 editor.render=()=>{};
 editor.open([overlay('hp','top')],defs);
 editor.add('mp');editor.update('mp',{color:'#6499DF'});editor.update('mp',{color:'#6499DF'});
 assert.equal(queue.length,2);
 const first=queue.shift();
 assert.notEqual(first[1].color,queue[0][1].color);
 editor.onRemote(first,defs);editor.onSaved(null,first);editor.open(first,defs);
 assert.equal(editor.selected,'mp');assert.equal(editor.items[1].color,'#6499DF');
 queue.shift();editor.onSaved('ошибка',first);
 assert.deepEqual(editor.items,first);assert.match(editor.message,/ошибка/);
 editor.save=()=>false;editor.update('hp',{position:'bottom'});assert.deepEqual(editor.items,first);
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


test('controlled observer is painted once above fog using its ordinary artwork and label',()=>{
 const token={id:'observer',floorId:'floor',name:'Observer',x:100,y:100,size:20};
 const other={...token,id:'other',name:'Other',x:150};
 const baseDraws=[],overlayDraws=[],makeCtx=arr=>({save(){},restore(){},setTransform(){},drawImage(...args){arr.push(args);},beginPath(){},arc(){},stroke(){}});
 let foreground;
 const visuals=new Map();
 drawTokens({ctx:makeCtx(baseDraws),camera:{x:0,y:0,scale:1},viewport:{w:400,h:400},dpr:1,tokens:{observer:token,other},index:{query:()=>[token,other]},visuals,moving:new Set(),queue:[],artwork:{begin(){},get:key=>key},selected:'observer',delta:0,floorId:'floor',foregroundTokenId:'observer',deferForeground:(t,at,bounds,paint)=>{
  assert.equal(t.id,'observer');assert.equal(at.x,100);assert.equal(at.y,100);foreground={bounds:bounds(),paint};return true;
 }});
 assert.equal(baseDraws.length,1);assert.ok(baseDraws[0][0].includes('O'));
 assert.ok(foreground.bounds.width>token.size);assert.equal(overlayDraws.length,0);
 foreground.paint(makeCtx(overlayDraws));
 assert.equal(overlayDraws.length,2);assert.match(overlayDraws[1][0],/^label:[^:]+:Observer$/);
 assert.equal(baseDraws.length,1);
});

test('on-screen active turn and selection use distinct indicators',()=>{
 const token={id:'a',floorId:'floor',name:'A',x:100,y:100,size:20};
 for(const turnIndicator of ['highlight','arrow','none']){
  const colors=[];
  const ctx={save(){},restore(){},setTransform(){},drawImage(){},beginPath(){},arc(){},moveTo(){},lineTo(){},closePath(){},
   stroke(){colors.push(this.strokeStyle);},fill(){colors.push(this.fillStyle);}};
  drawTokens({ctx,camera:{x:0,y:0,scale:1},viewport:{w:400,h:400},dpr:1,tokens:{a:token},index:{query:()=>[token]},
   visuals:new Map(),moving:new Set(),queue:[],artwork:{begin(){},get:key=>key},selected:'a',delta:0,floorId:'floor',
   initiative:{inCombat:true,active:'a',entries:[{tokenId:'a'}],turnIndicator}});
  assert.equal(colors.at(-1),'#f6a14e');
  assert.equal(colors.includes('#6fdbff'),turnIndicator!=='none');
  assert.equal(colors.includes('#13222b'),turnIndicator==='arrow');
 }
});
