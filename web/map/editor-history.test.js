import test from 'node:test';
import assert from 'node:assert/strict';
import {historyShortcut,queueHistory,sendEdit,installEditorHistory} from './editor-history.js';
import {ObstacleEditor} from './obstacle-editor.js';
import {AreaEditor} from './area-editor.js';

test('an older fractional drop can retry with the same receipt and scene',()=>{
 const meta={sceneId:'s',seq:7,client:'tab'};
 const old={...meta,type:'elementUpdate',element:{id:'pic'},elementProperties:{layerId:'l',floorId:'f',zOrder:-.5}};
 const sent=[];
 for(let i=0;i<2;i++)sendEdit(old,c=>sent.push(JSON.parse(JSON.stringify(c))));
 assert.deepEqual(sent[0],{...meta,type:'editorElements',editorElements:[{operation:'elementInsert',id:'pic',layerId:'l',floorId:'f',zOrder:0}]});
 assert.deepEqual(sent[0],sent[1]);
 assert.equal(old.elementProperties.zOrder,-.5);
 old.elementProperties.zOrder=0;
 sendEdit(old,c=>assert.equal(c,old));
});

test('shortcuts leave forms, rich text and composition to the browser',()=>{
 const e={ctrlKey:true,code:'KeyZ'};
 assert.equal(historyShortcut(e),'undo');
 assert.equal(historyShortcut({...e,code:'KeyY'}),'redo');
 for(const extra of [{isComposing:true},{keyCode:229},{target:{isContentEditable:true}},{target:{closest:()=>true}},{defaultPrevented:true}]){
  assert.equal(historyShortcut({...e,...extra}),undefined);
 }
});

test('history sends only a server head and its scope',()=>{
 const h={version:3,sceneId:'s',undo:{id:'u',label:'Создание'},redo:{reason:'Конфликт'}};
 const queue=(type,payload)=>({type,payload});
 assert.deepEqual(queueHistory(queue,h,'undo',true),{type:'editorUndo',payload:{sceneId:'s',editor:{id:'u',version:3,catalog:true}}});
 assert.equal(queueHistory(queue,h,'redo'),false);
});

test('editor buttons share the same history as shortcuts and prioritize a local chain',t=>{
 const button=direction=>({dataset:{direction},setAttribute(key,value){this[key]=value;}});
 const undo=button('undo'),redo=button('redo'),copy={},bar={hidden:true,querySelectorAll:()=>[undo,redo]};
 const keys={};
 globalThis.document={getElementById:id=>id==='editorHistory'?bar:copy,querySelector:()=>null};
 globalThis.window={addEventListener:(name,fn)=>{keys[name]=fn;}};
 t.after(()=>{delete globalThis.document;delete globalThis.window;});
 const history={version:2,sceneId:'s',undo:{id:'u',label:'Стена · Этаж 2',author:'Аня'},redo:{id:'r',reason:'Зависимость'}};
 const commands=[],walls={active:true,chain:{first:'a'},canRedoVertex:()=>false,historyVertex:d=>commands.push(d)};
 const refresh=installEditorHistory({state:()=>({editorHistory:history}),allowed:()=>true,queue:type=>commands.push(type),
  toast:m=>commands.push(m),walls,areas:{draft:()=>null,pending:new Set()},busy:()=>false});
 refresh();
 assert.match(undo.title,/вершину/);
 keys.keydown({ctrlKey:true,code:'KeyZ',preventDefault(){},stopImmediatePropagation(){}});
 walls.chain=null;refresh();
 assert.match(undo.title,/Этаж 2 · Аня/);
 undo.onclick();redo.onclick();
 assert.deepEqual(commands,['undo','editorUndo','Зависимость']);
});

