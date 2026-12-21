import {bindAccess, invitationURL} from './lobby-access.js';
import {mountLobby} from './lobby-markup.js';
import {applyAppearance, current, saveAppearance, themes} from '../themes/theme.js';
import {brand, bindHeader, bindLobbyMenu, bindShelf, bindTip, button, byId, campaignAuthorization, closeMenu, copyText, coverEditor, coverMarkup, escapeHTML as esc, icon, openDialog, options, requestJSON, scenesCount, uploadCover} from './lobby-ui.js';
import {installLooks, openLooks, readLooksFile} from './lobby-looks.js';

export {invitationURL};

export function invitationFromURL(href) {
  const url = new URL(href);
  const legacy = new URLSearchParams(url.hash.slice(1));
  const query = url.searchParams;
  const params = query.has('invite') ? query : legacy;
  return params.has('invite') ? {
    session: params.get('session') || '',
    invite: params.get('invite') || '',
    legacy: params === legacy,
  } : null;
}

function storedCampaigns() {
  try {
    const list = JSON.parse(localStorage.getItem('atlas-sessions') || '[]');
    return Array.isArray(list) ? list.filter(item => typeof item?.session === 'string' && typeof item?.key === 'string').slice(0,12) : [];
  } catch {
    return [];
  }
}

function storeCampaigns(list, toast) {
  try { localStorage.setItem('atlas-sessions', JSON.stringify(list.slice(0,12))); }
  catch { toast('Браузер не сохранил ключ кампании'); }
}

function passwordToggle(input, control) {
  function show(visible) {
    input.type = visible ? 'text' : 'password';
    control.innerHTML = icon(visible ? 'offeye' : 'eye',18);
    control.title = visible ? 'Скрыть пароль' : 'Показать пароль';
    control.setAttribute('aria-label',control.title);
  }
  show(false);
  control.onclick = () => show(input.type === 'password');
  return show;
}

function offerFields(offer, account, mode) {
  const fresh = mode === 'new';
  const signed = mode === 'signed';
  const legacy = mode === 'legacy';
  const title = fresh ? 'Создать аккаунт' : signed ? 'Принять приглашение?' : legacy ? 'Присоединиться к кампании' : 'Войти и присоединиться';
  const description = fresh ? 'Придумайте имя для входа. ATLAS уже создал для вас пароль.' :
    signed ? 'Кампания появится в вашем списке. Повторно вводить пароль не потребуется.' :
    legacy ? 'Введите имя, которое увидят участники кампании.' : 'Используйте имя и пароль от своего аккаунта ATLAS. Приглашение добавит кампанию в ваш список.';
  const signedField = signed ? '<div class="cookieUser"><span class="initial" style="--t:var(--accent)">'+esc(account.name.slice(0,1))+'</span><div><strong>'+esc(account.name)+'</strong><small>Вы вошли в аккаунт</small></div>'+icon('check',22)+'</div>' : '';
  const name = '<div class="field"><label for="guestName">Имя для входа</label><div class="insetField">'+icon('user',18)+'<input id="guestName" name="username" autocomplete="username" maxlength="80" placeholder="'+(fresh?'Например, Филин':'Введите имя')+'" required></div></div>';
  const manual = '<div class="field"><label for="guestPassword">Пароль</label><div class="insetField secret">'+icon('key',18)+'<input id="guestPassword" name="password" type="password" autocomplete="current-password" placeholder="Пароль аккаунта" required>'+button('','eye','tiny','data-reveal')+'</div></div>';
  const issued = '<div><div class="field"><label>Ваш пароль</label><div class="passwordBox"><code>'+esc(offer.password)+'</code>'+button('Копировать','copy','','data-copy-password')+'</div></div><p class="help">Сохраните пароль для входа с другого устройства.</p></div>';
  const remember = '<label class="check"><input name="remember" type="checkbox">Запомнить вход на 90 дней</label>';
  const primary = fresh ? 'Создать аккаунт и вступить' : signed ? 'Принять как '+esc(account.name) : legacy ? 'Вступить' : 'Войти и вступить';
  const alternative = fresh ? 'Войти' : signed ? 'Войти под другим именем' : 'Создать аккаунт';
  return '<h2>'+title+'</h2><p>'+description+'</p><div class="loginFields">'+(signed?signedField:name+(fresh?issued:legacy?'':manual)+(legacy?'':remember))+
    (fresh && offer.canCreateCampaigns === 'true' ? '<p>Вы также сможете создавать свои кампании.</p>' : '')+
    '<p class="statusLine" role="alert"></p><button class="primary" type="submit">'+primary+icon('right',17)+'</button></div>'+
    (legacy?'':'<div class="joinSwitch">'+(fresh?'Уже есть аккаунт?':signed?'':'Впервые в ATLAS?')+
      button(alternative,'','link','data-switch')+(account&&!signed?button('Принять как '+esc(account.name),'','link','data-signed'):'')+'</div>');
}

