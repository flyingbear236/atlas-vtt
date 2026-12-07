export function outcomeText(outcome,text,tag='span',className=''){
 const node=document.createElement(tag);
 if(className)node.className=className;
 node.textContent=text;
 if(typeof outcome.color==='string'&&/^#[0-9a-f]{6}$/i.test(outcome.color))node.style.color=outcome.color;
 return node;
}

export function outcomeLines(outcome,labelClass=''){
 const lines=[outcomeText(outcome,outcome.name,'strong',labelClass)];
 if(outcome.message)lines.push(outcomeText(outcome,outcome.message,'span','action-outcome-message'));
 return lines;
}
