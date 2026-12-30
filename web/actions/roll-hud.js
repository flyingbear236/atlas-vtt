import {knownActionFormula} from './action-groups.js';
import {outcomeLines} from './action-outcomes.js';

const selection={best:'Берём лучший',worst:'Берём худший',replace:'Берём новый',original:'Оставлен исходный'};
const reasons={always:'По правилу проверки',loss:'После проигрыша',timeout:'Время истекло',unavailable:'Не хватает ресурса для переброса',protected:'Нет доступных для переброса костей',automatic:'Автоматический ход без добровольного переброса'};
const el=(tag,text,cls)=>{
 const node=document.createElement(tag);
 if(text!=null)node.textContent=text;
 if(cls)node.className=cls;
 return node;
};
const formula=side=>{
 const known=knownActionFormula(side);
 if(!known||known.partial)return '';
 return known.text.replace(/^d/,'1d').replace(/\b2d(\d+)k([hl])1\b/g,(_,sides,choice)=>
  `2d${sides}, берём ${choice==='h'?'большую':'меньшую'} кость`);
};
const personalFace=d=>d.assistance?.find(h=>h.effect==='choose_die')?.original??d.selected;
const helpLine=h=>{
 let outcome=h.value<0?'−'+Math.abs(h.value):'+'+h.value;
 if(h.effect==='choose_die'){
  const selected=h.original+(h.accepted-h.before);
  outcome=selected===h.original||selected===h.face?'Грани '+h.original+' и '+h.face+' · выбрана '+selected:
   'Замена '+h.original+' на '+h.face+' · принята вторая кость '+selected;
 }else if(h.effect==='best_total')outcome='Итог помощника '+h.value+(h.value>h.before?' · выше':' · сохранён исходный');
 return [h.helper||h.name,h.ability,h.early?'Заявлено заранее':h.automatic?'Автоматически':'',outcome,h.before+' → '+h.accepted,'Оплачено · '+cost(h.price)].filter(Boolean).join(' · ');
};
const math=d=>{
 if(d.info?.pool)return (d.info.faces?.length||0)+'d'+d.sides;
 if(d.assistance?.some(h=>h.effect==='best_total'&&h.value>h.before))return 'Лучший итог';
 const bonuses=(d.assistance||[]).filter(h=>h.effect==='bonus');
 if(d.selected+d.modifier+(d.bonus||0)+bonuses.reduce((sum,h)=>sum+h.value,0)!==d.total)return 'Принятый итог';
 return d.selected+(d.modifier<0?' − '+Math.abs(d.modifier):' + '+d.modifier)+(d.bonus?' + '+d.bonus:'')+bonuses.map(h=>h.value<0?' − '+Math.abs(h.value):' + '+h.value).join('');
};
const cost=c=>c?`${c.amount} ${c.name}`:'';
const author=name=>name==='server'?'Сервер':name;
const natural=info=>info?.faces?.length===2?info.faces.map((face,i)=>i+1===info.index?'['+face+']':String(face)).join(' / '):'';
const extraDice=info=>info?.extra?.map(d=>`к${d.sides} · ${d.results.join(', ')}`).join(' / ');
const bonusResult=d=>d.bonus?`Добавлена к${d.bonusSides} · ${d.bonus} · оплачено ${cost(d.bonusPaid)}`:
 d.bonusAnswer==='timeout'?'Время истекло · оставлен текущий итог':d.bonusAnswer==='keep'?'Оставлен текущий итог':'';

function poolGroups(info){
 let index=0;
 return info.pool.groups.filter(g=>g.count).map(group=>({...group,dice:Array.from({length:group.count},()=>{
  const number=++index;
  return {number,id:info.pool.id+'.'+number,face:info.faces[number-1],before:info.pool.before?.[number]};
 })}));
}

export function poolHistory(info){
 const groups=poolGroups(info);
 const lines=groups.map(g=>g.name+' · '+g.dice.map(d=>d.before?`№${d.number} · ${d.before} → ${d.face}`:d.face).join(', '));
 return [...(lines.length?lines:['Пустой пул']),...info.pool.summary||[],...info.pool.flags||[]];
}

