import {paint as themePaint} from '../themes/theme.js';

export const reactionNames = [
 'Улетел', 'Дискотека', 'Драматическая смерть', 'Синий экран', 'Недоумение', 'Ехидное предостережение'
];
export const reactionTiming = [0,3.4,8,12.2,15.6,18.44,21.64];
export function reactionDuration(id){
 if(!Number.isInteger(id)||id<1||id>reactionNames.length)return 0;
 return Math.round((reactionTiming[id]-reactionTiming[id-1])*1000);
}

// Coordinates, illustrations and keyframes from ATLAS-reactions-graphite.
const X=320,Y=340,PI=Math.PI,T=2*PI,{sin,cos,abs,min,max,floor,exp}=Math;
const hash=i=>(sin(311.17*i+2)*1543.479%1+1)%1;
let c,paint,tokenArt,tokenArtSize;
const clamp=x=>max(0,min(1,x));
const u=(t,a,b)=>clamp((t-a)/(b-a));
const smoothstep=x=>x*x*(3-2*x);
const s=(t,a,b)=>smoothstep(u(t,a,b));
const out=x=>1-(1-x)**3;
const fade=(t,a,b,d,e)=>s(t,a,b)*(1-s(t,d,e));
const save=()=>c.save(),back=()=>c.restore();
function at(x=0,y=0,rotation=0,scaleX=1,scaleY=scaleX){
 save();c.translate(x,y);c.rotate(rotation);c.scale(scaleX,scaleY);
}
const alpha=value=>c.globalAlpha*=clamp(value);
const add=()=>c.globalCompositeOperation='lighter';
function fill(color,path){
 if(!color)return;
 c.fillStyle=color;
 if(path)c.fill(path);else c.fill();
}
function stroke(color,width=1,path){
 if(!color)return;
 c.lineWidth=width;c.strokeStyle=color;
 if(path)c.stroke(path);else c.stroke();
}
const rect=(x,y,w,h,color)=>{c.fillStyle=color;c.fillRect(x,y,w,h);};
function oval(x,y,a,b,f,l,w=1,r=0){c.beginPath();c.ellipse(x,y,abs(a),abs(b),r,0,T);fill(f);stroke(l,w)}
const dot=(x,y,a,f,l,w)=>oval(x,y,a,a,f,l,w)
function line(v,l,w=1,f,z=false){c.beginPath();c.moveTo(v[0],v[1]);for(let i=2;i<v.length;i+=2)c.lineTo(v[i],v[i+1]);if(z)c.closePath();fill(f);stroke(l,w)}
const poly=(a,f,l,w)=>line(a,l,w,f,true),paths=new Map()
function path(d,f,l,w){if(!paths.has(d))paths.set(d,new Path2D(d));let p=paths.get(d);fill(f,p);stroke(l,w,p)}
function grad(g,arr){arr.forEach((v,i)=>Array.isArray(v)?g.addColorStop(...v):g.addColorStop(i/(arr.length-1),v));return g}
const lin=(x,y,a,b,...v)=>grad(c.createLinearGradient(x,y,a,b),v),rad=(x,y,r,...v)=>grad(c.createRadialGradient(x,y,0,x,y,r),v)
function glow(x,y,r,f,op=1){save();alpha(op);rect(x-r,y-r,2*r,2*r,rad(x,y,r,f,f.slice(0,7)+'00'));back()}
function star(x,y,r,f='#fff5bd',a=0,w=.19){at(x,y,a);poly([0,-r,r*w,-r*w,r*.79,0,r*w,r*w,0,r,-r*w,r*w,-r*.79,0,-r*w,-r*w],f);back()}
const accent=()=>paint.accent,edge=()=>paint.bg;
function round(x,y,w,h,r,f,l,b=1){c.beginPath();c.roundRect(x,y,w,h,r);fill(f);stroke(l,b)}
function ring(x,y,r,f,w,op=1,sy=1){save();alpha(op);oval(x,y,r,r*sy,null,f,w);back()}
function flare(x,y,r,f,op=1){save();alpha(op);glow(x,y,r,f,.4);star(x,y,r*.54,ivory);back()}
const D=144,radToken=D/2
function token(x=X,y=Y,a=0,w=1,h=w,opacity=1,tint=null){
 if(w<.002||h<.002||opacity<.002)return
 at(x,y,a,w,h);alpha(opacity)
 c.drawImage(tokenArt,-tokenArtSize/2,-tokenArtSize/2,tokenArtSize,tokenArtSize)
 if(tint){dot(0,0,radToken,tint)}
 back()
}
function shadow(x,y,w=1,opacity=1){save();alpha(opacity);oval(x,y+9,radToken*w,radToken*w*.76,'#10141636');back()}
function anchor(x=X,y=Y,p=1,color=accent()){save();alpha(p);c.setLineDash([5,6]);ring(x,y,radToken+5,color,1.7);back()}
function selection(p=1){if(p>0)ring(X,Y,radToken+5,accent(),2,p)}
function followRing(x,y,a,w,h,p=1){at(x,y,a,w,h);ring(0,0,radToken+5,accent(),2,p);back()}
function speedLines(x,y,a,count,length,spread,f,p){
 at(x,y,a);alpha(p)
 for(let i=0;i<count;i++){
 let n=hash(i+33),z=(hash(i+22)-.5)*spread,xx=-length*(.3+.5*n)-24*hash(i+105)
 line([xx,z,xx+length*(.32+.34*n),z],f,1.5+3*n)
 }
 back()
}
function shockwave(t,x,y,r,speed,d,f,w=4,sy=1){
 let p=u(t,0,d);if(t<=0||p>=1)return
 ring(x,y,r+out(p)*speed,f,w*(1-p)+.35,(1-p)**1.55,sy)
}
function particles(t,x,y,n,distance,life,colors,gravity=0,mode=0,offset=0,spread=T){
 if(t<=0||t>life*1.35)return
 for(let i=0;i<n;i++){
 let p=t/(life*(.63+.59*hash(i+67)));if(p>=1)continue
 let a=offset+(i/n)*spread+hash(i+88)*.21,d=(1-(1-p)**2)*distance*(.45+.7*hash(i+15)),k=(2+5*hash(i+101))*(1-p*.65)
 at(x+cos(a)*d,y+sin(a)*d+gravity*t*t,a+mode*i+t*(hash(i+52)-.5)*5);alpha((1-p)**.85)
 if(mode===1)rect(-k,-k*.4,2*k,k*.8,colors[i%colors.length])
 else if(mode===2)star(0,0,k*1.9,colors[i%colors.length])
 else line([-k*2,0,k,0],colors[i%colors.length],max(1.3,k*.6))
 back()
 }
}
let ivory='#f0eee9',orange='#f6a14e',cyan='#6fdbff',lime='#a5c9a0'
const bell=(t,x,d)=>exp(-(((t-x)/d)**2))
function flight(t){
 const b=t-2.31
 let anticipation=fade(t,.08,.41,.42,.55),thump=bell(t,.53,.06)
 if(t<.55){
   followRing(X-9*anticipation,Y+5*anticipation,-.18*anticipation,1-.10*anticipation+.12*thump,1+.11*anticipation-.12*thump)
   token(X-9*anticipation,Y+5*anticipation,-.18*anticipation,1-.10*anticipation+.12*thump,1+.11*anticipation-.12*thump)
   let p=fade(t,.2,.53,.55,.61);speedLines(X-88,Y+23,-.27,5,85,81,orange,p)
 }else if(t<2.31){
   anchor(X,Y,.68)
   shadow(X,Y,.9,.42)
   let p=u(t,.55,1.49),q=out(p),v=u(t,1.91,2.31)
   const pos=n=>[X+197*out(n),Y-287*out(n)+67*out(n)**2,1-.982*out(n)]
   if(p<1){
    for(let i=5;i>0;i--){
      let [x,y,k]=pos(max(0,p-i*.025))
      if(p>i*.025)token(x,y,8.5*p-.5*i,k,k,.12*(1-p))
    }
    let [x,y,k]=pos(p)
    if(k>.025){speedLines(x-20,y+20,-.77,7,82*(1-p)+10,100*k,ivory,1-p);token(x,y,p*8.5,k)}
   }
   if(t>1.17&&t<1.91){
     let p=fade(t,1.24,1.42,1.53,1.88)
     flare(X+197,Y-220,55*p+.1,orange,p);star(X+197,Y-220,24*p,ivory,PI/4)
     particles(t-1.42,X+197,Y-220,12,65,.4,[ivory,orange],15,2)
   }
   if(v>0){let sc=.035+.965*v**2,y=57+(Y-57)*v**2.5
     save();alpha(v*.8);poly([X-44*sc,y,X-4,38,X+3,38,X+44*sc,y],lin(0,38,0,y,orange+'00',orange+'10',ivory+'aa'));back()
     token(X,y,4.7*(1-v),sc,sc*(1+.13*v))
   }
 }else{
   let bounce=b<.43?sin(b*PI/.43)*64:b<.69?sin((b-.43)*PI/.26)*18:0
   let squ=.28*exp(-22*b)+.16*exp(-abs(b-.43)*42)+.07*exp(-abs(b-.69)*48)
   selection(s(t,2.86,3.28));shadow(X,Y,1,1-bounce/90)
   token(X,Y-bounce+48*squ,.18*sin(15*b)*exp(-4*b),1+squ,1-squ)
   particles(b,X,Y+50,30,140,.62,[ivory,'#a9adb3',orange],300,1,PI,PI)
   shockwave(b,X,Y+40,44,126,.44,ivory,4,.53)
   for(let i=0;i<3;i++){let p=fade(b,.06,.22,.69,.97),a=6*b+i*T/3;star(X+92*cos(a),Y-bounce-76+14*sin(a),12*p,orange,a*.25)}
 }
 if(t>=.51&&t<.77){
   let p=fade(t,.51,.55,.57,.77)
   at(X-33,Y+25,-.61);alpha(p)
   poly([-161,-22,-9,-8,39,0,-12,8,-161,22],lin(-161,0,39,0,orange+'00',orange+'a0',ivory))
   back()
 }
 if(t>=.53){
   shockwave(t-.53,X-37,Y+34,8,121,.38,orange,5)
   particles(t-.53,X-37,Y+34,31,190,.48,[orange,ivory,'#ffcb86'],88,0,-1.7,2.8)
   let k=fade(t,.53,.555,.555,.64);if(k>0)flare(X-37,Y+34,107*k+.1,orange,k)
 }
}
const discoDark=['#ed73b7','#6fdbff','#bda6d7','#f6a14e','#a5c9a0','#718eff'],discoLight=['#b64485','#268bac','#8264a3','#b76a20','#56804d','#4c62b4']
function discoBall(x,y,t,k){
 if(k<=0)return
 at(x,y,0,k)
 dot(0,0,32,'#222529','#e1e4e6',1.5)
 c.save();c.clip()
 for(let j=-4;j<4;j++)for(let i=-5;i<5;i++){
 let xx=(i+((t*3)%1))*9,yy=j*9
 let p=(hash((i+15)*37+j+50+floor(t*3))+.35*sin(t*5+i+j))
 rect(xx,yy,8.2,8.2,p>.7?'#f0eee9':p>.4?'#a9adb3':p>.18?'#747c7c':'#41454a')
 }
 back();ring(0,0,32,'#f0eee9',1.4,.84);flare(-18,-16,26,'#d7e8ff',.6+.4*sin(5*t));back()
}
function disco(t){
 const discoColors=paint.scheme==='light'?discoLight:discoDark
 let k=fade(t,.06,.32,4.05,4.48),beat=(t-.32)*2,idx=floor(beat),ph=beat-idx,hit=exp(-ph*9)*k,high=sin(PI*ph)**1.4*k,side=sin(beat*PI)*k
 if(beat<0){hit=0;high=0;side=0}
 save();alpha(k)
 at(X,Y+11,0,.8+.2*k)
 for(let j=0;j<5;j++)for(let i=0;i<5;i++){
   let x=(i-2.5)*50,y=(j-2.5)*50,h=hash(i+j*5+17*idx),f=discoColors[floor(h*6)]
   round(x+1.5,y+1.5,47,47,3,f+'29',paint.bg+'a0',1)
   let a=(.35+.55*h)*(1-.19*ph)
   save();alpha(a);round(x+3,y+3,44,44,2,f);back();if(h>.77){save();alpha(.65*(1-ph));round(x+3,y+3,44,44,2,null,f,1.8);back()}
 }
 back()
 for(let i=0;i<4;i++){let a=t*1.35+i*T/4,xx=X+cos(a)*160,yy=Y+sin(a)*152;poly([X-8,157,X+8,157,xx+31,yy,xx-31,yy],lin(X,157,xx,yy,discoColors[i]+'78',discoColors[i]+'05'));oval(xx,yy,28,12,discoColors[i]+'45',null,0,a)}
 discoBall(X,156-85*(1-k),t,k)
 back()
 let twist=s(t,2.33,2.82)*T,flip=abs(cos(twist)),x=X+38*side,y=Y-34*high+11*hit
 shadow(X+side*25,Y,1,.65-high*.35)
 token(x,y,.23*side-.09*sin(2*beat*PI)*k,max(.035,flip)*(1+.12*hit-.035*high),1-.13*hit+.055*high)
 if(k>.01){ring(x,y,radToken+4,discoColors[(max(0,idx))%6],2,k*.74);for(let i=0;i<3;i++){let a=i*T/3+beat*PI;flare(x+80*cos(a),y+80*sin(a),25,discoColors[(i+max(idx,0))%6],k*(.4+.6*high))}}
 for(let i of [0,2,4,7])particles(t-.32-i*.5,X,Y,24,164,.75,discoColors,42,1)
 selection(1-k)
}
function ghost(t,x,y,vis){
 save();alpha(vis)
 glow(x,y,106,cyan,.14)
 token(x,y,.08*sin(t*6),.82,.82,.68,cyan+'44')
 ring(x,y,61,cyan,2,.75)
 oval(x,y-77,24,6,null,'#ffcb86',2.5)
 star(x+27,y-80,8,ivory,.25)
 back()
}
function death(t){
 let dr=fade(t,.04,.4,.52,.94),collapse=s(t,.52,1.04),flat=collapse*(1-s(t,2.95,3.25)),a=-.28*dr+1.58*flat+.08*sin(t*28)*dr
 let x=X-20*dr+35*sin(collapse*PI),reb=fade(t,3.07,3.31,3.31,3.7)
 let y=Y-12*dr+29*flat-61*reb
 followRing(x,y,a,1-.62*flat+.08*reb,1+.04*flat-.07*reb,1-flat);anchor(X,Y,.62*flat)
 shadow(x,Y+22*flat,1,.65)
 token(x,y,a,1-.62*flat+.08*reb,1+.04*flat-.07*reb,1,flat>.01?'#151c255e':null)
 particles(t-1.02,X,Y+60,22,121,.4,[ivory,'#747c7c'],330,1,PI,PI)
 shockwave(t-1.02,X,Y+54,29,100,.42,ivory,3,.43)
 if(t>1.03&&t<3.19){
 let p=u(t,1.04,2.77),drop=s(t,2.78,3.11),f=fade(t,1.06,1.38,3.02,3.17),gx=X+sin(5.2*t)*16*(1-drop),gy=Y-194*out(p)*(1-drop)
 save();alpha(f*.55);c.beginPath();c.moveTo(X,Y-7);c.bezierCurveTo(X+41*sin(t*5),Y-49,gx-30,gy+81,gx,gy+45);stroke(cyan,1.8);back()
 ghost(t,gx,gy,f)
 for(let i=0;i<12;i++){
 let q=(hash(i)+t*.65)%1;save();alpha(f*sin(q*PI));dot(X+sin(q*12+i)*(34+hash(i+28)*48),Y-194*q,1.3+hash(i+5)*1.8,cyan);back()
 }
 }
 shockwave(t-3.1,X,Y,30,134,.61,cyan,5)
 particles(t-3.1,X,Y,26,142,.59,[cyan,ivory,lime],30,2)
}
function pixelBurst(t,end=false){
 if(t<=0||t>.62)return
 for(let i=0;i<42;i++){
 let p=u(t,0,.4+.18*hash(i));if(p===1)continue
 let x=X+(hash(i+41)-.5)*(144+p*210),y=Y+(hash(i+85)-.5)*(144+p*90),f=[cyan,'#ef82a1','#718eff',ivory][i%4]
 save();alpha((1-p)**1.3);rect(x,y,3+19*hash(i+5),3+6*hash(i+26),end?lime:f);back()
 }
}
function glitch(t){
 let tick=floor(t*23),pulse=fade(t,.16,.27,.54,.73)+fade(t,2.4,2.51,2.6,2.83),z=fade(t,.43,.65,2.36,2.68),k=fade(t,.51,.65,2.47,2.66)
 selection(1-k)
 save();alpha(1-k)
 if(pulse>0){
 for(let i=0;i<16;i++){
 let p=hash(tick*32+i),w=24*p*pulse*(i%2?-1:1)
 c.drawImage(tokenArt,0,i*tokenArt.height/16,tokenArt.width,tokenArt.height/16,X-tokenArtSize/2+w,Y-tokenArtSize/2+i*tokenArtSize/16,tokenArtSize,tokenArtSize/16)
 if(p>.61){alpha(1);save();alpha(.65*pulse);rect(X-72+w,Y-76+i*9.5,144,5,i%2?'#ff648a':'#6fdbff');back()}
 }
 }else{
 let b=t-2.66,squ=b>0?sin(16*b)*exp(-6*b)*.23:0
 token(X,Y-27*squ,0,1-squ,1+squ)
 }
 back()
 pixelBurst(t-.35);pixelBurst(t-2.47,true)
 if(z>0){
 at(X+(hash(tick)-.5)*16*pulse,Y,.006*(hash(tick)-.5)*pulse,.8+.2*z,max(.012,z));alpha(z)
 glow(0,0,164,'#4869ff',.34)
 round(-114,-77,228,154,7,'#17191b')
 round(-111,-74,222,148,5,'#214fce','#86b6ff',1.1)
 // A failed display and silent graphical boot sequence, without glyphs.
 for(let i=0;i<5;i++)round(-91,-50+i*15,[103,164,137,68,124][i],4,1.5,'#c7e9ff'+(i%2?'92':'ba'))
 let p=out(u(t,.86,2.1))
 round(-91,37,182,14,2,'#192e8f','#87a8ff',1)
 for(let i=0;i<18;i++)if(i<18*p)round(-87+i*9.75,40,7,8,1,'#e6eef1')
 for(let j=-68;j<76;j+=4)rect(-110,j,220,.7,'#090d431d')
 if(pulse>.45||t>1.85&&t<2.18)for(let i=0;i<4;i++){let h=hash(tick*8+i);rect(-116+h*155,-65+hash(tick+i)*130,88*h,3+8*hash(i),i%2?'#ff6bad94':'#6fdbff94')}
 back()
 }
 shockwave(t-2.67,X,Y,radToken+4,60,.46,lime,4)
}

