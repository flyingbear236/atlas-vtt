import {test} from 'node:test';
import assert from 'node:assert/strict';
import {startConfirmedCombatMove,confirmedCombatPose} from './token-renderer.js';

test('confirmed combat animation uses the exact server segment and configured duration',()=>{
 const move=startConfirmedCombatMove({x:10,y:20},{x:70,y:50},1000,600);
 assert.deepEqual(confirmedCombatPose(move,900),{x:10,y:20,done:false});
 assert.deepEqual(confirmedCombatPose(move,1300),{x:40,y:35,done:false});
 assert.deepEqual(confirmedCombatPose(move,1600),{x:70,y:50,done:true});
 assert.deepEqual(confirmedCombatPose(move,5000),{x:70,y:50,done:true});
 const instant=startConfirmedCombatMove({x:0,y:0},{x:4,y:5},100,0);
 assert.deepEqual(confirmedCombatPose(instant,100),{x:4,y:5,done:true});
});
