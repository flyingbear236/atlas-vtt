import {test} from 'node:test';
import assert from 'node:assert/strict';
import {canMoveTokenSegment,constrainTokenMovement} from './movement-geometry.js';
import {obstacleContact} from './obstacle-collision.js';
import {chipPath} from './obstacle-markers.js';
import {ObstacleEditor,splitObstacle,insertOpening,openingEnd,slideNode,segmentDistance,presetIndicators,directionalIndicators,presetHint,STANDARD_PRESETS} from './obstacle-editor.js';

const point=(x,y)=>({x,y});
function scene(edges){
 return {floors:{f:{walkableMode:'unrestricted',geometryRevision:1}},obstacles:{floorId:'f',edges}};
}

test('full segment and shared endpoints block fast cursors without trapping a token already on the wall',()=>{
 const state=scene([[20,-50,20,20],[20,20,20,50]]);
 for(const [a,b] of [
  [point(-999999,0),point(999999,0)],[point(0,20),point(40,20)],[point(0,0),point(20,0)]
 ])assert.equal(canMoveTokenSegment(state,'f',a,b),false);
 for(const [a,b] of [
  [point(19,0),point(19,40)],[point(20,0),point(20,40)],[point(20,0),point(30,0)]
 ])assert.equal(canMoveTokenSegment(state,'f',a,b),true);
 assert.equal(canMoveTokenSegment(scene([[2,2,4,4]]),'f',point(0,4),point(4,0)),false);
});

test('sliding stays on the anchor side and an open span is traversable',()=>{
 const state=scene([[20,-50,20,20],[20,20,20,50]]);
 const from=point(0,0),target=point(40,30);
 const position=constrainTokenMovement(state,'f',from,target);
 assert.ok(position.x<20&&position.x>19.99);
 assert.ok(position.y>29.9);
 assert.equal(canMoveTokenSegment(state,'f',from,position),true);
 state.obstacles.edges=[[20,20,20,50]];
 assert.deepEqual(constrainTokenMovement(state,'f',from,point(40,0)),point(40,0));
});

test('obstacle edges compose with render bounds, and bypass leaves the area limits active',()=>{
 const state=scene([[20,0,20,50]]);
 const rectangle={outer:[point(0,0),point(50,0),point(50,50),point(0,50)]};
 Object.assign(state.floors.f,{walkableMode:'restricted',walkableComponents:[{polygon:rectangle}],
  renderBounds:{outer:[point(0,0),point(45,0),point(45,25),point(0,25)]}});
 const from=point(10,10),target=point(50,35),adjusted=constrainTokenMovement(state,'f',from,target);
 assert.ok(adjusted.x<20&&adjusted.y<=25);
 assert.ok(canMoveTokenSegment(state,'f',from,adjusted));
 assert.ok(canMoveTokenSegment(state,'f',from,point(30,10),{ignoreObstacles:true}));
 assert.equal(canMoveTokenSegment(state,'f',from,target,{ignoreObstacles:true}),false);
 state.obstacles.floorId='other';
 assert.ok(canMoveTokenSegment(state,'f',from,point(30,10)));
});

test('a diagonal cursor can leave a joined corner through successive valid segments',()=>{
 const state=scene([[20,0,20,30],[20,30,45,30]]);
 let from=point(5,5);
 for(const target of [point(30,15),point(30,28),point(19,35),point(32,38),point(50,50)]){
  const to=constrainTokenMovement(state,'f',from,target);
  assert.ok(canMoveTokenSegment(state,'f',from,to));
  from=to;
 }
 assert.deepEqual(from,point(50,50));
});

test('spatial query finds the first crossing on a floor with 8192 segments',()=>{
 const edges=Array.from({length:8192},(_,i)=>{
  const x=i%128*100,y=(i/128|0)*100;
  return [x,y,x+30,y+30];
 });
 edges[8191]=[-999999,500000,999999,-500000];
 assert.equal(obstacleContact(edges,point(1115,520),point(1125,520)).parameter,.5);
 assert.equal(obstacleContact(edges,point(1120,560),point(1160,580)),null);
});

test('inserting a door preserves both wall spans and connects shared nodes',()=>{
 const wall={a:'a',b:'b',kind:'wall',presetId:'masonry',overrides:{blocksMovement:true}};
 const geometry={nodes:{a:point(0,0),b:point(200,0)},segments:{original:wall}};
 let sequence=0;
 const patch=insertOpening(geometry,'original',.34,.66,{kind:'door',presetId:'wooden',overrides:{}},()=>String(++sequence));
 assert.deepEqual(Object.values(patch.nodes),[point(68,0),point(132,0)]);
 const door=Object.values(patch.segments).find(s=>s.kind==='door');
 const tail=Object.values(patch.segments).find(s=>s.b==='b');
 assert.equal(patch.segments.original.a,'a');
 assert.equal(patch.segments.original.b,door.a);
 assert.equal(tail.a,door.b);
 assert.equal(tail.presetId,'masonry');
 assert.equal(geometry.segments.original.b,'b');
});

test('a chain can continue and close by snapping to existing nodes',()=>{
 const geometry={nodes:{start:point(0,0),end:point(200,0)},segments:{existing:{a:'start',b:'end',kind:'wall'}}};
 const patches=[];
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{
  context:()=>({revision:2}),newSegment:()=>({kind:'wall'}),updateMode(){},patch:patch=>patches.push(patch)
 });
 editor.chainPoint(point(2,1),geometry,8);
 editor.chainPoint(point(0,200),geometry,8);
 editor.chainPoint(point(201,1),geometry,8);
 editor.chainPoint(point(1,1),geometry,8);
 assert.equal(patches.length,1);
 const [shared]=Object.keys(patches[0].nodes);
 const [first,second,third]=Object.values(patches[0].segments);
 assert.deepEqual([first.a,first.b,second.a,second.b,third.a,third.b],['start',shared,shared,'end','end','start']);
 assert.equal(editor.chain,null);
});