export function checkHistory(check){
 const lines=[];
 for(const d of check.sides){
  if(d.info?.pool){
   lines.push([d.name,d.label,math(d)+' · итог '+d.total,author(d.by)].filter(Boolean).join(' · '),...poolHistory(d.info));
   if(d.mode)lines.push([reasons[d.reason],d.paid?'Переброс · оплачено '+cost(d.paid):selection[d.mode],author(d.retryBy)].filter(Boolean).join(' · '));
   continue;
  }
  lines.push(`${d.name} · ${d.label} · d${d.sides} · ${math(d)} = ${d.total}`+(d.by?' · '+author(d.by):''));
  if(natural(d.info))lines.push('Грани · '+natural(d.info));
  if(extraDice(d.info))lines.push('Кости в поправке · '+extraDice(d.info));
  if(d.mode)lines.push([reasons[d.reason],d.second?`${d.first} → ${d.second}`:'',
   d.info?.order&&d.info.replacedIndex?'Заменена кость №'+d.info.replacedIndex:selection[d.mode],
   d.second?'Принято '+personalFace(d):'',cost(d.paid),author(d.retryBy)].filter(Boolean).join(' · '));
  if(bonusResult(d))lines.push([bonusResult(d),author(d.bonusBy)].filter(Boolean).join(' · '));
  for(const h of d.assistance||[])lines.push(helpLine(h));
 }
 if(check.threshold!=null)lines.push('Сложность '+check.threshold);
 if(check.tie)lines.push('При равенстве выигрывает '+check.sides.find(s=>s.role===check.tie).name);
 if(check.winner)lines.push(check.winner==='threshold'?'Порог не достигнут':'Победа · '+check.sides.find(s=>s.role===check.winner).name);
 return lines;
}

// Keep the full calculation in history. The live result already shows the
// primary total and the outcome, which may differ from the check's name.
export function checkSummary(event){
 const rolls=event.namedRolls||[];
 const primary=event.roll?rolls.find(r=>r.check?.step&&r.check.step===event.roll.checkStep):
  rolls.findLast(r=>r.check);
 const die=primary?.check.sides[0],lines=[];
 for(const roll of rolls){
  if(!roll.check)continue;
  const {sides,threshold,winner}=roll.check;
  if(sides.length>1){
   lines.push(sides.map(s=>s.name+' '+s.total+(s.role===winner?' ✓':'')).join(' / '));
  }else if(roll!==primary){
   lines.push(roll.name+' · '+sides[0].total);
  }else if(!event.outcomes?.length&&!event.messages?.some(Boolean)){
   lines.push([die.name,roll.name&&'Проверка «'+roll.name+'»'].filter(Boolean).join(' · '));
  }
  if(threshold!=null)lines.push('Сложность '+threshold);
  for(const side of sides){
   const bonus=bonusResult(side);
   if(bonus)lines.push(bonus);
  }
 }
 const dice=die?.sides&&!die.info?.pool?'d'+die.sides:'';
 return {die,formula:die?[dice,natural(die.info),math(die)].filter(Boolean).join(' · '):'',lines};
}

