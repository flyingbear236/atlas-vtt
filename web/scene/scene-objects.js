import {defaultGlowColor} from './defaults.js';
import {paint} from '../themes/theme.js';
import {diag,failureMetadata} from '../diagnostics/diagnostic-journal.js';
import {inversePoint, tileAvailable} from './scene-content.js';
import {renderTokenEffectInspection} from '../characters/character-effects.js';

export const isSceneObject = element => !!element?.interaction && !element.interaction.disabled;
const hoverAction = {id:Symbol('hover'),name:'Alt + наведение'};
const reactionViewKey = 'atlas-scene-object-reaction-view';
const outcomeKey=o=>`${o.stepId}/${o.id}`;
const outcomeLabel=o=>`${o.name} (${outcomeKey(o)})`;
const branchesFor=action=>[['any','Любой исход'],...(action?.outcomes||[]).map(o=>[outcomeKey(o),outcomeLabel(o)])];
const hasText = message => !!message?.text?.trim();
const hasImage = message => !!message?.imageAssetId;
const emptyMessage = message => !hasText(message) && !hasImage(message);
const clone = value => structuredClone(value);
const node = (tag, cls, text) => {const e=document.createElement(tag);if(cls)e.className=cls;if(text!==undefined)e.textContent=text;return e;};
const button = (text, fn, cls='subtle') => {const e=node('button',cls,text);e.type='button';e.onclick=fn;return e;};

function reactionRow({id,name}){
  const row=node('tr'),label=node('th');
  label.scope='row';
  label.append(node('span','',name));
  label.title=name;
  if(id!==hoverAction.id)label.append(node('small','',id));
  row.append(label);
  return row;
}

function appendUnavailableOutcomes(row,count){
  // HTML cells can span at most 1000 columns.
  for(let remaining=count;remaining>0;remaining-=1000){
    const gap=node('td','scene-object-outcome-gap');
    gap.colSpan=Math.min(remaining,1000);
    row.append(gap);
  }
}