test('mass erase is one durable command and ordered bounded UTF-8 frames',()=>{
 const editor=Object.create(ObstacleEditor.prototype),commands=[];
 Object.assign(editor,{allowed:()=>true,updateMode(){},context:()=>({key:'s/f',floorId:'f',revision:4}),queue:(type,body)=>commands.push({type,...body,client:'tab',seq:7})});
 const ids=Array.from({length:2200},(_,i)=>'стена-'+i);
 assert.ok(editor.patchMany([{remove:ids.slice(0,128)},{remove:ids.slice(128)}]));
 assert.equal(commands.length,1);
 const parts=[];
 assert.equal(sendEdit(commands[0],x=>!!parts.push(x)),true);
 assert.ok(parts.length>2);
 const bytes=parts.map((x,i)=>{
  assert.ok(Buffer.byteLength(JSON.stringify(x))<=12288);
  assert.equal(x.editorChunk.part,i);
  assert.equal(x.editorChunk.count,parts.length);
  return Buffer.from(x.editorChunk.data,'base64');
 });
 assert.deepEqual(JSON.parse(Buffer.concat(bytes)),commands[0]);
 let n=0;
 assert.equal(sendEdit(commands[0],()=>++n<2),false);
 assert.equal(n,2);
});

test('draft traversal restores first vertex and drops redo after branching',()=>{
 const f={id:'f',geometryRevision:1};
 const editor=new AreaEditor({getState:()=>({scene:{id:'s'},floors:{f}}),getFloor:()=>'f',getCamera:()=>({scale:1}),changed(){},queue(){return true;}});
 editor.setTool('movement','polygon');
 const e={button:0};
 editor.down(e,{x:10,y:30});editor.down(e,{x:80,y:30});
 editor.historyVertex('undo');editor.historyVertex('undo');
 assert.equal(editor.draft(),null);
 editor.historyVertex('redo');
 editor.down(e,{x:110,y:80});
 assert.equal(editor.canRedoVertex(),false);
 assert.deepEqual(editor.draft().points,[{x:10,y:30},{x:110,y:80}]);
 editor.flush();
});

test('a remote wall revision preserves work and a reconnect restores the original base',()=>{
 const floor={id:'f',geometryRevision:4};
 const state={id:'session',scene:{id:'s'},you:{id:'alice'},floors:{f:floor}};
 const commands=[];
 const create=()=>Object.assign(Object.create(ObstacleEditor.prototype),{
  getState:()=>state,getFloor:()=>'f',geometry:()=>({nodes:{},segments:{}}),
  queue:(type,payload)=>commands.push({type,...structuredClone(payload)}),
  updateMode(){},changed(){},allowed:()=>true
 });
 const editor=create();
 editor.chain={context:editor.context(),first:'a',last:'c',nodes:{a:{x:1,y:3},b:{x:2,y:4},c:{x:3,y:5}},segments:{zz:{a:'a',b:'b'},aa:{a:'b',b:'c'}}};
 editor.checkpointChain();
 floor.geometryRevision++;
 floor.obstacleDraft=commands[0].obstacleDraft;
 floor.obstacleDraft.segments=Object.fromEntries(Object.entries(floor.obstacleDraft.segments).reverse());
 const reconnected=create();
 reconnected.restoreChain(reconnected.context());
 reconnected.historyVertex('undo');
 assert.equal(reconnected.chain.last,'b');
 reconnected.finishChain();
 const cmd=commands.at(-1);
 assert.equal(cmd.expectedGeometryRevision,4);
 assert.equal(cmd.finishChain,true);
 assert.deepEqual(Object.keys(cmd.obstaclePatch.segments),['zz']);
});

test('wall chain undo keeps a shared snap point and redo restores stable IDs',()=>{
 const c={context:{key:'s/f',floorId:'f',revision:1},first:'a',last:'c',nodes:{a:{x:1,y:2},c:{x:3,y:4}},segments:{ab:{a:'a',b:'b'},bc:{a:'b',b:'c'}}};
 const editor=Object.assign(Object.create(ObstacleEditor.prototype),{chain:c,mode:{value:'chain'},context:()=>c.context,queue:()=>true,updateMode(){},changed(){},chainGeometry:()=>({nodes:{b:{x:2,y:3}}})});
 const original=structuredClone(c);
 for(let i=0;i<3;i++)editor.historyVertex('undo');
 assert.equal(editor.chain,null);
 for(let i=0;i<3;i++)editor.historyVertex('redo');
 assert.deepEqual(c.segments,original.segments);
 assert.deepEqual(c.nodes,original.nodes);
 assert.equal(c.last,'c');
});
