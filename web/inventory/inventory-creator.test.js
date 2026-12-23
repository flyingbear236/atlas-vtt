import {test} from 'node:test';
import {strict as assert} from 'node:assert';
import {createInventoryCreator,inventoryBatchPayload,inventoryGrantPayload} from './inventory-creator.js';
import {knownActionFormula} from '../actions/action-groups.js';
test('grant existing object has no draft and keeps exact definition ID',()=>{
 assert.deepEqual(inventoryGrantPayload('hero','weapon.rune',2,false),{type:'characterItemAdd',payload:{characterId:'hero',objectId:'weapon.rune',itemCount:2,equipped:false}});
});
test('one inventory grant keeps the quantity of each selected definition',()=>{
 assert.deepEqual(inventoryBatchPayload('hero',new Map([['weapon.rune','2'],['ring',1]]),true),{
  type:'characterItemAdd',payload:{characterId:'hero',itemGrants:[{objectId:'weapon.rune',itemCount:2},{objectId:'ring',itemCount:1}],equipped:true},
 });
 assert.throws(()=>inventoryBatchPayload('hero',new Map(),false),/Выберите/);
 assert.throws(()=>inventoryBatchPayload('hero',new Map([['ring','']]),false),/количество/);
 assert.throws(()=>inventoryBatchPayload('hero',new Map([['ring',19],['weapon.rune',2]]),false),/20/);
});

test('catalog counts survive filtering, tab switches and failed grants, and reset only on success or request',async t=>{
 const previous=globalThis.document;
 t.after(()=>{if(previous)globalThis.document=previous;else delete globalThis.document;});
 const node=tag=>({
  tag,children:[],dataset:{},attrs:{},classList:{toggle(){}},
  append(...children){this.children.push(...children);},
  replaceChildren(...children){this.children=children;},
  setAttribute(k,v){this.attrs[k]=v;},removeAttribute(k){delete this.attrs[k];},
  showModal(){this.open=true;},close(){this.open=false;},addEventListener(){},animate(){},
 });
 const body=node('body');
 globalThis.document={body,createElement:node};
 const objects=[{id:'potion',name:'Зелье'},{id:'torch',name:'Факел'}],commands=[],messages=[];
 const picker=createInventoryCreator({
  loadCatalog:async()=>({objectCatalog:{objects,actions:[],effects:[]}}),
  submit:(type,payload)=>commands.push({type,...payload}),toast:text=>messages.push(text),
  artworkPreview:()=>node('span'),releaseArtwork(){},
 });
 await picker.open('hero');
 const all=root=>[root,...(root.children||[]).flatMap(all)];
 const find=cls=>all(body).find(el=>el.className===cls);
 const search=all(body).find(el=>el.type==='search');
 const filter=value=>{search.value=value;search.oninput();};
 const rows=()=>find('item-create-list').children;
 const [potion,torch]=rows(),reset=find('item-create-reset'),give=find('primary');
 const event={ctrlKey:true,preventDefault(){this.prevented=true;}};
 torch.onpointerenter();
 assert.equal(find('item-create-preview-head').children[0].children[0].textContent,'Факел');
 assert.ok(give.disabled&&reset.disabled);
 potion.onclick({});
 potion.onclick(event);
 potion.oncontextmenu(event);
 assert.ok(event.prevented);
 assert.equal(potion.children[1].textContent,'1');
 filter('  ФАК ');
 rows()[0].onkeydown({...event,key:'Enter'});
 rows()[0].onkeydown({...event,key:'Enter',repeat:true});
 assert.equal(find('item-create-counter').textContent,'10');
 rows()[0].onclick(event);
 assert.equal(find('item-create-counter').textContent,'19');
 rows()[0].onkeydown({...event,key:'ArrowDown',ctrlKey:false});
 const tabs=find('item-create-tabs').children;
 tabs[2].onclick();
 assert.equal(find('item-create-counter'),undefined);
 filter('нет совпадений');
 assert.equal(give.disabled,true);
 tabs[0].onclick();
 assert.equal(give.disabled,false);
 assert.equal(find('item-create-summary').children[2].textContent,' · 2 вида');
 find('equipment-switch').onclick();
 give.onclick();
 assert.deepEqual(commands,[{type:'characterItemAdd',characterId:'hero',equipped:true,itemGrants:[
  {objectId:'potion',itemCount:1},{objectId:'torch',itemCount:18},
 ]}]);
 picker.handleCompleted({seq:1,...commands[0]},'Ошибка');
 filter('');
 assert.deepEqual(rows().map(row=>row.children[1].textContent),['1','18']);
 give.onclick();
 picker.handleCompleted({seq:2,...commands[1]},null);
 assert.deepEqual(messages,['Выдано: Зелье ×1, Факел ×18 · Экипировано']);
 assert.ok(picker.isOpen()&&give.disabled&&reset.disabled);
 assert.deepEqual(rows().map(row=>row.children[1].textContent),['0','0']);
 rows()[0].oncontextmenu(event);
 assert.equal(give.disabled,true);
 rows()[0].onclick({});
 filter('torch');
 reset.onclick();
 filter('');
 assert.equal(find('item-create-counter').textContent,'0');
 picker.close();
});
test('create object and grant as one command with typed properties and grants',()=>{
 const {type,payload}=inventoryGrantPayload('hero','',1,true,{name:'  Эликсир силы  ',description:'Для героя',properties:[{name:'charges',value:'3'}],actions:['lab.recover'],effects:['ring_strength']});
 assert.equal(type,'characterItemCreate');assert.equal(payload.objectDraft.name,'Эликсир силы');assert.equal(payload.objectDraft.properties.charges,'3');assert.deepEqual(payload.objectDraft.actions,['lab.recover']);assert.equal(payload.equipped,true);
});
test('inventory item authoring rejects ambiguous and unsafe input',()=>{
 assert.throws(()=>inventoryGrantPayload('hero','ring',21,false),/количество/);
 assert.throws(()=>inventoryGrantPayload('hero','',1,false),/Выберите/);
 assert.throws(()=>inventoryGrantPayload('hero','',1,false,{name:'Potion',properties:[{name:'actions',value:'override'}]}),/Некорректное/);
 assert.throws(()=>inventoryGrantPayload('hero','',1,false,{name:'Potion',properties:[{name:'damage',value:'1d8'},{name:'damage',value:'1d4'}]}),/Повторяющееся/);
});
test('known subtotal survives unresolved target and conditional effects',()=>{
 assert.deepEqual(knownActionFormula({parts:[{label:'1d20',sign:'+'},{label:'Сила',value:'4',sign:'+'},{label:'Рунная точность',value:'2',sign:'+'}],notes:['Зависит от цели']}),{text:'d20 + 6',partial:true});
 assert.deepEqual(knownActionFormula({parts:[{label:'1d20'},{label:'Сила',value:'?'},{label:'Кольцо',value:'-3',sign:'+'}]}),{text:'d20 − 3',partial:true});
 assert.equal(knownActionFormula({parts:[{label:'Сила',value:'3'}]}),null);
 assert.equal(knownActionFormula({parts:[{label:'1d20',sign:'-'}]}),null);
});
