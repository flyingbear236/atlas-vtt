import {btn,esc,ib,icon} from './bestiary-layout.js';
import {WorkPanel,portrait,emptyState,selectOptions} from './bestiary-generation.js';
import {tokenAvatarDetails} from '../characters/appearance.js';

const reasons={manual_confirmation:'Портрет задан вручную',missing_resource:'Внешность недоступна',incompatible:'Наряд не подходит',no_alternative:'Нет другого варианта'};
const pageSize=12;
export class Wardrobe extends WorkPanel {
 constructor(p,entries,quick=false){
  super(p,quick);
  this.people=new Map(entries.map(e=>[e.id,e]));
  this.ids=[...this.people.keys()];this.index=0;this.group=this.ids.length>1;
  this.original=new Map();this.targets=new Map();this.looks=new Map();
  this.offset=0;this.filter='';
  if(!quick)this.show(this.header('Примерочная')+emptyState('Загрузка…'));
  this.init(quick).catch(e=>{this.error(e);this.close();});
 }
 get id(){return this.ids[this.index];}
 get current(){return this.targets.get(this.id);}
 get record(){return this.current.visual.appearance;}
 async init(quick){
  if(this.ids.length>512)throw Error('Выберите до 512 персонажей');
  await this.api.pages({op:'wardrobe',ids:this.ids},page=>{
   for(const t of page.items)this.original.set(t.characterId,t);
   return this.active;
  });
  if(!this.active)return;
  this.targets=new Map(this.original);
  if(quick){
   await this.change({mode:'outfit'});
   if(this.active&&this.ready().length)return this.apply();
   if(this.active)this.close();
  }else await this.catalogue();
 }
 ready(){return [...this.targets.values()].filter(t=>t.status==='ready').map(t=>t.characterId);}
 async catalogue(){
  const rev=this.request=(this.request||0)+1;
  const outfit=this.record?.outfit;
  const request={op:'outfits',ids:[this.id],previewId:this.previewId};
  const page=await this.api.query({...request,filter:{profession:this.filter},offset:this.offset,limit:pageSize});
  if(!this.active||rev!==this.request)return;
  const list=page.outfits||[];
  let worn=list.find(o=>o.id===outfit);
  if(outfit&&!worn)worn=(await this.api.query({...request,filter:{outfit},limit:1})).outfits?.[0];
  if(!this.active||rev!==this.request)return;
  this.page=page;this.worn=worn;
  this.render();
 }
 face(id){
  const v=this.targets.get(id).visual;
  return portrait(this.looks.get(id)||{...this.people.get(id),appearance:v.appearance});
 }
 render(){
  const n=this.ids.length,p=this.people.get(this.id),t=this.current,look=this.record;
  const start=Math.min(Math.max(0,n-5),Math.max(0,this.index-2));
  const strip=n<2?'':'<div class="row">'+ib('prev','back','Предыдущий')+'<div class="bc-mini spacer">'+this.ids.slice(start,start+5).map((id,i)=>btn('target',this.face(id),'bc-face','data-i="'+(start+i)+'" aria-pressed="'+(id===this.id)+'" title="'+esc(this.people.get(id).name)+'"')).join('')+'</div>'+ib('next','forward','Следующий')+'</div>';
  const colors=(this.worn?.palettes||[]).map((pal,i)=>btn('color',Object.values(pal.colors).slice(0,5).filter(c=>/^#[0-9a-f]{3,8}$/i.test(c)).map(c=>'<i style="background:'+c+'"></i>').join(''),'bc-color','aria-pressed="'+(pal.id===look.choices.palette?.id)+'" aria-label="Палитра '+(i+1)+'" data-palette="'+esc(pal.id)+'"')).join('');
  const profession=selectOptions([{id:'',name:'Все типажи'},...this.page.professions||[]],this.filter);
  const items=(this.page.outfits||[]).map(o=>btn('wear',portrait(o)+'<span>'+esc(o.name)+'</span>','bc-outfit','data-outfit="'+esc(o.id)+'" aria-pressed="'+(o.id===look?.outfit)+'" '+(!o.compatible?'disabled':'') )).join('');
  const desc=tokenAvatarDetails({appearance:look})?.slice(0,3).map(([,v])=>v).join(' · ');
  if(!this.body){
   this.show(this.header('Примерочная'+(n>1?' · '+n:''),btn('reset','Вернуть исходное','quiet'))+
    '<div class="bc-scroll stack"></div><div class="bc-foot stack"><small class="muted">Меняется только внешний вид. Игровые признаки и вещи сохранятся.</small><div class="row">'+btn('leave','Отмена','quiet')+btn('apply','Применить','primary spacer')+'</div></div>');
   this.body=this.root.querySelector('.bc-scroll');
  }
  this.root.querySelector('[data-act=apply]').disabled=!this.ready().length;
  const content=document.createElement('div');
  content.innerHTML=strip+'<div class="row"><div class="bc-portrait">'+this.face(this.id)+'</div><div class="spacer stack"><strong>'+esc(p.name)+'</strong><small>'+esc(desc)+'</small><b>'+esc(this.worn?.name)+'</b>'+
   btn('outfit',icon('roll')+' Сменить наряд')+btn('accessories',icon('roll')+' Аксессуары','quiet')+'</div></div>'+
   (n>1?'<label class="row"><input type="checkbox" name="group" '+(this.group?'checked':'')+'>Подбирать для всей группы · '+n+'</label>':'')+
   (reasons[t.status]?'<p class="muted">'+reasons[t.status]+'</p>':'')+
   (t.visual.auto?btn('auto','Вернуть одежду по типажу','quiet'):'')+
   (t.visual.generated&&t.manual?.assetId?btn('restore','Вернуть заданный портрет','quiet'):'')+
   '<div class="row bc-palette">'+colors+ib('palette','roll','Другая расцветка')+'</div>'+
   '<div class="row bc-more"><b class="spacer">Подобрать вручную</b><select aria-label="Типаж">'+profession+'</select></div>'+
   '<div class="bc-outfits">'+items+'</div>'+
   (this.page.total>pageSize?'<div class="row">'+ib('earlier','back','Предыдущие наряды',this.offset?'':'disabled')+'<span class="spacer">'+(this.offset+1)+'–'+Math.min(this.offset+pageSize,this.page.total)+' из '+this.page.total+'</span>'+ib('later','forward','Следующие наряды',this.offset+pageSize<this.page.total?'':'disabled')+'</div>':'');
  // Keep the loaded thumbnails and scroll position while the new look loads.
  const prior=new Map([...this.body.querySelectorAll('img[data-asset]')].map(img=>[img.dataset.asset,img]));
  const top=this.body.scrollTop;
  for(const img of content.querySelectorAll('img[data-asset]')){
   const old=prior.get(img.dataset.asset);
   if(old){img.replaceWith(old);prior.delete(img.dataset.asset);}
  }
  this.body.replaceChildren(...content.childNodes);this.body.scrollTop=top;this.sync();
  const all=this.root.querySelector('[name=group]');if(all)all.onchange=()=>this.group=all.checked;
  this.root.querySelector('select').onchange=e=>{this.filter=e.target.value;this.offset=0;this.act('page');};
 }
 async change(change){
  let ids=this.group?this.ids:[this.id];
  if(change.palette)ids=ids.filter(id=>this.targets.get(id).visual.appearance?.outfit===this.record?.outfit);
  const manual=ids.filter(id=>this.targets.get(id).status==='manual_confirmation');
  let replaceManual=false;
  if(manual.length&&change.mode!=='restore'){
   replaceManual=!!await this.p.actions.dialog('Заменить заданный портрет?', '<p>Заданный вручную портрет будет сохранён. Его можно вернуть в примерочной.</p>','Использовать генерацию');
   if(!this.active)return;
   if(!replaceManual)ids=ids.filter(id=>!manual.includes(id));
  }
  if(!ids.length)return;
  const page=await this.api.query({op:'try',previewId:this.previewId,ids,replaceManual,change,limit:64});
  if(!this.active)return this.api.cancel(page.previewId);
  this.previewId=page.previewId;
  const items=page.items;
  for(let offset=64;offset<page.total&&this.active;offset+=64){
   const data=await this.api.query({op:'page',previewId:this.previewId,offset,limit:64});items.push(...data.items);
  }
  if(!this.active)return;
  let missed=0;
  for(const item of items){
   const id=item.characterId;
   this.targets.set(id,item);
   if(item.status==='ready'){
    const {visual:v}=item;
    this.looks.set(id,{appearance:v.appearance,avatarAssetId:v.generated?'':item.manual?.assetId});
   }else{this.looks.delete(id);missed++;}
  }
  if(missed)this.o.toast('Без изменений · '+missed);
  if(!this.background)this.o.repaint();
 }
 async apply(){
  const ids=this.ready();if(!ids.length)return;
  await this.submit('wardrobeApply',{generation:{ids,previewId:this.previewId}});
  if(!this.active)return;
  this.previewId=null;this.close();this.p.changed();
  this.o.toast('Наряд изменён · '+ids.length+' · Отмена Ctrl+Z');
 }
 async act(a,b){
  if(this.busy||!this.original.size)return;
  this.busy=true;
  try{
   if(a==='apply')return await this.apply();
   if(a==='reset'){
    this.api.cancel(this.previewId);this.previewId=undefined;
    this.targets=new Map(this.original);this.looks.clear();this.o.repaint();
   }else if(['target','prev','next'].includes(a)){
    this.index=a==='target'?+b.dataset.i:(this.index+this.ids.length+(a==='next'?1:-1))%this.ids.length;
   }else if(a==='earlier'||a==='later')this.offset+=a==='later'?pageSize:-pageSize;
   else if(a!=='page')await this.change(a==='wear'?{mode:'manual',outfit:b.dataset.outfit}:a==='color'?{mode:'palette',palette:b.dataset.palette}:{mode:a});
   if(this.active)await this.catalogue();
  }catch(e){this.error(e);}
  finally{this.busy=false;}
 }
}
