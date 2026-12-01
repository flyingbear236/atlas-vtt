import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {DiceAnimator,normalizeDiceCount,normalizeDiceGroups,cycleDiceSides,diceNotation,numericRollFormula} from './dice.js';
import {DiceRendererAdapter} from './dice-renderer.js';

test('manual selector retains supported sides and count boundaries',()=>{
  assert.deepEqual([4,6,8,10,12,20].map(side=>cycleDiceSides(side)),[6,8,10,12,20,4]);
  assert.equal(normalizeDiceCount(100),100);
  assert.equal(normalizeDiceCount(101),null);
  assert.equal(normalizeDiceCount(0),null);
  assert.equal(normalizeDiceCount(2.5),null);
});

test('compound dice expressions are normalized and bounded',()=>{
  assert.deepEqual(normalizeDiceGroups('1d10 + 2d20'),[{count:1,sides:10},{count:2,sides:20}]);
  assert.equal(normalizeDiceGroups('1d7 + 2d20'),null);
  assert.equal(normalizeDiceGroups('60d10 + 41d20'),null);
  assert.equal(diceNotation({groups:[{count:1,sides:10},{count:2,sides:20}]}),'1d10 + 2d20');
});

test('a single renderer is prewarmed and reused for server outcomes',async()=>{
  let initialized=0,rendered=0,cleaned=0;const completed=[];
  const animator=new DiceAnimator({createRenderer:()=>({init:async()=>{initialized++},renderPredetermined:async()=>{rendered++},cleanup:async()=>{cleaned++}}),onFinished:event=>completed.push(event.id)});
  animator.setContext('scene','user');
  await Promise.all([animator.warmup(),animator.warmup()]);
  assert.equal(initialized,1);
  animator.enqueue({id:'roll-1',sceneId:'scene',userId:'user',count:1});
  // Allow queued microtasks to drain before verifying.
  for(let i=0;i<8&&completed.length<1;i++)await new Promise(resolve=>setImmediate(resolve));
  assert.equal(rendered,1);assert.deepEqual(completed,['roll-1']);
  await animator.cancel();assert.equal(cleaned,1);
});

test('off policy avoids renderer warmup',async()=>{
  let created=0;const animator=new DiceAnimator({createRenderer:()=>{created++;return {init:async()=>{},cleanup:async()=>{}}}});
  animator.setPolicy('off');animator.setContext('scene','user');await animator.warmup();
  assert.equal(created,0);
});

test('a roll renders while audio is pending, and disposing the renderer cancels its sound load',async()=>{
  class Element {
    style={};
    setAttribute(){}
    append(){}
    remove(){}
  }
  const sounds=[];
  class Audio {
    constructor(){sounds.push(this);}
    removeAttribute(){delete this.src;}
    load(){}
  }
  const boxes=[];
  class DiceBox {
    constructor(selector,options){this.sounds=options.sounds;boxes.push(this);}
    async initialize(){assert.equal(this.sounds,false);this.initialized=true;}
    loadSounds(){this.soundReady=this.loadAudio('/dice-assets/sound.mp3');return this.soundReady;}
    async roll(notation){
      assert.equal(notation,'1d20@12');
      assert.equal(adapter.overlay.style.visibility,'visible');
      return {sets:[{rolls:[{id:0,value:12}]}]};
    }
  }
  const adapter=new DiceRendererAdapter({
    host:new Element(),
    moduleLoader:async()=>({default:DiceBox}),
    windowObject:{Audio,addEventListener(){}},
    documentObject:{createElement:()=>new Element()},
  });
  await adapter.init();
  assert.equal(adapter.overlay.hidden,undefined);
  assert.equal(adapter.overlay.style.visibility,'hidden');
  const first=boxes[0];
  assert.equal(first.sounds,false);
  assert.equal(sounds[0].src,'/dice-assets/sound.mp3');
  const result=await adapter.renderPredetermined({count:1,sides:20,results:[12]});
  assert.deepEqual(result.values,[12]);
  assert.equal(adapter.overlay.style.visibility,'hidden');

  sounds[0].oncanplaythrough();
  await first.soundReady;
  assert.equal(first.sounds,true);
  await adapter.cleanup();
  await adapter.init();
  const second=boxes[1];
  await adapter.cleanup();
  await second.soundReady;
  assert.equal(sounds[1].src,undefined);
  assert.equal(sounds[1].oncanplaythrough,null);
  assert.equal(second.sounds,false);
});

