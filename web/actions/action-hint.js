// Explained restrictions still accept a click or keyboard activation for feedback.
// Pending requests and locked steps without a reason stay natively disabled.
export function setActionBlock(button,reason){
 if(reason){
  button.setAttribute('aria-disabled','true');
  button.setAttribute('aria-description',reason);
 }else{
  button.removeAttribute('aria-disabled');
  button.removeAttribute('aria-description');
 }
}

const blocked='button[aria-disabled=true][aria-description]';

// One tooltip for the sheet and inventory, including rows replaced by live updates.
export function installActionHint(notify){
 const tip=document.createElement('div');
 tip.className='action-block-hint';
 tip.setAttribute('role','tooltip');
 tip.setAttribute('popover','manual');
 tip.hidden=true;
 document.body.append(tip);
 let anchor,timer;
 const watch=new MutationObserver(()=>{
  if(!anchor?.isConnected||!anchor.matches(blocked))hide();
  else if(!tip.hidden&&tip.textContent!==anchor.getAttribute('aria-description'))show();
 });
 function hide(){
  clearTimeout(timer);
  watch.disconnect();
  anchor=null;
  if(!tip.hidden){tip.hidePopover?.();tip.hidden=true;}
 }
 function show(){
  const reason=anchor?.getAttribute('aria-description');
  if(!reason||!anchor.isConnected||!anchor.matches(blocked)||!anchor.matches(':hover'))return hide();
  tip.textContent=reason;
  tip.hidden=false;
  if(tip.showPopover&&!tip.matches(':popover-open'))tip.showPopover();
  const rect=anchor.getBoundingClientRect(),gap=8;
  const x=rect.left+(rect.width-tip.offsetWidth)/2;
  const y=rect.top>=tip.offsetHeight+2*gap?rect.top-tip.offsetHeight-gap:rect.bottom+gap;
  tip.style.left=Math.max(gap,Math.min(x,innerWidth-tip.offsetWidth-gap))+'px';
  tip.style.top=Math.max(gap,Math.min(y,innerHeight-tip.offsetHeight-gap))+'px';
 }
 document.addEventListener('click',event=>{
  const button=event.target.closest(blocked);
  if(!button?.closest('.character-source-roll'))return;
  event.preventDefault();
  event.stopImmediatePropagation();
  hide();
  const reason=button.getAttribute('aria-description');
  notify(/^Действие недоступно(?:[.:]|$)/i.test(reason)?reason:'Действие недоступно: '+reason);
 },true);
 document.addEventListener('pointerover',event=>{
  if(event.pointerType==='touch')return;
  const button=event.target.closest(blocked);
  const next=button?.closest('.character-source-roll')?button:null;
  if(next===anchor)return;
  hide();
  if(!next)return;
  anchor=next;
  watch.observe(anchor,{attributes:true,attributeFilter:['aria-disabled','aria-description']});
  for(let parent=anchor.parentElement;parent;parent=parent.parentElement)watch.observe(parent,{childList:true});
  timer=setTimeout(show,350);
 },true);
 document.addEventListener('pointerout',event=>{
  if(anchor&&anchor.contains(event.target)&&!anchor.contains(event.relatedTarget))hide();
 },true);
 document.addEventListener('keydown',event=>{if(event.key==='Escape')hide();},true);
 document.addEventListener('scroll',()=>{if(anchor)hide();},true);
 window.addEventListener('blur',hide);
 window.addEventListener('resize',hide);
}
