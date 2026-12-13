const SUPPORTED_SIDES=new Set([4,6,8,10,12,20]);
let rendererSequence=0;
export const ROLL_ANIMATION_TIMEOUT_MS=6300;
const PLAYBACK_LIMIT_MS=4250,SETTLE_MS=100,MAX_STEPS_PER_FRAME=24;

export class DiceOutcomeMismatchError extends Error {
  constructor(expected,actual){super(`3D dice outcome mismatch: expected [${expected.join(', ')}], got [${actual.join(', ')}]`);this.name='DiceOutcomeMismatchError';this.expected=expected;this.actual=actual;}
}

export function predeterminedNotation(event){
	const groups=Array.isArray(event?.groups)&&event.groups.length?event.groups:[{count:event?.count,sides:event?.sides,results:event?.results}];
	let total=0;const notation=[],results=[];
	for(const group of groups){const count=Number(group?.count),sides=Number(group?.sides),values=group?.results;if(!Number.isSafeInteger(count)||count<1||!SUPPORTED_SIDES.has(sides)||!Array.isArray(values)||values.length!==count||values.some(value=>!Number.isSafeInteger(value)||value<1||value>sides)||(total+=count)>100)throw new Error('Invalid server RollEvent for 3D rendering');notation.push(`${count}d${sides}`);results.push(...values);}
	return `${notation.join('+')}@${results.join(',')}`;
}

export function renderedValues(result,diceList){
  if(!Array.isArray(result?.sets))return [];
  return result.sets.flatMap(set=>Array.isArray(set?.rolls)?set.rolls.map(roll=>{
    // 0.0.12 leaves the pre-swap value in a d4 result record. Reading the
    // current face by roll id verifies the face which is actually rendered.
    const face=diceList?.[roll.id]?.getFaceValue?.();
    return Number(face?.value??roll.value);
  }):[]);
}

export function sameOrderedResults(expected,actual){return expected.length===actual.length&&expected.every((value,index)=>value===actual[index]);}
export function sameResultMultiset(expected,actual){return expected.length===actual.length&&[...expected].sort((a,b)=>a-b).every((value,index)=>value===[...actual].sort((a,b)=>a-b)[index]);}

function disposeMaterial(material,textures){
  if(!material)return;
  for(const value of Object.values(material))if(value&&typeof value==='object'&&value.isTexture&&typeof value.dispose==='function'&&!textures.has(value)){textures.add(value);value.dispose();}
  material.dispose?.();
}

function loadSound(Audio,src,signal){
  if(signal.aborted)return Promise.resolve();
  return new Promise(resolve=>{
    const audio=new Audio();
    const abort=()=>finish(false);
    const finish=ready=>{
      audio.oncanplaythrough=audio.onerror=null;
      signal.removeEventListener('abort',abort);
      if(!ready){audio.removeAttribute('src');audio.load();}
      resolve(ready?audio:undefined);
    };
    signal.addEventListener('abort',abort,{once:true});
    audio.preload='auto';
    audio.crossOrigin='anonymous';
    audio.oncanplaythrough=()=>finish(true);
    audio.onerror=abort;
    audio.src=src;
  });
}

export class DiceRendererAdapter {
  constructor({host=document.body,moduleLoader=()=>import('../vendor-dice-box-threejs.es.js'),windowObject=window,documentObject=document,sounds=true}={}){
    this.host=host;this.moduleLoader=moduleLoader;this.window=windowObject;this.document=documentObject;this.sounds=sounds;
    this.box=null;this.overlay=null;this.stage=null;this.initializing=null;this.soundLoading=null;this.resizeListeners=[];this.rafIds=new Set();this.materialSets=new Map();this.generation=0;this.rollGeneration=0;this.rejectRoll=null;this.contextLost=false;
  }

  async init(){
    if(this.initializing)return this.initializing;
    if(this.box?.initialized&&!this.contextLost)return this;
    if(this.contextLost)await this.cleanup();
    const generation=this.generation;
    const initializing=this.#initialize(generation);
    this.initializing=initializing;
    try{await initializing;return this;}finally{if(this.initializing===initializing)this.initializing=null;}
  }

