import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ActionProgressPanel,actionStepIntent,stopCallIntent,phaseFormula,actionTargetProgressChanged,maneuverProgressView} from './action-progress.js';
import {ActionVisualGate} from './action-visual-gate.js';
import {RollHUD,checkHistory} from './roll-hud.js';

const progress={id:'execution',version:2,stepId:'check',stepKind:'roll',canContinue:true};
test('a recipient can only select an offered token for a separate reply',()=>{
 const h={requestId:'offer',effect:'reply',targets:[{tokenId:'guard'}]};
 const send=(choice,extra={})=>actionStepIntent({...progress,stepKind:'help',help:[{...h,...extra}]},choice,false,'','offer');
 assert.equal(send('accept'),null);
 assert.equal(send('accept@secret'),null);
 assert.equal(send('accept@guard',{skipOnly:true}),null);
 assert.equal(send('accept@guard').targetTokenId,'guard');
 assert.equal(send('join@guard',{early:true}).choiceId,'join');
 assert.equal(send('skip').targetTokenId,undefined);
});
const duel={...progress,stepKind:'check',name:'Удар',canCancel:false,check:{tie:'target',sides:[
 {name:'Рен',label:'Атака',role:'actor',requestId:'own',parts:[{label:'1d20'},{value:'4'}]},
 {name:'Страж',label:'Парирование',role:'target',ready:true},
]}};
test('only an offered request can send a roll or an explicit retry choice',()=>{
 const answer=(p,choice='',id='own',cancel=false)=>actionStepIntent(p,choice,cancel,'',id);
 assert.deepEqual(answer(duel),{executionId:'execution',stepId:'check',version:2,requestId:'own'});
 assert.equal(answer(duel,'','other'),null);
 assert.equal(answer(duel,'','own',true),null);
 assert.equal(answer(duel,'reroll'),null);
 const retry={...duel,stepKind:'reroll'};
 for(const choice of ['reroll','keep'])assert.equal(answer(retry,choice).choiceId,choice);
 for(const choice of ['','17','cancel'])assert.equal(answer(retry,choice),null);
 assert.equal(answer({...retry,canContinue:false},'keep'),null);
});
test('the scene HUD survives sheet rendering, folding and sync without duplicate input',t=>{
 const node=tag=>({tag,children:[],dataset:{},setAttribute(){},append(...nodes){
   for(const node of nodes){node.parent=this;this.children.push(node);}
  },get childElementCount(){return this.children.length;},replaceChildren(...nodes){this.children=[];this.append(...nodes);},
  remove(){if(this.parent)this.parent.children=this.parent.children.filter(node=>node!==this);},
  querySelector(){return null;},insertBefore(child){this.append(child);},closest(){return null;}});
 const previous=globalThis.document;
 globalThis.document={createElement:node};t.after(()=>{globalThis.document=previous;});
 const slot=node(),submissions=[],hud=new RollHUD(node());
 const panel=new ActionProgressPanel(node(),{rollHUD:hud,inlineRoots:()=>[{querySelectorAll:()=>[slot]}],
   submit:(_,value)=>submissions.push(value),isPending:()=>!!submissions.length});
 panel.attach(slot,{phases:[{id:'check'},{id:'damage'}],manual:true,setStartingDisabled(){}});
 panel.setScene('arena');
 const sync=p=>panel.receive({type:'rollHistory',sceneId:'arena',pendingActions:[p]});
 sync(duel);panel.render();
 const buttons=n=>[...(n.tag==='button'?[n]:[]),...n.children.flatMap(buttons)];
 assert.equal(buttons(slot).length,0);assert.equal(panel.root.hidden,true);
 const card=hud.cards.get(duel.id);
 assert.deepEqual(card.labels.map(mark=>mark.text),['Бросок принят']);
 const stale=buttons(card.node)[1];assert.equal(stale.textContent,'Атака · 1d20 + 4');
 assert.equal(hud.fold(),true);
 sync({...duel,version:3});
 assert.equal(card.folded,true);assert.equal(buttons(card.node).length,1);
 stale.onclick();assert.equal(submissions.length,0);
 card.folded=false;hud.draw(card);
 const send=buttons(card.node)[1];send.onclick();send.onclick();
 assert.deepEqual(submissions,[{executionId:'execution',version:3,stepId:'check',requestId:'own'}]);
 const sides=duel.check.sides.map((s,i)=>({...s,requestId:undefined,ready:true,result:{total:i?15:17,selected:i?12:13,modifier:i?3:4}}));
 sync({...duel,stepKind:'reroll',version:4,canContinue:false,check:{sides,winner:'actor',retryRole:'target'}});
 assert.equal(buttons(card.node).length,1);
 assert.deepEqual(card.labels.map(mark=>mark.text),['Атака · 17','Парирование · 15']);
 panel.setScene('other');assert.equal(hud.root.hidden,true);
});
test('roll cards show the current roll, explained outcomes, and the counter for multiple attacks',t=>{
 const node=tag=>({tag,children:[],dataset:{},setAttribute(){},append(...nodes){this.children.push(...nodes);},
  get childElementCount(){return this.children.length;},replaceChildren(...nodes){this.children=nodes;},
  querySelector(){return null;},insertBefore(child){this.append(child);},remove(){}});
 const previousDocument=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previousDocument;});
 const hud=new RollHUD(node()),row={...progress,name:'Короткий лук',stepName:'Урон',parts:[{label:'2d20kl1'}],
  call:{done:0,count:1},nextRoll:'Стойкость нежити · Телосложение',targetName:'Зомби',targetTokenId:'selected-zombie'};
 const show=p=>hud.render(new Map([[p.id,p]]),()=>false,()=>{});
 const texts=n=>[n.textContent,...n.children.flatMap(texts)];
 show(row);
 const card=hud.cards.get(row.id).node;
 assert.ok(texts(card).includes('Урон'));
 assert.ok(texts(card).includes('Цель · Зомби'));
 assert.deepEqual(hud.cards.get(row.id).labels.map(mark=>[mark.id,mark.text]),[['selected-zombie','Цель']]);
 assert.ok(texts(card).includes('Бросить · 2d20, берём меньшую кость'));
 assert.ok(!texts(card).includes('Выполнено 0 из 1'));
 assert.ok(!texts(card).includes(row.nextRoll));
 const explanation={name:'Стойкость нежити',message:'Удар снизил бы хиты до 0.'};
 show({...row,call:{done:1,count:3},outcomes:[explanation]});
 assert.ok(texts(card).includes('Выполнено 1 из 3'));
 assert.ok(texts(card).includes(explanation.message));
 const help={helper:'Оракул',target:'Иска',requestId:'help',price:{amount:'1',name:'Реакция'},face:8,total:12,
  alternative:2,alternativeSelected:6,alternativeTotal:10};
 show({...row,stepKind:'help',help:[help]});
 assert.ok(texts(card).includes('Выбрать 2 · итог 10'));
 assert.match(texts(card).join(' '),/вторая кость · 6/);
 show({...row,stepKind:'help',version:3,help:[{...help,total:0,alternativeSelected:2,alternativeTotal:-6}]});
 assert.ok(texts(card).includes('Оставить 8 · итог 0'));
 assert.ok(texts(card).includes('Выбрать 2 · итог -6'));
 const targets=[{tokenId:'left',name:'Страж'},{tokenId:'right',name:'Страж'}];
 show({...row,stepKind:'help',version:4,help:[{...help,initiator:'Мира',effect:'reply',early:true,targets}]});
 assert.ok(texts(card).includes('Заявить · Страж №2'));
 assert.deepEqual(hud.cards.get(row.id).labels.map(mark=>[mark.id,mark.text]),[['left','№1'],['right','№2']]);
 const clearMarks=hud.markResult({id:'result',actionName:'Короткий лук',portraits:{target:'zombie'},namedRolls:[
  {name:'Стойкость нежити · Телосложение',check:{sides:[{name:'Зомби',label:'Телосложение',total:11,selected:8,modifier:3}],threshold:10}}
 ],outcomes:[{name:'Стойкость помогла',message:'У цели остаётся 1 хит.'}]});
 t.after(()=>hud.reset());
 assert.equal(hud.cards.has('result'),false);
 assert.equal(hud.cards.get(row.id).node,card);
 assert.deepEqual([...hud.resultMarks][0].labels.map(mark=>[mark.id,mark.text]),[['zombie','Порог · 10']]);
 clearMarks();assert.equal(hud.resultMarks.size,0);
});

