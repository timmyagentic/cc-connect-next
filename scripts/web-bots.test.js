const test = require('node:test');
const assert = require('node:assert/strict');
const strings = require('../web/src/i18n/admin/bots.json');
const model = import('../web/src/pages/Bots/model.ts');

const bot = {
  name: 'Assistant', project: 'Test 2', platform: 'feishu', binding_fingerprint: 'a'.repeat(64),
  app_id: 'cli_alpha', open_url: 'https://applink.feishu.cn/client/bot/open?appId=cli_alpha',
  loaded: true, configured: true, state: 'ready', platform_index: 2, default_config: true,
};

test('same-name bots and activity require project, platform and fingerprint, never order', async () => {
  const { botQuery, resolveBots, matchesBot } = await model;
  const target = { ...bot, project: '项目 & + /' };
  const others = [bot, { ...target, platform: 'lark' }, { ...target, binding_fingerprint: 'b'.repeat(64) }];
  const params = new URLSearchParams(botQuery(target));
  assert.deepEqual(Object.fromEntries(params), { project: target.project, platform: target.platform, bot: target.binding_fingerprint });
  assert.equal(resolveBots([...others, target], params).selected, target);
  for (const other of others) assert.equal(matchesBot(target, other), false);
  assert.equal(matchesBot(target, { ...target, received_at: '2026-01-01T12:00:00Z' }), true);
  assert.equal(resolveBots([target, bot], new URLSearchParams()).selected, undefined);
  assert.equal(resolveBots([target], new URLSearchParams()).selected, target);
});

test('stale, partial, duplicate and unknown targets fail closed even with a single bot', async () => {
  const { botQuery, resolveBots } = await model;
  const params = new URLSearchParams(botQuery(bot));
  for (const field of ['bot', 'platform', 'project']) {
    for (const mutation of ['delete', 'append', 'set']) {
      const bad = new URLSearchParams(params);
      if (mutation === 'delete') bad.delete(field);
      else bad[mutation](field, 'other');
      assert.ok(!resolveBots([bot], bad).selected);
    }
  }
  for (const candidates of [[bot, bot], [{ ...bot, reason: 'ambiguous_binding' }], [{ ...bot, binding_fingerprint: '' }]]) {
    const { choices, selected } = resolveBots(candidates, params);
    assert.equal(choices.length, 0);
    assert.ok(!selected);
  }
});

test('saved, standby or unknown bindings never count as a live connection', async () => {
  const { botState } = await model;
  assert.equal(botState(bot), 'ready');
  assert.equal(botState({ ...bot, loaded: false }), 'not_loaded');
  assert.equal(botState({ ...bot, state: 'standby' }), 'standby');
  assert.equal(botState({ ...bot, state: 'new-state' }), 'unknown');
  assert.equal(botState({ ...bot, loaded: undefined }), 'unknown');
});

test('open link identifies this bot on the right domain; avatars must be unsigned public images', async () => {
  const { canOpenBot, safeAvatar } = await model;
  assert.equal(canOpenBot(bot), true);
  for (const overrides of [
    { app_id: 'cli_beta' }, { platform: 'lark' }, { group_only: true }, { allow_from: 'closed' },
    { open_url: bot.open_url + '&appId=cli_beta' }, { open_url: bot.open_url.replace('https://', 'https://a@') },
    { open_url: bot.open_url.replace('feishu.cn', 'feishu.cn.example.org') },
  ]) assert.equal(canOpenBot({ ...bot, ...overrides }), false);
  const good = 'https://cdn.feishucdn.com/bot/image.png';
  assert.equal(safeAvatar(good), good);
  for (const raw of [good + '?signed=1', good.replace('https:', 'http:'), good.replace('cdn.', 'user@'),
    good.replace('cdn.com/', 'cdn.com.evil.test/'), good.replace('/bot/', '/../'), 'data:image/png;base64,abc']) {
    assert.equal(safeAvatar(raw), undefined);
  }
});

test('repair command requires the exact configured CLI slot and a shell-safe project name', async () => {
  const { repairCommand } = await model;
  assert.equal(repairCommand(bot), 'codex-on-lark lark-cli setup --project "Test 2" --platform-index 2');
  assert.match(repairCommand({ ...bot, project: '测试项目' }), /"测试项目"/);
  for (const overrides of [
    { configured: false }, { platform_index: 0 }, { platform_index: undefined }, { platform_index: 2.1 },
    { default_config: undefined }, { default_config: false }, { reason: 'ambiguous_binding' }, { binding_fingerprint: '' },
    ...['a; b', 'a"', '$(date)', 'a\nnext', 'a%PATH%', 'x`date`', '--flag'].map(project => ({ project })),
  ]) assert.equal(repairCommand({ ...bot, ...overrides }), undefined);
});

