// Durable commands are sent one at a time. A reconnect resends the same sequence;
// the server's persisted receipt makes that retry idempotent.
export class Outbox {
  constructor(storage, key, send, changed, completed, observe) {
    this.storage=storage; this.key=key; this.send=send; this.changed=changed; this.completed=completed; this.observe=observe;
    const saved=storage.getItem(key);
    this.data=saved?JSON.parse(saved):{client:Array.from(crypto.getRandomValues(new Uint32Array(4)),n=>n.toString(16)).join('-'),seq:0,queue:[]};
    if(!this.data||typeof this.data.client!=='string'||!this.data.client||!Number.isSafeInteger(this.data.seq)||this.data.seq<0||!Array.isArray(this.data.queue)||this.data.queue.some((c,i,a)=>!c||c.client!==this.data.client||!Number.isSafeInteger(c.seq)||c.seq<1||(i>0&&c.seq!==a[i-1].seq+1))||(this.data.queue.length&&this.data.queue.at(-1).seq!==this.data.seq))throw new Error('Invalid command queue');
    this.inflight=false;
  }
  persist(){this.storage.setItem(this.key,JSON.stringify(this.data));}
  enqueue(type,payload){return this.enqueueMany([{type,...payload}])[0];}
  // Persist one user gesture as a single local queue update. Wire commands and
  // acknowledgements remain individually ordered and idempotent.
  enqueueMany(commands){
    if(!commands.length)return [];
    const seq=this.data.seq,length=this.data.queue.length;
    const batch=commands.map((cmd,i)=>({...cmd,client:this.data.client,seq:seq+i+1}));
    this.data.seq+=batch.length;for(const cmd of batch)this.data.queue.push(cmd);
    try{this.persist();}catch(e){this.data.seq=seq;this.data.queue.length=length;throw e;}
    if(this.observe)for(const cmd of batch)this.observe('enqueued',cmd);
    this.changed();this.flush();return batch;
  }
  // Only coalesced transforms tolerate gaps on the server. Keep local
  // sequence numbers contiguous across reloads while an earlier ACK is due.
  cancelPositions(stale,unsent){
    let changed=false;
    for(let i=0;i<this.data.queue.length;i++){
      const cmd=this.data.queue[i];
      if(!['final','visionDirectionFinal'].includes(cmd.type)||cmd.administrativeMove||!stale(cmd))continue;
      if(i===0&&this.inflight){
        if(!unsent?.has(cmd))continue;
        this.inflight=false;
      }
      this.data.queue[i]={client:cmd.client,seq:cmd.seq,type:'cancelledPosition'};
      changed=true;
    }
    if(changed){this.persist();this.changed();this.flush();}
  }
  flush(){
    if(this.inflight)return;
    if(this.data.queue[0]?.type==='cancelledPosition'){
      let n=1;while(this.data.queue[n]?.type==='cancelledPosition')n++;
      this.data.queue.splice(0,n);this.persist();this.changed();
    }
    if(this.data.queue.length&&this.send(this.data.queue[0]))this.inflight=true;
  }
  reconnect(){this.inflight=false;if(this.data.queue.length)this.observe?.('resumed',this.data.queue[0]);this.flush();}
  ack(msg){const cmd=this.data.queue[0];if(!cmd||cmd.seq!==msg.seq)return;
    this.data.queue.shift();this.persist();this.inflight=false;this.completed(cmd,msg.error,msg.errorCode,msg);this.changed();this.flush();
  }
  retry(){this.inflight=false;if(this.data.queue.length)this.observe?.('retry',this.data.queue[0]);this.flush();}
  hasQueuedBehindInflight(){return this.inflight&&this.data.queue.length>1;}
}

export function sameValue(a,b){
  if(Array.isArray(a)&&Array.isArray(b))return a.length===b.length&&a.every((value,index)=>sameValue(value,b[index]));
  if(a&&b&&typeof a==='object'&&typeof b==='object'){
    const left=Object.keys(a),right=Object.keys(b);return left.length===right.length&&left.every(key=>Object.hasOwn(b,key)&&sameValue(a[key],b[key]));
  }
  return Object.is(a,b);
}

export class Drafts {
  constructor(){this.items=new Map();}
  set(id,field,value){this.items.set(id,{...this.items.get(id),[field]:value});}
  get(id){return this.items.get(id)||{};}
  delete(id){this.items.delete(id);}
  clear(){this.items.clear();}
  confirm(id,patch){const draft={...this.get(id)};for(const [k,v]of Object.entries(patch))if(sameValue(draft[k],v))delete draft[k];if(Object.keys(draft).length)this.items.set(id,draft);else this.items.delete(id);}
}

// Movement limits are normal drag feedback, not a failed interaction. Keep the
// active pointer gesture while reconciling its preview to the server position.
export function blockedMoveCorrection(message,drag,token,sceneId){
  if(message?.operation!=='move'||message.errorCode!=='movementBlocked')return null;
  if(message.sceneId&&sceneId&&message.sceneId!==sceneId)return {drag,token};
  if(message.floorId&&token?.floorId&&message.floorId!==token.floorId)return {drag,token};
  if(!Number.isFinite(message.x)||!Number.isFinite(message.y))return {drag,token};
  return {
    drag:drag?.type==='token'&&drag.id===message.id&&(!message.floorId||drag.floorId===message.floorId)?{...drag,x:message.x,y:message.y,networkX:message.x,networkY:message.y,pointerDirty:false}:drag,
    token:token?{...token,x:message.x,y:message.y}:token,
  };
}

// IndexedDB is optional. This budget caps Blob data retained by queued write
// callbacks when storage is slower than asset downloads.
export class CacheWriteBudget {
  constructor(maxCount,maxBytes){this.maxCount=maxCount;this.maxBytes=maxBytes;this.count=0;this.bytes=0;}
  acquire(size){
    if(size<0||this.count>=this.maxCount||this.bytes+size>this.maxBytes)return null;
    this.count++;this.bytes+=size;let held=true;
    return()=>{if(!held)return;held=false;this.count--;this.bytes-=size;};
  }
}

// A fixed total budget, not fixed per-image quality. All requested images fit
// together; more distinct visible images means smaller decoded bitmaps.
export function imageEdge(count,budget){let edge=512;while(edge>1&&count*edge*edge*4>budget)edge/=2;return edge;}