test('a roll card moves by its header independently of the stack and keeps its position on redraw',t=>{
 const node=tag=>{
  const classes=new Set();
  const element=Object.assign(new EventTarget(),{tag,children:[],dataset:{},style:{},setAttribute(){},
   classList:{add:name=>classes.add(name),remove:name=>classes.delete(name),contains:name=>classes.has(name)},
   append(...nodes){for(const child of nodes)this.insertBefore(child,null);},
   insertBefore(child,before){
    child.remove();child.parent=this;
    this.children.splice(before===null?this.children.length:this.children.indexOf(before),0,child);
   },
   before(child){this.parent.insertBefore(child,this);},
   remove(){if(this.parent){this.parent.children.splice(this.parent.children.indexOf(this),1);this.parent=null;}},
   replaceChildren(...nodes){for(const child of [...this.children])child.remove();this.append(...nodes);},
   querySelector(){return null;},closest(name){return this.tag===name?this:this.parent?.closest(name);}
  });
  return Object.defineProperty(element,'childElementCount',{get(){return this.children.length;}});
 };
 const viewport={clientWidth:800,clientHeight:600};
 const previousDocument=globalThis.document,previousWindow=globalThis.window;
 globalThis.document={createElement:node,documentElement:viewport};globalThis.window=new EventTarget();
 t.after(()=>{globalThis.document=previousDocument;globalThis.window=previousWindow;});
 const mount=node('body');
 let captured=null;
 Object.assign(mount,{setPointerCapture:id=>{captured=id;},hasPointerCapture:id=>captured===id,releasePointerCapture:()=>{captured=null;}});
 const hud=new RollHUD(mount),row={...progress,name:'Короткий лук',stepName:'Урон'},other={...row,id:'other'};
 const show=p=>hud.render(new Map([[p.id,p],[other.id,other]]),()=>false,()=>{});
 show(row);
 const card=hud.cards.get(row.id),sibling=hud.cards.get(other.id);
 Object.assign(card.node,{offsetWidth:340,offsetHeight:240,getBoundingClientRect:()=>({left:230,top:130})});
 const header=card.node.children[0],event={button:0,pointerId:7,clientX:260,clientY:142,preventDefault(){}};
 card.node.onpointerdown({...event,target:header.children.at(-1)});
 assert.equal(captured,null);
 card.node.onpointerdown({...event,target:header});
 assert.equal(captured,7);
 assert.equal(card.node.parent,hud.root);
 const dispatch=(type,props)=>mount.dispatchEvent(Object.assign(new Event(type),props));
 dispatch('pointermove',{pointerId:8,clientX:600,clientY:450});
 assert.equal(card.node.parent,hud.root);
 dispatch('pointermove',{pointerId:7,clientX:600,clientY:450});
 assert.equal(card.node.parent,mount);
 assert.equal(sibling.node.parent,hud.root);
 assert.equal(hud.root.hidden,false);
 assert.equal(card.node.style.translate,'452px 352px');
 show({...row,stepId:'second',version:3});
 assert.equal(card.node.style.translate,'452px 352px');
 dispatch('pointermove',{pointerId:7,clientX:100,clientY:100});
 assert.equal(card.node.style.translate,'70px 88px');
 dispatch('pointercancel',{pointerId:7});
 assert.equal(captured,null);
 assert.equal(card.node.classList.contains('dragging'),false);
 dispatch('pointermove',{pointerId:7,clientX:200,clientY:200});
 assert.equal(card.node.style.translate,'70px 88px');
 viewport.clientWidth=380;viewport.clientHeight=290;window.dispatchEvent(new Event('resize'));
 assert.equal(card.node.style.translate,'32px 42px');
 hud.reset();
 assert.equal(card.node.parent,null);
 assert.equal(hud.root.hidden,true);
});

