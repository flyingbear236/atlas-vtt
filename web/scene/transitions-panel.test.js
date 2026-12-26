import {test} from 'node:test';
import assert from 'node:assert/strict';
import {transitionContains,transitionHit,transitionShape,transformTransitionEndpoint} from './scene-content.js';
import {TransitionsPanel} from './transitions-panel.js';

const a={floorId:'upper',position:{x:100,y:100},radius:20,shape:'rect',width:60,height:20,rotation:90};
const b={floorId:'lower',position:{x:200,y:200},radius:20};
const makeState=()=>({scene:{id:'s'},floors:{upper:{id:'upper',name:'Верх',order:1},lower:{id:'lower',name:'Низ',order:0}},transitions:{t:{id:'t',name:'Лестница',endpointA:{...a},endpointB:{...b},showToPlayers:true}}});

test('rotated rectangle uses the actual contour and the same handles as an image',()=>{
 const state=makeState();assert.equal(transitionContains(a,100,70),true);assert.equal(transitionContains(a,125,100),false);
 assert.equal(transitionHit(state,'upper',100,70,2,'t','endpointA').part,'w');
 const wider=transformTransitionEndpoint(a,'e',{x:100,y:130},{x:100,y:150});assert.equal(wider.width,80);assert.equal(wider.height,20);assert.equal(wider.rotation,90);assert.equal(wider.position.y,110);
 const rotated=transformTransitionEndpoint(a,'rotate',{x:138,y:100},{x:100,y:138});assert.equal(rotated.rotation,180);
 const moved=transformTransitionEndpoint(a,'center',{x:100,y:100},{x:130,y:125});assert.deepEqual(moved.position,{x:130,y:125});assert.equal(moved.width,60);assert.equal(moved.rotation,90);
 const square=transitionShape(b,'rect');assert.equal(square.width,40);assert.equal(square.height,40);assert.equal(transitionShape(square,'circle').radius,20);
 const resized=transformTransitionEndpoint(square,'se',{x:220,y:220},{x:240,y:210});
 assert.deepEqual([resized.width,resized.height,resized.position.x,resized.position.y],[60,30,210,195]);
});

test('only the faded dot of the selected pair navigates between floors, in either direction',()=>{
 const state=makeState();
 assert.equal(transitionHit(state,'upper',200,200,1),null);
 assert.equal(transitionHit(state,'upper',206,200,2,'t','endpointA'),null);
 const toB=transitionHit(state,'upper',204,200,2,'t','endpointA');
 assert.equal(toB.key,'endpointB');assert.equal(toB.part,'navigate');
 const toA=transitionHit(state,'lower',100,100,1,'t','endpointB');
 assert.equal(toA.key,'endpointA');assert.equal(toA.part,'navigate');
 assert.equal(transitionHit(state,'lower',200,200,1,'t','endpointB').part,'center');
 state.transitions.t.endpointB={...b,floorId:'upper',position:{x:100,y:115}};
 const overlap=transitionHit(state,'upper',100,115,2,'t','endpointA');
 assert.equal(overlap.key,'endpointB');assert.equal(overlap.part,'center');
});