const handEdge=()=>paint.scheme==='light'?'#3b4348':'#17191b',crease='#91979b',ice='#ffffff'
function silk(x,y,a,b){return lin(x,y,a,b,'#9aa3aa','#cbd1d6','#f0eee9','#f6f7f5')}
function cuff(){
 path('M-34 -11 Q-41 4 -39 21 Q-10 33 38 23 Q42 13 34 -11Z',paint.panel,handEdge(),3)
 path('M-38 -18 Q-8 -3 38 -17 L40 -2 Q0 12 -41 -4Z',paint.accent,handEdge(),3)
 path('M-35 16 Q0 25 34 17',null,paint.border,1.8)
}
function palm(){
 // Fingers overlap in perspective from little finger to index.
 path('M17 -55 Q-3 -74 -33 -100 C-49 -113 -62 -99 -52 -85 L-12 -37Z',silk(-41,-64,-13,-98),handEdge(),3)
 path('M-3 -54 Q-29 -76 -60 -102 C-77 -115 -91 -100 -78 -84 Q-52 -54 -29 -33Z',silk(-77,-66,-47,-102),handEdge(),3)
 path('M-4 -46 Q-41 -64 -83 -91 C-104 -105 -115 -85 -98 -71 Q-59 -35 -27 -22Z',silk(-81,-44,-56,-85),handEdge(),3)
 path('M30 -6 Q52 -28 47 -52 C44 -74 40 -92 24 -96 C13 -99 7 -90 10 -77 L13 -62 Q-6 -68 -25 -60 L-47 -50 Q-65 -47 -94 -65 C-114 -78 -126 -59 -110 -45 Q-89 -25 -59 -11 L-29 1Z',silk(-10,-5,-20,-67),handEdge(),3.4)
 path('M13 -62 Q-1 -51 1 -29 Q-6 -49 13 -62 M-25 -60 Q-40 -47 -38 -28 Q-45 -44 -25 -60 M-50 -50 Q-66 -49 -79 -56 Q-62 -44 -50 -50',crease)
 path('M-80 -43 Q-75 -43 -72 -48 M16 -72 Q19 -70 25 -73 M-54 -69 Q-54 -64 -59 -62 M-41 -83 Q-40 -80 -45 -77',null,crease,1.8)
 path('M15 -79 Q12 -98 28 -90 Q18 -90 15 -79 M-100 -59 Q-112 -63 -111 -54 Q-114 -67 -100 -59 M-15 -54 Q-32 -44 -31 -35 Q-35 -49 -15 -54',ice)
 cuff()
}
function finger(len,open,off){
 at(0,0,off*(1-open),1,max(.02,open))
 path('M-12 9 L-13 -65 C-13 -84 12 -85 13 -67 L12 8',silk(17,-46,-15,-50),handEdge(),2.8)
 path('M-11 -46 Q-6 -42 4 -46 M10 -25 Q4 -23 0 -25',null,crease,1.8)
 path('M-9 -52 Q-11 -78 3 -73 Q-6 -71 -6 -54Z',ice)
 back()
}
function wagHand(o){
 let f=[0,s(o,.02,.69),s(o,.13,.86),s(o,.31,1)]
 path('M-33 -5 Q-55 -41 -49 -81 Q-40 -95 36 -82 Q59 -77 47 -44 Q43 -23 31 -7Z',silk(8,3,-17,-95),handEdge(),3.3)
 for(let i=3;i>=0;i--){
  let k=i?f[i]:1
  at(-36+i*24,-78+[0,-3,1,7][i],[-.045,.025,.113,.21][i]*k, i===3?.85:1,[1,1.12,.99,.75][i])
  if(k>.02)finger(78,k,-.16)
  back()
 }
 path('M-47 -78 Q-26 -80 45 -68 Q51 -46 29 -15 Q-8 -2 -34 -13 Q-47 -40 -47 -78',lin(0,-78,-15,-5,'#e1e4e600','#e1e4e6','#a9adb3'))
 path('M-49 -80 Q-50 -43 -33 -14',null,handEdge(),3)
 path('M-38 -64 Q-10 -52 28 -58 M-13 -29 Q-11 -46 17 -49',null,'#b57649',2)
 for(let i=3;i>0;i--){
  let k=f[i];if(k>.97)continue
  at(-36+i*24,-79+[0,-5,2,10][i]-k*12,.08+k*.1,i===3?.87:1,(1-k)*[0,1,.95,.8][i])
  path('M-13 3 C-12 -17 13 -15 14 2 L13 27 Q10 43 -4 39 Q-14 37 -13 26Z',lin(0,-11,0,39,'#f6f7f5','#e1e4e6','#a9adb3','#e1e4e6'),handEdge(),2.7)
  path('M-9 12 Q0 16 8 12 M-3 32 Q2 34 8 30',null,crease,1.8)
  back()
 }
 at(-33-3*o,-30-3*o,-1.163*o,1+.11*o,1+.16*o)
 path('M-3 12 Q-35 3 -35 -21 Q-36 -28 -30 -39 Q-20 -55 10 -54 Q25 -53 24 -41 Q24 -30 5 -28 L0 -24 Q13 -18 13 -6',lin(14,-3,-26,-51,o>.55?'#e1e4e6':'#a9adb3','#cbd1d6','#f0eee9','#f6f7f5'),handEdge(),3)
 path('M-26 -36 Q-15 -51 10 -49 Q4 -47 -26 -36',ice)
 path('M-9 -25 Q-3 -29 2 -26 M3 -49 Q-2 -46 1 -40',null,crease,1.9)
 back();cuff()
}
function hand(x,y,r,z,p,o=0){
 if(z<=.002)return
 at(x,y,r,z);if(p)palm();else wagHand(o);back()
}
function rays(t,x,y,a,k){
 if(t<=0||t>=1.55)return
 let q=fade(t,0,.105,1.15,1.48),j=1+.22*bell(t,.11,.08)
 at(x,y,a,k*q*j)
 poly([-4,0,-12,-29,-3,-28,-14,-56,10,-61,7,-34,18,-36,3,0],orange,edge(),2.5)
 line([-8,-53,4,-56],ivory,2);back()
}
function what(t){
 let wind=fade(t,.12,.32,.32,.46),jerk=s(t,.31,.47),tilt=s(t,.62,1.03),hit=bell(t,.43,.075),ex=bell(t,1.07,.116),end=s(t,2.1,2.58),hold=1-end,shake=sin(55*t)*bell(t,.55,.13),late=bell(t,2.59,.094)
 let x=X+hold*(-7*wind+10*jerk+14*tilt+4*hit+3*shake+8*ex-6*s(t,1.27,1.66))-3*late
 let y=Y+hold*(10*wind-17*jerk-8*hit+9*tilt-10*ex+4*s(t,1.4,1.74))+4*late
 let a=hold*(.08*wind-.114*jerk-.283*tilt-.092*ex+.04*shake+.041*s(t,1.22,1.7))+.04*late
 let sc=1+hold*(-.09*wind+.065*jerk+.13*tilt+.068*ex-.056*s(t,1.3,1.9))-.025*late
 let power=fade(t,.7,1.07,1.6,2.43)
 followRing(x,y,a,sc*(1+.068*wind-.05*hit),sc*(1-.056*wind+.064*hit),1-.4*hold*tilt)
 if(power>0){
 at(x,y,.04);alpha(power)
 for(let i=0;i<12;i++){
 let n=hash(i+23);at(0,0,T*i/12+.08*n)
 let d=99+18*n+18*(1-power)
 line([0,d,0,d+12+18*n],orange,2*n+1);back()
 }back()
 }
 particles(t-.39,284,285,8,66,.32,[orange,ivory],20)
 particles(t-.94,421,309,17,108,.5,[orange,ivory],60)
 shockwave(t-.94,x,y,72,48,.43,orange,3)
 token(x,y,a,sc*(1+.068*wind-.05*hit),sc*(1-.056*wind+.064*hit))
 for(let i=0;i<3;i++)rays(t-[.82,.91,1][i],x+[-82,-63,-29][i],y+[-45,-73,-93][i]+sin(7*t+i)*2,[-1.28,-.73,-.17][i],[.55,.91,.62][i])
 let k=fade(t,.77,1.05,2.01,2.4)
 hand(x-76-5*ex,Y+103-k*59-14*ex+6*bell(t,1.3,.14)+3*sin(t*9),.43-.33*k+.1*ex,k*(.69+.07*ex),true)
}
function arcTrail(t,dir,x,y){
 if(t<=0||t>.26)return
 let p=t/.26
 at(x,y,0,dir,1);alpha(sin(p*PI)**.68)
 path('M25 -86 Q-21 -121 -75 -83 Q-29 -123 14 -101Z',orange+'cc')
 path('M12 -113 Q-18 -126 -52 -103 Q-26 -124 12 -113',ivory+'cc')
 back()
}
function wag(t){
 let show=fade(t,.12,.385,2.62,3.05),pre=bell(t,.365,.096),lean=fade(t,.35,.98,2.52,3.05),last=s(t,2.05,2.34),wave=(s(t,.79,1.02)-s(t,1.03,1.28)+s(t,1.305,1.54)-s(t,1.56,1.82)),turn=s(t,.46,1.26),op=s(t,2.03,2.27)
 let x=X-20*show-9*lean+3*wave+5*pre+7*show*last,y=Y-8*show-9*lean-4*wave+5*show*last+4*bell(t,3.02,.08)
 let a=-.105*show+.355*lean+.05*wave-.137*op*show
 let sc=1+.07*lean+.025*wave+.02*pre
 followRing(x,y,a,sc*(1-.05*show+.06*turn*show),sc,1-show*.35)
 token(x,y,a,sc*(1-.05*show+.06*turn*show),sc)
 let f=bell(t,.69,.095)
 if(f>.02)flare(x+54,y-54,29,orange,f)
 let hx=x+105+8*wave+17*last,hy=y+75-11*pre-4*wave+4*turn+32*(1-show)-14*last
 let r=.23-.66*wave+.048*pre+.07*bell(t,1.82,.06)-.134*op+.29*(1-show)
 for(let i=0;i<4;i++)arcTrail(t-[.8,1.06,1.318,1.58][i],i%2?-1:1,hx-7,hy-13)
 let z=show*(.7+.05*pre+.04*wave+.05*bell(t,2.26,.1))
 hand(hx,hy,r,z,false,op)
 let px=hx+z*(-39*cos(r)+156*sin(r)),py=hy+z*(-39*sin(r)-156*cos(r))
 if(z>.01)flare(px,py,25,orange,bell(t,.38,.07))
 particles(t-2.207,hx-13,hy-72,8,62,.42,[ivory,orange],35,2,PI,PI)
}

