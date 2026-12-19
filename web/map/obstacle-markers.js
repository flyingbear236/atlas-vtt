// Visual encoding from atlas-wall-markers-v11. Pairs use the server's
// origin-side convention (-1,+1); a marker is placed on the destination side.
export const MARKER_ORDER=['projectile','vision','move'];
const WHITE='#f0f2f1',GRAY='#687175',BLACK='#191d20',YELLOW='#e4bf70';
const SLOT=31, OFFSET=19;
const same=(a,b)=>a[0]===b[0]&&a[1]===b[1];
export function wallMarkerRows(p,open=false,factor=1){
 const v=open?{}:p.properties||{},actions=v.actions||{},rules=v.crossingEffects||[];
 const applies=(side,origin)=>!side||side===origin;
 const read={
  move:o=>[!(v.blocksMovement&&applies(v.movementSide,o)),applies(v.movementEffectSide,o)&&rules.some(r=>r.event==='move')],
  vision:o=>[!(v.blocksVision&&applies(open?0:p.visionSide,o)),false],
  projectile:o=>[!(applies(v.actionSide,o)&&(actions.projectile??actions.default??false)),applies(v.effectSide,o)&&!!(v.actorEffects?.length||v.targetEffects?.length||rules.some(r=>r.event==='action'&&(!r.category||r.category==='projectile')))]
 };
 return MARKER_ORDER.map(key=>[key,[-1,1].map(side=>read[key](side*factor))]);
}
export function markerLayout(rows,full,flip=false){
 const items=[];
 for(const [slot,[key,pair]] of rows.entries()){
  // Origin +normal crosses towards -normal, and vice versa.
  const [negative,positive]=flip?pair:[pair[1],pair[0]],x=(slot-1)*SLOT;
  if(same(negative,positive)){
   items.push({key,x,y:0,state:negative,mask:negative[0]?3:0,compact:!full});continue;
  }
  for(const [sign,state] of [[-1,negative],[1,positive]]){
   if(!state[0]&&!state[1])continue;
   items.push({key,x,y:sign*OFFSET,state,mask:state[0]?(sign>0?1:2):0,compact:false});
  }
 }
 return items;
}
// Exact single-piece silhouette of v10. Local +Y is the positive normal.
export function chipPath(mask){
 const top=(mask&2)?'M-11 -11L0 -18L11 -11':'M-11 -7.5Q-11 -11 -7.5 -11H7.5Q11 -11 11 -7.5';
 const bottom=(mask&1)?'V11L0 18L-11 11':'V7.5Q11 11 7.5 11H-7.5Q-11 11 -11 7.5';
 return top+bottom+'Z';
}
// Same geometry as the SVG reference; use paths in both Canvas and sidebar SVG.
const EYE='M-9 0Q0-12 9 0Q0 12-9 0Z', PUPIL='M3 0A3 3 0 1 1-3 0A3 3 0 1 1 3 0Z';
const BULLET='M-9-3.5H3Q7-3.5 10 0Q7 3.5 3 3.5H-9Z',BULLET_LINES='M-5-3.5V3.5M-9-5V5';
const FOOT='M0-5.5A3.4 5.5 0 1 1 0 5.5A3.4 5.5 0 1 1 0-5.5Z M-1.3 7H1.3Q2.3 7 2.3 8V9.2Q2.3 10.2 1.3 10.2H-1.3Q-2.3 10.2-2.3 9.2V8Q-2.3 7-1.3 7Z';
const FEET=[[-5,1,-17],[5,-5,17]];
let paths;
function canvasPaths(){return paths??={chips:[0,1,2,3].map(mask=>new Path2D(chipPath(mask))),eye:new Path2D(EYE),pupil:new Path2D(PUPIL),bullet:new Path2D(BULLET),bulletLines:new Path2D(BULLET_LINES),foot:new Path2D(FOOT)};}
export function markerGlyphSVG(key,color=WHITE){
 const common=`fill="none" stroke="${color}" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"`;
 if(key==='move')return FEET.map(([x,y,a])=>`<path d="${FOOT}" fill="${color}" transform="translate(${x} ${y}) rotate(${a})"/>`).join('');
 if(key==='vision')return `<path d="${EYE}" ${common}/><path d="${PUPIL}" fill="${color}"/>`;
 return `<path d="${BULLET}" fill="${color}" fill-opacity=".14"/><path d="${BULLET} ${BULLET_LINES}" ${common}/>`;
}
function chipSVG(item){const {key,state,mask,x,y}=item,color=state[0]?WHITE:GRAY;
 return `<g transform="translate(${x} ${y})"><path d="${chipPath(mask)}" fill="${BLACK}"/>${markerGlyphSVG(key,color)}${state[1]?`<circle cx="11" cy="-11" r="3.35" fill="${YELLOW}" stroke="${BLACK}" stroke-width="1.25"/>`:''}</g>`;
}
// One fixed column per property, matching the map. A differing effect on the
// two sides needs two chips in that column, not a misleading single yellow dot.
export function presetMarkerSVG(key,pair){
 const items=markerLayout([[key,pair]],true).map(item=>({...item,x:0}));
 if(items.length===1)items[0].y=0;
 return `<svg viewBox="${items.length===1?'-17 -20 34 40':'-17 -38 34 76'}" aria-hidden="true">${items.map(chipSVG).join('')}</svg>`;
}
function drawGlyph(ctx,key,color){const p=canvasPaths();ctx.strokeStyle=color;ctx.fillStyle=color;ctx.lineWidth=1.65;ctx.lineCap='round';ctx.lineJoin='round';
 if(key==='move'){for(const [x,y,a] of FEET){ctx.save();ctx.translate(x,y);ctx.rotate(a*Math.PI/180);ctx.fill(p.foot);ctx.restore();}}
 else if(key==='vision'){ctx.stroke(p.eye);ctx.fill(p.pupil);}
 else{ctx.save();ctx.globalAlpha*=.14;ctx.fill(p.bullet);ctx.restore();ctx.stroke(p.bullet);ctx.stroke(p.bulletLines);}
}
function circle(ctx,x,y,r,color,outline=0){ctx.beginPath();ctx.arc(x,y,r,0,Math.PI*2);ctx.fillStyle=color;ctx.fill();if(outline){ctx.strokeStyle=BLACK;ctx.lineWidth=outline;ctx.stroke();}}
function drawCompactBar(ctx,[allowed,effect]){
 ctx.beginPath();ctx.roundRect(-8,-5,16,10,2.5);
 ctx.fillStyle='#181a1d';ctx.fill();ctx.strokeStyle='#8b8e92';ctx.lineWidth=.8;ctx.stroke();
 ctx.beginPath();ctx.roundRect(-5,-2,10,4,1);
 ctx.fillStyle=allowed?WHITE:'#050505';ctx.fill();
 if(!allowed){ctx.strokeStyle='#777a7e';ctx.lineWidth=.65;ctx.stroke();}
 if(effect)circle(ctx,8,-5,2.4,YELLOW,1);
}
export function markerOrientation(a,b){
 const dx=b.x-a.x,dy=b.y-a.y,flip=dx<0||(dx===0&&dy<0);
 return {angle:Math.atan2(flip?-dy:dy,flip?-dx:dx),flip};
}
export function drawWallMarkers(ctx,a,b,center,rows,full,size,alpha=1,iconSize=size){
 if(alpha<.005||!(size>0)||(a.x===b.x&&a.y===b.y))return;
 const {angle,flip}=markerOrientation(a,b),items=markerLayout(rows,full,flip),cos=Math.cos(angle),sin=Math.sin(angle);
 ctx.save();ctx.translate(center.x,center.y);ctx.globalAlpha*=alpha;ctx.setLineDash([]);
 for(const {x,y,state,mask,key,compact} of items){
  const scale=compact?size:iconSize;
  ctx.save();ctx.translate(x*size*cos-y*iconSize*sin,x*size*sin+y*iconSize*cos);ctx.scale(scale,scale);
  if(compact){ctx.rotate(angle);drawCompactBar(ctx,state);}
  else{ctx.save();ctx.rotate(angle);ctx.fillStyle=BLACK;ctx.fill(canvasPaths().chips[mask]);if(state[1])circle(ctx,11,-11,3.35,YELLOW,1.25);ctx.restore();drawGlyph(ctx,key,state[0]?WHITE:GRAY);}
  ctx.restore();
 }
 ctx.restore();
}