function fakeNode(tag){return {tag,children:[],className:'',textContent:'',scrollTop:0,attrs:{},append(...nodes){for(const node of nodes){node.parent=this;this.children.push(node);}},replaceChildren(...nodes){this.children=[];this.append(...nodes);},setAttribute(key,value){this.attrs[key]=value;},get firstChild(){return this.children[0];},set innerHTML(_){this.children=[fakeNode('svg')];},querySelector(selector){return all(this).find(n=>n.className.split(' ').includes(selector.slice(1)));},replaceWith(other){const p=this.parent,i=p.children.indexOf(this);p.children[i]=other;other.parent=p;},focus(){},select(){}};}
function all(root){return [root,...root.children.flatMap(all)];}
const byClass=(root,cls)=>all(root).filter(n=>n.className.split(' ').includes(cls));
test('panel selects an endpoint, switches floors in visual order, edits both labels and toggles visibility',t=>{
 const prior=globalThis.document;globalThis.document={createElement:fakeNode};t.after(()=>{if(prior)globalThis.document=prior;else delete globalThis.document;});
 const state=makeState(),mount=fakeNode('section'),calls=[];let selectedId='',selectedKey='';
 const panel=new TransitionsPanel(mount,{focus:(id,key)=>{selectedId=id;selectedKey=key;panel.render(state,id,key);},update:(id,patch)=>{calls.push(patch);state.transitions[id]={...state.transitions[id],...patch};panel.render(state,selectedId,selectedKey);},create(){},setVisibility:visible=>{state.transitions.t.showToPlayers=visible;panel.render(state,selectedId,selectedKey);},menu:(...args)=>calls.push(args)});
 panel.render(state,'','');assert.equal(byClass(mount,'transition-point').length,2);
 for(const control of [...byClass(mount,'transition-shape'),...byClass(mount,'transition-floor-switch')]){assert.equal(control.textContent,'');assert.ok(control.attrs['aria-label']);assert.equal(control.title,control.attrs['aria-label']);}
 assert.deepEqual(byClass(mount,'transition-floor-label').map(n=>n.textContent),['Верх','Низ','Верх','Низ']);
 const focus=all(mount).find(n=>n.attrs['aria-label']==='Выбрать точку Б и центрировать');focus.onclick();assert.equal(selectedKey,'endpointB');assert.equal(byClass(mount,'selected').length,1);
 byClass(mount,'transition-floor-switch')[1].onclick();assert.equal(state.transitions.t.endpointB.floorId,'upper');
 const shape=byClass(mount,'transition-shape')[1];shape.onclick();
 assert.equal(byClass(mount,'transition-shape')[1].className.includes(' rect'),true);
 assert.deepEqual(calls.at(-1),{endpointB:{...b,floorId:'upper',shape:'rect',width:40,height:40,rotation:0}});
 assert.deepEqual(state.transitions.t.endpointA,a);
 byClass(mount,'transition-shape')[1].oncontextmenu({preventDefault(){},clientX:5,clientY:9});assert.deepEqual(calls.at(-1),['t',5,9,'endpointB']);
 byClass(mount,'transition-shape')[1].onclick();assert.equal(state.transitions.t.endpointB.shape,'circle');
 byClass(mount,'transition-edit-label')[0].onclick();let input=byClass(mount,'transition-inline-name')[0];input.value='Спуск';input.onkeydown({key:'Enter',preventDefault(){},stopPropagation(){}});assert.equal(state.transitions.t.name,'Спуск');
 byClass(mount,'transition-edit-label')[2].onclick();input=byClass(mount,'transition-inline-name')[0];input.value='Выход';input.onblur();assert.equal(state.transitions.t.endpointB.name,'Выход');
 byClass(mount,'transitions-visibility')[0].onclick();assert.equal(state.transitions.t.showToPlayers,false);assert.equal(byClass(mount,'transitions-visibility')[0].attrs['aria-pressed'],'false');
 state.floors.upper.order=-1;panel.render(state,selectedId,selectedKey);assert.deepEqual(byClass(mount,'transition-floor-label').map(n=>n.textContent),['Низ','Верх','Низ','Верх']);
});

test('endpoint eyes are independent, with a single scene command for a mixed list',t=>{
 const prior=globalThis.document;globalThis.document={createElement:fakeNode};t.after(()=>{if(prior)globalThis.document=prior;else delete globalThis.document;});
 const state=makeState(),mount=fakeNode('section'),calls=[];
 const panel=new TransitionsPanel(mount,{update:(id,patch)=>{Object.assign(state.transitions[id],patch);panel.render(state);},setVisibility:v=>calls.push(v)});
 panel.render(state);
 const eyes=()=>byClass(mount,'transition-eye'),global=()=>byClass(mount,'transitions-visibility')[0];
 assert.equal(byClass(mount,'transition-pair')[0].children.length,2);
 for(const [index,expected] of [[0,'false,true'],[1,'false,false'],[0,'true,false'],[1,'true,true']]){
  eyes()[index].onclick();
  assert.equal(eyes().map(e=>e.attrs['aria-pressed']).join(),expected);
  assert.equal(global().attrs['aria-pressed'],expected==='true,true'?'true':expected==='false,false'?'false':'mixed');
 }
 global().onclick();
 state.transitions.u={...state.transitions.t,id:'u',showToPlayers:false};
 panel.render(state);global().onclick();
 assert.deepEqual(calls,[false,true]);
 panel.render(state,'','',true);
 assert.ok(eyes().every(b=>b.disabled)&&global().disabled);
});

