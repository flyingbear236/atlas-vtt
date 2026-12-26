import {avatarKey} from '../characters/appearance.js';
import {ThumbnailPool} from '../characters/thumbnail-pool.js';
import {esc,ib} from './bestiary-layout.js';

export function portrait(e){
 const key=avatarKey(e?.avatarAssetId,e?.appearance);
 return key?'<img alt="" draggable="false" data-asset="'+esc(key)+'">':'<span>'+esc(e?.name?.slice(0,1)||'·')+'</span>';
}

export function syncPortraits(pool,root){
 const images=new Map();
 for(const img of root.querySelectorAll('[data-asset]')){
  const id=img.dataset.asset;
  if(!images.has(id))images.set(id,[]);
  images.get(id).push(img);
 }
 pool.sync(images);
}

// Queries have no sequence number. Mutations use the normal persistent outbox
// and are correlated by the payload object retained by Outbox.enqueueMany.
export class GenerationClient {
 constructor(o){this.o=o;this.pending=new Map();this.serial=0;}
 query(generation,extra={}){
  if(new TextEncoder().encode(JSON.stringify(generation)).length>127*1024)return Promise.reject(Error('Слишком много данных для одной операции'));
  const client='bestiary-'+(++this.serial);
  return this.request(client,()=>this.o.send({type:'generationQuery',client,generation,...extra}));
 }
 write(type,body){
  const key=body.generation||body.npcSpawn;
  if(new TextEncoder().encode(JSON.stringify(body)).length>127*1024)return Promise.reject(Error('Слишком много данных для одной операции'));
  return this.request(key,()=>this.o.queue(type,{...this.o.location(),...body}));
 }
 request(key,submit){
  const {o}=this;
  if(!o.allowed()||this.pending.size>=24)return Promise.reject(Error('Запрос сейчас недоступен'));
  const session=o.identity(),scene=o.context();
  return new Promise((resolve,reject)=>{
   const timer=setTimeout(()=>finish(null,'Время ожидания ответа истекло'),30000);
   const finish=(data,error)=>{
    clearTimeout(timer);this.pending.delete(key);
    if(session!==o.identity()||scene!==o.context()||!o.allowed())error='Сцена изменилась';
    if(error)reject(Error(error));else resolve(data);
   };
   this.pending.set(key,finish);
   try{if(!submit())finish(null,'Не удалось отправить запрос');}catch(e){finish(null,e.message);}
  });
 }
 result(msg){this.pending.get(msg.client)?.(msg.result,msg.problem?.message);}
 receipt(cmd,error,receipt){this.pending.get(cmd.generation||cmd.npcSpawn)?.(receipt.generation,error||receipt.generation?.problem?.message);}
 cancel(previewId){if(previewId)this.query({op:'cancel',previewId}).catch(()=>{});}
 async pages(request,each){
  for(let offset=0;;offset+=64){
   const data=await this.query({...request,limit:64,offset});
   if(each(data)===false||offset+64>=data.total)return;
  }
 }
}