test('standard opening width follows either direction, Shift allows free width',()=>{
 const a=point(0,0),b=point(300,0);assert.equal(openingEnd(a,b,.5,point(180,30),150),1);assert.equal(openingEnd(a,b,.5,point(120,30),150),0);assert.equal(openingEnd(a,b,.5,point(180,30),150,true),.6);
 const g={nodes:{a,b},segments:{wall:{a:'a',b:'b',kind:'wall'}}};let n=0;const p=insertOpening(g,'wall',.5,0,{kind:'window',overrides:{}},()=>String(++n));assert.equal(Object.keys(p.nodes).length,1);assert.equal(p.segments.wall.a,'a');assert.equal(p.segments.wall.kind,'window');assert.equal(Object.values(p.segments).find(s=>s.kind==='wall').b,'b');
});
test('sliding a vertex preserves the wall axis and avoids collapsing neighbours',()=>{
 const a=point(0,0),b=point(100,0),p=point(40,0);assert.deepEqual(slideNode(p,point(70,50),a,b),point(70,0));assert.ok(slideNode(p,point(200,20),a,b).x<100);
});
test('fast eraser sweep detects crossings between pointer samples',()=>{
 assert.equal(segmentDistance(point(0,0),point(100,0),point(50,-10),point(50,10)),0);assert.equal(segmentDistance(point(0,0),point(100,0),point(50,8),point(50,10)),8);
});
test('split preserves original obstacle properties and shares a vertex',()=>{
 const g={nodes:{a:point(0,0),b:point(100,0)},segments:{wall:{a:'a',b:'b',kind:'wall',visionSide:-1,color:'#123456'}}};let n=0;const p=splitObstacle(g,'wall',point(40,2),null,()=>String(++n));assert.deepEqual(p.nodes['1'],point(40,0));assert.equal(p.segments.wall.b,p.segments['2'].a);assert.equal(p.segments['2'].visionSide,-1);
});

test('editor uses physical calibration for fixed window width and refuses a shortened stamp',()=>{
 const g={nodes:{a:point(0,0),b:point(300,0)},segments:{wall:{a:'a',b:'b',kind:'wall'}}};
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{geometry:()=>g,getState:()=>({mapTools:{calibration:{metersPerUnit:.01}}}),mode:{value:'window'},windowWidth:1.5,opening:{id:'wall',start:.75}});
 const short=editor.openingPoint(point(290,0),false);assert.equal(short,1);assert.equal(editor.openingFits(short,false),false);
 const standard=editor.openingPoint(point(180,0),false);assert.equal(standard,.25);assert.equal(editor.openingFits(standard,false),true);
 assert.equal(editor.openingFits(short,true),true);
});

test('standard brushes work without ruleset and ruleset brushes retain inheritance',()=>{
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{getState:()=>({obstaclePresets:{crate:{name:'Ящик',kind:'wall',color:'#ff8800',lineWidth:4,properties:{blocksMovement:true}},door:{name:'Дверь',kind:'door',properties:{blocksMovement:true}}}}),activePreset:'crate'});
 assert.ok(editor.presetValue(' standard:wall'));assert.ok(editor.presetValue('crate'));
 const wall=editor.newSegment();assert.equal(wall.presetId,'crate');assert.equal(wall.kind,'wall');assert.equal(editor.effectiveVisual(wall).lineWidth,4);
 assert.equal(editor.effectiveVisual({...wall,lineWidth:2}).lineWidth,2);
 const door=editor.newSegment('door');assert.equal(door.presetId,'');assert.equal(door.kind,'door');assert.equal(door.overrides.actions.default,true);
 editor.getState=()=>({});editor.activePreset=' standard:roof';const roof=editor.newSegment();assert.equal(roof.presetId,'');assert.equal(roof.visionSide,1);assert.equal(roof.hideTokens,false);assert.equal(roof.overrides.blocksVision,true);
 editor.activePreset=' standard:window';const glass=editor.newSegment();assert.equal(glass.overrides.blocksMovement,true);assert.equal(glass.overrides.blocksVision,false);assert.equal(glass.overrides.actions,undefined);assert.equal(glass.color,'#83d9ec');
 editor.activePreset=' standard:barrier';const barrier=editor.newSegment();assert.equal(barrier.overrides.blocksVision,false);assert.equal(barrier.overrides.actions.default,true);assert.equal(barrier.color,'#c6a9ec');
});

test('legacy empty colours use preset or kind without modifying stored edges',()=>{
 const p={name:'Ящик',kind:'wall',color:'#ff8800',lineWidth:4,properties:{blocksMovement:true}};
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{getState:()=>({obstaclePresets:{crate:p}}),activePreset:'crate'});
 const old={...editor.newSegment(),color:''};
 assert.equal(editor.effectiveVisual(old).color,'#ff8800');
 assert.equal(old.color,'');
 assert.equal(editor.effectiveVisual({...old,color:'#abcdef'}).color,'#abcdef');
 assert.equal(editor.effectiveVisual({kind:'wall',color:''}).color,'#ded6be');
 editor.setActivePreset(' standard:wall');assert.equal(editor.newSegment().color,'#ded6be');
 editor.setActivePreset(' standard:window');assert.equal(editor.newSegment().color,'#83d9ec');
 assert.equal(editor.segmentFromPreset(' standard:barrier').overrides.actions.default,true);
});

test('preset indicators distinguish directional vision, mixed policies and projectile exceptions',()=>{
 const options={actions:{projectile:'projectile'}};
 const status=p=>Object.fromEntries(presetIndicators(p,options));
 assert.deepEqual(status(STANDARD_PRESETS[' standard:roof']),{move:'oneway',vision:'oneway',action:'allowed',projectile:'allowed'});
 assert.deepEqual(status(STANDARD_PRESETS[' standard:wall']),{move:'blocked',vision:'blocked',action:'blocked',projectile:'blocked'});
 const p={properties:{blocksMovement:true,actions:{default:true,projectile:false},targetEffects:['cover']}};
 assert.equal(status(p).action,'modified');assert.equal(status(p).projectile,'modified');assert.match(presetHint(p,options),/cover/);
 assert.equal(status({properties:{actions:{default:true,projectile:false}}}).projectile,'allowed');
 assert.equal(status({properties:{actions:{default:false,projectile:true},actorEffects:['cover']}}).projectile,'blocked');
 assert.equal(status({properties:{actions:{projectile:true}}}).action,'modified');
 assert.equal(presetIndicators({properties:{}}).length,3);
});

