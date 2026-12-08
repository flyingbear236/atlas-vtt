function node(tag,text=''){
 const n=document.createElement(tag);
 if(text)n.textContent=text;
 return n;
}

export function visionContains(vision,floor,x,y){
 if(!vision||vision.mode==='full')return true;
 if(vision.floorId!==floor)return false;
 for(const polygon of vision.masks||[]){
  if(!polygon?.length)continue;
  let inside=false;
  for(let i=0,j=polygon.length-1;i<polygon.length;j=i++){
   const a=polygon[j],b=polygon[i];
   if((a.y>y)!==(b.y>y)&&x<(b.x-a.x)*(y-a.y)/(b.y-a.y)+a.x)inside=!inside;
  }
  if(inside)return true;
 }
 return false;
}

export function lookAngle(center,point){
 return (Math.atan2(point.y-center.y,point.x-center.x)*180/Math.PI+360)%360;
}

export function lookHandle(token,scale,angle=token.lookAngle||0){
 const distance=token.size/2+11/scale,radians=angle*Math.PI/180;
 return {x:token.x+Math.cos(radians)*distance,y:token.y+Math.sin(radians)*distance,r:7/scale};
}

export function hitLookHandle(handle,point){
 return Math.hypot(handle.x-point.x,handle.y-point.y)<=handle.r;
}

export function drawLookHandle(ctx,token,scale,angle){
 const h=lookHandle(token,scale,angle);
 ctx.save();
 ctx.lineWidth=1.5/scale;
 ctx.strokeStyle='#d5ecaa';
 const dx=h.x-token.x,dy=h.y-token.y,d=Math.hypot(dx,dy),fraction=(token.size/2)/d;
 ctx.beginPath();
 ctx.moveTo(token.x+dx*fraction,token.y+dy*fraction);
 ctx.lineTo(h.x,h.y);
 ctx.stroke();
 ctx.beginPath();
 ctx.arc(h.x,h.y,5/scale,0,Math.PI*2);
 ctx.fillStyle='#28382b';
 ctx.fill();
 ctx.stroke();
 ctx.restore();
}

export const MAP_BACKGROUND='#121c1d';

export class VisionMask{
 constructor(mount=null){this.mount=mount;this.canvas=null;}
 draw(ctx,vision,camera,width,height,dpr){
  if(!vision||vision.mode==='full'){
   if(this.canvas){
    if(this.canvas.parentNode)this.canvas.remove();
    this.canvas.width=1;this.canvas.height=1;this.canvas=null;
   }
   this.masks=null;
   this.key=null;
   return;
  }
  if(!this.canvas){
   this.canvas=node('canvas');
   this.canvas.className='vision-occlusion';
   this.canvas.setAttribute('aria-hidden','true');
  }
  const opaque=!!vision.hideOutsideVision;
  const c=this.canvas,w=Math.max(1,Math.round(width*dpr)),h=Math.max(1,Math.round(height*dpr));
  if(c.width!==w)c.width=w;
  if(c.height!==h)c.height=h;
  const key=`${camera.x}/${camera.y}/${camera.scale}/${w}/${h}/${dpr}/${opaque}`;
  if(this.masks!==vision.masks||this.key!==key){
   this.masks=vision.masks;this.key=key;
   const mask=c.getContext('2d');
   mask.setTransform(1,0,0,1,0,0);
   mask.globalCompositeOperation='source-over';
   mask.clearRect(0,0,w,h);
   mask.fillStyle=opaque?MAP_BACKGROUND:'rgba(6,12,16,.91)';
   mask.fillRect(0,0,w,h);
   mask.globalCompositeOperation='destination-out';
   mask.fillStyle='#000';
   const scale=dpr*camera.scale;
   mask.setTransform(scale,0,0,scale,-camera.x*scale,-camera.y*scale);
   for(const polygon of vision.masks||[]){
    if(!polygon||polygon.length<3)continue;
    mask.beginPath();
    mask.moveTo(polygon[0].x,polygon[0].y);
    for(let i=1;i<polygon.length;i++)mask.lineTo(polygon[i].x,polygon[i].y);
    mask.closePath();
    mask.fill();
   }
  }
  if(opaque&&this.mount){
   if(c.parentNode!==this.mount)this.mount.append(c);
   return;
  }
  if(c.parentNode)c.remove();
  ctx.save();
  ctx.setTransform(1,0,0,1,0,0);
  ctx.drawImage(c,0,0);
  ctx.restore();
 }
}

export function updateVisionView(previous,next){
 if(!next?.reuseMasks)return next;
 const updates=Object.entries(next.maskChanges||{});
 const masks=updates.length?[...(previous?.masks||[])]:previous?.masks;
 for(const [index,polygon] of updates)masks[index]=polygon;
 return {...next,masks};
}

