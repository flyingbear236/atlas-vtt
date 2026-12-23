import {AtlasAppearance,defaultSilhouette} from './appearance-engine.js';
import {artworkPadding,artworkSpec} from '../scene/rendering.js';
import {paint} from '../themes/theme.js';

let engine, loading, revision, campaign='', authHeaders;
const keys = new WeakMap();
const portraits = new Map();
// Keep the previous ~24 MiB canvas budget split between DOM thumbnails and map portraits.
const thumbnailLimit = 40;
const mapBytes = 16*1024*1024;
const maxPortraitsPerFrame = 12, portraitBudgetMs = 3;
const mapImages = new Map();
const silhouetteKey = 'atlas-map-silhouette-v1';
export const silhouetteRanges = Object.freeze({
 childScale:{min:50,max:100,step:1},
 teenScale:{min:50,max:100,step:1},
 widthSpread:{min:0,max:10,step:0.5},
 heightSpread:{min:0,max:10,step:0.5},
});

function normalizeSilhouette(value){
 const result={...defaultSilhouette};
 for(const [key,{min,max}] of Object.entries(silhouetteRanges)){
  const number=value?.[key];
  if(Number.isFinite(number))result[key]=Math.max(min,Math.min(max,number));
 }
 return result;
}

function readSilhouette(){
 try{return normalizeSilhouette(JSON.parse(window.localStorage.getItem(silhouetteKey)));}
 catch{return {...defaultSilhouette};}
}

let silhouette = readSilhouette();
let silhouetteRevision = 0;
export function tokenSilhouette(){return {...silhouette};}

export function setTokenSilhouette(value){
 const next=normalizeSilhouette(value);
 if(Object.keys(next).some(key=>next[key]!==silhouette[key])){
  silhouette=next;
  silhouetteRevision++;
 }
 try{window.localStorage.setItem(silhouetteKey,JSON.stringify(next));return true;}
 catch{return false;}
}

let frame = 0;
export const portraitStats = {bytes:0,rendered:0,deferred:0,ms:0};

export function beginPortraitFrame(){
 frame++;
 portraitStats.rendered=portraitStats.deferred=portraitStats.ms=0;
}

export function clearPortraits(){
 portraits.clear();
 mapImages.clear();
 portraitStats.bytes=0;
}

export function loadAppearance(version=revision,session=campaign,headers=authHeaders){
 if(!loading||version!==revision||session!==campaign){
  revision=version;
  campaign=session;
  authHeaders=headers;
  engine=null;
  clearPortraits();
  const url=session?'/api/campaign/appearance?'+new URLSearchParams({session}):'/api/appearance';
  const request=fetch(url,{headers,cache:'no-cache'}).then(response=>{
   if(!response.ok)throw Error('Не удалось загрузить каталог внешности');
   return response.json();
  }).then(packs=>{
   if(loading===request)engine=AtlasAppearance.createEngine(packs);
  }).catch(error=>{
   if(loading===request)loading=null;
   throw error;
  });
  loading=request;
 }
 return loading;
}

// DOM thumbnail loaders use string keys. Keep generated keys local to the
// renderer, so they never become asset URLs or saved media identifiers.
export function avatarKey(asset,record,color){
 if(asset && typeof asset==='string')return asset;
 const data = record || asset;
 if(!data || data.format!=='atlas-appearance-record')return '';
 let entry=keys.get(data);
 if(!entry){
  entry={key:JSON.stringify(data)};
  keys.set(data,entry);
 }
 if(!color)return entry.key;
 // Bound the variant cache even if linked tokens use different colors.
 if(entry.color!==color){
  entry.color=color;
  entry.sprite=color+':'+entry.key;
 }
 return entry.sprite;
}

