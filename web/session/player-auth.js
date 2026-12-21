const element = id => document.getElementById(id);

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

async function authRequest(fetch, path, body, headers = {}) {
  const response = await fetch(path, {
    method: 'POST',
    headers: {...headers, 'Content-Type': 'application/json'},
    body: JSON.stringify(body),
  });
  const type = response.headers.get('Content-Type') || '';
  if (type.startsWith('text/html')) {
    throw new Error('Ответил прокси. Откройте публичный адрес ATLAS и завершите вход на странице туннеля, если она появится.');
  }
  if (!response.ok) {
    const message = type.startsWith('text/plain') ? (await response.text()).trim() : '';
    throw new Error(message || `Сервер ATLAS вернул HTTP ${response.status}`);
  }
  if (!type.startsWith('application/json')) {
    throw new Error('ATLAS вернул ответ в неизвестном формате');
  }
  return response.json();
}

async function copy(value, message, toast) {
  if (!value) return;
  try {
    await navigator.clipboard.writeText(value);
    toast('Скопировано');
  } catch {
    window.prompt(message, value);
  }
}

function storedCampaigns() {
  try {
    const list = JSON.parse(localStorage.getItem('atlas-sessions') || '[]');
    if (!Array.isArray(list)) return [];
    return list.filter(item => typeof item?.session === 'string' && typeof item?.key === 'string').slice(0, 12);
  } catch {
    return [];
  }
}

