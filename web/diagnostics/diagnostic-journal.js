// Technical metadata only. Never record request bodies, messages, credentials,
// URLs, names, character data or arbitrary exception messages/stacks.
const levels={trace:0,debug:1,info:2,warn:3,error:4,off:5};
const knownOperations=new Set(['sceneCreate','sceneUpdate','sceneDelete','memberUpdate','transitionCreate','transitionUpdate','transitionDelete','transitionVisibility','move','final','visionDirection','visionDirectionPreview','properties','create','delete','roll','actionExecute','resourceOverlayConfigSet','sync','subscribe','view','playerPreview','activeToken','playerDetails','characterWatch','characterUnwatch','characterHover','objectHover','actionTargets','actionHistoryPage','characterStatTrace','elementCreate','elementUpdate','elementDelete','elementPreview','elementTransform','floorCreate','floorUpdate','floorDelete','layerCreate','layerUpdate','layerDelete','assetRetention','addWalkableRect','subtractWalkableRect','moveWalkableComponent','deleteWalkableComponent','setWalkableMode','setRenderBounds','clearRenderBounds','characterCreate','characterLink','characterSetPersistent','characterNameSet','characterStatSet','characterStatReset','characterResourceCurrentSet','characterResourceCurrentReset','characterResourceInitialSet','characterResourceAdd','characterParameterAdd','characterParameterRemove','characterAvatarSet','characterAvatarReset','characterActionAdd','characterActionRemove','characterEdit','characterItemEquip','characterItemAdd','characterItemCreate','characterTraceEdit','definitionCreate','definitionUpdate','definitionDuplicate','definitionDelete','elementFixRotation']);
// Other commands are recorded with their stream/sequence even if their type is not listed.
export function operationName(value){return knownOperations.has(value)?value:'other';}
const safeID=value=>typeof value==='string'&&/^[a-f0-9-]{1,80}$/i.test(value)?value:undefined;
const numericFields=new Set(['seq','revision','delivery','expected','scenes','pending','duration_ms','bytes','code','line','column','radius_a','radius_b','attempt','width','height','rotation','x','y','before_x','before_y','before_width','before_height','before_rotation','count','changes','messages','skipped','steps','effects','reads','registry_revision','character_revision','action_revision','campaign_revision','character_sequence','base_sequence','old_revision','new_revision','schema','fog_tiles','fog_patches','fog_age_ms','fog_rejected','fog_deferred','asset_failures','elements','observers']);
const idFields=new Set(['client','campaign','scene','transition','element','token','character','actor','target_character','target_element','floor','layer','asset','execution','item','source_id']);
const flagFields=new Set(['rejected','initial','online','success','replayed','has_roll','has_reaction','moved','truncated','preview','changed','published','fog','region','socket_open','public_geometry']);
const errorTypes=new Set(['Error','TypeError','RangeError','ReferenceError','SyntaxError','DOMException','AbortError','QuotaExceededError','SecurityError','NetworkError','NotAllowedError','InvalidStateError','DataError','UnknownError','NotFoundError','EvalError','URIError','AggregateError','EncodingError','NotSupportedError']);
export const diagnosticSubsystems=['campaign','scene','map','action','character','ruleset','media','asset','library','dice','storage','sync','command','frontend','network','object','chat','other'];
const safeCode=value=>typeof value==='string'&&/^[a-zA-Z][a-zA-Z0-9_.-]{0,79}$/.test(value)?value:undefined;
// Only the server's diagnosticReason (classified from the already-visible
// protocol error) is allowed in server_reason. Never pass msg.error or .message.
export function serverReason(value){return typeof value==='string'&&value.length<=240&&!/[\u0000-\u001f\u007f]/.test(value)?value:undefined;}
// Read a single same-origin script location, never the message, URL or free-form stack.
export function scriptLocation(url){
 try{
  const u=new URL(url,globalThis.location?.href);
  if(u.origin!==globalThis.location?.origin)return;
  const name=u.pathname.split('/').pop();
  if(/^[a-z][a-z0-9-]{0,80}\.js$/.test(name))return name;
 }catch{}
}
export function stackLocation(error){
 if(typeof error?.stack!=='string')return {};
 let fallback;
 for(const frame of error.stack.slice(0,8192).split('\n')){
  const match=frame.match(/^(?:\s*at\s+(?:.*?[( ])?|[^@\s]*@)(https?:\/\/[^\s)]+):([0-9]+):([0-9]+)\)?\s*$/);
  if(!match)continue;
  const source=scriptLocation(match[1]);
  if(!source)continue;
  const site={source,line:Number(match[2]),column:Number(match[3])};
  if(source!=='diagnostic-journal.js'&&source!=='diagnostic-console.js')return site;
  fallback??=site;
 }
 return fallback||{};
}
export function failureMetadata(error){
 const message=typeof error?.message==='string'?error.message.slice(0,512):'';
 let reason='exception';
 if(/Cannot (read|set) properties of (undefined|null)|is null|is undefined/.test(message))reason='null_reference';
 else if(/is not a function/.test(message))reason='not_a_function';
 else if(/is not defined/.test(message))reason='undefined_identifier';
 else if(/Failed to fetch|NetworkError|Load failed/.test(message))reason='network_failure';
 else if(error?.name==='QuotaExceededError')reason='storage_quota';
 else if(error?.name==='SecurityError'||error?.name==='NotAllowedError')reason='permission_denied';
 else if(error?.name==='AbortError')reason='aborted';
 else if(error?.name==='EncodingError'||/decode|decoding/i.test(message))reason='decode_failed';
 else if(error?.name==='SyntaxError')reason='invalid_syntax';
 else if(error?.name==='RangeError')reason='invalid_range';
 return {error_type:error?.name,reason,...stackLocation(error)};
}
function operationSubsystem(operation){
 if(operation==='actionExecute'||operation==='actionTargets'||operation==='actionHistoryPage')return 'action';
 if(operation==='roll')return 'dice';
 if(operation?.startsWith('character'))return 'character';
 if(operation?.startsWith('definition')||operation==='resourceOverlayConfigSet')return 'ruleset';
 if(operation?.startsWith('scene')||operation==='memberUpdate')return 'campaign';
 if(operation==='elementFixRotation'||operation==='assetRetention')return 'media';
 if(knownOperations.has(operation)&&!['sync','view','subscribe','playerPreview','activeToken','playerDetails','objectHover'].includes(operation))return 'map';
 return 'command';
}
export function eventSubsystem(event,fields={}){
 if(diagnosticSubsystems.includes(fields.subsystem))return fields.subsystem;
 const prefix=event.split('.',1)[0];
 if(prefix==='command'||prefix==='operation')return operationSubsystem(fields.operation);
 if(['transition','token','element','gesture','geometry','layer','floor'].includes(prefix))return 'map';
 if(prefix==='websocket'||prefix==='http'||prefix==='protocol')return 'network';
 if(prefix==='outbox'||prefix==='cache')return 'storage';
 return diagnosticSubsystems.includes(prefix)?prefix:'other';
}
function clean(fields){const result={};for(const [key,value] of Object.entries(fields||{})){
 if(numericFields.has(key)&&Number.isFinite(value))result[key]=value;
 else if(idFields.has(key)){const id=safeID(value);if(id!==undefined)result[key]=id;}
 else if(flagFields.has(key)&&typeof value==='boolean')result[key]=value;
 else if(key==='operation')result[key]=operationName(value);
 else if(key==='error_type')result[key]=errorTypes.has(value)?value:'unknown';
 else if(key==='subsystem'&&diagnosticSubsystems.includes(value))result[key]=value;
 else if(key==='source'&&typeof value==='string'&&/^[a-z][a-z0-9-]{0,80}\.js$/.test(value))result[key]=value;
 else if(key==='server_reason'){const reason=serverReason(value);if(reason!==undefined)result[key]=reason;}
 else if(key==='browser_version'&&typeof value==='string'&&/^[0-9.]{1,40}$/.test(value))result[key]=value;
 else if(['reason','error_code','stage','outcome','mode','role','browser','browser_version','os','action','definition','stat','persistence','kind','status','capture','level'].includes(key)){const code=safeCode(value);if(code!==undefined)result[key]=code;}
 }return result;}