function phase(name,how,total,tone=''){
 const row=el('div',null,'phase '+tone);
 row.append(el('span',name),el('small',how),el('b',total));
 return row;
}
function dicePair(d){
 const pair=el('div',null,'dicepair');
 const keep=personalFace(d)===d.first&&d.mode!=='replace';
 pair.append(el(keep?'b':'s',d.first),el('span',d.info?.order&&d.info.replacedIndex?'Заменена кость №'+d.info.replacedIndex:selection[d.mode]),el(keep?'s':'b',d.second));
 return pair;
}
function comparison(check,section,portrait){
 if(check.sides.length===1){
  const side=check.sides[0],d=side.result;
  if(check.threshold!=null)section.append(phase('Сложность','Нужно не меньше',check.threshold));
  if(d?.second)section.append(dicePair(d));
  if(d){
   section.append(phase(d.name+' · '+d.label,[natural(d.info),math(d)].filter(Boolean).join(' · '),d.total,'passed'));
   if(extraDice(d.info))section.append(el('div','Кости в поправке · '+extraDice(d.info),'compare'));
   if(bonusResult(d))section.append(el('div',bonusResult(d),'compare'));
  }
  else if(!side.requestId)section.append(phase(side.name,'',side.ready?'✓':'Ожидание'));
  return;
 }
 const vs=el('div',null,'versus');
 for(const side of check.sides){
  const d=side.result,preview=formula(side),won=check.winner===side.role;
  const card=el('div',null,'duelist'+(won?' won':!side.ready&&side.requestId?' active':''));
  const score=el('b',d?d.total:side.ready?'✓':preview.match(/d\d+/)?.[0]||'…');
  if(d?.second&&d.selected!==d.first)score.prepend(el('s',d.first+d.modifier));
  const detail=d?[natural(d.info),math(d),extraDice(d.info)].filter(Boolean).join(' · '):side.ready?'Бросок принят':preview||'Ждём броска';
  card.append(portrait(side),el('strong',side.name),el('small',side.label),score,el('small',detail));
  if(vs.childElementCount)vs.append(el('span','vs'));
  vs.append(card);
 }
 section.append(vs);
}
function cueFor(p,requests){
 if(p.turnPrompt)return p.turnPrompt==='reminder'?'Напоминание':'Обязательная проверка';
 if(p.check?.frozen||p.decision?.frozen)return 'Пауза';
 if(p.stepKind==='help')return p.help?.length?p.help[0].early?'До броска':'Ваше решение':'Ждём ответа';
 if(p.maneuver&&p.stepKind==='roll'&&p.canContinue)return p.stepId==='roll'?'Обязательная проверка':'Ваш бросок';
 if(p.maneuver)return p.canContinue?'Ваше решение':'Ждём ответа';
 if(p.decision)return p.canContinue?'Ваше решение':p.decision.role==='gm'?'Ждём решения ГМа':p.decision.role==='target'?'Ждём решения цели':'Ждём решения исполнителя';
 if(p.stepKind==='check'&&p.characterId&&p.check?.sides.length===1&&requests[0]?.role==='target')return 'Бросок цели';
 if(requests.length||p.canContinue)return p.stepKind==='reroll'?'Ваше решение':'Ваш бросок';
 const actor=p.rolls?.at(-1)?.check?.sides.find(side=>side.role==='actor');
 if(!p.check&&actor)return 'Ждём · '+actor.name;
 const waiting=p.check?.sides.filter(s=>!s.ready||s.choosing||s.role===p.check.retryRole);
 return waiting?.length===1?'Ждём · '+waiting[0].name:'Ожидание';
}
function poolRows(section,side,add,card){
 const d=side.result,info=d?.info;
 if(!info?.pool)return;
 const groups=poolGroups(info),interactive=!!side.requestId&&side.limit>0;
 const box=el('div',null,'pool');
 if(!groups.length)box.append(el('small','Пустой пул · бросков нет'));
 const buttons=[];
 for(const group of groups){
  const row=el('div',null,'pool-group');
  const label=group.name+(interactive&&!group.editable?' · без переброса':'');
  row.append(el('small',label));
  for(const die of group.dice){
   const enabled=interactive&&group.editable;
   const node=el(enabled?'button':'span',die.face,'pool-die');
   node.title=group.name+' · №'+die.number+' · '+die.face;
   if(die.before)node.prepend(el('s',die.before));
   if(enabled){
    node.type='button';
    node.setAttribute('aria-label',node.title);
    buttons.push([node,die.id]);
   }
   row.append(node);
  }
  box.append(row);
 }
 if(info.pool.summary?.length)box.append(el('div',info.pool.summary.join('   /   '),'compare'));
 const outcome=[...(info.pool.flags||[]),d.paid?'Переброс оплачен · '+cost(d.paid):d.mode==='original'&&d.reason==='always'?'Оставлен исходный результат':d.mode?reasons[d.reason]:null].filter(Boolean);
 if(outcome.length)box.append(el('strong',outcome.join(' · ')));
 if(interactive){
  const selected=card.picks.get(side.requestId);
  const choices=el('div',null,'choices'),counter=el('div',null,'compare');
  counter.setAttribute('aria-live','polite');
  const confirm=add(choices,'Перебросить','reroll',side.requestId);
  add(choices,'Оставить '+d.total,'keep',side.requestId,true);
  const update=()=>{
   for(const [button,id] of buttons){
    button.setAttribute('aria-pressed',String(selected.has(id)));
    button.disabled=card.busy||(!selected.has(id)&&selected.size>=side.limit);
   }
   confirm.disabled=card.busy||!selected.size;
   counter.textContent='Выбрано '+selected.size+' из '+side.limit+' · Цена · '+cost(side.cost);
  };
  for(const [button,id] of buttons)button.onclick=()=>{
   if(button.disabled)return;
   if(!selected.delete(id))selected.add(id);
   update();
  };
  update();
  box.append(el('p','Выберите кости. Новые грани заменят выбранные, даже если результат станет хуже.'),counter,choices);
 }
 section.append(box);
}

