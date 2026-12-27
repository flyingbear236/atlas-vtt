import {groupSheetActionSources} from '../actions/action-groups.js';
import {characterEffectsFromSnapshot,effectKey} from './character-effects.js';
import {itemActionPresentation} from '../actions/action-reference.js';
import {itemStacks} from './item-stacks.js';

export const normalizeSheetSearch=value=>String(value??'').trim().toLocaleLowerCase('ru').replaceAll('ё','е');
const matches=(query,...fields)=>normalizeSheetSearch(fields.join(' ')).includes(query);

// The resolved layout is the same visibility boundary as ordinary sheet tabs.
// Match action sources separately: matching one weapon must not expose the
// same action from every other weapon in the inventory.
export function searchCharacterSheet(snapshot,layout,entries,rawQuery){
 const query=normalizeSheetSearch(rawQuery);
 const visible=new Map();
 for(const tab of layout.tabs)for(const section of tab.sections)for(const key of section.items)visible.set(key,section.name);
 const stats=[],actionKeys=[],fallbackActions=[],choices=[],items=[],effects=[];
 const inventory=snapshot.instance?.inventory||[];
 const byItem=new Map(inventory.map(item=>[item.id,item]));
 const byAction=new Map();
 for(const choice of [...(snapshot.effective?.actionSources||[]),...(snapshot.inactiveActionSources||[])]){
  if(!Object.hasOwn(snapshot.actionSelectors||{},choice.actionId))continue;
  if(!byAction.has(choice.actionId))byAction.set(choice.actionId,[]);
  byAction.get(choice.actionId).push(choice);
 }
 for(const entry of entries){
  if(!visible.has(entry.key))continue;
  const id=entry.key.slice(entry.key.indexOf(':')+1);
  const common=matches(query,entry.name,id,entry.group,visible.get(entry.key));
  if(entry.type==='stat'){if(common)stats.push(entry.key);continue;}
  if(entry.type!=='action')continue;
  const sources=byAction.get(id)||[];
  if(snapshot.actions?.[id]?.v04&&sources.length){
   const found=sources.filter(choice=>{
    const item=byItem.get(choice.sourceId);
    const presentation=itemActionPresentation(snapshot,id,choice.sourceId);
    return common||matches(query,snapshot.itemNames?.[choice.sourceId],choice.sourceId,item?.objectId,presentation?.name,presentation?.description);
   });
   if(found.length){actionKeys.push(entry.key);choices.push(...found);}
  }else if(common){actionKeys.push(entry.key);fallbackActions.push(entry.key);}
 }
 const grouped=groupSheetActionSources({...snapshot,effective:{...snapshot.effective,actionSources:choices},inactiveActionSources:[]},[{items:actionKeys}]);
 const actionGroups=[...grouped.byEntry.values()].flat();
 for(const stack of itemStacks(snapshot).order){
  if(stack.items.some(item=>matches(query,snapshot.itemNames?.[item.id],item.objectId,item.id)))items.push(stack.item);
 }
 // Retain the former effects search fields, now independent of its local state filter.
 for(const effect of characterEffectsFromSnapshot(snapshot))if(matches(query,effect.name,effect.id,effect.definitionId,effect.sourceName,effect.sourceId,effect.status,effect.description,effect.mechanic,effect.formula,...(effect.targets||[])))effects.push(effect);
 const count=stats.length+fallbackActions.length+actionGroups.reduce((n,group)=>n+group.choices.length,0)+items.length+effects.length;
 const signature=JSON.stringify([stats,fallbackActions,actionGroups.map(g=>[g.sourceId,g.choices.map(c=>c.actionId)]),items.map(i=>i.id),effects.map(effectKey)]);
 return {stats,fallbackActions,actionGroups,items,effects,count,signature};
}
