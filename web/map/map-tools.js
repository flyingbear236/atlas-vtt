import {areaColor,areaColorSelect} from '../rules/tag-icons.js';
import {crossingEffectInputs} from './obstacle-editor.js';
import {paint} from '../themes/theme.js';
import {CombatHUD,CombatSettingsPanel} from '../combat/combat-ui.js';
// The map and its camera use scene units. Physical units are a presentation
// conversion; changing the camera or device pixel ratio cannot change distance.
export const METERS_PER_UNIT=Object.freeze({m:1,ft:.3048,cm:.01});
export const MIN_TOKEN_SIZE=.01,MAX_TOKEN_SIZE=1024;
const validTokenSize=size=>size>=MIN_TOKEN_SIZE&&size<=MAX_TOKEN_SIZE;
const UNIT_LABEL={m:'м',ft:'фт',cm:'см'};
const UNIT_OPTIONS=[['m','Метры'],['ft','Футы'],['cm','Сантиметры']];
export const INK_COLORS=['#f4f4f4','#ff5b67','#ffcc55','#65d68a','#65b9ff','#c899ff','#20252a'];
const defaults={unit:'m',defaultTokenSize:80,blockDrawing:false,blockLaser:false,gridHidden:false,calibration:{metersPerUnit:0,cellSize:0,origin:{x:0,y:0}}};
export const settingsOf=state=>state?.mapTools||defaults;
export const worldDistance=(a,b)=>Math.hypot(b.x-a.x,b.y-a.y);
export function physicalDistance(world,settings){const factor=settings?.calibration?.metersPerUnit;return factor>0?world*factor/METERS_PER_UNIT[settings.unit||'m']:null;}
export function worldSize(value,settings){const factor=settings?.calibration?.metersPerUnit;return factor>0?value*METERS_PER_UNIT[settings.unit||'m']/factor:null;}
export function formatDistance(world,settings){const n=physicalDistance(world,settings);if(n===null)return 'Масштаб не задан';return `${Number(n.toPrecision(4)).toLocaleString('ru-RU',{maximumFractionDigits:12})} ${UNIT_LABEL[settings.unit||'m']}`;}
export function orthogonalEnd(a,b){return Math.abs(b.x-a.x)>=Math.abs(b.y-a.y)?{x:b.x,y:a.y}:{x:a.x,y:b.y};}
export function calibrationFrom(a,b,length,unit){
 const span=worldDistance(a,b),meters=length*METERS_PER_UNIT[unit],metersPerUnit=meters/span;
 if(!(span>=.01&&span<=1e8&&Number.isFinite(length)&&length>0&&metersPerUnit>=1e-12&&metersPerUnit<=1e8&&meters<=1e9&&validOrigin(a)))return null;
 return {metersPerUnit,origin:{...a}};
}
function validOrigin(p){return Number.isFinite(p?.x)&&Math.abs(p.x)<=1e9&&Number.isFinite(p?.y)&&Math.abs(p.y)<=1e9;}
// Keep the existing persisted scene-unit cellSize for backward compatibility.
// A measured reference and a visual grid cell are independently specified.
export function calibrationWithGrid(calibration,length,unit,origin=calibration?.origin){
 const meters=length*METERS_PER_UNIT[unit],cellSize=meters/calibration?.metersPerUnit;
 if(!(Number.isFinite(length)&&length>0&&cellSize>=.01&&cellSize<=1e8&&meters<=1e9&&validOrigin(origin)&&calibration.metersPerUnit>=1e-12&&calibration.metersPerUnit<=1e8))return null;
 return {metersPerUnit:calibration.metersPerUnit,cellSize,origin:{...origin}};
}
export function rulerLabel(world,settings,gm){return settings.calibration?.metersPerUnit>0?formatDistance(world,settings):gm?'Масштаб не задан · «Масштаб»':'Масштаб не задан ведущим';}
export function gridPresentation(state,wizard,override){
 const settings=settingsOf(state),key=`${state?.id}/${state?.scene?.id}/${!!settings.gridHidden}`;
 if(wizard?.step===3){const calibration=calibrationWithGrid(wizard.calibration,Number(wizard.gridLength),wizard.gridUnit,wizard.origin);return {settings:calibration?{...settings,calibration}:settings,visible:!!calibration&&wizard.gridVisible,key,preview:true};}
 return {settings,visible:override?.key===key?override.visible:!settings.gridHidden,key};
}
export function gridSpec(settings){const c=settings?.calibration;return c?.cellSize>0?{step:c.cellSize,x:c.origin.x,y:c.origin.y}:{step:100,x:0,y:0};}
const MAX_PENDING=64, SEND_MS=60, MAX_POINTS=48, LASER_TTL=1100, RULER_TTL=3200;
const distance=(a,b)=>Math.hypot(b.x-a.x,b.y-a.y);
const samePoint=(a,b)=>a.x===b.x&&a.y===b.y;
const stamp=()=>performance.now();
const el=(tag,attrs={},text='')=>{const node=document.createElement(tag);for(const [k,v] of Object.entries(attrs)){if(k==='class')node.className=v;else node.setAttribute(k,v);}node.textContent=text;return node;};
function button(text,title,onClick){const b=el('button',{type:'button',title},text);b.onclick=onClick;return b;}
const TOOL_ICONS={
 ruler:'M4 17 17 4l3 3L7 20z M13 8l2 2m-5 1 2 2m-5 1 2 2',
 cursor:'M5 3l14 11-7 1-3 6L5 3Z',
 hand:'M8 13V6a1.5 1.5 0 0 1 3 0v5-7a1.5 1.5 0 0 1 3 0v7-5a1.5 1.5 0 0 1 3 0v6-3a1.5 1.5 0 0 1 3 0v7a6 6 0 0 1-6 6h-1c-2 0-3-1-4-3l-5-6a1.5 1.5 0 0 1 2-2l2 2Z',
 laser:'M3 4l3-3 8 8-3 3z M2 5l2 2 M12 11l2 2 M15 14l3 3 M20 19h.1 M20 18a1 1 0 1 1 0 2 1 1 0 0 1 0-2Z',
 pen:'M9 15 18 4a1.4 1.4 0 0 1 2 2l-9 11m0 0a3 3 0 0 1-3 3H4c1-1 1-2 2-4a3 3 0 0 1 5 1Z',
 scale:'M4 9V4h5m6 0h5v5M4 15v5h5m6 0h5v-5M8 16l8-8m-5 0h5v5',
 initiative:'M10 6h10M10 12h10M10 18h10M5 5v14m-2-2 2 2 2-2',
 areas:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Zm-5 0a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z',
 movement:'M4 8h15m-4-4 4 4-4 4m5 4H5m4-4-4 4 4 4',
};
function toolButton(icon,label,title,onClick){
 const tool=button('',title,onClick);
 tool.setAttribute('aria-label',label);
 tool.innerHTML=`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${TOOL_ICONS[icon]}"/></svg>`;
 return tool;
}
function unitSelect(label){const select=el('select',{'aria-label':label});for(const [value,name] of UNIT_OPTIONS)select.append(el('option',{value},name));return select;}
function promptNumber(title,value){const input=window.prompt(title,String(value??''));if(input===null)return null;if(!input.trim())return NaN;return Number(input.replace(',','.'));}
function lineLabel(ctx,a,b,text,scale,color=paint.text){
 const mid={x:(a.x+b.x)/2,y:(a.y+b.y)/2};ctx.save();ctx.strokeStyle=color;ctx.fillStyle=color;ctx.lineWidth=1.5/scale;ctx.beginPath();ctx.moveTo(a.x,a.y);ctx.lineTo(b.x,b.y);const len=distance(a,b)||1,nx=-(b.y-a.y)/len*5/scale,ny=(b.x-a.x)/len*5/scale;for(const p of [a,b]){ctx.moveTo(p.x-nx,p.y-ny);ctx.lineTo(p.x+nx,p.y+ny);}ctx.stroke();ctx.font=`${12/scale}px system-ui`;ctx.textAlign='center';ctx.textBaseline='middle';const w=ctx.measureText(text).width+12/scale;ctx.fillStyle=paint.panel+'ed';ctx.fillRect(mid.x-w/2,mid.y-10/scale,w,20/scale);ctx.fillStyle=color;ctx.fillText(text,mid.x,mid.y);ctx.restore();
}
export function drawDimensionGuides(ctx,camera,state,floorId,token,element){
 const settings=settingsOf(state);if(!settings.calibration?.metersPerUnit)return;
 const scale=camera.scale,offset=24/scale;
 if(token?.floorId===floorId){const h=token.size/2,x=token.x,y=token.y,txt=formatDistance(token.size,settings);lineLabel(ctx,{x:x-h,y:y+h+offset},{x:x+h,y:y+h+offset},txt,scale,paint.accent);lineLabel(ctx,{x:x+h+offset,y:y-h},{x:x+h+offset,y:y+h},txt,scale,paint.accent);}
 if(element?.floorId===floorId&&element.transform){const t=element.transform,theta=t.rotation*Math.PI/180,c=Math.cos(theta),s=Math.sin(theta),center={x:t.x+t.width/2,y:t.y+t.height/2};const p=(x,y)=>({x:center.x+x*c-y*s,y:center.y+x*s+y*c});const w=t.width/2,h=t.height/2;lineLabel(ctx,p(-w,h+offset),p(w,h+offset),formatDistance(t.width,settings),scale,paint.accent);lineLabel(ctx,p(w+offset,-h),p(w+offset,h),formatDistance(t.height,settings),scale,paint.accent);}
}
export function inkBounds(ink){let left=Infinity,top=Infinity,right=-Infinity,bottom=-Infinity;for(const p of ink.points){left=Math.min(left,p.x);top=Math.min(top,p.y);right=Math.max(right,p.x);bottom=Math.max(bottom,p.y);}const r=ink.width/2;return {left:left-r,top:top-r,right:right+r,bottom:bottom+r};}
export function intersectsInk(bounds,view){return bounds.left<=view.right&&bounds.right>=view.left&&bounds.top<=view.bottom&&bounds.bottom>=view.top;}
function drawInk(ctx,ink,preview=false){const points=ink.points;if(!points.length)return;ctx.save();ctx.globalCompositeOperation=ink.erase&&!preview?'destination-out':'source-over';ctx.strokeStyle=ctx.fillStyle=ink.erase?(preview?'#ffffff66':'#000'):ink.color;ctx.lineWidth=ink.width;ctx.lineCap='round';ctx.lineJoin='round';ctx.beginPath();ctx.moveTo(points[0].x,points[0].y);let moved=false;for(let i=1;i<points.length;i++){ctx.lineTo(points[i].x,points[i].y);moved ||= !samePoint(points[0],points[i]);}if(moved)ctx.stroke();else{ctx.beginPath();ctx.arc(points[0].x,points[0].y,ink.width/2,0,Math.PI*2);ctx.fill();}ctx.restore();}

