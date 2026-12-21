const cached=new WeakMap();

export function itemStacks(snapshot){
 let result=cached.get(snapshot);
 if(result)return result;
 const byItem=new Map(),byObject=new Map(),order=[];
 for(const item of snapshot.instance?.inventory||[]){
  if(!snapshot.itemDetails?.[item.id]?.stackable){order.push({item,items:[item]});continue;}
  let stack=byObject.get(item.objectId);
  if(!stack){stack={item,items:[],objectId:item.objectId};byObject.set(item.objectId,stack);order.push(stack);}
  if(item.equipped&&!stack.item.equipped)stack.item=item;
  stack.items.push(item);byItem.set(item.id,stack);
 }
 result={byItem,byObject,order};cached.set(snapshot,result);return result;
}

export function stackHotkey(snapshot,choice){
 if(!snapshot||!choice?.sourceId)return choice;
 const objectId=itemStacks(snapshot).byItem.get(choice.sourceId)?.objectId;
 return objectId?{actionId:choice.actionId,objectId}:choice;
}

export function currentStackAction(snapshot,choice){
 if(!choice?.objectId)return choice;
 const ids=new Set(itemStacks(snapshot).byObject.get(choice.objectId)?.items.map(item=>item.id));
 return snapshot.effective?.actionSources?.find(option=>option.actionId===choice.actionId&&ids.has(option.sourceId));
}
