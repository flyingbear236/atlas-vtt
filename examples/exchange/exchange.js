'use strict';

// Вес хранится в сотых долях кг. Все затраты указаны за одну штуку.
const metrics = {
  weight:{label:'Вес',unit:'кг',scale:100},
  slots:{label:'Ячейки',unit:'яч.',scale:1},
  runes:{label:'Руны',unit:'рун.',scale:1},
  count:{label:'Количество',unit:'шт.',scale:1}
};
const catalog = {
  blade:{name:'Кинжал дуэлянта',art:4, weight:120,slots:2,runes:1},
  tonic:{name:'Зелье лечения',art:5, weight:30,slots:1},
  rope:{name:'Моток верёвки',art:6, weight:150,slots:2},
  cuff:{name:'Кожаный наруч',art:7, weight:80,slots:1},
  gold:{name:'Золото',art:8, weight:1,resource:true},
  gem:{name:'Аметисты',art:9, weight:20,runes:1,resource:true},
  scroll:{name:'Свиток тумана',art:10, weight:30,slots:1,runes:2},
  ring:{name:'Изумрудный перстень',art:11, weight:20,slots:1,runes:1},
  key:{name:'Ключ от башни',art:12, weight:10,slots:1},
  elixir:{name:'Эликсир маны',art:13, weight:40,slots:1,runes:1},
  axe:{name:'Секира стражи',art:14, weight:450,slots:3},
  herbs:{name:'Лечебные травы',art:15, weight:5,resource:true}
};
function scene() {
  return [
    {name:'Лира Вейл',role:'Ваш инвентарь',art:0,cap:{weight:800,slots:12,runes:4},
      stock:{blade:1,tonic:2,rope:1,cuff:1,gold:80}},
    {name:'Кай Ворон',role:'Игрок',art:1,cap:{weight:1200,slots:12,runes:14},
      stock:{ring:1,elixir:3,key:1,scroll:1,axe:1,gold:120,gem:6},
      mode:'trade',state:'loot',marked:true,private:new Set(['axe'])},
    {name:'Марек',role:'НИП · ГМ',art:2,cap:{weight:3000,slots:26,runes:18},
      stock:{tonic:8,elixir:5,scroll:2,gold:260,herbs:20,gem:6},
      mode:'trade',state:'normal',marked:false,private:new Set()},
    {name:'Старый сундук',role:'Объект',art:3,cap:{weight:2000,slots:16,runes:8},
      stock:{key:1,axe:1,rope:2,gold:72,herbs:9,gem:3},
      mode:'closed',state:'normal',marked:false,private:new Set(['key'])}
  ];
}
let actors, target, rules, active, filter, approved, delta;
const access = actor => actor.state==='normal' ? actor.mode : actor.state;
const modes = {loot:'Добыча',trade:'Торговля',closed:'Закрыто'};
const dimensions = () => Object.keys(actors[0].cap).filter(key => key!=='runes' || rules.runes);
const unitCost = (id,key) => key==='count' ? 1 : catalog[id][key] || 0;
const format = (key,n) => String(n/metrics[key].scale).replace('.',',');
const amount = (key,n) => `${format(key,n)} ${metrics[key].unit}`;
const limit = () => rules.limit + (rules.bonus ? metrics[rules.unit].scale : 0);
const partner = () => actors[target];
const owner = side => side ? partner() : actors[0];
const entries = () => Object.entries(delta);
const sign = side => side ? -1 : 1;
const quantity = (side,id) => (owner(side).stock[id] || 0) + sign(side)*(delta[id] || 0);
const ids = side => [...new Set([...Object.keys(delta),...Object.keys(owner(side).stock)])].filter(id => quantity(side,id)>0);
function used(side,key) {
  return ids(side).reduce((sum,id) => sum + quantity(side,id)*unitCost(id,key),0);
}
// Дельта положительна для добычи. Передача своих вещей не расширяет лимит.
function remaining() {
  return limit() - entries().reduce((sum,[id,n]) => sum + Math.max(n,0)*unitCost(id,rules.unit),0);
}
function blocked(side,id) {
  return side===1 && partner().marked && partner().private.has(id);
}
function allowance(side,id) {
  let max=quantity(side,id), reason='';
  function restrict(n,why) {
    if (n<max) { max=Math.max(0,n); reason=why; }
  }
  const returning=Math.max(0,sign(side)*(delta[id] || 0));
  if (blocked(side,id)) restrict(returning,'Владелец не отметил эту позицию');
  // В торговле полный рюкзак можно разгрузить встречным предложением.
  if (active==='loot') {
    const cost=unitCost(id,rules.unit);
    if (side && cost) restrict(returning+Math.floor(remaining()/cost),'Достигнут лимит добычи');
    for (const key of dimensions()) {
      const each=unitCost(id,key);
      if (!each) continue;
      const room=owner(1-side).cap[key]-used(1-side,key);
      restrict(Math.floor(room/each),`${owner(1-side).name} · ${metrics[key].label.toLowerCase()} — свободно ${amount(key,Math.max(0,room))}`);
    }
  }
  return {max,reason};
}
function issue() {
  if (active==='loot' && remaining()<0) return 'Превышен лимит добычи';
  for (const side of [0,1]) {
    for (const key of dimensions()) {
      const extra=used(side,key)-owner(side).cap[key];
      if (extra>0) return `${owner(side).name} · лишние ${amount(key,extra)}`;
    }
  }
  return '';
}
function clearOffer() {
  delta={};
  approved=[false,false];
}
function move(side,id,n) {
  if (!active || !Number.isInteger(n) || n<=0 || n>allowance(side,id).max) return false;
  const next=(delta[id] || 0)-sign(side)*n;
  if (next) delta[id]=next;
  else delete delta[id];
  approved=[false,false];
  return true;
}
function commit() {
  if (!active || active!==access(partner()) || !entries().length || issue()) return false;
  if (active==='trade' && !approved.every(Boolean)) return false;
  for (const side of [0,1]) {
    for (const [id,n] of entries()) {
      const stock=owner(side).stock;
      stock[id]=(stock[id] || 0)+sign(side)*n;
      if (!stock[id]) delete stock[id];
    }
  }
  clearOffer();
  active=null;
  return true;
}

