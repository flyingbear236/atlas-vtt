import {dailyTips} from './daily-tips.js';
import {brand, icon} from './lobby-icons.js';

export {brand, icon};
export const byId = id => document.getElementById(id);
export const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, char =>
  ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'})[char]);
export const button = (text, image = '', classes = '', attributes = '') =>
  `<button type="button" class="${classes}" ${attributes}>${icon(image)}${text}</button>`;
export const options = (values, active) => values.map(([value, name]) =>
  `<option value="${escapeHTML(value)}"${value === active ? ' selected' : ''}>${escapeHTML(name)}</option>`).join('');
export const searchField = (placeholder, attributes = '') =>
  `<label class="search">${icon('search')}<input type="search" aria-label="${placeholder}" placeholder="${placeholder}" ${attributes}></label>`;
export const roleNames = {gm:'Ведущий', player:'Игрок', none:'Без доступа'};
export const roleIcons = {gm:'crown', player:'user', none:'ban'};
const pluralRules = new Intl.PluralRules('ru');
export const scenesCount = count => `${count} ${({one:'сцена',few:'сцены'})[pluralRules.select(count)] || 'сцен'}`;

export function campaignAuthorization(campaign) {
  if (campaign?.key) return {Authorization: `Bearer ${campaign.key}`};
  if (campaign?.member) return {Authorization: `Atlas-Member ${campaign.member}`};
  return {};
}

export async function requestJSON(fetch, path, body, headers = {}) {
  const raw = body instanceof FormData;
  const response = await fetch(path, {
    method: 'POST',
    headers: raw ? headers : {...headers, 'Content-Type': 'application/json'},
    body: raw ? body : JSON.stringify(body),
  });
  const type = response.headers.get('Content-Type') || '';
  if (type.startsWith('text/html')) {
    throw new Error('Ответил прокси. Откройте публичный адрес ATLAS и завершите вход на странице туннеля, если она появится.');
  }
  if (!response.ok) {
    const message = type.startsWith('text/plain') ? (await response.text()).trim() : '';
    throw new Error(message || `Сервер ATLAS вернул HTTP ${response.status}`);
  }
  if (!type.startsWith('application/json')) throw new Error('ATLAS вернул ответ в неизвестном формате');
  return response.json();
}

export async function copyText(value, toast) {
  if (!value) return;
  try {
    await navigator.clipboard.writeText(value);
    toast('Скопировано');
  } catch {
    const active = byId('atlasDialog');
    if (active.open) {
      const area = document.createElement('textarea');
      area.readOnly = true;
      area.setAttribute('aria-label','Текст для копирования');
      area.value = value;
      const inside = active.querySelector('.inside');
      inside.querySelector('[data-copy-fallback]')?.remove();
      area.dataset.copyFallback = '';
      inside.append(area);
      area.select();
      return;
    }
    openDialog('Копирование', '<textarea readonly aria-label="Текст для копирования"></textarea>', {
      ready: form => {
        const area = form.querySelector('textarea');
        area.value = value;
        area.select();
      },
    });
  }
}

const campaignCovers = ['Багровое око','Зов глубин','Сады забвения','Ходячий город','Пустыня','Космос','D&D','Война','Спорт','Лаборатория','Зима','Ужастик'];
const sceneCovers = ['Цитадель','Рынок','Каналы','Погост','Архив','Затмение'];

export function coverMarkup(cover, {session = '', scene = '', invitation = '', key = '', thumb = false} = {}) {
  const preset = /^preset:(\d+)$/.exec(cover || '');
  if (preset) {
    const index = Number(preset[1]);
    const sceneOnly = scene && index < sceneCovers.length;
    const fileIndex = scene && !sceneOnly ? index - sceneCovers.length : index;
    if (sceneOnly || fileIndex < campaignCovers.length) {
      const kind = sceneOnly ? 'scene' : 'campaign';
      return `<span class="art preset-art" aria-hidden="true"><img alt="" decoding="async" loading="lazy" src="/session/cover-${kind}-${fileIndex}.webp"></span>`;
    }
    return '<span class="art empty-art" aria-hidden="true"></span>';
  }
  if (!cover || !session) return '<span class="art empty-art" aria-hidden="true"></span>';
  const query = new URLSearchParams({session, v:cover, ...(scene && {scene}), ...(invitation && {invite:invitation}), ...(thumb && {size:'thumb'})});
  const url = escapeHTML(`/api/lobby/cover?${query}`);
  return `<span class="art empty-art" aria-hidden="true"><img alt="" decoding="async" loading="lazy" ${key ? 'data-cover-src' : 'src'}="${url}"></span>`;
}

