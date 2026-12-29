const test = require('node:test');
const assert = require('node:assert/strict');
const model = () => import('../web/src/pages/Access/accessModel.ts');
const bot = { type: 'feishu', editable: true, binding_fingerprint: 'first', allow_from: 'ou_owner', allow_chat: 'oc_one' };
const other = { ...bot, binding_fingerprint: 'second', allow_from: 'ou_second' };
const project = { name: 'QA', bots: [bot, other], editable: true, admin_from: 'ou_owner', users: null, disabled_commands: ['shell'], mode: 'suggest', modes: ['suggest', 'yolo'] };
const read = { projects: [project], commands: ['shell'], revision: 'r1' };

test('access links do not silently switch bots, projects or platform aliases', async () => {
  const { resolveScope } = await model();
  const lookup = (url, projects = [project]) => resolveScope(projects, new URLSearchParams(url));
  assert.equal(lookup('project=QA&bot=second').bot, other);
  assert.equal(lookup('project=QA').bot, undefined);
  assert.equal(lookup('project=QA&bot=second&platform=feishu').bot, other);
  for (const bad of ['project=QA&bot=first&bot=second', 'project=QA&platform=lark&bot=first', 'project=QA&bot=stale',
    'bot=first', 'project=QA&bot=', 'project=missing', 'project=QA&project=QA', 'project=QA&platform=feishu']) {
    assert.equal(lookup(bad).stale, true, bad);
    assert.equal(lookup(bad).bot, undefined, bad);
  }
  assert.equal(lookup('project=QA&bot=first', [{ ...project, bots: [bot, bot] }]).stale, true);
  assert.equal(lookup('project=QA', [project, project]).stale, true);
});

test('permission patches use one exact binding, only dirty fields and explicit field-specific risks', async () => {
  const { accessDraft, accessChanges } = await model();
  const draft = accessDraft(project, other);
  const build = changes => accessChanges('r1', project, other, { ...draft, ...changes });
  assert.deepEqual(build({}).fields, []);
  assert.deepEqual(build({ disabled_commands: [] }).patch, { revision: 'r1', project: 'QA', disabled_commands: [] });
  assert.deepEqual(build({ allow_chat: ['oc_two'] }).patch, {
    revision: 'r1', project: 'QA', bot: { type: 'feishu', binding_fingerprint: 'second', allow_chat: 'oc_two' },
  });
  const changes = build({ allow_from: [], allow_chat: ['*'], admin_from: ['*'], mode: 'yolo' });
  assert.deepEqual(changes.risks, ['allow_from', 'allow_chat', 'admin_from', 'full_access']);
  assert.equal(changes.patch.bot.allow_from, '');
  assert.equal(changes.patch.confirm_risks, undefined);
  assert.throws(() => accessChanges('r1', project, undefined, draft));
  assert.equal(build({ users: { default_role: 'member', roles: { member: { user_ids: ['*'], disabled_commands: [] } } } }).risks[0], 'role_wildcard');
});

test('access editors reject mixed wildcards, duplicate open IDs and invalid rate limits', async () => {
  const { validIDs, validUsers } = await model();
  for (const ids of [[''], ['*', 'ou_a'], ['ou_1','ou_1'], ['ou_a','ou_A'], ['oc_a'], ['ou_a,ou_b']]) assert.equal(validIDs(ids), false);
  assert.equal(validIDs(['oc_group'], true), true);
  const role = { user_ids: ['ou_user'], disabled_commands: [] };
  const check = (roles, default_role = 'a') => validUsers({ default_role, roles });
  assert.ok(check({ a: role }));
  assert.equal(check({ a: role }, 'missing'), false);
  assert.equal(check({ a: role, b: role }), false);
  assert.equal(check({ a: { ...role, user_ids: [] } }), false);
  for (const [max_messages, window_secs] of [[0, 0], [-1, 5], [1.3, 60], [2, NaN]]) {
    assert.equal(check({ a: { ...role, rate_limit: { max_messages, window_secs } } }), false);
  }
});

test('partial access data, stale revisions and wrong-target save receipts fail closed', async () => {
  const { validSnapshot } = await model();
  assert.ok(validSnapshot(read));
  assert.equal(validSnapshot({ ...read, revision: '' }), false);
  assert.equal(validSnapshot({ ...read, projects: [{ ...project, admin_from: undefined }] }), false);
  const patch = { project: project.name, revision: 'r1', bot: { type: bot.type, binding_fingerprint: bot.binding_fingerprint, allow_chat: 'oc_new' } };
  const saved = { ...read, revision: 'r2', restart_required: true, reload_required: false,
    projects: [{ ...project, bots: [{ ...bot, allow_chat: 'oc_new' }, other] }] };
  assert.ok(validSnapshot(saved, patch));
  assert.equal(validSnapshot({ ...saved, revision: 'r1' }, patch), false);
  assert.equal(validSnapshot({ ...saved, restart_required: false }, patch), false);
  assert.equal(validSnapshot({ ...saved, projects: [project] }, patch), false);
});

