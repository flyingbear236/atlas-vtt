import test from 'node:test';
import assert from 'node:assert/strict';
import {canPickActor,combatFocusTarget,dockSize,PanelHistory,SceneWorkspace,sections,sheetAvailable} from './workspace.js';

test('combat lookup distinguishes camera access, ownership, active preview and GM floor changes',()=>{
 const state={you:{id:'u'},initiative:{active:'a',entries:[{tokenId:'a'},{tokenId:'b'}]}};
 const token={id:'a',characterInstanceId:'c',floorId:'f',x:0,y:8};
 const find=(t=token,gm=false,floor='f')=>combatFocusTarget(state,'a',t,gm,floor);
 assert.deepEqual(find(),{position:token,activate:false,openSheet:false});
 assert.equal(find(token,false,'other'),null);
 assert.equal(find({...token,hidden:true}),null);
 assert.equal(find({...token,hidden:true},true,'other').openSheet,true);
 const owned={...token,ownerIds:['u']};
 assert.equal(find(owned).activate,true);
 assert.equal(find({...owned,characterInstanceId:''}).activate,true);
 state.playerPreview=true;state.activeTokenId='b';
 assert.equal(find(owned).activate,false);assert.equal(find(owned).openSheet,false);
 state.activeTokenId='a';assert.equal(find(owned).openSheet,true);
 state.initiative.activePosition={x:5,y:2,floorId:'f'};
 assert.equal(find(null).openSheet,false);
 state.initiative.entries=[];
 assert.equal(find(),null);
});

test('workspace separates building, playing and player navigation',()=>{
 assert.deepEqual(sections.build,['media','bestiary','obstacles','transitions','presets','npc','sheet']);
 assert.deepEqual(sections.game,['combat','bestiary','sheet']);
 assert.deepEqual(sections.player,['actors','combat','sheet']);
});

function workspaceFixture(t){
 const storage=Object.getOwnPropertyDescriptor(globalThis,'localStorage');
 const prefs=new Map([['atlas-workspace-mode-v1','build'],['atlas-inspector-width-v1','320'],['atlas-explorer-width-v1','620']]);
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:k=>prefs.get(k),setItem:(k,v)=>prefs.set(k,String(v))}});
 const nodes={sceneDock:{dataset:{},style:{setProperty(key,value){this[key]=value;}}},modeSwitch:{querySelectorAll:()=>[],querySelector:()=>({})}};
 for(const id of ['dockBack','gmView'])nodes[id]={label:{},querySelector(){return this.label;},setAttribute(key,value){this[key]=value;}};
 globalThis.document={getElementById:id=>nodes[id]??={dataset:{},setAttribute(){},addEventListener(){}}};
 globalThis.window={addEventListener(){}};
 globalThis.innerWidth=1440;
 t.after(()=>{
  if(storage)Object.defineProperty(globalThis,'localStorage',storage);else delete globalThis.localStorage;
  delete globalThis.window;delete globalThis.document;delete globalThis.innerWidth;
 });
 return {nodes,prefs};
}

function tabFixture(t){
 const {nodes,prefs}=workspaceFixture(t);
 t.mock.timers.enable({apis:['setTimeout']});
 const classes=()=>Object.assign(new Set(),{remove(key){this.delete(key);},toggle(key,on){if(on)this.add(key);else this.delete(key);}});
 const children=[];
 const visible=()=>children.filter(node=>!node.hidden);
 const insert=(button,at,offset)=>{
  const index=children.indexOf(button);
  if(index>=0)children.splice(index,1);
  children.splice(at?children.indexOf(at)+offset:children.length,0,button);
 };
 const tabs=nodes.sceneTabs={dataset:{},classList:classes(),addEventListener(key,fn){this[key]=fn;},
  append(button){insert(button);},getBoundingClientRect:()=>({left:0,right:tabs.clientWidth,top:0,bottom:40}),clientWidth:700,scrollWidth:700};
 const buttons={};
 for(const name of new Set(Object.values(sections).flat())){
  buttons[name]={dataset:{},style:{},classList:classes(),setAttribute(){},addEventListener(){},closest(){return this;},
   setPointerCapture(id){this.id=id;},hasPointerCapture(id){return this.id===id;},releasePointerCapture(){this.id=null;},
   before(button){insert(button,this,0);},after(button){insert(button,this,1);},
   getBoundingClientRect(){const left=visible().indexOf(this)*100-tabs.scrollLeft;return {left,right:left+98,width:98};}};
 }
 const create=()=>{
  tabs.dataset.mode='';
  const ui=new SceneWorkspace({buttons,frames:{},getSelection:()=>({}),leave(){},switchTools(){},canSwitch:()=>true,restore(name){this.show(name);}});
  ui.navigation();return ui;
 };
 const pointer=(type,x,y=20,pointerType='mouse')=>tabs['onpointer'+type]({pointerId:1,isPrimary:true,button:0,pointerType,
  clientX:x,clientY:y,target:visible()[Math.floor((x+tabs.scrollLeft)/100)]});
 const suppressed=detail=>{
  let stopped=false;
  tabs.click({detail,preventDefault(){},stopImmediatePropagation(){stopped=true;}});
  return stopped;
 };
 return {create,tabs,buttons,prefs,pointer,suppressed,order:()=>visible().map(node=>node.dataset.panel)};
}

