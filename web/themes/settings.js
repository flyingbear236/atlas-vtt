import {popupClose} from '../ui/popup-close.js';
import {themes, current, accents, accent, accentColor, applyAppearance, saveAppearance} from './theme.js';

export function installAppearance({trigger, animationSetting, redraw}) {
  const dialog = document.createElement('dialog');
  dialog.className = 'atlas-accent-dialog';
  dialog.setAttribute('aria-labelledby', 'appearanceTitle');
  dialog.innerHTML = `
    <h3 id="appearanceTitle">Настройки интерфейса</h3>
    <p class="muted" role="status">Настройки сохраняются в этом браузере.</p>
    <label class="theme-picker">Тема<select></select></label>
    <h4 id="accentTitle">Акцентный цвет интерфейса</h4>
    <div class="atlas-accent-choices" role="group" aria-labelledby="accentTitle"></div>
    <button class="subtle" type="button">Готово</button>`;
  const picker = dialog.querySelector('select');
  const choices = dialog.querySelector('.atlas-accent-choices');
  const status = dialog.querySelector('[role="status"]');
  const done = dialog.querySelector('button');
  if (animationSetting) done.before(animationSetting);
  dialog.prepend(popupClose(() => dialog.close()));
  document.body.append(dialog);

  for (const {id, name, description} of themes) {
    const option = new Option(name, id);
    option.title = description;
    picker.add(option);
  }
  const swatches = [undefined, ...accents];
  for (const choice of swatches) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'subtle';
    button.textContent = choice?.name ?? 'Цвет темы';
    button.onclick = () => choose(current.id, choice?.id);
    choices.append(button);
  }

  function sync() {
    picker.value = current.id;
    swatches.forEach((choice, index) => {
      const button = choices.children[index];
      button.style.setProperty('--swatch', accentColor(choice));
      button.setAttribute('aria-pressed', String(choice === accent));
    });
  }

  function choose(id, accentId) {
    applyAppearance(document.documentElement, {id, accent:accentId});
    sync();
    status.textContent = saveAppearance(window)
      ? 'Настройки сохраняются в этом браузере.'
      : 'Хранилище недоступно. Выбор действует до перезагрузки.';
    redraw();
  }

  picker.onchange = () => choose(picker.value);
  done.onclick = () => dialog.close();
  dialog.onclick = event => { if (event.target === dialog) dialog.close(); };
  trigger.setAttribute('aria-haspopup', 'dialog');
  trigger.onclick = () => {
    trigger.closest('details')?.querySelector('summary')?.focus();
    sync();
    dialog.showModal();
    picker.focus();
  };
}