const $ = selector => document.querySelector(selector);
const $$ = selector => document.querySelectorAll(selector);
const paths = {
  swap:'M3 8h17l-5-5m6 13H4l5 5',
  bag:'M8 7 6 3h12l-2 4M8 7c-2 3-6 7-5 11 1 4 17 4 18 0 1-4-3-8-5-11H8Zm-1 0h10m-5 0 3 4',
  lock:'M6 10V8a6 6 0 0 1 12 0v2M5 10h14q2 0 2 2v8q0 2-2 2H5q-2 0-2-2v-8q0-2 2-2Zm7 5v2',
  sliders:'M3 7h6m4 0h8M3 17h10m4 0h4M9 4h4v6H9zm4 10h4v6h-4z',
  reset:'M3 11a9 9 0 1 1 2 7M3 4v7h7',
  close:'m6 6 12 12M6 18 18 6',
  search:'M18 10.5A7.5 7.5 0 1 1 3 10.5a7.5 7.5 0 0 1 15 0Zm-2 5.5 5 5',
  bookmark:'M6 3h12v18l-6-4-6 4z',
  down:'m6 9 6 6 6-6',
  weight:'M9 5a3 3 0 1 0 6 0 3 3 0 0 0-6 0ZM6 8h12l3 13H3Z',
  slots:'M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z',
  runes:'m12 2 8 10-8 10-8-10Zm0 5v10',
  left:'M20 12H4m7-7-7 7 7 7',
  right:'M4 12h16m-7-7 7 7-7 7',
  undo:'M3 10h11a6 6 0 0 1 0 12h-2M9 4l-6 6 6 6',
  check:'m4 12 5 5L20 6',
  spark:'m10 4 2.4 6.6L19 13l-6.6 2.4L10 22l-2.4-6.6L1 13l6.6-2.4ZM19 2v6m-3-3h6',
  list:'M8 6h13M8 12h13M8 18h13M3 6h.5M3 12h.5M3 18h.5',
  clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0ZM12 6v6l4 2'
};
const icon = key => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${paths[key]}"/></svg>`;
const art = ({art},avatar=false) => `<span aria-hidden="true" class="art${avatar?' avatar':''}" style="--x:${art%4*100/3}%;--y:${Math.floor(art/4)*100/3}%"></span>`;
const popup=$('#popup'), panel=$('#window'), lobby=$('#lobby'), search=$('#search');
let noticeTimer;
function notify(text) {
  clearTimeout(noticeTimer);
  $('#notice').textContent=text;
  noticeTimer=setTimeout(() => $('#notice').textContent='',3200);
}
function show(heading,html) {
  $('#heading').textContent=heading;
  $('#content').innerHTML=html;
  popup.showModal();
}
function cost(id,n=1,per=false) {
  const values=dimensions().filter(key => unitCost(id,key)).map(key =>
    `<span title="${metrics[key].label}">${icon(key)}${amount(key,unitCost(id,key)*n)}</span>`);
  return `<span class="cost row">${values.join('')}${per?'<em>за шт.</em>':''}</span>`;
}
function bar(n,max,segments=false) {
  const width=max>0?Math.min(100,Math.max(0,n*100/max)):0;
  return `<div class="track${segments?' segments':''}" style="--unit:${100/(max || 1)}%"><i style="width:${width}%"></i></div>`;
}
function meter(side,key) {
  const n=used(side,key), max=owner(side).cap[key], label=metrics[key].label;
  return `<div class="meter ${n>max?'over':n===max?'full':''}" title="${label} · ${n>max?'Перебор':'Свободно'} ${amount(key,Math.abs(max-n))}">
    <div class="row">${icon(key)}<span class="label">${label}</span>
    <span class="value"><b>${format(key,n)}</b> / ${format(key,max)}${key==='weight'?' кг':''}</span></div>
    ${bar(n,max,key==='slots')}</div>`;
}
function description(actor) {
  if (actor.state==='loot') return `${actor.role} · ${actor.art===3?'Взломан':'Без сознания'}`;
  if (actor.state==='closed') return `${actor.role} · ${actor.art===3?'Заперт':'Под защитой'}`;
  return actor.role;
}
function item(side,id) {
  const obj=catalog[id], n=quantity(side,id), change=(delta[id] || 0)*sign(side);
  const locked=blocked(side,id) && change<=0;
  const verb=locked?'Не отмечено владельцем':change>0?'Вернуть':side?'Взять':'Передать';
  const action=locked?'lock':change>0?'undo':side?'left':'right';
  const label=`${verb} · ${obj.name}${n>1 && !locked?' · Shift + клик — максимум':''}`;
  return `<button class="item${locked?' locked':''}${change?' changed':''}" data-id="${id}" title="${label}">
    ${art(obj)}<span class="grow"><span class="item-name">${obj.name}</span>${cost(id,1,n>1)}</span>
    ${n>1?`<span class="qty">×${n}</span>`:''}
    ${change?`<span class="change${change<0?' minus':''}">${change>0?'+':''}${change}</span>`:''}
    <span class="direction" ${change>0?'data-undo title="Отменить перенос"':''}>${icon(action)}</span></button>`;
}
function drawLists() {
  const query=search.value.trim().toLowerCase();
  $$('.list').forEach((list,side) => {
    const inventory=ids(side);
    const matches=inventory.filter(id => (filter==='all' || filter===(catalog[id].resource?'resource':'item'))
      && catalog[id].name.toLowerCase().includes(query));
    list.innerHTML=matches.map(id => item(side,id)).join('') || `<p class="empty">${inventory.length?'Ничего не найдено':'Инвентарь пуст'}</p>`;
  });
  $$('[data-filter]').forEach(button => button.setAttribute('aria-pressed',String(filter===button.dataset.filter)));
}
function drawBags() {
  $$('.bag').forEach((bag,side) => {
    const actor=owner(side);
    bag.querySelector('.owner').innerHTML=`<div class="row who">${art(actor,true)}
      <div><small>${description(actor)}</small><h2>${actor.name}</h2></div></div>
      <div class="meters">${dimensions().map(key => meter(side,key)).join('')}</div>`;
  });
  drawLists();
  drawActions();
}

