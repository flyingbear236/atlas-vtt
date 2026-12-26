const esc=v=>String(v??'').replace(/[&<>"']/g,k=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[k]));
const clamp=(v,a,b)=>Math.max(a,Math.min(b,v));
const icons={
 folderUp:'<path d="M3 19V5h6l3 3h9v11h-5M8 19H3M12 21V11m-4 4 4-4 4 4"/>',
 star:'<path d="m12 2 3 6.4 7 1-5 5 1.2 7L12 18l-6.2 3.4 1.2-7-5-5 7-1Z"/>',
 copy:'<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M15 5V3H3v12h2"/>',
 eye:'<path d="M2 12Q12 -3 22 12Q12 27 2 12Z"/><circle cx="12" cy="12" r="3"/>',
 brush:'<path d="M11 13 19 3a1.6 1.6 0 0 1 2 2L13 16M11 13c-6-2-4 6-9 7 9 3 14-4 9-7Z"/>',
 template:'<path d="m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5M12 12v10M8 5l9 5M7 12v.5M7 16v.5M17 14v.5"/>',
 dress:'<path d="m8 3-6 4 3 5 3-2v11h8V10l3 2 3-5-6-4a4 4 0 0 1-8 0Z"/>',
 roll:'<rect x="3" y="3" width="18" height="18" rx="4"/><path d="M7 7h.5M16 7h.5M12 12h.5M7 17h.5M16 17h.5" stroke-width="2.8"/>',
 eraser:'<path d="M4 17a2 2 0 0 1 0-3L15 3l7 7-11 11H8ZM9 9l7 7M10 21h11"/>',
 info:'<circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7v.5"/>',
 close:'<path d="m6 6 12 12M18 6 6 18"/>',
 back:'<path d="m12 5-7 7 7 7M5 12h15"/>',
 forward:'<path d="m12 5 7 7-7 7M19 12H4"/>',
 up:'<path d="m5 12 7-7 7 7M12 5v15"/>',
 down:'<path d="m6 9 6 6 6-6"/>',
 right:'<path d="m9 6 6 6-6 6"/>',
 search:'<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4 4"/>',
 folder:'<path d="M3 7V5a1 1 0 0 1 1-1h5l3 3h8a1 1 0 0 1 1 1v11H3Z"/>',
 folderAdd:'<path d="M3 7V5a1 1 0 0 1 1-1h5l3 3h8a1 1 0 0 1 1 1v11H3Z M12 10v6m-3-3h6"/>',
 clock:'<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
 grid:'<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
 large:'<rect x="3" y="3" width="18" height="18" rx="2"/>',
 list:'<path d="M8 5h13M8 12h13M8 19h13M3 5h1M3 12h1M3 19h1"/>',
 tree:'<path d="M4 4h5v5H4zm11 11h6v5h-6zM7 9v9h8M15 4h6v5h-6zM9 6.5h6"/>',
 plus:'<path d="M12 4v16M4 12h16"/>',
 minus:'<path d="M4 12h16"/>',
 upload:'<path d="M12 17V3m-6 6 6-6 6 6M4 17v4h16v-4"/>',
 gear:'<path d="M4 6h16M4 12h16M4 18h16M8 3v6m8 0v6m-6 0v6"/>',
 float:'<rect x="3" y="7" width="14" height="14" rx="1"/><path d="M8 3h13v13M21 3l-9 9"/>',
 center:'<circle cx="12" cy="12" r="6"/><path d="M12 2v4m0 12v4M2 12h4m12 0h4"/><circle cx="12" cy="12" r="1"/>',
 trash:'<path d="M3 6h18M8 6V3h8v3M5 6l1 15h12l1-15"/>',
 edit:'<path d="m4 20 4-1L20 7l-4-4L4 15Z"/>',
 move:'<path d="M12 3v18M3 12h18M9 6l3-3 3 3M9 18l3 3 3-3M6 9l-3 3 3 3m12-6 3 3-3 3"/>',
 check:'<path d="m5 12 4 4 10-10"/>',
 person:'<circle cx="12" cy="7" r="3.5"/><path d="M5 21v-3a7 7 0 0 1 14 0v3"/>',
 people:'<circle cx="9" cy="7" r="3.5"/><path d="M2 21v-3a7 7 0 0 1 14 0v3M17 5a4 4 0 0 1 0 8m1 3a5 5 0 0 1 4 5"/>',
 layers:'<path d="m12 3 10 5-10 5L2 8Zm-10 10 10 5 10-5M2 18l10 5 10-5"/>',
 more:'<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',
 image:'<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8" cy="8" r="1.5"/><path d="m3 17 6-6 4 4 4-5 4 5"/>',
 reset:'<path d="M4 11a8 8 0 1 1 3 7M4 5v6h6"/>',
 book:'<path d="M3 4h7a3 3 0 0 1 3 3v14a3 3 0 0 0-3-3H3zM13 7a3 3 0 0 1 3-3h5v14h-5a3 3 0 0 0-3 3"/>',
 pin:'<path d="m12 22 5-6 2-4a7 7 0 1 0-14 0l2 4 5 6Z"/><circle cx="12" cy="10" r="2"/>',
 fit:'<path d="M3 9V3h6m6 0h6v6m0 6v6h-6m-6 0H3v-6"/><rect x="8" y="8" width="8" height="8" rx="1"/>'
};
const icon=k=>'<svg class="i" viewBox="0 0 24 24" aria-hidden="true">'+(icons[k]||icons.more)+'</svg>';
const ib=(act,k,tip,extra='',cls='')=>'<button type="button" class="icon '+cls+'" data-act="'+act+'" data-tip="'+esc(tip)+'" aria-label="'+esc(tip)+'" '+extra+'>'+icon(k)+'</button>';
const btn=(a,t,cl='',attrs='')=>'<button type="button" class="'+cl+'" data-act="'+a+'" '+attrs+'>'+t+'</button>';
const BLOCKS=[['mechanics','Характеристики и действия'],['inventory','Инвентарь'],['effects','Постоянные эффекты'],['fields','Пользовательские поля'],['images','Изображения']];
const labelForMode=mode=>mode==='link'?'Разместить сохранённого':'Независимая копия';
function menuButton(a,k,t,attrs='',cls='',shortcut=''){return '<button type="button" class="'+cls+'" data-act="'+a+'" '+attrs+'>'+icon(k)+'<span>'+t+'</span>'+(shortcut?'<span class="menu-key">'+esc(shortcut)+'</span>':'')+'</button>';}
const sep='<div class="menu-sep"></div>';
export {esc,clamp,icon,ib,btn,BLOCKS,labelForMode,menuButton,sep};
