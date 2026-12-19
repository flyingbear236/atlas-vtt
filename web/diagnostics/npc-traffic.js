// The same decoder runs on explicit export and in the self-contained map.
// Keep it independent of the live scene and of application globals.
export function trafficData(data){
 const nodes=data.nodes||[],n=nodes.length,zones=data.zones||[],walls=data.walls||[];
 const bytes=raw=>{
  const s=atob(raw||''),out=new Uint8Array(s.length);
  for(let i=0;i<s.length;i++)out[i]=s.charCodeAt(i);
  return out;
 };
 const matrix=bytes(data.matrix2bit);
 const state=(i,j)=>{
  const k=i*n+j;
  return (matrix[k>>2]>>((k&3)*2))&3;
 };
 const index=new Map(),edges=new Map();
 let left=Infinity,top=Infinity,right=-Infinity,bottom=-Infinity;
 function include(x,y){
  left=Math.min(left,x);top=Math.min(top,y);right=Math.max(right,x);bottom=Math.max(bottom,y);
 }
 nodes.forEach(({x,y},i)=>{index.set(x+','+y,i);include(x,y);});
 for(const [x,y,a,b] of walls){include(x,y);include(a,b);}
 for(const rings of [data.walkable,data.render])for(const ring of rings||[])for(const {x,y} of ring)include(x,y);
 for(const {bounds:b} of zones){include(b.left,b.top);include(b.right,b.bottom);}
 function edge(i,j){
  const k=i*n+j;
  if(!edges.has(k))edges.set(k,{i,j,raw:0,planned:0,walked:0});
  return edges.get(k);
 }
 for(const [i,j,raw,planned] of data.edges||[])Object.assign(edge(i,j),{raw,planned});
 const packed=new DataView(bytes(data.legsF64LE).buffer),legs=[];
 let distance=0;
 for(let p=0;p+40<=packed.byteLength;p+=40){
  const x=packed.getFloat64(p,true),y=packed.getFloat64(p+8,true);
  const a=packed.getFloat64(p+16,true),b=packed.getFloat64(p+24,true);
  include(x,y);include(a,b);
  const length=Math.hypot(a-x,b-y);
  distance+=length;
  legs.push({x,y,a,b,length,speed:packed.getFloat64(p+32,true)});
  const i=index.get(x+','+y),j=index.get(a+','+b);
  if(i!==undefined && j!==undefined && i!==j)edge(i,j).walked++;
 }
 if(!Number.isFinite(left)){left=top=0;right=bottom=1;}
 const span=Math.max(1,right-left,bottom-top);
 let open=0,blocked=0,unusedBySearch=0,unused=0;
 const local=[];
 // All known directed links enter the totals. To keep the map legible
 // display only the six nearest known open neighbours of each source.
 for(let i=0;i<n;i++){
  const near=[];
  for(let j=0;j<n;j++){
   if(i===j)continue;
   const code=state(i,j);
   if(code===1)blocked++;
   if(code!==2)continue;
   open++;
   const e=edges.get(i*n+j);
   if(!e?.raw)unusedBySearch++;
   const quiet=!e;
   if(quiet)unused++;
   const d=(nodes[i].x-nodes[j].x)**2+(nodes[i].y-nodes[j].y)**2;
   if(near.length===6 && d>=near[5].d)continue;
   let k=near.length;
   while(k && near[k-1].d>d){near[k]=near[k-1];k--;}
   near[k]={i,j,d,quiet};
   if(near.length>6)near.pop();
  }
  for(const e of near)if(e.quiet)local.push(e);
 }
 const warnings=[];
 if(data.geometryChanged)warnings.push('После изменения геометрии или масштаба сбор остановлен.');
 if(data.geometryLimited)warnings.push('Достигнут лимит геометрии или зон.');
 if(data.graphLimited)warnings.push('Граф записан не полностью. Выводы о неиспользуемых связях ограничены.');
 if(data.legsLimited)warnings.push('Достигнут лимит участков. Часть перемещений не записана.');
 if(!n)warnings.push('Нет данных графа. Прямые перемещения учитываются отдельно.');
 if(!legs.length)warnings.push('Во время записи на этаже не было зафиксировано движения.');
 const list=[...edges.values()];
 const {raw,planned,walked}=Object.fromEntries(['raw','planned','walked'].map(key=>{
  const ranked=list.filter(e=>e[key]>0).sort((a,b)=>b[key]-a[key]);
  return [key,{unique:ranked.length,total:ranked.reduce((sum,e)=>sum+e[key],0),top:ranked.slice(0,12)}];
 }));
 const gridSize=160,cell=span/gridSize,grid=new Float64Array(gridSize*gridSize);
 const bin=x=>Math.min(gridSize-1,Math.max(0,Math.floor(x)));
 // Split by cell boundaries, so slow movement and repeated samples do
 // not inflate the heat. The sum of cell lengths equals distance.
 for(const l of legs){
  const x=(l.x-left)/cell,y=(l.y-top)/cell,dx=(l.a-l.x)/cell,dy=(l.b-l.y)/cell;
  let tx=dx?((dx>0?Math.floor(x)+1:Math.ceil(x)-1)-x)/dx:Infinity;
  let ty=dy?((dy>0?Math.floor(y)+1:Math.ceil(y)-1)-y)/dy:Infinity;
  let prev=0;
  while(prev<1){
   const next=Math.min(1,tx,ty),mid=(prev+next)/2;
   grid[bin(y+mid*dy)*gridSize+bin(x+mid*dx)]+=(next-prev)*l.length;
   if(next===tx)tx+=1/Math.abs(dx);
   if(next===ty)ty+=1/Math.abs(dy);
   prev=next;
  }
 }
 const hot=grid.filter(x=>x>0).sort().reverse();
 const share=distance?hot.slice(0,Math.ceil(hot.length/10)).reduce((a,b)=>a+b,0)/distance:0;
 const summary={legs:legs.length,distance:+distance.toFixed(2),open,blocked,unknown:n*(n-1)-open-blocked,
  unusedBySearch,unused,raw,planned,walked,warnings,
  cellSize:cell,activeCells:hot.length,topDecileDistancePercent:+(100*share).toFixed(1)};
 return {summary,nodes,edges:list,local,walls,zones,legs,left,top,right,bottom,span,cell,gridSize,grid,peak:hot[0]||0};
}