export function initCampaignLobby({fetch, enter, toast, openInvitations, onReady=()=>{}, onLogout=()=>{}, onCampaigns=()=>{}}) {
  let invitation = invitationFromURL(location.href);
  let account = null;
  let legacy = [];
  let setupRequired = false;
  let hasAccounts = false;
  let showSetup = false;
  const status = element('lobbyStatus');
  const login = element('playerLogin');
  const loginButton = element('playerLoginButton');
  const savedLogin = element('acceptAsPlayer');
  const name = element('playerName');
  const password = element('playerPassword');
  const setupCode = element('playerSetupCode');
  const setupSwitch = element('playerSetupSwitch');
  const rememberLogin = element('playerRemember');
  const request = (path, body, headers) => authRequest(fetch, `/api/auth/${path}`, body, headers);
  bindAccountAdmin(request, openInvitations, refresh);

  function storeCampaigns(list) {
    try {
      localStorage.setItem('atlas-sessions', JSON.stringify(list.slice(0, 12)));
    } catch {
      toast('Браузер не сохранил ключ кампании');
    }
  }

  function remember(campaign) {
    storeCampaigns([campaign, ...storedCampaigns().filter(item => item.session !== campaign.session)]);
    legacy = [campaign, ...legacy.filter(item => item.session !== campaign.session)];
  }

  function forgetCampaignKey(session) {
    storeCampaigns(storedCampaigns().filter(item => item.session !== session));
    legacy = legacy.filter(item => item.session !== session);
  }

  async function deleteCampaign(campaign, button) {
    if (!window.confirm(`Навсегда удалить кампанию «${campaign.name}» и её данные с сервера?`)) return;
    button.disabled = true;
    status.textContent = '';
    try {
      const headers = campaign.key ? {Authorization: `Bearer ${campaign.key}`} : {};
      const result = await request(`delete-campaign?session=${encodeURIComponent(campaign.session)}`, {}, headers);
      if (campaign.key) forgetCampaignKey(campaign.session);
      if (account) {
        account.campaigns = account.campaigns.filter(item => item.session !== campaign.session);
        account.otherCampaigns = account.otherCampaigns?.filter(item => item.session !== campaign.session);
      }
      status.textContent = result.cleanupPending
        ? 'Кампания удалена. Сервер завершит очистку файлов автоматически.'
        : 'Кампания удалена.';
      renderCampaigns();
    } catch (error) {
      status.textContent = error.message;
    } finally {
      button.disabled = false;
    }
  }

  function renderCampaigns() {
    if(account||legacy.some(campaign=>campaign.key||campaign.member))onReady();
    const list = element('resumeList');
    list.replaceChildren();
    // Keep the original GM key if this browser also has player membership.
    const visible = new Map(legacy.map(item => [item.session, item]));
    for (const campaign of [...(account?.campaigns || []), ...(account?.otherCampaigns || [])]) {
      const saved = visible.get(campaign.session);
      visible.set(campaign.session, saved ? {...saved, canDelete: saved.canDelete || campaign.canDelete} : campaign);
    }
    for (const campaign of visible.values()) {
      const row = document.createElement('div');
      row.className = 'saved-campaign';
      const canEnter = campaign.key || campaign.member;
      const title = document.createElement(canEnter ? 'button' : 'span');
      title.className = 'saved-campaign-name';
      title.textContent = campaign.name || 'Игровой стол';
      if (canEnter) title.onclick = () => enter(campaign);
      row.append(title);
      const actions = document.createElement('div');
      actions.className = 'saved-campaign-actions';
      if (campaign.key) {
        const remove = document.createElement('button');
        remove.className = 'subtle';
        remove.textContent = 'Убрать';
        remove.title = 'Убрать вход из этого браузера';
        remove.onclick = () => {
          forgetCampaignKey(campaign.session);
          renderCampaigns();
        };
        actions.append(remove);
      }
      if (campaign.canDelete) {
        const remove = document.createElement('button');
        remove.className = 'danger';
        remove.textContent = 'Удалить навсегда';
        remove.onclick = () => deleteCampaign(campaign, remove);
        actions.append(remove);
      }
      if (actions.childElementCount) row.append(actions);
      list.append(row);
    }
    const accountName = element('playerAccountName');
    accountName.hidden = !account;
    accountName.textContent = account ? `Вы вошли как ${account.name}` : '';
    element('playerAccountControls').hidden = !account;
    element('openAccountAdmin').hidden = !account?.admin;
    element('start').hidden = !account?.canCreateCampaigns;
    element('campaignImport').hidden = !account?.canCreateCampaigns;
    element('playerNewName').value = account?.name || '';

    const settingUp = setupRequired && showSetup;
    login.hidden = !!account && !settingUp;
    element('playerSetup').hidden = !settingUp;
    setupCode.required = settingUp;
    name.autocomplete = 'username';
    password.autocomplete = settingUp ? 'new-password' : 'current-password';
    element('playerNameLabel').textContent = settingUp ? 'Имя администратора' : 'Имя для входа';
    element('lobbyTitle').textContent = settingUp ? 'Настройка ATLAS' : 'Кампании';
    loginButton.textContent = settingUp ? 'Настроить администратора' : 'Войти';
    setupSwitch.hidden = !setupRequired || !hasAccounts;
    setupSwitch.textContent = settingUp
      ? (account ? 'Закрыть настройку' : 'Войти в существующий аккаунт')
      : 'Настроить администратора';
    onCampaigns(visible);
    if (!visible.size && !status.textContent && !settingUp) {
      status.textContent = account ? 'Доступных кампаний пока нет.' : 'Войдите в аккаунт или откройте приглашение ведущего.';
    }
  }

  function showCampaigns() {
    if (invitation) history.replaceState(null, '', '/');
    invitation = null;
    login.reset();
    status.textContent = '';
    element('lobbyTitle').textContent = 'Кампании';
    element('lobbyCampaigns').hidden = false;
    element('cancelInvitation').hidden = savedLogin.hidden = true;
    element('invitationPasswordHelp').hidden = true;
    element('playerLoginPassword').hidden = false;
    element('playerNameLabel').textContent = 'Имя для входа';
    password.required = true;
    renderCampaigns();
  }

  async function refresh() {
    const saved = new Map(storedCampaigns().map(item => [item.session, item]));
    status.textContent = 'Загрузка кампаний…';
    try {
      const result = await request('status', {
        legacy: Array.from(saved.values(), ({session, key}) => ({session, key})),
      });
      account = result.account;
      legacy = result.legacy.map(item => ({...item, key: saved.get(item.session)?.key}));
      setupRequired = !!result.setupRequired;
      hasAccounts = !!result.hasAccounts;
      showSetup = setupRequired && !account;
      status.textContent = '';
    } catch (error) {
      status.textContent = error.message;
    }
    if (!invitation) {
      renderCampaigns();
      return;
    }
    if (invitation.legacy) {
      login.hidden = false;
      return;
    }
    try {
      const offer = await request('invitation', invitation);
      password.value = offer.password;
      status.textContent = offer.campaign;
      login.hidden = false;
      if (account) {
        savedLogin.textContent = `Принять как ${account.name}`;
        savedLogin.hidden = false;
      }
    } catch (error) {
      status.textContent = error.message;
    }
  }

  if (invitation) {
    element('lobbyCampaigns').hidden = true;
    element('cancelInvitation').hidden = false;
    element('lobbyTitle').textContent = 'Приглашение в кампанию';
    element('playerNameLabel').textContent = invitation.legacy ? 'Ваше имя' : 'Придумайте имя или введите своё';
    element('invitationPasswordHelp').hidden = invitation.legacy;
    element('playerLoginPassword').hidden = invitation.legacy;
    password.required = !invitation.legacy;
  }

  async function signIn(useCookie) {
    loginButton.disabled = savedLogin.disabled = true;
    status.textContent = '';
    try {
      const credentials = {name: name.value.trim(), password: password.value, remember: rememberLogin.checked};
      if (invitation?.legacy) {
        const campaign = await authRequest(fetch, '/api/join', {...invitation, name: credentials.name});
        remember({...campaign, name: 'Игровой стол'});
        showCampaigns();
        await refresh();
      } else {
        if (invitation) {
          account = await request('accept', useCookie ? {...invitation, useCookie} : {...invitation, ...credentials});
        } else if (setupRequired && showSetup) {
          account = await request('setup', {...credentials, code: setupCode.value.trim()});
          setupRequired = false;
          hasAccounts = true;
        } else {
          account = await request('login', credentials);
        }
        hasAccounts = true;
        showSetup = false;
        showCampaigns();
      }
    } catch (error) {
      status.textContent = error.message;
    } finally {
      loginButton.disabled = savedLogin.disabled = false;
    }
  }

  login.onsubmit = event => {event.preventDefault(); void signIn(false);};
  setupSwitch.onclick = () => {
    showSetup = !showSetup;
    status.textContent = '';
    login.reset();
    renderCampaigns();
  };
  savedLogin.onclick = () => signIn(true);
  element('copyPlayerPassword').onclick = () => copy(password.value, 'Скопируйте пароль', toast);
  element('start').onsubmit = async event => {
    event.preventDefault();
    const button = element('startButton');
    button.disabled = true;
    try {
      const name = element('sessionName').value.trim();
      const campaign = await authRequest(fetch, '/api/sessions', {name, useAccount: true});
      enter(campaign);
    } catch (error) {
      status.textContent = error.message;
    } finally {
      button.disabled = false;
    }
  };
  const settings = element('playerCredentialsForm');
  settings.onsubmit = async event => {
    event.preventDefault();
    const button = settings.querySelector('button');
    button.disabled = true;
    try {
      account = await request('credentials', {
        name: element('playerNewName').value.trim(),
        password: element('playerNewPassword').value,
      });
      element('playerNewPassword').value = '';
      element('playerCredentials').open = false;
      renderCampaigns();
      status.textContent = 'Данные аккаунта обновлены во всех кампаниях.';
    } catch (error) {
      status.textContent = error.message;
    } finally {
      button.disabled = false;
    }
  };
  const logout = element('playerLogout');
  logout.onclick = async () => {
    logout.disabled = true;
    try {
      await request('logout', {});
      account = null;
      onLogout();
      showSetup = setupRequired;
      element('playerNewPassword').value = '';
      showCampaigns();
    } catch (error) {
      status.textContent = error.message;
    } finally {
      logout.disabled = false;
    }
  };
  window.addEventListener('pageshow', event => {
    if (event.persisted && !element('lobby').hidden) void refresh();
  });
  void refresh();
}