test('hold to reorder preserves clicks, active panel and separate orders after reload',t=>{
 const {create,tabs,buttons,pointer,suppressed,order,prefs}=tabFixture(t);
 prefs.set('atlas-workspace-tabs-v1-game','npc,bestiary,sheet');
 const ui=create();
 ui.show('bestiary');
 pointer('down',150);t.mock.timers.tick(180);pointer('up',150);
 t.mock.timers.tick(500);
 assert.equal(suppressed(1),false);
 assert.equal(tabs.classList.has('reordering'),false);
 pointer('down',150);t.mock.timers.tick(350);
 assert.ok(buttons.bestiary.classList.has('tab-dragging'));
 pointer('move',380);
 assert.equal(buttons.transitions.style.translate,'-100px');
 pointer('up',380);
 assert.equal(suppressed(1),true);
 assert.equal(suppressed(0),false);
 assert.equal(ui.current,'bestiary');
 assert.equal(buttons.transitions.style.translate,'');
 const build=['media','obstacles','transitions','bestiary','presets','npc','sheet'];
 assert.deepEqual(order(),build);
 ui.switchTo('game');
 assert.deepEqual(order(),sections.game);
 pointer('down',250);t.mock.timers.tick(350);pointer('up',30);
 assert.deepEqual(order(),['sheet','combat','bestiary']);
 const reloaded=create();
 assert.deepEqual(order(),['sheet','combat','bestiary']);
 reloaded.switchTo('build');
 assert.deepEqual(order(),build);
});

test('swiping, cancelling, leaving the strip or switching modes never commits a drag',t=>{
 const {create,tabs,pointer,order,buttons}=tabFixture(t);
 const ui=create();
 pointer('down',150,20,'touch');pointer('move',90,20,'touch');t.mock.timers.tick(400);
 assert.equal(tabs.scrollLeft,60);
 assert.equal(tabs.classList.has('reordering'),false);
 pointer('up',90);tabs.scrollLeft=0;
 for(const cancel of [()=>pointer('cancel',360),()=>ui.cancelTabDrag(),()=>pointer('up',360,75),()=>ui.switchTo('game')]){
  pointer('down',50);t.mock.timers.tick(400);pointer('move',360);cancel();
  assert.equal(buttons.media.classList.has('tab-dragging'),false);
  assert.equal(buttons.media.hasPointerCapture(1),false);
  pointer('up',360);
  assert.deepEqual(order(),sections[ui.role]);
 }
 ui.switchTo('build');assert.deepEqual(order(),sections.build);
});