export function trafficSummary(data){
 return trafficData(data).summary;
}

// Runs only in the downloaded file. Pan and zoom redraw on demand.
function showTraffic(data,decode){
 const {summary:s,nodes,edges,local,walls,zones,legs,left,top,right,bottom,cell,gridSize,grid,peak}=decode(data);
 const el=id=>document.getElementById(id);
 const canvas=el('map'),ctx=canvas.getContext('2d'),layer=el('layer');
 const unit=data.metersPerUnit>0?'м':'ед.',factor=data.metersPerUnit||1;
 const measure=d=>(d*factor).toLocaleString('ru',{maximumFractionDigits:2})+' '+unit;
 el('distance').textContent=measure(s.distance);
 el('share').textContent=s.topDecileDistancePercent+'%';
 el('grid').textContent='Ячейка '+measure(cell)+' · занято '+s.activeCells;
 el('edges').textContent=s.open.toLocaleString('ru');
 el('counts').textContent='Без выборов A* '+s.unusedBySearch+' · закрыто '+s.blocked+' · нет в кеше '+s.unknown;
 el('notice').textContent=s.warnings.join(' ');
 const guide={
  heat:'Длина пройденного пути на ячейку. От синего к жёлтому по мере роста движения. Пустая ячейка может быть недоступна.',
  legs:'Реальные участки движения, включая прямые пути и прерванные маршруты. Повторные проходы накладываются.',
  raw:'Рёбра в найденных путях A* до спрямления. Чем толще линия, тем больше выборов.',
  planned:'Связи между вершинами после спрямления, до индивидуального смещения пути.',
  walked:'Проходы точно от вершины до вершины. Для смещённых траекторий и прямых путей смотрите слой фактического движения.',
  quiet:'Среди шести ближайших известных открытых соседей каждой вершины показаны связи без выборов и полных проходов. Проверяйте по слою движения.'
 };
 const colors=['#173859','#1e5683','#2079a0','#249ea6','#50bd9b','#9cda82','#e3df64','#ffbc50','#ff7e42'];
 let cx=(left+right)/2,cy=(top+bottom)/2,zoom=1,scale=1,w,h,drag,frame;
 const px=x=>(x-cx)*scale+w/2,py=y=>(y-cy)*scale+h/2;
 function line(x,y,a,b){
  ctx.moveTo(px(x),py(y));ctx.lineTo(px(a),py(b));
 }
 function arrow(i,j,width){
  const u=nodes[i],v=nodes[j],x=px(u.x),y=py(u.y),dx=px(v.x)-x,dy=py(v.y)-y;
  const length=Math.hypot(dx,dy);
  ctx.lineWidth=width;ctx.beginPath();line(u.x,u.y,v.x,v.y);
  if(length>17){
   const mx=x+dx*.7,my=y+dy*.7;
   ctx.moveTo(mx-(dx*5-dy*3)/length,my-(dy*5+dx*3)/length);
   ctx.lineTo(mx,my);
   ctx.lineTo(mx-(dx*5+dy*3)/length,my-(dy*5-dx*3)/length);
  }
  ctx.stroke();
 }
 function draw(){
  frame=0;
  const dpr=Math.min(2,window.devicePixelRatio||1);
  w=canvas.clientWidth;h=canvas.clientHeight;
  const width=Math.round(w*dpr),height=Math.round(h*dpr);
  if(canvas.width!==width||canvas.height!==height){canvas.width=width;canvas.height=height;}
  ctx.setTransform(dpr,0,0,dpr,0,0);
  scale=zoom*.91*Math.min(w/Math.max(1,right-left),h/Math.max(1,bottom-top));
  ctx.fillStyle='#0c1521';ctx.fillRect(0,0,w,h);
  const key=layer.value;
  el('guide').textContent=guide[key];
  if(key==='heat'){
   for(let i=0;i<grid.length;i++)if(grid[i]){
    ctx.fillStyle=colors[Math.floor((colors.length-1)*Math.log1p(grid[i]/cell)/Math.log1p(peak/cell))];
    ctx.fillRect(px(left+i%gridSize*cell),py(top+Math.floor(i/gridSize)*cell),cell*scale+.4,cell*scale+.4);
   }
  }else if(key==='legs'){
   ctx.strokeStyle='#4ce8cc44';ctx.lineWidth=1.4;
   for(const {x,y,a,b} of legs){
    if(Math.max(px(x),px(a))<0||Math.min(px(x),px(a))>w||Math.max(py(y),py(b))<0||Math.min(py(y),py(b))>h)continue;
    ctx.beginPath();line(x,y,a,b);ctx.stroke();
   }
  }else if(key==='quiet'){
   ctx.strokeStyle='#dd9bfa9c';for(const e of local)arrow(e.i,e.j,1);
  }else{
   ctx.strokeStyle='#ffb94cca';
   for(const e of edges)if(e[key])arrow(e.i,e.j,1+Math.min(7,Math.log2(e[key])));
  }
  if(el('geometry').checked){
   ctx.lineWidth=1;ctx.beginPath();ctx.strokeStyle='#8095ae';
   for(const rings of [data.render,data.walkable])for(const ring of rings||[]){
    ring.forEach(({x,y},i)=>i?ctx.lineTo(px(x),py(y)):ctx.moveTo(px(x),py(y)));ctx.closePath();
   }
   ctx.stroke();ctx.beginPath();ctx.lineWidth=1.6;ctx.strokeStyle='#e0e9f5';
   for(const [x,y,a,b] of walls)line(x,y,a,b);
   ctx.stroke();
  }
  if(el('zones').checked){
   ctx.font='bold 12px system-ui';ctx.lineWidth=1;
   zones.forEach(({bounds:b,planned,attempts,automatic},i)=>{
    const x=px(b.left),y=py(b.top);
    ctx.strokeStyle=ctx.fillStyle=planned?'#82f5c2':'#ff9191';
    ctx.setLineDash(automatic?[3,3]:[]);
    ctx.strokeRect(x,y,(b.right-b.left)*scale,(b.bottom-b.top)*scale);
    ctx.fillText((i+1)+' · '+planned+'/'+attempts,x,y-5);
   });
   ctx.setLineDash([]);
  }
 }
 function update(){if(!frame)frame=requestAnimationFrame(draw);}
 for(const id of ['layer','geometry','zones'])el(id).onchange=update;
 el('reset').onclick=()=>{cx=(left+right)/2;cy=(top+bottom)/2;zoom=1;update();};
 canvas.onwheel=e=>{
  e.preventDefault();
  const next=Math.max(.5,Math.min(128,zoom*Math.exp(-e.deltaY*.0015)));
  cx+=(e.offsetX-w/2)/scale*(1-zoom/next);
  cy+=(e.offsetY-h/2)/scale*(1-zoom/next);
  zoom=next;update();
 };
 canvas.onpointerdown=e=>{drag=e;canvas.setPointerCapture(e.pointerId);};
 canvas.onlostpointercapture=()=>{drag=null;};
 canvas.onpointermove=e=>{
  if(drag){cx-=(e.clientX-drag.clientX)/scale;cy-=(e.clientY-drag.clientY)/scale;drag=e;update();}
  const x=(e.offsetX-w/2)/scale+cx,y=(e.offsetY-h/2)/scale+cy;
  const i=Math.floor((x-left)/cell),j=Math.floor((y-top)/cell);
  const d=i>=0&&i<gridSize&&j>=0&&j<gridSize?grid[j*gridSize+i]:0;
  let text='X '+x.toFixed(1)+'  Y '+y.toFixed(1)+'  ·  В ячейке '+measure(d);
  const key=layer.value;
  if(!drag && ['raw','planned','walked'].includes(key)){
   let best=(9/scale)**2,hit;
   for(const link of edges){
    if(!link[key])continue;
    const a=nodes[link.i],b=nodes[link.j],dx=b.x-a.x,dy=b.y-a.y;
    const u=Math.max(0,Math.min(1,((x-a.x)*dx+(y-a.y)*dy)/(dx*dx+dy*dy)));
    const dist=(x-a.x-u*dx)**2+(y-a.y-u*dy)**2;
    if(dist<best){best=dist;hit=link;}
   }
   if(hit){
    const reverse=edges.find(e=>e.i===hit.j&&e.j===hit.i);
    text+='  ·  '+hit.i+' → '+hit.j+'  ×'+hit[key]+'  ·  обратно  ×'+(reverse?.[key]||0);
   }
  }
  el('pos').textContent=text;
 };
 window.onresize=update;
 draw();
}

