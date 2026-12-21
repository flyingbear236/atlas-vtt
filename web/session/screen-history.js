// History contains only IDs. A fresh document must obtain access from the lobby
// again, including when restoring an entry from before a logout.
export function screenHistory(browser, canLeave, restore) {
  const {history} = browser;
  const lobby = {index: 0, session: '', scene: ''};
  let current = history.state?.atlasScreen || lobby;
  if (!history.state?.atlasScreen) history.replaceState({atlasScreen: current}, '');

  function visit(session = '', scene = '', replace = false) {
    if (session === current.session && scene === current.scene) return;
    const next = {index: current.index + (replace ? 0 : 1), session, scene};
    if (replace) history.replaceState({atlasScreen: next}, '');
    else history.pushState({atlasScreen: next}, '');
    current = next;
  }

  browser.addEventListener('popstate', event => {
    const next = event.state?.atlasScreen || lobby;
    const delta = next.index - current.index;
    if (!delta) return;
    // popstate fires after traversal. Undo a blocked step without losing
    // forward entries, then retry it if the character autosave succeeds.
    const from = current;
    if (!canLeave(() => {
      if (current === from) history.go(delta);
    })) {
      history.go(-delta);
      return;
    }
    current = next;
    restore(next);
  });

  return {visit, get current() { return current; }};
}