// One small mask per asset, including shared images. Keep a bounded LRU; paths
// are constructed only on first draw, not on every pointer event or frame.
export class ObjectMasks {
  constructor(limit=8*1024*1024,edge=256,withCoverage=false){this.limit=limit;this.edge=edge;this.withCoverage=withCoverage;this.entries=new Map();this.bytes=0;this.revision=0;}
  clear(){this.entries.clear();this.bytes=0;this.revision++;}
  get(asset){const m=this.entries.get(asset?.id);if(m){this.entries.delete(asset.id);this.entries.set(asset.id,m);}return m;}
  prepare(asset,requestImage){
    if(!asset)return null;const cached=this.get(asset);if(cached)return cached;
    const tiled=asset.renderMode==='tiled',z=asset.levels-1;
    const empty=tiled&&!tileAvailable(asset,z,0,0,1);
    const bitmap=empty?null:requestImage(tiled?`${asset.id}/${z}_0_0.png`:`${asset.id}/image.png`,this.edge);
    // Do not permanently cache a low-zoom 4x4 bitmap. Wait for the mask LOD.
    if(!empty&&(!bitmap||Math.max(bitmap.width,bitmap.height)<Math.min(this.edge,Math.max(asset.width,asset.height),tiled?Math.ceil(Math.max(asset.width,asset.height)/2**z):Infinity)))return null;
    const scale=Math.min(1,this.edge/Math.max(asset.width,asset.height)),w=Math.max(1,Math.round(asset.width*scale)),h=Math.max(1,Math.round(asset.height*scale));
    const c=typeof OffscreenCanvas!=='undefined'?new OffscreenCanvas(w,h):Object.assign(document.createElement('canvas'),{width:w,height:h});
    const ctx=c.getContext('2d',{willReadFrequently:true});if(bitmap)ctx.drawImage(bitmap,0,0,w,h);
    const pixels=ctx.getImageData(0,0,w,h).data,alpha=new Uint8Array(Math.ceil(w*h/8)),coverage=this.withCoverage?new Uint8Array(w*h):null;for(let i=0;i<w*h;i++){const value=pixels[i*4+3];if(value>0)alpha[i>>3]|=1<<(i&7);if(coverage)coverage[i]=value;}
    const m={w,h,alpha,coverage,path:null,bytes:alpha.byteLength+(coverage?.byteLength||0)};this.entries.set(asset.id,m);this.revision++;this.bytes+=m.bytes;this.trim();return m;
  }
  trim(){while(this.bytes>this.limit&&this.entries.size>1){const [id,m]=this.entries.entries().next().value;this.bytes-=m.bytes;this.entries.delete(id);}}
  hit(element,asset,x,y){if(!element.assetId){const p=inversePoint(element.transform,x,y);return p.x>=0&&p.y>=0&&p.x<=element.transform.width&&p.y<=element.transform.height;}const m=this.get(asset);if(!m)return null;const p=inversePoint(element.transform,x,y),ix=Math.floor(p.x*m.w/element.transform.width),iy=Math.floor(p.y*m.h/element.transform.height);return ix>=0&&iy>=0&&ix<m.w&&iy<m.h&&!!(m.alpha[(iy*m.w+ix)>>3]&(1<<((iy*m.w+ix)&7)));}
  coverageAt(element,asset,x,y,requestImage,budget){
    if(!element.assetId)return 255;
    let m=this.get(asset);
    if(!m&&requestImage){if(budget&&budget.remaining<=0){budget.deferred=true;return null;}if(budget)budget.remaining--;m=this.prepare(asset,requestImage);}
    if(!m?.coverage)return null;
    const p=inversePoint(element.transform,x,y),ix=Math.floor(p.x*m.w/element.transform.width),iy=Math.floor(p.y*m.h/element.transform.height);
    return ix>=0&&iy>=0&&ix<m.w&&iy<m.h?m.coverage[iy*m.w+ix]:0;
  }
  outline(m){
    if(m.path)return m.path;
    const {w,h,alpha}=m;let path=new Path2D(),segments=0;const maxSegments=this.withCoverage?4096:Infinity;
    const solid=(x,y)=>x>=0&&y>=0&&x<w&&y<h&&!!(alpha[(y*w+x)>>3]&(1<<((y*w+x)&7)));
    // Merge consecutive edges into line segments. This bounds the usual path
    // size to perimeter rather than area, even for opaque images.
    horizontal:for(let y=0;y<=h;y++)for(let x=0;x<w;){if(solid(x,y-1)===solid(x,y)){x++;continue;}const start=x++;while(x<w&&solid(x,y-1)!==solid(x,y))x++;path.moveTo(start,y);path.lineTo(x,y);if(++segments>=maxSegments)break horizontal;}
    vertical:for(let x=0;segments<maxSegments&&x<=w;x++)for(let y=0;y<h;){if(solid(x-1,y)===solid(x,y)){y++;continue;}const start=y++;while(y<h&&solid(x-1,y)!==solid(x,y))y++;path.moveTo(x,start);path.lineTo(x,y);if(++segments>=maxSegments)break vertical;}
    if(segments>=maxSegments){path=new Path2D();path.rect(0,0,w,h);segments=4;}
    m.path=path;m.bytes+=segments*64;this.bytes+=segments*64;this.trim();return path;
  }
  draw(ctx,element,asset,camera,requestImage,glow,hovered){
    if(!isSceneObject(element))return;
    const mode=glow?.mode||'hover';
    // Masks are also needed for targeting with disabled glow. Loading remains
    // restricted to visible interactive elements by the scene render loop.
    const m=this.prepare(asset,requestImage);if(!m||mode==='never'||mode==='hover'&&element.id!==hovered)return;
    const t=element.transform,sx=t.width/m.w,sy=t.height/m.h,scale=Math.sqrt(sx*sy)*camera.scale;
    ctx.save();ctx.scale(sx,sy);ctx.strokeStyle=glow?.color||defaultGlowColor;ctx.lineCap='round';ctx.lineJoin='round';const path=this.outline(m);const base=ctx.globalAlpha;
    if(element.id===hovered){ctx.globalAlpha=base*.18;ctx.lineWidth=14/scale;ctx.stroke(path);ctx.globalAlpha=base*.45;ctx.lineWidth=8/scale;ctx.stroke(path);ctx.globalAlpha=base;ctx.lineWidth=4/scale;ctx.stroke(path);ctx.strokeStyle=paint.text;ctx.globalAlpha=base*.95;ctx.lineWidth=1.4/scale;ctx.stroke(path);}else{ctx.globalAlpha=base*.22;ctx.lineWidth=7/scale;ctx.stroke(path);ctx.globalAlpha=base*.48;ctx.lineWidth=4/scale;ctx.stroke(path);ctx.globalAlpha=base;ctx.lineWidth=1.6/scale;ctx.stroke(path);}ctx.restore();
  }
}