test('opening preview draws both proposed endpoints without modifying geometry',()=>{
 const g={nodes:{a:point(0,0),b:point(300,0)},segments:{wall:{a:'a',b:'b',kind:'wall'}}};
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{active:true,allowed:()=>true,geometry:()=>g,getState:()=>({mapTools:{calibration:{metersPerUnit:.01}}}),getCamera:()=>({scale:2}),multi:new Set(),mode:{value:'window'},windowWidth:1.5,opening:{id:'wall',start:.25,point:point(200,0),free:false}});
 globalThis.Path2D??=class {constructor(d){this.d=d;}};
 const arcs=[],ctx={globalAlpha:1,save(){},restore(){},setLineDash(){},beginPath(){},moveTo(){},lineTo(){},stroke(){},fill(){},fillText(){},translate(){},rotate(){},scale(){},roundRect(){},closePath(){},arc(x,y,r){arcs.push([x,y,r]);}};
 editor.draw(ctx,{left:-10,top:-10,right:310,bottom:10});
 assert.deepEqual(arcs.slice(-2),[[75,0,2.5],[225,0,2.5]]);
 assert.equal(Object.keys(g.nodes).length,2);
});

function obstacleDOM(t){
 const old=globalThis.document;
 const node=tag=>({tag,children:[],dataset:{},attributes:{},style:{},classList:{add(){},toggle(){}},setAttribute(k,v){this.attributes[k]=v;},append(...children){this.children.push(...children);},replaceChildren(...children){this.children=children;}});
 globalThis.document={createElement:node,createTextNode:text=>({textContent:text})};t.after(()=>{globalThis.document=old;});
 return node;
}

test('preset colours stay visible without brush-specific switches',t=>{
 const node=obstacleDOM(t);
 const preset={name:'Ящик',kind:'wall',properties:{blocksMovement:true}};let edited=null;
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{getState:()=>({obstaclePresets:{crate:preset}}),presetsPanel:node('div'),mode:{value:'chain'},changed(){},focus(){},presetCard(id,p){edited=[id,p];}});
 editor.renderPresets();const [standard,rules]=editor.presetsPanel.children;assert.equal(standard.children[0].textContent,'Стандартные');assert.equal(rules.children[0].textContent,'Из ruleset');assert.equal(standard.children.length,7);
 const row=rules.children[1];assert.equal(row.children.length,2);assert.equal(row.children[0].children[1].children.length,3);
 const sample=row.children[0].children[0].children[1];
 assert.equal(sample.style.color,'#ded6be');
 row.children[0].onclick();assert.equal(editor.activePreset,'crate');assert.equal(edited,null);
 assert.equal(editor.presetsPanel.children.length,3);
 assert.equal(editor.presetsPanel.children[2].textContent,'+ Новый пресет');
 editor.setActivePreset(' standard:window');assert.equal(sample.style.color,'#ded6be');
 editor.mode.value='';editor.markPreset();assert.equal(row.children[0].attributes['aria-pressed'],'false');
 row.children[1].onclick();assert.deepEqual(edited,['crate',preset]);
 standard.children[1].children[1].onclick();assert.deepEqual(edited,['',STANDARD_PRESETS[' standard:wall']]);
});

test('tool HUD opens once per tool and can be reopened manually',t=>{
 const saved=new Map();
 const storage=Object.getOwnPropertyDescriptor(globalThis,'localStorage');
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:key=>saved.get(key),setItem:(key,value)=>saved.set(key,value)}});
 t.after(()=>{if(storage)Object.defineProperty(globalThis,'localStorage',storage);else delete globalThis.localStorage;});
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{active:true,allowed:()=>true,tools:{},selection:{},toolButtons:{},help:{},helpTitle:{},helpText:{},mode:{value:'chain'},getState:()=>({}),renderToolOptions(){},changed(){}});
 editor.updateMode();assert.equal(editor.help.hidden,false);assert.equal(editor.helpTitle.textContent,'Рисование');assert.match(editor.helpText.textContent,/разделить ребро/);
 editor.showHelp(false);editor.updateMode();assert.equal(editor.help.hidden,true);
 editor.showHelp(true);editor.updateMode();assert.equal(editor.help.hidden,false);
 editor.mode.value='select';editor.updateMode();assert.equal(editor.help.hidden,false);assert.equal(editor.helpTitle.textContent,'Редактирование');assert.match(editor.helpText.textContent,/выбрать ребро/);
 editor.active=false;editor.updateMode();assert.equal(editor.help.hidden,true);
 editor.active=true;editor.seenHelp=null;editor.updateMode();assert.equal(editor.help.hidden,true);
 editor.mode.value='chain';editor.updateMode();assert.equal(editor.help.hidden,true);
});

function drawingEditor(preset=' standard:window'){
 const wall={a:'a',b:'b',kind:'wall',presetId:'concrete',overrides:{blocksVision:true,actions:{default:true}},color:'#ff8800',lineWidth:4,visionSide:-1};
 const g={nodes:{a:point(0,0),b:point(300,0)},segments:{wall}};
 const patches=[];
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{active:true,allowed:()=>true,geometry:()=>g,getState:()=>({obstaclePresets:{concrete:{kind:'wall',properties:{blocksMovement:true}},customGlass:{kind:'window',properties:{blocksMovement:true,blocksVision:false,actions:{projectile:false}},color:'#aabbcc',lineWidth:6}}}),getCamera:()=>({scale:1}),context:()=>({key:'floor',revision:2}),mode:{value:'chain'},activePreset:preset,multi:new Set(),changed(){},updateMode(){},patch(p){patches.push(p);return true;}});
 const event={button:0,pointerId:1,preventDefault(){}};
 const click=p=>{editor.pointerDown(event,p);editor.pointerUp(event,true,p);};
 const result=()=>{assert.equal(patches.length,1);const p=patches[0],nodes={...g.nodes,...p.nodes};return Object.values({...g.segments,...p.segments}).map(s=>({s,lo:Math.min(nodes[s.a].x,nodes[s.b].x),hi:Math.max(nodes[s.a].x,nodes[s.b].x)})).sort((a,b)=>a.lo-b.lo);};
 return {editor,g,wall,patches,click,event,result};
}