// Keep a dismissed warning closed while the same overload persists. A new
// scene/floor or a return below the threshold re-arms it.
export class SceneLoadWarning {
 constructor(node){this.node=node;this.update('',false);}
 update(scope,active){
  if(scope!==this.scope||!active)this.dismissed=false;
  this.scope=scope;
  this.node.hidden=!active||this.dismissed;
 }
 dismiss(){this.dismissed=true;this.node.hidden=true;}
}
const SCENE_ELEMENT_WARNING_COUNT=100000;

export class MapToolsRuntime{
 constructor({dock,board,combatSettingsMount,tokenEffectControl,getState,getCamera,getFloor,getSelected,isGM,send,queue,toast,changed,beforeActivate,resetGridPreference=()=>{},editAreaDefinition=()=>{},editAreaAction=()=>{}}){
  Object.assign(this,{board,getState,getCamera,getFloor,getSelected,isGM,send,queue,toast,changed,beforeActivate,resetGridPreference,editAreaDefinition,editAreaAction});this.wizard=null;this.mode='';this.color=INK_COLORS[0];this.width=6;this.eraserWidth=24;this.batches=[];this.pending=new Map();this.remote=new Map();this.sequence=0;this.nonce=Array.from(crypto.getRandomValues(new Uint32Array(2)),n=>n.toString(36)).join('-');this.inkDirty=true;this.transientDirty=true;this.context=null;this.lastSync=0;this.ready=false;
  this.inkCanvas=el('canvas',{class:'map-ink-canvas','aria-hidden':'true'});this.transientCanvas=el('canvas',{class:'map-transient-canvas','aria-hidden':'true'});board.after(this.inkCanvas,this.transientCanvas);this.inkCtx=this.inkCanvas.getContext('2d');this.transientCtx=this.transientCanvas.getContext('2d');this.releaseSurface(this.inkCanvas);this.releaseSurface(this.transientCanvas);
  this.buildUI(dock,tokenEffectControl);
  this.buildCombatSettings(combatSettingsMount);
  const warnings=el('div',{class:'scene-load-warnings'});
  const makeWarning=text=>{
   const node=el('div',{class:'scene-load-warning'}),warning=new SceneLoadWarning(node);
   node.append(el('span',{role:'status'},text),button('×','Закрыть предупреждение',()=>warning.dismiss()));
   warnings.append(node);return warning;
  };
  this.inkWarning=makeWarning('На этаже слишком много рисунков. Игра может тормозить или зависать. Ведущий может очистить холст.');
  this.elementWarning=makeWarning('На сцене очень много изображений (более 100 000). Игра может тормозить или зависать.');
  board.parentElement.append(warnings);
 }
 updateSceneElementWarning(count){const state=this.getState();this.elementWarning.update(state?`${state.id}/${state.scene.id}`:'',count>SCENE_ELEMENT_WARNING_COUNT);}
 buildUI(dock,tokenEffectControl){
  this.root=el('div',{class:'map-tools-root'});
  this.root.hidden=true;
  this.panels=el('div',{class:'map-tools-panels'});
  const strip=el('div',{class:'map-tools-strip',role:'group','aria-label':'Инструменты карты'});
  this.root.append(this.panels,strip);
  dock.append(this.root);
  this.combatHUD=new CombatHUD({parent:this.board.parentElement,getState:this.getState,isGM:this.isGM,complete:()=>this.finishTurn(),openTracker:()=>{this.tracker.hidden=false;this.initiativeButton.setAttribute('aria-expanded','true');}});
  this.buttons={};
  for(const [mode,label,title] of [
   ['cursor','Курсор','Курсор — выделение (V)'],
   ['hand','Ладонь','Ладонь — токены и перемещение камеры (H)'],
   ['ruler','Линейка','Линейка — измерить расстояние'],
   ['laser','Указатель','Лазерный указатель'],
   ['pen','Кисть','ЛКМ — рисовать, ПКМ — стирать'],
  ]){
   const tool=toolButton(mode,label,title,()=>this.activate(mode));
   this.buttons[mode]=tool;
   strip.append(tool);
  }
  this.settingsButton=toolButton('scale','Масштаб','Масштаб и разрешения',()=>{
   if(this.wizard){this.deactivate();this.config.hidden=true;}
   else this.config.hidden=!this.config.hidden;
   this.refreshUI();this.changed();
  });
  this.initiativeButton=toolButton('initiative','Пошаговый режим','Пошаговый режим',()=>{
   this.tracker.hidden=!this.tracker.hidden;
   this.initiativeButton.setAttribute('aria-expanded',String(!this.tracker.hidden));
  });
  this.initiativeButton.dataset.initiativeToggle='';
  this.initiativeButton.setAttribute('aria-expanded','false');
  this.areasButton=toolButton('areas','Области','Области воздействия на сцене',()=>{
   this.areaPanel.hidden=!this.areaPanel.hidden;
   this.refreshUI();
  });
  strip.append(this.settingsButton,this.initiativeButton,this.areasButton);
  this.areaPanel=el('div',{class:'map-tool-panel map-initiative map-area-panel'});
  this.areaPanel.hidden=true;
  this.panels.append(this.areaPanel);
  this.buildManualAreaUI();
  this.areaList=el('div',{class:'map-area-list'});this.areaPanel.append(el('strong',{},'Области воздействия'),this.manualAreaForm,this.areaGeometryForm,this.areaList);
  this.brush=el('div',{class:'map-tool-panel map-brush-panel'});this.brush.hidden=true;this.panels.append(this.brush);this.swatches=el('div',{class:'map-swatches'});const palette=el('div',{class:'map-brush-palette'});
  const close=button('×','Закрыть кисть',()=>{this.deactivate();this.refreshUI();this.board.focus();});
  close.setAttribute('aria-label','Закрыть кисть');
  palette.append(this.swatches,close);this.brush.append(palette);
  for(const color of INK_COLORS){const b=button('',color,()=>{this.color=color;this.refreshBrush();});b.style.background=color;b.dataset.color=color;b.setAttribute('aria-label',`Цвет ${color}`);this.swatches.append(b);}
  for(const [field,title,key] of [['width','Кисть','ЛКМ'],['eraserWidth','Ластик','ПКМ']]){
   const label=el('label',{},title),slider=el('input',{type:'range',min:'2',max:'60',step:'1','aria-label':'Размер · '+title});
   const output=el('output');
   slider.value=output.value=String(this[field]);
   slider.oninput=()=>{this[field]=Number(slider.value);output.value=slider.value;};
   label.append(slider,output,el('span',{},key));this.brush.append(label);
  }
  this.config=el('div',{class:'map-tool-panel map-tool-config'});this.config.hidden=true;this.panels.append(this.config);this.scaleText=el('div',{class:'map-scale-status'});this.config.append(this.scaleText);
  this.unit=unitSelect('Единица отображения расстояний');this.unit.onchange=()=>this.patch({unit:this.unit.value});const unitLabel=el('label',{},'Единица отображения расстояний');unitLabel.append(this.unit);this.config.append(unitLabel);
  this.calibrate=button('Задать масштаб','Открыть мастер настройки масштаба',()=>this.startWizard());this.configureGrid=button('Настроить сетку','Изменить размер и положение сетки без перекалибровки',()=>this.startWizard(true));this.resetScale=button('Сбросить масштаб','Удалить калибровку',()=>{if(confirm('Сбросить масштаб сцены?'))this.patch({calibration:{metersPerUnit:0,cellSize:0,origin:{x:0,y:0}}});});this.config.append(this.calibrate,this.configureGrid,this.resetScale);
  this.buildWizard();
  this.rulerHelp=el('div',{class:'map-tool-panel map-ruler-help'});this.rulerHelp.hidden=true;this.rulerHelpText=el('div');this.rulerHelpAction=button('Задать масштаб','Открыть мастер настройки масштаба',()=>this.startWizard());this.rulerHelp.append(this.rulerHelpText,this.rulerHelpAction);this.panels.append(this.rulerHelp);
  const checkbox=(name,action)=>{const label=el('label',{class:'map-check'}),input=el('input',{type:'checkbox'});input.onchange=()=>action(input.checked);label.append(input,document.createTextNode(name));this.config.append(label);return input;};
  this.config.append(el('strong',{},'Пространственные механики'));
  this.obstacleChecks={};
  const checks={collisions:'Коллизии препятствий',fieldOfView:'Поле зрения',spatialActions:'Пространственные действия',
   fogOfWar:'Туман войны · запоминать исследованную карту',hideOutsideVision:'Полностью скрывать карту вне поля зрения',strictVisionPrediction:'Строгая предикция FOV'};
  for(const [key,name] of Object.entries(checks))this.obstacleChecks[key]=checkbox(name,v=>{
   const state=this.getState();
   if(!state||!this.isGM())return;
   const settings={...state.obstacleSettings,[key]:v};
   if(!this.queue('setObstacleSettings',{obstacleSettings:settings,expectedObstacleSettingsRevision:state.obstacleSettingsRevision||0}))this.refreshUI();
   else for(const input of Object.values(this.obstacleChecks))input.disabled=true;
  });
  this.resetFog=button('Сбросить разведку','Очистить исследованную карту у всех игроков этой сцены',()=>{
   const state=this.getState();
   if(!this.isGM()||!state?.obstacleSettings?.fogOfWar||!confirm('Очистить разведку всех игроков на всех этажах этой сцены?'))return;
   if(this.queue('resetFog',{expectedObstacleSettingsRevision:state.obstacleSettingsRevision||0}))this.resetFog.disabled=true;
  });
  this.config.append(this.resetFog);
  this.obstacleScaleHelp=el('small',{},'Для FOV и пространственных действий сначала задайте масштаб.');this.config.append(this.obstacleScaleHelp);
  this.ignoreObstacleMovement=checkbox('Игнорировать препятствия при движении ГМа',()=>{});
  this.blockDraw=checkbox('Запретить игрокам рисование и ластик',v=>this.patch({blockDrawing:v}));this.blockLaser=checkbox('Запретить игрокам указатель',v=>this.patch({blockLaser:v}));this.defaultSize=button('Стандартный токен','Пропорционально изменить размеры всех токенов сцены',()=>{const settings=settingsOf(this.getState()),value=promptNumber(`Стандартный диаметр токена (${UNIT_LABEL[settings.unit]})`,physicalDistance(settings.defaultTokenSize,settings));if(value===null)return;const size=worldSize(value,settings);if(!validTokenSize(size))return this.toast(`Допустимый диапазон: ${formatDistance(MIN_TOKEN_SIZE,settings)} – ${formatDistance(MAX_TOKEN_SIZE,settings)}`);this.patch({defaultTokenSize:size});});this.config.append(this.defaultSize);
  this.clearInk=button('Очистить рисунки','Удалить все рисунки текущего этажа',()=>{if(confirm('Удалить все рисунки и историю рисования на текущем этаже? Отменить очистку нельзя.'))this.event({kind:'clear'});});this.config.append(this.clearInk);
  this.tracker=el('div',{class:'map-tool-panel map-initiative'});this.tracker.hidden=true;this.panels.append(this.tracker);if(tokenEffectControl)this.tracker.append(tokenEffectControl);this.roundLabel=el('strong');this.tracker.append(this.roundLabel);this.list=el('div',{class:'map-initiative-list'});this.tracker.append(this.list);this.gmTracker=el('div',{class:'map-initiative-controls'});this.tracker.append(this.gmTracker);
  this.addSelected=button('Добавить выбранный токен','Задать инициативу выбранному токену',()=>{const t=this.getSelected();if(!t)return;const entry=this.getState()?.initiative?.entries?.find(e=>e.tokenId===t.id);this.editScore(t.id,t.name,entry?.score??0);});this.gmTracker.append(this.addSelected);
  this.previous=button('Предыдущий','Предыдущий ход',()=>this.initiative({operation:'previous'}));
  this.next=button('Начать бой','Начать бой или завершить текущий ход',()=>this.getState()?.initiative?.inCombat?this.finishTurn():this.initiative({operation:'start'}));
  this.endCombat=button('Завершить бой','Перейти к реальному времени',()=>this.initiative({operation:'end'}));
  this.clearCombat=button('Очистить','Очистить список инициативы',()=>{if(confirm('Очистить список инициативы?'))this.initiative({operation:'clear'});});
  this.trackerChecks=this.steppedChecksButton();
  this.gmTracker.append(this.trackerChecks,this.previous,this.next,this.endCombat,this.clearCombat);
  this.adminMovement=toolButton('movement','Административное перемещение без расхода','Административное перемещение без расхода',()=>{this.adminMoving=!this.adminMoving;this.refreshMovementControls();});
  strip.append(this.adminMovement);
  this.physicalLabel=el('label',{},'Диаметр выбранного токена');this.physicalInput=el('input',{type:'number',step:'any',min:'0','aria-label':'Диаметр выбранного токена'});this.physicalInput.disabled=true;this.physicalLabel.append(this.physicalInput);this.defaultSize.after(this.physicalLabel);this.physicalLabel.hidden=true;
  this.physicalInput.onchange=()=>{const t=this.getSelected(),settings=settingsOf(this.getState()),size=worldSize(Number(this.physicalInput.value),settings);if(!t||!this.isGM()||!this.physicalInput.value||!validTokenSize(size)){this.toast('Недопустимый размер токена');this.refreshToken(true);return;}const control=document.getElementById('tokenSize');control.value=String(size);control.dispatchEvent(new Event('input',{bubbles:true}));control.dispatchEvent(new Event('change',{bubbles:true}));this.changed();};
  document.getElementById('tokenSize').addEventListener('input',()=>this.refreshToken());
 }
 steppedChecksButton(){
  const control=button('Пошаговые проверки','Останавливаться перед каждым этапом броска',()=>{
   const mode=this.getState()?.initiative?.actionRollMode;
   this.setCombatOption('actionRollMode',mode==='manual'?'automatic':'manual');
  });
  control.setAttribute('aria-label','Пошаговые проверки');
  return control;
 }
 buildCombatSettings(mount){
  this.pendingCombatOptions={};
  this.combatSettingsUnavailable=el('p',{class:'muted'},'Откройте сцену, чтобы изменить настройки боя.');
  this.combatSettingsContent=el('div',{class:'combat-config-body',hidden:''});
  this.settingsChecks=this.steppedChecksButton();
  const indicator=el('label',{class:'combat-config-field'});
  this.turnIndicator=el('select');
  for(const [value,name] of [['none','Нет'],['highlight','Подсветка'],['arrow','Стрелочка']])this.turnIndicator.append(el('option',{value},name));
  this.turnIndicator.onchange=()=>this.setCombatOption('turnIndicator',this.turnIndicator.value);
  indicator.append(el('span',{},'Показать, кто ходит'),this.turnIndicator);
  const setSeconds=(op,label,current,min)=>{
   const value=promptNumber(label,current);
   if(value===null)return;
   if(!Number.isFinite(value)||value<min||value>86400||Math.abs(value*1000-Math.round(value*1000))>1e-7)return this.toast(`Введите от ${min} до 86400 секунд с точностью до миллисекунды`);
   this.initiative({operation:op,roundSeconds:value});
  };
  this.duration=button('Ход','Длительность хода для эффектов',()=>setSeconds('duration','Длительность хода в секундах',this.getState()?.initiative?.roundSeconds||6,0.001));
  this.interval=button('Вне боя','Интервал периодических эффектов кампании',()=>setSeconds('interval','Интервал вне боя в секундах',(this.getState()?.initiative?.realIntervalMs||6000)/1000,1));
  this.effectTime=button('Время эффектов','Включить или выключить учёт времени в кампании',()=>this.initiative({operation:'effectTime',effectTimeDisabled:!this.getState()?.initiative?.effectTimeDisabled}));
  this.movementEnabled=button('Лимит движения','Настройка кампании: ограничивать перемещение в бою',()=>this.setMovementPolicy('disabled'));
  this.movementOutside=button('Только свой ход','Настройка кампании: разрешать движение вне своего хода',()=>this.setMovementPolicy('allowOutsideTurn'));
  this.movementSingle=button('Несколько отрезков','Настройка кампании: один прямой отрезок за ход',()=>this.setMovementPolicy('singleSegment'));
  const time=el('section',{class:'combat-config-section'}),timeControls=el('div',{class:'map-initiative-controls'});
  timeControls.append(this.duration,this.interval,this.effectTime);time.append(el('h3',{},'Время'),timeControls);
  this.movementSettings=el('section',{class:'combat-config-section'});
  const movementControls=el('div',{class:'map-initiative-controls'});
  movementControls.append(this.movementEnabled,this.movementOutside,this.movementSingle);
  this.movementSettings.append(el('h3',{},'Перемещение'),movementControls);
  const rules=el('div');
  this.combatSettings=new CombatSettingsPanel({mount:rules,save:settings=>this.initiative({operation:'combatSettings',combatSettings:settings})});
  this.combatSettingsContent.append(this.settingsChecks,indicator,time,this.movementSettings,
   el('p',{class:'muted'},'Стоимость действий и восстановление ресурсов изменяются вне боя.'),rules);
  mount.append(this.combatSettingsUnavailable,this.combatSettingsContent);
 }
 buildWizard(){
  this.wizardPanel=el('section',{class:'map-tool-panel map-scale-wizard','aria-label':'Мастер настройки масштаба'});this.wizardPanel.hidden=true;this.panels.append(this.wizardPanel);
  const head=el('div',{class:'map-wizard-head'});this.wizardProgress=el('span',{class:'map-wizard-progress'});const close=button('×','Отмена (Esc)',()=>this.cancelWizard());close.setAttribute('aria-label','Отменить настройку');head.append(this.wizardProgress,close);
  this.wizardTitle=el('strong',{class:'map-wizard-title'});this.wizardText=el('p');this.wizardFields=el('div',{class:'map-wizard-fields'});
  this.wizardLengthLabel=el('label',{for:'mapWizardLength'});this.wizardLength=el('input',{id:'mapWizardLength',type:'number',step:'any',min:'0',inputmode:'decimal'});this.wizardUnit=unitSelect('Единица длины');const inputs=el('div',{class:'map-wizard-inputs'});inputs.append(this.wizardLength,this.wizardUnit);this.wizardFields.append(this.wizardLengthLabel,inputs);
  this.wizardGridOptions=el('div',{class:'map-wizard-grid-options'});const visibility=el('label',{class:'map-check'});this.wizardVisible=el('input',{type:'checkbox'});visibility.append(this.wizardVisible,document.createTextNode('Показывать сетку по умолчанию'));this.wizardGridHint=el('p',{},'Щёлкните на карте, чтобы совместить угол клетки с существующей сеткой. Для перемещения карты используйте среднюю кнопку мыши.');this.wizardGridOptions.append(visibility,this.wizardGridHint);this.wizardFields.append(this.wizardGridOptions);
  this.wizardMessage=el('div',{class:'map-wizard-message','aria-live':'polite'});const actions=el('div',{class:'map-wizard-actions'});this.wizardBack=button('Назад','Предыдущий шаг',()=>this.wizardBackStep());this.wizardNext=button('Далее','Продолжить',()=>this.wizardNextStep());this.wizardNext.className='map-wizard-primary';const cancel=button('Отмена','Отменить настройку (Esc)',()=>this.cancelWizard());actions.append(cancel,this.wizardBack,this.wizardNext);
  this.wizardPanel.append(head,this.wizardTitle,this.wizardText,this.wizardFields,this.wizardMessage,actions);
  this.wizardLength.oninput=()=>this.updateWizardInput();this.wizardUnit.onchange=()=>this.updateWizardInput();this.wizardVisible.onchange=()=>this.updateWizardInput();
  this.wizardPanel.addEventListener('keydown',e=>{if(e.key==='Enter'&&e.target===this.wizardLength&&!e.isComposing){e.preventDefault();this.wizardNextStep();}});
 }
 areaPolicyControls(field){return {actions:field('Категории действий (ID блокирует, !ID пропускает)',el('input',{type:'text'})),actorEffects:field('Эффекты на исполнителя (ID через запятую)',el('input',{type:'text'})),targetEffects:field('Эффекты на цель (ID через запятую)',el('input',{type:'text'})),crossingEffects:field('Эффекты пересечения',el('div')),publicPreview:field('Публичная подсказка прицеливания',el('input',{type:'checkbox'}))};}
 fillAreaPolicy(controls,p={}){if(!controls)return;controls.actions.value=Object.entries(p.actions||{}).map(([id,block])=>block?id:'!'+id).join(', ');for(const k of ['actorEffects','targetEffects'])controls[k].value=(p[k]||[]).join(', ');controls.crossingEffects.replaceChildren();controls.readCrossings=crossingEffectInputs(controls.crossingEffects,p.crossingEffects,{crossingEffects:this.getState()?.obstacleOptions?.crossingEffects||{}});controls.publicPreview.checked=!!p.publicPreview;}
 readAreaPolicy(controls){if(!controls)return {};const ids=k=>controls[k].value.split(',').map(s=>s.trim()).filter(Boolean);return {actions:Object.fromEntries(ids('actions').map(id=>id.startsWith('!')?[id.slice(1),false]:[id,true])),actorEffects:ids('actorEffects'),targetEffects:ids('targetEffects'),crossingEffects:controls.readCrossings?.()||[],publicPreview:controls.publicPreview.checked};}
 buildManualAreaUI(){
  this.manualAreaForm=el('div',{class:'map-tool-config map-area-form'});
  const field=(label,control)=>{const row=el('label',{},label);row.append(control);this.manualAreaForm.append(row);return control;};
  this.manualAreaSelect=field('Эффект',el('select',{'aria-label':'Эффект области'}));
  this.manualAreaRadius=field('Радиус (м)',el('input',{type:'number',min:'.01',step:'any',value:'3'}));
  this.manualAreaDuration=field('Длительность (с, −1 бессрочно)',el('input',{type:'number',min:'-1',step:'.001',value:'18'}));
  this.manualAreaColor=field('Цвет',areaColorSelect());
  this.manualAreaVisible=field('Показывать игрокам',el('input',{type:'checkbox',checked:''}));
  this.manualAreaVision=field('Блокировать зрение',el('input',{type:'checkbox'}));
  this.manualAreaCategory=field('Категория распространения',el('input',{type:'text',maxlength:'128'}));
  this.manualAreaIgnore=field('Игнорировать препятствия',el('input',{type:'checkbox'}));
  this.manualAreaPolicy=this.areaPolicyControls(field);
  this.manualAreaPhase=field('Срабатывание',el('select'));for(const [value,name] of [['','Из рулсета'],['immediate','Сразу при входе'],['turn_start','В начале хода'],['turn_end','В конце хода']])this.manualAreaPhase.append(el('option',{value},name));
  this.manualAreaRetain=field('Сохранять эффект после выхода',el('input',{type:'checkbox'}));
  const select=(title,choices)=>{
   const node=field(title,el('select',{'aria-label':title}));
   for(const [value,name] of choices)node.append(el('option',{value},name));
   return node;
  };
  this.auraTrigger=select('Привязка',[['','Точка карты'],['inside','Аура · пока внутри'],['enter','Аура · при входе'],['exit','Аура · при выходе'],['turn_start','Аура · в начале хода цели'],['turn_end','Аура · в конце хода цели']]);
  this.auraTrigger.multiple=true;this.auraTrigger.size=6;this.auraTrigger.title='Выберите несколько событий с Ctrl или Shift; пустой выбор — точка карты';
  this.auraTargets=select('Цели ауры',[['opposite','Игрок ↔ NPC'],['players','Игроки'],['npc','NPC'],['all','Все допустимые']]);
  this.auraIncludeSelf=field('Включая источник',el('input',{type:'checkbox'}));
  this.auraRepeat=select('Повтор на цель',[['each','Каждый раз'],['once','Один раз за срок ауры'],['interval','С интервалом']]);
  this.auraInterval=field('Интервал (с)',el('input',{type:'number',min:'.001',step:'.001',value:'6'}));
  this.auraGrant=field('Срок модификатора (с, −1 бессрочно)',el('input',{type:'number',min:'-1',step:'1',value:'6'}));
  this.auraTrigger.onchange=this.auraRepeat.onchange=()=>this.refreshAuraFields();
  this.manualAreaSource=el('div',{class:'map-tool-config'});this.manualAreaForm.append(this.manualAreaSource);
  this.manualAreaSelect.onchange=()=>this.refreshManualSource();
  this.manualAreaPlace=button('Разместить область','Выберите центр на карте',()=>this.startManualArea());this.manualAreaEdit=button('Редактировать эффект и сохранить параметры','Изменить определение в рулсете',()=>{const settings=this.manualAreaSettings();if(settings&&this.manualAreaSelect.value)this.editAreaDefinition(this.manualAreaSelect.value,settings);});this.manualAreaForm.append(this.manualAreaPlace,this.manualAreaEdit);
  this.areaGeometryForm=el('div',{class:'map-tool-config map-area-form',hidden:''});
  this.areaGeometryForm.hidden=true;
  const geometryField=(label,control)=>{const row=el('label',{},label);row.append(control);this.areaGeometryForm.append(row);return control;};
  this.areaGeometryRadius=geometryField('Радиус (м)',el('input',{type:'number',min:'.01',step:'any'}));
  this.areaGeometryCategory=geometryField('Категория распространения',el('input',{maxlength:'128'}));
  this.areaGeometryVision=geometryField('Блокировать зрение',el('input',{type:'checkbox'}));
  this.areaGeometryIgnore=geometryField('Игнорировать препятствия',el('input',{type:'checkbox'}));
  this.areaGeometryPolicy=this.areaPolicyControls(geometryField);
  this.auraDisabled=geometryField('Отключить ауру вне боя',el('input',{type:'checkbox'}));
  this.applyAreaGeometry=button('Указать центр','Применить геометрию области',()=>this.startAreaGeometry());
  this.areaGeometryForm.append(this.applyAreaGeometry,
    button('Отмена','Отменить правку области',()=>{this.areaGeometryForm.hidden=true;this.areaEdit=null;}));
 }
 editAreaGeometry(area){
  if(area.floorId!==this.getFloor()){this.toast('Перейдите на этаж области');return;}
  this.areaEdit=area;
  if(this.auraDisabled){
   this.auraDisabled.parentElement.hidden=!area.aura;
   this.auraDisabled.checked=!!area.aura?.disabled;
   this.applyAreaGeometry.textContent=area.aura?'Применить к ауре':'Указать центр';
   for(const control of [this.areaGeometryVision,...['actions','actorEffects','targetEffects','crossingEffects'].map(k=>this.areaGeometryPolicy[k])])control.parentElement.hidden=!!area.aura;
  }
  this.areaGeometryRadius.value=String(area.radiusMeters);
  this.areaGeometryCategory.value=area.spatial?.category||'';
  this.areaGeometryVision.checked=!!area.spatial?.blocksVision;
  this.areaGeometryIgnore.checked=!!area.spatial?.ignoreObstacles;
  this.fillAreaPolicy(this.areaGeometryPolicy,area.spatial);
  this.areaGeometryForm.hidden=false;
 }
 startAreaGeometry(){
  const area=this.areaEdit,radiusMeters=Number(this.areaGeometryRadius.value);
  if(!area||area.floorId!==this.getFloor()||!this.allowed('areaGeometry'))return;
  if(!(radiusMeters>0&&Number.isFinite(radiusMeters))){this.toast('Введите положительный радиус');return;}
  if(area.aura){
   const areaGeometry={revision:area.geometryRevision||0,center:area.center,radiusMeters,category:this.areaGeometryCategory.value.trim(),
    ignoreObstacles:this.areaGeometryIgnore.checked,publicPreview:this.areaGeometryPolicy.publicPreview.checked,auraDisabled:this.auraDisabled.checked};
   if(this.queue('areaGeometrySet',{areaId:area.id,areaGeometry})){this.areaEdit=null;this.areaGeometryForm.hidden=true;}
   return;
  }
  if(!this.beforeActivate())return;
  this.deactivate();
  this.areaGeometryDraft={areaId:area.id,revision:area.geometryRevision||0,radiusMeters,...area.spatial,
   category:this.areaGeometryCategory.value.trim(),blocksVision:this.areaGeometryVision.checked,ignoreObstacles:this.areaGeometryIgnore.checked,...this.readAreaPolicy(this.areaGeometryPolicy)};
  this.mode='areaGeometry';
  this.board.style.setProperty('--map-tool-cursor','crosshair');
  this.areaPanel.hidden=true;
  this.areaGeometryForm.hidden=true;
  this.board.focus();
  this.toast('Укажите центр области на карте');
  this.changed();
 }
 auraTriggers(){return this.auraTrigger?.selectedOptions?Array.from(this.auraTrigger.selectedOptions,o=>o.value).filter(Boolean):this.auraTrigger?.value?[this.auraTrigger.value]:[];}
 refreshAuraFields(){
  if(!this.auraTrigger)return;
  const triggers=this.auraTriggers(),mode=triggers.includes('inside')?'inside':triggers[0],edge=triggers.some(t=>t!=='inside');
  const periodic=this.manualOptions?.find(e=>e.id===this.manualAreaSelect.value)?.periodic;
  for(const node of [this.auraTargets,this.auraIncludeSelf])node.parentElement.hidden=!mode;
  const intervalInside=mode==='inside'&&!!periodic;
  const mixed=intervalInside&&edge;
  if(mixed&&this.auraRepeat.value==='interval')this.auraRepeat.value='each';
  this.auraRepeat.parentElement.hidden=!edge&&!intervalInside;
  for(const option of this.auraRepeat.options||[])option.disabled=(mode==='inside'&&!edge&&option.value==='once')||(mixed&&option.value==='interval');
  if(mode==='inside'&&!edge&&(!intervalInside||this.auraRepeat.value==='once'))this.auraRepeat.value='each';
  this.auraInterval.parentElement.hidden=!mixed&&((!edge&&!intervalInside)||this.auraRepeat.value!=='interval');
  this.auraInterval.min=mode==='inside'?'.25':'.001';
  this.auraGrant.parentElement.hidden=!edge||!!periodic;
  for(const node of [this.manualAreaVision,this.manualAreaRetain,...['actions','actorEffects','targetEffects','crossingEffects'].map(k=>this.manualAreaPolicy[k])])node.parentElement.hidden=!!mode;
  this.manualAreaPhase.parentElement.hidden=edge||intervalInside&&this.auraRepeat.value==='interval';
  this.manualAreaPlace.textContent=mode?'Привязать к выбранному токену':'Разместить область';
  this.manualAreaPlace.title=mode?'Выберите персонажа на текущем этаже':'Выберите центр на карте';
 }
 refreshManualSource(){
  const effect=(this.manualOptions||[]).find(e=>e.id===this.manualAreaSelect.value),same=this.manualEffectID===effect?.id,values=same?new Map((this.manualSourceInputs||[]).map(([k,input])=>[k,input.value])):new Map();
  const defaults=effect?.defaults||{},defaultsKey=JSON.stringify(defaults);
  if(!same||this.manualDefaultsKey!==defaultsKey){this.manualAreaRadius.value=String(defaults.radiusMeters??3);this.manualAreaDuration.value=String(defaults.durationMs===-1?-1:(defaults.durationMs??18000)/1000);this.manualAreaColor.value=areaColor(defaults.color);this.manualAreaVisible.checked=defaults.visible!==false;this.manualAreaPhase.value=defaults.tickAt||'';this.manualAreaRetain.checked=!!defaults.retainOnExit;}
  if(this.manualAreaVision&&(!same||this.manualDefaultsKey!==defaultsKey)){
   this.manualAreaVision.checked=!!defaults.blocksVision;
   this.manualAreaCategory.value=defaults.category||'';
   this.manualAreaIgnore.checked=!!defaults.ignoreObstacles;
   this.fillAreaPolicy(this.manualAreaPolicy,defaults);
   if(this.auraTrigger){
    const a=defaults.aura;
    const triggers=a?.triggers||[a?.trigger||''];for(const option of this.auraTrigger.options||[])option.selected=triggers.includes(option.value);this.auraTargets.value=a?.targets||'all';this.auraIncludeSelf.checked=!!a?.includeSelf;
    this.auraRepeat.value=a?.repeat||(a?.intervalMs?'interval':'each');this.auraInterval.value=String((a?.intervalMs||6000)/1000);this.auraGrant.value=String(a?.grantSeconds||6);
    this.refreshAuraFields();
   }
  }
  this.manualEffectID=effect?.id;this.manualDefaultsKey=defaultsKey;this.manualAreaSource.replaceChildren();this.manualSourceInputs=[];this.manualAreaPhase.disabled=!effect?.periodic;if(!effect?.periodic)this.manualAreaPhase.value='';
  for(const key of effect?.sourceKeys||[]){const row=el('label',{},key),input=el('input',{type:'text',placeholder:'Число, true/false или текст'});input.value=values.get(key)||'';row.append(input);this.manualAreaSource.append(row);this.manualSourceInputs.push([key,input]);}
 }
 refreshManualOptions(options){
  if(this.manualOptions!==options){const signature=JSON.stringify(options||[]);this.manualOptions=options;if(signature!==this.manualOptionsKey){this.manualOptionsKey=signature;const before=this.manualAreaSelect.value;this.manualAreaSelect.replaceChildren();for(const effect of options||[])this.manualAreaSelect.append(el('option',{value:effect.id},effect.name));if((options||[]).some(e=>e.id===before))this.manualAreaSelect.value=before;this.refreshManualSource();}}
  this.manualAreaPlace.disabled=!this.manualAreaSelect.value||!this.allowed('area');this.manualAreaEdit.disabled=!this.manualAreaSelect.value;
 }
 manualAreaSettings(){
  const radiusMeters=Number(this.manualAreaRadius.value),seconds=Number(this.manualAreaDuration.value),durationMs=seconds===-1?-1:Math.round(seconds*1000);
  if(!Number.isFinite(radiusMeters)||radiusMeters<=0||!this.manualAreaDuration.value||!(durationMs===-1&&seconds===-1||durationMs>0&&Number.isSafeInteger(durationMs)&&durationMs<=9223372036854)){this.toast('Введите положительный радиус и длительность либо −1');return null;}
  const defaults=(this.manualOptions||[]).find(e=>e.id===this.manualAreaSelect.value)?.defaults||{};
  const settings={radiusMeters,durationMs,color:areaColor(this.manualAreaColor.value),visible:this.manualAreaVisible.checked,tickAt:this.manualAreaPhase.value,retainOnExit:this.manualAreaRetain.checked};
  if(this.manualAreaVision?.checked)settings.blocksVision=true;
  if(this.manualAreaCategory?.value.trim())settings.category=this.manualAreaCategory.value.trim();
  if(this.manualAreaIgnore?.checked)settings.ignoreObstacles=true;
  if(this.manualAreaPolicy)Object.assign(settings,this.readAreaPolicy(this.manualAreaPolicy));
  else for(const key of ['actions','actorEffects','targetEffects','crossingEffects','publicPreview'])if(defaults[key]!=null)settings[key]=defaults[key];
  const triggers=this.auraTriggers();
  if(triggers.length){
   const inside=triggers.includes('inside'),edge=triggers.some(t=>t!=='inside'),periodic=!!this.manualOptions.find(e=>e.id===this.manualAreaSelect.value)?.periodic,mixed=inside&&edge,repeat=mixed?(this.auraRepeat.value==='once'?'once':'each'):(edge||periodic&&this.auraRepeat.value==='interval'?this.auraRepeat.value:'each');
   if(inside&&edge&&!periodic){this.toast('Комбинация inside требует периодического эффекта');return null;}
   const aura={...(triggers.length===1?{trigger:triggers[0]}:{triggers}),targets:this.auraTargets.value,includeSelf:this.auraIncludeSelf.checked,repeat,disabled:!!defaults.aura?.disabled};
   for(const key of ['combat','outside','continuation','limit','priority']){
    if(defaults.aura?.[key]!==undefined)aura[key]=defaults.aura[key];
   }
   if(mixed||repeat==='interval'){
    aura.intervalMs=Math.round(Number(this.auraInterval.value)*1000);
    if(!(Number.isSafeInteger(aura.intervalMs)&&aura.intervalMs>0)){this.toast('Введите интервал в секундах');return null;}
    if(inside&&aura.intervalMs<250){this.toast('Минимальный интервал inside-ауры — 0,25 с');return null;}
   }
   if(inside&&aura.intervalMs>0){
    settings.tickAt='';if(!mixed)delete aura.limit;delete aura.continuation;
    if(aura.combat==='manual')aura.combat='auto';if(aura.outside==='start_combat')aura.outside='auto';
   }
   if(edge){
    settings.tickAt='';
    if(!this.manualOptions.find(e=>e.id===this.manualAreaSelect.value)?.periodic){
     aura.grantSeconds=Number(this.auraGrant.value);
     if(!Number.isSafeInteger(aura.grantSeconds)||!(aura.grantSeconds>0||aura.grantSeconds===-1)){this.toast('Введите целый срок эффекта в секундах или −1');return null;}
    }
   }
   for(const key of ['actions','actorEffects','targetEffects','crossingEffects'])delete settings[key];
   settings.blocksVision=false;settings.retainOnExit=false;settings.aura=aura;
  }else if(defaults.aura)settings.aura=null;
  return settings;
 }
 startManualArea(){
  if(!this.allowed('area')||!this.manualAreaSelect.value)return;
  const settings=this.manualAreaSettings(),sourceFields={};if(!settings)return;
  for(const [key,input] of this.manualSourceInputs||[]){const raw=input.value.trim();if(!raw){this.toast(`Введите ${key}`);return;}let v;try{v=JSON.parse(raw);}catch{v=raw;}if(typeof v==='number'&&!Number.isSafeInteger(v)||!['number','string','boolean'].includes(typeof v)){this.toast(`Недопустимый параметр ${key}`);return;}sourceFields[key]=v;}
  if(settings.aura){
   const t=this.getSelected();
   if(!t?.characterInstanceId||t.floorId!==this.getFloor()){this.toast('Выберите токен персонажа на текущем этаже');return;}
   const manualArea={effectId:this.manualAreaSelect.value,...settings,sourceFields,anchorTokenId:t.id,center:{x:t.x,y:t.y},floorId:t.floorId};
   if(this.queue('areaCreate',{manualArea})){this.areaPanel.hidden=true;this.board.focus();this.changed();}
   return;
  }
  if(!this.beforeActivate())return;this.deactivate();this.manualAreaDraft={effectId:this.manualAreaSelect.value,...settings,sourceFields};this.mode='area';this.board.style.setProperty('--map-tool-cursor','crosshair');this.areaPanel.hidden=true;this.board.focus();this.toast('Выберите центр области на карте. Esc — отмена.');this.changed();
 }
 startWizard(gridOnly=false){
  if(!this.allowed('calibrate')||!this.beforeActivate())return;
  const settings=settingsOf(this.getState()),old=settings.calibration,calibrated=old?.metersPerUnit>0;
  if(gridOnly&&!calibrated)return;
  this.deactivate();this.mode='calibrate';const unit=settings.unit||'m';
  const oldLength=calibrated?physicalDistance(old.cellSize,settings):null;
  this.wizard={step:gridOnly?3:1,gridOnly,reference:null,referenceLength:'',referenceUnit:unit,calibration:gridOnly?{metersPerUnit:old.metersPerUnit,origin:{...old.origin}}:null,gridLength:String(oldLength>0?Number(oldLength.toPrecision(10)):unit==='cm'?100:unit==='ft'?5:1),gridUnit:unit,origin:calibrated?{...old.origin}:null,gridVisible:!settings.gridHidden};
  this.config.hidden=true;this.board.style.setProperty('--map-tool-cursor','crosshair');this.renderWizard();this.refreshUI();if(!gridOnly)this.board.focus();
 }
 renderWizard(){
  const w=this.wizard;if(!w)return;const step=w.step;this.wizardPanel.hidden=false;this.wizardProgress.textContent=w.gridOnly?'Настройка сетки':`Шаг ${step} из 3`;
  this.wizardTitle.textContent=['','Выберите ориентир на карте','Укажите реальный размер','Настройте сетку'][step];
  this.wizardText.textContent=step===1?'Найдите на карте предмет, размер которого вам примерно известен (например, стол, кровать или дверной проём). Проведите вдоль него горизонтальный или вертикальный отрезок.':step===2?'Укажите физическую длину проведённого отрезка. Это определит масштаб всей сцены.': 'Сетка нужна только для визуального ориентира. Размер клетки и видимость сетки не влияют на измерение расстояний и перемещение персонажей.';
  this.wizardFields.hidden=step===1;this.wizardGridOptions.hidden=step!==3;this.wizardBack.hidden=step===1||w.gridOnly;this.wizardNext.hidden=step===1;this.wizardNext.textContent=step===3?'Сохранить':'Далее';
  if(step!==1){this.wizardLengthLabel.textContent=step===2?'Длина отрезка':'Длина стороны одной клетки';this.wizardLength.value=step===2?w.referenceLength:w.gridLength;this.wizardUnit.value=step===2?w.referenceUnit:w.gridUnit;this.wizardVisible.checked=w.gridVisible;}
  this.updateWizardStatus();this.transientDirty=true;this.changed();
  if(step!==1){this.wizardLength.focus();this.wizardLength.select();}
 }
 updateWizardInput(){const w=this.wizard;if(!w)return;if(w.step===2){w.referenceLength=this.wizardLength.value;w.referenceUnit=this.wizardUnit.value;}else if(w.step===3){w.gridLength=this.wizardLength.value;w.gridUnit=this.wizardUnit.value;w.gridVisible=this.wizardVisible.checked;}this.updateWizardStatus();this.transientDirty=true;this.changed();}
 updateWizardStatus(){
  const w=this.wizard;if(!w)return;let valid=false,message='Отпустите кнопку мыши, чтобы продолжить.';
  if(w.step===2){valid=!!calibrationFrom(w.reference.a,w.reference.b,Number(w.referenceLength),w.referenceUnit);message=valid?'':w.referenceLength?'Введите допустимую положительную длину.':'Введите длину и выберите единицу измерения.';}
  if(w.step===3){const c=calibrationWithGrid(w.calibration,Number(w.gridLength),w.gridUnit,w.origin);valid=!!c;message=!valid?'Введите допустимую положительную длину стороны клетки.':w.gridVisible&&c.cellSize*this.getCamera().scale<12?'Клетки слишком мелкие при текущем приближении. Увеличьте масштаб карты для предпросмотра.':'';}
  this.wizardNext.disabled=!valid;if(this.wizardMessage.textContent!==message)this.wizardMessage.textContent=message;
 }
 wizardBackStep(){const w=this.wizard;if(!w||w.gridOnly||w.step===1)return;w.step--;if(w.step===1)w.reference=null;this.renderWizard();if(w.step===1)this.board.focus();}
 wizardNextStep(){
  const w=this.wizard;if(!w||!this.allowed('calibrate')||this.wizardNext.disabled)return;
  if(w.step===2){const c=calibrationFrom(w.reference.a,w.reference.b,Number(w.referenceLength),w.referenceUnit);if(!c)return;w.calibration=c;w.origin??={...c.origin};w.step=3;this.renderWizard();return;}
  if(w.step===3){const c=calibrationWithGrid(w.calibration,Number(w.gridLength),w.gridUnit,w.origin);if(!c)return;if(this.patch({calibration:c,gridHidden:!w.gridVisible})){this.resetGridPreference();this.cancelWizard();}}
 }
 cancelWizard(){if(!this.wizard)return false;this.deactivate();this.refreshUI();this.board.focus();return true;}
 gridPresentation(override){return gridPresentation(this.getState(),this.wizard,override);}
 toggleGridPreview(){if(!this.wizard)return false;if(this.wizard.step===3){this.wizardVisible.checked=!this.wizardVisible.checked;this.updateWizardInput();}return true;}
 escape(event){
  if(this.wizard)return this.cancelWizard();
  if(this.mode&&this.mode!=='hand'){this.deactivate();this.refreshUI();this.board.focus();return true;}
  if(this.root.hidden||event.target!==this.board&&!this.root.contains(event.target))return false;
  if(!this.config.hidden){this.config.hidden=true;this.settingsButton.focus();this.changed();return true;}
  if(!this.areaPanel.hidden){this.areaPanel.hidden=true;this.areasButton.focus();return true;}
  if(!this.tracker.hidden){this.tracker.hidden=true;this.initiativeButton.setAttribute('aria-expanded','false');this.initiativeButton.focus();return true;}return false;
 }
 patch(patch){return this.isGM()&&this.queue('mapToolsSet',{mapToolPatch:patch});}
 scaleOpen(){return !this.config.hidden||!!this.wizard;}
 administrativeMovement(){return this.isGM()&&!!this.adminMoving;}
 setMovementPolicy(key){const v=this.getState()?.initiative;if(!v||v.inCombat||v.otherCombat)return;const policy={...(v.movementPolicy||{})};policy[key]=!policy[key];this.initiative({operation:'movementPolicy',movementPolicy:policy});}
 refreshMovementControls(){const v=this.getState()?.initiative||{},policy=v.movementPolicy||{},gm=this.isGM();if(!gm||!v.inCombat)this.adminMoving=false;this.movementSettings.hidden=!gm||!v.movementResource;for(const b of [this.movementEnabled,this.movementOutside,this.movementSingle])b.disabled=!!(v.inCombat||v.otherCombat);this.movementEnabled.textContent=policy.disabled?'Лимит: выключен':'Лимит: включён';this.movementOutside.textContent=policy.allowOutsideTurn?'Вне своего хода: да':'Только свой ход';this.movementSingle.textContent=policy.singleSegment?'Один отрезок':'Несколько отрезков';this.adminMovement.hidden=!gm||!v.inCombat;this.adminMovement.classList.toggle('active',!!this.adminMoving);this.adminMovement.setAttribute('aria-pressed',String(!!this.adminMoving));}
 setCombatOption(key,value){
  if(this.pendingCombatOptions[key])return;
  if(this.initiative({operation:'combatOptions',[key]:value}))this.pendingCombatOptions[key]=value;
  this.refreshCombatSettings();
 }
 refreshCombatSettings(){
  const state=this.getState(),v=state?.initiative,available=!!v&&this.isGM();
  this.combatSettingsContent.hidden=!available;
  this.combatSettingsUnavailable.hidden=available;
  const rollMode=this.pendingCombatOptions.actionRollMode||v?.actionRollMode;
  for(const control of [this.settingsChecks,this.trackerChecks]){
   control.disabled=!available||!!this.pendingCombatOptions.actionRollMode;
   control.textContent=`Пошаговые проверки: ${rollMode==='manual'?'вкл.':'выкл.'}`;
   control.setAttribute('aria-pressed',String(rollMode==='manual'));
  }
  this.turnIndicator.disabled=!available||!!this.pendingCombatOptions.turnIndicator;
  this.turnIndicator.value=this.pendingCombatOptions.turnIndicator||v?.turnIndicator||'highlight';
  const view=available?state.combatSettings:null;
  this.combatSettings.mount.hidden=!view;
  if(view)this.combatSettings.update(view,!!(v.inCombat||v.otherCombat));
 }
 initiative(command){if(this.isGM())return this.queue('initiativeUpdate',{initiativeCommand:command});return false;}
 finishTurn(){const state=this.getState(),v=state?.initiative;if(!v?.inCombat||v.maneuver||(!this.isGM()&&(!v.active||!state.combatHud?.canEnd))||!v.entries?.length)return false;const key=`${state.scene.id}/${v.turnId||''}/${v.round}/${v.active}`;if(this.pendingTurn===key)return false;const queued=this.queue('initiativeUpdate',{initiativeCommand:{operation:'next',tokenId:v.active||'',round:v.round,turnId:v.turnId||''}});if(queued){this.pendingTurn=key;this.combatHUD.refresh(true);}return queued;}
 initiativeReceipt(command,error){
  if(command.operation==='next'){const v=this.getState()?.initiative,key=`${this.getState()?.scene?.id}/${v?.turnId||''}/${v?.round}/${v?.active}`;if(error||v?.maneuver||this.pendingTurn!==key)this.pendingTurn='';this.combatHUD.refresh(this.pendingTurn===key);}
  if(command.operation==='combatSettings')this.combatSettings.receipt(error);
  if(command.operation==='combatOptions'){
   if(command.actionRollMode===this.pendingCombatOptions.actionRollMode)delete this.pendingCombatOptions.actionRollMode;
   if(command.turnIndicator===this.pendingCombatOptions.turnIndicator)delete this.pendingCombatOptions.turnIndicator;
   this.refreshCombatSettings();
  }
 }
 refreshCombatHUD(){const state=this.getState(),v=state?.initiative,key=`${state?.scene?.id}/${v?.turnId||''}/${v?.round}/${v?.active}`;if(this.pendingTurn&&(this.pendingTurn!==key||v?.maneuver))this.pendingTurn='';this.combatHUD.refresh(this.pendingTurn===key);}

