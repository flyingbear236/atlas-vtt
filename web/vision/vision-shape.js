// Same radial limits as vision_shape.go. All distances in prediction eye
// metadata are world units, already scaled by the server's token radius.
const PI=Math.PI,TAU=2*PI,MAX=2*PI/3,EPS=1e-7;
const PEAK=(()=>{let lo=0,hi=PI/2;for(let i=0;i<36;i++){const m=(lo+hi)/2;if(2*(MAX-m)*Math.cos(m)-Math.sin(m)>0)lo=m;else hi=m;}return (lo+hi)/2;})();
export function visionShape(angle,mode=1,near=0,offset=0){
 const half=angle*PI/360;
 if(angle>=360||mode===6&&offset<=0||mode!==6&&near<=0||(mode===5||mode===7)&&half>=MAX)mode=1;
 let peak=0,width=0;
 const shoulder=u=>near*Math.sqrt(Math.max(0,(MAX-u)/(MAX-half)));
 if(mode===7){
  if(half>=PEAK)mode=5;
  else{peak=PEAK;width=shoulder(peak)*Math.sin(peak);}
 }
 const offsetNumerator=mode===6?offset*Math.sin(half):0;
 const span=mode===3||mode===4||mode===6?TAU:mode===5||mode===7?2*MAX:2*half;
 let outsideConeRadius=Infinity;
 if(mode===3)outsideConeRadius=near;
 if(mode===4){
  // Bound both the shifted circle and the straight sides up to the cone.
  // For a narrow cone the sides can extend well beyond the circle.
  const sideReach=half<PI/2?near/Math.sin(half):0;
  outsideConeRadius=Math.max(near+Math.min(offset,near),sideReach);
 }
 function limit(u,r){
  if(u<=half+1e-10)return r;
  let d=0;
  switch(mode){
   case 3:d=near;break;
   case 4:{const o=Math.min(offset,near);d=o*Math.cos(u)+Math.sqrt(Math.max(0,near*near-o*o*Math.sin(u)**2));if(half<PI/2&&u<PI/2){const l=near/Math.sin(u);if(l*Math.cos(u)>=o)d=Math.max(d,l);}break;}
   case 5:case 7:if(u>=MAX)return 0;d=mode===7&&u<peak?width/Math.sin(u):shoulder(u);break;
   case 6:d=offsetNumerator/Math.sin(u-half);break;
  }
  return Math.min(r,d);
 }
 function events(r){
  if(mode===1)return [];
  const values=[half,half+EPS];
  if(mode===4){values.push(PI/2,Math.atan2(near,Math.min(offset,near)));if(near<r)values.push(Math.asin(near/r));}
  if(mode===5||mode===7){values.push(MAX-PI/360);if(near>r)values.push(MAX-(MAX-half)*(r/near)**2);if(mode===7){values.push(peak);if(width<r)values.push(Math.asin(width/r));}}
  if(mode===6){const q=offsetNumerator/r;if(q<1){const a=Math.asin(q);values.push(half+a,half+PI-a);}}
  return values.filter(u=>u>0&&u<span/2).flatMap(u=>[span/2-u,span/2+u]);
 }
 return {mode,span,limit,events,outsideConeRadius};
}
