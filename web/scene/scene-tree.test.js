import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {SceneTreeRuntime} from './scene-tree.js';

function fixture(){
 const commands=[],runtime=Object.create(SceneTreeRuntime.prototype);
 Object.assign(runtime,{state:{floors:{lower:{id:'lower',order:0},upper:{id:'upper',order:1}},layers:{pictures:{id:'pictures',floorId:'lower',kind:'visual',order:0},tokens:{id:'tokens',floorId:'lower',kind:'tokens',order:1},upperTokens:{id:'upperTokens',floorId:'upper',kind:'tokens',order:1},upperPictures:{id:'upperPictures',floorId:'upper',kind:'visual',order:0}}},queue:(...args)=>commands.push(args),cancelDrag(){}});
 return {runtime,commands};
}
test('dropping between consecutive images references a neighbour in a single edit',()=>{
 const {runtime,commands}=fixture();
 const target={id:'a',floorId:'upper',layerId:'upperPictures',zOrder:1};
 runtime.state.elements={pic:{id:'pic',layerId:'pictures',floorId:'lower'},a:target,b:{...target,id:'b',zOrder:0}};
 let floor;
 runtime.setFloor=id=>floor=id;
 runtime.dropElement('pic',target,true);
 assert.equal(floor,'upper');
 assert.deepEqual(commands,[['editorElements',{editorElements:[{operation:'elementInsert',id:'pic',floorId:'upper',layerId:'upperPictures',targetId:'a',after:true}]}]]);
});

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

test('floor and visual layer names toggle like their arrows, independently of rename and drag',t=>{
 setupTreeDocument(t);
 const {runtime}=fixture(),picked=[];
 Object.assign(runtime,{expandedFloors:new Set(),collapsedLayers:new Set(),expandedTokens:new Map(),
  floorSections:new Map(),openFloorVisibility:new Set(),setFloor(){},pickLayer:layer=>picked.push(layer.id),rebuild(){}});
 const floor=runtime.state.floors.upper;
 floor.name='Верх';
 const floorHead=()=>runtime.floorNode(floor,'upper',null).children[0];
 const title=head=>head.children.find(n=>n.className?.includes('tree-item-name'));
 const click={detail:1,stopPropagation(){}};
 title(floorHead()).onclick(click);assert.ok(runtime.expandedFloors.has('upper'));
 floorHead().children[0].onclick(click);assert.ok(!runtime.expandedFloors.has('upper'));
 const layer=runtime.state.layers.pictures;
 layer.name='Фон';
 const head=()=>runtime.layerNode(layer,null,0).children[0];
 const row=head();
 assert.ok(!row.children.some(n=>n.title?.includes('Перейти')));
 title(row).onclick(click);
 assert.deepEqual([...runtime.collapsedLayers],['pictures']);
 head().children[0].onclick(click);
 assert.equal(runtime.collapsedLayers.size,0);
 assert.deepEqual(picked,['pictures','pictures']);
 let renamed;
 runtime.rename=(_,name)=>renamed=name;
 title(row).onkeydown({key:'F2',preventDefault(){},stopPropagation(){}});
 assert.equal(renamed,'Фон');
 row.onpointerdown({button:0,target:title(row)});
 runtime.drag.started=true;
 title(row).onclick(click);
 assert.equal(runtime.collapsedLayers.size,0);
});

