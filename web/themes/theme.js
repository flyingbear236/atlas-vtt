// The picker, CSS custom properties and canvas share these values.
// Register palettes here. Layout and typography belong to the components.
function theme(id, name, description, values) {
  const tokens = {
    scheme:'dark', warning:'#efc581', swatchInk:'#17221b', shadowInk:'rgb(0 0 0 / 24%)',
    fog:'#060c10', fogTranslucent:'rgba(6,12,16,.91)', laser:'#ff4458', laserGlow:'#ff3344',
    ...values
  };
  return {id, name, description, tokens};
}

export const themes = [
  theme('graphite', 'Графит / медь', 'Тёмный нейтральный интерфейс тактического редактора.', {
    bg:'#17191b', panel:'#222529', raised:'#2b2e32', inset:'#1b1d20', border:'#41454a',
    text:'#f0eee9', muted:'#a9adb3', accent:'#f6a14e', on:'#20160e', selected:'#3a3028',
    ok:'#a5c9a0', bad:'#f29c91', map:'#343a3b', mapline:'#747c7c',
  }),
  theme('paper', 'Пергамент / сургуч', 'Тёплая бумага и сургучно-красные акценты.', {
    bg:'#e6d9bb', panel:'#f5ebd3', raised:'#ede0c1', inset:'#e9dbba', border:'#b8a689',
    text:'#29221b', muted:'#6d5b49', accent:'#982f3f', on:'#fff9ed', selected:'#e9d1c5',
    ok:'#385c36', bad:'#982f3f', map:'#d5c6a9', mapline:'#87765c',
    scheme:'light', warning:'#814d17'
  }),
  theme('matrix', 'Терминал', 'Почти чёрные панели, зелёные линии и светлый текст.', {
    bg:'#070b09', panel:'#0d1410', raised:'#142017', inset:'#080e0a', border:'#285a3a',
    text:'#e8f4ec', muted:'#9bbca7', accent:'#69e88c', on:'#092313', selected:'#142f1d',
    ok:'#8cf3a4', bad:'#ff9e92', map:'#14261a', mapline:'#3a7049',
  }),
  theme('naval', 'Морской штаб', 'Холодный сланец, циан, строгое инструментальное оформление.', {
    bg:'#121c25', panel:'#1b2935', raised:'#253745', inset:'#14212b', border:'#405869',
    text:'#e6eef1', muted:'#a7bac7', accent:'#8bd1db', on:'#12272d', selected:'#25434c',
    ok:'#a0d4ad', bad:'#ffaaa0', map:'#2c414b', mapline:'#6d929e',
  }),
  theme('editorial', 'Архив / кобальт', 'Светлая техническая документация, чёткие линии.', {
    bg:'#e1e4e6', panel:'#f6f7f5', raised:'#e8ebec', inset:'#e9ecef', border:'#a9b2b9',
    text:'#202930', muted:'#52606b', accent:'#244fae', on:'#ffffff', selected:'#d9e3f7',
    ok:'#286644', bad:'#9b3044', map:'#cbd1d6', mapline:'#8795a1',
    scheme:'light', warning:'#7c510d'
  }),
  theme('burgundy', 'Ночная библиотека', 'Чернильно-сливовые панели и латунные акценты.', {
    bg:'#1a141c', panel:'#281e2a', raised:'#352637', inset:'#201722', border:'#594458',
    text:'#f4e9e5', muted:'#c0abbc', accent:'#e7bc82', on:'#2a1c17', selected:'#493141',
    ok:'#b5d3a7', bad:'#ff9cac', map:'#423342', mapline:'#91748c',
  }),
  theme('industrial', 'Полевой комплект', 'Оливково-серые панели и сигнальный жёлтый.', {
    bg:'#22241e', panel:'#30332a', raised:'#3b4034', inset:'#272a23', border:'#5b6250',
    text:'#f2efe2', muted:'#b9bca8', accent:'#e4d454', on:'#25250d', selected:'#45442b',
    ok:'#b9d59b', bad:'#ffac98', map:'#3b4135', mapline:'#808975',
  }),
];

// The same accent needs darker ink on paper. Keep the old swatch values
// for importing settings saved before full palettes were available.
export const accents = [
  {id:'sage', name:'Шалфей', dark:'#c2d89b', light:'#405c22'},
  {id:'green', name:'Зелёный', dark:'#8cba99', light:'#216043', legacy:'#769d82'},
  {id:'blue', name:'Синий', dark:'#86b6d6', light:'#215783'},
  {id:'lavender', name:'Лавандовый', dark:'#bda6d7', light:'#684187', legacy:'#b59bcf'},
  {id:'clay', name:'Терракотовый', dark:'#dca492', light:'#883c30', legacy:'#d49a91'},
  {id:'gold', name:'Золотой', dark:'#d7bc83', light:'#715214'},
  {id:'gray', name:'Серый', dark:'#a8b3b4', light:'#444f55'},
];

export const preferenceKey = 'atlas-appearance-v1';
export let current = themes[0];
export let accent;
export let paint = current.tokens;
export let mapBackground = paint.bg;

export function accentColor(choice) {
  return choice ? choice[current.tokens.scheme] : current.tokens.accent;
}

export function applyAppearance(root, preference) {
  current = themes.find(item => item.id === preference?.id) ?? themes[0];
  accent = accents.find(item => item.id === preference?.accent);
  paint = accent ? {...current.tokens, accent:accentColor(accent)} : current.tokens;
  mapBackground = paint.bg;
  root.dataset.theme = current.id;
  for (const [name, value] of Object.entries(paint)) {
    const property = name.replace(/[A-Z]/g, letter => '-' + letter.toLowerCase());
    root.style.setProperty('--' + property, String(value));
  }
}

export function restoreAppearance(root, browser) {
  let saved;
  try {
    const stored = browser.localStorage.getItem(preferenceKey);
    if (stored === null) {
      const color = JSON.parse(browser.localStorage.getItem('atlas-interface-accent-v1'));
      saved = {accent:accents.find(item => (item.legacy ?? item.dark) === color)?.id};
    } else {
      saved = JSON.parse(stored);
    }
  } catch { /* Missing or blocked storage uses the default palette. */ }
  applyAppearance(root, saved);
}

export function saveAppearance(browser) {
  try {
    browser.localStorage.setItem(preferenceKey, JSON.stringify({id:current.id, accent:accent?.id}));
    return true;
  } catch {
    return false;
  }
}
