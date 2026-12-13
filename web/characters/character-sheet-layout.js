// Character-sheet presentation preferences. No mechanical character state is stored here.
export const LAYOUT_VERSION = 1;
const MAX_TABS = 32, MAX_SECTIONS = 128, MAX_ITEMS = 2048;
const builtin = [{id:'stats',name:'Статы'},{id:'actions',name:'Действия'},{id:'inventory',name:'Инвентарь'},{id:'effects',name:'Эффекты'}];
const keyFor = (scope) => `atlas-character-sheet:v1:${encodeURIComponent(String(scope).slice(0,256))}`;
const validItem = value => typeof value === 'string' && /^(stat|action):/.test(value) && value.length <= 150 && !/[\u0000-\u001f]/.test(value) && value.slice(value.indexOf(':')+1).trim().length > 0;
const cleanID = value => typeof value === 'string' && /^[^\s\u0000-\u001f]{1,180}$/.test(value) ? value : '';
const label = value => typeof value === 'string' && value.trim() ? value.trim().slice(0,120) : '';
const compare = (a,b) => a.localeCompare(b,'ru',{sensitivity:'base'}) || (a < b ? -1 : a > b ? 1 : 0);
const fresh = () => ({version:LAYOUT_VERSION,tabs:builtin.map(tab=>({...tab,sections:[]})),hidden:[]});
// A path such as stat.basic.strength or stat."Базовые".strength groups
// automatically, unless the definition explicitly specifies a group.
export function sheetStatGroup(id,explicit=''){
 if(typeof explicit==='string'&&explicit.trim())return explicit;
 const path=String(id||'').replace(/^stats?\./,'');
 const match=/^(?:"((?:\\.|[^"\\])*)"|'((?:\\.|[^'\\])*)'|([^\.]+))\./.exec(path);
 return match?(match[1]??match[2]??match[3]).replace(/\\(["'])/g,'$1'):'';
}
export function normalizeLayout(raw) {
 const layout=fresh();if(!raw||raw.version!==LAYOUT_VERSION||!Array.isArray(raw.tabs))return layout;
 if(raw.actionsHidden===true){layout.actionsHidden=true;layout.tabs=layout.tabs.filter(tab=>tab.id!=='actions');}
 const usedTabs=new Set(builtin.map(tab=>tab.id)),seenSections=new Set();
 for(const source of raw.tabs.slice(0,MAX_TABS)){
  if(!source||!cleanID(source.id))continue;
  let tab=layout.tabs.find(t=>t.id===source.id);
  if(!tab){if(usedTabs.has(source.id))continue;usedTabs.add(source.id);tab={id:source.id,name:label(source.name)||source.id,sections:[]};layout.tabs.push(tab);}
  else if(label(source.name))tab.name=label(source.name);
  if(source.hideEmpty===true)tab.hideEmpty=true;
  for(const section of (Array.isArray(source.sections)?source.sections:[]).slice(0,MAX_SECTIONS)){
   if(!section||!cleanID(section.id)||seenSections.has(section.id))continue;
   seenSections.add(section.id);
   const items=[],local=new Set();
   for(const item of (Array.isArray(section.items)?section.items:[]).slice(0,MAX_ITEMS))if(validItem(item)&&!local.has(item)){local.add(item);items.push(item);}
   tab.sections.push({id:section.id,name:label(section.name)||section.id,view:section.view==='grid'?'grid':'list',collapsed:section.collapsed===true,items});
  }
 }
 // Older layouts always keep Actions unless the user explicitly removed it.
 const order=raw.tabs.map(tab=>tab?.id);layout.tabs.sort((a,b)=>(order.indexOf(a.id)<0?order.length:order.indexOf(a.id))-(order.indexOf(b.id)<0?order.length:order.indexOf(b.id)));
 if(layout.tabs.some(tab=>tab.id===raw.defaultTab))layout.defaultTab=raw.defaultTab;
 if(layout.actionsHidden&&layout.tabs.some(tab=>tab.id===raw.actionsFallback))layout.actionsFallback=raw.actionsFallback;
 for(const field of ['hidden','shown'])layout[field]=[...new Set((Array.isArray(raw[field])?raw[field]:[]).filter(validItem).slice(0,MAX_ITEMS))];
 const allocated=new Set();for(const tab of layout.tabs)for(const section of tab.sections)section.items=section.items.filter(item=>{if(allocated.has(item))return false;allocated.add(item);return true;});
 return layout;
}
// A saved layout holds only manual placements and visibility overrides. Tabs
// are rebased onto the newest rule defaults; v1 browser layouts are supported.
export function rulesetDefaultLayout(config){
 const tabs=builtin.map(t=>({...t,sections:[]}));
 for(const [id,source] of Object.entries(config?.tabs||{})){
  let tab=tabs.find(t=>t.id===id);
  if(!tab){tab={id,name:source.name||id,sections:[]};tabs.push(tab);}
  if(source.name)tab.name=source.name;
  if(source.hideEmpty)tab.hideEmpty=true;
 }
 const order=config?.tabOrder||[];
 const rank=id=>order.includes(id)?order.indexOf(id):order.length;
 tabs.sort((a,b)=>rank(a.id)-rank(b.id));
 return normalizeLayout({version:LAYOUT_VERSION,tabs,defaultTab:config?.defaultTab});
}
const tabBaseline=layout=>layout.tabs.map(({id,name})=>({id,name}));
export function mergeRuleLayout(raw,config){
 const base=rulesetDefaultLayout(config);
 if(!raw||raw.version!==LAYOUT_VERSION||!Array.isArray(raw.tabs))return base;
 const saved=normalizeLayout(raw),prior=Array.isArray(raw.ruleTabs)?raw.ruleTabs:tabBaseline(fresh());
 const priorIDs=prior.map(t=>t.id),savedIDs=saved.tabs.map(t=>t.id),baseIDs=base.tabs.map(t=>t.id);
 const byID=new Map(base.tabs.map(tab=>[tab.id,tab]));
 for(const old of saved.tabs){
  const tab=byID.get(old.id),before=prior.find(t=>t.id===old.id);
  if(tab){tab.sections=old.sections;if(!before||old.name!==before.name)tab.name=old.name;}
  else if(!before||old.sections.length||old.name!==before.name)byID.set(old.id,{...old,hideEmpty:false});
 }
 for(const id of priorIDs)if(!savedIDs.includes(id)&&!builtin.some(t=>t.id===id))byID.delete(id);
 if(saved.actionsHidden)byID.delete('actions');
 const common=priorIDs.filter(id=>savedIDs.includes(id));
 const reordered=JSON.stringify(common)!==JSON.stringify(savedIDs.filter(id=>priorIDs.includes(id)))||savedIDs.some(id=>!priorIDs.includes(id));
 // Keep user order when explicitly changed, insert new rule tabs near their
 // nearest rule neighbour instead of discarding them on an update.
 let ids=reordered?savedIDs.filter(id=>byID.has(id)):baseIDs.filter(id=>byID.has(id));
 for(const id of baseIDs){if(ids.includes(id)||!byID.has(id))continue;const index=baseIDs.indexOf(id);const successor=baseIDs.slice(index+1).find(x=>ids.includes(x));ids.splice(successor?ids.indexOf(successor):ids.length,0,id);}
 for(const id of byID.keys())if(!ids.includes(id))ids.push(id);
 const defaultTab=saved.defaultTab!==(raw.ruleDefault||undefined)?saved.defaultTab:base.defaultTab;
 return normalizeLayout({...saved,tabs:ids.map(id=>byID.get(id)),defaultTab});
}
export function loadLayout(scope,config){try{return mergeRuleLayout(JSON.parse(localStorage.getItem(keyFor(scope))),config);}catch{return rulesetDefaultLayout(config);}}
export function saveLayout(scope,layout,config){try{const base=rulesetDefaultLayout(config);localStorage.setItem(keyFor(scope),JSON.stringify({...normalizeLayout(layout),ruleTabs:tabBaseline(base),ruleDefault:base.defaultTab}));return true;}catch{return false;}}
export function resetLayout(scope,config){try{localStorage.removeItem(keyFor(scope));}catch{}return rulesetDefaultLayout(config);}
export function resolveSheetTab(layout,current=''){
 if(layout.tabs.some(tab=>tab.id===current))return current;
 for(const id of [layout.defaultTab,layout.actionsHidden?layout.actionsFallback:'actions',layout.tabs[0]?.id])if(layout.tabs.some(t=>t.id===id))return id;
 return '';
}
export function sheetEntryTab(layout,type){
 if(type!=='action')return 'stats';
 if(!layout.actionsHidden)return 'actions';
 return layout.actionsFallback&&layout.actionsFallback!=='effects'?layout.actionsFallback:'stats';
}
export function removeSheetTab(layout,id){
 const next=normalizeLayout(layout),index=next.tabs.findIndex(tab=>tab.id===id);
 if(index<0||['stats','inventory','effects'].includes(id))return next;
 const [removed]=next.tabs.splice(index,1);
 if(id==='actions')next.actionsHidden=true;
 if(id==='actions'||id===next.actionsFallback)next.actionsFallback=(next.tabs[index]||next.tabs[index-1]).id;
 if(id===next.defaultTab)delete next.defaultTab;
 for(const section of removed.sections){
  for(const key of section.items){
   const tab=next.tabs.find(tab=>tab.id===sheetEntryTab(next,key.startsWith('action:')?'action':'stat'));
   const groupID=`auto:${tab.id}:restored`;
   let group=tab.sections.find(section=>section.id===groupID);
   if(!group){group={id:groupID,name:'Восстановлено',view:'list',collapsed:false,items:[]};tab.sections.push(group);}
   group.items.push(key);
  }
 }
 return next;
}
export function sheetEntryVisible(layout,entry,manage=false){
 if(entry.ui?.visibility==='technical'&&!manage)return false;
 if(layout.hidden.includes(entry.key))return false;
 if(layout.shown?.includes(entry.key))return true;
 switch(entry.ui?.visibility){
  case 'hidden':case 'technical':return false;
  case 'conditional':return entry.condition===true;
  default:return true;
 }
}
export function revealSheetEntry(layout,key){
 layout.hidden=layout.hidden.filter(item=>item!==key);
 layout.shown=[...new Set([...(layout.shown||[]),key])];return layout;
}
export function buildSheet(layout,entries,{editing=false,manage=false,showAllStats=false}={}){
 const copy=normalizeLayout(layout),exists=new Map(entries.filter(entry=>manage&&showAllStats&&entry.type==='stat'||sheetEntryVisible(copy,entry,manage)).map(entry=>[entry.key,entry]));const allocated=new Set();
 const orderOf=entry=>entry.ui?.order||0;
 const compareEntry=(a,b)=>orderOf(a)-orderOf(b)||compare(a.name,b.name)||compare(a.key,b.key);
 const grouped=new Map();
 for(const tab of copy.tabs)for(const section of tab.sections){
  section.items=section.items.filter(key=>{if(!exists.has(key)||allocated.has(key))return false;allocated.add(key);return true;});
 }
 for(const entry of exists.values()){
  if(allocated.has(entry.key))continue;
  const ui=entry.ui||{},tab=copy.tabs.some(t=>t.id===ui.tab)?ui.tab:sheetEntryTab(copy,entry.type);
  const name=label(ui.section)||label(entry.group)||(entry.type==='action'?'Прочие действия':'Характеристики'),groupKey=`${tab}\0${name}`;
  if(!grouped.has(groupKey))grouped.set(groupKey,{tab,name,items:[]});grouped.get(groupKey).items.push(entry);
 }
 for(const group of grouped.values())group.items.sort(compareEntry);
 for(const group of [...grouped.values()].sort((a,b)=>a.tab.localeCompare(b.tab)||orderOf(a.items[0])-orderOf(b.items[0])||compare(a.name,b.name))){
  const tab=copy.tabs.find(tab=>tab.id===group.tab),id=`auto:${group.tab}:${encodeURIComponent(group.name).slice(0,130)}`;
  // An explicitly moved automatic section keeps its personal destination.
  let section=copy.tabs.flatMap(t=>t.sections).find(section=>section.id===id);
  if(!section){section={id,name:group.name,view:group.items.find(entry=>entry.ui?.view)?.ui.view||(group.tab==='actions'?'grid':'list'),collapsed:false,items:[]};tab.sections.push(section);}
  section.items.push(...group.items.map(entry=>entry.key));
 }
 for(const tab of copy.tabs)for(const section of tab.sections){
  section.configured=section.items.some(key=>!!exists.get(key)?.ui?.section);
  section.explicitView=section.items.some(key=>!!exists.get(key)?.ui?.view);
 }
 if(!editing)copy.tabs=copy.tabs.filter(tab=>!tab.hideEmpty||tab.sections.some(s=>s.items.length));
 return copy;
}
export function moveEntry(layout,key,toTab,toSection,before=''){
 const copy=normalizeLayout(layout),target=copy.tabs.find(t=>t.id===toTab)?.sections.find(s=>s.id===toSection);if(!target)return copy;
 for(const tab of copy.tabs)for(const section of tab.sections)section.items=section.items.filter(item=>item!==key);
 copy.hidden=copy.hidden.filter(item=>item!==key);const index=target.items.indexOf(before);target.items.splice(index<0?target.items.length:index,0,key);return copy;
}
