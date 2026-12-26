import {isSceneObject} from './scene-objects.js';
import {bindBrushSize} from '../map/brush-size.js';
import {assetLocked,orderedFloors,orderedLayers,transitionShape} from './scene-content.js';

const isGM=member=>!!(member?.gm||member?.role==='gm');
const glyphs={
  opacity:'<circle cx="12" cy="12" r="9"/><path fill="currentColor" d="M12 3a9 9 0 0 1 0 18Z"/>',
  object:'<path d="m12 2 9 5v10l-9 5-9-5V7zM3 7l9 5 9-5M12 12v10M8 5l9 5M7 12v.5M7 16v.5M17 14v.5"/>',
  eye:'<path d="M2 12Q12 -3 22 12Q12 27 2 12Z"/><circle cx="12" cy="12" r="3"/>',
  'eye-off':'<path d="m3 3 18 18M6 7Q4 8 2 12Q8 21 16 18M10 5Q17 4 22 12L19 16"/>',
  lock:'<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 1 1 8 0v3M12 14v3"/>',
  unlock:'<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 1 1 8 0M12 14v3"/>',
  trash:'<path d="M3 6h18M8 6V4h8v2m3 0-1 15H6L5 6M10 10v7m4-7v7"/>',
  more:'<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',

  image:'<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8" cy="8" r="1.5"/><path d="m3 17 6-6 4 4 4-5 4 5"/>',
  users:'<circle cx="9" cy="7" r="3.5"/><path d="M2 21v-3a7 7 0 0 1 14 0v3M17 5a4 4 0 0 1 0 8m1 3a5 5 0 0 1 4 5"/>',
  chevron:'<path d="m9 6 6 6-6 6"/>',
  plus:'<path d="M12 4v16M4 12h16"/>',
  minus:'<path d="M5 12h14"/>',
  move:'<path d="m8 4 4-3 4 3M12 1v22m-4-3 4 3 4-3M4 8l-3 4 3 4M1 12h22m-3-4 3 4-3 4"/>',
  rectangle:'<rect x="3" y="5" width="18" height="14" rx="1"/>',
  pencil:'<path d="m15 5 4 4M3 21l5-1L21 7a2 2 0 0 0 0-3l-1-1a2 2 0 0 0-3 0L4 16l-1 5Z"/>',
  brush:'<path d="M9 13 18 3a2.1 2.1 0 0 1 3 3L11 16M11 16c0 3-3 5-9 5 3-2 1-5 4-7a3 3 0 0 1 5 2Z"/>',
  polygon:'<path d="m4 10 7-7 9 6-3 12H7Z"/>',
  target:'<circle cx="12" cy="12" r="8"/><path d="M12 1v5m0 12v5M1 12h5m12 0h5"/>',
  layers:'<path d="m12 3 10 5-10 5L2 8Zm-10 10 10 5 10-5M2 18l10 5 10-5"/>',
  link:'<path d="M6 18 18 6M7 6h11v11"/>'
};
const icon=name=>`<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${glyphs[name]}</svg>`;
function action(name,title,onClick){const b=document.createElement('button');b.type='button';b.className='tree-action';b.innerHTML=icon(name);if(/^(Скрыть|Заблокировать|Действия)/.test(title))b.dataset.hover='true';b.title=title;b.setAttribute('aria-label',title);b.onclick=e=>{e.stopPropagation();onClick();};return b;}
function lockButton(locked,subject,change){
  const button=action(locked?'lock':'unlock',(locked?'Разблокировать ':'Заблокировать ')+subject,()=>change(!locked));
  button.classList.add('tree-lock');
  button.setAttribute('aria-pressed',String(locked));
  return button;
}
const text=(tag,className,value)=>{const el=document.createElement(tag);el.className=className;el.textContent=value;if(className==='tree-item-name')el.title=value;return el;};