function drawActions() {
  const footer=$('footer'), changes=entries(), warning=issue();
  const disabled=!changes.length || warning ? 'disabled' : '';
  const review=`<button class="changes" data-action="review" title="Посмотреть и отменить изменения" ${changes.length?'':'disabled'}>
    ${icon('list')}<span>Изменения</span> ${changes.length}</button>`;
  footer.className=`row ${active}`;
  if (active==='loot') {
    const total=limit(), left=remaining(), someIn=changes.some(([,n]) => n>0), someOut=changes.some(([,n]) => n<0);
    const verb=someOut ? someIn?'Обменять':'Передать' : 'Забрать';
    footer.innerHTML=`<div class="budget" title="Лимит за один раз · ${metrics[rules.unit].label}">
      <div class="row">Осталось взять <span><b>${format(rules.unit,Math.max(0,left))}</b> / ${amount(rules.unit,total)}</span></div>
      ${bar(left,total,total<=20 && rules.unit!=='weight' && total>0)}</div>
      ${rules.bonus?`<button class="row bonus" data-action="rules" title="Базовый лимит ${amount(rules.unit,rules.limit)} + 1 за способность «Ловкие руки»">${icon('spark')}<span>Ловкие руки +1</span></button>`:''}
      ${review}<button data-action="finish" class="primary" ${disabled}>${icon('check')}${verb}</button>`;
  } else {
    const role=target===1?'игрока':'ГМ';
    const labels=['Подтвердить',`За ${role}`];
    const approvals=labels.map((label,side) => `<button data-action="approve" data-side="${side}" aria-pressed="${approved[side]}"
      title="${approved[side]?'Снять подтверждение':side?`Подтвердить за ${role}`:'Подтвердить свою часть обмена'}"
      class="${approved[side]?'ready':side?'outline':'primary'}" ${disabled}>
      ${approved[side]?icon('check')+(side?partner().name:'Вы готовы'):label}</button>`);
    const status=approved.some(Boolean)?`Ждём ${approved[0]?role:'вас'}`:'Нужны оба подтверждения';
    footer.innerHTML=`<span class="${warning?'warn':'hint'}">${warning || status}</span>${review}${approvals.join('')}`;
  }
}
function review() {
  const rows=entries().map(([id,n]) => `<div class="row summary">
    ${art(catalog[id])}<div class="grow">${catalog[id].name}<small>${n>0?'Получаете':`Передаёте · ${partner().name}`}</small></div>
    <span class="qty">×${Math.abs(n)}</span>
    <button class="square" title="Отменить перенос" aria-label="Отменить · ${catalog[id].name}" data-action="remove" data-id="${id}">${icon('undo')}</button>
  </div>`).join('');
  show('Изменения инвентарей',`${rows}<div class="actions row">
    <button data-action="clear">Отменить всё</button><button class="primary" data-action="dismiss">Готово</button></div>`);
}
function finish() {
  const wasTrade=active==='trade';
  const summary=entries().map(([id,n]) => `${catalog[id].name} ${n>0?'+':''}${n}`).join(' · ');
  if (!commit()) return;
  drawScene(wasTrade?'Обмен завершён':'Инвентарь обновлён',summary);
}
function transfer(side,id,n) {
  const reset=approved.some(Boolean);
  if (!move(side,id,n)) return;
  popup.close();
  drawBags();
  $$('.list')[1-side].scrollTop=0;
  if (reset) notify('Состав обмена изменился. Подтвердите его заново.');
}
function undoChange(id) {
  const n=delta[id], side=n>0?0:1;
  const {max,reason}=allowance(side,id);
  if (max<Math.abs(n)) { popup.close(); notify(reason); return; }
  transfer(side,id,Math.abs(n));
}
function choose(side,id,all=false) {
  const {max,reason}=allowance(side,id);
  if (!max) { notify(reason); return; }
  const available=quantity(side,id);
  if (available===1 || all) { transfer(side,id,all?max:1); return; }
  const obj=catalog[id], verb=side?'Взять':'Передать';
  show(obj.name,`<form id="quantity">
    <div class="row">${art(obj)}<div>${owner(side).name} → ${owner(1-side).name}${cost(id,1,true)}</div></div>
    <div class="row stepper">
      <button type="button" value="-1" aria-label="Уменьшить">−</button>
      <input id="number" aria-label="Количество" type="number" required min="1" max="${max}" value="1">
      <button type="button" value="1" aria-label="Увеличить">+</button>
      <button type="button" value="max">Макс.</button>
    </div>
    <input id="range" type="range" aria-label="Количество для переноса" min="1" max="${max}" value="1" ${max===1?'disabled':''}>
    <div id="total"></div><p class="hint">Доступно ${max} из ${available}${reason?` · ${reason}`:''}</p>
    <div class="actions row"><button type="button" data-action="dismiss">Отмена</button><button class="primary">${verb}</button></div>
  </form>`);
  const input=$('#number'), slider=$('#range');
  function update(n) {
    input.value=slider.value=n;
    $('#total').innerHTML=cost(id,n);
  }
  input.oninput=() => {
    if (input.validity.valid) update(input.valueAsNumber);
    else $('#total').textContent=`Укажите целое число от 1 до ${max}`;
  };
  slider.oninput=() => update(+slider.value);
  for (const button of $$('.stepper button')) button.onclick=() =>
    update(button.value==='max'?max:Math.max(1,Math.min(max,Number(input.value)+Number(button.value))));
  $('#quantity').onsubmit=e => { e.preventDefault(); transfer(side,id,input.valueAsNumber); };
  update(1);
  input.focus();
  input.select();
}