export function initCampaignLobby({fetch, enter, toast, leave, onReady=()=>{}, onLogout=()=>{}, onCampaigns=()=>{}}) {
  const root = byId('lobby');
  mountLobby(root);
  bindLobbyMenu();
  let invitation = invitationFromURL(location.href);
  let account = null;
  let legacy = [];
  let available = new Map();
  let setupRequired = false, hasAccounts = false, settingUp = false;
  let page = 'gate', showLegacy = false, busy = false;
  let sceneCampaign = null, returnToScene = null;
  let offer = null, offerMode = 'new';
  const status = byId('lobbyStatus');
  const login = byId('atlasLogin');
  const loginError = byId('atlasLoginError');
  const loginButton = byId('playerLoginButton');
  const name = byId('playerName');
  const password = byId('playerPassword');
  const setupCode = byId('playerSetupCode');
  const setupSwitch = byId('playerSetupSwitch');
  const offerForm = byId('atlasJoinForm');
  const offerContent = byId('atlasOffer');
  const resetPassword = passwordToggle(password, byId('atlasReveal'));
  const api = (path, body, headers) => requestJSON(fetch, '/api/auth/'+path, body, headers);
  const access = bindAccess({fetch,toast,changed:refresh,preview:previewInvitation});
  const loginTip = bindTip(byId('atlasLoginTip'), () => 20);
  const campaignTip = bindTip(byId('atlasCampaignTip'), () => account?.admin || [...available.values()].some(item=>item.role==='gm') ? 100 : 45);
  const sceneTip = bindTip(byId('atlasSceneTip'), () => sceneCampaign?.role==='gm' ? 100 : 45);
  const shelf = bindShelf({
    tools:byId('atlasCampaignTools'),root:byId('resumeList'),
    open: item => { if (item.key || item.member) enter(item); },
    menu: campaignMenu,
    coverOptions: item => ({session:item.session,key:item.key}),
    emptyText: () => ['Доступных кампаний пока нет',account?.canCreateCampaigns?'Создайте первую кампанию.':'Попросите ведущего прислать приглашение.'],
  });

  const setLobbyHeader = bindHeader(byId('atlasLobbyHeader'), {
    campaigns: () => {
      if (returnToScene) { returnToScene = null; leave(); }
      else switchPage('hub');
    },
    admin: () => showAccess(),
    looks: () => showLooks(),
    invite: () => showAccess('inv'),
    settings: () => showSettings(),
    login: () => switchPage('gate'),
    logout,
  });
  const setSceneHeader = bindHeader(byId('atlasSceneHeader'), {
    campaigns: leave,
    admin: () => showSceneAccess('matrix'),
    looks: () => showLooks(sceneCampaign),
    invite: () => showSceneAccess('inv'),
    settings: () => showSettings(),
    logout,
  });
  byId('atlasSceneBack').innerHTML = icon('back')+'Кампании';
  byId('atlasSceneBack').onclick = leave;
  byId('atlasSceneAccess').innerHTML = icon('shield')+'Доступ';
  byId('atlasSceneAccess').onclick = () => showSceneAccess('matrix');
  byId('atlasSceneInvite').innerHTML = icon('mail')+'Пригласить';
  byId('atlasSceneInvite').onclick = () => showSceneAccess('inv');
  byId('homeSceneAdd').insertAdjacentHTML('afterbegin',icon('plus'));

  function profile() {
    return {name:account?.name || sceneCampaign?.playerName || 'Сохранённый вход',admin:!!account?.admin,gm:!!sceneCampaign && sceneCampaign.role==='gm',signed:!!account};
  }

  function switchPage(next) {
    closeMenu();
    page = next;
    byId('atlasGate').hidden = next !== 'gate';
    byId('atlasJoin').hidden = next !== 'join';
    byId('atlasHub').hidden = next !== 'hub';
    byId('atlasAdmin').hidden = next !== 'access';
    byId('atlasLobbyHeader').hidden = next !== 'hub' && next !== 'access';
    setLobbyHeader({...profile(),gm:[...available.values()].some(item => item.role === 'gm')}, next === 'access' ? 'admin' : 'campaigns');
    document.title = (next === 'gate' ? 'Вход в аккаунт' : next === 'join' ? 'Приглашение'+(offer?.campaign?' · '+offer.campaign:'') : next === 'access' ? 'Пользователи и доступ' : 'Кампании')+' · ATLAS';
    window.scrollTo(0,0);
  }

  function manageable() {
    return [...available.values()].filter(item=>item.role === 'gm' || account?.admin);
  }

  function showAccess(tab = 'matrix', focus = '', back = null) {
    if (!account?.admin && !manageable().length && !sceneCampaign) return;
    switchPage('access');
    const choices = manageable();
    if (sceneCampaign && !choices.some(item=>item.session === sceneCampaign.session)) choices.push(sceneCampaign);
    access.show(tab,focus,{isAdmin:!!account?.admin,manageable:choices,back});
  }

  function showSceneAccess(tab) {
    if (!sceneCampaign) return;
    const campaign = sceneCampaign;
    byId('app').hidden = true;
    root.hidden = false;
    returnToScene = () => {
      returnToScene = null;
      root.hidden = true;
      byId('app').hidden = false;
      document.title = campaign.name+' · ATLAS';
      window.scrollTo(0,0);
    };
    showAccess(tab,campaign.session,returnToScene);
    byId('atlasReturnScene').innerHTML = icon('back')+'К сценам · '+esc(campaign.name);
  }

  function sceneOpened(entry, context) {
    sceneCampaign = {...entry,role:context.you.gm || context.you.role === 'gm' ? 'gm' : 'player',name:context.name,playerName:context.you.name};
    byId('atlasSceneAccess').hidden = !account?.admin;
    byId('atlasSceneInvite').hidden = sceneCampaign.role !== 'gm' && !account?.admin;
    setSceneHeader(profile());
    sceneTip();
    if (!returnToScene && !byId('campaignHome').hidden) document.title = context.name+' · ATLAS';
  }

  function campaignMenu(item) {
    const entries = [];
    if (account?.admin) entries.push(['shield','Пользователи и доступ',()=>showAccess('matrix',item.session)]);
    if (account?.admin || item.role === 'gm') entries.push(
      ['mail','Приглашения',()=>showAccess('inv',item.session)],
      ['looks','Внешности',()=>showLooks(item)],
    );
    if (item.role === 'gm') entries.push(['edit','Название и обложка',()=>editCampaign(item)]);
    if (item.key) entries.push(['close','Убрать вход из этого браузера',()=>{
      storeCampaigns(storedCampaigns().filter(saved=>saved.session!==item.session),toast);
      legacy = legacy.filter(saved=>saved.session!==item.session);
      renderCampaigns();
    }]);
    if (item.canDelete) entries.push(['trash','Удалить кампанию',()=>deleteCampaign(item),'danger']);
    return entries;
  }

  function showLooks(item) {
    const choices = manageable();
    if (item && !choices.some(entry=>entry.session===item.session)) choices.push(item);
    if (!choices.length) { toast('Создайте кампанию'); return; }
    openLooks({fetch,campaigns:choices,selected:item?.session,toast});
  }

  function deleteCampaign(item) {
    openDialog('Удалить кампанию?', '<p>«'+esc(item.name)+'» вместе со сценами, приглашениями и настройками доступа будет удалена с сервера.</p>', {
      danger:true,submit:'Удалить',
      async onSubmit() {
        const result = await api('delete-campaign?'+new URLSearchParams({session:item.session}),{},campaignAuthorization(item));
        if (item.key) storeCampaigns(storedCampaigns().filter(saved=>saved.session!==item.session),toast);
        await refresh();
        toast(result.cleanupPending ? 'Кампания удалена. Сервер завершит очистку файлов автоматически.' : 'Кампания удалена.');
      },
    });
  }

  function editCampaign(item) {
    let created;
    coverEditor({item,campaign:item,extra:item ? '' : '<label class="upload">'+icon('upload',24)+'<span><b>Подключить пакет внешности</b><span class="small">Файл .atlas-appearance.json</span></span><input type="file" name="appearance" accept=".json,application/json"></label>',
      async submit({name,cover,file}, form) {
        const appearance = form.elements.appearance?.files[0];
        const looks = appearance ? await readLooksFile(fetch,appearance) : null;
        let saved = item || created;
        if (!saved) {
          saved = created = await requestJSON(fetch,'/api/sessions',{name,cover:file?'':cover,useAccount:true});
        }
        try {
          if (looks) await installLooks(fetch,saved,looks);
          if (file) ({cover} = await uploadCover(fetch,saved,file));
          if (item || file || saved.name !== name || (saved.cover || '') !== cover) {
            Object.assign(saved,await requestJSON(fetch,'/api/lobby/campaign?'+new URLSearchParams({session:saved.session}),{name,cover},campaignAuthorization(saved)));
          }
        } catch (error) {
          if (created) throw new Error('Кампания создана. '+error.message+' Повторите сохранение или закройте окно, чтобы увидеть кампанию.');
          throw error;
        }
        if (!item) {
          await refresh();
          enter(saved);
        } else {
          await refresh();
          toast('Изменения сохранены');
        }
      },
      close: () => { if (created && !root.hidden) void refresh(); },
    });
  }

  function renderCampaigns() {
    available = new Map(legacy.map(item => [item.session,item]));
    for (const item of [...(account?.campaigns || []),...(account?.otherCampaigns || [])]) {
      const saved = available.get(item.session);
      available.set(item.session,saved?.key ? {...item,...saved,canDelete:item.canDelete||saved.canDelete} : item);
    }
    const items = [...available.values()].filter(item=>item.member||item.key).sort((a,b)=>a.name.localeCompare(b.name,'ru'));
    shelf.update(items);
    campaignTip();
    const allowed = !!account?.canCreateCampaigns;
    byId('atlasCampaignAdd').hidden = byId('campaignImport').hidden = !allowed;
    if (account || legacy.length) onReady();
    onCampaigns(available);
    if (!invitation && page !== 'access') switchPage(account || showLegacy || legacy.length && !settingUp ? 'hub' : 'gate');
    if (page === 'access') setLobbyHeader({...profile(),gm:manageable().some(item=>item.role==='gm')},'admin');
  }

  function resetLogin() {
    login.reset();
    resetPassword(false);
    loginError.textContent = '';
  }

  function renderLogin() {
    byId('atlasLoading').hidden = true;
    login.hidden = false;
    byId('atlasSetup').hidden = !settingUp;
    setupCode.required = settingUp;
    password.autocomplete = settingUp ? 'new-password' : 'current-password';
    byId('atlasNameLabel').textContent = settingUp ? 'Имя администратора' : 'Имя для входа';
    byId('atlasLoginTitle').textContent = settingUp ? 'Настройка ATLAS' : 'Вход в аккаунт';
    loginButton.innerHTML = (settingUp ? 'Настроить администратора' : 'Войти')+icon('right',16);
    setupSwitch.hidden = !setupRequired || !hasAccounts;
    setupSwitch.textContent = settingUp ? 'Войти в существующий аккаунт' : 'Настроить администратора';
    byId('atlasLegacy').hidden = !legacy.length;
    loginTip();
  }

  function loadResult(result,saved) {
    account = result.account;
    legacy = result.legacy.map(item=>({...item,key:saved.get(item.session)?.key}));
    setupRequired = !!result.setupRequired;
    hasAccounts = !!result.hasAccounts;
    if (!account && !hasAccounts) settingUp = setupRequired;
  }

  async function refresh() {
    const saved = new Map(storedCampaigns().map(item=>[item.session,item]));
    try {
      loadResult(await api('status',{legacy:[...saved.values()].map(({session,key})=>({session,key}))}),saved);
      status.textContent = '';
      renderLogin();
      renderCampaigns();
    } catch (error) {
      renderLogin();
      loginError.textContent = status.textContent = error.message;
    }
  }

  function finishInvitation() {
    if (invitation) history.replaceState(history.state,'','/');
    invitation = offer = null;
    resetLogin();
    offerContent.replaceChildren();
    renderCampaigns();
  }

  function renderOffer(mode) {
    offerMode = mode;
    offerContent.innerHTML = offerFields(offer,account,mode);
    const reveal = offerContent.querySelector('[data-reveal]');
    if (reveal) passwordToggle(byId('guestPassword'),reveal);
    const copy = offerContent.querySelector('[data-copy-password]');
    if (copy) copy.onclick = () => copyText(offer.password,toast);
    const swap = offerContent.querySelector('[data-switch]');
    if (swap) swap.onclick = () => renderOffer(mode === 'existing' ? 'new' : 'existing');
    const signed = offerContent.querySelector('[data-signed]');
    if (signed) signed.onclick = () => renderOffer('signed');
  }

  async function showInvitation() {
    if (!invitation) return;
    const ticket = invitation;
    switchPage('join');
    offerContent.innerHTML = '<h2>Приглашение в кампанию</h2><p role="status">Загрузка приглашения…</p>';
    try {
      const result = await api('invitation',ticket);
      if (invitation !== ticket) return;
      offer = result;
      byId('atlasWorldTitle').textContent = offer.campaign;
      byId('atlasJoinArt').innerHTML = coverMarkup(offer.cover,{session:invitation.session,invitation:invitation.invite});
      byId('atlasJoinFacts').innerHTML = '<span>'+icon('user',16)+'Роль · Игрок</span><span>'+icon('map',16)+scenesCount(Number(offer.scenes))+'</span>';
      const expires = Number(offer.expiresAt);
      byId('atlasOfferLabel').textContent = expires ? 'Приглашение действует до '+new Date(expires*1000).toLocaleDateString('ru-RU') : '';
      byId('cancelInvitation').textContent = account ? 'К кампаниям' : 'Войти без приглашения';
      renderOffer(invitation.legacy ? 'legacy' : account ? 'signed' : 'new');
      document.title = 'Приглашение · '+offer.campaign+' · ATLAS';
    } catch (error) {
      if (invitation === ticket) offerContent.innerHTML = '<h2>Приглашение недоступно</h2><p class="statusLine" role="alert">'+esc(error.message)+'</p>';
    }
  }

  function previewInvitation(item,campaign,url) {
    openDialog('Приглашение в кампанию','<div class="screenArt">'+coverMarkup(campaign?.cover || item.cover,{session:item.session,invitation:item.token})+'</div>'+
      '<div class="joinCaption preview-caption"><div class="joinHeading">'+icon('mail')+'Приглашение в кампанию</div><h2>'+esc(campaign?.name)+'</h2><p>Роль · Игрок</p></div>'+
      '<label class="field">Одноразовая ссылка<input value="'+esc(url)+'" readonly></label><div class="field">Пароль<code>'+esc(item.password)+'</code></div>'+
      '<div class="flex">'+button('Копировать','copy','','data-copy-link')+button('Открыть приглашение','right','primary','data-open-link')+'</div>',{
      ready: form => {
        form.querySelector('[data-copy-link]').onclick = () => copyText(url,toast);
        form.querySelector('[data-open-link]').onclick = () => window.open(url,'_blank','noopener,noreferrer');
      },wide:true,
    });
  }

  function showSettings() {
    openDialog('Настройки', (account ? '<label class="field">Имя для входа<input name="username" autocomplete="username" maxlength="80" value="'+esc(account.name)+'" required></label>'+
      '<label class="field">Новый пароль<input name="newPassword" type="password" autocomplete="new-password" placeholder="Оставьте пустым, чтобы сохранить текущий"></label>' : '')+
      '<label class="field">Визуальная тема<select name="theme">'+options(themes.map(item=>[item.id,item.name]),current.id)+'</select></label>',{
      submit:'Сохранить',
      async onSubmit(form) {
        if (account) {
          account = await api('credentials',{name:form.elements.username.value.trim(),password:form.elements.newPassword.value});
          if (sceneCampaign) setSceneHeader(profile());
          renderCampaigns();
        }
        applyAppearance(document.documentElement,{id:form.elements.theme.value});
        saveAppearance(window);
        toast('Настройки сохранены');
      },
    });
  }

  async function logout() {
    if (busy) return;
    busy = true;
    try {
      await api('logout',{});
      account = null;
      onLogout();
      if (sceneCampaign) { leave(); return; }
      showLegacy = false;
      settingUp = setupRequired && !hasAccounts;
      byId('signedOut').hidden = false;
      finishInvitation();
      switchPage('gate');
      renderLogin();
    } catch (error) { toast(error.message); }
    finally { busy = false; }
  }

  login.onsubmit = async event => {
    event.preventDefault();
    if (busy) return;
    busy = loginButton.disabled = true;
    loginError.textContent = '';
    try {
      const credentials = {name:name.value.trim(),password:password.value,remember:byId('playerRemember').checked};
      account = settingUp ? await api('setup',{...credentials,code:setupCode.value.trim()}) : await api('login',credentials);
      if (settingUp) setupRequired = false;
      settingUp = false;
      hasAccounts = true;
      byId('signedOut').hidden = true;
      finishInvitation();
    } catch (error) { loginError.textContent = error.message; }
    finally { busy = loginButton.disabled = false; }
  };
  login.oninput = () => { loginError.textContent = ''; };
  setupSwitch.onclick = () => {
    settingUp = !settingUp;
    resetLogin();
    renderLogin();
  };
  byId('atlasLegacy').onclick = () => { showLegacy = true; switchPage('hub'); };
  byId('cancelInvitation').onclick = finishInvitation;
  byId('atlasCampaignAdd').onclick = () => editCampaign();
  offerForm.oninput = () => { const error = offerContent.querySelector('[role=alert]'); if (error) error.textContent = ''; };
  offerForm.onsubmit = async event => {
    event.preventDefault();
    if (busy || !invitation || !offer) return;
    const form = event.currentTarget;
    const submit = form.querySelector('[type=submit]');
    const error = form.querySelector('[role=alert]');
    busy = true;
    const controls = [...form.querySelectorAll('button')];
    controls.forEach(control=>{control.disabled=true;});
    error.textContent = '';
    try {
      if (invitation.legacy) {
        const saved = await requestJSON(fetch,'/api/join',{...invitation,name:form.elements.username.value.trim()});
        storeCampaigns([{...saved,name:offer.campaign},...storedCampaigns().filter(item=>item.session!==saved.session)],toast);
        await refresh();
      } else {
        const details = offerMode === 'signed' ? {useCookie:true} : {
          mode:offerMode,name:form.elements.username.value.trim(),
          password:offerMode === 'new' ? offer.password : form.elements.password.value,
          remember:form.elements.remember.checked,
        };
        account = await api('accept',{...invitation,...details});
      }
      finishInvitation();
      toast('Приглашение принято');
    } catch (failure) { error.textContent = failure.message; }
    finally { busy = false; controls.forEach(control=>{control.disabled=false;}); submit.disabled=false; }
  };

  document.addEventListener('keydown', event => {
    if (event.key !== '/' || byId('atlasDialog').open || event.target.matches?.('input,textarea,select,[contenteditable]')) return;
    if (!root.hidden && page === 'hub') { event.preventDefault(); shelf.focus(); }
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted && !root.hidden) void refresh();
  });
  void refresh().then(showInvitation);
  return {sceneOpened, showSceneAccess, refresh};
}
