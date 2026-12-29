import {palette,tagIcon,tagIconInfo} from '../rules/tag-icons.js';

const clip=(v,min,max)=>Math.max(min,Math.min(max,v));
const overlap=(a,b)=>Math.max(0,Math.min(a.x+a.w,b.x+b.w)-Math.max(a.x,b.x))*Math.max(0,Math.min(a.y+a.h,b.y+b.h)-Math.max(a.y,b.y));
const around=(p,r)=>({x:p.x-r,y:p.y-r,w:2*r,h:2*r});
const interpolate=(a,b,t)=>({x:a.x+(b.x-a.x)*t,y:a.y+(b.y-a.y)*t});
const MAX_CARDS=32;

export function guideModel(a,b,hits,contact=null,{width=Infinity,height=Infinity,visible,notice}={}){
 const markers=[],cards=[];
 let stop,first;
 const onScreen=p=>p.x>=0&&p.x<=width&&p.y>=0&&p.y<=height;
 function add(card){
  if(cards.length<MAX_CARDS)cards.push(card);
  else if(card.blocked){
   const index=cards.findLastIndex(c=>!c.blocked);
   if(index>=0)cards[index]=card;
  }
 }
 // Off-screen crossings affect the route, but need no DOM or layout work.
 for(const hit of hits){
  const point=interpolate(a,b,hit.t);
  if(visible&&!visible(point))continue;
  if(hit.blocked)stop??=point;
  else first??=point;
  if(!onScreen(point)||!hit.blocked&&markers.length>=128)continue;
  let marker=markers.at(-1);
  if(!marker||Math.abs(marker.t-hit.t)>=1e-9){
   marker={t:hit.t,point,colors:[],blocked:false};
   markers.push(marker);
  }
  marker.blocked||=hit.blocked;
  for(const effect of hit.effects){
   const tone=tagIconInfo(effect).tint;
   if(!marker.colors.includes(tone))marker.colors.push(tone);
   if(cards.length<MAX_CARDS||hit.blocked)add({source:hit.source,name:hit.name,point,effect,tone,blocked:hit.blocked});
  }
 }
 if(contact&&onScreen(contact.point)){
  const effect={primaryTag:'effect.blocked',text:'Путь перекрыт'},tone=tagIconInfo(effect).tint;
  markers.push({point:contact.point,colors:[tone],blocked:true,contact:true});
  for(const source of contact.sources)add({source:source.source,name:source.name,point:contact.point,effect,tone,blocked:true});
 }
 if(notice){
  const point=interpolate(a,b,.5);
  if(onScreen(point)){
   const effect={primaryTag:notice.uncertain?'effect.modifier':'effect.blocked',text:notice.text};
   cards.unshift({name:notice.name,point,effect,tone:notice.uncertain?palette.gold:tagIconInfo(effect).tint,blocked:!notice.uncertain});
   if(cards.length>MAX_CARDS)cards.pop();
  }
 }
 return {a,b,cards,markers,contact,stop,first,notice};
}

// All coordinates, including text measurements and token bounds, are CSS pixels.
export function layoutMovementCards(model,width,height,tokens=[]){
 const placed=[],result=[];
 const protect=[around(model.a,26),around(model.b,24),...model.markers.map(m=>around(m.point,18))];
 if(model.contact)protect.push(around(model.contact.target,22));
 for(const card of model.cards){
  const {w,h,point:p}=card;
  if(!w||!h||width<w+16||height<h+16)continue;
  const preferred=result.length%2?1:-1;
  let best=null,score=Infinity;
  for(const sign of [preferred,-preferred])for(const dy of [44,72,108,148,200,256])for(const dx of [0,-65,65,-125,125]){
   const x=clip(p.x-w/2+dx,8,width-w-8),y=clip(sign<0?p.y-dy-h:p.y+dy,8,height-h-8);
   const distance=Math.hypot(x+w/2-p.x,y+h/2-p.y)+(sign===preferred?0:12);
   if(distance>=score)continue;
   const box={x,y,w,h};
   if(placed.some(q=>overlap(q,box))||protect.some(q=>overlap(q,box)))continue;
   let cost=distance;
   for(const q of tokens){cost+=overlap(box,q)*5;if(cost>=score)break;}
   if(cost<score){score=cost;best=box;}
  }
  if(!best)continue;
  const {x,y}=best;
  placed.push({x:x-4,y:y-4,w:w+8,h:h+8});
  result.push({card,x,y,end:{x:clip(p.x,x+6,x+w-6),y:p.y<y?y:y+h}});
 }
 return result;
}

function element(parent,cls){
 const node=document.createElement('div');node.className=cls;parent.append(node);return node;
}
function svg(parent,tag,attrs){
 const node=document.createElementNS('http://www.w3.org/2000/svg',tag);
 for(const [key,value] of Object.entries(attrs))node.setAttribute(key,value);
 parent.append(node);return node;
}
const line=(a,b)=>`M${a.x} ${a.y}L${b.x} ${b.y}`;
function path(node,d){if(node.getAttribute('d')!==d)node.setAttribute('d',d);}

