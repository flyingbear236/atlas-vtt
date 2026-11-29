// All new popup close controls use the same accessible, centered icon.
export function popupClose(onClose,corner=true){
 const button=document.createElement('button');button.type='button';button.className=`popup-close subtle${corner?' popup-close-corner':''}`;button.textContent='×';button.title='Закрыть';button.setAttribute('aria-label','Закрыть');button.onclick=onClose;return button;
}
