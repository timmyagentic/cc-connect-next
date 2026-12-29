const test = require('node:test');
const assert = require('node:assert/strict');
const strings = require('../web/src/i18n/admin/runs.json');

const display = import('../web/src/pages/Cron/runDisplay.js');

test('Run timestamps preserve the scheduled instant and suppress zero dates', async () => {
  const { runTime, runDuration } = await display;
  for (const value of ['', undefined, '0001-01-01T00:00:00Z', 'bad']) assert.equal(runTime(value, 'en'), '');
  const summer = runTime('2026-09-19T15:00:00-04:00', 'en');
  assert.ok(summer);
  assert.equal(summer, runTime('2026-09-19T19:00:00Z', 'en'));
  assert.notEqual(summer, runTime('2026-09-19T15:00:00Z', 'en'));
  for (const ms of [undefined, null, -1]) assert.equal(runDuration(ms, 'en'), '');
  assert.match(runDuration(0, 'en'), /^0\s*ms$/);
  assert.match(runDuration(1500, 'en'), /^1\.5\s*(s|sec)$/);
});

test('A result opens the exact management session, not a project default or agent session', async () => {
  const { resultPath } = await display;
  const run = { execution_status: 'succeeded', agent_session_id: 'not-a-web-session' };
  assert.equal(resultPath('base', run), '');
  run.session_id = 's1&private';
  assert.equal(resultPath('team/a', run), '/chat/team%2Fa?session=s1%26private');
  assert.equal(resultPath('base', { ...run, execution_status: 'not_started' }), '');
});

test('Retry requires explicit server permission and a consistent preflight failure', async () => {
  const { canRetryRun } = await display;
  const preflight = { can_retry: true, scheduler_status: 'failed', execution_status: 'not_started', delivery_status: 'not_sent' };
  assert.ok(canRetryRun(preflight));
  for (const changes of [
    { can_retry: false }, { can_retry: undefined }, { scheduler_status: 'timed_out' },
    { scheduler_status: 'interrupted' }, { execution_status: 'running' }, { execution_status: 'failed' },
    { execution_status: 'unknown' }, { execution_started_at: '2026-12-18T17:30:00Z' },
    { delivery_status: 'unknown' }, { delivery_status: 'unconfirmed' }, { terminal_status: 'succeeded' },
  ]) assert.equal(canRetryRun({ ...preflight, ...changes }), false, JSON.stringify(changes));
});

test('Run history has complete states, confirmation and setup text in every locale', () => {
  for (const locale of ['en', 'zh', 'zh-TW', 'ja', 'es', 'ko']) {
    const copy = strings[locale];
    assert.deepEqual(Object.keys(copy).sort(), Object.keys(strings.en).sort());
    for (const group of ['reason', 'status', 'trigger']) {
      assert.deepEqual(Object.keys(copy[group]).sort(), Object.keys(strings.en[group]).sort());
      for (const value of Object.values(copy[group])) assert.ok(value.trim());
    }
    assert.match(copy.confirmRetry, /\{\{name\}\}/);
    assert.match(copy.configure, /config\.toml/);
    for (const name of ['privacy', 'restart', 'empty', 'readError', 'reload', 'uncertain']) assert.ok(copy[name].trim());
  }
});

test('A rejected retry is distinguishable from a lost response', async () => {
  const { retryFailureNotice } = await display;
  assert.equal(retryFailureNotice({ status: 409 }), 'rejected');
  assert.equal(retryFailureNotice(new TypeError('fetch failed')), 'uncertain');
  assert.equal(retryFailureNotice({ status: 503 }), 'uncertain');
  for (const locale of Object.values(strings)) assert.ok(locale.rejected && locale.rejected !== locale.uncertain);
});