 editScore(id,name,score){const value=promptNumber(`Инициатива: ${name||'токен'}`,score);if(value===null)return;if(!Number.isFinite(value)||Math.abs(value)>1e9)return this.toast('Введите числовую инициативу');this.initiative({operation:'set',tokenId:id,score:value});}
 refreshToken(force=false){const settings=settingsOf(this.getState()),t=this.getSelected(),visible=this.isGM()&&!!t&&!!settings.calibration?.metersPerUnit;this.physicalLabel.hidden=!visible;this.physicalInput.disabled=!visible;this.addSelected.disabled=!this.isGM()||!t;if(!visible)return;this.physicalInput.setAttribute('aria-label',`Диаметр выбранного токена (${UNIT_LABEL[settings.unit]})`);this.physicalLabel.firstChild.textContent=`Диаметр выбранного токена (${UNIT_LABEL[settings.unit]})`;const size=Number(document.getElementById('tokenSize').value);this.physicalInput.min=String(physicalDistance(MIN_TOKEN_SIZE,settings));this.physicalInput.max=String(physicalDistance(MAX_TOKEN_SIZE,settings));if(force||this.physicalUnit!==settings.unit||document.activeElement!==this.physicalInput)this.physicalInput.value=String(physicalDistance(size||t.size,settings));this.physicalUnit=settings.unit;}
 refreshBrush(){this.brush.hidden=this.mode!=='pen';for(const b of this.swatches.children)b.classList.toggle('active',b.dataset.color===this.color);}
 allowed(mode){const settings=settingsOf(this.getState());if(!this.getState()||!this.context||mode==='erase')return false;if(mode==='calibrate')return this.isGM();if(mode==='area'||mode==='areaGeometry')return this.isGM()&&settings.calibration?.metersPerUnit>0;if(mode==='pen')return this.ready&&(this.isGM()||!settings.blockDrawing);if(mode==='laser')return this.isGM()||!settings.blockLaser;return true;}
 refreshUI(){const state=this.getState(),settings=settingsOf(state),gm=this.isGM();this.root.hidden=!state;this.refreshCombatHUD();this.refreshCombatSettings();if(!state)return;const rulerKey=`${settings.calibration?.metersPerUnit}/${settings.unit}/${gm}`;if(this.rulerKey!==rulerKey){this.rulerKey=rulerKey;this.transientDirty=true;}this.settingsButton.hidden=!gm;this.areasButton.hidden=!gm;if(!gm)this.areaPanel.hidden=true;const areaKey=JSON.stringify([state.areas||[],gm]);if(areaKey!==this.areaKey){this.areaKey=areaKey;this.areaList.replaceChildren();if(gm){if(!state.areas?.length)this.areaList.append(el('p',{class:'muted'},'Нет активных областей'));for(const a of state.areas||[]){const row=el('div',{class:'map-initiative-row'});const label=el('span',{},`${a.anchorTokenId?'Аура · '+(state.tokens?.[a.anchorTokenId]?.name||'персонаж')+' · ':''}${a.inspection?.name||a.effectId||a.aura?.action||'Область'} · ${state.floors?.[a.floorId]?.name||'Этаж'} · ${a.radiusMeters} м · ${a.remainingMs<0?'∞':a.remainingMs/1000+' с'}${a.visible?'':' · скрыта'}${a.paused?' · приостановлена':''}`);row.append(label);if(a.actionId)row.append(button('Действие','Редактировать действие в рулсете',()=>this.editAreaAction(a.actionId)));if(a.effectId)row.append(button('Эффект','Редактировать эффект в рулсете',()=>this.editAreaDefinition(a.effectId)));row.append(button('Геометрия','Изменить форму и положение области',()=>this.editAreaGeometry(a)));row.append(button('×','Удалить область',()=>{if(confirm('Удалить область воздействия?'))this.queue('areaDelete',{areaId:a.id});}));this.areaList.append(row);}}}if(gm)this.refreshManualOptions(state.manualAreaOptions);this.config.hidden=!gm||this.config.hidden;this.calibrate.classList.toggle('active',this.mode==='calibrate');this.unit.value=settings.unit;this.scaleText.textContent=settings.calibration?.metersPerUnit?`Масштаб задан · клетка ${formatDistance(settings.calibration.cellSize,settings)}`:'Масштаб не задан';this.configureGrid.disabled=!settings.calibration?.metersPerUnit;this.rulerHelp.hidden=this.mode!=='ruler'||!!settings.calibration?.metersPerUnit;this.rulerHelpText.textContent=gm?'Масштаб не задан. Откройте «Масштаб» и задайте его по известному расстоянию.':'Масштаб сцены ещё не задан ведущим.';this.rulerHelpAction.hidden=!gm;this.resetScale.disabled=!settings.calibration?.metersPerUnit;this.defaultSize.disabled=!settings.calibration?.metersPerUnit;this.defaultSize.textContent=settings.calibration?.metersPerUnit?`Стандартный токен: ${formatDistance(settings.defaultTokenSize,settings)}`:'Стандартный токен';this.blockDraw.checked=settings.blockDrawing;this.blockLaser.checked=settings.blockLaser;this.clearInk.disabled=!this.ready;
  const calibrated=Number.isFinite(settings.calibration?.metersPerUnit)&&settings.calibration.metersPerUnit>0;
  const fog=!!state.obstacleSettings?.fogOfWar;
  for(const [key,input] of Object.entries(this.obstacleChecks)){
   input.checked=!!state.obstacleSettings?.[key];
   input.disabled=!gm||(!calibrated&&key!=='collisions')||(['fogOfWar','hideOutsideVision','strictVisionPrediction'].includes(key)&&!state.obstacleSettings?.fieldOfView)||key==='hideOutsideVision'&&fog;
  }
  this.resetFog.hidden=!fog;
  this.resetFog.disabled=!gm;
  this.obstacleScaleHelp.hidden=calibrated;
  if(this.mode&&!this.allowed(this.mode))this.deactivate();for(const [mode,b] of Object.entries(this.buttons)){b.disabled=!this.allowed(mode);b.classList.toggle('active',(this.mode||'cursor')===mode);b.setAttribute('aria-pressed',String((this.mode||'cursor')===mode));}this.refreshBrush();this.refreshToken();
  this.refreshMovementControls();const v=state.initiative||{entries:[],round:0,roundSeconds:6},key=JSON.stringify([v,gm]);this.gmTracker.hidden=!gm;if(key!==this.trackerKey){this.trackerKey=key;this.roundLabel.textContent=v.inCombat?`Раунд ${v.round} · ${(v.elapsedMs||0)/1000} с прошло`:v.otherCombat?'Бой идёт на другой сцене':'Пошаговый режим · бой не начат';this.list.replaceChildren();if(!v.entries?.length)this.list.append(el('p',{class:'muted'},'Нет участников'));for(const e of v.entries||[]){const row=el('div',{class:`map-initiative-row${v.active===e.tokenId?' active':''}`});const name=el('span',{},`${e.name||'Токен'}${v.inCombat&&v.active===e.tokenId?' · Ход':''}`),score=gm?button(String(e.score),'Изменить инициативу',()=>this.editScore(e.tokenId,e.name,e.score)):el('span',{},String(e.score));row.append(name,score);if(gm)row.append(button('×','Исключить из боя',()=>this.initiative({operation:'remove',tokenId:e.tokenId})));this.list.append(row);}this.previous.disabled=v.inCombat||v.processed||!v.active||v.round<=1&&v.entries?.[0]?.tokenId===v.active;this.next.disabled=!v.entries?.length||v.otherCombat||!!v.maneuver;this.next.textContent=v.inCombat?'Завершить ход':'Начать бой';this.endCombat.hidden=!v.inCombat;this.clearCombat.disabled=v.inCombat;this.interval.textContent=`Вне боя: ${(v.realIntervalMs||6000)/1000} с`;this.duration.textContent=`Ход: ${v.roundSeconds||6} с`;this.effectTime.textContent=v.effectTimeDisabled?"Время эффектов: выкл.":"Время эффектов: вкл.";this.effectTime.disabled=v.inCombat||v.otherCombat;}
 }
 activate(mode){
  if(mode==='calibrate')return this.startWizard();
  if(this.mode===mode){
   if(mode==='hand'){this.board.focus();return;}
   this.deactivate();this.refreshUI();return;
  }
  if(!this.allowed(mode)||!this.beforeActivate())return;
  this.deactivate();
  if(mode!=='cursor'){
   this.mode=mode;
   this.board.style.setProperty('--map-tool-cursor',mode==='hand'?'grab':'crosshair');
  }
  this.board.focus();this.refreshUI();
 }
 deactivate(){if(!this.mode&&!this.gesture&&!this.wizard)return false;this.cancelGesture();const wasWizard=!!this.wizard;this.wizard=null;if(wasWizard){this.wizardPanel.hidden=true;this.config.hidden=!this.isGM();this.changed();}this.mode='';this.manualAreaDraft=null;this.areaGeometryDraft=null;this.board.style.removeProperty('--map-tool-cursor');this.transientDirty=true;for(const b of Object.values(this.buttons))b.classList.remove('active');this.calibrate.classList.remove('active');this.rulerHelp.hidden=true;this.refreshBrush();return true;}
 reset(){this.ignoreObstacleMovement.checked=false;this.inkWarning.update('',false);this.elementWarning.update('',false);this.pendingTurn='';this.combatHUD.hide();this.combatHUD.scene=undefined;this.combatSettingsContent.hidden=true;this.combatSettingsUnavailable.hidden=false;this.adminMoving=false;this.deactivate();this.config.hidden=true;this.tracker.hidden=true;this.areaPanel.hidden=true;this.initiativeButton.setAttribute('aria-expanded','false');this.context=null;this.ready=false;this.batches=[];this.pending.clear();this.remote.clear();this.lastView=null;this.inkDirty=this.transientDirty=true;this.root.hidden=true;this.trackerKey='';this.releaseSurface(this.inkCanvas);this.releaseSurface(this.transientCanvas);}
 syncContext(){const state=this.getState(),floor=this.getFloor();if(!state||!floor)return;const key=`${state.id}/${state.scene.id}/${floor}`;if(this.context?.key!==key){this.deactivate();this.context={key,sceneId:state.scene.id,floorId:floor};this.inkWarning.update(key,false);this.batches=[];this.pending.clear();this.remote.clear();this.ready=false;this.inkDirty=this.transientDirty=true;this.releaseSurface(this.inkCanvas);this.releaseSurface(this.transientCanvas);this.lastSync=0;this.requestInk();}this.refreshUI();this.changed();}
 requestInk(){if(!this.context)return;this.lastSync=stamp();this.send({type:'mapSync',sceneId:this.context.sceneId,floorId:this.context.floorId});}
 event(event){if(!this.context||this.getFloor()!==this.context.floorId)return false;return this.send({type:'mapEvent',sceneId:this.context.sceneId,floorId:this.context.floorId,mapEvent:event});}
 handle(msg){if(!['mapEvent','mapInkSnapshot','mapError'].includes(msg.type))return false;if(!this.context||msg.sceneId!==this.context.sceneId||msg.floorId!==this.context.floorId)return true;
  if(msg.type==='mapInkSnapshot'){this.inkWarning.update(this.context.key,!!msg.inkOverBudget);this.batches=(msg.batches||[]).map(ink=>({ink,bounds:inkBounds(ink)}));this.pending.clear();this.ready=true;this.inkDirty=this.transientDirty=true;this.refreshUI();return true;}
  if(msg.type==='mapError'){this.pending.clear();this.cancelGesture();this.transientDirty=true;this.toast(msg.message);return true;}
  const e=msg.event;if(!e)return true;if(e.kind==='ink'){this.inkWarning.update(this.context.key,!!msg.inkOverBudget);const batch={ink:e.ink,bounds:inkBounds(e.ink)};this.batches.push(batch);if(msg.memberId===this.getState()?.you?.id)this.pending.delete(e.id);this.transientDirty=true;if(!this.inkDirty&&!this.inkCanvas.hidden&&this.view&&intersectsInk(batch.bounds,this.view))drawInk(this.inkCtx,batch.ink);else if(this.inkCanvas.hidden)this.inkDirty=true;}
  else if(e.kind==='inkUndo'||e.kind==='inkRedo'){
   this.inkWarning.update(this.context.key,!!msg.inkOverBudget);
   if(e.kind==='inkUndo')this.batches=this.batches.filter(b=>b.ink.stroke!==e.id);
   else {
    // Restore the stroke underneath any later paint or eraser batches.
    const merged=[];let i=0;
    for(const ink of msg.batches){
     while(i<this.batches.length&&this.batches[i].ink.order<ink.order)merged.push(this.batches[i++]);
     merged.push({ink,bounds:inkBounds(ink)});
    }
    while(i<this.batches.length)merged.push(this.batches[i++]);
    this.batches=merged;
   }
   this.inkDirty=this.transientDirty=true;
  }
  else if(e.kind==='clear'){this.inkWarning.update(this.context.key,false);this.batches=[];this.inkDirty=true;this.transientDirty=true;}
  else if(e.kind==='end'){this.remote.delete(msg.sender);this.transientDirty=true;}
  else if(e.kind==='laser'||e.kind==='ruler'){this.remote.set(msg.sender,{...e,own:e.id===this.nonce,expires:stamp()+(e.kind==='laser'?LASER_TTL:RULER_TTL)});this.transientDirty=true;}
  return true;
 }
 world(e){const rect=this.board.getBoundingClientRect(),c=this.getCamera();return{x:c.x+(e.clientX-rect.left)/c.scale,y:c.y+(e.clientY-rect.top)/c.scale};}
 pointerDown(e){
  const erase=this.mode==='pen'&&e.button===2;
  if(this.gesture||!this.mode||this.mode==='hand'||(e.button!==0&&!erase)||!this.allowed(this.mode)||e.altKey||this.getFloor()!==this.context?.floorId)return false;
  const p=this.world(e),mode=erase?'erase':this.mode;
  if(mode==='areaGeometry'){
  e.preventDefault();const {areaId,...geometry}=this.areaGeometryDraft;
  if(this.queue('areaGeometrySet',{areaId,areaGeometry:{...geometry,center:p}})){this.deactivate();this.refreshUI();this.changed();}
  return true;
 }if(mode==='area'){e.preventDefault();if(this.manualAreaDraft&&this.queue('areaCreate',{manualArea:{...this.manualAreaDraft,center:p,floorId:this.getFloor()}})){this.deactivate();this.refreshUI();this.changed();}return true;}if(this.wizard&&this.wizard.step!==1){if(this.wizard.step===3&&validOrigin(p)){this.wizard.origin=p;this.changed();}e.preventDefault();return true;}this.gesture={id:e.pointerId,mode,a:p,b:p,points:[p],lastSent:0,width:Math.max(.01,Math.min(4096,(mode==='erase'?this.eraserWidth:this.width)/this.getCamera().scale)),color:this.color,dirty:true};this.board.focus();try{this.board.setPointerCapture(e.pointerId);}catch{}e.preventDefault();this.transientDirty=true;if(mode==='pen'||mode==='erase'||mode==='laser'||mode==='ruler')this.flush(stamp(),true);return true;}
 pointerMove(e){const g=this.gesture;if(!g||e.pointerId!==g.id)return false;const p=this.world(e);g.b=g.mode==='calibrate'?orthogonalEnd(g.a,p):p;g.dirty=true;if(g.mode==='pen'||g.mode==='erase'){const last=g.points.at(-1),min=1/this.getCamera().scale;if(distance(last,p)>=min){if(g.points.length<MAX_POINTS)g.points.push(p);else g.points[g.points.length-1]=p;}}this.transientDirty=true;return true;}
 pointerUp(e,commit){const g=this.gesture;if(!g||e&&e.pointerId!==g.id)return false;if(commit&&e)this.pointerMove(e);if(commit&&(g.mode==='pen'||g.mode==='erase')){if(!samePoint(g.points.at(-1),g.b)){if(g.points.length<MAX_POINTS)g.points.push(g.b);else g.points[g.points.length-1]=g.b;}this.flush(stamp(),true);}else if(commit&&g.mode==='ruler')this.flush(stamp(),true);else if(g.mode==='laser'||g.mode==='ruler')this.event({kind:'end'});this.gesture=null;this.transientDirty=true;
  if(commit&&g.mode==='calibrate'&&this.wizard?.step===1){if(distance(g.a,g.b)*this.getCamera().scale>=4){const w=this.wizard;w.reference={a:g.a,b:g.b};w.origin={...g.a};w.step=2;this.renderWizard();}else this.toast('Проведите более длинный отрезок');}
  return true;
 }
 get drawing(){return this.pending.size>0||this.gesture?.mode==='pen'||this.gesture?.mode==='erase';}
 cancelGesture(){if(this.gesture)this.pointerUp(null,false);}
 flush(now,force=false){const g=this.gesture;if(!g||!force&&now-g.lastSent<SEND_MS)return;if(g.mode==='calibrate')return;
  if(g.mode==='pen'||g.mode==='erase'){if(!g.dirty||g.points.length===1&&g.lastSent!==0)return;if(this.pending.size>=MAX_PENDING){this.cancelGesture();this.toast('Соединение слишком медленное для рисования');return;}const ink={points:g.points.slice(),width:g.width,color:g.color,erase:g.mode==='erase'},id=`${this.nonce}-${++this.sequence}`;g.stroke??=id;if(this.event({kind:'ink',id,stroke:g.stroke,ink})){this.pending.set(id,{ink,at:now});g.points=[g.points.at(-1)];g.dirty=false;g.lastSent=now;this.transientDirty=true;}else this.cancelGesture();return;}
  if(!g.dirty&&now-g.lastSent<500&&!force)return;this.event({kind:g.mode,a:g.a,b:g.b,id:this.nonce});g.lastSent=now;g.dirty=false;
 }
 releaseSurface(canvas){if(!canvas.hidden)canvas.hidden=true;if(canvas.width!==1)canvas.width=1;if(canvas.height!==1)canvas.height=1;}
 prepareSurface(canvas,ctx,w,h,cssW,cssH,c){if(canvas.width!==w)canvas.width=w;if(canvas.height!==h)canvas.height=h;if(canvas.hidden)canvas.hidden=false;const dx=w/cssW,dy=h/cssH;ctx.setTransform(dx*c.scale,0,0,dy*c.scale,-c.x*dx*c.scale,-c.y*dy*c.scale);}
 tick(now){const state=this.getState(),context=this.context;if(!state||!context||this.getFloor()!==context.floorId){if(!this.inkCanvas.hidden){this.releaseSurface(this.inkCanvas);this.inkDirty=true;}if(!this.transientCanvas.hidden){this.releaseSurface(this.transientCanvas);this.transientDirty=true;}return;}if(!this.ready&&now-this.lastSync>750)this.requestInk();if(this.pending.size&&now-this.pending.values().next().value.at>3500){this.pending.clear();this.cancelGesture();this.ready=false;this.transientDirty=true;this.requestInk();this.refreshUI();}
  this.flush(now);for(const [id,p] of this.remote)if(p.expires<=now){this.remote.delete(id);this.transientDirty=true;}
  const hasInk=this.batches.length>0,hasTransient=this.pending.size>0||this.remote.size>0||!!this.gesture||!!(this.wizard?.reference&&this.wizard.step===2);
  if(!hasInk&&!this.inkCanvas.hidden){this.releaseSurface(this.inkCanvas);this.inkDirty=true;}if(!hasTransient&&!this.transientCanvas.hidden){this.releaseSurface(this.transientCanvas);this.transientDirty=true;}if(!hasInk&&!hasTransient)return;
  const c=this.getCamera(),cssW=this.board.clientWidth,cssH=this.board.clientHeight;if(!cssW||!cssH)return;
  // An annotation does not need the board's full high-DPI raster. Cap both
  // overlay surfaces at 4 million pixels each and free them when idle.
  const ratio=Math.min(1.5,this.board.width/cssW,Math.sqrt(4e6/(cssW*cssH))),w=Math.max(1,Math.floor(cssW*ratio)),h=Math.max(1,Math.floor(cssH*ratio));const v=this.lastView;
  if(!v||c.x!==v.x||c.y!==v.y||c.scale!==v.scale||w!==v.w||h!==v.h||cssW!==v.cssW||cssH!==v.cssH){this.lastView={x:c.x,y:c.y,scale:c.scale,w,h,cssW,cssH};this.view={left:c.x,top:c.y,right:c.x+cssW/c.scale,bottom:c.y+cssH/c.scale};this.inkDirty=this.transientDirty=true;}
  const clear=ctx=>{ctx.save();ctx.setTransform(1,0,0,1,0,0);ctx.clearRect(0,0,w,h);ctx.restore();};if(hasInk&&this.inkDirty){this.inkDirty=false;if(!this.batches.some(b=>!b.ink.erase&&intersectsInk(b.bounds,this.view))){this.releaseSurface(this.inkCanvas);}else{this.prepareSurface(this.inkCanvas,this.inkCtx,w,h,cssW,cssH,c);clear(this.inkCtx);for(const b of this.batches)if(intersectsInk(b.bounds,this.view))drawInk(this.inkCtx,b.ink);}}
  if(this.transientPaint!==paint){this.transientPaint=paint;this.transientDirty=true;}
  if(!hasTransient||!this.transientDirty&&!this.transientCanvas.hidden)return;this.transientDirty=false;const ctx=this.transientCtx;this.prepareSurface(this.transientCanvas,ctx,w,h,cssW,cssH,c);clear(ctx);for(const {ink} of this.pending.values())if(!ink.erase&&intersectsInk(inkBounds(ink),this.view))drawInk(ctx,ink,true);const g=this.gesture;
  if(g&&(g.mode==='pen'||g.mode==='erase')){if(g.mode==='pen')drawInk(ctx,{points:g.points,width:g.width,color:g.color},true);else{ctx.save();ctx.strokeStyle=paint.text;ctx.lineWidth=1.5/c.scale;ctx.beginPath();ctx.arc(g.b.x,g.b.y,g.width/2,0,Math.PI*2);ctx.stroke();ctx.restore();}}
  const drawPointer=p=>{if(p.kind==='laser'){ctx.save();ctx.fillStyle=paint.laser;ctx.shadowColor=paint.laserGlow;ctx.shadowBlur=10;ctx.beginPath();ctx.arc(p.b.x,p.b.y,5/c.scale,0,Math.PI*2);ctx.fill();ctx.restore();}else lineLabel(ctx,p.a,p.b,rulerLabel(distance(p.a,p.b),settingsOf(state),this.isGM()),c.scale,paint.warning);};for(const p of this.remote.values())if(!p.own||!g||g.mode!==p.kind)drawPointer(p);if(g&&(g.mode==='ruler'||g.mode==='laser'))drawPointer({...g,kind:g.mode});if(g?.mode==='calibrate')lineLabel(ctx,g.a,g.b,'Ориентир',c.scale,paint.accent);else if(this.wizard?.step===2&&this.wizard.reference){const {a,b}=this.wizard.reference;lineLabel(ctx,a,b,'Измеряемый отрезок',c.scale,paint.accent);}
 }
}
