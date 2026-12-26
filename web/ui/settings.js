import {navigation,pageMarkup,drawFovPreview,tabs} from './settings-pages.js';
import {settingsOf} from '../map/map-tools.js';
import {current,accent,applyAppearance,saveAppearance} from '../themes/theme.js';
import {SettingsRecording,downloadReport} from '../diagnostics/settings-recording.js';
import {defaultGlowColor} from '../scene/defaults.js';
import {setTokenSilhouette,tokenSilhouette} from '../characters/appearance.js';

const $=id=>document.getElementById(id);
const visionKeys={shape:'shapeMode',near:'nearRadius',offset:'shapeOffset',angleOverride:'angleOverride',allowPlayerCones:'playerConesDisabled',
 memory:'memoryDisabled',softEdges:'softEdges',revealMs:'revealMs',entityFade:'entityFade',combatMoveMs:'combatMoveMs'};
const movementKeys={movementLimit:'disabled',allowOutside:'allowOutsideTurn',singleSegmentLabel:'singleSegment'};
const networkKeys=['incomingDelay','incomingJitter','outgoingDelay','outgoingJitter','incomingBatch','outgoingBatch'];
const obstacleKeys=['collisions','spatialActions','fieldOfView','strictVisionPrediction','hideWallLines'];
const scenePages=['map','vision','combat','npc','access'];
const avatarDetailsKey='atlas-map-avatar-details-v1';

export function rangeEdits(sources,key,value){
 const active=sources.find(s=>s.active),edits=[];
 const stat=(id,fields)=>edits.push({kind:'stat',id,fields});
 if(key==='visionSource'){
  if(active?.id===value)return [];
  if(active)stat(active.id,[{path:['vision']},{path:['vision_unit']}]);
  if(value)stat(value,[{path:['vision'],value:'"range"'},{path:['vision_unit'],value:'"m"'}]);
 }else if(active){
  stat(active.id,[key==='visionUnit'?{path:['vision_unit'],value:JSON.stringify(value)}:
   {path:['default'],value:String(value)}]);
 }
 return edits;
}

