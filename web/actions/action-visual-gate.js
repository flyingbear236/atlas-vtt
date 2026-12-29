import {passageProgress} from '../vision/maneuver-sight.js';

// The action executor commits state immediately. Delay only the corresponding
// visual projections until the result/notice is actually presented to players.
export class ActionVisualGate {
  constructor({fallbackMs=4500,afterPresentationMs=160,holdMs=45000}={}){
    this.fallbackMs=fallbackMs;
    this.afterPresentationMs=afterPresentationMs;
    this.holdMs=holdMs;
    this.pending=new Map();
    this.presented=new Map();
    this.held=new Set();
    this.movement=new Map();
    this.completedMovement=new Set();
  }
  // Use the very same samples as the renderer. Only the moving participant
  // gates this execution, regardless of the lag of its other targets.
  atMovement(id,timing,track,move,show,{own,notBefore}={}){
    if(!id||this.completedMovement.has(id)||this.movement.has(id))return;
    const {index,stream,progress,tokenId,floorId}=timing;
    const samples=track?.samples;
    const i=samples?.findIndex(p=>p.stream===stream&&p.index===index);
    const entry={tokenId,floorId,move,show,notBefore,callbacks:[]};
    if(i>0){
      const a=samples[i-1],b=samples[i];
      entry.samples=samples;
      entry.time=a.time+(b.time-a.time)*progress;
      entry.contact={tokenId,x:a.x+(b.x-a.x)*progress,y:a.y+(b.y-a.y)*progress};
    }else if(own&&own.stream===stream&&own.index===index){
      entry.contact={tokenId,x:own.x+own.dx*progress,y:own.y+own.dy*progress};
    }else if(move){
      entry.time=move.start+move.duration*progress;
      entry.contact={tokenId,x:move.fromX+(move.toX-move.fromX)*progress,y:move.fromY+(move.toY-move.fromY)*progress};
    }
    this.movement.set(id,entry);
    if(this.movement.size>256)this.finishMovement(this.movement.keys().next().value);
  }
  finishMovement(id,now,visible=false){
    const entry=this.movement.get(id);
    this.movement.delete(id);
    this.completedMovement.add(id);
    if(this.completedMovement.size>512)this.completedMovement.delete(this.completedMovement.values().next().value);
    if(visible)entry.show(now,entry.contact);
    for(const apply of entry.callbacks)apply();
  }
  advanceMovement(now,tokens,visuals,moves,floorId){
    for(const [id,e] of this.movement){
      const visible=e.floorId===floorId&&tokens?.[e.tokenId]?.floorId===floorId;
      const track=visuals.get(e.tokenId)?.remotePositions;
      if(visible&&now<e.notBefore)continue;
      if(visible&&e.samples&&track?.samples===e.samples&&track.cursor<e.time)continue;
      if(visible&&e.move&&moves.get(e.tokenId)===e.move){
        const displayed=e.move.masks?e.move.start+passageProgress(e.move,now)*e.move.duration:now;
        if(displayed<e.time)continue;
      }
      this.finishMovement(id,now,visible&&(!e.samples||track?.samples===e.samples)&&(!e.move||moves.get(e.tokenId)===e.move||now>=e.time));
    }
  }
  defer(executionId,apply){
    if(!executionId||typeof apply!=='function')return false;
    if(this.completedMovement.has(executionId))return false;
    const movement=this.movement.get(executionId);
    if(movement){movement.callbacks.push(apply);return true;}
    let entry=this.pending.get(executionId);
    if(!entry){
      entry={callbacks:[],timer:setTimeout(()=>this.release(executionId),this.presented.has(executionId)?this.afterPresentationMs:this.held.has(executionId)?this.holdMs:this.fallbackMs)};
      this.pending.set(executionId,entry);
    }
    entry.callbacks.push(apply);
    // Never allow long-running scenes to accumulate unbounded execution IDs.
    if(this.pending.size>64)this.release(this.pending.keys().next().value);
    return true;
  }
  hold(executionId){
    if(!executionId||this.presented.has(executionId)||this.held.has(executionId))return;
    this.held.add(executionId);if(this.held.size>128)this.held.delete(this.held.values().next().value);
    const entry=this.pending.get(executionId);
    if(entry){clearTimeout(entry.timer);entry.timer=setTimeout(()=>this.release(executionId),this.holdMs);}
  }
  presentNow(executionId,context){this.present(executionId);this.release(executionId,context);}
  present(executionId){
    if(!executionId)return;
    this.held.delete(executionId);
    const old=this.presented.get(executionId);
    if(old)clearTimeout(old);
    this.presented.set(executionId,setTimeout(()=>this.presented.delete(executionId),this.fallbackMs));
    if(this.presented.size>128){const oldest=this.presented.keys().next().value;clearTimeout(this.presented.get(oldest));this.presented.delete(oldest);}
    const entry=this.pending.get(executionId);
    if(entry){clearTimeout(entry.timer);entry.timer=setTimeout(()=>this.release(executionId),this.afterPresentationMs);}
  }
  release(executionId,context){
    this.held.delete(executionId);
    const entry=this.pending.get(executionId);
    if(!entry)return;
    this.pending.delete(executionId);
    clearTimeout(entry.timer);
    for(const apply of entry.callbacks)apply(context);
  }
  clear(preserveMovement=false){
    if(!preserveMovement){this.movement.clear();this.completedMovement.clear();}
    for(const entry of this.pending.values())clearTimeout(entry.timer);
    for(const timer of this.presented.values())clearTimeout(timer);
    this.pending.clear();this.presented.clear();this.held.clear();
  }
}

