import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {AtlasAppearance} from './appearance-engine.js';
import {beginPortraitFrame,clearPortraits,loadAppearance,portraitStats,setTokenSilhouette,tokenAvatarDetails,tokenPortrait,tokenSilhouette} from './appearance.js';

function canvas(){
 const commands=[];
 const context={createRadialGradient(...args){
  assert(args.every(Number.isFinite));
  return {addColorStop(offset,color){assert(Number.isFinite(offset));assert.match(color,/^#/);}};
 }};
 for(const name of ['save','restore','scale','translate','drawImage','beginPath','closePath','moveTo','lineTo',
  'fill','stroke','ellipse','fillRect','rect','clip','quadraticCurveTo','fillText']){
  context[name]=(...args)=>{
   assert(args.every(v=>typeof v!=='number'||Number.isFinite(v)),name);
   if(name==='ellipse')assert(args[2]>=0&&args[3]>=0,'negative ellipse radius');
   commands.push([name,...args.map(v=>typeof v==='object'?'image':v),context.fillStyle]);
  };
 }
 return {commands,getContext:()=>context};
}

function paint(engine,record){
 const image=canvas();
 const result=engine.render(image,record);
 return {result,commands:image.commands};
}

const core=JSON.parse(readFileSync(new URL('../../internal/appearance/atlas-appearance-core-v3.json',import.meta.url)));
const human=core.data.species.find(s=>s.id==='human');
const profile=human.profiles.adult;
const anatomy=core.geometry.anatomies[profile.anatomy];
const rig=core.data.rigProfiles[profile.rig];
const shape=human.variations[0];
const skin=Object.fromEntries(Object.entries(shape).filter(([key])=>key!=='id'&&key!=='label'));
const bow={id:'test.original:bow',hash:'bow-visual',slot:'headwear',layer:'headwear',attachment:'head',order:0,
 geometry:'test:bow',fitting:{seat:78,top:50,cut:72}};
const ear={id:'test.original:earring',hash:'ear-visual',slot:'earwear',layer:'front',attachment:'ears',order:0,geometry:'test:ear'};
const outfit={id:'test.original:coat',label:'Coat',hash:'coat-visual',clothes:'test:coat',species:['human'],
 tags:{species:['human'],era:['modern'],profession:['guard']}};
const catalog={
 format:'atlas-appearance-render-catalog',schemaVersion:1,reference:core.reference,
 backgroundDesign:{...core.backgroundDesign,grain:{...core.backgroundDesign.grain,count:2}},
 packages:[{id:'atlas.core',version:core.version},{id:'test.original',version:'1.0.0'}],
 species:{human},anatomies:{[profile.anatomy]:anatomy},rigs:{[profile.rig]:rig},
 bodyParts:{'profile/human/adult':'body',['face/'+profile.anatomy+'/female']:'face',['trait/'+profile.anatomy+'/hair/short']:'hair'},genders:{female:{id:'female'}},
 outfits:{[outfit.id]:outfit},accessories:{[bow.id]:bow,[ear.id]:ear},
 templates:{...core.geometry.templates,'test:bow':[['rect',97,50,26,10,'$cloth.trim']],
  'test:ear':[['ellipse',0,3,3,2,'#ff9944']],'test:coat':[['rect',60,174,100,46,'$cloth.main']]},
};
const record={
 format:'atlas-appearance-record',schemaVersion:4,seed:'sample',outfit:outfit.id,outfitHash:outfit.hash,
 bodyHash:'body.face.hair.colors',packages:catalog.packages,
 tags:{age:'adult',species:'human',gender:'female',variation:shape.id,era:'modern',profession:'guard'},
 choices:{
  skin,hair:{id:'atlas.core:brown',color:'#553322'},traits:{hair:'short'},
  background:{id:'atlas.core:moss',color:'#667744',shade:'#223322'},
  palette:{id:'test.original:cloth/red',colors:{main:'#660022',shade:'#330011',trim:'#ffeecc'}},
  accessories:{headwear:{id:bow.id,hash:bow.hash},earwear:{id:ear.id,hash:ear.hash}},
 },
};

test('import accepts v2 clothing for server conversion but rejects obsolete Core and records',()=>{
 const wardrobe={format:'atlas-appearance-pack',id:'test.wardrobe',version:'1.0.0',label:'Guard',
  schemaVersion:2,data:{outfits:[{id:'coat',tags:{era:['medieval']}}]}};
 assert.equal(AtlasAppearance.validateRaw(wardrobe),wardrobe);
 assert.throws(()=>AtlasAppearance.validateRaw({...wardrobe,schemaVersion:1}));
 assert.throws(()=>AtlasAppearance.validateRaw({...wardrobe,data:{species:[]}}));
 assert.throws(()=>AtlasAppearance.validateRaw({...core,schemaVersion:2}));
 const engine=AtlasAppearance.createEngine(catalog,canvas);
 assert.throws(()=>engine.loadRecord({...record,schemaVersion:3}));
});

test('seed and age vary the dressed silhouette around the bottom center independently of portrait size',()=>{
 const parts={};
 const engine=AtlasAppearance.createEngine({...catalog,bodyParts:parts,rigs:core.data.rigProfiles,
  anatomies:core.geometry.anatomies},canvas);
 const proportions=new Set();
 for(const [age,scale] of Object.entries({child:0.76,teen:0.88,adult:1,elder:1})){
  parts['profile/human/'+age]='body';
  parts['face/'+human.profiles[age].anatomy+'/female']='face';
  const r={...record,tags:{...record.tags,age},choices:{...record.choices,traits:{}},bodyHash:'body.face.colors'};
  let shape;
  for(const size of [64,300]){
   const target=canvas(),result=engine.render(target,r,undefined,size);
   assert.equal(result.diagnostic,undefined);
   const ops=target.commands.map(cmd=>cmd.slice(0,-1));
   const prefix=[['save'],['scale',size/220,size/220],['drawImage','image',0,0,220,220]];
   const [,sx,sy]=ops[prefix.length+1];
   assert.ok(sx>=scale*0.96&&sx<=scale*1.04);
   assert.ok(sy>=scale*0.975&&sy<=scale*1.025);
   shape??=[sx,sy];
   assert.deepEqual([sx,sy],shape);
   prefix.push(['translate',110*(1-sx),220*(1-sy)],['scale',sx,sy]);
   assert.deepEqual(ops.slice(0,prefix.length),prefix);
   assert.ok(ops.slice(prefix.length).every(([op])=>op!=='translate'&&op!=='scale'));
   assert.ok(ops.some(([op])=>op==='clip'));
   assert.equal(result.accessories.length,2);
   assert.equal(target.width,size);
   assert.equal(target.height,size);
  }
  proportions.add(shape.map(v=>(v/scale).toFixed(6)).join(','));
  const other=paint(engine,{...r,seed:'other'}).commands[4];
  assert.notEqual(other[1],shape[0]);
  assert.notEqual(other[2],shape[1]);
  const neutral=canvas();
  const disabled={childScale:100,teenScale:100,widthSpread:0,heightSpread:0};
  assert.equal(engine.render(neutral,r,undefined,220,disabled).diagnostic,undefined);
  assert.ok(neutral.commands.slice(3).every(([op])=>op!=='translate'&&op!=='scale'));
  const adjusted=canvas();
  const custom={...disabled,childScale:67,teenScale:82,widthSpread:5};
  assert.equal(engine.render(adjusted,r,undefined,220,custom).diagnostic,undefined);
  const [,sx,sy]=adjusted.commands[4];
  assert.equal(sy,age==='child'?0.67:age==='teen'?0.82:1);
  assert.ok(sx>=sy*0.95&&sx<=sy*1.05);
 }
 assert.equal(proportions.size,4);
});

test('Core v3 renders every species, age and gender with and without clothing',()=>{
 assert.equal(AtlasAppearance.validateRaw(core).version,'3.0.0');
 assert.equal(core.data.species.length,20);
 assert.ok(!core.data.outfits?.length);
 const species=Object.fromEntries(core.data.species.map(sp=>[sp.id,sp]));
 const anatomies=structuredClone(core.geometry.anatomies);
 const parts={};
 const coat={...outfit,species:Object.keys(species),tags:{}};
 const engine=AtlasAppearance.createEngine({...catalog,species,anatomies,rigs:core.data.rigProfiles,
  bodyParts:parts,outfits:{[coat.id]:coat}},canvas);
 for(const sp of core.data.species)for(const {id:age} of core.data.ages)for(const gender of ['male','female']){
  const {anatomy:id,hairPool}=sp.profiles[age],an=anatomies[id];
  an.variableOrder=Object.keys(an.variables||{});
  const tags={species:sp.id,age,gender,variation:sp.variations[0].id};
  const choices={...record.choices,traits:{},accessories:{},skin:sp.variations[0]};
  if(!hairPool)delete choices.hair;
  const keys=['profile/'+sp.id+'/'+age,'face/'+id+'/'+gender];
  for(const g of an.traitGroups){
   if(g.tags?.gender&&!g.tags.gender.includes(gender))continue;
   const item=g.items[0];
   choices.traits[g.id]=item.id;
   keys.push('trait/'+id+'/'+g.id+'/'+item.id);
  }
  for(const key of keys)parts[key]='part';
  const bodyHash=[...keys.map(k=>parts[k]),'colors'].join('.');
  const dressed={...record,tags,bodyHash,choices};
  const bare={...dressed,choices:{...choices,palette:undefined}};
  delete bare.outfit;
  delete bare.outfitHash;
  let silhouette;
  for(const r of [bare,dressed]){
   const {result,commands}=paint(engine,r);
   assert.equal(result.diagnostic,undefined,id+' '+gender+' '+result.diagnostic);
   const transform=commands.slice(3,5);
   silhouette??=transform;
   assert.deepEqual(transform,silhouette);
   assert.ok(commands.some(([op])=>op==='fill'));
   assert.equal(commands.some(([op,...args])=>op==='fillRect'&&args.at(-1)==='#660022'),r===dressed);
  }
 }
});

test('renderer uses the stored colors, attaches earrings at both anchors and clips hair',()=>{
 const engine=AtlasAppearance.createEngine(catalog,canvas);
 const {result,commands}=paint(engine,record);
 assert.equal(result.diagnostic,undefined);
 assert.ok(commands.some(([op,...args])=>op==='fillRect'&&args.at(-1)==='#660022'));
 assert.ok(commands.some(([op])=>op==='clip'));
 const earrings=commands.filter(([op,...args])=>op==='ellipse'&&args.at(-1)==='#ff9944');
 assert.deepEqual(earrings.map(([,x,y])=>[x,y]),rig.ears.map(([x,y])=>[x,y+3]));
 assert.deepEqual(engine.options({species:'human',era:'modern',profession:'guard',gender:'female'}),[outfit]);
});

test('Alt describes only generated portraits using saved choices and cached labels',async t=>{
 const saved=globalThis.fetch;
 t.after(()=>{globalThis.fetch=saved;});
 let requests=0;
 globalThis.fetch=async()=>{
  requests++;
  return {ok:true,json:async()=>({...catalog,ages:{adult:{label:'Adult'},child:{label:'Ребёнок'}},
   genders:{female:{label:'Женский'}},eras:{modern:{label:'Современность'}},professions:{guard:{label:'Страж'}}})};
 };
 await loadAppearance('details');
 assert.equal(tokenAvatarDetails({asset:'uploaded',appearance:record}),null);
 assert.equal(tokenAvatarDetails({}),null);
 assert.deepEqual(tokenAvatarDetails({appearance:record}),[
  ['Возраст','Взрослый'],['Вид',human.label],['Пол','Женский'],['Вариация',shape.label],
  ['Эпоха','Современность'],['Профессия','Страж'],['Наряд',outfit.label],
 ]);
 const child={...record,schemaVersion:4,outfit:undefined,tags:{age:'child',species:'human',gender:'female',variation:shape.id}};
 const rows=tokenAvatarDetails({appearance:child});
 assert.deepEqual(rows[0],['Возраст','Ребёнок']);
 assert.deepEqual(rows.at(-1),['Наряд','Без одежды']);
 assert.equal(rows.length,5);
 assert.equal(requests,1);
});

test('crowd portraits warm incrementally and survive zoom and fresh copies of the same records',async t=>{
 const saved={fetch:globalThis.fetch,document:globalThis.document,OffscreenCanvas:globalThis.OffscreenCanvas,window:globalThis.window};
 const initialSilhouette=tokenSilhouette();
 t.after(()=>{
  setTokenSilhouette(initialSilhouette);
  clearPortraits();
  for(const [key,value] of Object.entries(saved)){
   if(value===undefined)delete globalThis[key];
   else globalThis[key]=value;
  }
 });
 globalThis.fetch=async()=>({ok:true,json:async()=>catalog});
 globalThis.document={createElement:canvas};
 const storage=new Map();
 globalThis.window={localStorage:{setItem:(key,value)=>storage.set(key,value)}};
 globalThis.OffscreenCanvas=class {
  getContext(){return {...canvas().getContext(),arc(){}};}
 };
 await loadAppearance('crowd');
 const tokens=Array.from({length:466},(_,i)=>({appearance:{...record,seed:'npc-'+i}}));
 let created=0;
 for(let i=0;i<tokens.length;i++){
  beginPortraitFrame();
  for(const token of tokens)tokenPortrait(token,12,tokens.length);
  assert.ok(portraitStats.rendered<=12);
  created+=portraitStats.rendered;
  if(!portraitStats.deferred)break;
 }
 assert.equal(created,tokens.length);
 assert.ok(portraitStats.bytes<=16*1024*1024);
 for(const diameter of [20,40,6,12]){
  beginPortraitFrame();
  for(const token of tokens)assert.ok(tokenPortrait({appearance:{...token.appearance}},diameter,tokens.length)?.canvas);
  assert.equal(portraitStats.rendered,0);
  assert.equal(portraitStats.deferred,0);
 }
 beginPortraitFrame();
 assert.equal(tokenPortrait(tokens[0],200).d,220);
 const original=tokenPortrait(tokens[0],200);
 const neutral={childScale:100,teenScale:100,widthSpread:0,heightSpread:0};
 assert.equal(setTokenSilhouette(neutral),true);
 assert.deepEqual(JSON.parse(storage.values().next().value),neutral);
 beginPortraitFrame();
 const updated=tokenPortrait(tokens[0],200);
 assert.notEqual(updated.canvas,original.canvas);
 assert.ok(updated.silhouetteRevision>original.silhouetteRevision);
 assert.equal(tokenPortrait(tokens[0],200),updated);
 assert.equal(portraitStats.rendered,1);
 await loadAppearance('changed');
 assert.equal(portraitStats.bytes,0);
});

test('missing wardrobe uses compatible visuals or keeps the body without orphan gear',()=>{
 const engine=AtlasAppearance.createEngine(catalog,canvas);
 const before=paint(engine,record);
 const duplicate={...outfit,id:'test.copy:coat'};
 const replacement={...bow,id:'test.copy:bow'};
 const next={...catalog,packages:[catalog.packages[0]],outfits:{[duplicate.id]:duplicate},
  accessories:{[replacement.id]:replacement,[ear.id]:ear}};
 const copy=paint(AtlasAppearance.createEngine(next,canvas),record);
 assert.equal(copy.result.outfit.id,duplicate.id);
 assert.deepEqual(copy.commands,before.commands);

 const outside={...duplicate,tags:{profession:['ruler']}};
 const missing=paint(AtlasAppearance.createEngine({...next,outfits:{[outside.id]:outside}},canvas),record);
 assert.equal(missing.result.diagnostic,undefined);
 assert.equal(missing.result.outfit,undefined);
 assert.deepEqual(missing.result.accessories,[]);
 assert.ok(missing.commands.some(([op])=>op==='fill'));
 assert.ok(!missing.commands.some(([op])=>op==='fillText'||op==='clip'));
 const bare={...record,choices:{...record.choices,accessories:{},palette:undefined},tags:{...record.tags}};
 delete bare.outfit;
 delete bare.outfitHash;
 delete bare.tags.era;
 delete bare.tags.profession;
 assert.deepEqual(paint(engine,bare).commands,missing.commands);
 assert.ok(paint(engine,{...bare,noOutfit:true}).result.outfit===undefined);
 assert.equal(record.outfit,outfit.id);
});

if(process.argv.includes('--biology')){
 test('age profiles, stored traits and fitted equipment from server records',()=>{
  const {compiled,records}=JSON.parse(readFileSync(0,'utf8'));
  const engine=AtlasAppearance.createEngine(compiled,canvas);
  const fitted=new Set();
  for(const record of records){
   const {result,commands}=paint(engine,record);
   assert.equal(result.diagnostic,undefined,JSON.stringify(record.tags)+' '+record.outfit+' '+result.diagnostic);
   assert.equal(result.outfit?.id,record.outfit);
   assert.equal(result.traits.length,Object.keys(record.choices.traits).length);
   assert.equal(result.rig,compiled.rigs[result.sp.profiles[record.tags.age].rig]);
   if(result.an.faceBase){
    for(const [x,y] of result.rig.shoulders){
     assert.ok(commands.some(([op,u,v])=>op==='lineTo'&&Math.abs(u-x)<1e-6&&Math.abs(v-y)<1e-6),'shoulder anchor');
    }
   }
   // Probe the reference coordinates through real outfit/slot selections.
   for(const {asset} of result.accessories){
    const {rig}=result, key=result.profile.rig+'/'+asset.attachment;
    if(fitted.has(key)||!['child','teen'].includes(record.tags.age))continue;
    const probe={
     head:[[58,48],[rig.temples[0][0],rig.crown[1]]],
     torso:[[110,190],[110,rig.collar[1]]],
     eyes:[[85,106],rig.eyes[0]],
     face:[[58,161],[rig.temples[0][0],rig.chin[1]]],
    }[asset.attachment];
    if(!probe)continue;
    const [point,target]=probe, id=asset.geometry||asset.eyeGeometry[rig.eyes.length];
    const saved=compiled.templates[id];
    compiled.templates[id]=[['rect',...point,1,1,'#17ab53']];
    const check=paint(engine,record);
    compiled.templates[id]=saved;
    assert.ok(check.commands.some(([op,x,y,...args])=>op==='fillRect'&&args.at(-1)==='#17ab53'&&
     Math.abs(x-target[0])<1e-6&&Math.abs(y-target[1])<1e-6),key);
    fitted.add(key);
   }
   if(record.outfit==='test.gear:coat'){
    const mask=commands.findLastIndex(cmd=>cmd.at(-1)==='#123456');
    const hat=commands.findLastIndex(cmd=>cmd.at(-1)==='#654321');
    assert.ok(mask>hat&&hat>=0);
    if(record.choices.traits.ear_tips){
     assert.ok(commands.slice(hat,mask).some(cmd=>cmd[0]==='clip'));
     assert.ok(commands.slice(hat,mask).some(cmd=>cmd[0]==='fill'));
    }
    if(record.choices.traits.hair){
     const hair=result.an.traitGroups.find(g=>g.id==='hair').items.find(i=>i.id===record.choices.traits.hair);
     const beard=result.an.traitGroups.find(g=>g.id==='facial_hair').items.find(i=>i.id===record.choices.traits.facial_hair);
     const templates={...compiled.templates,[hair.layers.front]:[['rect',0,0,1,1,'#112233']],
      [beard.layers.features]:[['rect',0,0,1,1,'#332211']]};
     const probe=AtlasAppearance.createEngine({...compiled,templates},canvas);
     const covered=hair.covered;
     hair.covered={};
     const hidden=paint(probe,record).commands;
     assert.ok(!hidden.some(cmd=>cmd.at(-1)==='#112233'));
     const beardIndex=hidden.findIndex(cmd=>cmd.at(-1)==='#332211');
     assert.ok(beardIndex>=0&&beardIndex<hidden.findIndex(cmd=>cmd.at(-1)==='#123456'));
     delete hair.covered;
     assert.ok(paint(probe,record).commands.some(cmd=>cmd.at(-1)==='#112233'));
     hair.covered=covered;
     const altered=structuredClone(record);
     altered.choices.traits.hair='missing';
     assert.match(paint(engine,altered).result.diagnostic,/hair\/missing/);
    }
    assert.ok(!engine.options({...record.tags,age:'child'}).length);
   }
  }
 });
}

if(process.argv.includes('--server-catalog')){
 test('Go catalog and materialized portraits draw with the same choices',()=>{
  const {compiled,records,extension,example,withoutExtension}=JSON.parse(readFileSync(0,'utf8'));
  const engine=AtlasAppearance.createEngine(compiled,canvas);
  const target=canvas();
  for(const record of records){
   target.commands.length=0;
   const result=engine.render(target,record);
   assert.equal(result.diagnostic,undefined,record.outfit+' '+record.tags.species+' '+result.diagnostic);
   assert.equal(result.outfit.id,record.outfit);
   assert.equal(result.accessories.length,Object.keys(record.choices.accessories).length);
  }
  assert.equal(paint(AtlasAppearance.createEngine(extension,canvas),example).result.diagnostic,undefined);
  const stripped=paint(AtlasAppearance.createEngine(withoutExtension,canvas),example).result;
  assert.equal(stripped.diagnostic,undefined);
  assert.equal(stripped.outfit.id,example.outfit);
  assert.ok(stripped.accessories.every(({asset})=>!asset.id.startsWith('test.jewelry:')));
 });
}
