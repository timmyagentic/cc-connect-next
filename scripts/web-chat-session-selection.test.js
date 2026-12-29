const test = require('node:test');
const assert = require('node:assert/strict');

test('Web chat selects only its own default session', async () => {
  const { selectDefaultWebSession } = await import('../web/src/pages/Chat/sessionSelection.js');
  const sessions = [
    { id: 'external-newest', session_key: 'feishu:group:user' },
    { id: 'web-older', session_key: 'bridge:web-admin:demo' },
  ];

  assert.equal(selectDefaultWebSession(sessions, 'bridge:web-admin:demo')?.id, 'web-older');
});

test('Web chat starts empty when its own session does not exist', async () => {
  const { selectDefaultWebSession } = await import('../web/src/pages/Chat/sessionSelection.js');
  const sessions = [{ id: 'external', session_key: 'feishu:group:user' }];

  assert.equal(selectDefaultWebSession(sessions, 'bridge:web-admin:demo'), null);
});

test('Web chat reloads the active session when one key has multiple sessions', async () => {
  const { selectDefaultWebSession } = await import('../web/src/pages/Chat/sessionSelection.js');
  const sessions = [
    { id: 'newer-inactive', session_key: 'bridge:web-admin:demo', active: false },
    { id: 'older-active', session_key: 'bridge:web-admin:demo', active: true },
  ];

  assert.equal(selectDefaultWebSession(sessions, 'bridge:web-admin:demo')?.id, 'older-active');
});

test('Web chat activates a drawer selection before loading its history', async () => {
  const { loadSelectedSession } = await import('../web/src/pages/Chat/sessionSelection.js');
  const calls = [];
  const selected = { id: 'older', session_key: 'bridge:web-admin:demo' };

  const detail = await loadSelectedSession(
    'demo',
    selected,
    async (...args) => { calls.push(['switch', ...args]); },
    async (...args) => {
      calls.push(['load', ...args]);
      return { ...selected, history: [] };
    },
  );

  assert.deepEqual(calls, [
    ['switch', 'demo', selected.session_key, selected.id],
    ['load', 'demo', selected.id, 200],
  ]);
  assert.equal(detail.id, selected.id);
});

const selection = import('../web/src/pages/Chat/sessionSelection.js');
const web = { id: 's1', session_key: 'bridge:web-admin:demo', active: true };
const active = { id: 's12345678', session_key: 'feishu:group:user', active: true };
const older = { ...active, id: 's123456789', active: false };
const sessions = [web, active, older];

test('A session URL reads only the exact history, including an inactive sibling or the Web session', async () => {
  const { readSessionId, loadChatSession } = await selection;
  for (const target of sessions) {
    const calls = [];
    const id = readSessionId(`?session=${target.id}`);
    const detail = await loadChatSession('demo', sessions, id, async (...args) => {
      calls.push(args);
      return target;
    });
    assert.deepEqual(calls, [['demo', target.id, 200]]);
    assert.equal(detail, target);
  }
});

test('Missing, abbreviated, empty and duplicate session parameters never fall back to Web history', async () => {
  const { readSessionId, loadChatSession } = await selection;
  for (const search of ['?session=gone', '?session=s1234567', '?session=', '?session', '?session=s1&session=s2', '?session=%20s1']) {
    await assert.rejects(loadChatSession('demo', sessions, readSessionId(search), assert.fail), { code: 'unavailable' });
  }
  assert.equal(await loadChatSession('demo', sessions, readSessionId('?other=x'), async () => web), web);
  assert.equal(await loadChatSession('demo', [active, older], null, assert.fail), null);
  assert.equal(await loadChatSession('demo', [{ ...web, active: false }], null, assert.fail), null);
});

test('A rejected, stale or mismatched detail never becomes another session', async () => {
  const { loadChatSession, requireActiveSession } = await selection;
  const denied = Object.assign(new Error(), { status: 403 });
  await assert.rejects(loadChatSession('demo', sessions, older.id, async () => { throw denied; }), denied);
  for (const wrong of [active, { ...older, session_key: web.session_key }]) {
    await assert.rejects(loadChatSession('demo', sessions, older.id, async () => wrong), { code: 'changed' });
    assert.throws(() => requireActiveSession(older, wrong), { code: 'changed' });
  }
  assert.throws(() => requireActiveSession(older, older), { code: 'changed' });
  await assert.rejects(loadChatSession('demo', sessions, null, async () => ({ ...web, active: false })), { code: 'changed' });
});

test('Only the target and its active sibling block switching, not a live connection or another key', async () => {
  const { isSwitchBusy } = await selection;
  assert.equal(isSwitchBusy([{ ...web, busy: true }, { ...active, live: true }], older), false);
  assert.equal(isSwitchBusy([{ ...active, busy: true }], older), true);
  assert.equal(isSwitchBusy(sessions, { ...older, busy: true }), true);
});

function activation(overrides = {}) {
  return {
    signal: new AbortController().signal,
    getConfig: async () => ({ port: 1 }),
    switchSession: async () => ({ active_session_id: older.id }),
    getSession: async () => ({ ...older, active: true }),
    ...overrides,
  };
}