test('two drawing clicks inside a wall replace exactly the selected span with glass',()=>{
 for(const [start,end] of [[60,180],[180,60],[0,180],[180,300],[300,0]]){
  const {editor,g,wall,patches,click,result}=drawingEditor();
  click(point(start,0));assert.equal(patches.length,0);click(point(end,0));
  const lo=Math.min(start,end),hi=Math.max(start,end),edges=result();
  assert.deepEqual(edges.map(e=>[e.lo,e.hi]),[...(lo>0?[[0,lo]]:[]),[lo,hi],...(hi<300?[[hi,300]]:[])]);
  for(const {s,lo:l,hi:h} of edges){if(l===lo&&h===hi){assert.equal(s.kind,'window');assert.equal(s.presetId,'');assert.equal(s.overrides.blocksVision,false);assert.equal(s.overrides.actions,undefined);assert.equal(s.color,'#83d9ec');assert.equal(s.visionSide,0);}else{const {a,b,...rest}=s;const {a:oa,b:ob,...original}=wall;assert.deepEqual(rest,original);}}
  assert.equal(editor.chain,null);assert.equal(g.segments.wall,wall);
 }
});

test('painting with a ruleset brush keeps inheritance and direction, not old wall overrides',()=>{
 const {editor,click,result}=drawingEditor('customGlass');click(point(220,0));click(point(80,0));
 const middle=result()[1].s;assert.equal(middle.kind,'window');assert.equal(middle.presetId,'customGlass');assert.deepEqual(middle.overrides,{});assert.equal(middle.color,undefined);assert.equal(editor.effectiveVisual(middle).lineWidth,6);
});

test('a staged split can be committed alone, dragged, or extended away from the wall',()=>{
 const first=drawingEditor();first.click(point(90,0));first.editor.finishChain();assert.deepEqual(first.result().map(e=>[e.lo,e.hi]),[[0,90],[90,300]]);
 const drag=drawingEditor();drag.editor.pointerDown(drag.event,point(90,0));drag.editor.pointerMove(drag.event,point(90,35));drag.editor.pointerUp(drag.event,true,point(90,35));assert.deepEqual(Object.values(drag.patches[0].nodes),[point(90,35)]);assert.equal(drag.editor.chain,undefined);
 const staged=drawingEditor();staged.click(point(90,0));staged.editor.pointerDown(staged.event,point(90,0));staged.editor.pointerUp(staged.event,true,point(90,35));assert.deepEqual(Object.values(staged.patches[0].nodes),[point(90,35)]);assert.equal(staged.editor.chain,null);
 const branch=drawingEditor();branch.click(point(90,0));branch.click(point(90,80));branch.editor.finishChain();const p=branch.patches[0];assert.equal(Object.keys(p.segments).length,3);const newEdge=Object.values(p.segments).find(e=>e.kind==='window');assert.deepEqual(p.nodes[newEdge.a],point(90,0));assert.deepEqual(p.nodes[newEdge.b],point(90,80));
});


test('painting can replace an existing opening and preserves the new brush direction',()=>{
 const {editor,g,click,result,patches}=drawingEditor(' standard:roof');g.segments.wall.kind='door';g.segments.wall.open=true;g.segments.wall.hidden=true;
 click(point(210,0));click(point(70,0));const middle=result()[1].s;
 assert.equal(middle.kind,'wall');assert.equal(middle.open,undefined);assert.equal(middle.hidden,undefined);assert.equal(middle.visionSide,1);assert.equal(middle.hideTokens,false);
 const nodes={...g.nodes,...patches[0].nodes};assert.equal(nodes[middle.a].x,210);assert.equal(nodes[middle.b].x,70);assert.equal(g.segments.wall.open,true);
});

test('closing a contour along an existing edge replaces it without duplicating it',()=>{
 const {editor,click,patches}=drawingEditor(' standard:roof');click(point(0,0));click(point(0,100));click(point(300,0));click(point(0,0));
 assert.equal(patches.length,1);const edges=Object.values(patches[0].segments);assert.equal(edges.length,3);assert.equal(patches[0].segments.wall.kind,'wall');assert.equal(patches[0].segments.wall.presetId,'');assert.ok(edges.every(e=>e.visionSide===-1));assert.equal(editor.chain,null);
});

function visionArrows(editor){
 // Inspect the actual filled v10 silhouette and the eye stroke. Recover the
 // destination vector from the canvas transform and the slot's normal offset.
 const arrows=[],stack=[];let matrix=[1,0,0,1,0,0],chip=null;
 const transform=(m,x,y)=>point(m[0]*x+m[2]*y+m[4],m[1]*x+m[3]*y+m[5]);
 const mul=(a,b,c,d,e,f)=>{const [A,B,C,D,E,F]=matrix;matrix=[A*a+C*b,B*a+D*b,A*c+C*d,B*c+D*d,A*e+C*f+E,B*e+D*f+F];};
 globalThis.Path2D??=class {constructor(d){this.d=d;}};
 const ctx={globalAlpha:1,save(){stack.push([matrix.slice(),this.globalAlpha]);},restore(){[matrix,this.globalAlpha]=stack.pop();},setLineDash(){},arc(){},rect(){},roundRect(){},closePath(){},translate(x,y){mul(1,0,0,1,x,y);},rotate(a){mul(Math.cos(a),Math.sin(a),-Math.sin(a),Math.cos(a),0,0);},scale(x,y){mul(x,0,0,y,0,0);},fillText(){},quadraticCurveTo(){},
  beginPath(){},moveTo(){},lineTo(){},
  fill(p){if(!p)return;for(let mask=0;mask<4;mask++)if(p.d===chipPath(mask)){chip={mask,matrix:matrix.slice()};break;}},
  stroke(p){if(p?.d!=='M-9 0Q0-12 9 0Q0 12-9 0Z'||!chip)return;const {mask,matrix:m}=chip;if(mask===1||mask===2){const sign=mask===1?1:-1;const center=transform(m,0,-sign*19),dir=transform(m,0,sign),origin=transform(m,0,0);const length=Math.hypot(dir.x-origin.x,dir.y-origin.y);arrows.push({center:point(Math.round(center.x),Math.round(center.y)),dir:point(Math.round((dir.x-origin.x)/length),Math.round((dir.y-origin.y)/length))});}chip=null;}
 };
 editor.draw(ctx,{left:0,top:60,right:350,bottom:300});
 return arrows.map(a=>({center:a.center,dir:point(a.dir.x||0,a.dir.y||0)})).sort((a,b)=>a.center.x-b.center.x||a.center.y-b.center.y||a.dir.x-b.dir.x||a.dir.y-b.dir.y);
}