export class WorkPanel {
 constructor(panel,background=false){
  this.p=panel;this.o=panel.o;this.api=panel.api;
  this.background=background;
  panel.work?.close();panel.work=this;
  if(background)return;
  this.root=document.createElement('div');this.root.className='bc-work';
  panel.cancel();panel.mount.append(this.root);panel.mount.classList.add('working');
  this.pool=new ThumbnailPool(this.o.thumb);
  this.root.onclick=e=>{
   e.stopPropagation();
   const b=e.target.closest('button');
   if(!b||this.saving)return;
   if(b.dataset.act==='leave')return this.back();
   this.act(b.dataset.act,b);
  };
  this.root.oncontextmenu=e=>{e.stopPropagation();};
  this.root.onpointerdown=e=>e.stopPropagation();
 }
 get active(){return this.p.work===this;}
 header(name,extra=''){
  return '<div class="bc-head row">'+ib('leave','back','Назад')+'<strong class="spacer">'+esc(name)+'</strong>'+extra+'</div>';
 }
 show(html){
  if(!this.active)return;
  const top=this.root.querySelector('.bc-scroll')?.scrollTop||0;
  this.root.innerHTML=html;
  const body=this.root.querySelector('.bc-scroll');if(body)body.scrollTop=top;
  this.sync();
 }
 sync(){syncPortraits(this.pool,this.root);}
 back(){if(!this.saving)this.close();}
 close(){
  if(!this.active)return;
  if(!this.submitted)this.api.cancel(this.previewId);
  this.p.work=null;
  if(this.background)return;
  this.pool.destroy();this.root.remove();
  this.p.mount.classList.remove('working');
  this.p.cancel();this.p.range=null;this.p.schedule();this.o.repaint();
 }
 error(e){if(this.active)this.o.toast(e.message);}
 async submit(type,body){
  this.saving=true;this.submitted=true;if(this.root)this.root.inert=true;
  try{return await this.api.write(type,body);}
  finally{this.saving=false;this.submitted=false;if(this.root)this.root.inert=false;}
 }
}

export const sum=values=>values.reduce((n,v)=>n+v,0);
export const maximum=recipe=>recipe.total||0;

// Old brushes stored the mix as absolute counts. Preserve their proportions
// without turning the sum into an implicit maximum.
export function weightedRecipe(recipe){
 if(recipe.mode!=='count')return recipe;
 return {...recipe,mode:'weight',entries:recipe.entries.map(({count,...entry})=>({...entry,weight:count}))};
}

// Tenths of a percent. Keep nonzero choices reachable even for very small weights.
export function shares(values,total=1000,keepSmall=true){
 if(!values.length)return [];
 const s=sum(values),raw=values.map(v=>(s?v/s:1/values.length)*total),out=raw.map(Math.floor);
 const order=raw.map((v,i)=>i).sort((a,b)=>(raw[b]-out[b])-(raw[a]-out[a]));
 for(let i=0,left=total-sum(out);i<left;i++)out[order[i]]++;
 if(keepSmall&&values.length<=total)for(let i=0;i<out.length;i++)if(!out[i]&&values[i]>0){
  const largest=out.indexOf(Math.max(...out));out[largest]--;out[i]=1;
 }
 return out;
}

export function mergeRecipes(sources){
 const entries=[];
 for(const src of sources){
  if(!src.recipe){entries.push({presetId:src.id,weight:1});continue;}
  const {entries:parts,mode,overrides}=src.recipe,total=sum(parts.map(e=>e[mode]));
  for(const [index,entry] of parts.entries()){
   const base=entry.overrides||{};
   const part=parts.length===1?src.name:src.name+' · '+(index+1);
   const local={tags:{...base.tags,...(entry.fixed?{}:overrides?.tags)}};
   const replaced=new Set([...overrides?.include||[],...overrides?.exclude||[],...Object.keys(overrides?.chance||{})]);
   for(const key of ['include','exclude']){
    const ids=[...(base[key]||[]).filter(k=>!replaced.has(k)),...overrides?.[key]||[]];
    if(ids.length)local[key]=ids;
   }
   const chance={...base.chance};
   for(const key of replaced)delete chance[key];
   if(overrides?.chance||Object.keys(chance).length)local.chance={...chance,...overrides?.chance};
   entries.push({presetId:entry.presetId,weight:entry[mode]/total,part,overrides:local});
  }
 }
 if(entries.length>512)throw Error('В составе может быть до 512 строк');
 return {mode:'weight',entries,simulation:{enabled:false},overrides:{}};
}

export const emptyState=t=>'<p class="empty">'+esc(t)+'</p>';
export const selectOptions=(choices,current)=>choices.map(({id,name})=>'<option value="'+esc(id)+'" '+(id===current?'selected':'')+'>'+esc(name)+'</option>').join('');
