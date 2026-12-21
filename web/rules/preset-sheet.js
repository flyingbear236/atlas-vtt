// A template draft uses literal base values, not the derived values shown by
// the shared character sheet. Never turn untouched defaults into overrides.
const copy=value=>JSON.parse(JSON.stringify(value));
const same=(a,b)=>JSON.stringify(a)===JSON.stringify(b);

export function presetDraft(snapshot,draft){
 const preset=snapshot.preset;
 for(const [id,definition] of Object.entries(snapshot.statDefinitions||{})){
  const base=preset.stats?.[id]??(definition.default!=null&&snapshot.statFields?.[id]?.base!==undefined?{type:definition.type,value:snapshot.statFields[id].base}:null);
  if(!base)continue;
  if(definition.kind==='resource')draft.resourceInitial[id]=copy(base);
  else draft.stats[id]=copy(base);
 }
 draft.presetBase={stats:copy(draft.stats),resourceInitial:copy(draft.resourceInitial),actionIds:[...(preset.actionIds||[])],inventory:copy(preset.inventory||[]),effectIds:[...(preset.effectIds||[])]};
 draft.actionIds=[...draft.presetBase.actionIds];
 draft.inventory=copy(draft.presetBase.inventory);
 draft.effectIds=[...draft.presetBase.effectIds];
 draft.hotkeys=copy(preset.hotkeys||{});
 return draft;
}
export function presetDraftChanged(draft){
 const base=draft.presetBase;
 return !same(draft.stats,base.stats)||!same(draft.resourceInitial,base.resourceInitial)||!same(draft.actionIds,base.actionIds)||!same(draft.inventory,base.inventory)||!same(draft.effectIds,base.effectIds)||
  !same(draft.hotkeys,draft.base.preset.hotkeys||{});
}
export function presetSavePayload(draft){
 const source=draft.base.preset, stats=copy(source.stats||{});
 for(const key of ['stats','resourceInitial']){
  const before=draft.presetBase[key],after=draft[key];
  for(const id of new Set([...Object.keys(before),...Object.keys(after)])){
   if(same(before[id],after[id]))continue;
   if(!Object.hasOwn(after,id)){delete stats[id];continue;}
   const definition=draft.base.statDefinitions?.[id];
   if(definition&&definition.default==null)continue; // formula-only stat
   Object.defineProperty(stats,id,{value:copy(after[id]),enumerable:true,writable:true,configurable:true});
  }
 }
 // Source/custom fields and derived overrides are kept by the server.
 return {id:source.id,name:draft.name.trim(),kind:source.kind||'',artwork:source.artwork||'',avatarAssetId:source.avatarAssetId||'',stats,actionIds:[...draft.actionIds],inventory:copy(draft.inventory),effectIds:[...draft.effectIds],
  ...(!same(draft.hotkeys,source.hotkeys||{})?{hotkeys:copy(draft.hotkeys)}:{})};
}