// Old campaign keys travel in an authorization header. A removed card also
// releases its object URL and cancels pending image work.
export function loadLegacyCover(root, key) {
  const image = root.querySelector('[data-cover-src]');
  if (!image || !key) return () => {};
  const controller = new AbortController();
  let url;
  fetch(image.dataset.coverSrc, {headers:{Authorization:`Bearer ${key}`}, signal:controller.signal})
    .then(response => response.ok ? response.blob() : null)
    .then(blob => {
      if (!blob || controller.signal.aborted) return;
      url = URL.createObjectURL(blob);
      image.src = url;
    }).catch(() => {});
  return () => {
    controller.abort();
    if (url) URL.revokeObjectURL(url);
  };
}

export function popup(anchor, title, items) {
  const pop = byId('atlasMenu');
  const existing = pop.anchor === anchor && !pop.hidden;
  closeMenu();
  if (existing || !items.length) return;
  anchor.closest('.atlas-entry-ui').append(pop);
  pop.anchor = anchor;
  anchor.setAttribute('aria-expanded', 'true');
  pop.innerHTML = title ? `<strong>${escapeHTML(title)}</strong>` : '';
  for (const [image, name, action, classes = ''] of items) {
    pop.insertAdjacentHTML('beforeend', button(escapeHTML(name), image, classes));
    pop.lastElementChild.onclick = () => { closeMenu(); action(); };
  }
  pop.hidden = false;
  pop.style.maxHeight = '';
  const pos = anchor.getBoundingClientRect();
  const below = innerHeight - pos.bottom - 13;
  const above = pos.top - 13;
  const openBelow = pop.offsetHeight <= below || below > above;
  const available = openBelow ? below : above;
  if (pop.offsetHeight > available) pop.style.maxHeight = `${Math.max(0, available)}px`;
  pop.style.left = `${Math.max(8, Math.min(pos.right - pop.offsetWidth, innerWidth - pop.offsetWidth - 8))}px`;
  pop.style.top = `${Math.max(8, openBelow ? pos.bottom + 5 : pos.top - pop.offsetHeight - 5)}px`;
  pop.querySelector('button').focus({preventScroll:true});
}

export function closeMenu() {
  const pop = byId('atlasMenu');
  if (!pop) return;
  pop.anchor?.setAttribute('aria-expanded', 'false');
  pop.anchor = null;
  pop.hidden = true;
  pop.replaceChildren();
}

export function bindLobbyMenu() {
  const pop = byId('atlasMenu');
  document.addEventListener('pointerdown', event => {
    if (!pop.hidden && !pop.contains(event.target) && !pop.anchor?.contains(event.target)) closeMenu();
  });
  document.addEventListener('keydown', event => {
    if (!pop.hidden && event.key === 'Escape') {
      const anchor = pop.anchor;
      closeMenu();
      anchor?.focus();
    }
  });
  window.addEventListener('resize', closeMenu);
  window.addEventListener('scroll', event => { if (!(event.target instanceof Node) || !pop.contains(event.target)) closeMenu(); }, true);
}

export function openDialog(title, body, {submit, onSubmit, ready, danger = false, close, cancel = 'Отмена', wide = false} = {}) {
  const dialog = byId('atlasDialog');
  if (dialog.open) {
    dialog.cleanup?.();
    dialog.close();
  }
  const form = document.createElement('form');
  form.innerHTML = `<div class="top"><h2 id="atlasDialogTitle">${escapeHTML(title)}</h2><button class="tiny" type="button" aria-label="Закрыть" data-close>${icon('close')}</button></div>
    <div class="inside">${body}<p class="notice error" role="alert" hidden data-error></p></div>
    <div class="buttons">${button(submit ? cancel : 'Готово', '', 'quiet', 'data-close')}${submit ? `<button type="submit" class="${danger ? 'warn' : 'primary'}">${escapeHTML(submit)}</button>` : ''}</div>`;
  const showError = message => {
    const error = form.querySelector('[data-error]');
    error.textContent = message;
    error.hidden = false;
    error.scrollIntoView({block:'nearest'});
  };
  let busy = false;
  const submitButton = form.querySelector('[type=submit]');
  if (submitButton && !form.querySelector('input:not([type=checkbox]), select, textarea')) {
    submitButton.autofocus = true;
  }
  for (const control of form.querySelectorAll('[data-close]')) control.onclick = () => { if (!busy) dialog.close(); };
  form.onsubmit = async event => {
    event.preventDefault();
    if (busy || !onSubmit) return;
    busy = submitButton.disabled = true;
    const controls = [...form.querySelectorAll('input,select,button')].filter(control => !control.disabled);
    for (const control of controls) control.disabled = true;
    form.querySelector('[data-error]').hidden = true;
    try {
      if (await onSubmit(form) !== false && dialog.firstChild === form) dialog.close();
    } catch (error) {
      if (dialog.firstChild === form) showError(error.message);
    } finally {
      for (const control of controls) control.disabled = false;
      busy = submitButton.disabled = false;
    }
  };
  dialog.oncancel = event => { if (busy) event.preventDefault(); };
  dialog.cleanup = () => {
    dialog.cleanup = null;
    close?.();
  };
  dialog.onclose = () => { if (!dialog.open && dialog.firstChild === form) dialog.cleanup?.(); };
  dialog.classList.toggle('atlas-wide', wide);
  dialog.replaceChildren(form);
  dialog.showModal();
  ready?.(form, showError);
  return form;
}

