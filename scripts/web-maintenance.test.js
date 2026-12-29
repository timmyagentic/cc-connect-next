const test = require('node:test');
const assert = require('node:assert/strict');

const settings = () => import('../web/src/pages/System/settingsModel.ts');
const original = {
  revision: 'saved-1', language: 'zh', attachment_send: 'on', log_level: 'info',
  idle_timeout_mins: 120, thinking_messages: true, thinking_max_len: 240,
  tool_messages: false, tool_max_len: 400, stream_preview_enabled: true,
  stream_preview_interval_ms: 1000, rate_limit_max_messages: 50, rate_limit_window_secs: 60,
  queue_max_depth: 5,
};

test('a failed, partial or unversioned settings load never enables saving defaults', async () => {
  const { validSettings, settingsPatch } = await settings();
  for (const invalid of [null, undefined, {}, { ...original, revision: '' },
    { ...original, language: null }, { ...original, thinking_messages: undefined }]) {
    assert.equal(validSettings(invalid), false);
    assert.equal(settingsPatch(invalid, original), null);
  }
});

test('settings PATCH keeps the loaded revision and only edited fields, including false and zero', async () => {
  const { settingsPatch } = await settings();
  assert.equal(settingsPatch(original, { ...original }), null);
  assert.equal(settingsPatch(original, { ...original, idle_timeout_mins: NaN }), null);
  assert.equal(settingsPatch(original, { ...original, rate_limit_window_secs: 0 }), null);
  assert.equal(settingsPatch(original, { ...original, thinking_max_len: 3.9 }), null);
  assert.equal(settingsPatch(original, { ...original, thinking_max_len: 2147483648 }), null);
  assert.equal(settingsPatch(original, { ...original, idle_timeout_mins: 153722868 }), null);
  assert.deepEqual(settingsPatch(original, {
    ...original, revision: 'other', thinking_messages: false, idle_timeout_mins: 0, queue_max_depth: 99,
  }), { revision: 'saved-1', thinking_messages: false, idle_timeout_mins: 0 });
});

test('config summary rejects unmarked and legacy responses', async () => {
  const { readSummary } = await settings();
  for (const invalid of [null, '{}', { content: '{}' }, { redacted: false, content: '{}' },
    { redacted: true, content: 'unfiltered text' }, { redacted: true, content: {} },
    { redacted: true, content: '{"token":"unexpected"}' }, { redacted: true, content: '{"language":"unexpected"}' }]) {
    assert.throws(() => readSummary(invalid));
  }
  assert.deepEqual(JSON.parse(readSummary({ redacted: true, content: '{"language":"en"}' })), { language: 'en' });
});

test('a partial PATCH reply cannot be presented as applied or silently reused', async () => {
  const { validSave } = await settings();
  const patch = { revision: 'saved-1', tool_messages: true };
  const updated = { ...original, tool_messages: true, revision: 'saved-2', apply: { live: [], reload: ['tool_messages'], restart: [] } };
  assert.equal(validSave(updated, patch), true);
  assert.equal(validSave({ ...updated, tool_messages: false }, patch), false);
  assert.equal(validSave({ ...updated, apply: { live: [], reload: ['attachment_send'], restart: [] } },
    { revision: original.revision, attachment_send: '' }), true);
  assert.equal(validSave({ ...updated, revision: undefined }, patch), false);
  assert.equal(validSave({ ...updated, apply: null }, patch), false);
  assert.equal(validSave({ ...updated, apply: { ...updated.apply, reload: [] } }, patch), false);
});

const maintenance = () => import('../web/src/pages/System/maintenanceModel.ts');
const bots = ['one', 'two'].map(binding_fingerprint => ({ project: 'demo', platform: 'feishu', binding_fingerprint,
  name: binding_fingerprint, configured: true }));
const before = '2026-01-10T09:00:00Z';
const platforms = bots.map(({ binding_fingerprint }) => ({ name: 'feishu', state: 'ready', binding_fingerprint }));
const online = { started_at: '2026-01-10T09:02:00Z', ready: true, projects: [{ name: 'demo', ready: true, platforms }] };
const state = { active_tasks: 0, current_version: 'v1.1.0', channel: 'stable', installation: 'standalone',
  update: { stage: 'available', id: 'plan', target_version: 'v1.2.0', can_confirm: true, can_cancel: true } };