// Distinguish identically named tokens using the same number on the map.
function replyNumber(targets,index){
 return targets.some((other,i)=>i!==index&&other.name===targets[index].name)?'№'+(index+1):'';
}
function helpChoices(p,section,add){
 const offer=p.help?.[0];
 if(p.stepKind==='help'&&p.payment?.length)section.append(el('div','Оплачено · '+p.payment.map(cost).join(', '),'compare'));
 if(!offer){
  const roll=p.rolls?.at(-1);
  if(roll?.check){
   const side=roll.check.sides[0];
   section.append(el('h2','Итог зафиксирован'),phase(side.name,roll.check.winner===side.role?'Успех':'Неудача',roll.total),el('p','Ждём отдельного ответа цели. Без ответа действие продолжится.'));
  }else if(p.description)section.append(el('h2','Ждём решения о реакции'),el('p',p.description));
  else section.append(el('h2','Ждём решения о помощи'),el('p',p.check.onTimeout==='keep'?'Попытка оплачена. Без ответа останется прежняя кость.':'Без ответа проверка продолжится без помощи.'));
  return;
 }
 for(const h of p.help){
  const buttons=el('div',null,'choices');
  if(h.initiator){
   const reply=h.effect==='reply',delta=h.bonus<0?'−'+Math.abs(h.bonus):'+'+h.bonus;
   section.append(el('h2',h.name+(h.joined?' · заявлено':'')),el('p',h.initiator+' → '+h.helper+' · '+p.stepName));
   if(h.committed&&!p.payment?.length)section.append(el('div','Исходная попытка оплачена','compare'));
   const check=p.rolls?.at(-1)?.check;
   const reduce=h.effect==='reduce';
   if(!h.early)section.append(phase(reduce?p.stepName:h.target,reply?(check?.winner===check?.sides[0].role?'Итог · успех':'Итог · неудача'):'Предварительно',h.total));
   if(reduce&&h.alternativeTotal!=null)section.append(el('p','После реакции останется '+h.alternativeTotal+'. Без ответа останется '+h.total+'.'));
   section.append(el('p',h.description),el('div',cost(h.price)+' · '+(h.early?'Оплата только при срабатывании':reply?'Первый итог сохранится':'До фиксации итога'),'compare'));
   if(h.joined&&reply)section.append(el('p',h.targets?.length?'Цель · '+h.targets[0].name:'Цель недоступна. Можно отозвать заявку.'));
   if(h.skipOnly)section.append(el('p',reply&&!h.targets?.length?'Нет доступной цели или права на ответ.':'Решает владелец. ГМ может пропустить.'));
   if(h.requestId){
    if(h.joined)add(buttons,'Отозвать заявку','withdraw',h.requestId,true);
    else if(!h.skipOnly){
     if(reply){
      for(const [i,t] of (h.targets||[]).entries()){
       const name=[t.name,replyNumber(h.targets,i)].filter(Boolean).join(' ');
       add(buttons,(h.early?'Заявить':'Бросить')+' · '+name,(h.early?'join@':'accept@')+t.tokenId,h.requestId);
      }
     }else add(buttons,(h.early?'Заявить':'Применить')+' '+delta,h.early?'join':'accept',h.requestId);
    }
    if(!h.early&&h===p.help.at(-1))add(buttons,'Пропустить','skip',h.requestId,true);
   }
   section.append(buttons);
   continue;
  }
  const label=h.bonus?'Помочь · +'+h.bonus:'Бросить 1d'+h.sides;
  const heading=h.alternative?'Какую грань оставить?':h.early?h.joined?'Помощь заявлена':'Можно помочь до броска':h.bonus&&h.threshold!=null?'Не хватает '+(h.threshold-h.total)+' до успеха':h.name;
  section.append(el('h2',heading));
  if(!h.early)section.append(phase(h.target,h.threshold!=null?'Порог '+h.threshold:'Грань '+h.face,h.total));
  if(h.alternative){
   const next=h.alternativeTotal;
   section.append(phase('Новая кость','Грань '+h.alternative,next??'Недоступно'));
   if(next!=null&&h.alternativeSelected!==h.alternative)
    section.append(el('p','После замены по правилу проверки останется вторая кость · '+h.alternativeSelected+'.'));
   section.append(el('p',h.helper+' · оплачено '+cost(h.price)+'. Поправки остаются у проверяемого.'));
   if(h.requestId){
    if(!h.skipOnly)add(buttons,'Выбрать '+h.alternative+' · итог '+next,'replace',h.requestId);
    add(buttons,'Оставить '+h.face+' · итог '+h.total,'keep',h.requestId,true);
   }
  }else if(h.early){
   section.append(el('p',h.helper+' · '+h.name+' · '+cost(h.price)+'. '+(h.joined?'Резерв до броска. Оплата при броске.':h.target+' может бросить в любой момент.')));
   if(h.requestId)add(buttons,h.joined?'Отозвать помощь':label+' · '+h.target,h.joined?'withdraw':'join',h.requestId,h.joined);
  }else{
   const benefit=h.bonus?'Добавить '+h.bonus+' к итогу.':h.effect==='best_total'?'Останется лучший из двух итогов.':'После броска выберите исходную или новую грань.';
   section.append(el('p',h.helper+' · '+h.name+' · '+cost(h.price)+'. '+benefit));
   if(h.requestId){
    if(!h.skipOnly)add(buttons,label,'accept',h.requestId);
    if(h===p.help.at(-1))add(buttons,h.skipOnly?'Завершить без помощи':'Пропустить','skip',h.requestId,true);
   }
  }
  section.append(buttons);
 }
}
function content(p,section,add,portrait,card){
 if(p.stepKind==='help')return helpChoices(p,section,add);
 if(p.turnPrompt){
  section.append(el('h2',p.turnActor),el('small',p.turnPrompt==='initiative'?'Перед началом цикла':'Начало хода'));
  if(p.description)section.append(el('p',p.description));
  if(p.turnPrompt==='initiative'){
   section.append(el('p','Раунд ждёт всех оценок. ГМ может ввести итог в списке боя.'));
   if(p.canContinue)section.append(el('div',p.turnQuote?.length?'При броске · '+p.turnQuote.map(cost).join(', '):'Без затрат','compare'));
  }else if(p.turnQuote?.length)section.append(el('div','Цена · '+p.turnQuote.map(cost).join(', '),'compare'));
  if(p.reason)section.append(el('p',p.reason));
  if(p.canContinue){
   const choices=el('div',null,'choices');
   add(choices,p.turnPrompt!=='reminder'?['Бросить',formula(p)].filter(Boolean).join(' · '):'Решено за столом','','');
   section.append(choices);
  }else if(p.turnPrompt==='reminder')section.append(el('p','Решение отмечает ГМ.'));
  return;
 }
 const check=p.check,requests=check?.sides.filter(s=>s.requestId)||[];
 const duel=check?.sides.length===2,retry=p.stepKind==='reroll';
 const title=check?.bonusSides?'Добавить кость к итогу?':retry?'Изменить бросок?':duel?'Встречная проверка':p.stepName;
 section.append(el('h2',title));
 if(!check&&p.targetName)section.append(el('p','Цель · '+p.targetName));
 for(const roll of p.rolls||[]){
  if(roll.check){
   const sides=roll.check.sides.map(d=>({...d,result:d,tokenId:p.portraits?.[d.role]}));
   comparison({...roll.check,sides},section,portrait);
   for(const side of sides){
    if(sides.length>1&&side.info?.pool)section.append(el('b',side.name));
    poolRows(section,side,add,card);
    for(const h of side.assistance||[])section.append(el('div',helpLine(h),'compare'));
   }
   for(const d of sides)if(d.second)section.append(el('div',[selection[d.mode],cost(d.paid)].filter(Boolean).join(' · '),'compare'));
  }else{
   const calculation=roll.math?.replace(' +',' + ').replace(' -',' − ');
   section.append(phase(roll.name,[natural(roll.info),calculation].filter(Boolean).join(' · '),roll.total,'passed'));
   if(extraDice(roll.info))section.append(el('div','Кости в поправке · '+extraDice(roll.info),'compare'));
  }
 }
 if(check)comparison(check,section,portrait);
 for(const outcome of p.outcomes||[]){
  if(!outcome.message||outcome.message===p.message)continue;
  if(title===outcome.name||title?.startsWith(outcome.name+' · ')||p.rolls?.some(roll=>roll.name===outcome.name)){
   section.append(el('p',outcome.message));
  }else section.append(...outcomeLines(outcome));
 }
 if(p.payment?.length)section.append(el('div','Оплачено · '+p.payment.map(cost).join(', '),'compare'));
 if(p.description)section.append(el('p',p.description));
 if(!check&&p.threshold!=null)section.append(el('p','Нужно не меньше '+p.threshold+'.'));
 if(p.reason)section.append(el('p',p.reason));
 if(p.call?.count>1)section.append(el('small',`Выполнено ${p.call.done} из ${p.call.count}`));
 const choices=el('div',null,'choices');
 if(check)for(const side of check.sides){
  if(duel&&side.result?.info?.pool)section.append(el('b',side.name));
  poolRows(section,side,add,card);
 }
 if(check?.bonusSides){
  if(requests.length){
   const s=requests[0],d=s.result;
   section.append(el('p',`Бросок не удался. Дополнительная кость повысит итог. Цена · ${cost(check.cost)}.`));
   add(choices,'Добавить · 1d'+check.bonusSides,'bonus',s.requestId);
   add(choices,'Оставить '+d.total,'keep',s.requestId,true);
  }else section.append(el('p','Ждём решения о добавочной кости. Итог пока не определён.'));
 }else if(retry){
  if(requests.length&&!requests[0].limit){
   const s=requests[0],d=s.result;
   const other=check.sides.find(side=>side!==s)?.result;
   const difference=other&&other.total>d.total?'Проигрываете на '+(other.total-d.total)+'. ':'';
   section.append(el('p',difference+[selection[check.mode],check.cost?'Цена · '+cost(check.cost):''].filter(Boolean).join('. ')+'.'));
   add(choices,'Перебросить · 1d'+d.sides,'reroll',s.requestId);
   add(choices,'Оставить '+d.total,'keep',s.requestId,true);
  }else if(!requests.length)section.append(el('p','Ждём решения о перебросе. Итог пока не определён.'));
 }else if(check){
  if(duel){
   const tie=check.sides.find(s=>s.role===check.tie);
   section.append(el('p',requests.length?'Броски независимы. При равенстве выигрывает '+tie.name+'.':'Результаты откроются после двух бросков.'));
  }
  for(const s of requests){
   const label=!duel&&p.characterId&&s.role==='target'?'Бросить за цель':requests.length>1?s.name:s.label;
   add(choices,[label,formula(s)].filter(Boolean).join(' · '),'',s.requestId,requests.length>1);
  }
  if(p.canCancel)add(choices,'Отменить действие','','',true,true);
 }else if(p.maneuver?p.stepKind==='choice':p.decision){
  for(const [index,option] of (p.options||[]).entries()){
   const detail=[option.description,option.cost?.length?'Цена · '+option.cost.map(cost).join(', '):''].filter(Boolean).join(' ');
   if(detail)section.append(el('p',option.name+' · '+detail));
   add(choices,option.name,option.id,'',index>0);
  }
  if(p.canCancel)add(choices,'Прервать','','',true,true);
 }else if(p.canContinue){
  add(choices,p.maneuver&&p.stepKind==='roll'?p.stepName:['Бросить',formula(p)].filter(Boolean).join(' · '),'','');
  if(p.canCancel!==false)add(choices,'Прервать','','',true,true);
 }
 if(choices.childElementCount)section.append(choices);
 if(p.help?.length)helpChoices(p,section,add);
}

