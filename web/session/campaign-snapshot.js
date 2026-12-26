const formats = {
  savegame: ['Сохранение', 'Сцены, правила, медиатека и текущее состояние игры. Выберите для переноса или продолжения партии.'],
  template: ['Шаблон', 'Сцены, правила и материалы для новой партии. Без расставленных токенов, хода боя и истории игроков.'],
  archive: ['Архив с историей', 'Сохранение вместе с доступными журналами действий, бросков и изменений.'],
  library: ['Библиотека', 'Рулсет, персонажи и файлы для переноса в существующую кампанию через «Импорт файлов».']
};

export function bindCampaignSnapshots({fetch, enter, download}) {
  const get = id => document.getElementById(id);
  const dialog = get('snapshotDialog');
  const mode = get('snapshotMode');
  const media = get('snapshotMedia');
  const obstacles = get('snapshotObstacles');
  const input = get('snapshotFile');
  const name = get('snapshotName');
  const submit = get('snapshotSubmit');
  const cancel = get('snapshotCancel');
  const status = get('snapshotStatus');
  let importing = false;
  let checked = null;
  let busy = false;

  function reset() {
    checked = null;
    status.textContent = get('snapshotSummary').textContent = '';
    get('snapshotNameLabel').hidden = true;
    submit.textContent = importing ? 'Проверить' : 'Скачать ZIP';
    submit.disabled = importing && !input.files.length;
  }
  function open(isImport) {
    importing = isImport;
    get('campaignMenu').open = false;
    get('snapshotTitle').textContent = importing ? 'Создать кампанию из ZIP' : 'Экспорт кампании';
    get('snapshotExport').hidden = importing;
    get('snapshotImport').hidden = !importing;
    mode.value = 'savegame';
    media.checked = true;
    obstacles.checked = false;
    media.onchange();
    mode.onchange();
    input.value = '';
    reset();
    dialog.showModal();
  }
  get('campaignExport').onclick = () => open(false);
  get('campaignImport').onclick = () => open(true);
  mode.onchange = () => {
    get('snapshotDescription').textContent = formats[mode.value][1];
    get('snapshotLibrary').hidden = mode.value !== 'library';
  };
  media.onchange = () => {get('snapshotMediaHint').hidden = !media.checked;};
  input.onchange = reset;
  dialog.oncancel = event => {if (busy) event.preventDefault();};
  submit.onclick = async () => {
    if (busy || submit.disabled) return;
    const file = input.files[0];
    if (importing && (!file || checked && checked.file !== file)) return reset();
    busy = submit.disabled = cancel.disabled = input.disabled = mode.disabled = name.disabled = media.disabled = obstacles.disabled = true;
    status.textContent = importing ? checked ? 'Создаём кампанию…' : 'Проверяем ZIP…' : 'Собираем ZIP…';
    try {
      if (!importing) {
        if (mode.value === 'library') {
          await download('/api/definitions/package/export', 'atlas-export.zip', {
            includeMedia: String(media.checked), includeObstacles: String(obstacles.checked)
          });
        } else {
          await download('/api/campaign/export', 'atlas-' + mode.value + '.zip', {mode: mode.value, profile: 'private'});
        }
        dialog.close();
        return;
      }
      const path = checked ? 'apply?' + new URLSearchParams({digest: checked.digest, name: name.value.trim()}) : 'preview';
      const response = await fetch('/api/campaign/import/' + path, {method: 'POST', headers: {'Content-Type': 'application/zip'}, body: file});
      if (!response.ok) {
        if (response.status === 409) reset();
        throw new Error(await response.text());
      }
      const data = await response.json();
      if (checked) {
        dialog.close();
        enter(data);
        return;
      }
      get('snapshotSummary').textContent = formats[data.mode][0] + ' · Сцен ' + data.scenes + ' · Токенов ' + data.tokens + ' · Персонажей ' + data.characters + ' · Изображений ' + data.media;
      name.value = data.name;
      get('snapshotNameLabel').hidden = false;
      status.textContent = data.pendingActions > 1
        ? 'Несколько игроков ещё выбирают действия. В копии эти действия прервутся. Чтобы сохранить их результат, завершите их перед экспортом.'
        : '';
      checked = {file, digest: data.digest};
      submit.textContent = 'Создать копию';
    } catch (error) {
      status.textContent = error.message;
    } finally {
      busy = submit.disabled = cancel.disabled = input.disabled = mode.disabled = name.disabled = media.disabled = obstacles.disabled = false;
    }
  };
}
