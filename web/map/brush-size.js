// Diameters are in screen pixels. Each tool converts to map units at the
// current zoom when it previews or applies a stroke.
export function bindBrushSize(tool,field,slider,output){
 slider.value=output.value=String(tool[field]);
 slider.title=field.startsWith('eraser')?'Ctrl + ПКМ + колесо — размер ластика':'Ctrl + колесо — размер кисти';
 (tool.sizeControls??={})[field]={slider,output};
 slider.oninput=()=>{
  tool[field]=Number(slider.value);
  output.value=slider.value;
  tool.changed();
 };
}

export function stepBrushSize(tool,field,deltaY,min=4,max=160){
 const current=tool[field],step=Math.max(1,Math.round(current*.1));
 const size=Math.max(min,Math.min(max,current-Math.sign(deltaY)*step));
 tool[field]=size;
 const control=tool.sizeControls?.[field];
 if(control)control.slider.value=control.output.value=String(size);
 return size;
}