test('the pencil preview points to the same side as the directional wall being drawn',()=>{
 for(const [a,b,dir] of [
  [point(100,100),point(200,100),point(0,1)],
  [point(200,100),point(100,100),point(0,-1)],
  [point(100,200),point(100,100),point(1,0)]
 ]){
  const {editor,event,click}=drawingEditor(' standard:roof');
  click(a);editor.pointerMove(event,b);
  assert.deepEqual(visionArrows(editor),[{center:point((a.x+b.x)/2,(a.y+b.y)/2),dir}]);
 }
 const {editor,event,click}=drawingEditor(' standard:wall');
 click(point(100,100));editor.pointerMove(event,point(200,100));
 assert.deepEqual(visionArrows(editor),[]);
});

test('preview arrows match the final orientation of a snapped contour and a rectangle',()=>{
 for(const mode of ['chain','rectangle']){
  const {editor,g,event,click,patches}=drawingEditor(' standard:roof');
  editor.mode.value=mode;
  const first=point(50,80),opposite=point(150,180);
  click(first);
  if(mode==='chain'){click(point(50,180));click(opposite);}
  const last=mode==='chain'?first:opposite;
  editor.pointerMove(event,last);
  const preview=visionArrows(editor);
  assert.equal(preview.length,mode==='chain'?3:4);
  click(last);
  const patch=patches[0];
  const published={nodes:{...g.nodes,...patch.nodes},segments:{...g.segments,...patch.segments}};
  editor.geometry=()=>published;
  assert.deepEqual(visionArrows(editor),preview);
 }
});

test('Escape clears the tool but keeps five completed edges and resumes from the checkpoint',()=>{
 const {editor,click,event,patches}=drawingEditor(' standard:wall');
 const context={key:'floor',floorId:'f',revision:2},commands=[];
 Object.assign(editor,{
  context:()=>context,
  queue:(type,payload)=>{commands.push({type,...structuredClone(payload)});return true;},
  renderSelection(){},markPreset(){},focus(){}
 });
 const escape={key:'Escape',preventDefault(){}};
 const drawPoint=i=>point(i*30,100);
 for(let i=0;i<5;i++)click(drawPoint(i));
 assert.equal(commands.length,0);
 click(drawPoint(5));
 assert.equal(commands[0].type,'saveObstacleDraft');
 const first=commands[0].obstacleDraft;
 assert.equal(Object.keys(first.segments).length,5);
 click(drawPoint(6));
 editor.pointerMove(event,drawPoint(7));
 assert.equal(editor.keydown(escape),true);
 assert.equal(editor.active,true);
 assert.equal(editor.editing(),false);
 assert.equal(editor.mode.value,'');
 assert.deepEqual(editor.chain.segments,first.segments);
 assert.deepEqual(editor.chain.cursor,drawPoint(5));
 let strokes=0;
 editor.draw({save(){},restore(){},beginPath(){},setLineDash(){},moveTo(){},lineTo(){},stroke(){strokes++;}},
  {left:-10,top:-10,right:400,bottom:200});
 assert.equal(strokes,6);
 assert.equal(editor.pointerDown(event,drawPoint(7)),false);
 assert.equal(editor.keydown(escape),false);
 assert.equal(commands.length,1);
 assert.equal(editor.chooseTool('chain'),true);
 assert.equal(patches.length,0);
 for(let i=6;i<=11;i++)click(drawPoint(i));
 assert.deepEqual(commands.map(c=>Object.keys(c.obstacleDraft.segments).length),[5,10]);
 editor.keydown(escape);
 assert.deepEqual(editor.chain.cursor,drawPoint(10));
 assert.equal(Object.keys(editor.chain.segments).length,10);
 assert.equal(patches.length,0);
 editor.chooseTool('chain');
 editor.keydown({key:'Enter',preventDefault(){}});
 assert.equal(Object.keys(patches[0].segments).length,10);
});

test('Escape leaves the obstacle panel open before the first checkpoint and from edit mode',()=>{
 const {editor,click}=drawingEditor();
 editor.renderSelection=()=>{};
 click(point(0,100));click(point(30,100));
 const escape={key:'Escape',preventDefault(){}};
 editor.keydown(escape);
 assert.equal(editor.chain,null);
 assert.equal(editor.active,true);
 assert.equal(editor.mode.value,'');
 editor.mode.value='select';editor.multi.add('wall');
 editor.keydown(escape);
 assert.equal(editor.active,true);
 assert.equal(editor.mode.value,'select');
 assert.equal(editor.multi.size,0);
 editor.keydown(escape);assert.equal(editor.mode.value,'');
});

test('plain wall drags pan, Ctrl frames crossing edges, Shift adds and Ctrl clicks toggle',()=>{
 const {editor,g,event}=drawingEditor();
 editor.mode.value='select';
 editor.renderSelection=()=>{};
 const addEdge=(id,a,b)=>{g.nodes[id+'a']=a;g.nodes[id+'b']=b;g.segments[id]={a:id+'a',b:id+'b',kind:'wall'};};
 addEdge('middle',point(0,45),point(300,45));
 addEdge('upper',point(0,90),point(300,90));
 addEdge('diagonal',point(10,80),point(80,10));
 assert.equal(editor.pointerDown(event,point(30,15)),false);
 assert.equal(editor.pointerDown(event,point(150,45)),false);
 assert.ok(!editor.selectionDrag);
 editor.selectAt(point(150,45),false);
 assert.deepEqual([...editor.multi],['middle']);
 editor.selectAt(point(30,15),false);
 assert.equal(editor.multi.size,0);
 const drag=(start,end,shiftKey=false,commit=true)=>{
  const pointer={...event,shiftKey,ctrlKey:true};
  editor.pointerDown(pointer,start);
  editor.pointerMove(pointer,end);
  editor.pointerUp(pointer,commit,end);
 };
 drag(point(30,15),point(65,57));
 assert.deepEqual([...editor.multi],['middle','diagonal']);
 drag(point(120,58),point(280,105),true,false);
 assert.deepEqual([...editor.multi],['middle','diagonal']);
 drag(point(280,105),point(120,58),true);
 assert.deepEqual([...editor.multi],['middle','diagonal','upper']);
 const click={...event,ctrlKey:true};
 editor.pointerDown(click,point(150,45));editor.pointerUp(click,true,point(150,45));
 assert.deepEqual([...editor.multi],['diagonal','upper']);
 drag(point(28,78),point(54,63));
 assert.deepEqual([...editor.multi],[]);
});

