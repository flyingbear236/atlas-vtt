import test from 'node:test';
import assert from 'node:assert/strict';
import {screenHistory} from './screen-history.js';

function tab(canLeave = () => true) {
  const entries = [null], restored = [];
  let index = 0, pop;
  const history = {
    get state() { return entries[index]; },
    replaceState(state) { entries[index] = structuredClone(state); },
    pushState(state) { entries.splice(++index, Infinity, structuredClone(state)); },
    go(delta) {
      if (index + delta < 0 || index + delta >= entries.length) return;
      index += delta;
      pop({state: this.state});
    },
  };
  const reload = () => screenHistory({
    history, addEventListener(name, fn) { assert.equal(name, 'popstate'); pop = fn; },
  }, canLeave, target => restored.push([target.session, target.scene]));
  return {screens: reload(), reload, history, entries, restored};
}

test('scene exit is a separate step, including after a trip to the campaign list', () => {
  const {screens, history, entries, restored, reload} = tab();
  screens.visit('city');
  screens.visit('city', 'square');
  screens.visit('city', 'square');
  screens.visit('city');
  history.go(-1);
  history.go(1);
  screens.visit();
  const lobby = reload();
  assert.equal(lobby.current.session, '');
  history.go(-1);
  const campaign = reload();
  campaign.visit('city');
  history.go(-1);
  history.go(-1);
  history.go(-1);
  history.go(1);
  assert.equal(entries.length, 5);
  assert.deepEqual(restored, [
    ['city','square'], ['city',''], ['city',''], ['city','square'],
    ['city',''], ['',''], ['city',''],
  ]);
});

test('missing scene replaces just its entry and a new scene branches from there', () => {
  const {screens, history, entries} = tab();
  screens.visit('city');
  screens.visit('city', 'removed');
  screens.visit('city', 'square');
  history.go(-1);
  screens.visit('city', '', true);
  history.go(1);
  assert.equal(screens.current.scene, 'square');
  history.go(-1);
  assert.equal(screens.current.scene, '');
  screens.visit('city', 'river');
  history.go(1);
  assert.equal(screens.current.scene, 'river');
  assert.equal(entries.length, 4);
});

test('blocked traversal keeps forward history and successful autosave retries once', () => {
  let retry, blocked = true;
  const {screens, history, restored, entries} = tab(afterSave => {
    if (!blocked) return true;
    retry = afterSave;
    return false;
  });
  screens.visit('city');
  screens.visit('city', 'river');
  screens.visit('city', 'square');
  history.go(-2);
  assert.deepEqual(history.state.atlasScreen, screens.current);
  assert.equal(screens.current.scene, 'square');
  assert.deepEqual(restored, []);
  blocked = false;
  retry();
  history.go(1);
  assert.deepEqual(restored, [['city',''], ['city','river']]);
  assert.equal(entries.length, 4);
});
