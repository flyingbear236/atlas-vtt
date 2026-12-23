import test from 'node:test';
import assert from 'node:assert/strict';
import {rangeEdits} from './settings.js';
import {pageMarkup,tabs} from './settings-pages.js';
import {mountCampaignMedia,mediaCommand} from '../library/campaign-explorer.js';
import {SettingsRecording} from '../diagnostics/settings-recording.js';

test('range source changes remove the old role and unit in the same revision',()=>{
 const sources=[{id:'old',active:true},{id:'sight'}];
 const edits=rangeEdits(sources,'visionSource','sight');
 assert.deepEqual(edits,[
  {kind:'stat',id:'old',fields:[{path:['vision']},{path:['vision_unit']}]},
  {kind:'stat',id:'sight',fields:[{path:['vision'],value:'"range"'},{path:['vision_unit'],value:'"m"'}]}
 ]);
 assert.deepEqual(rangeEdits(sources,'visionSource',''),edits.slice(0,1));
 assert.deepEqual(rangeEdits(sources,'visionSource','old'),[]);
});

test('the Alt avatar switch is local and off by default',()=>{
 for(const [avatarDetails,expected] of [[undefined,false],[true,true]]){
  const html=pageMarkup('tokens',{avatarDetails},{});
  assert.match(html,/Подсказка по Alt[\s\S]*Только у вас/);
  assert.ok(html.includes('aria-checked="'+expected+'" data-toggle="avatarDetails"'));
 }
});

test('token proportions expose four adjustable sliders and an apply action',()=>{
 const silhouette={childScale:74,teenScale:90,widthSpread:0,heightSpread:2.5};
 const html=pageMarkup('tokens',{silhouette},{});
 for(const [key,value] of Object.entries(silhouette)){
  assert.match(html,new RegExp('type="range"[^>]+value="'+value+'" data-silhouette="'+key+'"'));
 }
 assert.match(html,/data-action="applySilhouette"/);
});

test('FOV labels preserve all three server modes',()=>{
 for(const [key,label] of [['hide','Скрыть'],['regular','Затемнить'],['fog','Fog of War']]){
  const html=pageMarkup('vision',{calibration:{metersPerUnit:.01},sources:[],fieldOfView:true,fogOfWar:key==='fog',hideOutsideVision:key==='hide'},{});
  assert.ok(html.includes('<option value="'+key+'" selected>'+label+'</option>'));
  assert.doesNotMatch(html,/Поле зрения на сцене|При затемнении виден фон карты/);
  assert.match(html,/Использовать поле зрения<span class="scope">Текущая сцена/);
  assert.match(html,/Сбросить Fog of War для всех игроков/);
  assert.equal(/data-action="resetFog" disabled/.test(html),key!=='fog');
 }
});

test('catalogue escapes names and handles legacy uncalibrated scenes',()=>{
 assert.equal(tabs.length,10);
 const name='<img src=x>',S={calibration:{metersPerUnit:0},sources:[{name,id:'sight'}],members:[{name,role:'ГМ'}]};
 for(const [page] of tabs)assert.ok(!pageMarkup(page,S,{}).includes(name));
 assert.match(pageMarkup('vision',S,{}),/id="s-fieldOfView"[^>]+disabled/);
 assert.match(pageMarkup('access',S,{}),/&lt;img src=x&gt;/);
});

test('campaign mount never shadows rule paths or moves assets between stores',()=>{
 const media={revision:12,directories:['cards'],files:[{path:'pic.png',type:'image'}]};
 const tree=mountCampaignMedia({directories:['media','media/Медиатека'],files:[{path:'media/rules.toml'}]},media);
 const root=tree.mediaRoot;
 assert.equal(root,'media/Медиатека 2');
 assert.equal(mediaCommand(tree,{operation:'deleteFile',path:'media/rules.toml'}),null);
 assert.deepEqual(mediaCommand(tree,{operation:'moveFile',path:root+'/pic.png',target:root+'/cards/pic.png'}),
  {revision:12,type:'move',paths:['pic.png'],target:'cards'});
 assert.throws(()=>mediaCommand(tree,{operation:'moveFile',path:root+'/pic.png',target:'pic.png'}));
 assert.throws(()=>mediaCommand(tree,{operation:'deleteDirectory',path:root}));
});

test('combined capture waits for the NPC response and keeps markers on failure',()=>{
 const npc={toggle:{},traffic:{},request:()=>true};
 const fov={startRecording(){this.recording=true;},stopRecording(){this.recording=false;},updateUI(){},
  mount:{querySelector:()=>({click(){}})},report:()=>'FOV report'};
 const recorder=new SettingsRecording(fov,npc,{},()=>{});
 recorder.options.recordNpc=true;
 recorder.toggle();recorder.mark(true);
 assert.ok(recorder.pending&&fov.recording);
 npc.onRecordingChange('error');
 assert.ok(!recorder.pending&&!fov.recording);
 assert.match(recorder.lastReport,/Новый этап[\s\S]*FOV report[\s\S]*Нет данных записи NPC/);
 recorder.reset();
 assert.equal(recorder.lastReport,null);
});