// Use only visible tokens and recipient-filtered card data, including the
// point submitted for a pending placement.
function mapLabels(p,portraits){
 if(p.decision?.point)return [{point:p.decision.point,text:'Место появления',color:'#f6f1e7'}];
 const targets=p.help?.find(h=>h.targets?.length>1)?.targets;
 if(targets){
  const marks=targets.map((t,i)=>({id:t.tokenId,text:replyNumber(targets,i),color:'#f6f1e7'})).filter(mark=>mark.text);
  if(marks.length)return marks;
 }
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
 if(!check&&value==null&&p.targetTokenId&&p.targetName)return [{id:p.targetTokenId,text:'Цель',color:'#f6f1e7'}];
 if(value==null)return [];
 const id=check?.sides[0].role==='target'?portraits?.target:p.targetTokenId||portraits?.target;
 return id?[{id,text:'Порог · '+value,color:'#f6f1e7'}]:[];
}

// Only workflows awaiting input own a card. Finished checks use the dice overlay.
export class RollHUD{
 constructor(parent,loadPortrait,redraw=()=>{}){
  this.root=el('div',null,'roll-hud');
  this.root.setAttribute('aria-label','Броски и решения');
  this.root.hidden=true;parent.insertBefore(this.root,parent.querySelector(':scope > .dice-total-overlay'));
  this.cards=new Map();this.resultMarks=new Set();this.loadPortrait=loadPortrait;this.redraw=redraw;
  this.mount=parent;
  globalThis.window?.addEventListener('resize',()=>{
   for(const card of this.cards.values()){
    if(card.position)this.placeCard(card,card.position.left,card.position.top);
   }
  });
 }
 startDrag(card,event){
  if(this.drag||event.button!==0||!event.target.closest('header')||event.target.closest('button'))return;
  const {clientX:x,clientY:y,pointerId:id}=event,rect=card.node.getBoundingClientRect();
  const drag={card,id,events:new AbortController()};
  this.drag=drag;
  card.node.classList.add('dragging');
  // Capture on the stable mount while this card moves out of the scrollable stack.
  this.mount.setPointerCapture(id);
  event.preventDefault();
  const options={signal:drag.events.signal};
  this.mount.addEventListener('pointermove',e=>{
   if(e.pointerId!==id)return;
   const dx=e.clientX-x,dy=e.clientY-y;
   if(!card.position){
    if(!dx&&!dy)return;
    card.position={left:rect.left,top:rect.top};
    card.node.classList.add('rollbox-floating');
    this.root.before(card.node);
    this.root.hidden=!this.root.childElementCount;
   }
   this.placeCard(card,rect.left+dx,rect.top+dy);
  },options);
  const finish=e=>{if(e.pointerId===id)this.finishDrag();};
  for(const name of ['pointerup','pointercancel','lostpointercapture'])this.mount.addEventListener(name,finish,options);
 }
 placeCard(card,left,top){
  const margin=8,{clientWidth,clientHeight}=document.documentElement;
  const {node,position}=card;
  position.left=Math.max(margin,Math.min(left,clientWidth-node.offsetWidth-margin));
  position.top=Math.max(margin,Math.min(top,clientHeight-node.offsetHeight-margin));
  node.style.translate=`${position.left}px ${position.top}px`;
 }
 finishDrag(){
  const drag=this.drag;
  if(!drag)return;
  this.drag=null;
  drag.events.abort();
  drag.card.node.classList.remove('dragging');
  if(this.mount.hasPointerCapture(drag.id))this.mount.releasePointerCapture(drag.id);
 }
 drawMap(ctx,tokens,visuals,floorId,visible){
  if(!this.cards.size&&!this.resultMarks.size)return;
  ctx.save();
  ctx.font='620 15px system-ui, sans-serif';ctx.textAlign='center';
  ctx.lineWidth=1;ctx.strokeStyle='#465054';
  for(const group of [this.cards,this.resultMarks])for(const card of group.values()){
   let previous;
   for(const mark of card.labels){
    const token=mark.point||tokens[mark.id],point=mark.point||visuals.get(mark.id)||token;
    if(!token||token.floorId!==floorId||!visible(point))continue;
    const width=Math.min(260,Math.max(mark.text.length*15*.56+23,45));
    const x=point.x;
    let y=point.y-32;
    if(mark.point){
     ctx.beginPath();ctx.arc(x,point.y,6,0,Math.PI*2);
     ctx.fillStyle=mark.color;ctx.fill();ctx.stroke();
    }else y=point.y-token.size/2-55;
    if(previous&&Math.abs(previous.x-x)<(previous.width+width)/2&&Math.abs(previous.y-y)<30)y-=32;
    previous={x,y,width};
    ctx.beginPath();ctx.roundRect(x-width/2,y-13.8,width,26.7,7);
    ctx.fillStyle='#151c20f5';ctx.fill();ctx.stroke();
    ctx.fillStyle=mark.color;ctx.fillText(mark.text,x,y+5.1,width-10);
   }
  }
  ctx.restore();
 }
 accepts(p){return !!p?.maneuver||!!p?.decision||['check','reroll','roll','help','turn-prompt'].includes(p?.stepKind);}
 reset(){
  this.resultMarks.clear();
  for(const card of this.cards.values())this.remove(card);
 }
 remove(card){
  if(this.drag?.card===card)this.finishDrag();
  card.abort?.abort();card.node.remove();
  this.cards.delete(card.id);this.root.hidden=!this.root.childElementCount;this.redraw();
 }
 fold(){
  const card=[...this.cards.values()].find(c=>!c.folded);
  if(!card)return false;
  card.folded=true;this.draw(card);return true;
 }
 render(rows,pending,send){
  for(const card of this.cards.values()){
   if(this.accepts(rows.get(card.id)))continue;
   this.remove(card);
  }
  for(const p of rows.values()){
   if(!this.accepts(p))continue;
   const card=this.ensure(p.id),busy=pending(p.id);
   if(p===card.p&&busy===card.busy)continue;
   if(p.check||!card.portraits)card.portraits={actor:p.actorTokenId,target:p.targetTokenId,...Object.fromEntries((p.check?.sides||[]).map(s=>[s.role,s.tokenId]))};
   if(card.p?.stepId!==p.stepId||card.p?.stepKind!==p.stepKind)card.folded=false;
   if(p!==card.p)card.receivedAt=performance.now();
   const offers=p.check?.sides.filter(s=>s.limit&&s.requestId);
   card.picks=offers?.length?new Map(offers.map(s=>[s.requestId,card.picks?.get(s.requestId)||new Set()])):null;
   Object.assign(card,{p,busy,send});this.draw(card);
  }
 }
 ensure(id){
  if(!this.cards.has(id)){
   const node=el('article',null,'rollbox');
   const card={id,node};
   node.onpointerdown=e=>this.startDrag(card,e);
   this.root.append(node);this.root.hidden=false;
   this.cards.set(id,card);
  }
  return this.cards.get(id);
 }
 markResult(event){
  const portraits=event.portraits||this.cards.get(event.workflowId||event.id)?.portraits;
  const labels=mapLabels({rolls:event.namedRolls},portraits);
  if(!labels.length)return;
  const marks={labels};
  this.resultMarks.add(marks);this.redraw();
  return ()=>{this.resultMarks.delete(marks);this.redraw();};
 }
 draw(card){
  card.abort?.abort();card.abort=new AbortController();
  const {signal}=card.abort;
  const {p,node,folded,busy}=card;
  card.labels=mapLabels(p,card.portraits);this.redraw();
  const header=el('header'),title=el('b',p.name),cue=el('small',cueFor(p,p.check?.sides.filter(s=>s.requestId)||[]));
  const toggle=el('button',folded?'⌄':'−');
  header.title='Перетащить карточку';title.title=p.name;toggle.type='button';
  toggle.title=folded?'Развернуть':'Свернуть без ответа';
  toggle.setAttribute('aria-label',toggle.title);
  toggle.setAttribute('aria-expanded',String(!folded));
  toggle.onclick=()=>{
   card.folded=!folded;this.draw(card);node.querySelector('button').focus({preventScroll:true});
  };
  header.append(title,cue,toggle);
  node.replaceChildren(header);
  if(folded)return;
  const section=el('section');
  const add=(choices,label,choice,request,quiet=false,cancel=false)=>{
   const button=el('button',label,quiet?'quiet':'primary');
   button.type='button';button.disabled=busy;
   button.onclick=()=>{
    if(signal.aborted||button.disabled)return;
    const ids=choice==='reroll'&&card.picks?.get(request);
    card.send(p,choice,request,cancel,ids?[...ids]:undefined);
   };
   choices.append(button);
   return button;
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
  content(p,section,add,portrait,card);
  if(p.check?.deadline||p.decision?.deadline){
   const c=p.decision||p.check,clock=el('div',null,'compare');
   const start=card.receivedAt;
   const tick=()=>{
    const seconds=Math.max(0,Math.ceil((c.deadline-c.serverTime-(performance.now()-start))/1000));
    const outcome=p.decision?(c.fallback||'Исход по умолчанию'):
     c.onTimeout==='skip'?'Пропуск без оплаты':c.onTimeout==='keep'?(c.bonusSides?'Оставить текущий итог':'Оставить исходный результат'):'Автоматический бросок';
    clock.textContent=c.frozen?'Время остановлено':outcome+' через '+seconds+' с';
    if(!seconds||c.frozen){clearInterval(timer);if(p.stepKind==='help'||p.maneuver)for(const button of section.querySelectorAll('button'))button.disabled=true;}
   };
   const timer=setInterval(tick,1000);tick();
   signal.addEventListener('abort',()=>clearInterval(timer),{once:true});
   section.append(clock);
  }
  node.append(section);
  if(card.position)this.placeCard(card,card.position.left,card.position.top);
 }
}
