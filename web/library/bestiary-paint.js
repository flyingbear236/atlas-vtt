import {NPCBrush} from '../map/npc-brush.js';
import {ib,btn,icon,esc,clamp} from './bestiary-layout.js';
import {shares} from './bestiary-generation.js';

export class PaintArea {
 constructor(editor,event){
  this.editor=editor;this.o=editor.o;this.api=editor.api;
  this.floor=this.o.floor();this.scene=this.o.context();this.max=editor.limit;
  this.area=new NPCBrush();this.version=0;
  this.radius=clamp(Math.round(this.o.diameter()*this.o.scale()*1.5),48,240);
  editor.show(editor.header(editor.name)+'<div class="bc-scroll"><h2 aria-live="polite"></h2><div class="bc-plan"></div>'+
   '<p class="muted">Закрасьте свободные участки на карте. ПКМ стирает. Shift и перетаскивание двигают карту.</p>'+
   btn('leave',icon('edit')+' Изменить состав','quiet')+'</div>');
  this.tools=document.createElement('div');this.tools.className='bc-paint row';
  this.tools.innerHTML=ib('back','back','К составу')+ib('pen','brush','Рисовать','','active')+ib('rub','eraser','Стереть')+
   '<input type="range" min="8" max="300" aria-label="Радиус кисти" value="'+this.radius+'">'+ib('clear','reset','Очистить область')+btn('place','Разместить','primary');
  editor.p.layer.append(this.tools);
  this.tools.querySelector('input').oninput=e=>{this.radius=+e.target.value;this.o.repaint();};
  this.tools.onclick=e=>{
   const a=e.target.closest('button')?.dataset.act;if(!a||editor.saving)return;
   if(a==='back')return editor.back();
   if(a==='place')return this.commit();
   if(a==='clear'){
    this.area=new NPCBrush();this.version++;this.update(0);this.o.repaint();return;
   }
   this.erase=a==='rub';
   for(const b of this.tools.querySelectorAll('[data-act=pen],[data-act=rub]'))b.classList.toggle('active',(b.dataset.act==='rub')===this.erase);
  };
  this.position=new ResizeObserver(()=>this.align());this.position.observe(this.o.canvas);this.align();
  this.update(0);
  if(event){this.cursor=this.o.point(event);this.stroke(this.cursor,this.cursor,false);}
 }
 align(){
  const r=this.o.canvas.getBoundingClientRect();
  this.tools.style.left=(r.left+r.width/2)+'px';this.tools.style.top=r.top+12+'px';
  this.tools.style.maxWidth=Math.max(250,r.width-12)+'px';
  this.editor.p.mount.closest('#sceneDock')?.classList.toggle('bc-placing',innerWidth<=570);
 }
 get active(){return this.editor.active&&this.editor.paint===this&&this.o.context()===this.scene&&this.o.floor()===this.floor;}
 get button(){return this.tools.querySelector('[data-act=place]');}
 update(n){
  this.button.disabled=!n;
  if(n===this.count)return;
  this.count=n;
  const text=n+(this.max?' из '+this.max:n===512?' · предел операции':'');
  this.button.textContent='Разместить '+text;
  const editor=this.editor;
  editor.root.querySelector('h2').textContent='Персонажи · '+text;
  const values=editor.entries.map(e=>e[editor.recipe.mode]);
  const counts=shares(values,n,false);
  editor.root.querySelector('.bc-plan').innerHTML=editor.entries.map((e,i)=>'<div class="row"><span class="spacer">'+esc(editor.label(e))+'</span><b>'+counts[i]+'</b></div>').join('');
 }
 down(e){
  if(!this.active)return false;
  if(this.editor.saving)return true;
  if(e.button!==0&&e.button!==2)return false;
  this.cursor=this.o.point(e);
  this.gesture={id:e.pointerId,erase:this.erase||e.button===2};
  this.stroke(this.cursor,this.cursor,this.gesture.erase);return true;
 }
 move(e){
  if(!this.active||this.editor.saving)return;
  const p=this.o.point(e);
  if(this.gesture?.id===e.pointerId)this.stroke(this.cursor,p,this.gesture.erase);
  this.cursor=p;this.o.repaint();
 }
 stroke(a,b,erase){
  this.area.stroke(a,b,this.radius/this.o.scale(),erase);
  this.version++;this.button.disabled=true;this.o.repaint();
  if(!this.timer&&!this.busy)this.timer=setTimeout(()=>this.probe(),140);
 }
 up(e){
  if(this.gesture?.id!==e.pointerId)return false;
  this.gesture=null;
  if(!this.busy&&this.timer)this.probe();
  return true;
 }
 async probe(){
  clearTimeout(this.timer);this.timer=null;
  if(!this.active||this.busy)return;
  const area=this.area.record();
  if(!area)return this.update(0);
  this.busy=true;
  const version=this.version;
  try{
   const sim=this.editor.recipe.simulation;
   const {found}=await this.api.query({op:'capacity',amount:this.max},{...this.o.location(),npcSpawn:{...area,enable:sim.enabled||!!sim.groups?.length}});
   if(!this.active)return;
   if(this.area.bounds)this.update(found);
   if(version===this.version)this.measured=area;
   else this.button.disabled=true;
  }catch(e){if(this.active){this.update(0);this.editor.error(e);}}
  finally{
   this.busy=false;
   if(this.active&&version!==this.version)this.timer=setTimeout(()=>this.probe(),this.gesture?140:0);
  }
 }
 async commit(){
  if(!this.active||this.button.disabled||this.editor.saving||!this.count||!this.measured)return;
  const ed=this.editor;
  ed.saving=true;this.tools.inert=true;
  let id;
  try{
   const draft=await this.api.query({op:'brushPreview',...ed.intent,amount:this.count,limit:1});
   id=draft.previewId;
   if(!this.active)return;
   const result=await ed.submit('npcSpawn',{npcSpawn:{...this.measured,previewId:id},token:{color:this.o.color()}});
   id=null;
   if(!this.active)return;
   ed.close();ed.p.revealAfterRefresh('scene','',result.placed.map(v=>'t:'+v.tokenId));
   this.o.toast('Размещено · '+result.placed.length);
  }catch(e){ed.error(e);if(this.active)this.probe();}
  finally{this.api.cancel(id);ed.saving=false;this.tools.inert=false;}
 }
 draw(ctx){
  if(!this.active)return;
  const b=this.area.bounds;
  ctx.save();
  if(b){ctx.globalAlpha=.46;ctx.drawImage(this.area.canvas,b.left,b.top,b.right-b.left,b.bottom-b.top);}
  if(this.cursor){
   ctx.globalAlpha=1;ctx.lineWidth=2/this.o.scale();ctx.strokeStyle=this.erase||this.gesture?.erase?'#ffa298':'#edb676';
   ctx.beginPath();ctx.arc(this.cursor.x,this.cursor.y,this.radius/this.o.scale(),0,Math.PI*2);ctx.stroke();
  }
  ctx.restore();
 }
 close(){
  this.position.disconnect();this.tools.remove();clearTimeout(this.timer);
  this.editor.p.mount.closest('#sceneDock')?.classList.remove('bc-placing');
  this.o.repaint();
 }
}