// Read the materialized choices directly, even while the catalog is loading.
export function tokenAvatarDetails(token){
 const record=token?.appearance;
 if(token?.asset||record?.format!==AtlasAppearance.AVATAR_FORMAT||!record.tags)return null;
 const {species,gender,variation,era,profession,age='adult'}=record.tags;
 const catalog=engine?.catalog,sp=catalog?.species?.[species];
 const ageLabel=catalog?.ages?.[age]?.label;
 const ages={child:'Ребёнок',teen:'Подросток',adult:'Взрослый',elder:'Пожилой'};
 return [
  ['Возраст',ageLabel&&ageLabel!=='Adult'?ageLabel:ages[age]||age],
  ['Вид',sp?.label||species],
  ['Пол',catalog?.genders?.[gender]?.label||gender],
  ['Вариация',sp?.variations?.find(v=>v.id===variation)?.label||variation],
  ['Эпоха',catalog?.eras?.[era]?.label||era],
  ['Профессия',catalog?.professions?.[profession]?.label||profession],
  ['Наряд',record.outfit?catalog?.outfits?.[record.outfit]?.label||record.outfit:'Без одежды'],
 ].filter(([,value])=>value);
}

function renderPortrait(record,size,proportions){
 const canvas = document.createElement('canvas');
 const result = engine.render(canvas,record,undefined,size,proportions);
 if(result.diagnostic)console.warn('ATLAS · '+result.diagnostic);
 return canvas;
}

function portrait(key){
 let entry = portraits.get(key);
 if(entry){
  portraits.delete(key);
 }else{
  entry = {canvas:renderPortrait(JSON.parse(key),220)};
  if(portraits.size>=thumbnailLimit)portraits.delete(portraits.keys().next().value);
 }
 portraits.set(key,entry);
 return entry;
}

export async function generatedAvatar(key,signal){
 const request=loadAppearance();
 await request;
 signal?.throwIfAborted();
 if(loading!==request)throw new DOMException('Каталог внешности изменился','AbortError');
 const entry = portrait(key);
 entry.blob ??= new Promise((resolve,reject)=>{
  entry.canvas.toBlob(blob=>blob ? resolve(blob) : reject(Error('Не удалось отрисовать аватар')));
 });
 return entry.blob;
}

// Retain the finished sprite, including the frame, across zoom levels.
// 512 portraits at 64 px fit with room for other floors and the foreground.
export function tokenPortrait(token,diameter,visible=1){
 const record=token.appearance;
 if(!engine || !record)return null;
 const key=avatarKey('',record,token.color);
 if(!key)return null;
 const available=Math.sqrt(mapBytes/(4*visible))-2*artworkPadding;
 const cap=available>=220?220:available>=128?128:available>=64?64:available>=32?32:16;
 const size=Math.min(cap,diameter>128?220:diameter>64?128:64);
 const old=mapImages.get(key);
 if(old){
  if(old.frame===frame)return old;
  mapImages.delete(key);
  old.frame=frame;
  mapImages.set(key,old);
  if(old.d>=size&&old.d<=cap&&old.theme===paint&&old.silhouetteRevision===silhouetteRevision)return old;
 }
 // Never queue records across frames. Retry only still-visible portraits,
 // keeping the previous resolution (or the token initial) in the meantime.
 if(portraitStats.ms>=portraitBudgetMs||portraitStats.rendered>=maxPortraitsPerFrame){
  portraitStats.deferred++;
  return old;
 }
 const edge=size+2*artworkPadding,bytes=edge*edge*4;
 const extra=bytes-(old?.bytes||0);
 while(portraitStats.bytes+extra>mapBytes){
  const first=mapImages.values().next().value;
  if(first.frame===frame)return old;
  mapImages.delete(first.key);
  first.canvas.width=first.canvas.height=0;
  portraitStats.bytes-=first.bytes;
 }
 const start=performance.now();
 const spec=artworkSpec(token,renderPortrait(record,size,silhouette),diameter,size);
 const canvas=new OffscreenCanvas(edge,edge);
 spec.paint(canvas.getContext('2d'));
 portraitStats.ms+=performance.now()-start;
 portraitStats.rendered++;
 const image={key,d:size,w:edge,h:edge,pad:artworkPadding,frame,bytes,canvas,theme:paint,silhouetteRevision};
 portraitStats.bytes+=extra;
 mapImages.set(key,image);
 return image;
}