// Unlike the state projection gate, a reaction must never reveal an image
// before the dice renderer actually presents the result. Expired work is
// discarded, not released early. The receipt may arrive before or after it.
export class ObjectReactionGate {
 constructor({afterPresentationMs=900,expiryMs=60000}={}){this.delay=afterPresentationMs;this.expiry=expiryMs;this.pending=new Map();this.presented=new Map();this.done=new Set();}
 defer(id,apply){if(!id||this.done.has(id)||this.pending.has(id))return;const entry={apply,timer:setTimeout(()=>this.drop(id),this.expiry)};this.pending.set(id,entry);if(this.presented.has(id))this.schedule(id);while(this.pending.size>64)this.drop(this.pending.keys().next().value);}
 present(id){if(!id||this.done.has(id))return;if(!this.presented.has(id)){this.presented.set(id,setTimeout(()=>{this.presented.delete(id);},this.expiry));while(this.presented.size>128){const oldest=this.presented.keys().next().value;clearTimeout(this.presented.get(oldest));this.presented.delete(oldest);}}this.schedule(id);}
 schedule(id){const e=this.pending.get(id);if(!e||e.scheduled)return;e.scheduled=true;clearTimeout(e.timer);e.timer=setTimeout(()=>{this.drop(id);this.done.add(id);if(this.done.size>128)this.done.delete(this.done.values().next().value);e.apply();},this.delay);}
 drop(id){const e=this.pending.get(id);if(e)clearTimeout(e.timer);this.pending.delete(id);}
 clear(){for(const id of this.pending.keys())this.drop(id);for(const timer of this.presented.values())clearTimeout(timer);this.presented.clear();this.done.clear();}
}

// Ordered WebSocket delivery supplies a barrier after all visual projections
// for the execution. A bounded fallback also supports a lost/legacy receipt.
export class ActionPresentationReady {
  constructor({fallbackMs=1000}={}){this.fallbackMs=fallbackMs;this.readyIds=new Set();this.waiters=new Map();this.delays=new Set();this.generation=0;}
  ready(id){
    if(!id)return;this.readyIds.add(id);if(this.readyIds.size>128)this.readyIds.delete(this.readyIds.values().next().value);
    this.waiters.get(id)?.finish(true);
  }
  wait(id){
    if(this.readyIds.has(id))return Promise.resolve(true);
    if(this.waiters.has(id))return this.waiters.get(id).promise;
    let resolve;const promise=new Promise(done=>{resolve=done;});
    const finish=value=>{clearTimeout(timer);this.waiters.delete(id);resolve(value);};
    const timer=setTimeout(()=>finish(true),this.fallbackMs);
    this.waiters.set(id,{promise,finish});
    if(this.waiters.size>64)this.waiters.values().next().value.finish(true);
    return promise;
  }
  delay(ms){
    if(ms<=0)return Promise.resolve(true);
    return new Promise(resolve=>{const finish=value=>{clearTimeout(timer);this.delays.delete(finish);resolve(value);};const timer=setTimeout(()=>finish(true),ms);this.delays.add(finish);if(this.delays.size>64)this.delays.values().next().value(true);});
  }
  clear(){this.generation++;this.readyIds.clear();for(const entry of this.waiters.values())entry.finish(false);for(const finish of this.delays)finish(false);}
}