export class SettingsCenter {
 constructor(api){
  Object.assign(this,api);
  this.avatarDetails=false;
  try{this.avatarDetails=localStorage.getItem(avatarDetailsKey)==='1';}catch{}
  this.dialog=$('workspaceDialog');
  this.content=$('settingsContent');
  this.nav=$('settingsNav');
  this.park=document.createElement('div');this.park.hidden=true;
  this.dialog.append(this.park);
  this.park.append($('definitionsMount'),this.resources,this.combat);
  this.nav.innerHTML=navigation('');
  this.nav.onclick=e=>{const b=e.target.closest('[data-page]');if(b)this.open(b.dataset.page);};
  this.content.onclick=e=>{
   const b=e.target.closest('button');
   if(!b||b.disabled||b.closest('.native-mount,#definitionsMount'))return;
   if(b.dataset.open)this.open(b.dataset.open);
   if(b.dataset.toggle)this.change(b.dataset.toggle,b.getAttribute('aria-checked')!=='true');
   if(b.dataset.action)this.action(b.dataset.action);
  };
  this.content.onchange=e=>{
   const input=e.target,key=input.dataset.key;
   if(!key||input.closest('.native-mount,#definitionsMount')||!input.reportValidity())return;
   const val=input.type==='checkbox'?input.checked:input.value;
   this.change(key,input.type==='number'||['shape','maskQuality',...networkKeys].includes(key)?Number(val):val);
  };
  this.content.oninput=e=>{
   const input=e.target,key=input.dataset.silhouette;
   if(!key)return;
   this.silhouetteDraft??=tokenSilhouette();
   this.silhouetteDraft[key]=input.valueAsNumber;
   const output=input.nextElementSibling;
   output.value=output.dataset.prefix+input.value+'%';
  };
  this.dialog.oncancel=e=>{
   // Отмена системного выбора файла тоже всплывает до диалога.
   if(e.target!==this.dialog)return;
   e.preventDefault();this.close();
  };
  this.dialog.onclose=()=>{if(!this.dialog.open)this.cleanup();};
  this.dialog.onclick=e=>{
   if(e.target!==this.dialog)return;
   const r=this.dialog.getBoundingClientRect();
   if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)this.close();
  };
  $('settingsClose').onclick=$('settingsDone').onclick=()=>this.close();
  this.sources=[];
 }
 attachRecorder(fov,npc,journal){
  this.fov=fov;this.npc=npc;
  this.recorder=new SettingsRecording(fov,npc,journal,()=>this.refresh('diag','vision'));
 }
 status(text,error=false){
  const node=$('settingsStatus');
  node.classList.toggle('error',error);
  node.replaceChildren(Object.assign(document.createElement('span'),{className:'status-dot'}),text);
 }
 close(force=false){
  if(!this.dialog.open)return true;
  if(!force){
   if(this.definitions.dirty&&!confirm('Несохранённые изменения TOML будут потеряны. Закрыть?'))return false;
  }
  this.dialog.close();
  this.cleanup();
  return true;
 }
 cleanup(){
  if(!this.page)return;
  this.page=null;this.sources=[];this.pending=null;this.resourceRequest=null;this.sourceRequest=null;
  this.silhouetteDraft=null;
  this.definitions.close(true);
  this.park.append(this.definitions.mount,this.combat,this.resources);
  this.content.replaceChildren();
  clearInterval(this.elapsedTimer);
 }
 open(page='map',target=''){
  if(!this.allowed())return;
  if(page==='scene')page='map';
  if(page==='campaign')page='access';
  const state=this.state(),campaign=this.campaign();
  if(!state?.scene&&scenePages.includes(page))page='rules';
  if(!this.dialog.open){
   const source=this.overlayState();
   this.editor.open(source.resourceOverlays||[],source.resourceOverlayDefinitions||{});
   this.status('Настройки кампании');
   this.dialog.showModal();
  }
  this.page=page;
  $('settingsLocation').textContent=[campaign?.name||$('sessionTitle').textContent,state?.scene?.name].filter(Boolean).join('  /  ');
  for(const b of this.nav.children){
   const current=b.dataset.page===page;
   b.disabled=!state?.scene&&scenePages.includes(b.dataset.page);
   b.classList.toggle('active',current);
   b.setAttribute('aria-current',current?'page':'false');
  }
  this.render(false);
  if(target)requestAnimationFrame(()=>{
   const node=$(target);
   if(!this.dialog.open||page!==this.page||!node||!this.content.contains(node))return;
   node.scrollIntoView({block:'center'});
   if(target==='resourceNativeSlot')node.tabIndex=-1;
   node.focus({preventScroll:true});
   const row=node.closest('.setting-row')||node;
   row.classList.add('settings-target');
   clearTimeout(this.highlightTimer);
   this.highlightTimer=setTimeout(()=>this.content.querySelector('.settings-target')?.classList.remove('settings-target'),1000);
  });
  if(page==='vision')this.loadSources();
  if(page==='tokens'&&!this.resourceRequest)this.loadResources();
  if(page==='rules'){
   if(this.definitions.backdrop.hidden)return this.definitions.open();
   else if(!this.definitions.dirty)return this.definitions.browser.refresh();
  }
 }
 async loadResources(){
  const request=Symbol();
  this.resourceRequest=request;
  try{
   const definitions=await this.request('/api/definitions/mechanic?kind=resources');
   if(request===this.resourceRequest)this.editor.setDefinitions(definitions);
  }catch(e){
   if(request===this.resourceRequest){this.resourceRequest=null;this.status(e.message,true);}
  }
 }
 registryChanged(){
  if(!this.dialog.open)return;
  this.resourceRequest=null;
  if(this.page==='tokens')this.loadResources();
  if(this.page==='vision'&&!this.saving)this.loadSources();
  if(!this.definitions.backdrop.hidden)this.definitions.registryChanged();
 }
 async loadSources(){
  const scene=this.state()?.scene?.id,request=Symbol();
  this.sourceRequest=request;
  try{
   const res=await this.request('/api/definitions/mechanic?kind=vision');
   if(this.sourceRequest!==request||scene!==this.state()?.scene?.id||this.page!=='vision')return;
   this.sources=res.stats;this.sourceRevision=res.registryRevision;
   this.refresh('vision');
  }catch(e){if(request===this.sourceRequest&&this.page==='vision')this.status(e.message,true);}
 }
 values(){
  const state=this.state(),map=settingsOf(state),c=map.calibration,v=this.visual(),turn=state?.initiative||{};
  const rule=turn.turnCost,policy=turn.movementPolicy||{},range=this.sources.find(s=>s.active);
  const glow=(state||this.campaign())?.objectGlow,config=state?.npcAdmin?.config;
  const f=this.fov,r=this.recorder;
  const simulation=this.campaign()?.simulation,options=simulation?.settings;
  return {
   activity:options?.activity||'gm',scope:options?.scope||'visited',
   campaignDelay:options?.campaignDelay||0,sceneDelay:options?.sceneDelay||0,
   currentScene:!!state?.scene,background:!!simulation?.scenes?.[state?.scene?.id]?.background,
   ...map,standardToken:map.defaultTokenSize,gridDefault:!map.gridHidden,
   isDefault:c.metersPerUnit===.01&&c.cellSize===100&&!c.origin?.x&&!c.origin?.y&&map.defaultTokenSize===75,
   adminMoving:this.tools.administrativeMovement(),...state?.obstacleSettings,
   showCones:this.tools.showCones&&!!state?.vision,allowPlayerCones:!v.playerConesDisabled,
   ...v,shape:v.shapeMode,near:v.nearRadius,offset:v.shapeOffset,memory:!v.memoryDisabled,
   sources:this.sources,visionSource:range?.id||'',visionUnit:range?.unit||'m',
   visionDefault:range?.default?.value??'',integerRange:range?.type==='integer',
   checkMode:turn.actionRollMode||'automatic',turnIndicator:turn.turnIndicator||'highlight',
   locked:!!(turn.inCombat||turn.otherCombat),duration:turn.roundSeconds||6,interval:(turn.realIntervalMs||6000)/1000,
   effectTime:!turn.effectTimeDisabled,movementLimit:!policy.disabled,allowOutside:policy.allowOutsideTurn,
   singleSegmentLabel:policy.singleSegment?'single':'multiple',hasTurnCost:!!rule,turnCostEnabled:!!rule?.enabled,turnCostPercent:rule?.percent??0,
   glowMode:glow?.mode||'hover',glowColor:glow?.color||defaultGlowColor,occlusion:glow?.occlusionThreshold??85,
   npcSpeed:config?.speedScale??1,npcAutomatic:config?.automatic,
   drawAllowed:!map.blockDrawing,laserAllowed:!map.blockLaser,
   members:Object.values(state?.members||{}).filter(m=>!m.revoked).map(m=>({name:m.name,role:m.gm||m.role==='gm'?'ГМ':'Игрок'})),
   theme:current.id,accent:accent?.id||'',diceAnimation:this.dice.animation.value!=='off',effectOverlay:this.effectMode(),
   avatarDetails:this.avatarDetails,silhouette:this.silhouetteDraft??tokenSilhouette(),
   ...r.options,trafficReady:this.npc.report?.traffic&&r.completedNPC===this.npc.startedAt,
   cpuReady:this.npc.profile&&r.completedNPC===this.npc.startedAt,
   cache:$('imageCacheBudget').value,continuous:$('continuous').checked,maskMode:f.maskMode,maskQuality:f.maskQuality,
   prediction:f.prediction?'on':'off',incomingDelay:f.delay,incomingJitter:f.jitter,incomingBatch:f.batch,
   outgoingDelay:f.outDelay,outgoingJitter:f.outJitter,outgoingBatch:f.outBatch
  };
 }
 refresh(...pages){
  if(!this.dialog.open||!pages.includes(this.page))return;
  // A remote update must not discard an unfinished numeric edit.
  const input=document.activeElement;
  if(input?.type==='number'&&this.content.contains(input)&&input.value!==input.defaultValue&&!this.saving&&!this.pending)return;
  this.render(true);
 }
 render(keep){
  const page=this.page,view=this.content,S=this.values(),r=this.recorder;
  const scroll=keep?view.scrollTop:0,focus=keep&&document.activeElement?.id;
  const highlight=focus&&document.activeElement.closest('.settings-target');
  if($('diagAdvanced'))r.showDiagExperiment=$('diagAdvanced').open;
  this.park.append(this.definitions.mount,this.combat,this.resources);
  view.innerHTML='<div class="page" data-settings-page="'+page+'"><h2 class="page-title">'+tabs.find(t=>t[0]===page)[2]+'</h2>'+pageMarkup(page,S,r)+'</div>';
  if(page==='vision')drawFovPreview(S);
  if(page==='tokens')$('resourceNativeSlot').append(this.resources);
  if(page==='combat')$('combatNativeSlot').append(this.combat);
  if(page==='rules')$('rulesNativeSlot').append(this.definitions.mount);
  if(page==='diag'&&!this.fov.canCompareMask())for(const key of ['maskMode','maskQuality','prediction'])$('s-'+key).disabled=true;
  if(page==='diag'&&!this.state()?.scene)view.querySelector('[data-action="testTokens"]').disabled=true;
  if(r.pending&&view.querySelector('[data-action="record"]'))view.querySelector('[data-action="record"]').disabled=true;
  clearInterval(this.elapsedTimer);
  if($('recordElapsed'))this.elapsedTimer=setInterval(()=>{if($('recordElapsed')&&r.record)$('recordElapsed').textContent=r.elapsed();},1000);
  view.scrollTop=scroll;
  if(focus&&view.contains($(focus))){
   const node=$(focus);
   node.focus({preventScroll:true});
   if(highlight)(node.closest('.setting-row')||node).classList.add('settings-target');
  }
 }
 receipt(cmd,error){
  if(this.pending!==cmd.type)return;
  this.pending=null;
  this.status(error||'Изменения приняты',!!error);
  if(this.page&&this.page!=='rules'&&this.page!=='tokens')this.render(true);
 }
 send(type,payload){
  if(!this.queue(type,payload))throw Error('Не удалось отправить изменения');
  this.pending=type;
  this.status('Сохранение…');
 }
 async change(key,value){
  if(!this.allowed())return;
  if(this.pending||this.saving){this.render(true);this.status('Дождитесь сохранения предыдущего изменения');return;}
  const S=this.values(),state=this.state(),turn=state?.initiative;
  const rec=this.recorder;
  const initiative=command=>this.send('initiativeUpdate',{initiativeCommand:command});
  const updateMap=patch=>this.send('mapToolsSet',{mapToolPatch:patch});
  const updateRule=async(definitions,expectedRevision)=>{
   if(!definitions.length)return;
   await this.request('/api/definitions/mechanic',{expectedRevision,definitions});
  };
  this.saving=true;
  this.status('Сохранение…');
  try{
   if(['activity','scope','campaignDelay','sceneDelay'].includes(key)){
    const {activity,scope,campaignDelay,sceneDelay}=S;
    this.send('simulationSet',{simulation:{activity,scope,campaignDelay,sceneDelay,[key]:key.endsWith('Delay')?Number(value):value}});
   }else if(key==='background'&&state?.scene&&S.scope!=='all')this.send('sceneUpdate',{sceneId:state.scene.id,background:value});
   else if(key==='unit')updateMap({unit:value});
   else if(key==='gridDefault'){updateMap({gridHidden:!value});this.tools.resetGridPreference();}
   else if(key==='drawAllowed'||key==='laserAllowed')updateMap({[key==='drawAllowed'?'blockDrawing':'blockLaser']:!value});
   else if(key==='adminMoving')this.tools.setAdministrativeMovement(value);
   else if(key==='showCones')this.tools.setVisionCones(value);
   else if(obstacleKeys.includes(key)||key==='fogMode'){
    const patch=key==='fogMode'?{fogOfWar:value==='fog',hideOutsideVision:value==='hide'}:{[key]:value};
    this.send('setObstacleSettings',{obstacleSettings:{...state.obstacleSettings,...patch},expectedObstacleSettingsRevision:state.obstacleSettingsRevision||0});
   }else if(Object.hasOwn(visionKeys,key)){
    await this.saveVisual({...this.visual(),[visionKeys[key]]:key==='memory'||key==='allowPlayerCones'?!value:value});
   }else if(['visionSource','visionUnit','visionDefault'].includes(key)){
    await updateRule(rangeEdits(this.sources,key,value),this.sourceRevision);
    await this.loadSources();
   }else if(['turnCostEnabled','turnCostPercent'].includes(key)){
    await updateRule([{kind:'stat',id:turn.turnCost.resource,fields:[{path:[key==='turnCostEnabled'?'turn_cost_enabled':'turn_cost_percent'],value:String(value)}]}],state.registryRevision);
   }else if(key==='checkMode'||key==='turnIndicator'){
    if(!this.tools.setCombatOption(key==='checkMode'?'actionRollMode':key,value))throw Error('Не удалось отправить изменения');
    this.pending='initiativeUpdate';
   }else if(key==='interval'||key==='duration')initiative({operation:key,roundSeconds:value});
   else if(key==='effectTime')initiative({operation:'effectTime',effectTimeDisabled:!value});
   else if(Object.hasOwn(movementKeys,key)){
    const field=movementKeys[key];
    initiative({operation:'movementPolicy',movementPolicy:{...turn.movementPolicy,[field]:field==='disabled'?!value:field==='singleSegment'?value==='single':value}});
   }else if(['glowMode','glowColor','occlusion'].includes(key)){
    S[key]=value;
    await this.saveGlow({mode:S.glowMode,color:S.glowColor,occlusionThreshold:S.occlusion});
   }else if(key==='npcSpeed'||key==='npcAutomatic'){
    this.send('npcBehavior',{sceneId:state.scene.id,previewRevision:state.previewRevision||0,
     npcEdit:key==='npcSpeed'?{operation:'speed',speedScale:value}:{operation:'automatic',value}});
   }else if(key==='theme'||key==='accent'){
    applyAppearance(document.documentElement,{id:key==='theme'?value:S.theme,accent:key==='accent'?value:S.accent});
    this.redraw();
    if(!saveAppearance(window))throw Error('Хранилище недоступно. Тема действует до перезагрузки.');
   }else if(key==='effectOverlay')this.setEffectMode(value);
   else if(key==='avatarDetails'){
    this.avatarDetails=value;
    const control=$('s-avatarDetails');
    control.classList.toggle('on',value);
    control.setAttribute('aria-checked',String(value));
    try{localStorage.setItem(avatarDetailsKey,value?'1':'0');}
    catch{throw Error('Настройка действует до перезагрузки. Хранилище браузера недоступно.');}
   }
   else if(key==='diceAnimation'){
    if(!value)this.diceMode=this.dice.animation.value;
    this.dice.animation.value=value?this.diceMode||'all':'off';
    this.dice.animation.dispatchEvent(new Event('change'));
   }else if(key==='cache'||key==='continuous'){
    const control=$(key==='cache'?'imageCacheBudget':'continuous');
    if(key==='cache')control.value=value;else control.checked=value;
    control.dispatchEvent(new Event('change'));
   }else if(key==='prediction')this.fov.configurePrediction(value==='on');
   else if(key==='maskMode'||key==='maskQuality'){
    S[key]=value;this.fov.configureMask(S.maskMode,S.maskQuality);
   }else if(networkKeys.includes(key)){
    S[key]=value;this.fov.configure(...networkKeys.map(k=>S[k]));
   }else if(Object.hasOwn(rec.options,key)&&!rec.record)rec.options[key]=value;
   if(!this.pending)this.status('Изменения применены');
  }catch(e){this.status(e.message,true);}
  finally{
   this.saving=false;
   if(this.dialog.open&&!this.pending&&!['rules','tokens'].includes(this.page))this.render(true);
  }
 }
 async action(key){
  const r=this.recorder;
  try{
   switch(key){
    case 'applySilhouette':{
     if(!this.allowed())return;
     const saved=setTokenSilhouette(this.silhouetteDraft??tokenSilhouette());
     this.silhouetteDraft=null;
     this.redraw();
     this.status(saved?'Пропорции токенов обновлены':'Пропорции действуют до перезагрузки. Хранилище браузера недоступно.',!saved);
     return;
    }
    case 'wizardGrid':case 'wizardScale':
     if(!this.close())return;
     this.tools.startWizard(key==='wizardGrid');
     if(this.tools.wizard)this.tools.onWizardClosed=()=>{this.tools.onWizardClosed=null;this.open('map');};
     return;
    case 'standardToken':{
     if(this.pending)return;
     const size=this.tools.standardSize();
     if(size)this.send('mapToolsSet',{mapToolPatch:{defaultTokenSize:size}});
     return;
    }
    case 'resetScale':
     if(!this.pending&&confirm('Вернуть масштаб 1 см на единицу, стандартный токен 0,75 м и клетку 1 м? Размеры размещённых токенов сохранятся.')){
      this.send('mapToolsSet',{mapToolPatch:{calibration:{metersPerUnit:.01,cellSize:100,origin:{x:0,y:0}},defaultTokenSize:75}});
      this.tools.resetGridPreference();
     }
     return;
    case 'resetFog':{
     const state=this.state();
     if(!this.pending&&this.allowed()&&state?.obstacleSettings?.fogOfWar&&confirm('Сбросить Fog of War для всех игроков на всех этажах этой сцены?')){
      this.send('resetFog',{expectedObstacleSettingsRevision:state.obstacleSettingsRevision||0});
     }
     return;
    }
    case 'grid-local':$('grid').click();this.status(this.tools.gridPresentation(this.grid()).visible?'Сетка показана у вас':'Сетка скрыта у вас');return;
    case 'editVisionRule':{
     const id=this.sources.find(s=>s.active)?.id;
     if(!id)return;
     await this.open('rules');
     if(this.page!=='rules'||this.definitions.dirty)return;
     this.definitions.editFromLibrary('stat',id);
     return;
    }
    case 'record':r.toggle();break;
    case 'downloadReport':downloadReport(r.lastReport);return;
    case 'viewReport':r.showReport=!r.showReport;break;
    case 'resetRecord':r.reset();break;
    case 'mark':case 'stageMark':r.mark(key==='stageMark');this.status('Отметка добавлена');return;
    case 'routeMap':this.npc.map.click();return;
    case 'cpu':this.npc.cpu.click();return;
    case 'holdIn':case 'holdOut':this.fov.mount.querySelector(key==='holdIn'?'[data-hold]':'[data-out-hold]').click();return;
    case 'technical':$('technicalLogToggle').click();return;
    case 'keys':this.keys();return;
    case 'clearCache':$('clearCache').click();return;
    case 'testTokens':if(confirm('Добавить 100 тестовых токенов на текущую сцену?'))$('stress').click();return;
    case 'npcPanel':if(this.close())this.openNPC();return;
    case 'scene-list':if(this.close())this.home();return;
    default:{
     const id={help:'railHelp',members:'campaignMembers',invite:'invite',reconnect:'reconnect'}[key];
     if(id&&this.close())$(id).click();
     return;
    }
   }
   this.render(true);
  }catch(e){this.status(e.message,true);}
 }
}