  async #initialize(generation){
    const module=await this.moduleLoader(),DiceBox=module.default;
    if(generation!==this.generation)throw new DOMException('Dice renderer disposed','AbortError');
    if(typeof DiceBox!=='function')throw new Error('Invalid local dice renderer bundle');
    const overlay=this.document.createElement('div'),stage=this.document.createElement('div'),id=`atlas-dice-stage-${++rendererSequence}`;
    overlay.className='dice-overlay';overlay.style.visibility='hidden';overlay.setAttribute('aria-hidden','true');stage.id=id;stage.className='dice-stage';overlay.append(stage);this.host.append(overlay);this.overlay=overlay;this.stage=stage;
    try{
      const box=new DiceBox(`#${id}`,{assetPath:'/dice-assets/',sounds:false,shadows:false,theme_colorset:'white',theme_material:'plastic'});
      this.box=box;
      this.#configureBox(box);
      // A minimal injected renderer may register its own resize listener.
      let initialization;
      if(box.DiceFactory)initialization=box.initialize();
      else{
        const originalAdd=this.window.addEventListener;
        this.window.addEventListener=(type,listener,options)=>{if(type==='resize')this.resizeListeners.push({listener,options});return originalAdd.call(this.window,type,listener,options);};
        try{initialization=box.initialize();}finally{this.window.addEventListener=originalAdd;}
      }
      await initialization;
      if(generation!==this.generation)throw new DOMException('Dice renderer disposed','AbortError');
      await this.#warmMeshes(box,generation);
      if(generation!==this.generation)throw new DOMException('Dice renderer disposed','AbortError');
      box.renderer?.domElement?.addEventListener?.('webglcontextlost',event=>{if(this.box!==box)return;event.preventDefault();this.contextLost=true;this.cancelRoll(new Error('WebGL context lost'));});
      if(this.sounds)this.#prepareSounds(box);
    }catch(error){if(generation===this.generation)await this.cleanup();throw error;}
  }

  #configureBox(box){
    const factory=box.DiceFactory;
    if(!factory)return; // test doubles and incompatible implementations
    // ATLAS uses one immutable theme. Share the actual material objects, not
    // just canvas textures, so warmup also retains compiled shader programs.
    // Retaining every face at the vendor's 512px resolution would consume
    // substantial CPU/GPU memory. Standard dice occupy far fewer screen pixels.
    const textureSize=factory.calc_texture_size.bind(factory);
    factory.calc_texture_size=size=>Math.min(64,textureSize(size)); // 256px maps
    const create=factory.createMaterials.bind(factory);
    factory.createMaterials=(preset,size,margin,cache=true,rotation=0)=>{
      const key=`${preset.type}:${preset.shape==='d4'?rotation:0}`;
      if(!this.materialSets.has(key))this.materialSets.set(key,create(preset,size,margin,true,rotation));
      return this.materialSets.get(key);
    };
    box.adaptive_timestep=true;
    box.clearDice=()=>{
      box.running=false;
      for(const die of box.diceList.splice(0)){
        box.scene.remove(die);if(die.body)box.world.removeBody(die.body);
        if(die.geometry!==factory.getGeometry(die.notation.type))die.geometry.dispose?.();
      }
    };
    // The vendor's delayed clearDice render and untracked resize callback can
    // fire after disposal. Keep resize work owned by this adapter instead.
    box.resizeWorld=()=>{
      let frame=null;
      const listener=()=>{
        if(frame!==null)this.window.cancelAnimationFrame(frame);
        frame=this.window.requestAnimationFrame(()=>{
          frame=null;if(this.box!==box||this.contextLost)return;
          const canvas=box.renderer.domElement,w=box.container.clientWidth,h=box.container.clientHeight;
          if(w>0&&h>0&&(canvas.width!==w||canvas.height!==h)){
            const oldDesk=box.desk;box.setDimensions({x:w,y:h});oldDesk?.geometry?.dispose();oldDesk?.material?.dispose();
          }
        });
      };
      const cancel=()=>{if(frame!==null)this.window.cancelAnimationFrame(frame);};
      this.resizeListeners.push({listener,cancel});this.window.addEventListener('resize',listener);
    };
    // setDimensions rebuilds the walls. Dispose their old contact materials
    // as well, since the renderer now survives scene changes and resizes.
    const makeWorldBox=box.makeWorldBox.bind(box);
    let wallMaterials=[];
    box.makeWorldBox=()=>{
      for(const material of wallMaterials)box.world.removeContactMaterial(material);
      const count=box.world.contactmaterials.length;makeWorldBox();
      wallMaterials=box.world.contactmaterials.slice(count);
    };
    let final=[],steps=0;
    box.simulateThrow=()=>{
      box.animstate='simulate';box.iteration=0;box.rolling=true;
      while(!box.throwFinished(true)){
        if(performance.now()>=this.deadline-100)throw new Error('3D dice animation timed out during simulation');
        ++box.iteration;box.world.step(box.framerate);
      }
      steps=box.iteration;
      final=box.diceList.map(die=>({position:die.body.position.clone(),quaternion:die.body.quaternion.clone()}));
    };
    // Replay the fixed-step simulation at a bounded speed. The final pose is
    // from the original simulation (before the vendor swaps numbered faces).
    // A slow frame may skip motion, but must never change the server outcome.
    box.animateThrow=(running,complete)=>{
      box.animstate='throw';
      const start=performance.now(),duration=Math.max(1,Math.min(PLAYBACK_LIMIT_MS,steps*box.framerate*1000,this.deadline-start-SETTLE_MS-50));
      let played=0;
      const schedule=callback=>{let id;id=this.window.requestAnimationFrame(time=>{this.rafIds.delete(id);try{callback(time);}catch(error){this.rejectRoll?.(error);}});this.rafIds.add(id);};
      const render=now=>{
        if(this.box!==box||box.running!==running||this.contextLost)return;
        if(performance.now()>=this.deadline)throw new Error('3D dice animation timed out during playback');
        const elapsed=Math.max(0,now-start),done=elapsed>=duration;
        const target=Math.min(steps,Math.floor(elapsed/duration*steps),played+MAX_STEPS_PER_FRAME);
        while(played<target){box.world.step(box.framerate);played++;box.steps++;}
        if(done){
          for(let i=0;i<box.diceList.length;i++){
            const body=box.diceList[i].body;body.position.copy(final[i].position);body.quaternion.copy(final[i].quaternion);
          }
          box.iteration=box.iterationLimit+1;box.throwFinished();
        }
        for(const die of box.diceList){die.position.copy(die.body.position);die.quaternion.copy(die.body.quaternion);}
        box.renderer.render(box.scene,box.camera);
        if(done){
          // Keep the correct final face visible for at least one browser frame.
          const until=Math.min(now+SETTLE_MS,this.deadline-20);
          const settle=time=>{
            if(this.box!==box||box.running!==running||this.contextLost)return;
            if(time<until){schedule(settle);return;}
            box.running=false;box.rolling=false;complete?.call(box,box.notationVectors);
          };
          schedule(settle);return;
        }
        schedule(render);
      };
      render(start);
    };
  }

  async #warmMeshes(box,generation){
    const factory=box.DiceFactory;if(!factory)return;
    for(const sides of SUPPORTED_SIDES){
      const die=factory.create(`d${sides}`);if(!die)throw new Error(`Missing d${sides} mesh`);
      die.frustumCulled=false;box.scene.add(die);
      try{
        box.renderer.render(box.scene,box.camera);
        if(sides===4)for(let rotation=1;rotation<4;rotation++){
          die.material=factory.createMaterials(factory.get('d4'),0,0,true,rotation);
          box.renderer.render(box.scene,box.camera);
        }
      }finally{box.scene.remove(die);}
      // Let the login/lobby paint and handle input between dice families.
      await new Promise(resolve=>setTimeout(resolve,0));
      if(generation!==this.generation)return;
    }
    box.renderer.render(box.scene,box.camera);
  }

  #prepareSounds(box){
    const controller=new AbortController();
    this.soundLoading=controller;
    box.loadAudio=src=>loadSound(this.window.Audio,src,controller.signal);
    // Audio readiness is independent of WebGL. A slow or failed audio request
    // can leave rolls silent while the renderer continues presenting results.
    void box.loadSounds().then(()=>{if(!controller.signal.aborted)box.sounds=true;},()=>{});
  }

  async renderPredetermined(event,{deadline=performance.now()+ROLL_ANIMATION_TIMEOUT_MS}={}){
    if(this.contextLost)this.cleanup();
    const generation=++this.rollGeneration;
    await this.init();
    if(generation!==this.rollGeneration)throw new DOMException('Dice animation cancelled','AbortError');
    const notation=predeterminedNotation(event),box=this.box;this.deadline=deadline;
    if(performance.now()>=deadline)throw new Error('3D dice animation timed out during initialization');
    this.overlay.style.visibility='visible';
    const cancellation=new Promise((_,reject)=>{this.rejectRoll=reject;});
    try{
      const result=await Promise.race([box.roll(notation),cancellation]),actual=renderedValues(result,box.diceList),reported=renderedValues(result),expected=[...event.results];
      if(!sameOrderedResults(expected,actual))throw new DiceOutcomeMismatchError(expected,actual);
      return {notation,values:actual,reportedValues:reported,result};
    }finally{if(generation===this.rollGeneration){this.rejectRoll=null;if(this.box===box&&this.overlay){this.overlay.style.visibility='hidden';box.clearDice?.();}}}
  }

  cancelRoll(error=new DOMException('Dice animation cancelled','AbortError')){
    this.rollGeneration++;this.rejectRoll?.(error);this.rejectRoll=null;
    for(const id of this.rafIds)this.window.cancelAnimationFrame(id);this.rafIds.clear();
    if(this.box){this.box.running=false;this.box.rolling=false;this.box.clearDice?.();}
    if(this.overlay)this.overlay.style.visibility='hidden';
  }

  cleanup(){
    this.generation++;this.initializing=null;this.cancelRoll();
    const box=this.box;this.box=null;this.contextLost=false;
    this.soundLoading?.abort();this.soundLoading=null;
    for(const id of this.rafIds)this.window.cancelAnimationFrame(id);this.rafIds.clear();
    for(const {listener,cancel,options} of this.resizeListeners){cancel?.();this.window.removeEventListener('resize',listener,options);}this.resizeListeners=[];
    if(box){
      box.running=false;box.rolling=false;
      const textures=new Set(),materials=new Set(),geometries=new Set();
      box.scene?.traverse?.(object=>{
        if(object.geometry&&!geometries.has(object.geometry)){geometries.add(object.geometry);object.geometry.dispose?.();}
        const list=Array.isArray(object.material)?object.material:[object.material];
        for(const material of list)if(material&&!materials.has(material)){materials.add(material);disposeMaterial(material,textures);}
      });
      for(const geometry of Object.values(box.DiceFactory?.geometries||{}))if(!geometries.has(geometry)){geometries.add(geometry);geometry.dispose?.();}
      for(const set of this.materialSets.values())for(const material of set)if(!materials.has(material)){materials.add(material);disposeMaterial(material,textures);}
      for(const pair of Object.values(box.DiceFactory?.materials_cache||{}))for(const texture of [pair.composite,pair.bump])if(texture&&!textures.has(texture)){textures.add(texture);texture.dispose?.();}
      for(const body of [...(box.world?.bodies||[])])box.world.removeBody(body);
      box.renderer?.renderLists?.dispose?.();box.renderer?.dispose?.();box.renderer?.forceContextLoss?.();box.renderer?.domElement?.remove?.();
      box.diceList=[];box.meshes=[];box.bodies=[];box.renderer=null;box.scene=null;box.world=null;
    }
    this.materialSets.clear();this.overlay?.remove();this.overlay=null;this.stage=null;
  }
}