test('diagnostics do not promote missing, duplicate, skipped or unknown checks; report only contains known codes', async () => {
  const { diagnosticRows, diagnosticReport } = await model;
  const checks = [
    { id: 'bot_connection', state: 'ok', raw: '/private/path' },
    { id: 'codex_login', state: 'ok' }, { id: 'codex_login', state: 'error' },
    { id: 'mac_screen_recording', state: 'skipped', detail: 'not_macos' },
    { id: 'lark_identity', state: 'error', detail: 'mismatch', remediation: 'check_profile' },
    { id: 'work_dir', state: 'private', detail: '/private/path', remediation: 'private data' },
    { id: 'private', state: 'ok' },
  ];
  const rows = diagnosticRows(checks);
  assert.equal(rows.length, 9);
  assert.deepEqual(rows.filter(row => row.state === 'ok').map(row => row.id), ['bot_connection']);
  const report = diagnosticReport(checks);
  assert.match(report, /lark_identity · error · mismatch · check_profile/);
  assert.match(report, /codex_login · unknown/);
  assert.match(report, /mac_screen_recording · skipped · not_macos/);
  assert.match(report, /lark_skills · unknown/);
  assert.doesNotMatch(report, /private/);
});

test('all six bot translations have the same keys, diagnostic labels and parameters', async () => {
  const { diagnosticRows } = await model;
  const keys = obj => Object.fromEntries(Object.entries(obj).map(([key, value]) => {
    if (typeof value === 'object') return [key, keys(value)];
    assert.ok(value.trim().length);
    return [key, (value.match(/{{\w+}}/g) || []).sort()];
  }));
  for (const lang of ['en', 'zh', 'zh-TW', 'ja', 'es', 'ko']) {
    assert.deepEqual(keys(strings[lang]), keys(strings.en));
    for (const { id } of diagnosticRows([])) assert.ok(strings[lang].check[id]);
  }
});

test('bot activity never links a scoped workspace turn to a same-ID project session', async () => {
  const { botTurnDestination } = await model;
  const project = { ...bot, session_id: 's1' };
  const workspace = { ...project, scoped: true };
  const otherBot = { ...project, binding_fingerprint: 'b'.repeat(64) };
  assert.equal(botTurnDestination(bot, { tasks: [workspace], recent: [project] }), null);
  assert.equal(botTurnDestination(bot, { tasks: [otherBot], recent: [workspace, project] }), null);
  assert.equal(botTurnDestination(bot, { tasks: [otherBot], recent: [] }), null);
  assert.equal(botTurnDestination(bot, { tasks: [otherBot], recent: [project] }), '/chat/Test%202?session=s1');
});

test('missing sender or chat policies are unknown, not a wildcard allow rule', async () => {
  const { accessScope } = await model;
  for (const missing of [undefined, null, '', '  ', ',', '*,ou_a']) {
    assert.equal(accessScope(missing).key, 'unknown');
  }
  assert.equal(accessScope('*').key, 'unrestricted');
  assert.equal(accessScope('closed').key, 'closed');
  assert.equal(accessScope('restricted').key, 'restricted');
  assert.deepEqual(accessScope('ou_a, ou_b'), { key: 'allowList', count: 2 });
  assert.deepEqual(accessScope('oc_demo'), { key: 'allowList', count: 1 });
});

test('saved tool verification is independent from the loaded bot profile and its cache', async () => {
  const { toolEvidence } = await model;
  const cached = { ...bot, tools_state: 'ready' };
  const pending = { ...cached, tools_pending: true, settings_pending: true };
  assert.deepEqual(toolEvidence(pending, 'verified'), { saved: 'verified', runtime: 'pending', restart: true });
  assert.deepEqual(toolEvidence({ ...pending, tools_state: 'unavailable' }, 'verified'),
    { saved: 'verified', runtime: 'unavailable', restart: true });
  assert.deepEqual(toolEvidence({ ...cached, loaded: false }, 'verified'),
    { saved: 'verified', runtime: 'not_loaded', restart: true });
  assert.deepEqual(toolEvidence(cached, 'verified', true), { saved: 'verified', runtime: 'unknown', restart: false });
  assert.equal(toolEvidence(bot, 'verified').runtime, 'unknown');
  assert.equal(toolEvidence(cached, 'unavailable').runtime, 'ready');
  assert.equal(toolEvidence(cached).saved, 'unknown');
  assert.equal(toolEvidence({ ...cached, configured: false }).saved, 'not_configured');
  assert.equal(toolEvidence({ ...cached, settings_pending: true }).runtime, 'ready');
});

test('a pending tool profile is a diagnostic warning with restart guidance, not a successful probe', async () => {
  const { diagnosticReport } = await model;
  const check = { id: 'lark_identity', state: 'warning', detail: 'profile_pending', remediation: 'restart_service' };
  assert.match(diagnosticReport([check]), /lark_identity · warning · profile_pending · restart_service/);
  for (const copy of Object.values(strings)) {
    assert.ok(copy.detail.profile_pending && copy.savedIdentity && copy.runtimeIdentity && copy.checkRuntime);
  }
});