export class SceneTreeRuntime{
  constructor(elements,{queue,selectElement,selectTransition,openTokens,openImages,pickLayer,setFloor,getFloor,focusElement,updateTransition,setWalkableTool,getWalkableTool,setRenderBoundsTool,getRenderBoundsTool,openObjectEditor,objectActionMenuItems}){
    Object.assign(this,{elements,queue,selectElement,selectTransition,openTokens,openImages,pickLayer,setFloor,getFloor,focusElement,updateTransition:updateTransition||(()=>false)});
    this.setWalkableTool=setWalkableTool||(()=>{});this.getWalkableTool=getWalkableTool||(()=> '');this.setRenderBoundsTool=setRenderBoundsTool||(()=>{});this.getRenderBoundsTool=getRenderBoundsTool||(()=> '');
    this.openObjectEditor=openObjectEditor||(()=>{});this.objectActionMenuItems=objectActionMenuItems||(()=>[]);this.state=null;this.structureKey='';this.rebuilds=0;this.elementRows=new Map();this.floorSections=new Map();this.selectedElement='';this.selectedTransition='';this.currentFloor='';
    this.section='layers';this.expandedFloors=new Set();this.collapsedLayers=new Set();this.expandedAreas=new Set();this.initializedScene='';this.drag=null;this.dragTarget=null;this.hoverTimer=null;this.scrollFrame=0;this.contextMenu=null;
    this.openFloorVisibility=new Set();
    // Each expanded character layer owns its own set of collapsed subfolders.
    this.expandedTokens=new Map();this.layerScroll=0;
    this.onMove=e=>this.moveDrag(e);this.onUp=e=>this.endDrag(e);this.onCancel=()=>this.cancelDrag();this.onWheel=e=>{if(!this.drag?.started)return;e.preventDefault();e.stopPropagation();this.elements.tree.scrollTop+=e.deltaY*(e.deltaMode===1?16:e.deltaMode===2?this.elements.tree.clientHeight:1);this.markDrop();};
    document.addEventListener('pointermove',this.onMove);document.addEventListener('pointerup',this.onUp);document.addEventListener('pointercancel',this.onCancel);
    document.addEventListener('wheel',this.onWheel,{capture:true,passive:false});window.addEventListener('blur',this.onCancel);
    document.addEventListener('keydown',e=>{if(e.key==='Escape'&&!document.querySelector('dialog:modal')){this.cancelDrag();this.closeMenu();}});
    document.addEventListener('pointerdown',e=>{if(this.contextMenu&&!this.contextMenu.contains(e.target))this.closeMenu();});
  }
  update(state,selectedElement,selectedTransition='',editor=isGM(state.you)){
    const gm=!!editor,catalog=gm?(state.elementCatalog||{}):state.elements||{};
    this.state={...state,elements:catalog};const floors=orderedFloors(this.state);let current=this.getFloor();if(!floors.some(f=>f.id===current))current=floors[0]?.id||'';
    if(state.scene.id!==this.initializedScene){this.initializedScene=state.scene.id;this.expandedFloors=new Set(current?[current]:[]);this.collapsedLayers.clear();this.expandedTokens.clear();this.layerScroll=0;this.expandedAreas.clear();this.openFloorVisibility.clear();this.cancelDrag();}
    for(const control of this.elements.controls)control.hidden=!gm;
    const floorStructure=floors.map(f=>[f.id,f.name,f.order,f.opacity,f.opacityWhenViewedFromBelow,f.renderFeather,f.walkableMode,f.showWalkableToPlayers,f.geometryRevision,f.walkableComponents?.length,!!f.renderBounds]);
    const structureKey=JSON.stringify([state.scene.id,state._catalogVersion||0,floorStructure,state.layers,gm,this.getWalkableTool(),this.getRenderBoundsTool(),this.section,this.boundaryKind,this.section==='boundaries'?current:'',this.areaEditor?.operation]);
    if(structureKey!==this.structureKey){this.structureKey=structureKey;this.rebuilds++;this.rebuild(current,selectedElement,selectedTransition,gm);return;}
    if(this.selectedElement!==(selectedElement||'')){this.elementRows.get(this.selectedElement)?.classList.remove('selected');this.elementRows.get(selectedElement)?.classList.add('selected');this.selectedElement=selectedElement||'';}
    this.selectedTransition=selectedTransition||'';
    if(this.currentFloor!==current){this.floorSections.get(this.currentFloor)?.classList.remove('active');this.floorSections.get(current)?.classList.add('active');this.currentFloor=current;}
  }
  rebuild(current=this.getFloor(),selectedElement=this.selectedElement,selectedTransition=this.selectedTransition,gm=true){
    const container=this.elements.tree,scroll=container.scrollTop;
    this.featherSlider=null;
    this.elementRows.clear();this.floorSections.clear();container.replaceChildren();
    if(gm){
      if(this.section==='boundaries'){
        const floor=this.state.floors?.[current];
        if(floor)container.append(this.areasNode(floor));
      }else{
        const floors=orderedFloors(this.state);
        for(const floor of floors.reverse())container.append(this.floorNode(floor,current,selectedElement));
        if(floors.length<2){
          const add=document.createElement('button');
          add.type='button';
          add.className='tree-row tree-floor-row tree-add-floor';
          add.innerHTML=icon('plus');
          add.append(text('span','tree-item-name tree-add-floor-label','Создать новый этаж'));
          add.onclick=()=>this.createFloor();
          container.append(add);
        }
      }
    }
    for(const id of this.expandedTokens.keys())if(!this.state.layers?.[id])this.expandedTokens.delete(id);
    this.selectedElement=selectedElement||'';this.selectedTransition=selectedTransition||'';this.currentFloor=current;
    if(gm&&this.section==='layers')this.onLayersRebuilt?.();
    container.scrollTop=scroll;
  }
  revealObjects(){
    if(this.section!=='layers'){this.section='layers';this.setRenderBoundsTool('');this.rebuild();}
    const floorId=this.getFloor(),elements=this.state?.elements||{},selected=elements[this.selectedElement];
    const objectOnFloor=item=>isSceneObject(item)&&item.floorId===floorId;
    let element=objectOnFloor(selected)?selected:null;
    for(const id in elements){
      if(element)break;
      if(objectOnFloor(elements[id]))element=elements[id];
    }
    if(!element)return false;
    if(!this.expandedFloors.has(floorId)||this.collapsedLayers.has(element.layerId)){
      this.expandedFloors.add(floorId);this.collapsedLayers.delete(element.layerId);this.rebuild();
    }
    this.elementRows.get(element.id)?.scrollIntoView({block:'nearest'});
    return true;
  }
  createFloor(){if(orderedFloors(this.state).length>=2)return;const name=prompt('Название этажа','Новый этаж')?.trim();if(!name)return;const order=Math.max(-1,...orderedFloors(this.state).map(f=>f.order))+1;this.queue('floorCreate',{floor:{name,order}});}
  createLayer(floorId=this.getFloor()){if(!floorId)return;const name=prompt('Название слоя','Новый слой')?.trim();if(!name)return;const order=Math.max(-1,...orderedLayers(this.state,floorId).map(l=>l.order))+1;this.queue('layerCreate',{layer:{floorId,name,order}});}
  rename(label,name,save){const input=document.createElement('input');input.className='tree-rename';input.setAttribute('aria-label','Новое название');input.maxLength=80;input.value=name;label.replaceWith(input);input.focus();input.select();let done=false;const finish=ok=>{if(done)return;done=true;const next=input.value.trim();input.replaceWith(label);if(ok&&next&&next!==name)save(next);};input.addEventListener('keydown',e=>{if(!e.isComposing&&(e.key==='Enter'||e.key==='Escape')){e.preventDefault();e.stopPropagation();finish(e.key==='Enter');}});input.addEventListener('blur',()=>finish(true));}
  revealLayer(layer){
    if(!this.expandedFloors.has(layer.floorId)||this.collapsedLayers.has(layer.id)){
      this.expandedFloors.add(layer.floorId);this.collapsedLayers.delete(layer.id);this.rebuild();
    }
    this.floorSections.get(layer.floorId)?.querySelectorAll('.tree-layer-row').forEach(row=>{
      if(row.dataset.layerId===layer.id)row.scrollIntoView({block:'nearest'});
    });
  }
  toggle(set,id){if(set.has(id))set.delete(id);else set.add(id);this.rebuild();}
  toggleLayer(layer){
    if(layer.kind==='tokens'){
      if(this.expandedTokens.has(layer.id))this.expandedTokens.delete(layer.id);
      else this.expandedTokens.set(layer.id,new Set());
      this.rebuild();
    }else{
      this.pickLayer?.(layer);
      this.toggle(this.collapsedLayers,layer.id);
    }
  }
  branchHeader(head,kind,id,name,expanded,toggle,rename){
    const hint=(expanded?'Свернуть ':'Раскрыть ')+(kind==='floor'?'этаж':'слой');
    const arrow=action('chevron',hint,toggle);
    const label=text('button','tree-item-name'+(kind==='floor'?' tree-floor-name':''),name);
    label.type='button';label.title=hint+' «'+name+'» · F2 — переименовать';
    arrow.classList.toggle('expanded',expanded);
    for(const node of [arrow,label])node.setAttribute('aria-expanded',String(expanded));
    let drag;
    head.onpointerdown=e=>{
      if(e.button!==0||e.target!==label&&e.target.closest('button,input,summary,details'))return;
      this.startDrag(e,kind,id);drag=this.drag;
    };
    label.onclick=e=>{if(!e.detail||!drag?.started)toggle();};
    head.onclick=e=>{if(!drag?.started&&!e.target.closest('button,input'))toggle();};
    label.onkeydown=e=>{
      if(e.key==='F2'){e.preventDefault();e.stopPropagation();rename(label);}
    };
    head.append(arrow,iconNode(kind==='layer'&&this.state.layers[id].kind==='tokens'?'users':'layers'),label);
    return ()=>rename(label);
  }
  menu(items,x,y,opacity=null){this.closeMenu();if(typeof items==='function')items=items();const el=document.createElement('div');el.className='scene-context-menu';el.setAttribute('role','menu');
    if(opacity){const item=opacity.kind==='image'?this.state.elements?.[opacity.id]:this.state.layers?.[opacity.id];if(item){const label=document.createElement('label');label.textContent='Непрозрачность';const output=document.createElement('output');output.textContent=`${Math.round(item.opacity*100)}%`;const slider=document.createElement('input');slider.type='range';slider.min='0';slider.max='100';slider.value=String(Math.round(item.opacity*100));slider.oninput=()=>{output.textContent=`${slider.value}%`;};slider.onchange=()=>{const value=Number(slider.value)/100;if(opacity.kind==='image')this.elementChange(opacity.id,{opacity:value});else this.queue('layerUpdate',{layer:{id:opacity.id},layerProperties:{opacity:value}});};label.append(output,slider);el.append(label);}}
    for(const item of items){if(item===null){el.append(document.createElement('hr'));continue;}const b=document.createElement('button');b.type='button';b.textContent=item[0];b.disabled=!!item[2];b.onclick=()=>{this.closeMenu();item[1]();};
      if(opacity?.kind==='image'&&item===items[0])el.prepend(b);
      else el.append(b);
    }
    document.body.append(el);this.contextMenu=el;const width=el.offsetWidth,height=el.offsetHeight;el.style.left=`${Math.max(5,Math.min(x,innerWidth-width-5))}px`;el.style.top=`${Math.max(5,Math.min(y,innerHeight-height-5))}px`;}
  closeMenu(){this.contextMenu?.remove();this.contextMenu=null;}
  rowContext(row,items,opacity=null){row.oncontextmenu=e=>{e.preventDefault();this.menu(items,e.clientX,e.clientY,opacity);};row.append(action('more','Действия',()=>{const r=row.getBoundingClientRect();this.menu(items,r.right-8,r.bottom,opacity);}));}
  transitionMenuItems(transition,endpointKey=''){
    const items=[['Переименовать',()=>{const answer=prompt('Название перехода',transition.name??'');if(answer!==null)this.updateTransition(transition.id,{name:answer.trim().slice(0,120)});}],
      [transition.showName?'Скрыть названия':'Показать названия',()=>this.updateTransition(transition.id,{showName:!transition.showName})],
      [transition.showToPlayers?'Скрыть от игроков':'Показать игрокам',()=>this.updateTransition(transition.id,{showToPlayers:!transition.showToPlayers})],null];
    const endpoints=endpointKey?[endpointKey]:['endpointA','endpointB'];
    for(const key of endpoints){const endpoint=transition[key],label=key==='endpointA'?'А':'Б';items.push([`Точка ${label}: круг`,()=>this.updateTransition(transition.id,{[key]:transitionShape(endpoint,'circle')}),endpoint.shape!=='rect'],[`Точка ${label}: квадрат`,()=>this.updateTransition(transition.id,{[key]:transitionShape(endpoint,'rect')})]);}
    for(const key of endpoints){const endpoint=transition[key],label=key==='endpointA'?'A':'B';for(const floor of orderedFloors(this.state)){if(floor.id===endpoint?.floorId)continue;items.push([`Точку ${label} → ${floor.name}`,()=>this.updateTransition(transition.id,{[key]:{...endpoint,floorId:floor.id,position:{...endpoint.position}}})]);}}
    items.push(null,['Удалить',()=>{if(confirm(`Удалить переход «${transition.name||'Переход'}»?`)){this.queue('transitionDelete',{transition:{id:transition.id}});this.selectTransition('');}}]);return items;
  }
  showTransitionMenu(id,x,y,endpointKey=''){const transition=this.state?.transitions?.[id];if(transition)this.menu(this.transitionMenuItems(transition,endpointKey),x,y);}
  floorNode(floor,current,selectedElement){const section=document.createElement('section');section.className='tree-floor'+(floor.id===current?' active':'');section.dataset.floorId=floor.id;this.floorSections.set(floor.id,section);
    const head=text('div','tree-row tree-floor-row','');head.dataset.dropKind='floor';head.dataset.floorId=floor.id;
    const expanded=this.expandedFloors.has(floor.id);
    const rename=this.branchHeader(head,'floor',floor.id,floor.name,expanded,()=>{
      if(!expanded)this.setFloor(floor.id);
      this.toggle(this.expandedFloors,floor.id);
    },label=>this.rename(label,floor.name,name=>this.queue('floorUpdate',{floor:{id:floor.id},floorProperties:{name}})));
    const addLayer=action('layers','Создать слой',()=>this.createLayer(floor.id));
    addLayer.classList.add('tree-create-layer');addLayer.insertAdjacentHTML('afterbegin',icon('plus'));
    addLayer.append(text('span','','Создать слой'));head.append(addLayer);
    const vis=text('div','tree-floor-visibility',''),toggleVisibility=text('button','tree-floor-visibility-toggle','Прозрачность этажа');
    vis.id='treeFloorVisibility-'+floor.id;vis.hidden=!this.openFloorVisibility.has(floor.id);
    toggleVisibility.type='button';toggleVisibility.title=toggleVisibility.textContent;toggleVisibility.setAttribute('aria-label',toggleVisibility.title);toggleVisibility.innerHTML=icon('opacity');toggleVisibility.setAttribute('aria-controls',vis.id);toggleVisibility.setAttribute('aria-expanded',String(!vis.hidden));
    toggleVisibility.onclick=()=>{
      vis.hidden=!vis.hidden;
      if(vis.hidden)this.openFloorVisibility.delete(floor.id);
      else{
        this.openFloorVisibility.add(floor.id);
        vis.scrollIntoView({block:'nearest',inline:'nearest'});
      }
      toggleVisibility.setAttribute('aria-expanded',String(!vis.hidden));
    };
    for(const [field,title,description] of [['opacity','Сверху','Непрозрачность текущего этажа при просмотре с него'],['opacityWhenViewedFromBelow','Снизу','Непрозрачность этого этажа при просмотре нижнего']]){
      const item=document.createElement('label');item.textContent=title;item.title=description;const value=text('output','',`${Math.round((floor[field]??1)*100)}%`),slider=document.createElement('input');slider.type='range';slider.min='0';slider.max='100';slider.value=String(Math.round((floor[field]??1)*100));slider.oninput=()=>{value.textContent=`${slider.value}%`;};slider.onchange=()=>this.queue('floorUpdate',{floor:{id:floor.id},floorProperties:{[field]:Number(slider.value)/100}});item.append(value,slider,text('small','',description));vis.append(item);
    }head.append(toggleVisibility);
    this.rowContext(head,[['Переименовать',rename],['Поднять этаж',()=>this.shiftFloor(floor,1)],['Опустить этаж',()=>this.shiftFloor(floor,-1)],null,['Добавить визуальный слой',()=>this.createLayer(floor.id)],null,['Удалить этаж',()=>{if(confirm(`Удалить этаж «${floor.name}»?`))this.queue('floorDelete',{floor:{id:floor.id}});}]]);
    section.append(head,vis);
    if(expanded){const content=text('div','tree-floor-content',''),layers=[...orderedLayers(this.state,floor.id)].reverse();for(let index=0;index<=layers.length;index++){content.append(this.layerSlot(floor.id,index));if(index<layers.length)content.append(this.layerNode(layers[index],selectedElement,index));}section.append(content);}return section;
  }
  layerSlot(floorId,index){const slot=text('div','tree-layer-drop-slot','');slot.dataset.dropKind='layer-slot';slot.dataset.floorId=floorId;slot.dataset.layerIndex=String(index);slot.setAttribute('aria-hidden','true');return slot;}
  closeFloorVisibility(){
    if(!this.openFloorVisibility.size)return false;
    this.openFloorVisibility.clear();
    for(const panel of this.elements.tree.querySelectorAll('.tree-floor-visibility:not([hidden])'))panel.hidden=true;
    for(const toggle of this.elements.tree.querySelectorAll('.tree-floor-visibility-toggle[aria-expanded=true]'))toggle.setAttribute('aria-expanded','false');
    return true;
  }
  boundaryHelp(tool,tools,section){
    const button=text('button','tree-boundary-help','?');
    button.type='button';button.title='Подсказка по инструменту';button.setAttribute('aria-label',button.title);
    const help=text('div','obstacle-tool-hud',tool==='brush'?
      (this.boundaryKind==='movement'?'ЛКМ — нарисовать непроходимую зону, ПКМ — восстановить проход.':'ЛКМ — добавить область кистью, ПКМ — стереть ластиком.')+
      ' Ctrl + колесо меняет размер кисти. Удерживайте ПКМ, чтобы менять размер ластика.':
      'Щёлкайте по карте, чтобы добавить вершины. Нажмите на первую вершину или Enter, чтобы замкнуть контур. ПКМ сбрасывает незамкнутый контур. Ctrl + перетаскивание ЛКМ рисует прямоугольник. Вершины можно перемещать и удалять клавишей Delete.');
    help.id='boundaryHelp';button.setAttribute('aria-controls',help.id);
    const close=text('button','obstacle-help-close','×');
    close.type='button';close.title='Скрыть подсказку';close.setAttribute('aria-label',close.title);
    const show=visible=>{
      this.boundaryHelpOpen=visible;help.hidden=!visible;
      button.setAttribute('aria-expanded',String(visible));
    };
    button.onclick=()=>show(help.hidden);
    close.onclick=()=>{show(false);button.focus({preventScroll:true});};
    help.append(close);tools.append(button);section.append(help);
    const key='atlas-boundary-help-seen-'+this.boundaryKind+'-'+tool;
    if(this.lastBoundaryHelp===key)show(this.boundaryHelpOpen);
    else{
      this.lastBoundaryHelp=key;
      try{show(!localStorage.getItem(key));localStorage.setItem(key,'1');}catch{show(false);}
    }
  }
  featherControl(floor){
    const label=text('label','tree-feather','Растушёвка');
    const slider=document.createElement('input'),value=document.createElement('output');
    slider.type='range';slider.min='0';slider.max='256';slider.step='1';
    slider.setAttribute('aria-label','Растушёвка внутрь границы в пикселях карты');
    slider.value=value.value=String(floor.renderFeather??0);
    this.featherSlider={floorId:floor.id,slider};
    slider.oninput=()=>{value.value=slider.value;this.areaEditor.changed();};
    slider.onchange=()=>{
      if(!this.queue('floorUpdate',{floor:{id:floor.id},floorProperties:{renderFeather:slider.valueAsNumber}}))this.rebuild();
    };
    label.append(slider,value,text('span','','пикс.'));
    label.title='Ширина перехода внутри контура в пикселях карты. Ноль отключает растушёвку.';
    return label;
  }
  renderFeather(floor){
    const preview=this.featherSlider;
    return preview?.floorId===floor.id&&preview.slider.isConnected?preview.slider.valueAsNumber:floor.renderFeather??0;
  }
  areasNode(floor){const panel=text('div','tree-boundaries','');
    const sign=text('div','tree-boundary-sign','');
    for(const [erase,title] of [[false,'+ Добавить'],[true,'− Вычесть']]){
      const op=this.areaEditor.paintOperation(erase),active=this.areaEditor.operation===op;
      const b=text('button',active?'active':'',title);
      b.type='button';b.setAttribute('aria-pressed',String(active));
      b.onclick=()=>{this.areaEditor.setOperation(op);this.rebuild();};sign.append(b);
    }
    panel.append(sign);
    const brushing=this.areaEditor?.tool==='brush';
    sign.hidden=this.areaEditor.tool!=='polygon';
    const kind=this.boundaryKind;
    const tool=kind==='movement'?this.getWalkableTool():this.getRenderBoundsTool();
    const setTool=kind==='movement'?this.setWalkableTool:this.setRenderBoundsTool;
    const section=text('div','tree-areas-section','');section.dataset.area=kind;
    const tools=text('div','tree-areas-tools','');
    for(const [key,name,tip] of [['polygon','pencil','Карандаш'],['brush','brush','Кисть']]){
      const b=action(name,tip,()=>setTool(key));
      b.classList.toggle('active',tool===key);b.setAttribute('aria-pressed',String(tool===key));tools.append(b);
    }
    const clearTitle=kind==='movement'?'Сделать весь этаж проходимым':'Удалить все границы отрисовки';
    const clear=action('trash',clearTitle,()=>{
      if(confirm(kind==='movement'?'Сделать весь этаж «'+floor.name+'» проходимым?':'Удалить все границы отрисовки этажа «'+floor.name+'»?'))this.areaEditor?.clear(kind);
    });
    section.append(tools);
    if(tool)this.boundaryHelp(tool,tools,section);
    clear.classList.add('tree-boundary-clear');tools.append(clear);
    if(kind==='render')section.append(this.featherControl(floor));
    if(kind==='movement'){
      const enabled=floor.walkableMode!=='unrestricted';
      const status=text('div','tree-walkable-status','Проходимо всё');
      if(!enabled){
        status.textContent='Ограничения отключены';status.classList.add('disabled');
      }else if(floor.walkableMode==='restricted'){
        status.textContent='Зелёным отмечены проходимые участки';
      }else if(floor.walkableComponents?.length){
        status.textContent='Красным отмечены непроходимые зоны';status.classList.add('blocked');
      }
      section.append(
        status,
        this.check('Учитывать непроходимые зоны',enabled,()=>this.editWalkable(floor)),
        this.check('Показывать зоны игрокам',!!floor.showWalkableToPlayers,()=>this.togglePlayerWalkable(floor))
      );
    }
    panel.append(section);
    if(brushing){
      for(const [field,title,key] of [['brushSize','Кисть','ЛКМ'],['eraserSize','Ластик','ПКМ']]){
        const label=text('label','tree-boundary-size',title),slider=document.createElement('input'),value=document.createElement('output');
        slider.type='range';slider.min='4';slider.max='160';slider.setAttribute('aria-label','Размер · '+title);
        bindBrushSize(this.areaEditor,field,slider,value);
        label.append(slider,value,text('span','',key));panel.append(label);
      }
    }
    return panel;
  }
  check(title,checked,fn){const label=document.createElement('label');label.className='tree-check';const input=document.createElement('input');input.type='checkbox';input.checked=checked;input.onchange=fn;label.append(input,document.createTextNode(title));return label;}
  clearRenderBounds(floor){if(floor.renderBounds&&confirm('Удалить границы отрисовки этого этажа?'))this.queue('clearRenderBounds',{floorId:floor.id,expectedGeometryRevision:floor.geometryRevision});}
  editWalkable(floor){this.queue('setWalkableMode',{floorId:floor.id,expectedGeometryRevision:floor.geometryRevision,walkableMode:floor.walkableMode==='unrestricted'?'exclude':'unrestricted'});}
  togglePlayerWalkable(floor){this.queue('floorUpdate',{floor:{id:floor.id},floorProperties:{showWalkableToPlayers:!floor.showWalkableToPlayers}});}
  layerNode(layer,selected,index){const section=text('div',`tree-layer tree-layer-${layer.kind}`,'');section.dataset.layerId=layer.id;
    const head=text('div','tree-row tree-layer-row','');head.dataset.dropKind='layer';head.dataset.layerId=layer.id;head.dataset.floorId=layer.floorId;head.dataset.layerIndex=String(index);
    const expanded=layer.kind==='tokens'?this.expandedTokens.has(layer.id):!this.collapsedLayers.has(layer.id);
    const displayName=layer.kind==='tokens'&&layer.name==='Токены'?'Персонажи':layer.name;
    const rename=this.branchHeader(head,'layer',layer.id,displayName,expanded,()=>this.toggleLayer(layer),
      label=>this.rename(label,displayName,name=>this.renameLayer(layer,name)));
    if(layer.kind==='visual'){
      const visibility=action(layer.visible?'eye':'eye-off',layer.visible?'Скрыть слой':'Показать слой',()=>this.queue('layerUpdate',{layer:{id:layer.id},layerProperties:{visible:!layer.visible}}));
      if(!layer.visible)visibility.dataset.invisible='';
      head.append(visibility);
      head.append(lockButton(!!layer.locked,'слой',locked=>this.queue('layerUpdate',{layer:{id:layer.id},layerProperties:{locked}})));
      const jump=action('link','Перейти к слою на карте',()=>this.openImages(layer));
      jump.classList.add('tree-image-link');head.append(jump);
    }else{
      const jump=action('link','Перейти к персонажам этажа',()=>this.openTokens(layer.floorId));
      jump.classList.add('tree-token-link');head.append(text('small','tree-token-count',''),jump);
    }
    const menus=[['Переименовать',rename],['На самый верх',()=>this.moveLayerZ(layer,true)],['В самый низ',()=>this.moveLayerZ(layer,false)]];
    if(layer.kind==='visual')menus.unshift(['Показать / скрыть',()=>this.queue('layerUpdate',{layer:{id:layer.id},layerProperties:{visible:!layer.visible}})],[layer.locked?'Разблокировать слой':'Заблокировать слой',()=>this.queue('layerUpdate',{layer:{id:layer.id},layerProperties:{locked:!layer.locked}})]);
    if(layer.kind==='visual')menus.push(null,['Удалить слой',()=>{if(confirm(`Удалить слой «${layer.name}»?`))this.queue('layerDelete',{layer:{id:layer.id}});}]);
    this.rowContext(head,menus,layer.kind==='visual'?{kind:'layer',id:layer.id}:null);section.append(head);
    if(layer.kind==='tokens'&&expanded)section.append(text('div','token-groups',''));
    if(layer.kind==='visual'&&expanded){
      const elements=Object.values(this.state.elements||{}).filter(e=>e.layerId===layer.id).sort((a,b)=>b.zOrder-a.zOrder||a.id.localeCompare(b.id));
      for(const el of elements)section.append(this.elementNode(el,selected));
    }return section;
  }
  renameLayer(layer,name){if(name)this.queue('layerUpdate',{layer:{id:layer.id},layerProperties:{name}});}
  elementNode(el,selected){const row=text('div','tree-row tree-element-row'+(el.id===selected?' selected':''),'');row.dataset.dropKind='image';row.dataset.elementId=el.id;row.dataset.layerId=el.layerId;row.dataset.floorId=el.floorId;this.elementRows.set(el.id,row);
    const interactive=isSceneObject(el);
    row.append(iconNode(interactive?'object':'image'));if(interactive)row.classList.add('tree-interactive-object');
    const name=text('span','tree-item-name',el.name||'Изображение');row.append(name);row.onclick=()=>{if(assetLocked(this.state,el))return;this.setFloor(el.floorId,true);this.selectElement(el.id);};row.onpointerdown=e=>{if(e.button===0&&!e.target.closest('button')){e.preventDefault();this.startDrag(e,'image',el.id);}};
    const visibility=action(el.visible?'eye':'eye-off',el.visible?'Скрыть изображение':'Показать изображение',()=>this.elementChange(el.id,{visible:!el.visible}));
    if(!el.visible)visibility.dataset.invisible='';
    row.append(visibility);
    row.append(lockButton(assetLocked(this.state,el),'изображение',locked=>this.elementChange(el.id,{locked})));
    this.rowContext(row,()=>this.imageMenuItems(this.state.elements[el.id]||el),{kind:'image',id:el.id});return row;
  }
  imageMenuItems(el){
    const interactive=isSceneObject(el),locked=assetLocked(this.state,el);
    return [
    [locked?'Разблокировать':'Заблокировать',()=>this.elementChange(el.id,{locked:!locked})],
    ['Свойства изображения',()=>this.selectElement(el.id,null,true),locked],null,
    ...(interactive?[['Настроить объект',()=>this.openObjectEditor(el.id)],['Отключить интерактивность',()=>this.elementChange(el.id,{interactive:false})]]:[['Сделать интерактивным объектом',()=>this.openObjectEditor(el.id,true)]]),...(el.interaction&&el.assetId?[['Сбросить интерактивность',()=>{if(confirm('Удалить характеристики и реакции объекта, сохранив изображение на сцене?'))this.elementChange(el.id,{removeInteraction:true});}]]:[]),null,['Показать / скрыть',()=>this.elementChange(el.id,{visible:!el.visible})],null,['Дублировать',()=>this.queue('elementCreate',{copyElementId:el.id,element:{name:`${el.name} копия`,transform:{...el.transform,x:el.transform.x+30,y:el.transform.y+30}}})],['Центрировать',()=>this.focusElement(el)],['На один уровень вперёд',()=>this.shiftElement(el,1)],['На один уровень назад',()=>this.shiftElement(el,-1)],['На передний план',()=>this.moveElementZ(el,true)],['На задний план',()=>this.moveElementZ(el,false)],null,['Удалить',()=>{this.queue('elementDelete',{element:{id:el.id}});}],...(interactive?[null,...this.objectActionMenuItems(el)]:[])];}
  showElementMenu(id,x,y){const el=this.state?.elements?.[id];if(el)this.menu(this.imageMenuItems(el),x,y,{kind:'image',id:el.id});}
  elementChange(id,properties){this.queue('elementUpdate',{element:{id},elementProperties:properties});}
  updateAlpha(kind,item){const input=prompt('Непрозрачность, %',Math.round(item.opacity*100));if(input===null)return;const value=Number(input);if(!input.trim()||!Number.isFinite(value)||value<0||value>100)return;if(kind==='layer')this.queue('layerUpdate',{layer:{id:item.id},layerProperties:{opacity:value/100}});else this.elementChange(item.id,{opacity:value/100});}
  startDrag(e,kind,id){this.cancelDrag();const label=kind==='image'?this.state.elements?.[id]?.name:kind==='token'?(this.state.tokenCatalog||this.state.tokens)?.[id]?.name:kind==='floor'?this.state.floors?.[id]?.name:this.state.layers?.[id]?.name;if(!label)return;this.drag={kind,id,x:e.clientX,y:e.clientY,startX:e.clientX,startY:e.clientY,started:false,ghost:null};}
  moveDrag(e){const d=this.drag;if(!d)return;d.x=e.clientX;d.y=e.clientY;if(!d.started){if(Math.hypot(d.x-d.startX,d.y-d.startY)<4)return;d.started=true;d.ghost=text('div','scene-drag-ghost',d.kind==='token'?'♟ '+(this.state.tokenCatalog||this.state.tokens)?.[d.id]?.name: d.kind==='image'?this.state.elements?.[d.id]?.name:d.kind==='floor'?this.state.floors?.[d.id]?.name:this.state.layers?.[d.id]?.name);document.body.append(d.ghost);if(d.kind==='layer')this.elements.tree.classList.add('tree-layer-dragging');this.scrollDrag();}
    d.ghost.style.transform=`translate(${d.x+15}px,${d.y+12}px)`;this.markDrop();}
  markDrop(){const d=this.drag;if(!d?.started)return;const el=document.elementFromPoint(d.x,d.y),row=el?.closest('[data-drop-kind]')||el?.closest('.tree-floor'),kind=row?.dataset.dropKind,floorId=row?.dataset.floorId;
    let target=null;if(row&&this.elements.tree.contains(row)&&floorId){
      const floor=this.floorSections.get(floorId),layerRow=el.closest('.tree-layer'),layer=this.state.layers[row.dataset.layerId||layerRow?.dataset.layerId];
      if(d.kind==='floor'&&floorId!==d.id)target={kind:'floor',id:floorId,row:floor};
      else if(d.kind==='layer'&&(this.state.layers[d.id]?.kind==='visual'||this.state.layers[d.id]?.floorId===floorId)){
        if(kind==='layer-slot')target={kind:'layer-slot',floorId,index:Number(row.dataset.layerIndex),row};
        else if(layer&&layerRow){const head=layerRow.querySelector('.tree-layer-row'),after=d.y>head.getBoundingClientRect().top+head.offsetHeight/2,index=Number(head.dataset.layerIndex)+(after?1:0),slot=layerRow.closest('.tree-floor-content')?.querySelector(`.tree-layer-drop-slot[data-layer-index="${index}"]`);if(slot)target={kind:'layer-slot',floorId,index,row:slot};}
        else if(floorId!==this.state.layers[d.id]?.floorId)target={kind:'layer-slot',floorId,index:0,row:floor};
      }else if(d.kind==='token'){
        const source=(this.state.tokenCatalog||this.state.tokens||{})[d.id];
        if(source&&floor&&floorId!==source.floorId)target={kind:'floor',id:floorId,row:floor};
      }else if(d.kind==='image'){
        const source=this.state.elements[d.id];
        if(source&&kind==='image')target={kind,id:row.dataset.elementId,row,after:d.y>row.getBoundingClientRect().top+row.offsetHeight/2};
        else if(source&&layerRow&&layer?.kind==='visual'&&layer.id!==source.layerId)target={kind:'layer',id:layer.id,row:layerRow};
        else if(source&&floor&&floorId!==source.floorId&&orderedLayers(this.state,floorId).some(l=>l.kind==='visual'))target={kind:'floor',id:floorId,row:floor};
      }
    }
    this.elements.tree.querySelectorAll('.tree-drop-target,.tree-drop-after,.tree-layer-drop-active').forEach(el=>el.classList.remove('tree-drop-target','tree-drop-after','tree-layer-drop-active'));
    if(target){target.row.classList.add(target.row.classList.contains('tree-layer-drop-slot')?'tree-layer-drop-active':'tree-drop-target');if(target.after)target.row.classList.add('tree-drop-after');}
    this.dragTarget=target;
    if(floorId&&floorId!==this.hoverFloor){clearTimeout(this.hoverTimer);this.hoverFloor=floorId;if(!this.expandedFloors.has(floorId))this.hoverTimer=setTimeout(()=>{if(!this.drag)return;this.expandedFloors.add(floorId);this.rebuild();requestAnimationFrame(()=>this.markDrop());},400);}else if(!floorId){clearTimeout(this.hoverTimer);this.hoverFloor='';}
  }
  scrollDrag(){if(!this.drag?.started)return;const box=this.elements.tree.getBoundingClientRect(),d=this.drag;
    if(d.x>=box.left-40&&d.x<=box.right+40){const zone=45;let speed=0;if(d.y<box.top+zone)speed=-Math.min(24,Math.max(0,(box.top+zone-d.y)*.45));else if(d.y>box.bottom-zone)speed=Math.min(24,Math.max(0,(d.y-(box.bottom-zone))*.45));if(speed){const previous=this.elements.tree.scrollTop;this.elements.tree.scrollTop+=speed;if(this.elements.tree.scrollTop!==previous)this.markDrop();}}
    this.scrollFrame=requestAnimationFrame(()=>this.scrollDrag());
  }
  endDrag(event){const d=this.drag;if(!d)return;if(d.started&&event){d.x=event.clientX;d.y=event.clientY;this.markDrop();}const t=this.dragTarget;this.cancelDrag();if(!d.started||!t||t.id===d.id)return;
    if(d.kind==='floor'){this.queue('floorUpdate',{floor:{id:d.id},floorProperties:{swapWith:t.id}});}
    else if(d.kind==='layer'&&t.kind==='layer-slot'){this.reorderLayerAt(d.id,t.floorId,t.index);}
    else if(d.kind==='token'&&t.kind==='floor'){this.queue('properties',{token:{id:d.id},properties:{floorId:t.id}});}
    else if(d.kind==='image'){
      const move=layer=>this.moveElementToLayer(d.id,layer);
      if(t.kind==='image'){const other=this.state.elements[t.id];if(other)this.dropElement(d.id,other,t.after);}
      else if(t.kind==='layer')move(this.state.layers[t.id]);
      else if(t.kind==='floor'){
        const layers=orderedLayers(this.state,t.id).filter(l=>l.kind==='visual');
        if(layers.length===1)move(layers[0]);else if(layers.length>1)this.menu(layers.map(l=>[l.name,()=>move(l)]),d.x,d.y);
      }
    }
  }
  cancelDrag(){clearTimeout(this.hoverTimer);this.hoverTimer=null;this.hoverFloor='';cancelAnimationFrame(this.scrollFrame);this.scrollFrame=0;this.drag?.ghost?.remove();this.drag=null;this.dragTarget=null;this.elements.tree.classList.remove('tree-layer-dragging');this.elements.tree.querySelectorAll('.tree-drop-target,.tree-drop-after,.tree-layer-drop-active').forEach(el=>el.classList.remove('tree-drop-target','tree-drop-after','tree-layer-drop-active'));}
  moveElementToLayer(id,layer){const element=this.state.elements?.[id];if(!element||layer?.kind!=='visual')return;const zOrder=Math.max(-1,...Object.values(this.state.elements).filter(e=>e.layerId===layer.id).map(e=>e.zOrder))+1;this.elementChange(id,{floorId:layer.floorId,layerId:layer.id,zOrder});this.setFloor(layer.floorId);}
  dropElement(id,target,after=false){
    if(!this.state.elements?.[id]||id===target.id)return;
    const edit={operation:'elementInsert',id,floorId:target.floorId,layerId:target.layerId,targetId:target.id,after};
    if(this.queue('editorElements',{editorElements:[edit]}))this.setFloor(target.floorId);
  }
  reorderLayerAt(id,floorId,slotIndex){const layer=this.state.layers[id];if(!layer||layer.kind==='tokens'&&layer.floorId!==floorId)return;const displayed=[...orderedLayers(this.state,floorId)].reverse(),sourceIndex=displayed.findIndex(item=>item.id===id);const index=Math.max(0,Math.min(displayed.length-(sourceIndex>=0?1:0),slotIndex-(sourceIndex>=0&&slotIndex>sourceIndex?1:0)));if(sourceIndex===index&&layer.floorId===floorId)return;this.queue('layerUpdate',{layer:{id},layerProperties:{floorId,slot:index}});}
  shiftFloor(floor,direction){const list=orderedFloors(this.state),other=list[list.findIndex(f=>f.id===floor.id)+direction];if(other)this.queue('floorUpdate',{floor:{id:floor.id},floorProperties:{swapWith:other.id}});}
  moveLayerZ(layer,front){const list=orderedLayers(this.state,layer.floorId),newOrder=front?Math.max(...list.map(l=>l.order))+1:Math.min(...list.map(l=>l.order))-1;this.queue('layerUpdate',{layer:{id:layer.id},layerProperties:{order:newOrder}});}
  shiftElement(element,direction){const list=Object.values(this.state.elements).filter(e=>e.layerId===element.layerId).sort((a,b)=>a.zOrder-b.zOrder||a.id.localeCompare(b.id)),index=list.findIndex(e=>e.id===element.id),other=list[index+direction];if(!other)return;this.elementChange(element.id,{zOrder:other.zOrder});this.elementChange(other.id,{zOrder:element.zOrder});}
  moveElementZ(element,front){const list=Object.values(this.state.elements).filter(e=>e.layerId===element.layerId),zOrder=front?Math.max(...list.map(e=>e.zOrder))+1:Math.min(...list.map(e=>e.zOrder))-1;this.elementChange(element.id,{zOrder});}
}
function iconNode(name){const el=document.createElement('span');el.className='tree-symbol';el.innerHTML=icon(name);return el;}
