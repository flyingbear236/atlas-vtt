export function draftSelection(source, location) {
  const text = String(source || '');
  const bytes = new TextEncoder().encode(text);
  const decoder = new TextDecoder();
  const offset = value => decoder.decode(bytes.subarray(0, value)).replace(/\r\n?/g, '\n').length;
  return [offset(location?.start || 0), offset(location?.end || 0)];
}

const node = (tag, text = '') => {
  const el = document.createElement(tag);
  el.textContent = text;
  return el;
};

const control = (label, action) => {
  const button = node('button', label);
  button.type = 'button';
  button.onclick = action;
  return button;
};

export class RulesetDraftEditor {
  constructor({onCheck, onCancel}) {
    this.onCheck = onCheck;
    this.panel = node('section');
    this.panel.className = 'lb-ruleset-resolver';
    this.panel.hidden = true;
    this.result = null;
    this.index = 0;
    this.busy = false;
    this.selectedFile = '';
    this.original = '';
    this.problems = node('select');
    this.problems.setAttribute('aria-label', 'Конфликт');
    this.problems.onchange = () => this.show(Number(this.problems.value));
    this.files = node('select');
    this.files.setAttribute('aria-label', 'Файл TOML');
    this.files.onchange = () => this.showFile(this.files.value);
    this.message = node('p');
    this.message.setAttribute('role', 'status');
    this.text = node('textarea');
    this.text.rows = 14;
    this.text.spellcheck = false;
    this.text.setAttribute('aria-label', 'Черновик TOML');
    this.text.oninput = () => this.updateButtons();
    this.remove = control('Удалить блок', () => this.deleteBlock());
    this.remove.className = 'danger';
    this.next = control('Далее', () => this.advance());
    this.next.className = 'primary';
    const buttons = node('div');
    buttons.className = 'lb-dialog-actions';
    buttons.append(this.remove, this.next, control('Отмена', onCancel));
    this.panel.append(node('h4', 'Исправление конфликтов'), this.problems, this.message, this.files, this.text, buttons);
  }

  setBusy(value) {
    this.busy = value;
    this.updateButtons();
  }

  reset() {
    this.result = null;
    this.index = 0;
    this.selectedFile = '';
    this.text.value = this.original = '';
    this.panel.hidden = true;
  }

  render(result, draft) {
    const previous = this.selectedFile;
    this.reset();
    const names = Object.keys(result.draftSources || {});
    if (!draft || !result.errors?.length || !names.length) return false;
    this.result = result;
    this.draft = draft;
    this.problems.replaceChildren(...result.errors.map((issue, index) => {
      const option = node('option', `${index + 1} из ${result.errors.length} · ${issue.file || 'Рулсет'}`);
      option.value = String(index);
      return option;
    }));
    this.files.replaceChildren(...names.map(name => {
      const option = node('option', name);
      option.value = name;
      return option;
    }));
    this.panel.hidden = false;
    this.show(0, previous);
    return true;
  }

  get changed() { return this.text.value !== this.original; }

  keepEdit() {
    if (this.result && this.selectedFile && this.changed) {
      this.draft.edits[this.selectedFile] = this.text.value;
      this.original = this.text.value;
      return true;
    }
    return false;
  }

  show(index, previous = '') {
    if (this.keepEdit()) {
      this.onCheck();
      return;
    }
    this.index = index;
    this.problems.value = String(index);
    const issue = this.result.errors[index];
    this.message.textContent = issue.message;
    const sources = this.result.draftSources;
    const file = Object.hasOwn(sources, issue.file) ? issue.file
      : Object.hasOwn(sources, previous) ? previous : Object.keys(sources)[0];
    this.showFile(file);
  }

  showFile(file) {
    if (this.keepEdit()) {
      this.onCheck();
      return;
    }
    this.selectedFile = file;
    this.files.value = file;
    const source = this.result.draftSources[file];
    this.text.value = source;
    this.original = this.text.value;
    this.updateButtons();
    const issue = this.result.errors[this.index];
    if (issue.file === file && issue.location) {
      // Set the scroll position before selecting the original reference.
      const [start, end] = draftSelection(source, issue.location);
      this.text.focus();
      this.text.setSelectionRange(start, end);
      const line = this.text.value.slice(0, start).split('\n').length;
      const lineHeight = parseFloat(getComputedStyle(this.text).lineHeight);
      if (Number.isFinite(lineHeight)) this.text.scrollTop = Math.max(0, line - 4) * lineHeight;
    }
  }

  updateButtons() {
    this.text.disabled = this.files.disabled = this.problems.disabled = this.busy;
    const issue = this.result?.errors[this.index];
    this.remove.disabled = this.busy || this.changed || this.selectedFile !== issue?.file || !issue?.location?.entity;
    this.next.disabled = this.busy || !this.result || (!this.changed && this.result.errors.length < 2);
  }

  advance() {
    if (this.keepEdit()) this.onCheck();
    else this.show((this.index + 1) % this.result.errors.length);
  }

  deleteBlock() {
    const entity = this.result.errors[this.index].location.entity;
    if (!this.draft.delete.some(item => item.file === entity.file && item.kind === entity.kind && item.id === entity.id)) {
      this.draft.delete.push(entity);
    }
    this.onCheck();
  }
}
