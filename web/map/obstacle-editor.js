import {paint} from '../themes/theme.js';
import {wallMarkerRows,markerGlyphSVG,drawWallMarkers,buildMarkerChains,markerAlpha,visitVisibleMarkers} from './obstacle-markers.js';
const KINDS={wall:'Стена',window:'Окно',door:'Дверь',custom:'Препятствие'};
const TOOLS={chain:'Рисование',select:'Редактирование',erase:'Ластик',rectangle:'Прямоугольник',door:'Дверь',window:'Окно'};
const ICONS={chain:'<path d="m4 19 4-1 12-12-3-3L5 15zM14 6l3 3"/>',select:'<path d="M5 3l14 11-7 1-3 6z"/>',erase:'<path d="m4 14 9-10 7 6-9 10H9zM8 10l8 7M11 20h10"/>',edit:'<path d="m4 19 4-1 12-12-3-3L5 15zM14 6l3 3"/>',copy:'<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>'};
function iconButton(name,icon,click){const b=button('',click);b.classList.add('obstacle-icon-button');b.title=name;b.setAttribute('aria-label',name);b.innerHTML=`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${ICONS[icon]}</svg>`;return b;}
const DEFAULTS={blocksMovement:true,blocksVision:true};
// Built-in brushes are materialized as ordinary segment overrides. Their UI-only
// IDs never enter the ruleset, network protocol or persisted geometry.
const standardProperties=(blocksVision,blocksActions)=>({blocksMovement:true,blocksVision,...(blocksActions?{actions:{default:true}}:{}),publicPreview:true});
export const STANDARD_PRESETS={
 ' standard:wall':{name:'Стена',kind:'wall',properties:standardProperties(true,true)},
 ' standard:door':{name:'Дверь',kind:'door',properties:standardProperties(true,true)},
 ' standard:window':{name:'Стекло',kind:'window',properties:standardProperties(false,false),color:'#83d9ec'},
 ' standard:roof':{name:'Граница крыши',kind:'wall',properties:{...standardProperties(true,false),movementSide:-1},visionSide:1,hideTokens:false},
 ' standard:ledge':{name:'Высокий уступ',kind:'wall',properties:{...standardProperties(false,false),movementSide:-1,movementEffectSide:1,crossingEffects:[{event:"move",effect:"atlas_ledge_descent"}]}},
 ' standard:barrier':{name:'Невидимый барьер',kind:'custom',properties:standardProperties(false,true)}
};
const STANDARD_BY_KIND={wall:' standard:wall',door:' standard:door',window:' standard:window',custom:' standard:barrier'};
const isStandard=id=>Object.hasOwn(STANDARD_PRESETS,id);
const DASH_COLORS={wall:'#ded6be',door:'#e7b579',window:'#83d9ec',custom:'#c6a9ec'};
const DIRECTION_KEYS=['movementSide','actionSide','effectSide','movementEffectSide'];
const VISION_ARROW_HELP='Белый штрих или значок — пропуск, чёрный штрих или серый значок — блокировка, жёлтая точка — эффект. Клин указывает сторону назначения. Наведите на стену, чтобы увидеть все значки. R — развернуть, J — асимметрия / все значки.';
const TOOL_HELP={chain:'Щелчок — рисовать или разделить ребро. Два щелчка вдоль стены — заменить участок. Перетащите вершину к другой, чтобы соединить их. Ctrl + ЛКМ с перетаскиванием — прямоугольник. Ведите ПКМ, чтобы стереть. Enter / щелчок ПКМ — завершить. Escape — вернуться к сохранённым рёбрам. '+VISION_ARROW_HELP,select:'Щелчок — выбрать ребро, рамка — выбрать несколько. Ctrl / Shift + щелчок или Shift + рамка — дополнить выбор. Ctrl + ЛКМ с перетаскиванием — выделение. Перетащите вершину к другой для соединения, с Shift — вдоль стены.',rectangle:'Укажите два угла или перетащите с Ctrl. '+VISION_ARROW_HELP,door:'Укажите начало и сторону. Shift — произвольная ширина.',window:'Укажите начало и сторону. Shift — произвольная ширина.',erase:'Зажмите кнопку и проведите по рёбрам.'};
const MAX_PATCH_ENTRIES=128;
const MAX_PATCH_BYTES=11*1024;
const CHECKPOINT_EDGES=5;
const encoder=new TextEncoder();
const emptyGeometry={nodes:{},segments:{}};

function el(tag,text=''){
 const node=document.createElement(tag);
 if(text)node.textContent=text;
 return node;
}
function button(text,click){
 const result=el('button',text);
 result.type='button';
 result.className='subtle';
 result.onclick=click;
 return result;
}
function dashButton(click,label='В игре виден пунктир'){
 const result=button('',click);
 result.classList.add('obstacle-dash-switch');
 result.append(el('span',label),el('span'));
 return result;
}
const obstacleSearchText=text=>text.toLocaleLowerCase('ru').replaceAll('ё','е');
const matchesObstacleSearch=(text,words)=>words.every(word=>text.includes(word));
function labeled(parent,text,input){
 const label=el('label',text);
 label.append(input);
 parent.append(label);
 return input;
}
function select(options,value=''){
 const result=el('select');
 for(const [key,text] of Object.entries(options)){
  const option=el('option',text);
  option.value=key;
  result.append(option);
 }
 result.value=value;
 return result;
}
function checkbox(parent,text,checked=false){
 const input=el('input');
 input.type='checkbox';
 input.checked=checked;
 const label=el('label');
 label.className='check';
 label.append(input,document.createTextNode(text));
 parent.append(label);
 return input;
}
function newID(){
 return 'g'+Array.from(crypto.getRandomValues(new Uint32Array(2)),n=>n.toString(36).padStart(7,'0')).join('');
}
function project(p,a,b){
 const x=b.x-a.x,y=b.y-a.y,length=x*x+y*y;
 const t=length?Math.max(0,Math.min(1,((p.x-a.x)*x+(p.y-a.y)*y)/length)):0;
 return {t,x:a.x+x*t,y:a.y+y*t};
}
const distance=(a,b)=>Math.hypot(a.x-b.x,a.y-b.y);
const entries=Object.entries;
const own=(map,key)=>Object.hasOwn(map,key)?map[key]:undefined;
const fitsPatch=patch=>Object.keys(patch.nodes||{}).length+Object.keys(patch.segments||{}).length+(patch.remove?.length||0)<=MAX_PATCH_ENTRIES&&encoder.encode(JSON.stringify(patch)).length<=MAX_PATCH_BYTES;
const MIN_SPAN=.002;
const at=(a,b,t)=>({x:a.x+(b.x-a.x)*t,y:a.y+(b.y-a.y)*t});
function rectangleCorners(a,b){
 const left=Math.min(a.x,b.x),right=Math.max(a.x,b.x);
 const top=Math.min(a.y,b.y),bottom=Math.max(a.y,b.y);
 return [{x:left,y:top},{x:right,y:top},{x:right,y:bottom},{x:left,y:bottom}];
}
const edgeArea=(a,b)=>a.x*b.y-b.x*a.y;
function contourVisionSide(edges,node,closingArea=0){
 let area=0;
 for(const {a,b} of edges)area+=edgeArea(node(a),node(b));
 return area+closingArea>=0?1:-1;
}
export function openingEnd(a,b,start,cursor,width,free=false){
 const length=distance(a,b),t=project(cursor,a,b).t;
 if(!length)return start;
 if(free)return t;
 const step=width/length;
 const sign=t<start?-1:1;
 return Math.max(0,Math.min(1,start+sign*step));
}
export function replaceObstacleSpan(geometry,key,start,end,insertion,createID=newID){
 const old=own(geometry.segments,key);
 if(!old)return null;
 const a=geometry.nodes[old.a],b=geometry.nodes[old.b],length=distance(a,b);
 let lo=Math.min(start,end),hi=Math.max(start,end);
 if(lo*length<MIN_SPAN)lo=0;if((1-hi)*length<MIN_SPAN)hi=1;
 if((hi-lo)*length<MIN_SPAN)return null;
 const nodes={},segments={};
 const node=t=>{if(t===0)return old.a;if(t===1)return old.b;const id=createID();nodes[id]=at(a,b,t);return id;};
 const left=node(lo),right=node(hi);
 if(lo>0)segments[key]={...old,b:left};
 segments[lo>0?createID():key]={...insertion,a:start<=end?left:right,b:start<=end?right:left};
 if(hi<1)segments[createID()]={...old,a:right};
 return {nodes,segments};
}
export function insertOpening(geometry,key,start,end,insertion,createID=newID){
 const old=own(geometry.segments,key);
 if(!old||old.kind==='door'||old.kind==='window')return null;
 return replaceObstacleSpan(geometry,key,Math.min(start,end),Math.max(start,end),insertion,createID);
}
export function slideNode(start,point,a,b){
 const length=distance(a,b);if(length<2*MIN_SPAN)return start;
 const t=project(point,a,b).t;
 return at(a,b,Math.max(MIN_SPAN/length,Math.min(1-MIN_SPAN/length,t)));
}
function segmentsIntersect(a,b,c,d){
 const cross=(p,q,r)=>(q.x-p.x)*(r.y-p.y)-(q.y-p.y)*(r.x-p.x);
 return Math.max(a.x,b.x)>=Math.min(c.x,d.x)&&Math.max(c.x,d.x)>=Math.min(a.x,b.x)&&Math.max(a.y,b.y)>=Math.min(c.y,d.y)&&Math.max(c.y,d.y)>=Math.min(a.y,b.y)&&cross(a,b,c)*cross(a,b,d)<=0&&cross(c,d,a)*cross(c,d,b)<=0;
}
export function segmentDistance(a,b,c,d){
 if(segmentsIntersect(a,b,c,d))return 0;
 return Math.min(distance(a,project(a,c,d)),distance(b,project(b,c,d)),distance(c,project(c,a,b)),distance(d,project(d,a,b)));
}
// Reuse the destination node so later edits move every incident wall together.
// Keep the original direction and properties of each surviving edge.
export function mergeObstacleNode(geometry,source,target,draft={}){
 const nodes={...draft.nodes},segments={...draft.segments},remove=[];
 const adjacent=new Set();
 const edges={...geometry.segments,...segments};
 for(const edge of Object.values(edges)){
  if(edge.a===target)adjacent.add(edge.b);
  if(edge.b===target)adjacent.add(edge.a);
 }
 for(const [id,edge] of entries(edges)){
  if(edge.a!==source&&edge.b!==source)continue;
  const other=edge.a===source?edge.b:edge.a;
  if(other===target||adjacent.has(other)){
   delete segments[id];
   if(own(geometry.segments,id))remove.push(id);
  }else{
   adjacent.add(other);
   segments[id]=edge.a===source?{...edge,a:target}:{...edge,b:target};
  }
 }
 delete nodes[source];
 return {nodes,segments,...(remove.length?{remove}:{})};
}