// Preview one selected cell at a time; large tiled handouts are composed at a
// bounded LOD (never load a full-size map for a modal or a hover tooltip).
export async function objectImageBlob(media,maxSide,fetchPart,signal){
  const a=media?.asset;if(!a)throw Error('Изображение недоступно');
  if(a.representationVersion==='raster-v3-shared-png-tile512')return fetchPart(media,maxSide<=256?'media-thumb.png':maxSide<=320?'hover.png':'artwork.png',signal);
  if(a.renderMode!=='tiled')return fetchPart(media,'image.png',signal);
  const z=Math.max(0,Math.min(a.levels-1,Math.ceil(Math.log2(Math.max(a.width,a.height)/maxSide)))),unit=512*2**z;
  const nx=Math.ceil(a.width/unit),ny=Math.ceil(a.height/unit);
  if(nx===1&&ny===1&&tileAvailable(a,z,0,0,nx))return fetchPart(media,`${z}_0_0.png`,signal);
  const w=Math.ceil(a.width/2**z),h=Math.ceil(a.height/2**z),c=Object.assign(document.createElement('canvas'),{width:w,height:h}),ctx=c.getContext('2d');
  // At most a few tiles at the selected overview LOD, decoded sequentially.
  for(let y=0;y<ny;y++)for(let x=0;x<nx;x++)if(tileAvailable(a,z,x,y,nx)){
    const blob=await fetchPart(media,`${z}_${x}_${y}.png`,signal),bitmap=await createImageBitmap(blob);try{if(signal.aborted)throw new DOMException('Aborted','AbortError');ctx.drawImage(bitmap,x*512,y*512);}finally{bitmap.close();}
  }
  return new Promise((resolve,reject)=>c.toBlob(blob=>blob?resolve(blob):reject(Error('Не удалось подготовить изображение')),'image/png'));
}
class MediaView {
  constructor(fetchPart){this.fetchPart=fetchPart;this.controller=null;this.url='';}
  clear(){this.controller?.abort();this.controller=null;if(this.url)URL.revokeObjectURL(this.url);this.url='';}
  show(media,img,maxSide,onReady,onError){return this.showBlob(img,signal=>objectImageBlob(media,maxSide,this.fetchPart,signal),onReady,onError);}
  async showBlob(img,load,onReady,onError){
    this.clear();
    const controller=this.controller=new AbortController();
    try{
      const blob=await load(controller.signal);
      if(controller.signal.aborted)return;
      this.url=URL.createObjectURL(blob);
      img.src=this.url;
      await img.decode();
      if(!controller.signal.aborted)onReady?.();
    }catch(e){
      if(!controller.signal.aborted){
        diag('warn','object.artwork_failed',failureMetadata(e));
        onError?.(e);
      }
    }
  }
}

