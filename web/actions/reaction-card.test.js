import {test} from 'node:test';
import assert from 'node:assert/strict';
import {reactionCardModel,renderReactionCard,sectorPath} from './reaction-card.js';
const rule={trigger:'appearance',radius:40,min_radius:10,angle:90,auto:true};
const statDefinitions={time:{name:'Время действий (с)'},mana:{name:'Мана'}};
const price=(amount,statId='time',available=true)=>({costKnown:true,available,costs:[{statId,amount:String(amount)}]});
const make=(radius,modifier,prep,die='1d100',damage=30)=>({radius,preparation:price(prep),modes:[{id:'standard',applicable:true,combat:price('7/2')}],result:{named:[{label:'Проверка',parts:[{label:die},{label:'Бонус',value:String(modifier)}]},{label:'Урон',parts:[{label:'Число',value:String(damage)}]}],itemSpends:[{name:'Патроны',amount:'1'}]}});
const quotes=[make(10,17,1),make(25,7,2),make(40,-3,3)];
const model=(overrides={})=>reactionCardModel({rule,quotes,statDefinitions,...overrides});
test('a failed requirement blocks preparation without printing a reason in the card',()=>{
 const blocked={...quotes[0],modes:[{id:'standard',applicable:true,requirement:'Магазин пуст'}]};
 const card=model({quotes:[blocked]});
 assert.equal(card.unavailable,true);
 assert.equal(card.execution,'—');
 assert.equal(card.preparationShort,false);
 assert.equal(model({quotes:[blocked,quotes[1]]}).unavailable,false);
 const hidden={...quotes[1],modes:[{id:'standard',applicable:false}]};
 const partial=model({quotes:[blocked,hidden]});
 assert.equal(partial.unavailable,true);
 assert.equal(partial.execution,'—');
});

test('range uses all samples, not endpoints; exact choice selects the same server values',()=>{
 const m=model({quotes:[quotes[0],make(25,27,4),quotes[2]]});
 assert.equal(m.geometry,'10–40 м · 90°');assert.equal(m.metrics[0].text,'d100 (−3…+27)');assert.equal(m.preparation,'1–4 с');assert.equal(m.execution,'−3,5 с · Патроны −1');assert.equal(m.metrics[1].text,'30');
 const selected=model({radius:25});assert.equal(selected.geometry,'25 м · 90°');assert.equal(selected.metrics[0].text,'d100 + 7');assert.equal(selected.preparation,'−2 с');assert.match(selected.detail,/Автоматическое/);
});
test('different dice structures and fractions remain honest',()=>{
 const qs=[make(10,5,1,'2d20'),make(25,'1/2',2,'1d20'),make(40,-2,3,'1d20')];
 assert.equal(model({quotes:qs}).metrics[0].text,'Переменная проверка');
 assert.equal(model({quotes:qs,radius:25}).metrics[0].text,'d20 + 0,5');
});
test('unknown target, complex values and missing samples are not guessed',()=>{
 const q=make(25,7,2);q.result.named[0].notes=['Есть значения, зависящие от выбранной цели'];q.result.named[1].notes=['Сложная часть формулы рассчитывается при выполнении'];
 const m=model({quotes:[q],radius:25});assert.equal(m.metrics[0].text,'Зависит от цели');assert.equal(m.metrics[1].text,'Особая проверка');
 const unknown=model({radius:22});assert.equal(unknown.geometry,'22 м · 90°');assert.equal(unknown.metrics.length,0);assert.equal(unknown.preparation,'Уточняется');
 assert.equal(model({quotes:[],preview:q.result}).metrics.length,0);
});
test('fixed spatial and non-spatial reactions use one quote and keep own affordability',()=>{
 const fixed=model({rule:{trigger:'enter',radius:20,angle:90},quotes:[make(20,17,1)]});assert.equal(fixed.geometry,'20 м · 90°');assert.equal(fixed.variable,false);assert.equal(fixed.preparation,'−1 с');
 const q={radius:0,preparation:price('3/2','time',false),execution:price('3/2'),result:{}};
 const defend=model({rule:{trigger:'defend',auto:true,visibility:false},quotes:[q]});assert.equal(defend.spatial,false);assert.equal(defend.geometry,'Ответ на действие');assert.equal(defend.unavailable,true);assert.match(defend.detail,/Видимость не требуется/);
});
test('alternative resources are not rendered as a simultaneous charge',()=>{
 const q=make(40,0,3);q.preparation=price(4,'mana');
 assert.equal(model({quotes:[quotes[0],q]}).preparation,'Разные ресурсы');assert.match(model({quotes:[quotes[0],q]}).preparationDetail,/Мана −4/);
});
test('preparation card explains whether a position ends the turn',()=>{
 assert.equal(model().positionRule,'Снимается при отходе');
 assert.equal(model({rule:{...rule,end_turn:true}}).positionRule,'Сразу завершает ход');
 assert.equal(model({rule:{trigger:'defend'}}).positionRule,'Без сектора');
});
test('render creates actual SVG shapes for a sector, circle and defensive trigger',()=>{
 const document={};
 function node(tag){return {tag,ownerDocument:document,children:[],attributes:{},classList:{add(){}},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;},setAttribute(k,v){this.attributes[k]=v;}};}
 document.createElement=node;document.createElementNS=(_ns,tag)=>node(tag);
 const root=node('div');
 renderReactionCard(root,{rule,quotes,statDefinitions,radius:25});
 const svg=root.children[0].children[0].children[0];assert.equal(svg.tag,'svg');assert.ok(svg.children.some(n=>n.tag==='path'&&n.attributes.class==='reaction-sector-fill'));
 assert.match(sectorPath(270,20),/A 20 20 0 1 1/);
 renderReactionCard(root,{rule:{trigger:'enter',radius:1.5,angle:360},quotes:[make(1.5,10,1)],statDefinitions});assert.ok(root.children[0].children[0].children[0].children.some(n=>n.tag==='circle'&&n.attributes.class==='reaction-sector-fill'));
 renderReactionCard(root,{rule:{trigger:'defend'},quotes:[],statDefinitions});assert.equal(root.children[0].children[0].children[0].children[0].attributes.class,'reaction-shield');
});
