import test from 'node:test';
import assert from 'node:assert/strict';
import {AreaEditor,areaHit,rectangleArea} from './area-editor.js';
import {pointInPlayableArea,pointInRenderBounds,renderBoundsAABB} from '../scene/scene-content.js';
import {canMoveTokenSegment,constrainTokenMovement} from './movement-geometry.js';
import {paint} from '../themes/theme.js';
import {elementPreviewTransforms,previewElement} from '../scene/element-preview.js';
const p=(x,y)=>({x,y});
function fixture(){const floor={id:'f',geometryRevision:4,walkableComponents:[]},state={scene:{id:'s'},floors:{f:floor}},commands=[];const editor=new AreaEditor({getState:()=>state,getFloor:()=>floor.id,getCamera:()=>({scale:1}),queue:(type,body)=>{commands.push({type,sceneId:'s',...structuredClone(body)});return true;},changed(){},toast(){}});editor.setTool('render','polygon');return {editor,floor,state,commands};}
const click=(editor,point,shiftKey=false)=>{editor.down({button:0,shiftKey},point);editor.up(true);};
test('open floor starts green, left brush blocks and right eraser restores movement',()=>{
 const {editor,commands,floor}=fixture();
 floor.walkableMode='exclude';
 editor.setTool('movement','brush');
 assert.equal(editor.operation,'subtract');
 const fills=[],rects=[];
 const ctx={canvas:{width:1200,height:800},save(){},restore(){},beginPath(){},stroke(){},resetTransform(){},
  rect(...args){rects.push(args);},fill(){fills.push(this.fillStyle);}};
 editor.draw(ctx);
 assert.deepEqual(rects,[[0,0,1200,800]]);
 assert.equal(fills.at(-1),paint.ok+'24');
 click(editor,p(-20,10));
 assert.equal(commands.length,1);
 assert.equal(commands[0].areaOperation,'subtract');
 assert.equal(commands[0].areaKind,'movement');
 editor.receipt(commands[0]);
 editor.down({button:2},p(-20,10));editor.up();
 assert.equal(commands[1].areaOperation,'add');
 editor.setTool('movement','polygon');
 assert.equal(editor.operation,'subtract');
 editor.setTool('render','polygon');
 assert.equal(editor.operation,'add');
});
test('exclusions block crossings, allow contour sliding and keep restored islands open',()=>{
 const {floor,state}=fixture();
 floor.walkableMode='exclude';
 const from=p(-40,0),to=p(40,0);
 const move=(a,b)=>canMoveTokenSegment(state,'f',a,b);
 assert.equal(move(from,to),true);
 const polygon=rectangleArea(p(-20,-20),p(20,20));
 polygon.holes=[rectangleArea(p(-10,-10),p(10,10)).outer];
 floor.walkableComponents=[{polygon}];floor.geometryRevision++;
 assert.equal(pointInPlayableArea(state,'f',-15,0),false);
 assert.equal(pointInPlayableArea(state,'f',0,0),true);
 assert.equal(move(from,to),false);
 assert.equal(move(from,p(0,0)),false);
 assert.equal(move(p(-5,0),p(5,0)),true);
 assert.equal(move(p(-40,20),p(40,20)),true);
 const stopped=constrainTokenMovement(state,'f',from,to);
 assert.ok(stopped.x< -20&&stopped.x> -20.01&&move(from,stopped));
 floor.walkableMode='unrestricted';
 assert.equal(move(from,to),true);
 floor.walkableMode='exclude';
 assert.equal(move(from,to),false);
 floor.walkableComponents=[];floor.geometryRevision++;
 assert.equal(move(from,to),true);
});
test('right click discards only the current open polygon, including saved draft and redo',()=>{
 const {editor,commands,floor}=fixture();
 for(const kind of ['render','movement']){
  editor.setTool(kind,'polygon');
  for(const v of [p(0,0),p(50,0),p(50,50)])click(editor,v);
 }
 editor.historyVertex('undo');
 assert.equal(editor.canRedoVertex(),true);
 for(const kind of ['movement','render']){
  if(editor.kind!==kind)editor.setTool(kind,'polygon');
  assert.ok(editor.draft());
  assert.equal(editor.down({button:2},p(0,0)),true);
  assert.equal(editor.draft(),null);
  assert.equal(editor.canRedoVertex(),false);
  assert.equal(editor.up(),false);
  assert.deepEqual(commands.at(-1),{type:'saveAreaDraft',sceneId:'s',floorId:floor.id,areaKind:kind,areaDraft:null});
  const n=commands.length;
  editor.down({button:2},p(0,0));
  assert.equal(commands.length,n);
 }
 assert.ok(commands.every(c=>c.type==='saveAreaDraft'));
});
test('wheel resizes the current boundary brush or eraser without leaving a dot',()=>{
 for(const kind of ['movement','render']){
  const {editor,commands}=fixture();
  editor.getCamera=()=>({scale:2});
  assert.equal(editor.resizeBrush({deltaY:-100}),false);
  editor.setTool(kind,'brush');
  editor.resizeBrush({deltaY:-100});
  assert.ok(editor.brushSize>48);
  assert.equal(editor.eraserSize,32);
  editor.down({button:2},p(0,0));
  editor.resizeBrush({deltaY:100,buttons:2});
  assert.ok(editor.eraserSize<32);
  assert.equal(editor.gesture.radius,editor.eraserSize/4);
  editor.up();
  assert.equal(commands.length,0);
  editor.down({button:2},p(0,0));
  editor.resizeBrush({deltaY:100,buttons:0});
  editor.move({},p(20,0));editor.up();
  assert.equal(commands[0].areaStroke.radius,editor.eraserSize/4);
  assert.equal(commands[0].areaOperation,kind==='movement'?'add':'subtract');
  editor.receipt(commands[0]);click(editor,p(0,0));
  assert.equal(commands[1].areaStroke.radius,editor.brushSize/4);
  assert.equal(commands[1].areaOperation,kind==='movement'?'subtract':'add');
 }
});
test('one bounded stroke per release, including a long path and a right-click eraser',()=>{
 const {editor,commands}=fixture();
 editor.getCamera=()=>({scale:.5});
 editor.brushSize=40;editor.eraserSize=16;
 editor.setOperation('subtract');
 editor.setTool('movement','brush');
 editor.down({button:0},p(0,0));
 for(let x=1;x<6000;x++)editor.move({},p(x*5,Math.sin(x*.05)*80));
 editor.move({type:'pointerup'},p(30000,0));
 assert.equal(commands.length,0);
 editor.up();
 assert.equal(commands.length,1);
 const cmd=commands[0],{points,radius}=cmd.areaStroke;
 assert.equal(cmd.areaKind,'movement');assert.equal(cmd.areaOperation,'subtract');
 assert.equal(radius,40);assert.ok(points.length<=64);
 assert.deepEqual(points[0],p(0,0));assert.deepEqual(points.at(-1),p(30000,0));
 editor.receipt(cmd);
 editor.down({button:2},p(10,20));editor.up();
 assert.equal(commands[1].areaOperation,'add');
 assert.deepEqual(commands[1].areaStroke,{radius:16,points:[p(10,20)]});
});
test('a cancelled brush stroke preserves the polygon draft',()=>{
 const {editor,commands}=fixture();
 click(editor,p(1,2));editor.setTool('render','brush');
 const n=commands.length;
 editor.down({button:0},p(1,2));editor.move({},p(40,40));editor.up(false);
 assert.equal(commands.length,n);
 editor.setTool('render','polygon');
 assert.deepEqual(editor.draft().points,[p(1,2)]);
});
test('independent render islands and holes affect membership and camera bounds',()=>{const {floor,state}=fixture();floor.renderBounds=rectangleArea(p(0,0),p(100,100));floor.renderBounds.holes=[rectangleArea(p(20,20),p(40,40)).outer];floor.renderBoundsExtra=[rectangleArea(p(200,0),p(300,100))];assert.equal(pointInRenderBounds(state,'f',30,30),false);assert.equal(pointInRenderBounds(state,'f',250,50),true);assert.equal(pointInRenderBounds(state,'f',150,50),false);assert.equal(renderBoundsAABB(floor).right,300);assert.equal(areaHit([floor.renderBounds],p(30,30),10),null);assert.equal(areaHit([floor.renderBounds],p(20,20),10).ring,1);});
test('open chain checkpoints without applying geometry, survives tool switch and closes only on click',()=>{const {editor,commands}=fixture();for(const point of [p(0,0),p(100,0),p(100,100),p(50,150),p(0,100)])click(editor,point);assert.equal(commands.at(-1).type,'saveAreaDraft');assert.equal(commands.at(-1).areaDraft.points.length,5);assert.equal(commands.some(c=>c.type==='editAreaGeometry'),false);editor.setTool('movement','polygon');editor.setOperation('subtract');editor.setTool('render','polygon');assert.equal(editor.draft().points.length,5);click(editor,p(0,0));const cmd=commands.at(-1);assert.equal(cmd.type,'editAreaGeometry');assert.equal(cmd.areaOperation,'add');assert.equal(cmd.areaFinishDraft,true);editor.receipt(cmd,'');assert.equal(editor.draft(),null);assert.equal(editor.operation,'add');editor.setTool('movement','polygon');assert.equal(editor.operation,'subtract');});
test('vertex deletion targets boundary index and no interior handle',()=>{const {editor,floor,commands}=fixture();floor.renderBounds=rectangleArea(p(0,0),p(100,100));click(editor,p(0,0));editor.keydown({key:'Delete',preventDefault(){}});assert.equal(commands.at(-1).areaOperation,'deleteVertex');assert.equal(commands.at(-1).areaVertexIndex,0);assert.equal(commands.at(-1).expectedGeometryRevision,4);});
test('local transform wins over stale server data until receipt, cancel restores authority',()=>{const old={id:'i',transform:{x:1,y:2}},pending={sceneId:'s',type:'elementTransform',element:{id:'i',transform:{x:10,y:2}}},drag={type:'element',id:'i',moved:true,transform:{x:30,y:2}};assert.equal(previewElement(old,elementPreviewTransforms('s',[pending],drag)).transform.x,30);assert.equal(previewElement(old,elementPreviewTransforms('s',[pending],null)).transform.x,10);assert.equal(previewElement(old,elementPreviewTransforms('s',[],null)),old);assert.equal(previewElement(old,elementPreviewTransforms('other',[pending],null)),old);assert.equal(old.transform.x,1);});
for(const tool of ['polygon','brush'])test('Ctrl drag adds a rectangular bounds polygon without changing '+tool,()=>{
 const {editor,commands}=fixture();
 editor.setTool('render',tool);
 const event={button:0,ctrlKey:true};
 editor.down(event,p(10,20));
 editor.move(event,p(90,60));
 editor.up(true);
 assert.equal(editor.tool,tool);
 assert.equal(commands.length,1);
 assert.deepEqual(commands[0].areaPolygon,rectangleArea(p(10,20),p(90,60)));
});