test('selected edge controls show mixed values and patch only the targeted property',t=>{
 const node=obstacleDOM(t),patches=[];
 const g={segments:{
  wall:{kind:'wall',presetId:'preset',overrides:{blocksVision:true}},
  glass:{kind:'window',overrides:{blocksMovement:false,actions:{projectile:true}}}
 }};
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{
  active:true,mode:{value:'select'},geometry:()=>g,multi:new Set(['wall','glass']),selection:node('div'),selectionSummary:node('div'),presetsPanel:node('div'),
  getState:()=>({obstaclePresets:{preset:{kind:'wall',color:'#aabbcc',properties:{blocksMovement:true,actions:{default:true,projectile:false},publicPreview:true}}}}),
  patchMany:parts=>{patches.push(Object.assign({},...parts.map(p=>p.segments)));return true;}
 });
 editor.renderSelection();
 assert.equal(editor.selectionSummary.children.length,2);
 const [,group]=editor.selection.children[0].children[1].children;
 assert.equal(editor.selectionDetails.open,false);
 const [move,vision,action]=group.children;assert.equal(group.children.length,3);
 assert.ok(group.children.every(b=>b.attributes['aria-pressed']==='mixed'));
 move.onclick();vision.onclick();action.onclick();
 assert.deepEqual(patches,[
  {glass:{...g.segments.glass,overrides:{...g.segments.glass.overrides,blocksMovement:true}}},
  {glass:{...g.segments.glass,overrides:{...g.segments.glass.overrides,blocksVision:true}}},
  {glass:{...g.segments.glass,overrides:{...g.segments.glass.overrides,actions:{projectile:true,default:true}}}},
 ]);
 editor.multi=new Set(['wall']);
 editor.renderSelection();
 const [,wallGroup]=editor.selection.children[0].children[1].children;
 wallGroup.children[2].onclick();
 assert.deepEqual(patches.at(-1),{wall:{...g.segments.wall,overrides:{blocksVision:true,actions:{default:false,projectile:false}}}});
});

test('scene dash switch sends a revisioned scene setting and follows the server state',t=>{
 const node=obstacleDOM(t),commands=[];
 const state={obstacleSettings:{collisions:true,fieldOfView:true},obstacleSettingsRevision:5};
 let pending=false;
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{
  sceneVisibility:node('button'),getState:()=>state,allowed:()=>true,obstacleSettingsPending:()=>pending,
  queue:(type,payload)=>{commands.push({type,...payload});pending=true;return true;}
 });
 editor.updateSceneVisibility();
 assert.equal(editor.sceneVisibility.attributes['aria-checked'],'true');
 editor.toggleSceneVisibility();
 editor.toggleSceneVisibility();
 assert.deepEqual(commands,[{type:'setObstacleSettings',expectedObstacleSettingsRevision:5,obstacleSettings:{...state.obstacleSettings,hideWallLines:true}}]);
 assert.equal(editor.sceneVisibility.disabled,true);
 state.obstacleSettings=commands[0].obstacleSettings;
 pending=false;
 editor.updateSceneVisibility();
 assert.equal(editor.sceneVisibility.attributes['aria-checked'],'false');
 assert.equal(editor.sceneVisibility.disabled,false);
});

test('type search matches preset names and obstacle kinds and selects matches on the current floor',t=>{
 const node=obstacleDOM(t),{editor,g}=drawingEditor();
 const state=editor.getState();
 state.obstaclePresets.customGlass.name='Тёмное стекло';
 Object.assign(editor,{
  getState:()=>state,mode:{value:'select'},typeSearch:node('input'),noPresetMatches:node('small'),selectMatches:node('button'),
  presetsPanel:node('div'),selection:node('div'),focus(){},toast:m=>assert.fail(m)
 });
 g.segments.dark={a:'a',b:'b',kind:'window',presetId:'customGlass'};
 g.segments.clear={a:'a',b:'b',kind:'window'};
 editor.renderPresets();
 const [standard,rules]=editor.presetSearchGroups;
 editor.typeSearch.value='ТЕМНОЕ ОКНО';
 editor.filterObstacleTypes();
 assert.equal(standard.section.hidden,true);
 assert.equal(rules.rows.find(({text})=>text.includes('customglass')).row.hidden,false);
 editor.selectMatchingObstacles();
 assert.deepEqual([...editor.multi],['dark']);
 editor.typeSearch.value='окно';
 editor.filterObstacleTypes();
 assert.equal(standard.section.hidden,false);
 editor.selectMatchingObstacles();
 assert.deepEqual([...editor.multi],['dark','clear']);
 editor.typeSearch.value='несуществующий тип';
 editor.filterObstacleTypes();
 assert.equal(editor.noPresetMatches.hidden,false);
 editor.typeSearch.value='';
 editor.filterObstacleTypes();
 assert.equal(editor.selectMatches.hidden,true);
 assert.equal(editor.noPresetMatches.hidden,true);
});

test('a bulk update respects both byte and entry limits without dropping edges',()=>{
 const encoder=new TextEncoder();
 const segments=Object.fromEntries(Array.from({length:256},(_,i)=>[`edge${i}`,{
  a:'a',b:'b',kind:'wall',overrides:i<150?{}:{actions:{[`mode${'ж'.repeat(35)}`]:true}}
 }]));
 let patches;
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{patchMany(parts){patches=parts;return true;}});
 const ids=Object.keys(segments);
 assert.equal(editor.updateSelected(ids,{segments},s=>({...s,color:'#ded6be'})),true);
 assert.ok(patches.length>Math.ceil(ids.length/128));
 assert.equal(Object.keys(patches[0].segments).length,128);
 const updated=[];
 for(const patch of patches){
  assert.ok(Object.keys(patch.segments).length<=128);
  assert.ok(encoder.encode(JSON.stringify(patch)).length<=11*1024);
  updated.push(...Object.keys(patch.segments));
 }
 assert.deepEqual(updated,ids);
});

