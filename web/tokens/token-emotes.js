import {paint as theme} from '../themes/theme.js';

export const reactionNames=['Восхищение','Ужас','Фейспалм','Злорадство','Умер','Отвращение'];
export function reactionDuration(id){
 return Number.isInteger(id)&&id>=1&&id<=reactionNames.length?2000:0;
}

// The picker and the map use the same six vector drawings from ATLAS-emotes-six-v2.
const PI=Math.PI,TAU=PI*2,clamp=x=>Math.max(0,Math.min(1,x));
const ease=x=>{x=clamp(x);return x*x*(3-2*x)};
const ramp=(t,a,b)=>ease((t-a)/(b-a)),fade=(t,a,b,c,d)=>ramp(t,a,b)*(1-ramp(t,c,d));
const bell=(t,a,b)=>Math.exp(-(((t-a)/b)**2));
const hash=n=>((Math.sin(n*311.17+2)*1543.479)%1+1)%1;

// Only the fixed paths below are cached. No token artwork is retained here.
const paths=new Map();
const pat=d=>{if(!paths.has(d))paths.set(d,new Path2D(d));return paths.get(d)};
function path(g,d,fill,stroke,w=2.7){const p=pat(d);if(fill){g.fillStyle=fill;g.fill(p)}if(stroke){g.strokeStyle=stroke;g.lineWidth=w;g.stroke(p)}}
function oval(g,x,y,rx,ry,fill,stroke,w=2.7,rot=0){g.beginPath();g.ellipse(x,y,Math.max(.01,rx),Math.max(.01,ry),rot,0,TAU);if(fill){g.fillStyle=fill;g.fill()}if(stroke){g.strokeStyle=stroke;g.lineWidth=w;g.stroke()}}
function line(g,points,color,w=2.7){g.beginPath();g.moveTo(points[0],points[1]);for(let i=2;i<points.length;i+=2)g.lineTo(points[i],points[i+1]);g.strokeStyle=color;g.lineWidth=w;g.stroke()}
function grad(g,y1,y2,a,b){let v=g.createLinearGradient(0,y1,0,y2);v.addColorStop(0,a);v.addColorStop(1,b);return v}
function star(g,x,y,r,color,rot=0,spikes=4,inner=.33,stroke=null){g.save();g.translate(x,y);g.rotate(rot);g.beginPath();for(let i=0;i<spikes*2;i++){let a=-PI/2+i*PI/spikes,q=i%2?r*inner:r;let px=Math.cos(a)*q,py=Math.sin(a)*q;i?g.lineTo(px,py):g.moveTo(px,py)}g.closePath();g.fillStyle=color;g.fill();if(stroke){g.strokeStyle=stroke;g.lineWidth=2;g.stroke()}g.restore()}
const ink='#1c2226',softInk='#343c42',ivory='#f0eee9',steel='#aeb8bf',orange='#f6a14e',gold='#ffd08a',cyan='#79cfe1',purple='#bda6d7',green='#a5c9a0',rose='#ef9c91';
function frame(g,x,y,d,rotation=0,sx=1,sy=1,alpha=1){g.save();g.translate(x,y);g.rotate(rotation);g.scale(d/100*sx,d/100*sy);g.globalAlpha*=clamp(alpha);g.lineCap=g.lineJoin='round'}
function head(g,d,top='#e4e7e5',bottom='#9faeb5',stroke=ink){path(g,d,grad(g,-48,48,top,bottom),stroke,3.2)}
function expression(g,i,x,y,d,t=1,rotation=0,opacity=1,scaleX=1,scaleY=1){
 frame(g,x,y,d,rotation,scaleX,scaleY,opacity);
 if(i===0){
  head(g,'M0 -46 C26 -46 43 -28 44 -3 C45 24 24 42 0 43 C-25 43 -46 24 -45 -3 C-44 -28 -26 -46 0 -46Z','#f0ece3','#b7b1a3');
  path(g,'M-28 -27 Q-17 -35 -6 -27 M7 -27 Q19 -35 29 -27',null,softInk,3.4);
  star(g,-18,-9,14,orange,.13,5,.43,ink);star(g,18,-9,14,orange,-.12,5,.43,ink);
  star(g,-19,-12,6,gold,.12,4,.28);
  path(g,'M-24 13 Q0 25 24 13 Q21 34 0 35 Q-21 34 -24 13Z',ink,ink,2.6);
  path(g,'M-20 16 Q0 24 20 16 L17 21 Q0 27 -17 21Z',ivory);
  path(g,'M-9 31 Q0 25 10 31 Q0 35 -9 31Z','#d89687');
  path(g,'M-34 7 l7 1 M27 8 l7 -1',null,'#c38f75',3.3);
 }else if(i===1){
  head(g,'M-1 -47 C27 -47 43 -25 39 -5 C37 6 31 16 28 29 Q20 47 0 48 Q-23 47 -30 29 C-33 16 -40 6 -41 -5 C-44 -27 -28 -47 -1 -47Z','#e7eaf0','#9cabb8');
  path(g,'M-32 -25 Q-25 -37 -11 -31 M10 -31 Q24 -37 32 -25',null,ink,3.3);
  oval(g,-17,-8,12,16,ivory,ink,2.8,-.13);oval(g,17,-8,12,16,ivory,ink,2.8,.13);
  oval(g,-16,-6,4.7,6.1,ink);oval(g,16,-6,4.7,6.1,ink);
  path(g,'M-5 8 Q0 4 5 8',null,softInk,2.6);
  oval(g,0,25,11.5,17,ink,ink,2.2);path(g,'M-7 12 Q0 9 7 12 L5 16 H-5Z',ivory);oval(g,0,35,6.7,3.2,'#b57673');
  path(g,'M-31 6 Q-25 9 -23 12 M31 6 Q25 9 23 12',null,'#9b7776',2.7);
 }else if(i===2){
  g.save();g.rotate(-.16);
  head(g,'M-6 -44 C22 -44 39 -26 39 -1 C39 25 19 43 -5 43 C-27 43 -45 24 -45 -1 C-45 -25 -30 -44 -6 -44Z','#e0e5e7','#a1afb3');
  path(g,'M-32 -7 Q-23 0 -14 -5 M8 -5 Q16 0 22 -6',null,ink,3.2);
  path(g,'M-19 20 Q-7 14 7 19',null,ink,3.2);
  g.restore();
  const approach=1-ramp(t,.09,.33);
  g.save();g.translate(30*approach,-21*approach);g.rotate(.62*approach);
  path(g,'M37 45 Q24 40 14 29 L-8 12 Q-20 11 -33 5 C-41 0 -43 -6 -38 -10 Q-34 -12 -27 -9 L-14 -4 L-36 -23 Q-42 -29 -36 -34 Q-32 -37 -25 -31 L-7 -16 L-25 -40 Q-30 -47 -23 -50 Q-18 -51 -13 -44 L5 -21 L-4 -46 Q-6 -53 0 -55 Q7 -55 10 -47 L20 -23 Q21 -36 28 -39 Q36 -43 39 -35 Q40 -29 34 -14 L29 6 Q32 18 44 29Z',grad(g,-52,39,'#f5f4ed','#adb9bd'),ink,3);
  path(g,'M-14 -4 Q-4 -1 0 6 M-7 -16 Q2 -10 6 -3 M5 -21 Q12 -13 14 -5 M20 -23 Q13 -16 18 3 M32 -29 L28 -24',null,'#77868c',2.3);
  path(g,'M28 34 L38 21 L48 32 L38 46 Q31 50 24 43Z',theme.panel,ink,2.7);
  path(g,'M29 33 L40 24',null,theme.accent,3.2);g.restore();
 }else if(i===3){
  path(g,'M-24 -28 Q-45 -39 -37 -55 Q-28 -44 -11 -39 L-13 -23Z',grad(g,-54,-22,'#daaac8','#887397'),ink,3.2);
  path(g,'M22 -28 Q43 -39 37 -55 Q27 -44 11 -39 L13 -23Z',grad(g,-54,-22,'#daaac8','#887397'),ink,3.2);
  head(g,'M0 -43 C25 -43 44 -28 44 -3 Q47 23 25 37 Q13 43 0 44 Q-25 43 -44 23 Q-49 -1 -41 -19 Q-32 -42 0 -43Z','#c6b6d6','#84718f');
  path(g,'M-33 -17 Q-20 -17 -7 -5 Q-16 7 -26 2 Q-32 -2 -33 -17Z',ivory,ink,2.6);
  path(g,'M7 -5 Q20 -17 34 -20 Q34 -2 24 2 Q14 6 7 -5Z',ivory,ink,2.6);
  oval(g,-19,-4,4.5,6.2,ink);oval(g,19,-4,4.5,6.2,ink);
  path(g,'M-33 -19 L-7 -5 M7 -5 L34 -22',null,ink,3.6);
  path(g,'M-26 13 Q0 25 30 9 Q25 36 2 34 Q-17 33 -26 13Z',ink,ink,2.4);
  path(g,'M-21 16 Q0 25 25 13 L22 24 Q3 30 -16 22Z',ivory);
  line(g,[-8,21,-8,26],softInk,1.8);line(g,[5,23,5,28],softInk,1.8);line(g,[16,20,16,26],softInk,1.8);
 }else if(i===4){
  head(g,'M-1 -46 C27 -46 43 -27 43 -2 Q43 16 30 23 L24 24 L22 39 Q20 46 12 46 H-13 Q-21 45 -22 38 L-25 24 Q-43 18 -43 -2 C-43 -28 -25 -46 -1 -46Z','#f0eee9','#a8b8c2');
  oval(g,-17,-6,12.5,14,ink,null,0,-.18);oval(g,17,-6,12.5,14,ink,null,0,.18);
  line(g,[-22,-11,-12,-1],steel,3.2);line(g,[-12,-11,-22,-1],steel,3.2);
  line(g,[12,-11,22,-1],steel,3.2);line(g,[22,-11,12,-1],steel,3.2);
  path(g,'M0 10 L-6 21 Q0 18 6 21Z',ink);
  path(g,'M-19 28 Q0 34 19 28 L18 37 Q0 41 -18 37Z',ivory,ink,2.2);
  line(g,[-9,31,-9,39],ink,2);line(g,[0,32,0,40],ink,2);line(g,[9,31,9,39],ink,2);
  path(g,'M-34 -18 Q-29 -32 -16 -37',null,'#ffffffaa',3);
 }else{
  head(g,'M-2 -45 C26 -45 42 -29 44 -4 C46 24 25 43 -1 43 C-27 43 -44 25 -45 -2 C-45 -26 -29 -45 -2 -45Z','#dbe7d1','#94a88f');
  path(g,'M-34 -24 Q-21 -31 -8 -21 M9 -22 Q21 -15 31 -24',null,ink,3.8);
  path(g,'M-31 -8 L-9 -4 M11 -5 Q20 -9 30 -7',null,ink,4.6);
  path(g,'M-5 -12 Q-1 -6 -5 0 L-10 7 Q-2 12 5 7 M2 -12 L7 -3 M-15 2 L-10 5',null,softInk,2.8);
  path(g,'M-27 17 Q-12 9 0 16 Q12 24 24 14 Q27 25 15 31 Q4 29 -4 26 Q-15 21 -27 26Z',ink,ink,2.5);
  path(g,'M-22 18 Q-12 13 -4 18 Q9 27 22 17 L20 21 Q7 30 -4 22 Q-14 17 -22 21Z',ivory);
  path(g,'M-31 9 l5 2 M28 5 l6 -2',null,'#7b9079',3.2);
 }
 g.restore();
}
function circle(g,x,y,r,color,w=1.5,alpha=1){g.save();g.globalAlpha*=clamp(alpha);oval(g,x,y,r,r,null,color,w);g.restore()}
function shadow(g,x,y,d,alpha=.4,sx=1){g.save();g.globalAlpha*=alpha;oval(g,x,y+d*.37,d*.55*sx,d*.19,'#101416');g.restore()}
function burstLines(g,x,y,r,t,color,count=7){for(let j=0;j<count;j++){let a=-PI*.94+j/(count-1)*PI*.88,b=r*(1.07+.10*hash(j)),ex=r*(1.34+.16*hash(j));g.save();g.globalAlpha*=clamp(t);line(g,[x+Math.cos(a)*b,y+Math.sin(a)*b,x+Math.cos(a)*ex,y+Math.sin(a)*ex],color,Math.max(1.3,r*.065));g.restore()}}
function bloom(g,x,y,r,color,alpha=.25){
 if(alpha<=0||r<=0)return;g.save();g.globalAlpha*=clamp(alpha);let glow=g.createRadialGradient(x,y,0,x,y,r);
 glow.addColorStop(0,color+'c0');glow.addColorStop(.4,color+'40');glow.addColorStop(1,color+'00');g.fillStyle=glow;g.fillRect(x-r,y-r,2*r,2*r);g.restore();
}
function flashRing(g,x,y,r,travel,t,length,color,w=2,ratio=1){
 if(t<=0||t>=length)return;const q=clamp(t/length),e=1-(1-q)**3;
 g.save();g.globalAlpha*=((1-q)**1.5)*.8;oval(g,x,y,r+travel*e,(r+travel*e)*ratio,null,color,Math.max(.7,w*(1-q)));g.restore();
}
function sparkBurst(g,x,y,t,d,count,colors,arc=TAU,direction=-PI,shape='star',life=.55){
 if(t<=0||t>=life)return;
 const q=clamp(t/life),e=1-(1-q)**2;
 for(let j=0;j<count;j++){
  const a=direction+arc*(j+.45)/count+(hash(j+45)-.5)*.25,dist=d*(.42+.5*hash(j+14))*e;
  const px=x+Math.cos(a)*dist,py=y+Math.sin(a)*dist+d*.23*q*q;
  const r=d*(.037+.034*hash(j+8))*(1-.5*q),color=colors[j%colors.length];g.save();g.globalAlpha*=((1-q)**.8)*.9;
  if(shape==='star')star(g,px,py,r*1.6,color,a+t*2);
  else if(shape==='confetti'){g.translate(px,py);g.rotate(a+t*4*(hash(j+5)-.5));g.fillStyle=color;g.fillRect(-r,-r*.45,2*r,r*.9)}
  else line(g,[px-Math.cos(a)*r,py-Math.sin(a)*r,px+Math.cos(a)*r,py+Math.sin(a)*r],color,Math.max(1.2,r*.60));g.restore();
 }
}
function arcAccent(g,x,y,rx,ry,start,end,color,width,alpha){
 g.save();g.globalAlpha*=clamp(alpha);g.beginPath();g.ellipse(x,y,rx,ry,0,start,end);g.strokeStyle=color;g.lineWidth=width;g.stroke();g.restore();
}
function discoFloor(g,x,y,d,t,k){
 if(k<=0)return;g.save();const alpha=g.globalAlpha*k,colors=['#e78eae','#8bd1db','#bda6d7','#f6a14e','#a5c9a0','#8498ce'],c=d*.38;
 bloom(g,x,y,d*1.16,cyan,k*.12);
 for(let a=-2;a<=2;a++)for(let b=-1;b<=1;b++){
  const color=colors[(a+2+2*(b+1))%colors.length],p=.5+.5*Math.sin(t*TAU*1.7+a*.92+b*.7);
  const xx=x+(a-.5)*c+1.5,yy=y+b*c*.57-c*.27+1;
  g.globalAlpha=alpha*(.28+.47*p);g.fillStyle=color;g.fillRect(xx,yy,c-3,c*.54-2);
  g.globalAlpha=alpha*(.15+.35*p);g.strokeStyle=color;g.lineWidth=1.1;g.strokeRect(xx+.6,yy+.6,c-4.2,c*.54-3.2);
  if(p>.66){g.globalAlpha=alpha*p*.24;g.fillStyle=ivory;g.fillRect(xx+2,yy+2,c-7,1.5)}
 }
 g.globalAlpha=alpha*.55;g.strokeStyle=theme.border;g.lineWidth=1;g.strokeRect(x-2.5*c,y-c*.855,5*c,1.71*c);
 g.restore()
}

