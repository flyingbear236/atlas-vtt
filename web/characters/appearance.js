import {AtlasAppearance} from './appearance-engine.js';

let engine, loading, revision;
const keys = new WeakMap();
const tokenImages = new WeakMap();
const portraits = new Map();
// 128 reference-size canvases occupy about 24 MiB, plus optional encoded thumbnails.
const limit = 128;

export function loadAppearance(version=revision){
 if(!loading || version!==revision){
  revision=version;
  engine=null;
  portraits.clear();
  loading = fetch('/api/appearance',{cache:'no-cache'}).then(response=>{
   if(!response.ok)throw Error('Не удалось загрузить каталог внешности');
   return response.json();
  }).then(packs=>{
   if(version===revision)engine = AtlasAppearance.createEngine(packs);
  }).catch(error=>{
   if(version===revision)loading = null;
   throw error;
  });
 }
 return loading;
}

// DOM thumbnail loaders use string keys. Keep generated keys local to the
// renderer, so they never become asset URLs or saved media identifiers.
export function avatarKey(asset,record){
 if(asset && typeof asset==='string')return asset;
 const data = record || asset;
 if(!data || data.format!=='atlas-appearance-record')return '';
 let key = keys.get(data);
 if(!key){
  key = JSON.stringify(data);
  keys.set(data,key);
 }
 return key;
}

function portrait(key,record){
 let entry = portraits.get(key);
 if(entry){
  portraits.delete(key);
 }else{
  const canvas = document.createElement('canvas');
  const result = engine.render(canvas,record || JSON.parse(key));
  if(result.diagnostic)console.warn('ATLAS · '+result.diagnostic);
  entry = {canvas};
  if(portraits.size>=limit)portraits.delete(portraits.keys().next().value);
 }
 portraits.set(key,entry);
 return entry;
}

export async function generatedAvatar(key,signal){
 await loadAppearance();
 signal?.throwIfAborted();
 const entry = portrait(key);
 entry.blob ??= new Promise((resolve,reject)=>{
  entry.canvas.toBlob(blob=>blob ? resolve(blob) : reject(Error('Не удалось отрисовать аватар')));
 });
 return entry.blob;
}

// Defer rasterization until the token artwork cache actually needs painting.
export function tokenPortrait(record){
 if(!engine || !record)return null;
 let image = tokenImages.get(record);
 if(!image){
  const key = avatarKey('',record);
  image = {key,width:220,height:220,draw:()=>portrait(key,record).canvas};
  tokenImages.set(record,image);
 }
 return image;
}
