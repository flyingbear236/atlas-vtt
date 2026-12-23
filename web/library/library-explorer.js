import {RulesetDraftEditor} from '../rules/ruleset-draft.js';

// The server's /api/library response owns paths and file kinds. Only navigation
// state, selection and pending user actions live in this component.
export const libraryParent = path => path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
export const libraryBasename = path => path.slice(path.lastIndexOf('/') + 1);
export function libraryHierarchy(tree) {
  const directories = new Set(tree?.directories || []);
  for (const f of tree?.files || []) for (let dir = libraryParent(f.path); dir; dir = libraryParent(dir)) directories.add(dir);
  const folders = new Map([['', {path: '', children: [], files: []}]]);
  for (const dir of [...directories].sort((a,b)=>a.split('/').length-b.split('/').length || a.localeCompare(b))) folders.set(dir,{path:dir,children:[],files:[]});
  for (const dir of folders.keys()) if (dir) folders.get(libraryParent(dir))?.children.push(folders.get(dir));
  for (const file of tree?.files || []) folders.get(libraryParent(file.path))?.files.push(file);
  const cmp=(a,b)=>libraryBasename(a.path).localeCompare(libraryBasename(b.path),'ru',{sensitivity:'base'});
  for (const folder of folders.values()) {folder.children.sort(cmp);folder.files.sort(cmp);}
  return folders.get('');
}
export function libraryGalleryGroups(tree) {
  const groups = new Map();
  for (const file of tree?.files || []) if (file.type === 'image') {
    const dir = libraryParent(file.path);
    if (!groups.has(dir)) groups.set(dir, []);
    groups.get(dir).push(file);
  }
  return [...groups.entries()].sort(([a],[b])=>a.localeCompare(b,'ru')).map(([path,files])=>({path,files:files.sort((a,b)=>a.path.localeCompare(b.path,'ru'))}));
}
function element(tag, className='', content='') {
  const el=document.createElement(tag);if(className)el.className=className;if(content)el.textContent=content;return el;
}
function button(label,action,className='subtle') {
  const el=element('button',className,label);el.type='button';el.onclick=action;return el;
}
function humanSize(bytes){return bytes>=1048576?(bytes/1048576).toFixed(1)+' МиБ':bytes>=1024?(bytes/1024).toFixed(0)+' КиБ':(bytes||0)+' Б';}
function iconButton(icon,label,action){const b=button(icon,action,'subtle lb-icon');b.setAttribute('aria-label',label);b.title=label;return b;}

export function rulesetCharacterImpactText(character) {
  const owners=character.owners?.length ? (character.scenes?.length?'управление — ':'последнее управление — ')+character.owners.join(', ') : 'NPC';
  const scenes=character.scenes?.length ? 'сцены — '+character.scenes.join(', ') : 'вне сцен';
  const action=character.recreated ? 'будет пересоздан; размещение и управление сохранятся' : 'будет удалён';
  return `${character.name||character.id} — ${owners}, ${scenes}. ${character.reason}. ${action}.`;
}

// Blob parts reference original File objects. Only one file is read into RAM
// at a time for CRC32; the archive is not duplicated in a large byte array.
function crc32(data){let crc=0xffffffff;for(const b of data){crc^=b;for(let i=0;i<8;i++)crc=(crc>>>1)^((crc&1)?0xedb88320:0);}return (crc^0xffffffff)>>>0;}
export async function libraryFilesZip(files, prefix='', appearanceDigests) {
  const encoder=new TextEncoder(), local=[],central=[];let offset=0;
  for(const file of await reuseAppearanceFiles(files,appearanceDigests)){
    const name=prefix+file.name,encoded=encoder.encode(name);
    if(!name || name.includes('\\') || name.startsWith('/') || name.split('/').some(part=>!part||part==='.'||part==='..') || encoded.length>65535 || file.size>0xffffffff)throw Error(`Недопустимый файл ${name}`);
    const checksum=crc32(new Uint8Array(await file.arrayBuffer()));
    const header=new Uint8Array(30+encoded.length),h=new DataView(header.buffer);
    h.setUint32(0,0x04034b50,true);h.setUint16(4,20,true);h.setUint16(6,0x800,true);h.setUint16(8,0,true);h.setUint32(14,checksum,true);h.setUint32(18,file.size,true);h.setUint32(22,file.size,true);h.setUint16(26,encoded.length,true);header.set(encoded,30);
    local.push(header,file);
    const record=new Uint8Array(46+encoded.length),c=new DataView(record.buffer);
    c.setUint32(0,0x02014b50,true);c.setUint16(4,20,true);c.setUint16(6,20,true);c.setUint16(8,0x800,true);c.setUint32(16,checksum,true);c.setUint32(20,file.size,true);c.setUint32(24,file.size,true);c.setUint16(28,encoded.length,true);c.setUint32(42,offset,true);record.set(encoded,46);central.push(record);
    offset+=header.length+file.size;
  }
  if(files.length>65535||offset>0xffffffff)throw Error('Слишком много файлов для одного импорта');
  const end=new Uint8Array(22),view=new DataView(end.buffer),centralSize=central.reduce((n,p)=>n+p.length,0);
  view.setUint32(0,0x06054b50,true);view.setUint16(8,files.length,true);view.setUint16(10,files.length,true);view.setUint32(12,centralSize,true);view.setUint32(16,offset,true);
  return new File([...local,...central,end],'library-files.zip',{type:'application/zip'});
}

async function reuseAppearanceFiles(files,digests){
  if(!digests?.length||!globalThis.crypto?.subtle)return files;
  const known=new Set(digests),result=[];
  for(const file of files){
    if(!/\.json$/i.test(file.name)||file.size>4*1048576){result.push(file);continue;}
    const bytes=await crypto.subtle.digest('SHA-256',await file.arrayBuffer());
    const sha256=[...new Uint8Array(bytes)].map(byte=>byte.toString(16).padStart(2,'0')).join('');
    result.push(known.has(sha256)?new File([JSON.stringify({format:'atlas-appearance-pack-reference',sha256})],file.name,{type:'application/json'}):file);
  }
  return result;
}