// Время отсчитывается от отправки. Перерисовка окна не продлевает запрос.
const invites=new Map(), tray=$('#requests');
let timer;
function tick() {
  for (const [id,request] of invites) {
    const ms=request.until-Date.now(), seconds=Math.ceil(ms/1000);
    if (seconds<=0) { withdraw(id); continue; }
    request.card.style.setProperty('--time',ms/request.duration);
    request.card.querySelector('time').textContent=`${Math.floor(seconds/60)}:${String(seconds%60).padStart(2,'0')}`;
  }
}
function positionTray() {
  const pending=$('#pending');
  pending.hidden=!active || !invites.size;
  pending.innerHTML=`${icon('clock')}${invites.size}`;
  if (active) {
    $('main').append(tray);
    tray.hidden=pending.hidden || pending.getAttribute('aria-expanded')!=='true';
  } else {
    lobby.append(tray);
    tray.hidden=false;
    pending.setAttribute('aria-expanded','false');
  }
}
function invite(id) {
  const actor=actors[id];
  if (access(actor)!=='trade' || invites.has(id)) return;
  const card=document.createElement('article');
  card.className='surface request';
  card.dataset.actor=id;
  card.innerHTML=`<div class="row">${art(actor,true)}
    <div class="grow"><b>${actor.name}</b><small>Запрос отправлен</small></div><time aria-live="off"></time>
    <button class="square" data-action="withdraw" title="Отозвать запрос" aria-label="Отозвать запрос">${icon('close')}</button></div>
    <div class="row actions"><button data-action="withdraw">Отклонить</button>
      <button data-action="accept" class="primary">Принять за ${id===1?'игрока':'ГМ'}</button></div>`;
  const duration=rules.seconds*1000;
  invites.set(id,{card,until:Date.now()+duration,duration});
  tray.append(card);
  tick();
  if (!timer) timer=setInterval(tick,500);
  drawContacts();
  positionTray();
}
function withdraw(id) {
  invites.get(id)?.card.remove();
  invites.delete(id);
  if (!invites.size) {
    clearInterval(timer);
    timer=null;
    $('#pending').setAttribute('aria-expanded','false');
  }
  const inviteButton=$(`#contacts [data-actor="${id}"] [data-action="invite"]`);
  if (inviteButton) { inviteButton.disabled=false; inviteButton.textContent='Предложить'; }
  positionTray();
}
function respond(id,accept) {
  const request=invites.get(id);
  if (!request) return;
  withdraw(id);
  if (!accept || access(actors[id])!=='trade' || Date.now()>=request.until) return;
  enter(id,true);
}
function contact(actor,select=false) {
  const id=actor.art, mode=access(actor);
  const action=select?'target':mode==='trade'?'invite':'open';
  const waiting=action==='invite' && invites.has(id);
  const label=select?modes[mode]:waiting?'Отправлено':mode==='trade'?'Предложить':'Открыть';
  return `<div class="row contact" data-actor="${id}">${art(actor,true)}
    <div class="grow"><b>${actor.name}</b><small>${description(actor)}</small></div>
    <button data-action="${action}" class="${select?'outline':'primary'}" ${waiting?'disabled':''}>${label}</button></div>`;
}
function drawContacts(title,summary) {
  const actor=partner(), mode=access(actor);
  const available=mode==='trade'?[actor,...actors.slice(1).filter(a => a!==actor && access(a)==='trade')]:[actor];
  const heading={loot:'Добыча',trade:'Предложить обмен',closed:'Инвентарь закрыт'};
  const hint={
    loot:'Можно брать добычу без подтверждения владельца.',
    trade:'Инвентари откроются, когда вторая сторона примет запрос.',
    closed:`${actor.name} · ${description(actor)}. У вас нет доступа к содержимому.`
  };
  $('#contacts').innerHTML=`<h2 class="row">${icon(mode==='closed'?'lock':mode==='trade'?'swap':'bag')}${title || heading[mode]}</h2>
    <p class="hint">${summary || hint[mode]}</p>
    ${mode==='closed'?'<div class="actions row"><button class="outline" data-action="targets">Сменить цель</button></div>':available.map(a => contact(a)).join('')}`;
}
function drawScene(title,summary) {
  $('#target').innerHTML=`${art(partner(),true)}${partner().name}${icon('down')}`;
  $$('[data-mode]').forEach(button => button.setAttribute('aria-pressed',String(access(partner())===button.dataset.mode)));
  panel.hidden=!active;
  lobby.hidden=!!active;
  if (active) {
    $('#title').innerHTML=icon(active==='trade'?'swap':'bag')+modes[active];
    $('#policy').hidden=!partner().marked;
    drawBags();
    clampWindow();
  } else drawContacts(title,summary);
  positionTray();
}
function enter(id,accepted=false) {
  target=id;
  clearOffer();
  filter='all';
  search.value='';
  setSearch(false);
  $$('.list').forEach(list => list.scrollTop=0);
  $('#pending').setAttribute('aria-expanded','false');
  const mode=access(partner());
  active=mode==='loot' || (accepted && mode==='trade') ? mode : null;
  drawScene();
}