test('creation buttons stay in the caption and start different shapes',t=>{
 const prior=globalThis.document;globalThis.document={createElement:fakeNode};t.after(()=>{if(prior)globalThis.document=prior;else delete globalThis.document;});
 const state=makeState(),mount=fakeNode('section'),created=[];
 const creators=fakeNode('div'),panel=new TransitionsPanel(mount,{creators,create:shape=>created.push(shape)});
 panel.render(state,'','');
 assert.equal(byClass(mount,'transitions-header').length,0);
 assert.equal(byClass(mount,'transition-create').length,0);
 for(const button of creators.children){
  assert.equal(button.children[0].tag,'svg');
  assert.equal(button.children[1].textContent,'Новый переход');
  button.onclick();
 }
 assert.deepEqual(created,['rect','circle']);
 panel.render(state,'','',true);
 assert.ok(creators.children.every(button=>button.disabled));
});

test('floor names move only the chosen endpoint; active names and drafting do not send updates',t=>{
 const prior=globalThis.document;globalThis.document={createElement:fakeNode};t.after(()=>{if(prior)globalThis.document=prior;else delete globalThis.document;});
 const state=makeState(),mount=fakeNode('section'),calls=[];
 const panel=new TransitionsPanel(mount,{focus(){},update:(id,patch)=>{calls.push([id,patch]);state.transitions[id]={...state.transitions[id],...patch};panel.render(state,'t','endpointA');},create(){},close(){},menu(){}});
 panel.render(state,'t','endpointA');
 const labels=()=>byClass(mount,'transition-floor-label');
 assert.equal(labels()[0].tag,'button');assert.equal(labels()[0].attrs['aria-pressed'],'true');
 labels()[0].onclick();assert.equal(calls.length,0);
 labels()[1].onclick();assert.equal(calls.length,1);assert.deepEqual(state.transitions.t.endpointA,{...a,floorId:'lower'});assert.deepEqual(state.transitions.t.endpointB,b);
 assert.equal(labels()[1].attrs['aria-pressed'],'true');assert.equal(byClass(mount,'transition-floor-switch')[0].attrs['aria-checked'],'true');
 labels()[2].onclick();assert.equal(state.transitions.t.endpointB.floorId,'upper');assert.equal(state.transitions.t.endpointA.floorId,'lower');
 byClass(mount,'transition-floor-switch')[0].onclick();assert.equal(state.transitions.t.endpointA.floorId,'upper');
 panel.render(state,'t','endpointA',true);assert.ok(labels().every(n=>n.disabled));labels()[1].onclick();assert.equal(calls.length,3);
});

test('application commits every transformed geometry field, preserving the endpoint label',async()=>{
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8'),state=makeState(),calls=[];
 state.transitions.t.endpointA.name='Вход';
 const start=state.transitions.t.endpointA,preview={...start,position:{x:120,y:140},width:90,height:35,rotation:45};
 const context={state,drag:{type:'transitionTransform',key:'endpointA',id:'t',startEndpoint:start,preview,moved:true},journal:{enabled:()=>false},updateTransition:(id,patch)=>calls.push([id,patch]),fillElementProperties(){},fillTransitionProperties(){},dirty:false};
 runInNewContext(source.slice(source.indexOf('function endDrag(commit='),source.indexOf('canvas.onpointerleave=')),context);
 context.endDrag(true);assert.equal(calls.length,1);
 const saved=calls[0][1].endpointA;assert.equal(saved.width,90);assert.equal(saved.height,35);assert.equal(saved.rotation,45);assert.equal(saved.position.x,120);assert.equal(saved.position.y,140);assert.equal(saved.name,'Вход');assert.equal(context.drag,null);
});

