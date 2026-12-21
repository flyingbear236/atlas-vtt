import {AtlasAppearance} from '../characters/appearance-engine.js';
import {button, campaignAuthorization, escapeHTML as esc, icon, openDialog, options, requestJSON} from './lobby-ui.js';

const maxBytes = 4 * 1024 * 1024;
const path = campaign => '/api/lobby/appearance?'+new URLSearchParams({session:campaign.session});

async function validateFiles(files) {
  if (!files.length || files.length > 24 || files.reduce((total,file)=>total+file.size,0) > maxBytes) {
    throw new Error('Выберите до 24 пакетов суммарным размером до 4 МБ');
  }
  const packages = new Map();
  for (const file of files) {
    let data;
    try { data = JSON.parse(await file.text()); }
    catch { throw new Error(`Не удалось прочитать JSON в файле «${file.name}»`); }
    for (const item of Array.isArray(data) ? data : [data]) {
      AtlasAppearance.validateRaw(item);
      if (packages.has(item.id)) throw new Error(`Повтор пакета ${item.id}`);
      packages.set(item.id,item);
    }
  }
  if (!packages.size || packages.size > 24) throw new Error('Ожидается от 1 до 24 пакетов ATLAS');
  return [...packages.values()];
}

async function read(fetch,campaign,signal) {
  const response = await fetch(path(campaign),{headers:campaignAuthorization(campaign),signal});
  if (!response.ok) throw new Error((await response.text()).trim());
  return response.json();
}

let builtins;
function stock(fetch) {
  builtins ??= fetch('/api/appearance').then(response=>{
    if (!response.ok) throw new Error('Не удалось загрузить каталог внешности');
    return response.json();
  }).catch(error=>{builtins=null;throw error;});
  return builtins;
}

function combine(base,extra = []) {
  return [...new Map([...base,...extra].map(pack=>[pack.id,pack])).values()];
}

function importPacks(state, incoming) {
  const extra = combine(state.extra || [], incoming);
  if (extra.length > 24) throw new Error('В кампанию можно загрузить до 24 пакетов');
  return {extra,off:(state.off || []).filter(id=>!incoming.some(item=>item.id===id))};
}

const upload = `<label class="upload" data-drop>${icon('upload',25)}<span><b>Загрузить appearances.json</b><span class="small">Выберите файл или перетащите сюда пакет ATLAS</span></span><input aria-label="Загрузить appearances.json" type="file" name="packages" accept=".json,application/json" multiple></label>`;
const fields = [['species','Вид'],['gender','Гендер'],['era','Эпоха'],['profession','Профессия'],['variant','Вариант одежды']];

