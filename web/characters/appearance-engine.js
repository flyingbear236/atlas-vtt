// Canvas renderer for server-materialized ATLAS appearance records.
export const AtlasAppearance=(()=>{
 'use strict';
 const FORMAT='atlas-appearance-pack', AVATAR_FORMAT='atlas-appearance-record';
 const own=(o,k)=>o!=null&&Object.prototype.hasOwnProperty.call(o,k);
 const obj=x=>x!==null&&typeof x==='object'&&!Array.isArray(x);
 const colorOK=s=>typeof s==='string'&&/^#[0-9a-f]{6}([0-9a-f]{2})?$/i.test(s);
 const assert=(cond,msg)=>{if(!cond)throw new Error(msg);};
 const bounded=(n,min,max)=>typeof n==='number'&&Number.isFinite(n)&&n>=min&&n<=max;
 const dict=()=>Object.create(null);
 const LAYERS=Object.freeze({background:true,anatomy_back:true,body_face:true,clothes:true,headwear:true,anatomy_front:true,accessories:true});
 const safeKey=k=>!['__proto__','prototype','constructor'].includes(k);

 function validateRaw(p){
  assert(obj(p)&&p.format===FORMAT&&p.schemaVersion===2,'Ожидается пакет ATLAS формата atlas-appearance-pack / 2.');
  assert(typeof p.id==='string'&&/^[a-z][a-z0-9._-]{0,80}$/.test(p.id)&&typeof p.version==='string'&&/^\d+\.\d+\.\d+$/.test(p.version)&&typeof p.label==='string','Некорректные ID, версия или название пакета.');
  return p;
 }
 function pathGet(env,ref){
  const seg=ref.slice(1).split('.');let v=env;
  for(const key of seg){assert(safeKey(key)&&own(v,key),'Неизвестная ссылка '+ref);v=v[key];}return v;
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
  const eyeX=ref.eyes[String(rig.eyes.length)]?.x;
  if(part==='face'){
   const mid=rig.eyes[0][1],chin=rig.chin[1];
   const half=[rig.temples[0][0],rig.temples[1][0]];
   const center=rig.eyes.length===1?rig.eyes[0][0]:(rig.eyes[0][0]+rig.eyes[1][0])/2;
   return {x:axis([0,58,110,162,220],[0,half[0],center,half[1],220]),
           y:axis([0,48,106,161,220],[0,rig.crown[1],mid,Math.max(mid,chin),220])};
  }
  const axes=part==='torso'?ref.torso:{x:eyeX,y:ref.eyes.y};
  assert(axes.x&&axes.y,'Нет схемы посадки аксессуаров.');
  const build=a=>axis(a.from.map(v=>evalExpr(v,env)),a.to.map(v=>evalExpr(v,env)));
  return {x:build(axes.x),y:build(axes.y),single:rig.eyes.length===1};
 }
 function evalTree(v,env){
  if(v===null)return null;
  if(Array.isArray(v))return typeof v[0]==='string'?evalExpr(v,env):v.map(x=>evalTree(x,env));
  return typeof v==='string'&&v[0]==='$'?evalExpr(v,env):v;
 }
 function hash(s){let h=2166136261;for(const c of String(s))h=Math.imul(h^c.charCodeAt(0),16777619);return h>>>0;}
 function prng(seed){let n=seed>>>0;return ()=>((n=(Math.imul(1664525,n)+1013904223)>>>0)/4294967296);}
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
 function createEngine(catalog,canvasFactory){
  const c=catalog,ref=c?.reference;
  assert(c?.format==='atlas-appearance-render-catalog'&&c.schemaVersion===1&&ref?.canvas?.width===220&&ref.canvas.height===220,
   'Неподдерживаемый каталог внешности ATLAS.');
  const bgCache=new Map();
  const factory=canvasFactory||((w,h)=>{const x=document.createElement('canvas');x.width=w;x.height=h;return x;});
  const byHash=(assets)=>{
   const index=new Map();
   for(const id of Object.keys(assets).sort()){
    const item=assets[id], group=index.get(item.hash);
    if(group)group.push(item);else index.set(item.hash,[item]);
   }
   return index;
  };
  const outfitsByHash=byHash(c.outfits), accessoriesByHash=byHash(c.accessories);
  const known=(assets,id)=>own(assets,id)?assets[id]:undefined;
  const allows=(values,id)=>!values?.length||values.includes(id);
  const tagMatch=(asset,t)=>Object.entries(asset.tags||{}).every(([key,ids])=>allows(ids,t[key]));
  const accessoryFits=(a,sp,rig)=>allows(a.anatomies,sp.anatomy)&&allows(a.rigs,sp.rig)&&
    (a.attachment!=='ears'||rig.ears?.length>0)&&(!a.eyeGeometry||own(a.eyeGeometry,String(rig.eyes.length)));
  function options({species,era,profession,gender}){
   const sp=known(c.species,species);
   const genderDefinition=known(c.genders,gender);
   const genders=genderDefinition?.resolveTo||[gender];
   return Object.values(c.outfits).filter(o=>sp&&o.species.includes(species)&&allows(o.tags.era,era)&&
    (!profession||allows(o.tags.profession,profession))&&genders.some(g=>allows(o.tags.gender,g))&&
    sp.variations.some(v=>allows(o.tags.variation,v.id)));
  }
  function loadRecord(r){
   assert(r?.format===AVATAR_FORMAT&&r.schemaVersion===3&&obj(r.tags)&&obj(r.choices),
    'Неподдерживаемая запись внешности ATLAS.');
   return r;
  }
  function resolve(r){
   loadRecord(r);
   const t=r.tags,x=r.choices;
   const sp=known(c.species,t.species), missingPackages=(r.packages||[])
    .filter(p=>!c.packages.some(version=>p.id===version.id&&p.version===version.version))
    .map(p=>p.id+' '+p.version);
   function unavailable(asset){
    throw Error('Недоступен '+asset+(missingPackages.length?' · пакеты '+missingPackages.join(', '):''));
   }
   if(!sp||c.bodyHashes[sp.id]!==r.bodyHash)unavailable('анатомический профиль '+t.species);
   const rig=c.rigs[sp.rig];
   let outfit=known(c.outfits,r.outfit);
   if(outfit?.hash!==r.outfitHash){
    outfit=outfitsByHash.get(r.outfitHash)?.find(candidate=>candidate.species.includes(t.species)&&tagMatch(candidate,t));
   }
   if(!outfit)unavailable('наряд '+r.outfit);
   const accessories=[];
   for(const [slot,pin] of Object.entries(x.accessories||{})){
    let a=known(c.accessories,pin.id);
    if(a?.hash!==pin.hash||a.slot!==slot||!accessoryFits(a,sp,rig)){
     a=accessoriesByHash.get(pin.hash)?.find(item=>item.slot===slot&&tagMatch(item,t)&&accessoryFits(item,sp,rig));
    }
    if(!a)unavailable('аксессуар '+pin.id+' ('+slot+')');
    accessories.push({asset:a,palette:pin.palette?.colors});
   }
   const order={earwear:0,eyewear:1,facewear:2};
   accessories.sort(({asset:a},{asset:b})=>a.order-b.order||(order[a.slot]||0)-(order[b.slot]||0)||
    (a.slot<b.slot?-1:a.slot>b.slot?1:0));
   return {record:r,sp,rig,outfit,accessories,missingPackages};
  }
  function bgImage(bg){
   const key=bg.id+'|'+bg.color+'|'+bg.shade;
   if(bgCache.has(key))return bgCache.get(key);
   const {width:w,height:h}=ref.canvas,d=c.backgroundDesign,canvas=factory(w,h),x=canvas.getContext('2d'),env={background:bg};
   const rng=prng(hash(bg.id.slice(bg.id.indexOf(':')+1)+d.grain.seedSuffix));
   x.fillStyle=bg.shade;x.fillRect(0,0,w,h);
   const radial=x.createRadialGradient(...d.radial.geometry);
   for(const [v,col] of d.radial.stops)radial.addColorStop(v,evalExpr(col,env));
   x.fillStyle=radial;x.fillRect(0,0,w,h);
   for(let i=0;i<d.grain.count;i++){
    x.fillStyle=rng()>.5?d.grain.colors[0]:d.grain.colors[1];
    x.fillRect(rng()*w,rng()*h,d.grain.minSize+rng()*d.grain.sizeRange,d.grain.minSize+rng()*d.grain.sizeRange);
   }
   runCommands(primitives(x),d.commands,env);
   bgCache.set(key,canvas);
   if(bgCache.size>24)bgCache.delete(bgCache.keys().next().value);
   return canvas;
  }
  function drawPortrait(canvas,a,mask,size){
   const {record:r,sp,rig,outfit,accessories}=a,choice=r.choices,an=c.anatomies[sp.anatomy];
   const hat=mask.headwear&&accessories.find(item=>item.asset.layer==='headwear');
   const head=hat&&attachment(c,rig,hat.asset.fitting,'headwear');
   const covered=head&&head.profile.cut!==null,mode=covered?'covered':'open';
   const headTop=head?head.y(head.profile.top):ref.noHeadwearTop;
   const env={skin:choice.skin,cloth:choice.palette?.colors||{},hair:choice.hair,background:choice.background,rig,layout:{headTop},var:dict()};
   for(const k of an.variableOrder||[])env.var[k]=evalExpr(an.variables[k],env);
   const {width:w,height:h}=ref.canvas;canvas.width=size;canvas.height=size;
   const x=canvas.getContext('2d');x.save();x.scale(size/w,size/h);
   const p=primitives(x),mappings={torso:attachment(c,rig,null,'torso')};
   const draw=(primitives,id,variables=env)=>runCommands(primitives,c.templates[id],variables);
   const b=fitted(p,mappings.torso);
   const drawAccessory=({asset,palette})=>{
    const variables=palette?{...env,cloth:palette}:env;
    if(asset.attachment==='ears'){
     for(const [x,y] of rig.ears)draw(fitted(p,{x:u=>u+x,y:v=>v+y}),asset.geometry,variables);
     return;
    }
    const map=asset.attachment==='head'?head:mappings[asset.attachment]??=attachment(c,rig,null,asset.attachment);
    draw(fitted(p,map),asset.geometry||asset.eyeGeometry[String(rig.eyes.length)],variables);
   };
   const drawLayer=layer=>{
    if(mask.accessories)for(const item of accessories)if(item.asset.layer===layer)drawAccessory(item);
   };
   const hair=kind=>an[kind][mode][choice.hairShape]||an[kind][mode].default;
   if(mask.background)x.drawImage(bgImage(choice.background),0,0,w,h);
   drawLayer('back');
   if(mask.anatomy_back){draw(p,hair('backHair'));draw(p,an.appendages);}
   if(mask.body_face)draw(b,an.shoulders);
   if(mask.clothes)draw(b,outfit.clothes);
   drawLayer('neck');
   if(mask.body_face){
    if(covered){x.save();const cut=head.y(head.profile.cut);x.beginPath();x.rect(0,cut,w,h-cut);x.clip();}
    draw(p,an.face[r.tags.gender]||an.face.unspecified||an.face.default);
    draw(p,hair('frontHair'));
    if(covered)x.restore();
   }
   if(hat)drawAccessory(hat);
   if(mask.anatomy_front&&(!mask.anatomy_back||hat)){
    x.save();if(tips(x,rig,ref.canvas))draw(p,an.appendages);x.restore();
   }
   drawLayer('front');
   x.restore();
  }
  function render(canvas,record,mask=LAYERS,size=220){
   assert(bounded(size,1,2048),'Недопустимый размер портрета.');
   try{
    const appearance=resolve(record);
    drawPortrait(canvas,appearance,mask,size);
    return appearance;
   }catch(error){
    canvas.width=size;canvas.height=size;
    const x=canvas.getContext('2d');
    x.fillStyle='#252b36';x.fillRect(0,0,size,size);
    x.fillStyle='#c9d1df';x.textAlign='center';x.font=Math.round(size/13)+'px sans-serif';
    x.fillText('Внешность недоступна',size/2,size/2);
    return {record,diagnostic:error.message};
   }
  }
  return {catalog,resolve,render,loadRecord,options};
 }
 return Object.freeze({createEngine,validateRaw,LAYERS,FORMAT,AVATAR_FORMAT});
})();