export function uploadCover(fetch, campaign, file) {
  const data = new FormData();
  data.append('cover', file);
  return requestJSON(fetch, `/api/lobby/cover?${new URLSearchParams({session:campaign.session})}`, data, campaignAuthorization(campaign));
}

export function coverEditor({item, campaign, scene = false, submit, extra = '', close}) {
  let cover = item?.cover || '';
  let file = null;
  let previewURL;
  let release = () => {};
  const names = scene ? [...sceneCovers, ...campaignCovers] : campaignCovers;
  const placeholder = scene ? 'Новая сцена' : 'Новая кампания';
  return openDialog(item ? 'Название и обложка' : placeholder, `
    <label class="field">Название<input name="title" maxlength="80" autocomplete="off" placeholder="${placeholder}" value="${escapeHTML(item?.name)}" required></label>
    <div class="field">Обложка<div class="choices" role="group" aria-label="Обложки">
      ${button('<span class="art empty-art">◇</span><span class="coverLabel">Без обложки</span>', '', '', 'data-cover=""')}
      ${item?.cover && !item.cover.startsWith('preset:') ? button(coverMarkup(item.cover, {session:campaign.session, scene:scene ? item.id : '', key:campaign.key}) + '<span class="coverLabel">Текущая</span>', '', '', `data-cover="${escapeHTML(item.cover)}"`) : ''}
      ${names.map((name, i) => button(coverMarkup(`preset:${i}`, {scene: scene ? 'preview' : ''}) + `<span class="coverLabel">${escapeHTML(name)}</span>`, '', '', `data-cover="preset:${i}" aria-label="${escapeHTML(name)}"`)).join('')}
    </div></div>
    <label class="upload">${icon('upload',24)}<span><b>Загрузить свою обложку</b><span class="small">PNG, JPEG, WebP, GIF, AVIF или BMP до 16 МБ</span></span><input type="file" name="coverFile" accept=".png,.jpg,.jpeg,.webp,.gif,.avif,.bmp,image/png,image/jpeg,image/webp,image/gif,image/avif,image/bmp"></label>
    <div class="screenArt" data-cover-preview hidden></div>
    ${scene ? `<label class="check"><input type="checkbox" name="published"${item?.published ? ' checked' : ''}>Опубликовать для игроков</label>` : ''}${extra}`, {
    submit: item ? 'Сохранить' : 'Создать',
    async onSubmit(form) {
      const name = form.elements.title.value.trim();
      if (!name) throw new Error('Введите название');
      return submit({name, cover, file, published:!!form.elements.published?.checked}, form);
    },
    ready(form, error) {
      const preview = form.querySelector('[data-cover-preview]');
      const choices = [...form.querySelectorAll('[data-cover]')];
      release = loadLegacyCover(form, campaign?.key);
      const select = () => {
        for (const choice of choices) {
          const chosen = !file && choice.dataset.cover === cover;
          choice.classList.toggle('chosen', chosen);
          choice.setAttribute('aria-pressed', String(chosen));
        }
      };
      const revoke = () => {
        if (previewURL) URL.revokeObjectURL(previewURL);
        previewURL = '';
        preview.replaceChildren();
        preview.hidden = true;
      };
      for (const choice of choices) choice.onclick = () => {
        cover = choice.dataset.cover;
        file = null;
        form.elements.coverFile.value = '';
        revoke();
        select();
      };
      form.elements.coverFile.onchange = event => {
        revoke();
        file = event.target.files[0] ?? null;
        if (file?.size > 16 * 1024 * 1024 - 4096) {
          event.target.value = '';
          file = null;
          error('Файл обложки должен быть меньше 16 МБ');
        } else if (file) {
          previewURL = URL.createObjectURL(file);
          preview.innerHTML = `<span class="art"><img alt="Предпросмотр обложки" src="${previewURL}"></span>`;
          preview.hidden = false;
        }
        select();
      };
      select();
      form.elements.title.focus();
    },
    close() {
      release();
      if (previewURL) URL.revokeObjectURL(previewURL);
      close?.();
    },
  });
}