const COS_TURN=Math.cos(35*Math.PI/180);
// A degree-two vertex joins only identical *oriented* semantics and a gentle
// turn. Each edge has two links at most. Open runs first, then closed loops.
// This is linear in edges+nodes, including a long curve or a large junction.
export function buildMarkerChains(segments,node,signature,readRows){
 const edges=[],adj=new Map();
 for(const [id,s] of segments){const a=node(s.a),b=node(s.b);if(!a||!b)continue;const dx=b.x-a.x,dy=b.y-a.y,length=Math.hypot(dx,dy);if(!(length>0))continue;
  const e={id,s,a,b,length,tx:dx/length,ty:dy/length,signature:[signature(s,1),signature(s,-1)],rows:readRows(s),links:[null,null]};edges.push(e);
  for(const [end,key] of [[0,s.a],[1,s.b]]){let list=adj.get(key);if(!list)adj.set(key,list=[]);list.push({e,end});}
 }
 for(const list of adj.values()){
  if(list.length!==2)continue;
  const [{e:a,end:i},{e:b,end:j}]=list;if(a===b)continue;
  const af=i===1?1:-1,bf=j===0?1:-1;
  if(a.signature[af===1?0:1]!==b.signature[bf===1?0:1]||(a.tx*b.tx+a.ty*b.ty)*af*bf<COS_TURN)continue;
  a.links[i]={e:b,end:j};b.links[j]={e:a,end:i};
 }
 const visited=new Set(),chains=[],byEdge=new Map();
 function walk(first,start){let e=first,end=start,length=0;const parts=[],bounds={left:Infinity,top:Infinity,right:-Infinity,bottom:-Infinity};
  while(e&&!visited.has(e)){visited.add(e);const a=end===0?e.a:e.b,b=end===0?e.b:e.a;
   const part={edge:{id:e.id,s:e.s,a:e.a,b:e.b,rows:e.rows},a,b,start:length,end:length+e.length};parts.push(part);length=part.end;
   bounds.left=Math.min(bounds.left,a.x,b.x);bounds.right=Math.max(bounds.right,a.x,b.x);bounds.top=Math.min(bounds.top,a.y,b.y);bounds.bottom=Math.max(bounds.bottom,a.y,b.y);
   const next=e.links[1-end];e=next?.e;end=next?.end;
  }
  const chain={parts,length,bounds};chains.push(chain);for(const part of parts)byEdge.set(part.edge.id,chain);
 }
 for(const e of edges){if(!visited.has(e)&&(!e.links[0]||!e.links[1]))walk(e,e.links[0]?1:0);}
 for(const e of edges)if(!visited.has(e))walk(e,0);
 return {chains,byEdge};
}
const MIN_LENGTH=85,INTERVAL=450;
// Half-octave zoom buckets keep anchors fixed during small zoom adjustments.
export function markerCount(length,scale){const bucket=2**(Math.round(Math.log2(scale)*2)/2);return Math.max(1,Math.round(length*bucket/INTERVAL));}
export function markerAlpha(length,scale){const smooth=(a,b,x)=>{const t=Math.max(0,Math.min(1,(x-a)/(b-a)));return t*t*(3-2*t);};return length*scale<MIN_LENGTH?0:smooth(.12,.65,scale)*smooth(MIN_LENGTH-1,100,length*scale);}
function intersects(a,b){return a.left<=b.right&&a.right>=b.left&&a.top<=b.bottom&&a.bottom>=b.top;}
function clip(a,b,v){let lo=0,hi=1;for(const [key,min,max] of [['x',v.left,v.right],['y',v.top,v.bottom]]){const d=b[key]-a[key];if(!d){if(a[key]<min||a[key]>max)return null;continue;}const t1=(min-a[key])/d,t2=(max-a[key])/d;lo=Math.max(lo,Math.min(t1,t2));hi=Math.min(hi,Math.max(t1,t2));if(lo>hi)return null;}return [lo,hi];}
// Do not enumerate markers offscreen, even on a single extremely long edge.
// Parts retain cumulative arc lengths so a group has stable positions on curves.
export function visitVisibleMarkers(chain,scale,view,visit){
 if(!intersects(chain.bounds,view))return;const count=markerCount(chain.length,scale),step=chain.length/count;
 // A typical chain has one or a handful of markers. Locate those directly
 // rather than scanning hundreds of tiny edges of a smooth contour per frame.
 if(count<=16){
  for(let i=0;i<count;i++){const pos=(i+.5)*step;let lo=0,hi=chain.parts.length-1;
   while(lo<hi){const mid=(lo+hi)>>1;if(chain.parts[mid].end<=pos)lo=mid+1;else hi=mid;}
   const part=chain.parts[lo],t=(pos-part.start)/(part.end-part.start),center={x:part.a.x+(part.b.x-part.a.x)*t,y:part.a.y+(part.b.y-part.a.y)*t};
   if(center.x>=view.left&&center.x<=view.right&&center.y>=view.top&&center.y<=view.bottom)visit(part.edge,center,pos);
  }return;
 }
 for(const part of chain.parts){const hit=clip(part.a,part.b,view);if(!hit)continue;
  const span=part.end-part.start,lo=part.start+hit[0]*span,hi=part.start+hit[1]*span;
  const first=Math.max(0,Math.ceil(lo/step-.5)),last=Math.min(count-1,Math.floor(hi/step-.5));
  for(let i=first;i<=last;i++){const pos=(i+.5)*step;if(pos>=part.end&&part!==chain.parts.at(-1))continue;const t=(pos-part.start)/span;
   visit(part.edge,{x:part.a.x+(part.b.x-part.a.x)*t,y:part.a.y+(part.b.y-part.a.y)*t},pos);
  }
 }
}