test('all access translations include the same keys and interpolations', () => {
  const strings = require('../web/src/i18n/admin/access.json');
  const check = (actual, base) => {
    if (typeof base === 'string') {
      assert.ok(actual.trim());
      assert.deepEqual(actual.match(/{{\w+}}/g), base.match(/{{\w+}}/g));
    } else {
      assert.deepEqual(Object.keys(actual).sort(), Object.keys(base).sort());
      for (const key of Object.keys(base)) check(actual[key], base[key]);
    }
  };
  for (const lang of ['en','zh','zh-TW','ja','es','ko']) check(strings[lang], strings.en);
});

test('project and role bulk disabling preserves custom commands and skills on selection and deselection', async () => {
  const { commandSelection, accessDraft, accessChanges } = await model();
  const commands = ['help', 'mode', 'shell'];
  const custom = ['/My-Custom', 'internal_skill'];
  const select = value => commandSelection(commands, value);
  const mixed = select(['/SHELL', ...custom]);
  assert.equal(mixed.all, false);
  const union = mixed.toggleAll(true);
  assert.deepEqual(union, [...commands, ...custom]);
  assert.equal(select(union).all, true);
  assert.deepEqual(select(union).toggleAll(false), custom);
  assert.deepEqual(select(union).toggle('help', false), ['mode', 'shell', ...custom]);
  assert.deepEqual(select(union).toggle('my-custom', false), [...commands, 'internal_skill']);
  assert.deepEqual(select(['shell']).toggleAll(true), ['*']);
  assert.deepEqual(select(['*']).toggle('custom', true), [...commands, 'custom']);
  assert.deepEqual(select(['*']).toggle('help', false), ['mode', 'shell']);
  assert.deepEqual(select([...custom, '*']).toggleAll(false), custom);
  const users = { default_role: 'member', roles: { member: { user_ids: ['ou_member'], disabled_commands: custom } } };
  const original = { ...project, disabled_commands: custom, users };
  const draft = accessDraft(original);
  const updated = { ...draft, disabled_commands: union, users: { ...users, roles: { member: { ...users.roles.member, disabled_commands: union } } } };
  const { patch } = accessChanges('r1', original, undefined, updated);
  assert.deepEqual(patch.disabled_commands, union);
  assert.deepEqual(patch.users.roles.member.disabled_commands, union);
  assert.deepEqual(accessChanges('r1', original, undefined, { ...draft, disabled_commands: select(union).toggleAll(false) }).fields, []);
});

test('implicit role fallback remains optional when adding the first or deleting the default role', async () => {
  const { addAccessRole, removeAccessRole, validUsers, accessDraft, accessChanges, validSnapshot } = await model();
  const users = addAccessRole(accessDraft(project).users, 'reviewer');
  assert.equal(users.default_role, '');
  users.roles.reviewer.user_ids = ['ou_reviewer'];
  assert.equal(validUsers(users), true);
  assert.equal(validUsers({ ...users, default_role: 'missing' }), false);
  const multiple = addAccessRole({ ...users, default_role: 'reviewer' }, 'maintainer');
  assert.equal(multiple.default_role, 'reviewer');
  multiple.roles.maintainer.user_ids = ['ou_maintainer'];
  const removed = removeAccessRole(multiple, 'reviewer');
  assert.equal(removed.default_role, '');
  assert.equal(validUsers(removed), true);
  const { patch } = accessChanges('r1', project, undefined, { ...accessDraft(project), users: removed });
  assert.equal(patch.users.default_role, '');
  const result = { ...read, revision: 'r2', restart_required: false, reload_required: true, projects: [{ ...project, users: removed }] };
  assert.equal(validSnapshot(result, patch), true);
  assert.equal(validSnapshot({ ...result, projects: [{ ...project, users: { ...removed, default_role: 'maintainer' } }] }, patch), false);
});

test('unavailable built-ins or partial role limits never become editable defaults', async () => {
  const { validSnapshot } = await model();
  for (const commands of [undefined, [], ['*'], ['']]) assert.equal(validSnapshot({ ...read, commands }), false);
  const partial = { user_ids: ['ou_a'], disabled_commands: [], rate_limit: { window_secs: 60 } };
  const users = { default_role: '', roles: { reviewer: partial } };
  assert.equal(validSnapshot({ ...read, projects: [{ ...project, users }] }), false);
});

test('admin-only save can still require restart when a previous bot change has not taken effect', async () => {
  const { validSnapshot } = await model();
  const patch = { project: project.name, revision: 'r1', admin_from: 'ou_next' };
  const after = { ...read, revision: 'r2', restart_required: true, reload_required: false,
    projects: [{ ...project, admin_from: 'ou_next', restart_required: true, reload_required: false }] };
  assert.equal(validSnapshot(after, patch), true);
  assert.equal(validSnapshot({ ...after, restart_required: false, reload_required: true }, patch), false);
});