let tipOffset = 0;

export function bindTip(root, count = () => dailyTips.length) {
  root.innerHTML = `<span class="tipIcon">${icon('dice',32)}</span><div><b>Совет дня</b><p aria-live="polite"></p></div><div class="right">
    ${button('', 'left', 'tiny', 'aria-label="Предыдущий совет"')}<small></small>${button('', 'right', 'tiny', 'aria-label="Следующий совет"')}</div>`;
  function draw(delta = 0) {
    const date = new Date();
    const day = Math.floor(Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()) / 86400000);
    const length = count();
    tipOffset += delta;
    const index = ((day + tipOffset) % length + length) % length;
    root.querySelector('p').textContent = dailyTips[index];
    root.querySelector('small').innerHTML = `<b>${index + 1}</b> / ${length}`;
  }
  const [prev, next] = root.querySelectorAll('button');
  prev.onclick = () => draw(-1);
  next.onclick = () => draw(1);
  draw();
  return draw;
}

export function bindShelf({tools, root, scene = false, open, menu, coverOptions, emptyText, extra = () => {}}) {
  let items = [];
  let isGM = false;
  let cleanup = [];
  const pendingCovers = new Map();
  const coverObserver = typeof IntersectionObserver === 'undefined' ? null : new IntersectionObserver(entries => {
    for (const entry of entries) {
      if (!entry.isIntersecting || !pendingCovers.has(entry.target)) continue;
      const card = entry.target;
      cleanup.push(loadLegacyCover(card,pendingCovers.get(card)));
      pendingCovers.delete(card);
      coverObserver.unobserve(card);
    }
  });
  let view = 'grid';
  const key = `atlas-${scene ? 'scene' : 'campaign'}-view`;
  try { if (localStorage.getItem(key) === 'list') view = 'list'; } catch {}
  tools.innerHTML = searchField(scene ? 'Поиск сцен' : 'Поиск кампаний') +
    `<select aria-label="Фильтр">${options(scene ? [['','Все сцены'],['pub','Опубликованные'],['priv','Только ведущему']] : [['','Все роли'],['gm','Ведущий'],['player','Игрок']], '')}</select>
    <div class="controlsView">${button('', 'grid', '', 'aria-label="Обложки" title="Обложки"')}${button('', 'list', '', 'aria-label="Список" title="Список"')}</div>`;
  const search = tools.querySelector('input');
  const filter = tools.querySelector('select');
  const [grid, list] = tools.querySelectorAll('button');
  function render() {
    closeMenu();
    coverObserver?.disconnect();
    pendingCovers.clear();
    for (const release of cleanup) release();
    cleanup = [];
    root.replaceChildren();
    root.className = `shelf${scene ? ' scenes' : ''}${view === 'list' ? ' rows' : ''}`;
    grid.setAttribute('aria-pressed', String(view === 'grid'));
    list.setAttribute('aria-pressed', String(view === 'list'));
    const term = search.value.trim().toLocaleLowerCase('ru');
    const scope = filter.value;
    for (const item of items) {
      const role = item.role || 'none';
      const tag = scene ? (item.published ? 'pub' : 'priv') : role;
      if (scope && scope !== tag || !item.name.toLocaleLowerCase('ru').includes(term)) continue;
      const card = document.createElement('article');
      card.className = scene ? `tile scene-card ${item.published ? 'published' : 'gm-only'}` : 'tile campaign-card';
      if (scene) card.dataset.sceneId = item.id;
      const art = coverOptions(item);
      const people = item.people || 0;
      const peopleText = pluralRules.select(people) === 'one' ? 'участник' : pluralRules.select(people) === 'few' ? 'участника' : 'участников';
      const meta = scene ? (item.published ? `<span class="visible">${icon('eye',16)}Опубликована</span>` : `<span>${icon('lock',15)}Только ведущему</span>`) :
        `<span class="role-${role}">${icon(roleIcons[role],16)}${roleNames[role]}</span>
         <span>${icon('map',16)}${scenesCount(item.scenes || 0)}</span><span title="${people} ${peopleText}">${icon('users',17)}${people}</span>`;
      const cover = `<span class="cover">${coverMarkup(item.cover, art)}</span>`;
      const caption = escapeHTML(item.name);
      card.innerHTML = scene
        ? `<button type="button" class="open primary">${cover}<span class="caption"><strong>${caption}</strong><span class="meta">${meta}</span></span></button>`
        : `${cover}<div class="campaign-caption"><button type="button" class="campaign-open"${role === 'none' ? ' aria-disabled="true"' : ''}>${caption}</button><div class="campaign-meta meta">${meta}</div></div>`;
      card.querySelector('button').onclick = () => open(item);
      if (!scene) card.onclick = event => { if (!event.target.closest('button')) open(item); };
      const entries = menu(item);
      if (entries.length) {
        const owner = scene ? card : card.querySelector('.campaign-caption');
        owner.insertAdjacentHTML('beforeend', button('', 'more', scene ? 'tiny options' : 'campaign-options', `aria-label="Меню · ${caption}" aria-controls="atlasMenu" aria-expanded="false"`));
        owner.lastElementChild.onclick = event => popup(event.currentTarget, item.name, entries);
      }
      root.append(card);
      if (art.key && card.querySelector('[data-cover-src]')) {
        if (coverObserver) {
          pendingCovers.set(card, art.key);
          coverObserver.observe(card);
        } else cleanup.push(loadLegacyCover(card, art.key));
      }
    }
    if (!root.childElementCount) {
      const filtered = !!(term || scope);
      const [title, description] = filtered ? ['Ничего не найдено','Измените запрос или сбросьте фильтры.'] : emptyText(isGM);
      root.innerHTML = `<div class="empty"><b>${title}</b><p>${description}</p>${filtered ? button('Сбросить фильтры','reset') : ''}</div>`;
      if (filtered) root.querySelector('button').onclick = () => { search.value = filter.value = ''; render(); };
    }
    extra(root, term || scope);
  }
  search.oninput = filter.onchange = render;
  [grid, list].forEach((control, index) => {
    control.onclick = () => {
      view = index ? 'list' : 'grid';
      try { localStorage.setItem(key, view); } catch {}
      render();
    };
  });
  return {
    update(next, gm) {
      items = next;
      isGM = gm;
      filter.hidden = scene && !isGM;
      if (filter.hidden) filter.value = '';
      render();
    },
    focus() { search.focus(); },
    reset() { search.value = filter.value = ''; },
  };
}

