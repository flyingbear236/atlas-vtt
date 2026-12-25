import {queueHistory} from '../map/editor-history.js';
import {bindShelf, closeMenu, coverMarkup, escapeHTML, loadLegacyCover, openDialog} from '../session/lobby-ui.js';

export function needsActiveTokenRequest(token,focus,confirmedTokenID,confirmedFloorID,pending){return !!focus||!!pending||token?.id!==confirmedTokenID||token?.floorId!==confirmedFloorID;}

export function cameraCenter({x,y,scale},{w,h}){
  return {cx:x+w/(2*scale),cy:y+h/(2*scale),scale};
}

export function cameraFromCenter({cx,cy,scale},{w,h}){
  return {x:cx-w/(2*scale),y:cy-h/(2*scale),scale};
}

export function simulationStatus(simulation,id){
  const sc=simulation?.scenes?.[id];
  if(!sc)return null;
  const reasons=[];
  if(simulation.paused)reasons.push(simulation.settings.activity==='members'?'Нет участников в кампании':'Нет ведущего');
  if(sc.empty)reasons.push('На сцене нет участников');
  if(sc.combat)reasons.push('Пошаговый режим');
  if(sc.background&&simulation.settings.scope!=='all')reasons.push('Разрешена фоновая симуляция');
  return {symbol:!sc.active?'Ⅱ':sc.combat?'⚔':sc.background&&simulation.settings.scope!=='all'?'◷':'▶',
   title:[sc.active?'Симуляция активна':'Симуляция приостановлена',...reasons].join(' · ')};
}

export class ScenesRuntime {
  constructor(elements,{open,home,queue,edit,access,changed}) {
    this.elements=elements;this.open=open;this.home=home;this.queue=queue;this.edit=edit;this.changed=changed;this.campaign=null;this.pending=0;this.connected=false;this.slow=false;
    this.shelf=bindShelf({
      tools:elements.tools,root:elements.cards,scene:true,
      open:scene=>this.open(scene.id),
      menu:scene=>this.menu(scene,access),
      coverOptions:scene=>({session:access()?.session,scene:scene.id,key:access()?.key}),
      emptyText:gm=>['Сцен пока нет',gm?'Создайте первую сцену для кампании.':'Ведущий пока не опубликовал сцены.'],
      extra:(root, filtered)=>{
        this.refreshSimulation();
        if(filtered)return;
        for(const history of this.campaign?.editorCatalog||[]){
          if(root.firstElementChild?.classList.contains('empty'))root.firstElementChild.remove();
          const direction=history.undo?'undo':'redo',entry=history[direction];
          const button=document.createElement('button');
          button.textContent='Восстановить · '+entry.label;
          button.title=entry.reason||entry.author;
          button.disabled=!!entry.reason;
          button.onclick=()=>queueHistory(this.queue,history,direction,true);
          root.append(button);
        }
      },
    });
    this.refreshStatus();
    elements.homeAdd.onclick=()=>this.edit();
    elements.campaignScenes.onclick=()=>this.home();
    document.addEventListener('keydown',event=>{
      if(elements.home.hidden||elements.home.closest('#app').hidden||document.querySelector('dialog[open],#atlasMenu:not([hidden])')||event.target.matches?.('input,textarea,select,[contenteditable]'))return;
      if(event.key==='/'){event.preventDefault();this.shelf.focus();}
      if(event.key==='Escape')document.getElementById('atlasSceneBack').click();
    });
  }

  setPending(count){if(this.pending!==count){this.pending=count;this.refreshStatus();}}
  setConnected(connected){this.connected=connected;this.slow=false;this.refreshStatus();}
  setSlow(){this.slow=true;this.refreshStatus();}
  refreshStatus(){const {status,homeAdd,cards}=this.elements;const loaded=!!this.campaign;const text=this.slow?'Сервер долго не присылает список сцен. Подробности в диагностике.':this.pending?`Создание сцен: ожидают подтверждения (${this.pending})${this.connected?'':' · нет связи'}`:!loaded?(this.connected?'Загрузка сцен…':'Подключение… Загрузка сцен…'):!this.connected?'Нет связи. Показан последний полученный список сцен.':'';status.textContent=text;status.hidden=!text;cards.hidden=!loaded;homeAdd.disabled=!loaded;}

  update(campaign) {
    this.campaign=campaign;this.connected=true;this.slow=false;
    const {campaignName}=this.elements;
    campaignName.textContent=campaign.name;
    this.shelf.update(campaign.scenes||[],this.isGM());
    this.changed(campaign);
    this.refreshStatus();
    document.querySelectorAll('.player-only').forEach(element=>element.hidden=!!(campaign.you.gm||campaign.you.role==='gm'));
  }

