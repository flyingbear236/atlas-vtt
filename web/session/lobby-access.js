import {byId, button, campaignAuthorization, copyText, escapeHTML as esc, icon, openDialog, options, popup, requestJSON, roleIcons, roleNames, searchField} from './lobby-ui.js';

export function invitationURL(address, session, token) {
  const origin = new URL(address);
  if (!['http:', 'https:'].includes(origin.protocol) || origin.username || origin.password) {
    throw new Error('Укажите HTTP- или HTTPS-адрес ATLAS');
  }
  const url = new URL('/', origin);
  url.searchParams.set('session', session);
  url.searchParams.set('invite', token);
  return url.href;
}

const check = (scope, value, label, active = false) =>
  `<input type="checkbox" data-${scope}="${esc(value)}" aria-label="${esc(label)}"${active ? ' checked' : ''}>`;
const date = value => value ? new Date(value * 1000).toLocaleDateString('ru-RU') : '—';
const matches = (value, query) => value.toLocaleLowerCase('ru').includes(query.trim().toLocaleLowerCase('ru'));
const tones = ['#e9b798','#a0c8b3','#9bb9e7','#d1b0e1','#d5c293'];

export function bindAccess({fetch, toast, changed, preview}) {
  const page = byId('atlasAdmin');
  const tabs = byId('atlasAccessTabs');
  const tools = byId('atlasAccessTools');
  const data = byId('atlasAccessData');
  const actions = byId('atlasAccessActions');
  const status = byId('atlasAccessStatus');
  const scroll = byId('atlasAccessScroll');
  const legend = byId('atlasAccessLegend');
  const pickedUsers = new Set(), pickedCamps = new Set(), pickedInvites = new Set();
  let campaigns = [], users = [], invites = [], legacy = new Map(), self = '', admin = false;
  let tab = 'matrix', q = '', qc = '', filter = '', only = false, busy = false, limit = 50;
  let generation = 0;
  let origin = location.origin;
  try { origin = localStorage.getItem('atlas-invitation-origin') || origin; } catch {}
  const auth = (path, body, headers) => requestJSON(fetch, `/api/auth/${path}`, body, headers);
  const campaign = id => campaigns.find(item => item.session === id);
  const user = id => users.find(item => item.id === id);
  const invite = id => invites.find(item => item.token === id);
  const manage = (item, operation, body = {}) => auth(`invitations?${new URLSearchParams({session:item.session})}`, {operation,...body}, campaignAuthorization(legacy.get(item.session) || item));
  const reset = () => { pickedUsers.clear(); pickedCamps.clear(); pickedInvites.clear(); only = false; };
  const toggle = (set, values, on) => { for (const id of values) on ? set.add(id) : set.delete(id); };
  const displayUsers = () => users.filter(item => matches(item.name,q) &&
    (!only || !pickedUsers.size || pickedUsers.has(item.id)) &&
    (!filter || (filter === 'admins' ? item.admin : filter === 'ordinary' ? !item.admin : !Object.keys(item.members).length)));
  const displayCamps = () => campaigns.filter(item => matches(item.name,qc) && (!only || !pickedCamps.size || pickedCamps.has(item.session)));
  const displayInvites = () => invites.filter(item => matches(`${campaign(item.session)?.name} ${item.label || ''} ${item.token}`,q) &&
    (!filter || filter === item.session) && (!only || pickedInvites.has(item.token)));

  async function load() {
    const revision = ++generation;
    status.textContent = 'Загрузка…';
    try {
      if (admin) {
        const model = await auth('admin', {operation:'list'});
        if (revision !== generation) return;
        ({accounts:users, campaigns, self} = model);
      }
      if (tab === 'inv') {
        let loaded;
        if (admin) {
          const result = await auth('admin',{operation:'invitations'});
          ({invitations:loaded,limit} = result);
        } else {
          loaded = [];
          for (const item of campaigns) {
            if (revision !== generation) return;
            const result = await manage(item,'list');
            limit = result.limit || limit;
            loaded.push(...result.invitations.map(value => ({...value,session:item.session})));
          }
        }
        if (revision !== generation) return;
        invites = loaded;
      }
      status.textContent = '';
    } catch (error) {
      if (revision === generation) status.textContent = error.message;
    }
    if (revision === generation) render();
  }

  function show(next = 'matrix', focus = '', {isAdmin = false, manageable = [], back} = {}) {
    admin = isAdmin;
    legacy = new Map(manageable.map(item => [item.session,item]));
    campaigns = manageable;
    users = [];
    invites = [];
    tab = admin ? next : 'inv';
    q = qc = filter = '';
    reset();
    if (focus && tab === 'inv') filter = focus;
    if (focus && tab === 'matrix') {
      pickedCamps.add(focus);
      only = true;
    }
    const returnScene = byId('atlasReturnScene');
    returnScene.hidden = !back;
    returnScene.onclick = back;
    scroll.scrollTop = scroll.scrollLeft = 0;
    render();
    void load();
  }

  function switchTab(next) {
    if (busy || next === tab) return;
    if (next === 'inv' || tab === 'inv') reset();
    tab = next;
    q = qc = filter = '';
    only = false;
    scroll.scrollTop = scroll.scrollLeft = 0;
    render();
    void load();
  }

  function render() {
    const choices = admin ? [['matrix','matrix','Доступ',''],['users','users','Аккаунты',users.length],['inv','mail','Приглашения',invites.length]] : [['inv','mail','Приглашения',invites.length]];
    tabs.innerHTML = choices.map(([id, image, name, count]) => button(
      name + (count === '' ? '' : `<span class="num">${count}</span>`), image, '', `data-tab="${id}" aria-selected="${tab === id}"`)).join('');
    tabs.querySelectorAll('button').forEach(control => { control.onclick = () => switchTab(control.dataset.tab); });
    const values = tab === 'inv' ? [['','Все кампании'],...campaigns.map(item => [item.session,item.name])] :
      [['','Все пользователи'],['admins','Администраторы'],['ordinary','Без прав администратора'],['free','Без кампаний']];
    tools.innerHTML = searchField(tab === 'inv' ? 'Поиск приглашений' : 'Поиск пользователей', 'data-search') +
      (tab === 'matrix' ? searchField('Поиск кампаний','data-campaign-search') : '') +
      `<select aria-label="Фильтр" data-filter>${options(values, filter)}</select><div class="right">
       ${tab === 'matrix' ? button('Все кампании','map','quiet','data-all-camps') : ''}
       ${button('Только выбранные','filter','quiet','id="atlasJust"')}
       ${button('Сбросить','close','quiet','data-reset')}</div>`;
    const query = tools.querySelector('[data-search]');
    query.value = q;
    query.oninput = () => { q = query.value; draw(); };
    const worldQuery = tools.querySelector('[data-campaign-search]');
    if (worldQuery) {
      worldQuery.value = qc;
      worldQuery.oninput = () => { qc = worldQuery.value; draw(); };
      tools.querySelector('[data-all-camps]').onclick = () => {
        const ids = displayCamps().map(item => item.session);
        toggle(pickedCamps,ids,!ids.every(id => pickedCamps.has(id)));
        draw();
      };
    }
    tools.querySelector('[data-filter]').onchange = event => {
      filter = event.target.value;
      draw();
    };
    tools.querySelector('[data-reset]').onclick = () => {
      q = qc = filter = '';
      reset();
      render();
    };
    byId('atlasJust').onclick = () => { only = !only; draw(); };
    byId('atlasInviteAdd').disabled = busy || !campaigns.length;
    draw();
  }

  function person(item) {
    return `<div class="userline"><label>${check('user',item.id,item.name,pickedUsers.has(item.id))}
      <span class="initial" style="--t:${tones[users.indexOf(item)%tones.length]}">${esc(item.name.slice(0,1))}</span>
      <span class="text">${esc(item.name)}${item.id === self ? ' <small>· вы</small>' : ''}</span>
      ${item.admin && tab === 'matrix' ? `<span class="shield" title="Администратор">${icon('shield',16)}</span>` : ''}</label>
      ${button('','more','tiny',`data-user-menu="${esc(item.id)}" aria-label="Управление · ${esc(item.name)}"`)}</div>`;
  }

  function matrix(rows, columns, first) {
    const left = innerWidth < 761 ? 158 : innerWidth < 1100 ? 215 : 249;
    const width = innerWidth < 761 ? 146 : 161;
    return `<table class="matrix" style="min-width:${left + columns.length*width}px">
      <colgroup><col style="width:${left}px">${'<col>'.repeat(columns.length)}</colgroup>
      <thead><tr><th>${first}</th>${columns.map(item => `<th class="${pickedCamps.has(item.session) ? 'axis' : ''}"><label>${check('camp',item.session,item.name,pickedCamps.has(item.session))}${esc(item.name)}</label></th>`).join('')}</tr></thead>
      <tbody>${rows.map(item => {
        const selected = pickedUsers.has(item.id);
        return `<tr><td class="${selected ? 'axis' : ''}">${person(item)}</td>${columns.map(camp => {
          const role = item.members[camp.session] || 'none';
          const marked = pickedCamps.has(camp.session);
          return `<td class="${selected && marked ? 'hit' : selected || marked ? 'axis' : ''}">
            ${button((role === 'none' ? '—' : roleNames[role])+`<span class="arrow">${icon('down',13)}</span>`, role === 'none' ? '' : roleIcons[role], `cell role-${role}`,
            `data-cell="${esc(item.id)},${esc(camp.session)}" aria-label="${esc(`${item.name}, ${camp.name}, ${roleNames[role]}`)}"`)}</td>`;
        }).join('')}</tr>`;
      }).join('')}</tbody></table>`;
  }

  function userTable(rows, first) {
    return `<table class="compact atlas-accounts"><thead><tr><th>${first}</th><th>Администратор</th><th>Кампании</th><th>Пароль изменён</th></tr></thead>
      <tbody>${rows.map(item => `<tr><td>${person(item)}</td><td>${item.admin ? `<span class="pill">${icon('shield',16)}Да</span>` : '—'}</td>
      <td>${Object.keys(item.members).length}</td><td>${date(item.passwordChangedAt)}</td></tr>`).join('')}</tbody></table>`;
  }

  function inviteTable(rows, first) {
    return `<table class="compact atlas-invitations"><thead><tr><th>${first}</th><th>Кампания</th><th>Метка</th><th>Создание кампаний</th><th>Действует до</th><th></th></tr></thead>
      <tbody>${rows.map(item => `<tr><td><label class="check">${check('invite',item.token,'Выбрать приглашение',pickedInvites.has(item.token))}<code>№ ${esc(item.token.slice(-6))}</code></label></td>
      <td>${esc(campaign(item.session)?.name)}</td><td>${esc(item.label || '—')}</td><td>${check('allow',item.token,'Разрешить создавать кампании',item.canCreateCampaigns)}</td>
      <td>${date(item.expiresAt)}</td><td class="invite-actions">${button('Открыть','eye','little',`data-preview="${esc(item.token)}"`)} ${button('Копировать','copy','little',`data-copy="${esc(item.token)}"`)}</td></tr>`).join('')}</tbody></table>`;
  }

  function draw() {
    byId('atlasJust').setAttribute('aria-pressed',String(only));
    const rows = tab === 'inv' ? displayInvites() : displayUsers();
    const selection = tab === 'inv' ? pickedInvites : pickedUsers;
    const ids = rows.map(item => item.id || item.token);
    const first = `<div class="userline"><label>${check('all','', 'Выбрать все видимые строки')}${tab === 'inv' ? 'Приглашение' : 'Пользователь'}</label></div>`;
    data.innerHTML = rows.length ? (tab === 'matrix' ? matrix(rows, displayCamps(), first) : tab === 'users' ? userTable(rows, first) : inviteTable(rows, first)) :
      `<div class="empty"><b>${tab === 'inv' && !q && !only ? 'Активных приглашений пока нет' : 'Ничего не найдено'}</b></div>`;
    const all = data.querySelector('[data-all]');
    if (all) {
      all.checked = ids.every(id => selection.has(id));
      all.indeterminate = !all.checked && ids.some(id => selection.has(id));
      all.onchange = () => { toggle(selection,ids,all.checked); draw(); };
    }
    legend.innerHTML = tab === 'matrix' ? `<span class="role-gm">${icon('crown')}Ведущий</span><span class="role-player">${icon('user')}Игрок</span><span>— Без доступа</span><span>Выберите пользователей и кампании для массового изменения</span>` : '';
    const currentUsers = [...pickedUsers].map(user).filter(Boolean);
    const currentInvites = [...pickedInvites].map(invite).filter(Boolean);
    const currentCamps = [...pickedCamps].map(campaign).filter(Boolean);
    const commands = tab === 'inv' ? [
      ['copy','Копировать',() => copyInvites(currentInvites)], ['key','Сменить пароли',() => changeInvites(currentInvites,'rotate')],
      ['trash','Отозвать',() => changeInvites(currentInvites,'revoke'),'danger'],
    ] : tab === 'users' ? [
      ['key','Сменить пароли',() => passwords(currentUsers)], ['shield','Назначить администраторами',() => adminChange(currentUsers,true)],
      ['shield','Снять права',() => adminChange(currentUsers,false),'danger'],
    ] : Object.keys(roleNames).map(role => [roleIcons[role],role === 'none' ? 'Убрать доступ' : `Назначить: ${roleNames[role]}`,
      () => changeRoles(currentUsers,currentCamps,role),role === 'none' ? 'danger' : '']);
    const disabled = busy || (tab === 'inv' ? !currentInvites.length : !currentUsers.length || tab === 'matrix' && !currentCamps.length);
    actions.innerHTML = `<div><div class="scope">${tab === 'inv' ? `Приглашения · <span>${currentInvites.length}</span>` : `Пользователи · <span>${currentUsers.length}</span>${tab === 'matrix' ? ` / Кампании · <span>${currentCamps.length}</span>` : ''}`}</div>
      <small>${tab === 'matrix' ? 'Выбор строк и столбцов' : tab === 'inv' ? 'Действия с выбранными приглашениями' : 'Права действуют на всём сервере'}</small></div>
      <div class="right">${commands.map(([image,label,,classes]) => button(label,image,classes,disabled?'disabled':'')).join('')}</div>`;
    actions.querySelectorAll('button').forEach((control,i) => { control.onclick = commands[i][2]; });
  }

  data.onchange = event => {
    const control = event.target;
    const {user, camp, invite:token, allow, all} = control.dataset;
    if (all !== undefined) return;
    if (user) toggle(pickedUsers,[user],control.checked);
    if (camp) toggle(pickedCamps,[camp],control.checked);
    if (token) toggle(pickedInvites,[token],control.checked);
    if (allow) {
      const item = invite(allow);
      control.disabled = true;
      void run(async () => { await manage(campaign(item.session),'campaignCreation',{token:allow,canCreateCampaigns:control.checked}); }, 'Право сохранено').catch(error => { status.textContent = error.message; });
      return;
    }
    draw();
  };

  data.onclick = event => {
    const control = event.target.closest('button');
    if (!control || busy) return;
    const {cell,userMenu,preview:token,copy} = control.dataset;
    if (cell) {
      const [personID,campaignID] = cell.split(',');
      const person = user(personID), world = campaign(campaignID);
      popup(control, `${person.name} · ${world.name}`, Object.keys(roleNames).map(role =>
        [roleIcons[role],roleNames[role],() => changeRoles([person],[world],role,true),role === (person.members[world.session] || 'none') ? 'active' : '']));
    }
    if (userMenu) {
      const item = user(userMenu);
      popup(control,item.name,[
        ['matrix','Доступ к кампаниям',() => {
          reset();
          pickedUsers.add(item.id);
          tab = 'matrix'; q = qc = filter = ''; only = true;
          render();
        }],
        ['key','Сменить пароль',() => passwords([item])],
        ['shield',item.admin?'Снять права администратора':'Назначить администратором',() => adminChange([item],!item.admin)],
        ...(item.id === self ? [] : [['trash','Удалить аккаунт',() => deleteUser(item),'danger']]),
      ]);
    }
    if (token) {
      const item = invite(token);
      preview(item, campaign(item.session), invitationURL(origin,item.session,item.token));
    }
    if (copy) void copyInvites([invite(copy)]);
  };

  async function run(operation, message) {
    if (busy) throw new Error('Дождитесь сохранения предыдущего изменения');
    busy = true;
    render();
    try {
      await operation();
      if (message) toast(message);
    } finally {
      busy = false;
      await load();
    }
  }

  function changeRoles(people, worlds, role, single = false) {
    if (!people.length || !worlds.length) return;
    const existing = Object.fromEntries(Object.keys(roleNames).map(role => [role,0]));
    for (const item of people) for (const world of worlds) existing[item.members[world.session] || 'none']++;
    const kept = role === 'player' && !single ? existing.gm : 0;
    const changes = people.length*worlds.length - existing[role] - kept;
    if (!changes && !kept) { toast('Выбранные роли уже установлены'); return; }
    const action = role === 'none' ? 'Убрать доступ' : role === 'gm' ? 'Назначить ведущим' : 'Назначить игроком';
    openDialog(action+'?', `<dl><dt>Пользователи</dt><dd>${people.map(item => esc(item.name)).join(', ')}</dd><dt>Кампании</dt><dd>${worlds.map(item=>esc(item.name)).join(', ')}</dd></dl>
      <div class="summary">${Object.entries(existing).filter(([previous,n]) => n && previous !== role).map(([previous,n]) => `<p>${roleNames[previous]} → ${roleNames[role]} · ${n}</p>`).join('')}</div>
      ${kept ? '<label class="check"><input type="checkbox" name="downgrade">Также понизить действующих ведущих до игрока</label>' : ''}<small data-count></small>`, {
      submit:role === 'none' ? action : 'Применить', danger:role === 'none',
      ready: form => {
        const drawCount = () => {
          const count = changes + (form.elements.downgrade?.checked ? kept : 0);
          form.querySelector('[data-count]').textContent = `Изменится ячеек — ${count} из ${people.length*worlds.length}.`;
          form.querySelector('[type=submit]').disabled = !count;
        };
        if (kept) form.elements.downgrade.onchange = drawCount;
        drawCount();
      },
      onSubmit: form => run(async () => {
        await auth('admin',{operation:'accessBatch',accounts:people.map(u=>u.id),sessions:worlds.map(c=>c.session),role,downgrade:single||!!form.elements.downgrade?.checked});
        if (!single) reset();
        await changed();
      },'Доступ сохранён'),
    });
  }

  function adminChange(people, enabled) {
    const targets = people.filter(item => item.admin !== enabled);
    if (!targets.length) { toast('Права уже соответствуют выбору'); return; }
    openDialog(enabled ? 'Выдать права администратора?' : 'Снять права администратора?',
      `<div class="summary">${targets.map(item => esc(item.name)).join(', ')}</div><p class="notice">Права действуют на всём сервере и позволяют управлять аккаунтами других пользователей.</p>`, {
      submit:enabled ? 'Выдать права' : 'Снять права', danger:!enabled,
      onSubmit: () => run(async () => {
        await auth('admin',{operation:'adminBatch', accounts:targets.map(u=>u.id),admin:enabled});
        reset();
        await changed();
      },'Права обновлены'),
    });
  }

  function deleteUser(item) {
    openDialog(`Удалить аккаунт «${item.name}»?`, '<p>Пользователь потеряет доступ ко всем кампаниям.</p>', {
      submit:'Удалить', danger:true,
      onSubmit: () => run(async () => {
        await auth('admin',{operation:'delete',account:item.id});
        pickedUsers.delete(item.id);
        await changed();
      },'Аккаунт удалён'),
    });
  }

  function passwords(people) {
    if (people.length > 16) { toast('Выберите до 16 аккаунтов для смены паролей'); return; }
    const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789';
    const generate = () => Array.from(crypto.getRandomValues(new Uint8Array(20)), n => alphabet[n % alphabet.length]).join('');
    openDialog(people.length === 1 ? 'Сменить пароль' : 'Сменить пароли', people.map((item,i) =>
      `<label class="field">${esc(item.name)}<input name="password${i}" value="${generate()}" required maxlength="80" spellcheck="false" autocomplete="off"></label>`).join('') +
      `<div class="flex">${button('Сгенерировать','reset','','data-generate')}${button('Копировать','copy','','data-password-copy')}</div><p class="muted">Скопируйте новые пароли и передайте их пользователям.</p>`, {
      submit:'Сменить пароль',
      ready(form) {
        form.querySelector('[data-generate]').onclick = () => people.forEach((_,i) => { form.elements[`password${i}`].value = generate(); });
        form.querySelector('[data-password-copy]').onclick = async () => {
          const content = people.map((item,i) => `${item.name} — ${form.elements[`password${i}`].value}`).join('\n');
          try { await navigator.clipboard.writeText(content); toast('Скопировано'); }
          catch { form.elements.password0.select(); toast('Скопируйте пароли из полей'); }
        };
      },
      onSubmit: form => run(async () => {
        await auth('admin',{operation:'password',accounts:people.map(u=>u.id),passwords:Object.fromEntries(people.map((u,i) => [u.id,form.elements[`password${i}`].value]))});
        reset();
      },'Пароли обновлены'),
    });
  }

  function buildInvitations(forced) {
    const selected = forced ? new Set([forced]) : tab === 'matrix' ? pickedCamps : new Set(filter ? [filter] : []);
    openDialog('Создать приглашения',`<div><div class="flex"><b>Кампании</b><div class="right">${button('Выбрать все','','link','data-pick-all')}</div></div>
      <div class="pick">${campaigns.map(item => `<label class="check">${check('pick',item.session,item.name,selected.has(item.session))}${esc(item.name)}</label>`).join('')}</div></div>
      <label class="field">Сколько приглашений в каждую кампанию<input type="number" min="1" max="${limit}" value="1" name="count" required></label>
      <label class="field">Метка для поиска<input name="label" placeholder="Например, субботняя группа" maxlength="60" autocomplete="off"></label>
      <label class="check"><input name="allow" type="checkbox">Разрешить новым пользователям создавать кампании</label>
      <label class="field">Адрес ATLAS для игроков<input type="url" name="origin" value="${esc(origin)}" required></label>
      <div class="summary" data-total></div><p class="muted">Одна одноразовая ссылка даёт вход в одну кампанию.</p>`, {
      submit:'Создать',
      ready(form) {
        const inputs = [...form.querySelectorAll('[data-pick]')];
        const total = () => {
          const quantity = inputs.filter(control => control.checked).length;
          const count = Number(form.elements.count.value);
          form.querySelector('[data-total]').textContent = quantity ? `Кампаний — ${quantity}. Одноразовых ссылок — ${quantity*count}.` : 'Выберите хотя бы одну кампанию.';
          form.querySelector('[type=submit]').disabled = !quantity || count < 1 || count > limit || !Number.isInteger(count);
          form.querySelector('[data-pick-all]').textContent = quantity === inputs.length ? 'Снять выбор' : 'Выбрать все';
        };
        form.querySelector('[data-pick-all]').onclick = () => {
          const checked = !inputs.every(control => control.checked);
          inputs.forEach(control => { control.checked = checked; });
          total();
        };
        form.oninput = total;
        total();
      },
      onSubmit: async form => {
        origin = new URL(invitationURL(form.elements.origin.value.trim(),'','')).origin;
        try { localStorage.setItem('atlas-invitation-origin',origin); } catch {}
        const controls = [...form.querySelectorAll('[data-pick]:checked')];
        const values = {count:Number(form.elements.count.value),label:form.elements.label.value.trim(),canCreateCampaigns:form.elements.allow.checked};
        const errors = [];
        await run(async () => {
          reset();
          tab = 'inv'; q = qc = filter = '';
          for (const control of controls) {
            const item = campaign(control.dataset.pick);
            try {
              const result = await manage(item,'create',values);
              toggle(pickedInvites,result.created || [result.selected],true);
              // A partial success can be retried without creating the previous batch again.
              control.checked = false;
            } catch (error) { errors.push(`${item.name} — ${error.message}`); }
          }
        });
        if (errors.length) throw new Error(errors.join('\n'));
        toast(`Создано приглашений — ${pickedInvites.size}`);
      },
    });
  }

  function copyInvites(items) {
    if (!items.length) return;
    return copyText(items.map(item => `${campaign(item.session)?.name} · № ${item.token.slice(-6)}\n${invitationURL(origin,item.session,item.token)}\nПароль: ${item.password}`).join('\n\n'),toast);
  }

  function changeInvites(items, operation) {
    if (!items.length) return;
    const revoke = operation === 'revoke';
    const grouped = new Map();
    for (const item of items) {
      if (!grouped.has(item.session)) grouped.set(item.session,[]);
      grouped.get(item.session).push(item);
    }
    openDialog(revoke ? 'Отозвать приглашения?' : 'Сменить пароли приглашений?',
      `<div class="summary">Приглашений — ${items.length}${[...grouped].map(([id,list]) => `<p>${esc(campaign(id)?.name)} · ${list.map(item=>esc(item.token.slice(-6))).join(', ')}</p>`).join('')}</div>
      <p>${revoke ? 'Выбранные ссылки перестанут действовать.' : 'Для каждой ссылки будет создан новый пароль. Сами ссылки сохранятся.'}</p>`, {
      submit:revoke ? 'Отозвать' : 'Сменить', danger:revoke,
      onSubmit: () => run(async () => {
        for (const [id,list] of grouped) {
          await manage(campaign(id),operation,{tokens:list.map(item=>item.token)});
          grouped.delete(id);
          if (revoke) toggle(pickedInvites,list.map(item=>item.token),false);
        }
      },revoke ? 'Приглашения отозваны' : 'Пароли обновлены'),
    });
  }

  byId('atlasInviteAdd').onclick = () => buildInvitations();
  return {show, buildInvitations, get visible() { return !page.hidden; }};
}
