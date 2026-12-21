import {libraryBasename,libraryParent} from './library-explorer.js';

// A virtual mount keeps campaign artwork and rule package paths independent.
// Never shadow an existing TOML path or send a campaign path to the ZIP editor.
export function mountCampaignMedia(library,media){
 const paths=new Set([...library.directories,...library.files.map(f=>f.path)].map(p=>p.toLowerCase()));
 let root='media';
 if(paths.has(root)){
  const parent=library.directories.includes('media')?'media/':'';
  root=parent+'Медиатека';
  for(let n=2;paths.has(root.toLowerCase());n++)root=parent+'Медиатека '+n;
 }
 const prefix=root+'/';
 return {...library,mediaRoot:root,mediaRevision:media.revision,
  directories:[...library.directories,root,...media.directories.map(d=>prefix+d)],
  files:[...library.files,...media.files.map(f=>({...f,path:prefix+f.path,assetId:'media:'+f.path}))]};
}
const within=(root,path='')=>!!root&&(path===root||path.startsWith(root+'/'));

export function mediaCommand(tree,{path,target,operation}){
 const root=tree.mediaRoot;
 if(!within(root,path)&&!within(root,target))return null;
 if(!within(root,path)||target&&!within(root,target))throw Error('Перемещение между рулсетом и медиатекой недоступно');
 if(path===root)throw Error('Корневую папку медиатеки изменить нельзя');
 const source=path.slice(root.length+1),dest=target?.slice(root.length+1);
 const cmd={revision:tree.mediaRevision};
 switch(operation){
  case 'createDirectory':return {...cmd,type:'folderCreate',target:source};
  case 'renameDirectory':case 'moveDirectory':return {...cmd,type:'folderMove',path:source,target:dest};
  case 'deleteDirectory':
   if(tree.directories.some(d=>d.startsWith(path+'/'))||tree.files.some(f=>f.path.startsWith(path+'/')))throw Error('Перед удалением освободите папку');
   return {...cmd,type:'folderDelete',path:source};
  case 'deleteFile':return {...cmd,type:'delete',paths:[source]};
  case 'renameFile':return {...cmd,type:'rename',path:source,target:dest};
  case 'moveFile':
   if(libraryBasename(dest)!==libraryBasename(source))throw Error('При перемещении сохраните имя файла');
   return {...cmd,type:'move',paths:[source],target:libraryParent(dest)};
  default:throw Error('Операция недоступна для медиатеки');
 }
}

export function campaignExplorer(api,request,scene,upload){
 const image=(path,variant,signal)=>request('/image?'+new URLSearchParams({path,variant}),undefined,signal,true);
 return {...api,
  async list(){const [library,media]=await Promise.all([api.list(),request('')]);return mountCampaignMedia(library,media);},
  async operate(command,tree){
   const media=mediaCommand(tree,command);
   if(!media)return api.operate(command);
   return request('/operation',{...media,sceneId:scene()});
  },
  thumbnail:(id,signal)=>id.startsWith('media:')?image(id.slice(6),'thumb',signal):api.thumbnail(id,signal),
  async download(path,tree){
   if(!within(tree.mediaRoot,path))return api.download(path);
   const blob=await image(path.slice(tree.mediaRoot.length+1),'original');
   const a=document.createElement('a');a.href=URL.createObjectURL(blob);a.download=libraryBasename(path);
   a.click();setTimeout(()=>URL.revokeObjectURL(a.href),1000);
  },
  async uploadMedia(tree,path,files){
   if(!within(tree?.mediaRoot,path))return false;
   if(files.some(f=>!f.type.startsWith('image/')))throw Error('В медиатеке можно загружать только изображения');
   const result=await upload(files,path.slice(tree.mediaRoot.length+1));
   if(result.skipped)throw Error(result.issues?.[0]?.message||'Часть изображений пропущена');
   return true;
  }
 };
}
