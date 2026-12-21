import {diag,failureMetadata} from '../diagnostics/diagnostic-journal.js';
const clamp=(v,min,max)=>Math.max(min,Math.min(max,v));
const finite=(v,fallback)=>typeof v==='number'&&Number.isFinite(v)?v:fallback;
export function normalizeArtworkPlacement(value,mode='header'){
 return {x:clamp(finite(value?.x,mode==='header'?.67:.5),-128,128),y:clamp(finite(value?.y,.5),-128,128),zoom:clamp(finite(value?.zoom,1),.2,12),opacity:clamp(finite(value?.opacity,mode==='header'?.88:.48),.1,1)};
}
export function artworkGeometry(frame,image,placement,mode){
 const {width:w,height:h}=frame,{width:iw,height:ih}=image;if(!(w>0&&h>0&&iw>0&&ih>0))return null;
 const p=normalizeArtworkPlacement(placement,mode);
 // The header starts width-fitted (up to 6x contain for extreme panoramas).
 const base=mode==='header'?Math.min(w/iw,h/ih*6):Math.min(w/iw,h/ih);
 const width=iw*base*p.zoom,height=ih*base*p.zoom;
 const vx=Math.min(w*.16,width*.4,36),vy=Math.min(h*.16,height*.4,36);
 const cx=clamp(p.x*w,vx-width/2,w-vx+width/2),cy=clamp(p.y*h,vy-height/2,h-vy+height/2);
 return {width,height,left:cx-width/2,top:cy-height/2,x:cx/w,y:cy/h,zoom:p.zoom,opacity:p.opacity,feather:Math.min(32,width*.24,height*.24)};
}
export function zoomArtwork(frame,image,placement,mode,factor,anchor){
 const old=artworkGeometry(frame,image,placement,mode);if(!old)return normalizeArtworkPlacement(placement,mode);
 const zoom=clamp(old.zoom*factor,.2,12),ratio=zoom/old.zoom;
 const x=(anchor.x+(old.x*frame.width-anchor.x)*ratio)/frame.width;
 const y=(anchor.y+(old.y*frame.height-anchor.y)*ratio)/frame.height;
 const next=artworkGeometry(frame,image,{...placement,x,y,zoom},mode);
 return {x:next.x,y:next.y,zoom,opacity:old.opacity};
}
export function artworkPreferences(value){
 return {headerHeight:clamp(finite(value?.headerHeight,164),112,320),header:normalizeArtworkPlacement(value?.header)};
}
const node=(tag,cls,text)=>{const el=document.createElement(tag);if(cls)el.className=cls;if(text!==undefined)el.textContent=text;return el;};
const button=(text,handler,cls='subtle')=>{const el=node('button',cls,text);el.type='button';el.onclick=handler;return el;};
const read=(key,fallback)=>{try{return JSON.parse(localStorage.getItem(key))??fallback;}catch{return fallback;}};
const write=(key,value)=>{try{localStorage.setItem(key,JSON.stringify(value));return true;}catch{return false;}};
function makeLayer(){const layer=node('div','character-artwork-layer'),img=node('img','character-artwork-image');img.alt='';img.draggable=false;layer.append(img);layer.setAttribute('aria-hidden','true');return {layer,img};}
const frameSize=layer=>({width:layer.clientWidth,height:layer.clientHeight});
const imageSize=img=>({width:img.naturalWidth,height:img.naturalHeight});
function geometryFor(layer,img,placement,mode){return artworkGeometry(frameSize(layer),imageSize(img),placement,mode);}
function paint(layer,img,placement,mode){const g=geometryFor(layer,img,placement,mode);if(!g)return;Object.assign(img.style,{width:`${g.width}px`,height:`${g.height}px`,left:`${g.left}px`,top:`${g.top}px`,opacity:g.opacity});img.style.setProperty('--art-feather',`${g.feather}px`);}
// Each layer owns at most one URL. Previews can borrow an already loaded sheet URL.
class ArtworkImage {
 constructor(img,load,ready){Object.assign(this,{img,load,ready});this.id='';this.url='';}
 clear(){this.controller?.abort();this.controller=null;if(this.url)URL.revokeObjectURL(this.url);this.url='';this.id='';this.img.removeAttribute('src');this.img.hidden=true;}
 async set(id,scope,onError,existingURL){
  if(this.id===id&&this.scope===scope)return;
  this.clear();this.scope=scope;this.id=id;if(!id)return;
  const controller=this.controller=new AbortController();
  try{
   if(!existingURL){
    const blob=await this.load(id,controller.signal);
    if(controller.signal.aborted)return;
    this.url=URL.createObjectURL(blob);
   }
   this.img.src=existingURL||this.url;await this.img.decode();
   if(controller.signal.aborted)return;
   this.img.hidden=false;this.ready();
  }catch(e){
   if(!controller.signal.aborted){
    diag('warn','character.artwork_failed',{asset:id,...failureMetadata(e)});
    this.clear();this.id=id;this.scope=scope;onError?.(e);
   }
  }finally{if(this.controller===controller)this.controller=null;}
 }
}
// Avatar framing is baked into the uploaded avatar so the token and sheet agree.
export function avatarGeometry(frame,image,p){
 const {width:w,height:h}=frame,{width:iw,height:ih}=image;
 if(!(w>0&&h>0&&iw>0&&ih>0))return null;
 const zoom=clamp(p.zoom,1,4),scale=Math.max(w/iw,h/ih)*zoom;
 const width=iw*scale,height=ih*scale;
 const left=clamp(p.x*w-width/2,w-width,0),top=clamp(p.y*h-height/2,h-height,0);
 return {width,height,left,top,x:(left+width/2)/w,y:(top+height/2)/h,zoom,opacity:1};
}
async function cropAvatar(img,p){
 const canvas=node('canvas');
 canvas.width=canvas.height=Math.min(1024,Math.min(img.naturalWidth,img.naturalHeight));
 const g=avatarGeometry(canvas,imageSize(img),p);
 const ctx=canvas.getContext('2d');
 ctx.imageSmoothingQuality='high';
 ctx.drawImage(img,g.left,g.top,g.width,g.height);
 const blob=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'));
 if(!blob)throw Error('Не удалось сохранить кадр');
 return new File([blob],'avatar.png',{type:blob.type});
}
const glyphs={
 close:'M6 6l12 12M18 6 6 18',image:'M4 4h16v16H4zM4 16l5-5 4 4 3-3 4 4M14.5 8a1.5 1.5 0 1 0 3 0 1.5 1.5 0 1 0-3 0',
 upload:'M12 16V3m-5 5 5-5 5 5M4 14v6h16v-6',folder:'M3 19V5h7l2 3h9v11z',trash:'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7',
 pencil:'m4 16 12-12 4 4-12 12H4zM14 6l4 4'
};
function icon(name){
 const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');
 const path=document.createElementNS(svg.namespaceURI,'path');path.setAttribute('d',glyphs[name]);svg.append(path);return svg;
}
function dropTarget(el,accept){
 el.ondragover=e=>{
  if(!e.dataTransfer.types.includes('Files'))return;
  e.preventDefault();e.stopPropagation();el.classList.add('dragover');
 };
 el.ondragleave=e=>{if(!el.contains(e.relatedTarget))el.classList.remove('dragover');};
 el.ondrop=e=>{
  el.classList.remove('dragover');
  if(!e.dataTransfer.files.length)return;
  e.preventDefault();e.stopPropagation();accept(e.dataTransfer.files[0]);
 };
}
function range(label,min,max){
 const field=node('label','art-field'),line=node('span','',label),output=node('output'),input=node('input');
 input.type='range';input.min=min;input.max=max;input.step=1;input.setAttribute('aria-label',label);
 line.append(output);field.append(line,input);
 return {field,input,update(value,disabled){output.textContent=Math.round(value*100)+'%';input.value=Math.round(value*100);input.disabled=disabled;}};
}
function previewZone(avatar,source,placement){
 const hit=button('',null,avatar?'art-portrait':'art-background');
 hit.dataset.zone=avatar?'avatar':'art';
 const {layer,img}=makeLayer();
 const hint=node('span',avatar?'avatar-hover':'art-label'),label=node('span');
 hint.append(icon(avatar?'upload':'image'),label);
 const placeholder=node('span','','◇');
 hit.append(layer);if(avatar)hit.append(placeholder);hit.append(hint);
 const zone={avatar,source,p:placement,hit,layer,img};
 zone.geometry=next=>avatar?avatarGeometry(frameSize(layer),imageSize(img),next):geometryFor(layer,img,next,'header');
 zone.draw=active=>{
  hit.setAttribute('aria-pressed',String(zone===active));
  hit.classList.toggle('empty',!zone.source);
  placeholder.hidden=!!zone.source;
  label.textContent=(zone.source?'Изменить ':'Загрузить ')+(avatar?'аватар':'артворк');
  hit.setAttribute('aria-label',label.textContent);
  zone.paint();
 };
 zone.paint=()=>{
  if(!zone.source||img.hidden)return;
  if(!avatar){paint(layer,img,zone.p,'header');return;}
  const g=zone.geometry(zone.p);if(!g)return;
  Object.assign(img.style,{width:g.width+'px',height:g.height+'px',left:g.left+'px',top:g.top+'px'});
 };
 return zone;
}
function previewIdentity(identity,avatar){
 const row=node('div','art-identity'),text=node('div','art-caption');
 text.append(node('strong','',identity.name),node('span','',identity.description));row.append(avatar,text);return row;
}