// One overlay for both gestures. Keep a bounded pool of nodes and share each
// thumbnail within the scene, including across rapid enter/leave events.
export class SpatialGuide {
 constructor(parent,load,refresh){
  this.refresh=refresh;this.load=load;this.images=new Map();this.slots=[];this.marks=[];
  this.root=element(parent,'combat-movement-guide');this.root.hidden=true;
  this.root.setAttribute('aria-hidden','true');
  this.svg=svg(this.root,'svg',{width:'100%',height:'100%',fill:'none','stroke-linecap':'round'});
  this.shadow=svg(this.svg,'path',{stroke:'#17231b','stroke-opacity':.75,'stroke-width':7});
  this.free=svg(this.svg,'path',{stroke:palette.green});
  this.modified=svg(this.svg,'path',{stroke:palette.gold});
  this.blocked=svg(this.svg,'path',{stroke:palette.red,'stroke-width':1.8,'stroke-dasharray':'6 7',opacity:.62});
  this.exitArc=svg(this.svg,'path',{stroke:palette.gold,'stroke-width':4});
  this.cone=svg(this.svg,'path',{stroke:'currentColor',fill:'currentColor','fill-opacity':.08,'stroke-width':1.5,'stroke-dasharray':'5 4'});
  this.end=svg(this.svg,'circle',{stroke:'currentColor','stroke-width':2});
  this.leaders=svg(this.svg,'g',{'stroke-dasharray':'3 3','stroke-opacity':.75});
  this.points=svg(this.svg,'g',{});
 }
 hide(){if(!this.root.hidden)this.root.hidden=true;}
 clear(){
  this.hide();
  for(const entry of this.images.values())this.release(entry);
  this.images.clear();
  for(const slot of this.slots){slot.node.remove();slot.leader.remove();}
  this.slots.length=0;
 }
 release(entry){
  entry.controller.abort();
  if(entry.url)URL.revokeObjectURL(entry.url);
 }
 thumbnail(id){
  const previous=this.images.get(id);
  if(previous){this.images.delete(id);this.images.set(id,previous);return previous;}
  if(this.images.size>=MAX_CARDS){
   const key=this.images.keys().next().value;this.release(this.images.get(key));this.images.delete(key);
  }
  const entry={controller:new AbortController()};
  this.images.set(id,entry);
  entry.ready=this.load(id,entry.controller.signal).then(blob=>{
   if(!entry.controller.signal.aborted)entry.url=URL.createObjectURL(blob);
   return entry.url;
  }).catch(()=>null);
  return entry;
 }
 slot(i,card){
  let slot=this.slots[i];
  if(!slot){
   const node=element(this.root,'crossing-card'),media=element(node,'crossing-media'),copy=element(node,'crossing-copy');
   slot={node,media,name:element(copy,'crossing-name'),value:element(copy,'crossing-value'),leader:svg(this.leaders,'path',{})};
   this.slots.push(slot);
  }
  const {effect,tone,name}=card,icon=tagIconInfo(effect);
  if(slot.tag!==icon.tag||slot.asset!==effect.artworkAssetId){
   slot.tag=icon.tag;slot.asset=effect.artworkAssetId;
   slot.media.replaceChildren(tagIcon(effect));
   slot.node.style.setProperty('--tone',tone);
   slot.leader.setAttribute('stroke',tone);
   slot.measured=false;
   if(slot.asset){
    const img=new Image();img.alt='';img.hidden=true;
    img.onload=()=>{if(img.parentNode){img.hidden=false;slot.measured=false;this.refresh();}};
    slot.media.append(img);
    this.thumbnail(slot.asset).ready.then(url=>{if(url&&img.parentNode)img.src=url;});
   }
  }
  if(slot.name.textContent!==name){slot.name.textContent=name;slot.measured=false;}
  if(slot.value.textContent!==effect.text){slot.value.textContent=effect.text;slot.measured=false;}
  if(slot.node.hidden)slot.node.hidden=false;
  slot.placed=false;
  return slot;
 }
 marker(i,m,a,b){
  let mark=this.marks[i];
  if(!mark){
   const node=svg(this.points,'g',{}),outer=svg(node,'circle',{r:13,'fill-opacity':.12,'stroke-opacity':.55});
   svg(node,'circle',{r:6,fill:'#222b25'});
   const center=svg(node,'circle',{r:2});
   const cross=svg(node,'path',{'stroke-width':1.6,d:'M-3 -3L3 3M3 -3L-3 3'});
   const ticks=svg(node,'path',{'stroke-width':2});
   const rings=svg(node,'g',{'stroke-width':2,'stroke-linecap':'butt'});
   mark={node,outer,center,cross,ticks,rings};this.marks.push(mark);
  }
  const tone=m.colors[0],angle=Math.atan2(b.y-a.y,b.x-a.x)*180/Math.PI;
  mark.node.setAttribute('transform',`translate(${m.point.x} ${m.point.y})`);
  mark.node.removeAttribute('display');
  mark.outer.setAttribute('fill',tone);mark.outer.setAttribute('stroke',tone);
  mark.center.setAttribute('fill',m.blocked?'none':tone);
  mark.cross.setAttribute('stroke',m.blocked?tone:'none');
  mark.ticks.setAttribute('stroke',tone);mark.ticks.setAttribute('transform',`rotate(${angle})`);
  path(mark.ticks,'M0 -12V-19M0 12V19');
  const key=m.colors.join();
  if(key!==mark.key){
   mark.key=key;mark.rings.replaceChildren();
   const n=m.colors.length;
   m.colors.forEach((c,j)=>svg(mark.rings,'circle',{r:6,stroke:c,pathLength:n,'stroke-dasharray':`1 ${n-1}`,'stroke-dashoffset':-j}));
  }
 }
 draw(model,{width,height,cardWidth=width,aim=false,color,radius=0,startRadius=0,cone='',tokens,exit,visible,paused}){
  if(this.root.hidden)this.root.hidden=false;
  const {a,b,markers,cards,contact,first,stop,notice}=model;
  const end=stop||b;
  const length=Math.hypot(end.x-a.x,end.y-a.y);
  const start=startRadius&&length?interpolate(a,end,Math.min(1,startRadius/length)):a;
  const split=first&&Math.hypot(first.x-a.x,first.y-a.y)<startRadius?start:first;
  this.svg.setAttribute('color',color);
  const noticeColor=notice&&!contact&&!stop&&(notice.uncertain?palette.gold:palette.red);
  this.free.setAttribute('stroke',noticeColor||palette.green);
  this.modified.setAttribute('stroke',noticeColor||palette.gold);
  for(const node of [this.free,this.modified]){
   node.setAttribute('stroke-width',aim?2.4:3.1);node.setAttribute('stroke-dasharray',aim?'9 4':'none');
  }
  if(paused&&split&&length){
   const t=Math.hypot(split.x-a.x,split.y-a.y)/length,margin=(radius+5)/length;
   const before=interpolate(a,b,Math.max(0,t-margin)),after=interpolate(a,b,Math.min(1,t+margin));
   path(this.shadow,line(a,before)+line(after,b));path(this.free,line(a,before));path(this.modified,line(after,b));
  }else{
   path(this.shadow,line(start,end));path(this.free,line(start,split||end));
   path(this.modified,split?line(split,end):'');
  }
  path(this.blocked,contact?line(contact.point,contact.target):stop?line(stop,b):'');
  let arc='';
  if(exit){
   const {point:p,center:c}=exit,r=Math.hypot(p.x-c.x,p.y-c.y),angle=Math.atan2(p.y-c.y,p.x-c.x);
   const edge=a=>({x:c.x+r*Math.cos(a),y:c.y+r*Math.sin(a)});
   const left=edge(angle-.36),right=edge(angle+.36);
   if(r>0&&(!visible||visible(left)&&visible(right)))arc='M'+left.x+' '+left.y+'A'+r+' '+r+' 0 0 1 '+right.x+' '+right.y;
  }
  if(exit||paused)this.modified.setAttribute('stroke-dasharray','7 7');
  this.end.setAttribute('stroke-dasharray',paused?'6 6':'none');
  path(this.exitArc,arc);
  path(this.cone,cone);
  this.end.setAttribute('cx',b.x);this.end.setAttribute('cy',b.y);this.end.setAttribute('r',radius);
  this.end.setAttribute('fill',aim?'none':'currentColor');this.end.setAttribute('fill-opacity',.12);
  markers.forEach((m,i)=>this.marker(i,m,a,m.contact?contact.target:b));
  for(let i=markers.length;i<this.marks.length;i++)this.marks[i].node.setAttribute('display','none');
  for(let i=0;i<cards.length;i++)cards[i].slot=this.slot(i,cards[i]);
  for(let i=cards.length;i<this.slots.length;i++){this.slots[i].node.hidden=true;path(this.slots[i].leader,'');}
  if(!cards.length)return;
  // Batch reads after updates so wrapping uses the actual system font.
  for(const card of cards){
   const slot=card.slot;
   if(!slot.measured||slot.width!==width){
    slot.w=slot.node.offsetWidth;slot.h=slot.node.offsetHeight;slot.width=width;slot.measured=true;
   }
   card.w=slot.w;card.h=slot.h;
  }
  const bounds=tokens?.()||[];
  if(radius)bounds.push(around(b,radius+4));
  for(const {card,x,y,end} of layoutMovementCards(model,cardWidth,height,bounds)){
   card.slot.placed=true;
   const {node,leader}=card.slot;
   node.style.transform=`translate(${Math.round(x)}px,${Math.round(y)}px)`;node.style.visibility='visible';
   path(leader,line(card.point,end));
  }
  for(const {slot} of cards)if(!slot.placed){slot.node.style.visibility='hidden';path(slot.leader,'');}
 }
}