function edgesInSelection(segments,nodes,start,end){
 const left=Math.min(start.x,end.x),right=Math.max(start.x,end.x);
 const top=Math.min(start.y,end.y),bottom=Math.max(start.y,end.y);
 const corners=[{x:left,y:top},{x:right,y:top},{x:right,y:bottom},{x:left,y:bottom}];
 const inside=p=>p.x>=left&&p.x<=right&&p.y>=top&&p.y<=bottom;
 const ids=[];
 for(const [id,edge] of segments){
  const a=nodes[edge.a],b=nodes[edge.b];
  if(inside(a)||inside(b)||corners.some((p,i)=>segmentsIntersect(a,b,p,corners[(i+1)%4])))ids.push(id);
 }
 return ids;
}
function pref(key,fallback){try{const n=Number(localStorage.getItem('atlas-obstacle-'+key));return n>0&&n<=100?n:fallback;}catch{return fallback;}}
function savePref(key,value){try{localStorage.setItem('atlas-obstacle-'+key,String(value));}catch{}}
const DEFAULT_PRESETS={wall:{kind:'wall',properties:DEFAULTS},window:{kind:'window',properties:{blocksMovement:true,blocksVision:false},color:'#83d9ec'},door:{kind:'door',properties:DEFAULTS}};
const visualOf=p=>({color:p?.color||'',visionSide:p?.visionSide||0,hideTokens:!!p?.hideTokens,lineWidth:p?.lineWidth||1.5});
const inheritVisual=()=>({color:undefined,visionSide:undefined,hideTokens:undefined,lineWidth:undefined});
// Match traceSpatialAction: explicit category overrides default; effects apply
// to allowed crossings. A mixed policy must not be labelled fully blocked.
export function presetIndicators(p,options={}){
 const rows=directionalIndicators(p);
 return rows.filter(([key])=>key!=='projectile'||Object.hasOwn(options?.actions||{},'projectile')||Object.hasOwn(p.properties?.actions||{},'projectile')).map(([key,[a,b]])=>[key,a===b?a:a==='blocked'||b==='blocked'?'oneway':'modified']);
}
// Each pair is ordered by the origin side of the crossing (-1, +1).
// Blocked takes precedence over a grant; a mixed action policy is conditional.
export function directionalIndicators(p,open=false,factor=1){
 const v=open?{}:p.properties||{},visualSide=open?0:p.visionSide,actions=v.actions||{};
 const rules=v.crossingEffects||[],actionRules=rules.filter(r=>r.event==='action');
 const effect=!!(v.actorEffects?.length||v.targetEffects?.length);
 const applies=(side,origin)=>!side||side===origin;
 const actionState=(origin,category)=>{
  const blocked=applies(v.actionSide,origin),fallback=actions.default===true;
  if(category){if(blocked&&(actions[category]??fallback))return 'blocked';}
  else if(blocked&&fallback&&Object.values(actions).every(Boolean))return 'blocked';
  const partial=!category&&blocked&&(fallback||Object.values(actions).some(Boolean));
  const grant=applies(v.effectSide,origin)&&(effect||actionRules.some(r=>!category||!r.category||r.category===category));
  return partial||grant?'modified':'allowed';
 };
 return [['move',origin=>v.blocksMovement&&applies(v.movementSide,origin)?'blocked':rules.some(r=>r.event==='move')&&applies(v.movementEffectSide,origin)?'modified':'allowed'],
  ['vision',origin=>v.blocksVision&&applies(visualSide,origin)?'blocked':'allowed'],
  ['action',origin=>actionState(origin)],['projectile',origin=>actionState(origin,'projectile')]].map(([key,read])=>[key,[-1,1].map(side=>read(side*factor))]);
}
function compactIndicator(key,pair){
 const item=el('span');item.className='obstacle-direction-indicator';item.title=directionDescription(key,pair);
 const arrow=(x,y,d,status,thin)=>thin?`<path d="M-4 0H4M0 -3L4 0L0 3" transform="translate(${x} ${y}) scale(${d} 1)" fill="none" stroke="var(--${status==='allowed'?'ok':status==='blocked'?'bad':'warning'})" stroke-width="1.6" stroke-linecap="round"/>`:`<path d="M${x-d*2.7} ${y-3.5}L${x+d*3.3} ${y}L${x-d*2.7} ${y+3.5}Z" fill="var(--${status==='allowed'?'ok':status==='blocked'?'bad':'warning'})"/>`;
 const same=pair[0]===pair[1];item.innerHTML=`<svg viewBox="0 0 56 22" aria-hidden="true"><g transform="translate(18 11) scale(.83)">${markerGlyphSVG(key,'var(--muted)')}</g>${arrow(36,same?11:7,-1,pair[0],same)}${arrow(45,same?11:15,1,pair[1],same)}</svg>`;return item;
}
const INDICATOR_NAMES={move:'Перемещение',vision:'Зрение',action:'Действия',projectile:'Прострел (projectile)'};
const PUBLIC_PREVIEW_HINT='Показывать игрокам блокировку или модификаторы действия при пересечении видимого препятствия. Если действие проходит без изменений, подсказки нет.';
const STATUS_NAMES={allowed:'разрешено',blocked:'блокируется',oneway:'одностороннее перекрытие',modified:'ограничения или эффекты'};
const directionDescription=(key,pair)=>`${INDICATOR_NAMES[key]}: ${pair[0]===pair[1]?STATUS_NAMES[pair[0]]:`слева от A к B — ${STATUS_NAMES[pair[0]]}; справа от A к B — ${STATUS_NAMES[pair[1]]}`}`;
const STATUS_MARKS={allowed:'✓',blocked:'×',oneway:'◐',modified:'±'};
function indicatorIcon(key){const icon=el('span');icon.className='obstacle-indicator-icon';icon.innerHTML=`<svg viewBox="-12 -12 24 24" aria-hidden="true">${markerGlyphSVG(key,'currentColor')}</svg>`;return icon;}
function setDashSample(sample,color){sample.dataset.visible=String(!!color);sample.style.color=color||'';sample.textContent=color?'':'нет';sample.title=color?`Цвет пунктира: ${color}`:'Пунктир в игре скрыт';sample.setAttribute('aria-label',sample.title);}
function sharedToggle(values){
 return values.every(Boolean)?'true':values.some(Boolean)?'mixed':'false';
}
export function presetHint(p,options={}){
 options??={};const v=p.properties||{},lines=directionalIndicators(p).map(([key,pair])=>directionDescription(key,pair));
 if(p.kind==='door')lines.push('Свойства закрытой двери');
 if(p.hideTokens)lines.push('Токены: скрываются за гранью');
 lines.push(p.color?`Пунктир: ${p.color}, ${p.lineWidth||1.5} px`:'Пунктир: скрыт');
 for(const [key,label] of [['actions','Действия'],['areas','Области']])if(Object.keys(v[key]||{}).length)lines.push(label+': '+entries(v[key]).map(([k,b])=>`${options[key]?.[k]||k} — ${b?'блок':'пропуск'}`).join(', '));
 for(const [key,label] of [['actorEffects','На исполнителя'],['targetEffects','На цель']])if(v[key]?.length)lines.push(label+': '+v[key].map(id=>options.effects?.[id]||id).join(', '));
 for(const r of v.crossingEffects||[])lines.push(`${r.event==='move'?'Перемещение':'Действие'}${r.category?' ('+r.category+')':''}: ${options.crossingEffects?.[r.effect]||r.effect}${r.duration===undefined?' · контекст':r.duration===0?' · мгновенно':r.duration===-1?' · бессрочно':' · '+r.duration+' с'}`);
 if(v.publicPreview!==undefined)lines.push('Подсказка прицеливания: '+(v.publicPreview?'да':'нет'));
 return lines.join('\n');
}


export function splitObstacle(geometry,key,point,insertion=null,createID=newID){
 const old=own(geometry.segments,key);if(!old||insertion)return null;
 const a=geometry.nodes[old.a],b=geometry.nodes[old.b],hit=project(point,a,b),length=distance(a,b);
 if(hit.t*length<MIN_SPAN||(1-hit.t)*length<MIN_SPAN)return null;
 const mid=createID();return {nodes:{[mid]:at(a,b,hit.t)},segments:{[key]:{...old,b:mid},[createID()]:{...old,a:mid}}};
}

export function crossingEffectInputs(parent,initial,options={}){
 const container=el('div');parent.append(container);parent=container;
 const enabled=checkbox(parent,'Эффекты пересечения',initial!==undefined),group=el('div');group.hidden=!enabled.checked;parent.append(group);enabled.onchange=()=>{group.hidden=!enabled.checked;};
 const rows=[];const add=rule=>{
  const row=el('div');group.append(row);
  const event=labeled(row,'Событие',select({move:'Перемещение',action:'Действие'},rule.event||'move'));
  const category=labeled(row,'Категория действия (пусто — любая)',el('input'));category.value=rule.category||'';category.disabled=event.value!=='action';event.onchange=()=>{category.disabled=event.value!=='action';};
  const names={...(options.crossingEffects||{})};if(rule.effect)names[rule.effect]??=rule.effect;
  const effect=labeled(row,'Эффект',select(names,rule.effect||Object.keys(names)[0]||''));
  const mode=labeled(row,'Применение',select({local:'В контексте',instant:'Мгновенно',timed:'На время',permanent:'Бессрочно'},rule.duration===undefined?'local':rule.duration===0?'instant':rule.duration===-1?'permanent':'timed'));
  const duration=labeled(row,'Длительность, с',el('input'));duration.type='number';duration.min='1';duration.max='86400';duration.step='1';duration.value=rule.duration>0?String(rule.duration):'6';duration.disabled=mode.value!=='timed';mode.onchange=()=>{duration.disabled=mode.value!=='timed';};
  const text=labeled(row,'Текст предпросмотра',el('input'));text.maxLength=180;text.value=rule.previewText||'';text.placeholder='Из определения эффекта';
  const read=()=>({event:event.value,effect:effect.value,...(text.value.trim()?{previewText:text.value}:{}),...(event.value==='action'&&category.value.trim()?{category:category.value.trim()}:{}),...(mode.value==='local'?{}:{duration:mode.value==='instant'?0:mode.value==='permanent'?-1:Math.max(1,Math.min(86400,Math.round(Number(duration.value)||1)))})});
  rows.push(read);row.append(button('Удалить эффект',()=>{rows.splice(rows.indexOf(read),1);row.remove();}));
 };
 for(const r of initial||[])add(r);
 const plus=button('Добавить эффект',()=>{if(rows.length<16){enabled.checked=true;group.hidden=false;add({});}});group.append(plus);
 group.onchange=e=>e.stopPropagation();enabled.onchange=e=>{group.hidden=!enabled.checked;e.stopPropagation();};
 parent.append(button('Применить эффекты',()=>parent.dispatchEvent(new Event('change',{bubbles:true}))));
 return ()=>enabled.checked?rows.map(read=>read()):undefined;
}
function propertyInputs(parent,initial={},options={}){
 const readers={};
 for(const [key,label] of [['blocksMovement','Перемещение'],['blocksVision','Видимость'],['publicPreview','Публичная подсказка прицеливания']]){
  const input=labeled(parent,label,select({'':'Наследовать / по умолчанию',true:key==='publicPreview'?'Показывать':'Блокировать',false:key==='publicPreview'?'Скрывать':'Пропускать'},initial[key]===undefined?'':String(initial[key])));
  if(key==='publicPreview')input.title=PUBLIC_PREVIEW_HINT;
  readers[key]=()=>input.value===''?undefined:input.value==='true';
 }
 const details=el('details');details.append(el('summary','Действия, области и эффекты'));parent.append(details);
 for(const [key,label] of [['movementSide','Сторона блокировки движения'],['actionSide','Сторона блокировки действий'],['effectSide','Сторона применения эффектов'],['movementEffectSide','Сторона применения эффектов движения']]){
  const input=labeled(key==='movementSide'?parent:details,label,select({'':'Наследовать','0':'Обе стороны','1':'Справа от A к B','-1':'Слева от A к B'},initial[key]===undefined?'':String(initial[key])));
  readers[key]=()=>input.value===''?undefined:Number(input.value);
 }
 readers.crossingEffects=crossingEffectInputs(details,initial.crossingEffects,options);
 for(const [key,label,categories] of [['actions','Категории действий',true],['areas','Категории областей',true],['actorEffects','Эффекты на исполнителя',false],['targetEffects','Эффекты на цель',false]]){
  const value=initial[key],override=checkbox(details,label,value!==undefined),group=el('div');group.hidden=!override.checked;details.append(group);override.onchange=()=>{group.hidden=!override.checked;};
  const names={...(options?.[categories?key:'effects']||{})};for(const id of categories?Object.keys(value||{}):value||[])names[id]??=id;
  const controls=[];for(const [id,name] of entries(names)){
   const input=categories?labeled(group,name,select({'':'Не задано',true:'Блокировать',false:'Пропускать'},value?.[id]===undefined?'':String(value[id]))):checkbox(group,name,(value||[]).includes(id));controls.push([id,input]);
  }
  readers[key]=()=>!override.checked?undefined:categories?Object.fromEntries(controls.filter(([,i])=>i.value!=='').map(([id,i])=>[id,i.value==='true'])):controls.filter(([,i])=>i.checked).map(([id])=>id);
 }
 return ()=>Object.fromEntries(entries(readers).flatMap(([key,read])=>{const value=read();return value===undefined?[]:[[key,value]];}));
}
function visualInputs(parent,initial={},editVisibility=true){
 const visible=editVisibility?checkbox(parent,'Видимый пунктир',!!initial.color):null;
 const isVisible=()=>visible?.checked??!!initial.color;
 const style=el('div');style.className='obstacle-line-style';parent.append(style);
 const color=labeled(style,'Цвет линии',el('input'));color.type='color';color.value=initial.color||'#83d9ec';
 const width=el('select'),initialWidth=initial.lineWidth||1.5;for(const n of [...new Set([1,1.5,2,2.5,3,3.5,4,4.5,5,5.5,6,6.5,7,7.5,8,initialWidth])].sort((a,b)=>a-b)){const option=el('option',String(n));option.value=String(n);width.append(option);}width.value=String(initialWidth);labeled(style,'Толщина (px)',width);
 style.hidden=!isVisible();if(visible)visible.onchange=()=>{style.hidden=!isVisible();};
 const side=labeled(parent,'Перекрытие зрения',select({'0':'С обеих сторон','1':'Справа от A к B','-1':'Слева от A к B'},String(initial.visionSide||0)));
 const hide=checkbox(parent,'Скрывать токены за гранью',initial.hideTokens);
 return ()=>({color:isVisible()?color.value:'',visionSide:Number(side.value),hideTokens:hide.checked,lineWidth:Number(width.value)||1.5});
}

