import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {SceneTreeRuntime} from './scene-tree.js';

function fixture(){
 const commands=[],runtime=Object.create(SceneTreeRuntime.prototype);
 Object.assign(runtime,{state:{floors:{lower:{id:'lower',order:0},upper:{id:'upper',order:1}},layers:{pictures:{id:'pictures',floorId:'lower',kind:'visual',order:0},tokens:{id:'tokens',floorId:'lower',kind:'tokens',order:1},upperTokens:{id:'upperTokens',floorId:'upper',kind:'tokens',order:1},upperPictures:{id:'upperPictures',floorId:'upper',kind:'visual',order:0}}},queue:(...args)=>commands.push(args),cancelDrag(){}});
 return {runtime,commands};
}
test('visual layer crosses floors at specified slot, character layer stays bound',()=>{
 const {runtime,commands}=fixture();
 runtime.reorderLayerAt('pictures','upper',1);
 runtime.reorderLayerAt('tokens','upper',1);
 assert.deepEqual(commands,[['layerUpdate',{layer:{id:'pictures'},layerProperties:{floorId:'upper',slot:1}}]]);
 runtime.reorderLayerAt('tokens','lower',2);
 assert.deepEqual(commands[1],['layerUpdate',{layer:{id:'tokens'},layerProperties:{floorId:'lower',slot:1}}]);
});
test('floor order and individual token moves use separate commands',()=>{
 const {runtime,commands}=fixture();
 runtime.shiftFloor(runtime.state.floors.lower,1);
 runtime.drag={kind:'token',id:'character',started:true};runtime.dragTarget={kind:'floor',id:'upper'};runtime.endDrag();
 assert.deepEqual(commands,[['floorUpdate',{floor:{id:'lower'},floorProperties:{swapWith:'upper'}}],['properties',{token:{id:'character'},properties:{floorId:'upper'}}]]);
});