export class ViewportPreviews {
  constructor(load){this.load=load;this.pending=[];this.queued=new Set();this.active=new Map();this.urls=new Map();this.visible=new Set();this.limit=4;this.closed=false;
    this.observer=typeof IntersectionObserver==='undefined'?null:new IntersectionObserver(items=>{
      for(const item of items){const el=item.target;const id=el.dataset.previewAsset;if(item.isIntersecting){this.visible.add(el);if(!this.queued.has(el)){if(this.pending.length>=64)this.queued.delete(this.pending.shift());this.pending.push(el);this.queued.add(el);}}else{this.visible.delete(el);this.queued.delete(el);this.release(el);}}
      this.pump();
    },{rootMargin:'160px 0px'});
  }
  observe(el,assetId){el.dataset.previewAsset=assetId;if(this.observer)this.observer.observe(el);else{this.visible.add(el);if(!this.queued.has(el)){if(this.pending.length>=64)this.queued.delete(this.pending.shift());this.pending.push(el);this.queued.add(el);}this.pump();}}
  pump(){if(this.closed)return;while(this.active.size<this.limit&&this.pending.length){const el=this.pending.shift();this.queued.delete(el);if(!el.isConnected||!this.visible.has(el)||this.active.has(el)||this.urls.has(el))continue;const controller=new AbortController();this.active.set(el,controller);
      this.load(el.dataset.previewAsset,controller.signal).then(blob=>{if(this.closed||controller.signal.aborted||!this.visible.has(el)||!el.isConnected)return;const url=URL.createObjectURL(blob);this.urls.set(el,url);el.src=url;}).catch(()=>{if(!controller.signal.aborted&&el.isConnected)el.alt='Изображение недоступно';}).finally(()=>{this.active.delete(el);this.pump();});
    }}
  unobserve(el){this.observer?.unobserve(el);this.visible.delete(el);this.queued.delete(el);this.pending=this.pending.filter(item=>item!==el);this.release(el);}
  release(el){const controller=this.active.get(el);if(controller)controller.abort();const url=this.urls.get(el);if(url){URL.revokeObjectURL(url);this.urls.delete(el);el.removeAttribute('src');}}
  destroy(){this.closed=true;this.observer?.disconnect();for(const el of this.active.keys())this.active.get(el).abort();for(const el of this.urls.keys())this.release(el);this.pending=[];this.queued.clear();this.active.clear();this.visible.clear();}
}

export function filterLibraryImages(tree, query='') {
  const needle=String(query).trim().toLocaleLowerCase('ru');
  return (tree?.files||[]).filter(file=>file.type==='image'&&(!needle||file.path.toLocaleLowerCase('ru').includes(needle)));
}

// Read-only picker over the same image tree and thumbnail pipeline as the
// campaign library. Callers only decide what selecting an asset means.
export class LibraryAssetPicker {
  constructor(api){
    this.api=api;this.tree=null;this.onSelect=null;this.onUpload=null;this.previewLoader=null;this.generation=0;this.pending=false;this.previousFocus=null;this.searchTimer=null;
    this.backdrop=element('div','asset-picker-backdrop');this.backdrop.hidden=true;
    this.panel=element('section','asset-picker-panel');this.panel.setAttribute('role','dialog');this.panel.setAttribute('aria-modal','true');
    const header=element('header'),heading=element('div'),eyebrow=element('small','','БИБЛИОТЕКА'),title=element('h2','','Выбор изображения');title.id=`asset-picker-title-${Math.random().toString(36).slice(2)}`;this.panel.setAttribute('aria-labelledby',title.id);heading.append(eyebrow,title);
    const close=button('Закрыть',()=>this.close());close.dataset.assetPickerClose='';header.append(heading,close);
    const toolbar=element('div','asset-picker-toolbar'),label=element('label','','Поиск по названию или папке');this.search=element('input');this.search.type='search';this.search.placeholder='Например: barrel, token, portrait';label.append(this.search);this.count=element('small','muted');toolbar.append(label,this.count);
    this.message=element('div','lb-message');this.message.hidden=true;this.gallery=element('div','asset-picker-gallery lb-left');
    this.uploadZone=element('div','asset-picker-upload-zone');
    const uploadText=element('span','', 'Перетащите изображение сюда или');
    this.uploadInput=element('input');this.uploadInput.type='file';this.uploadInput.accept='image/png,image/jpeg,image/webp';this.uploadInput.hidden=true;
    const uploadButton=button('Загрузить',()=>this.uploadInput.click(),'subtle');
    this.uploadZone.append(uploadText,uploadButton,this.uploadInput);
    this.panel.append(header,toolbar,this.uploadZone,this.message,this.gallery);
    this.uploadInput.addEventListener('change',()=>{const file=this.uploadInput.files?.[0];this.uploadInput.value='';if(file)this.uploadFile(file);});
    this.uploadZone.addEventListener('dragover',event=>{if(!this.onUpload||!event.dataTransfer?.types.includes('Files'))return;event.preventDefault();this.uploadZone.classList.add('drag-over');});
    this.uploadZone.addEventListener('dragleave',event=>{if(!this.uploadZone.contains(event.relatedTarget))this.uploadZone.classList.remove('drag-over');});
    this.uploadZone.addEventListener('drop',event=>{this.uploadZone.classList.remove('drag-over');if(!this.onUpload)return;event.preventDefault();const file=event.dataTransfer?.files?.[0];if(file)this.uploadFile(file);});this.backdrop.append(this.panel);document.body.append(this.backdrop);
    this.title=title;this.closeButton=close;
    this.search.addEventListener('input',()=>{clearTimeout(this.searchTimer);this.searchTimer=setTimeout(()=>this.render(),80);});
    this.backdrop.addEventListener('pointerdown',event=>{if(event.target===this.backdrop)this.close();});
  }
  async open({title='Выберите изображение',actionLabel='Выбрать',onSelect,onUpload=null}={}){
    if(typeof onSelect!=='function')throw Error('Для выбора изображения нужен обработчик');
    this.close(false);this.onSelect=onSelect;this.onUpload=onUpload;this.uploadZone.hidden=typeof onUpload!=='function';this.actionLabel=actionLabel;this.title.textContent=title;this.previousFocus=document.activeElement;this.search.value='';this.tree=null;this.backdrop.hidden=false;this.gallery.textContent='Загрузка библиотеки…';this.setMessage('');this.search.focus();
    const generation=++this.generation;
    try{const tree=await this.api.list();if(generation!==this.generation||this.backdrop.hidden)return;this.tree=tree;this.render();}
    catch(error){if(generation===this.generation&&!this.backdrop.hidden){this.gallery.replaceChildren();this.setMessage(error.message,true);}}
  }
  render(){
    if(this.backdrop.hidden||!this.tree)return;this.previewLoader?.destroy();this.previewLoader=new ViewportPreviews(this.api.thumbnail);this.gallery.replaceChildren();
    const files=filterLibraryImages(this.tree,this.search.value),groups=libraryGalleryGroups({...this.tree,files});this.count.textContent=`Изображений: ${files.length}`;
    const container=element('div','lb-gallery-scroll');this.gallery.append(container);
    for(const group of groups){const section=element('section','lb-gallery-group');section.append(element('h3','asset-picker-group',(group.path||'Корень')+` · ${group.files.length}`));const grid=element('div','lb-gallery-grid');
      for(const file of group.files){const card=element('article','lb-gallery-card asset-picker-card'),img=element('img','lb-gallery-image');img.alt=libraryBasename(file.path);img.loading='lazy';const preview=element('div','lb-gallery-open');preview.append(img);const footer=element('div','lb-gallery-footer'),name=element('span','lb-gallery-filename',libraryBasename(file.path));name.title=file.path;const choose=button(this.actionLabel,()=>this.choose(file,choose),'primary');footer.append(name,choose);card.append(preview,footer);grid.append(card);this.previewLoader.observe(img,file.assetId);}
      section.append(grid);container.append(section);}
    if(!groups.length)container.append(element('p','muted',this.search.value.trim()?'По запросу ничего не найдено.':'В библиотеке пока нет изображений.'));
  }
  async uploadFile(file){
    if(this.pending||!this.onUpload)return;
    this.pending=true;
    try{await this.onUpload(file);this.close();}
    catch(error){this.setMessage(error.message,true);}
    finally{this.pending=false;}
  }
  async choose(file,control){
    if(this.pending)return;this.pending=true;control.disabled=true;this.setMessage('Выбираем изображение…');
    try{await this.onSelect(file);this.close();}
    catch(error){this.setMessage(error.message,true);control.disabled=false;}
    finally{this.pending=false;}
  }
  setMessage(message,error=false){this.message.textContent=message||'';this.message.hidden=!message;this.message.classList.toggle('error',error);}
  close(restoreFocus=true){
    clearTimeout(this.searchTimer);this.searchTimer=null;this.generation++;this.previewLoader?.destroy();this.previewLoader=null;this.tree=null;this.onSelect=null;this.onUpload=null;this.pending=false;this.backdrop.hidden=true;this.gallery.replaceChildren();this.setMessage('');
    if(restoreFocus&&this.previousFocus?.isConnected)this.previousFocus.focus();this.previousFocus=null;
  }
  destroy(){this.close(false);this.backdrop.remove();}
}