async function placementFixture(shape){
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8'),state=makeState(),calls=[];
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const context={state,transitionShape,transformTransitionEndpoint,currentFloorID:'upper',transitionDraft:{phase:'placingA',shape},transitionCursor:null,
  canvas:{},drag:null,camera:{x:10,y:15,scale:2},point:e=>({x:e.clientX,y:e.clientY}),isEditorView:()=>true,
  sceneUI:{role:'build'},sceneTree:{closeFloorVisibility(){}},objectPresentation:{hideHover(){}},mapTools:{combatTracker:{},pointerDown:()=>false},
  areaEditor:{down:()=>false},obstacleEditor:{pointerDown:()=>false},bestiary:{},npcManager:{},actionTargetPicker:{},
  spacePressed:false,assetAreaTool:false,previewSwitchPending:null,transitionFollow:null,pendingGeometry:null,
  hideAreaInspection(){},setControlCursor(){},flushIdleAim(){},captureMapPointer(){},
  fillTransitionProperties(){},toast(){},dirty:false,queueCommand:(...args)=>{calls.push(args);return true;}};
 runInNewContext([
  block('function cloneTransitionEndpoint(','function updateTransition('),block('const TRANSITION_DEFAULT_RADIUS=','canvas.onwheel='),
  block('function npcMapPoint(','function acceptNPCPlans('),block('let mapFrame=','function startAssetFrame('),
  block('canvas.onpointerdown=e=>','function discardMovement('),block('canvas.onpointermove=e=>','function endDrag('),
  block('canvas.onpointerup=e=>','canvas.onauxclick=e=>')
 ].join('\n'),context);
 const fire=(type,x,y,options={})=>context.canvas['onpointer'+type]({pointerId:1,button:0,buttons:1,clientX:(x-10)*2,clientY:(y-15)*2,...options});
 return {context,state,calls,fire};
}

test('placing a square transition uses squares on both floors and resolves the matching server result',async()=>{
 const {context,state,calls,fire}=await placementFixture('rect');
 fire('down',20,30);fire('up',21,30);
 context.currentFloorID='lower';
 fire('down',40,50);fire('up',40,50);
 const [command,{transition}]=calls[0];
 assert.equal(command,'transitionCreate');
 for(const [index,endpoint] of [transition.endpointA,transition.endpointB].entries()){
  assert.equal(endpoint.floorId,index?'lower':'upper');
  assert.deepEqual([endpoint.position.x,endpoint.position.y],index?[40,50]:[20,30]);
  assert.equal(endpoint.shape,'rect');assert.equal(endpoint.width,96);assert.equal(endpoint.height,96);
 }
 state.transitions.other={id:'other',endpointA:{...transition.endpointA,width:24},endpointB:transition.endpointB};
 state.transitions.created={id:'created',endpointA:{...transition.endpointA,rotation:undefined},endpointB:transition.endpointB};
 context.resolveCreatedTransition();
 assert.equal(context.selectedTransition,'created');assert.equal(context.transitionDraft,null);
});

test('dragging a transition corner sizes both axes independently in every direction with or without Shift',async()=>{
 const {context,calls,fire}=await placementFixture('rect');
 const box=p=>[p.position.x,p.position.y,p.width,p.height];
 fire('down',50,60);
 fire('move',80,70);assert.deepEqual(box(context.drag.preview),[65,65,30,10]);
 fire('move',30,100);assert.deepEqual(box(context.drag.preview),[40,80,20,40]);
 fire('move',80,20);assert.deepEqual(box(context.drag.preview),[65,40,30,40]);
 assert.equal(context.transitionDraft.phase,'placingA');
 fire('up',40,40);
 assert.deepEqual(box(context.transitionDraft.endpointA),[45,50,10,20]);
 context.currentFloorID='lower';
 fire('down',100,100);fire('move',130,80,{shiftKey:true});
 assert.equal(calls.length,0);
 fire('up',160,70,{shiftKey:true});
 assert.equal(calls.length,1);
 const {endpointA,endpointB}=calls[0][1].transition;
 assert.deepEqual(box(endpointA),[45,50,10,20]);
 assert.deepEqual(box(endpointB),[130,85,60,30]);
 assert.equal(endpointB.floorId,'lower');
});

test('circular placement keeps the centre, handles lost capture and sizes each end on release',async()=>{
 const {context,calls,fire}=await placementFixture('circle');
 fire('down',20,30);fire('move',50,70);
 assert.equal(context.drag.preview.radius,50);
 fire('up',100,100,{pointerId:2});
 assert.equal(context.transitionDraft.phase,'placingA');
 fire('up',20,110);
 fire('down',80,90);fire('move',120,90);fire('cancel',120,90);
 assert.equal(context.drag,null);assert.equal(context.transitionDraft.phase,'placingB');assert.equal(calls.length,0);
 fire('down',80,90);fire('up',68,74);
 assert.equal(calls.length,1);
 const {endpointA,endpointB}=calls[0][1].transition;
 assert.deepEqual([endpointA.position.x,endpointA.position.y,endpointA.radius],[20,30,80]);
 assert.deepEqual([endpointB.position.x,endpointB.position.y,endpointB.radius],[80,90,20]);
});
