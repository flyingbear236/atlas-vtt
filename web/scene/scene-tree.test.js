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

test('a locked row allows context actions and reordering but cannot select the asset',t=>{
 const {runtime,commands}=fixture();
 const documentBefore=globalThis.document;
 t.after(()=>{if(documentBefore)globalThis.document=documentBefore;else delete globalThis.document;});
 globalThis.document={createElement(){return {classList:{add(){}},dataset:{},children:[],
  setAttribute(key,value){this[key]=value;},append(...nodes){this.children.push(...nodes);}};}};
 const el={id:'img',floorId:'lower',layerId:'pictures',name:'Map',visible:true,locked:true};
 let selection,menu;
 Object.assign(runtime,{elementRows:new Map(),selectElement:id=>selection=id,setFloor(){},menu:items=>menu=items()});
 runtime.state.elements={img:el};
 runtime.state.layers.pictures.locked=true;
 const locked=runtime.elementNode(el,null);
 locked.onclick();assert.equal(selection,undefined);
 locked.oncontextmenu({preventDefault(){}});
 menu.find(row=>row?.[0]==='Разблокировать изображение')[1]();
 assert.equal(commands.at(-1)[1].elementProperties.locked,false);
 locked.onpointerdown({button:0,target:{closest:()=>false},preventDefault(){},clientX:5,clientY:8});
 assert.equal(runtime.drag.id,el.id);
 const closed=locked.children.find(b=>b['aria-pressed']==='true');
 assert.ok(closed);
 el.locked=false;
 const unlocked=runtime.elementNode(el,null);
 unlocked.onclick();assert.equal(selection,'img');
 const open=unlocked.children.find(b=>b['aria-pressed']==='false');
 assert.notEqual(open.innerHTML,closed.innerHTML);
 open.onclick({stopPropagation(){}});
 assert.equal(commands.at(-1)[1].elementProperties.locked,true);
});