test('restart requires a new service and every exact configured bot, not just overall health', async () => {
  const { verifyHealth } = await maintenance();
  assert.equal(verifyHealth(before, bots, online).ready, true);
  for (const started_at of [before, undefined, 'invalid', '2026-01-10T08:58:00Z']) {
    assert.equal(verifyHealth(before, bots, { ...online, started_at }).ready, false);
  }
  for (const change of [{ name: 'lark' }, { state: 'standby' }, { state: 'unavailable' }, { state: 'starting' },
    { binding_fingerprint: 'one' }, { binding_fingerprint: 'other' }]) {
    const project = { ...online.projects[0], platforms: [platforms[0], { ...platforms[1], ...change }] };
    assert.equal(verifyHealth(before, bots, { ...online, projects: [project] }).ready, false);
  }
  assert.equal(verifyHealth(before, [], online).ready, false);
  assert.equal(verifyHealth(before, bots, { ...online, projects: [] }).ready, false);
  assert.equal(verifyHealth(before, bots, { ...online, projects: [{ ...online.projects[0], name: 'other' }] }).ready, false);
});

test('restarts require idle service; updates only confirm the current exact, unexpired server plan', async () => {
  const { serviceBusy, planFor, cancelId, targetRunning } = await maintenance();
  assert.equal(serviceBusy(state), false);
  assert.equal(serviceBusy({ ...state, active_tasks: 1 }), true);
  assert.equal(serviceBusy({ ...state, reason: 'busy' }), true);
  const plan = { id: 'plan', channel: 'stable', target_version: 'v1.2.0' };
  assert.deepEqual(planFor(state), plan);
  assert.deepEqual(planFor({ ...state, active_tasks: 2 }), plan);
  for (const change of [{ can_confirm: false }, { id: '' }, { target_version: '' },
    { expires_at: before }, { expires_at: 'invalid' }, { stage: 'failed' }]) {
    assert.equal(planFor({ ...state, update: { ...state.update, ...change } }), null);
  }
  assert.equal(cancelId(state), 'plan');
  const installing = { ...state, update: { ...state.update, stage: 'installing' } };
  assert.equal(serviceBusy(installing), true);
  assert.equal(cancelId(installing), null);
  assert.equal(targetRunning(plan, state), false);
  const done = { ...state, current_version: '1.2.0', update: { ...state.update, stage: 'completed' } };
  assert.equal(targetRunning(plan, done), true);
  assert.equal(targetRunning(plan, { ...done, current_version: 'v1.2.0-beta.2' }), false);
  assert.equal(targetRunning(plan, { ...done, update: { ...done.update, target_version: 'v1.3.0' } }), false);
  assert.equal(targetRunning(plan, { ...done, update: { ...done.update, connections_pending: true } }), false);
});

test('lost restart response and an unchanged process stay unverified; retry only re-reads health', async () => {
  const { verifyService } = await maintenance();
  const baseline = { before, bots };
  const reads = [];
  const snapshots = [null, { ...online, started_at: before }, online];
  const verify = () => verifyService(baseline, new AbortController().signal,
    async () => { reads.push('maintenance'); return state; }, async signal => {
      reads.push('health');
      assert.equal(signal.aborted, false);
      const snapshot = snapshots.shift();
      if (!snapshot) throw new Error('service is restarting');
      return snapshot;
    }, () => {}, () => {}, 1);
  assert.equal(await verify(), 'unverified');
  assert.equal(await verify(), 'unverified');
  assert.equal(await verify(), 'verified');
  assert.deepEqual(reads, ['health', 'health', 'health']);
});

test('an accepted update is not completion: verify the running target and connections after restart', async () => {
  const { planFor, verifyService } = await maintenance();
  const baseline = { before, bots, plan: planFor(state) };
  const verify = (stage, patch = {}, health = online) => verifyService(baseline, new AbortController().signal,
    async () => ({ ...state, current_version: 'v1.2.0', update: { ...state.update, stage, ...patch } }),
    async () => health, () => {}, () => {}, 1);
  assert.equal(await verify('waiting'), 'unverified');
  assert.equal(await verify('restarting'), 'unverified');
  assert.equal(await verify('cancelled'), 'stopped');
  assert.equal(await verify('failed'), 'stopped');
  assert.equal(await verify('completed', { id: 'another' }), 'changed');
  assert.equal(await verify('completed', { connections_pending: true }), 'unverified');
  assert.equal(await verify('completed', {}, { ...online, started_at: before }), 'unverified');
  assert.equal(await verify('completed'), 'verified');
});

