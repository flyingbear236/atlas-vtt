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
 assert.deepEqual(sections.build,['media','obstacles','transitions','bestiary','presets']);
 assert.deepEqual(sections.game,['combat','bestiary','presets','npc']);
 assert.deepEqual(sections.player,['actors','combat']);
});

test('map and layers shares the saved width, limits and reset with other panels',t=>{
 const storage=Object.getOwnPropertyDescriptor(globalThis,'localStorage');
 const prefs=new Map([['atlas-workspace-mode-v1','build'],['atlas-inspector-width-v1','320'],['atlas-explorer-width-v1','620']]);
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{getItem:k=>prefs.get(k),setItem:(k,v)=>prefs.set(k,String(v))}});
 let width;
 const nodes={sceneDock:{dataset:{},style:{setProperty(_,value){width=value;}}},modeSwitch:{querySelectorAll:()=>[],querySelector:()=>({})}};
 globalThis.document={getElementById:id=>nodes[id]??={setAttribute(){}}};
 globalThis.window={addEventListener(){}};
 globalThis.innerWidth=1440;
 t.after(()=>{
  if(storage)Object.defineProperty(globalThis,'localStorage',storage);else delete globalThis.localStorage;
  delete globalThis.window;delete globalThis.document;delete globalThis.innerWidth;
 });
 const ui=new SceneWorkspace({buttons:{},frames:{},leave(){},switchTools(){}});
 const press=key=>ui.handle.onkeydown({key,preventDefault(){}});
 ui.show('media');
 assert.equal(width,'320px');
 press('Home');
 assert.equal(width,'238px');
 assert.equal(prefs.get('atlas-inspector-width-v1'),'238');
 ui.show('obstacles');
 assert.equal(width,'238px');
 press('End');
 ui.show('media');
 assert.equal(width,'900px');
 ui.handle.ondblclick();
 assert.equal(width,'360px');
});

test('repeated sheet selections preserve the previous panel, including after collapse',()=>{
 const h=new PanelHistory('build');
 h.show('media');h.show('properties');h.show('sheet');h.show('sheet');h.close();
 assert.equal(h.back,'properties');
 assert.equal(h.last,'sheet');
 assert.equal(h.previous,'media');
 h.forgetSelection();
 assert.equal(h.last,'media');
 h.show('members');h.show('sheet');
 assert.equal(h.previous,'members');
 assert.equal(h.back,'members');
 h.reset('player');
 assert.equal(h.current,'');
 assert.equal(h.last,'actors');
 assert.equal(h.previous,'actors');
 assert.equal(h.back,'');
});

test('GM modes remember separate panels, closed state and selection within a scene',t=>{
 const storage=Object.getOwnPropertyDescriptor(globalThis,'localStorage');
 Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{setItem(){}}});
 t.after(()=>{if(storage)Object.defineProperty(globalThis,'localStorage',storage);else delete globalThis.localStorage;});
 const ui=Object.create(SceneWorkspace.prototype);
 let selection={element:'image-1'};
 Object.assign(ui,{mode:'build',history:new PanelHistory('build'),savedViews:new Map(),panelSelections:new Map(),
  getSelection:()=>selection,canSwitch:()=>true,switchTools(){selection={};},
  render(){},navigation(){},leave(){},restore(name,saved){this.show(name);selection=saved;}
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