function capacityFields() {
  const headers=[0,1].map(side => `<b>${owner(side).name}</b>`).join('');
  const rows=Object.keys(actors[0].cap).map(key => {
    const {label,scale}=metrics[key];
    const inputs=[0,1].map(side => {
      const actor=owner(side);
      const load=Object.entries(actor.stock).reduce((sum,[id,n]) => sum+n*unitCost(id,key),0);
      const min=Math.max(1,load);
      return `<input type="number" required data-cap="${key}" data-side="${side}" aria-label="${actor.name} · ${label}"
        min="${min/scale}" max="9999" step="${1/scale}" value="${Math.max(min,actor.cap[key])/scale}">`;
    });
    return `<span>${label}${key==='weight'?', кг':''}</span>${inputs.join('')}`;
  });
  return `<span></span>${headers}${rows.join('')}`;
}
function settings() {
  const actor=partner();
  show('Правила макета',$('#options').innerHTML);
  const form=$('#content form'), fields=form.elements;
  $('legend').textContent=actor.name;
  if (target===3) {
    fields.state.options[1].textContent='Взломан → добыча';
    fields.state.options[2].textContent='Заперт → закрыто';
  }
  fields.mode.value=actor.mode;
  fields.state.value=actor.state;
  fields.marked.checked=actor.marked;
  fields.runes.checked=rules.runes;
  fields.bonus.checked=rules.bonus;
  fields.limit.value=rules.limit/metrics[rules.unit].scale;
  fields.unit.value=rules.unit;
  fields.seconds.value=rules.seconds;
  function showUnit() {
    const key=fields.unit.value;
    fields.limit.step=1/metrics[key].scale;
    $('#boost').textContent=`+1 ${metrics[key].unit}`;
  }
  fields.unit.onchange=showUnit;
  showUnit();
  $('#capacity').innerHTML=capacityFields();
  $('#marks').innerHTML=Object.keys(actor.stock).map(id => `<label>
    <input type="checkbox" value="${id}" ${actor.private.has(id)?'':'checked'}>${catalog[id].name}</label>`).join('');
  form.onsubmit=e => {
    e.preventDefault();
    const previous=access(actor);
    actor.mode=fields.mode.value;
    actor.state=fields.state.value;
    actor.marked=fields.marked.checked;
    for (const box of $$('#marks input')) {
      if (box.checked) actor.private.delete(box.value);
      else actor.private.add(box.value);
    }
    const unit=fields.unit.value;
    rules={unit,limit:Math.round(fields.limit.valueAsNumber*metrics[unit].scale),
      bonus:fields.bonus.checked,runes:fields.runes.checked,seconds:fields.seconds.valueAsNumber};
    for (const input of $$('#capacity input')) {
      const key=input.dataset.cap;
      owner(+input.dataset.side).cap[key]=Math.round(input.valueAsNumber*metrics[key].scale);
    }
    popup.close();
    if (previous!==access(actor)) {
      if (invites.has(target)) withdraw(target);
      enter(target);
      return;
    }
    if (active) {
      approved=[false,false];
      if (entries().some(([id,n]) => n>0 && blocked(1,id)) || (active==='loot' && issue())) {
        clearOffer();
        notify('Перенос отменён из-за новых ограничений');
      }
    }
    drawScene();
  };
}
function setMode(mode) {
  const actor=partner();
  if (mode===access(actor) && (mode!=='loot' || active)) return;
  if (invites.has(target)) withdraw(target);
  actor.mode=mode;
  actor.state='normal';
  enter(target);
}
function setSearch(visible) {
  search.hidden=!visible;
  $('#find').setAttribute('aria-expanded',String(visible));
  if (visible) search.focus();
  else search.value='';
}
function closeExchange() {
  active=null;
  clearOffer();
  drawScene();
}
function reset() {
  for (const id of invites.keys()) withdraw(id);
  actors=scene();
  rules={unit:'weight',limit:200,bonus:true,runes:false,seconds:60};
  centerWindow();
  enter(1);
  // При первом открытии показываем пример ещё не подтверждённого переноса.
  move(1,'ring',1);
  drawBags();
}
function selectTarget() {
  show('Выбрать цель',actors.slice(1).map(a => contact(a,true)).join(''));
}