test('each character layer toggles independently without a navigation arrow',t=>{
 setupTreeDocument(t);
 const {runtime}=fixture(),opened=[];
 Object.assign(runtime,{expandedTokens:new Map(),openTokens:floor=>opened.push(floor),rebuild(){}});
 const node=id=>runtime.layerNode(runtime.state.layers[id],null,0);
 const click={detail:1,stopPropagation(){}};
 const title=id=>node(id).children[0].children.find(n=>n.className==='tree-item-name');
 assert.equal(node('tokens').children.length,1);
 title('upperTokens').onclick(click);
 assert.equal(node('upperTokens').children[1].className,'token-groups');
 assert.equal(node('tokens').children.length,1);
 runtime.expandedTokens.get('upperTokens').add('A/B');
 node('tokens').children[0].children[0].onclick(click);
 assert.equal(node('tokens').children.length,2);
 assert.deepEqual([...runtime.expandedTokens.get('upperTokens')],['A/B']);
 title('upperTokens').onclick(click);
 assert.equal(node('upperTokens').children.length,1);
 assert.equal(node('tokens').children.length,2);
 title('upperTokens').onclick(click);
 assert.equal(runtime.expandedTokens.get('upperTokens').size,0);
 assert.deepEqual(opened,[]);
 assert.ok(!node('upperTokens').children[0].children.some(b=>b.title?.includes('Перейти')));
});
test('revealing a visual layer expands only its floor and the requested layer',()=>{
 const {runtime}=fixture();
 let rebuilt=0,scrolled;
 Object.assign(runtime,{expandedFloors:new Set(),collapsedLayers:new Set(['pictures','upperPictures']),
  rebuild(){rebuilt++;},floorSections:new Map([['upper',{querySelectorAll:()=>[
   {dataset:{layerId:'upperPictures'},scrollIntoView(){scrolled='upperPictures';}}
  ]}]])});
 runtime.revealLayer(runtime.state.layers.upperPictures);
 assert.deepEqual([...runtime.expandedFloors],['upper']);
 assert.deepEqual([...runtime.collapsedLayers],['pictures']);
 assert.equal(rebuilt,1);assert.equal(scrolled,'upperPictures');
});

test('eye and lock keep independent hover states and fixed columns on images and visual layers',t=>{
 setupTreeDocument(t);
 const {runtime,commands}=fixture();
 Object.assign(runtime,{collapsedLayers:new Set(),elementRows:new Map()});
 const layer=runtime.state.layers.pictures;
 const image={id:'img',floorId:layer.floorId,layerId:layer.id,name:'Фон'};
 runtime.state.elements={img:image};
 for(const visible of [true,false])for(const locked of [true,false]){
  Object.assign(layer,{visible,locked});
  Object.assign(image,{visible,locked});
  for(const [row,subject,field] of [
   [runtime.layerNode(layer,null,0).children[0],'слой','layerProperties'],
   [runtime.elementNode(image,null),'изображение','elementProperties']
  ]){
   const [eye,lock,menu]=row.children.slice(-3);
   assert.equal(eye.title,(visible?'Скрыть ':'Показать ')+subject);
   assert.equal(lock.title,(locked?'Разблокировать ':'Заблокировать ')+subject);
   assert.equal(menu.title,'Действия');
   assert.equal(eye.dataset.hover==='true',visible);
   assert.equal(lock.dataset.hover==='true',!locked);
   assert.equal(menu.dataset.hover,undefined);
   let stopped=0;
   const click={stopPropagation(){stopped++;}};
   eye.onclick(click);assert.deepEqual(commands.pop()[1][field],{visible:!visible});
   lock.onclick(click);assert.deepEqual(commands.pop()[1][field],{locked:!locked});
   assert.equal(stopped,2);
  }
 }
});

test('a locked row allows context actions and reordering but cannot select the asset',t=>{
 const {runtime,commands}=fixture();
 const documentBefore=globalThis.document;
 t.after(()=>{if(documentBefore)globalThis.document=documentBefore;else delete globalThis.document;});
 globalThis.document={createElement(){return {classList:{add(){}},dataset:{},children:[],
  setAttribute(key,value){this[key]=value;},append(...nodes){this.children.push(...nodes);}};}};
 const el={id:'img',floorId:'lower',layerId:'pictures',name:'Map',visible:true,locked:true};
 let selection,menu,floor;
 Object.assign(runtime,{elementRows:new Map(),selectElement:id=>selection=id,setFloor:id=>floor=id,menu:items=>menu=items()});
 runtime.state.elements={img:el};
 runtime.state.layers.pictures.locked=true;
 const locked=runtime.elementNode(el,null);
 locked.onclick();assert.equal(selection,undefined);assert.equal(floor,undefined);
 locked.oncontextmenu({preventDefault(){}});
 assert.equal(menu[0][0],'Разблокировать');
 assert.equal(menu[1][0],'Свойства изображения');
 assert.equal(menu[1][2],true);
 menu[0][1]();
 assert.equal(commands.at(-1)[1].elementProperties.locked,false);
 locked.onpointerdown({button:0,target:{closest:()=>false},preventDefault(){},clientX:5,clientY:8});
 assert.equal(runtime.drag.id,el.id);
 const closed=locked.children.find(b=>b.title==='Разблокировать изображение');
 closed.onclick({stopPropagation(){}});
 assert.equal(commands.at(-1)[1].elementProperties.locked,false);
 el.locked=false;
 const unlocked=runtime.elementNode(el,null);
 unlocked.onclick();assert.equal(selection,'img');assert.equal(floor,'lower');
 unlocked.oncontextmenu({preventDefault(){}});
 assert.equal(menu[0][0],'Заблокировать');
 assert.equal(menu[1][2],false);
 assert.ok(!menu.some(row=>/Трансформация|Переименовать/.test(row?.[0])));
 assert.equal(unlocked.children.find(b=>b.title==='Заблокировать изображение').dataset.hover,'true');
 menu[0][1]();
 assert.equal(commands.at(-1)[1].elementProperties.locked,true);
});