export class LibraryBrowser {
  constructor(mount,api){this.mount=mount;this.api=api;this.tree=null;this.registry=null;this.mode='explorer';this.selection='';this.activeDirectory='';this.scrollPositions={explorer:0,gallery:0};this.expanded=new Set();this.collapsedGallery=new Set();this.generation=0;this.pending=false;this.previewLoader=null;this.dialogKind='';this.destroyed=false;
    mount.innerHTML=`<div class="lb-top"><div class="lb-actions"><button type="button" data-lb-add aria-label="Создать папку" title="Создать папку"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7V5h6l2 2h10v13H3zM12 10v7m-3.5-3.5h7"/></svg></button><button type="button" data-lb-import>Импорт файлов</button><button type="button" data-lb-export class="primary">Экспорт ZIP</button></div></div><div class="lb-message" role="status" aria-live="polite" hidden></div><div class="lb-columns"><div class="lb-left" data-lb-left></div><div class="lb-right" data-lb-right></div></div><div class="lb-menu" data-lb-menu hidden></div><input type="file" data-lb-files multiple accept=".zip,.toml,.json,image/png,image/jpeg,image/webp" hidden><dialog class="lb-dialog" data-lb-dialog aria-label="Операция с библиотекой"><button type="button" data-lb-dialog-close class="popup-close popup-close-corner subtle" title="Закрыть" aria-label="Закрыть">×</button><div data-lb-dialog-body></div></dialog>`;
    this.left=mount.querySelector('[data-lb-left]');this.right=mount.querySelector('[data-lb-right]');this.menu=mount.querySelector('[data-lb-menu]');this.dialog=mount.querySelector('[data-lb-dialog]');
    mount.querySelectorAll('[data-lb-mode]').forEach(b=>b.onclick=()=>this.setMode(b.dataset.lbMode));
    mount.querySelector('[data-lb-add]').onclick=()=>this.createFolder(this.activeDirectory);
    this.mediaHint=element('p','lb-media-hint');
    mount.querySelector('.lb-top').after(this.mediaHint);
    mount.querySelector('[data-lb-import]').onclick=()=>mount.querySelector('[data-lb-files]').click();
    mount.querySelector('[data-lb-export]').onclick=()=>this.openExport();
    const actions=mount.querySelector('.lb-actions');
    actions.append(button('Заменить рулсет',()=>this.openImport(null,null,{rulesetAction:'replace'})));
    actions.append(button('Удалить определение…',()=>this.openRulesetDeletion()));
    this.removeRulesetButton=button('Удалить рулсет',async()=>{
      if(this.pending)return;
      this.openImport(await libraryFilesZip([]),null,{rulesetAction:'remove'});
    },'danger');
    this.removeRulesetButton.disabled=true;
    actions.append(this.removeRulesetButton);
    mount.querySelector('[data-lb-files]').onchange=async e=>{const files=[...e.target.files];e.target.value='';if(files.length===1&&/\.zip$/i.test(files[0].name))this.openImport(files[0]);else if(files.length)await this.uploadFiles(files);};
    mount.querySelector('[data-lb-dialog-close]').onclick=()=>this.dialog.close();
    this.dialog.addEventListener('close',()=>{if(!this.dialog.open){this.dialogKind='';this.dialog.querySelector('[data-lb-dialog-body]').replaceChildren();}});
    this.onOutside=e=>{if(!this.menu.hidden&&!this.menu.contains(e.target)&&!e.target.closest?.('[data-lb-add],.lb-more'))this.hideMenu();};
    this.onEscape=e=>{if(e.key==='Escape')this.hideMenu();};
    document.addEventListener('pointerdown',this.onOutside);document.addEventListener('keydown',this.onEscape);
  }
  setRegistry(registry){this.registry=registry;this.removeRulesetButton.disabled=!Object.keys(registry?.ruleset?.files||{}).length;this.renderInspector();}
  async refresh(){const n=++this.generation;try{const data=await this.api.list();if(n!==this.generation||this.destroyed)return;if(!this.tree)for(const p of data.directories||[])if(!p.includes('/'))this.expanded.add(p);this.tree=data;
      if(!data.directories.includes(this.activeDirectory))this.activeDirectory='';
      this.mediaHint.hidden=!data.mediaRoot;
      this.mediaHint.textContent='Поместите изображения в /'+data.mediaRoot+', чтобы использовать их на сцене. Структура папок сохраняется и в медиатеке.';
      if(this.selection&&!data.files.some(f=>f.path===this.selection))this.selection='';
      this.render();
    }catch(e){if(n===this.generation)this.message(e.message,true);}}
  close(){this.previewLoader?.destroy();this.previewLoader=null;this.hideMenu();if(this.dialog.open)this.dialog.close();}
  destroy(){this.destroyed=true;this.close();document.removeEventListener('pointerdown',this.onOutside);document.removeEventListener('keydown',this.onEscape);}
  message(msg,error=false){const el=this.mount.querySelector('.lb-message');el.textContent=msg||'';el.hidden=!msg;el.classList.toggle('error',error);}
  setMode(mode){if(this.mode===mode)return;this.scrollPositions[this.mode]=this.left.scrollTop;this.mode=mode;this.render(true);}
  render(modeChanged=false){if(!modeChanged)this.scrollPositions[this.mode]=this.left.scrollTop;this.previewLoader?.destroy();this.previewLoader=null;this.hideMenu();this.mount.querySelectorAll('[data-lb-mode]').forEach(b=>{b.classList.toggle('active',b.dataset.lbMode===this.mode);b.setAttribute('aria-pressed',String(b.dataset.lbMode===this.mode));});
    this.mount.querySelector('.lb-columns').classList.toggle('gallery',this.mode==='gallery');this.left.replaceChildren();this.right.replaceChildren();
    if(!this.tree){this.left.textContent='Загрузка библиотеки…';return;}
    if(this.mode==='gallery')this.renderGallery();else{this.renderExplorer();this.renderInspector();}
    this.left.scrollTop=this.scrollPositions[this.mode];
  }
  renderExplorer(){const root=libraryHierarchy(this.tree),scroll=element('div','lb-tree-scroll');this.left.append(scroll);
    const node=(folder,depth)=>{if(folder.path){const row=element('div','lb-entry lb-folder'+(this.activeDirectory===folder.path&&!this.selection?' selected':''));row.style.paddingLeft=`${10+depth*14}px`;const exp=this.expanded.has(folder.path),toggle=button(exp?'▾':'▸',()=>{this.selection='';this.activeDirectory=folder.path;if(exp)this.expanded.delete(folder.path);else this.expanded.add(folder.path);this.render();},'lb-toggle');toggle.setAttribute('aria-label',(exp?'Свернуть ':'Раскрыть ')+folder.path);row.append(toggle,button('▣ '+libraryBasename(folder.path),()=>{this.activeDirectory=folder.path;this.selection='';this.expanded.add(folder.path);this.render();},'lb-folder-name'));row.draggable=true;row.ondragstart=e=>{e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('application/x-atlas-library',JSON.stringify({path:folder.path,type:'directory'}));};row.append(iconButton('⋯','Действия с папкой',e=>this.folderMenu(e,folder.path)));scroll.append(row);
      this.droppable(row,folder.path);if(!exp)return;}
      for(const sub of folder.children)node(sub,depth+1);
      for(const file of folder.files){const row=element('div','lb-entry lb-file'+(this.selection===file.path?' selected':''));row.style.paddingLeft=`${28+depth*14}px`;
        const select=button((file.type==='image'?'▧ ':'◇ ')+libraryBasename(file.path),()=>{this.left.querySelector('.selected')?.classList.remove('selected');this.selection=file.path;this.activeDirectory=libraryParent(file.path);row.classList.add('selected');this.renderInspector();},'lb-name');select.setAttribute('aria-label','Открыть '+file.path);row.append(select,iconButton('⋯','Действия с файлом',e=>this.fileMenu(e,file)));
        row.draggable=true;row.ondragstart=e=>{e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('application/x-atlas-library',JSON.stringify({path:file.path,type:'file'}));};scroll.append(row);
      }
    };
    node(root,0);
    const rootTarget=button('/  Корень',()=>{this.activeDirectory='';this.selection='';this.render();},'lb-root-drop'+(!this.activeDirectory&&!this.selection?' selected':''));rootTarget.title='Перетащите файл или папку сюда для перемещения в корень';this.droppable(rootTarget,'');scroll.prepend(rootTarget);
    if(!this.tree.files.length&&!this.tree.directories.length)scroll.append(element('p','muted','Библиотека пуста. Добавьте TOML, пакеты внешности или изображения.'));
  }
  droppable(el,directory){el.ondragover=e=>{if(!e.dataTransfer.types.includes('application/x-atlas-library'))return;e.preventDefault();el.classList.add('lb-drop-target');};el.ondragleave=()=>el.classList.remove('lb-drop-target');el.ondrop=e=>{el.classList.remove('lb-drop-target');const raw=e.dataTransfer.getData('application/x-atlas-library');if(!raw)return;e.preventDefault();let info;try{info=JSON.parse(raw);}catch{return;}const newPath=(directory?directory+'/':'')+libraryBasename(info.path);if(newPath===info.path||info.type==='directory'&&(directory===info.path||directory.startsWith(info.path+'/')))return;this.operate(info.type==='directory'?'moveDirectory':'moveFile',info.path,newPath);};}
  renderInspector(){if(!this.right||this.mode!=='explorer'||!this.tree)return;this.previewLoader?.destroy();this.previewLoader=null;this.right.replaceChildren();const file=this.tree.files.find(f=>f.path===this.selection);
    if(!file){const counts={definitions:0,character:0,image:0,'unknown-toml':0};for(const f of this.tree.files)counts[f.type]=(counts[f.type]||0)+1;
      const box=element('section','lb-inspector');box.append(element('h3','','Библиотека'),element('p','muted',`${this.tree.files.length} файлов · ${this.tree.directories.length} папок`));for(const [key,label] of [['definitions','TOML правил'],['character','Персонажи'],['image','Изображения'],['unknown-toml','Неинтерпретируемые TOML']])box.append(element('p','',`${label}: ${counts[key]}`));this.right.append(box);return;}
    const box=element('section','lb-inspector');this.right.append(box);box.append(element('h3','',libraryBasename(file.path)),element('p','muted lb-path',file.path));
    const actions=element('div','lb-inspector-actions');actions.append(button('Скачать',()=>this.action('download',file.path)),button('Копировать путь',()=>this.copy(file.path)),button('⋯ Действия',e=>this.fileMenu(e,file)));if(file.type==='character')actions.append(button('Удалить персонажа…',()=>this.openRulesetDeletion(file.characterId),'danger'));box.append(actions);
    if(file.type==='definitions'||file.type==='unknown-toml')actions.append(button('Исходный TOML',()=>this.api.openSource(file.path)));
    if(file.type==='definitions'){const maps=this.registry?.effective||this.registry?.ruleset?.registry||{};const mapKinds=[['stat','Характеристики',file.statIds],['action','Действия',file.actionIds],['preset','Шаблоны',file.presetIds],['effect','Эффекты',file.effectIds],['object','Предметы',file.objectIds],['sceneObject','Объекты сцены',file.sceneObjectIds],['character','Персонажи',file.characterIds]];
      for(const [kind,label,ids] of mapKinds){const section=element('section','lb-details');section.append(element('h4','',`${label} (${ids?.length||0})`));for(const id of ids||[]){const def=maps[`${kind}s`]?.[id];section.append(button((def?.name||id)+(def?.name&&def.name!==id?` · ${id}`:''),()=>['stat','action','preset'].includes(kind)?this.api.openDefinition(kind,id):this.api.openSource(file.path),'lb-definition-link'));}box.append(section);}if(!file.sourcePreserved)box.append(element('p','muted','Создано в интерфейсе ATLAS'));}
    else if(file.type==='character'){box.append(element('h4','',file.name||file.characterId),element('p','muted','ID: '+file.characterId.slice(0,12)),element('p','',`Шаблон: ${file.presetId||'нет'}`),element('p','',`Persistent: ${file.persistent?'да':'нет'} · Materialized: ${file.materialized?'да':'нет'}`));const resources=element('section','lb-details');resources.append(element('h4','','Ресурсы'));const resourceList=element('div','', 'Загрузка…');resources.append(resourceList);const inspectedPath=file.path;this.api.inspect(inspectedPath).then(detail=>{if(this.selection!==inspectedPath||!resourceList.isConnected)return;resourceList.replaceChildren();for(const [id,value] of Object.entries(detail.resourceCurrent||{})){const initial=detail.resourceInitial?.[id];resourceList.append(element('p','',`${id}: ${value?.value??'—'}${initial?'/'+initial.value:''}`));}if(!resourceList.childElementCount)resourceList.textContent='Нет текущих ресурсов';}).catch(error=>{if(resourceList.isConnected)resourceList.textContent=error.message;});box.append(resources,element('p','muted',`Изображение: ${file.hasArtwork?'задано':'наследуется'}`),button('Открыть чарлист',()=>this.api.openCharacter(file.characterId)));}
    else if(file.type==='image'){const image=element('img','lb-preview');image.alt='Превью '+file.path;image.loading='lazy';box.append(image);this.previewLoader=new ViewportPreviews(this.api.thumbnail);this.previewLoader.observe(image,file.assetId);box.append(element('p','muted',`${file.mimeType||'Изображение'} · ${file.width||'?'} × ${file.height||'?'} · ${humanSize(file.size)}`));}
    else if(file.type==='appearance-pack')box.append(element('p','muted','Пакет внешности кампании · '+humanSize(file.size)));
    else box.append(element('p','muted','Неинтерпретируемый TOML. Хранится без влияния на игровые определения.'));
  }
  renderGallery(){const groups=libraryGalleryGroups(this.tree);const container=element('div','lb-gallery-scroll');this.left.append(container);this.previewLoader=new ViewportPreviews(this.api.thumbnail);
    for(const group of groups){const section=element('section','lb-gallery-group');const header=button((this.collapsedGallery.has(group.path)?'▸ ':'▾ ')+(group.path||'Корень')+` · ${group.files.length}`,()=>{if(this.collapsedGallery.has(group.path))this.collapsedGallery.delete(group.path);else this.collapsedGallery.add(group.path);this.render();},'lb-gallery-heading');header.setAttribute('aria-expanded',String(!this.collapsedGallery.has(group.path)));section.append(header);
      if(!this.collapsedGallery.has(group.path)){const grid=element('div','lb-gallery-grid');for(const file of group.files){const card=element('article','lb-gallery-card'),img=element('img','lb-gallery-image');img.alt=libraryBasename(file.path);img.loading='lazy';const preview=button('',()=>{this.mode='explorer';this.selection=file.path;for(let dir=libraryParent(file.path);dir;dir=libraryParent(dir))this.expanded.add(dir);this.render();},'lb-gallery-open');preview.setAttribute('aria-label','Открыть '+file.path);preview.append(img);card.append(preview);
        const bottom=element('div','lb-gallery-footer'),title=element('span','lb-gallery-filename',libraryBasename(file.path));title.title=file.path;bottom.append(title,iconButton('⧉','Скопировать путь',()=>this.copy(file.path)),iconButton('×','Удалить изображение',()=>this.action('deleteFile',file.path)));card.append(bottom);grid.append(card);this.previewLoader.observe(img,file.assetId);}
        section.append(grid);}
      container.append(section);
    }
    if(!groups.length)container.append(element('p','muted','В библиотеке пока нет изображений.'));
  }
  async operate(operation,path,target=''){if(this.pending)return;this.pending=true;this.message('Сохранение…');try{const t=this.tree;if(!t)throw Error('Библиотека не загружена');await this.api.operate({operation,path,target,expectedLibraryRevision:t.libraryRevision,expectedRegistryRevision:t.registryRevision,expectedCharacterRevision:t.characterRevision},t);if(path===this.selection&&target)this.selection=target;if(operation==='deleteFile'&&path===this.selection)this.selection='';if(operation.endsWith('Directory')&&target&&this.selection.startsWith(path+'/'))this.selection=target+this.selection.slice(path.length);if(operation.endsWith('Directory')&&target){
      this.expanded.add(target);
      if(this.activeDirectory===path||this.activeDirectory.startsWith(path+'/'))this.activeDirectory=target+this.activeDirectory.slice(path.length);
    }
      await this.refresh();this.message('Сохранено');
    }catch(e){if(e.status===409){await this.refresh();this.message('Библиотека изменилась. Проверьте актуальное дерево и повторите действие.',true);}else this.message(e.message,true);}finally{this.pending=false;}}
  async copy(path){try{if(!navigator.clipboard?.writeText)throw Error('Буфер обмена недоступен');await navigator.clipboard.writeText(path);this.message('Путь скопирован');}catch{this.message('Не удалось скопировать. Путь: '+path,true);}}
  hideMenu(){this.menu.hidden=true;this.menu.replaceChildren();}
  openMenu(anchor,items){this.hideMenu();for(const [label,fn] of items){this.menu.append(button(label,()=>{this.hideMenu();fn();},'lb-menu-item'));}this.menu.hidden=false;const r=anchor.getBoundingClientRect();const host=this.mount.getBoundingClientRect();this.menu.style.left=Math.max(0,Math.min(r.left-host.left,host.width-200))+'px';this.menu.style.top=(r.bottom-host.top+3)+'px';}
  fileMenu(event,file){this.openMenu(event.currentTarget,[['Открыть',()=>{this.selection=file.path;this.setMode('explorer');this.render();}],['Переименовать',()=>this.action('renameFile',file.path)],['Переместить',()=>this.action('moveFile',file.path)],['Скачать',()=>this.action('download',file.path)],['Скопировать путь',()=>this.copy(file.path)],['Удалить',()=>this.action('deleteFile',file.path)]]);}
  folderMenu(event,path){this.openMenu(event.currentTarget,[['Создать подпапку',()=>this.createFolder(path)],['Переименовать',()=>this.action('renameDirectory',path)],['Переместить',()=>this.action('moveDirectory',path)],['Удалить',()=>this.action('deleteDirectory',path)]]);}
  createFolder(parent=''){const name=prompt('Имя новой папки:');if(!name)return;this.operate('createDirectory',parent?parent+'/'+name:name);}
  action(operation,path){if(operation==='download'){this.api.download(path,this.tree).catch(e=>this.message(e.message,true));return;}if(operation.startsWith('delete')){if(!confirm('Удалить «'+path+'»? Используемые файлы или непустые папки сервер не позволит удалить.'))return;this.operate(operation,path);return;}
    const old=libraryBasename(path),target=operation.startsWith('rename')?((libraryParent(path)?libraryParent(path)+'/':'')+(prompt('Новое имя:',old)||'')):prompt('Полный новый путь:',path);
    if(target&&target!==path)this.operate(operation,path,target);
  }
  showDialog(kind,body){this.dialogKind=kind;this.dialog.querySelector('[data-lb-dialog-body]').replaceChildren();this.dialog.querySelector('[data-lb-dialog-body]').append(body);if(!this.dialog.open)this.dialog.showModal();}
  rulesetEntities() {
    const entities=new Map();
    const files=this.registry?.ruleset?.files||{};
    for (const [file, manifest] of Object.entries(files)) {
      for (const kind of ['character','object','effect','action','stat']) {
        for (const id of manifest[kind+'s']||[]) entities.set(kind+'.'+id,{file,kind,id});
      }
    }
    for (const file of this.tree?.files||[]) {
      if (file.type!=='character') continue;
      const key='character.'+file.characterId;
      const entity=entities.get(key)||{kind:'character',id:file.characterId};
      entities.set(key,{...entity,name:file.name});
    }
    return [...entities.values()];
  }