// Для мыши тянется вся строка. На сенсорном экране текст оставляет прокрутку списку.
const stage=$('main');
let drag=null;
function centerWindow() {
  panel.classList.remove('moved');
  panel.style.left=panel.style.top='';
}
function place(x,y,width,height) {
  panel.classList.add('moved');
  panel.style.left=`${Math.max(0,Math.min(x,stage.clientWidth-width))}px`;
  panel.style.top=`${Math.max(0,Math.min(y,stage.clientHeight-height))}px`;
}
function clampWindow() {
  if (!panel.hidden && panel.style.left) place(panel.offsetLeft,panel.offsetTop,panel.offsetWidth,panel.offsetHeight);
}
function stopDrag() {
  if (!drag) return;
  drag.ghost?.remove();
  drag.destination?.classList.remove('drop','denied');
  if (panel.hasPointerCapture(drag.pointer)) panel.releasePointerCapture(drag.pointer);
  drag=null;
}
panel.addEventListener('pointerdown',e => {
  if (!e.isPrimary || e.button!==0 || drag) return;
  const item=e.target.closest('.item');
  const start={pointer:e.pointerId,x:e.clientX,y:e.clientY};
  if (item) {
    if (item.classList.contains('locked') || (e.pointerType==='touch' && !e.target.closest('.art'))) return;
    const side=Number(item.closest('.bag').dataset.side);
    drag={...start,id:item.dataset.id,side,destination:$$('.bag')[1-side]};
  } else if (e.target.closest('.titlebar') && !e.target.closest('button')) {
    const rect=panel.getBoundingClientRect(), parent=stage.getBoundingClientRect();
    drag={...start,left:rect.left-parent.left,top:rect.top-parent.top,width:rect.width,height:rect.height};
  } else return;
  // Сохраняем обычный клик до преодоления порога перетаскивания.
  if (!item) panel.setPointerCapture(e.pointerId);
});
document.addEventListener('pointermove',e => {
  if (!drag || e.pointerId!==drag.pointer) return;
  const dx=e.clientX-drag.x, dy=e.clientY-drag.y;
  if (!drag.id) {
    place(drag.left+dx,drag.top+dy,drag.width,drag.height);
    return;
  }
  if (!drag.ghost) {
    if (Math.hypot(dx,dy)<6) return;
    panel.setPointerCapture(e.pointerId);
    const obj=catalog[drag.id];
    const {max,reason}=allowance(drag.side,drag.id);
    const dest=drag.destination;
    dest.style.setProperty('--drop-top',`${dest.querySelector('.owner').offsetHeight+6}px`);
    dest.dataset.drop=max?`Перенести · ${owner(1-drag.side).name}${max>1?' · до '+max+' шт.':''}`:reason;
    dest.classList.toggle('denied',!max);
    drag.ghost=document.createElement('div');
    drag.ghost.className='ghost row';
    drag.ghost.innerHTML=art(obj)+obj.name;
    document.body.append(drag.ghost);
    drag.destination.classList.add('drop');
  }
  drag.ghost.style.left=`${e.clientX}px`;
  drag.ghost.style.top=`${e.clientY}px`;
});
document.addEventListener('pointerup',e => {
  if (!drag || e.pointerId!==drag.pointer) return;
  const {id,side,ghost,destination}=drag;
  const inside=ghost && destination.contains(document.elementFromPoint(e.clientX,e.clientY));
  stopDrag();
  if (inside) choose(side,id,e.shiftKey);
});
document.addEventListener('pointercancel',stopDrag);
window.addEventListener('blur',stopDrag);
window.addEventListener('resize',clampWindow);
new ResizeObserver(clampWindow).observe(panel);
$('.titlebar').ondblclick=e => {
  if (!e.target.closest('button')) centerWindow();
};

