import {test} from 'node:test';
import assert from 'node:assert/strict';
import {CursorCoordinates} from './cursor-coordinates.js';

function setup(t){
 const events={},bounds={left:100,top:50};
 const canvas={addEventListener:(name,fn)=>{events[name]=fn;},getBoundingClientRect:()=>({...bounds})};
 globalThis.window=canvas;
 t.after(()=>{delete globalThis.window;});
 const button={classList:{toggle(){}},setAttribute(key,value){this[key]=value;}};
 const label={style:{},hidden:true},user={gm:true};
 const tool=new CursorCoordinates(canvas,button,label,()=>user.gm);
 const move=(x,y)=>events.pointermove({isPrimary:true,clientX:x,clientY:y});
 return {tool,button,label,move,user,events,bounds};
}

test('scene coordinates follow zoom, pan and viewport changes with a stationary pointer',t=>{
 const {tool,button,label,move,bounds}=setup(t);
 const camera={x:-12000.25,y:-53000,scale:2},viewport={w:800,h:600};
 button.onclick();
 move(120,80);move(141,90);
 tool.frame(camera,viewport);
 assert.equal(label.textContent,'X  -11979.750\nY  -52980.000');
 camera.x=2;camera.scale=.5;
 tool.frame(camera,viewport);
 assert.equal(label.textContent,'X  84.000\nY  -52920.000');
 bounds.left=110;
 tool.frame(camera,{w:790,h:600});
 assert.equal(label.textContent,'X  64.000\nY  -52920.000');
});

test('GM only, hides on leave, blur, toggle and player preview',t=>{
 const {tool,button,label,move,user,events}=setup(t);
 const frame=()=>tool.frame({x:0,y:0,scale:1},{w:500,h:300});
 user.gm=false;
 button.onclick();move(599,349);frame();
 assert.equal(label.hidden,true);
 user.gm=true;
 button.onclick();move(599,349);frame();
 assert.equal(label.hidden,false);
 assert.equal(label.style.transform,'translate(331px,239px)');
 events.pointerleave({isPrimary:true});
 assert.equal(label.hidden,true);
 move(300,200);frame();events.blur();
 assert.equal(label.hidden,true);
 move(300,200);frame();button.onclick();
 assert.equal(label.hidden,true);
 button.onclick();move(300,200);frame();user.gm=false;frame();
 assert.equal(label.hidden,true);
 assert.equal(button['aria-pressed'],'false');
});
