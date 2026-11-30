import test from 'node:test';
import assert from 'node:assert/strict';
import {draftSelection,RulesetDraftEditor} from './ruleset-draft.js';

test('TOML selection converts UTF-8 byte offsets and CRLF for the editor',()=>{
  const source='# Текст 😀\r\ngrant = "effect.a"\r\n';
  const reference='effect.a';
  const bytes=new TextEncoder().encode(source.slice(0,source.indexOf(reference))).length;
  const normalized=source.replaceAll('\r\n','\n');
  const [start,end]=draftSelection(source,{start:bytes,end:bytes+reference.length});
  assert.equal(normalized.slice(start,end),reference);
});

test('resolver navigates independently, queues deletion and submits manual edits for rechecking',()=>{
  class Element {
    constructor(){this.children=[];this.value='';}
    append(...children){this.children.push(...children);}
    replaceChildren(...children){this.children=children;}
    setAttribute(){}
    focus(){}
    setSelectionRange(start,end){this.selection=[start,end];}
  }
  const originalDocument=globalThis.document;
  const originalStyle=globalThis.getComputedStyle;
  globalThis.document={createElement:()=>new Element()};
  globalThis.getComputedStyle=()=>({lineHeight:'20px'});
  try{
    let checks=0,cancels=0;
    const editor=new RulesetDraftEditor({onCheck:()=>checks++,onCancel:()=>cancels++});
    const draft={edits:{},delete:[]};
    const a={file:'a.toml',kind:'action',id:'a'},b={file:'b.toml',kind:'action',id:'b'};
    const data={
      draftSources:{'a.toml':'grant = "effect.x"','b.toml':'grant = "effect.y"'},
      errors:[a,b].map(entity=>({file:entity.file,message:'Unknown effect',location:{start:9,end:17,entity}})),
    };
    assert.equal(editor.render(data,draft),true);
    assert.equal(editor.selectedFile,'a.toml');
    assert.equal(editor.text.value.slice(...editor.text.selection),'effect.x');
    editor.next.onclick();
    assert.equal(editor.selectedFile,'b.toml');
    assert.equal(checks,0);
    editor.remove.onclick();
    assert.deepEqual(draft.delete,[b]);
    assert.equal(checks,1);
    editor.render({...data,errors:[data.errors[0]]},draft);
    editor.text.value='grant = "effect.keep"';
    editor.text.oninput();
    assert.equal(editor.remove.disabled,true);
    editor.next.onclick();
    assert.equal(draft.edits['a.toml'],'grant = "effect.keep"');
    assert.equal(checks,2);
    editor.panel.children.at(-1).children.at(-1).onclick();
    assert.equal(cancels,1);
  }finally{
    globalThis.document=originalDocument;
    globalThis.getComputedStyle=originalStyle;
  }
});
