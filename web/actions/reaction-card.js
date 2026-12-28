// Only summarize already projected values; never evaluate ruleset expressions.
const numberFormat=new Intl.NumberFormat('ru-RU',{maximumFractionDigits:6,useGrouping:false});
function number(value){
 const s=String(value??'');
 const fraction=/^(-?\d+)\/(\d+)$/.exec(s);
 const n=fraction?Number(fraction[1])/Number(fraction[2]):/^-?\d+(?:\.\d+)?$/.test(s)?Number(s):NaN;
 return Number.isFinite(n)&&Math.abs(n)<=Number.MAX_SAFE_INTEGER?n:null;
}
function fmt(n){const s=numberFormat.format(n);return (Number(s.replace(',','.'))===n?'':'≈')+s.replace(/^-/,'−');}
function range(values,separator='…'){const a=Math.min(...values),b=Math.max(...values);return a===b?fmt(a):`${fmt(a)}${separator}${fmt(b)}`;}
function signed(n){return n>0?`+${fmt(n)}`:fmt(n);}
function valueModel(p){
 const notes=p?.notes||[];
 const detail=[...(p?.parts||[]).map(part=>`${part.sign==='-'?'−':'+'} ${part.label}${part.value==null||part.value===''?'':`: ${part.value}`}`),...notes].join('\n');
 const unknown=text=>({kind:'unknown',text,detail});
 if(notes.length||!p?.parts?.length)return unknown(notes.some(n=>n.includes('цел'))?'Зависит от цели':notes.some(n=>n.includes('Сложная'))?'Особая проверка':'При выполнении');
 let modifier=0,dice='';
 for(const part of p.parts){
  const negative=part.sign==='-';
  if(part.value==null||part.value===''){
   if(!/^\d+d\d+(?:k[hl]1)?$/i.test(part.label))return unknown('Особая проверка');
   dice+=(dice?(negative?' − ':' + '):negative?'−':'')+part.label.replace(/^1d/i,'d');
  }else{
   const n=number(part.value);if(n===null)return unknown('Особая проверка');
   modifier+=(negative?-1:1)*n;
  }
 }
 if(!Number.isFinite(modifier)||Math.abs(modifier)>Number.MAX_SAFE_INTEGER)return unknown('Особая проверка');
 if(!dice)return {kind:'number',n:modifier,text:fmt(modifier),detail};
 return {kind:'dice',dice,n:modifier,text:dice+(modifier>0?` + ${fmt(modifier)}`:modifier<0?` − ${fmt(-modifier)}`:''),detail};
}
function summarize(values){
 if(values.every(v=>v.kind==='number'))return range(values.map(v=>v.n));
 if(values.every(v=>v.kind==='dice'&&v.dice===values[0].dice)){
  const min=Math.min(...values.map(v=>v.n)),max=Math.max(...values.map(v=>v.n));
  return min===max?values[0].text:`${values[0].dice} (${signed(min)}…${signed(max)})`;
 }
 if(values.every(v=>v.text===values[0].text&&v.kind===values[0].kind))return values[0].text;
 return values.some(v=>v.kind==='unknown')?'Зависит от условий':'Переменная проверка';
}
function resultFields(result){
 const fields=(result?.named||[]).map(p=>({label:p.label,preview:p}));
 if(!fields.length){
  if(result?.parts?.length||result?.notes?.length)fields.push({label:'Проверка',preview:result});
  else for(const p of result?.phases||[])if(p.kind==='roll')fields.push({label:p.name||'Бросок',preview:p});
 }
 return fields;
}
function metrics(quotes){
 const fields=quotes.map(q=>resultFields(q.result));
 const labels=[...new Set(fields.flatMap(f=>f.map(p=>p.label)))];
 return labels.map(label=>{
  const values=fields.map(f=>valueModel(f.find(p=>p.label===label)?.preview));
  return {label,showLabel:!(values.every(v=>v.kind==='dice')&&['Проверка','Бросок'].includes(label)),text:summarize(values),detail:values.map((v,i)=>`${quotes.length>1?`${fmt(quotes[i].radius)} м: `:''}${v.text}${v.detail?'\n'+v.detail:''}`).join('\n\n')};
 });
}
function resourceLabel(id,defs){
 const label=defs?.[id]?.name||id;
 // A declared unit in a stat name can replace its long label in compact prices.
 const unit=/\(([^()]{1,6})\)\s*$/.exec(label)?.[1];
 return {label,unit};
}
function costSummary(quotes,defs){
 if(!quotes.length||quotes.some(q=>!q?.costKnown))return 'Уточняется';
 const ids=[...new Set(quotes.flatMap(q=>(q.costs||[]).map(c=>c.statId)))];
 if(ids.length>1&&quotes.some(q=>ids.some(id=>!q.costs?.some(c=>c.statId===id))))return 'Разные ресурсы';
 const parts=[];
 for(const id of ids){
  const values=quotes.map(q=>number(q.costs?.find(c=>c.statId===id)?.amount??0));
  if(values.some(v=>v===null||v<0))return 'Уточняется';
  if(values.every(v=>v===0))continue;
  const {label,unit}=resourceLabel(id,defs),amount=range(values,'–'),fixed=values.every(v=>v===values[0]);
  parts.push(unit&&ids.length===1?`${fixed?'−':''}${amount} ${unit}`:`${label} ${fixed?'−':''}${amount}`);
 }
 return parts.join(' · ')||'Без затрат';
}
function spendSummary(quotes){
 const spends=quotes.map(q=>q.result?.itemSpends||[]);
 // The public projection identifies item fields by their label. If the same
 // label occurs twice, preserve both entries instead of dropping one.
 const keyed=spends.map(rows=>{const counts=new Map();return rows.map(e=>{const i=counts.get(e.name)||0;counts.set(e.name,i+1);return {...e,key:JSON.stringify([e.name,i])};});});
 const keys=[...new Set(keyed.flatMap(s=>s.map(v=>v.key)))];
 return keys.map(key=>{
  const entries=keyed.map(s=>s.find(v=>v.key===key)),name=entries.find(Boolean).name;
  const amounts=entries.map(e=>e?number(e.amount):0);
  if(amounts.some(a=>a===null||a<0))return `${name}: по результату`;
  const conditional=entries.some(e=>e?.conditional);
  return `${name} ${conditional?'до ':''}−${conditional?fmt(Math.max(...amounts)):range(amounts,'–')}`;
 }).join(' · ');
}
function priceDetails(quotes,defs,getQuote){
 return quotes.map(q=>{
  const value=getQuote(q);
  const text=!value?.costKnown?'Уточняется':(value.costs||[]).map(c=>`${resourceLabel(c.statId,defs).label} −${number(c.amount)===null?c.amount:fmt(number(c.amount))}`).join(' · ')||'Без затрат';
  return `${quotes.length>1?`${fmt(q.radius)} м: `:''}${text}`;
 }).join('\n');
}
// A mode may be offered at only some radii. Only those samples can
// explain why that mode cannot be prepared.
export function preparationRequirement(samples){
 if(!samples.length||samples.some(m=>!m?.requirement))return '';
 return samples.every(m=>m.requirement===samples[0].requirement)?samples[0].requirement:'Не выполнены условия подготовки';
}
export function reactionCardModel({rule,quotes=[],modeID='',statDefinitions={},radius=null,executionOverride,preview}){
 const selected=radius===null?null:quotes.find(q=>q.radius===radius);
 const active=radius===null?quotes:selected?[selected]:[];
 const variable=rule.trigger!=='defend'&&Number(rule.min_radius??rule.radius)<Number(rule.radius);
 const r=selected?.radius??radius??(variable?null:Number(rule.radius));
 const mode=q=>modeID?q.modes?.find(m=>m.id===modeID):(q.modes?.length===1?q.modes[0]:null);
 const multiple=active.some(q=>q.modes?.length>1&&!mode(q));
 const offered=active.filter(q=>mode(q)?.applicable!==false);
 const applicable=offered.filter(q=>!mode(q)?.requirement);
 const executionQuote=q=>mode(q)?.combat||q.execution;
 const execution=executionOverride??(multiple?'По способу':!active.length?'Уточняется':!applicable.length?'—':costSummary(applicable.map(executionQuote),statDefinitions));
 const spending=spendSummary(applicable);
 const trigger=({appearance:'На обнаружение',enter:'На вход',exit:'На выход',defend:'На воздействие'})[rule.trigger]||rule.trigger;
 const positionRule=rule.trigger==='defend'?'Без сектора':rule.end_turn?'Сразу завершает ход':'Снимается при отходе';
 const policy=rule.policy||(rule.auto?'auto':rule.policies?'manual':'ask');
 const modeLabel={auto:'Авто',manual:'Вручную',ask:'Спрашивать'}[policy];
 return {r,minimum:Number(rule.min_radius??rule.radius),maximum:Number(rule.radius),angle:Number(rule.angle??360),variable,spatial:rule.trigger!=='defend',trigger,modeLabel,auto:policy==='auto',
  geometry:rule.trigger==='defend'?'Ответ на действие':`${r===null?`${fmt(Number(rule.min_radius))}–${fmt(Number(rule.radius))}`:fmt(r)} м · ${fmt(Number(rule.angle??360))}°`,
  metrics:metrics(active.length?active:!variable&&!quotes.length&&preview?[{result:preview}]:[]),
  preparation:costSummary(active.map(q=>q.preparation),statDefinitions),execution:[execution,spending].filter(Boolean).join(' · '),
  preparationDetail:priceDetails(active,statDefinitions,q=>q.preparation),executionDetail:executionOverride??priceDetails(applicable,statDefinitions,executionQuote),
  preparationShort:active.length>0&&active.every(q=>q.preparation?.available===false),
  unavailable:active.length>0&&active.every(q=>mode(q)?.applicable===false||mode(q)?.requirement||q.preparation?.available===false||(rule.reserve_cost&&(mode(q)?.reserveAvailable??q.reserveAvailable)===false)),
  positionRule,detail:[trigger,positionRule,policy==='auto'?'Автоматическое исполнение':modeLabel,'До следующего своего хода',rule.visibility===false?'Видимость не требуется':'Требуется видимость',rule.reserve_cost?'Стоимость исполнения резервируется':'Стоимость исполнения при срабатывании'].join('\n')};
}
const NS='http://www.w3.org/2000/svg';
function svgNode(doc,tag,attributes){const n=doc.createElementNS(NS,tag);for(const [k,v] of Object.entries(attributes))n.setAttribute(k,String(v));return n;}
export function sectorPath(angle,radius,cy=32){
 const a=angle*Math.PI/360,x=Math.sin(a)*radius,y=Math.cos(a)*radius;
 return `M 32 ${cy} L ${32-x} ${cy-y} A ${radius} ${radius} 0 ${angle>180?1:0} 1 ${32+x} ${cy-y} Z`;
}
function miniature(doc,m,scale){
 const svg=svgNode(doc,'svg',{viewBox:'0 0 64 64','aria-hidden':'true',class:'reaction-miniature'});
 if(!m.spatial){svg.append(svgNode(doc,'path',{d:'M32 9 49 16v13c0 12-7 21-17 26-10-5-17-14-17-26V16Z',class:'reaction-shield'}),svgNode(doc,'path',{d:'M24 32l5 5 11-12',class:'reaction-shield-mark'}));return svg;}
 const narrow=m.angle<=180,cy=narrow?52:32,extent=narrow?Math.min(46,28/Math.max(.01,Math.sin(m.angle*Math.PI/360))):28;
 const denom=Math.max(m.maximum,Number(scale)||0),factor=denom>0?extent/denom:0;
 const shape=(r,cls)=>m.angle>=360?svgNode(doc,'circle',{cx:32,cy,r,class:cls}):svgNode(doc,'path',{d:sectorPath(m.angle,r,cy),class:cls});
 // Same scale for fixed near/far variants of the same source, where known.
 if(denom>m.maximum)svg.append(shape(extent,'reaction-sector-outline'));
 svg.append(shape(m.maximum*factor,'reaction-sector-outline'));
 svg.append(shape((m.r??m.minimum)*factor,'reaction-sector-fill'));
 if(m.variable&&m.r===null){const y=cy-m.maximum*factor+3;svg.append(svgNode(doc,'path',{d:`M32 ${cy-m.minimum*factor}V${y} M29 ${y+3} L32 ${y} L35 ${y+3}`,class:'reaction-shield-mark'}));}
 svg.append(svgNode(doc,'circle',{cx:32,cy,r:3.2,class:'reaction-sector-origin'}));return svg;
}
export function renderReactionCard(container,options){
 const doc=container.ownerDocument,m=reactionCardModel(options);
 const el=(tag,cls,text)=>{const n=doc.createElement(tag);if(cls)n.className=cls;if(text!=null)n.textContent=text;return n;};
 const body=el('span','reaction-main'),data=el('span','reaction-data'),top=el('span','reaction-geometry');
 top.append(el('strong','',m.geometry));top.title=m.detail;

 data.append(top,el('small','',m.positionRule));const result=el('span','reaction-metrics');
 for(const metric of m.metrics){const field=el('span','reaction-metric');field.title=`${metric.label}\n${metric.detail}`;if(metric.showLabel)field.append(el('small','',metric.label));field.append(el('strong','',metric.text));result.append(field);}
 if(m.metrics.length)data.append(result);body.append(miniature(doc,m,options.scale),data);
 const price=(label,value,detail)=>{const part=el('span','reaction-price');part.title=detail;part.append(el('small','',label),el('strong','',value));return part;};
 const left=el('span','reaction-left'),right=el('span','reaction-right'),prep=price('Подготовка',m.preparation,m.preparationDetail);
 if(m.preparationShort)prep.classList.add('insufficient');
 if(options.heading)left.append(options.heading);else if(options.name)left.append(el('strong','reaction-title',options.name));
 left.append(body,prep);
 const mode=el('span',`reaction-mode ${m.auto?'auto':'manual'}`),icon=svgNode(doc,'svg',{viewBox:'0 0 24 24',class:'reaction-mode-icon','aria-hidden':'true'});
 icon.append(svgNode(doc,'path',{d:m.auto?'m13 2-9 12h7l-1 8 10-12h-7z':'M5 3l6 17 2-7 7-2L5 3z M16 3v3 M21 7l-3 1 M3 15l-2 2'}));
 mode.append(icon,el('span','',m.modeLabel));
 right.append(el('small','reaction-trigger',m.trigger),mode,price('При срабатывании',m.execution,m.executionDetail));
 container.replaceChildren(left,right);
}