test('mouse swipes and wheel scroll overflowing tabs, with a fade only at hidden edges',t=>{
 const {create,tabs,pointer,order,suppressed}=tabFixture(t);
 tabs.clientWidth=300;create();
 const edges=()=>{tabs.scroll();return [tabs.classList.has('more-left'),tabs.classList.has('more-right')];};
 assert.deepEqual(edges(),[false,true]);
 pointer('down',220);pointer('move',120);pointer('up',120);
 assert.equal(tabs.scrollLeft,100);assert.ok(suppressed(1));
 assert.deepEqual(edges(),[true,true]);assert.deepEqual(order(),sections.build);
 let prevented=0;
 const wheel={deltaX:0,deltaY:300,deltaMode:0,preventDefault(){prevented++;}};
 tabs.wheel(wheel);assert.equal(tabs.scrollLeft,400);assert.equal(prevented,1);
 assert.deepEqual(edges(),[true,false]);
 tabs.wheel({...wheel,deltaX:-100,deltaY:1});assert.equal(tabs.scrollLeft,300);
 tabs.wheel({...wheel,ctrlKey:true});assert.equal(tabs.scrollLeft,300);
 tabs.clientWidth=700;tabs.scrollLeft=0;tabs.wheel(wheel);
 assert.equal(prevented,2);assert.deepEqual(edges(),[false,false]);
});

test('dragging to the edge of a narrow strip reveals hidden tabs and stops scrolling on release',t=>{
 const {create,tabs,pointer,order}=tabFixture(t);
 const original={requestAnimationFrame:globalThis.requestAnimationFrame,cancelAnimationFrame:globalThis.cancelAnimationFrame};
 t.after(()=>Object.assign(globalThis,original));
 globalThis.requestAnimationFrame=fn=>setTimeout(fn,16);
 globalThis.cancelAnimationFrame=clearTimeout;
 tabs.clientWidth=300;
 create();
 pointer('down',50);t.mock.timers.tick(350);pointer('move',290);
 for(let i=0;i<20;i++)t.mock.timers.tick(16);
 assert.equal(tabs.scrollLeft,120);
 pointer('up',290);
 assert.deepEqual(order().slice(0,4),['bestiary','obstacles','transitions','media']);
 t.mock.timers.tick(32);
 assert.equal(tabs.scrollLeft,120);
});

test('map and layers shares the saved width, limits and reset with other panels',t=>{
 const {nodes,prefs}=workspaceFixture(t);
 const ui=new SceneWorkspace({buttons:{},frames:{},leave(){},switchTools(){}});
 const press=key=>ui.handle.onkeydown({key,preventDefault(){}});
 ui.show('media');
 assert.equal(nodes.sceneDock.style['--dock-width'],'320px');
 press('Home');
 assert.equal(nodes.sceneDock.style['--dock-width'],'238px');
 assert.equal(prefs.get('atlas-inspector-width-v1'),'238');
 ui.show('obstacles');
 assert.equal(nodes.sceneDock.style['--dock-width'],'238px');
 press('End');
 ui.show('media');
 assert.equal(nodes.sceneDock.style['--dock-width'],'900px');
 ui.handle.ondblclick();
 assert.equal(nodes.sceneDock.style['--dock-width'],'360px');
});

