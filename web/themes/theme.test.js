import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {themes, accents, current, paint, preferenceKey, applyAppearance, restoreAppearance, saveAppearance} from './theme.js';
import {artworkSpec} from '../scene/rendering.js';

function root() {
  const values = new Map();
  return {values, dataset:{}, style:{setProperty:(name,value) => values.set(name,value)}};
}

function contrast(a,b) {
  function luminance(hex) {
    const [r,g,b] = hex.slice(1).match(/../g).map(pair => Number.parseInt(pair,16)/255)
      .map(value => value <= .04045 ? value/12.92 : ((value+.055)/1.055)**2.4);
    return .2126*r + .7152*g + .0722*b + .05;
  }
  const ratio = luminance(a)/luminance(b);
  return Math.max(ratio,1/ratio);
}

test('palettes supply complete styles and readable text on controls and panels', () => {
  const ids = new Set(themes.map(item => item.id));
  assert.equal(ids.size, themes.length);
  for (const id of ['graphite','paper','matrix','naval','editorial','burgundy','industrial']) {
    assert.ok(ids.has(id), id);
  }
  for (const item of themes) {
    const page = root();
    applyAppearance(page,item);
    assert.equal(page.dataset.theme, item.id);
    for (const key of page.values.keys()) {
      assert.doesNotMatch(key, /radius|font|heading|tracking|spacing|gutter|gap|weight|control|mono/);
    }
    for (const key of ['bg','panel','raised','inset','border','muted','text','accent','on','ok','bad','warning','selected','map','mapline']) {
      assert.match(item.tokens[key], /^#[a-f0-9]{6}$/i, item.id + '.' + key);
    }
    for (const [type,surface] of [['on','accent'],['text','panel'],['muted','panel'],['accent','raised'],['text','selected']]) {
      assert.ok(contrast(paint[type],paint[surface]) >= 4.5, item.id + ' ' + type + '/' + surface);
    }
    assert.equal(paint, item.tokens);
  }
});

test('palette changes preserve token fonts, geometry and explicit campaign colors', () => {
  const page = root();
  const token = Object.freeze({name:'Друид',color:'#abcdef'});
  const fills = [];
  const ctx = {beginPath(){},arc(){},fill(){fills.push(this.fillStyle);},stroke(){},fillText(){}};
  const keys = new Set();
  for (const {id} of themes) {
    applyAppearance(page,{id,rounded:true});
    const spec = artworkSpec(token,null,64);
    keys.add(spec.key);
    spec.paint(ctx);
    assert.equal(ctx.font,'600 32px system-ui');
    assert.equal(fills.at(-1),token.color);
    assert.equal(spec.w,76);
    assert.equal(spec.h,76);
    assert.equal(ctx.strokeStyle,paint.text);
    assert.equal(page.values.has('--button-radius'),false);
  }
  assert.equal(keys.size,themes.length);
});

test('saved appearance ignores invalid legacy accents, survives reload and tolerates blocked storage', () => {
  const store = new Map([['atlas-interface-accent-v1','#123456']]);
  const browser = {localStorage:{getItem:k => store.get(k),setItem:(k,v) => store.set(k,v)}};
  const page = root();
  restoreAppearance(page,browser);
  assert.equal(current.id,'graphite');
  assert.equal(page.values.get('--accent'),'#f6a14e');
  applyAppearance(page,{id:'naval',rounded:true});
  assert.ok(saveAppearance(browser));
  assert.deepEqual(JSON.parse(store.get(preferenceKey)),{id:'naval'});
  applyAppearance(page,{id:'paper'});
  restoreAppearance(page,browser);
  assert.equal(current.id,'naval');
  assert.equal(page.values.has('--button-radius'),false);
  for (const value of ['{broken', 'null', '{"id":"removed","rounded":"true"}']) {
    store.set(preferenceKey,value);
    restoreAppearance(page,browser);
    assert.equal(current.id,'graphite');
    assert.equal(page.values.has('--button-radius'),false);
  }
  const blocked = {get localStorage(){throw Error('blocked');}};
  restoreAppearance(page,blocked);
  applyAppearance(page,{id:'burgundy'});
  assert.equal(saveAppearance(blocked),false);
  assert.equal(current.id,'burgundy');
});

test('manual accents survive reload and changing palette restores its own accent', () => {
  const page = root();
  for (const {id} of themes) {
    for (const choice of accents) {
      applyAppearance(page, {id,accent:choice.id});
      assert.equal(page.values.get('--accent'), paint.accent);
      assert.ok(contrast(paint.on,paint.accent) >= 4.5, id+' '+choice.id+' button');
      assert.ok(contrast(paint.accent,paint.raised) >= 4.5, id+' '+choice.id+' raised');
    }
  }
  const store = new Map([['atlas-interface-accent-v1',JSON.stringify('#86b6d6')]]);
  const browser = {localStorage:{getItem:k => store.get(k) ?? null,setItem:(k,v) => store.set(k,v)}};
  restoreAppearance(page,browser);
  assert.equal(paint.accent,'#86b6d6');
  const spec = () => artworkSpec({name:'Друид'},null,64).key;
  const before = spec();
  applyAppearance(page,{id:current.id,accent:'sage'});
  assert.notEqual(before,spec());
  assert.ok(saveAppearance(browser));
  restoreAppearance(page,browser);
  assert.equal(paint.accent,'#c2d89b');
  applyAppearance(page,{id:'paper'});
  assert.ok(saveAppearance(browser));
  restoreAppearance(page,browser);
  assert.equal(paint.accent,current.tokens.accent);
});

test('each linked stylesheet resolves and all theme variables are available in every palette', () => {
  const web = new URL('../',import.meta.url);
  const html = readFileSync(new URL('index.html',web),'utf8');
  assert.ok(html.includes('src="/themes/start.js"'));
  const sheets = [...html.matchAll(/<link rel="stylesheet" href="\/([^"]+)"/g)].map(m=>m[1]);
  assert.ok(sheets.includes('themes/tokens.css'));
  assert.equal(sheets.length,new Set(sheets).size);
  const css = sheets.map(name => {
    const content = readFileSync(new URL(name,web),'utf8');
    assert.equal(content.split('{').length, content.split('}').length, name);
    if (!name.startsWith('themes/')) assert.doesNotMatch(content, /#[\da-f]{3,8}\b|\brgba?\(/i, name);
    return content;
  }).join('\n');
  const declared = new Set([...css.matchAll(/(--[\w-]+)\s*:/g)].map(m=>m[1]));
  const dynamic = new Set(['--swatch','--bestiary-tile','--media-row']);
  for (const item of themes) {
    const page = root();
    applyAppearance(page,item);
    for (const [,name] of css.matchAll(/var\((--[\w-]+)\)/g)) {
      assert.ok(page.values.has(name) || declared.has(name) || dynamic.has(name), item.id + ' ' + name);
    }
  }
});