export function bindHeader(header, actions) {
  header.innerHTML = `<button type="button" class="logo flex" aria-label="ATLAS. Кампании">${brand}</button><div class="navset">
    ${button('Кампании','map','active','data-action="campaigns"')}
    ${button('Пользователи и доступ','shield','','data-action="admin" hidden')}
    ${button('Внешности','looks','','data-action="looks" hidden')}
    ${button('Приглашение','mail','','data-action="invite" hidden')}
    </div><div class="right menuUser"><button type="button" class="profile quiet" aria-expanded="false"></button></div>`;
  header.querySelector('.logo').onclick = actions.campaigns;
  for (const control of header.querySelectorAll('[data-action]')) control.onclick = () => actions[control.dataset.action]();
  return ({name, admin, gm, signed}, current = 'campaigns') => {
    header.querySelector('[data-action=admin]').hidden = !admin;
    header.querySelector('[data-action=invite]').hidden = !(admin || gm);
    header.querySelector('[data-action=looks]').hidden = !(admin || gm);
    for (const control of header.querySelectorAll('[data-action]')) control.classList.toggle('active', control.dataset.action === current);
    const profile = header.querySelector('.profile');
    profile.innerHTML = `${icon(admin ? 'shield' : 'user',18)}<span>${escapeHTML(name)}</span>${icon('down',14)}`;
    profile.onclick = () => popup(profile, '', [
      ['settings','Настройки', actions.settings],
      ...(actions.logout && signed ? [['logout','Выйти из аккаунта', actions.logout, 'exit']] : []),
      ...(actions.login && !signed ? [['key','Войти в аккаунт',actions.login]] : []),
    ]);
  };
}
