import {sceneExplorer} from './scene-explorer.js';
import {icon as glyph,ib} from './bestiary-layout.js';

export const folderArt='<svg viewBox="0 0 100 100" aria-hidden="true"><path d="M10 24H40L48 31H90V80H10Z" fill="#987040"/><path d="M18 37H83V77H18Z" fill="#ffe1b3"/><path d="M8 44H92L88 81H12Z" fill="#daaa68"/></svg>';
export const pickerFolderArt='<svg viewBox="0 0 96 72" aria-hidden="true"><path fill="#947044" d="M5 8h29l8 9h43a5 5 0 0 1 5 5v39H5Z"/><rect x="10" y="21" width="72" height="38" rx="3" fill="#efd6a2"/><path d="M5 27h82a5 5 0 0 1 5 6l-7 29a4 4 0 0 1-4 3H11a6 6 0 0 1-6-6Z" fill="#d7a260"/><path d="M9 29h77" stroke="#f0c992" stroke-width="2"/></svg>';
export function mediaLayout(mount){
 const tab=(id,name,shape)=>`<button type="button" data-ui="${id}" aria-pressed="false">${shape}${name}</button>`;
 return sceneExplorer(mount,{
  media:true,
  tabs:tab('library','Медиатека',glyph('folder'))+tab('allFiles','Все файлы',glyph('image'))+
   tab('favTab','Избранное',glyph('star')),
  search:'Поиск изображений',
  tools:`<select data-ui="sort" aria-label="Сортировка"><option value="name">По имени</option><option value="new">По дате</option><option value="size">По размеру</option></select>
   ${ib('newFolder','folderAdd','Создать папку','data-ui="newFolder"')}
   <span data-ui="uploadSlot"></span>`,
  context:ib('treeOptions','more','Действия с выбранным изображением','data-ui="treeOptions" hidden')+ib('newFloor','plus','Создать этаж','data-ui="newFloor" hidden'),
  gallery:`<div class="media-scroll" data-ui="mediaScroll" tabindex="0">
   <div class="media-spacer"><div data-ui="gallery" class="gallery" role="listbox" aria-label="Изображения" aria-multiselectable="true" data-view="small"></div></div>
   <div data-ui="emptyGallery" hidden>Папка пуста</div>
  </div>`,
  footer:`<div class="footer-status media-status"><strong data-ui="mediaCount"></strong><small data-ui="mediaMeta"></small>
    <button type="button" data-ui="selectAll" title="Выбрать все · Ctrl + A">Выбрать все</button>
    ${ib('clearSelection','close','Снять выбор · Esc','data-ui="clearSelection" hidden')}
   </div>
   <div class="footer-actions" data-ui="actions">
    <button type="button" data-ui="paste" disabled>${glyph('copy')} Вставить</button>
    ${ib('copySelected','copy','Копировать · Ctrl + C','data-ui="copySelected" hidden')}
    ${ib('preview','eye','Просмотр','data-ui="preview" hidden')}
    <button type="button" class="primary" data-ui="placeSelected" hidden>${glyph('pin')} На карту</button>
   </div>`
 });
}