test('one NPC pause covers every geometry tool and floor, including reopening directly in either area editor',async t=>{
 const {readFileSync}=await import('node:fs'),{runInNewContext}=await import('node:vm');
 const source=readFileSync(new URL('../app.js',import.meta.url),'utf8');
 const block=(from,to)=>source.slice(source.indexOf(from),source.indexOf(to,source.indexOf(from)+1));
 const ui=tabFixture(t).create(),$=document.getElementById,calls=[];
 $('sceneDock').contains=()=>false;
 $('sidebarMap').prepend=()=>{};
 let choose;
 const c={sceneUI:ui,$,document,isEditorView:()=>true,previewSwitchPending:null,drag:null,actionTargetPicker:{},
  state:{scene:{id:'s'},wallEditorSession:'session',previewRevision:3,floors:{a:{},b:{}}},socket:{readyState:1},WebSocket:{OPEN:1},
  currentFloorID:'a',orderedFloors:()=>[],setFloor:()=>true,sceneTree:{update(){}},canvas:{focus(){}},
  transitionDraft:null,assetAreaTool:false,walkableTool:'',renderBoundsTool:'',selectedElement:null,
  select(){},selectElement(){},mapTools:{deactivate(){},restorePointer(){}},areaEditor:{setTool(){}},
  objectPresentation:{hideHover(){}},hideAreaInspection(){},toast(){},
  GeometryFloorGrid:class {constructor(fn){choose=fn;}update(){}},
  ObstacleEditor:class {
   constructor(options){Object.assign(this,options);this.mode={value:'select'};}
   open(){this.active=this.allowed()&&this.activate();return this.active;}
   deactivate(){this.active=false;this.onDeactivate();}
  },
  queueCommand(type,{sceneId,npcEdit,previewRevision}){
   assert.deepEqual([type,sceneId,npcEdit.operation,npcEdit.editorSession,previewRevision],['npcBehavior','s','wallEditor','session',3]);
   calls.push(npcEdit.value);return true;
  }};
 runInNewContext([
  block('let geometryMode=','const inspector='),block('function setAreaTool(','function syncCharacterWatch('),
  block('const obstacleEditor=new ObstacleEditor(','refreshCombatHistory=installCombatHistory('),
  block('function leaveWorkspacePanel(','function changeWorkspaceTools(')
 ].join('\n'),c);
 ui.leave=c.leaveWorkspacePanel;
 const open=()=>$('obstaclesTab').onclick();
 open();choose('a','movement');choose('b','render');
 assert.equal(c.walkableTool,'brush');
 c.currentFloorID='b';c.refreshGeometry();
 assert.equal(c.renderBoundsTool,'brush');assert.deepEqual(calls,[true]);
 ui.show('members');assert.deepEqual(calls,[true,false]);
 open();assert.equal(c.renderBoundsTool,'brush');
 choose('b','movement');ui.close();
 open();assert.equal(c.walkableTool,'brush');
 choose('b','walls');ui.close();
 assert.deepEqual(calls,[true,false,true,false,true,false]);
 c.socket.readyState=3;open();
 assert.equal(ui.current,'');assert.equal(calls.length,6);
});

test('repeated sheet selections preserve the previous panel, including after collapse',()=>{
 const h=new PanelHistory('build');
 h.show('media');h.show('properties');h.show('sheet');h.show('sheet');h.close();
 assert.equal(h.backTarget.name,'properties');
 assert.equal(h.last,'sheet');
 assert.equal(h.previous,'media');
 h.forgetSelection();
 assert.equal(h.last,'media');
 h.show('members');h.show('sheet');
 assert.equal(h.previous,'members');
 assert.equal(h.backTarget.name,'members');
 h.reset('player');
 assert.equal(h.current,'');
 assert.equal(h.last,'actors');
 assert.equal(h.previous,'actors');
 assert.equal(h.backTarget,null);
});

test('header back alternates between the last two GM tabs across modes and dock widths',t=>{
 const {create,order,prefs}=tabFixture(t);
 const ui=create(),back=ui.back;
 ui.show('obstacles');
 assert.equal(back.hidden,true);
 ui.switchTo('game');
 assert.equal(ui.current,'');
 assert.equal(back.label.textContent,'Стены');
 ui.show('combat');
 assert.equal(back.hidden,false);
 assert.equal(back['aria-label'],'Назад: Стены');
 ui.canSwitch=()=>false;
 back.onclick();
 assert.equal(ui.current,'combat');
 assert.equal(ui.role,'game');
 ui.canSwitch=()=>true;
 for(const width of [238,900]){
  ui.width=width;ui.resize(width);
  back.onclick();
  assert.equal(ui.role,'build');
  assert.equal(ui.current,'obstacles');
  assert.deepEqual(order(),sections.build);
  assert.equal(back.label.textContent,'Бой');
  assert.equal(ui.dock.style['--dock-width'],width+'px');
  back.onclick();
  assert.equal(ui.current,'combat');
  assert.equal(prefs.get('atlas-workspace-mode-v1'),'game');
  assert.deepEqual(order(),sections.game);
 }
 ui.show('bestiary');
 ui.switchTo('build');
 assert.equal(ui.current,'obstacles');
 back.onclick();
 assert.equal(ui.current,'bestiary');
 assert.equal(ui.role,'game');
 back.onclick();
 assert.equal(ui.current,'obstacles');
});

