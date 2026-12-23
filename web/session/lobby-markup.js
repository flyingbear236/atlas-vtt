import {brand, icon} from './lobby-ui.js';

export function mountLobby(root) {
  root.innerHTML = `
    <main id="atlasGate">
      <div class="entry">
        <div class="entryArt" id="entryArt"><span class="art login-art" aria-hidden="true"></span><section class="tip" id="atlasLoginTip"></section></div>
        <form id="atlasLogin" hidden>
          <div class="logo">${brand}</div>
          <h1 id="atlasLoginTitle">Вход в аккаунт</h1>
          <p id="signedOut" role="status" hidden>${icon('check',16)}Вы вышли из аккаунта</p>
          <div class="loginFields">
            <div id="atlasSetup" class="atlas-setup" hidden><p>Возьмите одноразовый код из консоли сервера и задайте имя и пароль администратора.</p>
              <label for="playerSetupCode">Код настройки</label><input id="playerSetupCode" autocomplete="off" spellcheck="false" maxlength="32"></div>
            <div><label id="atlasNameLabel" for="playerName">Имя для входа</label><div class="insetField">${icon('user',18)}<input id="playerName" name="username" autocomplete="username" maxlength="80" placeholder="Введите имя" required></div></div>
            <div><label for="playerPassword">Пароль</label><div class="insetField">${icon('key',18)}<input id="playerPassword" name="password" type="password" autocomplete="current-password" placeholder="Введите пароль" required>
              <button class="tiny" type="button" id="atlasReveal" aria-label="Показать пароль"></button></div></div>
            <label class="check"><input id="playerRemember" type="checkbox">Запомнить вход на 90 дней</label>
            <p id="atlasLoginError" class="statusLine" role="alert"></p>
            <button type="submit" class="primary" id="playerLoginButton">Войти ${icon('right',16)}</button>
          </div>
          <button type="button" class="link setup-switch" id="playerSetupSwitch" hidden></button>
          <button type="button" class="link setup-switch" id="atlasLegacy" hidden>Сохранённые кампании</button>
        </form>
        <div id="atlasLoading" class="joinForm"><div class="joinBrand">${brand}</div><p role="status">Загрузка ATLAS…</p></div>
      </div>
    </main>
    <main id="atlasJoin" hidden>
      <div class="entry">
        <div class="entryArt"><div id="atlasJoinArt"></div><div class="joinCaption"><div class="joinHeading">${icon('mail')}Приглашение в кампанию</div><h1 id="atlasWorldTitle"></h1><div class="joinMeta" id="atlasJoinFacts"></div></div></div>
        <form class="joinForm" id="atlasJoinForm"><div class="joinBrand">${brand}</div><div id="atlasOffer"></div></form>
      </div>
      <div id="joinFooter"><span id="atlasOfferLabel"></span><button type="button" class="quiet" id="cancelInvitation">Войти без приглашения</button></div>
    </main>
    <header id="atlasLobbyHeader" hidden></header>
    <main id="atlasHub" class="atlas-hub" hidden>
      <section class="tip" id="atlasCampaignTip"></section>
      <div class="title"><h1>Кампании</h1><div class="toolsRight"><button id="campaignImport" type="button" hidden>Импорт ZIP</button><button id="atlasCampaignAdd" class="primary" type="button" hidden>${icon('plus')}<span class="long">Создать кампанию</span><span class="short">Кампания</span></button></div></div>
      <div id="atlasCampaignTools" class="bar"></div>
      <p class="statusLine" id="lobbyStatus" role="status"></p><div id="resumeList" class="shelf" aria-label="Доступные кампании"></div>
    </main>
    <main id="atlasAdmin" hidden>
      <button id="atlasReturnScene" class="link" type="button" hidden>${icon('back')}К сценам</button>
      <div class="title"><h1>Пользователи и доступ</h1><button id="atlasInviteAdd" class="primary" type="button">${icon('mail')}Создать приглашения</button></div>
      <nav id="atlasAccessTabs" aria-label="Управление доступом"></nav>
      <div class="bar" id="atlasAccessTools"></div>
      <p class="statusLine" id="atlasAccessStatus" role="status"></p>
      <div class="board"><div id="atlasAccessScroll" class="scroll"><div id="atlasAccessData"></div></div><div id="atlasAccessActions" class="actions"></div></div>
      <div class="legend" id="atlasAccessLegend"></div>
    </main>
    <div id="atlasMenu" hidden></div>`;
}
