import {humanTargetName} from '../rules/ruleset-presentation.js';
import {catalogActionRules,catalogActionSource,catalogDefinitionFields,catalogFullPath} from '../rules/stat-catalog.js';
import {actionFormulaPreviews,actionPreviewForSource,visibleActionPhases} from './action-preview-index.js';
import {reactionCardModel} from './reaction-card.js';

export function itemActionPresentation(snapshot, actionId, sourceId) {
 return snapshot?.itemDetails?.[sourceId]?.actionUI?.[actionId];
}

// The catalogue and the floating inspector consume the same model and DOM.
export function actionReferenceModel(definition,group=null){
 const fields=catalogDefinitionFields(definition);
 return {
  name:definition?.name||fields.name||definition?.id||'Действие',
  id:catalogFullPath(definition?.id,'action'),
  description:fields.description||definition?.description||'',
  group:group?.id?{id:catalogFullPath(group.id,'action'),name:group.name||''}:null,
  source:catalogActionSource(definition),
  rules:catalogActionRules(definition)
 };
}

function referencePreview(snapshot,id,sourceID){
 return snapshot?(sourceID===null?actionFormulaPreviews(snapshot,id)[0]:actionPreviewForSource(snapshot,id,sourceID)):undefined;
}
export function renderActionReference(definition,group=null,detailed=true,snapshot=null,sourceID=null){
 const data=actionReferenceModel(definition,group);
 const presentation=itemActionPresentation(snapshot,definition?.id,sourceID);
 if(presentation?.name)data.name=presentation.name;
 if(presentation?.description)data.description=presentation.description;
 const root=document.createElement('div');root.className='action-reference-content';
 const heading=document.createElement('h3');heading.textContent=data.name;
 const path=document.createElement('p');path.className='action-reference-id';path.textContent=data.id;
 root.append(heading);if(detailed)root.append(path);
 const info=document.createElement('div');info.className='action-reference-info';root.append(info);
 if(data.group){
  const affiliation=document.createElement('div');affiliation.className='action-reference-group';
  affiliation.append(document.createTextNode('Группа действий'));
  const id=document.createElement('strong');id.textContent=data.group.id;if(detailed||!data.group.name)affiliation.append(id);
  if(data.group.name){const name=document.createElement('span');name.textContent=data.group.name;affiliation.append(name);}
  info.append(affiliation);
 }
 if(data.description){const description=document.createElement('p');description.className='action-reference-description';description.textContent=data.description;info.append(description);}
 const preview=referencePreview(snapshot,definition?.id,sourceID),fields=catalogDefinitionFields(definition),rule=fields.reaction;
 if(rule&&preview?.reactionQuotes?.length){
  const heading=document.createElement('h4');heading.textContent='Подготовленная реакция';info.append(heading);
  const quotes=preview.reactionQuotes,options={rule,quotes,statDefinitions:snapshot.statDefinitions,executionOverride:!fields.modes&&Object.hasOwn(snapshot.combatCostOverrides||{},definition.id)?'По настройкам кампании':undefined};
  const details=document.createElement('p');details.className='action-reference-description';details.textContent=reactionCardModel(options).detail.replaceAll('\n',' · ');info.append(details);
  const table=document.createElement('div');table.className='reaction-reference-quotes';
  for(const quote of quotes){
   const m=reactionCardModel({...options,radius:quote.radius});
   const row=document.createElement('div');row.className='reaction-reference-quote';
   const radius=document.createElement('strong');radius.textContent=m.geometry;
   const result=document.createElement('span');result.textContent=m.metrics.map(v=>`${v.label}: ${v.text}`).join(' · ');result.title=m.metrics.map(v=>v.detail).join('\n\n');
   const costs=document.createElement('small');costs.textContent=`Подготовка ${m.preparation} · Реакция ${m.execution}`;costs.title=[m.preparationDetail,m.executionDetail].join('\n');
   row.append(radius);if(result.textContent)row.append(result);row.append(costs);table.append(row);
  }
  info.append(table);
 }
 const phases=visibleActionPhases(preview?.phases);
 if(phases.length){
  const title=document.createElement('h4');title.textContent='Этапы';info.append(title);
  const list=document.createElement('ul');list.className='action-reference-phases';
  for(const phase of phases){
   const row=document.createElement('li');
   const name=document.createElement('strong');name.textContent=phase.name;row.append(name);
   const details=[phase.conditional?'Условный этап.':'',phase.description].filter(Boolean).join(' ');
   if(details){const description=document.createElement('div');description.textContent=details;row.append(description);}
   list.append(row);
  }
  info.append(list);
 }
 if(!detailed){
  const targets=[...new Set(data.rules.filter(rule=>/(^|\.)apply(?:\.\d+)?\.path$/.test(rule.path)).map(rule=>humanTargetName(rule.value,snapshot)))];
  if(targets.length){const title=document.createElement('h4');title.textContent='Влияет на';info.append(title);for(const target of targets){const row=document.createElement('p');row.textContent=target;info.append(row);}}
  return root;
 }
 if(data.source){
  const title=document.createElement('h4');title.textContent='Полное определение действия';info.append(title);
  const pre=document.createElement('pre');pre.className='action-reference-source';
  const code=document.createElement('code');code.textContent=`[${data.id}]\n${data.source}`;pre.append(code);info.append(pre);
 }
 if(data.rules.length){
  const title=document.createElement('h4');title.textContent='Формулы и условия действия';info.append(title);
  for(const rule of data.rules){
   const row=document.createElement('div');row.className='action-reference-rule';
   const name=document.createElement('span');name.textContent=rule.path;
   const code=document.createElement('code');code.textContent=rule.value;
   row.append(name,code);info.append(row);
  }
 }
 return root;
}