const animations=[flight,disco,death,glitch,what,wag];
const poses=[.74,2.1,2.15,1.63,1.18,1.58];
const crops=[[164,125,420,306],[130,95,380,404],[167,51,306,390],[174,237,292,206],[125,190,360,278],[179,218,350,240]];
const graphite={scheme:'dark',bg:'#17191b',panel:'#222529',border:'#41454a',accent:'#f6a14e',map:'#343a3b'};

function drawAnimation(context,index,time,image,imageSize,palette){
 c=context;tokenArt=image;tokenArtSize=imageSize;paint=palette;
 [ivory,orange,cyan,lime]=paint.scheme==='light'?lightEffects:darkEffects;
 c.lineJoin=c.lineCap='round';
 try{animations[index](time);}
 finally{c=tokenArt=paint=null;}
}
const darkEffects=['#f0eee9','#f6a14e','#6fdbff','#a5c9a0'];
const lightEffects=['#40494f','#a95f19','#247b9b','#3b7150'];

// The token renderer normally supplies cached artwork. Use a single canvas if
// all entries in its cache are pinned and this sprite could not be cached.
let scratch;
export function drawAnimatedReaction(ctx,reaction,x,y,diameter,spec,image){
 if(!image){
  scratch??=new OffscreenCanvas(1,1);
  if(scratch.width!==spec.w||scratch.height!==spec.h){scratch.width=spec.w;scratch.height=spec.h;}
  const sprite=scratch.getContext('2d');
  sprite.clearRect(0,0,spec.w,spec.h);spec.paint(sprite);image=scratch;
 }
 const scale=diameter/D;
 ctx.save();
 try{
  ctx.translate(x-X*scale,y-Y*scale);
  ctx.scale(scale,scale);
  drawAnimation(ctx,reaction.id-1,reaction.elapsed/1000,image,D*spec.w/spec.d,themePaint);
 }finally{ctx.restore();}
}
export function paintReactionPreviews(buttons){
 const sprite=new OffscreenCanvas(268,268),context=sprite.getContext('2d');
 context.save();context.beginPath();context.arc(134,134,128,0,T);context.clip();
 context.fillStyle='#557181';context.fillRect(6,6,256,256);
 for(const [color,points] of [
  ['#86a3b4',[0,0,280,0,0,280]],
  ['#657e8d',[280,0,360,0,360,360,215,360,0,145,0,54]],
  ['#a2b9c3',[0,240,240,0,316,0,0,316]],
  ['#435e70',[0,320,320,0,360,0,360,53,53,360,0,360]]
 ]){
  context.beginPath();
  context.moveTo(6+points[0]*256/360,6+points[1]*256/360);
  for(let i=2;i<points.length;i+=2)context.lineTo(6+points[i]*256/360,6+points[i+1]*256/360);
  context.closePath();context.fillStyle=color;context.fill();
 }
 context.restore();context.beginPath();context.arc(134,134,128,0,T);
 context.strokeStyle='#f0eee9';context.lineWidth=1.5;context.stroke();
 buttons.forEach((button,index)=>{
  const card=document.createElement('canvas');
  card.width=280;card.height=140;card.setAttribute('aria-hidden','true');
  const g=card.getContext('2d');
  const [x,y,w,h]=crops[index],scale=min(280/w,140/h);
  g.fillStyle=graphite.map;g.fillRect(0,0,280,140);
  g.translate((280-w*scale)/2-x*scale,(140-h*scale)/2-y*scale);g.scale(scale,scale);
  g.beginPath();g.rect(x,y,w,h);g.clip();
  g.strokeStyle='#747c7c47';g.lineWidth=1;g.beginPath();
  for(let n=40;n<640;n+=112){g.moveTo(n,0);g.lineTo(n,640);}
  for(let n=60;n<640;n+=112){g.moveTo(0,n);g.lineTo(640,n);}
  g.stroke();
  drawAnimation(g,index,poses[index],sprite,D*268/256,graphite);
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
   reaction.elapsed=max(0,now-reaction.start);
  }
  return this.active.size?this.active:null;
 }
 clear(){this.active.clear();}
}