test('journal relates attempts to one price, selected die and winner',()=>{
 const lines=checkHistory({tie:'target',winner:'target',sides:[
  {name:'Рен',label:'Атака',role:'actor',sides:20,selected:13,modifier:4,total:17},
  {name:'Страж',label:'Парирование',role:'target',sides:20,first:12,second:16,mode:'best',paid:{amount:'1',name:'Удача'},selected:16,modifier:3,total:19}
 ]}).join('\n');
 assert.match(lines,/16 \+ 3 = 19/);assert.match(lines,/12 → 16 · Берём лучший · Принято 16 · 1 Удача/);
 assert.match(lines,/Победа · Страж/);
});
test('a continuation sends only execution identity, version and step identity',()=>{
 assert.deepEqual(actionStepIntent(progress),{executionId:'execution',version:2,stepId:'check'});
 assert.equal(actionStepIntent(progress,'999'),null);
 assert.equal(actionStepIntent({...progress,canContinue:false}),null);
});
test('a human choice uses the server option ID; cancellation has no extra input',()=>{
 const choice={...progress,stepKind:'choice',options:[{id:'one',name:'Один'}]};
 assert.equal(actionStepIntent(choice,'unknown'),null);
 assert.equal(actionStepIntent(choice,'one').choiceId,'one');
 assert.deepEqual(actionStepIntent({...choice,canContinue:false},'',true),{executionId:'execution',version:2,stepId:'check',cancel:true});
});

