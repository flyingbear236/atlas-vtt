
// Appended to app.js only on the solo profile's local host.
globalThis.__atlasSoloDice = (() => {
  const now = () => performance.now();
  const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
  async function wait(label, predicate, timeout = 25000) {
    const deadline = now() + timeout;
    do {
      if (predicate()) return;
      await delay(16);
    } while (now() < deadline);
    throw Error(label + ' timed out');
  }

  const attempts = [], errors = [];
  const commands = new Map(), events = new Map();
  let phase = 'login', done = false, failure = '', sceneAt, warmupStartedAt, warmupReadyAt, activeRender;

  const originalSetScene = dice.setScene;
  dice.setScene = function (id, userID) {
    originalSetScene.call(this, id, userID);
    if (id && sceneAt === undefined) sceneAt = now();
  };

  // Record delivery before the app can start rendering or show a number
  // synchronously. A socket listener added later sees those events too late.
  const originalHandle = dice.handle;
  dice.handle = function (message) {
    if (message.type === 'rollEvent' && message.event?.userId === dice.userId && message.sceneId === dice.sceneId) {
      const sample = attempts.find(row => row.sentAt !== undefined && !row.eventId && row.ackAt === undefined);
      if (!sample || events.has(message.event.id)) {
        errors.push('unmatched or duplicate live roll event');
      } else {
        sample.liveAt = now();
        sample.eventId = message.event.id;
        events.set(sample.eventId, sample);
      }
    }
    return originalHandle.call(this, message);
  };

  const originalReceipt = dice.handleReceipt;
  dice.handleReceipt = function (command, message) {
    const sample = commands.get(command.client + '/' + command.seq);
    if (sample) {
      sample.ackAt = now();
      sample.ackId = message.rollEvent?.id;
      sample.receiptError = message.error || '';
      // Receipts carry the event if a reconnect replaced its live delivery.
      if (!sample.eventId && sample.ackId) {
        sample.eventId = sample.ackId;
        events.set(sample.eventId, sample);
      }
    }
    return originalReceipt.call(this, command, message);
  };

  const originalSend = WebSocket.prototype.send;
  WebSocket.prototype.send = function (data) {
    const command = JSON.parse(data);
    if (command.type === 'roll') {
      const key = command.client + '/' + command.seq;
      const sample = commands.get(key) || attempts.find(row => !row.disabled && row.sentAt === undefined);
      if (sample) {
        sample.sentAt ??= now();
        sample.sends = (sample.sends || 0) + 1;
        commands.set(key, sample);
      } else {
        errors.push('sent a roll without a click');
      }
    }
    return originalSend.call(this, data);
  };

  const originalEnqueue = diceAnimator.enqueue;
  diceAnimator.enqueue = function (event) {
    const sample = events.get(event.id);
    if (!sample) return originalEnqueue.call(this, event);
    sample.queueDepth = this.pending.length;
    sample.busyAtArrival = this.working;
    sample.enqueuedAt = now();
    sample.animated = originalEnqueue.call(this, event);
    sample.pendingAfterEnqueue = this.pending.length;
    return sample.animated;
  };

  const originalError = diceAnimator.onError;
  diceAnimator.onError = function (error) {
    const sample = events.get(this.active?.id);
    if (sample) sample.rendererError = String(error);
    else errors.push(String(error));
    originalError(error);
  };

  const instrumented = new WeakSet();
  const originalInit = DiceRendererAdapter.prototype.init;
  DiceRendererAdapter.prototype.init = async function (...args) {
    if (!this.box?.initialized) warmupStartedAt ??= now();
    const result = await originalInit.apply(this, args);
    warmupReadyAt ??= now();
    const box = this.box;
    if (!box || instrumented.has(box)) return result;
    instrumented.add(box);

    const originalBoxRoll = box.roll;
    box.roll = function (...args) {
      if (activeRender) activeRender.boxRollAt = now();
      return originalBoxRoll.apply(this, args);
    };
    const originalSimulation = box.simulateThrow;
    box.simulateThrow = function (...args) {
      const started = now();
      try {
        return originalSimulation.apply(this, args);
      } finally {
        if (activeRender) activeRender.simulationMs = now() - started;
      }
    };
    const renderer = box.renderer, originalRender = renderer.render;
    renderer.render = function (...args) {
      const result = originalRender.apply(this, args);
      if (activeRender && activeRender.frameAt === undefined && box.rolling && box.diceList?.length) {
        activeRender.frameAt = now();
        activeRender.soundReadyAtFrame = Boolean(box.sounds);
      }
      return result;
    };
    return result;
  };

  const originalPredetermined = DiceRendererAdapter.prototype.renderPredetermined;
  DiceRendererAdapter.prototype.renderPredetermined = async function (event) {
    const sample = events.get(event.id);
    if (!sample) return originalPredetermined.call(this, event);
    activeRender = sample;
    sample.renderAt = now();
    try {
      return await originalPredetermined.call(this, event);
    } finally {
      if (activeRender === sample) activeRender = null;
    }
  };

  const originalTotal = dice.showTotal;
  dice.showTotal = function (event, animated) {
    originalTotal.call(this, event, animated);
    const sample = events.get(event.id);
    const value = this.overlay.querySelector('strong')?.textContent;
    if (sample && !this.overlay.hidden && value?.length) {
      sample.totalAt ??= now();
      sample.displayedTotal = Number(value);
      sample.expectedTotal = event.total;
    }
  };

  function click() {
    const sample = {
      phase, clickAt: now(), disabled: dice.submit.disabled,
      rendererReady: Boolean(diceAnimator.renderer?.box?.initialized),
      animationsPending: diceAnimator.pending.length, animationRunning: diceAnimator.working,
    };
    attempts.push(sample);
    dice.submit.click();
    return sample;
  }

  // Once the receipt arrives and the animator drains, a missing frame or
  // result is evidence to report. Waiting for the missing event hides it.
  const confirmed = sample => sample.disabled || sample.ackAt !== undefined;
  const idle = () => !diceAnimator.working && !diceAnimator.pending.length;

  async function run(session, scene, account, idleRolls, idleGapMs, burstClicks, burstGapMs) {
    const response = await fetch('/api/auth/login', {
      method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({name: account.name, password: account.password}),
    });
    if (!response.ok) throw Error('solo dice login: HTTP ' + response.status);
    const access = (await response.json()).campaigns.find(row => row.session === session && row.member === account.member);
    if (!access) throw Error('solo dice membership missing');
    enter(access);
    await wait('solo dice campaign', () => campaign?.id === session && campaign.scenes.some(row => row.id === scene));
    openScene(scene);
    const quick = dice.root.diceUI.quick;
    await wait('quick-roll UI', () => dice.sceneId === scene && state?.scene?.id === scene && !quick.hidden);
    if (!isGM(state.you) || state.you.id !== account.member ||
        Object.values(state.online).filter(Boolean).length !== 1) throw Error('expected exactly one connected GM');
    if (dice.expression.value !== '1d20' || dice.animation.value !== 'all') throw Error('unexpected fresh dice settings');
    quick.click();
    if (dice.root.hidden) throw Error('quick-roll panel did not open');

    phase = 'initial';
    const first = click();
    await wait('first roll', () => confirmed(first) && idle());

    phase = 'idle';
    await wait('settled scene and warm renderer', () => state?.elements?.battlefield && memory.size > 0 &&
      !activeLoads && !pending.size && !regionInFlight && diceAnimator.renderer?.box?.initialized);
    for (let i = 0; i < idleRolls; i++) {
      await delay(idleGapMs);
      const sample = click();
      await wait('idle roll ' + (i + 1), () => confirmed(sample) && idle());
    }

    phase = 'burst';
    const start = now();
    const burst = [];
    for (let i = 0; i < burstClicks; i++) {
      if (i) await delay(Math.max(0, start + i * burstGapMs - now()));
      burst.push(click());
    }
    // The animator can attempt nine rolls serially, each with a 20 s timeout.
    await wait('burst receipts and animation drain', () => burst.every(confirmed) && idle(), 190000);
  }

  return {
    start(...args) {
      run(...args).catch(error => { failure = String(error); }).finally(() => { done = true; });
      return true;
    },
    status: () => ({phase, done}),
    report: () => ({sceneAt, warmupStartedAt, warmupReadyAt, attempts, errors, failure}),
  };
})();
