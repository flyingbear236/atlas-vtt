// All new popup close controls use the same accessible, centered icon.
export function popupClose(onClose,corner=true){
 const button=document.createElement('button');button.type='button';button.className=`popup-close subtle${corner?' popup-close-corner':''}`;button.textContent='×';button.title='Закрыть';button.setAttribute('aria-label','Закрыть');button.onclick=onClose;return button;
}

// The sequence follows the stacking order of the non-modal panels.
const escapeControls=[
 '.action-reference-close',
 '.character-item-drawer-close',
 '.action-trace-close',
 '.character-trace-close',
 '.token-catalog-picker > .popup-close',
 '[data-asset-picker-close]',
 '.preset-editor-modal [data-close]',
 '[data-definition-close]',
 '[data-initiative-toggle][aria-expanded="true"]',
 '.table-header .header-menu[open] > summary',
 '[data-journal-close]',
 '.dice-total-overlay > .dice-overlay-close',
 '.media-head > .popup-close',
 '.token-create-panel > .popup-close',
 '#dicePanel .popup-close',
 '.character-sheet-hint-close',
 '.character-table-detail-close',
 '.popup-close:not(#sidebarToggle)'
];

export function installPopupEscape(canCloseSidebar){
 const visible=control=>!control.disabled&&control.checkVisibility({visibilityProperty:true});
 document.addEventListener('keydown',event=>{
  if(event.key!=='Escape'||event.defaultPrevented||event.isComposing||document.querySelector('dialog:modal'))return;
  let close;
  for(const selector of escapeControls){
   close=Array.from(document.querySelectorAll(selector)).findLast(visible);
   if(close)break;
  }
  if(!close&&canCloseSidebar(event)){
   const toggle=document.querySelector('#sidebarToggle[aria-expanded="true"]');
   if(toggle&&visible(toggle))close=toggle;
  }
  if(!close)return;
  event.preventDefault();event.stopImmediatePropagation();
  if(event.repeat)return;
  if(close.tagName==='SUMMARY')close.focus();
  close.click();
 },true);
}