test('a call only sends an offered candidate and its allowed item',()=>{
 const call={...progress,stepKind:'call',call:{optional:true,candidates:[{id:'aim',sources:[{id:'item-a',name:'Источник'}]}]}};
 assert.equal(actionStepIntent(call,'unknown',false,'item-a'),null);
 assert.equal(actionStepIntent(call,'aim',false,'item-b'),null);
 assert.deepEqual(actionStepIntent(call,'aim',false,'item-a'),{executionId:'execution',version:2,stepId:'check',choiceId:'aim',sourceId:'item-a'});
 assert.deepEqual(stopCallIntent(call),{executionId:'execution',version:2,stepId:'check',stop:true});
 assert.equal(stopCallIntent({...call,call:{...call.call,optional:false}}),null);
});

test('spending the last round prevents a new start but still allows the paid roll',t=>{
 const oldDocument=globalThis.document;
 t.after(()=>{globalThis.document=oldDocument;});
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...nodes){this.children.push(...nodes);},replaceChildren(){this.children=[];},closest(){return null;}});
 globalThis.document={createElement:node};
 const slot=node(),identity={characterId:'hero',actionId:'shoot',sourceId:'gun'};
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>[slot]}],isPending:()=>false});
 let disabled;
 panel.attach(slot,{...identity,disabled:false,startBlocked:true,manual:true,setStartingDisabled:v=>{disabled=v;},phases:[
  {id:'attack',name:'Попадание',kind:'roll',parts:[{label:'1d20'}]},
  {id:'damage',name:'Урон',kind:'roll',parts:[{label:'1d8'}]}
 ]});
 panel.setScene('arena');
 assert.equal(disabled,true);
 const buttons=()=>slot.children[0].children.map(b=>b.disabled);
 assert.deepEqual(buttons(),[true,true]);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:progress.id,progress:{...progress,...identity,phaseId:'damage',stepName:'Урон'}});
 assert.deepEqual(buttons(),[true,false]);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:progress.id,progress:null});
 assert.deepEqual(buttons(),[true,true]);
});

test('inline phases enable only the presented step and keep cancellation on that version',t=>{
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},replaceChildren(){this.children=[];},closest(){return null;}});
 const previousDocument=globalThis.document;
 globalThis.document={createElement:node};
 const gate=new ActionVisualGate();
 t.after(()=>{globalThis.document=previousDocument;gate.clear();});
 const slot=node(),submissions=[];
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>[slot]}],
  submit:(scene,intent)=>{submissions.push({scene,intent});return true;},isPending:()=>false,notify:()=>{}});
 const identity={characterId:'hero',actionId:'sword',sourceId:'blade'};
 let first;
 panel.attach(slot,{...identity,disabled:false,manual:true,start:phase=>{first=phase.id;},setStartingDisabled:()=>{},phases:[
  {id:'aim',name:'Цель',kind:'target'},
  {id:'hit\0check',name:'Попадание',kind:'roll',parts:[{label:'1d20'}]},
  {id:'hit\0damage',name:'Урон',kind:'roll',parts:[{label:'1d8'}]},
 ]});
 panel.setScene('arena');
 const buttons=()=>slot.children[0].children;
 const disabled=()=>buttons().map(button=>button.disabled);
 assert.deepEqual(buttons().map(button=>button.children[1].textContent),['Попадание','Урон']);
 assert.deepEqual(disabled(),[false,true]);
 buttons()[0].onclick();assert.equal(first,'hit\0check');
 const start={sceneId:'arena',action:{...identity,target:{characterId:'enemy'}}};
 panel.armFirstRoll(start,first);
 const step={...progress,...identity,phaseId:'hit\0check',stepName:'Попадание'};
 const incoming={type:'actionProgress',sceneId:'arena',executionId:step.id,progress:step};
 panel.receive(incoming);
 assert.equal(panel.root.hidden,true);
 assert.deepEqual(disabled(),[false,true]);
 assert.equal(buttons()[0].children[2].textContent,'d20');
 panel.receipt(start,{action:{workflowId:step.id}});
 panel.receipt(start,{action:{workflowId:step.id},replayed:true});
 assert.equal(submissions.length,1);
 const command=submissions[0];
 assert.deepEqual(command.intent,{executionId:step.id,version:2,stepId:'check'});
 const next={...step,version:3,stepId:'damage',phaseId:'hit\0damage',stepName:'Урон',phaseResults:{'hit\0check':{total:'17'}}};
 gate.hold('roll');
 panel.receive({...incoming,progress:next,presentationId:'roll'},(id,apply)=>gate.defer(id,apply));
 panel.receipt({sceneId:command.scene,actionStep:command.intent},{actionProgress:next});
 assert.equal(panel.rows.get(step.id).stepId,'check');
 assert.deepEqual(disabled(),[true,true]);
 gate.presentNow('roll');
 assert.deepEqual(disabled(),[true,false]);
 assert.equal(buttons()[0].dataset.phaseState,'done');
 assert.equal(buttons()[0].children[2].children[0].textContent,'17');
 slot.children.at(-1).children.at(-1).children.at(-1).onclick();
 assert.deepEqual(submissions.at(-1).intent,{executionId:step.id,version:3,stepId:'damage',cancel:true});
 panel.receive({...incoming,progress:null,presentationId:'damage-roll'},(id,apply)=>gate.defer(id,apply));
 assert.equal(panel.rows.size,1);
 gate.presentNow('damage-roll');
 assert.deepEqual(disabled(),[false,true]);

 const nextStart={...start};
 panel.armFirstRoll(nextStart,first);
 const deferred={...step,id:'deferred'};
 panel.receive({...incoming,executionId:deferred.id,progress:deferred,presentationId:'intro'},(id,apply)=>gate.defer(id,apply));
 panel.receipt(nextStart,{action:{workflowId:deferred.id}});
 assert.equal(submissions.length,2);
 gate.presentNow('intro');
 assert.deepEqual(submissions.at(-1).intent,{executionId:deferred.id,version:2,stepId:'check'});
});

