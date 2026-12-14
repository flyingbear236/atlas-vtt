import test from 'node:test';
import assert from 'node:assert/strict';
import {AreaEditor,areaHit,rectangleArea} from './area-editor.js';
import {pointInRenderBounds,renderBoundsAABB} from '../scene/scene-content.js';
import {elementPreviewTransforms,previewElement} from '../scene/element-preview.js';
const p=(x,y)=>({x,y});
function fixture(){const floor={id:'f',geometryRevision:4,walkableComponents:[]},state={scene:{id:'s'},floors:{f:floor}},commands=[];const editor=new AreaEditor({getState:()=>state,getFloor:()=>floor.id,getCamera:()=>({scale:1}),queue:(type,body)=>{commands.push({type,sceneId:'s',...structuredClone(body)});return true;},changed(){},toast(){}});editor.setTool('render','polygon');return {editor,floor,state,commands};}
const click=(editor,point,shiftKey=false)=>{editor.down({button:0,shiftKey},point);editor.up(true);};
test('independent render islands and holes affect membership and camera bounds',()=>{const {floor,state}=fixture();floor.renderBounds=rectangleArea(p(0,0),p(100,100));floor.renderBounds.holes=[rectangleArea(p(20,20),p(40,40)).outer];floor.renderBoundsExtra=[rectangleArea(p(200,0),p(300,100))];assert.equal(pointInRenderBounds(state,'f',30,30),false);assert.equal(pointInRenderBounds(state,'f',250,50),true);assert.equal(pointInRenderBounds(state,'f',150,50),false);assert.equal(renderBoundsAABB(floor).right,300);assert.equal(areaHit([floor.renderBounds],p(30,30),10),null);assert.equal(areaHit([floor.renderBounds],p(20,20),10).ring,1);});
test('open chain checkpoints without applying geometry, survives tool switch and closes only on click',()=>{const {editor,commands}=fixture();for(const point of [p(0,0),p(100,0),p(100,100),p(50,150),p(0,100)])click(editor,point);assert.equal(commands.at(-1).type,'saveAreaDraft');assert.equal(commands.at(-1).areaDraft.points.length,5);assert.equal(commands.some(c=>c.type==='editAreaGeometry'),false);editor.setTool('movement','rect');editor.setOperation('subtract');editor.setTool('render','polygon');assert.equal(editor.draft().points.length,5);click(editor,p(0,0));const cmd=commands.at(-1);assert.equal(cmd.type,'editAreaGeometry');assert.equal(cmd.areaOperation,'add');assert.equal(cmd.areaFinishDraft,true);editor.receipt(cmd,'');assert.equal(editor.draft(),null);assert.equal(editor.operation,'subtract');});
test('vertex deletion targets boundary index and no interior handle',()=>{const {editor,floor,commands}=fixture();floor.renderBounds=rectangleArea(p(0,0),p(100,100));click(editor,p(0,0));editor.keydown({key:'Delete',preventDefault(){}});assert.equal(commands.at(-1).areaOperation,'deleteVertex');assert.equal(commands.at(-1).areaVertexIndex,0);assert.equal(commands.at(-1).expectedGeometryRevision,4);});
test('local transform wins over stale server data until receipt, cancel restores authority',()=>{const old={id:'i',transform:{x:1,y:2}},pending={sceneId:'s',type:'elementTransform',element:{id:'i',transform:{x:10,y:2}}},drag={type:'element',id:'i',moved:true,transform:{x:30,y:2}};assert.equal(previewElement(old,elementPreviewTransforms('s',[pending],drag)).transform.x,30);assert.equal(previewElement(old,elementPreviewTransforms('s',[pending],null)).transform.x,10);assert.equal(previewElement(old,elementPreviewTransforms('s',[],null)),old);assert.equal(previewElement(old,elementPreviewTransforms('other',[pending],null)),old);assert.equal(old.transform.x,1);});
test('Ctrl drag adds a rectangular bounds polygon without changing the polygon tool',()=>{
 const {editor,commands}=fixture();
 const event={button:0,ctrlKey:true};
 editor.down(event,p(10,20));
 editor.move(event,p(90,60));
 editor.up(true);
 assert.equal(editor.tool,'polygon');
 assert.equal(commands.length,1);
 assert.deepEqual(commands[0].areaPolygon,rectangleArea(p(10,20),p(90,60)));
});
