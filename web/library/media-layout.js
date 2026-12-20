const svgs = {
close: '<path d="m6 6 12 12M18 6 6 18"/>',
search: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4 4"/>',
list: '<path d="M8 5h13M8 12h13M8 19h13M3 5h1M3 12h1M3 19h1"/>',
tiles: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
upload: '<path d="M12 17V3m-6 6 6-6 6 6M4 17v4h16v-4"/>',
back: '<path d="m12 5-7 7 7 7M5 12h15"/>',
forward: '<path d="m12 5 7 7-7 7M19 12H4"/>',
up: '<path d="m5 12 7-7 7 7M12 5v15"/>',
copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3"/>',
folder: '<path d="M3 7V5a1 1 0 0 1 1-1h5l3 3h8a1 1 0 0 1 1 1v11H3Z"/>',
folderAdd: '<path d="M3 7V5a1 1 0 0 1 1-1h5l3 3h8a1 1 0 0 1 1 1v11H3Z M12 10v6m-3-3h6"/>',
};
export function icon(name, size = 17) {
return `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${svgs[name]}</svg>`;
}
export const folderArt = '<svg viewBox="0 0 96 72" aria-hidden="true"><path fill="#947044" d="M5 8h29l8 9h43a5 5 0 0 1 5 5v39H5Z"/><rect x="10" y="21" width="72" height="38" rx="3" fill="#efd6a2"/><path d="M5 27h82a5 5 0 0 1 5 6l-7 29a4 4 0 0 1-4 3H11a6 6 0 0 1-6-6Z" fill="#d7a260"/><path d="M9 29h77" stroke="#f0c992" stroke-width="2"/></svg>';
export function mediaLayout(mount){
 mount.innerHTML=`
<div data-ui="explorerHead" class="explorer-head">
<div class="navigation" aria-label="История папок">
<button type="button" data-ui="navBack" class="icon-button" title="Назад (Alt + ←)" aria-label="Назад" disabled></button>
<button type="button" data-ui="navForward" class="icon-button" title="Вперёд (Alt + →)" aria-label="Вперёд" disabled></button>
<button type="button" data-ui="navUp" class="icon-button" title="На уровень выше (Alt + ↑)" aria-label="На уровень выше" disabled></button>
</div>
<div class="address-frame"><div data-ui="address" class="address" tabindex="0" aria-label="Путь к папке"></div><div class="address-fade"></div></div><div class="media-head-actions">
<button type="button" data-ui="favorites" class="icon-button" aria-pressed="false" title="Избранное" aria-label="Избранное">☆</button><details class="view-menu" data-ui="viewMenu"><summary title="Вид миниатюр" aria-label="Вид миниатюр"><span data-ui="viewIcon"></span><span class="menu-caret">⌄</span></summary><div class="menu-pop">
<button type="button" data-view="large">Крупные значки</button>
<button type="button" data-view="medium">Средние значки</button>
<button type="button" data-view="small">Мелкие значки</button>
<button type="button" data-view="list">Список</button><div class="menu-divider"></div><label>Размер миниатюр<input data-ui="tileSize" type="range" min="64" max="164" value="68"></label></div></details>
<button type="button" data-ui="mediaClose" class="icon-button" title="Закрыть панель" aria-label="Закрыть панель"></button></div></div>
<div class="tree-pane" data-ui="treePane">


<div class="tree-foot"><span class="target-dot"></span><small data-ui="targetName"></small>
<button type="button" data-ui="treeOptions" class="icon-button" title="Действия с выбранным изображением" aria-label="Действия с выбранным изображением" hidden>···</button></div>
</div>
<div data-ui="splitResize" tabindex="0" role="separator" aria-label="Изменить соотношение дерева и медиатеки"></div>
<div class="media-pane" data-ui="mediaPane">

<div class="media-toolbar"><label class="search"><span data-ui="searchIcon"></span><input data-ui="query" type="search" placeholder="Поиск изображений" aria-label="Поиск изображений"></label>
<button type="button" data-ui="newFolder" class="icon-button" title="Создать папку" aria-label="Создать папку"></button><select data-ui="sort" aria-label="Сортировка"><option value="name">По имени</option><option value="new">По дате</option><option value="size">По размеру</option></select></div>
<div class="media-scroll" data-ui="mediaScroll" tabindex="0"><div class="media-spacer"><div data-ui="gallery" class="gallery" role="listbox" aria-multiselectable="true" data-view="small"></div></div><div data-ui="emptyGallery" hidden>Папка пуста</div></div>
<div class="media-foot"><div class="media-status"><span data-ui="mediaCount"></span>
<button type="button" data-ui="selectAll">Выбрать все</button>
<button type="button" data-ui="copySelected" class="icon-button" title="Копировать (Ctrl+C)" aria-label="Копировать" disabled></button>
<button type="button" data-ui="placeSelected" disabled>На карту</button></div></div>
</div>
 `;

 const ui=Object.fromEntries([...mount.querySelectorAll('[data-ui]')].map(n=>[n.dataset.ui,n]));
 for(const [name,key] of Object.entries({mediaClose:'close',searchIcon:'search',viewIcon:'tiles',navBack:'back',navForward:'forward',navUp:'up',copySelected:'copy',newFolder:'folderAdd'}))ui[name].innerHTML=icon(key);
 return ui;
}