// All private fields stay in this editor only. The scene snapshot contains
// the interaction flag, not the contents of the matrix.
export class SceneObjectEditor {
  constructor({read,upload,pick,save,optimistic,fetchPart,toast,context,preset=false}){
    Object.assign(this,{read,upload,pick,save,optimistic,toast,context,preset});this.avatarMedia=new MediaView(fetchPart);this.cellMedia=new MediaView(fetchPart);this.pending=new Map();this.request=0;this.model=null;this.active=[hoverAction.id,'any'];this.query='';this.busy=false;this.reactionView='list';
    this.dialog=node('dialog','scene-object-dialog');this.dialog.setAttribute('aria-label','Настройки объекта');document.body.append(this.dialog);
    this.dialog.addEventListener('cancel',e=>{e.preventDefault();this.close();});
    this.dialog.addEventListener('click',e=>{if(e.target===this.dialog){const r=this.dialog.getBoundingClientRect();if(e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom)this.close();}});
  }
  key(scene,id){return `${scene}/${id}`;}
  async open(id,enable=false){
    const scene=this.context();if(!scene||this.busy)return;if(this.model&&!this.close())return;
    const request=++this.request;try{await this.pending.get(this.key(scene,id))?.promise;const data=await this.read(scene,id);if(request!==this.request||scene!==this.context())return;
      const pending=this.pending.get(this.key(scene,id));this.model={scene,id,element:clone(pending?.element||data.element),actions:data.actions||[],assets:{...data.assets,...pending?.assets}};
      if(!this.model.element.interaction)this.model.element.interaction={};if(enable)this.model.element.interaction.disabled=false;
      this.model.element.interaction.reactions||={};this.active=[hoverAction.id,'any'];this.query='';this.changed=!!enable||!!pending;this.render();this.dialog.showModal();
      // Conversion is immediate in the map; persistence follows the same
      // reliable close/save path as the rest of the form.
      if(enable)this.optimistic(this.model.element,this.model.assets);
    }catch(e){if(request===this.request){diag('warn','object.open_failed',failureMetadata(e));this.toast(e.message);}}
  }
  async refresh(){const model=this.model;if(!model)return;try{const data=await this.read(model.scene,model.id);if(this.model!==model)return;model.actions=data.actions||[];if(this.active[0]!==hoverAction.id&&!model.actions.some(a=>a.id===this.active[0]&&branchesFor(a).some(b=>b[0]===this.active[1])))this.active=[hoverAction.id,'any'];this.renderReactions();this.renderCell();}catch(e){if(this.model===model)this.toast(e.message);}}
  reactionMessage(id,branch){const i=this.model.element.interaction;if(id===hoverAction.id)return i.hover||{};return (branch==='any'?i.reactions[id]?.any:i.reactions[id]?.outcomes?.[branch])||{};}
  get message(){return this.reactionMessage(...this.active);}
  setMessage(message){const previous=this.message,changed=hasText(previous)!==hasText(message)||hasImage(previous)!==hasImage(message);const [id,branch]=this.active,i=this.model.element.interaction;if(id===hoverAction.id)i.hover=message;else{i.reactions[id]||={};if(branch==='any')i.reactions[id].any=message;else (i.reactions[id].outcomes||={})[branch]=message;}this.changed=true;if(changed)this.renderReactions();}
  render(){
    this.avatarMedia.clear();this.cellMedia.clear();this.dialog.replaceChildren();const e=this.model.element;
    const top=node('div','scene-object-heading');top.append(node('h2','', this.preset?'Пресет объекта':'Настройки объекта'),button('×',()=>this.close(),'icon subtle popup-close'));top.lastElementChild.setAttribute('aria-label','Закрыть');top.lastElementChild.title='Закрыть';this.dialog.append(top);
    const meta=node('div','scene-object-meta'),avatar=button('',()=>this.pickFile('avatar'),'scene-object-avatar subtle');avatar.title='Назначить или заменить изображение объекта';const img=node('img');img.alt='Изображение объекта';const fallback=node('span','scene-object-avatar-fallback','＋');img.hidden=!e.assetId;fallback.hidden=!!e.assetId;avatar.append(fallback,img);this.avatarFallback=fallback;meta.append(avatar);this.avatarImg=img;
    const title=node('label','scene-object-name','Название'),input=node('input');input.maxLength=120;input.value=e.name||'';input.placeholder='Объект';input.oninput=()=>{e.name=input.value;this.changed=true;};title.append(input);meta.append(title);const clearAvatar=button('Убрать изображение',()=>{if(this.busy||!this.model)return;this.avatarMedia.clear();e.assetId='';this.changed=true;img.hidden=true;fallback.hidden=false;clearAvatar.hidden=true;this.optimistic?.(e,this.model.assets);},'subtle scene-object-clear-avatar');clearAvatar.hidden=!e.assetId;this.clearAvatar=clearAvatar;meta.append(clearAvatar);this.dialog.append(meta);
    const attrLabel=node('label','','Характеристики объекта (JSON: числа, строки, true/false)');const attr=node('textarea');attr.rows=2;attr.value=JSON.stringify(e.interaction.attributes||{});attr.placeholder='{"dc":15,"locked":true}';attr.oninput=()=>{try{const v=JSON.parse(attr.value||'{}');if(!v||Array.isArray(v)||typeof v!=='object'||Object.values(v).some(x=>!['number','string','boolean'].includes(typeof x)||typeof x==='number'&&!Number.isFinite(x)))throw Error();e.interaction.attributes=v;attr.setCustomValidity('');this.changed=true;}catch{attr.setCustomValidity('Укажите JSON-объект со скалярными значениями');}};attrLabel.append(attr);this.attrInput=attr;this.dialog.append(attrLabel);
    const media=this.model.assets[e.assetId];if(media)this.avatarMedia.show({asset:media,editor:true},img,256,null,()=>{});
    try{this.reactionView=localStorage.getItem(reactionViewKey)==='matrix'?'matrix':'list';}catch{}
    const toolbar=node('div','scene-object-toolbar');
    const viewButtons=node('div','scene-object-reaction-views');
    viewButtons.setAttribute('role','group');
    viewButtons.setAttribute('aria-label','Вид реакций');
    for(const [view,label] of [['list','Список'],['matrix','Матрица']]){
      const option=button(label,()=>{
        if(view===this.reactionView)return;
        this.reactionView=view;
        try{localStorage.setItem(reactionViewKey,view);}catch{}
        for(const candidate of viewButtons.children)candidate.setAttribute('aria-pressed',String(candidate===option));
        this.reactions.scrollTop=0;
        this.reactions.scrollLeft=0;
        this.renderReactions();
      });
      option.setAttribute('aria-pressed',String(view===this.reactionView));
      viewButtons.append(option);
    }
    const search=node('input');
    search.type='search';
    search.placeholder='Найти действие';
    search.value=this.query;
    search.oninput=()=>{this.query=search.value;this.renderReactions();};
    toolbar.append(node('strong','','Реакции'),viewButtons,search);
    this.dialog.append(toolbar);
    this.reactions=node('div','scene-object-matrix');this.cell=node('div','scene-object-cell-editor');this.dialog.append(this.reactions,this.cell);this.status=node('small','scene-object-status',this.preset?'Пресет сохраняется в ruleset.':'Изменения сохраняются при закрытии.');this.dialog.append(this.status);if(this.preset){const controls=node('div','scene-object-preset-controls');controls.append(button('Сохранить пресет',()=>this.savePreset(),'primary'),button('Отмена',()=>this.close()));this.dialog.append(controls);}this.renderReactions();this.renderCell();
  }
  reactionSlot({id,name},branch,branchName){
    const message=this.reactionMessage(id,branch);
    const text=hasText(message),image=hasImage(message);
    const selected=this.active[0]===id&&this.active[1]===branch;
    const slot=button('',()=>{
      this.reactions.querySelector('.scene-object-slot[aria-pressed=true]')?.setAttribute('aria-pressed','false');
      this.active=[id,branch];
      slot.setAttribute('aria-pressed','true');
      this.renderCell();
    },`scene-object-slot${text||image?' filled':''}`);
    slot.title=[text?'Текст':null,image?'Изображение':null].filter(Boolean).join(' и ')||'Добавить реакцию';
    slot.setAttribute('aria-label',`${name} · ${branchName} · ${slot.title}`);
    slot.setAttribute('aria-pressed',String(selected));
    if(!text&&!image)slot.textContent='＋';
    if(text)slot.append(node('span','scene-object-text-icon','Т'));
    if(image)slot.append(node('span','scene-object-image-icon','▧'));
    return slot;
  }
  renderReactionList(body,actions){
    for(const action of actions){
      const branches=action===hoverAction?[['any','Наведение']]:branchesFor(action);
      for(const [branch,branchName] of branches){
        const row=reactionRow(action),cell=node('td');
        cell.append(this.reactionSlot(action,branch,branchName));
        row.append(node('td','',branchName),cell);
        body.append(row);
      }
    }
  }
  renderReactionMatrix(body,actions,columns){
    for(const action of actions){
      const row=reactionRow(action),common=node('td');
      common.append(this.reactionSlot(action,'any',action===hoverAction?'Наведение':'Любой исход'));
      row.append(common);
      const groups=new Map();
      for(const outcome of action.outcomes||[]){
        const column=columns.get(outcome.name);
        if(!groups.has(column))groups.set(column,[]);
        groups.get(column).push(outcome);
      }
      let nextColumn=0;
      for(const [column,outcomes] of [...groups].sort(([a],[b])=>a-b)){
        appendUnavailableOutcomes(row,column-nextColumn);
        const cell=node('td');
        for(const outcome of outcomes){
          const key=outcomeKey(outcome);
          if(outcomes.length>1)cell.append(node('small','scene-object-outcome-key',key));
          cell.append(this.reactionSlot(action,key,outcomeLabel(outcome)));
        }
        row.append(cell);
        nextColumn=column+1;
      }
      appendUnavailableOutcomes(row,columns.size-nextColumn);
      body.append(row);
    }
  }
  renderReactions(){
    if(!this.reactions||!this.model)return;
    const {scrollTop,scrollLeft}=this.reactions;
    const query=this.query.trim().toLocaleLowerCase('ru');
    const actions=[hoverAction,...this.model.actions.filter(a=>!query||`${a.name} ${a.id}`.toLocaleLowerCase('ru').includes(query))];
    const matrix=this.reactionView==='matrix',columns=new Map();
    if(matrix){
      for(const action of actions)for(const outcome of action.outcomes||[]){
        if(!columns.has(outcome.name))columns.set(outcome.name,columns.size);
      }
    }
    const labels=matrix?['Действие','Любой исход',...columns.keys()]:['Действие','Исход','Реакция'];
    const table=node('table',matrix?'scene-object-reactions scene-object-reactions-matrix':'scene-object-reactions');
    const head=node('thead'),header=node('tr'),body=node('tbody');
    for(const label of labels){
      const heading=node('th');
      heading.scope='col';
      heading.append(node('span','',label));
      heading.title=label;
      header.append(heading);
    }
    head.append(header);
    if(matrix)this.renderReactionMatrix(body,actions,columns);
    else this.renderReactionList(body,actions);
    if(!this.model.actions.length){
      const row=node('tr'),cell=node('td','scene-object-na','В ruleset нет действий с select(object).');
      cell.colSpan=labels.length;
      row.append(cell);
      body.append(row);
    }
    table.append(head,body);
    this.reactions.replaceChildren(table);
    this.reactions.scrollTop=scrollTop;
    this.reactions.scrollLeft=scrollLeft;
  }
  renderCell(){
    this.cellMedia.clear();this.cell.replaceChildren();const [id,branch]=this.active,m=this.message;
    const action=id===hoverAction.id?hoverAction:this.model.actions.find(a=>a.id===id);
    const name=action?.name||id,outcome=action?.outcomes?.find(o=>outcomeKey(o)===branch);
    const branchName=outcome?outcomeLabel(outcome):branch==='any'?'Любой исход':branch;
    const top=node('div','scene-object-cell-head');top.append(node('strong','',action===hoverAction?name:`${name} · ${branchName}`));this.cell.append(top);
    if(outcome?.conditional){
      const label=node('label','','Условие этого объекта (пусто — из рулсета)');const condition=node('input');condition.maxLength=4096;condition.placeholder=outcome.formula||'roll >= target.object.dc';condition.value=this.model.element.interaction.reactions[id]?.conditions?.[branch]||'';condition.oninput=()=>{const r=this.model.element.interaction.reactions[id]||={};const conditions=r.conditions||={};if(condition.value.trim())conditions[branch]=condition.value;else delete conditions[branch];this.changed=true;};label.append(condition);this.cell.append(label);
    }
    const fields=node('div','scene-object-cell-fields'),text=node('textarea');text.rows=3;text.maxLength=8192;text.placeholder='Текст сообщения (необязательно)';text.value=m.text||'';text.oninput=()=>this.setMessage({...this.message,text:text.value});fields.append(text);
    if(this.preset){this.cell.append(fields);return;}const image=node('div','scene-object-image-slot');if(m.imageAssetId){const preview=node('img');preview.alt='Изображение сообщения';image.append(preview);const controls=node('div','scene-object-image-controls');controls.append(button('Заменить',()=>this.pickFile('message')),button('×',()=>{this.setMessage({...this.message,imageAssetId:''});this.renderCell();},'subtle'));image.append(controls);const asset=this.model.assets[m.imageAssetId];if(asset)this.cellMedia.show({asset,editor:true},preview,192,null,e=>this.toast(e.message));}else image.append(button('＋ Артворк',()=>this.pickFile('message'),'scene-object-add-image subtle'));fields.append(image);this.cell.append(fields);
  }
  pickFile(kind){if(this.busy||!this.model)return;this.uploadFile(kind);}
  async uploadFile(kind,file){const model=this.model,active=[...this.active];this.busy=true;this.status.textContent='Подготовка изображения…';try{const asset=this.pick?(await this.pick({title:kind==='avatar'?'Изображение объекта':'Артворк реакции',variant:kind==='avatar'?'scene':active[0]===hoverAction.id?'hover.png':'artwork.png'}))?.asset:await this.upload(model.scene,file);if(this.model!==model||!asset)return;model.assets[asset.id]=asset;this.changed=true;if(kind==='avatar'){model.element.assetId=asset.id;this.avatarImg.hidden=false;this.avatarFallback.hidden=true;this.clearAvatar.hidden=false;this.optimistic(model.element,model.assets);this.avatarMedia.show({asset,editor:true},this.avatarImg,256,null,e=>this.toast(e.message));}else{const old=this.active;this.active=active;this.setMessage({...this.message,imageAssetId:asset.id});this.active=old;this.renderReactions();this.renderCell();}}catch(e){this.toast(e.message);}finally{this.busy=false;if(this.model===model)this.status.textContent=this.preset?'Пресет сохраняется в ruleset.':'Изменения сохраняются при закрытии.';}}
  async savePreset(){
    const model=this.model;if(!this.preset||!model||this.busy||!this.attrInput.reportValidity())return;
    const e=clone(model.element);e.name=e.name.trim()||'Объект';const i=e.interaction;
    if(i.hover&&emptyMessage(i.hover))delete i.hover;
    for(const [id,r] of Object.entries(i.reactions||{})){if(emptyMessage(r.any))delete r.any;for(const [key,m] of Object.entries(r.outcomes||{}))if(emptyMessage(m))delete r.outcomes[key];if(!Object.keys(r.outcomes||{}).length)delete r.outcomes;if(!Object.keys(r.conditions||{}).length)delete r.conditions;if(!Object.keys(r).length)delete i.reactions[id];}
    this.busy=true;this.status.textContent='Сохранение…';try{await this.save(model.scene,model.id,{name:e.name,assetId:e.assetId,interaction:i});if(this.model===model){this.changed=false;this.close(true);}}catch(error){if(this.model===model)this.status.textContent=error.message;this.toast(error.message);}finally{this.busy=false;}
  }
  close(force=false){
    if(this.preset){if(this.busy&&!force)return false;if(!force&&this.model&&this.changed&&!confirm('Закрыть пресет без сохранения?'))return false;this.request++;this.avatarMedia.clear();this.cellMedia.clear();this.dialog.close();this.model=null;return true;}
    if(!this.model){this.request++;return true;}if(!force&&this.attrInput&&!this.attrInput.reportValidity())return false;if(this.busy&&!force){this.toast('Дождитесь окончания загрузки изображения.');return false;}
    const model=this.model;if(this.changed){const e=clone(model.element),i=e.interaction;e.name=e.name.trim()||'Объект';if(i.hover&&emptyMessage(i.hover))delete i.hover;for(const [id,r] of Object.entries(i.reactions||{})){if(emptyMessage(r.any))delete r.any;for(const [key,m] of Object.entries(r.outcomes||{}))if(emptyMessage(m))delete r.outcomes[key];if(!Object.keys(r.outcomes||{}).length)delete r.outcomes;if(!Object.keys(r.conditions||{}).length)delete r.conditions;if(!Object.keys(r).length)delete i.reactions[id];}
      const key=this.key(model.scene,model.id),draft={element:e,assets:model.assets};this.pending.set(key,draft);
      if(model.scene===this.context())this.optimistic(e,model.assets);
      draft.promise=Promise.resolve(this.save(model.scene,model.id,{name:e.name,assetId:e.assetId,interaction:i})).then(()=>{if(this.pending.get(key)===draft)this.pending.delete(key);}).catch(error=>{diag('warn','object.operation_failed',failureMetadata(error));this.toast(`Настройки не сохранены: ${error.message}. Откройте объект повторно для восстановления черновика.`);});
    }
    this.request++;this.avatarMedia.clear();this.cellMedia.clear();this.dialog.close();this.model=null;return true;
  }
  hasPendingAsset(id){return this.model?.element.assetId===id||Array.from(this.pending.values()).some(d=>d.element.assetId===id);}
  reset(){this.close(true);this.request++;}
}