export function openLooks({fetch,campaigns,selected,toast}) {
  let campaign = campaigns.find(item=>item.session===selected) || campaigns[0];
  let draft = {}, engine, base, controller, uploadVersion = 0, seed = 0;
  openDialog('Внешности', `<label class="field">Кампания<select name="campaign">${options(campaigns.map(item=>[item.session,item.name]),campaign.session)}</select></label>
    <div class="manager" id="pane">${upload}<p class="note" role="status"></p><div data-packs></div>
    <div class="studio"><canvas width="220" height="220" aria-label="Предпросмотр внешности"></canvas><div class="fields">
      ${fields.map(([id,label])=>`<label>${label}<select name="${id}"></select></label>`).join('')}
    </div></div><div class="line between"><p class="muted" data-stats></p>${button('Другой портрет','dice','link','data-reroll')}</div>
    <div class="line foot">${button('Встроенные наборы','','link','data-restore')}<button class="primary" type="submit">${icon('check')}Применить к кампании</button></div></div>`,{
    submit:'Сохранить', wide:true,
    close:()=>{controller?.abort();uploadVersion++;},
    async onSubmit() {
      if (!engine) return false;
      await requestJSON(fetch,path(campaign),draft,campaignAuthorization(campaign));
      toast(`Внешности сохранены для «${campaign.name}»`);
    },
    ready(form) {
      const {elements} = form;
      const value = name=>elements[name].value;
      const notice = (message='',bad=false) => {
        const note = form.querySelector('.note');
        note.textContent=message;
        note.classList.toggle('error',bad);
      };
      const choose = (key,items,preferred = value(key)) => {
        elements[key].innerHTML=options(items.map(item=>[item.id,item.label]),preferred);
      };
      const controls = [...form.querySelectorAll('.manager input,.manager select,.manager button')];
      const makeEngine = state=>AtlasAppearance.createEngine(combine(base,state.extra).filter(pack=>!state.off?.includes(pack.id)));
      const selectedFields = () => ({species:value('species'),gender:value('gender'),profession:value('profession'),era:value('era'),seed:`atlas-lobby-${seed}`});
      const paint = () => {
        try {
          const params = selectedFields();
          const variants = engine.availableVariants(params);
          elements.variant.closest('label').hidden=variants.length<2;
          choose('variant',[{id:'auto',label:'Случайный'},...variants]);
          engine.render(form.querySelector('canvas'),{...params,outfitVariant:value('variant')},undefined,300);
        } catch (error) { notice(error.message,true); }
      };
      const professions = (preferred=value('profession')) => {
        const cat=engine.catalog;
        const allowed=cat.compatibility[value('species')][value('era')];
        choose('profession',cat.professions.filter(item=>allowed.includes(item.id)),preferred);
        paint();
      };
      function redraw(focus) {
        const cat = engine.catalog;
        const list = form.querySelector('[data-packs]');
        list.replaceChildren();
        for (const pack of combine(base,draft.extra)) {
          const enabled = !draft.off?.includes(pack.id);
          const row = document.createElement('label');
          row.className='line pack';
          row.innerHTML=`<span class="full"><b title="${esc(pack.label)}">${esc(pack.label)}</b><small>${esc(pack.id)} · ${esc(pack.version)} · ${draft.extra?.includes(pack)?'Загружен':'Встроен'}</small></span><input type="checkbox"${enabled?' checked':''}${pack.id==='atlas.core'?' disabled':''}>`;
          const control = row.querySelector('input');
          control.onchange = () => {
            const off = new Set(draft.off || []);
            if (control.checked) off.delete(pack.id); else off.add(pack.id);
            try {
              const next = {...draft,off:[...off]};
              engine = makeEngine(next);
              draft=next;
              redraw(control.checked ? pack : null);
              notice('Изменения вступят в силу после применения к кампании.');
            } catch (error) { control.checked=enabled; notice(error.message,true); }
          };
          list.append(row);
        }
        choose('species',cat.species,focus?.data?.species?.[0]?.id || value('species'));
        choose('gender',cat.genders,focus?.data?.genders?.[0]?.id || value('gender'));
        choose('era',cat.eras,focus?.data?.eras?.[0]?.id || value('era'));
        professions(focus?.data?.professions?.[0]?.id);
        form.querySelector('[data-stats]').textContent=`Виды · ${cat.species.length} / Эпохи · ${cat.eras.length} / Профессии · ${cat.professions.length}`;
      }
      async function load() {
        controller?.abort();
        const active = controller = new AbortController();
        uploadVersion++;
        engine = null;
        controls.forEach(control=>{control.disabled=true;});
        form.querySelector('[data-packs]').replaceChildren();
        form.querySelector('canvas').width=220;
        notice('Загрузка…');
        try {
          const [bundled,state] = await Promise.all([stock(fetch),read(fetch,campaign,active.signal)]);
          if (active.signal.aborted) return;
          base=bundled;
          draft=state;
          engine=makeEngine(draft);
          controls.forEach(control=>{control.disabled=false;});
          redraw();
          notice();
        } catch (error) { if (!active.signal.aborted) notice(error.message,true); }
      }
      async function add(files) {
        if (!files.length || !engine) return;
        const version = ++uploadVersion;
        const apply = form.querySelector('.manager [type=submit]');
        apply.disabled=true;
        try {
          const incoming = await validateFiles(files);
          if (uploadVersion !== version) return;
          const next = importPacks(draft,incoming);
          engine=makeEngine(next);
          draft=next;
          redraw(incoming.at(-1));
          notice('Проверено · '+incoming.map(pack=>pack.label).join(', ')+'. Примените изменения к кампании.');
        } catch(error) { if (uploadVersion === version) notice(error.message,true); }
        finally {
          if (uploadVersion === version) { elements.packages.value=''; apply.disabled=false; }
        }
      }
      elements.campaign.onchange = () => { campaign=campaigns.find(item=>item.session===value('campaign')); void load(); };
      for (const key of ['species','era']) elements[key].onchange=()=>professions();
      for (const key of ['gender','profession','variant']) elements[key].onchange=paint;
      form.querySelector('[data-reroll]').onclick=()=>{seed++;paint();};
      form.querySelector('[data-restore]').onclick=()=>{
        draft={};
        engine=makeEngine(draft);
        redraw();
        notice('После сохранения в кампании будут доступны встроенные наборы.');
      };
      elements.packages.onchange=()=>add([...elements.packages.files]);
      const drop = form.querySelector('[data-drop]');
      drop.ondragover=event=>{event.preventDefault();drop.classList.add('over');};
      drop.ondragleave=()=>drop.classList.remove('over');
      drop.ondrop=event=>{event.preventDefault();drop.classList.remove('over');void add([...event.dataTransfer.files]);};
      void load();
    },
  });
}

export async function readLooksFile(fetch,file) {
  const [base,extra] = await Promise.all([stock(fetch),validateFiles([file])]);
  AtlasAppearance.createEngine(combine(base,extra));
  return {extra};
}

export function installLooks(fetch,campaign,config) {
  return requestJSON(fetch,path(campaign),config,campaignAuthorization(campaign));
}
