import {reactionDuration} from './token-emotes.js';

const PI=Math.PI,T=2*PI,{sin,sqrt,min,exp,floor}=Math;
// Optional sound effects follow the motion of the six emotes.
const rate=44100
export function reactionScore(context,index){
 const startTime=0,endTime=reactionDuration(index+1)/1000;
 const A=new Float32Array(Math.ceil(rate*(endTime-startTime))*2)
 let seed=5117
 const noise=()=>((seed=Math.imul(seed,1664525)+1013904223>>>0)/2147483648-1)
 function play(t,d,v,f,pan=0){
  if(t>=endTime||t+d<=startTime)return;
  let n=floor((t-startTime)*rate)*2,pl=sqrt(1-pan),pr=sqrt(1+pan)
  for(let i=0;i<d*rate&&n<A.length-1;i++,n+=2){
    let x=i/rate,k=f(x,x/d)*v*min(1,x*850)*min(1,(d-x)*95)
    if(n>=0){A[n]+=k*pl;A[n+1]+=k*pr}
  }
 }
 function tone(t,d,v,a,b=a,pan=0,type=0,atk=.003,dec=3){
 let ph=0
 play(t,d,v,(x,p)=>{
 ph+=T/rate*(a+(b-a)*p)
 let k=sin(ph)
 if(type===1)k=(k+.53*sin(ph*2)+.32*sin(ph*3)*exp(-23*x)+.13*sin(ph*4))*.76
 if(type===2)k=(k+.36*sin(ph*3)+.23*sin(ph*5)+.12*sin(ph*7))*.83
 if(type===3)k+=.29*sin(2.013*ph)*exp(-5*x)+.22*sin(4.09*ph)*exp(-9*x)
 return k*exp(-dec*p)*min(1,x/atk)
 },pan)
 }
 function air(t,d,v,filter=.23,pan=0,up=false){
 let z=0,z2=0
 play(t,d,v,(x,p)=>{
 z+=(noise()-z)*filter;z2+=(z-z2)*filter*.28
 return (z-z2)*(up?sin(PI*p)**2:exp(-6*p))
 },pan)
 }
 function thud(t,v=1){
 play(t,.43,.48*v,(x,p)=>sin(T*(49*x+3.1*(1-exp(-58*x))))*exp(-12*x))
 tone(t,.2,v*.21,133,47);air(t,.13,v*.49,.6);air(t,.48,.48*v,.106)
 }
 function chime(t,f,v,d=.64,pan=0){
 tone(t,d,v,f,f*1.001,pan,3,.004,4)
 tone(t+.093,d,.19*v,f,f,-pan,3,.012,4)
 }
 switch(index){
  case 0: // Sparkles at the peaks of the jumps.
   for(const t of [.37,.96,1.42]){air(t-.12,.2,.17,.48,0,true);chime(t,1568,.075,.38)}
   break
  case 1: // Startle and shiver.
   air(.09,.43,.48,.34,0,true);tone(.22,.42,.12,380,1420,0,1,.05,1.9)
   for(let i=0;i<5;i++)air(.66+.075*i,.095,.15,.22)
   break
  case 2:
   air(.1,.24,.46,.36,0,true);thud(.34,.72);air(.35,.22,.33,.7)
   break
  case 3: // Short chuckles.
   for(const t of [.34,.77,1.21]){
    air(t,.21,.23,.22);tone(t,.19,.12,285,121,0,1,.028,2.4)
   }
   break
  case 4:
   air(.18,.37,.31,.14,0,true);thud(.55,.75)
   tone(.61,.86,.075,319,1210,0,0,.19,2);air(1.59,.32,.28,.21,0,true)
   break
  case 5:
   air(.16,.42,.42,.12,0,true);tone(.24,.43,.10,235,84,0,2,.07,2)
   air(.82,.34,.29,.2,0,true)
   break
 }
 for(let i=0;i<A.length;i++)A[i]=.88*Math.tanh(1.41*A[i])
 const audio=context.createBuffer(2,A.length/2,rate)
 for(let channel=0;channel<2;channel++){
  const samples=audio.getChannelData(channel)
  for(let i=0;i<samples.length;i++)samples[i]=A[i*2+channel]
 }
 return audio
}
