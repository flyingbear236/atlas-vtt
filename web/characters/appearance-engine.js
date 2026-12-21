// Canvas renderer and declarative pack interpreter from atlas-appearance-generator 1.1.0.
export const AtlasAppearance=(()=>{
 'use strict';
 const FORMAT='atlas-appearance-pack', AVATAR_FORMAT='atlas-appearance-record', CORE='atlas.core';
 const own=(o,k)=>o!=null&&Object.prototype.hasOwnProperty.call(o,k);
 const obj=x=>x!==null&&typeof x==='object'&&!Array.isArray(x);
 const idOK=s=>typeof s==='string'&&/^[a-z][a-z0-9._:-]{0,80}$/.test(s);
 const templateOK=s=>typeof s==='string'&&/^[a-z][a-z0-9._:-]*(?:\/[a-z0-9._-]+)*$/.test(s)&&s.length<=160;
 const colorOK=s=>typeof s==='string'&&/^#[0-9a-f]{6}([0-9a-f]{2})?$/i.test(s);
 const assert=(cond,msg)=>{if(!cond)throw new Error(msg);};
 const bounded=(n,min,max)=>typeof n==='number'&&Number.isFinite(n)&&n>=min&&n<=max;
 const array=(v,msg)=>{assert(Array.isArray(v),msg);return v;};
 const object=(v,msg)=>{assert(obj(v),msg);return v;};
 const labelOK=s=>typeof s==='string'&&s.length>0&&s.length<=160;
 const copy=x=>JSON.parse(JSON.stringify(x));
 const dict=()=>Object.create(null);
 const byId=list=>Object.fromEntries(list.map(x=>[x.id,x]));
 const LAYERS=Object.freeze({background:true,anatomy_back:true,body_face:true,clothes:true,headwear:true,anatomy_front:true,accessories:true});
 const ARRAYS=['species','genders','eras','backgrounds','accessories','hairColors','professions'];
 const MAPS=['outfitPalettes','rigProfiles','headwearFittings'];
 const GEOMETRY=['templates','anatomies','clothes','headwear','eyewear'];
 const genderPool=(c,id)=>{const g=c.genders.find(x=>x.id===id);return g.resolveTo||[id];};
 const matchesVariant=(v,sp,gender)=>!v.when||((!v.when.species||v.when.species.includes(sp))&&(!v.when.genders||v.when.genders.includes(gender)));
 const outfitChoices=(base,sp,gender)=>[{id:'base',label:base.label,weight:1,outfit:base},...(base.variants||[]).filter(v=>matchesVariant(v,sp,gender)).map(v=>({id:v.id,label:v.label,weight:v.weight??1,outfit:{...base,...v}}))];
 function availableVariants(c,sp,era,profession,gender){
  const base=c.professions.find(p=>p.id===profession).outfits[era],all=new Map();
  for(const g of genderPool(c,gender))for(const v of outfitChoices(base,sp,g))all.set(v.id,v);
  return [...all.values()].map(({id,label})=>({id,label}));
 }
 const safeKey=k=>!['__proto__','prototype','constructor'].includes(k);
 function checkTree(v,depth=0,counter={n:0}){
  assert(depth<=32&&++counter.n<=300000,'Пакет превышает ограничение структуры.');
  if(v===null||typeof v==='boolean')return;
  if(typeof v==='number'){assert(bounded(v,-1e6,1e6),'Недопустимое число.');return;}
  if(typeof v==='string'){assert(v.length<=20000,'Слишком длинная строка.');return;}
  assert(typeof v==='object','Допустимы только JSON-данные.');
  if(Array.isArray(v)){assert(v.length<=12000,'Слишком большой массив.');for(const x of v)checkTree(x,depth+1,counter);}
  else for(const [k,x] of Object.entries(v)){assert(safeKey(k)&&k.length<=180,'Запрещённый ключ: '+k);checkTree(x,depth+1,counter);}
 }
 function pathGet(env,ref){
  const seg=ref.slice(1).split('.');let v=env;
  for(const key of seg){assert(safeKey(key)&&own(v,key),'Неизвестная ссылка '+ref);v=v[key];}return v;
 }
 const scalarOps=new Set(['add','sub','mul','min','max','mix']);
 function exprValid(e,kind,depth=0){
  assert(depth<12,'Слишком сложное выражение.');
  if(typeof e==='number'){assert(kind!=='color'&&bounded(e,-2000,2000),'Недопустимая координата.');return;}
  if(typeof e==='string'){
   if(e[0]==='$'){assert(/^\$[a-zA-Z][a-zA-Z0-9]*(\.[a-zA-Z0-9_]+)+$/.test(e)&&e.length<100,'Недопустимая ссылка '+e);return;}
   assert(kind!=='number'&&colorOK(e),'Недопустимый цвет '+e);return;
  }
  assert(Array.isArray(e)&&scalarOps.has(e[0]),'Неизвестное выражение.');
  const [op,...a]=e;
  if(op==='mix'){assert(kind!=='number'&&a.length===3,'Некорректный mix.');exprValid(a[0],'color',depth+1);exprValid(a[1],'color',depth+1);exprValid(a[2],'number',depth+1);}
  else {assert(kind!=='color'&&a.length>=2&&a.length<=10&&(['min','max'].includes(op)||a.length===2),'Некорректная арифметика.');a.forEach(x=>exprValid(x,'number',depth+1));}
 }
 function shade(a,b,t=.5){
  assert(colorOK(a)&&colorOK(b)&&bounded(t,0,1),'Некорректное смешивание цветов.');
  return '#'+[1,3,5].map(i=>Math.round(parseInt(a.slice(i,i+2),16)*(1-t)+parseInt(b.slice(i,i+2),16)*t).toString(16).padStart(2,'0')).join('');
 }
 function evalExpr(e,env,depth=0){
  assert(depth<=14,'Слишком глубокое выражение.');
  if(typeof e==='number')return e;
  if(typeof e==='string')return e[0]==='$'?pathGet(env,e):e;
  const [op,...raw]=e, v=raw.map(x=>evalExpr(x,env,depth+1));
  if(op==='mix')return shade(v[0],v[1],v[2]);
  assert(v.every(n=>bounded(n,-1e5,1e5)),'Ожидалось число.');
  const result=op==='add'?v[0]+v[1]:op==='sub'?v[0]-v[1]:op==='mul'?v[0]*v[1]:op==='min'?Math.min(...v):op==='max'?Math.max(...v):NaN;
  assert(bounded(result,-1e5,1e5),'Недопустимое вычисление.');return result;
 }
 function validateCommand(cmd){
  assert(Array.isArray(cmd),'Команда должна быть массивом.');const [op,...a]=cmd;
  const n=x=>exprValid(x,'number'),c=x=>exprValid(x,'color');
  const pt=p=>{assert(Array.isArray(p)&&p.length===2,'Некорректная точка.');p.forEach(n);};
  const pts=(v,min)=>{assert(Array.isArray(v)&&v.length>=min&&v.length<=128,'Некорректный контур.');v.forEach(pt);};
  if(op==='poly'||op==='line'){assert(op==='poly'?a.length===2:a.length===2||a.length===3,'Некорректная линия/полигон.');pts(a[0],op==='poly'?3:2);c(a[1]);if(a[2]!==undefined)n(a[2]);}
  else if(['ellipse','rect','strokeEllipse'].includes(op)){assert(a.length===(op==='strokeEllipse'?6:5),'Некорректная фигура.');a.slice(0,4).forEach(n);c(a[4]);if(a[5]!==undefined)n(a[5]);}
  else if(op==='curve'){assert(a.length===6,'Некорректная кривая.');pt(a[0]);pt(a[1]);if(a[2]!==null)pt(a[2]);pt(a[3]);c(a[4]);n(a[5]);}
  else throw Error('Неизвестная команда рисования: '+op);
 }
 function validateRaw(p){
  checkTree(p);assert(obj(p)&&p.format===FORMAT&&p.schemaVersion===1,'Ожидается пакет ATLAS формата atlas-appearance-pack / 1.');
  assert(idOK(p.id)&&typeof p.version==='string'&&/^\d+\.\d+\.\d+$/.test(p.version)&&labelOK(p.label),'Некорректные ID, версия или название пакета.');
  const top=new Set(['format','schemaVersion','id','version','label','description','dependencies','reference','backgroundDesign','defaults','authoring','data','geometry']);
  for(const k of Object.keys(p))assert(top.has(k),'Неизвестное поле пакета: '+k);
  if(p.id!==CORE)assert(!p.reference&&!p.backgroundDesign&&!p.defaults,'Расширение не может переопределять базовые правила.');
  array(p.dependencies||[],'dependencies должен быть массивом.').forEach(d=>assert(obj(d)&&idOK(d.id)&&typeof d.version==='string'&&/^\d+\.\d+\.\d+$/.test(d.version)&&d.id!==p.id,'Некорректная зависимость.'));
  const d=object(p.data,'Отсутствует data.'),g=object(p.geometry,'Отсутствует geometry.');
  for(const k of Object.keys(d))assert([...ARRAYS,...MAPS,'compatibility','outfitAdditions'].includes(k),'Неизвестная секция данных: '+k);
  for(const k of Object.keys(g))assert(GEOMETRY.includes(k),'Неизвестная секция геометрии: '+k);
  for(const k of ARRAYS)if(own(d,k))for(const item of array(d[k],k+' должен быть массивом.'))assert(obj(item)&&idOK(item.id)&&(k==='hairColors'||labelOK(item.label)),k+': некорректный элемент.');
  for(const k of [...MAPS,'compatibility','outfitAdditions'])if(own(d,k))for(const [id,v] of Object.entries(object(d[k],k+' должен быть объектом.')))assert(idOK(id)&&v!==null,k+': некорректный ID '+id);
  for(const k of GEOMETRY)if(own(g,k))for(const [id,v] of Object.entries(object(g[k],k+' должен быть объектом.'))){
   if(k==='templates'){
    assert(templateOK(id)&&id.startsWith(p.id+':'),'Шаблон должен иметь пространство имён '+p.id+': '+id);
    assert(Array.isArray(v)&&v.length<=500,'Слишком сложный шаблон '+id);v.forEach(validateCommand);
   }else assert(idOK(id)&&v!==null,'Некорректный ID геометрии '+id);
  }
  return p;
 }
 function axis(src,dst){
  assert(src.length===dst.length&&src.length>=2&&src.length<=40&&src.every((v,i)=>bounded(v,-1000,1000)&&(!i||v>src[i-1]))&&dst.every((v,i)=>bounded(v,-1000,1000)&&(!i||v>=dst[i-1])),'Некорректная ось посадки.');
  return value=>{let i=0;while(i<src.length-2&&value>src[i+1])i++;return dst[i]+(value-src[i])*(dst[i+1]-dst[i])/(src[i+1]-src[i]);};
 }
 function attachment(c,rig,fit,part){
  const ref=c.reference,env={rig,fit};
  if(part==='headwear'){
   const xs=ref.headwear.x,ys=ref.headwear.y,xf=xs.from.map(v=>evalExpr(v,env)),xt=xs.to.map(v=>evalExpr(v,env)),yf=ys.from.map(v=>evalExpr(v,env)),yt=ys.to.map(v=>evalExpr(v,env));
   const cl=ref.headwear.clearance,minimum=cl&&rig[cl.minimumField],top=cl&&evalExpr(cl.from,env);
   if(minimum&&bounded(top,0,cl.before)&&top>0&&top<cl.before&&axis(yf,yt)(top)<minimum){
    const idx=yf.findIndex(v=>v>top);
    if(idx>0){yf.splice(idx,0,top);yt.splice(idx,0,minimum);}
   }
   return {x:axis(xf,xt),y:axis(yf,yt),profile:fit};
  }
  const axes=part==='torso'?ref.torso:{x:ref.eyes[String(rig.eyes.length)]?.x,y:ref.eyes.y};
  assert(axes.x&&axes.y,'Нет схемы посадки аксессуаров.');
  const build=a=>axis(a.from.map(v=>evalExpr(v,env)),a.to.map(v=>evalExpr(v,env)));
  return {x:build(axes.x),y:build(axes.y),single:rig.eyes.length===1};
 }
 function sourceOrder(packs){
  const by=new Map();for(const p of packs){validateRaw(p);assert(!by.has(p.id),'Повтор пакета '+p.id);by.set(p.id,p);}
  assert(by.has(CORE),'Необходим базовый пакет atlas.core.');
  const core=by.get(CORE);assert(!(core.dependencies||[]).length,'Базовый пакет не должен зависеть от расширений.');
  const ordered=[],done=new Set(),active=new Set();
  function visit(p){if(done.has(p.id))return;assert(!active.has(p.id),'Циклическая зависимость: '+p.id);active.add(p.id);
   for(const d of p.dependencies||[]){assert(by.has(d.id),'Пакету '+p.id+' необходим '+d.id);assert(by.get(d.id).version===d.version,'Несовместимая версия '+d.id);visit(by.get(d.id));}
   active.delete(p.id);done.add(p.id);ordered.push(p);
  }
  visit(core);for(const p of packs)visit(p);return ordered;
 }
 function buildCatalog(packs){
  assert(Array.isArray(packs)&&packs.length<=24,'Максимум 24 активных пакета.');
  const ordered=sourceOrder(packs),core=ordered[0];
  const c={schema:'atlas.appearance.catalog',version:3,reference:core.reference,backgroundDesign:core.backgroundDesign,defaults:core.defaults,authoring:core.authoring,geometry:dict(),compatibility:dict(),owners:dict(),packages:ordered.map(p=>({id:p.id,version:p.version,label:p.label}))};
  for(const k of ARRAYS){c[k]=[];c.owners[k]=dict();}for(const k of MAPS)c[k]=dict();for(const k of GEOMETRY)c.geometry[k]=dict();
  for(const pack of ordered){
   const d=pack.data,g=pack.geometry;
   for(const k of ARRAYS){for(const v of d[k]||[]){assert(!own(c.owners[k],v.id),'Конфликт '+k+': '+v.id);c.owners[k][v.id]=pack.id;c[k].push(k==='professions'?{...v,outfits:{...v.outfits}}:v);}}
   for(const k of MAPS)for(const [id,v] of Object.entries(d[k]||{})){assert(!own(c[k],id),'Конфликт '+k+': '+id);c[k][id]=v;}
   for(const k of GEOMETRY)for(const [id,v] of Object.entries(g[k]||{})){assert(!own(c.geometry[k],id),'Конфликт геометрии: '+id);c.geometry[k][id]=v;}
   for(const [sp,eras] of Object.entries(d.compatibility||{})){
    const row=c.compatibility[sp]||(c.compatibility[sp]=dict());
    for(const [era,ids] of Object.entries(object(eras,'Некорректная совместимость '+sp)))row[era]=[...new Set([...(row[era]||[]),...array(ids,'Некорректный список профессий.')])];
   }
  }
  const professions=byId(c.professions);
  for(const pack of ordered)for(const [id,outfits] of Object.entries(pack.data.outfitAdditions||{})){
   assert(own(professions,id),'Неизвестная профессия '+id);for(const [era,o] of Object.entries(object(outfits,'Некорректные комплекты.'))){assert(!own(professions[id].outfits,era),'Комплект уже определён: '+id+'/'+era);professions[id].outfits[era]=o;}
  }
  validateCatalog(c);
  return c;
 }
 function validateCatalog(c){
  assert(c.reference?.canvas?.width===220&&c.reference?.canvas?.height===220&&obj(c.defaults)&&obj(c.backgroundDesign),'Неподдерживаемая базовая система координат.');
  const g=c.geometry,t=g.templates, species=byId(c.species), eras=byId(c.eras), professions=byId(c.professions), backgrounds=byId(c.backgrounds), hairs=byId(c.hairColors), genders=byId(c.genders), accessories=byId(c.accessories);
  assert(c.species.length<=200&&c.professions.length<=200&&c.eras.length<=32&&Object.keys(t).length<=3000,'Каталог превышает лимит.');
  const has=(o,k,msg)=>assert(typeof k==='string'&&own(o,k),msg+': '+k);
  const checkPalette=(v,keys)=>{assert(obj(v)&&idOK(v.id)&&labelOK(v.label),'Некорректная палитра.');for(const k of keys)assert(colorOK(v[k]),'Некорректный цвет '+v.id+'/'+k);for(const [k,val] of Object.entries(v))if(!['id','label'].includes(k))assert(colorOK(val),'Некорректное поле палитры '+k);};
  function ids(list,msg){const set=new Set();assert(list.length>0&&list.length<=256,msg);for(const v of list){assert(idOK(v.id)&&!set.has(v.id),msg+': '+v.id);set.add(v.id);}}
  const point=p=>assert(Array.isArray(p)&&p.length===2&&p.every(x=>bounded(x,0,220)),'Некорректная опорная точка.');
  const pair=p=>{assert(Array.isArray(p)&&p.length===2,'Ожидаются две опоры.');p.forEach(point);};
  const template=id=>has(t,id,'Неизвестный шаблон');
  const commands=(id,env)=>{
   template(id);for(const cmd of t[id]){const args=cmd.slice(1).map(x=>evalTree(x,env));checkResolved(cmd[0],args);}
  };
  const hairExample=c.hairColors[0]||{color:'#555555'};
  const neutral={skin:{base:'#a0a0a0',shade:'#555555',light:'#cccccc',iris:'#eeeeaa',accent:'#aa7733'},cloth:{main:'#777777',shade:'#333333',trim:'#999999'},hair:hairExample,background:{color:'#cccccc',shade:'#333333'},layout:{headTop:42},rig:{},var:dict()};
  for(const b of c.backgrounds){assert(colorOK(b.color)&&colorOK(b.shade),'Некорректный фон '+b.id);}
  for(const h of c.hairColors)assert(colorOK(h.color),'Некорректный цвет волос '+h.id);
  for(const gender of c.genders){
   assert(Array.isArray(gender.hairChoices)&&gender.hairChoices.length&&gender.hairChoices.every(idOK),'Не задан список причёсок '+gender.id);
   if(own(gender,'resolveTo'))assert(Array.isArray(gender.resolveTo)&&gender.resolveTo.length>0&&gender.resolveTo.length<=32&&new Set(gender.resolveTo).size===gender.resolveTo.length&&gender.resolveTo.every(k=>own(genders,k)&&k!==gender.id&&!genders[k].resolveTo),'Некорректный выбор гендера '+gender.id);
  }
  for(const [id,list] of Object.entries(c.outfitPalettes)){ids(array(list,'Некорректные палитры '+id),'Повтор палитры '+id);list.forEach(v=>checkPalette(v,['main','shade','trim']));}
  for(const [id,fit] of Object.entries(c.headwearFittings))assert(obj(fit)&&bounded(fit.seat,49,105)&&bounded(fit.top,0,105)&&(fit.cut===null||bounded(fit.cut,0,125)),'Некорректная посадка головного убора '+id);
  for(const [id,an] of Object.entries(g.anatomies)){
   for(const k of ['shoulders','appendages'])template(an[k]);
   assert(obj(an.face)&&Object.keys(an.face).length,'Нет геометрии лица '+id);for(const v of Object.values(an.face))template(v);
   for(const k of ['frontHair','backHair'])for(const mode of ['open','covered'])for(const v of Object.values(object(an[k]?.[mode],'Нет геометрии волос '+id+'/'+k+'/'+mode)))template(v);
   for(const [k,v] of Object.entries(an.variables||{})){assert(/^[a-zA-Z][a-zA-Z0-9]*$/.test(k),'Некорректная переменная.');exprValid(v,'number');}
  }
  for(const [id,v] of Object.entries(g.clothes))template(v);
  for(const [id,v] of Object.entries(g.headwear)){template(v);has(c.headwearFittings,id,'Нет посадки головного убора');}
  for(const [id,v] of Object.entries(g.eyewear)){assert(obj(v),'Некорректный аксессуар.');for(const k of Object.keys(v)){assert(k==='1'||k==='2','Неизвестная конфигурация глаз.');template(v[k]);}}
  for(const sp of c.species){
   ids(array(sp.variations,'Нет вариаций '+sp.id),'Повтор вариаций '+sp.id);
   sp.variations.forEach(v=>checkPalette(v,['base','shade','light','iris']));
   for(const b of array(sp.backgroundPool,'Нет палитры фонов '+sp.id))has(backgrounds,b,'Неизвестный фон');
   for(const h of array(sp.hairPool,'Нет палитры волос '+sp.id))has(hairs,h,'Неизвестный цвет волос');
   assert(sp.backgroundPool.length&&sp.hairPool.length,'Пустая палитра '+sp.id);
   has(g.anatomies,sp.anatomy,'Неизвестная анатомия');has(c.rigProfiles,sp.id,'Нет опорных точек');
   const r=c.rigProfiles[sp.id],an=g.anatomies[sp.anatomy];for(const k of ['crown','chin','throat','collar'])point(r[k]);for(const k of ['temples','shoulders','glassesMounts'])pair(r[k]);
   assert(Array.isArray(r.eyes)&&(r.eyes.length===1||r.eyes.length===2),'Нужны один или два глаза.');r.eyes.forEach(point);assert(bounded(r.cheekY,0,220),'Некорректная челюсть.');
   for(const ap of array(r.appendages,'Нет appendages')){point(ap.root);point(ap.tip);assert(bounded(ap.split,0,1)&&(ap.root[0]!==ap.tip[0]||ap.root[1]!==ap.tip[1]),'Некорректная ось выступающей анатомии.');}
   attachment(c,r,c.headwearFittings.none,'torso');attachment(c,r,c.headwearFittings.none,'eyes');
   // Validate every distinct anatomy template with every palette (including
   // optional custom color fields), not merely its first sample.
   const refs=new Set([an.shoulders,an.appendages,...Object.values(an.face),...Object.values(an.backHair.open),...Object.values(an.backHair.covered),...Object.values(an.frontHair.open),...Object.values(an.frontHair.covered)]);
   for(const v of sp.variations){const env={...neutral,skin:v,rig:r,var:dict()};for(const [k,e] of Object.entries(an.variables||{}))env.var[k]=evalExpr(e,env);for(const id of refs)commands(id,env);}
   for(const gender of c.genders){has(t,an.face[gender.id]||an.face.unspecified||an.face.default,'Не задан вариант лица');for(const h of gender.hairChoices)for(const k of ['backHair','frontHair'])for(const mode of ['open','covered'])has(t,an[k][mode][h]||an[k][mode].default,'Не задана причёска');}
  }
  for(const acc of c.accessories){assert(bounded(acc.probability,0,1),'Некорректная вероятность '+acc.id);has(g.eyewear,acc.id,'Нет геометрии аксессуара');assert(g.eyewear[acc.id]['1']&&g.eyewear[acc.id]['2'],'Аксессуар должен поддерживать 1 и 2 глаза.');for(const v of Object.values(g.eyewear[acc.id]))commands(v,neutral);}
  function validateOutfit(o){
   assert(obj(o)&&labelOK(o.label),'Некорректный комплект.');
   has(g.clothes,o.style,'Нет одежды');has(g.headwear,o.headwear,'Нет головного убора');
   for(const acc of array(o.accessories,'Некорректные аксессуары.'))has(accessories,acc,'Неизвестный аксессуар');
   if(o.paletteSet!==null)has(c.outfitPalettes,o.paletteSet,'Нет палитры одежды');
   else assert(o.style==='none'&&o.headwear==='none','Не задана палитра комплекта.');
   for(const palette of c.outfitPalettes[o.paletteSet]||[neutral.cloth]){const env={...neutral,cloth:palette};commands(g.clothes[o.style],env);commands(g.headwear[o.headwear],env);}
  }
  for(const p of c.professions)for(const [era,o] of Object.entries(object(p.outfits,'Нет комплектов '+p.id))){
   has(eras,era,'Неизвестная эпоха');validateOutfit(o);
   if(own(o,'variants')){
    const variants=array(o.variants,'Некорректные варианты одежды.');assert(variants.length<=32,'Слишком много вариантов одежды.');
    const seen=new Set(['base','auto']);
    for(const v of variants){
     assert(obj(v)&&idOK(v.id)&&!seen.has(v.id)&&labelOK(v.label)&&bounded(v.weight??1,.001,1000),'Некорректный вариант одежды.');seen.add(v.id);
     assert(Object.keys(v).every(k=>['id','label','when','weight','style','headwear','paletteSet','accessories'].includes(k)),'Неизвестное поле варианта одежды.');
     if(own(v,'when')){assert(obj(v.when)&&Object.keys(v.when).every(k=>k==='species'||k==='genders'),'Некорректные условия варианта.');
      for(const [key,table] of [['species',species],['genders',genders]])if(own(v.when,key)){
       const list=array(v.when[key],'Некорректный фильтр варианта.');assert(list.length>0&&new Set(list).size===list.length,'Пустой или повторный фильтр.');
       for(const id of list){has(table,id,'Неизвестный фильтр варианта');if(key==='genders')assert(!table[id].resolveTo,'Условие должно использовать конкретный гендер.');}
      }
     }
     validateOutfit({...o,...v});
    }
   }
  }
  for(const [id,rows] of Object.entries(c.compatibility)){has(species,id,'Неизвестный вид в совместимости');for(const [era,list] of Object.entries(rows)){has(eras,era,'Неизвестная эпоха в совместимости');for(const p of list){has(professions,p,'Неизвестная профессия в совместимости');assert(own(professions[p].outfits,era),'Нет комплекта '+p+'/'+era);}}}
  for(const sp of c.species){
   const row=c.compatibility[sp.id]||(c.compatibility[sp.id]=dict());
   for(const era of c.eras){
    assert(professions.none?.outfits[era.id],'В каждой эпохе нужен комплект none: '+era.id);
    row[era.id]=[...new Set(['none',...(row[era.id]||[])])];
    for(const p of row[era.id]){
     const base=professions[p].outfits[era.id],rig=c.rigProfiles[sp.id];
     attachment(c,rig,c.headwearFittings[base.headwear],'headwear');
     for(const v of base.variants||[])if(c.genders.some(g=>!g.resolveTo&&matchesVariant(v,sp.id,g.id)))attachment(c,rig,c.headwearFittings[v.headwear??base.headwear],'headwear');
    }
   }
  }
  for(const [key,table] of [['species',species],['era',eras],['profession',professions],['gender',genders]])has(table,c.defaults[key],'Некорректное значение по умолчанию');
  // Background design is part of the trusted, replaceable core data.
  assert(Array.isArray(c.backgroundDesign.radial.geometry)&&c.backgroundDesign.radial.geometry.length===6&&c.backgroundDesign.radial.geometry.every(v=>bounded(v,0,500)),'Некорректный градиент.');
  assert(bounded(c.backgroundDesign.grain.count,0,5000)&&c.backgroundDesign.grain.colors.length===2&&c.backgroundDesign.grain.colors.every(colorOK),'Некорректная текстура.');
  c.backgroundDesign.commands.forEach(validateCommand);
 }
 function evalTree(v,env){
  if(v===null)return null;
  if(Array.isArray(v)){if(typeof v[0]==='string'&&scalarOps.has(v[0]))return evalExpr(v,env);return v.map(x=>evalTree(x,env));}
  return typeof v==='string'&&v[0]==='$'?evalExpr(v,env):v;
 }
 function checkResolved(op,a){
  const n=v=>assert(bounded(v,-2000,2000),'Недопустимая рассчитанная координата.'), col=v=>assert(colorOK(v),'Недопустимый рассчитанный цвет.');
  const pt=p=>p.forEach(n);
  if(op==='poly'||op==='line'){a[0].forEach(pt);col(a[1]);if(a[2]!=null)n(a[2]);}
  else if(op==='curve'){pt(a[0]);pt(a[1]);if(a[2])pt(a[2]);pt(a[3]);col(a[4]);n(a[5]);}
  else{a.slice(0,4).forEach(n);assert(a[2]>=0&&a[3]>=0,'Отрицательный размер фигуры.');col(a[4]);if(a[5]!=null)n(a[5]);}
 }
 function hash(s){let h=2166136261;for(const c of String(s))h=Math.imul(h^c.charCodeAt(0),16777619);return h>>>0;}
 function prng(seed){let n=seed>>>0;return ()=>((n=(Math.imul(1664525,n)+1013904223)>>>0)/4294967296);}
 function rand(seed,channel){return prng(hash(seed+'|'+channel))();}
 const pick=(list,seed,ch)=>list[Math.floor(rand(seed,ch)*list.length)];
 function normalize(c,input={}){
  const fallback=c.defaults, warnings=[],exists=(lst,id)=>lst.some(x=>x.id===id);
  const choose=(key,list)=>{const v=exists(list,input[key])?input[key]:fallback[key];if(input[key]&&v!==input[key])warnings.push('Недоступный '+key+': '+input[key]);return v;};
  const species=choose('species',c.species),gender=choose('gender',c.genders),era=choose('era',c.eras);
  const allowed=c.compatibility[species][era],profession=allowed.includes(input.profession)?input.profession:'none';
  if(input.profession&&profession!==input.profession)warnings.push('Комплект '+input.profession+' недоступен для этого вида и эпохи.');
  const variation=exists(c.species.find(s=>s.id===species).variations,input.variation)?input.variation:'auto';
  if(input.variation&&input.variation!=='auto'&&variation==='auto')warnings.push('Недоступная вариация: '+input.variation);
  const outfitVariant=input.outfitVariant&&availableVariants(c,species,era,profession,gender).some(v=>v.id===input.outfitVariant)?input.outfitVariant:'auto';
  if(input.outfitVariant&&input.outfitVariant!=='auto'&&outfitVariant==='auto')warnings.push('Вариант одежды недоступен: '+input.outfitVariant);
  return {tags:{species,gender,era,profession,variation,outfitVariant},seed:String(input.seed??'atlas-001').slice(0,160),warnings};
 }
 const sameBasis=(record,n)=>record&&record.seed===n.seed&&['species','gender','era','profession','variation','outfitVariant'].every(k=>record.tags?.[k]===n.tags[k]);
 function resolve(c,input){
  const n=normalize(c,input),{tags,seed,warnings}=n,sp=c.species.find(s=>s.id===tags.species),base=c.professions.find(p=>p.id===tags.profession).outfits[tags.era];
  const pins=sameBasis(input?.record,n)?input.record.choices:null;
  const pool=genderPool(c,tags.gender).filter(g=>tags.outfitVariant==='auto'||outfitChoices(base,sp.id,g).some(v=>v.id===tags.outfitVariant));
  const gender=pins?pins.gender:pick(pool,seed,'gender');assert(pool.includes(gender),'Сохранённый гендер недоступен.');
  const variants=outfitChoices(base,sp.id,gender);
  let picked;
  if(pins||tags.outfitVariant!=='auto'){
   picked=variants.find(v=>v.id===(pins?pins.outfitVariant:tags.outfitVariant));assert(picked&&(!pins||tags.outfitVariant==='auto'||tags.outfitVariant===picked.id),'Сохранённый вариант одежды недоступен.');
  }else{
   let r=rand(seed,'outfit-variant:'+tags.profession+':'+tags.era)*variants.reduce((sum,v)=>sum+v.weight,0);
   picked=variants.find(v=>(r-=v.weight)<0)||variants.at(-1);
  }
  const outfit=picked.outfit,set=outfit.paletteSet?c.outfitPalettes[outfit.paletteSet]:null;
  function select(list,key,channel,explicit){
   if(pins){const id=pins[key];assert(typeof id==='string','Не сохранён '+key);const result=list.find(x=>x.id===id);assert(result,'Недоступен сохранённый '+key+': '+id);if(explicit)assert(id===explicit,'Сохранённая вариация не соответствует тегу.');return result;}
   return explicit?list.find(x=>x.id===explicit):pick(list,seed,channel);
  }
  const v=select(sp.variations,'variation','species:'+sp.id+':variation',tags.variation==='auto'?null:tags.variation);
  const palette=set?select(set,'palette','outfit:'+outfit.paletteSet):null;
  const background=select(sp.backgroundPool.map(id=>c.backgrounds.find(x=>x.id===id)),'background','background');
  const hairChoice=select(sp.hairPool.map(id=>c.hairColors.find(x=>x.id===id)),'hairColor','hair-color');
  const allowedHair=c.genders.find(x=>x.id===gender).hairChoices;
  const hairShape=pins?pins.hairShape:pick(allowedHair,seed,'hair-shape');assert(allowedHair.includes(hairShape),'Недоступная сохранённая причёска.');
  const accessories=pins?pins.accessories:outfit.accessories.filter(id=>rand(seed,id)<c.accessories.find(a=>a.id===id).probability);
  assert(Array.isArray(accessories)&&accessories.length===new Set(accessories).size&&accessories.every(id=>outfit.accessories.includes(id)),'Недоступный сохранённый аксессуар.');
  const choices={gender,outfitVariant:picked.id,variation:v.id,palette:palette?.id??null,background:background.id,hairColor:hairChoice.id,hairShape,accessories:[...accessories]};
  return {tags,seed,warnings,sp,v,outfit,palette,background,accessories,hair:hairChoice.color,hairShape,gender,outfitVariant:picked.id,choices};
 }
 function record(c,input){
  const a=resolve(c,input);
  const need=new Set([CORE]);
  for(const [k,id] of [['species',a.tags.species],['eras',a.tags.era],['professions',a.tags.profession],['genders',a.gender],['backgrounds',a.background.id],['hairColors',a.choices.hairColor]])need.add(c.owners[k]?.[id]);
  return {format:AVATAR_FORMAT,schemaVersion:2,tags:a.tags,seed:a.seed,choices:a.choices,packages:c.packages.filter(p=>need.has(p.id)).map(({id,version})=>({id,version}))};
 }
 function loadRecord(c,r){
  checkTree(r);assert(r?.format===AVATAR_FORMAT&&r.schemaVersion===2&&obj(r.tags)&&obj(r.choices)&&typeof r.seed==='string'&&r.seed.length<=160,'Ожидается документ внешности ATLAS.');
  for(const d of array(r.packages,'Не заданы зависимости внешности.'))assert(c.packages.some(p=>p.id===d.id&&p.version===d.version),'Включите пакет '+d.id+' '+d.version);
  const params={...r.tags,seed:r.seed,record:r},n=normalize(c,params);assert(sameBasis(r,n),'Теги сохранённой внешности недоступны.');
  resolve(c,params);return params;
 }
 function primitives(x){
  const poly=(p,c)=>{x.fillStyle=c;x.beginPath();p.forEach(([a,b],i)=>i?x.lineTo(a,b):x.moveTo(a,b));x.closePath();x.fill();};
  const ellipse=(a,b,rx,ry,c)=>{x.fillStyle=c;x.beginPath();x.ellipse(a,b,rx,ry,0,0,Math.PI*2);x.fill();};
  const line=(p,c,w=2)=>{x.strokeStyle=c;x.lineWidth=w;x.lineCap='round';x.lineJoin='round';x.beginPath();p.forEach(([a,b],i)=>i?x.lineTo(a,b):x.moveTo(a,b));x.stroke();};
  const curve=(a,b,c,ctrl,color,w)=>{x.strokeStyle=color;x.lineWidth=w;x.lineCap='round';x.beginPath();x.moveTo(...a);x.quadraticCurveTo(...ctrl,...b);if(c)x.lineTo(...c);x.stroke();};
  const rect=(a,b,w,h,c)=>{x.fillStyle=c;x.fillRect(a,b,w,h);};
  const strokeEllipse=(a,b,rx,ry,c,w)=>{x.strokeStyle=c;x.lineWidth=w;x.beginPath();x.ellipse(a,b,rx,ry,0,0,Math.PI*2);x.stroke();};
  return {poly,ellipse,line,curve,rect,strokeEllipse};
 }
 function fitted(p,map){
  const pt=([x,y])=>[map.x(x),map.y(y)],box=(x,y,w,h)=>[map.x(x),map.y(y),map.x(x+w)-map.x(x),map.y(y+h)-map.y(y)];
  const ell=(x,y,rx,ry)=>{const [,,w,h]=box(x-rx,y-ry,2*rx,2*ry);return [map.x(x),map.y(y),w/2,h/2];};
  return {poly:(pts,c)=>p.poly(pts.map(pt),c),line:(pts,c,w)=>p.line(pts.map(pt),c,w),ellipse:(x,y,rx,ry,c)=>p.ellipse(...ell(x,y,rx,ry),c),strokeEllipse:(x,y,rx,ry,c,w)=>p.strokeEllipse(...ell(x,y,rx,ry),c,w),curve:(a,b,c,ctrl,col,w)=>p.curve(pt(a),pt(b),c?pt(c):null,pt(ctrl),col,w),rect:(x,y,w,h,c)=>p.rect(...box(x,y,w,h),c)};
 }
 function tips(x,r,canvas){
  if(!r.appendages.length)return false;
  x.beginPath();
  for(const {root,tip,split} of r.appendages){
   const dx=tip[0]-root[0],dy=tip[1]-root[1],d2=dx*dx+dy*dy,dist=p=>((p[0]-root[0])*dx+(p[1]-root[1])*dy)/d2-split;
   const box=[[0,0],[canvas.width,0],[canvas.width,canvas.height],[0,canvas.height]],out=[];
   for(let i=0;i<box.length;i++){const p=box[i],q=box[(i+1)%box.length],d=dist(p),e=dist(q);if(d>=0)out.push(p);if((d>=0)!==(e>=0)){const t=d/(d-e);out.push([p[0]+(q[0]-p[0])*t,p[1]+(q[1]-p[1])*t]);}}
   out.forEach(([a,b],i)=>i?x.lineTo(a,b):x.moveTo(a,b));if(out.length)x.closePath();
  }x.clip();return true;
 }
 function runCommands(p,commands,env){for(const [op,...raw] of commands){const args=raw.map(x=>evalTree(x,env));p[op](...args);}}
 function createEngine(packs,canvasFactory){
  const catalog=buildCatalog(packs),c=catalog,geo=c.geometry,ref=c.reference, bgCache=new Map();
  const factory=canvasFactory||((w,h)=>{const x=document.createElement('canvas');x.width=w;x.height=h;return x;});
  function bgImage(bg){
   if(bgCache.has(bg.id))return bgCache.get(bg.id);
   const {width:w,height:h}=ref.canvas,d=c.backgroundDesign,canvas=factory(w,h),x=canvas.getContext('2d'),env={background:bg},rng=prng(hash(bg.id+d.grain.seedSuffix));
   x.fillStyle=bg.shade;x.fillRect(0,0,w,h);const radial=x.createRadialGradient(...d.radial.geometry);for(const [v,col] of d.radial.stops)radial.addColorStop(v,evalExpr(col,env));x.fillStyle=radial;x.fillRect(0,0,w,h);
   for(let i=0;i<d.grain.count;i++){x.fillStyle=rng()>.5?d.grain.colors[0]:d.grain.colors[1];x.fillRect(rng()*w,rng()*h,d.grain.minSize+rng()*d.grain.sizeRange,d.grain.minSize+rng()*d.grain.sizeRange);}
   runCommands(primitives(x),d.commands,env);bgCache.set(bg.id,canvas);if(bgCache.size>24)bgCache.delete(bgCache.keys().next().value);return canvas;
  }
  function fit(a,part){return attachment(c,c.rigProfiles[a.sp.id],c.headwearFittings[a.outfit.headwear],part);}
  function render(canvas,input,mask=LAYERS,size=220){
   assert(bounded(size,1,2048),'Недопустимый размер портрета.');
   const a=resolve(c,input),rig=c.rigProfiles[a.sp.id],an=geo.anatomies[a.sp.anatomy],head=fit(a,'headwear'),body=fit(a,'torso'),eyes=fit(a,'eyes');
   const hat=mask.headwear&&a.outfit.headwear!=='none',covered=hat&&head.profile.cut!==null,mode=covered?'covered':'open',headTop=hat?head.y(head.profile.top):ref.noHeadwearTop;
   const env={skin:a.v,cloth:a.palette||{},hair:{color:a.hair},background:a.background,rig,layout:{headTop},var:dict()};
   for(const [k,e] of Object.entries(an.variables||{}))env.var[k]=evalExpr(e,env);
   const {width:w,height:h}=ref.canvas;canvas.width=size;canvas.height=size;
   const x=canvas.getContext('2d');x.save();x.scale(size/w,size/h);
   const p=primitives(x),b=fitted(p,body),draw=(p,id)=>{if(id)runCommands(p,geo.templates[id],env);},hair=(kind)=>an[kind][mode][a.hairShape]||an[kind][mode].default;
   if(mask.background)x.drawImage(bgImage(a.background),0,0,w,h);
   if(mask.anatomy_back){draw(p,hair('backHair'));draw(p,an.appendages);}
   if(mask.body_face)draw(b,an.shoulders);
   if(mask.clothes)draw(b,geo.clothes[a.outfit.style]);
   if(mask.body_face){if(covered){x.save();const cut=head.y(head.profile.cut);x.beginPath();x.rect(0,cut,w,h-cut);x.clip();}
    draw(p,an.face[a.gender]||an.face.unspecified||an.face.default);draw(p,hair('frontHair'));if(covered)x.restore();
   }
   if(hat)draw(fitted(p,head),geo.headwear[a.outfit.headwear]);
   if(mask.anatomy_front&&(!mask.anatomy_back||hat)){x.save();if(tips(x,rig,ref.canvas))draw(p,an.appendages);x.restore();}
   if(mask.accessories){const q=fitted(p,eyes);for(const id of a.accessories)draw(q,geo.eyewear[id][String(rig.eyes.length)]);}
   x.restore();return a;
  }
  return {catalog,normalize:input=>normalize(c,input),resolve:input=>resolve(c,input),render,record:input=>record(c,input),loadRecord:r=>loadRecord(c,r),rigFor:id=>c.rigProfiles[id],attachment:fit,availableVariants:input=>{const t=normalize(c,input).tags;return availableVariants(c,t.species,t.era,t.profession,t.gender);},genderPool:id=>[...genderPool(c,id)],clearCache:()=>bgCache.clear(),LAYERS};
 }
 return Object.freeze({createEngine,validateRaw,buildCatalog,LAYERS,FORMAT,AVATAR_FORMAT});
})();