test('select and pencil weld all incident edges, dropping collapsed or duplicate spans',()=>{
 for(const mode of ['chain','select']){
  const {editor,g,event,patches,wall}=drawingEditor();
  editor.mode.value=mode;
  Object.assign(g.nodes,{c:point(40,50),d:point(100,50),e:point(50,90)});
  Object.assign(g.segments,{
   keep:{...wall,a:'c',b:'d'},duplicate:{...wall,a:'d',b:'a'},
   collapse:{...wall,a:'a',b:'c'},incoming:{...wall,a:'e',b:'a'}
  });
  editor.pointerDown(event,point(1,1));
  editor.pointerMove(event,point(43,51));
  assert.equal(editor.nodeDrag.snap,'c');
  assert.deepEqual(editor.nodeDrag.point,g.nodes.c);
  editor.pointerUp(event,true,point(43,51));
  assert.deepEqual(patches[0].segments.wall,{...wall,a:'c'});
  assert.equal(patches[0].segments.incoming.b,'c');
  assert.deepEqual(patches[0].remove.sort(),['collapse','duplicate']);
  assert.equal(g.segments.wall.a,'a');
 }
});

test('a draft endpoint and a freshly split wall can be welded to another node',()=>{
 const {editor,event,click,patches}=drawingEditor();
 click(point(40,40));click(point(80,40));
 editor.pointerDown(event,point(80,40));editor.pointerUp(event,true,point(300,0));
 assert.equal(Object.keys(patches[0].nodes).length,1);
 assert.equal(Object.values(patches[0].segments)[0].b,'b');
 const split=drawingEditor();split.g.nodes.c=point(75,90);
 split.editor.pointerDown(event,point(75,0));split.editor.pointerUp(event,true,point(75,90));
 assert.deepEqual(Object.values(split.patches[0].segments).map(e=>[e.a,e.b]),[['a','c'],['c','b']]);
});

test('Ctrl wheel adjusts the dedicated and temporary eraser without finishing a wall chain',()=>{
 const {editor,event,click,patches}=drawingEditor();
 editor.eraserWidth=24;
 assert.equal(editor.resizeBrush({deltaY:-100}),false);
 click(point(50,60));click(point(110,90));
 const chain=editor.chain,right={...event,button:2},at=point(120,0);
 editor.pointerDown(right,at);
 assert.equal(editor.resizeBrush({deltaY:-100,buttons:2}),true);
 assert.ok(editor.eraserWidth>24);
 editor.pointerUp(right,true,at);
 assert.equal(editor.chain,chain);assert.equal(patches.length,0);
 editor.mode.value='erase';
 for(let i=0;i<80;i++)editor.resizeBrush({deltaY:100});
 assert.equal(editor.eraserWidth,4);
});

test('right drag sweeps across walls, click completes the chain, cancellation leaves it alone',()=>{
 const {editor,event,click,patches}=drawingEditor();
 editor.eraserWidth=12;
 const right={...event,button:2};
 editor.pointerDown(right,point(120,-30));editor.pointerMove(right,point(120,30));
 assert.ok(editor.eraseDrag.ids.has('wall'));
 editor.pointerUp(right,false);
 assert.equal(patches.length,0);
 editor.pointerDown(right,point(120,-30));editor.pointerUp(right,true,point(120,30));
 assert.deepEqual(patches[0],{remove:['wall']});
 assert.equal(editor.mode.value,'chain');
 click(point(50,60));click(point(110,90));
 editor.pointerDown(right,point(50,0));editor.pointerUp(right,true,point(51,0));
 assert.equal(Object.keys(patches[1].segments).length,1);
 assert.equal(patches[1].remove,undefined);
});

test('Ctrl drag selects crossing edges without replacing the current opening or selection tool',()=>{
 for(const mode of ['select','door','window','erase']){
  const {editor,event,patches}=drawingEditor(' standard:wall');
  Object.assign(editor,{renderSelection(){},markPreset(){},focus(){}});editor.mode.value=mode;
  const ctrl={...event,ctrlKey:true};
  editor.pointerDown(ctrl,point(150,-30));editor.pointerUp(event,false);
  assert.equal(patches.length,0);assert.equal(editor.multi.size,0);
  editor.pointerDown(ctrl,point(150,-30));editor.pointerMove(event,point(20,25));editor.pointerUp(event,true,point(20,25));
  assert.deepEqual([...editor.multi],['wall']);assert.equal(patches.length,0);assert.equal(editor.mode.value,mode);
 }
});

test('Ctrl drag draws a rectangle with the current brush, without switching the drawing tool',()=>{
 for(const mode of ['chain','rectangle']){
  const {editor,event,patches}=drawingEditor(' standard:wall');
  editor.mode.value=mode;
  const ctrl={...event,ctrlKey:true},start=point(20,25),end=point(150,90);
  editor.pointerDown(ctrl,start);
  editor.pointerMove(event,end);
  editor.pointerUp(event,false);
  assert.equal(patches.length,0);
  assert.equal(editor.rectangleDrag,null);
  editor.pointerDown(ctrl,start);
  editor.pointerMove(event,end);
  editor.pointerUp(event,true,end);
  assert.equal(editor.mode.value,mode);
  assert.equal(patches.length,1);
  assert.equal(Object.keys(patches[0].segments).length,4);
  assert.deepEqual(Object.values(patches[0].nodes),[start,point(150,25),end,point(20,90)]);
 }
});

test('dedicated rectangle tool still creates a closed contour',()=>{
 const {editor,click,patches}=drawingEditor(' standard:wall');editor.mode.value='rectangle';
 click(point(150,90));click(point(20,25));
 assert.deepEqual(Object.values(patches[0].nodes),[point(20,25),point(150,25),point(150,90),point(20,90)]);
 const edges=Object.values(patches[0].segments);assert.equal(edges.length,4);
 for(let i=0;i<4;i++)assert.equal(edges[i].b,edges[(i+1)%4].a);
});

