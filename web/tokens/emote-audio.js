import {reactionTiming as timing} from './token-emotes.js';

const PI=Math.PI,T=2*PI,{sin,sqrt,min,exp,floor}=Math;
// The optional soundtrack from ATLAS-reactions-graphite, synthesized per reaction.
const rate=44100
export function reactionScore(context,index){
 const startTime=timing[index],endTime=timing[index+1];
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
 // wind-up, impact, dizzy stars
 air(.16,.42,.46,.115,-.26,true)
 tone(.17,.33,.13,209,71,-.25,1,.038,1.3)
 thud(.55);air(.51,.68,.5,.13,.28,true)
 tone(.57,.84,.15,362,1570,.42,0,.048,2.95)
 chime(1.41,1568,.124,.63,.61);chime(1.47,2093,.09,.62,.31)
 tone(1.92,.388,.16,1260,132,0,0,.19,.3);air(1.91,.54,.42,.21,0,true)
 thud(2.31,.96);thud(2.74,.44);thud(3,.23)
 ;[1568,1319,1760].forEach((a,i)=>chime(2.57+i*.17,a,.079,.35,(i-1)*.52))
 // 120 bpm, two bars of syncopated bass and glass keys
 let start=3.72
 let hz=n=>440*2**((n-69)/12)
 air(3.43,.34,.21,.6,0,true)
 for(let i=0;i<8;i++){
 let t=start+.5*i
 play(t,.34,.41,(x,p)=>sin(T*(53*x+2.55*(1-exp(-67*x))))*exp(-12*x))
 air(t,.06,.22,.71)
 if(i%2){
 air(t,.22,.29,.72,-.09);air(t+.019,.13,.27,.54,.21)
 tone(t,.126,.118,222,138)
 }
 for(let j=0;j<4;j++)air(t+.125*j,j===2?.154:.055,j===2?.117:.056,.95,j%2?.46:-.48)
 let base=[38,38,43,43,36,36,33,33][i]
 for(let [dt,n,d] of [[.035,0,.181],[.243,12,.106],[.37,i%2?7:0,.12]]){
 let f=hz(base+n)
 tone(t+dt,d,.215,f*1.01,f,.02,1,.007,1.25)
 }
 let chord=[[57,60,65,76],[59,62,65,76],[55,59,64,74],[55,61,64,72]][floor(i/2)]
 chord.forEach((v,j)=>{
 let f=hz(v),p=(j-1.6)*.35
 tone(t+.18,.187,.055,f,f,p,1,.005,2.1)
 tone(t+.188,.23,.041,f*1.006,f*1.004,-p,0,.017,2.6)
 })
 }
 ;[74,77,81,84,81,79,76,79,83,81,79,76,74,73].forEach((n,i)=>{
 let t=start+[0,.375,.625,.875,1.25,1.5,1.75,2,2.375,2.625,2.875,3.25,3.5,3.75][i],f=hz(n)
 tone(t,.251,.083,f,f,i%2?.25:-.3,1,.008,2.6)
 tone(t+.135,.31,.026,f,f,-.41,3,.003,2.8)
 })
 // fall and choir
 tone(8.13,.37,.11,279,432,-.18,1,.12,1.7)
 tone(8.51,.52,.153,493,67,.12,1,.021,1.87);thud(9.035,.74)
 ;[293.665,440,587.33,698.46,880].forEach((f,i)=>{
 let t=9.14+i*.132
 play(t,10.96-t,.058,(x,p)=>sin(PI*p)**1.4*(sin(T*x*f+.23*sin(23*x))+.31*sin(T*x*f*2.005)),(i-2)*.24)
 chime(t+.04,f*2,.087,.89,(i-2)*.39)
 })
 air(10.73,.45,.32,.11,0,true);tone(10.81,.3,.11,716,158,0,0,.049,.52);thud(11.10,.6)
 ;[587,880,1175].forEach((f,i)=>chime(11.11+i*.068,f,.116,.68,(i-1)*.4))
 // broken digital boot
 for(let j of [12.4,14.61])for(let i=0;i<8;i++){
 let f=[369,84,170,700,110,97,532,83][i]
 tone(j+.035*i,.034,.103,f,f,i%2?.35:-.42,2,.002,.5)
 air(j+.033*i,.05,.1,.76)
 }
 tone(12.76,.36,.13,174,174,-.11,2);tone(12.865,.36,.12,130,130,.11,2)
 ;[13.12,13.43,13.8,14.11,14.27].forEach((t,i)=>tone(t,.074,.059,i<3?880:440,undefined,0,2))
 ;[523.25,659.25,784,1046.5].forEach((f,i)=>chime(14.86+i*.066,f,.1,.48,(i-1.5)*.24))
 function pluck(t,base,v,pan){
  tone(t,.235,.19*v,base,base*.977,pan,1,.004,5)
  tone(t,.084,.085*v,base*2.99,base*2,pan,3,.001,4)
  air(t,.045,.112*v,.6,pan)
 }
 air(timing[4]+.135,.22,.21,.17,-.23,true)
 tone(timing[4]+.17,.18,.114,210,93,-.14,1,.033,1.3)
 thud(timing[4]+.37,.45)
 tone(timing[4]+.372,.204,.128,156,366,.13,1,.004,2)
 tone(timing[4]+.46,.143,.075,265,218,.08,2,.02,3)
 air(timing[4]+.756,.351,.32,.13,-.31,true)
 tone(timing[4]+.814,.286,.149,149,570,-.24,2,.063,1.2)
 ;[.824,.914,1.005].forEach((t,i)=>pluck(timing[4]+t,[415.3,523.25,698.46][i],.73,-.35+i*.19))
 thud(timing[4]+1.026,.52);chime(timing[4]+1.058,1046.5,.09,.46,.13)
 tone(timing[4]+1.13,.418,.098,349,295,0,1,.06,3.8)
 air(timing[4]+2.093,.393,.193,.094,.1,true)
 pluck(timing[4]+2.48,146.83,.56,.05)
 let h=timing[5]
 air(h+.12,.302,.285,.136,.3,true)
 pluck(h+.32,293.66,.86,.29);chime(h+.36,1174.66,.071,.42,.33)
 chime(h+.622,1760,.046,.38,-.1)
 ;[.815,1.056,1.321,1.582].forEach((t,i)=>{
  let p=i%2?.38:-.09
  air(h+t,.211,.245,.21,p,true)
  let f=[369.99,293.66,349.23,246.94][i]
  tone(h+t+.003,.19,.075,f*1.1,f*.75,p,1,.069,1.7)
  pluck(h+t+.166,f,.74,p)
 })
 air(h+2.015,.255,.24,.135,.34,true)
 thud(h+2.19,.25);pluck(h+2.198,185,.88,.12)
 ;[554.37,830.61,1108.73].forEach((f,i)=>chime(h+2.192+i*.041,f,.07,.513,.18+i*.068))
 for(let i=0;i<A.length;i++)A[i]=.88*Math.tanh(1.41*A[i])
 const audio=context.createBuffer(2,A.length/2,rate)
 for(let channel=0;channel<2;channel++){
  const samples=audio.getChannelData(channel)
  for(let i=0;i<samples.length;i++)samples[i]=A[i*2+channel]
 }
 return audio
}
