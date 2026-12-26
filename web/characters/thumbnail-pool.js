// One URL and at most one download per visible asset, including a grid of
// identical skeletons. Off-screen assets are aborted/released immediately.
export class ThumbnailPool {
 constructor(load){this.load=load;this.assets=new Map();this.active=0;this.closed=false;}
 sync(images){
  for(const [id,asset] of this.assets)if(!images.has(id)){asset.controller?.abort();if(asset.url)URL.revokeObjectURL(asset.url);this.assets.delete(id);}
  for(const [id,nodes] of images){let asset=this.assets.get(id);if(!asset){asset={nodes};this.assets.set(id,asset);}else asset.nodes=nodes;if(asset.url)for(const img of nodes)if(img.src!==asset.url)img.src=asset.url;}
  this.pump();
 }
 pump(){if(this.closed)return;for(const [id,asset] of this.assets){if(this.active>=4)return;if(asset.controller||asset.url||asset.failed)continue;const controller=new AbortController();asset.controller=controller;this.active++;
  Promise.resolve().then(()=>this.load(id,controller.signal)).then(blob=>{if(this.closed||controller.signal.aborted||this.assets.get(id)!==asset)return;asset.url=URL.createObjectURL(blob);for(const img of asset.nodes)img.src=asset.url;}).catch(()=>{asset.failed=true;}).finally(()=>{this.active--;asset.controller=null;this.pump();});}}
 retainLoaded(){
  const ready=new Map();
  for(const [id,asset] of this.assets)if(asset.url)ready.set(id,[]);
  this.sync(ready);
 }
 destroy(){this.closed=true;this.sync(new Map());}
}
