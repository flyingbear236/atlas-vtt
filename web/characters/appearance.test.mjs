import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import test from 'node:test';
import {AtlasAppearance} from './appearance-engine.js';

function canvas(){
 const commands=[];
 const context={createRadialGradient(...args){
  assert(args.every(Number.isFinite));
  return {addColorStop(offset,color){assert(Number.isFinite(offset));assert.match(color,/^#/);}};
 }};
 for(const name of ['save','restore','scale','drawImage','beginPath','closePath','moveTo','lineTo',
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

const core=JSON.parse(readFileSync(new URL('../../internal/appearance/atlas-appearance-core.json',import.meta.url)));
const human=core.data.species.find(s=>s.id==='human');
const anatomy=core.geometry.anatomies[human.anatomy];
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
 packages:[{id:'atlas.core',version:'2.0.0'},{id:'test.original',version:'1.0.0'}],
 species:{human},anatomies:{[human.anatomy]:anatomy},rigs:{[human.rig]:core.data.rigProfiles.human},
 bodyHashes:{human:'body-visual'},genders:{female:{id:'female'}},
 outfits:{[outfit.id]:outfit},accessories:{[bow.id]:bow,[ear.id]:ear},
 templates:{...core.geometry.templates,'test:bow':[['rect',97,50,26,10,'$cloth.trim']],
  'test:ear':[['ellipse',0,3,3,2,'#ff9944']],'test:coat':[['rect',60,174,100,46,'$cloth.main']]},
};
const record={
 format:'atlas-appearance-record',schemaVersion:3,seed:'sample',outfit:outfit.id,outfitHash:outfit.hash,
 bodyHash:catalog.bodyHashes.human,packages:catalog.packages,
 tags:{species:'human',gender:'female',variation:shape.id,era:'modern',profession:'guard'},
 choices:{
  skin,hair:{id:'atlas.core:brown',color:'#553322'},hairShape:'short',
  background:{id:'atlas.core:moss',color:'#667744',shade:'#223322'},
  palette:{id:'test.original:cloth/red',colors:{main:'#660022',shade:'#330011',trim:'#ffeecc'}},
  accessories:{headwear:{id:bow.id,hash:bow.hash},earwear:{id:ear.id,hash:ear.hash}},
 },
};

test('renderer uses the stored colors, attaches earrings at both anchors and clips hair',()=>{
 const engine=AtlasAppearance.createEngine(catalog,canvas);
 const {result,commands}=paint(engine,record);
 assert.equal(result.diagnostic,undefined);
 assert.ok(commands.some(([op,...args])=>op==='fillRect'&&args.at(-1)==='#660022'));
 assert.ok(commands.some(([op])=>op==='clip'));
 const earrings=commands.filter(([op,...args])=>op==='ellipse'&&args.at(-1)==='#ff9944');
 assert.deepEqual(earrings.map(([,x,y])=>[x,y]),core.data.rigProfiles.human.ears.map(([x,y])=>[x,y+3]));
 assert.deepEqual(engine.options({species:'human',era:'modern',profession:'guard',gender:'female'}),[outfit]);
});

test('missing definitions use compatible identical visuals, or a diagnostic placeholder',()=>{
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
 assert.match(missing.result.diagnostic,/test\.original:coat/);
 assert.match(missing.result.diagnostic,/test\.original 1\.0\.0/);
 assert.ok(missing.commands.some(([op])=>op==='fillText'));
 assert.equal(record.outfit,outfit.id);
});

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
  assert.match(paint(AtlasAppearance.createEngine(withoutExtension,canvas),example).result.diagnostic,/test\.jewelry/);
 });
}
