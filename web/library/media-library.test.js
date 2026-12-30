import {test} from 'node:test';
import assert from 'node:assert/strict';
import {CampaignMediaLibrary,mediaFilter,mediaSelection,mediaGridWindow,mediaShortcut,mediaPasteFolder,readMediaFolders} from './media-library.js';
const files=[{path:'Props/Barrels/prop_0042.png',assetId:'a',addedAt:2,size:45},{path:'Props/Barrels/prop_0007.png',assetId:'b',addedAt:3,size:10},{path:'Nature/Oak.png',assetId:'c',addedAt:1,size:100},{path:'Tavern/prop_0042.png',assetId:'a',addedAt:4,size:45}];
test('parent and filename search, multiword and local scope',()=>{
 assert.deepEqual(mediaFilter(files,{folder:'@all',query:'BARRELS 0042'}).map(x=>x.assetId),['a']);
 assert.equal(mediaFilter(files,{folder:'Nature',query:'barrels'}).length,0);
 assert.equal(mediaFilter(files,{folder:'Props'}).length,2);
 assert.equal(mediaFilter(files,{folder:'@fav',favorites:['a'],query:'oak'}).length,0);
 assert.equal(mediaFilter(files,{folder:''}).length,0);
 assert.equal(mediaFilter(files,{folder:'@fav',favorites:['a']}).length,2);
 assert.deepEqual(mediaFilter(files,{folder:'Props',query:'barrels 0042'}).map(x=>x.assetId),['a']);
 assert.equal(mediaFilter(files,{sort:'new'})[0].path,'Tavern/prop_0042.png');
 assert.equal(mediaFilter(files,{sort:'size'})[0].assetId,'c');
});
test('Ctrl and Shift selection uses sorted visible paths, not DOM window',()=>{
 const paths=files.map(f=>f.path);let s=mediaSelection(new Set(),paths,paths[0],'');
 s=mediaSelection(s.selection,paths,paths[2],s.anchor,{shiftKey:true});assert.deepEqual([...s.selection],paths.slice(0,3));
 s=mediaSelection(s.selection,paths,paths[1],s.anchor,{ctrlKey:true});assert.deepEqual([...s.selection],[paths[0],paths[2]]);
 s=mediaSelection(s.selection,paths,paths[3],s.anchor,{metaKey:true});assert.equal(s.selection.size,3);
});
test('10,000 links keep DOM window bounded and reach last row',()=>{
 for(const tile of [88,120,190]){
  const a=mediaGridWindow(10000,960,700,0,tile);assert.ok(a.end<150);
  const z=mediaGridWindow(10000,960,700,a.total-700,tile);assert.equal(z.end,10000);assert.ok(z.end-z.start<150);
 }
});

test('keyboard shortcuts use physical keys with Cyrillic layouts and preserve Alt/Shift combinations',()=>{
 assert.equal(mediaShortcut({key:'с',code:'KeyC',ctrlKey:true}),'c');
 assert.equal(mediaShortcut({key:'м',code:'KeyV',ctrlKey:true}),'v');
 assert.equal(mediaShortcut({key:'ф',code:'KeyA',metaKey:true}),'a');
 assert.equal(mediaShortcut({key:'v',ctrlKey:true}),'v');
 assert.equal(mediaShortcut({key:'v',code:'KeyV',ctrlKey:true,altKey:true}),'');
 assert.equal(mediaShortcut({key:'c',code:'KeyC'}),'');
});
test('paste into all images uses root; smart lists are not folder targets',()=>{
 assert.equal(mediaPasteFolder('@all'),'');
 assert.equal(mediaPasteFolder(''),'');
 assert.equal(mediaPasteFolder('Props/Barrels'),'Props/Barrels');
 assert.equal(mediaPasteFolder('@fav'),null);
});

test('a dropped folder uploads all directory batches with their relative paths',async ()=>{
 const outer=new File(['a'],'map.png'),inner=new File(['b'],'map.png');
 const entry=file=>({isFile:true,name:file.name,file:ok=>ok(file)});
 const folder=(name,batches)=>({isDirectory:true,name,createReader(){
  let i=0;
  return {readEntries:ok=>ok(batches[i++]||[])};
 }});
 const root=folder('Карты',[[entry(outer)],[folder('Подземелье',[[entry(inner)]])]]);
 const signal=new AbortController().signal;
 const paths=await readMediaFolders([root],signal);
 assert.deepEqual([...paths.values()],['Карты/map.png','Карты/Подземелье/map.png']);
 const library={request(url,form,requestSignal){
  assert.equal(new URLSearchParams(url.split('?')[1]).get('folder'),'Сцены');
  assert.equal(requestSignal,signal);
  assert.deepEqual([...form.keys()],['file:Карты/map.png','file:Карты/Подземелье/map.png']);
 }};
 await CampaignMediaLibrary.prototype.importRaw.call(library,paths.keys(),'Сцены',signal,paths);
});

test('the media drop targets distinguish files from folders',async ()=>{
 const file=new File(['a'],'tile.png');
 const directory={isDirectory:true,name:'Токены',createReader(){
  let used=false;
  return {readEntries:ok=>{ok(used?[]:[{isFile:true,name:file.name,file:done=>done(file)}]);used=true;}};
 }};
 const fileDrop={files:[file],items:[{kind:'file',webkitGetAsEntry:()=>({isFile:true})}]};
 const folderDrop={files:[],items:[{kind:'file',webkitGetAsEntry:()=>directory}]};
 const signals=new AbortController();
 const results=[];
 const library={
  folder:'@all',status:{},
  importFiles:(files,dest)=>results.push(['files',files,dest]),
  report:()=>results.push(['invalid']),
  run:work=>work(signals.signal,1),
  uploadFiles:(files,dest,signal,g,paths)=>results.push(['folder',[...files],dest,paths.get(file)])
 };
 const drop=CampaignMediaLibrary.prototype.dropUpload.bind(library);
 drop(folderDrop,false);
 drop(fileDrop,true);
 drop(fileDrop,false);
 await drop(folderDrop,true);
 assert.deepEqual(results,[['invalid'],['invalid'],['files',[file],''],['folder',[file],'','Токены/tile.png']]);
});

test('small and list views reach the last row without creating every card',()=>{
 for(const mode of ['small','list']){
  const first=mediaGridWindow(10000,296,700,0,68,mode);
  const last=mediaGridWindow(10000,296,700,first.total-700,68,mode);
  assert.equal(first.cols,mode==='list'?1:4);
  assert.equal(last.end,10000);
  assert.ok(last.end-last.start<60);
 }
 assert.equal(mediaShortcut({key:'ч',code:'KeyX',ctrlKey:true}),'x');
 assert.equal(mediaShortcut({key:'в',code:'KeyD',ctrlKey:true}),'d');
});