test('directional collision and non-blocking edges',()=>{
 const wall=[0,0,100,0,-1],from=point(50,10),to=point(50,-10);
 assert.equal(obstacleContact([wall],from,to),null);assert.ok(obstacleContact([wall],to,from));
 assert.equal(obstacleContact([[0,0,100,0,2]],to,from),null);
 });
 test('R reverses every independent directional policy without mutating the preset',()=>{
 const {editor}=drawingEditor(' standard:ledge');const original=editor.newSegment();
 assert.equal(original.overrides.movementSide,-1);assert.equal(original.overrides.movementEffectSide,1);
 editor.keydown({code:'KeyR',preventDefault(){}});const reversed=editor.newSegment();
 assert.equal(reversed.overrides.movementSide,1);assert.equal(reversed.overrides.movementEffectSide,-1);assert.equal(reversed.overrides.crossingEffects[0].effect,'atlas_ledge_descent');
 assert.equal(editor.reverseSegment({...original,visionSide:1,overrides:{...original.overrides,actionSide:1,effectSide:-1}}).overrides.effectSide,1);
 assert.equal(STANDARD_PRESETS[' standard:ledge'].properties.movementSide,-1);
 });

 test('R reverses selected edges as one selection and leaves the brush unchanged',()=>{
 const {editor,g}=drawingEditor(' standard:roof');editor.mode.value='select';editor.multi.add('wall');let changed;
 editor.updateSelected=(ids,geometry,transform)=>{assert.deepEqual(ids,['wall']);changed=transform(geometry.segments.wall);};
 editor.keydown({code:'KeyR',preventDefault(){}});
 assert.equal(changed.visionSide,1);assert.equal(g.segments.wall.visionSide,-1);assert.equal(editor.newSegment().visionSide,1);
 });
 test('GM wall and pass overlays work with the editor closed',()=>{
 const {editor}=drawingEditor(' standard:roof');editor.active=false;editor.showDirections=true;
 // A visible horizontal wall outside the editor must expose its directional eye arrow.
 editor.geometry=()=>({nodes:{a:point(40,100),b:point(180,100)},segments:{wall:{a:'a',b:'b',kind:'wall',visionSide:1,overrides:{blocksVision:true,blocksMovement:true,movementSide:-1}}}});
 assert.equal(visionArrows(editor).length,1);editor.showDirections=false;assert.equal(visionArrows(editor).length,0);
 editor.showDirections=true;editor.allowed=()=>false;assert.equal(visionArrows(editor).length,0);
 });


test('compact indicators show the actual two directions, including blocking priority and category-specific modifiers',()=>{
 const read=(p,open=false,factor=1)=>Object.fromEntries(directionalIndicators(p,open,factor));
 const roof=STANDARD_PRESETS[' standard:roof'],ledge=STANDARD_PRESETS[' standard:ledge'];
 assert.deepEqual(read(roof).move,['blocked','allowed']);assert.deepEqual(read(roof).vision,['allowed','blocked']);
 assert.deepEqual(read(ledge).move,['blocked','modified']);assert.deepEqual(read(ledge,false,-1).move,['modified','blocked']);
 const p={properties:{actions:{default:true,projectile:false},actionSide:1,effectSide:-1,crossingEffects:[{event:'action',category:'projectile',effect:'cover'}]}};
 assert.deepEqual(read(p).projectile,['modified','allowed']);assert.deepEqual(read(p).action,['modified','modified']);
 assert.ok(Object.values(read(p,true)).every(pair=>pair.every(s=>s==='allowed')));
});

test('selected standard presets survive reversal and selecting a new preset replaces every selected edge',t=>{
 const node=obstacleDOM(t),patches=[];
 const {editor,g}=drawingEditor(' standard:ledge');
 const second={...editor.newSegment(),a:'b',b:'a'};
 g.segments.wall={...editor.newSegment(),a:'a',b:'b'};g.segments.second=editor.reverseSegment(second);
 Object.assign(editor,{presetsPanel:node('div'),selection:node('div'),selectionSummary:node('div'),mode:{value:'select'},focus(){},patchMany(parts){patches.push(Object.assign({},...parts.map(p=>p.segments)));return true;}});
 editor.multi=new Set(['wall','second']);editor.renderPresets();editor.renderSelection();
 assert.equal(editor.presetsPanel.hidden,false);assert.equal(editor.selectedPresetID(),' standard:ledge');
 assert.equal(editor.presetButtons.get(' standard:ledge').attributes['aria-pressed'],'true');
 editor.presetButtons.get('customGlass').onclick();
 assert.deepEqual(Object.keys(patches[0]),['wall','second']);
 for(const [id,s] of Object.entries(patches[0])){assert.equal(s.presetId,'customGlass');assert.deepEqual(s.overrides,{});assert.equal(s.color,undefined);assert.equal(s.visionSide,undefined);assert.equal(s.a,g.segments[id].a);assert.equal(s.b,g.segments[id].b);}
 Object.assign(g.segments,patches[0]);editor.renderSelection();assert.equal(editor.presetButtons.get('customGlass').attributes['aria-pressed'],'true');
 g.segments.second=second;editor.renderSelection();assert.equal(editor.selectedPresetID(),'');assert.ok([...editor.presetButtons.values()].every(b=>b.attributes['aria-pressed']==='false'));
});

test('at far zoom ordinary capsules disappear while a selected edge remains readable',()=>{
 const {editor}=drawingEditor(' standard:roof');editor.active=false;editor.showDirections=true;
 editor.geometry=()=>({nodes:{a:point(40,100),b:point(180,100)},segments:{wall:{a:'a',b:'b',kind:'wall',visionSide:1,overrides:{blocksVision:true}}}});
 editor.getCamera=()=>({scale:.1});assert.equal(visionArrows(editor).length,0);
 editor.active=true;editor.mode.value='select';editor.multi.add('wall');assert.equal(visionArrows(editor).length,1);
});

test('movement constraint reports the original collision point without changing the slide result',()=>{
 const state=scene([[20,-50,20,50]]),from=point(0,0),to=point(40,10);let contact;
 const plain=constrainTokenMovement(state,'f',from,to),preview=constrainTokenMovement(state,'f',from,to,{},p=>{contact=p;});
 assert.deepEqual(preview,plain);assert.deepEqual(contact,point(20,5));
});
