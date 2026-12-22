import {AtlasAppearance} from '../characters/appearance-engine.js';
import {button, campaignAuthorization, escapeHTML as esc, icon, openDialog, options, requestJSON} from './lobby-ui.js';

const maxBytes = 4 * 1024 * 1024;
const path = campaign => '/api/lobby/appearance?'+new URLSearchParams({session:campaign.session});

async function validateFiles(files) {
  if (!files.length || files.length > 24 || files.some(file=>file.size>maxBytes) ||
      files.reduce((total,file)=>total+file.size,0) > 16*1024*1024) {
    throw new Error('Выберите до 24 файлов, до 4 МБ каждый и до 16 МБ суммарно');
  }
  const packages = new Map();
  for (const file of files) {
    let data;
    try { data = JSON.parse(await file.text()); }
    catch { throw new Error(`Не удалось прочитать JSON в файле «${file.name}»`); }
    for (const item of Array.isArray(data) ? data : [data]) {
      try { AtlasAppearance.validateRaw(item); }
      catch (error) { throw new Error(`«${file.name}» — ${error.message}`); }
      if (packages.has(item.id)) throw new Error(`Повтор пакета ${item.id}`);
      packages.set(item.id,item);
    }
  }
  if (!packages.size || packages.size > 24) throw new Error('Ожидается от 1 до 24 пакетов ATLAS');
  return [...packages.values()];
}

async function read(fetch,campaign,signal) {
  const response = await fetch(path(campaign)+'&project=1',{headers:campaignAuthorization(campaign),signal});
  if (!response.ok) throw new Error((await response.text()).trim());
  return response.json();
}

