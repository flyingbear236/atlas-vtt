import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionTargetPicker} from './ruleset-sheet.js';

function fixture(t,send=()=>true){
 const oldDocument=globalThis.document;
 const node=()=>({hidden:false,append(){},setAttribute(){}});
 globalThis.document={createElement:node,getElementById:node,addEventListener(){}};
 const errors=[],executions=[];
 const picker=new ActionTargetPicker(send,(...args)=>{executions.push(args);return true;},message=>errors.push(message));
 t.after(()=>{picker.close();globalThis.document=oldDocument;});
 return {picker,errors,executions};
}
const action={characterId:'beef',actionId:'gun.single'};
const response=(request,fields={})=>({type:'actionTargets',seq:request.seq,sceneId:request.sceneId,...fields});

test('server rejection closes target selection, clears queued click, and displays the reason',t=>{
 const {picker,errors,executions}=fixture(t);
 let changes=0;picker.onChange=()=>changes++;
 picker.open('dead',action,'Shot');const request=picker.request;
 picker.choose('cafe','token');assert.ok(picker.pendingCharacter);
 const message='платное действие доступно только в свой ход';
 assert.equal(picker.handle(response(request,{error:message,diagnosticReason:message})),true);
 assert.equal(picker.request,null);assert.equal(picker.ready,false);assert.equal(picker.banner.hidden,true);assert.equal(picker.pendingCharacter,'');assert.equal(picker.timer,null);assert.deepEqual(errors,[message]);assert.deepEqual(executions,[]);assert.ok(changes>0);
 assert.equal(picker.choose('cafe'),false);
 picker.handle(response(request,{targets:[{characterId:'cafe'}]}));assert.equal(picker.request,null);
});
test('a stale response cannot cancel a newer action and a valid response permits execution',t=>{
 const {picker,errors,executions}=fixture(t);
 picker.open('dead',action,'Shot');const old=picker.request;
 picker.open('dead',action,'Shot');const request=picker.request;
 picker.handle(response(old,{error:'old rejection'}));assert.equal(picker.request,request);assert.deepEqual(errors,[]);
 picker.handle(response(request,{spatial:true,targets:[{characterId:'cafe',tokenId:'target'}]}));
 assert.equal(picker.ready,true);assert.equal(picker.timer,null);
 picker.choose('cafe','target');assert.equal(picker.request,null);assert.deepEqual(executions,[['dead',{...action,target:{characterId:'cafe'},targetTokenId:'target'}]]);
});
test('failure to send closes the picker and reports the failure',t=>{
 const {picker,errors}=fixture(t,()=>false);
 assert.equal(picker.open('dead',action,'Shot'),false);assert.equal(picker.request,null);assert.equal(picker.timer,null);assert.match(errors[0],/Не удалось/);
});
test('unanswered request expires without executing an action; late reply is ignored',t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const {picker,errors,executions}=fixture(t);
 picker.open('dead',action,'Shot');const request=picker.request;
 t.mock.timers.tick(7999);assert.equal(picker.request,request);
 t.mock.timers.tick(1);assert.equal(picker.request,null);assert.match(errors[0],/Сервер не ответил/);
 picker.handle(response(request,{targets:[{characterId:'cafe'}]}));assert.deepEqual(executions,[]);
});