const tones=[orange,rose,gold,purple,cyan,green];
function renderPose(g,i,t,d,image,imageSize){
 const baseX=0,baseY=0,em=Math.max(28,d*.76),k=fade(t,0,.17,1.66,2);
 let x=baseX,y=baseY,rot=0,sx=1,sy=1,shade=null;
 let emblemX=x,emblemY=y-d/2-em*.58-9,emblemRot=0,emblemScale=1,emblemAlpha=k,faceX=1,faceY=1;
 const warmup=bell(t,.12,.095);
 if(i===0&&k>0){
  const beat=t*TAU*1.7,side=Math.sin(beat)*k,hop=(.9*bell(t,.37,.15)+.85*bell(t,.96,.16)+.62*bell(t,1.42,.14))*k,squash=(bell(t,.18,.07)+.65*bell(t,.56,.07)+.48*bell(t,1.17,.08))*k;
  discoFloor(g,baseX,baseY+d*.31,d,t,k);
  x+=d*.24*side;y+=d*(-.32*hop+.065*squash);rot=side*.29+.08*Math.sin(beat*2)*k;
  sx=1+.17*squash-.07*hop;sy=1-.15*squash+.10*hop;
  const turn=fade(t,.75,.85,1.08,1.21),spin=Math.abs(Math.cos((t-.75)*TAU*1.72));sx*=1-turn*(1-Math.max(.09,spin));
  emblemX=x;emblemY=y-d/2-em*.58-9;emblemRot=side*.13;emblemScale=1+.12*hop;
  const colors=[orange,cyan,purple,gold];for(let j=0;j<4;j++){const a=j*TAU/4+t*2.15;g.save();g.globalAlpha*=k*(.48+.38*Math.sin(t*4+j)**2);star(g,emblemX+Math.cos(a)*em*.72,emblemY+Math.sin(a)*em*.67,em*(.10+.035*hash(j)),colors[j],a);g.restore()}
  sparkBurst(g,baseX,baseY+d*.12,t-.27,d*1.23,11,colors,PI*1.35,-PI*1.15,'confetti',.58);
  sparkBurst(g,baseX,baseY+d*.09,t-.94,d*1.14,9,colors,PI*1.3,-PI*1.15,'star',.53);
  flashRing(g,baseX,baseY+d*.25,d*.35,d*.56,t-.39,.33,cyan,2,.37);
 } else if(i===1&&k>0){
  const spring=bell(t,.26,.085),hold=fade(t,.26,.42,1.19,1.68),shake=Math.sin(t*38)*hold*.048,release=bell(t,1.19,.13);
  x+=d*(.16*spring+shake+.12*hold-.04*release);y+=d*(.07*warmup-.27*spring-.065*hold+.07*release);rot=k*(.18*spring+.10*hold+Math.sin(t*29)*.045*hold);
  sx=1+.14*warmup-.18*spring+.06*release;sy=1-.12*warmup+.22*spring-.04*release;
  emblemX=x;emblemY=y-d/2-em*.61-9;emblemRot=Math.sin(t*32)*.055*hold;emblemScale=1+.20*spring;faceX=1-.11*spring;faceY=1+.15*spring;
  burstLines(g,emblemX,emblemY,em*.44,fade(t,.18,.27,.68,1.18),rose,7);
  flashRing(g,x,y,d*.48,d*.56,t-.24,.38,rose,2.1,1);
  sparkBurst(g,emblemX,emblemY-em*.14,t-.22,em*.90,7,[rose,ivory],PI*.95,-PI*.97,'line',.38);
 } else if(i===2&&k>0){
  const hit=bell(t,.34,.075),sag=fade(t,.34,.65,1.40,1.78),anticipation=fade(t,.02,.13,.16,.31);
  y+=d*(.19*hit+.12*sag-.055*anticipation);x-=d*(.095*sag+.055*hit);rot=.12*anticipation-.28*sag-.11*hit;sx=1+.15*hit-.045*anticipation;sy=1-.19*hit+.055*anticipation;
  emblemX=x;emblemY=y-d/2-em*.58-9;emblemRot=-.19*sag;emblemScale=1+.12*hit;faceY=1-.08*hit;
  const swipe=fade(t,.13,.22,.33,.46);arcAccent(g,emblemX+em*.11,emblemY-em*.02,em*.70,em*.60,-PI*.97,-PI*.16,gold,Math.max(1.5,em*.045),swipe*.65);
  if(hit>.05){g.save();g.globalAlpha*=hit*.9;star(g,emblemX+em*.45,emblemY-em*.35,em*.24,gold,.17);g.restore()}
  sparkBurst(g,emblemX+em*.29,emblemY-em*.26,t-.32,em*.70,6,[gold,ivory],PI*.8,-PI*.64,'line',.32);
  flashRing(g,x,y+d*.27,d*.27,d*.45,t-.34,.40,ivory,1.9,.45);
 } else if(i===3&&k>0){
  const lean=fade(t,.10,.38,1.48,1.85),laugh=Math.sin((t-.22)*TAU*2.25)*lean,beat=Math.abs(laugh),lift=bell(t,.36,.15);
  x+=d*.105*lean;y-=d*(.095*beat+.10*lift);rot=.14*lean+.14*laugh;sx=1+.085*laugh;sy=1-.072*laugh;
  emblemX=x;emblemY=y-d/2-em*.58-9;emblemRot=.17*lean+.11*Math.sin(t*6)*lean;emblemScale=1+.10*beat;
  for(let j=0;j<3;j++){let a=t*2.0+j*TAU/3;g.save();g.globalAlpha*=k*.6;star(g,emblemX+Math.cos(a)*em*.70,emblemY+Math.sin(a)*em*.64,em*.12,purple,a,4);g.restore()}
  for(let j=0;j<2;j++){let o=fade(t,.42+j*.35,.51+j*.35,.62+j*.35,.83+j*.35);arcAccent(g,emblemX+em*.36,emblemY-em*.06,em*(.24+j*.10),em*(.31+j*.10),-.72,.37,purple,Math.max(1.4,em*.045),o*.7)}
  sparkBurst(g,emblemX+em*.07,emblemY-em*.16,t-.36,em*.84,6,[purple,ivory],PI,-PI,'star',.49);
 } else if(i===4&&k>0){
  const collapse=ramp(t,.23,.55),recover=ramp(t,1.56,1.92),fall=collapse*(1-recover),rise=ramp(t,.58,1.16)*(1-ramp(t,1.50,1.82)),impact=bell(t,.55,.073),anticipation=fade(t,.04,.16,.20,.38);
  x+=d*(.21*fall-.045*anticipation);y+=d*(.20*fall+.03*impact-.065*anticipation);rot=fall*1.43-.16*anticipation;sx=1-.55*fall-.08*impact;sy=1+.06*fall+.10*impact;shade='#151b24'+Math.round(0x5e*fall).toString(16).padStart(2,'0');
  emblemAlpha=k*ramp(t,.39,.62)*(1-ramp(t,1.47,1.83));emblemX=baseX+Math.sin(t*5)*d*.095*rise;emblemScale=1-.09*rise;emblemY=baseY-d*.52-em*.38-d*.80*rise;emblemRot=-.045;
  g.save();g.globalAlpha*=k*.76*rise;g.beginPath();g.moveTo(x,y-d*.20);g.bezierCurveTo(x-d*.48,y-d*.48,emblemX+d*.36,emblemY+em*.75,emblemX,emblemY+em*.45);g.strokeStyle=cyan;g.lineWidth=Math.max(1.1,d*.023);g.stroke();g.restore();
  if(rise>.01){bloom(g,emblemX,emblemY,em*.86,cyan,k*.21*rise);g.save();g.globalAlpha*=emblemAlpha*rise;oval(g,emblemX,emblemY-em*.58,em*.30,em*.084,null,gold,Math.max(1.6,em*.045));star(g,emblemX+em*.27,emblemY-em*.62,em*.085,ivory,.18);g.restore()}
  flashRing(g,baseX,baseY+d*.27,d*.31,d*.58,t-.52,.4,ivory,2.0,.38);
  sparkBurst(g,baseX,baseY+d*.22,t-.53,d*.76,9,[ivory,steel],PI,0,'line',.40);
  sparkBurst(g,baseX,baseY,t-1.62,d*.88,8,[cyan,ivory],TAU,0,'star',.33);
 } else if(i===5&&k>0){
  let recoil=fade(t,.17,.43,1.35,1.77),snap=bell(t,.31,.10),shudder=bell(t,.91,.16)*Math.sin(t*28);
  x-=d*(.23*recoil+.095*snap+.035*shudder);y+=d*(.065*recoil-.035*snap);rot=-.31*recoil-.12*snap+.05*shudder;sx=1+.10*snap+.03*shudder;sy=1-.10*snap;
  emblemX=x-d*.07*recoil;emblemY=y-d/2-em*.59-9;emblemRot=-.18*recoil;emblemScale=1+.085*snap;faceX=1+.05*snap;faceY=1-.07*snap;
  for(let j=0;j<3;j++){
   let f=fade(t,.23+j*.10,.43+j*.10,1.30+j*.09,1.73+j*.04),move=ramp(t,.28+j*.10,1.54);
   let xx=emblemX+em*(.54+j*.16+.12*move),yy=emblemY+em*(.25-j*.15-.18*move)-Math.sin(t*5+j)*em*.04;
   g.save();g.globalAlpha*=f*.84;g.beginPath();g.moveTo(xx,yy+em*.14);g.bezierCurveTo(xx-em*.09,yy,xx+em*.11,yy-em*.06,xx,yy-em*.19);g.strokeStyle=green;g.lineWidth=Math.max(1.5,em*.055);g.stroke();g.restore();
  }
  sparkBurst(g,emblemX+em*.48,emblemY+em*.15,t-.31,em*.59,5,[green,ivory],PI*.6,-.6,'line',.34);
 }
 shadow(g,x,baseY,d,.38*k,i===4?1.1:1);
 g.save();g.translate(x,y);g.rotate(rot);g.scale(sx,sy);
 g.drawImage(image,-imageSize/2,-imageSize/2,imageSize,imageSize);
 if(shade)oval(g,0,0,d/2,d/2,shade);
 circle(g,0,0,d*.5+3,theme.accent,1.25,.7*k);
 g.restore();
 if(emblemAlpha>0){
  const pop=.68+.32*ramp(t,.06,.22)+.13*bell(t,.23,.07);
  bloom(g,emblemX,emblemY,em*.89,tones[i],emblemAlpha*(i===0||i===4?.22:.11));
  g.save();g.shadowColor='#00000075';g.shadowBlur=3.5;g.shadowOffsetY=2;
  expression(g,i,emblemX,emblemY,em*emblemScale*pop,t,emblemRot,emblemAlpha,faceX,faceY);
  g.restore();
 }
}