test('carrying a shared panel to another mode and collapsing it keeps the previous distinct tab',t=>{
 const ui=tabFixture(t).create();
 ui.show('media');ui.show('bestiary');
 ui.switchTo('game');
 assert.equal(ui.current,'bestiary');
 ui.close();
 assert.equal(ui.back.hidden,false);
 assert.equal(ui.back.label.textContent,'Карта и слои');
 ui.back.onclick();
 assert.equal(ui.role,'build');
 assert.equal(ui.current,'media');
 ui.back.onclick();
 assert.equal(ui.role,'game');
 assert.equal(ui.current,'bestiary');
});

test('back keeps the last sheet selection across automatic mode changes and separates player preview and scenes',async t=>{
 const ui=tabFixture(t).create();
 const sync=gm=>ui.sync({gm,preview:!gm,scene:'one'});
 sync(true);
 let token='first';
 ui.getSelection=()=>({token});
 ui.restore=(name,saved)=>{if(saved)token=saved.token;ui.show(name);};
 ui.show('media');ui.show('sheet');
 token='last';ui.show('sheet');
 ui.show('combat');
 assert.equal(ui.role,'game');
 assert.equal(ui.back.label.textContent,'Чарлист');
 ui.rememberView();sync(false);await Promise.resolve();
 assert.equal(ui.back.hidden,true);
 ui.show('actors');ui.show('combat');ui.back.onclick();
 assert.equal(ui.role,'player');
 assert.equal(ui.current,'actors');
 ui.rememberView();sync(true);await Promise.resolve();
 assert.equal(ui.current,'combat');
 token='other';ui.back.onclick();
 assert.equal(ui.current,'sheet');
 assert.equal(token,'last');
 assert.equal(ui.role,'build');
 ui.back.onclick();
 assert.equal(ui.current,'combat');
 ui.sync({gm:true,scene:'two'});
 assert.equal(ui.back.hidden,true);
 ui.switchTo('build');
 assert.equal(ui.current,'');
});

test('GM modes remember separate panels, closed state and selection within a scene',t=>{
 const ui=tabFixture(t).create();
 let selection={element:'image-1'};
 Object.assign(ui,{getSelection:()=>selection,switchTools(){selection={};},
  restore(name,saved){selection=saved;this.show(name);}
 });
 ui.show('bestiary');
 ui.switchTo('game');
 assert.equal(ui.current,'bestiary');
 ui.show('combat');
 ui.switchTo('build');
 ui.show('media');ui.show('properties');selection={element:'image-2'};
 ui.switchTo('game');
 assert.equal(ui.current,'combat');
 ui.close();ui.switchTo('build');
 assert.equal(ui.current,'properties');
 assert.equal(ui.history.previous,'media');
 assert.equal(selection.element,'image-2');
 ui.switchTo('game');
 assert.equal(ui.current,'');
 assert.equal(ui.history.last,'combat');
 ui.reset();ui.switchTo('build');
 assert.equal(ui.current,'');
});

test('drag past minimum has a dead zone and remains bounded on narrow screens',()=>{
 assert.equal(dockSize(191,1440).collapse,false);
 assert.equal(dockSize(191,1440).width,238);
 assert.equal(dockSize(190,1440).collapse,true);
 assert.equal(dockSize(900,390).width,370);
 assert.equal(dockSize(420,240).width,220);
 assert.equal(dockSize(3000,1920).width,900);
});

test('a player may choose an owned locator before the server provides its character',()=>{
 const locator={id:'a',ownerIds:['p']};
 const t={...locator,characterInstanceId:'character'};
 assert.equal(canPickActor(locator,false,'p',false),true);
 assert.equal(sheetAvailable(locator,false,'p',false),false);
 assert.equal(sheetAvailable(t,false,'p',false),true);
 assert.equal(sheetAvailable(t,false,'other',false),false);
 assert.equal(sheetAvailable({...t,hidden:true},false,'p',false),false);
 assert.equal(sheetAvailable({...t,hidden:true},true,'gm',false),true);
 assert.equal(sheetAvailable(null,true,'gm',false),false);
});

test('preview sheets only follow the confirmed visible actor',()=>{
 const t={id:'a',characterInstanceId:'character'};
 assert.equal(sheetAvailable(t,false,'gm',true,'a'),true);
 assert.equal(sheetAvailable(t,false,'gm',true,'b'),false);
 assert.equal(sheetAvailable({...t,hidden:true},false,'gm',true,'a'),false);
});