export class ObjectPresentation {
  constructor({send,context,fetchPart,toast,onHover,characterAvatarKey,characterAvatarDetails,loadAvatar}){
    Object.assign(this,{send,context,toast,onHover,characterAvatarKey,characterAvatarDetails,loadAvatar});this.hoverMedia=new MediaView(fetchPart);this.resultMedia=new MediaView(fetchPart);this.hovered=null;this.alt=false;this.seq=0;this.openTimer=null;this.last=null;this.imageQueue=[];this.seenImages=new Set();
    this.tooltip=node('div','scene-object-tooltip');this.tooltip.hidden=true;document.body.append(this.tooltip);
    this.dialog=node('dialog','scene-object-image-dialog');this.dialog.setAttribute('aria-label','Изображение результата действия');document.body.append(this.dialog);
    this.dialog.addEventListener('click',e=>{if(e.target===this.dialog)this.closeImage();});this.dialog.addEventListener('cancel',e=>{e.preventDefault();this.closeImage();});
  }
  pointer(element,x,y,alt){
    const id=element?.id||'',scene=this.context(),previous=this.hovered;this.alt=alt;this.last={element,x,y};this.hovered=id;
    if(id!==previous)this.onHover?.(element?.characterTokenId?'':id);
    if(!alt){this.hideHover();return;}
    if(!id){this.hideHover();return;}
    if(this.currentID===id&&this.currentScene===scene){if(!this.tooltip.hidden)this.position(x,y);return;}
    this.hideHover();this.currentID=id;this.currentScene=scene;
    this.scheduleHover(element,id,scene);
  }
  scheduleHover(element,id,scene){
    const seq=++this.seq;
    this.openTimer=setTimeout(()=>{
      this.openTimer=null;
      if(!this.alt||this.hovered!==id||this.context()!==scene)return;
      if(element?.characterTokenId)this.send({type:'characterHover',sceneId:scene,seq,tokenId:element.characterTokenId,tokenEffects:element.tokenEffects});
      else this.send({type:'objectHover',sceneId:scene,seq,element:{id}});
    },150);
  }
  refreshTokenEffects(characterId){
    const element=this.last?.element;
    if(this.alt&&!this.openTimer&&this.currentID===element?.id&&element?.tokenEffects&&(!characterId||element.characterId===characterId)){
      this.scheduleHover(element,this.currentID,this.currentScene);
    }
  }
  scrollHover(delta){
    if(this.tooltip.hidden)return false;
    const element=this.last?.element;
    const effects=element?.tokenEffects;
    const content=effects?this.tooltip:
      element?.characterTokenId?this.tooltip.querySelector('.scene-object-hover-text'):null;
    if(!content||!effects&&content.scrollHeight<=content.clientHeight)return false;
    content.scrollTop+=delta;
    return true;
  }
  setAlt(value){if(value===this.alt)return;if(!value){this.alt=false;this.hideHover();}else if(this.last)this.pointer(this.last.element,this.last.x,this.last.y,true);else this.alt=true;}
  position(x,y){const r=this.tooltip.getBoundingClientRect();let left=x+16,top=y+16;if(left+r.width>innerWidth-8)left=x-r.width-12;if(top+r.height>innerHeight-8)top=y-r.height-12;this.tooltip.style.left=`${Math.max(8,Math.min(left,innerWidth-r.width-8))}px`;this.tooltip.style.top=`${Math.max(8,Math.min(top,innerHeight-r.height-8))}px`;}
  hideHover(){if(!this.currentID&&this.tooltip.hidden)return;clearTimeout(this.openTimer);this.openTimer=null;this.currentID='';this.currentScene='';this.seq++;this.tooltip.hidden=true;this.tooltip.replaceChildren();this.hoverMedia.clear();}
  handle(msg){
    if(msg.type==='objectHover'){
      if(msg.sceneId!==this.context()||msg.seq!==this.seq||!this.alt||msg.id!==this.hovered)return true;
      const effects=!!this.last?.element?.tokenEffects;
      const tokenId=this.last?.element?.characterTokenId;
      this.tooltip.classList.toggle('token-effect-inspection',effects);
      this.tooltip.classList.toggle('scene-character-tooltip',!!tokenId&&!effects);
      if(effects){
        const scroll=this.tooltip.scrollTop;
        this.tooltip.replaceChildren(renderTokenEffectInspection(msg.effects||[]));
        this.tooltip.hidden=!msg.effects?.length;
        this.tooltip.scrollTop=scroll;
      }else{
        this.tooltip.replaceChildren();
        const details=tokenId&&(msg.avatarFallback||msg.media)&&this.characterAvatarDetails?.(tokenId);
        if(msg.text||details){
          const content=node('div','scene-object-hover-text');
          if(details){
            const list=node('dl','token-avatar-details');
            for(const [key,value] of details)list.append(node('dt','',key),node('dd','',value));
            content.append(list);
          }
          if(msg.text)content.append(node('div','',msg.text));
          this.tooltip.append(content);
        }
        this.tooltip.hidden=!msg.text&&!details;
        const avatar=!msg.media&&msg.avatarFallback&&tokenId?this.characterAvatarKey(tokenId):'';
        if(msg.media||avatar){
          const img=node('img');
          img.alt=avatar?'Аватар персонажа':tokenId?'Артворк персонажа':'Описание объекта';
          const show=()=>{
            if(tokenId)this.tooltip.prepend(img);
            else this.tooltip.append(img);
            this.tooltip.hidden=false;
            if(this.last)this.position(this.last.x,this.last.y);
          };
          if(avatar)this.hoverMedia.showBlob(img,signal=>this.loadAvatar(avatar,signal),show);
          else this.hoverMedia.show(msg.media,img,320,show);
        }
      }
      if(this.last&&!this.tooltip.hidden)this.position(this.last.x,this.last.y);
      return true;
    }
    if(msg.type==='objectImage'){if(msg.sceneId===this.context()&&!this.seenImages.has(msg.executionId)){if(msg.executionId){this.seenImages.add(msg.executionId);if(this.seenImages.size>128)this.seenImages.delete(this.seenImages.values().next().value);}if(this.dialog.open){if(this.imageQueue.length<8)this.imageQueue.push({...msg.media,reactionText:msg.text||''});}else this.showImage({...msg.media,reactionText:msg.text||''});}return true;}return false;
  }
  showImage(media){this.dialog.replaceChildren();const frame=node('div','scene-object-result-frame'),img=node('img');img.alt='Изображение результата действия';const status=node('span','scene-object-image-status','Загрузка изображения…');const close=button('×',()=>this.closeImage(),'scene-object-result-close subtle');close.setAttribute('aria-label','Закрыть');close.title='Закрыть';frame.append(close,status,img);if(media.reactionText)frame.append(node('div','scene-object-result-caption',media.reactionText));this.dialog.append(frame);this.dialog.showModal();this.resultMedia.show(media,img,1536,()=>status.remove(),e=>{status.textContent=e.message;});}
  closeImage(){this.resultMedia.clear();if(this.dialog.open)this.dialog.close();const next=this.imageQueue.shift();if(next)this.showImage(next);}
  reset(){this.alt=false;this.last=null;this.hovered=null;this.onHover?.('');this.hideHover();this.imageQueue=[];this.resultMedia.clear();if(this.dialog.open)this.dialog.close();}
}