export class ActionReferencePanel{
 constructor({detailed=()=>true,editDefinition=null}={}){
  this.editDefinition=editDefinition;
  this.detailed=detailed;this.openId='';this.characterId='';this.registryRevision=-1;this.sourceID=null;this.quoteSignature='';
  this.host=document.createElement('aside');this.host.className='action-reference-shell';
  this.host.hidden=true;this.host.setAttribute('aria-label','Справочник действия');
  const close=document.createElement('button');close.type='button';close.className='action-reference-close';
  close.textContent='×';close.title='Закрыть справочник';close.setAttribute('aria-label','Закрыть справочник');
  close.onclick=()=>this.close();
  this.card=document.createElement('div');this.card.className='action-reference-card';
  this.host.append(close,this.card);document.body.append(this.host);
  window.addEventListener('resize',()=>this.position());
 }
 open(snapshot,definition,group,sourceID=null){
  if(!snapshot?.characterId||!definition?.id)return false;
  this.characterId=snapshot.characterId;this.openId=definition.id;this.registryRevision=snapshot.registryRevision;this.sourceID=sourceID;
  this.render(definition,group,snapshot);this.host.hidden=false;this.position();return true;
 }
 render(definition,group,snapshot){
  const note=document.createElement('div');note.className='action-reference-note';
  note.textContent=this.detailed()?'Справочник действия · данные из рулсета':'Справочник действия';
  this.quoteSignature=JSON.stringify(referencePreview(snapshot,definition.id,this.sourceID)?.reactionQuotes||[]);
  this.card.replaceChildren(note,renderActionReference(definition,group,this.detailed(),snapshot,this.sourceID));
  if(this.editDefinition&&definition.v04&&snapshot.permissions?.manage&&this.detailed()){const edit=document.createElement('button');edit.type='button';edit.className='subtle';edit.textContent='Редактировать действие в рулсете';edit.onclick=()=>this.editDefinition(definition.id);this.card.prepend(edit);}
 }
 refresh(snapshot,definition,group){
  if(this.host.hidden)return;
  if(!snapshot||snapshot.characterId!==this.characterId||!definition){this.close();return;}
  if(snapshot.registryRevision!==this.registryRevision||this.quoteSignature!==JSON.stringify(referencePreview(snapshot,definition.id,this.sourceID)?.reactionQuotes||[])){
   const scroll=this.card.scrollTop;this.registryRevision=snapshot.registryRevision;
   this.render(definition,group,snapshot);this.card.scrollTop=scroll;
  }
  this.position();
 }
 close(){this.host.hidden=true;this.openId='';this.characterId='';this.sourceID=null;this.quoteSignature='';this.card.replaceChildren();}
 position(){
  if(this.host.hidden)return;
  const inspector=document.querySelector('.inspector');const rect=inspector?.getBoundingClientRect();
  const width=Math.min(this.maxWidth||555,Math.max(1,window.innerWidth-32));
  this.host.style.width=`${width}px`;
  const left=rect&&rect.left-width-12>=12?rect.left-width-12:Math.max(12,(window.innerWidth-width)/2);
  this.host.style.left=`${left}px`;
  this.host.style.top=`${Math.max(28,Math.min(95,window.innerHeight*0.1))}px`;
 }
}
