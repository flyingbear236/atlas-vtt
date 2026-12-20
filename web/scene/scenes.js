import {queueHistory} from '../map/editor-history.js';

export function needsActiveTokenRequest(token,focus,confirmedTokenID,confirmedFloorID,pending){return !!focus||!!pending||token?.id!==confirmedTokenID||token?.floorId!==confirmedFloorID;}

export function cameraCenter({x,y,scale},{w,h}){
  return {cx:x+w/(2*scale),cy:y+h/(2*scale),scale};
}

export function cameraFromCenter({cx,cy,scale},{w,h}){
  return {x:cx-w/(2*scale),y:cy-h/(2*scale),scale};
}

export class ScenesRuntime {
  constructor(elements,{open,home,queue}) {
    this.elements=elements;this.open=open;this.home=home;this.queue=queue;this.campaign=null;this.pending=0;this.connected=false;this.slow=false;this.refreshStatus();
    elements.homeAdd.onclick=()=>this.create();
    elements.back.onclick=elements.campaignScenes.onclick=()=>this.home();
  }

  setPending(count){if(this.pending!==count){this.pending=count;this.refreshStatus();}}
  setConnected(connected){this.connected=connected;this.slow=false;this.refreshStatus();}
  setSlow(){this.slow=true;this.refreshStatus();}
  refreshStatus(){const {status,empty,homeAdd}=this.elements;if(!status)return;const loaded=!!this.campaign;const text=this.slow?'Сервер долго не присылает список сцен. Подробности в диагностике.':this.pending?`Создание сцен: ожидают подтверждения (${this.pending})${this.connected?'':' · нет связи'}`:!loaded?(this.connected?'Загрузка сцен…':'Подключение… Загрузка сцен…'):!this.connected?'Нет связи. Показан последний полученный список сцен.':'';status.textContent=text;status.hidden=!text;empty.hidden=!loaded||!!this.pending||!!this.campaign?.scenes?.length;homeAdd.disabled=!loaded;}
  create(){const name=prompt('Название новой сцены','Новая сцена')?.trim();if(name)this.queue('sceneCreate',{sceneName:name});}
  rename(scene){if(!scene)return;const name=prompt('Название сцены',scene.name)?.trim();if(name)this.queue('sceneUpdate',{sceneId:scene.id,sceneName:name});}
  remove(scene){if(scene&&confirm(`Удалить сцену «${scene.name}»?`))this.queue('sceneDelete',{sceneId:scene.id});}

  update(campaign) {
    this.campaign=campaign;this.connected=true;this.slow=false;
    const {cards,campaignName}=this.elements;
    campaignName.textContent=campaign.name;
    cards.replaceChildren();
    for(const scene of campaign.scenes||[])cards.append(this.card(scene,!!(campaign.you.gm||campaign.you.role==='gm')));
    for(const history of campaign.editorCatalog||[]){
      const direction=history.undo?'undo':'redo',entry=history[direction];
      const button=document.createElement('button');
      button.textContent='Восстановить · '+entry.label;
      button.title=entry.reason||entry.author;
      button.disabled=!!entry.reason;
      button.onclick=()=>queueHistory(this.queue,history,direction,true);
      cards.append(button);
    }
    this.refreshStatus();
    document.querySelectorAll('.player-only').forEach(element=>element.hidden=!!(campaign.you.gm||campaign.you.role==='gm'));
  }

  card(scene,isGM) {
    const card=document.createElement('article');card.className='scene-card '+(scene.published?'published':'gm-only');card.dataset.sceneId=scene.id;
    const status=document.createElement('span');status.className='scene-status';status.textContent=scene.published?'Опубликована':'Только GM';
    const name=document.createElement('h2');name.textContent=scene.name;
    const open=document.createElement('button');open.className='primary';open.textContent='Открыть сцену';open.onclick=()=>this.open(scene.id);
    card.append(status,name,open);
    if(isGM){
      const controls=document.createElement('div');controls.className='scene-card-controls';
      const rename=document.createElement('button');rename.className='subtle';rename.textContent='Переименовать';rename.onclick=()=>this.rename(scene);
      const publish=document.createElement('button');publish.className='subtle';publish.textContent=scene.published?'Скрыть от игроков':'Опубликовать';publish.onclick=()=>this.queue('sceneUpdate',{sceneId:scene.id,published:!scene.published});
      const remove=document.createElement('button');remove.className='danger';remove.textContent='Удалить';remove.onclick=()=>this.remove(scene);
      controls.append(rename,publish,remove);card.append(controls);
    }
    return card;
  }

  showHome(){
    const {home,workspace,sceneLocation,sceneMenu,campaignMenu,campaignScenes,campaignMembers,sceneTabs}=this.elements;
    const focused=document.activeElement;
    home.hidden=false;workspace.hidden=true;sceneLocation.hidden=true;sceneMenu.open=false;
    campaignScenes.hidden=campaignMembers.hidden=sceneTabs.hidden=true;
    if(sceneLocation.contains(focused)||workspace.contains(focused)||focused===campaignScenes||focused===campaignMembers)campaignMenu.querySelector('summary').focus();
  }
  showScene(scene){
    const {home,workspace,sceneLocation,campaignScenes,campaignMembers,sceneTabs}=this.elements;
    home.hidden=true;workspace.hidden=false;sceneLocation.hidden=false;
    campaignScenes.hidden=campaignMembers.hidden=sceneTabs.hidden=false;
    this.renderSceneMenu(scene);
  }
  renderSceneMenu(scene){
    const scenes=this.campaign?.scenes;
    if(this.menuSceneId===scene.id&&this.menuSceneName===scene.name&&this.menuScenes===scenes)return;
    this.menuSceneId=scene.id;this.menuSceneName=scene.name;this.menuScenes=scenes;
    const {sceneMenu,sceneMenuList,sceneName,staticSceneName}=this.elements;
    const alternatives=(scenes||[]).filter(item=>item.id!==scene.id);
    const focused=document.activeElement;
    sceneName.textContent=staticSceneName.textContent=scene.name;
    sceneMenu.hidden=!alternatives.length;staticSceneName.hidden=!!alternatives.length;
    if(sceneMenu.hidden){
      sceneMenu.open=false;
      if(sceneMenu.contains(focused))this.elements.campaignMenu.querySelector('summary').focus();
    }else if(sceneMenuList.contains(focused))sceneMenu.querySelector('summary').focus();
    const choices=document.createDocumentFragment();
    for(const item of alternatives){
      const button=document.createElement('button');button.type='button';button.textContent=item.name;
      button.onclick=()=>this.open(item.id);
      choices.append(button);
    }
    sceneMenuList.replaceChildren(choices);
  }
}