test('navigation aborts verification and late responses cannot overwrite a new page', async () => {
  const { verifyService } = await maintenance();
  const request = new AbortController();
  let reads = 0, proof = 0;
  const outcome = await verifyService({ before, bots }, request.signal, async () => state,
    async signal => {
      reads++;
      request.abort();
      assert.equal(signal.aborted, true);
      return online;
    }, () => {}, () => proof++);
  assert.equal(outcome, 'unverified');
  assert.equal(reads, 1);
  assert.equal(proof, 0);
});

test('notification choice must be explicit and unique in this project; clearing is a distinct action', async () => {
  const { canSaveNotice } = await maintenance();
  const item = { project: 'demo', binding: '', selected: '', can_save: true, bots: [{ binding: 'a' }, { binding: 'b' }] };
  assert.equal(canSaveNotice(item, ''), false);
  assert.equal(canSaveNotice(item, 'a'), true);
  assert.equal(canSaveNotice({ ...item, binding: 'a' }, 'a'), false);
  assert.equal(canSaveNotice({ ...item, binding: 'missing' }, ''), true);
  assert.equal(canSaveNotice({ ...item, can_save: false }, 'a'), false);
  assert.equal(canSaveNotice(item, 'unknown'), false);
  assert.equal(canSaveNotice({ ...item, bots: [...item.bots, { binding: 'a' }] }, 'a'), false);
});

test('the settings page only requests a redacted config on demand and has no service writes', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const read = file => fs.readFileSync(path.join(__dirname, '../web/src', file), 'utf8');
  const source = read('pages/System/Config.tsx');
  const api = read('api/settings.ts');
  assert.doesNotMatch(source + api, /api\.raw\(|['"]\/config['"]|restartSystem|reloadConfig/);
  assert.match(source, /if \(!open\) return;[\s\S]*?getConfigSummary\(request.signal\)/);
  assert.match(api, /['"]\/config\?redacted=1['"]/);
});

test('maintenance covers all six languages including interpolation and update progress', () => {
  const copy = require('../web/src/i18n/admin/maintenance.json');
  function signature(obj) {
    const keys = {};
    for (const [key, value] of Object.entries(obj)) {
      if (typeof value === 'string') {
        assert.ok(value.trim(), key);
        keys[key] = (value.match(/{{\w+}}/g) || []).sort();
      } else keys[key] = signature(value);
    }
    return keys;
  }
  for (const language of ['en', 'zh', 'zh-TW', 'ja', 'es', 'ko']) {
    assert.deepEqual(signature(copy[language]), signature(copy.en), language);
    for (const stage of ['idle', 'checking', 'up_to_date', 'available', 'expired', 'waiting', 'downloading',
      'verifying-package', 'installing', 'verifying', 'restarting', 'completed', 'failed', 'cancelled']) {
      assert.ok(copy[language].stage[stage], `${language}:${stage}`);
    }
  }
});

test('a ready or standby web bridge is not an extra bot when verifying restart', async () => {
  const { verifyHealth } = await maintenance();
  for (const state of ['standby', 'ready']) {
    const project = { ...online.projects[0], platforms: [...platforms, { name: 'bridge', state }] };
    assert.equal(verifyHealth(before, bots, { ...online, projects: [project] }).ready, true);
    assert.equal(verifyHealth(before, bots, { ...online, ready: false, projects: [project] }).ready, false);
    const extra = { ...project, platforms: [...project.platforms, { ...platforms[0], binding_fingerprint: 'extra' }] };
    assert.equal(verifyHealth(before, bots, { ...online, projects: [extra] }).ready, false);
  }
});

test('notification PATCH includes the originally displayed binding even in automatic mode', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const read = file => fs.readFileSync(path.join(__dirname, '../web/src', file), 'utf8');
  assert.match(read('pages/System/useMaintenance.ts'), /saveNotice\(project, binding, displayed\.binding,/);
  assert.match(read('api/maintenance.ts'), /'PATCH', '\/maintenance\/notice', \{ project, binding, previous \}/);
});