test('conditional choices stay out of the preview and appear once when offered',t=>{
 const node=tag=>({tag,children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},
  replaceChildren(){this.children=[];},closest(){return null;}});
 const previousDocument=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previousDocument;});
 const slot=node(),submissions=[];
 let slots=[slot];
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>slots}],
  submit:(scene,intent)=>{submissions.push(intent);return true;},isPending:()=>false});
 const identity={characterId:'hero',actionId:'bow',sourceId:'bow_one'};
 panel.attach(slot,{...identity,manual:true,start(){},setStartingDisabled(){},phases:[
  {id:'position\0range',kind:'choice',name:'Стрельба по лежащему',conditional:true},
  {id:'attack\0hit',kind:'roll',name:'Попадание'},
  {id:'extra\0option',kind:'choice',name:'Скрытая атака',conditional:true},
  {id:'attack\0damage',kind:'roll',name:'Урон',parts:[{label:'1d6'}],conditional:true},
  {id:'attack\0save',kind:'roll',name:'Стойкость нежити · Телосложение',conditional:true}
 ]});
 const descendants=n=>[n,...n.children.flatMap(descendants)];
 const hasLabel=(n,label)=>descendants(n).filter(child=>child.textContent===label);
 panel.setScene('arena');
 assert.deepEqual(slot.children[0].children.map(row=>row.children[1].textContent),['Попадание','Урон']);
 const choice={...progress,...identity,phaseId:'extra\0option',stepId:'option',stepKind:'choice',stepName:'Скрытая атака',
  options:[{id:'add',name:'Добавить 1к6'}]};
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:choice.id,progress:choice});
 assert.equal(hasLabel(slot,'Скрытая атака').length,1);
 assert.equal(hasLabel(slot,'Стрельба по лежащему').length,0);
 assert.equal(panel.root.hidden,true);
 slots=[];
 panel.render();
 assert.equal(hasLabel(panel.root,'Скрытая атака').length,1);
 hasLabel(panel.root,'Добавить 1к6')[0].onclick();
 assert.deepEqual(submissions,[{executionId:choice.id,version:choice.version,stepId:'option',choiceId:'add'}]);
});

