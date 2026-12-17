// Coordinates use the scene origin and CSS pixels, independent of canvas DPR.
export class CursorCoordinates{
 constructor(canvas,button,label,allowed){
  this.button=button;
  this.label=label;
  this.allowed=allowed;
  this.canvas=canvas;
  this.enabled=false;
  button.onclick=()=>this.toggle(!this.enabled);
  const track=e=>{
   if(!this.enabled||!e.isPrimary)return;
   if(e.type==='pointerenter')this.bounds=null;
   this.clientX=e.clientX;
   this.clientY=e.clientY;
   this.pending=true;
  };
  for(const name of ['pointerenter','pointermove','pointerdown'])canvas.addEventListener(name,track);
  for(const name of ['pointerleave','pointercancel'])canvas.addEventListener(name,e=>{if(e.isPrimary)this.clear();});
  window.addEventListener('blur',()=>this.clear());
 }
 toggle(on){
  this.enabled=on&&this.allowed();
  this.button.classList.toggle('active',this.enabled);
  this.button.setAttribute('aria-pressed',String(this.enabled));
  this.clear();
 }
 clear(){
  this.clientX=null;
  this.bounds=null;
  this.label.hidden=true;
 }
 frame(camera,viewport){
  if(!this.enabled||this.clientX==null)return;
  if(!this.allowed()){this.toggle(false);return;}
  if(this.viewport!==viewport||!this.bounds){
   this.viewport=viewport;
   this.bounds=this.canvas.getBoundingClientRect();
   this.pending=true;
  }
  if(this.pending){
   this.x=this.clientX-this.bounds.left;
   this.y=this.clientY-this.bounds.top;
   this.pending=false;
   if(this.x<0||this.y<0||this.x>=viewport.w||this.y>=viewport.h){this.clear();return;}
   const gap=14,width=154,height=46;
   const left=this.x+gap+width<=viewport.w?this.x+gap:Math.max(0,this.x-gap-width);
   const top=this.y+gap+height<=viewport.h?this.y+gap:Math.max(0,this.y-gap-height);
   this.label.style.transform='translate('+Math.round(left)+'px,'+Math.round(top)+'px)';
  }else if(this.cx===camera.x&&this.cy===camera.y&&this.scale===camera.scale)return;
  this.cx=camera.x;this.cy=camera.y;this.scale=camera.scale;
  const x=this.cx+this.x/this.scale,y=this.cy+this.y/this.scale;
  this.label.textContent='X  '+x.toFixed(3)+'\nY  '+y.toFixed(3);
  this.label.hidden=false;
 }
}