test('Continue checks Bridge and navigation before making any change', async () => {
  const { activatePreview } = await selection;
  const noWrites = { switchSession: assert.fail, getSession: assert.fail };
  await assert.rejects(activatePreview('demo', older, activation({ ...noWrites, getConfig: async () => null })), { code: 'bridgeRequired' });
  const navigation = new AbortController();
  const pending = activatePreview('demo', older, activation({ ...noWrites, signal: navigation.signal }));
  navigation.abort();
  await assert.rejects(pending, { name: 'AbortError' });
});

test('Continue requires an exact switch acknowledgement and matching active detail before enabling chat', async () => {
  const { activatePreview } = await selection;
  const busy = Object.assign(new Error(), { status: 409 });
  await assert.rejects(activatePreview('demo', older, activation({ switchSession: async () => { throw busy; }, getSession: assert.fail })), busy);
  for (const ack of [null, {}, { active_session_id: active.id }]) {
    await assert.rejects(activatePreview('demo', older, activation({ switchSession: async () => ack, getSession: assert.fail })), { code: 'changed' });
  }
  for (const detail of [active, older, { ...older, active: true, session_key: web.session_key }]) {
    await assert.rejects(activatePreview('demo', older, activation({ getSession: async () => detail })), { code: 'changed' });
  }
  const result = await activatePreview('demo', older, activation());
  assert.deepEqual(result.detail, { ...older, active: true });
});

test('Leaving during a switch or its readback never grants access or repeats a POST', async () => {
  const { activatePreview } = await selection;
  for (const leaveAt of ['switch', 'detail']) {
    const navigation = new AbortController();
    const calls = [];
    const pending = activatePreview('demo', older, activation({
      signal: navigation.signal,
      switchSession: async (...args) => {
        calls.push(['switch', ...args]);
        if (leaveAt === 'switch') navigation.abort();
        return { active_session_id: older.id };
      },
      getSession: async (...args) => {
        calls.push(['detail', ...args]);
        navigation.abort();
        return { ...older, active: true };
      },
    }));
    await assert.rejects(pending, { name: 'AbortError' });
    const expected = [['switch', 'demo', older.session_key, older.id]];
    if (leaveAt === 'detail') expected.push(['detail', 'demo', older.id, 200]);
    assert.deepEqual(calls, expected);
  }
});

test('Orphan history is readable but neither an orphan nor a busy session can be activated', async () => {
  const { loadChatSession, activatePreview } = await selection;
  const orphan = { ...older, session_key: '' };
  assert.equal(await loadChatSession('demo', [orphan], orphan.id, async () => orphan), orphan);
  const unavailable = activation({ getConfig: assert.fail, switchSession: assert.fail, getSession: assert.fail });
  await assert.rejects(activatePreview('demo', orphan, unavailable), { code: 'unavailable' });
  await assert.rejects(activatePreview('demo', { ...older, busy: true }, unavailable), { code: 'busy' });
});

test('Web chat never presents an inactive side session as the default writable conversation', async () => {
  const { selectDefaultWebSession } = await selection;
  assert.equal(selectDefaultWebSession([active, { ...web, active: false }], web.session_key), null);
});

test('A workspace-bound Web key keeps its old project history read-only and never auto-loads it', async () => {
  const { loadChatSession, activatePreview, requireActiveSession } = await selection;
  const root = { ...web, can_continue: false };
  assert.equal(await loadChatSession('demo', [root], null, assert.fail), null);
  assert.equal(await loadChatSession('demo', [web], null, async () => root), null);
  assert.equal(await loadChatSession('demo', [root], root.id, async () => root), root);
  assert.throws(() => requireActiveSession(web, root), { code: 'changed' });
  await assert.rejects(activatePreview('demo', root, activation({ getConfig: assert.fail, switchSession: assert.fail })), { code: 'unavailable' });
});

test('Only an ordered acknowledgement from this project and chat can advance the browser session ID', async () => {
  const { confirmsSelection } = await selection;
  const first = { type: 'session_selected', project: 'demo', session_key: web.session_key, previous_session_id: '', session_id: 's1', reason: 'created' };
  const next = { ...first, previous_session_id: 's1', session_id: 's2', reason: 'new' };
  const switched = { ...next, previous_session_id: 's2', session_id: 's3', reason: 'switch' };
  assert.equal(confirmsSelection(first, 'demo', web.session_key, ''), true);
  assert.equal(confirmsSelection(next, 'demo', web.session_key, 's1'), true);
  assert.equal(confirmsSelection(switched, 'demo', web.session_key, 's2'), true);
  for (const old of [first, switched, { ...next, project: 'other' }, { ...next, session_key: 'other' },
    { ...next, session_id: '' }, { ...next, type: 'reply' }, { ...next, reason: 'created' }]) {
    assert.equal(confirmsSelection(old, 'demo', web.session_key, 's1'), false);
  }
});