test('a pending decision follows scene units without changing its options',t=>{
 const node=tag=>({tag,children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},
  replaceChildren(){this.children=[];},closest(){return null;}});
 const previousDocument=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previousDocument;});
 const slot=node(),submissions=[];
 let slots=[slot],unit='m';
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>slots}],distanceUnit:()=>unit,
  submit:(scene,intent)=>{submissions.push(intent);return true;},isPending:()=>false});
 const identity={characterId:'hero',actionId:'bow',sourceId:'bow_one'};
 panel.attach(slot,{...identity,manual:true,start(){},setStartingDisabled(){},phases:[]});
 panel.setScene('arena');
 const choice={...progress,...identity,stepKind:'choice',stepId:'range_choice',
  stepName:'Враг в 5 футах мешает. Проверка 1к6, скорость 5 м/с, площадь 2 м².',
  options:[
   {id:'beyond',name:'Цель дальше 5 футов'},
   {id:'near',name:'До 5 футов · враг мешает'},
   {id:'reach',name:'Выбрать дистанцию от 150 до 250 см'}
  ]};
 panel.receive({type:'rollHistory',sceneId:'arena',pendingActions:[choice]});
 const prompt=card=>card.children.find(child=>child.tag==='span').textContent;
 const buttons=card=>card.children.at(-1).children;
 const labels=card=>buttons(card).map(button=>button.textContent);
 assert.match(prompt(slot.children[0]),/^Враг в 1,524 м мешает\. Проверка 1к6, скорость 5 м\/с, площадь 2 м²\.$/);
 assert.deepEqual(labels(slot.children[0]),['Цель дальше 1,524 м','До 1,524 м · враг мешает','Выбрать дистанцию от 1,5 м до 2,5 м','Прервать']);
 unit='ft';panel.render();
 assert.match(prompt(slot.children[0]),/^Враг в 5 футах мешает/);
 assert.deepEqual(labels(slot.children[0]).slice(0,2),['Цель дальше 5 футов','До 5 футов · враг мешает']);
 slots=[];unit='cm';panel.render();
 assert.match(prompt(panel.root.children[0]),/^Враг в 152,4 см мешает/);
 assert.equal(labels(panel.root.children[0])[1],'До 152,4 см · враг мешает');
 buttons(panel.root.children[0])[1].onclick();
 assert.deepEqual(submissions,[{executionId:choice.id,version:choice.version,stepId:'range_choice',choiceId:'near'}]);
 assert.equal(choice.options[1].name,'До 5 футов · враг мешает');
});


test('single roll uses its header, no extra phase row, and keeps last result',t=>{
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},replaceChildren(){this.children=[];},closest(){return null;}});
 const previousDocument=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previousDocument;});
 const slot=node(),submissions=[];let resume,headerDisabled;
 const panel=new ActionProgressPanel(node(),{inlineRoots:()=>[{querySelectorAll:()=>[slot]}],submit:(scene,intent)=>{submissions.push(intent);return true;},isPending:()=>false,notify:()=>{}});
 const identity={characterId:'hero',actionId:'check'};
 panel.attach(slot,{...identity,disabled:false,manual:true,phases:[{id:'aim',kind:'target'},{id:'check',kind:'roll',name:'Проверка',parts:[{label:'1d20'}]}],start(){},setStartingDisabled:value=>{headerDisabled=value;},setHeaderRoll:(callback,pending)=>{resume=callback;if(callback)headerDisabled=pending;}});
 panel.setScene('arena');assert.equal(slot.children.length,0);assert.equal(headerDisabled,false);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:'execution',progress:{...progress,...identity,phaseId:'check',stepName:'Проверка'}});
 assert.equal(headerDisabled,false);assert.equal(typeof resume,'function');assert.equal(slot.children[0].className,'action-progress-inline');
 assert.equal(slot.children[0].children.at(-1).children.length,1); // only cancellation
 resume();assert.deepEqual(submissions,[{executionId:'execution',version:2,stepId:'check'}]);
 panel.receive({type:'actionProgress',sceneId:'arena',executionId:'execution',progress:null,completed:{...identity,rolls:[{name:'Проверка',total:'19'}]}});
 assert.equal(headerDisabled,false);assert.equal(resume,undefined);assert.equal(slot.children[0].textContent,'Последний результат: Проверка 19');
 panel.armFirstRoll({action:identity},'check');panel.render();assert.equal(slot.children.length,0);
});

