import {btn,esc,ib,icon,clamp,menuButton} from './bestiary-layout.js';
import {folders} from './bestiary-actions.js';
import {ThumbnailPool} from '../characters/thumbnail-pool.js';
import {WorkPanel,syncPortraits,portrait,maximum,mergeRecipes,shares,sum,emptyState,selectOptions} from './bestiary-generation.js';
import {PaintArea} from './bestiary-paint.js';

const axes=['profession','species','gender','age','era','variation'];
const colors=['#87babe','#dab071','#b39ad7','#85b68d','#d48676','#91a3dd','#d090aa','#9cbe66','#cb9772','#77b6da','#b4ac86','#cc937f'];
const percent=n=>String(n/10).replace('.',',')+'%';
const field=(label,content)=>'<label class="form-field"><span>'+label+'</span>'+content+'</label>';
const num=(name,v,max,min=1,step=1)=>'<input type="number" name="'+name+'" value="'+v+'" min="'+min+'" max="'+max+'" step="'+step+'" required autofocus>';
const weightMap=(value,options)=>{
 if(value==='any')return Object.fromEntries(options.map(v=>[v.id,1]));
 if(typeof value==='string')return {[value]:1};
 if(Array.isArray(value))return Object.fromEntries(value.map(v=>[v,1]));
 return value||{};
};
export function inheritedDistribution(recipe,presets,key,options){
 const result=new Map();
 for(const entry of recipe.entries){
  const tags={...presets.get(entry.presetId)?.tags,...entry.overrides?.tags};
  const weights=weightMap(tags[key],options),total=sum(Object.values(weights));
  for(const [id,v] of Object.entries(weights))if(v>0&&entry[recipe.mode]>0)result.set(id,(result.get(id)||0)+v/total*entry[recipe.mode]);
 }
 return Object.fromEntries(result);
}
export function resizeShare(values,i,newValue){
 const rest=sum(values)-values[i];
 return values.map((v,j)=>i===j?newValue:(rest?v/rest:1/(values.length-1))*(1000-newValue));
}

