// The editing canvas stays local. Only the cropped binary mask is sent.
const size=128;
function canvas(width,height=width){
 const c=document.createElement('canvas');c.width=width;c.height=height;return c;
}
export function unpackMask(data){
 const c=canvas(size),ctx=c.getContext('2d'),im=ctx.createImageData(size,size),bits=atob(data);
 for(let i=0;i<size*size;i++)if(bits.charCodeAt(i>>3)&(1<<(i&7)))im.data.set([237,169,94,255],i*4);
 ctx.putImageData(im,0,0);return c;
}
export function packMask(rgba){
 const bits=new Uint8Array(size*size/8);
 let any=false;
 for(let i=0;i<size*size;i++)if(rgba[4*i+3]>=128){bits[i>>3]|=1<<(i&7);any=true;}
 return any?btoa(String.fromCharCode(...bits)):null;
}
export class NPCBrush{
 constructor(zone){
  this.canvas=canvas(1024);
  if(zone?.bounds){
   const b=zone.bounds;this.bounds={...b};
   const ctx=this.canvas.getContext('2d');
   if(zone.mask)ctx.drawImage(unpackMask(zone.mask),0,0,1024,1024);
   else{ctx.fillStyle='#eda95e';ctx.fillRect(0,0,1024,1024);}
  }
 }
 stroke(a,b,r,erase){
  if(erase&&!this.bounds)return;
  // Expand in world space with slack, so panning/zooming never offsets previous strokes.
  let box=this.bounds;
  const left=Math.min(a.x,b.x)-r,right=Math.max(a.x,b.x)+r,top=Math.min(a.y,b.y)-r,bottom=Math.max(a.y,b.y)+r;
  if(!erase&&(!box||left<box.left||top<box.top||right>box.right||bottom>box.bottom)){
   const pad=Math.max(2*r,box?(box.right-box.left)/4:0);
   const next={left:Math.min(left-pad,box?.left??Infinity),right:Math.max(right+pad,box?.right??-Infinity),
    top:Math.min(top-pad,box?.top??Infinity),bottom:Math.max(bottom+pad,box?.bottom??-Infinity)};
   const c=canvas(1024),sx=1024/(next.right-next.left),sy=1024/(next.bottom-next.top);
   if(box)c.getContext('2d').drawImage(this.canvas,(box.left-next.left)*sx,(box.top-next.top)*sy,(box.right-box.left)*sx,(box.bottom-box.top)*sy);
   this.canvas=c;this.bounds=box=next;
  }
  const ctx=this.canvas.getContext('2d');
  ctx.save();ctx.scale(1024/(box.right-box.left),1024/(box.bottom-box.top));ctx.translate(-box.left,-box.top);
  ctx.globalCompositeOperation=erase?'destination-out':'source-over';
  ctx.lineWidth=2*r;ctx.lineCap='round';ctx.strokeStyle=ctx.fillStyle='#eda95e';
  if(a.x===b.x&&a.y===b.y){ctx.beginPath();ctx.arc(a.x,a.y,r,0,Math.PI*2);ctx.fill();}
  else{ctx.beginPath();ctx.moveTo(a.x,a.y);ctx.lineTo(b.x,b.y);ctx.stroke();}
  ctx.restore();
 }
 record(){
  const b=this.bounds;if(!b)return;
  const data=this.canvas.getContext('2d').getImageData(0,0,1024,1024).data;
  let l=1024,t=1024,r=0,d=0;
  for(let i=0;i<1024*1024;i++)if(data[4*i+3]>=128){
   const x=i%1024,y=i>>10;l=Math.min(l,x);r=Math.max(r,x+1);t=Math.min(t,y);d=Math.max(d,y+1);
  }
  if(!r)return;
  const ctx=canvas(size).getContext('2d');
  ctx.imageSmoothingQuality='high';ctx.drawImage(this.canvas,l,t,r-l,d-t,0,0,size,size);
  const mask=packMask(ctx.getImageData(0,0,size,size).data);if(!mask)return;
  const x=i=>b.left+(b.right-b.left)*i/1024,y=i=>b.top+(b.bottom-b.top)*i/1024;
  return {bounds:{left:x(l),top:y(t),right:x(r),bottom:y(d)},mask};
 }
}
