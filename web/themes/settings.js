import {popupClose} from '../ui/popup-close.js';
import {themes, current, accents, accent, accentColor, applyAppearance, saveAppearance} from './theme.js';

export function installAppearance({trigger, animationSetting, rpgOptions, rpgSettings, saveControlPreference, redraw}) {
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
  const heading = document.createElement('h4');
  heading.textContent = 'Камера и взгляд в режиме RPG';
  done.before(heading);
  const sliders = rpgOptions.map(({key, label, unit, max, step = 1}) => {
    const row = document.createElement('label');
    row.className = 'rpg-setting';
    const input = document.createElement('input');
    Object.assign(input, {type:'range', min:0, max, step});
    const value = document.createElement('span');
    const display = () => {
      value.textContent = input.value + unit;
      input.setAttribute('aria-valuetext', value.textContent);
    };
    input.oninput = () => {
      display();
      rpgSettings[key] = input.valueAsNumber;
    };
    input.onchange = () => {
      if (!saveControlPreference(key, input.valueAsNumber)) {
        status.textContent = 'Хранилище недоступно. Выбор действует до перезагрузки.';
      }
    };
    row.append(label, value, input);
    done.before(row);
    return () => { input.value = rpgSettings[key]; display(); };
  });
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
    for (const syncSlider of sliders) syncSlider();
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