test('phase formulas use known totals, mark partial previews and fall back to declared formula',()=>{
 assert.equal(phaseFormula({kind:'roll',parts:[{label:'1d20'},{label:'Ловкость',value:'4'}]}),'d20 + 4');
 assert.equal(phaseFormula({kind:'roll',parts:[{label:'1d20'}],notes:['Цель неизвестна']}),'≈ d20');
 assert.equal(phaseFormula({kind:'roll',parts:[{label:'1d20'},{label:'Ловкость',value:'5'}],
  notes:['Режим броска зависит от контекста и выбранной цели']}),'Бонус +5');
 assert.equal(phaseFormula({kind:'roll',formula:'dice(source.damage)'}),'dice(source.damage)');
});

 test('progress sync without an active picker is safe and only stale workflows close',()=>{
  const sync={type:'actionProgressSync',pendingActions:[{id:'execution',version:2}]};
  const aim={workflowId:'execution',workflowVersion:2};
  assert.equal(actionTargetProgressChanged(undefined,sync),false);
  assert.equal(actionTargetProgressChanged(null,sync),false);
  assert.equal(actionTargetProgressChanged({actionId:'shoot'},sync),false);
  assert.equal(actionTargetProgressChanged(aim,sync),false);
  assert.equal(actionTargetProgressChanged(aim,{...sync,pendingActions:[]}),true);
  assert.equal(actionTargetProgressChanged(aim,{...sync,pendingActions:[{id:'execution',version:3}]}),true);
  const update={type:'actionProgress',executionId:'execution',progress:{version:2}};
  assert.equal(actionTargetProgressChanged(aim,update),false);
  assert.equal(actionTargetProgressChanged(aim,{...update,progress:{version:3}}),true);
  assert.equal(actionTargetProgressChanged(aim,{...update,progress:undefined}),true);
  assert.equal(actionTargetProgressChanged(aim,{...update,executionId:'other',progress:undefined}),false);
 });

test('maneuver uses the roll card with a versioned response and hides mandatory cancellation from the player',t=>{
 const node=()=>({children:[],dataset:{},setAttribute(){},append(...children){this.children.push(...children);},replaceChildren(){this.children=[];}});
 const previous=globalThis.document;globalThis.document={createElement:node};t.after(()=>{globalThis.document=previous;});
 const submissions=[];
 const panel=new ActionProgressPanel(node(),{submit:(scene,intent,progress)=>{submissions.push({scene,intent,maneuver:progress.maneuver});return true;},isPending:()=>false});
 panel.setScene('arena');
 panel.setManeuver({step:'roll',responder:'Игрок'});
 assert.equal(panel.root.children[0].children.at(-1).children.length,0);
 panel.setManeuver({id:'m',version:2,step:'roll',canAnswer:true,canCancel:false});
 const buttons=panel.root.children[0].children.at(-1).children;
 assert.equal(buttons.length,1);
 buttons[0].onclick();
 assert.deepEqual(submissions,[{scene:'arena',intent:{executionId:'m',version:2,stepId:'roll'},maneuver:true}]);
 panel.setManeuver({id:'m',version:3,step:'continue',canAnswer:true,canCancel:true,canResume:true});
 panel.root.children[0].children.at(-1).children[0].onclick();
 assert.equal(submissions.at(-1).intent.choiceId,'continue');
 panel.setScene('other');
 assert.equal(panel.root.hidden,true);
});


test('prepared reactions offer accept and decline only on their active version',()=>{
 const view={id:'m',version:7,step:'reaction',canAnswer:true,targetName:'Цель',costs:[{statId:'ap',amount:'1'}]};
 const progress=maneuverProgressView(view);
 assert.deepEqual(actionStepIntent(progress,'accept'),{executionId:'m',version:7,stepId:'reaction',choiceId:'accept'});
 assert.equal(actionStepIntent(progress,'continue'),null);
 assert.equal(actionStepIntent(maneuverProgressView({...view,obsolete:true}),'accept'),null);
 assert.equal(actionStepIntent(maneuverProgressView({...view,canAnswer:false}),'decline'),null);
 const roll=maneuverProgressView({...view,step:'reactionRoll',version:8});
 assert.equal(actionStepIntent(roll,'decline'),null);
 assert.deepEqual(actionStepIntent(roll),{executionId:'m',version:8,stepId:'reactionRoll'});
 assert.equal(maneuverProgressView({step:'waiting'}).canContinue,undefined);
});