function bindAccountAdmin(request, openInvitations, refreshLobby) {
  const dialog = element('accountAdmin');
  const accounts = element('adminAccountList');
  const campaigns = element('adminCampaignList');
  const role = element('adminCampaignRole');
  const toggle = element('adminToggleRole');
  const remove = element('adminDeleteAccount');
  const save = element('adminSaveAccess');
  const invitations = element('adminInvitations');
  const status = element('adminStatus');
  let model = {accounts: [], campaigns: []};
  let busy = false;
  const selectedAccount = () => model.accounts.find(item => item.id === accounts.value);
  const selectedCampaign = () => model.campaigns.find(item => item.session === campaigns.value);

  function renderSelection() {
    const account = selectedAccount();
    const campaign = selectedCampaign();
    const currentRole = account?.members[campaign?.session] || 'none';
    toggle.textContent = account?.admin ? 'Снять права администратора' : 'Назначить администратором';
    toggle.disabled = remove.disabled = busy || !account;
    role.disabled = save.disabled = busy || !account || !campaign;
    invitations.disabled = busy || !campaign;
    accounts.disabled = campaigns.disabled = busy;
    role.value = currentRole;
  }

  function replaceOptions(select, options) {
    const selected = select.value;
    select.replaceChildren(...options);
    if (options.some(option => option.value === selected)) select.value = selected;
  }

  async function update(operation, values = {}) {
    if (busy) return;
    busy = true;
    renderSelection();
    status.textContent = 'Загрузка…';
    try {
      if (operation !== 'list') {
        const result = await request('admin', {operation, ...values});
        await refreshLobby();
        if (!result.admin) {
          dialog.close();
          return;
        }
      }
      model = await request('admin', {operation: 'list'});
      replaceOptions(accounts, model.accounts.map(item =>
        new Option(item.name + (item.id === model.self ? ' (вы)' : ''), item.id)));
      replaceOptions(campaigns, model.campaigns.map(item => new Option(item.name, item.session)));
      status.textContent = operation === 'list' ? '' : 'Сохранено';
    } catch (error) {
      status.textContent = error.message;
    } finally {
      busy = false;
      renderSelection();
    }
  }

  element('openAccountAdmin').onclick = () => {
    if (!dialog.open) dialog.showModal();
    void update('list');
  };
  accounts.onchange = campaigns.onchange = renderSelection;
  toggle.onclick = () => {
    const account = selectedAccount();
    if (account) void update('admin', {account: account.id, admin: !account.admin});
  };
  remove.onclick = () => {
    const account = selectedAccount();
    if (account && window.confirm(`Удалить аккаунт «${account.name}» и отозвать его доступ к кампаниям?`)) {
      void update('delete', {account: account.id});
    }
  };
  save.onclick = () => void update('access', {account: accounts.value, session: campaigns.value, role: role.value});
  invitations.onclick = () => {
    const campaign = selectedCampaign();
    if (!campaign) return;
    dialog.close();
    openInvitations(campaign.session);
  };
}