// The token renderer normally supplies cached artwork. Use a single canvas if
// all entries in its cache are pinned and this sprite could not be cached.
let scratch;
export function drawAnimatedReaction(ctx,reaction,x,y,diameter,spec,image,zoom=1){
 if(!image){
  scratch??=new OffscreenCanvas(1,1);
  if(scratch.width!==spec.w||scratch.height!==spec.h){scratch.width=spec.w;scratch.height=spec.h;}
  const sprite=scratch.getContext('2d');
  sprite.clearRect(0,0,spec.w,spec.h);spec.paint(sprite);image=scratch;
 }
 // The regular pass uses screen pixels, the fog foreground uses world units.
 const d=Math.min(94,Math.max(32,diameter*zoom)),scale=diameter/d;
 ctx.save();
 try{
  ctx.translate(x,y);ctx.scale(scale,scale);
  ctx.lineCap=ctx.lineJoin='round';
  renderPose(ctx,reaction.id-1,reaction.elapsed/1000,d,image,d*spec.w/spec.d);
 }finally{ctx.restore();}
}

export function paintReactionPreviews(buttons){
 buttons.forEach((button,index)=>{
  const card=document.createElement('canvas');
  card.width=card.height=112;card.setAttribute('aria-hidden','true');
  expression(card.getContext('2d'),index,56,56,86);
  button.append(card);
 });
}

export class TokenEmotes{
 active=new Map();
 start(token,id,now){
  const duration=reactionDuration(id);
  if(!duration)return false;
  this.active.delete(token.id);
  if(this.active.size>=16)this.active.delete(this.active.keys().next().value);
  this.active.set(token.id,{id,floor:token.floorId,revision:token.transitionRevision,start:now,until:now+duration,elapsed:0});
  return true;
 }
 advance(tokens,floor,now){
  for(const [id,reaction] of this.active){
   const token=tokens[id];
   if(!token||reaction.floor!==floor||token.floorId!==floor||reaction.revision!==token.transitionRevision||now>=reaction.until){
    this.active.delete(id);continue;
   }
   reaction.elapsed=Math.max(0,now-reaction.start);
  }
  return this.active.size?this.active:null;
 }
 clear(){this.active.clear();}
}