export class VisionControls{
 constructor({mount,choose,mode,avatar}){
  this.mount=mount;
  this.choose=choose;
  this.mode=mode;
  this.avatar=avatar;
  this.rows=new Map();
  this.stateKey='';
  this.controls=node('div');
  this.controls.className='vision-modes';
  this.roster=node('div');
  this.roster.className='vision-roster';
  this.message=node('p');
  this.message.className='vision-message';
  this.message.setAttribute('role','status');
  mount.append(this.controls,this.roster,this.message);
 }
 remove(id){
  const row=this.rows.get(id);
  row.abort?.abort();
  if(row.url)URL.revokeObjectURL(row.url);
  row.button.remove();
  this.rows.delete(id);
 }
 clearActorPicker(){
  this.actor?.remove();
  this.search?.remove();
  this.actor=null;
  this.search=null;
  this.updateActorOptions=null;
 }
 refresh(state,gm,selected,floor){
  const view=state?.vision,preview=!!state?.playerPreview,role=gm?'gm':preview?'preview':'player';
  this.mount.hidden=!view;
  if(!view){
   for(const id of this.rows.keys())this.remove(id);
   this.clearActorPicker();
   this.stateKey='';
   return;
  }
  const tokens=gm?[]:Object.values(state.ownedTokens||{});
  const choices=gm?[['full','Вся карта'],['selected','Зрение персонажа'],['none','Без зрения']]:
   preview?[]:[['selected','Мой персонаж'],['union','Общий обзор']];
  const key=role+'/'+view.mode;
  if(this.stateKey!==key){
   this.controls.replaceChildren();
   this.controls.hidden=choices.length===0;
   for(const [id,title] of choices){
    const b=node('button',title);
    b.type='button';
    b.setAttribute('aria-pressed',String(view.mode===id));
    b.onclick=()=>this.mode(id);
    this.controls.append(b);
   }
   this.stateKey=key;
  }
  this.selected=gm?selected:state.activeTokenId;
  this.message.hidden=!view.noObserver;
  this.message.textContent=gm||preview?'Выберите персонажа для просмотра.':'Попросите ГМа назначить вам персонажа.';
  if(gm||preview&&state.previewTokenChoices){
   for(const id of this.rows.keys())this.remove(id);
   const roster=gm?(state.tokenCatalog||state.tokens||{}):state.previewTokenChoices;
   if(!this.actor?.isConnected||this.actorRole!==role){
    this.actor=node('select');
    this.actor.setAttribute('aria-label',preview?'Активный персонаж':'Персонаж для просмотра');
    this.actor.onchange=()=>{
     const id=this.actor.value;
     this.actor.value=this.selected||'';
     this.choose(id,false,gm);
    };
    this.search=node('input');
    this.search.type='search';
    this.search.placeholder='Найти персонажа';
    this.search.setAttribute('aria-label',this.search.placeholder);
    this.search.oninput=()=>this.updateActorOptions();
    this.roster.replaceChildren(this.search,this.actor);
    this.actorRole=role;
    this.optionsKey='';
   }
   this.search.hidden=!gm&&roster.size<=64;
   this.updateActorOptions=()=>{
    const options=[];
    const query=this.search.hidden?'':(this.search.value||'').trim().toLocaleLowerCase();
    const current=gm?roster[this.selected]:roster.get(this.selected);
    if(current)options.push(current);
    const matches=token=>token.id!==this.selected&&(!query||`${token.name||token.id} ${state.floors?.[token.floorId]?.name||''}`.toLocaleLowerCase().includes(query));
    if(gm){
     // The GM catalog is independent of viewport and FOV. Avoid copying it on every vision update.
     for(const id in roster){
      const token=roster[id];
      if(matches(token))options.push(token);
      if(options.length>=64)break;
     }
    }else{
     for(const token of roster.values()){
      if(matches(token))options.push(token);
      if(options.length>=64)break;
     }
    }
    const labels=options.map(t=>{
     const name=t.name||t.id,floorName=state.floors?.[t.floorId]?.name;
     return [t.id,floorName?`${name} · ${floorName}`:name];
    });
    const optionsKey=JSON.stringify(labels);
    if(this.optionsKey!==optionsKey){
     this.actor.replaceChildren();
     this.actor.append(node('option','Выберите персонажа'));
     this.actor.firstChild.value='';
     for(const [id,name] of labels){
      const option=node('option',name);
      option.value=id;
      this.actor.append(option);
     }
     this.optionsKey=optionsKey;
    }
    this.actor.value=this.selected||'';
   };
   this.updateActorOptions();
   return;
  }
  this.clearActorPicker();
  const wanted=new Set(tokens.map(t=>t.id));
  for(const id of this.rows.keys())if(!wanted.has(id))this.remove(id);
  for(const t of tokens){
   let row=this.rows.get(t.id);
   const asset=state.tokenListAvatars?.[t.id]||'';
   if(row&&row.asset!==asset){this.remove(t.id);row=null;}
   if(!row){
    const button=node('button'),name=node('span'),image=node('img'),initial=node('span');
    image.alt='';
    image.hidden=true;
    initial.className='vision-avatar';
    button.type='button';
    button.append(image,initial,name);
    button.onclick=()=>this.choose(t.id,false,false);
    button.ondblclick=()=>this.choose(t.id,true,false);
    row={button,name,image,initial,asset,url:'',abort:new AbortController()};
    this.rows.set(t.id,row);
    this.roster.append(button);
    if(asset){
     const entry=row;
     this.avatar(asset,entry.abort.signal).then(blob=>{
      if(entry.abort.signal.aborted)return;
      entry.url=URL.createObjectURL(blob);
      image.src=entry.url;
      image.hidden=false;
      initial.hidden=true;
     }).catch(()=>{});
    }
   }
   row.name.textContent=t.name;
   row.initial.textContent=t.name?.[0]||'◆';
   row.button.setAttribute('aria-pressed',String(t.id===this.selected));
   row.button.title=state.floors?.[t.floorId]?.name||'';
  }
 }
}