export class BrushEditor extends WorkPanel {
 constructor(p,sources,mode,event){
  super(p);
  this.folder=p.explorer.folder;this.name='Новая кисть';this.presets=new Map();this.traits=[];
  this.show(this.header(this.name)+emptyState('Загрузка…'));
  this.load(sources,mode,event).catch(e=>{this.error(e);this.close();});
 }
 async load(sources,mode,event){
  const ids=sources.filter(e=>e.brush).map(e=>e.id),byId=new Map();
  let length=sources.length-ids.length;
  for(let i=0;i<ids.length;i+=64){
   const data=await this.api.query({op:'brushes',ids:ids.slice(i,i+64),limit:64});
   if(!this.active)return;
   for(const {brush} of data.items){
    length+=brush.recipe.entries.length;
    if(length>512)throw Error('В составе может быть до 512 строк');
    byId.set(brush.id,brush);
   }
  }
  const parts=sources.map(e=>e.brush?byId.get(e.id):e);
  if(parts.length===1&&parts[0].recipe){
   const brush=parts[0];
   this.source={brushId:brush.id,revision:brush.revision};this.name=brush.name;this.folder=sources[0].folder;
  }
  for(let offset=0;this.active;offset+=64){
   const data=await this.api.query({op:'catalog',offset,limit:64});
   this.fields=data.fields;
   for(const v of Object.values(this.fields))v.values=(v.values||[]).filter(x=>!x.reason);
   for(const preset of data.presets||[])this.presets.set(preset.id,preset);
   this.traits.push(...data.traits||[]);
   if(offset+64>=Math.max(data.presetCount,data.traitCount))break;
  }
  if(!this.active)return;
  if(!parts.length){
   const presets=[...this.presets.values()];
   if(!presets.length)throw Error('Для кисти нужен хотя бы один шаблон. Импортируйте TOML в коллекцию.');
   const bases=presets.filter(e=>e.brushOnly);
   if(bases.length===1)parts.push(bases[0]);
   else{
    const f=await this.p.actions.dialog('Новая кисть',field('Шаблон','<select name="preset">'+selectOptions(bases.length?bases:presets)+'</select>'),'Продолжить');
    if(!f||!this.active)return this.close();
    parts.push(this.presets.get(f.get('preset')));
   }
  }
  this.recipe=this.source?parts[0].recipe:mergeRecipes(parts);
  if(mode==='multiple'){
   this.recipe.mode='count';
   for(const entry of this.recipe.entries){delete entry.weight;entry.count=parts.length===1?3:1;}
  }
  this.recipe.overrides||={};this.recipe.simulation||={enabled:false};
  this.initial=structuredClone(this.recipe);
  if(mode==='draw')this.startPaint(event);
  if(!this.paint)this.render();
 }
 get exact(){return this.recipe.mode==='count';}
 get entries(){return this.recipe.entries;}
 get overrides(){return this.recipe.overrides;}
 get dirty(){return JSON.stringify(this.recipe)!==JSON.stringify(this.initial);}
 get limit(){return maximum(this.recipe);}
 get intent(){
  const tagged=new Set(this.tagged);
  const entries=this.entries.map(e=>({...e,fixed:!!tagged.size&&!tagged.has(e)}));
  return {...this.source,recipe:{...this.recipe,entries}};
 }
 get tagged(){return this.entries.filter(e=>this.presets.get(e.presetId)?.brushOnly||this.presets.get(e.presetId)?.tags||Object.keys(e.overrides?.tags||{}).length);}
 label(entry){return entry.part||this.presets.get(entry.presetId)?.name||entry.presetId;}
 options(axis){return axis==='mix'?[...this.presets.values()]:this.fields[axis].values;}
 distribution(axis){
  if(axis==='mix')return this.entries.map((e,i)=>({id:i,name:this.label(e),weight:e[this.recipe.mode],color:colors[i%colors.length]}));
  const options=this.options(axis),tags=this.overrides.tags||{};
  const weights=Object.hasOwn(tags,axis)?weightMap(tags[axis],options):inheritedDistribution(this.recipe,this.presets,axis,options);
  const values=options.map((v,i)=>({...v,weight:weights[v.id],color:colors[i%colors.length]})).filter(v=>v.weight>0);
  return values;
 }
 assign(axis,parts,weights){
  if(axis==='mix')this.entries.forEach((v,i)=>v[this.recipe.mode]=weights[i]);
  else (this.overrides.tags??={})[axis]=Object.fromEntries(parts.map((v,i)=>[v.id,weights[i]]));
 }
 line(axis){
  const mix=axis==='mix',exact=mix&&this.exact,parts=this.distribution(axis),s=shares(parts.map(v=>v.weight));
  const restore=Object.hasOwn(this.overrides.tags||{},axis)?ib('restoreAxis','reset','Вернуть распределение из шаблонов'):'';
  const actions=mix?btn('units',exact?'В штуках':'В долях','quiet','title="Переключить доли и количество"'):restore;
  const title=mix?'Состав':this.fields[axis].name;
  let pos=0;
  const bar=parts.map(({name,color},i)=>{
   const left=pos;pos+=s[i];
   const tip=esc(name+' · '+percent(s[i]));
   const grip=i===parts.length-1||exact?'':'<span role="slider" tabindex="0" aria-label="'+esc(name+' и '+parts[i+1].name)+'" aria-valuenow="'+s[i]/10+'" aria-valuemin="0.1" aria-valuemax="'+(s[i]+s[i+1]-1)/10+'" class="bc-grip" data-gap="'+i+'" style="left:'+pos/10+'%"></span>';
   return '<button class="bc-slice" data-act="portion" data-i="'+i+'" title="'+tip+'" aria-label="'+tip+'" style="background:'+color+';left:'+left/10+'%;width:'+s[i]/10+'%"></button>'+grip;
  }).join('');
  const legend=parts.map(({name,weight,color},i)=>btn('portion','<i style="background:'+color+'"></i>'+esc(name)+' <b>'+(exact?weight+' шт.':percent(s[i]))+'</b>','bc-key','data-i="'+i+'"')).join('');
  return '<div class="bc-dist" data-axis="'+axis+'"><div class="row"><strong class="spacer">'+title+'</strong>'+actions+ib('addPart','plus','Добавить · '+title)+'</div>'+
   (bar?'<div class="bc-track">'+bar+'</div><div class="bc-legend">'+legend+'</div>':'<small class="muted">Не задано</small>')+'</div>';
 }
 render(){
  const o=this.overrides,tagged=this.tagged,mix=this.entries.length>1||this.exact||!this.presets.get(this.entries[0].presetId)?.brushOnly;
  const count=(o.include?.length||0)+(o.exclude?.length||0)+Object.keys(o.chance||{}).length;
  const scope=tagged.length&&tagged.length!==this.entries.length;
  const visibleAxes=axes.filter((a,i)=>i<4||o.tags?.[a]||this.entries.some(e=>this.presets.get(e.presetId)?.tags?.[a]));
  this.show(this.header(this.name+(this.dirty?' ·':''),btn('save','Сохранить','quiet')+ib('brushMenu','more','Действия с кистью'))+
   '<div class="bc-scroll"><div class="row bc-faces"><div class="bc-preview spacer"></div>'+ib('rerun','roll','Обновить примеры')+'</div><div class="error" role="status"></div>'+
   (mix?this.line('mix'):'')+(scope?'<p class="subtle">Распределения для '+esc(tagged.map(e=>this.label(e)).join(', '))+'</p>':'')+
   (tagged.length||o.tags&&Object.keys(o.tags).length?visibleAxes.map(a=>this.line(a)).join(''):'')+
   '<div class="bc-more">'+btn('extras',icon('gear')+' Дополнительно','quiet')+(count?' · Черты '+count:'')+'</div></div>'+
   '<div class="bc-foot row"><label class="row spacer">Максимум '+(this.exact?'<b>'+this.limit+'</b>':'<input aria-label="Максимум" type="number" min="1" max="512" name="maximum" placeholder="∞" value="'+(this.limit||'')+'">')+'</label>'+btn('paint',icon('brush')+' Рисовать','primary')+'</div>');
  const max=this.root.querySelector('[name=maximum]');
  if(max)max.oninput=()=>{
   if(!max.validity.valid)return;
   if(max.value)this.recipe.total=Number(max.value);else delete this.recipe.total;
   this.examples();
  };
  this.bindHandles();this.examples();
 }
 bindHandles(){
  for(const row of this.root.querySelectorAll('[data-axis]')){
   const axis=row.dataset.axis;
   let move;
   const shift=(handle,parts,values,delta)=>{
    const i=+handle.dataset.gap,both=values[i]+values[i+1];
    if(both<2)return;
    const next=values.slice();
    next[i]=clamp(values[i]+delta,1,both-1);next[i+1]=both-next[i];
    this.assign(axis,parts,next);
    const pos=sum(next.slice(0,i+1))/10+'%';
    handle.style.left=handle.nextElementSibling.style.left=pos;
    handle.previousElementSibling.style.width=next[i]/10+'%';
    handle.nextElementSibling.style.width=next[i+1]/10+'%';
    handle.setAttribute('aria-valuenow',next[i]/10);
    const keys=row.querySelectorAll('b');
    for(const j of [i,i+1])keys[j].textContent=percent(next[j]);
   };
   row.onpointerdown=e=>{
    const h=e.target.closest('.bc-grip');if(!h||e.button!==0)return;
    e.preventDefault();h.setPointerCapture(e.pointerId);
    const parts=this.distribution(axis);
    move={h,x:e.clientX,width:h.parentNode.clientWidth,parts,values:shares(parts.map(p=>p.weight))};
   };
   row.onpointermove=e=>{if(move)shift(move.h,move.parts,move.values,Math.round((e.clientX-move.x)*1000/move.width));};
   row.onpointerup=row.onpointercancel=()=>{if(move){move=null;this.render();}};
   row.onkeydown=e=>{
    if(!e.target.matches('.bc-grip')||!['ArrowLeft','ArrowRight'].includes(e.key))return;
    e.preventDefault();e.stopPropagation();
    const parts=this.distribution(axis),idx=+e.target.dataset.gap;
    shift(e.target,parts,shares(parts.map(p=>p.weight)),(e.key==='ArrowRight'?1:-1)*(e.shiftKey?1:10));
    this.render();this.root.querySelectorAll('[data-axis="'+axis+'"] .bc-grip')[idx]?.focus();
   };
  }
 }
 examples(){
  clearTimeout(this.timer);
  const rev=this.rev=(this.rev||0)+1;
  this.timer=setTimeout(async()=>{
   if(!this.active||this.paint)return;
   const el=this.root.querySelector('.bc-preview'),err=this.root.querySelector('.error');
   try{
    const data=await this.api.query({op:'samples',...this.intent,amount:Math.min(6,this.limit||6)});
    if(!this.active||rev!==this.rev||!el.isConnected)return;
    this.samples=data.members;
    el.innerHTML=this.samples.map(({instance,effective},i)=>btn('sample',portrait({...instance,avatarAssetId:effective.avatarAssetId}),'bc-face','data-i="'+i+'" title="'+esc(instance.name)+'"')).join('');
    err.textContent=data.warnings?.[0]||'';this.sync();
   }catch(e){if(rev===this.rev)err.textContent=e.message;}
  },180);
 }
 async sample(i){
  const {instance:c,effective:s,statNames,items}=this.samples[i],g=c.generation;
  const tags=Object.entries(g?.tags||{}).map(([k,v])=>this.fields[k]?.values.find(x=>x.id===v)?.name||v);
  const traits=g?.sources?.filter(v=>v.trait).map(v=>v.name);
  const stats=[...Object.entries(s.stats||{}).map(([k,v])=>(statNames[k]||k)+' · '+v.value),...Object.entries(s.resources||{}).map(([k,v])=>(statNames[k]||k)+' · '+v.current.value+' / '+v.initial.value)];
  const pool=new ThumbnailPool(this.o.thumb);
  const summary=(name,list)=>'<div><b>'+name+'</b><p>'+esc(list?.join(', ')||'—')+'</p></div>';
  await this.p.actions.dialog(c.name,'<div class="bc-portrait">'+portrait({...c,avatarAssetId:s.avatarAssetId})+'</div>'+summary('Признаки',tags)+summary('Черты',traits)+summary('Характеристики',stats)+summary('Инвентарь',Object.entries(items).map(([name,n])=>name+(n>1?' × '+n:''))),'Готово','',false,form=>syncPortraits(pool,form));
  pool.destroy();
 }
 async add(axis){
  if(axis==='mix'&&(this.entries.length>=512||this.exact&&this.limit>=512))return this.o.toast('Достигнут предел состава');
  const parts=this.distribution(axis),mix=axis==='mix';
  const choices=this.options(axis).filter(v=>mix?!this.entries.some(x=>x.presetId===v.id&&!x.part):!parts.some(x=>x.id===v.id));
  if(!choices.length)return this.o.toast('Все варианты уже добавлены');
  const f=await this.p.actions.dialog(mix?'Добавить шаблон':this.fields[axis].name,'<select name="option">'+selectOptions(choices)+'</select>','Добавить');
  if(!f||!this.active)return;
  const id=f.get('option'),values=parts.map(v=>v.weight);
  if(mix)this.entries.push({presetId:id,[this.recipe.mode]:1});
  if(!mix||!this.exact)this.assign(axis,[...parts,{id}],[...values,values.length?sum(values)/values.length:1]);
  this.render();
 }
 async edit(axis,i){
  const mix=axis==='mix',parts=this.distribution(axis),exact=mix&&this.exact,n=parts.length;
  const values=parts.map(v=>v.weight),v=values[i];
  const body=exact?field('Количество',num('value',v,512-this.limit+v)):n>1?field('Доля, %',num('value',shares(values)[i]/10,99.9,.1,.1)):'<p>Единственное значение занимает всю полосу.</p>';
  const f=await this.p.actions.dialog(parts[i].name,body+(n>1?btn('restore','Убрать','danger'):''),'Готово');
  if(!f||!this.active)return;
  if(f.get('action')==='restore'){
   if(mix){
    this.entries.splice(i,1);
    if(!this.exact&&this.entries.every(e=>!e.weight))for(const e of this.entries)e.weight=1;
   }
   else{parts.splice(i,1);values.splice(i,1);this.assign(axis,parts,values);}
  }else if(exact)this.entries[i].count=+f.get('value');
  else if(n>1)this.assign(axis,parts,resizeShare(values,i,Math.round(+f.get('value')*10)));
  this.render();
 }
 units(){
  const exact=this.exact,mode=exact?'weight':'count';
  const values=this.entries.map(e=>e[this.recipe.mode]);
  const weights=exact?values:shares(values,Math.max(values.length,this.limit),true,true);
  if(exact)this.recipe.total=this.limit;else delete this.recipe.total;
  this.entries.forEach((e,i)=>{delete e[this.recipe.mode];e[mode]=weights[i];});
  this.recipe.mode=mode;this.render();
 }
 async extras(){
  const sim=this.recipe.simulation,o=this.overrides;
  const rows=this.traits.map((t,i)=>{
   const v=o.exclude?.includes(t.id)?'exclude':o.include?.includes(t.id)?100:o.chance?.[t.id]!=null?+(o.chance[t.id]*100).toFixed(3):'';
   return '<label class="row bc-trait" title="'+esc(t.description)+'"><span class="spacer">'+esc(t.name)+'</span><select name="mode'+i+'">'+selectOptions([{id:'',name:'Из шаблона'},{id:'chance',name:'Вероятность'},{id:'exclude',name:'Исключить'}],v==='exclude'?v:v===''?'':'chance')+'</select><input name="chance'+i+'" type="number" min="0" max="100" step="any" value="'+(typeof v==='number'?v:50)+'" required> %</label>';
  }).join('');
  const f=await this.p.actions.dialog('Дополнительно',btn('restore',icon('plus')+' Добавить шаблон','quiet')+
   (rows?'<strong>Черты</strong>'+rows:'')+field('Группы симуляции','<input name="groups" placeholder="Через запятую" value="'+esc(sim.groups?.join(', '))+'">')+
   '<label class="row"><input type="checkbox" name="enabled" '+(sim.enabled?'checked':'')+'>Включить симуляцию</label>','Готово','',false,form=>{
    for(const row of form.querySelectorAll('.bc-trait')){
     const select=row.querySelector('select');
     select.onchange=()=>row.querySelector('input').disabled=select.value!=='chance';select.onchange();
    }
   });
  if(!f||!this.active)return;
  if(f.get('action')==='restore')return this.add('mix');
  const chance=Object.create(null),exclude=[],include=[];
  this.traits.forEach(({id},i)=>{
   if(f.get('mode'+i)==='exclude')exclude.push(id);
   if(f.get('mode'+i)==='chance'){
    const probability=Number(f.get('chance'+i))/100;
    if(probability===1&&o.include?.includes(id))include.push(id);else chance[id]=probability;
   }
  });
  delete o.include;delete o.chance;delete o.exclude;
  if(include.length)o.include=include;
  if(exclude.length)o.exclude=exclude;if(Object.keys(chance).length)o.chance=chance;
  this.recipe.simulation={enabled:f.has('enabled'),groups:f.get('groups').split(',').map(s=>s.trim()).filter(Boolean)};
  this.render();
 }
 async save(copy=false){
  const data=this.p.data,name=this.name+(copy?' · копия':'');
  const f=await this.p.actions.dialog('Сохранить кисть',field('Название','<input name="name" maxlength="60" required autofocus value="'+esc(name)+'">')+folders(data,this.folder));
  if(!f||!this.active)return;
  const title=f.get('name').trim(),folder=f.get('folder');
  if(data.brushes.some(e=>e.name===title&&(copy||this.source?.brushId!==e.id)))return this.o.toast('Кисть с таким названием уже есть');
  const result=await this.submit('brushSave',{generation:{...this.intent,name:title,folder,copy}});
  if(!this.active)return;
  this.close();this.p.revealAfterRefresh('collection',folder,['b:'+result.brushId]);this.o.toast('Кисть сохранена');
 }
 async act(a,b){
  const axis=b?.closest('[data-axis]')?.dataset.axis,i=Number(b?.dataset.i);
  try{
   const max=this.root.querySelector('[name=maximum]');
   if(!this.recipe||max&&!max.reportValidity())return;
   switch(a){
    case 'restoreAxis':delete this.overrides.tags[axis];return this.render();
    case 'rerun':return this.examples();
    case 'sample':return await this.sample(i);
    case 'units':return this.units();
    case 'portion':return await this.edit(axis,i);
    case 'addPart':return await this.add(axis);
    case 'extras':return await this.extras();
    case 'save':case 'copy':return await this.save(a==='copy');
    case 'paint':return this.startPaint();
    case 'reset':this.recipe=structuredClone(this.initial);return this.render();
    case 'brushMenu':{
     const r=b.getBoundingClientRect();
     return this.p.actions.menu((this.source?menuButton('copy','plus','Сохранить как новую'):'')+menuButton('reset','reset','Отменить правки')+menuButton('extras','gear','Дополнительно'),r.right-230,r.bottom,a=>this.act(a));
    }
   }
  }catch(e){this.error(e);}
 }
 startPaint(event){
  if(!this.o.canPaint())return this.o.toast('Сначала завершите текущую операцию на карте');
  clearTimeout(this.timer);
  this.paint=new PaintArea(this,event);
 }
 back(){
  if(this.saving)return;
  if(!this.paint)return this.close();
  this.paint.close();this.paint=null;this.render();
 }
 close(){clearTimeout(this.timer);this.paint?.close();super.close();}
}
