const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

test('operations separates bot identities, unanswered turns and missing data', async () => {
  const { summarizeActivity, turnDestination, inspectSession, elapsed } = await import('../web/src/pages/overview.ts');
  const online = { platform: 'feishu', configured: true, loaded: true, state: 'ready', binding_fingerprint: 'A' };
  const offline = { ...online, state: 'unavailable', binding_fingerprint: 'B' };
  const waiting = { state:'approval', queued:2 };
  const question = { state:'input', queued:1 };
  const active = { state:'running', queued:0 };
  const summary = summarizeActivity({ tasks:[waiting,question,active] },[online,offline]);
  assert.equal(summary.online,1);
  assert.deepEqual(summary.issues,[offline]);
  assert.deepEqual(summary.attention,[waiting,question]);
  assert.deepEqual(summary.executing,[active]);
  assert.equal(summary.queue,3);
  assert.equal(summarizeActivity({ tasks:[active], queued_total:4 }).queue,4);
  assert.equal(summarizeActivity().queue,undefined);
  assert.equal(summarizeActivity().online,undefined);
  assert.equal(inspectSession('my site','s1&bad'),'/chat/my%20site?session=s1%26bad');
  assert.equal(turnDestination({project:'demo',session_id:'s1',scoped:true}),null);
  assert.equal(turnDestination({project:'demo',session_id:'s2'}),'/chat/demo?session=s2');
  assert.equal(elapsed(61),'01:01');
  assert.equal(elapsed(-1),'—');
});

test('editing project footer never overwrites permissions, work directory or global language', async () => {
  const { projectPatch } = await import('../web/src/pages/Projects/projectSettings.ts');
  const snapshot = { name: 'demo', work_dir:'/var/empty', revision:'rev', settings:{language:'zh'}, agent_mode:'yolo' };
  const draft = {workDir:' /var/empty ',replyFooter:true,injectSender:false};
  assert.equal(projectPatch(null,draft),null);
  assert.equal(projectPatch({...snapshot, revision:undefined},draft),null);
  assert.equal(projectPatch(snapshot,draft),null);
  assert.deepEqual(projectPatch(snapshot,{...draft,replyFooter:false}),{revision:'rev',reply_footer:false});
});

test('all admin modules have translated strings and the same variables in every shipped language', () => {
  const base = path.join(__dirname,'../web/src/i18n');
  const langs = fs.readdirSync(path.join(base,'locales')).filter(f=>f.endsWith('.json')).map(f=>f.slice(0,-5)).sort();
  function shape(o) {
    if(typeof o==='string') { assert.ok(o.trim());return [...o.matchAll(/{{([^}]+)}}/g)].map(a=>a[1]).sort(); }
    return Object.fromEntries(Object.entries(o).map(([key,value])=>[key,shape(value)]));
  }
  for(const name of ['access','bots','center','chat','maintenance','runs']) {
    const bundle = JSON.parse(fs.readFileSync(path.join(base,'admin',name+'.json'),'utf-8'));
    assert.deepEqual(Object.keys(bundle).sort(),langs,name);
    for(const lang of langs)assert.deepEqual(shape(bundle[lang]),shape(bundle.en),name+' '+lang);
  }
});