  refreshSimulation(){
    const {cards,sceneMenuList}=this.elements;
    for(const node of [...cards.querySelectorAll('[data-scene-id]'),...sceneMenuList.querySelectorAll('[data-scene-id]')]){
      const view=simulationStatus(this.campaign?.simulation,node.dataset.sceneId);
      const old=node.querySelector('.simulation-icon');
      if(!view){old?.remove();continue;}
      const icon=old||document.createElement('span');
      icon.className='simulation-icon';
      icon.textContent=view.symbol;
      icon.title=view.title;
      icon.setAttribute('aria-label',view.title);
      if(!old)(node.querySelector('.meta')||node).append(icon);
    }
  }

  isGM(){
    return !!(this.campaign?.you.gm||this.campaign?.you.role==='gm');
  }

  preview(scene,access){
    let release=()=>{};
    openDialog(scene.name,`<div class="screenArt">${coverMarkup(scene.cover,{session:access.session,scene:scene.id,key:access.key})}</div>
      <p class="muted">${escapeHTML(this.campaign.name)} · Предпросмотр сцены</p>`,{
      submit:'Открыть сцену',cancel:'К выбору сцены',wide:true,
      ready:form=>{release=loadLegacyCover(form,access.key);},
      close:()=>release(),
      onSubmit:()=>this.open(scene.id),
    });
  }

  menu(scene,access){
    const preview=['eye','Предпросмотр сцены',()=>this.preview(scene,access())];
    if(!this.isGM())return [preview];
    return [preview,
      ['edit','Настройки сцены',()=>this.edit(scene)],
      [scene.published?'lock':'eye',scene.published?'Скрыть от игроков':'Опубликовать',()=>this.queue('sceneUpdate',{sceneId:scene.id,published:!scene.published})],
      ['trash','Удалить сцену',()=>openDialog('Удалить сцену?',`<p>Сцена «${escapeHTML(scene.name)}» будет удалена.</p>`,{
        submit:'Удалить',danger:true,onSubmit:()=>this.queue('sceneDelete',{sceneId:scene.id}),
      }),'danger'],
    ];
  }

  showHome(){
    const {home,workspace,sceneLocation,sceneMenu,campaignMenu,campaignScenes,campaignMembers,sceneTabs}=this.elements;
    const focused=document.activeElement;
    home.hidden=false;home.closest('#app').classList.add('atlas-home-open');workspace.hidden=true;sceneLocation.hidden=true;sceneMenu.open=false;
    if(this.campaign&&!home.closest('#app').hidden)document.title=`${this.campaign.name} · ATLAS`;
    campaignScenes.hidden=campaignMembers.hidden=sceneTabs.hidden=true;
    if(sceneLocation.contains(focused)||workspace.contains(focused)||focused===campaignScenes||focused===campaignMembers)home.querySelector('header button')?.focus();
  }
  showScene(scene){
    const {home,workspace,sceneLocation,campaignScenes,campaignMembers,sceneTabs}=this.elements;
    closeMenu();home.hidden=true;home.closest('#app').classList.remove('atlas-home-open');workspace.hidden=false;sceneLocation.hidden=false;
    if(!home.closest('#app').hidden)document.title=`${scene.name} · ATLAS`;
    campaignScenes.hidden=campaignMembers.hidden=sceneTabs.hidden=false;
    this.renderSceneMenu(scene);
  }
  renderSceneMenu(scene){
    const scenes=this.campaign?.scenes;
    if(this.menuSceneId===scene.id&&this.menuScenes===scenes)return;
    this.menuSceneId=scene.id;this.menuScenes=scenes;
    const {sceneMenu,sceneMenuList}=this.elements;
    const alternatives=(scenes||[]).filter(item=>item.id!==scene.id);
    const focused=document.activeElement;
    sceneMenu.hidden=!alternatives.length;
    if(sceneMenu.hidden){
      sceneMenu.open=false;
      if(sceneMenu.contains(focused))this.elements.campaignMenu.querySelector('summary').focus();
    }else if(sceneMenuList.contains(focused))sceneMenu.querySelector('summary').focus();
    const choices=document.createDocumentFragment();
    for(const item of alternatives){
      const button=document.createElement('button');button.type='button';button.textContent=item.name;button.dataset.sceneId=item.id;
      button.onclick=()=>this.open(item.id);
      choices.append(button);
    }
    sceneMenuList.replaceChildren(choices);this.refreshSimulation();
  }
}