// Keep authoritative status available to movement/action guards immediately,
// while rendering the same projection as the resource bars until impact.
export function visualCombatStatus(display){
 return Object.hasOwn(display||{},'visualCombatStatus')?display.visualCombatStatus:display?.combatStatus;
}
// A vision patch can carry the post-move sheet before the ordered impact
// messages. Keep the existing presentation until characterDisplayChanged.
export function movementDisplay(prior,display){
 if(!prior||!display)return display;
 const {movementBlocked,...visible}=prior;
 return {...visible,combatStatus:display.combatStatus,movementLinked:display.movementLinked,movementPassage:display.movementPassage,visualCombatStatus:visualCombatStatus(prior)??null};
}
export function receiveCharacterDisplay(getState, sequences, gate, msg, onAuthoritative, onPresented){
 const state=getState();if(!state||msg.sceneId!==state.scene?.id)return;
 const id=msg.characterId,sequence=sequences.get(id)||{received:0,applied:0},seq=++sequence.received;
 sequences.set(id,sequence);state.characterDisplays||={};
 const prior=state.characterDisplays[id];
 if(msg.visualOnly){
  const apply=()=>{const current=getState();if(current?.scene?.id!==msg.sceneId||sequences.get(id)!==sequence||sequence.applied>=seq||!current.characterDisplays?.[id])return;sequence.applied=seq;const display=current.characterDisplays[id];current.characterDisplays[id]={...display,resources:msg.display?.resources??display.resources};onPresented();};
  if(!gate.defer(msg.executionId,apply))apply();return;
 }
 state.characterDisplays[id]=movementDisplay(prior||{},msg.display||{});
 onAuthoritative();
 const apply=()=>{
  const current=getState();if(current?.scene?.id!==msg.sceneId||sequences.get(id)!==sequence||sequence.applied>=seq)return;
  sequence.applied=seq;current.characterDisplays||={};
  const authoritative=current.characterDisplays[id];
  current.characterDisplays[id]={...msg.display,combatStatus:authoritative?.combatStatus,movementBlocked:authoritative?.movementBlocked,movementLinked:authoritative?.movementLinked,movementPassage:authoritative?.movementPassage,visualCombatStatus:msg.display?.combatStatus??null};
  onPresented();
 };
 if(!gate.defer(msg.executionId,apply))apply();
}

// HUD resources/status are presentation only. The permission to end a turn
// is always immediate, and a newer map state invalidates queued HUD frames.
export function receiveCombatHud(getState, sequence, gate, msg, refresh){
 const matches=state=>{const v=state?.initiative;return state?.scene?.id===msg.sceneId&&v?.inCombat&&v.active===msg.active&&v.round===msg.round&&(v.turnId||'')===(msg.turnId||'');};
 const state=getState();if(!matches(state))return;
 const seq=++sequence.received,priorCanEnd=state.combatHud?.canEnd;
 state.combatHud={...state.combatHud,canEnd:msg.combatHud?.canEnd};
 if(priorCanEnd!==state.combatHud.canEnd)refresh();
 const apply=()=>{const current=getState();if(!matches(current)||sequence.applied>=seq)return;sequence.applied=seq;current.combatHud={...msg.combatHud,canEnd:current.combatHud?.canEnd};refresh();};
 if(!gate.defer(msg.executionId,apply))apply();
}
