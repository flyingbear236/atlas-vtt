
// Appended to app.js by the load profiles on their local test server.
globalThis.__atlasCombatProfile = (() => {
  const now = () => performance.timeOrigin + performance.now();
  const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
  const wait = async (label, predicate) => {
    const deadline = now() + 18000;
    do {
      const result = predicate();
      if (result) return result;
      await delay(25);
    } while (now() < deadline);
    throw Error(label + ' timed out');
  };
  const hpSelector = '#characterLayoutContent [data-sheet-item="stat:hp"] [role="progressbar"]';
  const hpCard = () => document.querySelector(hpSelector);
  const hpValue = () => Number(hpCard()?.getAttribute('aria-valuenow') ?? NaN);
  let tokenID, characterID, sceneID, wire, strike, hp, hpObserver, accessRun, measuring = false;
  const frameSamples = [];
  const diceErrors = [];

  const listener = event => {
    const message = JSON.parse(event.data);
    if (message.type === 'ack' && wire?.key &&
        wire.key === message.client + '/' + message.seq && !wire.ack) {
      wire.ack = message;
      wire.ackAt = now();
    }
    if (hp && !hp.id && message.characterId === characterID && message.executionId &&
        (message.type === 'characterDelta' || message.type === 'characterSnapshot')) {
      hp.id = message.executionId;
    }
  };
  const sockets = new WeakSet();
  const originalSend = WebSocket.prototype.send;
  WebSocket.prototype.send = function (data) {
    if (!sockets.has(this)) {
      sockets.add(this);
      this.addEventListener('message', listener, {capture: true});
    }
    if (wire && !wire.key) {
      const command = JSON.parse(data);
      if (command.type === wire.type) {
        wire.key = command.client + '/' + command.seq;
        wire.command = command;
      }
    }
    return originalSend.call(this, data);
  };

  const startCommand = type => {
    wire = {type};
    return wire;
  };
  const acknowledgment = async command => {
    const ack = await wait(command.type + ' receipt', () => command.ack);
    if (ack.error || ack.replayed) throw Error(command.type + ' rejected or replayed: ' + JSON.stringify(ack));
    return ack;
  };

  const originalError = diceAnimator.onError;
  diceAnimator.onError = error => {
    if (diceErrors.length < 20) diceErrors.push(String(error));
    originalError(error);
  };
  const ownStrike = event => {
    if (!strike || event.characterId !== characterID || event.actionId !== 'strike') return null;
    if (strike.id && strike.id !== event.id) return null;
    strike.id = event.id;
    return strike;
  };
  const originalRoll = DiceRendererAdapter.prototype.renderPredetermined;
  DiceRendererAdapter.prototype.renderPredetermined = async function (event) {
    const sample = ownStrike(event);
    if (!sample) return originalRoll.call(this, event);
    sample.cold = !this.box?.initialized;
    await this.init();
    const box = this.box;
    const renderer = box.renderer;
    const originalRender = renderer.render;
    renderer.render = function (...args) {
      const result = originalRender.apply(this, args);
      if (!sample.frameAt && box.rolling && box.diceList?.length) {
        sample.frameAt = now();
        sample.soundReadyAtFirstFrame = Boolean(box.sounds);
      }
      return result;
    };
    try {
      return await originalRoll.call(this, event);
    } finally {
      renderer.render = originalRender;
    }
  };
  const originalShowTotal = dice.showTotal;
  dice.showTotal = function (event, animated) {
    originalShowTotal.call(this, event, animated);
    if (this.overlayActionID === event.id && !this.overlay.hidden) {
      const sample = ownStrike(event);
      if (sample && !sample.resultAt) sample.resultAt = now();
    }
  };
  const originalDraw = draw;
  draw = function (time) {
    if (!measuring) return originalDraw(time);
    const started = performance.now();
    originalDraw(time);
    if (frameSamples.length < 40000) frameSamples.push(performance.now() - started);
  };

  const tab = async name => {
    const button = await wait(name + ' tab', () => document.querySelector('#characterLayoutTabs [data-tab-id="' + name + '"]'));
    if (button.getAttribute('aria-selected') !== 'true') button.click();
  };
  const showHP = async () => {
    await tab('stats');
    const sections = '#characterLayoutContent .character-action-section-tabs [role="tab"]';
    const count = document.querySelectorAll(sections).length;
    for (let i = 0; i < count && !hpCard(); i++) {
      document.querySelectorAll(sections)[i]?.click();
    }
    await wait('visible HP card', () => !$('characterPanel').inert && hpCard() && Number.isFinite(hpValue()));
  };
  const mapReady = () => state?.scene?.id === sceneID && state.elements?.battlefield &&
    Object.keys(state.tokens).length === 40 && memory.size > 0 &&
    activeLoads === 0 && pending.size === 0 && !regionInFlight && failures.size === 0;
  const assetTraffic = () => performance.getEntriesByType('resource').reduce((total, entry) => {
    if (new URL(entry.name).pathname.startsWith('/api/asset/')) {
      total.requests++;
      total.bytes += entry.transferSize;
    }
    return total;
  }, {requests: 0, bytes: 0});
  const openOwnSheet = async () => {
    if (isEditorView()) {
      // Use the same selection as a GM clicking a token on the map.
      if (selected !== tokenID) select(tokenID);
    } else {
      $('objectsTab').click();
      const row = await wait('participant token', () => document.querySelector('[data-token-id="' + tokenID + '"] .token-row-main'));
      if (selected !== tokenID) row.click();
    }
    await wait('open participant sheet', () => selected === tokenID && characterWatch.snapshot?.characterId === state.tokens?.[tokenID]?.characterInstanceId);
    await showHP();
  };

  async function join(session, client, combat, startedAt = now()) {
    let response, throttled = 0;
    do {
      response = await fetch('/api/auth/login', {
        method: 'POST', headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({name: client.name, password: client.password}),
      });
      if (response.status !== 429 || combat) break;
      throttled++;
      await response.text();
      await delay(100);
    } while (now() - startedAt < 18000);
    if (!response.ok) throw Error('profile login failed: ' + response.status);
    const account = await response.json();
    const authAt = now();
    const access = account.campaigns.find(c => c.session === session && c.member === client.member);
    if (!access) throw Error('profile membership missing');
    if (combat) {
      // Force one renderer-cold throw. Subsequent throws reuse it.
      diceAnimator.warmup = () => Promise.resolve();
      dice.animation.value = 'all';
      dice.animation.dispatchEvent(new Event('change'));
    }
    enter(access);
    const scene = await wait('campaign', () => campaign?.id === session && campaign.scenes?.[0]);
    const campaignAt = now();
    sceneID = scene.id;
    openScene(sceneID);
    tokenID = client.token;
    await wait('scene and dice history', () => state?.scene?.id === sceneID && actionGeneration !== null);
    const sceneAt = now();
    if (Boolean(isGM(state.you)) !== client.gm) throw Error('unexpected profile role');
    fit();
    await wait('participant in loaded region', () => state.tokens?.[tokenID]);
    await openOwnSheet();
    characterID = characterWatch.snapshot.characterId;
    fit(); // Opening the sheet can change the size of the canvas.
    const sheetAt = now();
    await new Promise(resolve => requestAnimationFrame(resolve));
    await wait('map tiles and all combat tokens', mapReady);
    return {startedAt, authAt, campaignAt, sceneAt, sheetAt, readyAt: now(), throttled, traffic: assetTraffic()};
  }

  async function reconnect(startedAt) {
    const previous = socket, priorCampaign = campaign, priorWatch = characterWatch.request;
    const health = hpValue();
    if (previous?.readyState !== WebSocket.OPEN || !Number.isFinite(health)) throw Error('profile was disconnected before the wave');
    const traffic = assetTraffic();
    previous.close();
    await wait('replacement socket', () => socket !== previous && socket?.readyState === WebSocket.OPEN);
    const socketAt = now();
    await wait('restored campaign', () => campaign && campaign !== priorCampaign && campaign.id === priorCampaign.id);
    const campaignAt = now();
    await wait('restored scene', () => state?.scene?.id === sceneID && actionGeneration !== null);
    const sceneAt = now();
    await wait('restored sheet subscription', () => characterWatch.request > priorWatch &&
      characterWatch.snapshot?.characterId === characterID);
    // The scene reopens and clears the visible selection.
    await wait('participant in restored region', () => state.tokens?.[tokenID]);
    await openOwnSheet();
    if (hpValue() !== health) throw Error('reopened sheet health differs');
    const sheetAt = now();
    fit();
    await new Promise(resolve => requestAnimationFrame(resolve));
    await wait('restored map tiles and tokens', mapReady);
    const after = assetTraffic();
    return {startedAt, socketAt, campaignAt, sceneAt, sheetAt, readyAt: now(),
      traffic: {requests: after.requests - traffic.requests, bytes: after.bytes - traffic.bytes}};
  }

  const scheduleAccess = (at, operation) => {
    accessRun = {};
    const run = accessRun;
    setTimeout(async () => {
      try {
        run.sample = await operation(now());
      } catch (error) {
        run.error = String(error);
      }
    }, Math.max(0, at - now()));
    return true;
  };
  const pointer = (type, x, y) => {
    const rect = canvas.getBoundingClientRect();
    const px = (x - camera.x) * camera.scale;
    const py = (y - camera.y) * camera.scale;
    if (px < 0 || py < 0 || px >= rect.width || py >= rect.height) {
      throw Error('token is outside the combat viewport: ' + JSON.stringify({x, y, px, py}));
    }
    canvas.dispatchEvent(new PointerEvent(type, {
      bubbles: true, cancelable: true, pointerId: 71, pointerType: 'mouse', isPrimary: true,
      button: type === 'pointermove' ? -1 : 0, buttons: type === 'pointerup' ? 0 : 1,
      clientX: rect.left + px, clientY: rect.top + py,
    }));
  };
  const strikeSelectionOpen = () => {
    const request = actionTargetPicker.request;
    return request?.sceneId === sceneID &&
      request.action.actionId === 'strike' && request.action.characterId === characterID &&
      actionTargetPicker.selector === 'select(character)';
  };

  return {
    async join(session, client, combat) {
      await join(session, client, combat);
      return true;
    },
    loginAt(at, session, client) {
      return scheduleAccess(at, startedAt => join(session, client, false, startedAt));
    },
    reconnectAt(at) {
      return scheduleAccess(at, reconnect);
    },
    async accessResult() {
      return wait('profile access result', () => {
        if (accessRun.error) throw Error(accessRun.error);
        return accessRun.sample;
      });
    },
    startFrames() {
      measuring = true;
      return true;
    },
    async advance(expectedToken, start) {
      if (mapTools.tracker.hidden) mapTools.initiativeButton.click();
      if (Boolean(state.initiative?.inCombat) === start || mapTools.next.disabled) throw Error('wrong initiative state');
      const command = startCommand('initiativeUpdate');
      mapTools.next.click();
      await acknowledgment(command);
      await wait('next active token', () => state.initiative?.inCombat && state.initiative.active === expectedToken);
      return true;
    },
    async move(forward) {
      await wait('combat movement available', () => state.initiative?.active === tokenID &&
        state.initiative?.movementReady?.includes(tokenID) && state.tokens?.[tokenID]);
      const {x, y} = state.tokens[tokenID];
      const dx = forward ? 36 : -36;
      const command = startCommand('combatMove');
      pointer('pointerdown', x, y);
      pointer('pointermove', x + dx / 2, y);
      await delay(70);
      pointer('pointerup', x + dx, y);
      await acknowledgment(command);
      await wait('confirmed token position', () => Math.abs(state.tokens[tokenID].x - (x + dx)) < 8);
      return true;
    },
    async observeHP() {
      await showHP();
      const previousEffects = new Set((characterWatch.snapshot.timedEffects || []).map(effect => effect.id));
      hp = {before: hpValue(), previousEffects, id: '', at: 0};
      hpObserver?.disconnect();
      hpObserver = new MutationObserver(() => {
        if (hp.id && !hp.at && hpValue() === hp.before - 1) hp.at = now();
      });
      hpObserver.observe($('characterLayoutContent'), {
        subtree: true, childList: true, attributes: true, attributeFilter: ['aria-valuenow'],
      });
      return true;
    },
    async aim() {
      await tab('actions');
      const row = await wait('strike card', () => document.querySelector('#characterLayoutContent [data-action-id="strike"].is-runnable'));
      const button = row.matches('button') ? row : row.querySelector('.character-source-roll-content');
      if (!button || button.disabled) throw Error('strike is disabled');
      button.click();
      await wait('strike target selection', strikeSelectionOpen);
      return true;
    },
    strikeAt(targetID, scheduledAt) {
      const target = state.tokens[targetID];
      if (!target || !strikeSelectionOpen()) throw Error('strike target selection unavailable');
      strike = {target: target.characterInstanceId, startedAt: 0};
      setTimeout(() => {
        try {
          const current = state.tokens[targetID];
          strike.command = startCommand('actionExecute');
          strike.startedAt = now();
          pointer('pointerdown', current.x, current.y);
          pointer('pointerup', current.x, current.y);
        } catch (error) {
          strike.error = String(error);
        }
      }, Math.max(0, scheduledAt - now()));
      return true;
    },
    async strikeResult() {
      await wait('strike input', () => {
        if (strike.error) throw Error(strike.error);
        return strike.command;
      });
      const ack = await acknowledgment(strike.command);
      if (!ack.action?.executionId || strike.command.command.action?.target?.characterId !== strike.target ||
          strike.id && strike.id !== ack.action.executionId) throw Error('unexpected strike receipt');
      strike.id = ack.action.executionId;
      strike.ackAt = strike.command.ackAt;
      await wait('first dice frame and result', () => {
        if (diceErrors.length) throw Error(diceErrors.join('\n'));
        return strike.frameAt && strike.resultAt;
      });
      const {id, cold, soundReadyAtFirstFrame, startedAt, ackAt, frameAt, resultAt} = strike;
      strike = null;
      return {id, cold, soundReadyAtFirstFrame, startedAt, ackAt, frameAt, resultAt};
    },
    async hpResult() {
      await wait('visible HP change and timed effect', () => hp.at &&
        characterWatch.snapshot?.timedEffects?.some(effect => effect.name === 'Пошатнулся' && !hp.previousEffects.has(effect.id)));
      hpObserver.disconnect();
      const {id, at} = hp;
      hp = null;
      return {id, at};
    },
    async finish() {
      measuring = false;
      await wait('dice animation queue to drain', () => !diceAnimator.working && !diceAnimator.pending.length);
      if (diceErrors.length) throw Error(diceErrors.join('\n'));
      frameSamples.sort((a, b) => a - b);
      const samples = frameSamples.length;
      return {
        samples,
        p95Ms: frameSamples[Math.ceil(samples * .95) - 1] ?? 0,
        maxMs: frameSamples.at(-1) ?? 0,
      };
    },
  };
})();