  openRulesetDeletion(characterID='') {
    if(this.pending||!this.registry?.registryRevision)return;
    const entities=this.rulesetEntities();
    const begin=async entity=>{
      const {file, kind, id}=entity;
      const draft={baseRevision:this.registry.registryRevision,edits:{},delete:[{file,kind,id}]};
      this.openImport(await libraryFilesZip([]),null,{rulesetAction:'edit',draft});
    };
    if(characterID){
      const character=entities.find(item=>item.kind==='character'&&item.id===characterID);
      void begin(character||{kind:'character',id:characterID});
      return;
    }
    const body=element('section','lb-dialog-content');
    body.append(element('h3','','Удалить определение'));
    const group=element('select');
    group.setAttribute('aria-label','Тип определения');
    const choices=element('select');
    choices.setAttribute('aria-label','Определение');
    const kinds={character:'Персонаж',object:'Предмет',effect:'Эффект',action:'Действие',stat:'Характеристика'};
    for(const [kind,label] of Object.entries(kinds)){
      const option=element('option','',label);option.value=kind;group.append(option);
    }
    let selected=[];
    const remove=button('Удалить…',()=>{if(selected[Number(choices.value)])void begin(selected[Number(choices.value)]);},'danger');
    group.onchange=()=>{
      selected=entities.filter(item=>item.kind===group.value).sort((a,b)=>(a.name||a.id).localeCompare(b.name||b.id));
      choices.replaceChildren();
      selected.forEach((entity,index)=>{
        const option=element('option','',entity.name?`${entity.name} · ${entity.id}`:entity.id);option.value=String(index);choices.append(option);
      });
      remove.disabled=!selected.length;
    };
    group.onchange();
    body.append(group,choices,remove,button('Отмена',()=>this.dialog.close()));
    this.showDialog('ruleset-delete',body);
  }
  openExport(){
    const body=element('section','lb-dialog-content');
    const mediaLabel=element('label','lb-check'),media=element('input');
    media.type='checkbox';
    media.checked=true;
    mediaLabel.append(media,document.createTextNode(' Включить изображения рулсета, персонажей и медиатеки'));
    const hint=element('small','muted','В «Медиатека → Импорт» можно загрузить вложенный ZIP с изображениями и папками медиатеки.');
    media.onchange=()=>{hint.hidden=!media.checked;};
    const obstacleLabel=element('label','lb-check'),obstacles=element('input');
    obstacles.type='checkbox';
    obstacleLabel.append(obstacles,document.createTextNode(' Включить препятствия и настройки сцен'));
    const error=element('div','lb-message error');
    error.setAttribute('role','alert');
    error.hidden=true;
    const download=button('Скачать ZIP',async()=>{
      if(this.pending)return;
      this.pending=true;
      download.disabled=true;
      error.hidden=true;
      try{
        await this.api.exportPackage(media.checked,obstacles.checked);
        if(body.isConnected)this.dialog.close();
        this.message('ZIP экспортирован');
      }catch(e){
        error.textContent=e.message;
        error.hidden=false;
      }finally{
        this.pending=false;
        download.disabled=false;
      }
    },'primary');
    body.append(element('h3','','Экспорт библиотеки ZIP'),mediaLabel,hint,obstacleLabel,error,download);
    this.showDialog('export',body);
  }
  openImport(file=null,presetFiles=null,{expectedRegistryRevision=null,onApplied=null,rulesetAction='',draft=null}={}){
    let zip=file, resultToApply=null, generation=0;
    const choices={characters:{},media:{},unknown:{}};
    let importMode=rulesetAction?'replace':'selected';
    const removing=rulesetAction==='remove';
    const editing=rulesetAction==='edit';
    if(rulesetAction==='replace'&&!draft)draft={edits:{},delete:[]};
    const title=removing?'Удалить рулсет':editing?'Удалить определение':rulesetAction?'Заменить рулсет':'Импорт ZIP';
    const body=element('section','lb-dialog-content');body.append(element('h3','',title));
    const input=element('input');input.type='file';input.accept=rulesetAction?'.toml,.json,.zip,application/zip':'.zip,application/zip';input.multiple=rulesetAction==='replace';
    input.setAttribute('aria-label',rulesetAction?'Файлы нового рулсета':'Архив ZIP');
    if(!file)body.append(input);else if(!removing&&!editing)body.append(element('p','',file.name));
    const modeLabel=element('p','lb-import-mode',removing?'Будут удалены все определения рулсета.':editing?draft.delete[0].id:rulesetAction?'Выберите TOML, пакеты внешности или архив ZIP.':'Добавить / обновить файлы');body.append(modeLabel);
    const advanced=element('details','lb-import-advanced');const summary=element('summary','','Дополнительные действия');advanced.append(summary);
    const replaceButton=button('Заменить все определения',()=>switchMode('replace'),'subtle');
    advanced.append(element('p','muted','Проверка покажет, какие определения и персонажей затронет полная замена.'));
    advanced.append(replaceButton);if(expectedRegistryRevision===null&&!rulesetAction)body.append(advanced);
    const listing=element('div','lb-import-files'),conflicts=element('div','lb-import-conflicts'),report=element('pre','lb-import-report');
    const resolver=new RulesetDraftEditor({onCheck:()=>runPreview(),onCancel:()=>this.dialog.close()});
    const issues=element('div','lb-import-issues');body.append(listing,resolver.panel,report,issues,conflicts);
    listing.hidden=!!rulesetAction;
    const replacing=rulesetAction==='replace';
    const row=element('div','lb-dialog-actions'),preview=button('Проверить',()=>replacing&&resultToApply?runApply():runPreview(),replacing?'primary':'subtle');
    const apply=replacing?preview:button(rulesetAction?title:'Применить',()=>runApply(),removing?'danger':'primary');
    const setChecked=result=>{
      resultToApply=result;
      if(replacing)preview.textContent=result?'Готово':'Проверить';
      else apply.disabled=!result;
    };
    setChecked(null);row.append(preview);if(!replacing)row.append(apply);body.append(row);
    const options=()=>({mode:importMode,selectedFiles:importMode==='selected'?[...listing.querySelectorAll('input:checked')].map(el=>el.value):[],characters:{...choices.characters},media:{...choices.media},unknown:{...choices.unknown},skipObstacles:!!rulesetAction});
    const invalidate=()=>{setChecked(null);generation++;};
    const visible=()=>body.isConnected&&this.dialog.open;
    const switchMode=value=>{if(importMode===value||this.pending)return;importMode=value;invalidate();draft=value==='replace'?{edits:{},delete:[]}:null;resolver.reset();modeLabel.textContent=value==='replace'?'Полная замена definitions — удалятся отсутствующие в ZIP TOML':'Добавить / обновить файлы';replaceButton.textContent=value==='replace'?'Вернуться к добавлению':'Заменить все определения';listing.hidden=value==='replace';report.textContent='Режим изменён — повторите проверку.';issues.replaceChildren();conflicts.replaceChildren();};
    const renderSelections=paths=>{const previous=new Map([...listing.querySelectorAll('input')].map(el=>[el.value,el.checked]));listing.replaceChildren();for(const path of paths){const l=element('label','lb-check'),c=element('input');c.type='checkbox';c.value=path;c.checked=previous.get(path)??(presetFiles?presetFiles.has(path):true);c.onchange=()=>{invalidate();report.textContent+='\nВыбор изменён — повторите проверку.';};l.append(c,document.createTextNode(' '+path));listing.append(l);}};
    const renderIssues=result=>{issues.replaceChildren();const errors=result.errors||[],warnings=result.warnings||[];
      for(const [items,title,className] of [[errors,`Ошибки (${errors.length})`,'lb-import-errors'],[warnings,`Предупреждения (${warnings.length})`,'lb-import-warnings']]){if(!items.length)continue;const section=element('section',className);section.append(element('h4','',title));const list=element('ul');for(const issue of items){const text=(issue.file?issue.file+': ':'')+issue.message;list.append(element('li','',text));}section.append(list);issues.append(section);}
      if(result.checksIncomplete)issues.append(element('p','muted','Проверка зависимостей не завершена из-за ошибок выше. Исправьте их и повторите проверку.'));
    };
    const runPreview=async()=>{if(preview.disabled||this.pending)return;resolver.keepEdit();resolver.setBusy(true);preview.disabled=true;input.disabled=true;replaceButton.disabled=true;invalidate();if(replacing)preview.textContent='Проверка…';const request=generation;report.textContent='Проверка…';issues.replaceChildren();conflicts.replaceChildren();try{
      let source=zip;
      if(!source&&rulesetAction==='replace'){
        const files=[...input.files];
        if(files.length===1&&/\.zip$/i.test(files[0].name))source=files[0];
        else if(files.length&&files.every(file=>/\.(?:toml|json)$/i.test(file.name))){
          if(files.filter(file=>/\.toml$/i.test(file.name)).reduce((size,file)=>size+file.size,0)>1048576)throw Error('TOML нового рулсета превышает 1 МиБ');
          source=await libraryFilesZip(files,'',this.tree?.appearanceDigests);
        }else throw Error('Выберите один ZIP или файлы TOML и JSON');
      }
      source=source||input.files[0];
      if(!source)throw Error('Выберите архив');
      if(importMode==='selected'&&!listing.querySelector('input')){const inventory=await this.api.inventoryImport(source);if(request!==generation||!visible())return;renderSelections(inventory.availableFiles||[]);}
      const result=await this.api.previewImport(source,options(),draft);
      if(request!==generation||!visible())return;
      if(expectedRegistryRevision!==null&&result.registryRevision!==expectedRegistryRevision)throw Error('Исходные правила изменились. Откройте актуальный TOML и повторите правку.');
      zip=source;renderSelections(result.availableFiles||[]);renderIssues(result);
      resolver.setBusy(false);
      resolver.render(result,draft);
      if((result.errors||[]).length){report.textContent=`Найдено ${result.errors.length} ошибок и ${(result.warnings||[]).length} предупреждений. Применение заблокировано.`;return;}
      const diff=result.rulesetDiff||{};const changes=kind=>[...(diff[kind]?.added||[]).map(id=>'+'+id),...(diff[kind]?.changed||[]).map(id=>'~'+id),...(diff[kind]?.removed||[]).map(id=>'−'+id)].join(', ')||'нет';
      const parts=[`Файлы: +${result.addedFiles?.length||0} / ~${result.replacedFiles?.length||0} / −${result.removedFiles?.length||0}`,`Новые: ${(result.addedFiles||[]).join(', ')||'нет'}`,`Замена: ${(result.replacedFiles||[]).join(', ')||'нет'}`,`Удаление: ${(result.removedFiles||[]).join(', ')||'нет'}`,`Характеристики: ${changes('stats')}; действия: ${changes('actions')}; шаблоны: ${changes('presets')}`,`Эффекты: ${changes('effects')}; предметы: ${changes('objects')}; определения персонажей: ${changes('characters')}`,`Персонажи: +${result.addedCharacters?.length||0}; конфликты: ${result.conflictingCharacters?.length||0}`,`Изображения: +${result.addedMedia?.length||0}; конфликты: ${result.conflictingMedia?.length||0}`,`Opaque TOML: ${(result.unknownFiles||[]).join(', ')||'нет'}`,`Пропущенные файлы: ${(result.skippedFiles||[]).join(', ')||'нет'}`,`Отсутствующие artwork: ${(result.missingMedia||[]).join(', ')||'нет'}`];if(diff.obstacles)parts.push(`Пресеты препятствий — ${changes('obstacles')}`);if(result.obstacleScenes?.length)parts.push(`Препятствия и настройки: ${result.obstacleScenes.join(', ')}`);report.textContent=parts.join('\n');
      if(importMode==='replace'){const removed=[...(result.removedFiles||[])];for(const kind of ['stats','actions','presets'])for(const id of diff[kind]?.removed||[])removed.push(kind+': '+id);if(removed.length)issues.prepend(element('p','lb-import-danger','Будут удалены при полной замене: '+removed.join(', ')));}
      const impact=result.replacementImpact;
      if(result.draftChanges?.length){
        const section=element('section','lb-import-warnings');
        section.append(element('h4','','Изменения при удалении'));
        const list=element('ul');
        for(const change of result.draftChanges)list.append(element('li','',change));
        section.append(list);
        issues.prepend(section);
      }
      if(impact){
        const section=element('section','lb-import-warnings');
        section.append(element('h4','','Последствия для кампании'));
        if(impact.combatSteps)section.append(element('p','lb-import-danger','Импорт закроет историю текущего боя. Шагов отмены и повтора после импорта — 0. Сейчас — '+impact.combatSteps+'.'));
        if(impact.characters?.length){
          if(impact.characters.some(character=>!character.recreated&&character.scenes?.length))section.append(element('p','','Токены удаляемых персонажей будут убраны со сцен.'));
          const list=element('ul');
          for(const character of impact.characters)list.append(element('li','',rulesetCharacterImpactText(character)));
          section.append(list);
        }
        if(impact.areas)section.append(element('p','','Будут удалены области воздействия: '+impact.areas));
        if(impact.overlays?.length)section.append(element('p','','Будут отключены индикаторы ресурсов: '+impact.overlays.join(', ')));
        issues.prepend(section);
      }
      let unresolved=false;
      for(const [kind,values,labels] of [['characters',['skip','replace'],['Пропустить','Заменить']],['media',['keep','replace'],['Сохранить','Заменить']],['unknown',['keep','replace'],['Сохранить','Заменить']]])for(const path of result['conflicting'+kind[0].toUpperCase()+kind.slice(1)]||[]){const label=element('label','lb-conflict',kind+': '+path);const select=element('select');const empty=element('option','','Выберите действие');empty.value='';select.append(empty);for(let i=0;i<values.length;i++){const o=element('option','',labels[i]);o.value=values[i];select.append(o);}select.value=choices[kind][path]||'';if(!select.value)unresolved=true;select.onchange=()=>{choices[kind][path]=select.value;invalidate();};label.append(select);conflicts.append(label);}
      if(unresolved){report.textContent+='\nВыберите решения конфликтов и повторите проверку.';return;}
      if(result.checksIncomplete)return;
      setChecked(result);
      if(removing||editing)apply.focus({preventScroll:true});
    }catch(e){if(request===generation&&visible()){report.textContent=e.message;this.message(e.message,true);}}finally{if(!resultToApply)preview.textContent='Проверить';preview.disabled=false;input.disabled=false;replaceButton.disabled=false;resolver.setBusy(false);}};
    const runApply=async()=>{if(!resultToApply||this.pending||!visible())return;
      if(importMode==='replace'&&!confirm(title+'? Изменения из предпросмотра вступят в силу.'))return;
      this.pending=true;apply.disabled=true;preview.disabled=true;input.disabled=true;try{await this.api.applyImport(zip,options(),resultToApply,draft);if(visible())this.dialog.close();onApplied?.();await this.refresh();await this.api.reloadRegistry();this.message(removing?'Рулсет удалён':editing?'Изменения применены':rulesetAction?'Рулсет заменён':'Импорт завершён');}catch(e){invalidate();this.message(e.message,true);report.textContent+='\n'+e.message;}finally{this.pending=false;preview.disabled=false;input.disabled=false;}};
    input.onchange=()=>{zip=null;for(const key of Object.keys(choices))choices[key]={};if(draft)draft={edits:{},delete:[]};resolver.reset();invalidate();listing.replaceChildren();report.textContent='';issues.replaceChildren();conflicts.replaceChildren();};
    this.showDialog('import',body);if(file)runPreview();
  }
  async uploadFiles(files){if(this.pending)return;const total=files.reduce((n,f)=>n+f.size,0);if(total>64*1048576){this.message('За один раз можно добавить не больше 64 МиБ. Для больших библиотек используйте импорт ZIP.',true);return;}
    this.pending=true;this.message('Подготовка файлов…');try{const prefix=this.activeDirectory;if(await this.api.uploadMedia?.(this.tree,prefix,files)){await this.refresh();this.message('Изображения загружены');return;}const zip=await libraryFilesZip(files,prefix?prefix+'/':'',this.tree?.appearanceDigests);this.openImport(zip,new Set(files.map(f=>(prefix?prefix+'/':'')+f.name)));}catch(e){this.message(e.message,true);}finally{this.pending=false;}}
}