class Ring {
 constructor(maxCount,maxBytes){this.entries=new Array(maxCount);this.maxCount=maxCount;this.maxBytes=maxBytes;this.start=0;this.length=0;this.bytes=0;this.evicted=0;}
 push(text){const bytes=text.length*2;if(bytes>this.maxBytes){this.evicted++;return;}while(this.length&&(this.length>=this.maxCount||this.bytes+bytes>this.maxBytes)){this.bytes-=this.entries[this.start].length*2;this.entries[this.start]=undefined;this.start=(this.start+1)%this.maxCount;this.length--;this.evicted++;}this.entries[(this.start+this.length)%this.maxCount]=text;this.length++;this.bytes+=bytes;}
 filteredValues(limit,subsystem){if(!subsystem||subsystem==='all')return this.values(limit);const result=[],match=`"subsystem":"${subsystem}"`;for(let i=this.length-1;i>=0&&result.length<limit;i--){const entry=this.entries[(this.start+i)%this.maxCount];if(entry.includes(match))result.push(entry);}return result.reverse();}
 values(limit=this.length){const count=Math.min(limit,this.length);return Array.from({length:count},(_,i)=>this.entries[(this.start+this.length-count+i)%this.maxCount]);}
}
export class DiagnosticJournal {
 constructor({level='info',capture='all',maxCount=5000,maxBytes=2*1024*1024,now=()=>Date.now()}={}){
  this.level=Object.hasOwn(levels,level)?level:'info';this.capture=diagnosticSubsystems.includes(capture)?capture:'all';this.events=new Ring(maxCount,maxBytes);this.errors=new Ring(100,128*1024);this.problems=new Ring(150,192*1024);this.contexts=new Ring(8,256*1024);this.now=now;this.window=-Infinity;this.count=0;this.warnCount=0;this.suppressed=0;this.errorCount=0;this.errorSuppressed=0;this.problemSuppressed=0;this.problemTotal=0;this.lastContext=-Infinity;this.onChange=null;this.environment={schema:2};this.context={};
 }
 enabled(level,subsystem){return Object.hasOwn(levels,level)&&levels[level]>=levels[this.level]&&level!=='off'&&(!subsystem||levels[level]>=levels.info||this.capture==='all'||this.capture===subsystem);}
 setLevel(level){if(Object.hasOwn(levels,level))this.level=level;}
 setCapture(capture){if(capture==='all'||diagnosticSubsystems.includes(capture))this.capture=capture;}
 setContext(fields){this.context=clean(fields);}
 setEnvironment(fields){this.environment=clean({...fields,schema:2});}
 record(level,event,fields){
  const critical=level==='error',problem=critical||(level==='warn'&&this.level!=='off');
  if(!this.enabled(level)&&!problem)return;
  if(!/^[a-z][a-z0-9_.]{0,80}$/.test(event))return;
  const subsystem=eventSubsystem(event,fields),enabled=this.enabled(level,subsystem);
  if(!enabled&&!problem)return;
  const now=this.now();if(now-this.window>=1000){this.window=now;this.count=0;this.warnCount=0;this.errorCount=0;}
  // Ordinary DEBUG/TRACE floods cannot consume the warning/error quotas.
  const accepted=critical?this.errorCount++<20:problem?this.warnCount++<30:this.count++<100;
  if(!accepted){if(critical)this.errorSuppressed++;else if(problem)this.problemSuppressed++;else this.suppressed++;return;}
  const text=`${new Date(now).toISOString()} ${level.toUpperCase()} ${event} ${JSON.stringify(clean({...fields,subsystem}))}`;
  if(problem){
   this.problemTotal++;
   // Snapshot a short preceding context at most once per second; independent
   // bounded retention prevents later activity from erasing all error context.
   if(now-this.lastContext>=1000){this.lastContext=now;this.contexts.push([...this.events.values(24),text].join('\n'));}
   this.problems.push(text);
  }
  if(enabled)this.events.push(text);if(critical)this.errors.push(text);
  this.onChange?.(problem);
 }
 exportText(){return [`ATLAS client diagnostics | schema=2 | level=${this.level} | capture=${this.capture} | UTC`,`environment=${JSON.stringify(this.environment)}`,`context=${JSON.stringify(this.context)}`,`journal_evicted=${this.events.evicted} suppressed=${this.suppressed} error_evicted=${this.errors.evicted} error_suppressed=${this.errorSuppressed} problem_evicted=${this.problems.evicted} problem_suppressed=${this.problemSuppressed} context_evicted=${this.contexts.evicted}`,'--- journal ---',...this.events.values(),'--- operation problems (may overlap) ---',...this.problems.values(),'--- critical errors (may overlap) ---',...this.errors.values(),'--- retained failure contexts (may overlap) ---',...this.contexts.values().map((entry,i)=>`[context ${i+1}]\n${entry}`)].join('\n')+'\n';}
}
let initial='info',capture='all';try{initial=globalThis.localStorage?.getItem('atlas-diagnostic-level')||'info';capture=globalThis.localStorage?.getItem('atlas-diagnostic-capture')||'all';}catch{}
export const journal=new DiagnosticJournal({level:initial,capture});
export const diag=(level,event,fields)=>journal.record(level,event,fields);
export function commandMetadata(cmd){return {operation:cmd.type,client:cmd.client,seq:cmd.seq,scene:cmd.sceneId};}
// Payload projection, not a copy of the command or the character document.
export function commandIntentMetadata(cmd){
 const t=cmd.element?.transform,p=cmd.token,a=cmd.action;
 return {...commandMetadata(cmd),element:cmd.element?.id,token:p?.id,transition:cmd.transition?.id,floor:cmd.floorId||cmd.floor?.id||p?.floorId,layer:cmd.layer?.id||cmd.elementProperties?.layerId,character:cmd.characterId,item:cmd.itemId,actor:a?.characterId,action:a?.actionId,source_id:a?.sourceId,target_character:a?.target?.characterId,target_element:a?.target?.elementId,definition:cmd.definitionId,stat:cmd.statId,x:t?.x??p?.x,y:t?.y??p?.y,width:t?.width,height:t?.height,rotation:t?.rotation,radius_a:cmd.transition?.endpointA?.radius,radius_b:cmd.transition?.endpointB?.radius};
}
export function recordReceipt(cmd,error,errorCode,receipt){
 if(!error&&!journal.enabled('info'))return;
 const base=commandMetadata(cmd);
 if(error){const expected=errorCode==='movementBlocked'||errorCode==='previewContextChanged';diag(expected?'info':'warn','command.rejected',{...commandIntentMetadata(cmd),error_code:errorCode,server_reason:receipt?.diagnosticReason||'unclassified_error',outcome:'rejected',rejected:true});return;}
 if(journal.enabled('info'))diag('info','command.ack',{...base,revision:receipt.revision,registry_revision:receipt.registryRevision,character_revision:receipt.characterRevision,action_revision:receipt.actionRevision,replayed:!!receipt.replayed,outcome:'accepted',rejected:false});
 if(cmd.type==='actionExecute'&&journal.enabled('debug','action')){
  const result=receipt.action;if(result)diag('debug','action.result',{...commandIntentMetadata(cmd),execution:result.executionId,outcome_count:result.outcomes?.length,has_roll:!!result.roll,messages:result.messages?.length,changes:receipt.details?.changes?.length,skipped:receipt.details?.skipped?.length,has_reaction:!!receipt.objectReaction,replayed:!!receipt.replayed});
  else diag('debug','action.result_not_projected',{...base,reason:'result_not_visible'});
 }
}
export function gestureMetadata(drag,commit,scene){
 if(!drag||drag.type==='pan'||drag.type==='assetArea')return null;
 const t=drag.transform,p=drag.preview;
 return {scene,kind:drag.type,mode:drag.mode||drag.part||drag.type,element:drag.type==='element'?drag.id:undefined,token:drag.type==='token'?drag.id:undefined,transition:drag.type.startsWith('transition')?drag.id:undefined,floor:drag.floorId,outcome:!commit?'cancelled':drag.invalid?'rejected':drag.moved?'completed':'no_change',moved:!!drag.moved,count:drag.elements?.length,x:t?.x??drag.x??p?.position?.x,y:t?.y??drag.y??p?.position?.y,width:t?.width??p?.width,height:t?.height??p?.height,rotation:t?.rotation??p?.rotation,before_x:drag.start?.x??drag.startEndpoint?.position?.x,before_y:drag.start?.y??drag.startEndpoint?.position?.y,before_width:drag.start?.width??drag.startEndpoint?.width,before_height:drag.start?.height??drag.startEndpoint?.height,before_rotation:drag.start?.rotation??drag.startEndpoint?.rotation,radius_a:(drag.type==='transitionRadius'||drag.type==='transitionTransform'&&drag.part==='radius')&&drag.key!=='endpointB'?p?.radius:undefined,radius_b:(drag.type==='transitionRadius'||drag.type==='transitionTransform'&&drag.part==='radius')&&drag.key==='endpointB'?p?.radius:undefined,reason:drag.invalid?'invalid_geometry':undefined};
}
// Reapply only outstanding transition updates for the scene being rendered.
// A deleted transition must never be recreated by an optimistic update.
export function reconcileTransitions(snapshot,queue,onConflict){if(!snapshot?.transitions||!queue?.length)return;for(const cmd of queue){if(cmd.sceneId!==snapshot.scene?.id)continue;
 if(cmd.type==='transitionVisibility'){
  for(const t of Object.values(snapshot.transitions)){
   if(!!t.showToPlayers===cmd.transitionVisibility&&!t.visibleEndpoint)continue;
   snapshot.transitions[t.id]={...t,showToPlayers:cmd.transitionVisibility,visibleEndpoint:''};
  }
  continue;
 }
 if(cmd.type!=='transitionUpdate')continue;const next=cmd.transition,old=snapshot.transitions[next?.id];if(!old)continue;
 if(onConflict&&(old.endpointA?.radius!==next.endpointA?.radius||old.endpointB?.radius!==next.endpointB?.radius||old.endpointA?.position?.x!==next.endpointA?.position?.x||old.endpointA?.position?.y!==next.endpointA?.position?.y||old.endpointB?.position?.x!==next.endpointB?.position?.x||old.endpointB?.position?.y!==next.endpointB?.position?.y))onConflict(cmd);
 snapshot.transitions[next.id]=next;
}}