const smooth=(a,b,x)=>{const t=Math.max(0,Math.min(1,(x-a)/(b-a)));return t*t*(3-2*t);};
// Standard brushes are persisted as ordinary properties; compare effective
// semantics, not an imaginary persisted UI-only preset ID or dash colour.
function canonical(value){if(Array.isArray(value))return value.map(canonical);if(value&&typeof value==='object')return Object.fromEntries(Object.keys(value).sort().filter(k=>value[k]!==undefined).map(k=>[k,canonical(value[k])]));return value;}
function presetSignature(kind,properties,visual,factor=1){
 const p={...properties};for(const k of DIRECTION_KEYS){if(p[k])p[k]*=factor;else delete p[k];}
 for(const k of ['actions','areas','actorEffects','targetEffects','crossingEffects'])if(p[k]&&Object.keys(p[k]).length===0)delete p[k];
 return JSON.stringify(canonical([kind,p,(visual.visionSide||0)*factor,!!visual.hideTokens]));
}
const standardSignatures=new Map(entries(STANDARD_PRESETS).map(([id,p])=>[presetSignature(p.kind,p.properties,p),id]));
export class ObstacleEditor{
 constructor({mount,hudMount,getState,getFloor,setFloor,getCamera,allowed,activate,queue,savePreset,changed,toast,focus,onDeactivate,ignoreMovement,obstacleSettingsPending}){
  Object.assign(this,{getState,getFloor,setFloor,getCamera,allowed,activate,queue,savePreset,changed,toast,focus,onDeactivate,ignoreMovement,obstacleSettingsPending});
  this.mount=mount;mount.classList.add('obstacle-tools');mount.closest('.sidebar')?.addEventListener('scroll',()=>this.hidePresetHint(),{passive:true});this.panel=el('div');this.panel.className='obstacle-panel';mount.append(this.panel);
  this.floor=el('div');this.floor.className='obstacle-floor-buttons';this.floor.setAttribute('role','group');this.floor.setAttribute('aria-label','Этаж');this.floorButtons=new Map();this.panel.append(this.floor);
  this.tools=el('div');this.tools.className='obstacle-panel';this.panel.append(this.tools);
  this.mode={value:'chain'};this.toolButtons={};const tools=el('div');tools.className='obstacle-tool-grid';this.tools.append(tools);
  for(const [key,name] of entries(TOOLS)){const click=()=>this.chooseTool(key);const b=ICONS[key]?iconButton(name,key,click):button(name,click);this.toolButtons[key]=b;tools.append(b);}
  this.help=el('div');this.help.className='obstacle-tool-hud';this.help.hidden=true;this.help.setAttribute('role','status');this.helpTitle=el('strong');this.helpText=el('span');this.help.append(this.helpTitle,this.helpText);(hudMount||mount).append(this.help);
  this.toolOptions=el('div');this.toolOptions.className='obstacle-panel';this.tools.append(this.toolOptions);
  this.doorWidth=pref('door-width',.9);this.windowWidth=pref('window-width',1.5);this.eraserWidth=24;
  this.activePreset=STANDARD_BY_KIND.wall;this.dashOverride=null;this.multi=new Set();this.directionMode='asym';this.debugMarkerScale=1;
  this.sceneVisibility=dashButton(()=>this.toggleSceneVisibility(),'Показывать пунктир на всей сцене');
  this.sceneVisibility.setAttribute('role','switch');
  const search=el('div');search.className='obstacle-panel';
  this.typeSearch=el('input');this.typeSearch.type='search';this.typeSearch.placeholder='Поиск по типам препятствий';this.typeSearch.setAttribute('aria-label',this.typeSearch.placeholder);
  this.typeSearch.oninput=()=>this.filterObstacleTypes();
  this.selectMatches=button('Выделить совпадения на этаже',()=>this.selectMatchingObstacles());
  this.noPresetMatches=el('small','Типы и пресеты не найдены');
  search.append(this.typeSearch,this.selectMatches,this.noPresetMatches);
  this.presetsPanel=el('div');this.presetsPanel.className='obstacle-panel';this.selection=el('div');this.selection.className='obstacle-panel';this.selectionSummary=el('div');this.selectionSummary.className='obstacle-selection-summary';this.selectionSummary.hidden=true;this.tools.append(this.sceneVisibility,this.selectionSummary,search,this.presetsPanel,this.selection);
  this.renderPresets();this.updateMode();
 }
 chooseTool(key){
  const previousMode=this.mode.value;
  const resume=key==='chain'&&!previousMode;
  if(!resume){
   if(this.chain&&!this.chain.origin&&(this.chain.basePatch||Object.keys(this.chain.segments).length)){this.finishChain();if(this.chain)return false;}
   this.cancelDraft();
  }
  this.mode.value=key;this.selected='';this.multi.clear();
  if(this.active&&key==='chain'&&previousMode!=='chain'&&!this.chain&&!this.pending)this.restoreChain(this.context());
  if((key==='door'||key==='window')&&this.presetValue(this.activePreset)?.kind!==key)this.setActivePreset(STANDARD_BY_KIND[key]);
  else if((key==='chain'||key==='rectangle')&&!this.presetValue(this.activePreset))this.setActivePreset(STANDARD_BY_KIND.wall);
  this.renderSelection();this.markPreset();this.updateMode();this.focus();return true;
 }
 open(){if(this.active)return true;if(!this.allowed()||!this.activate())return false;this.active=true;this.restoreChainOnOpen=true;this.refresh();this.focus();return true;}
 cancelDraft(){clearTimeout(this.checkpointTimer);this.vertexRedo=[];this.chain=null;this.nodeDrag=null;this.opening=null;this.eraseDrag=null;this.rectangleDrag=null;this.selectionDrag=null;this.hover=null;}
 renderToolOptions(){
  this.toolOptions.replaceChildren();const mode=this.mode.value;
  if(mode==='door'||mode==='window'){
   const input=labeled(this.toolOptions,'Ширина по умолчанию (м)',el('input'));input.type='number';input.min='.05';input.max='100';input.step='.05';const key=mode+'Width';input.value=this[key];input.onchange=()=>{const v=Number(input.value);if(v>=.05&&v<=100){this[key]=v;savePref(mode+'-width',v);}else input.value=this[key];};
   if(!(this.getState()?.mapTools?.calibration?.metersPerUnit>0))this.toolOptions.append(el('small','Задайте масштаб для стандартной ширины. Без масштаба ширина выбирается курсором.'));
  }else if(mode==='erase'){const input=labeled(this.toolOptions,'Диаметр ластика (px)',el('input'));input.type='range';input.min='8';input.max='100';input.value=this.eraserWidth;input.oninput=()=>{this.eraserWidth=Number(input.value);this.changed();};}
 }
 presets(){return this.getState()?.obstaclePresets||{};}
 geometry(){return this.getState()?.obstacles?.geometry||emptyGeometry;}
 geometryEntries(geometry){
  if(this.prepared?.geometry!==geometry){
   this.prepared={geometry,nodes:entries(geometry.nodes),segments:entries(geometry.segments)};
  }
  return this.prepared;
 }
 context(){
  const state=this.getState(),floorId=this.getFloor(),floor=state?.floors?.[floorId];
  return floor?{key:`${state.id}/${state.you?.id}/${state.scene.id}/${floorId}`,floorId,revision:floor.geometryRevision}:null;
 }
 editing(){return this.active&&this.allowed()&&!!this.mode.value;}
 toggleSceneVisibility(){
  const state=this.getState();
  if(!state?.obstacleSettings||!this.allowed()||this.obstacleSettingsPending?.())return;
  const obstacleSettings={...state.obstacleSettings,hideWallLines:!state.obstacleSettings.hideWallLines};
  this.queue('setObstacleSettings',{obstacleSettings,expectedObstacleSettingsRevision:state.obstacleSettingsRevision||0});
  this.updateSceneVisibility();
 }
 updateSceneVisibility(){
  if(!this.sceneVisibility)return;
  const settings=this.getState()?.obstacleSettings;
  this.sceneVisibility.setAttribute('aria-checked',String(!settings?.hideWallLines));
  this.sceneVisibility.disabled=!settings||!!this.obstacleSettingsPending?.();
 }
 updateMode(){
  this.tools.hidden=!this.active;this.selection.inert=!!this.pending;if(this.selectionSummary)this.selectionSummary.inert=!!this.pending;for(const b of this.presetButtons?.values()||[])b.disabled=!!this.pending;for(const b of this.floorButtons.values())b.disabled=!!this.pending;for(const [key,b] of entries(this.toolButtons)){b.classList.toggle('active',key===this.mode.value);b.setAttribute('aria-pressed',String(key===this.mode.value));}
  this.help.hidden=!this.editing();if(this.helpMode!==this.mode.value){this.helpMode=this.mode.value;this.helpTitle.textContent=TOOLS[this.mode.value]||'';this.helpText.textContent=TOOL_HELP[this.mode.value]||'';}
  this.updateSceneVisibility();
  if(this.selectMatches)this.selectMatches.disabled=!!this.pending;
  this.updateBrushOptions();
  const key=this.mode.value+'/'+!!this.getState()?.mapTools?.calibration?.metersPerUnit;if(this.toolKey!==key){this.toolKey=key;this.renderToolOptions();}this.changed();
 }
 deactivate(){const was=this.active;this.hidePresetHint();this.presetDialog?.close();this.checkpointChain();this.active=false;this.cancelDraft();this.selected='';this.multi.clear();this.prepared=null;this.markerCache=null;this.overlayHover=null;this.renderSelection();this.updateMode();if(was)this.onDeactivate?.();}
 reset(){this.deactivate();this.savedChains?.clear();this.pending=false;this.pendingChain=null;this.erasedPending=null;this.lastContext=null;this.registryKey=null;this.prepared=null;}
 refresh(){
  const state=this.getState(),context=this.context();this.mount.hidden=!context||!this.allowed();if(this.mount.hidden){if(this.active)this.reset();return;}
  for(const [key] of this.savedChains||[]){
   const floor=state.floors[key.slice(key.lastIndexOf('/')+1)];
   if(!floor||!key.startsWith(`${state.id}/${state.you?.id}/${state.scene.id}/`))this.savedChains.delete(key);
  }
  const changedContext=context.key!==this.lastContext?.key,changedRevision=context.revision!==this.lastContext?.revision;
  if(changedContext){this.markerCache=null;this.overlayHover=null;this.cancelDraft();this.selected='';this.multi.clear();this.erasedPending=null;this.prepared=null;}
  else if(changedRevision){
   this.markerCache=null;this.overlayHover=null;this.prepared=null;
   if(this.chain?.first)this.reconcileChain(this.chain,this.geometry());
  }
  const floors=Object.values(state.floors||{}).sort((a,b)=>(a.order||0)-(b.order||0));const floorKey=JSON.stringify(floors.map(f=>[f.id,f.name]));if(this.floorKey!==floorKey){this.floorKey=floorKey;this.floor.replaceChildren();this.floorButtons.clear();for(const f of floors){const b=button(f.name,()=>{if(this.pending||f.id===this.getFloor())return;this.checkpointChain();this.cancelDraft();this.setFloor(f.id);});b.title=f.name;this.floorButtons.set(f.id,b);this.floor.append(b);}}for(const [id,b] of this.floorButtons){b.classList.toggle('active',id===context.floorId);b.setAttribute('aria-pressed',String(id===context.floorId));}
  const registryKey=`${state.id}/${state.registryRevision||0}`;
  if(this.registryKey!==registryKey){this.markerCache=null;this.directionCache=null;this.registryKey=registryKey;if(!this.presetValue(this.activePreset))this.setActivePreset(STANDARD_BY_KIND.wall);this.renderPresets();this.renderSelection();}
  else if(changedContext||changedRevision)this.renderSelection();
  this.lastContext=context;if(this.active&&!this.chain&&!this.pending&&(!this.mode.value||this.mode.value==='chain')&&(changedContext||this.restoreChainOnOpen)){this.restoreChainOnOpen=false;this.restoreChain(context);}this.updateMode();
 }
 ack(error){
  this.pending=false;
  const c=this.pendingChain;
  this.pendingChain=null;
  if(c){
   this.savedChains??=new Map();
   if(error){
    if(c.context.key===this.context()?.key){this.chain=c;c.conflict=true;this.reconcileChain(c,this.geometry());this.checkpointChain();}
    this.toast('Цепочка сохранена. Проверьте её привязки перед повторным подтверждением.');
   }else this.savedChains.set(c.context.key,null);
  }
  this.erasedPending=null;
  if(error||this.multi.size)this.renderSelection();
  this.updateMode();this.changed();
 }
 presetValue(id){return own(STANDARD_PRESETS,id)||own(this.presets(),id);}
 segmentPresetID(s){
  if(s.presetId&&this.presetValue(s.presetId))return s.presetId;
  const p=this.effectiveProperties(s),v=this.effectiveVisual(s);
  return standardSignatures.get(presetSignature(s.kind,p,v))||standardSignatures.get(presetSignature(s.kind,p,v,-1))||'';
 }
 selectedPresetID(){const g=this.geometry(),ids=[...this.multi||[]];if(!ids.length)return this.activePreset;const first=g.segments[ids[0]],id=first&&this.segmentPresetID(first);return id&&ids.every(key=>g.segments[key]&&this.segmentPresetID(g.segments[key])===id)?id:'';}
 applyPreset(id){
  if(this.pending||this.selectedPresetID()===id)return false;
  const g=this.geometry(),ids=[...this.multi].filter(key=>own(g.segments,key)),next=this.segmentFromPreset(id);
  if(!next||!ids.length)return false;
  // Retain topology. The replacement uses the preset's native direction and
  // visual inheritance; door state belongs only to a surviving door.
  return this.updateSelected(ids,g,s=>({...next,a:s.a,b:s.b,...(s.kind==='door'&&next.kind==='door'?{open:!!s.open,hidden:!!s.hidden}:{})}));
 }
 setActivePreset(id){if(id!==this.activePreset){this.activePreset=id;this.dashOverride=null;this.brushReversed=false;}this.markPreset();}
 dashEnabled(){return this.dashOverride??!!this.presetValue(this.activePreset)?.color;}
 brushPreview(id,p){return ['chain','rectangle','door','window'].includes(this.mode.value)&&!this.multi?.size&&id===this.activePreset&&this.dashOverride!=null?{...p,color:this.dashOverride?p.color||DASH_COLORS[p.kind]:''}:p;}
 updateBrushOptions(){if(!this.brushOptions)return;const p=this.presetValue(this.activePreset);this.brushOptions.hidden=!p||!this.mode.value||!!this.multi?.size||['select','erase'].includes(this.mode.value);const enabled=this.dashEnabled();this.dashInput.setAttribute('aria-checked',String(enabled));this.dashInput.classList.toggle('active',enabled);this.dashInput.disabled=!!this.pending;}
 segmentFromPreset(id){const p=this.presetValue(id);if(!p)return null;const inherited=!isStandard(id);return {kind:p.kind,presetId:inherited?id:'',overrides:inherited?{}:{...p.properties},...(inherited?inheritVisual():visualOf(p))};}
 patch(patch,context=this.context()){
  if(!context||context.key!==this.context()?.key||this.pending||!this.allowed())return false;
  const finishChain=!!(this.chain?.first&&!this.chain.origin);
  if(!this.queue('patchObstacles',{floorId:context.floorId,expectedGeometryRevision:context.revision,obstaclePatch:patch,cooperative:true,finishChain}))return false;
  if(finishChain){clearTimeout(this.checkpointTimer);this.pendingChain=this.chain;this.vertexRedo=[];}
  this.pending=true;this.updateMode();return true;
 }
 patchMany(patches,context=this.context()){
  if(!patches.length||this.pending)return false;
  const merged={nodes:{},segments:{},remove:[]};
  for(const p of patches){
   Object.assign(merged.nodes,p.nodes);Object.assign(merged.segments,p.segments);
   if(p.remove)merged.remove.push(...p.remove);
  }
  return this.patch(merged,context);
 }
 removeMany(ids,context=this.context()){return !!ids.length&&this.patch({remove:ids},context);}
 newSegment(kind){
  let id=this.activePreset,p=this.presetValue(id);
  if(!p||kind&&p.kind!==kind){id=STANDARD_BY_KIND[kind||'wall'];p=this.presetValue(id);}
  const segment=this.segmentFromPreset(id);
  if(id===this.activePreset&&this.dashOverride!=null&&this.dashOverride!==!!p.color)segment.color=this.dashOverride?(p.color||DASH_COLORS[p.kind]):'';
  return id===this.activePreset&&this.brushReversed?this.reverseSegment(segment):segment;
 }
 reverseSegment(s,factor=-1){
  const p=this.effectiveProperties(s),out={...s,overrides:{...s.overrides}};
  const vision=this.effectiveVisual(s).visionSide;if(vision)out.visionSide=vision*factor;
  for(const key of DIRECTION_KEYS)if(p[key])out.overrides[key]=p[key]*factor;
  return out;
 }
 effectiveVisual(s){const p=this.presets()[s.presetId];return {color:s.color??p?.color??'',visionSide:s.visionSide??p?.visionSide??0,hideTokens:s.hideTokens??p?.hideTokens??false,lineWidth:s.lineWidth??(p?.lineWidth||1.5)};}
 effectiveProperties(s){return {...this.presets()[s.presetId]?.properties,...s.overrides};}
 directionStates(s,visual,factor=1){
  this.directionCache??=new WeakMap();const preset=this.presets()[s.presetId],cached=this.directionCache.get(s);
  if(cached?.preset===preset&&cached?.factor===factor&&cached?.open===!!s.open)return cached.rows;
  const rows=wallMarkerRows({properties:this.effectiveProperties(s),visionSide:visual.visionSide},s.open,factor);
  this.directionCache.set(s,{preset,factor,open:!!s.open,rows});return rows;
 }
 markerChains(geometry,prepared,chainEdges,closingSide){
  const draft=this.chain,registry=this.getState()?.registryRevision||0,cached=this.markerCache;
  if(cached?.geometry===geometry&&cached.draft===draft&&cached.count===chainEdges.length&&cached.closingSide===closingSide&&cached.registry===registry)return cached.groups;
  const draftEdges=new Set(chainEdges.map(([,s])=>s));
  const node=id=>draft?.nodes[id]||geometry.nodes[id];
  const groups=buildMarkerChains(chainEdges.length?[...prepared.segments,...chainEdges]:prepared.segments,node,
   (s,factor)=>{const visual=this.effectiveVisual(s),properties=this.effectiveProperties(s),direction=factor*(draftEdges.has(s)?closingSide||1:1);
    return presetSignature(s.kind,properties,visual,direction)+`/${!!s.open}/${!!s.hidden}`;},
   s=>draftEdges.has(s)?wallMarkerRows({properties:this.effectiveProperties(s),visionSide:this.effectiveVisual(s).visionSide},s.open,closingSide||1):this.directionStates(s,this.effectiveVisual(s)));
  this.markerCache={geometry,draft,count:chainEdges.length,closingSide,registry,groups};return groups;
 }
 cycleDirections(){if(!this.editing()&&!this.showDirections){this.showDirections=true;this.directionMode='asym';}else this.directionMode=this.directionMode==='all'?'asym':'all';this.changed();}
 clearMarkerHover(){if(this.hover||this.overlayHover){this.hover=null;this.overlayHover=null;this.overlayHoverPoint=null;this.changed();}}
 nearestNode(point,geometry,radius,draft,exclude){
  let nearest=null,best=radius*radius;
  for(const nodes of [this.geometryEntries(geometry).nodes,entries(draft||{})])for(const [id,original] of nodes){
   if(id===exclude)continue;
   const p=draft?.[id]||original;
   const x=p.x-point.x,y=p.y-point.y,delta=x*x+y*y;
   if(delta<=best){nearest=id;best=delta;}
  }
  return nearest;
 }
 nearestSegment(point,geometry,radius,opening=false,draft){
  let nearest=null,best=radius;
  for(const [id,s] of this.geometryEntries(geometry).segments){
   if(opening&&(s.kind==='door'||s.kind==='window'))continue;
   const a=draft?.[s.a]||geometry.nodes[s.a],b=draft?.[s.b]||geometry.nodes[s.b];if(point.x<Math.min(a.x,b.x)-best||point.x>Math.max(a.x,b.x)+best||point.y<Math.min(a.y,b.y)-best||point.y>Math.max(a.y,b.y)+best)continue;
   const delta=distance(project(point,a,b),point);
   if(delta<=best){nearest=id;best=delta;}
  }
  return nearest;
 }
 drawRectangle(a,b,context){
  if(Math.abs(a.x-b.x)<.01||Math.abs(a.y-b.y)<.01)return;
  const nodes={},segments={},ids=rectangleCorners(a,b).map(p=>{const id=newID();nodes[id]=p;return id;});
  ids.forEach((id,i)=>{
   const edge=this.newSegment();
   segments[newID()]={...edge,a:id,b:ids[(i+1)%4]};
  });
  const patch=this.chain&&!this.chain.origin?this.chainPatch({nodes,segments}):{nodes,segments};
  if(this.patch(patch,context))this.chain=null;
  this.changed();
 }
 pointerDown(event,point){
  if(!this.editing()||event.altKey||event.button!==0&&event.button!==2)return false;
  event.preventDefault();
  if(this.pending||this.nodeDrag||this.eraseDrag||this.rectangleDrag||this.selectionDrag)return true;
  const mode=this.mode.value,context=this.context();
  if(event.button===0&&(event.ctrlKey||event.metaKey)){
   if(mode==='chain'||mode==='rectangle'){
    this.rectangleDrag={pointerId:event.pointerId,origin:point,preview:point,context};
    this.hover=null;this.changed();return true;
   }
   if(mode!=='select'){
    if(!this.chooseTool('select')||this.pending){this.toast?.('Дождитесь сохранения нарисованных рёбер и повторите выделение');return true;}
   }
   this.selectionDrag={pointerId:event.pointerId,start:point,current:point,additive:!!event.shiftKey,control:true};
   this.hover=null;this.changed();return true;
  }
  if(event.button===2||mode==='erase'){
   const temporary=event.button===2;
   this.eraseDrag={pointerId:event.pointerId,point,origin:point,temporary,started:!temporary,ids:new Set(),context};
   if(!temporary)this.eraseAt(point);
   return true;
  }
  const geometry=this.chainGeometry(),radius=10/this.getCamera().scale;
  if(mode==='door'||mode==='window'){
   if(this.opening){const o=this.opening;const end=this.openingPoint(point,event.shiftKey);if(!this.openingFits(end,event.shiftKey)){this.toast('Недостаточно места для стандартной ширины. Выберите другую сторону или удерживайте Shift.');return true;}const patch=insertOpening(geometry,o.id,o.start,end,this.newSegment(mode));if(patch&&this.patch(patch,o.context))this.opening=null;this.changed();return true;}
   const id=this.nearestSegment(point,geometry,radius,true);if(id){const e=geometry.segments[id],a=geometry.nodes[e.a],b=geometry.nodes[e.b];this.opening={id,start:project(point,a,b).t,context:this.context(),point,free:!!event.shiftKey};this.changed();}return true;
  }
  if(mode==='rectangle'){
   if(!this.chain){this.chain={nodes:{},segments:{},origin:point,preview:point,context:this.context()};this.changed();return true;}
   this.drawRectangle(this.chain.origin,point,this.chain.context);return true;
  }
  const id=this.nearestNode(point,geometry,radius,this.chain?.nodes);
  const segment=this.nearestSegment(point,geometry,radius,false,this.chain?.nodes);
  const additive=event.shiftKey;
  if(mode==='select'&&!id){
   if(segment)this.selectEdge(segment,additive);
   else{this.selectionDrag={pointerId:event.pointerId,start:point,current:point,additive};this.hover=null;this.changed();}
   return true;
  }
  if(mode==='chain'&&this.chain){
   if(id){const start=this.chain.nodes[id]||geometry.nodes[id];this.nodeDrag={id,pointerId:event.pointerId,context:this.context(),start,origin:point,point:start,axis:this.nodeAxis(id,geometry),inChain:true};return true;}
   this.chainTarget(point,geometry,radius,null,segment);return true;
  }
  if(id){this.nodeDrag={id,pointerId:event.pointerId,context:this.context(),start:geometry.nodes[id],origin:point,point:geometry.nodes[id],axis:this.nodeAxis(id,geometry),startChain:mode==='chain',segment,additive};return true;}
  if(mode==='chain'){
   if(segment){const split=splitObstacle(geometry,segment,point,null);if(split){const id=Object.keys(split.nodes)[0],start=split.nodes[id];this.nodeDrag={id,pointerId:event.pointerId,context:this.context(),start,origin:point,point:start,split,axis:[geometry.nodes[geometry.segments[segment].a],geometry.nodes[geometry.segments[segment].b]]};}return true;}
   this.chainPoint(point,geometry,radius);return true;
  }
  return true;
 }
 selectEdge(id,additive){
  if(!additive)this.multi.clear();
  if(this.multi.has(id))this.multi.delete(id);else this.multi.add(id);
  this.renderSelection();this.changed();
 }
 openingFits(end,shift){const o=this.opening,g=this.geometry(),e=g.segments[o.id],factor=this.getState()?.mapTools?.calibration?.metersPerUnit;if(shift||!(factor>0))return true;return Math.abs(end-o.start)*distance(g.nodes[e.a],g.nodes[e.b])*factor+1e-8>=this[this.mode.value+'Width'];}
 openingPoint(point,shift){const o=this.opening,g=this.geometry(),e=g.segments[o.id],a=g.nodes[e.a],b=g.nodes[e.b],factor=this.getState()?.mapTools?.calibration?.metersPerUnit;return openingEnd(a,b,o.start,point,this[this.mode.value+'Width']/factor,shift||!(factor>0));}
 nodeAxis(id,g){const adjacent=[];for(const [,s] of this.geometryEntries(g).segments){if(s.a===id)adjacent.push(g.nodes[s.b]);else if(s.b===id)adjacent.push(g.nodes[s.a]);}if(adjacent.length!==2)return null;const p=g.nodes[id],a=adjacent[0],b=adjacent[1];return distance(p,project(p,a,b))<=MIN_SPAN?adjacent:null;}
 eraseAt(point){
  const d=this.eraseDrag,g=this.chainGeometry(),radius=this.eraserWidth/2/this.getCamera().scale;
  if(!d.started&&distance(d.origin,point)*this.getCamera().scale<3)return;
  d.started=true;
  const node=id=>this.chain?.nodes[id]||g.nodes[id];
  const left=Math.min(d.point.x,point.x)-radius,right=Math.max(d.point.x,point.x)+radius;
  const top=Math.min(d.point.y,point.y)-radius,bottom=Math.max(d.point.y,point.y)+radius;
  for(const list of [this.geometryEntries(g).segments,entries(this.chain?.segments||{})]){
   for(const [id,edge] of list){
    if(d.ids.has(id))continue;
    const a=node(edge.a),b=node(edge.b);
    if(Math.min(a.x,b.x)>right||Math.max(a.x,b.x)<left||Math.min(a.y,b.y)>bottom||Math.max(a.y,b.y)<top)continue;
    if(segmentDistance(d.point,point,a,b)<=radius)d.ids.add(id);
   }
  }
  d.point=point;this.hover=point;this.changed();
 }
 finishErase(d){
  if(!d.started){
   if(this.chain&&!this.chain.origin)this.finishChain();else this.cancelDraft();
   return;
  }
  if(!d.ids.size)return;
  const geometry=this.geometry(),remove=[...d.ids].filter(id=>own(geometry.segments,id));
  if(this.chain&&!this.chain.origin){
   const patch=this.chainPatch();
   for(const id of d.ids)delete patch.segments[id];
   if(!Object.keys(patch.segments).length&&!remove.length){
    this.clearChainCheckpoint();this.cancelDraft();return;
   }
   if(remove.length)patch.remove=remove;
   if(!this.patch(patch,d.context))return;
   this.chain=null;
  }else if(!this.removeMany(remove,d.context))return;
  this.opening=null;this.erasedPending=d.ids;
 }
 positionNode(drag,point,shift){
  const next=this.nodePosition(drag,point,shift),g=this.chainGeometry();
  drag.snap=shift?null:this.nearestNode(point,g,10/this.getCamera().scale,this.chain?.nodes,drag.id);
  drag.point=drag.snap?(this.chain?.nodes[drag.snap]||g.nodes[drag.snap]):next;
 }
 mergeNode(drag){
  const draft=drag.inChain?this.chainPatch():drag.split;
  if(drag.inChain&&((this.chain.last===drag.id&&this.chain.first===drag.snap)||(this.chain.first===drag.id&&this.chain.last===drag.snap))){
   this.markerCache=null;this.orientClosedSegments(this.chain.segments,id=>id===drag.id?drag.point:this.chain.nodes[id]||this.chainGeometry().nodes[id]);
  }
  const patch=mergeObstacleNode(this.geometry(),drag.id,drag.snap,draft);
  if(!patch.remove?.length&&!Object.keys(patch.segments).length){
   if(drag.inChain){this.clearChainCheckpoint();this.chain=null;}
   return;
  }
  if(this.patch(patch,drag.context)&&drag.inChain)this.chain=null;
 }
 pointerMove(event,point){
  if(!this.editing()){
   if(this.showDirections&&this.allowed()){const geometry=this.geometry(),scale=this.getCamera().scale,id=this.nearestSegment(point,geometry,10/scale),s=geometry.segments[id];
    const p=s?project(point,geometry.nodes[s.a],geometry.nodes[s.b]):null;
    if(id!==this.overlayHover||p&&(!this.overlayHoverPoint||distance(p,this.overlayHoverPoint)*scale>12)){this.overlayHover=id;this.overlayHoverPoint=p;this.changed();}}
   return false;
  }
  if(this.rectangleDrag?.pointerId===event.pointerId){
   this.rectangleDrag.preview=point;this.changed();return true;
  }
  if(this.selectionDrag?.pointerId===event.pointerId){this.selectionDrag.current=point;this.changed();return true;}
  if(this.eraseDrag?.pointerId===event.pointerId){this.eraseAt(point);return true;}
  if(this.nodeDrag?.pointerId===event.pointerId){this.positionNode(this.nodeDrag,point,event.shiftKey);this.changed();return true;}
  if(this.opening){this.opening.point=point;this.opening.free=!!event.shiftKey;this.changed();return true;}
  if(this.chain?.origin){this.chain.preview=point;this.changed();return true;}
  const g=this.chainGeometry(),radius=10/this.getCamera().scale,mode=this.mode.value;
  if(mode==='erase')this.hover=point;
  else{const node=this.nearestNode(point,g,radius,this.chain?.nodes),id=this.nearestSegment(point,g,radius,mode==='door'||mode==='window',this.chain?.nodes),e=g.segments[id];this.hover={id,node,point:e?project(point,this.chain?.nodes[e.a]||g.nodes[e.a],this.chain?.nodes[e.b]||g.nodes[e.b]):point};if(this.chain)this.chain.cursor=node?(this.chain.nodes[node]||g.nodes[node]):e?this.hover.point:point;}
  this.changed();return true;
 }
 pointerUp(event,commit,point){
  if(this.rectangleDrag?.pointerId===event.pointerId){
   const rectangle=this.rectangleDrag;
   this.rectangleDrag=null;
   if(commit&&point&&distance(rectangle.origin,point)*this.getCamera().scale>=3){
    this.drawRectangle(rectangle.origin,point,rectangle.context);
   }else this.changed();
   return true;
  }
  if(this.selectionDrag?.pointerId===event.pointerId){
   const {start,additive,control}=this.selectionDrag;this.selectionDrag=null;
   if(commit&&point){
    const geometry=this.geometry();
    if(distance(start,point)*this.getCamera().scale>=3){
     if(!additive)this.multi.clear();
     for(const id of edgesInSelection(this.geometryEntries(geometry).segments,geometry.nodes,start,point))this.multi.add(id);
    }else if(control){const id=this.nearestSegment(point,geometry,10/this.getCamera().scale);if(id){if(this.multi.has(id))this.multi.delete(id);else this.multi.add(id);}else if(!additive)this.multi.clear();}
    else if(!additive)this.multi.clear();
    this.renderSelection();
   }
   this.changed();return true;
  }
  if(this.eraseDrag?.pointerId===event.pointerId){
   const d=this.eraseDrag;if(commit&&point)this.eraseAt(point);
   this.eraseDrag=null;this.hover=null;
   if(commit)this.finishErase(d);
   this.changed();return true;
  }
  const drag=this.nodeDrag;if(!drag||drag.pointerId!==event.pointerId)return false;this.nodeDrag=null;
  if(commit){
   const moved=distance(point,drag.origin)*this.getCamera().scale>=2;
   if(moved)this.positionNode(drag,point,event.shiftKey);
   if(moved&&drag.snap)this.mergeNode(drag);
   else if(drag.inChain){
    if(moved){
     const c=this.chain,g=this.chainGeometry();this.markerCache=null;c.nodes[drag.id]=drag.point;c.cursor=c.nodes[c.last]||g.nodes[c.last];
     if(!Object.keys(c.segments).length&&own(g.nodes,drag.id)){
      if(c.basePatch)this.finishChain();
      else if(this.patch({nodes:{[drag.id]:c.nodes[drag.id]}},c.context)){this.chain=null;this.updateMode();}
     }
    }else this.chainTarget(drag.start,this.chainGeometry(),10/this.getCamera().scale,drag.id,null);
   }else if(drag.split){
    if(moved){drag.split.nodes[drag.id]=drag.point;this.patch(drag.split,drag.context);}
    else this.startSplitChain(drag);
   }else if(moved){
    const next=drag.point;
    if(event.shiftKey&&!drag.axis)this.toast('У вершины нет единственной прямой оси');
    else if(distance(next,drag.start)>=MIN_SPAN)this.patch({nodes:{[drag.id]:next}},drag.context);
   }else if(drag.startChain)this.chainPoint(drag.start,this.geometry(),10/this.getCamera().scale);
   else if(drag.segment)this.selectEdge(drag.segment,drag.additive);
  }
  this.changed();return true;
 }
 nodePosition(drag,point,shift=false){const p={x:drag.start.x+point.x-drag.origin.x,y:drag.start.y+point.y-drag.origin.y};return shift?(drag.axis?slideNode(drag.start,p,...drag.axis):drag.start):p;}
 // A click on a wall stages its split until the next drawing action. Dragging
 // still commits a moved vertex immediately; Enter commits a plain split.
 chainGeometry(){return this.chain?.baseGeometry||this.geometry();}
 startSplitChain(drag){
  const g=this.geometry(),basePatch=drag.split;
  this.chain={nodes:{},segments:{},first:drag.id,last:drag.id,cursor:drag.start,context:drag.context,basePatch,baseGeometry:{nodes:{...g.nodes,...basePatch.nodes},segments:{...g.segments,...basePatch.segments}}};
  this.updateMode();
  if(this.queue){clearTimeout(this.checkpointTimer);this.checkpointTimer=setTimeout(()=>this.checkpointChain(),300);}
 }
 chainPatch(extra={}){const c=this.chain;return {nodes:{...c.basePatch?.nodes,...c.nodes,...extra.nodes},segments:{...c.basePatch?.segments,...c.segments,...extra.segments}};}
 chainTarget(point,geometry,radius,snap,segment){
  const c=this.chain;if(snap===c.last)return;
  // Resolve the shared edge by topology, not just cursor proximity (at a
  // junction the closest edge may be a different one).
  if(snap){segment=null;for(const [id,e] of this.geometryEntries(geometry).segments){if(e.a===c.last&&e.b===snap||e.b===c.last&&e.a===snap){segment=id;break;}}}
  const e=segment&&geometry.segments[segment];
  if(e){
   const g={nodes:{[e.a]:c.nodes[e.a]||geometry.nodes[e.a],[e.b]:c.nodes[e.b]||geometry.nodes[e.b]},segments:geometry.segments};
   if(e.a===c.last||e.b===c.last){
    const start=e.a===c.last?0:1,end=snap?(e.a===snap?0:1):project(point,g.nodes[e.a],g.nodes[e.b]).t;
    const replacement=replaceObstacleSpan(g,segment,start,end,this.newSegment());
    if(replacement){
     if(snap===c.first&&Object.keys(c.segments).length>1)this.orientClosedSegments({...c.segments,...replacement.segments},id=>c.nodes[id]||geometry.nodes[id]);
     if(this.patch(this.chainPatch(replacement),c.context)){this.chain=null;this.updateMode();}
    }
    return;
   }
   if(!snap){const split=splitObstacle(g,segment,point);if(split){const mid=Object.keys(split.nodes)[0];split.segments[newID()]={...this.newSegment(),a:c.last,b:mid};if(this.patch(this.chainPatch(split),c.context)){this.chain=null;this.updateMode();}return;}}
  }
  this.chainPoint(point,geometry,radius);
 }
 chainPoint(point,geometry,radius){
  if(!this.chain)this.chain={nodes:{},segments:{},first:null,last:null,context:this.context()};
  const chain=this.chain;
  const snap=this.nearestNode(point,geometry,radius,chain.nodes);
  const key=snap||newID();
  if(key===chain.last)return;
  if(chain.last&&distance(snap?(chain.nodes[snap]||geometry.nodes[snap]):point,chain.nodes[chain.last]||geometry.nodes[chain.last])<MIN_SPAN)return;
  if(!snap)chain.nodes[key]=point;
  else if(!chain.nodes[key]&&!chain.basePatch?.nodes?.[key])(chain.anchors??={})[key]=geometry.nodes[key];
  if(chain.last){
   const edge=newID();
   chain.segments[edge]={...this.newSegment(),a:chain.last,b:key};
   if(!fitsPatch(this.chainPatch())){
    delete chain.segments[edge];
    if(!snap)delete chain.nodes[key];
    this.toast('Достигнут лимит цепочки. Завершите её Enter и продолжите от последней вершины.');
    return;
   }
  }
  this.vertexRedo=[];
  chain.first??=key;
  chain.last=key;
  chain.cursor=snap?(chain.nodes[snap]||geometry.nodes[snap]):point;
  this.updateMode();
  const edgeCount=Object.keys(chain.segments).length;
  if(key===chain.first&&edgeCount>1)this.finishChain();
  else if(edgeCount&&edgeCount%CHECKPOINT_EDGES===0)this.checkpointChain();
  else if(this.queue){clearTimeout(this.checkpointTimer);this.checkpointTimer=setTimeout(()=>this.checkpointChain(),300);}
 }
 orientClosedSegments(segments,node){
  const edges=Object.values(segments);if(!edges.some(e=>e.visionSide||e.presetId||DIRECTION_KEYS.some(k=>e.overrides?.[k])))return;
  const side=contourVisionSide(edges,node);
  if(side===-1)for(const e of edges)Object.assign(e,this.reverseSegment(e));
 }
 canRedoVertex(){return this.mode.value==='chain'&&!!this.vertexRedo?.length;}
 historyVertex(direction){
  if(this.pending)return;
  if(direction==='redo'){
   const step=this.vertexRedo?.pop();if(!step)return;
   const c=this.chain=step.chain;
   if(step.node)c.nodes[step.last]=step.node;
   if(step.edge)c.segments[step.id]=step.edge;
   c.last=step.last;
  }else{
   const c=this.chain;if(!c?.first||c.origin)return;
   const id=Object.keys(c.segments).at(-1),edge=c.segments[id],last=c.last;
   if(edge&&edge.b!==last)return this.toast('Не удалось определить порядок вершин старой цепочки');
   const step={chain:c,id,edge,last};
   if(edge){
    delete c.segments[id];c.last=edge.a;
    if(last!==c.first&&!Object.values(c.segments).some(e=>e.a===last||e.b===last)){
     step.node=c.nodes[last];delete c.nodes[last];
    }
   }else this.chain=null;
   (this.vertexRedo??=[]).push(step);
  }
  if(this.chain){
   const c=this.chain;c.cursor=c.nodes[c.last]||this.chainGeometry().nodes[c.last];
   this.checkpointChain();
  }else this.clearChainCheckpoint();
  this.markerCache=null;this.updateMode();this.changed();
 }
 importDraft(draft){
  const c=this.context();if(!c||this.pending)return;
  const copy=structuredClone(draft);
  if(!this.queue('saveObstacleDraft',{floorId:c.floorId,obstacleDraft:copy}))return;
  (this.savedChains??=new Map()).set(c.key,copy);
  this.cancelDraft();this.restoreChain(c);this.changed();
 }
 checkpointChain(){
  clearTimeout(this.checkpointTimer);
  const c=this.chain;if(!c||c.origin||!c.first||!c.last||this.pending||!this.queue)return;
  const draft={anchors:c.anchors,order:Object.keys(c.segments),revision:c.context.revision,first:c.first,last:c.last,nodes:c.nodes,segments:c.segments,basePatch:c.basePatch};
  if(encoder.encode(JSON.stringify(draft)).length>MAX_PATCH_BYTES)return;
  const snapshot=structuredClone(draft);
  if(this.queue('saveObstacleDraft',{floorId:c.context.floorId,obstacleDraft:snapshot})){
   this.savedChains??=new Map();
   this.savedChains.set(c.context.key,snapshot);
  }
 }
 clearChainCheckpoint(){const c=this.context();if(!c)return;this.savedChains??=new Map();this.savedChains.set(c.key,null);this.queue('saveObstacleDraft',{floorId:c.floorId,obstacleDraft:null});}
 reconcileChain(c,geometry){
  for(const [id,p] of Object.entries(c.anchors||{})){
   if(geometry.nodes[id])continue;
   // Detached draft vertices get fresh IDs. Never recreate a deleted ID.
   const key=newID();c.nodes[key]=p;
   if(c.first===id)c.first=key;
   if(c.last===id)c.last=key;
   for(const e of Object.values(c.segments)){
    if(e.a===id)e.a=key;
    if(e.b===id)e.b=key;
   }
   delete c.anchors[id];c.conflict=true;this.vertexRedo=[];
  }
  if(c.basePatch)c.baseGeometry={nodes:{...geometry.nodes,...c.basePatch.nodes},segments:{...geometry.segments,...c.basePatch.segments}};
 }
 restoreChain(context){
  if(!context)return;
  const stored=this.savedChains?.has(context.key)?this.savedChains.get(context.key):this.getState()?.floors?.[context.floorId]?.obstacleDraft;
  if(!stored)return;
  const draft=structuredClone(stored),geometry=this.geometry();
  draft.nodes??={};draft.segments??={};
  if(draft.order?.length)draft.segments=Object.fromEntries(draft.order.map(id=>[id,draft.segments[id]]));
  this.reconcileChain(draft,geometry);
  const baseGeometry=draft.baseGeometry;
  const node=id=>draft.nodes[id]||(baseGeometry||geometry).nodes[id];
  if(!node(draft.first)||!node(draft.last)||Object.values(draft.segments).some(e=>!node(e.a)||!node(e.b)))return this.toast('Черновик сохранён, но одна из привязок удалена');
  this.chain={...draft,context:{...context,revision:draft.revision},cursor:node(draft.last),baseGeometry};
 }
 finishChain(){
  const chain=this.chain;
  if(!chain)return;
  if(!chain.basePatch&&!Object.keys(chain.segments).length){this.clearChainCheckpoint();this.chain=null;this.updateMode();return;}
  if(chain.conflict&&chain.context.revision!==this.context()?.revision){
   if(chain.basePatch||Object.keys(chain.nodes).some(id=>this.geometry().nodes[id]))return this.toast('Опорная геометрия изменилась. Отмените зависимые вершины и заново выберите опору.');
   if(!confirm('Привязки изменились. Подтвердить показанную цепочку на текущей геометрии?'))return;
   chain.context=this.context();chain.conflict=false;
  }
  const patch=this.chainPatch();
  if(chain.first===chain.last){const segments=Object.fromEntries(entries(chain.segments).map(([id,e])=>[id,{...e}]));this.orientClosedSegments(segments,id=>chain.nodes[id]||this.chainGeometry().nodes[id]);Object.assign(patch.segments,segments);}
  if(this.patch(patch,chain.context)){
   this.chain=null;
   this.updateMode();
  }
 }
 keydown(event){
  if(!this.editing())return false;

  if(event.code==='KeyR'&&!event.ctrlKey&&!event.metaKey&&!event.altKey){
   if(!event.repeat&&!this.pending){
    if(this.multi.size){const g=this.geometry();this.updateSelected([...this.multi].filter(id=>own(g.segments,id)),g,s=>this.reverseSegment(s));}
    else if(['chain','rectangle','door','window'].includes(this.mode.value)){this.brushReversed=!this.brushReversed;this.changed();}
   }
  }else if(event.key==='Escape'){
   if(this.mode.value==='select'&&(this.multi.size||this.selectionDrag)){this.selectionDrag=null;this.multi.clear();this.renderSelection();this.changed();event.preventDefault();return true;}
   this.cancelDraft();
   if(!this.pending)this.restoreChain(this.context());
   this.mode.value='';
   this.multi.clear();
   this.renderSelection();this.markPreset();this.updateMode();
  }else if(event.key==='Enter'&&this.chain&&!this.chain.origin)this.finishChain();
  else if(event.key==='Delete')this.removeSelected();
  else return false;
  event.preventDefault();
  return true;
 }
 removeSelected(){const ids=[...this.multi].filter(id=>own(this.geometry().segments,id));if(ids.length&&this.removeMany(ids)){this.multi.clear();this.selected='';this.renderSelection();}}
 updateSelected(ids,geometry,transform){
  if(this.pending)return false;
  const patches=[],emptyBytes='{"segments":{}}'.length;
  let segments={},count=0,bytes=emptyBytes;
  for(const id of ids){
   const current=geometry.segments[id],next=transform(current);
   if(next===current)continue;
   const edgeBytes=encoder.encode(JSON.stringify({[id]:next})).length-2;
   if(emptyBytes+edgeBytes>MAX_PATCH_BYTES){
    this.toast('Изменение препятствий превышает лимит размера');return false;
   }
   if(count&&(count===MAX_PATCH_ENTRIES||bytes+1+edgeBytes>MAX_PATCH_BYTES)){
    patches.push({segments});segments={};count=0;bytes=emptyBytes;
   }
   bytes+=edgeBytes+(count?1:0);count++;
   segments[id]=next;
  }
  if(count)patches.push({segments});
  return this.patchMany(patches);
 }
 selectionDashButton(segments,apply){
  const colors=segments.map(s=>!!this.effectiveVisual(s).color);
  const dashState=sharedToggle(colors);
  const dash=dashButton(()=>apply(s=>{
   const color=this.effectiveVisual(s).color;
   if(dashState==='true')return {...s,color:''};
   return color?s:{...s,color:DASH_COLORS[s.kind]};
  }),'Пунктир выбранных рёбер');
  dash.setAttribute('aria-pressed',dashState);
  if(dashState==='mixed')dash.title='Пунктир включён только у части выбранных рёбер';
  return dash;
 }
 selectionToggles(segments,apply){
  const group=el('div');group.className='obstacle-preset-indicators obstacle-edge-indicators';
  group.setAttribute('role','group');group.setAttribute('aria-label','Свойства выбранных рёбер');
  const properties=segments.map(s=>this.effectiveProperties(s));
  for(const [icon,key,label] of [
   ['move','blocksMovement','Блокировать перемещение'],
   ['vision','blocksVision','Блокировать зрение'],
   ['action','actions','Блокировать действия по умолчанию']
  ]){
   const read=p=>key==='actions'?p.actions?.default===true:p[key]===true;
   const state=sharedToggle(properties.map(read)),enable=state!=='true';
   const toggle=button('',()=>apply(s=>{
    const effective=this.effectiveProperties(s);
    if(read(effective)===enable)return s;
    const value=key==='actions'?{...effective.actions,default:enable}:enable;
    return {...s,overrides:{...s.overrides,[key]:value}};
   }));
   const positive=key==='publicPreview'?state==='true':state==='false';
   const status=state==='mixed'?'modified':positive?'allowed':'blocked';
   toggle.classList.add('obstacle-indicator');
   toggle.dataset.status=status;
   toggle.setAttribute('aria-label',label);
   toggle.setAttribute('aria-pressed',state);
   toggle.title=label+(state==='mixed'?' · разные значения':'')+(key==='publicPreview'?'\n'+PUBLIC_PREVIEW_HINT:'');
   toggle.append(indicatorIcon(icon),el('span',STATUS_MARKS[status]));
   group.append(toggle);
  }
  this.selection.append(group);
 }
 renderSelection(){
  this.hidePresetHint();const wasOpen=!!this.selectionDetails?.open;this.selectionDetails=null;this.selection.onchange=null;this.selection.replaceChildren();const g=this.geometry(),ids=[...this.multi].filter(id=>own(g.segments,id));this.multi=new Set(ids);this.selected=ids.at(-1)||'';const segment=g.segments[this.selected];this.presetsPanel.hidden=false;this.markPreset();
  if(this.selectionSummary){this.selectionSummary.replaceChildren();this.selectionSummary.hidden=!this.active||!segment;}
  if(!this.active||!segment)return;
  const apply=transform=>this.updateSelected(ids,g,transform);
  const segments=ids.map(id=>g.segments[id]);
  const dash=this.selectionDashButton(segments,apply);
  if(this.selectionSummary){
   const common=this.selectedPresetID();
   const count=el('span',`Выбрано: ${ids.length}${common?'':' · разные или изменённые типы'}`);
   const controls=el('span');controls.className='obstacle-selection-actions';
   const flip=button('⇄',()=>apply(s=>this.reverseSegment(s)));
   flip.title='Развернуть направления (R)';flip.setAttribute('aria-label',flip.title);
   const clear=button('×',()=>{this.multi.clear();this.renderSelection();this.changed();});
   clear.title='Снять выделение (Esc)';clear.setAttribute('aria-label',clear.title);
   controls.append(flip,clear);
   this.selectionSummary.append(count,controls);
  }
  this.selection.append(el('strong',ids.length>1?`Свойства рёбер · выбрано ${ids.length}`:'Свойства ребра'));
  if(this.mode?.value==='select'&&this.selectionSummary)this.selectionSummary.append(dash);
  else this.selection.append(dash);
  this.selectionToggles(segments,apply);
  const readVisual=visualInputs(this.selection,this.effectiveVisual(segment),false),read=propertyInputs(this.selection,segment.overrides,this.getState()?.obstacleOptions);
  const door=el('div'),hidden=checkbox(door,'Скрытая дверь',segment.hidden),open=checkbox(door,'Дверь открыта',segment.open);door.hidden=segment.kind!=='door';this.selection.append(door);
  // Only the changed property is applied to a multi-selection; preserve other overrides.
  let before={...readVisual(),...read(),hidden:hidden.checked,open:open.checked};
  this.selection.onchange=event=>{if(this.pending)return;const next={...readVisual(),...read(),hidden:hidden.checked,open:open.checked},delta=Object.fromEntries([...new Set([...Object.keys(before),...Object.keys(next)])].filter(k=>JSON.stringify(before[k])!==JSON.stringify(next[k])).map(k=>[k,next[k]]));if(!Object.keys(delta).length)return;apply(s=>{const out={...s,overrides:{...s.overrides}};for(const [k,v] of entries(delta)){if(['color','visionSide','hideTokens','lineWidth','hidden','open'].includes(k))out[k]=v;else if(v===undefined)delete out.overrides[k];else out.overrides[k]=v;}if(out.kind!=='door'){out.open=false;out.hidden=false;}return out;});before=next;};
  if(ids.every(id=>g.segments[id].presetId))this.selection.append(button('Сбросить переопределения',()=>apply(s=>({...s,overrides:{},...inheritVisual()}))));
  this.selection.append(button('Удалить',()=>this.removeSelected()));
  const details=el('details');details.className='obstacle-selection-details';details.open=wasOpen;this.selectionDetails=details;details.append(el('summary','Дополнительные свойства'));const content=el('div');content.className='obstacle-panel';content.append(...Array.from(this.selection.childNodes||this.selection.children));details.append(content);this.selection.replaceChildren(details);
 }
 hidePresetHint(){if(this.presetTooltip)this.presetTooltip.hidden=true;}
 showPresetHint(button,preset){
  if(!this.editing()||this.presetDialog?.open)return;
  if(!this.presetTooltip){const tip=el('div');tip.className='obstacle-preset-tooltip';tip.setAttribute('role','tooltip');tip.id='obstaclePresetTooltip';document.body.append(tip);this.presetTooltip=tip;}
  const tip=this.presetTooltip;tip.replaceChildren(el('strong',preset.name),el('div',presetHint(preset,this.indicatorOptions||this.getState()?.obstacleOptions)));tip.hidden=false;
  const anchor=button.getBoundingClientRect(),bounds=tip.getBoundingClientRect(),gap=8;
  const left=anchor.right+gap+bounds.width<=window.innerWidth?anchor.right+gap:Math.max(gap,anchor.left-gap-bounds.width);
  tip.style.left=`${left}px`;tip.style.top=`${Math.max(gap,Math.min(anchor.top,window.innerHeight-bounds.height-gap))}px`;
 }
 markPreset(){const chosen=this.multi?.size?this.selectedPresetID():this.activePreset;for(const [id,b] of this.presetButtons||[]){const active=!!this.mode.value&&id===chosen,p=this.presetValue(id);b.classList.toggle('active',active);b.setAttribute('aria-pressed',String(active));const sample=this.presetDashSamples?.get(id);if(sample&&p){const preview=this.brushPreview(id,p);setDashSample(sample,preview.color);b.setAttribute('aria-description',presetHint(preview,this.indicatorOptions));}}this.updateBrushOptions();}
 searchWords(){return obstacleSearchText(this.typeSearch?.value||'').trim().split(/\s+/).filter(Boolean);}
 filterObstacleTypes(){
  if(!this.typeSearch)return;
  const words=this.searchWords();
  let anyMatches=false;
  for(const {section,rows} of this.presetSearchGroups){
   let groupMatches=false;
   for(const {row,text} of rows){
    row.hidden=!matchesObstacleSearch(text,words);
    if(!row.hidden)groupMatches=true;
   }
   section.hidden=words.length>0&&!groupMatches;
   if(groupMatches)anyMatches=true;
  }
  this.selectMatches.hidden=words.length===0;
  this.noPresetMatches.hidden=words.length===0||anyMatches;
 }
 selectMatchingObstacles(){
  if(this.pending||!this.active||!this.allowed())return;
  const words=this.searchWords();
  if(!words.length)return;
  const matches=[];
  for(const [id,segment] of entries(this.geometry().segments)){
   const kindText=obstacleSearchText(`${KINDS[segment.kind]} ${segment.kind}`);
   if(matchesObstacleSearch(kindText,words)){
    matches.push(id);
    continue;
   }
   const presetId=this.segmentPresetID(segment),preset=this.presetValue(presetId);
   if(preset&&matchesObstacleSearch(`${kindText} ${obstacleSearchText(`${preset.name} ${presetId}`)}`,words))matches.push(id);
  }
  if(!matches.length){this.toast('На текущем этаже совпадений нет');return;}
  if(this.mode.value!=='select'&&(!this.chooseTool('select')||this.pending))return;
  this.multi=new Set(matches);
  this.renderSelection();this.changed();this.focus();
 }
 renderPresets(){
  this.hidePresetHint();this.presetsPanel.replaceChildren();this.presetButtons=new Map();this.presetDashSamples=new Map();this.presetSearchGroups=[];
  this.brushOptions=el('div');this.brushOptions.className='obstacle-brush-options';this.dashInput=dashButton(()=>{this.dashOverride=!this.dashEnabled();this.markPreset();this.changed();});this.dashInput.setAttribute('role','switch');this.brushOptions.append(this.dashInput);this.presetsPanel.append(this.brushOptions);
  this.indicatorOptions=this.getState()?.obstacleOptions||{};
  const group=(title,presets,standard)=>{
   const section=el('div');section.className='obstacle-preset-group';section.append(el('h3',title));
   const rows=[];
   for(const [id,p] of entries(presets)){
    const row=el('div');row.className='obstacle-preset-row';
    const b=button('',()=>{this.hidePresetHint();if(this.pending)return;if(this.multi?.size){this.applyPreset(id);this.focus();return;}const mode=this.mode.value;if(!mode||mode==='select'||mode==='erase'||((mode==='door'||mode==='window')&&p.kind!==mode)){if(!this.chooseTool('chain'))return;}this.setActivePreset(id);this.changed();this.focus();});
    const head=el('span');head.className='obstacle-preset-head';const name=el('span',p.name);name.className='obstacle-preset-name';const sample=el('span');sample.className='obstacle-preset-dash';this.presetDashSamples.set(id,sample);head.append(name,sample);const indicators=el('span');indicators.className='obstacle-preset-indicators';indicators.setAttribute('aria-hidden','true');for(const [key,pair] of directionalIndicators(p))if(key!=='projectile')indicators.append(compactIndicator(key,pair));b.append(head,indicators);
    b.onpointerenter=()=>this.showPresetHint(b,this.brushPreview(id,p));b.onpointerleave=()=>this.hidePresetHint();b.onfocus=()=>this.showPresetHint(b,this.brushPreview(id,p));b.onblur=()=>this.hidePresetHint();b.setAttribute('aria-label',p.name);this.presetButtons.set(id,b);
    const edit=iconButton(standard?'Создать пресет ruleset на основе: '+p.name:'Редактировать '+p.name,standard?'copy':'edit',()=>this.presetCard(standard?'':id,p));row.append(b,edit);section.append(row);
    rows.push({row,text:obstacleSearchText(`${KINDS[p.kind]} ${p.kind} ${p.name} ${id}`)});
   }
   if(!Object.keys(presets).length)section.append(el('small','В ruleset пока нет пресетов'));
   this.presetsPanel.append(section);
   this.presetSearchGroups.push({section,rows});
  };
  group('Стандартные',STANDARD_PRESETS,true);group('Из ruleset',this.presets(),false);
  this.presetsPanel.append(button('+ Новый пресет',()=>{const kind=['door','window'].includes(this.mode.value)?this.mode.value:'wall';this.presetCard('',{...DEFAULT_PRESETS[kind],name:''});}));
  const legend=el('div');legend.className='obstacle-preset-legend';
  const statuses=el('div');statuses.className='obstacle-legend-statuses';for(const [status,label] of entries({allowed:'Разрешено',modified:'Модифицируется',blocked:'Запрещено'})){const item=el('span');item.dataset.status=status;const mark=el('b');mark.className='obstacle-legend-arrow';item.append(mark,el('span',label));statuses.append(item);}legend.append(statuses);this.presetsPanel.append(legend);
  this.markPreset();
  this.filterObstacleTypes();
 }
 presetCard(id,p){
  if(this.presetDialog?.open)return;this.hidePresetHint();
  const state=this.getState(),revision=state?.registryRevision||0,session=state?.id;
  const dialog=el('dialog');dialog.className='character-item-create-dialog obstacle-preset-dialog';dialog.setAttribute('aria-label','Пресет препятствия');this.presetDialog=dialog;
  const header=el('header');header.className='item-create-header';const close=button('×',()=>dialog.close());close.classList.add('item-create-close');close.setAttribute('aria-label','Закрыть');header.append(el('h2',id?'Редактирование пресета':`Новый пресет: ${KINDS[p.kind]}`),close);
  const card=el('div');card.className='item-create-content obstacle-panel';
  const name=labeled(card,'Название',el('input'));name.value=p.name;name.maxLength=120;name.required=true;
  const readVisual=visualInputs(card,p),read=propertyInputs(card,p.properties,state?.obstacleOptions);
  const error=el('p');error.className='item-create-error';error.setAttribute('role','alert');error.hidden=true;
  const footer=el('footer');footer.className='item-create-footer';const cancel=button('Отмена',()=>dialog.close());
  const save=button(id?'Сохранить в рулсет':'Создать пресет',async()=>{
   if(this.savingPreset||!name.reportValidity())return;
   if(!name.value.trim()){error.textContent='Укажите название';error.hidden=false;return;}
   if(!this.allowed()||this.getState()?.id!==session||(this.getState()?.registryRevision||0)!==revision){error.textContent='Рулсет изменился. Откройте пресет заново.';error.hidden=false;return;}
   const next={name:name.value.trim(),kind:p.kind,properties:read(),...readVisual()};this.savingPreset=true;card.inert=true;save.disabled=cancel.disabled=close.disabled=true;error.hidden=true;
   try{const saved=await this.savePreset({id,registryRevision:revision,preset:next});if(dialog.open){if(!id){this.setActivePreset(saved.id);}dialog.close();}}
   catch(e){if(dialog.open){error.textContent=e.message;error.hidden=false;}}
   finally{this.savingPreset=false;card.inert=false;save.disabled=cancel.disabled=close.disabled=false;}
  });save.className='primary';footer.append(cancel,save);dialog.append(header,card,error,footer);
  dialog.addEventListener('cancel',e=>{if(this.savingPreset)e.preventDefault();});dialog.addEventListener('close',()=>{dialog.remove();if(this.presetDialog===dialog)this.presetDialog=null;if(this.editing())this.focus();},{once:true});
  document.body.append(dialog);dialog.showModal();
 }
 draw(ctx,view){
  if((!this.active&&!this.showWalls&&!this.showDirections)||!this.allowed())return;
  const geometry=this.chainGeometry(),scale=this.getCamera().scale,r=1/scale;
  const prepared=this.geometryEntries(geometry);
  const node=id=>this.nodeDrag?.id===id?this.nodeDrag.point:this.chain?.nodes[id]||geometry.nodes[id];
  function line(a,b){ctx.beginPath();ctx.moveTo(a.x,a.y);ctx.lineTo(b.x,b.y);ctx.stroke();}
  const markersEnabled=this.showDirections||this.active&&this.mode.value;
  const fullMode=this.directionMode==='all';
  const markerScale=this.debugMarkerScale??1;
  // V11 bars use 16×10 and a 31 px pitch at 100%. Keep the existing icon
  // scale and the same slot centres when a compact group expands on hover.
  const barSize=Math.min(1,Math.max(.45,scale))*r*markerScale;
  const markerSize=Math.min(.82,Math.max(.45,scale*.86))*r*markerScale,focusSize=.82*r*markerScale;
  const drawMarkers=(a,b,center,rows,full,force=false,alpha=1)=>{
   const iconSize=force?focusSize:markerSize;
   drawWallMarkers(ctx,a,b,center,rows,full,fullMode?iconSize:Math.max(iconSize,barSize),alpha,iconSize);
  };
  const previewMarkers=(a,b,rows)=>drawMarkers(a,b,at(a,b,.5),rows,true,true);
  const chainEdges=entries(this.chain?.segments||{});
  const cursor=!this.selectionDrag&&!this.eraseDrag&&this.mode.value==='chain'?this.chain?.cursor:null,start=cursor&&this.chain.last&&node(this.chain.last);
  const closing=start&&!this.nodeDrag&&this.hover?.node===this.chain.first&&this.chain.last!==this.chain.first&&chainEdges.length>=2;
  const closingSide=closing?contourVisionSide(Object.values(this.chain.segments),node,edgeArea(start,cursor)):0;
  const drawSegment=(id,segment,selected=false)=>{
   if(!this.active&&!this.showWalls)return;
   if(this.eraseDrag?.ids.has(id)||this.erasedPending?.has(id))return;
   const a=node(segment.a),b=node(segment.b);
   if(!a||!b||Math.min(a.x,b.x)>view.right+48*r||Math.max(a.x,b.x)<view.left-48*r||
    Math.min(a.y,b.y)>view.bottom+48*r||Math.max(a.y,b.y)<view.top-48*r)return;
   const visual=this.effectiveVisual(segment);
   const width=Math.max(this.hover?.id===id?3:2,visual.color?visual.lineWidth:0);
   if(!selected&&this.active&&this.mode.value){
    // Soft edge under the stroke follows the same dash pattern and zoom.
    ctx.setLineDash(segment.hidden||segment.open||visual.color?[5*r,3*r]:[]);
    ctx.strokeStyle=paint.shadowInk;ctx.lineWidth=(width+3)*r;line(a,b);
   }
   if(selected){
    ctx.setLineDash([]);
    ctx.strokeStyle=paint.bg;ctx.lineWidth=(width+7)*r;line(a,b);
    ctx.strokeStyle=paint.accent;ctx.lineWidth=(width+4)*r;line(a,b);
   }
   ctx.strokeStyle=!selected&&this.hover?.id===id?paint.accent:visual.color||DASH_COLORS[segment.kind];
   ctx.lineWidth=width*r;
   ctx.setLineDash(segment.hidden||segment.open||visual.color?[5*r,3*r]:[]);
   line(a,b);
   const length=distance(a,b);

   if(length>0&&segment.kind==='window'){
    const x=(b.y-a.y)/length*4*r,y=(a.x-b.x)/length*4*r;
    line({x:a.x+x,y:a.y+y},{x:b.x+x,y:b.y+y});
   }
   if(length>0&&segment.kind==='door'){
    const h=Math.min(length,30*r),dx=(b.x-a.x)/length*h,dy=(b.y-a.y)/length*h;
    const swing={x:a.x-dy,y:a.y+dx};
    ctx.beginPath();
    ctx.moveTo(a.x+dx,a.y+dy);
    ctx.quadraticCurveTo(a.x+dx-dy,a.y+dy+dx,swing.x,swing.y);
    ctx.stroke();
    if(segment.open){ctx.setLineDash([]);line(a,swing);}
   }
  };
  ctx.save();
  ctx.lineCap='round';
  if(this.active||this.showWalls){
   for(const [id,segment] of prepared.segments)if(!this.multi.has(id)&&!this.nodeDrag?.split?.segments[id])drawSegment(id,segment);
   for(const id of this.multi){const segment=geometry.segments[id];if(segment)drawSegment(id,segment,true);}
   for(const [id,segment] of entries(this.nodeDrag?.split?.segments||{}))drawSegment(id,segment);
   for(const [id,segment] of chainEdges)drawSegment(id,segment);
  }
  if(markersEnabled){
   const groups=this.markerChains(geometry,prepared,chainEdges,closingSide);
   const selectedID=this.multi.size===1?this.multi.values().next().value:null;
   const hoverID=this.editing()?this.hover?.id:this.overlayHover;
   const focusedIDs=new Set([hoverID,selectedID].filter(Boolean));
   const suppressed=(id,s)=>this.eraseDrag?.ids.has(id)||this.erasedPending?.has(id)||this.nodeDrag?.split?.segments[id]||this.nodeDrag&&(s.a===this.nodeDrag.id||s.b===this.nodeDrag.id);
   const margin=48*r*Math.max(1,markerScale),visible={left:view.left-margin,right:view.right+margin,top:view.top-margin,bottom:view.bottom+margin};
   const inView=p=>p.x>=visible.left&&p.x<=visible.right&&p.y>=visible.top&&p.y<=visible.bottom;
   const focusCenters=new Map();
   for(const id of focusedIDs){const s=this.nodeDrag?.split?.segments[id]||this.chain?.segments[id]||geometry.segments[id];if(!s||this.eraseDrag?.ids.has(id)||this.erasedPending?.has(id))continue;
    const a=node(s.a),b=node(s.b);if(a&&b){let center=at(a,b,.5);const pointer=id===hoverID?(this.editing()?this.hover?.point:this.overlayHoverPoint):null;
     if(pointer&&distance(center,pointer)*scale>150)center=project(pointer,a,b);
     if(inView(center))focusCenters.set(id,center);}
   }
   for(const chain of groups.chains){const alpha=markerAlpha(chain.length,scale);if(alpha<.005)continue;
    visitVisibleMarkers(chain,scale,visible,(edge,center)=>{
     if(suppressed(edge.id,edge.s))return;
     // A local hover/selection replaces the nearby chain marker, but other
     // repetitions on a long chain remain visible.
     for(const [id,p] of focusCenters)if(groups.byEdge.get(id)===chain&&distance(center,p)<100*r*Math.max(1,markerScale))return;
     drawMarkers(edge.a,edge.b,center,edge.rows,fullMode,false,alpha);
    });
   }
   // Live node drag: don't draw stale cached geometry on moved/split edges.
   // Show the small transient preview separately; no topology rebuild on pointermove.
   if(this.nodeDrag){const drag=this.nodeDrag;
    const transient=drag.split?entries(drag.split.segments):[...prepared.segments,...chainEdges].filter(([,s])=>s.a===drag.id||s.b===drag.id);
    for(const [id,s] of transient){if(focusCenters.has(id)||this.eraseDrag?.ids.has(id)||this.erasedPending?.has(id))continue;const a=node(s.a),b=node(s.b);if(!a||!b)continue;const center=at(a,b,.5);if(inView(center))previewMarkers(a,b,wallMarkerRows({properties:this.effectiveProperties(s),visionSide:this.effectiveVisual(s).visionSide},s.open,this.chain?.segments[id]?closingSide||1:1));}
   }
   for(const [id,center] of focusCenters){const s=this.nodeDrag?.split?.segments[id]||this.chain?.segments[id]||geometry.segments[id];const a=node(s.a),b=node(s.b);
    drawMarkers(a,b,center,wallMarkerRows({properties:this.effectiveProperties(s),visionSide:this.effectiveVisual(s).visionSide},s.open,this.chain?.segments[id]?closingSide||1:1),true,true);
   }
  }
  if(!this.active||!this.mode.value){ctx.restore();return;}
  ctx.setLineDash([]);
  if(this.selectionDrag){
   const {start,current}=this.selectionDrag;
   ctx.fillStyle=paint.accent+'26';ctx.strokeStyle=paint.accent;ctx.lineWidth=1.5*r;
   ctx.beginPath();ctx.rect(start.x,start.y,current.x-start.x,current.y-start.y);ctx.fill();ctx.stroke();
  }
  const rectangle=this.rectangleDrag||(this.chain?.origin?this.chain:null);
  const brush=start||rectangle?this.newSegment():null;
  const brushVisual=brush&&this.effectiveVisual(brush),brushRows=brush&&wallMarkerRows({properties:this.effectiveProperties(brush),visionSide:brushVisual.visionSide},false,closingSide||1);
  if(rectangle?.preview){
   const a=rectangle.origin,b=rectangle.preview;
   ctx.strokeStyle=paint.warning;ctx.lineWidth=1.5*r;ctx.setLineDash([4*r,4*r]);
   ctx.beginPath();ctx.rect(a.x,a.y,b.x-a.x,b.y-a.y);ctx.stroke();ctx.setLineDash([]);
   if(brush&&Math.abs(a.x-b.x)>=.01&&Math.abs(a.y-b.y)>=.01){
    const corners=rectangleCorners(a,b);
    if(markersEnabled)for(let i=0;i<corners.length;i++)previewMarkers(corners[i],corners[(i+1)%corners.length],brushRows);
   }
  }
  if(start&&!this.rectangleDrag){
   ctx.strokeStyle=brushVisual?.color||DASH_COLORS[brush?.kind]||paint.warning;ctx.lineWidth=Math.max(3,brushVisual?.lineWidth||0)*r;ctx.setLineDash([4*r,4*r]);
   line(start,cursor);ctx.setLineDash([]);
   if(brush&&markersEnabled)previewMarkers(start,cursor,brushRows);
  }
  const selectedEdge=this.multi.size===1?geometry.segments[this.multi.values().next().value]:null;
  const nodeAlpha=smooth(.08,.45,scale);
  for(const nodes of [prepared.nodes,entries(this.chain?.nodes||{}),entries(this.nodeDrag?.split?.nodes||{})]){
   for(const [id] of nodes){
    const p=node(id);
    if(p.x<view.left-6*r||p.x>view.right+6*r||p.y<view.top-6*r||p.y>view.bottom+6*r)continue;
    const focused=this.nodeDrag?.id===id||this.nodeDrag?.snap===id||this.hover?.node===id||this.chain?.last===id||selectedEdge&&(selectedEdge.a===id||selectedEdge.b===id);
    if(!focused&&nodeAlpha<.005)continue;
    ctx.save();ctx.globalAlpha*=focused?1:nodeAlpha;ctx.fillStyle=focused?paint.accent:paint.panel;
    ctx.strokeStyle=paint.text;ctx.lineWidth=1.5*r;
    ctx.beginPath();ctx.arc(p.x,p.y,(focused?4:Math.min(4,4*scale))*r,0,Math.PI*2);ctx.fill();ctx.stroke();ctx.restore();
   }
  }
  if(this.opening){const o=this.opening,e=geometry.segments[o.id];if(e){const a=geometry.nodes[e.a],b=geometry.nodes[e.b],end=this.openingPoint(o.point,o.free),p=at(a,b,o.start),q=at(a,b,end);ctx.strokeStyle=!this.openingFits(end,o.free)?paint.bad:this.mode.value==='window'?'#83d9ec':'#e7b579';ctx.lineWidth=5*r;line(p,q);const stroke=ctx.strokeStyle;for(const v of [p,q]){ctx.beginPath();ctx.arc(v.x,v.y,5*r,0,Math.PI*2);ctx.fillStyle=paint.panel;ctx.fill();ctx.strokeStyle=stroke;ctx.lineWidth=1.5*r;ctx.stroke();}const factor=this.getState()?.mapTools?.calibration?.metersPerUnit;if(factor>0){ctx.font=`${12*r}px system-ui`;ctx.fillStyle=paint.text;ctx.fillText(`${(distance(p,q)*factor).toFixed(2)} м`,(p.x+q.x)/2,(p.y+q.y)/2-12*r);}}}
  else if(this.hover&&(this.mode.value==='erase'||this.eraseDrag?.started)){ctx.strokeStyle=paint.bad;ctx.lineWidth=r;ctx.beginPath();ctx.arc(this.hover.x,this.hover.y,this.eraserWidth*r/2,0,Math.PI*2);ctx.stroke();}
  else if(this.hover?.id&&['chain','door','window'].includes(this.mode.value)){const p=this.hover.point;ctx.fillStyle=paint.warning;ctx.beginPath();ctx.arc(p.x,p.y,4*r,0,Math.PI*2);ctx.fill();}
  ctx.restore();
 }
}