function setupTreeDocument(t){
 const documentBefore=globalThis.document;
 t.after(()=>{if(documentBefore)globalThis.document=documentBefore;else delete globalThis.document;});
 globalThis.document={createTextNode:textContent=>({textContent}),createElement(tag){return {tag,classList:{add(){},toggle(){}},dataset:{},children:[],
  setAttribute(key,value){this[key]=value;},insertAdjacentHTML(){},append(...nodes){this.children.push(...nodes);},scrollIntoView(){this.scrolled=true;}};}};
}

test('blocked zones start enabled on a fully open floor and can be switched off and back on',t=>{
 setupTreeDocument(t);
 const {runtime,commands}=fixture();
 Object.assign(runtime,{boundaryKind:'movement',getWalkableTool:()=>'brush',boundaryHelp(){},
  areaEditor:{tool:'brush',paintOperation:erase=>erase?'add':'subtract'}});
 const floor={id:'lower',walkableMode:'exclude',walkableComponents:[],geometryRevision:0};
 const controls=()=>runtime.areasNode(floor).children.find(node=>node.dataset.area==='movement').children;
 const checkbox=rows=>rows.find(row=>row.children[1]?.textContent==='Учитывать непроходимые зоны').children[0];
 const rows=controls();
 assert.equal(rows.find(row=>row.className==='tree-walkable-status').textContent,'Проходимо всё');
 assert.equal(checkbox(rows).checked,true);
 checkbox(rows).onchange();
 assert.deepEqual(commands.pop(),['setWalkableMode',{floorId:'lower',expectedGeometryRevision:0,walkableMode:'unrestricted'}]);
 floor.walkableMode='unrestricted';floor.geometryRevision++;
 const off=checkbox(controls());
 assert.equal(off.checked,false);
 off.onchange();
 assert.deepEqual(commands.pop(),['setWalkableMode',{floorId:'lower',expectedGeometryRevision:1,walkableMode:'exclude'}]);
});

test('floor visibility expands below the header and stays open when the floor row is rebuilt',t=>{
 const {runtime,commands}=fixture();
 setupTreeDocument(t);
 Object.assign(runtime,{floorSections:new Map(),expandedFloors:new Set(),openFloorVisibility:new Set()});
 const floor=runtime.state.floors.upper;
 const render=()=>runtime.floorNode(floor,'upper',null);
 const [head,panel]=render().children;
 const toggle=head.children.find(node=>node.className==='tree-floor-visibility-toggle');
 assert.equal(toggle.textContent,'Прозрачность этажа');
 const layer=head.children.find(node=>node['aria-label']==='Создать слой');
 let createdFor;runtime.createLayer=id=>{createdFor=id;};
 layer.onclick({stopPropagation(){}});assert.equal(createdFor,'upper');
 assert.equal(panel.className,'tree-floor-visibility');
 assert.equal(panel.hidden,true);
 toggle.onclick();
 assert.equal(toggle['aria-expanded'],'true');assert.equal(panel.hidden,false);assert.equal(panel.scrolled,true);
 const slider=panel.children[1].children.find(node=>node.tag==='input');
 slider.value='35';slider.oninput();slider.onchange();
 assert.equal(panel.children[1].children[0].textContent,'35%');
 assert.deepEqual(commands,[['floorUpdate',{floor:{id:'upper'},floorProperties:{opacityWhenViewedFromBelow:.35}}]]);
 const [newHead,newPanel]=render().children;
 assert.equal(newPanel.hidden,false);
 newHead.children.find(node=>node.className==='tree-floor-visibility-toggle').onclick();
 assert.equal(newPanel.hidden,true);
});
