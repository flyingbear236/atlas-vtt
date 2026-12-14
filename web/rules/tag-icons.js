import palette from './palette.json' with {type:'json'};

export {palette};
export const areaColors=Object.values(palette);
export const areaColor=value=>typeof value==='string'&&areaColors.includes(value.toLowerCase())?value.toLowerCase():palette.warm;
export function areaColorSelect(){
 const select=document.createElement('select');
 const names=['Оранжевый','Красный','Зелёный','Фиолетовый','Голубой','Жёлтый','Серый','Жёлто-зелёный','Чёрный','Нейтральный серый','Белый'];
 areaColors.forEach((value,i)=>{
  const option=document.createElement('option');option.textContent=names[i];option.value=value;option.style.color=value;option.style.backgroundColor=value===palette.black?'white':'#222829';select.append(option);
 });
 return select;
}

// Only the fixed catalog contributes SVG markup. A ruleset can select a key.
const catalog=new Map();
const add=(tag,tint,svg)=>catalog.set(tag,{tag,tint,svg});
const P=(d)=>`<path d="${d}"/>`, C=(cx,cy,r)=>`<circle cx="${cx}" cy="${cy}" r="${r}"/>`, R=(x,y,w,h,rx=0)=>`<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${rx}"/>`;
add('effect.damage',palette.red,P('M13 2l2 7 6-2-4 6 5 3-8 1-2 5-2-6-7 1 4-6-5-3 8-1z'));
add('effect.heal',palette.green,P('M12 20S3 15 3 8a4.5 4.5 0 0 1 9-1 4.5 4.5 0 0 1 9 1c0 2-1 4-2 5M16 13v8m-4-4h8'));
add('effect.burning',palette.warm,P('M12 2c1 6 7 8 7 14a7 7 0 0 1-14 0c0-4 3-7 5-9-1 4 2 5 2-5z M12 14c-2 2-3 3-3 5a3 3 0 0 0 6 0c0-2-2-3-3-5z'));
add('effect.poison',palette.toxic,P('M9 3h6m-5 0v7l-6 8a2 2 0 0 0 2 3h12a2 2 0 0 0 2-3l-6-8V3M7 16h10')+C(11,14,1)+C(15,18,1));
add('effect.bleeding',palette.red,P('M12 2C10 6 5 11 5 15a7 7 0 0 0 14 0c0-4-5-9-7-13zM8 16c0 2 1 3 3 4'));
add('effect.cold',palette.blue,P('M12 2v20M3.3 7l17.4 10M3.3 17l17.4-10M9 4l3 3 3-3M9 20l3-3 3 3M3 10l4-.8-1-4M18 19l-1-4 4-1M3 14l4 1-1 4M18 5l-1 4 4 1'));
add('effect.shock',palette.gold,P('M13 2L4 14h7l-1 8L21 9h-8z'));
add('effect.corrosion',palette.toxic,P('M3 3l7 3-2 5-7-3m14-5 7 3-2 5-7-3M8 12l-2 4m13-3-2 4M2 21h20M10 19l2 2 2-2')+C(5,18,.8)+C(17,19,.8));
add('effect.regeneration',palette.green,P('M20 9a8 8 0 1 0 0 7M20 4v5h-5M9 12h6m-3-3v6'));
add('effect.drain',palette.purple,P('M12 2C9 7 5 11 5 15a7 7 0 0 0 14 0c0-4-4-8-7-13zM9 15h6'));
add('effect.slow',palette.gold,P('M3 12a9 9 0 1 0 9-9M12 7v5l-3 3M2 3v6h6M2 9l4-4'));
add('effect.immobilize',palette.red,P('M12 2v11M7 6l5 4 5-4M3 17c3-4 5 1 9-4 4 5 6 0 9 4M12 13v8M6 22l3-6M18 22l-3-6'));
add('effect.stun',palette.gold,P('M12 7c-5 0-7 4-7 8 0 3 3 5 7 5s7-2 7-5c0-4-2-8-7-8zM12 1v3M3 4l2 2M21 4l-2 2M10 13l1 1 1-1m1 0 1 1 1-1'));
add('effect.blind',palette.gold,P('M3 12s4-6 9-6 9 6 9 6-4 6-9 6-9-6-9-6zM3 3l18 18')+C(12,12,2.7));
add('effect.silence',palette.purple,P('M4 10v4h4l5 4V6l-5 4zM17 9a4 4 0 0 1 0 6M2 2l20 20'));
add('effect.sleep',palette.blue,P('M14 3a9 9 0 1 0 7 13A9 9 0 0 1 14 3zM17 3h4l-4 4h4'));
add('effect.fear',palette.purple,P('M3 17v-6a9 9 0 0 1 18 0v9l-5-3-4 3-4-3-5 3z')+C(9,11,1)+C(15,11,1)+P('M10 15q2-3 4 0'));
add('effect.disarm',palette.red,P('M3 21l6-6m-3-3 6 6M11 12l9-9h-5l-6 6M16 16l5 5m0-5-5 5'));
add('effect.knockback',palette.gold,P('M3 6v12M6 12h15m-5-5 5 5-5 5M9 8l4 4-4 4'));
add('effect.buff',palette.green,P('M4 15l8-8 8 8M4 21l8-8 8 8'));
add('effect.debuff',palette.red,P('M4 3l8 8 8-8M4 9l8 8 8-8'));
add('effect.armor',palette.blue,P('M12 3l8 3v6c0 5-8 9-8 9s-8-4-8-9V6zM8 12l3 3 5-6'));
add('effect.vulnerability',palette.red,P('M12 3l8 3v6c0 5-8 9-8 9s-8-4-8-9V6zM14 4l-4 7 4 2-4 7'));
add('effect.accuracy',palette.gold,C(12,12,7)+C(12,12,2)+P('M12 2v3m0 14v3M2 12h3m14 0h3'));
add('effect.haste',palette.green,P('M3 5l7 7-7 7M10 5l7 7-7 7M17 5l5 7-5 7'));
add('effect.invisibility',palette.purple,P('M3 12s4-6 9-6 9 6 9 6-4 6-9 6-9-6-9-6zM8 8l8 8M3 3l3 3m12 12 3 3'));
add('effect.reveal',palette.blue,P('M3 12s4-6 9-6 9 6 9 6-4 6-9 6-9-6-9-6zM12 1v2m0 18v2M1 3l3 3m16 0 3-3')+C(12,12,2.7));
add('effect.mark',palette.gold,P('M5 3h14v18l-7-4-7 4zM12 7v5m-2.5-2.5h5'));
add('effect.cleanse',palette.green,P('M12 2l2.4 6.6L21 11l-6.6 2.4L12 20l-2.4-6.6L3 11l6.6-2.4zM20 2v4m-2-2h4'));
add('effect.smoke',palette.grey,P('M4 19h15a3 3 0 0 0 0-6h-1a5 5 0 0 0-9-3 4 4 0 0 0-5 4 2.5 2.5 0 0 0 0 5zM4 5h9M8 2h10'));
add('effect.difficult_terrain',palette.gold,P('M2 19h20M3 15l5-8 4 5 4-9 5 12M4 21h3m10 0h3'));
add('effect.area',palette.blue,C(12,12,3)+C(12,12,9)+P('M12 1v2m0 18v2M1 12h2m18 0h2'));
add('effect.curse',palette.purple,P('M12 2l10 18H2zM12 7l4 8H8zM12 11v1'));
add('effect.unknown',palette.purple,C(12,12,9)+P('M9 9a3 3 0 1 1 5 2.2c-2 1.4-2 2-2 3.8M12 18h.01'));
add('effect.modifier',palette.grey,P('M3 5h18M3 12h18M3 19h18')+R(7,3,4,4,1)+R(14,10,4,4,1)+R(9,17,4,4,1));
add('effect.blocked',palette.red,C(12,12,9)+P('M5.5 5.5l13 13'));
add('action.melee',palette.grey,P('M4 20l5-5m-6-2 8 8M8 16l2 2M8 13L18 3h3v3L11 16'));
add('action.ranged',palette.grey,P('M4 3q17 0 17 17M4 3l0 17h17M4 20L19 5m-5 0h5v5'));
add('action.shoot',palette.grey,P('M3 6h18v6H10l-2 7H3l3-7H3zM6 9h12M12 12v4h3l2-4'));
add('action.cast',palette.purple,P('M3 19l13-13 3 3L6 22zM17 1v4m-2-2h4M5 4v6M2 7h6M21 16v4m-2-2h4'));
add('action.throw',palette.grey,C(19,5,3)+P('M3 20Q5 3 14 6M2 14l1 6 6-2M9 10l2-2'));
add('action.area',palette.grey,C(12,12,9)+C(12,12,3)+P('M12 3v3m0 12v3M3 12h3m12 0h3'));
add('action.use',palette.grey,P('M5 13l4-1V5a1.5 1.5 0 0 1 3 0v5l2-1 2 1 2-1 2 1v5l-3 6H9l-5-5z'));
add('action.consume',palette.grey,P('M7 3h10v3H7zM9 6v4l-3 3v6a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2v-6l-3-3V6M7 15h10'));
add('action.move',palette.grey,C(14,4,2)+P('M12 7l-4 5 5 2 2 7m-2-7-5 2-4 5M12 7l4 4 5-2M11 8l-5 1-3 4'));
add('action.dash',palette.grey,P('M2 7h6M2 12h9M2 17h6M12 5l8 7-8 7M7 5l8 7-8 7'));
add('action.jump',palette.grey,P('M2 20h6v-4h5v-4h9M3 13Q7 2 19 6M14 2l5 4-5 4'));
add('action.teleport',palette.purple,P('M8 4c-4 0-5 3-5 8s1 8 5 8m8-16c4 0 5 3 5 8s-1 8-5 8M8 12h8m-3-3 3 3-3 3'));
add('action.interact',palette.grey,P('M3 21h18M5 21V3h12v18M17 7l4 2v12')+C(14,12,.8));
add('action.inspect',palette.grey,C(10,10,6)+P('M14.5 14.5L21 21M7 10h6m-3-3v6'));
add('action.talk',palette.grey,P('M3 4h18v13H10l-5 4v-4H3zM7 8h10M7 12h7'));
add('action.aim',palette.grey,C(12,12,7)+P('M12 2v7m0 6v7M2 12h7m6 0h7'));
add('action.reload',palette.grey,P('M20 9a8 8 0 1 0 0 6M20 3v6h-6M10 8l2-2 2 2v9h-4z'));
add('action.defend',palette.grey,P('M12 3l8 3v6c0 5-8 9-8 9s-8-4-8-9V6zM9 12l2 2 4-4'));
add('action.support',palette.green,P('M12 20S3 15 3 8a4.5 4.5 0 0 1 9-1 4.5 4.5 0 0 1 9 1c0 5-9 12-9 12zM12 9v6m-3-3h6'));
add('action.prepare',palette.grey,C(12,12,8)+P('M12 7v5l4 2M5 2L2 5m17-3 3 3'));
add('action.wait',palette.grey,R(7,4,3,16,1)+R(14,4,3,16,1));
add('item.melee_weapon',palette.grey,P('M4 20l5-5m-6-2 8 8M8 16l2 2M8 13L18 3h3v3L11 16'));
add('item.ranged_weapon',palette.grey,P('M4 3Q21 3 21 20M4 3l0 17h17M4 20L19 5m-5 0h5v5'));
add('item.firearm',palette.grey,P('M3 6h17v6H10l-2 7H3l3-7H3zM6 9h12M12 12v4h3l2-4M20 7h2v3h-2'));
add('item.throwable_area',palette.grey,P('M9 6h6v3l3 3v6a5 5 0 0 1-5 4h-2a5 5 0 0 1-5-4v-6l3-3zM12 6V3h5l2 2M6 15h12')+C(19,4,2));
add('item.ammunition',palette.grey,P('M7 2l3 4v12H4V6zM4 18h6v3H4zM17 2l3 4v12h-6V6zM14 18h6v3h-6z'));
add('item.jewelry',palette.grey,C(12,14,7)+P('M8 7l-2-3 3-3h6l3 3-2 3M6 4h12M9 1l3 6 3-6'));
add('item.clothing',palette.grey,P('M8 3L3 5 1 10l5 2v9h12v-9l5-2-2-5-5-2a4 4 0 0 1-8 0z'));
add('item.armor',palette.grey,P('M6 3h4l2 4 2-4h4l3 5-4 2v11H7V10L3 8zM7 12h10M7 16h10'));
add('item.scroll',palette.grey,P('M6 3h12a3 3 0 0 1 3 3v2h-4v10a3 3 0 0 1-3 3H4a3 3 0 0 1-3-3v-2h4V6a3 3 0 0 1 3-3M5 16h7v2a3 3 0 0 0 3 3M9 7h5m-5 4h5'));
add('item.spell',palette.grey,P('M3 5q5-2 9 2 4-4 9-2v15q-5-2-9 0-4-2-9 0zM12 7v13M7.5 8l1 2.5 2.5 1-2.5 1-1 2.5-1-2.5-2.5-1 2.5-1zM15 10h3m-3 4h3'));
add('item.consumable',palette.grey,P('M7 3h10v3H7zM9 6v4l-3 3v6a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2v-6l-3-3V6M7 15h10'));
add('item.gear',palette.grey,P('M8 7V5a4 4 0 0 1 8 0v2M5 7h14l2 5v8a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-8zM3 12h18M9 12v4h6v-4'));