let builtins;
function stock(fetch) {
  builtins ??= fetch('/api/appearance?packs=1').then(response=>{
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

const upload = `<label class="upload" data-drop>${icon('upload',25)}<span><b>Загрузить пакеты внешности</b><span class="small">Выберите или перетащите JSON-пакеты v3 или одежду v2</span></span><input aria-label="Загрузить пакеты внешности" type="file" name="packages" accept=".json,application/json" multiple></label>`;
const fields = [['species','Вид'],['gender','Гендер'],['age','Возраст'],['era','Эпоха'],['profession','Профессия'],['variant','Вариант одежды']];

export function openLooks({fetch,campaigns,selected,toast}) {
  let campaign = campaigns.find(item=>item.session===selected) || campaigns[0];
  let draft = {}, engine, revision, base, controller, uploadVersion = 0, paintVersion = 0, seed = 0;
  openDialog('Внешности', `<label class="field">Кампания<select name="campaign">${options(campaigns.map(item=>[item.session,item.name]),campaign.session)}</select></label>
    <div class="manager" id="pane">${upload}<p class="note" role="status"></p><div data-packs></div>
    <div class="studio"><canvas width="220" height="220" aria-label="Предпросмотр внешности"></canvas><div class="fields">
      ${fields.map(([id,label])=>`<label>${label}<select name="${id}"></select></label>`).join('')}
    </div></div><div class="line between"><p class="muted" data-stats></p>${button('Другой портрет','dice','link','data-reroll')}</div>
    <div class="line foot">${button('Сервер и файлы проекта','','link','data-restore')}<button class="primary" type="submit">${icon('check')}Применить к кампании</button></div></div>`,{
    submit:'Сохранить', wide:true,
    close:()=>{controller?.abort();uploadVersion++;paintVersion++;},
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
        elements[key].closest('label').hidden=!items.length||key==='age'&&items.length===1;
      };
      const controls = [...form.querySelectorAll('.manager input,.manager select,.manager button')];
      const makeEngine = async state=>{
        const reply = await requestJSON(fetch,path(campaign),{...state,preview:'catalog'},campaignAuthorization(campaign));
        return {engine:AtlasAppearance.createEngine(reply.catalog),revision:reply.revision};
      };
      const selectedFields = () => ({species:value('species'),age:value('age')||'adult',gender:value('gender'),profession:value('profession'),era:value('era'),seed:`atlas-lobby-${seed}`});
      const paint = async () => {
        const active = ++paintVersion;
        const shown = engine;
        const scope = campaign;
        try {
          const params = selectedFields();
          const variants = shown.options(params);
          choose('variant',variants.length?[{id:'auto',label:'Случайный'},{id:'none',label:'Без одежды'},...variants]:[]);
          const {seed,...tags} = params;
          tags.outfit=value('variant')||'none';
          if(!tags.era||tags.outfit==='none')delete tags.era;
          if(!tags.profession||tags.outfit==='none')delete tags.profession;
          const signal=controller.signal;
          const fetchRecord = rev=>fetch(path(scope),{
            method:'POST',headers:{...campaignAuthorization(scope),'Content-Type':'application/json'},
            body:JSON.stringify({preview:'record',revision:rev,params:tags,seed}),
            signal,
          });
          let response = await fetchRecord(revision);
          if (response.status===409 && active===paintVersion) {
            const refreshed = await makeEngine(draft);
            if (active!==paintVersion) return;
            response = await fetchRecord(refreshed.revision);
          }
          if (active!==paintVersion) return;
          if (!response.ok) throw Error((await response.text()).trim());
          const record = await response.json();
          if (active!==paintVersion) return;
          const result = shown.render(form.querySelector('canvas'),record,undefined,300);
          if (result.diagnostic) notice(result.diagnostic,true);
          else if (form.querySelector('.note').classList.contains('error')) notice();
        } catch (error) { if (active===paintVersion) notice(error.message,true); }
      };
      const professions = (preferred=value('profession')) => {
        const cat=engine.catalog;
        const outfits=engine.options({...selectedFields(),profession:''});
        choose('profession',Object.values(cat.professions).filter(({id})=>outfits.some(o=>!o.tags.profession?.length||o.tags.profession.includes(id))),preferred);
        void paint();
      };
      const profiles = (focus) => {
        const cat=engine.catalog,sp=cat.species[value('species')];
        const tags=focus?.data?.outfits?.[0]?.tags;
        choose('age',Object.values(cat.ages).filter(a=>sp.profiles[a.id]),value('age')||'adult');
        const available=engine.options({...selectedFields(),era:'',profession:''});
        choose('era',Object.values(cat.eras).filter(e=>available.some(o=>!o.tags.era?.length||o.tags.era.includes(e.id))),
          focus?.data?.eras?.[0]?.id || tags?.era?.[0] || value('era') || 'medieval');
        professions(focus?.data?.professions?.[0]?.id || tags?.profession?.[0]);
      };
      const configure = async (next,focus,message) => {
        const active=++uploadVersion;
        const apply=form.querySelector('.manager [type=submit]');
        apply.disabled=true;
        try {
          const setup=await makeEngine(next);
          if (active!==uploadVersion) return false;
          ({engine,revision}=setup);
          draft=next;
          controls.forEach(control=>{control.disabled=false;});
          redraw(focus);
          notice(message);
          return true;
        } catch (error) {
          if (active===uploadVersion) notice(error.message,true);
          return false;
        } finally {
          if (active===uploadVersion) apply.disabled=!engine;
        }
      };
      function redraw(focus) {
        const cat = engine.catalog;
        const list = form.querySelector('[data-packs]');
        list.replaceChildren();
        for (const pack of combine(base,draft.extra)) {
          const enabled = !draft.off?.includes(pack.id);
          const row = document.createElement('label');
          row.className='line pack';
          const source=draft.extra?.includes(pack)?'Примерочная':pack.project?'Файл проекта':'Сервер';
          row.innerHTML=`<span class="full"><b title="${esc(pack.label)}">${esc(pack.label)}</b><small>${esc(pack.id)} · ${esc(pack.version)} · ${source}</small></span><input type="checkbox"${enabled?' checked':''}${pack.id==='atlas.core'?' disabled':''}>`;
          const control = row.querySelector('input');
          control.onchange = async () => {
            const off = new Set(draft.off || []);
            if (control.checked) off.delete(pack.id); else off.add(pack.id);
            const next = {...draft,off:[...off]};
            if (!await configure(next,control.checked ? pack : null,'Изменения вступят в силу после применения к кампании.')) control.checked=enabled;
          };
          list.append(row);
        }
        choose('species',Object.values(cat.species),focus?.data?.species?.[0]?.id || value('species') || 'human');
        choose('gender',Object.values(cat.genders),focus?.data?.genders?.[0]?.id || value('gender') || 'unspecified');
        profiles(focus);
        form.querySelector('[data-stats]').textContent=`Виды · ${Object.keys(cat.species).length} / Эпохи · ${Object.keys(cat.eras).length} / Профессии · ${Object.keys(cat.professions).length}`;
      }
      async function load() {
        controller?.abort();
        const active = controller = new AbortController();
        uploadVersion++;
        paintVersion++;
        engine = null;
        controls.forEach(control=>{control.disabled=true;});
        form.querySelector('[data-packs]').replaceChildren();
        form.querySelector('canvas').width=220;
        notice('Загрузка…');
        try {
          const [bundled,state] = await Promise.all([stock(fetch),read(fetch,campaign,active.signal)]);
          if (active.signal.aborted) return;
          base=combine(bundled,state.project.map(pack=>({...pack,project:true})));
          draft=state.config;
          const setup=await makeEngine(draft);
          if (active.signal.aborted) return;
          ({engine,revision}=setup);
          controls.forEach(control=>{control.disabled=false;});
          redraw();
          notice();
        } catch (error) {
          if (!active.signal.aborted) {
            form.querySelector('[data-restore]').disabled=!base;
            notice(error.message,true);
          }
        }
      }
      async function add(files) {
        if (!files.length || !engine) return;
        const version = ++uploadVersion;
        try {
          const incoming = await validateFiles(files);
          if (uploadVersion !== version) return;
          const next = importPacks(draft,incoming);
          await configure(next,incoming.at(-1),'Проверено · '+incoming.map(pack=>pack.label).join(', ')+'. Примените изменения к кампании.');
        } catch(error) { if (uploadVersion === version) notice(error.message,true); }
        finally { if (controller && !controller.signal.aborted) elements.packages.value=''; }
      }
      elements.campaign.onchange = () => { campaign=campaigns.find(item=>item.session===value('campaign')); void load(); };
      for (const key of ['species','age','gender']) elements[key].onchange=()=>profiles();
      elements.era.onchange=()=>professions();
      for (const key of ['profession','variant']) elements[key].onchange=()=>void paint();
      form.querySelector('[data-reroll]').onclick=()=>{seed++;void paint();};
      form.querySelector('[data-restore]').onclick=()=>{
        void configure({},null,'После сохранения останутся наборы сервера и файлов проекта.');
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
  const extra = await validateFiles([file]);
  await requestJSON(fetch,'/api/lobby/appearance/validate',{extra});
  return {extra};
}

export function installLooks(fetch,campaign,config) {
  return requestJSON(fetch,path(campaign),config,campaignAuthorization(campaign));
}
