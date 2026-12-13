import {test} from 'node:test';
import assert from 'node:assert/strict';
import {movementGuideModel,layoutMovementCards} from './movement-guide.js';
const a={x:100,y:160},b={x:350,y:160};
test('a single known crossing shows authoritative names, multiple crossings do not assign guesses',()=>{
 const status={allowed:true,reason:'',effects:['Горение'],metrics:['5 м','Остаток: 3 м'],previewPlan:{markers:[{t:.4,kind:'wall'}]}};
 let model=movementGuideModel(a,b,status);assert.deepEqual(model.hits[0].point,{x:200,y:160});assert.deepEqual(model.hits[0].lines,['Горение']);
 let cards=layoutMovementCards(model,600,400,a,12);assert.ok(cards.some(c=>c.lines.includes('Горение')));
 status.previewPlan.markers.push({t:.6,kind:'area'});model=movementGuideModel(a,b,status);assert.ok(model.hits.every(h=>!h.lines.length));assert.ok(model.destination.lines.includes('Горение'));
});
test('a private or unlocated source is shown in summary only; blocking and pending use distinct colours',()=>{
 const status={allowed:false,reason:'Расчёт пространственных эффектов',metrics:['5 м'],previewPlan:{needed:true}};
 assert.equal(movementGuideModel(a,b,status).tone,'warning');
 status.reason='Недостаточно перемещения';status.effects=['Пространственный эффект'];const blocked=movementGuideModel(a,b,status);
 assert.equal(blocked.destination.tone,'bad');assert.equal(blocked.hits.length,0);assert.ok(blocked.destination.lines.includes(status.reason));
});
test('crowded or offscreen crossing cards retain effect names and stay within the viewport',()=>{
 const model=movementGuideModel({x:-100,y:160},b,{allowed:true,reason:'',metrics:['5 м'],effects:['Яд'],previewPlan:{markers:[{t:.05,kind:'area'}]}});
 const cards=layoutMovementCards(model,400,240,a,16);assert.ok(cards.some(c=>c.lines.includes('Яд')));assert.ok(cards.every(c=>c.x>=0&&c.y>=0&&c.x+c.w<=400&&c.y+c.h<=240));
});