// No extra request or response body reads; aborted asset requests are expected.
function requestSubsystem(input){let path;try{path=new URL(typeof input==='string'||input instanceof URL?input:input.url,location.origin).pathname;}catch{return 'other';}if(path==='/api/sessions'||path==='/api/join')return 'campaign';if(path.startsWith('/api/campaign'))return 'campaign';if(path.startsWith('/api/scene/'))return 'scene';if(path.startsWith('/api/characters'))return 'character';if(path.startsWith('/api/definitions'))return 'ruleset';if(path.startsWith('/api/media-library')||path==='/api/upload')return 'media';if(path.startsWith('/api/asset/'))return 'asset';if(path.startsWith('/api/library'))return 'library';return 'other';}
export async function diagnosticFetch(input,options){
 try{
  const response=await globalThis.fetch(input,options);
  if(!response.ok&&response.status!==304){
   const subsystem=requestSubsystem(input),level=response.status>=500?'error':'warn';
   if(journal.enabled(level)||level==='error'||journal.level!=='off'){
    let reason;try{const header=response.headers.get('X-Atlas-Diagnostic-Reason');if(header&&header.length<=2048)reason=serverReason(decodeURIComponent(header.replace(/\+/g,' ')));}catch{}
    diag(level,'http.request_failed',{code:response.status,subsystem,server_reason:reason||'http_status_only',...stackLocation(new Error())});
   }
  }else if(journal.enabled('info')&&options?.method&& !['GET','HEAD'].includes(options.method.toUpperCase()))diag('info','http.response',{code:response.status,subsystem:requestSubsystem(input),outcome:'accepted'});
  return response;
 }catch(error){
  if(error?.name!=='AbortError'&&!options?.signal?.aborted&&journal.level!=='off'){
   const meta=failureMetadata(error);
   if(!meta.source||meta.source==='diagnostic-journal.js')Object.assign(meta,stackLocation(new Error()));
   diag('warn','http.network_failed',{...meta,subsystem:requestSubsystem(input),online:globalThis.navigator?.onLine});
  }
  throw error;
 }
}