for (const node of $$('[data-icon]')) node.insertAdjacentHTML('afterbegin',icon(node.dataset.icon));
for (const button of $$('[data-mode]')) button.onclick=() => setMode(button.dataset.mode);
for (const button of $$('[data-filter]')) button.onclick=() => {
  filter=button.dataset.filter;
  drawLists();
};
$('#rules').onclick=settings;
$('#reset').onclick=reset;
$('#target').onclick=selectTarget;
$('#close').onclick=closeExchange;
$('#find').onclick=() => { setSearch(search.hidden); drawLists(); };
search.oninput=drawLists;
$('#pending').onclick=e => {
  e.currentTarget.setAttribute('aria-expanded',String(tray.hidden));
  positionTray();
};
$('.popup-head button').onclick=() => popup.close();
$('#bags').onclick=e => {
  const row=e.target.closest('.item');
  if (!row) return;
  if (e.target.closest('[data-undo]')) undoChange(row.dataset.id);
  else choose(+row.closest('.bag').dataset.side,row.dataset.id,e.shiftKey);
};
document.addEventListener('keydown',e => {
  if (popup.open || e.key!=='Escape') return;
  if (drag) stopDrag();
  else if (active && !tray.hidden) $('#pending').click();
  else if (active && !search.hidden) { setSearch(false); drawLists(); }
  else if (active) closeExchange();
});
document.addEventListener('click',e => {
  const button=e.target.closest('[data-action]');
  if (!button) return;
  const id=Number(button.closest('[data-actor]')?.dataset.actor);
  switch (button.dataset.action) {
    case 'dismiss': popup.close(); break;
    case 'targets': selectTarget(); break;
    case 'target':
      popup.close();
      if (id!==target || !active) enter(id);
      break;
    case 'rules': settings(); break;
    case 'invite': invite(id); break;
    case 'accept': respond(id,true); break;
    case 'withdraw': respond(id,false); break;
    case 'open': enter(id); break;
    case 'review': review(); break;
    case 'clear': clearOffer(); popup.close(); drawBags(); break;
    case 'remove': undoChange(button.dataset.id); break;
    case 'approve': {
      const side=button.dataset.side;
      approved[side]=!approved[side];
      if (approved.every(Boolean)) finish();
      else drawActions();
      break;
    }
    case 'finish': finish(); break;
  }
});
reset();
