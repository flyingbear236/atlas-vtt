import {knownActionFormula} from './action-groups.js';

const selection={best:'Берём лучший',worst:'Берём худший',replace:'Берём новый',original:'Оставлен исходный'};
const reasons={always:'По правилу проверки',loss:'После проигрыша',timeout:'Время истекло',unavailable:'Цена больше недоступна'};
const el=(tag,text,cls)=>{
 const node=document.createElement(tag);
 if(text!=null)node.textContent=text;
 if(cls)node.className=cls;
 return node;
};
const formula=side=>{
 const known=knownActionFormula(side);
 return known&&!known.partial?known.text.replace(/^d/,'1d'):'';
};
const math=d=>d.selected+(d.modifier<0?' − '+Math.abs(d.modifier):' + '+d.modifier);
const cost=c=>c?`${c.amount} ${c.name}`:'';
const author=name=>name==='server'?'Сервер':name;

export function checkHistory(check){
 const lines=[];
 for(const d of check.sides){
  lines.push(`${d.name} · ${d.label} · d${d.sides} · ${math(d)} = ${d.total}`+(d.by?' · '+author(d.by):''));
  if(d.mode)lines.push([reasons[d.reason],d.second?`${d.first} → ${d.second}`:'',selection[d.mode],d.second?'Принято '+d.selected:'',cost(d.paid),author(d.retryBy)].filter(Boolean).join(' · '));
 }
 if(check.threshold!=null)lines.push('Сложность '+check.threshold);
 if(check.tie)lines.push('При равенстве выигрывает '+check.sides.find(s=>s.role===check.tie).name);
 if(check.winner)lines.push(check.winner==='threshold'?'Порог не достигнут':'Победа · '+check.sides.find(s=>s.role===check.winner).name);
 return lines;
}

function phase(name,how,total,tone=''){
 const row=el('div',null,'phase '+tone);
 row.append(el('span',name),el('small',how),el('b',total));
 return row;
}
function dicePair(d){
 const pair=el('div',null,'dicepair');
 const keep=d.selected===d.first&&d.mode!=='replace';
 pair.append(el(keep?'b':'s',d.first),el('span',selection[d.mode]),el(keep?'s':'b',d.second));
 return pair;
}
function comparison(check,section,portrait){
 if(check.sides.length===1){
  const side=check.sides[0],d=side.result;
  if(check.threshold!=null)section.append(phase('Сложность','Нужно не меньше',check.threshold));
  if(d?.second)section.append(dicePair(d));
  if(d)section.append(phase(d.name+' · '+d.label,math(d),d.total,'passed'));
  else if(!side.requestId)section.append(phase(side.name,'',side.ready?'✓':'Ожидание'));
  return;
 }
 const vs=el('div',null,'versus');
 for(const side of check.sides){
  const d=side.result,preview=formula(side),won=check.winner===side.role;
  const card=el('div',null,'duelist'+(won?' won':!side.ready&&side.requestId?' active':''));
  const score=el('b',d?d.total:side.ready?'✓':preview.match(/d\d+/)?.[0]||'…');
  if(d?.second&&d.selected!==d.first)score.prepend(el('s',d.first+d.modifier));
  const detail=d?math(d):side.ready?'Бросок принят':preview||'Ждём броска';
  card.append(portrait(side),el('strong',side.name),el('small',side.label),score,el('small',detail));
  if(vs.childElementCount)vs.append(el('span','vs'));
  vs.append(card);
 }
 section.append(vs);
}
function cueFor(p,requests){
 if(p.resolved)return 'Итог';
 if(p.check?.frozen)return 'Пауза';
 if(requests.length||p.canContinue)return p.stepKind==='reroll'?'Ваше решение':'Ваш бросок';
 const actor=p.rolls?.at(-1)?.check?.sides.find(side=>side.role==='actor');
 if(!p.check&&actor)return 'Ждём · '+actor.name;
 const waiting=p.check?.sides.filter(s=>!s.ready||s.role===p.check.retryRole);
 return waiting?.length===1?'Ждём · '+waiting[0].name:'Ожидание';
}
function content(p,section,add,portrait){
 const check=p.check,requests=check?.sides.filter(s=>s.requestId)||[];
 const duel=check?.sides.length===2,retry=p.stepKind==='reroll';
 const title=p.resolved?p.stepName:retry?'Изменить бросок?':duel?'Встречная проверка':p.stepName;
 section.append(el('h2',title));
 for(const roll of p.rolls||[]){
  if(roll.check){
   const sides=roll.check.sides.map(d=>({...d,result:d,tokenId:p.portraits?.[d.role]}));
   comparison({...roll.check,sides},section,portrait);
   for(const d of sides)if(d.second)section.append(el('div',[selection[d.mode],cost(d.paid)].filter(Boolean).join(' · '),'compare'));
  }else section.append(phase(roll.name,roll.math?.replace(' +',' + ').replace(' -',' − '),roll.total,'passed'));
 }
 if(check)comparison(check,section,portrait);
 if(p.resolved){
  if(p.message)section.append(el('p',p.message));
  return;
 }
 if(p.payment?.length)section.append(el('div','Оплачено · '+p.payment.map(cost).join(', '),'compare'));
 if(p.description&&!retry)section.append(el('p',p.description));
 else if(p.threshold!=null)section.append(el('p','Нужно не меньше '+p.threshold+'.'));
 if(p.reason)section.append(el('p',p.reason));
 if(p.call)section.append(el('small',`Выполнено ${p.call.done} из ${p.call.count}`));
 const choices=el('div',null,'choices');
 if(retry){
  if(requests.length){
   const s=requests[0],d=s.result;
   const other=check.sides.find(side=>side!==s)?.result;
   const difference=other&&other.total>d.total?'Проигрываете на '+(other.total-d.total)+'. ':'';
   section.append(el('p',difference+[selection[check.mode],check.cost?'Цена · '+cost(check.cost):''].filter(Boolean).join('. ')+'.'));
   add(choices,'Перебросить · 1d'+d.sides,'reroll',s.requestId);
   add(choices,'Оставить '+d.total,'keep',s.requestId,true);
  }else section.append(el('p','Ждём решения о перебросе. Итог пока не определён.'));
 }else if(check){
  if(duel){
   const tie=check.sides.find(s=>s.role===check.tie);
   section.append(el('p',requests.length?'Броски независимы. При равенстве выигрывает '+tie.name+'.':'Результаты откроются после двух бросков.'));
  }
  for(const s of requests){
   const label=requests.length>1?s.name:s.label;
   add(choices,[label,formula(s)].filter(Boolean).join(' · '),'',s.requestId,requests.length>1);
  }
 }else if(p.canContinue){
  add(choices,['Бросить',formula(p)].filter(Boolean).join(' · '),'','');
  if(p.canCancel!==false)add(choices,'Прервать','','',true,true);
 }
 if(choices.childElementCount)section.append(choices);
 if(p.nextRoll)section.append(phase(p.nextRoll,formula({parts:p.nextParts}),'Условно','later'));
}

