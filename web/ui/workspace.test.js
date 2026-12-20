import test from 'node:test';
import assert from 'node:assert/strict';
import {canPickActor,dockSize,PanelHistory,sections,sheetAvailable} from './workspace.js';

test('workspace separates building, playing and player navigation',()=>{
 assert.deepEqual(sections.build,['media','map','obstacles','transitions','bestiary','presets']);
 assert.deepEqual(sections.game,['combat','bestiary','presets','npc']);
 assert.deepEqual(sections.player,['actors','combat']);
});

test('combined media dock fits two panes or stacks on phones',()=>{
 assert.deepEqual(dockSize(620,1440,true),{width:620,min:478,max:806,collapse:false});
 assert.equal(dockSize(620,390,true).width,370);
 assert.equal(dockSize(430,1050,true).collapse,true);
 assert.equal(dockSize(360,1440).width,360);
});

test('repeated sheet selections preserve the previous panel, including after collapse',()=>{
 const h=new PanelHistory('build');
 h.show('media');h.show('properties');h.show('sheet');h.show('sheet');h.close();
 assert.equal(h.last,'sheet');
 assert.equal(h.previous,'media');
 h.forgetSelection();
 assert.equal(h.last,'media');
 h.show('members');h.show('sheet');
 assert.equal(h.previous,'members');
 h.reset('player');
 assert.equal(h.current,'');
 assert.equal(h.last,'actors');
 assert.equal(h.previous,'actors');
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
