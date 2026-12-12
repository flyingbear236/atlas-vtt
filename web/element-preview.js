// Authoritative elements are never mutated by a gesture. A pending reliable
// command retains the final preview until the ordered receipt arrives.
export function elementPreviewTransforms(sceneId,queue=[],drag){
 const result=new Map();for(const cmd of queue||[])if(cmd.sceneId===sceneId&&cmd.type==='elementTransform'&&cmd.element?.transform)result.set(cmd.element.id,cmd.element.transform);
 if(drag?.type==='element'&&drag.moved)result.set(drag.id,drag.transform);
 if(drag?.type==='assetGroup')for(const e of drag.transforms||[])result.set(e.id,e.transform);
 return result;
}
export function previewElement(element,transforms){const transform=transforms?.get(element?.id);return transform?{...element,transform}:element;}
