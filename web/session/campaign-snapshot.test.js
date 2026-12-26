import test from 'node:test';
import assert from 'node:assert/strict';
import {bindCampaignSnapshots} from './campaign-snapshot.js';

test('campaign dialog downloads a private savegame and only applies the checked ZIP', async t => {
  const saved = globalThis.document;
  t.after(() => {globalThis.document = saved;});
  const nodes = {};
  const get = id => nodes[id] ??= {files: [], showModal(){}, close(){}};
  globalThis.document = {getElementById: get};
  const calls = [], downloads = [], entered = [];
  bindCampaignSnapshots({
    enter: value => entered.push(value),
    download: (...args) => downloads.push(args),
    fetch: async (url, opts) => {
      calls.push([url, opts.body]);
      return {ok:true, json:async () => url.endsWith('preview')
        ? {digest:opts.body.name, name:'Copy', mode:'archive', pendingActions:2} : {session:'new'}};
    }
  });
  const button = get('snapshotSubmit'), input = get('snapshotFile');
  get('campaignExport').onclick();
  await button.onclick();
  assert.deepEqual(downloads,[['/api/campaign/export','atlas-savegame.zip',{mode:'savegame',profile:'private'}]]);
  get('campaignExport').onclick();
  const mode=get('snapshotMode');
  assert.equal(get('snapshotLibrary').hidden,true);
  mode.value='library';mode.onchange();
  assert.equal(get('snapshotLibrary').hidden,false);
  assert.equal(get('snapshotMedia').checked,true);
  assert.equal(get('snapshotObstacles').checked,false);
  get('snapshotMedia').checked=false;get('snapshotMedia').onchange();
  assert.equal(get('snapshotMediaHint').hidden,true);
  get('snapshotObstacles').checked=true;
  await button.onclick();
  assert.deepEqual(downloads[1],['/api/definitions/package/export','atlas-export.zip',{includeMedia:'false',includeObstacles:'true'}]);
  get('campaignImport').onclick();
  assert.equal(button.disabled,true);
  for (const name of ['first','second']) {
    input.files = [{name}];
    input.onchange();
    assert.equal(button.textContent,'Проверить');
    await Promise.all([button.onclick(),button.onclick()]);
    assert.equal(button.textContent,'Создать копию');
    assert.match(get('snapshotStatus').textContent,/прервутся/);
    assert.equal(entered.length,0);
  }
  await button.onclick();
  assert.equal(calls.length,3);
  assert.deepEqual(calls.at(-1),['/api/campaign/import/apply?digest=second&name=Copy',input.files[0]]);
  assert.deepEqual(entered,[{session:'new'}]);
});