export function trafficHTML(data){
 const payload=JSON.stringify(data).replaceAll('<','\\u003c');
 return `<!doctype html><html lang="ru"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'">
<title>ATLAS · Карта движения NPC</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#111e2c;color:#ecf4ff;font:14px/1.45 system-ui;display:grid;grid-template-columns:300px 1fr;height:100dvh}
aside{padding:22px;overflow:auto;border-right:1px solid #344760}h1{font-size:21px;margin:5px 0 18px}
small,p{color:#afc2d6}small{font-size:12px}strong{font-size:20px;display:block;font-variant-numeric:tabular-nums}
div{border-top:1px solid #344760;padding:12px 0}label{display:block;margin:6px 0}select,button{padding:9px;color:inherit;background:#20344a;border:1px solid #48627e;border-radius:6px;width:100%;font:inherit}
button{cursor:pointer}input{accent-color:#58d4bd}main{position:relative;min-width:0}canvas{position:absolute;width:100%;height:100%;touch-action:none;cursor:grab}canvas:active{cursor:grabbing}
output{position:absolute;bottom:15px;left:15px;background:#111e2ced;padding:6px 12px;pointer-events:none}#notice{color:#ffb97e}
@media(max-width:680px){body{grid-template-columns:1fr;grid-template-rows:38dvh 1fr}aside{padding:14px}}
</style>
<aside><small>ATLAS  /  NPC</small><h1>Карта движения</h1>
<select id="layer" aria-label="Слой"><option value="heat">Плотность движения</option><option value="legs">Фактические пути</option><option value="raw">Выборы A*</option><option value="planned">После спрямления</option><option value="walked">Пройденные рёбра</option><option value="quiet">Неиспользованные связи</option></select>
<p id="guide"></p><label><input id="geometry" type="checkbox" checked> Стены и границы</label>
<label><input id="zones" type="checkbox" checked> Зоны интереса</label>
<p>У зоны указан номер и число построенных путей из всех попыток. Пунктиром показаны временные зоны.</p>
<button id="reset">Показать весь этаж</button><p>Колесо меняет масштаб. Перетаскивайте карту мышью.</p>
<div>Пройденный путь<strong id="distance"></strong><small id="grid"></small></div>
<div>Доля пути в 10% самых посещаемых ячеек среди непустых<strong id="share"></strong></div>
<div>Известные проходимые рёбра<strong id="edges"></strong><small id="counts"></small></div>
<p id="notice"></p></aside><main><canvas id="map"></canvas><output id="pos"></output></main>
<script type="application/json" id="data">${payload}</script>
<script>(${showTraffic.toString()})(JSON.parse(document.getElementById('data').textContent),${trafficData.toString()})</script></html>`;
}
