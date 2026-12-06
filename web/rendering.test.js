import {test} from 'node:test';
import assert from 'node:assert/strict';
import {decodedSize,fitPlansToBudget} from './rendering.js';

test('scene bitmap reaches full native detail at high zoom without enlarging tiles or tokens',()=>{
 const native={width:1774,height:887};
 assert.deepEqual(decodedSize(native.width,native.height,1774*3.71,512),native);
 assert.deepEqual(decodedSize(native.width,native.height,1774,1536),native);
 assert.deepEqual(decodedSize(native.width,native.height,1774*.2),{width:384,height:192});
 assert.deepEqual(decodedSize(512,256,512*3.71),{width:512,height:256});
 assert.deepEqual(decodedSize(8192,128,10000),{width:8192,height:128});
});

test('large bitmap detail still degrades to the shared memory budget under load',()=>{
 const native={width:1774,height:887},budget=56*1048576;
 const many=Array.from({length:32},()=>({plan:{...decodedSize(native.width,native.height,6581),native}}));
 assert.ok(fitPlansToBudget(many,budget)<=budget);
 assert.ok(many.some(({plan})=>plan.width<native.width));
 assert.ok(many.every(({plan})=>plan.width<=native.width&&plan.height<=native.height&&plan.width>0&&plan.height>0));
});