// Builder state and formula parser share a grammar; no DOM simulation needed.
test('manual formulas keep modifiers and synchronize counts',async()=>{
  const {parseDiceFormula,changeDiceCount}=await import('./dice.js');
  assert.deepEqual(parseDiceFormula('d20'),{groups:[{count:1,sides:20}],modifier:0});
  assert.deepEqual(parseDiceFormula('2d20 + 1d8 - 3'),{groups:[{count:2,sides:20},{count:1,sides:8}],modifier:-3});
  const changed=changeDiceCount(parseDiceFormula('2d20 + 5'),6,1);
  assert.equal(changed.expression,'2d20 + 1d6 + 5');
  const removed=changeDiceCount(parseDiceFormula('2d20 + 2d6'),20,-1);
  assert.equal(changeDiceCount(parseDiceFormula(removed.expression),20,-1).expression,'2d6');
  const duplicate=changeDiceCount(parseDiceFormula('1d8 + 2d8 + 3'),8,1);
  assert.equal(duplicate.groups.reduce((sum,group)=>sum+group.count,0),4);
});

test('ten-die changes keep the roll bounded and subtract across repeated terms',async()=>{
  const {parseDiceFormula,changeDiceCount}=await import('./dice.js');
  assert.equal(changeDiceCount(parseDiceFormula('2d20 - 3'),6,10).expression,'2d20 + 10d6 - 3');
  assert.equal(changeDiceCount(parseDiceFormula('5d8 + 2d6 + 7d8 + 3'),8,-10).expression,'2d6 + 2d8 + 3');
  assert.equal(changeDiceCount(parseDiceFormula('3d8 + 2d6'),8,-10).expression,'2d6');
  assert.equal(changeDiceCount(parseDiceFormula('3d8'),8,-10).expression,'');
  assert.equal(changeDiceCount(parseDiceFormula('97d20'),6,10).expression,'97d20 + 3d6');
  assert.equal(changeDiceCount(parseDiceFormula('100d20'),20,10),null);
  assert.equal(changeDiceCount(parseDiceFormula('2d20'),6,-10),null);
});

test('invalid and incomplete manual formulas are rejected without evaluation',async()=>{
  const {parseDiceFormula}=await import('./dice.js');
  for(const bad of ['', '2d20 +', '2d20 - 1d6', '3d7', '3d6 + foo', '101d6', '1d20 * 3', '2d20 + 1d6 + ', '3', '2d20 1d6']){
    assert.ok(parseDiceFormula(bad).error,`${bad} was accepted`);
  }
  assert.equal(parseDiceFormula('3d6 + 2').modifier,2);
  assert.equal(parseDiceFormula('100d20 + 0').groups[0].count,100);
});

test('action overlay uses named-free numeric roll components when they match the executed outcome',()=>{
 const event={actionExecution:true,groups:[{count:1,sides:20,results:[12]}],total:26};
 const preview={parts:[{label:'1d20',sign:'+'},{label:'Ловкость · бонус',value:'7',sign:'+'},{label:'Кольцо воды',value:'7',sign:'+'}]};
 assert.equal(numericRollFormula(event,preview),'d20 + 7 + 7');
 assert.equal(numericRollFormula({...event,total:27},preview),'d20 + 15');
 assert.equal(numericRollFormula(event,{...preview,notes:['Цель не выбрана']}),'d20 + 14');
 assert.equal(numericRollFormula({groups:[{count:1,sides:20,results:[12]}],total:15,modifier:3}),'d20 + 3');
});

test('fixed action results never create an imaginary dice group or NaN formula',()=>{
 const event={actionExecution:true,groups:[],total:15};
 assert.equal(diceNotation(event),'');
 assert.equal(numericRollFormula(event),'15');
 assert.equal(numericRollFormula(event,{parts:[
  {label:'Число',value:'12',sign:'+'},
  {label:'Мастерство',value:'3',sign:'+'}
 ]}),'12 + 3');
 assert.equal(numericRollFormula(event,{parts:[{label:'Число',value:'12',sign:'+'}],notes:['Зависит от цели']}),'15');
 assert.equal(numericRollFormula({...event,rollTotalText:'15'}),'15');
});

test('manual dice events keep their original notation',()=>{
 assert.equal(diceNotation({count:1,sides:20,results:[11]}),'1d20');
 assert.equal(numericRollFormula({count:1,sides:20,results:[11],total:14,modifier:3}),'d20 + 3');
});