// Map labels use the approved SVG tag proportions. Their only data sources
// are visible tokens and the same recipient-filtered sides as the cards.
function mapLabels(p,portraits){
 const result=p.rolls?.findLast(r=>r.check)?.check;
 const check=p.check||result;
 if(check?.sides.length===2){
  return check.sides.flatMap(s=>{
   const die=p.check?s.result:s;
   if(!die&&!s.ready)return [];
   return [{id:s.tokenId||portraits?.[s.role],text:die?s.label+' · '+die.total:'Бросок принят',color:s.role==='actor'?'#98e2c4':'#d1b3ff'}];
  });
 }
 const value=check?.threshold??p.threshold;
 if(value==null)return [];
 const id=check?.sides[0].role==='target'?portraits?.target:p.targetTokenId||portraits?.target;
 return id?[{id,text:'Порог · '+value,color:'#f6f1e7'}]:[];
}

// One persistent card per workflow. Only completed announcements expire locally.
export class RollHUD{
 constructor(parent,loadPortrait,redraw=()=>{},openJournal){
  this.root=el('div',null,'roll-hud');
  this.root.setAttribute('aria-label','Броски и решения');
  this.root.hidden=true;parent.insertBefore(this.root,parent.querySelector(':scope > .dice-total-overlay'));
  this.cards=new Map();this.loadPortrait=loadPortrait;this.redraw=redraw;this.openJournal=openJournal;
 }
 drawMap(ctx,tokens,visuals,floorId,visible){
  if(!this.cards.size)return;
  ctx.save();
  ctx.font='620 15px system-ui, sans-serif';ctx.textAlign='center';
  ctx.lineWidth=1;ctx.strokeStyle='#465054';
  for(const card of this.cards.values()){
   let previous;
   for(const mark of card.labels){
    const token=tokens[mark.id],point=visuals.get(mark.id)||token;
    if(!token||token.floorId!==floorId||!visible(point))continue;
    const width=Math.min(260,Math.max(mark.text.length*15*.56+23,45));
    const x=point.x;
    let y=point.y-token.size/2-55;
    if(previous&&Math.abs(previous.x-x)<(previous.width+width)/2&&Math.abs(previous.y-y)<30)y-=32;
    previous={x,y,width};
    ctx.beginPath();ctx.roundRect(x-width/2,y-13.8,width,26.7,7);
    ctx.fillStyle='#151c20f5';ctx.fill();ctx.stroke();
    ctx.fillStyle=mark.color;ctx.fillText(mark.text,x,y+5.1,width-10);
   }
  }
  ctx.restore();
 }
 accepts(p){return ['check','reroll','roll'].includes(p?.stepKind);}
 reset(){
  for(const card of this.cards.values())this.remove(card);
 }
 remove(card){
  clearTimeout(card.timer);card.abort?.abort();card.node.remove();
  this.cards.delete(card.id);this.root.hidden=!this.cards.size;this.redraw();
 }
 fold(){
  const card=[...this.cards.values()].find(c=>!c.folded&&!c.p.resolved);
  if(!card)return false;
  card.folded=true;this.draw(card);return true;
 }
 render(rows,pending,send){
  for(const card of this.cards.values()){
   if(this.accepts(rows.get(card.id)))continue;
   if(card.result){
    if(card.p!==card.result){
     card.p=card.result;card.folded=false;this.draw(card);
    }
   }else this.remove(card);
  }
  for(const p of rows.values()){
   if(!this.accepts(p))continue;
   const card=this.ensure(p.id),busy=pending(p.id);
   if(p===card.p&&busy===card.busy)continue;
   if(p.check||!card.portraits)card.portraits={actor:p.actorTokenId,target:p.targetTokenId,...Object.fromEntries((p.check?.sides||[]).map(s=>[s.role,s.tokenId]))};
   if(card.p?.stepId!==p.stepId||card.p?.stepKind!==p.stepKind)card.folded=false;
   if(p!==card.p){
    card.receivedAt=performance.now();
    card.result=null;clearTimeout(card.timer);
   }
   Object.assign(card,{p,busy,send});this.draw(card);
  }
 }
 ensure(id){
  if(!this.cards.has(id)){
   const node=el('article',null,'rollbox');
   this.root.append(node);this.root.hidden=false;
   this.cards.set(id,{id,node});
  }
  return this.cards.get(id);
 }
 present(event){
  const id=event.workflowId||event.id;
  if(this.cards.get(id)?.p?.stepKind==='roll')return;
  const card=this.ensure(id);
  if(event.portraits)card.portraits=event.portraits;
  const title=event.outcomes?.at(-1)?.name||'Результат проверки';
  const result={id,name:event.actionName,stepName:title,resolved:true,rolls:event.namedRolls,portraits:card.portraits,message:event.messages?.filter(Boolean).join(' · ')};
  card.result=result;
  clearTimeout(card.timer);
  card.timer=setTimeout(()=>{
   if(card.p===result)this.remove(card);
   else card.result=null;
  },5000);
  if(!card.p||card.p.resolved){card.p=result;this.draw(card);}
 }
 draw(card){
  card.abort?.abort();card.abort=new AbortController();
  const {signal}=card.abort;
  const {p,node,folded,busy}=card;
  card.labels=mapLabels(p,card.portraits);this.redraw();
  const header=el('header'),title=el('b',p.name),cue=el('small',cueFor(p,p.check?.sides.filter(s=>s.requestId)||[]));
  const toggle=el('button',p.resolved?'×':folded?'⌄':'−');
  title.title=p.name;toggle.type='button';
  toggle.title=p.resolved?'Закрыть':folded?'Развернуть':'Свернуть без ответа';
  toggle.setAttribute('aria-label',toggle.title);
  if(!p.resolved)toggle.setAttribute('aria-expanded',String(!folded));
  toggle.onclick=()=>{
   if(p.resolved)return this.remove(card);
   card.folded=!folded;this.draw(card);node.querySelector('button').focus({preventScroll:true});
  };
  header.append(title,cue,toggle);
  node.replaceChildren(header);
  if(folded)return;
  const section=el('section');
  const add=(choices,label,choice,request,quiet=false,cancel=false)=>{
   const button=el('button',label,quiet?'quiet':'primary');
   button.type='button';button.disabled=busy;
   button.onclick=()=>{if(!signal.aborted)card.send(p,choice,request,cancel);};
   choices.append(button);
  };
  const portrait=side=>{
   const fallback=el('span',side.name.slice(0,1),'miniFace');
   const tokenId=side.tokenId||card.portraits?.[side.role];
   if(tokenId&&this.loadPortrait)this.loadPortrait(tokenId,signal).then(blob=>{
    if(!blob||signal.aborted)return;
    const image=el('img',null,'miniFace');image.alt='';
    const url=URL.createObjectURL(blob);
    signal.addEventListener('abort',()=>URL.revokeObjectURL(url),{once:true});
    image.onload=()=>fallback.replaceWith(image);image.src=url;
   }).catch(()=>{});
   return fallback;
  };
  content(p,section,add,portrait);
  if(p.resolved&&this.openJournal){
   const choices=el('div',null,'choices'),journal=el('button','В журнал','quiet');
   journal.type='button';journal.onclick=()=>{this.remove(card);this.openJournal();};
   choices.append(journal);section.append(choices);
  }
  if(p.check?.deadline){
   const c=p.check,clock=el('div',null,'compare');
   const start=card.receivedAt;
   const tick=()=>{
    const seconds=Math.max(0,Math.ceil((c.deadline-c.serverTime-(performance.now()-start))/1000));
    clock.textContent=c.frozen?'Время остановлено':(c.onTimeout==='keep'?'Оставить исходный результат':'Автоматический бросок')+' через '+seconds+' с';
    if(!seconds||c.frozen)clearInterval(timer);
   };
   const timer=setInterval(tick,1000);tick();
   signal.addEventListener('abort',()=>clearInterval(timer),{once:true});
   section.append(clock);
  }
  node.append(section);
 }
}