export class CharacterArtwork {
 constructor(options){
  Object.assign(this,options);
  const {head,avatar,load}=this;
  this.prefs=artworkPreferences();this.snapshot=null;this.scope='';this.asset='';
  const {layer,img}=makeLayer();this.layer=layer;this.img=img;
  this.media=new ArtworkImage(img,load,()=>this.resize());
  this.trigger=button('',()=>this.open('art'),'art-hit');this.trigger.hidden=true;
  this.artLabel=node('span','art-label');this.trigger.append(this.artLabel);
  head.prepend(layer,this.trigger);layer.hidden=true;
  this.avatarLabel=node('span','avatar-hover');avatar.append(this.avatarLabel);
  avatar.onclick=()=>this.open('avatar');
  dropTarget(avatar,file=>this.open('avatar',file));
  dropTarget(this.trigger,file=>this.open('art',file));
  this.observer=new ResizeObserver(()=>this.resize());this.observer.observe(layer);
  const handle=this.handle=node('div','character-artwork-resize');handle.tabIndex=0;
  handle.setAttribute('role','separator');handle.setAttribute('aria-orientation','horizontal');handle.setAttribute('aria-label','Высота шапки');
  handle.setAttribute('aria-valuemin','112');handle.setAttribute('aria-valuemax','320');
  handle.title='Потяните для изменения высоты шапки';head.after(handle);handle.hidden=true;
  let drag=null;
  const setHeight=(height,persist=false)=>{
   if(!this.snapshot)return;
   this.prefs.headerHeight=clamp(height,112,320);this.render();
   if(persist)this.storePreferences(this.scope,this.snapshot.characterId,this.prefs);
  };
  handle.onpointerdown=e=>{if(e.button!==0||handle.hidden)return;drag={id:e.pointerId,y:e.clientY,height:head.offsetHeight,character:this.snapshot?.characterId};handle.setPointerCapture(e.pointerId);e.preventDefault();};
  handle.onpointermove=e=>{if(drag?.id===e.pointerId&&drag.character===this.snapshot?.characterId)setHeight(drag.height+e.clientY-drag.y);};
  handle.onlostpointercapture=e=>{if(drag?.id!==e.pointerId)return;if(drag.character===this.snapshot?.characterId)setHeight(this.prefs.headerHeight,true);drag=null;};
  handle.onkeydown=e=>{if(!['ArrowUp','ArrowDown'].includes(e.key))return;e.preventDefault();setHeight(this.prefs.headerHeight+(e.key==='ArrowDown'?12:-12),true);};
  const dialog=this.dialog=node('dialog','character-artwork-dialog');document.body.append(dialog);
  dialog.setAttribute('aria-labelledby','artEditorTitle');
  dialog.oncancel=e=>{e.preventDefault();this.close();};
  dialog.onclick=e=>{if(e.target===dialog)this.close();};
 }
 storageKey(scope){return `atlas-character-artwork-v1/${scope}`;}
 loadPreferences(scope,id){const entries=read(this.storageKey(scope),[]);return artworkPreferences(Array.isArray(entries)?entries.find(e=>e?.id===id)?.prefs:null);}
 storePreferences(scope,id,prefs){const entries=read(this.storageKey(scope),[]);return write(this.storageKey(scope),[{id,prefs},...(Array.isArray(entries)?entries.filter(e=>e?.id!==id):[])].slice(0,128));}
 sync(snapshot,editable){
  const scope=this.context(),id=snapshot?.characterId||'';
  if(!id||!scope){this.reset();return;}
  const changed=this.scope!==scope||this.snapshot?.characterId!==id;
  if(changed){this.close(true);this.scope=scope;this.prefs=this.loadPreferences(scope,id);}
  const asset=snapshot.portraitAssetId||'';
  this.snapshot=snapshot;
  if(changed||this.asset!==asset){
   this.asset=asset;this.media.set(asset,scope,e=>this.toast(e.message));
   this.render();
  }
  this.trigger.hidden=!editable;this.handle.hidden=!editable||!asset;
  const label=asset?'Изменить артворк':'Загрузить артворк';
  if(this.trigger.getAttribute('aria-label')!==label){
   this.trigger.setAttribute('aria-label',label);this.trigger.classList.toggle('empty',!asset);
   this.artLabel.replaceChildren(icon(asset?'pencil':'image'),label);
  }
 }
 syncAvatar(editable,has){
  this.avatar.disabled=!editable;
  const text=editable?(has?'Изменить аватар':'Загрузить аватар'):'Аватар персонажа';
  if(this.avatar.getAttribute('aria-label')===text)return;
  this.avatar.setAttribute('aria-label',text);this.avatarLabel.replaceChildren(icon('upload'),text);
 }
 reset(){
  this.close(true);this.snapshot=null;this.scope='';this.asset='';this.media.clear();
  this.layer.hidden=this.handle.hidden=this.trigger.hidden=true;this.avatar.disabled=true;
 }
 resize(){if(!this.layer.hidden)paint(this.layer,this.img,this.prefs.header,'header');}
 render(){
  this.head.style.setProperty('--character-header-height',this.prefs.headerHeight+'px');
  this.handle.setAttribute('aria-valuenow',String(Math.round(this.prefs.headerHeight)));
  this.layer.hidden=!this.asset;this.handle.hidden=this.trigger.hidden||!this.asset;
  this.resize();
 }
 close(force=false){
  const d=this.draft;if(!d)return;
  if(!force){
   if(d.busy||d.zones.some(z=>z.loading)){d.closing=true;return;}
   if(d.error&&!confirm('Изменения не сохранены. Закрыть окно?'))return;
   if(!d.error&&d.zones.some(z=>z.dirty)){d.closing=true;d.flush();return;}
  }
  clearTimeout(d.timer);d.controller.abort();if(d.picking)this.cancelPick();d.observer.disconnect();
  for(const z of d.zones)z.preview.clear();
  this.draft=null;this.dialog.close();this.dialog.replaceChildren();
 }
 open(target='art',file){
  const trigger=target==='avatar'?this.avatar:this.trigger;
  if(!this.snapshot||trigger.hidden||trigger.disabled||this.draft)return;
  const {dialog,snapshot,scope}=this,identity=this.identity(),id=snapshot.characterId;
  const initial=avatar=>avatar?{x:.5,y:.5,zoom:1,opacity:1}:normalizeArtworkPlacement();
  const art=previewZone(false,this.asset,{...this.prefs.header});
  const avatar=previewZone(true,identity.source,initial(true));
  art.hit.disabled=this.trigger.hidden;avatar.hit.disabled=this.avatar.disabled;
  let active=target==='avatar'?avatar:art;
  const d=this.draft={controller:new AbortController(),zones:[art,avatar],busy:false};
  const signal=d.controller.signal;
  const panel=node('div','art-editor'),top=node('div','art-editor-head');
  const title=node('h1','','Артворк персонажа');title.id='artEditorTitle';
  const close=button('',()=>this.close(),'art-close');close.setAttribute('aria-label','Закрыть');close.append(icon('close'));
  top.append(title,close,node('p','','Загрузите картинку, связанную с вашим персонажем: она отобразится в листе персонажа, а другие увидят её, зажав клавишу Alt.'));
  const wrap=node('div','art-preview-wrap'),frame=node('div','character-artwork-preview-frame');
  frame.append(art.hit,previewIdentity(identity,avatar.hit));
  const tools=node('div','art-tools'),help=node('p','art-help'),editing=node('span','art-target');
  editing.setAttribute('aria-live','polite');
  const fileInput=node('input');fileInput.type='file';fileInput.hidden=true;fileInput.accept='image/png,image/jpeg,image/webp';
  const upload=button('',()=>fileInput.click()),library=button('Из медиатеки',async()=>{
   if(d.busy||d.picking)return;
   d.picking=true;clearTimeout(d.timer);
   const zone=active;
   try{
    const asset=await this.pick(id,zone.avatar);
    if(!signal.aborted&&asset&&asset!==zone.source)await change(zone,asset);
   }catch(e){if(!signal.aborted)report(e.message,true);}
   finally{d.picking=false;schedule();}
  },'art-library');
  const remove=button('Убрать',()=>change(active,''),'art-remove');
  const uploadLabel=node('span');upload.append(icon('upload'),uploadLabel);library.prepend(icon('folder'));remove.prepend(icon('trash'));
  tools.append(editing,upload,library,remove,fileInput);
  const fields=node('div','art-fields'),zoom=range('Масштаб',20,1200),brightness=range('Яркость',10,100);
  fields.append(zoom.field,brightness.field);
  const footer=node('div','art-footer'),status=node('span');status.setAttribute('role','status');
  const done=button('Готово',()=>this.close(),'primary');
  footer.append(status,done);wrap.append(frame,tools,help);panel.append(top,wrap,fields,footer);dialog.append(panel);
  const syncFields=()=>{
   const {source,img,p}=active,locked=!source||img.hidden||d.busy;
   zoom.update(p.zoom,locked);brightness.update(art.p.opacity,locked);
  };
  const draw=()=>{
   if(this.head.clientWidth)frame.style.aspectRatio=this.head.clientWidth+'/'+this.head.clientHeight;
   for(const zone of d.zones)zone.draw(active);
   const {source,avatar}=active;
   editing.textContent=avatar?'Редактируется: аватар':'Редактируется: артворк';
   zoom.input.min=avatar?100:20;zoom.input.max=avatar?400:1200;
   brightness.field.hidden=avatar;syncFields();
   upload.disabled=library.disabled=remove.disabled=done.disabled=d.busy;
   remove.hidden=!source;
   uploadLabel.textContent=source?'Заменить':'Загрузить';
   help.textContent=source?'Перетащите изображение, чтобы выбрать кадр. Колесо мыши меняет масштаб.':'Нажмите на свободную область превью или перетащите сюда изображение.';
  };
  const report=(message,error=false)=>{status.textContent=message;status.classList.toggle('art-error',error);};
  const failed=e=>{if(this.draft===d){report(e.message,true);d.closing=false;d.error=true;}};
  d.observer=new ResizeObserver(draw);d.observer.observe(frame);d.observer.observe(this.head);
  const schedule=()=>{
   clearTimeout(d.timer);
   if(art.dirty&&!signal.aborted&&!d.busy&&!d.picking&&!d.error&&!d.zones.some(z=>z.loading))d.timer=setTimeout(d.flush,650);
  };
  const load=(zone,existingURL)=>zone.preview.set(zone.source,scope,e=>{
   if(zone.changed)failed(e);else report(e.message,true);
  },existingURL);
  const change=async(zone,value)=>{
   if(d.busy||signal.aborted||zone.hit.disabled)return;
   clearTimeout(d.timer);report('');d.error=false;
   zone.source=value;zone.p=initial(zone.avatar);zone.changed=true;zone.cropped=false;zone.dirty=false;
   const loading=zone.loading=load(zone);draw();await loading;
   if(signal.aborted||zone.loading!==loading)return;
   zone.loading=null;
   if(value&&zone.img.hidden)return;
   zone.dirty=true;schedule();
   if(d.closing)this.close();
  };
  const accept=(zone,f)=>{
   if(!f)return;
   if(f.size>10*1024*1024||!['image/png','image/jpeg','image/webp'].includes(f.type)){
    report('Выберите PNG, JPEG или WebP до 10 МиБ',true);return;
   }
   change(zone,f);
  };
  fileInput.onchange=()=>{accept(active,fileInput.files[0]);fileInput.value='';};
  d.flush=async()=>{
   if(signal.aborted||d.busy)return;
   clearTimeout(d.timer);d.busy=true;report('Сохранение…');draw();
   try{
    if(art.dirty){
     if(art.changed){
      const asset=art.source instanceof Blob?await this.upload(id,art.source,signal):art.source;
      if(signal.aborted)return;
      const result=await this.save(id,asset,this.snapshot.instance?.portraitText||'',signal);
      if(signal.aborted)return;
      this.asset=art.source=result.assetId||'';art.changed=false;
      this.media.set(this.asset,scope,e=>this.toast(e.message));
     }
     const prefs={...this.prefs,header:{...art.p}};
     if(!this.storePreferences(scope,id,prefs))throw Error('Браузер не сохранил настройки оформления');
     this.prefs=prefs;this.render();art.dirty=false;
    }
    // Keep the original avatar available for reframing until the dialog closes.
    if(d.closing&&avatar.dirty){
     const next=avatar.cropped?await cropAvatar(avatar.img,avatar.p):avatar.source;
     if(!signal.aborted)await identity.setAvatar(next);
     avatar.dirty=false;
    }
    report('');
   }catch(e){failed(e);}
   finally{if(!signal.aborted){d.busy=false;draw();if(d.closing)this.close();}}
  };
  const update=next=>{
   const g=active.geometry(next);if(!g)return;
   active.p={...next,x:g.x,y:g.y,zoom:g.zoom};active.cropped=true;active.dirty=true;
   active.paint();syncFields();if(active===art)schedule();
  };
  const zoomAt=(value,x=.5,y=.5)=>{
   if(zoom.input.disabled)return;
   const {p,layer,img}=active,g=active.geometry(p);if(!g)return;
   if(active===art){
    const size=frameSize(layer);
    update(zoomArtwork(size,imageSize(img),p,'header',value/g.zoom,{x:x*size.width,y:y*size.height}));
    return;
   }
   const z=clamp(value,1,4);
   update({...p,zoom:z,x:x+(g.x-x)*z/g.zoom,y:y+(g.y-y)*z/g.zoom});
  };
  zoom.input.oninput=()=>zoomAt(Number(zoom.input.value)/100);
  brightness.input.oninput=()=>{if(active===art)update({...art.p,opacity:Number(brightness.input.value)/100});};
  let drag;
  const select=zone=>{
   if(zone.hit.disabled||d.busy)return false;
   if(active!==zone){active=zone;drag=null;draw();}
   return true;
  };
  for(const zone of d.zones){
   const {hit,layer,img}=zone;
   zone.preview=new ArtworkImage(img,(src,signal)=>src instanceof Blob?src:zone.avatar?this.loadAvatar(src,signal):this.load(src,signal),draw);
   dropTarget(hit,f=>{if(select(zone))accept(zone,f);});
   hit.onclick=()=>{if(select(zone)&&!zone.source)fileInput.click();};
   hit.onwheel=e=>{
    if(active!==zone||zoom.input.disabled)return;
    e.preventDefault();const r=layer.getBoundingClientRect();
    zoomAt(zone.p.zoom*(e.deltaY<0?1.08:1/1.08),(e.clientX-r.left)/r.width,(e.clientY-r.top)/r.height);
   };
   hit.onpointerdown=e=>{
    if(e.button!==0||active!==zone||zoom.input.disabled)return;
    const g=zone.geometry(zone.p);if(!g)return;
    drag={id:e.pointerId,x:e.clientX,y:e.clientY,g};hit.setPointerCapture(e.pointerId);e.preventDefault();
   };
   hit.onpointermove=e=>{
    if(active!==zone||drag?.id!==e.pointerId||d.busy)return;
    update({...zone.p,x:drag.g.x+(e.clientX-drag.x)/layer.clientWidth,y:drag.g.y+(e.clientY-drag.y)/layer.clientHeight});
   };
   hit.onlostpointercapture=()=>{drag=null;};
   hit.onkeydown=e=>{
    const delta={ArrowLeft:[-10,0],ArrowRight:[10,0],ArrowUp:[0,-10],ArrowDown:[0,10]}[e.key];
    if(!delta&&!['+','=','-'].includes(e.key))return;
    e.preventDefault();
    if(active!==zone){select(zone);return;}
    if(zoom.input.disabled)return;
    const p=zone.p;
    if(delta)update({...p,x:p.x+delta[0]/layer.clientWidth,y:p.y+delta[1]/layer.clientHeight});
    else zoomAt(p.zoom*(e.key==='-'?.9:1.1));
   };
  }
  dialog.showModal();close.focus({preventScroll:true});draw();
  for(const zone of d.zones){
   if(zone===active&&file)accept(zone,file);
   else load(zone,zone.avatar?identity.avatar:this.media.url);
  }
 }
}