export function tagIconInfo(entry,fallback='effect.modifier'){
 return catalog.get(entry?.primaryTag||entry?.tags?.[0])||catalog.get(fallback);
}
export function tagIcon(entry,fallback){
 const icon=tagIconInfo(entry,fallback);
 if(!icon.node){
  const node=document.createElementNS('http://www.w3.org/2000/svg','svg');
  for(const [name,value] of Object.entries({class:'tag-icon',viewBox:'0 0 24 24',width:17,height:17,fill:'none',stroke:'currentColor','stroke-width':1.65,'stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':true}))node.setAttribute(name,value);
  node.style.color=icon.tint;node.innerHTML=icon.svg;icon.node=node;
 }
 return icon.node.cloneNode(true);
}

// Canvas badges reuse the same paths and colors as the SVG icons.
export function drawTagIcon(ctx,icon,x,y,size){
 if(!icon.canvasPath){
  const path=new Path2D();
  for(const [,shape,attributes] of icon.svg.matchAll(/<(path|circle|rect) ([^>]+)\/>/g)){
   const attr=Object.fromEntries(Array.from(attributes.matchAll(/(\w+)="([^"]*)"/g),match=>[match[1],match[2]]));
   switch(shape){
    case 'path':path.addPath(new Path2D(attr.d));break;
    case 'circle':{
     const cx=Number(attr.cx),cy=Number(attr.cy),radius=Number(attr.r);
     path.moveTo(cx+radius,cy);path.arc(cx,cy,radius,0,Math.PI*2);
     break;
    }
    case 'rect':path.roundRect(Number(attr.x),Number(attr.y),Number(attr.width),Number(attr.height),Number(attr.rx));break;
   }
  }
  icon.canvasPath=path;
 }
 ctx.save();
 ctx.translate(x,y);ctx.scale(size/24,size/24);
 ctx.strokeStyle=icon.tint;ctx.lineWidth=1.65;ctx.lineCap='round';ctx.lineJoin='round';
 ctx.stroke(icon.canvasPath);
 ctx.restore();
}
