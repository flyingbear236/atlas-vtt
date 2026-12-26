import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {TokenEmotes,drawAnimatedReaction,paintReactionPreviews,reactionDuration,reactionNames} from './token-emotes.js';
import {drawTokens} from './token-renderer.js';
import {reactionScore} from './emote-audio.js';

const hero={id:'a',floorId:'f',x:75,y:160,size:65,name:'Герой',transitionRevision:1};

test('all six emotes last exactly two seconds and follow the current token placement',()=>{
 const player=new TokenEmotes(),tokens={a:hero};
 assert.deepEqual(reactionNames,['Восхищение','Ужас','Фейспалм','Злорадство','Умер','Отвращение']);
 for(let id=1;id<=6;id++){
  assert.equal(reactionDuration(id),2000);
  assert.ok(player.start(hero,id,100));
  assert.equal(player.advance(tokens,'f',2099.9).get('a').id,id);
  assert.equal(player.advance(tokens,'f',2100),null);
 }
 for(const id of [0,7,1.5,'1'])assert.equal(player.start(hero,id,0),false);
 player.start(hero,4,0);
 assert.equal(player.advance({a:{...hero,transitionRevision:2}},'f',50),null);
});

test('local click replaces the current animation immediately and incoming events affect only their token',()=>{
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const other={...hero,id:'b'},tokens={a:hero,b:other},sent=[],player=new TokenEmotes();
 let now=0;
 const ctx={state:{scene:{id:'s'},tokens},emoteToken:()=>hero,currentFloorID:'f',tokenEmotes:player,dirty:false,
  performance:{now:()=>now},send:message=>sent.push(message),playEmoteSound(){}};
 runInNewContext(source.slice(source.indexOf('function sendEmote('),source.indexOf('function readImageMemorySetting(')),ctx);
 ctx.sendEmote(1);
 assert.equal(player.active.get('a').id,1);
 assert.deepEqual({...sent[0].mapEvent},{kind:'emote',id:'a',emote:1});
 const receive=(id,emote)=>ctx.handleEmote({type:'mapEvent',sceneId:'s',floorId:'f',event:{kind:'emote',id,emote}});
 receive('b',3);
 now=35;ctx.sendEmote(6);
 assert.equal(player.active.get('a').id,6);
 assert.equal(player.active.get('b').id,3);
 now=40;receive('b',2);
 assert.equal(player.advance(tokens,'f',2035).size,1);
 assert.equal(player.active.get('b').id,2);
 assert.equal(player.advance(tokens,'f',2040),null);
});

function drawing(){
 const stack=[],paths=new Set(),gradient={addColorStop(){}};
 const g={paths,globalAlpha:.65,images:0,save(){stack.push(this.globalAlpha);},restore(){this.globalAlpha=stack.pop();},
  fill(path){if(path)paths.add(path.d);},stroke(){},drawImage(){this.images++;},
  createLinearGradient:()=>gradient,createRadialGradient:()=>gradient,
  fillText(){assert.fail('unexpected caption');},strokeText(){assert.fail('unexpected caption');}};
 for(const method of ['beginPath','closePath','setTransform','scale','translate','rotate','moveTo','lineTo','ellipse','bezierCurveTo','fillRect','strokeRect']){
  g[method]=(...args)=>assert.ok(args.every(Number.isFinite),method);
 }
 return g;
}

test('the six picker faces use the same paths as their text-free token animations',t=>{
 globalThis.Path2D=class{constructor(d){this.d=d;}};
 globalThis.document={createElement(){const g=drawing();return {setAttribute(){},getContext:()=>g};}};
 t.after(()=>{delete globalThis.Path2D;delete globalThis.document;});
 const icons=[];
 paintReactionPreviews(reactionNames.map(()=>({append:canvas=>icons.push(canvas.getContext('2d').paths)})));
 assert.equal(new Set(icons.map(paths=>[...paths][0])).size,6);
 for(let id=1;id<=6;id++){
  const ctx=drawing();
  for(const elapsed of [0,120,240,340,540,950,1270,1650,1999]){
   drawAnimatedReaction(ctx,{id,elapsed},50,80,65,{w:76,d:64},{});
   assert.equal(ctx.globalAlpha,.65);
  }
  assert.equal(ctx.images,9);
  for(const path of icons[id-1])assert.ok(ctx.paths.has(path));
 }
 const ctx=drawing();
 const animating=drawTokens({ctx,camera:{x:0,y:0,scale:1},viewport:{w:240,h:250},dpr:1,tokens:{a:hero},
  index:{query:()=>[hero]},visuals:new Map(),moving:new Set(),queue:[],artwork:{begin(){},get:()=>({})},
  emotes:new Map([['a',{id:4,elapsed:700}]]),delta:16,floorId:'f',headingWedges:[]});
 assert.equal(animating,true);
 assert.equal(ctx.images,1);
});

test('optional effects end with the two-second animation',()=>{
 const context={createBuffer(count,length,rate){
  const channels=Array.from({length:count},()=>new Float32Array(length));
  return {duration:length/rate,getChannelData:i=>channels[i]};
 }};
 for(let i=0;i<6;i++){
  const buffer=reactionScore(context,i);
  assert.equal(buffer.duration,2);
  assert.ok(buffer.getChannelData(0).some(sample=>sample!==0));
 }
});