export function bindInvitationDialog({fetch, getSession, headers, toast}) {
  const dialog = element('invitationDialog');
  const address = element('invitationOrigin');
  const select = element('pendingInvitations');
  const link = element('invitationLink');
  const status = element('invitationStatus');
  const copyButton = element('copyInvitation');
  const campaignCreation = element('invitationCampaignCreation');
  const buttons = ['createInvitation', 'rotateInvitation', 'revokeInvitation'].map(element);
  let invitations = [];
  let busy = false;
  let session = '';
  let requestHeaders = {};
  address.value = location.origin;
  try { address.value = localStorage.getItem('atlas-invitation-origin') || address.value; } catch {}

  function renderInvitation() {
    const selected = invitations.find(item => item.token === select.value);
    element('invitationDetails').hidden = !selected;
    element('invitationPassword').value = selected?.password || '';
    campaignCreation.checked = !!selected?.canCreateCampaigns;
    try {
      link.value = selected ? invitationURL(address.value.trim(), session, selected.token) : '';
    } catch {
      link.value = '';
    }
    copyButton.disabled = !link.value;
  }

  async function manage(operation) {
    if (busy) return;
    busy = true;
    buttons.forEach(button => {button.disabled = true;});
    select.disabled = campaignCreation.disabled = true;
    status.textContent = 'Загрузка приглашений…';
    try {
      const url = `/api/auth/invitations?session=${encodeURIComponent(session)}`;
      const send = (action, token) => authRequest(fetch, url, {
        operation: action, token, canCreateCampaigns: action === 'campaignCreation' && campaignCreation.checked,
      }, requestHeaders);
      const previous = select.value;
      let result = await send(operation, previous);
      if (operation === 'list' && !result.invitations.length) result = await send('create', '');
      invitations = result.invitations;
      select.replaceChildren();
      for (const item of invitations) {
        const expiry = new Date(item.expiresAt * 1000).toLocaleDateString('ru-RU');
        select.add(new Option(`До ${expiry} · ${item.token.slice(-4)}`, item.token));
      }
      const selected = result.selected || previous;
      if (invitations.some(item => item.token === selected)) select.value = selected;
      renderInvitation();
      status.textContent = operation === 'rotate' ? 'Пароль обновлён. Ссылка осталась прежней.'
        : operation === 'campaignCreation' ? 'Право сохранено.' : '';
    } catch (error) {
      if (operation === 'campaignCreation') renderInvitation();
      status.textContent = error.message;
    } finally {
      busy = false;
      buttons.forEach(button => {button.disabled = false;});
      select.disabled = campaignCreation.disabled = false;
    }
  }

  function open(campaign, authorization = {}) {
    if (busy) return;
    if (campaign !== session) {
      invitations = [];
      select.replaceChildren();
    }
    session = campaign;
    requestHeaders = authorization;
    if (!dialog.open) dialog.showModal();
    element('invitationDetails').hidden = true;
    void manage('list');
  }
  element('invite').onclick = () => open(getSession(), headers());
  buttons[0].onclick = () => manage('create');
  buttons[1].onclick = () => manage('rotate');
  buttons[2].onclick = () => manage('revoke');
  campaignCreation.onchange = () => manage('campaignCreation');
  select.onchange = renderInvitation;
  address.oninput = renderInvitation;
  copyButton.onclick = async () => {
    try {localStorage.setItem('atlas-invitation-origin', new URL(address.value).origin);} catch {}
    await copy(link.value, 'Скопируйте ссылку для игрока', toast);
  };
  return open;
}