test('pool choices send only the selected addresses once, and keep costs nothing',t=>{
 const previous=globalThis.document;
 const node=tag=>({tag,children:[],dataset:{},setAttribute(key,value){this[key]=value;},append(...nodes){this.children.push(...nodes);},
  get childElementCount(){return this.children.length;},replaceChildren(...nodes){this.children=nodes;},
  querySelector(){return null;},insertBefore(child){this.append(child);},remove(){}});
 globalThis.document={createElement:node};t.after(()=>{globalThis.document=previous;});
 const hud=new RollHUD(node()),sent=[];
 const panel=new ActionProgressPanel(node(),{rollHUD:hud,submit:(_,intent)=>sent.push(intent),isPending:()=>!!sent.length});
 panel.setScene('arena');
 const info={faces:[5,5,1],pool:{id:'abc',groups:[{name:'Белые',count:2,editable:true},{name:'Красная',count:1}],flags:['Провал']}};
 const result={info,total:0,sides:10,role:'actor',label:'Испытание',name:'Адель'};
 const side={role:'actor',name:'Адель',ready:true,requestId:'private',result,limit:1,cost:{name:'Воля',amount:'1'}};
 const offer={...progress,stepKind:'reroll',check:{sides:[side]}};
 const sync=row=>panel.receive({type:'rollHistory',sceneId:'arena',pendingActions:[row]});
 sync(offer);
 const card=hud.cards.get(offer.id);
 const buttons=n=>[...(n.tag==='button'?[n]:[]),...n.children.flatMap(buttons)];
 const [,first,second,confirm]=buttons(card.node);
 assert.equal(buttons(card.node).length,5);
 assert.equal(confirm.disabled,true);
 first.onclick();assert.equal(second.disabled,true);
 first.onclick();second.onclick();
 assert.equal(second['aria-pressed'],'true');
 assert.deepEqual(sent,[]);
 sync({...offer,version:3});
 assert.equal(buttons(card.node)[2]['aria-pressed'],'true');
 confirm.onclick();assert.deepEqual(sent,[]);
 buttons(card.node)[3].onclick();buttons(card.node)[3].onclick();
 assert.deepEqual(sent,[{executionId:offer.id,version:3,stepId:'check',requestId:'private',choiceId:'reroll',diceIds:['abc.2']}]);
 assert.equal(actionStepIntent(offer,'reroll',false,'','private',[]),null);
 assert.equal(actionStepIntent(offer,'keep',false,'','private').diceIds,undefined);
 const history=checkHistory({sides:[{...result,info:{faces:[5,8,1],pool:{...info.pool,flags:[],before:{2:5}}},total:1,mode:'replace',paid:side.cost}]});
 assert.match(history.join(' '),/№2 · 5 → 8.*Красная · 1.*1 Воля/);
 panel.setScene('other');
});

test('only the current help offer can be joined, skipped or replaced',()=>{
 const intent=(offer,choice,request='live')=>actionStepIntent({...duel,stepKind:'help',canContinue:false,help:[{requestId:'live',...offer}]},choice,false,'',request);
 assert.equal(intent({early:true},'join').choiceId,'join');
 assert.equal(intent({early:true,joined:true},'join'),null);
 assert.equal(intent({early:true,joined:true},'withdraw').choiceId,'withdraw');
 assert.equal(intent({},'accept','stale'),null);
 assert.equal(intent({skipOnly:true},'accept'),null);
 assert.equal(intent({skipOnly:true},'skip').choiceId,'skip');
 assert.equal(intent({alternative:14},'accept'),null);
 assert.equal(intent({alternative:14},'replace').choiceId,'replace');
 assert.equal(intent({alternative:14,skipOnly:true},'keep').choiceId,'keep');
 assert.equal(intent({alternative:14,skipOnly:true},'replace'),null);
});
test('journal distinguishes replacing a face from comparing totals',()=>{
 const line=h=>checkHistory({sides:[{name:'Рен',label:'Проверка',sides:20,selected:14,modifier:5,total:19,
  assistance:[{name:'Союзник',price:{amount:'1',name:'Реакция'},before:13,accepted:19,...h}]}]}).join(' ');
 assert.match(line({effect:'choose_die',original:8,face:14}),/8 и 14 · выбрана 14 · 13 → 19 · Оплачено · 1 Реакция/);
 assert.match(line({effect:'choose_die',original:8,face:2,accepted:11}),/Замена 8 на 2 · принята вторая кость 6/);
 assert.match(line({effect:'best_total',value:19}),/Итог помощника 19 · выше/);
 assert.match(line({effect:'best_total',value:12,accepted:13}),/сохранён исходный/);
 const stacked=checkHistory({sides:[{name:'Рен',label:'Проверка',sides:20,first:2,second:8,mode:'replace',
  selected:14,modifier:5,total:19,assistance:[{effect:'choose_die',original:8,face:14,before:13,accepted:19}]}]}).join(' ');
 assert.match(stacked,/Принято 8.*выбрана 14/);
});
